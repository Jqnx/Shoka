-- +goose Up
-- +goose StatementBegin
ALTER TABLE library_source ADD COLUMN locale TEXT NOT NULL DEFAULT 'en_US';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE library_source DROP COLUMN locale;
-- +goose StatementEnd
