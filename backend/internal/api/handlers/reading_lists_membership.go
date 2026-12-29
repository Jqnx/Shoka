package handlers

import (
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"Shoka/internal/database/sqlc"
	"context"
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
)

type membershipSpec struct {
	itemParam, itemLogKey, itemNoun string
	ensureVisible                   func(w http.ResponseWriter, r *http.Request, itemID string) bool
	add                             func(ctx context.Context, listID, itemID string) error
	remove                          func(ctx context.Context, listID, itemID string) error
}

func (h *ReadingListHandler) addWorkMembership(
	w http.ResponseWriter,
	r *http.Request,
	spec membershipSpec,
) {
	id := chi.URLParam(r, "id")
	itemID := chi.URLParam(r, spec.itemParam)

	if _, ok := h.ownedReadingList(w, r, id); !ok {
		return
	}

	if !spec.ensureVisible(w, r, itemID) {
		return
	}

	if err := spec.add(r.Context(), id, itemID); err != nil {
		h.logger.Error("add "+spec.itemNoun+" to reading list failed",
			"list_id", id, spec.itemLogKey, itemID, "error", err)
		response.InternalError(w, "failed to add "+spec.itemNoun+" to reading list")

		return
	}

	response.NoContent(w)
}

func (h *ReadingListHandler) removeWorkMembership(
	w http.ResponseWriter,
	r *http.Request,
	spec membershipSpec,
) {
	id := chi.URLParam(r, "id")
	itemID := chi.URLParam(r, spec.itemParam)

	if _, ok := h.ownedReadingList(w, r, id); !ok {
		return
	}

	if err := spec.remove(r.Context(), id, itemID); err != nil {
		h.logger.Error("remove "+spec.itemNoun+" from reading list failed",
			"list_id", id, spec.itemLogKey, itemID, "error", err)
		response.InternalError(w, "failed to remove "+spec.itemNoun+" from reading list")

		return
	}

	response.NoContent(w)
}

type bulkReadingListSpec[T any] struct {
	noun, plural, queryPlural string
	fetch                     func(ctx context.Context, ids []string) ([]T, error)
	idOf                      func(T) string
	libraryIDOf               func(T) string
	add                       func(ctx context.Context, listID string, ids []string) error
}

func newBulkReadingListSpec[T any](
	noun, plural, queryPlural string,
	fetch func(ctx context.Context, ids []string) ([]T, error),
	idOf func(T) string,
	libraryIDOf func(T) string,
	add func(ctx context.Context, listID string, ids []string) error,
) bulkReadingListSpec[T] {
	return bulkReadingListSpec[T]{
		noun:        noun,
		plural:      plural,
		queryPlural: queryPlural,
		fetch:       fetch,
		idOf:        idOf,
		libraryIDOf: libraryIDOf,
		add:         add,
	}
}

func (h *ReadingListHandler) addBulkToReadingList[T any](
	w http.ResponseWriter,
	r *http.Request,
	spec bulkReadingListSpec[T],
) {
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

	listID := chi.URLParam(r, "id")
	if _, ok := h.ownedReadingList(w, r, listID); !ok {
		return
	}

	rows, err := spec.fetch(r.Context(), ids)
	if err != nil {
		h.logger.Error("get "+spec.queryPlural+" by ids failed", "error", err)
		response.InternalError(w, "failed to load "+spec.plural)

		return
	}

	scope := auth.LibraryScopeFromContext(r.Context())
	for _, row := range rows {
		if !scope.Allows(spec.libraryIDOf(row)) {
			response.Forbidden(w, "no access to one or more "+spec.plural)
			return
		}
	}

	found := make(map[string]bool, len(rows))

	existing := make([]string, 0, len(rows))
	for _, row := range rows {
		id := spec.idOf(row)
		found[id] = true
		existing = append(existing, id)
	}

	failed := make([]BulkFailure, 0)

	for _, id := range ids {
		if !found[id] {
			failed = append(failed, BulkFailure{ID: id, Error: spec.noun + " not found"})
		}
	}

	if len(existing) > 0 {
		if err := spec.add(r.Context(), listID, existing); err != nil {
			h.logger.Error("add "+spec.queryPlural+" to reading list failed",
				"list_id", listID, "error", err)
			response.InternalError(w, "failed to add "+spec.plural+" to reading list")

			return
		}
	}

	response.JSON(w, http.StatusOK, BulkResult{
		Requested: len(ids),
		Succeeded: len(existing),
		Failed:    failed,
	})
}

func (h *ReadingListHandler) archivesBulkSpec() bulkReadingListSpec[sqlc.GetArchivesByIDsRow] {
	return newBulkReadingListSpec(
		"archive", "archives", "archives",
		h.queries.GetArchivesByIDs,
		func(row sqlc.GetArchivesByIDsRow) string { return row.ID },
		func(row sqlc.GetArchivesByIDsRow) string { return row.LibraryID },
		h.addArchivesBulk,
	)
}

func (h *ReadingListHandler) imagesetsBulkSpec() bulkReadingListSpec[sqlc.Imageset] {
	return newBulkReadingListSpec(
		"image set", "image sets", "imagesets",
		h.queries.GetImagesetsByIDs,
		func(row sqlc.Imageset) string { return row.ID },
		func(row sqlc.Imageset) string { return row.LibraryID },
		h.addImagesetsBulk,
	)
}

func (h *ReadingListHandler) addArchivesBulk(ctx context.Context, listID string, ids []string) error {
	return h.queries.AddArchivesToReadingList(ctx, sqlc.AddArchivesToReadingListParams{
		ListID: listID,
		Ids:    ids,
	})
}

func (h *ReadingListHandler) addImagesetsBulk(ctx context.Context, listID string, ids []string) error {
	return h.queries.AddImagesetsToReadingList(ctx, sqlc.AddImagesetsToReadingListParams{
		ListID: listID,
		Ids:    ids,
	})
}
