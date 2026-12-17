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
