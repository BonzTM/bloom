-- PostgreSQL migration 00061: the calls that count for the daily limits of a site.
-- The indexers module owns this table. Each row is one search or one file, and matters for
-- 24 hours. kind is search or fetch.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE indexer_site_uses (
    id      TEXT COLLATE "C" PRIMARY KEY,
    site_id TEXT COLLATE "C" NOT NULL REFERENCES indexer_sites(id) ON DELETE CASCADE,
    kind    TEXT COLLATE "C" NOT NULL,
    used_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX indexer_site_uses_site_idx ON indexer_site_uses (site_id, kind, used_at);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE indexer_site_uses;
-- +goose StatementEnd
