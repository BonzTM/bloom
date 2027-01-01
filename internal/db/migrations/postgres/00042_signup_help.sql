-- PostgreSQL migration 00042: one help text for the people of each media server.
-- The column is defaulted, so an older binary ignores it and keeps the text. An
-- empty value means that the operator has written none.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE media_servers ADD COLUMN signup_help TEXT NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE media_servers DROP COLUMN signup_help;
-- +goose StatementEnd
