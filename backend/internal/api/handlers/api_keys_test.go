package handlers

import (
	"Shoka/internal/activity"
	"Shoka/internal/auth"
	"Shoka/internal/database/sqlc"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	_ "github.com/mattn/go-sqlite3"
)

// Mirrors the tables the API key handler touches. Inline rather than
// database.Migrate because the migration runner expects the frontend-owned
// user table and FTS5.
const testHandlerSchema = `
CREATE TABLE user (id TEXT PRIMARY KEY);

CREATE TABLE api_key (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    name TEXT NOT NULL,
    prefix TEXT NOT NULL,
    key_hash TEXT NOT NULL UNIQUE,
    scopes TEXT NOT NULL,
    expires_at DATETIME,
    created_at DATETIME NOT NULL DEFAULT (datetime('now')),
    FOREIGN KEY (user_id) REFERENCES user (id) ON DELETE CASCADE
);

CREATE TABLE activity_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    created_at DATETIME NOT NULL DEFAULT (datetime('now')),
    severity TEXT NOT NULL CHECK (severity IN ('info', 'warning', 'error')),
    category TEXT NOT NULL,
    event_type TEXT NOT NULL,
    message TEXT NOT NULL,
    user_id TEXT,
    actor_name TEXT NOT NULL DEFAULT ''
);
`

func newAPIKeysTestServer(t *testing.T) (http.Handler, *sql.DB) {
	t.Helper()

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(t.Context(), testHandlerSchema); err != nil {
		t.Fatalf("schema: %v", err)
	}

	logger := slog.New(slog.DiscardHandler)
	queries := sqlc.New(db)
	h := NewAPIKeysHandler(queries, logger, activity.NewRecorder(queries, 0, logger))

	r := chi.NewRouter()
	r.Get("/api/api-keys", h.ListAPIKeys)
	r.Post("/api/api-keys", h.CreateAPIKey)
	r.Delete("/api/api-keys/{id}", h.RevokeAPIKey)

	return r, db
}

func apiKeysRequest(t *testing.T, h http.Handler, userID, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}

	req := httptest.NewRequestWithContext(
		auth.WithUserID(t.Context(), userID), method, target, reader,
	)
	if body != "" {
		req.Header.Set("content-type", "application/json")
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

func decodeCreatedAPIKey(t *testing.T, rec *httptest.ResponseRecorder) (CreateAPIKeyResponse, map[string]any) {
	t.Helper()

	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201; body: %s", rec.Code, rec.Body.String())
	}

	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw create response: %v", err)
	}

	var created CreateAPIKeyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}

	return created, raw
}

func createAPIKeyForTest(t *testing.T, h http.Handler, userID, name string) CreateAPIKeyResponse {
	t.Helper()

	rec := apiKeysRequest(t, h, userID, http.MethodPost, "/api/api-keys",
		fmt.Sprintf(`{"name":%q,"scopes":["read"]}`, name))
	created, _ := decodeCreatedAPIKey(t, rec)

	return created
}

func assertStoredAPIKey(t *testing.T, db *sql.DB, created CreateAPIKeyResponse, userID string) {
	t.Helper()

	var storedHash, storedScopes, storedUser string
	if err := db.QueryRowContext(t.Context(),
		`SELECT key_hash, scopes, user_id FROM api_key WHERE id = ?`, created.ID,
	).Scan(&storedHash, &storedScopes, &storedUser); err != nil {
		t.Fatalf("query stored key: %v", err)
	}

	if storedHash != auth.HashAPIKeyToken(created.Key) {
		t.Errorf("stored hash = %q, want %q", storedHash, auth.HashAPIKeyToken(created.Key))
	}

	if storedScopes != `["read"]` {
		t.Errorf("stored scopes = %q, want %q", storedScopes, `["read"]`)
	}

	if storedUser != userID {
		t.Errorf("stored user = %q, want %q", storedUser, userID)
	}
}

func assertLatestActivity(t *testing.T, db *sql.DB, userID, eventType, wantMessage string) {
	t.Helper()

	var gotType, gotMessage string

	err := db.QueryRowContext(t.Context(), `
		SELECT event_type, message FROM activity_log
		WHERE user_id = ? AND event_type = ?
		ORDER BY id DESC LIMIT 1
	`, userID, eventType).Scan(&gotType, &gotMessage)
	if err != nil {
		t.Fatalf("query activity %s: %v", eventType, err)
	}

	if gotType != eventType || gotMessage != wantMessage {
		t.Errorf("activity = (%q, %q), want (%q, %q)", gotType, gotMessage, eventType, wantMessage)
	}
}

func assertListHasNoSecrets(t *testing.T, body []byte) {
	t.Helper()

	var raw struct {
		Keys []map[string]any `json:"keys"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("decode raw list: %v", err)
	}

	for _, item := range raw.Keys {
		if _, ok := item["key"]; ok {
			t.Error("list response must not include plaintext key")
		}

		if _, ok := item["key_hash"]; ok {
			t.Error("list response must not include key_hash")
		}
	}
}

func apiKeysByID(keys []APIKeyResponse) map[string]APIKeyResponse {
	byID := make(map[string]APIKeyResponse, len(keys))
	for _, key := range keys {
		byID[key.ID] = key
	}

	return byID
}

func TestCreateAPIKey(t *testing.T) {
	t.Parallel()

	h, db := newAPIKeysTestServer(t)
	created, raw := decodeCreatedAPIKey(t,
		apiKeysRequest(t, h, "user1", http.MethodPost, "/api/api-keys",
			`{"name":"Dashboard","scopes":["read"],"expires_at":null}`))

	if _, ok := raw["key_hash"]; ok {
		t.Error("create response must not include key_hash")
	}

	if !strings.HasPrefix(created.Key, auth.APIKeyTokenPrefix) {
		t.Errorf("key = %q, want prefix %q", created.Key, auth.APIKeyTokenPrefix)
	}

	if len(created.Key) != len(auth.APIKeyTokenPrefix)+43 {
		t.Errorf("len(key) = %d, want %d", len(created.Key), len(auth.APIKeyTokenPrefix)+43)
	}

	if created.Prefix != created.Key[:auth.APIKeyPrefixLength] {
		t.Errorf("prefix = %q, want %q", created.Prefix, created.Key[:auth.APIKeyPrefixLength])
	}

	if created.Name != "Dashboard" {
		t.Errorf("name = %q, want %q", created.Name, "Dashboard")
	}

	if !slices.Equal(created.Scopes, []string{auth.APIScopeRead}) {
		t.Errorf("scopes = %v, want [read]", created.Scopes)
	}

	if created.ExpiresAt != nil {
		t.Errorf("expires_at = %v, want nil", created.ExpiresAt)
	}

	if created.CreatedAt.IsZero() {
		t.Error("created_at should be set")
	}

	assertStoredAPIKey(t, db, created, "user1")
	assertLatestActivity(t, db, "user1", activity.EventAuthAPIKeyCreated, `Created API key "Dashboard"`)
}

func TestListAPIKeys(t *testing.T) {
	t.Parallel()

	h, db := newAPIKeysTestServer(t)
	created := createAPIKeyForTest(t, h, "user1", "Dashboard")

	if _, err := db.ExecContext(t.Context(), `
		INSERT INTO api_key (id, user_id, name, prefix, key_hash, scopes, expires_at)
		VALUES ('expired', 'user1', 'Old', 'shoka_old', 'expired-hash', '["read"]', datetime('now', '-1 hour'))
	`); err != nil {
		t.Fatalf("insert expired key: %v", err)
	}

	listRec := apiKeysRequest(t, h, "user1", http.MethodGet, "/api/api-keys", "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200; body: %s", listRec.Code, listRec.Body.String())
	}

	assertListHasNoSecrets(t, listRec.Body.Bytes())

	var list APIKeyListResponse
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list response: %v", err)
	}

	if len(list.Keys) != 2 {
		t.Fatalf("list returned %d keys, want 2 (including expired): %v", len(list.Keys), list.Keys)
	}

	byID := apiKeysByID(list.Keys)

	listed, ok := byID[created.ID]
	if !ok {
		t.Fatalf("list is missing created key %q", created.ID)
	}

	if listed.Prefix != created.Prefix || listed.Name != created.Name ||
		!slices.Equal(listed.Scopes, created.Scopes) {
		t.Errorf("listed key = %+v, want metadata of created key", listed)
	}

	expiredKey, ok := byID["expired"]
	if !ok {
		t.Fatal("list is missing expired key")
	}

	if expiredKey.ExpiresAt == nil || !expiredKey.ExpiresAt.Before(time.Now()) {
		t.Errorf("expired key expires_at = %v, want a past time", expiredKey.ExpiresAt)
	}
}

func TestListAPIKeysEmpty(t *testing.T) {
	t.Parallel()

	h, _ := newAPIKeysTestServer(t)

	emptyRec := apiKeysRequest(t, h, "user2", http.MethodGet, "/api/api-keys", "")
	if emptyRec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", emptyRec.Code)
	}

	var empty APIKeyListResponse
	if err := json.Unmarshal(emptyRec.Body.Bytes(), &empty); err != nil {
		t.Fatalf("decode empty list: %v", err)
	}

	if empty.Keys == nil || len(empty.Keys) != 0 {
		t.Errorf("empty list keys = %#v, want non-nil empty slice", empty.Keys)
	}
}

func TestCreateAPIKeyWithExpiry(t *testing.T) {
	t.Parallel()

	h, db := newAPIKeysTestServer(t)
	future := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)

	rec := apiKeysRequest(t, h, "user1", http.MethodPost, "/api/api-keys",
		fmt.Sprintf(`{"name":"Expiring","scopes":["write","read","read"],"expires_at":%q}`,
			future.Format(time.RFC3339)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body: %s", rec.Code, rec.Body.String())
	}

	var created CreateAPIKeyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if created.ExpiresAt == nil || !created.ExpiresAt.Equal(future) {
		t.Errorf("expires_at = %v, want %v", created.ExpiresAt, future)
	}

	if !slices.Equal(created.Scopes, []string{auth.APIScopeRead, auth.APIScopeWrite}) {
		t.Errorf("scopes = %v, want canonical [read write]", created.Scopes)
	}

	var storedScopes string
	if err := db.QueryRowContext(t.Context(),
		`SELECT scopes FROM api_key WHERE id = ?`, created.ID,
	).Scan(&storedScopes); err != nil {
		t.Fatalf("query stored scopes: %v", err)
	}

	if storedScopes != `["read","write"]` {
		t.Errorf("stored scopes = %q, want canonical JSON", storedScopes)
	}
}

func TestRevokeAPIKey(t *testing.T) {
	t.Parallel()

	h, db := newAPIKeysTestServer(t)
	first := createAPIKeyForTest(t, h, "user1", "First")
	other := createAPIKeyForTest(t, h, "user2", "Other")

	rec := apiKeysRequest(t, h, "user1", http.MethodDelete, "/api/api-keys/"+first.ID, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("revoke status = %d, want 204; body: %s", rec.Code, rec.Body.String())
	}

	if rec.Body.Len() != 0 {
		t.Errorf("revoke body = %q, want empty", rec.Body.String())
	}

	var count int
	if err := db.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM api_key WHERE id = ?`, first.ID,
	).Scan(&count); err != nil {
		t.Fatalf("count revoked key: %v", err)
	}

	if count != 0 {
		t.Errorf("revoked key rows = %d, want 0", count)
	}

	assertLatestActivity(t, db, "user1", activity.EventAuthAPIKeyRevoked, `Revoked API key "First"`)

	secondRec := apiKeysRequest(t, h, "user1", http.MethodDelete, "/api/api-keys/"+first.ID, "")
	if secondRec.Code != http.StatusNotFound {
		t.Errorf("second revoke status = %d, want 404", secondRec.Code)
	}

	foreignRec := apiKeysRequest(t, h, "user1", http.MethodDelete, "/api/api-keys/"+other.ID, "")
	if foreignRec.Code != http.StatusNotFound {
		t.Errorf("foreign revoke status = %d, want 404", foreignRec.Code)
	}

	if err := db.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM api_key WHERE id = ?`, other.ID,
	).Scan(&count); err != nil {
		t.Fatalf("count foreign key: %v", err)
	}

	if count != 1 {
		t.Errorf("foreign key rows = %d, want 1", count)
	}
}

func TestCreateAPIKeyValidation(t *testing.T) {
	t.Parallel()

	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	tests := []struct {
		name string
		body string
	}{
		{name: "invalid json", body: `{`},
		{name: "empty name", body: `{"name":"   ","scopes":["read"]}`},
		{
			name: "name too long",
			body: fmt.Sprintf(`{"name":%q,"scopes":["read"]}`, strings.Repeat("a", 65)),
		},
		{name: "empty scopes", body: `{"name":"Test","scopes":[]}`},
		{name: "missing scopes", body: `{"name":"Test"}`},
		{name: "unknown scope", body: `{"name":"Test","scopes":["admin"]}`},
		{name: "mixed unknown scope", body: `{"name":"Test","scopes":["read","admin"]}`},
		{
			name: "malformed expiry",
			body: `{"name":"Test","scopes":["read"],"expires_at":"tomorrow"}`,
		},
		{
			name: "past expiry",
			body: fmt.Sprintf(`{"name":"Test","scopes":["read"],"expires_at":%q}`, past),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h, db := newAPIKeysTestServer(t)

			rec := apiKeysRequest(t, h, "user1", http.MethodPost, "/api/api-keys", tt.body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400; body: %s", rec.Code, rec.Body.String())
			}

			var count int
			if err := db.QueryRowContext(t.Context(),
				`SELECT COUNT(*) FROM api_key`,
			).Scan(&count); err != nil {
				t.Fatalf("count api keys: %v", err)
			}

			if count != 0 {
				t.Errorf("api_key rows = %d, want 0", count)
			}
		})
	}
}
