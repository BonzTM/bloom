-- SQLite statistics over time. Watches are counted in slots of the epoch short
-- enough to belong to one local hour, so a long window returns few rows and the
-- reader can still place each one on the viewer's calendar.

-- name: StatsSlotRows :many
SELECT CAST(strftime('%s', w.started_at) AS INTEGER) / CAST(sqlc.arg(slot_seconds) AS INTEGER) AS slot,
       COUNT(*) AS plays, COALESCE(SUM(w.active_seconds), 0) AS watch_seconds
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
GROUP BY slot
ORDER BY slot
LIMIT sqlc.arg(row_limit);

-- name: StatsConcurrencySlots :many
-- A running sum over the starts and ends of playing intervals. A stream that ends
-- exactly where a slot opens never played in it, so its end belongs to the slot before.
-- overlapping holds every interval that played in the window, however long ago its
-- watch began or was paused. It has three parts, so that none of them reads more of
-- a large history than it returns. An interval that began before short_start and
-- played past window_start is longer than a day, and few are, so those have an index
-- of their own. An open interval has played until its watch was last seen.
-- CROSS JOIN keeps SQLite from starting with every watch.
-- Slot -1 gathers what happened before the window; net is how many more streams
-- started than ended, so the reader can carry a stream through quiet slots.
WITH overlapping AS (
    SELECT s.watch_id, s.started_at, s.ended_at
    FROM watch_segments s
    WHERE s.started_at >= CAST(sqlc.arg(short_start) AS TEXT)
      AND s.started_at < CAST(sqlc.arg(window_end) AS TEXT)
      AND s.ended_at > CAST(sqlc.arg(window_start) AS TEXT)
    UNION ALL
    SELECT s.watch_id, s.started_at, s.ended_at
    FROM watch_segments s
    WHERE julianday(s.ended_at) - julianday(s.started_at) > 0.5
      AND s.started_at < CAST(sqlc.arg(short_start) AS TEXT)
      AND s.ended_at > CAST(sqlc.arg(window_start) AS TEXT)
    UNION ALL
    SELECT s.watch_id, s.started_at, s.ended_at
    FROM watch_segments s
    WHERE s.ended_at IS NULL
      AND s.started_at < CAST(sqlc.arg(window_end) AS TEXT)
), measured AS (
    SELECT o.started_at AS began, COALESCE(o.ended_at, w.last_seen_at) AS finished
    FROM overlapping o
    CROSS JOIN watches w ON w.id = o.watch_id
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
      AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
           OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
      AND (CAST(sqlc.arg(library_filter) AS TEXT) = ''
           OR w.library_id = CAST(sqlc.arg(library_filter) AS TEXT))
      AND (CAST(sqlc.arg(user_server_filter) AS TEXT) = ''
           OR (w.media_server_id = CAST(sqlc.arg(user_server_filter) AS TEXT)
               AND w.media_user_id = CAST(sqlc.arg(media_user_filter) AS TEXT)))
), changes AS (
    SELECT m.began AS moment, 1 AS delta FROM measured m
    UNION ALL
    SELECT m.finished AS moment, -1 AS delta FROM measured m
), levels AS (
    SELECT c.moment, c.delta,
           SUM(c.delta) OVER (ORDER BY c.moment, c.delta ROWS UNBOUNDED PRECEDING) AS level
    FROM changes c
)
SELECT CAST(CASE WHEN moment < CAST(sqlc.arg(window_start) AS TEXT) OR (delta < 0 AND moment = CAST(sqlc.arg(window_start) AS TEXT)) THEN -1
            WHEN delta < 0 AND substr(moment, -8) = '.000000Z'
                 AND CAST(strftime('%s', moment) AS INTEGER) % CAST(sqlc.arg(slot_seconds) AS INTEGER) = 0
            THEN CAST(strftime('%s', moment) AS INTEGER) / CAST(sqlc.arg(slot_seconds) AS INTEGER) - 1
            ELSE CAST(strftime('%s', moment) AS INTEGER) / CAST(sqlc.arg(slot_seconds) AS INTEGER) END AS BIGINT) AS slot,
       CAST(MAX(level) AS BIGINT) AS peak,
       CAST(SUM(delta) AS BIGINT) AS net
FROM levels
WHERE moment < CAST(sqlc.arg(window_end) AS TEXT)
GROUP BY slot
ORDER BY slot
LIMIT sqlc.arg(row_limit);
