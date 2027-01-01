-- name: GetAccountContact :one
SELECT account.id,
       COALESCE(contact.email, '') AS email,
       COALESCE(contact.discord_id, '') AS discord_id,
       COALESCE(contact.problem_emails, TRUE) AS problem_emails,
       COALESCE(contact.problem_mentions, FALSE) AS problem_mentions
FROM accounts AS account
LEFT JOIN account_contacts AS contact ON contact.account_id = account.id
WHERE account.id = sqlc.arg(account_id);

-- name: GetPendingAccountEmail :one
SELECT email, expires_at FROM account_email_confirmations
WHERE account_id = sqlc.arg(account_id) AND expires_at > sqlc.arg(at);

-- name: DeleteExpiredEmailConfirmations :exec
DELETE FROM account_email_confirmations WHERE expires_at <= sqlc.arg(expired_at);

-- name: ReplaceEmailConfirmation :exec
INSERT INTO account_email_confirmations (account_id, email, code_hash, expires_at, created_at)
VALUES (sqlc.arg(account_id), sqlc.arg(email), sqlc.arg(code_hash), sqlc.arg(expires_at), sqlc.arg(created_at))
ON CONFLICT (account_id) DO UPDATE SET
    email = excluded.email, code_hash = excluded.code_hash,
    expires_at = excluded.expires_at, created_at = excluded.created_at;

-- name: TakeEmailConfirmation :one
DELETE FROM account_email_confirmations
WHERE account_id = sqlc.arg(account_id) AND code_hash = sqlc.arg(code_hash) AND expires_at > sqlc.arg(at)
RETURNING email;

-- name: DropEmailConfirmation :exec
DELETE FROM account_email_confirmations
WHERE account_id = sqlc.arg(account_id) AND code_hash = sqlc.arg(code_hash);

-- name: DeleteEmailConfirmations :exec
DELETE FROM account_email_confirmations WHERE account_id = sqlc.arg(account_id);

-- name: SetAccountEmail :execrows
INSERT INTO account_contacts (account_id, email, updated_at)
SELECT account.id, sqlc.arg(email), sqlc.arg(updated_at) FROM accounts AS account
WHERE account.id = sqlc.arg(account_id)
ON CONFLICT (account_id) DO UPDATE SET email = excluded.email, updated_at = excluded.updated_at;

-- name: SetAccountDiscordID :execrows
INSERT INTO account_contacts (account_id, discord_id, updated_at)
SELECT account.id, sqlc.arg(discord_id), sqlc.arg(updated_at) FROM accounts AS account
WHERE account.id = sqlc.arg(account_id)
ON CONFLICT (account_id) DO UPDATE SET discord_id = excluded.discord_id, updated_at = excluded.updated_at;

-- name: SetAccountProblemContacts :execrows
INSERT INTO account_contacts (account_id, problem_emails, problem_mentions, updated_at)
SELECT account.id, sqlc.arg(problem_emails), sqlc.arg(problem_mentions), sqlc.arg(updated_at) FROM accounts AS account
WHERE account.id = sqlc.arg(account_id)
ON CONFLICT (account_id) DO UPDATE SET problem_emails = excluded.problem_emails,
    problem_mentions = excluded.problem_mentions, updated_at = excluded.updated_at;
