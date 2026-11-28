package handlers

import (
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/metadata"
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
)

// AudioMetadataPreview is the read-only view of a DLsite product used to
// prefill the Edit audio sheet after a manual search.
type AudioMetadataPreview struct {
	ProductID   string   `json:"product_id"`
	Title       string   `json:"title"`
	ReleaseDate *string  `json:"release_date"`
	Circle      *string  `json:"circle"`
	Tags        []string `json:"tags"`
	VoiceActors []string `json:"voice_actors"`
	CoverURL    *string  `json:"cover_url"`
	StoreURL    *string  `json:"store_url"`
}

// FetchDLsiteMetadata godoc
//
//	@Summary		Fetch and apply DLsite metadata to an audio work
//	@Description	Resolves the work by its RJ/VJ/BJ product code, or searches DLsite by title when the work has no code, then applies the best match. A DLsite cover is imported when available.
//	@Tags			audio
//	@Produce		json
//	@Param			id	path		string	true	"Audio ID"
//	@Success		200	{object}	AudioResponse
//	@Failure		400	{object}	response.Error
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/metadata/dlsite [post]
func (h *AudioHandler) FetchDLsiteMetadata(w http.ResponseWriter, r *http.Request) {
	audio, ok := h.loadScopedAudio(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	input := audioMetadataInput(audio)

	result, err := h.resolveDLsiteResult(r.Context(), input, audio)
	if err != nil {
		h.writeAudioMetadataError(w, err, "fetch DLsite metadata failed", audio.ID)
		return
	}

	if result == nil {
		response.NotFound(w, "no DLsite match for this work")
		return
	}

	if err := metadata.ApplyAudioProduct(r.Context(), h.queries, h.db, h.processor, audio, result, metadata.AudioApplyOverwrite, h.logger); err != nil {
		h.logger.Error("apply DLsite metadata failed", "id", audio.ID, "error", err)
		response.InternalError(w, "failed to apply DLsite metadata")

		return
	}

	updated, err := h.queries.GetAudioByID(r.Context(), audio.ID)
	if err != nil {
		h.logger.Error("reload audio failed", "id", audio.ID, "error", err)
		response.InternalError(w, "failed to apply DLsite metadata")

		return
	}

	resp, err := h.audioResponseFor(r.Context(), updated, auth.UserIDFromContext(r.Context()))
	if err != nil {
		h.logger.Error("build audio response failed", "id", audio.ID, "error", err)
		response.InternalError(w, "failed to apply DLsite metadata")

		return
	}

	response.JSON(w, http.StatusOK, resp)
}

// SearchDLsiteMetadata godoc
//
//	@Summary		Search DLsite audio works
//	@Description	Returns lightweight candidates for manual selection. A query containing an RJ/VJ/BJ code resolves that product directly.
//	@Tags			audio
//	@Produce		json
//	@Param			id	path		string	true	"Audio ID"
//	@Param			q	query		string	false	"Search query (defaults to the work's title)"
//	@Success		200	{array}		metadata.SearchResult
//	@Failure		400	{object}	response.Error
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/audio/{id}/metadata/dlsite/search [get]
func (h *AudioHandler) SearchDLsiteMetadata(w http.ResponseWriter, r *http.Request) {
	audio, ok := h.loadScopedAudio(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		query = audio.Title
	}

	if strings.TrimSpace(query) == "" {
		response.BadRequest(w, "a search query is required")
		return
	}

	input := audioMetadataInput(audio)
	input.Title = query

	results, err := h.pipeline.SearchWithSource(r.Context(), "dlsite", input)
	if err != nil {
		h.writeAudioMetadataError(w, err, "search DLsite metadata failed", audio.ID)
		return
	}

	if results == nil {
		results = []*metadata.SearchResult{}
	}

	response.JSON(w, http.StatusOK, results)
}

// PreviewDLsiteProduct godoc
//
//	@Summary		Preview one DLsite product
//	@Description	Returns the fields needed to prefill the Edit audio sheet without applying anything.
//	@Tags			audio
//	@Produce		json
//	@Param			id			path		string	true	"Audio ID"
//	@Param			product_id	path		string	true	"DLsite product code (RJ/VJ/BJ + digits)"
//	@Success		200			{object}	AudioMetadataPreview
//	@Failure		400			{object}	response.Error
//	@Failure		403			{object}	response.Error
//	@Failure		404			{object}	response.Error
//	@Failure		500			{object}	response.Error
//	@Router			/api/audio/{id}/metadata/dlsite/{product_id} [post]
func (h *AudioHandler) PreviewDLsiteProduct(w http.ResponseWriter, r *http.Request) {
	audio, ok := h.loadScopedAudio(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}

	productID := chi.URLParam(r, "product_id")

	code, valid := metadata.ExtractDLsiteCode(productID)
	if !valid || !strings.EqualFold(code, productID) {
		response.BadRequest(w, "invalid DLsite product code")
		return
	}

	result, err := h.pipeline.FetchFromSourceByID(r.Context(), "dlsite", audioMetadataInput(audio), code)
	if err != nil {
		h.writeAudioMetadataError(w, err, "preview DLsite product failed", audio.ID)
		return
	}

	if result == nil {
		response.NotFound(w, "DLsite product not found")
		return
	}

	preview := AudioMetadataPreview{
		ProductID:   code,
		Tags:        result.Tags,
		VoiceActors: result.VoiceActors,
	}

	if preview.Tags == nil {
		preview.Tags = []string{}
	}

	if preview.VoiceActors == nil {
		preview.VoiceActors = []string{}
	}

	if result.Title != nil {
		preview.Title = *result.Title
	}

	if result.ReleaseDate != nil {
		date := result.ReleaseDate.Format("2006-01-02")
		preview.ReleaseDate = &date
	}

	if len(result.Circles) > 0 {
		circle := result.Circles[0]
		preview.Circle = &circle
	}

	preview.CoverURL = result.CoverURL

	if storeURL := metadata.DLsiteStoreURL(result); storeURL != "" {
		preview.StoreURL = &storeURL
	}

	response.JSON(w, http.StatusOK, preview)
}

// resolveDLsiteResult uses a product code when the work has one, otherwise
// searches by title and takes the source's best match. A nil result means no
// match, not an error.
func (h *AudioHandler) resolveDLsiteResult(
	ctx context.Context,
	input metadata.Input,
	audio sqlc.Audio,
) (*metadata.Result, error) {
	if code := audioDlsiteID(audio); code != "" {
		return h.pipeline.FetchFromSourceByID(ctx, "dlsite", input, code)
	}

	results, err := h.pipeline.SearchWithSource(ctx, "dlsite", input)
	if err != nil {
		return nil, err
	}

	if len(results) == 0 {
		return nil, nil
	}

	return h.pipeline.FetchFromSourceByID(ctx, "dlsite", input, results[0].ID)
}

// audioDlsiteID returns the work's product code. The work folder is the
// canonical source; a title containing a code covers renamed folders.
func audioDlsiteID(audio sqlc.Audio) string {
	if code, ok := metadata.ExtractDLsiteCode(filepath.Base(audio.FolderPath)); ok {
		return code
	}

	if code, ok := metadata.ExtractDLsiteCode(audio.Title); ok {
		return code
	}

	return ""
}

// audioDlsiteURL returns the stored product page, or the known maniax page
// for an RJ work that predates the stored URL. Other prefixes need the site
// the API named, so they stay unlinked until a fetch stores it.
func audioDlsiteURL(audio sqlc.Audio) string {
	if raw := strings.TrimSpace(audio.DlsiteUrl); raw != "" {
		if storeURL, ok := metadata.NormalizeDLsiteStoreURL(raw); ok {
			return storeURL
		}
	}

	id := audioDlsiteID(audio)
	if strings.HasPrefix(id, "RJ") {
		return "https://www.dlsite.com/maniax/work/=/product_id/" + id + ".html"
	}

	return ""
}

func audioMetadataInput(audio sqlc.Audio) metadata.Input {
	return metadata.Input{
		LibraryID: audio.LibraryID,
		FilePath:  audio.FolderPath,
		Title:     audio.Title,
	}
}

func (h *AudioHandler) writeAudioMetadataError(w http.ResponseWriter, err error, logMsg, audioID string) {
	switch {
	case errors.Is(err, metadata.ErrDisabledSource):
		response.Forbidden(w, err.Error())
	case errors.Is(err, metadata.ErrUnknownSource), errors.Is(err, metadata.ErrDLsiteNotFound):
		response.NotFound(w, err.Error())
	default:
		h.logger.Error(logMsg, "id", audioID, "error", err)
		response.InternalError(w, "DLsite request failed")
	}
}
