package store

import (
	"errors"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrUnknownBooking = errors.New("unknown booking")
	ErrUnknownCase    = errors.New("unknown case")
	ErrKeyReused      = errors.New("idempotency key already used for different content")
)

// parseCaseID turns an ID from a request into the database type. Anything else is not
// the ID of any case.
func parseCaseID(id string) (pgtype.UUID, error) {
	var uuid pgtype.UUID
	if err := uuid.Scan(id); err != nil {
		return uuid, ErrUnknownCase
	}
	return uuid, nil
}

// Store runs queries as the restricted role.
type Store struct {
	db *pgxpool.Pool
}

// New returns a Store that uses db. The caller closes db.
func New(db *pgxpool.Pool) *Store { return &Store{db: db} }
