-- SQLite migration 00053: alerts when something that Bloom needs stays broken.
-- - alerts has a row for each cause that is there. Without opened_at, it has not lasted
--   long enough. counted_ms is a sum of observed time and no difference of two stored
--   times, so a clock that moves opens and ends nothing.
-- - alert_channels says which channel got the first message, so that only it gets the
--   second one. message_id has no foreign key: old messages are deleted, and the alert
--   can be open for longer.
-- - alert_watch has one row: the process that counts, and how often it did.
-- - notification_messages.follows_message_id names the message that must arrive first. The
--   one about the end of an alert waits for the one about its start.
-- - notification_channels.health_alerts is off for every channel. It is not a
--   subscription row, because an older binary refuses an unknown one.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE alerts (
    id TEXT PRIMARY KEY CHECK (length(id) = 36),
    kind TEXT NOT NULL CHECK (length(kind) BETWEEN 1 AND 64),
    subject TEXT NOT NULL CHECK (length(CAST(subject AS BLOB)) <= 128),
    name TEXT NOT NULL,
    reason TEXT NOT NULL CHECK (length(reason) <= 64),
    since TEXT NOT NULL,
    opened_at TEXT,
    quiet INTEGER NOT NULL CHECK (quiet IN (0, 1)),
    counted_ms INTEGER NOT NULL CHECK (counted_ms >= 0),
    UNIQUE (kind, subject)
) STRICT;

CREATE TABLE alert_channels (
    alert_id TEXT NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,
    channel_id TEXT NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE,
    message_id TEXT NOT NULL CHECK (length(message_id) = 36),
    PRIMARY KEY (alert_id, channel_id)
) STRICT;
CREATE INDEX alert_channels_channel_idx ON alert_channels (channel_id);

CREATE TABLE alert_watch (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    holder TEXT NOT NULL,
    beats INTEGER NOT NULL
) STRICT;
INSERT INTO alert_watch (singleton, holder, beats) VALUES (1, '', 0);

ALTER TABLE notification_channels ADD COLUMN health_alerts INTEGER NOT NULL DEFAULT 0 CHECK (health_alerts IN (0, 1));

ALTER TABLE notification_messages ADD COLUMN follows_message_id TEXT;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE notification_messages DROP COLUMN follows_message_id;
ALTER TABLE notification_channels DROP COLUMN health_alerts;
DROP TABLE alert_watch;
DROP TABLE alert_channels;
DROP TABLE alerts;
-- +goose StatementEnd
