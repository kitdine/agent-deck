package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/kitdine/agent-deck/internal/sourceid"
)

const openCodeRecordsTestTokens = `{"input":40,"output":10,"reasoning":2,"cache":{"read":24,"write":3}}`

func openCodeRecordsFixture(t *testing.T) (string, *sql.DB) {
	t.Helper()
	home := openCodeTestHome(t)
	db := openCodeTestDB(t, openCodeTestPath(home), openCodeFixtureSchema+`
		ALTER TABLE session_v2 ADD COLUMN time_updated INTEGER;
		ALTER TABLE session_message ADD COLUMN time_updated INTEGER;
		CREATE TABLE session_part (message_id TEXT, data TEXT);`, false)
	openCodePutSession(t, db, "s", 1, 91)
	return home, db
}

func openCodeRecordsWrite(t *testing.T, db *sql.DB, session, id, kind string, seq int64, data string) {
	t.Helper()
	openCodeExec(t, db, `INSERT INTO session_message
		(id, session_id, time_created, seq, type, data, time_updated)
		VALUES (?,?,13,?,?,?,9000000000000)`, id, session, seq, kind, data)
}

func openCodeRecordsAssistant(provider string, started int64, completed, tokens string) string {
	return fmt.Sprintf(`{"model":{"providerID":%q,"id":"same-model"},"time":{"created":%d,"completed":%s},
		"tokens":%s,"finish":"stop"}`, provider, started, completed, tokens)
}

// This lookup models the Task 3 seam: all marks come from a complete
// enumeration, while a parent read and decode use exactly that captured view.
func openCodeRecordsCapture(t *testing.T, home string, reg CommittedRegistration, count int) (
	LogicalSnapshot, ContainerCapture, DomainManifest, func(context.Context, sourceid.Key) (Prepared, bool, error),
) {
	t.Helper()
	ctx := context.Background()
	adapter, slot := openCodeTestAdapter(t, home, true)
	snapshot, capture := openCodeTestCapture(t, ctx, adapter, slot, reg)
	marks, manifest := openCodeTestEnumerate(t, snapshot, count)
	index := make(map[sourceid.Key]LogicalMark, len(marks))
	for _, mark := range marks {
		index[mark.Key] = mark
	}
	return snapshot, capture, manifest, func(ctx context.Context, key sourceid.Key) (Prepared, bool, error) {
		mark, ok := index[key]
		if !ok {
			return Prepared{}, false, nil
		}
		prepared, err := snapshot.Read(ctx, mark, Cursor{})
		return prepared, true, err
	}
}

func openCodeRecordsRead(t *testing.T, capture ContainerCapture, session string,
	read func(context.Context, sourceid.Key) (Prepared, bool, error),
) (OpenCodeSessionRecords, Prepared) {
	t.Helper()
	ctx := context.Background()
	key, err := OpenCodeSessionKey(capture.Lineage, session)
	if err != nil {
		t.Fatal(err)
	}
	raw, found, err := read(ctx, key)
	if err != nil || !found {
		t.Fatalf("read %q: found=%v err=%v", session, found, err)
	}
	got, err := DecodeOpenCodeRecords(ctx, capture, raw, read)
	if err != nil {
		t.Fatal(err)
	}
	return got, raw
}

func openCodeRecordsMessage(t *testing.T, session OpenCodeSessionRecords, id string) OpenCodeMessage {
	t.Helper()
	for _, m := range session.Messages {
		if m.ID == id {
			return m
		}
	}
	t.Fatalf("missing message %q", id)
	return OpenCodeMessage{}
}

func openCodeKnownTokens(input, output, reasoning, read, write int64) OpenCodeTokens {
	known := func(n int64) OpenCodeCount { return OpenCodeCount{OpenCodeCountKnown, n} }
	return OpenCodeTokens{known(input), known(output), known(reasoning), known(read), known(write)}
}

func TestOpenCodeRecordsFiveColumnsAndPrivacy(t *testing.T) {
	home, db := openCodeRecordsFixture(t)
	openCodeExec(t, db, `UPDATE session_v2 SET tokens_output=17,tokens_reasoning=5,tokens_cache_read=71,tokens_cache_write=9`)
	openCodeExec(t, db, `CREATE TABLE event (data TEXT);
		INSERT INTO event VALUES ('PRIVATE_EVENT');
		INSERT INTO session_part VALUES ('counted','PRIVATE_PART');`)
	data := openCodeRecordsAssistant("provider-a", 100, "200", openCodeRecordsTestTokens)
	openCodeRecordsWrite(t, db, "s", "counted", "assistant", 1, data)
	openCodeExec(t, db, `UPDATE session_message SET data=json_set(data,
		'$.content',json('["PRIVATE_REPLY","PRIVATE_REASONING","PRIVATE_TOOL"]'),
		'$.summary','PRIVATE_SUMMARY','$.credentialID','PRIVATE_CREDENTIAL','$.account','PRIVATE_ACCOUNT',
		'$.error.message','PRIVATE_ERROR','$.cost',500) WHERE id='counted'`)
	openCodeRecordsWrite(t, db, "s", "not-usage", "user", 2, data)

	view, capture, manifest, read := openCodeRecordsCapture(t, home, openCodeNoHistory(t), 1)
	got, raw := openCodeRecordsRead(t, capture, "s", read)
	if got.Cumulative != openCodeKnownTokens(91, 17, 5, 71, 9) || got.ProjectID != "p" || got.ProjectLabel != "Project" ||
		len(got.Messages) != 1 {
		t.Fatalf("wrong cumulative, project or measured message count: %+v", got)
	}
	m := got.Messages[0]
	if m.ID != "counted" || m.State != OpenCodeAttributed || m.Tokens != openCodeKnownTokens(40, 10, 2, 24, 3) {
		t.Fatalf("raw columns: %+v", m)
	}
	folded, ok := m.CombinedTokens()
	if !ok || folded != (OpenCodeCombinedTokens{Input: 40, Output: 12, CacheRead: 24, CacheWrite: 3}) ||
		folded.Input+folded.Output+folded.CacheRead+folded.CacheWrite != 79 {
		t.Fatalf("four-part token fold duplicated or lost reasoning: %+v, known=%v", folded, ok)
	}
	payload, err := json.Marshal([]any{raw, got})
	if err != nil || strings.Contains(strings.ToLower(string(payload)), "private") ||
		strings.Contains(string(payload), `"cost"`) || strings.Contains(string(payload), `"content"`) {
		t.Fatal("capture or decode exposed non-whitelisted data")
	}
	ctx := context.Background()
	if err := view.Revalidate(ctx, raw.Mark, raw); err != nil {
		t.Fatalf("decode changed the prepared proof: %v", err)
	}
	if err := view.RevalidateContainer(ctx, capture, manifest); err != nil {
		t.Fatal(err)
	}
}

func TestOpenCodeRecordsUnknownValues(t *testing.T) {
	home, db := openCodeRecordsFixture(t)
	openCodeExec(t, db, `UPDATE session_v2 SET tokens_input=NULL,tokens_output=-1,tokens_reasoning=1.25,
		tokens_cache_read='bad',tokens_cache_write=0`)
	openCodeRecordsWrite(t, db, "s", "malformed-fields", "assistant", 1, openCodeRecordsAssistant("provider", 10, "20",
		`{"input":0,"output":null,"reasoning":9223372036854775808,"cache":{"read":"4","write":-1}}`))
	openCodeRecordsWrite(t, db, "s", "missing-fields", "assistant", 2, openCodeRecordsAssistant("provider", 10, "20",
		`{"input":17,"cache":{"read":4.25,"write":true}}`))
	openCodeRecordsWrite(t, db, "s", "zero", "assistant", 3, openCodeRecordsAssistant("provider", 10, "20",
		`{"input":0,"output":0,"reasoning":0,"cache":{"read":0,"write":0}}`))
	openCodeRecordsWrite(t, db, "s", "overflow", "assistant", 4, openCodeRecordsAssistant("provider", 10, "20",
		`{"input":9223372036854775807,"output":1,"reasoning":0,"cache":{"read":0,"write":0}}`))
	openCodeRecordsWrite(t, db, "s", "bad-shape", "assistant", 5, openCodeRecordsAssistant("provider", 10, "20",
		`{"input":2,"output":1,"reasoning":0,"cache":"incompatible"}`))
	openCodeRecordsWrite(t, db, "s", "unknown-type", "future-message", 6, openCodeRecordsAssistant("provider", 10, "20",
		openCodeRecordsTestTokens))
	openCodeRecordsWrite(t, db, "s", "bad-json", "assistant", 7, `{`)
	openCodeRecordsWrite(t, db, "s", "missing-provider", "assistant", 8, openCodeRecordsAssistant("", 10, "20",
		openCodeRecordsTestTokens))
	_, capture, _, read := openCodeRecordsCapture(t, home, openCodeNoHistory(t), 1)
	got, _ := openCodeRecordsRead(t, capture, "s", read)

	invalid := OpenCodeCount{State: OpenCodeCountInvalid}
	null := OpenCodeCount{State: OpenCodeCountNull}
	knownZero := OpenCodeCount{State: OpenCodeCountKnown}
	if got.Cumulative != (OpenCodeTokens{null, invalid, invalid, invalid, knownZero}) {
		t.Fatalf("bad cumulative values became zero or changed shape: %+v", got.Cumulative)
	}
	a := openCodeRecordsMessage(t, got, "malformed-fields")
	if a.State != OpenCodeAttributed || a.Tokens != (OpenCodeTokens{knownZero, null, invalid, invalid, invalid}) {
		t.Fatalf("invalid/null fields became zero or lost a known column: %+v", a)
	}
	b := openCodeRecordsMessage(t, got, "missing-fields")
	if b.Tokens != (OpenCodeTokens{Input: OpenCodeCount{OpenCodeCountKnown, 17}, CacheRead: invalid, CacheWrite: invalid}) {
		t.Fatalf("missing fields became zero: %+v", b.Tokens)
	}
	zero := openCodeRecordsMessage(t, got, "zero")
	if folded, ok := zero.CombinedTokens(); !ok || folded != (OpenCodeCombinedTokens{}) {
		t.Fatalf("measured all-zero vector did not qualify: %+v %v", folded, ok)
	}
	overflow := openCodeRecordsMessage(t, got, "overflow")
	if overflow.Tokens.Input != (OpenCodeCount{OpenCodeCountKnown, 9223372036854775807}) {
		t.Fatalf("valid raw column lost due to aggregate overflow: %+v", overflow.Tokens)
	}
	for _, tc := range []struct {
		id    string
		state OpenCodeMessageState
	}{
		{"malformed-fields", OpenCodeAttributed}, {"missing-fields", OpenCodeAttributed},
		{"overflow", OpenCodeAttributed}, {"bad-shape", OpenCodeAttributed},
		{"unknown-type", OpenCodeUnsupportedMessage}, {"bad-json", OpenCodeUnsupportedMessage},
		{"missing-provider", OpenCodeMissingAttribution},
	} {
		t.Run(tc.id, func(t *testing.T) {
			m := openCodeRecordsMessage(t, got, tc.id)
			if folded, ok := m.CombinedTokens(); m.State != tc.state || ok {
				t.Fatalf("unknown/invalid evidence qualified: %+v, combined=%+v", m, folded)
			}
		})
	}
}

func TestOpenCodeRecordsLateCompletionAndInPlaceRevision(t *testing.T) {
	home, db := openCodeRecordsFixture(t)
	openCodeRecordsWrite(t, db, "s", "m", "assistant", 1, openCodeRecordsAssistant("provider", 1000, "null", openCodeRecordsTestTokens))
	history := openCodeNoHistory(t)
	var originalIdentity string
	var lastRevision string
	for i, tc := range []struct {
		update string
		state  OpenCodeMessageState
		tokens int64
		at     string
	}{
		{"", OpenCodePendingCompletion, 40, "0001-01-01T00:00:00Z"},
		{`UPDATE session_message SET data=json_set(data,'$.time.completed',3001)`, OpenCodeAttributed, 40, "1970-01-01T00:00:03.001Z"},
		{`UPDATE session_message SET data=json_set(data,'$.tokens.input',41)`, OpenCodeAttributed, 41, "1970-01-01T00:00:03.001Z"},
		{`UPDATE session_message SET data=json_set(data,'$.time.completed',4002)`, OpenCodeAttributed, 41, "1970-01-01T00:00:04.002Z"},
	} {
		if tc.update != "" {
			openCodeExec(t, db, tc.update)
		}
		view, capture, _, read := openCodeRecordsCapture(t, home, history, 1)
		got, raw := openCodeRecordsRead(t, capture, "s", read)
		m := openCodeRecordsMessage(t, got, "m")
		key, err := OpenCodeRecordKey(capture.Lineage, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			originalIdentity = key
		}
		if key != originalIdentity || raw.Mark.Revision == lastRevision || len(got.Messages) != 1 ||
			m.CreatedMillis == nil || *m.CreatedMillis != 13 ||
			m.State != tc.state || m.At.Format(time.RFC3339Nano) != tc.at || m.Tokens.Input.Value != tc.tokens {
			t.Fatalf("capture %d lost identity, completion or correction: %+v", i, m)
		}
		if _, ok := m.CombinedTokens(); ok != (tc.state == OpenCodeAttributed) {
			t.Fatalf("capture %d has incorrect combined admission", i)
		}
		lastRevision = raw.Mark.Revision
		history = openCodeTestRegistration(t, uint64(i+1), capture.Lineage, OpenCodeHistory{
			Complete: true, Lineages: []OpenCodeLineageHistory{openCodeTestHistory(t, capture)},
		})
		if err := view.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOpenCodeRecordsLateCompletionFromMissingFields(t *testing.T) {
	home, db := openCodeRecordsFixture(t)
	openCodeRecordsWrite(t, db, "s", "m", "assistant", 1,
		`{"model":{"providerID":"provider","id":"same-model"},"time":{"created":100}}`)
	view, capture, _, read := openCodeRecordsCapture(t, home, openCodeNoHistory(t), 1)
	got, _ := openCodeRecordsRead(t, capture, "s", read)
	pending := openCodeRecordsMessage(t, got, "m")
	if pending.State != OpenCodePendingCompletion || !pending.At.IsZero() {
		t.Fatalf("assistant with no terminal fields must remain pending and undated: %+v", pending)
	}
	if pending.Tokens != (OpenCodeTokens{}) {
		t.Fatalf("assistant with no token fields must retain missing counts: %+v", pending.Tokens)
	}
	if folded, ok := pending.CombinedTokens(); ok {
		t.Fatalf("pending assistant entered combined usage: %+v", folded)
	}
	history := openCodeTestRegistration(t, 1, capture.Lineage, OpenCodeHistory{
		Complete: true, Lineages: []OpenCodeLineageHistory{openCodeTestHistory(t, capture)},
	})
	if err := view.Close(); err != nil {
		t.Fatal(err)
	}

	openCodeExec(t, db, `UPDATE session_message SET data=? WHERE id='m'`,
		openCodeRecordsAssistant("provider", 100, "220", openCodeRecordsTestTokens))
	_, completed, _, read := openCodeRecordsCapture(t, home, history, 1)
	got, _ = openCodeRecordsRead(t, completed, "s", read)
	m := openCodeRecordsMessage(t, got, "m")
	folded, ok := m.CombinedTokens()
	if completed.Lineage != capture.Lineage || len(got.Messages) != 1 ||
		m.State != OpenCodeAttributed || m.At != time.UnixMilli(220).UTC() ||
		m.Model != (OpenCodeModel{"provider", "same-model"}) || m.Tokens != openCodeKnownTokens(40, 10, 2, 24, 3) ||
		!ok || folded != (OpenCodeCombinedTokens{Input: 40, Output: 12, CacheRead: 24, CacheWrite: 3}) {
		t.Fatalf("same-key completion did not qualify with the native attribution and usage: %+v, combined=%+v", m, folded)
	}
}

func TestOpenCodeRecordsFailedWithUsage(t *testing.T) {
	home, db := openCodeRecordsFixture(t)
	data := openCodeRecordsAssistant("provider", 100, "220", openCodeRecordsTestTokens)
	openCodeRecordsWrite(t, db, "s", "failed-measured", "assistant", 1, data)
	openCodeRecordsWrite(t, db, "s", "failed-unmeasured", "assistant", 2, data)
	openCodeExec(t, db, `UPDATE session_message SET data=json_set(data,'$.finish','error','$.error.type','aborted');
		UPDATE session_message SET data=json_remove(data,'$.tokens') WHERE id='failed-unmeasured'`)
	_, capture, _, read := openCodeRecordsCapture(t, home, openCodeNoHistory(t), 1)
	got, _ := openCodeRecordsRead(t, capture, "s", read)
	m := openCodeRecordsMessage(t, got, "failed-measured")
	folded, ok := m.CombinedTokens()
	if !m.Failed || m.State != OpenCodeAttributed || !ok || folded.Input != 40 || m.At.UnixMilli() != 220 {
		t.Fatalf("failed message lost measured usage or terminal time: %+v, %+v", m, folded)
	}
	m = openCodeRecordsMessage(t, got, "failed-unmeasured")
	if _, ok := m.CombinedTokens(); !m.Failed || m.State != OpenCodeNoTokenEvidence || ok {
		t.Fatalf("failed message without measured usage produced a fact: %+v", m)
	}
}

func TestOpenCodeRecordsContentFilterFailureWithUsage(t *testing.T) {
	home, db := openCodeRecordsFixture(t)
	openCodeRecordsWrite(t, db, "s", "filtered", "assistant", 1, fmt.Sprintf(`{
		"model":{"providerID":"provider","id":"same-model"},"time":{"created":100,"completed":220},
		"finish":"content-filter","error":{"type":"api"},"tokens":%s}`, openCodeRecordsTestTokens))
	_, capture, _, read := openCodeRecordsCapture(t, home, openCodeNoHistory(t), 1)
	got, _ := openCodeRecordsRead(t, capture, "s", read)
	m := openCodeRecordsMessage(t, got, "filtered")
	if !m.Failed {
		t.Fatal("error.type did not mark the content-filter message as failed")
	}
	if m.State != OpenCodeAttributed || m.At != time.UnixMilli(220).UTC() {
		t.Fatalf("content-filter failure lost attribution or completion time: state=%s, at=%v", m.State, m.At)
	}
	if m.Tokens != openCodeKnownTokens(40, 10, 2, 24, 3) {
		t.Fatalf("content-filter failure lost native token counts: %+v", m.Tokens)
	}
	if folded, ok := m.CombinedTokens(); !ok || folded != (OpenCodeCombinedTokens{Input: 40, Output: 12, CacheRead: 24, CacheWrite: 3}) {
		t.Fatalf("content-filter failure did not retain combined usage: %+v, known=%v", folded, ok)
	}
}

func TestOpenCodeRecordsCompactionUndated(t *testing.T) {
	home, db := openCodeRecordsFixture(t)
	openCodeExec(t, db, `CREATE TABLE event (id TEXT)`) // an empty event table cannot supply a date
	openCodeRecordsWrite(t, db, "s", "running", "compaction", 1, `{"status":"running","time":{"created":1000}}`)
	completed := fmt.Sprintf(`{"status":"completed","time":{"created":1000},
		"tokens":%s,"model":{"providerID":"provider","id":"compactor"}}`, openCodeRecordsTestTokens)
	openCodeRecordsWrite(t, db, "s", "completed", "compaction", 2, completed)
	openCodeRecordsWrite(t, db, "s", "assistant", "assistant", 3, openCodeRecordsAssistant("provider", 1000, "2000", openCodeRecordsTestTokens))
	openCodeRecordsWrite(t, db, "s", "failed", "compaction", 4,
		fmt.Sprintf(`{"status":"failed","error":{"type":"aborted"},"time":{"created":1000},"tokens":%s}`, openCodeRecordsTestTokens))
	openCodeRecordsWrite(t, db, "s", "bad-date", "assistant", 5, openCodeRecordsAssistant("provider", 1000, `"not a time"`, openCodeRecordsTestTokens))
	_, capture, _, read := openCodeRecordsCapture(t, home, openCodeNoHistory(t), 1)
	got, _ := openCodeRecordsRead(t, capture, "s", read)
	m := openCodeRecordsMessage(t, got, "completed")
	if m.State != OpenCodeAttributed || !m.At.IsZero() || m.Model != (OpenCodeModel{"provider", "compactor"}) ||
		m.Tokens != openCodeKnownTokens(40, 10, 2, 24, 3) {
		t.Fatalf("completed compaction lost raw detail or treated its start as its event time: %+v", m)
	}
	if _, ok := m.CombinedTokens(); ok {
		t.Fatal("undated compaction entered combined usage")
	}
	if m := openCodeRecordsMessage(t, got, "running"); m.State != OpenCodePendingCompletion || !m.At.IsZero() {
		t.Fatalf("running compaction qualified: %+v", m)
	}
	if m := openCodeRecordsMessage(t, got, "failed"); m.State != OpenCodeMissingAttribution ||
		!m.Failed || !m.At.IsZero() || m.Tokens.Input.Value != 40 {
		t.Fatalf("failed compaction guessed attribution or lost raw usage: %+v", m)
	}
	if m := openCodeRecordsMessage(t, got, "assistant"); m.State != OpenCodeAttributed || m.At.UnixMilli() != 2000 {
		t.Fatalf("wrong assistant event time: %+v", m)
	}
	if m := openCodeRecordsMessage(t, got, "bad-date"); m.State != OpenCodeUnsupportedMessage || !m.At.IsZero() {
		t.Fatalf("wrong type was used as a date: %+v", m)
	}
}

func TestOpenCodeRecordsForkDoesNotRecount(t *testing.T) {
	home, db := openCodeRecordsFixture(t)
	for _, session := range []string{"through", "before", "unresolved"} {
		openCodePutSession(t, db, session, 2, 0)
	}
	data := openCodeRecordsAssistant("provider", 100, "200", openCodeRecordsTestTokens)
	openCodeRecordsWrite(t, db, "s", "last-copied", "assistant", 2, data)
	openCodeRecordsWrite(t, db, "s", "boundary", "assistant", 7, data)
	openCodeExec(t, db, `UPDATE session_v2 SET fork_session_id='s',
		fork_boundary=json_object('type',id,'messageID','boundary') WHERE id IN ('before','through')`)
	openCodeExec(t, db, `UPDATE session_v2 SET fork_session_id='deleted-parent',
		fork_boundary='{"type":"through","messageID":"boundary"}' WHERE id='unresolved'`)

	// Copied IDs differ, and independent calls deliberately have the exact
	// same token, model and timestamp fields as the copied calls.
	openCodeRecordsWrite(t, db, "through", "msg_012345abcdefABCDEFGHIJKLMN_7", "assistant", 7, data)
	openCodeRecordsWrite(t, db, "through", "msg_012345abcdefABCDEFGHIJKLMN", "assistant", 8, data)
	openCodeRecordsWrite(t, db, "before", "msg_111111abcdefABCDEFGHIJKLMN_2", "assistant", 2, data)
	openCodeRecordsWrite(t, db, "before", "msg_111111abcdefABCDEFGHIJKLMN_4", "assistant", 4, data) // original no longer present
	openCodeRecordsWrite(t, db, "before", "msg_222222abcdefABCDEFGHIJKLMN", "assistant", 6, data)   // legitimate gap before boundary
	openCodeRecordsWrite(t, db, "before", "msg_333333abcdefABCDEFGHIJKLMN", "assistant", 7, data)
	openCodeRecordsWrite(t, db, "unresolved", "unknown-fork", "assistant", 9, data)
	_, capture, _, read := openCodeRecordsCapture(t, home, openCodeNoHistory(t), 4)

	for _, tc := range []struct {
		session     string
		wantCounted int
		wantInput   int64
		inherited   []string
	}{
		{"s", 2, 80, nil},
		{"through", 1, 40, []string{"msg_012345abcdefABCDEFGHIJKLMN_7"}},
		{"before", 2, 80, []string{"msg_111111abcdefABCDEFGHIJKLMN_2", "msg_111111abcdefABCDEFGHIJKLMN_4"}},
		{"unresolved", 0, 0, nil},
	} {
		t.Run(tc.session, func(t *testing.T) {
			got, _ := openCodeRecordsRead(t, capture, tc.session, read)
			counted, input := 0, int64(0)
			for _, m := range got.Messages {
				if tokens, ok := m.CombinedTokens(); ok {
					counted++
					input += tokens.Input
				}
			}
			if counted != tc.wantCounted || input != tc.wantInput {
				t.Fatalf("fork booked %d records and %d input tokens; want %d and %d", counted, input, tc.wantCounted, tc.wantInput)
			}
			for _, id := range tc.inherited {
				if m := openCodeRecordsMessage(t, got, id); m.State != OpenCodeInherited {
					t.Fatalf("fork copy was not recognized: %+v", m)
				}
			}
			if tc.session == "unresolved" {
				if m := openCodeRecordsMessage(t, got, "unknown-fork"); m.State != OpenCodeUnresolvedFork {
					t.Fatalf("absent parent was treated as a verified boundary: %+v", m)
				}
			}
		})
	}
}

func TestOpenCodeRecordsProviderAndProjectIdentity(t *testing.T) {
	home, db := openCodeRecordsFixture(t)
	openCodePutSession(t, db, "other", 2, 0)
	openCodePutSession(t, db, "fallback", 3, 0)
	openCodePutSession(t, db, "unknown", 4, 0)
	openCodeExec(t, db, `INSERT INTO project VALUES ('other-project','Project','/private/other'), ('unnamed','/private/name','/private/source');
		UPDATE session_v2 SET project_id='other-project' WHERE id='other';
		UPDATE session_v2 SET project_id='unnamed' WHERE id='fallback';
		UPDATE session_v2 SET project_id=NULL WHERE id='unknown'`)
	openCodeRecordsWrite(t, db, "s", "a", "assistant", 1, openCodeRecordsAssistant("provider-a", 1, "2", openCodeRecordsTestTokens))
	openCodeRecordsWrite(t, db, "s", "b", "assistant", 2, openCodeRecordsAssistant("provider-b", 1, "2", openCodeRecordsTestTokens))
	_, capture, _, read := openCodeRecordsCapture(t, home, openCodeNoHistory(t), 4)
	main, _ := openCodeRecordsRead(t, capture, "s", read)
	other, _ := openCodeRecordsRead(t, capture, "other", read)
	fallback, _ := openCodeRecordsRead(t, capture, "fallback", read)
	unknown, _ := openCodeRecordsRead(t, capture, "unknown", read)
	if main.ProjectID != "p" || other.ProjectID != "other-project" || main.ProjectLabel != other.ProjectLabel ||
		fallback.ProjectLabel != "unnamed" || unknown.ProjectID != "" || unknown.ProjectLabel != "" {
		t.Fatalf("project relationship or fallback guessed from an unrelated field: %+v / %+v / %+v / %+v", main, other, fallback, unknown)
	}
	models := make(map[OpenCodeModel]int)
	for _, m := range main.Messages {
		if m.State == OpenCodeAttributed {
			models[m.Model]++
		}
	}
	want := map[OpenCodeModel]int{{"provider-a", "same-model"}: 1, {"provider-b", "same-model"}: 1}
	if !reflect.DeepEqual(models, want) {
		t.Fatalf("same-name models merged across providers: %v", models)
	}
}

func TestOpenCodeRecordsEventTimeMidnightAndDST(t *testing.T) {
	home, db := openCodeRecordsFixture(t)
	openCodeExec(t, db, `UPDATE session_v2 SET time_updated=13`)
	zone, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ id, completed, local string }{
		{"before-midnight", "2026-03-08T07:59:59.999Z", "2026-03-07T23:59:59.999-08:00"},
		{"at-midnight", "2026-03-08T08:00:00Z", "2026-03-08T00:00:00-08:00"},
		{"spring-before-gap", "2026-03-08T09:59:59.999Z", "2026-03-08T01:59:59.999-08:00"},
		{"spring-after-gap", "2026-03-08T10:00:00Z", "2026-03-08T03:00:00-07:00"},
		{"fall-first", "2026-11-01T08:30:00.001Z", "2026-11-01T01:30:00.001-07:00"},
		{"fall-second", "2026-11-01T09:30:00.001Z", "2026-11-01T01:30:00.001-08:00"},
		{"clock-went-back", "2026-11-01T10:00:00Z", "2026-11-01T02:00:00-08:00"},
	}
	for i, tc := range cases {
		completed, err := time.Parse(time.RFC3339Nano, tc.completed)
		if err != nil {
			t.Fatal(err)
		}
		started := completed.Add(-4 * time.Hour)
		if tc.id == "clock-went-back" {
			started = completed.Add(time.Minute)
		}
		openCodeRecordsWrite(t, db, "s", tc.id, "assistant", int64(i+1), openCodeRecordsAssistant("provider",
			started.UnixMilli(), fmt.Sprint(completed.UnixMilli()), openCodeRecordsTestTokens))
	}
	_, capture, _, read := openCodeRecordsCapture(t, home, openCodeNoHistory(t), 1)
	got, _ := openCodeRecordsRead(t, capture, "s", read)
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			m := openCodeRecordsMessage(t, got, tc.id)
			if m.State != OpenCodeAttributed || m.At.Location() != time.UTC ||
				m.At.Format(time.RFC3339Nano) != tc.completed || m.At.In(zone).Format(time.RFC3339Nano) != tc.local {
				t.Fatalf("event time did not preserve the native completion and local offset: %v, local %v", m.At, m.At.In(zone))
			}
		})
	}
	midnight := time.Date(2026, 3, 8, 0, 0, 0, 0, zone)
	end := midnight.AddDate(0, 0, 1)
	inDay := func(at time.Time) bool { return !at.Before(midnight) && at.Before(end) }
	if inDay(openCodeRecordsMessage(t, got, "before-midnight").At) ||
		!inDay(openCodeRecordsMessage(t, got, "at-midnight").At) || end.Sub(midnight) != 23*time.Hour {
		t.Fatal("local day boundary did not remain half-open across the spring transition")
	}
}

func TestOpenCodeRecordsCaptureBinding(t *testing.T) {
	home, db := openCodeRecordsFixture(t)
	openCodePutSession(t, db, "fork", 2, 0)
	openCodeRecordsWrite(t, db, "s", "bound", "assistant", 1,
		openCodeRecordsAssistant("provider", 10, "20", openCodeRecordsTestTokens))
	openCodeExec(t, db, `UPDATE session_v2 SET fork_session_id='s',
		fork_boundary='{"type":"through","messageID":"bound"}' WHERE id='fork'`)
	_, capture, _, read := openCodeRecordsCapture(t, home, openCodeNoHistory(t), 2)
	_, prepared := openCodeRecordsRead(t, capture, "fork", read)
	unsupported := capture
	unsupported.FormatRevision++
	if _, err := DecodeOpenCodeRecords(context.Background(), unsupported, prepared, read); !errors.Is(err, ErrOpenCodeUnsupportedSchema) {
		t.Fatalf("unexpected format revision was decoded: %v", err)
	}
	stale := capture
	stale.Generation = "another-generation"
	if _, err := DecodeOpenCodeRecords(context.Background(), stale, prepared, read); !errors.Is(err, ErrPlanMismatch) {
		t.Fatalf("another generation was decoded: %v", err)
	}
	staleParent := func(ctx context.Context, key sourceid.Key) (Prepared, bool, error) {
		parent, found, err := read(ctx, key)
		parent.Mark.Generation = "another-generation"
		return parent, found, err
	}
	if _, err := DecodeOpenCodeRecords(context.Background(), capture, prepared, staleParent); !errors.Is(err, ErrPlanMismatch) {
		t.Fatalf("parent evidence from another generation was accepted: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := DecodeOpenCodeRecords(ctx, capture, prepared, read); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled decode returned %v", err)
	}
}

func TestOpenCodeRecordsPropagatesParentReadError(t *testing.T) {
	home, db := openCodeRecordsFixture(t)
	openCodePutSession(t, db, "fork", 2, 0)
	data := openCodeRecordsAssistant("provider", 10, "20", openCodeRecordsTestTokens)
	openCodeRecordsWrite(t, db, "s", "bound", "assistant", 1, data)
	openCodeRecordsWrite(t, db, "fork", "new-message", "assistant", 2, data)
	openCodeExec(t, db, `UPDATE session_v2 SET fork_session_id='s',
		fork_boundary='{"type":"through","messageID":"bound"}' WHERE id='fork'`)

	view, capture, _, read := openCodeRecordsCapture(t, home, openCodeNoHistory(t), 2)
	ctx := context.Background()
	key, err := OpenCodeSessionKey(capture.Lineage, "fork")
	if err != nil {
		t.Fatal(err)
	}
	prepared, found, err := read(ctx, key)
	if err != nil || !found {
		t.Fatalf("read fork before closing snapshot: found=%v err=%v", found, err)
	}
	if err := view.Close(); err != nil {
		t.Fatal(err)
	}

	got, err := DecodeOpenCodeRecords(ctx, capture, prepared, read)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("decode with a closed parent snapshot returned err=%v, records=%+v; want cancellation", err, got)
	}
	if !reflect.DeepEqual(got, OpenCodeSessionRecords{}) {
		t.Fatalf("parent read error returned partial records: %+v", got)
	}
}
