package ratelimit

import (
	"sync"
	"time"
)

// maxClients bounds memory. When it is reached, the client whose window started first is
// forgotten. An attacker needs this many addresses to reset a limit that way, and with
// them could make far more attempts anyway. Refusing new clients instead would let that
// attacker lock everyone out.
const maxClients = 10_000

// Limiter allows each client a number of actions per window. A window starts at the
// client's first action. Counts are in memory, so a restart clears them.
type Limiter struct {
	limit  int
	window time.Duration

	mu      sync.Mutex
	clients map[string]*usage
	// Every window is equally long, so the order they started is also the order they end.
	oldestFirst []string
}

type usage struct {
	count int
	ends  time.Time
}

// New returns a Limiter that allows limit actions per client per window.
func New(limit int, window time.Duration) *Limiter {
	return &Limiter{limit: limit, window: window, clients: map[string]*usage{}}
}

// Allow counts one action by client. If the limit is reached it returns false and how
// long until the client may try again.
func (l *Limiter) Allow(client string) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for len(l.oldestFirst) > 0 && !now.Before(l.clients[l.oldestFirst[0]].ends) {
		l.forgetOldest()
	}
	u := l.clients[client]
	if u == nil {
		if len(l.clients) == maxClients {
			l.forgetOldest()
		}
		u = &usage{ends: now.Add(l.window)}
		l.clients[client] = u
		l.oldestFirst = append(l.oldestFirst, client)
	}
	if u.count >= l.limit {
		return false, u.ends.Sub(now)
	}
	u.count++
	return true, 0
}

func (l *Limiter) forgetOldest() {
	delete(l.clients, l.oldestFirst[0])
	l.oldestFirst = l.oldestFirst[1:]
}
