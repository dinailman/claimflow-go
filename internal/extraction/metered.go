package extraction

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/dinailman/claimflow-go/internal/store"
	"github.com/dinailman/claimflow-go/internal/triage"
)

// recordTimeout limits how long writing down a finished call may hold up triage.
const recordTimeout = 2 * time.Second

// Metered is the extractor for real calls. It keeps them within the daily budget and
// records each one.
type Metered struct {
	Gemini             *Gemini
	Store              *store.Store
	Log                *slog.Logger
	DailyLimitMicroUSD int64
}

// Extract sets aside the most the call can cost before making it, so that calls made at the
// same time cannot overspend together, and corrects that to the real cost afterwards. If
// the process dies in between, the whole amount stays spent.
func (m Metered) Extract(ctx context.Context, r Request) (triage.Claims, error) {
	reserved, err := m.Store.ReserveLLMBudget(ctx, m.Gemini.WorstCaseCost(r.Report), m.DailyLimitMicroUSD)
	if errors.Is(err, store.ErrBudgetExhausted) {
		return triage.Claims{}, (&Failure{outcome: overBudget}).err()
	}
	if err != nil {
		return triage.Claims{}, err
	}
	claims, call, callErr := m.Gemini.Ask(ctx, r.Report)

	// The call happened, whatever became of the case since. So neither a shutdown nor the end
	// of the lease stops it from being recorded.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	err = m.Store.SettleLLMCall(recordCtx, reserved, r.CaseID, store.LLMCall{
		Attempt: r.Attempt, Provider: provider, Model: m.Gemini.cfg.Model, Outcome: call.Outcome,
		InputTokens: call.InputTokens, OutputTokens: call.OutputTokens,
		CostMicroUSD: call.CostMicroUSD, LatencyMS: int(call.Latency.Milliseconds()),
	})
	if err != nil {
		// The answer is still good, and the budget keeps the higher, reserved amount.
		m.Log.Error("record model call", "case_id", r.CaseID, "attempt", r.Attempt, "error", err)
	}
	return claims, callErr
}
