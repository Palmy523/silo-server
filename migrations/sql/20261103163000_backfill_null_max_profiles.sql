-- +goose Up
-- NULL max_profiles makes auth user scans fail (non-nullable Go field).
-- CHECK (max_profiles >= 1) does not reject NULL in PostgreSQL.
UPDATE users
SET max_profiles = 5
WHERE max_profiles IS NULL;

ALTER TABLE users
    ALTER COLUMN max_profiles SET DEFAULT 5,
    ALTER COLUMN max_profiles SET NOT NULL;

-- +goose Down
ALTER TABLE users
    ALTER COLUMN max_profiles DROP NOT NULL,
    ALTER COLUMN max_profiles SET DEFAULT 0;
