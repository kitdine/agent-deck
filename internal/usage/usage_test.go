package usage

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/activity"
	"github.com/kitdine/agent-deck/internal/store"
	"modernc.org/sqlite"
)

type queryCountingDriver struct {
	inner   driver.Driver
	queries *atomic.Int64
}

func (d *queryCountingDriver) Open(name string) (driver.Conn, error) {
	connection, err := d.inner.Open(name)
	if err != nil {
		return nil, err
	}
	return &queryCountingConn{Conn: connection, queries: d.queries}, nil
}

type queryCountingConn struct {
	driver.Conn
	queries *atomic.Int64
}

func (c *queryCountingConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, options)
}

func (c *queryCountingConn) Prepare(query string) (driver.Stmt, error) {
	statement, err := c.Conn.Prepare(query)
	if err != nil {
		return nil, err
	}
	return &queryCountingStmt{Stmt: statement, queries: c.queries}, nil
}

func (c *queryCountingConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	preparer, ok := c.Conn.(driver.ConnPrepareContext)
	if !ok {
		return c.Prepare(query)
	}
	statement, err := preparer.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return &queryCountingStmt{Stmt: statement, queries: c.queries}, nil
}

func (c *queryCountingConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	querier, ok := c.Conn.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	c.queries.Add(1)
	return querier.QueryContext(ctx, query, args)
}

type queryCountingStmt struct {
	driver.Stmt
	queries *atomic.Int64
}

func (s *queryCountingStmt) Query(args []driver.Value) (driver.Rows, error) {
	s.queries.Add(1)
	return s.Stmt.Query(args)
}

func (s *queryCountingStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	querier, ok := s.Stmt.(driver.StmtQueryContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	s.queries.Add(1)
	return querier.QueryContext(ctx, args)
}

func openQueryCountingStore(t *testing.T, path string) (*store.Store, *atomic.Int64) {
	t.Helper()
	queries := &atomic.Int64{}
	driverName := fmt.Sprintf("agentdeck-stats-query-count-%p", queries)
	sql.Register(driverName, &queryCountingDriver{inner: &sqlite.Driver{}, queries: queries})
	database, err := sql.Open(driverName, path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { database.Close() })
	return &store.Store{DB: database}, queries
}

func TestCalculateSeparatesCachedAndClaudeTTLComponents(t *testing.T) {
	openAI := modelPrice{Provider: "openai", Prices: map[string]string{"input": "2", "cached_input": "0.5", "output": "8"}}
	got, err := Calculate("codex", "gpt", map[string]int64{"input_tokens": 1000000, "cached_input_tokens": 400000, "output_tokens": 100000}, openAI, "2")
	if err != nil || *got.CatalogBaseCost != "2.200000000" || *got.ProviderCost != "4.400000000" {
		t.Fatalf("cost = %#v, %v", got, err)
	}
	claude := modelPrice{Provider: "anthropic", Prices: map[string]string{"input": "3", "output": "15", "cache_write_5m": "3.75", "cache_write_1h": "6", "cache_read": "0.3"}}
	got, err = Calculate("claude", "claude", map[string]int64{"input_tokens": 100000, "output_tokens": 10000, "cache_write_5m_tokens": 200000, "cache_write_1h_tokens": 300000, "cache_read_tokens": 400000}, claude, "0.5")
	if err != nil || *got.CatalogBaseCost != "3.120000000" || *got.ProviderCost != "1.560000000" {
		t.Fatalf("ttl cost = %#v, %v", got, err)
	}
	got, err = Calculate("claude", "claude", map[string]int64{"input_tokens": 100000, "output_tokens": 10000, "cache_creation_tokens": 200000}, claude, "0.5")
	if err != nil || got.CatalogBaseCost == nil || *got.CatalogBaseCost != "1.200000000" || got.ProviderCost == nil || *got.ProviderCost != "0.600000000" || len(got.Unpriced) != 0 || !reflect.DeepEqual(got.Warnings, []string{"defaulted 5m cache creation TTL"}) {
		t.Fatalf("defaulted cache creation cost = %#v, %v", got, err)
	}
	got, err = Calculate("claude", "claude", map[string]int64{"input_tokens": 100000, "output_tokens": 10000, "cache_creation_tokens": 200000, "cache_write_5m_tokens": 100000}, claude, "0.5")
	if err != nil || got.CatalogBaseCost != nil || got.KnownCatalogBaseCost != "0.825000000" || got.ProviderCost != nil || got.KnownProviderCost != "0.412500000" || !reflect.DeepEqual(got.Unpriced, []string{"cache_creation_tokens"}) || len(got.Warnings) != 0 {
		t.Fatalf("partial cache creation cost = %#v, %v", got, err)
	}
}

func TestSummarizeEventsDisclosesDefaultedCacheCreationTTL(t *testing.T) {
	prices := modelPrice{Provider: "anthropic", Prices: map[string]string{"input": "3", "output": "15", "cache_write_5m": "3.75"}}
	summary, err := summarizeEvents([]storedEvent{{Event: Event{Client: "claude", Model: "claude", Tokens: map[string]int64{"cache_creation_tokens": 200000}}}}, func(storedEvent) (eventAttribution, error) {
		return eventAttribution{price: prices, multiplier: "1", quality: "exact", reason: "exact_run", spendEligible: true}, nil
	})
	if err != nil || summary.CatalogBaseCost == nil || *summary.CatalogBaseCost != "0.750000000" || summary.ProviderCost == nil || *summary.ProviderCost != "0.750000000" || !reflect.DeepEqual(summary.Warnings, []string{"defaulted 5m cache creation TTL"}) || summary.Counts["priced"] != 1 || summary.Counts["unpriced"] != 0 {
		t.Fatalf("summary = %#v, %v", summary, err)
	}
}

func TestSummarizeEventsReportsReasonsAndSeparatesRealSpend(t *testing.T) {
	prices := modelPrice{Provider: "openai", Prices: map[string]string{"input": "1"}}
	events := []storedEvent{
		{Event: Event{Client: "codex", Model: "fixture", Tokens: map[string]int64{"input_tokens": 1000000}}},
		{Event: Event{Client: "codex", Model: "fixture", Tokens: map[string]int64{"input_tokens": 1000000}}},
		{Event: Event{Client: "codex", Model: "fixture", Tokens: map[string]int64{"input_tokens": 1000000}}},
	}
	attributions := []eventAttribution{
		{price: prices, multiplier: "1", quality: "exact", reason: "exact_run", spendEligible: true},
		{price: prices, multiplier: "1", quality: "unattributed", reason: "before_adoption"},
		{price: prices, multiplier: "1", quality: "estimated", reason: "ambiguous_route"},
	}
	index := 0
	summary, err := summarizeEvents(events, func(storedEvent) (eventAttribution, error) {
		attribution := attributions[index]
		index++
		return attribution, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if summary.CatalogBaseCost == nil || *summary.CatalogBaseCost != "3.000000000" ||
		summary.ProviderCost != nil || summary.KnownProviderCost == nil || *summary.KnownProviderCost != "1.000000000" ||
		summary.UnattributedCatalogBaseCost == nil || *summary.UnattributedCatalogBaseCost != "1.000000000" {
		t.Fatalf("summary cost boundary = %#v", summary)
	}
	wantReasons := map[string]int64{"exact_run": 1, "effective_route": 0, "ambiguous_route": 1, "timeline_snapshot": 0, "before_adoption": 1, "coverage_gap": 0}
	if !reflect.DeepEqual(summary.AttributionReasons, wantReasons) {
		t.Fatalf("attribution reasons = %#v, want %#v", summary.AttributionReasons, wantReasons)
	}

	unpriced, err := summarizeEvents([]storedEvent{{Event: Event{Client: "codex", Model: "fixture", Tokens: map[string]int64{"output_tokens": 1}}}}, func(storedEvent) (eventAttribution, error) {
		return eventAttribution{price: prices, multiplier: "1", quality: "unattributed", reason: "coverage_gap"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if unpriced.UnattributedCatalogBaseCost != nil || unpriced.AttributionReasons["coverage_gap"] != 1 {
		t.Fatalf("unpriced unattributed cost = %#v", unpriced)
	}
}

func TestAttributedAggregationPreservesPerEventPartialCost(t *testing.T) {
	prices := modelPrice{Provider: "anthropic", Prices: map[string]string{"input": "3"}}
	event := storedEvent{Event: Event{Client: "claude", Model: "fixture", Tokens: map[string]int64{"input_tokens": 100000, "output_tokens": 10000}}}
	attribution := eventAttribution{price: prices, multiplier: "0.5", spendEligible: true}
	result, err := calculateAttributedEvent(event, attribution)
	if err != nil {
		t.Fatal(err)
	}
	if result.ProviderCost != nil || result.KnownProviderCost != "0.150000000" {
		t.Fatalf("per-event partial provider cost = %#v", result)
	}
	aggregated := aggregateAttributedResult(result, attribution)
	if aggregated.ProviderCost != nil || aggregated.KnownProviderCost != "0.000000000" {
		t.Fatalf("aggregate partial provider summand = %#v", aggregated)
	}
}

func TestCalculateDefaultsCacheCreationTTLRegardlessOfModelSpelling(t *testing.T) {
	prices := modelPrice{Provider: "anthropic", Prices: map[string]string{"cache_write_5m": "3.75", "cache_write_1h": "6"}}
	var reference Result
	for index, model := range []string{"claude-opus-4.8", "claude-opus-4-8"} {
		got, err := Calculate("claude", model, map[string]int64{"cache_creation_tokens": 200000}, prices, "1")
		if err != nil || got.CatalogBaseCost == nil || *got.CatalogBaseCost != "0.750000000" || !reflect.DeepEqual(got.Warnings, []string{"defaulted 5m cache creation TTL"}) {
			t.Fatalf("defaulted %s = %#v, %v", model, got, err)
		}
		if index == 0 {
			reference = got
			continue
		}
		if *got.CatalogBaseCost != *reference.CatalogBaseCost || *got.ProviderCost != *reference.ProviderCost || !reflect.DeepEqual(got.Unpriced, reference.Unpriced) || !reflect.DeepEqual(got.Warnings, reference.Warnings) {
			t.Fatalf("spelling changed defaulted result: dotted=%#v hyphenated=%#v", reference, got)
		}
	}
	got, err := Calculate("claude", "claude", map[string]int64{"cache_write_1h_tokens": 200000}, prices, "1")
	if err != nil || got.CatalogBaseCost == nil || *got.CatalogBaseCost != "1.200000000" || len(got.Unpriced) != 0 || len(got.Warnings) != 0 {
		t.Fatalf("zero total with reported breakdown = %#v, %v", got, err)
	}
}

func TestStatsDisclosesDefaultedCacheCreationTTL(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(ctx, `
INSERT INTO price_catalogs(version,source_kind,source_url,content_sha256,imported_at,effective_from,currency,schema_version) VALUES ('fixture','bundled','bundled://agentdeck/model-prices.json','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1);
INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES ('fixture','claude-priced','anthropic','2026-01-01T00:00:00Z','{"cache_write_5m":"3.75"}','[]');
INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,cache_creation_tokens,source_path,source_offset) VALUES ('defaulted','claude','session','defaulted','2026-07-20T01:00:00Z','claude-priced',200000,'fixture',0);
INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES ('claude','session','2026-07-20T01:00:00Z','2026-07-20T01:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	report, err := New(database, "").Stats(ctx, StatsOptions{From: time.Date(2026, 7, 20, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 7, 21, 0, 0, 0, 0, time.UTC), GroupBy: "day", Metric: "cost", Location: time.UTC, Timezone: "UTC"})
	if err != nil || report.Totals.ProviderCost != nil || report.Totals.KnownProviderCost != "0.000000000" || report.Coverage.UnpricedEvents != 0 || !reflect.DeepEqual(report.Warnings, []string{"defaulted 5m cache creation TTL"}) {
		t.Fatalf("stats = %#v, %v", report, err)
	}
}

func TestParserRejectsMalformedTokenCounts(t *testing.T) {
	state := parseState{session: "s", turn: "t", model: "gpt-5.4"}
	_, ok := parse("codex", map[string]any{"type": "event_msg", "payload": map[string]any{"type": "token_count", "info": map[string]any{"last_token_usage": map[string]any{"input_tokens": -1}}}}, &state, "fixture", 0)
	if ok {
		t.Fatal("negative token count must be rejected")
	}
	_, ok = parse("claude", map[string]any{"type": "assistant", "sessionId": "s", "message": map[string]any{"id": "m", "model": "claude-sonnet-4-6", "usage": map[string]any{"input_tokens": "not-a-number"}}}, &parseState{}, "fixture", 0)
	if ok {
		t.Fatal("non-numeric Claude token count must be rejected")
	}
}

func TestCodexScanKeepsEveryTokenCountInOneTurn(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	source := filepath.Join(home, ".codex", "sessions", "2026", "fixture.jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	contents := `{"type":"session_meta","payload":{"session_id":"session"}}` + "\n" +
		`{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}` + "\n" +
		`{"type":"event_msg","timestamp":"2026-07-20T00:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10,"cached_input_tokens":4,"output_tokens":1},"total_token_usage":{"input_tokens":10,"cached_input_tokens":4,"output_tokens":1}}}}` + "\n" +
		`{"type":"event_msg","timestamp":"2026-07-20T00:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":20,"cached_input_tokens":8,"output_tokens":2},"total_token_usage":{"input_tokens":30,"cached_input_tokens":12,"output_tokens":3}}}}` + "\n"
	if err := os.WriteFile(source, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	result, err := New(database, home).Scan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result["imported"] != 2 {
		t.Fatalf("imported = %d, want 2", result["imported"])
	}
	var events, turns int
	var input, cached, output int64
	if err = database.DB.QueryRowContext(ctx, `SELECT COUNT(*),COUNT(DISTINCT event_id),SUM(input_tokens),SUM(cached_input_tokens),SUM(output_tokens) FROM usage_events WHERE client='codex' AND session_id='session'`).Scan(&events, &turns, &input, &cached, &output); err != nil {
		t.Fatal(err)
	}
	if events != 2 || turns != 1 || input != 30 || cached != 12 || output != 3 {
		t.Fatalf("events=%d turns=%d input=%d cached=%d output=%d", events, turns, input, cached, output)
	}
}

// TestCodexScanCapturesCacheWriteInputTokens locks in that Codex's own
// cache_write_input_tokens field (confirmed present in real ~/.codex session
// logs) is parsed into usage_events.cache_write_tokens instead of being
// silently dropped, and that its delta accumulates like the other counters
// across a cumulative total_token_usage snapshot.
func TestCodexScanCapturesCacheWriteInputTokens(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	source := filepath.Join(home, ".codex", "sessions", "2026", "fixture.jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	contents := `{"type":"session_meta","payload":{"session_id":"session"}}` + "\n" +
		`{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.6-sol"}}` + "\n" +
		`{"type":"event_msg","timestamp":"2026-07-20T00:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10,"cached_input_tokens":4,"cache_write_input_tokens":2,"output_tokens":1},"total_token_usage":{"input_tokens":10,"cached_input_tokens":4,"cache_write_input_tokens":2,"output_tokens":1}}}}` + "\n" +
		`{"type":"event_msg","timestamp":"2026-07-20T00:00:02Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":20,"cached_input_tokens":8,"cache_write_input_tokens":3,"output_tokens":2},"total_token_usage":{"input_tokens":30,"cached_input_tokens":12,"cache_write_input_tokens":5,"output_tokens":3}}}}` + "\n"
	if err := os.WriteFile(source, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	result, err := New(database, home).Scan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result["imported"] != 2 {
		t.Fatalf("imported = %d, want 2", result["imported"])
	}
	var cacheWrite int64
	if err = database.DB.QueryRowContext(ctx, `SELECT SUM(cache_write_tokens) FROM usage_events WHERE client='codex' AND session_id='session'`).Scan(&cacheWrite); err != nil {
		t.Fatal(err)
	}
	if cacheWrite != 5 {
		t.Fatalf("cache_write_tokens sum = %d, want 5", cacheWrite)
	}
	report, err := New(database, home).Stats(ctx, StatsOptions{From: time.Date(2026, 7, 20, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 7, 21, 0, 0, 0, 0, time.UTC), GroupBy: "day", Metric: "tokens", Location: time.UTC, Timezone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Models) != 1 || report.Models[0].Client != "codex" || report.Models[0].CacheWriteTokens != 5 {
		t.Fatalf("codex model cache write = %#v", report.Models)
	}
}

func TestCodexCumulativeUsageSurvivesAppendRestartResetAndArchiveCopy(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	stateRoot := filepath.Join(root, "state")
	source := filepath.Join(home, ".codex", "sessions", "2026", "fixture.jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	line := func(timestamp string, last, total any) string {
		info := map[string]any{}
		if last != nil {
			info["last_token_usage"] = last
		}
		if total != nil {
			info["total_token_usage"] = total
		}
		encoded, err := json.Marshal(map[string]any{"type": "event_msg", "timestamp": timestamp, "payload": map[string]any{"type": "token_count", "info": info}})
		if err != nil {
			t.Fatal(err)
		}
		return string(encoded) + "\n"
	}
	tokens := func(input int) map[string]any {
		return map[string]any{"input_tokens": input, "cached_input_tokens": 0, "output_tokens": 0}
	}
	prefix := `{"type":"session_meta","payload":{"session_id":"session"}}` + "\n" +
		`{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}` + "\n"
	initial := prefix +
		line("2026-07-20T00:00:01Z", tokens(10), tokens(10)) +
		line("2026-07-20T00:00:02Z", tokens(20), tokens(30)) +
		line("2026-07-20T00:00:03Z", tokens(999), tokens(30))
	if err := os.WriteFile(source, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if result, scanErr := New(database, home).Scan(ctx); scanErr != nil || result["imported"] != 2 {
		database.Close()
		t.Fatalf("initial scan result=%v err=%v", result, scanErr)
	}
	var cumulativeJSON string
	if err = database.DB.QueryRowContext(ctx, `SELECT codex_cumulative_json FROM usage_source_files WHERE path=?`, source).Scan(&cumulativeJSON); err != nil || !strings.Contains(cumulativeJSON, `"input_tokens":30`) {
		database.Close()
		t.Fatalf("initial persisted cumulative cursor=%q err=%v", cumulativeJSON, err)
	}
	if err = database.Close(); err != nil {
		t.Fatal(err)
	}
	appendix := line("2026-07-20T00:00:04Z", tokens(5), tokens(5)) +
		line("2026-07-20T00:00:05Z", tokens(7), nil) +
		line("2026-07-20T00:00:06Z", tokens(8), tokens(20)) +
		line("2026-07-20T00:00:07Z", nil, tokens(30)) +
		line("2026-07-20T00:00:08Z", nil, nil)
	file, err := os.OpenFile(source, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString(appendix); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	database, err = store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if result, scanErr := New(database, home).Scan(ctx); scanErr != nil || result["imported"] != 4 {
		t.Fatalf("restart append scan result=%v err=%v", result, scanErr)
	}
	var events int
	var input int64
	if err = database.DB.QueryRowContext(ctx, `SELECT COUNT(*),SUM(input_tokens) FROM usage_events`).Scan(&events, &input); err != nil {
		t.Fatal(err)
	}
	if events != 6 || input != 60 {
		t.Fatalf("after restart events=%d input=%d, want 6 and 60", events, input)
	}
	archive := filepath.Join(home, ".codex", "archived_sessions", "copy.jsonl")
	if err = os.MkdirAll(filepath.Dir(archive), 0o700); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(archive, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = New(database, home).Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, `SELECT COUNT(*),SUM(input_tokens) FROM usage_events`).Scan(&events, &input); err != nil {
		t.Fatal(err)
	}
	if events != 6 || input != 60 {
		t.Fatalf("archive copy events=%d input=%d, want stable deduplicated usage", events, input)
	}
	if err = database.DB.QueryRowContext(ctx, `SELECT codex_cumulative_json FROM usage_source_files WHERE path=?`, source).Scan(&cumulativeJSON); err != nil || cumulativeJSON != "{}" {
		t.Fatalf("persisted cumulative cursor=%q err=%v", cumulativeJSON, err)
	}
}

func TestDuplicateSourceOwnershipSurvivesEitherCopyRemoval(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	source := filepath.Join(home, ".codex", "sessions", "2026", "fixture.jsonl")
	archive := filepath.Join(home, ".codex", "archived_sessions", "copy.jsonl")
	unrelated := filepath.Join(home, ".codex", "sessions", "2026", "unrelated.jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	contents := `{"type":"session_meta","payload":{"session_id":"session"}}` + "\n" +
		`{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}` + "\n" +
		`{"type":"event_msg","timestamp":"2026-07-20T00:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10},"total_token_usage":{"input_tokens":10}}}}` + "\n" +
		`{"type":"event_msg","timestamp":"2026-07-20T00:00:02Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":20},"total_token_usage":{"input_tokens":30}}}}` + "\n"
	if err := os.WriteFile(source, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	unrelatedContents := `{"type":"session_meta","payload":{"session_id":"unrelated"}}` + "\n" +
		strings.Repeat(`{"type":"response_item","payload":{"type":"message"}}`+"\n", 4096)
	if err := os.WriteFile(unrelated, []byte(unrelatedContents), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, home)
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var boundEvent string
	if err = database.DB.QueryRowContext(ctx, `SELECT event_key FROM usage_events ORDER BY event_at LIMIT 1`).Scan(&boundEvent); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason) VALUES(300,'codex','official','1','2026-07-20T00:00:00Z','2026-07-20T00:01:00Z',1,''); INSERT INTO usage_run_bindings(event_key,run_id) VALUES(?,300)`, boundEvent); err != nil {
		t.Fatal(err)
	}
	assertUsage := func(stage, owner string, wantEvents, wantBindings int) {
		t.Helper()
		var events, bindings int
		var input sql.NullInt64
		if err := database.DB.QueryRowContext(ctx, `SELECT COUNT(*),SUM(input_tokens) FROM usage_events`).Scan(&events, &input); err != nil {
			t.Fatal(err)
		}
		if err := database.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_run_bindings WHERE run_id=300`).Scan(&bindings); err != nil {
			t.Fatal(err)
		}
		wantInput := int64(0)
		if wantEvents > 0 {
			wantInput = 30
		}
		if events != wantEvents || input.Int64 != wantInput || bindings != wantBindings {
			t.Fatalf("%s events=%d input=%d bindings=%d", stage, events, input.Int64, bindings)
		}
		if owner != "" {
			var owners int
			if err := database.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_events WHERE source_path=?`, owner).Scan(&owners); err != nil {
				t.Fatal(err)
			}
			if owners != wantEvents {
				t.Fatalf("%s owner %q has %d events, want %d", stage, owner, owners, wantEvents)
			}
			var cumulative string
			if err := database.DB.QueryRowContext(ctx, `SELECT codex_cumulative_json FROM usage_source_files WHERE path=?`, owner).Scan(&cumulative); err != nil || !strings.Contains(cumulative, `"input_tokens":30`) {
				t.Fatalf("%s cumulative cursor=%q err=%v", stage, cumulative, err)
			}
		}
	}
	copyToArchive := func() map[string]int {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(archive), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(archive, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		result, scanErr := service.Scan(ctx)
		if scanErr != nil {
			t.Fatal(scanErr)
		}
		return result
	}

	if result := copyToArchive(); result["imported"] != 0 || result["updated"] != 0 || result["removed"] != 0 {
		t.Fatalf("archive duplicate logical changes = %#v", result)
	}
	assertUsage("after archive copy", source, 2, 1)
	if err = os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	if result, scanErr := service.Scan(ctx); scanErr != nil {
		t.Fatal(scanErr)
	} else if result["imported"] != 0 || result["updated"] != 0 || result["removed"] != 0 {
		t.Fatalf("archive duplicate removal logical changes = %#v", result)
	}
	assertUsage("after archive removal", source, 2, 1)

	if result := copyToArchive(); result["imported"] != 0 || result["updated"] != 0 || result["removed"] != 0 {
		t.Fatalf("archive duplicate logical changes = %#v", result)
	}
	var unrelatedOpens int
	var unrelatedReadBytes int64
	service.Open = func(path string) (SourceFile, error) {
		file, openErr := os.Open(path)
		if openErr != nil {
			return nil, openErr
		}
		if path == unrelated {
			unrelatedOpens++
			return countingSourceFile{File: file, bytes: &unrelatedReadBytes}, nil
		}
		return file, nil
	}
	if err = os.Remove(source); err != nil {
		t.Fatal(err)
	}
	originalOpen := service.Open
	service.Open = func(path string) (SourceFile, error) {
		if path == archive {
			return nil, errors.New("synthetic archive read failure")
		}
		return originalOpen(path)
	}
	if _, err = service.Scan(ctx); err == nil {
		t.Fatal("scan unexpectedly recovered ownership without reading the remaining source")
	}
	var orphanedEvents, preservedBindings int
	if err = database.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_events WHERE source_path=?`, source).Scan(&orphanedEvents); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_run_bindings WHERE run_id=300`).Scan(&preservedBindings); err != nil {
		t.Fatal(err)
	}
	if orphanedEvents != 2 || preservedBindings != 1 {
		t.Fatalf("failed recovery orphaned events=%d bindings=%d", orphanedEvents, preservedBindings)
	}
	service.Open = originalOpen
	if result, scanErr := service.Scan(ctx); scanErr != nil {
		t.Fatal(scanErr)
	} else if result["imported"] != 0 || result["updated"] != 0 || result["removed"] != 0 {
		t.Fatalf("owner transfer logical changes = %#v", result)
	}
	assertUsage("after original removal", archive, 2, 1)
	if unrelatedOpens != 0 || unrelatedReadBytes != 0 {
		t.Fatalf("original removal opened unrelated source %d times and read %d bytes", unrelatedOpens, unrelatedReadBytes)
	}

	unrelatedOpens, unrelatedReadBytes = 0, 0
	if err = os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	if result, scanErr := service.Scan(ctx); scanErr != nil {
		t.Fatal(scanErr)
	} else if result["imported"] != 0 || result["updated"] != 0 || result["removed"] != 0 {
		t.Fatalf("final source removal logical changes = %#v", result)
	}
	assertUsage("after final source removal", archive, 2, 1)
	if unrelatedOpens != 0 || unrelatedReadBytes != 0 {
		t.Fatalf("final removal opened unrelated source %d times and read %d bytes", unrelatedOpens, unrelatedReadBytes)
	}
}

func TestCodexParserAcceptsCurrentSessionMetaID(t *testing.T) {
	state := parseState{}
	_, ok := parse("codex", map[string]any{"type": "session_meta", "payload": map[string]any{"id": "session"}}, &state, "fixture", 0)
	if ok || state.session != "session" {
		t.Fatalf("session metadata parsed=%t session=%q", ok, state.session)
	}
}

func TestUsageParserVersionRebuildsUnchangedSource(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	source := filepath.Join(home, ".codex", "sessions", "2026", "fixture.jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	contents := `{"type":"session_meta","payload":{"session_id":"session"}}` + "\n" +
		`{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}` + "\n" +
		`{"type":"event_msg","timestamp":"2026-07-20T00:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10}}}}` + "\n" +
		`{"type":"event_msg","timestamp":"2026-07-20T00:00:02Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":20}}}}` + "\n"
	if err := os.WriteFile(source, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, home)
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `DELETE FROM usage_events WHERE client='codex' AND session_id='session'`); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset) VALUES('codex:session:turn','codex','session','turn','2026-07-20T00:00:02Z','gpt-5.4',999,?,0)`, source); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `UPDATE usage_source_files SET parser_version=0 WHERE path=?`, source); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason) VALUES(200,'codex','official','1','2026-07-20T00:00:00Z','2026-07-20T00:01:00Z',1,'')`); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `INSERT INTO usage_run_sources(run_id,path,start_offset,end_offset,start_hash,end_hash) VALUES(200,?,0,?,'','')`, source, len(contents)); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `INSERT INTO usage_run_bindings(event_key,run_id) VALUES('codex:session:turn',200)`); err != nil {
		t.Fatal(err)
	}
	progress := &scanProgressRecorder{}
	service.Progress = progress
	result, err := service.Scan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var events, parserVersion, bindings int
	var input int64
	if err = database.DB.QueryRowContext(ctx, `SELECT COUNT(*),SUM(input_tokens) FROM usage_events WHERE client='codex' AND session_id='session'`).Scan(&events, &input); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, `SELECT parser_version FROM usage_source_files WHERE path=?`, source).Scan(&parserVersion); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_run_bindings b JOIN usage_events e ON e.event_key=b.event_key WHERE b.run_id=200 AND e.client='codex' AND e.session_id='session'`).Scan(&bindings); err != nil {
		t.Fatal(err)
	}
	if result["replaced"] == 0 || events != 2 || input != 30 || parserVersion != usageParserVersion || bindings != 2 {
		t.Fatalf("result=%v events=%d input=%d parser_version=%d bindings=%d", result, events, input, parserVersion, bindings)
	}
	wantProgress := []ScanProgress{{Total: 1, Reason: ParserVersionRereadReason}, {Processed: 1, Total: 1, Reason: ParserVersionRereadReason}}
	if !reflect.DeepEqual(progress.updates, wantProgress) {
		t.Fatalf("parser-version progress=%#v want=%#v", progress.updates, wantProgress)
	}
}

func TestUsageParserVersionBackfillsWorkSignalExtractionWithoutSensitiveContent(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	source := filepath.Join(home, ".codex", "sessions", "2026", "fixture.jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	secretDirectory := "private-directory-sentinel"
	secretPath := filepath.Join(root, secretDirectory, "private-file.go")
	commandSecret := "PRIVATE_COMMAND_SENTINEL"
	messageSecret := "PRIVATE_USER_MESSAGE_SENTINEL"
	resultSecret := "PRIVATE_RESULT_SENTINEL"
	contents := strings.Join([]string{
		`{"type":"session_meta","payload":{"session_id":"session"}}`,
		`{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.6"}}`,
		`{"type":"event_msg","timestamp":"2026-08-27T00:00:01Z","payload":{"type":"user_message","message":"` + messageSecret + `"}}`,
		`{"type":"response_item","timestamp":"2026-08-27T00:00:02Z","payload":{"item":{"type":"function_call","call_id":"call","name":"exec_command","arguments":{"cmd":"sed -i '' ` + secretPath + ` # ` + commandSecret + `","workdir":"` + root + `"}}}}`,
		`{"type":"event_msg","timestamp":"2026-08-27T00:00:03Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10,"output_tokens":1}}}}`,
		`{"type":"response_item","timestamp":"2026-08-27T00:00:04Z","payload":{"item":{"type":"function_call_output","call_id":"call","output":"` + resultSecret + `"}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(source, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, home)
	service.MachineIdentity = func(context.Context) (string, error) { return "machine-a", nil }
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `UPDATE usage_events SET turn_index=NULL WHERE source_path=?`, source); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `DELETE FROM usage_tool_calls WHERE source_path=?`, source); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `UPDATE usage_source_files SET parser_version=? WHERE path=?`, usageParserVersion-1, source); err != nil {
		t.Fatal(err)
	}
	progress := &scanProgressRecorder{}
	service.Progress = progress
	var emittedLogs bytes.Buffer
	var result map[string]int
	var scanResultErr error
	func() {
		previousLogWriter := log.Writer()
		log.SetOutput(&emittedLogs)
		defer log.SetOutput(previousLogWriter)
		result, scanResultErr = service.Scan(ctx)
	}()
	if scanResultErr != nil {
		t.Fatal(scanResultErr)
	}
	var eventTurn, callTurn, wrote, parserVersion int
	var toolKind, digest, baseName string
	if err = database.DB.QueryRowContext(ctx, `SELECT turn_index FROM usage_events WHERE source_path=?`, source).Scan(&eventTurn); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, `SELECT a.turn_index,a.tool_kind,f.path_digest,f.base_name,f.wrote FROM usage_tool_calls a JOIN usage_tool_files f ON f.activity_key=a.activity_key WHERE a.source_path=?`, source).Scan(&callTurn, &toolKind, &digest, &baseName, &wrote); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, `SELECT parser_version FROM usage_source_files WHERE path=?`, source).Scan(&parserVersion); err != nil {
		t.Fatal(err)
	}
	if eventTurn != 1 || callTurn != 1 || toolKind != "edit" || digest == "" || baseName != "private-file.go" || wrote != 1 || parserVersion != usageParserVersion || result["replaced"] == 0 {
		t.Fatalf("result=%v event_turn=%d call_turn=%d kind=%q digest=%q base=%q wrote=%d parser=%d", result, eventTurn, callTurn, toolKind, digest, baseName, wrote, parserVersion)
	}

	page, err := activity.ReadDetailsPage(source, "codex", "session", 1, 100, true)
	if err != nil {
		t.Fatal(err)
	}
	pageJSON, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	resultJSON, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	diagnosticsJSON, err := json.Marshal(progress.updates)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := service.Summary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	warningsJSON, err := json.Marshal(summary.Warnings)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := database.DB.QueryContext(ctx, `SELECT source_path,CAST(source_offset AS TEXT),'' FROM usage_events UNION ALL SELECT tool_name,tool_kind,COALESCE(mcp_server,'') FROM usage_tool_calls UNION ALL SELECT path_digest,base_name,CAST(wrote AS TEXT) FROM usage_tool_files UNION ALL SELECT identity,prefix_hash,codex_cumulative_json FROM usage_source_files`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var databaseText strings.Builder
	for rows.Next() {
		var first, second, third string
		if err = rows.Scan(&first, &second, &third); err != nil {
			t.Fatal(err)
		}
		databaseText.WriteString(first)
		databaseText.WriteString(second)
		databaseText.WriteString(third)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	failedInventory, err := service.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(failedInventory.Entries) != 1 {
		t.Fatalf("failed inventory entries = %#v", failedInventory.Entries)
	}
	failedInventory.Entries[0].Identity = "stale-inventory-identity"
	failedInventory.Mutated = []string{source}
	_, scanErr := service.ScanInventory(ctx, failedInventory)
	if !errors.Is(scanErr, errUsageSourceChanged) {
		t.Fatalf("failed scan error = %T %v, want errUsageSourceChanged", scanErr, scanErr)
	}

	outputs := []string{
		databaseText.String(),
		string(pageJSON),
		string(resultJSON),
		string(diagnosticsJSON),
		emittedLogs.String(),
		string(warningsJSON),
		scanErr.Error(),
	}
	for _, output := range outputs {
		for _, forbidden := range []string{secretPath, secretDirectory, commandSecret, messageSecret, resultSecret} {
			if strings.Contains(output, forbidden) {
				t.Fatalf("work-signal extraction leaked %q in %q", forbidden, output)
			}
		}
	}
}

func TestClaudePendingTurnBoundarySurvivesAppendCursor(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	source := filepath.Join(home, ".claude", "projects", "fixture.jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	userLine := `{"type":"user","sessionId":"session","message":{"role":"user","content":"implement it"}}` + "\n"
	if err := os.WriteFile(source, []byte(userLine), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, home)
	service.MachineIdentity = func(context.Context) (string, error) { return "machine-a", nil }
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var persistedTurn string
	if err = database.DB.QueryRowContext(ctx, `SELECT turn_id FROM usage_source_files WHERE path=?`, source).Scan(&persistedTurn); err != nil {
		t.Fatal(err)
	}
	if persistedTurn != claudePendingTurnMarker {
		t.Fatalf("pending turn marker = %q", persistedTurn)
	}
	assistantLine := `{"type":"assistant","timestamp":"2026-08-27T00:00:01Z","sessionId":"session","message":{"role":"assistant","id":"message","model":"claude-opus","usage":{"input_tokens":10,"output_tokens":1},"content":[{"type":"tool_use","id":"tool","name":"Read","input":{"file_path":"` + filepath.Join(root, "read.go") + `"}}]}}` + "\n"
	file, err := os.OpenFile(source, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString(assistantLine); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var eventTurn, toolTurn int
	if err = database.DB.QueryRowContext(ctx, `SELECT turn_index FROM usage_events WHERE client='claude' AND session_id='session'`).Scan(&eventTurn); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, `SELECT turn_index FROM usage_tool_calls WHERE client='claude' AND session_id='session'`).Scan(&toolTurn); err != nil {
		t.Fatal(err)
	}
	if eventTurn != 1 || toolTurn != 1 {
		t.Fatalf("append turn indexes event=%d tool=%d", eventTurn, toolTurn)
	}
}

// TestUsageParserVersionUpgradeBackfillsCodexCacheWriteTokens locks in that a
// Codex source already indexed under the pre-cache-write parser version
// (3) is re-read on upgrade, so cache_write_tokens backfills from the real
// cache_write_input_tokens in the log instead of staying at the migration
// default of 0 forever because the source "hasn't changed."
func TestUsageParserVersionUpgradeBackfillsCodexCacheWriteTokens(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	source := filepath.Join(home, ".codex", "sessions", "2026", "fixture.jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	contents := `{"type":"session_meta","payload":{"session_id":"session"}}` + "\n" +
		`{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.6-sol"}}` + "\n" +
		`{"type":"event_msg","timestamp":"2026-07-20T00:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10,"cached_input_tokens":4,"cache_write_input_tokens":2,"output_tokens":1}}}}` + "\n"
	if err := os.WriteFile(source, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, home)
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	// Simulate a source already indexed by the pre-upgrade parser: its
	// cache_write_tokens is still the migration default, and its recorded
	// parser_version predates the cache-write extraction.
	if _, err = database.Exec(ctx, `UPDATE usage_events SET cache_write_tokens=0 WHERE client='codex' AND session_id='session'`); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `UPDATE usage_source_files SET parser_version=3 WHERE path=?`, source); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var cacheWrite int64
	var parserVersion int
	if err = database.DB.QueryRowContext(ctx, `SELECT cache_write_tokens FROM usage_events WHERE client='codex' AND session_id='session'`).Scan(&cacheWrite); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, `SELECT parser_version FROM usage_source_files WHERE path=?`, source).Scan(&parserVersion); err != nil {
		t.Fatal(err)
	}
	if cacheWrite != 2 || parserVersion != usageParserVersion {
		t.Fatalf("cache_write_tokens=%d parser_version=%d, want cache_write_tokens=2 parser_version=%d", cacheWrite, parserVersion, usageParserVersion)
	}
}

func TestRebuildDoesNotLabelUnchangedOldParserSource(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	source := filepath.Join(home, ".codex", "sessions", "fixture.jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, home)
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `UPDATE usage_source_files SET parser_version=0 WHERE path=?`, source); err != nil {
		t.Fatal(err)
	}
	inventory, err := service.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !inventory.ParserVersionReread {
		t.Fatalf("inventory=%#v did not identify unchanged old parser source", inventory)
	}
	progress := &scanProgressRecorder{}
	service.Progress = progress
	if _, _, err = service.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	if len(progress.updates) == 0 {
		t.Fatal("rebuild emitted no progress updates")
	}
	for _, update := range progress.updates {
		if update.Reason != "" {
			t.Fatalf("rebuild progress=%#v unexpectedly labeled parser reread", progress.updates)
		}
	}
}

func TestInventoryWithNewDataDoesNotClaimParserVersionReread(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	source := filepath.Join(home, ".codex", "sessions", "fixture.jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, home)
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `UPDATE usage_source_files SET parser_version=0 WHERE path=?`, source); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(source, []byte("{}\n{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	inventory, err := service.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if inventory.ParserVersionReread {
		t.Fatalf("inventory=%#v labeled new data as parser-version reread", inventory)
	}
}

type countingSourceFile struct {
	*os.File
	bytes *int64
}

func (f countingSourceFile) Read(p []byte) (int, error) {
	n, err := f.File.Read(p)
	*f.bytes += int64(n)
	return n, err
}
func (f countingSourceFile) ReadAt(p []byte, off int64) (int, error) {
	n, err := f.File.ReadAt(p, off)
	*f.bytes += int64(n)
	return n, err
}

type syntheticReadFailingSourceFile struct {
	*os.File
}

func (f syntheticReadFailingSourceFile) ReadAt(p []byte, off int64) (int, error) {
	return 0, errors.New("synthetic scan read failure")
}

func TestIncrementalScanReadsNoUnchangedContentAndOnlyAppendSuffix(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	source := filepath.Join(home, ".codex", "sessions", "2026", "fixture.jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	prefix := `{"type":"session_meta","payload":{"session_id":"s"}}` + "\n" + `{"type":"turn_context","payload":{"turn_id":"t","model":"gpt-5.4"}}` + "\n" + `{"type":"event_msg","timestamp":"2026-07-15T00:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10,"cached_input_tokens":1,"output_tokens":2}}}}` + "\n"
	if err := os.WriteFile(source, []byte(prefix), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, home)
	var readBytes int64
	var opens int
	service.Open = func(path string) (SourceFile, error) {
		opens++
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		return countingSourceFile{File: file, bytes: &readBytes}, nil
	}
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	readBytes = 0
	opens = 0
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if opens != 0 || readBytes != 0 {
		t.Fatalf("unchanged scan opens=%d bytes=%d", opens, readBytes)
	}
	appendix := `{"type":"turn_context","payload":{"turn_id":"t2","model":"gpt-5.4"}}` + "\n" + `{"type":"event_msg","timestamp":"2026-07-15T00:01:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":20,"cached_input_tokens":2,"output_tokens":3}}}}` + "\n"
	file, err := os.OpenFile(source, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString(appendix); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	readBytes = 0
	opens = 0
	result, err := service.Scan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result["imported"] != 1 || opens != 1 || readBytes > int64(len(appendix)+8192) {
		t.Fatalf("append result=%v opens=%d bytes=%d suffix=%d", result, opens, readBytes, len(appendix))
	}
	fingerprint, err := service.InventoryFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	stored, found, err := database.Setting(ctx, "watch.fingerprint.usage")
	if err != nil || !found || stored != fingerprint {
		t.Fatalf("checkpoint=%q found=%t err=%v want=%q", stored, found, err, fingerprint)
	}
}

func TestSummarySessionsAndEventTimeCatalogSelection(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	s, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	service := New(s, filepath.Join(root, "home"))
	service.Now = func() time.Time { return time.Date(2026, 7, 13, 1, 0, 0, 0, time.UTC) }
	if err := service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = s.Exec(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,source_path,source_offset) VALUES('e','codex','s','e','2026-07-13T01:00:00Z','gpt-5.4',1000000,0,0,'fixture',0)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Exec(ctx, `INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES('codex','s','2026-07-13T01:00:00Z','2026-07-13T01:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := service.Summary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if summary.CatalogBaseCost == nil || *summary.CatalogBaseCost != "2.500000000" || summary.ProviderCost != nil || summary.KnownProviderCost == nil || *summary.KnownProviderCost != "0.000000000" || summary.UnattributedCatalogBaseCost == nil || *summary.UnattributedCatalogBaseCost != "2.500000000" || summary.AttributionReasons["before_adoption"] != 1 {
		t.Fatalf("summary=%+v", summary)
	}
	sessions, err := service.Sessions(ctx)
	if err != nil || len(sessions) != 1 || sessions[0].SessionID != "s" {
		t.Fatalf("sessions=%+v err=%v", sessions, err)
	}
}

func TestSummaryKeepsCompleteTotalsUnavailableAndReportsKnownSubtotal(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	service := New(s, "")
	if err = service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Exec(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset) VALUES('priced','codex','s','priced','2026-07-13T01:00:00Z','gpt-5.4',1000000,'fixture',0),('unknown','codex','s','unknown','2026-07-13T01:01:00Z','codex-auto-review',1000000,'fixture',1); INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES('codex','s','2026-07-13T01:00:00Z','2026-07-13T01:01:00Z')`); err != nil {
		t.Fatal(err)
	}
	summary, err := service.Summary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if summary.CatalogBaseCost != nil || summary.ProviderCost != nil {
		t.Fatalf("partial totals must remain unavailable: %#v", summary)
	}
	if summary.KnownCatalogBaseCost == nil || *summary.KnownCatalogBaseCost != "2.500000000" || summary.KnownProviderCost == nil || *summary.KnownProviderCost != "0.000000000" || summary.UnattributedCatalogBaseCost != nil {
		t.Fatalf("known subtotal = %#v", summary)
	}
	if summary.Counts["priced"] != 1 || summary.Counts["unpriced"] != 1 || len(summary.Models) != 2 {
		t.Fatalf("coverage = counts:%#v models:%#v", summary.Counts, summary.Models)
	}
	if summary.Models[0].Model != "codex-auto-review" || summary.Models[0].UnpricedEvents != 1 || summary.Models[1].Model != "gpt-5.4" || summary.Models[1].PricedEvents != 1 {
		t.Fatalf("model coverage = %#v", summary.Models)
	}
	sessions, err := service.Sessions(ctx)
	if err != nil || len(sessions) != 1 || sessions[0].KnownCatalogBaseCost == nil || *sessions[0].KnownCatalogBaseCost != "2.500000000" {
		t.Fatalf("session known subtotal = %#v, %v", sessions, err)
	}
}

func TestClaudeVersionPunctuationMatchesEquivalentCatalogModel(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Exec(ctx, `INSERT INTO price_catalogs(version,source_kind,source_url,commit_sha,content_sha256,imported_at,effective_from,currency,schema_version) VALUES('fixture','official','https://example.invalid','','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1); INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES('fixture','claude-haiku-4-5','anthropic','2026-01-01T00:00:00Z','{"input":"3"}','null'); INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset) VALUES('e','claude','s','e','2026-07-13T01:00:00Z','claude-haiku-4.5',1000000,'fixture',0)`); err != nil {
		t.Fatal(err)
	}
	summary, err := New(s, "").Summary(ctx)
	if err != nil || summary.CatalogBaseCost == nil || *summary.CatalogBaseCost != "3.000000000" || summary.Counts["unpriced"] != 0 {
		t.Fatalf("normalized summary = %#v, %v", summary, err)
	}
}

func TestBundledCatalogUsesStableProvenanceAndAcceptsLegacy(t *testing.T) {
	const stableSource = "bundled://agentdeck/model-prices.json"
	const legacySource = "bundled://config/model-prices.json"

	var metadata struct {
		Sources []struct {
			URL string `json:"url"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(bundledCatalog, &metadata); err != nil {
		t.Fatal(err)
	}
	if len(metadata.Sources) != 1 || metadata.Sources[0].URL != stableSource {
		t.Fatalf("bundled catalog source = %#v, want %q", metadata.Sources, stableSource)
	}

	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = New(s, "").ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	var importedSource string
	if err = s.DB.QueryRowContext(ctx, "SELECT source_url FROM price_catalogs").Scan(&importedSource); err != nil {
		t.Fatal(err)
	}
	if importedSource != stableSource {
		t.Fatalf("imported bundled source = %q, want %q", importedSource, stableSource)
	}

	hash := strings.Repeat("a", 64)
	for _, test := range []struct {
		name string
		url  string
		want bool
	}{
		{name: "stable", url: stableSource, want: true},
		{name: "legacy", url: legacySource, want: true},
		{name: "unknown", url: "bundled://other/model-prices.json", want: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := validPriceProvenance("bundled", test.url, "", hash, 1); got != test.want {
				t.Fatalf("validPriceProvenance(%q) = %t, want %t", test.url, got, test.want)
			}
		})
	}
}

func TestUpdateLiteLLMFiltersAndPinsDirectProviders(t *testing.T) {
	body := `{"gpt":{"litellm_provider":"openai","input_cost_per_token":0.000002,"output_cost_per_token":0.00001,"cache_read_input_token_cost":0.0000002},"bedrock":{"litellm_provider":"bedrock","input_cost_per_token":1,"output_cost_per_token":1},"claude":{"litellm_provider":"anthropic","input_cost_per_token":0.000003,"output_cost_per_token":0.000015,"cache_read_input_token_cost":0.0000003,"cache_creation_input_token_cost":0.00000375,"cache_creation_input_token_cost_above_1hr":0.000006}}`
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	service := New(s, "")
	commit := "abcdefabcdefabcdefabcdefabcdefabcdefabcd"
	url := "https://raw.githubusercontent.com/BerriAI/litellm/" + commit + "/model_prices_and_context_window.json"
	var requests []string
	client := &http.Client{Transport: roundTrip(func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.String())
		switch request.URL.String() {
		case liteLLMLatestCommitURL:
			return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(`{"sha":"` + commit + `"}`)), Header: make(http.Header)}, nil
		case url:
			return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
		default:
			return nil, fmt.Errorf("unexpected URL %s", request.URL)
		}
	})}
	got, err := service.UpdateLiteLLM(context.Background(), "", client)
	wantHash := hash([]byte(body))
	if err != nil || got["models"].(int) != 2 || got["commit_sha"] != commit || got["content_sha256"] != wantHash {
		t.Fatalf("update=%v err=%v", got, err)
	}
	if len(requests) != 2 || requests[0] != liteLLMLatestCommitURL || requests[1] != url {
		t.Fatalf("automatic update requests = %v", requests)
	}
	if _, err = service.UpdateLiteLLM(context.Background(), commit, client); err != nil {
		t.Fatalf("pinned update: %v", err)
	}
	if len(requests) != 3 || requests[2] != url {
		t.Fatalf("pinned update requests = %v", requests)
	}
	if _, err := service.UpdateLiteLLM(context.Background(), "bad", client); err == nil {
		t.Fatal("expected short commit rejection")
	}
	history, err := service.PriceHistory(context.Background())
	if err != nil || len(history) != 1 || history[0].Version != "litellm-"+commit || history[0].ContentSHA256 != wantHash {
		t.Fatalf("history=%v err=%v", history, err)
	}
	status, err := service.PriceStatus(context.Background())
	if err != nil || status["content_sha256"] != wantHash {
		t.Fatalf("status=%v err=%v", status, err)
	}
}

func TestUpdateLiteLLMRetriesTruncatedCommitAndCatalogResponses(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	commit := "abcdefabcdefabcdefabcdefabcdefabcdefabcd"
	url := liteLLMPriceURLPrefix + commit + liteLLMPriceURLSuffix
	body := `{"gpt":{"litellm_provider":"openai","input_cost_per_token":0.000002,"output_cost_per_token":0.00001,"cache_read_input_token_cost":0.0000002}}`
	requests := map[string]int{}
	client := &http.Client{Transport: roundTrip(func(request *http.Request) (*http.Response, error) {
		requests[request.URL.String()]++
		contents := "{"
		if requests[request.URL.String()] > 1 {
			switch request.URL.String() {
			case liteLLMLatestCommitURL:
				contents = `{"sha":"` + commit + `"}`
			case url:
				contents = body
			default:
				return nil, fmt.Errorf("unexpected URL %s", request.URL)
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(contents)), Header: make(http.Header)}, nil
	})}
	result, err := New(s, "").UpdateLiteLLM(ctx, "", client)
	if err != nil || result["commit_sha"] != commit || requests[liteLLMLatestCommitURL] != 2 || requests[url] != 2 {
		t.Fatalf("retry result=%#v requests=%#v err=%v", result, requests, err)
	}
}

func TestPriceHTTPClientUsesBoundedTimeout(t *testing.T) {
	client := PriceHTTPClient()
	if client == nil || client.Timeout != 60*time.Second {
		t.Fatalf("price HTTP client = %#v, want timeout %s", client, 60*time.Second)
	}
}

func TestUpdateLiteLLMReportsLatestCommitFailures(t *testing.T) {
	tests := []struct {
		name      string
		transport roundTrip
		want      string
	}{
		{name: "transport", transport: func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }, want: "offline"},
		{name: "status", transport: func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden", Body: io.NopCloser(strings.NewReader("denied")), Header: make(http.Header)}, nil
		}, want: "resolve latest LiteLLM commit: 403 Forbidden"},
		{name: "malformed", transport: func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader("{")), Header: make(http.Header)}, nil
		}, want: "resolve latest LiteLLM commit:"},
		{name: "invalid SHA", transport: func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(`{"sha":"main"}`)), Header: make(http.Header)}, nil
		}, want: "invalid SHA"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "state"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			_, err = New(s, "").UpdateLiteLLM(context.Background(), "", &http.Client{Transport: test.transport})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("latest commit error = %v, want %q", err, test.want)
			}
			history, historyErr := New(s, "").PriceHistory(context.Background())
			if historyErr != nil || len(history) != 0 {
				t.Fatalf("history after failed update = %v, %v", history, historyErr)
			}
		})
	}
}

func TestUpdateLiteLLMReportsPinnedCatalogFailures(t *testing.T) {
	commit := "abcdefabcdefabcdefabcdefabcdefabcdefabcd"
	tests := []struct {
		name      string
		transport roundTrip
		want      string
	}{
		{name: "transport", transport: func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }, want: "offline"},
		{name: "status", transport: func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusBadGateway, Status: "502 Bad Gateway", Body: io.NopCloser(strings.NewReader("unavailable")), Header: make(http.Header)}, nil
		}, want: "price update: 502 Bad Gateway"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "state"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			_, err = New(s, "").UpdateLiteLLM(context.Background(), commit, &http.Client{Transport: test.transport})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("pinned catalog error = %v, want %q", err, test.want)
			}
			history, historyErr := New(s, "").PriceHistory(context.Background())
			if historyErr != nil || len(history) != 0 {
				t.Fatalf("history after failed update = %v, %v", history, historyErr)
			}
		})
	}
}

func TestUpdateLiteLLMRetryPolicyAndFailureStateBoundaries(t *testing.T) {
	for _, test := range []struct {
		name     string
		status   int
		response string
		attempts int
	}{
		{name: "ordinary client error is not retried", status: http.StatusNotFound, response: "404 Not Found", attempts: 1},
		{name: "request timeout is retried", status: http.StatusRequestTimeout, response: "408 Request Timeout", attempts: 3},
		{name: "rate limit is retried", status: http.StatusTooManyRequests, response: "429 Too Many Requests", attempts: 3},
		{name: "server error is retried", status: http.StatusServiceUnavailable, response: "503 Service Unavailable", attempts: 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			service, before := seedPriceState(t)

			requests := 0
			_, err := service.UpdateLiteLLM(ctx, strings.Repeat("b", 40), &http.Client{Transport: roundTrip(func(request *http.Request) (*http.Response, error) {
				requests++
				return &http.Response{StatusCode: test.status, Status: test.response, Body: io.NopCloser(strings.NewReader("unavailable")), Header: make(http.Header)}, nil
			})})
			if err == nil || !strings.Contains(err.Error(), test.response) {
				t.Fatalf("update error = %v, want %q", err, test.response)
			}
			if requests != test.attempts {
				t.Fatalf("requests = %d, want %d", requests, test.attempts)
			}
			requirePriceState(t, service, before)
		})
	}
}

func TestRetryablePriceStatusCoversAllHTTPFailureStatuses(t *testing.T) {
	for status := 400; status <= 499; status++ {
		want := status == http.StatusRequestTimeout || status == http.StatusTooManyRequests
		if got := retryablePriceStatus(status); got != want {
			t.Fatalf("retryablePriceStatus(%d) = %t, want %t", status, got, want)
		}
	}
	for status := 500; status <= 599; status++ {
		if !retryablePriceStatus(status) {
			t.Fatalf("retryablePriceStatus(%d) = false, want true", status)
		}
	}
}

func TestUpdateLiteLLMRejectsOversizedCatalogWithoutRetry(t *testing.T) {
	ctx := context.Background()
	service, before := seedPriceState(t)
	requests := 0
	_, err := service.UpdateLiteLLM(ctx, strings.Repeat("b", 40), &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		requests++
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(&repeatedByteReader{remaining: priceCatalogMaxBytes + 1}), Header: make(http.Header)}, nil
	})})
	if err == nil || !strings.Contains(err.Error(), "response exceeds") {
		t.Fatalf("oversized catalog error = %v", err)
	}
	if requests != 1 {
		t.Fatalf("oversized catalog requests = %d, want 1", requests)
	}
	requirePriceState(t, service, before)
}

func TestUpdateLiteLLMOversizedNonOKResponseKeepsStatusRetryability(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		response string
		attempts int
	}{
		{
			name:     "retries server error",
			status:   http.StatusBadGateway,
			response: "502 Bad Gateway",
			attempts: priceHTTPAttempts,
		},
		{
			name:     "does not retry client error",
			status:   http.StatusNotFound,
			response: "404 Not Found",
			attempts: 1,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service, before := seedPriceState(t)
			requests := 0
			_, err := service.UpdateLiteLLM(context.Background(), strings.Repeat("b", 40), &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
				requests++
				return &http.Response{
					StatusCode: test.status,
					Status:     test.response,
					Body:       io.NopCloser(&repeatedByteReader{remaining: priceCatalogMaxBytes + 1}),
					Header:     make(http.Header),
				}, nil
			})})
			if err == nil || !strings.Contains(err.Error(), test.response) {
				t.Fatalf("update error = %v, want %q", err, test.response)
			}
			if requests != test.attempts {
				t.Fatalf("requests = %d, want %d", requests, test.attempts)
			}
			requirePriceState(t, service, before)
		})
	}
}

func TestUpdateLiteLLMCancellationStopsRetry(t *testing.T) {
	service, before := seedPriceState(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	requests := 0
	result := make(chan error, 1)
	go func() {
		_, err := service.UpdateLiteLLM(ctx, strings.Repeat("b", 40), &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			requests++
			cancel()
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Status: "503 Service Unavailable", Body: io.NopCloser(strings.NewReader("unavailable")), Header: make(http.Header)}, nil
		})})
		result <- err
	}()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	var err error
	select {
	case err = <-result:
	case <-deadline.C:
		t.Fatal("canceled price update did not return within 1 second")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled retry error = %v, want context.Canceled", err)
	}
	if requests != 1 {
		t.Fatalf("canceled retry requests = %d, want 1", requests)
	}
	requirePriceState(t, service, before)
}

func TestUpdateLiteLLMDoesNotRetryValidCatalogWithoutDirectProviders(t *testing.T) {
	ctx := context.Background()
	service, before := seedPriceState(t)
	requests := 0
	body := `{"bedrock-model":{"litellm_provider":"bedrock","input_cost_per_token":0.000002,"output_cost_per_token":0.00001}}`
	_, err := service.UpdateLiteLLM(ctx, strings.Repeat("b", 40), &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		requests++
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})})
	if err == nil || !strings.Contains(err.Error(), "no validated direct-provider records") {
		t.Fatalf("catalog without direct providers error = %v", err)
	}
	requirePriceState(t, service, before)
	if requests != 1 {
		t.Fatalf("catalog without direct providers requests = %d, want 1", requests)
	}
}

func TestUpdateLiteLLMDoesNotRetryCompleteMalformedCatalog(t *testing.T) {
	ctx := context.Background()
	service, before := seedPriceState(t)
	requests := 0
	_, err := service.UpdateLiteLLM(ctx, strings.Repeat("b", 40), &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		requests++
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader("}")), Header: make(http.Header)}, nil
	})})
	if err == nil || !strings.Contains(err.Error(), "invalid character '}'") {
		t.Fatalf("complete malformed catalog error = %v", err)
	}
	if requests != 1 {
		t.Fatalf("complete malformed catalog requests = %d, want 1", requests)
	}
	requirePriceState(t, service, before)
}

func TestPriceDiagnosticsValidatesLiteLLMProvenanceAndCountsDistinctModels(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	commit := "abcdefabcdefabcdefabcdefabcdefabcdefabcd"
	hash := strings.Repeat("a", 64)
	validURL := "https://raw.githubusercontent.com/BerriAI/litellm/" + commit + "/model_prices_and_context_window.json"
	if _, err = s.Exec(ctx, `INSERT INTO price_catalogs(version,source_kind,source_url,commit_sha,content_sha256,imported_at,effective_from,currency,schema_version) VALUES('good','litellm',?,?,?,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1),('bad-commit','litellm',?,?,?,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1),('bad-url','litellm',?,?,?,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1),('bad-hash','official','https://example.invalid','','short','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1)`, validURL, commit, hash, validURL, "short", hash, "https://example.invalid/not-pinned", commit, hash); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Exec(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,source_path,source_offset) VALUES('one','codex','s','one','2026-01-01T00:00:00Z','missing-model',1,0,1,'fixture',0),('two','codex','s','two','2026-01-01T00:00:00Z','missing-model',2,0,2,'fixture',1)`); err != nil {
		t.Fatal(err)
	}
	invalid, unpriced, err := New(s, "").PriceDiagnostics(ctx)
	if err != nil || invalid != 3 || unpriced != 1 {
		t.Fatalf("PriceDiagnostics = invalid:%d unpriced:%d err:%v", invalid, unpriced, err)
	}
}

func TestPriceDiagnosticsUsesCurrentPricesOnlyForMissingHistoricalComponents(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	service := New(s, "")
	service.Now = func() time.Time { return time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC) }
	if _, err = s.Exec(ctx, `
		INSERT INTO price_catalogs(version,source_kind,source_url,content_sha256,imported_at,effective_from,currency,schema_version) VALUES
			('historical','bundled','bundled://agentdeck/model-prices.json','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1),
			('current','bundled','bundled://agentdeck/model-prices.json','bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','2026-02-01T00:00:00Z','2026-02-01T00:00:00Z','USD',1);
		INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES
			('historical','gpt-partial','openai','2026-01-01T00:00:00Z','{"input":"1"}','[]'),
			('current','gpt-partial','openai','2026-02-01T00:00:00Z','{"output":"2"}','[]');
		INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset) VALUES
			('event','codex','session','event','2026-01-02T00:00:00Z','gpt-partial',1,1,'fixture',0)`); err != nil {
		t.Fatal(err)
	}
	_, unpriced, err := service.PriceDiagnostics(ctx)
	if err != nil || unpriced != 0 {
		t.Fatalf("PriceDiagnostics = unpriced:%d err:%v", unpriced, err)
	}
}

func TestPriceReadPathsKeepQueryCountConstantForLargeFixture(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `
		INSERT INTO price_catalogs(version,source_kind,source_url,content_sha256,imported_at,effective_from,currency,schema_version) VALUES
		('fixture','bundled','bundled://agentdeck/model-prices.json','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1);
		INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES
		('fixture','gpt-fixture','openai','2026-01-01T00:00:00Z','{"input":"1"}','[]');
		INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES
		('codex','one','2026-01-02T00:00:00Z','2026-01-02T00:00:00Z'),
		('codex','two','2026-01-02T00:00:00Z','2026-01-02T00:00:00Z')`); err != nil {
		database.Close()
		t.Fatal(err)
	}
	tx, err := database.DB.BeginTx(ctx, nil)
	if err != nil {
		database.Close()
		t.Fatal(err)
	}
	statement, err := tx.PrepareContext(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset) VALUES(?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		tx.Rollback()
		database.Close()
		t.Fatal(err)
	}
	for index := 0; index < 1003; index++ {
		key := fmt.Sprintf("fixture-%04d", index)
		sessionID := "one"
		if index%2 == 1 {
			sessionID = "two"
		}
		if _, err = statement.ExecContext(ctx, key, "codex", sessionID, key, "2026-01-02T00:00:00Z", "gpt-fixture", 1, "fixture", index); err != nil {
			statement.Close()
			tx.Rollback()
			database.Close()
			t.Fatal(err)
		}
	}
	if err = statement.Close(); err != nil {
		tx.Rollback()
		database.Close()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		database.Close()
		t.Fatal(err)
	}
	if err = database.Close(); err != nil {
		t.Fatal(err)
	}

	countedStore, queries := openQueryCountingStore(t, filepath.Join(state, "agentdeck.sqlite3"))
	service := New(countedStore, "")
	service.Now = func() time.Time { return time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC) }

	invalidProvenance, unpricedModels, err := service.PriceDiagnostics(ctx)
	if err != nil || invalidProvenance != 0 || unpricedModels != 0 {
		t.Fatalf("PriceDiagnostics = invalid:%d unpriced:%d err:%v", invalidProvenance, unpricedModels, err)
	}
	// The sixth query bulk-loads session routes once; the budget stays
	// independent of event and session counts.
	if got := queries.Load(); got != 6 {
		t.Fatalf("PriceDiagnostics SQL queries for 1003 events = %d, want 6", got)
	}

	queries.Store(0)
	summary, err := service.Summary(ctx)
	if err != nil || summary.Counts["events"] != 1003 {
		t.Fatalf("Summary = %#v, err:%v", summary, err)
	}
	// The revision and provider timeline are read inside the same snapshot.
	if got := queries.Load(); got != 8 {
		t.Fatalf("Summary SQL queries for 1003 events = %d, want 8 snapshot queries", got)
	}

	queries.Store(0)
	sessions, err := service.Sessions(ctx)
	if err != nil || len(sessions) != 2 || sessions[0].Tokens["input_tokens"] != 502 || sessions[1].Tokens["input_tokens"] != 501 {
		t.Fatalf("Sessions = %#v, err:%v", sessions, err)
	}
	// Sessions adds one bounded query for session metadata to the shared read.
	if got := queries.Load(); got != 9 {
		t.Fatalf("Sessions SQL queries for 1003 events = %d, want 9 snapshot queries", got)
	}
}

func TestReadPriceResolverFallsBackToEventAtWithoutSessionStart(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Exec(ctx, `
		INSERT INTO providers(id,name,endpoint,credential_ref,multiplier,created_at,updated_at) VALUES
			(1,'historical-provider','https://fixture.invalid','ref','2','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
		INSERT INTO provider_selections(provider_id,client,provider_name_snapshot,endpoint_snapshot,multiplier_snapshot,selected_at) VALUES
			(1,'codex','historical-provider','https://fixture.invalid','2','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	service := New(s, "")
	resolver, err := service.loadReadPriceResolver(ctx, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	attribution, err := resolver.priceForEvent(storedEvent{Event: Event{Client: "codex", EventAt: "2026-01-02T00:00:00Z"}})
	if err != nil {
		t.Fatal(err)
	}
	if attribution.quality != "estimated" || attribution.multiplier != "2" || attribution.provider != "historical-provider" {
		t.Fatalf("attribution = %#v", attribution)
	}
}

func TestReadPriceResolverUsesClientTimeSemantics(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	t0 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	service := New(database, "")
	now := t0
	service.Now = func() time.Time { return now }

	if err = database.RecordSelection(ctx, store.Selection{
		Client: "codex", ProviderName: "codexA", MultiplierSnapshot: "2", SelectedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	if err = database.RecordSelection(ctx, store.Selection{
		Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	if err = service.RecordHookDelivery(ctx, HookDelivery{
		Client: "claude", SessionID: "claude-session", HookEvent: "SessionStart", Source: "startup", DeliveryID: "claude-start",
		HasSelection: true, Selection: store.ProviderSnapshot{Name: "official", Multiplier: "1"},
	}); err != nil {
		t.Fatal(err)
	}
	now = t0.Add(100 * time.Millisecond)
	if err = service.RecordHookDelivery(ctx, HookDelivery{
		Client: "codex", SessionID: "codex-session", HookEvent: "SessionStart", Source: "startup", DeliveryID: "codex-start",
		HasSelection: true, Selection: store.ProviderSnapshot{Name: "codexA", Multiplier: "2", Credential: "default"},
	}); err != nil {
		t.Fatal(err)
	}

	matched := true
	now = t0.Add(time.Second)
	if err = database.RecordSelection(ctx, store.Selection{
		Client: "claude", ProviderName: "custom", MultiplierSnapshot: "3", CredentialName: "default", SelectedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err = service.RecordHookDelivery(ctx, HookDelivery{
		Client: "claude", SessionID: "claude-session", HookEvent: "ConfigChange", Source: "user_settings", DeliveryID: "claude-first-key",
		ConfigMatched: &matched, HasSelection: true, Selection: store.ProviderSnapshot{Name: "custom", Multiplier: "3", Credential: "default"},
	}); err != nil {
		t.Fatal(err)
	}

	now = t0.Add(2 * time.Second)
	if err = database.RecordSelection(ctx, store.Selection{
		Client: "codex", ProviderName: "codexB", MultiplierSnapshot: "9", SelectedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err = database.RecordSelection(ctx, store.Selection{
		Client: "claude", ProviderName: "keyB", MultiplierSnapshot: "9", CredentialName: "other", SelectedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err = service.RecordHookDelivery(ctx, HookDelivery{
		Client: "claude", SessionID: "claude-session", HookEvent: "ConfigChange", Source: "user_settings", DeliveryID: "claude-rotation",
		ConfigMatched: &matched, HasSelection: true, Selection: store.ProviderSnapshot{Name: "keyB", Multiplier: "9", Credential: "other"},
	}); err != nil {
		t.Fatal(err)
	}

	now = t0.Add(3 * time.Second)
	if err = database.RecordSelection(ctx, store.Selection{
		Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err = service.RecordHookDelivery(ctx, HookDelivery{
		Client: "claude", SessionID: "claude-session", HookEvent: "ConfigChange", Source: "user_settings", DeliveryID: "claude-removal",
		ConfigMatched: &matched, HasSelection: true, Selection: store.ProviderSnapshot{Name: "official", Multiplier: "1"},
	}); err != nil {
		t.Fatal(err)
	}

	now = t0.Add(4 * time.Second)
	if err = database.RecordSelection(ctx, store.Selection{
		Client: "claude", ProviderName: "keyB", MultiplierSnapshot: "9", CredentialName: "other", SelectedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err = service.RecordHookDelivery(ctx, HookDelivery{
		Client: "claude", SessionID: "claude-session", HookEvent: "SessionStart", Source: "resume", DeliveryID: "claude-restart",
		HasSelection: true, Selection: store.ProviderSnapshot{Name: "keyB", Multiplier: "9", Credential: "other"},
	}); err != nil {
		t.Fatal(err)
	}
	if err = service.RecordHookDelivery(ctx, HookDelivery{
		Client: "codex", SessionID: "codex-session", HookEvent: "SessionStart", Source: "resume", DeliveryID: "codex-restart",
		HasSelection: true, Selection: store.ProviderSnapshot{Name: "codexB", Multiplier: "9", Credential: "other"},
	}); err != nil {
		t.Fatal(err)
	}

	resolver, err := service.loadReadPriceResolver(ctx, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, client, session, eventAt, sessionStart, provider, multiplier, quality string
	}{
		{"claude before first key", "claude", "claude-session", t0.Add(500 * time.Millisecond).Format(time.RFC3339Nano), t0.Format(time.RFC3339Nano), "official", "1", "exact"},
		{"claude after first key", "claude", "claude-session", t0.Add(1500 * time.Millisecond).Format(time.RFC3339Nano), t0.Format(time.RFC3339Nano), "custom", "3", "exact"},
		{"claude after rotation", "claude", "claude-session", t0.Add(2500 * time.Millisecond).Format(time.RFC3339Nano), t0.Format(time.RFC3339Nano), "custom", "3", "exact"},
		{"claude after removal", "claude", "claude-session", t0.Add(3500 * time.Millisecond).Format(time.RFC3339Nano), t0.Format(time.RFC3339Nano), "custom", "3", "exact"},
		{"claude after restart", "claude", "claude-session", t0.Add(4500 * time.Millisecond).Format(time.RFC3339Nano), t0.Format(time.RFC3339Nano), "keyB", "9", "exact"},
		{"codex spans global switch", "codex", "codex-session", t0.Add(3 * time.Second).Format(time.RFC3339Nano), t0.Add(100 * time.Millisecond).Format(time.RFC3339Nano), "codexA", "2", "exact"},
		{"codex after restart", "codex", "codex-session", t0.Add(4500 * time.Millisecond).Format(time.RFC3339Nano), t0.Add(100 * time.Millisecond).Format(time.RFC3339Nano), "codexB", "9", "exact"},
		{"timeline fallback stays at session start", "codex", "fallback-session", t0.Add(3 * time.Second).Format(time.RFC3339Nano), t0.Add(500 * time.Millisecond).Format(time.RFC3339Nano), "codexA", "2", "estimated"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			event := storedEvent{
				Event:        Event{Client: test.client, SessionID: test.session, EventAt: test.eventAt, Model: "fixture"},
				sessionStart: sql.NullString{String: test.sessionStart, Valid: true},
			}
			readAttribution, readErr := resolver.priceForEvent(event)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if readAttribution.provider != test.provider || readAttribution.multiplier != test.multiplier || readAttribution.quality != test.quality {
				t.Fatalf("read resolver = %#v, want provider=%s multiplier=%s quality=%s", readAttribution, test.provider, test.multiplier, test.quality)
			}
		})
	}
}

func TestReadPriceResolverClassifiesTimelineDeterminability(t *testing.T) {
	t0 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		client string
		// processObserved supplies a transcript-derived process start half a
		// second ahead of the session's first event. Without one the span opens
		// at first_at, which bounds the process from the wrong side.
		processObserved              bool
		selections                   []store.Selection
		wantProvider, wantMultiplier string
		wantQuality, wantReason      string
	}{
		{
			name: "codex without a switch is determinable", client: "codex",
			selections:   []store.Selection{{Client: "codex", ProviderName: "codexA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0}},
			wantProvider: "codexA", wantMultiplier: "2", wantQuality: "exact", wantReason: attributionReasonTimelineSnapshot,
		},
		{
			name: "codex spanning a switch remains inferred", client: "codex",
			selections: []store.Selection{
				{Client: "codex", ProviderName: "codexA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0},
				{Client: "codex", ProviderName: "codexB", MultiplierSnapshot: "9", CredentialName: "other", SelectedAt: t0.Add(time.Second)},
			},
			wantProvider: "codexA", wantMultiplier: "2", wantQuality: "estimated", wantReason: attributionReasonTimelineSnapshot,
		},
		// R1-F7 replaced the whole Claude branch with an unconditional
		// "estimated", on the premise that a transcript carries no process start.
		// It carries one, and these pairs separate what that evidence buys from
		// what holds without it.
		//
		// Without an observed start, one recorded provider is not enough: the
		// process may predate the timeline and still hold whatever the machine
		// was configured with before AgentDeck saw it.
		{
			name: "claude without a switch stays inferred when the start is unobserved", client: "claude",
			selections:   []store.Selection{{Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: t0}},
			wantProvider: "official", wantMultiplier: "1", wantQuality: "estimated", wantReason: attributionReasonTimelineSnapshot,
		},
		{
			name: "claude without a switch is determinable from an observed start", client: "claude",
			processObserved: true,
			selections:      []store.Selection{{Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: t0}},
			wantProvider:    "official", wantMultiplier: "1", wantQuality: "exact", wantReason: attributionReasonTimelineSnapshot,
		},
		// Writing the first credential re-authenticates a running process, so it
		// resolves either way: as the anchor every earlier start collapses onto,
		// and as a live transition inside an observed span.
		{
			name: "claude first key transition anchors an unobserved start", client: "claude",
			selections: []store.Selection{
				{Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: t0},
				{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0.Add(time.Second)},
			},
			wantProvider: "keyA", wantMultiplier: "2", wantQuality: "exact", wantReason: attributionReasonTimelineSnapshot,
		},
		{
			name: "claude first key transition is adopted live", client: "claude",
			processObserved: true,
			selections: []store.Selection{
				{Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: t0},
				{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0.Add(time.Second)},
			},
			wantProvider: "keyA", wantMultiplier: "2", wantQuality: "exact", wantReason: attributionReasonTimelineSnapshot,
		},
		// A timeline opening on a keyed state with no recorded prior state anchors
		// by decision, not by proof: the alternative requires a process older
		// than the whole timeline to still be billing, and refusing every such
		// store would leave `exact` unreachable on all existing data. The
		// assumption is carried in the fix record.
		{
			name: "claude keyed timeline start anchors when the prior state is unrecorded", client: "claude",
			selections: []store.Selection{
				{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0},
			},
			wantProvider: "keyA", wantMultiplier: "2", wantQuality: "exact", wantReason: attributionReasonTimelineSnapshot,
		},
		{
			name: "claude keyed timeline start resolves from an observed start", client: "claude",
			processObserved: true,
			selections: []store.Selection{
				{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0},
			},
			wantProvider: "keyA", wantMultiplier: "2", wantQuality: "exact", wantReason: attributionReasonTimelineSnapshot,
		},
		// A recorded prior state closes the gap the case above leaves open. The
		// first selection is the same keyed one, but it is now known to have
		// reached a client holding nothing, so it re-authenticated even a process
		// older than the timeline and anchors the walk without an observed start.
		{
			name: "claude first selection reaching a keyless client anchors", client: "claude",
			selections: []store.Selection{
				{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0, PriorKeyed: boolPointer(false)},
			},
			wantProvider: "keyA", wantMultiplier: "2", wantQuality: "exact", wantReason: attributionReasonTimelineSnapshot,
		},
		// A recorded keyed prior state is different from an unrecorded one, and
		// keeps its fail-closed: this is proof the client held something
		// AgentDeck never managed, and on a store only days old a process from
		// before that switch is ordinary rather than hypothetical.
		{
			name: "claude first selection replacing a recorded existing key does not anchor", client: "claude",
			selections: []store.Selection{
				{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0, PriorKeyed: boolPointer(true)},
			},
			wantProvider: "keyA", wantMultiplier: "2", wantQuality: "estimated", wantReason: attributionReasonTimelineSnapshot,
		},
		{
			name: "claude keyed rotation remains inferred without a reliable start", client: "claude",
			selections: []store.Selection{
				{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0},
				{Client: "claude", ProviderName: "keyB", MultiplierSnapshot: "9", CredentialName: "other", SelectedAt: t0.Add(time.Second)},
			},
			wantProvider: "keyA", wantMultiplier: "2", wantQuality: "estimated", wantReason: attributionReasonTimelineSnapshot,
		},
		{
			name: "claude key removal remains inferred without a reliable start", client: "claude",
			selections: []store.Selection{
				{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0},
				{Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: t0.Add(time.Second)},
			},
			wantProvider: "keyA", wantMultiplier: "2", wantQuality: "estimated", wantReason: attributionReasonTimelineSnapshot,
		},
		{
			name: "claude keyed session remains inferred across later global changes", client: "claude",
			selections: []store.Selection{
				{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0},
				{Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: t0.Add(time.Second)},
				{Client: "claude", ProviderName: "keyB", MultiplierSnapshot: "9", CredentialName: "other", SelectedAt: t0.Add(1500 * time.Millisecond)},
			},
			wantProvider: "keyA", wantMultiplier: "2", wantQuality: "estimated", wantReason: attributionReasonTimelineSnapshot,
		},
		{
			name: "event before the first selection is before adoption", client: "claude",
			selections:   []store.Selection{{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0.Add(time.Second)}},
			wantProvider: "unknown", wantMultiplier: "1", wantQuality: "unattributed", wantReason: attributionReasonBeforeAdoption,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			for _, selection := range test.selections {
				if err = database.RecordSelection(ctx, selection); err != nil {
					t.Fatal(err)
				}
			}

			service := New(database, "")
			resolver, err := service.loadReadPriceResolver(ctx, t0.Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			event := storedEvent{
				Event:        Event{Client: test.client, SessionID: "no-route", EventAt: t0.Add(2 * time.Second).Format(time.RFC3339Nano), Model: "fixture"},
				sessionStart: sql.NullString{String: t0.Add(100 * time.Millisecond).Format(time.RFC3339Nano), Valid: true},
			}
			if test.processObserved {
				event.processStart = sql.NullString{String: t0.Add(50 * time.Millisecond).Format(sessionStartLayout), Valid: true}
			}
			readAttribution, err := resolver.priceForEvent(event)
			if err != nil {
				t.Fatal(err)
			}
			if readAttribution.provider != test.wantProvider || readAttribution.multiplier != test.wantMultiplier || readAttribution.quality != test.wantQuality || readAttribution.reason != test.wantReason {
				t.Errorf("attribution = %#v, want %s/%s/%s/%s", readAttribution, test.wantProvider, test.wantMultiplier, test.wantQuality, test.wantReason)
			}
		})
	}
}

func TestReadPriceResolverKeepsPositionedTimelineGapUnattributed(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	provider, err := database.CreateProvider(ctx, store.Provider{
		Name: "gap", Endpoint: "https://gap.invalid", CredentialRef: "ref", Multiplier: "2", Clients: []store.ClientMapping{{Client: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	providerID := provider.ID
	if err = database.CreateOperation(ctx, store.Operation{
		ID: "missing-selection", Kind: "provider.use", State: "completed", ProviderID: &providerID, Client: "claude", StartedAt: t0, UpdatedAt: t0.Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}

	service := New(database, "")
	resolver, err := service.loadReadPriceResolver(ctx, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	event := storedEvent{
		Event:        Event{Client: "claude", SessionID: "gap", EventAt: t0.Add(3 * time.Second).Format(time.RFC3339Nano), Model: "fixture"},
		sessionStart: sql.NullString{String: t0.Add(2 * time.Second).Format(time.RFC3339Nano), Valid: true},
	}
	readAttribution, err := resolver.priceForEvent(event)
	if err != nil {
		t.Fatal(err)
	}
	if readAttribution.provider != "unknown" || readAttribution.quality != "unattributed" || readAttribution.reason != attributionReasonCoverageGap || readAttribution.spendEligible {
		t.Errorf("attribution = %#v, want unknown/unattributed/%s/not-spend-eligible", readAttribution, attributionReasonCoverageGap)
	}
}

func TestReadPriceResolverSortsMixedRFC3339RouteInstants(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(ctx, `
		INSERT INTO usage_session_routes(client,session_id,observed_at,provider,multiplier,via_wrapper,hook_event,source,quality,semantic_key) VALUES
		 ('claude','mixed','2026-08-04T00:00:00.5Z','half','2',0,'SessionStart','fixture','estimated','mixed-half'),
		 ('claude','mixed','2026-08-04T00:00:01Z','whole','3',0,'SessionStart','fixture','estimated','mixed-whole'),
		 ('claude','mixed','2026-08-04T00:00:01.5Z','one-half','4',0,'SessionStart','fixture','estimated','mixed-one-half'),
		 ('claude','mixed','2026-08-04T00:00:02Z','tie-a','5',0,'SessionStart','fixture','estimated','mixed-tie-a'),
		 ('claude','mixed','2026-08-04T00:00:02Z','tie-b','6',0,'SessionStart','fixture','estimated','mixed-tie-b')`); err != nil {
		t.Fatal(err)
	}

	service := New(database, "")
	resolver, err := service.loadReadPriceResolver(ctx, time.Date(2026, 8, 4, 1, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, eventAt, provider, multiplier string
	}{
		{"whole second sorts before longer fraction", "2026-08-04T00:00:01.25Z", "whole", "3"},
		{"equal instant uses the later id", "2026-08-04T00:00:02Z", "tie-b", "6"},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := storedEvent{Event: Event{Client: "claude", SessionID: "mixed", EventAt: test.eventAt, Model: "fixture"}}
			readAttribution, readErr := resolver.priceForEvent(event)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if readAttribution.provider != test.provider || readAttribution.multiplier != test.multiplier || readAttribution.quality != "exact" {
				t.Fatalf("read resolver = %#v, want %s/%s/exact", readAttribution, test.provider, test.multiplier)
			}
		})
	}
}

func TestRouteQualityMatchesDeterminabilityReference(t *testing.T) {
	type group struct {
		name, client, hookEvent, provider  string
		prior, current                     store.ProviderSnapshot
		priorFound                         bool
		priorCredentialFound, currentFound bool
		want                               string
		rows, events                       int
	}
	groups := []group{
		{"SessionStart codex", "codex", "SessionStart", "codexA", store.ProviderSnapshot{}, store.ProviderSnapshot{}, false, false, false, "exact", 104, 0},
		{"SessionStart claude", "claude", "SessionStart", "official", store.ProviderSnapshot{}, store.ProviderSnapshot{}, false, false, false, "exact", 31, 9953},
		{"ConfigChange same provider", "claude", "ConfigChange", "custom", store.ProviderSnapshot{Name: "custom", Credential: "default"}, store.ProviderSnapshot{Name: "custom", Credential: "default"}, true, true, true, "exact", 9, 810},
		{"ConfigChange no prior route uses official timeline", "claude", "ConfigChange", "custom", store.ProviderSnapshot{Name: "official"}, store.ProviderSnapshot{Name: "custom", Credential: "default"}, true, true, true, "exact", 15, 1350},
		{"ConfigChange no-key to first key", "claude", "ConfigChange", "custom", store.ProviderSnapshot{Name: "official"}, store.ProviderSnapshot{Name: "custom", Credential: "default"}, true, true, true, "exact", 3, 282},
		{"ConfigChange keyed removal", "claude", "ConfigChange", "official", store.ProviderSnapshot{Name: "custom", Credential: "default"}, store.ProviderSnapshot{Name: "official"}, true, true, true, "exact", 4, 534},
	}
	exactRows, estimatedRows := 0, 0
	exactClaudeEvents, estimatedClaudeEvents := 0, 0
	configChangeEvents, exactConfigChangeEvents := 0, 0
	for _, group := range groups {
		route := readSessionRoute{provider: group.provider, hookEvent: group.hookEvent}
		got := routeQuality(group.client, route, group.prior, group.current, group.priorFound, group.priorCredentialFound, group.currentFound)
		if got != group.want {
			t.Fatalf("%s quality = %q, want %q", group.name, got, group.want)
		}
		if got == "exact" {
			exactRows += group.rows
			exactClaudeEvents += group.events
		} else {
			estimatedRows += group.rows
			estimatedClaudeEvents += group.events
		}
		if group.hookEvent == "ConfigChange" {
			configChangeEvents += group.events
			if got == "exact" {
				exactConfigChangeEvents += group.events
			}
		}
	}
	if exactRows != 166 || estimatedRows != 0 {
		t.Fatalf("route classification = exact %d estimated %d, want 166/0 after four retained removals become determinable", exactRows, estimatedRows)
	}
	if exactClaudeEvents != 12929 || estimatedClaudeEvents != 0 || exactClaudeEvents+estimatedClaudeEvents != 12929 {
		t.Fatalf("Claude events = exact %d estimated %d total %d, want 12929/0/12929", exactClaudeEvents, estimatedClaudeEvents, exactClaudeEvents+estimatedClaudeEvents)
	}
	if configChangeEvents != 2976 {
		t.Fatalf("ConfigChange-positioned events = %d, want 2976; a blanket pre-cutoff exclusion would incorrectly hold all of them at estimated", configChangeEvents)
	}
	if exactConfigChangeEvents != 2976 {
		t.Fatalf("exact ConfigChange-positioned events = %d, want 2976 after retained legacy removals resolve through the prior route", exactConfigChangeEvents)
	}
}

func TestRouteQualityRequiresCredentialEvidenceForAttributionChange(t *testing.T) {
	route := readSessionRoute{provider: "custom", multiplier: "9", hookEvent: "ConfigChange"}
	prior := store.ProviderSnapshot{Name: "custom", Multiplier: "2"}
	if got := routeQuality("claude", route, prior, store.ProviderSnapshot{}, true, false, false); got != "estimated" {
		t.Fatalf("same-provider multiplier change quality = %q, want estimated without credential evidence", got)
	}
}

func TestConfigChangeAdoptionUsesCredentialSnapshotNotProviderName(t *testing.T) {
	for _, test := range []struct {
		name           string
		prior, current store.ProviderSnapshot
		wantRetain     bool
	}{
		{"custom provider without a key adopts its first key", store.ProviderSnapshot{Name: "relay-no-key"}, store.ProviderSnapshot{Name: "keyA", Credential: "default"}, false},
		{"official provider with a key retains it across rotation", store.ProviderSnapshot{Name: "official", Credential: "default"}, store.ProviderSnapshot{Name: "keyB", Credential: "other"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := configChangeRetainsPrior(test.prior, test.current); got != test.wantRetain {
				t.Fatalf("retain prior = %t, want %t", got, test.wantRetain)
			}
		})
	}
}

func TestResolveSessionAttributionDoesNotReadTimelineForSessionStartRoute(t *testing.T) {
	event := storedEvent{Event: Event{Client: "claude", SessionID: "session", EventAt: "2026-08-04T00:00:01Z"}}
	resolved, err := resolveSessionAttribution(
		event,
		func(string, string, time.Time) (sessionRouteMatch, bool, error) {
			return sessionRouteMatch{route: readSessionRoute{provider: "keyA", multiplier: "2", hookEvent: "SessionStart"}}, true, nil
		},
		func(string, time.Time) (store.ProviderSnapshot, error) {
			return store.ProviderSnapshot{}, errors.New("timeline must not be read")
		},
		func(string, time.Time) (bool, error) {
			t.Fatal("timeline coverage must not be read")
			return false, nil
		},
		func(string, time.Time, time.Time) ([]store.ProviderSnapshot, error) {
			t.Fatal("timeline changes must not be read")
			return nil, nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.provider != "keyA" || resolved.multiplier != "2" || resolved.quality != "exact" || resolved.reason != attributionReasonEffectiveRoute {
		t.Fatalf("resolved route = %#v, want keyA/2/exact/%s", resolved, attributionReasonEffectiveRoute)
	}
}

func TestReadPriceResolverExactRunRequiresProviderAndMultiplier(t *testing.T) {
	base := storedEvent{
		Event:    Event{Client: "codex", EventAt: "2026-08-04T00:00:00Z"},
		runID:    sql.NullInt64{Int64: 1, Valid: true},
		runExact: sql.NullInt64{Int64: 1, Valid: true},
	}
	for _, test := range []struct {
		name  string
		event storedEvent
	}{
		{"missing multiplier", func() storedEvent {
			event := base
			event.runProvider = sql.NullString{String: "official", Valid: true}
			return event
		}()},
		{"missing provider", func() storedEvent {
			event := base
			event.runMultiplier = sql.NullString{String: "1", Valid: true}
			return event
		}()},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := (readPriceResolver{}).priceForEvent(test.event); err == nil {
				t.Fatal("read resolver accepted invalid exact run")
			}
		})
	}
}

func TestReadPriceResolverClassifiesRouteEffectFromPriorState(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	t0 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	if err = database.RecordSelection(ctx, store.Selection{Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: t0}); err != nil {
		t.Fatal(err)
	}
	if err = database.RecordSelection(ctx, store.Selection{Client: "claude", ProviderName: "custom", MultiplierSnapshot: "2", SelectedAt: t0.Add(10 * time.Second)}); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `
		INSERT INTO usage_session_routes(client,session_id,observed_at,provider,multiplier,via_wrapper,hook_event,source,quality,semantic_key) VALUES
			 ('codex','codex-start','2026-08-04T00:00:01Z','codexA','2',0,'SessionStart','fixture','estimated','codex-start'),
			 ('codex','no-timeline','2026-08-04T00:00:02Z','codexB','3',0,'ConfigChange','fixture','estimated','codex-no-timeline-change'),
			 ('claude','claude-start','2026-08-04T00:00:01Z','official','1',0,'SessionStart','fixture','estimated','claude-start'),
			 ('claude','same','2026-08-04T00:00:01Z','custom','2',0,'SessionStart','fixture','estimated','same-start'),
			 ('claude','same','2026-08-04T00:00:02Z','custom','2',0,'ConfigChange','fixture','estimated','same-change'),
			 ('claude','unresolved-current-selection','2026-08-04T00:00:02Z','custom','2',0,'ConfigChange','fixture','estimated','no-prior-change'),
			 ('claude','no-prior-keyed','2026-08-04T00:00:11Z','official','1',0,'ConfigChange','fixture','estimated','no-prior-keyed-change'),
			 ('claude','unresolved-first-key-selection','2026-08-04T00:00:01Z','official','1',0,'SessionStart','fixture','estimated','first-key-start'),
		 ('claude','unresolved-first-key-selection','2026-08-04T00:00:02Z','custom','2',0,'ConfigChange','fixture','estimated','first-key-change'),
		 ('claude','removal','2026-08-04T00:00:01Z','custom','2',0,'SessionStart','fixture','estimated','removal-start'),
		 ('claude','removal','2026-08-04T00:00:02Z','official','1',0,'ConfigChange','fixture','estimated','removal-change'),
		 ('claude','unknown','2026-08-04T00:00:02Z','unknown','1',0,'ConfigChange','fixture','estimated','unknown-change')`); err != nil {
		t.Fatal(err)
	}
	service := New(database, "")
	resolver, err := service.loadReadPriceResolver(ctx, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		client, session, wantQuality, wantReason string
		eventAt, sessionStart                    time.Duration
	}{
		{"codex", "codex-start", "exact", "effective_route", 3 * time.Second, 500 * time.Millisecond},
		{"codex", "no-timeline", "estimated", "ambiguous_route", 3 * time.Second, 500 * time.Millisecond},
		{"codex", "before-adoption", "unattributed", "before_adoption", 3 * time.Second, 500 * time.Millisecond},
		{"claude", "future-selection", "unattributed", "before_adoption", 3 * time.Second, -500 * time.Millisecond},
		{"claude", "claude-start", "exact", "effective_route", 3 * time.Second, 500 * time.Millisecond},
		{"claude", "same", "exact", "effective_route", 3 * time.Second, 500 * time.Millisecond},
		{"claude", "unresolved-current-selection", "estimated", "ambiguous_route", 3 * time.Second, 500 * time.Millisecond},
		{"claude", "no-prior-keyed", "estimated", "ambiguous_route", 12 * time.Second, 10500 * time.Millisecond},
		{"claude", "unresolved-first-key-selection", "estimated", "ambiguous_route", 3 * time.Second, 500 * time.Millisecond},
		{"claude", "removal", "estimated", "ambiguous_route", 3 * time.Second, 500 * time.Millisecond},
		{"claude", "unknown", "estimated", "ambiguous_route", 3 * time.Second, 500 * time.Millisecond},
	}
	for _, test := range tests {
		t.Run(test.session, func(t *testing.T) {
			event := storedEvent{
				Event:        Event{Client: test.client, SessionID: test.session, EventAt: t0.Add(test.eventAt).Format(time.RFC3339Nano), Model: "fixture"},
				sessionStart: sql.NullString{String: t0.Add(test.sessionStart).Format(time.RFC3339Nano), Valid: true},
			}
			readAttribution, readErr := resolver.priceForEvent(event)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if readAttribution.quality != test.wantQuality || readAttribution.reason != test.wantReason {
				t.Fatalf("attribution = %#v, want %s/%s", readAttribution, test.wantQuality, test.wantReason)
			}
		})
	}
}

func TestSummaryUsesWholeSessionSpanForTimelineDeterminability(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	t0 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	for _, selection := range []store.Selection{
		{Client: "codex", ProviderName: "before", MultiplierSnapshot: "1", SelectedAt: t0},
		{Client: "codex", ProviderName: "after", MultiplierSnapshot: "2", SelectedAt: t0.Add(2 * time.Second)},
	} {
		if err = database.RecordSelection(ctx, selection); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = database.Exec(ctx, `
		INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES
		 ('codex','spanning','2026-08-04T00:00:01Z','2026-08-04T00:00:03Z');
		INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset) VALUES
		 ('before-switch','codex','spanning','before-switch','2026-08-04T00:00:01.5Z','fixture',1,'fixture',0)`); err != nil {
		t.Fatal(err)
	}
	service := New(database, "")
	summary, err := service.Summary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Counts["exact"] != 0 || summary.Counts["estimated"] != 1 || summary.AttributionReasons[attributionReasonTimelineSnapshot] != 1 {
		t.Fatalf("spanning-session attribution = counts %#v reasons %#v, want one estimated timeline snapshot", summary.Counts, summary.AttributionReasons)
	}
}

func TestReadPriceResolverFoldsLegacyClaudeRouteHistory(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	t0 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	for _, selection := range []store.Selection{
		{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "a", SelectedAt: t0},
		{Client: "claude", ProviderName: "keyB", MultiplierSnapshot: "9", CredentialName: "b", SelectedAt: t0.Add(time.Second)},
		{Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: t0.Add(2 * time.Second)},
	} {
		if err = database.RecordSelection(ctx, selection); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = database.Exec(ctx, `
		INSERT INTO usage_session_routes(client,session_id,observed_at,provider,multiplier,via_wrapper,hook_event,source,quality,semantic_key) VALUES
		 ('claude','route-before-first-at','2026-08-06T00:00:00Z','official','1',0,'ConfigChange','fixture','estimated','early-removal'),
		 ('claude','consecutive-retains','2026-08-04T00:00:00.1Z','keyA','2',0,'SessionStart','fixture','estimated','start'),
		 ('claude','consecutive-retains','2026-08-04T00:00:01.1Z','keyB','9',0,'ConfigChange','fixture','estimated','rotation'),
		 ('claude','consecutive-retains','2026-08-04T00:00:02.1Z','official','1',0,'ConfigChange','fixture','estimated','removal')`); err != nil {
		t.Fatal(err)
	}
	service := New(database, "")
	resolver, err := service.loadReadPriceResolver(ctx, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, session, provider, multiplier, sessionStart, eventAt string
	}{
		{"route long after selection uses matching session snapshot", "route-before-first-at", "official", "1", "2026-08-06T00:00:50Z", "2026-08-06T00:01:00Z"},
		{"consecutive retained routes keep the effective start", "consecutive-retains", "keyA", "2", "2026-08-04T00:00:00Z", "2026-08-04T00:00:03Z"},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := storedEvent{
				Event:        Event{Client: "claude", SessionID: test.session, EventAt: test.eventAt, Model: "fixture"},
				sessionStart: sql.NullString{String: test.sessionStart, Valid: true},
			}
			readAttribution, readErr := resolver.priceForEvent(event)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if readAttribution.provider != test.provider || readAttribution.multiplier != test.multiplier || readAttribution.quality != "exact" || readAttribution.reason != attributionReasonEffectiveRoute {
				t.Errorf("attribution = %#v, want %s/%s/exact/%s", readAttribution, test.provider, test.multiplier, attributionReasonEffectiveRoute)
			}
		})
	}
}

// A session whose own start is not observed still resolves when the transition
// in front of it is one a running process adopts: a process that started before
// it was re-authenticated there, one that started after began there, and both
// arrive at the same provider. R1-F7 read this shape as unresolvable and
// downgraded it; the two starts it could not tell apart do not differ.
func TestReadPriceResolverConvergesClaudeFallbackAcrossALiveAnchor(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	t0 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	for _, selection := range []store.Selection{
		{Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: t0},
		{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0.Add(time.Minute)},
	} {
		if err = database.RecordSelection(ctx, selection); err != nil {
			t.Fatal(err)
		}
	}
	service := New(database, "")
	resolver, err := service.loadReadPriceResolver(ctx, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	event := storedEvent{
		Event:        Event{Client: "claude", SessionID: "no-route", EventAt: t0.Add(3 * time.Minute).Format(time.RFC3339Nano), Model: "fixture"},
		sessionStart: sql.NullString{String: t0.Add(123300 * time.Millisecond).Format(time.RFC3339Nano), Valid: true},
	}
	readAttribution, err := resolver.priceForEvent(event)
	if err != nil {
		t.Fatal(err)
	}
	if readAttribution.provider != "keyA" || readAttribution.multiplier != "2" || readAttribution.quality != "exact" || readAttribution.reason != attributionReasonTimelineSnapshot {
		t.Errorf("attribution = %#v, want keyA/2/exact/%s", readAttribution, attributionReasonTimelineSnapshot)
	}
}

// The converse of the anchor case: the transition in front of an unobserved
// start is a key rotation, which a running process does not adopt. A process
// started before it still bills keyA, one started after bills keyB, and nothing
// in the store says which — so this one stays inferred.
func TestReadPriceResolverKeepsClaudeFallbackInferredAcrossAnUnadoptedSwitch(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	t0 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	for _, selection := range []store.Selection{
		{Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: t0},
		{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0.Add(time.Minute)},
		{Client: "claude", ProviderName: "keyB", MultiplierSnapshot: "9", CredentialName: "other", SelectedAt: t0.Add(2 * time.Minute)},
	} {
		if err = database.RecordSelection(ctx, selection); err != nil {
			t.Fatal(err)
		}
	}
	service := New(database, "")
	resolver, err := service.loadReadPriceResolver(ctx, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	event := storedEvent{
		Event:        Event{Client: "claude", SessionID: "no-route", EventAt: t0.Add(4 * time.Minute).Format(time.RFC3339Nano), Model: "fixture"},
		sessionStart: sql.NullString{String: t0.Add(3 * time.Minute).Format(time.RFC3339Nano), Valid: true},
	}
	readAttribution, err := resolver.priceForEvent(event)
	if err != nil {
		t.Fatal(err)
	}
	if readAttribution.quality != "estimated" || readAttribution.reason != attributionReasonTimelineSnapshot {
		t.Errorf("attribution = %#v, want estimated/%s", readAttribution, attributionReasonTimelineSnapshot)
	}
}

// With the process start observed, the rotation above is no longer ambiguous:
// the session demonstrably began after it, so it never held the earlier key.
// This is the whole point of capturing the transcript's first record.
func TestReadPriceResolverResolvesClaudeAcrossAnUnadoptedSwitchWithAProcessStart(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	t0 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	for _, selection := range []store.Selection{
		{Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: t0},
		{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2", CredentialName: "default", SelectedAt: t0.Add(time.Minute)},
		{Client: "claude", ProviderName: "keyB", MultiplierSnapshot: "9", CredentialName: "other", SelectedAt: t0.Add(2 * time.Minute)},
	} {
		if err = database.RecordSelection(ctx, selection); err != nil {
			t.Fatal(err)
		}
	}
	service := New(database, "")
	resolver, err := service.loadReadPriceResolver(ctx, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, processStart, wantQuality string
	}{
		{"observed start after the rotation", t0.Add(150 * time.Second).Format(time.RFC3339Nano), "exact"},
		// A transcript rewritten before it was first scanned reports an opening
		// record later than first_at. That is not a start, so it is ignored and
		// the session falls back to the anchor walk, which cannot resolve here.
		{"rewritten transcript reports a later opening record", t0.Add(210 * time.Second).Format(time.RFC3339Nano), "estimated"},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := storedEvent{
				Event:        Event{Client: "claude", SessionID: "no-route", EventAt: t0.Add(4 * time.Minute).Format(time.RFC3339Nano), Model: "fixture"},
				sessionStart: sql.NullString{String: t0.Add(3 * time.Minute).Format(time.RFC3339Nano), Valid: true},
				processStart: sql.NullString{String: test.processStart, Valid: true},
			}
			readAttribution, readErr := resolver.priceForEvent(event)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if readAttribution.quality != test.wantQuality {
				t.Errorf("quality = %q, want %q (attribution %#v)", readAttribution.quality, test.wantQuality, readAttribution)
			}
		})
	}
}

func TestReadPriceResolverRetainsPriorForLegacyClaudeConfigChange(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	t0 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	for _, selection := range []store.Selection{
		{Client: "claude", ProviderName: "cubence", MultiplierSnapshot: "1.2", CredentialName: "default", SelectedAt: t0},
		{Client: "claude", ProviderName: "official", MultiplierSnapshot: "1", SelectedAt: t0.Add(time.Second)},
		{Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "3", CredentialName: "default", SelectedAt: t0.Add(3 * time.Second)},
		{Client: "claude", ProviderName: "keyB", MultiplierSnapshot: "9", CredentialName: "other", SelectedAt: t0.Add(4 * time.Second)},
	} {
		if err = database.RecordSelection(ctx, selection); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = database.Exec(ctx, `
		INSERT INTO usage_session_routes(client,session_id,observed_at,provider,multiplier,via_wrapper,hook_event,source,quality,semantic_key) VALUES
		 ('claude','legacy-removal','2026-08-04T00:00:00.1Z','cubence','1.2',0,'SessionStart','fixture','estimated','legacy-start'),
		 ('claude','legacy-removal','2026-08-04T00:00:01.1Z','official','1',0,'ConfigChange','fixture','estimated','legacy-removal'),
		 ('claude','legacy-rotation','2026-08-04T00:00:03.1Z','keyA','3',0,'SessionStart','fixture','estimated','legacy-rotation-start'),
		 ('claude','legacy-rotation','2026-08-04T00:00:04.1Z','keyB','9',0,'ConfigChange','fixture','estimated','legacy-rotation-change')`); err != nil {
		t.Fatal(err)
	}

	service := New(database, "")
	resolver, err := service.loadReadPriceResolver(ctx, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, session, provider, multiplier string
		startAt, eventAt                    time.Time
	}{
		{"key removal", "legacy-removal", "cubence", "1.2", t0, t0.Add(2 * time.Second)},
		{"key rotation", "legacy-rotation", "keyA", "3", t0.Add(3 * time.Second), t0.Add(5 * time.Second)},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := storedEvent{
				Event:        Event{Client: "claude", SessionID: test.session, EventAt: test.eventAt.Format(time.RFC3339Nano), Model: "fixture"},
				sessionStart: sql.NullString{String: test.startAt.Format(time.RFC3339Nano), Valid: true},
			}
			readAttribution, readErr := resolver.priceForEvent(event)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if readAttribution.provider != test.provider || readAttribution.multiplier != test.multiplier || readAttribution.quality != "exact" || readAttribution.reason != attributionReasonEffectiveRoute {
				t.Errorf("attribution = %#v, want %s/%s/exact/%s", readAttribution, test.provider, test.multiplier, attributionReasonEffectiveRoute)
			}
		})
	}
}

// TestPriceForEventIgnoresObservationsAndPricesThroughRetainedRoute is Task
// 3's required cost-consequence coverage: sessionRouteAt and priceForEvent
// are untouched by the prior-state classifier and never read
// usage_session_observations, so an event in a session whose matched
// ConfigChange the classifier retained (an unadopted key rotation) still
// prices at the prior provider's multiplier, not the new selection's, even
// though the retained delivery left its own observation row.
func TestPriceForEventIgnoresObservationsAndPricesThroughRetainedRoute(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	service := New(s, "")
	now := time.Date(2026, 8, 4, 0, 0, 1, 0, time.UTC)
	service.Now = func() time.Time { return now }

	if err := service.RecordHookDelivery(ctx, HookDelivery{Client: "claude", SessionID: "session", HookEvent: "SessionStart", Source: "startup", DeliveryID: "start", HasSelection: true, Selection: store.ProviderSnapshot{Name: "keyA", Multiplier: "2", Credential: "default"}}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	matched := true
	if err := service.RecordHookDelivery(ctx, HookDelivery{Client: "claude", SessionID: "session", HookEvent: "ConfigChange", Source: "user_settings", DeliveryID: "rotate", ConfigMatched: &matched, HasSelection: true, Selection: store.ProviderSnapshot{Name: "keyB", Multiplier: "9", Credential: "other"}}); err != nil {
		t.Fatal(err)
	}

	var observations, routes int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_session_observations WHERE session_id='session'`).Scan(&observations); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_session_routes WHERE session_id='session'`).Scan(&routes); err != nil {
		t.Fatal(err)
	}
	if observations != 2 || routes != 1 {
		t.Fatalf("observations=%d routes=%d, want 2/1 (the rotation leaves an observation but no new route)", observations, routes)
	}

	resolver, err := service.loadReadPriceResolver(ctx, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	after, err := resolver.priceForEvent(storedEvent{Event: Event{Client: "claude", SessionID: "session", EventAt: now.Add(time.Minute).Format(time.RFC3339Nano), Model: "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	if after.provider != "keyA" || after.multiplier != "2" {
		t.Fatalf("post-rotation attribution = %#v, want the prior provider keyA at multiplier 2", after)
	}
}

// TestSessionStartedAfterSwitchAttributesNewSelectionAndRestartAdopts covers
// the regression Task 3 could plausibly introduce by suppressing a matched
// ConfigChange's route write: suppressing the write must not make the old
// route permanent. A session that starts after the switch still attributes
// from its own SessionStart, and a restart of the spanning session resolves
// to the new selection once it actually starts under it.
func TestSessionStartedAfterSwitchAttributesNewSelectionAndRestartAdopts(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	service := New(s, "")
	now := time.Date(2026, 8, 4, 0, 0, 1, 0, time.UTC)
	service.Now = func() time.Time { return now }

	if err := service.RecordHookDelivery(ctx, HookDelivery{Client: "claude", SessionID: "spanning", HookEvent: "SessionStart", Source: "startup", DeliveryID: "spanning-start", HasSelection: true, Selection: store.ProviderSnapshot{Name: "keyA", Multiplier: "2", Credential: "default"}}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	matched := true
	if err := service.RecordHookDelivery(ctx, HookDelivery{Client: "claude", SessionID: "spanning", HookEvent: "ConfigChange", Source: "user_settings", DeliveryID: "spanning-rotate", ConfigMatched: &matched, HasSelection: true, Selection: store.ProviderSnapshot{Name: "keyB", Multiplier: "9", Credential: "other"}}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	newSessionAt := now
	if err := service.RecordHookDelivery(ctx, HookDelivery{Client: "claude", SessionID: "after-switch", HookEvent: "SessionStart", Source: "startup", DeliveryID: "after-switch-start", HasSelection: true, Selection: store.ProviderSnapshot{Name: "keyB", Multiplier: "9", Credential: "other"}}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	restartAt := now
	if err := service.RecordHookDelivery(ctx, HookDelivery{Client: "claude", SessionID: "spanning", HookEvent: "SessionStart", Source: "resume", DeliveryID: "spanning-restart", HasSelection: true, Selection: store.ProviderSnapshot{Name: "keyB", Multiplier: "9", Credential: "other"}}); err != nil {
		t.Fatal(err)
	}

	resolver, err := service.loadReadPriceResolver(ctx, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	newSessionPrice, err := resolver.priceForEvent(storedEvent{Event: Event{Client: "claude", SessionID: "after-switch", EventAt: newSessionAt.Add(time.Millisecond).Format(time.RFC3339Nano), Model: "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	if newSessionPrice.provider != "keyB" || newSessionPrice.multiplier != "9" {
		t.Fatalf("session started after the switch = %#v, want keyB/9", newSessionPrice)
	}
	afterRestartPrice, err := resolver.priceForEvent(storedEvent{Event: Event{Client: "claude", SessionID: "spanning", EventAt: restartAt.Add(time.Millisecond).Format(time.RFC3339Nano), Model: "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	if afterRestartPrice.provider != "keyB" || afterRestartPrice.multiplier != "9" {
		t.Fatalf("spanning session after restart = %#v, want keyB/9", afterRestartPrice)
	}
}

func TestSessionsRetainsSessionStartProviderCost(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	service := New(s, "")
	service.Now = func() time.Time { return time.Date(2026, 7, 13, 1, 0, 0, 0, time.UTC) }
	if err = service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Exec(ctx, `
		INSERT INTO providers(id,name,endpoint,credential_ref,multiplier,created_at,updated_at) VALUES
			(1,'double','https://fixture.invalid','ref','2','2026-07-13T00:00:00Z','2026-07-13T00:00:00Z');
		INSERT INTO provider_selections(provider_id,client,provider_name_snapshot,endpoint_snapshot,multiplier_snapshot,selected_at) VALUES
			(1,'codex','double','https://fixture.invalid','2','2026-07-13T00:00:00Z');
		INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES
			('codex','session','2026-07-13T00:30:00Z','2026-07-13T00:30:00Z');
		INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset) VALUES
			('event','codex','session','event','2026-07-13T00:30:00Z','gpt-5.4',1000000,'fixture',0)`); err != nil {
		t.Fatal(err)
	}
	sessions, err := service.Sessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ProviderCost == nil || *sessions[0].ProviderCost != "5.000000000" || len(sessions[0].Warnings) != 0 {
		t.Fatalf("sessions = %#v", sessions)
	}
}

func TestExactRunBindsOnlyItsTimeRangeAndStaleRecovery(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	service := New(s, "")
	now := time.Date(2026, 7, 13, 2, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	_, err = s.Exec(ctx, `INSERT INTO providers(id,name,endpoint,credential_ref,multiplier,created_at,updated_at) VALUES(1,'p','https://fixture.invalid','ref','2','2026-07-13T00:00:00Z','2026-07-13T00:00:00Z'); INSERT INTO provider_selections(provider_id,client,provider_name_snapshot,endpoint_snapshot,multiplier_snapshot,selected_at) VALUES(1,'codex','p','https://fixture.invalid','2','2026-07-13T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	run, start, err := service.StartRun(ctx, "codex", 123)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Exec(ctx, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash) VALUES('f','fixture',10,0,''); INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset) VALUES('inside','codex','s','i','2026-07-13T02:00:00Z','gpt-5.4','f',1),('outside','codex','s','o','2026-07-13T01:59:59Z','gpt-5.4','f',2); UPDATE usage_source_files SET cursor=2,prefix_hash='end' WHERE path='f'`)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if err = service.EndRun(ctx, run, "codex", start); err != nil {
		t.Fatal(err)
	}
	var bound int
	if err = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM usage_run_bindings WHERE run_id=?`, run).Scan(&bound); err != nil || bound != 1 {
		t.Fatalf("bindings=%d err=%v", bound, err)
	}
	if _, _, err = service.StartRun(ctx, "codex", 124); err != nil {
		t.Fatal(err)
	}
	_, err = s.Exec(ctx, "UPDATE usage_runs SET process_pid=999999 WHERE ended_at IS NULL")
	if err != nil {
		t.Fatal(err)
	}
	if recovered, err := service.RecoverStaleRuns(ctx); err != nil || recovered != 1 {
		t.Fatalf("recovered=%d err=%v", recovered, err)
	}
}

// A background scan may commit while a run starts.
func TestStartRunWaitsForAConcurrentCommit(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "state")
	s, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Exec(ctx, `INSERT INTO providers(id,name,endpoint,credential_ref,multiplier,created_at,updated_at) VALUES(1,'p','https://fixture.invalid','ref','2','2026-07-13T00:00:00Z','2026-07-13T00:00:00Z'); INSERT INTO provider_selections(provider_id,client,provider_name_snapshot,endpoint_snapshot,multiplier_snapshot,selected_at) VALUES(1,'codex','p','https://fixture.invalid','2','2026-07-13T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	other, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	tx, err := other.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE providers SET updated_at='2026-07-14T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	service := New(s, "")
	service.ClientProcesses = func(string) ([]int, error) { return nil, nil }
	// The lock holder never commits: the first statement must meet the lock. A
	// statement that reads before it would leave the insert to fail instead.
	s.DB.SetMaxOpenConns(1)
	if _, err = s.DB.Exec("PRAGMA busy_timeout=20"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.StartRun(ctx, "codex", 123); err == nil || !strings.Contains(err.Error(), "SQLITE_BUSY") || strings.Contains(err.Error(), "exact run overlap") {
		t.Fatalf("err=%v", err)
	}
	if _, err = s.DB.Exec("PRAGMA busy_timeout=60000"); err != nil {
		t.Fatal(err)
	}
	committed := make(chan error, 1)
	service.ClientProcesses = func(string) ([]int, error) {
		time.AfterFunc(100*time.Millisecond, func() { committed <- tx.Commit() })
		return nil, nil
	}
	run, _, err := service.StartRun(ctx, "codex", 123)
	if err != nil {
		t.Fatal(err)
	}
	if err = <-committed; err != nil {
		t.Fatal(err)
	}
	if exact, reason, err := service.RunStatus(ctx, run); err != nil || !exact || reason != "" {
		t.Fatalf("exact=%t reason=%q err=%v", exact, reason, err)
	}
}

func TestStartRunUsesCompletedOfficialSwitch(t *testing.T) {
	for _, withPriorBearer := range []bool{false, true} {
		name := "clean"
		if withPriorBearer {
			name = "after-bearer"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			base := time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC)
			if withPriorBearer {
				created, createErr := s.CreateProvider(ctx, store.Provider{Name: "bearer", Endpoint: "https://provider.example", CredentialRef: "ref", Multiplier: "7", Clients: []store.ClientMapping{{Client: "codex"}}})
				if createErr != nil {
					t.Fatal(createErr)
				}
				providerID := created.ID
				if err := s.CreateOperation(ctx, store.Operation{ID: "bearer", Kind: "provider.use", State: "completed", ProviderID: &providerID, Client: "codex", StartedAt: base, UpdatedAt: base.Add(time.Second)}); err != nil {
					t.Fatal(err)
				}
				if err := s.RecordSelection(ctx, store.Selection{ProviderID: created.ID, Client: "codex", MultiplierSnapshot: "7", SelectedAt: base.Add(500 * time.Millisecond)}); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.CreateOperation(ctx, store.Operation{ID: "official", Kind: "provider.use", State: "completed", Client: "codex", StartedAt: base.Add(2 * time.Second), UpdatedAt: base.Add(3 * time.Second)}); err != nil {
				t.Fatal(err)
			}
			service := New(s, "")
			service.Now = func() time.Time { return base.Add(4 * time.Second) }
			runID, _, err := service.StartRun(ctx, "codex", 123)
			if err != nil {
				t.Fatal(err)
			}
			var providerName, multiplier string
			if err := s.DB.QueryRowContext(ctx, "SELECT provider,multiplier FROM usage_runs WHERE id=?", runID).Scan(&providerName, &multiplier); err != nil {
				t.Fatal(err)
			}
			if providerName != "official" || multiplier != "1" {
				t.Fatalf("official run provider=%q multiplier=%q", providerName, multiplier)
			}
		})
	}
}

func TestExactRunUsesByteRangeAndExternalOverlapDowngrades(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	service := New(s, "")
	now := time.Date(2026, 7, 13, 2, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	service.ClientProcesses = func(string) ([]int, error) { return []int{777}, nil }
	_, err = s.Exec(ctx, `INSERT INTO providers(id,name,endpoint,credential_ref,multiplier,created_at,updated_at) VALUES(1,'p','x','r','2','2026-07-13T00:00:00Z','2026-07-13T00:00:00Z'); INSERT INTO provider_selections(provider_id,client,provider_name_snapshot,endpoint_snapshot,multiplier_snapshot,selected_at) VALUES(1,'codex','p','x','2','2026-07-13T00:00:00Z'); INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash) VALUES('f','i',9,5,'start')`)
	if err != nil {
		t.Fatal(err)
	}
	run, start, err := service.StartRun(ctx, "codex", 1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Exec(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset) VALUES('old','codex','s','old','2026-07-13T02:00:00Z','gpt','f',4),('new','codex','s','new','2026-01-01T00:00:00Z','gpt','f',5); UPDATE usage_source_files SET cursor=9,prefix_hash='end' WHERE path='f'`)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.EndRun(ctx, run, "codex", start); err != nil {
		t.Fatal(err)
	}
	var bindings, exact int
	if err = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM usage_run_bindings WHERE run_id=?`, run).Scan(&bindings); err != nil || bindings != 1 {
		t.Fatalf("bindings=%d %v", bindings, err)
	}
	if err = s.DB.QueryRowContext(ctx, `SELECT exact FROM usage_runs WHERE id=?`, run).Scan(&exact); err != nil || exact != 0 {
		t.Fatalf("exact=%d %v", exact, err)
	}
}

func TestOfficialOverridesRetainCatalogComponentsAndProvenance(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	service := New(s, "")
	service.Now = func() time.Time { return time.Date(2026, 7, 13, 0, 0, 0, 0, time.UTC) }
	if err = service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if err = service.ImportOfficialOverrides(ctx, []OfficialOverride{{Model: "gpt-5.4", Provider: "openai", SourceURL: "https://openai.example/pricing", EffectiveFrom: time.Date(2026, 7, 12, 0, 0, 0, 0, time.UTC), Prices: map[string]string{"output": "9"}}}); err != nil {
		t.Fatal(err)
	}
	_, err = s.Exec(ctx, `INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES('codex','s','2026-07-13T00:00:00Z','2026-07-13T00:00:00Z'); INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset) VALUES('e','codex','s','e','2026-07-13T00:00:00Z','gpt-5.4',1000000,1000000,'f',0)`)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := service.Summary(ctx)
	if err != nil || summary.CatalogBaseCost == nil || *summary.CatalogBaseCost != "11.500000000" {
		base := ""
		if summary.CatalogBaseCost != nil {
			base = *summary.CatalogBaseCost
		}
		t.Fatalf("base=%s summary=%+v err=%v", base, summary, err)
	}
	history, err := service.PriceHistory(ctx)
	if err != nil || len(history) != 2 || history[0].SourceKind != "official" {
		t.Fatalf("history=%v err=%v", history, err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type priceStateSnapshot struct {
	history []PriceCatalog
	status  map[string]any
	prices  []EffectivePrice
}

func seedPriceState(t *testing.T) (*Service, priceStateSnapshot) {
	t.Helper()
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close price state: %v", err)
		}
	})
	service := New(database, "")
	service.Now = func() time.Time { return time.Date(2026, 7, 23, 0, 0, 0, 0, time.UTC) }
	body := `{"gpt-existing":{"litellm_provider":"openai","input_cost_per_token":0.000002,"output_cost_per_token":0.00001,"cache_read_input_token_cost":0.0000002}}`
	if _, err = service.UpdateLiteLLM(ctx, strings.Repeat("a", 40), &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}); err != nil {
		t.Fatalf("seed price state: %v", err)
	}
	return service, capturePriceState(t, service)
}

func capturePriceState(t *testing.T, service *Service) priceStateSnapshot {
	t.Helper()
	ctx := context.Background()
	history, err := service.PriceHistory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	status, err := service.PriceStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	prices, err := service.PriceList(ctx, "openai", "gpt-existing")
	if err != nil {
		t.Fatal(err)
	}
	return priceStateSnapshot{history: history, status: status, prices: prices}
}

func requirePriceState(t *testing.T, service *Service, before priceStateSnapshot) {
	t.Helper()
	after := capturePriceState(t, service)
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("failed refresh changed price state: before=%#v after=%#v", before, after)
	}
}

type repeatedByteReader struct{ remaining int64 }

func (r *repeatedByteReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	for i := range p {
		p[i] = 'x'
	}
	r.remaining -= int64(len(p))
	return len(p), nil
}

func TestScanDeduplicatesAndKeepsPartialLineForNextScan(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	state := filepath.Join(root, "state")
	s, err := store.Open(context.Background(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	path := filepath.Join(home, ".codex", "sessions", "x.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	rows := []map[string]any{{"type": "session_meta", "timestamp": "2026-07-13T10:00:00Z", "payload": map[string]any{"session_id": "s"}}, {"type": "turn_context", "timestamp": "2026-07-13T10:00:01Z", "payload": map[string]any{"turn_id": "t", "model": "gpt-5.4"}}}
	var raw []byte
	for _, row := range rows {
		b, _ := json.Marshal(row)
		raw = append(raw, append(b, '\n')...)
	}
	event, _ := json.Marshal(map[string]any{"type": "event_msg", "timestamp": "2026-07-13T10:00:02Z", "payload": map[string]any{"type": "token_count", "info": map[string]any{"last_token_usage": map[string]any{"input_tokens": 10}}}})
	if err := os.WriteFile(path, append(raw, event...), 0600); err != nil {
		t.Fatal(err)
	}
	service := New(s, home)
	first, err := service.Scan(context.Background())
	if err != nil || first["imported"] != 0 {
		t.Fatalf("first = %#v, %v", first, err)
	}
	if err := os.WriteFile(path, append(append(raw, event...), '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := service.Scan(context.Background())
	if err != nil || second["imported"] != 1 {
		t.Fatalf("second = %#v, %v", second, err)
	}
	third, err := service.Scan(context.Background())
	if err != nil || third["imported"] != 0 {
		t.Fatalf("third = %#v, %v", third, err)
	}
}

type scanProgressRecorder struct {
	starts  int
	stops   int
	updates []ScanProgress
}

func (r *scanProgressRecorder) Start()                       { r.starts++ }
func (r *scanProgressRecorder) Update(progress ScanProgress) { r.updates = append(r.updates, progress) }
func (r *scanProgressRecorder) Stop()                        { r.stops++ }

func TestScanAndRebuildReportProcessedAndTotalSourceFiles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for _, name := range []string{"one.jsonl", "two.jsonl"} {
		path := filepath.Join(home, ".codex", "sessions", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	service := New(database, home)
	progress := &scanProgressRecorder{}
	service.Progress = progress
	if _, err := service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if progress.starts != 1 || progress.stops != 1 {
		t.Fatalf("scan progress lifecycle starts=%d stops=%d", progress.starts, progress.stops)
	}
	want := []ScanProgress{{Total: 2}, {Processed: 1, Total: 2}, {Processed: 2, Total: 2}}
	if !reflect.DeepEqual(progress.updates, want) {
		t.Fatalf("scan progress=%#v want=%#v", progress.updates, want)
	}
	progress.starts, progress.stops, progress.updates = 0, 0, nil
	if _, err := service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	wantSkipped := []ScanProgress{{Total: 2}, {Processed: 1, Skipped: 1, Total: 2}, {Processed: 2, Skipped: 2, Total: 2}}
	if !reflect.DeepEqual(progress.updates, wantSkipped) {
		t.Fatalf("unchanged scan progress=%#v want=%#v", progress.updates, wantSkipped)
	}
	progress.starts, progress.stops, progress.updates = 0, 0, nil
	if _, _, err := service.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	if progress.starts != 1 || progress.stops != 1 {
		t.Fatalf("rebuild progress lifecycle starts=%d stops=%d", progress.starts, progress.stops)
	}
	if !reflect.DeepEqual(progress.updates, want) {
		t.Fatalf("rebuild progress=%#v want=%#v", progress.updates, want)
	}
}

// This sequence fixes the scanner's mutation contract: an append and a
// completed partial line advance normally; equal-prefix and growing rewrites,
// truncation, replacement, and an archive move rebuild only that source while
// stable event keys prevent duplicate logical usage.
func TestScanSourceMutationScenarios(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	s, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	path := filepath.Join(home, ".codex", "sessions", "a.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	line := func(v map[string]any) []byte { b, _ := json.Marshal(v); return append(b, '\n') }
	meta := line(map[string]any{"type": "session_meta", "payload": map[string]any{"session_id": "s"}})
	turn := line(map[string]any{"type": "turn_context", "payload": map[string]any{"turn_id": "t", "model": "gpt-5.4"}})
	event := func(id string) []byte {
		return line(map[string]any{"type": "event_msg", "timestamp": "2026-07-13T00:00:00Z", "payload": map[string]any{"type": "token_count", "info": map[string]any{"last_token_usage": map[string]any{"input_tokens": float64(len(id))}}}})
	}
	writeScan := func(data []byte) {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := New(s, home).Scan(ctx); err != nil {
			t.Fatal(err)
		}
	}
	base := append(append([]byte{}, meta...), turn...)
	writeScan(append(base, event("one")...))                          // initial
	writeScan(append(append(base, event("one")...), event("two")...)) // append
	partial := event("three")
	if err := os.WriteFile(path, append(append(base, event("one")...), partial[:len(partial)-1]...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(s, home).Scan(ctx); err != nil {
		t.Fatal(err)
	} // partial
	writeScan(append(append(base, event("one")...), partial...)) // completed partial / growing rewrite
	writeScan(append(base, event("four")...))                    // equal-prefix replacement
	writeScan(append(base, event("f")...))                       // truncate
	writeScan(append(base, event("replacement")...))             // replacement
	archive := filepath.Join(home, ".codex", "archived_sessions", "a.jsonl")
	if err := os.MkdirAll(filepath.Dir(archive), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, archive); err != nil {
		t.Fatal(err)
	}
	if _, err := New(s, home).Scan(ctx); err != nil {
		t.Fatal(err)
	} // archive move
	var n int
	if err := s.DB.QueryRowContext(ctx, "SELECT count(*) FROM usage_events").Scan(&n); err != nil || n != 1 {
		t.Fatalf("events=%d err=%v", n, err)
	}
}

// Regression coverage for a fixed accidental quadratic: the line-splitting
// loop in scanFileMode used to call strings.IndexByte(string(line), '\n'),
// and converting the remaining buffer to a string copies it on every
// iteration, making cost O(lines^2) rather than O(fileSize). A wall-clock
// threshold would be flaky in CI, so this asserts the growth ratio instead:
// quadrupling the line count should cost close to 4x (linear), not the ~16x+
// a quadratic algorithm would produce.
func TestScanCostScalesLinearlyNotQuadraticallyWithLineCount(t *testing.T) {
	ctx := context.Background()
	const baseLines = 2000
	const scaleFactor = 4
	const padLen = 100

	// Cross-package parallelism under `go test ./...` can stall any single
	// sample, so each size is measured a few times and the minimum kept — the
	// standard fix for scheduler noise in wall-clock microbenchmarks, since a
	// contended run can only inflate a sample, never deflate it below the
	// uncontended cost.
	const samples = 3
	measure := func(lineCount int) time.Duration {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		path := filepath.Join(home, ".codex", "sessions", "scale.jsonl")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		var data []byte
		for i := 0; i < lineCount; i++ {
			b, _ := json.Marshal(map[string]any{"type": "irrelevant", "index": i, "pad": strings.Repeat("x", padLen)})
			data = append(data, append(b, '\n')...)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		var best time.Duration
		for attempt := 0; attempt < samples; attempt++ {
			state := filepath.Join(root, fmt.Sprintf("state-%d", attempt))
			s, err := store.Open(ctx, state)
			if err != nil {
				t.Fatal(err)
			}
			service := New(s, home)
			start := time.Now()
			if _, err := service.Scan(ctx); err != nil {
				s.Close()
				t.Fatal(err)
			}
			if elapsed := time.Since(start); best == 0 || elapsed < best {
				best = elapsed
			}
			s.Close()
		}
		return best
	}

	base := measure(baseLines)
	scaled := measure(baseLines * scaleFactor)
	ratio := float64(scaled) / float64(base)
	const maxRatio = scaleFactor * 2 // linear predicts ~4x; quadratic predicts ~16x+
	if ratio > maxRatio {
		t.Fatalf("scan cost scaled %.1fx for a %dx larger file (base=%v, scaled=%v); expected roughly linear growth (<= %.1fx) — check for a reintroduced quadratic cost in the line-splitting loop", ratio, scaleFactor, base, scaled, float64(maxRatio))
	}
}

func TestRemovedSourceRetainsCheckpointsEventsRunsAndSessionAggregation(t *testing.T) {
	ctx := context.Background()
	root, home := t.TempDir(), filepath.Join(t.TempDir(), "home")
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	path := filepath.Join(home, ".codex", "sessions", "removed.jsonl")
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	contents := `{"type":"session_meta","payload":{"session_id":"removed"}}` + "\n" + `{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}` + "\n" + `{"type":"event_msg","timestamp":"2026-07-15T00:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10}}}}` + "\n"
	if err = os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	service := New(database, home)
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason) VALUES(99,'codex','official','1','2026-07-15T00:00:00Z','2026-07-15T00:01:00Z',1,''); INSERT INTO usage_run_sources(run_id,path,start_offset,start_hash) VALUES(99,?,0,'')`, path); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	inventory, err := service.Inventory(ctx)
	if err != nil || len(inventory.Removed) != 1 || inventory.Removed[0] != path {
		t.Fatalf("removed inventory = %#v, %v", inventory, err)
	}
	if _, err = service.ScanInventory(ctx, inventory); err != nil {
		t.Fatal(err)
	}
	for table, query := range map[string]string{
		"source":     "SELECT count(*) FROM usage_source_files WHERE changed_at=-2",
		"event":      "SELECT count(*) FROM usage_events",
		"session":    "SELECT count(*) FROM usage_sessions",
		"run source": "SELECT count(*) FROM usage_run_sources",
	} {
		var count int
		if err = database.DB.QueryRowContext(ctx, query).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s count = %d, %v", table, count, err)
		}
	}
}

func TestStableInventoryCheckpointDoesNotSwallowConcurrentAppend(t *testing.T) {
	ctx := context.Background()
	root, home := t.TempDir(), filepath.Join(t.TempDir(), "home")
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	path := filepath.Join(home, ".codex", "sessions", "race.jsonl")
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	prefix := `{"type":"session_meta","payload":{"session_id":"race"}}` + "\n" + `{"type":"turn_context","payload":{"turn_id":"one","model":"gpt-5.4"}}` + "\n" + `{"type":"event_msg","timestamp":"2026-07-15T00:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1}}}}` + "\n"
	if err = os.WriteFile(path, []byte(prefix), 0o600); err != nil {
		t.Fatal(err)
	}
	service := New(database, home)
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	inventory, err := service.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	appendix := `{"type":"turn_context","payload":{"turn_id":"two","model":"gpt-5.4"}}` + "\n" + `{"type":"event_msg","timestamp":"2026-07-15T00:01:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":2}}}}` + "\n"
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString(appendix); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ScanInventory(ctx, inventory); err != nil {
		t.Fatal(err)
	}
	current, err := service.InventoryFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, _, err := database.Setting(ctx, "watch.fingerprint.usage")
	if err != nil || checkpoint == current {
		t.Fatalf("checkpoint swallowed append: checkpoint=%q current=%q err=%v", checkpoint, current, err)
	}
	result, err := service.Scan(ctx)
	if err != nil || result["imported"] != 1 {
		t.Fatalf("follow-up scan = %#v, %v", result, err)
	}
}

func TestScanAcceptsContinuousAppendAfterInventorySnapshot(t *testing.T) {
	ctx := context.Background()
	root, home := t.TempDir(), filepath.Join(t.TempDir(), "home")
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	path := filepath.Join(home, ".codex", "sessions", "continuous.jsonl")
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	line := func(value map[string]any) []byte {
		encoded, marshalErr := json.Marshal(value)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		return append(encoded, '\n')
	}
	contents := append([]byte{}, line(map[string]any{"type": "session_meta", "payload": map[string]any{"session_id": "continuous"}})...)
	contents = append(contents, line(map[string]any{"type": "turn_context", "payload": map[string]any{"turn_id": "one", "model": "gpt-5.4"}})...)
	contents = append(contents, line(map[string]any{"type": "event_msg", "timestamp": "2026-07-17T00:00:00Z", "payload": map[string]any{"type": "token_count", "info": map[string]any{"last_token_usage": map[string]any{"input_tokens": 1}}}})...)
	appendices := [][]byte{
		append(line(map[string]any{"type": "turn_context", "payload": map[string]any{"turn_id": "two", "model": "gpt-5.4"}}), line(map[string]any{"type": "event_msg", "timestamp": "2026-07-17T00:01:00Z", "payload": map[string]any{"type": "token_count", "info": map[string]any{"last_token_usage": map[string]any{"input_tokens": 2}}}})...),
		append(line(map[string]any{"type": "turn_context", "payload": map[string]any{"turn_id": "three", "model": "gpt-5.4"}}), line(map[string]any{"type": "event_msg", "timestamp": "2026-07-17T00:02:00Z", "payload": map[string]any{"type": "token_count", "info": map[string]any{"last_token_usage": map[string]any{"input_tokens": 3}}}})...),
	}
	if err = os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	service := New(database, home)
	for index, appendix := range appendices {
		service.Stat = os.Stat
		inventory, inventoryErr := service.Inventory(ctx)
		if inventoryErr != nil {
			t.Fatal(inventoryErr)
		}
		appended := false
		service.Stat = func(name string) (os.FileInfo, error) {
			if !appended && name == path {
				file, openErr := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
				if openErr != nil {
					return nil, openErr
				}
				_, writeErr := file.Write(appendix)
				closeErr := file.Close()
				if writeErr != nil {
					return nil, writeErr
				}
				if closeErr != nil {
					return nil, closeErr
				}
				appended = true
			}
			return os.Stat(name)
		}
		result, scanErr := service.ScanInventory(ctx, inventory)
		if scanErr != nil || result["imported"] != 1 {
			t.Fatalf("scan %d = %#v, %v", index, result, scanErr)
		}
	}
	service.Stat = os.Stat
	result, err := service.Scan(ctx)
	if err != nil || result["imported"] != 1 {
		t.Fatalf("final suffix scan = %#v, %v", result, err)
	}
	var events int
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_events").Scan(&events); err != nil || events != 3 {
		t.Fatalf("events = %d, %v", events, err)
	}
}

func TestConcurrentAppendReadsOnlyBoundedPrefixAndSuffix(t *testing.T) {
	ctx := context.Background()
	root, home := t.TempDir(), filepath.Join(t.TempDir(), "home")
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	path := filepath.Join(home, ".codex", "sessions", "bounded.jsonl")
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	largePrefix := []byte(strings.Repeat("{}\n", 128*1024))
	base := append(largePrefix, []byte(`{"type":"session_meta","payload":{"session_id":"bounded"}}`+"\n"+`{"type":"turn_context","payload":{"turn_id":"one","model":"gpt-5.4"}}`+"\n"+`{"type":"event_msg","timestamp":"2026-07-17T00:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1}}}}`+"\n")...)
	if err = os.WriteFile(path, base, 0o600); err != nil {
		t.Fatal(err)
	}
	service := New(database, home)
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	visibleSuffix := []byte(`{"type":"turn_context","payload":{"turn_id":"two","model":"gpt-5.4"}}` + "\n" + `{"type":"event_msg","timestamp":"2026-07-17T00:01:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":2}}}}` + "\n")
	concurrentSuffix := []byte(`{"type":"turn_context","payload":{"turn_id":"three","model":"gpt-5.4"}}` + "\n" + `{"type":"event_msg","timestamp":"2026-07-17T00:02:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":3}}}}` + "\n")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write(visibleSuffix); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	inventory, err := service.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var readBytes int64
	service.Open = func(name string) (SourceFile, error) {
		opened, openErr := os.Open(name)
		if openErr != nil {
			return nil, openErr
		}
		return countingSourceFile{File: opened, bytes: &readBytes}, nil
	}
	appended := false
	service.Stat = func(name string) (os.FileInfo, error) {
		if !appended && name == path {
			writer, openErr := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if openErr != nil {
				return nil, openErr
			}
			_, writeErr := writer.Write(concurrentSuffix)
			closeErr := writer.Close()
			if writeErr != nil {
				return nil, writeErr
			}
			if closeErr != nil {
				return nil, closeErr
			}
			appended = true
		}
		return os.Stat(name)
	}
	result, err := service.ScanInventory(ctx, inventory)
	if err != nil || result["imported"] != 1 {
		t.Fatalf("bounded scan = %#v, %v", result, err)
	}
	maxRead := int64(4*4096 + 3*len(visibleSuffix))
	if readBytes > maxRead {
		t.Fatalf("concurrent append read %d bytes, want <= %d for suffix %d and history %d", readBytes, maxRead, len(visibleSuffix), len(base))
	}
	service.Stat = os.Stat
	service.Open = nil
	result, err = service.Scan(ctx)
	if err != nil || result["imported"] != 1 {
		t.Fatalf("concurrent suffix scan = %#v, %v", result, err)
	}
}

func TestScanRejectsSameLengthMutationWithPreservedMtime(t *testing.T) {
	ctx := context.Background()
	root, home := t.TempDir(), filepath.Join(t.TempDir(), "home")
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	path := filepath.Join(home, ".codex", "sessions", "preserved-mtime.jsonl")
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	contents := []byte(`{"type":"session_meta","payload":{"session_id":"preserved"}}` + "\n" + `{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}` + "\n" + `{"type":"event_msg","timestamp":"2026-07-17T00:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1}}}}` + "\n")
	mutated := []byte(strings.Replace(string(contents), `"input_tokens":1`, `"input_tokens":9`, 1))
	if len(mutated) != len(contents) {
		t.Fatal("same-length mutation fixture changed size")
	}
	if err = os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	service := New(database, home)
	inventory, err := service.Inventory(ctx)
	if err != nil || len(inventory.Entries) != 1 {
		t.Fatalf("inventory = %#v, %v", inventory, err)
	}
	originalTime := time.Unix(0, inventory.Entries[0].ModifiedAt)
	changed := false
	service.Stat = func(name string) (os.FileInfo, error) {
		if !changed && name == path {
			if writeErr := os.WriteFile(path, mutated, 0o600); writeErr != nil {
				return nil, writeErr
			}
			if timeErr := os.Chtimes(path, originalTime, originalTime); timeErr != nil {
				return nil, timeErr
			}
			changed = true
		}
		return os.Stat(name)
	}
	if _, err = service.ScanInventory(ctx, inventory); !errors.Is(err, errUsageSourceChanged) {
		t.Fatalf("scan error = %v, want %v", err, errUsageSourceChanged)
	}
	var events int
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_events").Scan(&events); err != nil || events != 0 {
		t.Fatalf("events after preserved-mtime mutation = %d, %v", events, err)
	}
}

func TestScanRejectsConcurrentTruncateAndReplacement(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(string, []byte) error
	}{
		{name: "truncate", mutate: func(path string, contents []byte) error {
			return os.WriteFile(path, contents[:len(contents)/2], 0o600)
		}},
		{name: "growing rewrite", mutate: func(path string, contents []byte) error {
			return os.WriteFile(path, append([]byte("rewritten\n"), contents...), 0o600)
		}},
		{name: "replace", mutate: func(path string, contents []byte) error {
			replacement := path + ".replacement"
			if err := os.WriteFile(replacement, contents, 0o600); err != nil {
				return err
			}
			return os.Rename(replacement, path)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			root, home := t.TempDir(), filepath.Join(t.TempDir(), "home")
			database, err := store.Open(ctx, filepath.Join(root, "state"))
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			path := filepath.Join(home, ".codex", "sessions", "mutation.jsonl")
			if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			contents := []byte(`{"type":"session_meta","payload":{"session_id":"mutation"}}` + "\n" + `{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}` + "\n" + `{"type":"event_msg","timestamp":"2026-07-17T00:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1}}}}` + "\n")
			if err = os.WriteFile(path, contents, 0o600); err != nil {
				t.Fatal(err)
			}
			service := New(database, home)
			inventory, err := service.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			mutated := false
			service.Stat = func(name string) (os.FileInfo, error) {
				if !mutated && name == path {
					if mutationErr := test.mutate(path, contents); mutationErr != nil {
						return nil, mutationErr
					}
					mutated = true
				}
				return os.Stat(name)
			}
			if _, err = service.ScanInventory(ctx, inventory); err == nil || !strings.Contains(err.Error(), "usage source changed") {
				t.Fatalf("scan error = %v", err)
			}
			var events int
			if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_events").Scan(&events); err != nil || events != 0 {
				t.Fatalf("events after mutation = %d, %v", events, err)
			}
		})
	}
}

func TestRebuildPreservesFailedSourceAndReturnsPartialWarning(t *testing.T) {
	ctx := context.Background()
	root, home := t.TempDir(), filepath.Join(t.TempDir(), "home")
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	makeContents := func(session string, tokens int) []byte {
		return []byte(fmt.Sprintf(`{"type":"session_meta","payload":{"session_id":%q}}`, session) + "\n" + `{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}` + "\n" + fmt.Sprintf(`{"type":"event_msg","timestamp":"2026-07-17T00:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":%d}}}}`, tokens) + "\n")
	}
	paths := map[string]string{
		"good": filepath.Join(home, ".codex", "sessions", "good.jsonl"),
		"bad":  filepath.Join(home, ".codex", "sessions", "bad.jsonl"),
	}
	if err = os.MkdirAll(filepath.Dir(paths["good"]), 0o700); err != nil {
		t.Fatal(err)
	}
	for session, path := range paths {
		if err = os.WriteFile(path, makeContents(session, 1), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	service := New(database, home)
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var badCursor int64
	if err = database.DB.QueryRowContext(ctx, "SELECT cursor FROM usage_source_files WHERE path=?", paths["bad"]).Scan(&badCursor); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason) VALUES(100,'codex','official','1','2026-07-17T00:00:00Z','2026-07-17T00:01:00Z',1,''); INSERT INTO usage_run_sources(run_id,path,start_offset,start_hash) VALUES(100,?,0,'')`, paths["bad"]); err != nil {
		t.Fatal(err)
	}
	for session, path := range paths {
		if err = os.WriteFile(path, makeContents(session, 2), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = database.Exec(ctx, `CREATE TRIGGER fail_bad_usage_rebuild BEFORE INSERT ON usage_events WHEN NEW.source_path LIKE '%/bad.jsonl' BEGIN SELECT RAISE(FAIL,'injected usage rebuild failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err = database.SetSetting(ctx, "watch.fingerprint.usage", "preserved-checkpoint"); err != nil {
		t.Fatal(err)
	}
	result, warnings, err := service.Rebuild(ctx)
	if err != nil || result["source_resets"] != 1 || len(warnings) != 1 || warnings[0] != "usage_source_rebuild_failed" {
		t.Fatalf("rebuild = %#v warnings=%v err=%v", result, warnings, err)
	}
	for session, want := range map[string]int64{"good": 2, "bad": 1} {
		var tokens int64
		if err = database.DB.QueryRowContext(ctx, "SELECT input_tokens FROM usage_events WHERE client='codex' AND session_id=?", session).Scan(&tokens); err != nil || tokens != want {
			t.Fatalf("%s tokens = %d, %v want %d", session, tokens, err, want)
		}
	}
	var cursor int64
	if err = database.DB.QueryRowContext(ctx, "SELECT cursor FROM usage_source_files WHERE path=?", paths["bad"]).Scan(&cursor); err != nil || cursor != badCursor {
		t.Fatalf("bad cursor = %d, %v want %d", cursor, err, badCursor)
	}
	for name, query := range map[string]string{
		"run binding": "SELECT COUNT(*) FROM usage_run_sources WHERE run_id=100",
		"session":     "SELECT COUNT(*) FROM usage_sessions WHERE client='codex' AND session_id='bad'",
	} {
		var count int
		if err = database.DB.QueryRowContext(ctx, query).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s count = %d, %v", name, count, err)
		}
	}
	checkpoint, found, err := database.Setting(ctx, "watch.fingerprint.usage")
	if err != nil || !found || checkpoint != "preserved-checkpoint" {
		t.Fatalf("checkpoint = %q found=%t err=%v", checkpoint, found, err)
	}
}

func TestRebuildPreservesStableRunBindings(t *testing.T) {
	ctx := context.Background()
	root, home := t.TempDir(), filepath.Join(t.TempDir(), "home")
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	path := filepath.Join(home, ".codex", "sessions", "stable.jsonl")
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	contents := `{"type":"session_meta","payload":{"session_id":"stable"}}` + "\n" + `{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}` + "\n" + `{"type":"event_msg","timestamp":"2026-07-17T00:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1}}}}` + "\n"
	if err = os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	service := New(database, home)
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var eventKey string
	if err = database.DB.QueryRowContext(ctx, "SELECT event_key FROM usage_events WHERE client='codex' AND session_id='stable'").Scan(&eventKey); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason) VALUES(101,'codex','official','1','2026-07-17T00:00:00Z','2026-07-17T00:01:00Z',1,''); INSERT INTO usage_run_sources(run_id,path,start_offset,start_hash) VALUES(101,?,0,'')`, path); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `INSERT INTO usage_run_bindings(event_key,run_id) VALUES(?,101)`, eventKey); err != nil {
		t.Fatal(err)
	}
	result, warnings, err := service.Rebuild(ctx)
	if err != nil || len(warnings) != 0 || result["source_resets"] != 0 {
		t.Fatalf("rebuild = %#v warnings=%v err=%v", result, warnings, err)
	}
	var runSources, eventBindings int
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_run_sources WHERE run_id=101").Scan(&runSources); err != nil || runSources != 1 {
		t.Fatalf("run sources = %d, %v", runSources, err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_run_bindings WHERE event_key=? AND run_id=101", eventKey).Scan(&eventBindings); err != nil || eventBindings != 1 {
		t.Fatalf("event bindings = %d, %v", eventBindings, err)
	}
	summary, err := service.Summary(ctx)
	if err != nil || summary.Counts["exact"] != 1 || summary.Counts["estimated"] != 0 || summary.Counts["unattributed"] != 0 {
		t.Fatalf("summary attribution = %#v, %v", summary.Counts, err)
	}
}

func TestRebuildDuplicateEventFailurePreservesOwningSource(t *testing.T) {
	ctx := context.Background()
	root, home := t.TempDir(), filepath.Join(t.TempDir(), "home")
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	directory := filepath.Join(home, ".codex", "sessions")
	if err = os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{
		"copy":  filepath.Join(directory, "a-copy.jsonl"),
		"owner": filepath.Join(directory, "z-owner.jsonl"),
	}
	contents := func(tokens int) []byte {
		return []byte(`{"type":"session_meta","payload":{"session_id":"duplicate"}}` + "\n" + `{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}` + "\n" + fmt.Sprintf(`{"type":"event_msg","timestamp":"2026-07-17T00:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":%d}}}}`, tokens) + "\n")
	}
	if err = os.WriteFile(paths["copy"], contents(9), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(paths["owner"], contents(9), 0o600); err != nil {
		t.Fatal(err)
	}
	service := New(database, home)
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var oldCursor int64
	if err = database.DB.QueryRowContext(ctx, "SELECT cursor FROM usage_source_files WHERE path=?", paths["owner"]).Scan(&oldCursor); err != nil {
		t.Fatal(err)
	}
	var duplicateEventKey string
	if err = database.DB.QueryRowContext(ctx, "SELECT event_key FROM usage_events WHERE source_path=?", paths["owner"]).Scan(&duplicateEventKey); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason) VALUES(102,'codex','official','1','2026-07-17T00:00:00Z','2026-07-17T00:01:00Z',1,''); INSERT INTO usage_run_sources(run_id,path,start_offset,start_hash) VALUES(102,?,0,'')`, paths["owner"]); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `INSERT INTO usage_run_bindings(event_key,run_id) VALUES(?,102)`, duplicateEventKey); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `CREATE TRIGGER fail_duplicate_owner BEFORE INSERT ON usage_events WHEN NEW.source_path LIKE '%/z-owner.jsonl' BEGIN SELECT RAISE(FAIL,'injected duplicate owner failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err = database.SetSetting(ctx, "watch.fingerprint.usage", "duplicate-checkpoint"); err != nil {
		t.Fatal(err)
	}
	_, warnings, err := service.Rebuild(ctx)
	if err != nil || len(warnings) != 1 || warnings[0] != "usage_source_rebuild_failed" {
		t.Fatalf("warnings = %v, err=%v", warnings, err)
	}
	var sourcePath string
	var tokens int64
	if err = database.DB.QueryRowContext(ctx, "SELECT source_path,input_tokens FROM usage_events WHERE event_key=?", duplicateEventKey).Scan(&sourcePath, &tokens); err != nil || sourcePath != paths["owner"] || tokens != 9 {
		t.Fatalf("event owner = %q tokens=%d err=%v", sourcePath, tokens, err)
	}
	var cursor int64
	if err = database.DB.QueryRowContext(ctx, "SELECT cursor FROM usage_source_files WHERE path=?", paths["owner"]).Scan(&cursor); err != nil || cursor != oldCursor {
		t.Fatalf("owner cursor = %d, %v want %d", cursor, err, oldCursor)
	}
	var runSources, eventBindings, sessions int
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_run_sources WHERE run_id=102").Scan(&runSources); err != nil || runSources != 1 {
		t.Fatalf("run sources = %d, %v", runSources, err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_run_bindings WHERE event_key=? AND run_id=102", duplicateEventKey).Scan(&eventBindings); err != nil || eventBindings != 1 {
		t.Fatalf("event bindings = %d, %v", eventBindings, err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_sessions WHERE client='codex' AND session_id='duplicate'").Scan(&sessions); err != nil || sessions != 1 {
		t.Fatalf("sessions = %d, %v", sessions, err)
	}
	checkpoint, found, err := database.Setting(ctx, "watch.fingerprint.usage")
	if err != nil || !found || checkpoint != "duplicate-checkpoint" {
		t.Fatalf("checkpoint = %q found=%t err=%v", checkpoint, found, err)
	}
}

func TestSourceResetFailureRollsBackEntireSourceRebuild(t *testing.T) {
	ctx := context.Background()
	root, home := t.TempDir(), filepath.Join(t.TempDir(), "home")
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	path := filepath.Join(home, ".codex", "sessions", "reset.jsonl")
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	makeContents := func(tokens int) string {
		return `{"type":"session_meta","payload":{"session_id":"reset"}}` + "\n" + `{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}` + "\n" + fmt.Sprintf(`{"type":"event_msg","timestamp":"2026-07-15T00:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":%d}}}}`, tokens) + "\n"
	}
	if err = os.WriteFile(path, []byte(makeContents(1)), 0o600); err != nil {
		t.Fatal(err)
	}
	service := New(database, home)
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var oldCursor int64
	if err = database.DB.QueryRowContext(ctx, "SELECT cursor FROM usage_source_files WHERE path=?", path).Scan(&oldCursor); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(makeContents(999)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `CREATE TRIGGER fail_usage_rebuild BEFORE INSERT ON usage_events BEGIN SELECT RAISE(FAIL,'injected usage rebuild failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Scan(ctx); err == nil {
		t.Fatal("source rebuild succeeded")
	}
	var tokens, cursor int64
	if err = database.DB.QueryRowContext(ctx, "SELECT input_tokens FROM usage_events WHERE client='codex' AND session_id='reset'").Scan(&tokens); err != nil || tokens != 1 {
		t.Fatalf("event after rollback = %d, %v", tokens, err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT cursor FROM usage_source_files WHERE path=?", path).Scan(&cursor); err != nil || cursor != oldCursor {
		t.Fatalf("source cursor after rollback = %d, %v want %d", cursor, err, oldCursor)
	}
}

func TestHistoricalPriceFallbackFillsOnlyMissingComponentsFromCurrentCatalog(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, "")
	service.Now = func() time.Time { return time.Date(2026, 7, 20, 0, 0, 0, 0, time.UTC) }
	_, err = database.Exec(ctx, `
INSERT INTO price_catalogs(version,source_kind,source_url,content_sha256,imported_at,effective_from,currency,schema_version) VALUES
 ('old','bundled','bundled://agentdeck/model-prices.json','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1),
 ('current','litellm','https://raw.githubusercontent.com/BerriAI/litellm/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb/model_prices_and_context_window.json','cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc','2026-06-01T00:00:00Z','2026-06-01T00:00:00Z','USD',1);
INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES
 ('old','gpt-hybrid','openai','2026-01-01T00:00:00Z','{"input":"2"}','[]'),
 ('current','gpt-hybrid','openai','2026-06-01T00:00:00Z','{"input":"9","cached_input":"4","output":"10"}','[]'),
 ('current','gpt-current-only','openai','2026-06-01T00:00:00Z','{"input":"7","cached_input":"3","output":"8"}','[]');
INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES
 ('codex','hybrid','2026-02-01T00:00:00Z','2026-02-01T00:00:00Z'),
 ('codex','current','2026-02-01T00:01:00Z','2026-02-01T00:01:00Z'),
 ('codex','unknown','2026-02-01T00:02:00Z','2026-02-01T00:02:00Z');
INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset) VALUES
 ('hybrid','codex','hybrid','hybrid','2026-02-01T00:00:00Z','gpt-hybrid',1000000,1000000,'fixture',0),
 ('current','codex','current','current','2026-02-01T00:01:00Z','gpt-current-only',1000000,1000000,'fixture',1),
 ('unknown','codex','unknown','unknown','2026-02-01T00:02:00Z','codex-auto-review',1000000,0,'fixture',2)`)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := service.Summary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if summary.CatalogBaseCost != nil || summary.KnownCatalogBaseCost == nil || *summary.KnownCatalogBaseCost != "27.000000000" {
		t.Fatalf("historical fallback total = %#v", summary)
	}
	if summary.Counts["priced"] != 2 || summary.Counts["unpriced"] != 1 {
		t.Fatalf("historical fallback coverage = %#v", summary.Counts)
	}
	prices, err := service.PriceList(ctx, "openai", "gpt-hybrid")
	if err != nil || len(prices) != 1 || prices[0].Prices["input"] != "9" || prices[0].Prices["output"] != "10" {
		t.Fatalf("current merged prices = %#v, %v", prices, err)
	}
}

func TestPriceStatusUsesOnlyCatalogsEffectiveAtCurrentTime(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		name          string
		includeActive bool
		wantAvailable bool
		wantVersion   string
	}{
		{name: "future only", wantAvailable: false},
		{name: "active and future", includeActive: true, wantAvailable: true, wantVersion: "active"},
	} {
		t.Run(test.name, func(t *testing.T) {
			database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			if _, err = database.Exec(ctx, `INSERT INTO price_catalogs(version,source_kind,source_url,content_sha256,imported_at,effective_from,currency,schema_version) VALUES
('future','official','https://example.invalid/future','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-07-19T18:00:00-07:00','2026-07-19T18:00:00-07:00','USD',1);
INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES
('future','gpt-future','openai','2026-07-19T18:00:00-07:00','{"input":"9","cached_input":"9","output":"9"}','[]')`); err != nil {
				t.Fatal(err)
			}
			if test.includeActive {
				if _, err = database.Exec(ctx, `INSERT INTO price_catalogs(version,source_kind,source_url,content_sha256,imported_at,effective_from,currency,schema_version) VALUES
('active','bundled','bundled://agentdeck/model-prices.json','bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','2026-07-20T08:00:00+08:00','2026-07-20T08:00:00+08:00','USD',1);
INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES
('active','gpt-active','openai','2026-07-20T08:00:00+08:00','{"input":"1","cached_input":"0.5","output":"2"}','[]')`); err != nil {
					t.Fatal(err)
				}
			}
			service := New(database, "")
			service.Now = func() time.Time { return time.Date(2026, 7, 20, 0, 30, 0, 0, time.UTC) }
			status, err := service.PriceStatus(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if available, _ := status["available"].(bool); available != test.wantAvailable {
				t.Fatalf("available = %t, status=%#v", available, status)
			}
			if test.wantAvailable {
				if status["version"] != test.wantVersion || status["models"] != 1 || status["components"] != 3 {
					t.Fatalf("current price status = %#v", status)
				}
				catalogs, ok := status["catalogs"].([]PriceCatalog)
				if !ok || len(catalogs) != 1 || catalogs[0].Version != test.wantVersion {
					t.Fatalf("active catalogs = %#v", status["catalogs"])
				}
			}
		})
	}
}

func TestPriceStatusSamplesAdvancingClockOnce(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(ctx, `INSERT INTO price_catalogs(version,source_kind,source_url,content_sha256,imported_at,effective_from,currency,schema_version) VALUES
('active','bundled','bundled://agentdeck/model-prices.json','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-07-20T00:00:00Z','2026-07-20T00:00:00Z','USD',1),
('boundary','official','https://example.invalid/boundary','bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','2026-07-20T00:30:00Z','2026-07-20T00:30:00Z','USD',1);
INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES
('active','gpt-active','openai','2026-07-20T00:00:00Z','{"input":"1","cached_input":"0.5","output":"2"}','[]'),
('boundary','gpt-boundary','openai','2026-07-20T00:30:00Z','{"input":"9","cached_input":"9","output":"9"}','[]')`); err != nil {
		t.Fatal(err)
	}
	service := New(database, "")
	clock := []time.Time{
		time.Date(2026, 7, 20, 0, 29, 59, 0, time.UTC),
		time.Date(2026, 7, 20, 0, 30, 1, 0, time.UTC),
	}
	var calls int
	service.Now = func() time.Time {
		value := clock[min(calls, len(clock)-1)]
		calls++
		return value
	}
	status, err := service.PriceStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("PriceStatus clock calls = %d, want 1", calls)
	}
	catalogs, ok := status["catalogs"].([]PriceCatalog)
	if !ok || len(catalogs) != 1 || catalogs[0].Version != "active" {
		t.Fatalf("PriceStatus catalogs = %#v", status["catalogs"])
	}
	if status["version"] != "active" || status["models"] != 1 || status["components"] != 3 {
		t.Fatalf("PriceStatus mixed effective instants = %#v", status)
	}
}

func TestStatsAggregatesOneIndexedRangeIntoBalancedReport(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	database, err := store.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	_, err = database.Exec(ctx, `
INSERT INTO price_catalogs(version,source_kind,source_url,content_sha256,imported_at,effective_from,currency,schema_version) VALUES
 ('fixture','bundled','bundled://agentdeck/model-prices.json','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1);
INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES
 ('fixture','gpt-a','openai','2026-01-01T00:00:00Z','{"input":"1","cached_input":"0.5","output":"2"}','[]'),
 ('fixture','gpt-b','openai','2026-01-01T00:00:00Z','{"input":"1","cached_input":"0.5","output":"2"}','[]');
INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES
 ('codex','a','2026-06-30T16:30:00Z','2026-07-01T01:00:00Z'),
 ('codex','b','2026-07-03T04:00:00Z','2026-07-03T04:00:00Z');
INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,source_path,source_offset) VALUES
 ('a1','codex','a','a1','2026-06-30T16:30:00Z','gpt-a',100,25,50,'fixture',0),
 ('a2','codex','a','a2','2026-07-01T01:00:00Z','gpt-a',200,50,100,'fixture',1),
 ('b1','codex','b','b1','2026-07-03T04:00:00Z','gpt-b',300,75,0,'fixture',2)`)
	if err != nil {
		t.Fatal(err)
	}
	if err = database.Close(); err != nil {
		t.Fatal(err)
	}
	countedStore, queries := openQueryCountingStore(t, filepath.Join(state, "agentdeck.sqlite3"))
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 7, 1, 0, 0, 0, 0, location)
	to := time.Date(2026, 7, 8, 0, 0, 0, 0, location)
	service := New(countedStore, "")
	service.Now = func() time.Time { return time.Date(2026, 7, 20, 0, 0, 0, 0, time.UTC) }
	report, err := service.Stats(ctx, StatsOptions{From: from, To: to, GroupBy: "day", Metric: "tokens", Location: location, Timezone: "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	if report.Totals.Tokens != 750 || report.Totals.Sessions != 2 || report.Totals.Events != 3 || len(report.Buckets) != 7 || len(report.Activity) != 168 {
		t.Fatalf("stats totals = %#v buckets=%d activity=%d", report.Totals, len(report.Buckets), len(report.Activity))
	}
	if report.Totals.InputTokens != 600 || report.Totals.OutputTokens != 150 || report.Totals.CachedReadTokens != 150 || report.Totals.CacheWriteTokens != 0 || report.Clients[0].CacheHitRate == nil || *report.Clients[0].CacheHitRate != "25.00" {
		t.Fatalf("stats token components = totals:%#v clients:%#v", report.Totals, report.Clients)
	}
	if report.Peak.Start != "2026-07-01T00:00:00+08:00" || report.Peak.Value == nil || *report.Peak.Value != "450" || len(report.Models) != 2 || report.Models[0].Name != "gpt-a" || report.Coverage.Percent != "100.00" {
		t.Fatalf("stats report = %#v", report)
	}
	if len(report.Providers) != 1 || report.Providers[0].Client != "codex" || report.Providers[0].Name != "unknown" || report.Providers[0].Tokens != 750 {
		t.Fatalf("stats providers = %#v", report.Providers)
	}
	// Stats reads the same bounded token pricing snapshot plus tool activity.
	if got := queries.Load(); got != 9 {
		t.Fatalf("stats SQL queries for 3 events = %d, want 9", got)
	}
	queries.Store(0)
	tx, err := countedStore.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	statement, err := tx.PrepareContext(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,output_tokens,source_path,source_offset) VALUES(?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	for index := 3; index < 1003; index++ {
		at := from.Add(time.Duration(index%168) * time.Hour).UTC().Format(time.RFC3339Nano)
		key := fmt.Sprintf("bulk-%04d", index)
		if _, err = statement.ExecContext(ctx, key, "codex", "b", key, at, "gpt-b", 1, 0, "fixture", index); err != nil {
			statement.Close()
			tx.Rollback()
			t.Fatal(err)
		}
	}
	if err = statement.Close(); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	queries.Store(0)
	large, err := service.Stats(ctx, StatsOptions{From: from, To: to, GroupBy: "day", Metric: "tokens", Location: location, Timezone: "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	if large.Totals.Events != 1003 {
		t.Fatalf("large stats events = %d, want 1003", large.Totals.Events)
	}
	if got := queries.Load(); got != 9 {
		t.Fatalf("stats SQL queries for 1003 events = %d, want 9", got)
	}
	queries.Store(0)
	today, err := service.Stats(ctx, StatsOptions{From: from, To: from.Add(24 * time.Hour), GroupBy: "hour", Metric: "cost", Location: location, Timezone: "Asia/Shanghai"})
	if err != nil || len(today.Activity) != 168 || len(today.Buckets) != 24 {
		t.Fatalf("today stats = buckets:%d activity:%d err:%v", len(today.Buckets), len(today.Activity), err)
	}
	var activityEvents int64
	for _, bucket := range today.Activity {
		activityEvents += bucket.Events
	}
	if activityEvents != today.Totals.Events {
		t.Fatalf("today activity events = %d, want totals %d", activityEvents, today.Totals.Events)
	}
	empty, err := service.Stats(ctx, StatsOptions{From: from, To: from.Add(24 * time.Hour), GroupBy: "hour", Metric: "cost", Client: "claude", Location: location, Timezone: "Asia/Shanghai"})
	if err != nil || len(empty.Activity) != 168 || empty.Totals.Events != 0 {
		t.Fatalf("empty filtered stats = events:%d activity:%d err:%v", empty.Totals.Events, len(empty.Activity), err)
	}
	var indexed int
	rows, err := countedStore.DB.QueryContext(ctx, `PRAGMA index_list('usage_events')`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var sequence, unique, partial int
		var name, origin string
		if err = rows.Scan(&sequence, &name, &unique, &origin, &partial); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		if name == "usage_events_event_at" {
			indexed++
		}
	}
	if err = rows.Close(); err != nil || indexed != 1 {
		t.Fatalf("usage event time index = %d, %v", indexed, err)
	}
}

func TestStatsSeparatesClientCacheRatesAndUnpricedModels(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	_, err = database.Exec(ctx, `
INSERT INTO price_catalogs(version,source_kind,source_url,content_sha256,imported_at,effective_from,currency,schema_version) VALUES
 ('fixture','bundled','bundled://agentdeck/model-prices.json','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','USD',1);
INSERT INTO model_prices(catalog_version,model,provider,effective_from,prices_json,aliases_json) VALUES
 ('fixture','gpt-priced','openai','2026-01-01T00:00:00Z','{"input":"1","cached_input":"0.5","output":"2"}','[]'),
 ('fixture','claude-priced','anthropic','2026-01-01T00:00:00Z','{"input":"1","output":"2","cache_read":"0.1","cache_write_5m":"1.25","cache_write_1h":"2"}','[]');
INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,cache_read_tokens,cache_write_5m_tokens,source_path,source_offset) VALUES
 ('codex','codex','c','c','2026-07-20T01:00:00Z','gpt-priced',100,40,10,0,0,'fixture',0),
 ('claude','claude','a','a','2026-07-20T02:00:00Z','claude-priced',20,0,5,60,20,'fixture',1),
 ('unknown','codex','u','u','2026-07-20T03:00:00Z','zzz-unknown',3,0,0,0,0,'fixture',2);
INSERT INTO usage_tool_calls(activity_key,client,session_id,model,tool_name,started_at,completed_at,status,duration_ms,source_path,source_offset) VALUES
 ('unknown-tool','codex','u','zzz-unknown','apply_patch','2026-07-20T03:00:01Z','2026-07-20T03:00:02Z','completed',1000,'fixture',3)`)
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 7, 20, 0, 0, 0, 0, time.UTC)
	report, err := New(database, "").Stats(ctx, StatsOptions{From: from, To: from.AddDate(0, 0, 1), GroupBy: "day", Metric: "tokens", Location: time.UTC, Timezone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	if report.Totals.InputTokens != 123 || report.Totals.OutputTokens != 15 || report.Totals.CachedReadTokens != 100 || report.Totals.CacheWriteTokens != 20 {
		t.Fatalf("totals components = %#v", report.Totals)
	}
	if len(report.Buckets) != 1 || report.Buckets[0].CachedReadTokens != 100 || report.Buckets[0].CacheWriteTokens != 20 {
		t.Fatalf("bucket components = %#v", report.Buckets)
	}
	clients := map[string]StatsDimension{}
	for _, client := range report.Clients {
		clients[client.Name] = client
	}
	if clients["codex"].CacheHitRate == nil || *clients["codex"].CacheHitRate != "38.83" || clients["codex"].CacheWriteTokens != 0 {
		t.Fatalf("Codex cache analysis = %#v", clients["codex"])
	}
	if clients["claude"].LogicalInputTokens != 100 || clients["claude"].CacheHitRate == nil || *clients["claude"].CacheHitRate != "60.00" || clients["claude"].CacheWriteTokens != 20 {
		t.Fatalf("Claude cache analysis = %#v", clients["claude"])
	}
	if len(report.UnpricedModels) != 1 || report.UnpricedModels[0].Client != "codex" || report.UnpricedModels[0].Model != "zzz-unknown" || !reflect.DeepEqual(report.UnpricedModels[0].Components, []string{"unknown_model"}) {
		t.Fatalf("unpriced models = %#v", report.UnpricedModels)
	}
	if report.Totals.ProviderCost != nil || report.Totals.KnownProviderCost != "0.000000000" {
		t.Fatalf("partial cost state = %#v", report.Totals)
	}
	if len(report.CacheSessions) != 2 || report.CacheSessions[0].SessionID != "a" || report.CacheSessions[0].CacheHitRate == nil || *report.CacheSessions[0].CacheHitRate != "60.00" || report.CacheSessions[1].SessionID != "c" || *report.CacheSessions[1].CacheHitRate != "40.00" {
		t.Fatalf("cache sessions = %#v", report.CacheSessions)
	}
	models := map[string]StatsDimension{}
	for _, model := range report.Models {
		models[model.Name] = model
	}
	if models["zzz-unknown"].Tokens != 3 || models["zzz-unknown"].Events != 1 || models["zzz-unknown"].Sessions != 1 || models["zzz-unknown"].KnownShare == "0.00" || models["zzz-unknown"].Activity == nil || models["zzz-unknown"].Activity.ToolCalls != 1 || models["zzz-unknown"].Activity.CompletedCalls != 1 || len(models["zzz-unknown"].Activity.Tools) != 1 || models["zzz-unknown"].Activity.Tools[0].Name != "apply_patch" {
		t.Fatalf("unpriced model participation = %#v", models["zzz-unknown"])
	}
}

func TestUsageToolActivityFollowsDuplicateSourceOwnership(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, home)
	original := filepath.Join(home, ".codex", "sessions", "2026", "07", "20", "session.jsonl")
	archive := filepath.Join(home, ".codex", "archived_sessions", "session.jsonl")
	if err = os.MkdirAll(filepath.Dir(original), 0o700); err != nil {
		t.Fatal(err)
	}
	contents := strings.Join([]string{
		`{"type":"session_meta","payload":{"session_id":"tool-session"}}`,
		`{"type":"turn_context","payload":{"turn_id":"turn-1","model":"gpt-5.4"}}`,
		`{"type":"response_item","timestamp":"2026-07-20T00:00:01Z","payload":{"item":{"type":"function_call","call_id":"call-1","name":"exec_command","arguments":"credential=secret"}}}`,
		`{"type":"response_item","timestamp":"2026-07-20T00:00:03Z","payload":{"item":{"type":"function_call_output","call_id":"call-1","output":"private result"}}}`,
		`{"type":"event_msg","timestamp":"2026-07-20T00:00:04Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10,"cached_input_tokens":4,"output_tokens":1}}}}`,
	}, "\n") + "\n"
	if err = os.WriteFile(original, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	assertToolActivity := func(wantPath string, wantCount int) {
		t.Helper()
		if _, scanErr := service.Scan(ctx); scanErr != nil {
			t.Fatal(scanErr)
		}
		var count int
		if err = database.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_tool_calls`).Scan(&count); err != nil || count != wantCount {
			t.Fatalf("tool calls = %d, want %d: %v", count, wantCount, err)
		}
		if wantCount == 0 {
			return
		}
		var tool, status, source string
		var duration int64
		if err = database.DB.QueryRowContext(ctx, `SELECT tool_name,status,duration_ms,source_path FROM usage_tool_calls`).Scan(&tool, &status, &duration, &source); err != nil {
			t.Fatal(err)
		}
		if tool != "exec_command" || status != "completed" || duration != 2000 || source != wantPath {
			t.Fatalf("tool activity = %q %q %d %q", tool, status, duration, source)
		}
	}
	assertToolActivity(original, 1)
	if err = os.MkdirAll(filepath.Dir(archive), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(archive, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	assertToolActivity(original, 1)
	if err = os.Remove(original); err != nil {
		t.Fatal(err)
	}
	assertToolActivity(archive, 1)
	if err = os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	assertToolActivity(archive, 1)
}

func TestRangeQueriesUseAbsoluteTimeForOffsetEvents(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	tx, err := database.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []Event{
		{Key: "positive", Client: "codex", SessionID: "offsets", EventID: "positive", EventAt: "2026-07-01T01:00:00+08:00", Model: "missing", Tokens: map[string]int64{"input_tokens": 10}, SourcePath: "fixture", SourceOffset: 1},
		{Key: "negative", Client: "codex", SessionID: "offsets", EventID: "negative", EventAt: "2026-06-30T20:00:00-05:00", Model: "missing", Tokens: map[string]int64{"input_tokens": 20}, SourcePath: "fixture", SourceOffset: 2},
	} {
		if _, _, err = upsertTx(ctx, tx, event); err != nil {
			t.Fatal(err)
		}
	}
	if err = rebuildSessions(ctx, tx, map[string][2]string{"offsets": {"codex", "offsets"}}); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	service := New(database, "")
	from := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 1)
	summary, err := service.SummaryRange(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Counts["events"] != 1 || summary.Tokens["input_tokens"] != 20 {
		t.Fatalf("offset range summary = %#v", summary)
	}
	report, err := service.Stats(ctx, StatsOptions{From: from, To: to, GroupBy: "hour", Metric: "tokens", Location: time.UTC, Timezone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	if report.Totals.Events != 1 || report.Totals.Tokens != 20 {
		t.Fatalf("offset range stats = %#v", report.Totals)
	}
	earliest, err := service.EarliestEventAt(ctx)
	if err != nil || earliest == nil || !earliest.Equal(time.Date(2026, 6, 30, 17, 0, 0, 0, time.UTC)) {
		t.Fatalf("earliest offset event = %v, %v", earliest, err)
	}
	var first, last string
	if err = database.DB.QueryRowContext(ctx, `SELECT first_at,last_at FROM usage_sessions WHERE client='codex' AND session_id='offsets'`).Scan(&first, &last); err != nil {
		t.Fatal(err)
	}
	if first != "2026-06-30T17:00:00Z" || last != "2026-07-01T01:00:00Z" {
		t.Fatalf("canonical session range = %q to %q", first, last)
	}
}

func TestStatsKeepsDSTFoldHoursDistinct(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset) VALUES
('first','codex','fold','first','2026-11-01T05:30:00Z','missing',10,'fixture',1),
('second','codex','fold','second','2026-11-01T06:30:00Z','missing',20,'fixture',2);
INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES('codex','fold','2026-11-01T05:30:00Z','2026-11-01T06:30:00Z')`); err != nil {
		t.Fatal(err)
	}
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, location)
	to := from.AddDate(0, 0, 1)
	report, err := New(database, "").Stats(ctx, StatsOptions{From: from, To: to, GroupBy: "hour", Metric: "tokens", Location: location, Timezone: "America/New_York"})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Buckets) != 25 {
		t.Fatalf("DST fold buckets = %d, want 25", len(report.Buckets))
	}
	var fold []StatsBucket
	for _, bucket := range report.Buckets {
		if strings.HasPrefix(bucket.Start, "2026-11-01T01:00:00") {
			fold = append(fold, bucket)
		}
	}
	if len(fold) != 2 || fold[0].Tokens != 10 || fold[1].Tokens != 20 || fold[0].Start == fold[1].Start {
		t.Fatalf("DST fold hours = %#v", fold)
	}
}

func TestStatsPartialCostJSONSeparatesCompleteAndKnownValues(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, "")
	service.Now = func() time.Time { return time.Date(2026, 7, 20, 0, 0, 0, 0, time.UTC) }
	if err = service.ImportBundledCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,source_path,source_offset) VALUES
('priced','codex','priced','priced','2026-07-13T01:00:00Z','gpt-5.4',1000000,'fixture',1),
('unpriced','codex','unpriced','unpriced','2026-07-13T02:00:00Z','codex-auto-review',1000000,'fixture',2);
INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES
('codex','priced','2026-07-13T01:00:00Z','2026-07-13T01:00:00Z'),
('codex','unpriced','2026-07-13T02:00:00Z','2026-07-13T02:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	report, err := service.Stats(ctx, StatsOptions{From: time.Date(2026, 7, 13, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 7, 14, 0, 0, 0, 0, time.UTC), GroupBy: "day", Metric: "cost", Location: time.UTC, Timezone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Totals struct {
			AverageCost      *string `json:"average_cost_per_session"`
			KnownAverageCost string  `json:"known_average_cost_per_session"`
		} `json:"totals"`
		Buckets []struct {
			MetricValue      *string `json:"metric_value"`
			KnownMetricValue string  `json:"known_metric_value"`
		} `json:"buckets"`
		Peak struct {
			Value      *string `json:"value"`
			KnownValue string  `json:"known_value"`
		} `json:"peak"`
		Models []struct {
			Name       string  `json:"name"`
			Share      *string `json:"share"`
			KnownShare string  `json:"known_share"`
		} `json:"models"`
		Clients []struct {
			Share      *string `json:"share"`
			KnownShare string  `json:"known_share"`
		} `json:"clients"`
	}
	if err = json.Unmarshal(encoded, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Totals.AverageCost != nil || payload.Totals.KnownAverageCost == "" {
		t.Fatalf("partial average cost JSON = %s", encoded)
	}
	if len(payload.Buckets) != 1 || payload.Buckets[0].MetricValue != nil || payload.Buckets[0].KnownMetricValue == "" {
		t.Fatalf("partial bucket cost JSON = %s", encoded)
	}
	if payload.Peak.Value != nil || payload.Peak.KnownValue == "" {
		t.Fatalf("partial peak cost JSON = %s", encoded)
	}
	if len(payload.Models) != 2 || payload.Models[0].Share != nil || payload.Models[0].KnownShare == "" || payload.Models[1].Share != nil || payload.Models[1].KnownShare == "" {
		t.Fatalf("partial model shares JSON = %s", encoded)
	}
	if len(payload.Clients) != 1 || payload.Clients[0].Share != nil || payload.Clients[0].KnownShare == "" {
		t.Fatalf("partial client share JSON = %s", encoded)
	}
}

func TestStatsAttributesRuntimeProvidersWithoutMergingClients(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err = database.RecordSelection(ctx, store.Selection{
		Client:             "codex",
		ProviderName:       "relay",
		MultiplierSnapshot: "1",
		SelectedAt:         time.Date(2026, 7, 20, 1, 30, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	if err = database.RecordSelection(ctx, store.Selection{
		Client:             "claude",
		ProviderName:       "relay",
		MultiplierSnapshot: "1",
		SelectedAt:         time.Date(2026, 7, 20, 1, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	_, err = database.Exec(ctx, `
INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES
 ('codex','unknown-session','2026-07-20T00:30:00Z','2026-07-20T00:30:00Z'),
 ('codex','estimated-session','2026-07-20T02:00:00Z','2026-07-20T02:00:00Z'),
 ('codex','exact-session','2026-07-20T03:00:00Z','2026-07-20T03:00:00Z'),
 ('claude','claude-session','2026-07-20T02:30:00Z','2026-07-20T02:30:00Z');
INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,source_path,source_offset) VALUES
	 ('unknown','codex','unknown-session','unknown','2026-07-20T00:30:00Z','gpt-test',10,2,'fixture',0),
	 ('estimated','codex','estimated-session','estimated','2026-07-20T02:00:00Z','gpt-test',20,5,'fixture',1),
	 ('exact','codex','exact-session','exact','2026-07-20T03:00:00Z','gpt-test',30,7,'fixture',2),
	 ('claude','claude','claude-session','claude','2026-07-20T02:30:00Z','claude-test',40,0,'fixture',3);
INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact) VALUES
	 (1,'codex','exact-relay','1','2026-07-20T02:59:00Z','2026-07-20T03:01:00Z',1);
INSERT INTO usage_run_bindings(event_key,run_id) VALUES ('exact',1);
INSERT INTO usage_tool_calls(activity_key,client,session_id,model,tool_name,started_at,status,source_path,source_offset) VALUES
	 ('unknown-tool','codex','unknown-session','gpt-test','unknown_tool','2026-07-20T00:30:01Z','completed','fixture',4),
	 ('estimated-tool','codex','estimated-session','gpt-test','estimated_tool','2026-07-20T02:00:01Z','completed','fixture',5),
	 ('exact-tool','codex','exact-session','gpt-test','session_approximation_tool','2026-07-20T03:00:01Z','completed','fixture',6)`)
	if err != nil {
		t.Fatal(err)
	}
	report, err := New(database, "").Stats(ctx, StatsOptions{
		From:    time.Date(2026, 7, 20, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 7, 21, 0, 0, 0, 0, time.UTC),
		GroupBy: "day", Metric: "tokens", Location: time.UTC, Timezone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err = json.Unmarshal(encoded, &data); err != nil {
		t.Fatal(err)
	}
	providers, ok := data["providers"].([]any)
	if !ok {
		t.Fatalf("stats providers missing from JSON: %s", encoded)
	}
	got := map[string]float64{}
	for _, item := range providers {
		provider := item.(map[string]any)
		got[provider["client"].(string)+"/"+provider["name"].(string)] = provider["tokens"].(float64)
	}
	want := map[string]float64{
		"codex/unknown":     10,
		"codex/relay":       20,
		"codex/exact-relay": 30,
		"claude/relay":      40,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("runtime provider dimensions = %#v, want %#v", got, want)
	}
	filtered, err := New(database, "").Stats(ctx, StatsOptions{
		From:    time.Date(2026, 7, 20, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 7, 21, 0, 0, 0, 0, time.UTC),
		GroupBy: "day", Metric: "tokens", Provider: "relay", Location: time.UTC, Timezone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	if filtered.Totals.Tokens != 60 || filtered.Totals.Sessions != 2 || filtered.Totals.Events != 2 || len(filtered.Buckets) != 1 || filtered.Buckets[0].Tokens != 60 || len(filtered.Clients) != 2 || len(filtered.Providers) != 2 || filtered.Coverage.TotalEvents != 2 || filtered.Peak.Value == nil || *filtered.Peak.Value != "60" {
		t.Fatalf("provider-filtered report was not globally narrowed: %#v", filtered)
	}
	if len(filtered.CacheSessions) != 1 || filtered.CacheSessions[0].SessionID != "estimated-session" {
		t.Fatalf("provider-filtered cache sessions = %#v", filtered.CacheSessions)
	}
	models := map[string]StatsDimension{}
	for _, model := range filtered.Models {
		models[model.Client+"/"+model.Name] = model
	}
	// Tool calls have no run binding. The exact-session call therefore follows
	// its session-start snapshot (relay), while its exact-relay token event does not.
	if models["codex/gpt-test"].Activity == nil || models["codex/gpt-test"].Activity.ToolCalls != 2 {
		t.Fatalf("provider-filtered tool activity = %#v", models["codex/gpt-test"].Activity)
	}
}

func TestFailRunSetsFailureStateAndReason(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, "")
	now := time.Date(2026, 7, 20, 0, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	if _, err = database.Exec(ctx, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason) VALUES
		(701,'codex','official','1','2026-07-01T00:00:00Z',NULL,1,'seed'),
		(702,'claude','official','1','2026-07-01T00:00:00Z',NULL,1,'seed'),
		(703,'claude','official','1','2026-07-01T00:00:00Z','2026-07-01T00:10:00Z',1,'terminal-done')`); err != nil {
		t.Fatal(err)
	}
	if err = service.FailRun(ctx, 701, ""); err != nil {
		t.Fatal(err)
	}
	var exact int
	var reason string
	var endedAt sql.NullString
	if err = database.DB.QueryRowContext(ctx, "SELECT exact,ambiguity_reason,ended_at FROM usage_runs WHERE id=?", 701).Scan(&exact, &reason, &endedAt); err != nil || endedAt.String != now.Format(time.RFC3339Nano) || exact != 0 || reason != "wrapper_cleanup_failed" {
		t.Fatalf("run=701 exact=%d reason=%q ended=%q expected=%s err=%v", exact, reason, endedAt.String, now.Format(time.RFC3339Nano), err)
	}
	var endedExact int
	var endedReason string
	var endedEndedAt string
	if err = database.DB.QueryRowContext(ctx, "SELECT exact,ambiguity_reason,ended_at FROM usage_runs WHERE id=?", 703).Scan(&endedExact, &endedReason, &endedEndedAt); err != nil {
		t.Fatal(err)
	}
	if err = service.FailRun(ctx, 703, "synthetic failure"); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT exact,ambiguity_reason,ended_at FROM usage_runs WHERE id=?", 703).Scan(&exact, &reason, &endedAt); err != nil || endedAt.String != endedEndedAt || exact != endedExact || reason != endedReason {
		t.Fatalf("run=703 exact=%d reason=%q ended=%q expected_exact=%d expected_reason=%q expected_ended=%q err=%v", exact, reason, endedAt.String, endedExact, endedReason, endedEndedAt, err)
	}
	if err = service.FailRun(ctx, 702, "synthetic failure"); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT exact,ambiguity_reason,ended_at FROM usage_runs WHERE id=?", 702).Scan(&exact, &reason, &endedAt); err != nil || endedAt.String != now.Format(time.RFC3339Nano) || exact != 0 || reason != "synthetic failure" {
		t.Fatalf("run=702 exact=%d reason=%q ended=%q expected=%s reason=synthetic failure err=%v", exact, reason, endedAt.String, now.Format(time.RFC3339Nano), err)
	}
}

func TestSetRunPIDAndRunStatus(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, "")
	if _, err = database.Exec(ctx, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,exact,ambiguity_reason) VALUES
		(801,'codex','official','1','2026-07-01T00:00:00Z',1,'')`); err != nil {
		t.Fatal(err)
	}
	if err = service.SetRunPID(ctx, 801, 1234); err != nil {
		t.Fatal(err)
	}
	var pid int
	if err = database.DB.QueryRowContext(ctx, "SELECT process_pid FROM usage_runs WHERE id=?", 801).Scan(&pid); err != nil || pid != 1234 {
		t.Fatalf("process_pid=%d err=%v", pid, err)
	}
	exact, reason, err := service.RunStatus(ctx, 801)
	if err != nil || !exact || reason != "" {
		t.Fatalf("status exact=%t reason=%q err=%v", exact, reason, err)
	}
	if _, _, err = service.RunStatus(ctx, 999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing run status expected sql.ErrNoRows, got err=%v", err)
	}
}

func TestDiagnoseSummarizesStateAndFailsOnQueryError(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, "")
	if _, err = database.Exec(ctx, `
INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash) VALUES ('fixture-a','1',1,0,''),('fixture-b','2',1,0,'');
INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason) VALUES (900,'codex','official','1','2026-07-01T00:00:00Z',NULL,1,''), (901,'codex','official','1','2026-07-01T00:00:00Z','2026-07-01T00:10:00Z',1,'');
INSERT INTO usage_events(event_key,client,session_id,event_id,event_at,model,source_path,source_offset) VALUES ('e1','codex','s1','e1','2026-07-01T00:00:00Z','gpt-5.4','fixture-a',0),('e2','codex','s1','e2','2026-07-01T00:00:01Z','gpt-5.4','fixture-b',0),('e3','codex','s2','e3','2026-07-01T00:00:02Z','gpt-5.4','fixture-a',0),('e4','codex','s2','e4','2026-07-01T00:00:03Z','gpt-5.4','fixture-b',0),('e5','codex','s3','e5','2026-07-01T00:00:04Z','gpt-5.4','fixture-b',0);
INSERT INTO usage_sessions(client,session_id,first_at,last_at) VALUES ('codex','s1','2026-07-01T00:00:00Z','2026-07-01T00:00:01Z'),('codex','s2','2026-07-01T00:00:02Z','2026-07-01T00:00:03Z'),('codex','s3','2026-07-01T00:00:04Z','2026-07-01T00:00:04Z');
	INSERT INTO usage_tool_calls(activity_key,client,session_id,model,tool_name,started_at,status,source_path,source_offset) VALUES
	('a','codex','s1','gpt-5.4','exec_command','2026-07-01T00:00:01Z','completed','fixture-a',0),
	('b','codex','s2','gpt-5.4','list_files','2026-07-01T00:00:02Z','failed','fixture-b',1);`); err != nil {
		t.Fatal(err)
	}
	report, err := service.Diagnose(ctx)
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]int{
		"files":      2,
		"events":     5,
		"sessions":   3,
		"tool_calls": 2,
		"exact_runs": 1,
	}
	for key, want := range expected {
		got, _ := report[key]
		if got != want {
			t.Fatalf("diagnose[%s] = %#v want %d", key, got, want)
		}
	}
	if _, err = database.Exec(ctx, `DROP TABLE usage_tool_calls`); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Diagnose(ctx); err == nil || !strings.Contains(err.Error(), "no such table: usage_tool_calls") {
		t.Fatalf("diagnose with dropped table err=%v", err)
	}
}

func TestCheckSourceReadabilityCountsMissingAndUnreadableSources(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	root := t.TempDir()
	missing := filepath.Join(root, "missing.jsonl")
	unreadable := filepath.Join(root, "unreadable.jsonl")
	readable := filepath.Join(root, "readable.jsonl")
	if err = os.WriteFile(readable, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(unreadable, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `INSERT INTO usage_source_files(path,identity,size,cursor,prefix_hash) VALUES (?, 'id-read', 10, 0, 'r'), (?, 'id-missing', 10, 0, 'm'), (?, 'id-unreadable', 10, 0, 'u')`, readable, missing, unreadable); err != nil {
		t.Fatal(err)
	}
	unreadableCount, err := New(database, "").CheckSourceReadability(ctx)
	if err != nil || unreadableCount != 2 {
		t.Fatalf("unreadable=%d err=%v", unreadableCount, err)
	}
}

func TestScanFileReadFailurePreservesPriorState(t *testing.T) {
	ctx := context.Background()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	home := filepath.Join(t.TempDir(), "home")
	source := filepath.Join(home, ".codex", "sessions", "2026", "fixture.jsonl")
	if err = os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	contents := []byte(`{"type":"session_meta","payload":{"session_id":"session"}}` + "\n" +
		`{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5.4"}}` + "\n" +
		`{"type":"event_msg","timestamp":"2026-07-20T00:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10,"cached_input_tokens":4,"output_tokens":1}}}}` + "\n")
	if err = os.WriteFile(source, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	service := New(database, home)
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var eventKey string
	if err = database.DB.QueryRowContext(ctx, "SELECT event_key FROM usage_events WHERE source_path=?", source).Scan(&eventKey); err != nil {
		t.Fatal(err)
	}
	if _, err = database.DB.ExecContext(ctx, `INSERT INTO usage_runs(id,client,provider,multiplier,started_at,ended_at,exact,ambiguity_reason) VALUES
		(950,'codex','official','1','2026-07-20T00:00:00Z','2026-07-20T00:00:30Z',1,'')`); err != nil {
		t.Fatal(err)
	}
	if _, err = database.DB.ExecContext(ctx, `INSERT INTO usage_run_sources(run_id,path,start_offset,end_offset,start_hash,end_hash) VALUES(950,?,0,?,'','')`, source, len(contents)); err != nil {
		t.Fatal(err)
	}
	if _, err = database.DB.ExecContext(ctx, `INSERT INTO usage_run_bindings(event_key,run_id) VALUES(?,950)`, eventKey); err != nil {
		t.Fatal(err)
	}
	var beforeEvents, beforeBindings, beforeSourceRows, beforeRunSources int
	var beforeBindingsByRun int
	var beforeRunBindingsEvent string
	var beforeCursor, beforeSize int64
	var beforeImported int
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*),COALESCE(SUM(input_tokens),0) FROM usage_events").Scan(&beforeEvents, new(int64)); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT cursor,size FROM usage_source_files WHERE path=?", source).Scan(&beforeCursor, &beforeSize); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT imported FROM usage_source_files WHERE path=?", source).Scan(&beforeImported); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*),COALESCE(SUM(length(event_key)),0) FROM usage_run_bindings WHERE run_id=950").Scan(&beforeBindings, &beforeBindingsByRun); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT event_key FROM usage_run_bindings WHERE run_id=950 LIMIT 1").Scan(&beforeRunBindingsEvent); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_run_sources WHERE run_id=950").Scan(&beforeRunSources); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_source_files").Scan(&beforeSourceRows); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(source, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString(`{"type":"event_msg"}` + "\n"); err != nil {
		if closeErr := f.Close(); closeErr != nil {
			t.Logf("failed to close source file: %v", closeErr)
		}
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	inventory, err := service.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var entry InventoryEntry
	for _, item := range inventory.Entries {
		if item.Path == source {
			entry = item
			break
		}
	}
	if entry.Path == "" {
		t.Fatal("missing fixture source entry in inventory")
	}
	service.Open = func(path string) (SourceFile, error) {
		base, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		return syntheticReadFailingSourceFile{File: base}, nil
	}
	if _, err = service.scanFile(ctx, entry); err == nil || !strings.Contains(err.Error(), "synthetic scan read failure") {
		t.Fatalf("scanFile error = %v", err)
	}
	var afterEvents, afterBindings, afterSourceRows, afterRunSources int
	var afterBindingsByRun int
	var afterCursor, afterSize int64
	var afterImported int
	var afterRunBindingsEvent string
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*),COALESCE(SUM(input_tokens),0) FROM usage_events").Scan(&afterEvents, new(int64)); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT cursor,size FROM usage_source_files WHERE path=?", source).Scan(&afterCursor, &afterSize); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT imported FROM usage_source_files WHERE path=?", source).Scan(&afterImported); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*),COALESCE(SUM(length(event_key)),0) FROM usage_run_bindings WHERE run_id=950").Scan(&afterBindings, &afterBindingsByRun); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT event_key FROM usage_run_bindings WHERE run_id=950 LIMIT 1").Scan(&afterRunBindingsEvent); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_run_sources WHERE run_id=950").Scan(&afterRunSources); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_source_files").Scan(&afterSourceRows); err != nil {
		t.Fatal(err)
	}
	if beforeEvents != afterEvents || beforeBindings != afterBindings || beforeRunSources != afterRunSources || beforeSourceRows != afterSourceRows || beforeCursor != afterCursor || beforeSize != afterSize || beforeImported != afterImported || beforeBindingsByRun != afterBindingsByRun || beforeRunBindingsEvent != afterRunBindingsEvent {
		t.Fatalf("scanFile failure changed state: before=%+v after=%+v", map[string]any{"events": beforeEvents, "bindings": beforeBindings, "run_sources": beforeRunSources, "source_rows": beforeSourceRows, "cursor": beforeCursor, "size": beforeSize, "imported": beforeImported, "binding_signature": beforeBindingsByRun, "binding_event": beforeRunBindingsEvent}, map[string]any{"events": afterEvents, "bindings": afterBindings, "run_sources": afterRunSources, "source_rows": afterSourceRows, "cursor": afterCursor, "size": afterSize, "imported": afterImported, "binding_signature": afterBindingsByRun, "binding_event": afterRunBindingsEvent})
	}
}

func TestParseMultiplierAndParseIntBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name         string
		input        string
		want         string
		wantErr      bool
		parseInt     bool
		intWant      int64
		intWantErr   bool
		shouldReject bool
	}{
		{name: "multiplier accepts decimals", input: "2.5", want: "2.500000000"},
		{name: "multiplier accepts integer", input: "3", want: "3.000000000"},
		{name: "multiplier rejects negative", input: "-1", wantErr: true},
		{name: "multiplier rejects malformed", input: "bad", wantErr: true},
		{name: "int accepts integer", input: "123", parseInt: true, intWant: 123},
		{name: "int rejects malformed", input: "bad", parseInt: true, intWantErr: true},
		{name: "int rejects overflow", input: "9223372036854775808", parseInt: true, intWantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.parseInt {
				_, err := ParseInt(tc.input)
				if tc.intWantErr && err == nil {
					t.Fatalf("ParseInt(%q) did not error", tc.input)
				}
				if !tc.intWantErr {
					got, _ := ParseInt(tc.input)
					if got != tc.intWant {
						t.Fatalf("ParseInt(%q)=%d want %d", tc.input, got, tc.intWant)
					}
				}
				return
			}
			got, err := ParseMultiplier(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseMultiplier(%q) did not error", tc.input)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("ParseMultiplier(%q)=%q err=%v want %q", tc.input, got, err, tc.want)
			}
		})
	}
}

// R2-F4: every other test in this file hands the resolver a hand-built
// storedEvent. This one starts from real transcripts on disk and asserts what
// the resolver makes of what the scanner actually stored, so the capture,
// both tables and the read path are covered as one chain. It is failure-first:
// with the capture removed the session has no start, the timeline opens on a
// keyed state that offers no anchor, and the attribution drops to estimated.
//
// It also pins the ordering R2-F5 identified. The two transcripts of this one
// session open within the same second, at .0 and .5; under time.RFC3339Nano
// those persist as "…00Z" and "…00.5Z", whose SQL MIN is the later of the two
// because '.' sorts before 'Z'.
func TestScanCapturesClaudeSessionStartThroughToAttribution(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	projects := filepath.Join(home, ".claude", "projects", "fixture")
	if err := os.MkdirAll(filepath.Join(projects, "subagents"), 0o700); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	processStart := t0.Add(time.Minute)
	// The opening record carries no timestamp, which is the common shape: the
	// capture has to keep reading to the first record that does.
	main := filepath.Join(projects, "session.jsonl")
	mainLines := `{"type":"queue-operation","sessionId":"session"}` + "\n" +
		`{"type":"user","timestamp":"` + processStart.Format(time.RFC3339Nano) + `","sessionId":"session","message":{"role":"user","content":"go"}}` + "\n" +
		`{"type":"assistant","timestamp":"` + t0.Add(2*time.Minute).Format(time.RFC3339Nano) + `","sessionId":"session","message":{"role":"assistant","id":"m1","model":"claude-opus","usage":{"input_tokens":10,"output_tokens":1}}}` + "\n"
	if err := os.WriteFile(main, []byte(mainLines), 0o600); err != nil {
		t.Fatal(err)
	}
	// A second transcript of the same session, opening half a second later.
	sub := filepath.Join(projects, "subagents", "agent.jsonl")
	subLines := `{"type":"user","timestamp":"` + processStart.Add(500*time.Millisecond).Format(time.RFC3339Nano) + `","sessionId":"session","message":{"role":"user","content":"sub"}}` + "\n" +
		`{"type":"assistant","timestamp":"` + t0.Add(3*time.Minute).Format(time.RFC3339Nano) + `","sessionId":"session","message":{"role":"assistant","id":"m2","model":"claude-opus","usage":{"input_tokens":4,"output_tokens":1}}}` + "\n"
	if err := os.WriteFile(sub, []byte(subLines), 0o600); err != nil {
		t.Fatal(err)
	}

	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	// One keyed selection before the session, recorded as having replaced a
	// credential the client already held. That is the one shape with no
	// reachable anchor, so only an observed process start can resolve this
	// session and the capture is what the assertions below actually test.
	if err = database.RecordSelection(ctx, store.Selection{
		Client: "claude", ProviderName: "keyA", MultiplierSnapshot: "2",
		CredentialName: "default", SelectedAt: t0, PriorKeyed: boolPointer(true),
	}); err != nil {
		t.Fatal(err)
	}
	service := New(database, home)
	service.MachineIdentity = func(context.Context) (string, error) { return "machine-a", nil }
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}

	var mainStart, subStart, sessionStart string
	if err = database.DB.QueryRowContext(ctx, `SELECT session_started_at FROM usage_source_files WHERE path=?`, main).Scan(&mainStart); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, `SELECT session_started_at FROM usage_source_files WHERE path=?`, sub).Scan(&subStart); err != nil {
		t.Fatal(err)
	}
	if err = database.DB.QueryRowContext(ctx, `SELECT started_at FROM usage_sessions WHERE client='claude' AND session_id='session'`).Scan(&sessionStart); err != nil {
		t.Fatal(err)
	}
	wantMain := processStart.Format(sessionStartLayout)
	wantSub := processStart.Add(500 * time.Millisecond).Format(sessionStartLayout)
	if mainStart != wantMain || subStart != wantSub {
		t.Fatalf("captured starts main=%q sub=%q, want %q and %q", mainStart, subStart, wantMain, wantSub)
	}
	if sessionStart != wantMain {
		t.Fatalf("session started_at = %q, want the earlier transcript %q", sessionStart, wantMain)
	}

	resolver, err := service.loadReadPriceResolver(ctx, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	events, err := service.events(ctx, "claude", "session")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
	for _, event := range events {
		attribution, resolveErr := resolver.priceForEvent(event)
		if resolveErr != nil {
			t.Fatal(resolveErr)
		}
		if attribution.provider != "keyA" || attribution.quality != "exact" {
			t.Fatalf("attribution = %#v, want keyA/exact", attribution)
		}
	}

	// Removing only the captured start reproduces the pre-fix state and must
	// flip the same events to estimated.
	if _, err = database.Exec(ctx, `UPDATE usage_sessions SET started_at=''`); err != nil {
		t.Fatal(err)
	}
	events, err = service.events(ctx, "claude", "session")
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		attribution, resolveErr := resolver.priceForEvent(event)
		if resolveErr != nil {
			t.Fatal(resolveErr)
		}
		if attribution.quality != "estimated" {
			t.Fatalf("without a captured start attribution = %#v, want estimated", attribution)
		}
	}
}

// The start is only readable from offset zero, so an upgraded store depends on
// the parser-version reset to obtain it, and a later rewrite must not push it
// forward once it is known.
func TestScanRecoversClaudeSessionStartOnUpgradeAndKeepsItAcrossRewrite(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	projects := filepath.Join(home, ".claude", "projects", "fixture")
	if err := os.MkdirAll(projects, 0o700); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	processStart := t0.Add(time.Minute)
	source := filepath.Join(projects, "session.jsonl")
	opening := `{"type":"user","timestamp":"` + processStart.Format(time.RFC3339Nano) + `","sessionId":"session","message":{"role":"user","content":"go"}}` + "\n"
	event := `{"type":"assistant","timestamp":"` + t0.Add(2*time.Minute).Format(time.RFC3339Nano) + `","sessionId":"session","message":{"role":"assistant","id":"m1","model":"claude-opus","usage":{"input_tokens":10,"output_tokens":1}}}` + "\n"
	if err := os.WriteFile(source, []byte(opening+event), 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(ctx, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := New(database, home)
	service.MachineIdentity = func(context.Context) (string, error) { return "machine-a", nil }
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}

	// Rewind to a version-6 store: scanned, but with no start captured.
	if _, err = database.Exec(ctx, `UPDATE usage_source_files SET parser_version=6, session_started_at='' WHERE path=?`, source); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(ctx, `UPDATE usage_sessions SET started_at=''`); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var recovered string
	if err = database.DB.QueryRowContext(ctx, `SELECT started_at FROM usage_sessions WHERE client='claude' AND session_id='session'`).Scan(&recovered); err != nil {
		t.Fatal(err)
	}
	if want := processStart.Format(sessionStartLayout); recovered != want {
		t.Fatalf("after the parser upgrade started_at = %q, want %q", recovered, want)
	}

	// A rewrite that drops the opening record: the file now reports a later
	// first timestamp, and the stored earlier one has to win.
	if err = os.WriteFile(source, []byte(event), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	var afterRewrite string
	if err = database.DB.QueryRowContext(ctx, `SELECT started_at FROM usage_sessions WHERE client='claude' AND session_id='session'`).Scan(&afterRewrite); err != nil {
		t.Fatal(err)
	}
	if want := processStart.Format(sessionStartLayout); afterRewrite != want {
		t.Fatalf("after the rewrite started_at = %q, want the earlier %q", afterRewrite, want)
	}
}

func boolPointer(value bool) *bool { return &value }
