package store

import (
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrUnknownBooking = errors.New("unknown booking")
	ErrUnknownCase    = errors.New("unknown case")
	ErrKeyReused      = errors.New("idempotency key already used for different content")
)

// Store runs queries as the restricted role.
type Store struct {
	db *pgxpool.Pool
}

// New returns a Store that uses db. The caller closes db.
func New(db *pgxpool.Pool) *Store { return &Store{db: db} }
