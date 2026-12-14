package http

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// Every row declares exactly one of a command or an exemption
// (ADR-093 §2). Whether the command exists is checked in the ctxt and
// dpkms command packages, which own the cobra trees.
func TestRoutesDeclareCommandOrExemption(t *testing.T) {
	for _, rt := range APIRouteSpecs() {
		key := routeKey(rt.Method, rt.Pattern)
		switch {
		case rt.CLI == "" && rt.Exempt == nil:
			t.Errorf("%s declares neither a command (CLI) nor an exemption", key)
		case rt.CLI != "" && rt.Exempt != nil:
			t.Errorf("%s declares both a command (%q) and an exemption (%s)", key, rt.CLI, rt.Exempt.ExemptKind())
		case rt.CLI != "" && strings.TrimSpace(rt.CLI) != rt.CLI:
			t.Errorf("%s: command %q has surrounding space", key, rt.CLI)
		}
	}
}

// The exempt rows are exactly the pinned set: a new exempt row fails, a
// row whose reason differs from its pin fails, and a pin whose route now
// has a command (or no longer exists) fails, so the list only shrinks.
func TestExemptionsArePinned(t *testing.T) {
	pinned := map[string]ExemptReason{}
	for _, p := range pinnedExemptions {
		key := routeKey(p.Method, p.Pattern)
		if _, dup := pinned[key]; dup {
			t.Errorf("%s is pinned twice", key)
		}
		pinned[key] = p.Reason
	}
	rows := map[string]RouteSpec{}
	for _, rt := range APIRouteSpecs() {
		key := routeKey(rt.Method, rt.Pattern)
		rows[key] = rt
		if rt.Exempt == nil {
			continue
		}
		want, ok := pinned[key]
		if !ok {
			t.Errorf("%s is exempt (%s) but not pinned in exemptions_pinned.go: ship the command instead", key, rt.Exempt.ExemptKind())
			continue
		}
		if want != rt.Exempt {
			t.Errorf("%s: row exemption %+v differs from its pin %+v", key, rt.Exempt, want)
		}
	}
	for key := range pinned {
		rt, ok := rows[key]
		switch {
		case !ok:
			t.Errorf("stale pin: %s is not a route; delete the pin", key)
		case rt.CLI != "":
			t.Errorf("stale pin: %s now has a command (%q); delete the pin in the same commit", key, rt.CLI)
		}
	}
	waivers := 0
	for _, p := range pinnedExemptions {
		if _, ok := p.Reason.(ExemptOwnerWaiver); ok {
			waivers++
		}
	}
	if waivers > maxOwnerWaivers {
		t.Errorf("%d owner-waived rows pinned, %d granted: the waiver list only shrinks", waivers, maxOwnerWaivers)
	}
}

// placeholder follow-ups and tracker ids are refused: the repo carries a
// plain description of the follow-up, never a tracker reference.
var (
	followUpPlaceholder = regexp.MustCompile(`(?i)^(to file|tbd|todo|n/?a)$|\b(tbd|todo)\b`)
	trackerID           = regexp.MustCompile(`\b[A-Z]-\d{3,}\b`)
)

// checkWaiver returns why a waiver's end date or follow-up is not
// acceptable on now's date, or "".
func checkWaiver(until time.Time, followUp string, now time.Time) []string {
	var bad []string
	today := now.UTC().Truncate(24 * time.Hour)
	switch {
	case until.IsZero():
		bad = append(bad, "has no end date (Until)")
	case !until.After(today):
		bad = append(bad, fmt.Sprintf("expired %s: ship the command or record an owner extension", until.Format(time.DateOnly)))
	}
	f := strings.TrimSpace(followUp)
	switch {
	case f == "":
		bad = append(bad, "has an empty FollowUp")
	case len(strings.Fields(f)) < 3:
		bad = append(bad, fmt.Sprintf("FollowUp %q is under three words", f))
	case followUpPlaceholder.MatchString(f):
		bad = append(bad, fmt.Sprintf("FollowUp %q is a placeholder", f))
	}
	if trackerID.MatchString(f) {
		bad = append(bad, fmt.Sprintf("FollowUp %q carries a tracker id", f))
	}
	return bad
}

// Every waiver is dated, unexpired and owned (ADR-093 §2); the message
// text waiver is held to the same rule.
func TestExemptionWaiversAreDatedAndOwned(t *testing.T) {
	now := time.Now()
	for _, p := range pinnedExemptions {
		w, ok := p.Reason.(ExemptOwnerWaiver)
		if !ok {
			continue
		}
		if strings.TrimSpace(w.Group) == "" {
			t.Errorf("waiver for %s has no group", routeKey(p.Method, p.Pattern))
		}
		for _, why := range checkWaiver(w.Until, w.FollowUp, now) {
			t.Errorf("waiver for %s %s", routeKey(p.Method, p.Pattern), why)
		}
	}
	for _, why := range checkWaiver(messageTextWaiver.Until, messageTextWaiver.FollowUp, now) {
		t.Errorf("message text waiver %s", why)
	}
}

func TestCheckWaiverRefusals(t *testing.T) {
	now := day(2026, 12, 14)
	ok := "ctxt alias add, list over /aliases"
	cases := []struct {
		name     string
		until    time.Time
		followUp string
		want     string
	}{
		{"valid", day(2027, 1, 1), ok, ""},
		{"no end date", time.Time{}, ok, "no end date"},
		{"expired today", now, ok, "expired 2026-12-14"},
		{"expired", day(2026, 1, 1), ok, "expired"},
		{"empty follow-up", day(2027, 1, 1), "  ", "empty FollowUp"},
		{"two words", day(2027, 1, 1), "ship it", "under three words"},
		{"placeholder", day(2027, 1, 1), "TBD later on", "placeholder"},
		{"to file", day(2027, 1, 1), "to file", "under three words"},
		{"tracker id", day(2027, 1, 1), "see Z-404 for the commands", "tracker id"},
	}
	for _, c := range cases {
		got := strings.Join(checkWaiver(c.until, c.followUp, now), "; ")
		if c.want == "" && got != "" || c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// Permanent exemptions come from the closed set of ADR-093 §5, each with
// a reason, and cover exactly the routes the owner accepted.
func TestPermanentExemptionsAreClosed(t *testing.T) {
	closed := map[PermanentCategory]bool{
		PermanentFederationPush: true, PermanentUISession: true, PermanentMCP: true, PermanentStewardElevation: true,
	}
	want := []string{
		"ANY /mcp", "ANY /mcp/", "DELETE /steward/grants/{id}/elevate", "DELETE /ui/session",
		"POST /federation/push", "POST /steward/grants/{id}/elevate",
	}
	var got []string
	for _, p := range pinnedExemptions {
		perm, ok := p.Reason.(ExemptPermanent)
		if !ok {
			continue
		}
		key := routeKey(p.Method, p.Pattern)
		got = append(got, key)
		if !closed[perm.Category] {
			t.Errorf("%s: category %q is not one of the permanent categories", key, perm.Category)
		}
		if strings.TrimSpace(perm.Reason) == "" {
			t.Errorf("%s: permanent exemption without a reason", key)
		}
	}
	sort.Strings(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("permanently exempt routes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A pending row names the command it waits for in plain words, so the
// pin says what clears it: a ctxt or dpkms command line, never a label.
func TestPendingExemptionsNameTheCommand(t *testing.T) {
	for _, p := range pinnedExemptions {
		pend, ok := p.Reason.(ExemptPendingCommand)
		if !ok {
			continue
		}
		key := routeKey(p.Method, p.Pattern)
		cmd := strings.TrimSpace(pend.Command)
		if !strings.HasPrefix(cmd, "ctxt ") && !strings.HasPrefix(cmd, "dpkms ") {
			t.Errorf("%s: pending command %q does not name a ctxt or dpkms command", key, pend.Command)
		}
		if pendingLabel.MatchString(cmd) {
			t.Errorf("%s: pending command %q carries a label, not a command", key, pend.Command)
		}
	}
}

// No pinned row waits for a command: each pending row was deleted by
// the commit that shipped the command it named, so none reaches a
// merge. A row that needs one now ships its command instead.
func TestNoPendingExemptions(t *testing.T) {
	var pending []string
	for _, p := range pinnedExemptions {
		if _, ok := p.Reason.(ExemptPendingCommand); ok {
			pending = append(pending, routeKey(p.Method, p.Pattern))
		}
	}
	for _, rt := range APIRouteSpecs() {
		if _, ok := rt.Exempt.(ExemptPendingCommand); ok {
			pending = append(pending, routeKey(rt.Method, rt.Pattern)+" (route row)")
		}
	}
	if len(pending) > 0 {
		t.Errorf("%d pending exemption(s) left; ship the command and delete the pin:\n%s", len(pending), strings.Join(pending, "\n"))
	}
}

// pendingLabel is a bare letter-and-number label: a pending row names
// a command instead.
var pendingLabel = regexp.MustCompile(`\b[A-Z]\d+\b`)

// adrPath is ADR-093, which carries the waiver list as Attachment A.
var adrPath = filepath.Join("..", "..", "..", "docs", "decisions", "ADR-093-cli-is-the-api.md")

// renderAttachmentA renders the owner waivers as ADR-093 Attachment A's
// two tables: the groups, then the rows.
func renderAttachmentA() string {
	var b strings.Builder
	b.WriteString("| Group | Follow-up | End date |\n|---|---|---|\n")
	seen := map[string]bool{}
	var rows []string
	n := 0
	for _, p := range pinnedExemptions {
		w, ok := p.Reason.(ExemptOwnerWaiver)
		if !ok {
			continue
		}
		if !seen[w.Group] {
			seen[w.Group] = true
			fmt.Fprintf(&b, "| %s | %s | %s |\n", w.Group, w.FollowUp, w.Until.Format(time.DateOnly))
		}
		n++
		rows = append(rows, fmt.Sprintf("| %d | %s | `%s` | %s | %s |", n, p.Method, p.Pattern, w.Group, w.Until.Format(time.DateOnly)))
	}
	b.WriteString("\n| # | Method | Pattern | Group | Until |\n|---|---|---|---|---|\n")
	b.WriteString(strings.Join(rows, "\n"))
	b.WriteString("\n")
	return b.String()
}

// ADR-093 Attachment A is generated from the pinned waivers: one source.
func TestADRAttachmentAMatchesPinnedWaivers(t *testing.T) {
	raw, err := os.ReadFile(adrPath)
	if err != nil {
		t.Fatal(err)
	}
	adr := string(raw)
	start := strings.Index(adr, "## Attachment A")
	end := strings.Index(adr, "## Attachment B")
	if start < 0 || end < start {
		t.Fatalf("%s: Attachment A or B heading missing", adrPath)
	}
	section := adr[start:end]
	var tables []string
	for _, line := range strings.Split(section, "\n") {
		if strings.HasPrefix(line, "|") {
			tables = append(tables, line)
		} else if len(tables) > 0 && tables[len(tables)-1] != "" {
			tables = append(tables, "")
		}
	}
	got := strings.TrimSpace(strings.Join(tables, "\n"))
	want := strings.TrimSpace(renderAttachmentA())
	if got != want {
		t.Errorf("ADR-093 Attachment A differs from exemptions_pinned.go; replace its tables with:\n%s", want)
	}
}

// renderAttachmentBSites renders the message-text waiver's sites as
// ADR-093 Attachment B's site table.
func renderAttachmentBSites() string {
	var b strings.Builder
	b.WriteString("| # | File | Function |\n|---|---|---|\n")
	for i, s := range messageTextWaiver.Sites {
		fmt.Fprintf(&b, "| %d | `%s` | `%s` |\n", i+1, s.File, s.Func)
	}
	return b.String()
}

// ADR-093 Attachment B's site list is generated from the pinned waiver:
// one source.
func TestADRAttachmentBMatchesPinnedSites(t *testing.T) {
	raw, err := os.ReadFile(adrPath)
	if err != nil {
		t.Fatal(err)
	}
	adr := string(raw)
	start := strings.Index(adr, "## Attachment B")
	if start < 0 {
		t.Fatalf("%s: Attachment B heading missing", adrPath)
	}
	section := adr[start:]
	if end := strings.Index(section, "\n---"); end >= 0 {
		section = section[:end]
	}
	i := strings.Index(section, "| # | File | Function |")
	if i < 0 {
		t.Fatalf("ADR-093 Attachment B has no site table; add:\n%s", renderAttachmentBSites())
	}
	var rows []string
	for _, line := range strings.Split(section[i:], "\n") {
		if !strings.HasPrefix(line, "|") {
			break
		}
		rows = append(rows, line)
	}
	got := strings.Join(rows, "\n") + "\n"
	if want := renderAttachmentBSites(); got != want {
		t.Errorf("ADR-093 Attachment B's site table differs from exemptions_pinned.go; replace it with:\n%s", want)
	}
}
