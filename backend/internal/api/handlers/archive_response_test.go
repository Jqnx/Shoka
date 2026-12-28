package handlers

import (
	"Shoka/internal/database/sqlc"
	"Shoka/internal/image"
	"archive/zip"
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeCBZFixture(t *testing.T, path string) {
	t.Helper()

	var buf bytes.Buffer

	zw := zip.NewWriter(&buf)

	w, err := zw.Create("001.png")
	if err != nil {
		t.Fatalf("create zip entry: %v", err)
	}

	if _, err := w.Write([]byte("page")); err != nil {
		t.Fatalf("write zip entry: %v", err)
	}

	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}

	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write cbz fixture: %v", err)
	}
}

func TestBuildArchiveResponseMetadataWritable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	pdfPath := filepath.Join(dir, "sample.pdf")
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.4\n"), 0o600); err != nil {
		t.Fatalf("write pdf fixture: %v", err)
	}

	cbzPath := filepath.Join(dir, "sample.cbz")
	writeCBZFixture(t, cbzPath)

	loosePath := filepath.Join(dir, "loose")
	if err := os.MkdirAll(loosePath, 0o750); err != nil {
		t.Fatalf("create loose fixture dir: %v", err)
	}

	if err := os.WriteFile(filepath.Join(loosePath, "001.png"), []byte("page"), 0o600); err != nil {
		t.Fatalf("write loose fixture image: %v", err)
	}

	processor := image.NewProcessor(t.TempDir(), slog.New(slog.DiscardHandler))

	pdfResp := buildArchiveResponse(processor, sqlc.Archive{ID: "pdfarchive", FilePath: pdfPath}, nil, nil, false, nil)
	if pdfResp.MetadataWritable == nil {
		t.Fatal("PDF archive response omitted metadata_writable")
	}

	if *pdfResp.MetadataWritable {
		t.Fatal("PDF archive reported metadata writable")
	}

	cbzResp := buildArchiveResponse(processor, sqlc.Archive{ID: "cbzarchive", FilePath: cbzPath}, nil, nil, false, nil)
	if cbzResp.MetadataWritable == nil {
		t.Fatal("CBZ archive response omitted metadata_writable")
	}

	if !*cbzResp.MetadataWritable {
		t.Fatal("CBZ archive reported metadata not writable")
	}

	looseResp := buildArchiveResponse(processor, sqlc.Archive{ID: "loosearchive", FilePath: loosePath}, nil, nil, false, nil)
	if looseResp.MetadataWritable == nil {
		t.Fatal("loose folder response omitted metadata_writable")
	}

	if !*looseResp.MetadataWritable {
		t.Fatal("loose folder reported metadata not writable")
	}

	empty, err := json.Marshal(ArchiveResponse{})
	if err != nil {
		t.Fatalf("marshal empty response: %v", err)
	}

	if strings.Contains(string(empty), "metadata_writable") {
		t.Fatalf("empty response included metadata_writable: %s", empty)
	}
}
