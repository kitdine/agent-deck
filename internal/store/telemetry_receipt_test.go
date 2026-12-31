package store

import "testing"

// Releasing a held transcript changes the published usage even when the
// review pays no observation. The previous batch must not cover that change.
func TestCodexRecountReleaseOnlyLeavesReceipt(t *testing.T) {
	w, thread, other := newCodexBatchReleaseFixture(t, 1)
	key := codexResponseKeyPrefix + telemetryResponseDigest("batch-held-000") + ":execution:" + other
	w.want(`SELECT count(*) FROM usage_events WHERE event_key=? AND input_tokens=0`, 1, key)
	const previous = "previous-batch"
	if err := w.db.SetSetting(t.Context(), receiverReceipt, previous); err != nil {
		t.Fatal(err)
	}

	var result TelemetrySettleResult
	view := codexSourceView{receiver: true}
	if err := w.db.recountCodexThread(t.Context(), thread, w.now, recountSettleAfter, &view, &result); err != nil {
		t.Fatal(err)
	}
	if result != (TelemetrySettleResult{Changed: true}) {
		t.Fatalf("expected a release without a payment, got %+v", result)
	}
	w.want(`SELECT count(*) FROM usage_events WHERE event_key=? AND input_tokens=7000000 AND cached_input_tokens=7 AND output_tokens=10`, 1, key)
	w.want(`SELECT count(*) FROM telemetry_contributions WHERE observation_key='batch-cover-000'`, 0)
	w.want(`SELECT count(*) FROM telemetry_contributions WHERE observation_key='batch-original-000'`, 1)
	marker, found, err := w.db.Setting(t.Context(), receiverReceipt)
	if err != nil {
		t.Fatal(err)
	}
	if !found || marker == "" || marker == previous {
		t.Error("release-only review did not replace the receiver receipt")
	}
}
