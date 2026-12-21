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
	"Shoka/internal/metadata"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// audioIDPattern matches the IDs produced by util.GenerateID. The id arrives
// as an untrusted path parameter and is used to build cache paths, so the
// alphabet is checked before it can escape the cache root.
var audioIDPattern = regexp.MustCompile(`^[A-Za-z0-9]+$`)

func validAudioID(id string) bool {
	return audioIDPattern.MatchString(id)
}

// AudioHandler serves the audio work list, detail, media, and per-user state
// endpoints.
type AudioHandler struct {
	queries     *sqlc.Queries
	db          *sql.DB
	processor   *image.Processor
	cache       *image.Cache
	queue       *jobs.Queue
	broadcaster *events.ThumbnailBroadcaster
	pipeline    *metadata.Pipeline
	logger      *slog.Logger
	activity    *activity.Recorder
}

// NewAudioHandler returns an AudioHandler backed by queries, db, the shared
// image processor and preview cache, and the job queue plus thumbnail
// progress broadcaster used by gallery generation.
func NewAudioHandler(
	queries *sqlc.Queries,
	db *sql.DB,
	processor *image.Processor,
	cache *image.Cache,
	queue *jobs.Queue,
	broadcaster *events.ThumbnailBroadcaster,
	pipeline *metadata.Pipeline,
	log *slog.Logger,
	recorder *activity.Recorder,
) *AudioHandler {
	return &AudioHandler{
		queries:     queries,
		db:          db,
		processor:   processor,
		cache:       cache,
		queue:       queue,
		broadcaster: broadcaster,
		pipeline:    pipeline,
		logger:      log.With("handler", "audio"),
		activity:    recorder,
	}
}

// AudioTrackResponse is one playable file of a work.
type AudioTrackResponse struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	// Folder path under the work ("/"-separated, any depth), or "" for files at
	// the work root. Each distinct path is its own folder in the explorer, so
	// sibling versions (01_WAV/SEあり, 01_WAV/SEなし) are never merged.
	Folder          string `json:"folder"`
	DurationSeconds int64  `json:"duration_seconds"`
}

// AudioImageResponse is one viewable image of a work.
type AudioImageResponse struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
}

// AudioListItem is one row of the audio list.
type AudioListItem struct {
	ID              string     `json:"id"`
	Title           string     `json:"title"`
	LibraryID       string     `json:"library_id"`
	DurationSeconds int64      `json:"duration_seconds"`
	ReleaseDate     *time.Time `json:"release_date"`
	Language        *string    `json:"language"`
	Circle          *string    `json:"circle"`
	CoverReady      bool       `json:"cover_ready"`
	CoverUpdatedAt  *time.Time `json:"cover_updated_at"`
	CoverWidth      int        `json:"cover_width"`
	CoverHeight     int        `json:"cover_height"`
	IsFavorited     bool       `json:"is_favorited"`
	IsPlayed        bool       `json:"is_played"`
	IsCompleted     bool       `json:"is_completed"`
	Rating          *int       `json:"rating"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// AudioResponse is the full representation of one audio work.
type AudioResponse struct {
	ID              string     `json:"id"`
	Title           string     `json:"title"`
	LibraryID       string     `json:"library_id"`
	DurationSeconds int64      `json:"duration_seconds"`
	ReleaseDate     *time.Time `json:"release_date"`
	Language        *string    `json:"language"`
	Circle          *string    `json:"circle"`
	// DLsiteID is the RJ/VJ/BJ product code derived from the work's folder
	// name, or its title when the folder has none.
	DLsiteID string `json:"dlsite_id"`
	// DLsiteURL is the product page captured from DLsite, or the maniax page
	// for an RJ work that has not been fetched yet.
	DLsiteURL      string               `json:"dlsite_url"`
	Artists        []string             `json:"artists"`
	Tags           []string             `json:"tags"`
	VoiceActors    []string             `json:"voice_actors"`
	Tracks         []AudioTrackResponse `json:"tracks"`
	Images         []AudioImageResponse `json:"images"`
	CoverReady     bool                 `json:"cover_ready"`
	CoverUpdatedAt *time.Time           `json:"cover_updated_at"`
	CoverWidth     int                  `json:"cover_width"`
	CoverHeight    int                  `json:"cover_height"`
	// CoverIndex is the 0-based gallery image the cover is rendered from,
	// clamped to the current image list (see image.AudioCoverIndex).
	CoverIndex  int       `json:"cover_index"`
	IsFavorited bool      `json:"is_favorited"`
	IsPlayed    bool      `json:"is_played"`
	IsCompleted bool      `json:"is_completed"`
	Rating      *int      `json:"rating"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// AudioListResponse is a single page of audio works plus the total count.
type AudioListResponse struct {
	Items []AudioListItem `json:"items"`
	Total int64           `json:"total"`
	Page  int             `json:"page"`
	Limit int             `json:"limit"`
}

// audioRelations holds the names of the four taxonomies an audio work can be
// linked to.
type audioRelations struct {
	artists     []string
	tags        []string
	circles     []string
	voiceActors []string
}

// loadAudioRelations reads every relation name in a fixed number of queries,
// normalizing nil to empty slices.
func (h *AudioHandler) loadAudioRelations(ctx context.Context, audioID string) (audioRelations, error) {
	var rel audioRelations

	queries := []struct {
		load func(context.Context, string) ([]string, error)
		into *[]string
	}{
		{h.queries.GetAudioArtistNames, &rel.artists},
		{h.queries.GetAudioTagNames, &rel.tags},
		{h.queries.GetAudioCircleNames, &rel.circles},
		{h.queries.GetAudioVoiceActorNames, &rel.voiceActors},
	}

	for _, q := range queries {
		names, err := q.load(ctx, audioID)
		if err != nil {
			return audioRelations{}, err
		}

		*q.into = append(make([]string, 0, len(names)), names...)
	}

	return rel, nil
}

// loadScopedAudio resolves an audio work under the caller's library scope,
// writing the failure response itself.
func (h *AudioHandler) loadScopedAudio(w http.ResponseWriter, r *http.Request, id string) (sqlc.Audio, bool) {
	if !validAudioID(id) {
		response.NotFound(w, "audio not found")
		return sqlc.Audio{}, false
	}

	audio, err := h.queries.GetAudioByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.NotFound(w, "audio not found")
			return sqlc.Audio{}, false
		}

		h.logger.Error("get audio failed", "id", id, "error", err)
		response.InternalError(w, "failed to get audio")

		return sqlc.Audio{}, false
	}

	if !auth.LibraryScopeFromContext(r.Context()).Allows(audio.LibraryID) {
		response.NotFound(w, "audio not found")
		return sqlc.Audio{}, false
	}

	return audio, true
}

// audioResponseFor assembles the full AudioResponse for one work: relations,
// ordered tracks/images, and this user's favorite/rating state.
func (h *AudioHandler) audioResponseFor(ctx context.Context, audio sqlc.Audio, userID string) (AudioResponse, error) {
	rel, err := h.loadAudioRelations(ctx, audio.ID)
	if err != nil {
		return AudioResponse{}, err
	}

	files, err := h.queries.GetAudioFiles(ctx, audio.ID)
	if err != nil {
		return AudioResponse{}, err
	}

	images, err := h.queries.GetAudioImages(ctx, audio.ID)
	if err != nil {
		return AudioResponse{}, err
	}

	isFavorited, err := h.queries.AudioIsFavorited(ctx, sqlc.AudioIsFavoritedParams{
		AudioID: audio.ID,
		Uid:     userID,
	})
	if err != nil {
		return AudioResponse{}, err
	}

	isPlayed := false
	isCompleted := false

	if completed, err := h.queries.GetAudioPlayState(ctx, sqlc.GetAudioPlayStateParams{
		AudioID: audio.ID,
		Uid:     userID,
	}); err == nil {
		isPlayed = true
		isCompleted = completed != 0
	} else if !errors.Is(err, sql.ErrNoRows) {
		return AudioResponse{}, err
	}

	var rating *int

	if v, err := h.queries.GetAudioRating(ctx, sqlc.GetAudioRatingParams{
		AudioID: audio.ID,
		Uid:     userID,
	}); err == nil {
		iv := int(v)
		rating = &iv
	} else if !errors.Is(err, sql.ErrNoRows) {
		return AudioResponse{}, err
	}

	cover := h.processor.CachedAudioCover(audio.ID)

	resp := AudioResponse{
		ID:              audio.ID,
		Title:           audio.Title,
		LibraryID:       audio.LibraryID,
		DurationSeconds: audio.DurationSeconds,
		ReleaseDate:     audio.ReleaseDate,
		Language:        audio.Language,
		DLsiteID:        audioDlsiteID(audio),
		DLsiteURL:       audioDlsiteURL(audio),
		Artists:         rel.artists,
		Tags:            rel.tags,
		VoiceActors:     rel.voiceActors,
		Tracks:          make([]AudioTrackResponse, 0, len(files)),
		Images:          make([]AudioImageResponse, 0, len(images)),
		CoverReady:      cover.Path != "",
		CoverUpdatedAt:  cover.ModTime,
		CoverWidth:      cover.Width,
		CoverHeight:     cover.Height,
		CoverIndex:      image.AudioCoverIndex(audio.CoverIndex, len(images)),
		IsFavorited:     isFavorited,
		IsPlayed:        isPlayed,
		IsCompleted:     isCompleted,
		Rating:          rating,
		UpdatedAt:       audio.UpdatedAt,
	}

	if len(rel.circles) > 0 {
		resp.Circle = &rel.circles[0]
	}

	for i, f := range files {
		resp.Tracks = append(resp.Tracks, AudioTrackResponse{
			Index:           i,
			Name:            filepath.Base(f.RelativePath),
			Folder:          trackFolder(f.RelativePath),
			DurationSeconds: f.DurationSeconds,
		})
	}

	for i, img := range images {
		resp.Images = append(resp.Images, AudioImageResponse{
			Index: i,
			Name:  filepath.Base(img.RelativePath),
		})
	}

	return resp, nil
}

// GetAudios godoc
//
//	@Summary		List audio works with pagination
//	@Tags			audio
//	@Produce		json
//	@Param			library_id	query		string	false	"Only this audio library"
//	@Param			q			query		string	false	"Title/artist/tag/circle/voice actor search (3+ characters)"
//	@Param			favorites	query		bool	false	"Only works the current user has favorited"
//	@Param			played		query		bool	false	"Only works the current user has started or finished"
//	@Param			sort		query		string	false	"Sort order; valid values come from GET /api/audio/sort-options"
//	@Param			rating		query		int		false	"Only works the current user rated this many stars (1-5)"
//	@Param			play_status	query		string	false	"Filter by the current user's play status (unplayed, in_progress, finished)"
//	@Param			tag			query		string	false	"Filter by tag name (repeatable)"
//	@Param			artist		query		string	false	"Filter by artist name (repeatable)"
//	@Param			circle		query		string	false	"Filter by circle name (repeatable)"
//	@Param			voice_actor	query		string	false	"Filter by voice actor name (repeatable)"
//	@Param			page		query		int		false	"Page number (1-based)"	default(1)
//	@Param			limit		query		int		false	"Items per page"		default(50)
//	@Success		200	{object}	AudioListResponse
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio [get]
func (h *AudioHandler) GetAudios(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	page, limit := parsePagination(r, defaultListLimit)

	f := audioFilterFromRequest(r, page, limit)

	if !h.applyAudioScope(w, r, &f) {
		return
	}

	rows, total, err := database.ListAudio(ctx, h.db, f)
	if err != nil {
		h.logger.Error("list audio failed", "error", err)
		response.InternalError(w, "failed to list audio")

		return
	}

	items, err := buildAudioListItems(ctx, h.queries, h.processor, f.UserID, rows)
	if err != nil {
		h.logger.Error("enrich audio list failed", "error", err)
		response.InternalError(w, "failed to list audio")

		return
	}

	response.JSON(w, http.StatusOK, AudioListResponse{
		Items: items,
		Total: total,
		Page:  page,
		Limit: limit,
	})
}

// GetRandomAudio godoc
//
//	@Summary		Pick a random audio work from the filtered set
//	@Description	Returns the id of one work matching the same filters as GET /api/audio (minus page/limit/sort). Spans every library the caller may access unless library_id is given.
//	@Tags			audio
//	@Produce		json
//	@Param			library_id	query		string	false	"Only this audio library"
//	@Param			q			query		string	false	"Title/artist/tag/circle/voice actor search (3+ characters)"
//	@Param			favorites	query		bool	false	"Only works the current user has favorited"
//	@Param			played		query		bool	false	"Only works the current user has started or finished"
//	@Param			rating		query		int		false	"Only works the current user rated this many stars (1-5)"
//	@Param			play_status	query		string	false	"Filter by the current user's play status (unplayed, in_progress, finished)"
//	@Param			tag			query		string	false	"Filter by tag name (repeatable)"
//	@Param			artist		query		string	false	"Filter by artist name (repeatable)"
//	@Param			circle		query		string	false	"Filter by circle name (repeatable)"
//	@Param			voice_actor	query		string	false	"Filter by voice actor name (repeatable)"
//	@Success		200	{object}	RandomItemResponse
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/random [get]
func (h *AudioHandler) GetRandomAudio(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	f := audioFilterFromRequest(r, 1, 1)

	if !h.applyAudioScope(w, r, &f) {
		return
	}

	id, err := database.RandomAudio(ctx, h.db, f)
	if errors.Is(err, sql.ErrNoRows) {
		response.NotFound(w, "no works match the current filters")
		return
	}

	if err != nil {
		h.logger.Error("random audio failed", "error", err)
		response.InternalError(w, "failed to pick a random work")

		return
	}

	response.JSON(w, http.StatusOK, RandomItemResponse{ID: id})
}

// GetAudioSortOptions godoc
//
//	@Summary		List audio sort options
//	@Description	Returns every valid value for the "sort" query param on GET /api/audio, with a display name for UI dropdowns
//	@Tags			audio
//	@Produce		json
//	@Success		200	{array}		SortOptionResponse
//	@Router			/api/audio/sort-options [get]
func (h *AudioHandler) GetAudioSortOptions(w http.ResponseWriter, _ *http.Request) {
	items := make([]SortOptionResponse, 0, len(database.AudioSortOptions))
	for _, opt := range database.AudioSortOptions {
		items = append(items, SortOptionResponse{
			Value:       opt.Value,
			DisplayName: opt.DisplayName,
		})
	}

	response.JSON(w, http.StatusOK, items)
}

// playStatusParam validates the play_status query param. Anything but the
// three known values is treated as unset.
func playStatusParam(raw string) string {
	switch raw {
	case "unplayed", "in_progress", "finished":
		return raw
	}

	return ""
}

// audioFilterFromRequest reads the list query parameters into an unfiltered
// (scope-wise) AudioFilter.
func audioFilterFromRequest(r *http.Request, page, limit int) database.AudioFilter {
	query := r.URL.Query()

	return database.AudioFilter{
		LibraryID:     query.Get("library_id"),
		Query:         query.Get("q"),
		Artists:       query["artist"],
		Tags:          query["tag"],
		Circles:       query["circle"],
		VoiceActors:   query["voice_actor"],
		FavoritesOnly: query.Get("favorites") == queryTrue,
		PlayedOnly:    query.Get("played") == queryTrue,
		Rating:        int(ratingFilterParam(query.Get("rating"))),
		PlayStatus:    playStatusParam(query.Get("play_status")),
		Sort:          query.Get("sort"),
		Limit:         int64(limit),
		Offset:        int64((page - 1) * limit),
		UserID:        auth.UserIDFromContext(r.Context()),
	}
}

// scopeAudioFilter is the audio counterpart of scopeArchiveFilter.
func scopeAudioFilter(scope auth.LibraryScope, f *database.AudioFilter) bool {
	if f.LibraryID != "" {
		return scope.Allows(f.LibraryID)
	}

	if !scope.Unrestricted() {
		f.LibraryIDs = scope.IDs
		if f.LibraryIDs == nil {
			f.LibraryIDs = []string{}
		}
	}

	return true
}

// applyAudioScope narrows f to the caller's library access, writing the
// failure response and returning false when it cannot.
func (h *AudioHandler) applyAudioScope(w http.ResponseWriter, r *http.Request, f *database.AudioFilter) bool {
	ctx := r.Context()
	scope := auth.LibraryScopeFromContext(ctx)

	if f.LibraryID == "" {
		scopeAudioFilter(scope, f)
		return true
	}

	lib, err := h.queries.GetLibraryByID(ctx, f.LibraryID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.NotFound(w, "library not found")
			return false
		}

		h.logger.Error("get library failed", "id", f.LibraryID, "error", err)
		response.InternalError(w, "failed to get library")

		return false
	}

	if lib.Type != libraryTypeAudio || !scope.Allows(lib.ID) {
		response.NotFound(w, "library not found")
		return false
	}

	return true
}

// buildAudioListItems attaches this user's favorite, played, and rating
// state and cover readiness to a page of list rows. Package-level so
// SearchHandler can build the same shape for its voice-work category.
func buildAudioListItems(
	ctx context.Context,
	queries *sqlc.Queries,
	processor *image.Processor,
	userID string,
	rows []database.AudioListRow,
) ([]AudioListItem, error) {
	favorited := make(map[string]bool)
	played := make(map[string]bool)
	completed := make(map[string]bool)
	ratings := make(map[string]int)

	if len(rows) > 0 {
		ids := make([]string, len(rows))
		for i, row := range rows {
			ids[i] = row.ID
		}

		favoritedIDs, err := queries.GetFavoritedAudioIDs(ctx, sqlc.GetFavoritedAudioIDsParams{
			Uid: userID,
			Ids: ids,
		})
		if err != nil {
			return nil, err
		}

		for _, id := range favoritedIDs {
			favorited[id] = true
		}

		playStates, err := queries.GetAudioPlayStates(ctx, sqlc.GetAudioPlayStatesParams{
			Uid: userID,
			Ids: ids,
		})
		if err != nil {
			return nil, err
		}

		for _, state := range playStates {
			played[state.AudioID] = true
			completed[state.AudioID] = state.Completed != 0
		}

		ratingRows, err := queries.GetAudioRatingsForIDs(ctx, sqlc.GetAudioRatingsForIDsParams{
			Uid: userID,
			Ids: ids,
		})
		if err != nil {
			return nil, err
		}

		for _, row := range ratingRows {
			ratings[row.AudioID] = int(row.Rating)
		}
	}

	items := make([]AudioListItem, 0, len(rows))
	for _, row := range rows {
		cover := processor.CachedAudioCover(row.ID)

		item := AudioListItem{
			ID:              row.ID,
			Title:           row.Title,
			LibraryID:       row.LibraryID,
			DurationSeconds: row.DurationSeconds,
			ReleaseDate:     row.ReleaseDate,
			Language:        row.Language,
			Circle:          row.Circle,
			CoverReady:      cover.Path != "",
			CoverUpdatedAt:  cover.ModTime,
			CoverWidth:      cover.Width,
			CoverHeight:     cover.Height,
			IsFavorited:     favorited[row.ID],
			IsPlayed:        played[row.ID],
			IsCompleted:     completed[row.ID],
			UpdatedAt:       row.UpdatedAt,
		}

		if rating, ok := ratings[row.ID]; ok {
			item.Rating = &rating
		}

		items = append(items, item)
	}

	return items, nil
}

// GetAudio godoc
//
//	@Summary		Get a single audio work
//	@Tags			audio
//	@Produce		json
//	@Param			id	path		string	true	"Audio ID"
//	@Success		200	{object}	AudioResponse
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id} [get]
func (h *AudioHandler) GetAudio(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	audio, ok := h.loadScopedAudio(w, r, id)
	if !ok {
		return
	}

	resp, err := h.audioResponseFor(r.Context(), audio, auth.UserIDFromContext(r.Context()))
	if err != nil {
		h.logger.Error("build audio response failed", "id", id, "error", err)
		response.InternalError(w, "failed to get audio")

		return
	}

	response.JSON(w, http.StatusOK, resp)
}

// UpdateAudioRequest is the body of a full metadata edit. Every array is a
// full replacement; a missing or null array clears that relation.
type UpdateAudioRequest struct {
	Title       string   `json:"title"`
	ReleaseDate *string  `json:"release_date"` // "YYYY-MM-DD" or null
	Language    *string  `json:"language"`
	Circle      *string  `json:"circle"`
	Artists     []string `json:"artists"`
	Tags        []string `json:"tags"`
	VoiceActors []string `json:"voice_actors"`
	// CoverURL is optional: omitted leaves the cover alone, an empty string
	// clears an imported DLsite cover, and an img.dlsite.jp URL imports it.
	CoverURL *string `json:"cover_url"`
	// DLsiteURL is optional: omitted leaves the stored product page alone, an
	// empty string clears it, and a dlsite.com work URL stores it.
	DLsiteURL *string `json:"dlsite_url"`
}

// UpdateAudio godoc
//
//	@Summary		Update an audio work's metadata
//	@Description	Full replacement of the scalar metadata and every relation. An optional cover_url imports a DLsite cover (empty clears one). Metadata is saved even when the cover download fails.
//	@Tags			audio
//	@Accept			json
//	@Produce		json
//	@Param			id		path		string				true	"Audio ID"
//	@Param			body	body		UpdateAudioRequest	true	"Fields to set"
//	@Success		200	{object}	AudioResponse
//	@Failure		400	{object}	response.Error
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id} [patch]
func (h *AudioHandler) UpdateAudio(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	audio, ok := h.loadScopedAudio(w, r, id)
	if !ok {
		return
	}

	var body UpdateAudioRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.BadRequest(w, "invalid request body")
		return
	}

	title := strings.TrimSpace(body.Title)
	if title == "" {
		response.BadRequest(w, "title is required")
		return
	}

	releaseDate, ok := parseAudioReleaseDate(w, body.ReleaseDate)
	if !ok {
		return
	}

	result := &metadata.AudioResult{
		Title:       title,
		ReleaseDate: releaseDate,
		Language:    optionalName(body.Language),
		Artists:     body.Artists,
		Tags:        body.Tags,
		VoiceActors: body.VoiceActors,
	}

	if circle := optionalName(body.Circle); circle != nil {
		result.Circles = []string{*circle}
	}

	coverURL, cover, ok := h.prepareAudioCover(r.Context(), w, id, body.CoverURL)
	if !ok {
		return
	}

	dlsiteURL, setDlsiteURL, ok := prepareAudioDlsiteURL(w, body.DLsiteURL)
	if !ok {
		return
	}

	if err := metadata.ApplyAudioMetadata(r.Context(), h.queries, h.db, audio.ID, result); err != nil {
		h.logger.Error("apply audio metadata failed", "id", id, "error", err)
		response.InternalError(w, "failed to update audio")

		return
	}

	if body.CoverURL != nil {
		h.applyAudioCoverUpdate(r.Context(), audio.ID, coverURL, cover)
	}

	if setDlsiteURL {
		h.storeAudioDlsiteURL(r.Context(), audio.ID, dlsiteURL)
	}

	updated, err := h.queries.GetAudioByID(r.Context(), audio.ID)
	if err != nil {
		h.logger.Error("reload audio failed", "id", id, "error", err)
		response.InternalError(w, "failed to update audio")

		return
	}

	resp, err := h.audioResponseFor(r.Context(), updated, auth.UserIDFromContext(r.Context()))
	if err != nil {
		h.logger.Error("build audio response failed", "id", id, "error", err)
		response.InternalError(w, "failed to update audio")

		return
	}

	response.JSON(w, http.StatusOK, resp)
}

// prepareAudioCover validates and downloads an optional imported cover. A nil
// or empty URL skips the download; an invalid URL writes a 400 and reports
// ok=false. A download failure only logs: the metadata edit still applies.
func (h *AudioHandler) prepareAudioCover(
	ctx context.Context,
	w http.ResponseWriter,
	id string,
	raw *string,
) (coverURL string, cover []byte, ok bool) {
	if raw == nil {
		return "", nil, true
	}

	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return "", nil, true
	}

	normalized, valid := metadata.NormalizeDLsiteCoverURL(trimmed)
	if !valid {
		response.BadRequest(w, "invalid cover URL")
		return "", nil, false
	}

	data, err := metadata.DownloadDLsiteCover(ctx, normalized)
	if err != nil {
		h.logger.Warn("download audio cover failed, keeping existing cover",
			"id", id, "url", normalized, "error", err)

		return normalized, nil, true
	}

	return normalized, data, true
}

func (h *AudioHandler) storeAudioDlsiteURL(ctx context.Context, audioID, storeURL string) {
	if err := h.queries.SetAudioDlsiteURL(ctx, sqlc.SetAudioDlsiteURLParams{
		DlsiteUrl: storeURL,
		ID:        audioID,
	}); err != nil {
		h.logger.Warn("store audio DLsite URL failed", "id", audioID, "error", err)
	}
}

// prepareAudioDlsiteURL validates an optional product-page update. A nil
// pointer means "leave it alone"; an empty string clears it.
func prepareAudioDlsiteURL(w http.ResponseWriter, raw *string) (storeURL string, set, ok bool) {
	if raw == nil {
		return "", false, true
	}

	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return "", true, true
	}

	normalized, valid := metadata.NormalizeDLsiteStoreURL(trimmed)
	if !valid {
		response.BadRequest(w, "invalid DLsite URL")
		return "", false, false
	}

	return normalized, true, true
}

// applyAudioCoverUpdate stores or clears an imported cover after the metadata
// write. Failures are logged rather than returned: the metadata is already
// saved, and the next scan's stale-cover check can rebuild the render.
func (h *AudioHandler) applyAudioCoverUpdate(ctx context.Context, audioID, coverURL string, cover []byte) {
	if coverURL == "" {
		if err := h.queries.SetAudioCoverURL(ctx, sqlc.SetAudioCoverURLParams{ID: audioID}); err != nil {
			h.logger.Warn("clear imported audio cover failed", "id", audioID, "error", err)

			return
		}

		h.enqueueAudioCover(ctx, audioID)

		return
	}

	if len(cover) == 0 || h.processor == nil {
		return
	}

	if err := h.processor.GenerateAudioCover(ctx, audioID, bytes.NewReader(cover)); err != nil {
		h.logger.Warn("render imported audio cover failed", "id", audioID, "error", err)

		return
	}

	if err := h.queries.SetAudioCoverURL(ctx, sqlc.SetAudioCoverURLParams{
		CoverUrl: coverURL,
		ID:       audioID,
	}); err != nil {
		_ = h.processor.EvictAll(image.AudioCacheKey(audioID))
		h.logger.Warn("store imported audio cover url failed", "id", audioID, "error", err)

		return
	}

	h.enqueueAudioCover(ctx, audioID)
}

func (h *AudioHandler) enqueueAudioCover(ctx context.Context, audioID string) {
	if h.queue == nil {
		return
	}

	if err := h.queue.Enqueue(ctx, jobs.JobTypeAudioCover, jobs.AudioCoverPayload{AudioID: audioID}); err != nil {
		h.logger.Warn("enqueue audio cover failed", "id", audioID, "error", err)
	}
}

// parseAudioReleaseDate parses the optional "YYYY-MM-DD" release date,
// writing the 400 response and returning false when it is malformed.
func parseAudioReleaseDate(w http.ResponseWriter, raw *string) (*time.Time, bool) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, true
	}

	parsed, err := time.Parse("2006-01-02", strings.TrimSpace(*raw))
	if err != nil {
		response.BadRequest(w, "invalid release date")

		return nil, false
	}

	return &parsed, true
}

// trackFolder returns the folder a track lives in, relative to the work root,
// or "" when the file sits at the root. Works commonly nest a version folder
// under an audio folder (01_WAV/SEあり), so the whole relative path is the
// unit the explorer opens: collapsing it to the first segment would merge
// sibling versions into one list.
func trackFolder(relativePath string) string {
	dir := path.Dir(filepath.ToSlash(relativePath))
	if dir == "." {
		return ""
	}

	return dir
}

// optionalName trims an optional name, turning a blank into nil.
func optionalName(raw *string) *string {
	if raw == nil {
		return nil
	}

	name := strings.TrimSpace(*raw)
	if name == "" {
		return nil
	}

	return &name
}

// GetCover godoc
//
//	@Summary		Get an audio work's cover image
//	@Tags			audio
//	@Produce		image/webp
//	@Param			id	path		string	true	"Audio ID"
//	@Success		200	{file}		binary
//	@Failure		404	{object}	response.Error
//	@Router			/api/audio/{id}/cover [get]
func (h *AudioHandler) GetCover(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	if _, ok := h.loadScopedAudio(w, r, id); !ok {
		return
	}

	path := h.processor.AudioCoverPath(id)
	if path == "" {
		// A 404 is cacheable, and this one stops being true as soon as the
		// cover job finishes.
		w.Header().Set("Cache-Control", "no-store")
		response.NotFound(w, "cover not ready")

		return
	}

	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")

	//nolint:gosec // G703: id is constrained to [A-Za-z0-9]+ by validAudioID
	http.ServeFile(w, r, path)
}

// SetAudioCoverRequest selects which gallery image an audio work's cover is
// rendered from.
type SetAudioCoverRequest struct {
	Index int `json:"index"`
}

// SetCover godoc
//
//	@Summary		Set which gallery image is used as an audio work's cover
//	@Description	Renders the chosen image as the cover and stores it as audio.cover_index. The render is synchronous so the response already carries the new cover_updated_at. Deliberately a separate endpoint from PATCH /api/audio/{id} - cover choice is presentation state, not metadata, so a later metadata edit can never overwrite it.
//	@Tags			audio
//	@Accept			json
//	@Produce		json
//	@Param			id		path		string				true	"Audio ID"
//	@Param			body	body		SetAudioCoverRequest	true	"0-based gallery image index to use as the cover"
//	@Success		200	{object}	AudioResponse
//	@Failure		400	{object}	response.Error
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/cover [put]
func (h *AudioHandler) SetCover(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	audio, ok := h.loadScopedAudio(w, r, id)
	if !ok {
		return
	}

	var body SetAudioCoverRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.BadRequest(w, "invalid request body")
		return
	}

	images, err := h.queries.GetAudioImages(r.Context(), audio.ID)
	if err != nil {
		h.logger.Error("get audio images failed", "id", id, "error", err)
		response.InternalError(w, "failed to update cover")

		return
	}

	if body.Index < 0 || body.Index >= len(images) {
		response.BadRequest(w, "image out of range")
		return
	}

	// Render before changing the selection: a failed render leaves both the
	// old cover and the old index in place instead of pointing the row at an
	// image that was never rendered.
	if !h.renderAudioCoverImage(w, r, audio, images[body.Index]) {
		return
	}

	if err := h.queries.UpdateAudioCoverIndex(r.Context(), sqlc.UpdateAudioCoverIndexParams{
		ID:         audio.ID,
		CoverIndex: int64(body.Index),
	}); err != nil {
		// The file now shows the new image while the row still names the old
		// one. Evict so the next scan's stale-cover check rebuilds the row's
		// choice instead of serving the mismatched render.
		_ = h.processor.EvictAll(image.AudioCacheKey(audio.ID))

		h.logger.Error("update audio cover index failed", "id", id, "error", err)
		response.InternalError(w, "failed to update cover")

		return
	}

	updated, err := h.queries.GetAudioByID(r.Context(), audio.ID)
	if err != nil {
		h.logger.Error("get updated audio failed", "id", id, "error", err)
		response.InternalError(w, "failed to update cover")

		return
	}

	// A concurrent SetCover can render this work's cover after ours, so the
	// row matching body.Index does not prove the file does. Always rebuild
	// from the row's current selection: the job re-reads both the index and
	// the image list at run time. Enqueue rather than EnqueueOnce - a running
	// cover job is treated as pending yet cannot have seen this write.
	if err := h.queue.Enqueue(r.Context(), jobs.JobTypeAudioCover,
		jobs.AudioCoverPayload{AudioID: audio.ID}); err != nil {
		h.logger.Error("enqueue audio cover job failed", "id", id, "error", err)
	}

	resp, err := h.audioResponseFor(r.Context(), updated, auth.UserIDFromContext(r.Context()))
	if err != nil {
		h.logger.Error("build audio response failed", "id", id, "error", err)
		response.InternalError(w, "failed to update cover")

		return
	}

	response.JSON(w, http.StatusOK, resp)
}

// renderAudioCoverImage opens one of a work's images and renders it as the
// work's cover, writing the failure response and returning false when it
// cannot.
func (h *AudioHandler) renderAudioCoverImage(
	w http.ResponseWriter,
	r *http.Request,
	audio sqlc.Audio,
	img sqlc.AudioImage,
) bool {
	path, ok := audioMediaPath(w, audio.FolderPath, img.RelativePath)
	if !ok {
		return false
	}

	//nolint:gosec // G304: audioMediaPath rejected anything that escapes the work folder
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			response.NotFound(w, "image not found")
			return false
		}

		h.logger.Error("open cover image failed", "id", audio.ID, "error", err)
		response.InternalError(w, "failed to read image")

		return false
	}

	renderErr := h.processor.GenerateAudioCover(r.Context(), audio.ID, f)
	_ = f.Close()

	if renderErr != nil {
		h.logger.Error("generate audio cover failed", "id", audio.ID, "error", renderErr)
		response.InternalError(w, "failed to generate cover")

		return false
	}

	return true
}

// GetImage godoc
//
//	@Summary		Get one image of an audio work
//	@Tags			audio
//	@Produce		image/*
//	@Param			id		path		string	true	"Audio ID"
//	@Param			index	path		int		true	"0-based image index"
//	@Success		200		{file}		binary
//	@Failure		404		{object}	response.Error
//	@Router			/api/audio/{id}/images/{index} [get]
func (h *AudioHandler) GetImage(w http.ResponseWriter, r *http.Request) {
	audio, ok := h.loadScopedAudio(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	images, err := h.queries.GetAudioImages(r.Context(), audio.ID)
	if err != nil {
		h.logger.Error("get audio images failed", "id", audio.ID, "error", err)
		response.InternalError(w, "failed to get image")

		return
	}

	index, ok := mediaIndex(w, r, len(images))
	if !ok {
		return
	}

	path, ok := audioMediaPath(w, audio.FolderPath, images[index].RelativePath)
	if !ok {
		return
	}

	w.Header().Set("Cache-Control", "private, max-age=86400")

	http.ServeFile(w, r, path)
}

// GetImageThumbnail godoc
//
//	@Summary		Get one image's gallery thumbnail
//	@Description	Read-only — serves a 360px WebP thumbnail only if it has already been generated. Does not trigger generation; call POST .../thumbnails for that.
//	@Tags			audio
//	@Produce		image/webp
//	@Param			id		path		string	true	"Audio ID"
//	@Param			index	path		int		true	"0-based image index"
//	@Success		200		{file}		binary
//	@Failure		404		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/audio/{id}/images/{index}/thumbnail [get]
func (h *AudioHandler) GetImageThumbnail(w http.ResponseWriter, r *http.Request) {
	audio, ok := h.loadScopedAudio(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	images, err := h.queries.GetAudioImages(r.Context(), audio.ID)
	if err != nil {
		h.logger.Error("get audio images failed", "id", audio.ID, "error", err)
		response.InternalError(w, "failed to get image")

		return
	}

	index, ok := mediaIndex(w, r, len(images))
	if !ok {
		return
	}

	path := h.processor.AudioThumbPath(audio.ID, index)
	if path == "" {
		// Same reasoning as the archive thumbnail's 404: this one stops being
		// true once generation reaches this image, and a heuristically cached
		// 404 under this unversioned URL would keep the thumbnail broken.
		w.Header().Set("Cache-Control", "no-store")
		response.NotFound(w, "thumbnail not ready")

		return
	}

	// Set explicitly instead of relying on http.ServeFile's extension lookup.
	w.Header().Set("Content-Type", "image/webp")
	// Same policy as GetImage: a render-settings change ages out within a day
	// rather than being pinned forever by a cache-busting query the client
	// cannot know.
	w.Header().Set("Cache-Control", "private, max-age=86400")

	http.ServeFile(w, r, path)
}

// GetImagePreview godoc
//
//	@Summary		Get one image's preview render
//	@Description	Rendered WebP, at most 2400 px wide, served through the in-memory image cache.
//	@Tags			audio
//	@Produce		image/webp
//	@Param			id		path		string	true	"Audio ID"
//	@Param			index	path		int		true	"0-based image index"
//	@Success		200		{file}		binary
//	@Failure		404		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/audio/{id}/images/{index}/preview [get]
func (h *AudioHandler) GetImagePreview(w http.ResponseWriter, r *http.Request) {
	audio, ok := h.loadScopedAudio(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	images, err := h.queries.GetAudioImages(r.Context(), audio.ID)
	if err != nil {
		h.logger.Error("get audio images failed", "id", audio.ID, "error", err)
		response.InternalError(w, "failed to get image")

		return
	}

	index, ok := mediaIndex(w, r, len(images))
	if !ok {
		return
	}

	path, ok := audioMediaPath(w, audio.FolderPath, images[index].RelativePath)
	if !ok {
		return
	}

	// updated_at is part of the key so a rescan cannot serve a previous
	// file's render from memory.
	key := fmt.Sprintf("%s:%d:%d", image.AudioCacheKey(audio.ID), audio.UpdatedAt.UnixNano(), index)

	data, err := h.cache.GetImageFile(key, path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			w.Header().Set("Cache-Control", "no-store")
			response.NotFound(w, "image not found")

			return
		}

		h.logger.Error("render image preview failed", "id", audio.ID, "index", index, "error", err)
		response.InternalError(w, "failed to render image")

		return
	}

	w.Header().Set("Content-Type", "image/webp")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// GenerateImageThumbnails godoc
//
//	@Summary		Trigger gallery thumbnail generation
//	@Description	Enqueues background generation of this work's gallery thumbnails and returns immediately. Safe to call repeatedly — a job already pending/running is not duplicated, and existing thumbnails are skipped. Deliberately not permission-gated: any authenticated caller can already read the images, the work is deduplicated, and a read-only user must be able to fill the gallery.
//	@Tags			audio
//	@Param			id	path	string	true	"Audio ID"
//	@Success		202	{object}	nil	"generation started"
//	@Success		204	{object}	nil	"thumbnails already ready"
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/thumbnails [post]
func (h *AudioHandler) GenerateImageThumbnails(w http.ResponseWriter, r *http.Request) {
	audio, ok := h.loadScopedAudio(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	images, err := h.queries.GetAudioImages(r.Context(), audio.ID)
	if err != nil {
		h.logger.Error("get audio images failed", "id", audio.ID, "error", err)
		response.InternalError(w, "failed to trigger thumbnail generation")

		return
	}

	if len(images) == 0 || h.processor.AudioGalleryReady(audio.ID, len(images)) {
		response.NoContent(w)

		return
	}

	// Not gated by a permission on purpose: the images themselves are readable
	// by any authenticated user, EnqueueOnce dedupes the work, and generation
	// skips existing thumbnails - so a read-only user filling in skeletons is
	// neither extra cost nor extra access.
	if err := h.queue.EnqueueOnce(r.Context(), jobs.JobTypeAudioThumbnail,
		jobs.AudioThumbnailPayload{AudioID: audio.ID}); err != nil {
		h.logger.Error("enqueue audio thumbnail job failed", "id", audio.ID, "error", err)
		response.InternalError(w, "failed to trigger thumbnail generation")

		return
	}

	w.WriteHeader(http.StatusAccepted)
}

// StreamImageThumbnailEvents godoc
//
//	@Summary		Stream gallery thumbnail generation progress
//	@Description	Server-Sent Events. Emits a "ready" event ({"index": N}) for each image thumbnail as it becomes available — including an immediate snapshot of images already ready when the connection opens — followed by a terminal "done" event ({"done": true} on success, {"done": true, "error": "..."} if generation ended with failures, exhausted retries, or no job is running for the work). Read-only: does not trigger generation, call POST .../thumbnails for that.
//	@Tags			audio
//	@Produce		text/event-stream
//	@Param			id	path	string	true	"Audio ID"
//	@Success		200
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/thumbnails/events [get]
func (h *AudioHandler) StreamImageThumbnailEvents(w http.ResponseWriter, r *http.Request) {
	audio, ok := h.loadScopedAudio(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		response.InternalError(w, "streaming unsupported")

		return
	}

	key := image.AudioCacheKey(audio.ID)

	// Subscribe before reading the on-disk snapshot so an event published in
	// the gap between them cannot be missed; a duplicate ready is harmless.
	ch, cancel := h.broadcaster.Subscribe(key)
	defer cancel()

	images, err := h.queries.GetAudioImages(r.Context(), audio.ID)
	if err != nil {
		h.logger.Error("get audio images failed", "id", audio.ID, "error", err)
		response.InternalError(w, "failed to stream thumbnail progress")

		return
	}

	response.SSEHeaders(w)

	// A settings-stale gallery is reported unready so the client waits for the
	// regenerated thumbs instead of marking old ones ready - this stays
	// consistent with GenerateImageThumbnails.
	allReady := h.snapshotAudioThumbnails(w, audio.ID, len(images))

	flusher.Flush()

	if allReady {
		_ = response.SSEEvent(w, "done", thumbnailDoneEvent{Done: true})

		flusher.Flush()

		return
	}

	if h.endStreamWithoutPendingJob(r.Context(), w, audio.ID, len(images)) {
		flusher.Flush()

		return
	}

	ctx := r.Context()

	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-ch:
			if !ok {
				return
			}

			if event.Done {
				_ = response.SSEEvent(w, "done", thumbnailDoneEvent{Done: true, Error: event.Error})

				flusher.Flush()

				return
			}

			_ = response.SSEEvent(w, "ready", map[string]int{sseIndexKey: event.Index})

			flusher.Flush()
		}
	}
}

// snapshotAudioThumbnails emits a ready event for every thumbnail that already
// exists and reports whether that is all of them.
func (h *AudioHandler) snapshotAudioThumbnails(w http.ResponseWriter, audioID string, imageCount int) bool {
	// A work with no images has nothing to generate and no job will ever run,
	// so it is ready regardless of the version marker - same rule as
	// GenerateImageThumbnails' 204 for an empty list.
	if imageCount == 0 {
		return true
	}

	current := !h.processor.AudioGalleryStale(audioID)
	allReady := current

	for index := range imageCount {
		if current && h.processor.AudioThumbPath(audioID, index) != "" {
			_ = response.SSEEvent(w, "ready", map[string]int{sseIndexKey: index})
		} else {
			allReady = false
		}
	}

	return allReady
}

// endStreamWithoutPendingJob closes a stream whose snapshot is incomplete when
// no job is pending: nothing would publish its terminal event otherwise. The
// job that should have done it may have finished (with failures) before this
// subscription opened, or generation was never triggered. Readiness is
// rechecked first so a job that succeeded in that gap is not reported as a
// failure. Returns false while a job is still pending, meaning the caller
// should keep streaming.
func (h *AudioHandler) endStreamWithoutPendingJob(
	ctx context.Context,
	w http.ResponseWriter,
	audioID string,
	imageCount int,
) bool {
	pending, err := h.queue.HasPendingJob(ctx, jobs.JobTypeAudioThumbnail,
		jobs.AudioThumbnailPayload{AudioID: audioID})
	if err != nil {
		h.logger.Error("check pending audio thumbnail job failed", "id", audioID, "error", err)
		_ = response.SSEEvent(w, "done", thumbnailDoneEvent{
			Done:  true,
			Error: "failed to check thumbnail generation",
		})

		return true
	}

	if pending {
		return false
	}

	if h.processor.AudioGalleryReady(audioID, imageCount) {
		_ = response.SSEEvent(w, "done", thumbnailDoneEvent{Done: true})
	} else {
		_ = response.SSEEvent(w, "done", thumbnailDoneEvent{
			Done:  true,
			Error: "thumbnail generation is not running",
		})
	}

	return true
}

// GetTrack godoc
//
//	@Summary		Get one audio file of a work
//	@Description	Supports HTTP Range requests, so the browser can seek.
//	@Tags			audio
//	@Produce		audio/*
//	@Param			id		path		string	true	"Audio ID"
//	@Param			index	path		int		true	"0-based track index"
//	@Success		200		{file}		binary
//	@Success		206		{file}		binary
//	@Failure		404		{object}	response.Error
//	@Router			/api/audio/{id}/tracks/{index} [get]
func (h *AudioHandler) GetTrack(w http.ResponseWriter, r *http.Request) {
	audio, ok := h.loadScopedAudio(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	files, err := h.queries.GetAudioFiles(r.Context(), audio.ID)
	if err != nil {
		h.logger.Error("get audio files failed", "id", audio.ID, "error", err)
		response.InternalError(w, "failed to get track")

		return
	}

	index, ok := mediaIndex(w, r, len(files))
	if !ok {
		return
	}

	path, ok := audioMediaPath(w, audio.FolderPath, files[index].RelativePath)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", audioContentType(path))

	http.ServeFile(w, r, path)
}

// mediaIndex parses the index path parameter, answering 404 when it is not a
// valid position in a list of length n.
func mediaIndex(w http.ResponseWriter, r *http.Request, n int) (int, bool) {
	index, err := strconv.Atoi(chi.URLParam(r, "index"))
	if err != nil || index < 0 || index >= n {
		response.NotFound(w, "not found")
		return 0, false
	}

	return index, true
}

// audioMediaPath joins a stored relative path onto the work folder, refusing
// anything that could escape it.
func audioMediaPath(w http.ResponseWriter, folderPath, relativePath string) (string, bool) {
	if !filepath.IsLocal(relativePath) {
		response.NotFound(w, "not found")
		return "", false
	}

	return filepath.Join(folderPath, relativePath), true
}

// audioContentType maps a track extension to the type the browser needs to
// play it.
func audioContentType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		return "audio/mpeg"
	case ".m4a", ".aac":
		return "audio/mp4"
	case ".flac":
		return "audio/flac"
	case ".wav":
		return "audio/wav"
	case ".ogg", ".opus":
		return "audio/ogg"
	default:
		return "application/octet-stream"
	}
}

// mutateScopedAudio resolves the work under the caller's scope, runs mutate,
// then answers 204.
func (h *AudioHandler) mutateScopedAudio(
	w http.ResponseWriter,
	r *http.Request,
	logMsg, failMsg string,
	mutate func(id, userID string) error,
) {
	mutateScoped(w, r, h.logger, logMsg, failMsg, func(id string) bool {
		_, ok := h.loadScopedAudio(w, r, id)
		return ok
	}, mutate)
}

// AddFavorite godoc
//
//	@Summary		Favorite an audio work
//	@Tags			audio
//	@Param			id	path	string	true	"Audio ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/favorite [put]
func (h *AudioHandler) AddFavorite(w http.ResponseWriter, r *http.Request) {
	h.mutateScopedAudio(w, r, "add favorite audio failed", "failed to favorite audio",
		func(id, userID string) error {
			return h.queries.AddFavoriteAudio(r.Context(), sqlc.AddFavoriteAudioParams{
				AudioID: id,
				UserID:  userID,
			})
		})
}

// RemoveFavorite godoc
//
//	@Summary		Unfavorite an audio work
//	@Tags			audio
//	@Param			id	path	string	true	"Audio ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/favorite [delete]
func (h *AudioHandler) RemoveFavorite(w http.ResponseWriter, r *http.Request) {
	h.mutateScopedAudio(w, r, "remove favorite audio failed", "failed to unfavorite audio",
		func(id, userID string) error {
			return h.queries.RemoveFavoriteAudio(r.Context(), sqlc.RemoveFavoriteAudioParams{
				AudioID: id,
				Uid:     userID,
			})
		})
}

// AudioImageFavoriteIndicesResponse lists the current user's favorited image
// indices for one work, ascending.
type AudioImageFavoriteIndicesResponse struct {
	Indices []int32 `json:"indices"`
}

// favoriteAudioImageTarget validates the work and image index path
// parameters without checking the index against the work's current image
// count - removing a favorite whose image has since disappeared must stay
// possible. The add path checks the count itself.
func (h *AudioHandler) favoriteAudioImageTarget(
	w http.ResponseWriter,
	r *http.Request,
) (sqlc.Audio, int, bool) {
	index, err := strconv.Atoi(chi.URLParam(r, "index"))
	if err != nil || index < 0 {
		response.BadRequest(w, "invalid image index")

		return sqlc.Audio{}, 0, false
	}

	audio, ok := h.loadScopedAudio(w, r, chi.URLParam(r, "id"))
	if !ok {
		return sqlc.Audio{}, 0, false
	}

	return audio, index, true
}

// AddFavoriteImage godoc
//
//	@Summary		Favorite one gallery image of an audio work
//	@Description	Idempotent. Adding the same image twice leaves one row.
//	@Tags			audio
//	@Param			id		path	string	true	"Audio ID"
//	@Param			index	path	int		true	"Image index (0-based)"
//	@Success		204
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/images/{index}/favorite [put]
func (h *AudioHandler) AddFavoriteImage(w http.ResponseWriter, r *http.Request) {
	audio, index, ok := h.favoriteAudioImageTarget(w, r)
	if !ok {
		return
	}

	images, err := h.queries.GetAudioImages(r.Context(), audio.ID)
	if err != nil {
		h.logger.Error("get audio images failed", "id", audio.ID, "error", err)
		response.InternalError(w, "failed to favorite image")

		return
	}

	if index >= len(images) {
		response.NotFound(w, "image not found")
		return
	}

	if err := h.queries.AddFavoriteAudioImage(r.Context(), sqlc.AddFavoriteAudioImageParams{
		AudioID:    audio.ID,
		Uid:        auth.UserIDFromContext(r.Context()),
		ImageIndex: int64(index),
	}); err != nil {
		h.logger.Error("add favorite image failed", "id", audio.ID, "index", index, "error", err)
		response.InternalError(w, "failed to favorite image")

		return
	}

	response.NoContent(w)
}

// RemoveFavoriteImage godoc
//
//	@Summary		Unfavorite one gallery image of an audio work
//	@Description	Idempotent no-op if the image wasn't favorited. Works for an index the work no longer has, so stale favorites can still be cleared.
//	@Tags			audio
//	@Param			id		path	string	true	"Audio ID"
//	@Param			index	path	int		true	"Image index (0-based)"
//	@Success		204
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/images/{index}/favorite [delete]
func (h *AudioHandler) RemoveFavoriteImage(w http.ResponseWriter, r *http.Request) { //nolint:dupl // same flow as the archive page-favorite handler; the typed queries differ
	audio, index, ok := h.favoriteAudioImageTarget(w, r)
	if !ok {
		return
	}

	if err := h.queries.RemoveFavoriteAudioImage(r.Context(), sqlc.RemoveFavoriteAudioImageParams{
		AudioID:    audio.ID,
		Uid:        auth.UserIDFromContext(r.Context()),
		ImageIndex: int64(index),
	}); err != nil {
		h.logger.Error("remove favorite image failed", "id", audio.ID, "index", index, "error", err)
		response.InternalError(w, "failed to unfavorite image")

		return
	}

	response.NoContent(w)
}

// GetFavoriteImageIndices godoc
//
//	@Summary		List the current user's favorited image indices for an audio work
//	@Tags			audio
//	@Produce		json
//	@Param			id	path		string	true	"Audio ID"
//	@Success		200	{object}	AudioImageFavoriteIndicesResponse
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/favorite-images [get]
func (h *AudioHandler) GetFavoriteImageIndices(w http.ResponseWriter, r *http.Request) {
	audio, ok := h.loadScopedAudio(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	rows, err := h.queries.GetFavoriteAudioImageIndices(r.Context(),
		sqlc.GetFavoriteAudioImageIndicesParams{
			AudioID: audio.ID,
			Uid:     auth.UserIDFromContext(r.Context()),
		})
	if err != nil {
		h.logger.Error("get favorite image indices failed", "id", audio.ID, "error", err)
		response.InternalError(w, "failed to get favorite images")

		return
	}

	indices := make([]int32, len(rows))
	for i, index := range rows {
		//nolint:gosec // image_index is CHECK (image_index >= 0) and bounded by the work's image count
		indices[i] = int32(index)
	}

	response.JSON(w, http.StatusOK, AudioImageFavoriteIndicesResponse{Indices: indices})
}

// MarkStarted godoc
//
//	@Summary		Record that an audio work started playing
//	@Description	Updates the caller's last-played time without marking the work finished. Used by the player when playback actually begins; replaying a finished work keeps it finished.
//	@Tags			audio
//	@Param			id	path	string	true	"Audio ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/started [put]
func (h *AudioHandler) MarkStarted(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	audio, ok := h.loadScopedAudio(w, r, id)
	if !ok {
		return
	}

	userID := auth.UserIDFromContext(r.Context())

	if err := h.queries.MarkAudioStarted(r.Context(), sqlc.MarkAudioStartedParams{
		AudioID: id,
		UserID:  userID,
	}); err != nil {
		h.logger.Error("mark audio started failed", "id", id, "error", err)
		response.InternalError(w, "failed to record playback start")

		return
	}

	h.activity.Record(r.Context(), activity.SeverityInfo, activity.EventAudioListened,
		fmt.Sprintf("Started listening to audio work %q", audio.Title))

	response.NoContent(w)
}

// MarkPlayed godoc
//
//	@Summary		Mark an audio work as finished
//	@Tags			audio
//	@Param			id	path	string	true	"Audio ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/played [put]
func (h *AudioHandler) MarkPlayed(w http.ResponseWriter, r *http.Request) {
	h.mutateScopedAudio(w, r, "mark audio played failed", "failed to mark audio as played",
		func(id, userID string) error {
			return h.queries.MarkAudioPlayed(r.Context(), sqlc.MarkAudioPlayedParams{
				AudioID: id,
				UserID:  userID,
			})
		})
}

// MarkUnplayed godoc
//
//	@Summary		Mark an audio work as unplayed
//	@Tags			audio
//	@Param			id	path	string	true	"Audio ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/played [delete]
func (h *AudioHandler) MarkUnplayed(w http.ResponseWriter, r *http.Request) {
	h.mutateScopedAudio(w, r, "mark audio unplayed failed", "failed to mark audio as unplayed",
		func(id, userID string) error {
			return h.queries.MarkAudioUnplayed(r.Context(), sqlc.MarkAudioUnplayedParams{
				AudioID: id,
				Uid:     userID,
			})
		})
}

// SetRating godoc
//
//	@Summary		Rate an audio work
//	@Tags			audio
//	@Accept			json
//	@Param			id		path	string				true	"Audio ID"
//	@Param			body	body	SetRatingRequest	true	"Rating (1-5)"
//	@Success		204
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/rating [put]
func (h *AudioHandler) SetRating(w http.ResponseWriter, r *http.Request) {
	var body SetRatingRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.BadRequest(w, "invalid request body")
		return
	}

	if body.Rating < 1 || body.Rating > 5 {
		response.BadRequest(w, "rating must be between 1 and 5")
		return
	}

	id := chi.URLParam(r, "id")
	userID := auth.UserIDFromContext(r.Context())

	if _, ok := h.loadScopedAudio(w, r, id); !ok {
		return
	}

	if _, err := h.queries.UpsertAudioRating(r.Context(), sqlc.UpsertAudioRatingParams{
		AudioID: id,
		UserID:  userID,
		Rating:  int64(body.Rating),
	}); err != nil {
		h.logger.Error("upsert audio rating failed", "id", id, "error", err)
		response.InternalError(w, "failed to rate audio")

		return
	}

	response.NoContent(w)
}

// RemoveRating godoc
//
//	@Summary		Clear an audio work's rating
//	@Tags			audio
//	@Param			id	path	string	true	"Audio ID"
//	@Success		204
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/rating [delete]
func (h *AudioHandler) RemoveRating(w http.ResponseWriter, r *http.Request) {
	h.mutateScopedAudio(w, r, "remove audio rating failed", "failed to clear rating",
		func(id, userID string) error {
			return h.queries.RemoveAudioRating(r.Context(), sqlc.RemoveAudioRatingParams{
				AudioID: id,
				Uid:     userID,
			})
		})
}
