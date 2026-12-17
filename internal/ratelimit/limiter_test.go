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

// Memory is bounded by forgetting the client whose window started first, which a caller
// sees as that client being allowed again early. Everyone else keeps their limit.
func TestOldestClientIsForgottenWhenFull(t *testing.T) {
	l := New(1, time.Hour)
	for n := range maxClients {
		l.Allow(strconv.Itoa(n))
	}
	if ok, _ := l.Allow("0"); ok {
		t.Fatal("want the first client still limited while there is room")
	}
	l.Allow("one too many")
	if ok, _ := l.Allow("0"); !ok {
		t.Error("want the first client forgotten to make room")
	}
	if ok, _ := l.Allow(strconv.Itoa(maxClients - 1)); ok {
		t.Error("want the latest client still limited")
	}
}
