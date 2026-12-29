package database

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
)

func openImagesetMigrationDBAt60(t *testing.T) *sql.DB {
	t.Helper()

	db, err := OpenPath(filepath.Join(t.TempDir(), DatabaseFile))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })

	ctx := t.Context()

	if _, err := db.ExecContext(ctx, `CREATE TABLE user (id TEXT PRIMARY KEY, name TEXT NOT NULL)`); err != nil {
		t.Fatalf("prepare user table: %v", err)
	}

	goose.SetBaseFS(migrations)

	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatalf("set goose dialect: %v", err)
	}

	if err := goose.UpTo(db, "migrations", 60); err != nil {
		t.Fatalf("migrate to 60: %v", err)
	}

	return db
}

//nolint:funlen,gocyclo,paralleltest // Covers migration up/down assertions and mutates goose package state.
func TestImagesetMigrationPreservesLibraryAndChildren(t *testing.T) {
	db := openImagesetMigrationDBAt60(t)
	ctx := t.Context()

	if _, err := db.ExecContext(ctx, `
		INSERT INTO user (id, name) VALUES ('user-1', 'Reader');
		INSERT INTO library (
			id, name, path, type, created_at, updated_at,
			scan_interval_minutes, watch_enabled, last_scanned_at, default_audio_folder
		) VALUES (
			'lib-1', 'Library', '/library', 'doujinshi',
			'2026-01-02 03:04:05', '2026-02-03 04:05:06',
			30, 0, '2026-03-04 05:06:07', '01_WAV/SEあり'
		);
		INSERT INTO archive (
			id, title, page_count, file_path, file_size, mod_time, library_id
		) VALUES ('archive-1', 'Archive', 3, '/library/a.zip', 10, '2026-04-05 06:07:08', 'lib-1');
		INSERT INTO audio (id, title, folder_path, mod_time, library_id)
		VALUES ('audio-1', 'Audio', '/library/audio-1', '2026-04-05 06:07:08', 'lib-1');
		INSERT INTO library_source (library_id, source, enabled) VALUES ('lib-1', 'ehentai', 1);
		INSERT INTO library_access (user_id, library_id) VALUES ('user-1', 'lib-1');
	`); err != nil {
		t.Fatalf("seed rows: %v", err)
	}

	if err := goose.UpTo(db, "migrations", 61); err != nil {
		t.Fatalf("migrate to 61: %v", err)
	}

	var (
		name                string
		path                string
		libraryType         string
		createdAt           string
		updatedAt           string
		scanIntervalMinutes int
		watchEnabled        int
		lastScannedAt       string
		defaultAudioFolder  string
	)

	if err := db.QueryRowContext(ctx, `
		SELECT name, path, type, created_at, updated_at,
		       scan_interval_minutes, watch_enabled, last_scanned_at, default_audio_folder
		FROM library WHERE id = 'lib-1'
	`).Scan(
		&name, &path, &libraryType, &createdAt, &updatedAt,
		&scanIntervalMinutes, &watchEnabled, &lastScannedAt, &defaultAudioFolder,
	); err != nil {
		t.Fatalf("read migrated library: %v", err)
	}

	if name != "Library" || path != "/library" || libraryType != "doujinshi" ||
		createdAt != "2026-01-02T03:04:05Z" || updatedAt != "2026-02-03T04:05:06Z" ||
		scanIntervalMinutes != 30 || watchEnabled != 0 ||
		lastScannedAt != "2026-03-04T05:06:07Z" || defaultAudioFolder != "01_WAV/SEあり" {
		t.Fatalf("migrated library changed: %q %q %q %q %q %d %d %q %q",
			name, path, libraryType, createdAt, updatedAt,
			scanIntervalMinutes, watchEnabled, lastScannedAt, defaultAudioFolder)
	}

	for table, want := range map[string]int{
		"archive":        1,
		"audio":          1,
		"library_source": 1,
		"library_access": 1,
	} {
		var got int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&got); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}

		if got != want {
			t.Fatalf("%s rows = %d, want %d", table, got, want)
		}
	}

	if _, err := db.ExecContext(ctx, `
		INSERT INTO library (id, name, path, type) VALUES ('lib-2', 'Images', '/images', 'imageset')
	`); err != nil {
		t.Fatalf("insert imageset library: %v", err)
	}

	rows, err := db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatalf("foreign_key_check: %v", err)
	}

	if rows.Next() {
		//nolint:sqlclosecheck // closed explicitly before the down migration
		_ = rows.Close()

		t.Fatal("foreign_key_check returned violations")
	}

	if err := rows.Err(); err != nil {
		_ = rows.Close()

		t.Fatalf("foreign_key_check rows: %v", err)
	}

	if err := rows.Close(); err != nil {
		t.Fatalf("close foreign_key_check rows: %v", err)
	}

	if err := goose.DownTo(db, "migrations", 60); err != nil {
		t.Fatalf("rollback to 60: %v", err)
	}

	if err := db.QueryRowContext(ctx, `SELECT type FROM library WHERE id = 'lib-2'`).Scan(&libraryType); err != nil {
		t.Fatalf("read rolled-back imageset library: %v", err)
	}

	if libraryType != "doujinshi" {
		t.Fatalf("rolled-back imageset library type = %q, want doujinshi", libraryType)
	}

	var imageObjects int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM sqlite_master
		WHERE name LIKE 'imageset%' OR name LIKE 'idx_imageset%' OR name LIKE 'idx_reading_list_imageset%'
		   OR name = 'reading_list_imageset'
	`).Scan(&imageObjects); err != nil {
		t.Fatalf("count imageset schema objects after rollback: %v", err)
	}

	if imageObjects != 0 {
		t.Fatalf("imageset schema objects after rollback = %d, want 0", imageObjects)
	}

	var audioFK int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM pragma_foreign_key_list('audio') WHERE "table" = 'library'
	`).Scan(&audioFK); err != nil {
		t.Fatalf("check audio foreign key: %v", err)
	}

	if audioFK != 1 {
		t.Fatalf("audio library foreign key count = %d, want 1", audioFK)
	}

	for table, want := range map[string]int{
		"archive":        1,
		"audio":          1,
		"library_source": 1,
		"library_access": 1,
	} {
		var got int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&got); err != nil {
			t.Fatalf("count %s after rollback: %v", table, err)
		}

		if got != want {
			t.Fatalf("%s rows after rollback = %d, want %d", table, got, want)
		}
	}
}
