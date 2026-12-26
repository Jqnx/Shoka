-- +goose Up
-- +goose StatementBegin
CREATE TABLE reading_list (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT (datetime('now')),
    updated_at DATETIME NOT NULL DEFAULT (datetime('now'))
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE UNIQUE INDEX idx_reading_list_user_name
    ON reading_list (user_id, name COLLATE NOCASE);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE reading_list_archive (
    list_id TEXT NOT NULL REFERENCES reading_list (id) ON DELETE CASCADE,
    archive_id TEXT NOT NULL REFERENCES archive (id) ON DELETE CASCADE,
    added_at DATETIME NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (list_id, archive_id)
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE INDEX idx_reading_list_archive_archive
    ON reading_list_archive (archive_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX idx_reading_list_archive_archive;
-- +goose StatementEnd

-- +goose StatementBegin
DROP TABLE reading_list_archive;
-- +goose StatementEnd

-- +goose StatementBegin
DROP INDEX idx_reading_list_user_name;
-- +goose StatementEnd

-- +goose StatementBegin
DROP TABLE reading_list;
-- +goose StatementEnd
