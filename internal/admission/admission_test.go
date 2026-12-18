package admission

import (
	"testing"
	"time"
)

// A bucket holds Burst tokens, refills at PerMinute, and a refusal names
// the wait to the next token without taking one.
func TestBucketsRefillAndWait(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	b := NewBuckets(Rule{PerMinute: 120, Burst: 120}, func() time.Time { return now })
	for i := 0; i < 120; i++ {
		if ok, _ := b.Take("a"); !ok {
			t.Fatalf("token %d refused", i)
		}
	}
	ok, wait := b.Take("a")
	if ok || wait != 500*time.Millisecond {
		t.Fatalf("121st: ok=%v wait=%v, want refused with 500ms", ok, wait)
	}
	if ok, _ := b.Take("b"); !ok {
		t.Fatal("another key shares the bucket")
	}
	now = now.Add(30 * time.Second)
	for i := 0; i < 60; i++ {
		if ok, _ := b.Take("a"); !ok {
			t.Fatalf("refilled token %d refused", i)
		}
	}
	if ok, _ := b.Take("a"); ok {
		t.Fatal("bucket refilled past 60 in 30 s")
	}
	now = now.Add(time.Hour)
	if ok, _ := b.Peek("a"); !ok {
		t.Fatal("peek after an hour")
	}
}

// The text forms of scope keys never collide.
func TestScopeText(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range []Scope{{ClassOwner, ""}, {ClassSystem, "watcher"}, {ClassUnresolved, ""}, {ClassPrincipal, "unresolved"}, {ClassPrincipal, "owner"}} {
		if seen[s.String()] {
			t.Errorf("%s collides", s)
		}
		seen[s.String()] = true
	}
}
