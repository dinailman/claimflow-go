//go:build integration

// Package testdb gives each integration test its own migrated PostgreSQL database.
package testdb

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dinailman/claimflow-go/internal/store"
)

// DB holds connections for both roles. Use App unless the test is about the owner.
type DB struct {
	App, Owner       *pgxpool.Pool
	AppURL, OwnerURL string

	admin *pgx.Conn
}

// New fails rather than skips without a database: a skipped guarantee looks like a passing one.
func New(t *testing.T) DB {
	t.Helper()
	ctx := context.Background()
	ownerURL, appURL := os.Getenv("OWNER_DATABASE_URL"), os.Getenv("DATABASE_URL")
	if ownerURL == "" || appURL == "" {
		t.Fatal("OWNER_DATABASE_URL and DATABASE_URL are required; run `make test-integration`")
	}
	admin, err := pgx.Connect(ctx, ownerURL)
	if err != nil {
		t.Fatal(err)
	}
	name := "test_" + strings.ToLower(rand.Text())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
		_ = admin.Close(ctx)
	})

	db := DB{admin: admin, OwnerURL: withDatabase(t, ownerURL, name), AppURL: withDatabase(t, appURL, name)}
	db.Migrate(t)
	if err := store.Seed(ctx, db.OwnerURL); err != nil {
		t.Fatal(err)
	}
	db.App, db.Owner = pool(t, db.AppURL), pool(t, db.OwnerURL)
	return db
}

// Migrate runs one test migration at a time across every test process on this server.
// Migrate alters the cluster-wide app role, but the lock it takes only covers its own
// database, so the shared lock has to be taken where all tests meet: the admin database.
// Using Migrate's own key also keeps tests apart from a real migration of that database.
func (db DB) Migrate(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.admin.Exec(ctx, `SELECT pg_advisory_lock(hashtext($1))`, store.AppRole); err != nil {
		t.Fatal(err)
	}
	// On failure the lock is released when cleanup closes the admin connection.
	if err := store.Migrate(ctx, db.OwnerURL, db.AppURL); err != nil {
		t.Fatal(err)
	}
	if _, err := db.admin.Exec(ctx, `SELECT pg_advisory_unlock(hashtext($1))`, store.AppRole); err != nil {
		t.Fatal(err)
	}
}

func withDatabase(t *testing.T, raw, name string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

func pool(t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	p, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}
