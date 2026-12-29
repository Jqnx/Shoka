package database

import (
	"Shoka/internal/database/sqlc"
	"Shoka/internal/metadata"
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ArchiveFilter describes the criteria, ordering, and paging applied when
// listing archives. Zero values mean the corresponding condition is not
// applied; HasPHash is tri-state.
type ArchiveFilter struct {
	LibraryID string
	// LibraryIDs is tri-state: nil is unrestricted, a non-nil empty slice
	// restricts to nothing. Ignored when LibraryID is set.
	LibraryIDs []string
	Query      string
	Artists    []string
	Tags       []string
	Characters []string
	Parodies   []string
	Circles    []string
	Language   string
	Category   string
	// HasPHash is tri-state: nil means "don't filter on it at all", which is
	// why it isn't a plain bool.
	HasPHash *bool
	// Rating filters to the caller's own exact star rating (1-5); 0 means
	// no rating filter.
	Rating int
	// ReadStatus filters to the caller's reading state: unread, in_progress,
	// or completed. Empty means no filter.
	ReadStatus string
	Sort       string
	Limit      int64
	Offset     int64
	UserID     string
}

// SortOption is one valid value for a list endpoint's "sort" parameter, with
// the ORDER BY clause it resolves to. SortOptions and AudioSortOptions are the
// single sources of truth for what GET /api/archives and GET /api/audio accept
// — their resolvers and sort-options endpoints read from them. Adding a sort
// whose clause references an additionally joined table (audio's played_at_desc)
// also requires updating the join in that list query.
type SortOption struct {
	Value       string
	DisplayName string
	clause      string
}

// hasNoPHashExpr is true for an archive with none of its sample points
// hashed - the same definition of "hashed" GetAllArchivePHashes uses, so an
// archive whose cover failed to hash but whose interior points succeeded
// still counts as hashed (it's still usable for duplicate detection, which
// needs two comparable points). Backs the has_phash filter.
const hasNoPHashExpr = "(archive.phash_p0 IS NULL AND archive.phash_p25 IS NULL AND archive.phash_p50 IS NULL AND archive.phash_p75 IS NULL)"

const (
	archiveFirstArtistExpr = "(SELECT a.name FROM archive_artist aa JOIN artist a ON a.id = aa.artist_id WHERE aa.archive_id = archive.id ORDER BY a.name COLLATE NOCASE ASC, a.name ASC LIMIT 1)"
	archiveProgressExpr    = "CASE WHEN reading_progress.completed = 1 THEN 101 ELSE MIN(100.0, COALESCE(CAST(reading_progress.page + 1 AS REAL) / NULLIF(archive.page_count, 0) * 100, 0)) END"

	ratingSortDesc = "rating_desc"
	ratingSortAsc  = "rating_asc"
)

// SortOptions holds every sort order accepted by the archive list, in the
// order they are offered to clients.
var SortOptions = []SortOption{
	{"title_asc", "Title (A–Z)", titleSortExpr("archive.title") + " COLLATE NOCASE ASC, archive.title ASC, archive.id ASC"},
	{"title_desc", "Title (Z–A)", titleSortExpr("archive.title") + " COLLATE NOCASE DESC, archive.title ASC, archive.id ASC"},
	{"artists_desc", "Artists (Z–A)", archiveFirstArtistExpr + " IS NULL, " + archiveFirstArtistExpr + " COLLATE NOCASE DESC, archive.title ASC, archive.id ASC"},
	{"artists_asc", "Artists (A–Z)", archiveFirstArtistExpr + " IS NULL, " + archiveFirstArtistExpr + " COLLATE NOCASE ASC, archive.title ASC, archive.id ASC"},
	{"category_desc", "Category (Z–A)", "archive.category IS NULL, archive.category COLLATE NOCASE DESC, archive.title ASC, archive.id ASC"},
	{"category_asc", "Category (A–Z)", "archive.category IS NULL, archive.category COLLATE NOCASE ASC, archive.title ASC, archive.id ASC"},
	{"language_desc", "Language (Z–A)", "archive.language IS NULL, archive.language COLLATE NOCASE DESC, archive.title ASC, archive.id ASC"},
	{"language_asc", "Language (A–Z)", "archive.language IS NULL, archive.language COLLATE NOCASE ASC, archive.title ASC, archive.id ASC"},
	{"release_date_desc", "Release Date (Newest)", "archive.release_date DESC"},
	{"release_date_asc", "Release Date (Oldest)", "archive.release_date ASC"},
	{"created_at_desc", "Date Added (Newest)", "archive.created_at DESC"},
	{"created_at_asc", "Date Added (Oldest)", "archive.created_at ASC"},
	{"page_count_desc", "Page Count (High–Low)", "archive.page_count DESC"},
	{"page_count_asc", "Page Count (Low–High)", "archive.page_count ASC"},
	{"progress_desc", "Progress (Most–Least)", "reading_progress.archive_id IS NULL, " + archiveProgressExpr + " DESC, archive.title ASC, archive.id ASC"},
	{"progress_asc", "Progress (Least–Most)", "reading_progress.archive_id IS NULL, " + archiveProgressExpr + " ASC, archive.title ASC, archive.id ASC"},
	{ratingSortDesc, "Rating (High–Low)", "archive_rating.rating IS NULL, archive_rating.rating DESC"},
	{ratingSortAsc, "Rating (Low–High)", "archive_rating.rating IS NULL, archive_rating.rating ASC"},
}

const defaultSort = "created_at_desc"

func resolveSortClause(options []SortOption, requested, defaultValue, fallback string) string {
	for _, opt := range options {
		if opt.Value == requested {
			return opt.clause
		}
	}

	for _, opt := range options {
		if opt.Value == defaultValue {
			return opt.clause
		}
	}

	return fallback
}

func resolveSort(s string) string {
	return resolveSortClause(SortOptions, s, defaultSort, "archive.created_at DESC")
}

// ftsQuery turns raw user input into a single quoted FTS5 string literal, so
// the whole input is matched as one literal phrase (a trigram-tokenized
// substring match) rather than being parsed as FTS5's own query syntax
// (AND/OR/NOT, column filters, "-" prefix, etc.) - untrusted search input
// has no business being interpreted as a query language. Embedded double
// quotes are escaped by doubling, same as SQL string literals.
func ftsQuery(raw string) string {
	return `"` + strings.ReplaceAll(raw, `"`, `""`) + `"`
}

func addFTSFilter(
	sb *strings.Builder,
	args *[]any,
	workColumn, ftsTable, ftsIDColumn, rawQuery string,
) {
	query := strings.TrimSpace(rawQuery)
	if utf8.RuneCountInString(query) < 3 {
		return
	}

	sb.WriteString("AND " + workColumn + " IN (SELECT " + ftsIDColumn + " FROM " + ftsTable + " WHERE " + ftsTable + " MATCH ?) ")

	*args = append(*args, ftsQuery(query))
}

// addRelationFilterNames appends one "AND EXISTS (...)" clause per value in
// names, requiring the work to be associated with every named row (AND
// semantics). Table and column arguments are caller-supplied constants, never
// user input; values are bound through placeholders.
func addRelationFilterNames(
	sb *strings.Builder,
	args *[]any,
	joinTable, entityTable, joinCol, joinWorkColumn, workColumn string,
	names []string,
) {
	for _, name := range names {
		if name == "" {
			continue
		}

		sb.WriteString("AND EXISTS (SELECT 1 FROM " + joinTable + " JOIN " + entityTable +
			" ON " + joinTable + "." + joinCol + " = " + entityTable + ".id WHERE " +
			joinTable + "." + joinWorkColumn + " = " + workColumn + " AND " +
			entityTable + ".name = ?) ")

		*args = append(*args, name)
	}
}

func addLibraryScopeClause(
	sb *strings.Builder,
	args *[]any,
	column, libraryID string,
	libraryIDs []string,
) {
	switch {
	case libraryID != "":
		sb.WriteString("AND " + column + " = ? ")

		*args = append(*args, libraryID)
	case libraryIDs != nil:
		if len(libraryIDs) == 0 {
			sb.WriteString("AND 1=0 ")
			return
		}

		sb.WriteString("AND " + column + " IN (")
		sb.WriteString(strings.TrimSuffix(strings.Repeat("?,", len(libraryIDs)), ","))
		sb.WriteString(") ")

		for _, id := range libraryIDs {
			*args = append(*args, id)
		}
	}
}

// addReadStatusFilter appends the caller's reading-state condition. The count
// query has no progress join, so the filter uses EXISTS to share one clause
// with the page query.
func addReadStatusFilter(
	sb *strings.Builder,
	args *[]any,
	readStatus, workColumn, progressTable, progressColumn, userID string,
) {
	switch readStatus {
	case "unread":
		sb.WriteString("AND NOT EXISTS (SELECT 1 FROM " + progressTable + " rp WHERE rp." + progressColumn + " = " + workColumn + " AND rp.user_id = ?) ")

		*args = append(*args, userID)
	case "in_progress":
		sb.WriteString("AND EXISTS (SELECT 1 FROM " + progressTable + " rp WHERE rp." + progressColumn + " = " + workColumn + " AND rp.user_id = ? AND rp.completed = 0) ")

		*args = append(*args, userID)
	case "completed":
		sb.WriteString("AND EXISTS (SELECT 1 FROM " + progressTable + " rp WHERE rp." + progressColumn + " = " + workColumn + " AND rp.user_id = ? AND rp.completed = 1) ")

		*args = append(*args, userID)
	}
}

func buildWhere(f ArchiveFilter) (string, []any) {
	var (
		sb   strings.Builder
		args []any
	)

	sb.WriteString("WHERE 1=1 ")

	addLibraryScopeClause(&sb, &args, "archive.library_id", f.LibraryID, f.LibraryIDs)

	addRelationFilterNames(&sb, &args, "archive_artist", "artist", "artist_id", "archive_id", "archive.id", f.Artists)
	addRelationFilterNames(&sb, &args, "archive_tag", "tag", "tag_id", "archive_id", "archive.id", f.Tags)
	addRelationFilterNames(&sb, &args, "archive_character", "character", "character_id", "archive_id", "archive.id", f.Characters)
	addRelationFilterNames(&sb, &args, "archive_parody", "parody", "parody_id", "archive_id", "archive.id", f.Parodies)
	addRelationFilterNames(&sb, &args, "archive_circle", "circle", "circle_id", "archive_id", "archive.id", f.Circles)

	if f.Language != "" {
		sb.WriteString("AND archive.language = ? ")

		args = append(args, f.Language)
	}

	if f.Category != "" {
		sb.WriteString("AND archive.category = ? ")

		args = append(args, f.Category)
	}

	if f.HasPHash != nil {
		if *f.HasPHash {
			sb.WriteString("AND NOT " + hasNoPHashExpr + " ")
		} else {
			sb.WriteString("AND " + hasNoPHashExpr + " ")
		}
	}

	if f.Rating > 0 {
		// The count query has no archive_rating join (only the page query
		// does, for sorting), so filter through EXISTS to share one clause.
		sb.WriteString("AND EXISTS (SELECT 1 FROM archive_rating ar WHERE ar.archive_id = archive.id AND ar.user_id = ? AND ar.rating = ?) ")

		args = append(args, f.UserID, f.Rating)
	}

	addReadStatusFilter(&sb, &args, f.ReadStatus, "archive.id", "reading_progress", "archive_id", f.UserID)

	// The trigram tokenizer can't form a trigram from fewer than 3
	// codepoints, so a shorter query would just silently match nothing -
	// treat it as no search filter instead of a confusing empty result set.
	addFTSFilter(&sb, &args, "archive.id", "archive_fts", "archive_id", f.Query)

	return sb.String(), args
}

// ListArchives returns one page of archives matching f, along with the total
// number of rows matching the filter regardless of limit and offset.
func ListArchives(ctx context.Context, db *sql.DB, f ArchiveFilter) ([]sqlc.GetArchiveListRow, int64, error) {
	orderBy := resolveSort(f.Sort)
	whereSQL, whereArgs := buildWhere(f)

	var total int64

	// whereSQL and orderBy are assembled from string constants plus "?"
	// placeholders (see buildWhere / resolveSort) — no caller data is
	// interpolated into the statement text.

	countSQL := "SELECT COUNT(*) FROM archive " + whereSQL
	if err := db.QueryRowContext(ctx, countSQL, whereArgs...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count archives: %w", err)
	}

	//nolint:gosec // G202: concatenation is of trusted constants; all values are bound parameters
	selectSQL := `SELECT archive.id, archive.title, archive.summary, archive.language, archive.category,
		archive.page_count, archive.file_path, archive.file_size, archive.mod_time,
		archive.created_at, archive.updated_at, archive.release_date, archive.cover_page,
		reading_progress.page, reading_progress.last_read, reading_progress.completed
	FROM archive
	LEFT JOIN reading_progress ON archive.id = reading_progress.archive_id AND reading_progress.user_id = ?
	LEFT JOIN archive_rating ON archive.id = archive_rating.archive_id AND archive_rating.user_id = ?
	` + whereSQL + " ORDER BY " + orderBy + " LIMIT ? OFFSET ?"

	selectArgs := append([]any{f.UserID, f.UserID}, whereArgs...)
	selectArgs = append(selectArgs, f.Limit, f.Offset)

	rows, err := db.QueryContext(ctx, selectSQL, selectArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list archives: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var items []sqlc.GetArchiveListRow

	for rows.Next() {
		var row sqlc.GetArchiveListRow
		if err := rows.Scan(
			&row.ID, &row.Title, &row.Summary, &row.Language, &row.Category,
			&row.PageCount, &row.FilePath, &row.FileSize, &row.ModTime,
			&row.CreatedAt, &row.UpdatedAt, &row.ReleaseDate, &row.CoverPage,
			&row.Page, &row.LastRead, &row.Completed,
		); err != nil {
			return nil, 0, fmt.Errorf("scan archive row: %w", err)
		}

		items = append(items, row)
	}

	return items, total, rows.Err()
}

// RandomArchive returns the id of one archive matching f, chosen uniformly.
// Sort/Limit/Offset are ignored. Returns sql.ErrNoRows when nothing matches.
func RandomArchive(ctx context.Context, db *sql.DB, f ArchiveFilter) (string, error) {
	whereSQL, whereArgs := buildWhere(f)

	query := "SELECT archive.id FROM archive " + whereSQL + " ORDER BY RANDOM() LIMIT 1"

	var id string
	if err := db.QueryRowContext(ctx, query, whereArgs...).Scan(&id); err != nil {
		return "", fmt.Errorf("random archive: %w", err)
	}

	return id, nil
}

// getRelationNames fetches, for each owner in ids, the names of related rows
// through a join table (e.g. archive_tag -> tag), grouped by owner ID. ownerCol
// is the join table's owner column (archive_id, audio_id, …).
func getRelationNames(ctx context.Context, db *sql.DB, joinTable, entityTable, joinCol, ownerCol string, ids []string) (map[string][]string, error) {
	result := make(map[string][]string)
	if len(ids) == 0 {
		return result, nil
	}

	placeholders := strings.Repeat(",?", len(ids))[1:]
	//nolint:gosec // table/column names are caller-supplied constants; ids are bound via "?" placeholders
	query := fmt.Sprintf(
		`SELECT %s.%s, %s.name
		FROM %s
		JOIN %s ON %s.%s = %s.id
		WHERE %s.%s IN (%s)
		ORDER BY %s.name`,
		joinTable, ownerCol, entityTable,
		joinTable,
		entityTable, joinTable, joinCol, entityTable,
		joinTable, ownerCol, placeholders,
		entityTable,
	)

	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var archiveID, name string
		if err := rows.Scan(&archiveID, &name); err != nil {
			return nil, err
		}

		result[archiveID] = append(result[archiveID], name)
	}

	return result, rows.Err()
}

// GetBulkArchiveMetadata fetches artists, tags, parodies, circles, and characters
// for a set of archives in a fixed number of queries (avoiding N+1).
func GetBulkArchiveMetadata(ctx context.Context, db *sql.DB, ids []string) (map[string]*metadata.Result, error) {
	result := make(map[string]*metadata.Result, len(ids))
	for _, id := range ids {
		result[id] = &metadata.Result{}
	}

	artists, err := getRelationNames(ctx, db, "archive_artist", "artist", "artist_id", "archive_id", ids)
	if err != nil {
		return nil, fmt.Errorf("get artists: %w", err)
	}

	tags, err := getRelationNames(ctx, db, "archive_tag", "tag", "tag_id", "archive_id", ids)
	if err != nil {
		return nil, fmt.Errorf("get tags: %w", err)
	}

	parodies, err := getRelationNames(ctx, db, "archive_parody", "parody", "parody_id", "archive_id", ids)
	if err != nil {
		return nil, fmt.Errorf("get parodies: %w", err)
	}

	circles, err := getRelationNames(ctx, db, "archive_circle", "circle", "circle_id", "archive_id", ids)
	if err != nil {
		return nil, fmt.Errorf("get circles: %w", err)
	}

	characters, err := getRelationNames(ctx, db, "archive_character", "character", "character_id", "archive_id", ids)
	if err != nil {
		return nil, fmt.Errorf("get characters: %w", err)
	}

	for id, r := range result {
		r.Artists = artists[id]
		r.Tags = tags[id]
		r.Parodies = parodies[id]
		r.Circles = circles[id]
		r.Characters = characters[id]
	}

	return result, nil
}

// CanonicalNames maps lowercased name -> the spelling already stored in
// table, for whichever of names already exist there.
//
// The entity name columns are case-sensitively unique, so names that
// differ only by case can coexist as separate rows that then behave as
// unrelated tags when filtering. Callers use this to snap incoming names
// onto the spelling already in use before writing. table is always a
// caller-supplied constant, never user input - same as getRelationNames
// above.
func CanonicalNames(ctx context.Context, db *sql.DB, table string, names []string) (map[string]string, error) {
	canonical := make(map[string]string, len(names))
	if len(names) == 0 {
		return canonical, nil
	}

	args := make([]any, 0, len(names))
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			args = append(args, strings.ToLower(name))
		}
	}

	if len(args) == 0 {
		return canonical, nil
	}

	placeholders := strings.Repeat(",?", len(args))[1:]
	//nolint:gosec // table is a caller-supplied constant (see doc comment); names are bound via "?" placeholders
	query := fmt.Sprintf("SELECT name FROM %s WHERE lower(name) IN (%s)", table, placeholders)

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}

		canonical[strings.ToLower(name)] = name
	}

	return canonical, rows.Err()
}
