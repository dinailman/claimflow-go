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

type refusal struct {
	Error  string            `json:"error"`
	Fields map[string]string `json:"fields"`
}

type accepted struct {
	ID string `json:"id"`
}

func TestSubmissionWithoutIdempotencyKeyIsRefused(t *testing.T) {
	app := apptest.Start(t, nil)

	var refused refusal
	status := app.Post("", apptest.CleanInvoice(), &refused)

	if status != http.StatusBadRequest || refused.Fields["Idempotency-Key"] == "" {
		t.Errorf("want 400 naming Idempotency-Key, got %d %+v", status, refused)
	}
	if cases := app.Cases(); len(cases) != 0 {
		t.Errorf("want no case, got %+v", cases)
	}
}

func TestRetryWithSameKeyAndContentReturnsOriginalCase(t *testing.T) {
	app := apptest.Start(t, nil)
	var first, retry accepted

	s1 := app.Post("key-1", apptest.CleanInvoice(), &first)
	s2 := app.Post("key-1", apptest.CleanInvoice(), &retry)

	if s1 != http.StatusAccepted || s2 != http.StatusAccepted || first.ID == "" || retry.ID != first.ID {
		t.Fatalf("want 202 with one case ID twice, got %d %q then %d %q", s1, first.ID, s2, retry.ID)
	}
	if cases := app.Cases(); len(cases) != 1 {
		t.Errorf("want one case, got %+v", cases)
	}
}

func TestSameKeyWithDifferentContentIsRefusedAndCreatesNothing(t *testing.T) {
	app := apptest.Start(t, nil)
	original := apptest.CleanInvoice()
	changed := original
	changed.InvoiceCents++
	app.Post("key-1", original, nil)

	var refused refusal
	status := app.Post("key-1", changed, &refused)

	if status != http.StatusUnprocessableEntity || refused.Fields["Idempotency-Key"] == "" {
		t.Errorf("want 422 naming Idempotency-Key, got %d %+v", status, refused)
	}
	if cases := app.Cases(); len(cases) != 1 || cases[0].InvoiceCents != original.InvoiceCents {
		t.Errorf("want only the original case, got %+v", cases)
	}
}

// What counts is what the request says, not how its JSON is laid out.
func TestRetryWithReorderedAndSpacedJSONIsTheSameContent(t *testing.T) {
	app := apptest.Start(t, nil)
	var first, retry accepted
	app.Post("key-1", apptest.Raw(`{"booking_reference":"BK-1001","invoice_number":"INV-1","invoice_cents":125000}`), &first)

	status := app.Post("key-1", apptest.Raw(`{
		"invoice_cents": 125000,   "invoice_number": "INV-1",
		"booking_reference": "BK-1001", "exception_report": ""
	}`), &retry)

	if status != http.StatusAccepted || retry.ID != first.ID {
		t.Errorf("want the original case %s, got %d %q", first.ID, status, retry.ID)
	}
}

func TestFiftySimultaneousSubmissionsWithOneKeyCreateOneCase(t *testing.T) {
	first := apptest.Start(t, nil)
	second := apptest.StartOn(t, first.DB, nil)

	ids := make([]string, 50)
	statuses := make([]int, 50)
	var wg sync.WaitGroup
	for i := range ids {
		app := first
		if i%2 == 1 {
			app = second
		}
		wg.Go(func() {
			var got accepted
			statuses[i] = app.Post("key-1", apptest.CleanInvoice(), &got)
			ids[i] = got.ID
		})
	}
	wg.Wait()

	for i := range ids {
		if statuses[i] != http.StatusAccepted || ids[i] != ids[0] || ids[0] == "" {
			t.Fatalf("request %d: want 202 and case %q, got %d %q", i, ids[0], statuses[i], ids[i])
		}
	}
	c := first.WaitForTriage(ids[0])
	submitted := 0
	for _, e := range c.AuditHistory {
		if e.Kind == "submitted" {
			submitted++
		}
	}
	if submitted != 1 || len(c.AuditHistory) != 3 {
		t.Errorf("want one submission event and one triage, got %+v", c.AuditHistory)
	}
	// The API does not expose jobs, so count them where they are kept.
	var cases, jobs int
	err := first.DB.Owner.QueryRow(context.Background(),
		`SELECT (SELECT count(*) FROM cases), (SELECT count(*) FROM jobs)`).Scan(&cases, &jobs)
	if err != nil || cases != 1 || jobs != 1 {
		t.Errorf("want one case and one job, got %d and %d (%v)", cases, jobs, err)
	}
}

func TestTwoKeysForTheSameInvoiceCreateTwoCases(t *testing.T) {
	app := apptest.Start(t, nil)
	var first, second accepted

	app.Post("key-1", apptest.CleanInvoice(), &first)
	app.Post("key-2", apptest.CleanInvoice(), &second)

	if first.ID == "" || second.ID == "" || first.ID == second.ID {
		t.Errorf("want two cases, got %q and %q", first.ID, second.ID)
	}
}

func TestOverlongIdempotencyKeyIsRefused(t *testing.T) {
	app := apptest.Start(t, nil)

	var refused refusal
	status := app.Post(strings.Repeat("k", 256), apptest.CleanInvoice(), &refused)

	if status != http.StatusBadRequest || refused.Fields["Idempotency-Key"] == "" {
		t.Errorf("want 400 naming Idempotency-Key, got %d %+v", status, refused)
	}
	if status := app.Post(strings.Repeat("k", 255), apptest.CleanInvoice(), nil); status != http.StatusAccepted {
		t.Errorf("want a key at the limit accepted, got %d", status)
	}
}
