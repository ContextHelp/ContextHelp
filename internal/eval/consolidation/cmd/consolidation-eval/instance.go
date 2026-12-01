package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// scratch is a throwaway dpkms instance: its own HOME and XDG dirs, its own
// data dir, ports the OS chose. It never reads the operator's config or
// talks to a live instance.
type scratch struct {
	dir  string
	cfg  string
	env  []string
	cmd  *exec.Cmd
	url  string
	logf *os.File
}

// scratchEnv is the process environment of a scratch instance: the caller's
// environment minus every variable that could point at a live instance or
// profile store, with HOME and XDG under dir.
func scratchEnv(dir string) []string {
	home := filepath.Join(dir, "home")
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(k, "CTXT_"), strings.HasPrefix(k, "CH_"), strings.HasPrefix(k, "DPKMS_"),
			strings.HasPrefix(k, "APS_"), strings.HasPrefix(k, "XDG_"), k == "HOME":
			continue
		}
		out = append(out, kv)
	}
	return append(out,
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"XDG_DATA_HOME="+filepath.Join(home, ".local", "share"),
		"XDG_CACHE_HOME="+filepath.Join(home, ".cache"),
		"XDG_STATE_HOME="+filepath.Join(home, ".state"),
	)
}

// instanceName is the directory name of the run's scratch instance.
func (c config) instanceName() string {
	if c.instanceLabel != "" {
		return c.instanceLabel
	}
	return c.label
}

func newScratch(c config) (*scratch, error) {
	dir := filepath.Join(c.work, "instances", c.instanceName())
	if err := os.MkdirAll(filepath.Join(dir, "home"), 0o750); err != nil {
		return nil, err
	}
	data := filepath.Join(dir, "data")
	if err := os.MkdirAll(data, 0o750); err != nil {
		return nil, err
	}
	s := &scratch{dir: dir, cfg: filepath.Join(dir, "config.yaml"), env: scratchEnv(dir)}
	cfg := fmt.Sprintf(`storage:
  data_dir: %s
providers:
  llm: {backend: ollama, model: %q, endpoint: %q}
  embedding: {backend: ollama, model: %q, endpoint: %q}
`, data, c.llmModel, c.ollama, c.embedModel, c.ollama)
	return s, os.WriteFile(s.cfg, []byte(cfg), 0o600)
}

func (s *scratch) run(ctx context.Context, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...) // #nosec G204 -- operator-chosen binary
	cmd.Env = s.env
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("%s %s: %w: %s", filepath.Base(bin), strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// registerEmbedding makes the embedding model the default; the daemon must
// not be running.
func (s *scratch) registerEmbedding(ctx context.Context, c config) error {
	id := "ollama-" + strings.NewReplacer(":", "-", "/", "-").Replace(c.embedModel) + "@2026-01-01"
	if _, err := s.run(ctx, c.ctxtBin, "--config", s.cfg, "embeddings", "register", id,
		"--embedding-model", c.embedModel, "--embedding-endpoint", c.ollama, "--dimension", fmt.Sprint(c.embedDim)); err != nil {
		return err
	}
	_, err := s.run(ctx, c.ctxtBin, "--config", s.cfg, "embeddings", "set-default", id)
	return err
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = l.Close() }()
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		return 0, fmt.Errorf("unexpected listener address %v", l.Addr())
	}
	return addr.Port, nil
}

// start launches dpkms serve on free loopback ports and waits for it.
func (s *scratch) start(ctx context.Context, c config, extra ...string) error {
	hp, err := freePort()
	if err != nil {
		return err
	}
	gp, err := freePort()
	if err != nil {
		return err
	}
	args := append([]string{"serve", "--port", fmt.Sprint(hp), "--grpc-port", fmt.Sprint(gp), "--cookie-bridge-port", "0",
		"--config", s.cfg, "--workers", "1"}, extra...)
	s.logf, err = os.OpenFile(filepath.Join(s.dir, "dpkms.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	s.cmd = exec.Command(c.dpkmsBin, args...) // #nosec G204 -- operator-chosen binary
	s.cmd.Env = s.env
	s.cmd.Stdout, s.cmd.Stderr = s.logf, s.logf
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := s.cmd.Start(); err != nil {
		return err
	}
	s.url = fmt.Sprintf("http://127.0.0.1:%d", hp)
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.url+"/api/v1/whoami", nil)
		resp, err := http.DefaultClient.Do(req) // #nosec G107 -- loopback scratch instance
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	s.stop()
	return fmt.Errorf("scratch dpkms did not become ready; see %s", filepath.Join(s.dir, "dpkms.log"))
}

// stop ends the daemon and everything in its process group.
func (s *scratch) stop() {
	if s.cmd == nil || s.cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = s.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
		<-done
	}
	s.cmd = nil
	if s.logf != nil {
		_ = s.logf.Close()
	}
}
