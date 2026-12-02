//go:build darwin

package quota

import (
	"context"
	"errors"
	"os/exec"
	"testing"
)

func TestNewCodexCommandRejectsDarwinACLOnStandaloneLink(t *testing.T) {
	entry, _ := installStandaloneCodex(t, "#!/bin/sh\nexit 0\n")
	addDarwinACL(t, entry, "everyone allow delete")

	if err := newCodexCommand(context.Background()).Err; !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("command error = %v, want exec.ErrNotFound", err)
	}
}
