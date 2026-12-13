package storagetest

import (
	"context"
	"sort"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// JobSourcePrefixConformance pins JobFilter.SourcePrefix: List keeps only
// jobs whose source starts with the prefix, literally (LIKE wildcards in
// the prefix match themselves), and the total counts the same set.
func JobSourcePrefixConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	jobs := drv.Jobs()
	now := fixtureTime()
	for id, source := range map[string]string{
		"jsp-https": "https://example.com/a",
		"jsp-http":  "http://example.com/b",
		"jsp-text":  "",
		"jsp-file":  "file:///tmp/c.txt",
		"jsp-mid":   "see http://example.com",
	} {
		if err := jobs.Create(ctx, &storage.Job{
			ID: id, Type: "ingest:text", Status: storage.JobPending, Payload: id, Pipeline: "text.short",
			Source: source, MaxRetries: 1, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}
	ids := func(prefix string) ([]string, int) {
		t.Helper()
		listed, total, err := jobs.List(ctx, storage.JobFilter{SourcePrefix: prefix})
		if err != nil {
			t.Fatalf("List %q: %v", prefix, err)
		}
		out := make([]string, 0, len(listed))
		for _, j := range listed {
			out = append(out, j.ID)
		}
		sort.Strings(out)
		return out, total
	}
	got, total := ids("http")
	if len(got) != 2 || got[0] != "jsp-http" || got[1] != "jsp-https" || total != 2 {
		t.Errorf("prefix http: got %v total %d, want [jsp-http jsp-https] total 2", got, total)
	}
	if got, total := ids("h_tp"); len(got) != 0 || total != 0 {
		t.Errorf("prefix h_tp: got %v total %d, want none (wildcard is literal)", got, total)
	}
	if got, total := ids(""); len(got) != 5 || total != 5 {
		t.Errorf("no prefix: got %v total %d, want all 5", got, total)
	}
}
