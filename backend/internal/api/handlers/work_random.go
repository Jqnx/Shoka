package handlers

import (
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
)

type randomWorkSpec struct {
	scope       func(auth.LibraryScope) bool
	pick        func(context.Context) (string, error)
	notFoundMsg string
	logMsg      string
	failMsg     string
}

func respondRandomWork(
	w http.ResponseWriter,
	r *http.Request,
	logger *slog.Logger,
	spec randomWorkSpec,
) {
	if !spec.scope(auth.LibraryScopeFromContext(r.Context())) {
		response.NotFound(w, "library not found")
		return
	}

	id, err := spec.pick(r.Context())
	if errors.Is(err, sql.ErrNoRows) {
		response.NotFound(w, spec.notFoundMsg)
		return
	}

	if err != nil {
		logger.Error(spec.logMsg, "error", err)
		response.InternalError(w, spec.failMsg)

		return
	}

	response.JSON(w, http.StatusOK, RandomItemResponse{ID: id})
}
