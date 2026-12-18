package cmd

import (
	"context"
	"errors"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

// The enqueue commands (analyze, bare `ctxt <content>`, capture tabs,
// capture history) hand content to the one resolved dpkms instance over
// POST /api/v1/analyze. There is no local queue behind it: when the
// instance cannot be reached the command exits 70, when it rejects the
// token it exits 5, and neither is retried (ADR-077 §2).

// enqueueClient resolves this invocation's endpoint and returns a client
// for it, with the resolution (whose Key scopes client-side state).
func enqueueClient(cmd *cobra.Command, extra ...dpkmsclient.Option) (*dpkmsclient.Client, dpkmsclient.Resolved, error) {
	r, err := resolveEndpoint(cmd)
	if err != nil {
		return nil, r, err
	}
	c, err := dpkmsclient.New(r.Endpoint, clientOptions(cmd, extra...)...)
	if err != nil {
		return nil, r, err
	}
	return c, r, nil
}

// urlCaptureRequest is the request `ctxt capture <url>` builds for one
// URL: the server picks the pipeline.
func urlCaptureRequest(u, focusProfile string) dpkmsclient.AnalyzeRequest {
	return dpkmsclient.AnalyzeRequest{Content: u, Source: u, Type: objectTypeURL, Profile: focusProfile}
}

// enqueueItem enqueues one item of a batch or a watch, none of which
// has --no-dedup. An answer naming an earlier job that ended without a
// result (a dedup hit, or a resend's key) is that item's error, from
// keptFailed: it says the job failed or was cancelled and how to run the
// content again. The job ID is returned with it, for the report.
func enqueueItem(ctx context.Context, client *dpkmsclient.Client, req dpkmsclient.AnalyzeRequest) (string, error) {
	res, err := client.AnalyzeSubmission(ctx, req)
	if err != nil {
		return "", err
	}
	if endedStatus(res.Status) {
		return res.JobID, keptFailed(ctx, client, keptAnswer{JobID: res.JobID, Status: res.Status, Dedup: res.Deduplicated != ""})
	}
	return res.ID(), nil
}

// endsBatch reports an enqueue failure after which a batch stops: nothing
// answered at the instance, the instance rejected the token, or the run
// was canceled. The next item would fail the same way, and a rejected
// token is never retried.
func endsBatch(err error) bool {
	if errors.Is(err, context.Canceled) {
		return true
	}
	var ke *output.Error
	return errors.As(err, &ke) &&
		(ke.Code == output.CodePrerequisite || ke.Code == output.CodeUnauthorized)
}

// sendFailure renders one item's enqueue failure for a report: the
// instance's answer when it gave one.
func sendFailure(err error) string {
	var re *dpkmsclient.RemoteError
	if errors.As(err, &re) {
		return re.Error()
	}
	return err.Error()
}
