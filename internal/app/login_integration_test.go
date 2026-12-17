//go:build integration

package app_test

import (
	"bytes"
	"crypto/sha256"
	"net/http"
	"strings"
	"testing"

	"github.com/dinailman/claimflow-go/internal/apptest"
)

// unknownCase tells a logged-in caller (404) from an anonymous one (401).
const unknownCase = "00000000-0000-0000-0000-000000000000"

func TestSessionCookieIsHiddenFromScriptsAndOtherSites(t *testing.T) {
	app := apptest.Start(t, nil)
	app.CreateReviewer("ana")

	resp := app.TryLogIn("ana", apptest.ReviewerPassword, nil)

	if resp.StatusCode != http.StatusOK || len(resp.Cookies()) != 1 {
		t.Fatalf("want 200 and one cookie, got %d %v", resp.StatusCode, resp.Cookies())
	}
	c := resp.Cookies()[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge <= 0 {
		t.Errorf("want an HttpOnly, Secure, SameSite=Lax cookie that expires, got %s", c)
	}
}

func TestLoggingOutEndsTheSessionOnTheServer(t *testing.T) {
	app := apptest.Start(t, nil)
	session := app.LogIn("ana")
	if status := app.Decide(session, unknownCase, "approve", ""); status != http.StatusNotFound {
		t.Fatalf("want the session to work, got %d", status)
	}

	if status := app.Call("POST", "/api/logout", session, nil, nil); status != http.StatusNoContent {
		t.Fatalf("log out: want 204, got %d", status)
	}

	// A client that kept the cookie sends it again.
	if status := app.Decide(session, unknownCase, "approve", ""); status != http.StatusUnauthorized {
		t.Errorf("want 401, got %d", status)
	}
	if status := app.Call("POST", "/api/logout", nil, nil, nil); status != http.StatusNoContent {
		t.Errorf("logging out twice: want 204, got %d", status)
	}
}

func TestExpiredSessionIsRefused(t *testing.T) {
	app := apptest.Start(t, nil)
	session := app.LogIn("ana")
	if _, err := app.DB.Owner.Exec(t.Context(), `UPDATE sessions SET expires_at = now()`); err != nil {
		t.Fatal(err)
	}
	if status := app.Decide(session, unknownCase, "approve", ""); status != http.StatusUnauthorized {
		t.Errorf("want 401, got %d", status)
	}
}

func TestPasswordsAndSessionTokensAreStoredHashed(t *testing.T) {
	app := apptest.Start(t, nil)
	session := app.LogIn("ana")
	_, token, _ := strings.Cut(session.Get("Cookie"), "=")

	var passwordHash string
	var tokenHash []byte
	err := app.DB.Owner.QueryRow(t.Context(),
		`SELECT password_hash, token_hash FROM reviewers JOIN sessions ON reviewer_id = reviewers.id`).
		Scan(&passwordHash, &tokenHash)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(passwordHash, "$argon2id$") || strings.Contains(passwordHash, apptest.ReviewerPassword) {
		t.Errorf("password is not stored as an argon2id hash")
	}
	if want := sha256.Sum256([]byte(token)); !bytes.Equal(tokenHash, want[:]) {
		t.Errorf("session token is not stored as a SHA-256 hash")
	}
}

func TestLoginFailureDoesNotRevealWhetherTheAccountExists(t *testing.T) {
	app := apptest.Start(t, nil)
	app.CreateReviewer("ana")

	attempt := func(username string) (int, string) {
		var body struct {
			Error string `json:"error"`
		}
		status := app.Call("POST", "/api/login", nil, map[string]string{"username": username, "password": "wrong"}, &body)
		return status, body.Error
	}
	status, message := attempt("ana")
	if status != http.StatusUnauthorized || message == "" {
		t.Fatalf("want an explained 401, got %d %q", status, message)
	}
	for _, unknown := range []string{"nobody", "", "Not A Username\x00"} {
		if s, m := attempt(unknown); s != status || m != message {
			t.Errorf("%q: want the same answer as for a real account, got %d %q", unknown, s, m)
		}
	}
}
