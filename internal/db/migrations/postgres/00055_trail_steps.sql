-- PostgreSQL migration 00055: remember the steps of each request.
-- The platform owns this table. notification_events has most of these steps too, but
-- only for 30 days and without the connection. The steps go with their request, also
-- when an older binary deletes it. request_id can be NULL, so that a later version can
-- add steps of something else. A step or a failure has no CHECK, because an older
-- binary then skips what it does not know. connection_name is the name at that time.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE trail_steps (
    id TEXT PRIMARY KEY CHECK (length(id) = 36),
    request_id TEXT REFERENCES requests(id) ON DELETE CASCADE,
    step TEXT NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL,
    failure TEXT NOT NULL DEFAULT '',
    connection_kind TEXT NOT NULL DEFAULT '',
    connection_id TEXT NOT NULL DEFAULT '',
    connection_name TEXT NOT NULL DEFAULT ''
);
CREATE INDEX trail_steps_request_idx ON trail_steps (request_id, occurred_at, id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE trail_steps;
-- +goose StatementEnd
