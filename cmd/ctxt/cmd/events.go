package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

// eventTypePrefix is the part of every event type --types may leave out.
const eventTypePrefix = "ctxt.runtime."

var eventsCmd = &cobra.Command{
	Use:   "events --follow",
	Short: "Follow the instance's event stream",
	Long: `Follow the dpkms instance's event stream (GET /api/v1/events) as the
browser extension sees it, until Ctrl-C or the server ends it; both end
with exit 0. --follow is required: the stream has no one-shot read.

The owner gets every event. Any other principal gets only the object
events for objects it may read, rebuilt as it reads them; a principal
with no grant gets an empty stream.

--format json prints each event's CloudEvents envelope as served, one
per line; otherwise one line per event: time, type and data. --types
keeps the listed types, matched in the CLI (the stream itself has no
filter); "object.ingested" stands for "ctxt.runtime.object.ingested".

Object events carry an id. When the command ends it prints the last id
it saw to stderr; --last-event-id N resumes after it (0 replays every
event the instance retains). An id the instance no longer holds is
refused: re-read current state, then follow again without it. The
command never reconnects on its own.

Exit codes: 0 on Ctrl-C or a clean end of the stream; 5 when the
credential is refused, or revoked while streaming; 6 when the server
fails or the connection drops.

Examples:
  ctxt events --follow
  ctxt events --follow --types object.ingested,object.deleted --format json
  ctxt events --follow --last-event-id 1840`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) > 0 {
			return output.UsageError("ctxt events takes no arguments")
		}
		return nil
	},
	RunE: runEvents,
}

func init() {
	rootCmd.AddCommand(eventsCmd)
	f := eventsCmd.Flags()
	f.Bool("follow", false, "stream events until Ctrl-C or the server ends the stream (required)")
	f.StringSlice("types", nil, "only these event types, comma-separated (object.ingested or ctxt.runtime.object.ingested)")
	f.String("last-event-id", "", "resume after this event id (0 replays every retained event)")

	cliconv.WithSideEffect(eventsCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(eventsCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(eventsCmd, []cliconv.Example{
		{Title: "Follow every event you may see", Command: "ctxt events --follow"},
		{Title: "Resume after the last event id seen", Command: "ctxt events --follow --last-event-id <id>"},
	})
}

// eventEnvelope is the part of a served CloudEvents envelope the text
// rendering and --types read.
type eventEnvelope struct {
	Type string          `json:"type"`
	Time time.Time       `json:"time"`
	Data json.RawMessage `json:"data"`
}

func runEvents(cmd *cobra.Command, _ []string) error {
	if follow, _ := cmd.Flags().GetBool("follow"); !follow {
		e := output.UsageError("ctxt events streams: pass --follow (the event stream has no one-shot read)")
		e.SuggestedFix = "ctxt events --follow"
		return e
	}
	types, _ := cmd.Flags().GetStringSlice("types")
	keep := eventTypeFilter(types)
	req := dpkmsclient.Request{Path: "/api/v1/events"}
	if cmd.Flags().Changed("last-event-id") {
		id, _ := cmd.Flags().GetString("last-event-id")
		req.Header = http.Header{"Last-Event-ID": {id}}
	}
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(cmdContext(cmd), os.Interrupt, syscall.SIGTERM)
	defer stop()
	out, errw := cmd.OutOrStdout(), cmd.ErrOrStderr()
	jsonOut := isJSONOutput()
	last := ""
	err = client.Stream(ctx, req, func(e dpkmsclient.Event) error {
		if e.ID != "" {
			last = e.ID
		}
		var env eventEnvelope
		if err := json.Unmarshal(e.Data, &env); err != nil {
			return fmt.Errorf("decode event from %s: %w", client.URL(), err)
		}
		if !keep(env.Type) {
			return nil
		}
		if jsonOut {
			return writeEventLine(out, e.Data)
		}
		return printEvent(out, env)
	})
	if last != "" {
		fmt.Fprintf(errw, "last event id: %s (resume with --last-event-id %s)\n", last, last)
	}
	if err != nil && ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return nil
	}
	return err
}

// eventTypeFilter keeps the listed types, each given whole or without
// the "ctxt.runtime." prefix; no types keeps every event.
func eventTypeFilter(types []string) func(string) bool {
	want := map[string]bool{}
	for _, t := range types {
		if t = strings.TrimSpace(t); t != "" {
			want[strings.TrimPrefix(t, eventTypePrefix)] = true
		}
	}
	return func(typ string) bool {
		return len(want) == 0 || want[strings.TrimPrefix(typ, eventTypePrefix)]
	}
}

// writeEventLine writes one served envelope on one line.
func writeEventLine(w io.Writer, data []byte) error {
	var b bytes.Buffer
	if err := json.Compact(&b, data); err != nil {
		return fmt.Errorf("event is not JSON: %w", err)
	}
	b.WriteByte('\n')
	_, err := w.Write(b.Bytes())
	return err
}

// printEvent renders one event on one line: time, type and its data.
func printEvent(w io.Writer, env eventEnvelope) error {
	data := "{}"
	if len(env.Data) > 0 {
		var b bytes.Buffer
		if json.Compact(&b, env.Data) == nil {
			data = b.String()
		}
	}
	_, err := fmt.Fprintf(w, "%s  %s  %s\n", env.Time.UTC().Format(time.RFC3339), env.Type, truncate(data, 160))
	return err
}
