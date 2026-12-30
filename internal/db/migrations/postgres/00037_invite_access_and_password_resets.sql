-- PostgreSQL migration 00037: what an invite grants beyond libraries, and one-time
-- password reset links for media users.

-- +goose Up
ALTER TABLE invites
    ADD COLUMN allow_downloads BOOLEAN,
    ADD COLUMN allow_live_tv BOOLEAN,
    ADD COLUMN max_active_sessions INTEGER CHECK (max_active_sessions BETWEEN 0 AND 100),
    ADD COLUMN remote_bitrate_limit BIGINT CHECK (remote_bitrate_limit BETWEEN 0 AND 2147483647),
    ADD COLUMN account_duration_days INTEGER CHECK (account_duration_days BETWEEN 1 AND 3650);

CREATE TABLE media_user_password_resets (
    media_server_id TEXT NOT NULL REFERENCES media_servers(id) ON DELETE CASCADE,
    media_user_id TEXT NOT NULL CHECK (octet_length(media_user_id) BETWEEN 1 AND 128),
    username TEXT NOT NULL CHECK (octet_length(username) BETWEEN 1 AND 64),
    code_hash BYTEA NOT NULL UNIQUE CHECK (octet_length(code_hash) = 32),
    created_by_account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    claim_token TEXT NOT NULL DEFAULT '' CHECK (length(claim_token) IN (0, 36)),
    PRIMARY KEY (media_server_id, media_user_id)
);

CREATE INDEX media_user_password_resets_expiry_idx ON media_user_password_resets(expires_at);

-- +goose Down
DROP TABLE media_user_password_resets;
ALTER TABLE invites
    DROP COLUMN account_duration_days,
    DROP COLUMN remote_bitrate_limit,
    DROP COLUMN max_active_sessions,
    DROP COLUMN allow_live_tv,
    DROP COLUMN allow_downloads;
