package database

import (
	"Shoka/internal/database/sqlc"
	"Shoka/internal/metadata"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

//nolint:gocyclo,paralleltest // test assertions for every metadata field
func TestImagesetMetadataRoundTrip(t *testing.T) {
	db, err := OpenPath(filepath.Join(t.TempDir(), DatabaseFile))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })

	if _, err := db.ExecContext(t.Context(), `CREATE TABLE user (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatalf("create user table: %v", err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("migrate database: %v", err)
	}

	q := sqlc.New(db)

	lib, err := q.CreateLibrary(t.Context(), sqlc.CreateLibraryParams{
		ID:   "lib-meta",
		Name: "Image sets",
		Path: t.TempDir(),
		Type: "imageset",
	})
	if err != nil {
		t.Fatalf("create library: %v", err)
	}

	imageset, err := q.CreateImageset(t.Context(), sqlc.CreateImagesetParams{
		ID:        "is-meta",
		LibraryID: lib.ID,
		Title:     "Original",
		FilePath:  filepath.Join(t.TempDir(), "set"),
		FileSize:  1,
		PageCount: 5,
		ModTime:   time.Now(),
	})
	if err != nil {
		t.Fatalf("create imageset: %v", err)
	}

	if err := metadata.ApplyImagesetMetadata(t.Context(), q, db, imageset.ID, &metadata.Result{
		Title:      new("Updated"),
		Artists:    []string{"Artist A"},
		Tags:       []string{"Tag A"},
		Parodies:   []string{"Parody A"},
		Circles:    []string{"Circle A"},
		Characters: []string{"Character A"},
		URLs:       []string{"https://nhentai.net/g/1"},
	}); err != nil {
		t.Fatalf("apply metadata: %v", err)
	}

	meta, err := GetImagesetMetadata(t.Context(), q, imageset.ID)
	if err != nil {
		t.Fatalf("get imageset metadata: %v", err)
	}

	if meta.Title == nil || *meta.Title != "Updated" {
		t.Fatalf("title = %v, want Updated", meta.Title)
	}

	if meta.PageCount == nil || *meta.PageCount != 5 {
		t.Fatalf("page_count = %v, want 5", meta.PageCount)
	}

	if !slices.Equal(meta.Artists, []string{"Artist A"}) ||
		!slices.Equal(meta.Tags, []string{"tag a"}) ||
		!slices.Equal(meta.Parodies, []string{"Parody A"}) ||
		!slices.Equal(meta.Circles, []string{"Circle A"}) ||
		!slices.Equal(meta.Characters, []string{"Character A"}) ||
		!slices.Equal(meta.URLs, []string{"https://nhentai.net/g/1"}) {
		t.Fatalf("metadata round trip = %+v", meta)
	}

	row, err := q.GetImagesetByID(t.Context(), imageset.ID)
	if err != nil {
		t.Fatalf("get imageset row: %v", err)
	}

	decoded, err := DecodeImagesetMetadata(row)
	if err != nil {
		t.Fatalf("decode metadata: %v", err)
	}

	if decoded.Title == nil || *decoded.Title != "Updated" || !slices.Equal(decoded.Tags, []string{"tag a"}) {
		t.Fatalf("decoded metadata = %+v", decoded)
	}
}

func TestImagesetSortOptionsHaveDeterministicTieBreakers(t *testing.T) {
	t.Parallel()

	for _, option := range ImagesetSortOptions {
		clause := resolveImagesetSort(option.Value)
		if !strings.Contains(clause, "imageset.id ASC") {
			t.Errorf("sort %q clause %q lacks a deterministic tie-breaker", option.Value, clause)
		}
	}

	if clause := resolveImagesetSort("unknown"); !strings.Contains(clause, "imageset.id ASC") {
		t.Errorf("default sort clause %q lacks a deterministic tie-breaker", clause)
	}
}
