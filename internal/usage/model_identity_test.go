package usage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// recordingTB is a testing.TB stand-in that records Fatalf and Cleanup
// instead of failing the surrounding test.
type recordingTB struct {
	fatal    string
	cleanups []func()
}

func (r *recordingTB) Helper()                   {}
func (r *recordingTB) Cleanup(f func())          { r.cleanups = append(r.cleanups, f) }
func (r *recordingTB) Fatalf(f string, a ...any) { r.fatal = fmt.Sprintf(f, a...) }
func (r *recordingTB) Setenv(string, string)     {}
func (r *recordingTB) runCleanups() {
	for i := len(r.cleanups) - 1; i >= 0; i-- {
		r.cleanups[i]()
	}
	r.cleanups = nil
}

func identityFixtureSource() ModelIdentitySource {
	return ModelIdentitySource{
		URL: "https://example.invalid/fixture-vendor-statement", Revision: "fixture", VerifiedOn: "2026-08-18",
		Kind: "vendor_dated", Quote: "fixture vendor statement naming the label, the model, the scope and the window",
	}
}

func identityFixtureInterval(id, from, to string) ModelIdentityInterval {
	return ModelIdentityInterval{
		ID: id, EvidenceClass: ModelIdentityScopedVendorIdentity, ResolvesTo: "gpt-5.4", Provider: "openai",
		From: from, To: to,
		Scope:   &ModelIdentityScope{Endpoint: "official", IncludeChannels: []string{"api_key"}},
		Sources: []ModelIdentitySource{identityFixtureSource()},
	}
}

func identityFixtureTable() ModelIdentityTable {
	return ModelIdentityTable{
		SchemaVersion: 1,
		Entries: []ModelIdentityEntry{{
			ID: "fixture.acme-route-alias", Client: "codex", Label: "fixture-acme-route", State: "display_name",
			Sources: []ModelIdentitySource{{URL: "https://example.invalid/code", Revision: "fixture", VerifiedOn: "2026-08-18", Kind: "upstream_code"}},
			PublicStatements: []ModelIdentityStatement{{
				Publisher: "Fixture", URL: "https://example.invalid/statement", PublishedOn: "2026-08-01", VerifiedOn: "2026-08-18", Quote: "background only",
			}},
			Intervals: []ModelIdentityInterval{identityFixtureInterval("fixture.acme-route-alias.gpt-5.4", "2026-08-12T00:00:00Z", "2026-08-18T06:00:00Z")},
		}},
	}
}

func marshalIdentityTable(t testing.TB, table ModelIdentityTable) []byte {
	t.Helper()
	raw, err := json.Marshal(table)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestModelIdentityProductionTable(t *testing.T) {
	table, err := CurrentModelIdentities()
	if err != nil {
		t.Fatal(err)
	}
	if table.SchemaVersion != 1 || len(table.Entries) != 1 {
		t.Fatalf("production table = %+v", table)
	}
	entry := table.Entries[0]
	if entry.ID != "openai.codex.auto-review" || entry.Client != "codex" || entry.Label != "codex-auto-review" || entry.State != ModelIdentityStateDisplayName {
		t.Fatalf("entry = %+v", entry)
	}
	if len(entry.Intervals) != 0 || table.IntervalCount() != 0 {
		t.Fatalf("production table must carry no interval, got %+v", entry.Intervals)
	}
	if len(entry.PublicStatements) != 2 ||
		!strings.Contains(entry.PublicStatements[0].Quote, "GPT-5.4 Thinking (low reasoning)") ||
		!strings.Contains(entry.PublicStatements[1].Quote, "GPT-5.6 Luna") {
		t.Fatalf("public statements = %+v", entry.PublicStatements)
	}
	if len(entry.Sources) != 1 || entry.Sources[0].Kind != "upstream_code" {
		t.Fatalf("sources = %+v", entry.Sources)
	}
	if len(table.Digest) != 64 || strings.Trim(table.Digest, "0123456789abcdef") != "" {
		t.Fatalf("digest = %q", table.Digest)
	}
	// The stamped digest in the file is the normalized-content digest, and the
	// strict loader rejects the file once it is altered.
	if _, err := decodeModelIdentities(bundledModelIdentities, true); err != nil {
		t.Fatal(err)
	}
	altered := strings.Replace(string(bundledModelIdentities), "Server-routed", "Server routed", 1)
	if altered == string(bundledModelIdentities) {
		t.Fatal("alteration did not apply")
	}
	if _, err := decodeModelIdentities([]byte(altered), true); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("altered production file accepted: %v", err)
	}
	if _, err := decodeModelIdentities([]byte(strings.Replace(string(bundledModelIdentities), table.Digest, "", 1)), true); err == nil || !strings.Contains(err.Error(), "missing sha256") {
		t.Fatalf("unstamped production file accepted: %v", err)
	}
}

func TestModelIdentityFixtureTableLoads(t *testing.T) {
	table, err := DecodeModelIdentities(marshalIdentityTable(t, identityFixtureTable()))
	if err != nil {
		t.Fatal(err)
	}
	interval := table.Entries[0].Intervals[0]
	from := time.Date(2026, 8, 12, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 8, 18, 6, 0, 0, 0, time.UTC)
	if !interval.FromTime.Equal(from) || !interval.ToTime.Equal(to) || table.IntervalCount() != 1 {
		t.Fatalf("interval = %+v", interval)
	}
	// Half-open: the start is inside, the end is outside.
	if !interval.Covers(from) || interval.Covers(from.Add(-time.Nanosecond)) || !interval.Covers(to.Add(-time.Nanosecond)) || interval.Covers(to) {
		t.Fatal("interval is not [from, to)")
	}
	stamped := table
	raw := marshalIdentityTable(t, stamped)
	if _, err := decodeModelIdentities(raw, true); err != nil {
		t.Fatalf("a document stamped with its own digest must load strictly: %v", err)
	}
}

func TestModelIdentityDigestOmitsSHA256Key(t *testing.T) {
	canonical := []byte(`{"schema_version":1,"entries":[{"id":"fixture.display","client":"codex","label":"fixture-display","state":"display_name","sources":[],"public_statements":[],"intervals":[]}]}`)
	want := fmt.Sprintf("%x", sha256.Sum256(canonical))
	for _, document := range []string{
		string(canonical),
		strings.Replace(string(canonical), `"schema_version":1,`, `"schema_version":1,"sha256":"",`, 1),
	} {
		table, err := DecodeModelIdentities([]byte(document))
		if err != nil || table.Digest != want {
			t.Fatalf("digest = %q, want SHA-256 of the literal canonical bytes %q (error: %v)", table.Digest, want, err)
		}
	}
}

func TestModelIdentityValidationRejects(t *testing.T) {
	adjacent := identityFixtureTable()
	adjacent.Entries[0].Intervals = append(adjacent.Entries[0].Intervals,
		identityFixtureInterval("fixture.acme-route-alias.next", "2026-08-18T06:00:00Z", "2026-08-20T00:00:00Z"))
	if _, err := DecodeModelIdentities(marshalIdentityTable(t, adjacent)); err != nil {
		t.Fatalf("intervals that touch at an instant do not overlap: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*ModelIdentityTable)
		want   string
	}{
		{"overlapping intervals", func(tb *ModelIdentityTable) {
			tb.Entries[0].Intervals = append(tb.Entries[0].Intervals,
				identityFixtureInterval("fixture.acme-route-alias.overlap", "2026-08-18T05:59:59Z", "2026-08-20T00:00:00Z"))
		}, "overlap"},
		{"overlap found when listed out of order", func(tb *ModelIdentityTable) {
			tb.Entries[0].Intervals = append([]ModelIdentityInterval{
				identityFixtureInterval("fixture.acme-route-alias.inner", "2026-08-13T00:00:00Z", "2026-08-14T00:00:00Z")},
				tb.Entries[0].Intervals...)
		}, "overlap"},
		{"start is a bare date", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].From = "2026-08-12" }, "not an instant"},
		{"end has no offset", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].To = "2026-08-18T06:00:00" }, "not an instant"},
		{"start is empty", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].From = "" }, "not an instant"},
		{"empty window", func(tb *ModelIdentityTable) {
			tb.Entries[0].Intervals[0].To = tb.Entries[0].Intervals[0].From
		}, "from must be before to"},
		{"reversed window", func(tb *ModelIdentityTable) {
			tb.Entries[0].Intervals[0].From, tb.Entries[0].Intervals[0].To = "2026-08-18T06:00:00Z", "2026-08-12T00:00:00Z"
		}, "from must be before to"},
		{"wrong evidence class", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].EvidenceClass = "inferred" }, "evidence_class"},
		{"empty evidence class", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].EvidenceClass = "" }, "evidence_class"},
		{"no vendor_dated source", func(tb *ModelIdentityTable) {
			tb.Entries[0].Intervals[0].Sources = []ModelIdentitySource{{
				URL: "https://example.invalid/code", Revision: "abc", VerifiedOn: "2026-08-18", Kind: "upstream_code", Quote: "a quote does not make code a vendor statement",
			}}
		}, "vendor_dated"},
		{"no sources at all", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].Sources = nil }, "vendor_dated"},
		{"vendor_dated without a quote", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].Sources[0].Quote = "" }, "requires a quote"},
		{"vendor_dated with a blank quote", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].Sources[0].Quote = "  " }, "requires a quote"},
		{"scope missing", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].Scope = nil }, "scope is required"},
		{"endpoint is not official", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].Scope.Endpoint = "custom" }, "scope.endpoint"},
		{"endpoint is empty", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].Scope.Endpoint = "" }, "scope.endpoint"},
		{"channels empty", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].Scope.IncludeChannels = []string{} }, "at least one channel"},
		{"channels missing", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].Scope.IncludeChannels = nil }, "at least one channel"},
		{"channels name third_party", func(tb *ModelIdentityTable) {
			tb.Entries[0].Intervals[0].Scope.IncludeChannels = []string{"api_key", "third_party"}
		}, "third_party"},
		{"channels name only third_party", func(tb *ModelIdentityTable) {
			tb.Entries[0].Intervals[0].Scope.IncludeChannels = []string{"third_party"}
		}, "third_party"},
		{"channels name unknown", func(tb *ModelIdentityTable) {
			tb.Entries[0].Intervals[0].Scope.IncludeChannels = []string{"unknown"}
		}, "unknown"},
		{"channels name an exclusion form", func(tb *ModelIdentityTable) {
			tb.Entries[0].Intervals[0].Scope.IncludeChannels = []string{"!third_party"}
		}, "not an allowed channel"},
		{"channel listed twice", func(tb *ModelIdentityTable) {
			tb.Entries[0].Intervals[0].Scope.IncludeChannels = []string{"api_key", "api_key"}
		}, "twice"},
		{"interval derived from a public statement", func(tb *ModelIdentityTable) {
			tb.Entries[0].Intervals[0].Sources = []ModelIdentitySource{
				identityFixtureSource(),
				{URL: "https://example.invalid/statement", Revision: "fixture", VerifiedOn: "2026-08-18", Kind: "public_statement", Quote: "background only"},
			}
		}, "public statements are background only"},
		{"public statement without a publisher", func(tb *ModelIdentityTable) { tb.Entries[0].PublicStatements[0].Publisher = "" }, "requires a publisher"},
		{"public statement without a quote", func(tb *ModelIdentityTable) { tb.Entries[0].PublicStatements[0].Quote = "" }, "and a quote"},
		{"public statement with a bad publication date", func(tb *ModelIdentityTable) { tb.Entries[0].PublicStatements[0].PublishedOn = "yesterday" }, "requires dates"},
		{"public statement with a bad verification date", func(tb *ModelIdentityTable) { tb.Entries[0].PublicStatements[0].VerifiedOn = "yesterday" }, "requires dates"},
		{"entry label with leading whitespace", func(tb *ModelIdentityTable) { tb.Entries[0].Label = " " + tb.Entries[0].Label }, "label has surrounding whitespace"},
		{"entry label with trailing whitespace", func(tb *ModelIdentityTable) { tb.Entries[0].Label += " " }, "label has surrounding whitespace"},
		{"entry without an id", func(tb *ModelIdentityTable) { tb.Entries[0].ID = "" }, "id, client and label are required"},
		{"entry without a client", func(tb *ModelIdentityTable) { tb.Entries[0].Client = "" }, "id, client and label are required"},
		{"entry without a label", func(tb *ModelIdentityTable) { tb.Entries[0].Label = "" }, "id, client and label are required"},
		{"provider is not a direct provider", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].Provider = "acme-relay" }, "provider"},
		{"interval without an id", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].ID = "" }, "id and resolves_to are required"},
		{"resolves_to missing", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].ResolvesTo = "" }, "resolves_to"},
		{"state priced is computed, not stored", func(tb *ModelIdentityTable) { tb.Entries[0].State = "priced" }, "not stored"},
		{"state unknown is computed, not stored", func(tb *ModelIdentityTable) { tb.Entries[0].State = "unknown" }, "not stored"},
		{"state confirmed_alias is computed, not stored", func(tb *ModelIdentityTable) { tb.Entries[0].State = "confirmed_alias" }, "not stored"},
		{"duplicate label", func(tb *ModelIdentityTable) {
			second := tb.Entries[0]
			second.ID = "fixture.other"
			second.Intervals = nil
			second.Intervals = []ModelIdentityInterval{}
			tb.Entries = append(tb.Entries, second)
		}, "duplicate label"},
		{"duplicate entry id", func(tb *ModelIdentityTable) {
			second := tb.Entries[0]
			second.Label = "fixture-other"
			second.Intervals = []ModelIdentityInterval{}
			tb.Entries = append(tb.Entries, second)
		}, "duplicate entry id"},
		{"duplicate interval id across entries", func(tb *ModelIdentityTable) {
			second := tb.Entries[0]
			second.ID, second.Label = "fixture.other", "fixture-other"
			tb.Entries = append(tb.Entries, second)
		}, "duplicate interval id"},
		{"entry source with a plain-HTTP URL", func(tb *ModelIdentityTable) { tb.Entries[0].Sources[0].URL = "http://example.invalid/code" }, "HTTPS"},
		{"source URL without a hostname", func(tb *ModelIdentityTable) { tb.Entries[0].Sources[0].URL = "https://:443/code" }, "requires an HTTPS URL"},
		{"source URL with userinfo", func(tb *ModelIdentityTable) { tb.Entries[0].Sources[0].URL = "https://fixture@example.invalid/code" }, "requires an HTTPS URL"},
		{"source without a revision", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].Sources[0].Revision = "" }, "fixed revision"},
		{"source revision with leading whitespace", func(tb *ModelIdentityTable) { tb.Entries[0].Sources[0].Revision = " fixture" }, "fixed revision"},
		{"source revision with trailing whitespace", func(tb *ModelIdentityTable) { tb.Entries[0].Sources[0].Revision = "fixture " }, "fixed revision"},
		{"source with a bad verification date", func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].Sources[0].VerifiedOn = "yesterday" }, "verification date"},
		{"source of an unknown kind", func(tb *ModelIdentityTable) { tb.Entries[0].Sources[0].Kind = "rumor" }, "unknown kind"},
		{"no entries", func(tb *ModelIdentityTable) { tb.Entries = nil }, "no entries"},
		{"unsupported schema version", func(tb *ModelIdentityTable) { tb.SchemaVersion = 2 }, "schema_version"},
		{"digest does not match", func(tb *ModelIdentityTable) { tb.Digest = strings.Repeat("0", 64) }, "does not match"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			table := identityFixtureTable()
			tc.mutate(&table)
			_, err := DecodeModelIdentities(marshalIdentityTable(t, table))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func TestModelIdentityDocumentShapeRejects(t *testing.T) {
	good := string(marshalIdentityTable(t, identityFixtureTable()))
	cases := []struct{ name, document, want string }{
		{"public statement carrying interval fields", strings.Replace(good,
			`"quote":"background only"`, `"quote":"background only","resolves_to":"gpt-5.4","from":"2026-08-12T00:00:00Z"`, 1), "unknown field"},
		{"interval-derivation field on an entry", strings.Replace(good, `"intervals":`, `"derive_intervals_from":"public_statements","intervals":`, 1), "unknown field"},
		{"exclusion field on a scope", strings.Replace(good, `"include_channels"`, `"exclude_channels":["third_party"],"include_channels"`, 1), "unknown field"},
		{"duplicate key", strings.Replace(good, `"schema_version":1`, `"schema_version":1,"schema_version":1`, 1), "duplicate"},
		{"trailing data", good + `{}`, "unexpected data"},
		{"missing intervals array", strings.Replace(good, `"intervals":[`, `"not_intervals":[`, 1), "unknown field"},
		{"not json", `entries`, "invalid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.document == good {
				t.Fatal("document was not altered")
			}
			if _, err := DecodeModelIdentities([]byte(tc.document)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
	// A null or absent array is not the same as an empty one.
	missing := identityFixtureTable()
	missing.Entries[0].Intervals = nil
	if _, err := DecodeModelIdentities(marshalIdentityTable(t, missing)); err == nil || !strings.Contains(err.Error(), "must be present") {
		t.Fatalf("null intervals accepted: %v", err)
	}
}

func TestModelIdentityDigestIsNormalized(t *testing.T) {
	base, err := DecodeModelIdentities(marshalIdentityTable(t, identityFixtureTable()))
	if err != nil {
		t.Fatal(err)
	}
	reordered := identityFixtureTable()
	reordered.Entries[0].Intervals[0].Scope.IncludeChannels = []string{"enterprise_usd", "api_key", "personal_subscription"}
	again := identityFixtureTable()
	again.Entries[0].Intervals[0].Scope.IncludeChannels = []string{"api_key", "personal_subscription", "enterprise_usd"}
	a, err := DecodeModelIdentities(marshalIdentityTable(t, reordered))
	if err != nil {
		t.Fatal(err)
	}
	b, err := DecodeModelIdentities(marshalIdentityTable(t, again))
	if err != nil {
		t.Fatal(err)
	}
	if a.Digest != b.Digest || a.Digest == base.Digest {
		t.Fatalf("channel order must not change the digest: %s %s (single channel %s)", a.Digest, b.Digest, base.Digest)
	}
	want := []string{"api_key", "personal_subscription", "enterprise_usd"}
	if got := a.Entries[0].Intervals[0].Scope.IncludeChannels; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("channels = %v, want the fixed order %v", got, want)
	}

	// The same instants written with other offsets, and entries listed in a
	// different order, normalize to the same table.
	offset := identityFixtureTable()
	offset.Entries[0].Intervals[0].From = "2026-08-12T08:00:00+08:00"
	offset.Entries[0].Intervals[0].To = "2026-08-18T14:00:00+08:00"
	o, err := DecodeModelIdentities(marshalIdentityTable(t, offset))
	if err != nil || o.Digest != base.Digest {
		t.Fatalf("equivalent instants changed the digest: %v %v", o.Digest, err)
	}
	two := identityFixtureTable()
	extra := two.Entries[0]
	extra.ID, extra.Label = "fixture.zz-other", "fixture-other"
	extra.Intervals = []ModelIdentityInterval{}
	two.Entries = append(two.Entries, extra)
	swapped := two
	swapped.Entries = []ModelIdentityEntry{two.Entries[1], two.Entries[0]}
	x, err := DecodeModelIdentities(marshalIdentityTable(t, two))
	if err != nil {
		t.Fatal(err)
	}
	y, err := DecodeModelIdentities(marshalIdentityTable(t, swapped))
	if err != nil || x.Digest != y.Digest {
		t.Fatalf("entry order changed the digest: %s vs %s, %v", x.Digest, y.Digest, err)
	}

	// Every content field is covered.
	for name, mutate := range map[string]func(*ModelIdentityTable){
		"note":      func(tb *ModelIdentityTable) { tb.Entries[0].Note = "changed" },
		"statement": func(tb *ModelIdentityTable) { tb.Entries[0].PublicStatements[0].Quote = "changed" },
		"resolves":  func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].ResolvesTo = "gpt-5.5" },
		"window":    func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].To = "2026-08-18T06:00:01Z" },
		"scope": func(tb *ModelIdentityTable) {
			tb.Entries[0].Intervals[0].Scope.IncludeChannels = []string{"personal_subscription"}
		},
		"quote": func(tb *ModelIdentityTable) { tb.Entries[0].Intervals[0].Sources[0].Quote = "changed" },
		"state": func(tb *ModelIdentityTable) { tb.Entries[0].State = "experimental" },
	} {
		table := identityFixtureTable()
		mutate(&table)
		got, err := DecodeModelIdentities(marshalIdentityTable(t, table))
		if err != nil || got.Digest == base.Digest {
			t.Fatalf("%s does not reach the digest (%v)", name, err)
		}
	}

	// A stated digest that matches loads; the strict path accepts it.
	table := identityFixtureTable()
	table.Digest = base.Digest
	if _, err := decodeModelIdentities(marshalIdentityTable(t, table), true); err != nil {
		t.Fatalf("matching digest rejected: %v", err)
	}
}

func TestModelIdentityInjectionChangesPricingIdentityOnly(t *testing.T) {
	ctx := context.Background()
	compiled, err := bundledModelsDev()
	if err != nil {
		t.Fatal(err)
	}
	builtin, err := builtinModelIdentities()
	if err != nil {
		t.Fatal(err)
	}
	version, err := CompiledPricingVersion()
	if err != nil {
		t.Fatal(err)
	}
	if want := compiled.Version + ";identities=" + builtin.Digest; version != want {
		t.Fatalf("CompiledPricingVersion() = %q, want %q", version, want)
	}
	service := New(openPricingTestStore(t, t.TempDir()), "")
	baseline, err := service.PriceInvocations(ctx, InvocationPricingFilter{})
	if err != nil || baseline.RuleSet == "" {
		t.Fatalf("baseline = %+v, %v", baseline, err)
	}

	versions, ruleSets := map[string]bool{}, map[string]bool{}
	for _, label := range []string{"A", "B"} {
		table := identityFixtureTable()
		if label == "B" {
			table.Entries[0].Intervals[0].ResolvesTo = "gpt-5.5"
		}
		raw := marshalIdentityTable(t, table)
		fixture, err := DecodeModelIdentities(raw)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(label, func(t *testing.T) {
			InjectModelIdentitiesForTest(t, raw)
			injected, err := CurrentModelIdentities()
			if err != nil || injected.Digest != fixture.Digest {
				t.Fatalf("effective table = %s, %v", injected.Digest, err)
			}
			got, err := CompiledPricingVersion()
			if err != nil || got == version || got != compiled.Version+";identities="+fixture.Digest {
				t.Fatalf("CompiledPricingVersion() = %q, %v (built-in %q)", got, err, version)
			}
			if !strings.HasPrefix(got, compiled.Version+";") {
				t.Fatalf("the built-in price catalog version must stay the prefix: %q", got)
			}
			after, err := service.PriceInvocations(ctx, InvocationPricingFilter{})
			if err != nil || after.RuleSet == baseline.RuleSet {
				t.Fatalf("RuleSet did not change with the identity table: %q vs %q, %v", after.RuleSet, baseline.RuleSet, err)
			}
			if again, _ := bundledModelsDev(); again.Version != compiled.Version {
				t.Fatalf("injection changed the built-in catalog version: %q", again.Version)
			}
			versions[got], ruleSets[after.RuleSet] = true, true
		})
	}
	if len(versions) != 2 || len(ruleSets) != 2 {
		t.Fatalf("two fixture tables share an identity: versions %v, rule sets %v", versions, ruleSets)
	}
	// Both injections ended with the test: the built-in table is back.
	if restored, err := CompiledPricingVersion(); err != nil || restored != version {
		t.Fatalf("injection leaked past its test: %q, %v", restored, err)
	}
	if after, err := service.PriceInvocations(ctx, InvocationPricingFilter{}); err != nil || after.RuleSet != baseline.RuleSet {
		t.Fatalf("RuleSet not restored: %q vs %q, %v", after.RuleSet, baseline.RuleSet, err)
	}
}

func TestModelIdentityInjectionIsScopedToTheTest(t *testing.T) {
	builtin, err := builtinModelIdentities()
	if err != nil {
		t.Fatal(err)
	}
	fake := &recordingTB{}
	InjectModelIdentitiesForTest(fake, marshalIdentityTable(t, identityFixtureTable()))
	if fake.fatal != "" || len(fake.cleanups) != 1 {
		t.Fatalf("injection = %+v", fake)
	}
	if current, _ := CurrentModelIdentities(); current.Digest == builtin.Digest {
		t.Fatal("injection did not take effect")
	}
	fake.runCleanups()
	if current, _ := CurrentModelIdentities(); current.Digest != builtin.Digest {
		t.Fatal("cleanup did not restore the built-in table")
	}

	// An invalid fixture fails the test instead of installing anything.
	bad := &recordingTB{}
	table := identityFixtureTable()
	table.Entries[0].Intervals[0].Scope.IncludeChannels = []string{"third_party"}
	InjectModelIdentitiesForTest(bad, marshalIdentityTable(t, table))
	if !strings.Contains(bad.fatal, "third_party") || len(bad.cleanups) != 0 {
		t.Fatalf("invalid fixture handling = %+v", bad)
	}
	if current, _ := CurrentModelIdentities(); current.Digest != builtin.Digest {
		t.Fatal("an invalid fixture was installed")
	}

	// Nested injections restore in order.
	first, second := &recordingTB{}, &recordingTB{}
	InjectModelIdentitiesForTest(first, marshalIdentityTable(t, identityFixtureTable()))
	firstDigest, _ := ModelIdentitiesDigest()
	other := identityFixtureTable()
	other.Entries[0].Note = "second"
	InjectModelIdentitiesForTest(second, marshalIdentityTable(t, other))
	secondDigest, _ := ModelIdentitiesDigest()
	second.runCleanups()
	if back, _ := ModelIdentitiesDigest(); back != firstDigest || secondDigest == firstDigest {
		t.Fatalf("nested restore = %s, want %s", back, firstDigest)
	}
	first.runCleanups()
	if back, _ := ModelIdentitiesDigest(); back != builtin.Digest {
		t.Fatal("outer restore did not return to the built-in table")
	}
}

func TestModelIdentityInjectionRefusesOutsideATestBinary(t *testing.T) {
	previous := modelIdentityInTestBinary
	modelIdentityInTestBinary = func() bool { return false }
	defer func() { modelIdentityInTestBinary = previous }()
	builtin, _ := builtinModelIdentities()
	defer func() {
		if recover() == nil {
			t.Fatal("injection outside a test binary did not panic")
		}
		if current, _ := CurrentModelIdentities(); current.Digest != builtin.Digest {
			t.Fatal("a refused injection changed the table")
		}
	}()
	InjectModelIdentitiesForTest(&recordingTB{}, marshalIdentityTable(t, identityFixtureTable()))
}

func TestModelIdentityInjectionRefusesParallelTests(t *testing.T) {
	const probe = "AGENTDECK_TEST_MODEL_IDENTITIES_PARALLEL_CASE"
	const reached = "reached the parallel conflict"
	if mode := os.Getenv(probe); mode != "" {
		document := marshalIdentityTable(t, identityFixtureTable())
		rejectInjection := func(t *testing.T) {
			defer func() {
				if injectedModelIdentities.Load() != nil {
					t.Error("rejected injection changed the effective table")
				}
			}()
			t.Log(reached)
			InjectModelIdentitiesForTest(t, document)
		}
		switch mode {
		case "parallel":
			t.Parallel()
			rejectInjection(t)
		case "parallel-ancestor":
			t.Parallel()
			t.Run("serial-child", rejectInjection)
		case "parallel-after-injection":
			InjectModelIdentitiesForTest(t, document)
			if injectedModelIdentities.Load() == nil {
				t.Fatal("serial injection did not install the fixture")
			}
			t.Log(reached)
			t.Parallel()
		default:
			t.Fatalf("unknown probe %q", mode)
		}
		return
	}

	for _, mode := range []string{"parallel", "parallel-ancestor", "parallel-after-injection"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestModelIdentityInjectionRefusesParallelTests$", "-test.parallel=2", "-test.v")
			cmd.Env = append(os.Environ(), probe+"="+mode)
			output, err := cmd.CombinedOutput()
			text := string(output)
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 2 ||
				!strings.Contains(text, reached) || !strings.Contains(text, "panic: testing: ") ||
				!strings.Contains(text, "can not use t.Parallel") ||
				strings.Contains(text, "rejected injection changed the effective table") {
				t.Fatalf("want the testing parallel guard without a leaked fixture; got %v:\n%s", err, text)
			}
		})
	}
}

// The fixture entry points must stay unreachable from production code: the
// exported one may be defined only in model_identity.go and called from tests,
// and the unexported setter only from the declaring file and the build-tagged
// acceptance entry.
func TestModelIdentityInjectionIsNotReachableFromProductionCode(t *testing.T) {
	const root = "../.."
	const implementation = "internal/usage/model_identity.go"
	const acceptance = "internal/usage/acceptance_pricing.go"
	checked, implementationSetters := 0, 0
	err := fs.WalkDir(os.DirFS(root), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "vendor", ".git", "node_modules", ".build":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		sourcePath := filepath.Join(root, filepath.FromSlash(path))
		file, err := parser.ParseFile(token.NewFileSet(), sourcePath, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		checked++
		if path == acceptance {
			if err := checkIdentityAcceptanceBuildTag(sourcePath, file); err != nil {
				t.Error(err)
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			id, ok := node.(*ast.Ident)
			if !ok {
				return true
			}
			switch id.Name {
			case "InjectModelIdentitiesForTest":
				if path != implementation {
					t.Errorf("%s references the test-only injection entry", path)
				}
			case "setModelIdentities":
				switch path {
				case implementation:
					implementationSetters++
				case acceptance:
					// The build constraint was checked above.
				default:
					t.Errorf("%s references the unexported table setter", path)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 100 {
		t.Fatalf("scanned only %d source files; the walk is not covering the repository", checked)
	}
	if implementationSetters != 2 {
		t.Fatalf("setModelIdentities occurs %d times in %s, want 2 (definition and test entry)", implementationSetters, implementation)
	}
}

func checkIdentityAcceptanceBuildTag(path string, file *ast.File) error {
	// Require the exact opt-in expression: a constraint that also matches
	// another OS or tag must not make this entry part of a default build.
	const directive = "//go:build pricingacceptance"
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if comment.End() < file.Package && strings.TrimSpace(comment.Text) == directive {
				ctx := build.Default
				ctx.BuildTags = nil
				withoutTag, err := ctx.MatchFile(filepath.Dir(path), filepath.Base(path))
				if err != nil {
					return err
				}
				ctx.BuildTags = []string{"pricingacceptance"}
				withTag, err := ctx.MatchFile(filepath.Dir(path), filepath.Base(path))
				if err != nil {
					return err
				}
				if !withoutTag && withTag {
					return nil
				}
			}
		}
	}
	return fmt.Errorf("%s requires %s to be excluded from the default build", path, directive)
}
