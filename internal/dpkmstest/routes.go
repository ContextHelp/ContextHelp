package dpkmstest

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"

	httpserver "github.com/ideacrafterslabs/ctxt/internal/server/http"
)

// RouteHit is one request a command made to an in-process instance:
// the command path that was running, the matched route and the status.
type RouteHit struct {
	// Command is the command path (without the binary name) that was
	// running when the request arrived, e.g. "capture page".
	Command string
	// Method is the request method.
	Method string
	// Pattern is the matched chi pattern, under the router's mount
	// point (e.g. "/api/v1/objects/{id}").
	Pattern string
	// Status is the response status.
	Status int
}

// routeLog is the process-wide record of requests that arrived while a
// command ran (see RunningCommand).
var routeLog struct {
	mu      sync.Mutex
	command string
	hits    []RouteHit
}

// RunningCommand marks path (the command path without the binary name)
// as the command a test is executing, until the returned func is
// called. Every request any in-process instance serves meanwhile is
// recorded against it. Requests that arrive while no command runs are
// not recorded: a test's own direct requests reach no command.
func RunningCommand(path string) (done func()) {
	routeLog.mu.Lock()
	routeLog.command = path
	routeLog.mu.Unlock()
	return func() {
		routeLog.mu.Lock()
		routeLog.command = ""
		routeLog.mu.Unlock()
	}
}

// RouteHits returns every recorded request, sorted by command, method
// and pattern.
func RouteHits() []RouteHit {
	routeLog.mu.Lock()
	out := append([]RouteHit(nil), routeLog.hits...)
	routeLog.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Command != b.Command {
			return a.Command < b.Command
		}
		if a.Pattern != b.Pattern {
			return a.Pattern < b.Pattern
		}
		return a.Method < b.Method
	})
	return out
}

// recordRoutes wraps the instance router: it hands the router a route
// context it can read back after the request, then records the matched
// pattern and the status against the running command.
func recordRoutes(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		routeLog.mu.Lock()
		command := routeLog.command
		routeLog.mu.Unlock()
		if command == "" {
			next.ServeHTTP(w, r)
			return
		}
		rctx := chi.NewRouteContext()
		r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		routeLog.mu.Lock()
		routeLog.hits = append(routeLog.hits, RouteHit{Command: command, Method: r.Method, Pattern: rctx.RoutePattern(), Status: sw.status})
		routeLog.mu.Unlock()
	})
}

// statusWriter keeps the status a handler wrote. Flush passes through
// so a streaming route still streams.
type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusWriter) WriteHeader(code int) {
	if !s.wrote {
		s.status, s.wrote = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	s.wrote = true
	return s.ResponseWriter.Write(b)
}

func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// DPKMSPrefix marks a route's command as a dpkms command
// ("dpkms:pipeline list"); any other command is a ctxt one.
const DPKMSPrefix = "dpkms:"

// CommandRoutes returns, for binary ("ctxt" or "dpkms"), each route row
// whose command belongs to that binary, keyed "METHOD /pattern" with
// the command path as value.
func CommandRoutes(binary string) map[string]string {
	out := map[string]string{}
	for _, rt := range httpserver.APIRouteSpecs() {
		if rt.CLI == "" {
			continue
		}
		cmd, isDPKMS := strings.CutPrefix(rt.CLI, DPKMSPrefix)
		if isDPKMS != (binary == "dpkms") {
			continue
		}
		method := rt.Method
		if method == "" {
			method = "ANY"
		}
		out[method+" "+rt.Pattern] = cmd
	}
	return out
}

// UnreachedRoutes returns, sorted, each route row of binary's commands
// (see CommandRoutes) that no recorded request reached through its
// named command with a non-5xx status, as "METHOD /pattern (command)".
func UnreachedRoutes(binary string) []string {
	reached := map[string]bool{}
	for _, h := range RouteHits() {
		if h.Status >= http.StatusInternalServerError {
			continue
		}
		pattern, ok := strings.CutPrefix(h.Pattern, "/api/v1")
		if !ok {
			continue
		}
		reached[h.Command+"\x00"+h.Method+" "+pattern] = true
		reached[h.Command+"\x00ANY "+pattern] = true
	}
	var out []string
	for key, cmd := range CommandRoutes(binary) {
		if !reached[cmd+"\x00"+key] {
			out = append(out, key+" ("+cmd+")")
		}
	}
	sort.Strings(out)
	return out
}

// WholePackageRan reports whether the running test binary ran every
// test of its package: no -run, -skip or -list filter. Reachability is
// only meaningful then.
func WholePackageRan() bool {
	for _, name := range []string{"test.run", "test.skip", "test.list"} {
		if f := flag.Lookup(name); f != nil && f.Value.String() != "" {
			return false
		}
	}
	return true
}

// CheckReachability is the reachability guard (ADR-093 §2) a command
// package's TestMain runs after its tests: when the whole package ran
// and passed, every route row of binary's commands must have been
// reached by its named command. It returns the exit code to use.
func CheckReachability(w io.Writer, binary string, code int) int {
	if code != 0 || !WholePackageRan() {
		return code
	}
	missed := UnreachedRoutes(binary)
	if len(missed) == 0 {
		return 0
	}
	fmt.Fprintf(w, "FAIL: %d route(s) not reached by their %s command with a non-5xx status "+
		"(add a command test against the in-process dpkms):\n", len(missed), binary)
	for _, m := range missed {
		fmt.Fprintf(w, "    %s\n", m)
	}
	return 1
}
