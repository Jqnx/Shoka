package metadata

import (
	"testing"
	"time"
)

func TestAudioApplyFillMissing(t *testing.T) {
	t.Parallel()

	release := time.Date(2023, 8, 11, 0, 0, 0, 0, time.UTC)
	language := "japanese"

	product := &Result{
		Title:       new("Real title"),
		ReleaseDate: &release,
		Circles:     []string{"Circle"},
		Tags:        []string{"t1", "T1", "t2"},
		VoiceActors: []string{"VA"},
	}

	got := buildAudioResult(audioSnapshot{
		Title:          "RJ01074235",
		TitleNeedsFill: true,
		Language:       &language,
		Artists:        []string{"a"},
		Tags:           []string{"manual"},
	}, product, AudioApplyFillMissing)

	if got.Title != "Real title" {
		t.Errorf("title = %q", got.Title)
	}

	if len(got.Circles) != 1 || got.Circles[0] != "Circle" {
		t.Errorf("circles = %v", got.Circles)
	}

	if want := []string{"manual", "t1", "t2"}; !equalStrings(got.Tags, want) {
		t.Errorf("tags = %v, want %v", got.Tags, want)
	}

	if len(got.VoiceActors) != 1 || got.VoiceActors[0] != "VA" {
		t.Errorf("voice actors = %v", got.VoiceActors)
	}

	if len(got.Artists) != 1 || got.Artists[0] != "a" || got.Language != &language {
		t.Errorf("artists/language changed: %v %v", got.Artists, got.Language)
	}
}

func TestAudioApplyFillMissingKeepsManualTitleAndCircle(t *testing.T) {
	t.Parallel()

	release := time.Date(2023, 8, 11, 0, 0, 0, 0, time.UTC)
	currentRelease := time.Date(2022, 1, 2, 0, 0, 0, 0, time.UTC)

	got := buildAudioResult(audioSnapshot{
		Title:          "My custom title",
		TitleNeedsFill: false,
		ReleaseDate:    &currentRelease,
		Circles:        []string{"My circle"},
	}, &Result{
		Title:       new("Product title"),
		ReleaseDate: &release,
		Circles:     []string{"Product circle"},
		Tags:        []string{"product"},
	}, AudioApplyFillMissing)

	if got.Title != "My custom title" {
		t.Errorf("title = %q", got.Title)
	}

	if len(got.Circles) != 1 || got.Circles[0] != "My circle" {
		t.Errorf("circles = %v", got.Circles)
	}

	if got.ReleaseDate == nil || !got.ReleaseDate.Equal(currentRelease) {
		t.Errorf("release date = %v", got.ReleaseDate)
	}

	if len(got.Tags) != 1 || got.Tags[0] != "product" {
		t.Errorf("tags = %v", got.Tags)
	}
}

func TestAudioApplyOverwrite(t *testing.T) {
	t.Parallel()

	release := time.Date(2023, 8, 11, 0, 0, 0, 0, time.UTC)
	language := "japanese"

	got := buildAudioResult(audioSnapshot{
		Title:       "Old title",
		Language:    &language,
		Artists:     []string{"a"},
		Tags:        []string{"old"},
		Circles:     []string{"Old circle"},
		VoiceActors: []string{"Old VA"},
	}, &Result{
		Title:       new("New title"),
		ReleaseDate: &release,
		Circles:     []string{"New circle"},
		Tags:        []string{"new"},
		VoiceActors: []string{"New VA"},
	}, AudioApplyOverwrite)

	if got.Title != "New title" {
		t.Errorf("title = %q", got.Title)
	}

	if len(got.Circles) != 1 || got.Circles[0] != "New circle" {
		t.Errorf("circles = %v", got.Circles)
	}

	if len(got.Tags) != 1 || got.Tags[0] != "new" {
		t.Errorf("tags = %v", got.Tags)
	}

	if len(got.VoiceActors) != 1 || got.VoiceActors[0] != "New VA" {
		t.Errorf("voice actors = %v", got.VoiceActors)
	}

	if got.ReleaseDate == nil || !got.ReleaseDate.Equal(release) {
		t.Errorf("release date = %v", got.ReleaseDate)
	}

	if len(got.Artists) != 1 || got.Artists[0] != "a" || got.Language != &language {
		t.Errorf("artists/language changed: %v %v", got.Artists, got.Language)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}

	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}

	return true
}
