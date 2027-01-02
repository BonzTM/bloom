-- PostgreSQL migration 00069: how a site with a definition knows its account (spec 0007).
-- The indexers module owns both tables. connection is the one of indexer_sites: with another
-- login or address, the row counts no more.
-- indexer_site_sessions has the cookies of the site, sealed. began_at is the sign-in, or the
-- first time that the site changed the cookie of a browser. A backup leaves this table out.
-- indexer_site_logins says that the site has refused the login, so that Bloom never sends it
-- again by itself. A backup has it.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE indexer_site_sessions (
    site_id    TEXT COLLATE "C" PRIMARY KEY REFERENCES indexer_sites(id) ON DELETE CASCADE,
    connection BIGINT NOT NULL,
    sealed     BYTEA NOT NULL CHECK (length(sealed) BETWEEN 1 AND 65536),
    began_at   TIMESTAMPTZ NOT NULL
);
CREATE TABLE indexer_site_logins (
    site_id    TEXT COLLATE "C" PRIMARY KEY REFERENCES indexer_sites(id) ON DELETE CASCADE,
    connection BIGINT NOT NULL,
    refused_at TIMESTAMPTZ NOT NULL
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE indexer_site_logins;
DROP TABLE indexer_site_sessions;
-- +goose StatementEnd
