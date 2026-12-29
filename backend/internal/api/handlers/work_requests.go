package handlers

import (
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

func progressResponse(page int64, lastRead time.Time, completed bool) ProgressResponse {
	return ProgressResponse{
		CurrentPage: int(page),
		LastRead:    lastRead,
		Completed:   completed,
	}
}

type progressUpdateOps struct {
	load   func(w http.ResponseWriter, r *http.Request, id string) (int, bool)
	upsert func(ctx context.Context, id, userID string, body UpdateProgressRequest, completed bool) (ProgressResponse, error)
}

func newProgressUpdateOps[Params, Row any](
	load func(w http.ResponseWriter, r *http.Request, id string) (int, bool),
	upsert func(context.Context, Params) (Row, error),
	params func(id, userID string, body UpdateProgressRequest, completed bool) Params,
	responseFor func(Row) ProgressResponse,
) progressUpdateOps {
	return progressUpdateOps{
		load: load,
		upsert: func(ctx context.Context, id, userID string, body UpdateProgressRequest, completed bool) (ProgressResponse, error) {
			row, err := upsert(ctx, params(id, userID, body, completed))
			if err != nil {
				return ProgressResponse{}, err
			}

			return responseFor(row), nil
		},
	}
}

func (ops progressUpdateOps) handle(
	w http.ResponseWriter,
	r *http.Request,
	logger *slog.Logger,
	logMsg, failMsg string,
) {
	id := chi.URLParam(r, "id")
	userID := auth.UserIDFromContext(r.Context())

	pageCount, ok := ops.load(w, r, id)
	if !ok {
		return
	}

	body, ok := decodeProgressRequest(w, r, pageCount)
	if !ok {
		return
	}

	progress, err := ops.upsert(r.Context(), id, userID, body, progressCompleted(body, pageCount))
	if err != nil {
		logger.Error(logMsg, "id", id, "error", err)
		response.InternalError(w, failMsg)

		return
	}

	response.JSON(w, http.StatusOK, progress)
}

type ratingSetOps struct {
	load   func(w http.ResponseWriter, r *http.Request, id string) bool
	upsert func(ctx context.Context, id, userID string, rating int64) error
}

func (ops ratingSetOps) handle(
	w http.ResponseWriter,
	r *http.Request,
	logger *slog.Logger,
	logMsg, failMsg string,
) {
	id := chi.URLParam(r, "id")
	userID := auth.UserIDFromContext(r.Context())

	body, ok := decodeRatingRequest(w, r)
	if !ok {
		return
	}

	if !ops.load(w, r, id) {
		return
	}

	if err := ops.upsert(r.Context(), id, userID, int64(body.Rating)); err != nil {
		logger.Error(logMsg, "id", id, "error", err)
		response.InternalError(w, failMsg)

		return
	}

	response.NoContent(w)
}

func decodeProgressRequest(w http.ResponseWriter, r *http.Request, pageCount int) (UpdateProgressRequest, bool) {
	var body UpdateProgressRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.BadRequest(w, "invalid request body")
		return body, false
	}

	if pageCount > 0 && (body.Page < 0 || body.Page >= pageCount) {
		response.BadRequest(w, "page out of range")
		return body, false
	}

	return body, true
}

func progressCompleted(body UpdateProgressRequest, pageCount int) bool {
	completed := pageCount > 0 && body.Page >= pageCount-1
	if body.Completed != nil {
		completed = *body.Completed
	}

	return completed
}

func decodeRatingRequest(w http.ResponseWriter, r *http.Request) (SetRatingRequest, bool) {
	var body SetRatingRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.BadRequest(w, "invalid request body")
		return body, false
	}

	if body.Rating < 1 || body.Rating > 5 {
		response.BadRequest(w, "rating must be between 1 and 5")
		return body, false
	}

	return body, true
}
