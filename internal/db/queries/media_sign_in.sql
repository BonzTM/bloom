-- Media-server sign-in queries are shared by SQLite and PostgreSQL.

-- name: GetMediaServerSignIn :one
SELECT ms.id, ms.name, ms.sign_in_enabled, ms.sign_in_default_role_id, ms.match_usernames,
       ms.sign_in_epoch, r.name AS default_role_name
FROM media_servers AS ms
LEFT JOIN roles AS r ON r.id = ms.sign_in_default_role_id
WHERE ms.id = sqlc.arg(id);

-- name: ListMediaServerSignIns :many
SELECT ms.id, ms.name
FROM media_servers AS ms
WHERE ms.sign_in_enabled = sqlc.arg(enabled)
ORDER BY ms.name_key, ms.id
LIMIT sqlc.arg(page_size);

-- name: SetMediaServerSignIn :execrows
UPDATE media_servers
SET sign_in_enabled = sqlc.arg(sign_in_enabled),
    sign_in_default_role_id = sqlc.arg(sign_in_default_role_id),
    match_usernames = sqlc.arg(match_usernames),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: GetMediaUserAccount :one
SELECT a.id, a.username, a.password_hash, a.disabled, a.created_at, a.session_generation, a.created_by_media_sign_in, a.never_match_username,
       amu.source, amu.updated_at, amu.sign_in_authorized_at, amu.suppressed_at, amu.holder_removed_at, amu.sign_in_epoch
FROM account_media_users AS amu
JOIN accounts AS a ON a.id = amu.account_id
WHERE amu.media_server_id = sqlc.arg(media_server_id)
  AND amu.media_user_id = sqlc.arg(media_user_id);

-- name: GetAccountMediaUserLink :one
SELECT media_user_id, source, updated_at, sign_in_authorized_at, suppressed_at, holder_removed_at, sign_in_epoch
FROM account_media_users
WHERE account_id = sqlc.arg(account_id) AND media_server_id = sqlc.arg(media_server_id);

-- name: AuthorizeAccountMediaUser :exec
-- Writes a link whose media user may sign in as the account.
INSERT INTO account_media_users (
    account_id, media_server_id, media_user_id, username, source, created_at, updated_at, sign_in_authorized_at,
    sign_in_confirmed_at
) VALUES (
    sqlc.arg(account_id), sqlc.arg(media_server_id), sqlc.arg(media_user_id), sqlc.arg(username),
    sqlc.arg(source), sqlc.arg(created_at), sqlc.arg(updated_at), sqlc.arg(sign_in_authorized_at),
    sqlc.arg(sign_in_confirmed_at)
)
ON CONFLICT (account_id, media_server_id) DO UPDATE SET
    sign_in_refused_at = CASE
        WHEN account_media_users.media_user_id = excluded.media_user_id THEN account_media_users.sign_in_refused_at
    END,
    media_user_id = excluded.media_user_id,
    username = excluded.username,
    source = excluded.source,
    updated_at = excluded.updated_at,
    sign_in_authorized_at = excluded.sign_in_authorized_at,
    sign_in_confirmed_at = excluded.sign_in_confirmed_at,
    suppressed_at = NULL,
    holder_removed_at = NULL;

-- name: SuppressAccountMediaUser :execrows
UPDATE account_media_users
SET suppressed_at = sqlc.arg(suppressed_at),
    updated_at = sqlc.arg(updated_at),
    holder_removed_at = sqlc.arg(holder_removed_at)
WHERE account_id = sqlc.arg(account_id)
  AND media_server_id = sqlc.arg(media_server_id)
  AND suppressed_at IS NULL;

-- name: DeleteMediaUserLink :execrows
DELETE FROM account_media_users
WHERE media_server_id = sqlc.arg(media_server_id)
  AND media_user_id = sqlc.arg(media_user_id);

-- name: DeleteSuppressedMediaUserLinks :execrows
DELETE FROM account_media_users
WHERE media_server_id = sqlc.arg(media_server_id)
  AND media_user_id = sqlc.arg(media_user_id)
  AND account_id <> sqlc.arg(account_id)
  AND suppressed_at IS NOT NULL;

-- name: BlockAccountMediaMatch :exec
INSERT INTO account_media_match_blocks (account_id, media_server_id)
VALUES (sqlc.arg(account_id), sqlc.arg(media_server_id))
ON CONFLICT DO NOTHING;

-- name: BlockOtherMediaMatches :exec
-- Runs before other accounts lose their link to a media user, so that an equal
-- username does not restore it later.
INSERT INTO account_media_match_blocks (account_id, media_server_id)
SELECT link.account_id, link.media_server_id
FROM account_media_users AS link
WHERE link.media_server_id = sqlc.arg(media_server_id)
  AND link.media_user_id = sqlc.arg(media_user_id)
  AND link.account_id <> sqlc.arg(account_id)
ON CONFLICT DO NOTHING;

-- name: AdvanceServerSignInEpoch :exec
UPDATE media_servers SET sign_in_epoch = sign_in_epoch + 1
WHERE id = sqlc.arg(id);

-- name: AdvanceMediaUserSignInEpoch :exec
UPDATE account_media_users SET sign_in_epoch = sign_in_epoch + 1
WHERE media_server_id = sqlc.arg(media_server_id)
  AND media_user_id IN (sqlc.arg(compact_id), sqlc.arg(hyphenated_id));

-- name: RefuseMediaUserSignIn :exec
UPDATE account_media_users SET sign_in_refused_at = sqlc.arg(refused_at)
WHERE media_server_id = sqlc.arg(media_server_id)
  AND media_user_id IN (sqlc.arg(compact_id), sqlc.arg(hyphenated_id));

-- name: ConfirmMediaUserSignIn :exec
UPDATE account_media_users SET sign_in_refused_at = NULL, sign_in_confirmed_at = sqlc.arg(confirmed_at)
WHERE media_server_id = sqlc.arg(media_server_id)
  AND media_user_id IN (sqlc.arg(compact_id), sqlc.arg(hyphenated_id));

-- name: MediaUserIsLocked :one
-- True while an operation that changes the media user is still running.
SELECT EXISTS (
    SELECT 1 FROM media_user_locks
    WHERE media_server_id = sqlc.arg(media_server_id) AND media_user_id = sqlc.arg(media_user_id)
      AND expires_at > sqlc.arg(at)
);

-- name: ListServerSignInLinks :many
SELECT account_id, media_user_id, sign_in_refused_at, sign_in_confirmed_at
FROM account_media_users
WHERE media_server_id = sqlc.arg(media_server_id) AND account_id > sqlc.arg(after_account_id)
  AND suppressed_at IS NULL AND sign_in_authorized_at = updated_at
ORDER BY account_id
LIMIT sqlc.arg(page_size);
