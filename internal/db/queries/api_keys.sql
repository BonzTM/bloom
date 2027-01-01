-- API keys (ADR 0017). internal/db/api_keys.go checks who may change them.

-- name: CreateAPIKey :exec
INSERT INTO api_keys (id, account_id, name, key_hash, created_at, expires_at)
VALUES (sqlc.arg(id), sqlc.arg(account_id), sqlc.arg(name), sqlc.arg(key_hash), sqlc.arg(created_at), sqlc.narg(expires_at));

-- name: GetAPIKeyByHash :one
SELECT id, account_id, name, created_at, expires_at
FROM api_keys
WHERE key_hash = sqlc.arg(key_hash);

-- name: ListAccountAPIKeys :many
SELECT id, account_id, name, created_at, expires_at
FROM api_keys
WHERE account_id = sqlc.arg(account_id)
ORDER BY created_at DESC, id
LIMIT sqlc.arg(page_size);

-- name: DeleteAPIKey :execrows
DELETE FROM api_keys
WHERE id = sqlc.arg(id) AND account_id = sqlc.arg(account_id);

-- name: CountAccountIdentities :one
SELECT COUNT(*) FROM account_identities
WHERE account_id = sqlc.arg(account_id) AND issuer = CAST(sqlc.arg(issuer) AS TEXT);

-- name: ListAccountSignInLinks :many
-- The media users that may sign in as the account, also one that its server refused.
SELECT amu.media_server_id, amu.media_user_id, amu.sign_in_epoch, amu.sign_in_confirmed_at, amu.sign_in_refused_at
FROM account_media_users AS amu
JOIN media_servers AS ms ON ms.id = amu.media_server_id
WHERE amu.account_id = sqlc.arg(account_id) AND ms.sign_in_enabled = sqlc.arg(enabled)
  AND amu.suppressed_at IS NULL AND amu.sign_in_authorized_at = amu.updated_at
ORDER BY amu.media_server_id
LIMIT sqlc.arg(page_size);
