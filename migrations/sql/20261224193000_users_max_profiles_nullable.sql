-- +goose Up
-- users.max_profiles is an override: NULL inherits the access group's limit
-- (20261013231605), and account creation stores NULL when the admin leaves it
-- unset. A Palmiterville-only backfill (20261103163000) set the column NOT NULL
-- again, so every new account failed with a not-null violation. Existing
-- values stay as they are; only the column's nullability and default change.
ALTER TABLE users
    ALTER COLUMN max_profiles DROP NOT NULL,
    ALTER COLUMN max_profiles DROP DEFAULT;

-- +goose Down
UPDATE users SET max_profiles = 5 WHERE max_profiles IS NULL;

ALTER TABLE users
    ALTER COLUMN max_profiles SET DEFAULT 5,
    ALTER COLUMN max_profiles SET NOT NULL;
