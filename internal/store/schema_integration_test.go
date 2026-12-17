//go:build integration

package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dinailman/claimflow-go/internal/store"
	"github.com/dinailman/claimflow-go/internal/testdb"
)

const (
	checkViolation        = "23514"
	foreignKeyViolation   = "23503"
	insufficientPrivilege = "42501"
)

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != code {
		t.Fatalf("want SQLSTATE %s, got %v", code, err)
	}
}

func insertCase(t *testing.T, db *pgxpool.Pool) (id string) {
	t.Helper()
	err := db.QueryRow(context.Background(), `
		INSERT INTO cases (booking_id, carrier_id, invoice_number, invoice_cents)
		SELECT id, carrier_id, 'INV-1', 125000 FROM bookings WHERE reference = 'BK-1001'
		RETURNING id::text`).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestMigrateAndSeedAreRepeatable(t *testing.T) {
	ctx := context.Background()
	db := testdb.New(t)
	if err := store.Migrate(ctx, db.OwnerURL, db.AppURL); err != nil {
		t.Fatal(err)
	}
	if err := store.Seed(ctx, db.OwnerURL); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.App.QueryRow(ctx, `SELECT count(*) FROM bookings`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 6 {
		t.Fatalf("want 6 bookings after seeding twice, got %d", n)
	}
}

func TestAuditEventsAreAppendOnly(t *testing.T) {
	ctx := context.Background()
	db := testdb.New(t)
	id := insertCase(t, db.App)
	if _, err := db.App.Exec(ctx, `INSERT INTO audit_events (case_id, kind, actor) VALUES ($1, 'submitted', 'api')`, id); err != nil {
		t.Fatal(err)
	}
	for _, role := range []struct {
		name string
		pool *pgxpool.Pool
	}{{"app", db.App}, {"owner", db.Owner}} {
		for _, stmt := range []string{
			`UPDATE audit_events SET actor = 'someone else'`,
			`DELETE FROM audit_events`,
			`TRUNCATE audit_events`,
		} {
			t.Run(role.name+" "+stmt, func(t *testing.T) {
				_, err := role.pool.Exec(ctx, stmt)
				wantCode(t, err, insufficientPrivilege)
			})
		}
	}
	var actor string
	if err := db.App.QueryRow(ctx, `SELECT actor FROM audit_events`).Scan(&actor); err != nil || actor != "api" {
		t.Fatalf("audit row changed: actor %q, err %v", actor, err)
	}
}

func TestAppRoleCannotDeleteCasesOrChangeSchema(t *testing.T) {
	ctx := context.Background()
	db := testdb.New(t)
	for _, stmt := range []string{
		`DELETE FROM cases`,
		`CREATE TABLE sneaky (id int)`,
		`UPDATE bookings SET agreed_rate_cents = 1`,
	} {
		_, err := db.App.Exec(ctx, stmt)
		wantCode(t, err, insufficientPrivilege)
	}
}

func TestCaseCannotBeDecidedWithoutAReviewer(t *testing.T) {
	ctx := context.Background()
	db := testdb.New(t)
	id := insertCase(t, db.App)
	_, err := db.App.Exec(ctx, `UPDATE cases SET status = 'approved', recommendation = 'approve',
		recommendation_reason = 'clean' WHERE id = $1`, id)
	wantCode(t, err, checkViolation)
}

func TestDecisionReasonIsRequiredUnlessFollowingTheRecommendation(t *testing.T) {
	ctx := context.Background()
	db := testdb.New(t)
	if _, err := db.Owner.Exec(ctx, `INSERT INTO reviewers (username, password_hash) VALUES ('r', 'x')`); err != nil {
		t.Fatal(err)
	}
	reason := "Agreed with the carrier by phone"
	tests := []struct {
		name, recommendation, status string
		reason                       *string
		allowed                      bool
	}{
		{"follows approve", "approve", "approved", nil, true},
		{"follows dispute", "dispute", "disputed", nil, true},
		{"override without reason", "dispute", "approved", nil, false},
		{"override with reason", "dispute", "approved", &reason, true},
		{"manual review without reason", "manual_review", "approved", nil, false},
		{"manual review with reason", "manual_review", "disputed", &reason, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := insertCase(t, db.App)
			_, err := db.App.Exec(ctx, `
				UPDATE cases SET status = $2, recommendation = $3, recommendation_reason = 'test',
					decision_reason = $4, decided_at = now(), decided_by = (SELECT id FROM reviewers)
				WHERE id = $1`, id, tt.status, tt.recommendation, tt.reason)
			if tt.allowed {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			wantCode(t, err, checkViolation)
		})
	}
}

func TestCaseCarrierMustMatchItsBooking(t *testing.T) {
	db := testdb.New(t)
	_, err := db.App.Exec(context.Background(), `
		INSERT INTO cases (booking_id, carrier_id, invoice_number, invoice_cents)
		SELECT b.id, c.id, 'INV-1', 100 FROM bookings b, carriers c
		WHERE b.reference = 'BK-1001' AND c.code = 'SUMMIT'`)
	wantCode(t, err, foreignKeyViolation)
}
