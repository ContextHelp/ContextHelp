package apistore

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/identity"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/materialize"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func addParent(t *testing.T, drv storage.StorageDriver, id string) {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	if err := drv.Objects().Create(context.Background(), &storage.KnowledgeObject{ID: id, Type: "note", TextContent: "post " + id, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
}

var jack = lateral.Candidate{
	URL: "https://x.com/jack", CandidateType: "x_profile", Strategy: "XStrategy",
	IdentityKey: "x/profile/jack", Preview: map[string]any{"username": "jack", "name": "Jack"},
}

func autoSink(c Client, after int) (*materialize.Sink, *bytes.Buffer) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	return materialize.NewSink(identity.NewResolver(Graph{C: c}), materialize.New(Store{C: c, PromoteAfter: after, Log: log})), &buf
}

func entityCount(t *testing.T, drv storage.StorageDriver) int {
	t.Helper()
	_, err := drv.Entities().GetByIdentityKey(context.Background(), "x/profile/jack")
	if err == nil {
		return 1
	}
	return 0
}

// Two different posts by the same author promote the candidate; the
// second add's own answer triggers it, and the log line names it.
func TestStore_TwoDistinctParentsAutoPromote(t *testing.T) {
	c, drv := instance(t)
	addParent(t, drv, "parent2")
	sink, buf := autoSink(c, 2)
	ctx := context.Background()
	if err := sink.Accept(ctx, lateral.CapturedEvent{ObjectID: "parent"}, jack); err != nil {
		t.Fatal(err)
	}
	if entityCount(t, drv) != 0 {
		t.Fatal("promoted after one discovery")
	}
	if err := sink.Accept(ctx, lateral.CapturedEvent{ObjectID: "parent2"}, jack); err != nil {
		t.Fatal(err)
	}
	if entityCount(t, drv) != 1 {
		t.Fatal("not promoted after two distinct parents")
	}
	if !strings.Contains(buf.String(), "lateral.candidate.auto_promoted") || !strings.Contains(buf.String(), "x/profile/jack") {
		t.Fatalf("log %q", buf)
	}
	// A third capture finds a known author: no new candidate, no error.
	addParent(t, drv, "parent3")
	if err := sink.Accept(ctx, lateral.CapturedEvent{ObjectID: "parent3"}, jack); err != nil {
		t.Fatal(err)
	}
}

// The same post captured twice is one parent, not two.
func TestStore_SameParentTwiceDoesNotPromote(t *testing.T) {
	c, drv := instance(t)
	sink, _ := autoSink(c, 2)
	for i := 0; i < 3; i++ {
		if err := sink.Accept(context.Background(), lateral.CapturedEvent{ObjectID: "parent"}, jack); err != nil {
			t.Fatal(err)
		}
	}
	if entityCount(t, drv) != 0 {
		t.Fatal("promoted from one parent")
	}
}

// The threshold is the caller's setting; zero turns the policy off.
func TestStore_ThresholdOverrideAndOff(t *testing.T) {
	for _, tc := range []struct {
		after int
		want  int
	}{{3, 0}, {1, 1}, {0, 0}} {
		c, drv := instance(t)
		addParent(t, drv, "parent2")
		sink, _ := autoSink(c, tc.after)
		for _, p := range []string{"parent", "parent2"} {
			if err := sink.Accept(context.Background(), lateral.CapturedEvent{ObjectID: p}, jack); err != nil {
				t.Fatal(err)
			}
		}
		if got := entityCount(t, drv); got != tc.want {
			t.Errorf("after=%d: entities %d, want %d", tc.after, got, tc.want)
		}
	}
}

// A promotion the instance refuses (slug held by an unrelated entity) is
// logged and does not fail the add, so the follow loop keeps going.
func TestStore_ClashDoesNotFailTheAdd(t *testing.T) {
	c, drv := instance(t)
	addParent(t, drv, "parent2")
	now := time.Now().Truncate(time.Second)
	if err := drv.Entities().Upsert(context.Background(), &storage.Entity{Slug: "x.profile.jack", Title: "other", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	sink, buf := autoSink(c, 2)
	for _, p := range []string{"parent", "parent2"} {
		if err := sink.Accept(context.Background(), lateral.CapturedEvent{ObjectID: p}, jack); err != nil {
			t.Fatalf("add failed on clash: %v", err)
		}
	}
	if !strings.Contains(buf.String(), "level=WARN") {
		t.Fatalf("clash not warned: %q", buf)
	}
	if entityCount(t, drv) != 0 {
		t.Fatal("clash promoted anyway")
	}
}

// An expired candidate is not promoted, with no error.
func TestStore_NonProbationaryIsLeftAlone(t *testing.T) {
	c, drv := instance(t)
	addParent(t, drv, "parent2")
	sink, buf := autoSink(c, 2)
	ctx := context.Background()
	if err := sink.Accept(ctx, lateral.CapturedEvent{ObjectID: "parent"}, jack); err != nil {
		t.Fatal(err)
	}
	cands, _, _ := drv.Objects().List(ctx, storage.ObjectFilter{Type: "lateral_candidate"})
	life := cands[0].Metadata["lifecycle"].(map[string]any)
	life["state"] = "expired"
	if err := drv.Objects().Update(ctx, cands[0]); err != nil {
		t.Fatal(err)
	}
	if err := sink.Accept(ctx, lateral.CapturedEvent{ObjectID: "parent2"}, jack); err != nil {
		t.Fatal(err)
	}
	if entityCount(t, drv) != 0 || buf.Len() != 0 {
		t.Fatalf("expired candidate acted on: entity=%d log=%q", entityCount(t, drv), buf)
	}
}

// An author that is already an entity (trusted/known) never reaches add:
// the resolver turns it into an edge, so nothing is promoted or counted.
func TestStore_KnownAuthorIsNotACandidate(t *testing.T) {
	c, drv := instance(t)
	now := time.Now().Truncate(time.Second)
	if err := drv.Entities().CreateWithIdentityKey(context.Background(), &storage.Entity{Slug: "x.profile.jack", Title: "jack", CreatedAt: now, UpdatedAt: now}, "x/profile/jack"); err != nil {
		t.Fatal(err)
	}
	sink, buf := autoSink(c, 1)
	if err := sink.Accept(context.Background(), lateral.CapturedEvent{ObjectID: "parent"}, jack); err != nil {
		t.Fatal(err)
	}
	cands, _, _ := drv.Objects().List(context.Background(), storage.ObjectFilter{Type: "lateral_candidate"})
	if len(cands) != 0 || buf.Len() != 0 {
		t.Fatalf("known author produced %d candidates, log %q", len(cands), buf)
	}
}
