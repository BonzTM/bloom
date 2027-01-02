-- A refusal of an earlier login counts no more.
-- name: IndexerLoginRefused :one
SELECT COUNT(*) FROM indexer_site_logins AS login
JOIN indexer_sites AS site ON site.id = login.site_id AND site.connection = login.connection
WHERE login.site_id = sqlc.arg(site_id) AND login.connection = sqlc.arg(connection);

-- It stores nothing for a site that is gone or has another connection by now.
-- name: RefuseIndexerLogin :exec
INSERT INTO indexer_site_logins (site_id, connection, refused_at)
SELECT site.id, site.connection, sqlc.arg(refused_at)
FROM indexer_sites AS site WHERE site.id = sqlc.arg(site_id) AND site.connection = sqlc.arg(connection)
ON CONFLICT (site_id) DO UPDATE SET connection = excluded.connection, refused_at = excluded.refused_at;

-- name: AcceptIndexerLogin :exec
DELETE FROM indexer_site_logins WHERE site_id = sqlc.arg(site_id) AND connection = sqlc.arg(connection);

-- name: MoveIndexerLogin :exec
UPDATE indexer_site_logins SET connection = sqlc.arg(connection)
WHERE site_id = sqlc.arg(site_id) AND connection = sqlc.arg(connection_before);

-- name: DeleteEarlierIndexerLogins :exec
DELETE FROM indexer_site_logins WHERE site_id = sqlc.arg(site_id) AND connection < sqlc.arg(connection);

-- name: DeleteIndexerSignIns :exec
DELETE FROM indexer_site_uses WHERE site_id = sqlc.arg(site_id) AND kind IN ('signin', 'signin_unsure');
