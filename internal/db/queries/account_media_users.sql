-- name: GetAccountMediaUser :one
SELECT amu.account_id, amu.media_server_id, ms.name AS media_server_name,
       amu.media_user_id, amu.username, amu.source, amu.created_at, amu.updated_at, amu.suppressed_at,
       amu.sign_in_authorized_at, amu.holder_removed_at, ms.match_usernames, a.never_match_username
FROM account_media_users AS amu
JOIN media_servers AS ms ON ms.id = amu.media_server_id
JOIN accounts AS a ON a.id = amu.account_id
WHERE amu.account_id = sqlc.arg(account_id)
  AND amu.media_server_id = sqlc.arg(media_server_id)
  AND amu.suppressed_at IS NULL;

-- name: ListAccountMediaUsers :many
SELECT amu.account_id, amu.media_server_id, ms.name AS media_server_name,
       amu.media_user_id, amu.username, amu.source, amu.created_at, amu.updated_at, amu.suppressed_at,
       amu.sign_in_authorized_at, amu.holder_removed_at, ms.match_usernames, a.never_match_username
FROM account_media_users AS amu
JOIN media_servers AS ms ON ms.id = amu.media_server_id
JOIN accounts AS a ON a.id = amu.account_id
WHERE amu.account_id = sqlc.arg(account_id)
  AND (CAST(sqlc.arg(include_suppressed) AS INTEGER) = 1 OR amu.suppressed_at IS NULL)
ORDER BY ms.name_key, amu.media_server_id
LIMIT sqlc.arg(page_size);

-- name: CreateAccountMediaUserIfAbsent :execrows
INSERT INTO account_media_users (
    account_id, media_server_id, media_user_id, username, source, created_at, updated_at
) VALUES (
    sqlc.arg(account_id), sqlc.arg(media_server_id), sqlc.arg(media_user_id),
    sqlc.arg(username), sqlc.arg(source), sqlc.arg(created_at), sqlc.arg(updated_at)
)
ON CONFLICT DO NOTHING;

-- name: CreateMatchedAccountMediaUser :execrows
-- The settings are read by the insert itself, so a match never outlives a change
-- that turned matching off.
INSERT INTO account_media_users (
    account_id, media_server_id, media_user_id, username, source, created_at, updated_at
)
SELECT a.id, ms.id, sqlc.arg(media_user_id), sqlc.arg(username), 'match', sqlc.arg(created_at), sqlc.arg(updated_at)
FROM accounts AS a
JOIN media_servers AS ms ON ms.id = sqlc.arg(media_server_id)
WHERE a.id = sqlc.arg(account_id)
  AND ms.match_usernames = sqlc.arg(matching)
  AND a.never_match_username <> sqlc.arg(matching)
  AND NOT EXISTS (
      SELECT 1 FROM account_media_match_blocks AS block
      WHERE block.account_id = a.id AND block.media_server_id = ms.id
  )
ON CONFLICT DO NOTHING;

-- name: ListMediaServerAccountLinks :many
SELECT amu.account_id, accounts.username AS account_username, amu.media_user_id
FROM account_media_users AS amu
JOIN accounts ON accounts.id = amu.account_id
JOIN media_servers AS ms ON ms.id = amu.media_server_id
WHERE amu.media_server_id = sqlc.arg(media_server_id)
  AND amu.suppressed_at IS NULL
  AND (amu.source <> 'match' OR amu.sign_in_authorized_at = amu.updated_at
       OR (ms.match_usernames = sqlc.arg(matching) AND accounts.never_match_username <> sqlc.arg(matching)))
ORDER BY amu.media_user_id
LIMIT sqlc.arg(page_size);
