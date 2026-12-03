package quota

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
	"golang.org/x/sys/unix"
)

func TestAntigravityStatusLineV1Whitelist(t *testing.T) {
	data, err := os.ReadFile("testdata/antigravity/statusline-1.5.21.json")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)
	frame, err := parseAntigravityStatusLineV1(data, at)
	if err != nil || len(frame.windows) != 4 {
		t.Fatalf("windows=%d, err=%v", len(frame.windows), err)
	}
	if frame.maskedEmail != "s***t@example.invalid" {
		t.Fatalf("masked identity = %q", frame.maskedEmail)
	}
	for i, native := range []string{"z-native-bucket", "a-native-bucket", "unreported-bucket", "off-bucket"} {
		w := frame.windows[i]
		key := fmt.Sprintf("agy:%x", sha256.Sum256([]byte(native)))
		if w.WindowKey != key || w.VendorOrder != i || w.ObservedAt != at || w.Source != SourceAntigravityStatusLine ||
			w.WindowMinutes != 0 || w.WindowMinutesReason != ReasonNotReported || w.PoolKey != nil || w.PrecisionPP != nil {
			t.Fatalf("window %d = %+v", i, w)
		}
	}
	a, b, c, d := frame.windows[0], frame.windows[1], frame.windows[2], frame.windows[3]
	if !a.UsedPercentKnown || a.UsedPercent != 75 || a.RemainingAmount == nil || *a.RemainingAmount != 0 ||
		a.ResetsAt != time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC) {
		t.Fatalf("primary window = %+v", a)
	}
	if b.UsedPercentKnown || b.RemainingAmount == nil || *b.RemainingAmount != 120 || b.ResetsAt != at.Add(42*time.Second) {
		t.Fatalf("independent amount/reset window = %+v", b)
	}
	if c.UsedPercentKnown || c.RemainingAmount != nil || !c.ResetsAt.IsZero() || !d.Disabled || d.UsedPercentKnown || d.RemainingAmount != nil {
		t.Fatalf("unknown values or tombstone lost: %+v %+v", c, d)
	}
	for _, raw := range []string{
		`["not an object"]`, `{"quota":[]}`, `{"quota":null}`, `{}{}`, `{"quota":`,
		`{"email":"one","email":"two"}`, `{"quota":{"a":{"disabled":false,"disabled":true}}}`,
		`{"ignored":[{"nested":0,"nested":1}]}`, `{"quota":{},"quot\u0061":{}}`,
		strings.Repeat(" ", MaxStatusLinePayloadBytes+1), `{"ignored":` + strings.Repeat("[", 66) + "0" + strings.Repeat("]", 66) + "}",
	} {
		if _, err := parseAntigravityStatusLineV1([]byte(raw), at); !errors.Is(err, errAntigravityStatusLineShape) {
			t.Fatalf("invalid input length %d returned %v", len(raw), err)
		}
	}
}

func TestAntigravityStaticGateAndSelectionMigration(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	settings := DefaultSettings()
	if settings.AntigravityStatusLineConsent || settings.ClientEnabled(ClientAntigravity) {
		t.Fatal("default selection or consent expanded")
	}
	settings.ProbeEnabled = true
	if got := AntigravityGate(home, settings); got != ReasonProbeDisabled {
		t.Fatalf("unselected gate = %q", got)
	}
	var err error
	settings.ProbeClients, err = ParseProbeClients("antigravity,claude,codex")
	if err != nil || FormatProbeClients(settings.ProbeClients) != "codex,claude,antigravity" {
		t.Fatalf("selection = %+v, %v", settings.ProbeClients, err)
	}
	if got := AntigravityGate(home, settings); got != ReasonRouteUnknown {
		t.Fatalf("missing config gate = %q", got)
	}
	for _, check := range []struct {
		raw  string
		want Reason
	}{
		{`{"modelProvider":"gemini","gcp":{"project":"synthetic"}}`, ReasonNonSubscription},
		{`{"modelProvider":"unregistered","gcp":{"location":"synthetic"}}`, ReasonRouteConflict},
		{`{"modelProvider":"unregistered"}`, ReasonRouteUnknown},
		{`{"modelProvider":"","gcp":{"project":42}}`, ReasonRouteUnknown},
		{`{"modelProvider":"","modelProvider":"gemini"}`, ReasonRouteUnknown},
		{`{"modelProvider":""}`, ""},
		{`{}`, ""},
	} {
		if err := os.WriteFile(config, []byte(check.raw), 0600); err != nil {
			t.Fatal(err)
		}
		if got := AntigravityGate(home, settings); got != check.want {
			t.Fatalf("%s gate = %q, want %q", check.raw, got, check.want)
		}
	}
	settings.AntigravityStatusLineConsent, settings.ProbeEnabled = true, false
	if settings.Validate() == nil || AntigravityGate(home, settings) != ReasonProbeDisabled {
		t.Fatal("reading off admitted consent or route")
	}
	settings.ProbeEnabled, settings.ProbeClients = true, []Client{ClientClaude}
	if settings.Validate() == nil {
		t.Fatal("unselected Antigravity consent passed validation")
	}
	settings.ProbeClients = []Client{ClientAntigravity}
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(outside, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, config); err != nil {
		t.Fatal(err)
	}
	if got := AntigravityGate(home, settings); got != ReasonRouteUnknown {
		t.Fatalf("linked configuration gate = %q", got)
	}
}

func TestAntigravityPassiveCaptureGenerationsAndWatermarks(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	// Store.Open primes a process-wide reader pool whose lifetime may exceed
	// this test. Open it outside the virtual clock.
	core, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		testAntigravityPassiveCaptureGenerationsAndWatermarks(t, home, root, core)
	})
}

func testAntigravityPassiveCaptureGenerationsAndWatermarks(t *testing.T, home, root string, core *store.Store) {
	ctx := t.Context()
	config := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	setRoute := func(raw string) {
		t.Helper()
		if err := os.WriteFile(config, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	setRoute("{}")
	q := NewStore(core.DB)
	begin := func() AntigravityCaptureEntry {
		// Order wall timestamps explicitly. Entry still samples the kernel's
		// monotonic clock and boot ID.
		time.Sleep(time.Millisecond)
		return BeginAntigravityStatusLineCapture(home)
	}
	paused := begin()
	lock, err := store.AcquireQuotaRefreshLock(ctx, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	before, after := DefaultSettings(), DefaultSettings()
	after.ProbeEnabled, after.ProbeClients, after.AntigravityStatusLineConsent = true, []Client{ClientAntigravity}, true
	if err := PrepareAntigravityDelivery(ctx, core, lock, root); err != nil {
		t.Fatal(err)
	}
	if err := SaveManagedSettings(ctx, core, lock, before, after, false); err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	capture := func(entry AntigravityCaptureEntry, raw string, want WriteOutcome) {
		t.Helper()
		deadline, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		out, err := CaptureAntigravityStatusLine(deadline, root, entry, []byte(raw), func() bool { return true }, nil)
		if err != nil || out != want {
			t.Fatalf("capture outcome %q, want %q: %v", out, want, err)
		}
	}
	check := func(generation Generation, invalid ContextInvalidation, windows int) UsageRecord {
		t.Helper()
		u, err := readQuota(core.DB, ctx, func(r *SnapshotReader) (UsageRecord, error) {
			u, _, err := r.Usage(ctx, ClientAntigravity)
			return u, err
		})
		rows, rowErr := q.Windows(ctx, ClientAntigravity)
		if err != nil || rowErr != nil || u.Antigravity.Generation != generation ||
			u.Antigravity.Invalidation != invalid || len(rows) != windows {
			t.Fatalf("generation=%+v, windows=%d, [%v, %v]", u.Antigravity, len(rows), err, rowErr)
		}
		g := QuotaDeliveryGuard{client: ClientAntigravity}
		dir, err := os.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		mirrored, ok := g.layout().readEpoch(int(dir.Fd()))
		dir.Close()
		if !ok || mirrored != generation {
			t.Fatalf("mirror=%d, valid=%v, want %d", mirrored, ok, generation)
		}
		return u
	}
	const accountA = `{"email":"first.owner@example.invalid","quota":{"slot":{"remaining_fraction":0.5},"keep":{"remaining_amount":10}}}`
	const accountB = `{"email":"second.owner@example.invalid","quota":{"slot":{"remaining_fraction":0.75}}}`
	capture(paused, accountA, WriteDropped)
	first := begin()
	capture(first, accountA, WriteCommitted)
	check(0, "", 2)
	if _, err := os.Stat(filepath.Join(root, claudeIdentityKeyName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Antigravity used Claude key: %v", err)
	}
	windows, err := q.Windows(ctx, ClientAntigravity)
	if err != nil || windows[0].AccountEvidence != 1 || windows[1].AccountEvidence != 1 {
		t.Fatalf("initial evidence = %+v: %v", windows, err)
	}
	capture(begin(), `{"quota":`, WriteCommitted)
	if u := check(0, "", 2); u.Envelope.Failure != ReasonParseFailed || u.Detail != DetailShapeInvalid {
		t.Fatalf("parse failure = %+v", u)
	}
	setRoute(`{"modelProvider":"unproven"}`)
	capture(begin(), accountA, WriteCommitted)
	if u := check(0, "", 2); u.Antigravity.Gate != CaptureBlocked || u.Envelope.ApplicableReason != ReasonRouteUnknown {
		t.Fatalf("temporary route gate = %+v", u)
	}
	closed, err := readAntigravityCaptureState(ctx, core.DB)
	if err != nil {
		t.Fatal(err)
	}
	startedWhileClosed := begin()
	setRoute("{}")
	// The first frame to return was started during the pause. Its account
	// differs from the retained baseline.
	capture(startedWhileClosed, accountB, WriteCommitted)
	if u := check(0, "", 2); u.Antigravity.Gate != CaptureOpen {
		t.Fatalf("gate after rearm = %q", u.Antigravity.Gate)
	}
	reopened, err := readAntigravityCaptureState(ctx, core.DB)
	if err != nil || reopened.baseline != closed.baseline || !reopened.identityAt.Equal(closed.identityAt) {
		t.Fatalf("reopening changed the retained account baseline: %v", err)
	}
	capture(startedWhileClosed, accountB, WriteDropped)
	capture(begin(), accountA, WriteCommitted)
	late := begin()
	if _, err := core.DB.ExecContext(ctx, `INSERT INTO quota_antigravity_samples(slot,sample_id,session_id,status,context_generation,endpoint_token,registered_at,registered_mono)
		VALUES('active','fixture','fixture','pending_start',0,'fixture','fixture',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := core.DB.ExecContext(ctx, `INSERT INTO quota_alert_notices_v2(client,window_key,kind,instance_unix,notified_at)
		VALUES('antigravity','fixture','threshold',1,'fixture')`); err != nil {
		t.Fatal(err)
	}
	capture(begin(), accountB, WriteCommitted)
	check(1, InvalidatedContextChanged, 0)
	var remaining int
	if err := core.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM quota_antigravity_samples) +
		(SELECT count(*) FROM quota_alert_notices_v2 WHERE client='antigravity')`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("old context left %d records: %v", remaining, err)
	}
	capture(late, accountA, WriteDropped)
	capture(begin(), accountB, WriteCommitted)
	check(1, "", 1)

	if err := os.Remove(filepath.Join(root, antigravityIdentityKeyName)); err != nil {
		t.Fatal(err)
	}
	capture(begin(), accountB, WriteCommitted)
	check(2, InvalidatedIdentityKeyReset, 0)
	capture(begin(), accountB, WriteCommitted)
	setRoute(`{"gcp":{"project":"synthetic"}}`)
	capture(begin(), accountB, WriteCommitted)
	check(3, InvalidatedNonSubscription, 0)
}

func TestAntigravityCaptureRequiresPreparedNonblockingDeliveryGuard(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	core, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireQuotaRefreshLock(t.Context(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	before, after := DefaultSettings(), DefaultSettings()
	after.ProbeEnabled, after.ProbeClients, after.AntigravityStatusLineConsent = true, []Client{ClientAntigravity}, true
	if err := SaveManagedSettings(t.Context(), core, lock, before, after, false); err != nil {
		t.Fatal(err)
	}
	attempt := func() error {
		entry := BeginAntigravityStatusLineCapture(home)
		var err error
		// Exercise guard admission with a virtual deadline so database and
		// filesystem latency cannot consume the budget before the lock check.
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			_, err = CaptureAntigravityStatusLine(ctx, root, entry, []byte(`{"quota":{"bucket":{"remaining_fraction":0.2}}}`), func() bool { return true }, nil)
		})
		return err
	}
	g := QuotaDeliveryGuard{client: ClientAntigravity}
	if err := attempt(); !errors.Is(err, ErrQuotaDeliveryUnavailable) {
		t.Fatalf("unprepared capture = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, g.layout().lock)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("capture prepared a guard: %v", err)
	}
	if err := PrepareAntigravityDelivery(t.Context(), core, lock, root); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(filepath.Join(root, g.layout().lock), deliveryOpenFlags, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := attempt(); !errors.Is(err, ErrQuotaDeliveryBusy) {
		t.Fatalf("contended capture = %v", err)
	}
	if windows, err := NewStore(core.DB).Windows(t.Context(), ClientAntigravity); err != nil || len(windows) != 0 {
		t.Fatalf("capture under contention wrote %d windows: %v", len(windows), err)
	}
}

func TestAntigravityStatusLineMergesAcceptedWindowOrder(t *testing.T) {
	ctx := t.Context()
	core, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if _, err := core.DB.ExecContext(ctx, "INSERT INTO quota_envelopes_v2(client) VALUES('antigravity')"); err != nil {
		t.Fatal(err)
	}
	q := NewWritableStore(core)
	first := time.Date(2026, 12, 2, 13, 0, 0, 123, time.UTC)
	second, third, fourth, fifth := first.Add(time.Second), first.Add(2*time.Second), first.Add(3*time.Second), first.Add(4*time.Second)
	type reading struct {
		amount int64
		at     time.Time
	}
	check := func(at time.Time, raw string, wantOutcome WriteOutcome, want ...reading) {
		t.Helper()
		frame, err := parseAntigravityStatusLineV1([]byte(raw), at)
		if err != nil {
			t.Fatal(err)
		}
		out, err := q.quotaWrite(ctx, 200*time.Millisecond, func(ctx context.Context, conn *sql.Conn) (bool, error) {
			state, err := readAntigravityCaptureState(ctx, conn)
			if err != nil {
				return false, err
			}
			return writeAntigravityFrame(ctx, conn, state, at, frame.windows, nil, 1, nil)
		})
		if err != nil || out != wantOutcome {
			t.Fatalf("capture outcome = %q, want %q: %v", out, wantOutcome, err)
		}
		windows, err := q.Windows(ctx, ClientAntigravity)
		if err != nil || len(windows) != len(want) {
			t.Fatalf("got %d windows, want %d: %v", len(windows), len(want), err)
		}
		for i, w := range windows {
			if w.RemainingAmount == nil || *w.RemainingAmount != want[i].amount ||
				!w.ObservedAt.Equal(want[i].at) || w.AccountEvidence != 1 {
				amount := int64(-1)
				if w.RemainingAmount != nil {
					amount = *w.RemainingAmount
				}
				t.Errorf("window %d = amount %d, observed %s, evidence %d, want amount %d, observed %s, evidence 1",
					i, amount, w.ObservedAt, w.AccountEvidence, want[i].amount, want[i].at)
			}
		}
	}
	check(first, `{"quota":{"first":{"remaining_amount":11},"second":{"remaining_amount":22}}}`,
		WriteCommitted, reading{11, first}, reading{22, first})
	check(second, `{"quota":{"second":{"remaining_amount":23}}}`,
		WriteCommitted, reading{11, first}, reading{23, second})
	check(third, `{"quota":{"second":{"remaining_amount":24},"first":{"remaining_amount":12}}}`,
		WriteCommitted, reading{24, third}, reading{12, third})
	check(fifth, `{"quota":{"new":{"remaining_amount":31},"first":{"remaining_amount":13}}}`,
		WriteCommitted, reading{24, third}, reading{31, fifth}, reading{13, fifth})
	// The middle observation is accepted. The two newer stored neighbors
	// hold their positions and exact observation times.
	check(fourth, `{"quota":{"first":{"remaining_amount":91},"second":{"remaining_amount":25},"new":{"remaining_amount":93}}}`,
		WriteCommitted, reading{25, fourth}, reading{31, fifth}, reading{13, fifth})
	check(first, `{"quota":{"new":{"remaining_amount":98},"second":{"remaining_amount":97}}}`,
		WriteDropped, reading{25, fourth}, reading{31, fifth}, reading{13, fifth})
}
