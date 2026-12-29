package handlers

import (
	"Shoka/internal/activity"
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/metadata"
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// MarkImagesetStarted records the read-start activity event.
//
//	@Summary		Record that an image set started being read
//	@Tags			imagesets
//	@Param			id	path	string	true	"Image set ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/started [put]
func (h *ImagesetHandler) MarkImagesetStarted(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	imageset, ok := h.loadScopedImageset(w, r, id)
	if !ok {
		return
	}

	h.activity.RecordOnce(r.Context(), activity.SeverityInfo, activity.EventArchiveRead,
		fmt.Sprintf("Started reading image set %q", imageset.Title), archiveReadActivityWindow)

	response.NoContent(w)
}

// UpdateImagesetProgress upserts reading progress for an image set.
//
//	@Summary		Record image set reading progress
//	@Tags			imagesets
//	@Accept			json
//	@Param			id		path	string					true	"Image set ID"
//	@Param			body	body	UpdateProgressRequest	true	"Progress"
//	@Success		200	{object}	ProgressResponse
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/progress [put]
func (h *ImagesetHandler) UpdateImagesetProgress(w http.ResponseWriter, r *http.Request) {
	h.progressUpdateOps().handle(
		w, r, h.logger, "upsert imageset progress failed", "failed to update progress")
}

func (h *ImagesetHandler) progressUpdateOps() progressUpdateOps {
	return newProgressUpdateOps(
		func(w http.ResponseWriter, r *http.Request, id string) (int, bool) {
			imageset, ok := h.loadScopedImageset(w, r, id)
			return int(imageset.PageCount), ok
		},
		h.queries.UpsertImagesetProgress,
		imagesetProgressParams,
		imagesetProgressResponse,
	)
}

func imagesetProgressParams(id, userID string, body UpdateProgressRequest, completed bool) sqlc.UpsertImagesetProgressParams {
	return sqlc.UpsertImagesetProgressParams{ImagesetID: id, UserID: userID, Page: int64(body.Page), Completed: completed}
}

func imagesetProgressResponse(row sqlc.ImagesetProgress) ProgressResponse {
	return progressResponse(row.Page, row.LastRead, row.Completed)
}

func (h *ImagesetHandler) mutateScopedImageset(
	w http.ResponseWriter,
	r *http.Request,
	logMsg, failMsg string,
	mutate func(id, userID string) error,
) {
	mutateScoped(w, r, h.logger, logMsg, failMsg, func(id string) bool {
		_, ok := h.loadScopedImageset(w, r, id)
		return ok
	}, mutate)
}

// DeleteImagesetProgress removes the caller's progress for an image set.
//
//	@Summary		Reset image set reading progress
//	@Tags			imagesets
//	@Param			id	path	string	true	"Image set ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/progress [delete]
func (h *ImagesetHandler) DeleteImagesetProgress(w http.ResponseWriter, r *http.Request) {
	h.mutateScopedImageset(w, r, "delete imageset progress failed", "failed to reset progress",
		func(id, userID string) error {
			return h.queries.DeleteImagesetProgress(r.Context(), sqlc.DeleteImagesetProgressParams{
				ImagesetID: id,
				UserID:     userID,
			})
		})
}

// AddImagesetFavorite favorites an image set.
//
//	@Summary		Favorite an image set
//	@Tags			imagesets
//	@Param			id	path	string	true	"Image set ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/favorite [put]
func (h *ImagesetHandler) AddImagesetFavorite(w http.ResponseWriter, r *http.Request) {
	h.mutateScopedImageset(w, r, "add favorite imageset failed", "failed to favorite image set",
		func(id, userID string) error {
			return h.queries.AddImagesetFavorite(r.Context(), sqlc.AddImagesetFavoriteParams{
				ImagesetID: id,
				UserID:     userID,
			})
		})
}

// RemoveImagesetFavorite unfavorites an image set.
//
//	@Summary		Unfavorite an image set
//	@Tags			imagesets
//	@Param			id	path	string	true	"Image set ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/favorite [delete]
func (h *ImagesetHandler) RemoveImagesetFavorite(w http.ResponseWriter, r *http.Request) {
	h.mutateScopedImageset(w, r, "remove favorite imageset failed", "failed to unfavorite image set",
		func(id, userID string) error {
			return h.queries.RemoveImagesetFavorite(r.Context(), sqlc.RemoveImagesetFavoriteParams{
				ImagesetID: id,
				UserID:     userID,
			})
		})
}

// SetImagesetRating sets the caller's rating for an image set.
//
//	@Summary		Rate an image set
//	@Tags			imagesets
//	@Accept			json
//	@Param			id		path	string				true	"Image set ID"
//	@Param			body	body	SetRatingRequest	true	"Rating"
//	@Success		204
//	@Failure		400		{object}	response.Error
//	@Failure		404		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/imagesets/{id}/rating [put]
func (h *ImagesetHandler) SetImagesetRating(w http.ResponseWriter, r *http.Request) {
	h.ratingSetOps().handle(
		w, r, h.logger, "upsert imageset rating failed", "failed to rate image set")
}

func (h *ImagesetHandler) ratingSetOps() ratingSetOps {
	return ratingSetOps{
		load: func(w http.ResponseWriter, r *http.Request, id string) bool {
			_, ok := h.loadScopedImageset(w, r, id)
			return ok
		},
		upsert: func(ctx context.Context, id, userID string, rating int64) error {
			return h.upsertImagesetRating(ctx, id, userID, rating)
		},
	}
}

func (h *ImagesetHandler) upsertImagesetRating(ctx context.Context, id, userID string, rating int64) error {
	_, err := h.queries.UpsertImagesetRating(ctx, sqlc.UpsertImagesetRatingParams{
		ImagesetID: id,
		UserID:     userID,
		Rating:     rating,
	})

	return err
}

// RemoveImagesetRating clears the caller's rating for an image set.
//
//	@Summary		Clear an image set rating
//	@Tags			imagesets
//	@Param			id	path	string	true	"Image set ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/rating [delete]
func (h *ImagesetHandler) RemoveImagesetRating(w http.ResponseWriter, r *http.Request) {
	h.mutateScopedImageset(w, r, "remove imageset rating failed", "failed to clear rating",
		func(id, userID string) error {
			return h.queries.RemoveImagesetRating(r.Context(), sqlc.RemoveImagesetRatingParams{
				ImagesetID: id,
				UserID:     userID,
			})
		})
}

// GetImagesetFavoritePageIndices lists the caller's favorited page indices.
//
//	@Summary		List favorited page indices for an image set
//	@Tags			imagesets
//	@Produce		json
//	@Param			id	path	string	true	"Image set ID"
//	@Success		200	{object}	FavoritePageIndicesResponse
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/favorite-pages [get]
func (h *ImagesetHandler) GetImagesetFavoritePageIndices(w http.ResponseWriter, r *http.Request) {
	h.favoriteIndexOps().respond(w, r, h.logger,
		"get imageset favorite page indices failed", "failed to get favorite pages")
}

func (h *ImagesetHandler) favoriteIndexOps() favoriteIndexOps {
	return newFavoriteIndexOps(
		func(w http.ResponseWriter, r *http.Request) (sqlc.Imageset, bool) {
			return h.loadScopedImageset(w, r, chi.URLParam(r, "id"))
		},
		func(imageset sqlc.Imageset) string { return imageset.ID },
		h.queries.GetImagesetFavoritePageIndices,
		func(workID, userID string) sqlc.GetImagesetFavoritePageIndicesParams {
			return sqlc.GetImagesetFavoritePageIndicesParams{ImagesetID: workID, Uid: userID}
		},
	)
}

func (h *ImagesetHandler) imagesetFavoritePageTarget(w http.ResponseWriter, r *http.Request) (sqlc.Imageset, int, bool) {
	id := chi.URLParam(r, "id")
	if !validImagesetID(id) {
		response.BadRequest(w, "invalid image set id")
		return sqlc.Imageset{}, 0, false
	}

	index, ok := parseWorkPageIndex(w, r)
	if !ok {
		return sqlc.Imageset{}, 0, false
	}

	imageset, ok := h.loadScopedImageset(w, r, id)
	if !ok {
		return sqlc.Imageset{}, 0, false
	}

	return imageset, index, true
}

// AddImagesetFavoritePage favorites one page of an image set.
//
//	@Summary		Favorite one page of an image set
//	@Tags			imagesets
//	@Param			id		path	string	true	"Image set ID"
//	@Param			index	path	int		true	"Page index (0-based)"
//	@Success		204
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/pages/{index}/favorite [put]
func (h *ImagesetHandler) AddImagesetFavoritePage(w http.ResponseWriter, r *http.Request) {
	h.favoritePageOps().add(w, r, h.logger, "add imageset favorite page failed", "failed to favorite page")
}

// RemoveImagesetFavoritePage unfavorites one page of an image set.
//
//	@Summary		Unfavorite one page of an image set
//	@Tags			imagesets
//	@Param			id		path	string	true	"Image set ID"
//	@Param			index	path	int		true	"Page index (0-based)"
//	@Success		204
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/pages/{index}/favorite [delete]
func (h *ImagesetHandler) RemoveImagesetFavoritePage(w http.ResponseWriter, r *http.Request) {
	h.favoritePageOps().remove(w, r, h.logger, "remove imageset favorite page failed", "failed to unfavorite page")
}

func (h *ImagesetHandler) favoritePageOps() favoritePageOps {
	return newFavoritePageOps(
		h.imagesetFavoritePageTarget,
		imagesetPageID,
		imagesetPageCount,
		h.queries.AddImagesetFavoritePage,
		imagesetAddFavoritePageParams,
		h.queries.RemoveImagesetFavoritePage,
		imagesetRemoveFavoritePageParams,
	)
}

func imagesetPageID(imageset sqlc.Imageset) string { return imageset.ID }
func imagesetPageCount(imageset sqlc.Imageset) int { return int(imageset.PageCount) }

func imagesetAddFavoritePageParams(workID, userID string, index int64) sqlc.AddImagesetFavoritePageParams {
	return sqlc.AddImagesetFavoritePageParams{ImagesetID: workID, Uid: userID, PageIndex: index}
}

func imagesetRemoveFavoritePageParams(workID, userID string, index int64) sqlc.RemoveImagesetFavoritePageParams {
	return sqlc.RemoveImagesetFavoritePageParams{ImagesetID: workID, Uid: userID, PageIndex: index}
}

// RefreshImagesetMetadata runs the full metadata pipeline and persists it.
//
//	@Summary		Refresh image set metadata
//	@Tags			imagesets
//	@Produce		json
//	@Param			id	path	string	true	"Image set ID"
//	@Success		200	{object}	ImagesetResponse
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/metadata [post]
func (h *ImagesetHandler) RefreshImagesetMetadata(w http.ResponseWriter, r *http.Request) {
	imageset, ok := h.loadScopedImageset(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	result, err := h.pipeline.Run(r.Context(), metadata.Input{
		WorkID:    imageset.ID,
		LibraryID: imageset.LibraryID,
		FilePath:  imageset.FilePath,
		Title:     imageset.Title,
	})
	if err != nil {
		h.logger.Error("refresh imageset metadata failed", "id", imageset.ID, "error", err)
		response.InternalError(w, "failed to fetch metadata")

		return
	}

	if err := metadata.ApplyImagesetMetadata(r.Context(), h.queries, h.db, imageset.ID, result); err != nil {
		h.logger.Error("apply imageset metadata failed", "id", imageset.ID, "error", err)
		response.InternalError(w, "failed to apply metadata")

		return
	}

	h.writeRefreshedImageset(w, r, imageset.ID)
}

// RefreshImagesetMetadataFromSource runs one named metadata source and persists it.
//
//	@Summary		Refresh image set metadata from a source
//	@Tags			imagesets
//	@Produce		json
//	@Param			id		path	string	true	"Image set ID"
//	@Param			source	path	string	true	"Source name"
//	@Success		200		{object}	ImagesetResponse
//	@Failure		403		{object}	response.Error
//	@Failure		404		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/imagesets/{id}/metadata/{source} [post]
func (h *ImagesetHandler) RefreshImagesetMetadataFromSource(w http.ResponseWriter, r *http.Request) {
	imageset, ok := h.loadScopedImageset(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	sourceName := chi.URLParam(r, "source")

	result, err := h.pipeline.FetchWithSource(r.Context(), sourceName, metadata.Input{
		WorkID:    imageset.ID,
		LibraryID: imageset.LibraryID,
		FilePath:  imageset.FilePath,
		Title:     imageset.Title,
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
		response.NotFound(w, fmt.Sprintf("source %q found no metadata for this image set", sourceName))
		return
	}

	if err := metadata.ApplyImagesetMetadata(r.Context(), h.queries, h.db, imageset.ID, result); err != nil {
		h.logger.Error("apply imageset metadata from source failed", "id", imageset.ID, "source", sourceName, "error", err)
		response.InternalError(w, "failed to apply metadata")

		return
	}

	h.writeRefreshedImageset(w, r, imageset.ID)
}

func (h *ImagesetHandler) writeRefreshedImageset(w http.ResponseWriter, r *http.Request, id string) {
	imageset, err := h.queries.GetImagesetByID(r.Context(), id)
	if err != nil {
		h.logger.Error("get refreshed imageset failed", "id", id, "error", err)
		response.InternalError(w, "failed to get refreshed image set")

		return
	}

	resp, err := h.imagesetResponseFor(r.Context(), imageset, auth.UserIDFromContext(r.Context()))
	if err != nil {
		h.logger.Error("build refreshed imageset response failed", "id", id, "error", err)
		response.InternalError(w, "failed to get refreshed image set")

		return
	}

	response.JSON(w, http.StatusOK, resp)
}
