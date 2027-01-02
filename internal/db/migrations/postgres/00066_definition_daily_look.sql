-- PostgreSQL migration 00066: look for a newer set of definitions once a day (spec 0007, SD-7).
-- next_look_at is when. NULL is at once for a set of the source, and an uploaded set is never
-- replaced. skipped_sha256 is the set that the operator went back from, or empty. Bloom does not
-- take that one again. An older version ignores both, and does not look.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE definition_source ADD COLUMN next_look_at TIMESTAMPTZ;
ALTER TABLE definition_source ADD COLUMN skipped_sha256 TEXT COLLATE "C" NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE definition_source DROP COLUMN skipped_sha256;
ALTER TABLE definition_source DROP COLUMN next_look_at;
-- +goose StatementEnd
