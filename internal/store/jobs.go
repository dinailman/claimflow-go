package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrLeaseLost means the job no longer belongs to the worker that claimed it.
var ErrLeaseLost = errors.New("lease lost")

// Job is a claimed triage job. Only the holder of its lease token may finish it.
type Job struct {
	ID         int64
	CaseID     string
	LeaseToken string
}

// ClaimJob leases the next ready job to the caller and marks its case as being triaged.
// It returns false when nothing is ready.
func (s *Store) ClaimJob(ctx context.Context, lease time.Duration) (job Job, ok bool, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// SKIP LOCKED lets workers claim different jobs at once instead of queueing for
		// the same one.
		err := tx.QueryRow(ctx, `
			UPDATE jobs SET state = 'leased', attempts = attempts + 1,
				lease_token = gen_random_uuid(), lease_expires_at = now() + $1::interval
			WHERE id = (
				SELECT id FROM jobs WHERE state = 'ready' AND run_at <= now()
				ORDER BY run_at, id LIMIT 1
				FOR UPDATE SKIP LOCKED)
			RETURNING id, case_id::text, lease_token::text`, lease).Scan(&job.ID, &job.CaseID, &job.LeaseToken)
		if err != nil {
			return err
		}
		ok = true
		if _, err := tx.Exec(ctx, `UPDATE cases SET status = $2, updated_at = now() WHERE id = $1`, job.CaseID, Triaging); err != nil {
			return err
		}
		return recordEvent(ctx, tx, job.CaseID, AuditEvent{
			Kind: "triage_started", FromStatus: PendingTriage, ToStatus: Triaging, Actor: "worker",
		})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, fmt.Errorf("claim job: %w", err)
	}
	return job, ok, nil
}

// finishJob marks a job done inside the transaction that saves its result, so a worker
// that lost its lease saves nothing.
func finishJob(ctx context.Context, tx pgx.Tx, job Job) error {
	tag, err := tx.Exec(ctx, `
		UPDATE jobs SET state = 'done', lease_token = NULL, lease_expires_at = NULL
		WHERE id = $1 AND lease_token = $2`, job.ID, job.LeaseToken)
	if err != nil {
		return fmt.Errorf("finish job: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}
