-- SQLite migration 00063: what Bloom sends to the download clients (ADR 0018).
-- The downloaders module owns this table. client_id is no foreign key, because a download
-- stays in the list after somebody removed its client. site_id belongs to the indexers module.
-- title and look are JSON. sealed_ref leads to the file, and only the indexers module can open
-- it. claim_until names the turn of one process, and intent_at the call that can have made a job.
-- restores_seen counts the restores before it, and look_number the looks at its client. Both are
-- numbers, because a restore can move the records to a host whose clock is behind.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE downloads (
    id           TEXT PRIMARY KEY,
    account_id   TEXT REFERENCES accounts(id) ON DELETE SET NULL,
    client_id    TEXT NOT NULL,
    client_kind  TEXT NOT NULL,
    client_name  TEXT NOT NULL,
    category     TEXT NOT NULL DEFAULT '',
    site_id      TEXT NOT NULL,
    site_name    TEXT NOT NULL,
    protocol     TEXT NOT NULL,
    fingerprint  TEXT NOT NULL,
    release_name TEXT NOT NULL,
    size         INTEGER NOT NULL DEFAULT 0 CHECK (size >= 0),
    title        TEXT NOT NULL DEFAULT '{}',
    sealed_ref   BLOB,
    mark         TEXT NOT NULL UNIQUE,
    replaces     TEXT NOT NULL DEFAULT '',
    phase        TEXT NOT NULL CHECK (phase IN ('waiting', 'sending', 'uncertain', 'following', 'failed', 'given_up')),
    reason       TEXT NOT NULL DEFAULT '',
    tries        INTEGER NOT NULL DEFAULT 0 CHECK (tries >= 0),
    next_try_at  TEXT NOT NULL,
    claim_until  TEXT NOT NULL,
    intent_at    TEXT,
    hash_one     TEXT NOT NULL DEFAULT '',
    hash_two     TEXT NOT NULL DEFAULT '',
    job_id       TEXT NOT NULL DEFAULT '',
    job_state    TEXT NOT NULL DEFAULT '',
    look         TEXT NOT NULL DEFAULT '{}',
    looked_at    TEXT,
    look_number  INTEGER NOT NULL DEFAULT 0,
    restores_seen INTEGER NOT NULL,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    CHECK (phase <> 'sending' OR intent_at IS NOT NULL),
    CHECK (sealed_ref IS NULL OR (phase <> 'given_up' AND (phase <> 'following' OR job_state <> 'finished')))
);
CREATE INDEX idx_downloads_client ON downloads (client_id, fingerprint);
CREATE INDEX idx_downloads_phase ON downloads (phase, next_try_at);
CREATE INDEX idx_downloads_created ON downloads (created_at, id);
ALTER TABLE download_clients ADD COLUMN look_number INTEGER NOT NULL DEFAULT 0;
ALTER TABLE download_clients ADD COLUMN next_look_at TEXT NOT NULL DEFAULT '1970-01-01T00:00:00.000000Z';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE download_clients DROP COLUMN next_look_at;
ALTER TABLE download_clients DROP COLUMN look_number;
DROP TABLE downloads;
-- +goose StatementEnd
