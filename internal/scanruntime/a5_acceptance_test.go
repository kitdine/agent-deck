package scanruntime

import (
	"errors"
	"maps"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
)

// The private A5 probe builds this file unchanged under a separate import
// path. Keep the sampler independent of scanruntime's implementation.
type A5Rejection string

const (
	A5MissingPublication A5Rejection = "missing_publication"
	A5CachedPublication  A5Rejection = "cached_publication"
	A5InvalidGeneration  A5Rejection = "invalid_generation"
	A5WrongDay           A5Rejection = "wrong_day"
	A5Unavailable        A5Rejection = "unavailable"
	A5WrongTokens        A5Rejection = "wrong_tokens"
	A5UnprovenZero       A5Rejection = "unproven_zero"
)

type A5Expectation struct {
	CachedPublication string
	Day               time.Time
	Tokens            map[string]int64
}

// A5CallbackRejection returns an empty reason for an eligible publication.
// The caller supplies callbacks from a single request on an isolated state
// root. Revisions can stay unchanged during a valid zero-change refresh.
func A5CallbackRejection(snapshot desktop.ServingSnapshot, want A5Expectation) A5Rejection {
	header, usage := snapshot.Header, snapshot.Payload.Data.Usage
	generation := header.Generation
	switch {
	case header.PublicationID == "":
		return A5MissingPublication
	case header.PublicationID == want.CachedPublication:
		return A5CachedPublication
	case header.Freshness != "current" || generation.StateIdentity == "" || generation.CoreEpoch <= 0 || generation.SessionEpoch <= 0:
		return A5InvalidGeneration
	case header.Timezone != "UTC" || header.WindowStart != want.Day.Format(time.RFC3339Nano) ||
		header.WindowEnd != want.Day.AddDate(0, 0, 1).Format(time.RFC3339Nano):
		return A5WrongDay
	case !usage.Available:
		return A5Unavailable
	case !maps.Equal(usage.Tokens, want.Tokens):
		return A5WrongTokens
	}

	for _, value := range want.Tokens {
		if value != 0 {
			return ""
		}
	}
	coverage := header.UsageCoverage
	if coverage.State != "complete" || coverage.Committed != coverage.Sources {
		return A5UnprovenZero
	}
	return ""
}

// A5Round accepts the first matching callback and rejects an unmatched
// round even when its final readback later becomes available.
type A5Round struct {
	Expectation A5Expectation
	matched     bool
}

func (r *A5Round) Observe(snapshot desktop.ServingSnapshot) (first bool, rejection A5Rejection) {
	rejection = A5CallbackRejection(snapshot, r.Expectation)
	if rejection != "" || r.matched {
		return false, rejection
	}
	r.matched = true
	return true, ""
}

func (r *A5Round) Finish() error {
	if !r.matched {
		return errors.New("no_valid_callback")
	}
	return nil
}

// A5CacheWait reports zero only for a displayable pre-request cache. Nil
// means there was no cache sample. This does not participate in Observe.
func A5CacheWait(previous desktop.ServingSnapshot, readErr error) *int64 {
	if readErr != nil || !previous.Payload.Data.Usage.Available {
		return nil
	}
	var waitMicroseconds int64
	return &waitMicroseconds
}
