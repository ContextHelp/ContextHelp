package servicetest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// found is the ids a hybrid find returns, sorted.
func (f *HybridFixture) found(ctx context.Context, t *testing.T, query string) []string {
	t.Helper()
	res, err := f.Svc.Find(ctx, service.FindRequest{Query: query, Limit: 50}, f.Sem)
	if err != nil {
		t.Fatalf("find %q: %v", query, err)
	}
	ids := make([]string, len(res.Objects))
	for i, o := range res.Objects {
		ids[i] = o.ID
	}
	slices.Sort(ids)
	return ids
}

// notCodes are words with a digit that name no record: ordinals, decimals,
// ratios, quantities, quarters, dates and amounts.
var notCodes = []string{
	"2nd", "21st", "100th", "3.5", "24/7", "2-bedroom", "5G", "Q3", "1990s",
	"100km", "50k", "2026-03-01", "$1,200", "1850€", "COVID-19", "IL-6",
}

// codes are words that name a record.
var codes = []string{"INV-2024-00123", "QX-7731-A", "E4021", "4.2(b)", "v2.14.3", "AB12CD34", "INV/2024/00777"}

// The documented limits of the code reading: the most objects that may hold
// a code, and the most codes looked up.
const (
	codeHolders = 10
	codeReads   = 5
)

// RunKeywordMatches asserts, on drv (a fresh database), what full text adds
// beside a vector leg: a code the question names when few objects hold it,
// and nothing for a number that only looks like one.
func RunKeywordMatches(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	f := NewHybridFixture(t, drv, true)
	// "vec" alone has a vector: everything else is found by full text.
	f.Seed(t, "vec", "note", "", "Tenants may keep two cats.", QueryVector)
	for i, w := range notCodes {
		f.Seed(t, fmt.Sprintf("noise-%02d", i), "note", "", "The "+w+" floor printer is broken.", nil)
	}
	for i, code := range codes {
		f.Seed(t, fmt.Sprintf("code-%d", i), "note", "", "Record "+code+" was closed.", nil)
	}
	f.Seed(t, "rare-1", "note", "", "Ticket SUP-4411 was opened.", nil)
	f.Seed(t, "rare-2", "note", "", "Ticket SUP-4411 was closed.", nil)
	for i := range 30 {
		f.Seed(t, fmt.Sprintf("common-%02d", i), "note", "", fmt.Sprintf("Stock line %d of form ISO-9001.", i), nil)
	}

	for i := range codeHolders + 1 {
		if i < codeHolders {
			f.Seed(t, fmt.Sprintf("ten-%02d", i), "note", "", "Form REF-5510 was filed.", nil)
		}
		f.Seed(t, fmt.Sprintf("eleven-%02d", i), "note", "", "Form REF-5511 was filed.", nil)
	}

	t.Run("a number that is no code adds nothing", func(t *testing.T) {
		for _, w := range notCodes {
			q := "When is the " + w + " rent installment due?"
			if got := f.found(ctx, t, q); !slices.Equal(got, []string{"vec"}) {
				t.Errorf("%q found %v, want the vector hit alone", q, got)
			}
		}
	})
	t.Run("a code is found", func(t *testing.T) {
		for i, code := range codes {
			q := "Who is handling " + code + " right now?"
			want := []string{fmt.Sprintf("code-%d", i), "vec"}
			if got := f.found(ctx, t, q); !slices.Equal(got, want) {
				t.Errorf("%q found %v, want %v", q, got, want)
			}
		}
		for _, q := range []string{"Who is handling SUP-4411 right now?", "What is SUP-4411's status now?"} {
			if got := f.found(ctx, t, q); !slices.Equal(got, []string{"rare-1", "rare-2", "vec"}) {
				t.Errorf("%q, a code two objects hold: found %v", q, got)
			}
		}
	})
	t.Run("a code counts up to its most holders", func(t *testing.T) {
		if got := f.found(ctx, t, "Who is handling REF-5510 right now?"); len(got) != codeHolders+1 {
			t.Errorf("held by %d: found %v, want them and the vector hit", codeHolders, got)
		}
		if got := f.found(ctx, t, "Who is handling REF-5511 right now?"); !slices.Equal(got, []string{"vec"}) {
			t.Errorf("held by %d: found %v, want the vector hit alone", codeHolders+1, got)
		}
	})
	t.Run("only the first codes are looked up", func(t *testing.T) {
		got := f.found(ctx, t, "Who is handling "+strings.Join(codes[:codeReads+1], " and ")+" right now?")
		if want := []string{"code-0", "code-1", "code-2", "code-3", "code-4", "vec"}; !slices.Equal(got, want) {
			t.Errorf("found %v, want %v", got, want)
		}
	})
	t.Run("a code many objects hold adds nothing", func(t *testing.T) {
		if got := f.found(ctx, t, "Who is handling ISO-9001 right now?"); !slices.Equal(got, []string{"vec"}) {
			t.Errorf("found %v, want the vector hit alone", got)
		}
	})
}

// RunKeywordMatchesRestricted asserts, on drv (a fresh database), that the
// partial keyword matches of a restricted viewer's search return, count and
// trace only what it may see, and that what it may not see changes nothing
// of what it gets.
func RunKeywordMatchesRestricted(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	f := NewHybridFixture(t, drv, true)
	f.Seed(t, "seen-vec", "note", "", "Tenants may keep two cats.", QueryVector)
	f.Seed(t, "hidden-vec", "contact", "", "Cats again.", QueryVector)
	f.Seed(t, "seen-code", "note", "", "Ticket SUP-7001 was closed.", nil)
	f.Seed(t, "hidden-code", "contact", "", "Ticket SUP-7001 was closed.", nil)
	// Held by one object the viewer sees and many it does not.
	f.Seed(t, "seen-shared", "note", "", "Ticket SUP-7002 was closed.", nil)
	for i := range 30 {
		f.Seed(t, fmt.Sprintf("hidden-shared-%02d", i), "contact", "", "Ticket SUP-7002 was closed.", nil)
	}

	v, err := sharing.Compile(sharing.Input{PrincipalID: "prn", Grants: []sharing.Grant{{
		ID: "g", Audience: "p",
		Policy: sharing.Policy{Name: "p", Data: "type==note", Fields: map[string][]string{"*": {"content"}}},
	}}})
	if err != nil {
		t.Fatalf("compile viewer: %v", err)
	}
	restricted := sharing.WithViewer(context.Background(), v)

	for q, want := range map[string][]string{
		"Who is handling SUP-7001 right now?": {"seen-code", "seen-vec"},
		"Who is handling SUP-7002 right now?": {"seen-shared", "seen-vec"},
	} {
		res, err := f.Svc.Find(restricted, service.FindRequest{Query: q, Limit: 50, Trace: true}, f.Sem)
		if err != nil {
			t.Fatalf("find %q: %v", q, err)
		}
		var returned, traced []string
		for _, o := range res.Objects {
			returned = append(returned, o.ID)
		}
		for _, c := range res.Trace.Candidates {
			traced = append(traced, c.ID)
		}
		slices.Sort(returned)
		slices.Sort(traced)
		if !slices.Equal(returned, want) || !slices.Equal(traced, want) {
			t.Errorf("%q: returned %v, traced %v, want %v", q, returned, traced, want)
		}
		n := res.Trace.Counts
		if res.Total != len(want) || res.Diagnostics.CandidateCount != len(want) || n.Candidates != len(want) ||
			n.FTSHits != 1 || n.VectorHits != 1 {
			t.Errorf("%q: total %d, candidates %d, trace counts %+v, want %d candidates, one per leg",
				q, res.Total, res.Diagnostics.CandidateCount, n, len(want))
		}
		for _, o := range res.Objects {
			if strings.HasPrefix(o.ID, "hidden") {
				t.Errorf("%q returned %s to a viewer who may not see it", q, o.ID)
			}
		}
	}
}
