package api

import (
	"errors"
	"net/http"

	"github.com/dinailman/claimflow-go/internal/store"
)

const recentCases = 50

type listResponse struct {
	Cases []store.Case `json:"cases"`
}

func (a *API) listCases(w http.ResponseWriter, r *http.Request) {
	cases, err := a.Store.RecentCases(r.Context(), recentCases)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusOK, listResponse{Cases: cases})
}

func (a *API) readCase(w http.ResponseWriter, r *http.Request) {
	c, err := a.Store.Case(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrUnknownCase) {
		a.writeJSON(w, http.StatusNotFound, errorBody{Error: "no case has this ID"})
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusOK, c)
}
