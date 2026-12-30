package scanruntime

import (
	"context"
	"errors"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/usage"
)

// held gives a command's databases a new process's memory.
func (s *scheduledOpenCode) held() *HeldDatabases {
	s.attach()
	return &HeldDatabases{stateRoot: s.root, home: s.home, databases: s.databases, settled: unsettled}
}

// A rebuild reads every session under one generation. What an interruption
// left of it is read by the scans that follow, and nothing is read twice.
func TestOpenCodeScanHeldRebuildGoesOn(t *testing.T) {
	s := scheduledFixture(t)
	s.seed(3, 2)
	s.done()
	scan := HeldScan{Core: s.core}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	held, pages := s.held(), 0
	s.adapter.observe = func(u openCodeUnit) {
		if u.Kind == "page" {
			if pages++; pages == 2 {
				cancel()
			}
		}
	}
	if _, err := held.Rebuild(ctx, scan); !errors.Is(err, context.Canceled) || pages != 2 {
		t.Fatalf("%d pages, %v", pages, err)
	}
	if head := s.fixture.query("SELECT group_concat(DISTINCT state) FROM inventory_runs"); head == "" || s.fixture.query("SELECT count(*) FROM inventory_runs WHERE state='pending'") != "0" {
		t.Fatalf("inventories after the interruption: %s", head)
	}

	for _, rows := range []int64{4, 0} {
		s.attach()
		s.done()
		if got := s.rows("page"); got != rows {
			t.Fatalf("read %d rows, want %d", got, rows)
		}
	}
	held = s.held()
	s.units = nil
	if changes, err := held.Rebuild(t.Context(), scan); err != nil || s.rows("page") != 6 || changes["imported"]+changes["updated"] != 0 || s.coverage(s.core) != "complete" {
		t.Fatalf("read %d rows, changes %v, coverage %s, %v", s.rows("page"), changes, s.coverage(s.core), err)
	}
	s.attach()
	s.done()
	if got := s.rows("page") + s.rows("view"); got != 0 || s.input() != 6 {
		t.Fatalf("a scan after the rebuild read %d rows, input %d", got, s.input())
	}
}

// Both publication paths move the databases' part of the watch checkpoint once
// nothing is left to read.
func TestOpenCodeScanSettlesWatchFingerprint(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		s := scheduledFixture(t)
		s.seed(2, 2)
		var withheld error
		read := func() {
			t.Helper()
			r := s.run(t.Context(), serving, func(r *round) { r.registry, r.withheld = s.registry, withheld })
			if err := r.snapshot().ErrorFor(ScopeBoth); err != nil {
				t.Fatal(err)
			}
		}
		settled := func(when, want string) {
			t.Helper()
			if got, _, err := s.core.Setting(t.Context(), usage.OpenCodeWatchFingerprint); err != nil || got != want {
				t.Fatalf("%s: %q, %v, want %q", when, got, err, want)
			}
		}
		read()
		settled("after a list", "")
		s.appendRow(5)
		complete := ingest.OpenCodeFingerprint(s.home)
		read()
		settled("after a change since the list", "")
		read()
		read()
		if s.input() != 5 {
			t.Fatalf("input %d", s.input())
		}
		settled("after the change was read", complete)

		// A command that settles the checkpoint itself keeps it from its rounds.
		s.appendRow(6)
		withheld = ingest.ErrSourceChanged
		for range 3 {
			read()
		}
		if s.input() != 6 {
			t.Fatalf("input %d", s.input())
		}
		settled("while it is withheld", complete)
	})
}

// Both publication paths record why a database could not be read, and only a
// round that read it takes that back.
func TestOpenCodeScanFailureIsKeptForHealth(t *testing.T) {
	bothPaths(t, func(t *testing.T, serving bool) {
		s := scheduledFixture(t)
		s.seed(1, 2)
		round := func() *round {
			return s.run(t.Context(), serving, func(r *round) { r.registry = s.registry })
		}
		round()
		round()
		issues := func(when, want string) {
			t.Helper()
			issues, err := s.core.SourceIssues(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			for _, issue := range issues {
				got += issue.Category + ":" + issue.Reason
			}
			if got != want {
				t.Fatalf("%s: %q, want %q", when, got, want)
			}
		}
		issues("after a complete read", "")
		s.fixture.exec(s.db, "ALTER TABLE session_message RENAME COLUMN data TO content")
		round()
		failure := ingest.OpenCodeIssueCategory + ":" + ingest.ErrOpenCodeUnsupportedSchema.Error()
		issues("in an unknown format", failure)
		s.fixture.exec(s.db, "ALTER TABLE session_message RENAME COLUMN content TO data")
		if r := round(); !r.databaseOutcome.More {
			t.Fatal("the first round did not only list")
		}
		issues("after a list", failure)
		round()
		issues("after the next read", "")
	})
}
