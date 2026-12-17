//go:build integration

package app_test

import (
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
