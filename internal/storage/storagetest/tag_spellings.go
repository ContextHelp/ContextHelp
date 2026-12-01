package storagetest

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/tagfilter"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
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
// across its spellings: the spelling most objects carry shows, a tie
// going to the spelling of the earliest-created object (to the second;
// within one second, byte order), and the count is of distinct objects
// across the spellings; the prefix ignores case, non-ASCII included.
func TagSpellingCountsConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	seedSpellings(t, drv, "countword", [][]string{
		{"design"}, {"Design"}, {"Design"}, {"design"}, // tie: design's object created first
		{"UX"}, {"ux"}, {"ux"}, // ux most frequent
		{"Écriture"}, {"écriture"}, // tie: Écriture's object created first
		{"Design", "design"}, // older data: two spellings, counted once
	})
	// Within one second the creation order is no tie-break in either
	// driver: zeta (created first, a fraction of a second earlier) and
	// Zeta tie, and byte order shows Zeta.
	at := fixtureTime().Add(30 * time.Hour)
	for i, l := range []string{"zeta", "Zeta"} {
		obj := searchFixtureObject("countword-z"+string(rune('0'+i)), "note", "countword")
		obj.CreatedAt = at.Add(time.Duration(100+800*i) * time.Millisecond)
		obj.UpdatedAt = obj.CreatedAt
		obj.Tags = []storage.Tag{{Label: l}}
		if err := drv.Objects().Create(ctx, obj); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}
	all := []storage.TagCount{{Label: "design", Count: 5}, {Label: "ux", Count: 3}, {Label: "Zeta", Count: 2}, {Label: "Écriture", Count: 2}}
	cases := []struct {
		name string
		q    storage.TagQuery
		want []storage.TagCount
	}{
		{"all", storage.TagQuery{}, all},
		{"limit after merging", storage.TagQuery{Limit: 2}, all[:2]},
		{"prefix upper", storage.TagQuery{Prefix: "DES"}, all[:1]},
		{"prefix non-ASCII upper", storage.TagQuery{Prefix: "É"}, all[3:]},
		{"prefix non-ASCII lower", storage.TagQuery{Prefix: "écr"}, all[3:]},
		{"prefix, second precision tie", storage.TagQuery{Prefix: "z"}, all[2:3]},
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

// TagSpellingReinforceConformance pins that Reinforce, the merge a
// content-hash duplicate makes, adds no second spelling of a stored tag:
// the stored spelling, source and weight stay, a new tag is appended
// once.
func TagSpellingReinforceConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	obj := searchFixtureObject("reinforce-spell", "note", "reinforceword")
	obj.ContentHash = "sha256:reinforce-spell"
	obj.Tags = []storage.Tag{{Label: "Design", Weight: 1, Source: "user"}}
	if err := drv.Objects().Create(ctx, obj); err != nil {
		t.Fatalf("Create: %v", err)
	}
	id, err := drv.Objects().Reinforce(ctx, obj.ContentHash, &storage.KnowledgeObject{
		Tags: []storage.Tag{{Label: "design", Weight: 0.5, Source: "auto"}, {Label: "UX", Source: "auto"}, {Label: "ux", Source: "auto"}},
	})
	if err != nil || id != obj.ID {
		t.Fatalf("Reinforce = %q, %v; want %s", id, err, obj.ID)
	}
	got, err := drv.Objects().Get(ctx, obj.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	want := []storage.Tag{{Label: "Design", Weight: 1, Source: "user"}, {Label: "UX", Source: "auto"}}
	if !reflect.DeepEqual(got.Tags, want) {
		t.Errorf("tags after Reinforce = %+v, want %+v", got.Tags, want)
	}
}

// TagSpellingLimitsConformance pins the cost and reach of resolving a tag
// filter: spellings past every driver's bind-parameter limit still
// filter and rank; the spellings come only from what the query may see
// (another profile's labels play no part); and one request with a
// spelling cache looks them up once, however many store calls it makes.
func TagSpellingLimitsConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	// 70000 case spellings of one 17-letter word, more than SQLite's
	// 32766 and Postgres' 65535 bind parameters.
	const word = "abcdefghijklmnopq"
	many := make([]storage.Tag, 70000)
	for i := range many {
		b := []byte(word)
		for j := range b {
			if i>>j&1 == 1 {
				b[j] -= 'a' - 'A'
			}
		}
		many[i] = storage.Tag{Label: string(b)}
	}
	mk := func(id, profile string, tags []storage.Tag) {
		obj := searchFixtureObject(id, "note", "limitword")
		obj.ProfileID = profile
		obj.Tags = tags
		if err := drv.Objects().Create(ctx, obj); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}
	mk("lim-many", "p1", many)
	mk("lim-one", "p1", []storage.Tag{{Label: word}, {Label: "other"}})
	mk("lim-design", "p1", []storage.Tag{{Label: "design"}})
	mk("lim-design-p2", "p2", []storage.Tag{{Label: "DESIGN"}, {Label: "Design"}})

	for _, spec := range []string{word, "+" + strings.ToUpper(word), word + ",other"} {
		f, err := tagfilter.Parse([]string{spec})
		if err != nil {
			t.Fatal(err)
		}
		got, total, err := drv.Objects().List(ctx, storage.ObjectFilter{Tags: f, ProfileID: "p1"})
		if err != nil {
			t.Fatalf("List %q over 70000 spellings: %v", spec, err)
		}
		if total != 2 || len(got) != 2 {
			t.Errorf("List %q: %d objects (total %d), want 2", spec, len(got), total)
		}
		if _, err := drv.Objects().FTSSearch(ctx, "limitword", storage.ObjectFilter{Tags: f, ProfileID: "p1", Limit: 10}); err != nil {
			t.Fatalf("FTSSearch %q over 70000 spellings: %v", spec, err)
		}
	}

	rctx := storage.WithTagSpellingCache(ctx)
	f, _ := tagfilter.Parse([]string{"design,other"})
	filter := storage.ObjectFilter{Tags: f, ProfileID: "p1"}
	got, _, err := drv.Objects().List(rctx, filter)
	if err != nil || len(got) != 2 {
		t.Fatalf("List design,other in p1 = %d objects, %v; want 2", len(got), err)
	}
	if _, err := drv.Objects().FTSSearch(rctx, "limitword", storage.ObjectFilter{Tags: f, ProfileID: "p1", Limit: 10}); err != nil {
		t.Fatal(err)
	}
	f2, _ := tagfilter.Parse([]string{"+DESIGN"})
	if _, _, err := drv.Objects().List(rctx, storage.ObjectFilter{Tags: f2, ProfileID: "p1"}); err != nil {
		t.Fatal(err)
	}
	lookups, spellings := storage.TagSpellingLookups(rctx, "design")
	if lookups != 1 {
		t.Errorf("one request looked spellings up %d times, want 1", lookups)
	}
	if !reflect.DeepEqual(spellings, []string{"design"}) {
		t.Errorf("spellings of design seen from p1 = %q, want only p1's [design]", spellings)
	}
}

// TagJoinerConformance pins that an enabled joiner equals a space where
// tags are matched and counted: under both, --tagged machine_learning
// finds a tag a model stored as "machine learning" and an older
// "Machine-Learning", and the tag listing shows them as one; under
// hyphen, the underscore is an ordinary character. Nothing stored is
// rewritten.
func TagJoinerConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	id := seedSpellings(t, drv, "joinword", [][]string{
		{"machine learning"},    // a: as a model writes it
		{"Machine-Learning"},    // b: older, typed
		{"machine_learning"},    // c
		{"snake_case"},          // d
		{"star-list:dev-tools"}, // e: prefixed, stored as written
	})
	list := func(spec string) []string {
		f, err := tagfilter.Parse([]string{spec})
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := drv.Objects().List(ctx, storage.ObjectFilter{Tags: f})
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]string, 0, len(got))
		for _, o := range got {
			ids = append(ids, o.ID)
		}
		return ids
	}
	for _, c := range []struct {
		joiner, spec string
		want         []string
	}{
		{"both", "machine_learning", []string{id[2], id[1], id[0]}},
		{"both", "Machine-Learning", []string{id[2], id[1], id[0]}},
		{"both", "machine learning", []string{id[2], id[1], id[0]}},
		{"hyphen", "machine-learning", []string{id[1], id[0]}},
		{"hyphen", "machine_learning", []string{id[2]}},
		{"underscore", "machine_learning", []string{id[2], id[0]}},
		{"underscore", "snake case", []string{id[3]}},
		{"hyphen", "snake case", nil},
		{"both", "star list:dev tools", []string{id[4]}},
		{"hyphen", "Star-List:Dev-Tools", []string{id[4]}},
		{"underscore", "STAR-LIST:dev-tools", []string{id[4]}},
		{"underscore", "star_list:dev_tools", nil}, // the hyphen is not a joiner here
	} {
		j, _ := taglabel.ParseJoiners(c.joiner)
		prev := taglabel.SetJoiners(j)
		got := list(c.spec)
		taglabel.SetJoiners(prev)
		if !slices.Equal(got, c.want) {
			t.Errorf("joiner %s, --tagged %q = %v, want %v", c.joiner, c.spec, got, c.want)
		}
	}
	counts, err := drv.Objects().TagCounts(ctx, storage.TagQuery{Prefix: "machine-"})
	if err != nil {
		t.Fatal(err)
	}
	if len(counts) != 1 || counts[0].Count != 3 {
		t.Errorf("TagCounts(machine-) under both = %v, want one entry counting 3", counts)
	}
	got, err := drv.Objects().Get(ctx, id[1])
	if err != nil || got.Tags[0].Label != "Machine-Learning" {
		t.Errorf("stored tag rewritten: %+v, %v", got, err)
	}
	counts, err = drv.Objects().TagCounts(ctx, storage.TagQuery{Prefix: "star list:"})
	if err != nil || len(counts) != 1 || counts[0].Label != "star-list:dev-tools" || counts[0].Count != 1 {
		t.Errorf("TagCounts(star list:) = %v, %v; want star-list:dev-tools once", counts, err)
	}
}
