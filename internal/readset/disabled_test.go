//go:build !agentdeck_acceptance

package readset

import (
	"strings"
	"testing"
	"unsafe"
)

var _ [0]byte = [unsafe.Sizeof(Reason{})]byte{}

func TestReadsetDisabled(t *testing.T) {
	r := strings.NewReader("")
	ctx := t.Context()
	if n := testing.AllocsPerRun(100, func() {
		if Reader(r, "usage", "path", "parse", "test") != r || At(r, "session", "path", "anchor") != r || Body(With(ctx, "usage", "path", Why(false, false, false, false, 0)), r, "path", 0, false, true, "") != r {
			t.Fatal("wrapped input")
		}
	}); n != 0 {
		t.Fatalf("%g allocations", n)
	}
}
