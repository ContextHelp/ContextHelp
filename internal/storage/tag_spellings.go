package storage

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// Tag labels keep the case a user typed, so one tag may be stored under
// several spellings (Design on one object, design on another). Drivers
// match labels exactly in SQL; these helpers, shared by every driver,
// turn a case-insensitive request (taglabel.MatchKey) into the exact stored
// spellings and fold per-spelling counts into one row per tag.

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
