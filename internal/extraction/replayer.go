package extraction

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/dinailman/claimflow-go/internal/backoff"
	"github.com/dinailman/claimflow-go/internal/store"
	"github.com/dinailman/claimflow-go/internal/triage"
)

// Providers of the calls that a Replayer records, in place of "gemini".
const (
	ProviderRecorded  = "recorded"
	ProviderSimulated = "simulated"
)

// NoModelAsked ends every description of an answer that no live model gave.
const NoModelAsked = "No model was asked."

// simulatedTimeoutLatency is what a timeout looks like in the usage table: the time the
// service waits for a model by default.
const simulatedTimeoutLatency = 15 * time.Second

// Replayer is the extractor of the public demo. It reads a report by repeating the
// answer that the real model once gave to exactly that report, so a visitor causes no live
// call and needs no key. It never guesses: a report without a recording is an error.
type Replayer struct {
	model      string               // the one the service is configured for
	recordings map[string]Recording // by the hash of the report
	timeouts   map[string]bool      // by the hash of the report
	// Store and Log are optional. With a Store each replay is recorded as a call of its own
	// kind, so that the case page can say that no live model was used.
	Store *store.Store
	Log   *slog.Logger
}

// NewReplayer answers reports from recordings of model. For each report in
// simulatedTimeouts it pretends instead that the model took too long, to show what a
// reviewer sees then.
func NewReplayer(model string, recordings []Recording, simulatedTimeouts []string) *Replayer {
	r := &Replayer{model: model, recordings: map[string]Recording{}, timeouts: map[string]bool{}}
	for _, rec := range recordings {
		r.recordings[rec.ReportSHA256] = rec
	}
	for _, report := range simulatedTimeouts {
		r.timeouts[reportHash(report)] = true
	}
	return r
}

// Extract returns the recorded answer, or an error that no retry can fix.
func (r *Replayer) Extract(ctx context.Context, req Request) (triage.Claims, error) {
	claims, call, err := r.read(req.Report)
	if call != nil {
		r.record(ctx, req, *call)
	}
	return claims, err
}

// Check reports whether the report would be read from a recorded answer. A report with a
// simulated timeout passes: that is how it is meant to end.
func (r *Replayer) Check(report string) error {
	if r.timeouts[reportHash(report)] {
		return nil
	}
	_, _, err := r.read(report)
	return err
}

// Recording is the recording that answers the report, if there is one.
func (r *Replayer) Recording(report string) (Recording, bool) {
	rec, ok := r.recordings[reportHash(report)]
	return rec, ok
}

// RecordedSource is how an answer taken from a recording is described wherever it is shown.
func RecordedSource(model string, at time.Time) string {
	return "Replayed, recorded from " + model + " on " + at.UTC().Format(time.DateOnly)
}

// read returns what a call about the report would be recorded as, or nil if no call was
// replayed.
func (r *Replayer) read(report string) (triage.Claims, *store.LLMCall, error) {
	key := reportHash(report)
	if r.timeouts[key] {
		failure := &Failure{outcome: timedOut, simulated: true}
		return triage.Claims{}, &store.LLMCall{
			Provider: ProviderSimulated, Outcome: string(failure.outcome), LatencyMS: int(simulatedTimeoutLatency.Milliseconds()),
		}, backoff.Permanent(failure)
	}
	rec, ok := r.recordings[key]
	if !ok {
		return triage.Claims{}, nil, backoff.Permanent(errors.New("the demo has no recorded answer for this report"))
	}
	claims, call, err := rec.Replay(r.model, report)
	if _, isFailure := errors.AsType[*Failure](err); err != nil && !isFailure {
		return triage.Claims{}, nil, backoff.Permanent(err) // stale or damaged, so no call was replayed
	}
	claims.Source = RecordedSource(rec.Model, rec.RecordedAt)
	recordedAt := rec.RecordedAt
	return claims, &store.LLMCall{
		Provider: ProviderRecorded, Model: rec.Model, Outcome: call.Outcome,
		InputTokens: call.InputTokens, OutputTokens: call.OutputTokens, CostMicroUSD: call.CostMicroUSD,
		LatencyMS: int(call.Latency.Milliseconds()), RecordedAt: &recordedAt,
	}, err
}

// record is best effort: the answer is good even if the usage table misses a row.
func (r *Replayer) record(ctx context.Context, req Request, call store.LLMCall) {
	if r.Store == nil {
		return
	}
	call.Attempt = req.Attempt
	if call.Model == "" {
		call.Model = "none"
	}
	if err := r.Store.RecordLLMCall(context.WithoutCancel(ctx), req.CaseID, call); err != nil && r.Log != nil {
		r.Log.Error("record replayed call", "case_id", req.CaseID, "error", err)
	}
}
