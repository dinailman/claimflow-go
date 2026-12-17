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
	key := r.Header.Get("Idempotency-Key")
	if key == "" {
		a.writeJSON(w, http.StatusBadRequest, errorBody{
			Error:  "the request needs an Idempotency-Key header",
			Fields: map[string]string{"Idempotency-Key": "is required"},
		})
		return
	}
	var req submitRequest
	body := json.NewDecoder(r.Body)
	// A misspelt optional field would otherwise be dropped without the client knowing.
	body.DisallowUnknownFields()
	if err := body.Decode(&req); err != nil {
		a.writeJSON(w, http.StatusBadRequest, errorBody{Error: "the body must be a JSON object with only the documented fields"})
		return
	}
	id, created, err := a.Store.Submit(r.Context(), key, store.Submission{
		BookingReference: req.BookingReference,
		InvoiceNumber:    req.InvoiceNumber,
		InvoiceCents:     req.InvoiceCents,
		ExceptionReport:  req.ExceptionReport,
	})
	if errors.Is(err, store.ErrKeyReused) {
		a.writeJSON(w, http.StatusUnprocessableEntity, errorBody{
			Error:  "this Idempotency-Key was already used for a different submission",
			Fields: map[string]string{"Idempotency-Key": "was used with different content"},
		})
		return
	}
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
	if created {
		a.Wake()
	}
	w.Header().Set("Location", "/api/cases/"+id)
	a.writeJSON(w, http.StatusAccepted, submitResponse{ID: id})
}
