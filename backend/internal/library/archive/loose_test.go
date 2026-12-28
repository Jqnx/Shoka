package archive

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func writeLooseFile(t *testing.T, root, rel, content string) string {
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

func TestInspectLooseFolder(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeLooseFile(t, root, "1.jpg", "one")
	writeLooseFile(t, root, "2.jpg", "two")
	writeLooseFile(t, root, "10.jpg", "ten")
	writeLooseFile(t, root, "sub/03.png", "three")
	writeLooseFile(t, root, "notes.txt", "ignore")
	writeLooseFile(t, root, ".hidden.jpg", "hidden")
	writeLooseFile(t, root, ".hidden/04.png", "hidden dir")

	if err := os.Symlink(filepath.Join(root, "1.jpg"), filepath.Join(root, "link.jpg")); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	state, ok, err := InspectLooseFolder(root)
	if err != nil {
		t.Fatalf("inspect loose folder: %v", err)
	}

	if !ok {
		t.Fatal("loose folder with images reported empty")
	}

	if state.Size != int64(len("one")+len("two")+len("ten")+len("three")) {
		t.Fatalf("total size = %d, want 14", state.Size)
	}

	if state.ModTime.IsZero() {
		t.Fatal("loose folder mod time is zero")
	}

	empty := t.TempDir()
	writeLooseFile(t, empty, "notes.txt", "no pages")

	if _, ok, err := InspectLooseFolder(empty); err != nil {
		t.Fatalf("inspect empty loose folder: %v", err)
	} else if ok {
		t.Fatal("loose folder without images reported non-empty")
	}
}

func TestSourceFingerprint(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeLooseFile(t, root, "sub/001.jpg", "abc")

	state, ok, err := SourceFingerprint(root)
	if err != nil {
		t.Fatalf("fingerprint loose folder: %v", err)
	}

	if !ok || state.Size != 3 || state.ModTime.IsZero() {
		t.Fatalf("loose folder fingerprint = %+v, ok %v; want size 3 and mod time", state, ok)
	}

	filePath := writeLooseFile(t, t.TempDir(), "single.cbz", "archive")

	fileState, ok, err := SourceFingerprint(filePath)
	if err != nil {
		t.Fatalf("fingerprint archive file: %v", err)
	}

	if !ok || fileState.Size != int64(len("archive")) || fileState.ModTime.IsZero() {
		t.Fatalf("archive file fingerprint = %+v, ok %v; want size 7 and mod time", fileState, ok)
	}

	empty := t.TempDir()
	if _, ok, err := SourceFingerprint(empty); err != nil {
		t.Fatalf("fingerprint empty folder: %v", err)
	} else if ok {
		t.Fatal("empty folder reported non-empty")
	}

	if _, _, err := SourceFingerprint(filepath.Join(root, "missing")); err == nil {
		t.Fatal("fingerprint missing path succeeded, want error")
	}
}

//nolint:gocyclo // Covers page ordering, extraction errors, and empty-folder rejection.
func TestLooseFolderPagesAndExtract(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeLooseFile(t, root, "1.jpg", "one")
	writeLooseFile(t, root, "2.jpg", "two")
	writeLooseFile(t, root, "10.jpg", "ten")
	writeLooseFile(t, root, "sub/03.png", "three")
	writeLooseFile(t, root, "readme.txt", "ignore")
	writeLooseFile(t, root, ".hidden/04.png", "hidden")

	a, err := Open(root)
	if err != nil {
		t.Fatalf("open loose folder: %v", err)
	}
	defer func() { _ = a.Close() }()

	pages, err := a.Pages()
	if err != nil {
		t.Fatalf("pages: %v", err)
	}

	want := []struct {
		filename string
		content  string
	}{
		{filename: "1.jpg", content: "one"},
		{filename: "2.jpg", content: "two"},
		{filename: "10.jpg", content: "ten"},
		{filename: "sub/03.png", content: "three"},
	}

	if len(pages) != len(want) {
		t.Fatalf("page count = %d, want %d", len(pages), len(want))
	}

	for i, expected := range want {
		if pages[i].Index != i || pages[i].Filename != expected.filename || pages[i].Size != int64(len(expected.content)) {
			t.Fatalf("page %d = %+v, want index %d filename %q size %d", i, pages[i], i, expected.filename, len(expected.content))
		}

		rc, err := a.Extract(pages[i])
		if err != nil {
			t.Fatalf("extract %s: %v", expected.filename, err)
		}

		data, readErr := io.ReadAll(rc)
		closeErr := rc.Close()

		if readErr != nil {
			t.Fatalf("read page %s: %v", expected.filename, readErr)
		}

		if closeErr != nil {
			t.Fatalf("close page %s: %v", expected.filename, closeErr)
		}

		if string(data) != expected.content {
			t.Fatalf("page %s = %q, want %q", expected.filename, data, expected.content)
		}
	}

	if _, err := a.Extract(Page{Filename: "readme.txt"}); err == nil {
		t.Fatal("extract non-page file succeeded, want error")
	}

	if _, err := a.Extract(Page{Filename: "../outside.jpg"}); err == nil {
		t.Fatal("extract traversal path succeeded, want error")
	}

	empty := t.TempDir()
	writeLooseFile(t, empty, "notes.txt", "no pages")

	if a, err := Open(empty); err == nil {
		_ = a.Close()

		t.Fatal("open folder without images succeeded, want error")
	}
}

//nolint:gocyclo // Covers read/write atomicity, permissions, validation, and cancellation.
func TestLooseFolderReadWriteFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeLooseFile(t, root, "1.jpg", "one")
	comicInfoPath := writeLooseFile(t, root, "ComicInfo.xml", "<old/>")

	if err := os.Chmod(comicInfoPath, 0o600); err != nil {
		t.Fatalf("chmod ComicInfo.xml: %v", err)
	}

	a, err := Open(root)
	if err != nil {
		t.Fatalf("open loose folder: %v", err)
	}
	defer func() { _ = a.Close() }()

	if got, err := a.ReadFile("meta.json"); err != nil {
		t.Fatalf("read missing meta.json: %v", err)
	} else if got != nil {
		t.Fatalf("read missing meta.json = %q, want nil", got)
	}

	if got, err := a.ReadFile("ComicInfo.xml"); err != nil {
		t.Fatalf("read ComicInfo.xml: %v", err)
	} else if string(got) != "<old/>" {
		t.Fatalf("read ComicInfo.xml = %q, want <old/>", got)
	}

	for _, name := range []string{"../ComicInfo.xml", "sub/ComicInfo.xml", ""} {
		if _, err := a.ReadFile(name); err == nil {
			t.Fatalf("ReadFile(%q) succeeded, want error", name)
		}
	}

	if err := a.WriteFile(t.Context(), "ComicInfo.xml", []byte("<new/>")); err != nil {
		t.Fatalf("write ComicInfo.xml: %v", err)
	}

	if got, err := a.ReadFile("ComicInfo.xml"); err != nil {
		t.Fatalf("read replaced ComicInfo.xml: %v", err)
	} else if string(got) != "<new/>" {
		t.Fatalf("replaced ComicInfo.xml = %q, want <new/>", got)
	}

	info, err := os.Stat(comicInfoPath)
	if err != nil {
		t.Fatalf("stat ComicInfo.xml: %v", err)
	}

	if info.Mode().Perm() != 0o600 {
		t.Fatalf("ComicInfo.xml mode = %o, want 600", info.Mode().Perm())
	}

	if err := a.WriteFile(t.Context(), "meta.json", []byte(`{"ok":true}`)); err != nil {
		t.Fatalf("write meta.json: %v", err)
	}

	if got, err := a.ReadFile("meta.json"); err != nil {
		t.Fatalf("read meta.json: %v", err)
	} else if string(got) != `{"ok":true}` {
		t.Fatalf("meta.json = %q, want json", got)
	}

	for _, name := range []string{"../ComicInfo.xml", "sub/ComicInfo.xml", ""} {
		if err := a.WriteFile(t.Context(), name, []byte("bad")); err == nil {
			t.Fatalf("WriteFile(%q) succeeded, want error", name)
		}
	}

	before, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("list root before canceled write: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := a.WriteFile(ctx, "ComicInfo.xml", []byte("<canceled/>")); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled WriteFile error = %v, want context.Canceled", err)
	}

	after, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("list root after canceled write: %v", err)
	}

	if len(after) != len(before) {
		t.Fatalf("canceled write changed directory entries from %d to %d", len(before), len(after))
	}

	if got, err := a.ReadFile("ComicInfo.xml"); err != nil {
		t.Fatalf("read ComicInfo.xml after canceled write: %v", err)
	} else if string(got) != "<new/>" {
		t.Fatalf("ComicInfo.xml after canceled write = %q, want <new/>", got)
	}

	if !SupportsFileWrite(root) {
		t.Fatal("SupportsFileWrite(loose folder) = false, want true")
	}
}

func TestDelete(t *testing.T) {
	t.Parallel()

	t.Run("removes archive file", func(t *testing.T) {
		t.Parallel()

		path := writeLooseFile(t, t.TempDir(), "single.cbz", "archive")

		if err := Delete(path); err != nil {
			t.Fatalf("delete archive file: %v", err)
		}

		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("stat deleted archive error = %v, want not exist", err)
		}
	})

	t.Run("missing path is a no-op", func(t *testing.T) {
		t.Parallel()

		if err := Delete(filepath.Join(t.TempDir(), "missing.cbz")); err != nil {
			t.Fatalf("delete missing archive: %v", err)
		}
	})

	t.Run("removes recognized files and emptied folders", func(t *testing.T) {
		t.Parallel()

		root := filepath.Join(t.TempDir(), "loose")
		writeLooseFile(t, root, "1.jpg", "one")
		writeLooseFile(t, root, "sub/2.png", "two")
		writeLooseFile(t, root, "ComicInfo.xml", "<ComicInfo/>")
		writeLooseFile(t, root, "meta.json", "{}")

		if err := Delete(root); err != nil {
			t.Fatalf("delete loose folder files: %v", err)
		}

		if _, err := os.Stat(root); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("stat deleted root error = %v, want not exist", err)
		}
	})

	t.Run("preserves unrelated files and nested archives", func(t *testing.T) {
		t.Parallel()

		root := filepath.Join(t.TempDir(), "loose")
		writeLooseFile(t, root, "1.jpg", "one")
		writeLooseFile(t, root, "sub/2.png", "two")
		writeLooseFile(t, root, "ComicInfo.xml", "<ComicInfo/>")
		writeLooseFile(t, root, "meta.json", "{}")
		writeLooseFile(t, root, "readme.txt", "keep")
		writeLooseFile(t, root, "nested.cbz", "keep archive")
		writeLooseFile(t, root, ".hidden/3.jpg", "keep hidden")
		writeLooseFile(t, root, ".hidden.txt", "keep hidden file")

		if err := Delete(root); err != nil {
			t.Fatalf("delete loose folder files: %v", err)
		}

		for _, removed := range []string{"1.jpg", "sub/2.png", "ComicInfo.xml", "meta.json", "sub"} {
			if _, err := os.Stat(filepath.Join(root, removed)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("expected %s removed, stat error = %v", removed, err)
			}
		}

		for _, kept := range []string{"readme.txt", "nested.cbz", ".hidden/3.jpg", ".hidden.txt"} {
			if _, err := os.Stat(filepath.Join(root, kept)); err != nil {
				t.Fatalf("expected %s preserved: %v", kept, err)
			}
		}
	})
}
