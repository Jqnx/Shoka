package jobs

import (
	"Shoka/internal/database/sqlc"
	"Shoka/internal/events"
	"Shoka/internal/image"
	"Shoka/internal/library/archive"
	"context"
	"fmt"
	"log/slog"
)

// JobTypeThumbnail is the job type that generates an archive's per-page
// thumbnails.
const JobTypeThumbnail = "thumbnail"

// ThumbnailPayload identifies the archive and backing file to thumbnail.
type ThumbnailPayload struct {
	FilePath  string `json:"file_path"`
	ArchiveID string `json:"archive_id"`
}

type thumbnailJobSpec struct {
	noun         string
	openNoun     string
	logComponent string
	logKey       string
	generatedLog string
	cacheKey     func(workID string) string
	gone         func(ctx context.Context, workID string) (bool, error)
	decode       func(job *Job) (workID, filePath string, err error)
}

func newThumbnailHandler(
	processor *image.Processor,
	broadcaster *events.ThumbnailBroadcaster,
	spec thumbnailJobSpec,
	log *slog.Logger,
) Handler {
	log = log.With("component", spec.logComponent)

	return func(ctx context.Context, job *Job) (err error) {
		workID, filePath, err := spec.decode(job)
		if err != nil {
			return err
		}

		key := spec.cacheKey(workID)

		defer func() {
			if err != nil && job.Attempts >= job.MaxAttempts {
				broadcaster.Publish(key, events.ThumbnailEvent{Done: true, Error: err.Error()})
			}
		}()

		// Outer return-path cleanup, so the skip below and a mid-loop abort
		// are both covered: a delete that lands between an existence check and
		// its thumbnail write leaves that write behind, and this reclaims it.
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
			log.Info(spec.noun+" deleted, skipping thumbnails", spec.logKey, workID)
			broadcaster.Publish(key, events.ThumbnailEvent{Done: true})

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

		generated, err := thumbnailPages(ctx, thumbDeps{
			processor:   processor,
			broadcaster: broadcaster,
			log:         log,
			cacheKey:    key,
			gone: func(ctx context.Context) (bool, error) {
				return spec.gone(ctx, workID)
			},
		}, a, pages)
		if err != nil {
			return err
		}

		log.Info(spec.generatedLog,
			spec.logKey, workID, "generated", generated, "total_pages", len(pages))
		broadcaster.Publish(key, events.ThumbnailEvent{Done: true})

		return nil
	}
}

func decodeThumbnailJobPayload[P any](
	job *Job,
	extract func(P) (workID, filePath string),
) (string, string, error) {
	var p P
	if err := job.Decode(&p); err != nil {
		return "", "", fmt.Errorf("decode payload: %w", err)
	}

	workID, filePath := extract(p)

	return workID, filePath, nil
}

// NewThumbnailHandler generates per-page thumbnails for an archive.
// broadcaster is notified as each page becomes ready (including pages
// skipped because they already exist) and once more when the whole
// archive reaches a terminal state, so SSE subscribers (see the
// /thumbnails/events endpoint) can reflect progress live.
//
// A failure is only reported as terminal (Done+Error) once this was the
// job's last allowed attempt (job.Attempts >= job.MaxAttempts) — the queue
// retries failed jobs with backoff, so an error on an earlier attempt
// isn't "done," it's "about to be retried," and subscribers shouldn't be
// told otherwise.
func NewThumbnailHandler(processor *image.Processor, broadcaster *events.ThumbnailBroadcaster, queries *sqlc.Queries, log *slog.Logger) Handler {
	return newThumbnailHandler(processor, broadcaster, thumbnailJobSpec{
		noun:         archiveWorkNoun,
		openNoun:     archiveWorkNoun,
		logComponent: "thumbnail_job",
		logKey:       "archive_id",
		generatedLog: "thumbnails generated",
		cacheKey:     func(id string) string { return id },
		gone: func(ctx context.Context, workID string) (bool, error) {
			return archiveGone(ctx, queries, workID)
		},
		decode: func(job *Job) (string, string, error) {
			return decodeThumbnailJobPayload(job, func(p ThumbnailPayload) (string, string) {
				return p.ArchiveID, p.FilePath
			})
		},
	}, log)
}

// thumbDeps is what the per-page loop needs: the processor that owns the cache
// layout, the provider of the archive rows, and the SSE broadcaster.
type thumbDeps struct {
	processor   *image.Processor
	broadcaster *events.ThumbnailBroadcaster
	log         *slog.Logger
	cacheKey    string
	gone        func(context.Context) (bool, error)
}

// thumbnailPages renders every page whose thumbnail is missing and reports how
// many it generated. It returns early, without error, once the archive has been
// deleted: that delete evicted this archive's cache directory, so the pages
// left would only recreate what was just removed. Publishing the archive's
// terminal Done event is the caller's job, so both endings send exactly one.
func thumbnailPages(ctx context.Context, deps thumbDeps, a archive.Archive, pages []archive.Page) (int, error) {
	generated := 0

	for _, page := range pages {
		gone, err := deps.gone(ctx)
		if err != nil {
			return generated, err
		}

		if gone {
			deps.log.Info("work deleted, stopping thumbnail generation",
				"cache_key", deps.cacheKey, "page", page.Index)

			return generated, nil
		}

		// Skip pages that already have a thumbnail (e.g. page 0, which the
		// cover job usually generates first) — checking before extracting
		// avoids paying the decompression cost again.
		if deps.processor.ThumbPath(deps.cacheKey, page.Index) != "" {
			deps.broadcaster.Publish(deps.cacheKey, events.ThumbnailEvent{Index: page.Index})

			continue
		}

		r, err := a.Extract(page)
		if err != nil {
			return generated, fmt.Errorf("extract page %d: %w", page.Index, err)
		}

		err = deps.processor.GenerateThumbnail(ctx, deps.cacheKey, page.Index, r)
		_ = r.Close()

		if err != nil {
			return generated, err
		}

		generated++

		deps.broadcaster.Publish(deps.cacheKey, events.ThumbnailEvent{Index: page.Index})
	}

	// Every page now has a thumbnail: leave the marker the list reads (see
	// Processor.ThumbsReady). Written last, so a list never sees it before the
	// thumbnails it vouches for exist, and a failure to write it fails the
	// job.
	if err := deps.processor.MarkThumbsReady(deps.cacheKey, len(pages)); err != nil {
		return generated, fmt.Errorf("mark thumbs ready: %w", err)
	}

	return generated, nil
}
