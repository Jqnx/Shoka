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

func scopeLibraryFilter(scope auth.LibraryScope, libraryID string, setLibraryIDs func([]string)) bool {
	if libraryID != "" {
		return scope.Allows(libraryID)
	}

	if !scope.Unrestricted() {
		ids := scope.IDs
		if ids == nil {
			ids = []string{}
		}

		setLibraryIDs(ids)
	}

	return true
}

func loadScopedWork[T any](
	w http.ResponseWriter,
	r *http.Request,
	logger *slog.Logger,
	id, noun, logNoun string,
	get func(ctx context.Context, id string) (T, error),
	libraryID func(T) string,
) (T, bool) {
	var zero T

	record, err := get(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.NotFound(w, noun+" not found")

			return zero, false
		}

		logger.Error("get "+logNoun+" failed", "id", id, "error", err)
		response.InternalError(w, "failed to get "+noun)

		return zero, false
	}

	if !auth.LibraryScopeFromContext(r.Context()).Allows(libraryID(record)) {
		response.NotFound(w, noun+" not found")

		return zero, false
	}

	return record, true
}
