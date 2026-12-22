package handlers

import (
	"Shoka/internal/api/response"
	"Shoka/internal/backup"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"

	"github.com/go-chi/chi/v5"
)

const backupSettingsBodyLimit = 4096

// BackupHandler exposes backup creation, download, deletion, scheduling, and
// staged restore endpoints.
type BackupHandler struct {
	Manager *backup.Manager
	Log     *slog.Logger
}

// BackupListResponse is the admin backup overview payload.
type BackupListResponse struct {
	Settings       backup.Settings        `json:"settings"`
	Backups        []backup.Info          `json:"backups"`
	PendingRestore *backup.PendingRestore `json:"pending_restore"`
	Directory      string                 `json:"directory"`
}

// UpdateBackupSettingsRequest is the JSON body accepted by PUT
// /api/admin/backups/settings.
type UpdateBackupSettingsRequest struct {
	Enabled        *bool `json:"enabled"`
	ScheduleHour   *int  `json:"schedule_hour"`
	IntervalDays   *int  `json:"interval_days"`
	RetentionCount *int  `json:"retention_count"`
}

// NewBackupHandler returns a BackupHandler backed by manager.
func NewBackupHandler(manager *backup.Manager, logger *slog.Logger) *BackupHandler {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &BackupHandler{
		Manager: manager,
		Log:     logger.With("handler", "backup"),
	}
}

// GetBackups godoc
//
//	@Summary		List backups and settings
//	@Description	Returns scheduled-backup settings, existing backup archives newest first, any staged restore, and the backup directory path.
//	@Tags			admin
//	@Produce		json
//	@Success		200	{object}	BackupListResponse
//	@Failure		403	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/admin/backups [get]
func (h *BackupHandler) GetBackups(w http.ResponseWriter, r *http.Request) {
	settings, err := h.Manager.Settings(r.Context())
	if err != nil {
		h.Log.Error("load backup settings failed", "error", err)
		response.InternalError(w, "failed to load backup settings")

		return
	}

	backups, pending, err := h.Manager.List(r.Context())
	if err != nil {
		h.Log.Error("list backups failed", "error", err)
		response.InternalError(w, "failed to list backups")

		return
	}

	if backups == nil {
		backups = []backup.Info{}
	}

	response.JSON(w, http.StatusOK, BackupListResponse{
		Settings:       settings,
		Backups:        backups,
		PendingRestore: pending,
		Directory:      h.Manager.BackupDir(),
	})
}

// CreateBackup godoc
//
//	@Summary		Create a backup now
//	@Description	Writes a tar.gz archive containing a SQLite snapshot, config.yaml, and uploaded avatars, then prunes backups beyond the retention setting.
//	@Tags			admin
//	@Produce		json
//	@Success		201	{object}	backup.Info
//	@Failure		403	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/admin/backups [post]
func (h *BackupHandler) CreateBackup(w http.ResponseWriter, r *http.Request) {
	info, err := h.Manager.Create(r.Context())
	if err != nil {
		h.Log.Error("create backup failed", "error", err)
		response.InternalError(w, "failed to create backup")

		return
	}

	response.JSON(w, http.StatusCreated, info)
}

// UpdateBackupSettings godoc
//
//	@Summary		Update scheduled-backup settings
//	@Tags			admin
//	@Accept			json
//	@Produce		json
//	@Param			settings	body		UpdateBackupSettingsRequest	true	"Backup schedule settings"
//	@Success		200			{object}	backup.Settings
//	@Failure		400			{object}	response.Error
//	@Failure		403			{object}	response.Error
//	@Failure		413			{object}	response.Error
//	@Failure		500			{object}	response.Error
//	@Router			/api/admin/backups/settings [put]
func (h *BackupHandler) UpdateBackupSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, backupSettingsBodyLimit)

	var req UpdateBackupSettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		if requestTooLarge(err) {
			response.PayloadTooLarge(w, "settings payload too large")

			return
		}

		response.BadRequest(w, "invalid settings payload")

		return
	}

	enabled, scheduleHour, intervalDays, retentionCount, message := validateUpdateBackupSettingsRequest(req)
	if message != "" {
		response.BadRequest(w, message)

		return
	}

	settings, err := h.Manager.UpdateSettings(r.Context(), enabled, scheduleHour, intervalDays, retentionCount)
	if err != nil {
		h.Log.Error("update backup settings failed", "error", err)
		response.InternalError(w, "failed to update backup settings")

		return
	}

	response.JSON(w, http.StatusOK, settings)
}

func validateUpdateBackupSettingsRequest(req UpdateBackupSettingsRequest) (bool, int, int, int, string) {
	switch {
	case req.Enabled == nil:
		return false, 0, 0, 0, "enabled is required"
	case req.ScheduleHour == nil:
		return false, 0, 0, 0, "schedule_hour is required"
	case req.IntervalDays == nil:
		return false, 0, 0, 0, "interval_days is required"
	case req.RetentionCount == nil:
		return false, 0, 0, 0, "retention_count is required"
	}

	if *req.ScheduleHour < 0 || *req.ScheduleHour > 23 {
		return false, 0, 0, 0, "schedule_hour must be between 0 and 23"
	}

	if *req.IntervalDays < 1 || *req.IntervalDays > 365 {
		return false, 0, 0, 0, "interval_days must be between 1 and 365"
	}

	if *req.RetentionCount < 1 || *req.RetentionCount > 50 {
		return false, 0, 0, 0, "retention_count must be between 1 and 50"
	}

	return *req.Enabled, *req.ScheduleHour, *req.IntervalDays, *req.RetentionCount, ""
}

func requestTooLarge(err error) bool {
	var maxBytesErr *http.MaxBytesError

	return errors.Is(err, backup.ErrArchiveTooLarge) || errors.As(err, &maxBytesErr)
}

func (h *BackupHandler) readRestoreUpload(w http.ResponseWriter, r *http.Request) (backup.PendingRestore, int, string) {
	r.Body = http.MaxBytesReader(w, r.Body, backup.MaxArchiveBytes+(1<<20))

	reader, err := r.MultipartReader()
	if err != nil {
		return backup.PendingRestore{}, http.StatusBadRequest, "expected a multipart form upload"
	}

	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return backup.PendingRestore{}, http.StatusBadRequest, "missing file upload"
		}

		if err != nil {
			if requestTooLarge(err) {
				return backup.PendingRestore{}, http.StatusRequestEntityTooLarge, "backup archive exceeds the upload size limit"
			}

			return backup.PendingRestore{}, http.StatusBadRequest, "failed to read upload"
		}

		if part.FormName() != "file" {
			_ = part.Close()
			continue
		}

		if part.FileName() == "" {
			_ = part.Close()

			return backup.PendingRestore{}, http.StatusBadRequest, "missing file upload"
		}

		pending, stageErr := h.Manager.StageRestore(r.Context(), part, part.FileName())
		_ = part.Close()

		if stageErr != nil {
			if requestTooLarge(stageErr) {
				return backup.PendingRestore{}, http.StatusRequestEntityTooLarge, "backup archive exceeds the upload size limit"
			}

			if errors.Is(stageErr, backup.ErrInvalidArchive) {
				h.Log.Warn("rejected invalid restore archive", "error", stageErr)

				return backup.PendingRestore{}, http.StatusBadRequest, backup.InvalidArchiveMessage(stageErr)
			}

			if errors.Is(stageErr, io.ErrUnexpectedEOF) {
				return backup.PendingRestore{}, http.StatusBadRequest, "failed to read upload"
			}

			h.Log.Error("stage uploaded restore failed", "error", stageErr)

			return backup.PendingRestore{}, http.StatusInternalServerError, "failed to stage restore"
		}

		return pending, 0, ""
	}
}

// StageRestore godoc
//
//	@Summary		Upload and stage a restore
//	@Description	Validates an uploaded backup archive and stages it to replace the database, config.yaml, and avatars on the next restart. An existing pending restore is left untouched if validation fails.
//	@Tags			admin
//	@Accept			mpfd
//	@Produce		json
//	@Param			file	formData	file	true	"Backup archive (.tar.gz)"
//	@Success		200		{object}	backup.PendingRestore
//	@Failure		400		{object}	response.Error
//	@Failure		403		{object}	response.Error
//	@Failure		413		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/admin/backups/restore [post]
func (h *BackupHandler) StageRestore(w http.ResponseWriter, r *http.Request) {
	pending, status, message := h.readRestoreUpload(w, r)
	if status != 0 {
		switch status {
		case http.StatusInternalServerError:
			response.InternalError(w, message)
		case http.StatusRequestEntityTooLarge:
			response.PayloadTooLarge(w, message)
		default:
			response.BadRequest(w, message)
		}

		return
	}

	response.JSON(w, http.StatusOK, pending)
}

// StageExistingRestore godoc
//
//	@Summary		Stage an existing backup for restore
//	@Description	Stages one of the stored backup archives to be applied on the next restart.
//	@Tags			admin
//	@Produce		json
//	@Param			filename	path		string	true	"Backup filename"
//	@Success		200			{object}	backup.PendingRestore
//	@Failure		400			{object}	response.Error
//	@Failure		403			{object}	response.Error
//	@Failure		404			{object}	response.Error
//	@Failure		413			{object}	response.Error
//	@Failure		500			{object}	response.Error
//	@Router			/api/admin/backups/{filename}/restore [post]
func (h *BackupHandler) StageExistingRestore(w http.ResponseWriter, r *http.Request) {
	filename := chi.URLParam(r, "filename")

	pending, err := h.Manager.StageExistingRestore(r.Context(), filename)
	if err != nil {
		switch {
		case errors.Is(err, backup.ErrInvalidFilename), errors.Is(err, fs.ErrNotExist):
			response.NotFound(w, "backup not found")
		case errors.Is(err, backup.ErrArchiveTooLarge):
			response.PayloadTooLarge(w, "backup archive exceeds the restore size limit")
		case errors.Is(err, backup.ErrInvalidArchive):
			h.Log.Warn("rejected invalid stored backup", "filename", filename, "error", err)
			response.BadRequest(w, backup.InvalidArchiveMessage(err))
		default:
			h.Log.Error("stage stored restore failed", "filename", filename, "error", err)
			response.InternalError(w, "failed to stage restore")
		}

		return
	}

	response.JSON(w, http.StatusOK, pending)
}

// CancelRestore godoc
//
//	@Summary		Cancel a staged restore
//	@Tags			admin
//	@Success		204
//	@Failure		403	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/admin/backups/restore [delete]
func (h *BackupHandler) CancelRestore(w http.ResponseWriter, r *http.Request) {
	if _, err := h.Manager.CancelRestore(r.Context()); err != nil {
		h.Log.Error("cancel staged restore failed", "error", err)
		response.InternalError(w, "failed to cancel staged restore")

		return
	}

	response.NoContent(w)
}

// DownloadBackup godoc
//
//	@Summary		Download a backup archive
//	@Tags			admin
//	@Produce		application/gzip
//	@Param			filename	path	string	true	"Backup filename"
//	@Success		200
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/admin/backups/{filename} [get]
func (h *BackupHandler) DownloadBackup(w http.ResponseWriter, r *http.Request) {
	filename := chi.URLParam(r, "filename")

	backupPath, err := h.Manager.BackupPath(filename)
	if err != nil {
		response.NotFound(w, "backup not found")

		return
	}

	f, err := os.Open(backupPath) //nolint:gosec // Filename is validated against the backup naming pattern.
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			response.NotFound(w, "backup not found")

			return
		}

		h.Log.Error("open backup failed", "filename", filename, "error", err)
		response.InternalError(w, "failed to download backup")

		return
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		h.Log.Error("stat backup failed", "filename", filename, "error", err)
		response.InternalError(w, "failed to download backup")

		return
	}

	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")

	http.ServeContent(w, r, filename, info.ModTime(), f)
}

// DeleteBackup godoc
//
//	@Summary		Delete a backup archive
//	@Tags			admin
//	@Param			filename	path	string	true	"Backup filename"
//	@Success		204
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/admin/backups/{filename} [delete]
func (h *BackupHandler) DeleteBackup(w http.ResponseWriter, r *http.Request) {
	filename := chi.URLParam(r, "filename")
	if err := h.Manager.Delete(r.Context(), filename); err != nil {
		if errors.Is(err, backup.ErrInvalidFilename) || errors.Is(err, fs.ErrNotExist) {
			response.NotFound(w, "backup not found")

			return
		}

		h.Log.Error("delete backup failed", "filename", filename, "error", err)
		response.InternalError(w, "failed to delete backup")

		return
	}

	response.NoContent(w)
}
