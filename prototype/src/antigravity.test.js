import assert from "node:assert/strict";
import test from "node:test";
import { agyQuotaEntry, agyWidgetClients, agyWidgetWindows } from "./antigravity.js";
import { AGY_CLI } from "./antigravityCli.js";

const quota = (name) => JSON.parse(AGY_CLI[name].json.stdout).data.clients[0];

test("quota reports initial gates and discarded readings through different projections", () => {
  for (const [name, reason] of [["quota-api-key", "non_subscription"], ["quota-route-unknown", "route_unknown"],
    ["quota-route-conflict", "route_conflict"]]) {
    const { applicable, applicable_reason, failure, quota_context, windows } = quota(name);
    assert.deepEqual([applicable, applicable_reason, failure, quota_context, windows], [false, reason, null, null, []]);
    assert.match(AGY_CLI[name].text.stdout, /^Antigravity: not applicable,/);
  }

  for (const [name, reason] of [["quota-api-key-discarded", "non_subscription"], ["quota-signed-out-discarded", "signed_out"]]) {
    const { applicable, applicable_reason, failure, quota_context, windows } = quota(name);
    assert.deepEqual([applicable, applicable_reason, failure, quota_context.reason, windows], [true, null, null, reason, []]);
    assert.ok(Number.isFinite(Date.parse(quota_context.invalidated_at)));
    assert.equal(AGY_CLI[name].text.stdout, "Antigravity, plan not reported\n  account attribution cannot be confirmed\n");
  }
  assert.deepEqual([quota("quota-signed-out").failure, quota("quota-signed-out").quota_context], ["signed_out", null]);
  assert.equal(AGY_CLI["quota-signed-out"].text.stdout, "Antigravity: no figures, not signed in\n");
});

test("quota distinguishes measured percentages, remaining amounts, and Credits", () => {
  const blank = quota("quota-unknown-percent").windows[0];
  assert.deepEqual([blank.used_percent, blank.resets_at, blank.resets_at_reason, blank.remaining_amount],
    [null, null, "not_reported", 120]);
  assert.ok(!Object.hasOwn(blank, "remaining_amount_unit"));
  const { stdout } = AGY_CLI["quota-unknown-percent"].text;
  assert.match(stdout, /—  reset time not reported/);
  assert.doesNotMatch(stdout, /\b120\b/);
  const confirmed = quota("quota-confirmed").windows[0];
  assert.deepEqual([confirmed.used_percent, confirmed.remaining_amount], [40, null]);
  const credits = quota("quota-credits");
  assert.deepEqual([credits.credits_reported, credits.credits_source, credits.reset_allowance.remaining], [true, "antigravity_credits", 2]);
  assert.match(AGY_CLI["quota-credits"].text.stdout, /\n  reset allowance: 2 remaining\n  Credits: reported  \(via antigravity_credits\)\n$/);
});

test("quota specimens display source labels without changing wire keys", () => {
  const statusLine = "Antigravity status line";
  const manual = "Antigravity /quota";
  for (const [name, header, windows, wire] of [
    ["quota-confirmed", statusLine, [statusLine, statusLine, statusLine], "antigravity_statusline"],
    ["quota-manual", manual, [manual, statusLine, statusLine], "antigravity_quota"],
    ["quota-unknown-percent", statusLine, [statusLine], "antigravity_statusline"],
    ["quota-credits", manual, [manual, statusLine, statusLine], "antigravity_quota"],
  ]) {
    const lines = AGY_CLI[name].text.stdout.split("\n");
    assert.ok(lines[0].includes(`via ${header},`), name);
    assert.deepEqual(lines.filter(line => line.startsWith("  ") && !line.includes("Credits:"))
      .map(line => line.match(/\(via (.+)\)$/)?.[1]).filter(Boolean), windows, name);
    assert.doesNotMatch(AGY_CLI[name].text.stdout, /antigravity_(statusline|quota)/, name);
    const record = quota(name);
    assert.equal(record.source, wire, name);
    assert.deepEqual(record.windows.map(window => window.source), windows.map(label =>
      label === manual ? "antigravity_quota" : "antigravity_statusline"), name);
  }
});

test("valuation labels keep their case and cross-source windows have no assumptions or estimate", () => {
  for (const name of ["complete", "tokens-pending-start", "tokens-pending-finish", "tokens-complete", "tokens-window-unverified"]) {
    const text = AGY_CLI[name].text.stdout;
    assert.match(text, /^  Quota valuation\s/m);
    assert.doesNotMatch(text, /QUOTA VALUATION|5-HOUR WINDOW/);
  }
  const fixture = AGY_CLI["tokens-window-unverified"];
  const [window] = JSON.parse(fixture.json.stdout).data.usage.quota_valuation.windows;
  assert.deepEqual([window.reason, window.assumptions, window.estimate], ["window_unverified", [], undefined]);
  assert.match(fixture.text.stdout, /^  5-hour window\s+Window or account could not be verified$/m);
  assert.match(fixture.text.stdout, /Antigravity status line/);
  assert.match(fixture.text.stdout, /Antigravity \/quota/);
});

test("both completed point estimates disclose unknown rounding after the usage assumptions", () => {
  for (const name of ["complete", "tokens-complete"]) {
    const fixture = AGY_CLI[name];
    const { data } = JSON.parse(fixture.json.stdout);
    const valuation = name === "complete" ? data.quota_valuation : data.usage.quota_valuation;
    const [window] = valuation.windows;
    assert.equal(window.estimate.amount, "15.00");
    assert.deepEqual(window.assumptions, [
      "session_uses_sampled_account", "all_change_from_selected_usage", "reported_usage_settled", "reported_precision_unknown",
    ]);
    assert.match(fixture.text.stdout, /Reported usage has settled · Based on reported percentages · rounding unknown$/m);
  }
});

test("doctor describes Antigravity separately and keeps the legacy first recovery for mixed owners", () => {
  const agy = "agentdeck desktop quota-statusline enable --client antigravity --format json";
  for (const [name, reason, recovery] of [
    ["doctor-owner", "antigravity", agy],
    ["doctor-owner-codex", "codex,antigravity", "agentdeck usage hook setup --client codex"],
    ["doctor-owner-claude", "claude,antigravity", "agentdeck desktop quota-statusline enable --format json"],
    ["doctor-owner-claude-hook", "claude,antigravity", "agentdeck usage hook setup --client claude"],
    ["doctor-owner-mixed", "claude,codex,antigravity", "agentdeck usage hook setup --client all"],
  ]) {
    const fixture = AGY_CLI[name];
    const [check] = JSON.parse(fixture.json.stdout).data.checks;
    assert.deepEqual([check.reason, check.recovery_command], [reason, recovery]);
    assert.ok(fixture.text.stdout.includes(`  reason: ${reason}\n  next: `));
    assert.ok(fixture.text.stdout.includes("Antigravity status-line command points to another AgentDeck installation and is ignored."));
    if (reason.includes(",")) assert.ok(fixture.text.stdout.includes(`For Antigravity, use ${agy}.`));
    assert.ok(fixture.text.stdout.endsWith(`  recovery: ${recovery}\n`));
  }
});

test("sampling rejects changed accounts and blocked gates through text and JSON stderr", () => {
  for (const [name, code, message] of [
    ["account-changed", "measurement_missing", "The sampled account changed"],
    ["sample-reading-off", "probe_disabled", "Quota reading is off"],
    ["sample-not-selected", "probe_disabled", "Antigravity is not selected for quota reading"],
    ["sample-route-gate", "not_official", "A verified personal subscription route is required for quota sampling"],
  ]) {
    const { text, json } = AGY_CLI[name];
    assert.deepEqual([text.exit, json.exit, text.stdout, json.stdout], [1, 1, "", ""]);
    assert.equal(text.stderr, `${message}\n`);
    const { data, error } = JSON.parse(json.stderr);
    assert.deepEqual([data, error], [null, { code, message }]);
  }
});

test("Widget keeps vendor order when everything fits and prioritizes only when trimming", () => {
  const { windows } = agyQuotaEntry("confirmed", 1000);
  const keys = (list) => list.map(({ key }) => key);
  assert.deepEqual(keys(agyWidgetWindows(windows, 3)), ["fixture:short", "fixture:long", "fixture:flash"]);
  assert.deepEqual(keys(agyWidgetWindows(windows, 2)), ["fixture:flash", "fixture:short"]);
  assert.deepEqual(keys(agyWidgetWindows(windows, 1)), ["fixture:flash"]);
  const unknown = windows.map((window) => ({ ...window, used_percent: null }));
  assert.deepEqual(keys(agyWidgetWindows(unknown, 1)), ["fixture:short"]);
});

test("Large quota slots resolve in configured order, omitting None and duplicate clients", () => {
  assert.deepEqual(agyWidgetClients(), ["codex", "claude"]);
  assert.deepEqual(agyWidgetClients("antigravity", "codex"), ["antigravity", "codex"]);
  assert.deepEqual(agyWidgetClients("antigravity", "none"), ["antigravity"]);
  assert.deepEqual(agyWidgetClients("antigravity", "antigravity"), ["antigravity"]);
});
