// codex-auto-review-pricing 的 CLI 字符标本。数据全部合成，时区固定 UTC，不证明任何运行时行为。
//
// 文本一律由同一份 JSON/DTO 字段经下方的渲染函数生成，所以每个文本标本都能从它旁边的 JSON 复算；
// pricingCli.test.js 逐项断言这一点。
//
// F-PRICING-1（计价依据）：时钟 2026-08-18T12:00:00Z。夹具身份表只含合成标签 acme-route-alias，
// 区间为 2026-08-12T00:00:00Z 至 2026-08-18T06:00:00Z（不含），解析到 gpt-5.4，范围是「端点已证为官方、凭据为 API key」；
// 生产身份表的 codex-auto-review 没有任何已证实区间。每笔调用输入 10,000（缓存 8,000）、输出 500，
// 按 gpt-5.4 的标准费率为 0.014500000。
// F-PRICING-2（价目表时效）：时钟 2027-01-07T12:00:00Z，各场景只改价目表来源记录。
// 两份夹具与 docs/topics/codex-auto-review-pricing/requirements.md 的同名夹具逐项一致。
import { scopeRoute } from "./pricingBasis.js";
import { PRICE_HEALTH_NOW, judgePriceFreshness } from "./priceFreshnessHealth.js";

const SOURCE = "https://example.invalid/fixture-vendor-statement";
const API_KEY_SCOPE = { endpoint: "official", include_channels: ["api_key"] };
const INTERVAL = {
  rule_id: "fixture.acme-route-alias.gpt-5.4",
  effective_from: "2026-08-12T00:00:00Z",
  effective_until: "2026-08-18T06:00:00Z",
  scope: API_KEY_SCOPE,
  sources: [{ url: SOURCE, revision: "fixture", verified_on: "2026-08-18", kind: "vendor_dated" }],
};
const STATEMENTS = [
  { publisher: "OpenAI", url: "https://openai.com/safety-alignment/auto-review/", published_on: "2026-04-30", verified_on: "2026-12-08", quote: "Auto-review uses GPT-5.4 Thinking (low reasoning)." },
  { publisher: "OpenAI", url: "https://x.com/OpenAI/status/2082878180478910571", published_on: "2026-07-30", verified_on: "2026-12-08", quote: "We’re also upgrading Auto-review in the ChatGPT app and Codex CLI from GPT-5.4 to GPT-5.6 Luna." },
];

// 这笔调用可证的路由（architecture §A2「可证路由」），两部分分别取证：
//   endpoint     由现有路由归因给出：official 需 provider=official 且 quality=exact；third_party 需 validThirdPartyRoute；其余为 null；
//   channel      调用级凭据证据：只有请求事实里明写的 pricing.channel（api_key、personal_subscription、enterprise_usd）算数；
//                由路由推定的 personal_subscription、ChatGPT 登录标记都不算，写 null；
//   attribution  路由归因质量，原样输出。
// BILLING PATH 是现有字段，仍按 catalogSubscription 的计费渠道写，与这里的凭据证据不是一回事。
const ROUTE = {
  officialApiKey: { endpoint: "official", channel: "api_key", attribution: "exact" },
  apiKeyUnproven: { endpoint: null, channel: "api_key", attribution: "unattributed" },
  thirdParty: { endpoint: "third_party", channel: "third_party", attribution: "exact" },
  unknown: { endpoint: null, channel: null, attribution: "unattributed" },
  officialSubscription: { endpoint: "official", channel: "personal_subscription", attribution: "exact" },
  // 端点已证为官方，但请求事实里没有凭据证据：计费仍按现有规则推定为个人订阅，身份层视为凭据未证。
  officialNoCredential: { endpoint: "official", channel: null, attribution: "exact" },
};

export const utc = (iso) => iso.replace("T", " ").replace(/(\.\d+)?Z$/, " UTC");
const CHANNEL_TEXT = { api_key: "API key", personal_subscription: "personal subscription", enterprise_usd: "Enterprise USD" };

// 现有 BILLING PATH（pricing_text.go）：渠道标签加路由质量。本专题不改它。
export function billingPathText(route) {
  const label = { api_key: "Official API key", third_party: "Third-party route", enterprise_usd: "Enterprise USD", personal_subscription: "Personal subscription" }[route.channel] ?? "Unverified";
  return `${label} · ${route.attribution[0].toUpperCase()}${route.attribution.slice(1)} attribution`;
}

// 这笔调用自己的路由，用在「区间范围不覆盖这笔调用」的说明里。
export function callRouteText(route) {
  if (route.endpoint === "third_party") return "third-party route";
  if (route.endpoint === "official") return route.channel ? `official ${CHANNEL_TEXT[route.channel]} route` : `official endpoint, credential not proven (${route.attribution})`;
  return `${route.channel ? `${CHANNEL_TEXT[route.channel]}, ` : ""}route not proven official (${route.attribution})`;
}

// MODEL MAPPING 字段，由 model_resolution 生成。没有 model_resolution（client_named_model、免费、未知标签）时不输出。
export function modelMappingLines(resolution) {
  const label = resolution.observed_model;
  const interval = resolution.effective_from ? `${utc(resolution.effective_from)} to ${utc(resolution.effective_until)}` : "";
  const sourceLine = resolution.rule_id ? [`${resolution.rule_id} · ${resolution.sources[0].url}`] : [];
  switch (resolution.state) {
    case "confirmed_alias": {
      const head = `Confirmed alias · ${label} → ${resolution.resolved_model} · ${scopeRoute(resolution.scope, "en")} · ${interval}`;
      return resolution.rate_missing ? [`${head} · no price for ${resolution.resolved_model}`, ...sourceLine] : [head, ...sourceLine];
    }
    case "response_fact":
      return [`Response fact · ${label} → ${resolution.resolved_model} · this response only${resolution.rate_missing ? ` · no price for ${resolution.resolved_model}` : ""}`];
    case "experimental":
      return [`Experimental ID · the vendor publishes no price for ${label}`];
    default:
      if (resolution.unproven_detail === "no_interval") return [`Display name · no source confirms the model behind ${label}`];
      if (resolution.unproven_detail === "outside_interval") return [`Display name · no confirmed interval for ${label} covers this time`];
      return [`Display name · the interval at this time covers the ${scopeRoute(resolution.scope, "en")}; this call: ${callRouteText(resolution.route)}`, ...sourceLine];
  }
}

const field = (label, value) => `  ${label.padEnd(18)}${value}`;
const continuation = (value) => `  ${"".padEnd(18)}${value}`;
const TOKENS = [field("PRIMARY TOKENS", "input 10,000 · cached input 8,000 · output 500"), field("CACHE TOKENS", "read 0 · create 0 · write 5m 0 · write 1h 0 · cache write 0")];

// 调用明细由调用 DTO 生成：event_at、observed_model、cost、priced_model、model_resolution、route、plan_status、components、price_rule。
export function invocationText(index, dto) {
  const lines = [`INVOCATION #${index}`, field("EVENT AT", utc(dto.event_at)), field("MODEL", dto.observed_model), ...(dto.tokens ? TOKENS : [])];
  lines.push(field("COST", dto.cost));
  if (dto.cost === "Unavailable") lines.push(field("UNPRICED", dto.observed_model));
  lines.push(field("OBSERVED MODEL", dto.observed_model));
  if (dto.priced_model) lines.push(field("PRICED MODEL", dto.priced_model));
  if (dto.model_resolution) {
    const [first, ...rest] = modelMappingLines(dto.model_resolution);
    lines.push(field("MODEL MAPPING", first), ...rest.map(continuation));
  }
  if (dto.tokens) lines.push(field("EXECUTED TIER", "Standard"), field("CONTEXT TIER", "Standard"));
  // BILLING PATH 是计费渠道（现有 catalogSubscription），可能与身份层的凭据证据不同。
  lines.push(field("BILLING PATH", billingPathText(dto.billing ?? dto.route)), field("PLAN STATUS", dto.plan_status));
  for (const [label, value] of dto.components ?? []) lines.push(field(label, value));
  if (dto.price_rule) lines.push(field("PRICE RULE", dto.price_rule));
  return lines.join("\n");
}

const GPT54 = [
  ["INPUT", "2000 × 2.5 / 1M = <$0.01 · catalog.gpt-5.4 · https://models.dev/api.json"],
  ["CACHE READ", "8000 × 0.25 / 1M = <$0.01 · catalog.gpt-5.4 · https://models.dev/api.json"],
  ["OUTPUT", "500 × 15 / 1M = <$0.01 · catalog.gpt-5.4 · https://models.dev/api.json"],
];
const unproven = (detail, route, extra = {}) => ({ state: "display_name", evidence_class: "unverifiable", observed_model: "acme-route-alias", resolved_model: null, rule_id: null, effective_from: null, effective_until: null, unproven_detail: detail, route, ...extra });
const inScope = { rule_id: INTERVAL.rule_id, scope: API_KEY_SCOPE, sources: INTERVAL.sources };

const INVOCATIONS = [
  {
    id: "invocation-mapped", title: "E1 · 已映射 · 区间内、端点已证官方、API key", session: "019a0000-0000-7000-8000-00000000f001", index: 1,
    dto: {
      event_at: "2026-08-18T02:00:00Z", observed_model: "acme-route-alias", tokens: true, cost: "USD 0.01", priced_model: "gpt-5.4",
      model_resolution: { state: "confirmed_alias", evidence_class: "scoped_vendor_identity", observed_model: "acme-route-alias", resolved_model: "gpt-5.4", rate_missing: false, ...INTERVAL, route: ROUTE.officialApiKey },
      route: ROUTE.officialApiKey, plan_status: "Metered", components: GPT54, price_rule: `${INTERVAL.rule_id} · ${SOURCE}`,
    },
  },
  {
    id: "invocation-outside", title: "E3 · 同一标签 · 恰在区间终点", session: "019a0000-0000-7000-8000-00000000f001", index: 3,
    dto: { event_at: "2026-08-18T06:00:00Z", observed_model: "acme-route-alias", tokens: true, cost: "Unavailable", model_resolution: unproven("outside_interval", ROUTE.officialApiKey), route: ROUTE.officialApiKey, plan_status: "Metered" },
  },
  {
    id: "invocation-auto-review", title: "E4 · codex-auto-review · 生产条目没有区间", session: "019a0000-0000-7000-8000-00000000f002", index: 1,
    dto: {
      event_at: "2026-08-18T08:00:00Z", observed_model: "codex-auto-review", tokens: true, cost: "Unavailable",
      model_resolution: { ...unproven("no_interval", ROUTE.officialApiKey), observed_model: "codex-auto-review", public_statements: STATEMENTS },
      route: ROUTE.officialApiKey, plan_status: "Metered",
    },
  },
  {
    id: "invocation-api-key-unproven", title: "单元级 · 区间内 · API key 已证、端点未证", session: "<unit fixture>", index: 1,
    dto: { event_at: "2026-08-18T03:00:00Z", observed_model: "acme-route-alias", cost: "Unavailable", model_resolution: unproven("route_not_covered", ROUTE.apiKeyUnproven, inScope), route: ROUTE.apiKeyUnproven, plan_status: "Metered" },
  },
  {
    id: "invocation-third-party", title: "单元级 · 区间内 · 第三方路由", session: "<unit fixture>", index: 1,
    dto: { event_at: "2026-08-18T03:00:00Z", observed_model: "acme-route-alias", cost: "Unavailable", model_resolution: unproven("route_not_covered", ROUTE.thirdParty, inScope), route: ROUTE.thirdParty, plan_status: "Metered" },
  },
  {
    id: "invocation-unknown-route", title: "单元级 · 区间内 · 凭据与端点都不可证", session: "<unit fixture>", index: 1,
    dto: { event_at: "2026-08-18T03:00:00Z", observed_model: "acme-route-alias", cost: "Unavailable", model_resolution: unproven("route_not_covered", ROUTE.unknown, inScope), route: ROUTE.unknown, plan_status: "Unknown" },
  },
  {
    id: "invocation-subscription-out-of-scope", title: "单元级 · 区间内 · 官方端点但凭据不在范围", session: "<unit fixture>", index: 1,
    dto: { event_at: "2026-08-18T03:00:00Z", observed_model: "acme-route-alias", cost: "Unavailable", model_resolution: unproven("route_not_covered", ROUTE.officialSubscription, inScope), route: ROUTE.officialSubscription, plan_status: "Included" },
  },
  {
    id: "invocation-no-rate", title: "单元级 · 身份已证实但目标没有价格", session: "<unit fixture>", index: 1,
    dto: {
      event_at: "2026-08-18T04:00:00Z", observed_model: "acme-route-alias", cost: "Unavailable", priced_model: "fixture-unlisted-model",
      model_resolution: { state: "confirmed_alias", evidence_class: "scoped_vendor_identity", observed_model: "acme-route-alias", resolved_model: "fixture-unlisted-model", rate_missing: true, ...INTERVAL, rule_id: "fixture.acme-route-alias.fixture-unlisted-model", route: ROUTE.officialApiKey },
      route: ROUTE.officialApiKey, plan_status: "Metered",
    },
  },
  {
    id: "invocation-unknown-label", title: "单元级 · 身份表与目录都不认得的标签", session: "<unit fixture>", index: 1,
    dto: { event_at: "2026-08-18T04:30:00Z", observed_model: "fixture-mystery-model", cost: "Unavailable", route: ROUTE.officialApiKey, plan_status: "Metered" },
  },
  {
    id: "invocation-response-fact", title: "单元级 · 单笔响应事实", session: "<unit fixture>", index: 1,
    dto: {
      event_at: "2026-08-18T10:00:00Z", observed_model: "acme-route-alias", cost: "USD 0.01", priced_model: "gpt-5.4",
      model_resolution: { state: "response_fact", evidence_class: "response_fact", observed_model: "acme-route-alias", resolved_model: "gpt-5.4", rate_missing: false, rule_id: null, effective_from: null, effective_until: null, route: ROUTE.officialApiKey },
      route: ROUTE.officialApiKey, plan_status: "Metered",
    },
  },
  {
    // CARP-CLI-R2-F1：区间外的单笔响应事实，目标在目录中没有价格。明细写出已证目标与缺价，不写成未知模型。
    id: "invocation-response-fact-no-rate", title: "单元级 · 单笔响应事实 · 目标没有价格", session: "<unit fixture>", index: 1,
    dto: {
      event_at: "2026-08-18T10:30:00Z", observed_model: "acme-route-alias", cost: "Unavailable", priced_model: "fixture-unlisted-model",
      model_resolution: { state: "response_fact", evidence_class: "response_fact", observed_model: "acme-route-alias", resolved_model: "fixture-unlisted-model", rate_missing: true, rule_id: null, effective_from: null, effective_until: null, route: ROUTE.officialApiKey },
      route: ROUTE.officialApiKey, plan_status: "Metered",
    },
  },
  {
    // CARP-ARCH-R1-F2：端点已证为官方但没有凭据证据。计费照旧推定为个人订阅（BILLING PATH、PLAN STATUS 不变），
    // 身份层不把这个推定当凭据，区间内也不命中。
    id: "invocation-official-no-credential", title: "单元级 · 区间内 · 官方端点但没有凭据证据", session: "<unit fixture>", index: 1,
    dto: { event_at: "2026-08-18T03:00:00Z", observed_model: "acme-route-alias", cost: "Unavailable", model_resolution: unproven("route_not_covered", ROUTE.officialNoCredential, inScope), route: ROUTE.officialNoCredential, billing: { channel: "personal_subscription", attribution: "exact" }, plan_status: "Included" },
  },
  {
    // 免费政策先于身份层：原始标签是 codex-auto-review、没有活动标记，但带 response_fact。免费识别看原始标签，所以仍是 $0。
    id: "invocation-free-response-fact", title: "单元级 · 免费 × 响应事实（时钟 2026-10-07）", session: "<unit fixture>", index: 1,
    dto: {
      event_at: "2026-10-07T00:00:00Z", observed_model: "codex-auto-review", cost: "USD 0.00", priced_model: "gpt-5.4",
      route: ROUTE.officialSubscription, plan_status: "Auto-review · No extra charge · No quota used · openai.codex.guardian.free.2026-10-06",
    },
  },
];

const invocationJson = (dto) => JSON.stringify({
  observed_model: dto.observed_model,
  priced_model: dto.priced_model ?? null,
  ...(dto.model_resolution ? { model_resolution: dto.model_resolution } : {}),
}, null, 2);

// stats 与 summary 共用的两份 DTO（StatsReport 与 Summary 都带；architecture §A3「映射组」）：
//   mapped_models[]：client、model（观测名）与映射组字段 evidence_class、resolved_model、rule_id、effective_from、effective_until、
//     scope、calls、priced_calls、rate_missing_calls。response_fact 组没有区间，rule_id、effective_*、scope 为 null。
//     次序：按 model；同一 model 内区间组按 effective_from 的 instant、再按 resolved_model，response_fact 组排在区间组之后。
//   unpriced_models[]：client、model、missing_components（现有，覆盖该 model 全部未计价调用）；新增 unmapped_unpriced_calls、
//     unmapped_reasons（只来自该 model 没经任何映射组解释、仍未计价的调用）。按 client、model 升序（现有次序）。
// 组内恒等式：calls = priced_calls + rate_missing_calls + 其余（缺其他价格组件）。
// 文本次序固定：先逐项 MAPPED，再一行 UNPRICED；unpriced_models 为空时不输出 UNPRICED 行，沿用主线。
const MAPPED_BASE = { evidence_class: "scoped_vendor_identity", rate_missing_calls: 0 };
export const F1_MAPPED_MODELS = [
  { client: "codex", model: "acme-route-alias", ...MAPPED_BASE, resolved_model: "gpt-5.4", rule_id: INTERVAL.rule_id, effective_from: INTERVAL.effective_from, effective_until: INTERVAL.effective_until, scope: API_KEY_SCOPE, calls: 2, priced_calls: 2 },
];
export const F1_UNPRICED_MODELS = [
  { client: "codex", model: "acme-route-alias", missing_components: ["model_mapping_unproven"], unmapped_unpriced_calls: 1, unmapped_reasons: ["model_mapping_unproven"] },
  { client: "codex", model: "codex-auto-review", missing_components: ["model_mapping_unproven"], unmapped_unpriced_calls: 1, unmapped_reasons: ["model_mapping_unproven"] },
];

// CARP-CLI-R2-F1 的汇总负例对：同一时段内，acme-route-alias 只有一笔区间外的单笔响应事实，已证目标 fixture-unlisted-model 缺价；
// fixture-mystery-model 是身份表与目录都不认得的标签。两者都写进 UNPRICED，但短语不同。
export const RESPONSE_FACT_MAPPED_MODELS = [
  { client: "codex", model: "acme-route-alias", evidence_class: "response_fact", resolved_model: "fixture-unlisted-model", rule_id: null, effective_from: null, effective_until: null, scope: null, calls: 1, priced_calls: 0, rate_missing_calls: 1 },
];
export const RESPONSE_FACT_UNPRICED_MODELS = [
  { client: "codex", model: "acme-route-alias", missing_components: ["model_unresolved"], unmapped_unpriced_calls: 0, unmapped_reasons: [] },
  { client: "codex", model: "fixture-mystery-model", missing_components: ["model_unresolved"], unmapped_unpriced_calls: 1, unmapped_reasons: ["model_unresolved"] },
];

// 架构夹具 A3-SPLIT（与 breakdownCases.js 的 F_PRICING_SPLIT_ROWS、widgetPricing.js 的 split 场景同一组调用）。
// 数据里 S2 写在前面；DTO 与文本按真实起点排列，S1 在前。
const SPLIT_SCOPE = API_KEY_SCOPE;
export const SPLIT_MAPPED_MODELS = [
  { client: "codex", model: "split-alias", ...MAPPED_BASE, resolved_model: "fixture-late-model", rule_id: "fixture.split-alias.fixture-late-model", effective_from: "2027-01-02T09:00:00Z", effective_until: "2027-01-09T00:00:00Z", scope: SPLIT_SCOPE, calls: 2, priced_calls: 1, rate_missing_calls: 1 },
  { client: "codex", model: "split-alias", ...MAPPED_BASE, resolved_model: "gpt-5.4", rule_id: "fixture.split-alias.gpt-5.4", effective_from: "2027-01-02T00:00:00Z", effective_until: "2027-01-02T09:00:00Z", scope: SPLIT_SCOPE, calls: 1, priced_calls: 1 },
];
export const SPLIT_UNPRICED_MODELS = [
  { client: "codex", model: "split-alias", missing_components: ["model_mapping_unproven", "model_unresolved"], unmapped_unpriced_calls: 1, unmapped_reasons: ["model_mapping_unproven"] },
];

const isFact = (item) => item.evidence_class === "response_fact";
// 三端共用的组次序（与 pricingBasis.js 的 orderedMappings 同一规则，外层再按 model）。
export function orderedMappedModels(mapped) {
  return [...mapped].sort((a, b) => a.model.localeCompare(b.model)
    || Number(isFact(a)) - Number(isFact(b))
    || (isFact(a) ? 0 : Date.parse(a.effective_from) - Date.parse(b.effective_from))
    || a.resolved_model.localeCompare(b.resolved_model));
}

const REASON_PRIORITY = ["model_experimental", "model_mapping_unproven", "model_unresolved"];
export function primaryReason(codes) {
  return REASON_PRIORITY.find((code) => codes.includes(code)) ?? codes[0] ?? null;
}
const plural = (n, one, many) => `${n} ${n === 1 ? one : many}`;
export function mappedLine(item) {
  const other = item.calls - item.priced_calls - item.rate_missing_calls;
  const rate = item.rate_missing_calls === 0 ? "" : item.rate_missing_calls === item.calls ? ` · no price for ${item.resolved_model}` : ` · ${item.rate_missing_calls} without a price for ${item.resolved_model}`;
  const rest = other > 0 ? ` · ${other} with other components unpriced` : "";
  const basis = isFact(item)
    ? "response fact, per response"
    : `${scopeRoute(item.scope, "en")} · ${utc(item.effective_from)} to ${utc(item.effective_until)} · ${item.rule_id}`;
  return `${item.model} → ${item.resolved_model} · ${plural(item.calls, "call", "calls")} · ${basis}${rate}${rest}`;
}
// UNPRICED 的原因短语只看两组字段，不看 missing_components 的总和：
//   1. unmapped_reasons 非空：按优先级取主原因，短语说的是没经映射的那部分调用；
//   2. 否则，该 model 有 rate_missing_calls > 0 的映射组：「confirmed model has no price」，说的是已证目标缺价；
//   3. 其余（只缺其他价格组件）：只写 model。
const PHRASE = { model_experimental: "experimental model", model_mapping_unproven: "model not confirmed", model_unresolved: "no price for this model" };
// 空模型名沿用主线 782fbcbd 的 modelNotRecordedText（pricing_text.go）：写 (no model)，JSON 的 model 仍为空串（CARP-CLI-R3-F1）。
export const MODEL_NOT_RECORDED = "(no model)";
export const modelShown = (model) => (model === "" ? MODEL_NOT_RECORDED : model);
export function unpricedText(unpriced, mapped) {
  return unpriced.map((item) => {
    const name = modelShown(item.model);
    const primary = primaryReason(item.unmapped_reasons ?? []);
    if (primary && PHRASE[primary]) return `${name} (${PHRASE[primary]})`;
    if (primary) return name;
    const confirmedNoRate = mapped.some((entry) => entry.client === item.client && entry.model === item.model && entry.rate_missing_calls > 0);
    return confirmedNoRate ? `${name} (confirmed model has no price)` : name;
  }).join(", ");
}
export function mappingSummaryLines(label, mapped, unpriced) {
  const lines = orderedMappedModels(mapped).map((item) => `${label("MAPPED")}${mappedLine(item)}`);
  return unpriced.length === 0 ? lines : [...lines, `${label("UNPRICED")}${unpricedText(unpriced, mapped)}`];
}

const statsText = `MODELS ─────────────────────────────────────────────────────────────
acme-route-alias        ██████████████████████··············  60.0%
TOKENS      31.5K  COST       ≈$0.03  STATUS   PARTIAL  SESSIONS      1
codex-auto-review       ███████·····························  20.0%
TOKENS      10.5K  COST  unavailable  STATUS  UNPRICED  SESSIONS      1
gpt-5.4                 ███████·····························  20.0%
TOKENS      10.5K  COST        $0.01  STATUS    PRICED  SESSIONS      1
…
${mappingSummaryLines((name) => `${name.padEnd(9)}`, F1_MAPPED_MODELS, F1_UNPRICED_MODELS).join("\n")}`;

const summaryText = `📊 USAGE SUMMARY
${["COST                     ≈$0.04", ...mappingSummaryLines((name) => name.padEnd(25), F1_MAPPED_MODELS, F1_UNPRICED_MODELS)].join("\n")}
EVENTS                   5
EXACT ATTRIBUTION        4
ESTIMATED ATTRIBUTION    0
UNATTRIBUTED ATTRIBUTION 1
WARNINGS                 -
…`;

const reportJson = (mapped = F1_MAPPED_MODELS, unpriced = F1_UNPRICED_MODELS) => JSON.stringify({ mapped_models: orderedMappedModels(mapped), unpriced_models: unpriced }, null, 2);

// CARP-CLI-R2-F1 汇总负例：已证目标缺价与未知标签同在 UNPRICED，短语不同。
const summaryResponseFactText = `📊 USAGE SUMMARY
${["COST                     unavailable", ...mappingSummaryLines((name) => name.padEnd(25), RESPONSE_FACT_MAPPED_MODELS, RESPONSE_FACT_UNPRICED_MODELS)].join("\n")}
EVENTS                   2
EXACT ATTRIBUTION        2
ESTIMATED ATTRIBUTION    0
UNATTRIBUTED ATTRIBUTION 0
WARNINGS                 -
…`;

// PR #122 的输入（CARP-CLI-R3-F1）：Antigravity 一笔没有模型名的调用，缺 output 价格。两个报告的新 UNPRICED 行都写 (no model)；
// PR122 已有的 UNPRICED MODELS 条目照旧写 Antigravity/(no model) · output。doctor --full 的 model_not_recorded 仍是独立的信息行。
export const NO_MODEL_UNPRICED_MODELS = [
  { client: "antigravity", model: "", missing_components: ["output"], unmapped_unpriced_calls: 1, unmapped_reasons: [] },
];
// 新行在覆盖区块末尾，位于 PR122 的 UNPRICED MODELS 列表之后。
const statsNoModelText = `…
UNPRICED MODELS
Antigravity/(no model) · output
…
${mappingSummaryLines((name) => `${name.padEnd(9)}`, [], NO_MODEL_UNPRICED_MODELS).join("\n")}`;
const summaryNoModelText = `📊 USAGE SUMMARY
…
${mappingSummaryLines((name) => name.padEnd(25), [], NO_MODEL_UNPRICED_MODELS).join("\n")}
EVENTS                   1
…`;
// doctor --full 的三行，格式同 renderDoctorText（main.go）：没有模型名的调用不计入 unpriced_models。
export const NO_MODEL_DOCTOR_CHECKS = [
  { name: "price_provenance", status: "ok" },
  { name: "unpriced_models", status: "ok" },
  { name: "model_not_recorded", status: "ok", code: "model_not_recorded", count: 1 },
];
export function doctorCheckLine(check) {
  const details = [check.code, check.count ? `count=${check.count}` : null].filter(Boolean);
  return `${check.name}: ${check.status}${details.length > 0 ? ` (${details.join("; ")})` : ""}`;
}

// A3-SPLIT：时钟 2027-01-02T12:00:00Z，4 次调用、2 次计价、合计 0.0193。
const statsSplitText = `MODELS ─────────────────────────────────────────────────────────────
split-alias             ████████████████████████████████████ 100.0%
TOKENS      42.0K  COST       ≈$0.02  STATUS   PARTIAL  SESSIONS      1
…
${mappingSummaryLines((name) => `${name.padEnd(9)}`, SPLIT_MAPPED_MODELS, SPLIT_UNPRICED_MODELS).join("\n")}`;

const identityStatus = { schema_version: 1, sha256: "<sha256 of model-identities.json>", entries: 1, intervals: 0, unpriced_targets: 0 };
const priceStatusIdentityText = `bundled-models-dev-g26138d4ec2be · 80 tariff rules · f48c559e…
model identities · ${identityStatus.entries} entry · ${identityStatus.intervals} confirmed intervals · ${identityStatus.unpriced_targets} targets without a price · ${identityStatus.sha256}`;

const AUTO_REVIEW_IDENTITY = { id: "openai.codex.auto-review", client: "codex", label: "codex-auto-review", state: "display_name", used_for_pricing: false, intervals: [], public_statements: STATEMENTS };
const ACME_IDENTITY = {
  id: "fixture.acme-route-alias", client: "codex", label: "acme-route-alias", state: "display_name", used_for_pricing: true,
  intervals: [{ id: INTERVAL.rule_id, resolves_to: "gpt-5.4", target_priced: true, effective_from: INTERVAL.effective_from, effective_until: INTERVAL.effective_until, scope: API_KEY_SCOPE, sources: INTERVAL.sources }],
  public_statements: [],
};
export function identityNoteText(identity, priceRows = []) {
  if (identity.intervals.length === 0) {
    return [
      `${identity.label} · Display name · no confirmed model, not priced`,
      "  Public statements (not used for pricing):",
      ...identity.public_statements.map((item) => `    ${item.publisher} ${item.published_on} · "${item.quote}" · ${item.url}`),
      `  No price rows match ${identity.label}.`,
    ].join("\n");
  }
  return [
    ...priceRows,
    `${identity.label} · Display name · ${identity.intervals.length} confirmed ${identity.intervals.length === 1 ? "interval" : "intervals"}`,
    ...identity.intervals.map((item) => `  → ${item.resolves_to} · ${scopeRoute(item.scope, "en")} · ${utc(item.effective_from)} to ${utc(item.effective_until)} · ${item.id} · ${item.sources[0].url}${item.target_priced ? "" : ` · no price for ${item.resolves_to}`}`),
  ].join("\n");
}

// 标本的 JSON 命令是「agentdeck --format json 」加上文本命令去掉 agentdeck 之后的参数，两者参数相同。
export const jsonCommandArgs = (command) => command.replace(/^agentdeck /, "");
export const jsonCommandOf = (command) => `agentdeck --format json ${jsonCommandArgs(command)}`;

export const PRICING_CLI_MAPPING = [
  ...INVOCATIONS.map((item) => ({
    id: item.id, title: item.title, command: `agentdeck session show ${item.session} --tokens`,
    text: invocationText(item.index, item.dto), json: invocationJson(item.dto), dto: item.dto, index: item.index,
  })),
  { id: "stats", title: "usage stats · 摘录", command: "agentdeck usage stats --period today", text: statsText, json: reportJson() },
  { id: "summary", title: "usage summary · 摘录", command: "agentdeck usage summary daily", text: summaryText, json: reportJson() },
  {
    id: "summary-response-fact", title: "usage summary · 单元级 · 单笔响应事实缺价 × 未知标签", command: "agentdeck usage summary daily",
    text: summaryResponseFactText, json: reportJson(RESPONSE_FACT_MAPPED_MODELS, RESPONSE_FACT_UNPRICED_MODELS),
  },
  { id: "stats-no-model", title: "usage stats · PR #122 输入 · 没有模型名", command: "agentdeck usage stats --period today", text: statsNoModelText, json: reportJson([], NO_MODEL_UNPRICED_MODELS) },
  { id: "summary-no-model", title: "usage summary · PR #122 输入 · 没有模型名", command: "agentdeck usage summary daily", text: summaryNoModelText, json: reportJson([], NO_MODEL_UNPRICED_MODELS) },
  {
    id: "doctor-full-no-model", title: "doctor --full · PR #122 输入 · model_not_recorded 独立成行", command: "agentdeck doctor --full",
    text: ["…", ...NO_MODEL_DOCTOR_CHECKS.map(doctorCheckLine)].join("\n"), json: JSON.stringify({ checks: NO_MODEL_DOCTOR_CHECKS }, null, 2),
  },
  {
    id: "stats-split", title: "usage stats · 架构夹具 A3-SPLIT · 同日两段、组内部分缺价", command: "agentdeck usage stats --period today",
    text: statsSplitText, json: reportJson(SPLIT_MAPPED_MODELS, SPLIT_UNPRICED_MODELS),
  },
  { id: "price-list", title: "price list · 生产条目没有区间", command: "agentdeck price list codex-auto-review", text: identityNoteText(AUTO_REVIEW_IDENTITY), json: JSON.stringify({ identities: [AUTO_REVIEW_IDENTITY] }, null, 2) },
  {
    id: "price-list-mapped", title: "price list · 夹具条目有区间", command: "agentdeck price list acme-route-alias",
    text: identityNoteText(ACME_IDENTITY, ["(gpt-5.4 rows, the same as agentdeck price list gpt-5.4)"]),
    json: JSON.stringify({ identities: [ACME_IDENTITY] }, null, 2),
  },
  { id: "price-status-identity", title: "price status · 身份表摘要行", command: "agentdeck price status", text: priceStatusIdentityText, json: JSON.stringify({ model_identities: identityStatus }, null, 2) },
];

export const PRICING_CLI_FIXTURE = { STATEMENTS, AUTO_REVIEW_IDENTITY, ACME_IDENTITY, identityStatus };

// ---------------------------------------------------------------- 成员 B：价目表时效

const statusHead = `+-----------+--------+------------+
| STATUS    | MODELS | COMPONENTS |
+-----------+--------+------------+
| available | 312    | 1302       |
+-----------+--------+------------+
`;

const LOWER_BOUND_NOTE = "file import, or recorded before AgentDeck kept confirmations";
const ERROR_TEXT = { network: "network unavailable", http_status: "server returned an error", invalid_catalog: "invalid catalog", storage: "could not save" };
const days = (n) => (n === 1 ? "1 day" : `${n} days`);
const HOUR = 3600 * 1000;

// 失败是否计入：与健康行同一条规则（priceFreshnessHealth.js）。依据时刻可比较时，失败晚于依据或失败没有时刻才算；
// 时刻异常时只要最近一次尝试失败就算。
export function failureCounts(f) {
  if (f.last_update.outcome !== "failed") return false;
  if (f.state === "unknown") return true;
  return f.last_update.at == null || Date.parse(f.last_update.at) > Date.parse(f.basis_at);
}

function ageLine(f) {
  if (f.state === "unknown") {
    if (f.unknown_reason === "time_missing") return "unknown · the catalog has no usable recorded time";
    const which = f.basis === "content_lower_bound" ? "the first-seen time" : "the last online confirmation";
    return `unknown · ${which} (${utc(f.basis_at)}) is later than this Mac's clock`;
  }
  const lower = f.basis === "content_lower_bound";
  const stale = f.state === "stale" ? " · STALE (over 30 days)" : "";
  if (lower) {
    const age = f.age_days === 0 ? "less than a day on this Mac" : `at least ${days(f.age_days)}`;
    return f.state === "stale" ? `${age}${stale} · NO ONLINE CONFIRMATION ON RECORD` : `${age} · NO ONLINE CONFIRMATION ON RECORD (${LOWER_BOUND_NOTE})`;
  }
  const age = f.age_days === 0 ? "less than a day" : days(f.age_days);
  return `${age} since last online confirmation${stale || " · stale after 30 days"}`;
}

function lastUpdateLine(u) {
  if (u.outcome === "none") return "none recorded";
  const how = u.acquisition === "file" ? "file import (does not confirm)" : "download";
  const when = u.at ? utc(u.at) : "(time not recorded)";
  return u.outcome === "failed" ? `failed ${when} · ${how} · ${ERROR_TEXT[u.error_class]} · catalog unchanged` : `succeeded ${when} · ${how}`;
}

function hintLine(f) {
  const failed = failureCounts(f);
  const again = f.last_update.error_class === "network" ? "again when the network is available" : "again";
  if (f.state === "unknown") {
    if (f.unknown_reason === "time_in_future") return "Check the system clock, then run `agentdeck price update`.";
    return failed ? `Run \`agentdeck price update\` ${again}.` : "Run `agentdeck price update` to download and confirm the current models.dev catalog.";
  }
  if (f.state === "stale") {
    return `New models may be unpriced and recent price changes are not reflected. ${failed ? `Run \`agentdeck price update\` ${again}.` : "Run `agentdeck price update` to download and confirm the current models.dev catalog."}`;
  }
  if (f.state === "unverified") return `No online confirmation is on record for this content. Run \`agentdeck price update\` ${failed ? `${again} ` : ""}to confirm it online.`;
  return failed ? `The catalog is still within 30 days. Run \`agentdeck price update\` ${again}.` : null;
}

// price status 的时效行，全部由 freshness JSON 生成。
export function freshnessText(f) {
  const lines = [`CATALOG AGE       ${ageLine(f)}`];
  const confirmed = f.confirmed_online_at
    ? `${utc(f.confirmed_online_at)} · ${f.confirmation_source === "bundled_snapshot" ? "bundled snapshot" : `price update download${f.first_seen_at && f.first_seen_at < f.confirmed_online_at ? " (content unchanged)" : ""}`}`
    : "none on record for this content";
  lines.push(`CONFIRMED ONLINE  ${confirmed}`);
  if (f.first_seen_at) lines.push(`FIRST SEEN        ${utc(f.first_seen_at)}`);
  lines.push(`LAST UPDATE       ${lastUpdateLine(f.last_update)}`);
  const hint = hintLine(f);
  return hint ? [...lines, hint].join("\n") : lines.join("\n");
}

// 由来源记录推出 freshness 对象（与 architecture.md §B2 同一规则）。
function freshness({ now = "2027-01-07T12:00:00Z", confirmedAt = null, source = null, firstSeen, basisMissing = false, lastUpdate = { outcome: "none" } }) {
  const basis = basisMissing ? "none" : confirmedAt ? "online_confirmation" : "content_lower_bound";
  const basisAt = basisMissing ? null : confirmedAt ?? firstSeen;
  const base = { basis, basis_at: basisAt, confirmed_online_at: confirmedAt, confirmation_source: source, first_seen_at: firstSeen ?? null, stale_after_days: 30 };
  if (basisMissing || Date.parse(basisAt) > Date.parse(now)) {
    return { state: "unknown", unknown_reason: basisMissing ? "time_missing" : "time_in_future", ...base, age_days: null, age_is_lower_bound: basis === "content_lower_bound", stale_at: null, last_update: lastUpdate };
  }
  const age = Date.parse(now) - Date.parse(basisAt);
  const state = age > 720 * HOUR ? "stale" : basis === "online_confirmation" ? "current" : "unverified";
  const staleAt = new Date(Date.parse(basisAt) + 720 * HOUR).toISOString().replace(".000Z", "Z");
  return { state, ...base, age_days: Math.floor(age / (24 * HOUR)), age_is_lower_bound: basis === "content_lower_bound", stale_at: staleAt, last_update: lastUpdate };
}

const BUNDLED = { confirmedAt: "2026-11-30T14:26:17Z", source: "bundled_snapshot", firstSeen: "2026-11-30T14:26:17Z" };
const DOWNLOADED = { confirmedAt: "2026-12-20T09:10:02Z", source: "download", firstSeen: "2026-12-20T09:10:02Z" };
const NET_FAIL = { outcome: "failed", at: "2027-01-07T11:30:05Z", acquisition: "download", error_class: "network" };

const FRESHNESS_SCENARIOS = [
  ["bundled-stale", "内置快照 · 过期", freshness(BUNDLED)],
  ["download-current", "联网下载 · 未过期", freshness({ ...DOWNLOADED, lastUpdate: { outcome: "succeeded", at: "2026-12-20T09:10:02Z", acquisition: "download" } })],
  ["redownload-same", "同内容重新下载 · 恢复", freshness({ confirmedAt: "2027-01-07T11:00:00Z", source: "download", firstSeen: "2026-11-01T08:00:00Z", lastUpdate: { outcome: "succeeded", at: "2027-01-07T11:00:00Z", acquisition: "download" } })],
  ["file-unverified", "文件导入 · 未经核实", freshness({ firstSeen: "2027-01-04T18:00:41Z", lastUpdate: { outcome: "succeeded", at: "2027-01-04T18:00:41Z", acquisition: "file" } })],
  ["file-of-confirmed", "文件导入了已在线确认的内容", freshness({ ...DOWNLOADED, lastUpdate: { outcome: "succeeded", at: "2027-01-06T10:00:00Z", acquisition: "file" } })],
  // CARP-ARCH-R1-F5：用 --file 导入与内置快照相同的原始字节。确认按内容摘要选取，沿用内置快照的确认时刻（已过期），不降为下限。
  ["file-of-bundled", "文件导入了内置快照的相同字节", freshness({ ...BUNDLED, lastUpdate: { outcome: "succeeded", at: "2027-01-05T08:00:00Z", acquisition: "file" } })],
  ["file-reimported-stale", "同一文件反复导入 · 下限已过期", freshness({ firstSeen: "2026-11-20T07:00:00Z", lastUpdate: { outcome: "succeeded", at: "2027-01-07T08:00:00Z", acquisition: "file" } })],
  ["update-failed", "过期 · 上次更新失败", freshness({ ...BUNDLED, lastUpdate: NET_FAIL })],
  ["legacy-unverified", "升级前的旧记录", freshness({ firstSeen: "2026-12-30T16:00:00Z" })],
  // 只经文件导入的内容之后又有一次下载失败：最近一次尝试被覆盖成失败，提示仍只依据「没有在线确认记录」，不猜内容来源。
  ["lower-bound-then-failed", "下限 · 之后一次下载失败覆盖了最近尝试", freshness({ firstSeen: "2027-01-04T18:00:41Z", lastUpdate: NET_FAIL })],
  ["alternation-redownload", "来源交替 · 文件 B 之后重新下载 A", freshness({ confirmedAt: "2027-01-07T09:00:00Z", source: "download", firstSeen: "2026-12-20T09:10:02Z", lastUpdate: { outcome: "succeeded", at: "2027-01-07T09:00:00Z", acquisition: "download" } })],
  ["current-failed", "未过期 · 上次更新失败", freshness({ ...DOWNLOADED, lastUpdate: NET_FAIL })],
  ["current-one-day", "未过期 · 恰好 1 天", freshness({ confirmedAt: "2027-01-06T10:00:00Z", source: "download", firstSeen: "2027-01-06T10:00:00Z", lastUpdate: { outcome: "succeeded", at: "2027-01-06T10:00:00Z", acquisition: "download" } })],
  ["failed-no-time", "未过期 · 失败记录没有时刻", freshness({ confirmedAt: "2027-01-07T02:00:00Z", source: "download", firstSeen: "2026-12-20T09:10:02Z", lastUpdate: { outcome: "failed", at: null, acquisition: "download", error_class: "http_status" } })],
  ["time-missing", "时刻缺失 · 渲染器单元样板（不是命令输出）", freshness({ basisMissing: true, firstSeen: null })],
  ["time-missing-failed", "时刻缺失 · 上次更新失败 · 渲染器单元样板（不是命令输出）", freshness({ basisMissing: true, firstSeen: null, lastUpdate: { outcome: "failed", at: "2026-12-31T23:30:00Z", acquisition: "download", error_class: "network" } })],
  ["unknown", "确认时刻晚于本机时间", freshness({ confirmedAt: "2027-02-01T00:00:00Z", source: "download", firstSeen: "2027-02-01T00:00:00Z", lastUpdate: { outcome: "succeeded", at: "2027-02-01T00:00:00Z", acquisition: "download" } })],
  ["future-first-seen-failed", "首次出现时刻晚于本机 · 上次更新失败", freshness({ firstSeen: "2027-02-01T00:00:00Z", lastUpdate: NET_FAIL })],
];

// CARP-CLI-R4-F2：doctor 头部只写非零 count。没有 reason 的正常行同样带天数；与 F-PRICING-2「下载」同一输入（18 天）。
export const DOCTOR_DOWNLOAD_CURRENT = judgePriceFreshness({
  basisAt: "2026-12-20T09:10:02Z", ageBasis: "online_confirmation", lastUpdate: { outcome: "succeeded", at: "2026-12-20T09:10:02Z" },
}, PRICE_HEALTH_NOW);

// 「时刻缺失」两个场景是 architecture §B2 情形 1（费率可用、当前内容可辨认、没有年龄依据）的渲染器单元样板：只由纯函数与渲染器
// 的单元测试断言，不是任何命令的输出。基线中没有正常入口能构造这种数据；用户 2026-12-08 决定保留现有报错：当前目录真损坏
// （情形 3、4）时 price status 的文本与 JSON 都按基线报错、退出码 1，不输出时效（ux/cli.md）。
export const PRICING_CLI_UNIT_SAMPLES = new Set(["time-missing", "time-missing-failed"]);
export const PRICING_CLI_FRESHNESS = FRESHNESS_SCENARIOS.map(([id, title, fields]) => ({
  id, title, fields, unitSample: PRICING_CLI_UNIT_SAMPLES.has(id),
  text: `${statusHead}\n${freshnessText(fields)}`,
  json: JSON.stringify({ freshness: fields }, null, 2),
}));

// 报告只在 stale 时输出一行；JSON 的 price_catalog 是 freshness 的子集，文本由它生成。
const REPORT_FIELDS = ["state", "unknown_reason", "basis", "basis_at", "confirmed_online_at", "confirmation_source", "age_days", "age_is_lower_bound", "stale_after_days", "stale_at"];
export const reportSubset = (f) => Object.fromEntries(REPORT_FIELDS.filter((key) => key in f).map((key) => [key, f[key]]));
export function reportLine(p) {
  if (p.state !== "stale") return null;
  return p.basis === "content_lower_bound"
    ? `Price catalog has no online confirmation on record and is at least ${days(p.age_days)} old. New models may be unpriced. Run \`agentdeck price update\`.`
    : `Price catalog was last confirmed online ${days(p.age_days)} ago (${p.confirmation_source === "bundled_snapshot" ? "bundled snapshot" : "price update download"}). New models may be unpriced. Run \`agentdeck price update\`.`;
}

const staleBundled = reportSubset(FRESHNESS_SCENARIOS.find(([id]) => id === "bundled-stale")[2]);
const staleLower = reportSubset(FRESHNESS_SCENARIOS.find(([id]) => id === "file-reimported-stale")[2]);

export const PRICING_CLI_REPORT = {
  command: "agentdeck usage stats --period today",
  text: `📊 USAGE STATS · TODAY
Jan 07, 2027 · UTC · hour · tokens · 5 events
${reportLine(staleBundled)}
…`,
  json: JSON.stringify({ warnings: ["price_catalog_stale"], price_catalog: staleBundled }, null, 2),
  fields: staleBundled,
};

// 依据只是下限时，报告用另一句，不说「最近一次在线确认」，也不猜内容来自哪里。
export const PRICING_CLI_REPORT_LOWER_BOUND = reportLine(staleLower);
export const PRICING_CLI_REPORT_LOWER_BOUND_JSON = JSON.stringify({ warnings: ["price_catalog_stale"], price_catalog: staleLower }, null, 2);
