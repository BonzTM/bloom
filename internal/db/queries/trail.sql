-- The steps of requests, which the platform keeps. Both engines use these queries.

-- name: RecordTrailStep :exec
INSERT INTO trail_steps (
    id, request_id, step, occurred_at, failure, connection_kind, connection_id, connection_name
) VALUES (
    sqlc.arg(id), sqlc.arg(request_id), sqlc.arg(step), sqlc.arg(occurred_at), sqlc.arg(failure),
    sqlc.arg(connection_kind), sqlc.arg(connection_id), sqlc.arg(connection_name)
);

-- name: CountTrailStepsAt :one
SELECT COUNT(*) FROM trail_steps
WHERE request_id = sqlc.arg(request_id) AND step = sqlc.arg(step) AND occurred_at = sqlc.arg(occurred_at);
