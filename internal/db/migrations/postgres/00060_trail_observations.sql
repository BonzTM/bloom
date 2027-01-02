-- PostgreSQL migration 00060: remember how long something in the trail went on.
-- While a title waits, Bloom sees the same at each check: no download, or a service that
-- does not answer. That is one step with a first and a last time. Steps of an older
-- binary have no last time.

-- +goose Up
ALTER TABLE trail_steps ADD COLUMN last_seen_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE trail_steps DROP COLUMN last_seen_at;
