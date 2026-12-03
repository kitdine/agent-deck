package quota

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kitdine/agent-deck/internal/platform"
	"github.com/kitdine/agent-deck/internal/store"
)

const maxAntigravitySettingsBytes = 1 << 20

// AntigravityCaptureReady reads the gate in the caller's settings snapshot.
// An unavailable gate leaves capture inactive while settings and restore remain readable.
func AntigravityCaptureReady(ctx context.Context, tx *sql.Tx) bool {
	version, err := readQuotaSchemaVersion(ctx, tx)
	if err != nil || version < store.AntigravitySchemaVersion {
		return false
	}
	state, _, err := readClientQuotaContext(ctx, tx, ClientAntigravity)
	if err != nil || state.Gate != CaptureOpen || state.ConfirmedGeneration != state.Generation {
		return false
	}
	stamp, ok := refreshBootStamp()
	return ok && stamp.Boot == state.OpenedAt.Boot && stamp.Mono > state.OpenedAt.Mono
}

// AntigravityGate returns the passive route's current eligibility. The
// selection and reading switch are checked before touching native settings.
func AntigravityGate(home string, settings Settings) Reason {
	if !settings.ProbeEnabled || !settings.ClientEnabled(ClientAntigravity) {
		return ReasonProbeDisabled
	}
	return antigravityRoute(home)
}

func antigravityRoute(home string) Reason {
	return readAntigravityRoute(home).reason
}

type antigravityRouteState struct {
	reason Reason
	path   string
	info   os.FileInfo
	digest [sha256.Size]byte
}

func (r antigravityRouteState) matches(other antigravityRouteState) bool {
	return r.reason == other.reason && r.path == other.path && r.digest == other.digest &&
		(r.info == nil && other.info == nil || r.info != nil && other.info != nil &&
			os.SameFile(r.info, other.info) && r.info.ModTime().Equal(other.info.ModTime()))
}

func readAntigravityRoute(home string) antigravityRouteState {
	unknown := antigravityRouteState{reason: ReasonRouteUnknown}
	paths, err := platform.NewAntigravityPaths(home)
	if err != nil {
		return unknown
	}
	path := filepath.Join(paths.Roots()[0], "settings.json")
	file, err := paths.Open(path)
	if err != nil {
		return unknown
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return unknown
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxAntigravitySettingsBytes+1))
	if err != nil || len(raw) > maxAntigravitySettingsBytes {
		return unknown
	}
	return antigravityRouteState{reason: parseAntigravityRoute(raw), path: path, info: info, digest: sha256.Sum256(raw)}
}

func parseAntigravityRoute(raw []byte) Reason {
	fields, err := orderedAntigravityObject(raw)
	if err != nil {
		return ReasonRouteUnknown
	}
	var provider *string
	var gcp map[string]json.RawMessage
	known := true
	for _, field := range fields {
		switch field.name {
		case "modelProvider":
			known = json.Unmarshal(field.value, &provider) == nil && provider != nil && known
		case "gcp":
			known = json.Unmarshal(field.value, &gcp) == nil && known
		}
	}
	if provider != nil && *provider == "gemini" {
		return ReasonNonSubscription
	}
	for _, key := range []string{"project", "location"} {
		if raw, found := gcp[key]; found {
			var value *string
			if json.Unmarshal(raw, &value) != nil || value == nil {
				known = false
			} else if strings.TrimSpace(*value) != "" {
				return ReasonRouteConflict
			}
		}
	}
	// No verified onboarding route fields have been registered.
	if !known || provider != nil && *provider != "" {
		return ReasonRouteUnknown
	}
	return ""
}
