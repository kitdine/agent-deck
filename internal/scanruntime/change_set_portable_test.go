package scanruntime

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/backup"
	"github.com/kitdine/agent-deck/internal/credentialvault"
	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/kitdine/agent-deck/internal/session"
	"github.com/kitdine/agent-deck/internal/sourceid"
	"github.com/kitdine/agent-deck/internal/usage"
)

func TestChangeSetPortableReplay(t *testing.T) {
	ctx := t.Context()
	home, root := t.TempDir(), t.TempDir()
	core, index := changeStores(t, root)
	path := writeServingSource(t, home, "fresh", time.Now(), 3)
	key := sourceid.PathKey(sourceid.Codex, sourceid.Transcript, path)
	rows := []ingest.SourceRow{{Key: key, Session: "fresh"}}
	request := replayRequest{replayTarget{sourceid.Codex, "fresh"}, ingest.ReasonEvidence, "portable"}
	registry := changeRegistry()
	sources, err := ingest.Discover(home)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planChanges(ctx, registry, sources, home, usage.New(core, home), index.DB, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.dispatchReplay(ctx, core, index, registry, rows, request); err != nil {
		t.Fatal(err)
	}
	usageCapture := readChangeReplay(t, core.DB, key, "fresh", ingest.DomainUsage)
	sessionCapture := readChangeReplay(t, index.DB, key, "fresh", ingest.DomainSession)
	oldEpoch, err := index.SessionIndexEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}

	machine := func(context.Context) (string, error) { return "synthetic", nil }
	vault := credentialvault.New(root, machine)
	service := backup.Service{Core: core, StateRoot: root, Vault: vault, Version: "test"}
	archive := filepath.Join(t.TempDir(), "replay.adb")
	if _, err := service.Create(ctx, archive, "fixture-passphrase", true); err != nil {
		t.Fatalf("pending members rejected: %v", err)
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if _, err = backup.Restore(ctx, archive, restored, "fixture-passphrase", machine); err != nil {
		t.Fatal(err)
	}
	core, index = changeStores(t, restored)
	epoch, err := index.SessionIndexEpoch(ctx)
	if err != nil || epoch == oldEpoch {
		t.Fatalf("restored epoch %d, source epoch %d, error %v", epoch, oldEpoch, err)
	}
	if got := readChangeReplay(t, core.DB, key, "fresh", ingest.DomainUsage); got != usageCapture {
		t.Fatalf("restored usage request %+v want %+v", got, usageCapture)
	}
	if got := readChangeReplay(t, index.DB, key, "fresh", ingest.DomainSession); got != sessionCapture {
		t.Fatalf("restored session request %+v want %+v", got, sessionCapture)
	}
	for _, domain := range []struct {
		db    *sql.DB
		kind  ingest.Domain
		table string
	}{
		{core.DB, ingest.DomainUsage, "usage_replay_pending"},
		{index.DB, ingest.DomainSession, "session_replay_pending"},
	} {
		sets, err := ingest.PendingReplaySets(ctx, domain.db, domain.kind)
		if err != nil || len(sets) != 1 || !sets[0].Contains(key) {
			t.Fatalf("restored %s members %+v %v", domain.kind, sets, err)
		}
		var objects int
		if err = domain.db.QueryRow("SELECT count(*) FROM " + domain.table + ",json_each(completed_sources) WHERE type<>'text'").Scan(&objects); err != nil || objects != 0 {
			t.Fatalf("old array contract %s: %d %v", domain.kind, objects, err)
		}
	}
	c, err := planChanges(ctx, registry, sources, home, nil, index.DB, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = session.Scan(ctx, index.DB, home); err != nil {
		t.Fatal(err)
	}
	changeTx(t, index.DB, func(tx *sql.Tx) error { return c.completeSessionReplay(ctx, tx, registry, key) })
	changeScan(t, core, home, 1, 3)
	for _, domain := range []struct {
		db   *sql.DB
		kind ingest.Domain
	}{
		{core.DB, ingest.DomainUsage}, {index.DB, ingest.DomainSession},
	} {
		if got := readChangeReplay(t, domain.db, key, "fresh", domain.kind); got.Pending() {
			t.Fatalf("restored %s replay still pending %+v", domain.kind, got)
		}
	}
}
