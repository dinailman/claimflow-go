package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/dinailman/claimflow-go/internal/triage"
)

// TriageInput loads the evidence for a case. Only cases with a lower seq count as
// earlier, whatever order workers finish in. Submit locks the carrier before a seq is
// assigned, so every earlier case has already committed and is visible here.
func (s *Store) TriageInput(ctx context.Context, caseID string) (triage.Input, error) {
	var in triage.Input
	err := s.db.QueryRow(ctx, `
		SELECT cs.invoice_cents, b.agreed_rate_cents, b.promised_delivery_on, b.delivered_on,
			coalesce(cs.exception_report, ''),
			coalesce(same_number.id::text, ''), coalesce(same_number.invoice_number, ''),
			coalesce(same_booking.id::text, ''), coalesce(same_booking.invoice_number, '')
		FROM cases cs
		JOIN bookings b ON b.id = cs.booking_id
		LEFT JOIN LATERAL (
			SELECT e.id, e.invoice_number FROM cases e
			WHERE e.carrier_id = cs.carrier_id
				AND e.normalized_invoice_number = cs.normalized_invoice_number AND e.seq < cs.seq
			ORDER BY e.seq LIMIT 1) same_number ON true
		LEFT JOIN LATERAL (
			SELECT e.id, e.invoice_number FROM cases e
			WHERE e.booking_id = cs.booking_id AND e.seq < cs.seq
			ORDER BY e.seq LIMIT 1) same_booking ON true
		WHERE cs.id = $1`, caseID).
		Scan(&in.InvoiceCents, &in.AgreedRateCents, &in.PromisedDeliveryOn, &in.DeliveredOn,
			&in.ExceptionReport,
			&in.SameNumber.ID, &in.SameNumber.InvoiceNumber,
			&in.SameBooking.ID, &in.SameBooking.InvoiceNumber)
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
		for _, flag := range result.Flags {
			_, err := tx.Exec(ctx, `INSERT INTO rule_flags (case_id, kind, detail) VALUES ($1, $2, $3)`,
				job.CaseID, flag.Kind, flag.Detail)
			if err != nil {
				return fmt.Errorf("save %s flag: %w", flag.Kind, err)
			}
		}
		if result.Extraction != nil {
			if err := saveExtraction(ctx, tx, job.CaseID, *result.Extraction); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `
			UPDATE cases SET status = $2, recommendation = $3, recommendation_reason = $4, rules_checked = $5,
				updated_at = now()
			WHERE id = $1`, job.CaseID, AwaitingDecision, result.Recommendation, result.Reason, result.RulesChecked)
		if err != nil {
			return fmt.Errorf("save recommendation: %w", err)
		}
		return recordEvent(ctx, tx, job.CaseID, AuditEvent{
			Kind: "triage_completed", FromStatus: Triaging, ToStatus: AwaitingDecision, Actor: "worker",
			Detail: map[string]any{"recommendation": result.Recommendation, "reason": result.Reason},
		})
	})
}

// saveExtraction leaves the claims NULL when the extraction failed, so that a failure
// cannot be read as a claim with no confidence.
func saveExtraction(ctx context.Context, tx pgx.Tx, caseID string, e triage.Extraction) error {
	var err error
	if e.FailureReason != "" {
		_, err = tx.Exec(ctx, `INSERT INTO extractions (case_id, failure_reason, source) VALUES ($1, $2, NULLIF($3, ''))`,
			caseID, e.FailureReason, e.Source)
	} else {
		_, err = tx.Exec(ctx, `
			INSERT INTO extractions (case_id, category, quoted_clause, quote_verified, confidence, source)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''))`, caseID, e.Category, e.QuotedClause, e.QuoteVerified, e.Confidence, e.Source)
	}
	if err != nil {
		return fmt.Errorf("save extraction: %w", err)
	}
	return nil
}
