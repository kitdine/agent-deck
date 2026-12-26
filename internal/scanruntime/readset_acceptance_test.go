//go:build agentdeck_acceptance

package scanruntime

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/klauspost/compress/zstd"

	fixture "github.com/kitdine/agent-deck/internal/ingest/antigravitytest"
	"github.com/kitdine/agent-deck/internal/platform"
)

func TestAcceptanceReadset(t *testing.T) {
	// Antigravity resolves its sources against the physical home.
	home, state := physicalTempDir(t), acpStateRoot(t)
	t.Setenv("AGENTDECK_ACCEPTANCE_READSET_ROOT", home)
	t.Setenv("AGENTDECK_ACCEPTANCE_READSET_NORMALIZE", "1")
	cli := fixture.Roots(t, home)[0]
	fixture.Row(t, fixture.Summary(t, cli, false), "solo", "", "")
	log := fixture.Planner(1, 5, "") + fixture.Planner(2, 6, "")
	native := fixture.Log(t, cli, "solo", platform.AntigravityPrimaryLog, log)
	path := filepath.Join(home, ".codex", "sessions", "private-account.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	first := "{\"type\":\"session_meta\",\"payload\":{\"id\":\"private-account\",\"cwd\":\"/synthetic\"}}\n"
	if err := os.WriteFile(path, []byte(first), 0600); err != nil {
		t.Fatal(err)
	}
	key := func(path string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte("<root>"+path[len(home):]))) }
	scan := func(reason string, plain, agy int) {
		t.Helper()
		out := filepath.Join(t.TempDir(), "reads")
		t.Setenv("AGENTDECK_ACCEPTANCE_READSET_OUT", out)
		counts := scanEnd(t, traced(t, func() { acpRound(t, home, state) }))
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("private-account")) || bytes.Contains(data, []byte(home)) {
			t.Fatal("unredacted source")
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		got, want := map[string]int{}, map[string]int{}
		phases := map[string]int{}
		var calls, total int64
		for {
			var e struct {
				Domain, Source, Phase, Reason string
				Bytes                         int
				MetricBytes                   int64 `json:"metric_bytes"`
				MetricCalls                   int64 `json:"metric_calls"`
			}
			if err := dec.Decode(&e); err == io.EOF {
				break
			} else if err != nil {
				t.Fatal(err)
			}
			total += e.MetricBytes
			calls += e.MetricCalls
			phases[e.Phase] += e.Bytes
			if e.Phase == "parse" && e.Bytes > 0 {
				got[e.Domain+"/"+e.Source+"/"+e.Reason] += e.Bytes
			}
		}
		if total != counts["read_bytes"] || calls != counts["read_calls"] {
			t.Errorf("metric totals %d/%d want %d/%d", total, calls, counts["read_bytes"], counts["read_calls"])
		}
		for _, d := range []string{"usage", "session"} {
			if plain > 0 {
				want[d+"/"+key(path)+"/"+reason] = plain
			}
			if agy > 0 {
				want[d+"/"+key(native)+"/"+reason] = agy
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("parse %v want %v", got, want)
		}
		if phases["discovery"] == 0 || (reason != "" && phases["prefix_verify"] == 0) || (reason == "" && phases["prefix_verify"] != 0) {
			t.Errorf("missing proof or discovery: %v", phases)
		}
	}
	scan("new_source", len(first), len(log))
	scan("", 0, 0)
	delta := fixture.Planner(3, 7, "")
	fixture.Append(t, native, delta)
	extra := "{\"type\":\"turn_context\",\"payload\":{\"turn_id\":\"x\",\"model\":\"gpt-5\"}}\n"
	fixture.Append(t, path, extra)
	scan("append", len(extra), len(delta))
}

func TestAcceptanceReadsetRepresentations(t *testing.T) {
	home, state := physicalTempDir(t), acpStateRoot(t)
	t.Setenv("AGENTDECK_ACCEPTANCE_READSET_ROOT", home)
	t.Setenv("AGENTDECK_ACCEPTANCE_READSET_NORMALIZE", "1")
	out := filepath.Join(t.TempDir(), "events")
	t.Setenv("AGENTDECK_ACCEPTANCE_READSET_OUT", out)
	acp := fixture.ACPRoot(t, home, acpAlpha)
	fixture.Row(t, fixture.Summary(t, acp, false), "acptest", "", "")
	log := fixture.Planner(1, 5, "")
	fixture.Log(t, acp, "acptest", platform.AntigravityPrimaryLog, log)
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	raw := "{\"type\":\"session_meta\",\"payload\":{\"id\":\"archive\"}}\n"
	claude := "{\"type\":\"user\",\"sessionId\":\"c\",\"uuid\":\"s\",\"timestamp\":\"2026-12-01T10:00:00Z\",\"message\":{\"role\":\"user\",\"content\":\"synthetic\"}}\n"
	for name, data := range map[string][]byte{".codex/archived_sessions/a.jsonl.zst": encoder.EncodeAll([]byte(raw), nil), ".claude/projects/example/c.jsonl": []byte(claude)} {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	counts := scanEnd(t, traced(t, func() { acpRound(t, home, state) }))
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]map[string]int{"usage": {}, "session": {}}
	var total int64
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var e struct {
			Domain, Phase, Source string
			Bytes                 int
			MetricBytes           int64 `json:"metric_bytes"`
		}
		if err := dec.Decode(&e); err != nil {
			t.Fatal(err)
		}
		total += e.MetricBytes
		if e.Phase == "parse" && e.Bytes > 0 {
			got[e.Domain][e.Source] += e.Bytes
		}
	}
	if total != counts["read_bytes"] || total != int64(len(claude)+2*len(log)) {
		t.Fatalf("metric bytes %d vs %d", total, counts["read_bytes"])
	}
	for d, m := range got {
		for name, size := range map[string]int{".codex/archived_sessions/a.jsonl": len(raw), ".claude/projects/example/c.jsonl": len(claude)} {
			key := fmt.Sprintf("%x", sha256.Sum256([]byte("<root>/"+name)))
			if m[key] != size {
				t.Errorf("%s %s: got %d want %d", d, name, m[key], size)
			}
			delete(m, key)
		}
		if len(m) != 1 {
			t.Errorf("%s ACP sources: %v", d, m)
		}
		for _, size := range m {
			if size != len(log) {
				t.Errorf("%s ACP bytes %d want %d", d, size, len(log))
			}
		}
	}
}
