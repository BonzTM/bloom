-- PostgreSQL migration 00052: the sites that the indexers module searches.
-- The indexers module owns this table. The credential is encrypted, and no other column
-- has it. allowed_hosts and capabilities are JSON. called_at is when the last call began,
-- and free_at when the next one may begin, so that all processes take turns at a site.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE indexer_sites (
    id                    TEXT COLLATE "C" PRIMARY KEY,
    protocol              TEXT COLLATE "C" NOT NULL,
    name                  TEXT COLLATE "C" NOT NULL,
    name_key              TEXT COLLATE "C" NOT NULL UNIQUE,
    address               TEXT COLLATE "C" NOT NULL,
    allowed_hosts         TEXT COLLATE "C" NOT NULL DEFAULT '[]',
    searches_per_day      BIGINT CHECK (searches_per_day > 0),
    fetches_per_day       BIGINT CHECK (fetches_per_day > 0),
    capabilities          TEXT COLLATE "C" NOT NULL,
    credential_ciphertext BYTEA,
    key_id                TEXT COLLATE "C" NOT NULL DEFAULT '',
    revision              BIGINT NOT NULL CHECK (revision > 0),
    called_at             TIMESTAMPTZ NOT NULL,
    free_at               TIMESTAMPTZ NOT NULL,
    created_at            TIMESTAMPTZ NOT NULL,
    updated_at            TIMESTAMPTZ NOT NULL,
    CHECK ((credential_ciphertext IS NULL) = (key_id = ''))
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE indexer_sites;
-- +goose StatementEnd
