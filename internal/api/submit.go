package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/dinailman/claimflow-go/internal/store"
)

const (
	// maxKeyLength keeps a client from storing and indexing arbitrarily large keys.
	maxKeyLength = 255
	// maxInvoiceCents is $10 million. A larger amount is far more likely to be a
	// client bug, such as a value in the wrong unit, than a real invoice.
	maxInvoiceCents = 1_000_000_000
	// maxReferenceChars is generous for a real reference or invoice number. PostgreSQL
	// refuses to index very long values.
	maxReferenceChars = 100
)

// nulProblem explains the one character that is valid JSON but that PostgreSQL text
// cannot hold.
const nulProblem = "must not contain NUL characters"

// submitRequest uses pointers so that a missing field can be told from a zero one.
type submitRequest struct {
	BookingReference *string `json:"booking_reference"`
	InvoiceNumber    *string `json:"invoice_number"`
	InvoiceCents     *int64  `json:"invoice_cents"`
	Currency         *string `json:"currency"`
	ExceptionReport  *string `json:"exception_report"`
}

type submitResponse struct {
	ID string `json:"id"`
}

func (a *API) submitCase(w http.ResponseWriter, r *http.Request) {
	if a.Demo != nil {
		a.writeJSON(w, http.StatusForbidden, errorBody{
			Error: "The public demo only runs its samples, so that it stays free and safe. Submitting your own invoices works when you run ClaimFlow locally: see the README.",
		})
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if problem := keyProblem(key); problem != "" {
		a.writeJSON(w, http.StatusBadRequest, errorBody{
			Error:  "the Idempotency-Key header is not usable",
			Fields: map[string]string{"Idempotency-Key": problem},
		})
		return
	}
	var req submitRequest
	if !a.readBody(w, r, &req) {
		return
	}
	sub, problems := a.validate(req)
	if len(problems) > 0 {
		a.writeJSON(w, http.StatusUnprocessableEntity, errorBody{Error: "the submission is not valid", Fields: problems})
		return
	}
	id, created, err := a.Store.Submit(r.Context(), key, sub)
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
	w.Header().Set("Location", "/v1/cases/"+id)
	a.writeJSON(w, http.StatusAccepted, submitResponse{ID: id})
}

func keyProblem(key string) string {
	switch {
	case key == "":
		return "is required"
	case len(key) > maxKeyLength:
		return fmt.Sprintf("must be at most %d bytes", maxKeyLength)
	case strings.ContainsFunc(key, func(r rune) bool { return r < ' ' || r > '~' }):
		return "must be printable ASCII"
	}
	return ""
}

// validate reports every problem at once. Text fields are trimmed, so that a
// resubmission differing only in surrounding spaces is the same submission.
func (a *API) validate(req submitRequest) (store.Submission, map[string]string) {
	problems := map[string]string{}
	text := func(field string, v *string) string {
		if v == nil || strings.TrimSpace(*v) == "" {
			problems[field] = "is required"
			return ""
		}
		value := strings.TrimSpace(*v)
		if utf8.RuneCountInString(value) > maxReferenceChars {
			problems[field] = fmt.Sprintf("must be at most %d characters", maxReferenceChars)
		} else if strings.ContainsRune(value, 0) {
			problems[field] = nulProblem
		}
		return value
	}
	sub := store.Submission{
		BookingReference: text("booking_reference", req.BookingReference),
		InvoiceNumber:    text("invoice_number", req.InvoiceNumber),
	}
	switch {
	case req.InvoiceCents == nil:
		problems["invoice_cents"] = "is required"
	case *req.InvoiceCents <= 0:
		problems["invoice_cents"] = "must be greater than zero"
	case *req.InvoiceCents > maxInvoiceCents:
		problems["invoice_cents"] = fmt.Sprintf("must be at most %d", maxInvoiceCents)
	default:
		sub.InvoiceCents = *req.InvoiceCents
	}
	// Never assumed: an amount in another currency must not be compared with a USD rate.
	switch {
	case req.Currency == nil:
		problems["currency"] = "is required"
	case *req.Currency != "USD":
		problems["currency"] = "must be USD, the only currency accepted"
	}
	if req.ExceptionReport != nil {
		sub.ExceptionReport = strings.TrimSpace(*req.ExceptionReport)
		if n := utf8.RuneCountInString(sub.ExceptionReport); n > a.MaxReportChars {
			problems["exception_report"] = fmt.Sprintf("must be at most %d characters, got %d", a.MaxReportChars, n)
		} else if strings.ContainsRune(sub.ExceptionReport, 0) {
			problems["exception_report"] = nulProblem
		}
	}
	return sub, problems
}
