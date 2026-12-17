//go:build integration

package app_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/dinailman/claimflow-go/internal/apptest"
)

// triagedCase returns a case awaiting a decision with the given recommendation. It sets
// the recommendation directly: these tests are about deciding, not about the policy.
func triagedCase(t *testing.T, app *apptest.App, recommendation string) string {
	t.Helper()
	id := app.Submit(apptest.CleanInvoice())
	app.WaitForTriage(id)
	if _, err := app.DB.Owner.Exec(t.Context(), `UPDATE cases SET recommendation = $2 WHERE id = $1`, id, recommendation); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestDecisionIsRecordedWithItsReviewer(t *testing.T) {
	app := apptest.Start(t, nil)
	session := app.LogIn("ana")
	const reason = "Agreed with the carrier by phone"
	tests := []struct {
		name, recommendation, decision, reason string
		status                                 string
		override                               bool
	}{
		{"follows approve", "approve", "approve", "", "approved", false},
		{"follows dispute", "dispute", "dispute", "", "disputed", false},
		{"follows with a reason", "approve", "approve", reason, "approved", false},
		{"overrides dispute", "dispute", "approve", reason, "approved", true},
		{"overrides approve", "approve", "dispute", reason, "disputed", true},
		{"approves after manual review", "manual_review", "approve", reason, "approved", false},
		{"disputes after manual review", "manual_review", "dispute", reason, "disputed", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := triagedCase(t, app, tt.recommendation)

			if status := app.Decide(session, id, tt.decision, tt.reason); status != http.StatusOK {
				t.Fatalf("want 200, got %d", status)
			}

			c := app.Case(id)
			if c.Status != tt.status || c.Recommendation != tt.recommendation {
				t.Errorf("want %s with the recommendation kept, got %+v", tt.status, c)
			}
			e := c.AuditHistory[len(c.AuditHistory)-1]
			if e.Kind != "decided" || e.FromStatus != "awaiting_decision" || e.ToStatus != tt.status || e.Actor != "reviewer:ana" {
				t.Errorf("unexpected event: %+v", e)
			}
			d := e.Detail
			if d["recommendation"] != tt.recommendation || d["decision"] != tt.decision ||
				d["reason"] != tt.reason || d["override"] != tt.override {
				t.Errorf("unexpected detail: %v", d)
			}
		})
	}
}

func TestDecisionWithoutARequiredReasonIsRefused(t *testing.T) {
	app := apptest.Start(t, nil)
	session := app.LogIn("ana")
	for _, tt := range []struct{ recommendation, decision string }{
		{"dispute", "approve"},
		{"approve", "dispute"},
		{"manual_review", "approve"},
		{"manual_review", "dispute"},
	} {
		id := triagedCase(t, app, tt.recommendation)
		for _, reason := range []string{"", " \n\t"} {
			wantRefusedField(t, app, session, id, tt.decision, reason, "reason")
		}
	}
}

func TestUnusableDecisionIsRefused(t *testing.T) {
	app := apptest.Start(t, nil)
	session := app.LogIn("ana")
	id := triagedCase(t, app, "approve")

	wantRefusedField(t, app, session, id, "", "", "decision")
	wantRefusedField(t, app, session, id, "manual_review", "", "decision")
	wantRefusedField(t, app, session, id, "approve", strings.Repeat("é", 2001), "reason")
	wantRefusedField(t, app, session, id, "approve", "null \x00 byte", "reason")
	if status := app.Decide(session, id, "approve", strings.Repeat("é", 2000)); status != http.StatusOK {
		t.Errorf("want the longest reason accepted, got %d", status)
	}
}

func wantRefusedField(t *testing.T, app *apptest.App, session http.Header, id, decision, reason, field string) {
	t.Helper()
	var refused struct {
		Fields map[string]string `json:"fields"`
	}
	status := app.Call("POST", "/api/cases/"+id+"/decision", session,
		map[string]string{"decision": decision, "reason": reason}, &refused)
	if status != http.StatusUnprocessableEntity || refused.Fields[field] == "" {
		t.Errorf("decision %q: want 422 naming %s, got %d %v", decision, field, status, refused.Fields)
	}
	if c := app.Case(id); c.Status != "awaiting_decision" {
		t.Errorf("want the case still undecided, got %s", c.Status)
	}
}

func TestDecidingNeedsALogin(t *testing.T) {
	app := apptest.Start(t, nil)
	id := triagedCase(t, app, "approve")

	for name, header := range map[string]http.Header{
		"no cookie":     nil,
		"made-up token": {"Cookie": {"claimflow_session=made-up"}},
	} {
		if status := app.Decide(header, id, "approve", ""); status != http.StatusUnauthorized {
			t.Errorf("%s: want 401, got %d", name, status)
		}
	}
	// Reading, which app.Case does without a session, stays open.
	if c := app.Case(id); c.Status != "awaiting_decision" {
		t.Errorf("want the case undecided, got %s", c.Status)
	}
}

func TestCaseCannotBeDecidedBeforeTriageOrTwice(t *testing.T) {
	app := apptest.Start(t, apptest.Env{"TRIAGE_WORKERS": "0"})
	session := app.LogIn("ana")
	id := app.Submit(apptest.CleanInvoice())

	if status := app.Decide(session, id, "approve", ""); status != http.StatusConflict {
		t.Errorf("before triage: want 409, got %d", status)
	}
	if c := app.Case(id); c.Status != "pending_triage" {
		t.Errorf("want the case still pending, got %s", c.Status)
	}

	apptest.StartOn(t, app.DB, nil).WaitForTriage(id)
	if status := app.Decide(session, id, "approve", ""); status != http.StatusOK {
		t.Fatalf("after triage: want 200, got %d", status)
	}
	if status := app.Decide(session, id, "dispute", "changed my mind"); status != http.StatusConflict {
		t.Errorf("already decided: want 409, got %d", status)
	}
	if c := app.Case(id); c.Status != "approved" {
		t.Errorf("want the first decision kept, got %s", c.Status)
	}
}

func TestDecidingAnUnknownCaseIsNotFound(t *testing.T) {
	app := apptest.Start(t, nil)
	session := app.LogIn("ana")
	for _, id := range []string{unknownCase, "not-a-case-id"} {
		if status := app.Decide(session, id, "approve", ""); status != http.StatusNotFound {
			t.Errorf("%s: want 404, got %d", id, status)
		}
	}
}

func TestSimultaneousDecisionsRecordOne(t *testing.T) {
	app := apptest.Start(t, nil)
	ana, ben := app.LogIn("ana"), app.LogIn("ben")

	// Repeated, because one round could pass by luck.
	for range 10 {
		id := triagedCase(t, app, "manual_review")
		var anaStatus, benStatus int
		var wg sync.WaitGroup
		wg.Go(func() { anaStatus = app.Decide(ana, id, "approve", "looks fine") })
		wg.Go(func() { benStatus = app.Decide(ben, id, "dispute", "looks wrong") })
		wg.Wait()

		wantStatus, wantActor := "approved", "reviewer:ana"
		if benStatus == http.StatusOK {
			wantStatus, wantActor = "disputed", "reviewer:ben"
		}
		if min(anaStatus, benStatus) != http.StatusOK || max(anaStatus, benStatus) != http.StatusConflict {
			t.Fatalf("want one 200 and one 409, got %d and %d", anaStatus, benStatus)
		}
		c := app.Case(id)
		var decisions []apptest.AuditEvent
		for _, e := range c.AuditHistory {
			if e.Kind == "decided" {
				decisions = append(decisions, e)
			}
		}
		if len(decisions) != 1 || decisions[0].Actor != wantActor || c.Status != wantStatus {
			t.Fatalf("want one decision by %s, got %s and %+v", wantActor, c.Status, decisions)
		}
	}
}
