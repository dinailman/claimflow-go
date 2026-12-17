package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dinailman/claimflow-go/internal/triage"
)

// Status is where a case is in its lifecycle.
type Status string

const (
	PendingTriage    Status = "pending_triage"
	Triaging         Status = "triaging"
	AwaitingDecision Status = "awaiting_decision"
)

// Case is a submitted invoice as readers see it. Optional text is empty when absent.
type Case struct {
	ID                   string                `json:"id"`
	Status               Status                `json:"status"`
	InvoiceNumber        string                `json:"invoice_number"`
	InvoiceCents         int64                 `json:"invoice_cents"`
	ExceptionReport      string                `json:"exception_report,omitempty"`
	Booking              Booking               `json:"booking"`
	RateDifferenceCents  int64                 `json:"rate_difference_cents"` // negative for an undercharge
	RulesChecked         bool                  `json:"rules_checked"`         // false until triaged, or if triage failed first
	RuleFlags            []triage.Flag         `json:"rule_flags"`            // says nothing unless RulesChecked
	Extraction           *triage.Extraction    `json:"extraction,omitempty"`  // absent until triaged, or without a report
	Recommendation       triage.Recommendation `json:"recommendation,omitempty"`
	RecommendationReason string                `json:"recommendation_reason,omitempty"`
	SubmittedAt          time.Time             `json:"submitted_at"`
	AuditHistory         []AuditEvent          `json:"audit_history,omitempty"` // only when reading one case
}

// Booking is what the shipper agreed with the carrier. Dates are YYYY-MM-DD.
type Booking struct {
	Reference          string `json:"reference"`
	Carrier            string `json:"carrier"`
	Origin             string `json:"origin"`
	Destination        string `json:"destination"`
	AgreedRateCents    int64  `json:"agreed_rate_cents"`
	PromisedDeliveryOn string `json:"promised_delivery_on"`
	DeliveredOn        string `json:"delivered_on,omitempty"`
}

// selectCase and scanCase list the same columns in the same order.
const selectCase = `
	SELECT cs.id::text, cs.status, cs.invoice_number, cs.invoice_cents, coalesce(cs.exception_report, ''),
		b.reference, c.name, b.origin, b.destination, b.agreed_rate_cents,
		b.promised_delivery_on::text, coalesce(b.delivered_on::text, ''),
		cs.invoice_cents - b.agreed_rate_cents, cs.rules_checked,
		(SELECT coalesce(jsonb_agg(jsonb_build_object('kind', f.kind, 'detail', f.detail) ORDER BY f.kind), '[]')
			FROM rule_flags f WHERE f.case_id = cs.id),
		(SELECT to_jsonb(e) FROM extractions e WHERE e.case_id = cs.id),
		coalesce(cs.recommendation, ''), coalesce(cs.recommendation_reason, ''), cs.created_at
	FROM cases cs
	JOIN bookings b ON b.id = cs.booking_id
	JOIN carriers c ON c.id = cs.carrier_id`

func scanCase(row pgx.CollectableRow) (Case, error) {
	var c Case
	err := row.Scan(&c.ID, &c.Status, &c.InvoiceNumber, &c.InvoiceCents, &c.ExceptionReport,
		&c.Booking.Reference, &c.Booking.Carrier, &c.Booking.Origin, &c.Booking.Destination, &c.Booking.AgreedRateCents,
		&c.Booking.PromisedDeliveryOn, &c.Booking.DeliveredOn,
		&c.RateDifferenceCents, &c.RulesChecked, &c.RuleFlags, &c.Extraction,
		&c.Recommendation, &c.RecommendationReason, &c.SubmittedAt)
	return c, err
}

// Case reads one case with its audit history. It returns ErrUnknownCase if there is none.
func (s *Store) Case(ctx context.Context, id string) (Case, error) {
	uuid, err := parseCaseID(id)
	if err != nil {
		return Case{}, err
	}
	rows, err := s.db.Query(ctx, selectCase+` WHERE cs.id = $1`, uuid)
	if err != nil {
		return Case{}, fmt.Errorf("read case: %w", err)
	}
	c, err := pgx.CollectExactlyOneRow(rows, scanCase)
	if errors.Is(err, pgx.ErrNoRows) {
		return Case{}, ErrUnknownCase
	}
	if err != nil {
		return Case{}, fmt.Errorf("read case: %w", err)
	}
	// Read after the case, so the history is never behind the status shown with it.
	c.AuditHistory, err = s.auditHistory(ctx, c.ID)
	return c, err
}

// recentCases is how many cases a list shows.
const recentCases = 50

// RecentCases lists the latest cases, newest first.
func (s *Store) RecentCases(ctx context.Context) ([]Case, error) {
	rows, err := s.db.Query(ctx, selectCase+` ORDER BY cs.seq DESC LIMIT $1`, recentCases)
	if err != nil {
		return nil, fmt.Errorf("list cases: %w", err)
	}
	cases, err := pgx.CollectRows(rows, scanCase)
	if err != nil {
		return nil, fmt.Errorf("list cases: %w", err)
	}
	return cases, nil
}
