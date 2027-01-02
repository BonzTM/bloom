-- PostgreSQL migration 00062: searches for releases, and the permission for them.
-- roles.search_releases holds the grant of releases.search, for the owner role only.
-- role_grants_v6 is the complete set of grants for binaries that know it. Migration 00041
-- says why.
--
-- The indexers module owns the other tables. A search has one row for each site that it
-- asked. state is searching until the site is finished, and counts as stopped when that did
-- not happen before ends_at. The text and the results go away after 24 hours, and the rest
-- after 7 days. sealed has the link, because that often holds a key. position makes the
-- number of a result unique in its search. published_at is the year 1 when it is not known.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE roles ADD COLUMN search_releases BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE roles SET search_releases = TRUE WHERE id = '00000000-0000-4000-8000-000000000001';
CREATE VIEW role_grants_v6 AS
SELECT role_id, permission FROM role_grants_v5
UNION
SELECT id AS role_id, 'releases.search' AS permission FROM roles WHERE search_releases;

CREATE TABLE release_searches (
    id         TEXT COLLATE "C" PRIMARY KEY,
    account_id TEXT COLLATE "C" NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    query      TEXT COLLATE "C" NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    ends_at    TIMESTAMPTZ NOT NULL
);
CREATE INDEX release_searches_account_idx ON release_searches (account_id, ends_at);
CREATE INDEX release_searches_created_idx ON release_searches (created_at);

CREATE TABLE release_search_sites (
    search_id TEXT COLLATE "C" NOT NULL REFERENCES release_searches(id) ON DELETE CASCADE,
    position  BIGINT NOT NULL,
    site_id   TEXT COLLATE "C" NOT NULL,
    site_name TEXT COLLATE "C" NOT NULL,
    state     TEXT COLLATE "C" NOT NULL,
    reason    TEXT COLLATE "C" NOT NULL DEFAULT '',
    host      TEXT COLLATE "C" NOT NULL DEFAULT '',
    until_at  TIMESTAMPTZ,
    found     BIGINT NOT NULL DEFAULT 0,
    skipped   TEXT COLLATE "C" NOT NULL DEFAULT '{}',
    PRIMARY KEY (search_id, position)
);

CREATE TABLE release_results (
    search_id    TEXT COLLATE "C" NOT NULL REFERENCES release_searches(id) ON DELETE CASCADE,
    number       BIGINT NOT NULL,
    site_id      TEXT COLLATE "C" NOT NULL,
    site_name    TEXT COLLATE "C" NOT NULL,
    protocol     TEXT COLLATE "C" NOT NULL,
    title        TEXT COLLATE "C" NOT NULL,
    size         BIGINT NOT NULL,
    published_at TIMESTAMPTZ NOT NULL,
    categories   TEXT COLLATE "C" NOT NULL,
    seeders      BIGINT,
    peers        BIGINT,
    fingerprint  BYTEA NOT NULL,
    sealed       BYTEA NOT NULL,
    found_at     TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (search_id, number)
);
CREATE INDEX release_results_order_idx ON release_results (search_id, published_at DESC, number);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE release_results;
DROP TABLE release_search_sites;
DROP TABLE release_searches;
DROP VIEW role_grants_v6;
ALTER TABLE roles DROP COLUMN search_releases;
-- +goose StatementEnd
