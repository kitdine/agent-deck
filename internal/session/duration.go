package session

import "time"

// DurationWithin reports the known part of the session span inside the
// supplied window, in milliseconds. Zero bounds leave that side unbounded.
// Callers decide which sessions belong to the window.
func (m Metadata) DurationWithin(from, to time.Time) (int64, bool) {
	first, firstErr := time.Parse(time.RFC3339Nano, m.FirstAt)
	last, lastErr := time.Parse(time.RFC3339Nano, m.LastAt)
	if firstErr != nil || lastErr != nil || last.Before(first) {
		return 0, false
	}
	if !from.IsZero() && first.Before(from) {
		first = from
	}
	if !to.IsZero() && last.After(to) {
		last = to
	}
	return max(0, last.Sub(first).Milliseconds()), true
}
