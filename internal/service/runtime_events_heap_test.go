package service

import (
	"fmt"
	"runtime"
	"testing"
	"time"
)

// heapAfterGC is the live heap after two collections.
func heapAfterGC() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// fillExact fills a per-principal submission counter to keys keys, each
// holding its full PrincipalSubmissionsEvent+1 timestamps in a slice of
// exact size: the floor of what the counter holds at that bound.
func fillExact(keys int) *rollingTimes {
	keep := PrincipalSubmissionsEvent + 1
	r := newRollingTimes(PrincipalEventWindow, keep)
	now := time.Unix(1_800_000_000, 0)
	for k := 0; k < keys; k++ {
		ts := make([]time.Time, keep)
		for i := range ts {
			ts[i] = now.Add(time.Duration(i) * time.Second)
		}
		r.m[fmt.Sprintf("prn_%08d", k)] = ts
	}
	return r
}

// fillByAdd fills the same counter to its eventKeys bound through add,
// keep events per key inside the window, as a runaway would.
func fillByAdd() *rollingTimes {
	keep := PrincipalSubmissionsEvent + 1
	r := newRollingTimes(PrincipalEventWindow, keep)
	now := time.Unix(1_800_000_000, 0)
	for k := 0; k < eventKeys; k++ {
		key := fmt.Sprintf("prn_%08d", k)
		for i := 0; i < keep; i++ {
			r.add(key, now.Add(time.Duration(i)*time.Millisecond))
		}
	}
	return r
}

func mib(b uint64) float64 { return float64(b) / (1 << 20) }

// The per-principal submission counter filled to its key bound holds
// about 33 MiB of heap at 4,096 keys and about 79 MiB at 10,000 (Go
// heap after GC, 24-byte timestamps, exact-size slices: a floor), the
// figures behind the 4,096-key bound. Filled through add, as a runaway
// fills it, it holds no less than the timestamps it keeps. Same figures
// with and without -race; the band allows for other tests' garbage.
func TestEventCounterHeapAtBound(t *testing.T) {
	perKey := uint64((PrincipalSubmissionsEvent + 1) * 24)
	for _, c := range []struct {
		keys     int
		lo, hi   float64
		reported float64
	}{
		{4096, 30, 36, 33},
		{10000, 74, 84, 79},
	} {
		before := heapAfterGC()
		r := fillExact(c.keys)
		held := heapAfterGC() - before
		runtime.KeepAlive(r)
		t.Logf("exact-size floor at %d keys: %.1f MiB (stated %v MiB; timestamps alone %.1f MiB)",
			c.keys, mib(held), c.reported, mib(perKey*uint64(c.keys)))
		if got := mib(held); got < c.lo || got > c.hi {
			t.Errorf("%d keys: %.1f MiB, want %v-%v MiB", c.keys, got, c.lo, c.hi)
		}
		r = nil
	}

	before := heapAfterGC()
	r := fillByAdd()
	held := heapAfterGC() - before
	runtime.KeepAlive(r)
	if len(r.m) != eventKeys {
		t.Fatalf("counter holds %d keys, want %d", len(r.m), eventKeys)
	}
	t.Logf("filled through add at %d keys: %.1f MiB", eventKeys, mib(held))
	if floor := perKey * eventKeys; held < floor {
		t.Errorf("filled through add: %.1f MiB, below the %.1f MiB of timestamps it keeps", mib(held), mib(floor))
	}
}
