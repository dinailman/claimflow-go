package api

import (
	"errors"
	"net/http"

	"github.com/dinailman/claimflow-go/internal/auth"
	"github.com/dinailman/claimflow-go/internal/ratelimit"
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
	if !a.readBody(w, r, &req) {
		return
	}
	reviewer, err := a.Auth.LogIn(w, r, req.Username, req.Password)
	if errors.Is(err, auth.ErrBadCredentials) {
		a.writeJSON(w, http.StatusUnauthorized, errorBody{Error: err.Error()})
		return
	}
	if tooMany, ok := errors.AsType[auth.TooManyAttemptsError](err); ok {
		ratelimit.SetRetryAfter(w, tooMany.RetryAfter)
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
