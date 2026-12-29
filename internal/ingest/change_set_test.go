package ingest

import "testing"

func TestChangeSetDomainCapture(t *testing.T) {
	if SourcesFor(DomainUsage, nil) != nil || DefaultRegistry().SourcesFor(DomainUsage, nil) == nil {
		t.Fatal("empty capture requests rediscovery")
	}
	all := []Source{{Client: "claude"}}
	if got := SourcesFor(DomainUsage, all); len(got) != 1 || &got[0] != &all[0] {
		t.Fatal("unfiltered capture copied")
	}
	for _, src := range []Source{{Client: "claude"}, {Client: "claude", Format: "unknown"}} {
		if !src.Serves(DomainUsage) || !src.Serves(DomainSession) {
			t.Fatalf("lost default or unresolved observation %+v", src)
		}
	}
}
