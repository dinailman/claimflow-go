package api

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"

	"github.com/dinailman/claimflow-go/internal/auth"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type loginResponse struct {
	Username string `json:"username"`
}

func (a *API) logIn(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !a.readSmallBody(w, r, &req) {
		return
	}
	reviewer, err := a.Auth.LogIn(w, r, req.Username, req.Password)
	if errors.Is(err, auth.ErrBadCredentials) {
		a.writeJSON(w, http.StatusUnauthorized, errorBody{Error: err.Error()})
		return
	}
	if tooMany, ok := errors.AsType[auth.TooManyAttemptsError](err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(tooMany.RetryAfter.Seconds()))))
		a.writeJSON(w, http.StatusTooManyRequests, errorBody{Error: err.Error()})
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusOK, loginResponse{Username: reviewer.Username})
}

func (a *API) logOut(w http.ResponseWriter, r *http.Request) {
	if err := a.Auth.LogOut(w, r); err != nil {
		a.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// readSmallBody decodes the JSON of a login or a decision. If it returns false, it has
// already answered the request.
func (a *API) readSmallBody(w http.ResponseWriter, r *http.Request, into any) bool {
	body := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	body.DisallowUnknownFields()
	if err := body.Decode(into); err != nil {
		a.writeJSON(w, http.StatusBadRequest, errorBody{Error: "the body must be a small JSON object with only the documented fields"})
		return false
	}
	return true
}
