-- Metadata, request profile, request, and quota queries shared by both engines.

-- name: GetMetadataProvider :one
SELECT kind, credential_ciphertext, key_id, created_at, updated_at
FROM metadata_providers
WHERE kind = sqlc.arg(kind);

-- name: UpsertMetadataProvider :exec
INSERT INTO metadata_providers (kind, credential_ciphertext, key_id, created_at, updated_at)
VALUES (sqlc.arg(kind), sqlc.arg(credential_ciphertext), sqlc.arg(key_id), sqlc.arg(created_at), sqlc.arg(updated_at))
ON CONFLICT (kind) DO UPDATE SET
    credential_ciphertext = excluded.credential_ciphertext,
    key_id = excluded.key_id,
    updated_at = excluded.updated_at;

-- name: DeleteMetadataProvider :execrows
DELETE FROM metadata_providers WHERE kind = sqlc.arg(kind);

-- name: CreateRequestProfile :exec
INSERT INTO request_profiles (
    id, name, accepts_movies, accepts_series, download_manager_kind,
    download_manager_instance, quality_profile, root_folder, created_at, updated_at, separate_copy, anime
) VALUES (
    sqlc.arg(id), sqlc.arg(name), sqlc.arg(accepts_movies), sqlc.arg(accepts_series),
    sqlc.arg(download_manager_kind), sqlc.arg(download_manager_instance),
    sqlc.arg(quality_profile), sqlc.arg(root_folder), sqlc.arg(created_at), sqlc.arg(updated_at),
    sqlc.arg(separate_copy), sqlc.arg(anime)
);

-- name: UpdateRequestProfile :execrows
UPDATE request_profiles SET
    name = sqlc.arg(name), accepts_movies = sqlc.arg(accepts_movies),
    accepts_series = sqlc.arg(accepts_series), download_manager_kind = sqlc.arg(download_manager_kind),
    download_manager_instance = sqlc.arg(download_manager_instance), quality_profile = sqlc.arg(quality_profile),
    root_folder = sqlc.arg(root_folder), separate_copy = sqlc.arg(separate_copy),
    anime = sqlc.arg(anime),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: DeleteRequestProfile :execrows
DELETE FROM request_profiles WHERE id = sqlc.arg(id);

-- name: DeleteRequestProfileTags :exec
DELETE FROM request_profile_tags WHERE profile_id = sqlc.arg(profile_id);

-- name: CreateRequestProfileTag :exec
INSERT INTO request_profile_tags (profile_id, position, tag)
VALUES (sqlc.arg(profile_id), sqlc.arg(position), sqlc.arg(tag));

-- name: GetRequestProfile :one
SELECT id, name, accepts_movies, accepts_series, download_manager_kind,
       download_manager_instance, quality_profile, root_folder, created_at, updated_at, separate_copy, anime
FROM request_profiles WHERE id = sqlc.arg(id);

-- name: ListRequestProfiles :many
SELECT id, name, accepts_movies, accepts_series, download_manager_kind,
       download_manager_instance, quality_profile, root_folder, created_at, updated_at, separate_copy, anime
FROM request_profiles
WHERE name > sqlc.arg(after_name)
ORDER BY name, id
LIMIT sqlc.arg(page_size);

-- name: ListRequestProfileTags :many
SELECT tag FROM request_profile_tags WHERE profile_id = sqlc.arg(profile_id) ORDER BY position;

-- name: CreateRequest :exec
INSERT INTO requests (
    id, kind, provider, provider_id, title, release_year, poster_path,
    requester_account_id, profile_id, status, decision_reason,
    decided_by_account_id, decided_at, download_manager_item_id, failure_reason,
    created_at, updated_at
) VALUES (
    sqlc.arg(id), sqlc.arg(kind), sqlc.arg(provider), sqlc.arg(provider_id),
    sqlc.arg(title), sqlc.arg(release_year), sqlc.arg(poster_path),
    sqlc.arg(requester_account_id), sqlc.arg(profile_id), sqlc.arg(status),
    sqlc.arg(decision_reason), sqlc.narg(decided_by_account_id),
    sqlc.narg(decided_at), sqlc.arg(download_manager_item_id), sqlc.arg(failure_reason),
    sqlc.arg(created_at), sqlc.arg(updated_at)
);

-- name: CreateRequestSeason :exec
INSERT INTO request_seasons (request_id, season_number, status)
VALUES (sqlc.arg(request_id), sqlc.arg(season_number), sqlc.arg(status));

-- name: CountActiveRequestMovie :one
SELECT COUNT(*)
FROM requests
WHERE kind = 'movie'
  AND provider = sqlc.arg(provider)
  AND provider_id = sqlc.arg(provider_id)
  AND profile_id = sqlc.arg(profile_id)
  AND status IN ('pending', 'approved', 'processing');

-- name: CountActiveRequestSeason :one
SELECT COUNT(*)
FROM request_seasons
JOIN requests ON requests.id = request_seasons.request_id
WHERE requests.kind = 'series'
  AND requests.provider = sqlc.arg(provider)
  AND requests.provider_id = sqlc.arg(provider_id)
  AND requests.profile_id = sqlc.arg(profile_id)
  AND requests.status IN ('pending', 'approved', 'processing')
  AND request_seasons.season_number = sqlc.arg(season_number);

-- name: GetRequest :one
SELECT id, kind, provider, provider_id, title, release_year, poster_path,
       requester_account_id, profile_id, status, decision_reason, decided_by_account_id,
       decided_at, created_at, updated_at, download_manager_item_id, failure_reason,
       download_manager_id, dispatch_quality_profile, dispatch_root_folder, dispatch_tags,
       dispatch_lease_expires_at, dispatch_lease_token, last_availability_check_at, cancelled_at, dispatch_anime
FROM requests WHERE id = sqlc.arg(id);

-- name: ListRequests :many
SELECT id, kind, provider, provider_id, title, release_year, poster_path,
       requester_account_id, profile_id, status, decision_reason, decided_by_account_id,
       decided_at, created_at, updated_at, download_manager_item_id, failure_reason,
       download_manager_id, dispatch_quality_profile, dispatch_root_folder, dispatch_tags,
       dispatch_lease_expires_at, dispatch_lease_token, last_availability_check_at, cancelled_at, dispatch_anime
FROM requests
WHERE (CAST(sqlc.arg(has_requester) AS INTEGER) = 0 OR requester_account_id = sqlc.arg(requester_id))
  AND (CAST(sqlc.arg(has_status) AS INTEGER) = 0
       OR (status = sqlc.arg(status_filter)
           AND ((CAST(sqlc.arg(cancelled) AS INTEGER) = 0 AND cancelled_at IS NULL)
             OR (CAST(sqlc.arg(cancelled) AS INTEGER) = 1 AND cancelled_at IS NOT NULL))))
  AND (CAST(sqlc.arg(has_kind) AS INTEGER) = 0 OR kind = sqlc.arg(kind_filter))
  AND (CAST(sqlc.arg(has_title) AS INTEGER) = 0
       OR (provider = sqlc.arg(title_provider) AND provider_id = sqlc.arg(title_provider_id)))
  AND (CAST(sqlc.arg(has_cursor) AS INTEGER) = 0
       OR created_at < sqlc.arg(after_created_at)
       OR (created_at = sqlc.arg(after_created_at) AND id < sqlc.arg(after_id)))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size);

-- name: ListRequestsOldest :many
SELECT id, kind, provider, provider_id, title, release_year, poster_path,
       requester_account_id, profile_id, status, decision_reason, decided_by_account_id,
       decided_at, created_at, updated_at, download_manager_item_id, failure_reason,
       download_manager_id, dispatch_quality_profile, dispatch_root_folder, dispatch_tags,
       dispatch_lease_expires_at, dispatch_lease_token, last_availability_check_at, cancelled_at, dispatch_anime
FROM requests
WHERE (CAST(sqlc.arg(has_requester) AS INTEGER) = 0 OR requester_account_id = sqlc.arg(requester_id))
  AND (CAST(sqlc.arg(has_status) AS INTEGER) = 0
       OR (status = sqlc.arg(status_filter)
           AND ((CAST(sqlc.arg(cancelled) AS INTEGER) = 0 AND cancelled_at IS NULL)
             OR (CAST(sqlc.arg(cancelled) AS INTEGER) = 1 AND cancelled_at IS NOT NULL))))
  AND (CAST(sqlc.arg(has_kind) AS INTEGER) = 0 OR kind = sqlc.arg(kind_filter))
  AND (CAST(sqlc.arg(has_title) AS INTEGER) = 0
       OR (provider = sqlc.arg(title_provider) AND provider_id = sqlc.arg(title_provider_id)))
  AND (CAST(sqlc.arg(has_cursor) AS INTEGER) = 0
       OR created_at > sqlc.arg(after_created_at)
       OR (created_at = sqlc.arg(after_created_at) AND id > sqlc.arg(after_id)))
ORDER BY created_at, id
LIMIT sqlc.arg(page_size);

-- name: ListRequestSeasons :many
SELECT season_number, status FROM request_seasons WHERE request_id = sqlc.arg(request_id) ORDER BY season_number;

-- A worker passes the time of the dispatch that it checked. A processing request keeps that time in
-- updated_at, so the result of an older dispatch changes nothing.
-- name: TransitionRequest :execrows
UPDATE requests SET
    status = sqlc.arg(to_status),
    decision_reason = CASE WHEN status IN ('pending', 'failed') THEN sqlc.arg(decision_reason) ELSE decision_reason END,
    decided_by_account_id = CASE WHEN status IN ('pending', 'failed') THEN sqlc.arg(decided_by_account_id) ELSE decided_by_account_id END,
    decided_at = CASE WHEN status IN ('pending', 'failed') THEN sqlc.arg(decided_at) ELSE decided_at END,
    failure_reason = CASE WHEN status IN ('approved', 'processing') THEN sqlc.arg(decision_reason) ELSE '' END,
    download_manager_id = CASE WHEN status = 'failed' THEN '' ELSE download_manager_id END,
    download_manager_item_id = CASE WHEN status = 'failed' THEN '' ELSE download_manager_item_id END,
    dispatch_quality_profile = CASE WHEN status = 'failed' THEN '' ELSE dispatch_quality_profile END,
    dispatch_root_folder = CASE WHEN status = 'failed' THEN '' ELSE dispatch_root_folder END,
    dispatch_tags = CASE WHEN status = 'failed' THEN '[]' ELSE dispatch_tags END,
    dispatch_anime = CASE WHEN status = 'failed' THEN FALSE ELSE dispatch_anime END,
    dispatch_lease_token = CASE WHEN status IN ('approved', 'failed') THEN '' ELSE dispatch_lease_token END,
    dispatch_lease_expires_at = CASE WHEN status IN ('approved', 'failed') THEN NULL ELSE dispatch_lease_expires_at END,
    last_availability_check_at = CASE WHEN status = 'failed' THEN NULL ELSE last_availability_check_at END,
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND status = sqlc.arg(from_status)
  AND updated_at = COALESCE(sqlc.narg(dispatched_at), updated_at);

-- name: TransitionRequestSeasons :exec
UPDATE request_seasons SET status = sqlc.arg(to_status) WHERE request_id = sqlc.arg(request_id);

-- A cancelled request keeps the stored status 'declined'; cancelled_at tells the two apart.
-- name: CancelRequest :execrows
UPDATE requests SET
    status = 'declined', cancelled_at = sqlc.arg(cancelled_at), decision_reason = '',
    decided_by_account_id = sqlc.arg(actor_account_id), decided_at = sqlc.arg(cancelled_at),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND status = 'pending';

-- An approver gives up on a request that will not arrive. Clearing the lease makes a dispatch still
-- under way fail to record itself, and the status guard makes the availability check lose or win whole.
-- name: CloseOpenRequest :execrows
UPDATE requests SET
    status = 'declined', decision_reason = sqlc.arg(decision_reason),
    decided_by_account_id = sqlc.arg(actor_account_id), decided_at = sqlc.arg(decided_at),
    dispatch_lease_token = '', dispatch_lease_expires_at = NULL, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND status IN ('approved', 'processing');

-- Which profiles already have a claim on one title: an open request, or for a profile that keeps its
-- own copy, one it delivered. A movie answers season 0.
-- name: ListTitleProfileClaims :many
SELECT DISTINCT requests.profile_id, COALESCE(request_seasons.season_number, 0) AS season_number,
       CASE WHEN requests.status = 'available' THEN 1 ELSE 0 END AS delivered
FROM requests
JOIN request_profiles ON request_profiles.id = requests.profile_id
LEFT JOIN request_seasons ON request_seasons.request_id = requests.id
WHERE requests.provider = sqlc.arg(provider) AND requests.kind = sqlc.arg(kind)
  AND requests.provider_id = sqlc.arg(provider_id)
  AND (requests.status IN ('pending', 'approved', 'processing')
       OR (requests.status = 'available' AND request_profiles.separate_copy = TRUE))
ORDER BY requests.profile_id, season_number, delivered
LIMIT 5000;

-- name: DeleteClosedRequest :execrows
DELETE FROM requests
WHERE id = sqlc.arg(id) AND status IN ('available', 'declined', 'failed');

-- Seasons a profile has already filled for one title. A movie answers season 0.
-- name: ListProfileFulfilledSeasons :many
SELECT DISTINCT COALESCE(request_seasons.season_number, 0) AS season_number
FROM requests
LEFT JOIN request_seasons ON request_seasons.request_id = requests.id
WHERE requests.provider = sqlc.arg(provider) AND requests.kind = sqlc.arg(kind)
  AND requests.provider_id = sqlc.arg(provider_id) AND requests.status = 'available'
  AND requests.profile_id = sqlc.arg(profile_id)
ORDER BY season_number
LIMIT 1000;

-- name: ListRequesters :many
SELECT accounts.id, accounts.username
FROM accounts
WHERE EXISTS (SELECT 1 FROM requests WHERE requests.requester_account_id = accounts.id)
ORDER BY accounts.username, accounts.id
LIMIT CAST(sqlc.arg(row_limit) AS BIGINT);

-- name: RecordRequestDispatch :execrows
UPDATE requests SET status = 'processing', download_manager_item_id = sqlc.arg(manager_item_id),
    failure_reason = '', dispatch_lease_token = '', dispatch_lease_expires_at = NULL,
    last_availability_check_at = NULL, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND status = 'approved'
  AND download_manager_id <> ''
  AND dispatch_lease_token = sqlc.arg(dispatch_lease_token)
  AND dispatch_lease_expires_at > sqlc.arg(updated_at)
  AND (download_manager_item_id = '' OR download_manager_item_id = sqlc.arg(manager_item_id));

-- name: ClaimRequestDispatch :execrows
UPDATE requests SET
    download_manager_id = sqlc.arg(download_manager_id),
    dispatch_quality_profile = sqlc.arg(dispatch_quality_profile),
    dispatch_root_folder = sqlc.arg(dispatch_root_folder),
    dispatch_tags = sqlc.arg(dispatch_tags),
    dispatch_anime = sqlc.arg(dispatch_anime),
    dispatch_lease_token = sqlc.arg(dispatch_lease_token),
    dispatch_lease_expires_at = sqlc.arg(dispatch_lease_expires_at),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND status = 'approved'
  AND (dispatch_lease_token = '' OR dispatch_lease_expires_at <= sqlc.arg(updated_at))
  AND updated_at = COALESCE(sqlc.narg(read_updated_at), updated_at);

-- name: FailRequestDispatch :execrows
UPDATE requests SET
    status = 'failed', failure_reason = sqlc.arg(failure_reason),
    download_manager_id = '', download_manager_item_id = '',
    dispatch_quality_profile = '', dispatch_root_folder = '', dispatch_tags = '[]', dispatch_anime = FALSE,
    dispatch_lease_token = '', dispatch_lease_expires_at = NULL,
    last_availability_check_at = NULL, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND status = 'approved'
  AND dispatch_lease_token = sqlc.arg(dispatch_lease_token)
  AND dispatch_lease_expires_at > sqlc.arg(updated_at);

-- name: StampRequestAvailabilityCheck :execrows
UPDATE requests SET last_availability_check_at = sqlc.arg(checked_at)
WHERE id = sqlc.arg(id) AND status = 'processing';

-- name: CountRequestedMoviesSince :one
SELECT COUNT(*) FROM requests
WHERE requester_account_id = sqlc.arg(account_id)
  AND kind = 'movie' AND status <> 'declined' AND created_at >= sqlc.arg(since_time);

-- name: CountRequestedSeasonsSince :one
SELECT COUNT(*) FROM request_seasons
JOIN requests ON requests.id = request_seasons.request_id
WHERE requests.requester_account_id = sqlc.arg(account_id)
  AND requests.status <> 'declined' AND requests.created_at >= sqlc.arg(since_time);

-- name: GetRoleRequestQuota :one
SELECT role_id, movie_limit, movie_period_seconds, season_limit, season_period_seconds
FROM role_request_quotas WHERE role_id = sqlc.arg(role_id);

-- name: ListRoleRequestQuotasForAccount :many
SELECT q.role_id, q.movie_limit, q.movie_period_seconds, q.season_limit, q.season_period_seconds
FROM role_request_quotas q
JOIN account_roles ar ON ar.role_id = q.role_id
WHERE ar.account_id = sqlc.arg(account_id)
ORDER BY q.role_id;

-- name: UpsertRoleRequestQuota :exec
INSERT INTO role_request_quotas (role_id, movie_limit, movie_period_seconds, season_limit, season_period_seconds)
VALUES (sqlc.arg(role_id), sqlc.arg(movie_limit), sqlc.arg(movie_period_seconds), sqlc.arg(season_limit), sqlc.arg(season_period_seconds))
ON CONFLICT (role_id) DO UPDATE SET
    movie_limit = excluded.movie_limit, movie_period_seconds = excluded.movie_period_seconds,
    season_limit = excluded.season_limit, season_period_seconds = excluded.season_period_seconds;

-- name: DeleteRoleRequestQuota :execrows
DELETE FROM role_request_quotas WHERE role_id = sqlc.arg(role_id);

-- name: GetAccountRequestQuota :one
SELECT account_id, movie_limit, movie_period_seconds, season_limit, season_period_seconds
FROM account_request_quotas WHERE account_id = sqlc.arg(account_id);

-- name: UpsertAccountRequestQuota :exec
INSERT INTO account_request_quotas (account_id, movie_limit, movie_period_seconds, season_limit, season_period_seconds)
VALUES (sqlc.arg(account_id), sqlc.arg(movie_limit), sqlc.arg(movie_period_seconds), sqlc.arg(season_limit), sqlc.arg(season_period_seconds))
ON CONFLICT (account_id) DO UPDATE SET
    movie_limit = excluded.movie_limit, movie_period_seconds = excluded.movie_period_seconds,
    season_limit = excluded.season_limit, season_period_seconds = excluded.season_period_seconds;

-- name: DeleteAccountRequestQuota :execrows
DELETE FROM account_request_quotas WHERE account_id = sqlc.arg(account_id);
