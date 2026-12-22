// Package web serves the pages a reviewer uses. They are rendered on the server from the
// same store and login as the JSON API, with a little HTMX so that a case updates without
// a refresh. Nothing is loaded from another site.
package web

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/dinailman/claimflow-go/internal/auth"
	"github.com/dinailman/claimflow-go/internal/demo"
	"github.com/dinailman/claimflow-go/internal/store"
)

//go:embed templates static
var files embed.FS

// contentSecurityPolicy allows only our own scripts and styles: the pages have no inline
// script or style, so a script injected into one would not run.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; " +
	"connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// Pages holds what the page handlers need.
type Pages struct {
	store *store.Store
	auth  *auth.Auth
	log   *slog.Logger
	pages map[string]*template.Template
	// demo is nil unless this is the public demo.
	demo           *demo.Demo
	clientIPHeader string
}

// New parses the embedded templates, so a broken template stops the service at start-up
// instead of failing on a request. d is nil outside demo mode; clientIPHeader is as in
// ratelimit.ClientKey.
func New(st *store.Store, a *auth.Auth, log *slog.Logger, d *demo.Demo, clientIPHeader string) *Pages {
	p := &Pages{store: st, auth: a, log: log, demo: d, clientIPHeader: clientIPHeader, pages: map[string]*template.Template{}}
	for _, name := range []string{"index", "case", "login", "error"} {
		p.pages[name] = template.Must(template.New(name+".html").Funcs(funcs).
			ParseFS(files, "templates/base.html", "templates/"+name+".html"))
	}
	return p
}

// Routes adds the pages and their assets to mux. The caller is responsible for refusing
// cross-site requests, which the pages' forms rely on.
func (p *Pages) Routes(mux *http.ServeMux) {
	static, err := fs.Sub(files, "static")
	if err != nil {
		panic(err) // the directory is embedded, so this is a build mistake
	}
	assets := http.StripPrefix("/static/", http.FileServerFS(static))
	mux.Handle("GET /static/", secure(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		assets.ServeHTTP(w, r)
	}))
	mux.Handle("GET /{$}", secure(p.landing))
	mux.Handle("GET /fragments/cases", secure(p.casesFragment))
	mux.Handle("GET /cases/{id}", secure(p.casePage))
	mux.Handle("GET /cases/{id}/live", secure(p.caseFragment))
	mux.Handle("POST /cases/{id}/decision", secure(p.decide))
	if p.demo != nil {
		mux.Handle("POST /samples/{id}", secure(p.runSample))
	}
	mux.Handle("GET /login", secure(p.loginPage))
	mux.Handle("POST /login", secure(p.logIn))
	mux.Handle("POST /logout", secure(p.logOut))
}

// secure adds the headers every page needs. Pages show private or changing data, so they
// are never cached.
func secure(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Content-Security-Policy", contentSecurityPolicy)
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("Cache-Control", "no-store")
		h(w, r)
	})
}

// render writes a page, or the named fragment of it. It renders into memory first, so a
// template error gives a clean 500 instead of half a page.
func (p *Pages) render(w http.ResponseWriter, status int, page, fragment string, data any) {
	if fragment == "" {
		fragment = "base"
	}
	var buf bytes.Buffer
	if err := p.pages[page].ExecuteTemplate(&buf, fragment, data); err != nil {
		p.log.Error("render page", "page", page, "fragment", fragment, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// problem shows an error page with a way back. An update of part of a page gets only the
// status and a line of text, because the browser keeps what it already shows.
func (p *Pages) problem(w http.ResponseWriter, r *http.Request, status int, title, message string) {
	if isHTMX(r) {
		http.Error(w, message, status)
		return
	}
	p.render(w, status, "error", "", struct {
		Layout
		Title, Message string
	}{p.layout(r, title), title, message})
}

// Layout is what every page shares: the title and who is logged in.
type Layout struct {
	Title  string
	Viewer *store.Reviewer
}

// layout looks up the logged-in reviewer for the page header. A failure to look them up
// is treated as logged out, because it must not stop anyone from reading cases.
func (p *Pages) layout(r *http.Request, title string) Layout {
	return Layout{Title: title, Viewer: p.viewer(r)}
}

func (p *Pages) viewer(r *http.Request) *store.Reviewer {
	reviewer, err := p.auth.Reviewer(r)
	if err != nil {
		return nil
	}
	return &reviewer
}
