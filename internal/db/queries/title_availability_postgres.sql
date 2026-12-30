-- What the library holds and what is on its way for one bounded page of titles, in one round trip.
-- signal 'copy' marks a title with an active movie or series item. signal 'season' counts the
-- distinct episodes of one season across every copy; an episode file may span several numbers, and
-- the window keeps a span from counting numbers another file already covers. signal 'request' is an
-- open request by anyone. signal 'fulfilled' is a request completed after the last completed walk of
-- some server began, so the catalog may not hold the title yet. Without any walk it is the only word.
-- name: ListTitleAvailability :many
WITH title_keys AS (
    SELECT DISTINCT
        split_part(value, ':', 1) AS kind,
        split_part(value, ':', 2) AS provider_id
    FROM jsonb_array_elements_text(CAST(sqlc.arg(title_keys_json) AS jsonb)) AS keys(value)
),
copies AS (
    SELECT title_keys.kind, title_keys.provider_id, item.media_server_id, item.item_id
    FROM title_keys
    CROSS JOIN media_servers AS server
    JOIN library_items AS item
      ON item.media_server_id = server.id
     AND item.item_type = CASE WHEN title_keys.kind = 'movie' THEN 'Movie' ELSE 'Series' END
     AND item.tmdb_id = CAST(title_keys.provider_id AS BIGINT)
     AND item.tmdb_id IS NOT NULL
     AND item.archived = FALSE
),
episode_spans AS (
    SELECT copies.provider_id, file.season_number, file.first_episode, MAX(file.last_episode) AS last_episode
    FROM copies
    JOIN library_episode_files AS file
      ON file.media_server_id = copies.media_server_id AND file.series_id = copies.item_id
    WHERE copies.kind = 'series'
    GROUP BY copies.provider_id, file.season_number, file.first_episode
),
bounded_spans AS (
    SELECT provider_id, season_number, first_episode, last_episode,
           COALESCE(MAX(last_episode) OVER (
               PARTITION BY provider_id, season_number ORDER BY first_episode
               ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING), first_episode - 1) AS covered_through
    FROM episode_spans
)
SELECT 'copy' AS signal, copies.kind AS kind, copies.provider_id AS provider_id,
       CAST(0 AS BIGINT) AS season_number, CAST(COUNT(*) AS BIGINT) AS amount, '' AS status
FROM copies
GROUP BY copies.kind, copies.provider_id
UNION ALL
SELECT 'season', 'series', provider_id, CAST(season_number AS BIGINT),
       CAST(SUM(CASE WHEN last_episode <= covered_through THEN 0
                     WHEN first_episode <= covered_through THEN last_episode - covered_through
                     ELSE last_episode - first_episode + 1 END) AS BIGINT), ''
FROM bounded_spans
GROUP BY provider_id, season_number
UNION ALL
SELECT 'request', request.kind, request.provider_id, CAST(COALESCE(season.season_number, 0) AS BIGINT),
       CAST(COUNT(*) AS BIGINT), request.status
FROM title_keys
JOIN requests AS request
  ON request.provider = 'tmdb' AND request.kind = title_keys.kind AND request.provider_id = title_keys.provider_id
 AND request.status IN ('pending', 'approved', 'processing')
LEFT JOIN request_seasons AS season ON season.request_id = request.id
GROUP BY request.kind, request.provider_id, COALESCE(season.season_number, 0), request.status
UNION ALL
SELECT 'fulfilled', request.kind, request.provider_id, CAST(COALESCE(season.season_number, 0) AS BIGINT),
       CAST(COUNT(*) AS BIGINT), request.status
FROM title_keys
JOIN requests AS request
  ON request.provider = 'tmdb' AND request.kind = title_keys.kind AND request.provider_id = title_keys.provider_id
 AND request.status = 'available'
 AND (NOT EXISTS (SELECT 1 FROM library_syncs)
   OR EXISTS (
     SELECT 1 FROM library_syncs AS walk
     WHERE walk.completed_walk_started_at IS NULL OR walk.completed_walk_started_at <= request.updated_at
 ))
LEFT JOIN request_seasons AS season ON season.request_id = request.id
GROUP BY request.kind, request.provider_id, COALESCE(season.season_number, 0), request.status;
