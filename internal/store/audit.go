package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// AuditEvent is one entry in a case's history. The service can add entries but never
// change them.
type AuditEvent struct {
	Kind       string         `json:"kind"`
	FromStatus Status         `json:"from_status,omitempty"`
	ToStatus   Status         `json:"to_status,omitempty"`
	Actor      string         `json:"actor"`
	Detail     map[string]any `json:"detail,omitempty"`
	OccurredAt time.Time      `json:"occurred_at"` // set by the database
}

// recordEvent takes the transaction that makes the change, so a change and its history
// cannot come apart.
func recordEvent(ctx context.Context, tx pgx.Tx, caseID string, e AuditEvent) error {
	if e.Detail == nil {
		e.Detail = map[string]any{}
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_events (case_id, kind, from_status, to_status, actor, detail)
		VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), $5, $6)`,
		caseID, e.Kind, e.FromStatus, e.ToStatus, e.Actor, e.Detail)
	if err != nil {
		return fmt.Errorf("record %s event: %w", e.Kind, err)
	}
	return nil
}

func (s *Store) auditHistory(ctx context.Context, caseID string) ([]AuditEvent, error) {
	rows, err := s.db.Query(ctx, `
		SELECT kind, coalesce(from_status, ''), coalesce(to_status, ''), actor, detail, occurred_at
		FROM audit_events WHERE case_id = $1 ORDER BY id`, caseID)
	if err != nil {
		return nil, fmt.Errorf("read audit history: %w", err)
	}
	events, err := pgx.CollectRows(rows, pgx.RowToStructByPos[AuditEvent])
	if err != nil {
		return nil, fmt.Errorf("read audit history: %w", err)
	}
	return events, nil
}
