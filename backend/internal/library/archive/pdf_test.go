package archive

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/davidbyttow/govips/v2/vips"
)

func TestMain(m *testing.M) {
	_ = vips.Startup(nil)
	code := m.Run()

	vips.Shutdown()

	os.Exit(code)
}

func writePDFFixture(t *testing.T, path string) {
	t.Helper()

	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 300] /Resources << >> /Contents 5 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 200] /Resources << >> /Contents 6 0 R >>",
		"<< /Length 0 >>\nstream\nendstream",
		"<< /Length 0 >>\nstream\nendstream",
	}

	var buf bytes.Buffer

	buf.WriteString("%PDF-1.4\n")

	offsets := make([]int, len(objects))
	for i, body := range objects {
		offsets[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}

	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(objects)+1)
	buf.WriteString("0000000000 65535 f \n")

	for _, offset := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offset)
	}

	fmt.Fprintf(
		&buf,
		"trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(objects)+1,
		xrefOffset,
	)

	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write pdf fixture: %v", err)
	}
}

func decodePNGSize(t *testing.T, data []byte) (int, int) {
	t.Helper()

	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode png config: %v", err)
	}

	return cfg.Width, cfg.Height
}

func extractPagePNGSize(t *testing.T, a Archive, page Page) (int, int) {
	t.Helper()

	rc, err := a.Extract(page)
	if err != nil {
		t.Fatalf("extract page %d: %v", page.Index, err)
	}
	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read page %d: %v", page.Index, err)
	}

	return decodePNGSize(t, data)
}

func TestPDFArchivePagesAndExtract(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "sample.pdf")
	writePDFFixture(t, path)

	a, err := Open(path)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer func() { _ = a.Close() }()

	pages, err := a.Pages()
	if err != nil {
		t.Fatalf("pages: %v", err)
	}

	if len(pages) != 2 {
		t.Fatalf("page count = %d, want 2", len(pages))
	}

	for i, page := range pages {
		if page.Index != i || page.Filename != "" || page.Size != 0 {
			t.Fatalf("page %d = %+v, want index %d with no entry metadata", i, page, i)
		}
	}

	width, height := extractPagePNGSize(t, a, pages[0])

	if height <= width {
		t.Fatalf("page 0 dimensions = %dx%d, want portrait", width, height)
	}

	width, height = extractPagePNGSize(t, a, pages[1])

	if width <= height {
		t.Fatalf("page 1 dimensions = %dx%d, want landscape", width, height)
	}

	if _, err := a.Extract(Page{Index: 2}); err == nil {
		t.Fatal("extract out-of-range page succeeded, want error")
	}
}

func TestPDFArchiveReadFileAndWriteFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "sample.pdf")
	writePDFFixture(t, path)

	before, err := os.ReadFile(path) //nolint:gosec // path is a test fixture in t.TempDir
	if err != nil {
		t.Fatalf("read fixture before: %v", err)
	}

	a, err := Open(path)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer func() { _ = a.Close() }()

	got, err := a.ReadFile("ComicInfo.xml")
	if err != nil {
		t.Fatalf("read file: %v", err)
	}

	if got != nil {
		t.Fatalf("read file = %q, want nil", got)
	}

	err = a.WriteFile(t.Context(), "ComicInfo.xml", []byte("<ComicInfo/>"))
	if !errors.Is(err, ErrWriteUnsupported) {
		t.Fatalf("write file error = %v, want ErrWriteUnsupported", err)
	}

	after, err := os.ReadFile(path) //nolint:gosec // path is a test fixture in t.TempDir
	if err != nil {
		t.Fatalf("read fixture after: %v", err)
	}

	if !bytes.Equal(before, after) {
		t.Fatal("write file modified the PDF")
	}
}

func TestPDFArchiveRejectsMalformedFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "broken.pdf")
	if err := os.WriteFile(path, []byte("%PDF-1.4\nnot a pdf"), 0o600); err != nil {
		t.Fatalf("write malformed pdf: %v", err)
	}

	a, err := Open(path)
	if err == nil {
		_ = a.Close()

		t.Fatal("open malformed PDF succeeded, want error")
	}
}

func TestSupportsFileWrite(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	pdfPath := filepath.Join(dir, "sample.pdf")
	writePDFFixture(t, pdfPath)

	zipPath := filepath.Join(dir, "sample.cbz")
	createZipFixture(t, zipPath, []fixtureFile{
		{name: fixturePageName, content: fixturePageContent},
	})

	if SupportsFileWrite(pdfPath) {
		t.Fatal("SupportsFileWrite(pdf) = true, want false")
	}

	if !SupportsFileWrite(zipPath) {
		t.Fatal("SupportsFileWrite(cbz) = false, want true")
	}

	if SupportsFileWrite(filepath.Join(dir, "missing.pdf")) {
		t.Fatal("SupportsFileWrite(missing) = true, want false")
	}
}
