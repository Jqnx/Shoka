package jobs

import (
	"Shoka/internal/database/sqlc"
	"Shoka/internal/metadata"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
)

// JobTypeMetadata and JobTypeMetadataRemote are the job types that run the
// local and remote metadata pipelines respectively.
const (
	JobTypeMetadata       = "metadata"
	JobTypeMetadataRemote = "metadata/remote"
)

// MetadataPayload identifies the archive to fetch metadata for and,
// optionally, pins the job to a single named source instead of running the
// whole pipeline.
type MetadataPayload struct {
	ArchiveID string
	// Source optionally pins the job to one named metadata source instead
	// of running the whole priority-ordered pipeline. Empty means "run the
	// pipeline", which is what the scanner enqueues.
	Source string `json:",omitempty"`
}

func (p MetadataPayload) metadataWorkID() string { return p.ArchiveID }
func (p MetadataPayload) metadataSource() string { return p.Source }

type metadataWork struct {
	id        string
	libraryID string
	filePath  string
	title     string
}

type metadataPayload interface {
	metadataWorkID() string
	metadataSource() string
}

func decodeMetadataPayload[P metadataPayload](job *Job) (string, string, error) {
	var p P
	if err := job.Decode(&p); err != nil {
		return "", "", fmt.Errorf("decode payload: %w", err)
	}

	return p.metadataWorkID(), p.metadataSource(), nil
}

func lookupMetadataWork[T any](
	ctx context.Context,
	workID, label string,
	get func(context.Context, string) (T, error),
	convert func(T) metadataWork,
) (metadataWork, bool, error) {
	record, err := get(ctx, workID)
	if errors.Is(err, sql.ErrNoRows) {
		return metadataWork{}, false, nil
	}

	if err != nil {
		return metadataWork{}, false, fmt.Errorf("get %s: %w", label, err)
	}

	return convert(record), true, nil
}

type metadataJobSpec struct {
	label         string
	logKey        string
	decode        func(job *Job) (workID, source string, err error)
	load          func(ctx context.Context, workID string) (metadataWork, bool, error)
	apply         func(ctx context.Context, workID string, result *metadata.Result) error
	enqueueRemote func(ctx context.Context, queue *Queue, workID string) error
}

func newMetadataJobSpec[P metadataPayload, R any](
	label, logKey string,
	get func(context.Context, string) (R, error),
	asWork func(R) metadataWork,
	apply func(context.Context, string, *metadata.Result) error,
	enqueueRemote func(context.Context, *Queue, string) error,
) metadataJobSpec {
	return metadataJobSpec{
		label:  label,
		logKey: logKey,
		decode: func(job *Job) (string, string, error) {
			return decodeMetadataPayload[P](job)
		},
		load: func(ctx context.Context, workID string) (metadataWork, bool, error) {
			return lookupMetadataWork(ctx, workID, label, get, asWork)
		},
		apply:         apply,
		enqueueRemote: enqueueRemote,
	}
}

type metadataApplyFunc func(
	context.Context,
	*sqlc.Queries,
	*sql.DB,
	string,
	*metadata.Result,
) error

func metadataApplier(
	apply metadataApplyFunc,
	queries *sqlc.Queries,
	db *sql.DB,
) func(context.Context, string, *metadata.Result) error {
	return func(ctx context.Context, workID string, result *metadata.Result) error {
		return apply(ctx, queries, db, workID, result)
	}
}

func archiveMetadataWork(arch sqlc.Archive) metadataWork {
	return metadataWork{
		id:        arch.ID,
		libraryID: arch.LibraryID,
		filePath:  arch.FilePath,
		title:     arch.Title,
	}
}

func enqueueArchiveMetadataRemote(ctx context.Context, queue *Queue, workID string) error {
	return queue.Enqueue(ctx, JobTypeMetadataRemote, MetadataPayload{ArchiveID: workID})
}

func archiveMetadataSpec(queries *sqlc.Queries, db *sql.DB) metadataJobSpec {
	return newMetadataJobSpec[MetadataPayload](
		"archive",
		"archive_id",
		queries.GetArchiveByID,
		archiveMetadataWork,
		metadataApplier(metadata.ApplyMetadata, queries, db),
		enqueueArchiveMetadataRemote,
	)
}

func newLocalMetadataHandler(
	spec metadataJobSpec,
	pipeline *metadata.Pipeline,
	logger *slog.Logger,
	queue *Queue,
) Handler {
	return func(ctx context.Context, job *Job) error {
		workID, source, err := spec.decode(job)
		if err != nil {
			return err
		}

		work, found, err := spec.load(ctx, workID)
		if err != nil {
			return err
		}

		if !found {
			logger.Info(spec.label+" deleted, skipping metadata", spec.logKey, workID)

			return nil
		}

		input := metadata.Input{
			WorkID:    work.id,
			LibraryID: work.libraryID,
			FilePath:  work.filePath,
			Title:     work.title,
		}

		// Pinned to one source: run only that, and don't chain the remote
		// job - the caller asked for this source, not "whatever fills the
		// gaps".
		if source != "" {
			result, err := pipeline.FetchWithSource(ctx, source, input)
			if err != nil {
				return skipOrFail(logger, "local", workID, source, err)
			}

			if result == nil {
				return nil
			}

			return spec.apply(ctx, workID, result)
		}

		result, err := pipeline.RunLocal(ctx, input)
		if err != nil {
			return fmt.Errorf("run local metadata pipeline: %w", err)
		}

		if err := spec.apply(ctx, workID, result); err != nil {
			return fmt.Errorf("apply local metadata: %w", err)
		}

		return spec.enqueueRemote(ctx, queue, workID)
	}
}

func newRemoteMetadataHandler(
	spec metadataJobSpec,
	pipeline *metadata.Pipeline,
	logger *slog.Logger,
) Handler {
	return func(ctx context.Context, job *Job) error {
		workID, source, err := spec.decode(job)
		if err != nil {
			return err
		}

		work, found, err := spec.load(ctx, workID)
		if err != nil {
			return err
		}

		if !found {
			logger.Info(spec.label+" deleted, skipping metadata", spec.logKey, workID)

			return nil
		}

		input := metadata.Input{
			WorkID:    work.id,
			LibraryID: work.libraryID,
			FilePath:  work.filePath,
			Title:     work.title,
		}

		if source != "" {
			result, err := pipeline.FetchWithSource(ctx, source, input)
			if err != nil {
				return skipOrFail(logger, "remote", workID, source, err)
			}

			if result == nil {
				return nil
			}

			return spec.apply(ctx, workID, result)
		}

		result, err := pipeline.Run(ctx, input)
		if err != nil {
			return fmt.Errorf("run metadata pipeline: %w", err)
		}

		return spec.apply(ctx, workID, result)
	}
}

// NewMetadataHandler runs local sources only, applies the result, then enqueues
// a remote job to fill any remaining gaps via network sources.
func NewMetadataHandler(pipeline *metadata.Pipeline, queries *sqlc.Queries, db *sql.DB, queue *Queue, logger *slog.Logger) Handler {
	return newLocalMetadataHandler(archiveMetadataSpec(queries, db), pipeline, logger, queue)
}

// NewRemoteMetadataHandler runs the full pipeline (local + remote sources) and
// applies whatever gaps remote sources can fill. Intended for low-concurrency
// execution so network sources are not hammered simultaneously.
func NewRemoteMetadataHandler(pipeline *metadata.Pipeline, queries *sqlc.Queries, db *sql.DB, logger *slog.Logger) Handler {
	return newRemoteMetadataHandler(archiveMetadataSpec(queries, db), pipeline, logger)
}

// skipOrFail decides whether a pinned-source failure is worth retrying.
// A source that's unknown, disabled for this archive's library, or not
// searchable will fail identically on every attempt, so those are logged
// and swallowed rather than burning the job's retry budget. This matters
// for bulk fetches, where one disabled library would otherwise produce a
// retry storm across every archive in it.
func skipOrFail(logger *slog.Logger, stage, workID, source string, err error) error {
	switch {
	case errors.Is(err, metadata.ErrUnknownSource),
		errors.Is(err, metadata.ErrDisabledSource),
		errors.Is(err, metadata.ErrNotSearchable):
		logger.Warn("skipping metadata source",
			"stage", stage, "work_id", workID, "source", source, "reason", err)

		return nil
	default:
		return fmt.Errorf("fetch from source %q: %w", source, err)
	}
}
