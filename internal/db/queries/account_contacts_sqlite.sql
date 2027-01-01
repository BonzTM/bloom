-- name: DeleteExpiredEmailConfirmations :exec
DELETE FROM account_email_confirmations WHERE expires_at <= sqlc.arg(expired_at);
