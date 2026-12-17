package extraction

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/dinailman/claimflow-go/internal/triage"
)

// Recording is one response of the real model, saved so that it can be read again without
// a key or a network. It names everything that shaped the response, so that one that no
// longer matches the service cannot be mistaken for a current one.
type Recording struct {
	Model        string    `json:"model"`
	Fingerprint  string    `json:"fingerprint"` // see Fingerprint
	ReportSHA256 string    `json:"report_sha256"`
	RecordedAt   time.Time `json:"recorded_at"`
	LatencyMS    int64     `json:"latency_ms"`
	// Response is the body as it arrived. It is a string and not nested JSON, so that saving
	// it changes nothing, even when the model's output is malformed.
	Response string `json:"response"`
}

// NewRecording saves the response of a call about the report. Only a call with a response
// can be recorded: an outage or a rate limit says nothing about the model.
func NewRecording(model, report string, call Call, at time.Time) Recording {
	return Recording{
		Model: model, Fingerprint: Fingerprint(model), ReportSHA256: reportHash(report),
		RecordedAt: at.UTC().Truncate(time.Second), LatencyMS: call.Latency.Milliseconds(),
		Response: string(call.Response),
	}
}

// Replay reads the recorded response exactly as Gemini.Ask reads a live one. An error that
// holds a *Failure is how the model answered, for example by refusing. Any other error means
// that the recording cannot stand in for asking this model about this report.
func (r Recording) Replay(model, report string) (triage.Claims, Call, error) {
	p, known := listPrices[model]
	switch {
	case !known:
		return triage.Claims{}, Call{}, fmt.Errorf("no list price is known for the model %q", model)
	case r.Model != model:
		return triage.Claims{}, Call{}, fmt.Errorf("the recording is stale: it is of the model %q, not %q", r.Model, model)
	case r.Fingerprint != Fingerprint(model):
		return triage.Claims{}, Call{}, errors.New("the recording is stale: the prompt, schema or model settings have changed since")
	case r.ReportSHA256 != reportHash(report):
		return triage.Claims{}, Call{}, errors.New("the recording is stale: the text of the report has changed since")
	case r.Response == "":
		return triage.Claims{}, Call{}, errors.New("the recording holds no response")
	}
	call := Call{CostMicroUSD: p.worstCase(report), Latency: time.Duration(r.LatencyMS) * time.Millisecond}
	claims, failure := p.readResponse([]byte(r.Response), &call)
	return finish(claims, call, failure)
}

func reportHash(report string) string {
	sum := sha256.Sum256([]byte(report))
	return hex.EncodeToString(sum[:])
}
