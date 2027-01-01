-- PostgreSQL migration 00045: remember how each outside connection answers.
-- The platform owns this table. It has one row for each connection that was
-- checked, so "failed since" survives a restart and is the same for every
-- replica. A connection has no foreign key, because its kind names the table
-- that it is in. The monitor removes the rows of deleted connections.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE connection_health (
    kind          TEXT COLLATE "C" NOT NULL,
    connection_id TEXT COLLATE "C" NOT NULL,
    checked_at    TIMESTAMPTZ NOT NULL,
    answered_at   TIMESTAMPTZ,
    failed_since  TIMESTAMPTZ,
    failure       TEXT COLLATE "C" NOT NULL DEFAULT '',
    PRIMARY KEY (kind, connection_id),
    CHECK ((failure = '') = (failed_since IS NULL))
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE connection_health;
-- +goose StatementEnd
