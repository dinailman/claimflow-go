//go:build integration

package app_test

import (
	"context"
	"crypto/rand"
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
	app.Post("key-1", apptest.Raw(`{"booking_reference":"BK-1001","invoice_number":"INV-1","invoice_cents":125000,"currency":"USD"}`), &first)

	status := app.Post("key-1", apptest.Raw(`{
		"invoice_cents": 125000,   "invoice_number": "INV-1",
		"booking_reference": "BK-1001", "currency": "USD", "exception_report": ""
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

func TestInvalidSubmissionsAreRefusedWithEveryProblemAtOnce(t *testing.T) {
	app := apptest.Start(t, nil)
	tests := []struct {
		name   string
		body   string
		fields []string
	}{
		{"nothing", `{}`, []string{"booking_reference", "invoice_number", "invoice_cents", "currency"}},
		{"no currency", `{"booking_reference":"BK-1001","invoice_number":"A","invoice_cents":5}`, []string{"currency"}},
		{"blank text", `{"booking_reference":" ","invoice_number":"\t","invoice_cents":1,"currency":"USD"}`, []string{"booking_reference", "invoice_number"}},
		{"zero amount", `{"booking_reference":"BK-1001","invoice_number":"A","invoice_cents":0,"currency":"USD"}`, []string{"invoice_cents"}},
		{"negative amount", `{"booking_reference":"BK-1001","invoice_number":"A","invoice_cents":-5,"currency":"USD"}`, []string{"invoice_cents"}},
		{"huge amount", `{"booking_reference":"BK-1001","invoice_number":"A","invoice_cents":9000000000000000000,"currency":"USD"}`, []string{"invoice_cents"}},
		{"euros", `{"booking_reference":"BK-1001","invoice_number":"A","invoice_cents":5,"currency":"EUR"}`, []string{"currency"}},
		{"report too long", `{"booking_reference":"BK-1001","invoice_number":"A","invoice_cents":5,"currency":"USD","exception_report":"` +
			strings.Repeat("x", 2001) + `"}`, []string{"exception_report"}},
		{"amount as text", `{"invoice_cents":"12"}`, []string{"invoice_cents"}},
		{"fractional amount", `{"invoice_cents":1250.5}`, []string{"invoice_cents"}},
		{"amount beyond any integer", `{"invoice_cents":1e30}`, []string{"invoice_cents"}},
		{"number as text", `{"booking_reference":12}`, []string{"booking_reference"}},
		{"several at once", `{"invoice_cents":-1,"currency":"GBP","exception_report":"` + strings.Repeat("é", 2001) + `"}`,
			[]string{"booking_reference", "invoice_number", "invoice_cents", "currency", "exception_report"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var refused refusal
			status := app.Post("key-"+tt.name, apptest.Raw(tt.body), &refused)

			if status != http.StatusUnprocessableEntity || refused.Error == "" {
				t.Fatalf("want 422 with an explanation, got %d %+v", status, refused)
			}
			if len(refused.Fields) != len(tt.fields) {
				t.Errorf("want problems with exactly %v, got %v", tt.fields, refused.Fields)
			}
			for _, f := range tt.fields {
				if refused.Fields[f] == "" {
					t.Errorf("want a problem reported for %s, got %v", f, refused.Fields)
				}
				if strings.Contains(refused.Fields[f], "Go ") || strings.Contains(refused.Fields[f], "int64") {
					t.Errorf("the explanation exposes the decoder: %v", refused.Fields)
				}
			}
		})
	}
	if cases := app.Cases(); len(cases) != 0 {
		t.Errorf("want no case, got %d", len(cases))
	}
}

func TestReportLengthIsCountedInCharactersAndConfigurable(t *testing.T) {
	app := apptest.Start(t, apptest.Env{"REPORT_MAX_CHARS": "10"})
	invoice := apptest.CleanInvoice()

	invoice.ExceptionReport = strings.Repeat("é", 10) // 20 bytes
	if status := app.Post("key-1", invoice, nil); status != http.StatusAccepted {
		t.Errorf("want a report at the limit accepted, got %d", status)
	}
	invoice.ExceptionReport += "é"
	if status := app.Post("key-2", invoice, nil); status != http.StatusUnprocessableEntity {
		t.Errorf("want a report over the limit refused, got %d", status)
	}
}

func TestReportAtTheDefaultLimitIsAccepted(t *testing.T) {
	app := apptest.Start(t, nil)
	invoice := apptest.CleanInvoice()
	invoice.ExceptionReport = strings.Repeat("x", 2000)

	if status := app.Post("key-1", invoice, nil); status != http.StatusAccepted {
		t.Errorf("want 202, got %d", status)
	}
}

func TestRefusedSubmissionDoesNotUseUpItsKey(t *testing.T) {
	app := apptest.Start(t, nil)
	invalid := apptest.CleanInvoice()
	invalid.InvoiceCents = 0
	unknown := apptest.CleanInvoice()
	unknown.BookingReference = "BK-9999"
	corrected := apptest.CleanInvoice()
	corrected.InvoiceCents = 130000

	for _, refused := range []apptest.Submission{invalid, unknown} {
		if status := app.Post("key-1", refused, nil); status != http.StatusUnprocessableEntity {
			t.Fatalf("want 422, got %d", status)
		}
	}

	if status := app.Post("key-1", corrected, nil); status != http.StatusAccepted {
		t.Errorf("want the corrected submission accepted under the same key, got %d", status)
	}
}

func TestOversizedAndMalformedBodiesAreRefusedWithoutDetails(t *testing.T) {
	app := apptest.Start(t, nil)
	tests := []struct {
		name   string
		body   string
		status int
	}{
		{"oversized", `{"exception_report":"` + strings.Repeat("x", 1<<20) + `"}`, http.StatusRequestEntityTooLarge},
		{"not json", `<xml/>`, http.StatusBadRequest},
		{"truncated", `{"booking_reference":"BK-10`, http.StatusBadRequest},
		{"empty", ``, http.StatusBadRequest},
		{"not an object", `[1]`, http.StatusBadRequest},
		{"unknown field", `{"invoice_centz":12}`, http.StatusBadRequest},
		{"two objects", `{} {}`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var refused refusal
			status := app.Post("key-1", apptest.Raw(tt.body), &refused)

			if status != tt.status || refused.Error == "" {
				t.Fatalf("want %d with an explanation, got %d %+v", tt.status, status, refused)
			}
			for _, leak := range []string{"json:", "unmarshal", "Go value", "EOF", "invalid character", "struct", "http: "} {
				if strings.Contains(refused.Error, leak) {
					t.Errorf("the explanation exposes %q: %s", leak, refused.Error)
				}
			}
		})
	}
	if cases := app.Cases(); len(cases) != 0 {
		t.Errorf("want no case, got %+v", cases)
	}
}

// PostgreSQL cannot store these, so without a check the client's mistake would come
// back as our internal error.
func TestTextTheDatabaseCannotStoreIsRefused(t *testing.T) {
	app := apptest.Start(t, nil)
	for _, field := range []string{"booking_reference", "invoice_number", "exception_report"} {
		body := map[string]any{"booking_reference": "BK-1001", "invoice_number": "INV-1", "invoice_cents": 125000, "currency": "USD"}
		body[field] = "a\x00b"
		var refused struct{ Fields map[string]string }
		if status := app.Post("nul-"+field, body, &refused); status != http.StatusUnprocessableEntity || refused.Fields[field] == "" {
			t.Errorf("%s: got status %d, fields %v", field, status, refused.Fields)
		}
	}
	// Random text, because PostgreSQL compresses a repeated character small enough to index.
	long := apptest.CleanInvoice()
	long.InvoiceNumber = randomText(8000)
	if status := app.Post("long-number", long, nil); status != http.StatusUnprocessableEntity {
		t.Errorf("an invoice number too long to index: got status %d", status)
	}
	if status := app.Post("caf\xe9", map[string]any{}, nil); status != http.StatusBadRequest {
		t.Errorf("a key that is not printable ASCII: got status %d", status)
	}
}

func randomText(n int) string {
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(rand.Text())
	}
	return b.String()
}
