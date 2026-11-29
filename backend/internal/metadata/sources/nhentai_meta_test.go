package sources

import (
	"Shoka/internal/metadata"
	"archive/zip"
	"os"
	"reflect"
	"testing"
	"time"
)

const (
	nhentaiMetaFixture = `{
  "id": 700223,
  "title": {"english": "Example English", "japanese": "例"},
  "upload_date": 1795737582,
  "num_pages": 80,
  "num_favorites": 32472,
  "scanlator": "",
  "tags": [
    {"id": 33172, "type": "category", "name": "doujinshi"},
    {"id": 17249, "type": "language", "name": "translated"},
    {"id": 12227, "type": "language", "name": "english"},
    {"id": 2937, "type": "tag", "name": "big breasts"},
    {"id": 90671, "type": "parody", "name": "original"},
    {"id": 10548, "type": "artist", "name": "yozo"},
    {"id": 51126, "type": "group", "name": "stanky"},
    {"id": 1, "type": "character", "name": "example"}
  ]
}`

	japaneseTitle = "Japanese"
)

func TestNHentaiMetaParse(t *testing.T) {
	t.Parallel()

	result, err := NewNHentaiMetaSource().parse([]byte(nhentaiMetaFixture))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	assertNHentaiMetaResult(t, result)
}

func assertNHentaiMetaResult(t *testing.T, result *metadata.Result) {
	t.Helper()

	if result.Title == nil || *result.Title != "Example English" {
		t.Errorf("title = %v, want %q", result.Title, "Example English")
	}

	if want := []string{"https://nhentai.net/g/700223/"}; !reflect.DeepEqual(result.URLs, want) {
		t.Errorf("urls = %v, want %v", result.URLs, want)
	}

	if result.PageCount == nil || *result.PageCount != 80 {
		t.Errorf("page count = %v, want 80", result.PageCount)
	}

	if result.ReleaseDate == nil || !result.ReleaseDate.Equal(time.Unix(1795737582, 0).UTC()) {
		t.Errorf("release date = %v, want %v", result.ReleaseDate, time.Unix(1795737582, 0).UTC())
	}

	if result.Category == nil || *result.Category != "doujinshi" {
		t.Errorf("category = %v, want %q", result.Category, "doujinshi")
	}

	if result.Language == nil || *result.Language != "en" {
		t.Errorf("language = %v, want %q", result.Language, "en")
	}

	assertStringSlice(t, "artists", result.Artists, []string{"yozo"})
	assertStringSlice(t, "circles", result.Circles, []string{"stanky"})
	assertStringSlice(t, "parodies", result.Parodies, []string{"original"})
	assertStringSlice(t, "tags", result.Tags, []string{"big breasts"})
	assertStringSlice(t, "characters", result.Characters, []string{"example"})

	if result.Summary != nil {
		t.Errorf("summary = %v, want nil", result.Summary)
	}
}

func TestNHentaiMetaTitleFallback(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		title nhentaiTitle
		want  string
	}{
		{
			name:  "english wins",
			title: nhentaiTitle{English: "English", Pretty: "Pretty", Japanese: japaneseTitle},
			want:  "English",
		},
		{
			name:  "pretty when english is empty",
			title: nhentaiTitle{Pretty: "Pretty", Japanese: japaneseTitle},
			want:  "Pretty",
		},
		{
			name:  "japanese when english and pretty are empty",
			title: nhentaiTitle{Japanese: japaneseTitle},
			want:  japaneseTitle,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			result := nhentaiResult(&nhentaiGalleryDetail{Title: tt.title})
			if result.Title == nil || *result.Title != tt.want {
				t.Errorf("title = %v, want %q", result.Title, tt.want)
			}
		})
	}
}

func TestNHentaiMetaScanlatorFallback(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		tags []nhentaiTag
		want []string
	}{
		{
			name: "scanlator fills an absent group",
			want: []string{"Scan"},
		},
		{
			name: "group tag wins over scanlator",
			tags: []nhentaiTag{{Type: "group", Name: "Group"}},
			want: []string{"Group"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			result := nhentaiResult(&nhentaiGalleryDetail{Scanlator: "Scan", Tags: tt.tags})
			assertStringSlice(t, "circles", result.Circles, tt.want)
		})
	}
}

func TestNHentaiMetaFetchFromArchive(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		files     map[string]string
		wantTitle string
		wantNil   bool
		wantErr   bool
	}{
		{
			name:      "nested meta.json is read",
			files:     map[string]string{"page.jpg": "image", "gallery/meta.json": nhentaiMetaFixture},
			wantTitle: "Example English",
		},
		{
			name:    "missing meta.json yields no result",
			files:   map[string]string{"page.jpg": "image"},
			wantNil: true,
		},
		{
			name:    "invalid JSON is an error",
			files:   map[string]string{"page.jpg": "image", "meta.json": "{not-json"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := writeMetaZip(t, tt.files)

			result, err := NewNHentaiMetaSource().Fetch(t.Context(), metadata.Input{FilePath: path})
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}

				return
			}

			if err != nil {
				t.Fatalf("fetch: %v", err)
			}

			if tt.wantNil {
				if result != nil {
					t.Errorf("result = %+v, want nil", result)
				}

				return
			}

			if result.Title == nil || *result.Title != tt.wantTitle {
				t.Errorf("title = %v, want %q", result.Title, tt.wantTitle)
			}
		})
	}
}

func writeMetaZip(t *testing.T, files map[string]string) string {
	t.Helper()

	f, err := os.CreateTemp(t.TempDir(), "gallery-*.cbz")
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}

	path := f.Name()

	zw := zip.NewWriter(f)

	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create entry %q: %v", name, err)
		}

		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write entry %q: %v", name, err)
		}
	}

	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}

	if err := f.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}

	return path
}

func assertStringSlice(t *testing.T, field string, got, want []string) {
	t.Helper()

	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %v, want %v", field, got, want)
	}
}
