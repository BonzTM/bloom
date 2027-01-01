-- The messages themselves are in notification_messages.

-- name: ListProblemReportChannels :many
SELECT id, kind, problem_reports FROM notification_channels
WHERE enabled = TRUE AND deleted_at IS NULL AND (problem_reports = TRUE OR kind = 'email')
ORDER BY id;

-- name: GetProblemReporter :one
SELECT report.reporter_id, report.title, report.media_kind, report.resolved_at,
       CAST(CASE WHEN account.disabled = FALSE AND contact.problem_emails = TRUE THEN contact.email ELSE '' END AS TEXT) AS email,
       CAST(CASE WHEN account.disabled = FALSE AND contact.problem_mentions = TRUE
            THEN contact.discord_id ELSE '' END AS TEXT) AS discord_id
FROM problem_reports AS report
JOIN accounts AS account ON account.id = report.reporter_id
LEFT JOIN account_contacts AS contact ON contact.account_id = report.reporter_id
WHERE report.id = sqlc.arg(report_id);

-- name: SetNotificationChannelMessages :execrows
UPDATE notification_channels SET problem_reports = sqlc.arg(problem_reports), health_alerts = sqlc.arg(health_alerts)
WHERE id = sqlc.arg(id);
