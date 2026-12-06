package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/store"
)

func TestUsageReportReadsCurrentCoreWhileWriterLockIsHeld(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	database, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(ctx, root, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()

	report, err := openUsageReportStore(ctx, &commandOptions{stateDir: root, format: "json"}, false)
	if err != nil {
		t.Fatalf("default report blocked by state lock: %v", err)
	}
	defer report.Close()
	version, err := report.SchemaVersion(ctx)
	if err != nil || version != store.CurrentSchemaVersion {
		t.Fatalf("read current schema version = %d, %v", version, err)
	}
}

func TestUsageReportOnlyDefaultInitializesMissingCore(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "state")
	opts := &commandOptions{stateDir: root, format: "json"}
	if database, err := openUsageReportStore(ctx, opts, true); database != nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stored-only open on missing core = %v, %v", database, err)
	}
	if _, err := os.Stat(filepath.Join(root, "agentdeck.sqlite3")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stored-only report created state: %v", err)
	}
	database, err := openUsageReportStore(ctx, opts, false)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	version, err := database.SchemaVersion(ctx)
	if err != nil || version != store.CurrentSchemaVersion {
		t.Fatalf("initialized schema = %d, %v", version, err)
	}
}
