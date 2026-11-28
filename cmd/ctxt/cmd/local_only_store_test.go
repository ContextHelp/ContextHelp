package cmd

import (
	"errors"
	"strings"
	"testing"

	"hop.top/kit/go/console/output"
)

// directStoreCommands are commands that open the store directly: each
// resolves --instance to a local database and so cannot serve a remote
// endpoint.
var directStoreCommands = [][]string{
	{"doctor"},
	{"upgrade", "plan"},
	{"audit", "list"},
	{"remind", "list"},
	{"resurface"},
	{"upgrade", "run", "--filter", "pipeline=text.long@v1"},
}

// selectors choose the instance by each of the three routes.
var instanceSelectors = []struct {
	name  string
	apply func(t *testing.T, args []string) []string
}{
	{"--instance", func(_ *testing.T, args []string) []string { return append([]string{"--instance", "home"}, args...) }},
	{"CTXT_INSTANCE", func(t *testing.T, args []string) []string {
		t.Setenv("CTXT_INSTANCE", "home")
		return args
	}},
	{"current-instance", func(t *testing.T, args []string) []string {
		writeCurrentInstance(t, "home")
		return args
	}},
}

// A named server.urls entry that no local instance answers to is a
// remote endpoint with no store on this machine: every direct-store
// command refuses it up front, naming the endpoint, with a usage error
// rather than the local-instance PREREQUISITE.
func TestStoreCommandsRefuseNamedEndpoint(t *testing.T) {
	for _, sel := range instanceSelectors {
		for _, args := range directStoreCommands {
			t.Run(sel.name+"/"+strings.Join(args, " "), func(t *testing.T) {
				db := setupTestDB(t)
				appendConfig(t, db, namedEndpoints("https://decoy.example.invalid", "https://pers.example.invalid"))

				out, err := db.exec(sel.apply(t, args)...)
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
				if !errors.As(err, &e) {
					t.Fatalf("want an envelope, got %#v", err)
				}
				for _, want := range []string{"ctxt instance use -", "CTXT_INSTANCE"} {
					if !strings.Contains(e.SuggestedFix, want) {
						t.Errorf("suggested fix %q missing %q", e.SuggestedFix, want)
					}
				}
			})
		}
	}
}

// A server.urls entry for a running local instance is local: by pidfile
// name, or by the loopback URL's port when the pidfile is named
// otherwise. The direct-store commands keep opening its store.
func TestStoreCommandsLocalNamedEntry(t *testing.T) {
	cases := []struct{ name, entryName string }{
		{"pidfile name", gateInstance},
		{"loopback port", "home"},
	}
	for _, tc := range cases {
		for _, args := range [][]string{{"doctor"}, {"upgrade", "plan"}} {
			t.Run(tc.name+"/"+strings.Join(args, " "), func(t *testing.T) {
				db := setupTestDB(t)
				_ = instanceDB(t) // pidfile gateInstance on port 59177
				appendConfig(t, db, "server:\n  urls:\n    - name: "+tc.entryName+"\n      url: http://127.0.0.1:59177\n")
				writeCurrentInstance(t, tc.entryName)
				if out, err := db.exec(args...); err != nil {
					t.Fatalf("%v: %v\n%s", args, err, out)
				}
			})
		}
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
