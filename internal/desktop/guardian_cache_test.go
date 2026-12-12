package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// The same old-writer dispute as usage.writeGuardianDispute, plus an
// independent root. Both scanners consume ordinary, complete JSONL lines.
func desktopGuardianSources(t *testing.T, s Service) func(bool) {
	t.Helper()
	dir := filepath.Join(s.Home, ".codex", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, lines ...string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const parent = "8199b283-4635-4e6a-acb0-be35e3af2601"
	const child = "8199b283-4635-4e6a-acb0-be35e3af2602"
	const other = "8199b283-4635-4e6a-acb0-be35e3af2603"
	record := func(kind, payload string) string {
		return `{"timestamp":"2026-10-12T10:00:00Z","type":"` + kind + `","payload":` + payload + `}`
	}
	meta := func(id, root, extra string) string {
		return record("session_meta", `{"id":"`+id+`","session_id":"`+root+`","timestamp":"2026-10-12T10:00:00Z","cli_version":"0.220.0"`+extra+`}`)
	}
	tokens := func(n int) string {
		return fmt.Sprintf(`{"input_tokens":%d,"cached_input_tokens":10,"cache_write_input_tokens":0,"output_tokens":10,"reasoning_output_tokens":0,"total_tokens":%d}`, n, n+10)
	}
	execution := func(n int) string {
		return record("token_usage_record", `{"thread_id":"`+child+`","session_id":"`+parent+`","turn_id":"execution-turn","root_turn_id":"origin","response_id":"response","model":"gpt-5.4","usage":`+tokens(n)+`,"thread_token_usage":null}`)
	}
	write("executor", meta(child, parent, `,"parent_thread_id":"`+parent+`","thread_source":"guardian_review","source":{"subagent":{"other":"guardian"}}`),
		record("event_msg", `{"type":"task_started","turn_id":"execution-turn"}`),
		record("turn_context", `{"turn_id":"execution-turn","root_turn_id":"origin","model":"gpt-5.4"}`),
		record("event_msg", `{"type":"user_message","message":"review this change"}`),
		record("event_msg", `{"type":"agent_message","message":"reviewed"}`), execution(100), execution(200))
	write("independent", meta(other, other, ""), record("turn_context", `{"turn_id":"own","root_turn_id":"own","model":"gpt-5.4"}`),
		record("event_msg", `{"type":"user_message","message":"fix the crash"}`),
		record("event_msg", `{"type":"agent_message","message":"fixed"}`),
		record("token_usage_record", `{"thread_id":"`+other+`","session_id":"`+other+`","turn_id":"own","root_turn_id":"own","response_id":"own","model":"gpt-5.4","usage":`+tokens(42)+`}`))
	request := func(present bool) {
		lines := []string{meta(parent, parent, "")}
		if present {
			lines = append(lines, record("event_msg", `{"type":"raw_response_completed","response_id":"response","guardian":{"parent_turn_id":"origin","model":"gpt-5.4","incomplete_error":true},"token_usage":`+tokens(200)+`}`))
		}
		write("requester", lines...)
	}
	request(true)
	return request
}

// Until the coordinated cutover the default reader still counts the old
// winner. A partial serving publication must not make it newly visible.
func checkDefaultDailyPublication(t *testing.T, service Service, request Request, coverage store.SourceCoverage) {
	t.Helper()
	ctx := t.Context()
	for _, cached := range []bool{false, true} {
		if cached {
			if err := service.PublishDerivedSnapshotCache(ctx, WireVersion); err != nil {
				t.Fatal(err)
			}
		}
		result, err := service.Build(ctx, request)
		u := result.Snapshot.Usage
		if err != nil || result.usageErr != nil || result.DerivedCacheHit != cached || !u.Available ||
			len(u.Presentation.Scopes) == 0 || slices.Contains(u.Warnings, treeConflictWarning) {
			t.Fatalf("default build: hit=%t warnings=%v err=%v/%v", result.DerivedCacheHit, u.Warnings, err, result.usageErr)
		}
		all := u.Presentation.Scopes[0]
		if len(all.Periods.Items) != 3 || slices.ContainsFunc(all.Periods.Items, func(p usage.PresentationPeriod) bool {
			return p.Totals.Events != 0
		}) {
			t.Fatal("expected three empty short periods")
		}
		i := slices.IndexFunc(all.Daily.Items, func(d usage.PresentationDailyItem) bool { return d.Date == "2026-10-12" })
		if i < 0 || all.Daily.Items[i].Value.Events != 2 || all.Daily.Items[i].Value.Tokens != 262 {
			t.Fatalf("default build no longer exercises the old winner (hit=%t)", cached)
		}
	}
	published, err := service.PublishServingSnapshot(ctx, request, false)
	if err != nil {
		t.Fatal(err)
	}
	read, err := service.ReadServingSnapshot(ctx)
	if err != nil || !read.Header.SessionPrepared || read.Header.PublicationID == "" || read.Header.PublicationID != published.Header.PublicationID ||
		read.Header.UsageCoverage != coverage || !read.Payload.Partial || !slices.Contains(read.Payload.Warnings, "source_coverage_partial") {
		t.Fatalf("expected the same partial publication: %+v %v", read.Header, err)
	}
	u := read.Payload.Data.Usage
	if u.Available || len(u.Presentation.Scopes) != 0 || read.Payload.Data.Pricing != nil || published.Payload.Data.Usage.Available {
		var events, tokens int64
		for _, scope := range u.Presentation.Scopes {
			if scope.Client == "all" {
				for _, day := range scope.Daily.Items {
					events += day.Value.Events
					tokens += day.Value.Tokens
				}
			}
		}
		var known string
		if p := read.Payload.Data.Pricing; p != nil && len(p.Scopes) > 0 && len(p.Scopes[0].Daily) == 1 {
			_, _, known = p.Scopes[0].Daily[0].Pricing.DisplayAPI()
		}
		t.Fatalf("default publication exposed unchecked history: coverage=%s %d/%d events=%d tokens=%d known=%s warnings=%v/%v",
			coverage.State, coverage.Committed, coverage.Sources, events, tokens, known, read.Payload.Warnings, u.Warnings)
	}
}

func testGuardianCommittedDailyHistory(t *testing.T, partial bool) {
	ctx := t.Context()
	service, core, sessions := newServingFixture(t)
	s := checkedDesktop{service}
	request := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
	// Even an empty full report supplies a calendar of placeholder days.
	empty, err := s.build(ctx, request, false)
	if err != nil || empty.usageErr != nil || empty.Snapshot.Usage.Available || empty.Snapshot.Pricing != nil ||
		!slices.Contains(empty.Warnings, "source_coverage_unknown") {
		t.Fatalf("empty incomplete report: available=%t err=%v/%v", empty.Snapshot.Usage.Available, err, empty.usageErr)
	}

	desktopGuardianSources(t, service)
	from, to := localDay(service.now(), service.location())
	s.Now = func() time.Time { return service.now().AddDate(0, 0, 31) }
	writer := usage.New(core, s.Home)
	writer.Now = service.Now
	warning := "source_coverage_unknown"
	if partial {
		// The inventory captures a fourth rollout mid-record. Only its
		// complete prefix can be committed by the normal scanner.
		path := filepath.Join(s.Home, ".codex", "sessions", "writing.jsonl")
		lines := `{"timestamp":"2026-11-12T09:00:00Z","type":"session_meta","payload":{"id":"8199b283-4635-4e6a-acb0-be35e3af2604"}}
{"timestamp":"2026-11-12T09:00:01Z","type":"turn_context","payload":`
		if err := os.WriteFile(path, []byte(lines), 0600); err != nil {
			t.Fatal(err)
		}
		writer.Now = s.Now
		warning = "source_coverage_partial"
	}
	if err := writer.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	inventory, err := writer.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if partial {
		generation, err := core.DerivedSnapshotGeneration(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var sources []store.InventorySource
		for _, entry := range inventory.Entries {
			sources = append(sources, store.InventorySource{Path: entry.Path, Identity: entry.Identity, End: entry.Size})
		}
		writer.CoverageInventoryID = "daily"
		if err := core.AcceptInventory(ctx, writer.CoverageInventoryID, generation.Epoch, sources, s.now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := writer.ScanInventory(ctx, inventory); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Scan(ctx, sessions.DB, s.Home); err != nil {
		t.Fatal(err)
	}
	if partial {
		if err := core.FinishInventory(ctx, writer.CoverageInventoryID, "complete"); !errors.Is(err, store.ErrCoverageIncomplete) {
			t.Fatalf("expected an unfinished record: %v", err)
		}
		if err := core.FinishInventory(ctx, writer.CoverageInventoryID, "partial"); err != nil {
			t.Fatal(err)
		}
	}
	coverage, err := core.ReadSourceCoverage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if partial {
		if coverage.State != "partial" || coverage.Sources != 4 || coverage.Committed != 3 || coverage.InventoryID != writer.CoverageInventoryID {
			t.Fatalf("unexpected coverage: %+v", coverage)
		}
		checkDefaultDailyPublication(t, s.Service, request, coverage)
	}
	const date = "2026-10-12"
	var projected usage.PresentationReport
	err = writer.ReadPresentation(ctx, s.now(), s.location(), false, false, func(r *usage.ReportSnapshot, report usage.PresentationReport) error {
		day, err := r.SummaryRange(ctx, from, to)
		if err != nil {
			return err
		}
		if day.Counts["events"] != 1 || day.Tokens["input_tokens"] != 42 || day.Tokens["output_tokens"] != 10 {
			t.Fatalf("independent call: counts=%v tokens=%v", day.Counts, day.Tokens)
		}
		projected = report
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	all := projected.Scopes[0]
	for _, period := range all.Periods.Items {
		if period.Totals.Events != 0 {
			t.Fatalf("history unexpectedly in %s", period.Period)
		}
	}
	days := all.Daily.Items
	i := slices.IndexFunc(days, func(d usage.PresentationDailyItem) bool { return d.Date == date })
	prices := projected.RequestPricing.Scopes[0].Daily
	if len(days) != 90 || i < 0 || days[i].Value.Events != 1 || days[i].Value.Tokens != 52 ||
		len(prices) != 1 || prices[0].Key != date || prices[0].Pricing == nil {
		t.Fatalf("incomplete daily projection: days=%d index=%d prices=%v", len(days), i, prices)
	}
	if _, _, amount := prices[0].Pricing.DisplayAPI(); amount != "0.000232500" {
		t.Fatalf("independent daily price: %q", amount)
	}
	check := func(label string, data Snapshot, warnings []string) {
		t.Helper()
		u := data.Usage
		if !u.Available || len(u.Presentation.Scopes) == 0 || data.Pricing == nil ||
			!slices.Contains(warnings, warning) || !slices.Contains(u.Warnings, treeConflictWarning) {
			t.Fatalf("%s: available=%t scopes=%d pricing=%t warnings=%v/%v", label, u.Available, len(u.Presentation.Scopes), data.Pricing != nil, warnings, u.Warnings)
		}
		want, err := json.Marshal(prices)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(data.Pricing.Scopes[0].Daily)
		if err != nil || !bytes.Equal(got, want) || !reflect.DeepEqual(u.Presentation.Scopes[0].Daily, all.Daily) {
			t.Fatalf("%s: daily history or price differs from the committed projection: %v", label, err)
		}
	}
	direct, err := s.build(ctx, request, false)
	if err != nil || direct.usageErr != nil || direct.DerivedCacheHit || direct.coverage != coverage {
		t.Fatalf("direct read: %v/%v hit=%t", err, direct.usageErr, direct.DerivedCacheHit)
	}
	check("direct", direct.Snapshot, direct.Warnings)
	today, err := s.readOrBootstrap(ctx, request)
	if err != nil || today.Header.SessionPrepared || today.Header.UsageCoverage != coverage || !slices.Contains(today.Payload.Warnings, warning) ||
		today.Payload.Data.Usage.Available || today.Payload.Data.Pricing != nil ||
		len(today.Payload.Data.Usage.Presentation.Scopes) != 0 || slices.Contains(today.Payload.Data.Usage.Warnings, treeConflictWarning) {
		t.Fatalf("today-only fallback retained history: %v %+v", err, today.Header)
	}
	if err := s.publishDerived(ctx, WireVersion); err != nil {
		t.Fatal(err)
	}
	hit, err := s.build(ctx, request, false)
	if err != nil || !hit.DerivedCacheHit || hit.coverage != coverage {
		t.Fatalf("derived cache miss: %v", err)
	}
	check("derived", hit.Snapshot, hit.Warnings)
	published, err := s.prepareServing(ctx, request, false, true)
	if err != nil {
		t.Fatal(err)
	}
	cached, err := s.readOrBootstrap(ctx, request)
	if err != nil || !cached.Header.SessionPrepared || cached.Header.UsageCoverage != coverage ||
		cached.Header.PublicationID == "" || cached.Header.PublicationID != published.Header.PublicationID {
		t.Fatalf("serving cache miss: %v", err)
	}
	check("serving", cached.Payload.Data, cached.Payload.Warnings)
}

func TestGuardianCacheReadParity(t *testing.T) {
	t.Run("committed daily history", func(t *testing.T) { testGuardianCommittedDailyHistory(t, false) })
	t.Run("partial daily publication", func(t *testing.T) { testGuardianCommittedDailyHistory(t, true) })
	ctx := t.Context()
	request := Request{WireVersion: WireVersion, RecentLimit: DefaultRecentLimit}
	t.Run("legacy winner, proof, withdrawal and recovery", func(t *testing.T) {
		service, core, sessions := newServingFixture(t)
		s := checkedDesktop{service}
		writeRequest := desktopGuardianSources(t, service)
		writer := usage.New(core, s.Home)
		writer.Now = s.Now
		if err := writer.ImportBundledCatalog(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := session.Scan(ctx, sessions.DB, s.Home); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		activityEvents := func(data Snapshot) int64 {
			t.Helper()
			view := data.SessionScopeView
			if view == nil || !view.Available || view.Selection == nil || view.Selection.Scope != "work" ||
				!view.WorkSignals.Activity.Available || len(view.WorkSignals.Activity.Items) != 1 {
				t.Fatalf("missing default activity: %+v", view)
			}
			var n int64
			for _, kind := range view.WorkSignals.Activity.Items[0].Kinds {
				n += kind.Events
			}
			return n
		}
		if err := service.PublishDerivedSnapshotCache(ctx, WireVersion); err != nil {
			t.Fatal(err)
		}
		legacy, err := service.PublishServingSnapshot(ctx, request, false)
		if err != nil || legacy.Payload.Data.Usage.Tokens["input_tokens"] != 242 || slices.Contains(legacy.Payload.Data.Usage.Warnings, treeConflictWarning) {
			t.Fatalf("pre-evidence publication: %v %v", legacy.Payload.Data.Usage.Tokens, err)
		}
		if got := activityEvents(legacy.Payload.Data); got != 2 {
			t.Fatalf("expected the legacy scope to include both classified calls, got %d", got)
		}
		scan := func() {
			t.Helper()
			inv, err := writer.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			round, err := writer.BeginGuardianRound(ctx, inv)
			if err != nil {
				t.Fatal(err)
			}
			if err := round.ScanBatch(ctx, writer, inv); err != nil {
				t.Fatal(err)
			}
			if _, err := round.FinalizeInventory(ctx); err != nil || round.Pending() {
				t.Fatalf("incomplete evidence scan: %v", err)
			}
		}
		contents := func(path string) []byte {
			t.Helper()
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		// Compare the actual public representation (including pricing,
		// all client scopes and the root denominators), not private fields.
		public := func(data Snapshot) []byte {
			t.Helper()
			b, err := json.Marshal([]any{data.Usage, data.Pricing, data.Sessions.WorkSignals, data.SessionScopeView})
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		validate := func(label string, data Snapshot, input, count int64, conflict bool) {
			t.Helper()
			u := data.Usage
			if !u.Available || u.Tokens["input_tokens"] != input || u.Counts["events"] != count ||
				slices.Contains(u.Warnings, treeConflictWarning) != conflict || data.Pricing == nil || len(u.Presentation.Scopes) == 0 {
				t.Fatalf("%s: tokens=%v counts=%v warnings=%v", label, u.Tokens, u.Counts, u.Warnings)
			}
			totals := u.Presentation.Scopes[0].Periods.Items[0].Totals
			price := data.Pricing.Scopes[0].Periods[0].Pricing
			if totals.InputTokens != input || totals.Sessions != count || price == nil || price.APIEquivalent.KnownAmount == nil ||
				*price.APIEquivalent.KnownAmount == "0.000000000" {
				t.Fatalf("%s: roots, metering or cost: %+v", label, totals)
			}
		}
		check := func(label string, input, count int64, conflict bool) ServingSnapshot {
			t.Helper()
			derived, serving := s.derivedSnapshotCachePath(), filepath.Join(s.StateRoot, servingFilename)
			a, b := contents(derived), contents(serving)
			before, err := s.publicationInputs(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.readServing(ctx); !errors.Is(err, ErrServingInvalid) {
				t.Fatalf("%s: outdated serving data not rejected: %v", label, err)
			}
			direct, err := s.build(ctx, request, false)
			if err != nil || direct.DerivedCacheHit || direct.usageErr != nil || !slices.Contains(direct.Warnings, "source_coverage_unknown") {
				t.Fatalf("%s: expected stored-only miss: %v %v %v", label, err, direct.usageErr, direct.Warnings)
			}
			validate(label, direct.Snapshot, input, count, conflict)
			if got := activityEvents(direct.Snapshot); got != count {
				t.Fatalf("%s: selected activity includes %d events, want %d", label, got, count)
			}
			selection := s.defaultSignalSelection(ctx, core, s.now())
			if selection == nil {
				t.Fatal("default selection unavailable")
			}
			window := desktopPeriodRanges(s.now(), s.location())[0]
			signals := s.readScopeSignals(ctx, core, s.now(), window, "all", selection.SessionFilter())
			if !reflect.DeepEqual(signals, direct.Snapshot.SessionScopeView.WorkSignals) {
				t.Fatalf("%s: standalone selection differs from the report", label)
			}
			// A single-client query takes the non-batched activity path.
			// Codex omits the workflow subcategory, so compare to its own
			// batch item rather than the all-client subcategory list.
			one := s.readScopeSignals(ctx, core, s.now(), window, "codex", selection.SessionFilter())
			items := direct.Snapshot.Sessions.WorkSignals.Activity.Items
			i := slices.IndexFunc(items, func(item WorkSignalActivityItem) bool {
				return item.Client == "codex" && item.Period == window.name
			})
			if i < 0 || len(one.Activity.Items) != 1 || !reflect.DeepEqual(one.Activity.Items[0], items[i]) {
				t.Fatalf("%s: client scope differs from its batch item: %+v", label, one.Activity)
			}
			for j, kind := range one.Activity.Items[0].Kinds {
				all := signals.Activity.Items[0].Kinds[j]
				if kind.Kind != all.Kind || kind.Events != all.Events || kind.Cost != all.Cost {
					t.Fatalf("%s: client activity %+v differs from %+v in a Codex-only report", label, kind, all)
				}
			}
			today, err := s.buildToday(ctx)
			if err != nil {
				t.Fatal(err)
			}
			validate(label, today.Snapshot, input, count, conflict)
			boot, err := s.readOrBootstrap(ctx, request)
			if err != nil || boot.Header.SessionPrepared || boot.Header.UsageCoverage != today.coverage ||
				!bytes.Equal(public(boot.Payload.Data), public(today.Snapshot)) || !slices.Contains(boot.Payload.Warnings, "source_coverage_unknown") {
				t.Fatalf("%s: fallback differs from today: %+v %v", label, boot.Header, err)
			}
			after, err := s.publicationInputs(ctx)
			if err != nil || *before != *after || !bytes.Equal(a, contents(derived)) || !bytes.Equal(b, contents(serving)) {
				t.Fatalf("%s: read-only fallback changed state: %v", label, err)
			}
			if err := s.publishDerived(ctx, WireVersion); err != nil {
				t.Fatal(err)
			}
			hit, err := s.build(ctx, request, false)
			if err != nil || !hit.DerivedCacheHit || !bytes.Equal(public(hit.Snapshot), public(direct.Snapshot)) ||
				!slices.Equal(hit.Warnings, direct.Warnings) || direct.coverage != hit.coverage {
				t.Fatalf("%s: derived hit=%t warnings=%v vs %v err=%v", label, hit.DerivedCacheHit, hit.Warnings, direct.Warnings, err)
			}
			published, err := s.prepareServing(ctx, request, false, true)
			if err != nil {
				t.Fatal(err)
			}
			cached, err := s.readOrBootstrap(ctx, request)
			if err != nil || !cached.Header.SessionPrepared || cached.Header != published.Header || cached.Header.UsageCoverage != direct.coverage ||
				!bytes.Equal(public(cached.Payload.Data), public(direct.Snapshot)) || !slices.Equal(cached.Payload.Warnings, published.Payload.Warnings) {
				t.Fatalf("%s: serving hit differs: %+v %v", label, cached.Header, err)
			}
			return cached
		}
		check("unproved legacy 200", 42, 1, true)
		scan()
		check("confirmed", 242, 2, false)
		writeRequest(false)
		scan()
		gap := check("withdrawn", 42, 1, true)
		writeRequest(true)
		unchanged, err := s.readOrBootstrap(ctx, request)
		if err != nil || unchanged.Header != gap.Header || !bytes.Equal(public(unchanged.Payload.Data), public(gap.Payload.Data)) {
			t.Fatal("an uncommitted file changed the stored answer")
		}
		scan()
		check("recovered", 242, 2, false)
		// Both classified calls belonged to Work. Changing the default
		// must replace the scoped signals without narrowing usage.
		setDefaultScope(t, s.StateRoot, "auxiliary")
		if _, err := s.readServing(ctx); !errors.Is(err, ErrServingInvalid) {
			t.Fatalf("accepted an obsolete session selection: %v", err)
		}
		aux, err := s.build(ctx, request, false)
		if err != nil || aux.DerivedCacheHit || aux.usageErr != nil {
			t.Fatalf("scope change did not invalidate the derived report: %v %v", err, aux.usageErr)
		}
		validate("auxiliary", aux.Snapshot, 242, 2, false)
		view := aux.Snapshot.SessionScopeView
		if view == nil || !view.Available || view.Selection == nil || view.Selection.Scope != "auxiliary" ||
			view.WorkSignals.Activity.Available || len(view.WorkSignals.Activity.Items) != 0 {
			t.Fatalf("previous activity leaked into an empty scope: %+v", view)
		}
	})
	t.Run("coverage completion and independent epochs", func(t *testing.T) {
		service, core, sessions := newServingFixture(t)
		s := checkedDesktop{service}
		seedServingUsage(t, service, core)
		writer := usage.New(core, s.Home)
		inv, err := writer.Inventory(ctx)
		if err != nil || len(inv.Entries) != 1 {
			t.Fatalf("inventory: %v", err)
		}
		g, err := store.ReadServingGeneration(ctx, s.StateRoot)
		if err != nil {
			t.Fatal(err)
		}
		entry := inv.Entries[0]
		if err := core.AcceptInventory(ctx, "observed", g.CoreEpoch, []store.InventorySource{{Path: entry.Path, End: entry.Size, Identity: entry.Identity}}, s.now()); err != nil {
			t.Fatal(err)
		}
		writer.CoverageInventoryID = "observed"
		if _, err := writer.ScanInventory(ctx, inv); err != nil {
			t.Fatal(err)
		}
		publish := func() ServingSnapshot {
			t.Helper()
			if err := s.publishDerived(ctx, WireVersion); err != nil {
				t.Fatal(err)
			}
			p, err := s.prepareServing(ctx, request, false, true)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		miss := func() ServingSnapshot {
			t.Helper()
			r, err := s.build(ctx, request, false)
			if err != nil || r.DerivedCacheHit || r.Snapshot.Usage.Tokens["input_tokens"] != 21 {
				t.Fatalf("outdated derived cache: %t %v", r.DerivedCacheHit, err)
			}
			if _, err := s.readServing(ctx); !errors.Is(err, ErrServingInvalid) {
				t.Fatalf("outdated serving cache: %v", err)
			}
			p, err := s.readOrBootstrap(ctx, request)
			if err != nil || p.Header.UsageCoverage != r.coverage || p.Payload.Data.Usage.Tokens["input_tokens"] != 21 {
				t.Fatalf("bootstrap lost known usage or coverage: %+v %v", p.Header, err)
			}
			return p
		}
		pending := publish()
		if pending.Header.UsageCoverage.State != "partial" || pending.Header.UsageCoverage.Committed != 1 ||
			!slices.Contains(pending.Payload.Warnings, "source_coverage_partial") {
			t.Fatalf("pending coverage: %+v", pending.Header.UsageCoverage)
		}
		if err := core.FinishInventory(ctx, "observed", "complete"); err != nil {
			t.Fatal(err)
		}
		if next := miss(); next.Header.UsageCoverage.State != "complete" || slices.Contains(next.Payload.Warnings, "source_coverage_partial") {
			t.Fatalf("coverage-only completion: %+v", next.Header.UsageCoverage)
		}
		sources, err := ingest.Discover(s.Home)
		if err != nil || len(sources) != 1 {
			t.Fatalf("session inventory: %d sources, %v", len(sources), err)
		}
		source := sources[0]
		if err := sessions.AcceptInventory(ctx, "indexed", g.SessionEpoch, []store.InventorySource{{Path: source.Path, End: source.Size, Identity: source.Identity}}, s.now()); err != nil {
			t.Fatal(err)
		}
		if _, err := session.ScanWithOptions(ctx, sessions.DB, s.Home, session.ScanOptions{PreparedSources: sources, CoverageInventoryID: "indexed"}); err != nil {
			t.Fatal(err)
		}
		pending = publish()
		if pending.Header.SessionCoverage.State != "partial" || pending.Header.SessionCoverage.Committed != 1 ||
			!slices.Contains(pending.Payload.Warnings, "source_coverage_partial") {
			t.Fatalf("session coverage not pending: %+v", pending.Header.SessionCoverage)
		}
		if err := sessions.FinishInventory(ctx, "indexed", "complete"); err != nil {
			t.Fatal(err)
		}
		if next := miss(); next.Header.SessionCoverage.State != "complete" || next.Header.UsageCoverage != pending.Header.UsageCoverage ||
			next.Header.Generation.UsageRevision != pending.Header.Generation.UsageRevision || slices.Contains(next.Payload.Warnings, "source_coverage_partial") {
			t.Fatalf("session completion changed usage or retained partial coverage: %+v", next.Header)
		}
		publish()
		if _, err := store.MintSessionIndexEpoch(ctx, sessions.DB); err != nil {
			t.Fatal(err)
		}
		miss()
		publish()
		if err := core.MintDerivedSnapshotEpoch(ctx); err != nil {
			t.Fatal(err)
		}
		if next := miss(); next.Header.UsageCoverage.State != "unknown" {
			t.Fatal("coverage survived an epoch replacement")
		}
	})
}
