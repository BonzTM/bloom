-- PostgreSQL migration 00072: jobs that a person had Bloom take out of their client.
-- removal_at is a removal without an answer, removal_until the end of its turn, and removal_how
-- what the client was asked for. removed_at says that the job is gone and its files are left.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE downloads ADD COLUMN removal_at TIMESTAMPTZ;
ALTER TABLE downloads ADD COLUMN removal_until TIMESTAMPTZ;
ALTER TABLE downloads ADD COLUMN removal_how TEXT NOT NULL DEFAULT '';
ALTER TABLE downloads ADD COLUMN removed_at TIMESTAMPTZ;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE downloads DROP COLUMN removed_at;
ALTER TABLE downloads DROP COLUMN removal_how;
ALTER TABLE downloads DROP COLUMN removal_until;
ALTER TABLE downloads DROP COLUMN removal_at;
-- +goose StatementEnd
