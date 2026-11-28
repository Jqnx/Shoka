package jobs

import (
	"Shoka/internal/database/sqlc"
	"Shoka/internal/image"
	"Shoka/internal/metadata"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
)

// JobTypeAudioMetadata is the job type that fills an audio work from DLsite
// after a scan found it without a circle or voice actor.
const JobTypeAudioMetadata = "audio_metadata"

// AudioMetadataPayload selects the audio work to enrich.
type AudioMetadataPayload struct {
	AudioID string `json:"audio_id"`
}

// NewAudioMetadataHandler returns a Handler that fetches a work's DLsite
// product and fills only missing fields. Both the source's enabled state and
// the work's current relations are re-read at run time, so a queued job can
// never overwrite a manual edit made after it was enqueued.
func NewAudioMetadataHandler(
	pipeline *metadata.Pipeline,
	queries *sqlc.Queries,
	db *sql.DB,
	processor *image.Processor,
	log *slog.Logger,
) Handler {
	log = log.With("component", "audio_metadata_job")

	return func(ctx context.Context, job *Job) error {
		var p AudioMetadataPayload
		if err := job.Decode(&p); err != nil {
			return fmt.Errorf("decode payload: %w", err)
		}

		return fillAudioMetadata(ctx, p.AudioID, pipeline, queries, db, processor, log)
	}
}

// fillAudioMetadata re-checks the work at run time: a deleted work, a disabled
// source, or a work that gained a relation after enqueueing is a no-op.
func fillAudioMetadata(
	ctx context.Context,
	audioID string,
	pipeline *metadata.Pipeline,
	queries *sqlc.Queries,
	db *sql.DB,
	processor *image.Processor,
	log *slog.Logger,
) error {
	audio, err := queries.GetAudioByID(ctx, audioID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}

		return fmt.Errorf("get audio %s: %w", audioID, err)
	}

	if !pipeline.IsEnabled(ctx, audio.LibraryID, "dlsite") {
		return nil
	}

	hasRelations, err := queries.AudioHasMetadataRelations(ctx, audio.ID)
	if err != nil {
		return fmt.Errorf("check audio relations: %w", err)
	}

	if hasRelations != nil && *hasRelations {
		return nil
	}

	result, err := pipeline.FetchWithSource(ctx, "dlsite", metadata.Input{
		LibraryID: audio.LibraryID,
		FilePath:  audio.FolderPath,
		Title:     audio.Title,
	})
	if err != nil {
		if errors.Is(err, metadata.ErrUnknownSource) || errors.Is(err, metadata.ErrDisabledSource) {
			return nil
		}

		return err
	}

	if result == nil {
		return nil
	}

	return applyFilledAudioMetadata(ctx, queries, db, processor, audioID, result, log)
}

// applyFilledAudioMetadata re-reads the work after the network fetch and
// applies fill-missing against that fresh row, so edits saved while the fetch
// ran are preserved.
func applyFilledAudioMetadata(
	ctx context.Context,
	queries *sqlc.Queries,
	db *sql.DB,
	processor *image.Processor,
	audioID string,
	result *metadata.Result,
	log *slog.Logger,
) error {
	audio, err := queries.GetAudioByID(ctx, audioID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}

		return fmt.Errorf("reload audio %s: %w", audioID, err)
	}

	hasRelations, err := queries.AudioHasMetadataRelations(ctx, audio.ID)
	if err != nil {
		return fmt.Errorf("recheck audio relations: %w", err)
	}

	if hasRelations != nil && *hasRelations {
		return nil
	}

	if err := metadata.ApplyAudioProduct(ctx, queries, db, processor, audio, result, metadata.AudioApplyFillMissing, log); err != nil {
		return err
	}

	title := audio.Title
	if result.Title != nil {
		title = *result.Title
	}

	log.Info("audio metadata applied", "audio_id", audio.ID, "title", title)

	return nil
}
