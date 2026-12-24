//go:build !agentdeck_acceptance

package ingest

import "io"

func (c *Coordinator) traceInput(r io.Reader, path string, span ReadRange) io.Reader { return r }
func (c *Coordinator) growthDomain(path string) string                               { return "" }
