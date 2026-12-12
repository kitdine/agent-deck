package usage

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const guardianAt = "2026-11-03T12:34:56.123Z"

func guardianInput() map[string]any {
	return map[string]any{
		"input_tokens": 200.0, "cached_input_tokens": 10.0, "output_tokens": 20.0,
		"cache_write_input_tokens": 0.0, "reasoning_output_tokens": 2.0, "total_tokens": 220.0,
	}
}

func guardianCandidate(t *testing.T, kind string, raw map[string]any, pricing codexPricingCursor) codexResponseCandidate {
	t.Helper()
	v, ok := readCodexVector(raw, true)
	if !ok {
		t.Fatal("bad fixture")
	}
	c := codexResponseCandidate{Source: "synthetic-private-source", Offset: 70, Thread: "child", Turn: "exec", Role: "root", Kind: kind, At: guardianAt, Usage: &v}
	c.Facts = codexRequestFacts(raw, v.tokens(), c.At, "1.2.3")
	switch kind {
	case codexGuardian:
		c.Source = "synthetic-requester"
		c.Thread, c.Turn, c.Requester = "parent", "request", "parent"
	case codexRawProof:
		c.Offset = 95
	case codexExecution:
		if pricing.Guardian {
			c.Role, c.Requester, c.RootTurn = codexGuardian, "parent", "request"
		}
		c.Facts = pricing.facts(c.Facts, c.At, "1.2.3")
	}
	return c
}

func guardianLegacyRow(t *testing.T, digest string, cs ...codexResponseCandidate) (Event, codexEvidenceRow) {
	t.Helper()
	winner := cs[0]
	key := codexLedgerKey(digest, winner.Kind, winner.Thread)
	e := codexLedgerEvent(key, winner.Kind, winner, true, false, cs)
	raw, err := encodeRequestFacts(e)
	if err != nil {
		t.Fatal(err)
	}
	return e, codexEvidenceRow{key, []byte(raw.String)}
}

func guardianLegacyOrigin(codexResponseCandidate) codexEvidenceOrigin {
	return codexEvidenceOrigin{Original: true}
}

func guardianRecover(t *testing.T, rows []codexEvidenceRow, kind string, verified bool) codexEvidenceMember {
	t.Helper()
	verify := guardianLegacyOrigin
	if !verified {
		verify = nil
	}
	s, err := decodeCodexEvidence(codexResponseDigest(rows[0].Key), rows, verify)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range s.Unassigned {
		if m.Candidate.Kind == kind {
			return m
		}
	}
	t.Fatal("missing original")
	return codexEvidenceMember{}
}

func TestGuardianLegacyMemberConstraints(t *testing.T) {
	digest := codexDigest("private-response-id")
	plain := codexPricingCursor{}
	guardian := codexPricingCursor{Guardian: true, ChatGPT: true, Tier: "fast"}
	for _, format := range []struct {
		name, kind string
		pricing    codexPricingCursor
	}{{"request", codexGuardian, plain}, {"local", codexRawProof, plain}, {"plain", codexExecution, plain},
		{"tier", codexExecution, codexPricingCursor{Tier: "standard"}}, {"guardian", codexExecution, guardian}} {
		for _, field := range []struct {
			key, wire string
			bit       codexMask
		}{
			{"cache_write_input_tokens", "cache_write_tokens", codexWriteBit},
			{"cached_input_tokens", "cached_read_tokens", codexCachedBit},
		} {
			for _, mode := range []string{"omitted", "null", "zero"} {
				t.Run(format.name+"/"+field.key+"/"+mode, func(t *testing.T) {
					raw := guardianInput()
					if field.bit == codexCachedBit {
						raw["cache_write_input_tokens"] = 1.0
					}
					switch mode {
					case "omitted":
						delete(raw, field.key)
					case "null":
						raw[field.key] = nil
					case "zero":
						raw[field.key] = 0.0
					}
					c := guardianCandidate(t, format.kind, raw, format.pricing)
					// An independent winner supplies a complete matching projection.
					a := guardianCandidate(t, codexExecution, guardianInput(), plain)
					a.Source = "other"
					_, row := guardianLegacyRow(t, digest, a, c)
					if mode == "null" {
						if format.pricing == plain && !bytes.Contains(row.Raw, []byte(`"Facts":null`)) {
							t.Fatal("expected null member")
						}
						if format.pricing != plain && !bytes.Contains(row.Raw, []byte(`"association":"rollout_settings"`)) {
							t.Fatal("missing execution settings")
						}
					}
					member := guardianRecover(t, []codexEvidenceRow{row}, format.kind, true)
					if format.kind == codexExecution {
						_, row = guardianLegacyRow(t, digest, c)
						member = guardianRecover(t, []codexEvidenceRow{row}, format.kind, true)
					}
					p := member.Usage
					if member.Unverified || p.Known != codexAllBits || p.NullOneOf != 0 || p.Value != *c.Usage ||
						p.possible() != (mode == "zero") || p.complete() != (mode == "zero") || (p.Omitted&field.bit != 0) != (mode == "omitted") {
						t.Fatalf("wrong constraints %+v, unverified %t", p, member.Unverified)
					}
					if mode == "zero" && !bytes.Contains(row.Raw, []byte(`"`+field.wire+`":0`)) {
						t.Fatal("explicit zero lost")
					}
					if mode != "zero" && p.Present != codexAllBits&^field.bit {
						t.Fatalf("presence %06b", p.Present)
					}
				})
			}
		}
	}

	t.Run("joint null and intersections", func(t *testing.T) {
		for _, target := range []string{"cached_input_tokens", "cache_write_input_tokens"} {
			other := "cache_write_input_tokens"
			if target == other {
				other = "cached_input_tokens"
			}
			for _, mode := range []string{"zero", "omit", "null"} {
				raw := guardianInput()
				raw[target], raw[other] = nil, 0.0
				if mode == "null" {
					raw[other] = nil
				}
				if mode == "omit" {
					delete(raw, other)
				}
				c := guardianCandidate(t, codexGuardian, raw, plain)
				e, row := guardianLegacyRow(t, digest, c)
				m := guardianRecover(t, []codexEvidenceRow{row}, c.Kind, true)
				p := m.Usage
				if p.NullOneOf != codexCacheBits || p.Known&codexCacheBits != 0 || p.possible() || m.Unverified {
					t.Fatal(p)
				}
				for _, fact := range []codexVectorEvidence{
					{Value: p.Value, Known: codexCachedBit, Present: codexCachedBit},
					{Value: p.Value, Known: codexCachedBit, Omitted: codexCachedBit},
					{Value: p.Value, Known: codexCachedBit},
				} {
					// Include the non-zero components of the independent vector.
					fact.Known |= p.Known
					fact.Present |= p.Present
					got, ok := p.intersect(fact)
					forced := fact.Omitted != 0 || fact.Present&codexCachedBit != 0
					if !forced {
						fact.Omitted = codexCachedBit
						again, ok := got.intersect(fact)
						if !ok || again.Null != codexWriteBit {
							t.Fatal("lost joint constraint across refinements", again)
						}
						fact.Omitted = codexWriteBit
						fact.Known |= codexWriteBit
						if _, ok := again.intersect(fact); ok {
							t.Fatal("null became an omitted key")
						}
					}
					if !ok || (got.Known&codexWriteBit != 0) != forced || got.Present&codexWriteBit != 0 || got.possible() {
						t.Fatal(got)
					}
				}
				full := codexVectorEvidence{Value: p.Value, Known: codexAllBits, Present: codexAllBits}
				if _, ok := p.intersect(full); ok {
					t.Fatal("contradictory observation admitted")
				}
				g := codexEvidenceGroup{Keys: []string{e.Key}, Members: []codexEvidenceMember{m}, Pending: true}
				encoded, err := encodeCodexEvidence(digest, []Event{e}, []codexEvidenceGroup{g})
				if err != nil {
					t.Fatal(err)
				}
				restored, err := decodeCodexEvidence(digest, encoded, nil)
				if err != nil || len(restored.Groups) != 1 || restored.Groups[0].Members[0].Usage != p || !restored.Groups[0].Pending {
					t.Fatal(restored, err)
				}
			}
		}
	})

	t.Run("positive is limited to billing fields", func(t *testing.T) {
		for _, pricing := range []codexPricingCursor{plain, guardian} {
			for _, opt := range []any{nil, 0.0, "omit"} {
				raw := map[string]any{"input_tokens": 0.0, "output_tokens": 0.0, "total_tokens": 9.0, "reasoning_output_tokens": 0.0}
				if opt != "omit" {
					raw["cached_input_tokens"], raw["cache_write_input_tokens"] = opt, opt
				}
				c := guardianCandidate(t, codexExecution, raw, pricing)
				_, row := guardianLegacyRow(t, digest, c)
				m := guardianRecover(t, []codexEvidenceRow{row}, c.Kind, true)
				if m.Unverified || !m.Usage.possible() || m.Usage.Known != codexRequiredBits|codexTotalBit || m.Usage.complete() {
					t.Fatal(m)
				}
			}
		}
		raw := map[string]any{"input_tokens": 0.0, "output_tokens": 0.0, "cache_write_input_tokens": 1.0, "cached_input_tokens": nil}
		c := guardianCandidate(t, codexGuardian, raw, plain)
		_, row := guardianLegacyRow(t, digest, c)
		got := guardianRecover(t, []codexEvidenceRow{row}, c.Kind, true).Usage
		if got.Known != codexBillingBits || got.Present != codexRequiredBits|codexWriteBit || got.possible() {
			t.Fatal(got)
		}
	})

	t.Run("unknown stays unknown across re-encoding", func(t *testing.T) {
		raw := guardianInput()
		raw["cache_write_input_tokens"] = nil
		c := guardianCandidate(t, codexGuardian, raw, plain)
		_, row := guardianLegacyRow(t, digest, c)
		good := guardianCandidate(t, codexGuardian, guardianInput(), plain)
		_, pointer := guardianLegacyRow(t, digest, good)
		for _, tc := range []struct {
			name     string
			row      codexEvidenceRow
			from, to string
			verified bool
		}{
			{"unknown source", row, "", "", false},
			{"missing member key", row, `"Facts":null,`, "", true},
			{"alias", row, `"Facts":null`, `"facts":null`, true},
			{"duplicate", row, `"Facts":null`, `"Facts":null,"Facts":null`, true},
			{"artificial null", pointer, `"cache_write_tokens":0`, `"cache_write_tokens":null`, true},
			{"wrong time", pointer, `"observed_at":"` + guardianAt + `"`, `"observed_at":"yesterday"`, true},
			{"wrong count", pointer, `"input_tokens":200`, `"input_tokens":199`, true},
			{"wrong association", pointer, "last_usage_matches_admitted_counts", "last_usage_context_only", true},
			{"unknown version", row, `"codex_rollout":`, `"evidence_v1":{"version":8},"codex_rollout":`, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				changed := tc.row
				if tc.from != "" {
					changed.Raw = bytes.ReplaceAll(changed.Raw, []byte(tc.from), []byte(tc.to))
					if bytes.Equal(changed.Raw, tc.row.Raw) {
						t.Fatal("fixture unchanged")
					}
				}
				m := guardianRecover(t, []codexEvidenceRow{changed}, c.Kind, tc.verified)
				if !m.Unverified || !m.Usage.possible() || m.Usage.Known&codexWriteBit != 0 {
					t.Fatal(m)
				}
				e, _ := guardianLegacyRow(t, digest, m.Candidate)
				g := codexEvidenceGroup{Keys: []string{e.Key}, Members: []codexEvidenceMember{m}}
				enc, err := encodeCodexEvidence(digest, []Event{e}, []codexEvidenceGroup{g})
				if err != nil {
					t.Fatal(err)
				}
				s, err := decodeCodexEvidence(digest, enc, guardianLegacyOrigin)
				if err != nil || len(s.Groups) != 1 || s.Groups[0].Members[0].Usage != m.Usage || !s.Groups[0].Members[0].Unverified {
					t.Fatal(s, err)
				}
			})
		}
	})

	t.Run("incompatible outputs and copies", func(t *testing.T) {
		for _, kind := range []string{codexGuardian, codexRawProof, codexExecution} {
			c := guardianCandidate(t, kind, guardianInput(), plain)
			c.Facts = guardian.facts(nil, c.At, "")
			if _, ok := codexLegacyMember(c, guardianLegacyOrigin(c)); ok {
				t.Fatal("unreachable settings", kind)
			}
			c.Facts = nil
			c.Usage.CacheWrite = 1
			if _, ok := codexLegacyMember(c, guardianLegacyOrigin(c)); ok {
				t.Fatal("positive with no zero")
			}
		}
		a := guardianCandidate(t, codexExecution, guardianInput(), plain)
		b := guardianCandidate(t, codexGuardian, guardianInput(), plain)
		_, first := guardianLegacyRow(t, digest, a, b)
		b.Facts = nil
		_, second := guardianLegacyRow(t, digest, b, a)
		forward, err := decodeCodexEvidence(digest, []codexEvidenceRow{first, second}, guardianLegacyOrigin)
		if err != nil {
			t.Fatal(err)
		}
		reverse, err := decodeCodexEvidence(digest, []codexEvidenceRow{second, first}, guardianLegacyOrigin)
		if err != nil || !reflect.DeepEqual(forward, reverse) || len(forward.Conflicts[codexEvidenceSlot(digest, b)]) != 2 ||
			len(forward.Unassigned) != 1 || forward.Unassigned[0].Candidate.Kind != codexExecution || !forward.Unassigned[0].Usage.complete() {
			t.Fatal("cross-row conflict resolved by order or lost independent proof", forward, err)
		}
	})
	t.Run("independent last only", func(t *testing.T) {
		raw := guardianInput()
		delete(raw, "cache_write_input_tokens")
		admitted := map[string]int64{"input_tokens": 200, "cached_input_tokens": 10, "output_tokens": 20, "cache_write_tokens": 7}
		e := Event{Key: "codex:child:exec:" + hash([]byte("legacy")), Client: "codex", SessionID: "child", EventID: "exec", EventAt: guardianAt, SourcePath: "synthetic", Tokens: admitted}
		read := func() (codexVectorEvidence, bool) {
			e.Facts = codexRequestFacts(raw, admitted, e.EventAt, "")
			stored, err := encodeRequestFacts(e)
			if err != nil {
				t.Fatal(err)
			}
			return codexLegacyLast(e, []byte(stored.String), true)
		}
		last, ok := read()
		if !ok || last.Known != codexBillingBits || last.Present&codexWriteBit != 0 || last.Value.CacheWrite != 0 {
			t.Fatal(last)
		}
		raw["cache_write_input_tokens"] = 0.0
		if _, ok := read(); ok {
			t.Fatal("context only")
		}
		admitted["cache_write_tokens"] = 0
		if last, ok = read(); !ok || last.Present != codexBillingBits || last.Value.CacheWrite != 0 {
			t.Fatal(last)
		}
		raw["cache_write_input_tokens"] = nil
		if _, ok = read(); ok {
			t.Fatal("invalid last")
		}
		raw["cache_write_input_tokens"] = float64(1 << 53)
		if last, ok = read(); !ok || last.Present&codexWriteBit != 0 {
			t.Fatal(last)
		}
		e.EventID = "different"
		if _, ok = read(); ok {
			t.Fatal("wrong legacy locator")
		}
	})
}

func TestGuardianEvidenceCodec(t *testing.T) {
	t.Run("parent turn keys", testGuardianParentTurnRows)
	t.Run("replacement retirement", testGuardianReplacementRetirement)
	digest := codexDigest("private-response-id")
	generation, second := newCodexGeneration(), newCodexGeneration()
	boundary := hash([]byte("verified-request"))
	observed, ok := codexObservedVector(guardianInput(), true)
	if !ok || !observed.complete() || !codexHex(generation, 16) || generation == second {
		t.Fatal("invalid fixture")
	}
	t.Run("presence and admission", func(t *testing.T) {
		for _, key := range []string{"input_tokens", "output_tokens"} {
			raw := guardianInput()
			delete(raw, key)
			if _, ok := codexObservedVector(raw, true); ok {
				t.Fatal("missing mandatory field")
			}
			if p, ok := codexObservedVector(raw, false); !ok || p.complete() {
				t.Fatal("legacy presence")
			}
			raw[key] = nil
			if _, ok := codexObservedVector(raw, true); ok {
				t.Fatal("null mandatory field")
			}
		}
		for key, value := range map[string]any{"cached_input_tokens": 201.0, "reasoning_output_tokens": 21.0, "total_tokens": 0.5,
			"input_tokens": float64(1 << 53), "output_tokens": "2", "cache_write_input_tokens": -1.0} {
			raw := guardianInput()
			raw[key] = value
			if _, ok := codexObservedVector(raw, true); ok {
				t.Fatal(key)
			}
		}
		raw := guardianInput()
		delete(raw, "reasoning_output_tokens")
		raw["total_tokens"] = nil
		p, ok := codexObservedVector(raw, true)
		if !ok || p.Omitted != codexReasoningBit || p.Present != codexBillingBits || p.Known != codexAllBits || p.possible() {
			t.Fatal(p)
		}
		if codexEvidenceHash("a", "bc", nil) == codexEvidenceHash("a", "b", "c") ||
			codexEvidenceHash("a", nil) == codexEvidenceHash("a", "") {
			t.Fatal("ambiguous encoding")
		}
	})

	t.Run("cursor and tails", func(t *testing.T) {
		for _, turn := range []string{"", "ordinary"} {
			state := parseState{turn: turn}
			if ok, e, err := restoreCodexSignalWithEvidence(&state); ok || err != nil || state.turn != turn || e.Generation != "" {
				t.Fatal(e, err)
			}
			if stored, err := storedCodexTurnWithEvidence(state, "", codexCursorVectors{}); err != nil || stored != storedCodexTurn(state) {
				t.Fatal("legacy fast path")
			}
		}
		stored, err := storedCodexTurnWithEvidence(parseState{}, generation, codexCursorVectors{})
		if err != nil {
			t.Fatal(err)
		}
		state := parseState{turn: stored}
		if ok, e, err := restoreCodexSignalWithEvidence(&state); err != nil || !ok || e.Generation != generation || state.turn != "" {
			t.Fatal(e, err)
		}
		state = parseState{turn: "exec", turnIndex: 3, codexOutput: true, codexAwaitingContext: true, codexProducerVersion: "1.2.3", codexPricing: codexPricingCursor{Guardian: true, Tier: "fast"}}
		r := &state.codexRollout
		r.Meta.Owner = "child"
		r.Meta.Role = "guardian"
		zero := codexTokenVector{}
		r.NativeTail = &codexNativeTail{Digest: digest, Turn: "exec", Offset: 70, Usage: zero, Cumulative: &zero, AwaitingOld: true}
		r.LegacyTail = &codexLegacyTail{Turn: "exec", Offset: 120, Usage: zero, Total: zero}
		r.CompactTail = &zero
		v, err := codexTailVectors(*r)
		if err != nil || v.NativeUsage.Known != codexRequiredBits || v.NativeUsage.NullOneOf != 0 ||
			v.NativeCumulative.Known|v.LegacyLast.Known|v.LegacyTotal.Known|v.Compact.Known != 0 {
			t.Fatal(v, err)
		}
		old := storedCodexTurn(state)
		legacy := parseState{turn: old}
		if ok, e, err := restoreCodexSignalWithEvidence(&legacy); err != nil || !ok || e.Generation != "" || storedCodexTurn(legacy) != old {
			t.Fatal("old cursor changed")
		}
		v.NativeID, v.LegacyID, v.CompactID = hash([]byte("native")), hash([]byte("legacy")), hash([]byte("compact"))
		v.NativeUsage.Present, v.NativeUsage.Known = codexAllBits, codexAllBits
		v.LegacyLast.Known = codexBillingBits
		stored, err = storedCodexTurnWithEvidence(state, generation, v)
		if err != nil {
			t.Fatal(err)
		}
		after := parseState{turn: stored}
		ok, e, err := restoreCodexSignalWithEvidence(&after)
		if err != nil || !ok || e.Generation != generation || !reflect.DeepEqual(v, e.Vectors) || storedCodexTurn(after) != old {
			t.Fatal(e, err)
		}
		if s, err := storedCodexTurnWithEvidence(after, e.Generation, e.Vectors); err != nil || s != stored {
			t.Fatal("unstable cursor")
		}
		damaged := parseState{turn: strings.Replace(stored, `"Offset":70`, `"Offset":71`, 1)}
		if _, e, err = restoreCodexSignalWithEvidence(&damaged); err != nil || e.Generation != "" || damaged.codexRollout.NativeTail.Offset != 71 {
			t.Fatal("tail dependency lost")
		}
		v.LegacyTotal.Value.Input = 3
		if _, err := storedCodexTurnWithEvidence(state, generation, v); err == nil {
			t.Fatal("wrong cumulative endpoint")
		}
	})

	exec := guardianCandidate(t, codexExecution, guardianInput(), codexPricingCursor{Guardian: true})
	local := guardianCandidate(t, codexRawProof, guardianInput(), codexPricingCursor{})
	local.Role = exec.Role
	parent := guardianCandidate(t, codexGuardian, guardianInput(), codexPricingCursor{})
	other := guardianCandidate(t, codexExecution, guardianInput(), codexPricingCursor{})
	other.Source, other.Thread = "independent", "independent-child"
	cs := []codexResponseCandidate{parent, exec, local, other}
	a := newCodexMember(digest, exec, generation, boundary, observed)
	b := newCodexMember(digest, local, generation, boundary, observed)
	c := newCodexMember(digest, parent, second, hash([]byte("parent-request")), observed)
	d := newCodexMember(digest, other, second, boundary, observed)
	e1, _ := guardianLegacyRow(t, digest, cs...)
	e2, _ := guardianLegacyRow(t, digest, exec, parent, local, other)
	e3, _ := guardianLegacyRow(t, digest, other, exec, parent, local)
	link := codexEvidenceRelation{Kind: codexGroupLink, From: a.ID, To: c.ID, State: codexConfirmed}
	vote := codexEvidenceRelation{Kind: codexRawVote, From: a.ID, To: b.ID, Value: exec.Usage, State: codexConfirmed}
	pending := codexEvidenceRelation{Kind: codexGuardianVote, From: a.ID, To: c.ID, State: codexUnknown}
	g := codexEvidenceGroup{Keys: []string{e1.Key, e2.Key}, Members: []codexEvidenceMember{c, a, b}, Relations: []codexEvidenceRelation{link, vote, pending}, Closed: true}
	independent := codexEvidenceGroup{Keys: []string{e3.Key}, Members: []codexEvidenceMember{d}, Closed: true}
	events := []Event{e1, e2, e3}
	verify := func(c codexResponseCandidate) codexEvidenceOrigin {
		gen := generation
		if c.Source != exec.Source {
			gen = second
		}
		return codexEvidenceOrigin{Generation: gen}
	}
	rows, err := encodeCodexEvidence(digest, events, []codexEvidenceGroup{g, independent})
	if err != nil {
		t.Fatal(err)
	}
	t.Run("canonical references and privacy", func(t *testing.T) {
		originals := slices.Clone(cs)
		changed := g
		changed.Members = []codexEvidenceMember{a, b, c, a}
		changed.Relations = []codexEvidenceRelation{pending, vote, vote, link}
		changed.Keys = []string{e2.Key, e1.Key, e1.Key}
		repeated, err := encodeCodexEvidence(digest, []Event{e3, e2, e1}, []codexEvidenceGroup{independent, changed})
		if err != nil || !reflect.DeepEqual(rows, repeated) || !slices.Equal(cs, originals) {
			t.Fatal("noncanonical encoding", err)
		}
		bodies := 0
		for _, row := range rows {
			fields, ok := codexObject(row.Raw)
			if !ok || fields["evidence_v1"] == nil || bytes.Contains(row.Raw, []byte("private-response-id")) ||
				bytes.Contains(fields["evidence_v1"], []byte(exec.Source)) {
				t.Fatal("unexpected material in evidence")
			}
			var ref codexEvidenceRef
			if json.Unmarshal(fields["evidence_v1"], &ref) != nil {
				t.Fatal("invalid reference")
			}
			if ref.Group != nil {
				bodies++
				if row.Key != e3.Key && row.Key != min(e1.Key, e2.Key) {
					t.Fatal("wrong carrier")
				}
			}
			var f RequestFacts
			if err := f.Scan(row.Raw); err != nil || f.codexResponse == nil || len(f.codexResponse.Representations) != 4 {
				t.Fatal("legacy reader", err)
			}
			public, err := json.Marshal(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{"codex_rollout", "evidence_v1", exec.Source, digest, generation, boundary, "representations"} {
				if bytes.Contains(public, []byte(private)) {
					t.Fatal("leaked private metadata")
				}
			}
		}
		if bodies != 2 {
			t.Fatal("relation set duplicated")
		}
		shuffled := slices.Clone(rows)
		slices.Reverse(shuffled)
		got, err := decodeCodexEvidence(digest, shuffled, verify)
		if err != nil || got.Incomplete || len(got.Groups) != 2 || len(got.Unassigned) != 0 {
			t.Fatal(got, err)
		}
		replay, err := encodeCodexEvidence(digest, events, got.Groups)
		if err != nil || !reflect.DeepEqual(replay, rows) {
			t.Fatal("round trip", err)
		}
		priced := exec
		priced.Model = "changed-model"
		if newCodexMember(digest, priced, generation, boundary, observed).ID != a.ID {
			t.Fatal("pricing changed identity")
		}
		priced.RootTurn = "another"
		if newCodexMember(digest, priced, generation, boundary, observed).ID == a.ID {
			t.Fatal("context not bound")
		}
	})

	t.Run("dependency loss is local", func(t *testing.T) {
		for _, mode := range []string{"missing carrier", "old writer", "wrong ref", "bad version", "changed original", "generation lost", "replaced", "revoked"} {
			t.Run(mode, func(t *testing.T) {
				input := slices.Clone(rows)
				for i, row := range input {
					if row.Key == e3.Key {
						continue
					}
					if mode == "missing carrier" && row.Key == min(e1.Key, e2.Key) {
						input = slices.Delete(input, i, i+1)
						break
					}
					if row.Key != max(e1.Key, e2.Key) {
						continue
					}
					switch mode {
					case "old writer":
						var f RequestFacts
						if err := f.Scan(row.Raw); err != nil {
							t.Fatal(err)
						}
						old, err := encodeRequestFacts(Event{Facts: &f, EventAt: f.ObservedAt})
						if err != nil {
							t.Fatal(err)
						}
						input[i].Raw = []byte(old.String)
					case "wrong ref":
						input[i].Raw = bytes.Replace(row.Raw, []byte(`"content":"`), []byte(`"content":"a`), 1)
					case "bad version":
						input[i].Raw = bytes.Replace(row.Raw, []byte(`"version":1`), []byte(`"version":9`), 1)
					case "changed original":
						input[i].Raw = bytes.Replace(row.Raw, []byte(`"Offset":95`), []byte(`"Offset":96`), 1)
					}
				}
				check := func(c codexResponseCandidate) codexEvidenceOrigin {
					o := verify(c)
					if c.Kind == codexGuardian {
						switch mode {
						case "generation lost":
							o.Generation = ""
						case "replaced":
							o.Generation = generation
						case "revoked":
							o.Revoked = true
						}
					}
					return o
				}
				got, err := decodeCodexEvidence(digest, input, check)
				if err != nil {
					t.Fatal(err)
				}
				untouched, localVote := false, false
				for _, group := range got.Groups {
					if group.Keys[0] == e3.Key {
						untouched = group.Closed && len(group.Members) == 1 && group.Members[0].ID == d.ID
						continue
					}
					for _, r := range group.Relations {
						if r.State == codexConfirmed && r.Kind == codexRawVote {
							localVote = true
						}
						if r.To == c.ID && (mode == "generation lost" && r.State != codexUnknown || mode == "replaced" || mode == "revoked") {
							t.Fatal("stale parent link")
						}
					}
				}
				if !untouched {
					t.Fatal("unrelated group lost")
				}
				if mode == "replaced" || mode == "revoked" {
					if !localVote || !slices.Equal(got.Revoked, []string{c.ID}) {
						t.Fatal("wrong revocation", got)
					}
				} else if !got.Incomplete || localVote != (mode == "generation lost") {
					t.Fatal("wrong degradation", got)
				}
			})
		}
	})
	t.Run("request boundary recheck", func(t *testing.T) {
		check := func(x codexResponseCandidate) codexEvidenceOrigin {
			o := verify(x)
			if x.Kind == codexRawProof {
				o.Boundary = hash([]byte("verified changed boundary"))
			}
			return o
		}
		got, err := decodeCodexEvidence(digest, rows, check)
		if err != nil || !slices.Equal(got.Revoked, []string{b.ID}) {
			t.Fatal(got, err)
		}
		for _, group := range got.Groups {
			for _, relation := range group.Relations {
				if relation.From == b.ID || relation.To == b.ID {
					t.Fatal("retained revoked endpoint")
				}
			}
		}
		withoutBoundary := newCodexMember(digest, other, second, "", observed)
		bad := codexEvidenceGroup{Members: []codexEvidenceMember{withoutBoundary}, Closed: true}
		if bad.normalize(digest) == nil {
			t.Fatal("incomplete membership allowed negative conclusion")
		}
	})
	t.Run("reject inconsistent slots and dependencies", func(t *testing.T) {
		for _, mutate := range []func(*codexEvidenceGroup){
			func(g *codexEvidenceGroup) { g.Members[0].Usage.Known = 0 },
			func(g *codexEvidenceGroup) { g.Members[0].ID = b.ID },
			func(g *codexEvidenceGroup) { g.Members[1].Boundary = hash([]byte("different")) },
			func(g *codexEvidenceGroup) { g.Members[2].Usage.Present &^= codexWriteBit },
			func(g *codexEvidenceGroup) { g.Relations[1].Value = &codexTokenVector{} },
			func(g *codexEvidenceGroup) { g.Members[2].GroupOnly = true },
			func(g *codexEvidenceGroup) { g.Relations[1].To = d.ID },
			func(g *codexEvidenceGroup) { g.Pending = true },
			func(g *codexEvidenceGroup) {
				g.Members = append(g.Members, newCodexMember(digest, exec, second, boundary, observed))
			},
			func(g *codexEvidenceGroup) {
				v := vote
				v.State, v.Value = codexUnknown, nil
				g.Relations = append(g.Relations, v)
			},
		} {
			bad := g
			bad.Members = slices.Clone(g.Members)
			bad.Relations = slices.Clone(g.Relations)
			mutate(&bad)
			if _, err := encodeCodexEvidence(digest, events, []codexEvidenceGroup{bad, independent}); err == nil {
				t.Fatal("accepted inconsistent group")
			}
		}
		if _, err := decodeCodexEvidence(digest, []codexEvidenceRow{{Key: e1.Key, Raw: []byte("{")}}, verify); err == nil {
			t.Fatal("unreadable facts treated as empty")
		}
	})
	t.Run("confirmed, retired and replacement edges", func(t *testing.T) {
		proved := pending
		proved.State, proved.Value = codexConfirmed, exec.Usage
		known := codexEvidenceGroup{Members: []codexEvidenceMember{a, c}, Relations: []codexEvidenceRelation{link, proved}, Closed: true}
		if err := known.normalize(digest); err != nil {
			t.Fatal(err)
		}
		retired := proved
		retired.State, retired.Value = codexRevoked, nil
		known.Relations = []codexEvidenceRelation{link, retired}
		if err := known.normalize(digest); err != nil {
			t.Fatal(err)
		}
		active := exec
		active.Source = "new-source"
		raw := guardianInput()
		raw["input_tokens"], raw["total_tokens"] = 100.0, 120.0
		lower, ok := codexObservedVector(raw, true)
		if !ok {
			t.Fatal("fixture")
		}
		active.Usage = &lower.Value
		active.Facts = codexPricingCursor{Guardian: true}.facts(codexRequestFacts(raw, lower.Value.tokens(), active.At, ""), active.At, "")
		next := newCodexMember(digest, active, second, boundary, lower)
		former := a
		former.GroupOnly = true
		replacement := codexEvidenceRelation{Kind: codexReplacement, From: a.ID, To: next.ID, State: codexConfirmed}
		g := codexEvidenceGroup{Members: []codexEvidenceMember{former, c, next}, Relations: []codexEvidenceRelation{link, replacement}}
		if err := g.normalize(digest); err != nil {
			t.Fatal(err)
		}
		g.Relations = append(g.Relations, proved)
		if g.normalize(digest) == nil {
			t.Fatal("replaced member was allowed to vote again")
		}
	})
	t.Run("dual requires both independent endpoints", func(t *testing.T) {
		paired := a
		paired.Candidate.Pair, paired.Candidate.Corroborated = "dual", true
		paired.Cumulative = &observed
		paired.Legacy = &codexDualEndpoint{At: guardianAt, Offset: 100, Last: observed, Total: &observed}
		relation := codexEvidenceRelation{Kind: codexDualVote, From: a.ID, To: paired.dualID(), Value: exec.Usage, State: codexConfirmed}
		group := codexEvidenceGroup{Members: []codexEvidenceMember{paired}, Relations: []codexEvidenceRelation{relation}}
		if err := group.normalize(digest); err != nil {
			t.Fatal(err)
		}
		incomplete := observed
		incomplete.Present &^= codexWriteBit
		group.Members[0].Legacy.Total = &incomplete
		if group.normalize(digest) == nil {
			t.Fatal("tail pair alone certified legacy endpoint")
		}
	})
}

// Use the two independent parent turns from TestGuardianParentTurnKeys.
// The codec gets the partition as input. Keys alone must not create votes.
func testGuardianParentTurnRows(t *testing.T) {
	digest := codexDigest("response")
	dir := t.TempDir()
	generations := make(map[string]string)
	read := func(name string, lines ...string) codexEvidenceMember {
		t.Helper()
		f := proofRollout{path: filepath.Join(dir, name+".jsonl"), generation: newCodexGeneration()}
		writeSource(t, f.path, lines...)
		members := f.read(t).Members[digest]
		if len(members) != 1 {
			t.Fatalf("%s: got %d representations", name, len(members))
		}
		generations[f.path] = f.generation
		return members[0]
	}
	verify := func(c codexResponseCandidate) codexEvidenceOrigin {
		return codexEvidenceOrigin{Generation: generations[c.Source]}
	}
	b := read("B", guardianChildLines(t, treeChild, treeParent, "response", "t1", 200)...)
	c := read("C", guardianChildLines(t, treeOther, treeParent, "response", "t2", 42)...)
	meta := treeMeta(t, treeParent, treeParent, nil)
	first := read("G1", meta, treeGuardian(t, "response", "t1", "gpt-5.4", 200))
	second := read("G2", meta, treeGuardian(t, "response", "t2", "gpt-5.4", 42))
	all := []codexResponseCandidate{b.Candidate, c.Candidate, first.Candidate, second.Candidate}
	enc := base64.RawURLEncoding.EncodeToString
	prefix := codexResponsePrefix + digest + ":guardian-turn-v1:" + enc([]byte(treeParent)) + ":"
	k1, k2 := prefix+enc([]byte("t1")), prefix+enc([]byte("t2"))
	short := codexLedgerKey(digest, codexGuardian, treeParent)
	events := []Event{
		codexLedgerEvent(k1, codexExecution, b.Candidate, true, false, all),
		codexLedgerEvent(k2, codexExecution, c.Candidate, true, false, all),
	}
	groups := []codexEvidenceGroup{
		{Keys: []string{k1}, Members: []codexEvidenceMember{b, first}},
		{Keys: []string{k2}, Members: []codexEvidenceMember{c, second}},
	}
	wrongParent := codexResponsePrefix + digest + ":guardian-turn-v1:" + enc([]byte(treeChild)) + ":" + enc([]byte("t1"))
	for _, key := range []string{wrongParent, k1 + "=", short + ":t1"} {
		if codexEvidenceRowMatches(key, digest, events[0].Facts.codexResponse) {
			t.Fatalf("accepted mismatched or noncanonical Guardian key %q", key)
		}
	}
	for _, tc := range []struct{ name, key string }{{"both", k1}, {"mixed", short}} {
		t.Run(tc.name, func(t *testing.T) {
			es, gs := slices.Clone(events), slices.Clone(groups)
			es[0].Key, gs[0].Keys = tc.key, []string{tc.key}
			rows, err := encodeCodexEvidence(digest, es, gs)
			if err != nil {
				t.Fatal(err)
			}
			got, err := decodeCodexEvidence(digest, rows, verify)
			if err != nil || got.Incomplete || len(got.Groups) != 2 || len(got.Unassigned) != 0 {
				t.Fatalf("lost parent turn: %v, %d groups", err, len(got.Groups))
			}
			replay, err := encodeCodexEvidence(digest, es, got.Groups)
			if err != nil || !reflect.DeepEqual(replay, rows) {
				t.Fatal("parent turn round trip changed evidence", err)
			}
		})
	}
	t.Run("group binding", func(t *testing.T) {
		// Every row lists both turns. Keep those originals intact and check
		// that a reference to the other partition cannot validate this key.
		swapped := slices.Clone(groups)
		swapped[0].Keys, swapped[1].Keys = groups[1].Keys, groups[0].Keys
		if _, err := encodeCodexEvidence(digest, events, swapped); err != errCodexEvidence {
			t.Fatal("encoded the other group's parent turn")
		}
		var rows []codexEvidenceRow
		for i, e := range events {
			g := groups[1-i]
			g.Rows = []string{codexEvidenceRowID(e.Key, codexExecution)}
			ref := g.reference(digest)
			ref.Group = &g
			raw, err := encodeRequestFactsWithEvidence(e, &ref)
			if err != nil {
				t.Fatal(err)
			}
			rows = append(rows, codexEvidenceRow{Key: e.Key, Raw: []byte(raw.String)})
		}
		got, err := decodeCodexEvidence(digest, rows, verify)
		if err != nil || !got.Incomplete || len(got.Groups) != 0 || len(got.Unassigned) != len(all) {
			t.Fatalf("misbound parents: %v, %d groups, %d originals", err, len(got.Groups), len(got.Unassigned))
		}
	})
}

// Exercise both the writer and an existing, correctly checksummed R1 record.
// The decoder test must not depend on a successful write of invalid evidence.
func testGuardianReplacementRetirement(t *testing.T) {
	digest := codexDigest("replacement")
	makeMember := func(kind, source string, input float64) codexEvidenceMember {
		t.Helper()
		raw := guardianInput()
		raw["input_tokens"], raw["total_tokens"] = input, input+20
		p, ok := codexObservedVector(raw, true)
		if !ok {
			t.Fatal("fixture")
		}
		c := guardianCandidate(t, kind, raw, codexPricingCursor{Guardian: kind == codexExecution})
		c.Source = source
		if kind == codexRawProof {
			c.Role = codexGuardian
		}
		if source == "independent" {
			c.Thread = "other-child"
		}
		return newCodexMember(digest, c, hash([]byte(source))[:32], hash([]byte("boundary-"+source)), p)
	}
	verify := func(c codexResponseCandidate) codexEvidenceOrigin {
		return codexEvidenceOrigin{Generation: hash([]byte(c.Source))[:32]}
	}
	old := makeMember(codexExecution, "old", 200)
	old.Candidate.Pair, old.Candidate.Corroborated = "dual", true
	old.Cumulative = &old.Usage
	old.Legacy = &codexDualEndpoint{At: guardianAt, Offset: 110, Last: old.Usage, Total: &old.Usage}
	request := makeMember(codexGuardian, "parent", 200)
	local := makeMember(codexRawProof, "old", 200)
	next := makeMember(codexExecution, "new", 100)
	proof := makeMember(codexRawProof, "new", 100)
	other := makeMember(codexExecution, "independent", 200)
	otherProof := makeMember(codexRawProof, "independent", 200)
	all := []codexResponseCandidate{next.Candidate, old.Candidate, request.Candidate, local.Candidate, proof.Candidate, other.Candidate, otherProof.Candidate}
	e, _ := guardianLegacyRow(t, digest, all...)
	ind := codexLedgerEvent(codexLedgerKey(digest, codexExecution, other.Candidate.Thread), codexExecution, other.Candidate, true, false, all)
	link := codexEvidenceRelation{Kind: codexGroupLink, From: old.ID, To: request.ID, State: codexConfirmed}
	newVote := codexEvidenceRelation{Kind: codexRawVote, From: next.ID, To: proof.ID, State: codexConfirmed, Value: next.Candidate.Usage}
	indVote := codexEvidenceRelation{Kind: codexRawVote, From: other.ID, To: otherProof.ID, State: codexConfirmed, Value: other.Candidate.Usage}
	independent := codexEvidenceGroup{Keys: []string{ind.Key}, Members: []codexEvidenceMember{other, otherProof}, Relations: []codexEvidenceRelation{indVote}, Closed: true}
	guardianVote := codexEvidenceRelation{Kind: codexGuardianVote, From: old.ID, To: request.ID, State: codexConfirmed, Value: old.Candidate.Usage}
	rawVote := codexEvidenceRelation{Kind: codexRawVote, From: old.ID, To: local.ID, State: codexConfirmed, Value: old.Candidate.Usage}
	dualVote := codexEvidenceRelation{Kind: codexDualVote, From: old.ID, To: old.dualID(), State: codexConfirmed, Value: old.Candidate.Usage}

	encode := func(g codexEvidenceGroup) ([]codexEvidenceRow, error) {
		return encodeCodexEvidence(digest, []Event{e, ind}, []codexEvidenceGroup{g, independent})
	}
	inject := func(t *testing.T, rows []codexEvidenceRow, g codexEvidenceGroup) []codexEvidenceRow {
		t.Helper()
		g.Rows = []string{codexEvidenceRowID(e.Key, e.Facts.codexResponse.Scope)}
		ref := g.reference(digest)
		ref.Group = &g
		raw, err := encodeRequestFactsWithEvidence(e, &ref)
		if err != nil {
			t.Fatal(err)
		}
		injected := slices.Clone(rows)
		for i, row := range injected {
			if row.Key == e.Key {
				injected[i].Raw = []byte(raw.String)
			}
		}
		return injected
	}
	check := func(t *testing.T, rows []codexEvidenceRow, origin func(codexResponseCandidate) codexEvidenceOrigin,
		former string, only, damaged bool, want ...codexEvidenceRelation) codexEvidenceSnapshot {
		t.Helper()
		got, err := decodeCodexEvidence(digest, rows, origin)
		if err != nil || len(got.Groups) != 2 || len(got.Unassigned) != 0 || len(got.Conflicts) != 0 {
			t.Fatalf("lost groups: %v, %d", err, len(got.Groups))
		}
		for _, group := range got.Groups {
			if group.Keys[0] == ind.Key {
				if !group.Closed || !reflect.DeepEqual(group.Relations, independent.Relations) {
					t.Fatal("independent 200 changed")
				}
				continue
			}
			if !slices.ContainsFunc(group.Members, func(m codexEvidenceMember) bool { return m.ID == former && m.GroupOnly == only }) {
				t.Fatalf("former endpoint GroupOnly must be %v, closed=%v incomplete=%v", only, group.Closed, got.Incomplete)
			}
			if group.Closed == damaged || got.Incomplete != damaged {
				t.Fatalf("closed=%v incomplete=%v", group.Closed, got.Incomplete)
			}
			if len(group.Relations) != len(want) {
				t.Fatalf("retained %d relations, want %d", len(group.Relations), len(want))
			}
			for _, r := range want {
				if !slices.ContainsFunc(group.Relations, func(x codexEvidenceRelation) bool { return reflect.DeepEqual(x, r) }) {
					t.Fatalf("missing %s %s", r.State, r.Kind)
				}
			}
		}
		return got
	}
	t.Run("successor invalidation", func(t *testing.T) {
		replacement := codexEvidenceRelation{Kind: codexReplacement, From: old.ID, To: next.ID, State: codexConfirmed}
		former := old
		former.GroupOnly = true
		valid := codexEvidenceGroup{
			Keys: []string{e.Key}, Closed: true,
			Members:   []codexEvidenceMember{former, request, local, next, proof},
			Relations: []codexEvidenceRelation{link, newVote, replacement},
		}
		rows, err := encode(valid)
		if err != nil {
			t.Fatal(err)
		}
		bad := valid
		bad.Members = []codexEvidenceMember{old, request, local, next, proof}
		bad.Relations = append([]codexEvidenceRelation{guardianVote}, valid.Relations...)
		withSuccessor := func(origin codexEvidenceOrigin) func(codexResponseCandidate) codexEvidenceOrigin {
			return func(c codexResponseCandidate) codexEvidenceOrigin {
				if c.Source == next.Candidate.Source {
					return origin
				}
				return verify(c)
			}
		}
		t.Run("no reliable confirmation", func(t *testing.T) {
			removed := withSuccessor(codexEvidenceOrigin{Revoked: true})
			for _, state := range []string{codexUnknown, codexRevoked} {
				unconfirmed := replacement
				unconfirmed.State = state
				control := bad
				control.Relations = []codexEvidenceRelation{link, guardianVote, newVote, unconfirmed}
				saved, err := encode(control)
				if err != nil {
					t.Fatal(err)
				}
				check(t, saved, removed, old.ID, false, false, link, guardianVote)
			}
			unverified, mismatched := next, next
			unverified.Unverified = true
			mismatched.Counts = old.Counts
			for _, target := range []codexEvidenceMember{unverified, mismatched} {
				g := bad
				g.Members = []codexEvidenceMember{old, request, local, target, proof}
				check(t, inject(t, rows, g), removed, old.ID, false, true, link, guardianVote)
			}
			unknownVote, unknownReplacement := newVote, replacement
			unknownVote.State, unknownVote.Value = codexUnknown, nil
			unknownReplacement.State = codexUnknown
			check(t, inject(t, rows, bad), withSuccessor(codexEvidenceOrigin{}), old.ID, false, true, link, guardianVote, unknownVote, unknownReplacement)
		})
		t.Run("conflicting replacement", func(t *testing.T) {
			conflict, malformed := replacement, replacement
			conflict.State = codexRevoked
			malformed.Value = old.Candidate.Usage
			for _, extra := range []codexEvidenceRelation{conflict, malformed} {
				g := bad
				g.Relations = append(slices.Clone(bad.Relations), extra)
				for range 2 {
					injected := inject(t, rows, g)
					check(t, injected, withSuccessor(codexEvidenceOrigin{Revoked: true}), old.ID, false, true, link, guardianVote)
					check(t, injected, verify, old.ID, false, true, link, guardianVote, newVote)
					slices.Reverse(g.Relations)
				}
			}
		})
		revoked := []string{next.ID, proof.ID}
		slices.Sort(revoked)
		remaining := []codexResponseCandidate{old.Candidate, request.Candidate, local.Candidate, other.Candidate, otherProof.Candidate}
		events := []Event{
			codexLedgerEvent(e.Key, codexExecution, old.Candidate, false, false, remaining),
			codexLedgerEvent(ind.Key, codexExecution, other.Candidate, true, false, remaining),
		}
		for _, tc := range []struct {
			name   string
			origin codexEvidenceOrigin
		}{
			{"revoked", codexEvidenceOrigin{Revoked: true}},
			{"generation", codexEvidenceOrigin{Generation: hash([]byte("changed"))[:32]}},
			{"boundary", codexEvidenceOrigin{Generation: next.Generation, Boundary: hash([]byte("changed"))}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				changed := withSuccessor(tc.origin)
				check(t, rows, changed, old.ID, true, false, link)
				for _, reverse := range []bool{false, true} {
					g := bad
					if reverse {
						g.Relations = slices.Clone(g.Relations)
						slices.Reverse(g.Relations)
					}
					injected := inject(t, rows, g)
					if reverse {
						slices.Reverse(injected)
					}
					got := check(t, injected, changed, old.ID, true, true, link)
					if !slices.Equal(got.Revoked, revoked) {
						t.Fatal("wrong revoked endpoints", got.Revoked)
					}
					saved, err := encodeCodexEvidence(digest, events, got.Groups)
					if err != nil {
						t.Fatal(err)
					}
					again, err := decodeCodexEvidence(digest, saved, verify)
					if err != nil || !reflect.DeepEqual(again.Groups, got.Groups) || len(again.Revoked)+len(again.Unassigned)+len(again.Conflicts) != 0 {
						t.Fatal("re-encoding changed retirement or independent evidence", err)
					}
				}
			})
		}
	})
	for _, tc := range []struct {
		name string
		from string
		vote codexEvidenceRelation
	}{
		{"guardian-from", old.ID, guardianVote}, {"guardian-to", request.ID, guardianVote},
		{"raw", old.ID, rawVote}, {"dual", old.ID, dualVote},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replacement := codexEvidenceRelation{Kind: codexReplacement, From: tc.from, To: next.ID, State: codexConfirmed}
			g := codexEvidenceGroup{Keys: []string{e.Key}, Members: []codexEvidenceMember{old, request, local, next, proof}, Relations: []codexEvidenceRelation{tc.vote, link, newVote, replacement}, Closed: true}
			t.Run("encode", func(t *testing.T) {
				if _, err := encode(g); err != errCodexEvidence {
					t.Fatal("accepted confirmed replacement with old 200 and new 100")
				}
				noVote := g
				noVote.Relations = g.Relations[1:]
				if _, err := encode(noVote); err != errCodexEvidence {
					t.Fatal("residual member can become eligible again")
				}
			})
			valid := g
			valid.Members = slices.Clone(g.Members)
			for i, m := range valid.Members {
				valid.Members[i].GroupOnly = m.ID == tc.from
			}
			valid.Relations = g.Relations[1:]
			rows, err := encode(valid)
			if err != nil {
				t.Fatal(err)
			}
			check(t, rows, verify, tc.from, true, false, link, newVote, replacement)
			t.Run("decode", func(t *testing.T) {
				for _, reverse := range []bool{false, true} {
					bad := g
					bad.Relations = slices.Clone(g.Relations)
					if reverse {
						slices.Reverse(bad.Relations)
					}
					check(t, inject(t, rows, bad), verify, tc.from, true, true, link, newVote, replacement)
				}
			})
			for _, state := range []string{codexUnknown, codexRevoked} {
				unconfirmed := replacement
				unconfirmed.State = state
				control := g
				control.Relations = []codexEvidenceRelation{unconfirmed, tc.vote, newVote, link}
				rows, err := encode(control)
				if err != nil {
					t.Fatal(err)
				}
				check(t, rows, verify, tc.from, false, false, link, newVote, tc.vote, unconfirmed)
			}
		})
	}
}
