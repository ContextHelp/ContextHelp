package storage

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/ideacrafterslabs/ctxt/internal/tagfilter"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// Tag labels keep the case a user typed, so one tag may be stored under
// several spellings (Design on one object, design on another). Drivers
// match labels exactly in SQL; these helpers, shared by every driver,
// turn a case-insensitive request (taglabel.MatchKey) into the exact stored
// spellings and fold per-spelling counts into one row per tag.

// TagLabelLookup lists the distinct tag labels stored on the objects one
// query may see (its scope, profile and status), each once.
type TagLabelLookup func(ctx context.Context) ([]string, error)

// TagVisibility names what a query over filter under scope may see, for
// tag spelling lookups: the scope's predicate and arguments, the status
// and the profile. Two queries with the same visibility see the same
// labels.
func TagVisibility(scope *Scope, filter ObjectFilter) string {
	st, ok := filter.StatusScope()
	if !ok {
		st = "*"
	}
	sc := ""
	if scope != nil {
		sc = fmt.Sprintf("%s %v", scope.SQL, scope.Args)
	}
	return sc + "\x00" + st + "\x00" + filter.ProfileID
}

// tagSpellingCache holds, per visibility, every stored label grouped by
// taglabel.MatchKey, for one request.
type tagSpellingCache struct {
	mu      sync.Mutex
	byVis   map[string]map[string][]string
	lookups int
}

type tagSpellingCacheKey struct{}

// WithTagSpellingCache returns ctx carrying a cache of tag spellings, so a
// request whose tag filter reaches several store calls (List, FTS and
// vector search for one find) looks the spellings up once. ctx is
// returned as is when it already carries one.
func WithTagSpellingCache(ctx context.Context) context.Context {
	if _, ok := ctx.Value(tagSpellingCacheKey{}).(*tagSpellingCache); ok {
		return ctx
	}
	return context.WithValue(ctx, tagSpellingCacheKey{}, &tagSpellingCache{byVis: map[string]map[string][]string{}})
}

// TagSpellingLookups is how many label lookups ran under ctx's cache, and
// the spellings it holds for key under any visibility, for tests and
// diagnostics. Zero and nil without a cache.
func TagSpellingLookups(ctx context.Context, key string) (int, []string) {
	c, ok := ctx.Value(tagSpellingCacheKey{}).(*tagSpellingCache)
	if !ok {
		return 0, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, byKey := range c.byVis {
		out = append(out, byKey[taglabel.MatchKey(key)]...)
	}
	return c.lookups, out
}

// ResolveTagFilter is filter with each requested tag resolved to the
// stored labels equal to it under taglabel.MatchKey (tagfilter.Filter's
// Spellings), looked up with lookup under visibility: once per request
// when ctx carries WithTagSpellingCache, else once per call. It runs only
// when filter selects by tag. A tag no visible label matches selects
// nothing.
func ResolveTagFilter(ctx context.Context, filter ObjectFilter, visibility string, lookup TagLabelLookup) (ObjectFilter, error) {
	if filter.Tags.IsZero() {
		return filter, nil
	}
	byKey, err := tagSpellings(ctx, visibility, lookup)
	if err != nil {
		return filter, fmt.Errorf("resolve tag spellings: %w", err)
	}
	filter.Tags = filter.Tags.ResolveKeys(byKey)
	return filter, nil
}

func tagSpellings(ctx context.Context, visibility string, lookup TagLabelLookup) (map[string][]string, error) {
	c, cached := ctx.Value(tagSpellingCacheKey{}).(*tagSpellingCache)
	if cached {
		c.mu.Lock()
		defer c.mu.Unlock()
		if byKey, ok := c.byVis[visibility]; ok {
			return byKey, nil
		}
	}
	labels, err := lookup(ctx)
	if err != nil {
		return nil, err
	}
	byKey := tagfilter.GroupByKey(labels)
	if cached {
		c.byVis[visibility] = byKey
		c.lookups++
	}
	return byKey, nil
}

// TagDistinctCounter counts, for labels grouped as groups (label ->
// group index), the distinct visible active objects carrying any label of
// each group, in one query.
type TagDistinctCounter func(ctx context.Context, groups map[string]int) (map[int]int, error)

// FoldTagCounts folds per-spelling counts into one row per tag (labels
// equal under taglabel.MatchKey), then applies q. rows must come in the order
// of each spelling's earliest-created object. A tag stored under one
// spelling keeps its count; a tag under several is counted once per
// object across them by distinct (one query for every such tag). A row
// shows the spelling most objects carry, a tie going to the spelling of
// the earliest-created object. The prefix matches the start of the key;
// rows order by count descending, then label in byte order.
func FoldTagCounts(ctx context.Context, rows []TagCount, q TagQuery, distinct TagDistinctCounter) ([]TagCount, error) {
	type folded struct {
		label     string
		best      int
		total     int
		spellings []string
	}
	var order []string
	byKey := make(map[string]*folded, len(rows))
	for _, r := range rows {
		k := taglabel.MatchKey(r.Label)
		m, ok := byKey[k]
		if !ok {
			byKey[k] = &folded{label: r.Label, best: r.Count, total: r.Count, spellings: []string{r.Label}}
			order = append(order, k)
			continue
		}
		m.spellings = append(m.spellings, r.Label)
		if r.Count > m.best {
			m.label, m.best = r.Label, r.Count
		}
	}
	prefix := taglabel.MatchPrefix(q.Prefix)
	var keep []string
	groups := map[string]int{}
	for _, k := range order {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		keep = append(keep, k)
		if f := byKey[k]; len(f.spellings) > 1 {
			for _, l := range f.spellings {
				groups[l] = len(keep) - 1
			}
		}
	}
	if len(groups) > 0 {
		counts, err := distinct(ctx, groups)
		if err != nil {
			return nil, fmt.Errorf("count tags across spellings: %w", err)
		}
		for i, k := range keep {
			if f := byKey[k]; len(f.spellings) > 1 {
				f.total = counts[i]
			}
		}
	}
	out := make([]TagCount, 0, len(keep))
	for _, k := range keep {
		out = append(out, TagCount{Label: byKey[k].label, Count: byKey[k].total})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Label < out[j].Label
	})
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}
