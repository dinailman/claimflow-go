package api

import "net/http"

func (a *API) readCase(w http.ResponseWriter, r *http.Request) {
	c, err := a.Store.Case(r.Context(), r.PathValue("id"))
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusOK, c)
}
