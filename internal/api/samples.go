package api

import (
	"errors"
	"math"
	"net/http"
	"strconv"

	"github.com/dinailman/claimflow-go/internal/demo"
	"github.com/dinailman/claimflow-go/internal/ratelimit"
)

type sampleView struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	// Source says whether the extraction is recorded or simulated.
	Source string `json:"source"`
}

func (a *API) listSamples(w http.ResponseWriter, _ *http.Request) {
	list := []sampleView{}
	for _, s := range a.Demo.Samples {
		list = append(list, sampleView{ID: s.ID, Title: s.Title, Summary: s.Summary, Source: s.Source})
	}
	a.writeJSON(w, http.StatusOK, struct {
		Samples []sampleView `json:"samples"`
	}{list})
}

func (a *API) runSample(w http.ResponseWriter, r *http.Request) {
	caseID, err := a.Demo.Run(r.Context(), r.PathValue("id"), ratelimit.ClientKey(r, a.ClientIPHeader))
	if limit, ok := errors.AsType[demo.LimitError](err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(limit.RetryAfter.Seconds()))))
		a.writeJSON(w, http.StatusTooManyRequests, errorBody{Error: limit.Message})
		return
	}
	if errors.Is(err, demo.ErrUnknownSample) {
		a.writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	w.Header().Set("Location", "/v1/cases/"+caseID)
	a.writeJSON(w, http.StatusAccepted, submitResponse{ID: caseID})
}

// addressHeaders are the headers in which a proxy may pass on a visitor's address.
var addressHeaders = []string{"CF-Connecting-IP", "True-Client-IP", "X-Forwarded-For", "X-Real-IP", "X-Envoy-External-Address"}

// whoami says which client the limits count a request for, and which address headers the
// request arrived with. The owner reads it on the live site, with and without forged
// headers, to learn which header the proxies set and whether it can be trusted before
// setting CLIENT_IP_HEADER. Each caller sees only their own request's headers.
func (a *API) whoami(w http.ResponseWriter, r *http.Request) {
	headers := map[string][]string{}
	for _, name := range addressHeaders {
		if values := r.Header.Values(name); len(values) > 0 {
			headers[name] = values
		}
	}
	a.writeJSON(w, http.StatusOK, struct {
		Client  string              `json:"client"`
		Headers map[string][]string `json:"headers"`
	}{ratelimit.ClientKey(r, a.ClientIPHeader), headers})
}
