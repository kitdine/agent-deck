package desktop

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/sessionorigin"
)

func TestResidentReadSessionScope(t *testing.T) {
	s := scopeService(t, widgetBatchState(t))
	ctx := t.Context()
	clockReads := 0
	s.Now = func() time.Time {
		clockReads++
		return fixtureNow.AddDate(0, 0, 1)
	}
	request := SessionScopeRequest{
		Scope: "auxiliary", Client: "all", Period: "today", RecentLimit: 1,
		AsOf: fixtureNow.In(time.FixedZone("fixture", -7*60*60)),
	}
	var baseline SessionScopeBatch
	checkResidentReadEffects(t, s.StateRoot, 0, func() {
		var err error
		baseline, err = s.SessionScopeBatch(ctx, request)
		if err != nil || len(baseline.Views) != 12 || baseline.Views[0].GenerationID == nil {
			t.Fatalf("first view did not establish a generation: count=%d err=%v", len(baseline.Views), err)
		}
		generation, asOf := *baseline.Views[0].GenerationID, fixtureNow.Format(time.RFC3339Nano)
		for i, view := range baseline.Views {
			if !view.Available || view.Selection == nil || view.GenerationID == nil || *view.GenerationID != generation ||
				view.GeneratedAt == nil || *view.GeneratedAt != asOf || len(view.Recent) > request.RecentLimit {
				t.Fatalf("batch view %d lost its generation, instant or limit: %+v", i, view)
			}
			single := request
			single.Client, single.Period, single.GenerationID = view.Selection.Client, view.Selection.Period, generation
			got, err := s.SessionScopeView(ctx, single)
			if err != nil || !reflect.DeepEqual(got, view) {
				t.Fatalf("view %d differs from its pinned single read: %v", i, err)
			}
		}
		if clockReads != 0 {
			t.Errorf("explicit asOf sampled the clock %d times", clockReads)
		}
		unpinnedTime := request
		unpinnedTime.AsOf = time.Time{}
		current, err := s.SessionScopeBatch(ctx, unpinnedTime)
		if err != nil || len(current.Views) != 12 || clockReads != 1 {
			t.Fatalf("default batch clock reads=%d, views=%d, err=%v", clockReads, len(current.Views), err)
		}
		wantTime := fixtureNow.AddDate(0, 0, 1).Format(time.RFC3339Nano)
		for i, view := range current.Views {
			if view.GeneratedAt == nil || *view.GeneratedAt != wantTime {
				t.Fatalf("view %d did not share the default instant: %+v", i, view)
			}
		}
		invalid := request
		invalid.RecentLimit = MaxRecentLimit + 1
		if _, err := s.SessionScopeView(ctx, invalid); !errors.Is(err, ErrInvalidSessionScope) {
			t.Fatalf("invalid single: %v", err)
		}
		if _, err := s.SessionScopeBatch(ctx, invalid); !errors.Is(err, ErrInvalidSessionScope) {
			t.Fatalf("invalid batch: %v", err)
		}
	})

	t.Run("cross_generation", func(t *testing.T) {
		const moveAt = 4
		sessionScopeBatchObserver = func(index int) {
			if index == moveAt {
				setDefaultScope(t, s.StateRoot, "all")
			}
		}
		t.Cleanup(func() { sessionScopeBatchObserver = nil })
		got, err := s.SessionScopeBatch(t.Context(), request)
		if err != nil || len(got.Views) != len(baseline.Views) {
			t.Fatalf("moved batch: %d views, %v", len(got.Views), err)
		}
		if !reflect.DeepEqual(got.Views[:moveAt], baseline.Views[:moveAt]) {
			t.Fatal("batch discarded or changed views verified before the generation moved")
		}
		assertUnavailable := func(view SessionScopeView) {
			t.Helper()
			if view.Available || view.GenerationID != nil || view.Counts != nil || len(view.Recent) != 0 ||
				view.Reason == nil || *view.Reason != sessionorigin.PublicationReasonGenerationUnavailable {
				t.Fatalf("expected generation_unavailable, got %+v", view)
			}
		}
		for _, view := range got.Views[moveAt:] {
			assertUnavailable(view)
		}
		request.GenerationID = *baseline.Views[0].GenerationID
		pinned, err := s.SessionScopeView(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		assertUnavailable(pinned)
	})
}
