package pipeline

import (
	"context"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A draft's content is what was submitted; its source is a label a caller
// chose, never a file to open. This file carries what a step may rely on
// beyond the draft, in the run's context, where neither a request nor a
// step can set it: the content the run started with, and whether the
// server itself queued the run with paths to read.

type submittedKey struct{}

// WithSubmitted records content as the bytes the run was given. The first
// record wins, so a hop to another pipeline keeps the original.
func WithSubmitted(ctx context.Context, content string) context.Context {
	if _, ok := ctx.Value(submittedKey{}).(string); ok {
		return ctx
	}
	return context.WithValue(ctx, submittedKey{}, content)
}

// Submitted is the content the run started with, "" when unrecorded. A
// step that reads media after another step replaced the content with text
// reads it from here.
func Submitted(ctx context.Context) string {
	s, _ := ctx.Value(submittedKey{}).(string)
	return s
}

type serverPathsKey struct{}

// WithServerPaths allows the run's steps to read the server paths its
// payload names. Only for a job the server queued for an owner's importer
// run; content a caller submitted never carries it.
func WithServerPaths(ctx context.Context) context.Context {
	return context.WithValue(ctx, serverPathsKey{}, true)
}

// ServerPathsAllowed reports whether the run may read server paths.
func ServerPathsAllowed(ctx context.Context) bool {
	ok, _ := ctx.Value(serverPathsKey{}).(bool)
	return ok
}

// withDraftContent records draft's content, for a run whose caller
// recorded none.
func withDraftContent(ctx context.Context, draft *storage.KnowledgeObject) context.Context {
	return WithSubmitted(ctx, ContentBytes(draft))
}
