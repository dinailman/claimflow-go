package ratelimit

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

func TestLimitResetsAfterTheWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := New(2, time.Hour)
		for range 2 {
			if ok, _ := l.Allow("a"); !ok {
				t.Fatal("want the first two allowed")
			}
			time.Sleep(10 * time.Minute)
		}
		if ok, wait := l.Allow("a"); ok || wait != 40*time.Minute {
			t.Errorf("want a refusal for 40 minutes, got %v %v", ok, wait)
		}
		if ok, _ := l.Allow("b"); !ok {
			t.Error("want another client allowed")
		}
		time.Sleep(40 * time.Minute)
		if ok, _ := l.Allow("a"); !ok {
			t.Error("want the client allowed again")
		}
	})
}

// The tests above cannot see memory use, so this one looks inside.
func TestMemoryIsBounded(t *testing.T) {
	l := New(1, time.Hour)
	for n := range 2 * maxClients {
		l.Allow(strconv.Itoa(n))
	}
	if len(l.clients) != maxClients || len(l.oldestFirst) != maxClients {
		t.Errorf("want %d clients, got %d and %d", maxClients, len(l.clients), len(l.oldestFirst))
	}
	if ok, _ := l.Allow(strconv.Itoa(2*maxClients - 1)); ok {
		t.Error("want the latest client still limited")
	}
}
