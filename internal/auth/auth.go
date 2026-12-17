// Package auth logs reviewers in and out and tells who is making a request. The JSON API
// and the web pages share it, so one login works for both.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/dinailman/claimflow-go/internal/password"
	"github.com/dinailman/claimflow-go/internal/ratelimit"
	"github.com/dinailman/claimflow-go/internal/store"
)

const (
	cookieName = "claimflow_session"
	sessionTTL = 12 * time.Hour

	minPasswordLength = 12
	maxPasswordLength = 256

	// Every attempt counts, not only failures, so that parallel attempts cannot slip
	// through before the first one fails.
	loginAttempts = 10
	loginWindow   = 15 * time.Minute

	// Hashing one password takes 19 MiB on purpose. Without a bound, a burst of logins
	// could use up the memory of a small host.
	maxConcurrentHashes = 4
)

var (
	// ErrBadCredentials deliberately does not say which of the two was wrong.
	ErrBadCredentials = errors.New("the username or password is wrong")
	ErrNotLoggedIn    = errors.New("log in first")
)

var validUsername = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// CreateReviewer adds an account using the owner connection.
func CreateReviewer(ctx context.Context, ownerURL, username, plain string) error {
	if !validUsername.MatchString(username) {
		return errors.New("a username is 1-64 lowercase letters, digits, dots, dashes or underscores, starting with a letter or digit")
	}
	if len(plain) < minPasswordLength || len(plain) > maxPasswordLength {
		return fmt.Errorf("a password must be %d-%d bytes long", minPasswordLength, maxPasswordLength)
	}
	return store.CreateReviewer(ctx, ownerURL, username, password.Hash(plain))
}

// TooManyAttemptsError means the client must wait before trying to log in again.
type TooManyAttemptsError struct{ RetryAfter time.Duration }

func (e TooManyAttemptsError) Error() string { return "too many login attempts; try again later" }

// RetryAfterHeader is the wait as a Retry-After header gives it: whole seconds, rounded up
// so that a client that waits that long is let in.
func (e TooManyAttemptsError) RetryAfterHeader() string {
	return strconv.Itoa(int(math.Ceil(e.RetryAfter.Seconds())))
}

// Auth manages sessions.
type Auth struct {
	store          *store.Store
	clientIPHeader string
	attempts       *ratelimit.Limiter
	hashing        chan struct{} // holds one token per hash in progress
}

// New returns an Auth that keeps its sessions in st. For clientIPHeader see
// ratelimit.ClientKey.
func New(st *store.Store, clientIPHeader string) *Auth {
	return &Auth{
		store:          st,
		clientIPHeader: clientIPHeader,
		attempts:       ratelimit.New(loginAttempts, loginWindow),
		hashing:        make(chan struct{}, maxConcurrentHashes),
	}
}

// LogIn checks the password and sets the session cookie. It returns ErrBadCredentials or
// a TooManyAttemptsError if the login is refused.
func (a *Auth) LogIn(w http.ResponseWriter, r *http.Request, username, plain string) (store.Reviewer, error) {
	if ok, retryAfter := a.attempts.Allow(ratelimit.ClientKey(r, a.clientIPHeader)); !ok {
		return store.Reviewer{}, TooManyAttemptsError{RetryAfter: retryAfter}
	}
	reviewer, err := a.check(r.Context(), username, plain)
	if err != nil {
		return store.Reviewer{}, err
	}
	token := rand.Text()
	if err := a.store.CreateSession(r.Context(), hashToken(token), reviewer.ID, sessionTTL); err != nil {
		return store.Reviewer{}, err
	}
	setCookie(w, token, int(sessionTTL.Seconds()))
	return reviewer, nil
}

func (a *Auth) check(ctx context.Context, username, plain string) (store.Reviewer, error) {
	reviewer, hash, err := store.Reviewer{}, "", store.ErrUnknownReviewer
	// No account can have an invalid username, and PostgreSQL rejects some of them.
	if validUsername.MatchString(username) {
		reviewer, hash, err = a.store.ReviewerForLogin(ctx, username)
	}
	unknown := errors.Is(err, store.ErrUnknownReviewer)
	if err != nil && !unknown {
		return store.Reviewer{}, err
	}

	select {
	case a.hashing <- struct{}{}:
		defer func() { <-a.hashing }()
	case <-ctx.Done():
		return store.Reviewer{}, ctx.Err()
	}
	if unknown {
		password.VerifyNothing(plain)
		return store.Reviewer{}, ErrBadCredentials
	}
	ok, err := password.Verify(hash, plain)
	if err != nil {
		return store.Reviewer{}, err
	}
	if !ok {
		return store.Reviewer{}, ErrBadCredentials
	}
	return reviewer, nil
}

// LogOut ends the session on the server, so a copied cookie stops working too.
func (a *Auth) LogOut(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(cookieName); err == nil {
		if err := a.store.DeleteSession(r.Context(), hashToken(c.Value)); err != nil {
			return err
		}
	}
	setCookie(w, "", -1)
	return nil
}

// Reviewer returns who is logged in, or ErrNotLoggedIn.
func (a *Auth) Reviewer(r *http.Request) (store.Reviewer, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return store.Reviewer{}, ErrNotLoggedIn
	}
	reviewer, err := a.store.SessionReviewer(r.Context(), hashToken(c.Value))
	if errors.Is(err, store.ErrNoSession) {
		return store.Reviewer{}, ErrNotLoggedIn
	}
	return reviewer, err
}

// hashToken needs no salt or slow hash: a token is random, so it cannot be guessed from
// its hash the way a password can.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func setCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true,
		// Always set: browsers treat http://localhost as secure, so local use still works.
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}
