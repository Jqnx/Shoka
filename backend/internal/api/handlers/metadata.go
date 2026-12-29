package handlers

import (
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/image"
	"Shoka/internal/library/archive"
	"Shoka/internal/metadata"
	"Shoka/internal/metadata/sources"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

// MetadataHandler serves the metadata source, search, fetch, and
// ComicInfo.xml export endpoints.
type MetadataHandler struct {
	queries   *sqlc.Queries
	pipeline  *metadata.Pipeline
	logger    *slog.Logger
	db        *sql.DB
	processor *image.Processor
}

// NewMetadataHandler returns a MetadataHandler backed by the given queries,
// database, metadata pipeline, and image processor.
func NewMetadataHandler(queries *sqlc.Queries, db *sql.DB, pipeline *metadata.Pipeline, processor *image.Processor, logger *slog.Logger) *MetadataHandler {
	return &MetadataHandler{
		queries:   queries,
		db:        db,
		pipeline:  pipeline,
		processor: processor,
		logger:    logger.With("handler", "metadata"),
	}
}

// GetSources godoc
//
//	@Summary		List metadata sources
//	@Description	Returns all registered metadata sources and their enabled state for a library
//	@Tags			metadata
//	@Produce		json
//	@Param			library_id	query		string	true	"Library ID"
//	@Success		200	{array}		metadata.SourceInfo
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Router			/api/metadata/sources [get]
func (h *MetadataHandler) GetSources(w http.ResponseWriter, r *http.Request) {
	libraryID := r.URL.Query().Get("library_id")
	if libraryID == "" {
		response.BadRequest(w, "library_id is required")
		return
	}

	if !auth.LibraryScopeFromContext(r.Context()).Allows(libraryID) {
		response.NotFound(w, "library not found")
		return
	}

	response.JSON(w, http.StatusOK, h.pipeline.Sources(r.Context(), libraryID))
}

// FetchMetadata godoc
//
//	@Summary		Fetch metadata for an archive
//	@Description	Runs the full metadata pipeline for the given archive and applies results
//	@Tags			metadata
//	@Produce		json
//	@Param			id	path		string	true	"Archive ID"
//	@Success		200	{object}	metadata.Result
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/archives/{id}/metadata [post]
func (h *MetadataHandler) FetchMetadata(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	archive, err := h.queries.GetArchiveByID(r.Context(), id)
	if err != nil {
		response.NotFound(w, "archive not found")
		return
	}

	result, err := h.pipeline.Run(r.Context(), metadata.Input{
		WorkID:    archive.ID,
		LibraryID: archive.LibraryID,
		FilePath:  archive.FilePath,
		Title:     archive.Title,
	})
	if err != nil {
		h.logger.Error("metadata pipeline failed", "archive_id", id, "error", err)
		response.InternalError(w, "failed to fetch metadata")

		return
	}

	response.JSON(w, http.StatusOK, result)
}

// FetchMetadataFromSource godoc
//
//	@Summary		Fetch metadata from a specific source
//	@Description	Runs a single named metadata source for the given archive
//	@Tags			metadata
//	@Produce		json
//	@Param			id		path		string	true	"Archive ID"
//	@Param			source	path		string	true	"Source name (e.g. e-hentai, nhentai, comicinfo, nhentai-meta)"
//	@Success		200		{object}	metadata.Result
//	@Failure		403		{object}	response.Error
//	@Failure		404		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/archives/{id}/metadata/{source} [post]
func (h *MetadataHandler) FetchMetadataFromSource(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sourceName := chi.URLParam(r, "source")

	archive, err := h.queries.GetArchiveByID(r.Context(), id)
	if err != nil {
		response.NotFound(w, "archive not found")
		return
	}

	result, err := h.pipeline.FetchWithSource(r.Context(), sourceName, metadata.Input{
		WorkID:    archive.ID,
		LibraryID: archive.LibraryID,
		FilePath:  archive.FilePath,
		Title:     archive.Title,
	})
	if err != nil {
		switch {
		case errors.Is(err, metadata.ErrUnknownSource):
			response.NotFound(w, err.Error())
		case errors.Is(err, metadata.ErrDisabledSource):
			response.Forbidden(w, err.Error())
		default:
			response.InternalError(w, err.Error())
		}

		return
	}

	if result == nil {
		response.NotFound(w, fmt.Sprintf("source %q found no metadata for this archive", sourceName))
		return
	}

	response.JSON(w, http.StatusOK, result)
}

// SaveMetadataToFile godoc
//
//	@Summary		Save metadata to archive
//	@Description	Writes current metadata as ComicInfo.xml into the archive while preserving its format
//	@Tags			metadata
//	@Param			id	path	string	true	"Archive ID"
//	@Success		204
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		422	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/archives/{id}/metadata/save [post]
func (h *MetadataHandler) SaveMetadataToFile(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	arch, err := h.queries.GetArchiveByID(r.Context(), id)
	if err != nil {
		response.NotFound(w, "archive not found")
		return
	}

	result, err := database.GetArchiveMetadata(r.Context(), h.queries, id)
	if err != nil {
		response.InternalError(w, "failed to load metadata")
		return
	}

	data, err := sources.MarshalComicInfo(result)
	if err != nil {
		response.InternalError(w, "failed to build ComicInfo.xml")
		return
	}

	a, err := archive.Open(arch.FilePath)
	if err != nil {
		response.InternalError(w, "failed to open archive")
		return
	}
	defer func() { _ = a.Close() }()

	if err := a.WriteFile(r.Context(), "ComicInfo.xml", data); err != nil {
		response.UnprocessableEntity(w, err.Error())
		return
	}

	h.updateArchiveMetaAfterSave(r.Context(), id, arch)

	response.NoContent(w)
}

func (h *MetadataHandler) updateArchiveMetaAfterSave(ctx context.Context, id string, arch sqlc.Archive) {
	fingerprint, ok, err := archive.SourceFingerprint(arch.FilePath)
	if err != nil {
		h.logger.Warn("inspect archive after metadata save failed", "id", id, "path", arch.FilePath, "error", err)

		return
	}

	if !ok {
		h.logger.Warn("loose folder has no image pages after metadata save", "id", id, "path", arch.FilePath)

		return
	}

	updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	if err := h.queries.UpdateArchiveMeta(updateCtx, sqlc.UpdateArchiveMetaParams{
		ID:        id,
		FileSize:  fingerprint.Size,
		ModTime:   fingerprint.ModTime,
		PageCount: arch.PageCount,
	}); err != nil {
		h.logger.Error("update archive metadata failed", "id", id, "error", err)
	}
}

// DownloadComicInfo godoc
//
//	@Summary		Download metadata as ComicInfo.xml
//	@Description	Returns the archive's current metadata as a ComicInfo.xml file download
//	@Tags			metadata
//	@Produce		application/xml
//	@Param			id	path	string	true	"Archive ID"
//	@Success		200
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/archives/{id}/metadata/download [get]
func (h *MetadataHandler) DownloadComicInfo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	arch, err := h.queries.GetArchiveByID(r.Context(), id)
	if err != nil {
		response.NotFound(w, "archive not found")
		return
	}

	if !auth.LibraryScopeFromContext(r.Context()).Allows(arch.LibraryID) {
		response.NotFound(w, "archive not found")
		return
	}

	result, err := database.GetArchiveMetadata(r.Context(), h.queries, id)
	if err != nil {
		h.logger.Error("load metadata failed", "id", id, "error", err)
		response.InternalError(w, "failed to load metadata")

		return
	}

	data, err := sources.MarshalComicInfo(result)
	if err != nil {
		h.logger.Error("marshal ComicInfo failed", "id", id, "error", err)
		response.InternalError(w, "failed to build ComicInfo.xml")

		return
	}

	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="ComicInfo.xml"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	//nolint:gosec // ComicInfo.xml bytes built by MarshalComicInfo, served with the explicit XML content type above
	_, _ = w.Write(data)
}

// SearchMetadataSource godoc
//
//	@Summary		Search a metadata source
//	@Description	Returns a list of candidates from a remote source for manual selection
//	@Tags			metadata
//	@Produce		json
//	@Param			id		path		string	true	"Archive ID"
//	@Param			source	path		string	true	"Source name"
//	@Param			q		query		string	false	"Override search query (defaults to archive title)"
//	@Success		200		{array}		metadata.SearchResult
//	@Failure		403		{object}	response.Error
//	@Failure		400		{object}	response.Error
//	@Failure		404		{object}	response.Error
//	@Failure		422		{object}	response.Error
//	@Router			/api/archives/{id}/metadata/{source}/search [get]
func (h *MetadataHandler) SearchMetadataSource(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sourceName := chi.URLParam(r, "source")

	archive, err := h.queries.GetArchiveByID(r.Context(), id)
	if err != nil {
		response.NotFound(w, "archive not found")
		return
	}

	query := r.URL.Query().Get("q")
	if query == "" {
		query = archive.Title
	}

	results, err := h.pipeline.SearchWithSource(r.Context(), sourceName, metadata.Input{
		WorkID:    archive.ID,
		LibraryID: archive.LibraryID,
		FilePath:  archive.FilePath,
		Title:     query,
	})
	if err != nil {
		switch {
		case errors.Is(err, metadata.ErrUnknownSource):
			response.NotFound(w, err.Error())
		case errors.Is(err, metadata.ErrDisabledSource):
			response.Forbidden(w, err.Error())
		case errors.Is(err, metadata.ErrNotSearchable):
			response.BadRequest(w, err.Error())
		default:
			response.InternalError(w, err.Error())
		}

		return
	}

	response.JSON(w, http.StatusOK, results)
}

// ApplyMetadataFromSource godoc
//
//	@Summary		Preview metadata from a specific source result
//	@Description	Fetches full metadata by source-specific ID and returns a preview of the archive as it would look with that metadata applied — it does NOT save anything. Use PATCH /api/archives/{id} to actually persist the (possibly user-edited) values.
//	@Tags			metadata
//	@Produce		json
//	@Param			id		path	string	true	"Archive ID"
//	@Param			source	path	string	true	"Source name"
//	@Param			source_id	path	string	true	"Source-specific result ID"
//	@Success		200	{object}	ArchiveResponse
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/archives/{id}/metadata/{source}/{source_id} [post]
func (h *MetadataHandler) ApplyMetadataFromSource(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sourceName := chi.URLParam(r, "source")
	sourceID := chi.URLParam(r, "source_id")

	archive, err := h.queries.GetArchiveByID(r.Context(), id)
	if err != nil {
		response.NotFound(w, "archive not found")
		return
	}

	result, err := h.pipeline.FetchFromSourceByID(r.Context(), sourceName, metadata.Input{
		WorkID:    archive.ID,
		LibraryID: archive.LibraryID,
		FilePath:  archive.FilePath,
		Title:     archive.Title,
	}, sourceID)
	if err != nil {
		switch {
		case errors.Is(err, metadata.ErrUnknownSource):
			response.NotFound(w, err.Error())
		case errors.Is(err, metadata.ErrDisabledSource):
			response.Forbidden(w, err.Error())
		case errors.Is(err, metadata.ErrNotSearchable):
			response.BadRequest(w, err.Error())
		default:
			response.InternalError(w, err.Error())
		}

		return
	}

	if result == nil {
		response.NotFound(w, fmt.Sprintf("source %q found no result for id %q", sourceName, sourceID))
		return
	}

	userID := auth.UserIDFromContext(r.Context())

	var progress *sqlc.ReadingProgress
	if p, err := h.queries.GetProgressForArchive(r.Context(), sqlc.GetProgressForArchiveParams{
		ArchiveID: id,
		UserID:    userID,
	}); err == nil {
		progress = &p
	} else if !errors.Is(err, sql.ErrNoRows) {
		h.logger.Error("get progress failed", "id", id, "error", err)
	}

	isFavorited, err := h.queries.ArchiveIsFavorited(r.Context(), sqlc.ArchiveIsFavoritedParams{
		ArchiveID: id,
		Uid:       userID,
	})
	if err != nil {
		h.logger.Error("get favorite status failed", "id", id, "error", err)
	}

	var rating *int

	if v, err := h.queries.GetArchiveRating(r.Context(), sqlc.GetArchiveRatingParams{
		ArchiveID: id,
		Uid:       userID,
	}); err == nil {
		iv := int(v)
		rating = &iv
	} else if !errors.Is(err, sql.ErrNoRows) {
		h.logger.Error("get rating failed", "id", id, "error", err)
	}

	preview := overlayResult(archive, result)

	response.JSON(w, http.StatusOK, buildArchiveResponse(h.processor, preview, result, progress, isFavorited, rating))
}
