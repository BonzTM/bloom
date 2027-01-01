-- SQLite migration 00049: API keys.
-- - api_keys.key_hash is the SHA-256 of the whole key. The key itself is nowhere
--   (ADR 0017). A key that ended by its time stays, so that its owner sees why.
-- - roles.manage_own_api_keys holds the grant of api_keys.manage.own, for the owner
--   role only. role_grants_v4 is the complete set of grants for binaries that know
--   it. Migration 00041 says why. An older binary reads no key, so it accepts none.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE api_keys (
    id TEXT PRIMARY KEY CHECK (length(id) = 36),
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK (length(CAST(name AS BLOB)) BETWEEN 1 AND 100),
    key_hash BLOB NOT NULL UNIQUE CHECK (length(key_hash) = 32),
    created_at TEXT NOT NULL,
    expires_at TEXT
) STRICT;
CREATE INDEX api_keys_account_idx ON api_keys (account_id, created_at DESC, id);

ALTER TABLE roles ADD COLUMN manage_own_api_keys INTEGER NOT NULL DEFAULT 0 CHECK (manage_own_api_keys IN (0, 1));
UPDATE roles SET manage_own_api_keys = 1 WHERE id = '00000000-0000-4000-8000-000000000001';
CREATE VIEW role_grants_v4 AS
SELECT role_id, permission FROM role_grants_v3
UNION
SELECT id AS role_id, 'api_keys.manage.own' AS permission FROM roles WHERE manage_own_api_keys = 1;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP VIEW role_grants_v4;
ALTER TABLE roles DROP COLUMN manage_own_api_keys;
DROP TABLE api_keys;
-- +goose StatementEnd
