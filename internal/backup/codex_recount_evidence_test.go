package backup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitdine/agent-deck/internal/store"
)

func TestCodexRecountBackupKeepsEmptyReferences(t *testing.T) {
	live := openRecountRoot(t, filepath.Join(t.TempDir(), "live"), t.TempDir())
	const inventoryID = "fixture"
	if err := live.core.AcceptInventory(t.Context(), inventoryID, 1, nil, recountNow); err != nil {
		t.Fatal(err)
	}
	if err := live.core.FinishInventory(t.Context(), inventoryID, "complete"); err != nil {
		t.Fatal(err)
	}
	live.observe("a")
	live.scan()

	// Publish both uncovered responses in the first scan of the transcript.
	live.transcript("covered", "held-1", "held-2")
	live.scan()
	if got := scalar[string](t, live.core.DB, `SELECT (SELECT count(*) FROM codex_recount_seats WHERE counted_by='a')||' '||sum(input_tokens) FROM usage_events`); got != "1 1000" {
		t.Fatalf("fixture counted seats and input tokens = %s, want 1 1000", got)
	}
	if got := scalar[int](t, live.core.DB, `SELECT count(*) FROM codex_recount_seats WHERE counted_by='' AND held=1`); got != 2 {
		t.Fatalf("fixture has %d held responses with empty references, want 2", got)
	}

	restored := openRecountRoot(t, restoreInto(t, live.archive(t)), live.home)
	if before, after := live.ledger(), restored.ledger(); after != before {
		t.Fatalf("restored ledger:\n%s\nwant:\n%s", after, before)
	}
}

func TestCodexRecountBackupRejectsCoherentDuplicateReference(t *testing.T) {
	for _, tc := range []struct {
		name        string
		replacement string
	}{
		{name: "missing index"},
		{name: "non-unique index", replacement: `CREATE INDEX codex_recount_seats_counted_by ON codex_recount_seats(counted_by) WHERE counted_by<>''`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "live")
			live := newRecountRoot(t, root)
			execAll(t, live.core.DB, `DROP INDEX codex_recount_seats_counted_by`)
			if tc.replacement != "" {
				execAll(t, live.core.DB, tc.replacement)
			}
			// Both responses and their seats agree, but they claim the same
			// counted observation.
			execAll(t, live.core.DB,
				`UPDATE codex_recount_seats SET counted_by='a',held=0 WHERE held=1`,
				`UPDATE usage_request_facts SET facts_json=json_set(facts_json,
				 '$.codex_rollout.counted_by','a','$.codex_rollout.held',json('false'),'$.codex_rollout.warning','')
				 WHERE json_extract(facts_json,'$.codex_rollout.held')=1`,
				`PRAGMA wal_checkpoint(TRUNCATE)`,
			)
			if got := scalar[int](t, live.core.DB, `SELECT count(*) FROM codex_recount_seats s
				JOIN usage_events e ON e.event_key GLOB 'codex:response:'||s.digest||':*'
				JOIN usage_request_facts f USING(event_key)
				JOIN telemetry_observations o ON o.observation_key=s.counted_by
				JOIN telemetry_contributions c USING(observation_key)
				JOIN usage_events ce ON ce.event_key=c.event_key
				WHERE s.counted_by='a' AND o.state='otel_owned' AND s.held=0
				  AND s.input_tokens=o.input_tokens AND s.output_tokens=o.output_tokens
				  AND json_extract(f.facts_json,'$.codex_rollout.counted_by')=s.counted_by`); got != 2 {
				t.Fatalf("fixture has %d consistent references to the counted observation, want 2", got)
			}

			t.Run("create", func(t *testing.T) {
				service := Service{Core: live.core, StateRoot: root, Vault: testBackupVault(t, "source-machine")}
				archive := filepath.Join(t.TempDir(), "damaged.adb")
				if _, err := service.Create(t.Context(), archive, "passphrase", false); !errors.Is(err, ErrInvalidArchive) {
					t.Fatalf("Create with two references to one counted observation = %v, want ErrInvalidArchive", err)
				}
			})
			t.Run("restore", func(t *testing.T) {
				data, err := os.ReadFile(databasePath(t, live.core))
				if err != nil {
					t.Fatal(err)
				}
				archive := proofArchive(t, map[string][]byte{credentialsName: []byte("[]"), coreName: data}, store.CurrentSchemaVersion)
				target := filepath.Join(t.TempDir(), "target")
				if _, err = Restore(t.Context(), archive, target, "passphrase", syntheticMachineIdentity("target")); !errors.Is(err, ErrInvalidArchive) {
					t.Fatalf("Restore with two references to one counted observation = %v, want ErrInvalidArchive", err)
				}
				if _, err = os.Stat(target); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("refused restore changed the target: %v", err)
				}
			})
		})
	}
}
