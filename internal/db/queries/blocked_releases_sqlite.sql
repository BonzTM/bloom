-- name: BlockedFingerprints :many
SELECT fingerprint FROM blocked_releases
WHERE fingerprint IN (SELECT value FROM json_each(CAST(sqlc.arg(fingerprints_json) AS TEXT)));
