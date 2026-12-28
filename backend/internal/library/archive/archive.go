// Package archive exposes the image-archive formats Shoka libraries use
// (zip/cbz, rar/cbr, 7z and PDF) behind a single Archive interface, listing an
// archive's pages and rewriting individual entries.
package archive

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/gabriel-vasile/mimetype"
)

var (
	zipMimes      = []string{"application/zip", "application/x-zip", "application/x-zip-compressed"}
	sevenZipMimes = []string{"application/x-7z-compressed"}
	rarMimes      = []string{"application/vnd.rar", "application/x-rar", "application/x-rar-compressed"}
	pdfMimes      = []string{"application/pdf", "application/x-pdf"}
)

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

// Page describes one image entry inside an archive: the entry's filename,
// its uncompressed size in bytes, and its ordinal index — the latter set
// only by formats that address pages by position rather than by name.
type Page struct {
	Index    int
	Filename string
	Size     int64
}

// Archive is the common interface over the supported container formats.
// It lists and extracts pages, reads and rewrites individual entries, and
// releases the underlying reader through Close.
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

	switch {
	case mimetype.EqualsAny(mtype.String(), zipMimes...):
		return openZip(path)
	case mimetype.EqualsAny(mtype.String(), rarMimes...):
		return openRar(path)
	case mimetype.EqualsAny(mtype.String(), sevenZipMimes...):
		return openSevenZip(path)
	case mimetype.EqualsAny(mtype.String(), pdfMimes...):
		return openPDF(path)
	default:
		return nil, fmt.Errorf("unsupported format: %s", mtype.Extension())
	}
}
