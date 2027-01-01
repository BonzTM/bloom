-- PostgreSQL planner settings for catalog queries.

-- A full rebuild reads all of a server's items and watches, so hash joins always fit. Statistics
-- gathered before that server's items arrived promise a handful of rows, and the planner then scans
-- the whole server once per watch. Where a nested loop is the only way, the setting makes the plan look
-- so expensive that PostgreSQL compiles it, which takes half a second for a few rows. So that is off
-- too. Both settings end with the transaction.
-- name: PreferSetBasedPlans :exec
SELECT set_config('enable_nestloop', 'off', TRUE), set_config('jit', 'off', TRUE);

-- Without the lock, a server that is deleted meanwhile fails the foreign key, and the
-- sync of every other server waits for the next pass.
-- name: EnsureLibrarySyncRows :exec
INSERT INTO library_syncs (media_server_id, state)
SELECT id, 'pending' FROM media_servers
WHERE NOT EXISTS (SELECT 1 FROM library_syncs WHERE library_syncs.media_server_id = media_servers.id)
FOR KEY SHARE
ON CONFLICT (media_server_id) DO NOTHING;
