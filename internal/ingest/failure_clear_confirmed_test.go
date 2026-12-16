package ingest

import (
	"errors"
	"testing"
)

// A confirmation verifies one observation again. It resolves only a
// retryable failure of that generation; a content failure, a replay
// requirement and a failure of another generation all need a read.
func TestClearConfirmedKeepsFailuresAReadMustResolve(t *testing.T) {
	src := Source{Client: "claude", Path: "/synthetic/a.jsonl", Identity: "file:1", Size: 10, ModifiedAt: 1, ChangedAt: 1, Stable: true}
	earlier := src
	earlier.Size, earlier.ModifiedAt = 8, 0
	changed := SourceFailure(src, ErrSourceChanged)
	invalid := SourceFailure(src, &rolloutContentError{errors.New("invalid")})
	for _, tc := range []struct {
		name     string
		remember func(*FailureCache)
		cleared  bool
	}{
		{"retryable", func(c *FailureCache) { c.Remember(src, changed, "", false) }, true},
		{"content", func(c *FailureCache) { c.Remember(src, invalid, "", false) }, false},
		{"replay", func(c *FailureCache) { c.Remember(src, changed, "", true) }, false},
		{"earlier_generation", func(c *FailureCache) { c.Remember(earlier, SourceFailure(earlier, ErrSourceChanged), "", false) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := NewFailureCache(nil)
			tc.remember(cache)
			cache.ClearConfirmed(src)
			if _, kept := cache.byPath[src.Path]; kept == tc.cleared {
				t.Fatalf("kept=%t, want cleared=%t: %+v", kept, tc.cleared, cache.byPath)
			}
		})
	}
	var missing *FailureCache
	missing.ClearConfirmed(src)
}
