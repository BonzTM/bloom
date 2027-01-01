-- name: DeleteExpiredMediaUserPasswordResets :exec
DELETE FROM media_user_password_resets WHERE expires_at <= sqlc.arg(expired_at);
