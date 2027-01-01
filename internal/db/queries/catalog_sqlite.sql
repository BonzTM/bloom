-- SQLite always seeks the item by its key here, so it has nothing to set.

-- name: PreferSetBasedPlans :one
SELECT CAST(1 AS INTEGER);

-- name: EnsureLibrarySyncRows :exec
INSERT INTO library_syncs (media_server_id, state)
SELECT id, 'pending' FROM media_servers
WHERE TRUE
ON CONFLICT (media_server_id) DO NOTHING;
