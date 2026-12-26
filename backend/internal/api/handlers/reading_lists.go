package handlers

import (
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/image"
	"Shoka/internal/language"
	"Shoka/internal/util"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
)

const maxReadingListNameRunes = 64

// ReadingListHandler serves per-user named archive lists.
type ReadingListHandler struct {
	queries   *sqlc.Queries
	db        *sql.DB
	processor *image.Processor
	logger    *slog.Logger
}

// NewReadingListHandler returns a ReadingListHandler backed by the shared
// database, image processor, and logger.
func NewReadingListHandler(queries *sqlc.Queries, db *sql.DB, processor *image.Processor, log *slog.Logger) *ReadingListHandler {
	return &ReadingListHandler{
		queries:   queries,
		db:        db,
		processor: processor,
		logger:    log.With("handler", "reading_list"),
	}
}

// ReadingListArchivePreview is the minimal cover data needed to compose a
// reading list's thumbnail collage.
type ReadingListArchivePreview struct {
	ID        string `json:"id"`
	CoverPage int    `json:"cover_page"`
}

// ReadingListResponse is a user's reading list with its visible archive count.
type ReadingListResponse struct {
	ID           string                      `json:"id"`
	Name         string                      `json:"name"`
	ArchiveCount int64                       `json:"archive_count"`
	CreatedAt    time.Time                   `json:"created_at"`
	UpdatedAt    time.Time                   `json:"updated_at"`
	Previews     []ReadingListArchivePreview `json:"previews,omitempty"`
}

// ReadingListCollectionResponse lists a user's reading lists.
type ReadingListCollectionResponse struct {
	Items []ReadingListResponse `json:"items"`
}

// ArchiveReadingListResponse is a reading list plus whether one archive is in it.
type ArchiveReadingListResponse struct {
	ReadingListResponse
	Contains bool `json:"contains"`
}

// ArchiveReadingListsResponse lists the reading lists for one archive.
type ArchiveReadingListsResponse struct {
	Items []ArchiveReadingListResponse `json:"items"`
}

// ReadingListRequest is the body for creating or renaming a reading list.
type ReadingListRequest struct {
	Name string `json:"name" example:"Read next"`
}

// AddReadingListArchivesRequest is the body for bulk-adding archives to a list.
type AddReadingListArchivesRequest struct {
	IDs []string `json:"ids"`
}

func normalizeReadingListName(raw string) (string, string) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", "name is required"
	}

	if utf8.RuneCountInString(name) > maxReadingListNameRunes {
		return "", "name must be at most 64 characters"
	}

	return name, ""
}

func readingListResponse(id, name string, createdAt, updatedAt time.Time, count int64) ReadingListResponse {
	return ReadingListResponse{
		ID:           id,
		Name:         name,
		ArchiveCount: count,
		CreatedAt:    createdAt,
		UpdatedAt:    updatedAt,
	}
}

// ownedReadingList resolves a list the caller owns. Missing lists and lists
// belonging to another user answer 404 so existence is not leaked.
func (h *ReadingListHandler) ownedReadingList(w http.ResponseWriter, r *http.Request, id string) (sqlc.GetReadingListForUserRow, bool) {
	row, err := h.queries.GetReadingListForUser(r.Context(), sqlc.GetReadingListForUserParams{
		ID:           id,
		UserID:       auth.UserIDFromContext(r.Context()),
		AllLibraries: auth.LibraryScopeFromContext(r.Context()).Unrestricted(),
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.NotFound(w, "reading list not found")
			return sqlc.GetReadingListForUserRow{}, false
		}

		h.logger.Error("get reading list failed", "id", id, "error", err)
		response.InternalError(w, "failed to get reading list")

		return sqlc.GetReadingListForUserRow{}, false
	}

	return row, true
}

// ListReadingLists godoc
//
//	@Summary		List the current user's reading lists
//	@Description	Returns the caller's reading lists, oldest created first. Each list carries the count of archives in libraries the caller can access and up to four most recently added archive covers for thumbnails.
//	@Tags			reading-lists
//	@Produce		json
//	@Success		200	{object}	ReadingListCollectionResponse
//	@Failure		500	{object}	response.Error
//	@Router			/api/reading-lists [get]
func (h *ReadingListHandler) ListReadingLists(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromContext(r.Context())
	allLibraries := auth.LibraryScopeFromContext(r.Context()).Unrestricted()

	rows, err := h.queries.ListReadingListsForUser(r.Context(), sqlc.ListReadingListsForUserParams{
		UserID:       userID,
		AllLibraries: allLibraries,
	})
	if err != nil {
		h.logger.Error("list reading lists failed", "error", err)
		response.InternalError(w, "failed to list reading lists")

		return
	}

	previewRows, err := h.queries.ListReadingListPreviewArchives(r.Context(), sqlc.ListReadingListPreviewArchivesParams{
		UserID:       userID,
		AllLibraries: allLibraries,
	})
	if err != nil {
		h.logger.Error("list reading list previews failed", "error", err)
		response.InternalError(w, "failed to list reading lists")

		return
	}

	previewsByList := make(map[string][]ReadingListArchivePreview, len(rows))
	for _, row := range previewRows {
		previewsByList[row.ListID] = append(previewsByList[row.ListID], ReadingListArchivePreview{
			ID:        row.ArchiveID,
			CoverPage: int(row.CoverPage),
		})
	}

	items := make([]ReadingListResponse, 0, len(rows))
	for _, row := range rows {
		item := readingListResponse(row.ID, row.Name, row.CreatedAt, row.UpdatedAt, row.ArchiveCount)
		item.Previews = previewsByList[row.ID]
		items = append(items, item)
	}

	response.JSON(w, http.StatusOK, ReadingListCollectionResponse{Items: items})
}

// CreateReadingList godoc
//
//	@Summary		Create a reading list
//	@Description	Creates a named list for the caller. Names are trimmed and unique per user, case-insensitively.
//	@Tags			reading-lists
//	@Accept			json
//	@Produce		json
//	@Param			body	body		ReadingListRequest	true	"List name"
//	@Success		201		{object}	ReadingListResponse
//	@Failure		400		{object}	response.Error
//	@Failure		409		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/reading-lists [post]
func (h *ReadingListHandler) CreateReadingList(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromContext(r.Context())

	var body ReadingListRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.BadRequest(w, "invalid request body")
		return
	}

	name, validationErr := normalizeReadingListName(body.Name)
	if validationErr != "" {
		response.BadRequest(w, validationErr)
		return
	}

	id, err := util.GenerateID()
	if err != nil {
		h.logger.Error("generate reading list id failed", "error", err)
		response.InternalError(w, "failed to create reading list")

		return
	}

	row, err := h.queries.CreateReadingList(r.Context(), sqlc.CreateReadingListParams{
		ID:     id,
		UserID: userID,
		Name:   name,
	})
	if err != nil {
		if database.IsUniqueConstraintError(err) {
			response.Conflict(w, "a reading list with this name already exists")
			return
		}

		h.logger.Error("create reading list failed", "error", err)
		response.InternalError(w, "failed to create reading list")

		return
	}

	response.JSON(w, http.StatusCreated, readingListResponse(row.ID, row.Name, row.CreatedAt, row.UpdatedAt, 0))
}

// GetReadingList godoc
//
//	@Summary		Get a reading list
//	@Description	Returns one of the caller's reading lists with its visible archive count.
//	@Tags			reading-lists
//	@Produce		json
//	@Param			id	path		string	true	"Reading list ID"
//	@Success		200	{object}	ReadingListResponse
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/reading-lists/{id} [get]
func (h *ReadingListHandler) GetReadingList(w http.ResponseWriter, r *http.Request) {
	row, ok := h.ownedReadingList(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	response.JSON(w, http.StatusOK, readingListResponse(row.ID, row.Name, row.CreatedAt, row.UpdatedAt, row.ArchiveCount))
}

// RenameReadingList godoc
//
//	@Summary		Rename a reading list
//	@Description	Updates the caller-owned list's name. Names are trimmed and unique per user, case-insensitively.
//	@Tags			reading-lists
//	@Accept			json
//	@Produce		json
//	@Param			id		path		string				true	"Reading list ID"
//	@Param			body	body		ReadingListRequest	true	"New name"
//	@Success		200		{object}	ReadingListResponse
//	@Failure		400		{object}	response.Error
//	@Failure		404		{object}	response.Error
//	@Failure		409		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/reading-lists/{id} [patch]
func (h *ReadingListHandler) RenameReadingList(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	userID := auth.UserIDFromContext(r.Context())

	var body ReadingListRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.BadRequest(w, "invalid request body")
		return
	}

	name, validationErr := normalizeReadingListName(body.Name)
	if validationErr != "" {
		response.BadRequest(w, validationErr)
		return
	}

	if _, err := h.queries.UpdateReadingListForUser(r.Context(), sqlc.UpdateReadingListForUserParams{
		ID:     id,
		UserID: userID,
		Name:   name,
	}); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.NotFound(w, "reading list not found")
			return
		}

		if database.IsUniqueConstraintError(err) {
			response.Conflict(w, "a reading list with this name already exists")
			return
		}

		h.logger.Error("rename reading list failed", "id", id, "error", err)
		response.InternalError(w, "failed to rename reading list")

		return
	}

	row, err := h.queries.GetReadingListForUser(r.Context(), sqlc.GetReadingListForUserParams{
		ID:           id,
		UserID:       userID,
		AllLibraries: auth.LibraryScopeFromContext(r.Context()).Unrestricted(),
	})
	if err != nil {
		h.logger.Error("get renamed reading list failed", "id", id, "error", err)
		response.InternalError(w, "failed to get reading list")

		return
	}

	response.JSON(w, http.StatusOK, readingListResponse(row.ID, row.Name, row.CreatedAt, row.UpdatedAt, row.ArchiveCount))
}

// DeleteReadingList godoc
//
//	@Summary		Delete a reading list
//	@Description	Deletes one of the caller's reading lists. Its archive memberships are removed; the archives themselves are untouched.
//	@Tags			reading-lists
//	@Param			id	path	string	true	"Reading list ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/reading-lists/{id} [delete]
func (h *ReadingListHandler) DeleteReadingList(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	userID := auth.UserIDFromContext(r.Context())

	if _, err := h.queries.DeleteReadingListForUser(r.Context(), sqlc.DeleteReadingListForUserParams{
		ID:     id,
		UserID: userID,
	}); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.NotFound(w, "reading list not found")
			return
		}

		h.logger.Error("delete reading list failed", "id", id, "error", err)
		response.InternalError(w, "failed to delete reading list")

		return
	}

	response.NoContent(w)
}

// GetReadingListArchives godoc
//
//	@Summary		List archives in a reading list
//	@Description	Returns a page of the caller-owned list's archives, newest added first, with the same metadata, progress, favorite, and rating fields as other archive feeds. Archives in libraries the caller cannot access are omitted.
//	@Tags			reading-lists
//	@Produce		json
//	@Param			id		path		string	true	"Reading list ID"
//	@Param			page	query		int		false	"Page number (1-based)"	default(1)
//	@Param			limit	query		int		false	"Items per page"		default(24)
//	@Success		200		{object}	ArchiveListResponse
//	@Failure		404		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/reading-lists/{id}/archives [get]
func (h *ReadingListHandler) GetReadingListArchives(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	userID := auth.UserIDFromContext(r.Context())

	if _, ok := h.ownedReadingList(w, r, id); !ok {
		return
	}

	page, limit := parsePagination(r, defaultArchiveLimit)
	offset := int64((page - 1) * limit)
	scope := auth.LibraryScopeFromContext(r.Context())

	total, err := h.queries.CountReadingListArchives(r.Context(), sqlc.CountReadingListArchivesParams{
		Uid:          userID,
		ListID:       id,
		AllLibraries: scope.Unrestricted(),
	})
	if err != nil {
		h.logger.Error("count reading list archives failed", "id", id, "error", err)
		response.InternalError(w, "failed to count reading list archives")

		return
	}

	rows, err := h.queries.GetReadingListArchives(r.Context(), sqlc.GetReadingListArchivesParams{
		Uid:          userID,
		ListID:       id,
		AllLibraries: scope.Unrestricted(),
		Limit:        int64(limit),
		Offset:       offset,
	})
	if err != nil {
		h.logger.Error("get reading list archives failed", "id", id, "error", err)
		response.InternalError(w, "failed to get reading list archives")

		return
	}

	items, err := h.readingListArchiveResponses(r, userID, rows)
	if err != nil {
		h.logger.Error("build reading list archive responses failed", "id", id, "error", err)
		response.InternalError(w, "failed to get reading list archives")

		return
	}

	response.JSON(w, http.StatusOK, ArchiveListResponse{
		Items: items,
		Total: total,
		Page:  page,
		Limit: limit,
	})
}

func (h *ReadingListHandler) readingListArchiveResponses(
	r *http.Request,
	userID string,
	rows []sqlc.GetReadingListArchivesRow,
) ([]ArchiveResponse, error) {
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}

	metaByID, err := database.GetBulkArchiveMetadata(r.Context(), h.db, ids)
	if err != nil {
		return nil, err
	}

	favorited, err := favoritedSet(r.Context(), h.queries, userID, ids)
	if err != nil {
		return nil, err
	}

	ratings, err := ratingSet(r.Context(), h.queries, userID, ids)
	if err != nil {
		return nil, err
	}

	lc := language.NewConverter()
	items := make([]ArchiveResponse, 0, len(rows))

	for _, row := range rows {
		resp := ArchiveResponse{
			ID:          row.ID,
			Title:       row.Title,
			Summary:     row.Summary,
			Language:    lc.DisplayName(row.Language),
			Category:    row.Category,
			ReleaseDate: row.ReleaseDate,
			PageCount:   int(row.PageCount),
			FilePath:    row.FilePath,
			CreatedAt:   row.CreatedAt,
			UpdatedAt:   row.UpdatedAt,
			ThumbsReady: h.processor.ThumbsReady(row.ID, int(row.PageCount)),
			IsFavorited: favorited[row.ID],
			CoverPage:   int(row.CoverPage),
		}

		if rating, ok := ratings[row.ID]; ok {
			ratingCopy := rating
			resp.Rating = &ratingCopy
		}

		if meta, ok := metaByID[row.ID]; ok {
			resp.Artists = meta.Artists
			resp.Tags = meta.Tags
			resp.Parodies = meta.Parodies
			resp.Circles = meta.Circles
			resp.Characters = meta.Characters
		}

		if row.Page != nil {
			resp.Progress = &ProgressResponse{
				CurrentPage: int(*row.Page),
				Completed:   row.Completed != nil && *row.Completed,
			}

			if row.LastRead != nil {
				resp.Progress.LastRead = *row.LastRead
			}
		}

		items = append(items, resp)
	}

	return items, nil
}

// AddArchiveToReadingList godoc
//
//	@Summary		Add an archive to a reading list
//	@Description	Idempotently adds an accessible archive to one of the caller's lists. Existing memberships keep their original added_at timestamp.
//	@Tags			reading-lists
//	@Param			id			path	string	true	"Reading list ID"
//	@Param			archiveId	path	string	true	"Archive ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/reading-lists/{id}/archives/{archiveId} [put]
func (h *ReadingListHandler) AddArchiveToReadingList(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	archiveID := chi.URLParam(r, "archiveId")

	if _, ok := h.ownedReadingList(w, r, id); !ok {
		return
	}

	if _, ok := loadScopedArchiveForRequest(h.queries, w, r, h.logger, archiveID); !ok {
		return
	}

	if err := h.queries.AddArchiveToReadingList(r.Context(), sqlc.AddArchiveToReadingListParams{
		ListID:    id,
		ArchiveID: archiveID,
	}); err != nil {
		h.logger.Error("add archive to reading list failed", "list_id", id, "archive_id", archiveID, "error", err)
		response.InternalError(w, "failed to add archive to reading list")

		return
	}

	response.NoContent(w)
}

// RemoveArchiveFromReadingList godoc
//
//	@Summary		Remove an archive from a reading list
//	@Description	Idempotently removes an archive from one of the caller's lists. The archive itself is untouched; removing an absent membership is a no-op.
//	@Tags			reading-lists
//	@Param			id			path	string	true	"Reading list ID"
//	@Param			archiveId	path	string	true	"Archive ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/reading-lists/{id}/archives/{archiveId} [delete]
func (h *ReadingListHandler) RemoveArchiveFromReadingList(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	archiveID := chi.URLParam(r, "archiveId")

	if _, ok := h.ownedReadingList(w, r, id); !ok {
		return
	}

	if err := h.queries.RemoveArchiveFromReadingList(r.Context(), sqlc.RemoveArchiveFromReadingListParams{
		ListID:    id,
		ArchiveID: archiveID,
	}); err != nil {
		h.logger.Error("remove archive from reading list failed", "list_id", id, "archive_id", archiveID, "error", err)
		response.InternalError(w, "failed to remove archive from reading list")

		return
	}

	response.NoContent(w)
}

// AddArchivesToReadingList godoc
//
//	@Summary		Add archives to a reading list in bulk
//	@Description	Adds the listed archives to one of the caller's lists. Ids that don't resolve to an archive are reported in "failed" rather than failing the request. A batch containing an archive the caller cannot access fails the whole request with 403. Existing memberships count as succeeded without changing their added_at timestamp.
//	@Tags			reading-lists
//	@Accept			json
//	@Produce		json
//	@Param			id		path		string							true	"Reading list ID"
//	@Param			body	body		AddReadingListArchivesRequest	true	"Archives to add"
//	@Success		200		{object}	BulkResult
//	@Failure		400		{object}	response.Error
//	@Failure		403		{object}	response.Error
//	@Failure		404		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/reading-lists/{id}/archives [post]
func (h *ReadingListHandler) AddArchivesToReadingList(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	var body AddReadingListArchivesRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.BadRequest(w, "invalid request body")
		return
	}

	ids, err := normalizeBulkIDs(body.IDs)
	if err != nil {
		response.BadRequest(w, err.Error())
		return
	}

	if _, ok := h.ownedReadingList(w, r, id); !ok {
		return
	}

	rows, err := h.queries.GetArchivesByIDs(r.Context(), ids)
	if err != nil {
		h.logger.Error("get archives by ids failed", "error", err)
		response.InternalError(w, "failed to load archives")

		return
	}

	scope := auth.LibraryScopeFromContext(r.Context())
	for _, row := range rows {
		if !scope.Allows(row.LibraryID) {
			response.Forbidden(w, "no access to one or more archives")
			return
		}
	}

	found := make(map[string]bool, len(rows))
	for _, row := range rows {
		found[row.ID] = true
	}

	failed := make([]BulkFailure, 0)

	for _, archiveID := range ids {
		if !found[archiveID] {
			failed = append(failed, BulkFailure{ID: archiveID, Error: "archive not found"})
		}
	}

	existing := make([]string, 0, len(rows))
	for _, row := range rows {
		existing = append(existing, row.ID)
	}

	if len(existing) > 0 {
		if err := h.queries.AddArchivesToReadingList(r.Context(), sqlc.AddArchivesToReadingListParams{
			ListID: id,
			Ids:    existing,
		}); err != nil {
			h.logger.Error("add archives to reading list failed", "list_id", id, "error", err)
			response.InternalError(w, "failed to add archives to reading list")

			return
		}
	}

	response.JSON(w, http.StatusOK, BulkResult{
		Requested: len(ids),
		Succeeded: len(existing),
		Failed:    failed,
	})
}

// GetArchiveReadingLists godoc
//
//	@Summary		List the current user's reading lists for an archive
//	@Description	Returns all of the caller's reading lists in creation order, each flagged with whether this archive belongs to it. Answers 404 when the archive does not exist or is outside the caller's library scope.
//	@Tags			archives
//	@Produce		json
//	@Param			id	path		string	true	"Archive ID"
//	@Success		200	{object}	ArchiveReadingListsResponse
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/archives/{id}/reading-lists [get]
func (h *ReadingListHandler) GetArchiveReadingLists(w http.ResponseWriter, r *http.Request) {
	archiveID := chi.URLParam(r, "id")

	if _, ok := loadScopedArchiveForRequest(h.queries, w, r, h.logger, archiveID); !ok {
		return
	}

	rows, err := h.queries.ListArchiveReadingListsForUser(r.Context(), sqlc.ListArchiveReadingListsForUserParams{
		UserID:       auth.UserIDFromContext(r.Context()),
		ArchiveID:    archiveID,
		AllLibraries: auth.LibraryScopeFromContext(r.Context()).Unrestricted(),
	})
	if err != nil {
		h.logger.Error("list archive reading lists failed", "archive_id", archiveID, "error", err)
		response.InternalError(w, "failed to list reading lists")

		return
	}

	items := make([]ArchiveReadingListResponse, 0, len(rows))
	for _, row := range rows {
		items = append(items, ArchiveReadingListResponse{
			ReadingListResponse: readingListResponse(row.ID, row.Name, row.CreatedAt, row.UpdatedAt, row.ArchiveCount),
			Contains:            row.ContainsArchive,
		})
	}

	response.JSON(w, http.StatusOK, ArchiveReadingListsResponse{Items: items})
}
