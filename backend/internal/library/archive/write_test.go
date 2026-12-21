package archive

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFixtureFiles(t *testing.T, files []fixtureFile) string {
	t.Helper()

	stage := t.TempDir()

	for _, file := range files {
		full := filepath.Join(stage, filepath.FromSlash(file.name))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatalf("create fixture directory: %v", err)
		}

		if err := os.WriteFile(full, []byte(file.content), 0o600); err != nil {
			t.Fatalf("write fixture file: %v", err)
		}
	}

	return stage
}

const (
	comicInfoName       = "ComicInfo.xml"
	dotComicInfoName    = "./ComicInfo.xml"
	nestedComicInfoName = "sub/ComicInfo.xml"
	fixturePageName     = "001.png"
	fixturePageContent  = "page"
	nestedComicInfoText = "nested"
	fixtureNoteName     = "readme.txt"
	fixtureNoteContent  = "note"
	fixtureMetadataOld  = "old"
	fixtureMetadataNew  = "<ComicInfo><Title>New</Title></ComicInfo>"
)

func assertArchiveEntries(t *testing.T, a Archive, newData []byte) {
	t.Helper()

	want := []struct {
		name    string
		content string
	}{
		{name: comicInfoName, content: string(newData)},
		{name: nestedComicInfoName, content: nestedComicInfoText},
		{name: fixturePageName, content: fixturePageContent},
		{name: fixtureNoteName, content: fixtureNoteContent},
	}

	for _, entry := range want {
		got, err := a.ReadFile(entry.name)
		if err != nil {
			t.Fatalf("read %s: %v", entry.name, err)
		}

		if string(got) != entry.content {
			t.Errorf("entry %s = %q, want %q", entry.name, got, entry.content)
		}
	}

	pages, err := a.Pages()
	if err != nil {
		t.Fatalf("list pages: %v", err)
	}

	if len(pages) != 1 || pages[0].Filename != fixturePageName {
		t.Fatalf("pages = %+v, want one page %s", pages, fixturePageName)
	}

	rc, err := a.Extract(pages[0])
	if err != nil {
		t.Fatalf("extract page: %v", err)
	}

	data, err := io.ReadAll(rc)
	_ = rc.Close()

	if err != nil {
		t.Fatalf("read page: %v", err)
	}

	if string(data) != fixturePageContent {
		t.Fatalf("page data = %q, want %q", data, fixturePageContent)
	}
}

func assertSingleArchiveFile(t *testing.T, dir, want string) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read archive directory: %v", err)
	}

	if len(entries) != 1 || entries[0].Name() != want {
		t.Fatalf("archive directory contains unexpected files: %v", entries)
	}
}

func TestValidateArchiveEntries(t *testing.T) {
	t.Parallel()

	original := []archiveEntry{
		{name: fixturePageName, size: 4},
		{name: nestedComicInfoName, size: 6},
		{name: comicInfoName, size: 3},
	}

	data := []byte("new")

	tests := []struct {
		name     string
		updated  []archiveEntry
		metadata [][]byte
		wantErr  bool
	}{
		{
			name: "valid with reordered entries",
			updated: []archiveEntry{
				{name: nestedComicInfoName, size: 6},
				{name: comicInfoName, size: 3},
				{name: fixturePageName, size: 4},
			},
			metadata: [][]byte{data},
		},
		{
			name: "missing original page",
			updated: []archiveEntry{
				{name: nestedComicInfoName, size: 6},
				{name: comicInfoName, size: 3},
			},
			metadata: [][]byte{data},
			wantErr:  true,
		},
		{
			name: "changed original entry size",
			updated: []archiveEntry{
				{name: fixturePageName, size: 5},
				{name: nestedComicInfoName, size: 6},
				{name: comicInfoName, size: 3},
			},
			metadata: [][]byte{data},
			wantErr:  true,
		},
		{
			name: "metadata only nested",
			updated: []archiveEntry{
				{name: fixturePageName, size: 4},
				{name: nestedComicInfoName, size: 6},
			},
			wantErr: true,
		},
		{
			name: "wrong metadata bytes",
			updated: []archiveEntry{
				{name: fixturePageName, size: 4},
				{name: nestedComicInfoName, size: 6},
				{name: comicInfoName, size: 3},
			},
			metadata: [][]byte{[]byte(fixtureMetadataOld)},
			wantErr:  true,
		},
		{
			name: "duplicate root metadata",
			updated: []archiveEntry{
				{name: fixturePageName, size: 4},
				{name: nestedComicInfoName, size: 6},
				{name: comicInfoName, size: 3},
				{name: comicInfoName, size: 3},
			},
			metadata: [][]byte{data, data},
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := validateArchiveEntries(original, tt.updated, comicInfoName, tt.metadata, data)
			if tt.wantErr && err == nil {
				t.Fatal("expected validation error")
			}

			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected validation error: %v", err)
			}
		})
	}
}

func assertArchiveMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat archive: %v", err)
	}

	if got := info.Mode().Perm(); got != want {
		t.Fatalf("archive mode = %o, want %o", got, want)
	}
}

func TestPrepareToolUpdateCanceledBeforeCopy(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	src := filepath.Join(dir, "sample.cbz")

	if err := os.WriteFile(src, []byte("archive"), 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, _, _, _, err := prepareToolUpdate(ctx, src, ".7z", comicInfoName, []byte("data")); !errors.Is(err, context.Canceled) {
		t.Fatalf("prepareToolUpdate error = %v, want context.Canceled", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read directory: %v", err)
	}

	if len(entries) != 1 || entries[0].Name() != "sample.cbz" {
		t.Fatalf("directory contains unexpected entries: %v", entries)
	}
}

func TestPrepareToolUpdateCleansUpOnError(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	src := filepath.Join(dir, "missing.cbz")

	if _, _, _, _, err := prepareToolUpdate(t.Context(), src, ".7z", comicInfoName, []byte("data")); err == nil {
		t.Fatal("expected prepareToolUpdate error for missing source")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read directory: %v", err)
	}

	if len(entries) != 0 {
		t.Fatalf("prepareToolUpdate leaked temp entries: %v", entries)
	}
}

func TestRootMetadataNamesNormalizesDotPrefix(t *testing.T) {
	t.Parallel()

	entries := []archiveEntry{
		{name: fixturePageName, size: 4},
		{name: dotComicInfoName, size: 3},
		{name: "sub/ComicInfo.xml", size: 6},
	}

	got := rootMetadataNames(entries, comicInfoName)
	if len(got) != 1 || got[0] != dotComicInfoName {
		t.Fatalf("rootMetadataNames = %v, want [%s]", got, dotComicInfoName)
	}
}

func TestTempArchivePathUsesCanonicalExtension(t *testing.T) {
	t.Parallel()

	src := t.TempDir() + "/sample.cb7"

	tmpDir, tmpPath, err := tempArchivePath(src, ".7z")
	if err != nil {
		t.Fatalf("tempArchivePath: %v", err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(tmpDir) })

	if !strings.HasSuffix(tmpPath, ".7z") {
		t.Fatalf("temp path = %q, want .7z suffix", tmpPath)
	}

	if strings.HasSuffix(tmpPath, ".cb7") {
		t.Fatalf("temp path = %q, must not reuse source extension", tmpPath)
	}
}
