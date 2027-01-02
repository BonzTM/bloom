-- PostgreSQL migration 00064: sites that Bloom reaches with a definition (spec 0007).
-- The indexers module owns this table. Such a site has a row in indexer_sites too, and its
-- sealed settings are there. content is the copy of its definition that worked last, so the
-- site goes on when the set does not have it any more. request_delay_ms is the gap between
-- two calls that the definition asks for. settings is JSON with the readable settings, and
-- secret_names is JSON with the names of the sealed ones.
-- An older version would call such a site as one with an API. So its row in indexer_sites
-- always says that it is off. turned_off_at, called_at, and free_at here are the real ones.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE indexer_site_definitions (
    site_id       TEXT COLLATE "C" PRIMARY KEY REFERENCES indexer_sites(id) ON DELETE CASCADE,
    definition_id TEXT COLLATE "C" NOT NULL CHECK (definition_id <> ''),
    format        BIGINT NOT NULL CHECK (format > 0),
    version       TEXT COLLATE "C" NOT NULL,
    request_delay_ms BIGINT NOT NULL DEFAULT 0 CHECK (request_delay_ms >= 0),
    content       BYTEA NOT NULL CHECK (length(content) BETWEEN 1 AND 262144),
    settings      TEXT COLLATE "C" NOT NULL,
    secret_names  TEXT COLLATE "C" NOT NULL,
    turned_off_at TIMESTAMPTZ,
    called_at     TIMESTAMPTZ NOT NULL,
    free_at       TIMESTAMPTZ NOT NULL
);
-- +goose StatementEnd

-- An older version cannot use these sites.
-- +goose Down
-- +goose StatementBegin
DELETE FROM indexer_sites WHERE id IN (SELECT site_id FROM indexer_site_definitions);
DROP TABLE indexer_site_definitions;
-- +goose StatementEnd
