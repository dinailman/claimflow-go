package triage

import (
	"slices"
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
	// Source says where the claims came from when no live model gave them, such as a
	// recorded answer. It is empty for a live answer.
	Source string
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
	Source        string   `json:"source,omitempty"` // as in Claims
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
		return &Extraction{FailureReason: "The extractor returned an unknown dispute category.", Source: claims.Source}
	// Written so that NaN, for which every comparison is false, fails too.
	case !(claims.Confidence >= 0 && claims.Confidence <= 1):
		return &Extraction{FailureReason: "The extractor returned a confidence outside 0 to 1.", Source: claims.Source}
	// PostgreSQL cannot store either, so saving would fail and leave the case stuck.
	case !utf8.ValidString(claims.QuotedClause) || strings.ContainsRune(claims.QuotedClause, 0):
		return &Extraction{FailureReason: "The extractor returned a quoted clause that is not valid text.", Source: claims.Source}
	}
	return &Extraction{
		Category:      category,
		QuotedClause:  claims.QuotedClause,
		QuoteVerified: quoteAppears(report, claims.QuotedClause),
		Confidence:    claims.Confidence,
		Source:        claims.Source,
	}
}

// quoteAppears reports whether the report contains the quote as whole words, ignoring
// case and the amount of spacing. Punctuation inside the quote must match.
func quoteAppears(report, quote string) bool {
	_, _, found := QuoteSpan(report, quote)
	return found
}

// QuoteSpan finds the first place the quote appears in the report under the rule above
// and returns it as byte offsets into the original report, so that a page can mark the
// words as written. Verification uses this same function, so what is marked is exactly
// what was verified.
func QuoteSpan(report, quote string) (start, end int, found bool) {
	text, want := normalise(report), normalise(quote).runes
	if !slices.ContainsFunc(want, isWordRune) {
		return 0, 0, false
	}
	for i := 0; i+len(want) <= len(text.runes); i++ {
		j := i + len(want)
		if slices.Equal(text.runes[i:j], want) && !splitsWord(text.runes, i) && !splitsWord(text.runes, j) {
			return text.starts[i], text.ends[j-1], true
		}
	}
	return 0, 0, false
}

// normalised is lower-cased text with each run of whitespace collapsed to one space and
// the ends trimmed. starts and ends give, for each rune, the byte range of the original
// text it came from, so a match can be traced back to the words as written.
type normalised struct {
	runes        []rune
	starts, ends []int
}

func normalise(s string) normalised {
	var n normalised
	for i, r := range s {
		// Not RuneLen: U+FFFD stands for a broken byte, but can also be in the text itself.
		_, size := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			switch {
			case len(n.runes) == 0:
				// leading whitespace is dropped
			case n.runes[len(n.runes)-1] == ' ':
				n.ends[len(n.ends)-1] = i + size
			default:
				n.runes, n.starts, n.ends = append(n.runes, ' '), append(n.starts, i), append(n.ends, i+size)
			}
			continue
		}
		n.runes, n.starts, n.ends = append(n.runes, unicode.ToLower(r)), append(n.starts, i), append(n.ends, i+size)
	}
	// Trailing whitespace is dropped too.
	if k := len(n.runes); k > 0 && n.runes[k-1] == ' ' {
		n.runes, n.starts, n.ends = n.runes[:k-1], n.starts[:k-1], n.ends[:k-1]
	}
	return n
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
