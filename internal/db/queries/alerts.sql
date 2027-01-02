-- name: GetAlertWatch :one
SELECT holder, beats FROM alert_watch WHERE singleton = 1;

-- name: PassAlertWatch :execrows
UPDATE alert_watch SET holder = sqlc.arg(holder), beats = beats + 1
WHERE singleton = 1 AND holder = sqlc.arg(seen_holder) AND beats = sqlc.arg(seen_beats);

-- The first statement of each change, so that no process writes after it lost the watch.
-- name: BeatAlertWatch :execrows
UPDATE alert_watch SET beats = beats + 1 WHERE singleton = 1 AND holder = sqlc.arg(holder);

-- name: ListAlerts :many
SELECT id, kind, subject, name, reason, since, opened_at, quiet, counted_ms FROM alerts
ORDER BY opened_at DESC, id;

-- name: SaveAlert :exec
INSERT INTO alerts (id, kind, subject, name, reason, since, opened_at, quiet, counted_ms)
VALUES (
    sqlc.arg(id), sqlc.arg(kind), sqlc.arg(subject), sqlc.arg(name), sqlc.arg(reason),
    sqlc.arg(since), sqlc.arg(opened_at), sqlc.arg(quiet), sqlc.arg(counted_ms)
)
ON CONFLICT (id) DO UPDATE SET
    name = excluded.name, reason = excluded.reason, since = excluded.since, opened_at = excluded.opened_at,
    quiet = excluded.quiet, counted_ms = excluded.counted_ms;

-- name: DeleteAlert :exec
DELETE FROM alerts WHERE id = sqlc.arg(id);

-- name: ListHealthAlertChannels :many
SELECT id, kind FROM notification_channels
WHERE enabled = TRUE AND deleted_at IS NULL AND health_alerts = TRUE
ORDER BY id;

-- name: ListToldAlertChannels :many
SELECT channel.id, channel.kind, told.message_id FROM alert_channels AS told
JOIN notification_channels AS channel ON channel.id = told.channel_id
WHERE told.alert_id = sqlc.arg(alert_id)
  AND channel.enabled = TRUE AND channel.deleted_at IS NULL AND channel.health_alerts = TRUE
ORDER BY channel.id;

-- name: AddAlertChannel :exec
INSERT INTO alert_channels (alert_id, channel_id, message_id)
VALUES (sqlc.arg(alert_id), sqlc.arg(channel_id), sqlc.arg(message_id));

-- A message that is on its way keeps its lease and its own result. It was its last attempt.
-- name: CancelAlertMessages :exec
UPDATE notification_messages SET
    status = CASE WHEN lease_token = '' OR lease_expires_at <= sqlc.arg(at) THEN 'failed' ELSE status END,
    attempts = CASE WHEN lease_token = '' OR lease_expires_at <= sqlc.arg(at) THEN attempts ELSE 8 END,
    last_error = 'the cause of this alert does not exist any more', updated_at = sqlc.arg(at)
WHERE status = 'pending' AND id IN (SELECT message_id FROM alert_channels WHERE alert_id = sqlc.arg(alert_id));

-- A channel that turns alerts off hears nothing more of the open ones, also after it
-- turned them on again.
-- name: ForgetAlertsOfChannel :exec
DELETE FROM alert_channels WHERE channel_id = sqlc.arg(channel_id);

-- A disabled channel loses the messages that wait. Without the first one of an alert, it
-- must not get the one about the end.
-- name: ForgetUnsentAlertsOfChannel :exec
DELETE FROM alert_channels WHERE alert_channels.channel_id = sqlc.arg(channel_id)
  AND message_id IN (
    SELECT message.id FROM notification_messages AS message
    WHERE message.status = 'pending' AND (message.lease_token = '' OR message.lease_expires_at <= sqlc.arg(at))
  );

-- name: CancelAlertsOfChannel :exec
UPDATE notification_messages SET
    status = CASE WHEN lease_token = '' OR lease_expires_at <= sqlc.arg(at) THEN 'failed' ELSE status END,
    attempts = CASE WHEN lease_token = '' OR lease_expires_at <= sqlc.arg(at) THEN attempts ELSE 8 END,
    last_error = 'alerts turned off for this channel', updated_at = sqlc.arg(at)
WHERE status = 'pending' AND channel_id = sqlc.arg(channel_id) AND event_type IN ('alert.opened', 'alert.ended');
