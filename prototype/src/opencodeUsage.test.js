import assert from "node:assert/strict";
import { test } from "node:test";
import { cachedUTC, localInstant, observationUTC, comparisonSpecimen, currentTotal, ledgerTotal, openCodeClients, openCodeTranscript, openCodeView } from "./opencodeUsage.js";
import { comparisonRow } from "./readability.js";

test("combined usage counts the retained message once and excludes the database total", () => {
  const view = openCodeView("opencode", "today");
  assert.equal(view.totals.tokens, 230);
  assert.equal(currentTotal, 191);
  assert.equal(view.models.reduce((sum, row) => sum + row.tokens, 0), ledgerTotal);
  assert.equal(view.tokenMix.reduce((sum, row) => sum + row.value, 0), ledgerTotal);
  assert.equal(openCodeView("all", "today").totals.tokens - openCodeView("all", "today", "legacy").totals.tokens, ledgerTotal);
});

test("same model keeps independent provider labels and catalog coverage", () => {
  const view = openCodeView("opencode", "today");
  assert.deepEqual(view.models.map(({ model, provider, reasons }) => [model, provider, reasons]),
    [["model-x", "provider-a", []], ["model-x", "provider-b", ["model_unresolved"]]]);
  assert.deepEqual([view.pricing.pricedEvents, view.pricing.unpricedEvents], [2, 1]);
  const transcript = openCodeTranscript();
  assert.match(transcript.stats, /Work signals unavailable for OpenCode\./);
  assert.doesNotMatch(transcript.stats, /Database total|Difference/);
  assert.match(transcript.reconcile, /Difference = database total - attributed/);
});

test("the fourth comparison row distinguishes a missing legacy scope from true zero", () => {
  const rows = (variant) => openCodeClients.slice(1).map((client) => comparisonRow(comparisonSpecimen(variant).clients[client]));
  assert.deepEqual(rows("legacy").slice(0, 3).map((row) => row.state), ["ok", "ok", "ok"]);
  assert.deepEqual(rows("legacy")[3], { state: "unavailable", reason: "noScope" });
  assert.equal(rows("zero")[3].zero, true);
  assert.equal(rows("current")[3].amount.kind, "none");
});

test("partial display cost includes priced retained usage once without implying payment", () => {
  for (const period of ["today", "7d", "30d"]) {
    const view = openCodeView("opencode", period);
    assert.deepEqual([view.totals.cost, view.status], [0.23, "partial"]);
    assert.deepEqual(view.models.map(row => row.cost), [0.23, null]);
    assert.equal(openCodeView("all", period).totals.cost, 0.83);
    assert.equal(openCodeView("all", period, "current", "widget").totals.cost, 0.60);
    assert.equal(openCodeView("opencode", period, "current", "widget").totals.cost, null);
    assert.deepEqual([view.totals.sessions, view.sessions.projects, view.sessions.project], [1, 1, "Project Alpha"]);
  }
  assert.match(openCodeTranscript().stats, /≈\$0\.23[\s\S]*66\.67%[\s\S]*MAPPED +provider-a\/model-x[\s\S]*UNPRICED provider-b\/model-x/);
});

test("human report names the machine zone and preserves the UTC instant across DST", () => {
  assert.equal(localInstant(observationUTC), "2026-08-18 07:01:00 America/Los_Angeles");
  assert.equal(localInstant(cachedUTC), "2026-12-19 06:00:00 America/Los_Angeles");
  assert.ok(openCodeTranscript().reconcile.includes(localInstant(observationUTC)));
});
