package library

import (
	"Shoka/internal/config"
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/image"
	"archive/zip"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const (
	imagesetTestPage    = "001.png"
	imagesetTestContent = "image"
)

type recordingJobQueue struct {
	types    []string
	payloads []any
}

func (q *recordingJobQueue) Enqueue(_ context.Context, jobType string, payload any) error {
	q.types = append(q.types, jobType)
	q.payloads = append(q.payloads, payload)

	return nil
}

func (q *recordingJobQueue) EnqueueOnce(ctx context.Context, jobType string, payload any) error {
	return q.Enqueue(ctx, jobType, payload)
}

func writeImagesetZip(t *testing.T, path string, files map[string]string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}

	//nolint:gosec // path is a test temp-file path
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create zip %s: %v", path, err)
	}

	zw := zip.NewWriter(f)

	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip member %s: %v", name, err)
		}

		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write zip member %s: %v", name, err)
		}
	}

	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}

	if err := f.Close(); err != nil {
		t.Fatalf("close zip %s: %v", path, err)
	}
}

//nolint:funlen,gocyclo,paralleltest // Shared goose migration globals; exercises scan, rescan and removal.
func TestImagesetScannerScansLooseFoldersAndImageArchives(t *testing.T) {
	root := t.TempDir()
	cacheDir := t.TempDir()

	writeScannerTestFile(t, root, "set/a.jpg", "one")
	writeScannerTestFile(t, root, "set/sub/b.png", "two")
	writeImagesetZip(t, filepath.Join(root, "gallery.zip"), map[string]string{imagesetTestPage: imagesetTestContent})
	writeImagesetZip(t, filepath.Join(root, "sub", "other.zip"), map[string]string{imagesetTestPage: imagesetTestContent})
	writeImagesetZip(t, filepath.Join(root, "textonly.zip"), map[string]string{"notes.txt": "not an image"})
	writeScannerTestFile(t, root, "book.pdf", "%PDF-1.4")

	db, err := database.OpenPath(filepath.Join(t.TempDir(), "shoka.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.ExecContext(t.Context(), `CREATE TABLE user (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatalf("create user table: %v", err)
	}

	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate database: %v", err)
	}

	queries := sqlc.New(db)

	lib, err := queries.CreateLibrary(t.Context(), sqlc.CreateLibraryParams{
		ID:   "imageset-lib",
		Name: "Image sets",
		Path: root,
		Type: "imageset",
	})
	if err != nil {
		t.Fatalf("create library: %v", err)
	}

	queue := &recordingJobQueue{}
	scanner := NewImagesetScanner(
		&config.Config{Cache: config.CacheConfig{Dir: cacheDir}},
		queries,
		db,
		queue,
		slog.New(slog.DiscardHandler),
	)

	found := make(map[string]scannedImageset)
	if err := scanner.walk(root, found, make(map[string]struct{})); err != nil {
		t.Fatalf("walk: %v", err)
	}

	if _, ok := found[filepath.Join(root, "book.pdf")]; ok {
		t.Fatal("walk included book.pdf; PDFs must be excluded before opening")
	}

	if err := scanner.Scan(t.Context(), lib); err != nil {
		t.Fatalf("scan: %v", err)
	}

	set, err := queries.GetImagesetByFilePath(t.Context(), filepath.Join(root, "set"))
	if err != nil {
		t.Fatalf("get loose folder imageset: %v", err)
	}

	if set.Title != "set" || set.PageCount != 2 {
		t.Fatalf("loose folder = title %q pages %d, want set/2", set.Title, set.PageCount)
	}

	gallery, err := queries.GetImagesetByFilePath(t.Context(), filepath.Join(root, "gallery.zip"))
	if err != nil {
		t.Fatalf("get gallery zip imageset: %v", err)
	}

	if gallery.Title != "gallery" || gallery.PageCount != 1 {
		t.Fatalf("gallery zip = title %q pages %d, want gallery/1", gallery.Title, gallery.PageCount)
	}

	nested, err := queries.GetImagesetByFilePath(t.Context(), filepath.Join(root, "sub", "other.zip"))
	if err != nil {
		t.Fatalf("get nested zip imageset: %v", err)
	}

	if nested.Title != "other" || nested.PageCount != 1 {
		t.Fatalf("nested zip = title %q pages %d, want other/1", nested.Title, nested.PageCount)
	}

	for _, path := range []string{
		filepath.Join(root, "textonly.zip"),
		filepath.Join(root, "book.pdf"),
	} {
		if _, err := queries.GetImagesetByFilePath(t.Context(), path); err == nil {
			t.Errorf("unexpected imageset row for %s", path)
		}
	}

	ids, err := queries.ListImagesetIDsByLibrary(t.Context(), lib.ID)
	if err != nil {
		t.Fatalf("list imageset ids: %v", err)
	}

	if len(ids) != 3 {
		t.Fatalf("imageset count = %d, want 3", len(ids))
	}

	wantJobs := []string{
		"imageset_cover", "imageset_metadata",
		"imageset_cover", "imageset_metadata",
		"imageset_cover", "imageset_metadata",
	}

	slices.Sort(queue.types)
	slices.Sort(wantJobs)

	if !slices.Equal(queue.types, wantJobs) {
		t.Fatalf("enqueued jobs = %v, want %v", queue.types, wantJobs)
	}

	// An unchanged rescan reconciles without enqueuing new work.
	if err := scanner.Scan(t.Context(), lib); err != nil {
		t.Fatalf("unchanged rescan: %v", err)
	}

	if len(queue.types) != len(wantJobs) {
		t.Fatalf("unchanged rescan enqueued %d jobs, want %d", len(queue.types), len(wantJobs))
	}

	// Rescan after adding a page to the loose folder.
	writeScannerTestFile(t, root, "set/c.webp", "three")

	if err := scanner.Scan(t.Context(), lib); err != nil {
		t.Fatalf("rescan: %v", err)
	}

	set, err = queries.GetImagesetByFilePath(t.Context(), filepath.Join(root, "set"))
	if err != nil {
		t.Fatalf("get loose folder imageset after rescan: %v", err)
	}

	if set.PageCount != 3 {
		t.Fatalf("page_count after rescan = %d, want 3", set.PageCount)
	}

	// Plant a cache dir and remove the loose folder; rescan evicts both row and cache.
	cachePath := filepath.Join(cacheDir, image.ImagesetCacheKey(set.ID))
	if err := os.MkdirAll(cachePath, 0o750); err != nil {
		t.Fatalf("plant cache dir: %v", err)
	}

	if err := os.RemoveAll(filepath.Join(root, "set")); err != nil {
		t.Fatalf("remove loose folder: %v", err)
	}

	if err := scanner.Scan(t.Context(), lib); err != nil {
		t.Fatalf("scan after removal: %v", err)
	}

	if _, err := queries.GetImagesetByFilePath(t.Context(), filepath.Join(root, "set")); err == nil {
		t.Fatal("removed loose folder still has an imageset row")
	}

	if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
		t.Errorf("cache dir after removal: err = %v, want not exist", err)
	}
}

//nolint:paralleltest // shares goose migration globals with other tests
func TestImagesetScannerHandlesHiddenPaths(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".hidden-library")
	if err := os.MkdirAll(root, 0o750); err != nil {
		t.Fatalf("mkdir hidden root: %v", err)
	}

	writeImagesetZip(t, filepath.Join(root, "visible.cbz"), map[string]string{imagesetTestPage: imagesetTestContent})
	writeImagesetZip(t, filepath.Join(root, ".backup.cbz"), map[string]string{imagesetTestPage: imagesetTestContent})
	writeImagesetZip(t, filepath.Join(root, ".hidden", "nested.cbz"), map[string]string{imagesetTestPage: imagesetTestContent})

	db, err := database.OpenPath(filepath.Join(t.TempDir(), "shoka.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.ExecContext(t.Context(), `CREATE TABLE user (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatalf("create user table: %v", err)
	}

	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate database: %v", err)
	}

	queries := sqlc.New(db)

	lib, err := queries.CreateLibrary(t.Context(), sqlc.CreateLibraryParams{
		ID:   "hidden-lib",
		Name: "Hidden",
		Path: root,
		Type: "imageset",
	})
	if err != nil {
		t.Fatalf("create library: %v", err)
	}

	scanner := NewImagesetScanner(
		&config.Config{Cache: config.CacheConfig{Dir: t.TempDir()}},
		queries,
		db,
		&recordingJobQueue{},
		slog.New(slog.DiscardHandler),
	)
	if err := scanner.Scan(t.Context(), lib); err != nil {
		t.Fatalf("scan hidden library: %v", err)
	}

	if _, err := queries.GetImagesetByFilePath(t.Context(), filepath.Join(root, "visible.cbz")); err != nil {
		t.Fatalf("visible archive in hidden root was not scanned: %v", err)
	}

	ids, err := queries.ListImagesetIDsByLibrary(t.Context(), lib.ID)
	if err != nil {
		t.Fatalf("list imageset ids: %v", err)
	}

	if len(ids) != 1 {
		t.Fatalf("imagesets = %d, want only visible archive", len(ids))
	}
}

//nolint:paralleltest // shares goose migration globals with other tests
func TestImagesetScannerPreservesRowWhenNestedDirectoryUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}

	root := t.TempDir()
	nested := filepath.Join(root, "series")
	writeImagesetZip(t, filepath.Join(nested, "pack.zip"), map[string]string{imagesetTestPage: imagesetTestContent})

	db, err := database.OpenPath(filepath.Join(t.TempDir(), "shoka.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.ExecContext(t.Context(), `CREATE TABLE user (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatalf("create user table: %v", err)
	}

	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate database: %v", err)
	}

	queries := sqlc.New(db)

	lib, err := queries.CreateLibrary(t.Context(), sqlc.CreateLibraryParams{
		ID:   "partial-lib",
		Name: "Partial",
		Path: root,
		Type: "imageset",
	})
	if err != nil {
		t.Fatalf("create library: %v", err)
	}

	scanner := NewImagesetScanner(
		&config.Config{Cache: config.CacheConfig{Dir: t.TempDir()}},
		queries,
		db,
		&recordingJobQueue{},
		slog.New(slog.DiscardHandler),
	)
	if err := scanner.Scan(t.Context(), lib); err != nil {
		t.Fatalf("initial scan: %v", err)
	}

	path := filepath.Join(nested, "pack.zip")

	row, err := queries.GetImagesetByFilePath(t.Context(), path)
	if err != nil {
		t.Fatalf("initial imageset row: %v", err)
	}

	info, err := os.Stat(nested)
	if err != nil {
		t.Fatalf("stat nested dir: %v", err)
	}

	if err := os.Chmod(nested, 0); err != nil {
		t.Fatalf("chmod nested dir: %v", err)
	}

	t.Cleanup(func() { _ = os.Chmod(nested, info.Mode().Perm()) })

	if err := scanner.Scan(t.Context(), lib); err != nil {
		t.Fatalf("scan with unreadable nested dir: %v", err)
	}

	preserved, err := queries.GetImagesetByFilePath(t.Context(), path)
	if err != nil {
		t.Fatalf("row was removed after partial walk: %v", err)
	}

	if preserved.ID != row.ID {
		t.Fatalf("imageset id changed from %q to %q", row.ID, preserved.ID)
	}
}

func TestPathCoveredBySkipped(t *testing.T) {
	t.Parallel()

	skipped := map[string]struct{}{"/root/broken": {}}
	if !pathCoveredBySkipped(skipped, "/root/broken/child/set.zip") {
		t.Error("descendant of skipped directory was not covered")
	}

	if pathCoveredBySkipped(skipped, "/root/broken-sibling/set.zip") {
		t.Error("sibling with shared prefix was incorrectly skipped")
	}
}
