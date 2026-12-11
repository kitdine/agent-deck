package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

// The replay truth is a second, deliberately plain reading of the same
// rollouts. It shares no code with the attribution under test. Its rules are
// per file:
//
//   - A declared own-history ordinal below the record count makes the records
//     before it inherited, unless one of them shows the thread's own work: a
//     startup at or after creation in a rollout without a fork marker, a
//     startup after the creation second in a fork, or a usage record of the
//     file's own thread.
//   - In a fork, a token count before that ordinal means the ordinal was
//     stamped on a rollout that already held the fork's work. The records
//     before it then follow the fork rule below, read as if the rollout
//     ended at the ordinal, and the records from the ordinal on are local.
//   - In a fork, a startup older than the creation second opens inherited
//     records. A startup at or after it opens local records once a turn
//     context of the same turn follows before the next startup, and inherited
//     records otherwise. Local records run from that startup to the end.
//   - A top-level usage record of the file's own thread is one request.
//   - A token count with a turn and a model is one request when its cumulative
//     delta is nonzero. The delta falls back to the last usage when the total
//     is absent or went backwards.
//   - A usage record absorbs the first unused token count after it, before the
//     next usage record, whose last usage has the same six components.
//   - A parent-side Guardian response is one request unless the same response
//     is a usage record of another rollout's own thread.
//
// A request is identified by its logical source and byte offset. Equal token
// vectors in two sessions therefore stay two requests.
//
// How far this is independent. The first two rules are the boundary the
// product defines, so the truth restates them and an error in the definition
// itself would be shared. Three things keep the rest apart:
//
//   - The truth takes no position where the definition gives it none to
//     restate: a fork's records before any startup and those a startup
//     without a start time opens. Such requests are Open. They are counted
//     and reported, and neither required of the ledger nor forbidden to it.
//   - It never reads the candidate's cursor to decide a request. A request
//     the candidate withheld is excused only inside the span the candidate
//     reported for that source, and only up to the number it reported.
//   - Copies are cross-checked without the boundary. An old record is
//     fingerprinted by its last and total usage together. A local request of
//     a fork whose fingerprint another source also holds would be a counted
//     copy. An inherited request whose fingerprint no other source holds is
//     excluded with no original left to count it.
type codexTruthRequest struct {
	Input, Cached, Output int64
	Category              string
}

type codexTruthKey struct {
	Source string
	Offset int64
}

type codexTruthPrint struct{ last, total codexTruthVector }

type codexTruth struct {
	Requests  map[codexTruthKey]codexTruthRequest
	Open      map[codexTruthKey]codexTruthRequest
	Excluded  map[string]int
	guardians map[codexTruthKey]string
	executed  map[string]bool
	// holders names the one source that holds a fingerprint, or "" once a
	// second source holds it too.
	holders       map[codexTruthPrint]string
	forkLocal     []codexTruthPrint
	forkInherited []codexTruthInherited
	// ForkLocalCopies and InheritedUnique are the cross-check results.
	ForkLocalCopies       int
	InheritedUnique       int
	InheritedUniqueTokens [3]int64
}

type codexTruthInherited struct {
	print codexTruthPrint
	delta codexTruthVector
}

type codexTruthVector [6]int64

var codexTruthFields = [6]string{"input_tokens", "cached_input_tokens", "output_tokens",
	"cache_write_input_tokens", "reasoning_output_tokens", "total_tokens"}

func codexTruthUsage(raw any) (codexTruthVector, bool) {
	var v codexTruthVector
	m, ok := raw.(map[string]any)
	if !ok {
		return v, false
	}
	for i, name := range codexTruthFields {
		value, present := m[name]
		if !present || value == nil {
			continue
		}
		f, ok := value.(float64)
		if !ok || f < 0 || f != float64(int64(f)) {
			return v, false
		}
		v[i] = int64(f)
	}
	return v, true
}

func codexTruthText(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

type codexTruthRecord struct {
	offset  int64
	kind    string
	at      time.Time
	timed   bool
	payload map[string]any
}

func newCodexTruth() *codexTruth {
	return &codexTruth{Requests: map[codexTruthKey]codexTruthRequest{}, Open: map[codexTruthKey]codexTruthRequest{},
		Excluded: map[string]int{}, guardians: map[codexTruthKey]string{}, executed: map[string]bool{},
		holders: map[codexTruthPrint]string{}}
}

const (
	codexTruthLocal = iota
	codexTruthInheritedRecord
	codexTruthOpen
)

// codexTruthStarted returns a startup's start second and whether it has one.
func codexTruthStarted(r codexTruthRecord) (int64, bool) {
	started, ok := r.payload["started_at"].(float64)
	return int64(started), ok && started == float64(int64(started))
}

// codexTruthPositions places every record of one rollout.
func codexTruthPositions(records []codexTruthRecord, meta *codexTruthRecord, owner string) []int {
	positions := make([]int, len(records))
	created, dated := time.Time{}, false
	if at, err := time.Parse(time.RFC3339Nano, codexTruthText(meta.payload, "timestamp")); err == nil {
		created, dated = at, true
	} else if meta.timed {
		created, dated = meta.at, true
	}
	forked := codexTruthText(meta.payload, "forked_from_id") != ""
	owned := func(r codexTruthRecord) bool {
		_, usage := codexTruthUsage(r.payload["usage"])
		return r.kind == "token_usage_record" && codexTruthText(r.payload, "thread_id") == owner && usage &&
			codexTruthText(r.payload, "response_id") != "" && codexTruthText(r.payload, "turn_id") != "" && r.timed
	}
	ordinal, declared := meta.payload["subagent_history_start_ordinal"].(float64)
	declared = declared && ordinal >= 0 && int(ordinal) < len(records)
	shaped := len(records)
	if forked && declared {
		for _, r := range records[1:int(ordinal)] {
			if r.kind == "event:token_count" {
				shaped = int(ordinal)
			}
		}
	}
	if forked {
		// state is what the current startup opens. candidate is the index of a
		// startup that still needs its own context. begun is the index of the
		// current startup unless it is older than the fork.
		state, candidate, begun, turn := codexTruthOpen, -1, -1, ""
		wrapped := func(end int) {
			for j := candidate; candidate >= 0 && j < end; j++ {
				positions[j] = codexTruthInheritedRecord
			}
		}
		for i := 1; i < shaped; i++ {
			r := records[i]
			switch {
			case r.kind == "event:task_started":
				wrapped(i)
				candidate, begun, turn = -1, i, codexTruthText(r.payload, "turn_id")
				started, ok := codexTruthStarted(r)
				switch {
				case !ok || !dated:
					state = codexTruthOpen
				case started < created.Unix():
					state, begun = codexTruthInheritedRecord, -1
				default:
					state, candidate = codexTruthOpen, i
				}
			case owned(r), candidate >= 0 && r.kind == "turn_context" && codexTruthText(r.payload, "turn_id") == turn:
				// A usage record of the thread proves the startup of its turn.
				first := i
				if begun >= 0 && codexTruthText(r.payload, "turn_id") == turn {
					first = begun
				}
				for j := first; j < len(records); j++ {
					positions[j] = codexTruthLocal
				}
				candidate, i = -1, len(records)
				continue
			}
			positions[i] = state
		}
		if shaped < len(records) {
			wrapped(shaped)
			for j := shaped; j < len(records); j++ {
				positions[j] = codexTruthLocal
			}
			return positions
		}
	}
	if !declared {
		return positions
	}
	for _, r := range records[1:int(ordinal)] {
		started, ok := codexTruthStarted(r)
		if owned(r) || r.kind == "event:task_started" && ok && dated &&
			(started > created.Unix() || !forked && started == created.Unix()) {
			return positions
		}
	}
	for i := range positions {
		positions[i] = codexTruthLocal
		if i < int(ordinal) {
			positions[i] = codexTruthInheritedRecord
		}
	}
	return positions
}

// decodeCodexTruthSource returns the logical name and decoded bytes of one
// staged rollout.
func decodeCodexTruthSource(name string, data []byte) (string, []byte, error) {
	logical, compressed := strings.CutSuffix(name, ".zst")
	if !compressed {
		return logical, data, nil
	}
	decoder, err := zstd.NewReader(bytes.NewReader(data))
	if err != nil {
		return "", nil, err
	}
	defer decoder.Close()
	decoded, err := io.ReadAll(decoder)
	return logical, decoded, err
}

func (truth *codexTruth) add(source string, data []byte) {
	var records []codexTruthRecord
	reader := bufio.NewReader(bytes.NewReader(data))
	for offset := int64(0); ; {
		line, err := reader.ReadBytes('\n')
		start := offset
		offset += int64(len(line))
		if len(bytes.TrimSpace(line)) > 0 {
			var raw struct {
				Timestamp string         `json:"timestamp"`
				Type      string         `json:"type"`
				Payload   map[string]any `json:"payload"`
			}
			record := codexTruthRecord{offset: start, kind: "malformed"}
			if json.Unmarshal(line, &raw) == nil {
				record.kind, record.payload = raw.Type, raw.Payload
				if raw.Type == "event_msg" {
					record.kind = "event:" + codexTruthText(raw.Payload, "type")
				}
				if at, err := time.Parse(time.RFC3339Nano, raw.Timestamp); err == nil {
					record.at, record.timed = at, true
				}
			}
			records = append(records, record)
		}
		if err != nil {
			break
		}
	}
	var meta *codexTruthRecord
	for i := range records {
		if records[i].kind == "session_meta" {
			meta = &records[i]
			break
		}
	}
	if meta == nil {
		truth.Excluded["sources_without_meta"]++
		return
	}
	owner := codexTruthText(meta.payload, "id")
	if owner == "" {
		owner = codexTruthText(meta.payload, "session_id")
	}
	positions := codexTruthPositions(records, meta, owner)
	forked := codexTruthText(meta.payload, "forked_from_id") != ""
	type legacy struct {
		index  int
		offset int64
		last   codexTruthVector
		delta  codexTruthVector
		used   bool
		open   bool
	}
	type native struct {
		index    int
		offset   int64
		usage    codexTruthVector
		response string
	}
	var olds []legacy
	var news []native
	anchors := map[string]bool{}
	var turn, model string
	var previous *codexTruthVector
	for i, r := range records {
		inherited := positions[i] == codexTruthInheritedRecord
		switch r.kind {
		case "turn_context":
			// A copied context says nothing about the thread's own requests.
			if positions[i] == codexTruthLocal {
				turn, model = codexTruthText(r.payload, "turn_id"), codexTruthText(r.payload, "model")
			}
		case "compacted":
			anchors[codexTruthText(r.payload, "compaction_response_id")] = true
		case "token_usage_record":
			usage, ok := codexTruthUsage(r.payload["usage"])
			response := codexTruthText(r.payload, "response_id")
			switch {
			case codexTruthText(r.payload, "thread_id") != owner:
				truth.Excluded["foreign_thread_usage_records"]++
			case !ok || response == "" || codexTruthText(r.payload, "turn_id") == "":
				truth.Excluded["invalid_usage_records"]++
			case inherited:
				truth.Excluded["inherited_usage_records"]++
			case positions[i] == codexTruthOpen:
				truth.Excluded["open_usage_records"]++
			default:
				news = append(news, native{i, r.offset, usage, response})
				truth.executed[response] = true
			}
		case "event:raw_response_completed":
			usage, ok := codexTruthUsage(r.payload["token_usage"])
			response := codexTruthText(r.payload, "response_id")
			if _, guardian := r.payload["guardian"].(map[string]any); guardian && ok && response != "" && positions[i] == codexTruthLocal {
				key := codexTruthKey{source, r.offset}
				truth.Requests[key] = codexTruthRequest{usage[0], usage[1], usage[2], "guardian_parent_side"}
				truth.guardians[key] = response
			}
		case "event:token_count":
			info, ok := r.payload["info"].(map[string]any)
			if !ok {
				continue
			}
			last, lastOK := codexTruthUsage(info["last_token_usage"])
			total, totalOK := codexTruthUsage(info["total_token_usage"])
			delta, deltaOK := last, lastOK
			if totalOK {
				if previous != nil && total[0] >= previous[0] && total[1] >= previous[1] && total[2] >= previous[2] && total[3] >= previous[3] {
					for j := range delta {
						delta[j] = total[j] - previous[j]
					}
					deltaOK = true
				}
				previous = &total
			} else {
				previous = nil
			}
			print, printed := codexTruthPrint{last, total}, lastOK && totalOK && last != (codexTruthVector{})
			if printed {
				if holder, held := truth.holders[print]; !held {
					truth.holders[print] = source
				} else if holder != source {
					truth.holders[print] = ""
				}
			}
			if !deltaOK || delta[0] == 0 && delta[1] == 0 && delta[2] == 0 && delta[3] == 0 {
				continue
			}
			switch {
			case inherited:
				truth.Excluded["inherited_legacy_requests"]++
				if forked && printed {
					truth.forkInherited = append(truth.forkInherited, codexTruthInherited{print, delta})
				}
			case positions[i] == codexTruthOpen:
				truth.Open[codexTruthKey{source, r.offset}] = codexTruthRequest{delta[0], delta[1], delta[2], "open"}
			case turn == "" || model == "":
				truth.Excluded["legacy_requests_without_turn"]++
			default:
				if !lastOK || [4]int64(delta[:4]) != [4]int64(last[:4]) {
					truth.Excluded["legacy_delta_differs_from_last"]++
				}
				olds = append(olds, legacy{index: i, offset: r.offset, last: last, delta: delta})
				if forked && printed {
					truth.forkLocal = append(truth.forkLocal, print)
				}
			}
		}
	}
	for i, n := range news {
		end := len(records)
		if i+1 < len(news) {
			end = news[i+1].index
		}
		category := "native_only"
		for j := range olds {
			old := &olds[j]
			if old.index >= end {
				break
			}
			if old.index > n.index && !old.used && old.last == n.usage {
				old.used, category = true, "dual"
				break
			}
		}
		if anchors[n.response] {
			category = "compaction_" + category
		}
		truth.Requests[codexTruthKey{source, n.offset}] = codexTruthRequest{n.usage[0], n.usage[1], n.usage[2], category}
	}
	for _, old := range olds {
		if !old.used {
			truth.Requests[codexTruthKey{source, old.offset}] = codexTruthRequest{old.delta[0], old.delta[1], old.delta[2], "legacy_only"}
		}
	}
}

// settle drops a parent-side Guardian response that a child rollout executed
// and runs the copy cross-check over every source added.
func (truth *codexTruth) settle() {
	for key, response := range truth.guardians {
		if truth.executed[response] {
			delete(truth.Requests, key)
			truth.Excluded["guardian_parent_side_with_execution"]++
		}
	}
	for _, print := range truth.forkLocal {
		if truth.holders[print] == "" {
			truth.ForkLocalCopies++
		}
	}
	for _, old := range truth.forkInherited {
		if truth.holders[old.print] != "" {
			truth.InheritedUnique++
			for i := range truth.InheritedUniqueTokens {
				truth.InheritedUniqueTokens[i] += old.delta[i]
			}
		}
	}
}

type codexLedgerRequest struct {
	Input, Cached, Output int64
}

// A reported gap is the span of one source the candidate withheld, with the
// number of requests it counted there. Truth requests the ledger lacks are
// reported omissions only inside that span of that source, and only up to
// that number.
type codexLedgerGap struct {
	First, Last, Records int64
}

type codexTruthAlignment struct {
	Truth, Ledger, Matched       int
	SilentMissing, Reported      int
	Extra, Differing             int
	Open, OpenCounted            int
	ForkLocalCopies              int
	InheritedUnique              int
	InheritedUniqueTokens        [3]int64
	MissingTokens, ExtraTokens   [3]int64
	Categories                   map[string][4]int64
	MissingCategories, Excluded  map[string]int
	MissingSources, ExtraSources int
}

func alignCodexTruth(truth *codexTruth, ledger map[codexTruthKey]codexLedgerRequest, gaps map[string]codexLedgerGap) codexTruthAlignment {
	a := codexTruthAlignment{Truth: len(truth.Requests), Ledger: len(ledger), Open: len(truth.Open), Categories: map[string][4]int64{},
		MissingCategories: map[string]int{}, Excluded: truth.Excluded, ForkLocalCopies: truth.ForkLocalCopies,
		InheritedUnique: truth.InheritedUnique, InheritedUniqueTokens: truth.InheritedUniqueTokens}
	missing, extra := map[string]bool{}, map[string]bool{}
	withheld := map[string][]codexTruthKey{}
	silent := func(key codexTruthKey, want codexTruthRequest) {
		a.SilentMissing++
		a.MissingCategories[want.Category]++
		missing[key.Source] = true
		a.MissingTokens = [3]int64{a.MissingTokens[0] + want.Input, a.MissingTokens[1] + want.Cached, a.MissingTokens[2] + want.Output}
	}
	for key, want := range truth.Requests {
		c := a.Categories[want.Category]
		a.Categories[want.Category] = [4]int64{c[0] + 1, c[1] + want.Input, c[2] + want.Cached, c[3] + want.Output}
		got, ok := ledger[key]
		switch {
		case !ok:
			if gap, reported := gaps[key.Source]; reported && key.Offset >= gap.First && key.Offset <= gap.Last {
				withheld[key.Source] = append(withheld[key.Source], key)
				continue
			}
			silent(key, want)
		case got != (codexLedgerRequest{want.Input, want.Cached, want.Output}):
			a.Differing++
		default:
			a.Matched++
		}
	}
	for source, keys := range withheld {
		if int64(len(keys)) <= gaps[source].Records {
			a.Reported += len(keys)
			continue
		}
		// The candidate reported fewer withheld requests than are missing.
		for _, key := range keys {
			silent(key, truth.Requests[key])
		}
	}
	for key, got := range ledger {
		if _, ok := truth.Open[key]; ok {
			a.OpenCounted++
			continue
		}
		if _, ok := truth.Requests[key]; !ok {
			a.Extra++
			extra[key.Source] = true
			a.ExtraTokens = [3]int64{a.ExtraTokens[0] + got.Input, a.ExtraTokens[1] + got.Cached, a.ExtraTokens[2] + got.Output}
		}
	}
	a.MissingSources, a.ExtraSources = len(missing), len(extra)
	return a
}

func (a codexTruthAlignment) clean() bool {
	return a.SilentMissing == 0 && a.Extra == 0 && a.Differing == 0
}

func (a codexTruthAlignment) String() string {
	names := make([]string, 0, len(a.Categories))
	for name := range a.Categories {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	fmt.Fprintf(&b, "truth=%d ledger=%d matched=%d silent_missing=%d reported_gap=%d extra=%d differing=%d open=%d open_counted=%d fork_local_copies=%d inherited_unique=%d inherited_unique_tokens=%v missing_tokens=%v extra_tokens=%v missing_sources=%d extra_sources=%d",
		a.Truth, a.Ledger, a.Matched, a.SilentMissing, a.Reported, a.Extra, a.Differing, a.Open, a.OpenCounted, a.ForkLocalCopies,
		a.InheritedUnique, a.InheritedUniqueTokens, a.MissingTokens, a.ExtraTokens, a.MissingSources, a.ExtraSources)
	for _, name := range names {
		c := a.Categories[name]
		fmt.Fprintf(&b, " %s=%d/%d/%d/%d", name, c[0], c[1], c[2], c[3])
	}
	fmt.Fprintf(&b, " missing_by_category=%v excluded=%v", a.MissingCategories, a.Excluded)
	return b.String()
}

func codexTruthLine(t *testing.T, at, kind string, payload map[string]any) string {
	t.Helper()
	line, err := json.Marshal(map[string]any{"timestamp": at, "type": kind, "payload": payload})
	if err != nil {
		t.Fatal(err)
	}
	return string(line) + "\n"
}

type codexTruthFixture struct {
	t     *testing.T
	truth *codexTruth
	at    map[string][]int64
}

const codexTruthAt, codexTruthLater = "2026-11-12T03:00:00Z", "2026-11-12T03:00:09Z"

func codexTruthCreated(t *testing.T) int64 {
	t.Helper()
	created, err := time.Parse(time.RFC3339, codexTruthAt)
	if err != nil {
		t.Fatal(err)
	}
	return created.Unix()
}

func codexTruthTokens(input, cached, output int64) map[string]any {
	return map[string]any{"input_tokens": input, "cached_input_tokens": cached, "output_tokens": output,
		"cache_write_input_tokens": 0, "reasoning_output_tokens": 0, "total_tokens": input + output}
}

func (f *codexTruthFixture) count(at string, last, total map[string]any) string {
	return codexTruthLine(f.t, at, "event_msg", map[string]any{"type": "token_count",
		"info": map[string]any{"last_token_usage": last, "total_token_usage": total}})
}

func (f *codexTruthFixture) record(thread, turn, response string, usage map[string]any) string {
	return codexTruthLine(f.t, codexTruthAt, "token_usage_record", map[string]any{"thread_id": thread, "turn_id": turn, "response_id": response, "usage": usage})
}

// start writes a startup. A nil start second leaves it undated.
func (f *codexTruthFixture) start(turn string, startedAt any) string {
	payload := map[string]any{"type": "task_started", "turn_id": turn}
	if startedAt != nil {
		payload["started_at"] = startedAt
	}
	return codexTruthLine(f.t, codexTruthAt, "event_msg", payload)
}

func (f *codexTruthFixture) context(turn string) string {
	return codexTruthLine(f.t, codexTruthAt, "turn_context", map[string]any{"turn_id": turn, "model": "gpt-5.4"})
}

func (f *codexTruthFixture) meta(owner string, extra map[string]any) string {
	payload := map[string]any{"id": owner, "session_id": "parent", "timestamp": codexTruthAt}
	for k, v := range extra {
		payload[k] = v
	}
	return codexTruthLine(f.t, codexTruthAt, "session_meta", payload)
}

func (f *codexTruthFixture) add(name string, lines ...string) {
	offset := int64(0)
	for _, line := range lines {
		f.at[name] = append(f.at[name], offset)
		offset += int64(len(line))
	}
	f.truth.add(name, []byte(strings.Join(lines, "")))
}

func (f *codexTruthFixture) key(name string, record int) codexTruthKey {
	return codexTruthKey{name, f.at[name][record]}
}

func newCodexTruthFixture(t *testing.T) *codexTruthFixture {
	return &codexTruthFixture{t: t, truth: newCodexTruth(), at: map[string][]int64{}}
}

// The shapes below are the ones an isolated replay found miscounted. The
// truth must count them, and the alignment must fail a ledger that repeats
// the earlier miscounts.
func TestCodexRolloutAttributionReplayTruthDetectsMiscounts(t *testing.T) {
	f := newCodexTruthFixture(t)
	created := codexTruthCreated(t)
	tokens := codexTruthTokens
	// A child whose meta points at its parent, with an ordinal at the end.
	f.add("child", f.meta("child", map[string]any{"parent_thread_id": "parent", "subagent_history_start_ordinal": 4}),
		f.start("own", created+9), f.context("own"), f.count(codexTruthLater, tokens(110, 0, 1), tokens(110, 0, 1)))
	// A fork: two copied requests under a parent turn and one in the
	// writer's wrapper, then two local turns begun in the fork's own second.
	f.add("fork", f.meta("fork", map[string]any{"forked_from_id": "parent"}),
		f.start("copied", created-900), f.context("copied"),
		f.count(codexTruthAt, tokens(1000, 0, 1), tokens(1000, 0, 1)), f.count(codexTruthAt, tokens(2000, 0, 1), tokens(3000, 0, 2)),
		f.start("wrapper", created), f.count(codexTruthAt, tokens(500, 0, 1), tokens(3500, 0, 3)),
		f.start("own", created), f.context("own"), f.count(codexTruthAt, tokens(120, 0, 1), tokens(3620, 0, 4)),
		f.start("next", created), f.context("next"), f.count(codexTruthAt, tokens(130, 0, 1), tokens(3750, 0, 5)))
	// Both representations of one request, a compaction written before its
	// checkpoint and its turn context, and a request with only the new form.
	f.add("parent", f.meta("parent", nil), f.start("turn", created), f.context("turn"),
		f.record("parent", "turn", "dual", tokens(200, 20, 10)), f.count(codexTruthAt, tokens(200, 20, 10), tokens(9200, 20, 10)),
		f.start("next", created), f.record("parent", "next", "compact", tokens(300, 30, 15)), f.count(codexTruthAt, tokens(300, 30, 15), tokens(9500, 50, 25)),
		codexTruthLine(t, codexTruthAt, "compacted", map[string]any{"compaction_response_id": "compact"}), f.context("next"),
		f.record("parent", "next", "new-only", tokens(400, 40, 20)),
		f.count(codexTruthAt, tokens(0, 0, 0), nil))
	f.truth.settle()
	correct := map[codexTruthKey]codexLedgerRequest{
		f.key("child", 3):   {110, 0, 1},
		f.key("fork", 9):    {120, 0, 1},
		f.key("fork", 12):   {130, 0, 1},
		f.key("parent", 3):  {200, 20, 10},
		f.key("parent", 6):  {300, 30, 15},
		f.key("parent", 10): {400, 40, 20},
	}
	clone := func() map[codexTruthKey]codexLedgerRequest {
		out := map[codexTruthKey]codexLedgerRequest{}
		for k, v := range correct {
			out[k] = v
		}
		return out
	}
	if a := alignCodexTruth(f.truth, correct, nil); !a.clean() || a.Matched != 6 || a.Open != 0 || a.Excluded["inherited_legacy_requests"] != 3 ||
		a.Categories["dual"][0] != 1 || a.Categories["compaction_dual"][0] != 1 || a.Categories["native_only"][0] != 1 || a.Categories["legacy_only"][0] != 3 {
		t.Fatalf("a correct ledger must align: %s", a)
	}
	dropped := clone()
	delete(dropped, f.key("child", 3))
	if a := alignCodexTruth(f.truth, dropped, nil); a.clean() || a.SilentMissing != 1 || a.MissingTokens != [3]int64{110, 0, 1} {
		t.Fatalf("a child counted as inherited must fail: %s", a)
	}
	// Only the fork's last turn counted: the turn before it, begun in the
	// same second under its own context, went missing.
	lastOnly := clone()
	delete(lastOnly, f.key("fork", 9))
	if a := alignCodexTruth(f.truth, lastOnly, nil); a.clean() || a.SilentMissing != 1 || a.MissingTokens != [3]int64{120, 0, 1} {
		t.Fatalf("a fork that keeps only its last turn must fail: %s", a)
	}
	for name, at := range map[string]int{"dual": 4, "compaction": 7} {
		repeated := clone()
		repeated[f.key("parent", at)] = correct[f.key("parent", at-1)]
		if a := alignCodexTruth(f.truth, repeated, nil); a.clean() || a.Extra != 1 {
			t.Fatalf("%s counted in both forms must fail: %s", name, a)
		}
	}
	for name, record := range map[string]int{"copied under a parent turn": 3, "copied inside the wrapper": 6} {
		copied := clone()
		copied[f.key("fork", record)] = codexLedgerRequest{1000, 0, 1}
		if a := alignCodexTruth(f.truth, copied, nil); a.clean() || a.Extra != 1 {
			t.Fatalf("a request %s must fail: %s", name, a)
		}
	}
	wrong := clone()
	wrong[f.key("fork", 9)] = codexLedgerRequest{3620, 0, 4}
	if a := alignCodexTruth(f.truth, wrong, nil); a.clean() || a.Differing != 1 {
		t.Fatalf("a request with the cumulative total must fail: %s", a)
	}
}

// A withheld request is excused only where the candidate reported it: inside
// the reported span of that source, and no more requests than it reported.
func TestCodexRolloutAttributionReplayTruthBoundsReportedGaps(t *testing.T) {
	f := newCodexTruthFixture(t)
	created := codexTruthCreated(t)
	tokens := codexTruthTokens
	for _, name := range []string{"first", "second"} {
		f.add(name, f.meta(name, nil), f.start("turn", created), f.context("turn"),
			f.count(codexTruthAt, tokens(100, 0, 1), tokens(100, 0, 1)), f.count(codexTruthAt, tokens(200, 0, 1), tokens(300, 0, 2)),
			f.count(codexTruthAt, tokens(300, 0, 1), tokens(600, 0, 3)))
	}
	f.truth.settle()
	// The ledger lacks every request of both sources.
	none := map[codexTruthKey]codexLedgerRequest{}
	span := func(name string, first, last int, records int64) map[string]codexLedgerGap {
		return map[string]codexLedgerGap{name: {f.at[name][first], f.at[name][last], records}}
	}
	for _, tc := range []struct {
		name             string
		gaps             map[string]codexLedgerGap
		reported, silent int
	}{
		{"no gap reported", nil, 0, 6},
		{"a span excuses the requests inside it", span("first", 3, 4, 2), 2, 4},
		{"a span does not excuse the rest of its source", span("first", 3, 3, 3), 1, 5},
		{"a span does not excuse another source", span("first", 3, 5, 3), 3, 3},
		{"a span excuses no more requests than were reported", span("first", 3, 5, 2), 0, 6},
	} {
		a := alignCodexTruth(f.truth, none, tc.gaps)
		if a.Reported != tc.reported || a.SilentMissing != tc.silent || a.clean() {
			t.Errorf("%s: reported=%d silent=%d, want %d and %d: %s", tc.name, a.Reported, a.SilentMissing, tc.reported, tc.silent, a)
		}
	}
	whole := map[string]codexLedgerGap{"first": {f.at["first"][3], f.at["first"][5], 3}, "second": {f.at["second"][3], f.at["second"][5], 3}}
	if a := alignCodexTruth(f.truth, none, whole); !a.clean() || a.Reported != 6 {
		t.Fatalf("requests reported withheld are not silent omissions: %s", a)
	}
}

// The boundary rules the truth restates, one shape each, and the places it
// takes no position.
func TestCodexRolloutAttributionReplayTruthPlacesForkRecords(t *testing.T) {
	created := codexTruthCreated(t)
	tokens := codexTruthTokens
	for _, tc := range []struct {
		name                   string
		meta                   map[string]any
		body                   func(f *codexTruthFixture) []string
		local, open            []int
		inherited, withoutTurn int
	}{
		{name: "older startup is copied, same-second startup with context is local",
			meta: map[string]any{"forked_from_id": "parent"},
			body: func(f *codexTruthFixture) []string {
				return []string{f.start("copied", created-1), f.context("copied"), f.count(codexTruthAt, tokens(10, 0, 1), tokens(10, 0, 1)),
					f.start("own", created), f.context("own"), f.count(codexTruthAt, tokens(20, 0, 1), tokens(30, 0, 2))}
			}, local: []int{6}, inherited: 1},
		// A request between a startup and its own context has no turn yet. The
		// copied context before it does not lend it one.
		{name: "same-second startup without its own context wraps copies",
			meta: map[string]any{"forked_from_id": "parent"},
			body: func(f *codexTruthFixture) []string {
				return []string{f.start("wrapper", created), f.context("someone-else"), f.count(codexTruthAt, tokens(10, 0, 1), tokens(10, 0, 1)),
					f.start("own", created+5), f.count(codexTruthAt, tokens(15, 0, 1), tokens(25, 0, 2)), f.context("own"),
					f.count(codexTruthAt, tokens(20, 0, 1), tokens(45, 0, 3))}
			}, local: []int{7}, inherited: 1, withoutTurn: 1},
		{name: "undated startup and records before any startup stay open",
			meta: map[string]any{"forked_from_id": "parent"},
			body: func(f *codexTruthFixture) []string {
				return []string{f.context("early"), f.count(codexTruthAt, tokens(10, 0, 1), tokens(10, 0, 1)),
					f.start("undated", nil), f.context("undated"), f.count(codexTruthAt, tokens(20, 0, 1), tokens(30, 0, 2))}
			}, open: []int{2, 5}},
		{name: "own usage record ends the copied part",
			meta: map[string]any{"forked_from_id": "parent"},
			body: func(f *codexTruthFixture) []string {
				return []string{f.start("undated", nil), f.context("undated"), f.count(codexTruthAt, tokens(10, 0, 1), tokens(10, 0, 1)),
					f.record("child", "undated", "mine", tokens(20, 0, 1)), f.count(codexTruthAt, tokens(30, 0, 1), tokens(60, 0, 3))}
			}, local: []int{3, 4, 5}},
		{name: "token count before the ordinal marks a stamp and the turn stays local",
			meta: map[string]any{"forked_from_id": "parent", "subagent_history_start_ordinal": 4},
			body: func(f *codexTruthFixture) []string {
				return []string{f.start("first", created), f.context("first"), f.count(codexTruthAt, tokens(10, 0, 1), tokens(10, 0, 1)),
					f.start("own", created+2), f.context("own"), f.count(codexTruthAt, tokens(20, 0, 1), tokens(30, 0, 2))}
			}, local: []int{3, 6}},
		{name: "stamped ordinal ends a wrapper and starts local records",
			meta: map[string]any{"forked_from_id": "parent", "subagent_history_start_ordinal": 4},
			body: func(f *codexTruthFixture) []string {
				return []string{f.start("wrapper", created), f.count(codexTruthAt, tokens(10, 0, 1), tokens(10, 0, 1)),
					f.count(codexTruthAt, tokens(20, 0, 1), tokens(30, 0, 2)),
					f.context("resumed"), f.count(codexTruthAt, tokens(30, 0, 1), tokens(60, 0, 3))}
			}, local: []int{5}, inherited: 2},
		{name: "stamped ordinal ends a startup still waiting for its context",
			meta: map[string]any{"forked_from_id": "parent", "subagent_history_start_ordinal": 4},
			body: func(f *codexTruthFixture) []string {
				return []string{f.start("first", created), f.count(codexTruthAt, tokens(10, 0, 1), tokens(10, 0, 1)),
					f.count(codexTruthAt, tokens(20, 0, 1), tokens(30, 0, 2)),
					f.context("first"), f.count(codexTruthAt, tokens(30, 0, 1), tokens(60, 0, 3))}
			}, local: []int{5}, inherited: 2},
		{name: "stamped ordinal leaves records before any startup open",
			meta: map[string]any{"forked_from_id": "parent", "subagent_history_start_ordinal": 3},
			body: func(f *codexTruthFixture) []string {
				return []string{f.context("early"), f.count(codexTruthAt, tokens(10, 0, 1), tokens(10, 0, 1)),
					f.start("undated", nil), f.context("undated"), f.count(codexTruthAt, tokens(20, 0, 1), tokens(30, 0, 2))}
			}, local: []int{5}, open: []int{2}},
		{name: "binding ordinal decides a same-second parent turn without token counts",
			meta: map[string]any{"forked_from_id": "parent", "subagent_history_start_ordinal": 4},
			body: func(f *codexTruthFixture) []string {
				review := codexTruthLine(f.t, codexTruthAt, "event_msg", map[string]any{"type": "raw_response_completed",
					"response_id": "review", "token_usage": tokens(10, 0, 1), "guardian": map[string]any{"review_id": "review"}})
				return []string{f.start("parent-turn", created), f.context("parent-turn"), review,
					f.start("own", created), f.context("own"), f.count(codexTruthAt, tokens(20, 0, 1), tokens(20, 0, 2))}
			}, local: []int{6}},
		{name: "same shape without an ordinal reads the parent turn as local",
			meta: map[string]any{"forked_from_id": "parent"},
			body: func(f *codexTruthFixture) []string {
				review := codexTruthLine(f.t, codexTruthAt, "event_msg", map[string]any{"type": "raw_response_completed",
					"response_id": "review", "token_usage": tokens(10, 0, 1), "guardian": map[string]any{"review_id": "review"}})
				return []string{f.start("parent-turn", created), f.context("parent-turn"), review,
					f.start("own", created), f.context("own"), f.count(codexTruthAt, tokens(20, 0, 1), tokens(20, 0, 2))}
			}, local: []int{3, 6}},
		{name: "ordinal at the record count does not bind",
			meta: map[string]any{"forked_from_id": "parent", "subagent_history_start_ordinal": 4},
			body: func(f *codexTruthFixture) []string {
				return []string{f.start("own", created), f.context("own"), f.count(codexTruthAt, tokens(10, 0, 1), tokens(10, 0, 1))}
			}, local: []int{3}},
		{name: "ordinal written after later own work does not bind",
			meta: map[string]any{"forked_from_id": "parent", "subagent_history_start_ordinal": 7},
			body: func(f *codexTruthFixture) []string {
				return []string{f.start("own", created), f.context("own"), f.count(codexTruthAt, tokens(10, 0, 1), tokens(10, 0, 1)),
					f.start("later", created+1), f.context("later"), f.count(codexTruthAt, tokens(20, 0, 1), tokens(30, 0, 2)),
					f.start("last", created+9), f.context("last"), f.count(codexTruthAt, tokens(30, 0, 1), tokens(60, 0, 3))}
			}, local: []int{3, 6, 9}},
		{name: "helper without a fork marker shows its own work by a same-second startup",
			meta: map[string]any{"parent_thread_id": "parent", "subagent_history_start_ordinal": 4},
			body: func(f *codexTruthFixture) []string {
				return []string{f.start("own", created), f.context("own"), f.count(codexTruthAt, tokens(10, 0, 1), tokens(10, 0, 1)),
					f.start("later", created+9), f.context("later"), f.count(codexTruthAt, tokens(20, 0, 1), tokens(30, 0, 2))}
			}, local: []int{3, 6}},
		{name: "helper with a binding ordinal",
			meta: map[string]any{"parent_thread_id": "parent", "subagent_history_start_ordinal": 3},
			body: func(f *codexTruthFixture) []string {
				return []string{f.context("parent-turn"), f.count(codexTruthAt, tokens(10, 0, 1), tokens(10, 0, 1)),
					f.start("own", created), f.context("own"), f.count(codexTruthAt, tokens(20, 0, 1), tokens(30, 0, 2))}
			}, local: []int{5}, inherited: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexTruthFixture(t)
			f.add("child", append([]string{f.meta("child", tc.meta)}, tc.body(f)...)...)
			f.truth.settle()
			keys := func(records []int) map[codexTruthKey]bool {
				out := map[codexTruthKey]bool{}
				for _, record := range records {
					out[f.key("child", record)] = true
				}
				return out
			}
			local, open := keys(tc.local), keys(tc.open)
			for key := range f.truth.Requests {
				if !local[key] {
					t.Errorf("unexpected local request at %d", key.Offset)
				}
			}
			for key := range f.truth.Open {
				if !open[key] {
					t.Errorf("unexpected open request at %d", key.Offset)
				}
			}
			if len(f.truth.Requests) != len(local) || len(f.truth.Open) != len(open) ||
				f.truth.Excluded["inherited_legacy_requests"] != tc.inherited || f.truth.Excluded["legacy_requests_without_turn"] != tc.withoutTurn {
				t.Fatalf("local=%d open=%d excluded=%v, want local=%d open=%d inherited=%d without turn=%d",
					len(f.truth.Requests), len(f.truth.Open), f.truth.Excluded, len(local), len(open), tc.inherited, tc.withoutTurn)
			}
		})
	}
}

// An open request is reported either way and never an error. A copy counted
// as local and an excluded request with no original are found without the
// boundary rules.
func TestCodexRolloutAttributionReplayTruthCrossChecksCopies(t *testing.T) {
	f := newCodexTruthFixture(t)
	created := codexTruthCreated(t)
	tokens := codexTruthTokens
	f.add("parent", f.meta("parent", nil), f.start("turn", created-900), f.context("turn"),
		f.count(codexTruthAt, tokens(1000, 0, 1), tokens(1000, 0, 1)), f.count(codexTruthAt, tokens(2000, 0, 1), tokens(3000, 0, 2)))
	// The fork copies both parent requests. The first sits under an older
	// startup. The second sits under a startup of the fork's own second with
	// its own context, which the boundary reads as local. One more copied
	// request has no original, and one request is the fork's own.
	f.add("fork", f.meta("fork", map[string]any{"forked_from_id": "parent"}), f.start("turn", created-900), f.context("turn"),
		f.count(codexTruthAt, tokens(1000, 0, 1), tokens(1000, 0, 1)), f.count(codexTruthAt, tokens(700, 0, 1), tokens(1700, 0, 2)),
		f.start("misread", created), f.context("misread"), f.count(codexTruthAt, tokens(2000, 0, 1), tokens(3000, 0, 2)),
		f.count(codexTruthAt, tokens(50, 0, 1), tokens(3050, 0, 3)))
	f.add("undated", f.meta("undated", map[string]any{"forked_from_id": "parent"}), f.start("turn", nil), f.context("turn"),
		f.count(codexTruthAt, tokens(60, 0, 1), tokens(60, 0, 1)))
	f.truth.settle()
	ledger := map[codexTruthKey]codexLedgerRequest{
		f.key("parent", 3): {1000, 0, 1}, f.key("parent", 4): {2000, 0, 1},
		f.key("fork", 7): {1300, 0, 0}, f.key("fork", 8): {50, 0, 1},
	}
	a := alignCodexTruth(f.truth, ledger, nil)
	if !a.clean() || a.Open != 1 || a.OpenCounted != 0 || a.ForkLocalCopies != 1 || a.InheritedUnique != 1 || a.InheritedUniqueTokens != [3]int64{700, 0, 1} {
		t.Fatalf("cross-check: %s", a)
	}
	ledger[f.key("undated", 3)] = codexLedgerRequest{60, 0, 1}
	if a := alignCodexTruth(f.truth, ledger, nil); !a.clean() || a.Open != 1 || a.OpenCounted != 1 {
		t.Fatalf("an open request the ledger counts is reported, not failed: %s", a)
	}
}

// The replay entry fails on a count that excuses or questions a request
// unless the expectation for the copy names it.
func TestCodexRolloutAttributionReplayExpectationBoundsTheAlignment(t *testing.T) {
	a := codexTruthAlignment{Truth: 5, Reported: 2, Open: 1, ForkLocalCopies: 1, InheritedUnique: 3}
	for _, tc := range []struct {
		expect   string
		problems int
	}{
		{"", 3},
		{"reported_gap=2", 2},
		{"reported_gap=2,open=1,fork_local_copies=1", 0},
		{"reported_gap=2,open=1,fork_local_copies=1,requests=5,inherited_unique=3", 0},
		{"reported_gap=2,open=1,fork_local_copies=1,requests=6", 1},
		{"reported_gap=2,open=1,fork_local_copies=1,inherited_unique=2", 1},
		{"reported_gap=3,open=0,fork_local_copies=0", 3},
	} {
		expect, err := parseCodexReplayExpectation(tc.expect)
		if err != nil {
			t.Fatal(err)
		}
		if got := a.unexpected(expect); len(got) != tc.problems {
			t.Errorf("expect %q: problems=%v, want %d", tc.expect, got, tc.problems)
		}
	}
	for _, raw := range []string{"reported_gap", "reported_gap=x", "reported_gap=-1", "unknown=1", "open=1,open=1"} {
		if _, err := parseCodexReplayExpectation(raw); err == nil {
			t.Errorf("%q must be rejected", raw)
		}
	}
	if (codexTruthAlignment{Truth: 5}).unexpected(nil) != nil {
		t.Error("an alignment that excuses nothing needs no expectation")
	}
}
