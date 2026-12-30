-- SQLite migration 00037: what an invite grants beyond libraries, and one-time
-- password reset links for media users.

-- +goose Up
ALTER TABLE invites ADD COLUMN allow_downloads INTEGER CHECK (allow_downloads IN (0, 1));
ALTER TABLE invites ADD COLUMN allow_live_tv INTEGER CHECK (allow_live_tv IN (0, 1));
ALTER TABLE invites ADD COLUMN max_active_sessions INTEGER CHECK (max_active_sessions BETWEEN 0 AND 100);
ALTER TABLE invites ADD COLUMN remote_bitrate_limit INTEGER CHECK (remote_bitrate_limit BETWEEN 0 AND 2147483647);
ALTER TABLE invites ADD COLUMN account_duration_days INTEGER CHECK (account_duration_days BETWEEN 1 AND 3650);

CREATE TABLE media_user_password_resets (
    media_server_id TEXT NOT NULL REFERENCES media_servers(id) ON DELETE CASCADE,
    media_user_id TEXT NOT NULL CHECK (length(CAST(media_user_id AS BLOB)) BETWEEN 1 AND 128),
    username TEXT NOT NULL CHECK (length(CAST(username AS BLOB)) BETWEEN 1 AND 64),
    code_hash BLOB NOT NULL UNIQUE CHECK (length(code_hash) = 32),
    created_by_account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL,
    claim_token TEXT NOT NULL DEFAULT '' CHECK (length(claim_token) IN (0, 36)),
    PRIMARY KEY (media_server_id, media_user_id)
);

CREATE INDEX media_user_password_resets_expiry_idx ON media_user_password_resets(expires_at);

-- +goose Down
DROP TABLE media_user_password_resets;
ALTER TABLE invites DROP COLUMN account_duration_days;
ALTER TABLE invites DROP COLUMN remote_bitrate_limit;
ALTER TABLE invites DROP COLUMN max_active_sessions;
ALTER TABLE invites DROP COLUMN allow_live_tv;
ALTER TABLE invites DROP COLUMN allow_downloads;
