// health-recovery's prototype contract is shared by the menu-bar and CLI
// surfaces. Keep stable resource/reason/action tokens here so the specimens
// cannot drift while still looking individually plausible.
import { PRICE_HEALTH_ROWS, priceDoctorJson, priceDoctorText } from "./priceFreshnessHealth.js";

const PRICE_HEALTH_STATES = Object.keys(PRICE_HEALTH_ROWS);

const source = (resource, reason, count) => ({
  name: "source", code: "source_unreadable", status: "warning", resource, reason, count,
});
const format = "source_format_unrecognized";
const sourceCases = {
  sourceFormat: [source("codex_active", format, 3)],
  sourceMixed: [source("codex_archive", format, 2), source("codex_archive", "rollout_invalid", 1)],
  sourceFallback: [source("transcript", format, 1), source("claude_project", "source_unreadable", 2)],
};

export const HEALTH_RECOVERY_STATES = [
  "baseline",
  ...Object.keys(sourceCases),
  "stateLive",
  "scanLive",
  "legacy",
  "ownerUnknown",
  "extensionStale",
  "discoveryFailed",
  "syncIncomplete",
  "combined",
  // codex-auto-review-pricing（B1）：价目表时效。行由 priceFreshnessHealth.js 的同一规则生成；只点小点，不出横条。
  ...PRICE_HEALTH_STATES,
];

// 这些状态是警告或正常，但没有要用户立刻处理的事，所以不出横条，只在页脚健康图标上点小点。
export const HEALTH_DOT_ONLY = ["stateLive", "scanLive", ...Object.keys(sourceCases), ...PRICE_HEALTH_STATES];

const healthyChecks = [
  { name: "state_permissions", status: "ok" },
  { name: "database", status: "ok" },
];

const stateLive = {
  name: "state_lock",
  status: "warning",
  code: "lock_live",
  resource: "state",
  reason: "lock_live",
  action_kind: "retry",
};

const extensionStale = {
  name: "extensions",
  status: "warning",
  code: "extension_stale_inventory",
  resource: "extension_inventory",
  reason: "extension_stale_inventory",
  action_kind: "synchronize_inventory",
  recovery_command: "agentdeck extension scan",
  count: 1,
};

function health(checks) {
  const problems = checks.filter((check) => check.status !== "ok");
  return {
    available: true,
    status: problems.some((check) => check.status === "failed") ? "unhealthy" : "warning",
    healthy: problems.length === 0,
    problems: problems.length,
    warnings: problems.filter((check) => check.status === "warning").length,
    errors: problems.filter((check) => check.status === "failed").length,
    checks: [...healthyChecks, ...checks],
  };
}

export const HEALTH_RECOVERY = {
  ...Object.fromEntries(Object.entries(sourceCases).map(([id, rows]) => [id, health(rows)])),
  stateLive: health([stateLive]),
  scanLive: health([
    {
      name: "scan_lock",
      status: "warning",
      code: "lock_live",
      resource: "scan",
      reason: "lock_live",
      action_kind: "retry",
    },
  ]),
  legacy: health([
    {
      name: "state_lock",
      status: "warning",
      code: "lock_legacy",
      resource: "state",
      reason: "lock_legacy",
      action_kind: "manual_prerequisite",
      copy_kind: "manual_prerequisite",
    },
  ]),
  ownerUnknown: health([
    {
      name: "scan_lock",
      status: "warning",
      code: "lock_owner_unknown",
      resource: "scan",
      reason: "lock_owner_unknown",
      action_kind: null,
    },
  ]),
  extensionStale: health([extensionStale]),
  discoveryFailed: health([
    {
      name: "extensions",
      status: "warning",
      code: "extension_discovery_failed",
      resource: "extension_inventory",
      reason: "extension_discovery_failed",
      action_kind: "manual_prerequisite",
    },
  ]),
  syncIncomplete: health([
    {
      name: "extensions",
      status: "failed",
      code: "extension_fingerprint_update_failed",
      resource: "extension_inventory",
      reason: "extension_fingerprint_update_failed",
      action_kind: "diagnose",
      diagnostic_command: "agentdeck extension doctor",
      inventory_committed: true,
    },
  ]),
  combined: health([stateLive, extensionStale]),
  // 全部正常时 doctor 的汇总状态是 healthy；共享 health() 只为有问题的状态设计，这里按行的状态改正。
  ...Object.fromEntries(Object.entries(PRICE_HEALTH_ROWS).map(([state, row]) => [state, row.status === "ok" ? { ...health([row]), status: "healthy" } : health([row])])),
};

const jsonEnvelope = (command, details, message) => JSON.stringify({
  schema_version: 1,
  command,
  data: null,
  warnings: [],
  partial: false,
  error: details ? { code: details.code, message, details: details.details } : null,
}, null, 2);

export const CLI_HEALTH_RECOVERY = {
  ...Object.fromEntries(Object.entries(sourceCases).map(([id, checks]) => [id, {
    command: "agentdeck doctor",
    text: checks.map(c => `source: warning (${c.code}; count=${c.count}; ${c.resource}; ${c.reason})`).join("\n"),
    json: JSON.stringify({ checks }, null, 2),
  }])),
  stateLive: {
    command: "agentdeck session rebuild",
    text: `state_busy: AgentDeck state is busy.\n  resource: state\n  next: Wait for the current state operation to finish, then retry this command.\n  diagnose: agentdeck doctor`,
    json: jsonEnvelope("session.rebuild", {
      code: "state_busy",
      details: { resource: "state", reason: "lock_live", action_kind: "retry", recovery_command: null },
    }, "AgentDeck state is busy."),
  },
  scanLive: {
    command: "agentdeck session rebuild",
    text: `state_busy: AgentDeck scan is busy.\n  resource: scan\n  next: Wait for the current scan to finish, then retry this command.\n  diagnose: agentdeck doctor`,
    json: jsonEnvelope("session.rebuild", {
      code: "state_busy",
      details: { resource: "scan", reason: "lock_live", action_kind: "retry", recovery_command: null },
    }, "AgentDeck scan is busy."),
  },
  legacy: {
    command: "agentdeck doctor",
    text: `state_lock: warning (lock_legacy)\n  next: Confirm that no AgentDeck process is using this state directory.\n  manual prerequisite: Remove state.lock only after that confirmation.`,
    json: JSON.stringify({ resource: "state", reason: "lock_legacy", action_kind: "manual_prerequisite", recovery_command: null }, null, 2),
  },
  ownerUnknown: {
    command: "agentdeck doctor",
    text: `scan_lock: warning (lock_owner_unknown)\n  next: Do not remove scan.lock. Stop the owning AgentDeck process through its normal lifecycle or wait and diagnose again.`,
    json: JSON.stringify({ resource: "scan", reason: "lock_owner_unknown", action_kind: null, recovery_command: null }, null, 2),
  },
  extensionStale: {
    command: "agentdeck extension doctor",
    text: `status: warning\ndiagnostics: none\nstale inventory (1):\n  - codex:mcp:user:computer-use\nduplicate ids: none\ndrifted ids: none\nmanagement anomalies: none\nnext: Synchronize AgentDeck's extension inventory with current native discovery.\nrecovery: agentdeck extension scan\neffect: Updates AgentDeck's derived extension inventory and extension scan fingerprint only; does not modify Codex or Claude configuration or installed extensions.`,
    json: JSON.stringify({ resource: "extension_inventory", reason: "extension_stale_inventory", action_kind: "synchronize_inventory", recovery_command: "agentdeck extension scan" }, null, 2),
  },
  discoveryFailed: {
    command: "agentdeck extension doctor",
    text: `status: warning\ndiagnostics (1):\n  - Native extension discovery failed.\nstale inventory: unavailable\nduplicate ids: unavailable\ndrifted ids: unavailable\nmanagement anomalies: unavailable\nnext: Resolve the discovery error, then run agentdeck extension doctor again.`,
    json: JSON.stringify({ resource: "extension_inventory", reason: "extension_discovery_failed", action_kind: "manual_prerequisite", recovery_command: null }, null, 2),
  },
  syncIncomplete: {
    command: "agentdeck extension scan",
    text: `extension_sync_incomplete: AgentDeck extension inventory was updated, but its scan fingerprint was not.\n  effect: Inventory changes were committed; native client configuration was unchanged.\n  next: Verify inventory health before deciding whether to retry scan.\n  diagnose: agentdeck extension doctor`,
    json: jsonEnvelope("extension.scan", {
      code: "extension_sync_incomplete",
      details: { resource: "extension_inventory", reason: "extension_fingerprint_update_failed", action_kind: "diagnose", recovery_command: null, inventory_committed: true },
    }, "AgentDeck extension inventory was updated, but its scan fingerprint was not."),
  },
  ...Object.fromEntries(Object.entries(PRICE_HEALTH_ROWS).map(([state, row]) => [state, { command: "agentdeck doctor", text: priceDoctorText(row), json: JSON.stringify(priceDoctorJson(row), null, 2) }])),
  combined: {
    command: "agentdeck doctor --full",
    text: `status: warning\nmode: full\nwarnings: 2\nerrors: 0\nstate_lock: warning (lock_live)\n  next: Let the current state operation finish, then retry the failed command.\nextensions: warning (extension_stale_inventory; count=1)\n  recovery: agentdeck extension scan\n  effect: Updates AgentDeck's derived extension inventory and extension scan fingerprint only; does not modify native client configuration.`,
    json: JSON.stringify({ checks: [stateLive, extensionStale] }, null, 2),
  },
};
