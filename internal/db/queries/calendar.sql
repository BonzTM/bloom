-- The release calendar. calendar_titles and calendar_dates are a copy of what the metadata
-- provider says. Requests, followed titles, and the library decide which titles are in it, and
-- who sees them. A request counts until it is declined, cancelled, or closed, which all store
-- 'declined'. Migration 00048 has the views of the follows and of the library.

-- Titles to read, in the order of spec 0006: requested, then followed, then library series, the
-- newest first in each. total counts all of them, also those after the limit. A library series
-- that has ended waits until ended_before, because it can come back.
-- name: ListWantedCalendarTitles :many
WITH wanted AS (
    SELECT requests.kind, requests.provider, requests.provider_id, 1 AS source, MAX(requests.created_at) AS newest
    FROM requests
    WHERE requests.status <> 'declined'
    GROUP BY requests.kind, requests.provider, requests.provider_id
    UNION ALL
    SELECT followed.kind, followed.provider, followed.provider_id, 2 AS source, MAX(followed.created_at) AS newest
    FROM calendar_follows AS followed
    GROUP BY followed.kind, followed.provider, followed.provider_id
    UNION ALL
    SELECT 'series' AS kind, 'tmdb' AS provider, CAST(item.tmdb_id AS TEXT) AS provider_id, 3 AS source,
           MAX(item.added_at) AS newest
    FROM calendar_library AS item
    WHERE NOT EXISTS (
        SELECT 1 FROM calendar_titles AS known
        WHERE known.kind = 'series' AND known.provider = 'tmdb' AND known.provider_id = CAST(item.tmdb_id AS TEXT)
          AND known.ended = TRUE AND known.attempted_at > sqlc.arg(ended_before)
    )
    GROUP BY item.tmdb_id
), ordered AS (
    SELECT wanted.kind, wanted.provider, wanted.provider_id, wanted.source, wanted.newest,
           ROW_NUMBER() OVER (PARTITION BY wanted.kind, wanted.provider, wanted.provider_id ORDER BY wanted.source) AS place
    FROM wanted
)
SELECT ordered.kind, ordered.provider, ordered.provider_id, COUNT(*) OVER () AS total
FROM ordered
WHERE ordered.place = 1
ORDER BY ordered.source, ordered.newest DESC, ordered.provider_id, ordered.kind
LIMIT CAST(sqlc.arg(row_limit) AS BIGINT);

-- name: ListCalendarTitleStates :many
SELECT kind, provider, provider_id, ended, attempted_at FROM calendar_titles
ORDER BY kind, provider, provider_id;

-- name: GetCalendarReader :one
SELECT left_out, failure, retry_at FROM calendar_reader WHERE id = 1;

-- One process reads at a time. A lease that ends after latest_expiry comes from a wrong clock.
-- name: ClaimCalendarReader :execrows
INSERT INTO calendar_reader (id, lease_token, lease_expires_at)
VALUES (1, sqlc.arg(lease_token), sqlc.arg(lease_expires_at))
ON CONFLICT (id) DO UPDATE SET lease_token = excluded.lease_token, lease_expires_at = excluded.lease_expires_at
WHERE calendar_reader.lease_expires_at IS NULL OR calendar_reader.lease_expires_at <= sqlc.arg(now)
   OR calendar_reader.lease_expires_at > sqlc.arg(latest_expiry);

-- name: RenewCalendarReader :execrows
UPDATE calendar_reader SET lease_expires_at = sqlc.arg(lease_expires_at)
WHERE id = 1 AND lease_token = sqlc.arg(lease_token);

-- name: ReleaseCalendarReader :execrows
UPDATE calendar_reader
SET lease_token = '', lease_expires_at = NULL, left_out = sqlc.arg(left_out), failure = sqlc.arg(failure),
    retry_at = sqlc.arg(retry_at)
WHERE id = 1 AND lease_token = sqlc.arg(lease_token);

-- name: SaveCalendarTitle :exec
INSERT INTO calendar_titles (kind, provider, provider_id, title, release_year, poster_path, ended, failed, attempted_at, read_at)
VALUES (
    sqlc.arg(kind), sqlc.arg(provider), sqlc.arg(provider_id), sqlc.arg(title), sqlc.arg(release_year),
    sqlc.arg(poster_path), sqlc.arg(ended), FALSE, sqlc.arg(attempted_at), sqlc.arg(read_at)
)
ON CONFLICT (kind, provider, provider_id) DO UPDATE SET
    title = excluded.title, release_year = excluded.release_year, poster_path = excluded.poster_path,
    ended = excluded.ended, failed = FALSE, attempted_at = excluded.attempted_at, read_at = excluded.read_at;

-- A failed try keeps everything from the last good one.
-- name: FailCalendarTitle :exec
INSERT INTO calendar_titles (kind, provider, provider_id, failed, attempted_at)
VALUES (sqlc.arg(kind), sqlc.arg(provider), sqlc.arg(provider_id), TRUE, sqlc.arg(attempted_at))
ON CONFLICT (kind, provider, provider_id) DO UPDATE SET failed = TRUE, attempted_at = excluded.attempted_at;

-- name: DeleteCalendarTitle :exec
DELETE FROM calendar_titles
WHERE kind = sqlc.arg(kind) AND provider = sqlc.arg(provider) AND provider_id = sqlc.arg(provider_id);

-- name: DeleteCalendarDates :exec
DELETE FROM calendar_dates
WHERE kind = sqlc.arg(kind) AND provider = sqlc.arg(provider) AND provider_id = sqlc.arg(provider_id);

-- name: CreateCalendarDate :exec
INSERT INTO calendar_dates (kind, provider, provider_id, release_type, season_number, episode_number, episode_name, day)
VALUES (
    sqlc.arg(kind), sqlc.arg(provider), sqlc.arg(provider_id), sqlc.arg(release_type), sqlc.arg(season_number),
    sqlc.arg(episode_number), sqlc.arg(episode_name), sqlc.arg(day)
)
ON CONFLICT DO NOTHING;

-- name: CountSkippedCalendarTitles :one
SELECT COUNT(*) FROM calendar_titles WHERE failed = TRUE;

-- The age of the calendar: the oldest dates among the titles that are read every day. A skipped
-- title and a series that has ended have their own age, and count only when there is nothing else.
-- name: GetCalendarAge :one
SELECT read_at FROM calendar_titles
WHERE read_at IS NOT NULL
ORDER BY CASE WHEN failed OR ended THEN 1 ELSE 0 END, read_at
LIMIT 1;

-- The dates that one account may see (OP-4): series in the library, what it follows, and what it
-- requested. An approver sees what everybody requested.
-- name: ListCalendarEntries :many
SELECT release.day, release.release_type, release.season_number, release.episode_number, release.episode_name,
       title.kind, title.provider, title.provider_id, title.title, title.release_year, title.poster_path, title.read_at
FROM calendar_dates AS release
JOIN calendar_titles AS title
  ON title.kind = release.kind AND title.provider = release.provider AND title.provider_id = release.provider_id
WHERE release.day >= sqlc.arg(from_day) AND release.day <= sqlc.arg(to_day) AND (
    EXISTS (
        SELECT 1 FROM requests
        WHERE requests.kind = title.kind AND requests.provider = title.provider
          AND requests.provider_id = title.provider_id AND requests.status <> 'declined'
          AND (requests.requester_account_id = sqlc.arg(account_id) OR CAST(sqlc.arg(all_requests) AS BOOLEAN))
    ) OR EXISTS (
        SELECT 1 FROM calendar_follows AS followed
        WHERE followed.account_id = sqlc.arg(account_id) AND followed.kind = title.kind
          AND followed.provider = title.provider AND followed.provider_id = title.provider_id
    ) OR (title.kind = 'series' AND EXISTS (
        SELECT 1 FROM calendar_library AS item WHERE item.tmdb_id = CAST(title.provider_id AS BIGINT)
    ))
)
ORDER BY release.day, title.title, title.kind, title.provider_id, release.season_number, release.episode_number, release.release_type
LIMIT CAST(sqlc.arg(row_limit) AS BIGINT);
