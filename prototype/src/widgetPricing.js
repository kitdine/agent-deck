// codex-auto-review-pricing（成员 A）：Widget 可信度视图的计价依据。
//
// 场景 ?widgetPricing=fixture|multi|complete|split|unproven：
//   fixture   F-PRICING-1（时钟 2026-08-18T12:00Z）：acme-route-alias 3 次中 2 次映射到 gpt-5.4、1 次在区间外未计价，
//             codex-auto-review 1 次未计价，gpt-5.4 1 次有价。覆盖 3/5 = 60%。
//   multi     F-PRICING-3（时钟 2027-01-02T12:00Z）：同一标签映射到两个目标并有其余未计价调用、另一个标签全部经映射计价、
//             没有区间的生产条目、身份表与目录都不认得的标签。覆盖 7/10 = 70%。
//   complete  F-PRICING-3 的完整变体：去掉路由未证的那 1 次、codex-auto-review 与 fixture-mystery-model，
//             只剩经映射计价的 relay-pool-alias（两个目标）、steady-alias 与直接命名的 gpt-5.4。覆盖 7/7 = 100%。
//   split     架构夹具 A3-SPLIT（时钟 2027-01-02T12:00Z）：split-alias 同日相接的两段区间，第二段组内 1 次缺价、1 次有价，
//             另有 1 次路由未证。覆盖 2/4 = 50%。
//   unproven  只有生产条目：codex-auto-review 未计价，覆盖 75%。
//   partial   三个已映射标识，各有一个 calls=2、pricedCalls=1、rateMissingCalls=0 的组：组行已写出缺其他价格，
//             不再计入「另有」（CARP-WG-R2-F1 第 3 轮的复评输入）。覆盖 3/6 = 50%。
//   no-model  一个没有模型名的未计价标识（空串）；no-model-client 是带客户端前缀的 antigravity/（CARP-WG-R3-F1）。
// 字段与 architecture.md §A3 的 PresentationPricingItem 一致（这里用驼峰写法）：
//   pricing_complete；unpriced_identifiers（已有，按标识名升序）；
//   mapped_identifiers[]（按标识名升序）：identifier、unmapped_unpriced_calls、unmapped_reasons（只来自没经映射组解释的调用）、
//     groups[]（MappingGroup，区间组按 effective_from，单笔响应事实组在后）：evidence_class、resolved_model、rule_id、
//     effective_from、scope、calls、priced_calls、rate_missing_calls；
//   unpriced_reasons：没有任何映射组的未计价标识 → 它自己的主原因码。
const API_KEY = { endpoint: "official", include_channels: ["api_key"] };
const VENDOR = "scoped_vendor_identity";
const group = (resolvedModel, ruleId, effectiveFrom, calls, pricedCalls, rateMissingCalls, scope = API_KEY) =>
  ({ evidenceClass: VENDOR, resolvedModel, ruleId, effectiveFrom, scope, calls, pricedCalls, rateMissingCalls });
const RELAY_GROUPS = [
  group("gpt-5.4", "fixture.relay-pool-alias.gpt-5.4", "2026-12-28T00:00:00Z", 2, 2, 0),
  // 数据里渠道写成 personal_subscription 在前，显示按统一次序 API key 在前。
  group("gpt-5.6-luna", "fixture.relay-pool-alias.gpt-5.6-luna", "2027-01-02T09:00:00Z", 1, 1, 0, { endpoint: "official", include_channels: ["personal_subscription", "api_key"] }),
];
const STEADY = { identifier: "steady-alias", unmappedUnpricedCalls: 0, unmappedReasons: [], groups: [group("gpt-5.4", "fixture.steady-alias.gpt-5.4", "2026-12-01T00:00:00Z", 2, 2, 0)] };

// count 个已映射标识，每个只有一个组：2 次调用中 1 次有价、0 次缺目标价格、1 次缺其他价格组件。
export function partialMappedPricing(count) {
  const ids = Array.from({ length: count }, (_, index) => `partial-alias-${index}`);
  return {
    complete: false,
    coverage: 50,
    pricedEvents: count,
    unpricedEvents: count,
    identifiers: ids,
    unpricedReasons: {},
    mapped: ids.map((identifier, index) => ({ identifier, unmappedUnpricedCalls: 0, unmappedReasons: [], groups: [group("gpt-5.4", `fixture.${identifier}`, `2027-01-0${index + 1}T00:00:00Z`, 2, 1, 0)] })),
  };
}
const NO_MODEL = (identifier) => ({ complete: false, coverage: 75, pricedEvents: 3, unpricedEvents: 1, identifiers: [identifier], unpricedReasons: {}, mapped: [] });

export const WIDGET_PRICING = {
  fixture: {
    complete: false,
    coverage: 60,
    pricedEvents: 3,
    unpricedEvents: 2,
    identifiers: ["acme-route-alias", "codex-auto-review"],
    unpricedReasons: { "codex-auto-review": "model_mapping_unproven" },
    mapped: [
      { identifier: "acme-route-alias", unmappedUnpricedCalls: 1, unmappedReasons: ["model_mapping_unproven"], groups: [group("gpt-5.4", "fixture.acme-route-alias.gpt-5.4", "2026-08-12T00:00:00Z", 2, 2, 0)] },
    ],
  },
  multi: {
    complete: false,
    coverage: 70,
    pricedEvents: 7,
    unpricedEvents: 3,
    identifiers: ["codex-auto-review", "fixture-mystery-model", "relay-pool-alias"],
    unpricedReasons: { "codex-auto-review": "model_mapping_unproven", "fixture-mystery-model": "model_unresolved" },
    mapped: [
      { identifier: "relay-pool-alias", unmappedUnpricedCalls: 1, unmappedReasons: ["model_mapping_unproven"], groups: RELAY_GROUPS },
      STEADY,
    ],
  },
  complete: {
    complete: true,
    coverage: 100,
    pricedEvents: 7,
    unpricedEvents: 0,
    identifiers: [],
    unpricedReasons: {},
    mapped: [
      { identifier: "relay-pool-alias", unmappedUnpricedCalls: 0, unmappedReasons: [], groups: RELAY_GROUPS },
      STEADY,
    ],
  },
  split: {
    complete: false,
    coverage: 50,
    pricedEvents: 2,
    unpricedEvents: 2,
    identifiers: ["split-alias"],
    unpricedReasons: {},
    mapped: [
      {
        identifier: "split-alias",
        unmappedUnpricedCalls: 1,
        unmappedReasons: ["model_mapping_unproven"],
        // 数据里第二段写在前面；两段的 UTC 日期相同，显示按真实起点 00:00 的那段在前。
        groups: [
          group("fixture-late-model", "fixture.split-alias.fixture-late-model", "2027-01-02T09:00:00Z", 2, 1, 1),
          group("gpt-5.4", "fixture.split-alias.gpt-5.4", "2027-01-02T00:00:00Z", 1, 1, 0),
        ],
      },
    ],
  },
  unproven: {
    complete: false,
    coverage: 75,
    pricedEvents: 3,
    unpricedEvents: 1,
    identifiers: ["codex-auto-review"],
    unpricedReasons: { "codex-auto-review": "model_mapping_unproven" },
    mapped: [],
  },
  partial: partialMappedPricing(3),
  "no-model": NO_MODEL(""),
  "no-model-client": NO_MODEL("antigravity/"),
};

const REASON_PRIORITY = ["model_experimental", "model_mapping_unproven", "model_unresolved"];
const primaryReason = (codes) => REASON_PRIORITY.find((code) => codes.includes(code)) ?? codes[0];
// 原因短语与菜单栏主金额说明同一规则（主线 MenuBarViewModel.reasonCopies：model_unresolved 以外的原因都写 partly_unpriced）。
// 本专题的 model_mapping_unproven、model_experimental 各有短语；其余原因码，例如已知模型只缺某个价格组件时的
// component_unmetered，标识行与「其余」行都写「部分调用没有价格」，不落入 model_unresolved 的「没有价格的模型」（CARP-WG-R4-F1）。
const NAMED_REASONS = new Set(["model_unresolved", "model_mapping_unproven", "model_experimental"]);
export const reasonText = (dict, code) => dict.attribution.reasons[NAMED_REASONS.has(code) ? code : "partly_unpriced"];
const isFact = (entry) => entry.evidenceClass === "response_fact";
// 与主线 782fbcbd 的 UnpricedIdentifierName.shown 相同：没有模型部分的标识用文字说明，而不是显示空名。
export const notRecordedIdentifier = (identifier) => identifier === "" || identifier.endsWith("/");
export const shownIdentifier = (identifier, dict) => (identifier === "" ? dict.widgets.trustNotRecorded : identifier.endsWith("/") ? identifier + dict.widgets.trustNotRecorded : identifier);
const hasUnpriced = (item) => item.unmappedUnpricedCalls > 0 || item.groups.some((entry) => entry.calls > entry.pricedCalls);

// 组的次序：区间组按真实起点（effective_from）升序，同一时刻按目标模型名；单笔响应事实组排在后面，按目标模型名。
export function orderedGroups(groups) {
  return [...groups].sort((a, b) => {
    if (isFact(a) !== isFact(b)) return isFact(a) ? 1 : -1;
    const at = isFact(a) ? 0 : Date.parse(a.effectiveFrom) - Date.parse(b.effectiveFrom);
    return at !== 0 ? at : a.resolvedModel.localeCompare(b.resolvedModel);
  });
}

// 中号：N 是已映射的不同标识数（一个标识有几个组都只算一次）；M 是有未计价调用的不同标识数
// （unpriced_identifiers 与仍有未计价调用的已映射标识取并集）。M 为 0 时省略「未计价」项；没有映射时保持原标签。
export function widgetCoverageCounts(pricing) {
  const mapped = new Set(pricing.mapped.map((item) => item.identifier));
  const unpriced = new Set([...pricing.identifiers, ...pricing.mapped.filter(hasUnpriced).map((item) => item.identifier)]);
  return { mapped: mapped.size, unpriced: unpriced.size };
}

export function widgetCoverageLabel(pricing, dict) {
  if (!(pricing.mapped?.length > 0)) return dict.attribution.coverage;
  const { mapped, unpriced } = widgetCoverageCounts(pricing);
  return dict.widgets.trustSummary(mapped, unpriced);
}

// 大号便签，规则只有一份；编号与 ux/widget.md「大号依据便签」相同：
//   1. 分组：每个已映射标识一组，按标识名升序；组内每个映射组一行（键 = 标识 + 区间 ID；单笔响应事实组用标识 + response: + 目标），
//      标签 → 目标 · 适用范围 · 次数。适用范围：区间组写紧凑渠道，单笔响应事实组写「响应记录」。
//   2. 组内计数：全部有价「N 次」；全部缺价「N 次已确认，目标没有价格」；其他情况「N 次，m 次目标没有价格[，r 次缺其他价格]」。
//      「按日期映射」只在标题里写一次：至少有一个区间组时「计价依据 · 按日期映射」，只有单笔响应事实组时「计价依据」。
//   3. 其余调用：该标识还有没经任何组解释、仍未计价的调用时，在它的组行之后写一次「其余 N 次 · 原因」，
//      原因取这些调用自己的主原因（unmapped_reasons），不借用组内缺价的原因；原因短语见 reasonText。
//   4. 续行：组内只有第一行写标签，后续行省去标签，无障碍标签（full）仍写全标签。
//   5. 第一个完全没有映射的未计价标识（unpriced_identifiers 中去掉已映射标识后的第一个）：标签 · 原因。
//      其余完全没有映射的未计价标识不单独成行，总在「另有」行里计数。
//      标识没有模型部分（空串，或以 / 结尾，如 antigravity/）时沿用主线 782fbcbd 的 UnpricedIdentifierName.shown：
//      空串写「客户端未记录模型的用量」，以 / 结尾写「antigravity/客户端未记录模型的用量」，不附原因短语，
//      不说成「没有价格的模型」（CARP-WG-R3-F1）。
//   6. 行数预算：标题之下最多 LARGE_BASIS_ROWS 行，依据行、「另有」行与结尾句都算。先确定一定要有的行：不完整时的结尾句；
//      规则 5 之外还有未映射的未计价标识时，「另有」行。剩下的行数放得下全部组就全部显示；放不下时再留一行给「另有」，
//      其余按上面的次序整组放入，放不下的那一组及其后的内容都不显示，不跳着放，也不拆组；
//      第一组本身就超出时，只保留它的前几条组行与其余行。
//   7. 「另有」行：没显示的内容合成一行「另有 N 条映射依据、M 项未计价」，只有未计价时沿用「另有 M 项未计价」。
//      M 是可见行没有交代的未计价标识数（不同标识只算一次）。一行交代了它的标识有未计价调用，当且仅当它是其余行、
//      未映射的未计价行，或组内有未计价调用的组行（m 次目标没有价格、r 次缺其他价格，或全部缺价）（CARP-WG-R2-F1）。
//   8. 结尾与底色：不完整时以「成本仍然可见地不完整」结尾，便签用警告底色；完整时不写这一句，便签用信息底色。
//   9. 高度回退：规则 6 的行数是逻辑行。原生字体折行后放不下时，用同一函数依次取 rows = 3、2 重新分配，
//      直到放得下（原生用 ViewThatFits 按 4、3、2 的次序给出候选；原型在测得溢出时逐级降）。每个候选都满足规则 6，
//      所以降级时仍按整组折叠、「另有」行与结尾句保留。rows = 2 时只剩「另有」行与结尾句。
//      第一组本身就超出时，预算只有 1 行就只留它的第一条组行，其余行与后面的组都计入「另有」。
// 已映射的标识不会再以规则 5 的形式出现，同一标识的其余原因只写一次。
export const LARGE_BASIS_ROWS = 4;
export const MIN_BASIS_ROWS = 2;

function groupLine(dict, identifier, entry) {
  const w = dict.widgets;
  const scope = isFact(entry) ? w.trustResponseFact : w.trustScope(entry.scope);
  const rateMissing = entry.rateMissingCalls;
  const other = entry.calls - entry.pricedCalls - rateMissing;
  if (entry.pricedCalls === entry.calls) return w.trustMapped(identifier, entry.resolvedModel, entry.calls, scope);
  if (rateMissing === entry.calls) return w.trustMappedNoRate(identifier, entry.resolvedModel, entry.calls, scope);
  return w.trustMappedPartial(identifier, entry.resolvedModel, entry.calls, scope, rateMissing, other);
}

function unmappedUnpriced(pricing) {
  const mappedIds = new Set(pricing.mapped.map((item) => item.identifier));
  return pricing.identifiers.filter((id) => !mappedIds.has(id));
}

export function pricingBasisGroups(pricing, dict) {
  const w = dict.widgets;
  const groups = pricing.mapped.map((item) => {
    const lines = orderedGroups(item.groups).map((entry) => ({
      kind: entry.rateMissingCalls > 0 ? "mapped-no-rate" : "mapped",
      key: `${item.identifier}|${entry.ruleId ?? `response:${entry.resolvedModel}`}`,
      identifier: item.identifier,
      // 组行写出了组内的未计价调用（缺目标价格或缺其他价格），这一行就交代了该标识的未计价。
      explainsUnpriced: entry.calls > entry.pricedCalls,
      full: groupLine(dict, item.identifier, entry),
      short: groupLine(dict, null, entry),
    }));
    if (item.unmappedUnpricedCalls > 0) {
      const reason = reasonText(dict, primaryReason(item.unmappedReasons));
      lines.push({ kind: "rest", key: `${item.identifier}|rest`, identifier: item.identifier, explainsUnpriced: true, full: w.trustMappedRest(item.identifier, item.unmappedUnpricedCalls, reason), short: w.trustMappedRest(null, item.unmappedUnpricedCalls, reason) });
    }
    return { identifier: item.identifier, lines: lines.map((line, index) => ({ ...line, text: index === 0 ? line.full : line.short })) };
  });
  const unmapped = unmappedUnpriced(pricing);
  if (unmapped.length > 0) {
    // 空串也是一个标识（客户端没写模型名），不能当作「没有」跳过。
    const first = unmapped[0];
    const text = notRecordedIdentifier(first) ? shownIdentifier(first, dict) : w.trustUnpriced(first, reasonText(dict, pricing.unpricedReasons[first]));
    groups.push({ identifier: first, lines: [{ kind: "unpriced", key: `${first}|unpriced`, identifier: first, explainsUnpriced: true, full: text, short: text, text }] });
  }
  return groups;
}

export function pricingBasisLines(pricing, dict, rows = LARGE_BASIS_ROWS) {
  const groups = pricingBasisGroups(pricing, dict);
  const note = pricing.complete ? null : dict.attribution.incompleteNote;
  const room = rows - (note ? 1 : 0);
  const total = groups.reduce((sum, entry) => sum + entry.lines.length, 0);
  // 规则 5 只给第一个未映射的未计价标识一行，其余的总要「另有」行，先把这一行算进预算。
  const alwaysMore = unmappedUnpriced(pricing).length > 1;
  const budget = !alwaysMore && total <= room ? room : room - 1;
  const lines = [];
  for (const entry of groups) {
    if (lines.length + entry.lines.length <= budget) {
      lines.push(...entry.lines);
      continue;
    }
    // 第一组本身就超出：预算至少 2 行时保留前几条组行与其余行，只有 1 行时只留第一条组行；没有预算时一行也不放。
    if (lines.length === 0 && budget > 0) {
      const head = entry.lines.filter((line) => line.kind !== "rest");
      const rest = budget >= 2 ? entry.lines.filter((line) => line.kind === "rest") : [];
      lines.push(...head.slice(0, budget - rest.length), ...rest);
    }
    break;
  }
  const shownKeys = new Set(lines.map((line) => line.key));
  const hiddenMappings = groups.flatMap((entry) => entry.lines).filter((line) => line.kind.startsWith("mapped") && !shownKeys.has(line.key)).length;
  const named = new Set(lines.filter((line) => line.explainsUnpriced).map((line) => line.identifier));
  const unpricedIds = new Set([...pricing.identifiers, ...pricing.mapped.filter(hasUnpriced).map((item) => item.identifier)]);
  const hiddenUnpriced = [...unpricedIds].filter((id) => !named.has(id)).length;
  const more = hiddenMappings > 0 ? dict.widgets.trustMoreBasis(hiddenMappings, hiddenUnpriced) : hiddenUnpriced > 0 ? dict.widgets.trustMore(hiddenUnpriced) : null;
  const dated = pricing.mapped.some((item) => item.groups.some((entry) => !isFact(entry)));
  return {
    title: pricing.mapped.length > 0 ? (dated ? dict.widgets.trustBasis : dict.widgets.trustBasisPlain) : dict.attribution.unpriced,
    tone: pricing.complete ? "info" : "warn",
    lines,
    more,
    note,
  };
}

// 便签是否出现：有映射时总是出现（完整时也要说明依据）；没有映射时只在不完整时出现，与现有行为相同。
export function pricingBasisVisible(pricing) {
  return pricing.mapped?.length > 0 || !pricing.complete;
}
