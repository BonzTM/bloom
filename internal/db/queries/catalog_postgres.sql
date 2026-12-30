-- PostgreSQL planner settings for catalog queries.

-- A full rebuild reads all of a server's items and watches, so hash joins always fit. Statistics
-- gathered before that server's items arrived promise a handful of rows, and the planner then scans
-- the whole server once per watch. The setting ends with the transaction.
-- name: PreferSetBasedPlans :exec
SELECT set_config('enable_nestloop', 'off', TRUE);
