import assert from "node:assert/strict";
import test from "node:test";
import { creditStatusLabel, identityIsCurrent, identityPillPlan, isSingleValuePlan, quotaAssociationConfirmed, quotaSidePlan } from "./quotaPlan.js";

const NOW = 1000;
const known = { state: "known", name: "Claude Max 5x", short_name: "Max 5x", raw: [{ field: "a", value: "claude_max" }, { field: "b", value: "tier" }] };
const rawOne = { state: "raw_only", short_name: "plus", raw: [{ field: "planType", value: "plus" }] };
const rawTwo = { state: "raw_only", short_name: "claude_team", raw: [{ field: "a", value: "claude_team" }, { field: "b", value: "default_claude_team" }] };
const conflict = { state: "conflict", short_name: null, raw: [{ field: "a", value: "pro" }, { field: "b", value: "max_5x" }] };
const missing = (reason) => ({ state: "missing", short_name: null, raw: [], reason });

const identity = (overrides = {}) => ({
  state: "identified",
  freshness: "current",
  current_until: NOW + 60,
  quota_association: "confirmed",
  plan_display: known,
  ...overrides,
});
const entry = (overrides = {}, side = null) => ({ plan_display: side, plan: null, plan_reason: "not_reported", windows: [{ window_minutes: 300 }], identity: identity(overrides) });

test("rule 2: confirmed, current, one displayable value puts the identity plan in the pill", () => {
  assert.equal(identityPillPlan(entry(), NOW), known);
  assert.equal(identityPillPlan(entry({ plan_display: rawOne }), NOW), rawOne);
});

test("rule 3: an unconfirmed or unstated association keeps the plan in the identity area", () => {
  for (const quota_association of ["unconfirmed", null, undefined]) {
    assert.equal(identityPillPlan(entry({ quota_association }), NOW), null, String(quota_association));
  }
});

test("rule 3: an identity that is not identified and current never feeds the pill", () => {
  for (const overrides of [
    { current_until: NOW },
    { current_until: NOW - 1 },
    { current_until: null },
    { freshness: "last_read" },
    { state: "unknown" },
    { state: "signed_out" },
    { state: "non_subscription" },
  ]) {
    assert.equal(identityPillPlan(entry(overrides), NOW), null, JSON.stringify(overrides));
  }
  assert.equal(identityPillPlan({ plan_display: null, identity: null }, NOW), null);
  assert.equal(identityIsCurrent(identity(), NOW), true);
});

test("rule 3: a conflict, two raw values or no value stay out of the pill", () => {
  for (const plan_display of [conflict, rawTwo, missing("not_reported"), missing("unsafe_value"), null]) {
    assert.equal(identityPillPlan(entry({ plan_display }), NOW), null);
  }
  assert.equal(isSingleValuePlan(rawTwo), false);
  assert.equal(isSingleValuePlan(known), true, "a mapped name is one value even when two raw fields produced it");
});

test("rule 1: a quota-side plan wins over the identity plan", () => {
  assert.equal(quotaSidePlan(entry({}, rawOne)), "plan");
  assert.equal(identityPillPlan(entry({}, rawOne), NOW), null);
});

test("no window means nothing to confirm: neither the association nor the pill", () => {
  assert.equal(quotaAssociationConfirmed(entry(), NOW), true);
  for (const windows of [[], undefined]) {
    assert.equal(quotaAssociationConfirmed({ ...entry(), windows }, NOW), false);
    assert.equal(identityPillPlan({ ...entry(), windows }, NOW), null);
  }
});

test("rule 4: the quota side's own conflict and unsafe value are kept apart from having no plan", () => {
  assert.equal(quotaSidePlan(entry({}, conflict)), "conflict");
  assert.equal(quotaSidePlan(entry({}, missing("unsafe_value"))), "unsafe");
  assert.equal(quotaSidePlan(entry({}, missing("not_reported"))), "none");
  assert.equal(quotaSidePlan(entry({}, null)), "none");
  // the identity plan does not paper over what the quota side reported
  for (const side of [conflict, missing("unsafe_value")]) assert.equal(identityPillPlan(entry({}, side), NOW), null);
});

test("a snapshot without the plan_display key falls back to plan and plan_reason", () => {
  assert.equal(quotaSidePlan({ plan: "plus" }), "plan");
  assert.equal(quotaSidePlan({ plan: null, plan_reason: "unsafe_value" }), "unsafe");
  for (const plan_reason of ["not_reported", "not_official", "never_probed", "probe_disabled", undefined]) {
    assert.equal(quotaSidePlan({ plan: null, plan_reason }), "none", String(plan_reason));
  }
});

test("Codex and Claude follow the same rule", () => {
  for (const client of ["codex", "claude"]) assert.equal(identityPillPlan({ ...entry(), client }, NOW), known);
});

test("credit status: only the known values have a label", () => {
  const labels = { available: "可用", used: "已使用", expired: "已过期" };
  assert.equal(creditStatusLabel(labels, "used"), "已使用");
  for (const status of ["future_status", "__proto__", "constructor", "toString", "", null, undefined]) {
    assert.equal(creditStatusLabel(labels, status), null, String(status));
  }
});
