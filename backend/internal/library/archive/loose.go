package archive

import (
	"Shoka/internal/util"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

const (
	looseFolderComicInfo = "ComicInfo.xml"
	looseFolderMeta      = "meta.json"
)

type looseFolderArchive struct {
	path  string
	pages []Page
}

// InspectLooseFolder returns the fingerprint of an image directory. ok is false
// when the directory contains no supported page images.
func InspectLooseFolder(path string) (Fingerprint, bool, error) {
	state, _, ok, err := InspectLooseFolderPages(path)
	return state, ok, err
}

// InspectLooseFolderPages returns the fingerprint and page count of an image
// directory. ok is false when the directory contains no supported page images.
func InspectLooseFolderPages(path string) (Fingerprint, int, bool, error) {
	pages, state, err := collectLooseFolder(path)
	if err != nil {
		return Fingerprint{}, 0, false, err
	}

	return state, len(pages), len(pages) > 0, nil
}

func collectLooseFolder(root string) ([]Page, Fingerprint, error) {
	var pages []Page

	var state Fingerprint

	err := walkLooseFolder(root, func(path string, d fs.DirEntry) error {
		if d.IsDir() {
			info, err := d.Info()
			if err != nil {
				return err
			}

			updateLooseModTime(&state, info.ModTime())

			return nil
		}

		return collectLoosePage(root, path, d, &pages, &state)
	})
	if err != nil {
		return nil, Fingerprint{}, fmt.Errorf("scan loose folder: %w", err)
	}

	return pages, state, nil
}

// walkLooseFolder visits a loose folder recursively, skipping hidden files and
// hidden directory subtrees.
func walkLooseFolder(root string, visit func(path string, d fs.DirEntry) error) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if path != root && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}

			return nil
		}

		return visit(path, d)
	})
}

func updateLooseModTime(state *Fingerprint, modTime time.Time) {
	if modTime.After(state.ModTime) {
		state.ModTime = modTime
	}
}

func collectLoosePage(root, path string, d fs.DirEntry, pages *[]Page, state *Fingerprint) error {
	if !isImageFile(path) {
		return nil
	}

	info, err := d.Info()
	if err != nil {
		return err
	}

	if !info.Mode().IsRegular() {
		return nil
	}

	rel, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}

	*pages = append(*pages, Page{
		Filename: filepath.ToSlash(rel),
		Size:     info.Size(),
	})
	state.Size += info.Size()

	updateLooseModTime(state, info.ModTime())

	return nil
}

func openLooseFolder(path string) (Archive, error) {
	pages, _, err := collectLooseFolder(path)
	if err != nil {
		return nil, fmt.Errorf("open loose folder: %w", err)
	}

	if len(pages) == 0 {
		return nil, errors.New("open loose folder: no image pages")
	}

	sortLoosePages(pages)

	return &looseFolderArchive{path: path, pages: pages}, nil
}

func sortLoosePages(pages []Page) {
	sort.Slice(pages, func(i, j int) bool {
		return util.NaturalLess(pages[i].Filename, pages[j].Filename)
	})

	for i := range pages {
		pages[i].Index = i
	}
}

func (l *looseFolderArchive) Pages() ([]Page, error) {
	return l.pages, nil
}

func (l *looseFolderArchive) Extract(page Page) (io.ReadCloser, error) {
	known := false

	for _, p := range l.pages {
		if p.Filename == page.Filename {
			known = true
			break
		}
	}

	if !known {
		return nil, fmt.Errorf("loose folder page %q not found", page.Filename)
	}

	path, err := loosePagePath(l.path, page.Filename)
	if err != nil {
		return nil, err
	}

	//nolint:gosec // page names are restricted to the folder's scanned pages
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open loose folder page %q: %w", page.Filename, err)
	}

	return file, nil
}

func (l *looseFolderArchive) ReadFile(name string) ([]byte, error) {
	if err := validateRootEntryName(name); err != nil {
		return nil, err
	}

	//nolint:gosec // root entry names are validated by validateRootEntryName
	data, err := os.ReadFile(filepath.Join(l.path, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("read loose folder metadata %s: %w", name, err)
	}

	return data, nil
}

func (l *looseFolderArchive) WriteFile(ctx context.Context, name string, data []byte) error {
	if err := validateRootEntryName(name); err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("write loose folder metadata %s: %w", name, err)
	}

	dest := filepath.Join(l.path, name)
	mode := os.FileMode(0o644)

	if info, err := os.Stat(dest); err == nil {
		mode = info.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stat loose folder metadata %s: %w", name, err)
	}

	tmp, err := os.CreateTemp(l.path, ".shoka-write-*")
	if err != nil {
		return fmt.Errorf("create temp loose folder metadata: %w", err)
	}

	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()

		return fmt.Errorf("set loose folder metadata mode: %w", err)
	}

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()

		return fmt.Errorf("write loose folder metadata %s: %w", name, err)
	}

	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close loose folder metadata %s: %w", name, err)
	}

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("write loose folder metadata %s: %w", name, err)
	}

	if err := os.Rename(tmpPath, dest); err != nil {
		return fmt.Errorf("replace loose folder metadata %s: %w", name, err)
	}

	return nil
}

func (l *looseFolderArchive) Close() error {
	return nil
}

// deleteLooseFolderFiles removes recognized page images and root metadata
// sidecars, then removes any directories left empty. Unrelated files and nested
// archives are deliberately left untouched.
func deleteLooseFolderFiles(path string) error {
	pages, _, err := collectLooseFolder(path)
	if err != nil {
		return fmt.Errorf("scan loose folder for deletion: %w", err)
	}

	if err := removeLoosePages(path, pages); err != nil {
		return err
	}

	if err := removeLooseRootMetadata(path); err != nil {
		return err
	}

	return removeEmptyLooseDirs(path)
}

func loosePagePath(root, filename string) (string, error) {
	local := filepath.FromSlash(filename)
	if !filepath.IsLocal(local) {
		return "", fmt.Errorf("invalid loose folder page %q", filename)
	}

	return filepath.Join(root, local), nil
}

func removeLoosePages(root string, pages []Page) error {
	for _, page := range pages {
		path, err := loosePagePath(root, page.Filename)
		if err != nil {
			return err
		}

		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove loose folder page %q: %w", page.Filename, err)
		}
	}

	return nil
}

func removeLooseRootMetadata(root string) error {
	for _, name := range []string{looseFolderComicInfo, looseFolderMeta} {
		if err := os.Remove(filepath.Join(root, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove loose folder metadata %s: %w", name, err)
		}
	}

	return nil
}

func removeEmptyLooseDirs(root string) error {
	dirs, err := looseFolderDirs(root)
	if err != nil {
		return fmt.Errorf("list loose folder directories: %w", err)
	}

	sort.Slice(dirs, func(i, j int) bool {
		return len(dirs[i]) > len(dirs[j])
	})

	for _, dir := range dirs {
		if err := os.Remove(dir); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTEMPTY) {
			return fmt.Errorf("remove loose folder directory %s: %w", dir, err)
		}
	}

	return nil
}

func looseFolderDirs(root string) ([]string, error) {
	var dirs []string

	err := walkLooseFolder(root, func(path string, d fs.DirEntry) error {
		if d.IsDir() {
			dirs = append(dirs, path)
		}

		return nil
	})

	return dirs, err
}
