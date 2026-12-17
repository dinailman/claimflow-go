// Package backoff decides when to try again after a failure, and when not to.
package backoff

import (
	"errors"
	"math/rand/v2"
	"time"
)

// maxDelay caps one delay, however many attempts came before it.
const maxDelay = 5 * time.Minute

// Delay is the wait after a failed attempt, counted from 1. It doubles from base.
//
// Half of it is random, so jobs that failed together do not all return together. The other
// half is fixed, because an almost immediate retry of a struggling service does not help.
func Delay(base time.Duration, attempt int) time.Duration {
	window := min(base, maxDelay)
	for i := 1; i < attempt && window < maxDelay; i++ {
		window = min(window*2, maxDelay)
	}
	half := window / 2
	return half + rand.N(window-half+1)
}

type permanentError struct{ error }

func (e permanentError) Unwrap() error { return e.error }

// Permanent marks an error that trying again cannot fix.
func Permanent(err error) error { return permanentError{err} }

// IsPermanent reports whether err, or an error it wraps, was marked with Permanent.
func IsPermanent(err error) bool {
	_, ok := errors.AsType[permanentError](err)
	return ok
}
