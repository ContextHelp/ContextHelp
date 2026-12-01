package dpkmsclient_test

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// The client's compose request stays in step with what dpkms decodes.
func TestComposeWireParity(t *testing.T) {
	client, server := wireShape(reflect.TypeFor[dpkmsclient.ComposeRequest]()), wireShape(reflect.TypeFor[service.ComposeRequest]())
	if !reflect.DeepEqual(client, server) {
		t.Errorf("wire shapes differ\nclient: %v\nserver: %v", client, server)
	}
}

// The codes of a compose that cannot run are classed for the exit status:
// no usable language model is PREREQUISITE (70), a hosted writer for a
// viewer who may not have one is refused as 5, a budget refusal as usage.
func TestComposeErrorClasses(t *testing.T) {
	cases := []struct {
		status   int
		code     string
		wantCode string
		wantExit int
		fix      string
	}{
		{http.StatusServiceUnavailable, "NO_WRITER", output.CodePrerequisite, 70, "providers.llm"},
		{http.StatusServiceUnavailable, "COMPOSE_LOCAL_ONLY", output.CodePrerequisite, 70, "local_only"},
		{http.StatusForbidden, "COMPOSE_HOSTED_DENIED", output.CodeUnauthorized, 5, "allow_hosted_for_shared"},
		{http.StatusBadRequest, "COMPOSE_BUDGET", output.CodeUsage, 2, ""},
		{http.StatusBadRequest, "COMPOSE_UNPRICED", output.CodeUsage, 2, ""},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			srv, _ := countingServer(t, func(w http.ResponseWriter, _ *http.Request) {
				dpkmsError(w, tc.status, tc.code, "why")
			})
			c := newClient(t, dpkmsclient.Endpoint{URL: srv.URL})
			_, err := c.Compose(context.Background(), dpkmsclient.ComposeRequest{Query: "x"})
			e := envelope(t, err)
			if e.Code != tc.wantCode || e.ExitCode != tc.wantExit {
				t.Fatalf("got %s/%d, want %s/%d", e.Code, e.ExitCode, tc.wantCode, tc.wantExit)
			}
			if tc.fix != "" && !strings.Contains(e.SuggestedFix, tc.fix) {
				t.Errorf("suggested fix %q lacks %q", e.SuggestedFix, tc.fix)
			}
		})
	}
}
