package library

import (
	"Shoka/internal/config"
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/image"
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
	"time"
)

var imagesetExtensions = []string{".cbz", ".cbr", ".zip", ".rar", ".7z"}

type scannedImageset struct {
	scannedArchive
	pageCount int
}

// ImagesetScanner scans an imageset library into the imageset table. It
// accepts image-only archives and loose image folders, excluding PDFs.
type ImagesetScanner struct {
	cfg     *config.Config
	queries *sqlc.Queries
	queue   JobQueue
	log     *slog.Logger
}

// NewImagesetScanner returns the Scanner for imageset libraries.
func NewImagesetScanner(cfg *config.Config, queries *sqlc.Queries, _ *sql.DB, queue JobQueue, log *slog.Logger) *ImagesetScanner {
	return &ImagesetScanner{
		cfg:     cfg,
		queries: queries,
		queue:   queue,
		log:     log.With("component", "imageset_scanner"),
	}
}

// Scan scans lib's root directory and reconciles imagesets scoped to this
// library.
func (s *ImagesetScanner) Scan(ctx context.Context, lib sqlc.Library) error {
	s.log.Info("image set library scan started", "library_id", lib.ID, "library", lib.Name)

	start := time.Now()

	found := make(map[string]scannedImageset)
	skipped := make(map[string]struct{})

	if err := s.walk(lib.Path, found, skipped); err != nil {
		s.log.Warn("image set library root unreadable, skipping scan", "path", lib.Path, "error", err)

		return nil
	}

	loose, looseSkipped, err := s.scanLooseFolders(lib.Path)
	if err != nil {
		s.log.Warn("image set library root unreadable, skipping scan", "path", lib.Path, "error", err)

		return nil
	}

	maps.Copy(found, loose)
	maps.Copy(skipped, looseSkipped)

	added, updated, removed, err := s.process(ctx, lib, found, skipped)
	if err != nil {
		return err
	}

	s.log.Info("image set library scan complete",
		"library_id", lib.ID,
		"duration", time.Since(start),
		"added", added,
		"updated", updated,
		"removed", removed,
	)

	return nil
}

func (s *ImagesetScanner) walk(root string, found map[string]scannedImageset, skipped map[string]struct{}) error {
	return walkWorkFiles(root, imagesetExtensions, true, true, s.log, func(path string) {
		skipped[path] = struct{}{}
	}, func(path string, info fs.FileInfo) {
		found[path] = scannedImageset{
			scannedArchive{fingerprint: archive.Fingerprint{Size: info.Size(), ModTime: info.ModTime()}},
			0,
		}
	})
}

func (s *ImagesetScanner) scanLooseFolders(root string) (map[string]scannedImageset, map[string]struct{}, error) {
	return scanLooseWorkFolders(root, s.log, func(path string) (scannedImageset, bool, error) {
		state, pages, ok, err := archive.InspectLooseFolderPages(path)

		return scannedImageset{
			scannedArchive{fingerprint: state, isDir: true},
			pages,
		}, ok, err
	})
}

//nolint:gocyclo // mirrors the archive scanner's add/update/remove reconciliation
func (s *ImagesetScanner) process(ctx context.Context, lib sqlc.Library, found map[string]scannedImageset, skipped map[string]struct{}) (added, updated, removed int, err error) {
	existing, err := s.queries.GetImagesetFilePathsByLibrary(ctx, lib.ID)
	if err != nil {
		return 0, 0, 0, err
	}

	inDB := make(map[string]sqlc.GetImagesetFilePathsByLibraryRow, len(existing))
	for _, item := range existing {
		inDB[item.FilePath] = item
	}

	for path, info := range found {
		record, known := inDB[path]

		if known && !s.hasChanged(record, info) {
			continue
		}

		pageCount := info.pageCount
		if pageCount == 0 {
			pageCount, err = s.pageCount(path)
			if err != nil {
				s.log.Warn("could not inspect image set", "path", path, "error", err)

				continue
			}
		}

		if pageCount == 0 {
			if known {
				if err := s.removeImageset(ctx, record.ID, path); err != nil {
					s.log.Error("failed to remove imageset", "path", path, "error", err)
				} else {
					removed++

					delete(inDB, path)
				}
			}

			continue
		}

		if !known {
			if err := s.addImageset(ctx, lib, path, info, pageCount); err != nil {
				s.log.Error("failed to add imageset", "path", path, "error", err)

				continue
			}

			added++

			continue
		}

		if s.hasChanged(record, info) {
			if err := s.updateImageset(ctx, path, record.ID, info, pageCount); err != nil {
				s.log.Error("failed to update imageset", "path", path, "error", err)

				continue
			}

			updated++
		}
	}

	for path, record := range inDB {
		if _, exists := found[path]; exists {
			continue
		}

		if pathCoveredBySkipped(skipped, path) {
			continue
		}

		if err := s.removeImageset(ctx, record.ID, path); err != nil {
			s.log.Error("failed to remove imageset", "path", path, "error", err)

			continue
		}

		removed++
	}

	return added, updated, removed, nil
}

func (s *ImagesetScanner) pageCount(path string) (int, error) {
	a, err := archive.Open(path)
	if err != nil {
		return 0, fmt.Errorf("open image set: %w", err)
	}

	pages, err := a.Pages()
	_ = a.Close()

	if err != nil {
		return 0, fmt.Errorf("list pages: %w", err)
	}

	return len(pages), nil
}

func (s *ImagesetScanner) hasChanged(record sqlc.GetImagesetFilePathsByLibraryRow, entry scannedImageset) bool {
	return record.FileSize != entry.fingerprint.Size ||
		!record.ModTime.Equal(entry.fingerprint.ModTime)
}

func (s *ImagesetScanner) addImageset(ctx context.Context, lib sqlc.Library, path string, entry scannedImageset, pageCount int) error {
	var created sqlc.Imageset

	title := util.StripExtension(filepath.Base(path))
	if entry.isDir {
		title = filepath.Base(path)
	}

	for range 5 {
		id, err := util.GenerateID()
		if err != nil {
			return err
		}

		created, err = s.queries.CreateImageset(ctx, sqlc.CreateImagesetParams{
			ID:        id,
			LibraryID: lib.ID,
			Title:     title,
			FilePath:  path,
			FileSize:  entry.fingerprint.Size,
			ModTime:   entry.fingerprint.ModTime,
			PageCount: int64(pageCount),
		})
		if err == nil {
			break
		}

		if !database.IsUniqueConstraintError(err) {
			return err
		}

		s.log.Warn("imageset id collision, retrying", "path", path)
	}

	if created.ID == "" {
		return fmt.Errorf("failed to create imageset for %s after retries", path)
	}

	if err := s.queue.Enqueue(ctx, jobs.JobTypeImagesetCover, jobs.ImagesetCoverPayload{
		ImagesetID: created.ID,
		FilePath:   path,
	}); err != nil {
		return err
	}

	if err := s.queue.Enqueue(ctx, jobs.JobTypeImagesetMetadata, jobs.ImagesetMetadataPayload{
		ImagesetID: created.ID,
	}); err != nil {
		return err
	}

	s.log.Info("imageset added", "path", path, "id", created.ID, "library_id", lib.ID)

	return nil
}

func (s *ImagesetScanner) updateImageset(ctx context.Context, path, id string, entry scannedImageset, pageCount int) error {
	if err := s.queries.UpdateImagesetMeta(ctx, sqlc.UpdateImagesetMetaParams{
		ID:        id,
		FileSize:  entry.fingerprint.Size,
		ModTime:   entry.fingerprint.ModTime,
		PageCount: int64(pageCount),
	}); err != nil {
		return err
	}

	s.log.Info("imageset updated", "path", path, "id", id)

	return nil
}

func (s *ImagesetScanner) removeImageset(ctx context.Context, id, path string) error {
	if err := s.queries.DeleteImageset(ctx, id); err != nil {
		return err
	}

	cacheDir := filepath.Join(s.cfg.Cache.Dir, image.ImagesetCacheKey(id))
	if err := os.RemoveAll(cacheDir); err != nil {
		s.log.Warn("failed to remove cache dir", "path", cacheDir, "error", err)
	}

	s.log.Info("imageset removed", "path", path, "id", id)

	return nil
}
