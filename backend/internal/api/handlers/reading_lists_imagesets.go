package handlers

import (
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// GetReadingListImagesets lists image sets in a reading list.
//
//	@Summary		List image sets in a reading list
//	@Description	Returns a page of the caller-owned list's image sets, newest added first, with the same metadata, progress, favorite, and rating fields as other image-set feeds. Image sets in libraries the caller cannot access are omitted.
//	@Tags			reading-lists
//	@Produce		json
//	@Param			id		path	string	true	"Reading list ID"
//	@Param			page	query	int		false	"Page number (1-based)"	default(1)
//	@Param			limit	query	int		false	"Items per page"			default(24)
//	@Success		200		{object}	ImagesetListResponse
//	@Failure		404		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/reading-lists/{id}/imagesets [get]
func (h *ReadingListHandler) GetReadingListImagesets(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	userID := auth.UserIDFromContext(r.Context())

	if _, ok := h.ownedReadingList(w, r, id); !ok {
		return
	}

	page, limit := parsePagination(r, defaultArchiveLimit)
	offset := int64((page - 1) * limit)
	scope := auth.LibraryScopeFromContext(r.Context())

	total, err := h.queries.CountReadingListImagesets(r.Context(), sqlc.CountReadingListImagesetsParams{
		Uid:          userID,
		ListID:       id,
		AllLibraries: scope.Unrestricted(),
	})
	if err != nil {
		h.logger.Error("count reading list imagesets failed", "id", id, "error", err)
		response.InternalError(w, "failed to count reading list image sets")

		return
	}

	rows, err := h.queries.GetReadingListImagesets(r.Context(), sqlc.GetReadingListImagesetsParams{
		Uid:          userID,
		ListID:       id,
		AllLibraries: scope.Unrestricted(),
		Limit:        int64(limit),
		Offset:       offset,
	})
	if err != nil {
		h.logger.Error("get reading list imagesets failed", "id", id, "error", err)
		response.InternalError(w, "failed to get reading list image sets")

		return
	}

	listRows := make([]database.ImagesetListRow, len(rows))
	for i, row := range rows {
		listRows[i] = database.ImagesetListRow{
			ID:          row.ID,
			LibraryID:   row.LibraryID,
			Title:       row.Title,
			Summary:     row.Summary,
			Language:    row.Language,
			Category:    row.Category,
			ReleaseDate: row.ReleaseDate,
			PageCount:   row.PageCount,
			FilePath:    row.FilePath,
			FileSize:    row.FileSize,
			ModTime:     row.ModTime,
			CoverPage:   row.CoverPage,
			Artists:     row.Artists,
			Tags:        row.Tags,
			Parodies:    row.Parodies,
			Circles:     row.Circles,
			Characters:  row.Characters,
			Urls:        row.Urls,
			CreatedAt:   row.CreatedAt,
			UpdatedAt:   row.UpdatedAt,
			Page:        row.Page,
			LastRead:    row.LastRead,
			Completed:   row.Completed,
		}
	}

	items, err := buildImagesetListResponses(r.Context(), h.queries, h.processor, userID, listRows)
	if err != nil {
		h.logger.Error("build reading list imageset responses failed", "id", id, "error", err)
		response.InternalError(w, "failed to get reading list image sets")

		return
	}

	response.JSON(w, http.StatusOK, ImagesetListResponse{
		Items: items,
		Total: total,
		Page:  page,
		Limit: limit,
	})
}

// AddImagesetToReadingList adds one image set to a reading list.
//
//	@Summary		Add an image set to a reading list
//	@Description	Idempotently adds an accessible image set to one of the caller's lists. Existing memberships keep their original added_at timestamp.
//	@Tags			reading-lists
//	@Param			id			path	string	true	"Reading list ID"
//	@Param			imagesetId	path	string	true	"Image set ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/reading-lists/{id}/imagesets/{imagesetId} [put]
func (h *ReadingListHandler) AddImagesetToReadingList(w http.ResponseWriter, r *http.Request) {
	h.addWorkMembership(w, r, h.imagesetMembershipSpec())
}

// RemoveImagesetFromReadingList removes an image set from a reading list.
//
//	@Summary		Remove an image set from a reading list
//	@Description	Idempotently removes an image set from one of the caller's lists. The image set itself is untouched; removing an absent membership is a no-op.
//	@Tags			reading-lists
//	@Param			id			path	string	true	"Reading list ID"
//	@Param			imagesetId	path	string	true	"Image set ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/reading-lists/{id}/imagesets/{imagesetId} [delete]
func (h *ReadingListHandler) RemoveImagesetFromReadingList(w http.ResponseWriter, r *http.Request) {
	h.removeWorkMembership(w, r, h.imagesetMembershipSpec())
}

func (h *ReadingListHandler) imagesetMembershipSpec() membershipSpec {
	return membershipSpec{
		itemParam:     "imagesetId",
		itemLogKey:    "imageset_id",
		itemNoun:      "image set",
		ensureVisible: h.imagesetMembershipVisible,
		add:           h.addImagesetMembership,
		remove:        h.removeImagesetMembership,
	}
}

func (h *ReadingListHandler) imagesetMembershipVisible(w http.ResponseWriter, r *http.Request, id string) bool {
	_, ok := loadScopedImagesetForRequest(h.queries, w, r, h.logger, id)
	return ok
}

func (h *ReadingListHandler) addImagesetMembership(ctx context.Context, listID, itemID string) error {
	return h.queries.AddImagesetToReadingList(ctx, sqlc.AddImagesetToReadingListParams{
		ListID:     listID,
		ImagesetID: itemID,
	})
}

func (h *ReadingListHandler) removeImagesetMembership(ctx context.Context, listID, itemID string) error {
	return h.queries.RemoveImagesetFromReadingList(ctx, sqlc.RemoveImagesetFromReadingListParams{
		ListID:     listID,
		ImagesetID: itemID,
	})
}

// AddImagesetsToReadingList adds image sets to a reading list in bulk.
//
//	@Summary		Add image sets to a reading list in bulk
//	@Description	Adds the listed image sets to one of the caller's lists. Unresolved ids are reported in "failed" rather than failing the request. A batch containing an inaccessible image set fails the whole request with 403. Existing memberships count as succeeded without changing added_at.
//	@Tags			reading-lists
//	@Accept			json
//	@Produce		json
//	@Param			id		path	string							true	"Reading list ID"
//	@Param			body	body	AddReadingListArchivesRequest	true	"Image sets to add"
//	@Success		200		{object}	BulkResult
//	@Failure		400		{object}	response.Error
//	@Failure		403		{object}	response.Error
//	@Failure		404		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/reading-lists/{id}/imagesets [post]
func (h *ReadingListHandler) AddImagesetsToReadingList(w http.ResponseWriter, r *http.Request) {
	h.addBulkToReadingList(w, r, h.imagesetsBulkSpec())
}

// GetImagesetReadingLists lists the caller's reading lists for an image set.
//
//	@Summary		List the current user's reading lists for an image set
//	@Description	Returns all of the caller's reading lists in creation order, each flagged with whether this image set belongs to it. Answers 404 when the image set does not exist or is outside the caller's library scope.
//	@Tags			imagesets
//	@Produce		json
//	@Param			id	path		string	true	"Image set ID"
//	@Success		200	{object}	ArchiveReadingListsResponse
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/reading-lists [get]
func (h *ReadingListHandler) GetImagesetReadingLists(w http.ResponseWriter, r *http.Request) {
	imageset, ok := loadScopedImagesetForRequest(h.queries, w, r, h.logger, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	rows, err := h.queries.ListImagesetReadingListsForUser(r.Context(), sqlc.ListImagesetReadingListsForUserParams{
		UserID:       auth.UserIDFromContext(r.Context()),
		ImagesetID:   imageset.ID,
		AllLibraries: auth.LibraryScopeFromContext(r.Context()).Unrestricted(),
	})
	if err != nil {
		h.logger.Error("list imageset reading lists failed", "imageset_id", imageset.ID, "error", err)
		response.InternalError(w, "failed to list reading lists")

		return
	}

	items := make([]ArchiveReadingListResponse, 0, len(rows))
	for _, row := range rows {
		items = append(items, ArchiveReadingListResponse{
			ReadingListResponse: readingListResponse(row.ID, row.Name, row.CreatedAt, row.UpdatedAt, row.ArchiveCount, row.ImagesetCount),
			Contains:            row.ContainsImageset,
		})
	}

	response.JSON(w, http.StatusOK, ArchiveReadingListsResponse{Items: items})
}
