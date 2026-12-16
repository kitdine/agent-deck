//go:build agentdeck_acceptance

package usage

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

const (
	reconcileFormat = "agentdeck-pricing-reconcile/1"
	reconcileEnv    = "AGENTDECK_RECONCILE_"
)

const (
	rcKey = iota
	rcClient
	rcEventAt
	rcRawModel
	rcActivity
	rcActualModel
	rcExplicitChannel
	rcChatGPTMarker
	rcRouteProvider
	rcRouteQuality
	rcRouteReason
	rcRouteThirdParty
	rcPricedModel
	rcStatus
	rcCurrency
	rcAmount
	rcKnownAmount
	rcBillingChannel
	rcPlanStatus
	rcPlanActivity
	rcQuotaEligibility
	rcQuotaReason
	rcPolicyID
	rcFreePolicyHit
	rcReasons
	rcResolutionState
	rcResolutionEvidence
	rcResolvedModel
	rcRateMissing
	rcUnprovenDetail
	rcProvenEndpoint
	rcProvenChannel
	rcColumnCount
)

var reconcileColumns = [rcColumnCount]string{
	rcKey: "key", rcClient: "client", rcEventAt: "event_at", rcRawModel: "raw_model", rcActivity: "activity",
	rcActualModel: "actual_model", rcExplicitChannel: "explicit_channel", rcChatGPTMarker: "chatgpt_marker",
	rcRouteProvider: "route_provider", rcRouteQuality: "route_quality", rcRouteReason: "route_reason", rcRouteThirdParty: "route_third_party",
	rcPricedModel: "priced_model", rcStatus: "status", rcCurrency: "currency", rcAmount: "amount", rcKnownAmount: "known_amount",
	rcBillingChannel: "billing_channel", rcPlanStatus: "plan_status", rcPlanActivity: "plan_activity", rcQuotaEligibility: "quota_eligibility",
	rcQuotaReason: "quota_reason", rcPolicyID: "policy_id", rcFreePolicyHit: "free_policy_hit", rcReasons: "reasons",
	rcResolutionState: "resolution_state", rcResolutionEvidence: "resolution_evidence", rcResolvedModel: "resolved_model",
	rcRateMissing: "rate_missing", rcUnprovenDetail: "unproven_detail", rcProvenEndpoint: "proven_endpoint", rcProvenChannel: "proven_channel",
}

type reconcileRow [rcColumnCount]string

func (row reconcileRow) location() string {
	return fmt.Sprintf("key=%s client=%q event_at=%s raw_model=%q", row[rcKey], row[rcClient], row[rcEventAt], row[rcRawModel])
}

func reconcileKey(client, eventKey string) (string, error) {
	if client == "" || eventKey == "" || strings.ContainsRune(client, 0) {
		return "", errors.New("empty client or event key, or invalid client")
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(client+"\x00"+eventKey))), nil
}

func reconcileSharedRow(event storedEvent, at time.Time, route eventAttribution, priced InvocationPricing) (reconcileRow, error) {
	key, err := reconcileKey(event.Client, event.Key)
	if err != nil {
		return reconcileRow{}, err
	}
	var evidence RequestPricingEvidence
	if event.Client == "antigravity" {
		evidence = antigravityPricingEvidence(event)
	} else if event.Facts != nil && event.Facts.Pricing != nil {
		evidence = *event.Facts.Pricing
	}
	reasons := slices.Clone(priced.Reasons)
	slices.Sort(reasons)
	amount, plan := priced.APIEquivalent, priced.Subscription
	return reconcileRow{
		rcKey: key, rcClient: event.Client, rcEventAt: at.UTC().Format(time.RFC3339), rcRawModel: event.Model,
		rcActivity: evidence.Activity, rcActualModel: evidence.ActualModel, rcExplicitChannel: evidence.Channel, rcChatGPTMarker: strconv.FormatBool(evidence.ChatGPT),
		rcRouteProvider: route.provider, rcRouteQuality: route.quality, rcRouteReason: route.reason, rcRouteThirdParty: strconv.FormatBool(validThirdPartyRoute(route)),
		rcPricedModel: priced.PricedModel, rcStatus: amount.Status, rcCurrency: amount.Currency,
		rcAmount: reconcileMoney(amount.Amount), rcKnownAmount: reconcileMoney(amount.KnownAmount),
		rcBillingChannel: plan.Channel, rcPlanStatus: plan.Status, rcPlanActivity: plan.Activity,
		rcQuotaEligibility: plan.QuotaEligibility, rcQuotaReason: plan.QuotaReason, rcPolicyID: plan.PolicyID,
		rcFreePolicyHit: strconv.FormatBool(plan.Status == "free_activity"), rcReasons: strings.Join(reasons, ","),
	}, nil
}

func reconcileMoney(value *string) string {
	if value == nil {
		return "null"
	}
	return *value
}

type reconcileHeader struct {
	Adapter         string    `json:"adapter"`
	From            time.Time `json:"from"`
	To              time.Time `json:"to"`
	At              time.Time `json:"calculated_at"`
	KnowledgeCutoff time.Time `json:"knowledge_cutoff"`
	RuleSet         string    `json:"rule_set"`
	Count           int       `json:"rows"`
}

func (h reconcileHeader) validateWindow() error {
	if h.From.IsZero() || !h.From.Before(h.To) || !h.From.Equal(h.From.Truncate(24*time.Hour)) ||
		!h.To.Equal(h.To.Truncate(24*time.Hour)) || h.From.Location() != time.UTC || h.To.Location() != time.UTC {
		return errors.New("window must be increasing UTC midnights")
	}
	if h.At.Before(h.To) {
		return errors.New("calculation time must be at or after the end of the window")
	}
	return nil
}

type reconcileExport struct {
	Header reconcileHeader
	Rows   []reconcileRow
}

func (export reconcileExport) finish() (reconcileExport, error) {
	export.Header.Count = len(export.Rows)
	slices.SortFunc(export.Rows, func(a, b reconcileRow) int { return cmp.Compare(a[rcKey], b[rcKey]) })
	return export, export.validate()
}

func reconcileDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && strings.ToLower(value) == value
}

func (export reconcileExport) validate() error {
	header := export.Header
	if err := header.validateWindow(); err != nil {
		return err
	}
	if (header.Adapter != "baseline" && header.Adapter != "candidate") || header.KnowledgeCutoff.IsZero() ||
		!reconcileDigest(header.RuleSet) || header.Count != len(export.Rows) {
		return errors.New("invalid reconcile header (adapter, knowledge cutoff, rule set, or row count)")
	}
	previous := ""
	for _, row := range export.Rows {
		key := row[rcKey]
		if !reconcileDigest(key) || row[rcClient] == "" || key <= previous {
			return fmt.Errorf("missing, invalid, duplicate or unsorted identity: %s", row.location())
		}
		previous = key
		at, err := time.Parse(time.RFC3339, row[rcEventAt])
		if err != nil || row[rcEventAt] != at.UTC().Format(time.RFC3339) || at.Before(header.From) || !at.Before(header.To) {
			return fmt.Errorf("invalid or out-of-window timestamp: %s", row.location())
		}
		for _, column := range []int{rcAmount, rcKnownAmount} {
			if row[column] == "null" {
				continue
			}
			if value, err := decimal(row[column]); err != nil || money(value) != row[column] {
				return fmt.Errorf("invalid %s: %s", reconcileColumns[column], row.location())
			}
		}
		for _, column := range []int{rcChatGPTMarker, rcRouteThirdParty, rcFreePolicyHit} {
			if row[column] != "true" && row[column] != "false" {
				return fmt.Errorf("invalid %s: %s", reconcileColumns[column], row.location())
			}
		}
	}
	return nil
}

var (
	reconcileEscape   = strings.NewReplacer("\\", `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`)
	reconcileUnescape = strings.NewReplacer(`\\`, "\\", `\t`, "\t", `\n`, "\n", `\r`, "\r")
)

func writeReconcile(w io.Writer, export reconcileExport) error {
	if err := export.validate(); err != nil {
		return err
	}
	out := bufio.NewWriter(w)
	if _, err := fmt.Fprintln(out, reconcileFormat); err != nil {
		return err
	}
	if err := json.NewEncoder(out).Encode(export.Header); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, strings.Join(reconcileColumns[:], "\t")); err != nil {
		return err
	}
	for _, row := range export.Rows {
		for i, field := range row {
			row[i] = reconcileEscape.Replace(field)
		}
		if _, err := fmt.Fprintln(out, strings.Join(row[:], "\t")); err != nil {
			return err
		}
	}
	return out.Flush()
}

func readReconcile(r io.Reader) (reconcileExport, error) {
	var export reconcileExport
	in := bufio.NewReader(r)
	header, err := in.ReadString('\n')
	if err != nil || header != reconcileFormat+"\n" {
		return export, errors.New("invalid reconcile format")
	}
	metadata, err := in.ReadString('\n')
	if err != nil {
		return export, err
	}
	if err := json.Unmarshal([]byte(metadata), &export.Header); err != nil {
		return export, err
	}
	columns, err := in.ReadString('\n')
	if err != nil || columns != strings.Join(reconcileColumns[:], "\t")+"\n" {
		return export, errors.New("unexpected reconcile columns")
	}
	for {
		line, err := in.ReadString('\n')
		if err == io.EOF && line == "" {
			break
		}
		if err != nil {
			return export, fmt.Errorf("incomplete reconcile row: %w", err)
		}
		fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(fields) != rcColumnCount {
			return export, fmt.Errorf("row %d has %d columns, expected %d", len(export.Rows)+1, len(fields), rcColumnCount)
		}
		var row reconcileRow
		for i, field := range fields {
			row[i] = reconcileUnescape.Replace(field)
			if reconcileEscape.Replace(row[i]) != field {
				return export, fmt.Errorf("invalid escape in row %d column %s", len(export.Rows)+1, reconcileColumns[i])
			}
		}
		export.Rows = append(export.Rows, row)
	}
	return export, export.validate()
}

func reconcileAllowedReason(before, after reconcileRow) bool {
	return before[rcClient] == "codex" &&
		before[rcRawModel] == "codex-auto-review" &&
		before[rcActualModel] == "" &&
		before[rcFreePolicyHit] == "false" &&
		before[rcReasons] == "model_unresolved" &&
		after[rcReasons] == "model_mapping_unproven" &&
		after[rcResolutionState] == "display_name" &&
		after[rcResolutionEvidence] == "unverifiable" &&
		after[rcUnprovenDetail] == "no_interval"
}

type reconcileDifference struct {
	LeftOnly, RightOnly []string
	Columns             []string
	AllowedReasons      int
}

func compareReconcile(left, right reconcileExport, sameClock bool) (reconcileDifference, error) {
	var diff reconcileDifference
	if err := left.validate(); err != nil {
		return diff, fmt.Errorf("left export: %w", err)
	}
	if err := right.validate(); err != nil {
		return diff, fmt.Errorf("right export: %w", err)
	}
	a, b := left.Header, right.Header
	if !a.From.Equal(b.From) || !a.To.Equal(b.To) {
		return diff, errors.New("reconcile windows differ")
	}
	if sameClock {
		if a.Adapter != "baseline" || b.Adapter != "candidate" || !a.At.Equal(b.At) {
			return diff, errors.New("same-clock comparison requires baseline and candidate at the same calculation time")
		}
	} else if a.Adapter != "candidate" || b.Adapter != "candidate" || !b.At.After(a.At) {
		return diff, errors.New("later-clock comparison requires two candidates in increasing calculation time")
	}
	// The sorted merge reports only keys first. A different event set invalidates
	// the business comparison, even if some of the remaining rows are equal.
	i, j := 0, 0
	for i < len(left.Rows) || j < len(right.Rows) {
		switch {
		case j == len(right.Rows) || i < len(left.Rows) && left.Rows[i][rcKey] < right.Rows[j][rcKey]:
			diff.LeftOnly = append(diff.LeftOnly, left.Rows[i].location())
			i++
		case i == len(left.Rows) || right.Rows[j][rcKey] < left.Rows[i][rcKey]:
			diff.RightOnly = append(diff.RightOnly, right.Rows[j].location())
			j++
		default:
			i++
			j++
		}
	}
	if len(diff.LeftOnly)+len(diff.RightOnly) != 0 {
		return diff, nil
	}
	columns := rcColumnCount
	if sameClock {
		columns = rcResolutionState
	}
	for i, before := range left.Rows {
		after := right.Rows[i]
		var changes []int
		for column := rcClient; column < columns; column++ {
			if before[column] != after[column] {
				changes = append(changes, column)
			}
		}
		if sameClock && len(changes) == 1 && changes[0] == rcReasons && reconcileAllowedReason(before, after) {
			diff.AllowedReasons++
			continue
		}
		for _, column := range changes {
			diff.Columns = append(diff.Columns, fmt.Sprintf("%s %s: %q -> %q", before.location(), reconcileColumns[column], before[column], after[column]))
		}
	}
	return diff, nil
}

type reconcileTotals struct {
	events, priced              int
	amount, knownAmount         *big.Rat
	eligible, excluded, unknown int
}

func (totals *reconcileTotals) record(row reconcileRow) {
	totals.events++
	if row[rcStatus] == pricingComplete {
		totals.priced++
	}
	totals.amount = reconcileSum(totals.amount, row[rcAmount])
	totals.knownAmount = reconcileSum(totals.knownAmount, row[rcKnownAmount])
	switch row[rcQuotaEligibility] {
	case "eligible":
		totals.eligible++
	case "excluded":
		totals.excluded++
	default:
		totals.unknown++
	}
}

func reconcileSum(total *big.Rat, field string) *big.Rat {
	if field == "null" {
		return total
	}
	value, _ := decimal(field) // Export validation already checked the decimals.
	if total == nil {
		return value
	}
	return total.Add(total, value)
}

func (totals reconcileTotals) String() string {
	format := func(value *big.Rat) string {
		if value == nil {
			return "null"
		}
		return money(value)
	}
	return fmt.Sprintf("events=%d priced=%d amount=%s known_amount=%s quota_eligible=%d quota_excluded=%d quota_unknown=%d",
		totals.events, totals.priced, format(totals.amount), format(totals.knownAmount), totals.eligible, totals.excluded, totals.unknown)
}

func reconcileDateTotals(rows []reconcileRow) map[string]reconcileTotals {
	totals := make(map[string]reconcileTotals)
	for _, row := range rows {
		key := fmt.Sprintf("date=%s client=%q currency=%q", row[rcEventAt][:10], row[rcClient], row[rcCurrency])
		sum := totals[key]
		sum.record(row)
		totals[key] = sum
	}
	return totals
}

func reconcileCohort(before, after reconcileRow) string {
	cutover := "before"
	if before[rcEventAt] >= "2026-10-06T07:13:00Z" {
		cutover = "on_or_after"
	}
	endpoint := "unproven"
	switch {
	case before[rcRouteProvider] == "official" && before[rcRouteQuality] == "exact":
		endpoint = "official"
	case before[rcRouteThirdParty] == "true":
		endpoint = "third_party"
	}
	return fmt.Sprintf("cutover=%s endpoint=%s channel=%q free=%s response_fact=%t prior_status=%q prior_reasons=%q currency=%q",
		cutover, endpoint, before[rcExplicitChannel], before[rcFreePolicyHit], after[rcActualModel] != "",
		before[rcStatus], before[rcReasons], before[rcCurrency])
}

func logReconcileDateTotals(t *testing.T, label string, rows []reconcileRow) {
	t.Helper()
	totals := reconcileDateTotals(rows)
	for _, key := range slices.Sorted(maps.Keys(totals)) {
		t.Logf("%s %s %s", label, key, totals[key])
	}
}

func reconcileInputs(t *testing.T, names ...string) []string {
	t.Helper()
	values := make([]string, len(names))
	for i, name := range names {
		values[i] = os.Getenv(reconcileEnv + name)
		if values[i] == "" {
			t.Skipf("set %s%s for this offline acceptance test", reconcileEnv, name)
		}
	}
	return values
}

func TestPricingReconcileWindow(t *testing.T) {
	state := reconcileInputs(t, "STATE_ROOT")[0]
	db, err := store.OpenReadOnly(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.DB.QueryContext(t.Context(), "SELECT event_at FROM usage_events")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var earliest, latest time.Time
	var count int
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		at, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			t.Fatalf("usage event %d has an invalid timestamp", count+1)
		}
		if count == 0 || at.Before(earliest) {
			earliest = at
		}
		if count == 0 || at.After(latest) {
			latest = at
		}
		count++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("usage_events is empty")
	}
	t.Logf("from=%s to_inclusive=%s stored_events=%d", earliest.UTC().Format(time.DateOnly), latest.UTC().Format(time.DateOnly), count)
}

func TestPricingReconcileExport(t *testing.T) {
	inputs := reconcileInputs(t, "STATE_ROOT", "HOME", "FROM", "TO", "AT", "OUTPUT")
	from, err := time.Parse(time.DateOnly, inputs[2])
	if err != nil {
		t.Fatal(err)
	}
	lastDay, err := time.Parse(time.DateOnly, inputs[3])
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, inputs[4])
	if err != nil {
		t.Fatal(err)
	}
	to := lastDay.AddDate(0, 0, 1)
	if err := (reconcileHeader{From: from, To: to, At: at}).validateWindow(); err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenReadOnly(t.Context(), inputs[0])
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := New(db, inputs[1])
	service.Now = func() time.Time { return at.UTC() }
	export, err := reconcileAdapt(t.Context(), service, from, to)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(inputs[5], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.New()
	if err := errors.Join(writeReconcile(io.MultiWriter(file, digest), export), file.Close()); err != nil {
		t.Fatal(err)
	}
	t.Logf("adapter=%s keys=%d SHA-256=%x", export.Header.Adapter, export.Header.Count, digest.Sum(nil))
	logReconcileDateTotals(t, export.Header.Adapter, export.Rows)
}

func TestPricingReconcileCompare(t *testing.T) {
	inputs := reconcileInputs(t, "LEFT", "RIGHT")
	sameClock := true
	switch os.Getenv(reconcileEnv + "SAME_CLOCK") {
	case "", "1":
	case "0":
		sameClock = false
	default:
		t.Fatal("AGENTDECK_RECONCILE_SAME_CLOCK must be 0 or 1")
	}
	open := func(path string) reconcileExport {
		t.Helper()
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		export, err := readReconcile(file)
		if err != nil {
			t.Fatalf("read reconcile export: %v", err)
		}
		return export
	}
	left, right := open(inputs[0]), open(inputs[1])
	diff, err := compareReconcile(left, right, sameClock)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("left_keys=%d right_keys=%d left_only=%d right_only=%d allowed_reason_changes=%d",
		len(left.Rows), len(right.Rows), len(diff.LeftOnly), len(diff.RightOnly), diff.AllowedReasons)
	for _, key := range diff.LeftOnly {
		t.Errorf("left only: %s", key)
	}
	for _, key := range diff.RightOnly {
		t.Errorf("right only: %s", key)
	}
	if t.Failed() {
		return
	}
	for _, change := range diff.Columns {
		t.Errorf("changed: %s", change)
	}
	leftCohorts, rightCohorts := make(map[string]reconcileTotals), make(map[string]reconcileTotals)
	for i, before := range left.Rows {
		if before[rcRawModel] != "codex-auto-review" {
			continue
		}
		after := right.Rows[i]
		key := reconcileCohort(before, after)
		l, r := leftCohorts[key], rightCohorts[key]
		l.record(before)
		r.record(after)
		leftCohorts[key], rightCohorts[key] = l, r
	}
	for _, key := range slices.Sorted(maps.Keys(leftCohorts)) {
		l, r := leftCohorts[key].String(), rightCohorts[key].String()
		t.Logf("%s left: %s; right: %s", key, l, r)
		if l != r {
			t.Errorf("different totals for %s", key)
		}
	}
	logReconcileDateTotals(t, "left", left.Rows)
	logReconcileDateTotals(t, "right", right.Rows)
}

func TestPricingReconcileExportControls(t *testing.T) {
	root := t.TempDir()
	db := openPricingTestStore(t, root)
	s := New(db, t.TempDir())
	from, to := pricingTime("2026-09-30T00:00:00Z"), pricingTime("2026-11-24T00:00:00Z")
	s.Now = func() time.Time { return to }
	if err := s.ImportBundledCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	const astra = "gpt-6.2-astra"
	controls := []struct {
		id, at, raw, actual, channel, tier, activity string
		chatGPT, official                            bool
	}{
		{id: "marker", at: "2026-11-23T01:00:00Z", raw: astra, chatGPT: true},
		{id: "route", at: "2026-11-23T02:00:00Z", raw: astra, official: true},
		{id: "observed", at: "2026-11-23T03:00:00Z", raw: astra},
		{id: "actual", at: "2026-11-23T04:00:00Z", raw: astra, actual: astra},
		{id: "unknown", at: "2026-11-23T05:00:00Z", raw: "fixture\tunknown\\n\nmodel"},
		{id: "partial", at: "2026-11-23T06:00:00Z", raw: astra, tier: "flex"},
		{id: "guardian-before", at: "2026-09-30T00:00:00Z", raw: "codex-auto-review", channel: "personal_subscription", activity: "guardian_approval"},
		{id: "guardian-free", at: "2026-10-06T07:13:00Z", raw: "codex-auto-review", channel: "personal_subscription", activity: "guardian_approval"},
		{id: "guardian-api", at: "2026-10-06T07:14:00Z", raw: "codex-auto-review", channel: "api_key", activity: "guardian_approval"},
	}
	for _, control := range controls {
		event := codexPricingEvent(control.raw, control.at, 10000, 8000, 0, 500).Event
		event.Key, event.SessionID = "synthetic:"+control.id, "fixture:"+control.id
		event.Facts.ExecutedTier = control.tier
		event.Facts.Pricing = &RequestPricingEvidence{ActualModel: control.actual, Channel: control.channel, ChatGPT: control.chatGPT, Activity: control.activity}
		if _, _, err := upsertTx(t.Context(), db.DB, event); err != nil {
			t.Fatal(err)
		}
		if control.official {
			s.Now = func() time.Time { return pricingTime(control.at).Add(-time.Second) }
			if err := s.RecordHookDelivery(t.Context(), HookDelivery{
				Client: "codex", SessionID: event.SessionID, HookEvent: "SessionStart", Source: "fixture",
				DeliveryID: control.id, HasSelection: true, Selection: store.ProviderSnapshot{Name: "official", Multiplier: "1"},
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.Now = func() time.Time { return to }
	core, err := store.OpenReadOnly(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	s.Store = core
	export, err := reconcileAdapt(t.Context(), s, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(export.Rows) != len(controls) {
		t.Fatalf("exported %d events, want %d", len(export.Rows), len(controls))
	}
	byKey := make(map[string]reconcileRow)
	for _, row := range export.Rows {
		byKey[row[rcKey]] = row
	}
	rowFor := func(id string) reconcileRow {
		t.Helper()
		key, err := reconcileKey("codex", "synthetic:"+id)
		if err != nil {
			t.Fatal(err)
		}
		row, ok := byKey[key]
		if !ok {
			t.Fatalf("missing synthetic control %s", id)
		}
		return row
	}
	marker, route := rowFor("marker"), rowFor("route")
	if marker[rcBillingChannel] != "personal_subscription" || marker[rcBillingChannel] != route[rcBillingChannel] ||
		marker[rcChatGPTMarker] != "true" || route[rcChatGPTMarker] != "false" ||
		marker[rcRouteQuality] != "unattributed" || route[rcRouteProvider] != "official" || route[rcRouteQuality] != "exact" ||
		marker[rcExplicitChannel] != "" || route[rcExplicitChannel] != "" {
		t.Fatalf("billing channel did not preserve the two distinct evidence paths: %v / %v", marker, route)
	}
	observed, actual := rowFor("observed"), rowFor("actual")
	if observed[rcPricedModel] != astra || actual[rcPricedModel] != astra || !observedActualControl(observed, actual, astra) {
		t.Fatalf("same-price control lost direct identity evidence: %v / %v", observed, actual)
	}
	unknown, partial := rowFor("unknown"), rowFor("partial")
	if unknown[rcAmount] != "null" || partial[rcAmount] != "null" || unknown[rcKnownAmount] != "null" ||
		partial[rcKnownAmount] == "null" || partial[rcKnownAmount] == "0.000000000" ||
		unknown[rcStatus] != pricingUnavailable || partial[rcStatus] != pricingPartial {
		t.Fatalf("same-null-amount control lost the known subtotal: %v / %v", unknown, partial)
	}
	beforeFree, free, paid := rowFor("guardian-before"), rowFor("guardian-free"), rowFor("guardian-api")
	for _, row := range []reconcileRow{beforeFree, paid} {
		if export.Header.Adapter == "baseline" {
			if row[rcReasons] != "model_unresolved" || row[rcResolutionState] != "n/a" {
				t.Fatalf("unexpected baseline Guardian evidence: %v", row)
			}
		} else if row[rcReasons] != "model_mapping_unproven" || row[rcResolutionState] != "display_name" ||
			row[rcResolutionEvidence] != "unverifiable" || row[rcUnprovenDetail] != "no_interval" {
			t.Fatalf("unexpected candidate Guardian evidence: %v", row)
		}
	}
	if beforeFree[rcFreePolicyHit] != "false" || free[rcFreePolicyHit] != "true" || paid[rcFreePolicyHit] != "false" ||
		free[rcQuotaReason] != "guardian_free" || free[rcPolicyID] != "openai.codex.guardian.free.2026-10-06" ||
		free[rcQuotaEligibility] != "excluded" || paid[rcExplicitChannel] != "api_key" {
		t.Fatalf("Guardian controls were not distinguished: %v / %v / %v", beforeFree, free, paid)
	}
	var encoded bytes.Buffer
	if err := writeReconcile(&encoded, export); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded.Bytes(), []byte("synthetic:")) || bytes.Contains(encoded.Bytes(), []byte("fixture:guardian")) {
		t.Fatal("export included original event or session identifiers")
	}
	decoded, err := readReconcile(&encoded)
	if err != nil || decoded.Header != export.Header || !slices.Equal(decoded.Rows, export.Rows) {
		t.Fatalf("export round trip changed data: %v", err)
	}
	if _, err := reconcileKey("codex", ""); err == nil {
		t.Fatal("accepted empty event key")
	}
	if _, err := reconcileKey("", "synthetic:one"); err == nil {
		t.Fatal("accepted empty client")
	}
	for _, invalid := range []reconcileRow{export.Rows[0], {rcEventAt: to.Format(time.RFC3339)}} {
		copy := export
		copy.Rows = slices.Clone(export.Rows)
		if invalid[rcKey] == "" {
			copy.Rows[0][rcEventAt] = invalid[rcEventAt]
		} else {
			copy.Rows = append(copy.Rows, invalid)
		}
		if _, err := copy.finish(); err == nil {
			t.Fatal("accepted a duplicate key or an out-of-window row")
		}
	}
	s.Now = func() time.Time { return to.Add(-time.Nanosecond) }
	if _, err := reconcileAdapt(t.Context(), s, from, to); err == nil {
		t.Fatal("accepted a calculation before the end of the window")
	}
	s.Now = func() time.Time { return pricingTime("2027-01-15T00:00:00Z") }
	later, err := reconcileAdapt(t.Context(), s, from, to)
	if err != nil || !slices.Equal(later.Rows, export.Rows) {
		t.Fatalf("same synthetic events changed under later calculation: %v", err)
	}
	checkReconcileComparator(t, export.Header, beforeFree)

	// Exercise the same read-only entry points as a historical run. An
	// optional fresh directory keeps only synthetic exports for comparison
	// across separately compiled baseline and candidate test binaries.
	dir := os.Getenv(reconcileEnv + "CONTROL_DIR")
	if dir == "" {
		dir = t.TempDir()
	} else if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(reconcileEnv+"STATE_ROOT", root)
	t.Setenv(reconcileEnv+"HOME", t.TempDir())
	t.Run("window", TestPricingReconcileWindow)
	t.Setenv(reconcileEnv+"FROM", from.Format(time.DateOnly))
	t.Setenv(reconcileEnv+"TO", to.AddDate(0, 0, -1).Format(time.DateOnly))
	for _, sample := range []struct {
		name string
		data reconcileExport
	}{{"first", export}, {"later", later}} {
		path := filepath.Join(dir, sample.name+".tsv")
		t.Setenv(reconcileEnv+"AT", sample.data.Header.At.Format(time.RFC3339))
		t.Setenv(reconcileEnv+"OUTPUT", path)
		if !t.Run(sample.name, TestPricingReconcileExport) {
			return
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := readReconcile(bytes.NewReader(data))
		if err != nil || got.Header != sample.data.Header || !slices.Equal(got.Rows, sample.data.Rows) {
			t.Fatalf("%s synthetic file differs from the control: %v", sample.name, err)
		}
	}
}

func observedActualControl(observed, actual reconcileRow, model string) bool {
	return observed[rcRawModel] == model && actual[rcRawModel] == model &&
		observed[rcActualModel] == "" && actual[rcActualModel] == model &&
		observed[rcAmount] != "null" && observed[rcAmount] == actual[rcAmount]
}

func checkReconcileComparator(t *testing.T, header reconcileHeader, before reconcileRow) {
	t.Helper()
	left, right := reconcileExport{Header: header}, reconcileExport{Header: header}
	left.Header.Adapter, right.Header.Adapter = "baseline", "candidate"
	left.Header.Count, right.Header.Count = 1, 1
	before[rcReasons] = "model_unresolved"
	for column := rcResolutionState; column < rcColumnCount; column++ {
		before[column] = "n/a"
	}
	after := before
	after[rcReasons] = "model_mapping_unproven"
	after[rcResolutionState], after[rcResolutionEvidence], after[rcUnprovenDetail] = "display_name", "unverifiable", "no_interval"
	after[rcResolvedModel], after[rcRateMissing], after[rcProvenEndpoint], after[rcProvenChannel] = "", "false", "", ""
	left.Rows, right.Rows = []reconcileRow{before}, []reconcileRow{after}
	if diff, err := compareReconcile(left, right, true); err != nil || len(diff.Columns) != 0 || diff.AllowedReasons != 1 {
		t.Fatalf("expected allowance: %+v, %v", diff, err)
	}
	checkRejected := func(name string) {
		t.Helper()
		diff, err := compareReconcile(left, right, true)
		if err != nil || diff.AllowedReasons != 0 || len(diff.Columns) != 1 || !strings.Contains(diff.Columns[0], " reasons: ") {
			t.Fatalf("accepted forbidden reason change for %s: %+v, %v", name, diff, err)
		}
		left.Rows[0], right.Rows[0] = before, after
	}
	left.Rows[0][rcReasons] = "model_experimental"
	checkRejected("baseline reason")
	right.Rows[0][rcReasons] = "model_experimental"
	checkRejected("candidate reason")
	for _, negative := range []struct {
		column int
		value  string
	}{
		{rcRawModel, "another-label"}, {rcClient, "claude"}, {rcActualModel, "gpt-5.4"},
		{rcFreePolicyHit, "true"}, {rcResolutionState, "confirmed_alias"},
		{rcResolutionEvidence, "response_fact"}, {rcUnprovenDetail, "outside_interval"},
	} {
		left.Rows[0][negative.column], right.Rows[0][negative.column] = negative.value, negative.value
		checkRejected(reconcileColumns[negative.column])
	}
	right.Rows[0][rcKnownAmount] = "0.000000000"
	if diff, err := compareReconcile(left, right, true); err != nil || diff.AllowedReasons != 0 || len(diff.Columns) != 2 ||
		!strings.Contains(diff.Columns[0], " known_amount: ") {
		t.Fatalf("allowed reason change together with another column: %+v, %v", diff, err)
	}
	empty := right
	empty.Rows, empty.Header.Count = nil, 0
	if diff, err := compareReconcile(left, empty, true); err != nil || len(diff.LeftOnly) != 1 || len(diff.Columns) != 0 ||
		!strings.Contains(diff.LeftOnly[0], before[rcKey]) || !strings.Contains(diff.LeftOnly[0], "raw_model=") {
		t.Fatalf("did not locate the missing event before comparing columns: %+v, %v", diff, err)
	}
	right.Rows[0] = after
	later := right
	later.Header.At = later.Header.At.Add(time.Hour)
	if _, err := compareReconcile(left, later, true); err == nil {
		t.Fatal("accepted different clocks for a same-clock comparison")
	}
	if diff, err := compareReconcile(right, later, false); err != nil || len(diff.Columns) != 0 {
		t.Fatalf("later-clock comparison of identical rows: %+v, %v", diff, err)
	}
	later.Rows = []reconcileRow{after}
	later.Rows[0][rcResolutionEvidence] = "changed"
	if diff, err := compareReconcile(right, later, false); err != nil || len(diff.Columns) != 1 ||
		!strings.Contains(diff.Columns[0], " resolution_evidence: ") {
		t.Fatalf("missed a candidate-only difference across clocks: %+v, %v", diff, err)
	}
}
