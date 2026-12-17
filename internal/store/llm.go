package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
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
}

// LLMCalls lists a case's model requests in the order they were made. It is empty for a
// case without a report, and for any case until a real extractor records its requests.
func (s *Store) LLMCalls(ctx context.Context, caseID string) ([]LLMCall, error) {
	var id pgtype.UUID
	if err := id.Scan(caseID); err != nil {
		return nil, ErrUnknownCase
	}
	rows, err := s.db.Query(ctx, `
		SELECT attempt, provider, model, outcome, input_tokens, output_tokens, cost_microusd, latency_ms, created_at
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
