// Package archive exposes the page sources Shoka libraries use
// (zip/cbz, rar/cbr, 7z, PDF and loose image directories) behind a single
// Archive interface, listing pages, extracting page data, and reading or
// rewriting sidecar files where the format supports them.
package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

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

func detectArchiveFormat(path string) (archiveFormat, error) {
	mtype, err := mimetype.DetectFile(path)
	if err != nil {
		return archiveFormat{}, err
	}

	for _, format := range archiveFormats {
		if mimetype.EqualsAny(mtype.String(), format.mimes...) {
			return format, nil
		}
	}

	return archiveFormat{}, fmt.Errorf("unsupported format: %s", mtype.Extension())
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

// Fingerprint is an archive source's on-disk scan state.
type Fingerprint struct {
	Size    int64
	ModTime time.Time
}

// Archive is the common interface over the supported page sources. It lists
// and extracts pages, reads and rewrites embedded files or root sidecars where
// the format supports them, and releases resources through Close. ReadFile
// returns nil when a file is absent; WriteFile returns ErrWriteUnsupported for
// formats without writable metadata files.
type Archive interface {
	Pages() ([]Page, error)
	Extract(page Page) (io.ReadCloser, error)
	ReadFile(file string) ([]byte, error)
	WriteFile(ctx context.Context, name string, data []byte) error
	Close() error
}

// Open detects path as a supported archive format or loose image directory and
// returns the matching Archive implementation, or an error if unsupported.
func Open(path string) (Archive, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}

	if info.IsDir() {
		return openLooseFolder(path)
	}

	format, err := detectArchiveFormat(path)
	if err != nil {
		return nil, err
	}

	return format.open(path)
}

// SupportsFileWrite reports whether path's archive format or loose image
// directory can write metadata files through Archive.WriteFile.
func SupportsFileWrite(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}

	if info.IsDir() {
		return true
	}

	format, err := detectArchiveFormat(path)
	if err != nil {
		return false
	}

	return format.supportsWrites
}

// SourceFingerprint returns the scan fingerprint for an archive file or loose
// image directory. ok is false when a loose folder has no page images.
func SourceFingerprint(path string) (Fingerprint, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Fingerprint{}, false, err
	}

	if !info.IsDir() {
		return Fingerprint{Size: info.Size(), ModTime: info.ModTime()}, true, nil
	}

	return InspectLooseFolder(path)
}

// Delete removes an archive file or a loose folder's recognized pages and
// metadata sidecars, removing directories that become empty.
func Delete(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	if info.IsDir() {
		return deleteLooseFolderFiles(path)
	}

	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("delete archive file: %w", err)
	}

	return nil
}
