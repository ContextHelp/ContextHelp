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
// turn a case-insensitive request (taglabel.Key) into the exact stored
// spellings and merge per-spelling counts into one row per tag.

// ResolveTagFilter is filter with each requested tag resolved to the
// stored labels equal to it under taglabel.Key (tagfilter.Filter.Resolve).
// stored lists every distinct label the driver holds; it runs only when
// filter selects by tag. A tag no stored label matches selects nothing.
func ResolveTagFilter(ctx context.Context, filter ObjectFilter, stored func(context.Context) ([]string, error)) (ObjectFilter, error) {
	if filter.Tags.IsZero() {
		return filter, nil
	}
	labels, err := stored(ctx)
	if err != nil {
		return filter, fmt.Errorf("resolve tag spellings: %w", err)
	}
	filter.Tags = filter.Tags.Resolve(labels)
	return filter, nil
}

// MergeTagCounts folds per-spelling counts into one row per tag (labels
// equal under taglabel.Key), then applies q. rows must come in the order
// the spellings were first stored. A merged row shows its most frequent
// spelling, a tie going to the one stored first, and the sum of the
// spellings' counts (an object carrying two spellings of a tag counts
// once per spelling). The prefix matches the start of the key; rows order
// by count descending, then label in byte order.
func MergeTagCounts(rows []TagCount, q TagQuery) []TagCount {
	type merged struct {
		label string
		best  int
		total int
	}
	var order []string
	byKey := make(map[string]*merged, len(rows))
	for _, r := range rows {
		k := taglabel.Key(r.Label)
		m, ok := byKey[k]
		if !ok {
			byKey[k] = &merged{label: r.Label, best: r.Count, total: r.Count}
			order = append(order, k)
			continue
		}
		m.total += r.Count
		if r.Count > m.best {
			m.label, m.best = r.Label, r.Count
		}
	}
	prefix := taglabel.Key(q.Prefix)
	out := make([]TagCount, 0, len(order))
	for _, k := range order {
		if strings.HasPrefix(k, prefix) {
			out = append(out, TagCount{Label: byKey[k].label, Count: byKey[k].total})
		}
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
	return out
}
