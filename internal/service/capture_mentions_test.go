package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A capture submission's mentions resolve as an inbox note's do, for the
// owner and for a restricted writer alike: the stored object holds the
// parsed entity URIs (an empty mention dropped), each with a mention edge,
// and a mention of an entity not yet recorded (unknown) becomes a thin
// entity. The inbox note of the same caller holds the same URIs.
func TestAnalyzeSubmission_MentionsResolveAsInbox(t *testing.T) {
	svc, driver := jpEnv(t)
	writer, err := sharing.CompileFor(context.Background(), driver.Sharing(), jpWriter, "", time.Now())
	require.NoError(t, err)
	sent := []string{"@client.acme", "", "ctxt://entity/project/unknown-one"}
	want := []string{"ctxt://entity/client/acme", "ctxt://entity/project/unknown-one"}
	for _, c := range []struct {
		name string
		ctx  context.Context
	}{
		{"owner", ownerCtx()},
		{"restricted writer", sharing.WithViewer(context.Background(), writer)},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, err := svc.AnalyzeSubmission(c.ctx, AnalyzeRequest{
				Content: "a capture body of " + c.name, Type: "text", Pipeline: "regr", SuppliedContent: true,
				Source: "https://example.com/" + c.name, Mentions: sent,
			})
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			job := jpDrain(ctx, cancel, t, svc, driver, res.JobID, true)
			require.Equal(t, storage.JobCompleted, job.Status, "job error: %s", job.Error)

			obj, err := driver.Objects().Get(ownerCtx(), job.ResultID)
			require.NoError(t, err)
			assert.ElementsMatch(t, want, uriStrings(obj.Mentions))
			ent, err := driver.Entities().Get(ownerCtx(), "project/unknown-one")
			require.NoError(t, err)
			require.NotNil(t, ent, "unknown mention: no thin entity")
			assert.Equal(t, storage.ContentStatusThin, ent.ContentStatus)
			edges, err := driver.Edges().ListFrom(ownerCtx(), storage.EdgeEndpointObject, obj.ID)
			require.NoError(t, err)
			var targets []string
			for _, e := range edges {
				if e.EdgeType == storage.EdgeTypeMentions && e.ToType == storage.EdgeEndpointEntity {
					targets = append(targets, e.ToID)
				}
			}
			assert.ElementsMatch(t, want, targets)

			note, err := svc.CaptureToInbox(c.ctx, InboxCaptureRequest{Content: "an inbox note of " + c.name, Mentions: mentions.ParseSlice(sent)})
			require.NoError(t, err)
			assert.ElementsMatch(t, want, uriStrings(note.Mentions), "inbox resolves the same mentions")
		})
	}
}

// uriStrings renders us as strings.
func uriStrings(us []uri.URI) []string {
	out := make([]string, 0, len(us))
	for _, u := range us {
		out = append(out, u.String())
	}
	return out
}
