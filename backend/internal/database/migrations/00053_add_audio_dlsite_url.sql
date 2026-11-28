-- +goose Up
-- +goose StatementBegin
ALTER TABLE audio ADD COLUMN dlsite_url TEXT NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE audio DROP COLUMN dlsite_url;
-- +goose StatementEnd
