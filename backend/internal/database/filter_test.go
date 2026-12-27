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

CREATE TABLE artist (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT UNIQUE NOT NULL,
    count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE archive_artist (
    archive_id TEXT NOT NULL REFERENCES archive (id) ON DELETE CASCADE,
    artist_id INTEGER NOT NULL REFERENCES artist (id) ON DELETE CASCADE,
    PRIMARY KEY (archive_id, artist_id)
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

const archiveSortFixture = `
INSERT INTO library (id, name, path, type) VALUES
    ('lib1', 'Library One', '/lib1', 'doujinshi'),
    ('lib2', 'Library Two', '/lib2', 'doujinshi');

INSERT INTO archive (id, library_id, title, category, language, page_count, file_path, mod_time, created_at, updated_at) VALUES
    ('s1', 'lib1', 'Alpha', 'manga', 'english', 20, '/lib1/s1.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
    ('s2', 'lib2', 'Beta', 'doujin', 'japanese', 60, '/lib2/s2.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00');

INSERT INTO archive (id, library_id, title, page_count, file_path, mod_time, created_at, updated_at) VALUES
    ('s3', 'lib1', 'Gamma', 100, '/lib1/s3.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00');

INSERT INTO artist (id, name, count) VALUES (1, 'Zeta', 0), (2, 'Alpha', 0);
INSERT INTO archive_artist (archive_id, artist_id) VALUES ('s1', 1), ('s2', 2);

INSERT INTO reading_progress (archive_id, user_id, page, last_read, completed) VALUES
    ('s1', 'user1', 0, '2026-01-01 00:00:00', 1),
    ('s2', 'user1', 29, '2026-01-01 00:00:00', 0);

INSERT INTO archive_rating (archive_id, user_id, rating) VALUES
    ('s1', 'user1', 4),
    ('s2', 'user1', 2);
`

func newArchiveListDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open(sqliteDriverName, ":memory:")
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

func TestArchiveSortOptions(t *testing.T) {
	t.Parallel()

	want := []string{
		sortTitleAsc, sortTitleDesc,
		"artists_desc", "artists_asc",
		"category_desc", "category_asc",
		sortLanguageDesc, sortLanguageAsc,
		"release_date_desc", "release_date_asc",
		"created_at_desc", "created_at_asc",
		"page_count_desc", "page_count_asc",
		"progress_desc", "progress_asc",
		sortRatingDesc, sortRatingAsc,
	}

	got := make([]string, len(SortOptions))
	for i, opt := range SortOptions {
		got[i] = opt.Value
	}

	if !slices.Equal(got, want) {
		t.Fatalf("SortOptions values = %v, want %v", got, want)
	}
}

func TestListArchivesSort(t *testing.T) {
	t.Parallel()

	db, err := sql.Open(sqliteDriverName, ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(t.Context(), archiveListSchema+archiveSortFixture); err != nil {
		t.Fatalf("schema: %v", err)
	}

	tests := map[string]struct {
		sort string
		want []string
	}{
		"title ascending":     {sort: sortTitleAsc, want: []string{"s1", "s2", "s3"}},
		"title descending":    {sort: sortTitleDesc, want: []string{"s3", "s2", "s1"}},
		"artists descending":  {sort: "artists_desc", want: []string{"s1", "s2", "s3"}},
		"artists ascending":   {sort: "artists_asc", want: []string{"s2", "s1", "s3"}},
		"category descending": {sort: "category_desc", want: []string{"s1", "s2", "s3"}},
		"category ascending":  {sort: "category_asc", want: []string{"s2", "s1", "s3"}},
		"language descending": {sort: "language_desc", want: []string{"s2", "s1", "s3"}},
		"language ascending":  {sort: "language_asc", want: []string{"s1", "s2", "s3"}},
		"pages descending":    {sort: "page_count_desc", want: []string{"s3", "s2", "s1"}},
		"pages ascending":     {sort: "page_count_asc", want: []string{"s1", "s2", "s3"}},
		"progress descending": {sort: "progress_desc", want: []string{"s1", "s2", "s3"}},
		"progress ascending":  {sort: "progress_asc", want: []string{"s2", "s1", "s3"}},
		"rating descending":   {sort: "rating_desc", want: []string{"s1", "s2", "s3"}},
		"rating ascending":    {sort: "rating_asc", want: []string{"s2", "s1", "s3"}},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rows, total, err := ListArchives(t.Context(), db, ArchiveFilter{
				UserID: statusUserOne,
				Sort:   tc.sort,
				Limit:  10,
			})
			if err != nil {
				t.Fatalf("ListArchives: %v", err)
			}

			ids := make([]string, len(rows))
			for i, row := range rows {
				ids[i] = row.ID
			}

			if !slices.Equal(ids, tc.want) {
				t.Errorf("ids = %v, want %v", ids, tc.want)
			}

			if total != int64(len(tc.want)) {
				t.Errorf("total = %d, want %d", total, len(tc.want))
			}
		})
	}
}

func archiveIDsFromDB(t *testing.T, db *sql.DB, f ArchiveFilter) []string {
	t.Helper()

	rows, _, err := ListArchives(t.Context(), db, f)
	if err != nil {
		t.Fatalf("ListArchives: %v", err)
	}

	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}

	return ids
}

func TestListArchivesCaseInsensitiveSorts(t *testing.T) {
	t.Parallel()

	db, err := sql.Open(sqliteDriverName, ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)

	fixture := `
INSERT INTO library (id, name, path, type) VALUES ('lib1', 'Library One', '/lib1', 'doujinshi');
INSERT INTO archive (id, library_id, title, category, language, page_count, file_path, mod_time, created_at, updated_at) VALUES
    ('c1', 'lib1', 'alpha', 'beta', 'japanese', 10, '/lib1/c1.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
    ('c2', 'lib1', 'Beta', 'Alpha', 'English', 10, '/lib1/c2.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
    ('c3', 'lib1', 'gamma', 'gamma', 'french', 10, '/lib1/c3.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00');
INSERT INTO artist (id, name, count) VALUES (1, 'Zeta', 0), (2, 'alpha', 0), (3, 'Beta', 0), (4, 'gamma', 0);
INSERT INTO archive_artist (archive_id, artist_id) VALUES ('c1', 1), ('c1', 2), ('c2', 3), ('c3', 4);
`
	if _, err := db.ExecContext(t.Context(), archiveListSchema+fixture); err != nil {
		t.Fatalf("schema: %v", err)
	}

	tests := map[string]struct {
		sort string
		want []string
	}{
		"title ascending":     {sort: sortTitleAsc, want: []string{"c1", "c2", "c3"}},
		"title descending":    {sort: sortTitleDesc, want: []string{"c3", "c2", "c1"}},
		"artists ascending":   {sort: "artists_asc", want: []string{"c1", "c2", "c3"}},
		"artists descending":  {sort: "artists_desc", want: []string{"c3", "c2", "c1"}},
		"category ascending":  {sort: "category_asc", want: []string{"c2", "c1", "c3"}},
		"category descending": {sort: "category_desc", want: []string{"c3", "c1", "c2"}},
		"language ascending":  {sort: sortLanguageAsc, want: []string{"c2", "c3", "c1"}},
		"language descending": {sort: sortLanguageDesc, want: []string{"c1", "c3", "c2"}},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got := archiveIDsFromDB(t, db, ArchiveFilter{
				UserID: statusUserOne,
				Sort:   tc.sort,
				Limit:  10,
			})
			if !slices.Equal(got, tc.want) {
				t.Errorf("ids = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestListArchivesProgressSortClampsInProgress(t *testing.T) {
	t.Parallel()

	db, err := sql.Open(sqliteDriverName, ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)

	fixture := `
INSERT INTO library (id, name, path, type) VALUES ('lib1', 'Library One', '/lib1', 'doujinshi');
INSERT INTO archive (id, library_id, title, page_count, file_path, mod_time, created_at, updated_at) VALUES
    ('p1', 'lib1', 'Completed', 10, '/lib1/p1.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
    ('p2', 'lib1', 'Stale in progress', 10, '/lib1/p2.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
    ('p3', 'lib1', 'Normal in progress', 10, '/lib1/p3.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
    ('p4', 'lib1', 'Unread', 10, '/lib1/p4.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00');
INSERT INTO reading_progress (archive_id, user_id, page, last_read, completed) VALUES
    ('p1', 'user1', 9, '2026-01-01 00:00:00', 1),
    ('p2', 'user1', 250, '2026-01-01 00:00:00', 0),
    ('p3', 'user1', 4, '2026-01-01 00:00:00', 0);
`
	if _, err := db.ExecContext(t.Context(), archiveListSchema+fixture); err != nil {
		t.Fatalf("schema: %v", err)
	}

	desc := archiveIDsFromDB(t, db, ArchiveFilter{UserID: statusUserOne, Sort: "progress_desc", Limit: 10})
	if want := []string{"p1", "p2", "p3", "p4"}; !slices.Equal(desc, want) {
		t.Errorf("descending ids = %v, want %v", desc, want)
	}

	asc := archiveIDsFromDB(t, db, ArchiveFilter{UserID: statusUserOne, Sort: "progress_asc", Limit: 10})
	if want := []string{"p3", "p2", "p1", "p4"}; !slices.Equal(asc, want) {
		t.Errorf("ascending ids = %v, want %v", asc, want)
	}
}

func TestListArchivesSortBracketedTitles(t *testing.T) {
	t.Parallel()

	db, err := sql.Open(sqliteDriverName, ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)

	fixture := `
INSERT INTO library (id, name, path, type) VALUES ('lib1', 'Library One', '/lib1', 'doujinshi');
INSERT INTO archive (id, library_id, title, file_path, mod_time, created_at, updated_at) VALUES
    ('b1', 'lib1', '[Zeta Circle] Jogging', '/lib1/b1.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
    ('b2', 'lib1', '(Zeta Group) Alpha', '/lib1/b2.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
    ('b3', 'lib1', 'Middle', '/lib1/b3.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
    ('b4', 'lib1', '[Circle] [Artist] 2 Beta', '/lib1/b4.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
    ('b5', 'lib1', '123 Numeric', '/lib1/b5.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
    ('b6', 'lib1', '[Circle] - (Artist) Bravo', '/lib1/b6.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
    ('b7', 'lib1', '[Circle] [Artist] [Series] Charlie', '/lib1/b7.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
    ('b8', 'lib1', '[Circle] 2nd Season', '/lib1/b8.zip', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '2026-01-01 00:00:00');
`
	if _, err := db.ExecContext(t.Context(), archiveListSchema+fixture); err != nil {
		t.Fatalf("schema: %v", err)
	}

	asc := archiveIDsFromDB(t, db, ArchiveFilter{UserID: statusUserOne, Sort: sortTitleAsc, Limit: 10})
	if want := []string{"b5", "b4", "b8", "b2", "b6", "b7", "b1", "b3"}; !slices.Equal(asc, want) {
		t.Errorf("ascending ids = %v, want %v", asc, want)
	}

	desc := archiveIDsFromDB(t, db, ArchiveFilter{UserID: statusUserOne, Sort: sortTitleDesc, Limit: 10})
	if want := []string{"b3", "b1", "b7", "b6", "b2", "b8", "b4", "b5"}; !slices.Equal(desc, want) {
		t.Errorf("descending ids = %v, want %v", desc, want)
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
