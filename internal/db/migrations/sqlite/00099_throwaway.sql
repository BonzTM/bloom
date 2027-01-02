-- Migration 00099: proves the second run of the job upgrade. Never for main.

-- +goose Up
CREATE INDEX throwaway_idx ON requests (title);

-- +goose Down
DROP INDEX throwaway_idx;
