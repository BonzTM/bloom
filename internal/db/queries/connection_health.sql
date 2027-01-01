-- name: ListConnectionHealth :many
SELECT kind, connection_id, checked_at, answered_at, failed_since, failure
FROM connection_health
ORDER BY kind, connection_id;

-- One statement, so replicas that check at the same time cannot lose the time of the first failure.
-- An older answer changes nothing and returns no row. A stored time after the limit comes from a wrong
-- clock. Without that exception it would refuse every answer until the clock gets there.
-- name: RecordConnectionCheck :one
INSERT INTO connection_health (kind, connection_id, checked_at, answered_at, failed_since, failure)
VALUES (
    sqlc.arg(kind), sqlc.arg(connection_id), sqlc.arg(checked_at), sqlc.narg(answered_at),
    sqlc.narg(failed_since), sqlc.arg(failure)
)
ON CONFLICT (kind, connection_id) DO UPDATE SET
    checked_at = excluded.checked_at,
    answered_at = COALESCE(excluded.answered_at, connection_health.answered_at),
    failed_since = CASE WHEN connection_health.failed_since < excluded.failed_since
        THEN connection_health.failed_since ELSE excluded.failed_since END,
    failure = excluded.failure
WHERE connection_health.checked_at < excluded.checked_at
   OR connection_health.checked_at > sqlc.arg(plausible_until)
RETURNING kind, connection_id, checked_at, answered_at, failed_since, failure;

-- name: ForgetConnection :exec
DELETE FROM connection_health WHERE kind = sqlc.arg(kind) AND connection_id = sqlc.arg(connection_id);
