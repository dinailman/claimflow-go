//go:build integration

package app_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dinailman/claimflow-go/internal/apptest"
	"github.com/dinailman/claimflow-go/internal/extraction"
	"github.com/dinailman/claimflow-go/internal/triage"
)

// extractorFunc stands in for the model.
type extractorFunc func(ctx context.Context, report string) (triage.Claims, error)

func (f extractorFunc) Extract(ctx context.Context, r extraction.Request) (triage.Claims, error) {
	return f(ctx, r.Report)
}

func answer(category, quote string, confidence float64) extractorFunc {
	return func(context.Context, string) (triage.Claims, error) {
		return triage.Claims{Category: category, QuotedClause: quote, Confidence: confidence}, nil
	}
}

func invoiceWithReport(report string) apptest.Submission {
	invoice := apptest.CleanInvoice()
	invoice.ExceptionReport = report
	return invoice
}

func TestFakeExtractorReadsEachKindOfReport(t *testing.T) {
	app := apptest.Start(t, nil)
	for _, tt := range []struct {
		booking, report, category, quote, recommendation string
	}{
		{"BK-1001", "Driver was polite. Two pallets weighing 1.5 tons arrived crushed.", "damage", "Two pallets weighing 1.5 tons arrived crushed.", "dispute"},
		{"BK-1003", "Three cartons were missing! We counted twice.", "shortage", "Three cartons were missing", "dispute"},
		{"BK-1002", "The truck came three days late.", "late_delivery", "The truck came three days late.", "dispute"},
		{"BK-1005", "We see a liftgate fee that was not authorized.", "unauthorized_charge", "We see a liftgate fee that was not authorized.", "dispute"},
		{"BK-1006", "The steel plates look odd.", "other", "The steel plates look odd.", "manual_review"},
	} {
		t.Run(tt.category, func(t *testing.T) {
			invoice := invoiceWithReport(tt.report)
			invoice.BookingReference, invoice.InvoiceNumber = tt.booking, "INV-"+tt.booking
			invoice.InvoiceCents = 1000
			c := app.WaitForTriage(app.Submit(invoice))
			want := apptest.Extraction{Category: tt.category, QuotedClause: tt.quote, QuoteVerified: true, Confidence: 0.9}
			if c.Extraction == nil || *c.Extraction != want {
				t.Errorf("want %+v, got %+v", want, c.Extraction)
			}
			if c.Recommendation != tt.recommendation {
				t.Errorf("want %s, got %s because %q", tt.recommendation, c.Recommendation, c.RecommendationReason)
			}
		})
	}
}

func TestUnverifiedQuoteIsShownButNotTrusted(t *testing.T) {
	for name, quote := range map[string]string{"invented": "ten pallets lost", "part of a word": "age", "empty": ""} {
		t.Run(name, func(t *testing.T) {
			app := apptest.StartWithExtractor(t, nil, answer("damage", quote, 0.95))
			c := app.WaitForTriage(app.Submit(invoiceWithReport("The damage is severe.")))
			want := apptest.Extraction{Category: "damage", QuotedClause: quote, Confidence: 0.95}
			if c.Extraction == nil || *c.Extraction != want || c.Recommendation != "manual_review" {
				t.Errorf("want manual review showing %+v, got %s of %+v", want, c.Recommendation, c.Extraction)
			}
		})
	}
}

func TestFailedExtractionReachesTheReviewerWithTheRuleFlags(t *testing.T) {
	const internalDetail = "provider host 10.0.0.1 refused"
	for name, extractor := range map[string]extractorFunc{
		"extractor error": func(context.Context, string) (triage.Claims, error) {
			return triage.Claims{}, errors.New(internalDetail)
		},
		"unknown category":    answer("theft", "crushed", 0.9),
		"confidence over 1":   answer("damage", "crushed", 1.5),
		"NaN confidence":      answer("damage", "crushed", math.NaN()),
		"quote with NUL byte": answer("damage", "crushed\x00", 0.9),
	} {
		t.Run(name, func(t *testing.T) {
			app := apptest.StartWithExtractor(t, apptest.Env{"TRIAGE_RETRY_DELAY": "10ms"}, extractor)
			invoice := invoiceWithReport("Two pallets arrived crushed.")
			invoice.InvoiceCents = 200000
			c := app.WaitForTriage(app.Submit(invoice))
			if c.Status != "awaiting_decision" || c.Recommendation != "manual_review" {
				t.Errorf("want manual review, got %+v", c)
			}
			if c.Extraction == nil || c.Extraction.FailureReason == "" || c.Extraction.Category != "" ||
				!strings.Contains(c.RecommendationReason, c.Extraction.FailureReason) {
				t.Fatalf("want the failure explained, got %q and %+v", c.RecommendationReason, c.Extraction)
			}
			if strings.Contains(c.RecommendationReason, internalDetail) {
				t.Error("the extractor's own error is shown to the reviewer")
			}
			if len(c.RuleFlags) != 1 || c.RuleFlags[0].Kind != "overcharge" {
				t.Errorf("want the overcharge flag kept, got %+v", c.RuleFlags)
			}
		})
	}
}

func TestExtractorIsNotCalledWithoutReport(t *testing.T) {
	var calls atomic.Int32
	app := apptest.StartWithExtractor(t, nil, extractorFunc(func(context.Context, string) (triage.Claims, error) {
		calls.Add(1)
		return triage.Claims{}, nil
	}))
	c := app.WaitForTriage(app.Submit(apptest.CleanInvoice()))
	if calls.Load() != 0 || c.Extraction != nil || c.Recommendation != "approve" {
		t.Errorf("want approval without an extraction, got %d calls and %+v", calls.Load(), c)
	}
}

// A model call can take many seconds, and an open transaction would hold a connection and
// its locks all that time.
func TestExtractorRunsOutsideAnyTransaction(t *testing.T) {
	called, release := make(chan struct{}), make(chan struct{})
	// One worker, so no other one can be in a transaction of its own.
	app := apptest.StartWithExtractor(t, apptest.Env{"TRIAGE_WORKERS": "1"},
		extractorFunc(func(ctx context.Context, _ string) (triage.Claims, error) {
			close(called)
			select {
			case <-release:
			case <-ctx.Done():
			}
			return triage.Claims{Category: "damage", QuotedClause: "crushed", Confidence: 0.9}, nil
		}))
	id := app.Submit(invoiceWithReport("Two pallets arrived crushed."))
	select {
	case <-called:
	case <-time.After(15 * time.Second):
		t.Fatal("the extractor was not called")
	}
	rows, err := app.DB.Owner.Query(t.Context(), `
		SELECT coalesce(state, 'hidden') FROM pg_stat_activity
		WHERE datname = current_database() AND usename = 'claimflow_app'`)
	if err != nil {
		t.Fatal(err)
	}
	states, err := pgx.CollectRows(rows, pgx.RowTo[string])
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) == 0 {
		t.Fatal("want to see the service's connections")
	}
	for _, state := range states {
		if state != "idle" {
			t.Errorf("want every connection idle during extraction, got %q", state)
		}
	}
	if c := app.WaitForTriage(id); c.Recommendation != "dispute" {
		t.Errorf("want dispute, got %+v", c)
	}
}
