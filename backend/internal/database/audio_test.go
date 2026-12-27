package database

import (
	"Shoka/internal/database/sqlc"
	"database/sql"
	"errors"
	"slices"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

// Ids the sort cases reuse; audioOne/audioTwo are shared with custom_test.go.
const (
	audioListUser    = "user1"
	audioThree       = "au3"
	sortTitleAsc     = "title_asc"
	sortTitleDesc    = "title_desc"
	sortLanguageDesc = "language_desc"
	sortLanguageAsc  = "language_asc"
	sortRatingDesc   = "rating_desc"
	sortRatingAsc    = "rating_asc"
)

const audioListSchema = `
CREATE TABLE library (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL,
    path TEXT NOT NULL UNIQUE,
    type TEXT NOT NULL
);

CREATE TABLE circle (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT UNIQUE NOT NULL,
    count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE audio (
    id TEXT PRIMARY KEY NOT NULL,
    library_id TEXT NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    folder_path TEXT UNIQUE NOT NULL,
    mod_time DATETIME NOT NULL,
    duration_seconds INTEGER NOT NULL DEFAULT 0,
    release_date DATETIME,
    language TEXT,
    cover_index INTEGER NOT NULL DEFAULT 0,
    cover_url TEXT NOT NULL DEFAULT '',
    dlsite_url TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE TABLE audio_circle (
    audio_id TEXT NOT NULL REFERENCES audio (id) ON DELETE CASCADE,
    circle_id INTEGER NOT NULL REFERENCES circle (id) ON DELETE CASCADE,
    PRIMARY KEY (audio_id, circle_id)
);

CREATE TABLE audio_played (
    audio_id TEXT NOT NULL REFERENCES audio (id) ON DELETE CASCADE,
    user_id TEXT NOT NULL,
    played_at DATETIME NOT NULL,
    completed INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (audio_id, user_id)
);

CREATE TABLE audio_rating (
    audio_id TEXT NOT NULL REFERENCES audio (id) ON DELETE CASCADE,
    user_id TEXT NOT NULL,
    rating INTEGER NOT NULL,
    PRIMARY KEY (audio_id, user_id)
);
`

const audioListFixture = `
INSERT INTO library (id, name, path, type) VALUES ('lib1', 'Audio', '/audio', 'audio');

INSERT INTO audio (id, library_id, title, folder_path, mod_time, created_at, updated_at, release_date, duration_seconds, language) VALUES
    ('au1', 'lib1', 'Beta', '/audio/au1', '2026-01-01', '2026-01-01', '2026-01-01', '2026-01-02', 300, 'japanese'),
    ('au2', 'lib1', 'Alpha', '/audio/au2', '2026-01-01', '2026-01-03', '2026-01-01', '2026-01-01', 100, 'english'),
    ('au3', 'lib1', 'Gamma', '/audio/au3', '2026-01-01', '2026-01-02', '2026-01-01', NULL, 200, NULL);

INSERT INTO circle (id, name, count) VALUES (1, 'Zeta', 0), (2, 'Alpha', 0);
INSERT INTO audio_circle (audio_id, circle_id) VALUES ('au1', 1), ('au2', 2);

INSERT INTO audio_played (audio_id, user_id, played_at, completed) VALUES
    ('au1', 'user1', '2026-02-01', 1),
    ('au3', 'user1', '2026-02-03', 0),
    ('au2', 'user2', '2026-02-04', 1);

INSERT INTO audio_rating (audio_id, user_id, rating) VALUES
    ('au1', 'user1', 4),
    ('au2', 'user1', 2);
`

func newAudioListDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open(sqliteDriverName, ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })
	// :memory: is per-connection, so the fixture would vanish behind the pool.
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(t.Context(), audioListSchema+audioListFixture); err != nil {
		t.Fatalf("schema: %v", err)
	}

	return db
}

func audioIDs(t *testing.T, f AudioFilter) []string {
	t.Helper()

	return audioIDsFromDB(t, newAudioListDB(t), f)
}

func audioIDsFromDB(t *testing.T, db *sql.DB, f AudioFilter) []string {
	t.Helper()

	rows, _, err := ListAudio(t.Context(), db, f)
	if err != nil {
		t.Fatalf("ListAudio: %v", err)
	}

	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}

	return ids
}

func TestListAudioSort(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		filter AudioFilter
		want   []string
	}{
		"default title order": {
			filter: AudioFilter{Limit: 10, UserID: audioListUser},
			want:   []string{audioTwo, audioOne, audioThree},
		},
		"newest added first": {
			filter: AudioFilter{Sort: "created_at_desc", Limit: 10, UserID: audioListUser},
			want:   []string{audioTwo, audioThree, audioOne},
		},
		"newest released first, missing date last": {
			filter: AudioFilter{Sort: "release_date_desc", Limit: 10, UserID: audioListUser},
			want:   []string{audioOne, audioTwo, audioThree},
		},
		"recently played first, unplayed last": {
			filter: AudioFilter{Sort: "played_at_desc", Limit: 10, UserID: audioListUser},
			want:   []string{audioThree, audioOne, audioTwo},
		},
		"circle descending, missing last": {
			filter: AudioFilter{Sort: "circle_desc", Limit: 10, UserID: audioListUser},
			want:   []string{audioOne, audioTwo, audioThree},
		},
		"circle ascending, missing last": {
			filter: AudioFilter{Sort: "circle_asc", Limit: 10, UserID: audioListUser},
			want:   []string{audioTwo, audioOne, audioThree},
		},
		"language descending, missing last": {
			filter: AudioFilter{Sort: sortLanguageDesc, Limit: 10, UserID: audioListUser},
			want:   []string{audioOne, audioTwo, audioThree},
		},
		"language ascending, missing last": {
			filter: AudioFilter{Sort: sortLanguageAsc, Limit: 10, UserID: audioListUser},
			want:   []string{audioTwo, audioOne, audioThree},
		},
		"duration descending": {
			filter: AudioFilter{Sort: "duration_desc", Limit: 10, UserID: audioListUser},
			want:   []string{audioOne, audioThree, audioTwo},
		},
		"duration ascending": {
			filter: AudioFilter{Sort: "duration_asc", Limit: 10, UserID: audioListUser},
			want:   []string{audioTwo, audioThree, audioOne},
		},
		"status descending": {
			filter: AudioFilter{Sort: "status_desc", Limit: 10, UserID: audioListUser},
			want:   []string{audioOne, audioThree, audioTwo},
		},
		"status ascending": {
			filter: AudioFilter{Sort: "status_asc", Limit: 10, UserID: audioListUser},
			want:   []string{audioTwo, audioThree, audioOne},
		},
		"rating descending, missing last": {
			filter: AudioFilter{Sort: sortRatingDesc, Limit: 10, UserID: audioListUser},
			want:   []string{audioOne, audioTwo, audioThree},
		},
		"rating ascending, missing last": {
			filter: AudioFilter{Sort: sortRatingAsc, Limit: 10, UserID: audioListUser},
			want:   []string{audioTwo, audioOne, audioThree},
		},
		"rating sort is scoped to the caller": {
			filter: AudioFilter{Sort: sortRatingDesc, Limit: 10, UserID: "user2"},
			want:   []string{audioTwo, audioOne, audioThree},
		},
		"only played works": {
			filter: AudioFilter{
				Sort:       "played_at_desc",
				PlayedOnly: true,
				Limit:      10,
				UserID:     audioListUser,
			},
			want: []string{audioThree, audioOne},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := audioIDs(t, tt.filter); !slices.Equal(got, tt.want) {
				t.Errorf("ids = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestListAudioCaseInsensitiveSorts(t *testing.T) {
	t.Parallel()

	db, err := sql.Open(sqliteDriverName, ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)

	fixture := `
INSERT INTO library (id, name, path, type) VALUES ('lib1', 'Audio', '/audio', 'audio');
INSERT INTO audio (id, library_id, title, folder_path, mod_time, created_at, updated_at, language) VALUES
    ('c1', 'lib1', 'alpha', '/audio/c1', '2026-01-01', '2026-01-01', '2026-01-01', 'japanese'),
    ('c2', 'lib1', 'Beta', '/audio/c2', '2026-01-01', '2026-01-01', '2026-01-01', 'English'),
    ('c3', 'lib1', 'gamma', '/audio/c3', '2026-01-01', '2026-01-01', '2026-01-01', 'french');
INSERT INTO circle (id, name, count) VALUES (1, 'Zeta', 0), (2, 'Beta', 0), (3, 'gamma', 0);
INSERT INTO audio_circle (audio_id, circle_id) VALUES ('c1', 1), ('c2', 2), ('c3', 3);
`
	if _, err := db.ExecContext(t.Context(), audioListSchema+fixture); err != nil {
		t.Fatalf("schema: %v", err)
	}

	tests := map[string]struct {
		sort string
		want []string
	}{
		"title ascending":     {sort: sortTitleAsc, want: []string{"c1", "c2", "c3"}},
		"title descending":    {sort: sortTitleDesc, want: []string{"c3", "c2", "c1"}},
		"circle ascending":    {sort: "circle_asc", want: []string{"c2", "c3", "c1"}},
		"circle descending":   {sort: "circle_desc", want: []string{"c1", "c3", "c2"}},
		"language ascending":  {sort: sortLanguageAsc, want: []string{"c2", "c3", "c1"}},
		"language descending": {sort: sortLanguageDesc, want: []string{"c1", "c3", "c2"}},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got := audioIDsFromDB(t, db, AudioFilter{
				UserID: audioListUser,
				Sort:   tc.sort,
				Limit:  10,
			})
			if !slices.Equal(got, tc.want) {
				t.Errorf("ids = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestListAudioSortBracketedTitles(t *testing.T) {
	t.Parallel()

	db := newAudioListDB(t)
	if _, err := db.ExecContext(t.Context(), `
INSERT INTO audio (id, library_id, title, folder_path, mod_time, created_at, updated_at) VALUES
    ('au4', 'lib1', '(Circle) Delta', '/audio/au4', '2026-01-01', '2026-01-01', '2026-01-01'),
    ('au5', 'lib1', '[Artist] Echo', '/audio/au5', '2026-01-01', '2026-01-01', '2026-01-01'),
    ('au6', 'lib1', '[Circle] - (Artist) Foxtrot', '/audio/au6', '2026-01-01', '2026-01-01', '2026-01-01'),
    ('au7', 'lib1', '[Circle] [Artist] [Series] Golf', '/audio/au7', '2026-01-01', '2026-01-01', '2026-01-01'),
    ('au8', 'lib1', '[Circle] 2nd Season', '/audio/au8', '2026-01-01', '2026-01-01', '2026-01-01');
`); err != nil {
		t.Fatalf("setup: %v", err)
	}

	asc := audioIDsFromDB(t, db, AudioFilter{UserID: audioListUser, Sort: sortTitleAsc, Limit: 10})
	if want := []string{"au8", audioTwo, audioOne, "au4", "au5", "au6", audioThree, "au7"}; !slices.Equal(asc, want) {
		t.Errorf("ascending ids = %v, want %v", asc, want)
	}

	desc := audioIDsFromDB(t, db, AudioFilter{UserID: audioListUser, Sort: sortTitleDesc, Limit: 10})
	if want := []string{"au7", audioThree, "au6", "au5", "au4", audioOne, audioTwo, "au8"}; !slices.Equal(desc, want) {
		t.Errorf("descending ids = %v, want %v", desc, want)
	}
}

func TestListAudioPlayStatus(t *testing.T) {
	t.Parallel()

	db := newAudioListDB(t)
	if _, err := db.ExecContext(t.Context(), `UPDATE audio_played SET completed = 0 WHERE audio_id = 'au3' AND user_id = 'user1'`); err != nil {
		t.Fatalf("setup: %v", err)
	}

	tests := map[string]struct {
		user       string
		playStatus string
		want       []string
	}{
		"unplayed":               {audioListUser, "unplayed", []string{audioTwo}},
		"in progress":            {audioListUser, statusInProgress, []string{audioThree}},
		"finished":               {audioListUser, "finished", []string{audioOne}},
		"no filter":              {audioListUser, "", []string{audioOne, audioTwo, audioThree}},
		"other user unplayed":    {statusUserTwo, "unplayed", []string{audioOne, audioThree}},
		"other user finished":    {statusUserTwo, "finished", []string{audioTwo}},
		"unknown status ignored": {audioListUser, "bogus", []string{audioOne, audioTwo, audioThree}},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rows, total, err := ListAudio(t.Context(), db, AudioFilter{
				UserID:     tc.user,
				PlayStatus: tc.playStatus,
				Limit:      10,
			})
			if err != nil {
				t.Fatalf("ListAudio: %v", err)
			}

			ids := make([]string, len(rows))
			for i, row := range rows {
				ids[i] = row.ID
			}

			assertListedIDs(t, ids, total, tc.want)
		})
	}

	id, err := RandomAudio(t.Context(), db, AudioFilter{UserID: audioListUser, PlayStatus: statusInProgress})
	if err != nil {
		t.Fatalf("RandomAudio in progress: %v", err)
	}

	if id != audioThree {
		t.Fatalf("RandomAudio in progress id = %q, want %s", id, audioThree)
	}

	_, err = RandomAudio(t.Context(), db, AudioFilter{UserID: statusUserTwo, PlayStatus: statusInProgress})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("RandomAudio no match err = %v, want sql.ErrNoRows", err)
	}
}

func TestAudioSortOptions(t *testing.T) {
	t.Parallel()

	want := []string{
		sortTitleAsc, sortTitleDesc,
		"circle_desc", "circle_asc",
		sortLanguageDesc, sortLanguageAsc,
		"duration_desc", "duration_asc",
		"release_date_desc", "release_date_asc",
		"created_at_desc", "created_at_asc",
		"played_at_desc",
		"status_desc", "status_asc",
		sortRatingDesc, sortRatingAsc,
	}

	got := make([]string, len(AudioSortOptions))
	for i, opt := range AudioSortOptions {
		got[i] = opt.Value
	}

	if !slices.Equal(got, want) {
		t.Fatalf("AudioSortOptions values = %v, want %v", got, want)
	}

	if got, want := resolveAudioSort("bogus"), resolveAudioSort(defaultAudioSort); got != want {
		t.Errorf("resolveAudioSort(bogus) = %q, want default %q", got, want)
	}
}

// Marking an already-played work must bump played_at, otherwise "Recently
// Played" would only ever reflect the first time each work was marked.
func TestMarkAudioPlayedBumpsTimestamp(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	t.Run("single", func(t *testing.T) {
		t.Parallel()

		db := newAudioListDB(t)

		if _, err := db.ExecContext(ctx,
			"UPDATE audio_played SET played_at = '2020-01-01' WHERE audio_id = ? AND user_id = ?",
			audioOne, audioListUser,
		); err != nil {
			t.Fatalf("age played_at: %v", err)
		}

		err := sqlc.New(db).MarkAudioPlayed(ctx, sqlc.MarkAudioPlayedParams{
			AudioID: audioOne,
			UserID:  audioListUser,
		})
		if err != nil {
			t.Fatalf("MarkAudioPlayed: %v", err)
		}

		assertPlayedAtBumped(t, db, audioOne)
	})

	t.Run("started work becomes finished", func(t *testing.T) {
		t.Parallel()

		db := newAudioListDB(t)

		if _, err := db.ExecContext(ctx,
			"UPDATE audio_played SET played_at = '2020-01-01', completed = 0 WHERE audio_id = ? AND user_id = ?",
			audioOne, audioListUser,
		); err != nil {
			t.Fatalf("age played_at: %v", err)
		}

		err := sqlc.New(db).MarkAudioPlayed(ctx, sqlc.MarkAudioPlayedParams{
			AudioID: audioOne,
			UserID:  audioListUser,
		})
		if err != nil {
			t.Fatalf("MarkAudioPlayed: %v", err)
		}

		assertPlayedAtBumped(t, db, audioOne)
	})

	t.Run("bulk", func(t *testing.T) {
		t.Parallel()

		db := newAudioListDB(t)

		if _, err := db.ExecContext(ctx,
			"UPDATE audio_played SET played_at = '2020-01-01', completed = 0 WHERE audio_id = ? AND user_id = ?",
			audioOne, audioListUser,
		); err != nil {
			t.Fatalf("age played_at: %v", err)
		}

		err := sqlc.New(db).MarkAudioPlayedBulk(ctx, sqlc.MarkAudioPlayedBulkParams{
			Uid: audioListUser,
			Ids: []string{audioOne, audioTwo},
		})
		if err != nil {
			t.Fatalf("MarkAudioPlayedBulk: %v", err)
		}

		assertPlayedAtBumped(t, db, audioOne)
		assertPlayedAtBumped(t, db, audioTwo)
	})
}

func TestMarkAudioStartedPreservesCompletion(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	t.Run("finished work stays finished", func(t *testing.T) {
		t.Parallel()

		db := newAudioListDB(t)

		if _, err := db.ExecContext(ctx,
			"UPDATE audio_played SET played_at = '2020-01-01' WHERE audio_id = ? AND user_id = ?",
			audioOne, audioListUser,
		); err != nil {
			t.Fatalf("age played_at: %v", err)
		}

		err := sqlc.New(db).MarkAudioStarted(ctx, sqlc.MarkAudioStartedParams{
			AudioID: audioOne,
			UserID:  audioListUser,
		})
		if err != nil {
			t.Fatalf("MarkAudioStarted: %v", err)
		}

		assertPlayedAtBumped(t, db, audioOne)
	})

	t.Run("new start is unfinished", func(t *testing.T) {
		t.Parallel()

		db := newAudioListDB(t)

		err := sqlc.New(db).MarkAudioStarted(ctx, sqlc.MarkAudioStartedParams{
			AudioID: audioTwo,
			UserID:  audioListUser,
		})
		if err != nil {
			t.Fatalf("MarkAudioStarted: %v", err)
		}

		var total, completed int
		if err := db.QueryRowContext(ctx,
			"SELECT count(*), coalesce(sum(completed = 1), 0) FROM audio_played WHERE audio_id = ? AND user_id = ?",
			audioTwo, audioListUser,
		).Scan(&total, &completed); err != nil {
			t.Fatalf("read play state: %v", err)
		}

		if total != 1 || completed != 0 {
			t.Errorf("new start state = rows:%d completed:%d, want rows:1 completed:0", total, completed)
		}
	})
}

func assertPlayedAtBumped(t *testing.T, db *sql.DB, audioID string) {
	t.Helper()

	var total, stale, completed int
	if err := db.QueryRowContext(t.Context(),
		`SELECT count(*),
			coalesce(sum(played_at = '2020-01-01'), 0),
			coalesce(sum(completed = 1), 0)
		FROM audio_played WHERE audio_id = ? AND user_id = ?`,
		audioID, audioListUser,
	).Scan(&total, &stale, &completed); err != nil {
		t.Fatalf("read played_at for %s: %v", audioID, err)
	}

	if total != 1 || stale != 0 || completed != 1 {
		t.Errorf(
			"%s played state wrong (rows=%d, stale=%d, completed=%d)",
			audioID, total, stale, completed,
		)
	}
}

// TestUpdateAudioCoverIndexKeepsMetadata locks the "presentation state, not
// metadata" contract: picking a cover must not resurface the work in
// "recently updated" or touch any metadata column.
func TestUpdateAudioCoverIndexKeepsMetadata(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	queries := sqlc.New(newAudioListDB(t))

	before, err := queries.GetAudioByID(ctx, audioOne)
	if err != nil {
		t.Fatalf("get audio before: %v", err)
	}

	if err := queries.UpdateAudioCoverIndex(ctx, sqlc.UpdateAudioCoverIndexParams{
		ID:         audioOne,
		CoverIndex: 2,
	}); err != nil {
		t.Fatalf("update cover index: %v", err)
	}

	after, err := queries.GetAudioByID(ctx, audioOne)
	if err != nil {
		t.Fatalf("get audio after: %v", err)
	}

	if after.CoverIndex != 2 {
		t.Errorf("cover_index = %d, want 2", after.CoverIndex)
	}

	if after.Title != before.Title {
		t.Errorf("title changed from %q to %q", before.Title, after.Title)
	}

	if !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("updated_at moved from %s to %s", before.UpdatedAt, after.UpdatedAt)
	}
}

func TestListAudioLibraryIDs(t *testing.T) {
	t.Parallel()

	db := newAudioListDB(t)

	if _, err := db.ExecContext(t.Context(), `
		INSERT INTO library (id, name, path, type) VALUES ('lib2', 'Audio Two', '/audio2', 'audio');
		INSERT INTO audio (id, library_id, title, folder_path, mod_time, created_at, updated_at) VALUES
			('au4', 'lib2', 'Delta', '/audio2/au4', '2026-01-01', '2026-01-01', '2026-01-01');
	`); err != nil {
		t.Fatalf("insert second library: %v", err)
	}

	rows, total, err := ListAudio(t.Context(), db, AudioFilter{
		LibraryIDs: []string{libraryTwo},
		Limit:      10,
		UserID:     audioListUser,
	})
	if err != nil {
		t.Fatalf("ListAudio: %v", err)
	}

	if len(rows) != 1 || rows[0].ID != "au4" || total != 1 {
		t.Fatalf("rows = %v, total = %d, want [au4], 1", rows, total)
	}

	rows, total, err = ListAudio(t.Context(), db, AudioFilter{
		LibraryIDs: []string{},
		Limit:      10,
		UserID:     audioListUser,
	})
	if err != nil {
		t.Fatalf("ListAudio empty ids: %v", err)
	}

	if len(rows) != 0 || total != 0 {
		t.Fatalf("rows = %v, total = %d, want none", rows, total)
	}
}

func TestRandomAudio(t *testing.T) {
	t.Parallel()

	db := newAudioListDB(t)

	id, err := RandomAudio(t.Context(), db, AudioFilter{PlayedOnly: true, UserID: "user2"})
	if err != nil {
		t.Fatalf("RandomAudio: %v", err)
	}

	if id != "au2" {
		t.Fatalf("id = %q, want au2", id)
	}

	_, err = RandomAudio(t.Context(), db, AudioFilter{PlayedOnly: true, UserID: "nobody"})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("err = %v, want sql.ErrNoRows", err)
	}
}
