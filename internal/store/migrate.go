// Package store owns every SQL statement the service runs.
package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/dinailman/claimflow-go/migrations"
)

// AppRole is the restricted role the service runs as. Migrations grant to it by name.
const AppRole = "claimflow_app"

// Migrate creates the restricted role, then applies pending migrations as the owner.
// appURL supplies the role's password, so there is one place to configure it.
func Migrate(ctx context.Context, ownerURL, appURL string) error {
	ownerCfg, err := pgx.ParseConfig(ownerURL)
	if err != nil {
		return fmt.Errorf("owner database URL: %w", err)
	}
	appCfg, err := pgx.ParseConfig(appURL)
	if err != nil {
		return fmt.Errorf("app database URL: %w", err)
	}
	if appCfg.User != AppRole {
		return fmt.Errorf("DATABASE_URL must use the role %s, got %q", AppRole, appCfg.User)
	}
	if appCfg.Password == "" {
		return errors.New("DATABASE_URL must include a password")
	}
	db := stdlib.OpenDB(*ownerCfg)
	defer db.Close()

	// The password goes through a bound parameter and format(%L), never string building.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("connect as owner: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	// Two deploys migrating this database must not alter the role at the same time.
	// The lock is per database: whoever migrates several databases on one server at
	// once must serialise them, as testdb does.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, AppRole); err != nil {
		return fmt.Errorf("lock app role: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `SELECT set_config('claimflow.app_password', $1, true)`, appCfg.Password); err != nil {
		return fmt.Errorf("prepare app role: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DO $$
BEGIN
    -- Created with its password in one statement: Neon refuses a role without one.
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'claimflow_app') THEN
        EXECUTE format('CREATE ROLE claimflow_app LOGIN PASSWORD %L', current_setting('claimflow.app_password'));
    ELSE
        EXECUTE format('ALTER ROLE claimflow_app LOGIN PASSWORD %L', current_setting('claimflow.app_password'));
    END IF;
END $$`); err != nil {
		return fmt.Errorf("create app role: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("create app role: %w", err)
	}

	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		return fmt.Errorf("load migrations: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// Seed loads the synthetic reference data. Running it again changes nothing.
func Seed(ctx context.Context, ownerURL string) error {
	conn, err := pgx.Connect(ctx, ownerURL)
	if err != nil {
		return fmt.Errorf("connect as owner: %w", err)
	}
	defer conn.Close(context.WithoutCancel(ctx))
	if _, err := conn.Exec(ctx, migrations.Seed); err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	return nil
}
