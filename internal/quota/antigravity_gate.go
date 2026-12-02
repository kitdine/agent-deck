package quota

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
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
	paths, err := platform.NewAntigravityPaths(home)
	if err != nil {
		return ReasonRouteUnknown
	}
	file, err := paths.Open(filepath.Join(paths.Roots()[0], "settings.json"))
	if err != nil {
		return ReasonRouteUnknown
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxAntigravitySettingsBytes+1))
	if err != nil || len(raw) > maxAntigravitySettingsBytes {
		return ReasonRouteUnknown
	}
	return parseAntigravityRoute(raw)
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
