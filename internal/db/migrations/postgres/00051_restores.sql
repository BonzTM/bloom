-- PostgreSQL migration 00051: when a backup was restored into this database.
-- A backup can be from before something that Bloom did at another service.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE restores (
    id                TEXT PRIMARY KEY NOT NULL CHECK (char_length(id) = 36),
    backup_created_at TIMESTAMPTZ NOT NULL,
    restored_at       TIMESTAMPTZ NOT NULL
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE restores;
-- +goose StatementEnd
