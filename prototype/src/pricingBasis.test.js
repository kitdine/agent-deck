import assert from "node:assert/strict";
import test from "node:test";
import { basisDays, dayRange, groupCounts, hoverReasonCodes, mappingHoverLines, orderedChannels, orderedMappings, scopeCompact, scopeRoute } from "./pricingBasis.js";
import { F_PRICING_3_ROWS, F_PRICING_SPLIT_ROWS, FIXTURE_ROWS } from "./breakdownCases.js";

test("channel vocabulary has one fixed order regardless of data order", () => {
  assert.deepEqual(orderedChannels(["enterprise_usd", "personal_subscription", "api_key"]), ["api_key", "personal_subscription", "enterprise_usd"]);
  const scope = { endpoint: "official", include_channels: ["personal_subscription", "api_key"] };
  assert.equal(scopeCompact(scope, "zh"), "官方 API key、个人订阅");
  assert.equal(scopeCompact(scope, "en"), "official API key, personal subscription");
  assert.equal(scopeRoute(scope, "zh"), "官方 API key、个人订阅路由");
  assert.equal(scopeRoute({ endpoint: "official", include_channels: ["api_key"] }, "zh"), "官方 API key 路由");
  assert.equal(scopeRoute(scope, "en"), "official API key, personal subscription routes");
  assert.equal(scopeRoute({ endpoint: "official", include_channels: ["api_key"] }, "en"), "official API key route");
});

test("interval days: until is the day of the last covered instant", () => {
  assert.deepEqual(basisDays("2026-08-12T00:00:00Z", "2026-08-18T06:00:00Z"), { from: "2026-08-12", until: "2026-08-18" });
  assert.deepEqual(basisDays("2026-12-01T00:00:00Z", "2027-02-01T00:00:00Z"), { from: "2026-12-01", until: "2027-01-31" });
});

test("date ranges carry the year only across years or away from the reference year", () => {
  assert.equal(dayRange({ from: "2026-08-12", until: "2026-08-18" }, "zh", 2026), "8月12日–8月18日");
  assert.equal(dayRange({ from: "2026-08-12", until: "2026-08-18" }, "en", 2026), "Aug 12 – Aug 18");
  assert.equal(dayRange({ from: "2026-12-28", until: "2027-01-02" }, "zh", 2027), "2026年12月28日–2027年1月2日");
  assert.equal(dayRange({ from: "2026-12-28", until: "2027-01-02" }, "en", 2027), "Dec 28, 2026 – Jan 2, 2027");
  assert.equal(dayRange({ from: "2026-12-01", until: "2026-12-20" }, "en", 2027), "Dec 1, 2026 – Dec 20, 2026");
  assert.equal(dayRange({ from: "2027-01-02", until: "2027-01-02" }, "en", 2027), "Jan 2");
});

test("F-PRICING-1 hover: one mapping, one channel", () => {
  const row = FIXTURE_ROWS.alias;
  assert.deepEqual(mappingHoverLines(row.mappings, "zh", 2026), ["2 次按 gpt-5.4 计价", "依据：厂商确认 8月12日–8月18日 官方 API key 路由的实际模型"]);
  assert.deepEqual(mappingHoverLines(row.mappings, "en", 2026), ["2 calls priced as gpt-5.4", "Basis: vendor-confirmed model on the official API key route, Aug 12 – Aug 18"]);
});

test("F-PRICING-3 hover: two intervals in start order, one call in English, cross-year dates, two channels", () => {
  const row = F_PRICING_3_ROWS.relay;
  assert.deepEqual(mappingHoverLines(row.mappings, "en", 2027), [
    "2 calls priced as gpt-5.4",
    "Basis: vendor-confirmed model on the official API key route, Dec 28, 2026 – Jan 2, 2027",
    "1 call priced as gpt-5.6-luna",
    "Basis: vendor-confirmed model on the official API key, personal subscription routes, Jan 2 – Jan 8",
  ]);
  assert.deepEqual(mappingHoverLines(F_PRICING_3_ROWS.steady.mappings, "zh", 2027), ["2 次按 gpt-5.4 计价", "依据：厂商确认 2026年12月1日–2027年1月31日 官方 API key 路由的实际模型"]);
  const many = [0, 1, 2, 3].map((index) => ({ ...row.mappings[0], from_date: `2026-12-2${index}`, effective_from: `2026-12-2${index}T00:00:00Z`, rule_id: `r${index}` }));
  assert.equal(mappingHoverLines(many, "en", 2027).at(-1), "1 more mapping");
  assert.equal(mappingHoverLines(many, "zh", 2027).length, 7);
});

test("a confirmed target without a price reads differently from an unknown label", () => {
  assert.deepEqual(mappingHoverLines(FIXTURE_ROWS.noRate.mappings, "zh", 2026)[0], "1 次确认为 fixture-unlisted-model，目录中没有它的价格");
  assert.deepEqual(mappingHoverLines(FIXTURE_ROWS.noRate.mappings, "en", 2026)[0], "1 call confirmed as fixture-unlisted-model, which has no catalog price");
  assert.equal(F_PRICING_3_ROWS.mystery.mappings, undefined);
  assert.deepEqual(F_PRICING_3_ROWS.mystery.reasons, ["model_unresolved"]);
});

test("A3-SPLIT hover: same-day intervals in true start order, a partly priced group, the remainder reason from unexplained calls", () => {
  const row = F_PRICING_SPLIT_ROWS.split;
  // 两段的 from_date 都是 2027-01-02；按日期加目标名排序会把 fixture-late-model 排在前面。
  assert.deepEqual(orderedMappings(row.mappings).map((mapping) => mapping.resolved_model), ["gpt-5.4", "fixture-late-model"]);
  assert.deepEqual(mappingHoverLines(row.mappings, "zh", 2027), [
    "1 次按 gpt-5.4 计价",
    "依据：厂商确认 1月2日 官方 API key 路由的实际模型",
    "2 次确认为 fixture-late-model：1 次已计价，1 次目录中没有它的价格",
    "依据：厂商确认 1月2日–1月8日 官方 API key 路由的实际模型",
  ]);
  assert.equal(mappingHoverLines(row.mappings, "en", 2027)[2], "2 calls confirmed as fixture-late-model: 1 priced, 1 without a catalog price");
  // 行上两种原因都有，但「其余调用」只写没经映射的那 1 次自己的原因；组内缺价已在映射行里。
  assert.deepEqual(row.reasons, ["model_mapping_unproven", "model_unresolved"]);
  assert.deepEqual(hoverReasonCodes(row), ["model_mapping_unproven_rest"]);
  assert.deepEqual(hoverReasonCodes(FIXTURE_ROWS.noRate), []);
  assert.deepEqual(hoverReasonCodes(F_PRICING_3_ROWS.mystery), ["model_unresolved"]);
  // 三分可重建：每组已计价 + 缺价 + 其他 = 组次数；标签次数 = 组次数之和 + 其余次数。
  for (const mapping of row.mappings) {
    const counts = groupCounts(mapping);
    assert.equal(counts.priced + counts.rateMissing + counts.other, counts.calls);
  }
  assert.equal(row.calls, row.mappings.reduce((sum, mapping) => sum + mapping.calls, 0) + row.unmapped_unpriced_calls);
  // 组内还有缺其他价格组件的调用时，三项都写出来，零项省略。
  const mixed = { ...row.mappings[0], calls: 3, priced_calls: 1, rate_missing_calls: 1 };
  assert.equal(mappingHoverLines([mixed], "zh", 2027)[0], "3 次确认为 fixture-late-model：1 次已计价，1 次目录中没有它的价格，1 次缺少其他价格组件");
});

test("a response-fact group names the confirmed target, sorts after interval groups and has its own basis line", () => {
  const fact = FIXTURE_ROWS.responseFactNoRate.mappings[0];
  assert.deepEqual(mappingHoverLines([fact], "zh", 2026), ["1 次确认为 fixture-unlisted-model，目录中没有它的价格", "依据：响应自身记录的实际模型，只作用于这些响应"]);
  assert.deepEqual(mappingHoverLines([fact], "en", 2026)[1], "Basis: the model each response reported, for those responses only");
  assert.deepEqual(orderedMappings([fact, ...FIXTURE_ROWS.alias.mappings]).map((mapping) => mapping.evidence_class), ["scoped_vendor_identity", "response_fact"]);
});
