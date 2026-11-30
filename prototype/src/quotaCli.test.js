import assert from "node:assert/strict";
import test from "node:test";
import { quotaCliClientText } from "./quotaCli.js";

const client = (overrides = {}) => ({
  client: "codex",
  plan: "prolite",
  plan_reason: null,
  source: "codex_app_server",
  observed_at: 0,
  attribution_confirmed: true,
  windows: [],
  reset_allowance: null,
  reset_allowance_reason: "not_reported",
  observed_reset_at: null,
  ...overrides,
});
const allowance = (overrides) => ({ remaining: null, remaining_reason: null, total: null, total_reason: null, ...overrides });

test("the reset allowance line needs a remaining or total count", () => {
  const line = (reset_allowance) => quotaCliClientText(client({ reset_allowance })).split("\n").find((item) => item.includes("reset allowance")) ?? null;
  assert.equal(line(null), null);
  assert.equal(line(allowance({ remaining_reason: "not_reported", total_reason: "not_reported" })), null);
  assert.equal(line(allowance({ remaining: 3, total_reason: "not_reported" })), "  reset allowance: 3 remaining, total not reported");
  assert.equal(line(allowance({ total: 5, remaining_reason: "not_reported" })), "  reset allowance: remaining not reported, 5 total");
});

test("percentages drop the decimals of whole numbers and keep one otherwise", () => {
  const percent = (used_percent) =>
    quotaCliClientText(client({ windows: [{ key: "codex", label: null, window_minutes: 10080, used_percent, resets_at: 0 }] })).match(/([\d.]+%)/)[1];
  assert.deepEqual([0, 5, 41, 0.15, 0.25, 0.75, 2.25, 41.24, 41.75, 41.96, 100].map(percent), ["0%", "5%", "41%", "0.1%", "0.2%", "0.8%", "2.2%", "41.2%", "41.8%", "42%", "100%"]);
});
