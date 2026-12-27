package database

import (
	"Shoka/internal/metadata"
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// AudioFilter describes the criteria, ordering, and paging applied when
// listing audio works. Zero values mean the corresponding condition is not
// applied. LibraryIDs is tri-state like ArchiveFilter.LibraryIDs: nil is
// unrestricted, a non-nil empty slice restricts to nothing.
type AudioFilter struct {
	LibraryID     string
	LibraryIDs    []string
	Query         string
	Artists       []string
	Tags          []string
	Circles       []string
	VoiceActors   []string
	FavoritesOnly bool
	// PlayedOnly restricts the list to works the caller has marked played.
	PlayedOnly bool
	// PlayStatus filters to the caller's play state: unplayed, in_progress, or
	// finished. Empty means no filter.
	PlayStatus string
	Rating     int
	// Sort selects the ordering; unknown values fall back to title_asc.
	Sort   string
	Limit  int64
	Offset int64
	UserID string
}

// AudioListRow is one row of the audio list.
type AudioListRow struct {
	ID              string
	Title           string
	LibraryID       string
	DurationSeconds int64
	ReleaseDate     *time.Time
	Language        *string
	Circle          *string
	UpdatedAt       time.Time
}

// addAudioRelationFilterNames appends one EXISTS clause per value, requiring
// the work to be linked to every named row (AND semantics). Table and column
// arguments are caller-supplied constants, never user input.
func addAudioRelationFilterNames(sb *strings.Builder, args *[]any, joinTable, entityTable, joinCol string, names []string) {
	for _, name := range names {
		if name == "" {
			continue
		}

		fmt.Fprintf(
			sb,
			"AND EXISTS (SELECT 1 FROM %s JOIN %s ON %s.%s = %s.id WHERE %s.audio_id = audio.id AND %s.name = ?) ",
			joinTable, entityTable, joinTable, joinCol, entityTable, joinTable, entityTable,
		)

		*args = append(*args, name)
	}
}

// buildAudioWhere assembles the WHERE clause shared by the page and count
// queries.
func buildAudioWhere(f AudioFilter) (string, []any) {
	var (
		sb   strings.Builder
		args []any
	)

	sb.WriteString("WHERE library.type = 'audio' ")

	switch {
	case f.LibraryID != "":
		sb.WriteString("AND audio.library_id = ? ")

		args = append(args, f.LibraryID)
	case f.LibraryIDs != nil:
		if len(f.LibraryIDs) == 0 {
			sb.WriteString("AND 1=0 ")
		} else {
			sb.WriteString("AND audio.library_id IN (")
			sb.WriteString(strings.TrimSuffix(strings.Repeat("?,", len(f.LibraryIDs)), ","))
			sb.WriteString(") ")

			for _, id := range f.LibraryIDs {
				args = append(args, id)
			}
		}
	}

	if f.FavoritesOnly {
		sb.WriteString("AND EXISTS (SELECT 1 FROM audio_favorite af WHERE af.audio_id = audio.id AND af.user_id = ?) ")

		args = append(args, f.UserID)
	}

	if f.PlayedOnly {
		sb.WriteString("AND EXISTS (SELECT 1 FROM audio_played ap WHERE ap.audio_id = audio.id AND ap.user_id = ?) ")

		args = append(args, f.UserID)
	}

	if f.Rating > 0 {
		sb.WriteString("AND EXISTS (SELECT 1 FROM audio_rating ar WHERE ar.audio_id = audio.id AND ar.user_id = ? AND ar.rating = ?) ")

		args = append(args, f.UserID, f.Rating)
	}

	switch f.PlayStatus {
	case "unplayed":
		sb.WriteString("AND NOT EXISTS (SELECT 1 FROM audio_played ap WHERE ap.audio_id = audio.id AND ap.user_id = ?) ")

		args = append(args, f.UserID)
	case "in_progress":
		sb.WriteString("AND EXISTS (SELECT 1 FROM audio_played ap WHERE ap.audio_id = audio.id AND ap.user_id = ? AND ap.completed = 0) ")

		args = append(args, f.UserID)
	case "finished":
		sb.WriteString("AND EXISTS (SELECT 1 FROM audio_played ap WHERE ap.audio_id = audio.id AND ap.user_id = ? AND ap.completed = 1) ")

		args = append(args, f.UserID)
	}

	addAudioRelationFilterNames(&sb, &args, "audio_artist", "artist", "artist_id", f.Artists)
	addAudioRelationFilterNames(&sb, &args, "audio_tag", "tag", "tag_id", f.Tags)
	addAudioRelationFilterNames(&sb, &args, "audio_circle", "circle", "circle_id", f.Circles)
	addAudioRelationFilterNames(&sb, &args, "audio_voice_actor", "voice_actor", "voice_actor_id", f.VoiceActors)

	if query := strings.TrimSpace(f.Query); utf8.RuneCountInString(query) >= 3 {
		sb.WriteString("AND audio.id IN (SELECT audio_id FROM audio_fts WHERE audio_fts MATCH ?) ")

		args = append(args, ftsQuery(query))
	}

	return sb.String(), args
}

const (
	audioCircleExpr = "(SELECT c.name FROM audio_circle ac JOIN circle c ON c.id = ac.circle_id WHERE ac.audio_id = audio.id LIMIT 1)"
	audioStatusExpr = "CASE WHEN audio_played.audio_id IS NULL THEN 0 WHEN audio_played.completed = 1 THEN 2 ELSE 1 END"
)

// AudioSortOptions holds every sort order accepted by GET /api/audio, in the
// order they are offered to clients. SortOption and its clause are shared with
// the archive list, so the clause is always a trusted constant.
var AudioSortOptions = []SortOption{
	{"title_asc", "Title (A–Z)", titleSortExpr("audio.title") + " COLLATE NOCASE ASC, audio.title ASC, audio.id ASC"},
	{"title_desc", "Title (Z–A)", titleSortExpr("audio.title") + " COLLATE NOCASE DESC, audio.title ASC, audio.id ASC"},
	{"circle_desc", "Circle (Z–A)", audioCircleExpr + " IS NULL, " + audioCircleExpr + " COLLATE NOCASE DESC, audio.title ASC, audio.id ASC"},
	{"circle_asc", "Circle (A–Z)", audioCircleExpr + " IS NULL, " + audioCircleExpr + " COLLATE NOCASE ASC, audio.title ASC, audio.id ASC"},
	{"language_desc", "Language (Z–A)", "audio.language IS NULL, audio.language COLLATE NOCASE DESC, audio.title ASC, audio.id ASC"},
	{"language_asc", "Language (A–Z)", "audio.language IS NULL, audio.language COLLATE NOCASE ASC, audio.title ASC, audio.id ASC"},
	{"duration_desc", "Duration (Longest–Shortest)", "audio.duration_seconds DESC, audio.title ASC, audio.id ASC"},
	{"duration_asc", "Duration (Shortest–Longest)", "audio.duration_seconds ASC, audio.title ASC, audio.id ASC"},
	{"release_date_desc", "Release Date (Newest)", "audio.release_date IS NULL, audio.release_date DESC, audio.id ASC"},
	{"release_date_asc", "Release Date (Oldest)", "audio.release_date IS NULL, audio.release_date ASC, audio.id ASC"},
	{"created_at_desc", "Date Added (Newest)", "audio.created_at DESC, audio.id ASC"},
	{"created_at_asc", "Date Added (Oldest)", "audio.created_at ASC, audio.id ASC"},
	{"played_at_desc", "Recently Played", "audio_played.played_at IS NULL, audio_played.played_at DESC, audio.id ASC"},
	{"status_desc", "Status (Played–Unplayed)", audioStatusExpr + " DESC, audio.title ASC, audio.id ASC"},
	{"status_asc", "Status (Unplayed–Played)", audioStatusExpr + " ASC, audio.title ASC, audio.id ASC"},
	{"rating_desc", "Rating (High–Low)", "audio_rating.rating IS NULL, audio_rating.rating DESC, audio.title ASC, audio.id ASC"},
	{"rating_asc", "Rating (Low–High)", "audio_rating.rating IS NULL, audio_rating.rating ASC, audio.title ASC, audio.id ASC"},
}

const defaultAudioSort = "title_asc"

// resolveAudioSort maps the public "sort" parameter to an ORDER BY clause.
// Only constants are returned, so the value can be concatenated into the
// statement safely; unknown values fall back to the historical title order.
func resolveAudioSort(sort string) string {
	for _, opt := range AudioSortOptions {
		if opt.Value == sort {
			return opt.clause
		}
	}

	for _, opt := range AudioSortOptions {
		if opt.Value == defaultAudioSort {
			return opt.clause
		}
	}

	return "audio.title ASC, audio.id ASC"
}

// audioSortJoin adds the caller's play or rating row only when the ordering
// needs it, avoiding the extra join on every list request. The sorts are
// mutually exclusive, so one user-id placeholder is enough.
func audioSortJoin(sort string) string {
	switch sort {
	case "played_at_desc", "status_desc", "status_asc":
		return "LEFT JOIN audio_played ON audio.id = audio_played.audio_id AND audio_played.user_id = ? "
	case "rating_desc", "rating_asc":
		return "LEFT JOIN audio_rating ON audio.id = audio_rating.audio_id AND audio_rating.user_id = ? "
	default:
		return ""
	}
}

// ListAudio returns one page of audio works matching f, along with the total
// number of rows matching the filter regardless of limit and offset.
func ListAudio(ctx context.Context, db *sql.DB, f AudioFilter) ([]AudioListRow, int64, error) {
	whereSQL, whereArgs := buildAudioWhere(f)

	var total int64

	countSQL := "SELECT COUNT(*) FROM audio JOIN library ON library.id = audio.library_id " + whereSQL
	if err := db.QueryRowContext(ctx, countSQL, whereArgs...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count audio: %w", err)
	}

	join := audioSortJoin(f.Sort)

	//nolint:gosec // G202: concatenation is of trusted constants; all values are bound parameters
	selectSQL := `SELECT audio.id, audio.title, audio.library_id, audio.duration_seconds,
		audio.release_date, audio.language,
		` + audioCircleExpr + ` AS circle,
		audio.updated_at
	FROM audio
	JOIN library ON library.id = audio.library_id
	` + join + whereSQL + " ORDER BY " + resolveAudioSort(f.Sort) + " LIMIT ? OFFSET ?"

	selectArgs := make([]any, 0, len(whereArgs)+3)
	if join != "" {
		selectArgs = append(selectArgs, f.UserID)
	}

	selectArgs = append(selectArgs, whereArgs...)
	selectArgs = append(selectArgs, f.Limit, f.Offset)

	rows, err := db.QueryContext(ctx, selectSQL, selectArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list audio: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var items []AudioListRow

	for rows.Next() {
		var row AudioListRow
		if err := rows.Scan(
			&row.ID, &row.Title, &row.LibraryID, &row.DurationSeconds,
			&row.ReleaseDate, &row.Language, &row.Circle, &row.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan audio row: %w", err)
		}

		items = append(items, row)
	}

	return items, total, rows.Err()
}

// RandomAudio returns the id of one audio work matching f, chosen uniformly.
// Sort/Limit/Offset are ignored. Returns sql.ErrNoRows when nothing matches.
func RandomAudio(ctx context.Context, db *sql.DB, f AudioFilter) (string, error) {
	whereSQL, whereArgs := buildAudioWhere(f)

	query := "SELECT audio.id FROM audio JOIN library ON library.id = audio.library_id " +
		whereSQL + " ORDER BY RANDOM() LIMIT 1"

	var id string
	if err := db.QueryRowContext(ctx, query, whereArgs...).Scan(&id); err != nil {
		return "", fmt.Errorf("random audio: %w", err)
	}

	return id, nil
}

// GetBulkAudioMetadata returns each audio work's current relation names,
// keyed by id, for the merge in a bulk edit. Every requested id is present.
func GetBulkAudioMetadata(ctx context.Context, db *sql.DB, audioIDs []string) (map[string]*metadata.AudioResult, error) {
	result := make(map[string]*metadata.AudioResult, len(audioIDs))
	for _, id := range audioIDs {
		result[id] = &metadata.AudioResult{}
	}

	artists, err := getRelationNames(ctx, db, "audio_artist", "artist", "artist_id", "audio_id", audioIDs)
	if err != nil {
		return nil, fmt.Errorf("get artists: %w", err)
	}

	tags, err := getRelationNames(ctx, db, "audio_tag", "tag", "tag_id", "audio_id", audioIDs)
	if err != nil {
		return nil, fmt.Errorf("get tags: %w", err)
	}

	circles, err := getRelationNames(ctx, db, "audio_circle", "circle", "circle_id", "audio_id", audioIDs)
	if err != nil {
		return nil, fmt.Errorf("get circles: %w", err)
	}

	voiceActors, err := getRelationNames(ctx, db, "audio_voice_actor", "voice_actor", "voice_actor_id", "audio_id", audioIDs)
	if err != nil {
		return nil, fmt.Errorf("get voice actors: %w", err)
	}

	for id, r := range result {
		r.Artists = artists[id]
		r.Tags = tags[id]
		r.Circles = circles[id]
		r.VoiceActors = voiceActors[id]
	}

	return result, nil
}
