-- name: GetBackupSchedule :one
SELECT series, handled_restores, last_good_at, last_good_size, failure, failed_at, retry_at, confirmed, started_at, leftovers, leftover_reason
FROM backup_schedule WHERE id = 1;

-- name: CountRestores :one
SELECT count(*) FROM restores;

-- One process at a time. A lease that ends after latest_expiry comes from a wrong clock.
-- A start that is still there means that the run before was cut off. failed_at then stays
-- the one of the first such run in a row.
-- name: ClaimBackupSchedule :execrows
INSERT INTO backup_schedule (id, lease_token, lease_expires_at, started_at)
VALUES (1, sqlc.arg(lease_token), sqlc.arg(lease_expires_at), sqlc.arg(now))
ON CONFLICT (id) DO UPDATE SET lease_token = excluded.lease_token, lease_expires_at = excluded.lease_expires_at,
    failure = CASE WHEN backup_schedule.started_at IS NULL THEN backup_schedule.failure ELSE 'interrupted' END,
    failed_at = CASE WHEN backup_schedule.started_at IS NULL OR backup_schedule.failure = 'interrupted'
        THEN backup_schedule.failed_at ELSE backup_schedule.started_at END,
    started_at = excluded.started_at
WHERE backup_schedule.lease_expires_at IS NULL OR backup_schedule.lease_expires_at <= sqlc.arg(now)
   OR backup_schedule.lease_expires_at > sqlc.arg(latest_expiry);

-- name: ReleaseBackupSchedule :execrows
UPDATE backup_schedule
SET lease_token = '', lease_expires_at = NULL, started_at = NULL, last_good_at = sqlc.arg(last_good_at),
    last_good_size = sqlc.arg(last_good_size), failure = sqlc.arg(failure),
    failed_at = sqlc.arg(failed_at), retry_at = sqlc.arg(retry_at), confirmed = sqlc.arg(confirmed),
    leftovers = sqlc.arg(leftovers), leftover_reason = sqlc.arg(leftover_reason)
WHERE id = 1 AND lease_token = sqlc.arg(lease_token);

-- The change of the row keeps every other claim away until the transaction ends.
-- name: HoldBackupSchedule :execrows
UPDATE backup_schedule SET lease_token = lease_token WHERE id = 1 AND lease_token = sqlc.arg(lease_token);

-- name: StartBackupSeries :exec
UPDATE backup_schedule
SET series = sqlc.arg(series), handled_restores = (SELECT count(*) FROM restores), last_good_at = NULL,
    last_good_size = 0,
    failure = '', failed_at = NULL, retry_at = NULL, confirmed = FALSE,
    leftovers = 0, leftover_reason = ''
WHERE id = 1;

-- name: DeleteBackupFiles :exec
DELETE FROM backup_files;

-- The newest first, in the order of writing.
-- name: ListBackupFiles :many
SELECT name, number, state, size, checksum, created_at FROM backup_files ORDER BY number DESC;

-- name: CreateBackupFile :exec
INSERT INTO backup_files (name, number, state, created_at)
VALUES (sqlc.arg(name), (SELECT COALESCE(MAX(number), 0) + 1 FROM backup_files), 'writing', sqlc.arg(created_at));

-- name: ChangeBackupFile :execrows
UPDATE backup_files SET state = sqlc.arg(state), size = sqlc.arg(size), checksum = sqlc.arg(checksum)
WHERE name = sqlc.arg(name);

-- name: DeleteBackupFile :exec
DELETE FROM backup_files WHERE name = sqlc.arg(name);

-- name: ConfirmBackupDirectory :execrows
UPDATE backup_schedule SET confirmed = TRUE, retry_at = NULL
WHERE id = 1 AND failure = 'last_file_missing' AND NOT confirmed AND started_at IS NULL
  AND series = sqlc.arg(series) AND failed_at = sqlc.arg(failed_at);
