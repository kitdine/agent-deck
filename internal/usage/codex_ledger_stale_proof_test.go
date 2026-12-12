package usage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCodexLedgerSamePositionResetRevokesRun(t *testing.T) {
	ctx := context.Background()
	s := codexTreeService(t)
	now, err := time.Parse(time.RFC3339, treeAt)
	if err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return now }
	s.ClientProcesses = func(string) ([]int, error) { return nil, nil }
	start := func(id int, provider string, selected time.Time) int64 {
		t.Helper()
		identityExec(t, s, `INSERT INTO providers(id,name,endpoint,credential_ref,multiplier,created_at,updated_at)
VALUES(?,?,'https://fixture.invalid','ref','2',?,?)`, id, provider, treeAt, treeAt)
		identityExec(t, s, `INSERT INTO provider_selections(provider_id,client,provider_name_snapshot,endpoint_snapshot,multiplier_snapshot,selected_at)
VALUES(?,'codex',?,'https://fixture.invalid','2',?)`, id, provider, selected.Format(time.RFC3339))
		run, at, err := s.StartRun(ctx, "codex", os.Getpid())
		if err != nil || !at.Equal(now) {
			t.Fatalf("start run at %v: %v", at, err)
		}
		return run
	}
	write := func(name string, input int64) {
		t.Helper()
		tokens := treeTokens(input, 10, 5)
		writeSource(t, treePath(s, name), treeMeta(t, treeParent, treeParent, nil),
			treeContext(t, "turn", "turn", "gpt-5.4"),
			treeUsage(t, treeParent, treeParent, "turn", "turn", name, "gpt-5.4", tokens, tokens))
	}
	path := treePath(s, "rewrite")
	key := codexLedgerKey(codexDigest("rewrite"), codexExecution, treeParent)
	first := start(11, "first", now.Add(-2*time.Second))
	write("rewrite", 100)
	write("stable", 100)
	scanFacts(t, s)
	if err := s.EndRun(ctx, first, "codex", now); err != nil {
		t.Fatal(err)
	}
	offset := identityCount(t, s, "SELECT source_offset FROM usage_events WHERE event_key=?", key)
	// Older databases can also carry a fallback run directly on the event.
	identityExec(t, s, "UPDATE usage_events SET run_id=? WHERE event_key=?", first, key)
	check := func(phase, want string, input int, exact int64) {
		t.Helper()
		var provider string
		var fallback bool
		err := s.Store.DB.QueryRow(`SELECT coalesce(r.provider,''), e.run_id IS NOT NULL
FROM usage_events e LEFT JOIN usage_run_bindings b USING(event_key)
LEFT JOIN usage_runs r ON r.id=b.run_id AND r.exact=1
WHERE e.event_key=? AND e.source_path=? AND e.source_offset=? AND e.input_tokens=?`, key, path, offset, input).Scan(&provider, &fallback)
		if err != nil {
			t.Fatalf("%s: expected same key and offset with input %d: %v", phase, input, err)
		}
		sum, err := s.Summary(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if provider != want || input == 200 && fallback || sum.AttributionReasons["exact_run"] != exact {
			t.Errorf("%s: provider=%q fallback=%t exact_run=%d, want provider=%q exact_run=%d", phase, provider, fallback, sum.AttributionReasons["exact_run"], want, exact)
		}
		if identityCount(t, s, `SELECT count(*) FROM usage_run_bindings JOIN usage_events USING(event_key)
WHERE source_path=? AND usage_run_bindings.run_id=?`, treePath(s, "stable"), first) != 1 {
			t.Fatalf("%s: lost unrelated source binding", phase)
		}
	}
	rebuildTreeLedger(t, s)
	check("unchanged rebuild", "first", 100, 2)
	if identityCount(t, s, "SELECT count(*) FROM usage_events WHERE event_key=? AND run_id=?", key, first) != 1 {
		t.Fatal("unchanged rebuild lost the original fallback run")
	}
	second := start(12, "second", now.Add(-time.Second))
	write("rewrite", 200)
	if counts := scanFacts(t, s); counts["source_resets"] != 1 || identityCount(t, s, "SELECT count(*) FROM usage_run_sources WHERE path=?", path) != 0 {
		t.Fatalf("expected one reset and no surviving range: %v", counts)
	}
	check("reset", "", 200, 1)
	rebuildTreeLedger(t, s)
	check("rebuilt", "", 200, 1)
	if err := s.EndRun(ctx, second, "codex", now); err != nil {
		t.Fatal(err)
	}
	check("rebound", "second", 200, 2)
}

func TestCodexLedgerMissingSourceReplacement(t *testing.T) {
	for _, kind := range []string{"archive", "guardian"} {
		for _, arrival := range []string{"same-scan", "later"} {
			t.Run(kind+"/"+arrival, func(t *testing.T) {
				s := codexTreeService(t)
				old := treePath(s, "executor")
				lines := guardianChildLines(t, treeChild, treeParent, "response", "origin", 100)
				writeSource(t, old, lines...)
				scanFacts(t, s)
				if err := os.Remove(old); err != nil {
					t.Fatal(err)
				}
				check := func(path, owner, scope string) {
					t.Helper()
					if changed := identityCount(t, s, "SELECT changed_at FROM usage_source_files WHERE path=?", old); changed != -2 {
						t.Fatalf("missing source changed_at=%d", changed)
					}
					rows := treeLedger(t, s)
					if len(rows) != 1 || rows[0].owner != owner || rows[0].scope != scope || !rows[0].measured ||
						rows[0].input != 100 || rows[0].cached != 10 || rows[0].output != 10 || rows[0].warning != "" {
						t.Errorf("want one measured %s response for %s, got %+v", scope, owner, rows)
					}
					var owned, represented bool
					var count int
					if err := s.Store.DB.QueryRow(`SELECT e.source_path=?,
json_array_length(f.facts_json,'$.codex_rollout.representations'),
json_extract(f.facts_json,'$.codex_rollout.representations[0].Source')=?
FROM usage_events e JOIN usage_request_facts f USING(event_key)`, path, path).Scan(&owned, &count, &represented); err != nil {
						t.Fatal(err)
					}
					if !owned || !represented || count != 1 {
						t.Errorf("expected %s as sole source: owner matches=%t, representations=%d, first matches=%t", filepath.Base(path), owned, count, represented)
					}
				}
				if arrival == "later" {
					scanFacts(t, s)
					check(old, treeChild, codexExecution)
					rebuildTreeLedger(t, s)
					check(old, treeChild, codexExecution)
				}
				path := filepath.Join(s.Home, ".codex", "archived_sessions", "executor.jsonl")
				owner, scope := treeChild, codexExecution
				if kind == "guardian" {
					path, owner, scope = treePath(s, "requester"), treeParent, codexGuardian
					lines = []string{treeMeta(t, treeParent, treeParent, nil), treeGuardian(t, "response", "origin", "gpt-5.4", 100)}
				}
				writeSource(t, path, lines...)
				scanFacts(t, s)
				check(path, owner, scope)
				rebuildTreeLedger(t, s)
				check(path, owner, scope)
			})
		}
	}
}

func TestCodexLedgerMismatchedGuardianKeepsHistory(t *testing.T) {
	for _, arrival := range []string{"same-scan", "later"} {
		t.Run(arrival, func(t *testing.T) {
			s := codexTreeService(t)
			old := treePath(s, "executor")
			writeSource(t, old, guardianChildLines(t, treeChild, treeParent, "response", "origin", 100)...)
			scanFacts(t, s)
			if err := os.Remove(old); err != nil {
				t.Fatal(err)
			}
			if arrival == "later" {
				scanFacts(t, s)
				if identityCount(t, s, "SELECT changed_at FROM usage_source_files WHERE path=?", old) != -2 {
					t.Fatal("missing source has not finished transfer")
				}
			}
			requester := treePath(s, "requester")
			writeSource(t, requester, treeMeta(t, treeParent, treeParent, nil),
				treeGuardian(t, "response", "different-turn", "gpt-5.4", 100))
			scanFacts(t, s)
			// The turns do not match. Both events retain the group's evidence.
			if rows := treeLedger(t, s); len(rows) != 2 {
				t.Fatalf("mismatched Guardian: want separate execution and requester events, got %+v", rows)
			}
			digest := codexDigest("response")
			for _, key := range []string{
				codexLedgerKey(digest, codexExecution, treeChild),
				codexLedgerKey(digest, codexGuardian, treeParent),
			} {
				for _, path := range []string{old, requester} {
					if got := identityCount(t, s, `SELECT count(*) FROM usage_request_facts f,
json_each(f.facts_json,'$.codex_rollout.representations') r
WHERE f.event_key=? AND json_array_length(f.facts_json,'$.codex_rollout.representations')=2
AND json_extract(r.value,'$.Source')=?`, key, path); got != 1 {
						t.Errorf("event %s: want both sources with exactly one %s representation", key, filepath.Base(path))
					}
				}
			}
		})
	}
}

func TestCodexLedgerMissingSourceKeepsIndependentExecution(t *testing.T) {
	s := codexTreeService(t)
	old := treePath(s, "executor")
	writeSource(t, old, guardianChildLines(t, treeChild, treeParent, "response", "origin", 100)...)
	scanFacts(t, s)
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	scanFacts(t, s)
	// Sharing the response digest does not make a different execution a copy.
	tokens := treeTokens(200, 10, 10)
	writeSource(t, treePath(s, "other"), treeMeta(t, treeParent, treeParent, nil),
		treeContext(t, "other", "other", "gpt-5.4"),
		treeUsage(t, treeParent, treeParent, "other", "other", "response", "gpt-5.4", tokens, tokens))
	scanFacts(t, s)
	rows := treeLedger(t, s)
	if len(rows) != 2 || identityCount(t, s, "SELECT count(*) FROM usage_events WHERE source_path=? AND input_tokens=100", old) != 1 {
		t.Fatalf("lost independent history: %+v", rows)
	}
	rebuildTreeLedger(t, s)
}
