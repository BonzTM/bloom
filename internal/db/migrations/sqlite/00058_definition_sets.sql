-- SQLite migration 00058: keep the definitions of sites without an API (spec 0007).
-- The module Indexers owns these tables.
-- - definition_sets has one row for each set. address is where Bloom got it. published_at
--   is the newest date in the set, and license is empty when it does not declare one.
-- - definitions has each file of a set: its content, or the problem why Bloom cannot use it.
-- - definition_source has one row, or none before the first try. An empty address is the
--   source that Bloom knows by itself, so a later version can change it. hosts are other
--   hosts that the operator allowed, with a space between them. The set before the current
--   one stays. load_wanted is true until a set of this source is there, and an uploaded set
--   ends it too. The lease lets one process load at a time.
-- An older version ignores these tables.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE definition_sets (
    id           TEXT PRIMARY KEY,
    address      TEXT NOT NULL CHECK (length(CAST(address AS BLOB)) <= 2048),
    version      TEXT NOT NULL CHECK (length(CAST(version AS BLOB)) BETWEEN 1 AND 100),
    sha256       TEXT NOT NULL CHECK (length(sha256) = 64),
    published_at TEXT,
    license      TEXT NOT NULL DEFAULT '' CHECK (length(CAST(license AS BLOB)) <= 500),
    added_at     TEXT NOT NULL
);

CREATE TABLE definitions (
    set_id    TEXT NOT NULL REFERENCES definition_sets(id) ON DELETE CASCADE,
    site_id   TEXT NOT NULL CHECK (length(CAST(site_id AS BLOB)) BETWEEN 1 AND 500),
    name      TEXT NOT NULL DEFAULT '',
    site_type TEXT NOT NULL DEFAULT '',
    format    INTEGER NOT NULL CHECK (format > 0),
    content   BLOB NOT NULL CHECK (length(content) <= 262144),
    problem   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (set_id, site_id),
    CHECK ((length(content) = 0) = (problem <> ''))
);

CREATE TABLE definition_source (
    id               INTEGER PRIMARY KEY CHECK (id = 1),
    address          TEXT NOT NULL DEFAULT '' CHECK (length(CAST(address AS BLOB)) <= 2048),
    hosts            TEXT NOT NULL DEFAULT '',
    load_wanted      INTEGER NOT NULL DEFAULT 1 CHECK (load_wanted IN (0, 1)),
    current_set_id   TEXT REFERENCES definition_sets(id) ON DELETE RESTRICT,
    previous_set_id  TEXT REFERENCES definition_sets(id) ON DELETE RESTRICT,
    failures         INTEGER NOT NULL DEFAULT 0 CHECK (failures >= 0),
    failure          TEXT NOT NULL DEFAULT '',
    retry_at         TEXT,
    lease_token      TEXT NOT NULL DEFAULT '',
    lease_expires_at TEXT
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE definition_source;
DROP TABLE definitions;
DROP TABLE definition_sets;
-- +goose StatementEnd
