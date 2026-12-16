package ingest

import "strings"

// AntigravityProofSource is the part of a discovered source needed for a
// checkpoint lookup. Keep no parser state, summary contents or replica list.
type AntigravityProofSource struct {
	Path, SessionID string
	log             string
}

func (s Source) AntigravityProofSource() (AntigravityProofSource, bool) {
	a := s.Native
	if s.Client != Antigravity || s.ReadError != nil || a == nil || a.SummaryOnly() ||
		a.log != a.observation.Path || !a.observation.Stable || !proofFileIdentity(a.observation.Identity) {
		return AntigravityProofSource{}, false
	}
	id, ok := antigravityLogicalPath(a.paths, s.Path)
	key := AntigravityProofSource{s.Path, id, a.observation.Identity}
	if !ok || id != a.Summary.ID || id != antigravityLogicalID(a.log) || !key.Matches(s.Identity) {
		return AntigravityProofSource{}, false
	}
	return key, true
}

// Matches compares both physical components including the trailing separator.
// The suffix can legitimately change with summary metadata or replicas.
func (s AntigravityProofSource) Matches(identity string) bool {
	suffix, ok := strings.CutPrefix(identity, "agy:"+s.log+":")
	return ok && s.log != "" && len(suffix) == 64 && strings.Trim(suffix, "0123456789abcdef") == ""
}

// Failed includes retained and retryable failures of earlier generations.
// Known and NeedsReplay alone both miss some of these.
func (s AntigravityProofSource) Failed(c *FailureCache) bool {
	if c == nil {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.byPath[s.Path]
	return ok
}

// CanLendAntigravity is a non-waiting snapshot for callers that may already
// hold a write transaction. The round orders failure registration against the
// actual commit for this path. Never hold the cache mutex across SQLite work.
func (c *FailureCache) CanLendAntigravity(path string) bool {
	if c == nil || !c.mu.TryLock() {
		return false
	}
	defer c.mu.Unlock()
	_, failed := c.byPath[path]
	return !failed
}
