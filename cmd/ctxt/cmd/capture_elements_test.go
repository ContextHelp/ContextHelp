package cmd

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Repeated --selector/--content-file pairs, matched by position, are one
// capture: the job's payload is the texts joined by a blank line, its
// parts in the order given.
func TestCaptureElementCmd_Pairs(t *testing.T) {
	db := setupTestDB(t)
	summary := tempText(t, "summary.md", "## Summary\n\nRevenue up.")
	results := tempText(t, "results.md", "| a | b |")
	out, err := db.exec("capture", "element", "https://example.com/report",
		"--selector", "#summary", "--content-file", summary,
		"--selector", "table.results", "--content-file", results, "--pipeline", "text.short")
	require.NoError(t, err, out)
	job := jobOf(t, db, jobIDIn(t, out))
	assert.Equal(t, "## Summary\n\nRevenue up.\n\n| a | b |", job.Payload)
	assert.Equal(t, storage.ElementRefs{{Selector: "#summary"}, {Selector: "table.results"}}, job.UserElements)
	assert.Equal(t, "https://example.com/report", job.Source)
	assert.NotEmpty(t, job.UserPartOf, "part of the page object of its URL")
}

// --elements-file takes the REST elements: a JSON array or one object
// per line give the same job; - reads stdin.
func TestCaptureElementCmd_ElementsFile(t *testing.T) {
	want := storage.ElementRefs{{Selector: "#summary", Heading: "Q3 report"}, {Selector: "main table:nth-of-type(2)"}}
	const payload = "Revenue up.\n\n| 1 | 2 |"
	array := `[{"selector":"#summary","content":"Revenue up.","heading":"Q3 report"},{"selector":"main table:nth-of-type(2)","content":"| 1 | 2 |"}]`
	jsonl := "{\"selector\":\"#summary\",\"content\":\"Revenue up.\",\"heading\":\"Q3 report\"}\n\n{\"selector\":\"main table:nth-of-type(2)\",\"content\":\"| 1 | 2 |\"}\n"
	for name, tc := range map[string]struct{ stdin, file string }{
		"array file":  {file: array},
		"jsonl file":  {file: jsonl},
		"array stdin": {stdin: array},
		"jsonl stdin": {stdin: jsonl},
	} {
		t.Run(name, func(t *testing.T) {
			db := setupTestDB(t)
			path := "-"
			if tc.file != "" {
				path = tempText(t, "elements.json", tc.file)
			}
			out, stderr, err := db.execIO(t, tc.stdin, "capture", "element", "https://example.com/report",
				"--elements-file", path, "--pipeline", "text.short")
			require.NoError(t, err, out+stderr)
			job := jobOf(t, db, jobIDIn(t, out))
			assert.Equal(t, payload, job.Payload)
			assert.Equal(t, want, job.UserElements)
		})
	}
}

// A capture holds at most 50 elements: 50 in a file are sent as one
// job, 51 are a usage error naming the count and the limit, nothing sent.
func TestCaptureElementCmd_CountLimit(t *testing.T) {
	many := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = fmt.Sprintf(`{"selector":"#e%d","content":"x"}`, i)
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	db := setupTestDB(t)
	out, err := db.exec("capture", "element", "https://example.com/report",
		"--elements-file", tempText(t, "fifty.json", many(50)), "--pipeline", "text.short")
	require.NoError(t, err, out)
	assert.Len(t, jobOf(t, db, jobIDIn(t, out)).UserElements, 50)

	before := len(listJobs(t, db))
	out, err = db.exec("capture", "element", "https://example.com/report",
		"--elements-file", tempText(t, "fifty-one.json", many(51)), "--pipeline", "text.short")
	require.Error(t, err, out)
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	assert.Contains(t, err.Error(), "elements: 51 items, the limit is 50")
	assert.Len(t, listJobs(t, db), before, "nothing sent")
}

// A bad invocation is a usage error (exit 2) and nothing is sent: the
// pairs unmatched, both forms, stdin twice, a file the strict decoder
// refuses, a body the server's own check refuses (run before sending),
// an inline --elements value, no elements at all.
func TestCaptureElementCmd_UsageErrors(t *testing.T) {
	db := setupTestDB(t)
	a := tempText(t, "a.md", "A")
	b := tempText(t, "b.md", "B")
	file := func(body string) string { return tempText(t, "elements.json", body) }
	cases := map[string]struct {
		stdin string
		args  []string
		msg   string
	}{
		"two selectors, one file": {args: []string{"--selector", "#a", "--selector", "#b", "--content-file", a},
			msg: "--selector given 2 times, --content-file 1 time: give one --content-file per --selector"},
		"a file without selector": {args: []string{"--content-file", a},
			msg: "--selector given 0 times, --content-file 1 time"},
		"both forms": {args: []string{"--elements-file", file(`[{"selector":"#a","content":"A"}]`), "--selector", "#a", "--content-file", a},
			msg: "not both"},
		"stdin twice": {stdin: "x", args: []string{"--selector", "#a", "--content-file", "-", "--selector", "#b", "--content-file", "-"},
			msg: "--content-file - (stdin) may be given once"},
		"unknown key": {args: []string{"--elements-file", file(`[{"selector":"#a","content":"A","selecter":"#b"}]`)},
			msg: `elements[0] has an unknown field "selecter"`},
		"unknown key, jsonl": {args: []string{"--elements-file", file("{\"selector\":\"#a\",\"content\":\"A\"}\n{\"selector\":\"#b\",\"text\":\"B\"}\n")},
			msg: `line 2 has an unknown field "text"`},
		"key in another case": {args: []string{"--elements-file", file(`[{"selector":"#a","content":"A"},{"Selector":"#b","content":"B"}]`)},
			msg: `elements[1] has an unknown field "Selector"`},
		"null line, jsonl": {args: []string{"--elements-file", file("{\"selector\":\"#a\",\"content\":\"A\"}\nnull\n")},
			msg: "line 2 is null"},
		"null item": {args: []string{"--elements-file", file(`[{"selector":"#a","content":"A"},null]`)},
			msg: "elements[1] is null"},
		"blank heading": {args: []string{"--elements-file", file(`[{"selector":"#a","content":"A","heading":"   "}]`)},
			msg: "elements[0].heading is blank"},
		"selector repeated once trimmed": {args: []string{"--selector", "#a", "--content-file", a, "--selector", " #a ", "--content-file", b},
			msg: "elements[1].selector repeats elements[0]"},
		"trailing data": {args: []string{"--elements-file", file(`[{"selector":"#a","content":"A"}] [1]`)},
			msg: "trailing data"},
		"element over the limit": {args: []string{"--elements-file", file(`[{"selector":"#a","content":"A"},{"selector":"#b","content":"` + strings.Repeat("x", service.MaxCaptureElementBytes+1) + `"}]`)},
			msg: "elements[1].content is 524289 bytes, the limit is 524288"},
		"elements over the total": {args: []string{"--elements-file", file(`[{"selector":"#a","content":"` + strings.Repeat("x", service.MaxCaptureElementsBytes/2) + `"},{"selector":"#b","content":"` + strings.Repeat("x", service.MaxCaptureElementsBytes/2+1) + `"}]`)},
			msg: "elements total 524289 bytes, the limit is 524288"},
		"heading with --encrypt": {args: []string{"--encrypt", "--elements-file", file(`[{"selector":"#a","content":"A","heading":"H"}]`)},
			msg: "elements[0].heading is refused on an encrypted capture"},
		"repeated selector": {args: []string{"--selector", "#a", "--content-file", a, "--selector", "#a", "--content-file", b},
			msg: "elements[1].selector repeats elements[0]"},
		"inline --elements": {args: []string{"--elements", `[{"selector":"#a","content":"secret"}]`},
			msg: "--elements takes no text on the command line"},
		"no elements": {args: nil, msg: "elements are required"},
	}
	before := len(listJobs(t, db))
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			args := append([]string{"capture", "element", "https://example.com/report", "--pipeline", "text.short"}, tc.args...)
			out, stderr, err := db.execIO(t, tc.stdin, args...)
			require.Error(t, err, out+stderr)
			assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
			assert.Contains(t, err.Error(), tc.msg)
			assert.NotContains(t, err.Error(), "secret", "the inline value is never echoed")
		})
	}
	assert.Len(t, listJobs(t, db), before, "nothing sent")
}

// The read side: ctxt capture recent lists an element capture's
// selectors in order in its Elements column (blank for a page capture),
// --format json prints user_elements as served, and ctxt job status
// prints each selector and heading as plain text.
func TestCaptureElementCmd_ReadSide(t *testing.T) {
	db := setupTestDB(t)
	page := tempText(t, "page.txt", "a whole page")
	out, err := db.exec("capture", "page", "https://example.com/page", "--content-file", page, "--pipeline", "text.short")
	require.NoError(t, err, out)
	pageJob := jobIDIn(t, out)
	els := tempText(t, "elements.json", `[{"selector":"#first","content":"one"},{"selector":"table.second","content":"two","heading":"<b>x</b>"}]`)
	out, err = db.exec("capture", "element", "https://example.com/report", "--elements-file", els, "--pipeline", "text.short")
	require.NoError(t, err, out)
	elJob := jobIDIn(t, out)

	out, err = db.exec("capture", "recent")
	require.NoError(t, err, out)
	cells := func(line string) []string {
		var out []string
		for _, c := range strings.Split(stripANSI(line), "│") {
			out = append(out, strings.TrimSpace(c))
		}
		return out
	}
	col := -1
	rows := map[string][]string{}
	for _, l := range strings.Split(out, "\n") {
		c := cells(l)
		for i, v := range c {
			switch v {
			case "Elements":
				col = i
			case elJob, pageJob:
				rows[v] = c
			}
		}
	}
	require.GreaterOrEqual(t, col, 0, "no Elements column: %s", out)
	require.Len(t, rows, 2, out)
	assert.Equal(t, "#first, table.second", rows[elJob][col])
	assert.Empty(t, rows[pageJob][col], "a page capture's Elements column is blank")

	out, err = db.exec("capture", "recent", "--format", "json")
	require.NoError(t, err, out)
	var res struct {
		Items []struct {
			ID           string           `json:"id"`
			UserElements []map[string]any `json:"user_elements"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &res), out)
	var found bool
	for _, it := range res.Items {
		if it.ID == elJob {
			found = true
			assert.Equal(t, []map[string]any{{"selector": "#first"}, {"selector": "table.second", "heading": "<b>x</b>"}}, it.UserElements)
		}
	}
	assert.True(t, found, out)

	out, err = db.exec("job", "status", elJob)
	require.NoError(t, err, out)
	assert.Contains(t, out, "  1. #first\n")
	assert.Contains(t, out, "  2. table.second\n")
	assert.Contains(t, out, "heading: <b>x</b>\n", "printed literally")
}

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// stripANSI drops terminal colour codes from s.
func stripANSI(s string) string { return ansiEscape.ReplaceAllString(s, "") }

// The Elements column of capture recent is clipped: fifty long selectors
// print as at most 60 characters ending in "...", a short list whole.
func TestElementSelectorsClipped(t *testing.T) {
	refs := make(storage.ElementRefs, 50)
	for i := range refs {
		refs[i] = storage.ElementRef{Selector: fmt.Sprintf("main > section:nth-of-type(%d) > table.results", i)}
	}
	got := elementSelectors(refs)
	assert.LessOrEqual(t, utf8.RuneCountInString(got), 60, got)
	assert.True(t, strings.HasSuffix(got, "..."), got)
	assert.True(t, strings.HasPrefix(got, "main > section:nth-of-type(0)"), got)
	assert.Equal(t, "#a, #b", elementSelectors(storage.ElementRefs{{Selector: "#a"}, {Selector: "#b"}}))
}
