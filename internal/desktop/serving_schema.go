package desktop

import "github.com/kitdine/agent-deck/internal/store"

// Migration 32 adds only derived partitions and invalidation markers,
// migration 33 only telemetry observations that no canonical fact reads, and
// migration 34 only session-origin preferences, overrides and derivations that
// no existing publication field reads. Migration 35 adds a source thread
// identity column and rebuilds the derived classification table. A saved
// schema-31 to -34 publication still describes the same canonical facts.
// Migration 36 replaces quota storage; the reader reprojects subscription
// data from the live core. Migration 37 adds rule and request evidence,
// requiring an older publication to be rebuilt. Migration 38 adds local
// sampling state and can retain a schema-37 publication. Migration 39 adds
// local quota attribution and scheduling fields; schemas 37 and 38 can still
// be retained with live subscription reprojection. Migration 40 adds a
// client scope, so it requires a same-version publication of both domains.
// Migration 41 only adds checkpoint proof, absent from the projection.
// Migration 42 changes usage ownership and needs a same-version publication.
// Migration 43 moves both databases to coverage storage 2, so nothing older
// can be retained.
// Migration 44 adds the Claude request index, which decides what is counted.
// It requires a same-version publication.
// Migration 45 adds OpenCode history state and also requires a same-version publication.
func compatibleServingCoreSchema(stored, current int) bool {
	if stored <= 0 || current > store.CurrentSchemaVersion {
		return false
	}
	if stored == current {
		return true
	}
	switch current {
	case 32:
		return stored == 31
	case 33:
		return stored == 31 || stored == 32
	case 34:
		return stored == 31 || stored == 32 || stored == 33
	case 35:
		return stored >= 31 && stored <= 34
	case store.QuotaIdentitySchemaVersion:
		return stored >= 31 && stored <= 35
	case store.QuotaSessionSamplesSchemaVersion:
		return stored == store.PricingFactsSchemaVersion
	case store.ClaudeLocalQuotaSchemaVersion:
		return stored == store.PricingFactsSchemaVersion || stored == store.QuotaSessionSamplesSchemaVersion
	case store.AntigravityProofSchemaVersion:
		return stored == store.AntigravitySchemaVersion
	}
	return false
}

// retainedCoreSchema decides which stored core schema may still be served.
// Tests replace it: schemas 43 through 45 retain no predecessor, and the rules for
// a retained one must keep working for the next additive migration.
var retainedCoreSchema = compatibleServingCoreSchema

// compatibleServingGeneration accepts only state whose two databases both have
// the current coverage storage. An older pair stays readable for inspection,
// but neither its own publication nor a new one may be served from it.
func compatibleServingGeneration(stored, current store.ServingGeneration) bool {
	return current.SessionSchema == store.ServingStorageVersion && stored.SessionSchema == current.SessionSchema &&
		retainedCoreSchema(stored.CoreSchema, current.CoreSchema)
}
