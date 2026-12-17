package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrBudgetExhausted means that a call could take the day's spending over the limit.
var ErrBudgetExhausted = errors.New("daily model budget exhausted")

// BudgetReservation is money set aside for one model call, in millionths of a dollar.
type BudgetReservation struct {
	day      time.Time
	microUSD int64
}

// ReserveLLMBudget counts amount as spent today, or returns ErrBudgetExhausted if that
// would exceed dailyLimit. One statement checks and adds, and it locks the day's row, so
// simultaneous calls cannot both take the last of the budget.
//
// Days are UTC by the database clock, whatever the time zone of the service or the database.
func (s *Store) ReserveLLMBudget(ctx context.Context, amount, dailyLimit int64) (BudgetReservation, error) {
	r := BudgetReservation{microUSD: amount}
	err := s.db.QueryRow(ctx, `
		INSERT INTO llm_budget_days AS d (day, spent_microusd)
		SELECT (now() AT TIME ZONE 'UTC')::date, $1::bigint WHERE $1::bigint <= $2::bigint
		ON CONFLICT (day) DO UPDATE SET spent_microusd = d.spent_microusd + excluded.spent_microusd
			WHERE d.spent_microusd + excluded.spent_microusd <= $2::bigint
		RETURNING day`, amount, dailyLimit).Scan(&r.day)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrBudgetExhausted
	}
	if err != nil {
		return r, fmt.Errorf("reserve model budget: %w", err)
	}
	return r, nil
}

// FinishedLLMCall is a model call to record. Attempt numbers can repeat, because an attempt
// interrupted by a shutdown is not counted.
type FinishedLLMCall struct {
	CaseID       string
	Attempt      int
	Provider     string
	Model        string
	Outcome      string
	InputTokens  int64
	OutputTokens int64
	CostMicroUSD int64 // an estimate at list price
	Latency      time.Duration
}

// SettleLLMCall records a call and replaces its reservation with what it cost. The cost
// counts for the day on which it was reserved, even if the call ended after midnight.
//
// It does not depend on the job's lease: a call that was made was also paid for.
func (s *Store) SettleLLMCall(ctx context.Context, r BudgetReservation, c FinishedLLMCall) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO llm_calls (case_id, attempt, provider, model, outcome, input_tokens, output_tokens, cost_microusd, latency_ms)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			c.CaseID, c.Attempt, c.Provider, c.Model, c.Outcome, c.InputTokens, c.OutputTokens, c.CostMicroUSD, c.Latency.Milliseconds())
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE llm_budget_days SET spent_microusd = spent_microusd - $2 + $3 WHERE day = $1`,
			r.day, r.microUSD, c.CostMicroUSD)
		return err
	})
	if err != nil {
		return fmt.Errorf("settle model call: %w", err)
	}
	return nil
}
