-- PostgreSQL migration 00073: releases that nobody may send again (spec 0005, DL-11).
-- The downloaders module owns this table. fingerprint names the release at its site, as in
-- downloads. The hashes name a torrent at every site, and are empty until Bloom had its file.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE blocked_releases (
    id           TEXT COLLATE "C" PRIMARY KEY,
    fingerprint  TEXT COLLATE "C" NOT NULL UNIQUE,
    hash_one     TEXT COLLATE "C" NOT NULL DEFAULT '',
    hash_two     TEXT COLLATE "C" NOT NULL DEFAULT '',
    release_name TEXT NOT NULL,
    site_name    TEXT NOT NULL,
    protocol     TEXT NOT NULL,
    account_id   TEXT COLLATE "C" REFERENCES accounts(id) ON DELETE SET NULL,
    blocked_at   TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_blocked_releases_order ON blocked_releases (blocked_at, id);
CREATE INDEX idx_blocked_releases_hash_one ON blocked_releases (hash_one) WHERE hash_one <> '';
CREATE INDEX idx_blocked_releases_hash_two ON blocked_releases (hash_two) WHERE hash_two <> '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE blocked_releases;
-- +goose StatementEnd
