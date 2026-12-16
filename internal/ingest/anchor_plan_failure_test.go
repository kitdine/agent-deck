package ingest

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestTruncatedAnchorPlanKeepsOtherStreams(t *testing.T) {
	dir := t.TempDir()
	changed, kept := filepath.Join(dir, "changed.jsonl"), filepath.Join(dir, "kept.jsonl")
	for _, path := range []string{changed, kept} {
		if err := os.WriteFile(path, []byte("{}\n{}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	first, second := testSource(t, changed), testSource(t, kept)
	c := NewCoordinator([]Source{first, second}, Options{RequirePlans: true})
	defer c.Close()
	for _, src := range []Source{first, second} {
		c.Skip(src.Path, ConsumerSession)
	}
	if err := c.Seal(ConsumerSession); err != nil {
		t.Fatal(err)
	}
	// The append planner chose an anchor while the file still had its
	// admitted size. Truncate it before the coordinator captures the anchor.
	if err := os.Truncate(changed, 1); err != nil {
		t.Fatal(err)
	}
	if err := c.Plan(changed, ConsumerUsage, ReadRange{Start: 3, End: first.Size}); err != nil {
		t.Fatalf("one short anchor stopped planning: %v", err)
	}
	if err := c.Plan(kept, ConsumerUsage, ReadRange{End: second.Size}); err != nil {
		t.Fatal(err)
	}
	if err := c.Seal(ConsumerUsage); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	c.Start(ctx)
	defer c.ConsumerDone(ConsumerUsage)
	_, _, err := c.Snapshot(ctx, changed, ConsumerUsage)
	if issues := SourceFailures(err); len(issues) != 1 || issues[0].Path != changed || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("late source error = %v", err)
	}
	result, shared, err := c.Snapshot(ctx, kept, ConsumerUsage)
	if err != nil || !shared || len(result.Records) != 2 {
		t.Fatalf("unrelated stream = %+v shared=%t err=%v", result, shared, err)
	}
}

// Only a file read failure belongs to the source. A storage or protocol error
// of the opener, or a cancellation it carries, still stops planning.
func TestAnchorPlanKeepsNonFileErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "anchored.jsonl")
	if err := os.WriteFile(path, []byte("{}\n{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	src := testSource(t, path)
	errStorage := errors.New("synthetic storage failure")
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"storage", errStorage},
		{"canceled", &os.PathError{Op: "open", Path: path, Err: context.Canceled}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewCoordinator([]Source{src}, Options{RequirePlans: true, Open: func(string) (sourceFile, error) { return nil, tc.err }})
			defer c.Close()
			err := c.Plan(path, ConsumerUsage, ReadRange{Start: 3, End: src.Size})
			if !errors.Is(err, tc.err) || IsSourceReadError(err) {
				t.Fatalf("plan error = %v", err)
			}
		})
	}
}
