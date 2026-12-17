//go:build integration

package app_test

import (
	"context"
	"errors"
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
