package usage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

// The usage overview reports the same tree warnings and totals whether it
// reads every stored fact, builds its daily partitions, or reuses them, and
// agrees with usage stats. A response without a confirmed measurement adds
// only its warning; a measured response whose tree position or pairing is
// uncertain is counted once and still carries its warning.
func TestPresentationTreeWarningsAgreeAcrossFullIncrementalAndCachedReads(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name           string
		write          func(t *testing.T, f treeFixture)
		events, tokens int64
		input          int64
		sessions       int64
	}{
		{
			// Two native records of one response with different vectors and
			// no independent proof keep only the occurrence.
			name: "unmeasured conflict",
			write: func(t *testing.T, f treeFixture) {
				path := treePath(f.service, "conflict")
				use := func(n int64) string {
					return treeUsage(t, treeParent, treeParent, "p-turn", "p-turn", "same", "gpt-5.4", treeTokens(n, 10, 1), nil)
				}
				writeSource(t, path, treeMeta(t, treeParent, treeParent, nil), treeContext(t, "p-turn", "p-turn", "gpt-5.4"), use(100))
				f.scan(t)
				appendSource(t, path, use(120))
			},
			events: 1, input: 80, tokens: 80, sessions: 1,
		},
		{
			// One Guardian request matched by two executors counts once
			// globally with no verified tree position.
			name: "measured unplaced",
			write: func(t *testing.T, f treeFixture) {
				s := f.service
				writeSource(t, treePath(s, "requester"), treeMeta(t, treeParent, treeParent, nil),
					treeGuardian(t, "contested", "origin-turn", "gpt-5.4", 100))
				writeSource(t, treePath(s, "possible-a"), guardianChildLines(t, treeChild, treeParent, "contested", "origin-turn", 100)...)
				writeSource(t, treePath(s, "possible-b"), guardianChildLines(t, testTreeGrandchild, treeParent, "contested", "origin-turn", 100)...)
			},
			events: 2, input: 180, tokens: 190, sessions: 1,
		},
		{
			// Two legacy records carry the vector of one compacted response,
			// so its pairing is only partially proven.
			name: "measured compaction partial",
			write: func(t *testing.T, f treeFixture) {
				twice := treeTokens(7000, 700, 70)
				writeSource(t, treePath(f.service, "compact"), treeMeta(t, treeParent, treeParent, nil),
					treeStart(t, treeAt, "turn", nil), treeContext(t, "turn", "turn", "gpt-5.4"),
					treeUsage(t, treeParent, treeParent, "turn", "turn", "ambiguous", "gpt-5.4", twice, nil),
					treeLegacy(t, twice, treeTokens(7000, 700, 70)),
					treeLegacy(t, twice, treeTokens(14000, 1400, 140)),
					treeJSON(t, treeAt, "compacted", map[string]any{"compaction_response_id": "ambiguous"}))
			},
			events: 2, input: 7080, tokens: 7150, sessions: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTreeFixture(t, true)
			s := f.service
			// An independently measured root supplies the totals beside the
			// warned response.
			writeTreeUsageOwner(t, s, "independent", treeOther, "", "own", 80)
			tc.write(t, f)
			f.scan(t)
			now := s.Now()
			at := pricingTime(treeAt)
			stats, err := s.Stats(ctx, StatsOptions{Client: "codex", Metric: "tokens", GroupBy: "day", From: at.Add(-time.Hour), To: now, Location: time.UTC})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(stats.Warnings, codexResponseConflict) || stats.Totals.Events != tc.events || stats.Totals.Tokens != tc.tokens {
				t.Fatalf("usage stats events=%d tokens=%d warnings=%v, want %d/%d with %s",
					stats.Totals.Events, stats.Totals.Tokens, stats.Warnings, tc.events, tc.tokens, codexResponseConflict)
			}
			type observed struct {
				warnings []string
				totals   PresentationTotals
			}
			read := func(label string, incremental bool) observed {
				t.Helper()
				present := s.Presentation
				if incremental {
					present = s.ProjectedPresentation
				}
				report, err := present(ctx, now, time.UTC)
				if err != nil {
					t.Fatalf("%s: %v", label, err)
				}
				var totals PresentationTotals
				for _, period := range report.Scopes[0].Periods.Items {
					if period.Period == "30d" {
						totals = period.Totals
					}
				}
				return observed{report.Summary.Warnings, totals}
			}
			full := read("full", false)
			first := read("first incremental", true)
			reads := s.eventsRangeReads.Load()
			cached := read("cached", true)
			if s.eventsRangeReads.Load() != reads {
				t.Fatal("an unchanged overview read its events again")
			}
			for label, got := range map[string]observed{"full": full, "first incremental": first, "cached": cached} {
				if !slices.Contains(got.warnings, codexResponseConflict) {
					t.Errorf("%s overview warnings=%v, want %s", label, got.warnings, codexResponseConflict)
				}
				if got.totals.Events != tc.events || got.totals.InputTokens != tc.input || got.totals.Tokens != tc.tokens || got.totals.Sessions != tc.sessions {
					t.Errorf("%s overview totals=%+v, want %d events, %d input, %d tokens and %d roots", label, got.totals, tc.events, tc.input, tc.tokens, tc.sessions)
				}
				if !slices.Equal(got.warnings, full.warnings) || valueString(got.totals.ProviderCost) != valueString(full.totals.ProviderCost) ||
					got.totals.KnownProviderCost != full.totals.KnownProviderCost {
					t.Errorf("%s overview differs from the full read: %+v, full %+v", label, got, full)
				}
			}

			// A payload cached by an earlier projection algorithm holds
			// neither tree warnings nor unmeasured occurrences. Its version
			// no longer matches, so it is rebuilt rather than served.
			stripped := 0
			rows, err := s.Store.DB.Query(`SELECT client,model,day,payload FROM usage_derived_partitions WHERE active_revision>0`)
			if err != nil {
				t.Fatal(err)
			}
			type stale struct {
				client, model, day string
				payload            []byte
			}
			var stales []stale
			for rows.Next() {
				var item stale
				if err := rows.Scan(&item.client, &item.model, &item.day, &item.payload); err != nil {
					t.Fatal(err)
				}
				var cached struct {
					Events []map[string]json.RawMessage `json:"events"`
				}
				if err := json.Unmarshal(item.payload, &cached); err != nil {
					t.Fatal(err)
				}
				kept := []map[string]json.RawMessage{}
				for _, v := range cached.Events {
					if _, unmeasured := v["unmeasured"]; unmeasured {
						stripped++
						continue
					}
					if _, warned := v["tree_warning"]; warned {
						stripped++
						delete(v, "tree_warning")
					}
					kept = append(kept, v)
				}
				bytes, _ := json.Marshal(kept)
				sum := sha256.Sum256(bytes)
				item.payload, _ = json.Marshal(map[string]any{"events": kept, "checksum": hex.EncodeToString(sum[:])})
				stales = append(stales, item)
			}
			if err := rows.Close(); err != nil {
				t.Fatal(err)
			}
			if stripped == 0 {
				t.Fatal("the cached projection retained no tree warning")
			}
			for _, item := range stales {
				identityExec(t, s, `UPDATE usage_derived_partitions SET version='algorithm-8',payload=? WHERE client=? AND model=? AND day=?`,
					item.payload, item.client, item.model, item.day)
			}
			reads = s.eventsRangeReads.Load()
			if upgraded := read("upgraded", true); !slices.Equal(upgraded.warnings, full.warnings) || upgraded.totals.Events != tc.events ||
				upgraded.totals.Tokens != tc.tokens || upgraded.totals.Sessions != tc.sessions {
				t.Errorf("upgraded overview=%+v, full %+v", upgraded, full)
			}
			if s.eventsRangeReads.Load() == reads {
				t.Error("an earlier algorithm's payload was served without a rebuild")
			}
			// Outside the overview window the occurrence adds no warning.
			later := now.AddDate(0, 0, 120)
			for _, present := range []func(context.Context, time.Time, *time.Location) (PresentationReport, error){s.Presentation, s.ProjectedPresentation} {
				report, err := present(ctx, later, time.UTC)
				if err != nil || slices.Contains(report.Summary.Warnings, codexResponseConflict) {
					t.Errorf("overview outside the window warnings=%v err=%v", report.Summary.Warnings, err)
				}
			}
		})
	}
}
