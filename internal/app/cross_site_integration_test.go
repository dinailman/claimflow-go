//go:build integration

package app_test

import (
	"net/http"
	"testing"

	"github.com/dinailman/claimflow-go/internal/apptest"
)

func TestCrossSiteRequestsAreRefused(t *testing.T) {
	app := apptest.Start(t, nil)
	session := app.LogIn("ana")
	id := app.Submit(apptest.CleanInvoice())
	app.WaitForTriage(id)
	decision := map[string]string{"decision": "approve"}

	for name, browser := range map[string]http.Header{
		"current browser": {"Sec-Fetch-Site": {"cross-site"}, "Origin": {"https://evil.example"}},
		"older browser":   {"Origin": {"https://evil.example"}},
	} {
		browser.Set("Cookie", session.Get("Cookie"))
		for _, path := range []string{"/api/cases/" + id + "/decision", "/api/logout", "/api/login", "/api/cases"} {
			var refused struct {
				Error string `json:"error"`
			}
			if status := app.Call("POST", path, browser, decision, &refused); status != http.StatusForbidden || refused.Error == "" {
				t.Errorf("%s, %s: want an explained 403, got %d %q", name, path, status, refused.Error)
			}
		}
	}

	sameSite := session.Clone()
	sameSite.Set("Sec-Fetch-Site", "same-origin")
	sameSite.Set("Origin", app.URL)
	if status := app.Call("POST", "/api/cases/"+id+"/decision", sameSite, decision, nil); status != http.StatusOK {
		t.Errorf("want our own pages to work, got %d", status)
	}
}
