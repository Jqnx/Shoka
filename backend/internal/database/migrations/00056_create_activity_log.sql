-- +goose Up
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
CREATE INDEX idx_activity_log_created_at ON activity_log (created_at);

-- +goose Down
DROP INDEX idx_activity_log_created_at;
DROP TABLE activity_log;
