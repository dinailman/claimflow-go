package web

import (
	"math"
	"testing"
)

func TestMoneyIsFormattedFromIntegers(t *testing.T) {
	for cents, want := range map[int64]string{
		0: "$0.00", 5: "$0.05", 100: "$1.00", 125000: "$1,250.00", 1_000_000_000: "$10,000,000.00",
		-250: "-$2.50", 9007199254740993: "$90,071,992,547,409.93", math.MinInt64: "-$92,233,720,368,547,758.08",
	} {
		if got := dollars(cents); got != want {
			t.Errorf("dollars(%d) = %q, want %q", cents, got, want)
		}
	}
	for micro, want := range map[int64]string{0: "$0.0000", 4200: "$0.0042", 1_500_000: "$1.5000", 123: "$0.000123", 1_234_567_890: "$1,234.56789"} {
		if got := microDollars(micro); got != want {
			t.Errorf("microDollars(%d) = %q, want %q", micro, got, want)
		}
	}
}

// Browsers drop tabs and newlines from an address, so "/<tab>/evil.example" is read as
// "//evil.example", which is another site.
func TestLoginOnlyReturnsToThisSite(t *testing.T) {
	for next, want := range map[string]string{
		"/cases/1": "/cases/1", "": "/", "https://evil.example": "/", "//evil.example": "/",
		`/\evil.example`: "/", "/\t/evil.example": "/", "/\n/evil.example": "/", "/\x00/evil.example": "/",
	} {
		if got := safeNext(next); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", next, got, want)
		}
	}
}
