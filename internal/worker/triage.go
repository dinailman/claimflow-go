package worker

import (
	"context"

	"github.com/dinailman/claimflow-go/internal/store"
	"github.com/dinailman/claimflow-go/internal/triage"
)

// triageCase gathers the evidence, assesses it and saves the result. No transaction is
// open in between, so slow work here does not hold a database connection.
func (p *Pool) triageCase(ctx context.Context, job store.Job) error {
	in, err := p.store.TriageInput(ctx, job.CaseID)
	if err != nil {
		return err
	}
	return p.store.SaveTriage(ctx, job, triage.Assess(in))
}
