-- name: CountRunningReleaseSearches :one
SELECT COUNT(DISTINCT s.id) FROM release_searches s
JOIN release_search_sites r ON r.search_id = s.id
WHERE s.account_id = sqlc.arg(account_id) AND s.ends_at > sqlc.arg(now_at) AND r.state = 'searching';

-- name: CreateReleaseSearch :exec
INSERT INTO release_searches (id, account_id, query, created_at, ends_at)
VALUES (sqlc.arg(id), sqlc.arg(account_id), sqlc.arg(query), sqlc.arg(created_at), sqlc.arg(ends_at));

-- name: AddReleaseSearchSite :exec
INSERT INTO release_search_sites (search_id, position, site_id, site_name, state)
VALUES (sqlc.arg(search_id), sqlc.arg(position), sqlc.arg(site_id), sqlc.arg(site_name), sqlc.arg(state));

-- name: GetReleaseSearch :one
SELECT id, account_id, query, created_at, ends_at FROM release_searches WHERE id = sqlc.arg(id);

-- name: ListReleaseSearchSites :many
SELECT position, site_id, site_name, state, reason, host, until_at, found, skipped
FROM release_search_sites WHERE search_id = sqlc.arg(search_id) ORDER BY position;

-- A site finishes once. A late answer after the end of its time changes nothing.
-- name: FinishReleaseSearchSite :execrows
UPDATE release_search_sites
SET state = sqlc.arg(state), reason = sqlc.arg(reason), host = sqlc.arg(host), until_at = sqlc.narg(until_at),
    found = sqlc.arg(found), skipped = sqlc.arg(skipped)
WHERE search_id = sqlc.arg(search_id) AND position = sqlc.arg(position) AND state = 'searching';

-- name: AddReleaseResult :exec
INSERT INTO release_results (
    search_id, number, site_id, site_name, protocol, title, size, published_at, categories,
    seeders, peers, fingerprint, sealed, found_at, seed_minutes, seed_percent
) VALUES (
    sqlc.arg(search_id), sqlc.arg(number), sqlc.arg(site_id), sqlc.arg(site_name), sqlc.arg(protocol),
    sqlc.arg(title), sqlc.arg(size), sqlc.arg(published_at), sqlc.arg(categories),
    sqlc.narg(seeders), sqlc.narg(peers), sqlc.arg(fingerprint), sqlc.arg(sealed), sqlc.arg(found_at),
    sqlc.arg(seed_minutes), sqlc.arg(seed_percent)
);

-- name: ListReleaseResults :many
SELECT search_id, number, site_id, site_name, protocol, title, size, published_at, categories,
       seeders, peers, fingerprint, sealed, found_at, seed_minutes, seed_percent
FROM release_results
WHERE search_id = sqlc.arg(search_id)
  AND (published_at < sqlc.arg(published_at) OR (published_at = sqlc.arg(published_at) AND number > sqlc.arg(number)))
ORDER BY published_at DESC, number
LIMIT sqlc.arg(page_size);

-- name: GetReleaseResult :one
SELECT search_id, number, site_id, site_name, protocol, title, size, published_at, categories,
       seeders, peers, fingerprint, sealed, found_at, seed_minutes, seed_percent
FROM release_results WHERE search_id = sqlc.arg(search_id) AND number = sqlc.arg(number);

-- name: ForgetReleaseResults :exec
DELETE FROM release_results
WHERE search_id IN (SELECT id FROM release_searches WHERE created_at <= sqlc.arg(created_at));

-- name: ForgetReleaseQueries :exec
UPDATE release_searches SET query = '{}' WHERE created_at <= sqlc.arg(created_at) AND query <> '{}';

-- name: ForgetReleaseSearches :exec
DELETE FROM release_searches WHERE created_at <= sqlc.arg(created_at);
