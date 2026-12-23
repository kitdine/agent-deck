package quota

import (
	"context"
	"testing"
	"time"
)

func TestQuotaRetentionProjection(t *testing.T) {
	t.Run("order", testLaterThanFailure)
	t.Run("reboot", testRebootThenSuccess)
	t.Run("schedule", testScheduledFailureStamp)
}
func testScheduledFailureStamp(t *testing.T) {
	ctx, r, lock := refreshFixture(t)
	base := time.Date(2034, 3, 2, 10, 0, 0, 0, time.UTC)
	cycle := startIdentityCycle(t, ctx, r.store, lock, base)
	result, err := r.store.ApplyClaudeIdentity(ctx, cycle, syntheticClaudeIdentity(1, 1), time.Time{}, time.Time{}, func(context.Context, Generation) error { return nil })
	requireQuotaOutcome(t, result.Outcome, err, WriteCommitted)
	tx, err := r.core.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	p, err := readRetentionProof(ctx, tx, ClientClaude, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{ClaudeWindowFiveHour, ClaudeWindowSevenDay} {
		obs := Observation{Client: ClientClaude, Source: SourceClaudeStatusLine, WindowKey: key, ObservedAt: base, WindowMinutes: 300, AccountEvidence: 1}
		evidence := windowEvidence{directEvidence, ObservationClock{base, BootStamp{"scheduled", 1}}, 5 * time.Minute, p}
		accepted, _, _, err := writeQuotaWindowWithEvidence(ctx, tx, obs, 0, cycle.seq, &evidence)
		if !accepted || err != nil {
			t.Fatalf("initial write %v %v", accepted, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	failed := false
	reads := 0
	expected := ObservationClock{base.Add(time.Minute), BootStamp{"scheduled", int64(time.Minute)}}
	scheduler := Scheduler{Store: r.store, Interval: 5 * time.Minute, MaxBackoff: time.Hour,
		Now: func() time.Time {
			if failed {
				reads++
				if reads > 1 {
					return expected.Wall.Add(time.Second)
				}
			}
			return expected.Wall
		},
		QuotaBootStamp: func() *BootStamp {
			if !failed || reads > 0 {
				t.Fatal("failure clock sampled outside observation")
			}
			return &expected.Stamp
		},
		ProbeClaudeIdentity: func(context.Context, string) IdentityObservation { return syntheticClaudeIdentity(1, 1) },
		ProbeClaudeProse: func(context.Context, time.Time, time.Duration) (ClaudeProseResult, error) {
			failed = true
			return ClaudeProseResult{}, &ClaudeFailureError{Kind: ClaudeFailureSpawn}
		},
	}
	_, _, err = scheduler.RunRefresh(refreshContext(t), r, lock, TriggerManual, map[Client]Reason{ClientClaude: ""})
	if err != nil || !failed {
		t.Fatalf("refresh failure not exercised %v", err)
	}
	entries, err := retentionEntries(ctx, r.core.DB, ClientClaude, 0)
	if err != nil || len(entries) != 2 {
		t.Fatalf("missing test evidence %v", err)
	}
	for key, e := range entries {
		if e.Boundary.Stamp != expected.Stamp || !e.Boundary.Wall.Equal(expected.Wall) || e.Later {
			t.Fatalf("%s failure recorded late %+v", key, e)
		}
	}
}

func TestQuotaObservationDeadlines(t *testing.T) {
	base := time.Date(2034, 3, 2, 10, 0, 0, 0, time.UTC)
	for _, e := range []time.Duration{5 * time.Minute, 40 * time.Minute, time.Hour} {
		for _, d := range []time.Duration{e, 2*e - 1, 2 * e, 24 * time.Hour} {
			w := WindowPresentation{Reading: &Window{ObservedAt: base}, displayPlan: displayPlan{base.Add(e), e}}
			w.classify(ObservationClock{Wall: base.Add(d)}, false, false, false)
			if w.Expired != (d >= 2*e) || w.PreviousPeriod || !w.Reading.ObservedAt.Equal(base) {
				t.Fatal(e, d, w)
			}
		}
	}
	w := WindowPresentation{Reading: &Window{ObservedAt: base, ResetsAt: base.Add(time.Hour), UsedPercent: 82}, Receipt: ObservationClock{base, BootStamp{"A", 1}}}
	w.classify(ObservationClock{base, BootStamp{"A", 1 + int64(time.Hour)}}, true, true, false)
	if !w.PreviousPeriod || w.Retained || w.Expired || w.Reading.UsedPercent != 82 {
		t.Fatal(w)
	}
}
func TestQuotaDisplaySchedule(t *testing.T) {
	t.Run("expiredPlan", func(t *testing.T) {
		r := newRetentionRig(t)
		r.login(0)
		r.put(r.on("A", 0), directEvidence, 0, five)
		elapsed := 11 * time.Minute
		check := func() {
			t.Helper()
			got := r.read(r.on("A", elapsed))
			if len(got.Windows) != 1 || !got.Windows[0].Expired || got.Windows[0].Interval != 5*time.Minute || !got.Windows[0].ExpectedUpdateAt.Equal(r.base.Add(5*time.Minute)) {
				t.Fatal(got)
			}
		}
		check()
		settings := DefaultSettings()
		settings.ProbeInterval = 30 * time.Minute
		if err := saveSettingsWithClock(r.ctx, r.s.core, settings, func() time.Time { return r.base.Add(elapsed) }); err != nil {
			t.Fatal(err)
		}
		check()
	})

	t.Run("settings", func(t *testing.T) {
		r := newRetentionRig(t)
		now := r.base
		clock := func() time.Time { return now }
		settings := DefaultSettings()
		settings.ProbeInterval = 15 * time.Minute
		if err := saveSettingsWithClock(r.ctx, r.s.core, settings, clock); err != nil {
			t.Fatal(err)
		}
		r.login(0)
		r.put(r.on("A", 0), directEvidence, 0, five, week)
		now = now.Add(12 * time.Minute)
		settings.ProbeInterval = 5 * time.Minute
		if err := saveSettingsWithClock(r.ctx, r.s.core, settings, clock); err != nil {
			t.Fatal(err)
		}
		r.start(13 * time.Minute)
		r.fail(r.on("A", 13*time.Minute))
		now = now.Add(2 * time.Minute)
		if err := saveSettingsWithClock(r.ctx, r.s.core, settings, clock); err != nil {
			t.Fatal(err)
		}
		got := r.read(r.on("B", time.Hour))
		if !got.Failed || got.Partial || len(got.Windows) != 2 {
			t.Fatal(got)
		}
		for _, w := range got.Windows {
			if !w.ExpectedUpdateAt.Equal(r.base.Add(12*time.Minute)) || w.Interval != 5*time.Minute || w.Retained || w.Expired || !w.Reading.ObservedAt.Equal(r.base) {
				t.Fatal(w)
			}
		}
	})

	r := newRetentionRig(t)
	r.login(0)
	if _, err := r.s.db.Exec("INSERT INTO quota_envelopes_v2(client,usage_interval_seconds) VALUES('claude',3600) ON CONFLICT(client) DO UPDATE SET usage_interval_seconds=3600"); err != nil {
		t.Fatal(err)
	}
	r.put(r.on("A", 0), directEvidence, 0, five, week)
	if r.read(r.on("A", 39*time.Minute)).Windows[0].Interval != time.Hour {
		t.Fatal("idle interval")
	}
	r.start(40 * time.Minute)
	out, err := r.s.resetClaudeScheduleForCycle(r.ctx, r.cycle, 0)
	requireQuotaOutcome(t, out, err, WriteCommitted)
	for _, d := range []time.Duration{40, 44, 45, 90} {
		got := r.read(r.on("B", d*time.Minute))
		for _, w := range got.Windows {
			if !w.ExpectedUpdateAt.Equal(r.base.Add(40*time.Minute)) || w.Interval != 5*time.Minute || w.Expired != (d >= 45) {
				t.Fatal(d, w)
			}
		}
	}
}
func TestCodexQuotaStabilityReplay(t *testing.T) {
	r := newRetentionRig(t)
	step := func(n int, id, usage string, count int, confirmed bool) {
		t.Helper()
		r.start(time.Duration(n) * time.Minute)
		var result CodexCycleResult
		if id != "" {
			result.Identity = &IdentityObservation{State: IdentityIdentified, Display: IdentityDisplay{EmailMasked: "c***x@example.test"}}
			result.proof.identityDigest = accountDigest(ClientCodex, id)
		}
		if usage != "" {
			result.Usage = &CodexResult{AccountID: usage, Windows: []Observation{{WindowKey: "primary", WindowMinutes: 300, UsedPercent: float64(n)}}}
			result.proof.matched = id == usage
		}
		out, err := r.s.CommitCodexCycle(r.ctx, r.cycle, result, time.Time{}, time.Time{})
		requireQuotaOutcome(t, out, err, WriteCommitted)
		got, err := readQuota(r.s.db, r.ctx, func(q *SnapshotReader) (RetentionProjection, error) {
			return q.DesktopRetention(r.ctx, "", ClientCodex, r.on("A", time.Duration(n)*time.Minute), 5*time.Minute)
		})
		if err != nil || len(got.Windows) != count || got.Confirmed != confirmed {
			t.Fatalf("step %d: %+v %v", n, got, err)
		}
		if count > 0 && usage != "" && got.Windows[0].Reading.UsedPercent != float64(n) {
			t.Fatal("wrong observation")
		}
	}
	step(1, "A", "A", 1, true)
	step(2, "A", "", 1, false)
	step(3, "B", "", 0, false)
	step(4, "B", "C", 1, false)
	step(5, "C", "C", 1, true)
	step(6, "", "D", 1, false)
	if ok, _, _, err := r.s.Record(r.ctx, Observation{Client: ClientCodex, Source: SourceCodex, AccountID: "old", ObservedAt: r.base.Add(time.Hour), WindowKey: "primary"}); err != nil || ok {
		t.Fatal("unguarded overwrite", ok, err)
	}
	var seq, rejected int
	if err := r.s.db.QueryRow("SELECT cycle_seq,rejected_through_seq FROM quota_envelopes_v2 WHERE client='codex'").Scan(&seq, &rejected); err != nil || seq != 6 || rejected != 5 {
		t.Fatal(seq, rejected, err)
	}
	r.start(7 * time.Minute)
	out, err := r.s.CommitCodexCycle(r.ctx, r.cycle, CodexCycleResult{Identity: &IdentityObservation{State: IdentitySignedOut}}, time.Time{}, time.Time{})
	requireQuotaOutcome(t, out, err, WriteCommitted)
	step(8, "D", "", 0, false)
	step(9, "D", "D", 1, true)
}

func TestQuotaRejectedVersion(t *testing.T) {
	r := newRetentionRig(t)
	r.login(0)
	tx, err := r.s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var b identityBaseline
	if err = tx.QueryRow("SELECT baseline_correlation,baseline_key_id FROM quota_identities WHERE client='claude'").Scan(&b.correlation, &b.keyID); err != nil {
		t.Fatal(err)
	}
	obs := Observation{Client: ClientClaude, Source: SourceClaudeLocalCache, WindowKey: five, ObservedAt: r.base, WindowMinutes: 300, UsedPercent: 82}
	if ok, _, _, err := writeQuotaWindow(r.ctx, tx, obs, 0, 1); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err = suspendDisplay(r.ctx, tx, ClientClaude, 0, 1, b); err != nil {
		t.Fatal(err)
	}
	saved, err := loadSuspendedDisplay(r.ctx, tx, ClientClaude, 1)
	if err != nil || len(saved.windows) != 1 || saved.baseline.keyID != b.keyID || saved.baseline.correlation != b.correlation || saved.windows[0].Window.UsedPercent != 82 || !saved.windows[0].Window.ObservedAt.Equal(r.base) {
		t.Fatal("suspended binding", err)
	}
	if stale, err := loadSuspendedDisplay(r.ctx, tx, ClientClaude, 2); err != nil || len(stale.windows) != 0 {
		t.Fatal("wrong successor", err)
	}
	if err = clearSuspendedDisplay(r.ctx, tx, ClientClaude, 1); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	r.identify(time.Minute, syntheticClaudeIdentity(2, 1))
	ref := b.keyID + ":" + b.correlation
	for _, tc := range []struct {
		ref  string
		at   time.Time
		want bool
	}{{ref, r.base, true}, {ref, r.base.Add(time.Millisecond), false}, {"different", r.base, false}} {
		got, err := rejectedClaudeCache(r.ctx, r.s.db, tc.ref, tc.at)
		if err != nil || got != tc.want {
			t.Fatal(got, err)
		}
	}
}

func TestQuotaLegacyBinding(t *testing.T) {
	r := newRetentionRig(t)
	r.login(0)
	r.put(r.on("A", 0), "", 0, five)
	if got := r.read(r.on("A", 24*time.Hour)); len(got.Windows) != 1 || got.Confirmed || got.Windows[0].Expired {
		t.Fatal(got)
	}
	wrong := t.TempDir()
	got, err := readQuota(r.s.db, r.ctx, func(q *SnapshotReader) (RetentionProjection, error) {
		return q.DesktopRetention(r.ctx, wrong, ClientClaude, r.on("A", 0), time.Minute)
	})
	if err != nil || !got.Withdrawn || len(got.Windows) != 0 {
		t.Fatal(got, err)
	}
	if _, err = r.s.db.Exec("UPDATE quota_windows_v2 SET context_generation=2"); err != nil {
		t.Fatal(err)
	}
	if got := r.read(r.on("A", time.Minute)); len(got.Windows) != 0 {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		digest, envelope       string
		seq, attempt, rejected int
		failure                string
		want                   int
	}{
		{"a", "a", 4, 4, 0, "", 1}, {"a", "b", 4, 4, 0, "", 0}, {"", "", 0, 0, 0, "", 0}, {"", "", 4, 4, 0, "", 1}, {"a", "a", 4, 5, 0, "probe_failed", 1}, {"a", "a", 4, 5, 4, "probe_failed", 0},
	} {
		if _, err = r.s.db.Exec(`DELETE FROM quota_windows_v2;DELETE FROM quota_envelopes_v2;
 INSERT INTO quota_envelopes_v2(client,account_id,source,observed_at,cycle_seq,rejected_through_seq,failure) VALUES('codex',?,'codex_app_server',?,?,?,?)`, tc.envelope, timeValue(r.base), tc.attempt, tc.rejected, tc.failure); err != nil {
			t.Fatal(err)
		}
		if _, err = r.s.db.Exec(`INSERT INTO quota_windows_v2(client,account_id,window_key,source,observed_at,vendor_order,window_minutes,window_minutes_reason,label,used_percent,resets_at,observed_reset_at,cycle_seq)
 VALUES('codex',?,'primary','codex_app_server',?,0,300,'','',0,'','',?)`, tc.digest, timeValue(r.base), tc.seq); err != nil {
			t.Fatal(err)
		}
		got, err := readQuota(r.s.db, r.ctx, func(q *SnapshotReader) (RetentionProjection, error) {
			return q.DesktopRetention(r.ctx, "", ClientCodex, r.on("B", time.Hour), time.Minute)
		})
		if err != nil || len(got.Windows) != tc.want || got.Confirmed {
			t.Fatal(tc, got, err)
		}
	}
}

func TestQuotaCodexLegacyZeroRejection(t *testing.T) {
	for _, failed := range []bool{false, true} {
		name := "identityOnly"
		if failed {
			name = "usageFailure"
		}
		t.Run(name, func(t *testing.T) {
			r := newRetentionRig(t)
			digest := accountDigest(ClientCodex, "A")
			if _, err := r.s.db.Exec(`INSERT INTO quota_envelopes_v2(client,account_id,source,observed_at,cycle_seq) VALUES('codex',?,'codex_app_server',?,0)`, digest, timeValue(r.base)); err != nil {
				t.Fatal(err)
			}
			if _, err := r.s.db.Exec(`INSERT INTO quota_windows_v2(client,account_id,window_key,source,observed_at,vendor_order,window_minutes,window_minutes_reason,label,used_percent,resets_at,observed_reset_at,cycle_seq)
 VALUES('codex',?,'primary','codex_app_server',?,0,300,'','',82,'','',0)`, digest, timeValue(r.base)); err != nil {
				t.Fatal(err)
			}
			read := func(count int, rejected bool, through CycleSeq) {
				t.Helper()
				got, err := readQuota(r.s.db, r.ctx, func(q *SnapshotReader) (RetentionProjection, error) {
					return q.DesktopRetention(r.ctx, "", ClientCodex, r.on("A", 2*time.Minute), 5*time.Minute)
				})
				if err != nil || len(got.Windows) != count || got.HasRejection != rejected || got.RejectedThrough != through {
					t.Fatal(got, err)
				}
			}
			read(1, false, 0)
			r.start(time.Minute)
			result := CodexCycleResult{Identity: &IdentityObservation{State: IdentityIdentified, Display: IdentityDisplay{EmailMasked: "b***b@example.test"}}, proof: codexAssociationProof{identityDigest: accountDigest(ClientCodex, "B")}}
			if failed {
				result.Failure = &UsageFailure{Trigger: TriggerManual, Reason: ReasonProbeFailed, FailureObservedAt: r.base.Add(time.Minute)}
			}
			out, err := r.s.CommitCodexCycle(r.ctx, r.cycle, result, time.Time{}, time.Time{})
			requireQuotaOutcome(t, out, err, WriteCommitted)
			read(0, true, 0)
			r.start(2 * time.Minute)
			result.Failure = nil
			result.Usage = &CodexResult{AccountID: "B", Windows: []Observation{{WindowKey: "primary", WindowMinutes: 300, UsedPercent: 9}}}
			result.proof.matched = true
			out, err = r.s.CommitCodexCycle(r.ctx, r.cycle, result, time.Time{}, time.Time{})
			requireQuotaOutcome(t, out, err, WriteCommitted)
			var prior CycleSeq
			if failed {
				prior = r.cycle.seq - 1
			}
			read(1, true, prior)
			success := r.cycle.seq
			r.start(3 * time.Minute)
			result.Usage = nil
			result.proof = codexAssociationProof{identityDigest: accountDigest(ClientCodex, "C")}
			out, err = r.s.CommitCodexCycle(r.ctx, r.cycle, result, time.Time{}, time.Time{})
			requireQuotaOutcome(t, out, err, WriteCommitted)
			read(0, true, success)
		})
	}
}
