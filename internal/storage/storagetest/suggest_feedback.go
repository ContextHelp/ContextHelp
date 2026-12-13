package storagetest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// SuggestFeedbackConformance pins the suggestion feedback counters:
// decisions add up per (principal, kind, key); principals and kinds
// never share counters; an empty principal is the owner; keys without
// decisions are absent from Tallies; keys are data, never SQL; revoking
// a principal deletes its rows and no one else's.
func SuggestFeedbackConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	p, ok := drv.(storage.SuggestFeedbackProvider)
	if !ok {
		t.Fatalf("driver %T has no SuggestFeedback()", drv)
	}
	f := &feedbackFixture{fs: p.SuggestFeedback(), at: fixtureTime()}

	t.Run("empty keys", func(t *testing.T) {
		if got := f.tallies(t, "p1", "tag", nil); len(got) != 0 {
			t.Fatalf("tallies of no keys = %v, want empty", got)
		}
	})
	t.Run("decisions add up per principal, kind and key", f.addUp)
	t.Run("empty principal is the owner", f.ownerDefault)
	t.Run("keys are data", f.hostileKeys)
	t.Run("revoking a principal deletes its feedback", func(t *testing.T) {
		f.revoke(t, drv)
	})
}

type feedbackFixture struct {
	fs storage.SuggestFeedbackStore
	at time.Time
}

func (f *feedbackFixture) record(t *testing.T, principal, kind, key string, accepted bool) {
	t.Helper()
	if err := f.fs.Record(context.Background(), storage.SuggestDecision{
		Principal: principal, Kind: kind, Key: key, Accepted: accepted, At: f.at,
	}); err != nil {
		t.Fatalf("record %s/%s/%s: %v", principal, kind, key, err)
	}
	f.at = f.at.Add(time.Second)
}

func (f *feedbackFixture) tallies(t *testing.T, principal, kind string, keys []string) map[string]storage.SuggestTally {
	t.Helper()
	got, err := f.fs.Tallies(context.Background(), principal, kind, keys)
	if err != nil {
		t.Fatalf("tallies %s/%s: %v", principal, kind, err)
	}
	return got
}

// expectOnly fails unless got holds exactly key with tally want.
func expectOnly(t *testing.T, what string, got map[string]storage.SuggestTally, key string, want storage.SuggestTally) {
	t.Helper()
	if len(got) != 1 || got[key] != want {
		t.Fatalf("%s = %v, want only %q %+v", what, got, key, want)
	}
}

func (f *feedbackFixture) addUp(t *testing.T) {
	f.record(t, "p1", "tag", "go", true)
	f.record(t, "p1", "tag", "go", true)
	f.record(t, "p1", "tag", "go", false)
	f.record(t, "p1", "tag", "rust", false)
	f.record(t, "p2", "tag", "go", false)
	f.record(t, "p1", "mention", "go", false)

	got := f.tallies(t, "p1", "tag", []string{"go", "rust", "zig"})
	want := map[string]storage.SuggestTally{
		"go":   {Accepted: 2, Dismissed: 1},
		"rust": {Dismissed: 1},
	}
	if len(got) != len(want) || got["go"] != want["go"] || got["rust"] != want["rust"] {
		t.Fatalf("p1 tag tallies = %v, want %v", got, want)
	}
	expectOnly(t, "p2 tag tallies", f.tallies(t, "p2", "tag", []string{"go"}), "go", storage.SuggestTally{Dismissed: 1})
	expectOnly(t, "p1 mention tallies", f.tallies(t, "p1", "mention", []string{"go"}), "go", storage.SuggestTally{Dismissed: 1})
}

func (f *feedbackFixture) ownerDefault(t *testing.T) {
	f.record(t, "", "tag", "owned", true)
	once := storage.SuggestTally{Accepted: 1}
	expectOnly(t, "owner tallies", f.tallies(t, storage.PrincipalOrOwner(""), "tag", []string{"owned"}), "owned", once)
	expectOnly(t, "tallies for empty principal", f.tallies(t, "", "tag", []string{"owned"}), "owned", once)
}

// hostileKeys pins that keys are bound as values: SQL and JSON
// metacharacters match only themselves, and a key list longer than
// the classic 999-parameter limit still reads.
func (f *feedbackFixture) hostileKeys(t *testing.T) {
	hostile := []string{
		`x') OR 1=1 --`,
		`"]); DROP TABLE suggest_feedback; --`,
		`a,b`,
		`["go"]`,
		`%`,
		"unicode é ✓",
	}
	for _, k := range hostile {
		f.record(t, "p_hostile", "tag", k, true)
	}
	f.record(t, "p_hostile", "tag", "plain", false)

	for _, k := range hostile {
		expectOnly(t, fmt.Sprintf("tallies of %q", k), f.tallies(t, "p_hostile", "tag", []string{k}), k, storage.SuggestTally{Accepted: 1})
	}
	if got := f.tallies(t, "p_hostile", "tag", []string{`' OR '1'='1`, `%`}); len(got) != 1 {
		t.Fatalf("injection probe tallies = %v, want only the literal %%", got)
	}

	many := make([]string, 0, 1200)
	for i := range 1199 {
		many = append(many, fmt.Sprintf("absent-%d", i))
	}
	many = append(many, "plain")
	expectOnly(t, "tallies of 1200 keys", f.tallies(t, "p_hostile", "tag", many), "plain", storage.SuggestTally{Dismissed: 1})
}

func (f *feedbackFixture) revoke(t *testing.T, drv storage.StorageDriver) {
	st := drv.Auth()
	if st == nil {
		t.Fatal("Auth() returned nil")
	}
	gone := newPrincipal(t, st, "prn_conf_fb_gone", f.at)
	kept := newPrincipal(t, st, "prn_conf_fb_kept", f.at)
	f.record(t, gone.ID, "tag", "secret-interest", false)
	f.record(t, gone.ID, "mention", "@person.jane-doe", true)
	f.record(t, kept.ID, "tag", "secret-interest", true)
	f.record(t, "", "tag", "secret-interest", true)

	if err := st.Principals().Revoke(context.Background(), gone.ID, f.at); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	for kind, key := range map[string]string{"tag": "secret-interest", "mention": "@person.jane-doe"} {
		if got := f.tallies(t, gone.ID, kind, []string{key}); len(got) != 0 {
			t.Fatalf("revoked principal's %s feedback = %v, want none", kind, got)
		}
	}
	for _, who := range []string{kept.ID, ""} {
		expectOnly(t, fmt.Sprintf("%q feedback", who), f.tallies(t, who, "tag", []string{"secret-interest"}), "secret-interest", storage.SuggestTally{Accepted: 1})
	}
}
