// Package worker triages cases in the background.
package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/dinailman/claimflow-go/internal/extraction"
	"github.com/dinailman/claimflow-go/internal/store"
	"github.com/dinailman/claimflow-go/internal/triage"
)

// leaseDuration is how long a worker may hold a job.
const leaseDuration = time.Minute

// Pool runs a fixed number of workers, which bounds how many cases are triaged at once.
type Pool struct {
	store *store.Store
	log   *slog.Logger
	size  int
	rules triage.Rules
	wake  chan struct{}

	extractor extraction.Extractor
}

// NewPool returns a pool that does nothing until Run.
func NewPool(st *store.Store, log *slog.Logger, size int, rules triage.Rules, extractor extraction.Extractor) *Pool {
	// One slot per worker, so a burst of submissions can wake them all.
	return &Pool{store: st, log: log, size: size, rules: rules, extractor: extractor, wake: make(chan struct{}, size)}
}

// Wake tells an idle worker that a job is waiting. Call it after the job has committed.
// It never blocks: when the channel is full, a worker is already due to look.
func (p *Pool) Wake() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Run triages cases until ctx is cancelled and returns once current jobs have finished.
func (p *Pool) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for range p.size {
		wg.Go(func() { p.work(ctx) })
	}
	wg.Wait()
}

// work empties the queue, then sleeps until woken. It empties the queue first because
// jobs may be left over from before the service started.
func (p *Pool) work(ctx context.Context) {
	for {
		p.drain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
		}
	}
}

func (p *Pool) drain(ctx context.Context) {
	for ctx.Err() == nil {
		job, ok, err := p.store.ClaimJob(ctx, leaseDuration)
		if err != nil {
			if ctx.Err() == nil {
				p.log.Error("claim job", "error", err)
			}
			return
		}
		if !ok {
			return
		}
		p.run(ctx, job)
	}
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
