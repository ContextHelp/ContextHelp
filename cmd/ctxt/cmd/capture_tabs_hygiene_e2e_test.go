package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/browser/chromium/chromiumtest"
)

// URL hygiene at the strict level (ADR-081): `capture tabs` refuses an
// admin console and a URL whose query carries a credential-shaped key
// (token, key, code, session), sends what is left, and never prints or
// sends the credential value. These tests state the requirement; a
// subtest named "known gap:" is expected to fail until the hygiene
// presets exist.

const hygieneStrict = `capture:
  url_filter:
    hygiene:
      preset: strict
`

// tokenValue is the credential every credential-key tab carries; it must
// not reach the server or the terminal.
const tokenValue = "s3cr3t-reset-value-7f3a"

var (
	tabToken   = chromiumtest.Tab{URL: "https://app.example.com/reset?token=" + tokenValue, Title: "Reset password"}
	tabKey     = chromiumtest.Tab{URL: "https://files.example.com/dl?id=7&key=" + tokenValue, Title: "Download"}
	tabCode    = chromiumtest.Tab{URL: "https://sso.example.org/callback?code=" + tokenValue, Title: "Signing in"}
	tabSession = chromiumtest.Tab{URL: "https://app.example.net/view?session=" + tokenValue, Title: "Viewer"}
	tabConsole = chromiumtest.Tab{URL: "https://console.aws.amazon.com/ec2/home?region=eu-west-1", Title: "EC2 console"}
	// tabWebmail is in the default level, which strict includes.
	tabWebmail = chromiumtest.Tab{URL: "https://mail.google.com/mail/u/0/#inbox", Title: "Inbox"}
)

var hygieneRefused = []chromiumtest.Tab{tabToken, tabKey, tabCode, tabSession, tabConsole, tabWebmail}

func TestCaptureTabs_HygieneStrict_Send(t *testing.T) {
	tabs := append([]chromiumtest.Tab{tabA}, hygieneRefused...)
	e := newTabsEnv(t, hygieneStrict, workProfile(time.Now(), tabs...))

	out, errOut, code := e.run(tabsArgs()...)
	sent := e.sentURLs()

	t.Run("a config naming the strict hygiene preset is read and the capture runs", func(t *testing.T) {
		if code != 0 {
			t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
		}
	})
	t.Run("an ordinary page is still sent", func(t *testing.T) {
		if !containsString(sent, tabA.URL) {
			t.Fatalf("sent %q, want it to include %s", sent, tabA.URL)
		}
	})
	for _, tab := range hygieneRefused {
		t.Run("known gap: refused, not sent: "+tab.Title, func(t *testing.T) {
			if code != 0 {
				t.Fatalf("capture did not run (exit %d), so nothing shows the URL refused:\n%s", code, errOut)
			}
			for _, u := range sent {
				if u == tab.URL || strings.Contains(u, hostOf(tab.URL)) {
					t.Fatalf("sent %s; the strict preset refuses it", u)
				}
			}
		})
	}
	t.Run("known gap: the credential value reaches neither the server nor the terminal", func(t *testing.T) {
		for _, r := range e.requests() {
			if strings.Contains(r.Body.Content, tokenValue) || strings.Contains(r.Body.Source, tokenValue) {
				t.Errorf("a request carries the credential value: %+v", r.Body)
			}
		}
		if strings.Contains(out, tokenValue) || strings.Contains(errOut, tokenValue) {
			t.Errorf("output prints the credential value\nstdout:\n%s\nstderr:\n%s", out, errOut)
		}
	})
}

func TestCaptureTabs_HygieneStrict_DryRunNamesReasons(t *testing.T) {
	tabs := append([]chromiumtest.Tab{tabA}, hygieneRefused...)
	e := newTabsEnv(t, hygieneStrict, workProfile(time.Now(), tabs...))

	out, errOut, code := e.run(tabsArgs("--dry-run")...)

	t.Run("known gap: the dry run names the credential-key and admin-console reasons", func(t *testing.T) {
		if code != 0 {
			t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
		}
		for _, want := range []string{
			"credential_query_key",
			"preset:strict/admin_consoles",
			"preset:default/webmail",
			"1 would be sent, 6 denied",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("dry-run output missing %q:\n%s", want, out)
			}
		}
	})
	t.Run("known gap: the dry run prints no credential value", func(t *testing.T) {
		if strings.Contains(out, tokenValue) || strings.Contains(errOut, tokenValue) {
			t.Errorf("dry run prints the credential value\nstdout:\n%s\nstderr:\n%s", out, errOut)
		}
	})
	if got := e.requests(); len(got) != 0 {
		t.Fatalf("dry run sent %d requests", len(got))
	}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// hostOf is the host part of an absolute http(s) URL, for matching a sent
// URL that was rewritten (canonicalized) on the way out.
func hostOf(u string) string {
	rest := u[strings.Index(u, "://")+3:]
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		return rest[:i]
	}
	return rest
}
