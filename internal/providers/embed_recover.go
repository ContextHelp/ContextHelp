package providers

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Some models answer some texts with an all-zero vector and then answer
// every other text the same way until they are unloaded. A leading space
// gets such a text through a freshly loaded model.

// unloader is a provider whose model can be unloaded to clear that state.
type unloader interface {
	target() (endpoint, model string)
	unload(ctx context.Context) error
	// loaded reports whether the model server still lists the model.
	loaded(ctx context.Context) (bool, error)
}

const (
	// unloadTimeout bounds one unload request.
	unloadTimeout = 10 * time.Second
	// questionGrace is how long a question waits for its unload to be
	// taken, so that a process ending with the answer still delivers it.
	questionGrace = 250 * time.Millisecond
	// loadedPoll is the pause between two looks for an unloaded model.
	loadedPoll = 100 * time.Millisecond
	// After coolAfter recoveries in a row that ended in zero, a zero answer
	// is not asked again for coolDown. The model is still unloaded, at most
	// once per coolUnload: a text may have spoiled it for the others.
	coolAfter  = 3
	coolDown   = 10 * time.Minute
	coolUnload = time.Minute
)

// Variables for the tests.
var (
	// unloadWait bounds the wait for an unloaded model to leave memory.
	unloadWait  = 30 * time.Second
	recoveryNow = time.Now
)

// modelGate serialises the unloads of one model across every provider
// instance of the process.
type modelGate struct {
	held    chan struct{}
	unloads atomic.Uint64
	// failures counts the recoveries in a row that ended in zero; any
	// vector resets it.
	failures  atomic.Int32
	coolUntil atomic.Pointer[time.Time]
	// unloaded is when the last unload was asked for.
	unloaded atomic.Pointer[time.Time]
}

var modelGates sync.Map // [2]string{endpoint, model} -> *modelGate

func gateFor(u unloader) *modelGate {
	endpoint, model := u.target()
	v, _ := modelGates.LoadOrStore([2]string{endpoint, model}, &modelGate{held: make(chan struct{}, 1)})
	g, _ := v.(*modelGate)
	return g
}

func zeroAnswer(err error) bool {
	var zero *ZeroVectorError
	return errors.As(err, &zero)
}

func (g *modelGate) cooling() bool {
	return g.failures.Load() >= coolAfter && recoveryNow().Before(*g.coolUntil.Load())
}

// unloadDue reports whether an unload may be sent during a cool-down.
func (g *modelGate) unloadDue() bool {
	last := g.unloaded.Load()
	return last == nil || recoveryNow().Sub(*last) >= coolUnload
}

// failed counts a recovery that ended in zero.
func (g *modelGate) failed(model string) {
	until := recoveryNow().Add(coolDown)
	g.coolUntil.Store(&until)
	if g.failures.Add(1) == coolAfter {
		slog.Warn("embedding: recovery keeps failing; all-zero answers are not asked again for a while",
			"model", model, "cool_down", coolDown)
	}
}

// awaitGone waits until the model server no longer lists the model: an
// unload of one that is serving only marks it, and it takes new requests
// until then. It gives up after unloadWait or when it cannot tell, and
// reports false when the model was still listed.
func awaitGone(ctx context.Context, u unloader) bool {
	ctx, cancel := context.WithTimeout(ctx, unloadWait)
	defer cancel()
	for {
		if loaded, err := u.loaded(ctx); err != nil || !loaded {
			return ctx.Err() == nil
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(loadedPoll):
		}
	}
}

// reload asks for the model to be unloaded and reports whether the request
// was taken.
func (g *modelGate) reload(ctx context.Context, u unloader) bool {
	// Sent even when the caller is gone: the model stays bad otherwise.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unloadTimeout)
	defer cancel()
	err := u.unload(ctx)
	if err != nil {
		slog.Debug("embedding: model not unloaded", "err", err)
	}
	now := recoveryNow()
	g.unloaded.Store(&now)
	g.unloads.Add(1)
	return err == nil
}

// await runs fn and waits for it until ctx ends.
func await(ctx context.Context, fn func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// drop unloads the model after a question got zeros, unless another caller
// is at it or has unloaded it since seen was read.
func (g *modelGate) drop(ctx context.Context, u unloader, seen uint64) {
	if g.cooling() && !g.unloadDue() {
		return
	}
	select {
	case g.held <- struct{}{}:
	default:
		return
	}
	grace, cancel := context.WithTimeout(ctx, questionGrace)
	defer cancel()
	await(grace, func() {
		defer func() { <-g.held }()
		if g.unloads.Load() == seen {
			g.reload(ctx, u)
		}
	})
}

// take waits for the gate until ctx ends. A free gate is taken even when
// the caller is gone, for the unload.
func (g *modelGate) take(ctx context.Context) bool {
	select {
	case g.held <- struct{}{}:
		return true
	default:
	}
	select {
	case g.held <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

// recover gets a vector for text after a zero answer, zero: unload and ask
// with the same text, then with a space in front. seen is the unload count
// read before that answer's call.
func (g *modelGate) recover(ctx context.Context, u unloader, seen uint64, zero error, text string,
	ask func(string) ([]float32, error)) (vec []float32, err error) {
	if !g.take(ctx) {
		return nil, ctx.Err()
	}
	// The gate stays held until the unload under way is done, also when the
	// caller is gone.
	var sending sync.WaitGroup
	defer func() {
		if ctx.Err() == nil {
			<-g.held
			return
		}
		go func() {
			sending.Wait()
			<-g.held
		}()
	}()
	// Another caller unloaded the model meanwhile: it may work now.
	if g.unloads.Load() != seen {
		if vec, err = ask(text); !zeroAnswer(err) {
			return vec, err
		}
	}
	unload := func() bool {
		sending.Add(1)
		var ok bool
		await(ctx, func() {
			defer sending.Done()
			ok = g.reload(ctx, u)
		})
		return ctx.Err() == nil && ok
	}
	if g.cooling() {
		if g.unloadDue() {
			unload()
		}
		return nil, zero
	}
	// stayed: the model was still in memory when it was asked again, so its
	// answer says nothing about a reloaded one.
	prefix, stayed := "", false
	for _, prefix = range []string{"", " "} {
		stayed = unload() && !awaitGone(ctx, u)
		if vec, err = ask(prefix + text); !zeroAnswer(err) {
			break
		}
	}
	if zeroAnswer(err) {
		if unload() { // leave a working model to the next caller
			awaitGone(ctx, u)
		}
	}
	_, model := u.target()
	if zeroAnswer(err) && !stayed {
		g.failed(model)
	}
	switch {
	case err == nil && prefix != "":
		slog.Warn("embedding: text only embedded with a leading space", "model", model)
	case err != nil && !errors.Is(ctx.Err(), context.Canceled):
		slog.Warn("embedding: all-zero vector, recovery failed", "model", model)
	}
	return vec, err
}
