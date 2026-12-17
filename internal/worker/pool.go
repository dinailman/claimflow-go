// Package worker triages cases in the background.
package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/dinailman/claimflow-go/internal/backoff"
	"github.com/dinailman/claimflow-go/internal/extraction"
	"github.com/dinailman/claimflow-go/internal/store"
	"github.com/dinailman/claimflow-go/internal/triage"
)

// minWait keeps the pool from spinning when a job is due but another process has it locked.
const minWait = 50 * time.Millisecond

// Config holds the limits a pool works within.
type Config struct {
	Workers     int           // how many cases are triaged at once; 0 leaves every case pending
	Lease       time.Duration // how long a worker may hold a job
	MaxAttempts int           // how often a case is tried before it goes to manual review
	RetryDelay  time.Duration // the first delay after a failure; later ones double
	Shutdown    time.Duration // how long Run may take to return once it is told to stop
}

// workTime is the part of a limit spent on triage. The rest is kept for recording how the
// attempt ended while the lease is still held.
func workTime(limit time.Duration) time.Duration { return limit * 3 / 4 }

// Pool runs a fixed number of workers, which bounds how many cases are triaged at once.
type Pool struct {
	store     *store.Store
	log       *slog.Logger
	cfg       Config
	rules     triage.Rules
	wake      chan struct{}
	extractor extraction.Extractor

	// failedLooks counts database errors in a row while looking for jobs.
	failedLooks int
}

// NewPool returns a pool that does nothing until Run.
func NewPool(st *store.Store, log *slog.Logger, cfg Config, rules triage.Rules, extractor extraction.Extractor) *Pool {
	return &Pool{store: st, log: log, cfg: cfg, rules: rules, extractor: extractor, wake: make(chan struct{}, 1)}
}

// Wake tells the pool that a job is waiting. Call it after the job has committed. It never
// blocks: when the channel is full, the pool is already due to look.
func (p *Pool) Wake() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Run triages cases until ctx is cancelled. It then claims nothing more and returns once
// current jobs have finished, or have been released because the shutdown limit is near.
//
// One loop claims jobs for all workers. It looks when the service starts, when a case is
// submitted, when a worker finishes, and when the next retry or lease expiry is due.
// Otherwise it sends no queries.
func (p *Pool) Run(ctx context.Context) {
	if p.cfg.Workers == 0 {
		return
	}
	// Jobs outlive ctx, so shutdown can let them finish. Ending work before recording
	// leaves time to release a job instead of holding it until its lease expires.
	recordCtx, stopRecording := context.WithCancel(context.WithoutCancel(ctx))
	defer stopRecording()
	workCtx, stopWork := context.WithCancel(recordCtx)
	defer stopWork()

	finished := make(chan struct{})
	running := 0
	for ctx.Err() == nil {
		var timer <-chan time.Time
		if running < p.cfg.Workers {
			// Read before the claim, so deadlines counted from it fall before the lease ends.
			claimedAt := time.Now()
			job, ok, next := p.look(ctx)
			if ok {
				running++
				go func() {
					p.run(recordCtx, workCtx, job, claimedAt)
					finished <- struct{}{}
				}()
				continue
			}
			timer = next
		}
		select {
		case <-ctx.Done():
		case <-p.wake:
		case <-timer:
		case <-finished:
			running--
		}
	}

	defer time.AfterFunc(workTime(p.cfg.Shutdown), stopWork).Stop()
	defer time.AfterFunc(p.cfg.Shutdown, stopRecording).Stop()
	for ; running > 0; running-- {
		<-finished
	}
}

// look claims a due job. If there is none, it returns a timer for when to look again, or a
// nil timer, which never fires, when no job is outstanding.
func (p *Pool) look(ctx context.Context) (job store.Job, ok bool, next <-chan time.Time) {
	// A claim that takes longer than this would leave no time to use the lease.
	ctx, cancel := context.WithTimeout(ctx, workTime(p.cfg.Lease))
	defer cancel()
	job, ok, err := p.store.ClaimJob(ctx, p.cfg.Lease)
	if ok {
		p.failedLooks = 0
		return job, true, nil
	}
	var wait time.Duration
	var due bool
	if err == nil {
		wait, due, err = p.store.NextJobDue(ctx)
	}
	if err != nil {
		if !errors.Is(ctx.Err(), context.Canceled) {
			p.log.Error("look for jobs", "error", err)
		}
		p.failedLooks++
		return store.Job{}, false, time.After(backoff.Delay(p.cfg.RetryDelay, p.failedLooks))
	}
	p.failedLooks = 0
	if !due {
		return store.Job{}, false, nil
	}
	return store.Job{}, false, time.After(max(wait, minWait))
}

// run triages one claimed job and records how it ended. If even that fails, the lease
// expires and the job is claimed again.
func (p *Pool) run(recordCtx, workCtx context.Context, job store.Job, claimedAt time.Time) {
	recordCtx, cancel := context.WithDeadline(recordCtx, claimedAt.Add(p.cfg.Lease))
	defer cancel()
	workCtx, cancelWork := context.WithDeadline(workCtx, claimedAt.Add(workTime(p.cfg.Lease)))
	defer cancelWork()
	log := p.log.With("case_id", job.CaseID, "attempt", job.Attempt)

	err := p.attempt(workCtx, job)
	switch {
	case err == nil:
		log.Info("case triaged")
		return
	case errors.Is(err, store.ErrLeaseLost):
		log.Warn("another worker took the job over, so this result was dropped")
		return
	case errors.Is(workCtx.Err(), context.Canceled): // by shutdown; running out of time is DeadlineExceeded
		log.Info("shutting down, releasing the case for the next start")
		err = p.store.ReleaseJob(recordCtx, job)
	case job.Attempt >= p.cfg.MaxAttempts || backoff.IsPermanent(err):
		log.Error("triage failed, sending the case to manual review", "error", err)
		err = p.store.SaveTriage(recordCtx, job, p.gaveUp(recordCtx, job))
	default:
		delay := max(backoff.Delay(p.cfg.RetryDelay, job.Attempt), extraction.RetryAfter(err))
		log.Warn("triage failed, will retry", "delay", delay, "error", err)
		err = p.store.RetryJob(recordCtx, job, delay)
	}
	if err != nil {
		log.Error("record unfinished triage", "error", err)
	}
}

// attempt triages the case unless every attempt was already used. That happens when the
// process died during the last one and could not report it.
func (p *Pool) attempt(ctx context.Context, job store.Job) error {
	if job.Attempt > p.cfg.MaxAttempts {
		return errors.New("the last attempt never reported a result")
	}
	return p.triageCase(ctx, job)
}

// gaveUp is the result for a case that could not be triaged. It leaves the error out,
// because the reason is shown to reviewers.
func (p *Pool) gaveUp(ctx context.Context, job store.Job) triage.Result {
	result := triage.Result{
		Recommendation: triage.ManualReview,
		Reason: fmt.Sprintf("Automatic triage failed on attempt %d of %d.",
			min(job.Attempt, p.cfg.MaxAttempts), p.cfg.MaxAttempts),
	}
	// Reviewers still get the rule flags where they can be computed. One claim past the last
	// attempt covers a job that crashed. If that fails too, the next claim saves the case
	// without them, because nothing may keep it from its reviewer.
	if job.Attempt <= p.cfg.MaxAttempts+1 {
		if in, err := p.store.TriageInput(ctx, job.CaseID); err == nil {
			if in.ExceptionReport != "" {
				in.ExtractionFailure = "Automatic triage failed before the report could be used."
			}
			evidence := p.rules.Assess(in)
			result.RulesChecked, result.Flags, result.Extraction = evidence.RulesChecked, evidence.Flags, evidence.Extraction
			// A repeated invoice number is proof enough by itself. Any other finding could look
			// different with the evidence that is missing, so it stays a manual review.
			if slices.ContainsFunc(evidence.Flags, func(f triage.Flag) bool { return f.Kind == triage.ExactDuplicate }) {
				result.Recommendation = triage.Dispute
				result.Reason = "This carrier already sent an invoice with the same number. " + result.Reason
			}
			return result
		}
	}
	result.Reason += " The results of the rule checks are missing."
	return result
}
