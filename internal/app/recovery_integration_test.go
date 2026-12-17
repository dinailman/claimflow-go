//go:build integration

package app_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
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

// failApprovals makes saving an approval fail the first n times, for any process. It
// breaks the database rather than the service, so the real worker code handles the error.
func failApprovals(t *testing.T, db testdb.DB, n int) {
	t.Helper()
	_, err := db.Owner.Exec(context.Background(), fmt.Sprintf(`
		CREATE SEQUENCE approvals; -- keeps counting when the transaction rolls back
		CREATE FUNCTION fail_approval() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER AS $$
		BEGIN
			IF nextval('public.approvals') <= %d THEN RAISE EXCEPTION 'test failure'; END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER fail_approval BEFORE UPDATE ON cases
			FOR EACH ROW WHEN (NEW.recommendation = 'approve') EXECUTE FUNCTION fail_approval()`, n))
	if err != nil {
		t.Fatal(err)
	}
}

func TestFailedTriageIsRetriedWithIncreasingDelays(t *testing.T) {
	db, id := waitingCase(t)
	failApprovals(t, db, 3)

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
	app := apptest.Start(t, apptest.Env{"TRIAGE_WORKERS": "8", "TRIAGE_RETRY_DELAY": "2s"})
	failApprovals(t, app.DB, 8)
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

func TestCaseThatKeepsFailingGoesToManualReview(t *testing.T) {
	app := apptest.Start(t, apptest.Env{"TRIAGE_RETRY_DELAY": "10ms", "TRIAGE_MAX_ATTEMPTS": "3"})
	failApprovals(t, app.DB, 1000)

	c := app.WaitForTriage(app.Submit(apptest.CleanInvoice()))

	wantGivenUp(t, c, "attempt 3 of 3")
}

// The process never reports these failures, because it dies first.
func TestCaseThatKeepsCrashingTheServiceGoesToManualReview(t *testing.T) {
	db, id := waitingCase(t)
	for range 3 {
		claimAndCrash(t, db, time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}

	c := apptest.StartOn(t, db, apptest.Env{"TRIAGE_MAX_ATTEMPTS": "3"}).WaitForTriage(id)

	wantGivenUp(t, c, "attempt 3 of 3")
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
