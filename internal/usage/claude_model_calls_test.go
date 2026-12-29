package usage

import (
	"bytes"
	"fmt"
	"maps"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
)

const (
	claudeCallFixtureSession = "fixture-session"
	claudeCallFixtureAt      = "2001-01-03T01:04:05.123456789Z"
	claudeCallFixtureUsage   = `{"input_tokens":2,"output_tokens":3,"cache_read_input_tokens":5,"cache_creation_input_tokens":7}`
)

func readClaudeModelCallFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/claude-compact/" + name + ".jsonl.record")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func claudeCallTestSend(id, model string) string {
	return fmt.Sprintf(`{"type":"attachment","uuid":%q,"sessionId":"fixture-session","attachment":{"type":"model_call","source":"compact","sent":{"model":%q}}}`+"\n", id, model)
}

func claudeCallTestReturn(parent, request, usage, at string) string {
	return fmt.Sprintf(`{"type":"attachment","parentUuid":%q,"sessionId":"fixture-session","timestamp":%q,"attachment":{"type":"model_call","source":"compact","came":{"isAnswered":true,"requestId":%q,"usage":%s}}}`+"\n", parent, at, request, usage)
}

func claudeCallTestTokens(input, output, read, creation int64) map[string]int64 {
	return map[string]int64{
		"input_tokens": input, "output_tokens": output,
		"cache_read_tokens": read, "cache_creation_tokens": creation,
	}
}

func assertClaudeCallCounts(t *testing.T, got, want claudeModelCallCounts, ignored, unsupported int) {
	t.Helper()
	if got != want || got.ignoredNonUsage() != ignored || got.unsupportedUsage() != unsupported {
		t.Fatalf("counts = %+v (ignored=%d unsupported=%d), want %+v (ignored=%d unsupported=%d)",
			got, got.ignoredNonUsage(), got.unsupportedUsage(), want, ignored, unsupported)
	}
}

func TestClaudeModelCallPairingAndMalformed(t *testing.T) {
	input := readClaudeModelCallFixture(t, "pairing")
	// Exercise CRLF offsets and a last line without a newline.
	input = bytes.ReplaceAll(bytes.TrimSuffix(input, []byte("\n")), []byte("\n"), []byte("\r\n"))
	got, _, counts := parseClaudeModelCalls(input, claudeCallFixtureSession)
	assertClaudeCallCounts(t, counts, claudeModelCallCounts{
		Malformed: 4, NonModelCall: 2, Unprovable: 2, Candidate: 2,
	}, 2, 2)
	if len(got) != 2 {
		t.Fatalf("got %d candidates, want 2", len(got))
	}
	want := []struct {
		id, model, timestamp string
		offset               int
		tokens               map[string]int64
	}{
		{"req-second", "fixture-other-model", claudeCallFixtureAt, bytes.Index(input, []byte(`{"type":"attachment","parentUuid":"second","sessionId":"fixture-session","timestamp":"2001-01-02T23:`)), claudeCallTestTokens(2, 3, 5, 7)},
		{"req-first", "fixture-model", "2001-01-03T02:03:04Z", bytes.LastIndex(input, []byte(`{"type":"attachment","parentUuid":"first"`)), claudeCallTestTokens(2, 11, 5, 7)},
	}
	for i, event := range got {
		w := want[i]
		if w.offset <= 0 || event.EventID != w.id || event.EventAt != w.timestamp || event.SourceOffset != int64(w.offset) ||
			event.SessionID != claudeCallFixtureSession || event.Model != w.model || event.Client != "claude" ||
			event.TurnIndex != 0 || event.Key != "" || event.SourcePath != "" || !maps.Equal(event.Tokens, w.tokens) {
			t.Errorf("candidate %d = %+v, want request %q at %q offset %d tokens %v", i, event, w.id, w.timestamp, w.offset, w.tokens)
		}
	}
}

func TestClaudeModelCallEligibility(t *testing.T) {
	const foreign = "fixture-foreign"
	send := claudeCallTestSend("sent", "fixture-model")
	returned := claudeCallTestReturn("sent", "req", claudeCallFixtureUsage, claudeCallFixtureAt)
	unsupported := claudeModelCallCounts{Unprovable: 1}
	testCases := []struct {
		name, record, directory string
		want                    claudeModelCallCounts
		ignored, unsupported    int
	}{
		{"Unpaired", claudeCallTestSend("another", "fixture-model") + returned, claudeCallFixtureSession, unsupported, 0, 1},
		{"MissingParent", send + strings.Replace(returned, `"parentUuid":"sent",`, "", 1), claudeCallFixtureSession, unsupported, 0, 1},
		{"MissingSendUUID", strings.Replace(send, `"uuid":"sent",`, "", 1) + returned, claudeCallFixtureSession, unsupported, 0, 1},
		{"ReturnBeforeSend", returned + send, claudeCallFixtureSession, unsupported, 0, 1},
		{"DuplicateSend", send + send + returned, claudeCallFixtureSession, unsupported, 0, 1},
		{"DuplicateSendAfterReturn", send + returned + send, claudeCallFixtureSession, unsupported, 0, 1},
		{"Unanswered", send + strings.Replace(returned, `"isAnswered":true`, `"isAnswered":false`, 1), claudeCallFixtureSession, unsupported, 0, 1},
		{"MissingAnswered", send + strings.Replace(returned, `"isAnswered":true,`, "", 1), claudeCallFixtureSession, unsupported, 0, 1},
		{"MissingRequestID", send + strings.Replace(returned, `"requestId":"req",`, "", 1), claudeCallFixtureSession, unsupported, 0, 1},
		{"EmptyModel", claudeCallTestSend("sent", "") + returned, claudeCallFixtureSession, unsupported, 0, 1},
		{"SyntheticModel", claudeCallTestSend("sent", "<synthetic>") + returned, claudeCallFixtureSession, unsupported, 0, 1},
		{"SentSessionMismatch", strings.Replace(send, claudeCallFixtureSession, foreign, 1) + returned, claudeCallFixtureSession, unsupported, 0, 1},
		{"ReturnSessionMismatch", send + returned, foreign, unsupported, 0, 1},
		{"EmptySession", strings.Replace(send+returned, claudeCallFixtureSession, "", 2), "", unsupported, 0, 1},
		{"NonCompactSend", strings.Replace(send, `"compact"`, `"recap"`, 1) + returned, claudeCallFixtureSession, unsupported, 0, 1},
		{"NonCompactWithUsage", send + strings.Replace(returned, `"compact"`, `"recap"`, 1), claudeCallFixtureSession, claudeModelCallCounts{UnsupportedSource: 1}, 0, 1},
		{"NonCompactWithoutUsage", send + strings.Replace(strings.Replace(returned, `"compact"`, `"recap"`, 1), `,"usage":`+claudeCallFixtureUsage, "", 1), claudeCallFixtureSession, claudeModelCallCounts{NoUsage: 1}, 1, 0},
		{"CompactWithoutUsage", send + strings.Replace(returned, `,"usage":`+claudeCallFixtureUsage, "", 1), claudeCallFixtureSession, claudeModelCallCounts{NoUsage: 1}, 1, 0},
		{"NullUsage", send + claudeCallTestReturn("sent", "req", "null", claudeCallFixtureAt), claudeCallFixtureSession, claudeModelCallCounts{NoUsage: 1}, 1, 0},
		{"NonObjectUsage", send + claudeCallTestReturn("sent", "req", "[]", claudeCallFixtureAt), claudeCallFixtureSession, unsupported, 0, 1},
		{"Zero", send + claudeCallTestReturn("sent", "req", `{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}`, claudeCallFixtureAt), claudeCallFixtureSession, claudeModelCallCounts{Zero: 1}, 1, 0},
		{"SplitOnlyZero", send + claudeCallTestReturn("sent", "req", `{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_1h_input_tokens":5}}`, claudeCallFixtureAt), claudeCallFixtureSession, claudeModelCallCounts{Zero: 1}, 1, 0},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, counts := parseClaudeModelCalls([]byte(tc.record), tc.directory)
			assertClaudeCallCounts(t, counts, tc.want, tc.ignored, tc.unsupported)
			if len(got) != 0 {
				t.Fatalf("got %d candidates, want 0", len(got))
			}
		})
	}
}

func TestClaudeModelCallTokenValidation(t *testing.T) {
	withSplit := func(split string) string {
		return strings.TrimSuffix(claudeCallFixtureUsage, "}") + `,"cache_creation":` + split + "}"
	}
	changeInput := func(value string) string {
		return strings.Replace(claudeCallFixtureUsage, `"input_tokens":2`, `"input_tokens":`+value, 1)
	}
	for _, tc := range []struct {
		name, usage string
		want        map[string]int64
	}{
		{"MissingInput", strings.Replace(claudeCallFixtureUsage, `"input_tokens":2,`, "", 1), nil},
		{"MissingOutput", strings.Replace(claudeCallFixtureUsage, `"output_tokens":3,`, "", 1), nil},
		{"MissingCacheRead", strings.Replace(claudeCallFixtureUsage, `"cache_read_input_tokens":5,`, "", 1), nil},
		{"MissingCacheCreation", strings.Replace(claudeCallFixtureUsage, `,"cache_creation_input_tokens":7`, "", 1), nil},
		{"Negative", changeInput("-2"), nil},
		{"Fraction", changeInput("2.5"), nil},
		{"RoundedFraction", changeInput("2.00000000000000001"), nil},
		{"NullCount", changeInput("null"), nil},
		{"StringCount", changeInput(`"2"`), nil},
		{"Overflow", changeInput("9223372036854775808"), nil},
		{"Negative5m", withSplit(`{"ephemeral_5m_input_tokens":-1}`), nil},
		{"Fraction1h", withSplit(`{"ephemeral_1h_input_tokens":1.5}`), nil},
		{"NullSplitCount", withSplit(`{"ephemeral_1h_input_tokens":null}`), nil},
		{"NullCacheCreation", withSplit("null"), claudeCallTestTokens(2, 3, 5, 7)},
		{"NonObjectSplit", withSplit("[]"), nil},
		{"ExactDecimal", changeInput("2.00e0"), claudeCallTestTokens(2, 3, 5, 7)},
		{"ExactLargeInteger", changeInput("9223372036854775807"), claudeCallTestTokens(math.MaxInt64, 3, 5, 7)},
		{"InputOnly", `{"input_tokens":2,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}`, claudeCallTestTokens(2, 0, 0, 0)},
		{"OutputOnly", `{"input_tokens":0,"output_tokens":3,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}`, claudeCallTestTokens(0, 3, 0, 0)},
		{"CacheReadOnly", `{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":5,"cache_creation_input_tokens":0}`, claudeCallTestTokens(0, 0, 5, 0)},
		{"CacheCreationOnly", `{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":7}`, claudeCallTestTokens(0, 0, 0, 7)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := claudeCallTestSend("fixture-sent", "fixture-model") + claudeCallTestReturn("fixture-sent", "req-test", tc.usage, claudeCallFixtureAt)
			got, _, counts := parseClaudeModelCalls([]byte(record), claudeCallFixtureSession)
			if tc.want == nil {
				assertClaudeCallCounts(t, counts, claudeModelCallCounts{Unprovable: 1}, 0, 1)
				if len(got) != 0 {
					t.Fatalf("got %d candidates, want 0", len(got))
				}
				return
			}
			assertClaudeCallCounts(t, counts, claudeModelCallCounts{Candidate: 1}, 0, 0)
			if len(got) != 1 || !maps.Equal(got[0].Tokens, tc.want) {
				t.Fatalf("candidates = %+v, want one with tokens %v", got, tc.want)
			}
			facts := got[0].Facts
			if facts == nil {
				t.Fatal("missing request facts")
			}
			if facts.CacheWrite5m != nil || facts.CacheWrite1h != nil {
				t.Errorf("cache write facts = %v and %v, want both absent", facts.CacheWrite5m, facts.CacheWrite1h)
			}
			for name, count := range map[string]*int64{
				"input_tokens": facts.InputTokens, "output_tokens": facts.OutputTokens,
				"cache_read_tokens": facts.CachedReadTokens, "cache_creation_tokens": facts.CacheWriteTokens,
			} {
				if tc.want[name] == 0 && (count == nil || *count != 0) {
					t.Errorf("fact %s = %v, want an observed zero", name, count)
				}
			}
		})
	}
}

func TestClaudeModelCallDeduplication(t *testing.T) {
	const split5m = `{"input_tokens":2,"output_tokens":3,"cache_read_input_tokens":5,"cache_creation_input_tokens":7,"cache_creation":{"ephemeral_5m_input_tokens":2}}`
	const split1h = `{"input_tokens":2,"output_tokens":3,"cache_read_input_tokens":5,"cache_creation_input_tokens":7,"cache_creation":{"ephemeral_1h_input_tokens":2}}`
	const splitZero = `{"input_tokens":2,"output_tokens":3,"cache_read_input_tokens":5,"cache_creation_input_tokens":7,"cache_creation":{"ephemeral_5m_input_tokens":0}}`
	const split1hZero = `{"input_tokens":2,"output_tokens":3,"cache_read_input_tokens":5,"cache_creation_input_tokens":7,"cache_creation":{"ephemeral_1h_input_tokens":0}}`
	const increased = `{"input_tokens":2,"output_tokens":4,"cache_read_input_tokens":5,"cache_creation_input_tokens":7}`
	const decreased = `{"input_tokens":1,"output_tokens":3,"cache_read_input_tokens":5,"cache_creation_input_tokens":7}`
	const otherTimeSameUTCDate = "2001-01-02T23:05:00-02:00"
	for _, tc := range []struct {
		name, firstUsage, nextUsage, nextModel, nextTime string
		ambiguous                                        bool
	}{
		{"SameValueSameUTCDay", claudeCallFixtureUsage, claudeCallFixtureUsage, "fixture-model", otherTimeSameUTCDate, false},
		{"SameValueWithSplit", split5m, split5m, "fixture-model", otherTimeSameUTCDate, false},
		{"IncreasingNoCorrection", claudeCallFixtureUsage, increased, "fixture-model", otherTimeSameUTCDate, true},
		{"DecreasingNoCorrection", claudeCallFixtureUsage, decreased, "fixture-model", otherTimeSameUTCDate, true},
		{"SameValueDifferentModel", claudeCallFixtureUsage, claudeCallFixtureUsage, "fixture-other", otherTimeSameUTCDate, true},
		{"IncreasingDifferentModel", claudeCallFixtureUsage, increased, "fixture-other", otherTimeSameUTCDate, true},
		{"DifferentSplit", split5m, split1h, "fixture-model", otherTimeSameUTCDate, true},
		{"AbsentVersusZeroSplit", claudeCallFixtureUsage, splitZero, "fixture-model", otherTimeSameUTCDate, true},
		{"AbsentVersusZero1hSplit", claudeCallFixtureUsage, split1hZero, "fixture-model", otherTimeSameUTCDate, true},
		{"DifferentUTCDay", claudeCallFixtureUsage, claudeCallFixtureUsage, "fixture-model", "2001-01-03T01:05:00+02:00", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sends := claudeCallTestSend("first", "fixture-model") + claudeCallTestSend("second", tc.nextModel)
			first := claudeCallTestReturn("first", "req", tc.firstUsage, claudeCallFixtureAt)
			next := claudeCallTestReturn("second", "req", tc.nextUsage, tc.nextTime)
			unrelated := claudeCallTestReturn("second", "unrelated", increased, claudeCallFixtureAt)
			got, _, counts := parseClaudeModelCalls([]byte(sends+first+next+first+unrelated), claudeCallFixtureSession)
			wantCounts, wantUnsupported := claudeModelCallCounts{Candidate: 2}, 0
			if tc.ambiguous {
				wantCounts, wantUnsupported = claudeModelCallCounts{Ambiguous: 1, Candidate: 1}, 1
			}
			assertClaudeCallCounts(t, counts, wantCounts, 0, wantUnsupported)
			if len(got) != wantCounts.Candidate {
				t.Fatalf("got %d candidates, want %d", len(got), wantCounts.Candidate)
			}
			last := got[len(got)-1]
			if last.EventID != "unrelated" || last.Model != tc.nextModel || !maps.Equal(last.Tokens, claudeCallTestTokens(2, 4, 5, 7)) {
				t.Errorf("unrelated request = %+v, want one independent call with output 4", last)
			}
			if !tc.ambiguous {
				wantTokens := claudeCallTestTokens(2, 3, 5, 7)
				if tc.firstUsage == split5m {
					wantTokens["cache_write_5m_tokens"] = 2
				}
				if got[0].EventAt != claudeCallFixtureAt || got[0].SourceOffset != int64(len(sends)) ||
					got[0].EventID != "req" || !maps.Equal(got[0].Tokens, wantTokens) {
					t.Errorf("merged request = %+v, want first return at %s with tokens %v", got[0], claudeCallFixtureAt, wantTokens)
				}
			}
		})
	}

	t.Run("DifferentSplitValues", func(t *testing.T) {
		const splitAll1h = `{"input_tokens":2,"output_tokens":3,"cache_read_input_tokens":5,"cache_creation_input_tokens":7,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":7}}`
		const splitAll5m = `{"input_tokens":2,"output_tokens":3,"cache_read_input_tokens":5,"cache_creation_input_tokens":7,"cache_creation":{"ephemeral_5m_input_tokens":7,"ephemeral_1h_input_tokens":0}}`
		send := claudeCallTestSend("fixture-split", "fixture-model")
		first := claudeCallTestReturn("fixture-split", "req-split", splitAll1h, claudeCallFixtureAt)
		next := claudeCallTestReturn("fixture-split", "req-split", splitAll5m, "2001-01-03T02:00:00Z")
		got, _, counts := parseClaudeModelCalls([]byte(send+first+next), claudeCallFixtureSession)
		assertClaudeCallCounts(t, counts, claudeModelCallCounts{Ambiguous: 1}, 0, 1)
		if len(got) != 0 {
			t.Fatalf("got %d candidates, want 0", len(got))
		}
	})
}

func TestClaudeModelCallSameParentReturns(t *testing.T) {
	const increased = `{"input_tokens":2,"output_tokens":4,"cache_read_input_tokens":5,"cache_creation_input_tokens":7}`
	send := claudeCallTestSend("fixture-sent", "fixture-model")
	first := claudeCallTestReturn("fixture-sent", "req-test", claudeCallFixtureUsage, claudeCallFixtureAt)
	equal := claudeCallTestReturn("fixture-sent", "req-test", claudeCallFixtureUsage, "2001-01-03T02:00:00Z")
	conflict := claudeCallTestReturn("fixture-sent", "req-test", increased, "2001-01-03T03:00:00Z")
	otherConflict := claudeCallTestReturn("fixture-sent", "req-test", `{"input_tokens":2,"output_tokens":5,"cache_read_input_tokens":5,"cache_creation_input_tokens":7}`, "2001-01-03T04:00:00Z")
	invalid := claudeCallTestReturn("fixture-sent", "req-test", increased, "invalid-fixture-time")
	unrelated := claudeCallTestReturn("fixture-sent", "req-unrelated", increased, claudeCallFixtureAt)

	for _, tc := range []struct {
		name, later string
		wantCounts  claudeModelCallCounts
	}{
		{"Equal", equal, claudeModelCallCounts{Candidate: 2}},
		{"Conflict", conflict, claudeModelCallCounts{Ambiguous: 1, Candidate: 1}},
		{"ConflictAfterEqual", equal + conflict, claudeModelCallCounts{Ambiguous: 1, Candidate: 1}},
		{"MultipleConflictsCountOnce", conflict + otherConflict, claudeModelCallCounts{Ambiguous: 1, Candidate: 1}},
		{"InvalidTimeAfterValid", invalid, claudeModelCallCounts{Unprovable: 1, Candidate: 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _, counts := parseClaudeModelCalls([]byte(send+first+tc.later+unrelated), claudeCallFixtureSession)
			assertClaudeCallCounts(t, counts, tc.wantCounts, 0, tc.wantCounts.Ambiguous+tc.wantCounts.Unprovable)
			if len(got) != tc.wantCounts.Candidate {
				t.Fatalf("got %d candidates, want %d", len(got), tc.wantCounts.Candidate)
			}
			last := got[len(got)-1]
			if last.EventID != "req-unrelated" || !maps.Equal(last.Tokens, claudeCallTestTokens(2, 4, 5, 7)) {
				t.Errorf("unrelated request = %+v, want output 4", last)
			}
			if tc.wantCounts.Candidate == 2 {
				event := got[0]
				if event.EventID != "req-test" || event.EventAt != claudeCallFixtureAt ||
					event.SourceOffset != int64(len(send)) || !maps.Equal(event.Tokens, claudeCallTestTokens(2, 3, 5, 7)) {
					t.Errorf("request = %+v, want first return with output 3", event)
				}
			}
		})
	}
}

func TestClaudeModelCallRequestFacts(t *testing.T) {
	got, _, counts := parseClaudeModelCalls(readClaudeModelCallFixture(t, "facts"), claudeCallFixtureSession)
	assertClaudeCallCounts(t, counts, claudeModelCallCounts{Candidate: 9}, 0, 0)
	if len(got) != 9 {
		t.Fatalf("got %d candidates, want 9", len(got))
	}
	ptr := func(n int64) *int64 { return &n }
	for i, tc := range []struct {
		name, tier     string
		split5, split1 *int64
	}{
		{"fast", "fast", ptr(2), ptr(4)},
		{"standard", "standard", nil, ptr(0)},
		{"batch", "batch", nil, nil},
		{"empty", "", nil, nil},
		{"null", "", nil, nil},
		{"unknown", "", nil, nil},
		{"no-tier", "", nil, nil},
		{"5m-explicit-zero", "", ptr(0), ptr(7)},
		{"5m-absent", "", nil, ptr(7)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := got[i]
			wantFacts := &RequestFacts{
				Source: "claude_model_call", Association: "compact_model_call", ProducerVersion: "9.8.7",
				ObservedAt: claudeCallFixtureAt, ExecutedTier: tc.tier,
				InputTokens: ptr(2), OutputTokens: ptr(3), CachedReadTokens: ptr(5), CacheWriteTokens: ptr(7),
				CacheWrite5m: tc.split5, CacheWrite1h: tc.split1,
			}
			wantTokens := claudeCallTestTokens(2, 3, 5, 7)
			if tc.split5 != nil {
				wantTokens["cache_write_5m_tokens"] = *tc.split5
			}
			if tc.split1 != nil {
				wantTokens["cache_write_1h_tokens"] = *tc.split1
			}
			if event.EventID != "req-"+tc.name || !maps.Equal(event.Tokens, wantTokens) || !reflect.DeepEqual(event.Facts, wantFacts) {
				t.Fatalf("candidate = %+v, facts = %+v, want tokens %v and facts %+v", event, event.Facts, wantTokens, wantFacts)
			}
		})
	}
}
