package archive

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func createSevenZipFixture(t *testing.T, tool, path string, files []fixtureFile) {
	t.Helper()

	stage := writeFixtureFiles(t, files)

	//nolint:gosec // test uses a resolved tool path from PATH
	cmd := exec.CommandContext(t.Context(), tool, "a", "-t7z", "-y", path, ".")
	cmd.Dir = stage

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create 7z fixture: %v: %s", err, out)
	}
}

func TestWriteFileSevenZipPreservesEntries(t *testing.T) {
	t.Parallel()

	tool, err := findExecutable("7zz", "7z")
	if err != nil {
		t.Skip("7zz/7z not available")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.cb7")

	createSevenZipFixture(t, tool, path, []fixtureFile{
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
	assertSingleArchiveFile(t, dir, "sample.cb7")
}

func TestWriteFileSevenZipReplacesDotPrefixedRootMetadata(t *testing.T) {
	t.Parallel()

	tool, err := findExecutable("7zz", "7z")
	if err != nil {
		t.Skip("7zz/7z not available")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.cb7")

	createSevenZipFixture(t, tool, path, []fixtureFile{
		{name: fixturePageName, content: fixturePageContent},
		{name: nestedComicInfoName, content: nestedComicInfoText},
		{name: fixtureNoteName, content: fixtureNoteContent},
	})

	dotStage := writeFixtureFiles(t, []fixtureFile{
		{name: comicInfoName, content: fixtureMetadataOld},
	})

	//nolint:gosec // test uses a resolved tool path from PATH
	cmd := exec.CommandContext(t.Context(), tool, "a", "-t7z", "-y", "-spf", path, "./ComicInfo.xml")
	cmd.Dir = dotStage

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("add dot-prefixed metadata: %v: %s", err, out)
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

	updated, _, err := readSevenZipState(path, comicInfoName, int64(len(newData)))
	if err != nil {
		t.Fatalf("read rewritten 7z state: %v", err)
	}

	for _, entry := range updated {
		if entry.name == dotComicInfoName {
			t.Fatal("stale ./ComicInfo.xml entry was preserved")
		}
	}

	assertSingleArchiveFile(t, dir, "sample.cb7")
}

func TestWriteFileSevenZipRestoresReadOnlyMode(t *testing.T) {
	t.Parallel()

	tool, err := findExecutable("7zz", "7z")
	if err != nil {
		t.Skip("7zz/7z not available")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.7z")

	createSevenZipFixture(t, tool, path, []fixtureFile{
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

func TestWriteFileSevenZipToolFailureLeavesArchive(t *testing.T) {
	tool, err := findExecutable("7zz", "7z")
	if err != nil {
		t.Skip("7zz/7z not available")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.7z")

	createSevenZipFixture(t, tool, path, []fixtureFile{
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

	binDir := t.TempDir()

	fakeTool := filepath.Join(binDir, "7z")
	//nolint:gosec // executable fake external tool for test
	if err := os.WriteFile(fakeTool, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatalf("write fake 7z: %v", err)
	}

	t.Setenv("PATH", binDir)

	if err := a.WriteFile(t.Context(), comicInfoName, []byte(fixtureMetadataNew)); err == nil {
		t.Fatal("expected external 7z failure")
	}

	//nolint:gosec // test fixture path under t.TempDir
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read archive after failed write: %v", err)
	}

	if !bytes.Equal(before, after) {
		t.Fatal("archive changed when the 7z tool failed")
	}

	assertSingleArchiveFile(t, dir, "sample.7z")
}

func TestWriteFileSevenZipMissingToolLeavesArchive(t *testing.T) {
	tool, err := findExecutable("7zz", "7z")
	if err != nil {
		t.Skip("7zz/7z not available")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.7z")

	createSevenZipFixture(t, tool, path, []fixtureFile{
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

	t.Setenv("PATH", t.TempDir())

	err = a.WriteFile(t.Context(), comicInfoName, []byte("new"))
	if err == nil || !strings.Contains(err.Error(), "7zz") {
		t.Fatalf("WriteFile error = %v, want missing 7zz/7z error", err)
	}

	//nolint:gosec // test fixture path under t.TempDir
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read archive after failed write: %v", err)
	}

	if !bytes.Equal(before, after) {
		t.Fatal("archive changed when the 7z tool was missing")
	}
}
