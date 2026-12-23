package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/dinailman/claimflow-go/internal/triage"
)

// Final statuses. They never change.
const (
	Approved Status = "approved"
	Disputed Status = "disputed"
)

// Decision is a reviewer's final choice. Unlike a recommendation it cannot be manual review.
type Decision string

const (
	DecideApprove Decision = "approve"
	DecideDispute Decision = "dispute"
)

// MaxReasonLength is in characters. A line break is one.
const MaxReasonLength = 2000

var (
	ErrNotTriaged     = errors.New("the case has not been triaged yet")
	ErrAlreadyDecided = errors.New("the case has already been decided")
)

// InvalidDecisionError says which input the reviewer has to correct.
type InvalidDecisionError struct{ Field, Problem string }

func (e InvalidDecisionError) Error() string { return e.Field + ": " + e.Problem }

// Decide records the final decision on a triaged case and returns the case's new status.
// A reason, when given, must be one of allowedReasons unless that is nil. It returns
// ErrUnknownCase, ErrNotTriaged, ErrAlreadyDecided or an InvalidDecisionError if the case
// cannot be decided this way, in that order of precedence.
func (s *Store) Decide(ctx context.Context, caseID string, by Reviewer, decision Decision, reason string, allowedReasons []string) (Status, error) {
	id, err := parseCaseID(caseID)
	if err != nil {
		return "", err
	}
	var final Status
	switch decision {
	case DecideApprove:
		final = Approved
	case DecideDispute:
		final = Disputed
	default:
		return "", InvalidDecisionError{"decision", "must be approve or dispute"}
	}
	// Browsers count a line break as one character and then send two, so a reason that fits
	// the form would be too long here.
	reason = strings.TrimSpace(strings.ReplaceAll(reason, "\r\n", "\n"))
	if utf8.RuneCountInString(reason) > MaxReasonLength {
		return "", InvalidDecisionError{"reason", fmt.Sprintf("must be at most %d characters", MaxReasonLength)}
	}
	// PostgreSQL text can hold neither.
	if !utf8.ValidString(reason) || strings.ContainsRune(reason, 0) {
		return "", InvalidDecisionError{"reason", "contains characters that cannot be stored"}
	}

	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var status Status
		var recommendation triage.Recommendation
		// The lock makes a simultaneous decision wait here and then see this one.
		err := tx.QueryRow(ctx, `SELECT status, coalesce(recommendation, '') FROM cases WHERE id = $1 FOR UPDATE`, id).
			Scan(&status, &recommendation)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownCase
		}
		if err != nil {
			return fmt.Errorf("lock case: %w", err)
		}
		switch status {
		case AwaitingDecision:
		case Approved, Disputed:
			return ErrAlreadyDecided
		default:
			return ErrNotTriaged
		}

		if allowedReasons != nil && reason != "" && !slices.Contains(allowedReasons, reason) {
			return InvalidDecisionError{"reason", "must be one of the listed reasons: " + strings.Join(allowedReasons, "; ")}
		}
		follows := string(decision) == string(recommendation)
		if !follows && reason == "" {
			return InvalidDecisionError{"reason", "is required unless you follow an approve or dispute recommendation"}
		}
		_, err = tx.Exec(ctx, `
			UPDATE cases SET status = $2, decided_by = $3, decided_at = now(),
				decision_reason = NULLIF($4, ''), updated_at = now()
			WHERE id = $1`, id, final, by.ID, reason)
		if err != nil {
			return fmt.Errorf("save decision: %w", err)
		}
		return recordEvent(ctx, tx, caseID, AuditEvent{
			Kind: "decided", FromStatus: AwaitingDecision, ToStatus: final,
			Actor: by.Actor(),
			Detail: map[string]any{
				"recommendation": recommendation,
				"decision":       decision,
				"reason":         reason,
				// Manual review recommends neither choice, so it cannot be overridden.
				"override": !follows && recommendation != triage.ManualReview,
			},
		})
	})
	if err != nil {
		return "", err
	}
	return final, nil
}
