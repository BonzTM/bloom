-- name: ReplaceMediaUserPasswordReset :exec
INSERT INTO media_user_password_resets (
    media_server_id, media_user_id, username, code_hash, created_by_account_id, expires_at, created_at
) VALUES (
    sqlc.arg(media_server_id), sqlc.arg(media_user_id), sqlc.arg(username), sqlc.arg(code_hash),
    sqlc.arg(created_by_account_id), sqlc.arg(expires_at), sqlc.arg(created_at)
)
ON CONFLICT (media_server_id, media_user_id) DO UPDATE SET
    username = excluded.username,
    code_hash = excluded.code_hash,
    created_by_account_id = excluded.created_by_account_id,
    expires_at = excluded.expires_at,
    created_at = excluded.created_at,
    claim_token = '';

-- name: DeleteExpiredMediaUserPasswordResets :exec
DELETE FROM media_user_password_resets WHERE expires_at <= sqlc.arg(expired_at);

-- name: FindMediaUserPasswordReset :one
SELECT media_server_id, media_user_id, username, code_hash, created_by_account_id, expires_at, created_at, claim_token
FROM media_user_password_resets
WHERE code_hash = sqlc.arg(code_hash) AND expires_at > sqlc.arg(at) AND claim_token = '';

-- name: ClaimMediaUserPasswordReset :execrows
UPDATE media_user_password_resets SET claim_token = sqlc.arg(claim_token)
WHERE code_hash = sqlc.arg(code_hash) AND expires_at > sqlc.arg(at) AND claim_token = '';

-- name: ReleaseMediaUserPasswordReset :exec
UPDATE media_user_password_resets SET claim_token = ''
WHERE code_hash = sqlc.arg(code_hash) AND claim_token = sqlc.arg(claim_token);

-- name: CompleteMediaUserPasswordReset :exec
DELETE FROM media_user_password_resets
WHERE code_hash = sqlc.arg(code_hash) AND claim_token = sqlc.arg(claim_token);
