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

-- A new dispatch begins a new attempt, so what was seen before it stays as it is. A process
-- that is late does not move the time back.
-- name: TouchTrailStep :execrows
UPDATE trail_steps SET last_seen_at = CASE
    WHEN COALESCE(trail_steps.last_seen_at, trail_steps.occurred_at) < sqlc.arg(seen_at) THEN sqlc.arg(seen_at)
    ELSE trail_steps.last_seen_at END
WHERE trail_steps.request_id = sqlc.arg(request_id) AND trail_steps.step = sqlc.arg(step) AND trail_steps.failure = sqlc.arg(failure)
  AND trail_steps.connection_kind = sqlc.arg(connection_kind) AND trail_steps.connection_id = sqlc.arg(connection_id)
  AND NOT EXISTS (
      SELECT 1 FROM trail_steps AS later
      WHERE later.request_id = trail_steps.request_id AND later.step = 'sent' AND later.occurred_at > trail_steps.occurred_at
  );
