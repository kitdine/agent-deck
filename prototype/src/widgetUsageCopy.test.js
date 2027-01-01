import test from "node:test";
import assert from "node:assert/strict";
import { formatTokens } from "./i18n.js";
import { openCodePeriods, openCodeView } from "./opencodeUsage.js";
import { WIDGET_CASES, overviewState } from "./opencodeWidgetCases.js";
import { coveragePercent, drawsTrend, hiddenProviders, reconciliationSpoken, sessionRow, tierReading, widgetCost, widgetCount } from "./widgetUsageCopy.js";

test("widget amounts drop the cents from 100 only when compact, and read in thousands from 1,000", () => {
  assert.deepEqual([0, 7.53, 123.45, 999.99, 999.994, 999.995, 1234.56, 37036.8].map((value) => widgetCost(value)),
    ["$0.00", "$7.53", "$123.45", "$999.99", "$999.99", "$1.0k", "$1.2k", "$37.0k"]);
  assert.deepEqual([99.99, 99.995, 123.45, 999.4, 999.6].map((value) => widgetCost(value, { compact: true })), ["$99.99", "$100", "$123", "$999", "$1.0k"]);
});

test("widget amounts round an exact half to even, as the native cards do", () => {
  assert.deepEqual([1.125, 1.375, 100.5, 1_249.5, 1_250, 1_750].map((value) => widgetCost(value)), ["$1.12", "$1.38", "$100.50", "$1.2k", "$1.2k", "$1.8k"]);
  assert.deepEqual([100.5, 1_250, 1_750].map((value) => widgetCost(value, { compact: true })), ["$100", "$1.2k", "$1.8k"]);
  assert.deepEqual([101.5, 102.5, 999.5].map((value) => widgetCost(value, { compact: true })), ["$102", "$102", "$1.0k"]);
});

test("token counts round and change unit as the native cards do", () => {
  assert.deepEqual([999, 1_500, 2_500, 999_499, 999_500, 1_250_000, 99_949_999, 99_950_000, 100_500_000, 999_950_000].map(formatTokens),
    ["999", "2K", "2K", "999K", "1.0M", "1.2M", "99.9M", "100M", "100M", "1.0B"]);
});

test("reconciliation is spoken in full, and names the read budget only when it is confirmed", () => {
  const spoken = (unavailable, pending, overBudget) => ["zh", "en"].map((lang) => reconciliationSpoken({ unavailable, pending, overBudget }, lang));
  assert.deepEqual(spoken(1, 1, true), ["OpenCode 对账：1 个会话超出读取预算，1 个待处理。", "OpenCode reconciliation: 1 session exceeds the read budget; 1 session is pending."]);
  assert.deepEqual(spoken(1, 2, false), ["OpenCode 对账：1 个会话无法对账，2 个待处理。", "OpenCode reconciliation: 1 session cannot be reconciled; 2 sessions are pending."]);
  assert.deepEqual(spoken(2, 0, true), ["OpenCode 对账：2 个会话无法对账。 有会话超出读取预算。", "OpenCode reconciliation: 2 sessions cannot be reconciled. A session exceeds the read budget."]);
  assert.deepEqual(spoken(0, 1, false), ["OpenCode 对账：1 个会话待处理。", "OpenCode reconciliation: 1 session is pending."]);
  assert.deepEqual([reconciliationSpoken(null, "en"), ...spoken(0, 0, false)], [null, null, null]);
});

test("providers folded into one line keep their names and amounts when spoken", () => {
  const items = [{ name: "Provider-B", amount: "≈$2.36" }, { name: "Provider-D", amount: "$1.77" }];
  assert.deepEqual(hiddenProviders(items, "en"), { text: "2 more providers", spoken: "2 more providers, Provider-B ≈$2.36, Provider-D $1.77" });
  assert.equal(hiddenProviders(items.slice(1), "zh").spoken, "另 1 个服务商, Provider-D $1.77");
});

test("a trend needs a day with tokens among the days it draws, whatever its period holds", () => {
  const days = (...tokens) => tokens.map((value) => ({ totals: { tokens: value } }));
  assert.deepEqual([days(), days(5), days(0, 0), days(0, 5)].map(drawsTrend), [false, false, false, true]);
  const specimen = (id) => WIDGET_CASES.find((item) => item.id === id).specimen().views["30d"];
  const [empty, quiet] = [specimen("magnitude-large-opencode-calls-unpriced-5m"), specimen("magnitude-medium-codex-quiet-days-5m")];
  assert.deepEqual([empty.totals.tokens, empty.totals.events, empty.hasCostEstimate, drawsTrend(empty.daily)], [0, 1, false, false]);
  assert.ok(quiet.totals.tokens > 0);
  assert.deepEqual([7, 20, 30].map((count) => drawsTrend(quiet.daily.slice(-count))), [false, false, true]);
});

test("trust tiers read tokens without an estimate, except for Antigravity", () => {
  const tier = { tokens: 2_300, cost: 0 };
  const read = (view) => tierReading(tier, view, "en").text;
  assert.deepEqual([{ client: "opencode", hasCostEstimate: false }, { client: "antigravity", hasCostEstimate: false }, { client: "codex", pricingComplete: false }, { client: "claude", pricingComplete: true }].map(read),
    ["2K", "—", "≈$0.00", "$0.00"]);
});

test("the overview gives OpenCode its own session line and leaves the other clients alone", () => {
  const view = Object.fromEntries(openCodePeriods.map((period) => [period, openCodeView("opencode", period, "current", "widget")]));
  for (const [size, period] of [["small", "today"], ["large", "30d"]]) {
    const { sessions } = overviewState("opencode", size, view);
    assert.equal(sessions.count, view[period].totals.sessions);
    assert.deepEqual(sessionRow(sessions, "zh", size).texts, ["会话 · 1"]);
  }
  assert.equal(overviewState("codex", "small", view), null);
});

test("a specimen that lost part of its sources says so", () => {
  for (const { id, kind, state, specimen, unavailable } of WIDGET_CASES) {
    const snapshot = kind === "comparison" ? specimen?.() ?? {} : { ...state, usageUnread: unavailable === "unread" };
    if (state.observedMinutes != null || snapshot.usageUnread) assert.equal(snapshot.partial, true, id);
  }
});

test("coverage reads 100% only when every call has a price", () => {
  assert.deepEqual([[99.98, 1], [99.94, 1], [100, 0], [66.67, 1], [0, 3]].map(([value, unpriced]) => coveragePercent(value, unpriced)),
    ["99.9%", "99.9%", "100%", "66.7%", "0%"]);
});

test("session counts shorten from 10,000 and are spoken in full", () => {
  assert.deepEqual([9_999, 12_345, 88_888].map((value) => widgetCount(value, "zh")), ["9,999", "1.2万", "8.9万"]);
  assert.deepEqual([9_999, 12_000, 12_345].map((value) => widgetCount(value, "en")), ["9,999", "12K", "12.3K"]);
  const row = sessionRow({ scope: "work", count: 12_345, unknown: 10_567 }, "zh", "small");
  assert.equal(row.texts[0], "工作 1.2万 会话 · 未知 1.1万");
  assert.match(row.spoken, /12,345 会话 · 未知 10,567/);
});

test("a retained row offers its forms longest first, whatever the count", () => {
  const texts = (count, lang) => sessionRow({ scope: "work", count, unknown: 0, retainedMinutes: 59 }, lang, "small").texts;
  assert.deepEqual(texts(1234, "zh"), ["工作 1,234 会话 · 59分钟前", "工作 1,234 会话·59分钟前", "工作 1,234 · 59分钟前", "工作 1,234·59分钟前"]);
  assert.equal(texts(12, "zh").length, 4);
  assert.deepEqual(texts(1234, "en"), ["Work 1,234 · 59m ago", "Work 1,234·59m ago"]);
  assert.match(sessionRow({ scope: "work", count: 1234, unknown: 0, retainedMinutes: 59 }, "zh", "small").spoken, /1,234 会话 · 未知 0/);
});
