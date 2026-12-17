package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Submission is a carrier invoice to be triaged.
type Submission struct {
	BookingReference string
	InvoiceNumber    string
	InvoiceCents     int64
	ExceptionReport  string // empty when there is none
}

// Submit saves a case and its triage job together and returns the case ID. It returns
// ErrUnknownBooking if the booking does not exist.
func (s *Store) Submit(ctx context.Context, sub Submission) (caseID string, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Locking the carrier puts its invoices in one definite order: a case's seq is
		// assigned only after every earlier invoice from that carrier has committed.
		var bookingID, carrierID int64
		err := tx.QueryRow(ctx, `
			SELECT b.id, c.id FROM bookings b JOIN carriers c ON c.id = b.carrier_id
			WHERE b.reference = $1
			FOR UPDATE OF c`, sub.BookingReference).Scan(&bookingID, &carrierID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownBooking
		}
		if err != nil {
			return fmt.Errorf("find booking: %w", err)
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO cases (booking_id, carrier_id, invoice_number, invoice_cents, exception_report)
			VALUES ($1, $2, $3, $4, NULLIF($5, ''))
			RETURNING id::text`,
			bookingID, carrierID, sub.InvoiceNumber, sub.InvoiceCents, sub.ExceptionReport).Scan(&caseID)
		if err != nil {
			return fmt.Errorf("save case: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO jobs (case_id) VALUES ($1)`, caseID); err != nil {
			return fmt.Errorf("queue job: %w", err)
		}
		return recordEvent(ctx, tx, caseID, AuditEvent{Kind: "submitted", ToStatus: PendingTriage, Actor: "api"})
	})
	return caseID, err
}
