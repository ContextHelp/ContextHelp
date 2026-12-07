package episodespec

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/timeframe"
)

// NeedsDates reports whether the spec filters candidates by publish/upload date.
func (s *Spec) NeedsDates() bool {
	return s != nil && len(s.Dates) > 0
}

// HasKeywords reports whether the spec filters candidates by keywords or phrases.
func (s *Spec) HasKeywords() bool {
	return s != nil && len(s.Keywords) > 0
}

// DateRanges resolves all date selectors in s at reference time now.
func (s *Spec) DateRanges(now time.Time) ([]timeframe.Range, error) {
	if s == nil || len(s.Dates) == 0 {
		return nil, nil
	}
	opts := timeframe.Options{
		Now:      func() time.Time { return now },
		Location: s.Location,
	}
	out := make([]timeframe.Range, 0, len(s.Dates))
	for _, ds := range s.Dates {
		var flags timeframe.Flags
		if ds.sinceOnly {
			flags.Since = ds.rangeValue
		} else {
			flags.Ranges = []string{ds.rangeValue}
		}
		rs, err := timeframe.Resolve(flags, opts)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidSpec, err)
		}
		out = append(out, rs...)
	}
	return out, nil
}

// EarliestDateBound returns the earliest lower bound across all date selectors,
// or the zero time if any date selector is unbounded below.
func (s *Spec) EarliestDateBound(now time.Time) time.Time {
	ranges, err := s.DateRanges(now)
	if err != nil || len(ranges) == 0 {
		return time.Time{}
	}
	var earliest time.Time
	for _, r := range ranges {
		if r.From.IsZero() {
			return time.Time{}
		}
		if earliest.IsZero() || r.From.Before(earliest) {
			earliest = r.From
		}
	}
	return earliest
}

// SuggestedFetchLimit returns a bounded flat-playlist listing limit suitable
// for evaluating s against a YouTube catalog.
func (s *Spec) SuggestedFetchLimit(defaultLimit int) int {
	if defaultLimit <= 0 {
		defaultLimit = 100
	}
	if s == nil {
		return defaultLimit
	}
	if s.Count < 0 && !s.NeedsDates() && !s.HasKeywords() && len(s.Indices) == 0 && len(s.IDs) == 0 {
		return -s.Count
	}
	if len(s.Indices) > 0 && s.Count == 0 && !s.NeedsDates() && !s.HasKeywords() && len(s.IDs) == 0 {
		return s.MaxIndex
	}
	limit := defaultLimit
	if s.Count > limit {
		limit = s.Count
	}
	if s.MaxIndex > limit {
		limit = s.MaxIndex
	}
	return limit
}

// Filter evaluates s against candidates at reference instant now.
func (s *Spec) Filter(candidates []Candidate, now time.Time) Result {
	res := Result{TotalCandidates: len(candidates)}
	if len(candidates) == 0 {
		return res
	}
	pool := make([]Candidate, len(candidates))
	for i, c := range candidates {
		if c.Index <= 0 {
			c.Index = i + 1
		}
		pool[i] = c
	}

	if len(s.IDs) > 0 {
		pool = s.filterByIDs(pool)
	}
	if len(s.Indices) > 0 {
		pool = s.filterByIndices(pool)
	}
	if len(s.Dates) > 0 {
		pool = s.filterByDates(pool, now)
	}
	if len(s.Keywords) > 0 {
		pool, res.TranscriptUnavailable = s.filterByKeywords(pool)
	}
	if s.Count != 0 {
		pool = s.applyCount(pool)
	}
	res.Matched = pool
	return res
}

func (s *Spec) filterByIDs(pool []Candidate) []Candidate {
	out := make([]Candidate, 0, len(pool))
	for _, c := range pool {
		if s.matchesID(c) {
			out = append(out, c)
		}
	}
	return out
}

func (s *Spec) matchesID(c Candidate) bool {
	if c.GUID != "" && s.idSet[c.GUID] {
		return true
	}
	if c.SourceKey != "" && s.idSet[c.SourceKey] {
		return true
	}
	if c.VideoID != "" && s.videoIDs[c.VideoID] {
		return true
	}
	return false
}

func (s *Spec) filterByIndices(pool []Candidate) []Candidate {
	out := make([]Candidate, 0, len(s.Indices))
	for _, c := range pool {
		if s.Indices[c.Index] {
			out = append(out, c)
		}
	}
	return out
}

func (s *Spec) filterByDates(pool []Candidate, now time.Time) []Candidate {
	ranges, err := s.DateRanges(now)
	if err != nil || len(ranges) == 0 {
		return nil
	}
	out := make([]Candidate, 0, len(pool))
	for _, c := range pool {
		pub, ok := ParsePublishedTime(c.Published)
		if !ok {
			continue
		}
		if timeframe.Contains(ranges, pub.In(s.Location)) {
			out = append(out, c)
		}
	}
	return out
}

func (s *Spec) filterByKeywords(pool []Candidate) ([]Candidate, bool) {
	out := make([]Candidate, 0, len(pool))
	transcriptUnavailable := false
	for _, c := range pool {
		if !c.HasStoredTranscript && strings.TrimSpace(c.Transcript) == "" {
			transcriptUnavailable = true
		}
		if s.matchesKeywords(c) {
			out = append(out, c)
		}
	}
	return out, transcriptUnavailable
}

func (s *Spec) matchesKeywords(c Candidate) bool {
	haystack := strings.ToLower(c.Title + "\n" + c.Description + "\n" + c.Transcript)
	for _, kw := range s.Keywords {
		if !strings.Contains(haystack, kw) {
			return false
		}
	}
	return true
}

type indexedCandidate struct {
	cand    Candidate
	origPos int
	pubTime time.Time
	hasDate bool
}

func (s *Spec) applyCount(pool []Candidate) []Candidate {
	if len(pool) == 0 {
		return nil
	}
	items := make([]indexedCandidate, len(pool))
	anyDate := false
	for i, c := range pool {
		t, ok := ParsePublishedTime(c.Published)
		if ok {
			anyDate = true
		}
		items[i] = indexedCandidate{cand: c, origPos: i, pubTime: t, hasDate: ok}
	}

	latest := s.Count < 0
	limit := s.Count
	if latest {
		limit = -s.Count
	}

	if anyDate {
		sortByPublished(items, latest)
	} else if !latest {
		reverseIndexed(items)
	}

	if limit > len(items) {
		limit = len(items)
	}
	out := make([]Candidate, limit)
	for i := 0; i < limit; i++ {
		out[i] = items[i].cand
	}
	return out
}

func sortByPublished(items []indexedCandidate, descending bool) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.hasDate != b.hasDate {
			return a.hasDate
		}
		if !a.hasDate {
			if descending {
				return a.origPos < b.origPos
			}
			return a.origPos > b.origPos
		}
		if a.pubTime.Equal(b.pubTime) {
			return a.origPos < b.origPos
		}
		if descending {
			return a.pubTime.After(b.pubTime)
		}
		return a.pubTime.Before(b.pubTime)
	})
}

func reverseIndexed(items []indexedCandidate) {
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
}

var publishedLayouts = []string{
	time.RFC3339,
	time.RFC3339Nano,
	time.RFC1123Z,
	time.RFC1123,
	time.RFC822Z,
	time.RFC822,
	"Mon, 2 Jan 2006 15:04:05 -0700",
	"Mon, 2 Jan 2006 15:04:05 MST",
	"2 Jan 2006 15:04:05 -0700",
	"2006-01-02T15:04:05",
	time.DateOnly,
	"20060102",
}

// ParsePublishedTime parses common RSS, Atom, JSON Feed, and YouTube date strings.
func ParsePublishedTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range publishedLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
