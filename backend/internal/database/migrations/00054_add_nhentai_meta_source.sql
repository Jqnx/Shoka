-- +goose Up
INSERT OR IGNORE INTO library_source (library_id, source, enabled, magazine_blocklist, misc_blocklist)
SELECT id, 'nhentai-meta', CASE WHEN type = 'doujinshi' THEN 1 ELSE 0 END, '[]', '[]'
FROM library;

-- +goose Down
DELETE FROM library_source WHERE source = 'nhentai-meta';
