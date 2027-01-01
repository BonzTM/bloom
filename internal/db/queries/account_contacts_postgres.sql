-- The confirmations of every account. It waits for none of them, because the delete of an
-- account can hold one. The next cleanup takes what it leaves.
-- name: DeleteExpiredEmailConfirmations :exec
DELETE FROM account_email_confirmations
WHERE account_id IN (
    SELECT expired.account_id FROM account_email_confirmations AS expired
    WHERE expired.expires_at <= sqlc.arg(expired_at)
    FOR UPDATE SKIP LOCKED
);
