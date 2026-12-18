package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/browser/chromium/chromiumtest"
)

// URL hygiene at the strict level (ADR-081): `capture tabs` refuses an
// admin console and a URL whose query carries a credential-shaped key
// (token, key, code, session), sends what is left, and never prints or
// sends the credential value.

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
		t.Run("refused, not sent: "+tab.Title, func(t *testing.T) {
			if code != 0 {
				t.Fatalf("capture did not run (exit %d):\n%s", code, errOut)
			}
			for _, u := range sent {
				if u == tab.URL || strings.Contains(u, hostOf(tab.URL)) {
					t.Fatalf("sent %s; the strict preset refuses it", u)
				}
			}
		})
	}
	t.Run("the credential value reaches neither the server nor the terminal", func(t *testing.T) {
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

	t.Run("the dry run names the credential-key and admin-console reasons", func(t *testing.T) {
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
	t.Run("the dry run prints no credential value", func(t *testing.T) {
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

// With no hygiene configured the shipped default level applies: webmail
// is refused, an admin console and a credential key are not.
func TestCaptureTabs_HygieneDefaultLevelWithoutConfig(t *testing.T) {
	e := newTabsEnv(t, "", workProfile(time.Now(), tabA, tabWebmail, tabConsole))
	out, errOut, code := e.run(tabsArgs("--dry-run", "--format", "json")...)
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	for _, want := range []string{`(preset:default/webmail)`, `"would_send": 2`, `"denied": 1`, `"denied_by_preset": 1`} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %s:\n%s", want, out)
		}
	}
}

// A project config file (a cloned repository can ship one) cannot turn
// hygiene off: the setting is ignored and a warning names the key.
func TestCaptureTabs_HygieneProjectLayerCannotLower(t *testing.T) {
	e := newTabsEnv(t, "", workProfile(time.Now(), tabA, tabWebmail))
	user, err := os.ReadFile(e.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.home, "config", "contexthelp", "ctxt.yaml"), string(user))
	writeFile(t, filepath.Join(e.home, ".contexthelp", "ctxt.yaml"),
		"capture:\n  url_filter:\n    hygiene:\n      preset: \"off\"\n")

	// Without CTXT_CONFIG the cascade reads the user and project files.
	var env []string
	for _, kv := range e.env() {
		if !strings.HasPrefix(kv, "CTXT_CONFIG=") {
			env = append(env, kv)
		}
	}
	cmd := exec.Command(e.bin, tabsArgs("--dry-run")...)
	cmd.Env, cmd.Dir = env, e.home
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	if err := cmd.Run(); err != nil {
		t.Fatalf("run: %v\n%s\n%s", err, so.String(), se.String())
	}
	if !strings.Contains(so.String(), "preset:default/webmail") || !strings.Contains(so.String(), "1 would be sent, 1 denied") {
		t.Errorf("webmail not refused:\n%s", so.String())
	}
	if !strings.Contains(se.String(), "capture.url_filter.hygiene.preset in the project config is ignored") {
		t.Errorf("no warning naming the ignored key:\n%s", se.String())
	}
	if strings.Contains(se.String(), `"off"`) {
		t.Errorf("warning prints the value:\n%s", se.String())
	}
}

// capture presets lists the levels, the categories each enables and the
// rules of each category, and names the level in effect.
func TestCapturePresets_ListsLevelsAndCategories(t *testing.T) {
	e := newTabsEnv(t, hygieneStrict)
	out, errOut, code := e.run("capture", "presets")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	for _, want := range []string{"off", "minimal", "default", "strict", "admin_consoles", "webmail", "credential_query_key", "in effect: strict"} {
		if !strings.Contains(out, want) {
			t.Errorf("capture presets missing %q:\n%s", want, out)
		}
	}

	out, errOut, code = e.run("capture", "presets", "--format", "json")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	var doc struct {
		Effective struct {
			Level              string   `json:"level"`
			Categories         []string `json:"categories"`
			CredentialQueryKey bool     `json:"credential_query_key"`
		} `json:"effective"`
		Categories []struct {
			Name  string   `json:"name"`
			Level string   `json:"level"`
			Rules []string `json:"rules"`
		} `json:"categories"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if doc.Effective.Level != "strict" || !doc.Effective.CredentialQueryKey || !containsString(doc.Effective.Categories, "admin_consoles") {
		t.Errorf("effective = %+v", doc.Effective)
	}
	found := false
	for _, c := range doc.Categories {
		if c.Name == "webmail" {
			found = c.Level == "default" && containsString(c.Rules, "mail.google.com")
		}
	}
	if !found {
		t.Errorf("categories lack webmail at default with mail.google.com: %+v", doc.Categories)
	}
}
