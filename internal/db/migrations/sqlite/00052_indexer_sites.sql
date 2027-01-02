-- SQLite migration 00052: the sites that the indexers module searches.
-- The indexers module owns this table. The credential is encrypted, and no other column
-- has it. allowed_hosts and capabilities are JSON. called_at is when the last call began,
-- and free_at when the next one may begin, so that all processes take turns at a site.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE indexer_sites (
    id                    TEXT PRIMARY KEY,
    protocol              TEXT NOT NULL,
    name                  TEXT NOT NULL,
    name_key              TEXT NOT NULL UNIQUE,
    address               TEXT NOT NULL,
    allowed_hosts         TEXT NOT NULL DEFAULT '[]',
    searches_per_day      INTEGER CHECK (searches_per_day > 0),
    fetches_per_day       INTEGER CHECK (fetches_per_day > 0),
    capabilities          TEXT NOT NULL,
    credential_ciphertext BLOB,
    key_id                TEXT NOT NULL DEFAULT '',
    revision              INTEGER NOT NULL CHECK (revision > 0),
    called_at             TEXT NOT NULL,
    free_at               TEXT NOT NULL,
    created_at            TEXT NOT NULL,
    updated_at            TEXT NOT NULL,
    CHECK ((credential_ciphertext IS NULL) = (key_id = ''))
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE indexer_sites;
-- +goose StatementEnd
