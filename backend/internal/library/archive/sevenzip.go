package archive

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/bodgit/sevenzip"
)

// sevenZipArchive implements the Archive interface.
type sevenZipArchive struct {
	reader *sevenzip.ReadCloser
	path   string
}

// openSevenZip() opens a 7zip file and returns sevenZipArchive.
func openSevenZip(path string) (Archive, error) {
	r, err := sevenzip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("open sevenZip: %w", err)
	}

	return &sevenZipArchive{reader: r, path: path}, nil
}

// Pages() returns a sorted list of all pages in the 7zip file.
func (z *sevenZipArchive) Pages() ([]Page, error) {
	var pages []Page

	for _, f := range z.reader.File {
		if f.FileInfo().IsDir() || !isImageFile(f.Name) {
			continue
		}

		pages = append(pages, Page{
			Filename: f.Name,
			//nolint:gosec // archive-reported size, stored as page metadata only; never used for allocation
			Size: int64(f.UncompressedSize),
		})
	}

	sortPages(pages)

	return pages, nil
}

// Extract() returns a reader for the page.
func (z *sevenZipArchive) Extract(page Page) (io.ReadCloser, error) {
	for _, f := range z.reader.File {
		if f.Name == page.Filename {
			return f.Open()
		}
	}

	return nil, fmt.Errorf("page not found in archive: %s", page.Filename)
}

// ReadFile() returns the contents of a file, preferring an exact root path
// over a nested entry with the same basename.
func (z *sevenZipArchive) ReadFile(file string) ([]byte, error) {
	return readFilePreferExact(
		len(z.reader.File),
		func(i int) string { return z.reader.File[i].Name },
		func(i int) (io.ReadCloser, error) { return z.reader.File[i].Open() },
		file,
	)
}

// WriteFile() updates a temporary copy with 7zz/7z, validates it, and replaces
// the original archive without changing its format.
func (z *sevenZipArchive) WriteFile(ctx context.Context, name string, data []byte) error {
	if err := validateRootEntryName(name); err != nil {
		return err
	}

	tool, err := findExecutable("7zz", "7z")
	if err != nil {
		return fmt.Errorf("update 7z archive: install 7zz or 7z on PATH: %w", err)
	}

	state, err := sevenZipStateEntries(z.reader.File)
	if err != nil {
		return err
	}

	original, _, err := collectArchiveState(state, "", 0)
	if err != nil {
		return err
	}

	tmpDir, tmpPath, stageDir, mode, err := prepareToolUpdate(ctx, z.path, ".7z", name, data)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	if err := updateSevenZipArchive(ctx, tool, tmpPath, stageDir, name, rootMetadataNames(original, name)); err != nil {
		return err
	}

	updated, metadata, err := readSevenZipState(tmpPath, name, int64(len(data)))
	if err != nil {
		return fmt.Errorf("validate 7z archive: %w", err)
	}

	if err := validateArchiveEntries(original, updated, name, metadata, data); err != nil {
		return fmt.Errorf("validate 7z archive: %w", err)
	}

	return z.replaceArchive(ctx, tmpPath, mode)
}

func (z *sevenZipArchive) replaceArchive(ctx context.Context, tmpPath string, mode os.FileMode) error {
	return replaceArchiveFile(ctx, tmpPath, z.path, "7z", mode, z.reader, sevenzip.OpenReader, func(r *sevenzip.ReadCloser) {
		z.reader = r
	})
}

func updateSevenZipArchive(ctx context.Context, tool, tmpPath, stageDir, name string, existing []string) error {
	toolCtx, cancel := context.WithTimeout(ctx, externalToolTimeout)
	defer cancel()

	for _, oldName := range existing {
		if err := runExternalTool(toolCtx, tool, stageDir, "d", "-t7z", "-spf", "-y", tmpPath, oldName); err != nil {
			return fmt.Errorf("remove existing %s from 7z: %w", oldName, err)
		}
	}

	if err := runExternalTool(toolCtx, tool, stageDir, "a", "-t7z", "-y", tmpPath, name); err != nil {
		return fmt.Errorf("add %s to 7z: %w", name, err)
	}

	return nil
}

func sevenZipStateEntries(files []*sevenzip.File) ([]archiveStateEntry, error) {
	entries := make([]archiveStateEntry, 0, len(files))

	for _, f := range files {
		if f.UncompressedSize > uint64(maxInt64) {
			return nil, fmt.Errorf("entry %s size overflows int64", f.Name)
		}

		entries = append(entries, archiveStateEntry{
			name:  f.Name,
			size:  int64(f.UncompressedSize),
			isDir: f.FileInfo().IsDir(),
			open:  f.Open,
		})
	}

	return entries, nil
}

func readSevenZipState(path, metadataName string, metadataLimit int64) ([]archiveEntry, [][]byte, error) {
	r, err := sevenzip.OpenReader(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open temp 7z: %w", err)
	}
	defer func() { _ = r.Close() }()

	state, err := sevenZipStateEntries(r.File)
	if err != nil {
		return nil, nil, err
	}

	return collectArchiveState(state, metadataName, metadataLimit)
}

func (z *sevenZipArchive) Close() error {
	return z.reader.Close()
}
