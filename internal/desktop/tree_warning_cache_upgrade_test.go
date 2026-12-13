package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/store"
	"github.com/kitdine/agent-deck/internal/usage"
)

// The desktop caches written before tree warnings reached the usage overview
// carry these stamps. Their payloads lack session_tree_response_conflict.
const (
	treeWarninglessDerivedAlgorithm = 3
	treeWarninglessServingContent   = 2
)

const treeConflictWarning = "session_tree_response_conflict"

// withoutTreeConflict removes the conflict warning from every string list of
// a JSON value, which is how the earlier producer wrote the same inputs.
func withoutTreeConflict(t *testing.T, raw []byte) []byte {
	t.Helper()
	// Numbers stay exact: generation identities exceed float precision.
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		t.Fatal(err)
	}
	var strip func(any) any
	strip = func(v any) any {
		switch typed := v.(type) {
		case map[string]any:
			for key, item := range typed {
				typed[key] = strip(item)
			}
		case []any:
			kept := make([]any, 0, len(typed))
			for _, item := range typed {
				if item != treeConflictWarning {
					kept = append(kept, strip(item))
				}
			}
			return kept
		}
		return v
	}
	stripped, err := json.Marshal(strip(value))
	if err != nil {
		t.Fatal(err)
	}
	return stripped
}

// treeWarninglessDerived rewrites the published v1 cache as the earlier
// producer wrote it: the same header but for the stamp, and no conflict.
func treeWarninglessDerived(t *testing.T, path string, algorithm int) {
	t.Helper()
	document, err := readDerivedSnapshotCache(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(document.Payload)
	if err != nil {
		t.Fatal(err)
	}
	var payload derivedSnapshotCachePayload
	if err = json.Unmarshal(withoutTreeConflict(t, raw), &payload); err != nil {
		t.Fatal(err)
	}
	document.Header.AlgorithmVersion = algorithm
	contents, err := encodeDerivedSnapshotCache(document.Header, payload)
	if err != nil {
		t.Fatal(err)
	}
	if err = writeDerivedSnapshotCache(path, contents); err != nil {
		t.Fatal(err)
	}
}

// treeWarninglessServing does the same for the v2 serving document.
func treeWarninglessServing(t *testing.T, path string, content int) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document servingDocument
	if err = json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	document.Body = withoutTreeConflict(t, document.Body)
	sum := sha256.Sum256(document.Body)
	document.Checksum, document.ContentVersion = hex.EncodeToString(sum[:]), content
	document.InputChecksum = document.inputsChecksum()
	if raw, err = json.Marshal(document); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Desktop caches written before the usage overview carried tree warnings are
// not served as current, whether one or both remain. Read-only readers fall
// back without writing, and the next publication restores the warning and
// is then reused.
func TestDesktopCachesWithoutTreeWarningsAreRebuilt(t *testing.T) {
	if derivedSnapshotCacheAlgorithmVersion <= treeWarninglessDerivedAlgorithm || servingContentVersion <= treeWarninglessServingContent {
		t.Errorf("the cache stamps must move past the warningless producer: derived %d, serving %d",
			derivedSnapshotCacheAlgorithmVersion, servingContentVersion)
	}
	for _, tc := range []struct {
		name             string
		derived, serving bool
	}{
		{"both caches", true, true},
		{"derived cache only", true, false},
		{"serving document only", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			root := fixtureStateRoot(t)
			seedSelections(t, root)
			seedUsage(t, root, []usageSeed{{client: "codex", session: "independent", at: "2026-08-13T08:00:00Z", model: "gpt-5", input: 80}})
			seedSessions(t, root, []sessionSeed{{client: "codex", id: "independent", first: "2026-08-13T08:00:00Z", last: "2026-08-13T08:00:00Z"}})
			core, err := store.Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			// Publish the unmeasured occurrence through the actual scanner.
			dir := filepath.Join(filepath.Dir(root), ".codex", "sessions")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			const id = "8199b283-4635-4e6a-acb0-be35e3af2602"
			const at = "2026-08-13T09:00:00Z"
			lines := []string{
				`{"timestamp":"` + at + `","type":"session_meta","payload":{"id":"` + id + `","session_id":"` + id + `"}}`,
				`{"timestamp":"` + at + `","type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5"}}`,
			}
			for _, input := range []string{"100", "200"} {
				lines = append(lines, `{"timestamp":"`+at+`","type":"token_usage_record","payload":{"thread_id":"`+id+`","session_id":"`+id+`","turn_id":"turn","root_turn_id":"turn","response_id":"same","model":"gpt-5","usage":{"input_tokens":`+input+`,"output_tokens":10}}}`)
			}
			if err := os.WriteFile(filepath.Join(dir, "conflict.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			_, err = usage.New(core, filepath.Dir(root)).Scan(ctx)
			if closeErr := core.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				t.Fatal(err)
			}
			s := Service{StateRoot: root, Home: filepath.Dir(root), Workdir: filepath.Dir(root), Now: func() time.Time { return fixtureNow }, Location: time.UTC,
				RegistrationProbe: func(context.Context, bool) doctor.RegistrationDetails {
					return doctor.RegistrationDetails{Applicable: false, ApplicabilityReason: "canonical_host_absent"}
				}}
			request := Request{WireVersion: WireVersion, RecentLimit: 5}
			derivedPath, servingPath := s.derivedSnapshotCachePath(), filepath.Join(root, servingFilename)
			usageOf := func(label string, u UsageSnapshot, warned bool) {
				t.Helper()
				if slices.Contains(u.Warnings, treeConflictWarning) != warned || u.Counts["events"] != 1 || u.Tokens["input_tokens"] != 80 {
					t.Errorf("%s: warnings=%v events=%d input=%d, want conflict=%t over one 80-token call",
						label, u.Warnings, u.Counts["events"], u.Tokens["input_tokens"], warned)
				}
			}
			build := func(label string, hit, warned bool) Result {
				t.Helper()
				r, err := s.Build(ctx, request)
				if err != nil || !r.Snapshot.Usage.Available {
					t.Fatalf("%s: available=%t err=%v", label, r.Snapshot.Usage.Available, err)
				}
				if r.DerivedCacheHit != hit {
					t.Errorf("%s: derived cache hit=%t, want %t", label, r.DerivedCacheHit, hit)
				}
				usageOf(label, r.Snapshot.Usage, warned)
				return r
			}
			plant := func(derived, serving int) {
				t.Helper()
				if err := s.PublishDerivedSnapshotCache(ctx, WireVersion); err != nil {
					t.Fatal(err)
				}
				if _, err := s.PublishServingSnapshot(ctx, request, false); err != nil {
					t.Fatal(err)
				}
				treeWarninglessDerived(t, derivedPath, derived)
				treeWarninglessServing(t, servingPath, serving)
				if !tc.derived {
					if err := os.Remove(derivedPath); err != nil {
						t.Fatal(err)
					}
				}
				if !tc.serving {
					if err := os.Remove(servingPath); err != nil {
						t.Fatal(err)
					}
				}
			}

			// Control: with the current stamps the same warningless content
			// would be served, so only the stamp separates the old caches.
			plant(derivedSnapshotCacheAlgorithmVersion, servingContentVersion)
			if tc.derived {
				build("control v1", true, false)
			}
			if tc.serving {
				stored, err := s.ReadServingSnapshot(ctx)
				if err != nil {
					t.Fatalf("control v2: %v", err)
				}
				usageOf("control v2", stored.Payload.Data.Usage, false)
			}

			plant(treeWarninglessDerivedAlgorithm, treeWarninglessServingContent)
			files := func() (string, string) {
				d, _ := os.ReadFile(derivedPath)
				v, _ := os.ReadFile(servingPath)
				return string(d), string(v)
			}
			oldDerived, oldServing := files()
			build("v1 over the earlier cache", false, true)
			if _, err := s.ReadServingSnapshot(ctx); !errors.Is(err, ErrServingInvalid) && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("earlier v2 document read as current: %v", err)
			}
			served, err := s.ReadOrBootstrapServingSnapshot(ctx, request)
			if err != nil {
				t.Fatal(err)
			}
			usageOf("v2 bootstrap over the earlier document", served.Payload.Data.Usage, true)
			if d, v := files(); d != oldDerived || v != oldServing {
				t.Error("a read-only desktop read rewrote a cache")
			}

			if err := s.PublishDerivedSnapshotCache(ctx, WireVersion); err != nil {
				t.Fatal(err)
			}
			first := build("v1 after publication", true, true)
			again := build("v1 repeated", true, true)
			if valueOrNil(first.Snapshot.Usage.KnownCatalogBaseCost) != valueOrNil(again.Snapshot.Usage.KnownCatalogBaseCost) ||
				valueOrNil(first.Snapshot.Usage.KnownProviderCost) != valueOrNil(again.Snapshot.Usage.KnownProviderCost) {
				t.Error("repeated v1 cache reads disagree on amounts")
			}
			published, err := s.PublishServingSnapshot(ctx, request, false)
			if err != nil {
				t.Fatal(err)
			}
			usageOf("v2 publication", published.Payload.Data.Usage, true)
			for _, label := range []string{"v2 stored", "v2 stored repeated"} {
				stored, err := s.ReadServingSnapshot(ctx)
				if err != nil || stored.Header.PublicationID != published.Header.PublicationID || stored.Header.Freshness != "current" {
					t.Fatalf("%s: %v", label, err)
				}
				usageOf(label, stored.Payload.Data.Usage, true)
				if valueOrNil(stored.Payload.Data.Usage.KnownCatalogBaseCost) != valueOrNil(first.Snapshot.Usage.KnownCatalogBaseCost) {
					t.Errorf("%s amount differs from v1", label)
				}
			}
		})
	}
}

func valueOrNil(v *string) string {
	if v == nil {
		return "<nil>"
	}
	return *v
}
