//go:build integration

package app_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dinailman/claimflow-go/internal/apptest"
	"github.com/dinailman/claimflow-go/internal/store"
	"github.com/dinailman/claimflow-go/internal/testdb"
	"github.com/dinailman/claimflow-go/internal/triage"
)

// waitingCase leaves one untriaged case behind in a stopped service.
func waitingCase(t *testing.T) (db testdb.DB, id string) {
	t.Helper()
	app := apptest.Start(t, apptest.Env{"TRIAGE_WORKERS": "0"})
	id = app.Submit(apptest.CleanInvoice())
	app.Stop()
	return app.DB, id
}

// claimAndCrash takes a job the way a worker does and never finishes it.
func claimAndCrash(t *testing.T, db testdb.DB, lease time.Duration) store.Job {
	t.Helper()
	job, ok, err := store.New(db.App).ClaimJob(context.Background(), lease)
	if err != nil || !ok {
		t.Fatalf("want a job to claim, got %v, %v", ok, err)
	}
	return job
}

// triageTime is how long triage took, from the first claim to the saved result. It also
// checks that the history holds one start and one result, however many attempts it took.
func triageTime(t *testing.T, c apptest.Case) time.Duration {
	t.Helper()
	h := c.AuditHistory
	if len(h) != 3 || h[0].Kind != "submitted" || h[1].Kind != "triage_started" || h[2].Kind != "triage_completed" {
		t.Fatalf("want submitted, started and completed once each, got %+v", h)
	}
	if h[1].FromStatus != "pending_triage" || h[2].FromStatus != "triaging" || h[2].ToStatus != "awaiting_decision" {
		t.Errorf("unexpected status changes: %+v", h)
	}
	return h[2].OccurredAt.Sub(h[1].OccurredAt)
}

func TestExpiredLeaseIsPickedUpAndTheOldWorkerRejected(t *testing.T) {
	const lease = time.Second
	db, id := waitingCase(t)
	lost := claimAndCrash(t, db, lease)

	// Nothing is submitted here, so only the expiring lease can wake the new process.
	c := apptest.StartOn(t, db, nil).WaitForTriage(id)

	if c.Recommendation != "approve" {
		t.Errorf("want approve, got %+v", c)
	}
	if took := triageTime(t, c); took < lease || took > lease+5*time.Second {
		t.Errorf("want the job taken over just after its %v lease, took %v", lease, took)
	}

	late := triage.Result{Recommendation: triage.ManualReview, Reason: "late result"}
	if err := store.New(db.App).SaveTriage(context.Background(), lost, late); !errors.Is(err, store.ErrLeaseLost) {
		t.Errorf("want ErrLeaseLost for the old worker, got %v", err)
	}
	after := apptest.StartOn(t, db, nil).Case(id)
	triageTime(t, after)
	if after.RecommendationReason != c.RecommendationReason {
		t.Errorf("the old worker changed the result to %q", after.RecommendationReason)
	}
}

// failResults makes saving a result fail the first n times, for any process. Giving up
// still works, because manual review is let through. It breaks the database rather than the
// service, so the real worker code handles the error.
func failResults(t *testing.T, db testdb.DB, n int) {
	t.Helper()
	_, err := db.Owner.Exec(context.Background(), fmt.Sprintf(`
		CREATE SEQUENCE results; -- keeps counting when the transaction rolls back
		CREATE FUNCTION fail_result() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER AS $$
		BEGIN
			IF nextval('public.results') <= %d THEN RAISE EXCEPTION 'test failure'; END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER fail_result BEFORE UPDATE ON cases
			FOR EACH ROW WHEN (NEW.recommendation <> 'manual_review') EXECUTE FUNCTION fail_result()`, n))
	if err != nil {
		t.Fatal(err)
	}
}

func TestFailedTriageIsRetriedWithIncreasingDelays(t *testing.T) {
	db, id := waitingCase(t)
	failResults(t, db, 3)

	c := apptest.StartOn(t, db, apptest.Env{"TRIAGE_RETRY_DELAY": "400ms"}).WaitForTriage(id)

	if c.Recommendation != "approve" {
		t.Errorf("want approve once saving works again, got %+v", c)
	}
	// Three equal delays of at most 400ms would take 1.2s. Doubling takes at least 1.4s.
	if took := triageTime(t, c); took < 1400*time.Millisecond {
		t.Errorf("want each delay longer than the last, took only %v in total", took)
	}
}

func TestJobsThatFailTogetherAreNotRetriedTogether(t *testing.T) {
	// Long enough that a jump of the wall clock, which makes waiting jobs due at once, cannot
	// hide the spread.
	app := apptest.Start(t, apptest.Env{"TRIAGE_WORKERS": "8", "TRIAGE_RETRY_DELAY": "4s"})
	failResults(t, app.DB, 8)
	ids := make([]string, 8)
	for i := range ids {
		ids[i] = app.Submit(apptest.CleanInvoice())
	}

	var shortest, longest time.Duration
	for i, id := range ids {
		took := triageTime(t, app.WaitForTriage(id))
		if i == 0 || took < shortest {
			shortest = took
		}
		longest = max(longest, took)
	}

	if longest-shortest < 100*time.Millisecond {
		t.Errorf("want randomised delays, got all between %v and %v", shortest, longest)
	}
}

func TestCaseThatKeepsFailingGoesToManualReviewWithItsFlags(t *testing.T) {
	app := apptest.Start(t, apptest.Env{"TRIAGE_RETRY_DELAY": "10ms", "TRIAGE_MAX_ATTEMPTS": "3"})
	failResults(t, app.DB, 1000)
	overcharged := apptest.CleanInvoice()
	overcharged.InvoiceCents *= 2

	c := app.WaitForTriage(app.Submit(overcharged))

	wantGivenUp(t, c, "attempt 3 of 3")
	if !c.RulesChecked || len(c.RuleFlags) != 1 || c.RuleFlags[0].Kind != "overcharge" {
		t.Errorf("want the overcharge still shown to the reviewer, got %+v", c.RuleFlags)
	}
}

// Nothing may stop a case from reaching the reviewer, not even flags that cannot be saved.
func TestCaseWhoseFlagsCannotBeSavedStillGoesToManualReview(t *testing.T) {
	app := apptest.Start(t, apptest.Env{"TRIAGE_LEASE": "1s", "TRIAGE_RETRY_DELAY": "10ms", "TRIAGE_MAX_ATTEMPTS": "2"})
	if _, err := app.DB.Owner.Exec(context.Background(), `REVOKE INSERT ON rule_flags FROM claimflow_app`); err != nil {
		t.Fatal(err)
	}
	overcharged := apptest.CleanInvoice()
	overcharged.InvoiceCents *= 2

	c := app.WaitForTriage(app.Submit(overcharged))

	wantGivenUp(t, c, "rule checks are missing")
	if c.RulesChecked {
		t.Error("want the case to say that the rules were not checked")
	}
	p := browse(t, app, "/cases/"+c.ID, nil, nil)
	p.mustContain(t, "The rule checks did not run")
	p.mustNotContain(t, "No rule flags")
}

// The process never reports these failures, because it dies first.
func TestCaseThatKeepsCrashingTheServiceGoesToManualReviewWithItsFlags(t *testing.T) {
	waiting := apptest.Start(t, apptest.Env{"TRIAGE_WORKERS": "0"})
	invoice := apptest.CleanInvoice()
	invoice.InvoiceCents *= 2
	invoice.ExceptionReport = "Two pallets arrived crushed."
	id := waiting.Submit(invoice)
	waiting.Stop()
	for range 3 {
		claimAndCrash(t, waiting.DB, time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}

	c := apptest.StartOn(t, waiting.DB, apptest.Env{"TRIAGE_MAX_ATTEMPTS": "3"}).WaitForTriage(id)

	wantGivenUp(t, c, "attempt 3 of 3")
	if len(c.RuleFlags) != 1 || c.RuleFlags[0].Kind != "overcharge" {
		t.Errorf("want the overcharge still shown to the reviewer, got %+v", c.RuleFlags)
	}
	if c.Extraction == nil || !strings.Contains(c.Extraction.FailureReason, "Automatic triage failed") {
		t.Errorf("want the report shown as unread because triage failed, got %+v", c.Extraction)
	}
}

// The owner decided that an exact duplicate is disputed whatever else is known. Failing to
// triage the case does not make its invoice number any less of a repeat.
func TestDuplicateThatCannotBeTriagedIsStillDisputed(t *testing.T) {
	waiting := apptest.Start(t, apptest.Env{"TRIAGE_WORKERS": "0"})
	invoice := apptest.CleanInvoice()
	original := waiting.Submit(invoice)
	invoice.ExceptionReport = "Two pallets arrived crushed."
	duplicate := waiting.Submit(invoice)
	waiting.Stop()
	for range 3 {
		claimAndCrash(t, waiting.DB, time.Second) // holds the original, so the next claim is the duplicate
		claimAndCrash(t, waiting.DB, time.Second)
		time.Sleep(1100 * time.Millisecond)
	}

	app := apptest.StartOn(t, waiting.DB, apptest.Env{"TRIAGE_MAX_ATTEMPTS": "3"})

	c := app.WaitForTriage(duplicate)
	if c.Recommendation != "dispute" || !strings.Contains(c.RecommendationReason, "same number") ||
		!strings.Contains(c.RecommendationReason, "attempt 3 of 3") {
		t.Errorf("want a dispute that also admits the failure, got %s because %q", c.Recommendation, c.RecommendationReason)
	}
	if len(c.RuleFlags) != 1 || c.RuleFlags[0].Kind != "exact_duplicate" {
		t.Errorf("want the duplicate flag, got %+v", c.RuleFlags)
	}
	// The original is clean, but nobody may be told to approve a case that was not triaged.
	wantGivenUp(t, app.WaitForTriage(original), "attempt 3 of 3")
}

func wantGivenUp(t *testing.T, c apptest.Case, reason string) {
	t.Helper()
	triageTime(t, c)
	if c.Status != "awaiting_decision" || c.Recommendation != "manual_review" || !strings.Contains(c.RecommendationReason, reason) {
		t.Errorf("want manual review because of %q, got %+v", reason, c)
	}
	if d := c.AuditHistory[2].Detail; d["recommendation"] != "manual_review" || d["reason"] != c.RecommendationReason {
		t.Errorf("want the reason in the history, got %v", d)
	}
}

// holdResults makes saving any result but manual review hang until release is called.
func holdResults(t *testing.T, db testdb.DB) (release func()) {
	t.Helper()
	ctx := context.Background()
	_, err := db.Owner.Exec(ctx, `
		CREATE FUNCTION hold_result() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			PERFORM pg_advisory_xact_lock_shared(1);
			RETURN NEW;
		END $$;
		CREATE TRIGGER hold_result BEFORE UPDATE ON cases
			FOR EACH ROW WHEN (NEW.recommendation <> 'manual_review') EXECUTE FUNCTION hold_result()`)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1)`); err != nil {
		t.Fatal(err)
	}
	release = sync.OnceFunc(func() {
		if err := tx.Rollback(ctx); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(release)
	return release
}

func waitForStatus(t *testing.T, app *apptest.App, id, status string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); app.Case(id).Status != status; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("case %s never became %s", id, status)
		}
	}
}

func TestTriageThatHangsIsCutOffWithinItsLease(t *testing.T) {
	// Work stops after three quarters of the lease, which leaves a second to record the
	// outcome. The time is taken on this test's monotonic clock: the audit times come from
	// the database's wall clock, which in a Docker VM can jump by seconds.
	const lease = 4 * time.Second
	app := apptest.Start(t, apptest.Env{"TRIAGE_LEASE": lease.String(), "TRIAGE_MAX_ATTEMPTS": "1"})
	holdResults(t, app.DB)

	started := time.Now()
	c := app.WaitForTriage(app.Submit(apptest.CleanInvoice()))
	took := time.Since(started)

	wantGivenUp(t, c, "attempt 1 of 1")
	triageTime(t, c) // checks one start and one result
	if took > lease {
		t.Errorf("want the outcome recorded before the lease ended, took %v", took)
	}
}

func TestShutdownFinishesCurrentTriageButClaimsNoMore(t *testing.T) {
	app := apptest.Start(t, apptest.Env{"TRIAGE_WORKERS": "1"})
	release := holdResults(t, app.DB)
	current := app.Submit(apptest.CleanInvoice())
	waiting := app.Submit(apptest.CleanInvoice())
	waitForStatus(t, app, current, "triaging")

	stopped := make(chan struct{})
	go func() { app.Stop(); close(stopped) }()
	// The service has seen the shutdown once it refuses connections.
	for {
		conn, err := net.Dial("tcp", strings.TrimPrefix(app.URL, "http://"))
		if err != nil {
			break
		}
		conn.Close()
		time.Sleep(10 * time.Millisecond)
	}
	release()
	<-stopped

	reader := apptest.StartOn(t, app.DB, apptest.Env{"TRIAGE_WORKERS": "0"})
	if c := reader.Case(current); c.Status != "awaiting_decision" {
		t.Errorf("want the current case finished, got %+v", c)
	}
	if c := reader.Case(waiting); c.Status != "pending_triage" {
		t.Errorf("want the waiting case left alone, got %+v", c)
	}
}

func TestShutdownReleasesTriageThatDoesNotFinishInTime(t *testing.T) {
	// One attempt only: being interrupted by a deploy must not use it up.
	env := apptest.Env{"SHUTDOWN_TIMEOUT": "2s", "TRIAGE_MAX_ATTEMPTS": "1"}
	app := apptest.Start(t, env)
	release := holdResults(t, app.DB)
	id := app.Submit(apptest.CleanInvoice())
	waitForStatus(t, app, id, "triaging")

	started := time.Now()
	app.Stop()
	if took := time.Since(started); took > 3*time.Second {
		t.Errorf("want shutdown within its 2s limit, took %v", took)
	}
	release()

	// The lease lasts a minute, so finishing sooner shows that it was released.
	c := apptest.StartOn(t, app.DB, env).WaitForTriage(id)
	triageTime(t, c)
	if c.Recommendation != "approve" {
		t.Errorf("want approve, got %+v", c)
	}
}

func TestIdleWorkersSendNoQueries(t *testing.T) {
	const lease = time.Second
	app := apptest.Start(t, apptest.Env{"TRIAGE_LEASE": lease.String(), "TRIAGE_RETRY_DELAY": "100ms"})
	failResults(t, app.DB, 1)
	app.WaitForTriage(app.Submit(apptest.CleanInvoice()))
	time.Sleep(500 * time.Millisecond) // let the workers see that nothing is left

	// Only the service connects as this role here; the test looks on as the owner.
	lastQuery := func() (at time.Time) {
		err := app.DB.Owner.QueryRow(context.Background(), `
			SELECT max(query_start) FROM pg_stat_activity
			WHERE datname = current_database() AND usename = 'claimflow_app'`).Scan(&at)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	before := lastQuery()
	time.Sleep(3 * lease)
	if after := lastQuery(); !after.Equal(before) {
		t.Errorf("want no queries while idle, got one %v after the previous one", after.Sub(before))
	}
}
