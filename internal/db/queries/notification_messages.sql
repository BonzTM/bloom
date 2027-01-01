-- The second outbox. An older version does not know it, so it holds the messages
-- that such a version would deliver to the wrong people or refuse. In the same way,
-- this version leaves a message of a kind that it does not know to the newer version
-- that wrote it.

-- name: CreateNotificationMessage :exec
INSERT INTO notification_messages (
    id, channel_id, event_id, recipient_account_id, channel_kind, event_type, payload_json, status,
    next_attempt_at, created_at, updated_at
) VALUES (
    sqlc.arg(id), sqlc.arg(channel_id), sqlc.arg(event_id), sqlc.arg(recipient_account_id),
    sqlc.arg(channel_kind), sqlc.arg(event_type), sqlc.arg(payload_json), 'pending', sqlc.arg(at), sqlc.arg(at), sqlc.arg(at)
);

-- name: FailExhaustedNotificationMessages :exec
UPDATE notification_messages SET status = 'failed', lease_token = '', lease_expires_at = NULL,
    last_error = 'attempt limit reached', updated_at = sqlc.arg(updated_at)
WHERE status = 'pending' AND attempts >= 8 AND (lease_token = '' OR lease_expires_at <= sqlc.arg(updated_at));

-- name: ClaimNotificationMessage :one
UPDATE notification_messages SET
    lease_token = sqlc.arg(lease_token), lease_expires_at = sqlc.arg(lease_expires_at),
    attempts = attempts + 1, updated_at = sqlc.arg(updated_at)
WHERE id = (
    SELECT candidate.id FROM notification_messages AS candidate
    JOIN notification_channels AS channel ON channel.id = candidate.channel_id
    WHERE candidate.status = 'pending' AND (candidate.event_id IS NOT NULL OR candidate.event_type IN ('problem.reported', 'problem.resolved')) AND candidate.next_attempt_at <= sqlc.arg(due_at) AND candidate.attempts < 8
      AND (candidate.lease_token = '' OR candidate.lease_expires_at <= sqlc.arg(due_at))
      AND channel.enabled = TRUE AND channel.deleted_at IS NULL
    ORDER BY candidate.next_attempt_at, candidate.created_at, candidate.id LIMIT 1
)
AND status = 'pending' AND next_attempt_at <= sqlc.arg(due_at) AND attempts < 8
AND (lease_token = '' OR lease_expires_at <= sqlc.arg(due_at))
RETURNING *;

-- name: HoldsNotificationMessage :one
SELECT EXISTS (
    SELECT 1 FROM notification_messages
    WHERE id = sqlc.arg(id) AND status = 'pending' AND lease_token = sqlc.arg(lease_token)
      AND lease_expires_at > sqlc.arg(at)
);

-- name: ListNotificationMessages :many
SELECT message.* FROM notification_messages AS message
WHERE message.channel_id = sqlc.arg(channel_id) AND (message.event_id IS NOT NULL OR message.event_type IN ('problem.reported', 'problem.resolved'))
  AND (message.created_at < sqlc.arg(after_created_at)
       OR (message.created_at = sqlc.arg(after_created_at) AND message.id < sqlc.arg(after_id)))
ORDER BY message.created_at DESC, message.id DESC LIMIT sqlc.arg(page_size);

-- name: CompleteNotificationMessage :execrows
UPDATE notification_messages SET status = 'sent', sent_at = sqlc.arg(sent_at),
    lease_token = '', lease_expires_at = NULL, last_error = '', updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND status = 'pending' AND lease_token = sqlc.arg(lease_token);

-- name: RescheduleNotificationMessage :execrows
UPDATE notification_messages SET status = sqlc.arg(status), next_attempt_at = sqlc.arg(next_attempt_at),
    lease_token = '', lease_expires_at = NULL, last_error = sqlc.arg(last_error), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND status = 'pending' AND lease_token = sqlc.arg(lease_token);

-- name: FailPendingNotificationMessages :exec
UPDATE notification_messages SET status = 'failed', lease_token = '', lease_expires_at = NULL,
    last_error = 'channel disabled', updated_at = sqlc.arg(updated_at)
WHERE channel_id = sqlc.arg(channel_id) AND status = 'pending'
  AND (lease_token = '' OR lease_expires_at <= sqlc.arg(updated_at));

-- name: CountPendingNotificationMessages :one
SELECT COUNT(*) FROM notification_messages WHERE status = 'pending' AND (event_id IS NOT NULL OR event_type IN ('problem.reported', 'problem.resolved'));

-- name: PruneNotificationMessages :execrows
-- It also removes what waits for a disabled channel. An older version disables a
-- channel without ending the messages that it does not know.
DELETE FROM notification_messages WHERE id IN (
    SELECT candidate.id FROM notification_messages AS candidate
    JOIN notification_channels AS channel ON channel.id = candidate.channel_id
    WHERE candidate.updated_at < sqlc.arg(before_at)
      AND (candidate.status IN ('sent', 'failed')
           OR (channel.enabled = FALSE AND (candidate.lease_token = '' OR candidate.lease_expires_at < sqlc.arg(before_at))))
    ORDER BY candidate.updated_at, candidate.id LIMIT sqlc.arg(batch_size)
);
