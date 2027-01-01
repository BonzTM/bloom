-- PostgreSQL migration 00047: reports of problems with a title in the library.
-- - problem_reports.season_number and episode_number are -1 for a report about the
--   whole title or the whole season, so that the unique index can compare them.
--   The index allows one open report for the same problem. Two reports of the kind
--   'other' can be about different problems, so it does not apply to them.
-- - notification_channels.problem_reports says that a channel wants these messages.
--   It is not a subscription row, because an older binary refuses an unknown one.
-- - account_contacts.problem_emails and problem_mentions are a person's own choice: how
--   they learn that their report is resolved. A mention on Discord is off at first,
--   because everybody in the channel then sees who reported. They are columns and no
--   event types, because an older binary refuses an unknown event type.
-- - roles.handle_problem_reports holds the grant of reports.manage, for the owner
--   role only. role_grants_v3 is the complete set of grants for binaries that know
--   it. Migration 00041 says why.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE problem_reports (
    id TEXT PRIMARY KEY CHECK (length(id) = 36),
    reporter_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    media_kind TEXT NOT NULL CHECK (media_kind IN ('movie', 'series')),
    provider TEXT NOT NULL CHECK (provider IN ('tmdb')),
    provider_id TEXT NOT NULL CHECK (octet_length(provider_id) BETWEEN 1 AND 20),
    title TEXT NOT NULL CHECK (octet_length(title) BETWEEN 1 AND 4096),
    problem TEXT NOT NULL CHECK (problem IN ('video', 'audio', 'subtitles', 'other')),
    season_number INTEGER NOT NULL DEFAULT -1 CHECK (season_number >= -1),
    episode_number INTEGER NOT NULL DEFAULT -1 CHECK (episode_number >= -1),
    body TEXT NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 8000),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    resolved_at TIMESTAMPTZ,
    CHECK (episode_number = -1 OR season_number >= 0)
);
CREATE UNIQUE INDEX problem_reports_open_idx
    ON problem_reports (media_kind, provider, provider_id, problem, season_number, episode_number)
    WHERE resolved_at IS NULL AND problem <> 'other';
CREATE INDEX problem_reports_recent_idx ON problem_reports (created_at DESC, id DESC);
CREATE INDEX problem_reports_reporter_idx ON problem_reports (reporter_id, created_at DESC, id DESC);

CREATE TABLE problem_report_comments (
    id TEXT PRIMARY KEY CHECK (length(id) = 36),
    report_id TEXT NOT NULL REFERENCES problem_reports(id) ON DELETE CASCADE,
    author_id TEXT REFERENCES accounts(id) ON DELETE SET NULL,
    body TEXT NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 8000),
    created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX problem_report_comments_report_idx ON problem_report_comments (report_id, created_at, id);
CREATE INDEX problem_report_comments_author_idx ON problem_report_comments (author_id, created_at);

ALTER TABLE notification_channels ADD COLUMN problem_reports BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE account_contacts ADD COLUMN problem_emails BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE account_contacts ADD COLUMN problem_mentions BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE roles ADD COLUMN handle_problem_reports BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE roles SET handle_problem_reports = TRUE WHERE id = '00000000-0000-4000-8000-000000000001';
CREATE VIEW role_grants_v3 AS
SELECT role_id, permission FROM role_grants_v2
UNION
SELECT id AS role_id, 'reports.manage' AS permission FROM roles WHERE handle_problem_reports;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP VIEW role_grants_v3;
ALTER TABLE roles DROP COLUMN handle_problem_reports;
ALTER TABLE account_contacts DROP COLUMN problem_mentions;
ALTER TABLE account_contacts DROP COLUMN problem_emails;
ALTER TABLE notification_channels DROP COLUMN problem_reports;
DROP TABLE problem_report_comments;
DROP TABLE problem_reports;
-- +goose StatementEnd
