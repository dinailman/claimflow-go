package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/dinailman/claimflow-go/internal/store"
)

type submitRequest struct {
	BookingReference string `json:"booking_reference"`
	InvoiceNumber    string `json:"invoice_number"`
	InvoiceCents     int64  `json:"invoice_cents"`
	ExceptionReport  string `json:"exception_report"`
}

type submitResponse struct {
	ID string `json:"id"`
}

func (a *API) submitCase(w http.ResponseWriter, r *http.Request) {
	var req submitRequest
	body := json.NewDecoder(r.Body)
	// A misspelt optional field would otherwise be dropped without the client knowing.
	body.DisallowUnknownFields()
	if err := body.Decode(&req); err != nil {
		a.writeJSON(w, http.StatusBadRequest, errorBody{Error: "the body must be a JSON object with only the documented fields"})
		return
	}
	id, err := a.Store.Submit(r.Context(), store.Submission{
		BookingReference: req.BookingReference,
		InvoiceNumber:    req.InvoiceNumber,
		InvoiceCents:     req.InvoiceCents,
		ExceptionReport:  req.ExceptionReport,
	})
	if errors.Is(err, store.ErrUnknownBooking) {
		a.writeJSON(w, http.StatusUnprocessableEntity, errorBody{
			Error:  "the submission is not valid",
			Fields: map[string]string{"booking_reference": "no booking has this reference"},
		})
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.Wake()
	w.Header().Set("Location", "/api/cases/"+id)
	a.writeJSON(w, http.StatusAccepted, submitResponse{ID: id})
}
