// Package api is the HTTP interface to the service.
package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	"github.com/dinailman/claimflow-go/internal/auth"
	"github.com/dinailman/claimflow-go/internal/store"
)

// API holds what the handlers need.
type API struct {
	Store *store.Store
	Wake  func() // tells the workers that a job is waiting
	Log   *slog.Logger
	Auth  *auth.Auth
}

// Handler routes every endpoint. Handlers live in a file per feature.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	// Deliberately does not touch the database: health probes must not keep it awake.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	})
	mux.HandleFunc("POST /api/cases", a.submitCase)
	mux.HandleFunc("GET /api/cases", a.listCases)
	mux.HandleFunc("GET /api/cases/{id}", a.readCase)
	mux.HandleFunc("POST /api/login", a.logIn)
	mux.HandleFunc("POST /api/logout", a.logOut)
	mux.HandleFunc("POST /api/cases/{id}/decision", a.decideCase)

	// Browsers attach the session cookie to requests that other sites make, so those are
	// refused. Clients that are not browsers send no origin and are unaffected.
	crossOrigin := http.NewCrossOriginProtection()
	crossOrigin.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		a.writeJSON(w, http.StatusForbidden, errorBody{Error: "requests from other sites are refused"})
	}))
	return crossOrigin.Handler(mux)
}

func (a *API) writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		a.Log.Warn("write response", "error", err)
	}
}

// errorBody is the JSON of every refused request. Fields names the inputs at fault, so
// that a client can show each problem where it belongs.
type errorBody struct {
	Error  string            `json:"error"`
	Fields map[string]string `json:"fields,omitempty"`
}

// internalError logs the cause and tells the caller nothing about it.
func (a *API) internalError(w http.ResponseWriter, r *http.Request, err error) {
	a.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	a.writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal error"})
}
