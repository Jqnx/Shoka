package archive

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
)

// zipArchive implements the Archive interface.
type zipArchive struct {
	reader *zip.ReadCloser
	path   string
}

// openZip() opens a zip file and returns zipArchive.
func openZip(path string) (Archive, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("open zip: %w", err)
	}

	return &zipArchive{reader: r, path: path}, nil
}

// Pages() returns a sorted list of all pages in the zip.
func (z *zipArchive) Pages() ([]Page, error) {
	var pages []Page

	for _, f := range z.reader.File {
		if f.FileInfo().IsDir() || !isImageFile(f.Name) {
			continue
		}

		pages = append(pages, Page{
			Filename: f.Name,
			//nolint:gosec // archive-reported size, stored as page metadata only; never used for allocation
			Size: int64(f.UncompressedSize64),
		})
	}

	sortPages(pages)

	return pages, nil
}

// Extract() returns a reader for the page.
func (z *zipArchive) Extract(page Page) (io.ReadCloser, error) {
	for _, f := range z.reader.File {
		if f.Name == page.Filename {
			return f.Open()
		}
	}

	return nil, fmt.Errorf("page not found in archive: %s", page.Filename)
}

// ReadFile() returns the contents of a file, preferring an exact root path
// over a nested entry with the same basename.
func (z *zipArchive) ReadFile(file string) ([]byte, error) {
	return readFilePreferExact(
		len(z.reader.File),
		func(i int) string { return z.reader.File[i].Name },
		func(i int) (io.ReadCloser, error) { return z.reader.File[i].Open() },
		file,
	)
}

// WriteFile() rewrites the zip with a root metadata entry, replacing only an
// exact root match and preserving nested entries with the same basename.
func (z *zipArchive) WriteFile(ctx context.Context, name string, data []byte) error {
	if err := validateRootEntryName(name); err != nil {
		return err
	}

	state, err := zipStateEntries(z.reader.File)
	if err != nil {
		return err
	}

	original, _, err := collectArchiveState(state, "", 0)
	if err != nil {
		return err
	}

	tmpDir, tmpPath, err := tempArchivePath(z.path, ".zip")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	mode, err := archiveMode(z.path)
	if err != nil {
		return err
	}

	if err := writeZipArchive(ctx, tmpPath, z.reader.File, name, data); err != nil {
		return err
	}

	updated, metadata, err := readZipState(tmpPath, name, int64(len(data)))
	if err != nil {
		return fmt.Errorf("validate zip archive: %w", err)
	}

	if err := validateArchiveEntries(original, updated, name, metadata, data); err != nil {
		return fmt.Errorf("validate zip archive: %w", err)
	}

	return z.replaceArchive(ctx, tmpPath, mode)
}

func (z *zipArchive) replaceArchive(ctx context.Context, tmpPath string, mode os.FileMode) error {
	return replaceArchiveFile(ctx, tmpPath, z.path, "zip", mode, z.reader, zip.OpenReader, func(r *zip.ReadCloser) {
		z.reader = r
	})
}

func zipStateEntries(files []*zip.File) ([]archiveStateEntry, error) {
	entries := make([]archiveStateEntry, 0, len(files))

	for _, f := range files {
		if f.UncompressedSize64 > uint64(maxInt64) {
			return nil, fmt.Errorf("entry %s size overflows int64", f.Name)
		}

		entries = append(entries, archiveStateEntry{
			name:  f.Name,
			size:  int64(f.UncompressedSize64),
			isDir: f.FileInfo().IsDir(),
			open:  f.Open,
		})
	}

	return entries, nil
}

func readZipState(path, metadataName string, metadataLimit int64) ([]archiveEntry, [][]byte, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open temp zip: %w", err)
	}
	defer func() { _ = r.Close() }()

	state, err := zipStateEntries(r.File)
	if err != nil {
		return nil, nil, err
	}

	return collectArchiveState(state, metadataName, metadataLimit)
}

func writeZipArchive(ctx context.Context, path string, files []*zip.File, name string, data []byte) (err error) {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("write zip archive: %w", err)
	}

	//nolint:gosec // archive paths come from the user's library
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create temp zip: %w", err)
	}
	defer func() {
		if closeErr := dst.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("close temp zip: %w", closeErr)
		}
	}()

	w := zip.NewWriter(dst)

	if err := writeZipEntries(ctx, w, files, name); err != nil {
		return err
	}

	fw, err := w.Create(name)
	if err != nil {
		return fmt.Errorf("create %s: %w", name, err)
	}

	if _, err := fw.Write(data); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}

	if err := w.Close(); err != nil {
		return fmt.Errorf("close zip writer: %w", err)
	}

	return nil
}

func writeZipEntries(ctx context.Context, w *zip.Writer, files []*zip.File, name string) error {
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("write zip archive: %w", err)
		}

		if isRootMetadataName(f.Name, name) {
			continue
		}

		if err := copyZipEntry(ctx, w, f); err != nil {
			return err
		}
	}

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("write zip archive: %w", err)
	}

	return nil
}

// copyZipEntry copies one existing entry from the source archive into the new
// zip writer, bounding how much it may decompress.
func copyZipEntry(ctx context.Context, w *zip.Writer, f *zip.File) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("write zip archive: %w", err)
	}

	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("open entry %s: %w", f.Name, err)
	}
	defer func() { _ = rc.Close() }()

	header, err := zip.FileInfoHeader(f.FileInfo())
	if err != nil {
		return fmt.Errorf("copy header %s: %w", f.Name, err)
	}

	header.Name = f.Name
	header.Method = zip.Deflate

	fw, err := w.CreateHeader(header)
	if err != nil {
		return fmt.Errorf("create entry %s: %w", f.Name, err)
	}

	return copyArchiveEntry(ctx, fw, rc, f.Name)
}

func (z *zipArchive) Close() error {
	return z.reader.Close()
}
