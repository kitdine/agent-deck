package session

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
)

func (f *publicationFixture) sourcePlan(captured []ingest.Source) SourcePlan {
	f.t.Helper()
	plan, err := PlanSources(f.ctx, f.db.DB, f.home, captured)
	if err != nil {
		f.t.Fatal(err)
	}
	return plan
}

func TestSessionPlanDomainInvalidationAndFactRepair(t *testing.T) {
	f := newPublicationFixture(t)
	captured := f.accept("session-plan")
	if _, err := f.db.DB.Exec("UPDATE session_metadata SET record_facts=0 WHERE source_path=?", f.b); err != nil {
		t.Fatal(err)
	}
	plan := f.sourcePlan(captured)
	if !plan.Reusable[f.a] || !plan.Reusable[f.b] || len(plan.NeedsScan) != 0 || len(plan.Deferred) != 0 || len(plan.FactRepairs) != 1 || !plan.FactRepairs[f.b] {
		t.Fatalf("repair-only plan %+v", plan)
	}
	if _, err := f.db.DB.Exec("UPDATE session_sources SET parser_version=0 WHERE source_path=?", f.a); err != nil {
		t.Fatal(err)
	}
	plan = f.sourcePlan(captured)
	if len(plan.NeedsScan) != 1 || !plan.NeedsScan[f.a] || len(plan.Reusable) != 1 || !plan.Reusable[f.b] || !plan.FactRepairs[f.b] {
		t.Fatalf("session parser invalidation %+v", plan)
	}
}

func TestSessionPlanIncompleteProof(t *testing.T) {
	for _, column := range []string{"changed_at", "cursor"} {
		t.Run(column, func(t *testing.T) {
			f := newPublicationFixture(t)
			captured := f.accept("session-plan")
			if _, err := f.db.DB.Exec("UPDATE session_sources SET "+column+"=0 WHERE source_path=?", f.a); err != nil {
				t.Fatal(err)
			}
			for i := range captured {
				if captured[i].Path == f.a && column == "changed_at" {
					captured[i].ChangedAt = 0
				}
			}
			plan := f.sourcePlan(captured)
			if !plan.NeedsScan[f.a] || plan.Reusable[f.a] || !plan.Reusable[f.b] {
				t.Fatalf("incomplete proof %+v", plan)
			}
			paths, err := sessionSources(f.home, captured)
			if err != nil {
				t.Fatal(err)
			}
			for _, src := range paths {
				if src.path == f.a {
					window, needed, err := plannedReadRange(f.ctx, f.db.DB, src)
					if err != nil || !needed || window.Start != 0 || window.End != src.size {
						t.Fatalf("read %+v needed=%v err=%v", window, needed, err)
					}
				}
			}
		})
	}
}

func TestSessionPlanLateRewrite(t *testing.T) {
	f := newPublicationFixture(t)
	captured := f.accept("session-plan")
	info, err := os.Stat(f.a)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(f.a)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(f.a, bytes.Replace(body, []byte("original"), []byte("modified"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(f.a, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	plan := f.sourcePlan(captured)
	if !errors.Is(plan.Deferred[f.a], ingest.ErrSourceChanged) || plan.Reusable[f.a] || plan.NeedsScan[f.a] || !plan.Reusable[f.b] {
		t.Fatalf("late rewrite %+v", plan)
	}
}

func TestSessionPlanGlobalUnreadablePaths(t *testing.T) {
	f := newPublicationFixture(t)
	captured := f.accept("session-plan")
	dir := filepath.Dir(f.a)
	unreadable := ingest.Source{Client: "codex", Path: dir, ReadError: os.ErrPermission}
	plan := f.sourcePlan([]ingest.Source{unreadable})
	if !plan.UnreadablePaths[dir] || !errors.Is(plan.Deferred[dir], os.ErrPermission) || !plan.Unobserved[f.a] || !plan.Unobserved[f.b] {
		t.Fatalf("unreadable %+v", plan)
	}
	if ingest.SourceGone("codex", f.a, plan.UnreadablePaths, func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }) {
		t.Fatal("unreadable parent allowed removal")
	}
	empty := f.sourcePlan(nil)
	if len(empty.Unobserved) != len(captured) || len(empty.Reusable) != 0 {
		t.Fatalf("empty capture rediscovered sources %+v", empty)
	}
}

type planViewCounter struct {
	*sql.DB
	reads int
}

func (c *planViewCounter) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if strings.Contains(query, "session_documents") {
		c.reads++
	}
	return c.DB.QueryContext(ctx, query, args...)
}

func TestSessionPlanNativeTornTail(t *testing.T) {
	f := newSessionProofFixture(t, platform.AntigravityPrimaryLog)
	line := proofStep(2, "Beta")
	split := len(line) / 2
	fixture.Append(t, f.path, line[:split])
	f.scan(t, false)
	src := f.source(t)
	var cursor int64
	if err := f.index.DB.QueryRow("SELECT cursor FROM session_sources WHERE source_path=?", src.Path).Scan(&cursor); err != nil || cursor <= 0 || cursor != src.Size-int64(split) {
		t.Fatalf("expected cursor before torn tail, cursor=%d size=%d err=%v", cursor, src.Size, err)
	}
	planFor := func(s ingest.Source) SourcePlan {
		t.Helper()
		plan, err := PlanSources(t.Context(), f.index.DB, f.home, []ingest.Source{s})
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	plan := planFor(src)
	if unchanged, err := PreparedSourcesUnchanged(t.Context(), f.index.DB, f.home, []ingest.Source{src}); err != nil || unchanged {
		t.Fatalf("torn tail certified as complete: unchanged=%v err=%v", unchanged, err)
	}
	if !plan.Reusable[src.Path] || plan.NeedsScan[src.Path] {
		t.Errorf("unchanged tail %+v", plan)
	}
	paths, err := sessionSources(f.home, []ingest.Source{src})
	if err != nil {
		t.Fatal(err)
	}
	counter := &planViewCounter{DB: f.index.DB}
	result, err := scanMode(t.Context(), counter, paths, nil, func(batch []source, each func(bool, int)) error {
		return scanSources(t.Context(), f.index.DB, batch, f.options, each, f.home)
	}, func(map[string]bool) error { return nil }, true, true)
	if err != nil || result.Skipped != 1 || counter.reads != 0 {
		t.Errorf("repeat scan %+v document queries=%d err=%v", result, counter.reads, err)
	}
	fixture.Append(t, f.path, line[split:])
	if stale := planFor(src); stale.Deferred[src.Path] == nil {
		t.Fatalf("old capture after append not deferred: %+v", stale)
	}
	fresh := f.source(t)
	plan = planFor(fresh)
	if !plan.NeedsScan[fresh.Path] || plan.Reusable[fresh.Path] {
		t.Fatalf("completed line %+v", plan)
	}
	f.scan(t, false)
	f.search(t, "Beta", 1)
}

func TestSessionPlanGrowthAfterCapture(t *testing.T) {
	f := newPublicationFixture(t)
	captured := f.accept("growth")
	f.appendTo(f.a, "later")
	plan := f.sourcePlan(captured)
	if plan.Reusable[f.a] || !plan.NeedsScan[f.a] || !plan.Reusable[f.b] {
		t.Fatalf("unproven growth %+v", plan)
	}
}

func TestSessionPlanCompressedReuse(t *testing.T) {
	f := newPublicationFixture(t)
	path := filepath.Join(filepath.Dir(f.a), "c.jsonl")
	writeSessionRollout(t, path+".zst", `{"type":"session_meta","payload":{"session_id":"c"}}`+"\n"+publicationLine("cbody"))
	if _, err := Scan(f.ctx, f.db.DB, f.home); err != nil {
		t.Fatal(err)
	}
	captured, err := ingest.Discover(f.home)
	if err != nil {
		t.Fatal(err)
	}
	var cursor, size int64
	if err = f.db.DB.QueryRow("SELECT cursor,size FROM session_sources WHERE source_path=?", path).Scan(&cursor, &size); err != nil || cursor == size {
		t.Fatalf("compressed cursor=%d size=%d err=%v", cursor, size, err)
	}
	plan := f.sourcePlan(captured)
	if !plan.Reusable[path] || plan.NeedsScan[path] {
		t.Fatalf("unchanged compressed source %+v", plan)
	}
}
