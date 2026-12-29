package metadata

import (
	"context"
	"strings"
	"testing"
	"time"
)

//nolint:gocyclo // asserts each field and preservation independently
func TestApplyImagesetMetadata(t *testing.T) {
	t.Parallel()

	db, queries := newTagMergeDB(t)
	ctx := context.Background()

	if _, err := db.ExecContext(ctx, `
		INSERT INTO imageset (
			id, title, summary, language, category, release_date, page_count,
			artists, tags, parodies, circles, characters, urls
		) VALUES (
			'set-1', 'Original', 'keep summary', 'ja', 'doujinshi', '2025-01-02 03:04:05', 5,
			'["Old"]', '["old"]', '["old"]', '["Old Circle"]', '["Old Character"]',
			'["https://nhentai.net/g/2"]'
		);
	`); err != nil {
		t.Fatalf("seed imageset: %v", err)
	}

	result := &Result{
		Title:     new("Updated"),
		Artists:   []string{"A"},
		Tags:      []string{"Cheating"},
		Parodies:  []string{},
		URLs:      []string{"https://nhentai.net/g/1", "not a source url"},
		PageCount: new(int64(99)),
	}

	if err := ApplyImagesetMetadata(ctx, queries, db, "set-1", result); err != nil {
		t.Fatalf("ApplyImagesetMetadata: %v", err)
	}

	var (
		title, summary     string
		language, category string
		releaseDate        string
		pageCount          int
		artists, tags      string
		parodies, circles  string
		characters, urls   string
	)

	if err := db.QueryRowContext(ctx, `
		SELECT title, summary, language, category, release_date, page_count,
		       artists, tags, parodies, circles, characters, urls
		FROM imageset WHERE id = 'set-1'
	`).Scan(
		&title, &summary, &language, &category, &releaseDate, &pageCount,
		&artists, &tags, &parodies, &circles, &characters, &urls,
	); err != nil {
		t.Fatalf("read imageset: %v", err)
	}

	if title != "Updated" {
		t.Errorf("title = %q, want Updated", title)
	}

	if summary != "keep summary" {
		t.Errorf("summary = %q, want unchanged", summary)
	}

	if pageCount != 5 {
		t.Errorf("page_count = %d, want scanner-owned 5", pageCount)
	}

	if artists != `["A"]` {
		t.Errorf("artists = %q, want [\"A\"]", artists)
	}

	if tags != `["cheating"]` {
		t.Errorf("tags = %q, want canonical lowercase", tags)
	}

	if parodies != `[]` {
		t.Errorf("parodies = %q, want cleared []", parodies)
	}

	if circles != `["Old Circle"]` {
		t.Errorf("circles = %q, want pre-existing value preserved", circles)
	}

	if characters != `["Old Character"]` {
		t.Errorf("characters = %q, want pre-existing value preserved", characters)
	}

	if urls != `["https://nhentai.net/g/1"]` {
		t.Errorf("urls = %q, want normalized valid link only", urls)
	}

	if language != "ja" || category != "doujinshi" || !strings.HasPrefix(releaseDate, "2025-01-02") {
		t.Errorf("untouched scalars = %q/%q/%q, want preserved", language, category, releaseDate)
	}

	updatedAt := time.Date(2025, 2, 3, 4, 5, 6, 0, time.UTC)

	if err := ApplyImagesetMetadata(ctx, queries, db, "set-1", &Result{
		Language:    new("en"),
		Category:    new("manga"),
		ReleaseDate: &updatedAt,
	}); err != nil {
		t.Fatalf("ApplyImagesetMetadata scalar update: %v", err)
	}

	if err := db.QueryRowContext(ctx, `
		SELECT language, category, release_date, artists, urls FROM imageset WHERE id = 'set-1'
	`).Scan(&language, &category, &releaseDate, &artists, &urls); err != nil {
		t.Fatalf("read updated imageset: %v", err)
	}

	if language != "en" || category != "manga" || !strings.HasPrefix(releaseDate, "2025-02-03") {
		t.Errorf("updated scalars = %q/%q/%q, want en/manga/2025-02-03", language, category, releaseDate)
	}

	if artists != `["A"]` || urls != `["https://nhentai.net/g/1"]` {
		t.Errorf("arrays changed by scalar update: artists=%q urls=%q", artists, urls)
	}

	if err := ApplyImagesetMetadata(ctx, queries, db, "set-1", nil); err == nil {
		t.Fatal("nil metadata result was accepted")
	}
}
