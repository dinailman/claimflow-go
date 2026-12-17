//go:build integration

package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dinailman/claimflow-go/internal/apptest"
	"github.com/dinailman/claimflow-go/internal/triage"
)

// page is a response from the pages, which are read as a browser would.
type page struct {
	status int
	header http.Header
	body   string
}

var noRedirects = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// browse sends a same-site request. A nil form sends a GET.
func browse(t *testing.T, app *apptest.App, path string, session http.Header, form url.Values, extra ...string) page {
	t.Helper()
	method, body := "GET", io.Reader(nil)
	if form != nil {
		method, body = "POST", strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, app.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", session.Get("Cookie"))
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Origin", app.URL)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i+1 < len(extra); i += 2 {
		req.Header.Set(extra[i], extra[i+1])
	}
	resp, err := noRedirects.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return page{resp.StatusCode, resp.Header, string(text)}
}

func (p page) mustContain(t *testing.T, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(p.body, w) {
			t.Errorf("page does not contain %q:\n%s", w, p.body)
		}
	}
}

func (p page) mustNotContain(t *testing.T, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(p.body, u) {
			t.Errorf("page contains %q:\n%s", u, p.body)
		}
	}
}

func TestPagesLoadNothingFromOtherSitesAndRunNoInlineCode(t *testing.T) {
	app := apptest.Start(t, nil)
	id := app.Submit(apptest.CleanInvoice())
	app.WaitForTriage(id)
	external := regexp.MustCompile(`(?i)(src|href|action)="(https?:)?//`)
	inline := regexp.MustCompile(`(?i)<script(\s[^>]*)?>\s*[^<\s]|<style|\sstyle=|\son[a-z]+=`)

	for _, path := range []string{"/", "/cases/" + id, "/login", "/cases/" + id + "/live", "/cases/no-such-case"} {
		p := browse(t, app, path, nil, nil)
		csp := p.header.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "frame-ancestors 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: policy %q lacks %q", path, csp, want)
			}
		}
		if strings.Contains(csp, "unsafe") {
			t.Errorf("%s: policy %q allows unsafe code", path, csp)
		}
		if external.MatchString(p.body) || inline.MatchString(p.body) {
			t.Errorf("%s: loads from another site or has inline code:\n%s", path, p.body)
		}
	}
	for _, asset := range []string{"/static/app.css", "/static/htmx.min.js", "/static/app.js"} {
		if p := browse(t, app, asset, nil, nil); p.status != http.StatusOK || len(p.body) < 100 {
			t.Errorf("%s: want the embedded file, got %d", asset, p.status)
		}
	}
}

func TestLandingListsCasesWithStatusAndRecommendation(t *testing.T) {
	app := apptest.Start(t, nil)
	id := app.Submit(apptest.CleanInvoice())
	app.WaitForTriage(id)

	p := browse(t, app, "/", nil, nil)

	p.mustContain(t, "/cases/"+id, "INV-1", "$1,250.00", "Suggests Approve", "Awaiting decision", "Northline Freight")
	// The list is replaced while it updates, and only a link with an ID keeps the focus.
	p.mustContain(t, `<a id="case-`+id+`" href="/cases/`+id+`">`)
	p.mustNotContain(t, "hx-trigger") // nothing is in progress, so nothing polls
}

func TestUpdatesStopOnceTriageFinishes(t *testing.T) {
	app := apptest.Start(t, apptest.Env{"TRIAGE_WORKERS": "0"})
	id := app.Submit(apptest.CleanInvoice())

	for _, path := range []string{"/", "/cases/" + id} {
		browse(t, app, path, nil, nil).mustContain(t, "hx-trigger=\"every 2s\"", "Waiting for triage")
	}

	app = apptest.Start(t, nil)
	id = app.Submit(apptest.CleanInvoice())
	app.WaitForTriage(id)
	for _, path := range []string{"/", "/cases/" + id, "/cases/" + id + "/live", "/fragments/cases"} {
		browse(t, app, path, nil, nil).mustNotContain(t, "hx-trigger")
	}
}

// What a browser does with an update is decided by the htmx settings in the page. Only a
// refused decision replaces the case on an error: the first rule that matches applies.
func TestPageSettingsForUpdates(t *testing.T) {
	app := apptest.Start(t, nil)
	body := browse(t, app, "/", nil, nil).body
	_, rest, _ := strings.Cut(body, `name="htmx-config" content='`)
	settings, _, _ := strings.Cut(rest, "'")
	var config struct {
		ResponseHandling []struct {
			Code string
			Swap bool
		}
		AttributesToSettle []string
	}
	if err := json.Unmarshal([]byte(settings), &config); err != nil {
		t.Fatal(err)
	}
	// Dragging the reason box gives it a style attribute, which the policy forbids copying.
	if len(config.AttributesToSettle) == 0 || slices.Contains(config.AttributesToSettle, "style") {
		t.Errorf("want styles not copied, got %v", config.AttributesToSettle)
	}
	for status, want := range map[string]bool{"200": true, "409": true, "422": true, "404": false, "429": false, "500": false, "502": false} {
		for _, rule := range config.ResponseHandling {
			if regexp.MustCompile(rule.Code).MatchString(status) {
				if rule.Swap != want {
					t.Errorf("%s: want the page replaced to be %v", status, want)
				}
				break
			}
		}
	}
}

func TestFailedUpdateIsAnErrorWithoutAPage(t *testing.T) {
	app := apptest.Start(t, nil)
	id := app.Submit(apptest.CleanInvoice())
	if _, err := app.DB.Owner.Exec(t.Context(), `REVOKE SELECT ON cases FROM claimflow_app`); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/fragments/cases", "/cases/" + id + "/live"} {
		p := browse(t, app, path, nil, nil, "HX-Request", "true")
		if p.status != http.StatusInternalServerError {
			t.Errorf("%s: want 500, got %d", path, p.status)
		}
		p.mustNotContain(t, "<html", "permission denied")
	}
	// A person who opens the page still gets one.
	browse(t, app, "/", nil, nil).mustContain(t, "<html", "Something went wrong")
}

func TestReportAndQuoteAreShownAsPlainText(t *testing.T) {
	app := apptest.Start(t, nil)
	report := `Pallets <b>crushed</b> in transit. <script>alert("x")</script> <img src=x onerror=alert(1)>`
	id := app.Submit(apptest.Submission{BookingReference: "BK-1001", InvoiceNumber: "INV-X", InvoiceCents: 125000, ExceptionReport: report})
	app.WaitForTriage(id)

	p := browse(t, app, "/cases/"+id, nil, nil)

	p.mustContain(t, "&lt;b&gt;crushed&lt;/b&gt; in transit", "&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt;", "&lt;img src=x onerror=alert(1)&gt;")
	p.mustNotContain(t, "<b>crushed", "<script>alert", "<img src=x")
}

func TestVerifiedQuoteIsMarkedAsWrittenInTheReport(t *testing.T) {
	model := answer("damage", "two pallets were crushed", 0.95)
	app := apptest.StartWithExtractor(t, nil, model)
	id := app.Submit(apptest.Submission{BookingReference: "BK-1001", InvoiceNumber: "INV-Q", InvoiceCents: 125000,
		ExceptionReport: "Driver says TWO   Pallets\nwere Crushed at the dock."})
	app.WaitForTriage(id)

	p := browse(t, app, "/cases/"+id, nil, nil)

	p.mustContain(t, "<mark>", "TWO   Pallets\nwere Crushed</mark> at the dock.", "Found in the report", "95%", "Damage")
	p.mustNotContain(t, "Not found in the report")
}

func TestUnverifiedQuoteIsMarkedAsNotFoundAndNothingIsHighlighted(t *testing.T) {
	model := answer("damage", "the crate was destroyed", 0.99)
	app := apptest.StartWithExtractor(t, nil, model)
	id := app.Submit(apptest.Submission{BookingReference: "BK-1001", InvoiceNumber: "INV-U", InvoiceCents: 125000, ExceptionReport: "Box dented."})
	app.WaitForTriage(id)

	p := browse(t, app, "/cases/"+id, nil, nil)

	p.mustContain(t, "Not found in the report", "the crate was destroyed", "Suggests Manual review")
	p.mustNotContain(t, "<mark>", "Found in the report, marked")
}

func TestFailedExtractionIsShownAsFailedNotAsZeroConfidence(t *testing.T) {
	app := apptest.StartWithExtractor(t, apptest.Env{"TRIAGE_RETRY_DELAY": "10ms"}, extractorFunc(func(context.Context, string) (triage.Claims, error) {
		return triage.Claims{}, errors.New("model unavailable")
	}))
	id := app.Submit(apptest.Submission{BookingReference: "BK-1001", InvoiceNumber: "INV-F", InvoiceCents: 125000, ExceptionReport: "Box dented."})
	app.WaitForTriage(id)

	p := browse(t, app, "/cases/"+id, nil, nil)

	p.mustContain(t, "could not be read automatically", "Suggests Manual review")
	p.mustNotContain(t, "Confidence", "0%", "Not found in the report", "<mark>")
}

func TestCasePageGathersTheEvidence(t *testing.T) {
	app := apptest.Start(t, nil)
	// BK-1002 was delivered three days late and the invoice is $20.00 over the agreed rate.
	id := app.Submit(apptest.Submission{BookingReference: "BK-1002", InvoiceNumber: "INV-9", InvoiceCents: 100000})
	app.WaitForTriage(id)

	p := browse(t, app, "/cases/"+id, nil, nil)

	p.mustContain(t, "Invoice INV-9", "$1,000.00", "$980.00", "$20.00 over the agreed rate",
		"Dallas, TX to Memphis, TN", "Overcharge", "Late delivery", "Promised 2026-11-12, delivered 2026-11-15",
		"Suggests Dispute", "Audit history", "Triage completed", "Log in to decide",
		"No exception report was submitted", "No model requests are recorded", "estimated cost at list price")
	// A case's status is not a decision.
	p.mustNotContain(t, "Reason:")
}

func TestNoRuleFlagsIsNotCalledAMatch(t *testing.T) {
	app := apptest.Start(t, nil)
	undercharge := apptest.CleanInvoice()
	undercharge.InvoiceCents = 100000
	id := app.Submit(undercharge)
	if c := app.WaitForTriage(id); !c.RulesChecked || len(c.RuleFlags) != 0 {
		t.Fatalf("want the rules checked without a flag, got %+v", c)
	}

	p := browse(t, app, "/cases/"+id, nil, nil)

	p.mustContain(t, "No rule flags", "$250.00 under the agreed rate")
	p.mustNotContain(t, "matches the booking", "did not run")
}

func TestUnknownCasePageIsNotFound(t *testing.T) {
	app := apptest.Start(t, nil)
	for _, id := range []string{"00000000-0000-0000-0000-000000000000", "nonsense"} {
		if p := browse(t, app, "/cases/"+id, nil, nil); p.status != http.StatusNotFound {
			t.Errorf("%s: want 404, got %d", id, p.status)
		}
	}
}

func logInOnPage(t *testing.T, app *apptest.App, username string) http.Header {
	t.Helper()
	app.CreateReviewer(username)
	p := browse(t, app, "/login", nil, url.Values{"username": {username}, "password": {apptest.ReviewerPassword}, "next": {"/"}})
	if p.status != http.StatusSeeOther {
		t.Fatalf("log in: want 303, got %d", p.status)
	}
	cookie := strings.SplitN(p.header.Get("Set-Cookie"), ";", 2)[0]
	return http.Header{"Cookie": {cookie}}
}

func TestLoginAndLogoutOnThePages(t *testing.T) {
	app := apptest.Start(t, nil)
	app.CreateReviewer("ana")

	bad := browse(t, app, "/login", nil, url.Values{"username": {"ana"}, "password": {"wrong"}})
	if bad.status != http.StatusUnauthorized {
		t.Errorf("wrong password: want 401, got %d", bad.status)
	}
	bad.mustContain(t, "The username or password is wrong", `value="ana"`)

	for next, want := range map[string]string{"/cases/abc": "/cases/abc", "//evil.example": "/", "https://evil.example": "/", `/\evil.example`: "/"} {
		ok := browse(t, app, "/login", nil, url.Values{"username": {"ana"}, "password": {apptest.ReviewerPassword}, "next": {next}})
		if ok.status != http.StatusSeeOther || ok.header.Get("Location") != want {
			t.Errorf("next %q: want a redirect to %q, got %d to %q", next, want, ok.status, ok.header.Get("Location"))
		}
	}

	session := logInOnPage(t, app, "bo")
	browse(t, app, "/", session, nil).mustContain(t, "Signed in as <strong>bo</strong>", "Log out")
	out := browse(t, app, "/logout", session, url.Values{})
	if out.status != http.StatusSeeOther {
		t.Errorf("log out: want 303, got %d", out.status)
	}
	browse(t, app, "/", session, nil).mustContain(t, "Log in")
	// The server forgot the session, so the old cookie is useless.
	browse(t, app, "/", session, nil).mustNotContain(t, "Signed in as")
}

func TestDecidingOnThePage(t *testing.T) {
	app := apptest.Start(t, nil)
	session := logInOnPage(t, app, "ana")
	htmx := []string{"HX-Request", "true"}

	t.Run("a reason is asked for only when needed", func(t *testing.T) {
		id := triagedCase(t, app, "approve")
		browse(t, app, "/cases/"+id, session, nil).mustContain(t, "Needed only if you choose against the recommendation", "Approve for payment <span class=\"sub\">(recommended)")
		manual := triagedCase(t, app, "manual_review")
		browse(t, app, "/cases/"+manual, session, nil).mustContain(t, "(required)", " required ")
	})

	t.Run("going against the recommendation without a reason shows the server's refusal", func(t *testing.T) {
		id := triagedCase(t, app, "approve")
		p := browse(t, app, "/cases/"+id+"/decision", session, url.Values{"decision": {"dispute"}, "reason": {"  "}}, htmx...)
		if p.status != http.StatusUnprocessableEntity {
			t.Fatalf("want 422, got %d", p.status)
		}
		p.mustContain(t, "Reason is required unless you follow an approve or dispute recommendation", `aria-invalid="true"`, "Awaiting decision")
		p.mustNotContain(t, "<html")
	})

	t.Run("a reason that is too long is not called missing", func(t *testing.T) {
		id := triagedCase(t, app, "approve")
		p := browse(t, app, "/cases/"+id+"/decision", session, url.Values{"decision": {"dispute"}, "reason": {strings.Repeat("x", 2001)}}, htmx...)
		if p.status != http.StatusUnprocessableEntity {
			t.Fatalf("want 422, got %d", p.status)
		}
		p.mustContain(t, "Reason must be at most 2000 characters")
		p.mustNotContain(t, "is required")
	})

	// The browser's own limit counts a line break as one character, but a form sends two.
	t.Run("a line break counts as one character", func(t *testing.T) {
		id := triagedCase(t, app, "approve")
		reason := strings.Repeat("x", 999) + "\r\n" + strings.Repeat("y", 1000)
		p := browse(t, app, "/cases/"+id+"/decision", session, url.Values{"decision": {"dispute"}, "reason": {reason}})
		if p.status != http.StatusSeeOther {
			t.Fatalf("want 2,000 characters accepted, got %d", p.status)
		}
	})

	t.Run("following the recommendation needs no reason", func(t *testing.T) {
		id := triagedCase(t, app, "dispute")
		p := browse(t, app, "/cases/"+id+"/decision", session, url.Values{"decision": {"dispute"}}, htmx...)
		if p.status != http.StatusOK {
			t.Fatalf("want 200, got %d", p.status)
		}
		p.mustContain(t, "Disputed", "Reviewer ana", "This followed the recommendation")
		p.mustNotContain(t, "hx-post") // decided: no form any more
		if c := app.Case(id); c.Status != "disputed" {
			t.Errorf("want the decision saved, got %s", c.Status)
		}
	})

	t.Run("an override shows its reason, and without a script the browser is sent back to the case", func(t *testing.T) {
		id := triagedCase(t, app, "approve")
		p := browse(t, app, "/cases/"+id+"/decision", session, url.Values{"decision": {"dispute"}, "reason": {"Carrier <i>admitted</i> the error"}})
		if p.status != http.StatusSeeOther || p.header.Get("Location") != "/cases/"+id {
			t.Fatalf("want a redirect to the case, got %d to %q", p.status, p.header.Get("Location"))
		}
		browse(t, app, "/cases/"+id, session, nil).mustContain(t, "Override: this went against the recommendation", "Carrier &lt;i&gt;admitted&lt;/i&gt; the error")
	})

	t.Run("a case someone else decided shows their decision", func(t *testing.T) {
		id := triagedCase(t, app, "approve")
		other := logInOnPage(t, app, "bo")
		browse(t, app, "/cases/"+id+"/decision", other, url.Values{"decision": {"approve"}}, htmx...)

		p := browse(t, app, "/cases/"+id+"/decision", session, url.Values{"decision": {"dispute"}, "reason": {"late"}}, htmx...)

		if p.status != http.StatusConflict {
			t.Fatalf("want 409, got %d", p.status)
		}
		p.mustContain(t, "Someone else decided this case", "Approved", "Reviewer bo")
		p.mustNotContain(t, "Reviewer ana")
	})

	// This is what a reviewer does after the answer to a decision was lost on the way.
	t.Run("deciding again is told that the first decision counts", func(t *testing.T) {
		id := triagedCase(t, app, "approve")
		browse(t, app, "/cases/"+id+"/decision", session, url.Values{"decision": {"approve"}}, htmx...)

		p := browse(t, app, "/cases/"+id+"/decision", session, url.Values{"decision": {"approve"}}, htmx...)

		if p.status != http.StatusConflict {
			t.Fatalf("want 409, got %d", p.status)
		}
		p.mustContain(t, "You already decided this case", "Approved", "Reviewer ana")
		p.mustNotContain(t, "Someone else")
	})

	t.Run("logged out, a decision goes to the login page", func(t *testing.T) {
		id := triagedCase(t, app, "approve")
		p := browse(t, app, "/cases/"+id+"/decision", nil, url.Values{"decision": {"approve"}})
		if p.status != http.StatusSeeOther || !strings.HasPrefix(p.header.Get("Location"), "/login?next=") {
			t.Errorf("want a redirect to log in, got %d to %q", p.status, p.header.Get("Location"))
		}
		p = browse(t, app, "/cases/"+id+"/decision", nil, url.Values{"decision": {"approve"}}, htmx...)
		if p.status != http.StatusUnauthorized || p.header.Get("HX-Redirect") == "" {
			t.Errorf("want 401 with HX-Redirect, got %d %q", p.status, p.header.Get("HX-Redirect"))
		}
		if c := app.Case(id); c.Status != "awaiting_decision" {
			t.Errorf("nothing should have been decided, got %s", c.Status)
		}
	})
}

func TestPageFormsRefuseCrossSiteRequests(t *testing.T) {
	app := apptest.Start(t, nil)
	session := logInOnPage(t, app, "ana")
	id := triagedCase(t, app, "approve")

	for _, path := range []string{"/cases/" + id + "/decision", "/logout", "/login"} {
		req, err := http.NewRequest("POST", app.URL+path, strings.NewReader("decision=approve"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Cookie", session.Get("Cookie"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Origin", "https://evil.example")
		resp, err := noRedirects.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: want 403, got %d", path, resp.StatusCode)
		}
	}
	if c := app.Case(id); c.Status != "awaiting_decision" {
		t.Errorf("a cross-site request decided the case: %s", c.Status)
	}
}
