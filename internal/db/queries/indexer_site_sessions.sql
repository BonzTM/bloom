-- A session of an earlier connection is none.
-- name: GetIndexerSession :one
SELECT session.sealed, session.began_at
FROM indexer_site_sessions AS session
JOIN indexer_sites AS site ON site.id = session.site_id AND site.connection = session.connection
WHERE session.site_id = sqlc.arg(site_id) AND session.connection = sqlc.arg(connection);

-- It stores nothing for a site that is gone or has another connection by now.
-- name: SaveIndexerSession :execrows
INSERT INTO indexer_site_sessions (site_id, connection, sealed, began_at)
SELECT site.id, site.connection, sqlc.arg(sealed), sqlc.arg(began_at)
FROM indexer_sites AS site WHERE site.id = sqlc.arg(site_id) AND site.connection = sqlc.arg(connection)
ON CONFLICT (site_id) DO UPDATE
SET connection = excluded.connection, sealed = excluded.sealed, began_at = excluded.began_at;

-- name: DeleteIndexerSession :exec
DELETE FROM indexer_site_sessions WHERE site_id = sqlc.arg(site_id) AND connection = sqlc.arg(connection);

-- name: MoveIndexerSession :exec
UPDATE indexer_site_sessions SET connection = sqlc.arg(connection)
WHERE site_id = sqlc.arg(site_id) AND connection = sqlc.arg(connection_before);

-- name: DeleteEarlierIndexerSessions :exec
DELETE FROM indexer_site_sessions WHERE site_id = sqlc.arg(site_id) AND connection < sqlc.arg(connection);
