package upgrade

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestManagerLifecycleCompletes drives the happy path:
// idle → Start → Tick → Tick → Complete → idle (shadow removed).
func TestManagerLifecycleCompletes(t *testing.T) {
	dir := t.TempDir()
	shadow := filepath.Join(dir, "upgrade-state.json")
	m := NewManager(shadow)

	// Idle has no shadow file.
	if _, err := os.Stat(shadow); !os.IsNotExist(err) {
		t.Fatalf("expected no shadow at idle, got err=%v", err)
	}

	// Drive a fixed clock so ETA is deterministic.
	t0 := time.Date(2026, 5, 7, 12, 0, 0, 0, time.UTC)
	clock := t0
	m.now = func() time.Time { return clock }

	if err := m.Start(BucketReingestSelective, 100); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := m.Snapshot().State; got != StateInProgress {
		t.Fatalf("want in_progress, got %q", got)
	}
	if _, err := os.Stat(shadow); err != nil {
		t.Fatalf("shadow should exist after Start: %v", err)
	}

	// 10 seconds in, 25 / 100 done — expect ~30s ETA.
	clock = t0.Add(10 * time.Second)
	if err := m.Tick(25); err != nil {
		t.Fatalf("Tick(25): %v", err)
	}
	snap := m.Snapshot()
	if snap.Done != 25 || snap.Total != 100 {
		t.Fatalf("Tick should set done/total: %+v", snap)
	}
	if snap.Progress < 0.24 || snap.Progress > 0.26 {
		t.Fatalf("Tick progress: want ~0.25, got %f", snap.Progress)
	}
	if snap.EtaSeconds < 28 || snap.EtaSeconds > 32 {
		t.Fatalf("Tick ETA: want ~30, got %d", snap.EtaSeconds)
	}

	if err := m.Complete(); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if got := m.Snapshot().State; got != StateIdle {
		t.Fatalf("want idle after Complete, got %q", got)
	}
	if _, err := os.Stat(shadow); !os.IsNotExist(err) {
		t.Fatalf("shadow must be removed after Complete, err=%v", err)
	}
}

// TestManagerFailRetainsShadow confirms a failed run keeps the shadow file
// (so the CLI banner keeps reminding) and records LastError.
func TestManagerFailRetainsShadow(t *testing.T) {
	dir := t.TempDir()
	shadow := filepath.Join(dir, "upgrade-state.json")
	m := NewManager(shadow)

	if err := m.Start(BucketReindexAuto, 50); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := m.Fail(errors.New("disk full")); err != nil {
		t.Fatalf("Fail: %v", err)
	}
	snap := m.Snapshot()
	if snap.State != StateFailed {
		t.Fatalf("want failed, got %q", snap.State)
	}
	if snap.LastError != "disk full" {
		t.Fatalf("want LastError=disk full, got %q", snap.LastError)
	}
	if snap.Bucket != BucketReindexAuto {
		t.Fatalf("Fail should retain bucket, got %q", snap.Bucket)
	}
	// Shadow persists.
	if _, err := os.Stat(shadow); err != nil {
		t.Fatalf("shadow should persist after Fail: %v", err)
	}
}

// TestManagerStartRejectsConcurrentRuns asserts a second Start while the
// first is in flight returns an error rather than corrupting the state.
func TestManagerStartRejectsConcurrentRuns(t *testing.T) {
	m := NewManager("")
	if err := m.Start(BucketReingestSelective, 10); err != nil {
		t.Fatalf("Start: %v", err)
	}
	err := m.Start(BucketReindexAuto, 20)
	if err == nil {
		t.Fatal("second Start should fail")
	}
}

// TestManagerTickRequiresInProgress: Tick on idle / failed returns
// ErrNotRunning.
func TestManagerTickRequiresInProgress(t *testing.T) {
	m := NewManager("")
	if err := m.Tick(1); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Tick on idle: want ErrNotRunning, got %v", err)
	}
	if err := m.Complete(); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Complete on idle: want ErrNotRunning, got %v", err)
	}
}

// TestComputeETAEdgeCases protects against divide-by-zero / negative ETA
// regressions in the linear extrapolation.
func TestComputeETAEdgeCases(t *testing.T) {
	now := time.Date(2026, 5, 7, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		done     int
		total    int
		started  time.Time
		wantZero bool
	}{
		{"no_progress", 0, 100, now.Add(-5 * time.Second), true},
		{"zero_total", 5, 0, now.Add(-5 * time.Second), true},
		{"complete", 100, 100, now.Add(-5 * time.Second), true},
		{"future_start", 5, 100, now.Add(time.Second), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eta := computeETA(tc.done, tc.total, tc.started, now)
			if tc.wantZero && eta != 0 {
				t.Fatalf("want 0, got %d", eta)
			}
		})
	}
}

// readShadowFile decodes the shadow file a Manager writes.
func readShadowFile(t *testing.T, path string) Status {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read shadow: %v", err)
	}
	var st Status
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatalf("decode shadow: %v", err)
	}
	return st
}

// TestShadowFileCarriesStatus: the shadow file a Manager writes decodes to
// the current status.
func TestShadowFileCarriesStatus(t *testing.T) {
	shadow := filepath.Join(t.TempDir(), "upgrade-state.json")
	m := NewManager(shadow)

	t0 := time.Date(2026, 5, 7, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return t0 }
	if err := m.Start(BucketReingestSelective, 120); err != nil {
		t.Fatalf("Start: %v", err)
	}
	m.now = func() time.Time { return t0.Add(10 * time.Second) }
	if err := m.Tick(47); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	got := readShadowFile(t, shadow)
	if got.State != StateInProgress || got.Bucket != BucketReingestSelective || got.Done != 47 || got.Total != 120 {
		t.Fatalf("shadow = %+v", got)
	}
}

func TestManager_KnowledgeShowsInAnyStateAndClears(t *testing.T) {
	m := NewManager("")
	if m.Snapshot().Knowledge != nil {
		t.Fatal("a new manager shows knowledge")
	}
	k := Knowledge{
		Links: KnowledgeLinks{Linked: 3, Queued: 1, Notes: []string{"no local language model"}},
		Merge: &KnowledgeMerge{Merged: 2, Pending: 4}, StaleEntities: 5,
	}
	if err := m.SetKnowledge(k); err != nil {
		t.Fatal(err)
	}
	got := m.Snapshot().Knowledge
	if got == nil || got.Links.Linked != 3 || got.Merge.Merged != 2 || got.StaleEntities != 5 {
		t.Fatalf("idle snapshot knowledge = %+v", got)
	}
	// The snapshot is a copy: changing it leaves the manager alone.
	got.Links.Linked = 99
	if m.Snapshot().Knowledge.Links.Linked != 3 {
		t.Error("snapshot shares the manager's state")
	}
	// Another run's status does not carry it; a re-derive's does.
	if err := m.StartTarget(BucketEmbeddingsMigrate, "m", 1); err != nil {
		t.Fatal(err)
	}
	if m.Snapshot().Knowledge != nil {
		t.Error("an embeddings migration shows the re-derive's knowledge")
	}
	if err := m.Complete(); err != nil {
		t.Fatal(err)
	}
	if err := m.SetKnowledge(Knowledge{}); err != nil {
		t.Fatal(err)
	}
	if m.Snapshot().Knowledge != nil {
		t.Error("an empty knowledge must clear it")
	}
}
