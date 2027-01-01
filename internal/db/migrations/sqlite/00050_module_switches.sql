-- SQLite migration 00050: remember which modules are on.
-- The platform owns this table. A module without a row is off. The change number
-- grows with each change and never goes back, so a process sees an off that was over
-- before it read the switch (ADR 0013). A row of a module that a version does not know
-- stays as it is.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE module_switches (
    name          TEXT PRIMARY KEY,
    is_on         INTEGER NOT NULL CHECK (is_on IN (0, 1)),
    change_number INTEGER NOT NULL CHECK (change_number > 0),
    changed_at    TEXT NOT NULL
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE module_switches;
-- +goose StatementEnd
