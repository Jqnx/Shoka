package handlers

import (
	"Shoka/internal/auth"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/image"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	_ "github.com/mattn/go-sqlite3"
)

const readingListsTestSchema = `
PRAGMA foreign_keys = ON;

CREATE TABLE user (id TEXT PRIMARY KEY);

CREATE TABLE archive (
    id TEXT PRIMARY KEY NOT NULL,
    title TEXT NOT NULL,
    summary TEXT,
    language TEXT,
    category TEXT,
    page_count INTEGER NOT NULL DEFAULT 0,
    file_path TEXT UNIQUE NOT NULL,
    file_size INTEGER NOT NULL,
    mod_time DATETIME NOT NULL,
    created_at DATETIME NOT NULL DEFAULT (datetime('now')),
    updated_at DATETIME NOT NULL DEFAULT (datetime('now')),
    release_date DATETIME,
    library_id TEXT NOT NULL,
    phash_p0 INTEGER,
    phash_p25 INTEGER,
    phash_p50 INTEGER,
    phash_p75 INTEGER,
    cover_page INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE library_access (
    user_id TEXT NOT NULL,
    library_id TEXT NOT NULL
);

CREATE TABLE reading_list (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT (datetime('now')),
    updated_at DATETIME NOT NULL DEFAULT (datetime('now'))
);

CREATE UNIQUE INDEX idx_reading_list_user_name
    ON reading_list (user_id, name COLLATE NOCASE);

CREATE TABLE reading_list_archive (
    list_id TEXT NOT NULL REFERENCES reading_list (id) ON DELETE CASCADE,
    archive_id TEXT NOT NULL REFERENCES archive (id) ON DELETE CASCADE,
    added_at DATETIME NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (list_id, archive_id)
);

CREATE TABLE reading_progress (
    archive_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    page INTEGER NOT NULL DEFAULT 0,
    completed BOOLEAN NOT NULL DEFAULT FALSE,
    last_read DATETIME NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (user_id, archive_id)
);

CREATE TABLE favorite_archive (
    archive_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    favorited_at DATETIME NOT NULL,
    PRIMARY KEY (archive_id, user_id)
);

CREATE TABLE archive_rating (
    archive_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    rating INTEGER NOT NULL,
    rated_at DATETIME NOT NULL,
    PRIMARY KEY (archive_id, user_id)
);

CREATE TABLE artist (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE tag (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE parody (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE circle (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE character (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE archive_artist (archive_id TEXT, artist_id INTEGER);
CREATE TABLE archive_tag (archive_id TEXT, tag_id INTEGER);
CREATE TABLE archive_parody (archive_id TEXT, parody_id INTEGER);
CREATE TABLE archive_circle (archive_id TEXT, circle_id INTEGER);
CREATE TABLE archive_character (archive_id TEXT, character_id INTEGER);

CREATE TABLE imageset (
    id TEXT PRIMARY KEY NOT NULL,
    library_id TEXT NOT NULL,
    title TEXT NOT NULL,
    summary TEXT,
    language TEXT,
    category TEXT,
    release_date DATETIME,
    page_count INTEGER NOT NULL DEFAULT 0,
    file_path TEXT UNIQUE NOT NULL,
    file_size INTEGER NOT NULL DEFAULT 0,
    mod_time DATETIME NOT NULL DEFAULT (datetime('now')),
    cover_page INTEGER NOT NULL DEFAULT 0,
    artists TEXT NOT NULL DEFAULT '[]',
    tags TEXT NOT NULL DEFAULT '[]',
    parodies TEXT NOT NULL DEFAULT '[]',
    circles TEXT NOT NULL DEFAULT '[]',
    characters TEXT NOT NULL DEFAULT '[]',
    urls TEXT NOT NULL DEFAULT '[]',
    created_at DATETIME NOT NULL DEFAULT (datetime('now')),
    updated_at DATETIME NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE imageset_progress (
    imageset_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    page INTEGER NOT NULL DEFAULT 0,
    completed BOOLEAN NOT NULL DEFAULT FALSE,
    last_read DATETIME NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (user_id, imageset_id)
);

CREATE TABLE imageset_favorite (
    imageset_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    favorited_at DATETIME NOT NULL,
    PRIMARY KEY (imageset_id, user_id)
);

CREATE TABLE imageset_rating (
    imageset_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    rating INTEGER NOT NULL,
    rated_at DATETIME NOT NULL,
    PRIMARY KEY (imageset_id, user_id)
);

CREATE TABLE imageset_favorite_page (
    imageset_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    page_index INTEGER NOT NULL,
    favorited_at DATETIME NOT NULL,
    PRIMARY KEY (imageset_id, user_id, page_index)
);

CREATE TABLE reading_list_imageset (
    list_id TEXT NOT NULL REFERENCES reading_list (id) ON DELETE CASCADE,
    imageset_id TEXT NOT NULL REFERENCES imageset (id) ON DELETE CASCADE,
    added_at DATETIME NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (list_id, imageset_id)
);
`

const readingListsTestFixture = `
INSERT INTO user (id) VALUES ('user1'), ('user2');

INSERT INTO archive (id, library_id, title, page_count, file_path, file_size, mod_time) VALUES
    ('a1', 'lib1', 'Archive One', 5, '/a1.zip', 100, '2026-01-01 00:00:00'),
    ('a2', 'lib1', 'Archive Two', 4, '/a2.zip', 100, '2026-01-01 00:00:00'),
    ('a3', 'lib2', 'Archive Hidden', 3, '/a3.zip', 100, '2026-01-01 00:00:00'),
    ('a4', 'lib1', 'Archive Four', 2, '/a4.zip', 100, '2026-01-01 00:00:00');

INSERT INTO library_access (user_id, library_id) VALUES
    ('user1', 'lib1'),
    ('user2', 'lib1');

INSERT INTO reading_list (id, user_id, name, created_at, updated_at) VALUES
    ('list1', 'user1', 'Read Next', '2026-01-01 10:00:00', '2026-01-01 10:00:00'),
    ('list2', 'user1', 'Later', '2026-01-01 11:00:00', '2026-01-01 11:00:00'),
    ('list3', 'user2', 'User 2 List', '2026-01-01 09:00:00', '2026-01-01 09:00:00');

INSERT INTO reading_list_archive (list_id, archive_id, added_at) VALUES
    ('list1', 'a4', '2026-01-05 10:00:00'),
    ('list1', 'a3', '2026-01-04 10:00:00'),
    ('list1', 'a1', '2026-01-03 10:00:00'),
    ('list1', 'a2', '2026-01-03 10:00:00'),
    ('list2', 'a1', '2026-01-06 10:00:00'),
    ('list3', 'a1', '2026-01-07 10:00:00');

INSERT INTO reading_progress (archive_id, user_id, page, completed, last_read) VALUES
    ('a1', 'user1', 2, 0, '2026-01-02 10:00:00');

INSERT INTO favorite_archive (archive_id, user_id, favorited_at) VALUES
    ('a1', 'user1', '2026-01-02 11:00:00');

INSERT INTO archive_rating (archive_id, user_id, rating, rated_at) VALUES
    ('a1', 'user1', 4, '2026-01-02 12:00:00');

INSERT INTO imageset (id, library_id, title, page_count, file_path, file_size, mod_time) VALUES
    ('is1', 'lib1', 'Image Set One', 3, '/is1.zip', 100, '2026-01-01 00:00:00'),
    ('is2', 'lib2', 'Image Set Hidden', 2, '/is2.zip', 100, '2026-01-01 00:00:00');

INSERT INTO reading_list_imageset (list_id, imageset_id, added_at) VALUES
    ('list1', 'is1', '2026-01-05 11:00:00'),
    ('list1', 'is2', '2026-01-04 11:00:00'),
    ('list2', 'is1', '2026-01-06 11:00:00');

INSERT INTO artist (id, name) VALUES (1, 'Artist A');
INSERT INTO archive_artist (archive_id, artist_id) VALUES ('a1', 1);
INSERT INTO tag (id, name) VALUES (1, 'Tag A');
INSERT INTO archive_tag (archive_id, tag_id) VALUES ('a1', 1);
`

func newReadingListTestServer(t *testing.T) (http.Handler, *sql.DB) {
	t.Helper()

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(t.Context(), readingListsTestSchema+readingListsTestFixture); err != nil {
		t.Fatalf("schema: %v", err)
	}

	logger := slog.New(slog.DiscardHandler)
	h := NewReadingListHandler(sqlc.New(db), db, image.NewProcessor(t.TempDir(), logger), logger)

	r := chi.NewRouter()
	r.Route("/api/reading-lists", func(r chi.Router) {
		r.Get("/", h.ListReadingLists)
		r.Post("/", h.CreateReadingList)
		r.Route("/{id}", func(r chi.Router) {
			r.Get("/", h.GetReadingList)
			r.Patch("/", h.RenameReadingList)
			r.Delete("/", h.DeleteReadingList)
			r.Get("/archives", h.GetReadingListArchives)
			r.Post("/archives", h.AddArchivesToReadingList)
			r.Put("/archives/{archiveId}", h.AddArchiveToReadingList)
			r.Delete("/archives/{archiveId}", h.RemoveArchiveFromReadingList)
			r.Get("/imagesets", h.GetReadingListImagesets)
			r.Post("/imagesets", h.AddImagesetsToReadingList)
			r.Put("/imagesets/{imagesetId}", h.AddImagesetToReadingList)
			r.Delete("/imagesets/{imagesetId}", h.RemoveImagesetFromReadingList)
		})
	})
	r.Get("/api/archives/{id}/reading-lists", h.GetArchiveReadingLists)
	r.Get("/api/imagesets/{id}/reading-lists", h.GetImagesetReadingLists)

	return r, db
}

func readingListScope(libraryIDs ...string) auth.LibraryScope {
	return auth.LibraryScope{IDs: libraryIDs}
}

func readingListRequest(
	t *testing.T,
	handler http.Handler,
	userID string,
	scope auth.LibraryScope,
	method, target, body string,
) *httptest.ResponseRecorder {
	t.Helper()

	ctx := auth.WithUserID(t.Context(), userID)
	ctx = auth.WithLibraryScope(ctx, scope)

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}

	req := httptest.NewRequestWithContext(ctx, method, target, reader)
	if body != "" {
		req.Header.Set("content-type", "application/json")
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

func decodeReadingListResponse(t *testing.T, rec *httptest.ResponseRecorder) ReadingListResponse {
	t.Helper()

	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 200/201: %s", rec.Code, rec.Body.String())
	}

	var resp ReadingListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode reading list response: %v", err)
	}

	return resp
}

func decodeReadingListCollection(t *testing.T, rec *httptest.ResponseRecorder) ReadingListCollectionResponse {
	t.Helper()

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	var resp ReadingListCollectionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode reading list collection: %v", err)
	}

	return resp
}

func assertStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()

	if rec.Code != want {
		t.Fatalf("status = %d, want %d: %s", rec.Code, want, rec.Body.String())
	}
}

//nolint:gocyclo // covers list, validation, create, and per-user duplicate rules
func TestReadingListsListAndCreate(t *testing.T) {
	t.Parallel()

	h, _ := newReadingListTestServer(t)
	scope := readingListScope("lib1")

	lists := decodeReadingListCollection(t, readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/reading-lists", ""))
	if len(lists.Items) != 2 {
		t.Fatalf("list count = %d, want 2", len(lists.Items))
	}

	if lists.Items[0].ID != "list1" || lists.Items[1].ID != "list2" {
		t.Fatalf("list order = [%s, %s], want [list1, list2]", lists.Items[0].ID, lists.Items[1].ID)
	}

	if lists.Items[0].ArchiveCount != 3 {
		t.Errorf("list1 archive_count = %d, want 3 (out-of-scope archive excluded)", lists.Items[0].ArchiveCount)
	}

	if lists.Items[0].ImagesetCount != 1 {
		t.Errorf("list1 imageset_count = %d, want 1", lists.Items[0].ImagesetCount)
	}

	if lists.Items[1].ArchiveCount != 1 || lists.Items[1].ImagesetCount != 1 {
		t.Errorf("list2 counts = %d/%d, want 1/1", lists.Items[1].ArchiveCount, lists.Items[1].ImagesetCount)
	}

	for _, body := range []string{`{"name":""}`, `{"name":"   "}`, fmt.Sprintf(`{"name":%q}`, strings.Repeat("a", 65))} {
		assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPost, "/api/reading-lists", body), http.StatusBadRequest)
	}

	// Duplicate names are rejected per user, case-insensitively.
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPost, "/api/reading-lists", `{"name":"read next"}`), http.StatusConflict)

	created := decodeReadingListResponse(t, readingListRequest(t, h, "user1", scope, http.MethodPost, "/api/reading-lists", `{"name":"  Someday  "}`))
	if created.Name != "Someday" {
		t.Errorf("created name = %q, want trimmed %q", created.Name, "Someday")
	}

	if created.ArchiveCount != 0 || created.ImagesetCount != 0 || created.ID == "" {
		t.Errorf("created list = %+v, want generated id and zero archive_count", created)
	}

	// Another user may use the same name.
	otherUserCreated := decodeReadingListResponse(t, readingListRequest(t, h, "user2", scope, http.MethodPost, "/api/reading-lists", `{"name":"Read Next"}`))
	if otherUserCreated.ID == "" || otherUserCreated.Name != "Read Next" {
		t.Errorf("other user's list = %+v", otherUserCreated)
	}
}

func TestReadingListsListPreviews(t *testing.T) {
	t.Parallel()

	h, db := newReadingListTestServer(t)
	scope := readingListScope("lib1")

	if _, err := db.ExecContext(t.Context(), `
INSERT INTO archive (id, library_id, title, page_count, file_path, file_size, mod_time, cover_page) VALUES
    ('a5', 'lib1', 'Archive Five', 1, '/a5.zip', 100, '2026-01-01 00:00:00', 0),
    ('a6', 'lib1', 'Archive Six', 1, '/a6.zip', 100, '2026-01-01 00:00:00', 0),
    ('a7', 'lib1', 'Archive Seven', 1, '/a7.zip', 100, '2026-01-01 00:00:00', 0),
    ('a8', 'lib1', 'Archive Eight', 1, '/a8.zip', 100, '2026-01-01 00:00:00', 2);
INSERT INTO reading_list_archive (list_id, archive_id, added_at) VALUES
    ('list2', 'a5', '2026-01-07 10:00:00'),
    ('list2', 'a6', '2026-01-08 10:00:00'),
    ('list2', 'a7', '2026-01-09 10:00:00'),
    ('list2', 'a8', '2026-01-10 10:00:00');
`); err != nil {
		t.Fatalf("insert preview fixtures: %v", err)
	}

	lists := decodeReadingListCollection(t, readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/reading-lists", ""))
	if len(lists.Items) != 2 {
		t.Fatalf("list count = %d, want 2", len(lists.Items))
	}

	list1 := lists.Items[0]

	wantList1 := []string{"a4", "a1", "a2"}
	if len(list1.Previews) != len(wantList1) {
		t.Fatalf("list1 previews = %+v, want %v", list1.Previews, wantList1)
	}

	for i, wantID := range wantList1 {
		if list1.Previews[i].ID != wantID {
			t.Errorf("list1 preview[%d] = %q, want %q", i, list1.Previews[i].ID, wantID)
		}
	}

	list2 := lists.Items[1]

	wantList2 := []string{"a8", "a7", "a6", "a5"}
	if len(list2.Previews) != len(wantList2) {
		t.Fatalf("list2 previews = %+v, want capped at %v", list2.Previews, wantList2)
	}

	for i, wantID := range wantList2 {
		if list2.Previews[i].ID != wantID {
			t.Errorf("list2 preview[%d] = %q, want %q", i, list2.Previews[i].ID, wantID)
		}
	}

	if list2.Previews[0].CoverPage != 2 {
		t.Errorf("list2 newest preview cover_page = %d, want 2", list2.Previews[0].CoverPage)
	}
}

func TestReadingListsRenameOwnershipAndDelete(t *testing.T) {
	t.Parallel()

	h, db := newReadingListTestServer(t)
	scope := readingListScope("lib1")

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPatch, "/api/reading-lists/list1", `{"name":"later"}`), http.StatusConflict)

	renamed := decodeReadingListResponse(t, readingListRequest(t, h, "user1", scope, http.MethodPatch, "/api/reading-lists/list1", `{"name":"READ NEXT"}`))
	if renamed.Name != "READ NEXT" || renamed.ArchiveCount != 3 || renamed.ImagesetCount != 1 {
		t.Errorf("renamed list = %+v, want case-changed name and preserved count", renamed)
	}

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPatch, "/api/reading-lists/list3", `{"name":"Hijacked"}`), http.StatusNotFound)
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPatch, "/api/reading-lists/missing", `{"name":"Nope"}`), http.StatusNotFound)

	got := decodeReadingListResponse(t, readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/reading-lists/list2", ""))
	if got.Name != "Later" || got.ArchiveCount != 1 || got.ImagesetCount != 1 {
		t.Errorf("get list2 = %+v", got)
	}

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/reading-lists/list3", ""), http.StatusNotFound)
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodDelete, "/api/reading-lists/list3", ""), http.StatusNotFound)

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodDelete, "/api/reading-lists/list1", ""), http.StatusNoContent)

	var memberships int
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM reading_list_archive WHERE list_id = 'list1'`).Scan(&memberships); err != nil {
		t.Fatalf("count memberships: %v", err)
	}

	if memberships != 0 {
		t.Errorf("list1 memberships after delete = %d, want 0", memberships)
	}

	var archives int
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM archive`).Scan(&archives); err != nil {
		t.Fatalf("count archives: %v", err)
	}

	if archives != 4 {
		t.Errorf("archive count after list delete = %d, want 4", archives)
	}

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/reading-lists/list1", ""), http.StatusNotFound)
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodDelete, "/api/reading-lists/list1", ""), http.StatusNotFound)
}

func TestReadingListMembershipAndOwnership(t *testing.T) {
	t.Parallel()

	h, db := newReadingListTestServer(t)
	scope := readingListScope("lib1")

	// Re-adding preserves the original added_at timestamp.
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPut, "/api/reading-lists/list1/archives/a1", ""), http.StatusNoContent)

	var addedAt string
	if err := db.QueryRowContext(t.Context(),
		`SELECT added_at FROM reading_list_archive WHERE list_id = 'list1' AND archive_id = 'a1'`,
	).Scan(&addedAt); err != nil {
		t.Fatalf("query added_at: %v", err)
	}

	if !strings.HasPrefix(addedAt, "2026-01-03T10:00:00") {
		t.Errorf("added_at = %q, want original timestamp preserved", addedAt)
	}

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPut, "/api/reading-lists/list1/archives/a3", ""), http.StatusNotFound)
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPut, "/api/reading-lists/list1/archives/missing", ""), http.StatusNotFound)
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPut, "/api/reading-lists/list3/archives/a1", ""), http.StatusNotFound)

	// Removing an absent membership and removing twice are both no-ops.
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodDelete, "/api/reading-lists/list2/archives/a3", ""), http.StatusNoContent)
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodDelete, "/api/reading-lists/list1/archives/a1", ""), http.StatusNoContent)
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodDelete, "/api/reading-lists/list1/archives/a1", ""), http.StatusNoContent)

	var resp ArchiveReadingListsResponse

	rec := readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/archives/a1/reading-lists", "")
	assertStatus(t, rec, http.StatusOK)

	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode archive reading lists: %v", err)
	}

	if len(resp.Items) != 2 {
		t.Fatalf("archive a1 list count = %d, want 2", len(resp.Items))
	}

	if resp.Items[0].ID != "list1" || resp.Items[0].Contains {
		t.Errorf("list1 membership for a1 = %+v, want contains false after removal", resp.Items[0])
	}

	if resp.Items[1].ID != "list2" || !resp.Items[1].Contains {
		t.Errorf("list2 membership for a1 = %+v, want contains true", resp.Items[1])
	}

	resp = ArchiveReadingListsResponse{}
	rec = readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/archives/a2/reading-lists", "")
	assertStatus(t, rec, http.StatusOK)

	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode archive reading lists: %v", err)
	}

	if len(resp.Items) != 2 || !resp.Items[0].Contains || resp.Items[1].Contains {
		t.Errorf("archive a2 memberships = %+v, want list1 true and list2 false", resp.Items)
	}

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/archives/a3/reading-lists", ""), http.StatusNotFound)
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/archives/missing/reading-lists", ""), http.StatusNotFound)
}

func TestReadingListArchivesResponse(t *testing.T) {
	t.Parallel()

	h, _ := newReadingListTestServer(t)
	scope := readingListScope("lib1")

	rec := readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/reading-lists/list1/archives?page=1&limit=2", "")
	assertStatus(t, rec, http.StatusOK)

	var page1 ArchiveListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &page1); err != nil {
		t.Fatalf("decode archive list: %v", err)
	}

	if page1.Total != 3 || page1.Page != 1 || page1.Limit != 2 {
		t.Fatalf("page1 metadata = total %d page %d limit %d, want 3/1/2", page1.Total, page1.Page, page1.Limit)
	}

	if len(page1.Items) != 2 || page1.Items[0].ID != "a4" || page1.Items[1].ID != "a1" {
		t.Fatalf("page1 order = %+v, want [a4, a1]", page1.Items)
	}

	a1 := page1.Items[1]
	assertArchiveA1Enrichment(t, a1)

	if page1.Items[0].Progress != nil {
		t.Errorf("a4 progress = %+v, want nil", page1.Items[0].Progress)
	}
}

func assertArchiveA1Enrichment(t *testing.T, a1 ArchiveResponse) {
	t.Helper()

	if !a1.IsFavorited {
		t.Error("a1 is_favorited = false, want true")
	}

	if a1.Rating == nil || *a1.Rating != 4 {
		t.Errorf("a1 rating = %v, want 4", a1.Rating)
	}

	if len(a1.Artists) != 1 || a1.Artists[0] != "Artist A" {
		t.Errorf("a1 artists = %v, want [Artist A]", a1.Artists)
	}

	if len(a1.Tags) != 1 || a1.Tags[0] != "Tag A" {
		t.Errorf("a1 tags = %v, want [Tag A]", a1.Tags)
	}

	if a1.Progress == nil || a1.Progress.CurrentPage != 2 || a1.Progress.Completed {
		t.Errorf("a1 progress = %+v, want current_page 2 incomplete", a1.Progress)
	}
}

func TestReadingListArchivesPaginationAndAccess(t *testing.T) {
	t.Parallel()

	h, _ := newReadingListTestServer(t)
	scope := readingListScope("lib1")

	rec := readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/reading-lists/list1/archives?page=2&limit=2", "")
	assertStatus(t, rec, http.StatusOK)

	var page2 ArchiveListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &page2); err != nil {
		t.Fatalf("decode page2: %v", err)
	}

	if page2.Total != 3 || len(page2.Items) != 1 || page2.Items[0].ID != "a2" {
		t.Fatalf("page2 = %+v, want total 3 and [a2] for tie-break order", page2)
	}

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/reading-lists/list3/archives", ""), http.StatusNotFound)
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/reading-lists/missing/archives", ""), http.StatusNotFound)
}

func TestReadingListBulkAdd(t *testing.T) {
	t.Parallel()

	h, db := newReadingListTestServer(t)
	scope := readingListScope("lib1")

	rec := readingListRequest(t, h, "user1", scope, http.MethodPost, "/api/reading-lists/list1/archives",
		`{"ids":["a4","a2","missing","a4","  a4 "]} `)
	assertStatus(t, rec, http.StatusOK)

	var result BulkResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode bulk result: %v", err)
	}

	if result.Requested != 3 || result.Succeeded != 2 || len(result.Failed) != 1 {
		t.Fatalf("bulk result = %+v, want requested 3, succeeded 2, one failure", result)
	}

	if result.Failed[0].ID != "missing" || result.Failed[0].Error != "archive not found" {
		t.Errorf("failure = %+v", result.Failed[0])
	}

	var addedAt string
	if err := db.QueryRowContext(t.Context(),
		`SELECT added_at FROM reading_list_archive WHERE list_id = 'list1' AND archive_id = 'a2'`,
	).Scan(&addedAt); err != nil {
		t.Fatalf("query added_at: %v", err)
	}

	if !strings.HasPrefix(addedAt, "2026-01-03T10:00:00") {
		t.Errorf("a2 added_at = %q, want original timestamp preserved", addedAt)
	}

	// A batch with any resolved archive outside the caller's scope is rejected whole.
	rec = readingListRequest(t, h, "user1", scope, http.MethodPost, "/api/reading-lists/list2/archives", `{"ids":["a4","a3"]}`)
	assertStatus(t, rec, http.StatusForbidden)

	var count int
	if err := db.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM reading_list_archive WHERE list_id = 'list2' AND archive_id = 'a4'`,
	).Scan(&count); err != nil {
		t.Fatalf("count membership: %v", err)
	}

	if count != 0 {
		t.Error("rejected bulk add changed membership")
	}

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPost, "/api/reading-lists/list3/archives", `{"ids":["a1"]}`), http.StatusNotFound)
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPost, "/api/reading-lists/list1/archives", `{"ids":[]}`), http.StatusBadRequest)

	oversized := make([]string, 1001)
	for i := range oversized {
		oversized[i] = fmt.Sprintf("id%d", i)
	}

	body, err := json.Marshal(AddReadingListArchivesRequest{IDs: oversized})
	if err != nil {
		t.Fatalf("marshal oversized ids: %v", err)
	}

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPost, "/api/reading-lists/list1/archives", string(body)), http.StatusBadRequest)
}

func TestReadingListBulkAddInsertsNewMembership(t *testing.T) {
	t.Parallel()

	h, db := newReadingListTestServer(t)
	scope := readingListScope("lib1")

	rec := readingListRequest(t, h, "user1", scope, http.MethodPost, "/api/reading-lists/list2/archives", `{"ids":["a2"]}`)
	assertStatus(t, rec, http.StatusOK)

	var result BulkResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode bulk result: %v", err)
	}

	if result.Requested != 1 || result.Succeeded != 1 || len(result.Failed) != 0 {
		t.Fatalf("bulk result = %+v, want requested 1, succeeded 1", result)
	}

	var count int
	if err := db.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM reading_list_archive WHERE list_id = 'list2' AND archive_id = 'a2'`,
	).Scan(&count); err != nil {
		t.Fatalf("count inserted membership: %v", err)
	}

	if count != 1 {
		t.Errorf("list2 membership for a2 = %d, want 1", count)
	}
}

//nolint:gocyclo // covers list, membership, removal, and bulk add
func TestReadingListImagesetsEndpoints(t *testing.T) {
	t.Parallel()

	h, db := newReadingListTestServer(t)
	scope := readingListScope("lib1")

	if _, err := db.ExecContext(t.Context(), `
		INSERT INTO imageset (id, library_id, title, page_count, file_path, file_size, mod_time)
		VALUES ('is3', 'lib1', 'Image Set Three', 4, '/is3.zip', 100, '2026-01-01 00:00:00');
	`); err != nil {
		t.Fatalf("seed imageset: %v", err)
	}

	rec := readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/reading-lists/list1/imagesets", "")
	assertStatus(t, rec, http.StatusOK)

	var page ImagesetListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode imageset page: %v", err)
	}

	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != "is1" {
		t.Fatalf("list1 imagesets = %+v, want only is1", page)
	}

	rec = readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/imagesets/is1/reading-lists", "")
	assertStatus(t, rec, http.StatusOK)

	var lists ArchiveReadingListsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &lists); err != nil {
		t.Fatalf("decode imageset reading lists: %v", err)
	}

	if len(lists.Items) != 2 || !lists.Items[0].Contains || !lists.Items[1].Contains {
		t.Fatalf("imageset reading lists = %+v, want both lists containing is1", lists.Items)
	}

	if lists.Items[0].ImagesetCount != 1 || lists.Items[1].ImagesetCount != 1 {
		t.Fatalf("imageset reading list counts = %d/%d, want 1/1", lists.Items[0].ImagesetCount, lists.Items[1].ImagesetCount)
	}

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPut, "/api/reading-lists/list2/imagesets/is3", ""), http.StatusNoContent)
	rec = readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/reading-lists/list2/imagesets", "")
	assertStatus(t, rec, http.StatusOK)

	page = ImagesetListResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode list2 imagesets: %v", err)
	}

	if page.Total != 2 {
		t.Fatalf("list2 imageset total = %d, want 2", page.Total)
	}

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodDelete, "/api/reading-lists/list2/imagesets/is3", ""), http.StatusNoContent)

	rec = readingListRequest(t, h, "user1", scope, http.MethodPost, "/api/reading-lists/list2/imagesets", `{"ids":["is1","is3","missing"]}`)
	assertStatus(t, rec, http.StatusOK)

	var bulk BulkResult
	if err := json.Unmarshal(rec.Body.Bytes(), &bulk); err != nil {
		t.Fatalf("decode bulk result: %v", err)
	}

	if bulk.Requested != 3 || bulk.Succeeded != 2 || len(bulk.Failed) != 1 || bulk.Failed[0].ID != "missing" {
		t.Fatalf("bulk result = %+v", bulk)
	}
}

//nolint:gocyclo // covers access, pagination, duplicate-add, bulk, and cascade behavior
func TestReadingListImagesetsAccessPaginationAndCascade(t *testing.T) {
	t.Parallel()

	h, db := newReadingListTestServer(t)
	scope := readingListScope("lib1")

	if _, err := db.ExecContext(t.Context(), `
		INSERT INTO imageset (id, library_id, title, page_count, file_path, file_size, mod_time) VALUES
			('is3', 'lib1', 'Image Set Three', 4, '/is3.zip', 100, '2026-01-01 00:00:00'),
			('is4', 'lib1', 'Image Set Four', 4, '/is4.zip', 100, '2026-01-01 00:00:00');
		INSERT INTO reading_list_imageset (list_id, imageset_id, added_at) VALUES
			('list1', 'is3', '2026-01-06 11:00:00'),
			('list1', 'is4', '2026-01-04 10:00:00');
	`); err != nil {
		t.Fatalf("seed imagesets: %v", err)
	}

	rec := readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/reading-lists/list1/imagesets?page=2&limit=2", "")
	assertStatus(t, rec, http.StatusOK)

	var page2 ImagesetListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &page2); err != nil {
		t.Fatalf("decode imageset page2: %v", err)
	}

	if page2.Total != 3 || page2.Page != 2 || page2.Limit != 2 || len(page2.Items) != 1 || page2.Items[0].ID != "is4" {
		t.Fatalf("imageset page2 = %+v, want total 3 and [is4]", page2)
	}

	rec = readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/imagesets/is1/reading-lists", "")
	assertStatus(t, rec, http.StatusOK)

	var reverseLists ArchiveReadingListsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &reverseLists); err != nil {
		t.Fatalf("decode reverse lists: %v", err)
	}

	if reverseLists.Items[0].ImagesetCount != 3 || reverseLists.Items[1].ImagesetCount != 1 {
		t.Fatalf("reverse imageset counts = %d/%d, want 3/1", reverseLists.Items[0].ImagesetCount, reverseLists.Items[1].ImagesetCount)
	}

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPut, "/api/reading-lists/list1/imagesets/is1", ""), http.StatusNoContent)

	var addedAt string
	if err := db.QueryRowContext(t.Context(),
		`SELECT added_at FROM reading_list_imageset WHERE list_id = 'list1' AND imageset_id = 'is1'`,
	).Scan(&addedAt); err != nil {
		t.Fatalf("query duplicate imageset added_at: %v", err)
	}

	if !strings.HasPrefix(addedAt, "2026-01-05T11:00:00") {
		t.Errorf("duplicate imageset added_at = %q, want original timestamp preserved", addedAt)
	}

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPut, "/api/reading-lists/list1/imagesets/is2", ""), http.StatusNotFound)
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPut, "/api/reading-lists/list1/imagesets/missing", ""), http.StatusNotFound)
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPut, "/api/reading-lists/list3/imagesets/is1", ""), http.StatusNotFound)
	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodGet, "/api/reading-lists/missing/imagesets", ""), http.StatusNotFound)

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodPost, "/api/reading-lists/list2/imagesets", `{"ids":["is1","is2"]}`), http.StatusForbidden)

	var is2Memberships int
	if err := db.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM reading_list_imageset WHERE list_id = 'list2' AND imageset_id = 'is2'`,
	).Scan(&is2Memberships); err != nil {
		t.Fatalf("count is2 membership: %v", err)
	}

	if is2Memberships != 0 {
		t.Error("rejected bulk add changed imageset membership")
	}

	assertStatus(t, readingListRequest(t, h, "user1", scope, http.MethodDelete, "/api/reading-lists/list1", ""), http.StatusNoContent)

	var remainingMemberships, remainingImagesets int
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM reading_list_imageset WHERE list_id = 'list1'`).Scan(&remainingMemberships); err != nil {
		t.Fatalf("count remaining memberships: %v", err)
	}

	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM imageset`).Scan(&remainingImagesets); err != nil {
		t.Fatalf("count remaining imagesets: %v", err)
	}

	if remainingMemberships != 0 || remainingImagesets != 4 {
		t.Fatalf("after list delete: memberships=%d imagesets=%d, want 0/4", remainingMemberships, remainingImagesets)
	}
}
