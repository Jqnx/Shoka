package handlers

import (
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"Shoka/internal/database/sqlc"
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// FavoritePageIndicesResponse lists the current user's favorited page indices
// for one archive, ascending.
type FavoritePageIndicesResponse struct {
	Indices []int32 `json:"indices"`
}

// favoriteArchive validates the archive id and loads the archive, writing the
// error response itself when that fails.
func (h *ArchiveHandler) favoriteArchive(w http.ResponseWriter, r *http.Request) (sqlc.Archive, bool) {
	id := chi.URLParam(r, "id")
	if !validArchiveID(id) {
		response.BadRequest(w, "invalid archive id")

		return sqlc.Archive{}, false
	}

	archive, ok := h.loadScopedArchive(w, r, id)
	if !ok {
		return sqlc.Archive{}, false
	}

	return archive, true
}

// favoritePageTarget validates the archive and page index path parameters,
// without checking the index against the archive's page count - callers that
// need that (the add path) do it themselves so removing a stale favorite stays
// possible.
func (h *ArchiveHandler) favoritePageTarget(w http.ResponseWriter, r *http.Request) (sqlc.Archive, int, bool) {
	index, ok := parseWorkPageIndex(w, r)
	if !ok {
		return sqlc.Archive{}, 0, false
	}

	archive, ok := h.favoriteArchive(w, r)
	if !ok {
		return sqlc.Archive{}, 0, false
	}

	return archive, index, true
}

type favoritePageOps struct {
	load        func(w http.ResponseWriter, r *http.Request) (workID string, pageCount, index int, ok bool)
	addQuery    func(ctx context.Context, workID, userID string, index int64) error
	removeQuery func(ctx context.Context, workID, userID string, index int64) error
}

func newFavoritePageOps[Work, AddP, RemoveP any](
	target func(w http.ResponseWriter, r *http.Request) (Work, int, bool),
	workID func(Work) string,
	pageCount func(Work) int,
	add func(context.Context, AddP) error,
	addParams func(workID, userID string, index int64) AddP,
	remove func(context.Context, RemoveP) error,
	removeParams func(workID, userID string, index int64) RemoveP,
) favoritePageOps {
	return favoritePageOps{
		load: func(w http.ResponseWriter, r *http.Request) (string, int, int, bool) {
			work, index, ok := target(w, r)
			if !ok {
				return "", 0, 0, false
			}

			return workID(work), pageCount(work), index, true
		},
		addQuery: func(ctx context.Context, id, userID string, index int64) error {
			return add(ctx, addParams(id, userID, index))
		},
		removeQuery: func(ctx context.Context, id, userID string, index int64) error {
			return remove(ctx, removeParams(id, userID, index))
		},
	}
}

func (ops favoritePageOps) add(
	w http.ResponseWriter,
	r *http.Request,
	logger *slog.Logger,
	logMsg, failMsg string,
) {
	workID, pageCount, index, ok := ops.load(w, r)
	if !ok {
		return
	}

	if index >= pageCount {
		response.NotFound(w, "page not found")
		return
	}

	if err := ops.addQuery(r.Context(), workID, auth.UserIDFromContext(r.Context()), int64(index)); err != nil {
		logger.Error(logMsg, "id", workID, "index", index, "error", err)
		response.InternalError(w, failMsg)

		return
	}

	response.NoContent(w)
}

func (ops favoritePageOps) remove(
	w http.ResponseWriter,
	r *http.Request,
	logger *slog.Logger,
	logMsg, failMsg string,
) {
	workID, _, index, ok := ops.load(w, r)
	if !ok {
		return
	}

	if err := ops.removeQuery(r.Context(), workID, auth.UserIDFromContext(r.Context()), int64(index)); err != nil {
		logger.Error(logMsg, "id", workID, "index", index, "error", err)
		response.InternalError(w, failMsg)

		return
	}

	response.NoContent(w)
}

type favoriteIndexOps struct {
	load  func(w http.ResponseWriter, r *http.Request) (string, bool)
	query func(ctx context.Context, workID, userID string) ([]int64, error)
}

func newFavoriteIndexOps[Work, Params any](
	target func(w http.ResponseWriter, r *http.Request) (Work, bool),
	workID func(Work) string,
	query func(context.Context, Params) ([]int64, error),
	params func(workID, userID string) Params,
) favoriteIndexOps {
	return favoriteIndexOps{
		load: func(w http.ResponseWriter, r *http.Request) (string, bool) {
			work, ok := target(w, r)
			return workID(work), ok
		},
		query: func(ctx context.Context, id, userID string) ([]int64, error) {
			return query(ctx, params(id, userID))
		},
	}
}

func (ops favoriteIndexOps) respond(
	w http.ResponseWriter,
	r *http.Request,
	logger *slog.Logger,
	logMsg, failMsg string,
) {
	respondFavoritePageIndices(w, r, logger, ops.load, ops.query, logMsg, failMsg)
}

func respondFavoritePageIndices(
	w http.ResponseWriter,
	r *http.Request,
	logger *slog.Logger,
	load func(w http.ResponseWriter, r *http.Request) (string, bool),
	query func(ctx context.Context, workID, userID string) ([]int64, error),
	logMsg, failMsg string,
) {
	workID, ok := load(w, r)
	if !ok {
		return
	}

	rows, err := query(r.Context(), workID, auth.UserIDFromContext(r.Context()))
	if err != nil {
		logger.Error(logMsg, "id", workID, "error", err)
		response.InternalError(w, failMsg)

		return
	}

	response.JSON(w, http.StatusOK, FavoritePageIndicesResponse{Indices: favoritePageIndices(rows)})
}

func favoritePageIndices(rows []int64) []int32 {
	indices := make([]int32, len(rows))
	for i, index := range rows {
		//nolint:gosec // page_index is non-negative and bounded by page count
		indices[i] = int32(index)
	}

	return indices
}

// AddFavoritePage godoc
//
//	@Summary		Favorite one page of an archive
//	@Description	Idempotent. Adding the same page twice leaves one row.
//	@Tags			archives
//	@Param			id		path	string	true	"Archive ID"
//	@Param			index	path	int		true	"Page index (0-based)"
//	@Success		204
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/archives/{id}/pages/{index}/favorite [put]
func (h *ArchiveHandler) AddFavoritePage(w http.ResponseWriter, r *http.Request) {
	h.favoritePageOps().add(w, r, h.logger, "add favorite page failed", "failed to favorite page")
}

// RemoveFavoritePage godoc
//
//	@Summary		Unfavorite one page of an archive
//	@Description	Idempotent no-op if the page wasn't favorited. Works for a page index the archive no longer has, so stale favorites can still be cleared.
//	@Tags			archives
//	@Param			id		path	string	true	"Archive ID"
//	@Param			index	path	int		true	"Page index (0-based)"
//	@Success		204
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/archives/{id}/pages/{index}/favorite [delete]
func (h *ArchiveHandler) RemoveFavoritePage(w http.ResponseWriter, r *http.Request) {
	h.favoritePageOps().remove(w, r, h.logger, "remove favorite page failed", "failed to unfavorite page")
}

func (h *ArchiveHandler) favoritePageOps() favoritePageOps {
	return newFavoritePageOps(
		h.favoritePageTarget,
		archivePageID,
		archivePageCount,
		h.queries.AddFavoritePage,
		archiveAddFavoritePageParams,
		h.queries.RemoveFavoritePage,
		archiveRemoveFavoritePageParams,
	)
}

func archivePageID(archive sqlc.Archive) string { return archive.ID }
func archivePageCount(archive sqlc.Archive) int { return int(archive.PageCount) }

func archiveAddFavoritePageParams(workID, userID string, index int64) sqlc.AddFavoritePageParams {
	return sqlc.AddFavoritePageParams{ArchiveID: workID, Uid: userID, PageIndex: index}
}

func archiveRemoveFavoritePageParams(workID, userID string, index int64) sqlc.RemoveFavoritePageParams {
	return sqlc.RemoveFavoritePageParams{ArchiveID: workID, Uid: userID, PageIndex: index}
}

// GetFavoritePageIndices godoc
//
//	@Summary		List the current user's favorited page indices for an archive
//	@Tags			archives
//	@Produce		json
//	@Param			id	path		string	true	"Archive ID"
//	@Success		200	{object}	FavoritePageIndicesResponse
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/archives/{id}/favorite-pages [get]
func (h *ArchiveHandler) GetFavoritePageIndices(w http.ResponseWriter, r *http.Request) {
	h.favoriteIndexOps().respond(w, r, h.logger,
		"get favorite page indices failed", "failed to get favorite pages")
}

func (h *ArchiveHandler) favoriteIndexOps() favoriteIndexOps {
	return newFavoriteIndexOps(
		h.favoriteArchive,
		func(archive sqlc.Archive) string { return archive.ID },
		h.queries.GetFavoritePageIndices,
		func(workID, userID string) sqlc.GetFavoritePageIndicesParams {
			return sqlc.GetFavoritePageIndicesParams{ArchiveID: workID, Uid: userID}
		},
	)
}
