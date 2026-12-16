package sources

import (
	"Shoka/internal/metadata"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

const (
	testProductCode          = "RJ01074235"
	testDLsiteJapaneseLocale = "ja_JP"
)

func testDLsiteSource(t *testing.T, handler http.Handler) *DLsiteSource {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	source := NewDLsiteSource()
	source.baseURL = server.URL
	source.limiter = rate.NewLimiter(rate.Inf, 1)

	return source
}

func TestDLsiteFetchLocale(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		locale string
		want   string
	}{
		{"defaults to English", "", "en_US"},
		{"uses configured locale", testDLsiteJapaneseLocale, testDLsiteJapaneseLocale},
		{"falls back for unknown locale", "xx_YY", "en_US"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			source := testDLsiteSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.URL.Query().Get("locale"); got != tt.want {
					t.Errorf("query locale = %q, want %q", got, tt.want)
				}

				wantCookie := "locale=" + tt.want + "; loginchecked=1"
				if got := r.Header.Get("Cookie"); got != wantCookie {
					t.Errorf("Cookie = %q, want %q", got, wantCookie)
				}

				_, _ = w.Write([]byte(`{"meta":{"code":200},"data":{"product_id":"RJ01074235","work_name":"Example","site_id":"maniax"}}`))
			}))

			input := metadata.Input{SourceConfig: metadata.SourceSettings{Locale: tt.locale}}
			if _, err := source.FetchByID(context.Background(), input, testProductCode); err != nil {
				t.Fatalf("FetchByID: %v", err)
			}
		})
	}
}

func TestDLsiteProductMapping(t *testing.T) {
	t.Parallel()

	const cover = "//img.dlsite.jp/modpub/images2/work/doujin/RJ01075000/RJ01074235_img_main.jpg"

	body := `{
		"meta": {"code": 200},
		"data": {
			"product_id": "RJ01074235",
			"work_name": "お顔つよつよ巨乳黒ギャルJK妹のラブパコ兄活",
			"release_date": 1691679600,
			"description": "description",
			"site_id": "maniax",
			"maker": {"maker_name": "CRAVEALL"},
			"genres": [
				{"genre_name": "tag1"}, {"genre_name": "tag2"}, {"genre_name": "tag3"},
				{"genre_name": "tag4"}, {"genre_name": "tag5"}, {"genre_name": "tag6"},
				{"genre_name": "tag7"}, {"genre_name": "tag8"}
			],
			"creators": [
				{"role": "voice_by", "creators": [{"name": "神代そら"}]},
				{"role": "scenario_by", "creators": [{"name": "Writer"}]}
			],
			"image_main": {"original_url": "` + cover + `"},
			"work_type": {"work_type_name": "ボイス・ASMR"}
		}
	}`

	source := testDLsiteSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/product/maniax/fetchProduct/RJ01074235" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}

		_, _ = w.Write([]byte(body))
	}))

	result, err := source.FetchByID(context.Background(), metadata.Input{}, testProductCode)
	if err != nil {
		t.Fatalf("FetchByID: %v", err)
	}

	assertProductMapping(t, result)
}

func assertProductMapping(t *testing.T, result *metadata.Result) {
	t.Helper()

	assertStringPtr(t, "title", result.Title, "お顔つよつよ巨乳黒ギャルJK妹のラブパコ兄活")
	assertNames(t, "circles", result.Circles, "CRAVEALL")
	assertNames(t, "voice actors", result.VoiceActors, "神代そら")
	assertNames(t, "artists", result.Artists, "Writer")
	assertNames(t, "tags", result.Tags, "tag1", "tag2", "tag3", "tag4", "tag5", "tag6", "tag7", "tag8")

	wantDate := time.Date(2023, 8, 11, 0, 0, 0, 0, time.UTC)
	if result.ReleaseDate == nil || !result.ReleaseDate.Equal(wantDate) {
		t.Errorf("release date = %v, want %v", result.ReleaseDate, wantDate)
	}

	wantCover := "https://img.dlsite.jp/modpub/images2/work/doujin/RJ01075000/RJ01074235_img_main.jpg"
	if result.CoverURL == nil || *result.CoverURL != wantCover {
		t.Errorf("cover = %v, want %s", result.CoverURL, wantCover)
	}

	wantURL := "/maniax/work/=/product_id/" + testProductCode + ".html"
	if len(result.URLs) != 1 || !strings.HasSuffix(result.URLs[0], wantURL) {
		t.Errorf("urls = %v", result.URLs)
	}
}

func assertStringPtr(t *testing.T, name string, got *string, want string) {
	t.Helper()

	if got == nil || *got != want {
		t.Errorf("%s = %v, want %q", name, got, want)
	}
}

func assertNames(t *testing.T, name string, got []string, want ...string) {
	t.Helper()

	if len(got) != len(want) {
		t.Errorf("%s = %v, want %v", name, got, want)
		return
	}

	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%s[%d] = %q, want %q", name, i, got[i], want[i])
		}
	}
}

func TestDLsiteWrongSiteRetry(t *testing.T) {
	t.Parallel()

	var requests atomic.Int32

	source := testDLsiteSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)

		if strings.Contains(r.URL.Path, "/maniax/") {
			_, _ = w.Write([]byte(`{"meta":{"code":400,"correct":{"site_id":"girls"}}}`))
			return
		}

		if strings.Contains(r.URL.Path, "/girls/") {
			_, _ = w.Write([]byte(`{"meta":{"code":200},"data":{"product_id":"RJ01074235","work_name":" Girls ","site_id":"girls"}}`))
			return
		}

		t.Errorf("unexpected path: %s", r.URL.Path)
	}))

	result, err := source.FetchByID(context.Background(), metadata.Input{}, "rj01074235")
	if err != nil {
		t.Fatalf("FetchByID: %v", err)
	}

	if requests.Load() != 2 {
		t.Fatalf("requests = %d, want 2", requests.Load())
	}

	if result.Title == nil || *result.Title != "Girls" {
		t.Errorf("title = %v", result.Title)
	}

	if len(result.URLs) != 1 || !strings.Contains(result.URLs[0], "/girls/") {
		t.Errorf("urls = %v", result.URLs)
	}
}

func TestDLsiteNotFound(t *testing.T) {
	t.Parallel()

	source := testDLsiteSource(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"meta":{"code":404}}`))
	}))

	_, err := source.FetchByID(context.Background(), metadata.Input{}, testProductCode)
	if !errors.Is(err, metadata.ErrDLsiteNotFound) {
		t.Fatalf("err = %v, want ErrDLsiteNotFound", err)
	}

	result, err := source.Fetch(context.Background(), metadata.Input{Title: testProductCode})
	if err != nil || result != nil {
		t.Fatalf("Fetch = %v, %v; want nil, nil", result, err)
	}
}

func TestDLsiteSearchParsing(t *testing.T) {
	t.Parallel()

	fragment := `<table><tr data-list_item_product_id="RJ01074235">` +
		`<td><div data-work_name="Example"></div>` +
		`<thumb-with-ng-filter-block :thumb-candidates="['//img.dlsite.jp/x_240x240.webp','//img.dlsite.jp/x_240x240.jpg']"></thumb-with-ng-filter-block>` +
		`</td></tr>` +
		`<tr data-list_item_product_id="RJ01074236"><td><div data-work_name="Second"></div></td></tr></table>`

	payload, err := json.Marshal(dlsiteSearchEnvelope{SearchResult: fragment})
	if err != nil {
		t.Fatal(err)
	}

	source := testDLsiteSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/maniax/fsr/ajax/=") {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}

		if got := r.URL.Query().Get("locale"); got != testDLsiteJapaneseLocale {
			t.Errorf("query locale = %q, want %q", got, testDLsiteJapaneseLocale)
		}

		wantCookie := "locale=" + testDLsiteJapaneseLocale + "; loginchecked=1"
		if got := r.Header.Get("Cookie"); got != wantCookie {
			t.Errorf("Cookie = %q", got)
		}

		_, _ = w.Write(payload)
	}))

	results, err := source.Search(context.Background(), metadata.Input{
		Title:        "Example",
		SourceConfig: metadata.SourceSettings{Locale: testDLsiteJapaneseLocale},
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}

	if results[0].ID != testProductCode || results[0].Title != "Example" {
		t.Errorf("first result = %+v", results[0])
	}

	if results[0].CoverURL != "https://img.dlsite.jp/x_240x240.webp" {
		t.Errorf("cover = %q", results[0].CoverURL)
	}

	if results[1].CoverURL != "" {
		t.Errorf("second cover = %q, want empty", results[1].CoverURL)
	}
}

func TestDLsiteSearchParsingFosterParentedTitle(t *testing.T) {
	t.Parallel()

	// DLsite puts the title div before the row's td, so the HTML parser moves
	// it out of the tr. The title is still associated through data-product_id.
	fragment := `<div id="search_result_list"><table>` +
		`<tr data-list_item_product_id="RJ01074235">` +
		`<div hidden data-product_id="RJ01074235" data-work_name="Fostered"></div>` +
		`<td><thumb-with-ng-filter-block :thumb-candidates="['//img.dlsite.jp/fostered.webp']"></thumb-with-ng-filter-block></td>` +
		`</tr></table></div>`

	results := parseDLsiteSearchResults(fragment)
	if len(results) != 1 {
		t.Fatalf("results = %d, want 1", len(results))
	}

	if results[0].ID != testProductCode || results[0].Title != "Fostered" {
		t.Errorf("result = %+v", results[0])
	}

	if results[0].CoverURL != "https://img.dlsite.jp/fostered.webp" {
		t.Errorf("cover = %q", results[0].CoverURL)
	}
}

func TestDLsiteProductResultPrefersAPIURL(t *testing.T) {
	t.Parallel()

	result := dlsiteProductResult(testProductCode, &dlsiteProductData{
		URL:    "https://www.dlsite.com/girls/work/=/product_id/RJ01074235.html",
		SiteID: "maniax",
	})

	if len(result.URLs) != 1 || result.URLs[0] != "https://www.dlsite.com/girls/work/=/product_id/RJ01074235.html" {
		t.Errorf("urls = %v", result.URLs)
	}
}

func TestNormalizeDLsiteStoreURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input string
		want  string
		ok    bool
	}{
		{"https://www.dlsite.com/maniax/work/=/product_id/RJ01074235.html", "https://www.dlsite.com/maniax/work/=/product_id/RJ01074235.html", true},
		{"http://DLsite.com/girls/work/=/product_id/BJ01000123.html", "https://www.dlsite.com/girls/work/=/product_id/BJ01000123.html", true},
		{"https://evil.example/work/=/product_id/RJ01074235.html", "", false},
		{"https://www.dlsite.com/maniax/circle/profile/=/maker_id/RG53076.html", "", false},
		{"", "", false},
	}

	for _, test := range tests {
		got, ok := metadata.NormalizeDLsiteStoreURL(test.input)
		if got != test.want || ok != test.ok {
			t.Errorf("NormalizeDLsiteStoreURL(%q) = %q, %v; want %q, %v", test.input, got, ok, test.want, test.ok)
		}
	}
}

func TestExtractDLsiteCode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input string
		want  string
		ok    bool
	}{
		{testProductCode, testProductCode, true},
		{"rj01074235", testProductCode, true},
		{"[VJ01000123]", "VJ01000123", true},
		{"/x/RJ01074235 [circle]", testProductCode, true},
		{"BJ01000123 extra", "BJ01000123", true},
		{"RJ123", "", false},
		{"no code", "", false},
		{"https://img.dlsite.jp/x.jpg", "", false},
	}

	for _, test := range tests {
		got, ok := metadata.ExtractDLsiteCode(test.input)
		if got != test.want || ok != test.ok {
			t.Errorf("ExtractDLsiteCode(%q) = %q, %v; want %q, %v", test.input, got, ok, test.want, test.ok)
		}
	}
}

func TestNormalizeDLsiteCoverURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input string
		want  string
		ok    bool
	}{
		{"//img.dlsite.jp/a.jpg", "https://img.dlsite.jp/a.jpg", true},
		{"http://img.dlsite.jp/a.jpg", "https://img.dlsite.jp/a.jpg", true},
		{"https://img.dlsite.jp/a.jpg?x=1", "https://img.dlsite.jp/a.jpg?x=1", true},
		{"https://evil.example/a.jpg", "", false},
		{"ftp://img.dlsite.jp/a.jpg", "", false},
		{"", "", false},
	}

	for _, test := range tests {
		got, ok := metadata.NormalizeDLsiteCoverURL(test.input)
		if got != test.want || ok != test.ok {
			t.Errorf("NormalizeDLsiteCoverURL(%q) = %q, %v; want %q, %v", test.input, got, ok, test.want, test.ok)
		}
	}
}
