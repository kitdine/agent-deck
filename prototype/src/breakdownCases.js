// 构成页与归因页条件标本的合成数据。形状参照真实使用，数值全部虚构。
// 每个条件给出完整的一份用量，菜单栏、客户端切换、主金额与两页都从它算，互相加得起来。

import { catalogs } from "./i18n.js";

const row = (model, client, tokens, cost, calls, extra) => ({ model, client, tokens: tokens * 1e6, cost, calls, status: "exact", reasons: [], ...extra });

// 30 天全部：Token 最多的模型不是花钱最多的模型。
const FULL = [
  row("claude-opus-5-5", "claude", 5420, 2048.6, 41280),
  row("gpt-6.2-astra", "codex", 1135, 2326.4, 9460),
  row("gpt-6.2-sol", "codex", 2380, 1142.8, 22140),
  row("claude-fable-5-2", "claude", 640, 512.3, 3105),
  row("claude-sonnet-5-5", "claude", 1260, 397.8, 15870),
  row("gpt-6-luna", "claude", 905, 148.7, 18420),
  row("gpt-6.1-sol", "codex", 118, 73.2, 1204),
  row("gpt-6-luna", "codex", 286, 62.4, 5012),
  row("claude-opus-5", "claude", 74, 44.6, 611),
  row("claude-haiku-5-5", "claude", 214, 41.9, 7733),
  row("gpt-5.6-sol", "codex", 61, 22.1, 702),
  row("gpt-5.5", "codex", 27, 9.8, 318),
  row("claude-sonnet-4-5", "claude", 19, 4.3, 190),
  row("codex-auto-review", "codex", 58, 0, 2260),
];

// 各时段取子集并缩放；系数逐行不同，避免三个时段只是同一张图的比例缩放。
const SLICE = {
  "30d": { rows: 14, factor: () => 1 },
  "7d": { rows: 14, skip: ["gpt-5.5", "claude-sonnet-4-5", "gpt-5.6-sol", "claude-opus-5"], factor: (i) => 0.21 + ((i * 7) % 5) * 0.025 },
  today: { rows: 14, skip: ["gpt-5.5", "claude-sonnet-4-5", "gpt-5.6-sol", "claude-opus-5", "gpt-6.1-sol", "claude-fable-5-2", "claude-haiku-5-5"], factor: (i) => 0.026 + ((i * 3) % 4) * 0.009 },
};

const sliced = (period) =>
  FULL.filter((item) => !SLICE[period].skip?.includes(item.model)).map((item, index) => {
    const factor = SLICE[period].factor(index);
    return { ...item, tokens: Math.round(item.tokens * factor), cost: item.cost * factor, calls: Math.max(1, Math.round(item.calls * factor)) };
  });

// 输入、输出、缓存读、缓存写的占比。Codex 不产生缓存写。
const MIX = {
  claude: { input: 0.0008, output: 0.0046, cacheRead: 0.984, cacheWrite: 0.0106 },
  codex: { input: 0.019, output: 0.005, cacheRead: 0.976, cacheWrite: 0 },
};

const NO_PRICE = { cost: null, status: "none", reasons: ["model_unresolved"] };
const PARTIAL = { status: "partial", reasons: ["partly_unpriced"] };
const unpriced = (model, client, tokens, calls) => row(model, client, tokens, 0, calls, NO_PRICE);
const at = (rows, model, extra) => rows.map((item) => (item.model === model ? { ...item, ...extra } : item));
const LONG = "acme-internal/claude-opus-5-5-long-context-2026-10-preview-eu-west";
// 模型身份层（codex-auto-review-pricing 专题）的固定时钟合成夹具，与
// docs/archive/topics/codex-auto-review-pricing/requirements.md 同名夹具一致。行上的 mappings 即 PricingRow.mappings
// （architecture §A3 的 MappingGroup）：evidence_class、resolved_model、rule_id、effective_from（排序用的真实起点）、
// scope（endpoint + include_channels）、calls、priced_calls、rate_missing_calls，另加显示用的 from_date、until_date（UTC 日历日）。
// 行上的 unmapped_unpriced_calls 与 unmapped_reasons 只统计没经任何映射组解释的调用，悬停的「其余调用」原因只取它们。
// refYear 是夹具时钟所在年，原生用当前时刻所在年；日期范围跨年或不在这一年时写出年份。
//
// F-PRICING-1（时钟 2026-08-18T12:00Z）：acme-route-alias 是只存在于夹具身份表的合成标签，区间为
// 2026-08-12T00:00Z 至 2026-08-18T06:00Z（不含），只适用于已证为官方端点的 API key 调用。02:00 与 05:59:59 两次
// 按 gpt-5.4 计价；06:00 的 1 次端点与凭据同样已证，但不在区间内，未计价。codex-auto-review 没有任何已证实区间。
// noRate 是单元级补充「已证身份但缺费率」：同一区间改为解析到目录中没有的 fixture-unlisted-model。
const API_KEY = { endpoint: "official", include_channels: ["api_key"] };
const VENDOR = "scoped_vendor_identity";
const FIXTURE_MAPPING = {
  evidence_class: VENDOR, resolved_model: "gpt-5.4", rule_id: "fixture.acme-route-alias.gpt-5.4", effective_from: "2026-08-12T00:00:00Z",
  scope: API_KEY, calls: 2, priced_calls: 2, rate_missing_calls: 0, from_date: "2026-08-12", until_date: "2026-08-18",
};
const REST_UNPROVEN = { unmapped_unpriced_calls: 1, unmapped_reasons: ["model_mapping_unproven"] };
const NO_REST = { unmapped_unpriced_calls: 0, unmapped_reasons: [] };
const UNPROVEN = { cost: null, status: "none", reasons: ["model_mapping_unproven"], calls: 1, tokens: 10500 };
export const FIXTURE_ROWS = {
  alias: { ...row("acme-route-alias", "codex", 0.0315, 0.029, 3), status: "partial", reasons: ["model_mapping_unproven"], mappings: [FIXTURE_MAPPING], ...REST_UNPROVEN, refYear: 2026 },
  noRate: {
    ...row("acme-route-alias", "codex", 0.0105, 0, 1), cost: null, status: "none", reasons: ["model_unresolved"], ...NO_REST, refYear: 2026,
    mappings: [{ ...FIXTURE_MAPPING, resolved_model: "fixture-unlisted-model", calls: 1, priced_calls: 0, rate_missing_calls: 1, rule_id: "fixture.acme-route-alias.fixture-unlisted-model" }],
  },
  // 单元级「单笔响应事实且目标缺价」（ux/cli.md 的 invocation-response-fact-no-rate）：没有区间，组只有目标与次数。
  responseFactNoRate: {
    ...row("acme-route-alias", "codex", 0.0105, 0, 1), cost: null, status: "none", reasons: ["model_unresolved"], ...NO_REST, refYear: 2026,
    mappings: [{ evidence_class: "response_fact", resolved_model: "fixture-unlisted-model", rule_id: null, effective_from: null, scope: null, calls: 1, priced_calls: 0, rate_missing_calls: 1, from_date: null, until_date: null }],
  },
};
const FIXTURE_ALIAS = FIXTURE_ROWS.alias;
// F-PRICING-3（时钟 2027-01-02T12:00Z，当天 10 次调用）：relay-pool-alias 两段区间分别解析到 gpt-5.4（2 次）与
// gpt-5.6-luna（1 次，个人订阅），另有 1 次 API key 调用路由未证、未计价；steady-alias 2 次全部经映射计价；
// codex-auto-review 1 次没有区间；fixture-mystery-model 1 次身份表与目录都不认得；gpt-5.4 直接命名 2 次。
// 每次输入 10,000（缓存 8,000）、输出 500：gpt-5.4 每次 0.0145，gpt-5.6-luna 每次 0.00116。
export const F_PRICING_3_ROWS = {
  relay: {
    ...row("relay-pool-alias", "codex", 0.042, 0.03016, 4), status: "partial", reasons: ["model_mapping_unproven"], ...REST_UNPROVEN, refYear: 2027,
    mappings: [
      { evidence_class: VENDOR, resolved_model: "gpt-5.6-luna", rule_id: "fixture.relay-pool-alias.gpt-5.6-luna", effective_from: "2027-01-02T09:00:00Z", scope: { endpoint: "official", include_channels: ["personal_subscription", "api_key"] }, calls: 1, priced_calls: 1, rate_missing_calls: 0, from_date: "2027-01-02", until_date: "2027-01-08" },
      { evidence_class: VENDOR, resolved_model: "gpt-5.4", rule_id: "fixture.relay-pool-alias.gpt-5.4", effective_from: "2026-12-28T00:00:00Z", scope: API_KEY, calls: 2, priced_calls: 2, rate_missing_calls: 0, from_date: "2026-12-28", until_date: "2027-01-02" },
    ],
  },
  steady: {
    ...row("steady-alias", "codex", 0.021, 0.029, 2), ...NO_REST, refYear: 2027,
    mappings: [{ evidence_class: VENDOR, resolved_model: "gpt-5.4", rule_id: "fixture.steady-alias.gpt-5.4", effective_from: "2026-12-01T00:00:00Z", scope: API_KEY, calls: 2, priced_calls: 2, rate_missing_calls: 0, from_date: "2026-12-01", until_date: "2027-01-31" }],
  },
  autoReview: { ...row("codex-auto-review", "codex", 0.0105, 0, 1), ...UNPROVEN },
  mystery: { ...row("fixture-mystery-model", "codex", 0.0105, 0, 1), cost: null, status: "none", reasons: ["model_unresolved"] },
  named: row("gpt-5.4", "codex", 0.021, 0.029, 2),
};
// 架构夹具 A3-SPLIT（architecture §A3，时钟 2027-01-02T12:00Z）：同一标签同一天相接的两段区间，日期相同、真实起点不同，
// 按目标名排序会把第二段排在前面；第二段的目标在 10:00 才有官方覆盖价，组内 1 次缺价、1 次有价；另有 1 次路由未证。
//   S1 [00:00, 09:00) → gpt-5.4：02:00 一次，0.0145；
//   S2 [09:00, 2027-01-09) → fixture-late-model：09:30 缺价，11:00 按覆盖价 0.0048；
//   11:30 API key 路由未证：其余 1 次，model_mapping_unproven。
// 数据里 S2 写在前面，显示按真实起点 S1 在前。
export const F_PRICING_SPLIT_ROWS = {
  split: {
    ...row("split-alias", "codex", 0.042, 0.0193, 4), status: "partial", reasons: ["model_mapping_unproven", "model_unresolved"], ...REST_UNPROVEN, refYear: 2027,
    mappings: [
      { evidence_class: VENDOR, resolved_model: "fixture-late-model", rule_id: "fixture.split-alias.fixture-late-model", effective_from: "2027-01-02T09:00:00Z", scope: API_KEY, calls: 2, priced_calls: 1, rate_missing_calls: 1, from_date: "2027-01-02", until_date: "2027-01-08" },
      { evidence_class: VENDOR, resolved_model: "gpt-5.4", rule_id: "fixture.split-alias.gpt-5.4", effective_from: "2027-01-02T00:00:00Z", scope: API_KEY, calls: 1, priced_calls: 1, rate_missing_calls: 0, from_date: "2027-01-02", until_date: "2027-01-02" },
    ],
  },
};
const MAPPED_ROWS = ["claude-opus-5-5", "gpt-6.2-sol", "codex-auto-review"];

const CASES = {
  full: {},
  // 金额
  partial: { rows: (rows) => at(rows, "claude-opus-5-5", PARTIAL) },
  rowNone: { rows: (rows) => at(rows, "gpt-6.2-sol", NO_PRICE) },
  // 三种金额写法同屏：完整、≈、—
  statuses: {
    rows: (rows) => at(rows.slice(0, 4), "claude-opus-5-5", PARTIAL).map((item, index) => index === 3 ? { ...item, ...NO_PRICE } : item),
  },
  allNone: { rows: (rows) => rows.map((item) => ({ ...item, ...NO_PRICE })) },
  allZero: { rows: () => [row("codex-auto-review", "codex", 1.9, 0, 74)] },
  // 模型数量与名称
  m1: { rows: () => [row("claude-opus-5-5", "claude", 96, 31.42, 803)] },
  m3: { rows: (rows) => rows.filter((item) => ["claude-opus-5-5", "gpt-6.2-astra", "gpt-6.2-sol"].includes(item.model)) },
  // 没有花钱的一行排在前四
  rowZero: { rows: (rows) => rows.filter((item) => ["claude-opus-5-5", "gpt-6.2-astra", "gpt-6.2-sol", "codex-auto-review"].includes(item.model)) },
  m4: { rows: (rows) => rows.filter((item) => ["claude-opus-5-5", "gpt-6.2-astra", "gpt-6.2-sol", "claude-sonnet-5-5"].includes(item.model)) },
  long: { rows: (rows) => at(rows, "claude-opus-5-5", { model: LONG }).slice(0, 6) },
  same: { rows: (rows) => rows.filter((item) => ["gpt-6-luna", "claude-opus-5-5", "gpt-6.2-sol"].includes(item.model)) },
  unknown: { rows: (rows) => at(rows, "gpt-6.2-sol", { model: "", ...NO_PRICE }).slice(0, 4) },
  // F-PRICING-1：合成标签部分按日期映射计价；codex-auto-review 没有已证实区间
  mapped: { rows: (rows) => [...at(rows, "codex-auto-review", UNPROVEN).filter((item) => MAPPED_ROWS.includes(item.model)), FIXTURE_ALIAS] },
  // 只有 codex-auto-review：实际模型未确认，整行没有金额
  mappedNone: { rows: (rows) => at(rows, "codex-auto-review", UNPROVEN).filter((item) => MAPPED_ROWS.includes(item.model)) },
  // F-PRICING-3：同一标签两段区间、全部经映射计价、身份表与目录都不认得的标签
  mappedMulti: { rows: (rows) => [...rows.filter((item) => MAPPED_ROWS.slice(0, 2).includes(item.model)), ...Object.values(F_PRICING_3_ROWS)] },
  // F-PRICING-1 单元级补充：身份已证实，但目标模型没有价格
  mappedNoRate: { rows: (rows) => [...rows.filter((item) => MAPPED_ROWS.slice(0, 2).includes(item.model)), FIXTURE_ROWS.noRate] },
  // A3-SPLIT：同日两段按真实起点排列，组内部分缺价，其余原因只来自没经映射的那 1 次
  mappedSplit: { rows: (rows) => [...rows.filter((item) => MAPPED_ROWS.slice(0, 2).includes(item.model)), F_PRICING_SPLIT_ROWS.split] },
  // 单元级「单笔响应事实且目标缺价」：没有区间的映射组，悬停写出已证目标与缺价，依据是响应自身的记录
  mappedFact: { rows: (rows) => [...rows.filter((item) => MAPPED_ROWS.slice(0, 2).includes(item.model)), FIXTURE_ROWS.responseFactNoRate] },
  // 执行档
  tiersFast: { tiers: { standard: 0.92, fast: 0.08 } },
  tiersUltra: { tiers: { standard: 0.71, fast: 0.22, ultrafast: 0.07 } },
  tiersUnknown: { tiers: { standard: 0.88, fast: 0.09, unknown: 0.03 } },
  // Token 构成
  mixEven: { mix: { input: 0.22, output: 0.09, cacheRead: 0.61, cacheWrite: 0.08 } },
  mixIO: { mix: { input: 0.81, output: 0.19, cacheRead: 0, cacheWrite: 0 } },
  mixTiny: { mix: { input: 0.0004, output: 0.0041, cacheRead: 0.98649, cacheWrite: 0.00901 } },
  mix1h: { mix: { input: 0.0008, output: 0.0046, cacheRead: 0.954, cacheWrite: 0.0406 }, hour: 0.72 },
  // 归因质量与服务商。未归因的调用没有服务商，原生记为 unknown，单独成组。
  qAll: { providers: [["aigocode", "codex", 1, [1, 0, 0]], ["official", "claude", 1, [1, 0, 0]]] },
  qMixed: { providers: [["aigocode", "codex", 0.88, [0.75, 0.25, 0]], ["unknown", "codex", 0.12, [0, 0, 1]], ["official", "claude", 1, [0.78, 0.22, 0]]] },
  qNone: { providers: [["unknown", "codex", 1, [0, 0, 1]], ["unknown", "claude", 1, [0, 0, 1]]] },
  p1: { providers: [["official", "codex", 1, [0.968, 0.032, 0]], ["official", "claude", 1, [0.994, 0.006, 0]]] },
  p4: {
    providers: [
      ["aigocode", "codex", 0.71, [0.968, 0.032, 0]],
      ["official", "codex", 0.29, [1, 0, 0]],
      ["official", "claude", 0.82, [0.994, 0.006, 0]],
      ["acme-internal-gateway-eu-west-production", "claude", 0.16, [0.9, 0.1, 0]],
      ["openrouter", "claude", 0.02, [0, 1, 0]],
    ],
  },
  pTiers: {
    providers: [
      ["aigocode", "codex", 0.9, [0.8, 0.2, 0]],
      ["unknown", "codex", 0.1, [0, 0.3, 0.7]],
      ["official", "claude", 0.96, [0.92, 0.08, 0]],
      ["unknown", "claude", 0.04, [0, 0.2, 0.8]],
    ],
  },
  // 未归因最多，仍排最后
  pUnknown: { providers: [["unknown", "codex", 0.7, [0, 0, 1]], ["aigocode", "codex", 0.3, [1, 0, 0]], ["official", "claude", 1, [1, 0, 0]]] },
  // 一个服务商的模型都没有价格
  pNone: { rows: (rows) => rows.map((item) => (item.client === "codex" ? { ...item, ...NO_PRICE } : item)) },
  // 计价覆盖
  cov1: { rows: (rows) => [...rows, unpriced("customer-ranker-v1", "codex", 34, 1820)] },
  covMany: {
    rows: (rows) => [
      ...rows,
      unpriced("customer-ranker-v1", "codex", 34, 1820),
      unpriced("gpt-6.3-sol-preview", "codex", 120, 3100),
      unpriced("acme-embed-large", "claude", 22, 2400),
      unpriced("acme-rerank-2", "claude", 8, 1650),
      unpriced("qwen-5-coder-480b", "codex", 61, 1900),
      unpriced("deepseek-v5-exp", "codex", 44, 1204),
      unpriced("glm-6-air", "claude", 17, 980),
      unpriced("kimi-k4-thinking", "claude", 29, 860),
    ],
  },
  // 客户端小计
  oneClient: { rows: (rows) => rows.filter((item) => item.client === "claude") },
  // 用量域读不到，面板其余部分照常
  domainMissing: { missing: true },
};

export const BREAKDOWN_CASES = Object.keys(CASES);

// 不指定服务商时：Codex 走 aigocode，Claude 走 official，另有一点未归因。
const PROVIDERS = [["aigocode", "codex", 0.997, [0.968, 0.032, 0]], ["unknown", "codex", 0.003, [0, 0, 1]], ["official", "claude", 1, [0.994, 0.006, 0]]];
const QUALITY = ["determinable", "inferred", "unattributed"];

const rank = { exact: 0, partial: 1, none: 2 };
// 一端的金额按服务商分，再按归因质量分；同名服务商跨客户端合并。
// ownOf 给出一端的 { cost, status }，没有用量的一端为 null。
function providersOf(list, client, ownOf) {
  const merged = new Map();
  for (const [provider, owner, weight, shares] of list) {
    const own = client === "all" || owner === client ? ownOf(owner) : null;
    if (!own) continue;
    const entry = merged.get(provider) ?? { provider, cost: null, status: "none", tiers: QUALITY.map((quality) => ({ quality, cost: null, status: "none" })) };
    const add = (target, share) => {
      if (own.cost == null) return;
      target.cost = (target.cost ?? 0) + own.cost * weight * share;
      target.status = target.status === "partial" || own.status === "partial" ? "partial" : "exact";
    };
    add(entry, 1);
    entry.tiers.forEach((tier, index) => add(tier, shares[index]));
    merged.set(provider, entry);
  }
  // 未知服务商排最后，其余按金额。
  return settle([...merged.values()]).sort((a, b) => (a.provider === "unknown") - (b.provider === "unknown") || (b.cost ?? -1) - (a.cost ?? -1));
}

// 没有分到钱的那一档是确定的 $0.00，不跟着合计写 ≈。
function settle(providers) {
  providers.forEach((item) => item.tiers.forEach((tier) => tier.cost === 0 && (tier.status = "exact")));
  return providers;
}

function qualityOf(providers) {
  return QUALITY.map((quality, index) => {
    const tiers = providers.map((item) => item.tiers[index]).filter((tier) => tier.cost != null);
    if (tiers.length === 0) return { quality, cost: null, status: "none" };
    return { quality, cost: tiers.reduce((sum, tier) => sum + tier.cost, 0), status: tiers.some((tier) => tier.status === "partial") ? "partial" : "exact" };
  });
}

// 覆盖按调用数：没有价格的模型全部算缺，部分缺价的按 3% 算缺。
function coverageOf(rows) {
  const total = rows.reduce((sum, item) => sum + item.calls, 0);
  const missing = rows.reduce((sum, item) => sum + (item.status === "none" ? item.calls : item.status === "partial" ? item.calls * 0.03 : 0), 0);
  return { share: total === 0 ? 100 : (1 - missing / total) * 100, unpriced: [...new Set(rows.filter((item) => item.status !== "exact" && item.model).map((item) => item.model))] };
}

// 合计：全部无价才是无价；有一行不完整，合计就只是已知部分。
function sumOf(rows) {
  const known = rows.filter((item) => item.status !== "none");
  const status = rows.length > 0 && known.length === 0 ? "none" : rows.some((item) => rank[item.status] > 0) ? "partial" : "exact";
  return {
    cost: status === "none" ? null : known.reduce((sum, item) => sum + item.cost, 0),
    tokens: rows.reduce((sum, item) => sum + item.tokens, 0),
    events: rows.reduce((sum, item) => sum + item.calls, 0),
    status,
  };
}

export function breakdownCase(id, client, period) {
  const spec = CASES[id] ?? CASES.full;
  const everything = spec.rows ? spec.rows(sliced(period)) : sliced(period);
  const rows = everything.filter((item) => client === "all" || item.client === client);
  const totals = sumOf(rows);
  const parts = ["input", "output", "cacheRead", "cacheWrite"];
  const mix = Object.fromEntries(
    parts.map((key) => [key, rows.reduce((sum, item) => sum + item.tokens * (spec.mix ?? MIX[item.client])[key], 0)]),
  );
  const tiers = Object.entries(spec.tiers ?? { standard: 1 }).map(([tier, share]) => ({
    tier,
    // 快速档更贵：金额占比高于 Token 占比。
    weight: share * (tier === "fast" ? 1.8 : tier === "ultrafast" ? 2.6 : 1),
    status: totals.status,
  }));
  const providers = providersOf(spec.providers ?? PROVIDERS, client, (owner) => {
    const own = sumOf(everything.filter((item) => item.client === owner));
    return own.tokens === 0 ? null : own;
  });
  const weight = tiers.reduce((sum, item) => sum + item.weight, 0);
  return {
    client,
    period,
    missing: spec.missing === true,
    totals: { ...totals, sessions: Math.max(rows.length, Math.round(totals.events / 340)), projects: Math.min(12, 1 + Math.round(totals.events / 2600)) },
    models: rows,
    providers,
    quality: qualityOf(providers),
    coverage: coverageOf(rows),
    tiers: tiers.map((item) => ({ ...item, cost: totals.status === "none" ? null : (totals.cost * item.weight) / weight })),
    mix: parts.map((key) => ({ key, tokens: Math.round(mix[key]), hour: key === "cacheWrite" && spec.hour ? Math.round(mix[key] * spec.hour) : 0 })),
    clients: ["codex", "claude"].map((name) => ({ client: name, ...sumOf(everything.filter((item) => item.client === name)) })),
  };
}

// 普通标本（没有 ?bd=）也走同一组面板：从共享数据整理成同一形状。
export function breakdownOf(view, statusOf) {
  const status = statusOf(null);
  const rowOf = (item) => {
    const own = statusOf(item);
    return { ...item, cost: own === "none" ? null : item.cost, status: own, calls: Math.round((view.totals.events * item.share) / 100), reasons: own === "none" ? ["model_unresolved"] : own === "partial" ? ["partly_unpriced"] : [] };
  };
  const providers = providersOf(PROVIDERS, view.client, (owner) => {
    const own = statusOf({ client: owner });
    return { cost: own === "none" ? null : view.providerQuality.find((item) => item.provider === owner).cost, status: own };
  });
  return {
    client: view.client,
    period: view.period,
    missing: false,
    totals: { ...view.totals, cost: status === "none" ? null : view.totals.cost, status },
    models: view.models.map(rowOf),
    tiers: view.tiers.map((item) => ({ ...item, cost: status === "none" ? null : item.cost, status })),
    mix: view.tokenMix.map((item) => ({ key: item.key, tokens: item.value, hour: 0 })),
    clients: view.clientSubtotals.map((item) => ({ client: item.client, tokens: item.tokens })),
    providers,
    quality: qualityOf(providers),
    coverage: status === "exact" ? { share: 100, unpriced: [] } : { share: status === "none" ? 0 : view.pricing.coverage, unpriced: view.pricing.identifiers },
  };
}

export const breakdownParams = () => {
  const params = typeof window === "undefined" ? new URLSearchParams() : new URLSearchParams(window.location.search);
  const id = params.get("bd");
  return { id: BREAKDOWN_CASES.includes(id) ? id : null, expanded: params.get("bdExpanded") === "1" };
};

// 覆盖率只有真的全部计价才写 100%，其余向下取一位小数。
export function coverageText(value, lang) {
  return percentText(Math.floor(value * 10 + 1e-6) / 10, lang);
}

// 原生百分比最多一位小数；不为零却会显示成 0% 的写 <0.1%。
export function percentText(value, lang, floor = true) {
  if (value == null) return "—";
  if (floor && value > 0 && value < 0.05) return "<0.1%";
  return new Intl.NumberFormat(catalogs[lang].locale, { style: "percent", maximumFractionDigits: 1 }).format(value / 100);
}

// 占比：没有金额或总额为零时没有占比。
export function shareOf(part, total) {
  return part == null || !total ? null : (part / total) * 100;
}
