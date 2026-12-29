package database

import (
	"Shoka/internal/database/sqlc"
	"Shoka/internal/metadata"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ImagesetFilter describes the criteria, ordering, and paging applied when
// listing image sets.
type ImagesetFilter struct {
	LibraryID  string
	LibraryIDs []string
	Query      string
	Artists    []string
	Tags       []string
	Rating     int
	ReadStatus string
	Favorites  bool
	Sort       string
	Limit      int64
	Offset     int64
	UserID     string
}

const (
	imagesetFirstArtistExpr = "(SELECT value FROM json_each(imageset.artists) ORDER BY value COLLATE NOCASE ASC, value ASC LIMIT 1)"
	imagesetProgressExpr    = "CASE WHEN imageset_progress.completed = 1 THEN 101 ELSE MIN(100.0, COALESCE(CAST(imageset_progress.page + 1 AS REAL) / NULLIF(imageset.page_count, 0) * 100, 0)) END"
)

// ImagesetSortOptions holds every sort order accepted by the image-set list.
var ImagesetSortOptions = []SortOption{
	{"title_asc", "Title (A–Z)", titleSortExpr("imageset.title") + " COLLATE NOCASE ASC, imageset.title ASC, imageset.id ASC"},
	{"title_desc", "Title (Z–A)", titleSortExpr("imageset.title") + " COLLATE NOCASE DESC, imageset.title ASC, imageset.id ASC"},
	{"artists_desc", "Artists (Z–A)", imagesetFirstArtistExpr + " IS NULL, " + imagesetFirstArtistExpr + " COLLATE NOCASE DESC, imageset.title ASC, imageset.id ASC"},
	{"artists_asc", "Artists (A–Z)", imagesetFirstArtistExpr + " IS NULL, " + imagesetFirstArtistExpr + " COLLATE NOCASE ASC, imageset.title ASC, imageset.id ASC"},
	{"created_at_desc", "Date Added (Newest)", "imageset.created_at DESC, imageset.title ASC, imageset.id ASC"},
	{"created_at_asc", "Date Added (Oldest)", "imageset.created_at ASC, imageset.title ASC, imageset.id ASC"},
	{"page_count_desc", "Page Count (High–Low)", "imageset.page_count DESC, imageset.title ASC, imageset.id ASC"},
	{"page_count_asc", "Page Count (Low–High)", "imageset.page_count ASC, imageset.title ASC, imageset.id ASC"},
	{"progress_desc", "Progress (Most–Least)", "imageset_progress.imageset_id IS NULL, " + imagesetProgressExpr + " DESC, imageset.title ASC, imageset.id ASC"},
	{"progress_asc", "Progress (Least–Most)", "imageset_progress.imageset_id IS NULL, " + imagesetProgressExpr + " ASC, imageset.title ASC, imageset.id ASC"},
	{ratingSortDesc, "Rating (High–Low)", "imageset_rating.rating IS NULL, imageset_rating.rating DESC, imageset.title ASC, imageset.id ASC"},
	{ratingSortAsc, "Rating (Low–High)", "imageset_rating.rating IS NULL, imageset_rating.rating ASC, imageset.title ASC, imageset.id ASC"},
}

const defaultImagesetSort = "created_at_desc"

func resolveImagesetSort(s string) string {
	return resolveSortClause(ImagesetSortOptions, s, defaultImagesetSort,
		"imageset.created_at DESC, imageset.title ASC, imageset.id ASC")
}

// ImagesetFacets lists the distinct artist and tag names present in the
// image-set metadata matching f's library scope.
type ImagesetFacets struct {
	Artists []string
	Tags    []string
}

// GetImagesetFacets returns distinct artist and tag values from image-set
// metadata, scoped by the filter's library fields.
func GetImagesetFacets(ctx context.Context, db *sql.DB, f ImagesetFilter) (ImagesetFacets, error) {
	whereSQL, whereArgs := buildImagesetWhere(ImagesetFilter{
		LibraryID:  f.LibraryID,
		LibraryIDs: f.LibraryIDs,
	})

	artists, err := queryImagesetFacet(ctx, db, "artists", whereSQL, whereArgs)
	if err != nil {
		return ImagesetFacets{}, fmt.Errorf("list imageset artist facets: %w", err)
	}

	tags, err := queryImagesetFacet(ctx, db, "tags", whereSQL, whereArgs)
	if err != nil {
		return ImagesetFacets{}, fmt.Errorf("list imageset tag facets: %w", err)
	}

	return ImagesetFacets{Artists: artists, Tags: tags}, nil
}

func queryImagesetFacet(ctx context.Context, db *sql.DB, column, whereSQL string, whereArgs []any) ([]string, error) {
	//nolint:gosec // G202: column and whereSQL are trusted constants; values are bound parameters
	query := "SELECT DISTINCT facet.value FROM imageset, json_each(imageset." + column + ") AS facet " +
		whereSQL + " AND facet.value <> '' ORDER BY facet.value COLLATE NOCASE ASC, facet.value ASC"

	rows, err := db.QueryContext(ctx, query, whereArgs...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	values := []string{}

	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}

		values = append(values, value)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return values, nil
}

func buildImagesetWhere(f ImagesetFilter) (string, []any) {
	var (
		sb   strings.Builder
		args []any
	)

	sb.WriteString("WHERE 1=1 ")

	addLibraryScopeClause(&sb, &args, "imageset.library_id", f.LibraryID, f.LibraryIDs)

	for _, artist := range f.Artists {
		if artist == "" {
			continue
		}

		sb.WriteString("AND EXISTS (SELECT 1 FROM json_each(imageset.artists) WHERE value = ?) ")

		args = append(args, artist)
	}

	for _, tag := range f.Tags {
		if tag == "" {
			continue
		}

		sb.WriteString("AND EXISTS (SELECT 1 FROM json_each(imageset.tags) WHERE value = ?) ")

		args = append(args, tag)
	}

	if f.Rating > 0 {
		sb.WriteString("AND EXISTS (SELECT 1 FROM imageset_rating ir WHERE ir.imageset_id = imageset.id AND ir.user_id = ? AND ir.rating = ?) ")

		args = append(args, f.UserID, f.Rating)
	}

	addReadStatusFilter(&sb, &args, f.ReadStatus, "imageset.id", "imageset_progress", "imageset_id", f.UserID)

	if f.Favorites {
		sb.WriteString("AND EXISTS (SELECT 1 FROM imageset_favorite ifav WHERE ifav.imageset_id = imageset.id AND ifav.user_id = ?) ")

		args = append(args, f.UserID)
	}

	addFTSFilter(&sb, &args, "imageset.id", "imageset_fts", "imageset_id", f.Query)

	return sb.String(), args
}

// ImagesetListRow is one image set with the caller's progress columns.
type ImagesetListRow struct {
	sqlc.Imageset
	Page      *int64
	LastRead  *time.Time
	Completed *bool
}

// ListImagesets returns one page of image sets matching f and the total count.
func ListImagesets(ctx context.Context, db *sql.DB, f ImagesetFilter) ([]ImagesetListRow, int64, error) {
	orderBy := resolveImagesetSort(f.Sort)
	whereSQL, whereArgs := buildImagesetWhere(f)

	var total int64

	countSQL := "SELECT COUNT(*) FROM imageset " + whereSQL
	if err := db.QueryRowContext(ctx, countSQL, whereArgs...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count imagesets: %w", err)
	}

	//nolint:gosec // G202: concatenation is of trusted constants; all values are bound parameters
	selectSQL := `SELECT imageset.id, imageset.library_id, imageset.title, imageset.summary,
		imageset.language, imageset.category, imageset.release_date, imageset.page_count,
		imageset.file_path, imageset.file_size, imageset.mod_time, imageset.cover_page,
		imageset.artists, imageset.tags, imageset.parodies, imageset.circles,
		imageset.characters, imageset.urls, imageset.created_at, imageset.updated_at,
		imageset_progress.page, imageset_progress.last_read, imageset_progress.completed
	FROM imageset
	LEFT JOIN imageset_progress
		ON imageset.id = imageset_progress.imageset_id AND imageset_progress.user_id = ?
	LEFT JOIN imageset_rating
		ON imageset.id = imageset_rating.imageset_id AND imageset_rating.user_id = ?
	` + whereSQL + " ORDER BY " + orderBy + " LIMIT ? OFFSET ?"

	selectArgs := append([]any{f.UserID, f.UserID}, whereArgs...)
	selectArgs = append(selectArgs, f.Limit, f.Offset)

	rows, err := db.QueryContext(ctx, selectSQL, selectArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list imagesets: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var items []ImagesetListRow

	for rows.Next() {
		var row ImagesetListRow
		if err := rows.Scan(
			&row.ID, &row.LibraryID, &row.Title, &row.Summary, &row.Language,
			&row.Category, &row.ReleaseDate, &row.PageCount, &row.FilePath,
			&row.FileSize, &row.ModTime, &row.CoverPage, &row.Artists, &row.Tags,
			&row.Parodies, &row.Circles, &row.Characters, &row.Urls, &row.CreatedAt,
			&row.UpdatedAt, &row.Page, &row.LastRead, &row.Completed,
		); err != nil {
			return nil, 0, fmt.Errorf("scan imageset row: %w", err)
		}

		items = append(items, row)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate imagesets: %w", err)
	}

	return items, total, nil
}

// RandomImageset returns the id of one image set matching f, chosen uniformly.
func RandomImageset(ctx context.Context, db *sql.DB, f ImagesetFilter) (string, error) {
	whereSQL, whereArgs := buildImagesetWhere(f)

	query := "SELECT imageset.id FROM imageset " + whereSQL + " ORDER BY RANDOM() LIMIT 1"

	var id string
	if err := db.QueryRowContext(ctx, query, whereArgs...).Scan(&id); err != nil {
		return "", fmt.Errorf("random imageset: %w", err)
	}

	return id, nil
}

// DecodeImagesetMetadata decodes an imageset row's JSON metadata columns.
func DecodeImagesetMetadata(row sqlc.Imageset) (*metadata.Result, error) {
	title := row.Title
	pageCount := row.PageCount

	result := &metadata.Result{
		Title:       &title,
		Summary:     row.Summary,
		Language:    row.Language,
		Category:    row.Category,
		ReleaseDate: row.ReleaseDate,
		PageCount:   &pageCount,
	}

	var err error

	if result.Artists, err = decodeImagesetStringSlice(row.Artists); err != nil {
		return nil, fmt.Errorf("decode artists: %w", err)
	}

	if result.Tags, err = decodeImagesetStringSlice(row.Tags); err != nil {
		return nil, fmt.Errorf("decode tags: %w", err)
	}

	if result.Parodies, err = decodeImagesetStringSlice(row.Parodies); err != nil {
		return nil, fmt.Errorf("decode parodies: %w", err)
	}

	if result.Circles, err = decodeImagesetStringSlice(row.Circles); err != nil {
		return nil, fmt.Errorf("decode circles: %w", err)
	}

	if result.Characters, err = decodeImagesetStringSlice(row.Characters); err != nil {
		return nil, fmt.Errorf("decode characters: %w", err)
	}

	if result.URLs, err = decodeImagesetStringSlice(row.Urls); err != nil {
		return nil, fmt.Errorf("decode urls: %w", err)
	}

	return result, nil
}

func decodeImagesetStringSlice(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return []string{}, nil
	}

	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil, err
	}

	if values == nil {
		values = []string{}
	}

	return values, nil
}

// GetImagesetMetadata loads an image set and decodes its metadata.
func GetImagesetMetadata(ctx context.Context, queries *sqlc.Queries, imagesetID string) (*metadata.Result, error) {
	row, err := queries.GetImagesetByID(ctx, imagesetID)
	if err != nil {
		return nil, fmt.Errorf("get imageset: %w", err)
	}

	return DecodeImagesetMetadata(row)
}
