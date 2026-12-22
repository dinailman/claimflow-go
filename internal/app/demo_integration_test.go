//go:build integration

package app_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/dinailman/claimflow-go/internal/apptest"
)

// demo starts the service as the public site runs it: with the Gemini extractor set but
// no API key, which demo mode must ignore. The test fails if anything asks the model.
func demo(t *testing.T, env apptest.Env) *apptest.App {
	t.Helper()
	model := apptest.StubGemini(t, apptest.GeminiSays(`{"category":"other","quoted_clause":"x","confidence":1}`))
	t.Cleanup(func() {
		if n := len(model.Requests()); n != 0 {
			t.Errorf("demo mode made %d live model calls", n)
		}
	})
	all := model.Env(apptest.Env{"DEMO_MODE": "true", "GEMINI_API_KEY": ""})
	for k, v := range env {
		all[k] = v
	}
	return apptest.Start(t, all)
}

func flagKinds(c apptest.Case) []string {
	var kinds []string
	for _, f := range c.RuleFlags {
		kinds = append(kinds, f.Kind)
	}
	slices.Sort(kinds)
	return kinds
}

func runSample(t *testing.T, app *apptest.App, id string) apptest.Case {
	t.Helper()
	status, caseID := app.RunSample(id, nil)
	if status != http.StatusAccepted || caseID == "" {
		t.Fatalf("run %s: want 202 and a case ID, got %d and %q", id, status, caseID)
	}
	return app.WaitForTriage(caseID)
}

func TestEverySampleEndsWhereItIsMeantTo(t *testing.T) {
	app := demo(t, nil)
	for _, tt := range []struct {
		sample         string
		recommendation string
		flags          []string
		category       string // empty when there is no readable extraction
	}{
		{"clean-invoice", "approve", nil, ""},
		{"duplicate-invoice", "dispute", []string{"exact_duplicate"}, ""},
		{"overcharge", "dispute", []string{"overcharge"}, "unauthorized_charge"},
		{"damage", "dispute", nil, "damage"},
		{"conflicting-evidence", "manual_review", nil, "late_delivery"},
		{"llm-failure", "manual_review", nil, ""},
	} {
		t.Run(tt.sample, func(t *testing.T) {
			c := runSample(t, app, tt.sample)

			if c.Status != "awaiting_decision" || c.Recommendation != tt.recommendation {
				t.Errorf("want %s awaiting a decision, got %s and %s", tt.recommendation, c.Status, c.Recommendation)
			}
			if got := flagKinds(c); !slices.Equal(got, tt.flags) {
				t.Errorf("want flags %v, got %v", tt.flags, got)
			}
			switch {
			case tt.category != "":
				if c.Extraction == nil || c.Extraction.Category != tt.category || !c.Extraction.QuoteVerified {
					t.Errorf("want a verified %s extraction, got %+v", tt.category, c.Extraction)
				}
			case tt.sample == "llm-failure":
				if c.Extraction == nil || !strings.Contains(c.Extraction.FailureReason, "Simulated") {
					t.Errorf("want a failure that says it is simulated, got %+v", c.Extraction)
				}
			case c.Extraction != nil:
				t.Errorf("want no extraction without a report, got %+v", c.Extraction)
			}
		})
	}
}

func TestADuplicateSampleCreatesItsOwnEarlierInvoice(t *testing.T) {
	app := demo(t, nil)

	c := runSample(t, app, "duplicate-invoice")

	if len(c.RuleFlags) != 1 {
		t.Fatalf("want one flag, got %+v", c.RuleFlags)
	}
	earlierID, _ := c.RuleFlags[0].Detail["earlier_case_id"].(string)
	earlier := app.WaitForTriage(earlierID)
	if earlier.InvoiceNumber != c.InvoiceNumber || earlier.Booking.Reference != c.Booking.Reference || len(earlier.RuleFlags) != 0 {
		t.Errorf("want a clean earlier invoice with the same number on the same booking, got %+v", earlier)
	}
}

func TestASampleGivesTheSameResultHoweverOftenItRuns(t *testing.T) {
	app := demo(t, apptest.Env{"DEMO_SAMPLES_PER_HOUR": "100"})
	for _, sample := range []string{"clean-invoice", "duplicate-invoice", "overcharge", "damage", "conflicting-evidence", "llm-failure"} {
		t.Run(sample, func(t *testing.T) {
			first, second := runSample(t, app, sample), runSample(t, app, sample)

			if first.ID == second.ID || first.Booking.Reference == second.Booking.Reference || first.InvoiceNumber == second.InvoiceNumber {
				t.Errorf("each run needs its own case, booking and invoice number, got %+v and %+v", first, second)
			}
			if first.Recommendation != second.Recommendation || first.RecommendationReason != second.RecommendationReason ||
				!slices.Equal(flagKinds(first), flagKinds(second)) || first.RateDifferenceCents != second.RateDifferenceCents ||
				first.InvoiceCents != second.InvoiceCents || first.ExceptionReport != second.ExceptionReport ||
				(first.Extraction == nil) != (second.Extraction == nil) || (first.Extraction != nil && *first.Extraction != *second.Extraction) {
				t.Errorf("want the same result both times, got\n%+v\n%+v", first, second)
			}
		})
	}
}

func TestDemoRefusesCustomSubmissionsAndSaysWhy(t *testing.T) {
	app := demo(t, nil)

	var refusal struct {
		Error string `json:"error"`
	}
	status := app.Post("my-key", apptest.CleanInvoice(), &refusal)

	if status != http.StatusForbidden || !strings.Contains(refusal.Error, "locally") {
		t.Errorf("want 403 that says custom invoices work locally, got %d %q", status, refusal.Error)
	}
	if n := len(app.Cases()); n != 0 {
		t.Errorf("want nothing created, got %d cases", n)
	}
}

func TestSamplesDoNotExistOutsideDemoMode(t *testing.T) {
	app := apptest.Start(t, nil)

	if status := app.Call("POST", "/v1/samples/clean-invoice", nil, nil, nil); status != http.StatusNotFound {
		t.Errorf("want 404 for a sample run, got %d", status)
	}
	if status := app.Call("GET", "/v1/samples", nil, nil, nil); status != http.StatusNotFound {
		t.Errorf("want 404 for the list, got %d", status)
	}
	if id := app.Submit(apptest.CleanInvoice()); id == "" {
		t.Error("submitting must work as before")
	}
}

func TestAnUnknownSampleIsNotFoundAndUsesNoRun(t *testing.T) {
	app := demo(t, apptest.Env{"DEMO_SAMPLES_PER_HOUR": "1"})

	if status, _ := app.RunSample("no-such-sample", nil); status != http.StatusNotFound {
		t.Errorf("want 404, got %d", status)
	}
	if status, _ := app.RunSample("clean-invoice", nil); status != http.StatusAccepted {
		t.Errorf("want the visitor's one run to be left, got %d", status)
	}
}

func TestSamplesAreListed(t *testing.T) {
	app := demo(t, nil)

	var list struct {
		Samples []struct{ ID, Title, Source string }
	}
	if status := app.Call("GET", "/v1/samples", nil, nil, &list); status != http.StatusOK {
		t.Fatalf("want 200, got %d", status)
	}

	var ids []string
	for _, s := range list.Samples {
		ids = append(ids, s.ID)
		if s.Title == "" || s.Source == "" {
			t.Errorf("want every sample titled and labelled, got %+v", s)
		}
	}
	want := []string{"clean-invoice", "duplicate-invoice", "overcharge", "damage", "conflicting-evidence", "llm-failure"}
	if !slices.Equal(ids, want) {
		t.Errorf("want %v, got %v", want, ids)
	}
	for _, s := range list.Samples {
		switch s.ID {
		case "damage":
			if !strings.Contains(s.Source, "recorded from gemini-3.5-flash-lite on 2026-12-18") {
				t.Errorf("want the recording named, got %q", s.Source)
			}
		case "llm-failure":
			if !strings.Contains(s.Source, "Simulated") {
				t.Errorf("want the failure called simulated, got %q", s.Source)
			}
		}
	}
}

// forged are the headers of a client that pretends to be someone new with every request.
func forged(n int) http.Header {
	address := fmt.Sprintf("203.0.113.%d", n)
	return http.Header{"X-Forwarded-For": {address}, "X-Real-Ip": {address}, "Cf-Connecting-Ip": {address}}
}

func TestAVisitorMayRunTenSamplesAnHourWhateverAddressItClaims(t *testing.T) {
	app := demo(t, nil)

	for n := range 10 {
		if status, _ := app.RunSample("clean-invoice", forged(n)); status != http.StatusAccepted {
			t.Fatalf("run %d: want 202, got %d", n+1, status)
		}
	}

	var refusal struct{ Error string }
	status := app.Call("POST", "/v1/samples/clean-invoice", forged(10), nil, &refusal)
	if status != http.StatusTooManyRequests || !strings.Contains(refusal.Error, "10 samples") || !strings.Contains(refusal.Error, "hour") {
		t.Errorf("want 429 that names the limit, got %d %q", status, refusal.Error)
	}
	if n := len(app.Cases()); n != 10 {
		t.Errorf("want the refused run to create nothing, got %d cases", n)
	}
}

func TestVisitorsBehindAProxyAreLimitedOneByOne(t *testing.T) {
	app := demo(t, apptest.Env{"DEMO_SAMPLES_PER_HOUR": "2", "CLIENT_IP_HEADER": "CF-Connecting-IP"})
	from := func(address string) http.Header { return http.Header{"Cf-Connecting-Ip": {address}} }

	for range 2 {
		app.RunSample("clean-invoice", from("198.51.100.1"))
	}

	if status, _ := app.RunSample("clean-invoice", from("198.51.100.1")); status != http.StatusTooManyRequests {
		t.Errorf("want the first visitor limited, got %d", status)
	}
	if status, _ := app.RunSample("clean-invoice", from("198.51.100.2")); status != http.StatusAccepted {
		t.Errorf("want another visitor unaffected, got %d", status)
	}
}

func TestTheDailyLimitCountsEveryVisitorAndSurvivesARestart(t *testing.T) {
	app := demo(t, apptest.Env{"DEMO_SAMPLES_PER_DAY": "3", "CLIENT_IP_HEADER": "CF-Connecting-IP"})
	visitor := func(n int) http.Header { return http.Header{"Cf-Connecting-Ip": {fmt.Sprintf("198.51.100.%d", n)}} }
	for n := range 3 {
		if status, _ := app.RunSample("clean-invoice", visitor(n)); status != http.StatusAccepted {
			t.Fatalf("run %d: want 202, got %d", n+1, status)
		}
	}

	// A duplicate sample submits two invoices but is one run.
	var refusal struct{ Error string }
	if status := app.Call("POST", "/v1/samples/duplicate-invoice", visitor(3), nil, &refusal); status != http.StatusTooManyRequests ||
		!strings.Contains(refusal.Error, "3 samples") || !strings.Contains(refusal.Error, "today") {
		t.Errorf("want 429 that names the daily limit, got %d %q", status, refusal.Error)
	}

	app.Stop()
	restarted := apptest.StartOn(t, app.DB, apptest.Env{"DEMO_MODE": "true", "DEMO_SAMPLES_PER_DAY": "3", "CLIENT_IP_HEADER": "CF-Connecting-IP"})
	if status, _ := restarted.RunSample("clean-invoice", visitor(4)); status != http.StatusTooManyRequests {
		t.Errorf("want the limit to survive a restart, got %d", status)
	}
}

func TestADuplicateSampleIsOneRunAgainstTheLimits(t *testing.T) {
	app := demo(t, apptest.Env{"DEMO_SAMPLES_PER_HOUR": "2"})

	for range 2 {
		if status, _ := app.RunSample("duplicate-invoice", nil); status != http.StatusAccepted {
			t.Fatalf("want 2 duplicate samples allowed, got %d", status)
		}
	}
	if n := len(app.Cases()); n != 4 {
		t.Errorf("want 2 original invoices and 2 repeats, got %d cases", n)
	}
}

func TestWhoAmIShowsWhichAddressTheLimitsCount(t *testing.T) {
	whoami := func(app *apptest.App, header http.Header) string {
		var out struct{ Client string }
		if status := app.Call("GET", "/v1/whoami", header, nil, &out); status != http.StatusOK {
			t.Fatalf("want 200, got %d", status)
		}
		return out.Client
	}
	direct := apptest.Start(t, nil)
	if got := whoami(direct, forged(1)); got != "127.0.0.1" {
		t.Errorf("want a forged header to change nothing without a trusted proxy, got %q", got)
	}
	proxied := apptest.Start(t, apptest.Env{"CLIENT_IP_HEADER": "CF-Connecting-IP"})
	if got := whoami(proxied, http.Header{"Cf-Connecting-Ip": {"198.51.100.7"}, "X-Forwarded-For": {"203.0.113.9"}}); got != "198.51.100.7" {
		t.Errorf("want the proxy's header, got %q", got)
	}
	if got := whoami(proxied, nil); got != "127.0.0.1" {
		t.Errorf("want the connection when the header is missing, got %q", got)
	}
}

func TestDemoDecisionsGiveAReasonFromTheList(t *testing.T) {
	app := demo(t, apptest.Env{"DEMO_SAMPLES_PER_HOUR": "100"})
	session := app.LogIn("ana")

	// A damage report is recommended for dispute, so approving is an override that needs a reason.
	id := runSample(t, app, "damage").ID
	var refusal struct {
		Fields map[string]string
	}
	status := app.Call("POST", "/v1/cases/"+id+"/decision", session, map[string]string{"decision": "approve", "reason": "My own words"}, &refusal)
	if status != http.StatusUnprocessableEntity || !strings.Contains(refusal.Fields["reason"], "Carrier provided proof of delivery") {
		t.Errorf("want 422 that lists the allowed reasons, got %d %v", status, refusal.Fields)
	}
	if status := app.Decide(session, id, "approve", "Carrier provided proof of delivery"); status != http.StatusOK {
		t.Errorf("want a listed reason accepted, got %d", status)
	}

	// Following the recommendation still needs none.
	if status := app.Decide(session, runSample(t, app, "overcharge").ID, "dispute", ""); status != http.StatusOK {
		t.Errorf("want no reason needed to follow the recommendation, got %d", status)
	}
}

func TestOutsideDemoModeAReasonIsFreeText(t *testing.T) {
	app := apptest.Start(t, nil)
	session := app.LogIn("ana")
	id := app.Submit(apptest.CleanInvoice())
	app.WaitForTriage(id)

	if status := app.Decide(session, id, "dispute", "Whatever I want to say"); status != http.StatusOK {
		t.Errorf("want 200, got %d", status)
	}
}
