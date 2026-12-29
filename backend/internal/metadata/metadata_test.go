package metadata

import (
	"Shoka/internal/database/sqlc"
	"context"
	"database/sql"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

const testCheatingTag = "cheating"

// tagMergeSchema mirrors the archive and audio relation tables the metadata
// apply functions touch, with tag shared by both media types.
const tagMergeSchema = `
CREATE TABLE archive (
    id TEXT PRIMARY KEY,
    title TEXT,
    summary TEXT,
    language TEXT,
    category TEXT,
    page_count INTEGER,
    release_date DATETIME,
    updated_at DATETIME
);

CREATE TABLE audio (
    id TEXT PRIMARY KEY,
    title TEXT,
    release_date DATETIME,
    language TEXT,
    updated_at DATETIME
);

CREATE TABLE imageset (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL,
    summary TEXT,
    language TEXT,
    category TEXT,
    release_date DATETIME,
    page_count INTEGER NOT NULL DEFAULT 0,
    artists TEXT NOT NULL DEFAULT '[]',
    tags TEXT NOT NULL DEFAULT '[]',
    parodies TEXT NOT NULL DEFAULT '[]',
    circles TEXT NOT NULL DEFAULT '[]',
    characters TEXT NOT NULL DEFAULT '[]',
    urls TEXT NOT NULL DEFAULT '[]',
    updated_at DATETIME
);

CREATE TABLE artist (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE artist_alias (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    artist_id INTEGER NOT NULL,
    alias TEXT UNIQUE NOT NULL
);

CREATE TABLE circle (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE voice_actor (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE tag (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    description TEXT,
    count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE archive_tag (
    archive_id TEXT NOT NULL,
    tag_id INTEGER NOT NULL,
    PRIMARY KEY (archive_id, tag_id)
);

CREATE TABLE archive_artist (
    archive_id TEXT NOT NULL,
    artist_id INTEGER NOT NULL,
    PRIMARY KEY (archive_id, artist_id)
);

CREATE TABLE archive_circle (
    archive_id TEXT NOT NULL,
    circle_id INTEGER NOT NULL,
    PRIMARY KEY (archive_id, circle_id)
);

CREATE TABLE artist_circle (
    artist_id INTEGER NOT NULL,
    circle_id INTEGER NOT NULL,
    PRIMARY KEY (artist_id, circle_id)
);

CREATE TABLE audio_tag (
    audio_id TEXT NOT NULL,
    tag_id INTEGER NOT NULL,
    PRIMARY KEY (audio_id, tag_id)
);

CREATE TABLE audio_artist (
    audio_id TEXT NOT NULL,
    artist_id INTEGER NOT NULL,
    PRIMARY KEY (audio_id, artist_id)
);

CREATE TABLE audio_circle (
    audio_id TEXT NOT NULL,
    circle_id INTEGER NOT NULL,
    PRIMARY KEY (audio_id, circle_id)
);

CREATE TABLE audio_voice_actor (
    audio_id TEXT NOT NULL,
    voice_actor_id INTEGER NOT NULL,
    PRIMARY KEY (audio_id, voice_actor_id)
);
`

func newTagMergeDB(t *testing.T) (*sql.DB, *sqlc.Queries) {
	t.Helper()

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	if _, err := db.ExecContext(context.Background(), tagMergeSchema); err != nil {
		t.Fatalf("create schema: %v", err)
	}

	return db, sqlc.New(db)
}

func TestApplyMetadataAndAudioMetadataMergeTagSpelling(t *testing.T) {
	t.Parallel()

	db, queries := newTagMergeDB(t)
	ctx := context.Background()

	if _, err := db.ExecContext(ctx, `
		INSERT INTO archive (id, title) VALUES ('a1', 'Archive');
		INSERT INTO audio (id, title) VALUES ('w1', 'Work');
	`); err != nil {
		t.Fatalf("seed owners: %v", err)
	}

	if err := ApplyMetadata(ctx, queries, db, "a1", &Result{Tags: []string{testCheatingTag}}); err != nil {
		t.Fatalf("ApplyMetadata: %v", err)
	}

	if err := ApplyAudioMetadata(ctx, queries, db, "w1", &AudioResult{
		Title: "Work",
		Tags:  []string{"Cheating"},
	}); err != nil {
		t.Fatalf("ApplyAudioMetadata: %v", err)
	}

	var total, tagID, count int64

	var name string

	if err := db.QueryRowContext(ctx, `
		SELECT count(*), COALESCE(MIN(id), 0), COALESCE(MIN(name), ''), COALESCE(MIN(count), 0)
		FROM tag
	`).Scan(&total, &tagID, &name, &count); err != nil {
		t.Fatalf("read tag: %v", err)
	}

	if total != 1 || name != testCheatingTag || count != 2 {
		t.Fatalf("tag row = (count %d, id %d, name %q, links %d); want (1, non-zero, cheating, 2)",
			total, tagID, name, count)
	}

	var archiveTagID, audioTagID int64
	if err := db.QueryRowContext(
		ctx,
		"SELECT tag_id FROM archive_tag WHERE archive_id = 'a1'",
	).Scan(&archiveTagID); err != nil {
		t.Fatalf("read archive tag link: %v", err)
	}

	if err := db.QueryRowContext(
		ctx,
		"SELECT tag_id FROM audio_tag WHERE audio_id = 'w1'",
	).Scan(&audioTagID); err != nil {
		t.Fatalf("read audio tag link: %v", err)
	}

	if archiveTagID != tagID || audioTagID != tagID {
		t.Errorf("tag links = (archive %d, audio %d), want both %d", archiveTagID, audioTagID, tagID)
	}
}
