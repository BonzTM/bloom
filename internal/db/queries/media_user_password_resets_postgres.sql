-- The resets of every server. It waits for none of them, because the delete of another
-- server can hold some. The next cleanup takes what it leaves.
-- name: DeleteExpiredMediaUserPasswordResets :exec
DELETE FROM media_user_password_resets
WHERE (media_server_id, media_user_id) IN (
    SELECT expired.media_server_id, expired.media_user_id FROM media_user_password_resets AS expired
    WHERE expired.expires_at <= sqlc.arg(expired_at)
    FOR UPDATE SKIP LOCKED
);
