package ingest

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

var ErrDecodedRolloutLimit = errors.New("decoded rollout exceeds size limit")

const ReasonSourceProofUnverifiable = "source_proof_unverifiable"
const ReasonSourceFormatUnrecognized = "source_format_unrecognized"

type SourceIssue struct {
	Path     string `json:"path"`
	Category string `json:"category"`
	Reason   string `json:"reason"`
}

func (i SourceIssue) String() string { return strconv.Quote(i.Path) + ": " + i.Reason }

var transcriptIssueRoots = [...]struct{ root, category string }{
	{".codex/sessions", "codex_active"}, {".codex/archived_sessions", "codex_archive"}, {".claude/projects", "claude_project"},
}

func transcriptIssueCategory(home, path string) string {
	for _, root := range transcriptIssueRoots {
		if rel, err := filepath.Rel(filepath.Join(home, root.root), path); err == nil && filepath.IsLocal(rel) {
			return root.category
		}
	}
	return "transcript"
}

func transcriptIssuePath(home, client, source, category string) string {
	path := filepath.Base(source)
	if relative, err := filepath.Rel(home, source); err == nil && category != "transcript" {
		path = relative
	}
	if strings.HasSuffix(displayPath(client, source), string(filepath.Separator)) {
		return filepath.Dir(path) + string(filepath.Separator)
	}
	return path
}

func (e *SourceReadError) Issue(home string) SourceIssue {
	category := transcriptIssueCategory(home, e.Path)
	reason := e.Reason
	if reason == "" {
		reason = readFailureReason(e.Err)
	}
	if e.Client == string(sourceid.OpenCode) && e.Path == OpenCodeDatabaseSlot {
		return SourceIssue{Path: openCodeDatabaseDisplay, Category: OpenCodeIssueCategory, Reason: reason}
	}
	return SourceIssue{Path: transcriptIssuePath(home, e.Client, e.Path, category), Category: category, Reason: reason}
}

func SourceFailures(err error) []*SourceReadError {
	if err == nil {
		return nil
	}
	if failure, ok := err.(*SourceReadError); ok {
		return []*SourceReadError{failure}
	}
	if group, ok := err.(interface{ Unwrap() []error }); ok {
		var failures []*SourceReadError
		for _, item := range group.Unwrap() {
			failures = append(failures, SourceFailures(item)...)
		}
		return failures
	}
	return SourceFailures(errors.Unwrap(err))
}

func SourceIssues(err error, home string) []SourceIssue {
	var issues []SourceIssue
	seen := map[SourceIssue]bool{}
	for _, failure := range SourceFailures(err) {
		issue := failure.Issue(home)
		if !seen[issue] {
			issues = append(issues, issue)
			seen[issue] = true
		}
	}
	sort.Slice(issues, func(i, j int) bool { return issues[i].String() < issues[j].String() })
	return issues
}

func SourceFailure(src Source, err error) error {
	if err == nil || IsSourceReadError(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return &SourceReadError{Client: src.Client, Path: src.Path, Err: err}
}

// SourceProofFailure records a source refused by a batch whose database
// connection could not be verified. The failure remains retryable.
func SourceProofFailure(src Source, cause error) error {
	return &SourceReadError{Client: src.Client, Path: src.Path, Err: cause, Reason: ReasonSourceProofUnverifiable}
}

func IsFileReadFailure(err error) bool {
	var pathErr *os.PathError
	return errors.As(err, &pathErr) || errors.Is(err, ErrSourceChanged) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}

func readFailureReason(err error) string {
	var content *rolloutContentError
	switch {
	case errors.Is(err, ErrOpenCodeUnsupportedSchema):
		return ErrOpenCodeUnsupportedSchema.Error()
	case errors.As(err, &content):
		switch {
		case errors.Is(err, ErrDecodedRolloutLimit), errors.Is(err, zstd.ErrWindowSizeExceeded), errors.Is(err, zstd.ErrDecoderSizeExceeded):
			return "rollout_limit_exceeded"
		case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
			return "rollout_truncated_or_empty"
		}
		return "rollout_invalid"
	case errors.Is(err, os.ErrNotExist):
		return "source_disappeared"
	case errors.Is(err, ErrSourceChanged), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "source_changed"
	case errors.Is(err, os.ErrPermission):
		return "source_permission_denied"
	default:
		return "source_unreadable"
	}
}

// NeedsRetry reports whether a partial scan should run again although no
// source changes: some failure is neither a remembered content failure nor one
// whose retry a stable Antigravity root problem bounds.
func NeedsRetry(err error) bool {
	for _, failure := range SourceFailures(err) {
		if !failure.Remembered {
			return true
		}
	}
	return false
}

// UnprovenFailures returns the failures of client's sources whose generation
// differs from before, an earlier inventory, or cannot be compared with it. An
// unlisted directory has no generation. The link that leads nowhere on a source's
// path, if any, is compared by itself, whether or not the source fails now.
func UnprovenFailures(err error, client string, before []Source) error {
	earlier := make(map[string]Source, len(before))
	for _, src := range before {
		earlier[src.Path] = src
	}
	var unproven error
	for _, failure := range SourceFailures(err) {
		src, known := earlier[failure.Path]
		if failure.Client == client && src.Link == "" && (!known || Validate(src) != nil) {
			unproven = errors.Join(unproven, failure)
		}
	}
	for _, src := range before {
		if src.Client == client && src.Link != linkGeneration(src.Client, src.Path) {
			unproven = errors.Join(unproven, SourceFailure(src, ErrSourceChanged))
		}
	}
	return unproven
}

// FailedGeneration is advisory state. It never stands in for parser coverage
// or replaces a committed source checkpoint. Retry marks a failure to read the
// generation, which is reported but never stands in for reading it.
type FailedGeneration struct {
	Domain     Domain      `json:"domain,omitempty"`
	Generation string      `json:"generation"`
	Issue      SourceIssue `json:"issue"`
	Replay     bool        `json:"replay,omitempty"`
	Retry      bool        `json:"retry,omitempty"`
}

type FailureCache struct {
	mu                  sync.Mutex
	byPath              map[string]FailedGeneration
	unconfirmedRemovals map[string]bool
}

func NewFailureCache(entries map[string]FailedGeneration) *FailureCache {
	if entries == nil {
		entries = make(map[string]FailedGeneration)
	}
	return &FailureCache{byPath: entries}
}

func failureGeneration(src Source) string {
	// Usage sorts by logical path; session sources also carry a scan priority.
	src.Priority = 0
	return rolloutDecoder + "\x00" + FingerprintSources([]Source{src})
}

func (f FailedGeneration) matches(src Source) bool {
	generation := failureGeneration(src)
	if f.Issue.Reason == ReasonSourceFormatUnrecognized {
		if f.Domain != DomainUsage && f.Domain != DomainSession {
			return false
		}
		generation += "\x00" + DefaultRegistry().recognitionKey(src, f.Domain)
	}
	return f.Generation == generation
}

func (c *FailureCache) Known(src Source) error { return c.KnownFor(src, "") }

func (c *FailureCache) KnownFor(src Source, domain Domain) error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	failure, ok := c.byPath[src.Path]
	c.mu.Unlock()
	if !ok || failure.Retry || !failure.matches(src) || domain != "" && failure.Domain != "" && domain != failure.Domain {
		return nil
	}
	e := &SourceReadError{Client: src.Client, Path: src.Path, Reason: failure.Issue.Reason, Remembered: true}
	if e.Reason == ReasonSourceFormatUnrecognized {
		e.Err = formatFailure{failure.Domain}
	}
	return e
}

func (c *FailureCache) Remember(src Source, err error, home string, replay bool) {
	if c == nil || !IsSourceReadError(err) {
		return
	}
	if src.ReadError == errUnconfirmedAntigravityRemoval {
		c.PreserveUnconfirmedRemoval(src.Path)
		return
	}
	failure := SourceFailures(err)[0]
	var content *rolloutContentError
	failure.Remembered = failure.Remembered || errors.As(failure.Err, &content) || antigravityRemembered(failure.Err)
	// A deferred summary rewrite keeps the same source generation once the root
	// recovers, so its entry must not short-circuit the next attempt.
	retry := !failure.Remembered || errors.Is(failure.Err, errAntigravityRewriteDeferred)
	c.mu.Lock()
	generation := failureGeneration(src)
	var format formatFailure
	if errors.As(failure.Err, &format) {
		generation += "\x00" + DefaultRegistry().recognitionKey(src, format.domain)
	}
	c.byPath[src.Path] = FailedGeneration{Generation: generation, Domain: format.domain, Issue: failure.Issue(home), Replay: replay || c.byPath[src.Path].Replay, Retry: retry}
	delete(c.unconfirmedRemovals, src.Path)
	c.mu.Unlock()
}

func (c *FailureCache) NeedsReplay(path string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.byPath[path].Replay
}

// Forced rebuilds still retry other remembered failures, including invalid zstd.
func (c *FailureCache) KnownFormatFailure(src Source, domain Domain) error {
	var failure *SourceReadError
	if errors.As(c.KnownFor(src, domain), &failure) && failure.Reason == ReasonSourceFormatUnrecognized {
		return failure
	}
	return nil
}

// NeedsRetry reports whether some failure was not one of content.
func (c *FailureCache) NeedsRetry() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, failure := range c.byPath {
		if failure.Retry {
			return true
		}
	}
	return false
}

func (c *FailureCache) Clear(path string) {
	if c != nil {
		c.mu.Lock()
		delete(c.byPath, path)
		delete(c.unconfirmedRemovals, path)
		c.mu.Unlock()
	}
}

// ClearConfirmed drops the retryable failure recorded for src's own
// generation after the caller verified that observation again and settled
// it. A remembered or replayed failure, or one of another generation, stays:
// only reading the source can resolve it.
func (c *FailureCache) ClearConfirmed(src Source) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if failure, ok := c.byPath[src.Path]; ok && failure.Retry && !failure.Replay && failure.Generation == failureGeneration(src) {
		delete(c.byPath, src.Path)
		delete(c.unconfirmedRemovals, src.Path)
	}
}

// PreserveUnconfirmedRemoval keeps an existing failure eligible for saving even
// when the inventory omitted the source because it appeared to be gone.
func (c *FailureCache) PreserveUnconfirmedRemoval(path string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry := c.byPath[path]; entry.Generation != "" {
		if c.unconfirmedRemovals == nil {
			c.unconfirmedRemovals = make(map[string]bool)
		}
		c.unconfirmedRemovals[path] = true
	}
}

func (c *FailureCache) Snapshot(sources []Source) map[string]FailedGeneration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshot(sources)
}

// SnapshotForSave includes unconfirmed removals without treating them as
// observations of the retained generation.
func (c *FailureCache) SnapshotForSave(sources []Source) map[string]FailedGeneration {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.snapshot(sources)
	for path := range c.unconfirmedRemovals {
		out[path] = c.byPath[path]
	}
	return out
}

// SourceFailuresSaved ends the removal settlement after the domain's save.
func (c *FailureCache) SourceFailuresSaved() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unconfirmedRemovals = nil
}

func (c *FailureCache) snapshot(sources []Source) map[string]FailedGeneration {
	out := make(map[string]FailedGeneration)
	for _, src := range sources {
		if entry, ok := c.byPath[src.Path]; ok && entry.matches(src) {
			out[src.Path] = entry
		}
	}
	return out
}
