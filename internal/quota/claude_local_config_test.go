package quota

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const sampleClaudeConfig = "testdata/claude-config-2.1.332.sample.json"

func useDefaultClaudeConfigDir(t *testing.T) {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}
}

func writeClaudeConfig(t *testing.T, home string, data []byte) string {
	t.Helper()
	path := filepath.Join(home, ".claude.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadClaudeLocalConfigLocationAndLimit(t *testing.T) {
	useDefaultClaudeConfigDir(t)
	home, custom := t.TempDir(), t.TempDir()
	if _, err := readClaudeLocalConfig(home); !errors.Is(err, errClaudeLocalConfigUnavailable) {
		t.Fatal("missing file should be unavailable", err)
	}
	minimal := []byte(`{"oauthAccount":{}}`)
	limit := append(minimal, bytes.Repeat([]byte{' '}, maxClaudeConfigSize-len(minimal))...)
	path := writeClaudeConfig(t, home, limit)
	writeClaudeConfig(t, custom, minimal)
	if _, err := readClaudeLocalConfig(home); err != nil {
		t.Fatal("8 MiB file in injected home should be accepted", err)
	}
	for _, dir := range []string{custom, ""} {
		t.Setenv("CLAUDE_CONFIG_DIR", dir)
		if _, err := readClaudeLocalConfig(home); !errors.Is(err, errClaudeLocalConfigUnavailable) {
			t.Fatal("G2 must disable the file source when CLAUDE_CONFIG_DIR is set", err)
		}
	}
	if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, maxClaudeConfigSize+1); err != nil {
		t.Fatal(err)
	}
	if _, err := readClaudeLocalConfig(home); !errors.Is(err, errClaudeLocalConfigUnavailable) {
		t.Fatal("file over 8 MiB should be unavailable", err)
	}
	if os.Geteuid() != 0 {
		writeClaudeConfig(t, home, minimal)
		if err := os.Chmod(path, 0000); err != nil {
			t.Fatal(err)
		}
		if _, err := readClaudeLocalConfig(home); !errors.Is(err, errClaudeLocalConfigUnavailable) {
			t.Fatal("unreadable file should be unavailable", err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := readClaudeLocalConfig(home); !errors.Is(err, errClaudeLocalConfigUnavailable) {
		t.Fatal("non-regular file should be unavailable", err)
	}
}

func TestClaudeLocalConfigSample(t *testing.T) {
	data, err := os.ReadFile(sampleClaudeConfig)
	if err != nil {
		t.Fatal(err)
	}
	config, err := decodeClaudeLocalConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if config.account == nil || config.usage == nil {
		t.Fatal("expected a usable account and matching cache")
	}
	u := config.usage
	if u.FetchedAtMS != 1795708800000 || u.FiveHour == nil || u.FiveHour.Utilization == nil ||
		*u.FiveHour.Utilization != 13 || u.FiveHour.ResetsAt != "2026-11-26T17:00:00.439222+00:00" ||
		u.SevenDay == nil || u.SevenDay.Utilization == nil || *u.SevenDay.Utilization != 24 {
		t.Fatal("shared windows or fetchedAtMs were not decoded")
	}
	if len(u.Limits) != 3 || u.Limits[2].Kind != "weekly_scoped" || u.Limits[2].Scope.Model.DisplayName != "Fable" ||
		u.Limits[2].Percent == nil || *u.Limits[2].Percent != 7 || u.Limits[2].ResetsAt != "2026-11-30T17:00:00+00:00" {
		t.Fatal("scoped Fable window was not decoded")
	}

	single, err := decodeClaudeLocalConfig(strings.NewReader(`{"oauthAccount":{"accountUuid":"account"},
		"cachedUsageUtilization":{"accountUuid":"account","utilization":{"five_hour":{"utilization":13.5},"seven_day":null}}}`))
	if err != nil || single.usage == nil || single.usage.FiveHour == nil ||
		single.usage.FiveHour.Utilization == nil || *single.usage.FiveHour.Utilization != 13.5 ||
		single.usage.SevenDay != nil || single.usage.Limits != nil {
		t.Fatal("null or missing windows discarded a valid window", err)
	}
}

func TestClaudeLocalConfigStructureAndCacheAccount(t *testing.T) {
	const account = `"oauthAccount":{"accountUuid":"account"}`
	matchingCache := func(data string) string {
		return `"cachedUsageUtilization":{"fetchedAtMs":123,"accountUuid":"account","utilization":` + data + `}`
	}
	for _, tc := range []struct {
		name, body  string
		unavailable bool
		account     bool
		usage       bool
	}{
		{name: "missing-both", body: `{"unrelated":{}}`, unavailable: true},
		{name: "null-both", body: `{"oauthAccount":null,"cachedUsageUtilization":null}`, unavailable: true},
		{name: "non-object", body: `[]`, unavailable: true},
		{name: "malformed-ignored-value", body: `{` + account + `,"unrelated":[1,]}`, unavailable: true},
		{name: "trailing", body: `{` + account + `} true`, unavailable: true},
		{name: "malformed-cache-value", body: `{` + account + `,"cachedUsageUtilization":{"fetchedAtMs":}}`, unavailable: true},
		{name: "known-wrong-type", body: `{` + account + `,` + matchingCache(`{"five_hour":0}`) + `}`, account: true},
		{name: "text-utilization", body: `{` + account + `,` + matchingCache(`{"five_hour":{"utilization":"13"}}`) + `}`, account: true},
		{name: "text-percent", body: `{` + account + `,` + matchingCache(`{"limits":[{"kind":"weekly_scoped","percent":"7"}]}`) + `}`, account: true},
		{name: "fractional-fetched-at", body: `{` + account + `,"cachedUsageUtilization":{"fetchedAtMs":1.5,"accountUuid":"account","utilization":{}}}`, account: true},
		{name: "utilization-not-object", body: `{` + account + `,` + matchingCache(`[1,2]`) + `}`, account: true},
		{name: "cache-not-object", body: `{` + account + `,"cachedUsageUtilization":[{"accountUuid":"account"}]}`, account: true},
		{name: "duplicate-cache-field", body: `{` + account + `,"cachedUsageUtilization":{"accountUuid":"account","accountUuid":"account","fetchedAtMs":123}}`, account: true},
		{name: "duplicate-account", body: `{` + account + `,"oauthAccount":{}}`, unavailable: true},
		{name: "cache-absent", body: `{` + account + `}`, account: true},
		{name: "account-absent", body: `{` + matchingCache(`{"five_hour":{}}`) + `}`},
		{name: "cache-account-mismatch", body: `{` + account + `,"cachedUsageUtilization":{"accountUuid":"other","fetchedAtMs":123,"utilization":{"five_hour":{}}}}`, account: true},
		{name: "empty-uuids", body: `{"oauthAccount":{},"cachedUsageUtilization":{"fetchedAtMs":123}}`, account: true},
		{name: "windows-absent", body: `{` + account + `,` + matchingCache(`{}`) + `}`, account: true, usage: true},
		{name: "windows-null", body: `{` + account + `,` + matchingCache(`{"five_hour":null,"seven_day":null,"limits":null}`) + `}`, account: true, usage: true},
		{name: "ignored-keys", body: `{` + account + `,"projects":{"oauthAccount":["ignore",{"inner":1e10000}]},` +
			matchingCache(`{"seven_day_sonnet":{"utilization":9},"FIVE_HOUR":42}`) + `}`, account: true, usage: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, err := decodeClaudeLocalConfig(strings.NewReader(tc.body))
			if tc.unavailable {
				if config != nil || err != errClaudeLocalConfigUnavailable {
					t.Fatal("not classified as an unavailable local source", err)
				}
				return
			}
			if err != nil || (config.account != nil) != tc.account || (config.usage != nil) != tc.usage {
				t.Fatal("wrong account or cache availability", err)
			}
			if tc.usage && (config.usage.FetchedAtMS != 123 ||
				config.usage.FiveHour != nil || config.usage.SevenDay != nil || config.usage.Limits != nil) {
				t.Fatal("missing, null, or ignored windows affected the parsed cache")
			}
		})
	}
}

func TestClaudeLocalConfigCacheAndForceReread(t *testing.T) {
	useDefaultClaudeConfigDir(t)
	home, otherHome := t.TempDir(), t.TempDir()
	stamp := time.Unix(123456789, 0)
	write := func(home, org string, modified time.Time) {
		t.Helper()
		path := writeClaudeConfig(t, home, []byte(`{"oauthAccount":{"organizationUuid":"`+org+`"}}`))
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	check := func(read func(string) (*claudeLocalConfig, error), home, want string) {
		t.Helper()
		got, err := read(home)
		if err != nil || got.account == nil || got.account.organizationUUID != want {
			t.Fatal("wrong cached result", err)
		}
	}
	write(home, "original", stamp)
	check(readClaudeLocalConfig, home, "original")
	write(home, "replaced", stamp)
	check(readClaudeLocalConfig, home, "original") // same size AND mtime
	check(rereadClaudeLocalConfig, home, "replaced")
	check(readClaudeLocalConfig, home, "replaced")
	write(home, "mtime-ok", stamp.Add(time.Second))
	check(readClaudeLocalConfig, home, "mtime-ok")
	write(home, "size-changed", stamp.Add(time.Second))
	check(readClaudeLocalConfig, home, "size-changed")
	write(otherHome, "another-home", stamp.Add(time.Second))
	check(readClaudeLocalConfig, otherHome, "another-home")
}

func TestClaudeLocalConfigPlanProjection(t *testing.T) {
	const organization = claudeOrganizationTypeField
	const tier = claudeOrganizationRateLimitTierField
	for _, tc := range []struct {
		name, typ, rate string
		want            PlanDisplay
	}{
		{"mapped", "claude_max", "default_claude_max_5x", PlanDisplay{
			State: PlanKnown, Basis: PlanBasisMapping, Name: "Claude Max 5x", ShortName: "Max 5x",
			Raw: []PlanRaw{{organization, "claude_max"}, {tier, "default_claude_max_5x"}},
		}},
		{"two other values", "claude_other", "tier_other", PlanDisplay{
			State: PlanRawOnly, Basis: PlanBasisRaw, Name: "claude_other", ShortName: "claude_other",
			Raw: []PlanRaw{{organization, "claude_other"}, {tier, "tier_other"}},
		}},
		{"one value", "", "tier_other", PlanDisplay{
			State: PlanRawOnly, Basis: PlanBasisRaw, Name: "tier_other", ShortName: "tier_other",
			Raw: []PlanRaw{{tier, "tier_other"}},
		}},
		{"empty", "", "", PlanDisplay{State: PlanMissing, Reason: PlanNotReported, Raw: []PlanRaw{}}},
		{"unsafe", "claude_max", "unsafe plan sentinel", PlanDisplay{State: PlanMissing, Reason: PlanUnsafeValue, Raw: []PlanRaw{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := PlanSourceClaudeLocalConfig
			sources := PlanSources{
				organizationType:          sanitizeIdentityPlan(tc.typ, nil),
				organizationRateLimitTier: sanitizeIdentityPlan(tc.rate, nil),
			}
			stored, err := encodePlanSources(source, sources)
			if err != nil || strings.Contains(stored, "unsafe plan sentinel") {
				t.Fatal("could not safely encode v2 plan sources", err)
			}
			decoded, err := decodePlanSources(stored)
			if err != nil {
				t.Fatal(err)
			}
			got := ProjectPlan(source, decoded)
			tc.want.Source = source
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("projected plan %+v, want %+v", got, tc.want)
			}
		})
	}
}
