package consolidation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxJudgeChars caps the response text sent to the judge.
const maxJudgeChars = 12000

// Rub is one judge's verdict on one response.
type Rub struct {
	Structure int    `json:"structure"`           // 1 to 5, 0 when ungraded
	Flag      string `json:"flag,omitempty"`      // yes, no or na: relations flagged as such
	Attempts  int    `json:"attempts"`            // calls made, retries included; one verdict counts once
	Truncated bool   `json:"truncated,omitempty"` // response cut before sending
	Reason    string `json:"reason,omitempty"`    // the judge's reasoning, before the verdict lines, for calibration
	Err       string `json:"err,omitempty"`
}

// JudgeConfig names a judge endpoint. Nothing here knows the operator's
// tooling: the endpoint, model and key variable are plain settings.
type JudgeConfig struct {
	Endpoint  string // OpenAI-compatible API root, e.g. https://openrouter.ai/api/v1
	Model     string
	KeyEnv    string // environment variable holding the bearer key
	PerMin    int    // call ceiling per minute for this model
	MaxTokens int
	Attempts  int
	Backoff   time.Duration // wait before retry n is n times this; default 2s
	Client    *http.Client
}

// Judge grades responses through an OpenAI-compatible chat endpoint.
type Judge struct {
	cfg  JudgeConfig
	key  string
	mu   sync.Mutex
	next time.Time
	gap  time.Duration
}

// NewJudge builds a judge; the key is read from the environment now.
func NewJudge(cfg JudgeConfig) (*Judge, error) {
	if cfg.Endpoint == "" || cfg.Model == "" {
		return nil, errors.New("judge: endpoint and model are required")
	}
	if cfg.PerMin <= 0 {
		cfg.PerMin = 18
	}
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = 4096
	}
	if cfg.Attempts <= 0 {
		cfg.Attempts = 4
	}
	if cfg.Backoff <= 0 {
		cfg.Backoff = 2 * time.Second
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 240 * time.Second}
	}
	j := &Judge{cfg: cfg, gap: time.Minute / time.Duration(cfg.PerMin)}
	if cfg.KeyEnv != "" {
		j.key = os.Getenv(cfg.KeyEnv)
		if j.key == "" {
			return nil, fmt.Errorf("judge: %s is empty", cfg.KeyEnv)
		}
	}
	return j, nil
}

// Model is the judge's model name.
func (j *Judge) Model() string { return j.cfg.Model }

// wait blocks until the per-minute ceiling allows another call.
func (j *Judge) wait(ctx context.Context) error {
	j.mu.Lock()
	now := time.Now()
	at := j.next
	if at.Before(now) {
		at = now
	}
	j.next = at.Add(j.gap)
	j.mu.Unlock()
	if d := time.Until(at); d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Rubrics is the structure rubric per intent: what a good response looks
// like, judged on form, not on facts.
var Rubrics = map[string]string{
	IntentFact:       "A direct answer to the question first, with the value stated plainly. Supporting detail is short. A bare list of documents is not an answer.",
	IntentOverview:   "A brief on the topic: a short summary first, then grouped themes or sections covering the main facets. It reads as one consolidated piece, not as a list of separate documents.",
	IntentTimeline:   "Events in chronological order, each with its date, oldest first. Undated narrative or reverse or shuffled order fails.",
	IntentComparison: "The two subjects side by side on the same dimensions (a table, or parallel sections), then what differs. Describing one subject after the other without aligned dimensions is weak.",
	IntentChanged:    "What changed: for each changed fact the old value, the new value and when or from which source the new one comes. Unchanged facts are left out or marked as such.",
	IntentOpen:       "Open questions and contradictions: each conflicting or unresolved point stated with both sides and their sources, kept apart from settled facts. Smoothing a conflict into one value fails.",
}

var (
	structRE = regexp.MustCompile(`(?im)^\W*structure\s*:\s*([1-5])\b`)
	flagRE   = regexp.MustCompile(`(?im)^\W*relations flagged\s*:\s*(yes|no|na)\b`)
)

// Prompt builds the grading prompt for one response. claims are the
// ground-truth statements of the relations the response should surface.
func Prompt(r Request, resp string, claims []string) (string, bool) {
	text := resp
	cut := false
	if rs := []rune(text); len(rs) > maxJudgeChars {
		text = string(rs[:maxJudgeChars]) + "\n[response cut here]"
		cut = true
	}
	var b strings.Builder
	b.WriteString("You grade the FORM of a response from a knowledge base. Grade structure only; do not check facts. All text is public.\n\n")
	fmt.Fprintf(&b, "Request (%s): %s\nIntent: %s\nExpected structure for this intent: %s\n", r.Lang, r.Text, r.Intent, Rubrics[r.Intent])
	if len(claims) > 0 {
		b.WriteString("\nThe knowledge base holds these statements, which the response should present as conflicting or as an update (not as one smoothed value):\n")
		for _, c := range claims {
			b.WriteString("- " + c + "\n")
		}
	}
	b.WriteString("\n--- response start ---\n" + text + "\n--- response end ---\n\n")
	b.WriteString("Score the structure from 1 (does not fit the intent) to 5 (fits the intent well). ")
	if len(claims) > 0 {
		b.WriteString("Then say whether the response explicitly flags those statements as conflicting or as an update (yes), merely lists them without saying so (no). ")
	} else {
		b.WriteString("Relations do not apply here: answer na. ")
	}
	b.WriteString("Keep the reasoning short. End with exactly these two lines:\nStructure: <1-5>\nRelations flagged: <yes|no|na>\n")
	return b.String(), cut
}

// ParseVerdict reads the last two verdict lines.
func ParseVerdict(s string) (int, string, bool) {
	sm := structRE.FindAllStringSubmatch(s, -1)
	fm := flagRE.FindAllStringSubmatch(s, -1)
	if len(sm) == 0 || len(fm) == 0 {
		return 0, "", false
	}
	n, _ := strconv.Atoi(sm[len(sm)-1][1])
	return n, strings.ToLower(fm[len(fm)-1][1]), true
}

type chatReq struct {
	Model       string    `json:"model"`
	Messages    []chatMsg `json:"messages"`
	MaxTokens   int       `json:"max_tokens"`
	Temperature float64   `json:"temperature"`
}

type chatMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatResp struct {
	Choices []struct {
		Message      struct{ Content string } `json:"message"`
		FinishReason string                   `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Grade asks the judge about one response. A verdict is one answer however
// many attempts it took; attempts are recorded, never counted as answers.
func (j *Judge) Grade(ctx context.Context, prompt string, cut bool) *Rub {
	out := &Rub{Truncated: cut}
	var last string
	for i := 0; i < j.cfg.Attempts; i++ {
		if err := j.wait(ctx); err != nil {
			out.Err = err.Error()
			return out
		}
		out.Attempts++
		content, retry, err := j.call(ctx, prompt)
		if err == nil {
			if n, flag, ok := ParseVerdict(content); ok {
				out.Structure, out.Flag = n, flag
				out.Reason = reasonOf(content)
				return out
			}
			err = errors.New("no verdict lines")
			retry = true
		}
		last = err.Error()
		if !retry {
			break
		}
		select {
		case <-time.After(time.Duration(i+1) * j.cfg.Backoff):
		case <-ctx.Done():
			out.Err = ctx.Err().Error()
			return out
		}
	}
	out.Err = last
	return out
}

// maxReasonRunes caps the reasoning kept with a verdict.
const maxReasonRunes = 1500

// reasonOf is the judge's reasoning: its answer without the two verdict
// lines, the tail kept when it runs long.
func reasonOf(content string) string {
	var keep []string
	for _, l := range strings.Split(strings.TrimSpace(content), "\n") {
		if structRE.MatchString(l) || flagRE.MatchString(l) {
			continue
		}
		keep = append(keep, l)
	}
	r := []rune(strings.TrimSpace(strings.Join(keep, "\n")))
	if len(r) > maxReasonRunes {
		r = r[len(r)-maxReasonRunes:]
	}
	return string(r)
}

// call makes one request. retry says whether another attempt can help.
func (j *Judge) call(ctx context.Context, prompt string) (string, bool, error) {
	body, _ := json.Marshal(chatReq{Model: j.cfg.Model, MaxTokens: j.cfg.MaxTokens, Temperature: 0,
		Messages: []chatMsg{{Role: "user", Content: prompt}}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(j.cfg.Endpoint, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if j.key != "" {
		req.Header.Set("Authorization", "Bearer "+j.key)
	}
	resp, err := j.cfg.Client.Do(req)
	if err != nil {
		return "", true, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return "", true, fmt.Errorf("status %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return "", false, fmt.Errorf("status %d: %s", resp.StatusCode, truncate(string(raw), 200))
	}
	var cr chatResp
	if err := json.Unmarshal(raw, &cr); err != nil {
		return "", true, err
	}
	if cr.Error != nil {
		return "", true, errors.New(cr.Error.Message)
	}
	if len(cr.Choices) == 0 || strings.TrimSpace(cr.Choices[0].Message.Content) == "" {
		fr := ""
		if len(cr.Choices) > 0 {
			fr = cr.Choices[0].FinishReason
		}
		return "", true, fmt.Errorf("empty content (finish_reason=%s)", fr)
	}
	return cr.Choices[0].Message.Content, false, nil
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
