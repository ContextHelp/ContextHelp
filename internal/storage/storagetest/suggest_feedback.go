package storagetest

import (
	"context"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// SuggestFeedbackConformance pins the suggestion feedback counters:
// decisions add up per (principal, kind, key); principals and kinds
// never share counters; an empty principal is the owner; keys without
// decisions are absent from Tallies; revoking a principal deletes its
// rows and no one else's.
func SuggestFeedbackConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	p, ok := drv.(storage.SuggestFeedbackProvider)
	if !ok {
		t.Fatalf("driver %T has no SuggestFeedback()", drv)
	}
	fs := p.SuggestFeedback()
	ctx := context.Background()
	at := fixtureTime()

	record := func(principal, kind, key string, accepted bool) {
		t.Helper()
		if err := fs.Record(ctx, storage.SuggestDecision{
			Principal: principal, Kind: kind, Key: key, Accepted: accepted, At: at,
		}); err != nil {
			t.Fatalf("record %s/%s/%s: %v", principal, kind, key, err)
		}
		at = at.Add(time.Second)
	}

	t.Run("empty keys", func(t *testing.T) {
		got, err := fs.Tallies(ctx, "p1", "tag", nil)
		if err != nil {
			t.Fatalf("tallies: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("tallies of no keys = %v, want empty", got)
		}
	})

	t.Run("decisions add up per principal, kind and key", func(t *testing.T) {
		record("p1", "tag", "go", true)
		record("p1", "tag", "go", true)
		record("p1", "tag", "go", false)
		record("p1", "tag", "rust", false)
		record("p2", "tag", "go", false)
		record("p1", "mention", "go", false)

		got, err := fs.Tallies(ctx, "p1", "tag", []string{"go", "rust", "zig"})
		if err != nil {
			t.Fatalf("tallies: %v", err)
		}
		want := map[string]storage.SuggestTally{
			"go":   {Accepted: 2, Dismissed: 1},
			"rust": {Dismissed: 1},
		}
		if len(got) != len(want) || got["go"] != want["go"] || got["rust"] != want["rust"] {
			t.Fatalf("p1 tag tallies = %v, want %v", got, want)
		}

		other, err := fs.Tallies(ctx, "p2", "tag", []string{"go"})
		if err != nil {
			t.Fatalf("tallies: %v", err)
		}
		if other["go"] != (storage.SuggestTally{Dismissed: 1}) || len(other) != 1 {
			t.Fatalf("p2 tag tallies = %v, want go dismissed once", other)
		}

		mention, err := fs.Tallies(ctx, "p1", "mention", []string{"go"})
		if err != nil {
			t.Fatalf("tallies: %v", err)
		}
		if mention["go"] != (storage.SuggestTally{Dismissed: 1}) || len(mention) != 1 {
			t.Fatalf("p1 mention tallies = %v, want go dismissed once", mention)
		}
	})

	t.Run("empty principal is the owner", func(t *testing.T) {
		record("", "tag", "owned", true)
		got, err := fs.Tallies(ctx, storage.PrincipalOrOwner(""), "tag", []string{"owned"})
		if err != nil {
			t.Fatalf("tallies: %v", err)
		}
		if got["owned"] != (storage.SuggestTally{Accepted: 1}) {
			t.Fatalf("owner tallies = %v, want owned accepted once", got)
		}
		viaEmpty, err := fs.Tallies(ctx, "", "tag", []string{"owned"})
		if err != nil {
			t.Fatalf("tallies: %v", err)
		}
		if viaEmpty["owned"] != (storage.SuggestTally{Accepted: 1}) {
			t.Fatalf("tallies for empty principal = %v, want the owner's", viaEmpty)
		}
	})

	t.Run("revoking a principal deletes its feedback", func(t *testing.T) {
		st := drv.Auth()
		if st == nil {
			t.Fatal("Auth() returned nil")
		}
		gone := newPrincipal(t, st, "prn_conf_fb_gone", at)
		kept := newPrincipal(t, st, "prn_conf_fb_kept", at)
		record(gone.ID, "tag", "secret-interest", false)
		record(gone.ID, "mention", "@person.jane-doe", true)
		record(kept.ID, "tag", "secret-interest", true)
		record("", "tag", "secret-interest", true)

		if err := st.Principals().Revoke(ctx, gone.ID, at); err != nil {
			t.Fatalf("revoke: %v", err)
		}
		for kind, key := range map[string]string{"tag": "secret-interest", "mention": "@person.jane-doe"} {
			got, err := fs.Tallies(ctx, gone.ID, kind, []string{key})
			if err != nil {
				t.Fatalf("tallies: %v", err)
			}
			if len(got) != 0 {
				t.Fatalf("revoked principal's %s feedback = %v, want none", kind, got)
			}
		}
		for _, who := range []string{kept.ID, ""} {
			got, err := fs.Tallies(ctx, who, "tag", []string{"secret-interest"})
			if err != nil {
				t.Fatalf("tallies: %v", err)
			}
			if got["secret-interest"] != (storage.SuggestTally{Accepted: 1}) {
				t.Fatalf("%q feedback = %v, want kept", who, got)
			}
		}
	})
}
