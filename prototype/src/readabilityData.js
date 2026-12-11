// macos-widget-readability：对照板用的合成数据。全部是编出来的数，不取自任何真实账号或截图。
// 额度沿用现有载荷的形状，「当前」与「候选」两种画法读同一个对象。
import { agyQuotaEntry } from "./antigravity.js";
import { buckets, CLIENTS, PERIODS, quota, quotaMeta, rhythm, widgetScope } from "./data.js";
import { REAL_CLIENTS } from "./readability.js";

const NOW = quotaMeta.now;
const HOUR = 3600;
const DAY = 86400;

const [baseCodex, baseClaude] = quota("unifiedReal").clients;
const baseAgy = agyQuotaEntry("default", NOW);

const stamp = (windows, observedAt, source) => windows.map((window) => ({ observed_at: observedAt, source, ...window }));

function codex(windows, extra = {}) {
  const observedAt = extra.observed_at ?? NOW - 3 * 60;
  return { ...baseCodex, observed_at: observedAt, stale: false, failure: null, windows: stamp(windows, observedAt, baseCodex.source), ...extra };
}
function claude(windows, observedAt = NOW - 5 * 60, extra = {}) {
  return { ...baseClaude, observed_at: observedAt, stale: false, failure: null, windows: stamp(windows, observedAt, baseClaude.source), ...extra };
}
function antigravity(windows, observedAt = NOW - 2 * 60, extra = {}) {
  return { ...baseAgy, observed_at: observedAt, windows: stamp(windows, observedAt, baseAgy.source), ...extra };
}

const CODEX_ONE = [{ key: "codex", label: null, window_minutes: 10080, used_percent: 32, resets_at: NOW + 5 * DAY + 9 * HOUR }];
const CODEX_TWO = [
  { key: "codex:5h", label: null, window_minutes: 300, used_percent: 41, resets_at: NOW + 2 * HOUR + 20 * 60 },
  { key: "codex", label: null, window_minutes: 10080, used_percent: 32, resets_at: NOW + 5 * DAY + 9 * HOUR },
];
// 脱敏实报的形状为一个主周窗，再加 codex_bengalfox 的两个窗口。
const CODEX_REPORTED = [
  ...CODEX_ONE,
  { ...CODEX_TWO[0], key: "codex_bengalfox:5h", label: "codex_bengalfox" },
  { ...CODEX_TWO[1], key: "codex_bengalfox:7d", label: "codex_bengalfox", used_percent: 43 },
];
const CLAUDE_TWO = [
  { key: "five_hour", label: null, window_minutes: 300, used_percent: 22, resets_at: NOW + 3 * HOUR + 10 * 60 },
  { key: "seven_day", label: null, window_minutes: 10080, used_percent: 64, resets_at: NOW + 3 * DAY + 4 * HOUR },
];
const CLAUDE_THREE = [
  ...CLAUDE_TWO,
  { key: "seven_day_model:fable", label: "Fable", window_minutes: 10080, used_percent: 81, resets_at: NOW + 3 * DAY + 4 * HOUR },
];
// App Group 窗口提供真实标签与来源，不带 pool_key。
const AGY_FOUR = [
  { key: "agy:cg:5h", label: "Claude and GPT", label_zh: "Claude 与 GPT", window_minutes: 300, used_percent: 12.4, resets_at: NOW },
  { key: "agy:cg:7d", label: "Claude and GPT", label_zh: "Claude 与 GPT", window_minutes: 10080, used_percent: 6.5, resets_at: NOW + 6 * DAY + 2 * HOUR },
  { key: "agy:gemini:5h", label: "Gemini", label_zh: "Gemini", window_minutes: 300, used_percent: 0, resets_at: NOW + 52 * 60 },
  { key: "agy:gemini:7d", label: "Gemini", label_zh: "Gemini", window_minutes: 10080, used_percent: 93.5, resets_at: NOW + 2 * DAY + 7 * HOUR },
];
// 同一尺寸并列核对：精确零、按现行精度写成 0% 的 0.04%、读数非零但填充不足一个像素的 0.2%、未知。
const TINY_FOUR = [
  { key: "tiny:zero", label: "Exact zero", label_zh: "精确零", window_minutes: 300, used_percent: 0, resets_at: NOW + 4 * HOUR },
  { key: "tiny:rounded", label: "Rounds to zero", label_zh: "舍入为零", window_minutes: 300, used_percent: 0.04, resets_at: NOW + 4 * HOUR },
  { key: "tiny:subpixel", label: "Sub-pixel", label_zh: "不足一像素", window_minutes: 300, used_percent: 0.2, resets_at: NOW + 4 * HOUR },
  { key: "tiny:unknown", label: "Unknown", label_zh: "未知", window_minutes: 300, used_percent: null, resets_at: null, resets_at_reason: "not_reported" },
];
const LADDER = [50, 78, 93, 100].map((value) => ({
  key: `ladder:${value}`, label: `${value}`, label_zh: `${value}`, window_minutes: 10080, used_percent: value, resets_at: NOW + 2 * DAY,
}));

const unconfirmedIdentity = { ...baseAgy.identity, quota_association: "unconfirmed" };
const AGY_STALE_UNCONFIRMED = antigravity(AGY_FOUR, NOW - 4 * HOUR, { attribution_confirmed: false, stale: true, identity: unconfirmedIdentity });

function claudeReadingTimes(fableObservedAt, observedAt = NOW - 11 * 60) {
  return claude(CLAUDE_THREE.map((window) => ({
    ...window, observed_at: window.label === "Fable" ? fableObservedAt : NOW - 2 * HOUR,
  })), observedAt);
}

export const QUOTA_SAMPLES = {
  // 日常：Codex 一个窗口，Claude 三个，Antigravity 四个（归属未确认、已过期）。
  daily: { clients: [codex(CODEX_ONE), claude(CLAUDE_THREE), AGY_STALE_UNCONFIRMED] },
  // Codex 两窗排版对照。
  codexTwo: { clients: [codex(CODEX_TWO), claude(CLAUDE_THREE), antigravity(AGY_FOUR)] },
  codexReported: { clients: [codex(CODEX_REPORTED), claude(CLAUDE_THREE), antigravity(AGY_FOUR)] },
  claudeTwo: { clients: [codex(CODEX_ONE), claude(CLAUDE_TWO), antigravity(AGY_FOUR)] },
  readingTimes: { clients: [codex(CODEX_ONE), claudeReadingTimes(NOW - 5 * 60), antigravity(AGY_FOUR)] },
  readingTimeFallback: { clients: [codex(CODEX_ONE), claudeReadingTimes(null), antigravity(AGY_FOUR)] },
  readingTimeUnknown: { clients: [codex(CODEX_ONE), claudeReadingTimes(null, null), antigravity(AGY_FOUR)] },
  // 同样的四窗，不假设旧共享窗口一定带来源。
  agyNoSource: {
    clients: [
      codex(CODEX_ONE),
      claude(CLAUDE_THREE),
      { ...AGY_STALE_UNCONFIRMED, windows: AGY_STALE_UNCONFIRMED.windows.map(({ source, ...window }) => window) },
    ],
  },
  // 三端都正常、都已确认。
  healthy: { clients: [codex(CODEX_ONE), claude(CLAUDE_THREE), antigravity(AGY_FOUR)] },
  // 三端各处于不同状态：Codex 读取失败但保留了窗口；Claude 登录变化后旧额度失效；Antigravity 此路由不适用。
  mixed: {
    clients: [
      codex(CODEX_ONE, { observed_at: NOW - 2 * HOUR, failure: "probe_failed", stale: true }),
      { ...claude([]), quota_context: { reason: "context_changed", invalidated_at: NOW - 60 }, identity: { ...baseClaude.identity, quota_association: "unconfirmed" } },
      { ...antigravity([]), applicable: false, applicable_reason: "route_conflict", identity: null, observed_at: null, attribution_confirmed: false },
    ],
  },
  owner: {
    clients: [
      codex(CODEX_TWO, { attribution_confirmed: false }),
      claude(CLAUDE_THREE),
      antigravity(AGY_FOUR),
    ],
  },
  // Codex 的归属已确认，关联单独未确认。
  assoc: {
    clients: [
      codex(CODEX_TWO, { identity: { ...baseCodex.identity, quota_association: "unconfirmed" } }),
      claude(CLAUDE_THREE),
      antigravity(AGY_FOUR),
    ],
  },
  both: {
    clients: [
      codex(CODEX_TWO, { attribution_confirmed: false, identity: { ...baseCodex.identity, quota_association: "unconfirmed" } }),
      claude(CLAUDE_THREE),
      antigravity(AGY_FOUR),
    ],
  },
  // 标记最多的情形：Antigravity 四个窗口，同时已过期、最近一次读取失败、账号归属未确认；Claude 三个窗口，已过期且读取失败。
  worst: {
    clients: [
      codex(CODEX_ONE),
      { ...claude(CLAUDE_THREE, NOW - 3 * HOUR), failure: "probe_failed", stale: true },
      { ...AGY_STALE_UNCONFIRMED, failure: "probe_failed" },
    ],
  },
  // 只有一端有数据：Claude 正常，Codex 尚未观测，Antigravity 未在设置中选择（由 reading 排除）。
  single: {
    clients: [
      { ...codex([]), failure: "never_probed", observed_at: null, identity: null },
      claude(CLAUDE_THREE),
      antigravity(AGY_FOUR),
    ],
    reading: ["codex", "claude"],
  },
  // 零、很小的正值与未知。
  tiny: { clients: [codex(CODEX_ONE), claude(TINY_FOUR, NOW - 5 * 60), antigravity(AGY_FOUR)] },
  ladder: { clients: [codex(CODEX_ONE), claude(LADDER, NOW - 5 * 60), antigravity(AGY_FOUR)] },
};
export const QUOTA_SAMPLE_KEYS = Object.keys(QUOTA_SAMPLES);
export const quotaSample = (key) => QUOTA_SAMPLES[key] ?? QUOTA_SAMPLES.daily;
export const quotaReading = (sample) => sample.reading ?? REAL_CLIENTS;

/* ------------------------------------------------------------------ 已保存配置（舞台注入） */

// 这些是往原型里注入的取值，用来看版式规则；不是真实系统编辑器或真实升级的结果。
export const CONFIG_PRESETS = {
  fresh: {},
  missingSecondary: { primary: "codex", secondary: null },
  xlMissingPrimary: { primary: null, secondary: "antigravity" },
  xlMissingSecondary: { primary: "antigravity", secondary: null },
  savedPair: { primary: "antigravity", secondary: "claude" },
  legacyNone: { primary: "claude", secondary: "none" },
  nonePrimary: { primary: "none", secondary: "antigravity" },
  duplicate: { primary: "claude", secondary: "claude" },
  unknownPrimary: { primary: "future-client", secondary: "none" },
  unknownPrimaryClaude: { primary: "future-client", secondary: "claude" },
  unknownSecondary: { primary: "codex", secondary: "future-client" },
};
export const CONFIG_PRESET_KEYS = Object.keys(CONFIG_PRESETS);

/* ------------------------------------------------------------------ 用量发布标本 */

export const USAGE_CLIENTS = CLIENTS.filter((client) => client !== "all");

const pricingOf = (priced, unpriced, identifiers = []) => ({
  pricedEvents: priced, unpricedEvents: unpriced,
  coverage: priced + unpriced === 0 ? 0 : (priced / (priced + unpriced)) * 100,
  identifiers,
});

export function usageView(client, period) {
  const view = widgetScope(client, period);
  // 旧原型的合计和分端用的是各自的演示常数。对照页按同一范围的分端事件聚合。
  const parts = client === "all" ? USAGE_CLIENTS.map((member) => widgetScope(member, period)) : [view];
  const unpriced = parts.reduce((sum, member) => sum + member.pricing.unpricedEvents, 0);
  const priced = view.totals.events - unpriced;
  const identifiers = parts.flatMap((member) => member.pricing.identifiers);
  return { ...view, pricing: pricingOf(priced, unpriced, identifiers), pricingComplete: unpriced === 0 };
}

const zeroTotals = (totals) => Object.fromEntries(Object.keys(totals).map((key) => [key, 0]));
const zeroDay = (item) => ({ ...item, value: 0, totals: zeroTotals(item.totals) });

// 稀疏日桶使 7、20、90 天的走势峰值分别落在三个可手算的日期上。
const UNESTIMATED_TOKENS = {
  "2026-06-15": 12000,
  "2026-08-08": 10000,
  "2026-08-12": 2000,
  "2026-08-13": 8000,
  "2026-08-17": 6000,
  "2026-08-18": 4000,
};

function unestimatedUsage(view) {
  const daily = view.daily.map((day) => {
    const tokens = UNESTIMATED_TOKENS[day.iso] ?? 0;
    const events = tokens > 0 ? 1 : 0;
    const value = tokens > 0 ? null : 0;
    return {
      ...day, value, costIncomplete: tokens > 0,
      totals: { ...zeroTotals(day.totals), tokens, input: tokens, sessions: events, events, cost: value },
    };
  });
  const window = daily.slice(-view.window.length);
  const tokens = window.reduce((sum, day) => sum + day.totals.tokens, 0);
  const events = window.reduce((sum, day) => sum + day.totals.events, 0);
  const peak = window.reduce((best, day) => day.totals.tokens > best.totals.tokens ? day : best);
  return {
    ...view, daily, window, peak,
    totals: { ...zeroTotals(view.totals), tokens, input: tokens, sessions: events, events, cost: null },
    averagePerDay: null, cacheHitShare: 0, hasCostEstimate: false,
    pricing: pricingOf(0, events, ["unpriced-fixture"]), pricingComplete: false,
  };
}

function usageVariant(view, variant) {
  if (variant === "unestimatedTrend") return unestimatedUsage(view);
  if (variant === "idle" || variant === "oneDay") {
    const active = variant === "oneDay" ? view.daily.at(-1) : null;
    const daily = view.daily.map((item) => item === active ? item : zeroDay(item));
    const totals = active?.totals ?? zeroTotals(view.totals);
    return {
      ...view, totals, daily, window: daily.slice(-view.window.length),
      peak: active ?? daily.at(-1), averagePerDay: totals.cost / view.window.length, cacheHitShare: null,
      models: [], clientSubtotals: [], tokenMix: [],
      pricing: pricingOf(totals.events, 0), pricingComplete: true,
    };
  }
  if (variant === "tinyModel" || variant === "microLeader") {
    const weights = variant === "tinyModel" ? [99.76, 0.2, 0.04] : [0.04];
    const models = view.models.slice(0, weights.length).map((item, index) => {
      const share = weights[index];
      return { ...item, share, tokens: Math.round(view.totals.tokens * share / 100), cost: view.totals.cost * share / 100 };
    });
    // 小号压力样本只发布一个模型明细项，分母仍是期间总量。
    if (variant === "microLeader") return { ...view, models };
    const { tokens } = view.totals;
    const fractions = [0.0004, 0.002, 0];
    let remaining = tokens;
    const tokenMix = view.tokenMix.map((item, index) => {
      const value = index === fractions.length ? remaining : Math.round(tokens * fractions[index]);
      remaining -= value;
      return { ...item, value, share: value / tokens * 100 };
    });
    const totals = { ...view.totals, ...Object.fromEntries(tokenMix.map(({ key, value }) => [key, value])) };
    return { ...view, models, totals, tokenMix };
  }
  if (variant === "tokenTie" || variant === "costTie") {
    const peak = view.daily.find((day) => day.iso === "2026-08-17");
    const daily = view.daily.map((day) => {
      if (day.iso !== "2026-08-18") return day;
      if (variant === "tokenTie") {
        const tokens = peak.totals.tokens;
        return { ...day, totals: { ...day.totals, tokens, input: day.totals.input + tokens - day.totals.tokens } };
      }
      return { ...day, value: peak.value, totals: { ...day.totals, cost: peak.totals.cost } };
    });
    return { ...view, daily, window: daily.slice(-view.window.length) };
  }
  const counts = { coverageNone: [0, 0], noEstimate: [0, view.totals.events], rounded: [1, 2499], subpixel: [1, 499] }[variant];
  if (counts) {
    const [priced, unpriced] = counts;
    const shares = [0.04, 0.2, 99.76];
    const quality = variant === "rounded" ? view.quality.map((tier, index) => ({
      ...tier, share: shares[index], cost: view.totals.cost * shares[index] / 100,
    })) : view.quality;
    return {
      ...view, totals: { ...view.totals, events: priced + unpriced },
      quality,
      hasCostEstimate: variant !== "noEstimate",
      pricing: pricingOf(priced, unpriced, unpriced > 0 ? ["unpriced-fixture"] : []),
      pricingComplete: unpriced === 0,
    };
  }
  return view;
}

export function usageSpecimen(client, variant) {
  const views = Object.fromEntries(PERIODS.map((period) => [period, usageVariant(usageView(client, period), variant)]));
  const normal = rhythm[client];
  if (variant !== "idle" && variant !== "oneDay") return { views, rhythm: normal };
  const active = variant === "oneDay";
  const weekday = views.today.daily.at(-1).date.getUTCDay();
  return {
    views,
    rhythm: {
      ...normal,
      activeDays: Number(active), busiestDay: weekday, quietestDay: (weekday + 1) % 7, peakStart: 14, peakEnd: 15,
      cells: normal.cells.map((cell) => ({ ...cell, intensity: active && cell.weekday === weekday && cell.hour === 14 ? 5 : 0 })),
    },
  };
}

/* ------------------------------------------------------------------ 客户端用量对比 */

const wireCosts = (cost, complete) => ({
  provider_cost: complete && cost != null ? String(cost) : null,
  known_provider_cost: cost == null || cost === 0 ? "0.000000000" : String(cost),
  pricing_complete: complete,
});

const wireCoverage = (period, priced, unpriced) => ({
  available: true, item: { period, priced_events: priced, unpriced_events: unpriced },
});

function derived(client, period) {
  const view = usageView(client, period);
  const { pricedEvents: priced, unpricedEvents: unpriced } = view.pricing;
  return {
    periods: {
      available: true,
      item: { period, totals: { tokens: view.totals.tokens, events: view.totals.events, ...wireCosts(view.totals.cost, view.pricingComplete) } },
    },
    pricing: wireCoverage(period, priced, unpriced),
    series: {
      available: true,
      kind: period === "today" ? "hour" : "day",
      items: buckets(client, period).map((bucket) => ({ hour: bucket.hour, date: bucket.date, tokens: bucket.totals.tokens })),
    },
  };
}

const zero = (entry) => ({
  periods: { available: true, item: { period: entry.periods.item.period, totals: { tokens: 0, events: 0, ...wireCosts(0, true) } } },
  pricing: wireCoverage(entry.periods.item.period, 0, 0),
  series: { ...entry.series, items: entry.series.items.map((item) => ({ ...item, tokens: 0 })) },
});

function withPricing(entry, priced, options = {}) {
  const { period, totals } = entry.periods.item;
  const { events = totals.events, knownCost = Number(totals.known_provider_cost), complete = false, series = entry.series } = options;
  const item = { period, totals: { ...totals, events, ...wireCosts(knownCost, complete) } };
  return { ...entry, periods: { ...entry.periods, item }, pricing: wireCoverage(period, priced, events - priced), series };
}

function sample(period, build = (clients) => clients, refresh = "fresh") {
  const clients = Object.fromEntries(REAL_CLIENTS.map((client) => [client, derived(client, period)]));
  const release = build(clients);
  return {
    period, refresh, generatedAgoMinutes: refresh === "old" ? 480 : 5,
    clients: Object.fromEntries(REAL_CLIENTS.map((client) => [client, USAGE_CLIENTS.includes(client) ? release[client] : { scope: false }])),
  };
}

const COMPARE_SAMPLES = {
  // 三端齐全：与 Composition、Magnitude 大号读的是同一份合成用量。
  full: sample("30d"),
  // 一端不可用：Claude 的作用域是占位，数据族标为不可用；client_subtotals 仍有它的全零项。
  oneUnavailable: sample("7d", (clients) => ({
    ...clients,
    claude: { periods: { available: false, item: null }, pricing: { available: false, item: null }, series: { available: false, kind: "day", items: [] } },
  })),
  // 一端是真实的零：数据族可用，所选时段有项，token 与事件都是 0；覆盖没有分母。
  trueZero: sample("7d", (clients) => ({
    ...clients,
    antigravity: zero(clients.antigravity),
  })),
  // 同一发布与时段：完整金额、可信部分、缺失金额。计价次数独立。
  money: sample("7d", (clients) => ({
    codex: withPricing(clients.codex, clients.codex.periods.item.totals.events, { complete: true }),
    claude: withPricing(clients.claude, Math.round(clients.claude.periods.item.totals.events * 0.87), { knownCost: Number(clients.claude.periods.item.totals.known_provider_cost) * 0.87 }),
    antigravity: withPricing(clients.antigravity, 0, { knownCost: null }),
  })),
  // Codex today 取完整仓库夹具的金额与计数形状，另两端用相同字段对照完整零、正部分。
  publishedAmounts: sample("today", (clients) => ({
    codex: {
      periods: { available: true, item: { period: "today", totals: { tokens: 1440, events: 1, ...wireCosts(null, false) } } },
      pricing: wireCoverage("today", 1, 0),
    },
    claude: withPricing(clients.claude, 1, { knownCost: 3.25 }),
    antigravity: zero(clients.antigravity),
  })),
  // 事件数缺失时仍可用各端已发布的完整或部分金额。
  pricingUnavailable: sample("7d", (clients) => ({
    ...clients,
    codex: { ...clients.codex, pricing: { available: false, item: null } },
    claude: { ...clients.claude, pricing: { available: false, item: null } },
  })),
  // 旧快照：没有 Antigravity 的作用域，也没有按时序列；汇总仍可比较。
  oldSnapshot: sample("today", (clients) => ({
    codex: { ...clients.codex, series: undefined },
    claude: { ...clients.claude, series: undefined },
    antigravity: { scope: false },
  })),
  // 同卡对照真实零覆盖、空分母与很小的正值；缺序列仍保留期间金额。
  mixedToday: sample("today", (clients) => ({
    codex: withPricing(clients.codex, 1, { events: 2500, series: null }),
    claude: withPricing(clients.claude, 0, { knownCost: null }),
    antigravity: zero(clients.antigravity),
  })),
  tinyCoverage: sample("today", (clients) => ({
    ...clients,
    codex: withPricing(clients.codex, 1, { events: 500 }),
  })),
  stale: sample("30d", undefined, "old"),
  readFailed: sample("30d", undefined, "readFailed"),
};
export const COMPARE_SAMPLE_KEYS = Object.keys(COMPARE_SAMPLES);
export const compareSample = (key) => COMPARE_SAMPLES[key] ?? COMPARE_SAMPLES.full;
