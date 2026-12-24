package auth

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Silo-Server/silo-server/internal/models"
)

// TestUserRepositoryCreateInheritsPolicyDB covers the admin "Add user" form
// leaving every policy override unset: the account is created, stores NULL in
// each override (inherit the access group), and reads back the same way.
func TestUserRepositoryCreateInheritsPolicyDB(t *testing.T) {
	dsn := os.Getenv("SILO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SILO_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(pool.Close)
	name := fmt.Sprintf("create-inherit-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE username = $1`, name)
	})

	user, err := NewUserRepository(pool).Create(ctx, models.CreateUserInput{
		Email:    name + "@example.invalid",
		Username: name,
		Password: "correct horse battery staple",
		Role:     models.RoleUser,
	})
	if err != nil {
		t.Fatalf("Create() with no policy overrides: %v", err)
	}
	if user.MaxProfiles != nil {
		t.Fatalf("created MaxProfiles = %d, want nil (inherit)", *user.MaxProfiles)
	}
	var stored *int
	if err := pool.QueryRow(ctx, `SELECT max_profiles FROM users WHERE id = $1`, user.ID).Scan(&stored); err != nil {
		t.Fatalf("read max_profiles: %v", err)
	}
	if stored != nil {
		t.Fatalf("stored max_profiles = %d, want NULL", *stored)
	}
	got, err := NewUserRepository(pool).GetByID(ctx, user.ID)
	if err != nil {
		t.Fatalf("GetByID(): %v", err)
	}
	if got.MaxProfiles != nil {
		t.Fatalf("read MaxProfiles = %d, want nil (inherit)", *got.MaxProfiles)
	}
}
