//go:build agentdeck_acceptance

package ingest

import (
	"io"
	"path/filepath"

	"github.com/kitdine/agent-deck/internal/readset"
)

func (c *Coordinator) traceInput(r io.Reader, path string, span ReadRange) io.Reader {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry := c.entries[filepath.Clean(path)]
	var plans []readset.Plan
	for _, domain := range []string{ConsumerUsage, ConsumerSession} {
		plan, ok := entry.planned[domain]
		if !c.planning && !entry.skipped[domain] {
			plan, ok = span, true
		}
		if ok {
			plans = append(plans, readset.Plan{Domain: domain, Reason: plan.Trace, Start: plan.Start, End: plan.End})
		}
	}
	return readset.Shared(r, path, span.Start, c.metrics != nil, plans)
}

// Growth revalidation reads the shared captured range once.
func (c *Coordinator) growthDomain(path string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.entries[filepath.Clean(path)].skipped[ConsumerUsage] {
		return ConsumerSession
	}
	return ConsumerUsage
}
