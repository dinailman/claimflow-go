package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrSampleLimitReached means that today's samples are used up.
var ErrSampleLimitReached = errors.New("the daily limit of sample runs is reached")

// NewBooking is a booking made for one run of a demo sample.
type NewBooking struct {
	Reference          string
	CarrierCode        string
	Origin             string
	Destination        string
	AgreedRateCents    int64
	PromisedDeliveryOn time.Time
	DeliveredOn        *time.Time
}

// CreateBooking adds a booking for a seeded carrier. The service never creates bookings for
// submissions: only a demo sample does, so that each run has a booking of its own.
func (s *Store) CreateBooking(ctx context.Context, b NewBooking) error {
	tag, err := s.db.Exec(ctx, `
		INSERT INTO bookings (reference, carrier_id, origin, destination, agreed_rate_cents, promised_delivery_on, delivered_on)
		SELECT $1, c.id, $3, $4, $5, $6, $7 FROM carriers c WHERE c.code = $2`,
		b.Reference, b.CarrierCode, b.Origin, b.Destination, b.AgreedRateCents, b.PromisedDeliveryOn, b.DeliveredOn)
	if err != nil {
		return fmt.Errorf("create booking: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("create booking: no carrier has the code %q", b.CarrierCode)
	}
	return nil
}

// ReserveSampleRun counts a run of the sample against today's limit, or returns
// ErrSampleLimitReached. Days are UTC by the database clock. The count is the table's rows,
// so it survives a restart of the service. The lock makes simultaneous runs take turns, so
// that they cannot both take the last one.
func (s *Store) ReserveSampleRun(ctx context.Context, sample string, dailyLimit int) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('sample_runs'))`); err != nil {
			return fmt.Errorf("lock sample runs: %w", err)
		}
		var today int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM sample_runs WHERE day = (now() AT TIME ZONE 'UTC')::date`).Scan(&today)
		if err != nil {
			return fmt.Errorf("count sample runs: %w", err)
		}
		if today >= dailyLimit {
			return ErrSampleLimitReached
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sample_runs (sample) VALUES ($1)`, sample); err != nil {
			return fmt.Errorf("save sample run: %w", err)
		}
		return nil
	})
}
