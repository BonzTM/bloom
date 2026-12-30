-- PostgreSQL migration 00036: the date a media user's access ends.

-- +goose Up
CREATE TABLE media_user_expiries (
    id TEXT PRIMARY KEY CHECK (length(id) = 36),
    media_server_id TEXT NOT NULL REFERENCES media_servers(id) ON DELETE CASCADE,
    media_user_id TEXT NOT NULL CHECK (octet_length(media_user_id) BETWEEN 1 AND 128),
    username TEXT NOT NULL CHECK (octet_length(username) BETWEEN 1 AND 64),
    expires_at TIMESTAMPTZ NOT NULL,
    action TEXT NOT NULL CHECK (action IN ('disable', 'delete')),
    state TEXT NOT NULL CHECK (state IN ('scheduled', 'applied', 'skipped')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at TIMESTAMPTZ NOT NULL,
    lease_token TEXT NOT NULL DEFAULT '' CHECK (length(lease_token) IN (0, 36)),
    lease_expires_at TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '' CHECK (octet_length(last_error) <= 512),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    UNIQUE (media_server_id, media_user_id)
);

CREATE INDEX media_user_expiries_due_idx ON media_user_expiries(state, next_attempt_at, id);

-- +goose Down
DROP TABLE media_user_expiries;
