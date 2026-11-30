package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/eval/xlang"
)

const translateSystem = "You are a precise translator. Translate the user's French text into English. " +
	"Keep every proper name, number, date and unit exactly as written; do not convert, round or omit anything. " +
	"Output only the translation, with no commentary."

// translation is one cached translation with its cost.
type translation struct {
	ID           string  `json:"id"`
	Model        string  `json:"model"`
	Text         string  `json:"text"`
	Seconds      float64 `json:"seconds"`
	PromptTokens int     `json:"prompt_tokens"`
	EvalTokens   int     `json:"eval_tokens"`
}

var slugRe = regexp.MustCompile(`[^a-zA-Z0-9]+`)

func (c config) modelDir(kind string) string {
	return filepath.Join(c.work, kind, slugRe.ReplaceAllString(c.model, "_"))
}

// waitUp blocks until the Ollama endpoint answers /api/version, waiting
// and retrying on drops of the tunnel.
func waitUp(c config) error {
	cl := &http.Client{Timeout: 5 * time.Second}
	for i := 0; i < 60; i++ {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, c.ollama+"/api/version", nil)
		resp, err := cl.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return nil
			}
		}
		fmt.Fprintf(os.Stderr, "ollama unreachable (%v); waiting 10s\n", err)
		time.Sleep(10 * time.Second)
	}
	return fmt.Errorf("ollama at %s unreachable after 10 minutes", c.ollama)
}

func chat(c config, text string) (translation, error) {
	body, _ := json.Marshal(map[string]any{
		"model": c.model, "stream": false, "think": false,
		"options":  map[string]any{"temperature": 0, "seed": 1},
		"messages": []map[string]string{{"role": "system", "content": translateSystem}, {"role": "user", "content": text}},
	})
	cl := &http.Client{Timeout: 10 * time.Minute}
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		if err := waitUp(c); err != nil {
			return translation{}, err
		}
		start := time.Now()
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, c.ollama+"/api/chat", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := cl.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(10 * time.Second)
			continue
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			lastErr = fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
			time.Sleep(10 * time.Second)
			continue
		}
		var r struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			PromptEval int `json:"prompt_eval_count"`
			Eval       int `json:"eval_count"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			lastErr = err
			continue
		}
		return translation{Model: c.model, Text: strings.TrimSpace(r.Message.Content),
			Seconds: time.Since(start).Seconds(), PromptTokens: r.PromptEval, EvalTokens: r.Eval}, nil
	}
	return translation{}, lastErr
}

func translate(c config) error {
	docs, err := xlang.LoadDocs(filepath.Join(c.fixturesDir(), "corpus.json"))
	if err != nil {
		return err
	}
	qs, err := xlang.LoadQueries(filepath.Join(c.fixturesDir(), "queries.json"))
	if err != nil {
		return err
	}
	ddir, qdir := c.modelDir("translations"), c.modelDir("qtranslations")
	for _, d := range []string{ddir, qdir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return err
		}
	}
	// Queries first: short, and a quick check that the model answers.
	for _, q := range qs {
		if q.Lang != xlang.LangFR {
			continue
		}
		if err := translateOne(c, filepath.Join(qdir, q.ID+".json"), q.ID, q.Text); err != nil {
			return err
		}
	}
	for _, d := range docs {
		if d.Lang != xlang.LangFR {
			continue
		}
		sd, err := loadDoc(c, d.ID)
		if err != nil {
			return err
		}
		if err := translateOne(c, filepath.Join(ddir, d.ID+".json"), d.ID, sd.Text); err != nil {
			return err
		}
	}
	return nil
}

func translateOne(c config, path, id, text string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	t, err := chat(c, text)
	if err != nil {
		return fmt.Errorf("%s: %w", id, err)
	}
	t.ID = id
	b, _ := json.MarshalIndent(t, "", " ")
	fmt.Printf("%s %.1fs %d->%d tokens\n", id, t.Seconds, t.PromptTokens, t.EvalTokens)
	return os.WriteFile(path, b, 0o600)
}

func loadDoc(c config, id string) (storedDoc, error) {
	var sd storedDoc
	b, err := os.ReadFile(filepath.Join(c.work, "docs", id+".json"))
	if err != nil {
		return sd, fmt.Errorf("doc %s not fetched (run fetch): %w", id, err)
	}
	err = json.Unmarshal(b, &sd)
	return sd, err
}
