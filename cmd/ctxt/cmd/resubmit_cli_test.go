package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"hop.top/kit/go/console/output"
)

// resubmitCommand builds one capture command's arguments for a body
// and a note; hints are added as --hint flags.
type resubmitCommand struct {
	name string
	args func(t *testing.T, body, note string, hints []string) []string
}

func hintArgs(hints []string) []string {
	var out []string
	for _, h := range hints {
		out = append(out, "--hint", h)
	}
	return out
}

func resubmitCommands() []resubmitCommand {
	webNote := func(t *testing.T, note string) []string {
		if note == "" {
			return nil
		}
		return []string{"--note-file", tempText(t, "note.txt", note)}
	}
	return []resubmitCommand{
		{"analyze", func(_ *testing.T, body, note string, hints []string) []string {
			return append([]string{"analyze", body, "--note", note}, hintArgs(hints)...)
		}},
		{"capture", func(_ *testing.T, body, note string, hints []string) []string {
			return append([]string{"capture", body, "--note", note}, hintArgs(hints)...)
		}},
		{"capture page", func(t *testing.T, body, note string, hints []string) []string {
			a := []string{"capture", "page", "https://example.com/resubmit", "--content-file", tempText(t, "page.txt", body)}
			return append(append(a, webNote(t, note)...), hintArgs(hints)...)
		}},
		{"capture selection", func(t *testing.T, body, note string, hints []string) []string {
			a := []string{"capture", "selection", "https://example.com/resubmit", "--text-file", tempText(t, "sel.txt", body)}
			return append(append(a, webNote(t, note)...), hintArgs(hints)...)
		}},
		{"capture element", func(t *testing.T, body, note string, hints []string) []string {
			a := []string{"capture", "element", "https://example.com/resubmit", "--selector", "#post", "--content-file", tempText(t, "el.txt", body)}
			return append(append(a, webNote(t, note)...), hintArgs(hints)...)
		}},
		{"capture item", func(t *testing.T, body, note string, hints []string) []string {
			a := []string{"capture", "item", "--list-url", "https://example.com/list", "--source", "https://example.com/p/1",
				"--fields-file", tempText(t, "fields.json", `{"title":"One"}`), "--content-file", tempText(t, "item.txt", body)}
			return append(append(a, webNote(t, note)...), hintArgs(hints)...)
		}},
	}
}

// A capture command resent with a new note, new hints or new wording
// within the window prints what it updated on the earlier capture, and
// --format json prints the served result carrying resubmit and updated.
// An identical resend prints the dedup note and no update line.
func TestCLIResubmitAnswers(t *testing.T) {
	for _, c := range resubmitCommands() {
		t.Run(c.name, func(t *testing.T) {
			db := setupTestDB(t)
			run := func(body, note string, hints []string, extra ...string) (string, error) {
				args := append(c.args(t, body, note, hints), "--server", db.Server.URL)
				return db.exec(append(args, extra...)...)
			}

			out, err := run("Otters hold hands while they sleep.", "first", []string{"otters"})
			require.NoError(t, err, out)
			jobID := jobIDIn(t, out)

			out, err = run("Otters hold hands while they sleep.", "first", []string{"otters"})
			require.NoError(t, err, out)
			assert.Equal(t, jobID, jobIDIn(t, out))
			assert.Contains(t, out, "note: same content as job "+jobID)
			assert.NotContains(t, out, "updated "+jobID)

			out, err = run("Otters hold hands while they sleep.", "second", []string{"otters"})
			require.NoError(t, err, out)
			assert.Contains(t, out, "updated "+jobID+": note\n")
			assert.Equal(t, jobID, jobIDIn(t, out))
			assert.NotContains(t, out, "same content as job")

			out, err = run("Otters hold hands while they sleep.", "second", []string{"otters", "sleep"})
			require.NoError(t, err, out)
			assert.Contains(t, out, "updated "+jobID+": tags\n")

			out, err = run("Otters hold hands while they sleep.", "", nil)
			require.NoError(t, err, out)
			assert.Contains(t, out, "updated "+jobID+": nothing new\n")

			out, err = run("Otters HOLD hands while they sleep.", "first\n\nsecond", []string{"otters", "sleep"})
			require.NoError(t, err, out)
			assert.Contains(t, out, "updated "+jobID+": wording\n")

			out, err = run("Otters HOLD hands while they sleep.", "third", nil, "--format", "json")
			require.NoError(t, err, out)
			var served map[string]any
			require.NoError(t, json.Unmarshal([]byte(out), &served), out)
			assert.Equal(t, jobID, served["job_id"])
			assert.Equal(t, "updated", served["resubmit"])
			assert.Equal(t, []any{"inbox_note"}, served["updated"])
			assert.NotContains(t, served, "deduplicated")

			_, total, err := db.Driver.Jobs().List(t.Context(), storage.JobFilter{})
			require.NoError(t, err)
			assert.Equal(t, 1, total, "no second job")
		})
	}
}

// A resubmit whose merge would take the capture past the user tag limit
// exits 2 naming the field, and nothing is merged.
func TestCLIResubmitBoundsExit2(t *testing.T) {
	first := make([]string, 60)
	more := make([]string, 41)
	for i := range first {
		first[i] = "first-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
	}
	for i := range more {
		more[i] = "more-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
	}
	for _, c := range resubmitCommands() {
		t.Run(c.name, func(t *testing.T) {
			db := setupTestDB(t)
			args := func(hints []string) []string {
				return append(c.args(t, "Badgers dig at night.", "n", hints), "--server", db.Server.URL)
			}
			out, err := db.exec(args(first)...)
			require.NoError(t, err, out)
			jobID := jobIDIn(t, out)

			out, err = db.exec(args(more)...)
			require.Error(t, err, out)
			var oe *output.Error
			require.True(t, errors.As(err, &oe), "%T %v", err, err)
			assert.Equal(t, 2, oe.ExitCode)
			assert.Contains(t, oe.Message, "hints:")
			assert.NotContains(t, out, "updated "+jobID)
		})
	}
}

func TestPrintResubmit(t *testing.T) {
	for _, tc := range []struct {
		updated []string
		want    string
	}{
		{nil, "updated j: nothing new\n"},
		{[]string{"raw_content"}, "updated j: wording\n"},
		{[]string{"inbox_note", "tags"}, "updated j: note, tags\n"},
	} {
		var b bytes.Buffer
		printResubmit(&b, "j", tc.updated)
		assert.Equal(t, tc.want, b.String(), strings.Join(tc.updated, ","))
	}
}
