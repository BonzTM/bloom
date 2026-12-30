-- name: LockDueMediaUserExpiry :one
SELECT id FROM media_user_expiries
WHERE state = 'scheduled' AND next_attempt_at <= sqlc.arg(due_at)
  AND (lease_token = '' OR lease_expires_at <= sqlc.arg(due_at))
ORDER BY next_attempt_at, id LIMIT 1
FOR UPDATE SKIP LOCKED;
