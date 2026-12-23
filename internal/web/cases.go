package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/dinailman/claimflow-go/internal/auth"
	"github.com/dinailman/claimflow-go/internal/demo"
	"github.com/dinailman/claimflow-go/internal/store"
	"github.com/dinailman/claimflow-go/internal/triage"
)

type listView struct {
	Layout
	Cases []store.Case
	// Polling is true while any listed case is still being triaged. Once none is, the
	// fragment carries no polling attribute, so the browser stops asking.
	Polling bool
	// Demo is nil outside demo mode.
	Demo *demo.Demo
}

func (p *Pages) listView(r *http.Request) (listView, error) {
	cases, err := p.store.RecentCases(r.Context())
	if err != nil {
		return listView{}, err
	}
	return listView{
		Layout:  p.layout(r, "Cases"),
		Demo:    p.demo,
		Cases:   cases,
		Polling: slices.ContainsFunc(cases, func(c store.Case) bool { return inProgress(c.Status) }),
	}, nil
}

func (p *Pages) landing(w http.ResponseWriter, r *http.Request) {
	v, err := p.listView(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.render(w, http.StatusOK, "index", "", v)
}

func (p *Pages) casesFragment(w http.ResponseWriter, r *http.Request) {
	v, err := p.listView(r)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.render(w, http.StatusOK, "index", "cases", v)
}

func inProgress(s store.Status) bool { return s == store.PendingTriage || s == store.Triaging }

// caseView is everything the case page shows.
type caseView struct {
	Layout
	Case store.Case
	// Polling is true until triage finishes.
	Polling bool
	Report  reportView
	Calls   []store.LLMCall
	// CostMicroUSD totals the estimated cost of Calls.
	CostMicroUSD int64
	// Source says where a replayed or simulated extraction came from. It is empty for a
	// live one.
	Source string
	// Reasons is the fixed list to choose a reason from, or nil when free text is allowed.
	Reasons []string
	// Decided is set once a reviewer has decided, from the audit history.
	Decided *decidedView
	Form    formView
}

// reportView is the exception report cut around the quoted clause, so that the template
// can escape each part and mark the middle one.
type reportView struct {
	Before, Quote, After string
	Marked               bool
}

// decidedView is the decision as the audit history recorded it.
type decidedView struct {
	Actor, Reason, Choice string
	Override              bool
	At                    time.Time
}

// formView carries what the decision form needs to show again after a refusal.
type formView struct {
	Reason string
	// Notice is a problem with the request as a whole; Problems are per field.
	Notice   string
	Problems map[string]string
}

func (p *Pages) buildCase(r *http.Request, id string, form formView) (caseView, error) {
	c, err := p.store.Case(r.Context(), id)
	if err != nil {
		return caseView{}, err
	}
	calls, err := p.store.LLMCalls(r.Context(), id)
	if err != nil {
		return caseView{}, err
	}
	v := caseView{
		Layout:  p.layout(r, "Invoice "+c.InvoiceNumber),
		Case:    c,
		Polling: inProgress(c.Status),
		Report:  reportView{Before: c.ExceptionReport},
		Calls:   calls,
		Form:    form,
	}
	// A failed extraction still carries confidence 0 and an unverified quote, so the
	// failure is checked first and nothing is marked.
	if e := c.Extraction; e != nil && e.FailureReason == "" && e.QuoteVerified {
		if start, end, ok := triage.QuoteSpan(c.ExceptionReport, e.QuotedClause); ok {
			v.Report = reportView{c.ExceptionReport[:start], c.ExceptionReport[start:end], c.ExceptionReport[end:], true}
		}
	}
	for _, call := range calls {
		v.CostMicroUSD += call.CostMicroUSD
		if call.Provider == "recorded" || call.Provider == "simulated" {
			v.Source = callLabel(call)
		}
	}
	if p.demo != nil {
		v.Reasons = demo.Reasons
	}
	if i := slices.IndexFunc(c.AuditHistory, func(e store.AuditEvent) bool { return e.Kind == "decided" }); i >= 0 {
		e := c.AuditHistory[i]
		v.Decided = &decidedView{At: e.OccurredAt, Actor: e.Actor}
		v.Decided.Reason, _ = e.Detail["reason"].(string)
		v.Decided.Choice, _ = e.Detail["decision"].(string)
		v.Decided.Override, _ = e.Detail["override"].(bool)
	}
	return v, nil
}

func (p *Pages) casePage(w http.ResponseWriter, r *http.Request) {
	v, err := p.buildCase(r, r.PathValue("id"), formView{})
	if err != nil {
		p.caseFailure(w, r, err)
		return
	}
	p.render(w, http.StatusOK, "case", "", v)
}

// caseFragment is what the page asks for while triage is running, and what a decision
// answers with when the browser can swap it in.
func (p *Pages) caseFragment(w http.ResponseWriter, r *http.Request) {
	v, err := p.buildCase(r, r.PathValue("id"), formView{})
	if err != nil {
		p.caseFailure(w, r, err)
		return
	}
	p.render(w, http.StatusOK, "case", "live", v)
}

func (p *Pages) decide(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	reviewer, err := p.auth.Reviewer(r)
	if errors.Is(err, auth.ErrNotLoggedIn) {
		to := "/login?next=" + url.QueryEscape("/cases/"+id)
		if isHTMX(r) {
			w.Header().Set("HX-Redirect", to)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	if err := r.ParseForm(); err != nil {
		p.problem(w, r, http.StatusBadRequest, "Bad request", "The form could not be read.")
		return
	}
	form := formView{Reason: r.PostFormValue("reason"), Problems: map[string]string{}}
	var reasons []string
	if p.demo != nil {
		reasons = demo.Reasons
	}
	_, err = p.store.Decide(r.Context(), id, reviewer, store.Decision(r.PostFormValue("decision")), form.Reason, reasons)

	status := http.StatusOK
	alreadyDecided := errors.Is(err, store.ErrAlreadyDecided)
	invalid, isInvalid := errors.AsType[store.InvalidDecisionError](err)
	switch {
	case err == nil:
		if !isHTMX(r) {
			http.Redirect(w, r, "/cases/"+id, http.StatusSeeOther)
			return
		}
		form = formView{}
	case errors.Is(err, store.ErrUnknownCase):
		p.caseFailure(w, r, err)
		return
	case alreadyDecided:
		status = http.StatusConflict
		form = formView{} // the notice names who decided, which is read below
	case errors.Is(err, store.ErrNotTriaged):
		status = http.StatusConflict
		form.Notice = "This case has not finished triage, so it cannot be decided yet."
	case isInvalid:
		status = http.StatusUnprocessableEntity
		form.Problems[invalid.Field] = invalid.Problem
	default:
		p.log.Error("decide case", "case_id", id, "error", err)
		status = http.StatusInternalServerError
		form.Notice = "Something went wrong on our side and nothing was saved. Try again in a moment."
	}

	v, err := p.buildCase(r, id, form)
	if err != nil {
		p.caseFailure(w, r, err)
		return
	}
	// Naming the reviewer and the time is true for everyone. Comparing accounts is not: on the
	// shared demo account, another visitor's decision would look like your own.
	if alreadyDecided && v.Decided != nil {
		v.Form.Notice = fmt.Sprintf("%s decided this case on %s. That decision is shown and cannot be changed.",
			actorLabel(v.Decided.Actor), when(v.Decided.At))
	}
	if isHTMX(r) {
		p.render(w, status, "case", "live", v)
		return
	}
	p.render(w, status, "case", "", v)
}

func isHTMX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

func (p *Pages) caseFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrUnknownCase) {
		p.problem(w, r, http.StatusNotFound, "No such case", "No case has this ID. It may have been mistyped.")
		return
	}
	p.fail(w, r, err)
}

// fail logs the cause and tells the reader nothing about it.
func (p *Pages) fail(w http.ResponseWriter, r *http.Request, err error) {
	p.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	p.problem(w, r, http.StatusInternalServerError, "Something went wrong", "The page could not be shown. Nothing you did caused this; try again in a moment.")
}
