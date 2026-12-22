package backup

import (
	"Shoka/internal/database"
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mattn/go-sqlite3"
)

// Backup archive format and size limits.
const (
	FormatVersion     = 1
	MaxArchiveBytes   = 512 << 20
	MaxExtractedBytes = 2 << 30
	MaxManifestBytes  = 64 << 10
	MaxConfigBytes    = 1 << 20
	MaxAvatarFiles    = 10000

	maxArchiveOverheadBytes = 64 << 20

	pendingArchiveName     = "pending.tar.gz"
	pendingMetadataName    = "pending.json"
	appliedMarkerName      = "last-applied.json"
	safetyBackupMarkerName = "safety-backup.json"
)

type safetyBackupRecord struct {
	PendingFilename string    `json:"pending_filename"`
	PendingStagedAt time.Time `json:"pending_staged_at"`
	BackupFilename  string    `json:"backup_filename"`
}

var (
	// ErrArchiveTooLarge is returned when an uploaded or staged archive exceeds
	// MaxArchiveBytes.
	ErrArchiveTooLarge = errors.New("backup archive exceeds size limit")
	// ErrInvalidFilename is returned for a backup filename that does not match
	// the generated backup naming scheme.
	ErrInvalidFilename = errors.New("invalid backup filename")
	// ErrInvalidArchive is returned when an uploaded or stored archive fails
	// backup format, integrity, or compatibility validation.
	ErrInvalidArchive = errors.New("invalid backup archive")

	errArchiveOperational = errors.New("archive operation failed")

	errPendingRestoreRollbackSync = errors.New("pending restore rollback sync failed")

	backupFilenamePattern = regexp.MustCompile(`^shoka-backup-(\d{8})-(\d{6})Z(?:-\d+)?\.tar\.gz$`)
	avatarNamePattern     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.webp$`)
)

// Info describes one backup archive on disk.
type Info struct {
	Filename  string    `json:"filename"`
	SizeBytes int64     `json:"size_bytes"`
	CreatedAt time.Time `json:"created_at"`
}

// Settings are the persisted scheduled-backup settings.
type Settings struct {
	Enabled        bool       `json:"enabled"`
	ScheduleHour   int        `json:"schedule_hour"`
	IntervalDays   int        `json:"interval_days"`
	RetentionCount int        `json:"retention_count"`
	LastRunAt      *time.Time `json:"last_run_at"`
	NextRunAt      *time.Time `json:"next_run_at"`
}

// PendingRestore describes an archive staged to replace application state on
// the next start.
type PendingRestore struct {
	Filename string    `json:"filename"`
	StagedAt time.Time `json:"staged_at"`
}

// AppliedRestore is the marker left behind after ApplyPending succeeds; the
// backend consumes it to record the restore in the activity log.
type AppliedRestore struct {
	Filename  string    `json:"filename"`
	AppliedAt time.Time `json:"applied_at"`
}

type archiveManifest struct {
	FormatVersion int       `json:"format_version"`
	CreatedAt     time.Time `json:"created_at"`
	SchemaVersion int64     `json:"schema_version"`
}

type extractTargets struct {
	dbPath     string
	configPath string
	avatarsDir string
	syncFiles  bool
}

type entryKind int

const (
	entryManifest entryKind = iota
	entryDB
	entryConfig
	entryAvatarDir
	entryAvatar
)

type archiveScan struct {
	seen          map[string]struct{}
	targets       extractTargets
	manifestBytes []byte
	manifestSeen  bool
	dbSeen        bool
	avatarsDir    bool
	avatarCount   int
	totalSize     int64
	avatarsReady  bool
}

func backupFilename(now time.Time, suffix int) string {
	timestamp := now.UTC().Format("20060102-150405")
	if suffix == 0 {
		return fmt.Sprintf("shoka-backup-%sZ.tar.gz", timestamp)
	}

	return fmt.Sprintf("shoka-backup-%sZ-%d.tar.gz", timestamp, suffix)
}

func backupCreatedAt(name string, fallback time.Time) time.Time {
	matches := backupFilenamePattern.FindStringSubmatch(name)
	if len(matches) != 3 {
		return fallback.UTC()
	}

	created, err := time.ParseInLocation("20060102-150405", matches[1]+"-"+matches[2], time.UTC)
	if err != nil {
		return fallback.UTC()
	}

	return created
}

func writeTarBytes(tw *tar.Writer, name string, data []byte, modTime time.Time) error {
	header := &tar.Header{
		Name:     name,
		Mode:     0o600,
		Size:     int64(len(data)),
		ModTime:  modTime.UTC(),
		Typeflag: tar.TypeReg,
	}

	if err := tw.WriteHeader(header); err != nil {
		return fmt.Errorf("write %s header: %w", name, err)
	}

	if _, err := tw.Write(data); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}

	return nil
}

func writeTarFileLimited(tw *tar.Writer, name, source string, maxBytes int64) (int64, error) {
	f, err := os.Open(source) //nolint:gosec // Source paths resolve under the configured data directory.
	if err != nil {
		return 0, fmt.Errorf("open %s: %w", source, err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return 0, fmt.Errorf("stat %s: %w", source, err)
	}

	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("%s is not a regular file", source)
	}

	if maxBytes < 0 || info.Size() > maxBytes {
		return 0, fmt.Errorf("%s exceeds the archive size limit", filepath.Base(source))
	}

	header := &tar.Header{
		Name:     name,
		Mode:     0o600,
		Size:     info.Size(),
		ModTime:  info.ModTime().UTC(),
		Typeflag: tar.TypeReg,
	}

	if err := tw.WriteHeader(header); err != nil {
		return 0, fmt.Errorf("write %s header: %w", name, err)
	}

	written, err := io.Copy(tw, f)
	if err != nil {
		return 0, fmt.Errorf("write %s: %w", name, err)
	}

	if written != info.Size() {
		return 0, fmt.Errorf("write %s: wrote %d of %d bytes", name, written, info.Size())
	}

	return written, nil
}

func resolveAvatarDir(dataDir string) string {
	absDataDir, err := filepath.Abs(dataDir)
	if err != nil {
		absDataDir = filepath.Clean(dataDir)
	}

	dir := strings.TrimSpace(os.Getenv("AVATAR_DIR"))
	if dir == "" {
		return filepath.Join(absDataDir, "avatars")
	}

	if filepath.IsAbs(dir) {
		return filepath.Clean(dir)
	}

	return filepath.Join(absDataDir, dir)
}

func avatarFiles(avatarDir string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(avatarDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}

		return nil, fmt.Errorf("read avatars: %w", err)
	}

	files := make([]os.DirEntry, 0, len(entries))

	for _, entry := range entries {
		if entry.Type().IsRegular() && avatarNamePattern.MatchString(entry.Name()) {
			files = append(files, entry)
		}
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].Name() < files[j].Name()
	})

	return files, nil
}

func readAvatarSnapshot(path string, maxBytes int64) ([]byte, time.Time, bool, error) {
	f, err := os.Open(path) //nolint:gosec // Paths are resolved under the configured avatar directory.
	if errors.Is(err, fs.ErrNotExist) {
		return nil, time.Time{}, false, nil
	}

	if err != nil {
		return nil, time.Time{}, false, fmt.Errorf("open avatar %s: %w", filepath.Base(path), err)
	}

	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, false, fmt.Errorf("stat avatar %s: %w", filepath.Base(path), err)
	}

	if !info.Mode().IsRegular() {
		return nil, time.Time{}, false, nil
	}

	if maxBytes < 0 || info.Size() > maxBytes {
		return nil, time.Time{}, false, fmt.Errorf("avatar %s exceeds the archive size limit", filepath.Base(path))
	}

	data, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
	if err != nil {
		return nil, time.Time{}, false, fmt.Errorf("read avatar %s: %w", filepath.Base(path), err)
	}

	if int64(len(data)) != info.Size() {
		return nil, time.Time{}, false, nil
	}

	return data, info.ModTime().UTC(), true, nil
}

func writeAvatars(tw *tar.Writer, dataDir string, modTime time.Time, remaining int64) error {
	avatarDir := resolveAvatarDir(dataDir)

	files, err := avatarFiles(avatarDir)
	if err != nil {
		return err
	}

	if len(files) > MaxAvatarFiles {
		return fmt.Errorf("too many avatar files: %d exceeds %d", len(files), MaxAvatarFiles)
	}

	dirHeader := &tar.Header{
		Name:     "avatars/",
		Mode:     0o700,
		ModTime:  modTime.UTC(),
		Typeflag: tar.TypeDir,
	}
	if err := tw.WriteHeader(dirHeader); err != nil {
		return fmt.Errorf("write avatars directory: %w", err)
	}

	for _, entry := range files {
		data, fileModTime, ok, err := readAvatarSnapshot(filepath.Join(avatarDir, entry.Name()), remaining)
		if err != nil {
			return err
		}

		if !ok {
			continue
		}

		if err := writeTarBytes(tw, "avatars/"+entry.Name(), data, fileModTime); err != nil {
			return err
		}

		remaining -= int64(len(data))
	}

	return nil
}

func writeArchiveConfig(tw *tar.Writer, configPath string, remaining int64) (int64, error) {
	configInfo, err := os.Stat(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("stat config.yaml: %w", err)
	}

	if !configInfo.Mode().IsRegular() {
		return 0, errors.New("config.yaml is not a regular file")
	}

	if configInfo.Size() > MaxConfigBytes {
		return 0, fmt.Errorf("config.yaml exceeds %d bytes", MaxConfigBytes)
	}

	return writeTarFileLimited(tw, "config.yaml", configPath, min(remaining, int64(MaxConfigBytes)))
}

type maxBytesWriter struct {
	w       io.Writer
	limit   int64
	written int64
}

func (w *maxBytesWriter) Write(p []byte) (int, error) {
	if w.written >= w.limit {
		return 0, fmt.Errorf("%w: %d bytes", ErrArchiveTooLarge, w.limit)
	}

	remaining := w.limit - w.written
	toWrite := p

	if int64(len(toWrite)) > remaining {
		toWrite = toWrite[:remaining]
	}

	n, err := w.w.Write(toWrite)
	w.written += int64(n)

	if err != nil {
		return n, err
	}

	if int64(len(toWrite)) < int64(len(p)) {
		return n, fmt.Errorf("%w: %d bytes", ErrArchiveTooLarge, w.limit)
	}

	if n != len(toWrite) {
		return n, io.ErrShortWrite
	}

	return n, nil
}

func writeArchive(out io.Writer, manifestBytes []byte, snapshotPath, dataDir string, now time.Time) (err error) {
	if len(manifestBytes) > MaxManifestBytes {
		return fmt.Errorf("manifest.json exceeds %d bytes", MaxManifestBytes)
	}

	remaining := int64(MaxExtractedBytes) - int64(len(manifestBytes))

	gz := gzip.NewWriter(&maxBytesWriter{w: out, limit: MaxArchiveBytes})
	tw := tar.NewWriter(gz)

	defer func() {
		if closeErr := tw.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("close tar archive: %w", closeErr)
		}

		if closeErr := gz.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("close gzip stream: %w", closeErr)
		}
	}()

	if err := writeTarBytes(tw, "manifest.json", manifestBytes, now); err != nil {
		return err
	}

	written, err := writeTarFileLimited(tw, "shoka.db", snapshotPath, remaining)
	if err != nil {
		return err
	}

	remaining -= written

	configPath := filepath.Join(dataDir, "config.yaml")

	written, err = writeArchiveConfig(tw, configPath, remaining)
	if err != nil {
		return err
	}

	remaining -= written

	return writeAvatars(tw, dataDir, now, remaining)
}

func backupFilenamePrefix(now time.Time) string {
	return "shoka-backup-" + now.UTC().Format("20060102-150405") + "Z"
}

func nextBackupSuffix(backupDir string, now time.Time) (int, error) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}

		return 0, fmt.Errorf("read backup directory: %w", err)
	}

	prefix := backupFilenamePrefix(now)
	next := 0

	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !backupFilenamePattern.MatchString(name) {
			continue
		}

		if suffix := backupSuffix(name); suffix >= next {
			next = suffix + 1
		}
	}

	return next, nil
}

func ensureDirectoryWithSync(dir string, mode os.FileMode, syncDir func(string) error) error {
	cleaned := filepath.Clean(dir)

	var missing []string

	for current := cleaned; ; current = filepath.Dir(current) {
		_, err := os.Stat(current)
		if err == nil {
			break
		}

		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("stat directory %s: %w", current, err)
		}

		missing = append(missing, current)

		if parent := filepath.Dir(current); parent == current {
			break
		}
	}

	if err := os.MkdirAll(cleaned, mode); err != nil {
		return err
	}

	if len(missing) == 0 {
		if err := syncDir(filepath.Dir(cleaned)); err != nil {
			return fmt.Errorf("sync parent directory: %w", err)
		}

		return nil
	}

	for _, missingDir := range slices.Backward(missing) {
		if err := syncDir(filepath.Dir(missingDir)); err != nil {
			return fmt.Errorf("sync parent directory: %w", err)
		}
	}

	return nil
}

func ensureDirectory(dir string, mode os.FileMode) error {
	return ensureDirectoryWithSync(dir, mode, syncDirectory)
}

func syncDirectory(dir string) error {
	f, err := os.Open(dir) //nolint:gosec // Paths are under the configured data directory.
	if err != nil {
		return fmt.Errorf("open directory %s: %w", dir, err)
	}

	syncErr := f.Sync()
	closeErr := f.Close()

	if syncErr != nil {
		return fmt.Errorf("sync directory %s: %w", dir, syncErr)
	}

	if closeErr != nil {
		return fmt.Errorf("close directory %s: %w", dir, closeErr)
	}

	return nil
}

func publishArchive(backupDir, tempPath string, now time.Time) (string, error) {
	suffix, err := nextBackupSuffix(backupDir, now)
	if err != nil {
		return "", err
	}

	for ; ; suffix++ {
		name := backupFilename(now, suffix)
		finalPath := filepath.Join(backupDir, name)

		if err := os.Link(tempPath, finalPath); err != nil {
			if errors.Is(err, fs.ErrExist) {
				continue
			}

			return "", fmt.Errorf("publish backup archive: %w", err)
		}

		_ = os.Remove(tempPath)

		if err := syncDirectory(backupDir); err != nil {
			_ = os.Remove(finalPath)

			return "", fmt.Errorf("sync backup directory: %w", err)
		}

		return name, nil
	}
}

func currentSchemaVersion(ctx context.Context, db *sql.DB) (int64, error) {
	var version int64

	err := db.QueryRowContext(ctx, "SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version").Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}

	if version <= 0 {
		return 0, errors.New("database has no applied migrations")
	}

	return version, nil
}

func readOnlyDSN(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}

	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	q := u.Query()
	q.Set("mode", "ro")
	u.RawQuery = q.Encode()

	return u.String()
}

func checkIntegrity(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return fmt.Errorf("run integrity check: %w", err)
	}
	defer func() { _ = rows.Close() }()

	count := 0
	passed := false

	for rows.Next() {
		var result string
		if err := rows.Scan(&result); err != nil {
			return fmt.Errorf("scan integrity check: %w", err)
		}

		count++

		if result != "ok" {
			return fmt.Errorf("database integrity check failed: %s", result)
		}

		passed = true
	}

	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate integrity check: %w", err)
	}

	if count != 1 || !passed {
		return fmt.Errorf("database integrity check returned %d results", count)
	}

	return nil
}

func snapshotDatabase(ctx context.Context, db *sql.DB, backupDir string) (string, error) {
	f, err := os.CreateTemp(backupDir, ".snapshot-*.db")
	if err != nil {
		return "", fmt.Errorf("reserve database snapshot path: %w", err)
	}

	snapshotPath := f.Name()
	_ = f.Close()

	if err := os.Remove(snapshotPath); err != nil {
		return "", fmt.Errorf("clear database snapshot path: %w", err)
	}

	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", snapshotPath); err != nil {
		_ = os.Remove(snapshotPath)

		return "", fmt.Errorf("snapshot database: %w", err)
	}

	if err := os.Chmod(snapshotPath, 0o600); err != nil {
		_ = os.Remove(snapshotPath)
		return "", fmt.Errorf("secure database snapshot: %w", err)
	}

	snapshotDB, err := sql.Open("sqlite3", readOnlyDSN(snapshotPath))
	if err != nil {
		_ = os.Remove(snapshotPath)
		return "", fmt.Errorf("open database snapshot: %w", err)
	}

	integrityErr := checkIntegrity(ctx, snapshotDB)
	closeErr := snapshotDB.Close()

	if integrityErr != nil {
		_ = os.Remove(snapshotPath)
		return "", fmt.Errorf("validate database snapshot: %w", integrityErr)
	}

	if closeErr != nil {
		_ = os.Remove(snapshotPath)
		return "", fmt.Errorf("close database snapshot: %w", closeErr)
	}

	return snapshotPath, nil
}

func createArchive(ctx context.Context, db *sql.DB, dataDir, backupDir string, now time.Time) (Info, error) {
	if err := ensureDirectory(backupDir, 0o700); err != nil {
		return Info{}, fmt.Errorf("create backup directory: %w", err)
	}

	schemaVersion, err := currentSchemaVersion(ctx, db)
	if err != nil {
		return Info{}, err
	}

	snapshotPath, err := snapshotDatabase(ctx, db, backupDir)
	if err != nil {
		return Info{}, err
	}
	defer func() { _ = os.Remove(snapshotPath) }()

	manifest := archiveManifest{
		FormatVersion: FormatVersion,
		CreatedAt:     now.UTC().Truncate(time.Second),
		SchemaVersion: schemaVersion,
	}

	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		return Info{}, fmt.Errorf("encode manifest: %w", err)
	}

	tmp, err := os.CreateTemp(backupDir, ".backup-*.tar.gz")
	if err != nil {
		return Info{}, fmt.Errorf("create backup temp file: %w", err)
	}

	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if err := writeArchive(tmp, manifestBytes, snapshotPath, dataDir, now); err != nil {
		_ = tmp.Close()
		return Info{}, err
	}

	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return Info{}, fmt.Errorf("sync backup archive: %w", err)
	}

	if err := tmp.Close(); err != nil {
		return Info{}, fmt.Errorf("close backup archive: %w", err)
	}

	tmpInfo, err := os.Stat(tmpPath)
	if err != nil {
		return Info{}, fmt.Errorf("stat backup archive: %w", err)
	}

	if tmpInfo.Size() > MaxArchiveBytes {
		return Info{}, fmt.Errorf("%w: %d bytes", ErrArchiveTooLarge, tmpInfo.Size())
	}

	filename, err := publishArchive(backupDir, tmpPath, now)
	if err != nil {
		return Info{}, err
	}

	info, err := os.Stat(filepath.Join(backupDir, filename))
	if err != nil {
		return Info{}, fmt.Errorf("stat backup archive: %w", err)
	}

	return Info{
		Filename:  filename,
		SizeBytes: info.Size(),
		CreatedAt: manifest.CreatedAt,
	}, nil
}

func classifyArchiveEntry(header *tar.Header) (entryKind, string, error) {
	name := header.Name
	if name == "" || strings.HasPrefix(name, "/") {
		return 0, "", fmt.Errorf("invalid archive entry %q", name)
	}

	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return 0, "", fmt.Errorf("invalid archive entry %q", name)
	}

	switch header.Typeflag {
	case tar.TypeDir:
		if name != "avatars/" {
			return 0, "", fmt.Errorf("unexpected archive directory %q", name)
		}

		return entryAvatarDir, "", nil
	case tar.TypeReg:
		if clean != name {
			return 0, "", fmt.Errorf("invalid archive entry %q", name)
		}

		return classifyRegularEntry(name)
	default:
		return 0, "", fmt.Errorf("unsupported archive entry type %q", name)
	}
}

func classifyRegularEntry(name string) (entryKind, string, error) {
	switch name {
	case "manifest.json":
		return entryManifest, "", nil
	case "shoka.db":
		return entryDB, "", nil
	case "config.yaml":
		return entryConfig, "", nil
	}

	if strings.HasPrefix(name, "avatars/") {
		return classifyAvatarEntry(name)
	}

	return 0, "", fmt.Errorf("unexpected archive entry %q", name)
}

func classifyAvatarEntry(name string) (entryKind, string, error) {
	base := strings.TrimPrefix(name, "avatars/")
	if base == "" || strings.Contains(base, "/") || !avatarNamePattern.MatchString(base) {
		return 0, "", fmt.Errorf("invalid avatar entry %q", name)
	}

	return entryAvatar, base, nil
}

func invalidArchive(err error) error {
	if err == nil || errors.Is(err, ErrInvalidArchive) || errors.Is(err, ErrArchiveTooLarge) {
		return err
	}

	return fmt.Errorf("%w: %w", ErrInvalidArchive, err)
}

// InvalidArchiveMessage returns the sanitized validation detail for a client,
// or the generic invalid-archive message when the error may contain local paths.
func InvalidArchiveMessage(err error) string {
	fallback := ErrInvalidArchive.Error()

	if err == nil || !errors.Is(err, ErrInvalidArchive) {
		return fallback
	}

	msg := err.Error()
	prefix := ErrInvalidArchive.Error() + ": "

	_, detail, ok := strings.Cut(msg, prefix)
	if !ok {
		return fallback
	}

	detail = strings.TrimSpace(detail)
	if detail == "" || len(detail) > 200 || strings.ContainsAny(detail, `/\`) || strings.Contains(detail, ".validate-") {
		return fallback
	}

	return detail
}

func invalidArchivef(format string, args ...any) error {
	return invalidArchive(fmt.Errorf(format, args...))
}

func operationalArchiveError(err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("%w: %w", errArchiveOperational, err)
}

func finishArchiveEntry(f *os.File, name string, written, size int64, syncFile bool) error {
	var syncErr error

	if written == size && syncFile {
		syncErr = f.Sync()
	}

	closeErr := f.Close()

	if written != size {
		return invalidArchivef("write %s: wrote %d of %d bytes", name, written, size)
	}

	if syncErr != nil {
		return operationalArchiveError(fmt.Errorf("sync %s: %w", name, syncErr))
	}

	if closeErr != nil {
		return operationalArchiveError(fmt.Errorf("close %s: %w", name, closeErr))
	}

	return nil
}

func copyArchiveEntry(dest, name string, src io.Reader, size int64, syncFile bool) error {
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // Destination is built from validated archive entries.
	if err != nil {
		return operationalArchiveError(fmt.Errorf("create %s: %w", name, err))
	}

	written := int64(0)
	buf := make([]byte, 32*1024)

	var copyErr error

	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			written += int64(n)

			if _, writeErr := f.Write(buf[:n]); writeErr != nil {
				copyErr = operationalArchiveError(fmt.Errorf("write %s: %w", name, writeErr))

				break
			}
		}

		if errors.Is(readErr, io.EOF) {
			break
		}

		if readErr != nil {
			copyErr = invalidArchive(fmt.Errorf("write %s: %w", name, readErr))

			break
		}
	}

	if copyErr != nil {
		_ = f.Close()

		return copyErr
	}

	return finishArchiveEntry(f, name, written, size, syncFile)
}

func discardArchiveEntry(src io.Reader, size int64) error {
	written, err := io.Copy(io.Discard, src)
	if err != nil {
		return invalidArchive(fmt.Errorf("read archive entry: %w", err))
	}

	if written != size {
		return invalidArchivef("read archive entry: read %d of %d bytes", written, size)
	}

	return nil
}

func (s *archiveScan) ensureAvatarsDir() error {
	if s.targets.avatarsDir == "" || s.avatarsReady {
		return nil
	}

	if err := os.MkdirAll(s.targets.avatarsDir, 0o700); err != nil {
		return operationalArchiveError(fmt.Errorf("create avatars directory: %w", err))
	}

	s.avatarsReady = true

	return nil
}

func (s *archiveScan) validateEntry(header *tar.Header) error {
	if _, duplicate := s.seen[header.Name]; duplicate {
		return fmt.Errorf("duplicate archive entry %q", header.Name)
	}

	s.seen[header.Name] = struct{}{}

	if header.Size < 0 {
		return fmt.Errorf("invalid archive entry size for %q", header.Name)
	}

	if header.Size > MaxExtractedBytes-s.totalSize {
		return fmt.Errorf("backup content exceeds %d bytes", MaxExtractedBytes)
	}

	s.totalSize += header.Size

	return nil
}

func (s *archiveScan) processEntry(header *tar.Header, r io.Reader) error {
	kind, name, err := classifyArchiveEntry(header)
	if err != nil {
		return invalidArchive(err)
	}

	if err := s.validateEntry(header); err != nil {
		return invalidArchive(err)
	}

	switch kind {
	case entryManifest:
		return s.storeManifest(header, r)
	case entryDB:
		s.dbSeen = true
		return s.storeFile(s.targets.dbPath, header, r)
	case entryConfig:
		return s.storeConfig(header, r)
	case entryAvatarDir:
		s.avatarsDir = true
		return s.ensureAvatarsDir()
	case entryAvatar:
		return s.storeAvatar(name, header, r)
	default:
		return invalidArchivef("unexpected archive entry %q", header.Name)
	}
}

func (s *archiveScan) storeConfig(header *tar.Header, r io.Reader) error {
	if header.Size > MaxConfigBytes {
		return invalidArchivef("config.yaml exceeds %d bytes", MaxConfigBytes)
	}

	return s.storeFile(s.targets.configPath, header, r)
}

func (s *archiveScan) storeAvatar(name string, header *tar.Header, r io.Reader) error {
	s.avatarCount++
	if s.avatarCount > MaxAvatarFiles {
		return invalidArchivef("too many avatar files: %d exceeds %d", s.avatarCount, MaxAvatarFiles)
	}

	if err := s.ensureAvatarsDir(); err != nil {
		return err
	}

	dest := ""
	if s.targets.avatarsDir != "" {
		dest = filepath.Join(s.targets.avatarsDir, name)
	}

	return s.storeFile(dest, header, r)
}

func (s *archiveScan) storeManifest(header *tar.Header, r io.Reader) error {
	if header.Size > MaxManifestBytes {
		return invalidArchivef("manifest.json exceeds %d bytes", MaxManifestBytes)
	}

	data, err := io.ReadAll(r)
	if err != nil {
		return invalidArchive(fmt.Errorf("read manifest.json: %w", err))
	}

	if int64(len(data)) != header.Size {
		return invalidArchivef("read manifest.json: read %d of %d bytes", len(data), header.Size)
	}

	s.manifestBytes = data
	s.manifestSeen = true

	return nil
}

func (s *archiveScan) storeFile(dest string, header *tar.Header, r io.Reader) error {
	if dest == "" {
		return discardArchiveEntry(r, header.Size)
	}

	return copyArchiveEntry(dest, header.Name, r, header.Size, s.targets.syncFiles)
}

func (s *archiveScan) manifest() (archiveManifest, error) {
	if !s.manifestSeen {
		return archiveManifest{}, invalidArchive(errors.New("backup archive is missing manifest.json"))
	}

	if !s.dbSeen {
		return archiveManifest{}, invalidArchive(errors.New("backup archive is missing shoka.db"))
	}

	if !s.avatarsDir {
		return archiveManifest{}, invalidArchive(errors.New("backup archive is missing avatars directory"))
	}

	var manifest archiveManifest
	if err := json.Unmarshal(s.manifestBytes, &manifest); err != nil {
		return archiveManifest{}, invalidArchive(fmt.Errorf("decode manifest.json: %w", err))
	}

	if manifest.FormatVersion != FormatVersion {
		return archiveManifest{}, invalidArchivef("unsupported backup format version %d", manifest.FormatVersion)
	}

	if manifest.SchemaVersion <= 0 {
		return archiveManifest{}, invalidArchive(errors.New("manifest schema_version must be positive"))
	}

	latest, err := database.LatestMigrationVersion()
	if err != nil {
		return archiveManifest{}, fmt.Errorf("read latest schema version: %w", err)
	}

	if manifest.SchemaVersion > latest {
		return archiveManifest{}, invalidArchive(errors.New("backup was created by a newer Shoka version"))
	}

	return manifest, nil
}

func classifyDatabaseValidationError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}

	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}

	if errors.Is(err, ErrInvalidArchive) {
		return err
	}

	if sqliteErr, ok := errors.AsType[sqlite3.Error](err); ok {
		switch sqliteErr.Code {
		case sqlite3.ErrPerm, sqlite3.ErrBusy, sqlite3.ErrLocked, sqlite3.ErrReadonly,
			sqlite3.ErrIoErr, sqlite3.ErrFull, sqlite3.ErrCantOpen, sqlite3.ErrNomem, sqlite3.ErrInternal:
			return err
		}
	}

	return invalidArchive(err)
}

func validateArchiveDatabase(ctx context.Context, path string, manifest archiveManifest) error {
	db, err := sql.Open("sqlite3", readOnlyDSN(path))
	if err != nil {
		return fmt.Errorf("open backup database: %w", err)
	}
	defer func() { _ = db.Close() }()

	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("open backup database: %w", classifyDatabaseValidationError(ctx, err))
	}

	if err := checkIntegrity(ctx, db); err != nil {
		return classifyDatabaseValidationError(ctx, err)
	}

	for _, table := range []string{"archive", "library", "user", "goose_db_version"} {
		var name string

		err := db.QueryRowContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return invalidArchivef("backup database is missing required table %q", table)
		}

		if err != nil {
			return classifyDatabaseValidationError(ctx, fmt.Errorf("check backup table %q: %w", table, err))
		}
	}

	version, err := currentSchemaVersion(ctx, db)
	if err != nil {
		return classifyDatabaseValidationError(ctx, err)
	}

	if version != manifest.SchemaVersion {
		return invalidArchivef("backup schema version %d does not match database version %d", manifest.SchemaVersion, version)
	}

	return nil
}

type decompressionLimitReader struct {
	r     io.Reader
	limit int64
	read  int64
}

func (l *decompressionLimitReader) Read(p []byte) (int, error) {
	if l.read > l.limit {
		return 0, l.exceededError()
	}

	if len(p) == 0 {
		return 0, nil
	}

	remaining := l.limit + 1 - l.read
	if int64(len(p)) > remaining {
		p = p[:remaining]
	}

	n, err := l.r.Read(p)
	l.read += int64(n)

	if l.read > l.limit {
		return 0, l.exceededError()
	}

	return n, err
}

func (l *decompressionLimitReader) exceededError() error {
	return fmt.Errorf("%w: decompressed size exceeds %d bytes", ErrInvalidArchive, l.limit)
}

type sourceErrorReader struct {
	r   io.Reader
	err error
}

func (r *sourceErrorReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && r.err == nil {
		r.err = err
	}

	return n, err
}

func archiveSourceAwareError(source *sourceErrorReader, err error) error {
	if source.err != nil {
		return operationalArchiveError(fmt.Errorf("read backup archive: %w", source.err))
	}

	return invalidArchive(err)
}

func archiveEntrySourceAwareError(source *sourceErrorReader, err error) error {
	if source.err != nil {
		return operationalArchiveError(fmt.Errorf("read backup archive: %w", source.err))
	}

	return err
}

func archiveDecompressedLimit() int64 {
	return int64(MaxExtractedBytes) + maxArchiveOverheadBytes
}

func extractArchive(archivePath string, targets extractTargets) (archiveManifest, error) {
	return extractArchiveLimited(archivePath, targets, archiveDecompressedLimit())
}

func extractArchiveLimited(archivePath string, targets extractTargets, maxDecompressed int64) (archiveManifest, error) {
	info, err := os.Stat(archivePath)
	if err != nil {
		return archiveManifest{}, fmt.Errorf("stat backup archive: %w", err)
	}

	if info.Size() > MaxArchiveBytes {
		return archiveManifest{}, fmt.Errorf("%w: %d bytes", ErrArchiveTooLarge, info.Size())
	}

	f, err := os.Open(archivePath) //nolint:gosec // Archive path is validated or constructed by the caller.
	if err != nil {
		return archiveManifest{}, fmt.Errorf("open backup archive: %w", err)
	}
	defer func() { _ = f.Close() }()

	source := &sourceErrorReader{r: f}

	gz, err := gzip.NewReader(source)
	if err != nil {
		return archiveManifest{}, archiveSourceAwareError(source, fmt.Errorf("open backup archive: %w", err))
	}
	defer func() { _ = gz.Close() }()

	limited := &decompressionLimitReader{r: gz, limit: maxDecompressed}

	scan := archiveScan{
		seen:    make(map[string]struct{}),
		targets: targets,
	}
	tr := tar.NewReader(limited)

	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return archiveManifest{}, archiveSourceAwareError(source, fmt.Errorf("read backup archive: %w", err))
		}

		if err := scan.processEntry(header, tr); err != nil {
			return archiveManifest{}, archiveEntrySourceAwareError(source, err)
		}
	}

	const maxTrailingBytes = 64 << 10

	trailing, err := io.Copy(io.Discard, io.LimitReader(limited, maxTrailingBytes+1))
	if err != nil {
		return archiveManifest{}, archiveSourceAwareError(source, fmt.Errorf("finish backup archive: %w", err))
	}

	if trailing > maxTrailingBytes {
		return archiveManifest{}, invalidArchive(errors.New("backup archive has excessive trailing data"))
	}

	return scan.manifest()
}

func validateArchive(ctx context.Context, archivePath, workDir string) (archiveManifest, error) {
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return archiveManifest{}, fmt.Errorf("create restore directory: %w", err)
	}

	tmp, err := os.CreateTemp(workDir, ".validate-*.db")
	if err != nil {
		return archiveManifest{}, fmt.Errorf("create validation database file: %w", err)
	}

	dbPath := tmp.Name()
	_ = tmp.Close()

	defer func() { _ = os.Remove(dbPath) }()

	manifest, err := extractArchive(archivePath, extractTargets{dbPath: dbPath})
	if err != nil {
		return archiveManifest{}, err
	}

	if err := validateArchiveDatabase(ctx, dbPath, manifest); err != nil {
		return archiveManifest{}, err
	}

	return manifest, nil
}

func writeJSONTemp(dir string, value any) (string, error) {
	tmp, err := os.CreateTemp(dir, ".json-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temp file: %w", err)
	}

	tmpPath := tmp.Name()

	if err := json.NewEncoder(tmp).Encode(value); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)

		return "", fmt.Errorf("encode json: %w", err)
	}

	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)

		return "", fmt.Errorf("sync temp file: %w", err)
	}

	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)

		return "", fmt.Errorf("close temp file: %w", err)
	}

	return tmpPath, nil
}

func writeJSONAtomic(dest string, value any) error {
	tmpPath, err := writeJSONTemp(filepath.Dir(dest), value)
	if err != nil {
		return err
	}

	defer func() { _ = os.Remove(tmpPath) }()

	if err := os.Rename(tmpPath, dest); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}

	if err := syncDirectory(filepath.Dir(dest)); err != nil {
		return fmt.Errorf("sync destination directory: %w", err)
	}

	return nil
}

func readPendingRestore(restoreDir string) (*PendingRestore, error) {
	archivePath := filepath.Join(restoreDir, pendingArchiveName)

	archiveInfo, err := os.Stat(archivePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}

		return nil, fmt.Errorf("stat pending restore archive: %w", err)
	}

	data, err := os.ReadFile(filepath.Join(restoreDir, pendingMetadataName)) //nolint:gosec // Path is fixed inside the restore directory.
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return &PendingRestore{
				Filename: pendingArchiveName,
				StagedAt: archiveInfo.ModTime().UTC().Truncate(time.Second),
			}, nil
		}

		return nil, fmt.Errorf("read pending restore metadata: %w", err)
	}

	var pending PendingRestore
	if err := json.Unmarshal(data, &pending); err != nil {
		return nil, fmt.Errorf("decode pending restore metadata: %w", err)
	}

	if pending.Filename == "" {
		pending.Filename = pendingArchiveName
	}

	return &pending, nil
}

func restoreRetiredPendingFiles(restoreDir, oldDir string, moved []string, syncDir func(string) error) error {
	if len(moved) == 0 {
		return nil
	}

	var errs []error

	for _, name := range slices.Backward(moved) {
		if err := os.Rename(filepath.Join(oldDir, name), filepath.Join(restoreDir, name)); err != nil {
			errs = append(errs, fmt.Errorf("restore pending %s: %w", name, err))
		}
	}

	if len(errs) == 0 {
		if err := syncDir(restoreDir); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("%w: sync restore directory after rollback: %w", errPendingRestoreRollbackSync, err))
		}
	}

	return errors.Join(errs...)
}

func retirePendingFiles(restoreDir, oldDir string, syncDir func(string) error) error {
	names := []string{pendingArchiveName, pendingMetadataName, safetyBackupMarkerName}
	moved := make([]string, 0, len(names))

	for _, name := range names {
		src := filepath.Join(restoreDir, name)

		info, err := os.Lstat(src)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil {
			return errors.Join(fmt.Errorf("stat pending restore %s: %w", name, err), restoreRetiredPendingFiles(restoreDir, oldDir, moved, syncDir))
		}

		if !info.Mode().IsRegular() {
			return errors.Join(fmt.Errorf("pending restore %s is not a regular file", name), restoreRetiredPendingFiles(restoreDir, oldDir, moved, syncDir))
		}

		if err := os.Rename(src, filepath.Join(oldDir, name)); err != nil {
			return errors.Join(fmt.Errorf("retire pending restore %s: %w", name, err), restoreRetiredPendingFiles(restoreDir, oldDir, moved, syncDir))
		}

		moved = append(moved, name)
	}

	if err := syncDir(restoreDir); err != nil {
		return errors.Join(fmt.Errorf("sync restore directory: %w", err), restoreRetiredPendingFiles(restoreDir, oldDir, moved, syncDir))
	}

	if err := syncDir(oldDir); err != nil {
		return errors.Join(fmt.Errorf("sync old restore directory: %w", err), restoreRetiredPendingFiles(restoreDir, oldDir, moved, syncDir))
	}

	return nil
}

func removeSafetyBackupMarker(restoreDir string) error {
	err := os.Remove(filepath.Join(restoreDir, safetyBackupMarkerName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove pre-restore safety backup marker: %w", err)
	}

	return nil
}

func moveIfExists(src, dst string) (bool, error) {
	if _, err := os.Stat(src); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}

		return false, err
	}

	if err := os.Rename(src, dst); err != nil {
		return false, err
	}

	return true, nil
}

type restoreInstall struct {
	dataDir        string
	oldDir         string
	workDir        string
	avatarDir      string
	movedDB        []string
	placedDB       bool
	savedConfig    bool
	placedConfig   bool
	savedAvatars   bool
	placedAvatars  bool
	rollbackFailed bool
	syncDir        func(string) error
}

func (r *restoreInstall) targetAvatarDir() string {
	if r.avatarDir != "" {
		return r.avatarDir
	}

	return resolveAvatarDir(r.dataDir)
}

func copyFileContents(src, dst string, mode os.FileMode) error {
	srcFile, err := os.Open(src) //nolint:gosec // Source paths are validated restoration inputs.
	if err != nil {
		return fmt.Errorf("open %s: %w", filepath.Base(src), err)
	}
	defer func() { _ = srcFile.Close() }()

	dstFile, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode) //nolint:gosec // Destination paths are fixed under the data/avatar directories.
	if err != nil {
		return fmt.Errorf("open %s: %w", filepath.Base(dst), err)
	}

	_, copyErr := io.Copy(dstFile, srcFile)
	if copyErr != nil {
		_ = dstFile.Close()
		return fmt.Errorf("copy %s: %w", filepath.Base(dst), copyErr)
	}

	syncErr := dstFile.Sync()
	closeErr := dstFile.Close()

	if syncErr != nil {
		return fmt.Errorf("sync %s: %w", filepath.Base(dst), syncErr)
	}

	if closeErr != nil {
		return fmt.Errorf("close %s: %w", filepath.Base(dst), closeErr)
	}

	return nil
}

func copyAvatarFiles(srcDir, dstDir string) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return fmt.Errorf("read avatars directory: %w", err)
	}

	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return fmt.Errorf("create avatars directory: %w", err)
	}

	for _, entry := range entries {
		if !avatarNamePattern.MatchString(entry.Name()) {
			continue
		}

		if !entry.Type().IsRegular() {
			return fmt.Errorf("avatar %s is not a regular file", entry.Name())
		}

		if err := copyFileContents(filepath.Join(srcDir, entry.Name()), filepath.Join(dstDir, entry.Name()), 0o600); err != nil {
			return fmt.Errorf("copy avatar %s: %w", entry.Name(), err)
		}
	}

	if err := syncDirectory(dstDir); err != nil {
		return fmt.Errorf("sync avatars directory: %w", err)
	}

	return nil
}

func removeAvatarFiles(avatarDir string) error {
	entries, err := os.ReadDir(avatarDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("read avatars directory: %w", err)
	}

	for _, entry := range entries {
		if !avatarNamePattern.MatchString(entry.Name()) {
			continue
		}

		if err := os.Remove(filepath.Join(avatarDir, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove avatar %s: %w", entry.Name(), err)
		}
	}

	return nil
}

func (r *restoreInstall) fail(err error) error {
	rollbackErr := r.rollback()
	if rollbackErr != nil {
		r.rollbackFailed = true
	}

	return errors.Join(err, rollbackErr)
}

func (r *restoreInstall) rollback() error {
	return errors.Join(r.rollbackAvatars(), r.rollbackConfig(), r.rollbackDB())
}

func (r *restoreInstall) rollbackAvatars() error {
	if !r.placedAvatars {
		return nil
	}

	avatarDir := r.targetAvatarDir()

	var errs []error

	if err := removeAvatarFiles(avatarDir); err != nil {
		errs = append(errs, fmt.Errorf("remove restored avatars: %w", err))
	}

	if r.savedAvatars {
		if err := copyAvatarFiles(filepath.Join(r.oldDir, "avatars"), avatarDir); err != nil {
			errs = append(errs, fmt.Errorf("restore old avatars: %w", err))
		}
	} else if err := os.RemoveAll(avatarDir); err != nil {
		errs = append(errs, fmt.Errorf("remove created avatars directory: %w", err))
	}

	if len(errs) == 0 {
		r.placedAvatars = false
		r.savedAvatars = false
	}

	return errors.Join(errs...)
}

func (r *restoreInstall) rollbackConfig() error {
	if r.savedConfig {
		if err := copyFileContents(filepath.Join(r.oldDir, "config.yaml"), filepath.Join(r.dataDir, "config.yaml"), 0o600); err != nil {
			return fmt.Errorf("restore old config: %w", err)
		}

		r.savedConfig = false
		r.placedConfig = false

		return nil
	}

	if r.placedConfig {
		if err := os.Remove(filepath.Join(r.dataDir, "config.yaml")); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove restored config: %w", err)
		}

		r.placedConfig = false
	}

	return nil
}

func (r *restoreInstall) rollbackDB() error {
	var errs []error

	if r.placedDB {
		if err := os.Remove(filepath.Join(r.dataDir, database.DatabaseFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove restored database: %w", err))
		} else {
			r.placedDB = false
		}
	}

	remaining := make([]string, 0, len(r.movedDB))

	for _, name := range slices.Backward(r.movedDB) {
		if err := os.Rename(filepath.Join(r.oldDir, name), filepath.Join(r.dataDir, name)); err != nil {
			errs = append(errs, fmt.Errorf("restore old %s: %w", name, err))
			remaining = append(remaining, name)
		}
	}

	slices.Reverse(remaining)
	r.movedDB = remaining

	return errors.Join(errs...)
}

func (r *restoreInstall) install(hasConfig bool) error {
	for _, name := range []string{database.DatabaseFile, database.DatabaseFile + "-wal", database.DatabaseFile + "-shm"} {
		moved, err := moveIfExists(filepath.Join(r.dataDir, name), filepath.Join(r.oldDir, name))
		if err != nil {
			return r.fail(fmt.Errorf("move old %s: %w", name, err))
		}

		if moved {
			r.movedDB = append(r.movedDB, name)
		}
	}

	if err := os.Rename(filepath.Join(r.workDir, database.DatabaseFile), filepath.Join(r.dataDir, database.DatabaseFile)); err != nil {
		return r.fail(fmt.Errorf("install restored database: %w", err))
	}

	r.placedDB = true

	if hasConfig {
		if err := r.installConfig(); err != nil {
			return err
		}
	}

	return r.installAvatars()
}

func (r *restoreInstall) installConfig() error {
	configPath := filepath.Join(r.dataDir, "config.yaml")

	if _, err := os.Stat(configPath); err == nil {
		if err := copyFileContents(configPath, filepath.Join(r.oldDir, "config.yaml"), 0o600); err != nil {
			return r.fail(fmt.Errorf("save old config: %w", err))
		}

		r.savedConfig = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return r.fail(fmt.Errorf("stat old config: %w", err))
	} else {
		r.placedConfig = true
	}

	if err := copyFileContents(filepath.Join(r.workDir, "config.yaml"), configPath, 0o600); err != nil {
		return r.fail(fmt.Errorf("install restored config: %w", err))
	}

	return nil
}

func (r *restoreInstall) installAvatars() error {
	avatarDir := r.targetAvatarDir()
	r.avatarDir = avatarDir

	info, err := os.Stat(avatarDir)
	exists := err == nil

	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return r.fail(fmt.Errorf("stat avatars directory: %w", err))
	}

	if exists && !info.IsDir() {
		return r.fail(errors.New("avatars path is not a directory"))
	}

	if exists {
		if err := copyAvatarFiles(avatarDir, filepath.Join(r.oldDir, "avatars")); err != nil {
			return r.fail(fmt.Errorf("save old avatars: %w", err))
		}

		r.savedAvatars = true
		r.placedAvatars = true

		if err := removeAvatarFiles(avatarDir); err != nil {
			return r.fail(fmt.Errorf("remove old avatars: %w", err))
		}
	} else {
		r.placedAvatars = true

		if err := ensureDirectory(avatarDir, 0o700); err != nil {
			return r.fail(fmt.Errorf("create avatars directory: %w", err))
		}
	}

	if err := copyAvatarFiles(filepath.Join(r.workDir, "avatars"), avatarDir); err != nil {
		return r.fail(fmt.Errorf("install restored avatars: %w", err))
	}

	return nil
}

func installRestore(dataDir, restoreDir, workDir string, hasConfig bool) (*restoreInstall, error) {
	if err := ensureDirectory(restoreDir, 0o700); err != nil {
		return nil, fmt.Errorf("create restore directory: %w", err)
	}

	oldDir, err := os.MkdirTemp(restoreDir, "old-*")
	if err != nil {
		return nil, fmt.Errorf("create old-state directory: %w", err)
	}

	install := &restoreInstall{
		dataDir:   dataDir,
		oldDir:    oldDir,
		workDir:   workDir,
		avatarDir: resolveAvatarDir(dataDir),
	}

	if err := install.install(hasConfig); err != nil {
		return nil, install.abort(err)
	}

	return install, nil
}

func (r *restoreInstall) abort(err error) error {
	if r.rollbackFailed {
		return err
	}

	if syncErr := r.sync(); syncErr != nil {
		return errors.Join(err, fmt.Errorf("sync rolled-back restore state: %w", syncErr))
	}

	if cleanupErr := r.cleanupOld(); cleanupErr != nil {
		return errors.Join(err, cleanupErr)
	}

	return err
}

func (r *restoreInstall) cleanupOld() error {
	if err := os.RemoveAll(r.oldDir); err != nil {
		return fmt.Errorf("remove old restore data: %w", err)
	}

	return nil
}

func (r *restoreInstall) syncPath(path string) error {
	if r.syncDir != nil {
		return r.syncDir(path)
	}

	return syncDirectory(path)
}

func (r *restoreInstall) sync() error {
	return errors.Join(r.syncPath(r.dataDir), r.syncPath(r.oldDir), r.syncAvatarDir())
}

func (r *restoreInstall) syncAvatarDir() error {
	avatarDir := r.targetAvatarDir()

	_, err := os.Stat(avatarDir)
	if err == nil {
		return r.syncPath(avatarDir)
	}

	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	return r.syncPath(filepath.Dir(avatarDir))
}

func createSafetyBackup(ctx context.Context, dbPath, dataDir string, log *slog.Logger) (Info, error) {
	db, err := database.OpenPath(dbPath)
	if err != nil {
		return Info{}, fmt.Errorf("open current database: %w", err)
	}

	info, createErr := createArchive(ctx, db, dataDir, filepath.Join(dataDir, "backups"), time.Now().UTC())
	closeErr := db.Close()

	if createErr != nil {
		return Info{}, createErr
	}

	if closeErr != nil {
		return Info{}, fmt.Errorf("close current database: %w", closeErr)
	}

	log.Info("created pre-restore safety backup", "filename", info.Filename)

	return info, nil
}

func pathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}

	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	return false, err
}

func pendingMetadata(restoreDir string) (*PendingRestore, error) {
	pending, err := readPendingRestore(restoreDir)
	if err != nil {
		return nil, err
	}

	if pending == nil {
		pending = &PendingRestore{Filename: pendingArchiveName}
	}

	return pending, nil
}

func readSafetyBackupRecord(restoreDir string) (*safetyBackupRecord, error) {
	data, err := os.ReadFile(filepath.Join(restoreDir, safetyBackupMarkerName)) //nolint:gosec // Path is fixed inside the restore directory.
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}

		return nil, fmt.Errorf("read pre-restore safety backup marker: %w", err)
	}

	var record safetyBackupRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, fmt.Errorf("decode pre-restore safety backup marker: %w", err)
	}

	return &record, nil
}

func ensureSafetyBackup(ctx context.Context, dataDir string, pending *PendingRestore, log *slog.Logger) error {
	dbPath := filepath.Join(dataDir, database.DatabaseFile)

	exists, err := pathExists(dbPath)
	if err != nil {
		return fmt.Errorf("stat current database: %w", err)
	}

	if !exists {
		return nil
	}

	restoreDir := filepath.Join(dataDir, "restore")
	backupsDir := filepath.Join(dataDir, "backups")

	if err := os.MkdirAll(restoreDir, 0o700); err != nil {
		return fmt.Errorf("create restore directory: %w", err)
	}

	record, err := readSafetyBackupRecord(restoreDir)
	if err != nil {
		log.Warn("failed to read pre-restore safety backup marker", "error", err)
	} else if record != nil &&
		record.PendingFilename == pending.Filename &&
		record.PendingStagedAt.Equal(pending.StagedAt) {
		backupExists, statErr := pathExists(filepath.Join(backupsDir, record.BackupFilename))
		if statErr != nil {
			return fmt.Errorf("stat pre-restore backup: %w", statErr)
		}

		if backupExists {
			log.Info("reusing pre-restore safety backup", "filename", record.BackupFilename)

			return nil
		}
	}

	info, err := createSafetyBackup(ctx, dbPath, dataDir, log)
	if err != nil {
		return fmt.Errorf("create pre-restore backup: %w", err)
	}

	record = &safetyBackupRecord{
		PendingFilename: pending.Filename,
		PendingStagedAt: pending.StagedAt,
		BackupFilename:  info.Filename,
	}

	if err := writeJSONAtomic(filepath.Join(restoreDir, safetyBackupMarkerName), record); err != nil {
		log.Warn("failed to write pre-restore safety backup marker", "error", err)
	}

	return nil
}

func extractPendingRestore(archivePath, workDir string) (bool, error) {
	_, err := extractArchive(archivePath, extractTargets{
		dbPath:     filepath.Join(workDir, database.DatabaseFile),
		configPath: filepath.Join(workDir, "config.yaml"),
		avatarsDir: filepath.Join(workDir, "avatars"),
		syncFiles:  true,
	})
	if err != nil {
		return false, fmt.Errorf("extract staged restore: %w", err)
	}

	avatarsDir := filepath.Join(workDir, "avatars")

	avatarsExists, err := pathExists(avatarsDir)
	if err != nil {
		return false, fmt.Errorf("stat extracted avatars: %w", err)
	}

	if avatarsExists {
		if err := syncDirectory(avatarsDir); err != nil {
			return false, fmt.Errorf("sync extracted avatars: %w", err)
		}
	}

	hasConfig, err := pathExists(filepath.Join(workDir, "config.yaml"))
	if err != nil {
		return false, fmt.Errorf("stat extracted config: %w", err)
	}

	return hasConfig, nil
}

func oldDirHasPendingFiles(oldDir string) bool {
	for _, name := range []string{pendingArchiveName, pendingMetadataName, safetyBackupMarkerName} {
		if _, err := os.Lstat(filepath.Join(oldDir, name)); err == nil {
			return true
		}
	}

	return false
}

func rollbackFinalizeRestore(install *restoreInstall, cause error, log *slog.Logger) error {
	rollbackErr := install.rollback()
	if rollbackErr != nil {
		log.Error("failed to roll back staged restore; preserving pre-restore data", "error", errors.Join(cause, rollbackErr))

		return errors.Join(cause, rollbackErr)
	}

	if err := install.sync(); err != nil {
		log.Error("failed to sync rolled-back restore state; preserving pre-restore data", "error", errors.Join(cause, err))

		return errors.Join(cause, fmt.Errorf("sync rolled-back restore state: %w", err))
	}

	if oldDirHasPendingFiles(install.oldDir) {
		log.Error("preserving old restore data because retired pending files were not restored", "error", cause)

		return cause
	}

	if errors.Is(cause, errPendingRestoreRollbackSync) {
		log.Error("preserving old restore data because pending rollback could not be synced", "error", cause)

		return cause
	}

	if err := install.cleanupOld(); err != nil {
		log.Warn("failed to remove old restore data after rollback", "error", err)
	}

	log.Error("rolled back staged restore after finalization failure", "error", cause)

	return cause
}

func finalizeRestore(restoreDir, filename string, install *restoreInstall, log *slog.Logger) (*AppliedRestore, error) {
	applied := &AppliedRestore{
		Filename:  filename,
		AppliedAt: time.Now().UTC().Truncate(time.Second),
	}

	if err := install.sync(); err != nil {
		cause := fmt.Errorf("sync restored state: %w", err)

		return nil, fmt.Errorf("finalize staged restore: %w", rollbackFinalizeRestore(install, cause, log))
	}

	if err := retirePendingFiles(restoreDir, install.oldDir, install.syncPath); err != nil {
		cause := fmt.Errorf("retire pending restore files: %w", err)

		return nil, fmt.Errorf("finalize staged restore: %w", rollbackFinalizeRestore(install, cause, log))
	}

	// Pending restore files are durably retired; marker and old-state cleanup
	// failures must not abort startup.
	if err := writeJSONAtomic(filepath.Join(restoreDir, appliedMarkerName), applied); err != nil {
		log.Warn("failed to write applied restore marker", "error", err)
	}

	if err := install.cleanupOld(); err != nil {
		log.Warn("failed to remove old restore data", "error", err)
	}

	log.Info("applied staged restore", "filename", applied.Filename)

	return applied, nil
}

// ApplyPending installs a staged restore when one exists and returns nil when
// nothing is pending. It is intended to run before the backend and frontend
// open the database.
func ApplyPending(dataDir string, log *slog.Logger) (*AppliedRestore, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}

	restoreDir := filepath.Join(dataDir, "restore")
	pendingPath := filepath.Join(restoreDir, pendingArchiveName)

	exists, err := pathExists(pendingPath)
	if err != nil {
		return nil, fmt.Errorf("stat pending restore: %w", err)
	}

	if !exists {
		return nil, nil
	}

	pending, err := pendingMetadata(restoreDir)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	if _, err := validateArchive(ctx, pendingPath, restoreDir); err != nil {
		return nil, fmt.Errorf("validate staged restore: %w", err)
	}

	if err := ensureSafetyBackup(ctx, dataDir, pending, log); err != nil {
		return nil, err
	}

	workDir, err := os.MkdirTemp(dataDir, ".restore-*")
	if err != nil {
		return nil, fmt.Errorf("create restore work directory: %w", err)
	}

	defer func() { _ = os.RemoveAll(workDir) }()

	hasConfig, err := extractPendingRestore(pendingPath, workDir)
	if err != nil {
		return nil, err
	}

	install, err := installRestore(dataDir, restoreDir, workDir, hasConfig)
	if err != nil {
		return nil, fmt.Errorf("install staged restore: %w", err)
	}

	return finalizeRestore(restoreDir, pending.Filename, install, log)
}

// ConsumeAppliedRestore returns and deletes the marker left by ApplyPending so
// the running backend can record the restore in the activity log.
func ConsumeAppliedRestore(dataDir string) (*AppliedRestore, error) {
	markerPath := filepath.Join(dataDir, "restore", appliedMarkerName)

	data, err := os.ReadFile(markerPath) //nolint:gosec // Path is fixed inside the data directory.
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}

		return nil, fmt.Errorf("read applied restore marker: %w", err)
	}

	var applied AppliedRestore
	if err := json.Unmarshal(data, &applied); err != nil {
		return nil, fmt.Errorf("decode applied restore marker: %w", err)
	}

	if err := os.Remove(markerPath); err != nil {
		return nil, fmt.Errorf("remove applied restore marker: %w", err)
	}

	return &applied, nil
}
