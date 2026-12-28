package library

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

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
	found := make(map[string]fs.FileInfo)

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
