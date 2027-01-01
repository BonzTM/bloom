-- One page of an account's followed titles, newest first. A title without a known kind has kind ''.
-- name: ListFollowedTitles :many
SELECT subscription.provider, subscription.provider_id, CAST(COALESCE(followed.kind, '') AS TEXT) AS kind,
       CAST(COALESCE(followed.created_at, subscription.created_at) AS TIMESTAMPTZ) AS followed_at,
       CAST(COALESCE(followed.title, '') AS TEXT) AS title,
       CAST(COALESCE(followed.release_year, 0) AS INTEGER) AS release_year,
       CAST(COALESCE(followed.poster_path, '') AS TEXT) AS poster_path, followed.details_at
FROM title_availability_subscriptions AS subscription
LEFT JOIN title_subscription_kinds AS followed
  ON followed.account_id = subscription.account_id AND followed.provider = subscription.provider
 AND followed.provider_id = subscription.provider_id
WHERE subscription.account_id = sqlc.arg(account_id)
  AND (COALESCE(followed.created_at, subscription.created_at) < CAST(sqlc.arg(after_followed_at) AS TIMESTAMPTZ)
    OR (COALESCE(followed.created_at, subscription.created_at) = CAST(sqlc.arg(after_followed_at) AS TIMESTAMPTZ)
      AND (subscription.provider_id > sqlc.arg(after_provider_id)
        OR (subscription.provider_id = sqlc.arg(after_provider_id)
          AND COALESCE(followed.kind, '') > CAST(sqlc.arg(after_kind) AS TEXT)))))
ORDER BY COALESCE(followed.created_at, subscription.created_at) DESC, subscription.provider_id, COALESCE(followed.kind, '')
LIMIT sqlc.arg(page_size);
