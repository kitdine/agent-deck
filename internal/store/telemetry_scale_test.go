package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestTelemetrySummaryPlansNeverScanObservations(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.DB.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<20000)
INSERT INTO telemetry_observations SELECT 'u'||i,'receiver','p','1','o','e','k','t','','',printf('2026-11-20T00:%02d:%02dZ',i/60%60,i%60),'','','','','thread','',NULL,NULL,NULL,NULL,NULL,NULL,0,'','unmetered','no_completed_usage' FROM n;
INSERT INTO telemetry_observations SELECT 'm','receiver','p','1','o','e','k','t','','','2026-11-20T09:00:00Z','','','','','thread','',1,1,NULL,NULL,NULL,NULL,1,'entry','pending','';
ANALYZE`); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{telemetryCountsSQL, telemetryCaptureOnlySQL, telemetryLastReceivedSQL, telemetryUnmeteredSQL, telemetryReceivedSQL, telemetrySupportSQL} {
		var args []any
		for range strings.Count(query, "?") {
			args = append(args, "unmetered")
		}
		rows, err := database.DB.Query("EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		plan := ""
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan += detail + "\n"
		}
		rows.Close()
		if !strings.Contains(plan, "telemetry_observations_state") || strings.Contains(plan, "SCAN telemetry_observations") {
			t.Fatalf("%s\n%s", query, plan)
		}
		if query == telemetryCountsSQL && !strings.Contains(plan, "COVERING INDEX") {
			t.Fatalf("counts read the rows:\n%s", plan)
		}
		if strings.Contains(plan, "TEMP B-TREE") {
			t.Fatalf("the newest row is sorted out of every row:\n%s", plan)
		}
	}
	summary, err := database.TelemetrySummary(ctx)
	if err != nil || summary.Pending != 1 || summary.LastReceivedAt != "2026-11-20T09:00:00Z" || summary.LastSupportEntry != "entry" {
		t.Fatalf("%+v %v", summary, err)
	}
}

func TestReceiverRecordsWithoutUsageAddAtMostOneRowPerMinute(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	at := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	var batch []TelemetryObservation
	for i := range 600 { // ten minutes, one record a second
		batch = append(batch, TelemetryObservation{Key: fmt.Sprint("u", i), Source: "receiver", ThreadID: "t", ReceivedAt: at.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano), State: "unmetered", Reason: "no_completed_usage"})
	}
	count := func() (total, imported, metered int) {
		if err := database.DB.QueryRow(`SELECT count(*),sum(source='import'),sum(metered) FROM telemetry_observations`).Scan(&total, &imported, &metered); err != nil {
			t.Fatal(err)
		}
		return
	}
	for round := range 2 {
		if round == 1 { // the journal is read again later and stores nothing more
			for i := range batch {
				batch[i].ReceivedAt = at.Add(599 * time.Second).Format(time.RFC3339Nano)
			}
		}
		if _, err := database.ApplyTelemetryObservations(ctx, batch, nil, nil); err != nil {
			t.Fatal(err)
		}
		if total, _, _ := count(); total != 10 {
			t.Fatalf("%d rows", total)
		}
	}
	// Records with usage, and every imported record, are always stored.
	one := int64(1)
	var kept []TelemetryObservation
	for i := range 3 {
		received := at.Add(550 * time.Second).Format(time.RFC3339Nano)
		kept = append(kept, TelemetryObservation{Key: fmt.Sprint("i", i), Source: "import", ReceivedAt: received, State: "unmetered"},
			TelemetryObservation{Key: fmt.Sprint("m", i), Source: "receiver", ThreadID: "t", RecordAt: fmt.Sprint(i), ReceivedAt: received, Metered: true, InputTokens: &one, OutputTokens: &one, State: "pending"})
	}
	if _, err := database.ApplyTelemetryObservations(ctx, kept, nil, nil); err != nil {
		t.Fatal(err)
	}
	if total, imported, metered := count(); total != 16 || imported != 3 || metered != 3 {
		t.Fatalf("%d rows, %d imported, %d metered", total, imported, metered)
	}
}

// A clock set back makes the last stored row older than an earlier one.
func TestTelemetrySummaryKeepsTheLatestTimeAfterTheClockIsSetBack(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	one := int64(1)
	for _, item := range []struct{ key, at, entry string }{{"a", "2026-11-20T10:00:00Z", "newest"}, {"b", "2026-11-20T09:00:00Z", "older"}} {
		if _, err := database.ApplyTelemetryObservations(ctx, []TelemetryObservation{
			{Key: item.key, Source: "receiver", ThreadID: "t", RecordAt: item.key, ReceivedAt: item.at, Metered: true, InputTokens: &one, OutputTokens: &one, SupportEntry: item.entry, State: "pending"},
		}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if summary, err := database.TelemetrySummary(ctx); err != nil || summary.LastReceivedAt != "2026-11-20T10:00:00Z" || summary.LastSupportEntry != "newest" || summary.Pending != 2 {
		t.Fatalf("%+v %v", summary, err)
	}
	// Records without usage: the one after the change is stored, not throttled.
	for _, item := range []struct{ key, at string }{{"c", "2026-11-20T12:00:00Z"}, {"d", "2026-11-20T11:00:00Z"}, {"e", "2026-11-20T11:00:30Z"}} {
		if _, err := database.ApplyTelemetryObservations(ctx, []TelemetryObservation{{Key: item.key, Source: "receiver", ThreadID: "t", ReceivedAt: item.at, State: "unmetered"}}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	var stored int
	if err := database.DB.QueryRow(`SELECT count(*) FROM telemetry_observations WHERE state='unmetered'`).Scan(&stored); err != nil || stored != 2 {
		t.Fatalf("%d rows %v", stored, err)
	}
	if summary, err := database.TelemetrySummary(ctx); err != nil || summary.LastReceivedAt != "2026-11-20T12:00:00Z" || summary.LastSupportEntry != "newest" {
		t.Fatalf("%+v %v", summary, err)
	}
}

func TestUnmeteredReceptionWindowCountsImportsBeforeFiltering(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	batch := []TelemetryObservation{
		{Key: "most-recent-clock", Source: "receiver", State: "unmetered", ReceivedAt: "2026-11-25T08:00:00Z"},
		{Key: "after-clock-reset", Source: "receiver", State: "unmetered", ReceivedAt: "2026-11-20T08:00:00Z"},
	}
	if _, err := database.ApplyTelemetryObservations(ctx, batch, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<4095)
INSERT INTO telemetry_observations SELECT 'import-'||i,'import','p','1','o','e','k','t','','','2026-11-30T08:00:00Z','','','','','thread','',NULL,NULL,NULL,NULL,NULL,NULL,0,'','unmetered','' FROM n`); err != nil {
		t.Fatal(err)
	}
	wantTime := func(want string) {
		t.Helper()
		summary, err := database.TelemetrySummary(ctx)
		if err != nil || summary.LastReceivedAt != want {
			t.Fatalf("reception at %q, want %s, err=%v", summary.LastReceivedAt, want, err)
		}
	}
	// There is one receiver in the bounded window. Imports can neither
	// contribute a timestamp nor cause the older receiver to enter the window.
	wantTime("2026-11-20T08:00:00Z")
	if _, err := database.ApplyTelemetryObservations(ctx, []TelemetryObservation{
		{Key: "last-import", Source: "import", State: "unmetered", ReceivedAt: "2026-11-30T08:00:00Z"},
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	// An import-only window falls back to the exact receiver result.
	wantTime("2026-11-25T08:00:00Z")
	written, err := database.ApplyTelemetryObservations(ctx, []TelemetryObservation{
		{Key: "recent-receiver", Source: "receiver", State: "unmetered", ReceivedAt: "2026-11-20T08:00:01Z"},
	}, nil, nil)
	if err != nil || written.Unmetered != 1 || written.Inserted != 0 {
		t.Fatalf("ingest after import-only window: %+v, %v", written, err)
	}
}
