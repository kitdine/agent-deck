package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// A replay copies only hash-pinned, relative Codex sources into a test-owned
// home. InitialBytes selects a complete prefix of a plain source. A zero
// prefix introduces that source in the append phase.
type codexReplayFile struct {
	Path         string `json:"path"`
	SHA256       string `json:"sha256"`
	InitialBytes *int64 `json:"initial_bytes,omitempty"`
}

type codexReplayManifest struct {
	Root      string            `json:"isolated_root"`
	Timezone  string            `json:"timezone"`
	AsOf      string            `json:"as_of"`
	Candidate string            `json:"candidate"`
	Baseline  string            `json:"baseline"`
	OldCLI    *codexReplayFile  `json:"baseline_cli,omitempty"`
	Files     []codexReplayFile `json:"codex_sources"`
}

// TestCodexSessionTreeIsolatedReplay is invoked only for an authorized copy.
// It emits aggregate counts and amounts while keeping request and source
// identities inside the test. Besides convergence across its phases it aligns
// the candidate ledger, request by request, with an independent reading of
// the same sources. The unchanged scan, each rebuild and the read after the
// baseline must leave the totals and also the same ledger rows and facts,
// compared by digest.
//
// The alignment also has to come out as expected for the copy. A request the
// candidate reported withheld, one the truth leaves open, and a fork's local
// request that another source also holds each fail the replay unless
// AGENTDECK_TREE_REPLAY_EXPECT names that count. The same variable can pin
// the number of requests and of inherited requests without an original, as in
// "requests=5,reported_gap=0,open=0,fork_local_copies=0,inherited_unique=1".
//
// The replay runs until the test deadline, so a real copy needs a matching
// `go test -timeout`. AGENTDECK_TREE_REPLAY_TIMEOUT overrides that budget.
func TestCodexSessionTreeIsolatedReplay(t *testing.T) {
	path := os.Getenv("AGENTDECK_TREE_REPLAY_MANIFEST")
	if path == "" {
		t.Skip("no authorized isolated replay manifest")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("could not read isolated replay manifest")
	}
	var manifest codexReplayManifest
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&manifest); err != nil || decoder.Decode(new(any)) != io.EOF || manifest.OldCLI == nil {
		t.Fatal("invalid isolated replay manifest or absent pinned baseline CLI")
	}
	t.Logf("manifest_sha256=%x", sha256.Sum256(data))
	runCodexTreeReplay(t, manifest)
}

func replayLocalFile(root, path string) (string, error) {
	if !filepath.IsLocal(path) || filepath.Clean(path) != path {
		return "", errors.New("path must be a clean relative path")
	}
	full := filepath.Join(root, path)
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil || full != resolved {
		return "", errors.New("paths must be direct files under the isolated root")
	}
	info, err := os.Stat(full)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("expected a regular isolated file")
	}
	return full, nil
}

func codexReplayID(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func runCodexTreeReplay(t *testing.T, m codexReplayManifest) codexReplaySnapshot {
	t.Helper()
	root, err := filepath.EvalSymlinks(m.Root)
	home, _ := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(root) || root == home || root == string(filepath.Separator) || root != filepath.Clean(m.Root) ||
		!codexReplayID(m.Candidate) || !codexReplayID(m.Baseline) || len(m.Files) == 0 {
		t.Fatal("isolated root and exact candidate, baseline and source identities required")
	}
	for _, live := range []string{".codex", ".agentdeck", ".claude"} {
		rel, err := filepath.Rel(filepath.Join(home, live), root)
		if err == nil && filepath.IsLocal(rel) {
			t.Fatal("isolated replay root cannot be inside a live client or AgentDeck directory")
		}
	}
	now, err := time.Parse(time.RFC3339Nano, m.AsOf)
	if err != nil {
		t.Fatal("invalid replay pricing time")
	}
	if _, err = time.LoadLocation(m.Timezone); err != nil || m.Timezone == "" {
		t.Fatal("invalid replay timezone")
	}
	ctx, cancel := context.WithTimeout(context.Background(), codexReplayBudget(t))
	defer cancel()
	scratch := t.TempDir()
	isolatedHome, stateRoot := filepath.Join(scratch, "home"), filepath.Join(scratch, "candidate")
	staged := filepath.Join(scratch, "sources")
	destinations := map[string]bool{}
	for i, file := range m.Files {
		path, err := replayLocalFile(root, file.Path)
		if err != nil || ingest.SourceClient(root, path) != "codex" || destinations[file.Path] ||
			!(strings.HasSuffix(path, ".jsonl") || strings.HasSuffix(path, ".jsonl.zst")) {
			t.Fatalf("invalid Codex replay source at manifest position %d", i+1)
		}
		destinations[file.Path] = true
		dst := filepath.Join(staged, file.Path)
		copyCodexReplaySource(t, path, dst, file.SHA256)
	}
	stage := func(into string, initial bool) {
		t.Helper()
		for i, source := range m.Files {
			from, to := filepath.Join(staged, source.Path), filepath.Join(into, source.Path)
			f, err := os.Open(from)
			if err != nil {
				t.Fatal("could not open verified replay source")
			}
			info, err := f.Stat()
			if err != nil {
				f.Close()
				t.Fatal("could not stat verified replay source")
			}
			var cut int64
			if source.InitialBytes != nil {
				cut = *source.InitialBytes
				if cut < 0 || cut > info.Size() || cut > 0 && cut < info.Size() && !strings.HasSuffix(source.Path, ".jsonl") {
					f.Close()
					t.Fatalf("invalid initial bytes for source %d", i+1)
				}
				if cut > 0 && cut < info.Size() {
					var last [1]byte
					if _, err = f.ReadAt(last[:], cut-1); err != nil || last[0] != '\n' {
						f.Close()
						t.Fatalf("initial prefix for source %d must end at a record boundary", i+1)
					}
				}
			} else {
				cut = info.Size()
			}
			start, end := int64(0), cut
			if !initial {
				start, end = cut, info.Size()
			}
			if end > start {
				writeCodexReplayPrefix(t, to, io.NewSectionReader(f, start, end-start))
			}
			f.Close()
		}
	}
	db, err := store.Open(ctx, stateRoot)
	if err != nil {
		t.Fatal("could not prepare isolated candidate state")
	}
	defer func() {
		if db != nil {
			db.Close()
		}
	}()
	service := usage.New(db, isolatedHome)
	service.Now = func() time.Time { return now }
	service.MachineIdentity = func(context.Context) (string, error) { return "isolated-codex-tree-replay", nil }
	scan := func(name string) codexReplaySnapshot {
		t.Helper()
		if _, err := service.Scan(ctx); err != nil {
			t.Fatalf("%s did not complete", name)
		}
		return collectCodexReplay(t, ctx, service, name)
	}
	stage(isolatedHome, true)
	scan("candidate_initial")
	stage(isolatedHome, false)
	final := scan("candidate_incremental")
	ledger := codexReplayLedgerDigest(t, ctx, service)
	t.Logf("ledger_digest %s", ledger)
	// The snapshots compare totals. Two ledgers can have equal totals and
	// different rows, so every later phase is also held to the same rows.
	same := func(label string, s *usage.Service) {
		t.Helper()
		if changed := ledger.changed(codexReplayLedgerDigest(t, ctx, s)); len(changed) != 0 {
			t.Fatalf("%s changed the ledger rows without changing its totals: %s", label, strings.Join(changed, ", "))
		}
	}
	// Every later phase must reproduce this ledger, so one alignment covers
	// them all.
	alignment := alignCodexReplay(t, ctx, service, staged, isolatedHome, m.Files)
	t.Logf("truth_alignment %s", alignment)
	if !alignment.clean() {
		t.Fatal("candidate ledger does not match the independent truth")
	}
	if problems := alignment.unexpected(codexReplayExpectation(t)); len(problems) != 0 {
		t.Fatalf("truth alignment differs from what this copy is expected to give: %s", strings.Join(problems, ", "))
	}
	if again := scan("candidate_unchanged"); !reflect.DeepEqual(again, final) {
		t.Fatal("candidate unchanged scan did not converge")
	}
	same("candidate_unchanged", service)
	rebuild := func() {
		t.Helper()
		if _, warnings, err := service.Rebuild(ctx); err != nil || len(warnings) != 0 {
			t.Fatal("candidate isolated rebuild did not complete")
		}
		if got := collectCodexReplay(t, ctx, service, "candidate_rebuilt"); !reflect.DeepEqual(got, final) {
			t.Fatal("candidate rebuild did not converge")
		}
		same("candidate_rebuilt", service)
	}
	rebuild()
	if m.OldCLI != nil {
		path, err := replayLocalFile(root, m.OldCLI.Path)
		if err != nil {
			t.Fatal("invalid pinned baseline CLI path")
		}
		binary := filepath.Join(scratch, "old-agentdeck")
		copyCodexReplaySource(t, path, binary, m.OldCLI.SHA256)
		if err = os.Chmod(binary, 0700); err != nil {
			t.Fatal("could not prepare isolated baseline CLI")
		}
		old := func(at, home string, args ...string) {
			t.Helper()
			command := exec.CommandContext(ctx, binary, append([]string{"--state-dir", at, "--format", "json"}, args...)...)
			command.Env = []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
				"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"), "TMPDIR=" + scratch, "TZ=" + m.Timezone, "PATH=/usr/bin:/bin"}
			out, err := command.Output()
			var envelope struct{ Partial bool }
			if err != nil || json.Unmarshal(out, &envelope) != nil || envelope.Partial {
				t.Fatalf("baseline %s did not complete on the isolated state", strings.Join(args, " "))
			}
		}
		baselineRoot, baselineHome := filepath.Join(scratch, "baseline"), filepath.Join(scratch, "baseline-home")
		readState := func(state, home, label string) codexReplaySnapshot {
			t.Helper()
			baseline, err := store.OpenReadOnly(ctx, state)
			if err != nil {
				t.Fatalf("%s could not open isolated state read-only", label)
			}
			defer baseline.Close()
			pricing := usage.New(baseline, home)
			pricing.Now = func() time.Time { return now }
			if state == stateRoot {
				same(label, pricing)
			}
			return collectCodexReplay(t, ctx, pricing, label)
		}
		stage(baselineHome, true)
		old(baselineRoot, baselineHome, "usage", "scan")
		readState(baselineRoot, baselineHome, "baseline_initial")
		stage(baselineHome, false)
		old(baselineRoot, baselineHome, "usage", "scan")
		baselineFinal := readState(baselineRoot, baselineHome, "baseline_incremental")
		old(baselineRoot, baselineHome, "usage", "scan")
		if got := readState(baselineRoot, baselineHome, "baseline_unchanged"); !reflect.DeepEqual(got, baselineFinal) {
			t.Fatal("baseline unchanged scan did not converge")
		}
		old(baselineRoot, baselineHome, "usage", "rebuild")
		readState(baselineRoot, baselineHome, "baseline_rebuilt")
		db.Close()
		db = nil
		old(stateRoot, isolatedHome, "usage", "sessions")
		if got := readState(stateRoot, isolatedHome, "candidate_after_baseline_read"); !reflect.DeepEqual(got, final) {
			t.Fatal("baseline read modified candidate attribution")
		}
		old(stateRoot, isolatedHome, "usage", "rebuild")
		db, err = store.Open(ctx, stateRoot)
		if err != nil {
			t.Fatal("could not reopen candidate after baseline write")
		}
		service.Store = db
		rebuild()
	}
	return final
}

// codexReplayBudget leaves the test a margin to report a replay that ran out
// of time. Without a test deadline the replay is bounded on its own.
func codexReplayBudget(t *testing.T) time.Duration {
	t.Helper()
	if raw := os.Getenv("AGENTDECK_TREE_REPLAY_TIMEOUT"); raw != "" {
		budget, err := time.ParseDuration(raw)
		if err != nil || budget <= 0 {
			t.Fatal("AGENTDECK_TREE_REPLAY_TIMEOUT must be a positive duration")
		}
		return budget
	}
	if deadline, ok := t.Deadline(); ok {
		if budget := time.Until(deadline) - 30*time.Second; budget > 0 {
			return budget
		}
		t.Fatal("the test deadline leaves no time for a replay")
	}
	return 6 * time.Hour
}

// codexReplayDigest summarizes every Codex ledger row of one state. Rows
// covers each row's key, owner, turn, place, time, model and tokens. Facts
// covers the request facts stored with it, the representations among them.
type codexReplayDigest struct {
	Count       int
	Rows, Facts string
}

func (d codexReplayDigest) String() string {
	return fmt.Sprintf("rows=%d row_digest=%.12s facts_digest=%.12s", d.Count, d.Rows, d.Facts)
}

// changed names what differs between the reference ledger and another one.
func (d codexReplayDigest) changed(got codexReplayDigest) []string {
	var out []string
	if got.Count != d.Count {
		out = append(out, fmt.Sprintf("rows %d want %d", got.Count, d.Count))
	}
	if got.Rows != d.Rows {
		out = append(out, "row keys, places or tokens")
	}
	if got.Facts != d.Facts {
		out = append(out, "request facts")
	}
	return out
}

func codexReplayLedgerDigest(t *testing.T, ctx context.Context, service *usage.Service) codexReplayDigest {
	t.Helper()
	rows, err := service.Store.DB.QueryContext(ctx, `SELECT e.event_key,e.session_id,e.event_id,e.source_path,e.source_offset,
e.event_at,e.model,e.input_tokens,e.cached_input_tokens,e.output_tokens,COALESCE(p.facts_json,'')
FROM usage_events e LEFT JOIN usage_request_facts p ON p.event_key=e.event_key WHERE e.client='codex' ORDER BY e.event_key`)
	if err != nil {
		t.Fatal("could not read the isolated ledger for its digest")
	}
	defer rows.Close()
	row, facts := sha256.New(), sha256.New()
	var d codexReplayDigest
	for rows.Next() {
		var key, session, turn, path, at, model, raw string
		var offset, in, cached, out int64
		if err := rows.Scan(&key, &session, &turn, &path, &offset, &at, &model, &in, &cached, &out, &raw); err != nil {
			t.Fatal("could not read an isolated ledger row for its digest")
		}
		fmt.Fprintf(row, "%q %q %q %q %d %q %q %d %d %d\n", key, session, turn, path, offset, at, model, in, cached, out)
		fmt.Fprintf(facts, "%q %q\n", key, raw)
		d.Count++
	}
	if err := rows.Err(); err != nil {
		t.Fatal("could not finish reading the isolated ledger for its digest")
	}
	d.Rows, d.Facts = fmt.Sprintf("%x", row.Sum(nil)), fmt.Sprintf("%x", facts.Sum(nil))
	return d
}

// codexReplayExpectation reads the counts AGENTDECK_TREE_REPLAY_EXPECT pins.
func codexReplayExpectation(t *testing.T) map[string]int {
	t.Helper()
	expect, err := parseCodexReplayExpectation(os.Getenv("AGENTDECK_TREE_REPLAY_EXPECT"))
	if err != nil {
		t.Fatal(err)
	}
	return expect
}

func parseCodexReplayExpectation(raw string) (map[string]int, error) {
	expect := map[string]int{}
	for _, field := range strings.Split(raw, ",") {
		if field = strings.TrimSpace(field); field == "" {
			continue
		}
		name, value, found := strings.Cut(field, "=")
		count, err := strconv.Atoi(value)
		known := name == "requests" || name == "reported_gap" || name == "open" || name == "fork_local_copies" || name == "inherited_unique"
		if _, twice := expect[name]; !found || err != nil || count < 0 || !known || twice {
			return nil, fmt.Errorf("AGENTDECK_TREE_REPLAY_EXPECT has an invalid field %q", field)
		}
		expect[name] = count
	}
	return expect, nil
}

// unexpected names every count that differs from the expectation. A count
// that excuses or questions a request must be zero unless it is expected.
func (a codexTruthAlignment) unexpected(expect map[string]int) []string {
	var problems []string
	check := func(name string, got int, required bool) {
		want, pinned := expect[name]
		if (pinned || required) && got != want {
			problems = append(problems, fmt.Sprintf("%s=%d want %d", name, got, want))
		}
	}
	check("requests", a.Truth, false)
	check("reported_gap", a.Reported, true)
	check("open", a.Open, true)
	check("fork_local_copies", a.ForkLocalCopies, true)
	check("inherited_unique", a.InheritedUnique, false)
	return problems
}

// alignCodexReplay compares the candidate ledger with the independent truth
// of the staged sources. A plain rollout stands for its compressed twin.
func alignCodexReplay(t *testing.T, ctx context.Context, service *usage.Service, staged, home string, files []codexReplayFile) codexTruthAlignment {
	t.Helper()
	plain := map[string]bool{}
	for _, file := range files {
		if !strings.HasSuffix(file.Path, ".zst") {
			plain[file.Path] = true
		}
	}
	truth := newCodexTruth()
	for i, file := range files {
		if logical, compressed := strings.CutSuffix(file.Path, ".zst"); compressed && plain[logical] {
			continue
		}
		data, err := os.ReadFile(filepath.Join(staged, file.Path))
		if err != nil {
			t.Fatalf("could not read verified replay source %d", i+1)
		}
		logical, decoded, err := decodeCodexTruthSource(file.Path, data)
		if err != nil {
			t.Fatalf("could not decode verified replay source %d", i+1)
		}
		truth.add(logical, decoded)
	}
	truth.settle()
	logical := func(path string) string {
		rel, err := filepath.Rel(home, path)
		if err != nil || !filepath.IsLocal(rel) {
			t.Fatal("ledger names a source outside the isolated home")
		}
		return strings.TrimSuffix(rel, ".zst")
	}
	rows, err := service.Store.DB.QueryContext(ctx, `SELECT e.source_path,e.source_offset,e.input_tokens,
e.cached_input_tokens,e.output_tokens,COALESCE(json_extract(p.facts_json,'$.codex_rollout.measured'),1)
FROM usage_events e LEFT JOIN usage_request_facts p ON p.event_key=e.event_key WHERE e.client='codex'`)
	if err != nil {
		t.Fatal("could not read isolated replay ledger for alignment")
	}
	defer rows.Close()
	ledger := map[codexTruthKey]codexLedgerRequest{}
	unmeasured := 0
	for rows.Next() {
		var path string
		var offset, in, cached, out int64
		var measured bool
		if err := rows.Scan(&path, &offset, &in, &cached, &out, &measured); err != nil {
			t.Fatal("could not read an isolated ledger row for alignment")
		}
		if !measured {
			unmeasured++
			continue
		}
		key := codexTruthKey{logical(path), offset}
		if _, twice := ledger[key]; twice {
			t.Fatal("two ledger requests share one source record")
		}
		ledger[key] = codexLedgerRequest{in, cached, out}
	}
	if err = rows.Err(); err != nil {
		t.Fatal("could not finish reading the isolated ledger")
	}
	rows.Close()
	gapRows, err := service.Store.DB.QueryContext(ctx, `SELECT path,
json_extract(substr(turn_id,21),'$.rollout.opening_gap.first_offset'),
json_extract(substr(turn_id,21),'$.rollout.opening_gap.last_offset'),
json_extract(substr(turn_id,21),'$.rollout.opening_gap.records')
FROM usage_source_files WHERE turn_id GLOB 'codex-signal-cursor:*'
AND COALESCE(json_extract(substr(turn_id,21),'$.rollout.opening_gap.records'),0)>0`)
	if err != nil {
		t.Fatal("could not read isolated replay source gaps")
	}
	defer gapRows.Close()
	gaps := map[string]codexLedgerGap{}
	for gapRows.Next() {
		var path string
		var gap codexLedgerGap
		if err := gapRows.Scan(&path, &gap.First, &gap.Last, &gap.Records); err != nil {
			t.Fatal("could not read an isolated replay source gap")
		}
		gaps[logical(path)] = gap
	}
	if err = gapRows.Err(); err != nil {
		t.Fatal("could not finish reading isolated replay source gaps")
	}
	alignment := alignCodexTruth(truth, ledger, gaps)
	alignment.Excluded["unmeasured_ledger_occurrences"] = unmeasured
	return alignment
}

func copyCodexReplaySource(t *testing.T, from, to, fingerprint string) {
	t.Helper()
	f, err := os.Open(from)
	if err != nil {
		t.Fatal("could not open an authorized replay file")
	}
	defer f.Close()
	h := sha256.New()
	writeCodexReplayPrefix(t, to, io.TeeReader(f, h))
	if hex.EncodeToString(h.Sum(nil)) != fingerprint {
		t.Fatal("isolated replay file does not match its manifest hash")
	}
}

func writeCodexReplayPrefix(t *testing.T, path string, input io.Reader) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal("could not prepare isolated replay directory")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal("could not open isolated replay destination")
	}
	_, err = io.Copy(f, input)
	if err = errors.Join(err, f.Close()); err != nil {
		t.Fatal("could not write isolated replay file")
	}
}

type codexReplayBucket struct {
	Responses, Measured, Gaps, Unpriced int
	Input, Cached, Output               int64
	KnownAPI                            map[string]string
}

type codexReplaySnapshot struct {
	Buckets        map[string]codexReplayBucket
	Owners         map[string][2]string
	SourceCoverage map[string]int64
}

func collectCodexReplay(t *testing.T, ctx context.Context, service *usage.Service, label string) codexReplaySnapshot {
	t.Helper()
	p, err := service.PriceInvocations(ctx, usage.InvocationPricingFilter{Client: "codex"})
	if err != nil {
		t.Fatalf("%s could not evaluate pricing", label)
	}
	prices := make(map[string]usage.PricingAmount, len(p.Invocations))
	for _, call := range p.Invocations {
		prices[call.EventKey] = call.APIEquivalent
	}
	rows, err := service.Store.DB.QueryContext(ctx, `SELECT e.event_key,e.session_id,e.event_id,e.input_tokens,
e.cached_input_tokens,e.output_tokens,COALESCE(p.facts_json,'{}')
FROM usage_events e LEFT JOIN usage_request_facts p ON p.event_key=e.event_key WHERE e.client='codex'`)
	if err != nil {
		t.Fatal("could not read isolated replay ledger")
	}
	defer rows.Close()
	report := codexReplaySnapshot{Buckets: map[string]codexReplayBucket{}, Owners: map[string][2]string{}, SourceCoverage: map[string]int64{}}
	sums := map[[2]string]*big.Rat{}
	for rows.Next() {
		var key, owner, turn, raw string
		var in, cached, out int64
		if err := rows.Scan(&key, &owner, &turn, &in, &cached, &out, &raw); err != nil {
			t.Fatal("could not read an isolated ledger row")
		}
		var f struct {
			Rollout *struct {
				Scope, Warning  string
				Measured        bool
				Representations []struct{ Kind, Thread, Pair, Role string }
			} `json:"codex_rollout"`
		}
		if err := json.Unmarshal([]byte(raw), &f); err != nil {
			t.Fatal("invalid request facts in isolated replay")
		}
		category, gap := "legacy_only", false
		if a := f.Rollout; a != nil {
			category, gap = a.Scope, a.Warning != ""
			if a.Scope == "execution" {
				category = "native_only"
				for _, r := range a.Representations {
					switch {
					case r.Kind == "guardian":
						category = "guardian_matched"
					case category != "guardian_matched" && r.Thread == owner && r.Pair != "":
						category = r.Pair
					case category == "native_only" && r.Thread == owner && r.Role == "guardian":
						category = "guardian_execution_only"
					}
				}
			}
		}
		b := report.Buckets[category]
		b.Responses++
		if gap {
			b.Gaps++
		}
		if price, ok := prices[key]; ok {
			delete(prices, key)
			b.Measured++
			b.Input, b.Cached, b.Output = b.Input+in, b.Cached+cached, b.Output+out
			if price.Amount == nil {
				b.Unpriced++
			}
			known := price.KnownAmount
			if known == nil {
				known = price.Amount
			}
			if known != nil {
				amount, ok := new(big.Rat).SetString(*known)
				if !ok {
					t.Fatal("invalid aggregate replay pricing amount")
				}
				id := [2]string{category, price.Currency}
				if sums[id] == nil {
					sums[id] = new(big.Rat)
				}
				sums[id].Add(sums[id], amount)
			}
		}
		report.Buckets[category], report.Owners[key] = b, [2]string{owner, turn}
	}
	if err = rows.Err(); err != nil || len(prices) != 0 {
		t.Fatal("isolated pricing and occurrence records did not agree")
	}
	rows.Close()
	for id, total := range sums {
		b := report.Buckets[id[0]]
		if b.KnownAPI == nil {
			b.KnownAPI = map[string]string{}
		}
		b.KnownAPI[id[1]] = total.FloatString(12)
		report.Buckets[id[0]] = b
	}
	var inheritedLegacy, inheritedExact, noTurn, ambiguous, opening int64
	var gapRecords, gapInput, gapCached, gapOutput, gapCacheWrite int64
	if err := service.Store.DB.QueryRowContext(ctx, `SELECT
COALESCE(SUM(json_extract(substr(turn_id,21),'$.rollout.counts.InheritedLegacy')),0),
COALESCE(SUM(json_extract(substr(turn_id,21),'$.rollout.counts.InheritedExact')),0),
COALESCE(SUM(json_extract(substr(turn_id,21),'$.rollout.counts.LegacyWithoutTurn')),0),
COALESCE(SUM(json_extract(substr(turn_id,21),'$.rollout.counts.AmbiguousCompaction')),0),
COALESCE(SUM(COALESCE(json_extract(substr(turn_id,21),'$.rollout.opening'),0)=1
   OR COALESCE(json_extract(substr(turn_id,21),'$.rollout.opening_gap.records'),0)>0),0),
COALESCE(SUM(json_extract(substr(turn_id,21),'$.rollout.opening_gap.records')),0),
COALESCE(SUM(json_extract(substr(turn_id,21),'$.rollout.opening_gap.input')),0),
COALESCE(SUM(json_extract(substr(turn_id,21),'$.rollout.opening_gap.cached')),0),
COALESCE(SUM(json_extract(substr(turn_id,21),'$.rollout.opening_gap.output')),0),
COALESCE(SUM(json_extract(substr(turn_id,21),'$.rollout.opening_gap.cache_write')),0)
FROM usage_source_files WHERE turn_id GLOB 'codex-signal-cursor:*'`).Scan(
		&inheritedLegacy, &inheritedExact, &noTurn, &ambiguous, &opening,
		&gapRecords, &gapInput, &gapCached, &gapOutput, &gapCacheWrite); err != nil {
		t.Fatal("could not read isolated replay source coverage")
	}
	report.SourceCoverage = map[string]int64{"inherited_legacy_records": inheritedLegacy, "inherited_exact_records": inheritedExact,
		"legacy_no_turn_records": noTurn, "ambiguous_compactions": ambiguous, "unresolved_opening_sources": opening,
		"unresolved_opening_legacy_records": gapRecords, "unresolved_opening_input_tokens": gapInput,
		"unresolved_opening_cached_input_tokens": gapCached, "unresolved_opening_output_tokens": gapOutput,
		"unresolved_opening_cache_write_tokens": gapCacheWrite}
	public, err := json.Marshal(struct {
		Buckets        map[string]codexReplayBucket `json:"buckets"`
		SourceCoverage map[string]int64             `json:"source_coverage"`
	}{report.Buckets, report.SourceCoverage})
	if err != nil {
		t.Fatal("could not encode replay totals")
	}
	t.Logf("%s %s", label, public)
	return report
}

func TestCodexRolloutAttributionReplayManifest(t *testing.T) {
	root := t.TempDir()
	name := filepath.Join(".codex", "sessions", "fixture.jsonl")
	path := filepath.Join(root, name)
	first := []byte(`{"type":"session_meta","payload":{"id":"fixture"}}
{"type":"turn_context","payload":{"turn_id":"t1","model":"gpt-5.4"}}
{"timestamp":"2026-11-12T03:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":110,"output_tokens":10}}}}
`)
	next := `{"timestamp":"2026-11-12T03:00:01Z","type":"token_usage_record","payload":{"thread_id":"fixture","turn_id":"t1","response_id":"fixture-response","model":"gpt-5.4","usage":{"input_tokens":220,"cached_input_tokens":20,"output_tokens":30}}}
`
	writeCodexReplayPrefix(t, path, io.MultiReader(bytes.NewReader(first), strings.NewReader(next)))
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	cut := int64(len(first))
	sha := fmt.Sprintf("%x", sha256.Sum256(append(first, next...)))
	spawnName := filepath.Join(".codex", "sessions", "spawn.jsonl")
	spawn := `{"type":"session_meta","timestamp":"2026-11-12T03:00:00Z","payload":{"id":"spawn","session_id":"fixture","source":{"subagent":{"thread_spawn":{"parent_thread_id":"fixture"}}}}}
{"type":"event_msg","timestamp":"2026-11-12T03:00:00Z","payload":{"type":"task_started","turn_id":"scope"}}
{"type":"turn_context","timestamp":"2026-11-12T03:00:00Z","payload":{"turn_id":"scope","model":"gpt-5.4"}}
{"type":"event_msg","timestamp":"2026-11-12T03:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"cached_input_tokens":10,"output_tokens":5}}}}
`
	writeCodexReplayPrefix(t, filepath.Join(root, spawnName), strings.NewReader(spawn))
	spawnSHA := fmt.Sprintf("%x", sha256.Sum256([]byte(spawn)))
	m := codexReplayManifest{Root: root, Timezone: "UTC", AsOf: "2026-12-08T00:00:00Z",
		Candidate: strings.Repeat("1", 64), Baseline: strings.Repeat("2", 40),
		Files: []codexReplayFile{{Path: name, SHA256: sha, InitialBytes: &cut}, {Path: spawnName, SHA256: spawnSHA}}}
	// The spawn's startup has no start time, so its request is withheld and
	// reported. The replay accepts that only because it is expected here.
	t.Setenv("AGENTDECK_TREE_REPLAY_EXPECT", "requests=3,reported_gap=1")
	result := runCodexTreeReplay(t, m)
	if result.Buckets["legacy_only"].Input != 110 || result.Buckets["native_only"].Input != 220 ||
		result.Buckets["native_only"].Cached != 20 || result.Buckets["native_only"].Output != 30 || len(result.Owners) != 2 {
		t.Fatalf("unexpected isolated totals: %+v", result.Buckets)
	}
	cover := result.SourceCoverage
	if cover["inherited_legacy_records"] != 0 || cover["unresolved_opening_sources"] != 1 ||
		cover["unresolved_opening_legacy_records"] != 1 || cover["unresolved_opening_input_tokens"] != 100 ||
		cover["unresolved_opening_cached_input_tokens"] != 10 || cover["unresolved_opening_output_tokens"] != 5 {
		t.Fatalf("unexpected isolated opening coverage: %+v", cover)
	}
	if _, err = replayLocalFile(root, "../fixture.jsonl"); err == nil {
		t.Fatal("manifest accepted an outside path")
	}
}

// Totals cannot tell two ledgers apart when a request moved to another record
// or its facts changed. The digest every later replay phase is held to can.
func TestCodexRolloutAttributionReplayDigestSeesWhatTotalsMiss(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "fixture.jsonl")
	writeCodexReplayPrefix(t, path, strings.NewReader(`{"timestamp":"2026-11-12T03:00:00Z","type":"session_meta","payload":{"id":"fixture"}}
{"timestamp":"2026-11-12T03:00:00Z","type":"turn_context","payload":{"turn_id":"t1","model":"gpt-5.4"}}
{"timestamp":"2026-11-12T03:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"cached_input_tokens":10,"output_tokens":5},"total_token_usage":{"input_tokens":100,"cached_input_tokens":10,"output_tokens":5}}}}
{"timestamp":"2026-11-12T03:00:01Z","type":"token_usage_record","payload":{"thread_id":"fixture","turn_id":"t1","response_id":"fixture-response","model":"gpt-5.4","usage":{"input_tokens":220,"cached_input_tokens":20,"output_tokens":30}}}
`))
	db, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := usage.New(db, home)
	service.Now = func() time.Time { return time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC) }
	service.MachineIdentity = func(context.Context) (string, error) { return "isolated-codex-tree-replay", nil }
	if _, err := service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	reference, totals := codexReplayLedgerDigest(t, ctx, service), collectCodexReplay(t, ctx, service, "reference")
	if reference.Count != 2 || len(reference.changed(codexReplayLedgerDigest(t, ctx, service))) != 0 {
		t.Fatalf("reference digest: %s", reference)
	}
	for _, tc := range []struct {
		name, change, undo string
		want               []string
		sameTotals         bool
	}{
		{"a request moved to another record",
			`UPDATE usage_events SET source_offset=source_offset+1 WHERE event_key NOT GLOB 'codex:response:*'`,
			`UPDATE usage_events SET source_offset=source_offset-1 WHERE event_key NOT GLOB 'codex:response:*'`,
			[]string{"row keys, places or tokens"}, true},
		{"the representation behind a request moved",
			`UPDATE usage_request_facts SET facts_json=json_set(facts_json,'$.codex_rollout.representations[0].Offset',1) WHERE event_key GLOB 'codex:response:*'`,
			"",
			[]string{"request facts"}, true},
	} {
		var facts string
		if err := db.DB.QueryRowContext(ctx, `SELECT facts_json FROM usage_request_facts WHERE event_key GLOB 'codex:response:*'`).Scan(&facts); err != nil {
			t.Fatal(err)
		}
		if _, err := db.DB.ExecContext(ctx, tc.change); err != nil {
			t.Fatal(err)
		}
		if got := reference.changed(codexReplayLedgerDigest(t, ctx, service)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: digest reports %v, want %v", tc.name, got, tc.want)
		}
		if got := collectCodexReplay(t, ctx, service, tc.name); reflect.DeepEqual(got, totals) != tc.sameTotals {
			t.Errorf("%s: the totals were expected to stay the same", tc.name)
		}
		if _, err := db.DB.ExecContext(ctx, tc.undo+`; UPDATE usage_request_facts SET facts_json=? WHERE event_key GLOB 'codex:response:*'`, facts); err != nil {
			t.Fatal(err)
		}
		if got := reference.changed(codexReplayLedgerDigest(t, ctx, service)); len(got) != 0 {
			t.Fatalf("%s: undo left %v", tc.name, got)
		}
	}
	if _, err := db.DB.ExecContext(ctx, `DELETE FROM usage_events WHERE event_key NOT GLOB 'codex:response:*'`); err != nil {
		t.Fatal(err)
	}
	if got := reference.changed(codexReplayLedgerDigest(t, ctx, service)); len(got) != 3 {
		t.Fatalf("a missing row: digest reports %v", got)
	}
}
