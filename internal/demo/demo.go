// Package demo is what the public site does differently: visitors run recorded samples
// instead of submitting invoices, no live model is called, and decisions give a reason
// from a fixed list.
package demo

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/dinailman/claimflow-go/evals"
	"github.com/dinailman/claimflow-go/internal/extraction"
	"github.com/dinailman/claimflow-go/internal/ratelimit"
	"github.com/dinailman/claimflow-go/internal/store"
)

// Reasons are the only reasons a decision may give in demo mode. They are written for
// freight accounts payable. Free text would let a stranger put anything on a public page.
var Reasons = []string{
	"Carrier provided proof of delivery",
	"Agreed with the carrier by phone",
	"Damage or shortage confirmed with the receiver",
	"Charge is not in the rate agreement",
	"Invoice matches the booking and delivery records",
}

// EvalResultsURL is where the scored results of the eval are published.
func (*Demo) EvalResultsURL() string {
	return "https://github.com/dinailman/claimflow-go/blob/main/evals/results.md"
}

// Config holds the demo's limits and its published account.
type Config struct {
	SamplesPerHour int // per visitor
	SamplesPerDay  int // in total, in a UTC day
	// Username and Password are shown on the login page. Both are empty if there is no account.
	Username, Password string
}

// Demo runs the samples and enforces the demo's rules.
type Demo struct {
	// Samples is in the order the landing page shows them.
	Samples []Sample
	Config  Config

	store    *store.Store
	wake     func()
	hourly   *ratelimit.Limiter
	replayer *extraction.Replayer
}

// New loads the samples and refuses to start if one of them could not be shown honestly:
// a report with no usable recording, or a recording made for another prompt, schema or
// model, would otherwise only show up as a case that fell back to manual review.
func New(cfg Config, st *store.Store, wake func(), log *slog.Logger) (*Demo, error) {
	samples, err := samples()
	if err != nil {
		return nil, err
	}
	recordings, err := loadRecordings()
	if err != nil {
		return nil, err
	}
	var timeouts []string
	for _, s := range samples {
		if s.simulatedTimeout {
			timeouts = append(timeouts, s.report)
		}
	}
	replayer := extraction.NewReplayer(recordings, timeouts)
	for i, s := range samples {
		switch {
		case s.report == "":
			samples[i].Source = "No exception report, so no model is involved."
		case s.simulatedTimeout:
			samples[i].Source = "Simulated: the model call times out. No model is asked."
		default:
			if err := replayer.Check(s.report); err != nil {
				return nil, fmt.Errorf("sample %s: %w", s.ID, err)
			}
			rec, _ := replayer.Recording(s.report)
			samples[i].Source = "Extraction " + RecordedLabel(rec.Model, rec.RecordedAt) + "."
		}
	}
	replayer.Store, replayer.Log = st, log
	return &Demo{
		Samples: samples, Config: cfg, store: st, wake: wake, replayer: replayer,
		hourly: ratelimit.New(cfg.SamplesPerHour, time.Hour),
	}, nil
}

// RecordedLabel is how an answer taken from a recording is described wherever it is shown.
func RecordedLabel(model string, at time.Time) string {
	return "recorded from " + model + " on " + at.UTC().Format(time.DateOnly)
}

// Extractor reads reports by replaying the recordings, and records each replay as a model
// call of its own kind.
func (d *Demo) Extractor() extraction.Extractor { return d.replayer }

func loadRecordings() ([]extraction.Recording, error) {
	files, err := evals.FS.ReadDir("recordings")
	if err != nil {
		return nil, err
	}
	var all []extraction.Recording
	for _, f := range files {
		b, err := evals.FS.ReadFile("recordings/" + f.Name())
		if err != nil {
			return nil, err
		}
		var r extraction.Recording
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, fmt.Errorf("recording %s: %w", f.Name(), err)
		}
		all = append(all, r)
	}
	return all, nil
}

// ErrUnknownSample means that no sample has the ID.
var ErrUnknownSample = errors.New("no sample has this ID")

// LimitError says that a limit was reached, in words for the visitor.
type LimitError struct {
	Message    string
	RetryAfter time.Duration
}

func (e LimitError) Error() string { return e.Message }

// Run starts a sample for the visitor named by client (see ratelimit.ClientKey) and
// returns the ID of the case to watch. The hour and day limits are checked first and
// count the run, even if it then fails, so that failures cannot be used to get around them.
func (d *Demo) Run(ctx context.Context, sampleID, client string) (string, error) {
	var s Sample
	for _, candidate := range d.Samples {
		if candidate.ID == sampleID {
			s = candidate
		}
	}
	if s.ID == "" {
		return "", ErrUnknownSample
	}
	if ok, wait := d.hourly.Allow(client); !ok {
		return "", LimitError{
			Message: fmt.Sprintf("You have run %d samples in the last hour, which is the most one visitor may. Try again in %s.",
				d.Config.SamplesPerHour, roundUp(wait)),
			RetryAfter: wait,
		}
	}
	err := d.store.ReserveSampleRun(ctx, s.ID, d.Config.SamplesPerDay)
	if errors.Is(err, store.ErrSampleLimitReached) {
		wait := time.Until(nextUTCMidnight(time.Now()))
		return "", LimitError{
			Message: fmt.Sprintf("The demo has run its %d samples for today, to keep it free for everyone. It starts again at 00:00 UTC, in about %s.",
				d.Config.SamplesPerDay, roundUp(wait)),
			RetryAfter: wait,
		}
	}
	if err != nil {
		return "", err
	}

	// Both IDs are random, so no two runs share a booking, an invoice number or a result.
	booking := "DEMO-" + rand.Text()[:8]
	invoiceNumber := "INV-" + rand.Text()[:8]
	err = d.store.CreateBooking(ctx, store.NewBooking{
		Reference: booking, CarrierCode: s.carrier, Origin: s.origin, Destination: s.destination,
		AgreedRateCents: s.agreedRateCents, PromisedDeliveryOn: s.promisedDeliveryOn, DeliveredOn: s.deliveredOn,
	})
	if err != nil {
		return "", err
	}
	// Submit is the path every invoice takes, so the carrier is locked and the history kept.
	if s.repeat {
		earlier := store.Submission{BookingReference: booking, InvoiceNumber: invoiceNumber, InvoiceCents: s.invoiceCents}
		if _, _, err := d.store.Submit(ctx, "demo-"+rand.Text(), earlier); err != nil {
			return "", err
		}
	}
	caseID, _, err := d.store.Submit(ctx, "demo-"+rand.Text(), store.Submission{
		BookingReference: booking, InvoiceNumber: invoiceNumber, InvoiceCents: s.invoiceCents, ExceptionReport: s.report,
	})
	if err != nil {
		return "", err
	}
	d.wake()
	return caseID, nil
}

// CheckReason refuses a reason that is not on the list. An empty one passes here: whether
// a reason is needed depends on the case, and the decision itself decides that.
func (d *Demo) CheckReason(reason string) error {
	reason = strings.TrimSpace(reason)
	if d == nil || reason == "" {
		return nil
	}
	for _, r := range Reasons {
		if r == reason {
			return nil
		}
	}
	return store.InvalidDecisionError{Field: "reason", Problem: "must be one of the listed reasons in the demo"}
}

func nextUTCMidnight(now time.Time) time.Time {
	y, m, day := now.UTC().Date()
	return time.Date(y, m, day+1, 0, 0, 0, 0, time.UTC)
}

// roundUp words a wait in whole minutes, or seconds when it is shorter.
func roundUp(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d seconds", max(1, int((d+time.Second-1)/time.Second)))
	}
	minutes := int((d + time.Minute - 1) / time.Minute)
	if minutes < 120 {
		return fmt.Sprintf("%d minutes", minutes)
	}
	return fmt.Sprintf("%d hours", (minutes+59)/60)
}
