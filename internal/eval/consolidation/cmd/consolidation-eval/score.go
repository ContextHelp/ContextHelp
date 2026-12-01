package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	cons "github.com/ideacrafterslabs/ctxt/internal/eval/consolidation"
)

func readRecords(path string) ([]record, error) {
	f, err := os.Open(path) // #nosec G304 -- run dir path
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var r record
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, sc.Err()
}

// judgeCache keeps verdicts by prompt hash so a rescore never asks twice.
type judgeCache struct {
	path string
	mu   sync.Mutex
	m    map[string]*cons.Rub
}

func loadCache(path string) *judgeCache {
	jc := &judgeCache{path: path, m: map[string]*cons.Rub{}}
	if b, err := os.ReadFile(path); err == nil { // #nosec G304 -- run dir path
		_ = json.Unmarshal(b, &jc.m)
	}
	return jc
}

func (jc *judgeCache) get(k string) *cons.Rub {
	jc.mu.Lock()
	defer jc.mu.Unlock()
	return jc.m[k]
}

func (jc *judgeCache) put(k string, r *cons.Rub) {
	jc.mu.Lock()
	jc.m[k] = r
	b, _ := json.MarshalIndent(jc.m, "", " ")
	jc.mu.Unlock()
	// Write beside, then rename: a full disk leaves the old cache intact.
	if err := os.WriteFile(jc.path+".tmp", b, 0o600); err == nil {
		_ = os.Rename(jc.path+".tmp", jc.path)
	}
}

func cacheKey(model, prompt string) string {
	h := sha256.Sum256([]byte(model + "\x00" + prompt))
	return hex.EncodeToString(h[:])
}

func (c config) judges() ([]*cons.Judge, error) {
	if c.noJudge || c.judgeEndpoint == "" || c.judgeModel == "" {
		return nil, nil
	}
	var js []*cons.Judge
	for _, m := range []string{c.judgeModel, c.judgeModel2} {
		if m == "" {
			continue
		}
		j, err := cons.NewJudge(cons.JudgeConfig{Endpoint: c.judgeEndpoint, Model: m, KeyEnv: c.judgeKeyEnv, PerMin: c.judgePerMin})
		if err != nil {
			return nil, err
		}
		js = append(js, j)
	}
	return js, nil
}

// claimsOf is the ground-truth statements of a request's expected relations.
func claimsOf(fx *cons.Fixtures, r cons.Request) []string {
	out := make([]string, 0, len(r.Relations))
	for _, id := range r.Relations {
		rel := fx.RelByID[id]
		a, b := fx.ItemByID[rel.A], fx.ItemByID[rel.B]
		out = append(out, fmt.Sprintf("(%s) %q versus %q", rel.Type, a.Claim, b.Claim))
	}
	return out
}

func score(c config) error {
	fx, err := cons.Load(c.fixDir())
	if err != nil {
		return err
	}
	text, urls, err := loadCorpus(c, fx)
	if err != nil {
		return err
	}
	recs, err := readRecords(filepath.Join(c.runDir(), "responses.jsonl"))
	if err != nil {
		return err
	}
	ix := cons.NewIndex(fx.Docs, text, urls)
	if b, err := os.ReadFile(filepath.Join(c.runDir(), "objects.json")); err == nil { // #nosec G304 -- run dir path
		_ = json.Unmarshal(b, &ix.ObjToDoc)
	}
	reqs := map[string]cons.Request{}
	for _, r := range fx.Requests {
		reqs[r.ID] = r
	}

	scores := make([]cons.RequestScore, len(recs))
	prompts := make([]string, len(recs))
	cuts := make([]bool, len(recs))
	for i, rec := range recs {
		r, ok := reqs[rec.Request]
		if !ok {
			return fmt.Errorf("response for unknown request %s", rec.Request)
		}
		rec.Response.Surface = rec.Surface
		s := fx.ScoreRequest(ix, r, rec.Response)
		s.Instance = rec.Instance
		scores[i] = s
		prompts[i], cuts[i] = cons.Prompt(r, rec.Text, claimsOf(fx, r))
	}

	js, err := c.judges()
	if err != nil {
		return err
	}
	var main, second string
	if len(js) > 0 {
		main = js[0].Model()
	}
	if len(js) > 1 {
		second = js[1].Model()
	}
	if len(js) > 0 {
		cache := loadCache(filepath.Join(c.runDir(), "judge-cache.json"))
		ctx := context.Background()
		var wg sync.WaitGroup
		var scoreMu sync.Mutex
		for _, j := range js {
			jobs := make(chan int)
			for w := 0; w < c.judgeParallel; w++ {
				wg.Add(1)
				go func(j *cons.Judge) {
					defer wg.Done()
					for i := range jobs {
						k := cacheKey(j.Model(), prompts[i])
						rub := cache.get(k)
						if rub == nil || rub.Err != "" {
							rub = j.Grade(ctx, prompts[i], cuts[i])
							cache.put(k, rub)
							fmt.Printf("judge %s %s/%s structure=%d flag=%s attempts=%d %s\n", shortModel(j.Model()), recs[i].Request, recs[i].Surface, rub.Structure, rub.Flag, rub.Attempts, rub.Err)
						}
						scoreMu.Lock()
						scores[i].Judge = setJudge(scores[i].Judge, j.Model(), rub)
						scoreMu.Unlock()
					}
				}(j)
			}
			go func() {
				for i := range recs {
					jobs <- i
				}
				close(jobs)
			}()
		}
		wg.Wait()
	}

	instances := strings.Split(c.instances, ",")
	names, by := cons.GroupBySurface(scores)
	var reps []cons.SurfaceReport
	var md strings.Builder
	fmt.Fprintf(&md, "# Consolidation eval, run %q\n\nScored %s. %d responses, %d surfaces.\n\n## Bar\n\n%s\n", c.label, time.Now().UTC().Format("2006-01-02"), len(recs), len(names), cons.BarMarkdown(cons.DefaultBar))
	for _, n := range names {
		rep := cons.Aggregate(n, by[n], instances, main, cons.DefaultBar)
		reps = append(reps, rep)
		md.WriteString("\n" + rep.Markdown())
		md.WriteString(diagnostics(n, by[n], recs))
	}
	if main != "" {
		md.WriteString("\n" + judgeSection(scores, main, second))
	}
	if err := writeJSON(filepath.Join(c.runDir(), "scores.json"), map[string]any{"scores": scores, "reports": reps, "judge_main": main, "judge_second": second}); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(c.runDir(), "report.md"), []byte(md.String()), 0o600); err != nil {
		return err
	}
	fmt.Print(md.String())
	return nil
}

func setJudge(m map[string]*cons.Rub, model string, r *cons.Rub) map[string]*cons.Rub {
	if m == nil {
		m = map[string]*cons.Rub{}
	}
	m[model] = r
	return m
}

func shortModel(m string) string {
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	return m
}

// diagnostics lists what the deterministic checks saw, per surface.
func diagnostics(surface string, ss []cons.RequestScore, recs []record) string {
	var empty, noText, noStatements, noRef, errs int
	var chars, cited float64
	langs := map[string]int{}
	byReq := map[string]record{}
	for _, r := range recs {
		if r.Surface == surface {
			byReq[r.Request+"/"+r.Instance] = r
		}
	}
	for _, s := range ss {
		r := byReq[s.Request+"/"+s.Instance]
		if r.Error != "" {
			errs++
		}
		if strings.TrimSpace(r.Text) == "" || strings.HasPrefix(strings.TrimSpace(r.Text), "No matching objects") {
			empty++
		}
		chars += float64(len([]rune(r.Text)))
		cited += float64(len(s.CitedDocs))
		if s.AuthorLang == "" {
			noText++
		} else {
			langs[s.AuthorLang]++
		}
		if s.Statements == 0 {
			noStatements++
		}
		if s.Statements > 0 && s.Credited == 0 {
			noRef++
		}
	}
	n := float64(len(ss))
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("\nObserved on %#q: %d responses; %d with a command error, %d empty; mean %.0f chars and %.1f cited documents; authored prose too short to detect a language in %d (detected otherwise: %v); no statement blocks in %d; statements without any credit in %d.\n",
		surface, len(ss), errs, empty, chars/n, cited/n, noText, langs, noStatements, noRef)
}

// judgeSection reports judge coverage, failures and agreement.
func judgeSection(ss []cons.RequestScore, main, second string) string {
	var graded, failed, attempts, agree, both int
	for _, s := range ss {
		j := s.Judge[main]
		if j == nil {
			continue
		}
		attempts += j.Attempts
		if j.Structure == 0 {
			failed++
		} else {
			graded++
		}
		if k := s.Judge[second]; second != "" && k != nil && j.Structure > 0 && k.Structure > 0 {
			both++
			if (j.Structure >= 4) == (k.Structure >= 4) {
				agree++
			}
		}
	}
	out := fmt.Sprintf("## Judge\n\nMain %#q: %d graded, %d ungraded, %d calls including retries.", main, graded, failed, attempts)
	if second != "" {
		out += fmt.Sprintf(" Second %#q: pass/fail agreement with main on %d of %d responses graded by both.", second, agree, both)
	}
	return out + "\n"
}
