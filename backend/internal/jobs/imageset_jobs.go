package jobs

import (
	"Shoka/internal/database/sqlc"
	"Shoka/internal/events"
	"Shoka/internal/image"
	"Shoka/internal/metadata"
	"context"
	"database/sql"
	"fmt"
	"log/slog"
)

// JobTypeImagesetCover is the job type that regenerates an image set's cover.
const JobTypeImagesetCover = "imageset_cover"

// ImagesetCoverPayload selects the image set whose cover should be generated
// and the page to use.
type ImagesetCoverPayload struct {
	ImagesetID string `json:"imageset_id"`
	FilePath   string `json:"file_path"`
	PageIndex  int    `json:"page_index"`
}

// NewImagesetCoverHandler renders the chosen page as the image set's cover
// thumbnail, falling back to page 0 when the index is out of range.
func NewImagesetCoverHandler(processor *image.Processor, queries *sqlc.Queries, log *slog.Logger) Handler {
	return newCoverHandler(processor, coverJobSpec{
		noun:         "imageset",
		openNoun:     "image set",
		logComponent: "imageset_cover_job",
		logKey:       "imageset_id",
		cacheKey:     image.ImagesetCacheKey,
		gone: func(ctx context.Context, workID string) (bool, error) {
			return imagesetGone(ctx, queries, workID)
		},
		decode: func(job *Job) (string, string, int, error) {
			var p ImagesetCoverPayload
			if err := job.Decode(&p); err != nil {
				return "", "", 0, fmt.Errorf("decode payload: %w", err)
			}

			return p.ImagesetID, p.FilePath, p.PageIndex, nil
		},
	}, log)
}

// JobTypeImagesetThumbnail is the job type that generates an image set's
// per-page thumbnails.
const JobTypeImagesetThumbnail = "imageset_thumbnail"

// ImagesetThumbnailPayload identifies the image set and backing file to
// thumbnail.
type ImagesetThumbnailPayload struct {
	ImagesetID string `json:"imageset_id"`
	FilePath   string `json:"file_path"`
}

// NewImagesetThumbnailHandler generates per-page thumbnails for an image set.
// Events are published on the image set's cache key, matching the
// /api/imagesets/{id}/thumbnails/events stream.
func NewImagesetThumbnailHandler(processor *image.Processor, broadcaster *events.ThumbnailBroadcaster, queries *sqlc.Queries, log *slog.Logger) Handler {
	return newThumbnailHandler(processor, broadcaster, thumbnailJobSpec{
		noun:         "imageset",
		openNoun:     "image set",
		logComponent: "imageset_thumbnail_job",
		logKey:       "imageset_id",
		generatedLog: "imageset thumbnails generated",
		cacheKey:     image.ImagesetCacheKey,
		gone: func(ctx context.Context, workID string) (bool, error) {
			return imagesetGone(ctx, queries, workID)
		},
		decode: func(job *Job) (string, string, error) {
			return decodeThumbnailJobPayload(job, func(p ImagesetThumbnailPayload) (string, string) {
				return p.ImagesetID, p.FilePath
			})
		},
	}, log)
}

// JobTypeImagesetMetadata and JobTypeImagesetMetadataRemote run the local and
// remote metadata pipelines for an image set.
const (
	JobTypeImagesetMetadata       = "imageset_metadata"
	JobTypeImagesetMetadataRemote = "imageset_metadata/remote"
)

// ImagesetMetadataPayload identifies the image set to fetch metadata for and,
// optionally, pins the fetch to one named source.
type ImagesetMetadataPayload struct {
	ImagesetID string `json:"imageset_id"`
	Source     string `json:",omitempty"`
}

func (p ImagesetMetadataPayload) metadataWorkID() string { return p.ImagesetID }
func (p ImagesetMetadataPayload) metadataSource() string { return p.Source }

func imagesetMetadataWork(imageset sqlc.Imageset) metadataWork {
	return metadataWork{
		id:        imageset.ID,
		libraryID: imageset.LibraryID,
		filePath:  imageset.FilePath,
		title:     imageset.Title,
	}
}

func enqueueImagesetMetadataRemote(ctx context.Context, queue *Queue, workID string) error {
	return queue.Enqueue(ctx, JobTypeImagesetMetadataRemote, ImagesetMetadataPayload{ImagesetID: workID})
}

func imagesetMetadataSpec(queries *sqlc.Queries, db *sql.DB) metadataJobSpec {
	return newMetadataJobSpec[ImagesetMetadataPayload](
		"imageset",
		"imageset_id",
		queries.GetImagesetByID,
		imagesetMetadataWork,
		metadataApplier(metadata.ApplyImagesetMetadata, queries, db),
		enqueueImagesetMetadataRemote,
	)
}

// NewImagesetMetadataHandler runs local sources only, applies the result, then
// enqueues a remote job to fill remaining gaps.
func NewImagesetMetadataHandler(pipeline *metadata.Pipeline, queries *sqlc.Queries, db *sql.DB, queue *Queue, logger *slog.Logger) Handler {
	return newLocalMetadataHandler(imagesetMetadataSpec(queries, db), pipeline, logger, queue)
}

// NewRemoteImagesetMetadataHandler runs the full pipeline for an image set.
func NewRemoteImagesetMetadataHandler(pipeline *metadata.Pipeline, queries *sqlc.Queries, db *sql.DB, logger *slog.Logger) Handler {
	return newRemoteMetadataHandler(imagesetMetadataSpec(queries, db), pipeline, logger)
}

func imagesetGone(ctx context.Context, q *sqlc.Queries, imagesetID string) (bool, error) {
	exists, err := q.HasImageset(ctx, imagesetID)
	if err != nil {
		return false, err
	}

	return !exists, nil
}
