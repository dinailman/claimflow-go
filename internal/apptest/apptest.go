//go:build integration

// Package apptest runs the real service and its workers over HTTP against a real
// database. Tests see only what a caller would see.
package apptest

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dinailman/claimflow-go/internal/app"
	"github.com/dinailman/claimflow-go/internal/config"
	"github.com/dinailman/claimflow-go/internal/extraction"
	"github.com/dinailman/claimflow-go/internal/testdb"
)

// App is one running instance of the service.
type App struct {
	URL string
	DB  testdb.DB
	// Stop shuts down the way a deploy does and returns once the service has exited.
	// It runs by itself when the test ends.
	Stop func()

	t    testing.TB
	logs logBuffer
}

// Logs returns everything the service has logged so far.
func (a *App) Logs() string {
	a.logs.Lock()
	defer a.logs.Unlock()
	return a.logs.text.String()
}

type logBuffer struct {
	sync.Mutex
	text strings.Builder
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.Lock()
	defer b.Unlock()
	return b.text.Write(p)
}

// Start runs the service on its own seeded database.
func Start(t *testing.T, env Env) *App {
	t.Helper()
	return StartOn(t, testdb.New(t), env)
}

// StartWithExtractor runs the service on its own seeded database with a stand-in for the
// model, for tests that need a certain answer, failure or delay from it.
func StartWithExtractor(t *testing.T, env Env, extractor extraction.Extractor) *App {
	t.Helper()
	return start(t, testdb.New(t), env, extractor)
}

// StartOn runs the service on an existing database, to restart it or to run a second
// instance beside it.
func StartOn(t *testing.T, db testdb.DB, env Env) *App {
	t.Helper()
	return start(t, db, env, nil)
}

func start(t *testing.T, db testdb.DB, env Env, extractor extraction.Extractor) *App {
	t.Helper()
	cfg, err := config.LoadServer(func(key string) string {
		if v, ok := env[key]; ok {
			return v
		}
		if key == "DATABASE_URL" {
			return db.AppURL
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Extractor == config.ExtractorGemini && !strings.HasPrefix(cfg.GeminiBaseURL, "http://127.0.0.1:") {
		t.Fatal("tests must never reach the real API; use StubGemini")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	exited := make(chan error, 1)
	a := &App{URL: "http://" + ln.Addr().String(), DB: db, t: t}
	log := slog.New(slog.NewTextHandler(io.MultiWriter(t.Output(), &a.logs), &slog.HandlerOptions{Level: slog.LevelDebug}))
	go func() { exited <- app.Serve(ctx, cfg, log, ln, extractor) }()

	a.Stop = sync.OnceFunc(func() {
		cancel()
		if err := <-exited; err != nil {
			t.Errorf("service: %v", err)
		}
	})
	t.Cleanup(a.Stop)
	return a
}

// Submission is the JSON body of POST /v1/cases.
type Submission struct {
	BookingReference string `json:"booking_reference"`
	InvoiceNumber    string `json:"invoice_number"`
	InvoiceCents     int64  `json:"invoice_cents"`
	Currency         string `json:"currency"`
	ExceptionReport  string `json:"exception_report,omitempty"`
}

// CleanInvoice bills the agreed rate for a booking that was delivered on time.
func CleanInvoice() Submission {
	return Submission{BookingReference: "BK-1001", InvoiceNumber: "INV-1", InvoiceCents: 125000, Currency: "USD"}
}

// Case is the JSON a reader of a case receives. It is declared here instead of reusing
// the service's types so that an accidental change to the API breaks a test.
type Case struct {
	ID              string `json:"id"`
	Status          string `json:"status"`
	InvoiceNumber   string `json:"invoice_number"`
	InvoiceCents    int64  `json:"invoice_cents"`
	ExceptionReport string `json:"exception_report"`
	Booking         struct {
		Reference          string `json:"reference"`
		Carrier            string `json:"carrier"`
		Origin             string `json:"origin"`
		Destination        string `json:"destination"`
		AgreedRateCents    int64  `json:"agreed_rate_cents"`
		PromisedDeliveryOn string `json:"promised_delivery_on"`
		DeliveredOn        string `json:"delivered_on"`
	} `json:"booking"`
	RateDifferenceCents  int64        `json:"rate_difference_cents"`
	RuleFlags            []RuleFlag   `json:"rule_flags"`
	RulesChecked         bool         `json:"rules_checked"`
	Extraction           *Extraction  `json:"extraction"`
	Recommendation       string       `json:"recommendation"`
	RecommendationReason string       `json:"recommendation_reason"`
	SubmittedAt          time.Time    `json:"submitted_at"`
	AuditHistory         []AuditEvent `json:"audit_history"`
}

// RuleFlag is a discrepancy with the evidence for it.
type RuleFlag struct {
	Kind   string         `json:"kind"`
	Detail map[string]any `json:"detail"`
}

// Extraction is what was read from an exception report, or why it could not be read.
type Extraction struct {
	FailureReason string  `json:"failure_reason"`
	Category      string  `json:"category"`
	QuotedClause  string  `json:"quoted_clause"`
	QuoteVerified bool    `json:"quote_verified"`
	Confidence    float64 `json:"confidence"`
}

// AuditEvent is one entry of a case's audit history.
type AuditEvent struct {
	Kind       string         `json:"kind"`
	FromStatus string         `json:"from_status"`
	ToStatus   string         `json:"to_status"`
	Actor      string         `json:"actor"`
	Detail     map[string]any `json:"detail"`
	OccurredAt time.Time      `json:"occurred_at"`
}

// Raw is a request body sent byte for byte, instead of being encoded as JSON.
type Raw string

// Call sends a request and decodes the JSON response into out unless it is nil. It
// returns the HTTP status, or 0 after failing the test. Safe to use from goroutines.
func (a *App) Call(method, path string, header http.Header, body, out any) int {
	a.t.Helper()
	var payload bytes.Buffer
	if raw, ok := body.(Raw); ok {
		payload.WriteString(string(raw))
	} else if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			a.t.Error(err)
			return 0
		}
	}
	req, err := http.NewRequest(method, a.URL+path, &payload)
	if err != nil {
		a.t.Error(err)
		return 0
	}
	if header != nil {
		req.Header = header
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Error(err)
		return 0
	}
	defer resp.Body.Close()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			a.t.Errorf("%s %s returned %d with a body that is not the expected JSON: %v", method, path, resp.StatusCode, err)
			return 0
		}
	}
	return resp.StatusCode
}

// Post sends a submission under key, or without the header when key is empty. out
// receives the JSON response unless it is nil.
func (a *App) Post(key string, body, out any) int {
	a.t.Helper()
	header := http.Header{}
	if key != "" {
		header.Set("Idempotency-Key", key)
	}
	return a.Call("POST", "/v1/cases", header, body, out)
}

// Submit posts an invoice under a new idempotency key and returns the case ID. The
// currency is USD unless the test says otherwise.
func (a *App) Submit(s Submission) string {
	a.t.Helper()
	s.Currency = cmp.Or(s.Currency, "USD")
	var accepted struct {
		ID string `json:"id"`
	}
	header := http.Header{"Idempotency-Key": {rand.Text()}}
	if status := a.Call("POST", "/v1/cases", header, s, &accepted); status != http.StatusAccepted || accepted.ID == "" {
		a.t.Errorf("submit: want 202 and a case ID, got %d and %q", status, accepted.ID)
	}
	return accepted.ID
}

// Case reads one case.
func (a *App) Case(id string) Case {
	a.t.Helper()
	var c Case
	if status := a.Call("GET", "/v1/cases/"+id, nil, nil, &c); status != http.StatusOK {
		a.t.Fatalf("read case %s: status %d", id, status)
	}
	return c
}

// Cases lists recent cases.
func (a *App) Cases() []Case {
	a.t.Helper()
	var list struct {
		Cases []Case `json:"cases"`
	}
	if status := a.Call("GET", "/v1/cases", nil, nil, &list); status != http.StatusOK {
		a.t.Fatalf("list cases: status %d", status)
	}
	return list.Cases
}

// WaitForTriage polls until a worker has triaged the case.
func (a *App) WaitForTriage(id string) Case {
	a.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		c := a.Case(id)
		if c.Status != "pending_triage" && c.Status != "triaging" {
			return c
		}
		if time.Now().After(deadline) {
			a.t.Fatalf("case %s is still %s", id, c.Status)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
