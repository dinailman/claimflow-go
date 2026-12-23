package web

import (
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/dinailman/claimflow-go/internal/auth"
	"github.com/dinailman/claimflow-go/internal/demo"
	"github.com/dinailman/claimflow-go/internal/ratelimit"
)

type loginView struct {
	Layout
	Username, Next, Problem string
	// Demo is nil outside demo mode.
	Demo *demo.Demo
}

// safeNext keeps the login from becoming a way to send a reviewer to another site: only
// a path on this site is followed. Control characters are refused because browsers drop
// some of them, which can turn a path into the address of another site.
func safeNext(next string) string {
	if strings.HasPrefix(next, "/") && !strings.HasPrefix(next, "//") && !strings.Contains(next, `\`) &&
		!strings.ContainsFunc(next, unicode.IsControl) {
		return next
	}
	return "/"
}

func (p *Pages) loginPage(w http.ResponseWriter, r *http.Request) {
	if p.viewer(r) != nil {
		http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
		return
	}
	p.render(w, http.StatusOK, "login", "", loginView{Layout: p.layout(r, "Log in"), Next: safeNext(r.URL.Query().Get("next")), Demo: p.demo})
}

func (p *Pages) logIn(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		p.problem(w, r, http.StatusBadRequest, "Bad request", "The form could not be read.")
		return
	}
	v := loginView{Layout: p.layout(r, "Log in"), Username: r.PostFormValue("username"), Next: safeNext(r.PostFormValue("next")), Demo: p.demo}
	_, err := p.auth.LogIn(w, r, v.Username, r.PostFormValue("password"))
	if tooMany, ok := errors.AsType[auth.TooManyAttemptsError](err); ok {
		ratelimit.SetRetryAfter(w, tooMany.RetryAfter)
		v.Problem = "Too many login attempts. Wait a few minutes and try again."
		p.render(w, http.StatusTooManyRequests, "login", "", v)
		return
	}
	if errors.Is(err, auth.ErrBadCredentials) {
		v.Problem = "The username or password is wrong."
		p.render(w, http.StatusUnauthorized, "login", "", v)
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, v.Next, http.StatusSeeOther)
}

func (p *Pages) logOut(w http.ResponseWriter, r *http.Request) {
	if err := p.auth.LogOut(w, r); err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
