import assert from "node:assert/strict";
import test from "node:test";
import { BREAKDOWN_CASES, breakdownCase, coverageText, percentText, shareOf } from "./breakdownCases.js";

const close = (left, right) => assert.ok(Math.abs(left - right) < 0.01, `${left} != ${right}`);

for (const id of BREAKDOWN_CASES) {
  for (const period of ["today", "7d", "30d"]) {
    test(`${id} ${period}: the two clients add up to all`, () => {
      const [all, codex, claude] = ["all", "codex", "claude"].map((client) => breakdownCase(id, client, period));
      close(all.totals.tokens, codex.totals.tokens + claude.totals.tokens);
      close(all.totals.cost ?? 0, (codex.totals.cost ?? 0) + (claude.totals.cost ?? 0));
      close(all.clients.reduce((sum, item) => sum + (item.cost ?? 0), 0), all.totals.cost ?? 0);
      assert.equal(all.models.length, codex.models.length + claude.models.length);
    });
  }
}

test("one unpriced model keeps the rest, all unpriced leaves no amount", () => {
  assert.equal(breakdownCase("rowNone", "all", "30d").totals.status, "partial");
  assert.equal(breakdownCase("allNone", "all", "30d").totals.cost, null);
  assert.equal(breakdownCase("allZero", "codex", "30d").totals.status, "exact");
  assert.equal(breakdownCase("allZero", "codex", "30d").totals.cost, 0);
});

test("a share needs an amount and a non-zero total", () => {
  assert.equal(shareOf(null, 10), null);
  assert.equal(shareOf(0, 0), null);
  assert.equal(shareOf(1, 4), 25);
});

test("a tiny share is not shown as zero", () => {
  assert.equal(percentText(0.02, "zh"), "<0.1%");
  assert.equal(percentText(0, "zh"), "0%");
  assert.equal(percentText(0.02, "zh", false), "0%");
  assert.equal(percentText(null, "zh"), "—");
});

for (const id of BREAKDOWN_CASES) {
  test(`${id}: quality and providers add up to the period's amount`, () => {
    for (const client of ["all", "codex", "claude"]) {
      const data = breakdownCase(id, client, "30d");
      const sum = (rows) => rows.reduce((total, item) => total + (item.cost ?? 0), 0);
      close(sum(data.quality), data.totals.cost ?? 0);
      close(sum(data.providers), data.totals.cost ?? 0);
      data.providers.forEach((item) => close(sum(item.tiers), item.cost ?? 0));
      close(sum(data.tiers), data.totals.cost ?? 0);
    }
  });
}

test("unattributed spend belongs to the unknown provider only", () => {
  for (const item of breakdownCase("pTiers", "all", "30d").providers) {
    assert.equal(item.tiers[2].cost > 0, item.provider === "unknown");
  }
});

test("a provider used by both clients is one row and unknown comes last", () => {
  const names = breakdownCase("p4", "all", "30d").providers.map((item) => item.provider);
  assert.equal(names.filter((name) => name === "official").length, 1);
  assert.equal(breakdownCase("qMixed", "all", "30d").providers.at(-1).provider, "unknown");
});

test("coverage is 100% only when every call has a price", () => {
  assert.deepEqual(breakdownCase("full", "all", "30d").coverage, { share: 100, unpriced: [] });
  const one = breakdownCase("cov1", "all", "30d").coverage;
  assert.deepEqual(one.unpriced, ["customer-ranker-v1"]);
  assert.equal(coverageText(one.share, "zh"), "98.6%");
  assert.equal(coverageText(99.99, "zh"), "99.9%");
  assert.equal(breakdownCase("allNone", "all", "30d").coverage.share, 0);
});

test("a provider without any price has no amount and sorts below priced ones, unknown stays last", () => {
  const providers = breakdownCase("pNone", "all", "30d").providers;
  assert.deepEqual(providers.map((item) => item.provider), ["official", "aigocode", "unknown"]);
  assert.equal(providers[1].cost, null);
  assert.equal(shareOf(providers[1].cost, breakdownCase("pNone", "all", "30d").totals.cost), null);
});

test("unknown stays last even when it holds the most", () => {
  const providers = breakdownCase("pUnknown", "codex", "30d").providers;
  assert.deepEqual(providers.map((item) => item.provider), ["aigocode", "unknown"]);
  assert.ok(providers[1].cost > providers[0].cost);
});

test("provider shares of the total add up to 100%", () => {
  for (const id of ["full", "p4", "pTiers", "qMixed", "partial"]) {
    const { providers, totals } = breakdownCase(id, "all", "30d");
    close(providers.reduce((sum, item) => sum + shareOf(item.cost, totals.cost), 0), 100);
  }
});
