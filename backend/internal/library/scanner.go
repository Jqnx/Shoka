package library

import (
	"Shoka/internal/config"
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/jobs"
	"Shoka/internal/library/archive"
	"Shoka/internal/util"
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var supportedExtensions = []string{".cbz", ".cbr", ".zip", ".rar", ".7z", ".pdf"}

type scannedArchive struct {
	fingerprint archive.Fingerprint
	isDir       bool
}

func walkAccessError(path, root string, err error, log *slog.Logger, onSkipped func(path string)) error {
	if path == root {
		return fmt.Errorf("walk library root: %w", err)
	}

	log.Warn("could not access path", "path", path, "error", err)

	if onSkipped != nil {
		onSkipped(path)
	}

	return nil
}

func isHiddenWorkPath(path, root string, d fs.DirEntry, allowHiddenRoot bool) bool {
	return d.Name() != "" && strings.HasPrefix(d.Name(), ".") && (!allowHiddenRoot || path != root)
}

func walkWorkFiles(
	root string,
	extensions []string,
	allowHiddenRoot, skipHiddenFiles bool,
	log *slog.Logger,
	onSkipped func(path string),
	visit func(path string, info fs.FileInfo),
) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return walkAccessError(path, root, err, log, onSkipped)
		}

		hidden := isHiddenWorkPath(path, root, d, allowHiddenRoot)

		if d.IsDir() {
			if hidden {
				return filepath.SkipDir
			}

			return nil
		}

		if hidden && skipHiddenFiles {
			return nil
		}

		if !slices.Contains(extensions, strings.ToLower(filepath.Ext(path))) {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			log.Warn("could not stat file", "path", path, "error", err)

			if onSkipped != nil {
				onSkipped(path)
			}

			return nil
		}

		visit(path, info)

		return nil
	})
}

func scanLooseWorkFolders[T any](
	root string,
	log *slog.Logger,
	inspect func(path string) (T, bool, error),
) (map[string]T, map[string]struct{}, error) {
	found := make(map[string]T)
	skipped := make(map[string]struct{})

	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil, err
	}

	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}

		path := filepath.Join(root, entry.Name())

		value, ok, err := inspect(path)
		if err != nil {
			log.Warn("could not inspect loose folder", "path", path, "error", err)
			skipped[path] = struct{}{}

			continue
		}

		if !ok {
			continue
		}

		found[path] = value
	}

	return found, skipped, nil
}

func pathCoveredBySkipped(skipped map[string]struct{}, path string) bool {
	if _, ok := skipped[path]; ok {
		return true
	}

	separator := string(os.PathSeparator)

	for skippedPath := range skipped {
		if strings.HasPrefix(path, skippedPath+separator) {
			return true
		}
	}

	return false
}

// JobQueue is the slice of the job queue the scanner needs. Enqueue always
// adds a job; EnqueueOnce skips the enqueue when an identical job (same
// type and payload) is already pending or running.
type JobQueue interface {
	Enqueue(ctx context.Context, jobType string, payload any) error
	EnqueueOnce(ctx context.Context, jobType string, payload any) error
}

// Scanner scans a single library's root directory and reconciles it with
// the database. Different library types (doujinshi, audio, ...) get their
// own Scanner implementation, selected by the LibraryManager based on
// library.Type.
type Scanner interface {
	Scan(ctx context.Context, lib sqlc.Library) error
}

// ArchiveScanner is the Scanner implementation for libraries of type
// "doujinshi" — image archives (cbz/cbr/zip/rar/7z/pdf) and loose image
// folders.
type ArchiveScanner struct {
	cfg     *config.Config
	queries *sqlc.Queries
	db      *sql.DB
	queue   JobQueue
	log     *slog.Logger
}

// NewArchiveScanner returns the Scanner for doujinshi libraries, which
// reconciles archive files and loose image folders on disk with the archives
// table.
func NewArchiveScanner(cfg *config.Config, queries *sqlc.Queries, db *sql.DB, queue JobQueue, log *slog.Logger) *ArchiveScanner {
	return &ArchiveScanner{
		cfg:     cfg,
		queries: queries,
		db:      db,
		queue:   queue,
		log:     log.With("component", "scanner"),
	}
}

// Scan scans lib's root directory and queues up new jobs for any new or
// updated files, scoping all comparisons to this library so other
// libraries' archives are never touched.
func (s *ArchiveScanner) Scan(ctx context.Context, lib sqlc.Library) error {
	s.log.Info("library scan started", "library_id", lib.ID, "library", lib.Name)

	start := time.Now()

	found := make(map[string]scannedArchive) // path → scan state

	if err := s.walk(ctx, lib.Path, found); err != nil {
		s.log.Warn("archive library root unreadable, skipping scan", "path", lib.Path, "error", err)

		return nil
	}

	loose, skipped, err := s.scanLooseFolders(lib.Path)
	if err != nil {
		s.log.Warn("archive library root unreadable, skipping scan", "path", lib.Path, "error", err)

		return nil
	}

	maps.Copy(found, loose)

	added, updated, removed, err := s.process(ctx, lib, found, skipped)
	if err != nil {
		return err
	}

	s.log.Info("library scan complete",
		"library_id", lib.ID,
		"duration", time.Since(start),
		"added", added,
		"updated", updated,
		"removed", removed,
	)

	return nil
}

// walk() recursively walks a directory and adds any archive files it finds to the found map.
func (s *ArchiveScanner) walk(_ context.Context, root string, found map[string]scannedArchive) error {
	return walkWorkFiles(root, supportedExtensions, false, false, s.log, nil, func(path string, info fs.FileInfo) {
		found[path] = scannedArchive{fingerprint: archive.Fingerprint{Size: info.Size(), ModTime: info.ModTime()}}
	})
}

// scanLooseFolders discovers immediate child directories containing supported
// images anywhere in their subtree. Unreadable child folders are returned as
// skipped so a transient error does not remove their existing archive rows; a
// root read error is returned.
func (s *ArchiveScanner) scanLooseFolders(root string) (map[string]scannedArchive, map[string]struct{}, error) {
	return scanLooseWorkFolders(root, s.log, func(path string) (scannedArchive, bool, error) {
		state, ok, err := archive.InspectLooseFolder(path)
		return scannedArchive{fingerprint: state, isDir: true}, ok, err
	})
}

// process() processes the found files, adding, updating or removing them.
// The diff is scoped to lib's archives only — files belonging to other
// libraries are never considered "missing" here.
func (s *ArchiveScanner) process(ctx context.Context, lib sqlc.Library, found map[string]scannedArchive, skipped map[string]struct{}) (added, updated, removed int, err error) {
	existing, err := s.queries.GetArchiveFilePathsByLibrary(ctx, lib.ID)
	if err != nil {
		return 0, 0, 0, err
	}

	// build a lookup map: path → db record
	inDB := make(map[string]sqlc.GetArchiveFilePathsByLibraryRow, len(existing))
	for _, a := range existing {
		inDB[a.FilePath] = a
	}

	// handle files found on disk
	for path, info := range found {
		record, known := inDB[path]

		if !known {
			if err := s.addArchive(ctx, lib, path, info); err != nil {
				s.log.Error("failed to add archive", "path", path, "error", err)
				continue
			}

			added++

			continue
		}

		if s.hasChanged(record, info) {
			if err := s.updateArchive(ctx, path, record.ID, info); err != nil {
				s.log.Error("failed to update archive", "path", path, "error", err)
				continue
			}

			updated++
		}
	}

	for path, record := range inDB {
		if _, exists := found[path]; !exists {
			if pathCoveredBySkipped(skipped, path) {
				continue
			}

			if err := s.removeArchive(ctx, record.ID, path); err != nil {
				s.log.Error("failed to remove archive", "path", path, "error", err)
				continue
			}

			removed++
		}
	}

	return added, updated, removed, nil
}

// hasChanged() checks if an archive has changed.
func (s *ArchiveScanner) hasChanged(record sqlc.GetArchiveFilePathsByLibraryRow, entry scannedArchive) bool {
	return record.FileSize != entry.fingerprint.Size ||
		!record.ModTime.Equal(entry.fingerprint.ModTime)
}

// addArchive() adds a new archive and queues up necessary jobs.
func (s *ArchiveScanner) addArchive(ctx context.Context, lib sqlc.Library, path string, entry scannedArchive) error {
	var arch sqlc.Archive

	a, err := archive.Open(path)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}

	pages, err := a.Pages()

	// The archive is only read here, so a close failure has nothing to act
	// on; the pages and any read error still matter.
	_ = a.Close()

	if err != nil {
		return fmt.Errorf("list pages: %w", err)
	}

	for range 5 {
		id, err := util.GenerateID()
		if err != nil {
			return err
		}

		title := util.StripExtension(filepath.Base(path))
		if entry.isDir {
			title = filepath.Base(path)
		}

		arch, err = s.queries.CreateArchive(ctx, sqlc.CreateArchiveParams{
			ID:        id,
			LibraryID: lib.ID,
			Title:     title,
			FilePath:  path,
			FileSize:  entry.fingerprint.Size,
			ModTime:   entry.fingerprint.ModTime,
			PageCount: int64(len(pages)),
		})
		if err == nil {
			break
		}

		if !database.IsUniqueConstraintError(err) {
			return err
		}

		s.log.Warn("archive id collision, retrying", "path", path)
	}

	if err := s.queue.Enqueue(ctx, jobs.JobTypeCover, jobs.CoverPayload{
		ArchiveID: arch.ID,
		FilePath:  path,
	}); err != nil {
		return err
	}

	if err := s.queue.Enqueue(ctx, jobs.JobTypePHash, jobs.PHashPayload{
		ArchiveID: arch.ID,
		FilePath:  path,
	}); err != nil {
		return err
	}

	// Per-page thumbnails are generated on demand (see the
	// POST /api/archives/{id}/thumbnails endpoint), not eagerly at scan
	// time — a library scan can touch thousands of archives at once and
	// most of them won't be opened for a while, if ever.

	if err := s.queue.Enqueue(ctx, jobs.JobTypeMetadata, jobs.MetadataPayload{
		ArchiveID: arch.ID,
	}); err != nil {
		return err
	}

	// Search indexing needs no job of its own - archive_fts is kept in sync
	// by SQL triggers on insert/update/delete (see migration 00028).

	s.log.Info("archive added", "path", path, "id", arch.ID, "library_id", lib.ID)

	return nil
}

// updateArchive() updates an existing archive and queues up necessary jobs.
func (s *ArchiveScanner) updateArchive(ctx context.Context, path, id string, entry scannedArchive) error {
	a, err := archive.Open(path)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}

	pages, err := a.Pages()
	_ = a.Close()

	if err != nil {
		return fmt.Errorf("list pages: %w", err)
	}

	if err := s.queries.UpdateArchiveMeta(ctx, sqlc.UpdateArchiveMetaParams{
		ID:        id,
		FileSize:  entry.fingerprint.Size,
		ModTime:   entry.fingerprint.ModTime,
		PageCount: int64(len(pages)),
	}); err != nil {
		return err
	}

	// The file's contents changed, so the stored perceptual hashes are now
	// stale - re-hash so GetDuplicates keeps comparing against current data
	// instead of waiting on the full-library POST /api/admin/phashes backfill.
	if err := s.queue.Enqueue(ctx, jobs.JobTypePHash, jobs.PHashPayload{
		ArchiveID: id,
		FilePath:  path,
	}); err != nil {
		return err
	}

	// re-scrape metadata since the file changed - no need to regenerate
	// thumbnails unless you want to. Search indexing needs no action here
	// either, same as addArchive above.

	// s.queue.Enqueue(ctx, jobs.JobTypeMetadata, jobs.MetadataPayload{ArchiveID: id})

	s.log.Info("archive updated", "id", id)

	return nil
}

// removeArchive() removes an archive and its cache directory.
func (s *ArchiveScanner) removeArchive(ctx context.Context, id, path string) error {
	if err := database.DeleteArchive(ctx, s.queries, s.db, id); err != nil {
		return err
	}

	cacheDir := filepath.Join(s.cfg.Cache.Dir, id)
	if err := os.RemoveAll(cacheDir); err != nil {
		s.log.Warn("failed to remove cache dir", "path", cacheDir, "error", err)
	}

	s.log.Info("archive removed", "path", path, "id", id)

	return nil
}
