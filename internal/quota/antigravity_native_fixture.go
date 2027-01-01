//go:build quotaacceptance && !pricingacceptance && !agentdeck_release

package quota

import (
	"context"
	"time"
)

// DecodeNativeFixtureAntigravityUsage feeds the synthetic vendor response
// through the official usage parser. That parser never returns an account.
func DecodeNativeFixtureAntigravityUsage(raw []byte, at time.Time) (AntigravityQuotaReading, bool) {
	return decodeAntigravityUsageJSON(raw, at)
}

// CaptureNativeFixtureAntigravity replaces only the fixture wall observation.
// The boot/monotonic entry timestamp and the writer's gate, parsing, key and
// state transaction are the same ones used by a real StatusLine capture.
func CaptureNativeFixtureAntigravity(ctx context.Context, root, home string, at time.Time, frame []byte) (WriteOutcome, error) {
	entry := BeginAntigravityStatusLineCapture(home)
	entry.clock.ObservedAt = at
	return CaptureAntigravityStatusLine(ctx, root, entry, frame, func() bool { return true }, nil)
}

// SaveNativeFixtureSettings uses the fixture wall clock in the same transaction
// that updates the production per-window display interval.
func SaveNativeFixtureSettings(ctx context.Context, st SettingStore, settings Settings, at time.Time) error {
	return saveSettingsWithClock(ctx, st, settings, func() time.Time { return at })
}

// VerifyNativeFixtureRefreshCore compares the database opened by the production
// refresh writer with its still-current physical path.
func VerifyNativeFixtureRefreshCore(core *RefreshCore) error {
	return core.checkCore()
}
