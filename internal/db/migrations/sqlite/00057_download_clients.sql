-- SQLite migration 00057: the download clients that an operator added.
-- The downloaders module owns this table. The credential is encrypted, and no other column
-- has it. login_refused stops every call until somebody changes or tests the client, because
-- qBittorrent bans an address after a few wrong passwords. login_free_at is when the next process
-- may sign in with the stored login.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE download_clients (
    id                    TEXT PRIMARY KEY,
    kind                  TEXT NOT NULL,
    name                  TEXT NOT NULL,
    name_key              TEXT NOT NULL UNIQUE,
    address               TEXT NOT NULL,
    username              TEXT NOT NULL DEFAULT '',
    category              TEXT NOT NULL DEFAULT '',
    credential_ciphertext BLOB,
    key_id                TEXT NOT NULL DEFAULT '',
    login_refused         INTEGER NOT NULL DEFAULT 0 CHECK (login_refused IN (0, 1)),
    login_free_at         TEXT NOT NULL,
    revision              INTEGER NOT NULL CHECK (revision > 0),
    created_at            TEXT NOT NULL,
    updated_at            TEXT NOT NULL,
    CHECK ((credential_ciphertext IS NULL) = (key_id = ''))
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE download_clients;
-- +goose StatementEnd
