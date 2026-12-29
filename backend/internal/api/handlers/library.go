package handlers

import (
	"Shoka/internal/activity"
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/image"
	"Shoka/internal/jobs"
	"Shoka/internal/library"
	"Shoka/internal/metadata"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"
)

// libraryTypeAudio is the library type whose works are voice/audio folders.
const libraryTypeAudio = "audio"

// libraryTypeImageset is the library type whose works are image-set galleries.
const libraryTypeImageset = "imageset"

// defaultLibrarySources seeds a newly created library's per-library
// metadata source settings with the same defaults the app previously used
// as global config.
var defaultLibrarySources = []struct {
	Name    string
	Enabled bool
}{
	{"comicinfo", true},
	{"nhentai-meta", true},
	{"filename", true},
	{"e-hentai", false},
	{"nhentai", false},
	{"dlsite", false},
}

// LibraryHandler manages library CRUD, scans, covers, and per-library
// metadata source settings.
type LibraryHandler struct {
	queries   *sqlc.Queries
	db        *sql.DB
	queue     *jobs.Queue
	manager   *library.Manager
	processor *image.Processor
	pipeline  *metadata.Pipeline
	logger    *slog.Logger
	activity  *activity.Recorder
}

// NewLibraryHandler returns a LibraryHandler backed by queries, the job
// queue, the library manager, the image processor that owns the per-archive
// cache directories, and the metadata pipeline that owns source ordering.
func NewLibraryHandler(queries *sqlc.Queries, db *sql.DB, queue *jobs.Queue, manager *library.Manager, processor *image.Processor, pipeline *metadata.Pipeline, log *slog.Logger, recorder *activity.Recorder) *LibraryHandler {
	return &LibraryHandler{
		queries:   queries,
		db:        db,
		queue:     queue,
		manager:   manager,
		processor: processor,
		pipeline:  pipeline,
		logger:    log.With("handler", "library"),
		activity:  recorder,
	}
}

// LibraryResponse is the library payload returned by the library endpoints.
type LibraryResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	Type string `json:"type"`
	// 0 means periodic scanning is off.
	ScanIntervalMinutes int64 `json:"scan_interval_minutes"`
	WatchEnabled        bool  `json:"watch_enabled"`
	// Audio-only: folder path each work opens on ("/"-separated, any depth).
	// Empty means no preference: the first folder whose name contains SEあり
	// and has tracks, else the first folder with tracks (or the work root).
	DefaultAudioFolder string `json:"default_audio_folder"`
	// Omitted when the library has never been scanned.
	LastScannedAt string `json:"last_scanned_at,omitempty"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

func toLibraryResponse(lib sqlc.Library) LibraryResponse {
	resp := LibraryResponse{
		ID:                  lib.ID,
		Name:                lib.Name,
		Path:                lib.Path,
		Type:                lib.Type,
		ScanIntervalMinutes: lib.ScanIntervalMinutes,
		WatchEnabled:        lib.WatchEnabled != 0,
		DefaultAudioFolder:  lib.DefaultAudioFolder,
		CreatedAt:           lib.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		UpdatedAt:           lib.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}

	if lib.LastScannedAt != nil {
		resp.LastScannedAt = lib.LastScannedAt.Format("2006-01-02T15:04:05Z07:00")
	}

	return resp
}

// GetLibraries godoc
//
//	@Summary		List libraries
//	@Tags			libraries
//	@Produce		json
//	@Success		200	{array}		LibraryResponse
//	@Failure		500	{object}	response.Error
//	@Router			/api/libraries [get]
func (h *LibraryHandler) GetLibraries(w http.ResponseWriter, r *http.Request) {
	libs, err := h.queries.ListLibraries(r.Context())
	if err != nil {
		h.logger.Error("list libraries failed", "error", err)
		response.InternalError(w, "failed to list libraries")

		return
	}

	scope := auth.LibraryScopeFromContext(r.Context())

	items := make([]LibraryResponse, 0, len(libs))
	for _, lib := range libs {
		if !scope.Allows(lib.ID) {
			continue
		}

		items = append(items, toLibraryResponse(lib))
	}

	response.JSON(w, http.StatusOK, items)
}

// LibraryTypeResponse describes a library type and whether a scanner
// currently supports it.
type LibraryTypeResponse struct {
	Type      string `json:"type"`
	Supported bool   `json:"supported"`
}

// GetLibraryTypes godoc
//
//	@Summary		List library types
//	@Description	Returns every library type known to the schema and whether it's currently supported (has a working scanner). Unsupported types are reserved for future use and are rejected by library creation.
//	@Tags			libraries
//	@Produce		json
//	@Success		200	{array}		LibraryTypeResponse
//	@Router			/api/libraries/types [get]
func (h *LibraryHandler) GetLibraryTypes(w http.ResponseWriter, _ *http.Request) {
	items := make([]LibraryTypeResponse, 0, len(library.AllLibraryTypes))
	for _, t := range library.AllLibraryTypes {
		items = append(items, LibraryTypeResponse{
			Type:      t,
			Supported: h.manager.SupportsType(t),
		})
	}

	response.JSON(w, http.StatusOK, items)
}

// CreateLibraryRequest is the JSON body accepted by CreateLibrary.
type CreateLibraryRequest struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Type string `json:"type"`
}

// CreateLibrary godoc
//
//	@Summary		Create a library
//	@Tags			admin
//	@Accept			json
//	@Param			body	body	CreateLibraryRequest	true	"Library to create"
//	@Success		201	{object}	LibraryResponse
//	@Failure		403	{object}	response.Error
//	@Failure		400	{object}	response.Error
//	@Failure		409	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/admin/libraries [post]
func (h *LibraryHandler) CreateLibrary(w http.ResponseWriter, r *http.Request) {
	body, ok := h.decodeCreateLibraryRequest(w, r)
	if !ok {
		return
	}

	absPath, ok := resolveLibraryPath(w, body.libraryPath)
	if !ok {
		return
	}

	if !h.checkLibraryOverlap(w, r, absPath) {
		return
	}

	lib, ok := h.insertLibrary(w, r, body, absPath)
	if !ok {
		return
	}

	h.seedDefaultLibrarySources(r.Context(), lib.ID, lib.Type)

	h.manager.OnLibraryChanged(lib)

	if err := h.queue.EnqueueOnce(r.Context(), jobs.JobTypeScan, jobs.ScanPayload{LibraryID: lib.ID}); err != nil {
		h.logger.Error("enqueue initial scan failed", "library_id", lib.ID, "error", err)
	}

	h.activity.Record(r.Context(), activity.SeverityInfo, activity.EventLibraryCreated,
		fmt.Sprintf("Created library %q", lib.Name))

	response.JSON(w, http.StatusCreated, toLibraryResponse(lib))
}

// Floor for a non-zero interval, so a hand-rolled request can't schedule a
// full library scan every minute.
const minScanIntervalMinutes = 15

// UpdateLibraryRequest is a partial update: omitted fields are unchanged.
// Pointers so saving the name alone can't reset the scan schedule to its
// zero value — same convention as UpdateLibrarySourceRequest.
type UpdateLibraryRequest struct {
	Name *string `json:"name"`
	// 0 disables periodic scanning; anything else must be >= 15.
	ScanIntervalMinutes *int64 `json:"scan_interval_minutes"`
	WatchEnabled        *bool  `json:"watch_enabled"`
	// Audio libraries only: the track folder works open on, relative to the
	// work root (e.g. "01_WAV/SEあり"). Empty clears the preference.
	DefaultAudioFolder *string `json:"default_audio_folder"`
}

// parseDefaultAudioFolder resolves the optional update field against the
// stored value. The value is a folder path relative to a work's root, since
// versions are often nested (01_WAV/SEあり); absolute paths and parent
// references are rejected so it can only ever name a folder inside a work.
func parseDefaultAudioFolder(w http.ResponseWriter, raw *string, current sqlc.Library) (string, bool) {
	if raw == nil {
		return current.DefaultAudioFolder, true
	}

	folder := strings.TrimSpace(*raw)
	if current.Type != libraryTypeAudio && folder != "" {
		response.BadRequest(w, "default_audio_folder is only valid for audio libraries")

		return "", false
	}

	if !validWorkFolder(folder) {
		response.BadRequest(w, "default_audio_folder must be a relative folder path")

		return "", false
	}

	return folder, true
}

// validWorkFolder reports whether raw is a clean, relative folder path: empty
// (the work root), or "/"-separated segments that are not empty, ".", ".." or
// absolute. Backslashes are rejected rather than normalized so a stored value
// always matches the "/"-separated folder paths the API returns.
func validWorkFolder(raw string) bool {
	if raw == "" {
		return true
	}

	if strings.Contains(raw, `\`) || path.IsAbs(raw) || path.Clean(raw) != raw {
		return false
	}

	for segment := range strings.SplitSeq(raw, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}

	return true
}

// UpdateLibrary godoc
//
//	@Summary		Update a library's name and scan settings
//	@Description	Partial update — omitted fields are left unchanged. The library's path and type are immutable after creation. Set scan_interval_minutes to 0 to disable periodic scanning, or to at least 15 to enable it. default_audio_folder names the track folder audio works open on, relative to the work root (e.g. 01_WAV/SEあり); empty clears it.
//	@Tags			admin
//	@Accept			json
//	@Param			id		path		string					true	"Library ID"
//	@Param			body	body	UpdateLibraryRequest	true	"Fields to update"
//	@Success		200	{object}	LibraryResponse
//	@Failure		403	{object}	response.Error
//	@Failure		400	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/admin/libraries/{id} [patch]
func (h *LibraryHandler) UpdateLibrary(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	current, err := h.queries.GetLibraryByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.NotFound(w, "library not found")
			return
		}

		h.logger.Error("get library failed", "id", id, "error", err)
		response.InternalError(w, "failed to get library")

		return
	}

	var body UpdateLibraryRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.BadRequest(w, "invalid request body")
		return
	}

	name := current.Name
	if body.Name != nil {
		name = strings.TrimSpace(*body.Name)
		if name == "" {
			response.BadRequest(w, "name cannot be empty")
			return
		}
	}

	scanInterval := current.ScanIntervalMinutes
	if body.ScanIntervalMinutes != nil {
		scanInterval = *body.ScanIntervalMinutes
		if scanInterval < 0 {
			response.BadRequest(w, "scan_interval_minutes cannot be negative")
			return
		}

		if scanInterval > 0 && scanInterval < minScanIntervalMinutes {
			response.BadRequest(w, fmt.Sprintf("scan_interval_minutes must be 0 (disabled) or at least %d", minScanIntervalMinutes))
			return
		}
	}

	watchEnabled := current.WatchEnabled
	if body.WatchEnabled != nil {
		watchEnabled = boolToInt(*body.WatchEnabled)
	}

	defaultAudioFolder, ok := parseDefaultAudioFolder(w, body.DefaultAudioFolder, current)
	if !ok {
		return
	}

	updated, err := h.queries.UpdateLibrary(r.Context(), sqlc.UpdateLibraryParams{
		ID:                  id,
		Name:                name,
		ScanIntervalMinutes: scanInterval,
		WatchEnabled:        watchEnabled,
		DefaultAudioFolder:  defaultAudioFolder,
	})
	if err != nil {
		h.logger.Error("update library failed", "id", id, "error", err)
		response.InternalError(w, "failed to update library")

		return
	}

	h.manager.OnLibraryChanged(updated)

	h.activity.Record(r.Context(), activity.SeverityInfo, activity.EventLibraryUpdated,
		fmt.Sprintf("Updated library %q", updated.Name))

	response.JSON(w, http.StatusOK, toLibraryResponse(updated))
}

// DeleteLibrary godoc
//
//	@Summary		Delete a library
//	@Description	Cascade-deletes every archive, image set, and audio work, and cached data belonging to this library. Does not touch files on disk.
//	@Tags			admin
//	@Param			id	path	string	true	"Library ID"
//	@Success		204
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/admin/libraries/{id} [delete]
func (h *LibraryHandler) DeleteLibrary(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	lib, err := h.queries.GetLibraryByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.NotFound(w, "library not found")
			return
		}

		h.logger.Error("get library failed", "id", id, "error", err)
		response.InternalError(w, "failed to get library")

		return
	}

	archiveIDs, imagesetIDs, audioIDs, err := database.DeleteLibrary(r.Context(), h.queries, h.db, id)
	if err != nil {
		h.logger.Error("delete library failed", "id", id, "error", err)
		response.InternalError(w, "failed to delete library")

		return
	}

	// After the commit, so a failed delete evicts nothing.
	for _, archiveID := range archiveIDs {
		if err := h.processor.EvictAll(archiveID); err != nil {
			h.logger.Warn("evict archive cache failed", "id", archiveID, "error", err)
		}
	}

	for _, imagesetID := range imagesetIDs {
		if err := h.processor.EvictAll(image.ImagesetCacheKey(imagesetID)); err != nil {
			h.logger.Warn("evict imageset cache failed", "id", imagesetID, "error", err)
		}
	}

	for _, audioID := range audioIDs {
		if err := h.processor.EvictAll(image.AudioCacheKey(audioID)); err != nil {
			h.logger.Warn("evict audio cache failed", "id", audioID, "error", err)
		}
	}

	h.manager.OnLibraryDeleted(id)

	h.activity.Record(r.Context(), activity.SeverityWarning, activity.EventLibraryDeleted,
		fmt.Sprintf("Deleted library %q", lib.Name))

	response.NoContent(w)
}

// ScanLibrary godoc
//
//	@Summary		Trigger a scan of a single library
//	@Tags			admin
//	@Param			id	path	string	true	"Library ID"
//	@Success		204
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/admin/libraries/{id}/scan [post]
func (h *LibraryHandler) ScanLibrary(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	if _, err := h.queries.GetLibraryByID(r.Context(), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.NotFound(w, "library not found")
			return
		}

		h.logger.Error("get library failed", "id", id, "error", err)
		response.InternalError(w, "failed to get library")

		return
	}

	if err := h.queue.EnqueueOnce(r.Context(), jobs.JobTypeScan, jobs.ScanPayload{LibraryID: id}); err != nil {
		h.logger.Error("enqueue scan failed", "id", id, "error", err)
		response.InternalError(w, "failed to enqueue scan")

		return
	}

	response.NoContent(w)
}

// ScanAllLibraries godoc
//
//	@Summary		Trigger a scan of every library
//	@Description	Enqueues one scan job per library, skipping types no scanner supports. Safe to repeat - a library whose scan is already pending or running is skipped.
//	@Tags			admin
//	@Success		204
//	@Failure		403	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/admin/libraries/scan [post]
func (h *LibraryHandler) ScanAllLibraries(w http.ResponseWriter, r *http.Request) {
	if err := h.manager.EnqueueAllLibraryScans(r.Context()); err != nil {
		h.logger.Error("enqueue all scans failed", "error", err)
		response.InternalError(w, "failed to enqueue scans")

		return
	}

	response.NoContent(w)
}

// GenerateLibraryCovers godoc
//
//	@Summary		Enqueue cover generation for one library's items
//	@Description	Library-scoped counterpart to /api/admin/covers, which does the same for every library at once. Archives and image sets are supported.
//	@Tags			admin
//	@Param			id	path	string	true	"Library ID"
//	@Success		204
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/admin/libraries/{id}/covers [post]
func (h *LibraryHandler) GenerateLibraryCovers(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	lib, err := h.queries.GetLibraryByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.NotFound(w, "library not found")
			return
		}

		h.logger.Error("get library failed", "id", id, "error", err)
		response.InternalError(w, "failed to get library")

		return
	}

	if lib.Type == libraryTypeImageset {
		h.generateImagesetLibraryCovers(w, r, id)

		return
	}

	archives, err := h.queries.GetArchiveFilePathsByLibrary(r.Context(), id)
	if err != nil {
		h.logger.Error("get library archives failed", "id", id, "error", err)
		response.InternalError(w, "failed to get archives")

		return
	}

	enqueued := 0

	for _, a := range archives {
		if err := h.queue.Enqueue(r.Context(), jobs.JobTypeCover, jobs.CoverPayload{
			ArchiveID: a.ID,
			FilePath:  a.FilePath,
			PageIndex: int(a.CoverPage),
		}); err != nil {
			h.logger.Error("enqueue cover job failed", "archive_id", a.ID, "error", err)
			continue
		}

		enqueued++
	}

	h.activity.Record(r.Context(), activity.SeverityInfo, activity.EventMaintenanceCovers,
		fmt.Sprintf("Queued cover generation for %d archives", enqueued))

	response.NoContent(w)
}

func (h *LibraryHandler) generateImagesetLibraryCovers(w http.ResponseWriter, r *http.Request, id string) {
	imagesets, err := h.queries.GetImagesetFilePathsByLibrary(r.Context(), id)
	if err != nil {
		h.logger.Error("get library image sets failed", "id", id, "error", err)
		response.InternalError(w, "failed to get image sets")

		return
	}

	enqueued := 0

	for _, imageset := range imagesets {
		if err := h.queue.Enqueue(r.Context(), jobs.JobTypeImagesetCover, jobs.ImagesetCoverPayload{
			ImagesetID: imageset.ID,
			FilePath:   imageset.FilePath,
			PageIndex:  int(imageset.CoverPage),
		}); err != nil {
			h.logger.Error("enqueue imageset cover job failed", "imageset_id", imageset.ID, "error", err)
			continue
		}

		enqueued++
	}

	h.activity.Record(r.Context(), activity.SeverityInfo, activity.EventMaintenanceCovers,
		fmt.Sprintf("Queued cover generation for %d image sets", enqueued))

	response.NoContent(w)
}

// LibrarySourceResponse is a library's per-source metadata settings.
type LibrarySourceResponse struct {
	Source            string   `json:"source"`
	Enabled           bool     `json:"enabled"`
	Cookies           string   `json:"cookies,omitempty"`
	APIKey            string   `json:"api_key,omitempty"`
	MagazineBlocklist []string `json:"magazine_blocklist"`
	MiscBlocklist     []string `json:"misc_blocklist"`
	Locale            string   `json:"locale"`
	// Raw stored order value; null when the library has never been reordered.
	// Deliberately present as a key (no omitempty) so clients can tell a
	// missing value from an order of 0.
	Priority *int64 `json:"priority"`
}

// GetLibrarySources godoc
//
//	@Summary		Get a library's per-library metadata source settings
//	@Tags			admin
//	@Produce		json
//	@Param			id	path		string	true	"Library ID"
//	@Success		200	{array}		LibrarySourceResponse
//	@Failure		403	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/admin/libraries/{id}/sources [get]
func (h *LibraryHandler) GetLibrarySources(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	rows, err := h.queries.GetLibrarySources(r.Context(), id)
	if err != nil {
		h.logger.Error("get library sources failed", "id", id, "error", err)
		response.InternalError(w, "failed to get library sources")

		return
	}

	items := make([]LibrarySourceResponse, len(rows))
	for i, row := range rows {
		items[i] = librarySourceResponse(row)
	}

	// The admin UI renders rows in this order; the backend owns the ordering
	// rule so the list matches the pipeline's effective run order.
	positions := make(map[string]int)
	for i, name := range h.pipeline.OrderedSourceNames(r.Context(), id) {
		positions[name] = i
	}

	sort.SliceStable(items, func(i, j int) bool {
		left, leftKnown := positions[items[i].Source]
		right, rightKnown := positions[items[j].Source]

		switch {
		case leftKnown && rightKnown:
			return left < right
		case leftKnown != rightKnown:
			return leftKnown
		default:
			// Defensive: a stored row for a source the pipeline no longer
			// registers. Keep those deterministic at the end.
			return items[i].Source < items[j].Source
		}
	})

	response.JSON(w, http.StatusOK, items)
}

// UpdateLibrarySourceRequest is a partial update: omitted fields are left
// unchanged. Enabled/Cookies/APIKey use pointers so, e.g., toggling
// "enabled" alone (the settings dialog never opened) doesn't wipe a
// previously-saved API key — send an explicit value (empty string clears
// cookies/api_key) to change it. For the blocklists, omit the key to leave
// it unchanged, send an empty array to clear it, or send a full list to
// replace it. Locale, when present, must be one DLsite accepts; omit it to
// leave the configured locale unchanged.
type UpdateLibrarySourceRequest struct {
	Enabled           *bool    `json:"enabled"`
	Cookies           *string  `json:"cookies"`
	APIKey            *string  `json:"api_key"`
	MagazineBlocklist []string `json:"magazine_blocklist"`
	MiscBlocklist     []string `json:"misc_blocklist"`
	Locale            *string  `json:"locale"`
}

// UpdateLibrarySource godoc
//
//	@Summary		Configure a metadata source for a single library
//	@Tags			admin
//	@Accept			json
//	@Param			id		path		string						true	"Library ID"
//	@Param			source	path		string						true	"Source name (e.g. nhentai, e-hentai, comicinfo, nhentai-meta, filename)"
//	@Param			body	body	UpdateLibrarySourceRequest	true	"Source settings"
//	@Success		200	{object}	LibrarySourceResponse
//	@Failure		403	{object}	response.Error
//	@Failure		400	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/admin/libraries/{id}/sources/{source} [patch]
func (h *LibraryHandler) UpdateLibrarySource(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	source := chi.URLParam(r, "source")

	var body UpdateLibrarySourceRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.BadRequest(w, "invalid request body")
		return
	}

	if body.Locale != nil {
		locale := strings.TrimSpace(*body.Locale)
		if !metadata.ValidDLsiteLocale(locale) {
			response.BadRequest(w, "invalid locale")
			return
		}

		body.Locale = &locale
	}

	existing, err := h.queries.GetLibrarySource(r.Context(), sqlc.GetLibrarySourceParams{
		LibraryID: id,
		Source:    source,
	})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		h.logger.Error("get library source failed", "id", id, "source", source, "error", err)
		response.InternalError(w, "failed to update library source")

		return
	}

	locale := existing.Locale
	if locale == "" {
		locale = metadata.DLsiteDefaultLocale
	}

	params := sqlc.UpsertLibrarySourceParams{
		LibraryID:         id,
		Source:            source,
		Enabled:           existing.Enabled,
		Cookies:           existing.Cookies,
		ApiKey:            existing.ApiKey,
		MagazineBlocklist: orEmptyJSONList(existing.MagazineBlocklist),
		MiscBlocklist:     orEmptyJSONList(existing.MiscBlocklist),
		Locale:            locale,
	}

	applyLibrarySourceUpdate(&params, body)

	row, err := h.queries.UpsertLibrarySource(r.Context(), params)
	if err != nil {
		h.logger.Error("update library source failed", "id", id, "source", source, "error", err)
		response.InternalError(w, "failed to update library source")

		return
	}

	libraryName := id
	if lib, err := h.queries.GetLibraryByID(r.Context(), id); err == nil {
		libraryName = lib.Name
	}

	h.activity.Record(r.Context(), activity.SeverityInfo, activity.EventLibraryUpdated,
		fmt.Sprintf("Updated source settings for library %q", libraryName))

	response.JSON(w, http.StatusOK, librarySourceResponse(row))
}

func boolToInt(b bool) int64 {
	if b {
		return 1
	}

	return 0
}

func unmarshalStringSlice(raw string) []string {
	if raw == "" {
		return []string{}
	}

	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []string{}
	}

	return out
}

// findOverlappingLibrary returns the first existing library whose path is
// an ancestor of, equal to, or a descendant of candidatePath.
func findOverlappingLibrary(libs []sqlc.Library, candidatePath string) (sqlc.Library, bool) {
	for _, lib := range libs {
		if isSubPath(lib.Path, candidatePath) || isSubPath(candidatePath, lib.Path) {
			return lib, true
		}
	}

	return sqlc.Library{}, false
}

// isSubPath reports whether child is equal to, or nested inside, parent.
func isSubPath(parent, child string) bool {
	parent = filepath.Clean(parent)
	child = filepath.Clean(child)

	if parent == child {
		return true
	}

	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}

	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
