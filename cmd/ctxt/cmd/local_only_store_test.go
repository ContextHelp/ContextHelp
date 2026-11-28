package cmd

import (
	"errors"
	"strings"
	"testing"

	"hop.top/kit/go/console/output"
)

// A named server.urls entry is a remote endpoint with no local store:
// the commands that open the store directly refuse it up front, naming
// the endpoint, with a usage error rather than the local-instance
// PREREQUISITE.
func TestStoreCommandsRefuseNamedEndpoint(t *testing.T) {
	for _, args := range [][]string{{"doctor"}, {"upgrade", "plan"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			db := setupTestDB(t)
			appendConfig(t, db, namedEndpoints("https://decoy.example.invalid", "https://pers.example.invalid"))
			writeCurrentInstance(t, "home")

			out, err := db.exec(args...)
			if err == nil {
				t.Fatalf("want refusal for a remote endpoint, got:\n%s", out)
			}
			msg := err.Error()
			if strings.Contains(msg, "no running dpkms instance") {
				t.Errorf("remote endpoint read as a local process name: %v", err)
			}
			for _, want := range []string{`"home"`, "direct store access"} {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q missing %q", msg, want)
				}
			}
			if got := ExitCodeFor(err); got != output.ExitUsage {
				t.Errorf("exit = %d, want %d", got, output.ExitUsage)
			}
			var e *output.Error
			if !errors.As(err, &e) || e.SuggestedFix == "" {
				t.Errorf("want an envelope with a suggested fix, got %#v", err)
			}
		})
	}
}

// With no instance selected the commands still open the configured
// local store.
func TestStoreCommandsLocalStillWork(t *testing.T) {
	db := setupTestDB(t)
	if _, err := db.exec("doctor"); err != nil {
		t.Fatalf("doctor: %v", err)
	}
	if _, err := db.exec("upgrade", "plan"); err != nil {
		t.Fatalf("upgrade plan: %v", err)
	}
}
