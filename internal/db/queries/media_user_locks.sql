-- name: AcquireMediaUserLock :execrows
INSERT INTO media_user_locks (media_server_id, media_user_id, token, expires_at)
VALUES (sqlc.arg(media_server_id), sqlc.arg(media_user_id), sqlc.arg(token), sqlc.arg(expires_at))
ON CONFLICT (media_server_id, media_user_id) DO UPDATE SET
    token = excluded.token,
    expires_at = excluded.expires_at
WHERE media_user_locks.expires_at <= sqlc.arg(acquired_at);

-- name: RenewMediaUserLock :execrows
UPDATE media_user_locks SET expires_at = sqlc.arg(expires_at)
WHERE media_server_id = sqlc.arg(media_server_id) AND media_user_id = sqlc.arg(media_user_id)
  AND token = sqlc.arg(token);

-- name: ReleaseMediaUserLock :exec
DELETE FROM media_user_locks
WHERE media_server_id = sqlc.arg(media_server_id) AND media_user_id = sqlc.arg(media_user_id)
  AND token = sqlc.arg(token);
