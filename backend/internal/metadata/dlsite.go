package metadata

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	httpScheme  = "http"
	httpsScheme = "https"
)

// dlsiteCodePattern matches an RJ/VJ/BJ product code with its 6-8 digit
// number. \b keeps it from matching a longer alphanumeric run.
var dlsiteCodePattern = regexp.MustCompile(`(?i)\b(RJ|VJ|BJ)\d{6,8}\b`)

// ErrDLsiteNotFound reports a product code DLsite no longer serves. Sources
// return it so callers can distinguish "no such work" from a transport error.
var ErrDLsiteNotFound = errors.New("dlsite product not found")

// DLsiteDefaultLocale is the locale used when a library has no valid
// configured locale. DLsite localizes official genre and work-type labels in
// this locale.
const DLsiteDefaultLocale = "en_US"

var dlsiteLocales = map[string]struct{}{
	"en_US": {},
	"ja_JP": {},
	"zh_CN": {},
	"zh_TW": {},
	"ko_KR": {},
	"es_ES": {},
	"de_DE": {},
}

// ValidDLsiteLocale reports whether locale is one DLsite accepts.
func ValidDLsiteLocale(locale string) bool {
	_, ok := dlsiteLocales[locale]

	return ok
}

// NormalizeDLsiteLocale returns locale when DLsite accepts it, otherwise the
// default English locale.
func NormalizeDLsiteLocale(locale string) string {
	locale = strings.TrimSpace(locale)
	if ValidDLsiteLocale(locale) {
		return locale
	}

	return DLsiteDefaultLocale
}

const (
	dlsiteCoverHost     = "img.dlsite.jp"
	dlsiteCoverMaxBytes = 10 << 20
	dlsiteCoverTimeout  = 20 * time.Second
)

// NormalizeDLsiteStoreURL accepts a DLsite product-page URL and returns it
// with an https scheme. Only the work pages on dlsite.com are accepted.
func NormalizeDLsiteStoreURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}

	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", false
	}

	if u.Scheme != httpScheme && u.Scheme != httpsScheme {
		return "", false
	}

	if !strings.EqualFold(u.Host, "dlsite.com") && !strings.EqualFold(u.Host, "www.dlsite.com") {
		return "", false
	}

	if !strings.Contains(u.Path, "/work/") {
		return "", false
	}

	u.Scheme = httpsScheme
	u.Host = "www.dlsite.com"

	return u.String(), true
}

// DLsiteStoreURL returns the first product-page URL in result, normalized.
func DLsiteStoreURL(result *Result) string {
	if result == nil {
		return ""
	}

	for _, raw := range result.URLs {
		if storeURL, ok := NormalizeDLsiteStoreURL(raw); ok {
			return storeURL
		}
	}

	return ""
}

// ExtractDLsiteCode returns the first product code in s, uppercased.
func ExtractDLsiteCode(s string) (string, bool) {
	match := dlsiteCodePattern.FindString(s)
	if match == "" {
		return "", false
	}

	return strings.ToUpper(match), true
}

// NormalizeDLsiteCoverURL accepts a protocol-relative or http(s) image URL on
// img.dlsite.jp and returns it with an https scheme.
func NormalizeDLsiteCoverURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}

	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}

	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", false
	}

	if u.Scheme != httpScheme && u.Scheme != httpsScheme {
		return "", false
	}

	if !strings.EqualFold(u.Host, dlsiteCoverHost) {
		return "", false
	}

	u.Scheme = httpsScheme
	u.Host = dlsiteCoverHost

	return u.String(), true
}

// DownloadDLsiteCover fetches a normalized DLsite cover with a 20s timeout and
// a 10 MiB cap. It rejects an initial URL or redirect whose host is not
// img.dlsite.jp.
func DownloadDLsiteCover(ctx context.Context, rawURL string) ([]byte, error) {
	normalized, ok := NormalizeDLsiteCoverURL(rawURL)
	if !ok {
		return nil, fmt.Errorf("invalid dlsite cover url: %q", rawURL)
	}

	client := &http.Client{
		Timeout: dlsiteCoverTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}

			if req.URL.Scheme != httpScheme && req.URL.Scheme != httpsScheme {
				return fmt.Errorf("dlsite cover redirect to unsupported scheme: %s", req.URL.Scheme)
			}

			if !strings.EqualFold(req.URL.Host, dlsiteCoverHost) {
				return fmt.Errorf("dlsite cover redirect to unexpected host: %s", req.URL.Host)
			}

			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, normalized, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "image/*")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download dlsite cover: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download dlsite cover: unexpected status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, dlsiteCoverMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read dlsite cover: %w", err)
	}

	if len(data) > dlsiteCoverMaxBytes {
		return nil, fmt.Errorf("dlsite cover exceeds %d bytes", dlsiteCoverMaxBytes)
	}

	if len(data) == 0 {
		return nil, errors.New("dlsite cover is empty")
	}

	return data, nil
}
