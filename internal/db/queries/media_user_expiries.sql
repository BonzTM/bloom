-- name: ListMediaUserExpiries :many
SELECT id, media_server_id, media_user_id, username, expires_at, action, state, attempts,
       next_attempt_at, lease_token, lease_expires_at, last_error, created_at, updated_at
FROM media_user_expiries
WHERE media_server_id = sqlc.arg(media_server_id)
ORDER BY media_user_id
LIMIT sqlc.arg(page_size);

-- name: SetMediaUserExpiry :execrows
INSERT INTO media_user_expiries (
    id, media_server_id, media_user_id, username, expires_at, action, state, attempts,
    next_attempt_at, lease_token, lease_expires_at, last_error, created_at, updated_at
) VALUES (
    sqlc.arg(id), sqlc.arg(media_server_id), sqlc.arg(media_user_id), sqlc.arg(username),
    sqlc.arg(expires_at), sqlc.arg(action), 'scheduled', 0,
    sqlc.arg(next_attempt_at), '', NULL, '', sqlc.arg(created_at), sqlc.arg(updated_at)
)
ON CONFLICT (media_server_id, media_user_id) DO UPDATE SET
    username = excluded.username,
    expires_at = excluded.expires_at,
    action = excluded.action,
    state = 'scheduled',
    attempts = 0,
    next_attempt_at = excluded.next_attempt_at,
    lease_token = '',
    lease_expires_at = NULL,
    last_error = '',
    updated_at = excluded.updated_at
WHERE media_user_expiries.lease_token = ''
   OR media_user_expiries.lease_expires_at <= excluded.updated_at;

-- name: ClearMediaUserExpiry :execrows
DELETE FROM media_user_expiries
WHERE media_server_id = sqlc.arg(media_server_id) AND media_user_id = sqlc.arg(media_user_id)
  AND (lease_token = '' OR lease_expires_at <= sqlc.arg(cleared_at));

-- name: MediaUserExpiryExists :one
SELECT EXISTS (
    SELECT 1 FROM media_user_expiries
    WHERE media_server_id = sqlc.arg(media_server_id) AND media_user_id = sqlc.arg(media_user_id)
);

-- name: ForgetMediaUserExpiry :exec
DELETE FROM media_user_expiries
WHERE media_server_id = sqlc.arg(media_server_id) AND media_user_id = sqlc.arg(media_user_id);

-- name: ForgetDueMediaUserExpiry :exec
DELETE FROM media_user_expiries
WHERE media_server_id = sqlc.arg(media_server_id) AND media_user_id = sqlc.arg(media_user_id)
  AND (state <> 'scheduled' OR expires_at <= sqlc.arg(due_by));

-- name: HoldsMediaUserExpiry :one
SELECT EXISTS (
    SELECT 1 FROM media_user_expiries
    WHERE id = sqlc.arg(id) AND lease_token = sqlc.arg(lease_token)
);

-- name: ClaimMediaUserExpiry :one
UPDATE media_user_expiries SET
    lease_token = sqlc.arg(lease_token), lease_expires_at = sqlc.arg(lease_expires_at),
    attempts = attempts + 1, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
RETURNING id, media_server_id, media_user_id, username, expires_at, action, state, attempts,
          next_attempt_at, lease_token, lease_expires_at, last_error, created_at, updated_at;

-- name: SettleMediaUserExpiry :execrows
UPDATE media_user_expiries SET
    state = sqlc.arg(state), next_attempt_at = sqlc.arg(next_attempt_at),
    lease_token = '', lease_expires_at = NULL,
    attempts = attempts - sqlc.arg(given_back),
    last_error = sqlc.arg(last_error), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND lease_token = sqlc.arg(lease_token);

-- name: RemoveClaimedMediaUserExpiry :execrows
DELETE FROM media_user_expiries
WHERE id = sqlc.arg(id) AND lease_token = sqlc.arg(lease_token);
