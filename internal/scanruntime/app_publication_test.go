package scanruntime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kitdine/agent-deck/internal/desktop"
	"github.com/kitdine/agent-deck/internal/store"
)

func TestAppFinalPublicationSurvivesReceiptReplay(t *testing.T) {
	for _, scenario := range []struct {
		name     string
		state    FinalPublicationState
		attempts int
	}{
		{name: "committed", state: FinalPublicationSucceeded, attempts: 1},
		{name: "retries-exhausted", state: FinalPublicationFailed, attempts: servingPublishAttempts},
		{name: "old-generation", state: FinalPublicationFailed, attempts: servingPublishAttempts},
		{name: "not-installed", state: FinalPublicationFailed, attempts: 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			f := newBatchRounds(t)
			f.file("today", 7, true)
			f.file("history", 11, false)
			root, stateID, err := prepareStateRoot(f.root)
			if err != nil {
				t.Fatal(err)
			}
			journal, err := openReceiptJournal(root)
			if err != nil {
				t.Fatal(err)
			}
			s := &server{stateRoot: root, stateID: stateID, journal: journal}
			var previewID string
			var attempts int
			r := f.run(t.Context(), true, func(r *round) {
				for _, id := range []string{"app", "cli"} {
					receipt := scanReceipt{ID: id, StateID: stateID, Home: f.home, Scope: ScopeBoth, RoundID: r.id, AppOwned: id == "app"}
					if err := journal.accept(receipt); err != nil {
						t.Fatal(err)
					}
				}
				r.onTerminal = func(result Result) error { return s.completeRound(r, result) }
				r.beforeServingBatch = func(index int) {
					if index != 1 {
						return
					}
					r.mu.RLock()
					defer r.mu.RUnlock()
					if r.publication != nil {
						previewID = r.publication.Header.PublicationID
					}
				}
				r.publishFullServing = func(ctx context.Context, stateRoot string) (desktop.ServingSnapshot, bool, error) {
					attempts++
					switch scenario.name {
					case "retries-exhausted":
						return desktop.ServingSnapshot{}, false, desktop.ErrServingChanged
					case "not-installed":
						// Simulate a usable view returned without replacing the file.
						snapshot, err := r.desktopService(stateRoot).ReadServingSnapshot(ctx)
						return snapshot, false, err
					}
					var evidence func(context.Context) error
					if scenario.name == "old-generation" {
						evidence = func(ctx context.Context) error {
							_, err := store.MintSessionIndexEpoch(ctx, f.sessions.DB)
							if err != nil {
								t.Fatal(err)
							}
							return nil
						}
					}
					request := desktop.Request{WireVersion: desktop.WireVersion, RecentLimit: desktop.DefaultRecentLimit}
					snapshot, committed, err := r.desktopService(stateRoot).PublishObservedSnapshotWithCommit(ctx, request, false, evidence)
					if scenario.name == "old-generation" && !errors.Is(err, desktop.ErrServingChanged) {
						t.Fatalf("an obsolete candidate escaped the generation check: %v", err)
					}
					return snapshot, committed, err
				}
			})
			if previewID == "" || f.input() != 18 {
				t.Fatal("fixture did not commit the preview and both inputs")
			}

			var deliveredID string
			request := wireRequest{Request: "app", Scope: ScopeBoth, Events: true, AppOwned: true, Serving: true}
			_, app, err := s.await(t.Context(), r, request, func(value any) error {
				if frame := value.(wireResponse); frame.Type == "publication" {
					deliveredID = frame.Publication.Header.PublicationID
				}
				return nil
			})
			if err != nil || app.ErrorFor(ScopeBoth) != nil {
				t.Fatalf("App scan domains did not complete: %v", errors.Join(err, app.ErrorFor(ScopeBoth)))
			}
			if attempts != scenario.attempts {
				t.Fatalf("final attempts = %d, want %d", attempts, scenario.attempts)
			}
			want := FinalPublicationResult{State: scenario.state}
			if scenario.state == FinalPublicationSucceeded {
				want.PublicationID = deliveredID
				persisted := f.published()
				if deliveredID == "" || deliveredID == previewID || persisted.Header.PublicationID != deliveredID {
					t.Fatal("success did not refer to the committed final publication")
				}
			} else {
				if deliveredID != previewID {
					t.Fatal("failure did not retain the preview")
				}
				if scenario.name == "old-generation" {
					if _, err := r.desktopService(root).ReadServingSnapshot(t.Context()); !errors.Is(err, desktop.ErrServingInvalid) {
						t.Fatalf("the pre-replacement preview remained readable: %v", err)
					}
				} else if f.published().Header.PublicationID != previewID {
					t.Fatal("final failure replaced the preview on disk")
				}
			}
			if app.FinalPublication == nil || *app.FinalPublication != want {
				t.Fatalf("App terminal publication = %+v, want %+v", app.FinalPublication, want)
			}

			_, cli, err := s.await(t.Context(), r, wireRequest{Request: "cli", Scope: ScopeBoth}, nil)
			if err != nil || cli.ErrorFor(ScopeBoth) != nil || cli.FinalPublication != nil {
				t.Fatalf("CLI terminal changed: %+v %v", cli, err)
			}
			if scenario.state == FinalPublicationSucceeded {
				// A replay proves what happened at completion, even after that
				// snapshot has ceased to be valid for the current database pair.
				if _, err := store.MintSessionIndexEpoch(t.Context(), f.sessions.DB); err != nil {
					t.Fatal(err)
				}
				if _, err := r.desktopService(root).ReadServingSnapshot(t.Context()); !errors.Is(err, desktop.ErrServingInvalid) {
					t.Fatalf("an obsolete successful publication remained readable: %v", err)
				}
			}
			endpoint, err := socketPath(root, stateID)
			if err != nil {
				t.Fatal(err)
			}
			worker := startRecoveryProcess(t, root, "restart")
			worker.waitUntil(t, func() bool { _, err := os.Stat(endpoint); return err == nil })
			client := Client{StateRoot: root, Home: f.home, AppOwned: true, RequestID: "app",
				OnPublication: func(desktop.ServingSnapshot) { t.Error("receipt replay streamed a publication") }}
			replay, err := client.Request(t.Context(), ScopeBoth)
			if err != nil || replay.RoundID != app.RoundID || replay.ErrorFor(ScopeBoth) != nil ||
				replay.FinalPublication == nil || *replay.FinalPublication != *app.FinalPublication {
				t.Fatalf("App receipt replay = %+v (%+v), err %v", replay, replay.FinalPublication, err)
			}
			client.RequestID, client.AppOwned, client.OnPublication = "cli", false, nil
			replay, err = client.Request(t.Context(), ScopeBoth)
			if err != nil || replay.RoundID != cli.RoundID || replay.ErrorFor(ScopeBoth) != nil || replay.FinalPublication != nil {
				t.Fatalf("CLI receipt replay changed: %+v %v", replay, err)
			}
			worker.finish(t)
		})
	}
}

func TestAppFinalPublicationLegacyAndInterruptedReceipts(t *testing.T) {
	home := t.TempDir()
	root, stateID, err := prepareStateRoot(filepath.Join(home, "state"))
	if err != nil {
		t.Fatal(err)
	}
	journal, err := openReceiptJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"legacy", "interrupted"} {
		receipt := scanReceipt{ID: id, StateID: stateID, Home: home, Scope: ScopeBoth, AppOwned: true, RoundID: id}
		if err := journal.accept(receipt); err != nil {
			t.Fatal(err)
		}
	}
	legacy := Result{RoundID: "legacy", Usage: UsageResult{State: "completed"}, Session: SessionResult{State: "completed"}}
	if err := journal.terminal(legacy.RoundID, legacy); err != nil {
		t.Fatal(err)
	}
	endpoint, err := socketPath(root, stateID)
	if err != nil {
		t.Fatal(err)
	}
	worker := startRecoveryProcess(t, root, "restart")
	worker.waitUntil(t, func() bool { _, err := os.Stat(endpoint); return err == nil })
	client := Client{StateRoot: root, Home: home, AppOwned: true, RequestID: "legacy"}
	replay, err := client.Request(t.Context(), ScopeBoth)
	if err != nil || replay.RoundID != legacy.RoundID || replay.ErrorFor(ScopeBoth) != nil || replay.FinalPublication != nil {
		t.Fatalf("legacy receipt lost its original outcome: %+v %v", replay, err)
	}
	client.RequestID = "interrupted"
	replay, err = client.Request(t.Context(), ScopeBoth)
	if err != nil || replay.RoundID != client.RequestID || replay.ErrorFor(ScopeBoth) == nil || replay.FinalPublication != nil {
		t.Fatalf("interrupted receipt replay = %+v (%+v), err %v", replay, replay.FinalPublication, err)
	}
	worker.finish(t)
}

// Stop before installing the terminal receipt by making its write fail. The
// real worker has already published, leaving the same durable state as a crash
// between the two writes.
func TestAppFinalPublicationUnknownWhenReceiptWriteFailsAfterPublishing(t *testing.T) {
	home := t.TempDir()
	root, stateID, err := prepareStateRoot(filepath.Join(home, "state"))
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := socketPath(root, stateID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	writeServingSource(t, home, now.UTC().Format("2006/01/02"), now, 7)
	worker := startRecoveryProcess(t, root, "refuse")
	worker.waitUntil(t, func() bool { _, err := os.Stat(endpoint); return err == nil })

	var delivered desktop.ServingHeader
	client := Client{
		StateRoot: root, Home: home, AppOwned: true, RequestID: "interrupted",
		OnPublication: func(snapshot desktop.ServingSnapshot) { delivered = snapshot.Header },
	}
	if _, err := client.Request(t.Context(), ScopeBoth); err == nil || err.Error() != "scan worker could not persist the terminal receipt" {
		t.Fatalf("terminal receipt should have been refused: %v", err)
	}
	worker.finish(t)

	service := desktop.Service{StateRoot: root, Home: home, Now: func() time.Time { return now }}
	// Verify the installed publication independently of the startup identity deadline.
	readCtx := store.WithServingIdentityBudget(t.Context(), time.Minute)
	snapshot, err := service.ReadServingSnapshot(readCtx)
	if err != nil || !delivered.SessionPrepared || delivered.PublicationID == "" || snapshot.Header.PublicationID != delivered.PublicationID {
		t.Fatalf("final publication was not installed and delivered before receipt failure: %v", err)
	}
	journal, err := openReceiptJournal(root)
	if err != nil {
		t.Fatal(err)
	}
	accepted, found := journal.get(client.RequestID)
	if !found || accepted.State != receiptAccepted || accepted.RoundTerminal || accepted.Result != nil {
		t.Fatalf("expected only the original accepted receipt: %+v", accepted)
	}

	restarted := startRecoveryProcess(t, root, "restart")
	restarted.waitUntil(t, func() bool { _, err := os.Stat(endpoint); return err == nil })
	client.OnPublication = func(desktop.ServingSnapshot) { t.Error("replay should not stream the existing publication") }
	result, err := client.Request(t.Context(), ScopeBoth)
	if err != nil || result.RoundID != accepted.RoundID || result.ErrorFor(ScopeBoth) == nil || result.FinalPublication != nil {
		t.Fatalf("interrupted round should replay cancellation with unknown publication: %+v (%+v) %v", result, result.FinalPublication, err)
	}
	restarted.finish(t)
}
