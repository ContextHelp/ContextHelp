package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// gateLLM blocks every draft call until release closes, then answers
// with nothing new.
type gateLLM struct {
	entered chan struct{}
	release chan struct{}
}

func (l *gateLLM) Generate(ctx context.Context, _ string) (string, error) {
	l.entered <- struct{}{}
	select {
	case <-l.release:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	return "", nil
}

func (l *gateLLM) Name() string { return "gate" }

// writeProfileFile writes an instance config whose profile p has tags.
func writeProfileFile(t *testing.T, path, tag string) {
	t.Helper()
	body := "storage:\n  data_dir: " + filepath.Join(filepath.Dir(path), "data") +
		"\nprofile:\n  profiles:\n    p:\n      description: P\n      tags: [" + tag + "]\n"
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

// A request that started before a reload finishes on the old snapshot;
// the next request reads the new one.
func TestSuggestInFlightKeepsOldSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dpkms.yaml")
	writeProfileFile(t, path, "alpha")
	opts, err := config.LoadOptions("dpkms", "", []string{path}, nil)
	require.NoError(t, err)
	r, err := config.NewReloadable(opts, nil)
	require.NoError(t, err)

	svc := newTestService(t)
	WithConfigSnapshot(r.Snapshot)(svc)
	llm := &gateLLM{entered: make(chan struct{}, 1), release: make(chan struct{})}
	WithSuggestModel(llm, false)(svc)
	WithSuggestModelTimeout(10 * time.Second)(svc)

	req := SuggestRequest{Kind: SuggestKindTag, Content: "Notes on alpha and beta. " + suggestArticle, Profile: "p"}
	type answer struct {
		rows []Suggestion
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		rows, err := suggestRows(ownerCtx(), svc, req)
		done <- answer{rows, err}
	}()
	select {
	case <-llm.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the draft never reached the model")
	}

	writeProfileFile(t, path, "beta")
	require.NoError(t, r.Reload(r.Options()))
	close(llm.release)

	var inFlight answer
	select {
	case inFlight = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the in-flight request never finished")
	}
	require.NoError(t, inFlight.err)
	assert.Contains(t, values(inFlight.rows), "alpha", "the in-flight request keeps the old tags")
	assert.NotContains(t, values(inFlight.rows), "beta")

	llm.entered = make(chan struct{}, 1)
	next, err := suggestRows(ownerCtx(), svc, req)
	require.NoError(t, err)
	assert.Contains(t, values(next), "beta", "the next request reads the new tags")
	assert.NotContains(t, values(next), "alpha")
}
