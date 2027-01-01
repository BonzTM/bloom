-- name: FindReportableTitle :one
SELECT item.name FROM library_items AS item
WHERE item.item_type = sqlc.arg(item_type) AND item.tmdb_id = sqlc.arg(tmdb_id) AND item.archived = FALSE
ORDER BY item.media_server_id, item.item_id LIMIT 1;

-- name: HasReportableEpisode :one
SELECT EXISTS (
    SELECT 1 FROM library_items AS item
    JOIN library_episode_files AS file
      ON file.media_server_id = item.media_server_id AND file.series_id = item.item_id
    WHERE item.item_type = 'Series' AND item.tmdb_id = sqlc.arg(tmdb_id) AND item.archived = FALSE
      AND file.season_number = sqlc.arg(season_number)
      AND file.first_episode <= sqlc.arg(episode_from) AND file.last_episode >= sqlc.arg(episode_to)
);

-- name: CountRecentProblemReports :one
SELECT COUNT(*) FROM problem_reports
WHERE reporter_id = sqlc.arg(reporter_id) AND created_at > sqlc.arg(after);

-- name: CountRecentProblemReportComments :one
SELECT COUNT(*) FROM problem_report_comments
WHERE author_id = sqlc.arg(author_id) AND created_at > sqlc.arg(after);

-- name: CountProblemReportComments :one
SELECT COUNT(*) FROM problem_report_comments WHERE report_id = sqlc.arg(report_id);

-- name: HasOpenProblemReport :one
SELECT EXISTS (
    SELECT 1 FROM problem_reports
    WHERE media_kind = sqlc.arg(media_kind) AND provider = sqlc.arg(provider) AND provider_id = sqlc.arg(provider_id)
      AND problem = sqlc.arg(problem) AND season_number = sqlc.arg(season_number)
      AND episode_number = sqlc.arg(episode_number) AND resolved_at IS NULL
);

-- name: CreateProblemReport :exec
INSERT INTO problem_reports (
    id, reporter_id, media_kind, provider, provider_id, title, problem, season_number, episode_number,
    body, created_at, updated_at
) VALUES (
    sqlc.arg(id), sqlc.arg(reporter_id), sqlc.arg(media_kind), sqlc.arg(provider), sqlc.arg(provider_id),
    sqlc.arg(title), sqlc.arg(problem), sqlc.arg(season_number), sqlc.arg(episode_number),
    sqlc.arg(body), sqlc.arg(created_at), sqlc.arg(created_at)
);

-- name: GetProblemReport :one
SELECT report.id, report.reporter_id, account.username AS reporter_username, report.media_kind, report.provider,
       report.provider_id, report.title, report.problem, report.season_number, report.episode_number, report.body,
       report.created_at, report.updated_at, report.resolved_at
FROM problem_reports AS report
JOIN accounts AS account ON account.id = report.reporter_id
WHERE report.id = sqlc.arg(id);

-- name: ListProblemReports :many
SELECT report.id, report.reporter_id, account.username AS reporter_username, report.media_kind, report.provider,
       report.provider_id, report.title, report.problem, report.season_number, report.episode_number, report.body,
       report.created_at, report.updated_at, report.resolved_at
FROM problem_reports AS report
JOIN accounts AS account ON account.id = report.reporter_id
WHERE (sqlc.arg(all_reporters) = TRUE OR report.reporter_id = sqlc.arg(reporter_id))
  AND (sqlc.arg(include_resolved) = TRUE OR report.resolved_at IS NULL)
  AND (report.created_at < sqlc.arg(after_created_at)
       OR (report.created_at = sqlc.arg(after_created_at) AND report.id < sqlc.arg(after_id)))
ORDER BY report.created_at DESC, report.id DESC LIMIT sqlc.arg(page_size);

-- name: ListNewestProblemReportComments :many
SELECT comment.id, comment.author_id, account.username AS author_username, comment.body, comment.created_at
FROM problem_report_comments AS comment
LEFT JOIN accounts AS account ON account.id = comment.author_id
WHERE comment.report_id = sqlc.arg(report_id)
ORDER BY comment.created_at DESC, comment.id DESC LIMIT sqlc.arg(page_size);

-- name: CreateProblemReportComment :exec
INSERT INTO problem_report_comments (id, report_id, author_id, body, created_at)
VALUES (sqlc.arg(id), sqlc.arg(report_id), sqlc.arg(author_id), sqlc.arg(body), sqlc.arg(created_at));

-- name: TouchProblemReport :execrows
UPDATE problem_reports SET updated_at = sqlc.arg(updated_at) WHERE id = sqlc.arg(id);

-- name: ResolveProblemReport :execrows
UPDATE problem_reports SET resolved_at = sqlc.arg(resolved_at), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND resolved_at IS NULL;

-- name: ReopenProblemReport :execrows
UPDATE problem_reports SET resolved_at = NULL, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND resolved_at IS NOT NULL;
