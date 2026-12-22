-- +goose Up
-- +goose StatementBegin
CREATE TABLE backup_settings_new (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    enabled BOOLEAN NOT NULL DEFAULT FALSE CHECK (enabled IN (0, 1)),
    schedule_hour INTEGER NOT NULL DEFAULT 3 CHECK (schedule_hour BETWEEN 0 AND 23),
    interval_days INTEGER NOT NULL DEFAULT 1 CHECK (interval_days BETWEEN 1 AND 365),
    retention_count INTEGER NOT NULL DEFAULT 7 CHECK (retention_count BETWEEN 1 AND 50),
    last_run_at DATETIME,
    next_run_at DATETIME
);
INSERT INTO backup_settings_new (
    id,
    enabled,
    schedule_hour,
    interval_days,
    retention_count,
    last_run_at
)
SELECT
    id,
    enabled,
    3,
    CASE
        WHEN interval_hours <= 24 THEN 1
        WHEN interval_hours % 24 = 0 THEN interval_hours / 24
        ELSE interval_hours / 24 + 1
    END,
    retention_count,
    last_run_at
FROM backup_settings;
DROP TABLE backup_settings;
ALTER TABLE backup_settings_new RENAME TO backup_settings;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE TABLE backup_settings_old (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    enabled BOOLEAN NOT NULL DEFAULT FALSE CHECK (enabled IN (0, 1)),
    interval_hours INTEGER NOT NULL DEFAULT 24 CHECK (interval_hours BETWEEN 1 AND 168),
    retention_count INTEGER NOT NULL DEFAULT 7 CHECK (retention_count BETWEEN 1 AND 50),
    last_run_at DATETIME
);
INSERT INTO backup_settings_old (
    id,
    enabled,
    interval_hours,
    retention_count,
    last_run_at
)
SELECT
    id,
    enabled,
    min(interval_days * 24, 168),
    retention_count,
    last_run_at
FROM backup_settings;
DROP TABLE backup_settings;
ALTER TABLE backup_settings_old RENAME TO backup_settings;
-- +goose StatementEnd
