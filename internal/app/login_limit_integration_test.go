//go:build integration

package app_test

import (
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/dinailman/claimflow-go/internal/apptest"
)

// attemptsUntilRefused makes failing logins until one is rate limited. header returns the
// request headers of the nth attempt.
func attemptsUntilRefused(t *testing.T, app *apptest.App, header func(n int) http.Header) int {
	t.Helper()
	for n := range 15 {
		resp := app.TryLogIn("nobody", "wrong", header(n))
		switch resp.StatusCode {
		case http.StatusUnauthorized:
		case http.StatusTooManyRequests:
			if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err != nil || s < 1 || s > 15*60 {
				t.Errorf("want Retry-After within 15 minutes, got %q", resp.Header.Get("Retry-After"))
			}
			return n
		default:
			t.Fatalf("attempt %d: unexpected status %d", n, resp.StatusCode)
		}
	}
	return -1
}

func TestLoginAttemptsAreLimited(t *testing.T) {
	app := apptest.Start(t, nil)
	app.CreateReviewer("ana")

	// Nothing a client can write about its own address gives it more attempts.
	allowed := attemptsUntilRefused(t, app, func(n int) http.Header {
		forged := fmt.Sprintf("203.0.113.%d", n)
		return http.Header{"X-Forwarded-For": {forged}, "X-Real-Ip": {forged}, "Cf-Connecting-Ip": {forged}}
	})

	if allowed != 10 {
		t.Errorf("want 10 attempts, got %d", allowed)
	}
	if status := app.TryLogIn("ana", apptest.ReviewerPassword, nil).StatusCode; status != http.StatusTooManyRequests {
		t.Errorf("the right password must not get past the limit, got %d", status)
	}
}

func TestLoginLimitBehindAProxyIsPerClient(t *testing.T) {
	app := apptest.Start(t, apptest.Env{"CLIENT_IP_HEADER": "CF-Connecting-IP"})
	from := func(address string) func(int) http.Header {
		return func(n int) http.Header {
			return http.Header{"Cf-Connecting-Ip": {address}, "X-Forwarded-For": {fmt.Sprintf("203.0.113.%d", n)}}
		}
	}

	if allowed := attemptsUntilRefused(t, app, from("198.51.100.1")); allowed != 10 {
		t.Errorf("want 10 attempts, got %d", allowed)
	}
	if status := app.TryLogIn("nobody", "wrong", from("198.51.100.2")(0)).StatusCode; status != http.StatusUnauthorized {
		t.Errorf("another client must not be limited, got %d", status)
	}
	// One IPv6 customer controls a whole /64.
	allowed := attemptsUntilRefused(t, app, func(n int) http.Header { return from(fmt.Sprintf("2001:db8::%d", n))(n) })
	if allowed != 10 {
		t.Errorf("IPv6: want 10 attempts per /64, got %d", allowed)
	}
	// A request that did not come through the proxy properly shares the connection's limit.
	allowed = attemptsUntilRefused(t, app, func(n int) http.Header {
		return http.Header{"Cf-Connecting-Ip": {fmt.Sprintf("junk-%d", n)}}
	})
	if allowed != 10 {
		t.Errorf("unreadable address: want 10 attempts, got %d", allowed)
	}
}
