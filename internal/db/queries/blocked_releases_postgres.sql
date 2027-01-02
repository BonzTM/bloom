-- name: BlockedFingerprints :many
SELECT fingerprint FROM blocked_releases
WHERE fingerprint IN (SELECT value FROM jsonb_array_elements_text(CAST(sqlc.arg(fingerprints_json) AS jsonb)) AS prints(value));
