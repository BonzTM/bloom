-- name: ListTrailSteps :many
SELECT request_id, step, occurred_at, last_seen_at, failure, connection_kind, connection_id, connection_name
FROM trail_steps
WHERE request_id IN (SELECT value FROM jsonb_array_elements_text(CAST(sqlc.arg(request_ids_json) AS jsonb)))
ORDER BY occurred_at DESC, id DESC
LIMIT sqlc.arg(row_limit);
