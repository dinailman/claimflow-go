//go:build integration

package apptest

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/dinailman/claimflow-go/internal/auth"
)

// ReviewerPassword is the password of every reviewer made by CreateReviewer.
const ReviewerPassword = "correct horse battery"

// CreateReviewer adds an account the way the operator command does.
func (a *App) CreateReviewer(username string) {
	a.t.Helper()
	if err := auth.CreateReviewer(context.Background(), a.DB.OwnerURL, username, ReviewerPassword); err != nil {
		a.t.Fatal(err)
	}
}

// TryLogIn attempts a login with extra request headers. The response body is already closed.
func (a *App) TryLogIn(username, password string, header http.Header) *http.Response {
	a.t.Helper()
	body, err := json.Marshal(map[string]string{"username": username, "password": password})
	if err != nil {
		a.t.Fatal(err)
	}
	req, err := http.NewRequest("POST", a.URL+"/api/login", bytes.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	if header != nil {
		req.Header = header
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp
}

// LogIn creates a reviewer, logs in and returns the header that carries the session.
func (a *App) LogIn(username string) http.Header {
	a.t.Helper()
	a.CreateReviewer(username)
	resp := a.TryLogIn(username, ReviewerPassword, nil)
	if resp.StatusCode != http.StatusOK || len(resp.Cookies()) != 1 {
		a.t.Fatalf("log in: want 200 and a cookie, got %d and %v", resp.StatusCode, resp.Cookies())
	}
	c := resp.Cookies()[0]
	return http.Header{"Cookie": {c.Name + "=" + c.Value}}
}

// Decide records a decision and returns the HTTP status.
func (a *App) Decide(session http.Header, caseID, decision, reason string) int {
	a.t.Helper()
	return a.Call("POST", "/api/cases/"+caseID+"/decision", session,
		map[string]string{"decision": decision, "reason": reason}, nil)
}
