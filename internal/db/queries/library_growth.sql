-- How the titles of each library change. A title is a movie or a series.

-- A walk read the whole library. Only the holder of the lease can say so.
-- name: RecordLibraryWalk :execrows
INSERT INTO library_title_records (media_server_id, library_id, walked_at)
SELECT ls.media_server_id, sqlc.arg(library_id), ls.started_at
FROM library_syncs ls
WHERE ls.media_server_id = sqlc.arg(media_server_id)
  AND ls.state = 'running' AND ls.lease_token = sqlc.arg(token)
ON CONFLICT (media_server_id, library_id) DO UPDATE SET walked_at = excluded.walked_at;

-- An older version notes no library that it read, and can leave a walk that this one
-- completes. What such a walk stored in a library shows that it read it, unless the
-- library was left out halfway.
-- name: RecordLibrariesSeen :exec
INSERT INTO library_title_records (media_server_id, library_id, walked_at)
SELECT DISTINCT li.media_server_id, li.library_id, ls.started_at
FROM library_syncs ls
JOIN library_items li ON li.media_server_id = ls.media_server_id
WHERE ls.media_server_id = sqlc.arg(media_server_id) AND li.last_seen_at >= ls.started_at
  AND NOT EXISTS (
      SELECT 1 FROM media_server_exclusions e
      WHERE e.media_server_id = li.media_server_id AND e.kind = 'library' AND e.external_id = li.library_id)
ON CONFLICT (media_server_id, library_id) DO UPDATE SET walked_at = excluded.walked_at;

-- A title that is archived, or in another library, has left. The record of an
-- excluded library stays as it is until a walk reads the library again.
-- name: CloseLibraryTitleStays :exec
UPDATE library_title_stays
SET ended_at = CASE WHEN began_at > sqlc.arg(now) THEN began_at ELSE sqlc.arg(now) END
WHERE library_title_stays.media_server_id = sqlc.arg(media_server_id)
  AND library_title_stays.ended_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM media_server_exclusions e
      WHERE e.media_server_id = library_title_stays.media_server_id AND e.kind = 'library'
        AND e.external_id = library_title_stays.library_id)
  AND NOT EXISTS (
      SELECT 1 FROM library_items li
      WHERE li.media_server_id = library_title_stays.media_server_id
        AND li.item_id = library_title_stays.item_id
        AND li.library_id = library_title_stays.library_id
        AND li.archived = FALSE AND li.item_type IN ('Movie', 'Series'));

-- Only a library that this walk read gets titles: a walk that failed can have left
-- others in the catalog. What the first completed walk of a library finds is its
-- starting stock.
-- name: OpenLibraryTitleStays :exec
INSERT INTO library_title_stays (media_server_id, item_id, library_id, began_at, stock)
SELECT li.media_server_id, li.item_id, li.library_id, sqlc.arg(now), r.recorded_from IS NULL
FROM library_syncs ls
JOIN library_title_records r ON r.media_server_id = ls.media_server_id AND r.walked_at = ls.started_at
JOIN library_items li ON li.media_server_id = r.media_server_id AND li.library_id = r.library_id
WHERE ls.media_server_id = sqlc.arg(media_server_id)
  AND li.archived = FALSE AND li.item_type IN ('Movie', 'Series')
  AND NOT EXISTS (
      SELECT 1 FROM media_server_exclusions e
      WHERE e.media_server_id = r.media_server_id AND e.kind = 'library'
        AND e.external_id = r.library_id)
  AND NOT EXISTS (
      SELECT 1 FROM library_title_stays present
      WHERE present.media_server_id = li.media_server_id AND present.item_id = li.item_id
        AND present.library_id = li.library_id AND present.ended_at IS NULL);

-- The record of a library starts when a walk that read it completes.
-- name: StartLibraryTitleRecords :exec
UPDATE library_title_records SET recorded_from = sqlc.arg(now)
WHERE library_title_records.media_server_id = sqlc.arg(media_server_id)
  AND library_title_records.recorded_from IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM media_server_exclusions e
      WHERE e.media_server_id = library_title_records.media_server_id AND e.kind = 'library'
        AND e.external_id = library_title_records.library_id)
  AND library_title_records.walked_at = (
      SELECT ls.started_at FROM library_syncs ls
      WHERE ls.media_server_id = library_title_records.media_server_id);

-- name: GetLibraryTitleRecord :one
SELECT recorded_from FROM library_title_records
WHERE media_server_id = sqlc.arg(media_server_id) AND library_id = sqlc.arg(library_id);

-- name: GetFirstLibraryTitle :one
SELECT began_at FROM library_title_stays
WHERE media_server_id = sqlc.arg(media_server_id) AND library_id = sqlc.arg(library_id)
ORDER BY began_at LIMIT 1;

-- name: CountLibraryTitlesAt :one
SELECT COUNT(*) AS titles FROM library_title_stays
WHERE media_server_id = sqlc.arg(media_server_id) AND library_id = sqlc.arg(library_id)
  AND began_at < sqlc.arg(at) AND (ended_at IS NULL OR ended_at >= sqlc.arg(at));
