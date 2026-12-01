package claimlink

import (
	"strconv"
	"strings"
	"time"
)

// interval is the span of days a date of YYYY, YYYY-MM or YYYY-MM-DD
// names: a year is its whole year, a month its whole month.
type interval struct{ from, to time.Time }

// parseAsOf reads a claim's as_of date; ok is false for an empty or
// unreadable one.
func parseAsOf(s string) (interval, bool) {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, "-")
	if len(parts) == 0 || len(parts) > 3 || len(parts[0]) != 4 {
		return interval{}, false
	}
	nums := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n <= 0 {
			return interval{}, false
		}
		nums[i] = n
	}
	switch len(nums) {
	case 1:
		from := time.Date(nums[0], 1, 1, 0, 0, 0, 0, time.UTC)
		return interval{from, from.AddDate(1, 0, -1)}, true
	case 2:
		if nums[1] > 12 {
			return interval{}, false
		}
		from := time.Date(nums[0], time.Month(nums[1]), 1, 0, 0, 0, 0, time.UTC)
		return interval{from, from.AddDate(0, 1, -1)}, true
	default:
		if nums[1] > 12 || nums[2] > 31 {
			return interval{}, false
		}
		d := time.Date(nums[0], time.Month(nums[1]), nums[2], 0, 0, 0, 0, time.UTC)
		if d.Month() != time.Month(nums[1]) {
			return interval{}, false
		}
		return interval{d, d}, true
	}
}

// Order says which of two claims is the newer by their as_of dates (the
// caller refuses dates whose basis is the capture time):
// +1 when b is newer than a, -1 when a is newer than b. ok is false
// unless both dates are known and strictly ordered (one span ends before
// the other begins): equal dates, overlapping spans (2020 and 2020-06)
// and a missing date order nothing.
func Order(asOfA, asOfB string) (dir int, ok bool) {
	a, okA := parseAsOf(asOfA)
	b, okB := parseAsOf(asOfB)
	if !okA || !okB {
		return 0, false
	}
	switch {
	case a.to.Before(b.from):
		return 1, true
	case b.to.Before(a.from):
		return -1, true
	}
	return 0, false
}
