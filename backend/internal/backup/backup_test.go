package backup

import (
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testOriginalAvatar = "original-avatar"
	testAvatarName     = "11111111-1111-1111-1111-111111111111.webp"
	testNewAvatarName  = "22222222-2222-2222-2222-222222222222.webp"
	testOldConfig      = "old-config"
	testOldAvatar      = "old-avatar"
)

type testEnv struct {
	dataDir string
	dbPath  string
	db      *sql.DB
	queries *sqlc.Queries
	manager *Manager
	avatar  string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()

	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, database.DatabaseFile)

	db, err := database.OpenPath(dbPath)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })

	for _, statement := range []string{
		`CREATE TABLE user (id TEXT PRIMARY KEY, name TEXT NOT NULL)`,
		`CREATE TABLE session (id TEXT PRIMARY KEY, user_id TEXT NOT NULL)`,
	} {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("prepare frontend table: %v", err)
		}
	}

	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate database: %v", err)
	}

	if _, err := db.ExecContext(t.Context(), `INSERT INTO user (id, name) VALUES ('user-1', 'Original')`); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dataDir, "config.yaml"), []byte("cache:\n  dir: /cache\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	avatarName := testAvatarName

	avatarDir := filepath.Join(dataDir, "avatars")
	if err := os.MkdirAll(avatarDir, 0o700); err != nil {
		t.Fatalf("create avatars directory: %v", err)
	}

	if err := os.WriteFile(filepath.Join(avatarDir, avatarName), []byte(testOriginalAvatar), 0o600); err != nil {
		t.Fatalf("write avatar: %v", err)
	}

	queries := sqlc.New(db)
	log := slog.New(slog.DiscardHandler)

	return &testEnv{
		dataDir: dataDir,
		dbPath:  dbPath,
		db:      db,
		queries: queries,
		manager: NewManager(db, queries, dataDir, log, nil),
		avatar:  "avatars/" + avatarName,
	}
}

type testArchiveEntry struct {
	header tar.Header
	data   []byte
}

func readArchiveEntries(t *testing.T, archivePath string) []testArchiveEntry {
	t.Helper()

	f, err := os.Open(archivePath) //nolint:gosec // Test path lives under t.TempDir().
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("open gzip stream: %v", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)

	var entries []testArchiveEntry

	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			t.Fatalf("read archive entry: %v", err)
		}

		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read archive entry %s: %v", header.Name, err)
		}

		entries = append(entries, testArchiveEntry{header: *header, data: data})
	}

	return entries
}

func writeArchiveEntries(t *testing.T, archivePath string, entries []testArchiveEntry) {
	t.Helper()

	f, err := os.OpenFile(archivePath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // Test path lives under t.TempDir().
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}

	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	for _, entry := range entries {
		header := entry.header
		header.Size = int64(len(entry.data))
		header.Format = tar.FormatUnknown
		header.PAXRecords = nil

		if err := tw.WriteHeader(&header); err != nil {
			t.Fatalf("write archive header %s: %v", header.Name, err)
		}

		if _, err := tw.Write(entry.data); err != nil {
			t.Fatalf("write archive data %s: %v", header.Name, err)
		}
	}

	if err := tw.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}

	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip writer: %v", err)
	}

	if err := f.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}
}

func readTestFile(t *testing.T, path string) []byte {
	t.Helper()

	data, err := os.ReadFile(path) //nolint:gosec // Test path lives under t.TempDir().
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	return data
}

func encodeArchiveEntries(t *testing.T, entries []testArchiveEntry) []byte {
	t.Helper()

	path := filepath.Join(t.TempDir(), "archive.tar.gz")
	writeArchiveEntries(t, path, entries)

	data, err := os.ReadFile(path) //nolint:gosec // Test path lives under t.TempDir().
	if err != nil {
		t.Fatalf("read encoded archive: %v", err)
	}

	return data
}

func archiveWithTrailingData(t *testing.T, archive []byte, trailing int) []byte {
	t.Helper()

	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatalf("open gzip stream: %v", err)
	}

	raw, err := io.ReadAll(gz)
	if err != nil {
		t.Fatalf("read gzip stream: %v", err)
	}

	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip stream: %v", err)
	}

	var buf bytes.Buffer

	zw := gzip.NewWriter(&buf)

	if _, err := zw.Write(raw); err != nil {
		t.Fatalf("write archive: %v", err)
	}

	if _, err := zw.Write(bytes.Repeat([]byte("x"), trailing)); err != nil {
		t.Fatalf("write trailing data: %v", err)
	}

	if err := zw.Close(); err != nil {
		t.Fatalf("close gzip writer: %v", err)
	}

	return buf.Bytes()
}

func replaceEntryData(entries []testArchiveEntry, name string, data []byte) []testArchiveEntry {
	for i := range entries {
		if entries[i].header.Name == name {
			cloned := append([]testArchiveEntry(nil), entries...)
			cloned[i].data = data

			return cloned
		}
	}

	return entries
}

func removeEntry(entries []testArchiveEntry, name string) []testArchiveEntry {
	filtered := make([]testArchiveEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.header.Name != name {
			filtered = append(filtered, entry)
		}
	}

	return filtered
}

func extractEntryData(entries []testArchiveEntry, name string) []byte {
	for _, entry := range entries {
		if entry.header.Name == name {
			return entry.data
		}
	}

	return nil
}

func snapshotUser(t *testing.T, dbBytes []byte) string {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "snapshot.db")
	if err := os.WriteFile(dbPath, dbBytes, 0o600); err != nil {
		t.Fatalf("write snapshot database: %v", err)
	}

	db, err := database.OpenPath(dbPath)
	if err != nil {
		t.Fatalf("open snapshot database: %v", err)
	}
	defer func() { _ = db.Close() }()

	var name string
	if err := db.QueryRowContext(t.Context(), `SELECT name FROM user WHERE id = 'user-1'`).Scan(&name); err != nil {
		t.Fatalf("query snapshot user: %v", err)
	}

	return name
}

//nolint:paralleltest,gocyclo // Shares goose migration globals; covers full archive creation and contents.
func TestCreate(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	info, err := env.manager.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if !backupFilenamePattern.MatchString(info.Filename) {
		t.Fatalf("filename = %q, want generated backup filename", info.Filename)
	}

	if info.SizeBytes <= 0 {
		t.Fatalf("size = %d, want positive", info.SizeBytes)
	}

	if info.CreatedAt.IsZero() {
		t.Fatal("created_at is zero")
	}

	backupPath := filepath.Join(env.dataDir, "backups", info.Filename)

	fileInfo, err := os.Stat(backupPath)
	if err != nil {
		t.Fatalf("stat backup: %v", err)
	}

	if fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 600", fileInfo.Mode().Perm())
	}

	entries := readArchiveEntries(t, backupPath)

	manifestData := extractEntryData(entries, "manifest.json")
	if manifestData == nil {
		t.Fatal("archive is missing manifest.json")
	}

	var manifest archiveManifest
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}

	latest, err := database.LatestMigrationVersion()
	if err != nil {
		t.Fatalf("LatestMigrationVersion: %v", err)
	}

	if manifest.FormatVersion != FormatVersion {
		t.Fatalf("format_version = %d, want %d", manifest.FormatVersion, FormatVersion)
	}

	if manifest.SchemaVersion != latest {
		t.Fatalf("schema_version = %d, want %d", manifest.SchemaVersion, latest)
	}

	if got := string(extractEntryData(entries, "config.yaml")); got != "cache:\n  dir: /cache\n" {
		t.Fatalf("config.yaml = %q", got)
	}

	if got := string(extractEntryData(entries, env.avatar)); got != testOriginalAvatar {
		t.Fatalf("avatar = %q", got)
	}

	if extractEntryData(entries, "avatars/") == nil {
		found := false

		for _, entry := range entries {
			if entry.header.Name == "avatars/" && entry.header.Typeflag == tar.TypeDir {
				found = true
			}
		}

		if !found {
			t.Fatal("archive is missing avatars directory entry")
		}
	}

	if got := snapshotUser(t, extractEntryData(entries, "shoka.db")); got != "Original" {
		t.Fatalf("snapshot user = %q, want Original", got)
	}

	if _, err := validateArchive(ctx, backupPath, t.TempDir()); err != nil {
		t.Fatalf("validateArchive: %v", err)
	}

	backups, pending, err := env.manager.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	if len(backups) != 1 || backups[0].Filename != info.Filename {
		t.Fatalf("List backups = %+v, want only %s", backups, info.Filename)
	}

	if pending != nil {
		t.Fatalf("pending = %+v, want nil", pending)
	}

	settings, err := env.manager.Settings(ctx)
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}

	if settings.LastRunAt == nil {
		t.Fatal("last_run_at was not set after Create")
	}
}

//nolint:paralleltest // Shares goose migration globals.
func TestCreateRetention(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	if _, err := env.manager.UpdateSettings(ctx, false, 3, 1, 2); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}

	created := make([]Info, 0, 3)

	for range 3 {
		info, err := env.manager.Create(ctx)
		if err != nil {
			t.Fatalf("Create: %v", err)
		}

		created = append(created, info)
	}

	backups, _, err := env.manager.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	if len(backups) != 2 {
		t.Fatalf("backup count = %d, want 2", len(backups))
	}

	present := make(map[string]bool, len(backups))
	for _, info := range backups {
		present[info.Filename] = true
	}

	if present[created[0].Filename] {
		t.Fatalf("oldest backup %s was not pruned", created[0].Filename)
	}

	for _, info := range created[1:] {
		if !present[info.Filename] {
			t.Fatalf("newer backup %s was pruned", info.Filename)
		}
	}
}

//nolint:paralleltest // Shares goose migration globals.
func TestPruneBackupsSkipsOnSettingsError(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	backupDir := env.manager.BackupDir()

	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatalf("create backup dir: %v", err)
	}

	base := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	for i := range 10 {
		name := backupFilename(base.Add(time.Duration(i)*time.Second), 0)

		if err := os.WriteFile(filepath.Join(backupDir, name), []byte("backup"), 0o600); err != nil {
			t.Fatalf("write backup %d: %v", i, err)
		}
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()

	env.manager.pruneBackups(canceled)

	entries, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatalf("read backup dir: %v", err)
	}

	if len(entries) != 10 {
		t.Fatalf("backup count after failed settings read = %d, want 10", len(entries))
	}

	if _, err := env.db.ExecContext(ctx, `DELETE FROM backup_settings WHERE id = 1`); err != nil {
		t.Fatalf("delete backup settings: %v", err)
	}

	env.manager.pruneBackups(ctx)

	entries, err = os.ReadDir(backupDir)
	if err != nil {
		t.Fatalf("read backup dir after default prune: %v", err)
	}

	if len(entries) != defaultRetentionCount {
		t.Fatalf("backup count with missing settings = %d, want %d", len(entries), defaultRetentionCount)
	}
}

//nolint:funlen,paralleltest,gocyclo // Shares goose migration globals; verifies the full restore lifecycle.
func TestStageAndApplyRestore(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	log := slog.New(slog.DiscardHandler)

	info, err := env.manager.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := env.db.ExecContext(ctx, `UPDATE user SET name = 'Mutated' WHERE id = 'user-1'`); err != nil {
		t.Fatalf("mutate user: %v", err)
	}

	if err := os.WriteFile(filepath.Join(env.dataDir, "config.yaml"), []byte("cache:\n  dir: /mutated\n"), 0o600); err != nil {
		t.Fatalf("mutate config: %v", err)
	}

	if err := os.WriteFile(filepath.Join(env.dataDir, env.avatar), []byte("mutated-avatar"), 0o600); err != nil {
		t.Fatalf("mutate avatar: %v", err)
	}

	source, err := os.Open(filepath.Join(env.dataDir, "backups", info.Filename))
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}

	_, stageErr := env.manager.StageRestore(ctx, source, info.Filename)
	_ = source.Close()

	if stageErr != nil {
		t.Fatalf("StageRestore: %v", stageErr)
	}

	_, pending, err := env.manager.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	if pending == nil || pending.Filename != info.Filename {
		t.Fatalf("pending = %+v, want %s", pending, info.Filename)
	}

	if err := env.db.Close(); err != nil {
		t.Fatalf("close database before restore: %v", err)
	}

	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.WriteFile(filepath.Join(env.dataDir, database.DatabaseFile+suffix), []byte("stale"+suffix), 0o600); err != nil {
			t.Fatalf("write stale database sidecar %s: %v", suffix, err)
		}
	}

	applied, err := ApplyPending(env.dataDir, log)
	if err != nil {
		t.Fatalf("ApplyPending: %v", err)
	}

	if applied == nil || applied.Filename != info.Filename {
		t.Fatalf("applied = %+v, want %s", applied, info.Filename)
	}

	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(filepath.Join(env.dataDir, database.DatabaseFile+suffix)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("database sidecar %s still present after restore: %v", suffix, err)
		}
	}

	if _, err := os.Stat(filepath.Join(env.dataDir, "restore", "pending.tar.gz")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("pending archive still present: %v", err)
	}

	if _, err := os.Stat(filepath.Join(env.dataDir, "restore", "pending.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("pending metadata still present: %v", err)
	}

	restoredDB, err := database.OpenPath(env.dbPath)
	if err != nil {
		t.Fatalf("open restored database: %v", err)
	}
	defer func() { _ = restoredDB.Close() }()

	var userName string
	if err := restoredDB.QueryRowContext(ctx, `SELECT name FROM user WHERE id = 'user-1'`).Scan(&userName); err != nil {
		t.Fatalf("query restored user: %v", err)
	}

	if userName != "Original" {
		t.Fatalf("restored user = %q, want Original", userName)
	}

	configData, err := os.ReadFile(filepath.Join(env.dataDir, "config.yaml"))
	if err != nil {
		t.Fatalf("read restored config: %v", err)
	}

	if string(configData) != "cache:\n  dir: /cache\n" {
		t.Fatalf("restored config = %q", configData)
	}

	avatarData, err := os.ReadFile(filepath.Join(env.dataDir, env.avatar))
	if err != nil {
		t.Fatalf("read restored avatar: %v", err)
	}

	if string(avatarData) != testOriginalAvatar {
		t.Fatalf("restored avatar = %q", avatarData)
	}

	backups, pendingAfter, err := env.manager.List(ctx)
	if err != nil {
		t.Fatalf("List after restore: %v", err)
	}

	if pendingAfter != nil {
		t.Fatalf("pending after restore = %+v, want nil", pendingAfter)
	}

	safetyFilename := ""

	for _, backup := range backups {
		if backup.Filename != info.Filename {
			safetyFilename = backup.Filename

			break
		}
	}

	if safetyFilename == "" {
		t.Fatalf("no pre-restore safety backup found in %+v", backups)
	}

	safetyEntries := readArchiveEntries(t, filepath.Join(env.dataDir, "backups", safetyFilename))
	if got := snapshotUser(t, extractEntryData(safetyEntries, "shoka.db")); got != "Mutated" {
		t.Fatalf("safety backup user = %q, want Mutated", got)
	}

	marker, err := ConsumeAppliedRestore(env.dataDir)
	if err != nil {
		t.Fatalf("ConsumeAppliedRestore: %v", err)
	}

	if marker == nil || marker.Filename != info.Filename {
		t.Fatalf("applied marker = %+v, want %s", marker, info.Filename)
	}

	again, err := ConsumeAppliedRestore(env.dataDir)
	if err != nil {
		t.Fatalf("ConsumeAppliedRestore second call: %v", err)
	}

	if again != nil {
		t.Fatalf("second marker = %+v, want nil", again)
	}

	none, err := ApplyPending(env.dataDir, log)
	if err != nil {
		t.Fatalf("ApplyPending without pending: %v", err)
	}

	if none != nil {
		t.Fatalf("ApplyPending without pending = %+v, want nil", none)
	}
}

//nolint:gocyclo,paralleltest // Shares goose migration globals; asserts restored and preserved paths.
func TestApplyPendingWithoutConfigPreservesCurrentConfig(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	info, err := env.manager.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	entries := readArchiveEntries(t, filepath.Join(env.dataDir, "backups", info.Filename))
	archive := encodeArchiveEntries(t, removeEntry(entries, "config.yaml"))

	if _, err := env.manager.StageRestore(ctx, bytes.NewReader(archive), "restore.tar.gz"); err != nil {
		t.Fatalf("StageRestore: %v", err)
	}

	if _, err := env.db.ExecContext(ctx, `UPDATE user SET name = 'Mutated' WHERE id = 'user-1'`); err != nil {
		t.Fatalf("mutate user: %v", err)
	}

	if err := os.WriteFile(filepath.Join(env.dataDir, "config.yaml"), []byte("mutated-config"), 0o600); err != nil {
		t.Fatalf("mutate config: %v", err)
	}

	if err := os.WriteFile(filepath.Join(env.dataDir, env.avatar), []byte("mutated-avatar"), 0o600); err != nil {
		t.Fatalf("mutate avatar: %v", err)
	}

	if err := env.db.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	applied, err := ApplyPending(env.dataDir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("ApplyPending: %v", err)
	}

	if applied == nil {
		t.Fatal("ApplyPending applied = nil, want restore")
	}

	restoredDB, err := database.OpenPath(env.dbPath)
	if err != nil {
		t.Fatalf("open restored database: %v", err)
	}
	defer func() { _ = restoredDB.Close() }()

	var userName string
	if err := restoredDB.QueryRowContext(ctx, `SELECT name FROM user WHERE id = 'user-1'`).Scan(&userName); err != nil {
		t.Fatalf("query restored user: %v", err)
	}

	if userName != "Original" {
		t.Fatalf("restored user = %q, want Original", userName)
	}

	configData, err := os.ReadFile(filepath.Join(env.dataDir, "config.yaml"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}

	if string(configData) != "mutated-config" {
		t.Fatalf("config after restore = %q, want mutated-config", configData)
	}

	avatarData, err := os.ReadFile(filepath.Join(env.dataDir, env.avatar))
	if err != nil {
		t.Fatalf("read avatar: %v", err)
	}

	if string(avatarData) != testOriginalAvatar {
		t.Fatalf("avatar after restore = %q, want %s", avatarData, testOriginalAvatar)
	}
}

//nolint:paralleltest // Shares goose migration globals.
func TestApplyPendingWithoutAvatarsCreatesEmptyDirectory(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	info, err := env.manager.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	entries := readArchiveEntries(t, filepath.Join(env.dataDir, "backups", info.Filename))
	archive := encodeArchiveEntries(t, removeEntry(entries, env.avatar))

	if _, err := env.manager.StageRestore(ctx, bytes.NewReader(archive), "restore.tar.gz"); err != nil {
		t.Fatalf("StageRestore: %v", err)
	}

	if err := env.db.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	applied, err := ApplyPending(env.dataDir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("ApplyPending: %v", err)
	}

	if applied == nil {
		t.Fatal("ApplyPending applied = nil, want restore")
	}

	avatarEntries, err := os.ReadDir(filepath.Join(env.dataDir, "avatars"))
	if err != nil {
		t.Fatalf("read avatars directory: %v", err)
	}

	if len(avatarEntries) != 0 {
		t.Fatalf("avatars directory entries = %d, want empty", len(avatarEntries))
	}
}

//nolint:gocyclo,paralleltest // Shares goose migration globals; asserts safety-backup abort behavior.
func TestApplyPendingSafetyBackupFailurePreservesState(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	info, err := env.manager.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := env.manager.StageExistingRestore(ctx, info.Filename); err != nil {
		t.Fatalf("StageExistingRestore: %v", err)
	}

	if _, err := env.db.ExecContext(ctx, `UPDATE user SET name = 'Current' WHERE id = 'user-1'`); err != nil {
		t.Fatalf("mutate user: %v", err)
	}

	if err := os.WriteFile(filepath.Join(env.dataDir, "config.yaml"), []byte("current-config"), 0o600); err != nil {
		t.Fatalf("mutate config: %v", err)
	}

	if err := os.WriteFile(filepath.Join(env.dataDir, env.avatar), []byte("current-avatar"), 0o600); err != nil {
		t.Fatalf("mutate avatar: %v", err)
	}

	if err := env.db.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	restoreDir := filepath.Join(env.dataDir, "restore")
	archiveBefore := readTestFile(t, filepath.Join(restoreDir, pendingArchiveName))
	metadataBefore := readTestFile(t, filepath.Join(restoreDir, pendingMetadataName))

	backupsDir := filepath.Join(env.dataDir, "backups")
	if err := os.Rename(backupsDir, filepath.Join(env.dataDir, "backups-saved")); err != nil {
		t.Fatalf("move backups directory: %v", err)
	}

	if err := os.WriteFile(backupsDir, []byte("blocker"), 0o600); err != nil {
		t.Fatalf("block backups directory: %v", err)
	}

	applied, err := ApplyPending(env.dataDir, slog.New(slog.DiscardHandler))
	if err == nil || applied != nil {
		t.Fatalf("ApplyPending = (%+v, %v), want error and nil applied", applied, err)
	}

	currentDB, err := database.OpenPath(env.dbPath)
	if err != nil {
		t.Fatalf("open current database: %v", err)
	}
	defer func() { _ = currentDB.Close() }()

	var userName string
	if err := currentDB.QueryRowContext(ctx, `SELECT name FROM user WHERE id = 'user-1'`).Scan(&userName); err != nil {
		t.Fatalf("query current user: %v", err)
	}

	if userName != "Current" {
		t.Fatalf("current user = %q, want Current", userName)
	}

	configData, err := os.ReadFile(filepath.Join(env.dataDir, "config.yaml"))
	if err != nil {
		t.Fatalf("read current config: %v", err)
	}

	if string(configData) != "current-config" {
		t.Fatalf("current config = %q, want current-config", configData)
	}

	avatarData, err := os.ReadFile(filepath.Join(env.dataDir, env.avatar))
	if err != nil {
		t.Fatalf("read current avatar: %v", err)
	}

	if string(avatarData) != "current-avatar" {
		t.Fatalf("current avatar = %q, want current-avatar", avatarData)
	}

	archiveAfter := readTestFile(t, filepath.Join(restoreDir, pendingArchiveName))
	if !bytes.Equal(archiveBefore, archiveAfter) {
		t.Fatal("pending archive changed after safety backup failure")
	}

	metadataAfter := readTestFile(t, filepath.Join(restoreDir, pendingMetadataName))

	if !bytes.Equal(metadataBefore, metadataAfter) {
		t.Fatal("pending metadata changed after safety backup failure")
	}
}

//nolint:gocyclo,paralleltest // Shares goose migration globals; asserts corrupted-archive abort behavior.
func TestApplyPendingRejectsCorruptedPendingArchive(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	info, err := env.manager.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := env.manager.StageExistingRestore(ctx, info.Filename); err != nil {
		t.Fatalf("StageExistingRestore: %v", err)
	}

	restoreDir := filepath.Join(env.dataDir, "restore")
	metadataBefore := readTestFile(t, filepath.Join(restoreDir, pendingMetadataName))

	corruptArchive := []byte("not a backup archive")
	if err := os.WriteFile(filepath.Join(restoreDir, pendingArchiveName), corruptArchive, 0o600); err != nil {
		t.Fatalf("corrupt pending archive: %v", err)
	}

	if err := env.db.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	applied, err := ApplyPending(env.dataDir, slog.New(slog.DiscardHandler))
	if err == nil || applied != nil {
		t.Fatalf("ApplyPending = (%+v, %v), want error and nil applied", applied, err)
	}

	archiveAfter := readTestFile(t, filepath.Join(restoreDir, pendingArchiveName))
	if !bytes.Equal(corruptArchive, archiveAfter) {
		t.Fatal("corrupted pending archive changed after failed apply")
	}

	metadataAfter := readTestFile(t, filepath.Join(restoreDir, pendingMetadataName))

	if !bytes.Equal(metadataBefore, metadataAfter) {
		t.Fatal("pending metadata changed after corrupted archive failure")
	}

	configData, err := os.ReadFile(filepath.Join(env.dataDir, "config.yaml"))
	if err != nil {
		t.Fatalf("read current config: %v", err)
	}

	if string(configData) != "cache:\n  dir: /cache\n" {
		t.Fatalf("current config = %q, want original config", configData)
	}

	avatarData, err := os.ReadFile(filepath.Join(env.dataDir, env.avatar))
	if err != nil {
		t.Fatalf("read current avatar: %v", err)
	}

	if string(avatarData) != testOriginalAvatar {
		t.Fatalf("current avatar = %q, want %s", avatarData, testOriginalAvatar)
	}

	backups, err := os.ReadDir(filepath.Join(env.dataDir, "backups"))
	if err != nil {
		t.Fatalf("read backups directory: %v", err)
	}

	if len(backups) != 1 {
		t.Fatalf("backup archives after failed validation = %d, want 1", len(backups))
	}
}

//nolint:paralleltest // Shares goose migration globals.
func TestListAndPendingIgnoreOrphanMetadata(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	restoreDir := filepath.Join(env.dataDir, "restore")

	if err := os.MkdirAll(restoreDir, 0o700); err != nil {
		t.Fatalf("create restore dir: %v", err)
	}

	if err := os.WriteFile(filepath.Join(restoreDir, pendingMetadataName), []byte(`{"filename":"orphan.tar.gz"}`), 0o600); err != nil {
		t.Fatalf("write orphan metadata: %v", err)
	}

	_, pending, err := env.manager.List(ctx)
	if err != nil {
		t.Fatalf("List with orphan metadata: %v", err)
	}

	if pending != nil {
		t.Fatalf("List pending = %+v, want nil for metadata without archive", pending)
	}

	applied, err := ApplyPending(env.dataDir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("ApplyPending with orphan metadata: %v", err)
	}

	if applied != nil {
		t.Fatalf("ApplyPending with orphan metadata = %+v, want nil", applied)
	}

	if err := os.Remove(filepath.Join(restoreDir, pendingMetadataName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("remove orphan metadata: %v", err)
	}

	if err := os.WriteFile(filepath.Join(restoreDir, pendingArchiveName), []byte("archive"), 0o600); err != nil {
		t.Fatalf("write pending archive: %v", err)
	}

	_, pending, err = env.manager.List(ctx)
	if err != nil {
		t.Fatalf("List with archive without metadata: %v", err)
	}

	if pending == nil || pending.Filename != pendingArchiveName {
		t.Fatalf("List pending = %+v, want fallback filename %q", pending, pendingArchiveName)
	}
}

//nolint:paralleltest // Shares goose migration globals.
func TestEnsureSafetyBackupReusesSamePendingBackup(t *testing.T) {
	env := newTestEnv(t)
	if err := env.db.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	log := slog.New(slog.DiscardHandler)
	ctx := t.Context()
	pending := &PendingRestore{
		Filename: "restore.tar.gz",
		StagedAt: time.Now().UTC().Truncate(time.Second),
	}

	if err := ensureSafetyBackup(ctx, env.dataDir, pending, log); err != nil {
		t.Fatalf("ensureSafetyBackup first call: %v", err)
	}

	countBackups := func() int {
		t.Helper()

		entries, err := os.ReadDir(filepath.Join(env.dataDir, "backups"))
		if err != nil {
			t.Fatalf("read backup dir: %v", err)
		}

		count := 0

		for _, entry := range entries {
			if backupFilenamePattern.MatchString(entry.Name()) {
				count++
			}
		}

		return count
	}

	if got := countBackups(); got != 1 {
		t.Fatalf("backup count after first safety backup = %d, want 1", got)
	}

	if err := ensureSafetyBackup(ctx, env.dataDir, pending, log); err != nil {
		t.Fatalf("ensureSafetyBackup second call: %v", err)
	}

	if got := countBackups(); got != 1 {
		t.Fatalf("backup count after reused safety backup = %d, want 1", got)
	}

	updated := *pending
	updated.StagedAt = updated.StagedAt.Add(time.Second)

	if err := ensureSafetyBackup(ctx, env.dataDir, &updated, log); err != nil {
		t.Fatalf("ensureSafetyBackup new pending: %v", err)
	}

	if got := countBackups(); got != 2 {
		t.Fatalf("backup count after new pending = %d, want 2", got)
	}
}

func TestFinalizeRestoreCleansUpAfterMarkerFailure(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	restoreDir := filepath.Join(dataDir, "restore")

	if err := os.MkdirAll(restoreDir, 0o700); err != nil {
		t.Fatalf("create restore dir: %v", err)
	}

	for _, name := range []string{pendingArchiveName, pendingMetadataName, safetyBackupMarkerName} {
		if err := os.WriteFile(filepath.Join(restoreDir, name), []byte("x"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	// A directory at the marker path makes writeJSONAtomic's rename fail.
	if err := os.MkdirAll(filepath.Join(restoreDir, appliedMarkerName), 0o700); err != nil {
		t.Fatalf("create blocking marker dir: %v", err)
	}

	oldDir := t.TempDir()
	install := &restoreInstall{dataDir: dataDir, oldDir: oldDir}

	applied, err := finalizeRestore(restoreDir, "restore.tar.gz", install, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("finalizeRestore: %v", err)
	}

	if applied == nil || applied.Filename != "restore.tar.gz" {
		t.Fatalf("finalizeRestore applied = %+v, want restore.tar.gz", applied)
	}

	for _, name := range []string{pendingArchiveName, pendingMetadataName, safetyBackupMarkerName} {
		if _, err := os.Stat(filepath.Join(restoreDir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s still exists after finalize: %v", name, err)
		}
	}

	if _, err := os.Stat(oldDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("old restore dir still exists: %v", err)
	}
}

//nolint:gocyclo // Covers pending cleanup, rollback, and metadata preservation assertions.
func TestFinalizeRestoreRollsBackWhenPendingArchiveRemovalFails(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	restoreDir := filepath.Join(dataDir, "restore")

	if err := os.MkdirAll(filepath.Join(restoreDir, pendingArchiveName, "blocker"), 0o700); err != nil {
		t.Fatalf("create blocking pending archive: %v", err)
	}

	for _, name := range []string{pendingMetadataName, safetyBackupMarkerName} {
		if err := os.WriteFile(filepath.Join(restoreDir, name), []byte("x"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	oldDir := filepath.Join(restoreDir, "old-data")
	if err := os.MkdirAll(filepath.Join(oldDir, "avatars"), 0o700); err != nil {
		t.Fatalf("create old avatars: %v", err)
	}

	if err := os.WriteFile(filepath.Join(oldDir, "avatars", testAvatarName), []byte("old"), 0o600); err != nil {
		t.Fatalf("write old avatar: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(dataDir, "avatars"), 0o700); err != nil {
		t.Fatalf("create current avatars: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dataDir, "avatars", testAvatarName), []byte("new"), 0o600); err != nil {
		t.Fatalf("write new avatar: %v", err)
	}

	install := &restoreInstall{
		dataDir:       dataDir,
		oldDir:        oldDir,
		placedAvatars: true,
		savedAvatars:  true,
	}

	applied, err := finalizeRestore(restoreDir, "restore.tar.gz", install, slog.New(slog.DiscardHandler))
	if err == nil {
		t.Fatal("finalizeRestore succeeded, want pending archive removal error")
	}

	if applied != nil {
		t.Fatalf("finalizeRestore applied = %+v, want nil", applied)
	}

	avatarData, err := os.ReadFile(filepath.Join(dataDir, "avatars", testAvatarName)) //nolint:gosec // Test path lives under t.TempDir().
	if err != nil {
		t.Fatalf("read rolled-back avatar: %v", err)
	}

	if string(avatarData) != "old" {
		t.Fatalf("rolled-back avatar = %q, want old", avatarData)
	}

	for _, name := range []string{pendingMetadataName, safetyBackupMarkerName} {
		if _, err := os.Stat(filepath.Join(restoreDir, name)); err != nil {
			t.Fatalf("%s was removed after failed pending archive removal: %v", name, err)
		}
	}

	if _, err := os.Stat(filepath.Join(restoreDir, appliedMarkerName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("applied marker exists after rollback: %v", err)
	}
}

//nolint:gocyclo // Covers pending retirement sync failure and rollback assertions.
func TestFinalizeRestoreRollsBackWhenPendingRetirementSyncFails(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	restoreDir := filepath.Join(dataDir, "restore")

	if err := os.MkdirAll(restoreDir, 0o700); err != nil {
		t.Fatalf("create restore dir: %v", err)
	}

	for _, name := range []string{pendingArchiveName, pendingMetadataName, safetyBackupMarkerName} {
		if err := os.WriteFile(filepath.Join(restoreDir, name), []byte("x"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	oldDir := filepath.Join(restoreDir, "old-state")
	if err := os.MkdirAll(filepath.Join(oldDir, "avatars"), 0o700); err != nil {
		t.Fatalf("create old avatars: %v", err)
	}

	if err := os.WriteFile(filepath.Join(oldDir, "avatars", testAvatarName), []byte("old"), 0o600); err != nil {
		t.Fatalf("write old avatar: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(dataDir, "avatars"), 0o700); err != nil {
		t.Fatalf("create current avatars: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dataDir, "avatars", testAvatarName), []byte("new"), 0o600); err != nil {
		t.Fatalf("write new avatar: %v", err)
	}

	install := &restoreInstall{
		dataDir:       dataDir,
		oldDir:        oldDir,
		placedAvatars: true,
		savedAvatars:  true,
		syncDir: func(path string) error {
			if path == restoreDir {
				return errors.New("restore directory sync blocked")
			}

			return syncDirectory(path)
		},
	}

	applied, err := finalizeRestore(restoreDir, "restore.tar.gz", install, slog.New(slog.DiscardHandler))
	if err == nil || applied != nil {
		t.Fatalf("finalizeRestore = (%+v, %v), want error and nil applied", applied, err)
	}

	for _, name := range []string{pendingArchiveName, pendingMetadataName, safetyBackupMarkerName} {
		if _, err := os.Stat(filepath.Join(restoreDir, name)); err != nil {
			t.Fatalf("%s was not restored after sync failure: %v", name, err)
		}
	}

	avatarData, err := os.ReadFile(filepath.Join(dataDir, "avatars", testAvatarName)) //nolint:gosec // Test path lives under t.TempDir().
	if err != nil {
		t.Fatalf("read rolled-back avatar: %v", err)
	}

	if string(avatarData) != "old" {
		t.Fatalf("rolled-back avatar = %q, want old", avatarData)
	}

	if _, err := os.Stat(oldDir); err != nil {
		t.Fatalf("old restore dir was removed after pending rollback sync failure: %v", err)
	}
}

func TestFinalizeRestorePreservesOldDirWhenRollbackSyncFails(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	restoreDir := filepath.Join(dataDir, "restore")
	oldDir := filepath.Join(restoreDir, "old-state")

	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		t.Fatalf("create old dir: %v", err)
	}

	install := &restoreInstall{
		dataDir: dataDir,
		oldDir:  oldDir,
		syncDir: func(string) error {
			return errors.New("sync blocked")
		},
	}

	applied, err := finalizeRestore(restoreDir, "restore.tar.gz", install, slog.New(slog.DiscardHandler))
	if err == nil || applied != nil {
		t.Fatalf("finalizeRestore = (%+v, %v), want error and nil applied", applied, err)
	}

	if _, err := os.Stat(oldDir); err != nil {
		t.Fatalf("old restore dir was removed after rollback sync failure: %v", err)
	}
}

func TestFinalizeRestorePreservesOldDirWhenRollbackFails(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	restoreDir := filepath.Join(dataDir, "restore")

	if err := os.MkdirAll(filepath.Join(restoreDir, pendingArchiveName, "blocker"), 0o700); err != nil {
		t.Fatalf("create blocking pending archive: %v", err)
	}

	oldDir := filepath.Join(restoreDir, "old-data")
	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		t.Fatalf("create old dir: %v", err)
	}

	install := &restoreInstall{
		dataDir:       dataDir,
		oldDir:        oldDir,
		placedAvatars: true,
		savedAvatars:  true,
	}

	if _, err := finalizeRestore(restoreDir, "restore.tar.gz", install, slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("finalizeRestore succeeded, want rollback failure")
	}

	if _, err := os.Stat(oldDir); err != nil {
		t.Fatalf("old restore dir was removed after failed rollback: %v", err)
	}
}

func TestWriteArchiveEnforcesConfigLimitDuringWrite(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	snapshotPath := filepath.Join(dataDir, "snapshot.db")

	if err := os.WriteFile(snapshotPath, []byte("snapshot"), 0o600); err != nil {
		t.Fatalf("write snapshot: %v", err)
	}

	config := bytes.Repeat([]byte("a"), MaxConfigBytes+1)
	if err := os.WriteFile(filepath.Join(dataDir, "config.yaml"), config, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	err := writeArchive(io.Discard, []byte(`{"format_version":1}`), snapshotPath, dataDir, time.Now())
	if err == nil || !strings.Contains(err.Error(), "config.yaml exceeds") {
		t.Fatalf("writeArchive error = %v, want config.yaml size error", err)
	}
}

func TestWriteAvatarsEnforcesRemainingLimit(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	avatarDir := filepath.Join(dataDir, "avatars")

	if err := os.MkdirAll(avatarDir, 0o700); err != nil {
		t.Fatalf("create avatar dir: %v", err)
	}

	avatarName := testAvatarName
	if err := os.WriteFile(filepath.Join(avatarDir, avatarName), []byte("0123456789"), 0o600); err != nil {
		t.Fatalf("write avatar: %v", err)
	}

	var buf bytes.Buffer

	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	defer func() {
		_ = tw.Close()
		_ = gz.Close()
	}()

	err := writeAvatars(tw, dataDir, time.Now(), 4)
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("writeAvatars error = %v, want size limit error", err)
	}
}

func TestResolveAvatarDirRelativeOverride(t *testing.T) {
	dataDir := t.TempDir()

	t.Setenv("AVATAR_DIR", "")

	if got := resolveAvatarDir(dataDir); got != filepath.Join(dataDir, "avatars") {
		t.Fatalf("default resolveAvatarDir = %q, want %q", got, filepath.Join(dataDir, "avatars"))
	}

	t.Setenv("AVATAR_DIR", "custom/avatars")

	if got := resolveAvatarDir(dataDir); got != filepath.Join(dataDir, "custom", "avatars") {
		t.Fatalf("relative resolveAvatarDir = %q, want %q", got, filepath.Join(dataDir, "custom", "avatars"))
	}
}

//nolint:gocyclo // Covers temp/invalid-name filtering and tar entry assertions.
func TestWriteAvatarsSkipsTempAndInvalidNames(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	avatarDir := filepath.Join(dataDir, "avatars")

	if err := os.MkdirAll(avatarDir, 0o700); err != nil {
		t.Fatalf("create avatar dir: %v", err)
	}

	for name, content := range map[string]string{
		testAvatarName:          "valid-avatar",
		testAvatarName + ".tmp": "partial-upload",
		"avatar.webp":           "legacy-avatar",
	} {
		if err := os.WriteFile(filepath.Join(avatarDir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	var buf bytes.Buffer

	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	if err := writeAvatars(tw, dataDir, time.Now(), 1024); err != nil {
		t.Fatalf("writeAvatars: %v", err)
	}

	if err := tw.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}

	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip writer: %v", err)
	}

	gzReader, err := gzip.NewReader(&buf)
	if err != nil {
		t.Fatalf("open gzip stream: %v", err)
	}
	defer func() { _ = gzReader.Close() }()

	tr := tar.NewReader(gzReader)
	entries := make(map[string]string)

	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			t.Fatalf("read tar entry: %v", err)
		}

		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read tar entry %s: %v", header.Name, err)
		}

		entries[header.Name] = string(data)
	}

	if len(entries) != 2 || entries["avatars/"+testAvatarName] != "valid-avatar" {
		t.Fatalf("archive avatar entries = %#v, want only valid avatar", entries)
	}
}

func TestReadAvatarSnapshotSkipsVanishedFile(t *testing.T) {
	t.Parallel()

	_, _, ok, err := readAvatarSnapshot(filepath.Join(t.TempDir(), testAvatarName), 1024)
	if err != nil {
		t.Fatalf("readAvatarSnapshot error = %v, want nil", err)
	}

	if ok {
		t.Fatal("readAvatarSnapshot ok = true, want false for vanished file")
	}
}

func TestEnsureDirectorySyncsCreatedParents(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	target := filepath.Join(root, "a", "b", "c")

	var synced []string

	syncFn := func(dir string) error {
		synced = append(synced, dir)

		return nil
	}

	if err := ensureDirectoryWithSync(target, 0o700, syncFn); err != nil {
		t.Fatalf("ensureDirectoryWithSync: %v", err)
	}

	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		t.Fatalf("target directory stat = (%v, %v), want directory", info, err)
	}

	wantSynced := []string{root, filepath.Join(root, "a"), filepath.Join(root, "a", "b")}
	if len(synced) != len(wantSynced) {
		t.Fatalf("synced directories = %v, want %v", synced, wantSynced)
	}

	for i, want := range wantSynced {
		if synced[i] != want {
			t.Fatalf("synced[%d] = %q, want %q", i, synced[i], want)
		}
	}

	synced = nil

	if err := ensureDirectoryWithSync(target, 0o700, syncFn); err != nil {
		t.Fatalf("ensureDirectoryWithSync existing: %v", err)
	}

	wantParent := filepath.Join(root, "a", "b")
	if len(synced) != 1 || synced[0] != wantParent {
		t.Fatalf("existing directory synced = %v, want [%s]", synced, wantParent)
	}
}

func TestEnsureDirectoryReturnsParentSyncError(t *testing.T) {
	t.Parallel()

	target := filepath.Join(t.TempDir(), "a", "b")

	err := ensureDirectoryWithSync(target, 0o700, func(string) error {
		return errors.New("sync blocked")
	})
	if err == nil || !strings.Contains(err.Error(), "sync parent directory") {
		t.Fatalf("ensureDirectoryWithSync error = %v, want parent sync error", err)
	}
}

func TestExtractArchiveClassifiesSourceReadErrorAsOperational(t *testing.T) {
	t.Parallel()

	archivePath := filepath.Join(t.TempDir(), "archive.tar.gz")
	if err := os.Mkdir(archivePath, 0o700); err != nil {
		t.Fatalf("create directory archive path: %v", err)
	}

	_, err := extractArchiveLimited(archivePath, extractTargets{}, archiveDecompressedLimit())
	if err == nil {
		t.Fatal("extractArchiveLimited succeeded, want source read error")
	}

	if errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("extractArchiveLimited error = %v, want operational error", err)
	}
}

//nolint:paralleltest // Shares goose migration globals.
func TestCancelRestoreRemovesStagedFilesAndMarker(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	info, err := env.manager.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := env.manager.StageExistingRestore(ctx, info.Filename); err != nil {
		t.Fatalf("StageExistingRestore: %v", err)
	}

	restoreDir := filepath.Join(env.dataDir, "restore")
	if err := os.WriteFile(filepath.Join(restoreDir, safetyBackupMarkerName), []byte("{}"), 0o600); err != nil {
		t.Fatalf("write safety marker: %v", err)
	}

	existed, err := env.manager.CancelRestore(ctx)
	if err != nil {
		t.Fatalf("CancelRestore: %v", err)
	}

	if !existed {
		t.Fatal("CancelRestore existed = false, want true")
	}

	for _, name := range []string{pendingArchiveName, pendingMetadataName, safetyBackupMarkerName} {
		if _, err := os.Stat(filepath.Join(restoreDir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s still exists after cancel: %v", name, err)
		}
	}

	_, pending, err := env.manager.List(ctx)
	if err != nil {
		t.Fatalf("List after cancel: %v", err)
	}

	if pending != nil {
		t.Fatalf("pending after cancel = %+v, want nil", pending)
	}
}

//nolint:paralleltest // Shares goose migration globals.
func TestCancelRestorePreservesMetadataWhenArchiveRemovalFails(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	restoreDir := filepath.Join(env.dataDir, "restore")

	if err := os.MkdirAll(filepath.Join(restoreDir, pendingArchiveName, "blocker"), 0o700); err != nil {
		t.Fatalf("create blocking pending archive: %v", err)
	}

	for _, name := range []string{pendingMetadataName, safetyBackupMarkerName} {
		if err := os.WriteFile(filepath.Join(restoreDir, name), []byte("x"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	existed, err := env.manager.CancelRestore(ctx)
	if err == nil {
		t.Fatal("CancelRestore succeeded, want archive removal error")
	}

	if existed {
		t.Fatal("CancelRestore existed = true, want false")
	}

	for _, name := range []string{pendingMetadataName, safetyBackupMarkerName} {
		if _, err := os.Stat(filepath.Join(restoreDir, name)); err != nil {
			t.Fatalf("%s was removed after failed archive removal: %v", name, err)
		}
	}
}

func TestMaxBytesWriterRejectsOverflow(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	writer := &maxBytesWriter{w: &buf, limit: 4}

	if n, err := writer.Write([]byte("abc")); err != nil || n != 3 {
		t.Fatalf("first Write = (%d, %v), want (3, nil)", n, err)
	}

	n, err := writer.Write([]byte("def"))
	if n != 1 || !errors.Is(err, ErrArchiveTooLarge) {
		t.Fatalf("overflow Write = (%d, %v), want (1, ErrArchiveTooLarge)", n, err)
	}

	if buf.String() != "abcd" {
		t.Fatalf("written output = %q, want abcd", buf.String())
	}
}

func TestInvalidArchiveMessage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "safe detail",
			err:  invalidArchive(errors.New("backup was created by a newer Shoka version")),
			want: "backup was created by a newer Shoka version",
		},
		{
			name: "path detail falls back",
			err:  invalidArchive(errors.New("open backup database: /tmp/secret/shoka.db")),
			want: ErrInvalidArchive.Error(),
		},
		{
			name: "validation temp detail falls back",
			err:  invalidArchive(errors.New("write .validate-123.db: unexpected EOF")),
			want: ErrInvalidArchive.Error(),
		},
		{
			name: "unrelated error falls back",
			err:  errors.New("boom"),
			want: ErrInvalidArchive.Error(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := InvalidArchiveMessage(tt.err); got != tt.want {
				t.Fatalf("InvalidArchiveMessage(%v) = %q, want %q", tt.err, got, tt.want)
			}
		})
	}
}

func TestArchiveScanRejectsExtractedSizeOverflow(t *testing.T) {
	t.Parallel()

	scan := archiveScan{seen: make(map[string]struct{})}
	header := &tar.Header{
		Name:     "avatars/" + testAvatarName,
		Mode:     0o600,
		Size:     MaxExtractedBytes + 1,
		Typeflag: tar.TypeReg,
	}

	err := scan.processEntry(header, bytes.NewReader(nil))
	if err == nil || !errors.Is(err, ErrInvalidArchive) || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("processEntry error = %v, want ErrInvalidArchive size error", err)
	}
}

func mutateSnapshotDB(t *testing.T, entries []testArchiveEntry, statement string) []testArchiveEntry {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "input.db")
	if err := os.WriteFile(dbPath, extractEntryData(entries, "shoka.db"), 0o600); err != nil {
		t.Fatalf("write input database: %v", err)
	}

	db, err := database.OpenPath(dbPath)
	if err != nil {
		t.Fatalf("open input database: %v", err)
	}

	if _, err := db.ExecContext(t.Context(), statement); err != nil {
		_ = db.Close()

		t.Fatalf("mutate input database: %v", err)
	}

	mutatedPath := filepath.Join(t.TempDir(), "mutated.db")
	if _, err := db.ExecContext(t.Context(), "VACUUM INTO ?", mutatedPath); err != nil {
		_ = db.Close()

		t.Fatalf("snapshot mutated database: %v", err)
	}

	if err := db.Close(); err != nil {
		t.Fatalf("close input database: %v", err)
	}

	data, err := os.ReadFile(mutatedPath) //nolint:gosec // Test path lives under t.TempDir().
	if err != nil {
		t.Fatalf("read mutated database: %v", err)
	}

	return replaceEntryData(entries, "shoka.db", data)
}

func mutateManifest(t *testing.T, entries []testArchiveEntry, mutate func(map[string]any)) []testArchiveEntry {
	t.Helper()

	var manifest map[string]any
	if err := json.Unmarshal(extractEntryData(entries, "manifest.json"), &manifest); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}

	mutate(manifest)

	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode manifest: %v", err)
	}

	return replaceEntryData(entries, "manifest.json", data)
}

//nolint:funlen,gocyclo,paralleltest // Shares goose migration globals; table covers every archive validation branch.
func TestStageRestoreRejectsInvalidArchives(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	validInfo, err := env.manager.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	validPath := filepath.Join(env.dataDir, "backups", validInfo.Filename)
	validEntries := readArchiveEntries(t, validPath)

	validArchive, err := os.ReadFile(validPath) //nolint:gosec // Test path lives under t.TempDir().
	if err != nil {
		t.Fatalf("read valid archive: %v", err)
	}

	corruptChecksum := append([]byte(nil), validArchive...)
	corruptChecksum[len(corruptChecksum)-8] ^= 0xff

	latest, err := database.LatestMigrationVersion()
	if err != nil {
		t.Fatalf("LatestMigrationVersion: %v", err)
	}

	invalid := func(entries []testArchiveEntry) []byte {
		path := filepath.Join(t.TempDir(), "invalid.tar.gz")
		writeArchiveEntries(t, path, entries)

		data, readErr := os.ReadFile(path) //nolint:gosec // Test path lives under t.TempDir().
		if readErr != nil {
			t.Fatalf("read invalid archive: %v", readErr)
		}

		return data
	}

	nonGzipPath := filepath.Join(t.TempDir(), "not-gzip.tar.gz")
	if err := os.WriteFile(nonGzipPath, []byte("not a gzip archive"), 0o600); err != nil {
		t.Fatalf("write non-gzip archive: %v", err)
	}

	nonGzip, err := os.ReadFile(nonGzipPath) //nolint:gosec // Test path lives under t.TempDir().
	if err != nil {
		t.Fatalf("read non-gzip archive: %v", err)
	}

	tooManyAvatarEntries := append([]testArchiveEntry(nil), validEntries...)
	for i := range MaxAvatarFiles {
		tooManyAvatarEntries = append(tooManyAvatarEntries, testArchiveEntry{
			header: tar.Header{
				Name:     fmt.Sprintf("avatars/%08x-0000-4000-8000-%012x.webp", i, i),
				Typeflag: tar.TypeReg,
				Mode:     0o600,
			},
		})
	}

	tests := []struct {
		name    string
		data    []byte
		wantErr string
	}{
		{
			name:    "non gzip",
			data:    nonGzip,
			wantErr: "gzip",
		},
		{
			name:    "corrupt gzip checksum",
			data:    corruptChecksum,
			wantErr: "checksum",
		},
		{
			name:    "missing manifest",
			data:    invalid(removeEntry(validEntries, "manifest.json")),
			wantErr: "manifest.json",
		},
		{
			name: "unsupported format version",
			data: invalid(mutateManifest(t, validEntries, func(m map[string]any) {
				m["format_version"] = 2
			})),
			wantErr: "format version",
		},
		{
			name: "missing format version",
			data: invalid(mutateManifest(t, validEntries, func(m map[string]any) {
				delete(m, "format_version")
			})),
			wantErr: "format version",
		},
		{
			name: "non-positive schema version",
			data: invalid(mutateManifest(t, validEntries, func(m map[string]any) {
				m["schema_version"] = 0
			})),
			wantErr: "schema_version must be positive",
		},
		{
			name: "missing schema version",
			data: invalid(mutateManifest(t, validEntries, func(m map[string]any) {
				delete(m, "schema_version")
			})),
			wantErr: "schema_version must be positive",
		},
		{
			name: "duplicate entry",
			data: invalid(append(append([]testArchiveEntry(nil), validEntries...), testArchiveEntry{
				header: tar.Header{Name: "manifest.json", Typeflag: tar.TypeReg, Mode: 0o600},
				data:   []byte("{}"),
			})),
			wantErr: "duplicate archive entry",
		},
		{
			name: "path traversal",
			data: invalid(append(append([]testArchiveEntry(nil), validEntries...), testArchiveEntry{
				header: tar.Header{Name: "../evil", Typeflag: tar.TypeReg, Mode: 0o600},
				data:   []byte("evil"),
			})),
			wantErr: "invalid archive entry",
		},
		{
			name: "absolute path",
			data: invalid(append(append([]testArchiveEntry(nil), validEntries...), testArchiveEntry{
				header: tar.Header{Name: "/evil", Typeflag: tar.TypeReg, Mode: 0o600},
				data:   []byte("evil"),
			})),
			wantErr: "invalid archive entry",
		},
		{
			name: "unexpected entry",
			data: invalid(append(append([]testArchiveEntry(nil), validEntries...), testArchiveEntry{
				header: tar.Header{Name: "evil.txt", Typeflag: tar.TypeReg, Mode: 0o600},
				data:   []byte("evil"),
			})),
			wantErr: "unexpected archive entry",
		},
		{
			name: "symlink",
			data: invalid(append(append([]testArchiveEntry(nil), validEntries...), testArchiveEntry{
				header: tar.Header{
					Name:     "avatars/link.webp",
					Typeflag: tar.TypeSymlink,
					Linkname: "/etc/passwd",
					Mode:     0o600,
				},
			})),
			wantErr: "unsupported archive entry type",
		},
		{
			name: "hard link",
			data: invalid(append(append([]testArchiveEntry(nil), validEntries...), testArchiveEntry{
				header: tar.Header{
					Name:     "avatars/hard.webp",
					Typeflag: tar.TypeLink,
					Linkname: "avatars/avatar.webp",
					Mode:     0o600,
				},
			})),
			wantErr: "unsupported archive entry type",
		},
		{
			name: "device entry",
			data: invalid(append(append([]testArchiveEntry(nil), validEntries...), testArchiveEntry{
				header: tar.Header{Name: "avatars/device", Typeflag: tar.TypeChar, Mode: 0o600},
			})),
			wantErr: "unsupported archive entry type",
		},
		{
			name:    "oversized config",
			data:    invalid(replaceEntryData(validEntries, "config.yaml", bytes.Repeat([]byte("a"), MaxConfigBytes+1))),
			wantErr: "config.yaml exceeds",
		},
		{
			name:    "oversized manifest",
			data:    invalid(replaceEntryData(validEntries, "manifest.json", bytes.Repeat([]byte("a"), MaxManifestBytes+1))),
			wantErr: "manifest.json exceeds",
		},
		{
			name:    "too many avatars",
			data:    invalid(tooManyAvatarEntries),
			wantErr: "too many avatar files",
		},
		{
			name:    "missing avatars directory",
			data:    invalid(removeEntry(validEntries, "avatars/")),
			wantErr: "missing avatars directory",
		},
		{
			name:    "excessive trailing data",
			data:    archiveWithTrailingData(t, validArchive, (64<<10)+1),
			wantErr: "excessive trailing data",
		},
		{
			name: "newer schema version",
			data: invalid(mutateManifest(t, validEntries, func(m map[string]any) {
				m["schema_version"] = latest + 1
			})),
			wantErr: "newer Shoka version",
		},
		{
			name: "corrupt sqlite",
			data: invalid(replaceEntryData(validEntries, "shoka.db", []byte("not a sqlite database"))),
		},
		{
			name:    "missing user table",
			data:    invalid(mutateSnapshotDB(t, validEntries, "DROP TABLE user")),
			wantErr: "missing required table",
		},
		{
			name:    "missing archive table",
			data:    invalid(mutateSnapshotDB(t, validEntries, "DROP TABLE archive")),
			wantErr: "missing required table",
		},
		{
			name: "manifest schema mismatch",
			data: invalid(mutateManifest(t, validEntries, func(m map[string]any) {
				m["schema_version"] = 1
			})),
			wantErr: "does not match database version",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := env.manager.StageRestore(ctx, bytes.NewReader(tt.data), "invalid.tar.gz")
			if err == nil {
				t.Fatal("StageRestore succeeded, want error")
			}

			if !errors.Is(err, ErrInvalidArchive) {
				t.Fatalf("error = %v, want ErrInvalidArchive", err)
			}

			if tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want substring %q", err, tt.wantErr)
			}

			if _, statErr := os.Stat(filepath.Join(env.dataDir, "restore", "pending.tar.gz")); !errors.Is(statErr, fs.ErrNotExist) {
				t.Fatalf("pending archive exists after invalid upload: %v", statErr)
			}

			if _, statErr := os.Stat(filepath.Join(env.dataDir, "restore", "pending.json")); !errors.Is(statErr, fs.ErrNotExist) {
				t.Fatalf("pending metadata exists after invalid upload: %v", statErr)
			}
		})
	}
}

func TestExtractArchiveLimitedCountsTarMetadata(t *testing.T) {
	t.Parallel()

	archivePath := filepath.Join(t.TempDir(), "pax.tar.gz")

	f, err := os.Create(archivePath) //nolint:gosec // Test path lives under t.TempDir().
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}

	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	header := &tar.Header{
		Name:     "avatar.webp",
		Mode:     0o600,
		Size:     1,
		Typeflag: tar.TypeReg,
		Format:   tar.FormatPAX,
		PAXRecords: map[string]string{
			"SCHILY.xattr.user.test": strings.Repeat("x", 4096),
		},
	}

	if err := tw.WriteHeader(header); err != nil {
		_ = f.Close()

		t.Fatalf("write PAX header: %v", err)
	}

	if _, err := tw.Write([]byte("a")); err != nil {
		_ = f.Close()

		t.Fatalf("write entry: %v", err)
	}

	if err := tw.Close(); err != nil {
		_ = f.Close()

		t.Fatalf("close tar: %v", err)
	}

	if err := gz.Close(); err != nil {
		_ = f.Close()

		t.Fatalf("close gzip: %v", err)
	}

	if err := f.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}

	_, err = extractArchiveLimited(archivePath, extractTargets{}, 1024)
	if !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("extractArchiveLimited error = %v, want ErrInvalidArchive", err)
	}

	if !strings.Contains(err.Error(), "decompressed") {
		t.Fatalf("extractArchiveLimited error = %q, want decompressed size message", err)
	}
}

//nolint:paralleltest // Shares goose migration globals.
func TestStageRestoreKeepsOperationalValidationErrors(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	info, err := env.manager.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(env.dataDir, "backups", info.Filename))
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()

	_, err = env.manager.StageRestore(canceled, bytes.NewReader(data), "restore.tar.gz")
	if err == nil {
		t.Fatal("StageRestore succeeded with canceled context")
	}

	if errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("StageRestore error = %v, want operational error not ErrInvalidArchive", err)
	}

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("StageRestore error = %v, want context.Canceled", err)
	}
}

type blockingReader struct {
	data    []byte
	offset  int
	started chan struct{}
	release chan struct{}
	blocked bool
}

func (r *blockingReader) Read(p []byte) (int, error) {
	if !r.blocked {
		r.blocked = true
		close(r.started)
		<-r.release
	}

	if r.offset >= len(r.data) {
		return 0, io.EOF
	}

	n := copy(p, r.data[r.offset:])
	r.offset += n

	return n, nil
}

//nolint:paralleltest // Shares goose migration globals.
func TestStageRestoreDoesNotBlockManagerDuringUpload(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	info, err := env.manager.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(env.dataDir, "backups", info.Filename))
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}

	reader := &blockingReader{
		data:    data,
		started: make(chan struct{}),
		release: make(chan struct{}),
	}

	released := false
	defer func() {
		if !released {
			close(reader.release)
		}
	}()

	type stageResult struct {
		pending PendingRestore
		err     error
	}

	staged := make(chan stageResult, 1)

	go func() {
		pending, stageErr := env.manager.StageRestore(ctx, reader, "restore.tar.gz")
		staged <- stageResult{pending: pending, err: stageErr}
	}()

	select {
	case <-reader.started:
	case <-time.After(2 * time.Second):
		t.Fatal("StageRestore did not start reading the upload")
	}

	listed := make(chan error, 1)

	go func() {
		_, _, listErr := env.manager.List(ctx)
		listed <- listErr
	}()

	select {
	case listErr := <-listed:
		if listErr != nil {
			t.Fatalf("List: %v", listErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("List blocked while upload was in progress")
	}

	close(reader.release)

	released = true

	select {
	case result := <-staged:
		if result.err != nil {
			t.Fatalf("StageRestore: %v", result.err)
		}

		if result.pending.Filename != "restore.tar.gz" {
			t.Fatalf("pending filename = %q, want restore.tar.gz", result.pending.Filename)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("StageRestore did not finish after upload was released")
	}
}

//nolint:paralleltest // Shares goose migration globals.
func TestStageRestorePreservesPendingOnFailure(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	info, err := env.manager.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	source, err := os.Open(filepath.Join(env.dataDir, "backups", info.Filename))
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}

	_, stageErr := env.manager.StageRestore(ctx, source, info.Filename)
	_ = source.Close()

	if stageErr != nil {
		t.Fatalf("StageRestore: %v", stageErr)
	}

	pendingBefore, err := os.ReadFile(filepath.Join(env.dataDir, "restore", "pending.json"))
	if err != nil {
		t.Fatalf("read pending metadata: %v", err)
	}

	archiveBefore, err := os.ReadFile(filepath.Join(env.dataDir, "restore", "pending.tar.gz"))
	if err != nil {
		t.Fatalf("read pending archive: %v", err)
	}

	if _, err := env.manager.StageRestore(ctx, bytes.NewReader([]byte("not a tarball")), "bad.tar.gz"); err == nil {
		t.Fatal("StageRestore succeeded, want error")
	}

	pendingAfter, err := os.ReadFile(filepath.Join(env.dataDir, "restore", "pending.json"))
	if err != nil {
		t.Fatalf("read pending metadata after failure: %v", err)
	}

	archiveAfter, err := os.ReadFile(filepath.Join(env.dataDir, "restore", "pending.tar.gz"))
	if err != nil {
		t.Fatalf("read pending archive after failure: %v", err)
	}

	if !bytes.Equal(pendingBefore, pendingAfter) {
		t.Fatal("pending metadata changed after invalid upload")
	}

	if !bytes.Equal(archiveBefore, archiveAfter) {
		t.Fatal("pending archive changed after invalid upload")
	}
}

func TestSwapPendingFilesRestoresPreviousPairOnFailure(t *testing.T) {
	t.Parallel()

	restoreDir := t.TempDir()

	if err := os.WriteFile(filepath.Join(restoreDir, pendingArchiveName), []byte("old-archive"), 0o600); err != nil {
		t.Fatalf("write old archive: %v", err)
	}

	if err := os.WriteFile(filepath.Join(restoreDir, pendingMetadataName), []byte(`{"filename":"old.tar.gz"}`), 0o600); err != nil {
		t.Fatalf("write old metadata: %v", err)
	}

	archiveTmp := filepath.Join(restoreDir, "new-archive.tmp")
	if err := os.WriteFile(archiveTmp, []byte("new-archive"), 0o600); err != nil {
		t.Fatalf("write new archive: %v", err)
	}

	err := swapPendingFiles(restoreDir, archiveTmp, filepath.Join(restoreDir, "missing-metadata.tmp"))
	if err == nil {
		t.Fatal("swapPendingFiles succeeded, want error")
	}

	archive, err := os.ReadFile(filepath.Join(restoreDir, pendingArchiveName)) //nolint:gosec // Path lives under t.TempDir().
	if err != nil {
		t.Fatalf("read restored archive: %v", err)
	}

	if string(archive) != "old-archive" {
		t.Fatalf("pending archive = %q, want old-archive", archive)
	}

	metadata, err := os.ReadFile(filepath.Join(restoreDir, pendingMetadataName)) //nolint:gosec // Path lives under t.TempDir().
	if err != nil {
		t.Fatalf("read restored metadata: %v", err)
	}

	if string(metadata) != `{"filename":"old.tar.gz"}` {
		t.Fatalf("pending metadata = %q, want previous metadata", metadata)
	}

	entries, err := os.ReadDir(restoreDir)
	if err != nil {
		t.Fatalf("read restore dir: %v", err)
	}

	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "stage-old-") {
			t.Fatalf("leftover staging backup dir: %s", entry.Name())
		}
	}
}

func TestRestorePendingFilesSyncFailureReturnsError(t *testing.T) {
	t.Parallel()

	restoreDir := t.TempDir()
	oldDir := t.TempDir()
	oldArchive := filepath.Join(oldDir, pendingArchiveName)
	oldMetadata := filepath.Join(oldDir, pendingMetadataName)

	if err := os.WriteFile(oldArchive, []byte("old-archive"), 0o600); err != nil {
		t.Fatalf("write old archive: %v", err)
	}

	if err := os.WriteFile(oldMetadata, []byte(`{"filename":"old.tar.gz"}`), 0o600); err != nil {
		t.Fatalf("write old metadata: %v", err)
	}

	metadataDst := filepath.Join(restoreDir, pendingMetadataName)

	err := restorePendingFilesWithSync(oldArchive, metadataDst, true, true, func(string) error {
		return errors.New("sync blocked")
	})
	if err == nil || !strings.Contains(err.Error(), "sync restored pending directory") {
		t.Fatalf("restorePendingFilesWithSync error = %v, want sync error", err)
	}

	for path, want := range map[string]string{
		filepath.Join(restoreDir, pendingArchiveName): "old-archive",
		metadataDst: `{"filename":"old.tar.gz"}`,
	} {
		got, err := os.ReadFile(path) //nolint:gosec // Test paths live under t.TempDir().
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}

		if string(got) != want {
			t.Fatalf("%s = %q, want %q", path, got, want)
		}
	}
}

func TestAbortPreservesOldDirWhenRollbackSyncFails(t *testing.T) {
	t.Parallel()

	oldDir := t.TempDir()
	install := &restoreInstall{
		dataDir: t.TempDir(),
		oldDir:  oldDir,
		syncDir: func(string) error {
			return errors.New("sync blocked")
		},
	}

	cause := errors.New("install failed")

	err := install.abort(cause)
	if err == nil || !errors.Is(err, cause) || !strings.Contains(err.Error(), "sync rolled-back restore state") {
		t.Fatalf("abort error = %v, want joined install and sync error", err)
	}

	if _, err := os.Stat(oldDir); err != nil {
		t.Fatalf("old restore dir was removed after rollback sync failure: %v", err)
	}
}

func TestInstallRestoreRollsBackMovedFiles(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	restoreDir := filepath.Join(dataDir, "restore")
	workDir := t.TempDir()

	if err := os.MkdirAll(filepath.Join(dataDir, "avatars"), 0o700); err != nil {
		t.Fatalf("create avatars dir: %v", err)
	}

	if err := os.MkdirAll(restoreDir, 0o700); err != nil {
		t.Fatalf("create restore dir: %v", err)
	}

	files := map[string]string{
		filepath.Join(dataDir, database.DatabaseFile):        "old-db",
		filepath.Join(dataDir, database.DatabaseFile+"-wal"): "old-db-wal",
		filepath.Join(dataDir, database.DatabaseFile+"-shm"): "old-db-shm",
		filepath.Join(dataDir, "config.yaml"):                testOldConfig,
		filepath.Join(dataDir, "avatars", testAvatarName):    testOldAvatar,
		filepath.Join(restoreDir, pendingArchiveName):        "pending-archive",
		filepath.Join(restoreDir, pendingMetadataName):       `{"filename":"restore.tar.gz"}`,
		filepath.Join(workDir, database.DatabaseFile):        "new-db",
		filepath.Join(workDir, "avatars", testNewAvatarName): "new-avatar",
	}

	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("create parent for %s: %v", path, err)
		}

		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	// workDir intentionally lacks config.yaml so installRestore fails after
	// moving the old database and config, exercising real rollback behavior.
	if _, err := installRestore(dataDir, restoreDir, workDir, true); err == nil {
		t.Fatal("installRestore succeeded, want error")
	}

	for path, want := range map[string]string{
		filepath.Join(dataDir, database.DatabaseFile):        "old-db",
		filepath.Join(dataDir, database.DatabaseFile+"-wal"): "old-db-wal",
		filepath.Join(dataDir, database.DatabaseFile+"-shm"): "old-db-shm",
		filepath.Join(dataDir, "config.yaml"):                testOldConfig,
		filepath.Join(dataDir, "avatars", testAvatarName):    testOldAvatar,
		filepath.Join(restoreDir, pendingArchiveName):        "pending-archive",
		filepath.Join(restoreDir, pendingMetadataName):       `{"filename":"restore.tar.gz"}`,
	} {
		got, err := os.ReadFile(path) //nolint:gosec // Test paths live under t.TempDir().
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}

		if string(got) != want {
			t.Fatalf("%s = %q, want %q", path, got, want)
		}
	}

	entries, err := os.ReadDir(restoreDir)
	if err != nil {
		t.Fatalf("read restore dir: %v", err)
	}

	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "old-") {
			t.Fatalf("leftover old-state directory: %s", entry.Name())
		}
	}
}

//nolint:gocyclo // Covers in-place config/avatar restore and rollback assertions.
func TestInstallRestoreRewritesConfigAndAvatarsInPlace(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	restoreDir := filepath.Join(dataDir, "restore")
	workDir := t.TempDir()
	oldAvatar := testAvatarName
	newAvatar := testNewAvatarName

	for path, content := range map[string]string{
		filepath.Join(dataDir, database.DatabaseFile): "old-db",
		filepath.Join(dataDir, "config.yaml"):         testOldConfig,
		filepath.Join(dataDir, "avatars", oldAvatar):  testOldAvatar,
		filepath.Join(workDir, database.DatabaseFile): "new-db",
		filepath.Join(workDir, "config.yaml"):         "new-config",
		filepath.Join(workDir, "avatars", newAvatar):  "new-avatar",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("create parent for %s: %v", path, err)
		}

		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	configBefore, err := os.Stat(filepath.Join(dataDir, "config.yaml"))
	if err != nil {
		t.Fatalf("stat config before: %v", err)
	}

	avatarsBefore, err := os.Stat(filepath.Join(dataDir, "avatars"))
	if err != nil {
		t.Fatalf("stat avatars before: %v", err)
	}

	install, err := installRestore(dataDir, restoreDir, workDir, true)
	if err != nil {
		t.Fatalf("installRestore: %v", err)
	}

	configAfter, err := os.Stat(filepath.Join(dataDir, "config.yaml"))
	if err != nil {
		t.Fatalf("stat config after: %v", err)
	}

	if !os.SameFile(configBefore, configAfter) {
		t.Fatal("config.yaml was replaced instead of rewritten in place")
	}

	avatarsAfter, err := os.Stat(filepath.Join(dataDir, "avatars"))
	if err != nil {
		t.Fatalf("stat avatars after: %v", err)
	}

	if !os.SameFile(avatarsBefore, avatarsAfter) {
		t.Fatal("avatars directory was replaced instead of updated in place")
	}

	if got := readTestFile(t, filepath.Join(dataDir, "config.yaml")); string(got) != "new-config" {
		t.Fatalf("restored config = %q, want new-config", got)
	}

	if got := readTestFile(t, filepath.Join(dataDir, "avatars", newAvatar)); string(got) != "new-avatar" {
		t.Fatalf("restored avatar = %q, want new-avatar", got)
	}

	if _, err := os.Stat(filepath.Join(dataDir, "avatars", oldAvatar)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("old avatar still exists after restore: %v", err)
	}

	if err := install.rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}

	if got := readTestFile(t, filepath.Join(dataDir, "config.yaml")); string(got) != testOldConfig {
		t.Fatalf("rolled-back config = %q, want %s", got, testOldConfig)
	}

	if got := readTestFile(t, filepath.Join(dataDir, "avatars", oldAvatar)); string(got) != testOldAvatar {
		t.Fatalf("rolled-back avatar = %q, want %s", got, testOldAvatar)
	}

	if _, err := os.Stat(filepath.Join(dataDir, "avatars", newAvatar)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("restored avatar still exists after rollback: %v", err)
	}

	configRolledBack, err := os.Stat(filepath.Join(dataDir, "config.yaml"))
	if err != nil {
		t.Fatalf("stat rolled-back config: %v", err)
	}

	if !os.SameFile(configBefore, configRolledBack) {
		t.Fatal("config.yaml was replaced during rollback")
	}

	avatarsRolledBack, err := os.Stat(filepath.Join(dataDir, "avatars"))
	if err != nil {
		t.Fatalf("stat rolled-back avatars: %v", err)
	}

	if !os.SameFile(avatarsBefore, avatarsRolledBack) {
		t.Fatal("avatars directory was replaced during rollback")
	}
}

func TestBackupAndRestoreUseAvatarDirEnv(t *testing.T) {
	env := newTestEnv(t)
	externalAvatarDir := t.TempDir()
	avatarName := testAvatarName

	if err := os.WriteFile(filepath.Join(externalAvatarDir, avatarName), []byte(testOriginalAvatar), 0o600); err != nil {
		t.Fatalf("write external avatar: %v", err)
	}

	if err := os.RemoveAll(filepath.Join(env.dataDir, "avatars")); err != nil {
		t.Fatalf("remove default avatar dir: %v", err)
	}

	t.Setenv("AVATAR_DIR", externalAvatarDir)

	ctx := t.Context()

	info, err := env.manager.Create(ctx)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	entries := readArchiveEntries(t, filepath.Join(env.dataDir, "backups", info.Filename))
	if got := string(extractEntryData(entries, "avatars/"+avatarName)); got != testOriginalAvatar {
		t.Fatalf("archived avatar = %q, want %s", got, testOriginalAvatar)
	}

	if err := os.WriteFile(filepath.Join(externalAvatarDir, avatarName), []byte("mutated-avatar"), 0o600); err != nil {
		t.Fatalf("mutate external avatar: %v", err)
	}

	if _, err := env.manager.StageExistingRestore(ctx, info.Filename); err != nil {
		t.Fatalf("StageExistingRestore: %v", err)
	}

	if err := env.db.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	applied, err := ApplyPending(env.dataDir, slog.New(slog.DiscardHandler))
	if err != nil || applied == nil {
		t.Fatalf("ApplyPending = (%+v, %v), want applied restore", applied, err)
	}

	if got := readTestFile(t, filepath.Join(externalAvatarDir, avatarName)); string(got) != testOriginalAvatar {
		t.Fatalf("restored external avatar = %q, want %s", got, testOriginalAvatar)
	}

	if _, err := os.Stat(filepath.Join(env.dataDir, "avatars")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("default avatar directory was created despite AVATAR_DIR: %v", err)
	}
}

func TestRollbackFailurePreservesState(t *testing.T) {
	t.Parallel()

	install := &restoreInstall{
		dataDir:     t.TempDir(),
		oldDir:      t.TempDir(),
		savedConfig: true,
	}

	err := install.fail(errors.New("install failed"))
	if err == nil {
		t.Fatal("fail returned nil, want error")
	}

	if !install.rollbackFailed {
		t.Fatal("rollbackFailed = false, want true")
	}

	if !install.savedConfig {
		t.Fatal("savedConfig was cleared despite failed rollback")
	}
}

func TestSettingsDue(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Minute)
	exact := now
	future := now.Add(time.Hour)

	tests := []struct {
		name     string
		settings Settings
		want     bool
	}{
		{
			name:     "disabled",
			settings: Settings{Enabled: false, NextRunAt: &past},
			want:     false,
		},
		{
			name:     "enabled without next run",
			settings: Settings{Enabled: true, NextRunAt: nil},
			want:     false,
		},
		{
			name:     "enabled future next run",
			settings: Settings{Enabled: true, NextRunAt: &future},
			want:     false,
		},
		{
			name:     "enabled due",
			settings: Settings{Enabled: true, NextRunAt: &past},
			want:     true,
		},
		{
			name:     "enabled exact boundary",
			settings: Settings{Enabled: true, NextRunAt: &exact},
			want:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := settingsDue(tt.settings, now); got != tt.want {
				t.Fatalf("settingsDue(%+v, %v) = %v, want %v", tt.settings, now, got, tt.want)
			}
		})
	}
}

func TestFirstScheduledRun(t *testing.T) {
	t.Parallel()

	loc := time.FixedZone("CET", 3600)

	tests := []struct {
		name string
		now  time.Time
		hour int
		want time.Time
	}{
		{
			name: "later today",
			now:  time.Date(2026, 12, 21, 2, 30, 0, 0, time.UTC),
			hour: 3,
			want: time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC),
		},
		{
			name: "exact hour rolls to tomorrow",
			now:  time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC),
			hour: 3,
			want: time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC),
		},
		{
			name: "past hour rolls to tomorrow",
			now:  time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC),
			hour: 3,
			want: time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC),
		},
		{
			name: "midnight rollover",
			now:  time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC),
			hour: 0,
			want: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name: "non-UTC location converts to UTC",
			now:  time.Date(2026, 12, 21, 3, 30, 0, 0, loc),
			hour: 3,
			want: time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := firstScheduledRun(tt.now, tt.hour); !got.Equal(tt.want) {
				t.Fatalf("firstScheduledRun(%v, %d) = %v, want %v", tt.now, tt.hour, got, tt.want)
			}
		})
	}
}

func TestNextScheduledRun(t *testing.T) {
	t.Parallel()

	loc := time.FixedZone("CET", 3600)
	anchor := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)

	tests := []struct {
		name         string
		now          time.Time
		intervalDays int
		want         time.Time
	}{
		{
			name:         "daily next day",
			now:          time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC),
			intervalDays: 1,
			want:         time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC),
		},
		{
			name:         "daily catches up past missed days",
			now:          time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC),
			intervalDays: 1,
			want:         time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC),
		},
		{
			name:         "weekly advances to next matching day",
			now:          time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC),
			intervalDays: 7,
			want:         time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC),
		},
		{
			name:         "weekly exact boundary advances a week",
			now:          time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC),
			intervalDays: 7,
			want:         time.Date(2026, 12, 29, 3, 0, 0, 0, time.UTC),
		},
		{
			name:         "future anchor stays unchanged",
			now:          time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC),
			intervalDays: 7,
			want:         time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC),
		},
		{
			name:         "non-UTC now converts to UTC",
			now:          time.Date(2026, 12, 22, 3, 30, 0, 0, loc),
			intervalDays: 1,
			want:         time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := nextScheduledRun(anchor, tt.now, tt.intervalDays); !got.Equal(tt.want) {
				t.Fatalf("nextScheduledRun(%v, %v, %d) = %v, want %v", anchor, tt.now, tt.intervalDays, got, tt.want)
			}
		})
	}
}

//nolint:gocyclo,paralleltest // Shares goose migration globals; verifies validation and schedule preservation.
func TestUpdateSettings(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	disabled, err := env.manager.UpdateSettings(ctx, false, 4, 7, 5)
	if err != nil {
		t.Fatalf("UpdateSettings disabled: %v", err)
	}

	if disabled.Enabled || disabled.ScheduleHour != 4 || disabled.IntervalDays != 7 || disabled.RetentionCount != 5 {
		t.Fatalf("disabled settings = %+v, want 4/7/5 disabled", disabled)
	}

	if disabled.NextRunAt != nil {
		t.Fatalf("disabled next_run_at = %v, want nil", disabled.NextRunAt)
	}

	if _, err := env.manager.UpdateSettings(ctx, true, 24, 1, 7); err == nil {
		t.Fatal("UpdateSettings accepted schedule_hour 24")
	}

	if _, err := env.manager.UpdateSettings(ctx, true, 4, 0, 7); err == nil {
		t.Fatal("UpdateSettings accepted interval_days 0")
	}

	enabled, err := env.manager.UpdateSettings(ctx, true, 4, 7, 5)
	if err != nil {
		t.Fatalf("UpdateSettings enabled: %v", err)
	}

	if enabled.NextRunAt == nil {
		t.Fatal("enabled next_run_at is nil")
	}

	nextUTC := enabled.NextRunAt.UTC()
	if nextUTC.Hour() != 4 || nextUTC.Minute() != 0 || nextUTC.Second() != 0 {
		t.Fatalf("next_run_at UTC = %v, want 04:00:00 UTC", nextUTC)
	}

	nextBefore := *enabled.NextRunAt

	retained, err := env.manager.UpdateSettings(ctx, true, 4, 7, 3)
	if err != nil {
		t.Fatalf("UpdateSettings retention only: %v", err)
	}

	if retained.NextRunAt == nil || !retained.NextRunAt.Equal(nextBefore) {
		t.Fatalf("retention-only update changed next_run_at from %v to %v", nextBefore, retained.NextRunAt)
	}

	rescheduled, err := env.manager.UpdateSettings(ctx, true, 5, 7, 3)
	if err != nil {
		t.Fatalf("UpdateSettings reschedule: %v", err)
	}

	if rescheduled.NextRunAt == nil || rescheduled.NextRunAt.UTC().Hour() != 5 {
		t.Fatalf("rescheduled next_run_at = %v, want 05:00 UTC", rescheduled.NextRunAt)
	}
}

//nolint:funlen,gocyclo,paralleltest // Shares goose migration globals; covers schedule success, failure, and disabled branches.
func TestRunScheduled(t *testing.T) {
	t.Run("due creates once and advances next run", func(t *testing.T) {
		env := newTestEnv(t)
		ctx := t.Context()

		if _, err := env.manager.UpdateSettings(ctx, true, 3, 1, 7); err != nil {
			t.Fatalf("UpdateSettings: %v", err)
		}

		past := time.Now().Add(-time.Minute).UTC()
		if err := env.queries.SetNextBackupRun(ctx, &past); err != nil {
			t.Fatalf("SetNextBackupRun: %v", err)
		}

		env.manager.runScheduled(ctx)

		backups, _, err := env.manager.List(ctx)
		if err != nil {
			t.Fatalf("List: %v", err)
		}

		if len(backups) != 1 {
			t.Fatalf("backup count = %d, want 1", len(backups))
		}

		settings, err := env.manager.Settings(ctx)
		if err != nil {
			t.Fatalf("Settings: %v", err)
		}

		if settings.LastRunAt == nil {
			t.Fatal("last_run_at is nil after scheduled backup")
		}

		if settings.NextRunAt == nil || !settings.NextRunAt.After(time.Now()) {
			t.Fatalf("next_run_at = %v, want future timestamp", settings.NextRunAt)
		}

		env.manager.runScheduled(ctx)

		backups, _, err = env.manager.List(ctx)
		if err != nil {
			t.Fatalf("List second call: %v", err)
		}

		if len(backups) != 1 {
			t.Fatalf("backup count after second tick = %d, want 1", len(backups))
		}
	})

	t.Run("missing next run initializes without backing up", func(t *testing.T) {
		env := newTestEnv(t)
		ctx := t.Context()

		if _, err := env.manager.UpdateSettings(ctx, true, 3, 1, 7); err != nil {
			t.Fatalf("UpdateSettings: %v", err)
		}

		if _, err := env.db.ExecContext(ctx, `UPDATE backup_settings SET next_run_at = NULL WHERE id = 1`); err != nil {
			t.Fatalf("clear next_run_at: %v", err)
		}

		env.manager.runScheduled(ctx)

		backups, _, err := env.manager.List(ctx)
		if err != nil {
			t.Fatalf("List: %v", err)
		}

		if len(backups) != 0 {
			t.Fatalf("backup count = %d, want 0", len(backups))
		}

		settings, err := env.manager.Settings(ctx)
		if err != nil {
			t.Fatalf("Settings: %v", err)
		}

		if settings.NextRunAt == nil || !settings.NextRunAt.After(time.Now()) {
			t.Fatalf("initialized next_run_at = %v, want future timestamp", settings.NextRunAt)
		}
	})

	t.Run("disabled creates none", func(t *testing.T) {
		env := newTestEnv(t)
		ctx := t.Context()

		env.manager.runScheduled(ctx)

		backups, _, err := env.manager.List(ctx)
		if err != nil {
			t.Fatalf("List: %v", err)
		}

		if len(backups) != 0 {
			t.Fatalf("backup count = %d, want 0", len(backups))
		}
	})

	t.Run("failed creation advances schedule", func(t *testing.T) {
		env := newTestEnv(t)
		ctx := t.Context()

		if _, err := env.manager.UpdateSettings(ctx, true, 3, 1, 7); err != nil {
			t.Fatalf("UpdateSettings: %v", err)
		}

		past := time.Now().Add(-time.Minute).UTC()
		if err := env.queries.SetNextBackupRun(ctx, &past); err != nil {
			t.Fatalf("SetNextBackupRun: %v", err)
		}

		backupDir := env.manager.BackupDir()
		if err := os.WriteFile(backupDir, []byte("blocker"), 0o600); err != nil {
			t.Fatalf("block backup directory: %v", err)
		}

		env.manager.runScheduled(ctx)

		settings, err := env.manager.Settings(ctx)
		if err != nil {
			t.Fatalf("Settings: %v", err)
		}

		if settings.LastRunAt == nil {
			t.Fatal("last_run_at is nil after failed scheduled backup")
		}

		if settings.NextRunAt == nil || !settings.NextRunAt.After(time.Now()) {
			t.Fatalf("next_run_at = %v, want future timestamp", settings.NextRunAt)
		}

		info, err := os.Stat(backupDir)
		if err != nil {
			t.Fatalf("stat backup directory blocker: %v", err)
		}

		if !info.Mode().IsRegular() {
			t.Fatalf("backup directory blocker mode = %v, want regular file", info.Mode())
		}
	})

	t.Run("failed schedule update retries before another backup", func(t *testing.T) {
		env := newTestEnv(t)
		ctx := t.Context()

		if _, err := env.manager.UpdateSettings(ctx, true, 3, 1, 7); err != nil {
			t.Fatalf("UpdateSettings: %v", err)
		}

		past := time.Now().Add(-time.Minute).UTC()
		if err := env.queries.SetNextBackupRun(ctx, &past); err != nil {
			t.Fatalf("SetNextBackupRun: %v", err)
		}

		if _, err := env.db.ExecContext(ctx, `
			CREATE TRIGGER block_next_run
			BEFORE UPDATE OF next_run_at ON backup_settings
			WHEN NEW.next_run_at IS NOT NULL
			BEGIN
				SELECT RAISE(ABORT, 'next run blocked');
			END
		`); err != nil {
			t.Fatalf("create blocking trigger: %v", err)
		}

		env.manager.runScheduled(ctx)

		backups, _, err := env.manager.List(ctx)
		if err != nil {
			t.Fatalf("List after blocked schedule update: %v", err)
		}

		if len(backups) != 1 {
			t.Fatalf("backup count after first tick = %d, want 1", len(backups))
		}

		settings, err := env.manager.Settings(ctx)
		if err != nil {
			t.Fatalf("Settings after first tick: %v", err)
		}

		if settings.NextRunAt == nil || settings.NextRunAt.After(time.Now()) {
			t.Fatalf("next_run_at after blocked update = %v, want still due", settings.NextRunAt)
		}

		if _, err := env.db.ExecContext(ctx, `DROP TRIGGER block_next_run`); err != nil {
			t.Fatalf("drop blocking trigger: %v", err)
		}

		env.manager.runScheduled(ctx)

		backups, _, err = env.manager.List(ctx)
		if err != nil {
			t.Fatalf("List after retry: %v", err)
		}

		if len(backups) != 1 {
			t.Fatalf("backup count after schedule retry = %d, want 1", len(backups))
		}

		settings, err = env.manager.Settings(ctx)
		if err != nil {
			t.Fatalf("Settings after retry: %v", err)
		}

		if settings.NextRunAt == nil || !settings.NextRunAt.After(time.Now()) {
			t.Fatalf("next_run_at after retry = %v, want future timestamp", settings.NextRunAt)
		}
	})
}

func TestReadOnlyDSN(t *testing.T) {
	t.Parallel()

	dsn := readOnlyDSN(filepath.Join("data", "backups", "snapshot.db"))
	if !strings.HasPrefix(dsn, "file:///") {
		t.Fatalf("readOnlyDSN = %q, want absolute file URI", dsn)
	}

	if !strings.Contains(dsn, "mode=ro") {
		t.Fatalf("readOnlyDSN = %q, want mode=ro", dsn)
	}
}

func TestLatestMigrationVersion(t *testing.T) {
	t.Parallel()

	version, err := database.LatestMigrationVersion()
	if err != nil {
		t.Fatalf("LatestMigrationVersion: %v", err)
	}

	if version < 58 {
		t.Fatalf("LatestMigrationVersion = %d, want at least 58", version)
	}
}

func TestPublishArchiveSkipsExistingSuffixes(t *testing.T) {
	t.Parallel()

	backupDir := t.TempDir()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	for _, suffix := range []int{1, 2} {
		path := filepath.Join(backupDir, backupFilename(now, suffix))
		if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
			t.Fatalf("write existing backup: %v", err)
		}
	}

	tempPath := filepath.Join(backupDir, ".publish.tmp")
	if err := os.WriteFile(tempPath, []byte("new"), 0o600); err != nil {
		t.Fatalf("write temp archive: %v", err)
	}

	name, err := publishArchive(backupDir, tempPath, now)
	if err != nil {
		t.Fatalf("publishArchive: %v", err)
	}

	want := backupFilename(now, 3)
	if name != want {
		t.Fatalf("publishArchive name = %q, want %q", name, want)
	}

	data, err := os.ReadFile(filepath.Join(backupDir, name)) //nolint:gosec // Test path lives under t.TempDir().
	if err != nil {
		t.Fatalf("read published archive: %v", err)
	}

	if string(data) != "new" {
		t.Fatalf("published archive = %q, want new", data)
	}
}

func TestBackupSuffix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want int
	}{
		{name: "shoka-backup-20261221-120000Z.tar.gz", want: 0},
		{name: "shoka-backup-20261221-120000Z-1.tar.gz", want: 1},
		{name: "shoka-backup-20261221-120000Z-12.tar.gz", want: 12},
		{name: "not-a-backup.tar.gz", want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := backupSuffix(tt.name); got != tt.want {
				t.Fatalf("backupSuffix(%q) = %d, want %d", tt.name, got, tt.want)
			}
		})
	}
}

func TestSanitizeDisplayName(t *testing.T) {
	t.Parallel()

	const backupName = "backup.tar.gz"

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "plain", input: backupName, want: backupName},
		{name: "path", input: "../../etc/" + backupName, want: backupName},
		{name: "windows path", input: `C:\Users\me\` + backupName, want: backupName},
		{name: "empty", input: "", want: "uploaded-backup.tar.gz"},
		{name: "long", input: strings.Repeat("a", 300), want: strings.Repeat("a", 255)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := sanitizeDisplayName(tt.input); got != tt.want {
				t.Fatalf("sanitizeDisplayName(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

//nolint:paralleltest // Shares goose migration globals.
func TestOpenPathAndMigrateHelpers(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	if _, err := env.manager.Settings(ctx); err != nil {
		t.Fatalf("Settings on fresh database: %v", err)
	}

	if _, err := env.manager.CancelRestore(ctx); err != nil {
		t.Fatalf("CancelRestore without pending: %v", err)
	}
}
