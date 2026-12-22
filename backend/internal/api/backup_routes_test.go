package api

import (
	"Shoka/internal/api/handlers"
	"Shoka/internal/auth"
	"Shoka/internal/backup"
	"Shoka/internal/database/sqlc"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

//nolint:funlen,paralleltest // Mounts sequential requests against the shared auth fixture DB.
func TestBackupRoutesEnforcePermissions(t *testing.T) {
	db := newAuthDB(t)
	ctx := t.Context()

	if _, err := db.ExecContext(ctx, `
		CREATE TABLE backup_settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			enabled BOOLEAN NOT NULL DEFAULT FALSE,
			schedule_hour INTEGER NOT NULL DEFAULT 3,
			interval_days INTEGER NOT NULL DEFAULT 1,
			retention_count INTEGER NOT NULL DEFAULT 7,
			last_run_at DATETIME,
			next_run_at DATETIME
		);
		INSERT INTO backup_settings (id) VALUES (1);
		CREATE TABLE goose_db_version (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			version_id INTEGER NOT NULL,
			is_applied BOOLEAN NOT NULL,
			tstamp DATETIME
		);
		INSERT INTO goose_db_version (version_id, is_applied, tstamp) VALUES (58, 1, CURRENT_TIMESTAMP);
	`); err != nil {
		t.Fatalf("prepare backup tables: %v", err)
	}

	expires := time.Now().Add(time.Hour)
	addSession(t, db, "admin-token", "admin-user", auth.RoleAdmin, false, expires)
	addSession(t, db, "user-token", "normal-user", auth.RoleUser, false, expires)

	logger := slog.New(slog.DiscardHandler)
	manager := backup.NewManager(db, sqlc.New(db), t.TempDir(), logger, nil)
	h := apiHandlers{backup: handlers.NewBackupHandler(manager, logger)}

	router := chi.NewRouter()
	router.Group(func(r chi.Router) {
		r.Use(authMiddleware(db))
		mountAdminRoutes(r, h)
	})

	tests := []struct {
		name        string
		method      string
		target      string
		body        string
		adminStatus int
	}{
		{
			name:        "list backups",
			method:      http.MethodGet,
			target:      "/api/admin/backups",
			adminStatus: http.StatusOK,
		},
		{
			name:        "create backup",
			method:      http.MethodPost,
			target:      "/api/admin/backups",
			adminStatus: http.StatusCreated,
		},
		{
			name:        "update settings",
			method:      http.MethodPut,
			target:      "/api/admin/backups/settings",
			body:        `{"enabled":false,"schedule_hour":3,"interval_days":1,"retention_count":7}`,
			adminStatus: http.StatusOK,
		},
		{
			name:        "stage upload missing multipart",
			method:      http.MethodPost,
			target:      "/api/admin/backups/restore",
			adminStatus: http.StatusBadRequest,
		},
		{
			name:        "cancel restore",
			method:      http.MethodDelete,
			target:      "/api/admin/backups/restore",
			adminStatus: http.StatusNoContent,
		},
		{
			name:        "download invalid filename",
			method:      http.MethodGet,
			target:      "/api/admin/backups/not-a-backup",
			adminStatus: http.StatusNotFound,
		},
		{
			name:        "delete invalid filename",
			method:      http.MethodDelete,
			target:      "/api/admin/backups/not-a-backup",
			adminStatus: http.StatusNotFound,
		},
		{
			name:        "stage existing invalid filename",
			method:      http.MethodPost,
			target:      "/api/admin/backups/not-a-backup/restore",
			adminStatus: http.StatusNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := func(token string) *httptest.ResponseRecorder {
				req := httptest.NewRequestWithContext(ctx, tt.method, tt.target, strings.NewReader(tt.body))

				if tt.body != "" {
					req.Header.Set("Content-Type", "application/json")
				}

				if token != "" {
					req.Header.Set("Authorization", "Bearer "+token)
				}

				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)

				return rec
			}

			if rec := request(""); rec.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated status = %d, want %d; body: %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
			}

			if rec := request("user-token"); rec.Code != http.StatusForbidden {
				t.Fatalf("user status = %d, want %d; body: %s", rec.Code, http.StatusForbidden, rec.Body.String())
			}

			if rec := request("admin-token"); rec.Code != tt.adminStatus {
				t.Fatalf("admin status = %d, want %d; body: %s", rec.Code, tt.adminStatus, rec.Body.String())
			}
		})
	}
}
