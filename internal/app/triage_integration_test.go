//go:build integration

package app_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/dinailman/claimflow-go/internal/apptest"
)

func TestCleanInvoiceIsRecommendedForApproval(t *testing.T) {
	app := apptest.Start(t, nil)

	c := app.WaitForTriage(app.Submit(apptest.CleanInvoice()))

	if c.Status != "awaiting_decision" || c.Recommendation != "approve" || c.RecommendationReason == "" {
		t.Errorf("want an explained approve recommendation awaiting a decision, got %+v", c)
	}
	if c.InvoiceNumber != "INV-1" || c.InvoiceCents != 125000 || c.ExceptionReport != "" || c.SubmittedAt.IsZero() {
		t.Errorf("unexpected invoice: %+v", c)
	}
	b := c.Booking
	if b.Reference != "BK-1001" || b.Carrier != "Northline Freight" || b.Origin != "Chicago, IL" ||
		b.Destination != "Columbus, OH" || b.AgreedRateCents != 125000 ||
		b.PromisedDeliveryOn != "2026-11-10" || b.DeliveredOn != "2026-11-10" {
		t.Errorf("unexpected booking: %+v", b)
	}
}

func TestAuditHistoryShowsEachStatusChange(t *testing.T) {
	app := apptest.Start(t, nil)

	c := app.WaitForTriage(app.Submit(apptest.CleanInvoice()))

	want := []struct{ kind, from, to, actor string }{
		{"submitted", "", "pending_triage", "api"},
		{"triage_started", "pending_triage", "triaging", "worker"},
		{"triage_completed", "triaging", "awaiting_decision", "worker"},
	}
	if len(c.AuditHistory) != len(want) {
		t.Fatalf("want %d events, got %+v", len(want), c.AuditHistory)
	}
	for i, w := range want {
		e := c.AuditHistory[i]
		if e.Kind != w.kind || e.FromStatus != w.from || e.ToStatus != w.to || e.Actor != w.actor {
			t.Errorf("event %d: want %+v, got %+v", i, w, e)
		}
		if e.OccurredAt.IsZero() || (i > 0 && e.OccurredAt.Before(c.AuditHistory[i-1].OccurredAt)) {
			t.Errorf("event %d: time %v is missing or out of order", i, e.OccurredAt)
		}
	}
	if d := c.AuditHistory[2].Detail; d["recommendation"] != "approve" || d["reason"] != c.RecommendationReason {
		t.Errorf("want the recommendation and its reason in the history, got %v", d)
	}
}

func TestCaseWithExceptionReportIsNeverRecommendedForApproval(t *testing.T) {
	app := apptest.Start(t, nil)
	invoice := apptest.CleanInvoice()
	invoice.ExceptionReport = "Two pallets arrived crushed."

	c := app.WaitForTriage(app.Submit(invoice))

	if c.Recommendation != "manual_review" || c.ExceptionReport != invoice.ExceptionReport {
		t.Errorf("want manual review with the report shown, got %+v", c)
	}
}

func TestSubmissionIsAcknowledgedBeforeTriage(t *testing.T) {
	noWorkers := apptest.Start(t, apptest.Env{"TRIAGE_WORKERS": "0"})
	id := noWorkers.Submit(apptest.CleanInvoice())
	if c := noWorkers.Case(id); c.Status != "pending_triage" || c.Recommendation != "" {
		t.Fatalf("want a pending case without a recommendation, got %+v", c)
	}
	noWorkers.Stop()

	// The next start finds the waiting case without a new submission to wake it.
	restarted := apptest.StartOn(t, noWorkers.DB, nil)
	if c := restarted.WaitForTriage(id); c.Recommendation != "approve" {
		t.Errorf("want approve, got %+v", c)
	}
}

func TestUnknownBookingIsRefused(t *testing.T) {
	app := apptest.Start(t, nil)
	invoice := apptest.CleanInvoice()
	invoice.BookingReference = "BK-9999"

	var refused struct {
		Error  string            `json:"error"`
		Fields map[string]string `json:"fields"`
	}
	status := app.Call("POST", "/api/cases", nil, invoice, &refused)

	if status != http.StatusUnprocessableEntity || refused.Error == "" || refused.Fields["booking_reference"] == "" {
		t.Errorf("want 422 naming booking_reference, got %d %+v", status, refused)
	}
	if cases := app.Cases(); len(cases) != 0 {
		t.Errorf("want no case, got %+v", cases)
	}
}

func TestUnreadableBodyIsRefused(t *testing.T) {
	app := apptest.Start(t, nil)
	if status := app.Call("POST", "/api/cases", nil, "not an object", nil); status != http.StatusBadRequest {
		t.Errorf("want 400, got %d", status)
	}
}

func TestUnknownCaseIsNotFound(t *testing.T) {
	app := apptest.Start(t, nil)
	for _, id := range []string{"00000000-0000-0000-0000-000000000000", "not-a-case-id"} {
		if status := app.Call("GET", "/api/cases/"+id, nil, nil, nil); status != http.StatusNotFound {
			t.Errorf("%s: want 404, got %d", id, status)
		}
	}
}

func TestRecentCasesAreListedNewestFirst(t *testing.T) {
	app := apptest.Start(t, nil)
	if cases := app.Cases(); cases == nil || len(cases) != 0 {
		t.Errorf("want an empty list, got %+v", cases)
	}
	older := app.Submit(apptest.CleanInvoice())
	newer := app.Submit(apptest.CleanInvoice())
	app.WaitForTriage(older)

	cases := app.Cases()

	if len(cases) != 2 || cases[0].ID != newer || cases[1].ID != older {
		t.Fatalf("want %s then %s, got %+v", newer, older, cases)
	}
	if c := cases[1]; c.Recommendation != "approve" || c.Booking.Reference != "BK-1001" {
		t.Errorf("want the list to show the recommendation and booking, got %+v", c)
	}
}

// Without permission to write one of the three rows, none of them may be left behind.
func TestSubmissionSavesEverythingOrNothing(t *testing.T) {
	app := apptest.Start(t, nil)
	for _, table := range []string{"jobs", "audit_events"} {
		t.Run(table, func(t *testing.T) {
			ctx := context.Background()
			if _, err := app.DB.Owner.Exec(ctx, "REVOKE INSERT ON "+table+" FROM claimflow_app"); err != nil {
				t.Fatal(err)
			}
			var refused struct {
				Error string `json:"error"`
			}
			status := app.Call("POST", "/api/cases", nil, apptest.CleanInvoice(), &refused)
			if _, err := app.DB.Owner.Exec(ctx, "GRANT INSERT ON "+table+" TO claimflow_app"); err != nil {
				t.Fatal(err)
			}
			if status != http.StatusInternalServerError || strings.Contains(refused.Error, table) {
				t.Errorf("want 500 without internal details, got %d %q", status, refused.Error)
			}
			if cases := app.Cases(); len(cases) != 0 {
				t.Errorf("want no case, got %+v", cases)
			}
		})
	}
}

func TestEachCaseIsTriagedOnceByCompetingWorkers(t *testing.T) {
	first := apptest.Start(t, apptest.Env{"TRIAGE_WORKERS": "8"})
	second := apptest.StartOn(t, first.DB, apptest.Env{"TRIAGE_WORKERS": "8"})

	ids := make([]string, 40)
	var wg sync.WaitGroup
	for i := range ids {
		app := first
		if i%2 == 1 {
			app = second
		}
		wg.Go(func() { ids[i] = app.Submit(apptest.CleanInvoice()) })
	}
	wg.Wait()

	for _, id := range ids {
		if c := first.WaitForTriage(id); len(c.AuditHistory) != 3 {
			t.Errorf("want submitted, started and completed once each, got %+v", c.AuditHistory)
		}
	}
}
