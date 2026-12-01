package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	cons "github.com/ideacrafterslabs/ctxt/internal/eval/consolidation"
)

// record is one saved response, with how it was asked.
type record struct {
	Request  string        `json:"request"`
	Surface  string        `json:"surface"`
	Instance string        `json:"instance,omitempty"` // instance language when the run set one
	Command  string        `json:"command"`
	Elapsed  time.Duration `json:"elapsed_ns"`
	cons.Response
}

func (c config) runDir() string { return filepath.Join(c.work, "runs", c.label) }

// liveGuard refuses a -server that is one of the ports a live instance
// listens on by default.
func liveGuard(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	switch u.Port() {
	case "8080", "8081", "9090", "9091":
		return fmt.Errorf("refusing %s: default live-instance port; the eval only talks to scratch instances", raw)
	}
	return nil
}

func run(c config) error {
	fx, err := cons.Load(c.fixDir())
	if err != nil {
		return err
	}
	text, _, err := loadCorpus(c, fx)
	if err != nil {
		return err
	}
	if errs := fx.Validate(text); len(errs) > 0 {
		for _, e := range errs {
			fmt.Println(e)
		}
		return fmt.Errorf("%d fixture errors; fix or refetch before running", len(errs))
	}
	if err := os.MkdirAll(c.runDir(), 0o750); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var sc *scratch
	serverURL := c.server
	if serverURL != "" {
		if err := liveGuard(serverURL); err != nil {
			return err
		}
	} else {
		if sc, err = newScratch(c); err != nil {
			return err
		}
		defer sc.stop()
		fresh := !c.skipIngest
		if fresh {
			if err := sc.registerEmbedding(ctx, c); err != nil {
				return fmt.Errorf("register embeddings: %w", err)
			}
		}
		if err := sc.start(ctx, c); err != nil {
			return err
		}
		serverURL = sc.url
		fmt.Printf("scratch instance %s (data under %s)\n", serverURL, sc.dir)
		if fresh {
			err := ingest(ctx, c, sc, fx)
			serverURL = sc.url
			if err != nil {
				return err
			}
		}
	}
	env := os.Environ()
	if sc != nil {
		env = sc.env
	}
	objs, err := mapObjects(ctx, c, env, serverURL, fx, text)
	if err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(c.runDir(), "objects.json"), objs); err != nil {
		return err
	}
	if c.ingestOnly {
		return nil
	}

	only := map[string]bool{}
	for _, id := range strings.Split(c.only, ",") {
		if id != "" {
			only[id] = true
		}
	}
	var reqs []cons.Request
	for _, r := range fx.Requests {
		if len(only) == 0 || only[r.ID] {
			reqs = append(reqs, r)
		}
	}
	out, err := os.Create(filepath.Join(c.runDir(), "responses.jsonl"))
	if err != nil {
		return err
	}
	defer out.Close()
	enc := json.NewEncoder(out)

	askAll := func(instance string) error {
		for _, r := range reqs {
			for _, s := range surfaces(c) {
				rec := ask(ctx, c, env, serverURL, fx, r, s, instance)
				if err := enc.Encode(rec); err != nil {
					return err
				}
				fmt.Printf("%s %-8s %-3s %5.1fs %6d chars %s\n", r.ID, s.name, instance, rec.Elapsed.Seconds(), len(rec.Text), rec.Error)
			}
		}
		return nil
	}
	if c.instanceCfg == "" {
		return askAll("")
	}
	if sc == nil {
		return errors.New("-instance-config needs a scratch instance this run starts; drop -server")
	}
	for _, lang := range []string{cons.LangEN, cons.LangFR} {
		sc.stop()
		if err := sc.start(ctx, c, "-c", strings.ReplaceAll(c.instanceCfg, "{lang}", lang)); err != nil {
			return err
		}
		serverURL = sc.url
		if err := askAll(lang); err != nil {
			return err
		}
	}
	return nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// ingest stores every document through ctxt analyze, one at a time.
func ingest(ctx context.Context, c config, sc *scratch, fx *cons.Fixtures) error {
	start := time.Now()
	for i, d := range fx.Docs {
		t0 := time.Now()
		if err := ingestDoc(ctx, c, sc, d); err != nil {
			return fmt.Errorf("ingest %s: %w", d.ID, err)
		}
		fmt.Printf("ingested %2d/%d %-16s %5.1fs\n", i+1, len(fx.Docs), d.ID, time.Since(t0).Seconds())
	}
	fmt.Printf("ingest done in %s\n", time.Since(start).Round(time.Second))
	return nil
}

var (
	jobIDRE = regexp.MustCompile(`Job ID:\s*([0-9a-f-]{36})`)
	tokenRE = regexp.MustCompile(`Token:\s*([0-9a-f]+)`)
)

// ingestDoc enqueues one document and polls its job. The derivation model
// can run away on some documents: the call is not bounded by the job
// (cancelling the job leaves the model call running until its own ten
// minute limit) and the single worker stays blocked. A job that outlives
// the timeout is therefore handled by restarting the scratch daemon, which
// drops the connection and frees the model, then retrying the document.
func ingestDoc(ctx context.Context, c config, sc *scratch, d cons.Doc) error {
	var last error
	for try := 1; try <= c.ingestTries; try++ {
		out, err := sc.run(ctx, c.ctxtBin, "analyze", "--server", sc.url, "--file", c.textPath(d.ID),
			"--source-key", "eval:"+d.ID, "--format", "json")
		if err != nil {
			return err
		}
		m := jobIDRE.FindStringSubmatch(out)
		if m == nil {
			return fmt.Errorf("no job id in %q", strings.TrimSpace(out))
		}
		status, err := pollJob(ctx, c, sc, sc.url, m[1])
		if err == nil && status == "completed" {
			return nil
		}
		last = fmt.Errorf("job %s ended %q after attempt %d", m[1], status, try)
		if err != nil {
			last = fmt.Errorf("%w: %w", last, err)
		}
		fmt.Println("  retry:", last)
		sc.stop()
		if err := waitModelIdle(ctx, c); err != nil {
			return err
		}
		if err := sc.start(ctx, c); err != nil {
			return err
		}
		cancelJob(ctx, c, sc, sc.url, m[1])
	}
	return last
}

func pollJob(ctx context.Context, c config, sc *scratch, server, id string) (string, error) {
	deadline := time.Now().Add(c.ingestTimeout)
	for time.Now().Before(deadline) {
		out, err := sc.run(ctx, c.ctxtBin, "job", "show", id, "--server", server, "--format", "json")
		if err != nil {
			return "", err
		}
		var j struct {
			Status string `json:"status"`
			Error  string `json:"error"`
		}
		if err := json.Unmarshal([]byte(out), &j); err != nil {
			return "", err
		}
		switch j.Status {
		case "completed":
			return j.Status, nil
		case "failed", "cancelled", "canceled":
			return j.Status, errors.New(j.Error)
		}
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return "timeout", fmt.Errorf("no result within %s", c.ingestTimeout)
}

// cancelJob cancels a job; the command prints its confirmation token on the
// first call and runs on the second.
func cancelJob(ctx context.Context, c config, sc *scratch, server, id string) {
	out, err := sc.run(ctx, c.ctxtBin, "job", "cancel", id, "--server", server)
	if err != nil {
		out += err.Error()
	}
	if m := tokenRE.FindStringSubmatch(out); m != nil {
		_, _ = sc.run(ctx, c.ctxtBin, "job", "cancel", id, "--server", server, "--confirm-token="+m[1])
	}
}

func sum(s string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(s)))
	return hex.EncodeToString(h[:])
}

// mapObjects maps the instance's object ids to corpus documents by content.
func mapObjects(ctx context.Context, c config, env []string, server string, fx *cons.Fixtures, text map[string]string) (map[string]string, error) {
	out, err := runCtxt(ctx, c, env, "list", "--server", server, "--format", "json", "--limit", "0")
	if err != nil {
		return nil, err
	}
	var l struct {
		Objects []struct {
			ID  string `json:"id"`
			Raw string `json:"raw_content"`
		} `json:"objects"`
	}
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		return nil, fmt.Errorf("list: %w", err)
	}
	byHash := map[string]string{}
	for id, t := range text {
		byHash[sum(t)] = id
	}
	m := map[string]string{}
	seen := map[string]bool{}
	for _, o := range l.Objects {
		if d, ok := byHash[sum(o.Raw)]; ok {
			m[o.ID] = d
			seen[d] = true
		}
	}
	var missing []string
	for _, d := range fx.Docs {
		if !seen[d.ID] {
			missing = append(missing, d.ID)
		}
	}
	if len(missing) > 0 {
		return m, fmt.Errorf("%d of %d documents not found in the instance: %s", len(missing), len(fx.Docs), strings.Join(missing, ", "))
	}
	return m, nil
}

func runCtxt(ctx context.Context, c config, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, c.ctxtBin, args...) // #nosec G204 -- operator-chosen binary
	cmd.Env = env
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("ctxt %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// surface is one way to ask: it builds the ctxt arguments for a request and
// turns the output into response text.
type surface struct {
	name  string
	args  func(c config, r cons.Request, fx *cons.Fixtures, server, instance string) []string
	parse func(out string) (string, []string, error)
}

func surfaces(c config) []surface {
	var out []surface
	for _, name := range strings.Split(c.surfaces, ",") {
		switch strings.TrimSpace(name) {
		case "find":
			out = append(out, surface{name: "find", args: findArgs, parse: parseFind})
		case "compose":
			out = append(out, surface{name: "compose", args: composeArgs, parse: plain})
		case "":
		default:
			fmt.Fprintf(os.Stderr, "unknown built-in surface %q ignored\n", name)
		}
	}
	for _, spec := range c.custom {
		name, tmpl, ok := strings.Cut(spec, "=")
		if !ok {
			continue
		}
		out = append(out, surface{name: name, args: customArgs(tmpl), parse: plain})
	}
	return out
}

func findArgs(c config, r cons.Request, _ *cons.Fixtures, server, _ string) []string {
	return []string{"find", r.Text, "--server", server, "--format", "json", "--limit", fmt.Sprint(c.limit)}
}

// composeArgs scopes by the tags a user would pick for the topic, in the
// request language; compose takes tags, not questions.
func composeArgs(_ config, r cons.Request, fx *cons.Fixtures, server, _ string) []string {
	return []string{"compose", composeType(r.Intent), "--server", server, "--tagged", strings.Join(scopeTags(fx, r), ",")}
}

func composeType(intent string) string {
	if intent == cons.IntentOverview || intent == cons.IntentOpen {
		return "brief"
	}
	return "summary"
}

func scopeTags(fx *cons.Fixtures, r cons.Request) []string {
	var tags []string
	for _, tid := range r.Topics {
		tags = append(tags, fx.TopicByID[tid].ScopeTags[r.Lang]...)
	}
	return tags
}

func customArgs(tmpl string) func(config, cons.Request, *cons.Fixtures, string, string) []string {
	return func(_ config, r cons.Request, fx *cons.Fixtures, server, instance string) []string {
		fields := strings.Fields(tmpl)
		args := make([]string, 0, len(fields))
		for _, f := range fields {
			f = strings.NewReplacer("{query}", r.Text, "{lang}", r.Lang, "{instance}", instance,
				"{server}", server, "{tags}", strings.Join(scopeTags(fx, r), ","),
				"{structure}", intentStructure(r.Intent)).Replace(f)
			args = append(args, f)
		}
		return args
	}
}

// intentStructure is the compose structure a request's intent calls for,
// for a surface that names it ({structure}) instead of letting the rules
// choose.
func intentStructure(intent string) string {
	switch intent {
	case cons.IntentFact:
		return "answer"
	case cons.IntentOverview:
		return "brief"
	case cons.IntentTimeline, cons.IntentChanged:
		return "timeline"
	case cons.IntentComparison:
		return "comparison"
	case cons.IntentOpen:
		return "conflicts"
	}
	return "brief"
}

func plain(out string) (string, []string, error) { return out, nil, nil }

// parseFind renders the JSON result as the text a consumer gets: each
// returned object's content, in rank order.
func parseFind(out string) (string, []string, error) {
	var r struct {
		Objects []struct {
			ID   string `json:"id"`
			Raw  string `json:"raw_content"`
			Text string `json:"text_content"`
		} `json:"objects"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		return "", nil, err
	}
	var b strings.Builder
	var ids []string
	for i, o := range r.Objects {
		t := o.Text
		if t == "" {
			t = o.Raw
		}
		fmt.Fprintf(&b, "[%d] %s\n\n", i+1, strings.TrimSpace(t))
		ids = append(ids, o.ID)
	}
	return b.String(), ids, nil
}

func ask(ctx context.Context, c config, env []string, server string, fx *cons.Fixtures, r cons.Request, s surface, instance string) record {
	args := s.args(c, r, fx, server, instance)
	rec := record{Request: r.ID, Surface: s.name, Instance: instance, Command: "ctxt " + strings.Join(args, " ")}
	rec.Response.Surface = s.name
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	t0 := time.Now()
	out, err := runCtxt(cctx, c, env, args...)
	rec.Elapsed = time.Since(t0)
	if err != nil {
		rec.Error = err.Error()
	}
	text, ids, perr := s.parse(out)
	if perr != nil && rec.Error == "" {
		rec.Error = "parse: " + perr.Error()
	}
	rec.Text, rec.Objects = text, ids
	return rec
}

// waitModelIdle waits until the model server answers a one-token request
// quickly: after the daemon is killed the server still finishes ending the
// abandoned generation, and a retry queued behind it would time out too.
func waitModelIdle(ctx context.Context, c config) error {
	body := fmt.Sprintf(`{"model":%q,"prompt":"ok","stream":false,"options":{"num_predict":1}}`, c.llmModel)
	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		req, _ := http.NewRequestWithContext(rctx, http.MethodPost, strings.TrimRight(c.ollama, "/")+"/api/generate", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		cancel()
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		time.Sleep(3 * time.Second)
	}
	return fmt.Errorf("model server %s still busy after 5 minutes", c.ollama)
}
