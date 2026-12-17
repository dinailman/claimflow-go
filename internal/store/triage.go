package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/dinailman/claimflow-go/internal/triage"
)

// TriageInput loads the evidence for a case.
func (s *Store) TriageInput(ctx context.Context, caseID string) (triage.Input, error) {
	var in triage.Input
	err := s.db.QueryRow(ctx, `SELECT coalesce(exception_report, '') FROM cases WHERE id = $1`, caseID).
		Scan(&in.ExceptionReport)
	if err != nil {
		return in, fmt.Errorf("load evidence: %w", err)
	}
	return in, nil
}

// SaveTriage stores everything triage concluded and hands the case to the reviewer, all
// or nothing. It returns ErrLeaseLost if the job is no longer the caller's.
func (s *Store) SaveTriage(ctx context.Context, job Job, result triage.Result) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := finishJob(ctx, tx, job); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE cases SET status = $2, recommendation = $3, recommendation_reason = $4, updated_at = now()
			WHERE id = $1`, job.CaseID, AwaitingDecision, result.Recommendation, result.Reason)
		if err != nil {
			return fmt.Errorf("save recommendation: %w", err)
		}
		return recordEvent(ctx, tx, job.CaseID, AuditEvent{
			Kind: "triage_completed", FromStatus: Triaging, ToStatus: AwaitingDecision, Actor: "worker",
			Detail: map[string]any{"recommendation": result.Recommendation, "reason": result.Reason},
		})
	})
}
