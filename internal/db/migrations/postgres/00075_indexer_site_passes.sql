-- PostgreSQL migration 00075: passes for the bot check of a site (spec 0007, SD-9).
-- The indexers module owns both. use_helper lets the helper pass the check. A pass has the
-- cookies of the check and the name of the browser, sealed. It is soon made anew, so a backup
-- leaves the table out. An older version ignores both, and calls no helper.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE indexer_site_definitions ADD COLUMN use_helper BOOLEAN NOT NULL DEFAULT FALSE;
CREATE TABLE indexer_site_passes (
    site_id   TEXT COLLATE "C" PRIMARY KEY REFERENCES indexer_sites(id) ON DELETE CASCADE,
    sealed    BYTEA NOT NULL CHECK (length(sealed) BETWEEN 1 AND 65536),
    passed_at TIMESTAMPTZ NOT NULL,
    ends_at   TIMESTAMPTZ NOT NULL
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE indexer_site_passes;
ALTER TABLE indexer_site_definitions DROP COLUMN use_helper;
-- +goose StatementEnd
