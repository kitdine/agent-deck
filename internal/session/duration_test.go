package session

import (
	"testing"
	"time"
)

func TestDurationWithinBoundsAndInvalidSpans(t *testing.T) {
	from := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	for _, tc := range []struct {
		name        string
		first, last string
		ms          int64
		known       bool
	}{
		{"clip both sides", "2026-11-29T23:00:00Z", "2026-11-30T02:00:00Z", 3600000, true},
		{"keep milliseconds", "2026-11-29T23:00:00Z", "2026-11-30T00:00:00.123Z", 123, true},
		{"exact endpoints", from.Format(time.RFC3339), to.Format(time.RFC3339), 3600000, true},
		{"missing first", "", to.Format(time.RFC3339), 0, false},
		{"unreadable last", from.Format(time.RFC3339), "invalid", 0, false},
		{"backwards", to.Format(time.RFC3339), from.Format(time.RFC3339), 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := Metadata{FirstAt: tc.first, LastAt: tc.last}
			got, known := value.DurationWithin(from, to)
			if got != tc.ms || known != tc.known {
				t.Fatalf("duration=%d known=%t, want %d, %t", got, known, tc.ms, tc.known)
			}
		})
	}
	value := Metadata{FirstAt: "2026-11-29T23:00:00Z", LastAt: "2026-11-30T02:00:00Z"}
	if got, known := value.DurationWithin(time.Time{}, time.Time{}); got != 10800000 || !known {
		t.Fatalf("unbounded span=%d known=%t", got, known)
	}
	value = Metadata{FirstAt: "0000-01-01T00:00:00Z", LastAt: "0000-01-01T01:00:00Z"}
	if got, known := value.DurationWithin(time.Time{}, time.Time{}); got != 3600000 || !known {
		t.Fatalf("zero bound clipped a timestamp before the Go zero instant: %d %t", got, known)
	}
}
