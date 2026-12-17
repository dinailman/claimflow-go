//go:build integration

package app_test

import (
	"reflect"
	"sync"
	"testing"

	"github.com/dinailman/claimflow-go/internal/apptest"
)

func TestDiscrepanciesAreFlaggedWithTheirEvidence(t *testing.T) {
	tests := []struct {
		name           string
		env            apptest.Env
		invoice        apptest.Submission
		flags          []apptest.RuleFlag
		difference     int64
		recommendation string
	}{
		{
			name:           "exactly 2% over",
			invoice:        apptest.Submission{BookingReference: "BK-1001", InvoiceNumber: "INV-1", InvoiceCents: 127500},
			flags:          []apptest.RuleFlag{},
			difference:     2500,
			recommendation: "approve",
		},
		{
			name:    "more than 2% over",
			invoice: apptest.Submission{BookingReference: "BK-1001", InvoiceNumber: "INV-1", InvoiceCents: 127501},
			flags: []apptest.RuleFlag{{Kind: "overcharge", Detail: map[string]any{
				"agreed_rate_cents": 125000.0, "invoice_cents": 127501.0,
			}}},
			difference:     2501,
			recommendation: "dispute",
		},
		{
			name:    "tolerance set to 1%",
			env:     apptest.Env{"OVERCHARGE_TOLERANCE_BPS": "100"},
			invoice: apptest.Submission{BookingReference: "BK-1001", InvoiceNumber: "INV-1", InvoiceCents: 127500},
			flags: []apptest.RuleFlag{{Kind: "overcharge", Detail: map[string]any{
				"agreed_rate_cents": 125000.0, "invoice_cents": 127500.0,
			}}},
			difference:     2500,
			recommendation: "dispute",
		},
		{
			name:           "undercharge",
			invoice:        apptest.Submission{BookingReference: "BK-1001", InvoiceNumber: "INV-1", InvoiceCents: 100000},
			flags:          []apptest.RuleFlag{},
			difference:     -25000,
			recommendation: "approve",
		},
		{
			name:    "late delivery",
			invoice: apptest.Submission{BookingReference: "BK-1002", InvoiceNumber: "INV-1", InvoiceCents: 98000},
			flags: []apptest.RuleFlag{{Kind: "late_delivery", Detail: map[string]any{
				"promised_delivery_on": "2026-11-12", "delivered_on": "2026-11-15",
			}}},
			recommendation: "dispute",
		},
		{
			name:    "unconfirmed delivery and overcharge",
			invoice: apptest.Submission{BookingReference: "BK-1004", InvoiceNumber: "INV-1", InvoiceCents: 200000},
			flags: []apptest.RuleFlag{
				{Kind: "delivery_unconfirmed", Detail: map[string]any{"promised_delivery_on": "2026-11-18"}},
				{Kind: "overcharge", Detail: map[string]any{"agreed_rate_cents": 112000.0, "invoice_cents": 200000.0}},
			},
			difference:     88000,
			recommendation: "manual_review",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := apptest.Start(t, tt.env)
			c := app.WaitForTriage(app.Submit(tt.invoice))
			if !reflect.DeepEqual(c.RuleFlags, tt.flags) || c.Recommendation != tt.recommendation {
				t.Errorf("got %s with %+v, want %s with %+v", c.Recommendation, c.RuleFlags, tt.recommendation, tt.flags)
			}
			if c.RateDifferenceCents != tt.difference {
				t.Errorf("rate difference: got %d, want %d", c.RateDifferenceCents, tt.difference)
			}
			if listed := app.Cases()[0]; !reflect.DeepEqual(listed.RuleFlags, tt.flags) {
				t.Errorf("want the same flags in the list, got %+v", listed.RuleFlags)
			}
		})
	}
}

func TestDuplicatesIdentifyTheEarlierCase(t *testing.T) {
	app := apptest.Start(t, nil)
	submit := func(booking, number string, cents int64) string {
		return app.Submit(apptest.Submission{BookingReference: booking, InvoiceNumber: number, InvoiceCents: cents})
	}
	first := submit("BK-1001", "Inv-7a", 125000)
	sameNumber := submit("BK-1001", " \tINV-7A ", 125000)
	newNumber := submit("BK-1001", "INV-8", 125000)
	otherBooking := submit("BK-1002", "inv-7a", 98000) // the same carrier
	otherCarrier := submit("BK-1003", "INV-7A", 143500)

	for _, id := range []string{first, otherCarrier} {
		if c := app.WaitForTriage(id); len(c.RuleFlags) != 0 || c.Recommendation != "approve" {
			t.Errorf("%s %q: want no flags, got %+v", c.Booking.Reference, c.InvoiceNumber, c)
		}
	}
	for id, want := range map[string]struct{ kind, recommendation string }{
		sameNumber:   {"exact_duplicate", "dispute"},
		newNumber:    {"suspected_duplicate", "manual_review"},
		otherBooking: {"exact_duplicate", "dispute"},
	} {
		c := app.WaitForTriage(id)
		flag, found := duplicateFlag(c)
		if !found || flag.Kind != want.kind || c.Recommendation != want.recommendation {
			t.Errorf("%s %q: want only %+v, got %+v", c.Booking.Reference, c.InvoiceNumber, want, c)
			continue
		}
		if flag.Detail["earlier_case_id"] != first || flag.Detail["earlier_invoice_number"] != "Inv-7a" {
			t.Errorf("%q: want the flag to identify case %s, got %v", c.InvoiceNumber, first, flag.Detail)
		}
	}
}

// Everything is queued before any worker starts, so many workers pick the cases up
// together and finish in any order. The order of submission must still decide.
func TestSimultaneousInvoicesFlagAllButTheFirst(t *testing.T) {
	for _, tt := range []struct {
		name, kind, recommendation string
		number                     func(i int) string
	}{
		{"same number", "exact_duplicate", "dispute", func(int) string { return "INV-1" }},
		{"new numbers", "suspected_duplicate", "manual_review", func(i int) string { return "INV-" + string(rune('A'+i)) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			noWorkers := apptest.Start(t, apptest.Env{"TRIAGE_WORKERS": "0"})
			const invoices = 20
			var wg sync.WaitGroup
			for i := range invoices {
				wg.Go(func() {
					invoice := apptest.CleanInvoice()
					invoice.InvoiceNumber = tt.number(i)
					noWorkers.Submit(invoice)
				})
			}
			wg.Wait()
			noWorkers.Stop()

			app := apptest.StartOn(t, noWorkers.DB, apptest.Env{"TRIAGE_WORKERS": "8"})
			cases := app.Cases() // newest first
			if len(cases) != invoices {
				t.Fatalf("want %d cases, got %d", invoices, len(cases))
			}
			first := cases[invoices-1].ID
			if c := app.WaitForTriage(first); len(c.RuleFlags) != 0 || c.Recommendation != "approve" {
				t.Errorf("want the first invoice unflagged, got %+v", c)
			}
			for _, later := range cases[:invoices-1] {
				c := app.WaitForTriage(later.ID)
				flag, found := duplicateFlag(c)
				if !found || flag.Kind != tt.kind || flag.Detail["earlier_case_id"] != first || c.Recommendation != tt.recommendation {
					t.Errorf("want %s of %s, got %+v", tt.kind, first, c)
				}
			}
		})
	}
}

// duplicateFlag returns the case's duplicate flag. It reports false unless there is
// exactly one.
func duplicateFlag(c apptest.Case) (apptest.RuleFlag, bool) {
	var found []apptest.RuleFlag
	for _, f := range c.RuleFlags {
		if f.Kind == "exact_duplicate" || f.Kind == "suspected_duplicate" {
			found = append(found, f)
		}
	}
	if len(found) != 1 {
		return apptest.RuleFlag{}, false
	}
	return found[0], true
}
