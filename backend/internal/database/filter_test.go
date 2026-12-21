package database

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

const (
	statusUserOne    = "user1"
	statusUserTwo    = "user2"
	statusUnread     = "unread"
	statusInProgress = "in_progress"
	statusCompleted  = "completed"
)

const archiveListSchema = `
CREATE TABLE library (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL,
    path TEXT NOT NULL UNIQUE,
    type TEXT NOT NULL
);

CREATE TABLE archive (
    id TEXT PRIMARY KEY NOT NULL,
    library_id TEXT NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    summary TEXT,
    language TEXT,
    category TEXT,
    page_count INTEGER NOT NULL DEFAULT 0,
    file_path TEXT NOT NULL,
    file_size INTEGER NOT NULL DEFAULT 0,
    mod_time DATETIME NOT NULL,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    release_date DATETIME,
    cover_page INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE reading_progress (
    archive_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    page INTEGER,
    last_read DATETIME,
    completed INTEGER,
    PRIMARY KEY (archive_id, user_id)
);

CREATE TABLE archive_rating (
    archive_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    rating INTEGER NOT NULL,
    PRIMARY KEY (archive_id, user_id)
);

CREATE VIRTUAL TABLE archive_fts USING fts5(
    archive_id UNINDEXED,
    title,
    summary,
    artists,
    tags,
    parodies,
    circles,
    characters,
    category,
    tokenize='trigram'
);
`

const archiveListFixture = `
INSERT INTO library (id, name, path, type) VALUES
    ('lib1', 'Library One', '/lib1', 'doujinshi'),
    ('lib2', 'Library Two', '/lib2', 'doujinshi');

INSERT INTO archive (id, library_id, title, file_path, mod_time, created_at, updated_at) VALUES
    ('a1', 'lib1', 'Shared needle one', '/lib1/a1.zip', '2026-01-01 00:00:00', '2026-01-02 00:00:00', '2026-01-02 00:00:00'),
    ('a2', 'lib2', 'Other needle two', '/lib2/a2.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00');

INSERT INTO archive_fts (archive_id, title) VALUES
    ('a1', 'Shared needle one'),
    ('a2', 'Other needle two');
`

func newArchiveListDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })
	// :memory: is per-connection, so the fixture would vanish behind the pool.
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(t.Context(), archiveListSchema+archiveListFixture); err != nil {
		t.Fatalf("schema: %v", err)
	}

	return db
}

func TestBuildWhereLibraryScope(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		filter         ArchiveFilter
		wantContains   string
		wantNotContain string
		wantArgs       []any
	}{
		"explicit library": {
			filter:         ArchiveFilter{LibraryID: libraryOne},
			wantContains:   "AND archive.library_id = ? ",
			wantNotContain: "IN (",
			wantArgs:       []any{libraryOne},
		},
		"library id list": {
			filter:         ArchiveFilter{LibraryIDs: []string{"a", "b"}},
			wantContains:   "AND archive.library_id IN (?,?) ",
			wantNotContain: "1=0",
			wantArgs:       []any{"a", "b"},
		},
		"empty library id list": {
			filter:         ArchiveFilter{LibraryIDs: []string{}},
			wantContains:   "AND 1=0 ",
			wantNotContain: "library_id",
			wantArgs:       nil,
		},
		"unrestricted": {
			filter:         ArchiveFilter{},
			wantNotContain: "library_id",
		},
		"query at least three runes": {
			filter:       ArchiveFilter{Query: "needle"},
			wantContains: "archive_fts MATCH ?",
			wantArgs:     []any{`"needle"`},
		},
		"query shorter than three runes": {
			filter:         ArchiveFilter{Query: "ne"},
			wantNotContain: "MATCH",
		},
		"read status unread": {
			filter:       ArchiveFilter{UserID: statusUserOne, ReadStatus: statusUnread},
			wantContains: "NOT EXISTS (SELECT 1 FROM reading_progress rp",
			wantArgs:     []any{statusUserOne},
		},
		"read status in progress": {
			filter:       ArchiveFilter{UserID: statusUserOne, ReadStatus: statusInProgress},
			wantContains: "rp.completed = 0",
			wantArgs:     []any{statusUserOne},
		},
		"read status completed": {
			filter:       ArchiveFilter{UserID: statusUserOne, ReadStatus: statusCompleted},
			wantContains: "rp.completed = 1",
			wantArgs:     []any{statusUserOne},
		},
		"unknown read status ignored": {
			filter:         ArchiveFilter{ReadStatus: "bogus"},
			wantNotContain: "reading_progress",
			wantArgs:       nil,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			where, args := buildWhere(tc.filter)

			if tc.wantContains != "" && !strings.Contains(where, tc.wantContains) {
				t.Fatalf("where %q does not contain %q", where, tc.wantContains)
			}

			if tc.wantNotContain != "" && strings.Contains(where, tc.wantNotContain) {
				t.Fatalf("where %q contains %q", where, tc.wantNotContain)
			}

			if !slices.Equal(args, tc.wantArgs) {
				t.Fatalf("args = %#v, want %#v", args, tc.wantArgs)
			}
		})
	}
}

func TestListArchivesReadStatus(t *testing.T) {
	t.Parallel()

	db := newArchiveListDB(t)

	setup := `
INSERT INTO archive (id, library_id, title, file_path, mod_time, created_at, updated_at) VALUES
    ('a3', 'lib1', 'Unread sample', '/lib1/a3.zip', '2026-01-01 00:00:00', '2026-01-03 00:00:00', '2026-01-03 00:00:00');

INSERT INTO reading_progress (archive_id, user_id, page, last_read, completed) VALUES
    ('a1', 'user1', 2, '2026-02-01 00:00:00', 0),
    ('a2', 'user1', 9, '2026-02-02 00:00:00', 1),
    ('a3', 'user2', 9, '2026-02-03 00:00:00', 1);
`
	if _, err := db.ExecContext(t.Context(), setup); err != nil {
		t.Fatalf("setup: %v", err)
	}

	tests := map[string]struct {
		user       string
		readStatus string
		want       []string
	}{
		"unread":               {statusUserOne, statusUnread, []string{"a3"}},
		"in progress":          {statusUserOne, statusInProgress, []string{"a1"}},
		"completed":            {statusUserOne, statusCompleted, []string{"a2"}},
		"no filter":            {statusUserOne, "", []string{"a1", "a2", "a3"}},
		"other user completed": {statusUserTwo, statusCompleted, []string{"a3"}},
		"other user unread":    {statusUserTwo, statusUnread, []string{"a1", "a2"}},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rows, total, err := ListArchives(t.Context(), db, ArchiveFilter{
				UserID:     tc.user,
				ReadStatus: tc.readStatus,
				Limit:      10,
			})
			if err != nil {
				t.Fatalf("ListArchives: %v", err)
			}

			ids := make([]string, len(rows))
			for i, row := range rows {
				ids[i] = row.ID
			}

			assertListedIDs(t, ids, total, tc.want)
		})
	}

	id, err := RandomArchive(t.Context(), db, ArchiveFilter{UserID: statusUserOne, ReadStatus: statusUnread})
	if err != nil {
		t.Fatalf("RandomArchive unread: %v", err)
	}

	if id != "a3" {
		t.Fatalf("RandomArchive unread id = %q, want a3", id)
	}

	_, err = RandomArchive(t.Context(), db, ArchiveFilter{UserID: statusUserTwo, ReadStatus: statusInProgress})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("RandomArchive no match err = %v, want sql.ErrNoRows", err)
	}
}

// assertListedIDs compares a list page's IDs (order-insensitive) and total to
// want.
func assertListedIDs(t *testing.T, ids []string, total int64, want []string) {
	t.Helper()

	slices.Sort(ids)

	if !slices.Equal(ids, want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}

	if total != int64(len(want)) {
		t.Fatalf("total = %d, want %d", total, len(want))
	}
}

func TestListArchivesAcrossLibraries(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		filter ArchiveFilter
		want   []string
	}{
		"explicit library id list": {
			filter: ArchiveFilter{LibraryIDs: []string{libraryOne, libraryTwo}},
			want:   []string{"a1", "a2"},
		},
		"subset of library ids": {
			filter: ArchiveFilter{LibraryIDs: []string{libraryOne}},
			want:   []string{"a1"},
		},
		"single library": {
			filter: ArchiveFilter{LibraryID: libraryOne},
			want:   []string{"a1"},
		},
		"explicit library takes precedence": {
			filter: ArchiveFilter{LibraryID: libraryOne, LibraryIDs: []string{libraryTwo}},
			want:   []string{"a1"},
		},
		"empty library id list": {
			filter: ArchiveFilter{LibraryIDs: []string{}},
			want:   []string{},
		},
		"unrestricted": {
			filter: ArchiveFilter{},
			want:   []string{"a1", "a2"},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			tc.filter.Query = "needle"
			tc.filter.Limit = 10
			tc.filter.UserID = "user1"

			rows, total, err := ListArchives(t.Context(), newArchiveListDB(t), tc.filter)
			if err != nil {
				t.Fatalf("ListArchives: %v", err)
			}

			ids := make([]string, len(rows))
			for i, row := range rows {
				ids[i] = row.ID
			}

			slices.Sort(ids)

			if !slices.Equal(ids, tc.want) {
				t.Fatalf("ids = %v, want %v", ids, tc.want)
			}

			if total != int64(len(tc.want)) {
				t.Fatalf("total = %d, want %d", total, len(tc.want))
			}
		})
	}
}

func TestRandomArchive(t *testing.T) {
	t.Parallel()

	db := newArchiveListDB(t)

	id, err := RandomArchive(t.Context(), db, ArchiveFilter{Query: "Shared needle"})
	if err != nil {
		t.Fatalf("RandomArchive: %v", err)
	}

	if id != "a1" {
		t.Fatalf("id = %q, want a1", id)
	}

	// a2 matches the query but lives in lib2, so the lib1 filter leaves no row.
	_, err = RandomArchive(t.Context(), db, ArchiveFilter{LibraryID: "lib1", Query: "Other needle"})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("err = %v, want sql.ErrNoRows", err)
	}
}
