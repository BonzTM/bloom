-- PostgreSQL migration 00046: where Bloom can reach one person.
-- - account_contacts.email is a confirmed address only. An address that waits for
--   its confirmation lives in account_email_confirmations, with a digest of the
--   code, so a message can never use it by mistake.
-- - notification_messages is a second outbox, for messages that an older version
--   cannot deliver correctly: it would send an own email to the whole channel. An
--   older version does not know the table, so the messages wait there for the next
--   upgrade. recipient_account_id names the one person that a message is for.
--   event_id has no foreign key: an older version deletes an old event when its own
--   outbox has no message of it, and the message here must survive that.

-- +goose Up
CREATE TABLE account_contacts (
    account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    email TEXT NOT NULL DEFAULT '' CHECK (octet_length(email) <= 254),
    discord_id TEXT NOT NULL DEFAULT '' CHECK (octet_length(discord_id) <= 20),
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE account_email_confirmations (
    account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    email TEXT NOT NULL CHECK (octet_length(email) BETWEEN 3 AND 254),
    code_hash BYTEA NOT NULL UNIQUE CHECK (octet_length(code_hash) = 32),
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX account_email_confirmations_expiry_idx ON account_email_confirmations(expires_at);

CREATE TABLE notification_messages (
    id TEXT PRIMARY KEY CHECK (length(id) = 36),
    channel_id TEXT NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE,
    event_id TEXT,
    recipient_account_id TEXT REFERENCES accounts(id) ON DELETE CASCADE,
    channel_kind TEXT NOT NULL CHECK (channel_kind IN ('webhook', 'discord', 'email')),
    event_type TEXT NOT NULL CHECK (length(event_type) BETWEEN 1 AND 64),
    payload_json TEXT NOT NULL CHECK (octet_length(payload_json) BETWEEN 2 AND 32768),
    status TEXT NOT NULL CHECK (status IN ('pending', 'sent', 'failed')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 8),
    next_attempt_at TIMESTAMPTZ NOT NULL,
    lease_token TEXT NOT NULL DEFAULT '',
    lease_expires_at TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '' CHECK (octet_length(last_error) <= 512),
    sent_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX notification_messages_event_recipient_idx
    ON notification_messages (event_id, recipient_account_id) WHERE event_id IS NOT NULL;
CREATE INDEX notification_messages_claim_idx ON notification_messages (status, next_attempt_at, created_at, id);
CREATE INDEX notification_messages_channel_idx ON notification_messages (channel_id, created_at DESC, id DESC);

-- +goose Down
DROP TABLE notification_messages;
DROP TABLE account_email_confirmations;
DROP TABLE account_contacts;
