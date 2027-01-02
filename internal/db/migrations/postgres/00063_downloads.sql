-- PostgreSQL migration 00063: what Bloom sends to the download clients (ADR 0018).
-- The downloaders module owns this table. client_id is no foreign key, because a download
-- stays in the list after somebody removed its client. site_id belongs to the indexers module.
-- title and look are JSON. sealed_ref leads to the file, and only the indexers module can open
-- it. claim_until names the turn of one process, and intent_at the call that can have made a job.
-- restores_seen counts the restores before it, and look_number the looks at its client. Both are
-- numbers, because a restore can move the records to a host whose clock is behind.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE downloads (
    id           TEXT COLLATE "C" PRIMARY KEY,
    account_id   TEXT COLLATE "C" REFERENCES accounts(id) ON DELETE SET NULL,
    client_id    TEXT COLLATE "C" NOT NULL,
    client_kind  TEXT COLLATE "C" NOT NULL,
    client_name  TEXT COLLATE "C" NOT NULL,
    category     TEXT COLLATE "C" NOT NULL DEFAULT '',
    site_id      TEXT COLLATE "C" NOT NULL,
    site_name    TEXT COLLATE "C" NOT NULL,
    protocol     TEXT COLLATE "C" NOT NULL,
    fingerprint  TEXT COLLATE "C" NOT NULL,
    release_name TEXT COLLATE "C" NOT NULL,
    size         BIGINT NOT NULL DEFAULT 0 CHECK (size >= 0),
    title        TEXT COLLATE "C" NOT NULL DEFAULT '{}',
    sealed_ref   BYTEA,
    mark         TEXT COLLATE "C" NOT NULL UNIQUE,
    replaces     TEXT COLLATE "C" NOT NULL DEFAULT '',
    phase        TEXT COLLATE "C" NOT NULL CHECK (phase IN ('waiting', 'sending', 'uncertain', 'following', 'failed', 'given_up')),
    reason       TEXT COLLATE "C" NOT NULL DEFAULT '',
    tries        BIGINT NOT NULL DEFAULT 0 CHECK (tries >= 0),
    next_try_at  TIMESTAMPTZ NOT NULL,
    claim_until  TIMESTAMPTZ NOT NULL,
    intent_at    TIMESTAMPTZ,
    hash_one     TEXT COLLATE "C" NOT NULL DEFAULT '',
    hash_two     TEXT COLLATE "C" NOT NULL DEFAULT '',
    job_id       TEXT COLLATE "C" NOT NULL DEFAULT '',
    job_state    TEXT COLLATE "C" NOT NULL DEFAULT '',
    look         TEXT COLLATE "C" NOT NULL DEFAULT '{}',
    looked_at    TIMESTAMPTZ,
    look_number  BIGINT NOT NULL DEFAULT 0,
    restores_seen BIGINT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL,
    updated_at   TIMESTAMPTZ NOT NULL,
    CHECK (phase <> 'sending' OR intent_at IS NOT NULL),
    CHECK (sealed_ref IS NULL OR (phase <> 'given_up' AND (phase <> 'following' OR job_state <> 'finished')))
);
CREATE INDEX idx_downloads_client ON downloads (client_id, fingerprint);
CREATE INDEX idx_downloads_phase ON downloads (phase, next_try_at);
CREATE INDEX idx_downloads_created ON downloads (created_at, id);
ALTER TABLE download_clients ADD COLUMN look_number BIGINT NOT NULL DEFAULT 0;
ALTER TABLE download_clients ADD COLUMN next_look_at TIMESTAMPTZ NOT NULL DEFAULT '1970-01-01T00:00:00Z';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE download_clients DROP COLUMN next_look_at;
ALTER TABLE download_clients DROP COLUMN look_number;
DROP TABLE downloads;
-- +goose StatementEnd
