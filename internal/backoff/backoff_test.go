package backoff

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestDelayStaysWithinItsDoublingWindow(t *testing.T) {
	tests := []struct {
		attempt           int
		shortest, longest time.Duration
	}{
		{1, 5 * time.Second, 10 * time.Second},
		{2, 10 * time.Second, 20 * time.Second},
		{4, 40 * time.Second, 80 * time.Second},
		{1000, 150 * time.Second, 5 * time.Minute},
	}
	for _, tt := range tests {
		for range 100 {
			if d := Delay(10*time.Second, tt.attempt); d < tt.shortest || d > tt.longest {
				t.Fatalf("attempt %d: want %v-%v, got %v", tt.attempt, tt.shortest, tt.longest, d)
			}
		}
	}
}

func TestPermanentSurvivesWrapping(t *testing.T) {
	cause := errors.New("invalid output")
	err := fmt.Errorf("read report: %w", Permanent(cause))
	if !IsPermanent(err) || !errors.Is(err, cause) {
		t.Errorf("want a permanent error that still wraps its cause, got %v", err)
	}
	if IsPermanent(cause) || IsPermanent(nil) {
		t.Error("want only marked errors to be permanent")
	}
}
