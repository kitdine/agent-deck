package adaptertest

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"maps"
	"reflect"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/sourceid"
)

// One usage member per capture suffices to exercise the three write boundaries.
// A range survives a change of round, but not a change of object or replay.
type ocRange struct {
	source                       sourceid.Key
	object, format, replay, fork string
	generation, upper            int
}

// The slot is mutable; each snapshot retains its own proof and inventory.
type ocSlot struct {
	object, generation string
	version            uint64
	empty              bool
}

var ocContainer = ingest.Container{Client: sourceid.OpenCode, Slot: "standard"}

type ocSnapshot struct {
	slot                *ocSlot
	capture             ingest.ContainerCapture
	marks               []ingest.LogicalMark
	containers, members int
	closed              bool
}

var _ ingest.DatabaseAdapter = (*ocSlot)(nil)
var _ ingest.LogicalSnapshot = (*ocSnapshot)(nil)

func (slot *ocSlot) Capture(ctx context.Context, container ingest.Container, reg ingest.CommittedRegistration) (ingest.LogicalSnapshot, ingest.ContainerCapture, error) {
	if err := ctx.Err(); err != nil {
		return nil, ingest.ContainerCapture{}, err
	}
	if container != ocContainer || reg.Lineage == "" || reg.Version == 0 || reg.Version != slot.version {
		return nil, ingest.ContainerCapture{}, errors.New("invalid committed registration")
	}
	l := reg.Lineage
	capture := ingest.ContainerCapture{Client: container.Client, ContainerKey: container.Slot, FormatID: databaseFormat, FormatRevision: 1,
		Generation: slot.generation, State: ingest.KnownLineage, Lineage: l, RegistrationVersion: reg.Version, ObjectProof: []byte(slot.object)}
	snap := &ocSnapshot{slot: slot, capture: capture}
	if !slot.empty {
		key, err := sourceid.LogicalKey(container.Client, sourceid.DBSession, l, ocEncode("S"))
		if err != nil {
			return nil, ingest.ContainerCapture{}, err
		}
		snap.marks = []ingest.LogicalMark{{Key: key, Domain: ingest.DomainUsage, Lineage: l, Generation: slot.generation, CapturedToken: slot.generation}}
	}
	capture.ObjectProof = bytes.Clone(capture.ObjectProof)
	return snap, capture, nil
}

func (s *ocSnapshot) Enumerate(ctx context.Context, d ingest.Domain, yield func(ingest.LogicalMark) error) (ingest.DomainManifest, error) {
	if err := ctx.Err(); err != nil {
		return ingest.DomainManifest{}, err
	}
	if s.closed || d != ingest.DomainUsage {
		return ingest.DomainManifest{}, errors.New("unsupported inventory")
	}
	for _, mark := range s.marks {
		if err := yield(mark); err != nil {
			return ingest.DomainManifest{}, err
		}
	}
	return ingest.NewDomainManifest(d, s.marks), nil
}

func (s *ocSnapshot) Read(ctx context.Context, m ingest.LogicalMark, _ ingest.Cursor) (ingest.Prepared, error) {
	if err := ctx.Err(); err != nil {
		return ingest.Prepared{}, err
	}
	if s.closed || len(s.marks) != 1 || m != s.marks[0] {
		return ingest.Prepared{}, errors.New("unknown member")
	}
	return ingest.Prepared{Mark: m, VerifiedToken: m.CapturedToken}, nil
}

func (s *ocSnapshot) Revalidate(ctx context.Context, m ingest.LogicalMark, p ingest.Prepared) error {
	s.members++
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.closed || len(s.marks) != 1 || m != s.marks[0] || p.Mark != m || p.VerifiedToken != m.CapturedToken {
		return errors.New("invalid whole member")
	}
	return nil
}

func (s *ocSnapshot) RevalidateContainer(ctx context.Context, c ingest.ContainerCapture, m ingest.DomainManifest) error {
	s.containers++
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.closed || !reflect.DeepEqual(c, s.capture) || s.slot.object != string(c.ObjectProof) ||
		s.slot.version != c.RegistrationVersion || s.slot.generation != c.Generation ||
		m != ingest.NewDomainManifest(ingest.DomainUsage, s.marks) {
		return errors.New("stale container")
	}
	return nil
}

func (s *ocSnapshot) Close() error { s.closed = true; return nil }

type ocRound struct {
	span                      ocRange
	slot, token, view, header string
	ctx                       context.Context
	snapshot                  ingest.LogicalSnapshot
	capture                   *ingest.ContainerCapture
	manifest                  ingest.DomainManifest
	mark                      ingest.LogicalMark
}

func (slot *ocSlot) begin(t *testing.T, object, token string, empty bool) ocRound {
	t.Helper()
	slot.object, slot.generation, slot.empty = object, token, empty
	var adapter ingest.DatabaseAdapter = slot
	snap, c, err := adapter.Capture(t.Context(), ocContainer, ocRegistration)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := snap.Close(); err != nil {
			t.Error(err)
		}
	})
	var mark ingest.LogicalMark
	m, err := snap.Enumerate(t.Context(), ingest.DomainUsage, func(v ingest.LogicalMark) error { mark = v; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if c.State != ingest.KnownLineage || c.Lineage != "L" || c.RegistrationVersion != 1 || c.Generation != token || string(c.ObjectProof) != object ||
		c.Client != sourceid.OpenCode || c.ContainerKey != ocContainer.Slot || m.Domain != ingest.DomainUsage || (empty && m.MemberCount != 0) ||
		(!empty && (m.MemberCount != 1 || mark.CapturedToken != token || mark.Generation != token || mark.Lineage != c.Lineage || mark.Domain != ingest.DomainUsage)) {
		t.Fatalf("capture=%+v inventory=%+v mark=%+v", c, m, mark)
	}
	return ocRound{span: ocRange{mark.Key, object, c.FormatID, "normal", "root", 2, 2}, slot: c.Lineage, token: mark.CapturedToken, view: "view-" + token, header: "head", ctx: t.Context(), snapshot: snap, capture: &c, manifest: m, mark: mark}
}

func (r ocRound) valid() bool {
	return r.snapshot.RevalidateContainer(r.ctx, *r.capture, r.manifest) == nil
}

func ocEncode(id string) string { return base64.RawURLEncoding.EncodeToString([]byte(id)) }

func (r ocRound) fact(id string) ingest.FactIdentity {
	return ingest.FactIdentity{Client: sourceid.OpenCode, FormatID: r.span.format, Session: r.slot + ":" + ocEncode("S"), NativeID: id, EventKey: string(sourceid.OpenCode) + ":" + r.slot + ":" + ocEncode(id)}
}

type ocPage struct {
	round ocRound
	from  int
	facts []ingest.FactIdentity
}

type ocReceipt struct {
	span   ocRange
	header string
}

type ocConfirmation struct {
	token   string
	receipt ocReceipt
}

type ocCurrent struct {
	view, totalView, detailView, previous string
	manifest                              ingest.DomainManifest
	complete                              bool
}

func (r ocRound) current(previous string) ocCurrent {
	return ocCurrent{r.view, r.view, r.view, previous, r.manifest, true}
}

type ocLedger struct {
	counts            map[string]int
	position          int
	span              ocRange
	header            string
	completed         map[string]bool
	wholeToken        string
	historyGeneration string
	current           ocCurrent
	stale, absent     bool
	coverage          map[ingest.Domain]ingest.DomainManifest
}

func ocNewLedger() ocLedger {
	return ocLedger{completed: map[string]bool{}, counts: map[string]int{}, coverage: map[ingest.Domain]ingest.DomainManifest{}}
}

// The fake transaction validates the entire result before changing either axis.
func (s *ocLedger) page(r ocRound, result any) bool {
	p, ok := result.(ocPage)
	if !ok || r.manifest.MemberCount == 0 || !r.valid() {
		return false
	}
	pos := s.position
	if r.span != s.span {
		pos = 0
	}
	next := pos + len(p.facts)
	if p.round != r || p.from != pos || next > r.span.upper || len(p.facts) == 0 {
		return false
	}
	for _, f := range p.facts {
		if s.counts[f.EventKey] == 0 {
			s.counts[f.EventKey]++
		}
	}
	s.span, s.position = r.span, next
	s.header = r.header
	return true
}

// A receipt describes the committed position. It cannot complete an inventory.
func (s ocLedger) receipt() ocReceipt {
	if s.position != s.span.upper || s.position == 0 {
		return ocReceipt{}
	}
	return ocReceipt{s.span, s.header}
}

func (s *ocLedger) confirm(r ocRound, result any) bool {
	c, ok := result.(ocConfirmation)
	if !ok || r.manifest.MemberCount == 0 || !r.valid() {
		return false
	}
	proof := c.receipt
	if c.token != r.token || proof != s.receipt() || proof.span.generation > r.span.generation {
		return false
	}
	if proof.span.generation != r.span.generation {
		if r.header == "" || proof.header != r.header {
			return false
		}
		proof.span.generation = r.span.generation
	}
	if proof.span != r.span {
		return false
	}
	s.completed[r.token] = true
	return true
}

func (s *ocLedger) publish(r ocRound, result any) bool {
	c, ok := result.(ocCurrent)
	if !ok {
		return false
	}
	if !c.complete || c.manifest != r.manifest || c.view != r.view || c.totalView != r.view || c.detailView != r.view || c.previous != s.current.view || !r.valid() {
		s.stale = true
		return false
	}
	s.current, s.stale = c, false
	s.coverage[r.manifest.Domain] = r.manifest
	s.absent = r.manifest.MemberCount == 0
	return true
}

func (s *ocLedger) whole(r ocRound, result any) bool {
	p, ok := result.(ingest.Prepared)
	if !ok || r.snapshot.Revalidate(r.ctx, r.mark, p) != nil || !r.valid() {
		return false
	}
	s.wholeToken = p.VerifiedToken
	return true
}

func (s ocLedger) clone() ocLedger {
	s.counts = maps.Clone(s.counts)
	s.coverage = maps.Clone(s.coverage)
	s.completed = maps.Clone(s.completed)
	return s
}

var ocRegistration = ingest.CommittedRegistration{Version: 1, Lineage: "L"}

func TestOpenCodeContractSlot(t *testing.T) {
	s := ocNewLedger()
	slot := &ocSlot{version: 1}
	for i, object := range []string{"A", "B", "A"} {
		r := slot.begin(t, object, []string{"one", "two", "three"}[i], false)
		shared := r.fact("shared")
		if r.span.source.Stored != "opencode:db-session:L:Uw" || shared.Session != "L:Uw" || shared.EventKey != "opencode:L:c2hhcmVk" {
			t.Fatalf("%s changed identity: %+v %+v", object, r.span, shared)
		}
		unique := r.fact("only" + object)
		if !s.page(r, ocPage{r, 0, []ingest.FactIdentity{shared, unique}}) {
			t.Fatalf("round %d refused readable %s", i, object)
		}
		want := map[string]int{"opencode:L:c2hhcmVk": 1, "opencode:L:b25seUE": 1}
		if i > 0 {
			want["opencode:L:b25seUI"] = 1
		}
		if !maps.Equal(s.counts, want) {
			t.Fatalf("round %d counts %v, want %v", i, s.counts, want)
		}
	}
}

func TestOpenCodeContractHistoryPage(t *testing.T) {
	r := (&ocSlot{version: 1}).begin(t, "A", "one", false)
	s := ocNewLedger()
	s.current.view = "prior"
	first := r.fact("first")
	if !s.page(r, ocPage{r, 0, []ingest.FactIdentity{first}}) {
		t.Fatal("first page rejected")
	}
	want := ocNewLedger()
	want.current.view = "prior"
	want.header = r.header
	want.span, want.position, want.counts[first.EventKey] = r.span, 1, 1
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("page wrote beyond facts and position: %+v", s)
	}
	next := ocPage{r, 1, []ingest.FactIdentity{r.fact("second")}}
	if s.confirm(r, ocConfirmation{r.token, ocReceipt{r.span, r.header}}) {
		t.Fatal("incomplete range confirmed")
	}
	for _, change := range []func(*ocPage){
		func(p *ocPage) { p.from = 0 }, func(p *ocPage) { p.round.token = "old" }, func(p *ocPage) { p.round.view = "other" },
		func(p *ocPage) { p.round.span.object = "B" }, func(p *ocPage) { p.round.span.upper++ },
		func(p *ocPage) { p.facts = append(p.facts, first) },
	} {
		bad := next
		change(&bad)
		if s.page(r, bad) || !reflect.DeepEqual(s, want) {
			t.Fatalf("bad page changed committed state: %+v", bad)
		}
	}
	if !s.page(r, next) || s.position != 2 || s.counts["opencode:L:c2Vjb25k"] != 1 || len(s.completed) != 0 || s.current.view != "prior" || s.absent {
		t.Fatalf("last page implied completion or publication: %+v", s)
	}
}

func TestOpenCodeContractHistoryConfirmation(t *testing.T) {
	slot := &ocSlot{version: 1}
	old := slot.begin(t, "A", "old", false)
	s := ocNewLedger()
	if !s.page(old, ocPage{old, 0, []ingest.FactIdentity{old.fact("a"), old.fact("b")}}) {
		t.Fatal("seed page rejected")
	}
	if !s.confirm(old, ocConfirmation{old.token, s.receipt()}) || !s.completed["old"] {
		t.Fatal("old completion missing")
	}
	before := s.clone()
	r := slot.begin(t, "A", "new", false)
	c := ocConfirmation{r.token, s.receipt()}
	if s.confirm(r, ocConfirmation{old.token, s.receipt()}) || !reflect.DeepEqual(s, before) {
		t.Fatal("old token completed new inventory")
	}
	forged := c
	forged.receipt.header = "unissued"
	if s.confirm(r, forged) || !reflect.DeepEqual(s, before) {
		t.Fatal("unissued receipt accepted")
	}
	earlier := r
	earlier.span.generation--
	if s.confirm(earlier, c) || !reflect.DeepEqual(s, before) {
		t.Fatal("future receipt confirmed earlier generation or changed old completion")
	}
	later := r
	later.span.generation++
	for _, change := range []func(*ocRound){
		func(v *ocRound) { v.header = "" }, func(v *ocRound) { v.header = "changed" }, func(v *ocRound) { v.span.upper++ },
		func(v *ocRound) { v.span.object = "B" }, func(v *ocRound) { v.span.replay = "restore" },
		func(v *ocRound) { v.span.replay = "forced" }, func(v *ocRound) { v.span.format = "v2" }, func(v *ocRound) { v.span.fork = "changed" },
	} {
		bad := later
		change(&bad)
		if s.confirm(bad, c) || !reflect.DeepEqual(s, before) {
			t.Fatalf("ineligible receipt reused: %+v", bad)
		}
	}
	for _, round := range []ocRound{r, later} {
		trial := s.clone()
		want := before.clone()
		want.completed["new"] = true
		if !trial.confirm(round, c) || !reflect.DeepEqual(trial, want) {
			t.Fatalf("confirmation must only complete new inventory: %+v", trial)
		}
	}
}

func TestOpenCodeContractCurrent(t *testing.T) {
	s := ocNewLedger()
	slot := &ocSlot{version: 1}
	old := slot.begin(t, "A", "old", false)

	if !s.page(old, ocPage{old, 0, []ingest.FactIdentity{old.fact("kept")}}) {
		t.Fatal("history seed rejected")
	}
	prior := old.current("")
	if !s.publish(old, prior) {
		t.Fatal("initial publication rejected")
	}
	replacement := slot.begin(t, "B", "live", false)
	live := replacement.current(prior.view)
	if !s.publish(replacement, live) || s.current != live || s.absent || s.coverage[ingest.DomainUsage] != live.manifest {
		t.Fatal("live B did not replace A")
	}
	prior = live
	r := slot.begin(t, "B", "new", true)
	empty := r.current(prior.view)
	for name, change := range map[string]func(*ocCurrent){
		"session":        func(c *ocCurrent) { c.manifest = ingest.NewDomainManifest(ingest.DomainSession, nil) },
		"partial":        func(c *ocCurrent) { c.complete = false },
		"mixedTotal":     func(c *ocCurrent) { c.totalView = prior.view },
		"mixedDetail":    func(c *ocCurrent) { c.detailView = prior.view },
		"wrongView":      func(c *ocCurrent) { c.view = prior.view },
		"wrongPointer":   func(c *ocCurrent) { c.previous = "stale" },
		"wrongInventory": func(c *ocCurrent) { c.manifest = prior.manifest },
	} {
		bad := empty
		change(&bad)
		if s.publish(r, bad) || s.absent || !s.stale || s.current != prior || s.coverage[ingest.DomainUsage] != prior.manifest {
			t.Fatalf("%s replaced prior publication: %+v", name, s)
		}
	}
	slot.object = "C"
	if s.publish(r, empty) || s.absent || s.current != prior {
		t.Fatal("empty capture bypassed object revalidation")
	}
	r = slot.begin(t, "B", "final", true)
	empty = r.current(prior.view)
	if !s.publish(r, empty) {
		t.Fatal("empty publication rejected")
	}
	snap := r.snapshot.(*ocSnapshot)
	if snap.containers != 1 || snap.members != 0 {
		t.Fatalf("empty revalidations container=%d member=%d", snap.containers, snap.members)
	}
	want := ocNewLedger()
	want.counts["opencode:L:a2VwdA"] = 1
	want.position, want.span, want.header = 1, old.span, old.header
	want.absent, want.current = true, empty
	want.coverage[ingest.DomainUsage] = empty.manifest
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("current publication changed history or session domain: %+v", s)
	}
}

// An empty history inventory can finish independently of the current view.
func (s *ocLedger) finishEmptyHistory(r ocRound) bool {
	if r.manifest.MemberCount != 0 || !r.valid() {
		return false
	}
	s.historyGeneration = r.capture.Generation
	return true
}

func TestOpenCodeContractInventory(t *testing.T) {
	slot := &ocSlot{version: 1}
	r := slot.begin(t, "A", "one", false)
	s := ocNewLedger()
	if !s.publish(r, r.current("")) {
		t.Fatal("live seed rejected")
	}
	for _, round := range []ocRound{r, slot.begin(t, "A", "two", true)} {
		yielded := 0
		m, err := round.snapshot.Enumerate(t.Context(), ingest.DomainSession, func(ingest.LogicalMark) error { yielded++; return nil })
		if err == nil || yielded != 0 || m != (ingest.DomainManifest{}) {
			t.Fatalf("session placeholder: %+v, yields=%d", m, yielded)
		}
	}
	empty := slot.begin(t, "A", "history", true)
	want := s.clone()
	want.historyGeneration = "history"
	if !s.finishEmptyHistory(empty) || !reflect.DeepEqual(s, want) {
		t.Fatalf("empty history changed current: %+v", s)
	}
	snap := empty.snapshot.(*ocSnapshot)
	if snap.containers != 1 || snap.members != 0 {
		t.Fatalf("empty history revalidation counts: %d/%d", snap.containers, snap.members)
	}
}

func TestOpenCodeContractRevalidation(t *testing.T) {
	slot := &ocSlot{version: 1}
	r := slot.begin(t, "A", "one", false)
	if !r.valid() {
		t.Fatal("valid capture rejected")
	}
	for name, change := range map[string]func(*ingest.ContainerCapture){
		"proof":        func(c *ingest.ContainerCapture) { c.ObjectProof = []byte("B") },
		"registration": func(c *ingest.ContainerCapture) { c.RegistrationVersion++ },
		"generation":   func(c *ingest.ContainerCapture) { c.Generation = "other" },
		"lineage":      func(c *ingest.ContainerCapture) { c.Lineage = "other" },
	} {
		c := *r.capture
		change(&c)
		if r.snapshot.RevalidateContainer(t.Context(), c, r.manifest) == nil {
			t.Errorf("accepted changed %s", name)
		}
	}
	if r.snapshot.RevalidateContainer(t.Context(), *r.capture, ingest.NewDomainManifest(ingest.DomainUsage, nil)) == nil {
		t.Fatal("unrelated manifest accepted")
	}
	page := ocPage{r, 0, []ingest.FactIdentity{r.fact("a"), r.fact("b")}}
	seeded := ocNewLedger()
	if !seeded.page(r, page) {
		t.Fatal("seed rejected")
	}
	prepared, err := r.snapshot.Read(t.Context(), r.mark, ingest.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(){
		"object":       func() { slot.object = "C" },
		"registration": func() { slot.version++ },
		"round":        func() { slot.generation = "other" },
	} {
		change()
		fresh := ocNewLedger()
		trial := seeded.clone()
		if fresh.page(r, page) || trial.confirm(r, ocConfirmation{r.token, seeded.receipt()}) || trial.whole(r, prepared) ||
			!reflect.DeepEqual(trial, seeded) || !reflect.DeepEqual(fresh, ocNewLedger()) {
			t.Fatalf("%s drift allowed history or whole write", name)
		}
		if trial.publish(r, r.current("")) || !trial.stale {
			t.Fatalf("%s drift allowed current publication", name)
		}
		trial.stale = false
		if !reflect.DeepEqual(trial, seeded) {
			t.Fatalf("%s drift changed ledger", name)
		}
		slot.object, slot.version, slot.generation = "A", 1, "one"
	}
}

func TestOpenCodeContractResultIsolation(t *testing.T) {
	r := (&ocSlot{version: 1}).begin(t, "A", "one", false)
	page := ocPage{r, 0, []ingest.FactIdentity{r.fact("a"), r.fact("b")}}
	seeded := ocNewLedger()
	if !seeded.page(r, page) {
		t.Fatal("seed rejected")
	}
	current := r.current("")
	prepared, err := r.snapshot.Read(t.Context(), r.mark, ingest.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	results := map[string]any{"page": page, "confirmation": ocConfirmation{r.token, seeded.receipt()}, "current": current, "whole": prepared}
	receivers := map[string]func(*ocLedger, ocRound, any) bool{
		"page": (*ocLedger).page, "confirmation": (*ocLedger).confirm, "current": (*ocLedger).publish, "whole": (*ocLedger).whole,
	}
	for name, write := range receivers {
		for kind, result := range results {
			t.Run(name+"/"+kind, func(t *testing.T) {
				s := seeded.clone()
				if name == "page" {
					s = ocNewLedger()
				}
				want := s.clone()
				if name == kind {
					switch name {
					case "page":
						want.position, want.span, want.header = 2, r.span, r.header
						want.counts["opencode:L:YQ"], want.counts["opencode:L:Yg"] = 1, 1
					case "confirmation":
						want.completed[r.token] = true
					case "current":
						want.current = current
						want.coverage[ingest.DomainUsage] = r.manifest
					case "whole":
						want.wholeToken = r.token
					}
				}
				snap := r.snapshot.(*ocSnapshot)
				before := snap.members
				accepted := write(&s, r, result)
				if accepted != (name == kind) || !reflect.DeepEqual(s, want) {
					t.Fatalf("accepted=%v ledger=%+v want=%+v", accepted, s, want)
				}
				if name == "whole" && kind == "whole" && snap.members != before+1 {
					t.Fatal("missing member revalidation")
				}
			})
		}
	}
	prepared.VerifiedToken = "other"
	if seeded.whole(r, prepared) || seeded.wholeToken != "" {
		t.Fatal("whole write accepted mismatched token")
	}
}
