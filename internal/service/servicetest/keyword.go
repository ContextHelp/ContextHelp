package servicetest

import (
	"context"
	"fmt"
	"slices"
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
	for i, code := range []string{"INV-2024-00123", "QX-7731-A", "E4021", "4.2(b)", "v2.14.3", "AB12CD34"} {
		f.Seed(t, fmt.Sprintf("code-%d", i), "note", "", "Record "+code+" was closed.", nil)
	}
	f.Seed(t, "rare-1", "note", "", "Ticket SUP-4411 was opened.", nil)
	f.Seed(t, "rare-2", "note", "", "Ticket SUP-4411 was closed.", nil)
	for i := range 30 {
		f.Seed(t, fmt.Sprintf("common-%02d", i), "note", "", fmt.Sprintf("Stock line %d of form ISO-9001.", i), nil)
	}

	t.Run("a number that is no code adds nothing", func(t *testing.T) {
		for _, w := range notCodes {
			q := "When is the " + w + " rent instalment due?"
			if got := f.found(ctx, t, q); !slices.Equal(got, []string{"vec"}) {
				t.Errorf("%q found %v, want the vector hit alone", q, got)
			}
		}
	})
	t.Run("a code is found", func(t *testing.T) {
		for i, code := range []string{"INV-2024-00123", "QX-7731-A", "E4021", "4.2(b)", "v2.14.3", "AB12CD34"} {
			q := "Who is handling " + code + " right now?"
			want := []string{fmt.Sprintf("code-%d", i), "vec"}
			if got := f.found(ctx, t, q); !slices.Equal(got, want) {
				t.Errorf("%q found %v, want %v", q, got, want)
			}
		}
		if got := f.found(ctx, t, "Who is handling SUP-4411 right now?"); !slices.Equal(got, []string{"rare-1", "rare-2", "vec"}) {
			t.Errorf("a code two objects hold: found %v", got)
		}
	})
	t.Run("a code many objects hold adds nothing", func(t *testing.T) {
		if got := f.found(ctx, t, "Who is handling ISO-9001 right now?"); !slices.Equal(got, []string{"vec"}) {
			t.Errorf("found %v, want the vector hit alone", got)
		}
	})
}
