-- Statistics queries are portable across SQLite and PostgreSQL.

-- name: StatsTotals :one
SELECT
    COUNT(*) AS plays,
    COALESCE(SUM(w.active_seconds), 0) AS watch_seconds,
    COUNT(DISTINCT (w.media_server_id || ':' || w.media_user_id)) AS unique_users,
    COUNT(DISTINCT (
        w.media_server_id || ':' ||
        CASE
            WHEN LOWER(w.item_type) = 'movie' THEN 'movie:' || w.item_id
            WHEN w.series_name <> '' THEN 'series:' || w.series_name
            ELSE 'other:' || w.item_type
        END
    )) AS unique_titles
FROM watches w
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)));

-- item_id is the title's catalog item, for a link and artwork. A name can cover
-- several items after a series is replaced; one still on the server wins.
-- name: StatsMovieTitles :many
SELECT w.media_server_id, w.item_id AS title_key, MAX(w.item_name) AS title_name,
	   COUNT(*) AS plays, COALESCE(SUM(w.active_seconds), 0) AS watch_seconds,
	   COUNT(DISTINCT w.media_user_id) AS unique_users,
	   MAX(w.started_at) AS last_watched_at,
       CAST(COALESCE(MAX(CASE WHEN title.archived = FALSE THEN title.item_id END), MAX(title.item_id), '') AS TEXT) AS item_id
FROM watches w
LEFT JOIN library_items title ON title.media_server_id = w.media_server_id
    AND title.item_id = w.item_id
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND LOWER(w.item_type) = 'movie'
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
GROUP BY w.media_server_id, w.item_id
ORDER BY plays DESC, watch_seconds DESC, title_key ASC, w.media_server_id ASC
LIMIT sqlc.arg(row_limit);

-- name: StatsMovieTitlesByUniqueUsers :many
SELECT w.media_server_id, w.item_id AS title_key, MAX(w.item_name) AS title_name,
	   COUNT(*) AS plays, COALESCE(SUM(w.active_seconds), 0) AS watch_seconds,
	   COUNT(DISTINCT w.media_user_id) AS unique_users,
	   MAX(w.started_at) AS last_watched_at,
       CAST(COALESCE(MAX(CASE WHEN title.archived = FALSE THEN title.item_id END), MAX(title.item_id), '') AS TEXT) AS item_id
FROM watches w
LEFT JOIN library_items title ON title.media_server_id = w.media_server_id
    AND title.item_id = w.item_id
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND LOWER(w.item_type) = 'movie'
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
GROUP BY w.media_server_id, w.item_id
ORDER BY unique_users DESC, plays DESC, watch_seconds DESC,
         title_key ASC, w.media_server_id ASC
LIMIT sqlc.arg(row_limit);

-- name: StatsSeriesTitles :many
SELECT w.media_server_id, w.series_name AS title_key, w.series_name AS title_name,
	   COUNT(*) AS plays, COALESCE(SUM(w.active_seconds), 0) AS watch_seconds,
	   COUNT(DISTINCT w.media_user_id) AS unique_users,
	   MAX(w.started_at) AS last_watched_at,
       CAST(COALESCE(MAX(CASE WHEN title.archived = FALSE THEN title.item_id END), MAX(title.item_id), '') AS TEXT) AS item_id
FROM watches w
LEFT JOIN library_items title ON title.media_server_id = w.media_server_id
    AND title.item_id = w.series_id AND title.item_type = 'Series'
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND LOWER(w.item_type) <> 'movie'
  AND w.series_name <> ''
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
GROUP BY w.media_server_id, w.series_name
ORDER BY plays DESC, watch_seconds DESC, title_key ASC, w.media_server_id ASC
LIMIT sqlc.arg(row_limit);

-- name: StatsSeriesTitlesByUniqueUsers :many
SELECT w.media_server_id, w.series_name AS title_key, w.series_name AS title_name,
	   COUNT(*) AS plays, COALESCE(SUM(w.active_seconds), 0) AS watch_seconds,
	   COUNT(DISTINCT w.media_user_id) AS unique_users,
	   MAX(w.started_at) AS last_watched_at,
       CAST(COALESCE(MAX(CASE WHEN title.archived = FALSE THEN title.item_id END), MAX(title.item_id), '') AS TEXT) AS item_id
FROM watches w
LEFT JOIN library_items title ON title.media_server_id = w.media_server_id
    AND title.item_id = w.series_id AND title.item_type = 'Series'
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND LOWER(w.item_type) <> 'movie'
  AND w.series_name <> ''
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
GROUP BY w.media_server_id, w.series_name
ORDER BY unique_users DESC, plays DESC, watch_seconds DESC,
         title_key ASC, w.media_server_id ASC
LIMIT sqlc.arg(row_limit);

-- name: StatsOtherTitles :many
SELECT w.media_server_id, w.item_type AS title_key, w.item_type AS title_name,
	   COUNT(*) AS plays, COALESCE(SUM(w.active_seconds), 0) AS watch_seconds,
	   COUNT(DISTINCT w.media_user_id) AS unique_users,
	   MAX(w.started_at) AS last_watched_at
FROM watches w
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND LOWER(w.item_type) <> 'movie'
  AND w.series_name = ''
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
GROUP BY w.media_server_id, w.item_type
ORDER BY plays DESC, watch_seconds DESC, title_key ASC, w.media_server_id ASC
LIMIT sqlc.arg(row_limit);

-- name: StatsOtherTitlesByUniqueUsers :many
SELECT w.media_server_id, w.item_type AS title_key, w.item_type AS title_name,
	   COUNT(*) AS plays, COALESCE(SUM(w.active_seconds), 0) AS watch_seconds,
	   COUNT(DISTINCT w.media_user_id) AS unique_users,
	   MAX(w.started_at) AS last_watched_at
FROM watches w
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND LOWER(w.item_type) <> 'movie'
  AND w.series_name = ''
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
GROUP BY w.media_server_id, w.item_type
ORDER BY unique_users DESC, plays DESC, watch_seconds DESC,
         title_key ASC, w.media_server_id ASC
LIMIT sqlc.arg(row_limit);

-- name: StatsUsers :many
-- The inner query ranks and bounds the people; each one's latest visible watch
-- is then one seek on watches_server_user_started_idx.
SELECT u.media_server_id, ms.name AS media_server_name, u.media_user_id, u.username,
       u.plays, u.watch_seconds, u.last_watched_at,
       l.client AS last_client, l.item_id AS last_item_id,
       l.item_name AS last_item_name, l.series_name AS last_series_name
FROM (
    SELECT w.media_server_id, w.media_user_id, MAX(w.username) AS username,
           COUNT(*) AS plays, COALESCE(SUM(w.active_seconds), 0) AS watch_seconds,
           MAX(w.started_at) AS last_watched_at
    FROM watches w
    WHERE NOT EXISTS (
        SELECT 1 FROM media_server_exclusions e
        WHERE e.media_server_id = w.media_server_id
          AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
            OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
                SELECT 1 FROM library_items excluded_item
                WHERE excluded_item.media_server_id = w.media_server_id
                  AND excluded_item.item_id = w.item_id
                  AND excluded_item.library_id = e.external_id))))
    )
      AND w.started_at >= sqlc.arg(window_start)
      AND w.started_at < sqlc.arg(window_end)
      AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
           OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
      AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
           OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
    GROUP BY w.media_server_id, w.media_user_id
    ORDER BY plays DESC, watch_seconds DESC, w.media_user_id ASC, w.media_server_id ASC
    LIMIT sqlc.arg(row_limit)
) u
JOIN media_servers ms ON ms.id = u.media_server_id
JOIN watches l ON l.id = (
    SELECT r.id FROM watches r
    WHERE r.media_server_id = u.media_server_id
      AND r.media_user_id = u.media_user_id
      AND r.started_at >= sqlc.arg(window_start)
      AND r.started_at < sqlc.arg(window_end)
      AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
           OR r.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
      AND NOT EXISTS (
          SELECT 1 FROM media_server_exclusions e
          WHERE e.media_server_id = r.media_server_id
            AND ((e.kind = 'media_user' AND e.external_id = r.media_user_id)
              OR (e.kind = 'library' AND (e.external_id = r.library_id OR EXISTS (
                  SELECT 1 FROM library_items excluded_item
                  WHERE excluded_item.media_server_id = r.media_server_id
                    AND excluded_item.item_id = r.item_id
                    AND excluded_item.library_id = e.external_id))))
      )
    ORDER BY r.started_at DESC, r.id DESC
    LIMIT 1
)
ORDER BY u.plays DESC, u.watch_seconds DESC, u.media_user_id ASC, u.media_server_id ASC;

-- name: StatsLibraries :many
SELECT w.media_server_id, w.library_id, MAX(w.library_name) AS library_name,
       COUNT(*) AS plays, COALESCE(SUM(w.active_seconds), 0) AS watch_seconds,
       COUNT(DISTINCT w.media_user_id) AS unique_users,
       COUNT(DISTINCT (
           CASE
               WHEN LOWER(w.item_type) = 'movie' THEN 'movie:' || w.item_id
               WHEN w.series_name <> '' THEN 'series:' || w.series_name
               ELSE 'other:' || w.item_type
           END
       )) AS unique_titles,
       MAX(w.started_at) AS last_watched_at
FROM watches w
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
GROUP BY w.media_server_id, w.library_id
ORDER BY plays DESC, watch_seconds DESC, library_name ASC, w.library_id ASC, w.media_server_id ASC
LIMIT sqlc.arg(row_limit);

-- name: StatsClients :many
SELECT w.client AS name, COUNT(*) AS plays,
       COALESCE(SUM(w.active_seconds), 0) AS watch_seconds
FROM watches w
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
GROUP BY w.client
ORDER BY plays DESC, watch_seconds DESC, name ASC
LIMIT 1024;

-- name: StatsDevices :many
SELECT w.device_name AS name, COUNT(*) AS plays,
       COALESCE(SUM(w.active_seconds), 0) AS watch_seconds
FROM watches w
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
GROUP BY w.device_name
ORDER BY plays DESC, watch_seconds DESC, name ASC
LIMIT 1024;

-- name: StatsPlayMethods :many
SELECT w.play_method AS name, COUNT(*) AS plays,
       COALESCE(SUM(w.active_seconds), 0) AS watch_seconds
FROM watches w
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
GROUP BY w.play_method
ORDER BY plays DESC, watch_seconds DESC, name ASC
LIMIT 8;

-- name: StatsUserRecentWatches :many
SELECT w.id, w.media_server_id, w.media_user_id, w.username, w.device_id, w.device_name,
       w.client, w.server_session_id, w.item_id, w.item_name, w.item_type, w.series_name,
       w.season_number, w.episode_number, w.play_method, w.state, w.started_at, w.last_seen_at,
       w.ended_at, w.active_seconds, w.last_position_ms, w.source, w.created_at, w.updated_at,
       w.library_id, w.library_name, w.stream_container, w.stream_video_codec,
       w.stream_audio_codec, w.stream_bitrate, w.stream_width, w.stream_height,
       w.stream_framerate_hundredths, w.stream_audio_channels, w.stream_is_video_direct,
       w.stream_is_audio_direct, w.stream_transcode_reasons, w.runtime_ms, w.import_record_id,
       w.series_id, w.import_source, w.import_provenance_guard, w.import_origin_record_id,
       ms.name AS media_server_name
FROM watches w
JOIN media_servers ms ON ms.id = w.media_server_id
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND w.media_server_id = sqlc.arg(user_server_id)
  AND w.media_user_id = sqlc.arg(media_user_id)
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
ORDER BY w.started_at DESC, w.id DESC
LIMIT 20;

-- name: StatsMusicTitles :many
SELECT w.media_server_id, w.item_id AS title_key, MAX(w.item_name) AS title_name,
	   COUNT(*) AS plays, COALESCE(SUM(w.active_seconds), 0) AS watch_seconds,
	   COUNT(DISTINCT w.media_user_id) AS unique_users,
	   MAX(w.started_at) AS last_watched_at,
       CAST(COALESCE(MAX(CASE WHEN title.archived = FALSE THEN title.item_id END), MAX(title.item_id), '') AS TEXT) AS item_id
FROM watches w
LEFT JOIN library_items title ON title.media_server_id = w.media_server_id
    AND title.item_id = w.item_id
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND LOWER(w.item_type) = 'audio'
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
GROUP BY w.media_server_id, w.item_id
ORDER BY plays DESC, watch_seconds DESC, title_key ASC, w.media_server_id ASC
LIMIT sqlc.arg(row_limit);

-- name: StatsMusicTitlesByUniqueUsers :many
SELECT w.media_server_id, w.item_id AS title_key, MAX(w.item_name) AS title_name,
	   COUNT(*) AS plays, COALESCE(SUM(w.active_seconds), 0) AS watch_seconds,
	   COUNT(DISTINCT w.media_user_id) AS unique_users,
	   MAX(w.started_at) AS last_watched_at,
       CAST(COALESCE(MAX(CASE WHEN title.archived = FALSE THEN title.item_id END), MAX(title.item_id), '') AS TEXT) AS item_id
FROM watches w
LEFT JOIN library_items title ON title.media_server_id = w.media_server_id
    AND title.item_id = w.item_id
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND LOWER(w.item_type) = 'audio'
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
GROUP BY w.media_server_id, w.item_id
ORDER BY unique_users DESC, plays DESC, watch_seconds DESC,
         title_key ASC, w.media_server_id ASC
LIMIT sqlc.arg(row_limit);

-- name: StatsTranscodeReasons :many
-- Rows group by the stored list of reasons; the reader splits each list.
SELECT COALESCE(w.stream_transcode_reasons, '') AS reasons, COUNT(*) AS plays,
       COALESCE(SUM(w.active_seconds), 0) AS watch_seconds
FROM watches w
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
  AND w.stream_transcode_reasons IS NOT NULL
GROUP BY w.stream_transcode_reasons
ORDER BY plays DESC, watch_seconds DESC, reasons ASC
LIMIT 1024;

-- name: StatsUnmeasuredPlays :one
-- Watches without a single playing interval, such as imported history.
SELECT COUNT(*) AS plays
FROM watches w
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions e
    WHERE e.media_server_id = w.media_server_id
      AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
        OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
            SELECT 1 FROM library_items excluded_item
            WHERE excluded_item.media_server_id = w.media_server_id
              AND excluded_item.item_id = w.item_id
              AND excluded_item.library_id = e.external_id))))
)
  AND w.started_at >= sqlc.arg(window_start)
  AND w.started_at < sqlc.arg(window_end)
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
       OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
  AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
       OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
           AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
  AND NOT EXISTS (SELECT 1 FROM watch_segments s WHERE s.watch_id = w.id);

-- name: StatsEarliestWatch :one
SELECT w.started_at
FROM watches w
WHERE (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
ORDER BY w.started_at ASC, w.id ASC
LIMIT 1;

-- name: StatsEarliestUserWatch :one
SELECT w.started_at
FROM watches w
WHERE w.media_server_id = sqlc.arg(user_server_id)
  AND w.media_user_id = sqlc.arg(media_user_id)
ORDER BY w.started_at ASC, w.id ASC
LIMIT 1;
