-- name: GetDownload :one
SELECT d.id, d.account_id, COALESCE(a.username, '') AS account_name, d.client_id, d.client_kind, COALESCE(c.name, d.client_name) AS client_name,
       CAST(CASE WHEN c.id IS NULL THEN 1 ELSE 0 END AS INTEGER) AS client_gone, d.category, d.site_id,
       d.site_name, d.protocol, d.fingerprint, d.release_name, d.size, d.title, d.sealed_ref, d.mark,
       d.replaces, d.phase, d.reason, d.tries, d.next_try_at, d.intent_at, d.hash_one, d.hash_two,
       d.job_id, d.job_state, d.look, d.looked_at, d.look_number, d.created_at, d.updated_at,
       d.idle_ms, d.byte_at, d.absent_since, d.is_missing, COALESCE(c.stalled_after_minutes, 60) AS stalled_after_minutes,
       d.ended_at, d.handled_at, d.handled_how, d.removed_at, d.removal_at, d.removal_until, d.removal_how,
       d.seed_minutes, d.seed_percent,
       CAST(CASE WHEN EXISTS (SELECT 1 FROM blocked_releases AS b WHERE b.fingerprint = d.fingerprint
            OR (b.hash_one <> '' AND b.hash_one = d.hash_one) OR (b.hash_two <> '' AND b.hash_two = d.hash_two)) THEN 1 ELSE 0 END AS INTEGER) AS is_blocked
FROM downloads AS d LEFT JOIN download_clients AS c ON c.id = d.client_id
     LEFT JOIN accounts AS a ON a.id = d.account_id
WHERE d.id = sqlc.arg(id);

-- A view is what the person has to do next, as core.DownloadView says. A job whose client was
-- removed never changes again. One that finished at left_from or before is left behind.
-- name: ListDownloads :many
SELECT d.id, d.account_id, COALESCE(a.username, '') AS account_name, d.client_id, d.client_kind, COALESCE(c.name, d.client_name) AS client_name,
       CAST(CASE WHEN c.id IS NULL THEN 1 ELSE 0 END AS INTEGER) AS client_gone, d.category, d.site_id,
       d.site_name, d.protocol, d.fingerprint, d.release_name, d.size, d.title, d.sealed_ref, d.mark,
       d.replaces, d.phase, d.reason, d.tries, d.next_try_at, d.intent_at, d.hash_one, d.hash_two,
       d.job_id, d.job_state, d.look, d.looked_at, d.look_number, d.created_at, d.updated_at,
       d.idle_ms, d.byte_at, d.absent_since, d.is_missing, COALESCE(c.stalled_after_minutes, 60) AS stalled_after_minutes,
       d.ended_at, d.handled_at, d.handled_how, d.removed_at, d.removal_at, d.removal_until, d.removal_how,
       d.seed_minutes, d.seed_percent,
       CAST(CASE WHEN EXISTS (SELECT 1 FROM blocked_releases AS b WHERE b.fingerprint = d.fingerprint
            OR (b.hash_one <> '' AND b.hash_one = d.hash_one) OR (b.hash_two <> '' AND b.hash_two = d.hash_two)) THEN 1 ELSE 0 END AS INTEGER) AS is_blocked
FROM downloads AS d LEFT JOIN download_clients AS c ON c.id = d.client_id
     LEFT JOIN accounts AS a ON a.id = d.account_id
WHERE (CAST(sqlc.arg(phase) AS TEXT) = '' OR d.phase = CAST(sqlc.arg(phase) AS TEXT))
  AND (CAST(sqlc.arg(view) AS TEXT) = '' OR CAST(sqlc.arg(view) AS TEXT) = CASE
       WHEN d.phase = 'given_up' OR (d.phase = 'following' AND (c.id IS NULL OR d.handled_at IS NOT NULL
            OR (d.job_state = 'finished' AND d.removed_at IS NULL AND (d.ended_at IS NULL OR d.ended_at > sqlc.arg(left_from))))) THEN 'ended'
       WHEN d.phase IN ('uncertain', 'failed') OR (d.phase = 'following' AND (d.job_state IN ('finished', 'needs_attention', 'failed') OR d.is_missing OR d.removed_at IS NOT NULL
            OR (d.job_state = 'downloading' AND d.idle_ms >= c.stalled_after_minutes * 60000))) THEN 'attention'
       ELSE 'running' END)
  AND (CAST(sqlc.arg(after_id) AS TEXT) = ''
       OR d.created_at < (SELECT p.created_at FROM downloads AS p WHERE p.id = CAST(sqlc.arg(after_id) AS TEXT))
       OR (d.created_at = (SELECT p.created_at FROM downloads AS p WHERE p.id = CAST(sqlc.arg(after_id) AS TEXT))
           AND d.id < CAST(sqlc.arg(after_id) AS TEXT)))
ORDER BY d.created_at DESC, d.id DESC
LIMIT sqlc.arg(page_size);

-- The JSON of a title begins with its kind and its number, and after the number comes a comma or
-- the end. So one number is never found in a longer one.
-- name: DownloadsOfTitle :many
SELECT d.id, d.account_id, COALESCE(a.username, '') AS account_name, d.client_id, d.client_kind, COALESCE(c.name, d.client_name) AS client_name,
       CAST(CASE WHEN c.id IS NULL THEN 1 ELSE 0 END AS INTEGER) AS client_gone, d.category, d.site_id,
       d.site_name, d.protocol, d.fingerprint, d.release_name, d.size, d.title, d.sealed_ref, d.mark,
       d.replaces, d.phase, d.reason, d.tries, d.next_try_at, d.intent_at, d.hash_one, d.hash_two,
       d.job_id, d.job_state, d.look, d.looked_at, d.look_number, d.created_at, d.updated_at,
       d.idle_ms, d.byte_at, d.absent_since, d.is_missing, COALESCE(c.stalled_after_minutes, 60) AS stalled_after_minutes,
       d.ended_at, d.handled_at, d.handled_how, d.removed_at, d.removal_at, d.removal_until, d.removal_how,
       d.seed_minutes, d.seed_percent,
       CAST(CASE WHEN EXISTS (SELECT 1 FROM blocked_releases AS b WHERE b.fingerprint = d.fingerprint
            OR (b.hash_one <> '' AND b.hash_one = d.hash_one) OR (b.hash_two <> '' AND b.hash_two = d.hash_two)) THEN 1 ELSE 0 END AS INTEGER) AS is_blocked
FROM downloads AS d LEFT JOIN download_clients AS c ON c.id = d.client_id
     LEFT JOIN accounts AS a ON a.id = d.account_id
WHERE (substr(d.title, 1, length(CAST(sqlc.arg(title_start) AS TEXT)) + 1) = CAST(sqlc.arg(title_start) AS TEXT) || ','
       OR d.title = CAST(sqlc.arg(title_start) AS TEXT) || '}')
  AND (CAST(sqlc.arg(open_only) AS INTEGER) = 0 OR (c.id IS NOT NULL AND (d.phase IN ('waiting', 'sending', 'uncertain')
       OR (d.phase = 'following' AND d.job_state NOT IN ('finished', 'failed') AND NOT d.is_missing AND d.removed_at IS NULL AND d.handled_at IS NULL))))
  AND (CAST(sqlc.arg(after_id) AS TEXT) = ''
       OR d.created_at < (SELECT p.created_at FROM downloads AS p WHERE p.id = CAST(sqlc.arg(after_id) AS TEXT))
       OR (d.created_at = (SELECT p.created_at FROM downloads AS p WHERE p.id = CAST(sqlc.arg(after_id) AS TEXT))
           AND d.id < CAST(sqlc.arg(after_id) AS TEXT)))
ORDER BY d.created_at DESC, d.id DESC
LIMIT sqlc.arg(row_limit);

-- Keeps the row of a client until the end of the transaction. So nobody adds a download to a
-- client while somebody else removes it, and two clicks come one after the other.
-- name: LockDownloadClient :execrows
UPDATE download_clients SET id = id WHERE id = sqlc.arg(id);

-- name: OpenDownloadOfRelease :many
SELECT id FROM downloads
WHERE client_id = sqlc.arg(client_id) AND fingerprint = sqlc.arg(fingerprint)
  AND (phase IN ('waiting', 'sending', 'uncertain') OR (phase = 'following' AND job_state NOT IN ('finished', 'failed') AND NOT is_missing AND removed_at IS NULL AND handled_at IS NULL))
LIMIT 1;

-- What a client must still get, and every open job of it.
-- name: CountOpenDownloads :one
SELECT CAST(COALESCE(SUM(CASE WHEN phase IN ('waiting', 'sending', 'uncertain') THEN 1 ELSE 0 END), 0) AS INTEGER) AS unsent,
       CAST(COUNT(*) AS INTEGER) AS all_open
FROM downloads
WHERE client_id = sqlc.arg(client_id)
  AND (phase IN ('waiting', 'sending', 'uncertain') OR (phase = 'following' AND job_state NOT IN ('finished', 'failed') AND NOT is_missing AND removed_at IS NULL AND handled_at IS NULL));

-- name: KeepNameOfDownloadClient :exec
UPDATE downloads SET client_name = (SELECT c.name FROM download_clients AS c WHERE c.id = downloads.client_id)
WHERE client_id = sqlc.arg(client_id);

-- name: CreateDownload :exec
INSERT INTO downloads (
    id, account_id, client_id, client_kind, client_name, category, site_id, site_name, protocol,
    fingerprint, release_name, size, title, sealed_ref, mark, replaces, phase, next_try_at,
    claim_until, restores_seen, created_at, updated_at, seed_minutes, seed_percent
) VALUES (
    sqlc.arg(id), sqlc.narg(account_id), sqlc.arg(client_id), sqlc.arg(client_kind), sqlc.arg(client_name),
    sqlc.arg(category), sqlc.arg(site_id), sqlc.arg(site_name), sqlc.arg(protocol), sqlc.arg(fingerprint),
    sqlc.arg(release_name), sqlc.arg(size), sqlc.arg(title), sqlc.narg(sealed_ref), sqlc.arg(mark),
    sqlc.arg(replaces), 'waiting', sqlc.arg(created_at), sqlc.arg(created_at),
    (SELECT COUNT(*) FROM restores), sqlc.arg(created_at), sqlc.arg(created_at),
    sqlc.arg(seed_minutes), sqlc.arg(seed_percent)
);

-- name: GiveUpDownload :execrows
UPDATE downloads SET phase = 'given_up', sealed_ref = NULL, updated_at = sqlc.arg(given_up_at)
WHERE id = sqlc.arg(id) AND (phase = 'uncertain'
    OR (CAST(sqlc.arg(uncertain_only) AS INTEGER) = 0 AND phase IN ('waiting', 'failed')));

-- The same for one that was not sent, when a retry or a block deals with it. A turn that runs for
-- a waiting one cannot store its intent then.
-- name: EndUnsentDownload :execrows
UPDATE downloads SET phase = 'given_up', sealed_ref = NULL, updated_at = sqlc.arg(at), handled_at = sqlc.narg(handled_at), handled_how = sqlc.arg(handled_how)
WHERE id = sqlc.arg(id) AND phase IN ('waiting', 'failed');

-- A turn that ends after unreal_at is longer than any turn: the clock was set back.
-- name: SettleInterruptedDownloads :execrows
UPDATE downloads SET phase = 'uncertain', reason = sqlc.arg(reason), updated_at = sqlc.arg(settled_at)
WHERE phase = 'sending' AND (claim_until <= sqlc.arg(settled_at) OR claim_until > sqlc.arg(unreal_at));

-- What was not sent in a backup can have been sent after it. Restores are counted, because the
-- clock of the new host can be behind.
-- name: SettleRestoredDownloads :execrows
UPDATE downloads SET phase = 'uncertain', reason = sqlc.arg(reason), updated_at = sqlc.arg(settled_at)
WHERE phase IN ('waiting', 'sending') AND restores_seen < (SELECT COUNT(*) FROM restores);

-- Some for each client, so that many for one of them hide no other one.
-- name: DueDownloads :many
WITH ranked AS (
    SELECT d.id, d.client_id, d.next_try_at,
           ROW_NUMBER() OVER (PARTITION BY d.client_id ORDER BY d.next_try_at, d.id) AS place
    FROM downloads AS d
    WHERE d.phase = 'waiting' AND d.next_try_at <= sqlc.arg(due_at)
      AND (d.claim_until <= sqlc.arg(due_at) OR d.claim_until > sqlc.arg(unreal_at))
)
SELECT id, client_id
FROM ranked
WHERE place <= CAST(sqlc.arg(for_each_client) AS INTEGER)
ORDER BY next_try_at, id;

-- name: ClaimDownload :execrows
UPDATE downloads SET claim_until = sqlc.arg(until_at)
WHERE downloads.id = sqlc.arg(id) AND phase = 'waiting' AND next_try_at <= sqlc.arg(claimed_at)
  AND (claim_until <= sqlc.arg(claimed_at) OR claim_until > sqlc.arg(unreal_at))
  AND restores_seen = (SELECT COUNT(*) FROM restores);

-- Somebody repaired the client, so nothing waits for its next try.
-- name: WakeDownloads :exec
UPDATE downloads SET next_try_at = created_at WHERE client_id = sqlc.arg(client_id) AND phase = 'waiting';

-- A blocked download that waits ends at its next turn, so that turn comes now.
-- name: HurryBlockedDownloads :exec
UPDATE downloads SET next_try_at = created_at WHERE fingerprint = sqlc.arg(fingerprint) AND phase = 'waiting';

-- name: StartDownload :execrows
UPDATE downloads
SET phase = 'sending', reason = '', intent_at = sqlc.narg(intent_at), claim_until = sqlc.arg(until_at),
    hash_one = sqlc.arg(hash_one), hash_two = sqlc.arg(hash_two), updated_at = sqlc.arg(started_at)
WHERE downloads.id = sqlc.arg(id) AND phase = 'waiting' AND claim_until = sqlc.arg(claim_until) AND claim_until > sqlc.arg(started_at)
  AND NOT EXISTS (SELECT 1 FROM blocked_releases AS b WHERE b.fingerprint = downloads.fingerprint
      OR (b.hash_one <> '' AND b.hash_one = sqlc.arg(hash_one)) OR (b.hash_two <> '' AND b.hash_two = sqlc.arg(hash_two)));

-- name: EndDownloadTurn :execrows
UPDATE downloads
SET phase = sqlc.arg(phase), reason = sqlc.arg(reason), tries = sqlc.arg(tries), next_try_at = sqlc.arg(next_try_at),
    claim_until = sqlc.arg(ended_at), updated_at = sqlc.arg(ended_at),
    hash_one = CASE WHEN CAST(sqlc.arg(hash_one) AS TEXT) = '' THEN hash_one ELSE CAST(sqlc.arg(hash_one) AS TEXT) END,
    hash_two = CASE WHEN CAST(sqlc.arg(hash_two) AS TEXT) = '' THEN hash_two ELSE CAST(sqlc.arg(hash_two) AS TEXT) END,
    sealed_ref = CASE WHEN CAST(sqlc.arg(keep_ref) AS INTEGER) = 1 THEN sealed_ref ELSE NULL END
WHERE id = sqlc.arg(id) AND phase = 'waiting' AND claim_until = sqlc.arg(claim_until);

-- A late result still counts for an uncertain download, because nobody else sends it.
-- name: EndDownloadSend :execrows
UPDATE downloads
SET phase = sqlc.arg(phase), reason = sqlc.arg(reason), tries = sqlc.arg(tries), next_try_at = sqlc.arg(next_try_at),
    job_id = sqlc.arg(job_id), claim_until = sqlc.arg(ended_at), updated_at = sqlc.arg(updated_at),
    intent_at = CASE WHEN CAST(sqlc.arg(keep_intent) AS INTEGER) = 1 THEN intent_at ELSE NULL END,
    sealed_ref = CASE WHEN CAST(sqlc.arg(keep_ref) AS INTEGER) = 1 THEN sealed_ref ELSE NULL END
WHERE id = sqlc.arg(id) AND phase IN ('sending', 'uncertain') AND intent_at = sqlc.narg(intent_at);

-- The client has something new, so nobody waits for the next look.
-- name: HurryDownloadClientLook :exec
UPDATE download_clients SET next_look_at = sqlc.arg(at)
WHERE download_clients.id = (SELECT d.client_id FROM downloads AS d WHERE d.id = sqlc.arg(download_id)) AND next_look_at > sqlc.arg(at);

-- A job can exist after an intent, and after a restore also without one. After Give up, somebody
-- who waits for it has some time to see it. A removal without an answer waits for a look, however
-- old the download is, until the job was seen after its turn.
-- name: FollowedDownloadClients :many
SELECT c.id, CAST(MAX(CASE WHEN (d.phase IN ('waiting', 'sending', 'uncertain') OR (d.phase = 'following' AND d.job_state NOT IN ('finished', 'failed') AND NOT d.is_missing AND d.removed_at IS NULL AND d.handled_at IS NULL)) THEN 1 ELSE 0 END) AS INTEGER) AS has_open
FROM downloads AS d JOIN download_clients AS c ON c.id = d.client_id
WHERE d.phase IN ('sending', 'uncertain') OR (d.phase = 'following' AND (d.handled_at IS NULL OR d.handled_at > sqlc.arg(given_up_after)))
   OR (d.removal_at IS NOT NULL AND (d.looked_at IS NULL OR d.looked_at <= d.removal_until))
   OR (d.phase = 'given_up' AND d.updated_at > sqlc.arg(given_up_after)
       AND (d.intent_at IS NOT NULL OR d.restores_seen < (SELECT COUNT(*) FROM restores)))
GROUP BY c.id
ORDER BY c.id;

-- The number orders the looks of all processes. A next look after unreal_at is later than any
-- pause: the clock was set back.
-- name: ClaimDownloadClientLook :many
UPDATE download_clients SET next_look_at = sqlc.arg(next_at), look_number = look_number + 1
WHERE id = sqlc.arg(id) AND (next_look_at <= sqlc.arg(claimed_at) OR next_look_at > sqlc.arg(unreal_at))
RETURNING look_number;

-- The job exists, whatever Bloom believed before. read is the look that the caller read. Somebody
-- can choose Handled or Remove meanwhile, so a look writes there only what it has to change: it
-- reopens the download, it sees the pause that Bloom asked for, or a removed job is there again. A
-- look from before the pause by Bloom changes nothing.
-- name: RecordDownloadJob :execrows
UPDATE downloads
SET phase = 'following', reason = '', job_id = sqlc.arg(job_id), job_state = sqlc.arg(job_state), look = sqlc.arg(look),
    looked_at = sqlc.narg(looked_at), look_number = sqlc.arg(look_number),
    idle_ms = sqlc.arg(idle_ms), byte_at = sqlc.narg(byte_at), absent_since = NULL, is_missing = FALSE,
    ended_at = sqlc.narg(ended_at),
    handled_at = CASE WHEN CAST(sqlc.arg(reopens) AS INTEGER) = 1 THEN NULL WHEN CAST(sqlc.arg(pauses) AS INTEGER) = 1 THEN sqlc.narg(looked_at) ELSE handled_at END,
    handled_how = CASE WHEN CAST(sqlc.arg(reopens) AS INTEGER) = 1 THEN '' WHEN CAST(sqlc.arg(pauses) AS INTEGER) = 1 THEN 'paused' ELSE handled_how END,
    removal_at = CASE WHEN CAST(sqlc.arg(pauses) AS INTEGER) = 1 THEN NULL ELSE removal_at END,
    removal_until = CASE WHEN CAST(sqlc.arg(pauses) AS INTEGER) = 1 THEN NULL ELSE removal_until END,
    removal_how = CASE WHEN CAST(sqlc.arg(pauses) AS INTEGER) = 1 OR CAST(sqlc.arg(comes_back) AS INTEGER) = 1 THEN '' ELSE removal_how END,
    removed_at = CASE WHEN CAST(sqlc.arg(comes_back) AS INTEGER) = 1 THEN NULL ELSE removed_at END,
    sealed_ref = CASE WHEN CAST(sqlc.arg(keep_ref) AS INTEGER) = 1 THEN sealed_ref ELSE NULL END
WHERE client_id = sqlc.arg(client_id) AND mark = sqlc.arg(mark) AND look_number = sqlc.arg(read)
  AND (handled_how <> 'paused' OR handled_at IS NULL OR handled_at < sqlc.narg(looked_at));

-- The client is done with the job, or has it no more, or is gone itself. updated_at stays: it is
-- the time of the last answer, and this is none.
-- A failed one that was deleted with its files can still be sent once more.
-- name: HandleDownload :execrows
UPDATE downloads SET handled_at = sqlc.arg(handled_at), handled_how = CAST(sqlc.arg(handled_how) AS TEXT)
WHERE downloads.id = sqlc.arg(id) AND phase = 'following'
  AND (handled_at IS NULL OR (CAST(sqlc.arg(handled_how) AS TEXT) = 'retried' AND job_state = 'failed' AND handled_how IN ('files_deleted', 'files_trashed')))
  AND (job_state IN ('finished', 'failed', 'needs_attention') OR is_missing OR removed_at IS NOT NULL
       OR NOT EXISTS (SELECT 1 FROM download_clients AS c WHERE c.id = downloads.client_id));

-- The turn ends by itself at until_at. One that ends after unreal_at was begun while the clock was
-- ahead.
-- name: BeginDownloadRemoval :execrows
UPDATE downloads SET removal_at = sqlc.arg(begun_at), removal_until = sqlc.arg(until_at), removal_how = sqlc.arg(how)
WHERE downloads.id = sqlc.arg(id) AND phase = 'following' AND removed_at IS NULL AND NOT is_missing
  AND (removal_at IS NULL OR removal_until <= sqlc.arg(begun_at) OR removal_until > sqlc.arg(unreal_at))
  AND EXISTS (SELECT 1 FROM download_clients AS c WHERE c.id = downloads.client_id);

-- A clear answer of the client. The times are empty for what it did not do. settled_at is for what
-- leaves nothing for a person. A look can be faster than a deletion, and knows nothing about the
-- files, so this answer still counts then. removal_how keeps what happened to the files, because a
-- retry changes handled_how.
-- name: EndDownloadRemoval :exec
UPDATE downloads
SET removal_at = NULL, removal_until = NULL,
    removal_how = CASE WHEN CAST(sqlc.arg(settled_how) AS TEXT) IN ('files_deleted', 'files_trashed') THEN CAST(sqlc.arg(settled_how) AS TEXT) ELSE '' END,
    removed_at = COALESCE(sqlc.narg(removed_at), removed_at), handled_at = COALESCE(sqlc.narg(settled_at), handled_at),
    handled_how = CASE WHEN CAST(sqlc.arg(settled_how) AS TEXT) = '' THEN handled_how ELSE CAST(sqlc.arg(settled_how) AS TEXT) END
WHERE id = sqlc.arg(id) AND (removal_at = sqlc.arg(begun_at)
    OR (removal_at IS NULL AND removal_how = 'delete_files' AND removed_at >= sqlc.arg(begun_at)));

-- The answer to a removal was lost, and the job is gone. One that a look saw after the turn was
-- not removed by Bloom. removal_how stays for a deletion, because nobody knows about the files.
-- name: SettleDownloadRemovals :execrows
UPDATE downloads
SET removal_at = NULL, removal_until = NULL, removal_how = CASE WHEN removal_how = 'delete_files' THEN removal_how ELSE '' END, removed_at = sqlc.arg(at), absent_since = NULL
WHERE client_id = sqlc.arg(client_id) AND phase = 'following' AND look_number < sqlc.arg(look_number)
  AND removal_how IN ('keep_files', 'delete_files') AND removal_at < sqlc.arg(at) AND (looked_at IS NULL OR looked_at <= removal_until);

-- Every job that this look found has its number. A job counts as missing when an earlier look,
-- at missing_from or before, did not have it either. A first time in the future is from a clock
-- that was ahead.
-- name: MarkAbsentDownloads :execrows
UPDATE downloads
SET is_missing = CASE WHEN absent_since IS NOT NULL AND absent_since <= sqlc.arg(missing_from) THEN TRUE ELSE is_missing END,
    absent_since = CASE WHEN absent_since IS NULL OR absent_since > sqlc.arg(at) THEN sqlc.arg(at) ELSE absent_since END
WHERE client_id = sqlc.arg(client_id) AND phase = 'following' AND removed_at IS NULL AND look_number < sqlc.arg(look_number)
  AND (handled_how <> 'paused' OR handled_at IS NULL OR handled_at < sqlc.arg(at))
  AND (absent_since IS NULL OR absent_since > sqlc.arg(at) OR (NOT is_missing AND absent_since <= sqlc.arg(missing_from)));

-- name: GetDownloadByMark :one
SELECT d.id, d.account_id, COALESCE(a.username, '') AS account_name, d.client_id, d.client_kind, COALESCE(c.name, d.client_name) AS client_name,
       CAST(CASE WHEN c.id IS NULL THEN 1 ELSE 0 END AS INTEGER) AS client_gone, d.category, d.site_id,
       d.site_name, d.protocol, d.fingerprint, d.release_name, d.size, d.title, d.sealed_ref, d.mark,
       d.replaces, d.phase, d.reason, d.tries, d.next_try_at, d.intent_at, d.hash_one, d.hash_two,
       d.job_id, d.job_state, d.look, d.looked_at, d.look_number, d.created_at, d.updated_at,
       d.idle_ms, d.byte_at, d.absent_since, d.is_missing, COALESCE(c.stalled_after_minutes, 60) AS stalled_after_minutes,
       d.ended_at, d.handled_at, d.handled_how, d.removed_at, d.removal_at, d.removal_until, d.removal_how,
       d.seed_minutes, d.seed_percent,
       CAST(CASE WHEN EXISTS (SELECT 1 FROM blocked_releases AS b WHERE b.fingerprint = d.fingerprint
            OR (b.hash_one <> '' AND b.hash_one = d.hash_one) OR (b.hash_two <> '' AND b.hash_two = d.hash_two)) THEN 1 ELSE 0 END AS INTEGER) AS is_blocked
FROM downloads AS d LEFT JOIN download_clients AS c ON c.id = d.client_id
     LEFT JOIN accounts AS a ON a.id = d.account_id
WHERE d.client_id = sqlc.arg(client_id) AND d.mark = sqlc.arg(mark);

-- name: LastDownloadAnswer :one
SELECT updated_at FROM downloads
WHERE client_id = (SELECT d.client_id FROM downloads AS d WHERE d.id = sqlc.arg(download_id))
  AND (phase = 'following' OR (phase = 'failed' AND reason = CAST(sqlc.arg(refused_reason) AS TEXT)))
ORDER BY updated_at DESC
LIMIT 1;

-- The newest answers of a client are its accepted jobs and its clear refusals. A failure of a
-- site says nothing about the client.
-- name: ClientSends :many
WITH answers AS (
    SELECT d.client_id, d.phase,
           ROW_NUMBER() OVER (PARTITION BY d.client_id ORDER BY d.updated_at DESC, d.id DESC) AS place
    FROM downloads AS d
    WHERE d.phase = 'following' OR (d.phase = 'failed' AND d.reason = CAST(sqlc.arg(refused_reason) AS TEXT))
)
SELECT c.id, c.name,
       CAST((SELECT COUNT(*) FROM answers AS a
             WHERE a.client_id = c.id AND a.phase = 'failed' AND a.place <= CAST(sqlc.arg(in_row) AS INTEGER)) AS INTEGER) AS refused
FROM download_clients AS c
ORDER BY c.id;

-- name: UncertainDownloads :many
SELECT client_id, updated_at FROM downloads WHERE phase = 'uncertain' ORDER BY updated_at;

-- The reasons are settings of a client that works, so its connection is good. taken_at is when the
-- client last took a release.
-- name: DownloadsNotTaken :many
SELECT d.client_id, d.created_at, taken.updated_at AS taken_at
FROM downloads AS d LEFT JOIN downloads AS taken ON taken.id = (
    SELECT f.id FROM downloads AS f WHERE f.client_id = d.client_id AND f.phase = 'following'
    ORDER BY f.updated_at DESC, f.id DESC LIMIT 1)
WHERE d.phase = 'waiting' AND d.reason IN (CAST(sqlc.arg(merges) AS TEXT), CAST(sqlc.arg(category) AS TEXT))
ORDER BY d.created_at;
