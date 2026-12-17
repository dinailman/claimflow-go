package triage

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Category is the kind of problem an exception report describes.
type Category string

const (
	Damage             Category = "damage"
	Shortage           Category = "shortage"
	Late               Category = "late_delivery"
	UnauthorizedCharge Category = "unauthorized_charge"
	Other              Category = "other"
)

func (c Category) known() bool {
	switch c {
	case Damage, Shortage, Late, UnauthorizedCharge, Other:
		return true
	}
	return false
}

// Claims is what an extractor says about an exception report. Nothing in it has been
// checked, so it is only evidence once Assess has turned it into an Extraction.
type Claims struct {
	Category     string
	QuotedClause string
	Confidence   float64
}

// Extraction is the checked reading of an exception report. If FailureReason is set, the
// report could not be read and the other fields say nothing. The zero value is an
// unverified quote, which never supports a dispute.
type Extraction struct {
	FailureReason string   `json:"failure_reason,omitempty"`
	Category      Category `json:"category,omitempty"`
	QuotedClause  string   `json:"quoted_clause"`
	QuoteVerified bool     `json:"quote_verified"`
	Confidence    float64  `json:"confidence"`
}

// extraction checks the claims against the report. It returns nil only when there is
// neither a report nor anything claimed about one.
func (in Input) extraction() *Extraction {
	switch {
	case in.ExtractionFailure != "":
		return &Extraction{FailureReason: in.ExtractionFailure}
	case in.Claims != nil:
		return checkClaims(in.ExceptionReport, *in.Claims)
	case in.ExceptionReport != "":
		return &Extraction{FailureReason: "No extraction was attempted."}
	}
	return nil
}

func checkClaims(report string, claims Claims) *Extraction {
	category := Category(claims.Category)
	switch {
	case !category.known():
		return &Extraction{FailureReason: "The extractor returned an unknown dispute category."}
	// Written so that NaN, for which every comparison is false, fails too.
	case !(claims.Confidence >= 0 && claims.Confidence <= 1):
		return &Extraction{FailureReason: "The extractor returned a confidence outside 0 to 1."}
	// PostgreSQL cannot store either, so saving would fail and leave the case stuck.
	case !utf8.ValidString(claims.QuotedClause) || strings.ContainsRune(claims.QuotedClause, 0):
		return &Extraction{FailureReason: "The extractor returned a quoted clause that is not valid text."}
	}
	return &Extraction{
		Category:      category,
		QuotedClause:  claims.QuotedClause,
		QuoteVerified: quoteAppears(report, claims.QuotedClause),
		Confidence:    claims.Confidence,
	}
}

// quoteAppears reports whether the report contains the quote as whole words, ignoring
// case and the amount of spacing. Punctuation inside the quote must match.
func quoteAppears(report, quote string) bool {
	text, want := normalise(report), normalise(quote)
	if !strings.ContainsFunc(string(want), isWordRune) {
		return false
	}
	for start := 0; start+len(want) <= len(text); start++ {
		end := start + len(want)
		if string(text[start:end]) == string(want) && !splitsWord(text, start) && !splitsWord(text, end) {
			return true
		}
	}
	return false
}

func normalise(s string) []rune {
	return []rune(strings.ToLower(strings.Join(strings.Fields(s), " ")))
}

// splitsWord reports whether cutting text before index i would cut a word in two.
func splitsWord(text []rune, i int) bool {
	return i > 0 && i < len(text) && inWord(text, i-1) && inWord(text, i)
}

// inWord also counts punctuation that holds a word or number together, as in "can't",
// "non-damaged" and "1,250.50": quoting only part of those can change the meaning.
func inWord(text []rune, i int) bool {
	if isWordRune(text[i]) {
		return true
	}
	if i == 0 || i == len(text)-1 {
		return false
	}
	before, after := text[i-1], text[i+1]
	switch text[i] {
	case '\'', '’', '-':
		return isWordRune(before) && isWordRune(after)
	case '.', ',':
		return unicode.IsDigit(before) && unicode.IsDigit(after)
	}
	return false
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}
