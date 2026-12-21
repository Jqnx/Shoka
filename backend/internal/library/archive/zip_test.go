package archive

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type fixtureFile struct {
	name    string
	content string
}

func createZipFixture(t *testing.T, path string, files []fixtureFile) {
	t.Helper()

	var buf bytes.Buffer

	w := zip.NewWriter(&buf)

	for _, file := range files {
		fw, err := w.Create(file.name)
		if err != nil {
			t.Fatalf("create %s: %v", file.name, err)
		}

		if _, err := fw.Write([]byte(file.content)); err != nil {
			t.Fatalf("write %s: %v", file.name, err)
		}
	}

	if err := w.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}

	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
}

func TestWriteFileZipPreservesEntries(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.cbz")

	createZipFixture(t, path, []fixtureFile{
		{name: fixturePageName, content: fixturePageContent},
		{name: nestedComicInfoName, content: nestedComicInfoText},
		{name: comicInfoName, content: fixtureMetadataOld},
		{name: fixtureNoteName, content: fixtureNoteContent},
	})

	a, err := Open(path)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer func() { _ = a.Close() }()

	newData := []byte(fixtureMetadataNew)

	if err := a.WriteFile(t.Context(), comicInfoName, newData); err != nil {
		t.Fatalf("write metadata: %v", err)
	}

	assertArchiveEntries(t, a, newData)
	assertSingleArchiveFile(t, dir, "sample.cbz")
}

func TestReadFilePrefersDotPrefixedRootOverNested(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.cbz")

	createZipFixture(t, path, []fixtureFile{
		{name: nestedComicInfoName, content: nestedComicInfoText},
		{name: dotComicInfoName, content: fixtureMetadataOld},
		{name: fixturePageName, content: fixturePageContent},
	})

	a, err := Open(path)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer func() { _ = a.Close() }()

	got, err := a.ReadFile(comicInfoName)
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}

	if string(got) != fixtureMetadataOld {
		t.Fatalf("ReadFile = %q, want root metadata %q", got, fixtureMetadataOld)
	}
}

func TestWriteFileZipRestoresMode(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.cbz")

	createZipFixture(t, path, []fixtureFile{
		{name: fixturePageName, content: fixturePageContent},
		{name: nestedComicInfoName, content: nestedComicInfoText},
		{name: comicInfoName, content: fixtureMetadataOld},
		{name: fixtureNoteName, content: fixtureNoteContent},
	})

	//nolint:gosec // test verifies read-only archive mode preservation
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatalf("chmod fixture: %v", err)
	}

	a, err := Open(path)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer func() { _ = a.Close() }()

	newData := []byte(fixtureMetadataNew)

	if err := a.WriteFile(t.Context(), comicInfoName, newData); err != nil {
		t.Fatalf("write metadata: %v", err)
	}

	assertArchiveEntries(t, a, newData)
	assertArchiveMode(t, path, 0o444)
}

func TestWriteFileZipReplacesDotPrefixedRootMetadata(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.cbz")

	createZipFixture(t, path, []fixtureFile{
		{name: fixturePageName, content: fixturePageContent},
		{name: nestedComicInfoName, content: nestedComicInfoText},
		{name: dotComicInfoName, content: fixtureMetadataOld},
		{name: fixtureNoteName, content: fixtureNoteContent},
	})

	a, err := Open(path)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer func() { _ = a.Close() }()

	newData := []byte(fixtureMetadataNew)

	if err := a.WriteFile(t.Context(), comicInfoName, newData); err != nil {
		t.Fatalf("write metadata: %v", err)
	}

	assertArchiveEntries(t, a, newData)

	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("open rewritten zip: %v", err)
	}
	defer func() { _ = r.Close() }()

	for _, f := range r.File {
		if f.Name == dotComicInfoName {
			t.Fatal("stale ./ComicInfo.xml entry was preserved")
		}
	}
}

func TestWriteFileZipCanceledContextLeavesArchive(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.cbz")

	createZipFixture(t, path, []fixtureFile{
		{name: fixturePageName, content: fixturePageContent},
	})

	//nolint:gosec // test fixture path under t.TempDir
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	a, err := Open(path)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer func() { _ = a.Close() }()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err = a.WriteFile(ctx, comicInfoName, []byte(fixtureMetadataNew))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("WriteFile error = %v, want context.Canceled", err)
	}

	//nolint:gosec // test fixture path under t.TempDir
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read archive after canceled write: %v", err)
	}

	if !bytes.Equal(before, after) {
		t.Fatal("archive changed after canceled write")
	}

	assertSingleArchiveFile(t, dir, "sample.cbz")
}

func TestWriteFileZipRejectsNonRootName(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.cbz")

	createZipFixture(t, path, []fixtureFile{
		{name: fixturePageName, content: fixturePageContent},
	})

	//nolint:gosec // test fixture path under t.TempDir
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	a, err := Open(path)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer func() { _ = a.Close() }()

	if err := a.WriteFile(t.Context(), "../ComicInfo.xml", []byte("bad")); err == nil {
		t.Fatal("expected non-root entry name error")
	}

	//nolint:gosec // test fixture path under t.TempDir
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read archive after failed write: %v", err)
	}

	if !bytes.Equal(before, after) {
		t.Fatal("archive changed after rejected write")
	}
}
