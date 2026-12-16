import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import {
  barReading, bodyHeight, columnHeight, planColumn, comparisonAmount, comparisonCoverage, comparisonCoverageTitle, comparisonPeak, comparisonRow, comparisonScale, contrastRatio,
  editorOptions, groupWindows, pairable, planBlocks, planMedium, resolveExtraLargeClients, resolveLargeClients, resolveSingleClient,
  magnitudeTrend, rhythmCalendar, variantBelowTarget, variantsFor,
} from "./readability.js";
import { quotaPercent } from "./quotaPercent.js";
import { compareSample, quotaSample, QUOTA_SAMPLE_KEYS, USAGE_CLIENTS, usageSpecimen, usageView } from "./readabilityData.js";

const windowsOf = (sample, client) => quotaSample(sample).clients.find((item) => item.client === client).windows;
const four = windowsOf("daily", "antigravity");
// 通用布局压力输入，与客户端或可报窗口数无关。
const plain = (count) => Array.from({ length: count }, (_, index) => ({ key: `w${index}`, label: index < 2 ? null : `M${index}`, used_percent: index }));

test("exact zero, a positive that rounds to zero, a sub-pixel positive and unknown read differently", () => {
  const zero = barReading(0, quotaPercent, 240);
  assert.deepEqual([zero.text, zero.fill, zero.roundsToZero, zero.subPixel, zero.known], ["0%", 0, false, false, true]);
  const rounded = barReading(0.04, quotaPercent, 240);
  assert.deepEqual([rounded.text, rounded.roundsToZero, rounded.subPixel], ["0%", true, true]);
  assert.equal(rounded.fill, 0.04); // 填充仍按原值，不为可见而加长
  const tiny = barReading(0.2, quotaPercent, 240);
  assert.deepEqual([tiny.text, tiny.roundsToZero, tiny.subPixel, tiny.fill], ["0.2%", false, true, 0.2]);
  const unknown = barReading(null, quotaPercent, 240);
  assert.deepEqual([unknown.text, unknown.known, unknown.fill], ["—", false, 0]);
  assert.equal(barReading(0.2, quotaPercent, 600).subPixel, false); // 条够宽时 0.2% 已超过一个像素
  assert.equal(barReading(140, quotaPercent, 240).fill, 100);
});

test("extra large always shows the three real clients", () => {
  const order = (primary, secondary) => resolveExtraLargeClients(primary, secondary).order;
  assert.deepEqual(order("codex", "claude"), ["codex", "claude", "antigravity"]);
  assert.deepEqual(order("antigravity", "codex"), ["antigravity", "codex", "claude"]);
  assert.deepEqual(order("claude", "none"), ["claude", "codex", "antigravity"]);
  assert.deepEqual(order("claude", "claude"), ["claude", "codex", "antigravity"]);
  assert.deepEqual(order("codex", "future"), ["codex", "claude", "antigravity"]);
  // 保留未知主端、主动把副端改成 Claude：Claude、Codex、Antigravity，并提示旧主端未采用。
  const fallback = resolveExtraLargeClients("future", "claude");
  assert.deepEqual(fallback.order, ["claude", "codex", "antigravity"]);
  assert.deepEqual(fallback.ignored, [{ slot: "primary", value: "future" }]);
  assert.deepEqual(resolveExtraLargeClients("claude", "none").ignored, []); // 旧的 none 不提示
  assert.deepEqual(resolveExtraLargeClients("none", "antigravity"), { order: ["antigravity", "codex", "claude"], ignored: [] });
  assert.deepEqual(resolveExtraLargeClients(null, "claude"), { order: ["claude", "codex", "antigravity"], ignored: [] });
  assert.deepEqual(resolveExtraLargeClients(undefined, "antigravity"), { order: ["codex", "antigravity", "claude"], ignored: [] });
  assert.deepEqual(resolveExtraLargeClients(null, "antigravity"), { order: ["antigravity", "codex", "claude"], ignored: [] });
  assert.deepEqual(resolveExtraLargeClients("codex", "future").ignored, [{ slot: "secondary", value: "future" }]);
  for (const primary of ["codex", "claude", "antigravity", "future", undefined, null])
    for (const secondary of ["codex", "claude", "antigravity", "none", "future", undefined, null])
      assert.deepEqual([...order(primary, secondary)].sort(), ["antigravity", "claude", "codex"]);
});

test("a missing legacy secondary is distinct from new defaults, none and unknown", () => {
  assert.deepEqual(resolveLargeClients(), ["codex", "claude"]);
  assert.deepEqual(resolveLargeClients("codex", null), ["codex"]);
  assert.deepEqual(resolveLargeClients("antigravity", null), ["antigravity"]);
  assert.deepEqual(resolveLargeClients("antigravity", undefined), ["antigravity", "claude"]);
  assert.deepEqual(resolveLargeClients("codex", "claude"), ["codex", "claude"]);
  assert.deepEqual(resolveLargeClients("codex", "none"), ["codex"]); // 旧单端大号仍是单端
  assert.deepEqual(resolveLargeClients("claude", "claude"), ["claude"]);
  assert.deepEqual(resolveLargeClients("future", "claude"), [null, "claude"]); // 不认识的取值留在原位置
  assert.deepEqual(resolveLargeClients("codex", "future"), ["codex", null]);
  assert.deepEqual(resolveLargeClients("codex", "null"), ["codex", null]);
  assert.deepEqual(resolveLargeClients(null, "antigravity"), ["codex", "antigravity"]);
  assert.equal(resolveSingleClient(null), "codex");
  assert.equal(resolveSingleClient("future"), null);
  assert.equal(resolveSingleClient("antigravity"), "antigravity");
});

test("the editor lists only the three real clients", () => {
  assert.deepEqual(editorOptions(), ["codex", "claude", "antigravity"]);
  assert.ok(!editorOptions().includes("none") && !editorOptions().includes(""));
});

test("Antigravity pairs only identified windows with unique durations in observed order", () => {
  assert.deepEqual(groupWindows(four).map((group) => group.windows.length), [2, 2]);
  assert.equal(pairable(four), true);
  assert.equal(pairable(four.slice(0, 3)), false);
  assert.equal(pairable([four[0], { ...four[1], window_minutes: 300 }, ...four.slice(2)]), false);
  const noSource = windowsOf("agyNoSource", "antigravity");
  assert.equal(pairable(noSource), false);
  assert.equal(planMedium(noSource, 73).variant, "dense");
  assert.equal(pairable([four[0], four[2], four[1], four[3]]), false);
  assert.equal(pairable(four.map((window) => ({ ...window, label: "Other", pool_key: window.label }))), false);
  assert.deepEqual(groupWindows(plain(3)).map((group) => group.key), ["w0", "w1", "w2"]);
});

test("the stage uses the observed Codex and Claude window shapes", () => {
  assert.deepEqual(windowsOf("codexReported", "codex").map((window) => [window.label, window.window_minutes]),
    [[null, 10080], ["codex_bengalfox", 300], ["codex_bengalfox", 10080]]);
  assert.deepEqual(windowsOf("claudeTwo", "claude").map((window) => window.key), ["five_hour", "seven_day"]);
  assert.deepEqual(windowsOf("healthy", "claude").map((window) => window.key), ["five_hour", "seven_day", "seven_day_model:fable"]);
  assert.equal(QUOTA_SAMPLE_KEYS.includes("overflow"), false);
});

test("medium chooses a layout for arbitrary synthetic rows and reports a geometry conflict", () => {
  const body = 88;
  assert.equal(planMedium(plain(1), body).variant, "headline");
  assert.equal(planMedium(plain(2), body).variant, "rows");
  assert.equal(planMedium(plain(3), body).variant, "cozy");
  assert.equal(planMedium(four, body).variant, "pairs");
  assert.equal(planMedium(plain(5), body).variant, "dense");
  const six = planMedium(plain(6), body);
  assert.deepEqual([six.variant, six.conflict, variantBelowTarget(six.variant)], ["dense10", false, true]);
  assert.equal(planMedium(plain(7), body).conflict, true);
  for (const count of [1, 2, 3, 5]) assert.equal(variantBelowTarget(planMedium(plain(count), body).variant), false);
  assert.equal(variantBelowTarget(planMedium(four, body).variant), false);
  assert.deepEqual(planMedium(four, 71), { variant: "pairs", height: 71, conflict: false }); // 86 px 正文留 15 px 给登录行
  for (const count of [1, 2, 3, 4, 5, 6]) {
    const windows = count === 4 ? four : plain(count);
    assert.ok(planMedium(windows, body).height <= body, `count ${count}`);
  }
});

test("large gives each block the height its content needs", () => {
  const available = 270;
  const solo = planBlocks([{ windows: plain(1), login: true }, { windows: plain(3), login: true }], available);
  assert.deepEqual(solo.blocks.map((block) => block.variant), ["headline", "rows"]);
  assert.ok(solo.blocks[0].height < solo.blocks[1].height); // 不再等分
  assert.equal(solo.conflict, false);
  const dense = planBlocks([{ windows: four, login: true, status: true }, { windows: plain(3), login: true }], available);
  assert.equal(dense.conflict, false);
  assert.ok(dense.total <= available);
  // 四窗加归属、过期的一端与三窗的一端：成对分组加紧凑行，都不低于目标，也不退回单行。
  assert.deepEqual(dense.blocks.map((block) => block.variant), ["pairs", "compact"]);
  const over = planBlocks([{ windows: plain(12), login: true }, { windows: plain(12), login: true }], available); // 纯合成，不代表供应方数量
  assert.equal(over.conflict, true);
  assert.deepEqual(variantsFor([]), ["status"]);
  assert.equal(bodyHeight("pairs", four), 71);
});

test("comparison checks availability before showing zero", () => {
  assert.equal(comparisonRow(undefined).state, "unavailable");
  assert.equal(comparisonRow({ scope: false }).reason, "noScope");
  assert.equal(comparisonRow({ periods: { available: false, item: null } }).reason, "familyUnavailable");
  // client_subtotals 的全零项不算真实的零：数据族可用而所选时段没有项，仍是不可用。
  assert.equal(comparisonRow({ periods: { available: true, item: null } }).reason, "periodMissing");
  const zero = comparisonRow({
    periods: { available: true, item: { period: "7d", totals: { tokens: 0, events: 0, provider_cost: "0.000000000", known_provider_cost: "0.000000000", pricing_complete: true } } },
    pricing: { available: true, item: { period: "7d", priced_events: 0, unpriced_events: 0 } },
    series: { available: true, kind: "day", items: [{ label: "a", tokens: 0 }] },
  });
  assert.deepEqual([zero.state, zero.zero, zero.amount.kind, zero.coverage.kind, zero.peak.kind], ["ok", true, "complete", "none", "flat"]);
});

test("amount has three readings and coverage separates no denominator from 0%", () => {
  assert.deepEqual(comparisonAmount({ provider_cost: "0.000000000", known_provider_cost: "0.000000000", pricing_complete: true }), { kind: "complete", value: 0 });
  assert.deepEqual(comparisonAmount({ provider_cost: null, known_provider_cost: "9.500000000", pricing_complete: false }), { kind: "partial", value: 9.5 });
  assert.deepEqual(comparisonAmount({ provider_cost: null, known_provider_cost: "0.000000001", pricing_complete: false }), { kind: "partial", value: 1e-9 });
  assert.deepEqual(comparisonAmount({ provider_cost: null, known_provider_cost: "0.000000000", pricing_complete: false }), { kind: "none" });
  assert.deepEqual(comparisonAmount({ provider_cost: "invalid", known_provider_cost: "0.000000000", pricing_complete: true }), { kind: "none" });
  assert.equal(comparisonCoverage({ available: true, item: { priced_events: 0, unpriced_events: 0 } }).kind, "none");
  const none = comparisonCoverage({ available: true, item: { priced_events: 0, unpriced_events: 3 } });
  assert.deepEqual([none.kind, none.value], ["percent", 0]);
  assert.equal(comparisonCoverage({ available: true, item: { priced_events: 87, unpriced_events: 13 } }).value, 87);
  assert.equal(comparisonCoverage({ available: true, item: { priced_events: 87, unpriced_events: -1 } }).kind, "unavailable");
  assert.equal(comparisonCoverage(undefined).kind, "unavailable");
  for (const [client, kind] of [["codex", "partial"], ["claude", "complete"]]) {
    const row = comparisonRow(compareSample("pricingUnavailable").clients[client]);
    assert.equal(row.amount.kind, kind);
    assert.ok(row.amount.value > 0);
    assert.equal(row.coverage.kind, "unavailable");
    assert.equal(row.peak.kind, "peak");
  }
});

test("the published Codex today fixture has no provider estimate and independently 100 percent coverage", () => {
  const fixture = JSON.parse(readFileSync(new URL("../../desktop/fixtures/v1/snapshot-complete.json", import.meta.url)));
  const codex = fixture.data.usage.presentation.scopes.find((scope) => scope.client === "codex");
  const periods = { available: codex.periods.available, item: codex.periods.items.find((item) => item.period === "today") };
  const pricing = { available: codex.pricing.available, item: codex.pricing.items.find((item) => item.period === "today") };
  const displayed = compareSample("publishedAmounts").clients.codex;
  for (const [key, value] of Object.entries(displayed.periods.item.totals)) assert.equal(periods.item.totals[key], value, key);
  for (const [key, value] of Object.entries(displayed.pricing.item)) assert.equal(pricing.item[key], value, key);
  const row = comparisonRow({ periods, pricing });
  assert.deepEqual(row.amount, { kind: "none" });
  assert.deepEqual(row.coverage, { kind: "percent", value: 100, priced: 1, total: 1 });
  const { priced, total } = row.coverage;
  assert.equal(comparisonCoverageTitle(priced, total, "en"), "1 of 1 call priced");
  assert.equal(comparisonCoverageTitle(0, total, "en"), "0 of 1 call priced");
  assert.equal(comparisonCoverageTitle(priced, 2, "en"), "1 of 2 calls priced");
  assert.equal(comparisonCoverageTitle(priced, total, "zh"), "1 次调用中 1 次已计价");
  assert.equal(comparisonRow({ periods, pricing: { ...pricing, item: { ...pricing.item, period: "7d" } } }).coverage.kind, "unavailable");
});

test("peak needs a series; missing series keeps the totals", () => {
  assert.equal(comparisonPeak(undefined).kind, "missing");
  assert.equal(comparisonPeak({ available: false, items: [] }).kind, "missing");
  const peak = comparisonPeak({ available: true, kind: "day", items: [{ label: "a", tokens: 1 }, { label: "b", tokens: 9 }, { label: "c", tokens: 3 }] });
  assert.deepEqual([peak.kind, peak.index, peak.label], ["peak", 1, "b"]);
  const row = comparisonRow({
    periods: { available: true, item: { period: "today", totals: { tokens: 5, events: 2, provider_cost: "1.0", pricing_complete: true } } },
    pricing: { available: true, item: { period: "today", priced_events: 2, unpriced_events: 0 } },
  });
  assert.deepEqual([row.state, row.tokens, row.peak.kind], ["ok", 5, "missing"]);
  assert.equal(comparisonScale([row, { state: "unavailable" }, { state: "ok", tokens: 40 }]), 40);
  assert.equal(comparisonPeak({ available: true, items: [] }).kind, "missing");
});

test("the overview and XL totals use the same period and available clients", () => {
  const sample = compareSample("full");
  const totals = usageView("all", sample.period);
  const clients = USAGE_CLIENTS.map((client) => comparisonRow(sample.clients[client]));
  assert.equal(sample.period, "30d");
  assert.equal(clients.reduce((sum, row) => sum + row.tokens, 0), totals.totals.tokens);
  assert.equal(clients.reduce((sum, row) => sum + row.events, 0), totals.totals.events);
  assert.equal(clients.reduce((sum, row) => sum + row.coverage.total - row.coverage.priced, 0), totals.pricing.unpricedEvents);
  assert.ok(Math.abs(clients.reduce((sum, row) => sum + row.amount.value, 0) - totals.totals.cost) < 1e-9);
  assert.deepEqual(totals.clientSubtotals.map(({ client }) => client), USAGE_CLIENTS);
});

test("Magnitude only falls back to tokens when a displayed bucket has incomplete pricing", () => {
  const days = [
    { iso: "a", value: null, costIncomplete: true, totals: { tokens: 11 } },
    { iso: "b", value: 40, totals: { tokens: 8 } },
    { iso: "c", value: 2, totals: { tokens: 15 } },
  ];
  const fallback = magnitudeTrend(days);
  assert.deepEqual([fallback.unit, fallback.values, fallback.peak.iso], ["tokens", [11, 8, 15], "c"]);
  const priced = magnitudeTrend(days.slice(1));
  assert.deepEqual([priced.unit, priced.values, priced.peak.iso], ["cost", [40, 2], "b"]);
});

test("the unestimated series has independently calculable plotted and period peaks", () => {
  const views = usageSpecimen("codex", "unestimatedTrend").views;
  assert.deepEqual([views.today.totals.tokens, views["7d"].totals.tokens, views["30d"].totals.tokens], [4000, 20000, 30000]);
  assert.deepEqual([views["30d"].totals.cost, views["30d"].peak.iso], [null, "2026-08-08"]);
  const buckets = views["30d"].daily;
  for (const [count, from, peakIso, maximum] of [
    [7, "2026-08-12", "2026-08-13", 8000],
    [20, "2026-07-30", "2026-08-08", 10000],
    [90, "2026-05-21", "2026-06-15", 12000],
  ]) {
    const displayed = buckets.slice(-count);
    const trend = magnitudeTrend(displayed);
    assert.deepEqual([displayed[0].iso, displayed.at(-1).iso, trend.unit, trend.peak.iso, trend.max],
      [from, "2026-08-18", "tokens", peakIso, maximum]);
  }
});

test("the calendar distinguishes a real token tie from equal costs", () => {
  assert.deepEqual(rhythmCalendar([{ value: 20, totals: { tokens: 0 } }]).peaks, []);
  for (const [variant, expected, shades] of [
    ["tokenTie", ["2026-08-17", "2026-08-18"], [5, 5]],
    ["costTie", ["2026-08-17"], [5, 4]],
  ]) {
    const days = usageSpecimen("codex", variant).views["30d"].daily;
    const [first, last] = days.slice(-2);
    assert.deepEqual([first.iso, last.iso], ["2026-08-17", "2026-08-18"]);
    assert.deepEqual([first.value === last.value, first.totals.tokens === last.totals.tokens], variant === "tokenTie" ? [false, true] : [true, false]);
    const calendar = rhythmCalendar(days);
    assert.deepEqual(calendar.cells.slice(-2).map((day) => day.level), shades);
    assert.deepEqual(calendar.peaks.map((day) => day.iso), expected);
  }
  const specimen = usageSpecimen("codex", "oneDay");
  assert.equal(specimen.views["30d"].daily.filter((day) => day.totals.tokens > 0).length, 1);
  assert.equal(specimen.rhythm.activeDays, 1);
});

test("contrast ratio follows the WCAG formula", () => {
  assert.equal(Math.round(contrastRatio([255, 255, 255], [0, 0, 0])), 21);
  assert.ok(Math.abs(contrastRatio([255, 255, 255], [118, 118, 118]) - 4.54) < 0.02);
});

test("extra-large layout uses synthetic rows to exercise compact and conflict fallbacks", () => {
  const pooled = four;
  assert.equal(pairable(plain(4)), false, "four windows with four different names are not pairs");
  assert.equal(columnHeight("stack", plain(3)), 3 * 43 + 2 * 7);
  assert.equal(columnHeight("stack", pooled), 2 * (14 + 2 * 37 + 4) + 5);
  assert.deepEqual(planColumn(plain(1), 200), { variant: "headline", height: 92, conflict: false });
  assert.equal(planColumn(plain(3), 200).variant, "stack");
  assert.equal(planColumn(pooled, 200).variant, "stack");
  assert.equal(planColumn(plain(5), 200).variant, "compact");
  assert.deepEqual(planColumn(pooled, 172), { variant: "poolrows", height: 2 * (14 + 2 * 21 + 4) + 5, conflict: false });
  assert.equal(planColumn(plain(9), 200).variant, "dense");
  assert.equal(planColumn(plain(13), 200).variant, "dense10");
  assert.equal(planColumn(plain(20), 200).conflict, true);
  assert.equal(planColumn([], 200).variant, "status");
});
