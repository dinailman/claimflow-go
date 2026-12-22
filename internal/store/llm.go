package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// LLMCall is one request to a model about a case.
type LLMCall struct {
	Attempt      int
	Provider     string
	Model        string
	Outcome      string
	InputTokens  int
	OutputTokens int
	// CostMicroUSD is an estimate at list price, in millionths of a dollar.
	CostMicroUSD int64
	LatencyMS    int
	At           time.Time
	// RecordedAt is when the real model gave the answer that a replayed call repeats. It is
	// nil for a live call.
	RecordedAt *time.Time
}

// RecordLLMCall saves a call that cost no money and needed no budget, because it replayed
// a recording or was simulated.
func (s *Store) RecordLLMCall(ctx context.Context, caseID string, c LLMCall) error {
	if err := insertLLMCall(ctx, s.db, caseID, c); err != nil {
		return fmt.Errorf("record model call: %w", err)
	}
	return nil
}

// execer is a pool or a transaction.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func insertLLMCall(ctx context.Context, db execer, caseID string, c LLMCall) error {
	_, err := db.Exec(ctx, `
		INSERT INTO llm_calls (case_id, attempt, provider, model, outcome, input_tokens, output_tokens, cost_microusd, latency_ms, recorded_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		caseID, c.Attempt, c.Provider, c.Model, c.Outcome, c.InputTokens, c.OutputTokens, c.CostMicroUSD, c.LatencyMS, c.RecordedAt)
	return err
}

// LLMCalls lists a case's model requests in the order they were made. It is empty for a
// case without a report and for one read by the fake extractor.
func (s *Store) LLMCalls(ctx context.Context, caseID string) ([]LLMCall, error) {
	id, err := parseCaseID(caseID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `
		SELECT attempt, provider, model, outcome, input_tokens, output_tokens, cost_microusd, latency_ms, created_at, recorded_at
		FROM llm_calls WHERE case_id = $1 ORDER BY id`, id)
	if err != nil {
		return nil, fmt.Errorf("read model usage: %w", err)
	}
	calls, err := pgx.CollectRows(rows, pgx.RowToStructByPos[LLMCall])
	if err != nil {
		return nil, fmt.Errorf("read model usage: %w", err)
	}
	return calls, nil
}
