// Package api is the HTTP interface to the service.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"

	"github.com/dinailman/claimflow-go/internal/auth"
	"github.com/dinailman/claimflow-go/internal/demo"
	"github.com/dinailman/claimflow-go/internal/store"
	"github.com/dinailman/claimflow-go/internal/web"
)

// maxBodyBytes is far above any valid request, whose largest part is an exception report
// of at most 10,000 characters, and far below what could strain the service.
const maxBodyBytes = 128 << 10

// API holds what the handlers need.
type API struct {
	Store *store.Store
	Wake  func() // tells the workers that a job is waiting
	Log   *slog.Logger
	Auth  *auth.Auth
	// MaxReportChars is the longest exception report a submission may carry.
	MaxReportChars int
	// ClientIPHeader is the proxy header that names the client, as in ratelimit.ClientKey.
	ClientIPHeader string
	// Demo is nil unless this is the public demo. In demo mode visitors run samples and
	// cannot submit invoices, and a decision's reason must be one of a fixed list.
	Demo *demo.Demo
}

// Handler routes every endpoint. Handlers live in a file per feature.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	// Deliberately does not touch the database: health probes must not keep it awake.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	})
	mux.HandleFunc("POST /v1/cases", a.submitCase)
	mux.HandleFunc("GET /v1/cases", a.listCases)
	mux.HandleFunc("GET /v1/cases/{id}", a.readCase)
	mux.HandleFunc("POST /v1/login", a.logIn)
	mux.HandleFunc("POST /v1/logout", a.logOut)
	mux.HandleFunc("POST /v1/cases/{id}/decision", a.decideCase)
	mux.HandleFunc("GET /v1/whoami", a.whoami)
	if a.Demo != nil {
		mux.HandleFunc("GET /v1/samples", a.listSamples)
		mux.HandleFunc("POST /v1/samples/{id}", a.runSample)
	}
	// The pages change things too, so they sit behind the same cross-site protection.
	web.New(a.Store, a.Auth, a.Log, a.Demo, a.ClientIPHeader).Routes(mux)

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

// readBody decodes a JSON request body. If it returns false, it has already refused the
// request, with a message that does not quote the decoder's own error.
func (a *API) readBody(w http.ResponseWriter, r *http.Request, into any) bool {
	body := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	// A misspelt optional field would otherwise be dropped without the client knowing.
	body.DisallowUnknownFields()
	err := body.Decode(into)
	if err == nil {
		// Anything after the object would be ignored, so it is refused instead.
		if _, err = body.Token(); err == io.EOF {
			return true
		}
	}
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		a.writeJSON(w, http.StatusRequestEntityTooLarge, errorBody{Error: fmt.Sprintf("the body must be at most %d bytes", maxBodyBytes)})
		return false
	}
	// The JSON is fine and only a value is not, so the field is named like any other problem
	// with the content. The name is empty if the body is not an object at all.
	if wrong, ok := errors.AsType[*json.UnmarshalTypeError](err); ok && wrong.Field != "" {
		problem := "must be a whole number, written in digits and within range"
		if wrong.Type.Kind() == reflect.String {
			problem = "must be text"
		}
		a.writeJSON(w, http.StatusUnprocessableEntity, errorBody{Error: "a field has the wrong type", Fields: map[string]string{wrong.Field: problem}})
		return false
	}
	a.writeJSON(w, http.StatusBadRequest, errorBody{Error: "the body must be one JSON object with only the documented fields"})
	return false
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
