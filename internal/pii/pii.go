// Package pii finds the personal values a share policy masks in visible
// text (ADR-080 §2 "redact"): email addresses, phone numbers and IP
// addresses. Detection is the redaction library's Presidio rule pack
// (redact.LoadPresidio), narrowed to those three categories; nothing
// here carries its own pattern.
package pii

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"hop.top/kit/go/core/redact"
)

// The categories a policy may mask or reveal.
const (
	Email = "email"
	Phone = "phone"
	IP    = "ip"
)

// Categories lists every supported category, sorted.
var Categories = []string{Email, IP, Phone}

// ruleCategory maps the Presidio rule ids used to their category. Rules
// not listed (cards, national ids, passports) are not loaded.
var ruleCategory = map[string]string{
	"email":      Email,
	"phone-e164": Phone,
	"phone-us":   Phone,
	"ipv4":       IP,
	"ipv6":       IP,
}

// unsupported names categories a policy may not use, with the reason.
var unsupported = map[string]string{
	"address": "no reliable rule detects a postal address",
}

// CheckCategory reports whether c is a category a policy may mask or
// reveal: one of Categories. A category without a detection rule is
// refused rather than accepted and silently left unmasked.
func CheckCategory(c string) error {
	if slices.Contains(Categories, c) {
		return nil
	}
	if why, ok := unsupported[c]; ok {
		return fmt.Errorf("category %q is not supported: %s, so it cannot be masked (supported: %s)", c, why, strings.Join(Categories, ", "))
	}
	return fmt.Errorf("unknown category %q (supported: %s)", c, strings.Join(Categories, ", "))
}

// Token is the category form of a masked value: "[email]".
func Token(category string) string { return "[" + category + "]" }

// Span is one detected value: its byte offsets in the text and its
// category.
type Span struct {
	Start, End int
	Category   string
}

var (
	detectorOnce sync.Once
	detector     *redact.Redactor
)

// load builds the detector from the Presidio pack, honouring the
// library's rule path override. A pack that fails to load, or lacks a
// rule for a supported category, is a broken build: masking would
// silently stop, so it panics instead.
func load() *redact.Redactor {
	detectorOnce.Do(func() {
		rules, err := redact.LoadPresidio(redact.DefaultPresidioPath())
		if err != nil {
			panic(fmt.Sprintf("pii: load presidio rules: %v", err))
		}
		covered := map[string]bool{}
		r := redact.New()
		for _, rule := range rules {
			c, ok := ruleCategory[rule.ID()]
			if !ok {
				continue
			}
			alts, err := alternativeRules(rule)
			if err != nil {
				panic(fmt.Sprintf("pii: %v", err))
			}
			r.AddRules(alts...)
			covered[c] = true
		}
		for _, c := range Categories {
			if !covered[c] {
				panic(fmt.Sprintf("pii: the presidio rules hold no rule for %s", c))
			}
		}
		detector = r
	})
	return detector
}

// alternativeRules returns rule as one rule per top-level alternative of
// its pattern, each under the rule's id. Go regexps prefer the leftmost
// alternative, so a pattern whose shorter alternative comes first stops
// early: the IPv6 rule matches "2001:db8::" in "2001:db8::1" and would
// leave the "1" in the text. As separate rules every alternative
// matches, and the redactor merges the overlapping hits into one span:
// the longest value any alternative finds is masked.
func alternativeRules(rule redact.Rule) ([]redact.Rule, error) {
	alts := splitAlternatives(rule.Pattern())
	if len(alts) < 2 {
		return []redact.Rule{rule}, nil
	}
	out := make([]redact.Rule, 0, len(alts))
	for _, a := range alts {
		spec := rule.Spec()
		spec.Regex = a
		r, err := redact.CompileRule(spec)
		if err != nil {
			return nil, fmt.Errorf("rule %s: alternative %q: %w", rule.ID(), a, err)
		}
		out = append(out, r)
	}
	return out, nil
}

// splitAlternatives splits pattern at its top-level "|": outside any
// group and character class, and not escaped.
func splitAlternatives(pattern string) []string {
	var out []string
	depth, start := 0, 0
	inClass := false
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '\\':
			i++
		case inClass:
			if c == ']' {
				inClass = false
			}
		case c == '[':
			inClass = true
			// A "]" right after "[" or "[^" is a literal member.
			if i+1 < len(pattern) && pattern[i+1] == '^' {
				i++
			}
			if i+1 < len(pattern) && pattern[i+1] == ']' {
				i++
			}
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == '|' && depth == 0:
			out = append(out, pattern[start:i])
			start = i + 1
		}
	}
	return append(out, pattern[start:])
}

// Spans returns the values detected in s, in order, never overlapping.
func Spans(s string) []Span {
	if s == "" {
		return nil
	}
	found := load().Spans(s)
	out := make([]Span, 0, len(found))
	for _, f := range found {
		out = append(out, Span{Start: f.Start, End: f.End, Category: ruleCategory[f.RuleID]})
	}
	return out
}

// Value is one value Mask replaced: its category and the text as
// written.
type Value struct {
	Category, Text string
}

// Mask returns s with every value of a category in masked replaced:
// by its Token, or, when partial is set, by its partial form where the
// category has one (an email shows as "s…@acme.com"; a phone number or
// an IP address has none and shows as its Token). It also returns the
// values replaced, in order.
func Mask(s string, masked []string, partial bool) (string, []Value) {
	if len(masked) == 0 {
		return s, nil
	}
	var values []Value
	out := replace(s, func(sp Span, v string) (string, bool) {
		if !slices.Contains(masked, sp.Category) {
			return "", false
		}
		values = append(values, Value{Category: sp.Category, Text: v})
		if partial && sp.Category == Email {
			return partialEmail(v), true
		}
		return Token(sp.Category), true
	})
	return out, values
}

// Split returns s with every detected value replaced by its Token, and
// the values replaced, per category, in order.
func Split(s string) (string, map[string][]string) {
	values := map[string][]string{}
	out := replace(s, func(sp Span, v string) (string, bool) {
		values[sp.Category] = append(values[sp.Category], v)
		return Token(sp.Category), true
	})
	return out, values
}

// replace rewrites the spans of s fn accepts with what it returns.
func replace(s string, fn func(Span, string) (string, bool)) string {
	spans := Spans(s)
	if len(spans) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, sp := range spans {
		rep, ok := fn(sp, s[sp.Start:sp.End])
		if !ok {
			continue
		}
		b.WriteString(s[last:sp.Start])
		b.WriteString(rep)
		last = sp.End
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// partialEmail is the first character of the local part, an ellipsis
// and the domain.
func partialEmail(v string) string {
	at := strings.LastIndexByte(v, '@')
	if at <= 0 {
		return Token(Email)
	}
	r, _ := utf8.DecodeRuneInString(v)
	return string(r) + "…" + v[at:]
}
