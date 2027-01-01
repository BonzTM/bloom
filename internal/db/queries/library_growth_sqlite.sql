-- The growth of one library, for SQLite: only the slot expression differs by engine.

-- Each row counts the titles that came to and left the library in one slot. The
-- starting stock came without being an addition. What left until recorded_from
-- departed, but is no removal: the first completed walk finds only the state of then.
-- name: ListLibraryTitleSlots :many
SELECT slot, CAST(SUM(arrived) AS BIGINT) AS arrived, CAST(SUM(added) AS BIGINT) AS added,
       CAST(SUM(departed) AS BIGINT) AS departed, CAST(SUM(removed) AS BIGINT) AS removed
FROM (
    SELECT CAST(strftime('%s', s.began_at) AS INTEGER) / CAST(sqlc.arg(slot_seconds) AS INTEGER) AS slot,
           1 AS arrived, CASE WHEN s.stock = TRUE THEN 0 ELSE 1 END AS added, 0 AS departed, 0 AS removed
    FROM library_title_stays s
    WHERE s.media_server_id = sqlc.arg(media_server_id) AND s.library_id = sqlc.arg(library_id)
      AND s.began_at >= CAST(sqlc.arg(window_start) AS TEXT) AND s.began_at < CAST(sqlc.arg(window_end) AS TEXT)
    UNION ALL
    SELECT CAST(strftime('%s', s.ended_at) AS INTEGER) / CAST(sqlc.arg(slot_seconds) AS INTEGER) AS slot,
           0 AS arrived, 0 AS added, 1 AS departed,
           CASE WHEN s.ended_at > CAST(sqlc.arg(recorded_from) AS TEXT) THEN 1 ELSE 0 END AS removed
    FROM library_title_stays s
    WHERE s.media_server_id = sqlc.arg(media_server_id) AND s.library_id = sqlc.arg(library_id)
      AND s.ended_at >= CAST(sqlc.arg(window_start) AS TEXT) AND s.ended_at < CAST(sqlc.arg(window_end) AS TEXT)
) AS changes
GROUP BY slot
ORDER BY slot
LIMIT sqlc.arg(row_limit);
