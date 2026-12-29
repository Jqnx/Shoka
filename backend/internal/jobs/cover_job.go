// Package jobs implements the background job system: the payload types and
// handlers for each job type, the queue that persists them, and the worker
// pool that claims and executes them.
package jobs

import (
	"Shoka/internal/database/sqlc"
	"Shoka/internal/image"
	"Shoka/internal/library/archive"
	"context"
	"fmt"
	"log/slog"
)

// JobTypeCover is the job type that regenerates an archive's cover thumbnail.
const JobTypeCover = "cover"

const archiveWorkNoun = "archive"

// CoverPayload selects the archive whose cover should be generated and the
// page to use as the cover.
type CoverPayload struct {
	FilePath  string `json:"file_path"`
	ArchiveID string `json:"archive_id"`
	// PageIndex is the 0-based page to use as the cover (archive.cover_page).
	// Zero value is page 0 - the historical, only behaviour before covers
	// became choosable - so every pre-existing enqueue site (scan, bulk
	// regenerate) keeps working unchanged.
	PageIndex int `json:"page_index"`
}

type coverJobSpec struct {
	noun         string
	openNoun     string
	logComponent string
	logKey       string
	cacheKey     func(workID string) string
	gone         func(ctx context.Context, workID string) (bool, error)
	decode       func(job *Job) (workID, filePath string, pageIndex int, err error)
}

func newCoverHandler(processor *image.Processor, spec coverJobSpec, log *slog.Logger) Handler {
	log = log.With("component", spec.logComponent)

	return func(ctx context.Context, job *Job) error {
		workID, filePath, pageIndex, err := spec.decode(job)
		if err != nil {
			return err
		}

		key := spec.cacheKey(workID)

		// Registered first so it also runs on the early returns below: a
		// delete that lands between the existence check and the thumbnail
		// write leaves that write behind, and this reclaims it.
		defer func() {
			if gone, err := spec.gone(ctx, workID); err == nil && gone {
				_ = processor.EvictAll(key)
			}
		}()

		gone, err := spec.gone(ctx, workID)
		if err != nil {
			return fmt.Errorf("check %s %s: %w", spec.noun, workID, err)
		}

		if gone {
			log.Info(spec.noun+" deleted, skipping cover", spec.logKey, workID)

			return nil
		}

		a, err := archive.Open(filePath)
		if err != nil {
			return fmt.Errorf("open %s: %w", spec.openNoun, err)
		}
		defer func() { _ = a.Close() }()

		pages, err := a.Pages()
		if err != nil {
			return fmt.Errorf("list pages: %w", err)
		}

		if len(pages) == 0 {
			return fmt.Errorf("%s %s has no pages", spec.noun, workID)
		}

		index := pageIndex
		if index < 0 || index >= len(pages) {
			index = 0
		}

		page := pages[index]

		r, err := a.Extract(page)
		if err != nil {
			return fmt.Errorf("extract page %d: %w", page.Index, err)
		}

		if err := processor.GenerateThumbnail(ctx, key, page.Index, r); err != nil {
			_ = r.Close()
			return err
		}

		_ = r.Close()

		return nil
	}
}

// NewCoverHandler returns a Handler that renders the chosen page as the
// archive's cover thumbnail, falling back to page 0 when the requested index
// is out of range.
func NewCoverHandler(processor *image.Processor, queries *sqlc.Queries, log *slog.Logger) Handler {
	return newCoverHandler(processor, coverJobSpec{
		noun:         archiveWorkNoun,
		openNoun:     archiveWorkNoun,
		logComponent: "cover_job",
		logKey:       "archive_id",
		cacheKey:     func(id string) string { return id },
		gone: func(ctx context.Context, workID string) (bool, error) {
			return archiveGone(ctx, queries, workID)
		},
		decode: func(job *Job) (string, string, int, error) {
			var p CoverPayload
			if err := job.Decode(&p); err != nil {
				return "", "", 0, fmt.Errorf("decode payload: %w", err)
			}

			return p.ArchiveID, p.FilePath, p.PageIndex, nil
		},
	}, log)
}
