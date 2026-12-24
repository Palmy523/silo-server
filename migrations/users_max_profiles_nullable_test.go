package migrations

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestUsersMaxProfilesNullableMigrationPostgres starts from the NOT NULL
// column the Palmiterville backfill left behind, which made every account
// creation fail, and checks that an account can store NULL (inherit) after
// the migration and that the rollback restores the backfilled column.
func TestUsersMaxProfilesNullableMigrationPostgres(t *testing.T) {
	tx, schema := adminMigrationFixture(t)
	migrationExec(t, tx, `CREATE TABLE users (
		id serial PRIMARY KEY,
		max_profiles integer DEFAULT 5 NOT NULL CHECK (max_profiles >= 1)
	)`)
	migrationExec(t, tx, `INSERT INTO users (max_profiles) VALUES (5), (3)`)
	requireMigrationSQLState(t, tx, `INSERT INTO users (max_profiles) VALUES (NULL)`, "23502")

	migrationExec(t, tx, adminMigrationSQL(t, "20261224193000_users_max_profiles_nullable", schema, false))
	migrationExec(t, tx, `INSERT INTO users (max_profiles) VALUES (NULL)`)
	if got := usersMaxProfiles(t, tx); got != "5,3,null" {
		t.Fatalf("max_profiles after up = %s, want existing values kept and NULL stored", got)
	}

	migrationExec(t, tx, adminMigrationSQL(t, "20261224193000_users_max_profiles_nullable", schema, true))
	if got := usersMaxProfiles(t, tx); got != "5,3,5" {
		t.Fatalf("max_profiles after down = %s, want NULL backfilled to 5", got)
	}
	requireMigrationSQLState(t, tx, `INSERT INTO users (max_profiles) VALUES (NULL)`, "23502")
}

// TestUsersPolicyOverridesNullablePostgres guards the account policy override
// contract on a fully migrated database: account creation stores NULL in each
// of these columns to inherit the access group's value, so a migration that
// makes one NOT NULL breaks every new account.
func TestUsersPolicyOverridesNullablePostgres(t *testing.T) {
	conn := migratedContentIDFamilyConn(t)
	rows, err := conn.Query(t.Context(), `SELECT column_name FROM information_schema.columns
WHERE table_schema = 'public' AND table_name = 'users' AND is_nullable = 'NO'
  AND column_name = ANY($1)
ORDER BY 1`, []string{
		"library_ids", "max_playback_quality", "max_streams", "max_transcodes",
		"max_remote_stream_bitrate_kbps", "max_local_stream_bitrate_kbps", "transcode_allowed",
		"audio_transcode_allowed", "max_profiles", "download_allowed", "download_transcode_allowed",
		"requests_allowed",
	})
	if err != nil {
		t.Fatal(err)
	}
	notNull, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(notNull) > 0 {
		t.Fatalf("users policy override columns that cannot inherit (NOT NULL): %s", strings.Join(notNull, ", "))
	}
}

func usersMaxProfiles(t *testing.T, tx pgx.Tx) string {
	t.Helper()
	var got string
	if err := tx.QueryRow(t.Context(), `SELECT string_agg(COALESCE(max_profiles::text, 'null'), ',' ORDER BY id) FROM users`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}
