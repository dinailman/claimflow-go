//go:build integration

package app_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dinailman/claimflow-go/internal/apptest"
)

// answer is the model's reply with these claims.
func answer(category, quote string, confidence float64) apptest.GeminiReply {
	claims, err := json.Marshal(map[string]any{"category": category, "quoted_clause": quote, "confidence": confidence})
	if err != nil {
		panic(err)
	}
	return apptest.GeminiSays(string(claims))
}

// startWithModel runs the service with the stub model giving these replies.
func startWithModel(t *testing.T, env apptest.Env, replies ...apptest.GeminiReply) (*apptest.App, *apptest.GeminiStub) {
	t.Helper()
	gemini := apptest.StubGemini(t, replies...)
	return apptest.Start(t, gemini.Env(env)), gemini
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
			app, _ := startWithModel(t, nil, answer("damage", quote, 0.95))
			c := app.WaitForTriage(app.Submit(invoiceWithReport("The damage is severe.")))
			want := apptest.Extraction{Category: "damage", QuotedClause: quote, Confidence: 0.95}
			if c.Extraction == nil || *c.Extraction != want || c.Recommendation != "manual_review" {
				t.Errorf("want manual review showing %+v, got %s of %+v", want, c.Recommendation, c.Extraction)
			}
		})
	}
}

func TestFailedExtractionReachesTheReviewerWithTheRuleFlags(t *testing.T) {
	// The error that the service cannot explain comes from the database, whose message
	// names the table. A NaN confidence cannot be sent in JSON; the triage tests cover it.
	const internalDetail = "llm_budget_days"
	for name, tt := range map[string]struct {
		reply      apptest.GeminiReply
		noDatabase bool
	}{
		"extractor error":     {answer("damage", "crushed", 0.9), true},
		"unknown category":    {answer("theft", "crushed", 0.9), false},
		"confidence over 1":   {answer("damage", "crushed", 1.5), false},
		"quote with NUL byte": {answer("damage", "crushed\x00", 0.9), false},
	} {
		t.Run(name, func(t *testing.T) {
			app, _ := startWithModel(t, nil, tt.reply)
			if tt.noDatabase {
				if _, err := app.DB.Owner.Exec(t.Context(), `REVOKE ALL ON llm_budget_days FROM claimflow_app`); err != nil {
					t.Fatal(err)
				}
			}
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
	app, gemini := startWithModel(t, nil, answer("damage", "crushed", 0.9))
	c := app.WaitForTriage(app.Submit(apptest.CleanInvoice()))
	if calls := len(gemini.Requests()); calls != 0 || c.Extraction != nil || c.Recommendation != "approve" {
		t.Errorf("want approval without an extraction, got %d calls and %+v", calls, c)
	}
}

// A model call can take many seconds, and an open transaction would hold a connection and
// its locks all that time.
func TestExtractorRunsOutsideAnyTransaction(t *testing.T) {
	called, release := make(chan struct{}), make(chan struct{})
	// One worker, so no other one can be in a transaction of its own.
	app, _ := startWithModel(t, apptest.Env{"TRIAGE_WORKERS": "1"}, func(w http.ResponseWriter, r *http.Request) {
		close(called)
		apptest.GeminiWaits(release, answer("damage", "crushed", 0.9))(w, r)
	})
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
