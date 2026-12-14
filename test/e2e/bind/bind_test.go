//go:build unix

// Package bind_test checks where a built, protected `dpkms serve` binds
// its HTTP and gRPC listeners: every interface by default, loopback with
// server.bind: loopback, keys enforced either way. Skipped under -short.
package bind_test

import (
	"context"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	pb "github.com/ideacrafterslabs/ctxt/internal/server/grpc/pb"
	"github.com/ideacrafterslabs/ctxt/internal/testguard"
	"github.com/ideacrafterslabs/ctxt/test/testutil"
)

func TestMain(m *testing.M) {
	os.Exit(testguard.Main(m, nil, "ctxt", "dpkms"))
}

// protected is the server section of a protected instance that mints no
// sign-in links, with bind set when non-empty.
func protected(bind string) map[string]any {
	server := map[string]any{
		"access": "protected",
		"auth":   map[string]any{"sign_in": []string{}},
	}
	if bind != "" {
		server["bind"] = bind
	}
	return map[string]any{"server": server}
}

// listening returns the address serve announced for the listener named
// label ("HTTP", "gRPC").
func listening(t *testing.T, d *testutil.Dpkms, label string) string {
	t.Helper()
	prefix := label + " server listening on "
	for _, line := range strings.Split(d.Output(), "\n") {
		if addr, ok := strings.CutPrefix(line, prefix); ok {
			return strings.TrimSpace(addr)
		}
	}
	t.Fatalf("serve announced no %s listener:\n%s", label, d.Output())
	return ""
}

// assertHost checks label listens on port at host: "127.0.0.1", or
// "all" for every interface (Go reports a 0.0.0.0 listener as [::]).
func assertHost(t *testing.T, d *testutil.Dpkms, label, host string, port int) {
	t.Helper()
	addr := listening(t, d, label)
	gotHost, gotPort, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("%s listens on %q: %v", label, addr, err)
	}
	ip := net.ParseIP(gotHost)
	ok := gotPort == strconv.Itoa(port) && ip != nil
	if host == "all" {
		ok = ok && ip.IsUnspecified()
	} else {
		ok = ok && ip.Equal(net.ParseIP(host))
	}
	if !ok {
		t.Errorf("%s listens on %s, want %s on port %d", label, addr, host, port)
	}
}

// assertKeysEnforced: a request without a key is refused on both
// listeners, and the owner's key is accepted over HTTP.
func assertKeysEnforced(t *testing.T, d *testutil.Dpkms) {
	t.Helper()
	get := func(token string) int {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, d.URL+"/api/v1/objects", nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET /api/v1/objects: %v", err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := get(""); code != http.StatusUnauthorized {
		t.Errorf("HTTP without a key: %d, want 401", code)
	}
	if code := get(d.Token(dpkmstest.RoleAdmin)); code != http.StatusOK {
		t.Errorf("HTTP with the owner key: %d, want 200", code)
	}

	conn, err := grpc.NewClient(net.JoinHostPort("127.0.0.1", strconv.Itoa(d.Instance.GRPCPort)),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = pb.NewJobServiceClient(conn).ListJobs(ctx, &pb.ListJobsRequest{})
	if status.Code(err) != codes.Unauthenticated {
		t.Errorf("gRPC without a key: %v, want Unauthenticated", err)
	}
}

// Default protected access still binds every interface.
func TestProtectedBindsAllInterfacesByDefault(t *testing.T) {
	d := testutil.StartDpkms(t, testutil.WithDpkmsConfig(protected("")))
	assertHost(t, d, "HTTP", "all", d.Instance.Port)
	assertHost(t, d, "gRPC", "all", d.Instance.GRPCPort)
	assertKeysEnforced(t, d)
}

// server.bind: loopback keeps HTTP and gRPC on 127.0.0.1 and changes
// nothing about who may call them.
func TestProtectedLoopbackBind(t *testing.T) {
	d := testutil.StartDpkms(t, testutil.WithDpkmsConfig(protected("loopback")))
	assertHost(t, d, "HTTP", "127.0.0.1", d.Instance.Port)
	assertHost(t, d, "gRPC", "127.0.0.1", d.Instance.GRPCPort)
	assertKeysEnforced(t, d)
}
