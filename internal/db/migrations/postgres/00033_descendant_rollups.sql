-- PostgreSQL migration 00033: count episode watches on their season and series.
-- Stored rollups used to count only watches of the item itself, so a watched
-- series read as never played until the next catalog sync. This applies the
-- rebuild a sync runs, once, and writes only the rows whose totals change.

-- +goose Up
-- +goose StatementBegin
WITH visible_watches AS (
    SELECT w.media_server_id, w.item_id, w.active_seconds, w.media_user_id, w.started_at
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
), attributed AS (
    SELECT season.media_server_id, season.item_id, w.active_seconds, w.media_user_id, w.started_at
    FROM visible_watches w
    JOIN library_items li ON li.media_server_id = w.media_server_id AND li.item_id = w.item_id
    JOIN library_items season ON season.media_server_id = li.media_server_id
        AND season.item_id = li.season_id AND season.item_type = 'Season'
    WHERE li.season_id <> li.item_id
    UNION ALL
    SELECT series.media_server_id, series.item_id, w.active_seconds, w.media_user_id, w.started_at
    FROM visible_watches w
    JOIN library_items li ON li.media_server_id = w.media_server_id AND li.item_id = w.item_id
    JOIN library_items series ON series.media_server_id = li.media_server_id
        AND series.item_id = li.series_id AND series.item_type = 'Series'
    WHERE li.series_id <> li.item_id
    UNION ALL
    SELECT own.media_server_id, own.item_id, w.active_seconds, w.media_user_id, w.started_at
    FROM visible_watches w
    JOIN library_items own ON own.media_server_id = w.media_server_id
        AND own.item_id = w.item_id AND own.item_type IN ('Season', 'Series')
), totals AS (
    SELECT media_server_id, item_id, COUNT(*) AS plays, COALESCE(SUM(active_seconds), 0) AS watch_seconds,
           COUNT(DISTINCT media_user_id) AS unique_users,
           MIN(started_at) AS first_played_at, MAX(started_at) AS last_played_at
    FROM attributed GROUP BY media_server_id, item_id
)
UPDATE library_items
SET plays = totals.plays, watch_seconds = totals.watch_seconds, unique_users = totals.unique_users,
    first_played_at = totals.first_played_at, last_played_at = totals.last_played_at
FROM totals
WHERE library_items.media_server_id = totals.media_server_id
  AND library_items.item_id = totals.item_id
  AND (library_items.plays <> totals.plays OR library_items.watch_seconds <> totals.watch_seconds
    OR library_items.unique_users <> totals.unique_users
    OR library_items.first_played_at IS DISTINCT FROM totals.first_played_at
    OR library_items.last_played_at IS DISTINCT FROM totals.last_played_at);
-- +goose StatementEnd

-- +goose Down
-- Rollups are derived data: an older binary recomputes them at its next sync.
SELECT 1;
