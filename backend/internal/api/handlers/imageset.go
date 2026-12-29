package handlers

import (
	"Shoka/internal/activity"
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/events"
	"Shoka/internal/image"
	"Shoka/internal/jobs"
	"Shoka/internal/language"
	"Shoka/internal/library/archive"
	"Shoka/internal/metadata"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

func validImagesetID(id string) bool {
	return archiveIDPattern.MatchString(id)
}

// ImagesetHandler serves image-set browsing, media, progress, favorites,
// ratings, metadata refresh, and cover endpoints.
type ImagesetHandler struct {
	queries     *sqlc.Queries
	db          *sql.DB
	logger      *slog.Logger
	processor   *image.Processor
	cache       *image.Cache
	queue       *jobs.Queue
	broadcaster *events.ThumbnailBroadcaster
	pipeline    *metadata.Pipeline
	activity    *activity.Recorder
}

// NewImagesetHandler returns an ImagesetHandler wired to the shared services.
func NewImagesetHandler(
	queries *sqlc.Queries,
	db *sql.DB,
	log *slog.Logger,
	processor *image.Processor,
	cache *image.Cache,
	queue *jobs.Queue,
	broadcaster *events.ThumbnailBroadcaster,
	pipeline *metadata.Pipeline,
	recorder *activity.Recorder,
) *ImagesetHandler {
	return &ImagesetHandler{
		queries:     queries,
		db:          db,
		logger:      log.With("handler", libraryTypeImageset),
		processor:   processor,
		cache:       cache,
		queue:       queue,
		broadcaster: broadcaster,
		pipeline:    pipeline,
		activity:    recorder,
	}
}

// ImagesetResponse is the API representation of an image set.
type ImagesetResponse struct {
	ID          string     `json:"id"`
	LibraryID   string     `json:"library_id"`
	Title       string     `json:"title"`
	Summary     *string    `json:"summary"`
	Language    *string    `json:"language"`
	Category    *string    `json:"category"`
	ReleaseDate *time.Time `json:"release_date"`
	PageCount   int        `json:"page_count"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`

	Artists    []string `json:"artists"`
	Tags       []string `json:"tags"`
	Parodies   []string `json:"parodies"`
	Circles    []string `json:"circles"`
	Characters []string `json:"characters"`

	URLs []ArchiveURLResponse `json:"urls"`

	Progress    *ProgressResponse `json:"progress"`
	ThumbsReady bool              `json:"thumbs_ready"`
	IsFavorited bool              `json:"is_favorited"`
	Rating      *int              `json:"rating"`
	CoverPage   int               `json:"cover_page"`
}

// ImagesetListResponse is a paginated page of image sets.
type ImagesetListResponse struct {
	Items []ImagesetResponse `json:"items"`
	Total int64              `json:"total"`
	Page  int                `json:"page"`
	Limit int                `json:"limit"`
}

// ImagesetFacetsResponse lists distinct metadata values available to filter by.
type ImagesetFacetsResponse struct {
	Artists []string `json:"artists"`
	Tags    []string `json:"tags"`
}

func imagesetFavoritedSet(ctx context.Context, queries *sqlc.Queries, userID string, ids []string) (map[string]bool, error) {
	favoritedIDs, err := queries.GetImagesetFavoritedIDs(ctx, sqlc.GetImagesetFavoritedIDsParams{
		Uid: userID,
		Ids: ids,
	})
	if err != nil {
		return nil, err
	}

	favorited := make(map[string]bool, len(favoritedIDs))
	for _, id := range favoritedIDs {
		favorited[id] = true
	}

	return favorited, nil
}

func imagesetRatingSet(ctx context.Context, queries *sqlc.Queries, userID string, ids []string) (map[string]int, error) {
	rows, err := queries.GetImagesetRatingsForIDs(ctx, sqlc.GetImagesetRatingsForIDsParams{
		Uid: userID,
		Ids: ids,
	})
	if err != nil {
		return nil, err
	}

	ratings := make(map[string]int, len(rows))
	for _, row := range rows {
		ratings[row.ImagesetID] = int(row.Rating)
	}

	return ratings, nil
}

func buildImagesetResponse(
	processor *image.Processor,
	imageset sqlc.Imageset,
	meta *metadata.Result,
	progress *sqlc.ImagesetProgress,
	isFavorited bool,
	rating *int,
) ImagesetResponse {
	lc := language.NewConverter()
	key := image.ImagesetCacheKey(imageset.ID)

	resp := ImagesetResponse{
		ID:          imageset.ID,
		LibraryID:   imageset.LibraryID,
		Title:       imageset.Title,
		Summary:     imageset.Summary,
		Language:    lc.DisplayName(imageset.Language),
		Category:    imageset.Category,
		ReleaseDate: imageset.ReleaseDate,
		PageCount:   int(imageset.PageCount),
		CreatedAt:   imageset.CreatedAt,
		UpdatedAt:   imageset.UpdatedAt,
		ThumbsReady: processor.ThumbsReady(key, int(imageset.PageCount)),
		IsFavorited: isFavorited,
		Rating:      rating,
		CoverPage:   int(imageset.CoverPage),
	}

	if meta != nil {
		resp.Artists = meta.Artists
		resp.Tags = meta.Tags
		resp.Parodies = meta.Parodies
		resp.Circles = meta.Circles
		resp.Characters = meta.Characters

		for _, u := range meta.URLs {
			source, ok := metadata.SourceFromURL(u)
			if !ok {
				continue
			}

			resp.URLs = append(resp.URLs, ArchiveURLResponse{Source: source, URL: u})
		}
	}

	if progress != nil {
		resp.Progress = &ProgressResponse{
			CurrentPage: int(progress.Page),
			LastRead:    progress.LastRead,
			Completed:   progress.Completed,
		}
	}

	return resp
}

func buildImagesetListResponses(
	ctx context.Context,
	queries *sqlc.Queries,
	processor *image.Processor,
	userID string,
	rows []database.ImagesetListRow,
) ([]ImagesetResponse, error) {
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}

	favorited, err := imagesetFavoritedSet(ctx, queries, userID, ids)
	if err != nil {
		return nil, fmt.Errorf("get favorited imageset ids: %w", err)
	}

	ratings, err := imagesetRatingSet(ctx, queries, userID, ids)
	if err != nil {
		return nil, fmt.Errorf("get imageset ratings: %w", err)
	}

	lc := language.NewConverter()
	items := make([]ImagesetResponse, 0, len(rows))

	for _, row := range rows {
		meta, err := database.DecodeImagesetMetadata(row.Imageset)
		if err != nil {
			return nil, fmt.Errorf("decode imageset metadata %s: %w", row.ID, err)
		}

		key := image.ImagesetCacheKey(row.ID)

		resp := ImagesetResponse{
			ID:          row.ID,
			LibraryID:   row.LibraryID,
			Title:       row.Title,
			Summary:     row.Summary,
			Language:    lc.DisplayName(row.Language),
			Category:    row.Category,
			ReleaseDate: row.ReleaseDate,
			PageCount:   int(row.PageCount),
			CreatedAt:   row.CreatedAt,
			UpdatedAt:   row.UpdatedAt,
			ThumbsReady: processor.ThumbsReady(key, int(row.PageCount)),
			IsFavorited: favorited[row.ID],
			CoverPage:   int(row.CoverPage),
			Artists:     meta.Artists,
			Tags:        meta.Tags,
			Parodies:    meta.Parodies,
			Circles:     meta.Circles,
			Characters:  meta.Characters,
		}

		if rating, ok := ratings[row.ID]; ok {
			resp.Rating = &rating
		}

		if row.Page != nil {
			resp.Progress = &ProgressResponse{
				CurrentPage: int(*row.Page),
				Completed:   row.Completed != nil && *row.Completed,
			}
			if row.LastRead != nil {
				resp.Progress.LastRead = *row.LastRead
			}
		}

		items = append(items, resp)
	}

	return items, nil
}

func scopeImagesetFilter(scope auth.LibraryScope, f *database.ImagesetFilter) bool {
	return scopeLibraryFilter(scope, f.LibraryID, func(ids []string) { f.LibraryIDs = ids })
}

func imagesetFilterFromRequest(r *http.Request) database.ImagesetFilter {
	q := r.URL.Query()

	return database.ImagesetFilter{
		LibraryID:  q.Get("library_id"),
		Query:      q.Get("q"),
		Artists:    q["artist"],
		Tags:       q["tag"],
		Rating:     int(ratingFilterParam(q.Get("rating"))),
		ReadStatus: readStatusParam(q.Get("read_status")),
		Favorites:  q.Get("favorites") == queryTrue,
		Sort:       q.Get("sort"),
		UserID:     auth.UserIDFromContext(r.Context()),
	}
}

// GetImagesets lists image sets with filters, sorting, and pagination.
//
//	@Summary		List image sets
//	@Tags			imagesets
//	@Produce		json
//	@Param			library_id	query		string	false	"Only this library; omit to list every accessible library"
//	@Param			q			query		string	false	"Substring search (min 3 characters)"
//	@Param			page		query		int		false	"Page number (1-based)"	default(1)
//	@Param			limit		query		int		false	"Items per page"			default(24)
//	@Param			sort		query		string	false	"Sort order"
//	@Param			artist		query		[]string	false	"Filter by artist"
//	@Param			tag			query		[]string	false	"Filter by tag"
//	@Param			rating		query		int		false	"Filter by rating (1-5)"
//	@Param			read_status	query		string	false	"unread, in_progress, or completed"
//	@Param			favorites	query		bool	false	"Only favorites"
//	@Success		200			{object}	ImagesetListResponse
//	@Failure		404			{object}	response.Error
//	@Failure		500			{object}	response.Error
//	@Router			/api/imagesets [get]
func (h *ImagesetHandler) GetImagesets(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromContext(r.Context())
	page, limit := parsePagination(r, defaultArchiveLimit)

	filter := imagesetFilterFromRequest(r)
	filter.Limit = int64(limit)
	filter.Offset = int64((page - 1) * limit)

	if !scopeImagesetFilter(auth.LibraryScopeFromContext(r.Context()), &filter) {
		response.NotFound(w, "library not found")
		return
	}

	rows, total, err := database.ListImagesets(r.Context(), h.db, filter)
	if err != nil {
		h.logger.Error("list imagesets failed", "error", err)
		response.InternalError(w, "failed to list image sets")

		return
	}

	items, err := buildImagesetListResponses(r.Context(), h.queries, h.processor, userID, rows)
	if err != nil {
		h.logger.Error("build imageset responses failed", "error", err)
		response.InternalError(w, "failed to get image set metadata")

		return
	}

	response.JSON(w, http.StatusOK, ImagesetListResponse{
		Items: items,
		Total: total,
		Page:  page,
		Limit: limit,
	})
}

// GetImagesetFacets lists distinct artist and tag filter values.
//
//	@Summary		List image-set metadata facets
//	@Tags			imagesets
//	@Produce		json
//	@Param			library_id	query		string	false	"Only this library; omit to list every accessible library"
//	@Success		200			{object}	ImagesetFacetsResponse
//	@Failure		404			{object}	response.Error
//	@Failure		500			{object}	response.Error
//	@Router			/api/imagesets/facets [get]
func (h *ImagesetHandler) GetImagesetFacets(w http.ResponseWriter, r *http.Request) {
	filter := database.ImagesetFilter{LibraryID: r.URL.Query().Get("library_id")}
	if !scopeImagesetFilter(auth.LibraryScopeFromContext(r.Context()), &filter) {
		response.NotFound(w, "library not found")
		return
	}

	facets, err := database.GetImagesetFacets(r.Context(), h.db, filter)
	if err != nil {
		h.logger.Error("list imageset facets failed", "error", err)
		response.InternalError(w, "failed to list image-set facets")

		return
	}

	response.JSON(w, http.StatusOK, ImagesetFacetsResponse{
		Artists: facets.Artists,
		Tags:    facets.Tags,
	})
}

// GetImagesetSortOptions lists valid image-set sort values.
//
//	@Summary		List image-set sort options
//	@Tags			imagesets
//	@Produce		json
//	@Success		200	{array}	SortOptionResponse
//	@Router			/api/imagesets/sort-options [get]
func (h *ImagesetHandler) GetImagesetSortOptions(w http.ResponseWriter, _ *http.Request) {
	response.JSON(w, http.StatusOK, sortOptionResponses(database.ImagesetSortOptions))
}

// GetRandomImageset returns one matching image-set id.
//
//	@Summary		Pick a random image set
//	@Description	Returns the id of one image set matching the same filters as GET /api/imagesets (minus page/limit/sort). Spans every library the caller may access unless library_id is given.
//	@Tags			imagesets
//	@Produce		json
//	@Param			library_id	query		string	false	"Only this library; omit to list every accessible library"
//	@Param			q			query		string	false	"Substring search (min 3 characters)"
//	@Param			artist		query		[]string	false	"Filter by artist name(s); image set must have all"
//	@Param			tag			query		[]string	false	"Filter by tag name(s); image set must have all"
//	@Param			rating		query		int		false	"Filter by the current user's rating (1-5)"
//	@Param			read_status	query		string	false	"Filter by the current user's reading status (unread, in_progress, completed)"
//	@Param			favorites	query		bool	false	"Only favorites"
//	@Success		200			{object}	RandomItemResponse
//	@Failure		404			{object}	response.Error
//	@Failure		500			{object}	response.Error
//	@Router			/api/imagesets/random [get]
func (h *ImagesetHandler) GetRandomImageset(w http.ResponseWriter, r *http.Request) {
	filter := imagesetFilterFromRequest(r)

	respondRandomWork(w, r, h.logger, randomWorkSpec{
		scope: func(scope auth.LibraryScope) bool { return scopeImagesetFilter(scope, &filter) },
		pick: func(ctx context.Context) (string, error) {
			return database.RandomImageset(ctx, h.db, filter)
		},
		notFoundMsg: "no image sets match the current filters",
		logMsg:      "random imageset failed",
		failMsg:     "failed to pick a random image set",
	})
}

func (h *ImagesetHandler) loadScopedImageset(w http.ResponseWriter, r *http.Request, id string) (sqlc.Imageset, bool) {
	return loadScopedImagesetForRequest(h.queries, w, r, h.logger, id)
}

func loadScopedImagesetForRequest(
	queries *sqlc.Queries,
	w http.ResponseWriter,
	r *http.Request,
	logger *slog.Logger,
	id string,
) (sqlc.Imageset, bool) {
	return loadScopedWork(w, r, logger, id, "image set", "imageset", queries.GetImagesetByID,
		func(imageset sqlc.Imageset) string { return imageset.LibraryID })
}

func (h *ImagesetHandler) imagesetResponseFor(ctx context.Context, imageset sqlc.Imageset, userID string) (ImagesetResponse, error) {
	meta, err := database.GetImagesetMetadata(ctx, h.queries, imageset.ID)
	if err != nil {
		return ImagesetResponse{}, fmt.Errorf("get imageset metadata: %w", err)
	}

	var progress *sqlc.ImagesetProgress
	if p, err := h.queries.GetImagesetProgress(ctx, sqlc.GetImagesetProgressParams{
		ImagesetID: imageset.ID,
		UserID:     userID,
	}); err == nil {
		progress = &p
	} else if !errors.Is(err, sql.ErrNoRows) {
		return ImagesetResponse{}, fmt.Errorf("get imageset progress: %w", err)
	}

	isFavorited, err := h.queries.ImagesetIsFavorited(ctx, sqlc.ImagesetIsFavoritedParams{
		ImagesetID: imageset.ID,
		UserID:     userID,
	})
	if err != nil {
		return ImagesetResponse{}, fmt.Errorf("get imageset favorite status: %w", err)
	}

	var rating *int

	if v, err := h.queries.GetImagesetRating(ctx, sqlc.GetImagesetRatingParams{
		ImagesetID: imageset.ID,
		UserID:     userID,
	}); err == nil {
		iv := int(v)
		rating = &iv
	} else if !errors.Is(err, sql.ErrNoRows) {
		return ImagesetResponse{}, fmt.Errorf("get imageset rating: %w", err)
	}

	return buildImagesetResponse(h.processor, imageset, meta, progress, isFavorited, rating), nil
}

// GetImageset returns one image set.
//
//	@Summary		Get an image set
//	@Tags			imagesets
//	@Produce		json
//	@Param			id	path		string	true	"Image set ID"
//	@Success		200	{object}	ImagesetResponse
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id} [get]
func (h *ImagesetHandler) GetImageset(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	imageset, ok := h.loadScopedImageset(w, r, id)
	if !ok {
		return
	}

	resp, err := h.imagesetResponseFor(r.Context(), imageset, auth.UserIDFromContext(r.Context()))
	if err != nil {
		h.logger.Error("build imageset response failed", "id", id, "error", err)
		response.InternalError(w, "failed to get image set")

		return
	}

	response.JSON(w, http.StatusOK, resp)
}

// DeleteImageset removes an image set and its cache; optionally deletes files.
//
//	@Summary		Delete an image set
//	@Tags			imagesets
//	@Param			id			path	string	true	"Image set ID"
//	@Param			delete_file	query	bool	false	"Also delete files from disk"
//	@Success		204
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id} [delete]
func (h *ImagesetHandler) DeleteImageset(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	deleteFile := r.URL.Query().Get("delete_file") == queryTrue

	imageset, ok := h.loadScopedImageset(w, r, id)
	if !ok {
		return
	}

	if err := h.queries.DeleteImageset(r.Context(), id); err != nil {
		h.logger.Error("delete imageset failed", "id", id, "error", err)
		response.InternalError(w, "failed to delete image set")

		return
	}

	if err := h.processor.EvictAll(image.ImagesetCacheKey(id)); err != nil {
		h.logger.Warn("evict imageset cache failed", "id", id, "error", err)
	}

	if deleteFile {
		if err := archive.Delete(imageset.FilePath); err != nil {
			h.logger.Warn("delete imageset source failed", "id", id, "path", imageset.FilePath, "error", err)
		}
	}

	message := fmt.Sprintf("Deleted image set %q", imageset.Title)
	if deleteFile {
		message += " and its file"
	}

	h.activity.Record(r.Context(), activity.SeverityWarning, activity.EventArchiveDeleted, message)
	h.logger.Info("imageset deleted", "id", id, "delete_file", deleteFile)
	response.NoContent(w)
}

// GetImagesetCover serves the thumbnail for the image set's cover page.
//
//	@Summary		Get an image set cover
//	@Description	Serves the thumbnail for the image set's cover page. Callers should include cover_page as a `v` query param to bust the long-lived cache when the chosen page changes - the response itself ignores the query string.
//	@Tags			imagesets
//	@Produce		image/webp
//	@Param			id	path	string	true	"Image set ID"
//	@Param			v	query	int		false	"Cache-busting version - the image set's current cover_page"
//	@Success		200
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/cover [get]
func (h *ImagesetHandler) GetImagesetCover(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validImagesetID(id) {
		response.BadRequest(w, "invalid image set id")
		return
	}

	imageset, ok := h.loadScopedImageset(w, r, id)
	if !ok {
		return
	}

	serveWorkCover(w, r, h.processor, image.ImagesetCacheKey(id), int(imageset.CoverPage), int(imageset.PageCount))
}

// SetImagesetCover selects the image set's cover page.
//
//	@Summary		Set an image set cover
//	@Tags			imagesets
//	@Accept			json
//	@Param			id		path	string			true	"Image set ID"
//	@Param			body	body	SetCoverRequest	true	"Cover page"
//	@Success		200		{object}	ImagesetResponse
//	@Failure		400		{object}	response.Error
//	@Failure		403		{object}	response.Error
//	@Failure		404		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/imagesets/{id}/cover [put]
func (h *ImagesetHandler) SetImagesetCover(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validImagesetID(id) {
		response.BadRequest(w, "invalid image set id")
		return
	}

	userID := auth.UserIDFromContext(r.Context())

	imageset, ok := h.loadScopedImageset(w, r, id)
	if !ok {
		return
	}

	var body SetCoverRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.BadRequest(w, "invalid request body")
		return
	}

	if body.Page < 0 || body.Page >= int(imageset.PageCount) {
		response.BadRequest(w, "page out of range")
		return
	}

	if err := h.queries.UpdateImagesetCoverPage(r.Context(), sqlc.UpdateImagesetCoverPageParams{
		ID:        id,
		CoverPage: int64(body.Page),
	}); err != nil {
		h.logger.Error("update imageset cover page failed", "id", id, "error", err)
		response.InternalError(w, "failed to update cover")

		return
	}

	key := image.ImagesetCacheKey(id)
	if h.processor.ThumbPath(key, body.Page) == "" {
		if err := h.queue.EnqueueOnce(r.Context(), jobs.JobTypeImagesetCover, jobs.ImagesetCoverPayload{
			ImagesetID: id,
			FilePath:   imageset.FilePath,
			PageIndex:  body.Page,
		}); err != nil {
			h.logger.Error("enqueue imageset cover job failed", "id", id, "error", err)
			response.InternalError(w, "failed to trigger cover generation")

			return
		}
	}

	imageset, err := h.queries.GetImagesetByID(r.Context(), id)
	if err != nil {
		h.logger.Error("get updated imageset failed", "id", id, "error", err)
		response.InternalError(w, "failed to get updated image set")

		return
	}

	resp, err := h.imagesetResponseFor(r.Context(), imageset, userID)
	if err != nil {
		h.logger.Error("build updated imageset response failed", "id", id, "error", err)
		response.InternalError(w, "failed to get updated image set")

		return
	}

	response.JSON(w, http.StatusOK, resp)
}

// GetImagesetPage serves a full-resolution image-set page.
//
//	@Summary		Get an image set page
//	@Tags			imagesets
//	@Produce		image/webp
//	@Param			id		path	string	true	"Image set ID"
//	@Param			index	path	int		true	"Page index (0-based)"
//	@Success		200
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/pages/{index} [get]
func (h *ImagesetHandler) GetImagesetPage(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validImagesetID(id) {
		response.BadRequest(w, "invalid image set id")
		return
	}

	index, ok := parseWorkPageIndex(w, r)
	if !ok {
		return
	}

	imageset, ok := h.loadScopedImageset(w, r, id)
	if !ok {
		return
	}

	serveWorkPage(w, h.cache, h.logger, image.ImagesetCacheKey(id), imageset.FilePath, int(imageset.PageCount), index)
}

// GetImagesetPageThumbnail serves an already generated page thumbnail.
//
//	@Summary		Get an image set page thumbnail
//	@Tags			imagesets
//	@Produce		image/webp
//	@Param			id		path	string	true	"Image set ID"
//	@Param			index	path	int		true	"Page index (0-based)"
//	@Success		200
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/pages/{index}/thumbnail [get]
func (h *ImagesetHandler) GetImagesetPageThumbnail(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validImagesetID(id) {
		response.BadRequest(w, "invalid image set id")
		return
	}

	index, ok := parseWorkPageIndex(w, r)
	if !ok {
		return
	}

	imageset, ok := h.loadScopedImageset(w, r, id)
	if !ok {
		return
	}

	serveWorkPageThumbnail(w, r, h.processor, image.ImagesetCacheKey(id), int(imageset.PageCount), index)
}

// GenerateImagesetThumbnails enqueues per-page thumbnail generation.
//
//	@Summary		Trigger image set thumbnail generation
//	@Description	Enqueues background generation of this image set's per-page thumbnails. Safe to call repeatedly; a pending/running job is not duplicated. Returns 204 when all thumbnails are already ready.
//	@Tags			imagesets
//	@Param			id	path	string	true	"Image set ID"
//	@Success		202	{object}	nil	"generation started"
//	@Success		204	{object}	nil	"thumbnails already ready"
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/thumbnails [post]
func (h *ImagesetHandler) GenerateImagesetThumbnails(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	imageset, ok := h.loadScopedImageset(w, r, id)
	if !ok {
		return
	}

	key := image.ImagesetCacheKey(id)
	if h.processor.ThumbsReady(key, int(imageset.PageCount)) {
		response.NoContent(w)
		return
	}

	if err := h.queue.EnqueueOnce(r.Context(), jobs.JobTypeImagesetThumbnail, jobs.ImagesetThumbnailPayload{
		ImagesetID: id,
		FilePath:   imageset.FilePath,
	}); err != nil {
		h.logger.Error("enqueue imageset thumbnail job failed", "id", id, "error", err)
		response.InternalError(w, "failed to trigger thumbnail generation")

		return
	}

	w.WriteHeader(http.StatusAccepted)
}

// StreamImagesetThumbnailEvents streams SSE thumbnail progress.
//
//	@Summary		Stream image set thumbnail events
//	@Tags			imagesets
//	@Produce		text/event-stream
//	@Param			id	path	string	true	"Image set ID"
//	@Success		200
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/imagesets/{id}/thumbnails/events [get]
func (h *ImagesetHandler) StreamImagesetThumbnailEvents(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	imageset, ok := h.loadScopedImageset(w, r, id)
	if !ok {
		return
	}

	streamWorkThumbnails(w, r, h.processor, h.broadcaster, image.ImagesetCacheKey(id), int(imageset.PageCount))
}
