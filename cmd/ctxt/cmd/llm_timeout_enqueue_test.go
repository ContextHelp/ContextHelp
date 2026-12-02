package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// analyzeBodyServer is a mock dpkms that keeps the JSON body of each
// POST /api/v1/analyze it accepts.
type analyzeBodyServer struct {
	*httptest.Server
	mu     sync.Mutex
	bodies []map[string]any
}

func newAnalyzeBodyServer(t *testing.T) *analyzeBodyServer {
	t.Helper()
	s := &analyzeBodyServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/health":
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/api/v1/analyze" && r.Method == http.MethodPost:
			raw, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			s.mu.Lock()
			s.bodies = append(s.bodies, m)
			s.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]string{"job_id": "job_1"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// resetLLMTimeoutFlags clears --llm-timeout between runs: cobra keeps flag
// values on the shared command tree.
func resetLLMTimeoutFlags(t *testing.T, cmds ...*cobra.Command) {
	t.Helper()
	t.Cleanup(func() {
		for _, c := range cmds {
			if f := c.Flags().Lookup(llmTimeoutFlag); f != nil {
				_ = f.Value.Set("0s")
				f.Changed = false
			}
		}
	})
}

// --llm-timeout on analyze and capture reaches the request as llm_timeout;
// without it the field is absent (no override).
func TestEnqueueCommandsSendLLMTimeout(t *testing.T) {
	resetLLMTimeoutFlags(t, analyzeCmd, captureCmd, rootCmd)
	srv := newAnalyzeBodyServer(t)

	for _, name := range []string{"analyze", "capture"} {
		t.Run(name+" with flag", func(t *testing.T) {
			srv.bodies = nil
			_, err := executeCommand(name, "some insight "+name, "--llm-timeout", "45m", "--server", srv.URL)
			require.NoError(t, err)
			require.Len(t, srv.bodies, 1)
			assert.Equal(t, "45m0s", srv.bodies[0]["llm_timeout"])
		})
		t.Run(name+" without flag", func(t *testing.T) {
			resetLLMTimeoutFlags(t, analyzeCmd, captureCmd)
			for _, c := range []*cobra.Command{analyzeCmd, captureCmd} {
				f := c.Flags().Lookup(llmTimeoutFlag)
				_ = f.Value.Set("0s")
				f.Changed = false
			}
			srv.bodies = nil
			_, err := executeCommand(name, "other insight "+name, "--server", srv.URL)
			require.NoError(t, err)
			require.Len(t, srv.bodies, 1)
			assert.NotContains(t, srv.bodies[0], "llm_timeout")
		})
	}
}

// An out-of-range value is a usage error before anything is sent.
func TestEnqueueCommandsRefuseOutOfRangeLLMTimeout(t *testing.T) {
	resetLLMTimeoutFlags(t, analyzeCmd, captureCmd, rootCmd)
	srv := newAnalyzeBodyServer(t)

	for _, name := range []string{"analyze", "capture"} {
		for _, v := range []string{"500ms", "2h1m"} {
			_, err := executeCommand(name, "x", "--llm-timeout", v, "--server", srv.URL)
			require.Error(t, err, "%s %s", name, v)
			assert.Contains(t, err.Error(), "--llm-timeout", "%s %s", name, v)
		}
	}
	assert.Empty(t, srv.bodies, "nothing may reach the server")
}

// No job runs at inbox capture, so the bound has nothing to apply to.
func TestCaptureInboxRefusesLLMTimeout(t *testing.T) {
	resetLLMTimeoutFlags(t, captureCmd)
	srv := newAnalyzeBodyServer(t)
	_, err := executeCommand("capture", "x", "--inbox", "--llm-timeout", "30m", "--server", srv.URL)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--inbox")
}

// A raw capture runs no model: the flag is refused, before anything is sent.
func TestEnqueueCommandsRefuseLLMTimeoutWithRaw(t *testing.T) {
	resetLLMTimeoutFlags(t, analyzeCmd, captureCmd, rootCmd)
	srv := newAnalyzeBodyServer(t)
	for _, name := range []string{"analyze", "capture"} {
		_, err := executeCommand(name, "x", "--raw", "--llm-timeout", "30m", "--server", srv.URL)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "--raw", name)
	}
	assert.Empty(t, srv.bodies)
}

// A bad --llm-timeout is refused before capture reads stdin: the input is
// left for the operator's retry.
func TestCaptureRefusesLLMTimeoutBeforeReadingStdin(t *testing.T) {
	resetLLMTimeoutFlags(t, captureCmd, rootCmd)
	srv := newAnalyzeBodyServer(t)
	for name, args := range map[string][]string{
		"range": {"--llm-timeout", "500ms"},
		"raw":   {"--raw", "--llm-timeout", "30m"},
		"inbox": {"--inbox", "--llm-timeout", "30m"},
	} {
		t.Run(name, func(t *testing.T) {
			r, w, err := os.Pipe()
			require.NoError(t, err)
			old := os.Stdin
			os.Stdin = r
			t.Cleanup(func() { os.Stdin = old; _ = r.Close() })
			_, err = w.WriteString("piped input")
			require.NoError(t, err)
			require.NoError(t, w.Close()) // EOF, so a premature read ends instead of hanging

			_, err = executeCommand(append([]string{"capture", "--stdin", "--server", srv.URL}, args...)...)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "--")
			left, err := io.ReadAll(r)
			require.NoError(t, err)
			assert.Equal(t, "piped input", string(left), "stdin was read before the flag was checked")
		})
	}
	assert.Empty(t, srv.bodies)
}
