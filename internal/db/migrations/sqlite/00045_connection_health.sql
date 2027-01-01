-- SQLite migration 00045: remember how each outside connection answers.
-- The platform owns this table. It has one row for each connection that was
-- checked, so "failed since" survives a restart and is the same for every
-- replica. A connection has no foreign key, because its kind names the table
-- that it is in. The monitor removes the rows of deleted connections.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE connection_health (
    kind          TEXT NOT NULL,
    connection_id TEXT NOT NULL,
    checked_at    TEXT NOT NULL,
    answered_at   TEXT,
    failed_since  TEXT,
    failure       TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (kind, connection_id),
    CHECK ((failure = '') = (failed_since IS NULL))
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE connection_health;
-- +goose StatementEnd
