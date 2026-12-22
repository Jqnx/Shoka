package main

import (
	"Shoka/internal/activity"
	"Shoka/internal/backup"
	"Shoka/internal/config"
	"Shoka/internal/database"
	"Shoka/internal/database/sqlc"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const restoreCommand = "restore"

//nolint:paralleltest // Mutates package-level config.DataDir.
func TestRunRestoreCommand(t *testing.T) {
	originalDataDir := config.DataDir

	t.Cleanup(func() { config.DataDir = originalDataDir })

	t.Run("invalid arguments", func(t *testing.T) { //nolint:paralleltest // Mutates package-level config.DataDir.
		config.DataDir = t.TempDir()

		if code := runRestoreCommand([]string{restoreCommand}); code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
	})

	t.Run("no pending restore", func(t *testing.T) { //nolint:paralleltest // Mutates package-level config.DataDir.
		config.DataDir = t.TempDir()

		if code := runRestoreCommand([]string{restoreCommand, "--pending"}); code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
	})

	t.Run("failed apply", func(t *testing.T) { //nolint:paralleltest // Mutates package-level config.DataDir.
		config.DataDir = t.TempDir()

		restoreDir := filepath.Join(config.DataDir, "restore")

		if err := os.MkdirAll(restoreDir, 0o700); err != nil {
			t.Fatalf("create restore dir: %v", err)
		}

		if err := os.WriteFile(filepath.Join(restoreDir, "pending.tar.gz"), []byte("not a backup"), 0o600); err != nil {
			t.Fatalf("write pending archive: %v", err)
		}

		if code := runRestoreCommand([]string{restoreCommand, "--pending"}); code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
	})
}

//nolint:gocyclo,paralleltest // Mutates config.DataDir and shares database migration globals.
func TestRunRestoreCommandAppliesPendingRestore(t *testing.T) {
	originalDataDir := config.DataDir

	t.Cleanup(func() { config.DataDir = originalDataDir })

	dataDir := t.TempDir()
	config.DataDir = dataDir

	dbPath := filepath.Join(dataDir, database.DatabaseFile)

	db, err := database.OpenPath(dbPath)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	for _, statement := range []string{
		`CREATE TABLE user (id TEXT PRIMARY KEY, name TEXT NOT NULL)`,
		`CREATE TABLE session (id TEXT PRIMARY KEY, user_id TEXT NOT NULL)`,
	} {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("prepare frontend table: %v", err)
		}
	}

	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate database: %v", err)
	}

	if _, err := db.ExecContext(t.Context(), `INSERT INTO user (id, name) VALUES ('user-1', 'Original')`); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dataDir, "config.yaml"), []byte("cache:\n  dir: /backup\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	avatarName := "11111111-1111-1111-1111-111111111111.webp"
	avatarDir := filepath.Join(dataDir, "avatars")

	if err := os.MkdirAll(avatarDir, 0o700); err != nil {
		t.Fatalf("create avatars directory: %v", err)
	}

	if err := os.WriteFile(filepath.Join(avatarDir, avatarName), []byte("backup-avatar"), 0o600); err != nil {
		t.Fatalf("write avatar: %v", err)
	}

	logger := slog.New(slog.DiscardHandler)
	manager := backup.NewManager(db, sqlc.New(db), dataDir, logger, nil)

	info, err := manager.Create(t.Context())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := db.ExecContext(t.Context(), `UPDATE user SET name = 'Mutated' WHERE id = 'user-1'`); err != nil {
		t.Fatalf("mutate user: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dataDir, "config.yaml"), []byte("mutated-config"), 0o600); err != nil {
		t.Fatalf("mutate config: %v", err)
	}

	if err := os.WriteFile(filepath.Join(avatarDir, avatarName), []byte("mutated-avatar"), 0o600); err != nil {
		t.Fatalf("mutate avatar: %v", err)
	}

	if _, err := manager.StageExistingRestore(t.Context(), info.Filename); err != nil {
		t.Fatalf("StageExistingRestore: %v", err)
	}

	if err := db.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	if code := runRestoreCommand([]string{restoreCommand, "--pending"}); code != 0 {
		t.Fatalf("runRestoreCommand exit code = %d, want 0", code)
	}

	restoredDB, err := database.OpenPath(dbPath)
	if err != nil {
		t.Fatalf("open restored database: %v", err)
	}
	defer func() { _ = restoredDB.Close() }()

	var userName string
	if err := restoredDB.QueryRowContext(t.Context(), `SELECT name FROM user WHERE id = 'user-1'`).Scan(&userName); err != nil {
		t.Fatalf("query restored user: %v", err)
	}

	if userName != "Original" {
		t.Fatalf("restored user = %q, want Original", userName)
	}

	configData, err := os.ReadFile(filepath.Join(dataDir, "config.yaml")) //nolint:gosec // Test path lives under t.TempDir().
	if err != nil {
		t.Fatalf("read restored config: %v", err)
	}

	if string(configData) != "cache:\n  dir: /backup\n" {
		t.Fatalf("restored config = %q", configData)
	}

	avatarData, err := os.ReadFile(filepath.Join(dataDir, "avatars", avatarName)) //nolint:gosec // Test path lives under t.TempDir().
	if err != nil {
		t.Fatalf("read restored avatar: %v", err)
	}

	if string(avatarData) != "backup-avatar" {
		t.Fatalf("restored avatar = %q, want backup-avatar", avatarData)
	}

	if _, err := os.Stat(filepath.Join(dataDir, "restore", "last-applied.json")); err != nil {
		t.Fatalf("applied marker missing after restore: %v", err)
	}

	for _, name := range []string{"pending.tar.gz", "pending.json"} {
		if _, err := os.Stat(filepath.Join(dataDir, "restore", name)); !os.IsNotExist(err) {
			t.Fatalf("%s still exists after restore: %v", name, err)
		}
	}
}

//nolint:gocyclo,paralleltest // Shares database migration globals.
func TestConsumeAppliedRestoreRecordsActivity(t *testing.T) {
	dataDir := t.TempDir()

	db, err := database.OpenPath(filepath.Join(dataDir, database.DatabaseFile))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	defer func() { _ = db.Close() }()

	for _, statement := range []string{
		`CREATE TABLE user (id TEXT PRIMARY KEY, name TEXT NOT NULL)`,
		`CREATE TABLE session (id TEXT PRIMARY KEY, user_id TEXT NOT NULL)`,
	} {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("prepare frontend table: %v", err)
		}
	}

	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate database: %v", err)
	}

	restoreDir := filepath.Join(dataDir, "restore")
	if err := os.MkdirAll(restoreDir, 0o700); err != nil {
		t.Fatalf("create restore dir: %v", err)
	}

	markerPath := filepath.Join(restoreDir, "last-applied.json")
	marker := backup.AppliedRestore{
		Filename:  "shoka-backup-20261221-120000Z.tar.gz",
		AppliedAt: time.Now().UTC().Truncate(time.Second),
	}

	data, err := json.Marshal(marker)
	if err != nil {
		t.Fatalf("encode marker: %v", err)
	}

	if err := os.WriteFile(markerPath, data, 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}

	queries := sqlc.New(db)
	log := slog.New(slog.DiscardHandler)
	recorder := activity.NewRecorder(queries, 0, log)

	consumeAppliedRestore(dataDir, recorder, log)

	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("applied marker still exists: %v", err)
	}

	items, err := queries.ListActivityLog(context.Background(), sqlc.ListActivityLogParams{
		Category: "",
		Severity: "",
		Since:    "",
		Until:    "",
		Offset:   0,
		Limit:    10,
	})
	if err != nil {
		t.Fatalf("list activity log: %v", err)
	}

	if len(items) != 1 {
		t.Fatalf("activity log length = %d, want 1", len(items))
	}

	got := items[0]
	if got.EventType != activity.EventMaintenanceBackupRestored {
		t.Fatalf("event type = %q, want %q", got.EventType, activity.EventMaintenanceBackupRestored)
	}

	if got.Severity != string(activity.SeverityWarning) {
		t.Fatalf("severity = %q, want %q", got.Severity, activity.SeverityWarning)
	}

	if got.Message != "Restored backup "+marker.Filename {
		t.Fatalf("message = %q, want restored backup message", got.Message)
	}
}
