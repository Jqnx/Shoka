package metadata

import (
	"Shoka/internal/database/sqlc"
	"Shoka/internal/image"
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"
)

// AudioApplyMode controls which existing audio metadata a DLsite product may
// replace.
type AudioApplyMode int

const (
	// AudioApplyOverwrite is a manual fetch: the product wins for every field
	// it provides.
	AudioApplyOverwrite AudioApplyMode = iota
	// AudioApplyFillMissing is the scan-time path: it keeps manual titles,
	// dates and circles, unions the list fields, and only imports a cover
	// when the work has neither a local image nor an imported one.
	AudioApplyFillMissing
)

// audioSnapshot is the work's current metadata, already normalized by the
// relation queries. TitleNeedsFill is computed from the work row before the
// merge so buildAudioResult stays pure.
type audioSnapshot struct {
	Title          string
	TitleNeedsFill bool
	ReleaseDate    *time.Time
	Language       *string
	Artists        []string
	Tags           []string
	Circles        []string
	VoiceActors    []string
}

// ApplyAudioProduct merges a source result into an audio work using mode, and
// renders a DLsite cover when the mode permits it. A cover failure never
// undoes the metadata write; it is logged and the previous cover stays.
func ApplyAudioProduct(
	ctx context.Context,
	queries *sqlc.Queries,
	db *sql.DB,
	processor *image.Processor,
	audio sqlc.Audio,
	result *Result,
	mode AudioApplyMode,
	log *slog.Logger,
) error {
	if result == nil {
		return fmt.Errorf("apply dlsite metadata: nil result for audio %s", audio.ID)
	}

	current, images, err := loadAudioSnapshot(ctx, queries, audio)
	if err != nil {
		return err
	}

	merged := buildAudioResult(current, result, mode)
	cover := downloadProductCover(ctx, audio, images, result, mode, log)

	if err := ApplyAudioMetadata(ctx, queries, db, audio.ID, &merged); err != nil {
		return err
	}

	if storeURL := DLsiteStoreURL(result); storeURL != "" {
		if err := queries.SetAudioDlsiteURL(ctx, sqlc.SetAudioDlsiteURLParams{
			DlsiteUrl: storeURL,
			ID:        audio.ID,
		}); err != nil {
			log.Warn("store dlsite url failed", "audio_id", audio.ID, "error", err)
		}
	}

	if len(cover) == 0 {
		return nil
	}

	if err := processor.GenerateAudioCover(ctx, audio.ID, bytes.NewReader(cover)); err != nil {
		log.Warn("render dlsite cover failed", "audio_id", audio.ID, "error", err)
		return nil
	}

	if err := queries.SetAudioCoverURL(ctx, sqlc.SetAudioCoverURLParams{
		CoverUrl: *result.CoverURL,
		ID:       audio.ID,
	}); err != nil {
		// The new file is on disk but the row still names the old source.
		// Evict so the next render rebuilds from the row instead of serving a
		// cover no metadata points at.
		_ = processor.EvictAll(image.AudioCacheKey(audio.ID))
		log.Warn("store dlsite cover url failed", "audio_id", audio.ID, "error", err)
	}

	return nil
}

// loadAudioSnapshot reads the work's current relations into the pure merge
// input.
func loadAudioSnapshot(
	ctx context.Context,
	queries *sqlc.Queries,
	audio sqlc.Audio,
) (audioSnapshot, []sqlc.AudioImage, error) {
	artists, err := queries.GetAudioArtistNames(ctx, audio.ID)
	if err != nil {
		return audioSnapshot{}, nil, fmt.Errorf("load audio artists: %w", err)
	}

	tags, err := queries.GetAudioTagNames(ctx, audio.ID)
	if err != nil {
		return audioSnapshot{}, nil, fmt.Errorf("load audio tags: %w", err)
	}

	circles, err := queries.GetAudioCircleNames(ctx, audio.ID)
	if err != nil {
		return audioSnapshot{}, nil, fmt.Errorf("load audio circles: %w", err)
	}

	voiceActors, err := queries.GetAudioVoiceActorNames(ctx, audio.ID)
	if err != nil {
		return audioSnapshot{}, nil, fmt.Errorf("load audio voice actors: %w", err)
	}

	images, err := queries.GetAudioImages(ctx, audio.ID)
	if err != nil {
		return audioSnapshot{}, nil, fmt.Errorf("load audio images: %w", err)
	}

	return audioSnapshot{
		Title:          audio.Title,
		TitleNeedsFill: audioTitleNeedsFill(audio),
		ReleaseDate:    audio.ReleaseDate,
		Language:       audio.Language,
		Artists:        artists,
		Tags:           tags,
		Circles:        circles,
		VoiceActors:    voiceActors,
	}, images, nil
}

// downloadProductCover fetches the product image when the mode allows it. A
// failure is logged and returns nil, leaving the metadata write unaffected.
func downloadProductCover(
	ctx context.Context,
	audio sqlc.Audio,
	images []sqlc.AudioImage,
	result *Result,
	mode AudioApplyMode,
	log *slog.Logger,
) []byte {
	if result.CoverURL == nil {
		return nil
	}

	shouldImport := mode == AudioApplyOverwrite || (audio.CoverUrl == "" && len(images) == 0)

	if !shouldImport {
		return nil
	}

	cover, err := DownloadDLsiteCover(ctx, *result.CoverURL)
	if err != nil {
		log.Warn("download dlsite cover failed, keeping existing cover",
			"audio_id", audio.ID, "url", *result.CoverURL, "error", err)

		return nil
	}

	return cover
}

// buildAudioResult applies one mode's preserve/replace rules. Pure so the
// decisions are testable without a database.
func buildAudioResult(cur audioSnapshot, product *Result, mode AudioApplyMode) AudioResult {
	result := AudioResult{
		Language: cur.Language,
		Artists:  cur.Artists,
	}

	if mode == AudioApplyFillMissing {
		result.Title = cur.Title
		if cur.TitleNeedsFill && product.Title != nil {
			if title := strings.TrimSpace(*product.Title); title != "" {
				result.Title = title
			}
		}

		result.ReleaseDate = firstDate(cur.ReleaseDate, product.ReleaseDate)
		result.Circles = firstNames(cur.Circles, product.Circles)
		result.Tags = normalizeNames(append(append([]string{}, cur.Tags...), product.Tags...))
		result.VoiceActors = normalizeNames(append(append([]string{}, cur.VoiceActors...), product.VoiceActors...))

		return result
	}

	result.Title = cur.Title
	if product.Title != nil {
		if title := strings.TrimSpace(*product.Title); title != "" {
			result.Title = title
		}
	}

	result.ReleaseDate = firstDate(product.ReleaseDate, cur.ReleaseDate)
	result.Circles = firstNames(product.Circles, cur.Circles)
	result.Tags = firstNames(product.Tags, cur.Tags)
	result.VoiceActors = firstNames(product.VoiceActors, cur.VoiceActors)

	return result
}

func firstDate(primary, fallback *time.Time) *time.Time {
	if primary != nil {
		return primary
	}

	return fallback
}

func firstNames(primary, fallback []string) []string {
	if len(primary) > 0 {
		return primary
	}

	return fallback
}

// audioTitleNeedsFill reports whether the stored title is still the folder
// name or a bare product code rather than something a user typed.
func audioTitleNeedsFill(audio sqlc.Audio) bool {
	title := strings.TrimSpace(audio.Title)
	if title == "" {
		return true
	}

	if strings.EqualFold(title, filepath.Base(audio.FolderPath)) {
		return true
	}

	_, isCode := ExtractDLsiteCode(title)

	return isCode
}
