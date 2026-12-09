import { AGY_FIXTURE_SESSION_ID, agyQuotaEntry } from "./antigravity.js";
import { quotaMeta } from "./data.js";
import { quotaPercent } from "./quotaPercent.js";

const iso = (seconds) => seconds == null ? null : new Date(seconds * 1000).toISOString().replace(".000Z", "Z");
const utc = (seconds) => iso(seconds).replace("T", " ").replace("Z", " UTC");
const now = quotaMeta.now;
const beforeAt = now - 120;
const afterAt = now - 60;
const session = AGY_FIXTURE_SESSION_ID;

function envelope(command, { data = null, error, warnings = [] }) {
  return JSON.stringify({ schema_version: 1, command, generated_at: iso(now), data, warnings, partial: false, ...(error && { error }) }) + "\n";
}

const stream = (command, stdout = "", stderr = "", exit = 0) => ({ command, stdout, stderr, exit });

function quotaWire(entry) {
  const identity = entry.identity ? {
    state: entry.identity.state,
    unknown_reason: null,
    freshness: entry.identity.freshness ?? "unknown",
    current_until: iso(entry.identity.current_until),
    observed_at: iso(entry.identity.observed_at),
    attempted_at: iso(entry.identity.attempted_at),
    failure: null, failure_at: null,
    source: entry.identity.source ?? null,
    email_masked: entry.identity.email_masked ?? null,
    organization_kind: null, organization_name: null,
    plan_display: entry.identity.plan_display ?? null,
    quota_association: entry.identity.quota_association ?? null,
  } : null;
  return {
    projection: null, available: true, reading: true,
    clients: [{
      ...entry,
      identity,
      observed_at: iso(entry.observed_at),
      quota_context: entry.quota_context && { invalidated_at: iso(entry.quota_context.invalidated_at), reason: entry.quota_context.reason },
      windows: entry.windows.map((window) => ({
        ...window, observed_at: iso(window.observed_at), resets_at: iso(window.resets_at),
        window_minutes_reason: window.window_minutes == null ? "not_reported" : null,
        resets_at_reason: window.resets_at_reason ?? null,
        remaining_amount: window.remaining_amount ?? null,
      })),
    }],
  };
}

function windowName(window) {
  const minutes = window.window_minutes;
  const period = minutes == null ? null : minutes % 1440 === 0 ? `${minutes / 1440}-day`
    : minutes % 60 === 0 ? `${minutes / 60}-hour` : `${minutes}-minute`;
  if (window.label && period) return `${window.label} (${period})`;
  return window.label ?? (period ? `${period} window` : "window");
}

const quotaReasons = {
  non_subscription: "Gemini API key mode", route_conflict: "non-personal subscription route",
  route_unknown: "personal subscription route could not be verified", signed_out: "not signed in",
  never_probed: "not yet observed", not_reported: "not reported", probe_failed: "probe failed",
  parse_failed: "output not recognized", probe_disabled: "quota reading is off",
};
const quotaReason = (reason) => quotaReasons[reason] ?? reason ?? "unknown";

function quotaSourceLabel(source) {
  switch (source) {
    case "antigravity_statusline": return "Antigravity status line";
    case "antigravity_quota": return "Antigravity /quota";
    default: return source;
  }
}

function quotaText(entry) {
  if (!entry.applicable) return `Antigravity: not applicable, ${quotaReason(entry.applicable_reason)}\n`;
  if (entry.failure && entry.quota_context == null && entry.windows.length === 0) {
    const attempted = entry.observed_at == null ? "" : ` (attempted ${utc(entry.observed_at)})`;
    return `Antigravity: no figures, ${quotaReason(entry.failure)}${attempted}\n`;
  }
  const header = ["Antigravity"];
  if (entry.plan ?? entry.plan_reason) header.push(`plan ${entry.plan ?? quotaReason(entry.plan_reason)}`);
  if (entry.source) header.push(`via ${quotaSourceLabel(entry.source)}`);
  if (entry.observed_at != null) header.push(`observed ${utc(entry.observed_at)}`);
  if (entry.stale) header.push("stale");
  if (entry.failure) header.push(`last ${quotaReason(entry.failure)}`);
  const rows = [header.join(", ")];
  if (!entry.attribution_confirmed) rows.push("  account attribution cannot be confirmed");
  for (const window of entry.windows) {
    const percent = window.used_percent == null ? "—" : quotaPercent(window.used_percent);
    const reset = window.resets_at == null ? "reset time not reported" : `resets ${utc(window.resets_at)}`;
    const tightest = window.key === entry.tightest_window_key ? "  tightest" : "";
    const observed = window.observed_at == null ? "" : `  (observed ${utc(window.observed_at)})`;
    const source = window.source == null ? "" : `  (via ${quotaSourceLabel(window.source)})`;
    rows.push(`  ${windowName(window).padEnd(32)} ${percent.padStart(percent.includes(".") ? 6 : 5)}  ${reset}${tightest}${observed}${source}`);
  }
  const allowance = entry.reset_allowance;
  if (allowance?.remaining != null) rows.push(`  reset allowance: ${allowance.remaining} remaining`);
  if (entry.credits_reported) rows.push(`  Credits: reported  (via ${entry.credits_source})`);
  return rows.join("\n") + "\n";
}

function quotaCase(scenario) {
  const entry = agyQuotaEntry(scenario, now);
  return {
    excerpt: true,
    text: stream("agentdeck quota", quotaText(entry)),
    json: stream("agentdeck quota --format json", envelope("quota", { data: quotaWire(entry) })),
  };
}

const reading = (used_percent, seconds, source = "antigravity_statusline") => ({ used_percent, observed_at: iso(seconds), source });

function valuation(status, crossSource = false) {
  const base = { version: 1, status,
    ...(status !== "pending_start" && { started_at: iso(beforeAt) }),
    ...(status === "complete" && { finished_at: iso(afterAt) }),
    coverage: status === "complete" ? "full" : "unknown", windows: [],
  };
  if (status === "pending_start") return base;
  const window = {
    window_key: "fixture:short", label: "5-hour window", pool: "fixture-pool", window_minutes: 300,
    before: reading(40, beforeAt),
  };
  base.windows.push(window);
  if (status === "pending_finish") {
    window.assumptions = [];
    window.reason = "measurement_in_progress";
  } else {
    window.after = reading(46, afterAt, crossSource ? "antigravity_quota" : "antigravity_statusline");
    if (crossSource) {
      window.assumptions = [];
      window.reason = "window_unverified";
    } else {
      window.observed_delta_pp = 6;
      window.estimate = { currency: "USD", amount: "15.00", basis_amount: "0.90" };
      window.assumptions = ["session_uses_sampled_account", "all_change_from_selected_usage", "reported_usage_settled", "reported_precision_unknown"];
    }
  }
  return base;
}

const field = (label, text) => label.length > 16
  ? `  ${label}\n    ${text}\n`
  : `  ${label.padEnd(16)}  ${text}\n`;
const waiting = { pending_start: "Waiting for a start reading", pending_finish: "Waiting for a finish reading" };

function valuationText(value) {
  let text = field("Quota valuation", waiting[value.status] ?? "Measurement complete");
  const window = value.windows[0];
  if (!window) return text;
  const summary = window.reason === "window_unverified" ? "Window or account could not be verified"
    : window.reason === "measurement_in_progress" ? "Waiting for finish"
      : "6 pp observed · about USD 15 if this session used all of it";
  text += field(window.label, summary);
  text += value.finished_at ? field("Measured interval", `${utc(beforeAt)} – ${utc(afterAt)}`) : field("Measurement start", utc(beforeAt));
  for (const marker of ["before", "after"]) {
    const obs = window[marker];
    if (!obs) continue;
    const label = obs.source === "antigravity_quota" ? "Antigravity /quota" : "Antigravity status line";
    text += `  ${window.label} ${marker}\n    ${obs.used_percent}% used · ${utc(marker === "before" ? beforeAt : afterAt)} · ${label}\n`;
  }
  if (window.estimate) text += field(window.label + " cost", "USD 0.9");
  if (window.assumptions.length) {
    text += field(window.label + " assumptions", "Session uses the sampled account · All change came from the selected usage · Reported usage has settled · Based on reported percentages · rounding unknown");
  }
  return text;
}

function sample(action, status, text, error = null) {
  const command = `agentdeck quota sample ${action} --client antigravity --session ${session}`;
  const outputName = `quota.sample.${action}`;
  if (error) {
    return {
      text: stream(command, "", text + "\n", 1),
      json: stream(command + " --format json", "", envelope(outputName, { error: { code: error, message: text } }), 1),
    };
  }
  const data = { action, status };
  if (["active", "pending_finish", "complete"].includes(status)) data.started_at = iso(beforeAt);
  if (status === "complete") {
    data.finished_at = iso(afterAt);
    data.quota_valuation = valuation("complete");
  }
  return {
    text: stream(command, text + "\n" + (data.quota_valuation ? valuationText(data.quota_valuation) : "")),
    json: stream(command + " --format json", envelope(outputName, { data })),
  };
}

function tokens(status, crossSource = false) {
  const command = `agentdeck session show ${session} --client antigravity --tokens`;
  const value = valuation(status, crossSource);
  return {
    excerpt: true,
    text: stream(command, valuationText(value)),
    json: stream(command + " --format json", envelope("session.show", { data: { usage: { quota_valuation: value } } })),
  };
}

function refresh(reason = null, conflict = false) {
  const command = "agentdeck desktop quota-refresh --format json --manual";
  const outputName = "desktop.quota-refresh";
  return conflict ? {
    json: stream(command + " --local-only", "", envelope(outputName, { error: {
      code: "invalid_argument", message: "desktop quota-refresh: --local-only and --manual cannot be combined",
    } }), 2),
  } : {
    json: stream(command, envelope(outputName, { data: { gate_reasons: { antigravity: reason, claude: null, codex: null }, alerts: [] } })),
  };
}

function consent(action) {
  const enabled = action === "enable";
  const command = `agentdeck desktop quota-statusline ${action} --client antigravity --format json`;
  return { json: stream(command, envelope(`desktop.quota-statusline.${action}`, { data: {
    consent: enabled, result: {
      client: "antigravity", path: "~/.gemini/antigravity-cli/settings.json",
      outcome: enabled ? "configured" : "removed",
      configuration_state: enabled ? "configured" : "absent", trust_state: "not_applicable",
    },
  } })) };
}

const agyRecovery = "agentdeck desktop quota-statusline enable --client antigravity --format json";

function ownerCase(legacyClients = [], recovery = agyRecovery) {
  const reason = [...legacyClients, "antigravity"].join(",");
  const code = "managed_command_owner_mismatch";
  const check = { name: "managed_command_owner", status: "warning", code, reason, recovery_command: recovery };
  const legacy = legacyClients.map((client) => client === "claude" ? "Claude" : "Codex").join(" and ");
  const agyNext = "Antigravity status-line command points to another AgentDeck installation and is ignored.";
  const next = legacy ? `${legacy} managed commands point to another AgentDeck program and are ignored. ${agyNext} For Antigravity, use ${agyRecovery}.` : agyNext;
  return {
    excerpt: true,
    text: stream("agentdeck doctor",
      `status: degraded\nmode: quick\nwarnings: 1\nerrors: 0\nmanaged_command_owner: warning (${code})\n  reason: ${reason}\n  next: ${next}\n  recovery: ${recovery}\n`),
    json: stream("agentdeck doctor --format json", envelope("doctor", { data: {
      mode: "quick", status: "degraded", healthy: false, checks: [check], problems: 1, warnings: 1, errors: 0,
    } })),
  };
}

export const AGY_CLI = {
  "quota-confirmed": quotaCase("confirmed"),
  "quota-manual": quotaCase("unconfirmed"),
  "quota-never-probed": quotaCase("never_probed"),
  "quota-signed-out": quotaCase("signed_out"),
  "quota-signed-out-discarded": quotaCase("signed_out_discarded"),
  "quota-api-key": quotaCase("non_subscription"),
  "quota-api-key-discarded": quotaCase("non_subscription_discarded"),
  "quota-route-conflict": quotaCase("route_conflict"),
  "quota-route-unknown": quotaCase("route_unknown"),
  "quota-unknown-percent": quotaCase("unknown_percent"),
  "quota-credits": quotaCase("credits"),
  manual: refresh(),
  "manual-signed-out": refresh("signed_out"),
  "manual-conflict": refresh(null, true),
  "statusline-enable": consent("enable"),
  "statusline-disable": consent("disable"),
  capture: { text: stream("agentdeck quota capture --client antigravity", "branch: demo · ready\n") },
  "doctor-owner": ownerCase(),
  "doctor-owner-codex": ownerCase(["codex"], "agentdeck usage hook setup --client codex"),
  "doctor-owner-claude": ownerCase(["claude"], "agentdeck desktop quota-statusline enable --format json"),
  "doctor-owner-claude-hook": ownerCase(["claude"], "agentdeck usage hook setup --client claude"),
  "doctor-owner-mixed": ownerCase(["claude", "codex"], "agentdeck usage hook setup --client all"),
  "pending-start": sample("start", "pending_start", waiting.pending_start),
  active: sample("start", "active", `Measurement started (${utc(beforeAt)})`),
  "pending-finish": sample("finish", "pending_finish", waiting.pending_finish),
  complete: sample("finish", "complete", `Measurement completed (${utc(afterAt)})`),
  missing: sample("cancel", "missing", "No active measurement for this session"),
  cancel: sample("cancel", "missing", "Measurement cleared"),
  unsettled: sample("finish", null, "Usage is still settling", "unsettled"),
  "measurement-conflict": sample("start", null, "Another measurement is active", "measurement_conflict"),
  "measurement-missing": sample("finish", null, "Start a measurement first", "measurement_missing"),
  "account-changed": sample("finish", null, "The sampled account changed", "measurement_missing"),
  "sample-reading-off": sample("start", null, "Quota reading is off", "probe_disabled"),
  "sample-not-selected": sample("start", null, "Antigravity is not selected for quota reading", "probe_disabled"),
  "sample-route-gate": sample("start", null, "A verified personal subscription route is required for quota sampling", "not_official"),
  "tokens-pending-start": tokens("pending_start"),
  "tokens-pending-finish": tokens("pending_finish"),
  "tokens-complete": tokens("complete"),
  "tokens-window-unverified": tokens("complete", true),
};

export function agyTranscripts() {
  return Object.entries(AGY_CLI).flatMap(([name, fixture]) =>
    ["text", "json"].filter((format) => fixture[format]).map((format) => {
      const { command, stdout, stderr, exit } = fixture[format];
      return `[${name} · ${format}${fixture.excerpt ? " · excerpt" : ""}]\n$ ${command}\nstdout\n${stdout}stderr\n${stderr}exit ${exit}\n`;
    })).join("\n");
}
