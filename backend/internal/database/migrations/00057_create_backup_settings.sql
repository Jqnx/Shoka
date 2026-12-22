-- +goose Up
-- +goose StatementBegin
CREATE TABLE backup_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    enabled BOOLEAN NOT NULL DEFAULT FALSE CHECK (enabled IN (0, 1)),
    interval_hours INTEGER NOT NULL DEFAULT 24 CHECK (interval_hours BETWEEN 1 AND 168),
    retention_count INTEGER NOT NULL DEFAULT 7 CHECK (retention_count BETWEEN 1 AND 50),
    last_run_at DATETIME
);
INSERT INTO backup_settings (id) VALUES (1);
-- +goose StatementEnd

-- +goose Down
DROP TABLE backup_settings;
