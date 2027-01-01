-- Notification channel and durable outbox queries shared by both engines.

-- name: CreateNotificationChannel :exec
INSERT INTO notification_channels (
    id, kind, name, name_key, target, settings_json, secret_ciphertext, key_id,
    enabled, degraded_at, consecutive_failures, created_at, updated_at
) VALUES (
    sqlc.arg(id), sqlc.arg(kind), sqlc.arg(name), sqlc.arg(name_key), sqlc.arg(target),
    sqlc.arg(settings_json), sqlc.arg(secret_ciphertext), sqlc.arg(key_id), sqlc.arg(enabled),
    sqlc.arg(degraded_at), sqlc.arg(consecutive_failures), sqlc.arg(created_at), sqlc.arg(updated_at)
);

-- name: AddNotificationSubscription :exec
INSERT INTO notification_channel_subscriptions (channel_id, event_type)
VALUES (sqlc.arg(channel_id), sqlc.arg(event_type));

-- name: DeleteNotificationSubscriptions :exec
DELETE FROM notification_channel_subscriptions WHERE channel_id = sqlc.arg(channel_id);

-- name: GetNotificationSubscriptions :many
SELECT event_type FROM notification_channel_subscriptions
WHERE channel_id = sqlc.arg(channel_id) ORDER BY event_type;

-- name: GetNotificationChannel :one
SELECT id, kind, name, target, settings_json, secret_ciphertext, key_id, enabled,
       degraded_at, consecutive_failures, created_at, updated_at, problem_reports
FROM notification_channels WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: ListNotificationChannels :many
SELECT id, kind, name, target, settings_json, enabled, degraded_at,
       consecutive_failures, created_at, updated_at, problem_reports
FROM notification_channels
WHERE deleted_at IS NULL AND name_key > sqlc.arg(after_name_key)
ORDER BY name_key, id LIMIT sqlc.arg(page_size);

-- name: UpdateNotificationChannel :execrows
UPDATE notification_channels SET
    kind = sqlc.arg(kind), name = sqlc.arg(name), name_key = sqlc.arg(name_key),
    target = sqlc.arg(target), settings_json = sqlc.arg(settings_json),
    secret_ciphertext = sqlc.arg(secret_ciphertext), key_id = sqlc.arg(key_id),
    enabled = sqlc.arg(enabled), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: FailPendingNotificationDeliveriesForChannel :execrows
UPDATE notification_outbox SET status = 'failed', lease_token = '', lease_expires_at = NULL,
    last_error = 'channel disabled', updated_at = sqlc.arg(updated_at)
WHERE channel_id = sqlc.arg(channel_id) AND status = 'pending'
  AND (lease_token = '' OR lease_expires_at <= sqlc.arg(updated_at));

-- name: DeleteNotificationChannel :execrows
UPDATE notification_channels SET enabled = FALSE, deleted_at = sqlc.arg(deleted_at),
    updated_at = sqlc.arg(deleted_at)
WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: ListSubscribedNotificationChannels :many
SELECT c.id, c.kind, c.settings_json FROM notification_channels c
JOIN notification_channel_subscriptions s ON s.channel_id = c.id
WHERE c.enabled = sqlc.arg(enabled) AND c.deleted_at IS NULL
  AND s.event_type = sqlc.arg(event_type)
ORDER BY c.id;

-- name: CreateNotificationEvent :exec
INSERT INTO notification_events (
    id, event_type, request_id, requester_id, actor_id, media_kind, title,
    request_status, reason, source_payload_json, event_sequence, occurred_at, fanned_at, created_at
) VALUES (
    sqlc.arg(id), sqlc.arg(event_type), sqlc.arg(request_id), sqlc.arg(requester_id),
    sqlc.arg(actor_id), sqlc.arg(media_kind), sqlc.arg(title), sqlc.arg(request_status),
    sqlc.arg(reason), '{}', sqlc.arg(event_sequence), sqlc.arg(occurred_at), NULL, sqlc.arg(created_at)
);

-- name: CreatePlaybackNotificationEvent :execrows
INSERT INTO notification_events (
    id, event_type, request_id, requester_id, actor_id, media_kind, title,
    request_status, reason, source_payload_json, event_sequence, occurred_at, fanned_at, created_at
) VALUES (
    sqlc.arg(id), 'playback.session_started', sqlc.arg(watch_id),
    '00000000-0000-4000-8000-000000000000', 'system', 'movie', sqlc.arg(title),
    'available', '', sqlc.arg(source_payload_json), 0, sqlc.arg(occurred_at), NULL, sqlc.arg(created_at)
)
ON CONFLICT (event_type, request_id) WHERE event_type = 'playback.session_started' DO NOTHING;

-- name: CreatePlaybackNotificationEmission :execrows
INSERT INTO playback_notification_emissions (watch_id, emitted_at)
VALUES (sqlc.arg(watch_id), sqlc.arg(emitted_at))
ON CONFLICT (watch_id) DO NOTHING;

-- name: AddNotificationEventRecipient :exec
INSERT INTO notification_event_recipients (event_id, account_id)
VALUES (sqlc.arg(event_id), sqlc.arg(account_id))
ON CONFLICT DO NOTHING;

-- name: AddAvailabilityNotificationRecipients :exec
INSERT INTO notification_event_recipients (event_id, account_id)
SELECT sqlc.arg(event_id), subscription.account_id
FROM title_availability_subscriptions AS subscription
WHERE subscription.provider = sqlc.arg(provider)
  AND subscription.provider_id = sqlc.arg(provider_id)
ON CONFLICT DO NOTHING;

-- name: AddPlaybackNotificationRecipients :exec
INSERT INTO notification_event_recipients (event_id, account_id)
SELECT sqlc.arg(event_id), link.account_id
FROM account_media_users AS link
JOIN media_servers AS server ON server.id = link.media_server_id
JOIN accounts AS account ON account.id = link.account_id
WHERE link.media_server_id = sqlc.arg(media_server_id)
  AND link.media_user_id = sqlc.arg(media_user_id)
  AND link.suppressed_at IS NULL
  -- core.AccountMediaUser.ServesData states the same rule.
  AND (link.source <> 'match' OR link.sign_in_authorized_at = link.updated_at
       OR (server.match_usernames = sqlc.arg(matching) AND account.never_match_username <> sqlc.arg(matching)))
ON CONFLICT DO NOTHING;

-- name: GetUnfannedNotificationEvent :one
SELECT id, event_type, request_id, requester_id, actor_id, media_kind, title,
       request_status, reason, source_payload_json, event_sequence, occurred_at, fanned_at, created_at
FROM notification_events
WHERE fanned_at IS NULL
ORDER BY created_at, event_sequence, id LIMIT 1;

-- name: MarkNotificationEventFanned :execrows
UPDATE notification_events SET fanned_at = sqlc.arg(fanned_at)
WHERE id = sqlc.arg(id) AND fanned_at IS NULL;

-- name: CreateNotificationOutbox :exec
INSERT INTO notification_outbox (
    id, event_id, channel_id, recipient_account_id, channel_kind, event_type, payload_json, status, attempts,
    next_attempt_at, lease_token, lease_expires_at, last_error, sent_at, created_at, updated_at
) VALUES (
    sqlc.arg(id), sqlc.arg(event_id), sqlc.arg(channel_id), sqlc.arg(recipient_account_id), sqlc.arg(channel_kind), sqlc.arg(event_type),
    sqlc.arg(payload_json), 'pending', 0, sqlc.arg(next_attempt_at), '', NULL, '', NULL,
    sqlc.arg(created_at), sqlc.arg(updated_at)
);

-- name: FailExpiredExhaustedNotificationOutbox :execrows
UPDATE notification_outbox SET status = 'failed', lease_token = '', lease_expires_at = NULL,
    last_error = 'attempt limit reached', updated_at = sqlc.arg(updated_at)
WHERE status = 'pending' AND attempts >= 8
  AND (lease_token = '' OR lease_expires_at <= sqlc.arg(updated_at));

-- name: ClaimNotificationOutbox :one
UPDATE notification_outbox SET
    lease_token = sqlc.arg(lease_token), lease_expires_at = sqlc.arg(lease_expires_at),
    attempts = attempts + 1, updated_at = sqlc.arg(updated_at)
WHERE id = (
	SELECT candidate.id FROM notification_outbox AS candidate
	JOIN notification_channels AS channel ON channel.id = candidate.channel_id
	WHERE candidate.channel_id = sqlc.arg(channel_id)
	  AND candidate.status = 'pending' AND candidate.next_attempt_at <= sqlc.arg(due_at)
	  AND channel.enabled = TRUE AND channel.deleted_at IS NULL
	  AND candidate.attempts < 8
	  AND (candidate.lease_token = '' OR candidate.lease_expires_at <= sqlc.arg(due_at))
	ORDER BY candidate.next_attempt_at, candidate.created_at, candidate.id LIMIT 1
)
AND status = 'pending' AND next_attempt_at <= sqlc.arg(due_at)
AND channel_id = sqlc.arg(channel_id)
AND attempts < 8
AND (lease_token = '' OR lease_expires_at <= sqlc.arg(due_at))
AND EXISTS (
	SELECT 1 FROM notification_channels AS channel
	WHERE channel.id = sqlc.arg(channel_id) AND channel.enabled = TRUE AND channel.deleted_at IS NULL
)
RETURNING id, event_id, channel_id, recipient_account_id, channel_kind, event_type, payload_json, status, attempts,
          next_attempt_at, lease_token, lease_expires_at, last_error, sent_at, created_at, updated_at;

-- name: CompleteNotificationOutbox :execrows
UPDATE notification_outbox SET status = 'sent', sent_at = sqlc.arg(sent_at),
    lease_token = '', lease_expires_at = NULL, last_error = '', updated_at = sqlc.arg(sent_at)
WHERE id = sqlc.arg(id) AND status = 'pending' AND lease_token = sqlc.arg(lease_token);

-- name: RescheduleNotificationOutbox :execrows
UPDATE notification_outbox SET status = sqlc.arg(status), next_attempt_at = sqlc.arg(next_attempt_at),
    lease_token = '', lease_expires_at = NULL, last_error = sqlc.arg(last_error),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND status = 'pending' AND lease_token = sqlc.arg(lease_token);

-- name: ListNotificationDeliveries :many
SELECT id, event_id, channel_id, recipient_account_id, channel_kind, event_type, payload_json, status, attempts,
       next_attempt_at, lease_token, lease_expires_at, last_error, sent_at, created_at, updated_at
FROM notification_outbox
WHERE channel_id = sqlc.arg(channel_id)
  AND (created_at < sqlc.arg(after_created_at)
       OR (created_at = sqlc.arg(after_created_at) AND id < sqlc.arg(after_id)))
ORDER BY created_at DESC, id DESC LIMIT sqlc.arg(page_size);

-- name: ListNotificationPreferences :many
SELECT event_type, enabled
FROM account_notification_preferences
WHERE account_id = sqlc.arg(account_id)
ORDER BY event_type;

-- name: DeleteNotificationPreferences :exec
DELETE FROM account_notification_preferences WHERE account_id = sqlc.arg(account_id);

-- name: AddNotificationPreference :exec
INSERT INTO account_notification_preferences (account_id, event_type, enabled)
VALUES (sqlc.arg(account_id), sqlc.arg(event_type), sqlc.arg(enabled));

-- name: CountTitleSubscriptions :one
SELECT COUNT(*) FROM title_availability_subscriptions WHERE account_id = sqlc.arg(account_id);

-- name: CreateTitleSubscription :exec
INSERT INTO title_availability_subscriptions (account_id, provider, provider_id, created_at)
VALUES (sqlc.arg(account_id), sqlc.arg(provider), sqlc.arg(provider_id), sqlc.arg(created_at))
ON CONFLICT DO NOTHING;

-- name: DeleteTitleSubscription :exec
DELETE FROM title_availability_subscriptions
WHERE account_id = sqlc.arg(account_id) AND provider = sqlc.arg(provider) AND provider_id = sqlc.arg(provider_id);

-- name: TitleSubscriptionExists :one
SELECT EXISTS (
    SELECT 1 FROM title_availability_subscriptions
    WHERE account_id = sqlc.arg(account_id) AND provider = sqlc.arg(provider) AND provider_id = sqlc.arg(provider_id)
);

-- name: NotificationOutboxDepth :one
SELECT COUNT(*) FROM notification_outbox WHERE status = 'pending';

-- name: RecordNotificationChannelSuccess :execrows
UPDATE notification_channels SET consecutive_failures = 0, degraded_at = NULL,
    updated_at = sqlc.arg(updated_at) WHERE id = sqlc.arg(id);

-- name: RecordNotificationChannelTerminalFailure :execrows
UPDATE notification_channels SET consecutive_failures = consecutive_failures + 1,
    degraded_at = CASE WHEN consecutive_failures + 1 >= sqlc.arg(degraded_after)
        THEN COALESCE(degraded_at, sqlc.arg(updated_at)) ELSE degraded_at END,
    updated_at = sqlc.arg(updated_at) WHERE id = sqlc.arg(id);

-- name: PruneNotificationOutbox :execrows
DELETE FROM notification_outbox WHERE id IN (
	SELECT candidate.id FROM notification_outbox AS candidate
	WHERE candidate.status IN ('sent', 'failed') AND candidate.updated_at < sqlc.arg(before_at)
	ORDER BY candidate.updated_at, candidate.id LIMIT sqlc.arg(batch_size)
);

-- name: PruneNotificationEvents :execrows
DELETE FROM notification_events WHERE id IN (
	SELECT candidate.id FROM notification_events AS candidate
	WHERE candidate.fanned_at IS NOT NULL AND candidate.fanned_at < sqlc.arg(before_at)
	  AND NOT EXISTS (SELECT 1 FROM notification_outbox AS delivery WHERE delivery.event_id = candidate.id)
	ORDER BY candidate.fanned_at, candidate.id LIMIT sqlc.arg(batch_size)
);

-- name: DeleteTombstonedNotificationChannel :execrows
DELETE FROM notification_channels
WHERE notification_channels.id = sqlc.arg(id) AND notification_channels.deleted_at IS NOT NULL
  AND NOT EXISTS (
	SELECT 1 FROM notification_outbox AS delivery
	WHERE delivery.channel_id = notification_channels.id AND delivery.status = 'pending'
	  AND delivery.lease_token <> '' AND delivery.lease_expires_at > sqlc.arg(at)
  )
  AND NOT EXISTS (
	SELECT 1 FROM notification_messages AS message
	WHERE message.channel_id = notification_channels.id AND message.status = 'pending'
	  AND message.lease_token <> '' AND message.lease_expires_at > sqlc.arg(at)
  );

-- name: ListPersonalEmailRecipients :many
SELECT recipient.account_id, contact.email, event.requester_id
FROM notification_event_recipients AS recipient
JOIN notification_events AS event ON event.id = recipient.event_id
JOIN accounts AS account ON account.id = recipient.account_id
JOIN account_contacts AS contact ON contact.account_id = recipient.account_id
LEFT JOIN account_notification_preferences AS preference
  ON preference.account_id = recipient.account_id AND preference.event_type = sqlc.arg(event_type)
WHERE recipient.event_id = sqlc.arg(event_id)
  AND account.disabled = FALSE AND contact.email <> ''
  AND (preference.enabled = TRUE OR preference.account_id IS NULL)
ORDER BY recipient.account_id;

-- name: GetPersonalNotificationEmail :one
SELECT contact.email
FROM accounts AS account
JOIN account_contacts AS contact ON contact.account_id = account.id
LEFT JOIN account_notification_preferences AS preference
  ON preference.account_id = account.id AND preference.event_type = sqlc.arg(event_type)
WHERE account.id = sqlc.arg(account_id) AND account.disabled = FALSE AND contact.email <> ''
  AND (preference.enabled = TRUE OR preference.account_id IS NULL);

-- name: ListNotificationMentions :many
SELECT contact.discord_id
FROM notification_events AS event
JOIN notification_event_recipients AS recipient ON recipient.event_id = event.id
JOIN accounts AS account ON account.id = recipient.account_id
JOIN account_contacts AS contact ON contact.account_id = recipient.account_id
LEFT JOIN account_notification_preferences AS preference
  ON preference.account_id = recipient.account_id AND preference.event_type = event.event_type
WHERE event.id = sqlc.arg(event_id)
  AND account.disabled = FALSE AND contact.discord_id <> ''
  AND (preference.enabled = TRUE OR preference.account_id IS NULL)
ORDER BY CASE WHEN recipient.account_id = event.requester_id THEN 0 ELSE 1 END, recipient.account_id
LIMIT sqlc.arg(page_size);

-- name: NotificationRequesterOptedOut :one
SELECT EXISTS (
    SELECT 1 FROM notification_events AS event
    JOIN account_notification_preferences AS preference
      ON preference.account_id = event.requester_id AND preference.event_type = event.event_type
    WHERE event.id = sqlc.arg(event_id) AND preference.enabled = FALSE
);
