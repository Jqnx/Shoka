package sources

import (
	"Shoka/internal/library/archive"
	"Shoka/internal/metadata"
	"context"
	"encoding/json"
	"fmt"
)

// NHentaiMetaSource reads the meta.json gallery detail that nhentai downloads
// include inside the archive. The file matches the shape the nhentai API
// returns, so it reuses the same mapping as the remote source.
type NHentaiMetaSource struct{}

// NewNHentaiMetaSource returns an NHentaiMetaSource with no external dependencies.
func NewNHentaiMetaSource() *NHentaiMetaSource {
	return &NHentaiMetaSource{}
}

// Name returns the stable source identifier, "nhentai-meta".
func (s *NHentaiMetaSource) Name() string { return "nhentai-meta" }

// Priority returns 2: below a curator-written ComicInfo.xml, above filename guesses.
func (s *NHentaiMetaSource) Priority() int { return 2 }

// IsLocal reports true: the source only reads the local archive.
func (s *NHentaiMetaSource) IsLocal() bool { return true }

// Fetch opens the archive and parses its meta.json. It returns a nil result
// without error when the archive has no such entry, so later sources can
// supply the metadata instead.
func (s *NHentaiMetaSource) Fetch(_ context.Context, input metadata.Input) (*metadata.Result, error) {
	a, err := archive.Open(input.FilePath)
	if err != nil {
		return nil, fmt.Errorf("open archive: %w", err)
	}
	defer func() { _ = a.Close() }()

	data, err := a.ReadFile("meta.json")
	if err != nil {
		return nil, fmt.Errorf("read meta.json: %w", err)
	}

	if data == nil {
		return nil, nil
	}

	return s.parse(data)
}

func (s *NHentaiMetaSource) parse(data []byte) (*metadata.Result, error) {
	var gallery nhentaiGalleryDetail
	if err := json.Unmarshal(data, &gallery); err != nil {
		return nil, fmt.Errorf("parse meta.json: %w", err)
	}

	return nhentaiResult(&gallery), nil
}
