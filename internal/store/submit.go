package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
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

// hash identifies the content of a submission. It is computed from the parsed fields,
// not from the request bytes, so key order and whitespace in the JSON do not matter.
func (sub Submission) hash() []byte {
	canonical, _ := json.Marshal(struct {
		BookingReference string `json:"booking_reference"`
		InvoiceNumber    string `json:"invoice_number"`
		InvoiceCents     int64  `json:"invoice_cents"`
		ExceptionReport  string `json:"exception_report"`
	}(sub))
	sum := sha256.Sum256(canonical)
	return sum[:]
}

// Submit saves a case and its triage job together and returns the case ID. A second
// submission under the same key with the same content creates nothing and returns the
// first case with created false. It returns ErrKeyReused if the content differs, and
// ErrUnknownBooking if the booking does not exist.
func (s *Store) Submit(ctx context.Context, key string, sub Submission) (caseID string, created bool, err error) {
	hash := sub.hash()
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Requests with one key take turns: the later ones wait here until the first has
		// committed, and then find its record instead of failing on the unique key.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
			return fmt.Errorf("lock idempotency key: %w", err)
		}
		var storedHash []byte
		err := tx.QueryRow(ctx, `SELECT case_id::text, request_hash FROM idempotency_keys WHERE key = $1`, key).
			Scan(&caseID, &storedHash)
		if err == nil {
			if !bytes.Equal(storedHash, hash) {
				return ErrKeyReused
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("find idempotency key: %w", err)
		}
		created = true

		// Locking the carrier puts its invoices in one definite order: a case's seq is
		// assigned only after every earlier invoice from that carrier has committed.
		var bookingID, carrierID int64
		err = tx.QueryRow(ctx, `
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
		// Same transaction as the case, so a key never exists without its case.
		if _, err := tx.Exec(ctx, `
			INSERT INTO idempotency_keys (key, request_hash, case_id) VALUES ($1, $2, $3)`,
			key, hash, caseID); err != nil {
			return fmt.Errorf("save idempotency key: %w", err)
		}
		return recordEvent(ctx, tx, caseID, AuditEvent{Kind: "submitted", ToStatus: PendingTriage, Actor: "api"})
	})
	if err != nil {
		return "", false, err
	}
	return caseID, created, nil
}
