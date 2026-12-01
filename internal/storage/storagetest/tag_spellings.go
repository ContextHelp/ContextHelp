package storagetest

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/tagfilter"
)

// seedSpellings creates one active note per row, an hour apart in row
// order, carrying the row's tags as typed.
func seedSpellings(t *testing.T, drv storage.StorageDriver, word string, rows [][]string) []string {
	t.Helper()
	ids := make([]string, len(rows))
	for i, tags := range rows {
		ids[i] = word + "-" + string(rune('a'+i))
		obj := searchFixtureObject(ids[i], "note", word)
		obj.CreatedAt = fixtureTime().Add(time.Duration(i) * time.Hour)
		obj.UpdatedAt = obj.CreatedAt
		for _, l := range tags {
			obj.Tags = append(obj.Tags, storage.Tag{Label: l})
		}
		if err := drv.Objects().Create(context.Background(), obj); err != nil {
			t.Fatalf("Create %s: %v", ids[i], err)
		}
	}
	return ids
}

// TagSpellingFilterConformance pins that tag selection ignores case in
// List and FTSSearch: a tag selects every stored spelling of it, an
// object carrying two spellings of one tag counts it once when results
// rank by tags matched, and a tag stored under no spelling selects
// nothing. Expectations are written out, not derived from the matcher.
func TagSpellingFilterConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	id := seedSpellings(t, drv, "spellword", [][]string{
		{"Design"},           // a
		{"design", "ux"},     // b
		{"DESIGN"},           // c
		{"design"},           // d
		{"Écriture"},         // e
		{"écriture", "UX"},   // f
		{"Design", "design"}, // g: two spellings of one tag
	})
	cases := []struct {
		tags string
		want []string // List order: tags matched, then newest first
	}{
		{"design", []string{id[6], id[3], id[2], id[1], id[0]}},
		{"DESIGN", []string{id[6], id[3], id[2], id[1], id[0]}},
		{"écriture", []string{id[5], id[4]}},
		{"ÉCRITURE", []string{id[5], id[4]}},
		{"+Design,+UX", []string{id[1]}},
		{"+écriture,+ux", []string{id[5]}},
		{"design,ux", []string{id[1], id[6], id[5], id[3], id[2], id[0]}},
		{"+design,nope", []string{id[6], id[3], id[2], id[1], id[0]}},
		{"nope", nil},
		{"+design,+nope", nil},
	}
	for _, tc := range cases {
		t.Run(tc.tags, func(t *testing.T) {
			f, err := tagfilter.Parse([]string{tc.tags})
			if err != nil {
				t.Fatal(err)
			}
			filter := storage.ObjectFilter{Tags: f}
			if len(tc.want) == 0 {
				listed, total, err := drv.Objects().List(ctx, filter)
				if err != nil || total != 0 || len(listed) != 0 {
					t.Fatalf("List = %d objects, total %d, err %v; want none", len(listed), total, err)
				}
			} else {
				assertListPages(t, drv.Objects(), filter, tc.want)
			}
			fts := filter
			fts.Limit = 50
			hits, err := drv.Objects().FTSSearch(ctx, "spellword", fts)
			if err != nil {
				t.Fatalf("FTSSearch: %v", err)
			}
			got := make([]string, len(hits))
			for i, h := range hits {
				got[i] = h.ID
			}
			if !sameSet(got, tc.want) {
				t.Errorf("FTSSearch = %v, want the members of %v", got, tc.want)
			}
		})
	}
}

// TagSpellingCountsConformance pins that TagCounts lists a tag once
// across its spellings: the most frequent spelling shows, a tie going to
// the spelling stored first, with the spellings' counts summed; the
// prefix ignores case, non-ASCII included.
func TagSpellingCountsConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	seedSpellings(t, drv, "countword", [][]string{
		{"design"}, {"Design"}, {"Design"}, {"design"}, // tie: design stored first
		{"UX"}, {"ux"}, {"ux"}, // ux most frequent
		{"Écriture"}, {"écriture"}, // tie: Écriture stored first
	})
	all := []storage.TagCount{{Label: "design", Count: 4}, {Label: "ux", Count: 3}, {Label: "Écriture", Count: 2}}
	cases := []struct {
		name string
		q    storage.TagQuery
		want []storage.TagCount
	}{
		{"all", storage.TagQuery{}, all},
		{"limit after merging", storage.TagQuery{Limit: 2}, all[:2]},
		{"prefix upper", storage.TagQuery{Prefix: "DES"}, all[:1]},
		{"prefix non-ASCII upper", storage.TagQuery{Prefix: "É"}, all[2:]},
		{"prefix non-ASCII lower", storage.TagQuery{Prefix: "écr"}, all[2:]},
	}
	for _, c := range cases {
		got, err := drv.Objects().TagCounts(ctx, c.q)
		if err != nil {
			t.Fatalf("%s: TagCounts: %v", c.name, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: TagCounts(%+v) = %v, want %v", c.name, c.q, got, c.want)
		}
	}
}
