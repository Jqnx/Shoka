// Package archive exposes the page sources Shoka libraries use
// (zip/cbz, rar/cbr, 7z and PDF) behind a single Archive interface, listing
// pages, extracting page data, and reading or rewriting embedded files where
// the format supports them.
package archive

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/gabriel-vasile/mimetype"
)

// ErrWriteUnsupported is returned by WriteFile for formats that cannot store
// embedded metadata files, such as PDF.
var ErrWriteUnsupported = errors.New("writing metadata is not supported for this archive format")

// archiveFormat describes one supported input format. Keep detection, opening,
// and metadata-write capability together so they cannot drift apart.
type archiveFormat struct {
	mimes          []string
	open           func(string) (Archive, error)
	supportsWrites bool
}

var archiveFormats = []archiveFormat{
	{
		mimes:          []string{"application/zip", "application/x-zip", "application/x-zip-compressed"},
		open:           openZip,
		supportsWrites: true,
	},
	{
		mimes:          []string{"application/vnd.rar", "application/x-rar", "application/x-rar-compressed"},
		open:           openRar,
		supportsWrites: true,
	},
	{
		mimes:          []string{"application/x-7z-compressed"},
		open:           openSevenZip,
		supportsWrites: true,
	},
	{
		mimes:          []string{"application/pdf", "application/x-pdf"},
		open:           openPDF,
		supportsWrites: false,
	},
}

func archiveFormatForMime(mimeType string) (archiveFormat, bool) {
	for _, format := range archiveFormats {
		if mimetype.EqualsAny(mimeType, format.mimes...) {
			return format, true
		}
	}

	return archiveFormat{}, false
}

// maxArchiveEntrySize bounds how large a single entry may decompress to when
// rewriting an archive, so a crafted "zip bomb" entry can't exhaust memory or
// disk. 512 MiB is far beyond any real scanned page.
const maxArchiveEntrySize = 512 << 20

// copyArchiveEntry copies a single archive entry into dst, rejecting entries
// that decompress to more than maxArchiveEntrySize and observing ctx.
func copyArchiveEntry(ctx context.Context, dst io.Writer, src io.Reader, name string) error {
	n, err := copyWithContext(ctx, dst, io.LimitReader(src, maxArchiveEntrySize+1))
	if err != nil {
		return fmt.Errorf("copy entry %s: %w", name, err)
	}

	if n > maxArchiveEntrySize {
		return fmt.Errorf("entry %s exceeds the %d-byte decompression limit", name, maxArchiveEntrySize)
	}

	return nil
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buf := make([]byte, 64*1024)

	var written int64

	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}

		nr, readErr := src.Read(buf)
		if nr > 0 {
			nw, writeErr := dst.Write(buf[:nr])
			written += int64(nw)

			if writeErr != nil {
				return written, writeErr
			}

			if nw != nr {
				return written, io.ErrShortWrite
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return written, ctx.Err()
			}

			return written, readErr
		}
	}
}

// Page describes one page inside an archive. Container formats identify pages
// by Filename and report Size; positional formats such as PDF leave Filename
// empty and Size zero, and identify pages by Index.
type Page struct {
	Index    int
	Filename string
	Size     int64
}

// Archive is the common interface over the supported page sources. It lists
// and extracts pages, reads and rewrites embedded files where the format
// supports them, and releases resources through Close. ReadFile returns nil
// when a file is absent; WriteFile returns ErrWriteUnsupported for formats
// without writable embedded files.
type Archive interface {
	Pages() ([]Page, error)
	Extract(page Page) (io.ReadCloser, error)
	ReadFile(file string) ([]byte, error)
	WriteFile(ctx context.Context, name string, data []byte) error
	Close() error
}

// Open detects the archive format of path and returns the matching
// Archive implementation, or an error if the format is unsupported.
func Open(path string) (Archive, error) {
	mtype, err := mimetype.DetectFile(path)
	if err != nil {
		return nil, err
	}

	format, ok := archiveFormatForMime(mtype.String())
	if !ok {
		return nil, fmt.Errorf("unsupported format: %s", mtype.Extension())
	}

	return format.open(path)
}

// SupportsFileWrite reports whether path's archive format can write embedded
// metadata files through Archive.WriteFile.
func SupportsFileWrite(path string) bool {
	mtype, err := mimetype.DetectFile(path)
	if err != nil {
		return false
	}

	format, ok := archiveFormatForMime(mtype.String())

	return ok && format.supportsWrites
}
