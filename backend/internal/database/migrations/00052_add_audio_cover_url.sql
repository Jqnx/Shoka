-- +goose Up
-- +goose StatementBegin
ALTER TABLE audio ADD COLUMN cover_url TEXT NOT NULL DEFAULT '';
-- +goose StatementEnd

INSERT OR IGNORE INTO library_source (library_id, source, enabled, magazine_blocklist, misc_blocklist)
SELECT id, 'dlsite', CASE WHEN type = 'audio' THEN 1 ELSE 0 END, '[]', '[]'
FROM library;

-- +goose Down
DELETE FROM library_source WHERE source = 'dlsite';
-- +goose StatementBegin
ALTER TABLE audio DROP COLUMN cover_url;
-- +goose StatementEnd
