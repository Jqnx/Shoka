package library

import (
	"Shoka/internal/config"
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

type noopJobQueue struct{}

func (noopJobQueue) Enqueue(context.Context, string, any) error {
	return nil
}

func (noopJobQueue) EnqueueOnce(context.Context, string, any) error {
	return nil
}

func writeScannerTestFile(t *testing.T, root, rel, content string) string {
	t.Helper()

	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir for %s: %v", rel, err)
	}

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}

	return path
}

func TestArchiveScannerWalkIncludesPDF(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	pdfPath := filepath.Join(dir, "book.pdf")

	if err := os.WriteFile(pdfPath, []byte("%PDF-1.4"), 0o600); err != nil {
		t.Fatalf("write pdf: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignore"), 0o600); err != nil {
		t.Fatalf("write txt: %v", err)
	}

	s := &ArchiveScanner{log: slog.New(slog.DiscardHandler)}
	found := make(map[string]scannedArchive)

	if err := s.walk(context.Background(), dir, found); err != nil {
		t.Fatalf("walk: %v", err)
	}

	if len(found) != 1 {
		t.Fatalf("found %d files, want 1", len(found))
	}

	if _, ok := found[pdfPath]; !ok {
		t.Fatalf("walk did not include %s", pdfPath)
	}
}

func TestArchiveScannerScanLooseFoldersTopLevel(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	series := filepath.Join(root, "series")
	writeScannerTestFile(t, root, "series/vol1/001.jpg", "first")
	writeScannerTestFile(t, root, "series/vol2/002.png", "second")
	writeScannerTestFile(t, root, "series/vol2/pack.cbz", "nested archive")
	writeScannerTestFile(t, root, "root.jpg", "direct root image")
	writeScannerTestFile(t, root, ".hidden/003.jpg", "hidden folder")
	writeScannerTestFile(t, root, "empty/readme.txt", "no images")

	s := &ArchiveScanner{log: slog.New(slog.DiscardHandler)}

	found, skipped, err := s.scanLooseFolders(root)
	if err != nil {
		t.Fatalf("scan loose folders: %v", err)
	}

	if len(skipped) != 0 {
		t.Fatalf("skipped = %v, want none", skipped)
	}

	if _, _, err := s.scanLooseFolders(filepath.Join(root, "missing")); err == nil {
		t.Fatal("missing library root succeeded, want error")
	}

	if len(found) != 1 {
		t.Fatalf("found %d loose folders, want 1: %v", len(found), found)
	}

	entry, ok := found[series]
	if !ok {
		t.Fatalf("loose folders did not include %s", series)
	}

	if !entry.isDir || entry.fingerprint.Size != int64(len("first")+len("second")) || entry.fingerprint.ModTime.IsZero() {
		t.Fatalf("series entry = %+v, want dir with summed size and mod time", entry)
	}

	archives := make(map[string]scannedArchive)
	if err := s.walk(context.Background(), root, archives); err != nil {
		t.Fatalf("walk: %v", err)
	}

	if _, ok := archives[filepath.Join(series, "vol2", "pack.cbz")]; !ok {
		t.Fatal("walk did not find nested archive inside loose folder")
	}
}

//nolint:gocyclo,paralleltest // Shared goose migration globals; exercises indexing and rescan updates.
func TestArchiveScannerScansLooseFolder(t *testing.T) {
	root := t.TempDir()
	workDir := filepath.Join(root, "work.v1")
	writeScannerTestFile(t, root, "work.v1/001.jpg", "one")
	writeScannerTestFile(t, root, "work.v1/sub/002.png", "two")

	dbPath := filepath.Join(t.TempDir(), "shoka.db")

	db, err := database.OpenPath(dbPath)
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
		ID:   "loose-lib",
		Name: "Loose",
		Path: root,
		Type: "doujinshi",
	})
	if err != nil {
		t.Fatalf("create library: %v", err)
	}

	s := NewArchiveScanner(
		&config.Config{Cache: config.CacheConfig{Dir: t.TempDir()}},
		queries,
		db,
		noopJobQueue{},
		slog.New(slog.DiscardHandler),
	)

	if err := s.Scan(t.Context(), lib); err != nil {
		t.Fatalf("scan: %v", err)
	}

	arch, err := queries.GetArchiveByFilePath(t.Context(), workDir)
	if err != nil {
		t.Fatalf("get archive after first scan: %v", err)
	}

	if arch.Title != "work.v1" {
		t.Fatalf("title = %q, want work.v1", arch.Title)
	}

	if arch.PageCount != 2 || arch.FileSize != int64(len("one")+len("two")) {
		t.Fatalf("archive = pages %d size %d, want pages 2 size 6", arch.PageCount, arch.FileSize)
	}

	writeScannerTestFile(t, root, "work.v1/003.webp", "three")

	if err := s.Scan(t.Context(), lib); err != nil {
		t.Fatalf("rescan: %v", err)
	}

	arch, err = queries.GetArchiveByFilePath(t.Context(), workDir)
	if err != nil {
		t.Fatalf("get archive after rescan: %v", err)
	}

	if arch.PageCount != 3 || arch.FileSize != int64(len("one")+len("two")+len("three")) {
		t.Fatalf("archive after rescan = pages %d size %d, want pages 3 size 11", arch.PageCount, arch.FileSize)
	}
}
