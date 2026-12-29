-- +goose Up
-- A rebuffer starts a pending strike; a learned limit needs a second one after
-- a gap, so one short dip never becomes a limit. The best recent automatic
-- speed test is kept so a single low test cannot replace a good history.
ALTER TABLE playback_connections
    ADD COLUMN strike_kbps integer CHECK (strike_kbps BETWEEN 1 AND 1000000),
    ADD COLUMN strike_at timestamptz,
    ADD COLUMN probe_best_kbps integer CHECK (probe_best_kbps BETWEEN 1 AND 1000000),
    ADD COLUMN probe_best_at timestamptz;

-- +goose Down
ALTER TABLE playback_connections
    DROP COLUMN strike_kbps, DROP COLUMN strike_at,
    DROP COLUMN probe_best_kbps, DROP COLUMN probe_best_at;
