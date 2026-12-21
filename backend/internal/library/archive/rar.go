package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/nwaples/rardecode/v2"
)

// rarArchive implements the Archive interface.
type rarArchive struct {
	path  string
	pages []Page
}

// openRar() opens a RAR file and returns rarArchive.
// Since RAR requires streaming, also build page list.
func openRar(path string) (Archive, error) {
	r, err := rardecode.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("open rar: %w", err)
	}
	defer func() { _ = r.Close() }()

	var pages []Page

	for {
		header, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, err
		}

		if header.IsDir || !isImageFile(header.Name) {
			continue
		}

		pages = append(pages, Page{
			Filename: header.Name,
			Size:     header.UnPackedSize,
		})
	}

	sortPages(pages)

	return &rarArchive{path: path, pages: pages}, nil
}

// Pages() returns a sorted list of all pages in the RAR.
func (r *rarArchive) Pages() ([]Page, error) {
	return r.pages, nil
}

// Extract() re-opens the archive and streams to the requested page.
// RAR does not support random access so we must scan from the beginning.
func (r *rarArchive) Extract(page Page) (io.ReadCloser, error) {
	reader, err := rardecode.OpenReader(r.path)
	if err != nil {
		return nil, err
	}

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			_ = reader.Close()
			return nil, err
		}

		if header.Name == page.Filename {
			return &rarPageReader{reader: reader, current: reader}, nil
		}
	}

	_ = reader.Close()

	return nil, fmt.Errorf("page not found in archive: %s", page.Filename)
}

// ReadFile returns the contents of a file, preferring an exact root path over
// a nested entry with the same basename.
func (r *rarArchive) ReadFile(file string) ([]byte, error) {
	data, found, err := r.readFileMatching(file, true)
	if err != nil || found {
		return data, err
	}

	data, found, err = r.readFileMatching(file, false)
	if err != nil || found {
		return data, err
	}

	return nil, nil
}

func (r *rarArchive) readFileMatching(file string, exact bool) ([]byte, bool, error) {
	lowerFile := strings.ToLower(file)

	reader, err := rardecode.OpenReader(r.path)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = reader.Close() }()

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil, false, nil
		}

		if err != nil {
			return nil, false, err
		}

		matches := strings.ToLower(filepath.Base(header.Name)) == lowerFile
		if exact {
			matches = strings.EqualFold(normalizeRootEntryName(header.Name), normalizeRootEntryName(file))
		}

		if matches {
			data, err := io.ReadAll(reader)
			return data, err == nil, err
		}
	}
}

// WriteFile() updates a temporary copy with the RARLAB rar executable,
// validates it, and replaces the original archive without changing its format.
func (r *rarArchive) WriteFile(ctx context.Context, name string, data []byte) error {
	if err := validateRootEntryName(name); err != nil {
		return err
	}

	tool, err := findExecutable("rar")
	if err != nil {
		return fmt.Errorf("update RAR archive: install the RARLAB rar executable on PATH: %w", err)
	}

	original, _, err := scanRarEntries(r.path, name, 0, false)
	if err != nil {
		return err
	}

	tmpDir, tmpPath, stageDir, mode, err := prepareToolUpdate(ctx, r.path, ".rar", name, data)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	if err := updateRarArchive(ctx, tool, tmpPath, stageDir, name, rootMetadataNames(original, name)); err != nil {
		return err
	}

	updated, metadata, err := scanRarEntries(tmpPath, name, int64(len(data)), true)
	if err != nil {
		return fmt.Errorf("validate RAR archive: %w", err)
	}

	if err := validateArchiveEntries(original, updated, name, metadata, data); err != nil {
		return fmt.Errorf("validate RAR archive: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("write RAR archive: %w", err)
	}

	if err := os.Chmod(tmpPath, mode); err != nil {
		return fmt.Errorf("restore RAR archive mode: %w", err)
	}

	if err := os.Rename(tmpPath, r.path); err != nil {
		return fmt.Errorf("replace RAR archive: %w", err)
	}

	return nil
}

func updateRarArchive(ctx context.Context, tool, tmpPath, stageDir, name string, existing []string) error {
	toolCtx, cancel := context.WithTimeout(ctx, externalToolTimeout)
	defer cancel()

	for _, oldName := range existing {
		if err := runExternalTool(toolCtx, tool, stageDir, "d", "-y", tmpPath, oldName); err != nil {
			return fmt.Errorf("remove existing %s from RAR: %w", oldName, err)
		}
	}

	if err := runExternalTool(toolCtx, tool, stageDir, "a", "-ep", "-y", tmpPath, name); err != nil {
		return fmt.Errorf("add %s to RAR: %w", name, err)
	}

	return nil
}

func scanRarEntries(path, metadataName string, metadataLimit int64, captureMetadata bool) ([]archiveEntry, [][]byte, error) {
	reader, err := rardecode.OpenReader(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open rar: %w", err)
	}
	defer func() { _ = reader.Close() }()

	var entries []archiveEntry

	var metadata [][]byte

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, nil, fmt.Errorf("read rar entry: %w", err)
		}

		if header.IsDir {
			continue
		}

		entries = append(entries, archiveEntry{
			name: header.Name,
			size: header.UnPackedSize,
		})

		if captureMetadata && isRootMetadataName(header.Name, metadataName) {
			data, err := readEntryContents(reader, metadataLimit)
			if err != nil {
				return nil, nil, err
			}

			metadata = append(metadata, data)
		}
	}

	return entries, metadata, nil
}

func (r *rarArchive) Close() error { return nil }

// rarPageReader wraps the rar reader so the caller can close it normally.
type rarPageReader struct {
	reader  io.Closer
	current io.Reader
}

func (r *rarPageReader) Read(p []byte) (int, error) { return r.current.Read(p) }

func (r *rarPageReader) Close() error { return r.reader.Close() }
