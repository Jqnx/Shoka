package jobs

import (
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/events"
	"Shoka/internal/image"
	"Shoka/internal/metadata"
	"bytes"
	"context"
	"database/sql"
	stdimage "image"
	"image/color"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/webp"
)

type staticMetadataSource struct {
	result *metadata.Result
}

type staticRemoteMetadataSource struct {
	result *metadata.Result
}

func (s staticRemoteMetadataSource) Name() string  { return "remote-test" }
func (s staticRemoteMetadataSource) Priority() int { return 2 }
func (s staticRemoteMetadataSource) IsLocal() bool { return false }
func (s staticRemoteMetadataSource) Fetch(context.Context, metadata.Input) (*metadata.Result, error) {
	return s.result, nil
}

func (s staticMetadataSource) Name() string  { return "test" }
func (s staticMetadataSource) Priority() int { return 1 }
func (s staticMetadataSource) IsLocal() bool { return true }
func (s staticMetadataSource) Fetch(context.Context, metadata.Input) (*metadata.Result, error) {
	return s.result, nil
}

func imagesetThumbWidth(t *testing.T, path string) int {
	t.Helper()

	//nolint:gosec // path is a test temp-file thumbnail
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open thumbnail %q: %v", path, err)
	}
	defer func() { _ = file.Close() }()

	cfg, err := webp.DecodeConfig(file)
	if err != nil {
		t.Fatalf("decode thumbnail config %q: %v", path, err)
	}

	return cfg.Width
}

type imagesetJobFixture struct {
	db        *sql.DB
	queries   *sqlc.Queries
	processor *image.Processor
	imageset  sqlc.Imageset
	folder    string
	cacheDir  string
}

func newImagesetJobFixture(t *testing.T, libraryID string) imagesetJobFixture {
	t.Helper()

	db, err := database.OpenPath(filepath.Join(t.TempDir(), database.DatabaseFile))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })

	if _, err := db.ExecContext(t.Context(), `CREATE TABLE user (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatalf("create user table: %v", err)
	}

	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate database: %v", err)
	}

	queries := sqlc.New(db)

	lib, err := queries.CreateLibrary(t.Context(), sqlc.CreateLibraryParams{
		ID:   libraryID,
		Name: "Image sets",
		Path: t.TempDir(),
		Type: "imageset",
	})
	if err != nil {
		t.Fatalf("create library: %v", err)
	}

	folder := t.TempDir()

	for index, name := range []string{"001.png", "002.png"} {
		img := stdimage.NewRGBA(stdimage.Rect(0, 0, 64+index*16, 48))

		blue := byte(0x40)
		if index == 1 {
			blue = 0x80
		}

		for x := range 64 + index*16 {
			for y := range 48 {
				img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: blue, A: 0xff})
			}
		}

		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatalf("encode image: %v", err)
		}

		if err := os.WriteFile(filepath.Join(folder, name), buf.Bytes(), 0o600); err != nil {
			t.Fatalf("write image: %v", err)
		}
	}

	imageset, err := queries.CreateImageset(t.Context(), sqlc.CreateImagesetParams{
		ID:        "is1",
		LibraryID: lib.ID,
		Title:     "Set",
		FilePath:  folder,
		FileSize:  1,
		ModTime:   time.Now(),
		PageCount: 2,
	})
	if err != nil {
		t.Fatalf("create imageset: %v", err)
	}

	cacheDir := t.TempDir()

	return imagesetJobFixture{
		db:        db,
		queries:   queries,
		processor: image.NewProcessor(cacheDir, slog.New(slog.DiscardHandler)),
		imageset:  imageset,
		folder:    folder,
		cacheDir:  cacheDir,
	}
}

//nolint:paralleltest // shares goose migration globals with other tests
func TestImagesetCoverJobUsesChosenPage(t *testing.T) {
	fx := newImagesetJobFixture(t, "lib-cover")
	handler := NewImagesetCoverHandler(fx.processor, fx.queries, slog.New(slog.DiscardHandler))
	key := image.ImagesetCacheKey(fx.imageset.ID)

	if err := handler(t.Context(), newJob(t, JobTypeImagesetCover, ImagesetCoverPayload{
		ImagesetID: fx.imageset.ID,
		FilePath:   fx.folder,
		PageIndex:  1,
	})); err != nil {
		t.Fatalf("cover handler: %v", err)
	}

	path := fx.processor.ThumbPath(key, 1)
	if path == "" {
		t.Fatal("chosen cover thumbnail was not generated")
	}

	if !strings.HasSuffix(path, filepath.Join("imageset-"+fx.imageset.ID, "thumbs", "002.webp")) {
		t.Fatalf("cover path = %q, want imageset-<id>/thumbs/002.webp", path)
	}

	if width := imagesetThumbWidth(t, path); width != 80 {
		t.Fatalf("chosen cover width = %d, want page 2 width 80", width)
	}

	if err := handler(t.Context(), newJob(t, JobTypeImagesetCover, ImagesetCoverPayload{
		ImagesetID: fx.imageset.ID,
		FilePath:   fx.folder,
		PageIndex:  99,
	})); err != nil {
		t.Fatalf("out-of-range cover handler: %v", err)
	}

	fallback := fx.processor.ThumbPath(key, 0)
	if fallback == "" || !strings.HasSuffix(fallback, filepath.Join("imageset-"+fx.imageset.ID, "thumbs", "001.webp")) {
		t.Fatalf("fallback cover path = %q, want imageset-<id>/thumbs/001.webp", fallback)
	}

	if width := imagesetThumbWidth(t, fallback); width != 64 {
		t.Fatalf("fallback cover width = %d, want page 1 width 64", width)
	}
}

//nolint:paralleltest // shares goose migration globals with other tests
func TestImagesetThumbnailJobPublishesReadyEvents(t *testing.T) {
	fx := newImagesetJobFixture(t, "lib-thumbs")
	broadcaster := events.NewThumbnailBroadcaster()
	key := image.ImagesetCacheKey(fx.imageset.ID)
	ch, cancel := broadcaster.Subscribe(key)

	defer cancel()

	handler := NewImagesetThumbnailHandler(fx.processor, broadcaster, fx.queries, slog.New(slog.DiscardHandler))
	if err := handler(t.Context(), newJob(t, JobTypeImagesetThumbnail, ImagesetThumbnailPayload{
		ImagesetID: fx.imageset.ID,
		FilePath:   fx.folder,
	})); err != nil {
		t.Fatalf("thumbnail handler: %v", err)
	}

	var indexes []int

	for {
		event, ok := <-ch
		if !ok {
			t.Fatal("broadcaster closed before done")
		}

		if event.Done {
			if event.Error != "" {
				t.Fatalf("done event error = %q", event.Error)
			}

			break
		}

		indexes = append(indexes, event.Index)
	}

	if len(indexes) != 2 || indexes[0] != 0 || indexes[1] != 1 {
		t.Fatalf("ready indexes = %v, want [0 1]", indexes)
	}

	if !fx.processor.ThumbsReady(key, 2) {
		t.Fatal("ThumbsReady is false after thumbnail job")
	}

	for index := range 2 {
		if path := fx.processor.ThumbPath(key, index); path == "" {
			t.Fatalf("thumbnail %d missing", index)
		}
	}
}

//nolint:paralleltest // shares goose migration globals with other tests
func TestImagesetMetadataJobAppliesPipelineResult(t *testing.T) {
	fx := newImagesetJobFixture(t, "lib-meta")

	if _, err := fx.db.ExecContext(t.Context(),
		`INSERT INTO library_source (library_id, source, enabled) VALUES (?, 'test', 1)`,
		fx.imageset.LibraryID,
	); err != nil {
		t.Fatalf("seed library source: %v", err)
	}

	log := slog.New(slog.DiscardHandler)
	pipeline := metadata.NewPipeline(log, fx.queries, staticMetadataSource{result: &metadata.Result{
		Title:   new("Fetched"),
		Artists: []string{"Artist"},
		Tags:    []string{"Tag"},
		URLs:    []string{"https://nhentai.net/g/1"},
	}})

	handler := NewImagesetMetadataHandler(pipeline, fx.queries, fx.db, nil, log)
	if err := handler(t.Context(), newJob(t, JobTypeImagesetMetadata, ImagesetMetadataPayload{
		ImagesetID: fx.imageset.ID,
		Source:     "test",
	})); err != nil {
		t.Fatalf("metadata handler: %v", err)
	}

	updated, err := fx.queries.GetImagesetByID(t.Context(), fx.imageset.ID)
	if err != nil {
		t.Fatalf("get updated imageset: %v", err)
	}

	if updated.Title != "Fetched" || updated.PageCount != 2 {
		t.Fatalf("updated rows = title %q pages %d, want Fetched/2", updated.Title, updated.PageCount)
	}

	if updated.Artists != `["Artist"]` || updated.Tags != `["tag"]` || !strings.Contains(updated.Urls, "nhentai.net/g/1") {
		t.Fatalf("updated metadata = artists %q tags %q urls %q", updated.Artists, updated.Tags, updated.Urls)
	}
}

//nolint:paralleltest // shares goose migration globals with other tests
func TestImagesetMetadataJobChainsRemote(t *testing.T) {
	fx := newImagesetJobFixture(t, "lib-meta-chain")

	if _, err := fx.db.ExecContext(t.Context(),
		`INSERT INTO library_source (library_id, source, enabled) VALUES (?, 'test', 1), (?, 'remote-test', 1)`,
		fx.imageset.LibraryID,
		fx.imageset.LibraryID,
	); err != nil {
		t.Fatalf("seed library sources: %v", err)
	}

	log := slog.New(slog.DiscardHandler)
	queue := NewQueue(fx.queries, log)
	pipeline := metadata.NewPipeline(
		log,
		fx.queries,
		staticMetadataSource{result: &metadata.Result{
			Title: new("Local"),
			Tags:  []string{"Local"},
		}},
		staticRemoteMetadataSource{result: &metadata.Result{
			Summary:   new("Remote Summary"),
			Artists:   []string{"Remote Artist"},
			PageCount: new(int64(99)),
		}},
	)
	payload := ImagesetMetadataPayload{ImagesetID: fx.imageset.ID}

	if err := NewImagesetMetadataHandler(pipeline, fx.queries, fx.db, queue, log)(
		t.Context(),
		newJob(t, JobTypeImagesetMetadata, payload),
	); err != nil {
		t.Fatalf("local metadata handler: %v", err)
	}

	pending, err := queue.HasPendingJob(t.Context(), JobTypeImagesetMetadataRemote, payload)
	if err != nil {
		t.Fatalf("check remote metadata job: %v", err)
	}

	if !pending {
		t.Fatal("local metadata handler did not enqueue a remote metadata job")
	}

	if err := NewRemoteImagesetMetadataHandler(pipeline, fx.queries, fx.db, log)(
		t.Context(),
		newJob(t, JobTypeImagesetMetadataRemote, payload),
	); err != nil {
		t.Fatalf("remote metadata handler: %v", err)
	}

	updated, err := fx.queries.GetImagesetByID(t.Context(), fx.imageset.ID)
	if err != nil {
		t.Fatalf("get updated imageset: %v", err)
	}

	if updated.Title != "Local" || updated.Tags != `["local"]` ||
		updated.Summary == nil || *updated.Summary != "Remote Summary" ||
		updated.Artists != `["Remote Artist"]` || updated.PageCount != 2 {
		t.Fatalf("chained metadata = title %q tags %q summary %v artists %q pages %d",
			updated.Title, updated.Tags, updated.Summary, updated.Artists, updated.PageCount)
	}
}

//nolint:paralleltest // shares goose migration globals with other tests
func TestImagesetJobsSkipDeletedImageset(t *testing.T) {
	fx := newImagesetJobFixture(t, "lib-gone")
	log := slog.New(slog.DiscardHandler)
	pipeline := metadata.NewPipeline(log, fx.queries)
	goneID := "gone-imageset"
	goneCacheDir := filepath.Join(fx.cacheDir, image.ImagesetCacheKey(goneID))
	plantGoneCache := func() {
		t.Helper()

		if err := os.MkdirAll(filepath.Join(goneCacheDir, "thumbs"), 0o750); err != nil {
			t.Fatalf("plant gone cache dir: %v", err)
		}
	}

	job := newJob(t, JobTypeImagesetMetadata, ImagesetMetadataPayload{ImagesetID: goneID})

	if err := NewImagesetMetadataHandler(pipeline, fx.queries, fx.db, nil, log)(t.Context(), job); err != nil {
		t.Fatalf("local metadata handler: %v", err)
	}

	remoteJob := newJob(t, JobTypeImagesetMetadataRemote, ImagesetMetadataPayload{ImagesetID: goneID})
	if err := NewRemoteImagesetMetadataHandler(pipeline, fx.queries, fx.db, log)(t.Context(), remoteJob); err != nil {
		t.Fatalf("remote metadata handler: %v", err)
	}

	plantGoneCache()

	coverJob := newJob(t, JobTypeImagesetCover, ImagesetCoverPayload{ImagesetID: goneID, FilePath: missingFile})
	if err := NewImagesetCoverHandler(fx.processor, fx.queries, log)(t.Context(), coverJob); err != nil {
		t.Fatalf("cover handler: %v", err)
	}

	if _, err := os.Stat(goneCacheDir); !os.IsNotExist(err) {
		t.Fatalf("cover handler left gone imageset cache dir: err=%v", err)
	}

	plantGoneCache()

	broadcaster := events.NewThumbnailBroadcaster()

	thumbJob := newJob(t, JobTypeImagesetThumbnail, ImagesetThumbnailPayload{ImagesetID: goneID, FilePath: missingFile})
	if err := NewImagesetThumbnailHandler(fx.processor, broadcaster, fx.queries, log)(t.Context(), thumbJob); err != nil {
		t.Fatalf("thumbnail handler: %v", err)
	}

	if _, err := os.Stat(goneCacheDir); !os.IsNotExist(err) {
		t.Fatalf("thumbnail handler left gone imageset cache dir: err=%v", err)
	}
}
