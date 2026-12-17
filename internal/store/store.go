package store

import (
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store runs queries as the restricted role.
type Store struct {
	db *pgxpool.Pool
}

// New returns a Store that uses db. The caller closes db.
func New(db *pgxpool.Pool) *Store { return &Store{db: db} }
