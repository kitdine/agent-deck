package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/store"
)

// acceptanceTokens holds the 4 core Claude token columns plus optional 5m/1h
// cache-creation splits for independent reconciliation and baseline diffs.
type acceptanceTokens struct {
	Input, Output, CacheRead, CacheCreation int64
	Write5m, Write1h                        int64
}

func (a acceptanceTokens) add(b acceptanceTokens) acceptanceTokens {
	return acceptanceTokens{
		Input:         a.Input + b.Input,
		Output:        a.Output + b.Output,
		CacheRead:     a.CacheRead + b.CacheRead,
		CacheCreation: a.CacheCreation + b.CacheCreation,
		Write5m:       a.Write5m + b.Write5m,
		Write1h:       a.Write1h + b.Write1h,
	}
}

func (a acceptanceTokens) sub(b acceptanceTokens) acceptanceTokens {
	return acceptanceTokens{
		Input:         a.Input - b.Input,
		Output:        a.Output - b.Output,
		CacheRead:     a.CacheRead - b.CacheRead,
		CacheCreation: a.CacheCreation - b.CacheCreation,
		Write5m:       a.Write5m - b.Write5m,
		Write1h:       a.Write1h - b.Write1h,
	}
}

func (a acceptanceTokens) core() [4]int64 {
	return [4]int64{a.Input, a.Output, a.CacheRead, a.CacheCreation}
}

func (a acceptanceTokens) coreNonZero() bool {
	return a.Input != 0 || a.Output != 0 || a.CacheRead != 0 || a.CacheCreation != 0
}

type acceptanceBucketKey struct {
	Day, Session, Model string
}

type independentExpectedCall struct {
	Session, RequestID, Model, Day string
	ReturnedAt                     time.Time
	Tokens                         acceptanceTokens
}

type acceptanceSampleClass string

const (
	classSingleAttributable acceptanceSampleClass = "single_attributable"
	classMultiSumOnly       acceptanceSampleClass = "multi_sum_only"
	classNoPriorCostState   acceptanceSampleClass = "no_prior_cost_state"
	classMixedOtherUsage    acceptanceSampleClass = "mixed_other_usage"
)

// independentCollectExpectedCalls reads raw .record files directly without
// invoking production parser or pricing code, returning the independent
// expected compact calls that satisfy standalone, non-zero admission rules.
func independentCollectExpectedCalls(t *testing.T, home string) []independentExpectedCall {
	t.Helper()
	root := filepath.Join(home, ".claude", "projects")
	var files []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl.record") {
			return nil
		}
		if filepath.Base(filepath.Dir(path)) != "model-calls" ||
			filepath.Base(filepath.Dir(filepath.Dir(path))) != "subagents" {
			return nil
		}
		files = append(files, path)
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	slices.Sort(files)

	type reqKey struct{ session, req string }
	seen := make(map[reqKey]independentExpectedCall)
	var ordered []reqKey

	for _, path := range files {
		sessionDir := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		type sentRec struct {
			model, source, session string
		}
		sends := make(map[string]sentRec)
		for line := range bytes.Lines(raw) {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			var obj map[string]any
			if json.Unmarshal(line, &obj) != nil {
				continue
			}
			if obj["type"] != "attachment" {
				continue
			}
			att, _ := obj["attachment"].(map[string]any)
			if att == nil || att["type"] != "model_call" {
				continue
			}
			source, _ := att["source"].(string)
			session, _ := obj["sessionId"].(string)
			if sent, ok := att["sent"].(map[string]any); ok {
				uuid, _ := obj["uuid"].(string)
				model, _ := sent["model"].(string)
				if uuid != "" {
					sends[uuid] = sentRec{model: model, source: source, session: session}
				}
			}
			came, ok := att["came"].(map[string]any)
			if !ok || source != "compact" {
				continue
			}
			parent, _ := obj["parentUuid"].(string)
			sent, paired := sends[parent]
			if !paired || sent.source != "compact" || sent.session != session || session != sessionDir {
				continue
			}
			answered, _ := came["isAnswered"].(bool)
			reqID, _ := came["requestId"].(string)
			ts, _ := obj["timestamp"].(string)
			at, err := time.Parse(time.RFC3339Nano, ts)
			if !answered || reqID == "" || sent.model == "" || sent.model == "<synthetic>" || err != nil {
				continue
			}
			usageObj, _ := came["usage"].(map[string]any)
			if usageObj == nil {
				continue
			}
			readInt := func(m map[string]any, k string) (int64, bool) {
				v, ok := m[k]
				if !ok {
					return 0, false
				}
				f, ok := v.(float64)
				if !ok || f < 0 || math.Trunc(f) != f {
					return 0, false
				}
				return int64(f), true
			}
			inTok, ok1 := readInt(usageObj, "input_tokens")
			outTok, ok2 := readInt(usageObj, "output_tokens")
			crTok, ok3 := readInt(usageObj, "cache_read_input_tokens")
			ccTok, ok4 := readInt(usageObj, "cache_creation_input_tokens")
			if !ok1 || !ok2 || !ok3 || !ok4 {
				continue
			}
			tok := acceptanceTokens{Input: inTok, Output: outTok, CacheRead: crTok, CacheCreation: ccTok}
			if !tok.coreNonZero() {
				continue
			}
			if ccObj, ok := usageObj["cache_creation"].(map[string]any); ok {
				if v, ok := readInt(ccObj, "ephemeral_5m_input_tokens"); ok {
					tok.Write5m = v
				}
				if v, ok := readInt(ccObj, "ephemeral_1h_input_tokens"); ok {
					tok.Write1h = v
				}
			}
			key := reqKey{session: session, req: reqID}
			if _, exists := seen[key]; !exists {
				seen[key] = independentExpectedCall{
					Session:    session,
					RequestID:  reqID,
					Model:      sent.model,
					Day:        at.UTC().Format(time.DateOnly),
					ReturnedAt: at.UTC(),
					Tokens:     tok,
				}
				ordered = append(ordered, key)
			}
		}
	}
	out := make([]independentExpectedCall, 0, len(ordered))
	for _, k := range ordered {
		out = append(out, seen[k])
	}
	return out
}

// independentReconcileSession implements the reconciliation method fixed in
// docs/topics/claude-compact-usage/architecture.md ("核账方法与四类样本")
// directly over raw main-session JSONL and raw compact calls.
func independentReconcileSession(t *testing.T, mainJSONL string, calls []independentExpectedCall) (classes map[string]acceptanceSampleClass, controlIntervals, controlNonZero, controlEqualCompact int) {
	t.Helper()
	raw, err := os.ReadFile(mainJSONL)
	if err != nil {
		t.Fatal(err)
	}
	type costStateSnap struct {
		startTime  int64
		at         time.Time
		modelUsage map[string][4]int64
		assistCum  map[string][4]int64
	}
	type assistKey struct{ msgID, reqID string }
	seenAssist := make(map[assistKey]struct {
		model string
		core  [4]int64
	})
	assistCum := make(map[string][4]int64)
	cloneCore := func(src map[string][4]int64) map[string][4]int64 {
		dst := make(map[string][4]int64, len(src))
		for k, v := range src {
			dst[k] = v
		}
		return dst
	}
	addCore := func(a, b [4]int64) [4]int64 {
		return [4]int64{a[0] + b[0], a[1] + b[1], a[2] + b[2], a[3] + b[3]}
	}
	subCore := func(a, b [4]int64) [4]int64 {
		return [4]int64{a[0] - b[0], a[1] - b[1], a[2] - b[2], a[3] - b[3]}
	}

	var lastTime time.Time
	var snaps []costStateSnap
	for line := range bytes.Lines(raw) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var obj map[string]any
		if json.Unmarshal(line, &obj) != nil {
			continue
		}
		if ts, ok := obj["timestamp"].(string); ok {
			if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
				lastTime = parsed.UTC()
			}
		}
		switch obj["type"] {
		case "assistant":
			msg, _ := obj["message"].(map[string]any)
			if msg == nil {
				continue
			}
			usageObj, _ := msg["usage"].(map[string]any)
			msgID, _ := msg["id"].(string)
			model, _ := msg["model"].(string)
			reqID, _ := obj["requestId"].(string)
			if usageObj == nil || msgID == "" || model == "" {
				continue
			}
			getInt := func(k string) int64 {
				f, _ := usageObj[k].(float64)
				return int64(f)
			}
			core := [4]int64{
				getInt("input_tokens"),
				getInt("output_tokens"),
				getInt("cache_read_input_tokens"),
				getInt("cache_creation_input_tokens"),
			}
			k := assistKey{msgID: msgID, reqID: reqID}
			if prev, exists := seenAssist[k]; exists {
				assistCum[prev.model] = subCore(assistCum[prev.model], prev.core)
			}
			seenAssist[k] = struct {
				model string
				core  [4]int64
			}{model: model, core: core}
			assistCum[model] = addCore(assistCum[model], core)
		case "cost-state":
			mu, _ := obj["modelUsage"].(map[string]any)
			st, ok := obj["startTime"].(float64)
			if mu == nil || !ok || lastTime.IsZero() {
				continue
			}
			parsedMU := make(map[string][4]int64, len(mu))
			for model, v := range mu {
				m, _ := v.(map[string]any)
				if m == nil {
					continue
				}
				getInt := func(k string) int64 {
					f, _ := m[k].(float64)
					return int64(f)
				}
				parsedMU[model] = [4]int64{
					getInt("inputTokens"),
					getInt("outputTokens"),
					getInt("cacheReadInputTokens"),
					getInt("cacheCreationInputTokens"),
				}
			}
			snaps = append(snaps, costStateSnap{
				startTime:  int64(st),
				at:         lastTime,
				modelUsage: parsedMU,
				assistCum:  cloneCore(assistCum),
			})
		}
	}

	type interval struct {
		from, to time.Time
		residual map[string][4]int64
		calls    []independentExpectedCall
	}
	var intervals []interval
	for i := 1; i < len(snaps); i++ {
		prev, cur := snaps[i-1], snaps[i]
		if prev.startTime != cur.startTime {
			continue
		}
		models := make(map[string]bool)
		for m := range prev.modelUsage {
			models[m] = true
		}
		for m := range cur.modelUsage {
			models[m] = true
		}
		for m := range prev.assistCum {
			models[m] = true
		}
		for m := range cur.assistCum {
			models[m] = true
		}
		res := make(map[string][4]int64)
		for m := range models {
			costDelta := subCore(cur.modelUsage[m], prev.modelUsage[m])
			assistDelta := subCore(cur.assistCum[m], prev.assistCum[m])
			diff := subCore(costDelta, assistDelta)
			if diff != ([4]int64{}) {
				res[m] = diff
			}
		}
		intervals = append(intervals, interval{from: prev.at, to: cur.at, residual: res})
	}

	classes = make(map[string]acceptanceSampleClass, len(calls))
	compactTuples := make(map[[4]int64]bool, len(calls))
	for _, c := range calls {
		compactTuples[c.Tokens.core()] = true
		placed := false
		for i := range intervals {
			if !c.ReturnedAt.Before(intervals[i].from) && !c.ReturnedAt.After(intervals[i].to) {
				intervals[i].calls = append(intervals[i].calls, c)
				placed = true
				break
			}
		}
		if !placed {
			classes[c.RequestID] = classNoPriorCostState
		}
	}

	for _, iv := range intervals {
		if len(iv.calls) == 0 {
			controlIntervals++
			if len(iv.residual) > 0 {
				controlNonZero++
				for _, tuple := range iv.residual {
					if compactTuples[tuple] {
						controlEqualCompact++
					}
				}
			}
			continue
		}
		if len(iv.calls) == 1 {
			c := iv.calls[0]
			if len(iv.residual) == 1 && iv.residual[c.Model] == c.Tokens.core() {
				classes[c.RequestID] = classSingleAttributable
			} else {
				classes[c.RequestID] = classMixedOtherUsage
			}
			continue
		}
		sumByModel := make(map[string][4]int64)
		for _, c := range iv.calls {
			sumByModel[c.Model] = addCore(sumByModel[c.Model], c.Tokens.core())
		}
		matched := len(sumByModel) == len(iv.residual)
		if matched {
			for m, sum := range sumByModel {
				if iv.residual[m] != sum {
					matched = false
					break
				}
			}
		}
		cls := classMixedOtherUsage
		if matched {
			cls = classMultiSumOnly
		}
		for _, c := range iv.calls {
			classes[c.RequestID] = cls
		}
	}
	return classes, controlIntervals, controlNonZero, controlEqualCompact
}

func queryClaudeAttribution(t *testing.T, s *Service) map[acceptanceBucketKey]acceptanceTokens {
	t.Helper()
	rows, err := s.Store.DB.Query(`SELECT substr(event_at,1,10),session_id,model,
	  sum(input_tokens),sum(output_tokens),sum(cache_read_tokens),sum(cache_creation_tokens),
	  sum(cache_write_5m_tokens),sum(cache_write_1h_tokens)
	  FROM usage_events WHERE client='claude'
	  GROUP BY substr(event_at,1,10),session_id,model`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := make(map[acceptanceBucketKey]acceptanceTokens)
	for rows.Next() {
		var k acceptanceBucketKey
		var tok acceptanceTokens
		if err := rows.Scan(&k.Day, &k.Session, &k.Model, &tok.Input, &tok.Output, &tok.CacheRead, &tok.CacheCreation, &tok.Write5m, &tok.Write1h); err != nil {
			t.Fatal(err)
		}
		out[k] = tok
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func diffAttribution(after, before map[acceptanceBucketKey]acceptanceTokens) map[acceptanceBucketKey]acceptanceTokens {
	delta := make(map[acceptanceBucketKey]acceptanceTokens)
	seen := make(map[acceptanceBucketKey]bool)
	for k := range after {
		seen[k] = true
	}
	for k := range before {
		seen[k] = true
	}
	for k := range seen {
		d := after[k].sub(before[k])
		if d != (acceptanceTokens{}) {
			delta[k] = d
		}
	}
	return delta
}

func expectedAttribution(calls []independentExpectedCall) map[acceptanceBucketKey]acceptanceTokens {
	out := make(map[acceptanceBucketKey]acceptanceTokens)
	for _, c := range calls {
		k := acceptanceBucketKey{Day: c.Day, Session: c.Session, Model: c.Model}
		out[k] = out[k].add(c.Tokens)
	}
	return out
}

func acceptanceCostStateLine(startTime int64, modelUsage map[string][4]int64) string {
	mu := make(map[string]map[string]int64, len(modelUsage))
	for m, c := range modelUsage {
		mu[m] = map[string]int64{
			"inputTokens":              c[0],
			"outputTokens":             c[1],
			"cacheReadInputTokens":     c[2],
			"cacheCreationInputTokens": c[3],
		}
	}
	raw, _ := json.Marshal(map[string]any{
		"type":       "cost-state",
		"startTime":  startTime,
		"modelUsage": mu,
	})
	return string(raw)
}

func acceptanceAssistantLine(session, msgID, reqID, model, at string, tok acceptanceTokens, includeSplit bool) string {
	usage := map[string]any{
		"input_tokens":                tok.Input,
		"output_tokens":               tok.Output,
		"cache_read_input_tokens":     tok.CacheRead,
		"cache_creation_input_tokens": tok.CacheCreation,
	}
	if includeSplit {
		usage["cache_creation"] = map[string]int64{
			"ephemeral_5m_input_tokens": tok.Write5m,
			"ephemeral_1h_input_tokens": tok.Write1h,
		}
	}
	obj := map[string]any{
		"type":      "assistant",
		"sessionId": session,
		"timestamp": at,
		"version":   "2.1.340",
		"message": map[string]any{
			"id":    msgID,
			"role":  "assistant",
			"model": model,
			"usage": usage,
		},
	}
	if reqID != "" {
		obj["requestId"] = reqID
	}
	raw, _ := json.Marshal(obj)
	return string(raw)
}

func acceptanceCompactPair(session, uuid, reqID, model, sentAt, cameAt string, tok acceptanceTokens, includeSplit bool, iterations []map[string]any) string {
	sent, _ := json.Marshal(map[string]any{
		"type":      "attachment",
		"uuid":      uuid,
		"sessionId": session,
		"timestamp": sentAt,
		"version":   "2.1.340",
		"attachment": map[string]any{
			"type":   "model_call",
			"source": "compact",
			"sent":   map[string]any{"model": model},
		},
	})
	usage := map[string]any{
		"input_tokens":                tok.Input,
		"output_tokens":               tok.Output,
		"cache_read_input_tokens":     tok.CacheRead,
		"cache_creation_input_tokens": tok.CacheCreation,
	}
	if includeSplit {
		usage["cache_creation"] = map[string]int64{
			"ephemeral_5m_input_tokens": tok.Write5m,
			"ephemeral_1h_input_tokens": tok.Write1h,
		}
	}
	if len(iterations) > 0 {
		usage["iterations"] = iterations
	}
	came, _ := json.Marshal(map[string]any{
		"type":       "attachment",
		"uuid":       uuid + "-ret",
		"parentUuid": uuid,
		"sessionId":  session,
		"timestamp":  cameAt,
		"version":    "2.1.340",
		"attachment": map[string]any{
			"type":   "model_call",
			"source": "compact",
			"came": map[string]any{
				"requestId":  reqID,
				"isAnswered": true,
				"usage":      usage,
			},
		},
	})
	return string(sent) + "\n" + string(came)
}

// TestClaudeCompactAcceptanceFourSampleClasses exercises all four
// reconciliation classes from architecture.md ("核账方法与四类样本") plus a
// non-compact control interval, verifying independent raw-file expectations
// against both a total baseline (all .record omitted) and per-call single-item
// baselines (each target call omitted independently).
func TestClaudeCompactAcceptanceFourSampleClasses(t *testing.T) {
	const (
		session = "sess-4classes"
		mOpus   = "claude-opus-5-5"
		mSonnet = "claude-sonnet-4-6"
	)

	type compactSpec struct {
		req, model, sentAt, cameAt string
		tok                        acceptanceTokens
		wantClass                  acceptanceSampleClass
	}
	specs := []compactSpec{
		// Class 3: no prior cost-state with same startTime (before first cost-state).
		{
			req: "req-noprior", model: mOpus,
			sentAt: "2026-12-20T09:58:00Z", cameAt: "2026-12-20T09:59:00Z",
			tok:       acceptanceTokens{Input: 100, Output: 40, CacheRead: 1000, CacheCreation: 50, Write5m: 10, Write1h: 40},
			wantClass: classNoPriorCostState,
		},
		// Class 1: single attributable compact call in interval [10:00, 10:10].
		{
			req: "req-single", model: mOpus,
			sentAt: "2026-12-20T10:04:00Z", cameAt: "2026-12-20T10:05:00Z",
			tok:       acceptanceTokens{Input: 200, Output: 80, CacheRead: 2000, CacheCreation: 60, Write5m: 20, Write1h: 40},
			wantClass: classSingleAttributable,
		},
		// Class 2: two compact calls in interval [10:10, 10:20] whose sum equals residual.
		{
			req: "req-multi-1", model: mOpus,
			sentAt: "2026-12-20T10:12:00Z", cameAt: "2026-12-20T10:13:00Z",
			tok:       acceptanceTokens{Input: 120, Output: 50, CacheRead: 1500, CacheCreation: 30, Write5m: 30, Write1h: 0},
			wantClass: classMultiSumOnly,
		},
		{
			req: "req-multi-2", model: mSonnet,
			sentAt: "2026-12-20T10:15:00Z", cameAt: "2026-12-20T10:16:00Z",
			tok:       acceptanceTokens{Input: 90, Output: 35, CacheRead: 800, CacheCreation: 25, Write5m: 5, Write1h: 20},
			wantClass: classMultiSumOnly,
		},
		// Class 4: compact call in interval [10:20, 10:30] whose residual also includes
		// unattributable extra tokens (e.g. +999 input / +777 output) that must NOT be
		// allocated or priced to any model or day.
		{
			req: "req-mixed", model: mSonnet,
			sentAt: "2026-12-21T10:24:00Z", cameAt: "2026-12-21T10:25:00Z",
			tok:       acceptanceTokens{Input: 150, Output: 65, CacheRead: 900, CacheCreation: 45, Write5m: 15, Write1h: 30},
			wantClass: classMixedOtherUsage,
		},
	}

	buildFixture := func(t *testing.T, omitAllRecords bool, omitRequest string) (*Service, string) {
		t.Helper()
		s := identityService(t)
		mainPath := claudeProjectPath(s, session+".jsonl")
		a1 := acceptanceTokens{Input: 30, Output: 10, CacheRead: 100, CacheCreation: 5}
		a2 := acceptanceTokens{Input: 40, Output: 20, CacheRead: 200, CacheCreation: 10}
		a3 := acceptanceTokens{Input: 50, Output: 25, CacheRead: 300, CacheCreation: 15}
		a4 := acceptanceTokens{Input: 60, Output: 30, CacheRead: 400, CacheCreation: 20}
		// Cumulative cost-state snapshots (all same startTime=1700000000).
		// Snapshot 0 @ 10:00: baseline after a1 (plus prior no-prior call already included).
		s0Opus := [4]int64{130, 50, 1100, 55}
		// Snapshot 1 @ 10:10: +a2 + req-single (Opus).
		s1Opus := [4]int64{s0Opus[0] + 40 + 200, s0Opus[1] + 20 + 80, s0Opus[2] + 200 + 2000, s0Opus[3] + 10 + 60}
		// Snapshot 2 @ 10:20: +a3 + req-multi-1 (Opus) + req-multi-2 (Sonnet).
		s2Opus := [4]int64{s1Opus[0] + 50 + 120, s1Opus[1] + 25 + 50, s1Opus[2] + 300 + 1500, s1Opus[3] + 15 + 30}
		s2Sonnet := [4]int64{90, 35, 800, 25}
		// Snapshot 3 @ 10:30 (next day): +a4 + req-mixed (Sonnet) + UNATTRIBUTABLE extra (+999,+777,+555,+333).
		s3Opus := [4]int64{s2Opus[0] + 60, s2Opus[1] + 30, s2Opus[2] + 400, s2Opus[3] + 20}
		s3Sonnet := [4]int64{s2Sonnet[0] + 150 + 999, s2Sonnet[1] + 65 + 777, s2Sonnet[2] + 900 + 555, s2Sonnet[3] + 45 + 333}
		// Snapshot 4 @ 10:40 (control interval, no compact calls, small non-zero residual +7,+3,+0,+0).
		s4Opus := [4]int64{s3Opus[0] + 7, s3Opus[1] + 3, s3Opus[2], s3Opus[3]}
		s4Sonnet := s3Sonnet

		mainLines := []string{
			acceptanceAssistantLine(session, "msg-1", "areg-1", mOpus, "2026-12-20T10:00:00Z", a1, false),
			acceptanceCostStateLine(1700000000, map[string][4]int64{mOpus: s0Opus}),
			acceptanceAssistantLine(session, "msg-2", "areg-2", mOpus, "2026-12-20T10:10:00Z", a2, false),
			acceptanceCostStateLine(1700000000, map[string][4]int64{mOpus: s1Opus}),
			acceptanceAssistantLine(session, "msg-3", "areg-3", mOpus, "2026-12-20T10:20:00Z", a3, false),
			acceptanceCostStateLine(1700000000, map[string][4]int64{mOpus: s2Opus, mSonnet: s2Sonnet}),
			acceptanceAssistantLine(session, "msg-4", "areg-4", mOpus, "2026-12-21T10:30:00Z", a4, false),
			acceptanceCostStateLine(1700000000, map[string][4]int64{mOpus: s3Opus, mSonnet: s3Sonnet}),
			`{"type":"user","sessionId":"` + session + `","timestamp":"2026-12-21T10:40:00Z","message":{"role":"user","content":"ping"}}`,
			acceptanceCostStateLine(1700000000, map[string][4]int64{mOpus: s4Opus, mSonnet: s4Sonnet}),
		}
		writeSource(t, mainPath, mainLines...)

		if !omitAllRecords {
			var recLines []string
			for i, sp := range specs {
				if sp.req == omitRequest {
					continue
				}
				recLines = append(recLines, acceptanceCompactPair(session, fmt.Sprintf("u-%d", i), sp.req, sp.model, sp.sentAt, sp.cameAt, sp.tok, true, nil))
			}
			if len(recLines) > 0 {
				writeSource(t, claudeRecordPath(s, session), recLines...)
			}
		}
		return s, mainPath
	}

	// 1. Independent expectation & four-class reconciliation on the full fixture.
	fullSvc, mainPath := buildFixture(t, false, "")
	expected := independentCollectExpectedCalls(t, fullSvc.Home)
	if len(expected) != len(specs) {
		t.Fatalf("independent expected calls = %d, want %d", len(expected), len(specs))
	}
	classes, ctrlTotal, ctrlNonZero, ctrlEqual := independentReconcileSession(t, mainPath, expected)
	for _, sp := range specs {
		if got := classes[sp.req]; got != sp.wantClass {
			t.Fatalf("call %s classified as %q, want %q", sp.req, got, sp.wantClass)
		}
	}
	if ctrlTotal != 1 || ctrlNonZero != 1 || ctrlEqual != 0 {
		t.Fatalf("control intervals = (total=%d, nonZero=%d, equalCompact=%d), want (1, 1, 0)", ctrlTotal, ctrlNonZero, ctrlEqual)
	}

	// 2. Total baseline: independent fresh store with all .record files omitted.
	baseSvc, _ := buildFixture(t, true, "")
	scanFacts(t, baseSvc)
	totalBaseline := queryClaudeAttribution(t, baseSvc)

	// 3. Full scan on clean store; compare net delta against independent expected list.
	scanFacts(t, fullSvc)
	fullAttr := queryClaudeAttribution(t, fullSvc)
	gotTotalDelta := diffAttribution(fullAttr, totalBaseline)
	wantTotalDelta := expectedAttribution(expected)
	if !reflect.DeepEqual(gotTotalDelta, wantTotalDelta) {
		t.Fatalf("total net delta mismatch:\ngot:  %+v\nwant: %+v", gotTotalDelta, wantTotalDelta)
	}
	// Verify mixed/unattributable extra residual (+999,+777,+555,+333) was never added.
	mixedBucket := acceptanceBucketKey{Day: "2026-12-21", Session: session, Model: mSonnet}
	if gotTotalDelta[mixedBucket] != specs[4].tok {
		t.Fatalf("mixed bucket = %+v, want exact .record tokens %+v (no residual allocation)", gotTotalDelta[mixedBucket], specs[4].tok)
	}

	// 4. Per-call single-item baseline: omit each call independently from a fresh store.
	for _, call := range expected {
		t.Run("single-item-baseline/"+call.RequestID, func(t *testing.T) {
			singleBase, _ := buildFixture(t, false, call.RequestID)
			scanFacts(t, singleBase)
			gotSingleDelta := diffAttribution(fullAttr, queryClaudeAttribution(t, singleBase))
			wantSingleDelta := expectedAttribution([]independentExpectedCall{call})
			if !reflect.DeepEqual(gotSingleDelta, wantSingleDelta) {
				t.Fatalf("single-item net delta for %s:\ngot:  %+v\nwant: %+v", call.RequestID, gotSingleDelta, wantSingleDelta)
			}
		})
	}

	// 5. Repeat scan, targeted reread, and rebuild produce zero net delta.
	fullSvc = assertClaudeStable(t, fullSvc)
	recordPath := claudeRecordPath(fullSvc, session)
	tx, err := fullSvc.Store.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(ingest.MarkReplay(t.Context(), tx, sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, recordPath), ingest.DomainUsage, ingest.ReasonEvidence), tx.Commit()); err != nil {
		t.Fatal(err)
	}
	assertNoUsageChange(t, scanFacts(t, fullSvc))
	if after := queryClaudeAttribution(t, fullSvc); !reflect.DeepEqual(after, fullAttr) {
		t.Fatalf("targeted reread changed attribution:\ngot:  %+v\nwant: %+v", after, fullAttr)
	}
	// 6. Removal, truncation, restore, and rebuild never withdraw or duplicate usage.
	origRecord, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(recordPath); err != nil {
		t.Fatal(err)
	}
	assertNoUsageChange(t, scanFacts(t, fullSvc))
	if after := queryClaudeAttribution(t, fullSvc); !reflect.DeepEqual(after, fullAttr) {
		t.Fatalf("removal altered attribution:\ngot:  %+v\nwant: %+v", after, fullAttr)
	}
	if err := os.WriteFile(recordPath, origRecord, 0o600); err != nil {
		t.Fatal(err)
	}
	assertNoUsageChange(t, scanFacts(t, fullSvc))
	if after := queryClaudeAttribution(t, fullSvc); !reflect.DeepEqual(after, fullAttr) {
		t.Fatalf("restore altered attribution:\ngot:  %+v\nwant: %+v", after, fullAttr)
	}
	// Truncate the record down to only its first call (first 2 lines); the 4
	// omitted calls must detach and remain counted across scan and rebuild.
	origLines := strings.Split(strings.TrimRight(string(origRecord), "\n"), "\n")
	truncated := strings.Join(origLines[:2], "\n") + "\n"
	if err := os.WriteFile(recordPath, []byte(truncated), 0o600); err != nil {
		t.Fatal(err)
	}
	assertNoUsageChange(t, scanFacts(t, fullSvc))
	if after := queryClaudeAttribution(t, fullSvc); !reflect.DeepEqual(after, fullAttr) {
		t.Fatalf("truncation altered attribution:\ngot:  %+v\nwant: %+v", after, fullAttr)
	}
	detachedPath := sourceid.Detached(sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, recordPath)).Stored
	if n := identityCount(t, fullSvc, `SELECT count(*) FROM usage_events WHERE source_path=?`, detachedPath); n != 4 {
		t.Fatalf("truncated record detached %d events, want 4", n)
	}
	assertNoUsageChange(t, rebuildUsage(t, fullSvc))
	if after := queryClaudeAttribution(t, fullSvc); !reflect.DeepEqual(after, fullAttr) {
		t.Fatalf("rebuild after truncation altered attribution:\ngot:  %+v\nwant: %+v", after, fullAttr)
	}
	if err := os.WriteFile(recordPath, origRecord, 0o600); err != nil {
		t.Fatal(err)
	}
	assertNoUsageChange(t, scanFacts(t, fullSvc))
	if n := identityCount(t, fullSvc, `SELECT count(*) FROM usage_events WHERE source_path=?`, detachedPath); n != 0 {
		t.Fatalf("restored record left %d detached events, want 0", n)
	}
	assertNoUsageChange(t, rebuildUsage(t, fullSvc))
	if after := queryClaudeAttribution(t, fullSvc); !reflect.DeepEqual(after, fullAttr) {
		t.Fatalf("rebuild after restore altered attribution:\ngot:  %+v\nwant: %+v", after, fullAttr)
	}
}

// TestClaudeCompactAcceptanceCorrectionThenEqualTakeoverAndBackup pins the
// combined path: proven parser correction records an immutable audit entry in
// usage_claude_requests.corrections_json; a subsequent equal late assistant
// message takes over the request without clearing corrections_json; and
// portable backup + restore preserves both the taken-over event/vector and the
// original correction evidence. Equal takeover is verified against actual
// counted usage_events rows and vectors, never inferred from alias counts.
func TestClaudeCompactAcceptanceCorrectionThenEqualTakeoverAndBackup(t *testing.T) {
	const (
		session = "sess-corr-takeover"
		model   = "claude-opus-5-5"
	)
	s := identityService(t)
	record := claudeRecordPath(s, session)
	transcript := claudeProjectPath(s, session+".jsonl")

	correctedTok := acceptanceTokens{Input: 10, Output: 20, CacheRead: 3, CacheCreation: 2, Write5m: 0, Write1h: 2}
	disputedTok := acceptanceTokens{Input: 15, Output: 30, CacheRead: 4, CacheCreation: 2, Write5m: 1, Write1h: 1}
	call1 := claudeCall{session: session, request: "req-corr", output: 20}
	call2 := claudeCall{session: session, request: "req-dispute", output: 30}

	writeSource(t, record,
		acceptanceCompactPair(session, "u-corr", "req-corr", model, "2026-12-20T12:59:00Z", "2026-12-20T13:00:00Z", correctedTok, true, nil),
		acceptanceCompactPair(session, "u-disp", "req-dispute", model, "2026-12-20T13:01:00Z", "2026-12-20T13:02:00Z", disputedTok, true, nil),
	)
	scanFacts(t, s)

	// Simulate an older parser revision (0) having stored a wrong vector for req-corr.
	identityExec(t, s, `UPDATE usage_events SET input_tokens=19, output_tokens=99, cache_read_tokens=8,
	  cache_creation_tokens=4, cache_write_5m_tokens=1, cache_write_1h_tokens=3,
	  model='old-model', event_at='2026-12-19T13:00:00Z' WHERE event_key=?`, call1.key(t))
	identityExec(t, s, `UPDATE usage_source_files SET parser_version=0 WHERE path=?`, record)

	var checkpoint string
	var end, offset int64
	if err := s.Store.DB.QueryRow(`SELECT prefix_hash,cursor,(SELECT source_offset FROM usage_events WHERE event_key=?) FROM usage_source_files WHERE path=?`,
		call1.key(t), record).Scan(&checkpoint, &end, &offset); err != nil {
		t.Fatal(err)
	}
	_, prefix, _ := ingest.UnpackPrefix(checkpoint)
	digest, _, _ := strings.Cut(prefix, ".")

	// Step 1: Rescan triggers proven correction exactly once.
	changes := scanFacts(t, s)
	if changes["updated"] != 1 || changes["imported"] != 0 {
		t.Fatalf("correction scan changes = %v, want updated=1 imported=0", changes)
	}

	wantBefore := store.UsageEvidenceVector{
		Session: session, Model: "old-model", EventAt: "2026-12-19T13:00:00Z",
		Input: 19, Output: 99, Read: 8, Creation: 4, Write5m: 1, Write1h: 3,
	}
	wantAfter := store.UsageEvidenceVector{
		Session: session, Model: model, EventAt: "2026-12-20T13:00:00Z",
		Input: 10, Output: 20, Read: 3, Creation: 2, Write5m: 0, Write1h: 2,
	}
	wantCorrection := []claudeCallCorrection{{
		EventKey:     call1.key(t),
		PrefixDigest: digest,
		PrefixEnd:    end,
		SourceOffset: offset,
		FromRevision: 0,
		ToRevision:   1,
		Before:       wantBefore,
		After:        wantAfter,
		Delta: map[string]int64{
			"input_tokens": -9, "cached_input_tokens": 0, "output_tokens": -79,
			"cache_read_tokens": -5, "cache_creation_tokens": -2, "cache_write_tokens": 0,
			"cache_write_5m_tokens": -1, "cache_write_1h_tokens": -1,
		},
	}}

	assertCorrections := func(svc *Service, wantOwner, wantHolder string) {
		t.Helper()
		var owner, holder, raw string
		err := svc.Store.DB.QueryRow(`SELECT owner,event_key,corrections_json FROM usage_claude_requests WHERE session_id=? AND request_digest=?`,
			session, claudeRequestDigest("req-corr")).Scan(&owner, &holder, &raw)
		if err != nil {
			t.Fatal(err)
		}
		if owner != wantOwner || holder != wantHolder {
			t.Fatalf("request row = (owner=%q, holder=%q), want (%q, %q)", owner, holder, wantOwner, wantHolder)
		}
		var got []claudeCallCorrection
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("unmarshal corrections_json %q: %v", raw, err)
		}
		if !reflect.DeepEqual(got, wantCorrection) {
			t.Fatalf("corrections_json mismatch (must survive takeover & backup):\ngot:  %+v\nwant: %+v", got, wantCorrection)
		}
		// Explicitly verify original compact event key, old revision, and signed delta.
		if got[0].EventKey != call1.key(t) || got[0].FromRevision != 0 || got[0].Delta["output_tokens"] != -79 {
			t.Fatalf("unexpected correction audit entry: %+v", got[0])
		}
	}
	assertCorrections(s, claudeCompactOwner, call1.key(t))
	beforeTakeoverAttr := queryClaudeAttribution(t, s)

	// Step 2: Late ordinary transcript arrives with:
	// - an equal message for req-corr (triggers equal takeover, net delta 0), and
	// - an UNEQUAL message for req-dispute (must NOT take over; stays pending).
	writeSource(t, transcript,
		acceptanceAssistantLine(session, "m-equal", "req-corr", model, "2026-12-20T13:05:00Z", correctedTok, true),
		acceptanceAssistantLine(session, "m-unequal", "req-dispute", model, "2026-12-20T13:06:00Z", acceptanceTokens{Input: 15, Output: 12, CacheRead: 4, CacheCreation: 2, Write5m: 1, Write1h: 1}, true),
	)
	if changes := scanFacts(t, s); changes["imported"] != 1 || changes["updated"] != 0 || changes["removed"] != 0 || changes["unsupported"] != 1 {
		t.Fatalf("takeover+dispute changes = %v, want imported=1 updated=0 removed=0 unsupported=1", changes)
	}

	// Verify equal takeover by actual counted events and their measurement vectors
	// (NOT by alias count alone), and confirm net token attribution delta is zero.
	assertTakenOverState := func(svc *Service) {
		t.Helper()
		checkClaudeLedger(t, svc)
		if got := queryClaudeAttribution(t, svc); !reflect.DeepEqual(got, beforeTakeoverAttr) {
			t.Fatalf("equal takeover altered attribution:\ngot:  %+v\nwant: %+v", got, beforeTakeoverAttr)
		}
		if claudeEventCount(t, svc, call1.key(t)) != 0 || claudeEventCount(t, svc, "claude:"+session+":m-equal") != 1 {
			t.Fatalf("equal takeover did not swap counted event key: events=%v", tableRows(t, svc, claudeEventRows))
		}
		var gotVec store.UsageEvidenceVector
		if err := svc.Store.DB.QueryRow(`SELECT session_id,`+claudeVectorColumns+` FROM usage_events e WHERE event_key=?`,
			"claude:"+session+":m-equal").Scan(append([]any{&gotVec.Session}, claudeVectorTargets(&gotVec)...)...); err != nil {
			t.Fatal(err)
		}
		wantTakenVec := wantAfter
		wantTakenVec.EventAt = "2026-12-20T13:05:00Z"
		if gotVec != wantTakenVec {
			t.Fatalf("taken-over event vector = %+v, want %+v", gotVec, wantTakenVec)
		}
		// Unequal request must keep its original compact event untouched and stay pending.
		if claudeEventCount(t, svc, call2.key(t)) != 1 || claudeEventCount(t, svc, "claude:"+session+":m-unequal") != 0 {
			t.Fatalf("disputed unequal message unexpectedly took over: events=%v", tableRows(t, svc, claudeEventRows))
		}
		assertCounts(t, svc, map[string]int{
			`SELECT count(*) FROM usage_events WHERE client='claude'`: 2,
			claudePendingTotal: 1,
		})
		assertCorrections(svc, claudeAssistantOwner, "claude:"+session+":m-equal")
	}

	assertTakenOverState(s)
	s = assertClaudeStable(t, s)
	assertTakenOverState(s)

	// Step 3: Portable backup and restore preserve taken-over event, vector,
	// request ownership, and the non-empty corrections_json array.
	restored := restoreClaudeBackup(t, s)
	assertCorrections(restored, claudeAssistantOwner, "claude:"+session+":m-equal")
	if got := queryClaudeAttribution(t, restored); !reflect.DeepEqual(got, beforeTakeoverAttr) {
		t.Fatalf("restored attribution mismatch:\ngot:  %+v\nwant: %+v", got, beforeTakeoverAttr)
	}
	assertNoUsageChange(t, scanFacts(t, restored))
	assertNoUsageChange(t, rebuildUsage(t, restored))
	assertTakenOverState(restored)
}

// TestClaudeCompactAcceptanceIterationsDuplicatesAndLifecycle verifies the
// remaining acceptance invariants: iterations[] never added to top-level,
// multi-return / multi-message / duplicate-archive deduplication, stale copy
// rejection, removal/truncation/restore/targeted-reread zero net delta,
// unnumbered bidirectional overlap & disambiguation, first-seen renamed archive
// with unreadable recovery, and non-compact model_call exclusion.
func TestClaudeCompactAcceptanceIterationsDuplicatesAndLifecycle(t *testing.T) {
	t.Run("iterations never added to top level", func(t *testing.T) {
		s := identityService(t)
		const session = "sess-iter"
		topGreater := acceptanceTokens{Input: 100, Output: 50, CacheRead: 400, CacheCreation: 20, Write5m: 5, Write1h: 15}
		topSmaller := acceptanceTokens{Input: 80, Output: 30, CacheRead: 200, CacheCreation: 10, Write5m: 10, Write1h: 0}
		// Iterations sum (150, 90, 600, 40) > top-level, and (10, 5, 20, 2) < top-level.
		iterLarger := []map[string]any{
			{"type": "message", "input_tokens": 90, "output_tokens": 50, "cache_read_input_tokens": 350, "cache_creation_input_tokens": 25},
			{"type": "message", "input_tokens": 60, "output_tokens": 40, "cache_read_input_tokens": 250, "cache_creation_input_tokens": 15},
		}
		iterSmaller := []map[string]any{
			{"type": "message", "input_tokens": 10, "output_tokens": 5, "cache_read_input_tokens": 20, "cache_creation_input_tokens": 2},
		}
		writeSource(t, claudeRecordPath(s, session),
			acceptanceCompactPair(session, "u1", "r-iter-1", "claude-opus-5-5", "2026-12-20T10:00:00Z", "2026-12-20T10:01:00Z", topGreater, true, iterLarger),
			acceptanceCompactPair(session, "u2", "r-iter-2", "claude-sonnet-4-6", "2026-12-20T10:02:00Z", "2026-12-20T10:03:00Z", topSmaller, true, iterSmaller),
		)
		scanFacts(t, s)
		got := queryClaudeAttribution(t, s)
		want := map[acceptanceBucketKey]acceptanceTokens{
			{Day: "2026-12-20", Session: session, Model: "claude-opus-5-5"}:   topGreater,
			{Day: "2026-12-20", Session: session, Model: "claude-sonnet-4-6"}: topSmaller,
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("iterations altered top-level usage:\ngot:  %+v\nwant: %+v", got, want)
		}
		assertClaudeStable(t, s)
	})

	t.Run("multi-return, multi-message, duplicate archive, stale copy, non-compact", func(t *testing.T) {
		s := identityService(t)
		const session = "sess-dedup"
		tok := acceptanceTokens{Input: 50, Output: 25, CacheRead: 100, CacheCreation: 10, Write5m: 4, Write1h: 6}
		pair := acceptanceCompactPair(session, "u-dup", "r-dup", "claude-opus-5-5", "2026-12-20T11:00:00Z", "2026-12-20T11:01:00Z", tok, true, nil)
		// Second identical return for the same request in the same file.
		pair2 := acceptanceCompactPair(session, "u-dup2", "r-dup", "claude-opus-5-5", "2026-12-20T11:00:10Z", "2026-12-20T11:01:10Z", tok, true, nil)
		// Non-compact model_call with non-zero usage (must NOT be counted, only diagnosed).
		nonCompact := strings.ReplaceAll(
			acceptanceCompactPair(session, "u-recap", "r-recap", "claude-opus-5-5", "2026-12-20T11:02:00Z", "2026-12-20T11:03:00Z", tok, true, nil),
			`"source":"compact"`, `"source":"recap"`,
		)

		recordA := claudeRecordPath(s, session)
		recordB := filepath.Join(s.Home, ".claude", "projects", "q-archive", session, "subagents", "model-calls", "calls-copy.jsonl.record")
		writeSource(t, recordA, pair, pair2, nonCompact)
		writeSource(t, recordB, pair)
		changes := scanFacts(t, s)
		if changes["imported"] != 1 || changes["unsupported"] != 1 || changes["unsupported_usage"] != 1 {
			t.Fatalf("dedup+non-compact changes = %v, want imported=1 unsupported=1 unsupported_usage=1", changes)
		}
		want := map[acceptanceBucketKey]acceptanceTokens{
			{Day: "2026-12-20", Session: session, Model: "claude-opus-5-5"}: tok,
		}
		if got := queryClaudeAttribution(t, s); !reflect.DeepEqual(got, want) {
			t.Fatalf("dedup attribution = %+v, want %+v", got, want)
		}

		// Multi-message ordinary transcript for same request takes over once.
		writeSource(t, claudeProjectPath(s, session+".jsonl"),
			acceptanceAssistantLine(session, "m1", "r-dup", "claude-opus-5-5", "2026-12-20T11:01:00Z", tok, true),
			acceptanceAssistantLine(session, "m2", "r-dup", "claude-opus-5-5", "2026-12-20T11:01:02Z", tok, true),
		)
		scanFacts(t, s)
		if got := queryClaudeAttribution(t, s); !reflect.DeepEqual(got, want) {
			t.Fatalf("multi-message takeover attribution = %+v, want %+v", got, want)
		}
		assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events WHERE client='claude'`: 1, claudePendingTotal: 0})

		// Remove originals and drop a stale lower-value copy: counted usage never drops.
		if err := os.Remove(recordA); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(recordB); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(claudeProjectPath(s, session+".jsonl")); err != nil {
			t.Fatal(err)
		}
		assertNoUsageChange(t, scanFacts(t, s))
		staleTok := acceptanceTokens{Input: 50, Output: 5, CacheRead: 100, CacheCreation: 10, Write5m: 4, Write1h: 6}
		writeSource(t, filepath.Join(s.Home, ".claude", "projects", "z-stale", session+".jsonl"),
			acceptanceAssistantLine(session, "m1", "r-dup", "claude-opus-5-5", "2026-12-20T11:01:00Z", staleTok, true),
		)
		assertNoUsageChange(t, scanFacts(t, s))
		if got := queryClaudeAttribution(t, s); !reflect.DeepEqual(got, want) {
			t.Fatalf("stale copy lowered usage:\ngot:  %+v\nwant: %+v", got, want)
		}
		assertNoUsageChange(t, rebuildUsage(t, s))
		if got := queryClaudeAttribution(t, s); !reflect.DeepEqual(got, want) {
			t.Fatalf("rebuild after stale copy altered usage:\ngot:  %+v\nwant: %+v", got, want)
		}
	})

	t.Run("removal, truncation, restore, and targeted reread", func(t *testing.T) {
		s := identityService(t)
		const session = "sess-life"
		tok1 := acceptanceTokens{Input: 60, Output: 25, CacheRead: 300, CacheCreation: 12, Write5m: 2, Write1h: 10}
		tok2 := acceptanceTokens{Input: 90, Output: 40, CacheRead: 500, CacheCreation: 20, Write5m: 5, Write1h: 15}
		p1 := acceptanceCompactPair(session, "u-l1", "r-l1", "claude-opus-5-5", "2026-12-20T15:00:00Z", "2026-12-20T15:01:00Z", tok1, true, nil)
		p2 := acceptanceCompactPair(session, "u-l2", "r-l2", "claude-sonnet-4-6", "2026-12-20T15:02:00Z", "2026-12-20T15:03:00Z", tok2, true, nil)
		record := claudeRecordPath(s, session)
		writeSource(t, record, p1, p2)
		scanFacts(t, s)
		want := map[acceptanceBucketKey]acceptanceTokens{
			{Day: "2026-12-20", Session: session, Model: "claude-opus-5-5"}:   tok1,
			{Day: "2026-12-20", Session: session, Model: "claude-sonnet-4-6"}: tok2,
		}
		if got := queryClaudeAttribution(t, s); !reflect.DeepEqual(got, want) {
			t.Fatalf("initial attribution = %+v, want %+v", got, want)
		}
		fullBody, err := os.ReadFile(record)
		if err != nil {
			t.Fatal(err)
		}
		// Truncate to keep only the first call; second call detaches and stays counted.
		writeSource(t, record, p1)
		assertNoUsageChange(t, scanFacts(t, s))
		detachedPath := sourceid.Detached(sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, record)).Stored
		if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path=?`, detachedPath); n != 1 {
			t.Fatalf("truncated record detached %d events, want 1", n)
		}
		if got := queryClaudeAttribution(t, s); !reflect.DeepEqual(got, want) {
			t.Fatalf("truncation altered attribution = %+v, want %+v", got, want)
		}
		assertNoUsageChange(t, rebuildUsage(t, s))
		// Remove the record entirely; both calls stay counted.
		if err := os.Remove(record); err != nil {
			t.Fatal(err)
		}
		assertNoUsageChange(t, scanFacts(t, s))
		if got := queryClaudeAttribution(t, s); !reflect.DeepEqual(got, want) {
			t.Fatalf("removal altered attribution = %+v, want %+v", got, want)
		}
		// Restore full file and trigger targeted reread via MarkReplay; net delta stays 0.
		if err := os.WriteFile(record, fullBody, 0o600); err != nil {
			t.Fatal(err)
		}
		assertNoUsageChange(t, scanFacts(t, s))
		if n := identityCount(t, s, `SELECT count(*) FROM usage_events WHERE source_path=?`, detachedPath); n != 0 {
			t.Fatalf("restored record still has %d detached events", n)
		}
		tx, err := s.Store.DB.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(ingest.MarkReplay(t.Context(), tx, sourceid.PathKey(sourceid.Claude, sourceid.Sidecar, record), ingest.DomainUsage, ingest.ReasonEvidence), tx.Commit()); err != nil {
			t.Fatal(err)
		}
		assertNoUsageChange(t, scanFacts(t, s))
		if got := queryClaudeAttribution(t, s); !reflect.DeepEqual(got, want) {
			t.Fatalf("targeted reread altered attribution = %+v, want %+v", got, want)
		}
		assertClaudeStable(t, s)
	})

	t.Run("unnumbered bidirectional arrival and disambiguation", func(t *testing.T) {
		for _, callFirst := range []bool{false, true} {
			for _, sameReq := range []bool{true, false} {
				name := fmt.Sprintf("callFirst=%t/sameReq=%t", callFirst, sameReq)
				t.Run(name, func(t *testing.T) {
					s := identityService(t)
					const session = "sess-unnum"
					tok := acceptanceTokens{Input: 40, Output: 20, CacheRead: 80, CacheCreation: 10, Write5m: 2, Write1h: 8}
					record := claudeRecordPath(s, session)
					transcript := claudeProjectPath(s, session+".jsonl")
					pair := acceptanceCompactPair(session, "u-un", "r-call", "claude-opus-5-5", "2026-12-20T12:00:00Z", "2026-12-20T12:01:00Z", tok, true, nil)
					bare := acceptanceAssistantLine(session, "m-bare", "", "claude-opus-5-5", "2026-12-20T12:00:30Z", tok, true)

					if callFirst {
						writeSource(t, record, pair)
						scanFacts(t, s)
						writeSource(t, transcript, bare)
					} else {
						writeSource(t, transcript, bare)
						scanFacts(t, s)
						writeSource(t, record, pair)
					}
					if state := acceptClaudeRound(t, s); state != "partial" {
						t.Fatalf("unnumbered overlap coverage = %s, want partial", state)
					}
					assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: 1, claudePendingTotal: 1})

					resolvedReq := "r-other"
					wantEvents := 2
					wantTok := tok.add(tok)
					if sameReq {
						resolvedReq = "r-call"
						wantEvents = 1
						wantTok = tok
					}
					appendSource(t, transcript, acceptanceAssistantLine(session, "m-bare", resolvedReq, "claude-opus-5-5", "2026-12-20T12:00:40Z", tok, true))
					if state := acceptClaudeRound(t, s); state != "complete" {
						t.Fatalf("post-disambiguation coverage = %s, want complete", state)
					}
					assertCounts(t, s, map[string]int{`SELECT count(*) FROM usage_events`: wantEvents, claudePendingTotal: 0})
					want := map[acceptanceBucketKey]acceptanceTokens{
						{Day: "2026-12-20", Session: session, Model: "claude-opus-5-5"}: wantTok,
					}
					if got := queryClaudeAttribution(t, s); !reflect.DeepEqual(got, want) {
						t.Fatalf("disambiguated attribution = %+v, want %+v", got, want)
					}
					assertClaudeStable(t, s)
				})
			}
		}
	})

	t.Run("first-seen renamed archive and unreadable recovery", func(t *testing.T) {
		s := identityService(t)
		const session = "sess-renamed"
		tokOverlap := acceptanceTokens{Input: 20, Output: 10, CacheRead: 50, CacheCreation: 4, Write5m: 4, Write1h: 0}
		tokIndep := acceptanceTokens{Input: 30, Output: 15, CacheRead: 60, CacheCreation: 6, Write5m: 0, Write1h: 6}
		renamed := claudeProjectPath(s, "opaque-archive-name.jsonl")
		record := claudeRecordPath(s, session)
		writeSource(t, renamed, acceptanceAssistantLine(session, "m-arc", "r-overlap", "claude-opus-5-5", "2026-12-20T14:00:00Z", tokOverlap, true))
		writeSource(t, record,
			acceptanceCompactPair(session, "u-ov", "r-overlap", "claude-opus-5-5", "2026-12-20T14:01:00Z", "2026-12-20T14:02:00Z", tokOverlap, true, nil),
			acceptanceCompactPair(session, "u-in", "r-indep", "claude-sonnet-4-6", "2026-12-20T14:03:00Z", "2026-12-20T14:04:00Z", tokIndep, true, nil),
		)
		if err := os.Chmod(renamed, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(renamed, 0o600) })

		if _, err := s.Scan(t.Context()); err != nil && !ingest.IsSourceReadError(err) {
			t.Fatal(err)
		}
		// While renamed archive is unreadable, companion must be held (0 counted events).
		assertCounts(t, s, map[string]int{
			`SELECT count(*) FROM usage_events WHERE client='claude'`: 0,
		})
		if n := identityCount(t, s, `SELECT count(*) FROM usage_replay_pending WHERE target_kind='source' AND target_key=?`, record); n != 1 {
			t.Fatalf("companion replay obligation = %d, want 1", n)
		}

		if err := os.Chmod(renamed, 0o600); err != nil {
			t.Fatal(err)
		}
		if state := acceptClaudeRound(t, s); state != "complete" {
			t.Fatalf("recovery round coverage = %s, want complete", state)
		}
		want := map[acceptanceBucketKey]acceptanceTokens{
			{Day: "2026-12-20", Session: session, Model: "claude-opus-5-5"}:   tokOverlap,
			{Day: "2026-12-20", Session: session, Model: "claude-sonnet-4-6"}: tokIndep,
		}
		if got := queryClaudeAttribution(t, s); !reflect.DeepEqual(got, want) {
			t.Fatalf("recovered attribution = %+v, want %+v", got, want)
		}
		assertCounts(t, s, map[string]int{
			`SELECT count(*) FROM usage_events WHERE client='claude'`:                       2,
			`SELECT count(*) FROM usage_events WHERE event_key='claude:sess-renamed:m-arc'`: 1,
			`SELECT count(*) FROM usage_replay_pending WHERE client='claude'`:               0,
			claudePendingTotal: 0,
		})
		assertClaudeStable(t, s)
	})
}

// TestClaudeCompactAcceptanceA1FourPathsAttribution verifies A1 consistency
// across upgrade, fresh build, incremental append, repeated rebuild, and
// restored-backup upgrade by day, session, model, token columns, cache splits,
// and bundled-catalog pricing.
func TestClaudeCompactAcceptanceA1FourPathsAttribution(t *testing.T) {
	const (
		s1      = "a1-sess-1"
		s2      = "a1-sess-2"
		mOpus   = "claude-opus-5-5"
		mSonnet = "claude-sonnet-4-6"
	)
	tokOrd1 := acceptanceTokens{Input: 100, Output: 40, CacheRead: 500, CacheCreation: 20, Write5m: 5, Write1h: 15}
	tokOrd2 := acceptanceTokens{Input: 80, Output: 30, CacheRead: 300, CacheCreation: 10, Write5m: 10, Write1h: 0}
	tokCmp1 := acceptanceTokens{Input: 200, Output: 60, CacheRead: 1000, CacheCreation: 40, Write5m: 15, Write1h: 25}
	tokCmp2 := acceptanceTokens{Input: 150, Output: 45, CacheRead: 700, CacheCreation: 30, Write5m: 0, Write1h: 30}

	ord1 := acceptanceAssistantLine(s1, "m1", "r-shared", mOpus, "2026-12-20T08:00:00Z", tokOrd1, true)
	ord2 := acceptanceAssistantLine(s2, "m2", "r-ord2", mSonnet, "2026-12-21T09:00:00Z", tokOrd2, true)
	cmpOverlap := acceptanceCompactPair(s1, "u-ov", "r-shared", mOpus, "2026-12-20T08:01:00Z", "2026-12-20T08:02:00Z", tokOrd1, true, nil)
	cmp1 := acceptanceCompactPair(s1, "u-c1", "r-cmp1", mSonnet, "2026-12-20T18:00:00Z", "2026-12-20T18:01:00Z", tokCmp1, true, nil)
	cmp2 := acceptanceCompactPair(s2, "u-c2", "r-cmp2", mOpus, "2026-12-21T19:00:00Z", "2026-12-21T19:01:00Z", tokCmp2, true, nil)

	wantAttr := map[acceptanceBucketKey]acceptanceTokens{
		{Day: "2026-12-20", Session: s1, Model: mOpus}:   tokOrd1,
		{Day: "2026-12-20", Session: s1, Model: mSonnet}: tokCmp1,
		{Day: "2026-12-21", Session: s2, Model: mSonnet}: tokOrd2,
		{Day: "2026-12-21", Session: s2, Model: mOpus}:   tokCmp2,
	}

	// Hand-calculated independent API-equivalent pricing expectations from
	// internal/usage/price-rules-v2.json (USD per 1M tokens):
	//   claude-opus-5-5.api.standard:        in=4,   out=20, cr=0.2, w5=5,    w1=8
	//   claude-sonnet-4-6.api.standard.short: in=3,   out=15, cr=0.3, w5=3.75, w1=6
	//   - claude:a1-sess-1:m1  (opus):   (100*4 + 40*20 + 500*0.2 + 5*5 + 15*8) / 1e6     = 0.001445000
	//   - claude:a1-sess-2:m2  (sonnet): (80*3 + 30*15 + 300*0.3 + 10*3.75 + 0*6) / 1e6   = 0.000817500
	//   - call(a1-sess-1,r-cmp1)(sonnet):(200*3 + 60*15 + 1000*0.3 + 15*3.75 + 25*6) / 1e6 = 0.002006250
	//   - call(a1-sess-2,r-cmp2)(opus):  (150*4 + 45*20 + 700*0.2 + 0*5 + 30*8) / 1e6     = 0.001880000
	cmp1Key, ok := ingest.ClaudeCallKey(s1, "r-cmp1")
	if !ok {
		t.Fatal("failed to encode cmp1 key")
	}
	cmp2Key, ok := ingest.ClaudeCallKey(s2, "r-cmp2")
	if !ok {
		t.Fatal("failed to encode cmp2 key")
	}
	wantPricing := map[string]string{
		"claude:" + s1 + ":m1": fmt.Sprintf("%s|%s|%s|%s", s1, mOpus, pricingComplete, "0.001445000"),
		"claude:" + s2 + ":m2": fmt.Sprintf("%s|%s|%s|%s", s2, mSonnet, pricingComplete, "0.000817500"),
		cmp1Key:                fmt.Sprintf("%s|%s|%s|%s", s1, mSonnet, pricingComplete, "0.002006250"),
		cmp2Key:                fmt.Sprintf("%s|%s|%s|%s", s2, mOpus, pricingComplete, "0.001880000"),
	}

	for _, path := range []string{"fresh", "upgrade", "append", "repeated-rebuild", "restored-upgrade"} {
		t.Run(path, func(t *testing.T) {
			s := identityService(t)
			if err := s.ImportBundledCatalog(t.Context()); err != nil {
				t.Fatal(err)
			}
			p1 := claudeProjectPath(s, s1+".jsonl")
			p2 := claudeProjectPath(s, s2+".jsonl")
			r1 := claudeRecordPath(s, s1)
			r2 := claudeRecordPath(s, s2)

			switch path {
			case "fresh":
				writeSource(t, p1, ord1)
				writeSource(t, p2, ord2)
				writeSource(t, r1, cmpOverlap, cmp1)
				writeSource(t, r2, cmp2)
				scanFacts(t, s)
			case "upgrade", "restored-upgrade":
				writeSource(t, p1, ord1)
				writeSource(t, p2, ord2)
				scanFacts(t, s)
				forgetClaudeRequests(t, s)
				if path == "restored-upgrade" {
					s = restoreClaudeBackup(t, s)
					if err := s.ImportBundledCatalog(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				writeSource(t, r1, cmpOverlap, cmp1)
				writeSource(t, r2, cmp2)
				if delta := scanFacts(t, s); delta["imported"] != 2 {
					t.Fatalf("%s delta = %v, want imported=2", path, delta)
				}
			case "append":
				writeSource(t, p1, ord1)
				writeSource(t, r1, cmpOverlap)
				scanFacts(t, s)
				writeSource(t, p2, ord2)
				appendSource(t, r1, cmp1)
				writeSource(t, r2, cmp2)
				scanFacts(t, s)
			case "repeated-rebuild":
				writeSource(t, p1, ord1)
				writeSource(t, p2, ord2)
				writeSource(t, r1, cmpOverlap, cmp1)
				writeSource(t, r2, cmp2)
				rebuildUsage(t, s)
				assertNoUsageChange(t, rebuildUsage(t, s))
			}

			got := queryClaudeAttribution(t, s)
			if !reflect.DeepEqual(got, wantAttr) {
				t.Fatalf("%s attribution mismatch:\ngot:  %+v\nwant: %+v", path, got, wantAttr)
			}
			checkClaudeLedger(t, s)
			priced, err := s.PriceInvocations(t.Context(), InvocationPricingFilter{Client: "claude"})
			if err != nil {
				t.Fatal(err)
			}
			if len(priced.Invocations) != 4 {
				t.Fatalf("%s priced invocations = %d, want 4", path, len(priced.Invocations))
			}
			gotPricing := make(map[string]string, len(priced.Invocations))
			for _, inv := range priced.Invocations {
				amt := "<nil>"
				if inv.APIEquivalent.Amount != nil {
					amt = *inv.APIEquivalent.Amount
				}
				gotPricing[inv.EventKey] = fmt.Sprintf("%s|%s|%s|%s", inv.SessionID, inv.PricedModel, inv.APIEquivalent.Status, amt)
			}
			if !reflect.DeepEqual(gotPricing, wantPricing) {
				t.Fatalf("%s pricing mismatch:\ngot:  %+v\nwant: %+v", path, gotPricing, wantPricing)
			}
		})
	}
}
