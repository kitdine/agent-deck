package usage

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed model-identities.json
var bundledModelIdentities []byte

const (
	modelIdentitySchemaVersion = 1

	// ModelIdentityStateDisplayName and ModelIdentityStateExperimental are the
	// only states a table entry may declare. "priced", "unknown" and
	// "confirmed_alias" are computed by the resolver, never stored.
	ModelIdentityStateDisplayName  = "display_name"
	ModelIdentityStateExperimental = "experimental"

	// ModelIdentityScopedVendorIdentity is the only evidence class an interval
	// may carry.
	ModelIdentityScopedVendorIdentity = "scoped_vendor_identity"

	// ModelIdentityEndpointOfficial is the only endpoint a scope may name.
	ModelIdentityEndpointOfficial = "official"

	modelIdentitySourceVendorDated = "vendor_dated"
)

// identityChannelOrder is the fixed order channels are listed in. It is also
// the closed set of credential channels an interval may name.
var identityChannelOrder = []string{"api_key", "personal_subscription", "enterprise_usd"}

// ModelIdentityTable is the built-in table of what a logged model label
// stands for. It is identity, not price: a label resolves to a model, and the
// catalog then supplies the rate. Digest hashes the normalized content with
// the sha256 key omitted.
type ModelIdentityTable struct {
	SchemaVersion int                  `json:"schema_version"`
	Digest        string               `json:"sha256,omitempty"`
	Entries       []ModelIdentityEntry `json:"entries"`
}

type ModelIdentityEntry struct {
	ID               string                   `json:"id"`
	Client           string                   `json:"client"`
	Label            string                   `json:"label"`
	State            string                   `json:"state"`
	Note             string                   `json:"note,omitempty"`
	Sources          []ModelIdentitySource    `json:"sources"`
	PublicStatements []ModelIdentityStatement `json:"public_statements"`
	Intervals        []ModelIdentityInterval  `json:"intervals"`
}

// ModelIdentitySource points at a fixed revision of a document. Quote is
// required on the vendor_dated source that supports an interval.
type ModelIdentitySource struct {
	URL        string `json:"url"`
	Revision   string `json:"revision"`
	VerifiedOn string `json:"verified_on"`
	Kind       string `json:"kind"`
	Quote      string `json:"quote,omitempty"`
}

// ModelIdentityStatement is background material for audit only. It carries no
// interval fields and never takes part in resolution.
type ModelIdentityStatement struct {
	Publisher   string `json:"publisher"`
	URL         string `json:"url"`
	PublishedOn string `json:"published_on"`
	VerifiedOn  string `json:"verified_on"`
	Quote       string `json:"quote"`
}

// ModelIdentityInterval is a vendor-evidenced window [From, To) in which the
// entry's label ran the model ResolvesTo, within Scope only.
type ModelIdentityInterval struct {
	ID            string                `json:"id"`
	EvidenceClass string                `json:"evidence_class"`
	ResolvesTo    string                `json:"resolves_to"`
	Provider      string                `json:"provider"`
	From          string                `json:"from"`
	To            string                `json:"to"`
	Scope         *ModelIdentityScope   `json:"scope"`
	Sources       []ModelIdentitySource `json:"sources"`

	// FromTime and ToTime are From and To parsed, in UTC, filled by the loader.
	FromTime time.Time `json:"-"`
	ToTime   time.Time `json:"-"`
}

// ModelIdentityScope bounds what a call must prove for an interval to apply.
// IncludeChannels lists only the credential channels the interval's record
// names, always in the fixed order api_key, personal_subscription,
// enterprise_usd. There is no exclusion form.
type ModelIdentityScope struct {
	Endpoint        string   `json:"endpoint"`
	IncludeChannels []string `json:"include_channels"`
}

// Covers reports whether at lies in the half-open interval [From, To).
func (i ModelIdentityInterval) Covers(at time.Time) bool {
	return !at.Before(i.FromTime) && at.Before(i.ToTime)
}

// IntervalCount is the number of intervals across every entry.
func (t ModelIdentityTable) IntervalCount() int {
	n := 0
	for _, entry := range t.Entries {
		n += len(entry.Intervals)
	}
	return n
}

var builtinModelIdentities = sync.OnceValues(func() (ModelIdentityTable, error) {
	return decodeModelIdentities(bundledModelIdentities, true)
})

// injectedModelIdentities replaces the built-in table for the current process.
// It is only ever set through setModelIdentities.
var injectedModelIdentities atomic.Pointer[ModelIdentityTable]

// CurrentModelIdentities returns the table in effect: the built-in table, or
// the fixture table a test or the acceptance entry point installed.
func CurrentModelIdentities() (ModelIdentityTable, error) {
	if table := injectedModelIdentities.Load(); table != nil {
		return *table, nil
	}
	return builtinModelIdentities()
}

// setModelIdentities installs table as the one in effect and returns the
// function that restores the previous one. It is unexported so that only code
// in this package can reach it: the test entry below and the build-tagged
// acceptance entry. Production code never calls it.
func setModelIdentities(table ModelIdentityTable) (restore func()) {
	previous := injectedModelIdentities.Swap(&table)
	return func() { injectedModelIdentities.Store(previous) }
}

// modelIdentityInTestBinary reports whether the process is a test binary: only
// those register the test.v flag. It is a variable so a test can prove the
// refusal.
var modelIdentityInTestBinary = func() bool { return flag.Lookup("test.v") != nil }

// ModelIdentityTestingTB is the part of testing.TB the fixture injection
// needs. It is declared here so that production code does not import testing.
type ModelIdentityTestingTB interface {
	Helper()
	Cleanup(func())
	Fatalf(format string, args ...any)
	Setenv(key, value string)
}

// InjectModelIdentitiesForTest installs a fixture table, given as an
// identities document, for the duration of the test and restores the previous
// table on cleanup. The digest may be left empty; a stated digest must match.
// Callers must run serially, including any subtests that use the fixture.
// It refuses to run outside a test binary, so a production process that
// reaches it fails loudly instead of changing pricing.
func InjectModelIdentitiesForTest(tb ModelIdentityTestingTB, document []byte) {
	tb.Helper()
	if !modelIdentityInTestBinary() {
		panic("InjectModelIdentitiesForTest called outside a test binary")
	}
	// Use testing's process-global state guard. It rejects parallel ancestors
	// as well as t.Parallel before or after injection on the calling test.
	tb.Setenv("AGENTDECK_TEST_MODEL_IDENTITIES_SERIAL", "1")
	table, err := decodeModelIdentities(document, false)
	if err != nil {
		tb.Fatalf("fixture model identities: %v", err)
		return
	}
	tb.Cleanup(setModelIdentities(table))
}

// DecodeModelIdentities validates and normalizes an identities document. A
// source file may leave sha256 empty; if it states one, it must match.
func DecodeModelIdentities(document []byte) (ModelIdentityTable, error) {
	return decodeModelIdentities(document, false)
}

// ModelIdentitiesDigest is the digest of the table in effect.
func ModelIdentitiesDigest() (string, error) {
	table, err := CurrentModelIdentities()
	return table.Digest, err
}

func decodeModelIdentities(data []byte, requireDigest bool) (ModelIdentityTable, error) {
	var table ModelIdentityTable
	if err := checkPriceRuleJSON(data); err != nil {
		return table, fmt.Errorf("model identities: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&table); err != nil {
		return table, fmt.Errorf("model identities: %w", err)
	}
	if table.SchemaVersion != modelIdentitySchemaVersion {
		return table, fmt.Errorf("model identities: unsupported schema_version %d", table.SchemaVersion)
	}
	if len(table.Entries) == 0 {
		return table, errors.New("model identities: no entries")
	}
	sort.Slice(table.Entries, func(i, j int) bool { return table.Entries[i].ID < table.Entries[j].ID })
	ids, labels, intervalIDs := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i := range table.Entries {
		entry := &table.Entries[i]
		if err := entry.normalize(); err != nil {
			return table, fmt.Errorf("model identities: entry %q: %w", entry.ID, err)
		}
		if ids[entry.ID] {
			return table, fmt.Errorf("model identities: duplicate entry id %q", entry.ID)
		}
		ids[entry.ID] = true
		if labels[entry.Label] {
			return table, fmt.Errorf("model identities: duplicate label %q", entry.Label)
		}
		labels[entry.Label] = true
		for _, interval := range entry.Intervals {
			if intervalIDs[interval.ID] {
				return table, fmt.Errorf("model identities: duplicate interval id %q", interval.ID)
			}
			intervalIDs[interval.ID] = true
		}
	}
	declared := table.Digest
	if requireDigest && declared == "" {
		return table, errors.New("model identities: missing sha256 digest")
	}
	table.Digest = ""
	canonical, err := json.Marshal(table)
	if err != nil {
		return table, err
	}
	table.Digest = hash(canonical)
	if declared != "" && declared != table.Digest {
		return table, fmt.Errorf("model identities: sha256 %q does not match %q", declared, table.Digest)
	}
	return table, nil
}

func (e *ModelIdentityEntry) normalize() error {
	if e.ID == "" || e.Client == "" || e.Label == "" {
		return errors.New("id, client and label are required")
	}
	if strings.TrimSpace(e.Label) != e.Label {
		return errors.New("label has surrounding whitespace")
	}
	switch e.State {
	case ModelIdentityStateDisplayName, ModelIdentityStateExperimental:
	default:
		return fmt.Errorf("state %q is not stored in the table (only display_name and experimental)", e.State)
	}
	if e.Sources == nil || e.PublicStatements == nil || e.Intervals == nil {
		return errors.New("sources, public_statements and intervals must be present, empty if none")
	}
	for _, source := range e.Sources {
		if err := source.validate(); err != nil {
			return err
		}
	}
	for _, statement := range e.PublicStatements {
		if err := statement.validate(); err != nil {
			return err
		}
	}
	for i := range e.Intervals {
		if err := e.Intervals[i].normalize(); err != nil {
			return fmt.Errorf("interval %q: %w", e.Intervals[i].ID, err)
		}
	}
	sort.Slice(e.Intervals, func(i, j int) bool { return e.Intervals[i].FromTime.Before(e.Intervals[j].FromTime) })
	for i := 1; i < len(e.Intervals); i++ {
		if e.Intervals[i].FromTime.Before(e.Intervals[i-1].ToTime) {
			return fmt.Errorf("intervals %q and %q overlap", e.Intervals[i-1].ID, e.Intervals[i].ID)
		}
	}
	return nil
}

func validIdentityURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil
}

func (s ModelIdentitySource) validate() error {
	if !validIdentityURL(s.URL) {
		return fmt.Errorf("source %q requires an HTTPS URL", s.URL)
	}
	if s.Revision == "" || strings.TrimSpace(s.Revision) != s.Revision {
		return fmt.Errorf("source %q requires a fixed revision", s.URL)
	}
	if _, err := time.Parse(priceRuleDay, s.VerifiedOn); err != nil {
		return fmt.Errorf("source %q requires a verification date: %w", s.URL, err)
	}
	switch s.Kind {
	case modelIdentitySourceVendorDated, "upstream_code", "release_record":
	case "public_statement":
		return fmt.Errorf("source %q: public statements are background only and cannot support an interval", s.URL)
	default:
		return fmt.Errorf("source %q has unknown kind %q", s.URL, s.Kind)
	}
	return nil
}

func (s ModelIdentityStatement) validate() error {
	if s.Publisher == "" || s.Quote == "" || !validIdentityURL(s.URL) {
		return fmt.Errorf("public statement %q requires a publisher, an HTTPS URL and a quote", s.URL)
	}
	for _, day := range []string{s.PublishedOn, s.VerifiedOn} {
		if _, err := time.Parse(priceRuleDay, day); err != nil {
			return fmt.Errorf("public statement %q requires dates: %w", s.URL, err)
		}
	}
	return nil
}

// parseIdentityInstant accepts only a full RFC 3339 instant with an explicit
// offset (or Z), never a bare date or a local time.
func parseIdentityInstant(value string) (time.Time, error) {
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not an instant: %w", value, err)
	}
	return at.UTC(), nil
}

func (i *ModelIdentityInterval) normalize() error {
	if i.ID == "" || i.ResolvesTo == "" {
		return errors.New("id and resolves_to are required")
	}
	if i.EvidenceClass != ModelIdentityScopedVendorIdentity {
		return fmt.Errorf("evidence_class %q must be %s", i.EvidenceClass, ModelIdentityScopedVendorIdentity)
	}
	if !ValidModelProvider(i.Provider) {
		return fmt.Errorf("provider %q is not a direct provider", i.Provider)
	}
	var err error
	if i.FromTime, err = parseIdentityInstant(i.From); err != nil {
		return fmt.Errorf("from: %w", err)
	}
	if i.ToTime, err = parseIdentityInstant(i.To); err != nil {
		return fmt.Errorf("to: %w", err)
	}
	if !i.FromTime.Before(i.ToTime) {
		return errors.New("from must be before to")
	}
	i.From = i.FromTime.Format(time.RFC3339Nano)
	i.To = i.ToTime.Format(time.RFC3339Nano)
	if i.Scope == nil {
		return errors.New("scope is required")
	}
	if i.Scope.Endpoint != ModelIdentityEndpointOfficial {
		return fmt.Errorf("scope.endpoint %q must be %s", i.Scope.Endpoint, ModelIdentityEndpointOfficial)
	}
	if len(i.Scope.IncludeChannels) == 0 {
		return errors.New("scope.include_channels must name at least one channel")
	}
	listed := map[string]bool{}
	for _, channel := range i.Scope.IncludeChannels {
		if !slices.Contains(identityChannelOrder, channel) {
			return fmt.Errorf("scope.include_channels: %q is not an allowed channel (third_party and unknown cannot be provable)", channel)
		}
		if listed[channel] {
			return fmt.Errorf("scope.include_channels lists %q twice", channel)
		}
		listed[channel] = true
	}
	ordered := make([]string, 0, len(listed))
	for _, channel := range identityChannelOrder {
		if listed[channel] {
			ordered = append(ordered, channel)
		}
	}
	i.Scope.IncludeChannels = ordered
	vendorDated := false
	for _, source := range i.Sources {
		if err := source.validate(); err != nil {
			return err
		}
		if source.Kind == modelIdentitySourceVendorDated {
			if strings.TrimSpace(source.Quote) == "" {
				return fmt.Errorf("vendor_dated source %q requires a quote", source.URL)
			}
			vendorDated = true
		}
	}
	if !vendorDated {
		return errors.New("an interval needs at least one vendor_dated source with a quote")
	}
	return nil
}
