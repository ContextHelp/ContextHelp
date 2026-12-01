package storage

import (
	"context"
	"reflect"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/tagfilter"
)

// One request with a cache looks the visible labels up once per
// visibility, however many filters and store calls resolve against it;
// without a cache every call looks them up.
func TestResolveTagFilterLooksUpOncePerRequest(t *testing.T) {
	calls := 0
	lookup := func(context.Context) ([]string, error) {
		calls++
		return []string{"Design", "design", "ux"}, nil
	}
	f1, _ := tagfilter.Parse([]string{"design,UX"})
	f2, _ := tagfilter.Parse([]string{"+DESIGN"})
	ctx := WithTagSpellingCache(context.Background())
	for _, f := range []tagfilter.Filter{f1, f2, f1} {
		got, err := ResolveTagFilter(ctx, ObjectFilter{Tags: f}, "vis-a", lookup)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Tags.Tags[0].Spellings, []string{"Design", "design"}) {
			t.Errorf("spellings = %q", got.Tags.Tags[0].Spellings)
		}
	}
	if calls != 1 {
		t.Errorf("%d lookups for one visibility in one request, want 1", calls)
	}
	if _, err := ResolveTagFilter(ctx, ObjectFilter{Tags: f1}, "vis-b", lookup); err != nil || calls != 2 {
		t.Errorf("another visibility: %d lookups, %v; want 2", calls, err)
	}
	if n, _ := TagSpellingLookups(ctx, "x"); n != 2 {
		t.Errorf("TagSpellingLookups = %d, want 2", n)
	}
	if WithTagSpellingCache(ctx) != ctx {
		t.Error("a second WithTagSpellingCache must keep the request's cache")
	}
	plain := context.Background()
	_, _ = ResolveTagFilter(plain, ObjectFilter{Tags: f1}, "vis-a", lookup)
	_, _ = ResolveTagFilter(plain, ObjectFilter{Tags: f1}, "vis-a", lookup)
	if calls != 4 {
		t.Errorf("without a cache: %d lookups, want 4", calls)
	}
	if _, err := ResolveTagFilter(plain, ObjectFilter{}, "vis-a", lookup); err != nil || calls != 4 {
		t.Error("no tag filter must not look anything up")
	}
}

func TestTagVisibilityDiffers(t *testing.T) {
	a := TagVisibility(nil, ObjectFilter{ProfileID: "p1"})
	for _, b := range []string{
		TagVisibility(nil, ObjectFilter{ProfileID: "p2"}),
		TagVisibility(nil, ObjectFilter{ProfileID: "p1", Status: ObjectStatusAll}),
		TagVisibility(&Scope{SQL: "type = ?", Args: []any{"note"}}, ObjectFilter{ProfileID: "p1"}),
	} {
		if a == b {
			t.Errorf("visibility %q must differ from %q", b, a)
		}
	}
}
