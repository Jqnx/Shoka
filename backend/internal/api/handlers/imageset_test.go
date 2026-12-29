package handlers

import (
	"Shoka/internal/activity"
	"Shoka/internal/auth"
	"Shoka/internal/config"
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/events"
	"Shoka/internal/image"
	"Shoka/internal/jobs"
	"Shoka/internal/library"
	"Shoka/internal/metadata"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image/color"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	stdimage "image"

	"github.com/go-chi/chi/v5"
)

type imagesetHandlerEnv struct {
	db         *sql.DB
	queries    *sqlc.Queries
	router     http.Handler
	imagesetID string
	libraryID  string
}

func writeImagesetHandlerPNG(t *testing.T, path string) {
	t.Helper()

	img := stdimage.NewRGBA(stdimage.Rect(0, 0, 32, 24))

	for x := range 32 {
		for y := range 24 {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 0x80, A: 0xff})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}
}

//nolint:funlen,gocyclo // builds a full migrated fixture with handler routes
func newImagesetHandlerEnv(t *testing.T) imagesetHandlerEnv {
	t.Helper()

	db, err := database.OpenPath(filepath.Join(t.TempDir(), database.DatabaseFile))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })

	if _, err := db.ExecContext(t.Context(), `
		CREATE TABLE user (id TEXT PRIMARY KEY, name TEXT NOT NULL);
		INSERT INTO user (id, name) VALUES ('user1', 'Reader');
	`); err != nil {
		t.Fatalf("create user table: %v", err)
	}

	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate database: %v", err)
	}

	queries := sqlc.New(db)
	log := slog.New(slog.DiscardHandler)
	cacheDir := t.TempDir()
	processor := image.NewProcessor(cacheDir, log)

	cache, err := image.NewCache(processor, log)
	if err != nil {
		t.Fatalf("new cache: %v", err)
	}

	queue := jobs.NewQueue(queries, log)
	broadcaster := events.NewThumbnailBroadcaster()
	pipeline := metadata.NewPipeline(log, queries)
	recorder := activity.NewRecorder(queries, 30, log)
	cfg := &config.Config{Cache: config.CacheConfig{Dir: cacheDir}}
	manager := library.NewManager(cfg, queries, db, queue, log, recorder)
	t.Cleanup(manager.Shutdown)

	lib, err := queries.CreateLibrary(t.Context(), sqlc.CreateLibraryParams{
		ID:   "lib-1",
		Name: "Image sets",
		Path: t.TempDir(),
		Type: libraryTypeImageset,
	})
	if err != nil {
		t.Fatalf("create library: %v", err)
	}

	hiddenLib, err := queries.CreateLibrary(t.Context(), sqlc.CreateLibraryParams{
		ID:   "lib-2",
		Name: "Hidden",
		Path: t.TempDir(),
		Type: libraryTypeImageset,
	})
	if err != nil {
		t.Fatalf("create hidden library: %v", err)
	}

	folder := t.TempDir()
	writeImagesetHandlerPNG(t, filepath.Join(folder, "001.png"))
	writeImagesetHandlerPNG(t, filepath.Join(folder, "002.png"))

	imageset, err := queries.CreateImageset(t.Context(), sqlc.CreateImagesetParams{
		ID:        "is1",
		LibraryID: lib.ID,
		Title:     "Gallery",
		FilePath:  folder,
		FileSize:  1,
		ModTime:   time.Now(),
		PageCount: 2,
	})
	if err != nil {
		t.Fatalf("create imageset: %v", err)
	}

	if _, err := queries.CreateImageset(t.Context(), sqlc.CreateImagesetParams{
		ID:        "is-hidden",
		LibraryID: hiddenLib.ID,
		Title:     "Hidden Gallery",
		FilePath:  t.TempDir(),
		FileSize:  1,
		ModTime:   time.Now(),
		PageCount: 1,
	}); err != nil {
		t.Fatalf("create hidden imageset: %v", err)
	}

	// Pre-render the two thumbnails so cover/thumbnail/SSE reads need no job.
	thumbs := filepath.Join(cacheDir, image.ImagesetCacheKey(imageset.ID), "thumbs")
	if err := os.MkdirAll(thumbs, 0o750); err != nil {
		t.Fatalf("create thumbs dir: %v", err)
	}

	for _, name := range []string{"001.webp", "002.webp"} {
		if err := os.WriteFile(filepath.Join(thumbs, name), []byte("webp"), 0o600); err != nil {
			t.Fatalf("write thumb: %v", err)
		}
	}

	if _, err := db.ExecContext(t.Context(),
		`INSERT INTO library_access (user_id, library_id) VALUES ('user1', 'lib-1')`,
	); err != nil {
		t.Fatalf("grant library access: %v", err)
	}

	if _, err := queries.CreateReadingList(t.Context(), sqlc.CreateReadingListParams{
		ID:     "list-1",
		UserID: "user1",
		Name:   "Read next",
	}); err != nil {
		t.Fatalf("create reading list: %v", err)
	}

	imagesetHandler := NewImagesetHandler(queries, db, log, processor, cache, queue, broadcaster, pipeline, recorder)
	libraryHandler := NewLibraryHandler(queries, db, queue, manager, processor, pipeline, log, recorder)
	searchHandler := NewSearchHandler(queries, db, processor, log)
	favoriteHandler := NewFavoriteHandler(queries, log)
	readingListHandler := NewReadingListHandler(queries, db, processor, log)

	r := chi.NewRouter()
	r.Get("/api/libraries/types", libraryHandler.GetLibraryTypes)
	r.Post("/api/admin/libraries", libraryHandler.CreateLibrary)
	r.Get("/api/imagesets", imagesetHandler.GetImagesets)
	r.Get("/api/imagesets/facets", imagesetHandler.GetImagesetFacets)
	r.Get("/api/imagesets/sort-options", imagesetHandler.GetImagesetSortOptions)
	r.Get("/api/imagesets/random", imagesetHandler.GetRandomImageset)
	r.Route("/api/imagesets/{id}", func(r chi.Router) {
		r.Get("/", imagesetHandler.GetImageset)
		r.Delete("/", imagesetHandler.DeleteImageset)
		r.Get("/cover", imagesetHandler.GetImagesetCover)
		r.Put("/cover", imagesetHandler.SetImagesetCover)
		r.Get("/pages/{index}", imagesetHandler.GetImagesetPage)
		r.Get("/pages/{index}/thumbnail", imagesetHandler.GetImagesetPageThumbnail)
		r.Post("/thumbnails", imagesetHandler.GenerateImagesetThumbnails)
		r.Get("/thumbnails/events", imagesetHandler.StreamImagesetThumbnailEvents)
		r.Put("/progress", imagesetHandler.UpdateImagesetProgress)
		r.Delete("/progress", imagesetHandler.DeleteImagesetProgress)
		r.Put("/favorite", imagesetHandler.AddImagesetFavorite)
		r.Delete("/favorite", imagesetHandler.RemoveImagesetFavorite)
		r.Get("/favorite-pages", imagesetHandler.GetImagesetFavoritePageIndices)
		r.Put("/pages/{index}/favorite", imagesetHandler.AddImagesetFavoritePage)
		r.Delete("/pages/{index}/favorite", imagesetHandler.RemoveImagesetFavoritePage)
		r.Put("/rating", imagesetHandler.SetImagesetRating)
		r.Delete("/rating", imagesetHandler.RemoveImagesetRating)
		r.Get("/reading-lists", readingListHandler.GetImagesetReadingLists)
		r.Post("/metadata", imagesetHandler.RefreshImagesetMetadata)
		r.Post("/metadata/{source}", imagesetHandler.RefreshImagesetMetadataFromSource)
	})
	r.Post("/api/reading-lists/{id}/imagesets", readingListHandler.AddImagesetsToReadingList)
	r.Get("/api/search", searchHandler.Search)
	r.Get("/api/favorites/pages", favoriteHandler.GetFavoritePages)

	return imagesetHandlerEnv{
		db:         db,
		queries:    queries,
		router:     r,
		imagesetID: imageset.ID,
		libraryID:  lib.ID,
	}
}

func imagesetHandlerRequest(t *testing.T, h http.Handler, userID string, scope auth.LibraryScope, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()

	ctx := auth.WithUserID(context.Background(), userID)
	ctx = auth.WithLibraryScope(ctx, scope)

	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}

	req := httptest.NewRequestWithContext(ctx, method, target, reader)
	if body != "" {
		req.Header.Set("content-type", "application/json")
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

func decodeJSON[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()

	var value T
	if err := json.Unmarshal(rec.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode %T: %v (body %s)", value, err, rec.Body.String())
	}

	return value
}

//nolint:paralleltest // shares goose migration globals with other tests
func TestImagesetLibraryTypesAndCreate(t *testing.T) {
	env := newImagesetHandlerEnv(t)
	admin := auth.LibraryScope{}

	rec := imagesetHandlerRequest(t, env.router, "user1", admin, http.MethodGet, "/api/libraries/types", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("library types status = %d: %s", rec.Code, rec.Body.String())
	}

	var types []LibraryTypeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &types); err != nil {
		t.Fatalf("decode types: %v", err)
	}

	found := false

	for _, item := range types {
		if item.Type == libraryTypeImageset {
			found = item.Supported
		}
	}

	if !found {
		t.Fatalf("library types = %+v, want supported imageset", types)
	}

	path := t.TempDir()

	rec = imagesetHandlerRequest(t, env.router, "user1", admin, http.MethodPost, "/api/admin/libraries",
		`{"name":"New images","path":"`+path+`","type":"`+libraryTypeImageset+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create library status = %d: %s", rec.Code, rec.Body.String())
	}

	var created LibraryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created library: %v", err)
	}

	if created.Type != libraryTypeImageset {
		t.Fatalf("created type = %q, want imageset", created.Type)
	}
}

//nolint:gocyclo,paralleltest // exercises every imageset endpoint in one migrated fixture
func TestImagesetEndpointsAndScope(t *testing.T) {
	env := newImagesetHandlerEnv(t)
	scope := auth.LibraryScope{IDs: []string{env.libraryID}}

	rec := imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodGet, "/api/imagesets", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", rec.Code, rec.Body.String())
	}

	list := decodeJSON[ImagesetListResponse](t, rec)
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].ID != env.imagesetID {
		t.Fatalf("list = %+v, want only visible imageset", list)
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodGet, "/api/imagesets/is-hidden", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("hidden imageset status = %d, want 404", rec.Code)
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodGet, "/api/imagesets/is1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status = %d: %s", rec.Code, rec.Body.String())
	}

	detail := decodeJSON[ImagesetResponse](t, rec)
	if detail.ID != env.imagesetID || detail.Title != "Gallery" || detail.PageCount != 2 {
		t.Fatalf("detail = %+v", detail)
	}

	for _, target := range []string{
		"/api/imagesets/is1/cover",
		"/api/imagesets/is1/pages/0",
		"/api/imagesets/is1/pages/0/thumbnail",
	} {
		rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodGet, target, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d: %s", target, rec.Code, rec.Body.String())
		}
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodGet, "/api/imagesets/is1/thumbnails/events", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"done":true`) {
		t.Fatalf("SSE status = %d body = %q", rec.Code, rec.Body.String())
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodPut, "/api/imagesets/is1/progress", `{"page":1}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("progress status = %d: %s", rec.Code, rec.Body.String())
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodPut, "/api/imagesets/is1/favorite", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("favorite status = %d: %s", rec.Code, rec.Body.String())
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodPut, "/api/imagesets/is1/rating", `{"rating":4}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("rating status = %d: %s", rec.Code, rec.Body.String())
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodPut, "/api/imagesets/is1/pages/1/favorite", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("favorite page status = %d: %s", rec.Code, rec.Body.String())
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodGet, "/api/imagesets/is1/favorite-pages", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "1") {
		t.Fatalf("favorite pages status = %d body = %s", rec.Code, rec.Body.String())
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodGet, "/api/search?q=Gallery", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"imagesets"`) || !strings.Contains(rec.Body.String(), `"is1"`) {
		t.Fatalf("search status = %d body = %s", rec.Code, rec.Body.String())
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodGet, "/api/favorites/pages?page=1&limit=10", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"imageset_id":"is1"`) {
		t.Fatalf("favorites pages status = %d body = %s", rec.Code, rec.Body.String())
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodPost, "/api/reading-lists/list-1/imagesets", `{"ids":["is1"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("add to reading list status = %d: %s", rec.Code, rec.Body.String())
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodGet, "/api/imagesets/is1/reading-lists", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"contains":true`) {
		t.Fatalf("reading lists status = %d body = %s", rec.Code, rec.Body.String())
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodPost, "/api/imagesets/is1/metadata", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh metadata status = %d: %s", rec.Code, rec.Body.String())
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodPost, "/api/imagesets/is1/metadata/nope", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown metadata source status = %d, want 404", rec.Code)
	}
}

//nolint:paralleltest // shares goose migration globals with other tests
func TestImagesetFacetsRespectLibraryScope(t *testing.T) {
	env := newImagesetHandlerEnv(t)
	scope := auth.LibraryScope{IDs: []string{env.libraryID}}

	if _, err := env.db.ExecContext(t.Context(), `
		UPDATE imageset SET artists = '["Artist B"]', tags = '["Tag B"]' WHERE id = 'is1';
		UPDATE imageset SET artists = '["Hidden Artist"]', tags = '["Hidden Tag"]' WHERE id = 'is-hidden';
	`); err != nil {
		t.Fatalf("seed imageset facets: %v", err)
	}

	rec := imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodGet,
		"/api/imagesets/facets?library_id="+env.libraryID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("facets status = %d: %s", rec.Code, rec.Body.String())
	}

	facets := decodeJSON[ImagesetFacetsResponse](t, rec)
	if !slices.Equal(facets.Artists, []string{"Artist B"}) || !slices.Equal(facets.Tags, []string{"Tag B"}) {
		t.Fatalf("scoped facets = %+v, want only visible library values", facets)
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", scope, http.MethodGet,
		"/api/imagesets/facets?library_id=lib-2", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unauthorized library facets status = %d, want 404", rec.Code)
	}

	rec = imagesetHandlerRequest(t, env.router, "user1", auth.LibraryScope{}, http.MethodGet,
		"/api/imagesets/facets", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin facets status = %d: %s", rec.Code, rec.Body.String())
	}

	facets = decodeJSON[ImagesetFacetsResponse](t, rec)
	if !slices.Equal(facets.Artists, []string{"Artist B", "Hidden Artist"}) ||
		!slices.Equal(facets.Tags, []string{"Hidden Tag", "Tag B"}) {
		t.Fatalf("admin facets = %+v, want both libraries sorted", facets)
	}
}
