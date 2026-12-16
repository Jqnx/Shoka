package sources

import (
	"Shoka/internal/metadata"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/time/rate"
)

const (
	dlsiteBaseURL   = "https://www.dlsite.com"
	dlsiteUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36"

	dlsiteSearchLimit = 20
)

var dlsiteThumbPattern = regexp.MustCompile(`'(//img\.dlsite\.jp/[^']+)'`)

// dlsiteJapaneseZone is the wall-clock zone DLsite publishes release dates in.
var dlsiteJapaneseZone = time.FixedZone("JST", 9*60*60)

type dlsiteProductEnvelope struct {
	Meta dlsiteProductMeta `json:"meta"`
	Data dlsiteProductData `json:"data"`
}

type dlsiteProductMeta struct {
	Code        int    `json:"code"`
	ErrorDetail string `json:"errorDetail"`
	Correct     struct {
		SiteID string `json:"site_id"`
	} `json:"correct"`
}

type dlsiteProductData struct {
	ProductID   string `json:"product_id"`
	WorkName    string `json:"work_name"`
	ReleaseDate int64  `json:"release_date"`
	Description string `json:"description"`
	SiteID      string `json:"site_id"`
	URL         string `json:"url"`
	Maker       struct {
		MakerName string `json:"maker_name"`
	} `json:"maker"`
	Genres []struct {
		GenreName string `json:"genre_name"`
	} `json:"genres"`
	Creators []struct {
		Role     string `json:"role"`
		Creators []struct {
			Name string `json:"name"`
		} `json:"creators"`
	} `json:"creators"`
	ImageMain struct {
		OriginalURL string `json:"original_url"`
	} `json:"image_main"`
	WorkType struct {
		WorkTypeName string `json:"work_type_name"`
	} `json:"work_type"`
}

type dlsiteSearchEnvelope struct {
	SearchResult string `json:"search_result"`
}

// DLsiteSource resolves voice works by their RJ/VJ/BJ product code and
// searches DLsite's audio catalogue by title. DLsite has no public search
// API, so search decodes the JSON-wrapped HTML fragment its AJAX endpoint
// returns.
type DLsiteSource struct {
	client  *http.Client
	limiter *rate.Limiter
	baseURL string
}

// NewDLsiteSource returns a DLsiteSource with a 15s timeout HTTP client and a
// one-request-per-second limiter.
func NewDLsiteSource() *DLsiteSource {
	return &DLsiteSource{
		client:  &http.Client{Timeout: 15 * time.Second},
		limiter: rate.NewLimiter(rate.Every(time.Second), 1),
		baseURL: dlsiteBaseURL,
	}
}

// Name returns the stable source identifier, "dlsite".
func (s *DLsiteSource) Name() string { return "dlsite" }

// Priority returns 9: a product code is an exact identifier, so this runs
// before the gallery sources but after the local file sources.
func (s *DLsiteSource) Priority() int { return 9 }

// IsLocal reports false: the source reaches dlsite.com over the network.
func (s *DLsiteSource) IsLocal() bool { return false }

// Hosts implements metadata.HostAware.
func (s *DLsiteSource) Hosts() []string {
	return []string{"dlsite.com", "www.dlsite.com"}
}

// Fetch implements Source, extracting a product code from the work's path or
// title. A work without a code is not a DLsite match, not an error.
func (s *DLsiteSource) Fetch(ctx context.Context, input metadata.Input) (*metadata.Result, error) {
	code, ok := metadata.ExtractDLsiteCode(filepath.Base(input.FilePath))
	if !ok {
		code, ok = metadata.ExtractDLsiteCode(input.Title)
	}

	if !ok {
		return nil, nil
	}

	result, err := s.FetchByID(ctx, input, code)
	if err != nil {
		if errors.Is(err, metadata.ErrDLsiteNotFound) {
			return nil, nil
		}

		return nil, err
	}

	return result, nil
}

// Search implements SearchableSource. A query that already contains a code
// resolves that product directly; anything else goes through DLsite's audio
// search endpoint.
func (s *DLsiteSource) Search(ctx context.Context, input metadata.Input) ([]*metadata.SearchResult, error) {
	if code, ok := metadata.ExtractDLsiteCode(input.Title); ok {
		result, err := s.FetchByID(ctx, input, code)
		if err != nil {
			if errors.Is(err, metadata.ErrDLsiteNotFound) {
				return []*metadata.SearchResult{}, nil
			}

			return nil, err
		}

		return []*metadata.SearchResult{searchResultFromProduct(code, result)}, nil
	}

	locale := metadata.NormalizeDLsiteLocale(input.SourceConfig.Locale)
	query := url.QueryEscape(input.Title)
	rawURL := s.baseURL + "/maniax/fsr/ajax/=/language/jp/sex_category%5B0%5D/male/keyword/" +
		query + "/work_category%5B0%5D/doujin/work_type_category%5B0%5D/audio/" +
		"order%5B0%5D/trend/options_and_or/and/per_page/30/show_type/1/from/fs.header/?locale=" +
		url.QueryEscape(locale)

	body, err := s.get(ctx, rawURL, "application/json", locale)
	if err != nil {
		return nil, err
	}

	var envelope dlsiteSearchEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("decode dlsite search: %w", err)
	}

	return parseDLsiteSearchResults(envelope.SearchResult), nil
}

// FetchByID implements RemoteSource, fetching one product by its code.
func (s *DLsiteSource) FetchByID(ctx context.Context, input metadata.Input, id string) (*metadata.Result, error) {
	code, ok := metadata.ExtractDLsiteCode(id)
	if !ok || !strings.EqualFold(code, strings.TrimSpace(id)) {
		return nil, fmt.Errorf("invalid dlsite product code: %s", id)
	}

	locale := metadata.NormalizeDLsiteLocale(input.SourceConfig.Locale)

	data, err := s.fetchProduct(ctx, code, locale)
	if err != nil {
		return nil, err
	}

	return dlsiteProductResult(code, data), nil
}

// fetchProduct requests one product, retrying once with the site DLsite
// names in meta.correct.site_id when the code belongs to another site.
func (s *DLsiteSource) fetchProduct(ctx context.Context, code, locale string) (*dlsiteProductData, error) {
	site := "maniax"

	for attempt := range 2 {
		rawURL := fmt.Sprintf("%s/api/product/%s/fetchProduct/%s?product_id=%s&product_type=work&locale=%s",
			s.baseURL, site, url.PathEscape(code), url.QueryEscape(code), url.QueryEscape(locale))

		body, err := s.get(ctx, rawURL, "application/json", locale)
		if err != nil {
			return nil, err
		}

		var envelope dlsiteProductEnvelope
		if err := json.Unmarshal(body, &envelope); err != nil {
			return nil, fmt.Errorf("decode dlsite product %s: %w", code, err)
		}

		switch envelope.Meta.Code {
		case http.StatusOK:
			return &envelope.Data, nil

		case http.StatusNotFound:
			return nil, metadata.ErrDLsiteNotFound

		case http.StatusBadRequest:
			correct := strings.TrimSpace(envelope.Meta.Correct.SiteID)
			if attempt == 0 && correct != "" {
				site = correct
				continue
			}

			return nil, fmt.Errorf("dlsite product %s: %s", code, envelope.Meta.ErrorDetail)

		default:
			return nil, fmt.Errorf("dlsite product %s answered code %d: %s",
				code, envelope.Meta.Code, envelope.Meta.ErrorDetail)
		}
	}

	return nil, fmt.Errorf("dlsite product %s: site retry exhausted", code)
}

// get waits for the rate limiter and issues a GET with the browser headers
// DLsite's JSON endpoints expect.
func (s *DLsiteSource) get(ctx context.Context, rawURL, accept, locale string) ([]byte, error) {
	if err := s.limiter.Wait(ctx); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("User-Agent", dlsiteUserAgent)
	req.Header.Set("Accept", accept)
	req.Header.Set("Cookie", fmt.Sprintf("locale=%s; loginchecked=1", locale))

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("dlsite request %s: unexpected status %d", rawURL, resp.StatusCode)
	}

	return io.ReadAll(resp.Body)
}

// dlsiteProductResult maps a product payload onto the pipeline's Result.
func dlsiteProductResult(code string, data *dlsiteProductData) *metadata.Result {
	result := &metadata.Result{}

	if title := strings.TrimSpace(data.WorkName); title != "" {
		result.Title = &title
	}

	if summary := strings.TrimSpace(data.Description); summary != "" {
		result.Summary = &summary
	}

	if data.ReleaseDate > 0 {
		date := time.Unix(data.ReleaseDate, 0).In(dlsiteJapaneseZone)
		release := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
		result.ReleaseDate = &release
	}

	if circle := strings.TrimSpace(data.Maker.MakerName); circle != "" {
		result.Circles = []string{circle}
	}

	for _, genre := range data.Genres {
		if name := strings.TrimSpace(genre.GenreName); name != "" {
			result.Tags = append(result.Tags, name)
		}
	}

	for _, creator := range data.Creators {
		for _, person := range creator.Creators {
			name := strings.TrimSpace(person.Name)
			if name == "" {
				continue
			}

			if creator.Role == "voice_by" {
				result.VoiceActors = append(result.VoiceActors, name)
			} else {
				result.Artists = append(result.Artists, name)
			}
		}
	}

	if cover, ok := metadata.NormalizeDLsiteCoverURL(data.ImageMain.OriginalURL); ok {
		result.CoverURL = &cover
	}

	result.URLs = []string{dlsiteStoreURL(code, data)}

	return result
}

func dlsiteStoreURL(code string, data *dlsiteProductData) string {
	if storeURL := strings.TrimSpace(data.URL); storeURL != "" {
		return storeURL
	}

	site := strings.TrimSpace(data.SiteID)
	if site == "" {
		site = "maniax"
	}

	return fmt.Sprintf("https://www.dlsite.com/%s/work/=/product_id/%s.html", site, code)
}

func nodeAttribute(node *html.Node, name string) (string, bool) {
	for _, attr := range node.Attr {
		if attr.Key == name {
			return attr.Val, true
		}
	}

	return "", false
}

// dlsiteSearchCollector associates the title div (which the HTML parser may
// foster-parent out of its row) and the cover attribute with a product code.
type dlsiteSearchCollector struct {
	byCode map[string]*metadata.SearchResult
	order  []string
}

func (c *dlsiteSearchCollector) ensure(code string) *metadata.SearchResult {
	code = strings.ToUpper(strings.TrimSpace(code))
	if result, ok := c.byCode[code]; ok {
		return result
	}

	result := &metadata.SearchResult{ID: code, Language: "japanese"}
	c.byCode[code] = result
	c.order = append(c.order, code)

	return result
}

func (c *dlsiteSearchCollector) walk(node *html.Node, row *metadata.SearchResult) {
	if node.Type == html.ElementNode {
		row = c.visit(node, row)
	}

	for child := node.FirstChild; child != nil; child = child.NextSibling {
		c.walk(child, row)
	}
}

func (c *dlsiteSearchCollector) visit(node *html.Node, row *metadata.SearchResult) *metadata.SearchResult {
	if node.Data == "tr" {
		if code, ok := nodeAttribute(node, "data-list_item_product_id"); ok {
			row = c.ensure(code)
		}
	}

	if title, ok := nodeAttribute(node, "data-work_name"); ok {
		target := row
		if id, ok := nodeAttribute(node, "data-product_id"); ok {
			target = c.ensure(id)
		}

		if target != nil && target.Title == "" {
			target.Title = strings.TrimSpace(title)
		}
	}

	if row != nil && row.CoverURL == "" {
		if cover, ok := dlsiteCoverFromNode(node); ok {
			row.CoverURL = cover
		}
	}

	return row
}

func dlsiteCoverFromNode(node *html.Node) (string, bool) {
	raw, ok := nodeAttribute(node, ":thumb-candidates")
	if !ok {
		return "", false
	}

	match := dlsiteThumbPattern.FindStringSubmatch(raw)
	if match == nil {
		return "", false
	}

	return metadata.NormalizeDLsiteCoverURL(match[1])
}

// parseDLsiteSearchResults extracts picker rows from the HTML fragment the
// audio search endpoint returns. Rows without a code and a title are skipped;
// a missing cover only drops that image.
func parseDLsiteSearchResults(fragment string) []*metadata.SearchResult {
	if strings.TrimSpace(fragment) == "" {
		return []*metadata.SearchResult{}
	}

	nodes, err := html.ParseFragment(strings.NewReader(fragment), &html.Node{
		Type:     html.ElementNode,
		Data:     "div",
		DataAtom: atom.Div,
	})
	if err != nil {
		return []*metadata.SearchResult{}
	}

	collector := &dlsiteSearchCollector{
		byCode: make(map[string]*metadata.SearchResult),
		order:  make([]string, 0, dlsiteSearchLimit),
	}

	for _, node := range nodes {
		collector.walk(node, nil)
	}

	results := make([]*metadata.SearchResult, 0, min(len(collector.order), dlsiteSearchLimit))
	for _, code := range collector.order {
		result := collector.byCode[code]
		if result.Title == "" {
			continue
		}

		results = append(results, result)
		if len(results) >= dlsiteSearchLimit {
			break
		}
	}

	return results
}

func searchResultFromProduct(code string, result *metadata.Result) *metadata.SearchResult {
	out := &metadata.SearchResult{
		ID:       code,
		Language: "japanese",
	}

	if result != nil {
		if result.Title != nil {
			out.Title = *result.Title
		}

		if result.CoverURL != nil {
			out.CoverURL = *result.CoverURL
		}

		out.Tags = result.Tags
	}

	return out
}
