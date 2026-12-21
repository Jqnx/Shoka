package archive

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func createRarFixture(t *testing.T, tool, path string, files []fixtureFile) {
	t.Helper()

	stage := writeFixtureFiles(t, files)

	//nolint:gosec // test uses a resolved tool path from PATH
	cmd := exec.CommandContext(t.Context(), tool, "a", "-r", "-idq", path, ".")
	cmd.Dir = stage

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create RAR fixture: %v: %s", err, out)
	}
}

func TestWriteFileRarPreservesEntries(t *testing.T) {
	t.Parallel()

	tool, err := findExecutable("rar")
	if err != nil {
		t.Skip("rar not available")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.cbr")

	createRarFixture(t, tool, path, []fixtureFile{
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
	assertSingleArchiveFile(t, dir, "sample.cbr")
}

func TestWriteFileRarReplacesDotPrefixedRootMetadata(t *testing.T) {
	t.Parallel()

	tool, err := findExecutable("rar")
	if err != nil {
		t.Skip("rar not available")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.cbr")

	createRarFixture(t, tool, path, []fixtureFile{
		{name: nestedComicInfoName, content: nestedComicInfoText},
		{name: fixturePageName, content: fixturePageContent},
		{name: fixtureNoteName, content: fixtureNoteContent},
	})

	dotStage := writeFixtureFiles(t, []fixtureFile{
		{name: comicInfoName, content: fixtureMetadataOld},
	})

	//nolint:gosec // test uses a resolved tool path from PATH
	cmd := exec.CommandContext(t.Context(), tool, "a", "-ap./", "-idq", path, comicInfoName)
	cmd.Dir = dotStage

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("add dot-prefixed metadata: %v: %s", err, out)
	}

	a, err := Open(path)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer func() { _ = a.Close() }()

	got, err := a.ReadFile(comicInfoName)
	if err != nil {
		t.Fatalf("read root metadata: %v", err)
	}

	if string(got) != fixtureMetadataOld {
		t.Fatalf("ReadFile = %q, want root metadata %q", got, fixtureMetadataOld)
	}

	newData := []byte(fixtureMetadataNew)

	if err := a.WriteFile(t.Context(), comicInfoName, newData); err != nil {
		t.Fatalf("write metadata: %v", err)
	}

	assertArchiveEntries(t, a, newData)

	updated, _, err := scanRarEntries(path, comicInfoName, 0, false)
	if err != nil {
		t.Fatalf("read rewritten RAR state: %v", err)
	}

	for _, entry := range updated {
		if entry.name == dotComicInfoName {
			t.Fatal("stale ./ComicInfo.xml entry was preserved")
		}
	}

	assertSingleArchiveFile(t, dir, "sample.cbr")
}

func TestWriteFileRarRestoresReadOnlyMode(t *testing.T) {
	t.Parallel()

	tool, err := findExecutable("rar")
	if err != nil {
		t.Skip("rar not available")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.rar")

	createRarFixture(t, tool, path, []fixtureFile{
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

func TestWriteFileRarMissingToolLeavesArchive(t *testing.T) {
	tool, err := findExecutable("rar")
	if err != nil {
		t.Skip("rar not available")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.rar")

	createRarFixture(t, tool, path, []fixtureFile{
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

	err = a.WriteFile(t.Context(), comicInfoName, []byte(fixtureMetadataNew))
	if err == nil || !strings.Contains(err.Error(), "rar") {
		t.Fatalf("WriteFile error = %v, want missing rar error", err)
	}

	//nolint:gosec // test fixture path under t.TempDir
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read archive after failed write: %v", err)
	}

	if !bytes.Equal(before, after) {
		t.Fatal("archive changed when rar was missing")
	}
}
