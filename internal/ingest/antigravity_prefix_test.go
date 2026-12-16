package ingest

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
)

// Only the two store identities are synthetic. The selected log identity,
// complete-line boundary, digest, and records come from the actual reader.
func prefixPublication(t *testing.T, domain AntigravityProofDomain, src Source, capture AntigravityCapture, prior *AntigravityProofRecord) *AntigravityProofRecord {
	t.Helper()
	store := "7:2"
	if domain == AntigravityProofSession {
		store = "7:3"
	}
	row := AntigravityProofRow{
		Domain: domain, RootIdentity: "7:1", StoreIdentity: store, SourceKey: src.Path,
		SessionID: src.Native.Summary.ID, Identity: src.Identity, Size: src.Size,
		Cursor: capture.Cursor, Prefix: capture.Prefix,
	}
	p, err := capture.ProofChange.Apply(row, prior, capture.ProofPeer)
	if err != nil || p == nil {
		t.Fatalf("publication %+v: %v", capture.ProofChange, err)
	}
	return p
}

func prefixCheckpoint(src Source, capture AntigravityCapture, local, peer *AntigravityProofRecord) AntigravityCheckpoint {
	return AntigravityCheckpoint{
		Identity: src.Identity, Cursor: capture.Cursor, Prefix: capture.Prefix, CursorKey: capture.CursorKey,
		CommittedCursor: capture.Cursor, CommittedPrefix: capture.Prefix,
		Proof: &AntigravityProofInput{Local: local, LookupPeer: func(context.Context) *AntigravityProofRecord { return peer }},
	}
}

func TestAntigravityProofPrefixDualBoundary(t *testing.T) {
	for _, domain := range []AntigravityProofDomain{AntigravityProofUsage, AntigravityProofSession} {
		other := AntigravityProofSession
		if domain == other {
			other = AntigravityProofUsage
		}
		home := t.TempDir()
		root := fixture.Roots(t, home)[0]
		a := fixture.Planner(1, 11, `,"text":"Alpha"`)
		b := fixture.Planner(2, 12, `,"text":"Beta"`)
		clean := `{"type":"CHECKPOINT","step_index":0}` + "\n" + a
		path := generationLog(t, root, a)
		base := generationSource(t, home)
		_, old := generationRead(t, base, AntigravityCheckpoint{})
		local := prefixPublication(t, domain, base, old, nil)
		target := prefixPublication(t, other, base, old, nil)

		generationWrite(t, path, []byte(clean))
		rewritten := generationSource(t, home)
		_, fresh := generationRead(t, rewritten, prefixCheckpoint(base, old, local, target))
		issuer := prefixPublication(t, domain, rewritten, fresh, local)
		boundary, ok := issuer.Replaces(target)
		if !ok || old.Cursor != 183 || boundary.Cursor != 220 || boundary.Digest != sha256.Sum256([]byte(clean)) {
			t.Fatalf("clean rewrite did not replace 183 at 220: %+v", fresh.ProofChange)
		}
		fragment := b[len(b)/2:]
		fixture.Append(t, path, fragment)
		log := generationSource(t, home)
		appendCheck := prefixCheckpoint(rewritten, fresh, issuer, target)
		appendCheck.Proof.LookupPeer = func(context.Context) *AntigravityProofRecord { t.Fatal("append queried peer"); return nil }
		_, advanced := generationRead(t, log, appendCheck)
		if !advanced.Append || !advanced.PreservedPrefix || advanced.Cursor != 311 || advanced.Torn != 1 {
			t.Fatalf("bad append: %+v", advanced)
		}
		advancedP := prefixPublication(t, domain, log, advanced, issuer)

		for _, provider := range []*AntigravityProofRecord{issuer, advancedP} {
			checkpoint := prefixCheckpoint(base, old, target, provider)
			lookups := 0
			checkpoint.Proof.LookupPeer = func(context.Context) *AntigravityProofRecord { lookups++; return provider }
			metrics := &Metrics{}
			var steps []int64
			got, err := (&Coordinator{antigravityMetrics: metrics}).ResumeAntigravity(t.Context(), log, checkpoint,
				func() { t.Fatal("borrow restored parser state") }, func(r AntigravityRecord) {
					if lookups != 1 {
						t.Fatal("lookup must precede first record")
					}
					if r.Step != nil {
						steps = append(steps, *r.Step)
					}
				})
			if err != nil || lookups != 1 || got.Append || got.PreservedPrefix || got.Torn != 1 || got.Cursor != 311 ||
				got.ProofChange.Action != AntigravityProofBorrow || got.ProofPeer != provider || !slices.Contains(steps, int64(1)) ||
				metrics.bytes.Load() != 311 {
				t.Fatalf("borrow: steps=%v bytes=%d capture=%+v err=%v", steps, metrics.bytes.Load(), got, err)
			}
			received := prefixPublication(t, other, log, got, target)
			if _, ok := received.Replaces(provider); ok {
				t.Fatal("borrow issued reverse endorsement")
			}
		}
	}
}

// Build a pair of local publications, then independently publish a clean
// rewrite and a later (possibly torn) append in just the usage domain.
func prefixHistory(t *testing.T, old, clean, suffix string) (string, string, AntigravityCheckpoint) {
	t.Helper()
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	path := generationLog(t, root, old)
	base := generationSource(t, home)
	_, u := generationRead(t, base, AntigravityCheckpoint{})
	_, s := generationRead(t, base, AntigravityCheckpoint{})
	usage := prefixPublication(t, AntigravityProofUsage, base, u, nil)
	session := prefixPublication(t, AntigravityProofSession, base, s, nil)
	generationWrite(t, path, []byte(clean))
	src := generationSource(t, home)
	_, fresh := generationRead(t, src, prefixCheckpoint(base, u, usage, session))
	issued := prefixPublication(t, AntigravityProofUsage, src, fresh, usage)
	if boundary, ok := issued.Replaces(session); !ok || boundary.Cursor != int64(len(clean)) {
		t.Fatal("clean rewrite lacked a matching proof")
	}
	if suffix != "" {
		fixture.Append(t, path, suffix)
		next := generationSource(t, home)
		_, advanced := generationRead(t, next, prefixCheckpoint(src, fresh, issued, nil))
		issued = prefixPublication(t, AntigravityProofUsage, next, advanced, issued)
	}
	check := prefixCheckpoint(base, s, session, issued)
	check.Cursor, check.Prefix = 0, "" // forced full read, local protection still applies
	return home, path, check
}

func rejectPrefix(t *testing.T, src Source, checkpoint AntigravityCheckpoint) {
	t.Helper()
	_, err := ResumeAntigravity(t.Context(), src, checkpoint, func() { t.Fatal("restored mismatched prefix") }, func(AntigravityRecord) {})
	if !errors.Is(err, errAntigravityTranscript) {
		t.Fatalf("expected unreadable transcript, got %v", err)
	}
}

func TestAntigravityProofPrefixRejectsDamagedBoundaries(t *testing.T) {
	old := fixture.Planner(1, 1, "")
	clean := "\r\n" + fixture.Planner(4, 4, "") + "\n"
	torn := "broken}\n"
	tail := fixture.Planner(6, 6, "")
	tip := clean + torn + tail
	home, path, check := prefixHistory(t, old, clean, torn+tail)
	for name, log := range map[string]string{
		"clean prefix only, later tail removed": clean + torn,
		"changed byte after clean boundary":     clean + "Broken}\n" + tail,
		"changed byte before clean boundary":    " " + tip[1:],
		"clean boundary inside line":            clean[:len(clean)-1] + " " + torn + tail,
		"current boundary inside line":          tip[:len(tip)-1] + " \n",
		"current boundary in unfinished tail":   tip[:len(tip)-1],
		"no recognized record":                  torn,
		"over record limit":                     tip + strings.Repeat("a", 4<<20) + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			generationWrite(t, path, []byte(log))
			rejectPrefix(t, generationSource(t, home), check)
		})
	}
	// The bytes after the last complete LF are neither hashed nor counted.
	more := fixture.Planner(7, 7, "")
	generationWrite(t, path, []byte(tip+more+"partial"))
	src := generationSource(t, home)
	records, got := generationRead(t, src, check)
	if len(records) != 3 || got.Torn != 1 || got.Cursor != int64(len(tip+more)) ||
		got.ProofChange.Action != AntigravityProofBorrow || got.Append || got.PreservedPrefix {
		t.Fatalf("unexpected complete range %+v, records=%v", got, records)
	}
	if p := prefixPublication(t, AntigravityProofSession, src, got, check.Proof.Local); p.Current().Digest != sha256.Sum256([]byte(tip+more)) {
		t.Fatal("wrong raw digest")
	}
}

func TestAntigravityProofPrefixRequiresBoundPeer(t *testing.T) {
	old := fixture.Planner(1, 1, "")
	clean := fixture.Planner(3, 3, "")
	home, _, check := prefixHistory(t, old, clean, "bad}\n")
	src := generationSource(t, home)
	for name, alter := range map[string]func(*AntigravityCheckpoint){
		"no capability": func(c *AntigravityCheckpoint) { c.Proof = nil },
		"no lookup":     func(c *AntigravityCheckpoint) { c.Proof.LookupPeer = nil },
		"peer unavailable": func(c *AntigravityCheckpoint) {
			c.Proof.LookupPeer = func(context.Context) *AntigravityProofRecord { return nil }
		},
		"wrong domain": func(c *AntigravityCheckpoint) {
			c.Proof.LookupPeer = func(context.Context) *AntigravityProofRecord { return c.Proof.Local }
		},
		"missing local proof": func(c *AntigravityCheckpoint) { c.Proof.Local = nil },
		"old cursor mismatch": func(c *AntigravityCheckpoint) { c.CommittedCursor++ },
		"wrong local digest": func(c *AntigravityCheckpoint) {
			c.CommittedPrefix = proofRow(AntigravityProofSession, fixture.Planner(2, 2, "")).Prefix
		},
		"malformed state": func(c *AntigravityCheckpoint) { c.CommittedPrefix += "." },
		"stale restoration cursor": func(c *AntigravityCheckpoint) {
			c.Cursor = int64(len(clean))
			c.Prefix = proofRow(AntigravityProofSession, clean).Prefix
			c.Proof.LookupPeer = nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			cp, input := check, *check.Proof
			cp.Proof = &input
			alter(&cp)
			rejectPrefix(t, src, cp)
		})
	}
	// Same bytes on another logical source must not make the original E portable.
	other := src
	other.Path += "-other"
	rejectPrefix(t, other, check)
}

func TestAntigravityProofPrefixLocalPriority(t *testing.T) {
	a := fixture.Planner(1, 1, "")
	b := fixture.Planner(2, 2, "")
	home := t.TempDir()
	path := generationLog(t, fixture.Roots(t, home)[0], a)
	base := generationSource(t, home)
	_, original := generationRead(t, base, AntigravityCheckpoint{})
	u := prefixPublication(t, AntigravityProofUsage, base, original, nil)
	s := prefixPublication(t, AntigravityProofSession, base, original, nil)
	fixture.Append(t, path, b)
	newer := generationSource(t, home)
	_, advanced := generationRead(t, newer, prefixCheckpoint(base, original, u, nil))
	later := prefixPublication(t, AntigravityProofUsage, newer, advanced, u)
	generationWrite(t, path, []byte(a+"bad}\n"))
	shorter := generationSource(t, home)
	_, continued := generationRead(t, shorter, prefixCheckpoint(base, original, s, later))
	shortP := prefixPublication(t, AntigravityProofSession, shorter, continued, s)
	rejectPrefix(t, shorter, prefixCheckpoint(newer, advanced, later, shortP))

	// A clean rewrite seen by one side that still extends the other cannot
	// authorize replacing that other side. Its own prefix already works.
	generationWrite(t, path, []byte(a+fixture.Planner(3, 3, "")))
	src := generationSource(t, home)
	_, rewrite := generationRead(t, src, prefixCheckpoint(newer, advanced, later, s))
	if rewrite.ProofChange.Local != AntigravityProofReplaced || rewrite.ProofChange.Peer != AntigravityProofContinues || rewrite.ProofPeer != nil {
		t.Fatalf("wrong prefix relations %+v", rewrite.ProofChange)
	}
	issued := prefixPublication(t, AntigravityProofUsage, src, rewrite, later)
	if _, ok := issued.Replaces(s); ok {
		t.Fatal("issued E for an unbroken prefix")
	}
	forced := prefixCheckpoint(base, original, s, issued)
	forced.Cursor, forced.Prefix = 0, ""
	_, same := generationRead(t, src, forced)
	if !same.PreservedPrefix || same.Append || same.ProofChange.Local != AntigravityProofContinues || same.ProofPeer != nil {
		t.Fatalf("forced replay lost local precedence %+v", same)
	}
}

func TestAntigravityProofPrefixPhysicalHandoff(t *testing.T) {
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), generationLogID, "", "")
	old := fixture.Planner(1, 1, "")
	full := fixture.Log(t, root, generationLogID, platform.AntigravityFullLog, old)
	base := generationSource(t, home)
	_, first := generationRead(t, base, AntigravityCheckpoint{})
	local := prefixPublication(t, AntigravityProofUsage, base, first, nil)
	cp := prefixCheckpoint(base, first, local, nil)
	main := platform.AntigravityLogPath(root, generationLogID, platform.AntigravityPrimaryLog)
	if err := os.Rename(full, main); err != nil {
		t.Fatal(err)
	}
	generationWrite(t, main, []byte(fixture.Planner(2, 2, "")+"bad}\n"))
	moved := generationSource(t, home)
	if moved.Native.observation.Identity != base.Native.observation.Identity {
		t.Fatal("rename lost physical identity")
	}
	cp.Proof.LookupPeer = nil
	rejectPrefix(t, moved, cp)
	if err := os.Rename(main, main+".saved"); err != nil {
		t.Fatal(err)
	}
	fixture.Log(t, root, generationLogID, platform.AntigravityPrimaryLog, old+"bad}\n")
	next := generationSource(t, home)
	if next.Native.observation.Identity == base.Native.observation.Identity {
		t.Fatal("expected different files")
	}
	cp.Proof.LookupPeer = func(context.Context) *AntigravityProofRecord { t.Fatal("new physical log queried peer"); return nil }
	records, capture := generationRead(t, next, cp)
	if len(records) != 1 || capture.Append || capture.PreservedPrefix || capture.Torn != 1 || capture.ProofChange.Local != AntigravityProofUnchecked {
		t.Fatalf("handoff was not a first read: %+v", capture)
	}
}

func TestAntigravityProofPrefixHandoffWithoutCapability(t *testing.T) {
	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, root, false), generationLogID, "", "")
	old := fixture.Planner(1, 1, "")
	fixture.Log(t, root, generationLogID, platform.AntigravityFullLog, old)
	base := generationSource(t, home)
	_, first := generationRead(t, base, AntigravityCheckpoint{})
	cp := prefixCheckpoint(base, first, nil, nil)
	cp.Proof = nil

	// Keep the fallback in place so the new primary is a distinct file.
	fixture.Log(t, root, generationLogID, platform.AntigravityPrimaryLog, old+"bad}\n"+fixture.Planner(3, 3, ""))
	next := generationSource(t, home)
	if next.Native.observation.Identity == base.Native.observation.Identity {
		t.Fatal("expected different files")
	}
	var steps []int64
	got, err := ResumeAntigravity(t.Context(), next, cp,
		func() { t.Fatal("restored fallback state in the new primary") }, func(r AntigravityRecord) {
			if r.Step != nil {
				steps = append(steps, *r.Step)
			}
		})
	if err != nil || got.Append || got.PreservedPrefix || !got.ProofChange.FullRead || got.Torn != 1 ||
		!slices.Equal(steps, []int64{1, 3}) {
		t.Fatalf("handoff: steps=%v capture=%+v err=%v", steps, got, err)
	}
}

func TestAntigravityProofPrefixCleanEligibility(t *testing.T) {
	old := fixture.Planner(1, 11, "") + fixture.Planner(2, 12, "")
	clean := fixture.Planner(4, 4, "")
	// The old boundary is beyond EOF or inside a complete whitespace line.
	for _, replacement := range []string{clean, clean + strings.Repeat(" ", len(old)) + "\n"} {
		home, _, check := prefixHistory(t, old, replacement, "bad}\n")
		_, capture := generationRead(t, generationSource(t, home), check)
		if capture.ProofChange.Action != AntigravityProofBorrow {
			t.Fatal("independent shorter rewrite was not verified")
		}
	}

	home := t.TempDir()
	root := fixture.Roots(t, home)[0]
	log := generationLog(t, root, old)
	base := generationSource(t, home)
	_, prior := generationRead(t, base, AntigravityCheckpoint{})
	u := prefixPublication(t, AntigravityProofUsage, base, prior, nil)
	s := prefixPublication(t, AntigravityProofSession, base, prior, nil)
	check := prefixCheckpoint(base, prior, u, s)
	generationWrite(t, log, []byte(`{"type":"UNKNOWN"}`+"\n"))
	src := generationSource(t, home)
	_, unrecognized := generationRead(t, src, check)
	if unrecognized.ProofChange.Recognized || unrecognized.ProofPeer != nil {
		t.Fatal("unrecognized rewrite could issue E")
	}
	if _, ok := prefixPublication(t, AntigravityProofUsage, src, unrecognized, u).Replaces(s); ok {
		t.Fatal("unrecognized rewrite issued E")
	}

	// The full log can fill the missing step, but that cannot turn a
	// damaged in-place rewrite into a clean observation.
	primary := clean + "bad}\n" + fixture.Planner(6, 6, "")
	generationWrite(t, log, []byte(primary))
	full := fixture.Log(t, root, generationLogID, platform.AntigravityFullLog, fixture.Planner(5, 5, ""))
	src = generationSource(t, home)
	rejectPrefix(t, src, check)
	_, first := generationRead(t, src, AntigravityCheckpoint{})
	if first.Torn != 1 || first.Recovered != 1 || first.ProofChange.Torn != 1 || first.ProofPeer != nil {
		t.Fatalf("recovered line lost torn status: %+v", first)
	}
	if err := os.Truncate(full, antigravityFullLogLimit+1); err != nil {
		t.Fatal(err)
	}
	src = generationSource(t, home)
	metrics := &Metrics{}
	unrecovered, err := (&Coordinator{antigravityMetrics: metrics}).ResumeAntigravity(t.Context(), src, AntigravityCheckpoint{}, nil, func(AntigravityRecord) {})
	if err != nil || unrecovered.Recovered != 0 || unrecovered.Torn != 1 || metrics.bytes.Load() != int64(len(primary)) {
		t.Fatalf("oversize sibling must not be read, recovered=%d bytes=%d: %v", unrecovered.Recovered, metrics.bytes.Load(), err)
	}
}

func TestAntigravityProofPrefixCompletionConflict(t *testing.T) {
	paths, root, home := generationPaths(t)
	log := generationLog(t, root, fixture.Planner(1, 1, ""))
	base := generationSource(t, home)
	_, old := generationRead(t, base, AntigravityCheckpoint{})
	u := prefixPublication(t, AntigravityProofUsage, base, old, nil)
	s := prefixPublication(t, AntigravityProofSession, base, old, nil)
	generationWrite(t, log, []byte(fixture.Planner(4, 4, "")))
	generationLog(t, paths.Roots()[1], fixture.Planner(4, 99, ""))
	src := generationSource(t, home)
	_, got := generationRead(t, src, prefixCheckpoint(base, old, u, s))
	if !got.Conflict || got.ProofChange.Action != AntigravityProofClear || got.ProofPeer != nil {
		t.Fatalf("conflicting replica permitted a proof: %+v", got)
	}
}

func TestAntigravityProofPrefixChangedDuringLookup(t *testing.T) {
	home, path, cp := prefixHistory(t, fixture.Planner(1, 1, ""), fixture.Planner(4, 4, ""), "bad}\n")
	src := generationSource(t, home)
	lookup := cp.Proof.LookupPeer
	cp.Proof.LookupPeer = func(ctx context.Context) *AntigravityProofRecord {
		fixture.Append(t, path, fixture.Planner(6, 6, ""))
		return lookup(ctx)
	}
	if _, err := ReadAntigravity(t.Context(), src, cp, func(AntigravityRecord) {}); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("changed log admitted: %v", err)
	}
}
