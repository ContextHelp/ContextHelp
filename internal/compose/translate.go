package compose

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
)

// TranslateBatch is how many statements one translation call carries.
const TranslateBatch = 20

// TranslateReport says what a translation did: which statements got a
// text in the output language, and how many calls failed or were left out
// by the call cap. Nothing is silent.
type TranslateReport struct {
	Translated int
	// Skipped statements already are in the output language.
	Skipped int
	// Failed counts statements whose batch failed or was not asked.
	Failed int
	Calls  int
}

// Translate writes each statement of sts that is not in lang in lang, with
// the writer that composes: one call per TranslateBatch statements, at most
// lim.MaxCalls calls. It returns the translations by statement ID. The
// translation is shown beside the passage's own text; quotes stay in the
// language they were written in.
func Translate(ctx context.Context, gen Generator, lang string, sts []consolidate.Statement, lim Limits) (map[string]string, TranslateReport, error) {
	lim = lim.WithDefaults()
	var rep TranslateReport
	if gen == nil {
		return nil, rep, ErrNoWriter
	}
	var todo []consolidate.Statement
	for _, s := range sts {
		if s.Lang == lang && s.Lang != "" {
			rep.Skipped++
			continue
		}
		todo = append(todo, s)
	}
	out := map[string]string{}
	var lastErr error
	for start := 0; start < len(todo); start += TranslateBatch {
		batch := todo[start:min(start+TranslateBatch, len(todo))]
		if rep.Calls >= lim.MaxCalls {
			rep.Failed += len(batch)
			continue
		}
		rep.Calls++
		got, err := translateBatch(ctx, gen, lang, batch, lim)
		if err != nil {
			rep.Failed += len(batch)
			lastErr = err
			continue
		}
		for id, text := range got {
			out[id] = text
		}
		rep.Translated += len(got)
		rep.Failed += len(batch) - len(got)
	}
	if len(todo) > 0 && rep.Translated == 0 && lastErr != nil {
		return out, rep, fmt.Errorf("translate: %w", lastErr)
	}
	return out, rep, nil
}

func translateBatch(ctx context.Context, gen Generator, lang string, batch []consolidate.Statement, lim Limits) (map[string]string, error) {
	cctx, cancel := context.WithTimeout(ctx, lim.CallTimeout)
	defer cancel()
	reply, err := gen.Generate(cctx, translatePrompt(lang, batch))
	if err != nil {
		return nil, err
	}
	var rows []struct {
		N    json.RawMessage `json:"n"`
		Text string          `json:"text"`
	}
	body := strings.TrimSpace(reply)
	if strings.Contains(body, "```") {
		body = stripFence(body)
	}
	if err := json.Unmarshal([]byte(body), &rows); err != nil {
		if i := strings.IndexByte(body, '['); i >= 0 {
			if j := strings.LastIndexByte(body, ']'); j > i {
				err = json.Unmarshal([]byte(body[i:j+1]), &rows)
			}
		}
		if err != nil {
			return nil, errors.New("the reply is not a JSON array")
		}
	}
	out := map[string]string{}
	for _, r := range rows {
		nums := readNums(r.N)
		text := strings.TrimSpace(r.Text)
		if len(nums) != 1 || nums[0] > len(batch) || text == "" {
			continue
		}
		out[batch[nums[0]-1].ID] = text
	}
	if len(out) == 0 {
		return nil, errors.New("the reply holds no translation")
	}
	return out, nil
}

func translatePrompt(lang string, batch []consolidate.Statement) string {
	var b strings.Builder
	name := doclang.NameOf(lang)
	fmt.Fprintf(&b, "Translate each numbered statement into %s. Keep names, numbers, dates and units exactly as they are. Add nothing and leave nothing out.\n\n", name)
	for i, s := range batch {
		fmt.Fprintf(&b, "[%d] %s\n", i+1, truncateRunes(oneLine(s.Text), maxItemRunes))
	}
	b.WriteString("\nReply with only a JSON array of objects {\"n\": <number>, \"text\": \"<the statement in " + name + ">\"}, one per numbered statement.\n")
	return b.String()
}
