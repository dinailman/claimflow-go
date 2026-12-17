package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrLeaseLost means the job no longer belongs to the worker that claimed it.
var ErrLeaseLost = errors.New("lease lost")

// Job is a claimed triage job. Only the holder of its lease token may finish it.
type Job struct {
	ID         int64
	CaseID     string
	LeaseToken string
	Attempt    int // how many times the job has been claimed, this time included
}

// ClaimJob leases the next due job to the caller and marks its case as being triaged. A
// job is due when it is ready, or when the worker that held it let its lease expire. It
// returns false when nothing is due.
//
// Leases are compared using the database clock only, so workers need not agree on the time.
func (s *Store) ClaimJob(ctx context.Context, lease time.Duration) (job Job, ok bool, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// SKIP LOCKED lets workers claim different jobs at once instead of queueing for
		// the same one. Attempts count here rather than on failure, so that a job which
		// kills its process every time is counted too.
		err := tx.QueryRow(ctx, `
			UPDATE jobs SET state = 'leased', attempts = attempts + 1,
				lease_token = gen_random_uuid(), lease_expires_at = now() + $1::interval
			WHERE id = (
				SELECT id FROM jobs
				WHERE (state = 'ready' AND run_at <= now()) OR (state = 'leased' AND lease_expires_at <= now())
				ORDER BY run_at, id LIMIT 1
				FOR UPDATE SKIP LOCKED)
			RETURNING id, case_id::text, lease_token::text, attempts`, lease).
			Scan(&job.ID, &job.CaseID, &job.LeaseToken, &job.Attempt)
		if err != nil {
			return err
		}
		ok = true
		tag, err := tx.Exec(ctx, `UPDATE cases SET status = $2, updated_at = now() WHERE id = $1 AND status = $3`,
			job.CaseID, Triaging, PendingTriage)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil // An earlier attempt already moved the case to triaging.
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

// NextJobDue returns how long until a job can be claimed: a waiting job reaching its time
// or a lease expiring. It returns false when every job is done.
func (s *Store) NextJobDue(ctx context.Context) (wait time.Duration, ok bool, err error) {
	var due *time.Duration
	// least ignores NULLs, so this is NULL only when there is no unfinished job.
	err = s.db.QueryRow(ctx, `
		SELECT least(
			(SELECT min(run_at) FROM jobs WHERE state = 'ready'),
			(SELECT min(lease_expires_at) FROM jobs WHERE state = 'leased')) - now()`).Scan(&due)
	if err != nil {
		return 0, false, fmt.Errorf("find next job: %w", err)
	}
	if due == nil {
		return 0, false, nil
	}
	return *due, true, nil
}

// RetryJob gives up the lease after a failed attempt and makes the job due again after
// delay. It returns ErrLeaseLost if the job is no longer the caller's.
func (s *Store) RetryJob(ctx context.Context, job Job, delay time.Duration) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE jobs SET state = 'ready', run_at = now() + $3::interval, lease_token = NULL, lease_expires_at = NULL
		WHERE id = $1 AND lease_token = $2`, job.ID, job.LeaseToken, delay)
	return leaseHeld(tag, err, "retry job")
}

// ReleaseJob undoes a claim that the service had no time to finish, so it does not count as
// an attempt. It returns ErrLeaseLost if the job is no longer the caller's.
func (s *Store) ReleaseJob(ctx context.Context, job Job) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE jobs SET state = 'ready', attempts = attempts - 1, lease_token = NULL, lease_expires_at = NULL
		WHERE id = $1 AND lease_token = $2`, job.ID, job.LeaseToken)
	return leaseHeld(tag, err, "release job")
}

// finishJob marks a job done inside the transaction that saves its result, so a worker
// that lost its lease saves nothing.
func finishJob(ctx context.Context, tx pgx.Tx, job Job) error {
	tag, err := tx.Exec(ctx, `
		UPDATE jobs SET state = 'done', lease_token = NULL, lease_expires_at = NULL
		WHERE id = $1 AND lease_token = $2`, job.ID, job.LeaseToken)
	return leaseHeld(tag, err, "finish job")
}

// leaseHeld turns an update that matched no lease token into ErrLeaseLost.
func leaseHeld(tag pgconn.CommandTag, err error, action string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}
