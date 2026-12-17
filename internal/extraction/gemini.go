package extraction

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dinailman/claimflow-go/internal/triage"
)

const provider = "gemini"

// maxResponseBytes is far above any answer that fits in maxOutputTokens.
const maxResponseBytes = 1 << 20

// maxRetryAfter caps the wait a provider can ask for. Attempts are limited, so a case that
// is told to wait longer reaches its reviewer instead of being held for hours.
const maxRetryAfter = 5 * time.Minute

// GeminiConfig is how to reach a model.
type GeminiConfig struct {
	APIKey  string
	BaseURL string
	Model   string
	Timeout time.Duration // for one call
}

// Gemini reads reports with Google's generateContent API, as documented at
// https://ai.google.dev/api/generate-content. One call is one request: it never retries,
// because every request has to be budgeted and recorded by itself.
//
// It is plain HTTP instead of the official SDK, because the SDK hides what this service
// needs (response headers and the raw body) and puts provider text and even the API key
// into its errors. The requests match what the SDK sends.
type Gemini struct {
	cfg   GeminiConfig
	price price
	http  *http.Client
}

// NewGemini returns an error if the model has no known price.
func NewGemini(cfg GeminiConfig) (*Gemini, error) {
	p, ok := listPrices[cfg.Model]
	if !ok {
		return nil, fmt.Errorf("no list price is known for the model %q, so its spending cannot be limited (known: %s)",
			cfg.Model, strings.Join(slices.Sorted(maps.Keys(listPrices)), ", "))
	}
	return &Gemini{cfg: cfg, price: p, http: &http.Client{
		// Following a redirect would send the API key to whatever host it names.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Call describes one request to the model, whether or not it worked.
type Call struct {
	Outcome      string
	InputTokens  int
	OutputTokens int // includes thinking
	// CostMicroUSD is an estimate at list price, in millionths of a dollar. It is the worst
	// case when the provider did not say how many tokens it used.
	CostMicroUSD int64
	Latency      time.Duration
	// Response is the body of a successful response as it arrived. It can repeat parts of the
	// report, so it must not be logged.
	Response []byte
}

// WorstCaseCost is the most that reading this report can cost, in millionths of a dollar.
func (g *Gemini) WorstCaseCost(report string) int64 {
	return g.price.worstCase(report)
}

// Ask sends the report to the model once. The Call is filled in even when it fails.
func (g *Gemini) Ask(ctx context.Context, report string) (triage.Claims, Call, error) {
	call := Call{CostMicroUSD: g.WorstCaseCost(report)}
	started := time.Now()
	claims, failure := g.ask(ctx, report, &call)
	call.Latency = time.Since(started)
	return finish(claims, call, failure)
}

// finish turns the end of a call, live or recorded, into what its caller sees.
func finish(claims triage.Claims, call Call, failure *Failure) (triage.Claims, Call, error) {
	if failure != nil {
		call.Outcome = string(failure.outcome)
		return triage.Claims{}, call, failure.err()
	}
	call.Outcome = string(answered)
	return claims, call, nil
}

func (g *Gemini) ask(ctx context.Context, report string, call *Call) (triage.Claims, *Failure) {
	ctx, cancel := context.WithTimeout(ctx, g.cfg.Timeout)
	defer cancel()
	url := g.cfg.BaseURL + "/v1/models/" + g.cfg.Model + ":generateContent"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(requestBody(report)))
	if err != nil {
		return triage.Claims{}, &Failure{outcome: rejected}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", g.cfg.APIKey) // not in the URL, which errors and proxies repeat

	resp, err := g.http.Do(req)
	if err != nil {
		// Without a connection nothing was sent. Otherwise the provider may have done the
		// work and may bill for it, so the worst case stands.
		if op, ok := errors.AsType[*net.OpError](err); ok && op.Op == "dial" {
			call.CostMicroUSD = 0
		}
		return triage.Claims{}, noAnswer(ctx)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	switch {
	case resp.StatusCode != http.StatusOK:
		call.CostMicroUSD = 0 // Google does not bill 4xx and 5xx responses.
		return triage.Claims{}, httpFailure(resp, body)
	case err != nil:
		return triage.Claims{}, noAnswer(ctx)
	case len(body) > maxResponseBytes:
		return triage.Claims{}, &Failure{outcome: unusable}
	}
	return g.price.readResponse(body, call)
}

// readResponse reads a successful response, live or recorded, and fills in what the call
// used and cost.
func (p price) readResponse(body []byte, call *Call) (triage.Claims, *Failure) {
	call.Response = body
	claims, used, failure := decodeResponse(body)
	if used != nil {
		call.InputTokens, call.OutputTokens = used.input, used.output
		call.CostMicroUSD = p.cost(used.input, used.output)
	}
	return claims, failure
}

// noAnswer says why a request ended without a complete response.
func noAnswer(ctx context.Context) *Failure {
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return &Failure{outcome: timedOut}
	case context.Canceled:
		return &Failure{outcome: interrupted}
	}
	return &Failure{outcome: unavailable}
}

func httpFailure(resp *http.Response, body []byte) *Failure {
	f := &Failure{outcome: rejected, httpStatus: resp.StatusCode}
	switch code := resp.StatusCode; {
	case code == http.StatusTooManyRequests:
		f.outcome = rateLimited
	case code == http.StatusRequestTimeout, code == http.StatusGatewayTimeout:
		f.outcome = timedOut
	case code >= 500:
		f.outcome = unavailable
	}
	f.retryAfter = min(retryAfter(resp.Header, body), maxRetryAfter)
	return f
}

// retryAfter reads the wait from the standard HTTP header, or from the RetryInfo that
// Google APIs can attach to an error. It returns 0 when neither is clearly there. Gemini
// documents neither, so nothing may depend on it.
func retryAfter(header http.Header, body []byte) time.Duration {
	if seconds, err := strconv.ParseUint(header.Get("Retry-After"), 10, 31); err == nil {
		return time.Duration(seconds) * time.Second
	}
	var reply struct {
		Error struct {
			Details []struct {
				Type       string `json:"@type"`
				RetryDelay string `json:"retryDelay"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &reply) != nil {
		return 0
	}
	for _, d := range reply.Error.Details {
		if d.Type == "type.googleapis.com/google.rpc.RetryInfo" {
			if delay, err := time.ParseDuration(d.RetryDelay); err == nil && delay > 0 {
				return delay
			}
		}
	}
	return 0
}

type tokens struct{ input, output int }

// decodeResponse reads the claims out of a successful response. The token counts are nil
// when the response does not state them.
func decodeResponse(body []byte) (triage.Claims, *tokens, *Failure) {
	var reply struct {
		Candidates []struct {
			Content      geminiContent `json:"content"`
			FinishReason string        `json:"finishReason"`
		} `json:"candidates"`
		PromptFeedback struct {
			BlockReason string `json:"blockReason"`
		} `json:"promptFeedback"`
		UsageMetadata *struct {
			PromptTokenCount     int32 `json:"promptTokenCount"`
			CandidatesTokenCount int32 `json:"candidatesTokenCount"`
			ThoughtsTokenCount   int32 `json:"thoughtsTokenCount"`
		} `json:"usageMetadata"`
	}
	if json.Unmarshal(body, &reply) != nil {
		return triage.Claims{}, nil, &Failure{outcome: unusable}
	}
	var used *tokens
	// Counts that make no sense are treated as missing, so they cannot lower the spending.
	if u := reply.UsageMetadata; u != nil && u.PromptTokenCount > 0 && u.CandidatesTokenCount >= 0 && u.ThoughtsTokenCount >= 0 {
		used = &tokens{input: int(u.PromptTokenCount), output: int(u.CandidatesTokenCount) + int(u.ThoughtsTokenCount)}
	}
	if reply.PromptFeedback.BlockReason != "" {
		return triage.Claims{}, used, &Failure{outcome: refused}
	}
	if len(reply.Candidates) == 0 {
		return triage.Claims{}, used, &Failure{outcome: unusable}
	}
	switch reply.Candidates[0].FinishReason {
	case "STOP":
	case "MAX_TOKENS", "CONTINUATION":
		return triage.Claims{}, used, &Failure{outcome: truncated}
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "ESCALATION":
		return triage.Claims{}, used, &Failure{outcome: refused}
	default:
		return triage.Claims{}, used, &Failure{outcome: unusable}
	}
	var text strings.Builder
	for _, part := range reply.Candidates[0].Content.Parts {
		if !part.Thought {
			text.WriteString(part.Text)
		}
	}
	claims, ok := decodeAnswer(text.String())
	if !ok {
		return triage.Claims{}, used, &Failure{outcome: unusable}
	}
	return claims, used, nil
}

// decodeAnswer checks the shape that the schema asked for. Whether the values make sense is
// checked by triage, for every extractor alike.
func decodeAnswer(text string) (triage.Claims, bool) {
	var answer struct {
		QuotedClause *string  `json:"quoted_clause"`
		Category     *string  `json:"category"`
		Confidence   *float64 `json:"confidence"`
	}
	if json.Unmarshal([]byte(text), &answer) != nil ||
		answer.QuotedClause == nil || answer.Category == nil || answer.Confidence == nil {
		return triage.Claims{}, false
	}
	return triage.Claims{Category: *answer.Category, QuotedClause: *answer.QuotedClause, Confidence: *answer.Confidence}, true
}
