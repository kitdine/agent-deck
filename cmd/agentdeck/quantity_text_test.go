package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/activity"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/usage"
	"github.com/kitdine/agent-deck/internal/watch"
)

func requireQuantityText(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("expected %q in output:\n%s", want, text)
	}
}

func TestCLIQuantityTextSessionSurfaces(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		total                   int
		session, document, call string
	}{
		{"single", 1, "session", "document", "call"},
		{"multiple", 2, "sessions", "documents", "calls"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("list", func(t *testing.T) {
				page := sessionScopedListPage{
					Pagination: map[string]session.Pagination{"sessions": {Total: tc.total}},
					hint:       sessionListHint{meta: &sessionSelectionMeta{EffectiveScope: "work", Availability: selectionAvailable}},
				}
				var out strings.Builder
				if err := renderScopedSessionList(&out, page); err != nil {
					t.Fatal(err)
				}
				requireQuantityText(t, out.String(), fmt.Sprintf("Scope: work · %d %s\n", tc.total, tc.session))
			})
			t.Run("search", func(t *testing.T) {
				sessionCount := tc.total
				page := sessionScopedSearchPage{
					Pagination: map[string]session.Pagination{"search": {Total: tc.total}},
					hint: sessionListHint{meta: &sessionSelectionMeta{
						EffectiveScope: "work", Availability: selectionAvailable, SelectedSessionCount: &sessionCount,
					}},
				}
				var out strings.Builder
				if err := renderScopedSessionSearch(&out, page); err != nil {
					t.Fatal(err)
				}
				requireQuantityText(t, out.String(), fmt.Sprintf("Scope: work · %d matching %s in %d %s\n",
					tc.total, tc.document, tc.total, tc.session))
			})
			t.Run("interactive browser", func(t *testing.T) {
				state := &sessionBrowserState{items: make([]session.Metadata, tc.total)}
				label := strings.ToUpper(tc.session)
				requireQuantityText(t, sessionBrowserSummary(state, usageTextPrimitives{}, 90), fmt.Sprintf("%d INDEXED %s ·", tc.total, label))
				state.scope = "work"
				requireQuantityText(t, sessionBrowserSummary(state, usageTextPrimitives{}, 90), fmt.Sprintf("%d %s · Scope: work", tc.total, label))
			})
			t.Run("interactive session activity", func(t *testing.T) {
				page := activity.Page{Summary: activity.Summary{Total: tc.total}}
				view := sessionViewerActivityPage(page)
				requireQuantityText(t, strings.Join(view.Summary, "\n"), fmt.Sprintf("%d %s · 0 completed", tc.total, tc.call))
			})
		})
	}
}

func TestCLIQuantityTextUsageSurfaces(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		total                int
		activity, toolDetail string
		events, tools, omits string
		page                 string
	}{
		{"single", 1, "1 session · 1 active day · 1 tool ·", "Read  1 call\n",
			"· 1 event\n", "↳ 1 tool\n", "+1 earlier bucket in JSON", "page 1 · 1 row · row 1/1"},
		{"multiple", 2, "2 sessions · 2 active days · 2 tools ·", "Read  2 calls\n",
			"· 2 events\n", "↳ 2 tools\n", "+2 earlier buckets in JSON", "page 1 · 2 rows · row 1/2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			count := int64(tc.total)
			dimension := usage.StatsDimension{Name: "model", Activity: &usage.StatsModelActivity{
				ActiveSessions: count, ActiveDays: count, ToolCalls: count, Tools: []usage.StatsToolCount{{Name: "Read", Calls: count}},
			}}
			t.Run("model activity", func(t *testing.T) {
				renderer := statsTextRenderer{width: 110}
				text := strings.Join(renderer.modelActivityLines(dimension), "\n") + "\n"
				requireQuantityText(t, text, tc.activity)
				requireQuantityText(t, text, tc.toolDetail)
			})
			t.Run("report counts", func(t *testing.T) {
				report := usage.StatsReport{Metric: "tokens", Totals: usage.StatsTotals{Events: count},
					Buckets: make([]usage.StatsBucket, statsTrendCap+tc.total),
					Models:  []usage.StatsDimension{dimension},
				}
				var out strings.Builder
				if err := renderUsageStatsWithOptions(&out, report, usageTextRenderOptions{width: 110}); err != nil {
					t.Fatal(err)
				}
				for _, want := range []string{tc.events, tc.tools, tc.omits} {
					requireQuantityText(t, out.String(), want)
				}
			})
			t.Run("interactive page", func(t *testing.T) {
				report := usage.StatsReport{Metric: "tokens"}
				for i := range tc.total {
					report.Models = append(report.Models, usage.StatsDimension{Name: fmt.Sprintf("model-%d", i)})
				}
				state := newUsageViewerState(report, nil, nil)
				state.section = usageViewerModels
				state.refresh()
				var out strings.Builder
				if err := renderUsageStatsViewer(&out, 110, 24, state, usageTextPrimitives{}); err != nil {
					t.Fatal(err)
				}
				requireQuantityText(t, stripStatsANSI(out.String()), tc.page)
			})
		})
	}
}

func TestCLIQuantityTextWatch(t *testing.T) {
	for _, test := range []struct{ domain, singular, plural string }{
		{"usage", "usage record", "usage records"},
		{"extension", "extension inventory entry", "extension inventory entries"},
	} {
		t.Run(test.domain, func(t *testing.T) {
			var out strings.Builder
			for _, count := range []int{1, 2} {
				if err := renderWatchText(&out, watch.Event{Type: "scan_completed", Domain: test.domain, Changes: count}); err != nil {
					t.Fatal(err)
				}
			}
			requireQuantityText(t, out.String(), "1 "+test.singular+" changed.")
			requireQuantityText(t, out.String(), "2 "+test.plural+" changed.")
		})
	}
}
