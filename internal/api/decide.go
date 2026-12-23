package api

import (
	"errors"
	"net/http"

	"github.com/dinailman/claimflow-go/internal/auth"
	"github.com/dinailman/claimflow-go/internal/demo"
	"github.com/dinailman/claimflow-go/internal/store"
)

type decideRequest struct {
	Decision store.Decision `json:"decision"`
	Reason   string         `json:"reason"`
}

type decideResponse struct {
	Status store.Status `json:"status"`
}

func (a *API) decideCase(w http.ResponseWriter, r *http.Request) {
	reviewer, err := a.Auth.Reviewer(r)
	if errors.Is(err, auth.ErrNotLoggedIn) {
		a.writeJSON(w, http.StatusUnauthorized, errorBody{Error: err.Error()})
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	var req decideRequest
	if !a.readBody(w, r, &req) {
		return
	}
	var reasons []string
	if a.Demo != nil {
		reasons = demo.Reasons
	}
	status, err := a.Store.Decide(r.Context(), r.PathValue("id"), reviewer, req.Decision, req.Reason, reasons)
	if err == nil {
		a.writeJSON(w, http.StatusOK, decideResponse{Status: status})
		return
	}
	invalid, isInvalid := errors.AsType[store.InvalidDecisionError](err)
	switch {
	case errors.Is(err, store.ErrUnknownCase):
		a.writeJSON(w, http.StatusNotFound, errorBody{Error: "no case has this ID"})
	case errors.Is(err, store.ErrNotTriaged), errors.Is(err, store.ErrAlreadyDecided):
		a.writeJSON(w, http.StatusConflict, errorBody{Error: err.Error()})
	case isInvalid:
		a.writeJSON(w, http.StatusUnprocessableEntity, errorBody{
			Error:  "the decision is not valid",
			Fields: map[string]string{invalid.Field: invalid.Problem},
		})
	default:
		a.internalError(w, r, err)
	}
}
