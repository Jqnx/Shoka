package handlers

import (
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/image"
	"database/sql"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

// searchMinQueryRunes mirrors the trigram tokenizer's floor on the archive
// side (see database.buildWhere): a query shorter than this can't match
// anything meaningful, so every category is returned empty instead of
// running five-plus substring scans for nothing.
const searchMinQueryRunes = 3

const defaultSearchLimit = 5

const maxSearchLimit = 50

// SearchHandler serves the cross-category search endpoint.
type SearchHandler struct {
	queries   *sqlc.Queries
	db        *sql.DB
	processor *image.Processor
	logger    *slog.Logger
}

// NewSearchHandler returns a SearchHandler backed by the given queries,
// database, and image processor.
func NewSearchHandler(queries *sqlc.Queries, db *sql.DB, processor *image.Processor, log *slog.Logger) *SearchHandler {
	return &SearchHandler{
		queries:   queries,
		db:        db,
		processor: processor,
		logger:    log.With("handler", "search"),
	}
}

// SearchEntityResult is one name match from a metadata entity category
// (artists, tags, parodies, circles, characters).
type SearchEntityResult struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

// SearchEntityResponse is one category of non-archive search results. Total
// counts every matching row, even beyond the capped Items list, so a client
// can render a "N more" affordance.
type SearchEntityResponse struct {
	Items []SearchEntityResult `json:"items"`
	Total int64                `json:"total"`
}

// SearchArchiveResponse is the archive category of a search result - same
// shape as SearchEntityResponse but with full ArchiveResponse items.
type SearchArchiveResponse struct {
	Items []ArchiveResponse `json:"items"`
	Total int64             `json:"total"`
}

// SearchImagesetResponse is the image-set category of a search result.
type SearchImagesetResponse struct {
	Items []ImagesetResponse `json:"items"`
	Total int64              `json:"total"`
}

// SearchAudioResponse is the voice-work category of a search result.
type SearchAudioResponse struct {
	Items []AudioListItem `json:"items"`
	Total int64           `json:"total"`
}

// SearchResponse groups results by category, each independently capped and
// counted - see SearchHandler.Search.
type SearchResponse struct {
	Archives   SearchArchiveResponse  `json:"archives"`
	Imagesets  SearchImagesetResponse `json:"imagesets"`
	Audio      SearchAudioResponse    `json:"audio"`
	Artists    SearchEntityResponse   `json:"artists"`
	Circles    SearchEntityResponse   `json:"circles"`
	Tags       SearchEntityResponse   `json:"tags"`
	Parodies   SearchEntityResponse   `json:"parodies"`
	Characters SearchEntityResponse   `json:"characters"`
}

// emptySearchResponse is what Search returns for a query too short to
// match anything - every Items slice is non-nil so it serializes as `[]`
// rather than `null`.
func emptySearchResponse() SearchResponse {
	return SearchResponse{
		Archives:   SearchArchiveResponse{Items: []ArchiveResponse{}},
		Imagesets:  SearchImagesetResponse{Items: []ImagesetResponse{}},
		Audio:      SearchAudioResponse{Items: []AudioListItem{}},
		Artists:    SearchEntityResponse{Items: []SearchEntityResult{}},
		Circles:    SearchEntityResponse{Items: []SearchEntityResult{}},
		Tags:       SearchEntityResponse{Items: []SearchEntityResult{}},
		Parodies:   SearchEntityResponse{Items: []SearchEntityResult{}},
		Characters: SearchEntityResponse{Items: []SearchEntityResult{}},
	}
}

func toSearchEntityResponse(items []database.EntitySearchResult, total int64) SearchEntityResponse {
	resp := SearchEntityResponse{Items: make([]SearchEntityResult, 0, len(items)), Total: total}
	for _, item := range items {
		resp.Items = append(resp.Items, SearchEntityResult{ID: item.ID, Name: item.Name, Count: item.Count})
	}

	return resp
}

// Search godoc
//
//	@Summary		Search across archives, image sets, voice works, artists, tags, parodies, circles and characters
//	@Description	Substring match (min 3 characters - shorter values return every category empty) over each category's name. Archives, image sets, and voice works span every library the caller may access unless `library_id` is given, in which case all are scoped to it. Artist/tag/parody/circle/character are global entities (not library-scoped), so those five categories search the whole install. Each category is independently capped at `limit` and separately counted via its `total`, for a "N more" affordance per category.
//	@Tags			search
//	@Produce		json
//	@Param			library_id	query		string	false	"Restrict archive, image-set, and voice-work results to this library; omit to search every accessible library"
//	@Param			q			query		string	true	"Search query (substring match, min 3 characters)"
//	@Param			limit		query		int		false	"Max results per category"	default(5)
//	@Success		200	{object}	SearchResponse
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/search [get]
func (h *SearchHandler) Search(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromContext(r.Context())
	q := r.URL.Query()

	libraryID := q.Get("library_id")

	limit := searchLimit(r)

	query := strings.TrimSpace(q.Get("q"))
	ctx := r.Context()
	scope := auth.LibraryScopeFromContext(ctx)

	archiveFilter := database.ArchiveFilter{
		LibraryID: libraryID,
		Query:     query,
		Limit:     int64(limit),
		Offset:    0,
		UserID:    userID,
	}
	imagesetFilter := database.ImagesetFilter{
		LibraryID: libraryID,
		Query:     query,
		Limit:     int64(limit),
		UserID:    userID,
	}
	audioFilter := database.AudioFilter{
		LibraryID: libraryID,
		Query:     query,
		Limit:     int64(limit),
		UserID:    userID,
	}

	if !scopeArchiveFilter(scope, &archiveFilter) || !scopeImagesetFilter(scope, &imagesetFilter) || !scopeAudioFilter(scope, &audioFilter) {
		response.NotFound(w, "library not found")
		return
	}

	if utf8.RuneCountInString(query) < searchMinQueryRunes {
		response.JSON(w, http.StatusOK, emptySearchResponse())
		return
	}

	rows, archiveTotal, err := database.ListArchives(ctx, h.db, archiveFilter)
	if err != nil {
		h.logger.Error("search archives failed", "error", err)
		response.InternalError(w, "failed to search archives")

		return
	}

	archiveItems, err := buildArchiveListResponses(ctx, h.queries, h.db, h.processor, userID, rows)
	if err != nil {
		h.logger.Error("build archive search responses failed", "error", err)
		response.InternalError(w, "failed to search archives")

		return
	}

	imagesetRows, imagesetTotal, err := database.ListImagesets(ctx, h.db, imagesetFilter)
	if err != nil {
		h.logger.Error("search imagesets failed", "error", err)
		response.InternalError(w, "failed to search image sets")

		return
	}

	imagesetItems, err := buildImagesetListResponses(ctx, h.queries, h.processor, userID, imagesetRows)
	if err != nil {
		h.logger.Error("build imageset search responses failed", "error", err)
		response.InternalError(w, "failed to search image sets")

		return
	}

	audioRows, audioTotal, err := database.ListAudio(ctx, h.db, audioFilter)
	if err != nil {
		h.logger.Error("search audio failed", "error", err)
		response.InternalError(w, "failed to search audio")

		return
	}

	audioItems, err := buildAudioListItems(ctx, h.queries, h.processor, userID, audioRows)
	if err != nil {
		h.logger.Error("build audio search responses failed", "error", err)
		response.InternalError(w, "failed to search audio")

		return
	}

	entities := make(map[string]SearchEntityResponse, len(searchEntityCategories))

	for _, category := range searchEntityCategories {
		items, total, err := database.SearchEntities(ctx, h.db, category.table, query, int64(limit))
		if err != nil {
			h.logger.Error("search "+category.label+" failed", "error", err)
			response.InternalError(w, "failed to search "+category.label)

			return
		}

		entities[category.table] = toSearchEntityResponse(items, total)
	}

	response.JSON(w, http.StatusOK, SearchResponse{
		Archives:   SearchArchiveResponse{Items: archiveItems, Total: archiveTotal},
		Imagesets:  SearchImagesetResponse{Items: imagesetItems, Total: imagesetTotal},
		Audio:      SearchAudioResponse{Items: audioItems, Total: audioTotal},
		Artists:    entities["artist"],
		Circles:    entities["circle"],
		Tags:       entities["tag"],
		Parodies:   entities["parody"],
		Characters: entities["character"],
	})
}

// searchEntityCategory is one metadata-entity category Search queries: the
// entity table to search and the plural noun its log and error messages use.
type searchEntityCategory struct {
	table string
	label string
}

// searchEntityCategories are the entity categories behind a search response,
// in the order their queries are issued. Every one runs the same algorithm
// against a different table, so Search loops over this rather than repeating
// the same five call-and-check blocks.
var searchEntityCategories = []searchEntityCategory{
	{"artist", "artists"},
	{"circle", "circles"},
	{"tag", "tags"},
	{"parody", "parodies"},
	{"character", "characters"},
}

// searchLimit reads the per-category result cap. It is not parsePagination:
// that one caps at the list endpoints' maxListLimit (and so could never fall
// back below the cap it was asked for), while this endpoint's cap is
// maxSearchLimit.
func searchLimit(r *http.Request) int {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return defaultSearchLimit
	}

	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 || v > maxSearchLimit {
		return defaultSearchLimit
	}

	return v
}
