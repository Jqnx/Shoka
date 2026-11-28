package jobs

import (
	"Shoka/internal/database/sqlc"
	"Shoka/internal/image"
	"Shoka/internal/metadata"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

// JobTypeAudioCover is the job type that regenerates an audio work's cover
// thumbnail from its chosen image.
const JobTypeAudioCover = "audio_cover"

// AudioCoverPayload selects the audio work whose cover should be generated.
type AudioCoverPayload struct {
	AudioID string `json:"audio_id"`
}

// NewAudioCoverHandler returns a Handler that renders the work's chosen image
// as its cover thumbnail. Both the image list and audio.cover_index are read
// from the database at run time, so a stale payload can never write a cover
// that no longer matches the work's current images or selection.
func NewAudioCoverHandler(processor *image.Processor, queries *sqlc.Queries, log *slog.Logger) Handler {
	log = log.With("component", "audio_cover_job")

	return func(ctx context.Context, job *Job) error {
		var p AudioCoverPayload
		if err := job.Decode(&p); err != nil {
			return fmt.Errorf("decode payload: %w", err)
		}

		// Registered before the existence check so it also covers a delete
		// that lands during GenerateAudioCover: that delete already evicted the
		// cache directory, so this reclaims whatever was written after it.
		defer func() {
			if _, err := queries.GetAudioByID(ctx, p.AudioID); errors.Is(err, sql.ErrNoRows) {
				_ = processor.EvictAll(image.AudioCacheKey(p.AudioID))
			}
		}()

		// A scan or SetCover can change the selection while an image decodes.
		// One extra pass renders the latest choice in this invocation instead
		// of leaving the cover absent until a queue retry (the first retry
		// backs off 30s).
		for range 2 {
			changed, err := renderChosenAudioCover(ctx, processor, queries, log, p.AudioID)
			if err != nil {
				return err
			}

			if !changed {
				return nil
			}
		}

		if err := processor.EvictAll(image.AudioCacheKey(p.AudioID)); err != nil {
			return err
		}

		return fmt.Errorf("audio %s cover selection changed during generation", p.AudioID)
	}
}

// renderChosenAudioCover renders the work's currently-selected image. changed
// reports that the selection or image list moved while the image was decoding,
// so the caller should render again from the latest row. Missing images and
// deleted works are a no-op: there is nothing this job can do until a scan.
func renderChosenAudioCover(
	ctx context.Context,
	processor *image.Processor,
	queries *sqlc.Queries,
	log *slog.Logger,
	audioID string,
) (changed bool, err error) {
	audio, err := queries.GetAudioByID(ctx, audioID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, processor.EvictAll(image.AudioCacheKey(audioID))
		}

		return false, fmt.Errorf("get audio %s: %w", audioID, err)
	}

	images, err := queries.GetAudioImages(ctx, audioID)
	if err != nil {
		return false, fmt.Errorf("get audio images: %w", err)
	}

	handled, changed, err := renderImportedAudioCover(ctx, processor, queries, log, audio)
	if err != nil {
		return false, err
	}

	if handled {
		return changed, nil
	}

	if len(images) == 0 {
		return retryImportedCoverAfterEmptyScan(ctx, processor, queries, audioID, audio.CoverUrl)
	}

	index := image.AudioCoverIndex(audio.CoverIndex, len(images))
	relativePath := images[index].RelativePath

	//nolint:gosec // G304: relativePath comes from the scanner's audio_image rows, which are built under the work's folder
	f, err := os.Open(filepath.Join(audio.FolderPath, relativePath))
	if err != nil {
		if os.IsNotExist(err) {
			log.Warn("cover image missing, waiting for next scan",
				"audio_id", audioID, "path", relativePath)

			return false, nil
		}

		return false, fmt.Errorf("open cover image: %w", err)
	}
	defer func() { _ = f.Close() }()

	if err := processor.GenerateAudioCover(ctx, audioID, f); err != nil {
		return false, err
	}

	if audio.CoverUrl != "" {
		// The imported cover failed to download and this local image is the
		// fallback. audioCoverCurrent would report stale forever because the
		// row still names the remote source, so accept the fallback and let a
		// later scan or cover job retry the URL.
		return false, nil
	}

	current, err := audioCoverCurrent(ctx, queries, audioID, relativePath, "")
	if err != nil {
		return false, err
	}

	return !current, nil
}

// retryImportedCoverAfterEmptyScan evicts the cache for a work with no local
// images, unless a metadata job changed cover_url after this render read the
// row: then changed=true retries the imported cover instead of deleting the
// file the other job just wrote. A URL that is still the one that just failed
// is not a change; retrying it only fails the job again.
func retryImportedCoverAfterEmptyScan(
	ctx context.Context,
	processor *image.Processor,
	queries *sqlc.Queries,
	audioID, seenCoverURL string,
) (changed bool, err error) {
	latest, err := queries.GetAudioByID(ctx, audioID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, processor.EvictAll(image.AudioCacheKey(audioID))
		}

		return false, fmt.Errorf("recheck audio %s: %w", audioID, err)
	}

	if latest.CoverUrl != "" {
		return latest.CoverUrl != seenCoverURL, nil
	}

	return false, processor.EvictAll(image.AudioCacheKey(audioID))
}

// renderImportedAudioCover renders the stored DLsite cover. handled is false
// when the work has no imported cover or the download failed, in which case
// the caller falls back to the local gallery image.
func renderImportedAudioCover(
	ctx context.Context,
	processor *image.Processor,
	queries *sqlc.Queries,
	log *slog.Logger,
	audio sqlc.Audio,
) (handled, changed bool, err error) {
	if audio.CoverUrl == "" {
		return false, false, nil
	}

	data, err := metadata.DownloadDLsiteCover(ctx, audio.CoverUrl)
	if err != nil {
		log.Warn("download imported audio cover failed, falling back to local image",
			"audio_id", audio.ID, "url", audio.CoverUrl, "error", err)

		return false, false, nil
	}

	if err := processor.GenerateAudioCover(ctx, audio.ID, bytes.NewReader(data)); err != nil {
		return true, false, err
	}

	current, err := audioCoverCurrent(ctx, queries, audio.ID, "", audio.CoverUrl)
	if err != nil {
		return true, false, err
	}

	return true, !current, nil
}

// audioCoverCurrent reports whether the rendered source is still the one the
// row selects. GenerateAudioCover writes atomically, but it renders whatever
// the selection was before the check ran, so a changed selection, image list,
// or imported cover URL would otherwise leave the wrong cover in place.
func audioCoverCurrent(
	ctx context.Context,
	queries *sqlc.Queries,
	audioID, relativePath, coverURL string,
) (bool, error) {
	audio, err := queries.GetAudioByID(ctx, audioID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}

		return false, fmt.Errorf("recheck audio %s: %w", audioID, err)
	}

	if coverURL != "" {
		return audio.CoverUrl == coverURL, nil
	}

	if audio.CoverUrl != "" {
		return false, nil
	}

	latest, err := queries.GetAudioImages(ctx, audioID)
	if err != nil {
		return false, fmt.Errorf("recheck audio images: %w", err)
	}

	if len(latest) == 0 {
		return false, nil
	}

	index := image.AudioCoverIndex(audio.CoverIndex, len(latest))

	return latest[index].RelativePath == relativePath, nil
}
