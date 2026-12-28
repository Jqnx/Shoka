package archive

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/davidbyttow/govips/v2/vips"
)

const pdfRenderDPI = 150

type pdfArchive struct {
	path  string
	pages []Page
}

func openPDF(path string) (Archive, error) {
	params := vips.NewImportParams()
	params.Page.Set(0)
	params.NumPages.Set(1)

	img, err := vips.LoadImageFromFile(path, params)
	if err != nil {
		return nil, fmt.Errorf("open pdf: %w", err)
	}
	defer img.Close()

	count := img.Pages()
	if count < 1 {
		return nil, errors.New("open pdf: no pages")
	}

	pages := make([]Page, count)
	for i := range pages {
		pages[i] = Page{Index: i, Filename: fmt.Sprintf("page-%04d.png", i+1)}
	}

	return &pdfArchive{path: path, pages: pages}, nil
}

func (p *pdfArchive) Pages() ([]Page, error) {
	return p.pages, nil
}

func (p *pdfArchive) Extract(page Page) (io.ReadCloser, error) {
	if page.Index < 0 || page.Index >= len(p.pages) {
		return nil, fmt.Errorf("pdf page %d out of range", page.Index)
	}

	params := vips.NewImportParams()
	params.Page.Set(page.Index)
	params.NumPages.Set(1)
	params.Density.Set(pdfRenderDPI)
	params.AutoRotate.Set(true)

	img, err := vips.LoadImageFromFile(p.path, params)
	if err != nil {
		return nil, fmt.Errorf("render pdf page %d: %w", page.Index, err)
	}
	defer img.Close()

	data, _, err := img.ExportPng(vips.NewPngExportParams())
	if err != nil {
		return nil, fmt.Errorf("export pdf page %d: %w", page.Index, err)
	}

	return io.NopCloser(bytes.NewReader(data)), nil
}

func (p *pdfArchive) ReadFile(string) ([]byte, error) {
	return nil, nil
}

func (p *pdfArchive) WriteFile(context.Context, string, []byte) error {
	return errors.New("writing metadata to PDF files is not supported")
}

func (p *pdfArchive) Close() error {
	return nil
}
