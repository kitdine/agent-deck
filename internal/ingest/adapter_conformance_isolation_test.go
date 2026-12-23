package ingest_test

import (
	"os"
	"testing"

	"github.com/kitdine/agent-deck/internal/ingest/adaptertest"
)

func TestMain(m *testing.M) {
	os.Exit(adaptertest.RunIsolated(m))
}
