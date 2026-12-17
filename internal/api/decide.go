package api

import (
	"errors"
	"net/http"

	"github.com/dinailman/claimflow-go/internal/auth"
)

func (a *API) decideCase(w http.ResponseWriter, r *http.Request) {
	_, err := a.Auth.Reviewer(r)
	if errors.Is(err, auth.ErrNotLoggedIn) {
		a.writeJSON(w, http.StatusUnauthorized, errorBody{Error: err.Error()})
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusNotFound, errorBody{Error: "no case has this ID"})
}
