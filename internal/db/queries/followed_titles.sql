-- Followed titles. A subscription has one row in title_subscription_kinds for each kind that it
-- follows. Without such a row its kind is not known, which reads as ''.

-- name: CountTitleSubscriptions :one
SELECT COUNT(*) FROM title_availability_subscriptions AS subscription
LEFT JOIN title_subscription_kinds AS followed
  ON followed.account_id = subscription.account_id AND followed.provider = subscription.provider
 AND followed.provider_id = subscription.provider_id
WHERE subscription.account_id = sqlc.arg(account_id);

-- name: GetTitleSubscriptionKinds :many
SELECT subscription.created_at, CAST(COALESCE(followed.kind, '') AS TEXT) AS kind
FROM title_availability_subscriptions AS subscription
LEFT JOIN title_subscription_kinds AS followed
  ON followed.account_id = subscription.account_id AND followed.provider = subscription.provider
 AND followed.provider_id = subscription.provider_id
WHERE subscription.account_id = sqlc.arg(account_id) AND subscription.provider = sqlc.arg(provider)
  AND subscription.provider_id = sqlc.arg(provider_id);

-- name: CreateTitleSubscription :exec
INSERT INTO title_availability_subscriptions (account_id, provider, provider_id, created_at)
VALUES (sqlc.arg(account_id), sqlc.arg(provider), sqlc.arg(provider_id), sqlc.arg(created_at))
ON CONFLICT DO NOTHING;

-- name: DeleteTitleSubscription :exec
DELETE FROM title_availability_subscriptions
WHERE account_id = sqlc.arg(account_id) AND provider = sqlc.arg(provider) AND provider_id = sqlc.arg(provider_id);

-- name: AddTitleSubscriptionKind :exec
INSERT INTO title_subscription_kinds (account_id, provider, provider_id, kind, created_at)
VALUES (sqlc.arg(account_id), sqlc.arg(provider), sqlc.arg(provider_id), sqlc.arg(kind), sqlc.arg(created_at))
ON CONFLICT DO NOTHING;

-- name: DeleteTitleSubscriptionKind :exec
DELETE FROM title_subscription_kinds
WHERE account_id = sqlc.arg(account_id) AND provider = sqlc.arg(provider)
  AND provider_id = sqlc.arg(provider_id) AND kind = sqlc.arg(kind);

-- name: SaveFollowedTitleDetails :exec
UPDATE title_subscription_kinds
SET title = sqlc.arg(title), release_year = sqlc.arg(release_year), poster_path = sqlc.arg(poster_path),
    details_at = sqlc.arg(details_at)
WHERE account_id = sqlc.arg(account_id) AND provider = sqlc.arg(provider)
  AND provider_id = sqlc.arg(provider_id) AND kind = sqlc.arg(kind);
