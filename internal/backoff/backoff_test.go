package backoff

import (
	"encoding/json"
	"math/rand"
	"os"
	"testing"
	"time"

	"hop.top/kit/go/core/util"
)

// pinned returns an Int63n that always answers the bottom (0) or the
// top (n-1) of its range, so a test reaches both ends of [0, cap].
func pinned(top bool) func(int64) int64 {
	return func(n int64) int64 {
		if top {
			return n - 1
		}
		return 0
	}
}

func TestBackoffJobRetryBounds(t *testing.T) {
	p := JobRetry()
	caps := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second}
	for n, want := range caps {
		p.Int63n = pinned(false)
		if got := p.Delay(n); got != 0 {
			t.Errorf("retry %d bottom: got %v, want 0", n, got)
		}
		p.Int63n = pinned(true)
		if got := p.Delay(n); got != want {
			t.Errorf("retry %d top: got %v, want %v", n, got, want)
		}
	}
	// The cap holds however many retries a job is allowed.
	p.Int63n = pinned(true)
	if got := p.Delay(30); got != 5*time.Minute {
		t.Errorf("retry 30 top: got %v, want the 5m cap", got)
	}
}

func TestBackoffDefaultRandStaysInRange(t *testing.T) {
	p := Policy{Config: util.RetryConfig{BaseDelay: time.Second, MaxDelay: time.Minute}}
	for i := 0; i < 1000; i++ {
		d := p.Delay(2)
		if d < 0 || d > 4*time.Second {
			t.Fatalf("draw %d: %v outside [0, 4s]", i, d)
		}
	}
}

// TestBackoffKitRetryVectors runs kit's retry-v1 vectors (copied into
// testdata with kit's licence) through Policy: the unjittered delays are
// the caps, and every jitter_bounds case reaches 0 at the bottom, max_ns
// at the top and stays inside [0, max_ns] for seeded draws.
func TestBackoffKitRetryVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/kit-retry-v1/backoff.json")
	if err != nil {
		t.Fatal(err)
	}
	type cfg struct {
		BaseNS int64 `json:"base_ns"`
		MaxNS  int64 `json:"max_ns"`
	}
	var doc struct {
		Backoff []struct {
			Name    string `json:"name"`
			Config  cfg    `json:"config"`
			Attempt int    `json:"attempt"`
			DelayNS int64  `json:"delay_ns"`
		} `json:"backoff"`
		JitterBounds []struct {
			Name    string `json:"name"`
			Config  cfg    `json:"config"`
			Attempt int    `json:"attempt"`
			MaxNS   int64  `json:"max_ns"`
		} `json:"jitter_bounds"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Backoff) == 0 || len(doc.JitterBounds) == 0 {
		t.Fatal("vector file holds no cases")
	}
	policy := func(c cfg) Policy {
		return Policy{Config: util.RetryConfig{BaseDelay: time.Duration(c.BaseNS), MaxDelay: time.Duration(c.MaxNS)}}
	}
	for _, v := range doc.Backoff {
		p := policy(v.Config)
		p.Int63n = pinned(true)
		if got := p.Delay(v.Attempt); int64(got) != v.DelayNS {
			t.Errorf("%s: top of range %d, want %d", v.Name, got, v.DelayNS)
		}
	}
	rng := rand.New(rand.NewSource(1))
	for _, v := range doc.JitterBounds {
		p := policy(v.Config)
		p.Int63n = pinned(false)
		if got := p.Delay(v.Attempt); got != 0 {
			t.Errorf("%s: bottom %d, want 0", v.Name, got)
		}
		p.Int63n = pinned(true)
		if got := p.Delay(v.Attempt); int64(got) != v.MaxNS {
			t.Errorf("%s: top %d, want %d", v.Name, got, v.MaxNS)
		}
		p.Int63n = rng.Int63n
		for i := 0; i < 1000; i++ {
			if got := p.Delay(v.Attempt); got < 0 || int64(got) > v.MaxNS {
				t.Fatalf("%s: draw %d = %d outside [0, %d]", v.Name, i, got, v.MaxNS)
			}
		}
	}
}
