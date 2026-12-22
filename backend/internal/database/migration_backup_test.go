package database

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
)

func openBackupMigrationDBAt57(t *testing.T) *sql.DB {
	t.Helper()

	db, err := OpenPath(filepath.Join(t.TempDir(), DatabaseFile))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })

	ctx := t.Context()

	for _, statement := range []string{
		`CREATE TABLE user (id TEXT PRIMARY KEY, name TEXT NOT NULL)`,
		`CREATE TABLE session (id TEXT PRIMARY KEY, user_id TEXT NOT NULL)`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("prepare frontend table: %v", err)
		}
	}

	goose.SetBaseFS(migrations)

	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatalf("set goose dialect: %v", err)
	}

	if err := goose.UpTo(db, "migrations", 57); err != nil {
		t.Fatalf("migrate to 57: %v", err)
	}

	return db
}

//nolint:gocyclo,paralleltest // Covers migration up/down assertions and mutates goose package state.
func TestBackupScheduleMigrationConversion(t *testing.T) {
	db := openBackupMigrationDBAt57(t)
	ctx := t.Context()

	lastRun := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	if _, err := db.ExecContext(ctx, `
		UPDATE backup_settings
		SET enabled = 1, interval_hours = 25, retention_count = 5, last_run_at = ?
		WHERE id = 1
	`, lastRun); err != nil {
		t.Fatalf("seed backup settings: %v", err)
	}

	if err := goose.UpTo(db, "migrations", 58); err != nil {
		t.Fatalf("migrate to 58: %v", err)
	}

	var (
		enabled        bool
		scheduleHour   int
		intervalDays   int
		retentionCount int
		lastRunAt      sql.NullTime
	)

	if err := db.QueryRowContext(ctx, `
		SELECT enabled, schedule_hour, interval_days, retention_count, last_run_at
		FROM backup_settings
		WHERE id = 1
	`).Scan(&enabled, &scheduleHour, &intervalDays, &retentionCount, &lastRunAt); err != nil {
		t.Fatalf("read migrated settings: %v", err)
	}

	if !enabled || scheduleHour != 3 || intervalDays != 2 || retentionCount != 5 {
		t.Fatalf("migrated settings = enabled %v, hour %d, days %d, retention %d; want enabled, 3, 2, 5",
			enabled, scheduleHour, intervalDays, retentionCount)
	}

	if !lastRunAt.Valid || !lastRunAt.Time.UTC().Equal(lastRun) {
		t.Fatalf("migrated last_run_at = %v, want %v", lastRunAt, lastRun)
	}

	if err := goose.DownTo(db, "migrations", 57); err != nil {
		t.Fatalf("rollback to 57: %v", err)
	}

	var intervalHours int

	if err := db.QueryRowContext(ctx, `
		SELECT enabled, interval_hours, retention_count, last_run_at
		FROM backup_settings
		WHERE id = 1
	`).Scan(&enabled, &intervalHours, &retentionCount, &lastRunAt); err != nil {
		t.Fatalf("read rolled-back settings: %v", err)
	}

	if !enabled || intervalHours != 48 || retentionCount != 5 {
		t.Fatalf("rolled-back settings = enabled %v, hours %d, retention %d; want enabled, 48, 5",
			enabled, intervalHours, retentionCount)
	}

	if !lastRunAt.Valid || !lastRunAt.Time.UTC().Equal(lastRun) {
		t.Fatalf("rolled-back last_run_at = %v, want %v", lastRunAt, lastRun)
	}
}

//nolint:gocyclo,paralleltest // Covers migration exact-multiple and Down clamp branches.
func TestBackupScheduleMigrationExactMultipleAndDownClamp(t *testing.T) {
	db := openBackupMigrationDBAt57(t)
	ctx := t.Context()

	if _, err := db.ExecContext(ctx, `
		UPDATE backup_settings
		SET enabled = 1, interval_hours = 72, retention_count = 4
		WHERE id = 1
	`); err != nil {
		t.Fatalf("seed backup settings: %v", err)
	}

	if err := goose.UpTo(db, "migrations", 58); err != nil {
		t.Fatalf("migrate to 58: %v", err)
	}

	var (
		enabled        bool
		scheduleHour   int
		intervalDays   int
		retentionCount int
	)

	if err := db.QueryRowContext(ctx, `
		SELECT enabled, schedule_hour, interval_days, retention_count
		FROM backup_settings
		WHERE id = 1
	`).Scan(&enabled, &scheduleHour, &intervalDays, &retentionCount); err != nil {
		t.Fatalf("read migrated settings: %v", err)
	}

	if !enabled || scheduleHour != 3 || intervalDays != 3 || retentionCount != 4 {
		t.Fatalf("migrated settings = enabled %v, hour %d, days %d, retention %d; want enabled, 3, 3, 4",
			enabled, scheduleHour, intervalDays, retentionCount)
	}

	if _, err := db.ExecContext(ctx, `UPDATE backup_settings SET interval_days = 30 WHERE id = 1`); err != nil {
		t.Fatalf("seed large interval_days: %v", err)
	}

	if err := goose.DownTo(db, "migrations", 57); err != nil {
		t.Fatalf("rollback to 57: %v", err)
	}

	var intervalHours int

	if err := db.QueryRowContext(ctx, `
		SELECT enabled, interval_hours, retention_count
		FROM backup_settings
		WHERE id = 1
	`).Scan(&enabled, &intervalHours, &retentionCount); err != nil {
		t.Fatalf("read rolled-back settings: %v", err)
	}

	if !enabled || intervalHours != 168 || retentionCount != 4 {
		t.Fatalf("rolled-back settings = enabled %v, hours %d, retention %d; want enabled, 168, 4",
			enabled, intervalHours, retentionCount)
	}
}
