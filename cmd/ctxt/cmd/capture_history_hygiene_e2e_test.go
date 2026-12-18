package cmd

import (
	"strings"
	"testing"
	"time"
)

// capture history applies the same hygiene as capture tabs: under strict
// a visit carrying a credential key or on an admin console is refused,
// and the credential value is neither sent nor printed.
func TestCaptureHistory_HygieneStrict(t *testing.T) {
	now := hNow()
	ok := hVisit("https://example.com/a", now.Add(-time.Hour))
	token := hVisit(tabToken.URL, now.Add(-50*time.Minute))
	console := hVisit(tabConsole.URL, now.Add(-40*time.Minute))
	webmail := hVisit(tabWebmail.URL, now.Add(-30*time.Minute))

	e := newHistoryEnv(t, hygieneStrict, ok, token, console, webmail)
	out, errOut := e.mustRun(0, historyArgs("--dry-run")...)
	for _, want := range []string{"credential_query_key", "preset:strict/admin_consoles", "preset:default/webmail", "1 would be sent, 3 denied"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out+errOut, tokenValue) {
		t.Errorf("dry run prints the credential value:\n%s\n%s", out, errOut)
	}

	out, errOut = e.mustRun(0, historyArgs()...)
	if sent := e.sentURLs(); len(sent) != 1 || sent[0] != ok.URL {
		t.Errorf("sent %q, want only %s", sent, ok.URL)
	}
	for _, r := range e.requests() {
		if strings.Contains(r.Body.Content+r.Body.Source, tokenValue) {
			t.Errorf("a request carries the credential value: %+v", r.Body)
		}
	}
	if strings.Contains(out+errOut, tokenValue) {
		t.Errorf("output prints the credential value:\n%s\n%s", out, errOut)
	}
}
