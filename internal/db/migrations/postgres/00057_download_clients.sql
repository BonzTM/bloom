-- PostgreSQL migration 00057: the download clients that an operator added.
-- The downloaders module owns this table. The credential is encrypted, and no other column
-- has it. login_refused stops every call until somebody changes or tests the client, because
-- qBittorrent bans an address after a few wrong passwords. login_free_at is when the next process
-- may sign in with the stored login.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE download_clients (
    id                    TEXT COLLATE "C" PRIMARY KEY,
    kind                  TEXT COLLATE "C" NOT NULL,
    name                  TEXT COLLATE "C" NOT NULL,
    name_key              TEXT COLLATE "C" NOT NULL UNIQUE,
    address               TEXT COLLATE "C" NOT NULL,
    username              TEXT COLLATE "C" NOT NULL DEFAULT '',
    category              TEXT COLLATE "C" NOT NULL DEFAULT '',
    credential_ciphertext BYTEA,
    key_id                TEXT COLLATE "C" NOT NULL DEFAULT '',
    login_refused         BOOLEAN NOT NULL DEFAULT FALSE,
    login_free_at         TIMESTAMPTZ NOT NULL,
    revision              BIGINT NOT NULL CHECK (revision > 0),
    created_at            TIMESTAMPTZ NOT NULL,
    updated_at            TIMESTAMPTZ NOT NULL,
    CHECK ((credential_ciphertext IS NULL) = (key_id = ''))
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE download_clients;
-- +goose StatementEnd
