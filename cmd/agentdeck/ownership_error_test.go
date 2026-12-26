package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/kitdine/agent-deck/internal/doctor"
	"github.com/kitdine/agent-deck/internal/platform"
)

func TestWorkerOwnershipRefusalCLIContract(t *testing.T) {
	data, err := os.ReadFile("testdata/ownership-golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var goldens map[string]struct{ Stderr string }
	if err := json.Unmarshal(data, &goldens); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"executable_unresolved", "receipt_other_executable", "ownership_busy"} {
		t.Run(reason, func(t *testing.T) {
			err := fmt.Errorf("scan worker: %w", &platform.ErrStateOwnershipRefused{Resource: "state_root", Reason: reason, Revoked: true})
			if got := errorCode(err); got != "state_ownership_refused" {
				t.Fatalf("error code = %q", got)
			}
			if got := errorExitCode(err); got != 1 {
				t.Fatalf("exit code = %d", got)
			}
			encoded, encodeErr := json.Marshal(errorDetails(err))
			if encodeErr != nil {
				t.Fatal(encodeErr)
			}
			var got map[string]string
			if decodeErr := json.Unmarshal(encoded, &got); decodeErr != nil {
				t.Fatal(decodeErr)
			}
			want := map[string]string{"resource": "state_root", "reason": reason}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("error details = %#v, want %#v", got, want)
			}
			var stderr bytes.Buffer
			renderCommandErrorText(&stderr, err)
			wantText := strings.Replace(goldens["revoked"].Stderr, "reason: receipt_other_executable", "reason: "+reason, 1)
			if reason == "ownership_busy" {
				wantText = goldens["busy_state"].Stderr
			}
			if stderr.String() != wantText {
				t.Fatalf("revoked recovery text = %q, want %q", stderr.String(), wantText)
			}
		})
	}
}

// A held lock and a program that is not installed are different problems: each
// keeps its own message and advice, wherever the refusal is shown.
func TestOwnershipBusyAndNotInstalledCopyStayApart(t *testing.T) {
	data, err := os.ReadFile("testdata/ownership-golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var goldens map[string]struct{ Stdout, Stderr, JSON string }
	if err := json.Unmarshal(data, &goldens); err != nil {
		t.Fatal(err)
	}
	busyOnly := []string{"Another AgentDeck program is upgrading or using", "Try again shortly", "Wait for the other program"}
	otherOnly := []string{"not the installed program", "--state-dir", "un the installed agentdeck", "temporary HOME", "manual prerequisite", "now owns AgentDeck state"}
	requireApart := func(t *testing.T, text string, busy bool) {
		t.Helper()
		own, foreign := otherOnly, busyOnly
		if busy {
			own, foreign = busyOnly, otherOnly
		}
		found := false
		for _, phrase := range own {
			found = found || strings.Contains(text, phrase)
		}
		if !found {
			t.Fatalf("the reason has no copy of its own: %q", text)
		}
		for _, phrase := range foreign {
			if strings.Contains(text, phrase) {
				t.Fatalf("%q belongs to the other reason: %q", phrase, text)
			}
		}
	}
	message := func(t *testing.T, golden string) string {
		t.Helper()
		var envelope struct {
			Error struct{ Message string }
		}
		if err := json.Unmarshal([]byte(golden), &envelope); err != nil {
			t.Fatal(err)
		}
		return envelope.Error.Message
	}
	for _, tc := range []struct {
		golden, goldenReason, resource string
		revoked                        bool
		reasons                        []string
	}{
		{"refused_state", "receipt_other_executable", "state_root", false, []string{"receipt_missing", "receipt_invalid", "receipt_other_executable", "executable_unresolved", "real_root_unresolved", "state_path_unresolved"}},
		{"revoked", "receipt_other_executable", "state_root", true, []string{"receipt_missing", "receipt_other_executable", "executable_unresolved"}},
		{"refused_client_config", "receipt_missing", "client_config", false, []string{"receipt_missing", "receipt_invalid", "receipt_other_executable", "real_root_unresolved"}},
		{"busy_state", "ownership_busy", "state_root", false, []string{"ownership_busy"}},
		{"busy_state", "ownership_busy", "state_root", true, []string{"ownership_busy"}},
		{"busy_client_config", "ownership_busy", "client_config", false, []string{"ownership_busy"}},
	} {
		for _, reason := range tc.reasons {
			t.Run(fmt.Sprintf("%s/%s/revoked=%t", tc.resource, reason, tc.revoked), func(t *testing.T) {
				refused := &platform.ErrStateOwnershipRefused{Resource: tc.resource, Reason: reason, Revoked: tc.revoked}
				golden := goldens[tc.golden]
				var text bytes.Buffer
				renderCommandErrorText(&text, refused)
				if want := strings.Replace(golden.Stderr, "reason: "+tc.goldenReason, "reason: "+reason, 1); text.String() != want {
					t.Fatalf("text = %q, want %q", text.String(), want)
				}
				if got, want := errorMessage(refused), message(t, golden.JSON); got != want {
					t.Fatalf("JSON message = %q, want %q", got, want)
				}
				if errorCode(refused) != "state_ownership_refused" || errorExitCode(refused) != 1 {
					t.Fatalf("code %q, exit %d", errorCode(refused), errorExitCode(refused))
				}
				requireApart(t, text.String(), reason == "ownership_busy")
			})
		}
	}
	for _, reason := range []string{"receipt_other_executable", "ownership_busy"} {
		for _, explicit := range []bool{false, true} {
			t.Run(fmt.Sprintf("doctor/%s/explicit=%t", reason, explicit), func(t *testing.T) {
				var text bytes.Buffer
				if err := renderOwnershipCheck(&text, doctor.Check{Name: "state", Status: "error", Code: "state_ownership_refused", Reason: reason}, explicit); err != nil {
					t.Fatal(err)
				}
				requireApart(t, text.String(), reason == "ownership_busy")
				if reason == "ownership_busy" && !strings.Contains(goldens["doctor_busy"].Stdout, text.String()) {
					t.Fatalf("doctor lines = %q", text.String())
				}
			})
		}
	}
}

// A lock file that cannot be used is neither another program at work nor a
// program that is not installed: it gets its own message and advice.
func TestOwnershipLockUnavailableHasItsOwnCopy(t *testing.T) {
	const message = "AgentDeck could not open its ownership lock file. Check access to the lock file."
	refused := &platform.ErrStateOwnershipRefused{Resource: "state_root", Reason: "ownership_lock_unavailable"}
	var text bytes.Buffer
	renderCommandErrorText(&text, refused)
	want := "state_ownership_refused: " + message + "\n  resource: state_root\n  reason: ownership_lock_unavailable\n  next: " + lockUnavailableNext + "\n  diagnose: agentdeck doctor\n"
	if text.String() != want {
		t.Fatalf("text = %q, want %q", text.String(), want)
	}
	if errorMessage(refused) != message || errorCode(refused) != "state_ownership_refused" || errorExitCode(refused) != 1 {
		t.Fatalf("message %q, code %q, exit %d", errorMessage(refused), errorCode(refused), errorExitCode(refused))
	}
	for _, explicit := range []bool{false, true} {
		var doctorText bytes.Buffer
		if err := renderOwnershipCheck(&doctorText, doctor.Check{Name: "state", Status: "error", Code: "state_ownership_refused", Reason: "ownership_lock_unavailable"}, explicit); err != nil {
			t.Fatal(err)
		}
		if want := "  reason: ownership_lock_unavailable\n  next: " + lockUnavailableNext + "\n"; doctorText.String() != want {
			t.Fatalf("doctor explicit=%t: %q", explicit, doctorText.String())
		}
	}
	for _, phrase := range []string{"Another AgentDeck program", "Try again shortly", "Wait for the other program", "not the installed program", "--state-dir", "temporary HOME", "manual prerequisite"} {
		if strings.Contains(text.String(), phrase) {
			t.Fatalf("%q belongs to another reason: %q", phrase, text.String())
		}
	}
}
