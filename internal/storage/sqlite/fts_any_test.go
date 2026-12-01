package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestFTSSearchAnyMatchesAnyToken(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for id, text := range map[string]string{
		"o1": "The Eiffel Tower was completed in 1889.",
		"o2": "La tour Eiffel a été terminée en 1889.",
		"o3": "The Louvre holds the Mona Lisa.",
	} {
		if err := d.Objects().Create(ctx, &storage.KnowledgeObject{ID: id, Type: "text", RawContent: text, TextContent: text, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(q string, any bool) map[string]bool {
		hits, err := d.Objects().FTSSearch(ctx, q, storage.ObjectFilter{Limit: 10, FTSAny: any})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, h := range hits {
			out[h.ID] = true
		}
		return out
	}
	if got := ids("Eiffel terminée", false); len(got) != 1 || !got["o2"] {
		t.Fatalf("AND of Eiffel and terminée = %v, want only o2", got)
	}
	if got := ids("Louvre terminée", false); len(got) != 0 {
		t.Fatalf("AND of Louvre and terminée = %v, want none", got)
	}
	got := ids("Louvre terminée", true)
	if len(got) != 2 || !got["o2"] || !got["o3"] {
		t.Fatalf("OR of Louvre and terminée = %v, want o2 and o3", got)
	}
}
