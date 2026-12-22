// Package backup creates, validates, schedules, and restores Shoka backups of
// the SQLite database, config.yaml, and uploaded avatars.
package backup

import (
	"Shoka/internal/activity"
	"Shoka/internal/database/sqlc"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	schedulerTick         = time.Minute
	defaultRetentionCount = 7
	minScheduleHour       = 0
	maxScheduleHour       = 23
	minIntervalDays       = 1
	maxIntervalDays       = 365
	minRetentionCount     = 1
	maxRetentionCount     = 50
)

// Manager owns the backup directory, staged restore directory, and scheduled
// backup loop.
type Manager struct {
	db             *sql.DB
	queries        *sqlc.Queries
	dataDir        string
	backupDir      string
	restoreDir     string
	log            *slog.Logger
	activity       *activity.Recorder
	mu             sync.Mutex
	pendingNextRun *time.Time
}

// NewManager returns a Manager rooted at dataDir. Backup and restore files
// live in dataDir/backups and dataDir/restore.
func NewManager(db *sql.DB, queries *sqlc.Queries, dataDir string, log *slog.Logger, recorder *activity.Recorder) *Manager {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}

	return &Manager{
		db:         db,
		queries:    queries,
		dataDir:    dataDir,
		backupDir:  filepath.Join(dataDir, "backups"),
		restoreDir: filepath.Join(dataDir, "restore"),
		log:        log.With("component", "backup_manager"),
		activity:   recorder,
	}
}

// BackupDir returns the directory where backup archives are stored.
func (m *Manager) BackupDir() string {
	return m.backupDir
}

// Start launches the scheduler goroutine. Stop by cancelling ctx.
func (m *Manager) Start(ctx context.Context) {
	go m.runScheduler(ctx)
}

func (m *Manager) runScheduler(ctx context.Context) {
	ticker := time.NewTicker(schedulerTick)
	defer ticker.Stop()

	m.log.Info("backup scheduler started", "tick", schedulerTick)

	for {
		select {
		case <-ctx.Done():
			m.log.Info("backup scheduler stopped")
			return
		case <-ticker.C:
			m.runScheduled(ctx)
		}
	}
}

func (m *Manager) runScheduled(ctx context.Context) {
	m.runScheduledAt(ctx, time.Now())
}

func (m *Manager) runScheduledAt(ctx context.Context, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.pendingNextRun != nil {
		if err := m.queries.SetNextBackupRun(ctx, m.pendingNextRun); err != nil {
			m.log.Error("failed to retry advancing next backup run", "error", err)

			return
		}

		m.pendingNextRun = nil
	}

	settings, err := m.Settings(ctx)
	if err != nil {
		m.log.Error("failed to load backup settings", "error", err)
		return
	}

	if !settings.Enabled {
		return
	}

	if settings.NextRunAt == nil {
		next := firstScheduledRun(now, settings.ScheduleHour).UTC()
		if err := m.queries.SetNextBackupRun(ctx, &next); err != nil {
			m.log.Error("failed to initialize next backup run", "error", err)
		}

		return
	}

	if !settingsDue(settings, now) {
		return
	}

	next := nextScheduledRun(*settings.NextRunAt, now, settings.IntervalDays).UTC()

	if _, err := m.createLocked(ctx); err != nil {
		m.log.Error("scheduled backup failed", "error", err)
	}

	if ctx.Err() != nil {
		m.log.Warn("scheduled backup interrupted; leaving next run unchanged", "error", ctx.Err())

		return
	}

	if err := m.queries.SetNextBackupRun(ctx, &next); err != nil {
		m.log.Error("failed to advance next backup run", "error", err)
		m.pendingNextRun = &next
	}
}

func settingsDue(settings Settings, now time.Time) bool {
	if !settings.Enabled || settings.NextRunAt == nil {
		return false
	}

	return !now.Before(*settings.NextRunAt)
}

func firstScheduledRun(now time.Time, hour int) time.Time {
	now = now.UTC()

	next := time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, time.UTC)
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}

	return next
}

func nextScheduledRun(anchor, now time.Time, intervalDays int) time.Time {
	now = now.UTC()

	next := anchor.UTC()
	for !next.After(now) {
		next = next.AddDate(0, 0, intervalDays)
	}

	return next
}

func settingsFromRow(row sqlc.BackupSetting) Settings {
	return Settings{
		Enabled:        row.Enabled,
		ScheduleHour:   int(row.ScheduleHour),
		IntervalDays:   int(row.IntervalDays),
		RetentionCount: int(row.RetentionCount),
		LastRunAt:      row.LastRunAt,
		NextRunAt:      row.NextRunAt,
	}
}

func validateSettings(scheduleHour, intervalDays, retentionCount int) error {
	if scheduleHour < minScheduleHour || scheduleHour > maxScheduleHour {
		return fmt.Errorf("schedule_hour must be between %d and %d", minScheduleHour, maxScheduleHour)
	}

	if intervalDays < minIntervalDays || intervalDays > maxIntervalDays {
		return fmt.Errorf("interval_days must be between %d and %d", minIntervalDays, maxIntervalDays)
	}

	if retentionCount < minRetentionCount || retentionCount > maxRetentionCount {
		return fmt.Errorf("retention_count must be between %d and %d", minRetentionCount, maxRetentionCount)
	}

	return nil
}

// Settings reads the persisted scheduled-backup settings.
func (m *Manager) Settings(ctx context.Context) (Settings, error) {
	row, err := m.queries.GetBackupSettings(ctx)
	if err != nil {
		return Settings{}, fmt.Errorf("read backup settings: %w", err)
	}

	return settingsFromRow(row), nil
}

// UpdateSettings persists scheduled-backup settings without changing last_run_at.
func (m *Manager) UpdateSettings(ctx context.Context, enabled bool, scheduleHour, intervalDays, retentionCount int) (Settings, error) {
	if err := validateSettings(scheduleHour, intervalDays, retentionCount); err != nil {
		return Settings{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	current, err := m.Settings(ctx)
	if err != nil {
		return Settings{}, fmt.Errorf("read backup settings: %w", err)
	}

	var nextRunAt *time.Time

	if enabled {
		if current.Enabled && current.NextRunAt != nil && current.ScheduleHour == scheduleHour && current.IntervalDays == intervalDays {
			next := *current.NextRunAt
			nextRunAt = &next
		} else {
			next := firstScheduledRun(time.Now(), scheduleHour).UTC()
			nextRunAt = &next
		}
	}

	err = m.queries.UpdateBackupSettings(ctx, sqlc.UpdateBackupSettingsParams{
		Enabled:        enabled,
		ScheduleHour:   int64(scheduleHour),
		IntervalDays:   int64(intervalDays),
		RetentionCount: int64(retentionCount),
		NextRunAt:      nextRunAt,
	})
	if err != nil {
		return Settings{}, fmt.Errorf("update backup settings: %w", err)
	}

	m.pendingNextRun = nil

	return m.Settings(ctx)
}

func (m *Manager) listBackupInfos() ([]Info, error) {
	entries, err := os.ReadDir(m.backupDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []Info{}, nil
		}

		return nil, fmt.Errorf("read backup directory: %w", err)
	}

	backups := make([]Info, 0, len(entries))

	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 || !backupFilenamePattern.MatchString(entry.Name()) {
			continue
		}

		info, err := entry.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}

			return nil, fmt.Errorf("stat backup %s: %w", entry.Name(), err)
		}

		if !info.Mode().IsRegular() {
			continue
		}

		backups = append(backups, Info{
			Filename:  entry.Name(),
			SizeBytes: info.Size(),
			CreatedAt: backupCreatedAt(entry.Name(), info.ModTime()),
		})
	}

	sort.Slice(backups, func(i, j int) bool {
		if !backups[i].CreatedAt.Equal(backups[j].CreatedAt) {
			return backups[i].CreatedAt.After(backups[j].CreatedAt)
		}

		left, right := backupSuffix(backups[i].Filename), backupSuffix(backups[j].Filename)
		if left != right {
			return left > right
		}

		return backups[i].Filename > backups[j].Filename
	})

	return backups, nil
}

func backupSuffix(name string) int {
	if !backupFilenamePattern.MatchString(name) {
		return 0
	}

	trimmed := strings.TrimSuffix(name, ".tar.gz")
	tail := trimmed[strings.Index(trimmed, "Z")+1:]

	if tail == "" {
		return 0
	}

	suffix, err := strconv.Atoi(strings.TrimPrefix(tail, "-"))
	if err != nil {
		return 0
	}

	return suffix
}

// List returns backups newest-first and the currently staged restore, if any.
func (m *Manager) List(_ context.Context) ([]Info, *PendingRestore, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	backups, err := m.listBackupInfos()
	if err != nil {
		return nil, nil, err
	}

	pending, err := readPendingRestore(m.restoreDir)
	if err != nil {
		return nil, nil, err
	}

	return backups, pending, nil
}

// BackupPath resolves a validated backup filename to its path on disk.
func (m *Manager) BackupPath(filename string) (string, error) {
	if !backupFilenamePattern.MatchString(filename) {
		return "", fmt.Errorf("%w: %q", ErrInvalidFilename, filename)
	}

	return filepath.Join(m.backupDir, filename), nil
}

// Delete removes one backup archive and records the action.
func (m *Manager) Delete(ctx context.Context, filename string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	backupPath, err := m.BackupPath(filename)
	if err != nil {
		return err
	}

	if err := os.Remove(backupPath); err != nil {
		return err
	}

	if err := syncDirectory(m.backupDir); err != nil {
		return fmt.Errorf("sync backup directory: %w", err)
	}

	m.activity.Record(ctx, activity.SeverityInfo, activity.EventMaintenanceBackupDeleted, "Deleted backup "+filename)

	return nil
}

func (m *Manager) pruneBackups(ctx context.Context) {
	retention := defaultRetentionCount

	settings, err := m.Settings(ctx)
	if err == nil {
		retention = settings.RetentionCount
	} else if !errors.Is(err, sql.ErrNoRows) {
		m.log.Warn("failed to read backup retention, skipping prune", "error", err)

		return
	}

	if retention < minRetentionCount {
		retention = defaultRetentionCount
	}

	backups, err := m.listBackupInfos()
	if err != nil {
		m.log.Error("failed to list backups for retention", "error", err)
		return
	}

	removed := false

	for i := retention; i < len(backups); i++ {
		if err := os.Remove(filepath.Join(m.backupDir, backups[i].Filename)); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				m.log.Error("failed to remove expired backup", "filename", backups[i].Filename, "error", err)
			}

			continue
		}

		removed = true
	}

	if removed {
		if err := syncDirectory(m.backupDir); err != nil {
			m.log.Error("failed to sync backup directory after pruning", "error", err)
		}
	}
}

// Create writes a new backup archive, prunes old backups, and records the run
// attempt even when creation fails.
func (m *Manager) Create(ctx context.Context) (Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.createLocked(ctx)
}

func (m *Manager) createLocked(ctx context.Context) (Info, error) {
	info, err := createArchive(ctx, m.db, m.dataDir, m.backupDir, time.Now().UTC())
	if err == nil {
		m.pruneBackups(ctx)
	}

	markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	if markErr := m.queries.MarkBackupRun(markCtx); markErr != nil {
		m.log.Error("failed to mark backup run", "error", markErr)
	}

	if err != nil {
		m.activity.Record(ctx, activity.SeverityError, activity.EventMaintenanceBackupFailed, fmt.Sprintf("Backup failed: %v", err))
		return Info{}, err
	}

	m.activity.Record(ctx, activity.SeverityInfo, activity.EventMaintenanceBackupCreated, "Created backup "+info.Filename)

	return info, nil
}

func sanitizeDisplayName(name string) string {
	normalized := path.Base(strings.ReplaceAll(name, "\\", "/"))

	var b strings.Builder

	for _, r := range normalized {
		if unicode.IsControl(r) {
			continue
		}

		if b.Len()+utf8.RuneLen(r) > 255 {
			break
		}

		b.WriteRune(r)
	}

	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" || cleaned == "." || cleaned == "/" {
		return "uploaded-backup.tar.gz"
	}

	return cleaned
}

func (m *Manager) stageStream(ctx context.Context, src io.Reader, displayName string) (PendingRestore, string, error) {
	if err := ensureDirectory(m.restoreDir, 0o700); err != nil {
		return PendingRestore{}, "", fmt.Errorf("create restore directory: %w", err)
	}

	tmp, err := os.CreateTemp(m.restoreDir, "upload-*.tmp")
	if err != nil {
		return PendingRestore{}, "", fmt.Errorf("create upload temp file: %w", err)
	}

	tmpPath := tmp.Name()
	cleanup := true

	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	written, copyErr := io.Copy(tmp, io.LimitReader(src, MaxArchiveBytes+1))

	var syncErr error
	if copyErr == nil {
		syncErr = tmp.Sync()
	}

	closeErr := tmp.Close()

	if copyErr != nil {
		return PendingRestore{}, "", fmt.Errorf("upload backup archive: %w", copyErr)
	}

	if written > MaxArchiveBytes {
		return PendingRestore{}, "", ErrArchiveTooLarge
	}

	if syncErr != nil {
		return PendingRestore{}, "", fmt.Errorf("sync backup upload: %w", syncErr)
	}

	if closeErr != nil {
		return PendingRestore{}, "", fmt.Errorf("close backup upload: %w", closeErr)
	}

	if _, err := validateArchive(ctx, tmpPath, m.restoreDir); err != nil {
		return PendingRestore{}, "", err
	}

	pending := PendingRestore{
		Filename: sanitizeDisplayName(displayName),
		StagedAt: time.Now().UTC().Truncate(time.Second),
	}

	cleanup = false

	return pending, tmpPath, nil
}

func (m *Manager) publishStagedRestore(ctx context.Context, pending PendingRestore, archiveTmp string) (PendingRestore, error) {
	jsonTmp, err := writeJSONTemp(m.restoreDir, pending)
	if err != nil {
		return PendingRestore{}, err
	}
	defer func() { _ = os.Remove(jsonTmp) }()

	m.mu.Lock()
	err = swapPendingFiles(m.restoreDir, archiveTmp, jsonTmp)
	m.mu.Unlock()

	if err != nil {
		return PendingRestore{}, err
	}

	if err := removeSafetyBackupMarker(m.restoreDir); err != nil {
		m.log.Warn("failed to clear pre-restore safety backup marker", "error", err)
	}

	m.activity.Record(ctx, activity.SeverityInfo, activity.EventMaintenanceBackupRestoreStaged, fmt.Sprintf("Staged restore from %s; restart Shoka to apply", pending.Filename))

	return pending, nil
}

func swapPendingFiles(restoreDir, archiveTmp, metadataTmp string) error {
	oldDir, err := os.MkdirTemp(restoreDir, "stage-old-*")
	if err != nil {
		return fmt.Errorf("create pending backup directory: %w", err)
	}

	removeOldDir := true

	defer func() {
		if removeOldDir {
			_ = os.RemoveAll(oldDir)
		}
	}()

	archiveDst := filepath.Join(restoreDir, pendingArchiveName)
	metadataDst := filepath.Join(restoreDir, pendingMetadataName)
	oldArchive := filepath.Join(oldDir, pendingArchiveName)
	oldMetadata := filepath.Join(oldDir, pendingMetadataName)

	movedArchive, err := moveIfExists(archiveDst, oldArchive)
	if err != nil {
		return fmt.Errorf("move old pending archive: %w", err)
	}

	movedMetadata, err := moveIfExists(metadataDst, oldMetadata)
	if err != nil {
		restoreErr := restorePendingFiles(oldArchive, metadataDst, movedArchive, movedMetadata)
		if restoreErr != nil {
			removeOldDir = false

			return errors.Join(fmt.Errorf("move old pending metadata: %w", err), restoreErr)
		}

		return fmt.Errorf("move old pending metadata: %w", err)
	}

	if err := os.Rename(archiveTmp, archiveDst); err != nil {
		restoreErr := restorePendingFiles(oldArchive, metadataDst, movedArchive, movedMetadata)
		if restoreErr != nil {
			removeOldDir = false

			return errors.Join(fmt.Errorf("stage pending archive: %w", err), restoreErr)
		}

		return fmt.Errorf("stage pending archive: %w", err)
	}

	if err := os.Rename(metadataTmp, metadataDst); err != nil {
		errs := []error{fmt.Errorf("stage pending metadata: %w", err)}
		if rollbackErr := rollbackPendingPublication(archiveDst, metadataDst, oldArchive, movedArchive, movedMetadata, &removeOldDir); rollbackErr != nil {
			errs = append(errs, rollbackErr)
		}

		return errors.Join(errs...)
	}

	if err := syncDirectory(restoreDir); err != nil {
		errs := []error{fmt.Errorf("sync pending restore directory: %w", err)}
		if rollbackErr := rollbackPendingPublication(archiveDst, metadataDst, oldArchive, movedArchive, movedMetadata, &removeOldDir); rollbackErr != nil {
			errs = append(errs, rollbackErr)
		}

		return errors.Join(errs...)
	}

	return nil
}

func rollbackPendingPublication(archiveDst, metadataDst, oldArchive string, movedArchive, movedMetadata bool, removeOldDir *bool) error {
	var errs []error

	for _, path := range []string{archiveDst, metadataDst} {
		if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove staged %s: %w", filepath.Base(path), removeErr))
			*removeOldDir = false
		}
	}

	if restoreErr := restorePendingFiles(oldArchive, metadataDst, movedArchive, movedMetadata); restoreErr != nil {
		errs = append(errs, restoreErr)
		*removeOldDir = false
	}

	return errors.Join(errs...)
}

func restorePendingFiles(oldArchive, metadataDst string, movedArchive, movedMetadata bool) error {
	return restorePendingFilesWithSync(oldArchive, metadataDst, movedArchive, movedMetadata, syncDirectory)
}

func restorePendingFilesWithSync(oldArchive, metadataDst string, movedArchive, movedMetadata bool, syncDir func(string) error) error {
	var errs []error

	if movedArchive {
		if err := os.Rename(oldArchive, filepath.Join(filepath.Dir(metadataDst), pendingArchiveName)); err != nil {
			errs = append(errs, fmt.Errorf("restore previous pending archive: %w", err))
		}
	}

	if movedMetadata {
		if err := os.Rename(filepath.Join(filepath.Dir(oldArchive), pendingMetadataName), metadataDst); err != nil {
			errs = append(errs, fmt.Errorf("restore previous pending metadata: %w", err))
		}
	}

	if len(errs) == 0 && (movedArchive || movedMetadata) {
		if err := syncDir(filepath.Dir(metadataDst)); err != nil {
			errs = append(errs, fmt.Errorf("sync restored pending directory: %w", err))
		}
	}

	return errors.Join(errs...)
}

// StageRestore validates src as a Shoka backup archive and stages it for the
// next restart. An existing staged restore is untouched if validation fails.
func (m *Manager) StageRestore(ctx context.Context, src io.Reader, originalName string) (PendingRestore, error) {
	pending, tmpPath, err := m.stageStream(ctx, src, originalName)
	if err != nil {
		return PendingRestore{}, err
	}
	defer func() { _ = os.Remove(tmpPath) }()

	return m.publishStagedRestore(ctx, pending, tmpPath)
}

// StageExistingRestore stages one of the stored backups for the next restart.
func (m *Manager) StageExistingRestore(ctx context.Context, filename string) (PendingRestore, error) {
	backupPath, err := m.BackupPath(filename)
	if err != nil {
		return PendingRestore{}, err
	}

	info, err := os.Stat(backupPath)
	if err != nil {
		return PendingRestore{}, err
	}

	if info.Size() > MaxArchiveBytes {
		return PendingRestore{}, fmt.Errorf("%w: %d bytes", ErrArchiveTooLarge, info.Size())
	}

	f, err := os.Open(backupPath) //nolint:gosec // Filename is validated against the backup naming pattern.
	if err != nil {
		return PendingRestore{}, err
	}
	defer func() { _ = f.Close() }()

	pending, tmpPath, err := m.stageStream(ctx, f, filename)
	if err != nil {
		return PendingRestore{}, err
	}
	defer func() { _ = os.Remove(tmpPath) }()

	return m.publishStagedRestore(ctx, pending, tmpPath)
}

// CancelRestore removes a staged restore and reports whether one existed.
func (m *Manager) CancelRestore(_ context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	existed := false

	archivePath := filepath.Join(m.restoreDir, pendingArchiveName)
	if err := os.Remove(archivePath); err == nil {
		existed = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("remove %s: %w", pendingArchiveName, err)
	}

	var errs []error

	if err := os.Remove(filepath.Join(m.restoreDir, pendingMetadataName)); err == nil {
		existed = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, fmt.Errorf("remove %s: %w", pendingMetadataName, err))
	}

	if err := removeSafetyBackupMarker(m.restoreDir); err != nil {
		errs = append(errs, err)
	}

	if err := syncDirectory(m.restoreDir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, fmt.Errorf("sync restore directory: %w", err))
	}

	return existed, errors.Join(errs...)
}
