package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrUnknownReviewer = errors.New("unknown reviewer")
	ErrUsernameTaken   = errors.New("a reviewer with this username already exists")
	ErrNoSession       = errors.New("no such session")
)

// Reviewer is an account that can decide cases.
type Reviewer struct {
	ID       int64
	Username string
}

// Actor is how the audit history names the reviewer. The prefix keeps any username from
// passing for the worker or the API.
func (r Reviewer) Actor() string { return "reviewer:" + r.Username }

// CreateReviewer adds an account. It connects as the owner because the running service
// has no permission to create reviewers.
func CreateReviewer(ctx context.Context, ownerURL, username, passwordHash string) error {
	conn, err := pgx.Connect(ctx, ownerURL)
	if err != nil {
		return fmt.Errorf("connect as owner: %w", err)
	}
	defer conn.Close(context.WithoutCancel(ctx))
	tag, err := conn.Exec(ctx, `
		INSERT INTO reviewers (username, password_hash) VALUES ($1, $2)
		ON CONFLICT (username) DO NOTHING`, username, passwordHash)
	if err != nil {
		return fmt.Errorf("save reviewer: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrUsernameTaken
	}
	return nil
}

// ReviewerForLogin returns an account and its password hash, or ErrUnknownReviewer.
func (s *Store) ReviewerForLogin(ctx context.Context, username string) (r Reviewer, passwordHash string, err error) {
	err = s.db.QueryRow(ctx, `SELECT id, username, password_hash FROM reviewers WHERE username = $1`, username).
		Scan(&r.ID, &r.Username, &passwordHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return Reviewer{}, "", ErrUnknownReviewer
	}
	if err != nil {
		return Reviewer{}, "", fmt.Errorf("find reviewer: %w", err)
	}
	return r, passwordHash, nil
}

// CreateSession saves a login session under the hash of its token.
func (s *Store) CreateSession(ctx context.Context, tokenHash []byte, reviewerID int64, ttl time.Duration) error {
	// Expired sessions are already refused. Clearing them here keeps the table small
	// without a background task that would keep the database awake.
	if _, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`); err != nil {
		return fmt.Errorf("clear expired sessions: %w", err)
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO sessions (token_hash, reviewer_id, expires_at) VALUES ($1, $2, now() + $3::interval)`,
		tokenHash, reviewerID, ttl)
	if err != nil {
		return fmt.Errorf("save session: %w", err)
	}
	return nil
}

// SessionReviewer returns whose session this is, or ErrNoSession if it ended or expired.
func (s *Store) SessionReviewer(ctx context.Context, tokenHash []byte) (Reviewer, error) {
	var r Reviewer
	err := s.db.QueryRow(ctx, `
		SELECT r.id, r.username FROM sessions s JOIN reviewers r ON r.id = s.reviewer_id
		WHERE s.token_hash = $1 AND s.expires_at > now()`, tokenHash).Scan(&r.ID, &r.Username)
	if errors.Is(err, pgx.ErrNoRows) {
		return Reviewer{}, ErrNoSession
	}
	if err != nil {
		return Reviewer{}, fmt.Errorf("read session: %w", err)
	}
	return r, nil
}

// DeleteSession ends a session. Ending one that does not exist is not an error.
func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}
