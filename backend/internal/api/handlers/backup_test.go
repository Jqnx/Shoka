package handlers

import (
	"Shoka/internal/api/response"
	"Shoka/internal/backup"
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

type backupHandlerEnv struct {
	dataDir string
	db      *sql.DB
	manager *backup.Manager
	handler *BackupHandler
}

func newBackupHandlerEnv(t *testing.T) *backupHandlerEnv {
	t.Helper()

	dataDir := t.TempDir()

	db, err := database.OpenPath(filepath.Join(dataDir, database.DatabaseFile))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })

	if _, err := db.ExecContext(t.Context(), `CREATE TABLE user (id TEXT PRIMARY KEY, name TEXT NOT NULL)`); err != nil {
		t.Fatalf("create user table: %v", err)
	}

	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate database: %v", err)
	}

	if _, err := db.ExecContext(t.Context(), `INSERT INTO user (id, name) VALUES ('user-1', 'Original')`); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	logger := slog.New(slog.DiscardHandler)
	manager := backup.NewManager(db, sqlc.New(db), dataDir, logger, nil)

	return &backupHandlerEnv{
		dataDir: dataDir,
		db:      db,
		manager: manager,
		handler: NewBackupHandler(manager, logger),
	}
}

func requestWithFilename(t *testing.T, method, target string, body io.Reader, filename string) *http.Request {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), method, target, body)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("filename", filename)

	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
}

func multipartUploadRequest(t *testing.T, field, filename string, data []byte) *http.Request {
	t.Helper()

	var body bytes.Buffer

	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}

	if _, err := part.Write(data); err != nil {
		t.Fatalf("write form file: %v", err)
	}

	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/admin/backups/restore", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())

	return req
}

func multipartUploadWithFieldRequest(t *testing.T, fieldName, fieldValue, fileField, filename string, data []byte) *http.Request {
	t.Helper()

	var body bytes.Buffer

	writer := multipart.NewWriter(&body)

	if err := writer.WriteField(fieldName, fieldValue); err != nil {
		t.Fatalf("write form field: %v", err)
	}

	part, err := writer.CreateFormFile(fileField, filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}

	if _, err := part.Write(data); err != nil {
		t.Fatalf("write form file: %v", err)
	}

	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/admin/backups/restore", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())

	return req
}

func assertNoPendingRestore(t *testing.T, env *backupHandlerEnv) {
	t.Helper()

	for _, name := range []string{"pending.tar.gz", "pending.json"} {
		if _, err := os.Stat(filepath.Join(env.dataDir, "restore", name)); !os.IsNotExist(err) {
			t.Fatalf("%s exists after cancel: %v", name, err)
		}
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/admin/backups", nil)
	rec := httptest.NewRecorder()
	env.handler.GetBackups(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET after cancel status = %d, want %d", rec.Code, http.StatusOK)
	}

	var listed BackupListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list after cancel: %v", err)
	}

	if listed.PendingRestore != nil {
		t.Fatalf("pending_restore after cancel = %+v, want nil", listed.PendingRestore)
	}
}

//nolint:gocyclo,paralleltest // Shares goose migration globals; table covers settings validation branches.
func TestBackupSettingsHandler(t *testing.T) {
	env := newBackupHandlerEnv(t)

	invalid := []struct {
		name string
		body string
	}{
		{name: "malformed json", body: `{"enabled":`},
		{name: "missing enabled", body: `{"schedule_hour":3,"interval_days":1,"retention_count":7}`},
		{name: "missing schedule hour", body: `{"enabled":true,"interval_days":1,"retention_count":7}`},
		{name: "missing interval", body: `{"enabled":true,"schedule_hour":3,"retention_count":7}`},
		{name: "missing retention", body: `{"enabled":true,"schedule_hour":3,"interval_days":1}`},
		{name: "hour negative", body: `{"enabled":true,"schedule_hour":-1,"interval_days":1,"retention_count":7}`},
		{name: "hour too high", body: `{"enabled":true,"schedule_hour":24,"interval_days":1,"retention_count":7}`},
		{name: "interval zero", body: `{"enabled":true,"schedule_hour":3,"interval_days":0,"retention_count":7}`},
		{name: "interval too high", body: `{"enabled":true,"schedule_hour":3,"interval_days":366,"retention_count":7}`},
		{name: "retention zero", body: `{"enabled":true,"schedule_hour":3,"interval_days":1,"retention_count":0}`},
		{name: "retention too high", body: `{"enabled":true,"schedule_hour":3,"interval_days":1,"retention_count":51}`},
	}

	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/admin/backups/settings", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")

			rec := httptest.NewRecorder()

			env.handler.UpdateBackupSettings(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
		})
	}

	oversized := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/admin/backups/settings", strings.NewReader(`{"enabled":true,"schedule_hour":4,"interval_days":7,"retention_count":5,"pad":"`+strings.Repeat("x", 5000)+`"}`))
	oversized.Header.Set("Content-Type", "application/json")

	oversizedRec := httptest.NewRecorder()
	env.handler.UpdateBackupSettings(oversizedRec, oversized)

	if oversizedRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized settings status = %d, want %d; body: %s", oversizedRec.Code, http.StatusRequestEntityTooLarge, oversizedRec.Body.String())
	}

	var oversizedErr response.Error
	if err := json.Unmarshal(oversizedRec.Body.Bytes(), &oversizedErr); err != nil {
		t.Fatalf("decode oversized settings error: %v", err)
	}

	if oversizedErr.Code != "payload_too_large" {
		t.Fatalf("oversized settings error code = %q, want payload_too_large", oversizedErr.Code)
	}

	valid := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/admin/backups/settings", strings.NewReader(`{"enabled":true,"schedule_hour":4,"interval_days":7,"retention_count":5}`))
	valid.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	env.handler.UpdateBackupSettings(rec, valid)

	if rec.Code != http.StatusOK {
		t.Fatalf("valid PUT status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var settings backup.Settings
	if err := json.Unmarshal(rec.Body.Bytes(), &settings); err != nil {
		t.Fatalf("decode settings: %v", err)
	}

	if !settings.Enabled || settings.ScheduleHour != 4 || settings.IntervalDays != 7 || settings.RetentionCount != 5 {
		t.Fatalf("settings = %+v, want enabled 4/7/5", settings)
	}

	if settings.NextRunAt == nil {
		t.Fatal("settings next_run_at is nil for enabled schedule")
	}

	listReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/admin/backups", nil)
	listRec := httptest.NewRecorder()
	env.handler.GetBackups(listRec, listReq)

	if listRec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want %d; body: %s", listRec.Code, http.StatusOK, listRec.Body.String())
	}

	var list BackupListResponse
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}

	if list.Settings.ScheduleHour != 4 || list.Settings.IntervalDays != 7 || list.Settings.RetentionCount != 5 {
		t.Fatalf("listed settings = %+v, want 4/7/5", list.Settings)
	}

	if list.Directory != env.manager.BackupDir() {
		t.Fatalf("directory = %q, want %q", list.Directory, env.manager.BackupDir())
	}

	if list.Backups == nil || len(list.Backups) != 0 {
		t.Fatalf("backups = %+v, want empty non-nil slice", list.Backups)
	}

	if list.PendingRestore != nil {
		t.Fatalf("pending_restore = %+v, want nil", list.PendingRestore)
	}

	if !strings.Contains(listRec.Body.String(), `"backups":[]`) {
		t.Fatalf("GET body = %s, want empty backups array", listRec.Body.String())
	}
}

//nolint:funlen,gocyclo,paralleltest // Shares goose migration globals; verifies every backup HTTP lifecycle step.
func TestBackupHandlerLifecycle(t *testing.T) {
	env := newBackupHandlerEnv(t)

	createReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/admin/backups", nil)
	createRec := httptest.NewRecorder()
	env.handler.CreateBackup(createRec, createReq)

	if createRec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want %d; body: %s", createRec.Code, http.StatusCreated, createRec.Body.String())
	}

	var info backup.Info
	if err := json.Unmarshal(createRec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode create response: %v", err)
	}

	backupPath := filepath.Join(env.manager.BackupDir(), info.Filename)

	backupBytes, err := os.ReadFile(backupPath) //nolint:gosec // Path lives under t.TempDir().
	if err != nil {
		t.Fatalf("read created backup: %v", err)
	}

	downloadReq := requestWithFilename(t, http.MethodGet, "/api/admin/backups/"+info.Filename, nil, info.Filename)
	downloadRec := httptest.NewRecorder()
	env.handler.DownloadBackup(downloadRec, downloadReq)

	if downloadRec.Code != http.StatusOK {
		t.Fatalf("download status = %d, want %d; body: %s", downloadRec.Code, http.StatusOK, downloadRec.Body.String())
	}

	if got := downloadRec.Header().Get("Content-Type"); got != "application/gzip" {
		t.Fatalf("content-type = %q, want application/gzip", got)
	}

	if got := downloadRec.Header().Get("Content-Disposition"); !strings.Contains(got, info.Filename) {
		t.Fatalf("content-disposition = %q, want filename", got)
	}

	if got := downloadRec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("cache-control = %q, want no-store", got)
	}

	if !bytes.Equal(downloadRec.Body.Bytes(), backupBytes) {
		t.Fatal("download body does not match backup file")
	}

	missing := "shoka-backup-20000101-000000Z.tar.gz"
	missingCases := []struct {
		name    string
		req     func() *http.Request
		handler func(http.ResponseWriter, *http.Request)
	}{
		{
			name: "download missing",
			req: func() *http.Request {
				return requestWithFilename(t, http.MethodGet, "/api/admin/backups/"+missing, nil, missing)
			},
			handler: env.handler.DownloadBackup,
		},
		{
			name: "download traversal",
			req: func() *http.Request {
				return requestWithFilename(t, http.MethodGet, "/api/admin/backups/..%2F..%2Fetc%2Fpasswd", nil, "../../etc/passwd")
			},
			handler: env.handler.DownloadBackup,
		},
		{
			name: "delete missing",
			req: func() *http.Request {
				return requestWithFilename(t, http.MethodDelete, "/api/admin/backups/"+missing, nil, missing)
			},
			handler: env.handler.DeleteBackup,
		},
		{
			name: "delete traversal",
			req: func() *http.Request {
				return requestWithFilename(t, http.MethodDelete, "/api/admin/backups/..%2F..%2Fetc%2Fpasswd", nil, "../../etc/passwd")
			},
			handler: env.handler.DeleteBackup,
		},
		{
			name: "stage existing missing",
			req: func() *http.Request {
				return requestWithFilename(t, http.MethodPost, "/api/admin/backups/"+missing+"/restore", nil, missing)
			},
			handler: env.handler.StageExistingRestore,
		},
		{
			name: "stage existing traversal",
			req: func() *http.Request {
				return requestWithFilename(t, http.MethodPost, "/api/admin/backups/..%2F..%2Fetc%2Fpasswd/restore", nil, "../../etc/passwd")
			},
			handler: env.handler.StageExistingRestore,
		},
	}

	for _, tt := range missingCases {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tt.handler(rec, tt.req())

			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusNotFound, rec.Body.String())
			}
		})
	}

	stageReq := requestWithFilename(t, http.MethodPost, "/api/admin/backups/"+info.Filename+"/restore", nil, info.Filename)
	stageRec := httptest.NewRecorder()
	env.handler.StageExistingRestore(stageRec, stageReq)

	if stageRec.Code != http.StatusOK {
		t.Fatalf("stage existing status = %d, want %d; body: %s", stageRec.Code, http.StatusOK, stageRec.Body.String())
	}

	var pending backup.PendingRestore
	if err := json.Unmarshal(stageRec.Body.Bytes(), &pending); err != nil {
		t.Fatalf("decode pending restore: %v", err)
	}

	if pending.Filename != info.Filename {
		t.Fatalf("pending filename = %q, want %q", pending.Filename, info.Filename)
	}

	getReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/admin/backups", nil)
	getRec := httptest.NewRecorder()
	env.handler.GetBackups(getRec, getReq)

	if getRec.Code != http.StatusOK {
		t.Fatalf("GET with pending status = %d, want %d", getRec.Code, http.StatusOK)
	}

	var withPending BackupListResponse
	if err := json.Unmarshal(getRec.Body.Bytes(), &withPending); err != nil {
		t.Fatalf("decode list with pending: %v", err)
	}

	if withPending.PendingRestore == nil || withPending.PendingRestore.Filename != info.Filename {
		t.Fatalf("pending_restore = %+v, want %s", withPending.PendingRestore, info.Filename)
	}

	cancelRec := httptest.NewRecorder()
	env.handler.CancelRestore(cancelRec, httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/admin/backups/restore", nil))

	if cancelRec.Code != http.StatusNoContent {
		t.Fatalf("cancel status = %d, want %d", cancelRec.Code, http.StatusNoContent)
	}

	assertNoPendingRestore(t, env)

	deleteReq := requestWithFilename(t, http.MethodDelete, "/api/admin/backups/"+info.Filename, nil, info.Filename)
	deleteRec := httptest.NewRecorder()
	env.handler.DeleteBackup(deleteRec, deleteReq)

	if deleteRec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want %d; body: %s", deleteRec.Code, http.StatusNoContent, deleteRec.Body.String())
	}

	if _, err := os.Stat(backupPath); !os.IsNotExist(err) {
		t.Fatalf("backup file still exists after delete: %v", err)
	}

	corruptName := "shoka-backup-20260101-000000Z.tar.gz"

	corruptPath := filepath.Join(env.manager.BackupDir(), corruptName)
	if err := os.WriteFile(corruptPath, []byte("not a tarball"), 0o600); err != nil {
		t.Fatalf("write corrupt backup: %v", err)
	}

	corruptReq := requestWithFilename(t, http.MethodPost, "/api/admin/backups/"+corruptName+"/restore", nil, corruptName)
	corruptRec := httptest.NewRecorder()
	env.handler.StageExistingRestore(corruptRec, corruptReq)

	if corruptRec.Code != http.StatusBadRequest {
		t.Fatalf("stage corrupt status = %d, want %d; body: %s", corruptRec.Code, http.StatusBadRequest, corruptRec.Body.String())
	}

	oversizedName := "shoka-backup-20260102-000000Z.tar.gz"

	oversizedPath := filepath.Join(env.manager.BackupDir(), oversizedName)

	oversizedFile, err := os.Create(oversizedPath) //nolint:gosec // Path lives under t.TempDir().
	if err != nil {
		t.Fatalf("create oversized backup: %v", err)
	}

	if err := oversizedFile.Truncate(backup.MaxArchiveBytes + 1); err != nil {
		_ = oversizedFile.Close()

		t.Fatalf("truncate oversized backup: %v", err)
	}

	if err := oversizedFile.Close(); err != nil {
		t.Fatalf("close oversized backup: %v", err)
	}

	oversizedReq := requestWithFilename(t, http.MethodPost, "/api/admin/backups/"+oversizedName+"/restore", nil, oversizedName)
	oversizedRec := httptest.NewRecorder()
	env.handler.StageExistingRestore(oversizedRec, oversizedReq)

	if oversizedRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("stage oversized status = %d, want %d; body: %s", oversizedRec.Code, http.StatusRequestEntityTooLarge, oversizedRec.Body.String())
	}
}

//nolint:paralleltest // Shares goose migration globals.
func TestBackupHandlerMultipartRestoreSkipsNonFilePart(t *testing.T) {
	env := newBackupHandlerEnv(t)

	info, err := env.manager.Create(t.Context())
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}

	validBytes, err := os.ReadFile(filepath.Join(env.manager.BackupDir(), info.Filename))
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}

	req := multipartUploadWithFieldRequest(t, "note", "ignored", "file", "restore.tar.gz", validBytes)
	rec := httptest.NewRecorder()
	env.handler.StageRestore(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var pending backup.PendingRestore
	if err := json.Unmarshal(rec.Body.Bytes(), &pending); err != nil {
		t.Fatalf("decode pending restore: %v", err)
	}

	if pending.Filename != "restore.tar.gz" {
		t.Fatalf("pending filename = %q, want restore.tar.gz", pending.Filename)
	}
}

//nolint:funlen,gocyclo,paralleltest // Shares goose migration globals; verifies all upload error branches.
func TestBackupHandlerMultipartRestore(t *testing.T) {
	env := newBackupHandlerEnv(t)

	info, err := env.manager.Create(t.Context())
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}

	validBytes, err := os.ReadFile(filepath.Join(env.manager.BackupDir(), info.Filename))
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}

	uploadReq := multipartUploadRequest(t, "file", "restore.tar.gz", validBytes)
	uploadRec := httptest.NewRecorder()
	env.handler.StageRestore(uploadRec, uploadReq)

	if uploadRec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, want %d; body: %s", uploadRec.Code, http.StatusOK, uploadRec.Body.String())
	}

	var pending backup.PendingRestore
	if err := json.Unmarshal(uploadRec.Body.Bytes(), &pending); err != nil {
		t.Fatalf("decode pending restore: %v", err)
	}

	if pending.Filename != "restore.tar.gz" {
		t.Fatalf("pending filename = %q, want restore.tar.gz", pending.Filename)
	}

	getReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/admin/backups", nil)
	getRec := httptest.NewRecorder()
	env.handler.GetBackups(getRec, getReq)

	var listed BackupListResponse
	if err := json.Unmarshal(getRec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}

	if listed.PendingRestore == nil || listed.PendingRestore.Filename != "restore.tar.gz" {
		t.Fatalf("pending_restore = %+v, want restore.tar.gz", listed.PendingRestore)
	}

	cancelRec := httptest.NewRecorder()
	env.handler.CancelRestore(cancelRec, httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/admin/backups/restore", nil))

	if cancelRec.Code != http.StatusNoContent {
		t.Fatalf("cancel status = %d, want %d", cancelRec.Code, http.StatusNoContent)
	}

	assertNoPendingRestore(t, env)

	invalidRec := httptest.NewRecorder()
	env.handler.StageRestore(invalidRec, multipartUploadRequest(t, "file", "bad.tar.gz", []byte("not a gzip stream")))

	if invalidRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid upload status = %d, want %d; body: %s", invalidRec.Code, http.StatusBadRequest, invalidRec.Body.String())
	}

	missingRec := httptest.NewRecorder()
	env.handler.StageRestore(missingRec, multipartUploadRequest(t, "other", "restore.tar.gz", validBytes))

	if missingRec.Code != http.StatusBadRequest {
		t.Fatalf("missing file status = %d, want %d; body: %s", missingRec.Code, http.StatusBadRequest, missingRec.Body.String())
	}

	notMultipartRec := httptest.NewRecorder()
	env.handler.StageRestore(notMultipartRec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/admin/backups/restore", strings.NewReader("not multipart")))

	if notMultipartRec.Code != http.StatusBadRequest {
		t.Fatalf("non-multipart status = %d, want %d; body: %s", notMultipartRec.Code, http.StatusBadRequest, notMultipartRec.Body.String())
	}

	var truncated bytes.Buffer

	truncatedWriter := multipart.NewWriter(&truncated)

	truncatedPart, err := truncatedWriter.CreateFormFile("file", "restore.tar.gz")
	if err != nil {
		t.Fatalf("create truncated form file: %v", err)
	}

	if _, err := truncatedPart.Write(validBytes); err != nil {
		t.Fatalf("write truncated archive: %v", err)
	}

	if err := truncatedWriter.Close(); err != nil {
		t.Fatalf("close truncated writer: %v", err)
	}

	truncatedBytes := truncated.Bytes()
	truncatedReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/admin/backups/restore", bytes.NewReader(truncatedBytes[:len(truncatedBytes)-12]))
	truncatedReq.Header.Set("Content-Type", truncatedWriter.FormDataContentType())

	truncatedRec := httptest.NewRecorder()
	env.handler.StageRestore(truncatedRec, truncatedReq)

	if truncatedRec.Code != http.StatusBadRequest {
		t.Fatalf("truncated upload status = %d, want %d; body: %s", truncatedRec.Code, http.StatusBadRequest, truncatedRec.Body.String())
	}

	var oversizedPrefix bytes.Buffer

	oversizedWriter := multipart.NewWriter(&oversizedPrefix)

	oversizedPart, err := oversizedWriter.CreateFormFile("file", "oversized.tar.gz")
	if err != nil {
		t.Fatalf("create oversized form file: %v", err)
	}

	if _, err := oversizedPart.Write([]byte("partial archive")); err != nil {
		t.Fatalf("write oversized archive prefix: %v", err)
	}

	oversizedReq := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/api/admin/backups/restore",
		&maxBytesErrorReader{prefix: append([]byte(nil), oversizedPrefix.Bytes()...)},
	)
	oversizedReq.Header.Set("Content-Type", oversizedWriter.FormDataContentType())

	oversizedRec := httptest.NewRecorder()
	env.handler.StageRestore(oversizedRec, oversizedReq)

	if oversizedRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized multipart status = %d, want %d; body: %s", oversizedRec.Code, http.StatusRequestEntityTooLarge, oversizedRec.Body.String())
	}
}

//nolint:paralleltest // Shares goose migration globals.
func TestBackupHandlerRestoreValidationOperationalError(t *testing.T) {
	env := newBackupHandlerEnv(t)

	info, err := env.manager.Create(t.Context())
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}

	validBytes, err := os.ReadFile(filepath.Join(env.manager.BackupDir(), info.Filename))
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}

	uploadReq := multipartUploadRequest(t, "file", "restore.tar.gz", validBytes)
	uploadCanceled, uploadCancel := context.WithCancel(uploadReq.Context())
	uploadCancel()

	uploadReq = uploadReq.WithContext(uploadCanceled)
	uploadRec := httptest.NewRecorder()
	env.handler.StageRestore(uploadRec, uploadReq)

	if uploadRec.Code != http.StatusInternalServerError {
		t.Fatalf("canceled upload status = %d, want %d; body: %s", uploadRec.Code, http.StatusInternalServerError, uploadRec.Body.String())
	}

	if strings.Contains(uploadRec.Body.String(), ".validate-") {
		t.Fatalf("canceled upload leaked validation path: %s", uploadRec.Body.String())
	}

	existingReq := requestWithFilename(t, http.MethodPost, "/api/admin/backups/"+info.Filename+"/restore", nil, info.Filename)
	existingCanceled, existingCancel := context.WithCancel(existingReq.Context())
	existingCancel()

	existingReq = existingReq.WithContext(existingCanceled)
	existingRec := httptest.NewRecorder()
	env.handler.StageExistingRestore(existingRec, existingReq)

	if existingRec.Code != http.StatusInternalServerError {
		t.Fatalf("canceled existing restore status = %d, want %d; body: %s", existingRec.Code, http.StatusInternalServerError, existingRec.Body.String())
	}

	if strings.Contains(existingRec.Body.String(), ".validate-") {
		t.Fatalf("canceled existing restore leaked validation path: %s", existingRec.Body.String())
	}
}

//nolint:paralleltest // Shares goose migration globals.
func TestBackupHandlerInvalidArchiveResponseHidesValidationTempFile(t *testing.T) {
	env := newBackupHandlerEnv(t)
	manifest := []byte(`{"format_version":1,"created_at":"2026-01-01T00:00:00Z","schema_version":1}`)

	var raw bytes.Buffer

	rawWriter := tar.NewWriter(&raw)

	if err := rawWriter.WriteHeader(&tar.Header{
		Name:     "manifest.json",
		Mode:     0o600,
		Size:     int64(len(manifest)),
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatalf("write manifest header: %v", err)
	}

	if _, err := rawWriter.Write(manifest); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	if err := rawWriter.WriteHeader(&tar.Header{
		Name:     "shoka.db",
		Mode:     0o600,
		Size:     100,
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatalf("write database header: %v", err)
	}

	if _, err := rawWriter.Write(bytes.Repeat([]byte("x"), 100)); err != nil {
		t.Fatalf("write database: %v", err)
	}

	if err := rawWriter.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}

	manifestBlocks := ((len(manifest) + 511) / 512) * 512
	dataOffset := 512 + manifestBlocks + 512
	truncatedTar := raw.Bytes()[:dataOffset+10]

	var compressed bytes.Buffer

	gz := gzip.NewWriter(&compressed)

	if _, err := gz.Write(truncatedTar); err != nil {
		t.Fatalf("compress truncated tar: %v", err)
	}

	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip writer: %v", err)
	}

	rec := httptest.NewRecorder()
	env.handler.StageRestore(rec, multipartUploadRequest(t, "file", "restore.tar.gz", compressed.Bytes()))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("truncated database archive status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	body := rec.Body.String()
	if strings.Contains(body, ".validate-") {
		t.Fatalf("invalid archive response leaked validation temp file: %s", body)
	}

	if !strings.Contains(body, "shoka.db") {
		t.Fatalf("invalid archive response = %s, want logical entry name", body)
	}
}

type maxBytesErrorReader struct {
	prefix []byte
}

func (r *maxBytesErrorReader) Read(p []byte) (int, error) {
	if len(r.prefix) > 0 {
		n := copy(p, r.prefix)
		r.prefix = r.prefix[n:]

		return n, nil
	}

	return 0, &http.MaxBytesError{Limit: 1}
}
