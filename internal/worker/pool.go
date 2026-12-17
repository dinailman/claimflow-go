// Package worker triages cases in the background.
package worker

import (
	"context"
	"log/slog"
	"time"

	"github.com/dinailman/claimflow-go/internal/store"
)

// leaseDuration is how long a worker may hold a job.
const leaseDuration = time.Minute

// minWait keeps the pool from spinning when a job is due but another process has it locked.
const minWait = 50 * time.Millisecond

// Pool runs a fixed number of workers, which bounds how many cases are triaged at once.
type Pool struct {
	store *store.Store
	log   *slog.Logger
	size  int
	wake  chan struct{}
}

// NewPool returns a pool that does nothing until Run.
func NewPool(st *store.Store, log *slog.Logger, size int) *Pool {
	return &Pool{store: st, log: log, size: size, wake: make(chan struct{}, 1)}
}

// Wake tells the pool that a job is waiting. Call it after the job has committed. It never
// blocks: when the channel is full, the pool is already due to look.
func (p *Pool) Wake() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Run triages cases until ctx is cancelled and returns once current jobs have finished.
//
// One loop claims jobs for all workers. It looks when the service starts, when a case is
// submitted, when a worker finishes, and when the next retry or lease expiry is due.
// Otherwise it sends no queries.
func (p *Pool) Run(ctx context.Context) {
	if p.size == 0 {
		return
	}
	finished := make(chan struct{})
	running := 0
	for ctx.Err() == nil {
		var timer <-chan time.Time
		if running < p.size {
			job, ok, next := p.look(ctx)
			if ok {
				running++
				go func() {
					p.run(ctx, job)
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
	for ; running > 0; running-- {
		<-finished
	}
}

// look claims a due job. If there is none, it returns a timer for when to look again, or a
// nil timer, which never fires, when no job is outstanding.
func (p *Pool) look(ctx context.Context) (job store.Job, ok bool, next <-chan time.Time) {
	job, ok, err := p.store.ClaimJob(ctx, leaseDuration)
	if ok {
		return job, true, nil
	}
	var wait time.Duration
	var due bool
	if err == nil {
		wait, due, err = p.store.NextJobDue(ctx)
	}
	if err != nil {
		if ctx.Err() == nil {
			p.log.Error("look for jobs", "error", err)
		}
		return store.Job{}, false, time.After(time.Second)
	}
	if !due {
		return store.Job{}, false, nil
	}
	return store.Job{}, false, time.After(max(wait, minWait))
}

// run triages one claimed job. Shutdown lets it finish, but never past its lease.
func (p *Pool) run(ctx context.Context, job store.Job) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), leaseDuration)
	defer cancel()
	if err := p.triageCase(ctx, job); err != nil {
		p.log.Error("triage case", "case_id", job.CaseID, "error", err)
		return
	}
	p.log.Info("case triaged", "case_id", job.CaseID)
}
