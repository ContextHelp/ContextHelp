package providers_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings/embeddingtest"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

const (
	spoiler = "import secretmodule"
	healthy = "numbat sightings"
)

func spoils(in string) bool { return in == spoiler }

func stubbed(s *embeddingtest.OllamaStub, model string) providers.EmbeddingProvider {
	return providers.NewOllamaEmbeddingProvider(s.URL, model)
}

// syncBuffer collects log output written from several goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func warnings(t *testing.T) *syncBuffer {
	t.Helper()
	b := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(b, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return b
}

func wantStubCalls(t *testing.T, s *embeddingtest.OllamaStub, unloads int, inputs ...string) {
	t.Helper()
	if got := s.Inputs(); strings.Join(got, "|") != strings.Join(inputs, "|") {
		t.Errorf("inputs %q, want %q", got, inputs)
	}
	if got := s.Unloads(); len(got) != unloads {
		t.Errorf("unloads %q, want %d", got, unloads)
	}
}

func wantOneWarning(t *testing.T, logs *syncBuffer, part string) {
	t.Helper()
	out := logs.String()
	if strings.Count(out, "level=WARN") != 1 || !strings.Contains(out, part) || !strings.Contains(out, "stub-embed") {
		t.Errorf("warnings %q, want one with %q and the model", out, part)
	}
	if strings.Contains(out, "secretmodule") {
		t.Errorf("warning carries the text: %q", out)
	}
}

func isZero(err error) bool {
	var zero *providers.ZeroVectorError
	return errors.As(err, &zero)
}

// A text that spoils the model is asked again after an unload, then behind
// a space.
func TestEmbedRecovery_BehindASpace(t *testing.T) {
	logs := warnings(t)
	s := embeddingtest.NewOllamaStub(t)
	s.SpoilBy(spoils)
	vec, err := providers.Embed(context.Background(), stubbed(s, "stub-embed"), spoiler)
	if err != nil || len(vec) != embeddingtest.StubDimension {
		t.Fatalf("vec %v, err %v", vec, err)
	}
	wantStubCalls(t, s, 2, spoiler, spoiler, " "+spoiler)
	wantOneWarning(t, logs, "leading space")
}

// A text that only met a spoiled model needs one reload, and no space.
func TestEmbedRecovery_SpoiledModel(t *testing.T) {
	logs := warnings(t)
	s := embeddingtest.NewOllamaStub(t)
	s.Spoil()
	if _, err := providers.Embed(context.Background(), stubbed(s, "stub-embed"), healthy); err != nil {
		t.Fatal(err)
	}
	wantStubCalls(t, s, 1, healthy, healthy)
	if out := logs.String(); out != "" {
		t.Errorf("warnings %q, want none", out)
	}
}

// When nothing works, the model is unloaded once more for the next caller.
func TestEmbedRecovery_GivesUp(t *testing.T) {
	logs := warnings(t)
	s := embeddingtest.NewOllamaStub(t)
	s.SpoilBy(func(in string) bool { return strings.TrimPrefix(in, " ") == spoiler })
	p := stubbed(s, "stub-embed")
	if _, err := providers.Embed(context.Background(), p, spoiler); !isZero(err) {
		t.Fatalf("err = %v, want a ZeroVectorError", err)
	}
	wantStubCalls(t, s, 3, spoiler, spoiler, " "+spoiler)
	if s.Spoiled() {
		t.Error("the model is left spoiled")
	}
	wantOneWarning(t, logs, "recovery failed")
}

func TestEmbedRecovery_FailedUnloadGoesOn(t *testing.T) {
	s := embeddingtest.NewOllamaStub(t)
	s.SpoilBy(spoils)
	s.OnUnload(func() bool { return false })
	if _, err := providers.Embed(context.Background(), stubbed(s, "stub-embed"), spoiler); err != nil {
		t.Fatal(err)
	}
	wantStubCalls(t, s, 2, spoiler, spoiler, " "+spoiler)
}

// hung is an unload that is not answered before the test ends.
func hung(t *testing.T, s *embeddingtest.OllamaStub) {
	t.Helper()
	release := make(chan struct{})
	s.OnUnload(func() bool { <-release; return true })
	t.Cleanup(func() { close(release) })
}

func within(t *testing.T, limit time.Duration, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("no answer within %s", limit)
		return nil
	}
}

func TestEmbedRecovery_CallerCancels(t *testing.T) {
	logs := warnings(t)
	s := embeddingtest.NewOllamaStub(t)
	s.SpoilBy(spoils)
	hung(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(100*time.Millisecond, cancel)
	err := within(t, 2*time.Second, func() error {
		_, err := providers.Embed(ctx, stubbed(s, "stub-embed"), spoiler)
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the caller's cancellation", err)
	}
	if out := logs.String(); out != "" {
		t.Errorf("warnings %q, want none for a caller giving up", out)
	}
}

// Waiting for another caller's recovery ends with the caller's context.
func TestEmbedRecovery_CancelsWhileWaiting(t *testing.T) {
	s := embeddingtest.NewOllamaStub(t)
	s.Spoil()
	release := make(chan struct{})
	s.OnUnload(func() bool { <-release; return true })
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free) // before the stub's server closes
	first := make(chan error, 1)
	go func() {
		_, err := providers.Embed(context.Background(), stubbed(s, "stub-embed"), healthy)
		first <- err
	}()
	for i := 0; len(s.Unloads()) == 0; i++ {
		if i == 2000 {
			t.Fatal("the first caller asked for no unload")
		}
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := within(t, 2*time.Second, func() error {
		_, err := providers.Embed(ctx, stubbed(s, "stub-embed"), healthy)
		return err
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the caller's deadline", err)
	}
	free()
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

// A question gets its error at once and leaves the model to be unloaded.
func TestEmbedRecovery_Question(t *testing.T) {
	s := embeddingtest.NewOllamaStub(t)
	s.SpoilBy(spoils)
	p := stubbed(s, "stub-embed")
	if _, err := providers.EmbedQuestion(context.Background(), p, spoiler); !isZero(err) {
		t.Fatalf("err = %v, want a ZeroVectorError", err)
	}
	wantStubCalls(t, s, 1, spoiler)
	if _, err := providers.EmbedQuestion(context.Background(), p, healthy); err != nil {
		t.Fatalf("the next question: %v", err)
	}
}

func TestEmbedRecovery_QuestionDoesNotWait(t *testing.T) {
	s := embeddingtest.NewOllamaStub(t)
	s.Spoil()
	hung(t, s)
	p := stubbed(s, "stub-embed")
	// The second question finds the unload under way and asks for none.
	for range 2 {
		err := within(t, 2*time.Second, func() error {
			_, err := providers.EmbedQuestion(context.Background(), p, healthy)
			return err
		})
		if !isZero(err) {
			t.Fatalf("err = %v, want a ZeroVectorError", err)
		}
	}
	wantStubCalls(t, s, 1, healthy, healthy)
}

// Callers that all got zeros share one reload, whichever provider instance
// they use.
func TestEmbedRecovery_Concurrent(t *testing.T) {
	const callers = 8
	for name, embed := range map[string]func(context.Context, providers.EmbeddingProvider, string) ([]float32, error){
		"stored": providers.Embed, "question": providers.EmbedQuestion,
	} {
		t.Run(name, func(t *testing.T) {
			s := embeddingtest.NewOllamaStub(t)
			s.Spoil()
			// The model is not fresh before every caller has its zero.
			s.OnUnload(func() bool {
				for range 2000 {
					if len(s.Inputs()) >= callers {
						break
					}
					time.Sleep(time.Millisecond)
				}
				return true
			})
			var wg sync.WaitGroup
			for range callers {
				p := stubbed(s, "stub-embed")
				wg.Go(func() {
					_, err := embed(context.Background(), p, healthy)
					if name == "stored" && err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			// A question's unload may outlive the question.
			if got := s.Unloads(); len(got) != 1 {
				t.Errorf("unloads %q, want 1", got)
			}
		})
	}
}

// Only the model that was called is unloaded.
func TestEmbedRecovery_UnloadsOnlyTheModelCalled(t *testing.T) {
	s := embeddingtest.NewOllamaStub(t)
	s.SpoilBy(spoils)
	_ = stubbed(s, "other-model")
	if _, err := providers.Embed(context.Background(), stubbed(s, "stub-embed"), spoiler); err != nil {
		t.Fatal(err)
	}
	for _, m := range s.Unloads() {
		if m != "stub-embed" {
			t.Errorf("unloaded %q, only stub-embed was called", m)
		}
	}
	if len(s.Unloads()) == 0 {
		t.Error("nothing unloaded")
	}
}

// holding spoils the model with a request in flight on it, which ends after
// the caller has looked twice whether the model is gone.
func holding(t *testing.T, s *embeddingtest.OllamaStub) {
	t.Helper()
	s.Spoil()
	release := s.Hold()
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		for s.PSCalls() < 2 {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
		}
		release()
	}()
}

// An unload is over only once the server no longer lists the model, under
// either of its names.
func TestEmbedRecovery_WaitsForTheUnload(t *testing.T) {
	for _, model := range []string{"stub-embed", "stub-embed:latest", "Stub-Embed", "registry.ollama.ai/library/stub-embed"} {
		t.Run(model, func(t *testing.T) {
			s := embeddingtest.NewOllamaStub(t)
			holding(t, s)
			if _, err := providers.Embed(context.Background(), stubbed(s, model), healthy); err != nil {
				t.Fatal(err)
			}
			wantStubCalls(t, s, 1, healthy, healthy)
		})
	}
}

func TestEmbedRecovery_GoesOnWithoutPS(t *testing.T) {
	s := embeddingtest.NewOllamaStub(t)
	s.SpoilBy(spoils)
	s.FailPS()
	err := within(t, 2*time.Second, func() error {
		_, err := providers.Embed(context.Background(), stubbed(s, "stub-embed"), spoiler)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A model that stays listed is waited for only so long.
func TestEmbedRecovery_WaitForTheUnloadEnds(t *testing.T) {
	providers.SetUnloadWait(t, 50*time.Millisecond)
	s := embeddingtest.NewOllamaStub(t)
	s.Spoil()
	t.Cleanup(s.Hold())
	err := within(t, 5*time.Second, func() error {
		_, err := providers.Embed(context.Background(), stubbed(s, "stub-embed"), healthy)
		return err
	})
	if !isZero(err) {
		t.Fatalf("err = %v, want a ZeroVectorError", err)
	}
	wantStubCalls(t, s, 3, healthy, healthy, " "+healthy)
}

func TestEmbedRecovery_CancelsWhileTheModelStays(t *testing.T) {
	s := embeddingtest.NewOllamaStub(t)
	s.Spoil()
	t.Cleanup(s.Hold())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(100*time.Millisecond, cancel)
	err := within(t, 2*time.Second, func() error {
		_, err := providers.Embed(ctx, stubbed(s, "stub-embed"), healthy)
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the caller's cancellation", err)
	}
}

func TestEmbedRecovery_QuestionDoesNotWaitForTheModel(t *testing.T) {
	s := embeddingtest.NewOllamaStub(t)
	s.Spoil()
	t.Cleanup(s.Hold())
	err := within(t, 2*time.Second, func() error {
		_, err := providers.EmbedQuestion(context.Background(), stubbed(s, "stub-embed"), healthy)
		return err
	})
	if !isZero(err) || s.PSCalls() != 0 {
		t.Fatalf("err = %v after %d looks at the model list, want a ZeroVectorError and none", err, s.PSCalls())
	}
}

// failRecoveries runs n recoveries that end in zero, on a model that answers
// nothing else.
func failRecoveries(t *testing.T, s *embeddingtest.OllamaStub, p providers.EmbeddingProvider, n int) {
	t.Helper()
	s.Answer(embeddingtest.AnswerZero)
	for range n {
		if _, err := providers.Embed(context.Background(), p, healthy); !isZero(err) {
			t.Fatalf("err = %v, want a ZeroVectorError", err)
		}
	}
}

// A model that always answers zero stops being reloaded for a while.
func TestEmbedRecovery_CoolDown(t *testing.T) {
	logs := warnings(t)
	clock := time.Now()
	providers.SetRecoveryClock(t, func() time.Time { return clock })
	s := embeddingtest.NewOllamaStub(t)
	p := stubbed(s, "stub-embed")
	calls := func(unloads, inputs int) {
		t.Helper()
		if u, in := len(s.Unloads()), len(s.Inputs()); u != unloads || in != inputs {
			t.Errorf("%d unloads and %d embed calls, want %d and %d", u, in, unloads, inputs)
		}
	}
	failRecoveries(t, s, p, 3)
	calls(9, 9)
	failRecoveries(t, s, p, 1)
	calls(9, 10)
	if _, err := providers.EmbedQuestion(context.Background(), p, healthy); !isZero(err) {
		t.Fatalf("err = %v, want a ZeroVectorError", err)
	}
	calls(9, 11)

	clock = clock.Add(10*time.Minute + time.Second)
	failRecoveries(t, s, p, 2) // one more failure in a row is enough
	calls(12, 15)
	if n := strings.Count(logs.String(), "keeps failing"); n != 1 {
		t.Errorf("cool-down logged %d times, want once: %q", n, logs.String())
	}
}

// During a cool-down the model is still unloaded, once a minute: a text
// spoils it for the others.
func TestEmbedRecovery_CoolDownStillUnloads(t *testing.T) {
	for name, embed := range map[string]func(context.Context, providers.EmbeddingProvider, string) ([]float32, error){
		"stored": providers.Embed, "question": providers.EmbedQuestion,
	} {
		t.Run(name, func(t *testing.T) {
			clock := time.Now()
			providers.SetRecoveryClock(t, func() time.Time { return clock })
			s := embeddingtest.NewOllamaStub(t)
			p := stubbed(s, "stub-embed")
			failRecoveries(t, s, p, 3)
			s.Answer(embeddingtest.AnswerVector)
			s.Spoil()
			ask := func(unloads int) {
				t.Helper()
				if _, err := embed(context.Background(), p, healthy); !isZero(err) {
					t.Fatalf("err = %v, want a ZeroVectorError", err)
				}
				if got := len(s.Unloads()); got != unloads {
					t.Fatalf("%d unloads, want %d", got, unloads)
				}
			}
			clock = clock.Add(59 * time.Second)
			ask(9)
			clock = clock.Add(time.Second)
			ask(10)
			if _, err := embed(context.Background(), p, healthy); err != nil {
				t.Fatalf("after the unload: %v", err)
			}
		})
	}
}

// A zero from a model that never left memory is no failed recovery.
func TestEmbedRecovery_BusyModelStartsNoCoolDown(t *testing.T) {
	providers.SetUnloadWait(t, 20*time.Millisecond)
	logs := warnings(t)
	s := embeddingtest.NewOllamaStub(t)
	p := stubbed(s, "stub-embed")
	release := s.Hold()
	t.Cleanup(release)
	failRecoveries(t, s, p, 4)
	if got := len(s.Unloads()); got != 12 || strings.Contains(logs.String(), "keeps failing") {
		t.Errorf("%d unloads, want 12 and no cool-down: %q", got, logs.String())
	}
}

// A caller gone right after its zero answer leaves the unload behind it.
func TestEmbedRecovery_GoneBeforeTheGate(t *testing.T) {
	for range 40 {
		s := embeddingtest.NewOllamaStub(t)
		s.Spoil()
		ctx, cancel := context.WithCancel(context.Background())
		_, _ = providers.Embed(ctx, afterEmbed(s, 1, cancel), healthy)
		cancel()
		for i := 0; len(s.Unloads()) == 0; i++ {
			if i == 1000 {
				t.Fatal("no unload")
			}
			time.Sleep(time.Millisecond)
		}
	}
}

// Any vector ends the row of failures, whether it took a recovery or not.
func TestEmbedRecovery_CoolDownResets(t *testing.T) {
	for name, succeed := range map[string]func(*embeddingtest.OllamaStub){
		"recovered": (*embeddingtest.OllamaStub).Spoil,
		"ordinary":  func(*embeddingtest.OllamaStub) {},
	} {
		t.Run(name, func(t *testing.T) {
			s := embeddingtest.NewOllamaStub(t)
			p := stubbed(s, "stub-embed")
			failRecoveries(t, s, p, 2)
			s.Answer(embeddingtest.AnswerVector)
			succeed(s)
			if _, err := providers.Embed(context.Background(), p, healthy); err != nil {
				t.Fatal(err)
			}
			before := len(s.Unloads())
			failRecoveries(t, s, p, 2)
			if got := len(s.Unloads()) - before; got != 6 {
				t.Errorf("%d unloads for two more failures, want 6", got)
			}
		})
	}
}

// The gate stays held while a cancelled caller's unload is under way.
func TestEmbedRecovery_HeldUntilTheUnloadIsDone(t *testing.T) {
	s := embeddingtest.NewOllamaStub(t)
	s.Spoil()
	hung(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(100*time.Millisecond, cancel)
	if _, err := providers.Embed(ctx, stubbed(s, "stub-embed"), healthy); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the caller's cancellation", err)
	}
	if _, err := providers.EmbedQuestion(context.Background(), stubbed(s, "stub-embed"), healthy); !isZero(err) {
		t.Fatalf("err = %v, want a ZeroVectorError", err)
	}
	if got := s.Unloads(); len(got) != 1 {
		t.Errorf("unloads %q, want the one under way", got)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// afterEmbed is a provider that runs fn once its nth embed call is answered
// and before the answer is read.
func afterEmbed(s *embeddingtest.OllamaStub, n int, fn func()) providers.EmbeddingProvider {
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil || r.URL.Path != "/api/embed" {
			return resp, err
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
		if n--; n == 0 {
			fn()
		}
		return resp, err
	})}
	return providers.NewOllamaEmbeddingProvider(s.URL, "stub-embed", providers.WithOllamaEmbeddingHTTPClient(client))
}

// A caller that is gone still leaves the unload behind it.
func TestEmbedRecovery_UnloadOutlivesTheCaller(t *testing.T) {
	for _, tc := range []struct {
		name  string
		embed func(context.Context, providers.EmbeddingProvider, string) ([]float32, error)
		// gone is the embed call after which the caller gives up, unloads
		// how many are sent in all.
		gone, unloads int
	}{
		{"question", providers.EmbedQuestion, 1, 1},
		{"last unload of a stored text", providers.Embed, 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := embeddingtest.NewOllamaStub(t)
			s.Answer(embeddingtest.AnswerZero)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			_, _ = tc.embed(ctx, afterEmbed(s, tc.gone, cancel), healthy)
			for i := 0; len(s.Unloads()) < tc.unloads; i++ {
				if i == 2000 {
					t.Fatalf("%d unloads, want %d", len(s.Unloads()), tc.unloads)
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
}

// A question whose zero is older than another caller's unload asks for none.
func TestEmbedRecovery_QuestionAfterAnotherUnload(t *testing.T) {
	s := embeddingtest.NewOllamaStub(t)
	s.Spoil()
	p := afterEmbed(s, 1, func() {
		if _, err := providers.Embed(context.Background(), stubbed(s, "stub-embed"), healthy); err != nil {
			t.Error(err)
		}
	})
	if _, err := providers.EmbedQuestion(context.Background(), p, healthy); !isZero(err) {
		t.Fatalf("err = %v, want a ZeroVectorError", err)
	}
	if got := s.Unloads(); len(got) != 1 {
		t.Errorf("unloads %q, want only the other caller's", got)
	}
}
