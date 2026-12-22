package web

import (
	"errors"
	"math"
	"net/http"
	"strconv"

	"github.com/dinailman/claimflow-go/internal/demo"
	"github.com/dinailman/claimflow-go/internal/ratelimit"
)

// runSample starts a sample and sends the visitor to the case, which updates by itself
// while triage runs.
func (p *Pages) runSample(w http.ResponseWriter, r *http.Request) {
	caseID, err := p.demo.Run(r.Context(), r.PathValue("id"), ratelimit.ClientKey(r, p.clientIPHeader))
	if limit, ok := errors.AsType[demo.LimitError](err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(limit.RetryAfter.Seconds()))))
		p.problem(w, r, http.StatusTooManyRequests, "Sample limit reached", limit.Message)
		return
	}
	if errors.Is(err, demo.ErrUnknownSample) {
		p.problem(w, r, http.StatusNotFound, "No such sample", "No sample has this ID. Pick one from the front page.")
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/cases/"+caseID, http.StatusSeeOther)
}
