package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kitdine/agent-deck/internal/providermeta"
)

type migration struct {
	version    int
	statements []string
	apply      func(context.Context, *sql.Tx) error
}

//go:embed quota_antigravity.sql
var antigravityQuotaSQL string

var migrations = []migration{
	{
		version: 1,
		statements: []string{
			"CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)",
		},
	},
	{
		version: 2,
		statements: []string{
			"CREATE TABLE providers (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE, endpoint TEXT NOT NULL, credential_ref TEXT NOT NULL, multiplier TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)",
			"CREATE TABLE provider_clients (provider_id INTEGER NOT NULL REFERENCES providers(id) ON DELETE CASCADE, client TEXT NOT NULL, native_model TEXT NOT NULL DEFAULT '', provider_model TEXT, PRIMARY KEY(provider_id, client, native_model))",
			"CREATE TABLE provider_selections (id INTEGER PRIMARY KEY, provider_id INTEGER NOT NULL REFERENCES providers(id), client TEXT NOT NULL, multiplier_snapshot TEXT NOT NULL, selected_at TEXT NOT NULL)",
			"CREATE TABLE operations (id TEXT PRIMARY KEY, kind TEXT NOT NULL, state TEXT NOT NULL, provider_id INTEGER REFERENCES providers(id), client TEXT, started_at TEXT NOT NULL, updated_at TEXT NOT NULL, redacted_backup_path TEXT, error_code TEXT)",
		},
	},
	{version: 3, statements: []string{"ALTER TABLE operations ADD COLUMN config_fingerprint TEXT"}},
	{version: 4, statements: []string{
		`CREATE TABLE usage_source_files (path TEXT PRIMARY KEY, identity TEXT NOT NULL, size INTEGER NOT NULL, cursor INTEGER NOT NULL, prefix_hash TEXT NOT NULL, session_id TEXT, turn_id TEXT, model TEXT, imported INTEGER NOT NULL DEFAULT 0, replaced INTEGER NOT NULL DEFAULT 0, malformed INTEGER NOT NULL DEFAULT 0, unsupported INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE usage_sessions (client TEXT NOT NULL, session_id TEXT NOT NULL, first_at TEXT NOT NULL, last_at TEXT NOT NULL, PRIMARY KEY(client, session_id))`,
		`CREATE TABLE usage_events (event_key TEXT PRIMARY KEY, client TEXT NOT NULL, session_id TEXT NOT NULL, event_id TEXT NOT NULL, event_at TEXT NOT NULL, model TEXT NOT NULL, input_tokens INTEGER NOT NULL DEFAULT 0, cached_input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0, cache_read_tokens INTEGER NOT NULL DEFAULT 0, cache_creation_tokens INTEGER NOT NULL DEFAULT 0, cache_write_5m_tokens INTEGER NOT NULL DEFAULT 0, cache_write_1h_tokens INTEGER NOT NULL DEFAULT 0, source_path TEXT NOT NULL, source_offset INTEGER NOT NULL, run_id INTEGER)`,
		`CREATE INDEX usage_events_source ON usage_events(source_path)`,
		`CREATE TABLE usage_runs (id INTEGER PRIMARY KEY, client TEXT NOT NULL, provider TEXT NOT NULL, multiplier TEXT NOT NULL, started_at TEXT NOT NULL, ended_at TEXT, process_pid INTEGER)`,
		`CREATE UNIQUE INDEX one_active_usage_run_per_client ON usage_runs(client) WHERE ended_at IS NULL`,
		`CREATE TABLE usage_run_bindings (event_key TEXT PRIMARY KEY REFERENCES usage_events(event_key) ON DELETE CASCADE, run_id INTEGER NOT NULL REFERENCES usage_runs(id) ON DELETE CASCADE)`,
		`CREATE TABLE price_catalogs (version TEXT PRIMARY KEY, source_kind TEXT NOT NULL, source_url TEXT NOT NULL, commit_sha TEXT, content_sha256 TEXT NOT NULL, imported_at TEXT NOT NULL, effective_from TEXT NOT NULL, currency TEXT NOT NULL, schema_version INTEGER NOT NULL)`,
		`CREATE TABLE model_prices (catalog_version TEXT NOT NULL REFERENCES price_catalogs(version), model TEXT NOT NULL, provider TEXT NOT NULL, effective_from TEXT NOT NULL, prices_json TEXT NOT NULL, aliases_json TEXT NOT NULL, PRIMARY KEY(catalog_version, model))`,
	}},
	{version: 5, statements: []string{
		`ALTER TABLE usage_runs ADD COLUMN exact INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE usage_runs ADD COLUMN ambiguity_reason TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE usage_run_sources (run_id INTEGER NOT NULL REFERENCES usage_runs(id) ON DELETE CASCADE, path TEXT NOT NULL, start_offset INTEGER NOT NULL, end_offset INTEGER, start_hash TEXT NOT NULL, end_hash TEXT, PRIMARY KEY(run_id,path))`,
	}},
	{version: 6, statements: []string{
		`CREATE TABLE extensions (id TEXT PRIMARY KEY, client TEXT NOT NULL, kind TEXT NOT NULL, scope TEXT NOT NULL, native_id TEXT NOT NULL, source_path TEXT NOT NULL, version TEXT NOT NULL DEFAULT 'unknown', enabled TEXT NOT NULL DEFAULT 'unknown', capabilities_json TEXT NOT NULL, diagnostics_json TEXT NOT NULL, fingerprint TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE TABLE extension_management (extension_id TEXT PRIMARY KEY REFERENCES extensions(id) ON DELETE CASCADE, fingerprint TEXT NOT NULL, adopted_at TEXT NOT NULL)`,
		`CREATE INDEX extensions_client_kind ON extensions(client, kind, scope, native_id)`,
	}},
	{version: 7, statements: []string{
		`CREATE TABLE provider_credentials (id INTEGER PRIMARY KEY, provider_id INTEGER NOT NULL REFERENCES providers(id) ON DELETE CASCADE, name TEXT NOT NULL, credential_ref TEXT NOT NULL UNIQUE, created_at TEXT NOT NULL, updated_at TEXT NOT NULL, UNIQUE(provider_id,name))`,
		`CREATE TABLE provider_credential_clients (credential_id INTEGER NOT NULL REFERENCES provider_credentials(id) ON DELETE CASCADE, client TEXT NOT NULL, PRIMARY KEY(credential_id,client))`,
		`INSERT INTO provider_credentials(provider_id,name,credential_ref,created_at,updated_at) SELECT id,'default',credential_ref,created_at,updated_at FROM providers`,
		`INSERT INTO provider_credential_clients(credential_id,client) SELECT pc.id,pcl.client FROM provider_credentials pc JOIN provider_clients pcl ON pcl.provider_id=pc.provider_id GROUP BY pc.id,pcl.client`,
		`CREATE TABLE operations_v7 (id TEXT PRIMARY KEY, kind TEXT NOT NULL, state TEXT NOT NULL, provider_id INTEGER REFERENCES providers(id) ON DELETE SET NULL, client TEXT, started_at TEXT NOT NULL, updated_at TEXT NOT NULL, redacted_backup_path TEXT, error_code TEXT, config_fingerprint TEXT, resource_name TEXT NOT NULL DEFAULT '', details_json TEXT NOT NULL DEFAULT '{}')`,
		`INSERT INTO operations_v7(id,kind,state,provider_id,client,started_at,updated_at,redacted_backup_path,error_code,config_fingerprint) SELECT id,kind,state,provider_id,client,started_at,updated_at,redacted_backup_path,error_code,config_fingerprint FROM operations`,
		`DROP TABLE operations`,
		`ALTER TABLE operations_v7 RENAME TO operations`,
		`CREATE TABLE provider_selections_v7 (id INTEGER PRIMARY KEY, provider_id INTEGER REFERENCES providers(id) ON DELETE SET NULL, client TEXT NOT NULL, provider_name_snapshot TEXT NOT NULL, endpoint_snapshot TEXT NOT NULL DEFAULT '', multiplier_snapshot TEXT NOT NULL, credential_id INTEGER REFERENCES provider_credentials(id) ON DELETE SET NULL, credential_name_snapshot TEXT NOT NULL DEFAULT '', operation_id TEXT REFERENCES operations(id) ON DELETE SET NULL, selected_at TEXT NOT NULL)`,
		`INSERT INTO provider_selections_v7(id,provider_id,client,provider_name_snapshot,endpoint_snapshot,multiplier_snapshot,credential_id,credential_name_snapshot,operation_id,selected_at) SELECT ps.id,ps.provider_id,ps.client,p.name,p.endpoint,ps.multiplier_snapshot,pc.id,COALESCE(pc.name,''),(SELECT o.id FROM operations o WHERE o.kind='provider.use' AND o.state='completed' AND o.provider_id=ps.provider_id AND o.client=ps.client AND o.started_at<=ps.selected_at AND o.updated_at>=ps.selected_at ORDER BY o.updated_at,o.id LIMIT 1),ps.selected_at FROM provider_selections ps JOIN providers p ON p.id=ps.provider_id LEFT JOIN provider_credentials pc ON pc.provider_id=ps.provider_id AND pc.name='default' WHERE EXISTS (SELECT 1 FROM operations o WHERE o.kind='provider.use' AND o.state='completed' AND o.provider_id=ps.provider_id AND o.client=ps.client AND o.started_at<=ps.selected_at AND o.updated_at>=ps.selected_at) OR NOT EXISTS (SELECT 1 FROM operations o WHERE o.kind='provider.use' AND o.provider_id=ps.provider_id AND o.client=ps.client AND o.started_at<=ps.selected_at AND o.updated_at>=ps.selected_at)`,
		`DROP TABLE provider_selections`,
		`ALTER TABLE provider_selections_v7 RENAME TO provider_selections`,
		`CREATE UNIQUE INDEX provider_selections_completed_operation ON provider_selections(operation_id) WHERE operation_id IS NOT NULL`,
		`ALTER TABLE usage_source_files ADD COLUMN modified_at INTEGER NOT NULL DEFAULT 0`,
	}},
	{version: 8, statements: []string{
		`ALTER TABLE provider_credentials ADD COLUMN logical_ref TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE provider_credentials ADD COLUMN endpoint TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE provider_credentials ADD COLUMN multiplier TEXT NOT NULL DEFAULT '1'`,
	}, apply: backfillCredentialMetadata},
	{version: 9, statements: []string{
		`CREATE TABLE credential_secrets (credential_id INTEGER PRIMARY KEY REFERENCES provider_credentials(id) ON DELETE CASCADE, algorithm TEXT NOT NULL, key_version INTEGER NOT NULL, key_id TEXT NOT NULL, nonce BLOB NOT NULL, ciphertext BLOB NOT NULL, updated_at TEXT NOT NULL)`,
	}},
	{version: 10, statements: []string{
		`CREATE INDEX usage_events_event_at ON usage_events(event_at)`,
	}, apply: normalizeUsageEventTimes},
	{version: 11, statements: []string{
		`ALTER TABLE usage_source_files ADD COLUMN parser_version INTEGER NOT NULL DEFAULT 0`,
	}},
	{version: 12, statements: []string{
		`ALTER TABLE usage_source_files ADD COLUMN codex_cumulative_json TEXT NOT NULL DEFAULT '{}'`,
	}},
	{version: 13, statements: []string{
		`CREATE TABLE usage_tool_calls (activity_key TEXT PRIMARY KEY, client TEXT NOT NULL, session_id TEXT NOT NULL, model TEXT NOT NULL, tool_name TEXT NOT NULL, started_at TEXT NOT NULL, completed_at TEXT, status TEXT NOT NULL, duration_ms INTEGER, source_path TEXT NOT NULL, source_offset INTEGER NOT NULL)`,
		`CREATE INDEX usage_tool_calls_source ON usage_tool_calls(source_path)`,
		`CREATE INDEX usage_tool_calls_started_at ON usage_tool_calls(started_at)`,
	}},
	{version: 14, statements: []string{
		`CREATE INDEX usage_events_client_session ON usage_events(client, session_id)`,
	}},
	{version: 15, statements: []string{
		`ALTER TABLE providers ADD COLUMN wrapper_url TEXT`,
		`ALTER TABLE provider_selections ADD COLUMN via_wrapper INTEGER NOT NULL DEFAULT 0`,
	}},
	{version: 16, statements: []string{
		`ALTER TABLE providers ADD COLUMN wrapper_kind TEXT`,
	}},
	{version: 17, statements: []string{
		`DROP INDEX IF EXISTS one_active_usage_run_per_client`,
		`CREATE TABLE IF NOT EXISTS usage_session_routes (id INTEGER PRIMARY KEY, client TEXT NOT NULL, session_id TEXT NOT NULL, observed_at TEXT NOT NULL, provider TEXT NOT NULL, multiplier TEXT NOT NULL, via_wrapper INTEGER NOT NULL DEFAULT 0, hook_event TEXT NOT NULL, source TEXT NOT NULL DEFAULT '', quality TEXT NOT NULL, semantic_key TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS usage_session_routes_lookup ON usage_session_routes(client,session_id,observed_at)`,
	}},
	// cache_write_tokens is Codex's own cache_write_input_tokens counter. It is
	// a distinct column from Anthropic's cache_write_5m_tokens/cache_write_1h_tokens
	// because Codex has no TTL tiering, and OpenAI does not price cache writes
	// separately, so it is tracked for display only.
	{version: 18, statements: []string{
		`ALTER TABLE usage_events ADD COLUMN cache_write_tokens INTEGER NOT NULL DEFAULT 0`,
	}},
	{version: 19, statements: []string{
		`CREATE TABLE IF NOT EXISTS usage_session_observations (
		  id INTEGER PRIMARY KEY,
		  client TEXT NOT NULL,
		  session_id TEXT NOT NULL,
		  observed_at TEXT NOT NULL,
		  hook_event TEXT NOT NULL,
		  source TEXT NOT NULL DEFAULT '',
		  config_matched INTEGER,
		  observed_provider TEXT,
		  observed_multiplier TEXT,
		  observed_via_wrapper INTEGER,
		  prior_state TEXT,
		  conflict_scan TEXT,
		  conflict_sources TEXT NOT NULL DEFAULT '',
		  route_effect TEXT NOT NULL,
		  settings_changed_at TEXT NOT NULL DEFAULT '',
		  delivery_id TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS usage_session_observations_lookup
		  ON usage_session_observations(client,session_id,observed_at)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS usage_session_observations_delivery
		  ON usage_session_observations(delivery_id)`,
	}},
	{version: 20, statements: []string{
		`ALTER TABLE usage_tool_calls ADD COLUMN turn_index INTEGER`,
		`ALTER TABLE usage_tool_calls ADD COLUMN tool_kind TEXT NOT NULL DEFAULT 'other'`,
		`ALTER TABLE usage_tool_calls ADD COLUMN mcp_server TEXT`,
		`ALTER TABLE usage_events ADD COLUMN turn_index INTEGER`,
		`CREATE TABLE usage_tool_files (
		  activity_key TEXT NOT NULL REFERENCES usage_tool_calls(activity_key) ON DELETE CASCADE,
		  path_digest TEXT NOT NULL,
		  base_name TEXT NOT NULL,
		  wrote INTEGER NOT NULL,
		  PRIMARY KEY (activity_key, path_digest)
		)`,
		`CREATE INDEX usage_tool_files_digest ON usage_tool_files(path_digest)`,
		`CREATE TABLE usage_work_signals (
		  client TEXT NOT NULL,
		  session_id TEXT NOT NULL,
		  turn_index INTEGER NOT NULL,
		  started_at TEXT NOT NULL,
		  activity_kind TEXT NOT NULL,
		  activity_sub TEXT NOT NULL,
		  PRIMARY KEY (client, session_id, turn_index)
		)`,
		`CREATE INDEX usage_work_signals_started ON usage_work_signals(started_at)`,
		`CREATE INDEX usage_work_signals_kind ON usage_work_signals(activity_kind, started_at)`,
	}},
	// v20 created usage_work_signals and nothing ever wrote to it: task 1 added the
	// table, task 2 is what classifies into it. Decision 11 needs the incremental
	// classifier state, source ownership and a reset path, so the table is replaced
	// rather than altered column by column. The bounded command_read and
	// command_hint reductions let Decision 6 exclude read-shaped shell calls and
	// Decision 3 recover a command's subcategory across a scan boundary, both
	// without retaining the command text itself.
	// There is no signal data to migrate, and one CREATE a reader can check against
	// the decision in a single pass beats four ALTERs reassembled mentally.
	{version: 21, statements: []string{
		`ALTER TABLE usage_tool_calls ADD COLUMN command_read INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE usage_tool_calls ADD COLUMN command_hint TEXT NOT NULL DEFAULT ''`,
		`DROP TABLE IF EXISTS usage_work_signals`,
		`CREATE TABLE usage_work_signals (
		  client TEXT NOT NULL,
		  session_id TEXT NOT NULL,
		  turn_index INTEGER NOT NULL,
		  started_at TEXT NOT NULL,
		  state TEXT NOT NULL,
		  message_class TEXT NOT NULL,
		  intent_sub TEXT NOT NULL DEFAULT '',
		  activity_kind TEXT NOT NULL DEFAULT '',
		  activity_sub TEXT NOT NULL DEFAULT '',
		  source_path TEXT NOT NULL,
		  PRIMARY KEY (client, session_id, turn_index)
		)`,
		`CREATE INDEX usage_work_signals_started ON usage_work_signals(started_at)`,
		`CREATE INDEX usage_work_signals_kind ON usage_work_signals(activity_kind, started_at)`,
		`CREATE INDEX usage_work_signals_source ON usage_work_signals(source_path)`,
	}},
	// A session's process start is in the transcript's first record; first_at is
	// its first billable event, a median 61 seconds later. The judgement needs
	// the former: a span that opens at first_at cannot rule out that the process
	// started inside an earlier provider segment, which is the whole reason the
	// Claude branch of timelineSnapshotQuality was removed. session_started_at
	// is per file because that is where the record is read; started_at is its
	// aggregate on the session, rebuilt with first_at and last_at.
	{version: 22, statements: []string{
		`ALTER TABLE usage_source_files ADD COLUMN session_started_at TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE usage_sessions ADD COLUMN started_at TEXT NOT NULL DEFAULT ''`,
	}},
	// Whether the client already presented a credential at the instant a
	// selection replaced it. Only a write that reaches a keyless client is
	// adopted by a process already running, so this is what makes the very first
	// recorded selection classifiable at all: without it, nothing says whether a
	// process older than the timeline is still holding something AgentDeck never
	// saw. NULL means the selection predates this column and stays unknown --
	// the existing conservative reading applies there and is not backfilled,
	// because the state it would describe is genuinely unrecorded.
	{version: 23, statements: []string{
		`ALTER TABLE provider_selections ADD COLUMN prior_keyed INTEGER`,
	}},
	// The derived desktop cache is not a source checkpoint. Its generation is
	// bumped by every table that contributes to the allowlisted usage and work
	// signal projections so an old cache can never certify newer committed data.
	{version: 24, statements: []string{
		`CREATE TABLE derived_snapshot_generation (
		  singleton INTEGER PRIMARY KEY CHECK(singleton = 1),
		  epoch INTEGER NOT NULL CHECK(epoch > 0),
		  revision INTEGER NOT NULL CHECK(revision >= 0),
		  dirty INTEGER NOT NULL CHECK(dirty IN (0,1))
		)`,
	}, apply: initializeDerivedSnapshotGeneration},
	// Stable change-time metadata lets unchanged scans avoid reopening every
	// source merely to recompute a content anchor. A zero migrated value forces
	// one conservative reread before the optimized checkpoint can be trusted.
	{version: 25, statements: []string{
		`ALTER TABLE usage_source_files ADD COLUMN changed_at INTEGER NOT NULL DEFAULT 0`,
	}},
	// Source-scoped turn classification joins the selected work-signal rows to
	// tool calls by logical turn. Without this index every source rescans the
	// complete accumulated tool-call table during cold import.
	{version: 26, statements: []string{
		`CREATE INDEX usage_tool_calls_turn ON usage_tool_calls(client,session_id,turn_index)`,
	}},
	// Subscription-quota persistence (architecture.md C7, subscription-quota
	// topic): the latest observation per (client, account_id, window_key)
	// plus one prior — no time series — and the latest per-client envelope.
	// internal/quota (task 1) owns the domain rules and query/write API;
	// this package only owns the versioned schema, like every other
	// production table, so a later column or table change here actually
	// reaches an already-provisioned database (QD-R1-F5).
	//
	// account_id in both tables holds only internal/quota's one-way digest of
	// the vendor account ID, never the raw value (QD-R3-F2, architecture.md
	// C8 — account_id must never reach an exported file, and this core
	// database is captured verbatim by internal/backup). Renumbered to 27 when
	// the subscription-quota and schema-version-signal/snapshot-performance
	// topics were both assembled onto main, since both had independently
	// claimed versions 24-26 off the same fork point.
	{version: 27, statements: []string{
		`CREATE TABLE quota_windows (
			client TEXT NOT NULL,
			account_id TEXT NOT NULL DEFAULT '',
			window_key TEXT NOT NULL,
			source TEXT NOT NULL,
			observed_at TEXT NOT NULL,
			vendor_order INTEGER NOT NULL DEFAULT 0,
			window_minutes INTEGER NOT NULL DEFAULT 0,
			window_minutes_reason TEXT NOT NULL DEFAULT '',
			label TEXT NOT NULL DEFAULT '',
			used_percent REAL NOT NULL,
			resets_at TEXT NOT NULL,
			observed_reset_at TEXT NOT NULL DEFAULT '',
			prior_used_percent REAL,
			prior_observed_at TEXT,
			PRIMARY KEY (client, account_id, window_key)
		)`,
		`CREATE TABLE quota_envelopes (
			client TEXT PRIMARY KEY,
			account_id TEXT NOT NULL DEFAULT '',
			applicable INTEGER NOT NULL DEFAULT 0,
			applicable_reason TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '',
			observed_at TEXT NOT NULL DEFAULT '',
			plan TEXT NOT NULL DEFAULT '',
			plan_reason TEXT NOT NULL DEFAULT '',
			reset_allowance_reason TEXT NOT NULL DEFAULT '',
			reset_total INTEGER NOT NULL DEFAULT 0,
			reset_total_reason TEXT NOT NULL DEFAULT '',
			reset_remaining INTEGER NOT NULL DEFAULT 0,
			reset_has_remaining INTEGER NOT NULL DEFAULT 0,
			reset_credits_json TEXT NOT NULL DEFAULT '[]',
			billing_balance REAL NOT NULL DEFAULT 0,
			billing_has_balance INTEGER NOT NULL DEFAULT 0,
			failure TEXT NOT NULL DEFAULT '',
			failure_at TEXT NOT NULL DEFAULT ''
		)`,
	}},
	// backoff_until is C9's geometric-backoff state: the earliest instant a
	// background probe may run again after a run of consecutive failures.
	// Empty means no backoff in effect. A success always clears it in the same
	// write that clears failure/failure_at (gate-and-schedule task); the
	// scheduler derives the next backoff step from it and failure_at rather
	// than from a separate counter column.
	{version: 28, statements: []string{
		`ALTER TABLE quota_envelopes ADD COLUMN backoff_until TEXT NOT NULL DEFAULT ''`,
	}},
	// quota_alert_notices is C10's deduplication ledger (quota-alerts task):
	// one row per notification already delivered, keyed by client, window,
	// kind, threshold, and window instance. instance_unix is the window's
	// resets_at for a threshold notice and its observed_reset_at for a reset
	// notice, in epoch seconds, so instance tolerance and pruning are plain
	// integer comparisons. It holds no account identifier and no quota figure.
	{version: 29, apply: ensureQuotaAlertNotices},
	// failure_observed_at is the real instant of the most recent failed probe
	// attempt, independent of failure_at/backoff_until (wire-and-cli task,
	// WC-R2-F1). recordFailure writes it on every failure, manual or
	// background, unlike failure_at, which a manual failure leaves untouched
	// to protect the backoff chain's derived step (GS-R3-F1). A success
	// clears it in the same write that clears failure/failure_at.
	{version: 30, statements: []string{
		`ALTER TABLE quota_envelopes ADD COLUMN failure_observed_at TEXT NOT NULL DEFAULT ''`,
	}},
	{version: 31, apply: initializeServingStorage},
	{version: 32, apply: initializeUsagePartitions},
	// Migration 33 adds sanitized OTel observations, the journal cursor and
	// receiver coverage. It changes no canonical usage fact.
	{version: 33, apply: initializeTelemetryStorage},
	// Migration 34 adds session-origin preferences, overrides, receipts and
	// derived classifications (auxiliary-session-classification). It changes
	// no canonical usage fact.
	{version: 34, apply: initializeSessionOriginStorage},
	// Migration 35 adds the source thread identity that keeps a child thread's
	// JSONL facts from also being counted from OTel, and admits default_work as
	// a stored classification reason (otel-version-tolerant-metering). It
	// changes no canonical usage fact.
	{version: 35, apply: applySourceThreadsAndDefaultWork},
	{version: QuotaIdentitySchemaVersion, apply: migrateQuotaIdentity},
	{version: PricingFactsSchemaVersion, statements: []string{
		`CREATE TABLE price_rule_sets (
			catalog_version TEXT NOT NULL PRIMARY KEY REFERENCES price_catalogs(version) ON DELETE CASCADE,
			rules_json TEXT NOT NULL
		)`,
		`CREATE TABLE usage_request_facts (
			event_key TEXT NOT NULL PRIMARY KEY REFERENCES usage_events(event_key) ON DELETE CASCADE,
			facts_json TEXT NOT NULL
		)`,
	}, apply: initializePricingFacts},
	{version: QuotaSessionSamplesSchemaVersion, apply: applyQuotaSessionSamples},
	{version: ClaudeLocalQuotaSchemaVersion, statements: []string{
		`ALTER TABLE quota_windows_v2 ADD COLUMN account_evidence INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE quota_envelopes_v2 ADD COLUMN usage_attempted_at TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE quota_envelopes_v2 ADD COLUMN usage_unchanged_runs INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE quota_envelopes_v2 ADD COLUMN usage_interval_seconds INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE quota_identities ADD COLUMN identity_source TEXT NOT NULL DEFAULT ''`,
		// A database migrated by some development builds lacks the index of
		// version 26, and classification then scans every tool call per turn.
		`CREATE INDEX IF NOT EXISTS usage_tool_calls_turn ON usage_tool_calls(client,session_id,turn_index)`,
	}},
	{version: AntigravitySchemaVersion, statements: []string{antigravityQuotaSQL}},
	{version: AntigravityProofSchemaVersion, statements: []string{
		`ALTER TABLE usage_source_files ADD COLUMN antigravity_proof BLOB`,
	}},
	{version: SourceRowIdentitySchemaVersion, statements: append(sourceRowIdentityStatements,
		`DROP TRIGGER IF EXISTS telemetry_jsonl_retracts_otel`), apply: backfillSourceRowIdentity},
	{version: IncrementalIngestSchemaVersion, apply: migrateIncrementalIngest},
	// The Claude request index starts empty: a stored event carries no request
	// ID, so only a new read of its source can supply one. A request is kept as
	// a SHA-256 digest beside the event that counts it. A listed source was read
	// from its start by a build that records requests.
	{version: ClaudeRequestIndexSchemaVersion, statements: []string{
		`CREATE TABLE usage_claude_requests (
			session_id TEXT NOT NULL CHECK(session_id<>''),
			request_digest TEXT NOT NULL CHECK(length(request_digest)=64),
			owner TEXT NOT NULL CHECK(owner IN ('assistant','compact')),
			event_key TEXT NOT NULL CHECK(event_key<>''),
			corrections_json TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(corrections_json) AND json_type(corrections_json)='array'),
			PRIMARY KEY(session_id,request_digest)
		) WITHOUT ROWID`,
		`CREATE TABLE usage_claude_request_sources (path TEXT NOT NULL PRIMARY KEY CHECK(path<>'')) WITHOUT ROWID`,
	}},
	{version: LogicalRecordPagesSchemaVersion, statements: logicalRecordPagesStatements, apply: migrateLogicalRecordPages},
	{version: QuotaRetentionSchemaVersion, statements: []string{
		`ALTER TABLE quota_windows_v2 ADD COLUMN presentation_evidence TEXT`,
		`ALTER TABLE quota_windows_v2 ADD COLUMN expected_update_at TEXT`,
		`ALTER TABLE quota_windows_v2 ADD COLUMN effective_interval_seconds INTEGER CHECK (
            (expected_update_at IS NULL AND effective_interval_seconds IS NULL) OR
            (expected_update_at IS NOT NULL AND effective_interval_seconds IS NOT NULL AND effective_interval_seconds > 0))`,
		`ALTER TABLE quota_envelopes_v2 ADD COLUMN rejected_through_seq INTEGER NOT NULL DEFAULT 0`,
		`CREATE TABLE quota_display_state (
            client TEXT PRIMARY KEY, epoch INTEGER NOT NULL,
            generation INTEGER NOT NULL, successor_generation INTEGER NOT NULL,
            baseline_correlation TEXT NOT NULL, baseline_key_id TEXT NOT NULL,
            suspended_windows TEXT, rejected_caches TEXT NOT NULL DEFAULT '[]'
        )`,
	}},
}

const createQuotaAlertNotices = `CREATE TABLE quota_alert_notices (
	client TEXT NOT NULL,
	window_key TEXT NOT NULL,
	kind TEXT NOT NULL,
	threshold REAL NOT NULL DEFAULT 0,
	instance_unix INTEGER NOT NULL,
	notified_at TEXT NOT NULL,
	PRIMARY KEY (client, window_key, kind, threshold, instance_unix)
)`

// migrateQuotaIdentity replaces the old table names so even an already-open
// older writer cannot bypass the new generation protocol.
func migrateQuotaIdentity(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`CREATE TABLE quota_windows_v2 (
			client TEXT NOT NULL,
			account_id TEXT NOT NULL DEFAULT '',
			window_key TEXT NOT NULL,
			source TEXT NOT NULL,
			observed_at TEXT NOT NULL,
			vendor_order INTEGER NOT NULL DEFAULT 0,
			window_minutes INTEGER NOT NULL DEFAULT 0,
			window_minutes_reason TEXT NOT NULL DEFAULT '',
			label TEXT NOT NULL DEFAULT '',
			used_percent REAL NOT NULL,
			resets_at TEXT NOT NULL,
			observed_reset_at TEXT NOT NULL DEFAULT '',
			prior_used_percent REAL,
			prior_observed_at TEXT,
			context_generation INTEGER NOT NULL DEFAULT 0,
			cycle_seq INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (client, account_id, window_key)
		)`,
		`INSERT INTO quota_windows_v2 (client, account_id, window_key, source, observed_at, vendor_order, window_minutes, window_minutes_reason, label, used_percent, resets_at, observed_reset_at, prior_used_percent, prior_observed_at)
			SELECT client, account_id, window_key, source, observed_at, vendor_order, window_minutes, window_minutes_reason, label, used_percent, resets_at, observed_reset_at, prior_used_percent, prior_observed_at FROM quota_windows`,
		`DROP TABLE quota_windows`,
		`CREATE TABLE quota_envelopes_v2 (
			client TEXT PRIMARY KEY,
			account_id TEXT NOT NULL DEFAULT '',
			applicable INTEGER NOT NULL DEFAULT 0,
			applicable_reason TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '',
			observed_at TEXT NOT NULL DEFAULT '',
			plan TEXT NOT NULL DEFAULT '',
			plan_reason TEXT NOT NULL DEFAULT '',
			reset_allowance_reason TEXT NOT NULL DEFAULT '',
			reset_total INTEGER NOT NULL DEFAULT 0,
			reset_total_reason TEXT NOT NULL DEFAULT '',
			reset_remaining INTEGER NOT NULL DEFAULT 0,
			reset_has_remaining INTEGER NOT NULL DEFAULT 0,
			reset_credits_json TEXT NOT NULL DEFAULT '[]',
			billing_balance REAL NOT NULL DEFAULT 0,
			billing_has_balance INTEGER NOT NULL DEFAULT 0,
			failure TEXT NOT NULL DEFAULT '',
			failure_at TEXT NOT NULL DEFAULT '',
			backoff_until TEXT NOT NULL DEFAULT '',
			failure_observed_at TEXT NOT NULL DEFAULT '',
			failure_detail TEXT NOT NULL DEFAULT '',
			cycle_seq INTEGER NOT NULL DEFAULT 0,
			context_generation INTEGER NOT NULL DEFAULT 0,
			invalidated_at TEXT NOT NULL DEFAULT '',
			invalidated_reason TEXT NOT NULL DEFAULT '',
			capture_gate TEXT NOT NULL DEFAULT 'open_initial' CHECK(capture_gate IN ('open_initial','blocked','open')),
			confirmed_generation INTEGER NOT NULL DEFAULT -1,
			capture_open_boot TEXT NOT NULL DEFAULT '',
			capture_open_mono INTEGER NOT NULL DEFAULT 0,
			plan_unsafe INTEGER NOT NULL DEFAULT 0 CHECK(plan_unsafe IN (0,1))
		)`,
		`INSERT INTO quota_envelopes_v2 (
            client, account_id, applicable, applicable_reason, source, observed_at, plan, plan_reason,
            reset_allowance_reason, reset_total, reset_total_reason, reset_remaining, reset_has_remaining,
            reset_credits_json, billing_balance, billing_has_balance, failure, failure_at, backoff_until,
            failure_observed_at, plan_unsafe
        )
        SELECT client, account_id, applicable, applicable_reason, source, observed_at,
            CASE WHEN rejected THEN '' ELSE plan END,
            CASE WHEN rejected THEN 'not_reported' ELSE plan_reason END,
            reset_allowance_reason, reset_total, reset_total_reason, reset_remaining, reset_has_remaining,
            reset_credits_json, billing_balance, billing_has_balance, failure, failure_at, backoff_until,
            failure_observed_at, rejected
        FROM (SELECT *, (client='codex' AND plan<>'' AND (
            length(plan)>32 OR instr(plan,char(0))>0 OR
            plan NOT GLOB '[A-Za-z0-9]*' OR plan GLOB '*[^A-Za-z0-9._-]*'
        )) AS rejected FROM quota_envelopes)`,
		`DROP TABLE quota_envelopes`,
		`CREATE TABLE quota_alert_notices_v2 (
			client TEXT NOT NULL,
			window_key TEXT NOT NULL,
			kind TEXT NOT NULL,
			threshold REAL NOT NULL DEFAULT 0,
			instance_unix INTEGER NOT NULL,
			notified_at TEXT NOT NULL,
			context_generation INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (client, window_key, kind, threshold, instance_unix, context_generation)
		)`,
		`INSERT INTO quota_alert_notices_v2 (client, window_key, kind, threshold, instance_unix, notified_at)
			SELECT client, window_key, kind, threshold, instance_unix, notified_at FROM quota_alert_notices`,
		`DROP TABLE quota_alert_notices`,
		`CREATE TABLE quota_cycle (singleton INTEGER PRIMARY KEY CHECK(singleton=1), seq INTEGER NOT NULL DEFAULT 0, revalidate_seq INTEGER NOT NULL DEFAULT 0)`,
		`INSERT INTO quota_cycle(singleton) VALUES (1)`,
		`CREATE TABLE quota_projection_revision (singleton INTEGER PRIMARY KEY CHECK(singleton=1), revision INTEGER NOT NULL DEFAULT 0)`,
		`INSERT INTO quota_projection_revision(singleton) VALUES (1)`,
		`CREATE TABLE quota_identities (
            client TEXT PRIMARY KEY,
            attempt_cycle_seq INTEGER NOT NULL DEFAULT 0,
            attempted_at TEXT NOT NULL DEFAULT '',
            attempt_failure TEXT NOT NULL DEFAULT '',
            failure_cycle_seq INTEGER NOT NULL DEFAULT 0,
            backoff_base_at TEXT NOT NULL DEFAULT '',
            backoff_until TEXT NOT NULL DEFAULT '',
            success_cycle_seq INTEGER NOT NULL DEFAULT 0,
            success_state TEXT NOT NULL DEFAULT '',
            success_observed_at TEXT NOT NULL DEFAULT '',
            account_kind TEXT NOT NULL DEFAULT '',
            email_masked TEXT NOT NULL DEFAULT '',
            org_kind TEXT NOT NULL DEFAULT '',
            org_name TEXT NOT NULL DEFAULT '',
            plan_sources_json TEXT NOT NULL DEFAULT '',
            baseline_kind TEXT NOT NULL DEFAULT '',
            baseline_correlation TEXT NOT NULL DEFAULT '',
            baseline_key_id TEXT NOT NULL DEFAULT '',
            baseline_observed_at TEXT NOT NULL DEFAULT '',
            association TEXT NOT NULL DEFAULT '',
            association_cycle_seq INTEGER NOT NULL DEFAULT 0
        )`,
		`CREATE TRIGGER quota_revalidate_selection_insert AFTER INSERT ON provider_selections
        BEGIN UPDATE quota_cycle SET revalidate_seq=seq WHERE singleton=1; END`,
		`CREATE TRIGGER quota_revalidate_selection_update AFTER UPDATE ON provider_selections
        BEGIN UPDATE quota_cycle SET revalidate_seq=seq WHERE singleton=1; END`,
		`CREATE TRIGGER quota_revalidate_setting_insert AFTER INSERT ON settings
        WHEN NEW.key IN ('quota.probe','quota.probe.clients')
        BEGIN UPDATE quota_cycle SET revalidate_seq=seq WHERE singleton=1; END`,
		`CREATE TRIGGER quota_revalidate_setting_update AFTER UPDATE ON settings
        WHEN NEW.key IN ('quota.probe','quota.probe.clients') AND OLD.value IS NOT NEW.value
        BEGIN UPDATE quota_cycle SET revalidate_seq=seq WHERE singleton=1; END`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if err := installServingRevisionTriggers(ctx, tx, []string{"quota_envelopes_v2", "quota_identities"}); err != nil {
		return err
	}
	for _, table := range []string{"quota_windows_v2", "quota_envelopes_v2", "quota_identities", "settings", "provider_selections", "usage_session_observations"} {
		for _, operation := range []string{"INSERT", "UPDATE", "DELETE"} {
			statement := fmt.Sprintf("CREATE TRIGGER quota_revision_%s_%s AFTER %s ON %s BEGIN UPDATE quota_projection_revision SET revision=revision+1 WHERE singleton=1; END", table, operation, operation, table)
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
	}
	return nil
}

type quotaAlertNoticeColumn struct {
	name         string
	typeName     string
	notNull      int
	defaultValue string
	primaryKey   int
}

var quotaAlertNoticeColumns = []quotaAlertNoticeColumn{
	{name: "client", typeName: "TEXT", notNull: 1, primaryKey: 1},
	{name: "window_key", typeName: "TEXT", notNull: 1, primaryKey: 2},
	{name: "kind", typeName: "TEXT", notNull: 1, primaryKey: 3},
	{name: "threshold", typeName: "REAL", notNull: 1, defaultValue: "0", primaryKey: 4},
	{name: "instance_unix", typeName: "INTEGER", notNull: 1, primaryKey: 5},
	{name: "notified_at", typeName: "TEXT", notNull: 1},
}

var errIncompatibleQuotaAlertNoticesSchema = errors.New("existing quota_alert_notices schema is incompatible")

// ensureQuotaAlertNotices accepts the exact table created by the unshipped
// subscription-quota branch when that branch still called it schema 26. The
// assembled v0.6.0 line renumbered the same table to 29 after other migrations
// had claimed 24-26. Only the exact old shape is safe to adopt; another object
// or column layout remains an unknown schema and must fail closed.
func ensureQuotaAlertNotices(ctx context.Context, tx *sql.Tx) error {
	var objectType string
	var schemaSQL sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT type,sql FROM sqlite_master WHERE name='quota_alert_notices'`).Scan(&objectType, &schemaSQL)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, createQuotaAlertNotices)
		return err
	}
	if err != nil {
		return err
	}
	if objectType != "table" || !schemaSQL.Valid || normalizeSQLiteSchema(schemaSQL.String) != normalizeSQLiteSchema(createQuotaAlertNotices) {
		return errIncompatibleQuotaAlertNoticesSchema
	}

	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(quota_alert_notices)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	actual := make([]quotaAlertNoticeColumn, 0, len(quotaAlertNoticeColumns))
	for rows.Next() {
		var cid int
		var column quotaAlertNoticeColumn
		var defaultValue sql.NullString
		if err = rows.Scan(&cid, &column.name, &column.typeName, &column.notNull, &defaultValue, &column.primaryKey); err != nil {
			return err
		}
		if cid != len(actual) {
			return errIncompatibleQuotaAlertNoticesSchema
		}
		if defaultValue.Valid {
			column.defaultValue = defaultValue.String
		}
		actual = append(actual, column)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(actual) != len(quotaAlertNoticeColumns) {
		return errIncompatibleQuotaAlertNoticesSchema
	}
	for index := range quotaAlertNoticeColumns {
		if actual[index] != quotaAlertNoticeColumns[index] {
			return errIncompatibleQuotaAlertNoticesSchema
		}
	}
	return nil
}

func normalizeSQLiteSchema(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

var derivedSnapshotGenerationTables = []string{
	"providers", "provider_clients", "provider_selections", "provider_credentials", "provider_credential_clients",
	"usage_source_files", "usage_sessions", "usage_events", "usage_runs", "usage_run_bindings",
	"price_catalogs", "model_prices", "usage_tool_calls", "usage_tool_files", "usage_session_routes",
	"usage_session_observations", "usage_work_signals",
}

func initializeDerivedSnapshotGeneration(ctx context.Context, tx *sql.Tx) error {
	epoch, err := generateGenerationEpoch()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO derived_snapshot_generation(singleton,epoch,revision,dirty) VALUES (1,?,0,1)`, epoch); err != nil {
		return err
	}
	return installDerivedSnapshotGenerationTriggers(ctx, tx, derivedSnapshotGenerationTables...)
}

func installDerivedSnapshotGenerationTriggers(ctx context.Context, tx *sql.Tx, tables ...string) error {
	for _, table := range tables {
		for _, operation := range []struct {
			name  string
			event string
		}{
			{name: "insert", event: "INSERT"},
			{name: "update", event: "UPDATE"},
			{name: "delete", event: "DELETE"},
		} {
			statement := fmt.Sprintf(`CREATE TRIGGER derived_snapshot_generation_%s_%s
AFTER %s ON %s
WHEN (SELECT dirty FROM derived_snapshot_generation WHERE singleton=1)=0
BEGIN
  UPDATE derived_snapshot_generation SET revision=revision+1,dirty=1 WHERE singleton=1 AND dirty=0;
END`, table, operation.name, operation.event, table)
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
	}
	return nil
}

func initializePricingFacts(ctx context.Context, tx *sql.Tx) error {
	tables := []string{"price_rule_sets", "usage_request_facts"}
	if err := installDerivedSnapshotGenerationTriggers(ctx, tx, tables...); err != nil {
		return err
	}
	if err := installServingRevisionTriggers(ctx, tx, tables); err != nil {
		return err
	}
	const invalidatePricing = `UPDATE usage_derived_metadata SET revision=revision+1 WHERE singleton=1;
INSERT INTO usage_derived_invalidations(kind,client,key) VALUES('global','','') ON CONFLICT(kind,client,key) DO NOTHING;`
	for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
		if err := installUsagePartitionTrigger(ctx, tx, "price_rule_sets", op, "", invalidatePricing); err != nil {
			return err
		}
		alias := "NEW"
		if op == "DELETE" {
			alias = "OLD"
		}
		if err := installUsagePartitionTrigger(ctx, tx, "usage_request_facts", op, "", requestFactsPartitions(alias)); err != nil {
			return err
		}
	}
	// Dirty retained partitions immediately as part of the upgrade. A fresh
	// core has no prior projection and needs no pending global marker.
	_, err := tx.ExecContext(ctx, `UPDATE usage_derived_metadata SET revision=revision+1
WHERE singleton=1 AND EXISTS (SELECT 1 FROM usage_derived_partitions);
UPDATE usage_derived_partitions SET revision=revision+1,dirty=1 WHERE dirty=0;`)
	return err
}

// requestFactsPartitions is the trigger body that invalidates the partition of
// the event a fact row belongs to.
func requestFactsPartitions(alias string) string {
	return `UPDATE usage_derived_partitions SET revision=revision+1,dirty=1 WHERE dirty=0
AND (client,model,day) IN (SELECT client,model,substr(event_at,1,10) FROM usage_events WHERE event_key=` + alias + `.event_key);`
}

func normalizeUsageEventTimes(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT event_key,event_at FROM usage_events`)
	if err != nil {
		return err
	}
	type update struct{ key, at string }
	var updates []update
	for rows.Next() {
		var key, raw string
		if err = rows.Scan(&key, &raw); err != nil {
			rows.Close()
			return err
		}
		at, parseErr := time.Parse(time.RFC3339Nano, raw)
		if parseErr != nil {
			rows.Close()
			return fmt.Errorf("usage event %q has invalid timestamp: %w", key, parseErr)
		}
		canonical := at.UTC().Format(time.RFC3339Nano)
		if canonical != raw {
			updates = append(updates, update{key: key, at: canonical})
		}
	}
	if err = rows.Close(); err != nil {
		return err
	}
	for _, item := range updates {
		if _, err = tx.ExecContext(ctx, `UPDATE usage_events SET event_at=? WHERE event_key=?`, item.at, item.key); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE usage_sessions SET
		first_at=(SELECT MIN(e.event_at) FROM usage_events e WHERE e.client=usage_sessions.client AND e.session_id=usage_sessions.session_id),
		last_at=(SELECT MAX(e.event_at) FROM usage_events e WHERE e.client=usage_sessions.client AND e.session_id=usage_sessions.session_id)
		WHERE EXISTS (SELECT 1 FROM usage_events e WHERE e.client=usage_sessions.client AND e.session_id=usage_sessions.session_id)`)
	return err
}

func backfillCredentialMetadata(ctx context.Context, tx *sql.Tx) error {
	type credentialMetadata struct {
		id             int64
		providerName   string
		credentialName string
		endpoint       string
		multiplier     string
		codex          bool
	}
	rows, err := tx.QueryContext(ctx, `SELECT pc.id,p.name,pc.name,p.endpoint,p.multiplier,EXISTS(SELECT 1 FROM provider_credential_clients pcc WHERE pcc.credential_id=pc.id AND pcc.client='codex') FROM provider_credentials pc JOIN providers p ON p.id=pc.provider_id ORDER BY pc.id`)
	if err != nil {
		return err
	}
	var credentials []credentialMetadata
	for rows.Next() {
		var item credentialMetadata
		if err = rows.Scan(&item.id, &item.providerName, &item.credentialName, &item.endpoint, &item.multiplier, &item.codex); err != nil {
			rows.Close()
			return err
		}
		credentials = append(credentials, item)
	}
	if err = rows.Close(); err != nil {
		return err
	}
	for _, item := range credentials {
		reference, normalizeErr := providermeta.CredentialReference(item.providerName, item.credentialName)
		if normalizeErr != nil {
			return normalizeErr
		}
		endpoint, normalizeErr := providermeta.NormalizeEndpoint(item.endpoint, item.codex)
		if normalizeErr != nil {
			return normalizeErr
		}
		multiplier, normalizeErr := providermeta.NormalizeMultiplier(item.multiplier)
		if normalizeErr != nil {
			return normalizeErr
		}
		if _, err = tx.ExecContext(ctx, `UPDATE provider_credentials SET logical_ref=?,endpoint=?,multiplier=? WHERE id=?`, reference, endpoint, multiplier, item.id); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `CREATE UNIQUE INDEX provider_credentials_logical_ref ON provider_credentials(logical_ref)`)
	return err
}

func migrate(ctx context.Context, db *sql.DB, ordered []migration) error {
	fresh, err := schemaMetadataIsFresh(ctx, db)
	if err != nil {
		return err
	}
	if fresh {
		return bootstrapAndMigrate(ctx, db, ordered)
	}
	version, err := coreProofSchema(ctx, db)
	if err != nil {
		return err
	}
	for _, migration := range ordered {
		if migration.version <= version {
			continue
		}
		if migration.version != version+1 {
			return fmt.Errorf("migration sequence skips version %d", version+1)
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		for _, statement := range migration.statements {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("migration %d: %w", migration.version, err)
			}
		}
		if migration.apply != nil {
			if err := migration.apply(ctx, tx); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("migration %d: %w", migration.version, err)
			}
		}
		if migration.version == IncrementalIngestSchemaVersion {
			if err := noteSessionUpgrade(ctx, tx); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("migration %d: %w", migration.version, err)
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE schema_metadata SET version = ?", migration.version); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d: %w", migration.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("migration %d: %w", migration.version, err)
		}
		version = migration.version
	}
	return nil
}

func checkSchemaAhead(version, supported int) error {
	if version > supported {
		return &SchemaAhead{Stored: version, Supported: supported}
	}
	return nil
}

func schemaMetadataIsFresh(ctx context.Context, db *sql.DB) (bool, error) {
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_metadata'").Scan(&count); err != nil {
		return false, err
	}
	if count == 1 {
		return false, nil
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'table'").Scan(&count); err != nil {
		return false, err
	}
	if count != 0 {
		return false, fmt.Errorf("%w: missing schema metadata", ErrUnknownSchema)
	}
	return true, nil
}

func bootstrapAndMigrate(ctx context.Context, db *sql.DB, ordered []migration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "CREATE TABLE schema_metadata (singleton INTEGER PRIMARY KEY CHECK(singleton = 1), version INTEGER NOT NULL CHECK(version >= 0)); INSERT INTO schema_metadata(singleton, version) VALUES (1, 0)"); err != nil {
		_ = tx.Rollback()
		return err
	}
	version := 0
	for _, migration := range ordered {
		if migration.version != version+1 {
			_ = tx.Rollback()
			return fmt.Errorf("migration sequence skips version %d", version+1)
		}
		for _, statement := range migration.statements {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("migration %d: %w", migration.version, err)
			}
		}
		if migration.apply != nil {
			if err := migration.apply(ctx, tx); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("migration %d: %w", migration.version, err)
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE schema_metadata SET version = ?", migration.version); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d: %w", migration.version, err)
		}
		version = migration.version
	}
	// A session index can be older than the core that is created beside it.
	if version >= IncrementalIngestSchemaVersion {
		if err := noteSessionUpgrade(ctx, tx); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func schemaVersion(ctx context.Context, db *sql.DB) (int, error) {
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM schema_metadata").Scan(&count); err != nil {
		return 0, err
	}
	if count != 1 {
		return 0, fmt.Errorf("%w: expected one schema version row, found %d", ErrUnknownSchema, count)
	}
	var version int
	err := db.QueryRowContext(ctx, "SELECT version FROM schema_metadata").Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: missing version row", ErrUnknownSchema)
	}
	return version, err
}
