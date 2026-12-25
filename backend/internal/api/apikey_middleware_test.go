package api

import (
	"Shoka/internal/auth"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

func addUser(t *testing.T, db *sql.DB, userID string, role any, banned bool) {
	t.Helper()

	if _, err := db.ExecContext(t.Context(),
		`INSERT INTO user (id, role, banned) VALUES (?, ?, ?)`, userID, role, banned,
	); err != nil {
		t.Fatalf("insert user: %v", err)
	}
}

func addAPIKey(t *testing.T, db *sql.DB, token, userID string, scopes []string, expiresAt *time.Time) {
	t.Helper()

	scopesJSON, err := json.Marshal(scopes)
	if err != nil {
		t.Fatalf("marshal scopes: %v", err)
	}

	hash := auth.HashAPIKeyToken(token)
	prefix := token[:min(len(token), auth.APIKeyPrefixLength)]

	if _, err := db.ExecContext(t.Context(), `
		INSERT INTO api_key (id, user_id, name, prefix, key_hash, scopes, expires_at)
		VALUES (?, ?, 'test', ?, ?, ?, ?)
	`, "key-"+hash[:12], userID, prefix, hash, string(scopesJSON), expiresAt); err != nil {
		t.Fatalf("insert api key: %v", err)
	}
}

func newTestAPIKeyToken(t *testing.T) string {
	t.Helper()

	token, _, _, err := auth.NewAPIKeyToken()
	if err != nil {
		t.Fatalf("generate api key token: %v", err)
	}

	return token
}

func apiKeyMethodRouter(db *sql.DB) http.Handler {
	r := chi.NewRouter()
	r.Use(authMiddleware(db))
	r.Get("/", teapotHandler)
	r.Head("/", teapotHandler)
	r.Post("/", teapotHandler)
	r.Put("/", teapotHandler)

	return r
}

func TestAuthMiddlewareAPIKeyScopes(t *testing.T) {
	t.Parallel()

	past := time.Now().Add(-time.Hour)

	tests := []struct {
		name      string
		scopes    []string
		method    string
		role      any
		banned    bool
		expiresAt *time.Time
		addKey    bool
		deleteKey bool
		want      int
		wantBody  string
	}{
		{
			name: "read allows GET", scopes: []string{auth.APIScopeRead},
			method: http.MethodGet, role: auth.RoleAdmin, addKey: true, want: http.StatusTeapot,
		},
		{
			name: "read allows HEAD", scopes: []string{auth.APIScopeRead},
			method: http.MethodHead, role: auth.RoleAdmin, addKey: true, want: http.StatusTeapot,
		},
		{
			name: "read rejects POST", scopes: []string{auth.APIScopeRead},
			method: http.MethodPost, role: auth.RoleAdmin, addKey: true,
			want: http.StatusForbidden, wantBody: "api key lacks required scope",
		},
		{
			name: "write allows POST", scopes: []string{auth.APIScopeWrite},
			method: http.MethodPost, role: auth.RoleAdmin, addKey: true, want: http.StatusTeapot,
		},
		{
			name: "write rejects GET", scopes: []string{auth.APIScopeWrite},
			method: http.MethodGet, role: auth.RoleAdmin, addKey: true,
			want: http.StatusForbidden, wantBody: "api key lacks required scope",
		},
		{
			name: "read and write allows PUT", scopes: []string{auth.APIScopeRead, auth.APIScopeWrite},
			method: http.MethodPut, role: auth.RoleAdmin, addKey: true, want: http.StatusTeapot,
		},
		{
			name: "expired key is rejected", scopes: []string{auth.APIScopeRead},
			method: http.MethodGet, role: auth.RoleAdmin, expiresAt: &past, addKey: true,
			want: http.StatusUnauthorized,
		},
		{
			name: "deleted key is rejected", scopes: []string{auth.APIScopeRead},
			method: http.MethodGet, role: auth.RoleAdmin, addKey: true, deleteKey: true,
			want: http.StatusUnauthorized,
		},
		{
			name: "unknown key is rejected", scopes: []string{auth.APIScopeRead},
			method: http.MethodGet, role: auth.RoleAdmin,
			want: http.StatusUnauthorized,
		},
		{
			name: "banned owner is rejected", scopes: []string{auth.APIScopeRead},
			method: http.MethodGet, role: auth.RoleAdmin, banned: true, addKey: true,
			want: http.StatusForbidden, wantBody: "account is banned",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := newAuthDB(t)
			addUser(t, db, "u1", tt.role, tt.banned)
			token := newTestAPIKeyToken(t)

			if tt.addKey {
				addAPIKey(t, db, token, "u1", tt.scopes, tt.expiresAt)

				if tt.deleteKey {
					if _, err := db.ExecContext(t.Context(),
						`DELETE FROM api_key WHERE user_id = ?`, "u1",
					); err != nil {
						t.Fatalf("delete api key: %v", err)
					}
				}
			}

			req := httptest.NewRequestWithContext(t.Context(), tt.method, "/", nil)
			req.Header.Set("Authorization", "Bearer "+token)

			rec := httptest.NewRecorder()
			apiKeyMethodRouter(db).ServeHTTP(rec, req)

			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d; body: %s", rec.Code, tt.want, rec.Body.String())
			}

			if tt.wantBody != "" && !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Errorf("body = %q, want it to contain %q", rec.Body.String(), tt.wantBody)
			}
		})
	}
}

func TestAuthMiddlewareAPIKeyStillEnforcesOwnerRole(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		role string
		want int
	}{
		{name: "admin key reaches guarded route", role: auth.RoleAdmin, want: http.StatusTeapot},
		{name: "user key is denied guarded route", role: auth.RoleUser, want: http.StatusForbidden},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := newAuthDB(t)
			addUser(t, db, "u1", tt.role, false)
			token := newTestAPIKeyToken(t)
			addAPIKey(t, db, token, "u1", []string{auth.APIScopeRead, auth.APIScopeWrite}, nil)

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+token)

			rec := httptest.NewRecorder()
			guardedRouter(db, auth.ArchiveUpdate).ServeHTTP(rec, req)

			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d; body: %s", rec.Code, tt.want, rec.Body.String())
			}
		})
	}
}

func TestAuthMiddlewareAPIKeyInheritsLibraryScope(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		role             string
		grants           []string
		wantUnrestricted bool
		wantAllows       []string
		wantDenies       []string
	}{
		{
			name:             "non-admin inherits library access",
			role:             auth.RoleUser,
			grants:           []string{testLibraryA},
			wantUnrestricted: false,
			wantAllows:       []string{testLibraryA},
			wantDenies:       []string{testLibraryB},
		},
		{
			name:             "admin is unrestricted",
			role:             auth.RoleAdmin,
			wantUnrestricted: true,
			wantAllows:       []string{testLibraryA, testLibraryB},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := newAuthDB(t)
			addUser(t, db, "u1", tt.role, false)
			token := newTestAPIKeyToken(t)
			addAPIKey(t, db, token, "u1", []string{auth.APIScopeRead}, nil)

			for _, libraryID := range tt.grants {
				if _, err := db.ExecContext(t.Context(),
					`INSERT INTO library_access (user_id, library_id) VALUES (?, ?)`, "u1", libraryID,
				); err != nil {
					t.Fatalf("insert grant: %v", err)
				}
			}

			r := chi.NewRouter()
			r.Use(authMiddleware(db))
			r.Get("/", func(w http.ResponseWriter, req *http.Request) {
				scope := auth.LibraryScopeFromContext(req.Context())
				if scope.Unrestricted() != tt.wantUnrestricted {
					t.Errorf("unrestricted = %v, want %v", scope.Unrestricted(), tt.wantUnrestricted)
				}

				for _, id := range tt.wantAllows {
					if !scope.Allows(id) {
						t.Errorf("scope should allow %q", id)
					}
				}

				for _, id := range tt.wantDenies {
					if scope.Allows(id) {
						t.Errorf("scope should deny %q", id)
					}
				}

				w.WriteHeader(http.StatusTeapot)
			})

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+token)

			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusTeapot {
				t.Errorf("status = %d, want %d; body: %s", rec.Code, http.StatusTeapot, rec.Body.String())
			}
		})
	}
}

func TestRequireSessionRejectsAPIKeys(t *testing.T) {
	t.Parallel()

	sessionOnlyRouter := func(db *sql.DB) http.Handler {
		r := chi.NewRouter()
		r.Use(authMiddleware(db))
		r.With(requireSession).Get("/", teapotHandler)

		return r
	}

	t.Run("api key is forbidden", func(t *testing.T) {
		t.Parallel()

		db := newAuthDB(t)
		addUser(t, db, "u1", auth.RoleAdmin, false)
		token := newTestAPIKeyToken(t)
		addAPIKey(t, db, token, "u1", []string{auth.APIScopeRead, auth.APIScopeWrite}, nil)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+token)

		rec := httptest.NewRecorder()
		sessionOnlyRouter(db).ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
		}

		if !strings.Contains(rec.Body.String(), "api keys cannot manage api keys") {
			t.Errorf("body = %q, want refusing message", rec.Body.String())
		}
	})

	t.Run("session cookie is allowed", func(t *testing.T) {
		t.Parallel()

		db := newAuthDB(t)
		addSession(t, db, testToken, "u1", auth.RoleAdmin, false, time.Now().Add(time.Hour))

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		req.AddCookie(sessionCookie("better-auth.session_token"))

		rec := httptest.NewRecorder()
		sessionOnlyRouter(db).ServeHTTP(rec, req)

		if rec.Code != http.StatusTeapot {
			t.Errorf("status = %d, want %d; body: %s", rec.Code, http.StatusTeapot, rec.Body.String())
		}
	})
}
