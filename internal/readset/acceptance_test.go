//go:build agentdeck_acceptance

package readset

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestAcceptanceReadsetUnset(t *testing.T) {
	t.Setenv(output, "")
	r := strings.NewReader("secret")
	if Reader(r, "session", "key", "parse", "test") != r || At(r, "usage", "key", "anchor") != r || Shared(r, "key", 0, true, nil) != r || Body(t.Context(), r, "key", 0, false, true, "") != r {
		t.Fatal("unset output must bypass recording")
	}
}

func TestAcceptanceReadsetSplit(t *testing.T) {
	out := filepath.Join(t.TempDir(), "reads")
	t.Setenv(output, out)
	ctx := With(t.Context(), "session", "file", Why(true, false, false, false, 3))
	r := Body(ctx, strings.NewReader("oldnew"), "file", 3, true, false, "")
	if n, err := r.Read(make([]byte, 10)); n != 6 || err != nil {
		t.Fatal(n, err)
	}
	ResolvePrefix(r, true)
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	var a, b event
	if dec.Decode(&a) != nil || dec.Decode(&b) != nil || a.Phase != "prefix_verify" || a.Bytes != 3 || b.Phase != "parse" || b.Reason != "append" || b.Bytes != 3 || a.Calls+b.Calls != 1 {
		t.Fatalf("split: %+v %+v", a, b)
	}
}
func TestAcceptanceReadsetConcurrent(t *testing.T) {
	out := filepath.Join(t.TempDir(), "reads")
	t.Setenv(output, out)
	t.Setenv("AGENTDECK_ACCEPTANCE_READSET_NORMALIZE", "1")
	t.Setenv("AGENTDECK_ACCEPTANCE_READSET_ROOT", "/private/one")
	first := source("/private/one/path")
	t.Setenv("AGENTDECK_ACCEPTANCE_READSET_ROOT", "/private/two")
	if first != source("/private/two/path") {
		t.Fatal("root-dependent key")
	}
	t.Setenv("AGENTDECK_ACCEPTANCE_READSET_NORMALIZE", "0")
	if first == source("/private/two/path") {
		t.Fatal("normalization switch ignored")
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := io.Copy(io.Discard, Journal(strings.NewReader("data"), "/segments/seg-0000000000000001.jsonl"))
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe mode")
	}
	dec := json.NewDecoder(f)
	var total int64
	for dec.More() {
		var e event
		if err := dec.Decode(&e); err != nil {
			t.Fatal(err)
		}
		if e.Reason != "journal_drain" || e.MetricBytes != 0 {
			t.Fatal(e)
		}
		total += e.Bytes
	}
	if total != 64 {
		t.Fatal(total)
	}
}
