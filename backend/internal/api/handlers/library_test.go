package handlers

import (
	"Shoka/internal/database/sqlc"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	_ "github.com/mattn/go-sqlite3"
)

const testJaJPLocale = "ja_JP"

const librarySourceLocaleSchema = `
CREATE TABLE library_source (
    library_id TEXT NOT NULL,
    source TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 0,
    cookies TEXT,
    api_key TEXT,
    magazine_blocklist TEXT NOT NULL DEFAULT '[]',
    misc_blocklist TEXT NOT NULL DEFAULT '[]',
    priority INTEGER,
    locale TEXT NOT NULL DEFAULT 'en_US',
    PRIMARY KEY (library_id, source)
);
`

func TestUpdateLibrarySourceLocale(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		body          string
		initialLocale string
		wantStatus    int
		wantLocale    string
	}{
		{
			name:          "valid locale persists and returns",
			body:          `{"locale":"ja_JP"}`,
			initialLocale: "en_US",
			wantStatus:    http.StatusOK,
			wantLocale:    testJaJPLocale,
		},
		{
			name:          "trims valid locale",
			body:          `{"locale":" zh_TW "}`,
			initialLocale: "en_US",
			wantStatus:    http.StatusOK,
			wantLocale:    "zh_TW",
		},
		{
			name:          "invalid locale is rejected",
			body:          `{"locale":"xx_YY"}`,
			initialLocale: testJaJPLocale,
			wantStatus:    http.StatusBadRequest,
			wantLocale:    testJaJPLocale,
		},
		{
			name:          "omitted locale preserves stored value",
			body:          `{"enabled":false}`,
			initialLocale: testJaJPLocale,
			wantStatus:    http.StatusOK,
			wantLocale:    testJaJPLocale,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, err := sql.Open("sqlite3", ":memory:")
			if err != nil {
				t.Fatalf("open database: %v", err)
			}

			db.SetMaxOpenConns(1)
			t.Cleanup(func() { _ = db.Close() })

			ctx := context.Background()
			if _, err := db.ExecContext(ctx, librarySourceLocaleSchema); err != nil {
				t.Fatalf("create schema: %v", err)
			}

			if _, err := db.ExecContext(ctx, `
				INSERT INTO library_source
					(library_id, source, enabled, magazine_blocklist, misc_blocklist, locale)
				VALUES ('lib1', 'dlsite', 1, '[]', '[]', ?)
			`, tt.initialLocale); err != nil {
				t.Fatalf("seed library source: %v", err)
			}

			h := NewLibraryHandler(sqlc.New(db), db, nil, nil, nil, nil, slog.New(slog.DiscardHandler), nil)
			router := chi.NewRouter()
			router.Patch("/api/admin/libraries/{id}/sources/{source}", h.UpdateLibrarySource)

			req := httptest.NewRequestWithContext(
				ctx,
				http.MethodPatch,
				"/api/admin/libraries/lib1/sources/dlsite",
				strings.NewReader(tt.body),
			)
			req.Header.Set("content-type", "application/json")

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}

			var storedLocale string
			if err := db.QueryRowContext(
				ctx,
				"SELECT locale FROM library_source WHERE library_id = 'lib1' AND source = 'dlsite'",
			).Scan(&storedLocale); err != nil {
				t.Fatalf("read stored locale: %v", err)
			}

			if storedLocale != tt.wantLocale {
				t.Errorf("stored locale = %q, want %q", storedLocale, tt.wantLocale)
			}

			if tt.wantStatus == http.StatusOK {
				var body LibrarySourceResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("decode response: %v", err)
				}

				if body.Locale != tt.wantLocale {
					t.Errorf("response locale = %q, want %q", body.Locale, tt.wantLocale)
				}
			}
		})
	}
}

func TestParseDefaultAudioFolder(t *testing.T) {
	t.Parallel()

	audioLib := sqlc.Library{Type: "audio", DefaultAudioFolder: "SEなし"}
	doujinshiLib := sqlc.Library{Type: "doujinshi"}

	tests := []struct {
		name    string
		raw     *string
		current sqlc.Library
		want    string
		ok      bool
	}{
		{"omitted keeps stored", nil, audioLib, "SEなし", true},
		{"trims", new("  SEあり "), audioLib, "SEあり", true},
		{"accepts nested path", new("01_WAV/SEなし"), audioLib, "01_WAV/SEなし", true},
		{"clears", new(""), audioLib, "", true},
		{"rejects absolute path", new("/SEなし"), audioLib, "", false},
		{"rejects backslash", new(`01_WAV\SEなし`), audioLib, "", false},
		{"rejects dot", new("."), audioLib, "", false},
		{"rejects parent reference", new(".."), audioLib, "", false},
		{"rejects traversal inside", new("01_WAV/../SEなし"), audioLib, "", false},
		{"rejects empty segment", new("01_WAV//SEなし"), audioLib, "", false},
		{"rejects trailing separator", new("01_WAV/SEなし/"), audioLib, "", false},
		{"non-audio empty is harmless", new(""), doujinshiLib, "", true},
		{"rejects value on non-audio", new("SEなし"), doujinshiLib, "", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := httptest.NewRecorder()

			got, ok := parseDefaultAudioFolder(w, tc.raw, tc.current)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (status %d)", ok, tc.ok, w.Code)
			}

			if got != tc.want {
				t.Errorf("folder = %q, want %q", got, tc.want)
			}

			if !ok && w.Code != 400 {
				t.Errorf("status = %d, want 400", w.Code)
			}
		})
	}
}
