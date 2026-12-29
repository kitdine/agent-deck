package quota

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

// Store persists the latest observation per (client, account_id, window_key)
// plus one prior (C7 — no time series), and the latest per-client envelope,
// on a caller-provided *sql.DB. The schema is owned by
// internal/store/migrations.go (version 27: quota_windows_v2, quota_envelopes_v2),
// like every other production table, so a caller obtains db from
// store.Open's already-migrated *store.Store.DB (QD-R1-F5) rather than from
// this package. Store itself only owns the C5/C7/C8 query and write rules.
type Store struct {
	db   *sql.DB
	core *store.Store
}

// NewStore wraps an already-open, already-migrated database handle.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

// NewWritableStore binds guarded operations to the core's refresh lock.
func NewWritableStore(core *store.Store) *Store {
	return &Store{db: core.DB, core: core}
}

const timeLayout = time.RFC3339Nano

// MinSchemaVersion is the first schema with persisted quota windows and
// envelopes. Read-only callers also support cores predating those tables.
const MinSchemaVersion = 27

// accountDigestDomain namespaces the one-way account digest so it cannot be
// correlated with a hash of the same raw value computed for an unrelated
// purpose elsewhere, and so the digest space differs per client.
const accountDigestDomain = "agent-deck:quota:account:v1"

// accountDigest is C8's isolation key made storage-safe (QD-R3-F2):
// architecture.md states account_id must "never reach a surface, a log, or
// an exported file," but the raw value previously went straight into
// quota_windows_v2/quota_envelopes_v2 in the core database, which internal/backup
// exports verbatim with no per-table filtering. Isolation only ever needs
// equality, never the original value, so Store persists and compares only
// this one-way SHA-256 digest; the raw account ID reaches neither table.
// The empty string passes through unchanged — it is the sentinel for "no
// account," not a real account to digest, and must keep comparing equal to
// itself across every call site (Claude's forced-empty AccountID, and
// currentAccount's "not found" case).
func accountDigest(client Client, accountID string) string {
	if accountID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(accountDigestDomain + ":" + string(client) + ":" + accountID))
	return hex.EncodeToString(sum[:])
}

// Record persists a new Observation, applying:
//   - C5 source precedence at the persistence boundary (QD-R1-F1): an
//     observation older than what is already stored for this key, or an
//     equal-age observation losing Accept's tiebreak, is rejected outright
//     and never reaches ApplyObservation — arrival order cannot override C5.
//   - C7's latest-plus-one-prior retention.
//   - C8's account-isolation discard via discardOnAccountChange, run before
//     every Codex write regardless of whether it lands on quota_windows_v2 or
//     quota_envelopes_v2 (QD-R2-F1) — see that function's doc.
//   - C8's Claude account scoping: Claude carries no account identifier, so
//     obs.AccountID is forced empty for Claude regardless of what the caller
//     passed (QD-R1-F6).
//   - C8's export boundary: only accountDigest(obs.AccountID) ever reaches
//     quota_windows_v2; the raw account ID is not persisted (QD-R3-F2).
//
// accepted reports whether next replaced the stored state at all. resetObserved
// and observedResetAt report this call's own C6 reset derivation, per
// ApplyObservation, valid only when accepted. storedObservedResetAt is the
// sticky value now on record for this key regardless of acceptance.
func (s *Store) Record(ctx context.Context, obs Observation) (accepted, resetObserved bool, storedObservedResetAt time.Time, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, false, time.Time{}, err
	}
	defer tx.Rollback()
	if allowed, err := legacyQuotaWriteAllowed(ctx, tx, obs.Client); !allowed || err != nil {
		return false, false, time.Time{}, err
	}
	accepted, resetObserved, storedObservedResetAt, err = writeQuotaWindow(ctx, tx, obs, 0, 0)
	if !accepted || err != nil {
		return accepted, resetObserved, storedObservedResetAt, err
	}
	if obs.Client == ClientCodex {
		if _, err := invalidateSamplesForAccount(ctx, tx, obs.Client, accountDigest(obs.Client, obs.AccountID)); err != nil {
			return false, false, time.Time{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, false, time.Time{}, err
	}
	return accepted, resetObserved, storedObservedResetAt, nil
}

func writeQuotaWindow(ctx context.Context, tx quotaSQL, obs Observation, generation Generation, seq CycleSeq) (bool, bool, time.Time, error) {
	return writeQuotaWindowWithEvidence(ctx, tx, obs, generation, seq, nil)
}

func writeQuotaWindowWithEvidence(ctx context.Context, tx quotaSQL, obs Observation, generation Generation, seq CycleSeq, evidence *windowEvidence) (bool, bool, time.Time, error) {
	if obs.Client == ClientClaude {
		obs.AccountID = ""
	}
	if obs.Source == SourceClaudeLocalCache && obs.Client == ClientClaude {
		v, err := readQuotaSchemaVersion(ctx, tx)
		if err != nil {
			return false, false, time.Time{}, err
		}
		if v >= store.QuotaRetentionSchemaVersion {
			var ref string
			err = tx.QueryRowContext(ctx, "SELECT baseline_key_id||':'||baseline_correlation FROM quota_identities WHERE client='claude'").Scan(&ref)
			if err != nil && err != sql.ErrNoRows {
				return false, false, time.Time{}, err
			}
			if rejected, err := rejectedClaudeCache(ctx, tx, ref, obs.ObservedAt); err != nil || rejected {
				return false, false, time.Time{}, err
			}
		}
	}
	digest := accountDigest(obs.Client, obs.AccountID)
	if err := discardOnAccountChange(ctx, tx, obs.Client, digest); err != nil {
		return false, false, time.Time{}, err
	}

	existing, sticky, err := queryStored(ctx, tx, obs.Client, digest, obs.WindowKey)
	if err != nil {
		return false, false, time.Time{}, err
	}

	if existing != nil && !Accept(existing.Latest, obs) {
		return false, false, sticky, nil
	}

	newSticky := sticky
	var reset bool
	var priorUsedPercent sql.NullFloat64
	var priorObservedAt sql.NullString
	known := obs.hasKnownPercent()
	// An unknown reading or a disabled window cannot supply a comparison.
	// Leave the existing history in place when this write has no eligible prior.
	if existing != nil && existing.Latest.hasKnownPercent() && !existing.Latest.Disabled && known && !obs.Disabled {
		updated, observedResetAt, observed := ApplyObservation(existing, obs)
		if observed {
			reset, newSticky = true, observedResetAt
		}
		if updated.Prior != nil {
			priorUsedPercent = sql.NullFloat64{Float64: updated.Prior.UsedPercent, Valid: true}
			priorObservedAt = sql.NullString{String: updated.Prior.ObservedAt.Format(timeLayout), Valid: true}
		}
	}

	usedPercent := obs.UsedPercent
	if !known {
		usedPercent = 0
	}

	encoded, err := encodeWindowEvidence(ctx, tx, obs, generation, seq, evidence)
	if err != nil {
		return false, false, time.Time{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO quota_windows_v2(
			client, account_id, window_key, source, observed_at, vendor_order,
			window_minutes, window_minutes_reason, label, used_percent, resets_at,
			observed_reset_at, prior_used_percent, prior_observed_at, context_generation, cycle_seq, account_evidence,
			used_percent_known, remaining_amount, pool_key, precision_pp, disabled
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(client, account_id, window_key) DO UPDATE SET
			source=excluded.source, observed_at=excluded.observed_at, vendor_order=excluded.vendor_order,
			window_minutes=excluded.window_minutes, window_minutes_reason=excluded.window_minutes_reason,
			label=excluded.label, used_percent=excluded.used_percent, resets_at=excluded.resets_at,
			observed_reset_at=excluded.observed_reset_at,
			prior_used_percent=COALESCE(excluded.prior_used_percent, quota_windows_v2.prior_used_percent),
			prior_observed_at=COALESCE(excluded.prior_observed_at, quota_windows_v2.prior_observed_at),
			context_generation=excluded.context_generation, cycle_seq=excluded.cycle_seq,
			account_evidence=excluded.account_evidence, used_percent_known=excluded.used_percent_known,
			remaining_amount=excluded.remaining_amount, pool_key=excluded.pool_key, precision_pp=excluded.precision_pp,
			disabled=excluded.disabled`,
		string(obs.Client), digest, obs.WindowKey, string(obs.Source), obs.ObservedAt.Format(timeLayout), obs.VendorOrder,
		obs.WindowMinutes, string(obs.WindowMinutesReason), obs.Label, usedPercent, formatOptionalQuotaTime(obs.ResetsAt),
		formatOptionalQuotaTime(newSticky), priorUsedPercent, priorObservedAt, generation, seq, obs.AccountEvidence,
		boolToInt(known), obs.RemainingAmount, obs.PoolKey, obs.PrecisionPP, boolToInt(obs.Disabled),
	); err != nil {
		return false, false, time.Time{}, err
	}

	if err := persistWindowEvidence(ctx, tx, obs, digest, encoded); err != nil {
		return false, false, time.Time{}, err
	}
	return true, reset, newSticky, nil
}

// discardOnAccountChange implements C8's account-isolation discard: when a
// Codex write's AccountID differs from the account currently on record for
// that client, every existing Codex window and the Codex envelope are
// discarded together, rather than merged. It is a no-op for Claude, which
// carries no account identifier and is never isolated by one.
//
// QD-R2-F1: this must run before *every* Codex write, whether it lands on
// quota_windows_v2 (Record) or quota_envelopes_v2 (PutEnvelope) — not only before a
// window write. Triggering it from Record alone left two gaps: an envelope
// written before that cycle's window write got deleted by the window write's
// own discard immediately afterward, and an account whose probe legitimately
// produced no window (C2 — a well-formed response missing rateLimits is
// not_reported, not a failure) never triggered discard at all, leaving the
// previous account's windows attached under the new account's envelope.
// Running the same check from both entry points closes both gaps regardless
// of call order within one probe cycle.
func discardOnAccountChange(ctx context.Context, tx quotaSQL, client Client, accountID string) error {
	if client != ClientCodex {
		return nil
	}
	existing, found, err := currentAccount(ctx, tx, client)
	if err != nil {
		return err
	}
	if !found || existing == accountID {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM quota_windows_v2 WHERE client = ?`, string(client)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM quota_alert_notices_v2 WHERE client = ?`, string(client)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM quota_envelopes_v2 WHERE client = ?`, string(client)); err != nil {
		return err
	}
	return clearCodexAssociation(ctx, tx)
}

func clearCodexAssociation(ctx context.Context, tx quotaSQL) error {
	_, err := tx.ExecContext(ctx, "UPDATE quota_identities SET association='', association_cycle_seq=0 WHERE client='codex' AND association_cycle_seq<>0")
	return err
}

// currentAccount resolves the account digest already on record for a client
// (accountDigest's output, never a raw account ID), checking quota_envelopes_v2
// first and falling back to quota_windows_v2 so either write path sees a
// consistent answer regardless of which table currently holds data for the
// client.
//
// QD-R3-F1: an envelope row whose observed_at is still empty carries no
// authoritative account. PutEnvelopeFailure creates exactly such a row when
// no envelope exists yet — it writes only failure/failure_at, leaving
// account_id at the schema default "" — and that row must not be read as
// "the account is now unknown/empty" when quota_windows_v2 already has a real
// account on record: doing so made the next successful observation for that
// same account look like a change, discarding its own still-good windows.
func currentAccount(ctx context.Context, tx quotaSQL, client Client) (accountID string, found bool, err error) {
	row := tx.QueryRowContext(ctx, `SELECT account_id, observed_at FROM quota_envelopes_v2 WHERE client = ?`, string(client))
	var observedAtText string
	switch scanErr := row.Scan(&accountID, &observedAtText); {
	case scanErr == nil:
		if observedAtText != "" {
			return accountID, true, nil
		}
		// Failure-only row; fall through to quota_windows_v2 below.
	case scanErr != sql.ErrNoRows:
		return "", false, scanErr
	}
	row = tx.QueryRowContext(ctx, `SELECT account_id FROM quota_windows_v2 WHERE client = ? LIMIT 1`, string(client))
	switch scanErr := row.Scan(&accountID); {
	case scanErr == nil:
		return accountID, true, nil
	case scanErr == sql.ErrNoRows:
		return "", false, nil
	default:
		return "", false, scanErr
	}
}

func quotaWindowReadShape(schema int) (table, columns string) {
	table = "quota_windows"
	evidence, fields := "0", "1, NULL, NULL, NULL, 0"
	if schema >= identitySchemaVersion {
		table = "quota_windows_v2"
	}
	if schema >= store.ClaudeLocalQuotaSchemaVersion {
		evidence = "account_evidence"
	}
	if schema >= store.AntigravitySchemaVersion {
		fields = "used_percent_known, remaining_amount, pool_key, precision_pp, disabled"
	}
	return table, evidence + ", " + fields
}

func parseOptionalQuotaTime(text string) (time.Time, error) {
	if text == "" {
		return time.Time{}, nil
	}
	return time.Parse(timeLayout, text)
}

func formatOptionalQuotaTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.Format(timeLayout)
}

// queryStored reads the current Stored.Latest and the sticky observed_reset_at
// for one key in a single query, propagating a corrupt or unparseable
// observed_reset_at as an error rather than silently treating it as absent
// (QD-R1-F8). accountID here is an accountDigest output, and the returned
// Observation.AccountID carries that same digest, not a raw value (QD-R3-F2).
func queryStored(ctx context.Context, tx quotaSQL, client Client, accountID, windowKey string) (stored *Stored, sticky time.Time, err error) {
	schema, err := readQuotaSchemaVersion(ctx, tx)
	if err != nil || schema < MinSchemaVersion {
		return nil, time.Time{}, err
	}
	table, columns := quotaWindowReadShape(schema)
	row := tx.QueryRowContext(ctx, `SELECT source, observed_at, vendor_order, window_minutes, window_minutes_reason,
			label, used_percent, resets_at, observed_reset_at, `+columns+`
		FROM `+table+` WHERE client = ? AND account_id = ? AND window_key = ?`,
		string(client), accountID, windowKey)

	obs := Observation{Client: client, AccountID: accountID, WindowKey: windowKey}
	var source, observedAtText, minutesReason, label, resetsAtText, observedResetAtText string
	switch scanErr := row.Scan(&source, &observedAtText, &obs.VendorOrder, &obs.WindowMinutes, &minutesReason,
		&label, &obs.UsedPercent, &resetsAtText, &observedResetAtText, &obs.AccountEvidence,
		&obs.UsedPercentKnown, &obs.RemainingAmount, &obs.PoolKey, &obs.PrecisionPP, &obs.Disabled); {
	case scanErr == sql.ErrNoRows:
		return nil, time.Time{}, nil
	case scanErr != nil:
		return nil, time.Time{}, scanErr
	}

	obs.Source, obs.WindowMinutesReason, obs.Label = Source(source), Reason(minutesReason), label
	if obs.ObservedAt, err = time.Parse(timeLayout, observedAtText); err != nil {
		return nil, time.Time{}, err
	}
	if obs.ResetsAt, err = parseOptionalQuotaTime(resetsAtText); err != nil {
		return nil, time.Time{}, err
	}
	if sticky, err = parseOptionalQuotaTime(observedResetAtText); err != nil {
		return nil, time.Time{}, err
	}

	return &Stored{Latest: obs}, sticky, nil
}

// Windows returns every currently stored window for a client, as domain
// Window values ready for envelope assembly, ordered by VendorOrder (C11 —
// QD-R1-F3) rather than by key.
func (s *Store) Windows(ctx context.Context, client Client) ([]Window, error) {
	return readQuota(s.db, ctx, func(r *SnapshotReader) ([]Window, error) {
		return r.Windows(ctx, client)
	})
}

func (r *SnapshotReader) Windows(ctx context.Context, client Client) ([]Window, error) {
	if r.version.Schema < MinSchemaVersion {
		return nil, nil
	}
	table, columns := quotaWindowReadShape(r.version.Schema)
	generationFilter := ""
	if client == ClientAntigravity && r.version.Schema >= store.AntigravitySchemaVersion {
		generationFilter = " AND context_generation=COALESCE((SELECT context_generation FROM quota_envelopes_v2 WHERE client='antigravity'),0)"
	}
	rows, err := r.tx.QueryContext(ctx, `SELECT window_key, source, observed_at, vendor_order, window_minutes,
			window_minutes_reason, label, used_percent, resets_at, observed_reset_at, `+columns+`
		FROM `+table+` WHERE client = ?`+generationFilter+` ORDER BY vendor_order, window_key`, string(client))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Window
	for rows.Next() {
		var w Window
		var source, observedAtText, minutesReason, resetsAtText, observedResetAtText string
		if err := rows.Scan(&w.WindowKey, &source, &observedAtText, &w.VendorOrder, &w.WindowMinutes, &minutesReason,
			&w.Label, &w.UsedPercent, &resetsAtText, &observedResetAtText, &w.AccountEvidence,
			&w.UsedPercentKnown, &w.RemainingAmount, &w.PoolKey, &w.PrecisionPP, &w.Disabled); err != nil {
			return nil, err
		}
		w.Source = Source(source)
		w.WindowMinutesReason = Reason(minutesReason)
		if w.ObservedAt, err = time.Parse(timeLayout, observedAtText); err != nil {
			return nil, err
		}
		if w.ResetsAt, err = parseOptionalQuotaTime(resetsAtText); err != nil {
			return nil, err
		}
		if observedResetAtText != "" {
			if w.ObservedResetAt, err = time.Parse(timeLayout, observedResetAtText); err != nil {
				return nil, err
			}
			w.HasObservedResetAt = true
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// PruneWindows removes every stored window for (client, accountID) whose
// window_key is not in keep. A successful probe's Record loop only upserts
// the windows a response actually returned; without this, a bucket the
// vendor stops reporting for an otherwise-unchanged account (including the
// documented explicit-empty-map case) would linger under its last observed
// values forever, contradicting C7's "no time series" — a window that no
// longer exists upstream must not still exist here. accountID is the raw
// value; only its digest reaches the query, matching every other Store
// write (QD-R3-F2). Claude's forced-empty AccountID digests to the same ""
// sentinel Record uses, so this is safe to call unconditionally per client.
func (s *Store) PruneWindows(ctx context.Context, client Client, accountID string, keep []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if allowed, err := legacyQuotaWriteAllowed(ctx, tx, client); !allowed || err != nil {
		return err
	}
	if client == ClientClaude {
		if err := retainPrunedResets(ctx, tx, func(key string) bool { return !slices.Contains(keep, key) }); err != nil {
			return err
		}
	}
	if err := pruneWindows(ctx, tx, client, accountID, keep); err != nil {
		return err
	}
	return tx.Commit()
}

func pruneWindows(ctx context.Context, tx quotaSQL, client Client, accountID string, keep []string) error {
	digest := accountDigest(client, accountID)
	if len(keep) == 0 {
		_, err := tx.ExecContext(ctx, `DELETE FROM quota_windows_v2 WHERE client = ? AND account_id = ?`,
			string(client), digest)
		return err
	}
	args := make([]any, 0, len(keep)+2)
	args = append(args, string(client), digest)
	for _, key := range keep {
		args = append(args, key)
	}
	query := `DELETE FROM quota_windows_v2 WHERE client = ? AND account_id = ? AND window_key NOT IN (` +
		strings.TrimSuffix(strings.Repeat("?,", len(keep)), ",") + `)`
	_, err := tx.ExecContext(ctx, query, args...)
	return err
}

// Only a successful model listing can remove omitted Claude model windows.
// Compare parsed times: RFC3339Nano text can have both offsets and varying precision.
func pruneClaudeModelWindows(ctx context.Context, q quotaSQL, observedAt time.Time, keys []string) error {
	keep := make(map[string]bool, len(keys))
	for _, key := range keys {
		keep[key] = true
	}
	rows, err := q.QueryContext(ctx, `SELECT window_key, observed_at FROM quota_windows_v2
		WHERE client='claude' AND account_id='' AND window_key GLOB ?`, claudeModelPrefix+"?*")
	if err != nil {
		return err
	}
	defer rows.Close()
	var remove []string
	for rows.Next() {
		var key, at string
		if err := rows.Scan(&key, &at); err != nil {
			return err
		}
		if keep[key] {
			continue
		}
		storedAt, err := time.Parse(timeLayout, at)
		if err != nil {
			return err
		}
		if !storedAt.After(observedAt) {
			remove = append(remove, key)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(remove) != 0 {
		if err := retainPrunedResets(ctx, q, func(key string) bool { return slices.Contains(remove, key) }); err != nil {
			return err
		}
	}
	for _, key := range remove {
		if _, err := q.ExecContext(ctx, `DELETE FROM quota_windows_v2
			WHERE client='claude' AND account_id='' AND window_key=?`, key); err != nil {
			return err
		}
	}
	return nil
}

// PutEnvelope persists the client-level half of Envelope that Window rows do
// not carry (C7 — "the latest per-client envelope"; QD-R1-F4), for a
// successful probe. It fully replaces the stored record — including clearing
// any previously recorded Failure, since a successful call proves the probe
// just succeeded — and applies C8's account-isolation discard first
// (discardOnAccountChange), so an out-of-order or window-less write for a
// new Codex account cannot leave a mix of two accounts' data on record
// (QD-R2-F1). rec.AccountID is forced empty for Claude, as Record does for
// Observation.
//
// For a failed probe, use PutEnvelopeFailure instead: a full PutEnvelope call
// carrying only Failure would zero every other field, erasing the last
// known-good state a temporary failure must leave alone (QD-R2-F2).
//
// Only accountDigest(rec.AccountID) ever reaches quota_envelopes_v2; the raw
// account ID is not persisted (QD-R3-F2).
func (s *Store) PutEnvelope(ctx context.Context, rec EnvelopeRecord) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if allowed, err := legacyQuotaWriteAllowed(ctx, tx, rec.Client); !allowed || err != nil {
		return err
	}
	if rec.Client == ClientCodex {
		if _, err := invalidateSamplesForAccount(ctx, tx, rec.Client, accountDigest(rec.Client, rec.AccountID)); err != nil {
			return err
		}
	}
	if err := putEnvelope(ctx, tx, rec, false, 0, 0); err != nil {
		return err
	}
	return tx.Commit()
}

func putEnvelope(ctx context.Context, tx quotaSQL, rec EnvelopeRecord, unsafePlan bool, generation Generation, seq CycleSeq) error {
	if rec.Client == ClientClaude {
		rec.AccountID = ""
	}
	unsafePlan = rec.Client == ClientCodex && (unsafePlan || rec.Plan != "" && !safePlanToken(rec.Plan))
	if unsafePlan {
		rec.Plan, rec.PlanReason = "", ReasonNotReported
	}
	digest := accountDigest(rec.Client, rec.AccountID)
	creditsJSON, err := json.Marshal(rec.ResetAllowance.Credits)
	if err != nil {
		return err
	}
	if err := discardOnAccountChange(ctx, tx, rec.Client, digest); err != nil {
		return err
	}

	failureAtText := ""
	if !rec.FailureAt.IsZero() {
		failureAtText = rec.FailureAt.Format(timeLayout)
	}
	backoffUntilText := ""
	if !rec.BackoffUntil.IsZero() {
		backoffUntilText = rec.BackoffUntil.Format(timeLayout)
	}
	failureObservedAtText := ""
	if !rec.FailureObservedAt.IsZero() {
		failureObservedAtText = rec.FailureObservedAt.Format(timeLayout)
	}

	if _, err := tx.ExecContext(ctx, `INSERT INTO quota_envelopes_v2(
			client, account_id, applicable, applicable_reason, source, observed_at,
			plan, plan_reason, reset_allowance_reason,
			reset_total, reset_total_reason, reset_remaining, reset_has_remaining, reset_credits_json,
			billing_balance, billing_has_balance, failure, failure_at, backoff_until, failure_observed_at, plan_unsafe, context_generation, cycle_seq,
			credits_observed_at, credits_account_evidence
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(client) DO UPDATE SET
			account_id=excluded.account_id,
			applicable=excluded.applicable, applicable_reason=excluded.applicable_reason,
			source=excluded.source, observed_at=excluded.observed_at,
			plan=excluded.plan, plan_reason=excluded.plan_reason, reset_allowance_reason=excluded.reset_allowance_reason,
			reset_total=excluded.reset_total, reset_total_reason=excluded.reset_total_reason,
			reset_remaining=excluded.reset_remaining, reset_has_remaining=excluded.reset_has_remaining,
			reset_credits_json=excluded.reset_credits_json,
			billing_balance=excluded.billing_balance, billing_has_balance=excluded.billing_has_balance,
			failure=excluded.failure, failure_at=excluded.failure_at, backoff_until=excluded.backoff_until,
			failure_observed_at=excluded.failure_observed_at, plan_unsafe=excluded.plan_unsafe,
			credits_observed_at=excluded.credits_observed_at, credits_account_evidence=excluded.credits_account_evidence,
            context_generation=excluded.context_generation, cycle_seq=excluded.cycle_seq, failure_detail=''`,
		string(rec.Client), digest, boolToInt(rec.Applicable), string(rec.ApplicableReason), string(rec.Source), rec.ObservedAt.Format(timeLayout),
		rec.Plan, string(rec.PlanReason), string(rec.ResetAllowanceReason),
		rec.ResetAllowance.Total, string(rec.ResetAllowance.TotalReason), rec.ResetAllowance.Remaining, boolToInt(rec.ResetAllowance.HasRemaining), string(creditsJSON),
		rec.Billing.Balance, boolToInt(rec.Billing.HasBalance), string(rec.Failure), failureAtText, backoffUntilText, failureObservedAtText, boolToInt(unsafePlan), generation, seq,
		formatOptionalQuotaTime(rec.CreditsObservedAt), rec.CreditsAccountEvidence,
	); err != nil {
		return err
	}

	if rec.Client == ClientCodex {
		return clearCodexAssociation(ctx, tx)
	}
	return nil
}

// PutEnvelopeFailure records that a probe attempt for client failed, without
// disturbing any field a prior success wrote (QD-R2-F2): only failure,
// failureAt, backoffUntil, and failureObservedAt change. A client's very
// first probe attempt failing has nothing to preserve, so the row is created
// with every other column at its schema default in that case. It does not
// run the account-isolation discard: a failed attempt provides no new
// account evidence to isolate against.
//
// backoffUntil is the caller's (the scheduler's) already-computed C9 backoff
// state — the earliest instant a background probe may run again — not
// derived here, so this function stays a plain, unconditional write like
// PutEnvelope.
//
// A zero failureAt is stored as empty, exactly like a zero backoffUntil and
// like PutEnvelope's own handling of both (GS-R4-F1). The scheduler passes a
// zero failureAt for a manual failure with no prior background failure to
// inherit from; formatting it would persist 0001-01-01 as if it were a real
// failure instant.
//
// failureObservedAt is always the real instant of this attempt, for both a
// manual and a background failure alike (WC-R2-F1): unlike failureAt, it
// carries no backoff-chain meaning, so a manual failure need not leave it
// untouched the way it must leave failureAt and backoffUntil untouched.
func (s *Store) PutEnvelopeFailure(ctx context.Context, client Client, failure Reason, failureAt, backoffUntil, failureObservedAt time.Time) error {
	return s.putEnvelopeFailure(ctx, client, failure, failureAt, backoffUntil, failureObservedAt, false)
}

func (s *Store) putEnvelopeFailure(ctx context.Context, client Client, failure Reason, failureAt, backoffUntil, failureObservedAt time.Time, authenticationFailed bool) error {
	failureAtText := ""
	if !failureAt.IsZero() {
		failureAtText = failureAt.Format(timeLayout)
	}
	backoffUntilText := ""
	if !backoffUntil.IsZero() {
		backoffUntilText = backoffUntil.Format(timeLayout)
	}
	failureObservedAtText := ""
	if !failureObservedAt.IsZero() {
		failureObservedAtText = failureObservedAt.Format(timeLayout)
	}
	const query = `INSERT INTO quota_envelopes_v2(client, failure, failure_at, backoff_until, failure_observed_at)
		SELECT ?,?,?,?,? WHERE ? <> 'claude' OR NOT EXISTS (SELECT 1 FROM quota_envelopes_v2 WHERE client='claude' AND (context_generation<>0 OR cycle_seq<>0))
		ON CONFLICT(client) DO UPDATE SET failure=excluded.failure, failure_at=excluded.failure_at, backoff_until=excluded.backoff_until, failure_observed_at=excluded.failure_observed_at`
	args := []any{string(client), string(failure), failureAtText, backoffUntilText, failureObservedAtText, string(client)}
	if !authenticationFailed {
		_, err := s.db.ExecContext(ctx, query, args...)
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if allowed, err := legacyQuotaWriteAllowed(ctx, tx, client); !allowed || err != nil {
		return err
	}
	if err := invalidateSamplesIfInstalled(ctx, tx, client); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return err
	}
	return tx.Commit()
}

// Envelope reads the persisted client-level envelope. ok is false when
// nothing has ever been recorded for this client. The returned AccountID is
// accountDigest's output, not the raw account ID (QD-R3-F2) — Store never
// persists or returns the original value.
func (s *Store) Envelope(ctx context.Context, client Client) (rec EnvelopeRecord, ok bool, err error) {
	read, err := readQuota(s.db, ctx, func(r *SnapshotReader) (UsageRecord, error) {
		usage, _, err := r.Usage(ctx, client)
		return usage, err
	})
	return read.Envelope, read.present, err
}

func (r *SnapshotReader) Usage(ctx context.Context, client Client) (usage UsageRecord, present bool, err error) {
	if r.version.Schema < MinSchemaVersion {
		return usage, false, nil
	}
	table := "quota_envelopes"
	backoff, failureOrder := "''", "''"
	extras := "0,0,0,'','','open_initial',-1,'',0,''"
	schedule := "'',0,0"
	credits := "'',0"
	if r.version.Schema >= 28 {
		backoff = "backoff_until"
	}
	if r.version.Schema >= 30 {
		failureOrder = "failure_observed_at"
	}
	if r.version.Schema >= identitySchemaVersion {
		table = "quota_envelopes_v2"
		extras = "plan_unsafe,cycle_seq,context_generation,invalidated_at,invalidated_reason,capture_gate,confirmed_generation,capture_open_boot,capture_open_mono,failure_detail"
	}
	if r.version.Schema >= store.ClaudeLocalQuotaSchemaVersion {
		schedule = "usage_attempted_at,usage_unchanged_runs,usage_interval_seconds"
	}
	if r.version.Schema >= store.AntigravitySchemaVersion {
		credits = "credits_observed_at,credits_account_evidence"
	}
	row := r.tx.QueryRowContext(ctx, `SELECT account_id, applicable, applicable_reason, source, observed_at,
            plan, plan_reason, reset_allowance_reason,
            reset_total, reset_total_reason, reset_remaining, reset_has_remaining, reset_credits_json,
            billing_balance, billing_has_balance, failure, failure_at,`+backoff+`,`+failureOrder+`,`+extras+`,`+schedule+`,`+credits+
		` FROM `+table+` WHERE client = ?`, string(client))
	var rec EnvelopeRecord
	var planUnsafe bool
	var invalidatedAt string
	var usageAttemptedAt, creditsObservedAt string

	rec.Client = client
	var applicableInt, hasRemainingInt, hasBalanceInt int
	var applicableReason, source, observedAtText, planReason, resetAllowanceReason, totalReason, failure, failureAtText, backoffUntilText, failureObservedAtText, creditsJSON string
	switch scanErr := row.Scan(&rec.AccountID, &applicableInt, &applicableReason, &source, &observedAtText,
		&rec.Plan, &planReason, &resetAllowanceReason,
		&rec.ResetAllowance.Total, &totalReason, &rec.ResetAllowance.Remaining, &hasRemainingInt, &creditsJSON,
		&rec.Billing.Balance, &hasBalanceInt, &failure, &failureAtText, &backoffUntilText, &failureObservedAtText, &planUnsafe, &usage.Seq, &usage.Claude.Generation,
		&invalidatedAt, &usage.Claude.Invalidation, &usage.Claude.Gate, &usage.Claude.ConfirmedGeneration,
		&usage.Claude.OpenedAt.Boot, &usage.Claude.OpenedAt.Mono, &usage.Detail,
		&usageAttemptedAt, &usage.claudeSchedule.UnchangedRuns, &usage.claudeSchedule.IntervalSeconds,
		&creditsObservedAt, &rec.CreditsAccountEvidence); {
	case scanErr == sql.ErrNoRows:
		return UsageRecord{}, false, nil
	case scanErr != nil:
		return UsageRecord{}, false, scanErr
	}
	if usageAttemptedAt != "" {
		if usage.claudeSchedule.AttemptedAt, err = time.Parse(timeLayout, usageAttemptedAt); err != nil {
			return UsageRecord{}, false, err
		}
	}
	if rec.CreditsObservedAt, err = parseOptionalQuotaTime(creditsObservedAt); err != nil {
		return UsageRecord{}, false, err
	}

	rec.Applicable = applicableInt != 0
	rec.ApplicableReason = Reason(applicableReason)
	rec.Source = Source(source)
	if observedAtText != "" {
		// Empty when the client has only ever had a PutEnvelopeFailure write
		// (no successful observation yet): ObservedAt correctly stays zero.
		if rec.ObservedAt, err = time.Parse(timeLayout, observedAtText); err != nil {
			return UsageRecord{}, false, err
		}
	}
	rec.PlanReason = Reason(planReason)
	rec.ResetAllowanceReason = Reason(resetAllowanceReason)
	rec.ResetAllowance.TotalReason = Reason(totalReason)
	rec.ResetAllowance.HasRemaining = hasRemainingInt != 0
	rec.Billing.HasBalance = hasBalanceInt != 0
	rec.Failure = Reason(failure)
	if failureAtText != "" {
		if rec.FailureAt, err = time.Parse(timeLayout, failureAtText); err != nil {
			return UsageRecord{}, false, err
		}
	}
	if backoffUntilText != "" {
		if rec.BackoffUntil, err = time.Parse(timeLayout, backoffUntilText); err != nil {
			return UsageRecord{}, false, err
		}
	}
	if failureObservedAtText != "" {
		if rec.FailureObservedAt, err = time.Parse(timeLayout, failureObservedAtText); err != nil {
			return UsageRecord{}, false, err
		}
	}
	if err := json.Unmarshal([]byte(creditsJSON), &rec.ResetAllowance.Credits); err != nil {
		return UsageRecord{}, false, err
	}

	if invalidatedAt != "" {
		if usage.Claude.InvalidatedAt, err = time.Parse(timeLayout, invalidatedAt); err != nil {
			return UsageRecord{}, false, err
		}
	}
	if client == ClientAntigravity {
		usage.Antigravity, usage.Claude = usage.Claude, ClaudeContext{}
	}
	if client == ClientCodex && rec.Plan != "" && !safePlanToken(rec.Plan) {
		rec.Plan, rec.PlanReason, planUnsafe = "", ReasonNotReported, true
	}
	usage.FailureOrderKnown = !rec.FailureObservedAt.IsZero()
	usage.Plan = PlanSources{planType: planField{value: rec.Plan, rejected: planUnsafe}}
	usage.Envelope, usage.present = rec, true
	return usage, true, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
