-- PostgreSQL account queries whose parameter syntax is engine-specific.

-- name: ListAdminAccounts :many
SELECT a.id, a.username, a.username_key, a.created_at, a.disabled,
       CASE WHEN a.password_hash IS NULL THEN FALSE ELSE TRUE END AS has_local,
       EXISTS (SELECT 1 FROM account_identities AS ai WHERE ai.account_id = a.id AND ai.provider = 'oidc') AS has_oidc,
       EXISTS (
           SELECT 1 FROM account_media_users AS amu JOIN media_servers AS ms ON ms.id = amu.media_server_id
           WHERE amu.account_id = a.id AND ms.sign_in_enabled AND amu.suppressed_at IS NULL
             AND amu.sign_in_authorized_at = amu.updated_at
       ) AS has_media_server
FROM accounts AS a
WHERE (CAST(sqlc.arg(search_key) AS TEXT) = ''
       OR POSITION(CAST(sqlc.arg(search_key) AS TEXT) IN a.username_key) > 0)
  AND (a.username_key COLLATE "C" > sqlc.arg(after_username_key)
       OR (a.username_key COLLATE "C" = sqlc.arg(after_username_key) AND a.id > sqlc.arg(after_id)))
-- The accounts table is small; explicit C ordering guarantees engine parity without a collation-specific index.
ORDER BY a.username_key COLLATE "C", a.id
LIMIT sqlc.arg(page_size);

-- name: GetAdminAccount :one
SELECT a.id, a.username, a.username_key, a.created_at, a.disabled,
       CASE WHEN a.password_hash IS NULL THEN FALSE ELSE TRUE END AS has_local,
       EXISTS (SELECT 1 FROM account_identities AS ai WHERE ai.account_id = a.id AND ai.provider = 'oidc') AS has_oidc,
       EXISTS (
           SELECT 1 FROM account_media_users AS amu JOIN media_servers AS ms ON ms.id = amu.media_server_id
           WHERE amu.account_id = a.id AND ms.sign_in_enabled AND amu.suppressed_at IS NULL
             AND amu.sign_in_authorized_at = amu.updated_at
       ) AS has_media_server
FROM accounts AS a
WHERE a.id = sqlc.arg(id);

-- name: ListAdminAccountRoles :many
SELECT ar.account_id, r.id AS role_id, r.name, ar.source
FROM account_roles AS ar
JOIN roles AS r ON r.id = ar.role_id
WHERE ar.account_id IN (
    SELECT value FROM jsonb_array_elements_text(CAST(sqlc.arg(account_ids_json) AS jsonb))
)
ORDER BY ar.account_id, r.name COLLATE "C", ar.source
LIMIT sqlc.arg(row_limit);

-- name: ListAdminAccountMediaUsers :many
SELECT amu.account_id, amu.media_server_id, ms.name AS media_server_name,
       amu.media_user_id, amu.username, amu.source, amu.created_at, amu.updated_at, amu.suppressed_at,
       amu.sign_in_authorized_at, amu.holder_removed_at, ms.match_usernames, a.never_match_username
FROM account_media_users AS amu
JOIN media_servers AS ms ON ms.id = amu.media_server_id
JOIN accounts AS a ON a.id = amu.account_id
WHERE amu.account_id IN (
    SELECT value FROM jsonb_array_elements_text(CAST(sqlc.arg(account_ids_json) AS jsonb))
)
ORDER BY amu.account_id, ms.name_key, amu.media_server_id
LIMIT sqlc.arg(row_limit);

-- name: UsernamesByAccountIDs :many
SELECT id, username
FROM accounts
WHERE id IN (
    SELECT value FROM jsonb_array_elements_text(CAST(sqlc.arg(account_ids_json) AS jsonb))
)
ORDER BY id;
