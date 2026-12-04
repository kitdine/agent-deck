package quota

import (
	"context"
	"database/sql"
	"reflect"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

func TestApplyObservationFirstEverIsNotAReset(t *testing.T) {
	next := Observation{UsedPercent: 10, ObservedAt: time.Now()}
	updated, observedResetAt, reset := ApplyObservation(nil, next)
	if reset {
		t.Fatal("the first observation for a key must never be a reset")
	}
	if !observedResetAt.IsZero() {
		t.Fatal("observedResetAt must be zero when no reset was observed")
	}
	if updated.Prior != nil {
		t.Fatal("a first observation has no prior")
	}
}

func TestApplyObservationResetOnlyOnDecrease(t *testing.T) {
	t1 := time.Date(2026, 9, 10, 10, 0, 0, 0, time.UTC)
	first := Observation{UsedPercent: 40, ObservedAt: t1, ResetsAt: t1.Add(2 * time.Hour)}
	stored := Stored{Latest: first}

	t2 := t1.Add(time.Hour)
	// resets_at has now passed, but used_percent increased: no local reset.
	increased := Observation{UsedPercent: 55, ObservedAt: t2, ResetsAt: first.ResetsAt}
	_, observedResetAt, reset := ApplyObservation(&stored, increased)
	if reset {
		t.Fatal("resets_at passing without a decrease must not be treated as a reset")
	}
	if !observedResetAt.IsZero() {
		t.Fatal("observedResetAt must stay zero when resets_at passes without a decrease")
	}

	t3 := t2.Add(time.Hour)
	decreased := Observation{UsedPercent: 5, ObservedAt: t3, ResetsAt: t3.Add(2 * time.Hour)}
	updated, observedResetAt, reset := ApplyObservation(&stored, decreased)
	if !reset {
		t.Fatal("a decrease in used_percent must be observed as a reset")
	}
	if !observedResetAt.Equal(t3) {
		t.Fatalf("observedResetAt = %v, want %v", observedResetAt, t3)
	}
	if updated.Prior == nil || updated.Prior.UsedPercent != first.UsedPercent {
		t.Fatal("the prior observation must carry forward exactly the previous latest")
	}
}

func TestApplyObservationRetainsOnlyOnePrior(t *testing.T) {
	t1 := time.Now()
	stored := Stored{Latest: Observation{UsedPercent: 10, ObservedAt: t1}}
	t2 := t1.Add(time.Hour)
	updated, _, _ := ApplyObservation(&stored, Observation{UsedPercent: 20, ObservedAt: t2})
	t3 := t2.Add(time.Hour)
	updated, _, _ = ApplyObservation(&updated, Observation{UsedPercent: 30, ObservedAt: t3})

	if updated.Latest.UsedPercent != 30 {
		t.Fatalf("Latest.UsedPercent = %v, want 30", updated.Latest.UsedPercent)
	}
	if updated.Prior == nil || updated.Prior.UsedPercent != 20 {
		t.Fatal("only the immediately preceding observation may be retained as Prior")
	}
}

func TestSelectObservationNewestWins(t *testing.T) {
	older := Observation{Source: SourceClaudeProse, ObservedAt: time.Unix(100, 0)}
	newer := Observation{Source: SourceClaudeProse, ObservedAt: time.Unix(200, 0)}
	got, ok := SelectObservation([]Observation{older, newer})
	if !ok || got.ObservedAt != newer.ObservedAt {
		t.Fatalf("SelectObservation must return the newest observation")
	}
}

func TestSelectObservationEqualAgePrefersStatusLine(t *testing.T) {
	at := time.Unix(100, 0)
	prose := Observation{Source: SourceClaudeProse, ObservedAt: at}
	statusLine := Observation{Source: SourceClaudeStatusLine, ObservedAt: at}

	got, ok := SelectObservation([]Observation{prose, statusLine})
	if !ok || got.Source != SourceClaudeStatusLine {
		t.Fatalf("equal-age tie must resolve to the status-line route, got %+v", got)
	}

	// Order in the input must not matter.
	got, ok = SelectObservation([]Observation{statusLine, prose})
	if !ok || got.Source != SourceClaudeStatusLine {
		t.Fatalf("equal-age tie must resolve to the status-line route regardless of order, got %+v", got)
	}
}

func TestSelectObservationEmpty(t *testing.T) {
	if _, ok := SelectObservation(nil); ok {
		t.Fatal("selecting from no candidates must report not-found")
	}
}

func TestAcceptNewerAlwaysWins(t *testing.T) {
	existing := Observation{Source: SourceClaudeProse, ObservedAt: time.Unix(100, 0)}
	newer := Observation{Source: SourceClaudeProse, ObservedAt: time.Unix(200, 0)}
	if !Accept(existing, newer) {
		t.Fatal("a strictly newer observation must be accepted")
	}
}

func TestAcceptRejectsOlder(t *testing.T) {
	existing := Observation{Source: SourceClaudeProse, ObservedAt: time.Unix(200, 0)}
	older := Observation{Source: SourceClaudeProse, ObservedAt: time.Unix(100, 0)}
	if Accept(existing, older) {
		t.Fatal("an older observation arriving later must not override the newer stored one (QD-R1-F1)")
	}
}

func TestAcceptEqualAgeTiebreak(t *testing.T) {
	at := time.Unix(100, 0)
	statusLine := Observation{Source: SourceClaudeStatusLine, ObservedAt: at}
	prose := Observation{Source: SourceClaudeProse, ObservedAt: at}

	if !Accept(prose, statusLine) {
		t.Fatal("an equal-age status-line observation must replace an equal-age prose one")
	}
	if Accept(statusLine, prose) {
		t.Fatal("an equal-age prose observation must not replace an equal-age status-line one (QD-R1-F1)")
	}
}

func TestApplyObservationCrossRoutePrecisionRequiresLargerDecrease(t *testing.T) {
	t1 := time.Date(2026, 9, 10, 10, 0, 0, 0, time.UTC)
	stored := Stored{Latest: Observation{Source: SourceClaudeStatusLine, UsedPercent: 22.4, ObservedAt: t1}}

	t2 := t1.Add(5 * time.Minute)
	prose := Observation{Source: SourceClaudeProse, UsedPercent: 22, ObservedAt: t2}
	_, _, reset := ApplyObservation(&stored, prose)
	if reset {
		t.Fatal("a sub-threshold cross-route decrease (22.4->22) must not be a reset (QD-R1-F2)")
	}

	bigDrop := Observation{Source: SourceClaudeProse, UsedPercent: 5, ObservedAt: t2}
	statusLine := Stored{Latest: Observation{Source: SourceClaudeStatusLine, UsedPercent: 80, ObservedAt: t1}}
	_, observedResetAt, reset := ApplyObservation(&statusLine, bigDrop)
	if !reset || !observedResetAt.Equal(t2) {
		t.Fatal("a large cross-route decrease (80->5) must still be a reset")
	}
}

func TestApplyObservationSameSourceAnyDecreaseIsAReset(t *testing.T) {
	t1 := time.Date(2026, 9, 10, 10, 0, 0, 0, time.UTC)
	stored := Stored{Latest: Observation{Source: SourceClaudeStatusLine, UsedPercent: 22.4, ObservedAt: t1}}
	t2 := t1.Add(5 * time.Minute)
	next := Observation{Source: SourceClaudeStatusLine, UsedPercent: 22.1, ObservedAt: t2}
	_, _, reset := ApplyObservation(&stored, next)
	if !reset {
		t.Fatal("a same-source decrease must be a reset even when smaller than the cross-route threshold")
	}
}

func TestAntigravityObservationPrecedenceInBothOrders(t *testing.T) {
	at := time.Now().UTC()
	for _, pair := range []struct {
		client    Client
		low, high Source
	}{
		{ClientAntigravity, SourceAntigravityStatusLine, SourceAntigravityQuota},
		{ClientClaude, SourceClaudeProse, SourceClaudeStatusLine},
	} {
		low := Observation{Client: pair.client, Source: pair.low, ObservedAt: at}
		high := Observation{Client: pair.client, Source: pair.high, ObservedAt: at}
		if !Accept(low, high) || Accept(high, low) {
			t.Fatalf("%s persistence tie-break did not favor %q", pair.client, pair.high)
		}
		for _, candidates := range [][]Observation{{low, high}, {high, low}} {
			if selected, ok := SelectObservation(candidates); !ok || selected.Source != pair.high {
				t.Fatalf("%s selection = %+v, %v", pair.client, selected, ok)
			}
		}
		low.ObservedAt = at.Add(time.Nanosecond)
		if !Accept(high, low) {
			t.Fatal("source priority displaced a newer observation")
		}
	}
}

func TestApplyObservationAntigravityRejectsUnknownOrDisabledComparison(t *testing.T) {
	at := time.Now().UTC()
	pool := "verified-fixture"
	first := Observation{Client: ClientAntigravity, Source: SourceAntigravityStatusLine, UsedPercentKnown: true,
		UsedPercent: 80, ObservedAt: at, ResetsAt: at.Add(time.Hour), PoolKey: &pool}
	next := first
	next.UsedPercent, next.ObservedAt = 10, at.Add(time.Minute)
	history := first
	history.ObservedAt = at.Add(-time.Minute)
	for _, change := range []func(*Observation){
		func(w *Observation) { w.UsedPercentKnown = false },
		func(w *Observation) { w.Disabled = true },
		func(w *Observation) { w.PoolKey = nil },
	} {
		for _, changePrior := range []bool{true, false} {
			existing := Stored{Latest: first, Prior: &history}
			candidate := next
			if changePrior {
				change(&existing.Latest)
			} else {
				change(&candidate)
			}
			updated, resetTime, reset := ApplyObservation(&existing, candidate)
			if reset || !resetTime.IsZero() || updated.Prior != &history || updated.Latest != candidate {
				t.Fatalf("ineligible comparison replaced history: %+v, %v, %t", updated, resetTime, reset)
			}
		}
	}
}

func TestAntigravityQuotaWindowRoundTrip(t *testing.T) {
	ctx := context.Background()
	core, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	quota := NewStore(core.DB)
	at := time.Date(2026, 11, 27, 0, 0, 0, 123, time.UTC)
	zero, pool, precision := int64(0), "registered-pool", 0.25
	observations := []Observation{
		{Client: ClientAntigravity, WindowKey: "known-zero", Source: "antigravity_statusline", ObservedAt: at,
			VendorOrder: 1, Label: "Known", WindowMinutes: 300, UsedPercentKnown: true, RemainingAmount: &zero,
			PoolKey: &pool, PrecisionPP: &precision, ResetsAt: at.Add(5 * time.Hour), AccountEvidence: 1},
		{Client: ClientAntigravity, WindowKey: "absent", Source: "antigravity_quota", ObservedAt: at,
			VendorOrder: 2, WindowMinutesReason: ReasonNotReported},
		{Client: ClientAntigravity, WindowKey: "disabled", Source: "antigravity_statusline", ObservedAt: at,
			VendorOrder: 3, Disabled: true},
	}
	for _, obs := range observations {
		accepted, reset, sticky, err := quota.Record(ctx, obs)
		if err != nil || !accepted || reset || !sticky.IsZero() {
			t.Fatalf("Record(%s) = %t, %t, %v, %v", obs.WindowKey, accepted, reset, sticky, err)
		}
	}
	var resetText string
	if err := core.DB.QueryRowContext(ctx, `SELECT resets_at FROM quota_windows_v2 WHERE window_key='absent'`).Scan(&resetText); err != nil || resetText != "" {
		t.Fatalf("unknown reset stored as %q: %v", resetText, err)
	}
	windows, err := quota.Windows(ctx, ClientAntigravity)
	if err != nil || len(windows) != len(observations) {
		t.Fatalf("Windows = %+v: %v", windows, err)
	}
	tx, err := core.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i, want := range observations {
		wantWindow := Window{
			WindowKey: want.WindowKey, Label: want.Label, Source: want.Source, ObservedAt: want.ObservedAt,
			AccountEvidence: want.AccountEvidence, VendorOrder: want.VendorOrder, WindowMinutes: want.WindowMinutes,
			WindowMinutesReason: want.WindowMinutesReason, UsedPercentKnown: want.UsedPercentKnown,
			RemainingAmount: want.RemainingAmount, PoolKey: want.PoolKey, PrecisionPP: want.PrecisionPP,
			Disabled: want.Disabled, ResetsAt: want.ResetsAt,
		}
		if !reflect.DeepEqual(windows[i], wantWindow) {
			t.Errorf("window %q = %+v, want %+v", want.WindowKey, windows[i], wantWindow)
		}
		got, sticky, err := queryStored(ctx, tx, ClientAntigravity, "", want.WindowKey)
		if err != nil || got == nil || !reflect.DeepEqual(got.Latest, want) || !sticky.IsZero() {
			t.Errorf("stored %q = %+v, reset %v, error %v, want %+v", want.WindowKey, got, sticky, err, want)
		}
	}
}

func TestAntigravityQuotaIneligibleWindowsPreserveResetHistory(t *testing.T) {
	ctx := context.Background()
	core, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	quota := NewStore(core.DB)
	at := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	pool := "fixture-pool"
	for i, test := range []struct {
		percent               float64
		known, disabled       bool
		reset                 bool
		stickyHour, priorHour int
		prior                 float64
	}{
		{60, true, false, false, -1, -1, 0},
		{40, true, false, true, 1, 0, 60},
		{0, false, false, false, 1, 0, 60},
		{35, true, false, false, 1, 0, 60},
		{10, true, true, false, 1, 0, 60},
		{5, true, false, false, 1, 0, 60},
		{0, true, false, true, 6, 5, 5},
	} {
		obs := Observation{Client: ClientAntigravity, WindowKey: "fixture", Source: "antigravity_statusline",
			ObservedAt: at.Add(time.Duration(i) * time.Hour), UsedPercent: test.percent,
			UsedPercentKnown: test.known, Disabled: test.disabled, PoolKey: &pool, ResetsAt: at.Add(12 * time.Hour)}
		accepted, reset, sticky, err := quota.Record(ctx, obs)
		var wantSticky time.Time
		if test.stickyHour >= 0 {
			wantSticky = at.Add(time.Duration(test.stickyHour) * time.Hour)
		}
		if err != nil || !accepted || reset != test.reset || !sticky.Equal(wantSticky) {
			t.Fatalf("reading %d: accepted=%t reset=%t sticky=%v: %v", i, accepted, reset, sticky, err)
		}
		var prior sql.NullFloat64
		var priorAt sql.NullString
		if err := core.DB.QueryRowContext(ctx, `SELECT prior_used_percent,prior_observed_at FROM quota_windows_v2`).Scan(&prior, &priorAt); err != nil {
			t.Fatal(err)
		}
		if test.priorHour < 0 {
			if prior.Valid || priorAt.Valid {
				t.Fatalf("first reading has prior history: %v, %v", prior, priorAt)
			}
		} else if !prior.Valid || prior.Float64 != test.prior || !priorAt.Valid || priorAt.String != at.Add(time.Duration(test.priorHour)*time.Hour).Format(timeLayout) {
			t.Fatalf("reading %d: prior history changed to %v, %v", i, prior, priorAt)
		}
	}
}

func TestAntigravityQuotaReadsSchema39DefaultsAndChecksResetTime(t *testing.T) {
	ctx := context.Background()
	core, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	// Exercise a physical schema-39 quota shape with no new columns to select.
	if _, err := core.DB.ExecContext(ctx, `
		DROP TRIGGER quota_antigravity_samples_on_session_delete;
		DROP TABLE quota_antigravity_samples;
		ALTER TABLE quota_windows_v2 DROP COLUMN used_percent_known;
		ALTER TABLE quota_windows_v2 DROP COLUMN remaining_amount;
		ALTER TABLE quota_windows_v2 DROP COLUMN pool_key;
		ALTER TABLE quota_windows_v2 DROP COLUMN precision_pp;
		ALTER TABLE quota_windows_v2 DROP COLUMN disabled;
		ALTER TABLE quota_envelopes_v2 DROP COLUMN credits_account_evidence;
		ALTER TABLE quota_envelopes_v2 DROP COLUMN credits_observed_at;
		UPDATE schema_metadata SET version=39;
		INSERT INTO quota_windows_v2(client, window_key, source, observed_at, used_percent, resets_at, account_evidence)
		VALUES('claude','fixture','claude_status_line','2026-11-27T00:00:00Z',0,'',1);
		INSERT INTO quota_envelopes_v2(client,capture_open_boot,usage_unchanged_runs) VALUES('claude','',3);`); err != nil {
		t.Fatal(err)
	}
	read := func(t *testing.T, corrupt bool) {
		t.Helper()
		tx, err := core.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		r, err := NewSnapshotReader(ctx, tx)
		if err != nil || r.ReadVersion().Schema != 39 {
			t.Fatalf("schema 39 snapshot: %v, %v", r, err)
		}
		windows, windowsErr := r.Windows(ctx, ClientClaude)
		stored, _, storedErr := queryStored(ctx, tx, ClientClaude, "", "fixture")
		if corrupt {
			if windowsErr == nil || storedErr == nil {
				t.Fatalf("bad nonempty reset timestamp was accepted: Windows %v, queryStored %v", windowsErr, storedErr)
			}
			return
		}
		if windowsErr != nil || len(windows) != 1 {
			t.Fatalf("schema 39 windows: %+v, %v", windows, windowsErr)
		}
		w := windows[0]
		if !w.UsedPercentKnown || w.UsedPercent != 0 || w.RemainingAmount != nil || w.PoolKey != nil ||
			w.PrecisionPP != nil || w.Disabled || !w.ResetsAt.IsZero() || w.AccountEvidence != 1 {
			t.Fatalf("schema 39 defaults: %+v", w)
		}
		if storedErr != nil || stored == nil || !stored.Latest.UsedPercentKnown || stored.Latest.UsedPercent != 0 ||
			!stored.Latest.ResetsAt.IsZero() || stored.Latest.AccountEvidence != 1 {
			t.Fatalf("schema 39 stored values: %+v, %v", stored, storedErr)
		}
		usage, present, err := r.Usage(ctx, ClientClaude)
		if err != nil || !present || !usage.Envelope.CreditsObservedAt.IsZero() || usage.Envelope.CreditsAccountEvidence != 0 ||
			usage.Claude.OpenedAt.Boot != "" || usage.claudeSchedule.UnchangedRuns != 3 {
			t.Fatalf("schema 39 envelope: %+v, present=%t: %v", usage, present, err)
		}
	}
	read(t, false)
	if _, err := core.DB.ExecContext(ctx, `UPDATE quota_windows_v2 SET resets_at='invalid'`); err != nil {
		t.Fatal(err)
	}
	read(t, true)
}

func TestAntigravityQuotaCreditsRoundTrip(t *testing.T) {
	ctx := context.Background()
	core, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	quota := NewStore(core.DB)
	at := time.Date(2026, 11, 27, 0, 0, 0, 123, time.UTC)
	record := EnvelopeRecord{Client: ClientAntigravity, Source: "antigravity_quota", ObservedAt: at,
		CreditsObservedAt: at.Add(time.Second), CreditsAccountEvidence: 1}
	if err := quota.PutEnvelope(ctx, record); err != nil {
		t.Fatal(err)
	}
	if err := quota.PutEnvelopeFailure(ctx, ClientAntigravity, ReasonProbeFailed, at.Add(time.Minute), time.Time{}, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, ok, err := quota.Envelope(ctx, ClientAntigravity)
	if err != nil || !ok || !got.CreditsObservedAt.Equal(record.CreditsObservedAt) || got.CreditsAccountEvidence != 1 || got.Failure != ReasonProbeFailed {
		t.Fatalf("Credits after ordinary probe failure: %+v, present=%t: %v", got, ok, err)
	}
	record.CreditsObservedAt, record.CreditsAccountEvidence = time.Time{}, 0
	if err := quota.PutEnvelope(ctx, record); err != nil {
		t.Fatal(err)
	}
	got, ok, err = quota.Envelope(ctx, ClientAntigravity)
	if err != nil || !ok || !got.CreditsObservedAt.IsZero() || got.CreditsAccountEvidence != 0 {
		t.Fatalf("cleared Credits: %+v, present=%t: %v", got, ok, err)
	}
}
