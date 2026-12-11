import assert from "node:assert/strict";
import test from "node:test";
import { catalogs } from "./i18n.js";
import { LARGE_BASIS_ROWS, MIN_BASIS_ROWS, WIDGET_PRICING, orderedGroups, partialMappedPricing, pricingBasisGroups, pricingBasisLines, pricingBasisVisible, reasonText, shownIdentifier, widgetCoverageCounts, widgetCoverageLabel } from "./widgetPricing.js";
import { F_PRICING_3_ROWS, F_PRICING_SPLIT_ROWS } from "./breakdownCases.js";

const texts = (basis) => basis.lines.map((line) => [line.kind, line.text]);

test("F-PRICING-1 large Widget names the mapped basis with its channel and the same label's unpriced remainder", () => {
  const zh = pricingBasisLines(WIDGET_PRICING.fixture, catalogs.zh);
  assert.equal(zh.title, "计价依据 · 按日期映射");
  assert.equal(zh.tone, "warn");
  assert.deepEqual(texts(zh), [
    ["mapped", "acme-route-alias → gpt-5.4 · 官方 API key · 2 次"],
    ["rest", "其余 1 次 · 实际模型未经确认"],
    ["unpriced", "codex-auto-review · 实际模型未经确认"],
  ]);
  assert.equal(zh.more, null);
  assert.equal(zh.note, "成本仍然可见地不完整");
  const en = pricingBasisLines(WIDGET_PRICING.fixture, catalogs.en);
  assert.deepEqual(en.lines.map((line) => line.text), [
    "acme-route-alias → gpt-5.4 · official API key · 2 calls",
    "Other 1 call · Model not confirmed",
    "codex-auto-review · Model not confirmed",
  ]);
  // 续行省去标签，无障碍标签仍是全句。
  assert.deepEqual(zh.lines.map((line) => line.full), ["acme-route-alias → gpt-5.4 · 官方 API key · 2 次", "acme-route-alias 其余 1 次 · 实际模型未经确认", "codex-auto-review · 实际模型未经确认"]);
  assert.equal(en.title, "Pricing basis · dated mappings");
  assert.equal(widgetCoverageLabel(WIDGET_PRICING.fixture, catalogs.zh), "计价覆盖 · 映射 1 · 未计价 2");
  assert.equal(WIDGET_PRICING.fixture.pricedEvents / (WIDGET_PRICING.fixture.pricedEvents + WIDGET_PRICING.fixture.unpricedEvents), WIDGET_PRICING.fixture.coverage / 100);
});

test("F-PRICING-3 one input: two targets for one label, a fully mapped label, a remainder listed once, distinct keys and unique counts", () => {
  const pricing = WIDGET_PRICING.multi;
  // 完整次序（不受行数上限影响）：每个标识一组，组内目标按区间起点，其余原因紧随其后且只有一次。
  const all = pricingBasisLines(pricing, catalogs.zh, 99);
  assert.deepEqual(texts(all), [
    ["mapped", "relay-pool-alias → gpt-5.4 · 官方 API key · 2 次"],
    ["mapped", "→ gpt-5.6-luna · 官方 API key、个人订阅 · 1 次"],
    ["rest", "其余 1 次 · 实际模型未经确认"],
    ["mapped", "steady-alias → gpt-5.4 · 官方 API key · 2 次"],
    ["unpriced", "codex-auto-review · 实际模型未经确认"],
  ]);
  assert.equal(all.more, "另有 1 项未计价");
  // 每行有自己的键：同一标签的两个目标不会因键相同被合并或丢掉。
  const keys = all.lines.map((line) => line.key);
  assert.equal(new Set(keys).size, keys.length);
  assert.deepEqual(keys.slice(0, 3), ["relay-pool-alias|fixture.relay-pool-alias.gpt-5.4", "relay-pool-alias|fixture.relay-pool-alias.gpt-5.6-luna", "relay-pool-alias|rest"]);
  assert.equal(all.lines.filter((line) => line.kind === "rest").length, 1);
  assert.ok(!all.lines.some((line) => line.kind === "unpriced" && line.identifier === "relay-pool-alias"));
  assert.deepEqual(pricingBasisGroups(pricing, catalogs.zh).map((group) => [group.identifier, group.lines.length]), [["relay-pool-alias", 3], ["steady-alias", 1], ["codex-auto-review", 1]]);

  // 大号实际显示：标题下四行（依据行、「另有」行、结尾句都算）。五条依据放不下，留一行给「另有」与一行给结尾句，
  // 依据只剩两行：relay-pool-alias 一组三行超出，保留第一个目标与它的其余原因，不拆掉其余原因。
  assert.equal(LARGE_BASIS_ROWS, 4);
  const zh = pricingBasisLines(pricing, catalogs.zh);
  assert.deepEqual(zh.lines.map((line) => line.key), [keys[0], keys[2]]);
  assert.equal(zh.more, "另有 2 条映射依据、2 项未计价");
  assert.equal(zh.tone, "warn");
  assert.equal(zh.note, "成本仍然可见地不完整");
  const en = pricingBasisLines(pricing, catalogs.en);
  assert.deepEqual(en.lines.map((line) => line.text), [
    "relay-pool-alias → gpt-5.4 · official API key · 2 calls",
    "Other 1 call · Model not confirmed",
  ]);
  assert.equal(en.more, "2 more mappings · 2 more unpriced");
  assert.equal(all.lines[1].full, "relay-pool-alias → gpt-5.6-luna · 官方 API key、个人订阅 · 1 次");
  // 完整时没有结尾句，同样的两组可以多放一行：relay-pool-alias 一组三行全部显示，两个目标各自成行。
  const roomy = pricingBasisLines({ ...pricing, complete: true }, catalogs.zh);
  assert.deepEqual(roomy.lines.map((line) => line.key), keys.slice(0, 3));
  assert.equal(roomy.note, null);

  // 中号按不同标识计数：relay-pool-alias 有两个目标也只算一次。
  assert.deepEqual(widgetCoverageCounts(pricing), { mapped: 2, unpriced: 3 });
  assert.equal(widgetCoverageLabel(pricing, catalogs.zh), "计价覆盖 · 映射 2 · 未计价 3");
  assert.equal(widgetCoverageLabel(pricing, catalogs.en), "Coverage · 2 mapped · 3 unpriced");
  assert.equal(pricing.pricedEvents / (pricing.pricedEvents + pricing.unpricedEvents), pricing.coverage / 100);
});

test("a group never splits: the first group alone over the budget keeps its remainder line", () => {
  const target = (n) => ({ evidenceClass: "scoped_vendor_identity", resolvedModel: `model-${n}`, ruleId: `r${n}`, effectiveFrom: `2026-12-0${n}T00:00:00Z`, calls: 1, pricedCalls: 1, rateMissingCalls: 0, scope: { endpoint: "official", include_channels: ["api_key"] } });
  const pricing = {
    complete: false, coverage: 50, pricedEvents: 4, unpricedEvents: 4,
    identifiers: ["wide-alias"], unpricedReasons: {},
    mapped: [{ identifier: "wide-alias", unmappedUnpricedCalls: 4, unmappedReasons: ["model_mapping_unproven"], groups: [1, 2, 3, 4].map(target) }],
  };
  const basis = pricingBasisLines(pricing, catalogs.zh);
  assert.deepEqual(basis.lines.map((line) => line.kind), ["mapped", "rest"]);
  assert.equal(basis.more, "另有 3 条映射依据");
  assert.equal(basis.lines.length + 1 + 1, LARGE_BASIS_ROWS);
});

test("the Widget input and the menu bar rows describe the same F-PRICING-3 calls", () => {
  const rows = Object.values(F_PRICING_3_ROWS);
  const calls = rows.reduce((sum, row) => sum + row.calls, 0);
  const pricing = WIDGET_PRICING.multi;
  assert.equal(calls, pricing.pricedEvents + pricing.unpricedEvents);
  assertSameCalls(rows, pricing);
  const unpricedRows = rows.filter((row) => row.status !== "exact").map((row) => row.model).sort();
  assert.deepEqual(unpricedRows, [...new Set([...pricing.identifiers, ...pricing.mapped.filter((item) => item.unmappedUnpricedCalls > 0).map((item) => item.identifier)])].sort());
});

// 菜单栏行与 Widget 投影来自同一组调用：每个组的三分计数与真实起点一致，其余次数与其余原因一致，
// 标签的调用数 = 各组次数之和 + 其余次数。
function assertSameCalls(rows, pricing) {
  for (const item of pricing.mapped) {
    const row = rows.find((entry) => entry.model === item.identifier);
    const byRule = Object.fromEntries(row.mappings.map((mapping) => [mapping.rule_id, mapping]));
    for (const entry of item.groups) {
      const mapping = byRule[entry.ruleId];
      assert.deepEqual([mapping.calls, mapping.priced_calls, mapping.rate_missing_calls, mapping.effective_from], [entry.calls, entry.pricedCalls, entry.rateMissingCalls, entry.effectiveFrom], entry.ruleId);
    }
    assert.equal(row.calls, row.mappings.reduce((sum, mapping) => sum + mapping.calls, 0) + item.unmappedUnpricedCalls, item.identifier);
    assert.equal(row.unmapped_unpriced_calls, item.unmappedUnpricedCalls, item.identifier);
    assert.deepEqual(row.unmapped_reasons, item.unmappedReasons, item.identifier);
  }
}

test("complete pricing through a mapping keeps the basis, drops the incomplete note, uses the info tone and omits a zero unpriced count", () => {
  const pricing = WIDGET_PRICING.complete;
  assert.equal(pricingBasisVisible(pricing), true);
  const zh = pricingBasisLines(pricing, catalogs.zh);
  assert.equal(zh.title, "计价依据 · 按日期映射");
  assert.equal(zh.tone, "info");
  assert.equal(zh.note, null);
  assert.equal(zh.more, null);
  // 没有结尾句，四行都给依据：两个目标各自一行、各自的键，第二个目标是续行。
  assert.deepEqual(texts(zh), [
    ["mapped", "relay-pool-alias → gpt-5.4 · 官方 API key · 2 次"],
    ["mapped", "→ gpt-5.6-luna · 官方 API key、个人订阅 · 1 次"],
    ["mapped", "steady-alias → gpt-5.4 · 官方 API key · 2 次"],
  ]);
  assert.deepEqual(zh.lines.map((line) => line.key), ["relay-pool-alias|fixture.relay-pool-alias.gpt-5.4", "relay-pool-alias|fixture.relay-pool-alias.gpt-5.6-luna", "steady-alias|fixture.steady-alias.gpt-5.4"]);
  assert.equal(widgetCoverageLabel(pricing, catalogs.zh), "计价覆盖 · 映射 2");
  assert.equal(widgetCoverageLabel(pricing, catalogs.en), "Coverage · 2 mapped");
  assert.deepEqual(widgetCoverageCounts(pricing), { mapped: 2, unpriced: 0 });
  assert.equal(pricing.coverage, 100);
  // 没有映射且完整时，便签照旧不出现。
  assert.equal(pricingBasisVisible({ ...WIDGET_PRICING.unproven, complete: true, identifiers: [], mapped: [] }), false);
});

test("the remainder reason belongs to the partly mapped label's own unexplained calls", () => {
  const pricing = {
    ...WIDGET_PRICING.fixture,
    mapped: [{ ...WIDGET_PRICING.fixture.mapped[0], unmappedReasons: ["model_experimental"] }],
  };
  const rest = pricingBasisLines(pricing, catalogs.zh).lines.find((line) => line.kind === "rest");
  assert.equal(rest.full, "acme-route-alias 其余 1 次 · 实验模型");
  assert.equal(rest.text, "其余 1 次 · 实验模型");
  // 组内缺价不借给「其余」：没有其余调用时不写其余行，缺价写在组行里。
  const noRest = { ...WIDGET_PRICING.split, mapped: [{ ...WIDGET_PRICING.split.mapped[0], unmappedUnpricedCalls: 0, unmappedReasons: [] }] };
  assert.deepEqual(pricingBasisLines(noRest, catalogs.zh).lines.map((line) => line.kind), ["mapped", "mapped-no-rate"]);
});

test("A3-SPLIT: same-day intervals in true start order, a partly unpriced group, the remainder from unexplained calls", () => {
  const pricing = WIDGET_PRICING.split;
  // 数据里第二段在前，按真实起点排列后 00:00 那段在前；按目标名排列会得到相反的次序。
  assert.deepEqual(orderedGroups(pricing.mapped[0].groups).map((entry) => entry.resolvedModel), ["gpt-5.4", "fixture-late-model"]);
  const zh = pricingBasisLines(pricing, catalogs.zh);
  assert.deepEqual(texts(zh), [
    ["mapped", "split-alias → gpt-5.4 · 官方 API key · 1 次"],
    ["mapped-no-rate", "→ fixture-late-model · 官方 API key · 2 次，1 次目标没有价格"],
    ["rest", "其余 1 次 · 实际模型未经确认"],
  ]);
  assert.equal(zh.more, null);
  assert.equal(zh.note, "成本仍然可见地不完整");
  assert.equal(zh.lines.length + 1, LARGE_BASIS_ROWS);
  assert.deepEqual(pricingBasisLines(pricing, catalogs.en).lines.map((line) => line.text), [
    "split-alias → gpt-5.4 · official API key · 1 call",
    "→ fixture-late-model · official API key · 2 calls, 1 without a target price",
    "Other 1 call · Model not confirmed",
  ]);
  assert.equal(widgetCoverageLabel(pricing, catalogs.zh), "计价覆盖 · 映射 1 · 未计价 1");
  assert.equal(pricing.pricedEvents / (pricing.pricedEvents + pricing.unpricedEvents), pricing.coverage / 100);
  // 三分能从字段重建：已计价 + 缺价 + 其余 = 未计价与已计价之和。
  const item = pricing.mapped[0];
  const priced = item.groups.reduce((sum, entry) => sum + entry.pricedCalls, 0);
  const unpriced = item.groups.reduce((sum, entry) => sum + entry.calls - entry.pricedCalls, 0) + item.unmappedUnpricedCalls;
  assert.deepEqual([priced, unpriced], [pricing.pricedEvents, pricing.unpricedEvents]);
  assertSameCalls([F_PRICING_SPLIT_ROWS.split], pricing);
});

test("the four-row budget reserves the more line when unmapped labels beyond the first exist", () => {
  // 复评用例：F-PRICING-1 再加一个未知标签。三条内容行加「另有」与结尾句是五行，超出预算。
  const pricing = {
    ...WIDGET_PRICING.fixture,
    identifiers: [...WIDGET_PRICING.fixture.identifiers, "fixture-mystery-model"],
    unpricedReasons: { ...WIDGET_PRICING.fixture.unpricedReasons, "fixture-mystery-model": "model_unresolved" },
  };
  const zh = pricingBasisLines(pricing, catalogs.zh);
  assert.deepEqual(zh.lines.map((line) => line.kind), ["mapped", "rest"]);
  assert.equal(zh.more, "另有 2 项未计价");
  assert.equal(zh.lines.length + (zh.more ? 1 : 0) + (zh.note ? 1 : 0), LARGE_BASIS_ROWS);
  // 边界：每种组合、每个高度候选（规则 9 的 4、3、2 行）的总行数都不超过该候选，组不拆开（有其余行就有它的组行），
  // 隐藏的映射组与未点名的未计价标识都进「另有」行。wide 是第一组本身就超出预算的标识（四段区间加其余调用）。
  const extra = (n) => Array.from({ length: n }, (_, index) => `fixture-extra-${index}`);
  const wideGroups = ["2026-08-01", "2026-08-05", "2026-08-09", "2026-08-13"].map((day, index) => ({ evidenceClass: "scoped_vendor_identity", resolvedModel: `fixture-target-${index}`, ruleId: `fixture.wide.${index}`, effectiveFrom: `${day}T00:00:00Z`, scope: { endpoint: "official", include_channels: ["api_key"] }, calls: 1, pricedCalls: 1, rateMissingCalls: 0 }));
  const wide = { ...WIDGET_PRICING.fixture, identifiers: [], mapped: [{ identifier: "wide-alias", unmappedUnpricedCalls: 1, unmappedReasons: ["model_mapping_unproven"], groups: wideGroups }] };
  // partial：三个标识各有一个 calls=2、pricedCalls=1、rateMissingCalls=0 的可见组（组行已写「1 missing other prices」）。
  const partial = WIDGET_PRICING.partial;
  for (const base of ["fixture", "multi", "complete", "split", "unproven", "wide", "partial"]) {
    for (const extras of [0, 1, 2, 3]) {
      for (const complete of [false, true]) {
        for (let rows = LARGE_BASIS_ROWS; rows >= MIN_BASIS_ROWS; rows -= 1) {
          const source = base === "wide" ? wide : base === "partial" ? partial : WIDGET_PRICING[base];
          const variant = { ...source, complete: complete && extras === 0 && source.identifiers.length === 0 && base !== "wide", identifiers: [...source.identifiers, ...extra(extras)] };
          const basis = pricingBasisLines(variant, catalogs.en, rows);
          const label = `${base}+${extras}${variant.complete ? " complete" : ""} @${rows}`;
          const used = basis.lines.length + (basis.more ? 1 : 0) + (basis.note ? 1 : 0);
          assert.ok(used <= rows, `${label}: ${used} rows`);
          for (const line of basis.lines.filter((entry) => entry.kind === "rest")) {
            assert.ok(basis.lines.some((entry) => entry.identifier === line.identifier && entry.kind.startsWith("mapped")), `${label}: rest without its group`);
          }
          const all = pricingBasisGroups(variant, catalogs.en).flatMap((entry) => entry.lines);
          const hidden = all.filter((line) => line.kind.startsWith("mapped") && !basis.lines.some((shown) => shown.key === line.key));
          if (hidden.length > 0) assert.match(basis.more ?? "", new RegExp(`^${hidden.length} more mapping`), `${label}: hidden groups not counted`);
          // 全部组都可见、也没有第一个之外的未映射标识时，没有可汇总的内容，不写「另有」。
          const mappedIds = new Set(variant.mapped.map((item) => item.identifier));
          const unmappedCount = variant.identifiers.filter((id) => !mappedIds.has(id)).length;
          if (hidden.length === 0 && all.every((line) => basis.lines.some((shown) => shown.key === line.key)) && unmappedCount <= 1) assert.equal(basis.more, null, `${label}: nothing left to summarise`);
        }
      }
    }
  }
});

test("height fallback: the split scenario drops whole groups into the more line, then keeps only the more line and the note", () => {
  const split = WIDGET_PRICING.split;
  const at = (rows) => pricingBasisLines(split, catalogs.zh, rows);
  assert.deepEqual(at(4).lines.map((line) => line.kind), ["mapped", "mapped-no-rate", "rest"]);
  assert.equal(at(4).more, null);
  // 3 行：第一组本身超出，只留它的第一条组行；第二段映射与其余调用都进「另有」。
  assert.deepEqual(at(3).lines.map((line) => line.text), ["split-alias → gpt-5.4 · 官方 API key · 1 次"]);
  assert.equal(at(3).more, "另有 1 条映射依据、1 项未计价");
  assert.equal(at(3).note, "成本仍然可见地不完整");
  // 2 行：只剩「另有」与结尾句。
  assert.deepEqual(at(2).lines, []);
  assert.equal(at(2).more, "另有 2 条映射依据、1 项未计价");
  // 4 行的结果与默认参数相同：回退不改变放得下时的输出。
  assert.deepEqual(at(4), pricingBasisLines(split, catalogs.zh));
});

test("a response-fact group names its confirmed target and has no dated title", () => {
  const pricing = {
    complete: false, coverage: 0, pricedEvents: 0, unpricedEvents: 1,
    identifiers: ["acme-route-alias"], unpricedReasons: {},
    mapped: [{
      identifier: "acme-route-alias", unmappedUnpricedCalls: 0, unmappedReasons: [],
      groups: [{ evidenceClass: "response_fact", resolvedModel: "fixture-unlisted-model", ruleId: null, effectiveFrom: null, scope: null, calls: 1, pricedCalls: 0, rateMissingCalls: 1 }],
    }],
  };
  const zh = pricingBasisLines(pricing, catalogs.zh);
  assert.equal(zh.title, "计价依据");
  assert.deepEqual(texts(zh), [["mapped-no-rate", "acme-route-alias → fixture-unlisted-model · 响应记录 · 1 次已确认，目标没有价格"]]);
  assert.equal(zh.lines[0].key, "acme-route-alias|response:fixture-unlisted-model");
  assert.equal(pricingBasisLines(pricing, catalogs.en).lines[0].text, "acme-route-alias → fixture-unlisted-model · response record · 1 call confirmed, target has no price");
});

test("a confirmed target without a catalog price reads differently from an unknown label", () => {
  const pricing = {
    complete: false, coverage: 0, pricedEvents: 0, unpricedEvents: 2,
    identifiers: ["acme-route-alias", "fixture-mystery-model"],
    unpricedReasons: { "fixture-mystery-model": "model_unresolved" },
    mapped: [{
      identifier: "acme-route-alias", unmappedUnpricedCalls: 0, unmappedReasons: [],
      groups: [{ evidenceClass: "scoped_vendor_identity", resolvedModel: "fixture-unlisted-model", ruleId: "fixture.acme-route-alias.unlisted", effectiveFrom: "2026-08-12T00:00:00Z", calls: 1, pricedCalls: 0, rateMissingCalls: 1, scope: { endpoint: "official", include_channels: ["api_key"] } }],
    }],
  };
  const zh = pricingBasisLines(pricing, catalogs.zh);
  assert.deepEqual(texts(zh), [
    ["mapped-no-rate", "acme-route-alias → fixture-unlisted-model · 官方 API key · 1 次已确认，目标没有价格"],
    ["unpriced", "fixture-mystery-model · 没有价格的模型"],
  ]);
  assert.equal(pricingBasisLines(pricing, catalogs.en).lines[0].text, "acme-route-alias → fixture-unlisted-model · official API key · 1 call confirmed, target has no price");
  // 已证身份但缺费率的标签算已映射，也算未计价。
  assert.deepEqual(widgetCoverageCounts(pricing), { mapped: 1, unpriced: 2 });
});

test("without a mapping the medium label and the large title stay as before", () => {
  assert.equal(widgetCoverageLabel(WIDGET_PRICING.unproven, catalogs.zh), catalogs.zh.attribution.coverage);
  const unproven = pricingBasisLines(WIDGET_PRICING.unproven, catalogs.zh);
  assert.equal(unproven.title, catalogs.zh.attribution.unpriced);
  assert.deepEqual(unproven.lines.map((line) => line.text), ["codex-auto-review · 实际模型未经确认"]);
});

// 只汇总可见行尚未交代的标识（CARP-WG-R2-F1 第 3 轮）：组行写了「r 次缺其他价格」，这个标识已经交代过，不再计入「另有」。
const partialPricing = partialMappedPricing;

test("a visible group that already shows its missing prices is not counted again in the more line", () => {
  // 复评反例：3、2、1 个这类标识放进 4、3、2 行预算，修复前分别得到 5、4、3 行（多出「另有 N 项未计价」）。
  for (const [count, rows] of [[3, 4], [2, 3], [1, 2]]) {
    const pricing = partialPricing(count);
    for (const lang of ["en", "zh"]) {
      const basis = pricingBasisLines(pricing, catalogs[lang], rows);
      const label = `${count} @${rows} ${lang}`;
      assert.equal(basis.lines.length, count, label);
      assert.equal(basis.more, null, `${label}: every unpriced label is explained by its own visible row`);
      assert.equal(basis.note, catalogs[lang].attribution.incompleteNote, label);
      assert.equal(basis.lines.length + (basis.more ? 1 : 0) + (basis.note ? 1 : 0), rows, label);
    }
    const en = pricingBasisLines(pricing, catalogs.en, rows);
    assert.ok(en.lines.every((line) => line.text.endsWith("2 calls, 1 missing other prices")), `${count}: ${en.lines.map((line) => line.text)}`);
  }
  // 预算不够时整组折叠：被折叠的组既算映射也算未计价；可见的组仍不重复计数。
  const folded = pricingBasisLines(partialPricing(3), catalogs.zh, 3);
  assert.equal(folded.lines.length, 1);
  assert.equal(folded.more, "另有 2 条映射依据、2 项未计价");
});

test("an identifier without a model part keeps the main-line wording and is never called a model without a price", () => {
  // 与主线 782fbcbd 的 UnpricedIdentifierName.shown 相同：空串写文字说明，以 / 结尾的写成「客户端前缀 + 说明」。
  assert.equal(shownIdentifier("", catalogs.zh), "客户端未记录模型的用量");
  assert.equal(shownIdentifier("antigravity/", catalogs.en), "antigravity/Usage without a model name");
  assert.equal(shownIdentifier("antigravity/gemini", catalogs.en), "antigravity/gemini");
  const cases = [
    ["", "zh", "客户端未记录模型的用量"],
    ["", "en", "Usage without a model name"],
    ["antigravity/", "zh", "antigravity/客户端未记录模型的用量"],
    ["antigravity/", "en", "antigravity/Usage without a model name"],
  ];
  for (const [identifier, lang, expected] of cases) {
    // 没有映射：大号保持「未计价标识」标题，这一行就是可见的说明，不再只剩「另有 1 项未计价」。原型场景 no-model 与
    // no-model-client 就是这两个输入。
    const pricing = WIDGET_PRICING[identifier === "" ? "no-model" : "no-model-client"];
    const basis = pricingBasisLines(pricing, catalogs[lang]);
    assert.deepEqual(basis.lines.map((line) => line.text), [expected], `${JSON.stringify(identifier)} ${lang}`);
    assert.equal(basis.more, null);
    assert.doesNotMatch(basis.lines[0].text, /没有价格的模型|Model without a price/);
    // 有映射时：F-PRICING-1 的 codex-auto-review 换成这个标识，它是唯一未映射的未计价标识，四行内与映射组一起可见。
    const mixed = { ...WIDGET_PRICING.fixture, identifiers: ["acme-route-alias", identifier].sort(), unpricedReasons: {} };
    const mixedBasis = pricingBasisLines(mixed, catalogs[lang]);
    assert.deepEqual(mixedBasis.lines.map((line) => line.kind), ["mapped", "rest", "unpriced"]);
    assert.equal(mixedBasis.lines[2].text, expected);
    assert.equal(mixedBasis.more, null);
    // 与 F-PRICING-1 一同出现、超出预算时它进「另有」，同样只计一次。
    const crowded = { ...WIDGET_PRICING.fixture, identifiers: [identifier, ...WIDGET_PRICING.fixture.identifiers].sort() };
    const crowdedBasis = pricingBasisLines(crowded, catalogs[lang]);
    assert.deepEqual(crowdedBasis.lines.map((line) => line.kind), ["mapped", "rest"]);
    assert.equal(crowdedBasis.more, catalogs[lang].widgets.trustMore(2));
  }
});

// CARP-WG-R4-F1：已知模型只缺某个价格组件时，主线给出 component_unmetered。标识行与「其余」行都复用菜单栏的 partly_unpriced，
// 不落入 model_unresolved 的「没有价格的模型」；未证身份、实验模型、已证目标缺费率与空标识各自的写法不变。
test("a known model missing one price component reads as partly unpriced on the identifier row and the remainder row", () => {
  const API = { endpoint: "official", include_channels: ["api_key"] };
  const pricing = {
    complete: false, coverage: 50, pricedEvents: 2, unpricedEvents: 2,
    identifiers: ["acme-route-alias", "gpt-5.4"],
    // gpt-5.4 只缺 output；acme-route-alias 经映射的 1 次有价，没经映射的那 1 次只缺 cache_write。
    unpricedReasons: { "gpt-5.4": "component_unmetered" },
    mapped: [{
      identifier: "acme-route-alias", unmappedUnpricedCalls: 1, unmappedReasons: ["component_unmetered"],
      groups: [{ evidenceClass: "scoped_vendor_identity", resolvedModel: "gpt-5.4", ruleId: "fixture.acme-route-alias.gpt-5.4", effectiveFrom: "2026-08-12T00:00:00Z", calls: 1, pricedCalls: 1, rateMissingCalls: 0, scope: API }],
    }],
  };
  const expected = {
    zh: ["acme-route-alias → gpt-5.4 · 官方 API key · 1 次", "其余 1 次 · 部分调用没有价格", "gpt-5.4 · 部分调用没有价格"],
    en: ["acme-route-alias → gpt-5.4 · official API key · 1 call", "Other 1 call · Some calls have no price", "gpt-5.4 · Some calls have no price"],
  };
  for (const lang of ["zh", "en"]) {
    const dict = catalogs[lang];
    // 与菜单栏主金额说明同一份文案（i18n 的 attribution.reasons.partly_unpriced）。
    assert.equal(reasonText(dict, "component_unmetered"), dict.attribution.reasons.partly_unpriced, lang);
    const basis = pricingBasisLines(pricing, dict);
    assert.deepEqual(basis.lines.map((line) => [line.kind, line.text]), [["mapped", expected[lang][0]], ["rest", expected[lang][1]], ["unpriced", expected[lang][2]]], lang);
    for (const line of basis.lines) assert.doesNotMatch(line.full, /没有价格的模型|Model without a price/, `${lang}: ${line.full}`);
    assert.equal(basis.more, null, lang);
    assert.equal(basis.lines.length + (basis.note ? 1 : 0), 4, lang);
  }
  // 其余各类的写法保持各自的短语。
  const keep = { model_mapping_unproven: ["实际模型未经确认", "Model not confirmed"], model_experimental: ["实验模型", "Experimental model"], model_unresolved: ["没有价格的模型", "Model without a price"] };
  for (const [code, [zh, en]] of Object.entries(keep)) {
    assert.equal(reasonText(catalogs.zh, code), zh, code);
    assert.equal(reasonText(catalogs.en, code), en, code);
  }
  // 主原因：同时有 model_unresolved 与组件缺价时仍取 model_unresolved；只有组件缺价时取 partly_unpriced。
  const both = { ...pricing, mapped: [{ ...pricing.mapped[0], unmappedReasons: ["component_unmetered", "model_unresolved"] }] };
  assert.equal(pricingBasisLines(both, catalogs.zh).lines[1].text, "其余 1 次 · 没有价格的模型");
  // 已证目标缺费率写在组行里；空标识写文字说明，不附原因短语。
  const noRate = { ...pricing, mapped: [{ ...pricing.mapped[0], unmappedUnpricedCalls: 0, unmappedReasons: [], groups: [{ ...pricing.mapped[0].groups[0], pricedCalls: 0, rateMissingCalls: 1 }] }], identifiers: ["acme-route-alias"], unpricedReasons: {} };
  assert.equal(pricingBasisLines(noRate, catalogs.zh).lines[0].text, "acme-route-alias → gpt-5.4 · 官方 API key · 1 次已确认，目标没有价格");
  const blank = { ...pricing, identifiers: ["", "acme-route-alias"], unpricedReasons: { "": "component_unmetered" } };
  assert.equal(pricingBasisLines(blank, catalogs.en).lines[2].text, "Usage without a model name");
});
