// codex-auto-review-pricing（成员 A）：「已映射计价依据」在菜单栏悬停、Widget 与 CLI 共用的词表、次序与日期写法。
//
// 区间的适用范围由两项可证属性组成（requirements R1「可证路由」）：
//   endpoint          只取 official：路由归因把这笔调用定位到官方提供方且质量为 exact；
//   include_channels  凭据渠道，取值只有 api_key、personal_subscription、enterprise_usd。
// 渠道一律按 BASIS_CHANNEL_ORDER 排列，与数据里的书写次序无关；词表外的取值按原码排在最后。
//
// 映射组（architecture §A3 的 MappingGroup，三端同一组字段）：
//   evidence_class      scoped_vendor_identity（已证实区间）或 response_fact（单笔响应事实）；
//   resolved_model      目标模型；
//   rule_id、effective_from、effective_until、scope   只在区间组有，单笔响应事实组为空；
//   calls、priced_calls、rate_missing_calls           组内次数；calls − priced − rate_missing 是缺其他价格组件的次数。
// 次序：区间组按 effective_from（真实时刻）升序，同一时刻按目标模型名；单笔响应事实组排在区间组之后，按目标模型名。
// 菜单栏另带 from_date、until_date 两个显示用的 UTC 日历日，只用于显示，不参与排序。

export const BASIS_CHANNEL_ORDER = ["api_key", "personal_subscription", "enterprise_usd"];

const CHANNEL_NAMES = {
  zh: { api_key: "API key", personal_subscription: "个人订阅", enterprise_usd: "Enterprise USD" },
  en: { api_key: "API key", personal_subscription: "personal subscription", enterprise_usd: "Enterprise USD" },
};

export function orderedChannels(channels) {
  const known = BASIS_CHANNEL_ORDER.filter((channel) => channels.includes(channel));
  const unknown = channels.filter((channel) => !BASIS_CHANNEL_ORDER.includes(channel)).sort();
  return [...known, ...unknown];
}

function channelNames(scope, lang) {
  return orderedChannels(scope.include_channels).map((channel) => CHANNEL_NAMES[lang][channel] ?? channel);
}

// Widget 用的紧凑写法：官方 API key、个人订阅 / official API key, personal subscription
export function scopeCompact(scope, lang) {
  const names = channelNames(scope, lang);
  return lang === "zh" ? `官方 ${names.join("、")}` : `official ${names.join(", ")}`;
}

// 悬停与 CLI 用的路由写法：官方 API key 路由 / official API key route（多个渠道时 routes）
export function scopeRoute(scope, lang) {
  const names = channelNames(scope, lang);
  // 中文只在拉丁字母结尾时留空格：「官方 API key 路由」「官方 API key、个人订阅路由」。
  if (lang === "zh") return `官方 ${names.join("、")}${/[A-Za-z]$/.test(names.at(-1)) ? " " : ""}路由`;
  return `official ${names.join(", ")} ${names.length === 1 ? "route" : "routes"}`;
}

// 区间的 UTC 日历日：from_date 取起点所在日，until_date 取终点前一刻所在日（区间左闭右开）。
export function basisDays(fromIso, untilIso) {
  const day = (ms) => new Date(ms).toISOString().slice(0, 10);
  return { from: day(Date.parse(fromIso)), until: day(Date.parse(untilIso) - 1) };
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const split = (iso) => iso.split("-").map(Number);

// 日期范围：两端不同年，或与参照年（当前时刻所在年）不同年时，两端都写年份；同一天只写一次。
export function dayRange({ from, until }, lang, refYear) {
  const [fy, fm, fd] = split(from);
  const [uy, um, ud] = split(until);
  const withYear = fy !== uy || uy !== refYear;
  const one = (y, m, d) => (lang === "zh" ? `${withYear ? `${y}年` : ""}${m}月${d}日` : `${MONTHS[m - 1]} ${d}${withYear ? `, ${y}` : ""}`);
  if (from === until) return one(fy, fm, fd);
  return lang === "zh" ? `${one(fy, fm, fd)}–${one(uy, um, ud)}` : `${one(fy, fm, fd)} – ${one(uy, um, ud)}`;
}

const isFact = (group) => group.evidence_class === "response_fact";

export function orderedMappings(mappings) {
  return [...mappings].sort((a, b) => {
    if (isFact(a) !== isFact(b)) return isFact(a) ? 1 : -1;
    const at = isFact(a) ? 0 : Date.parse(a.effective_from) - Date.parse(b.effective_from);
    return at !== 0 ? at : a.resolved_model.localeCompare(b.resolved_model);
  });
}

// 组内次数的三分：已计价、目标在目录中没有价格、缺其他价格组件。三端都由这三个数写句子。
export function groupCounts(group) {
  const priced = group.priced_calls;
  const rateMissing = group.rate_missing_calls;
  return { calls: group.calls, priced, rateMissing, other: group.calls - priced - rateMissing };
}

const calls = (n, lang) => (lang === "zh" ? `${n} 次` : `${n} ${n === 1 ? "call" : "calls"}`);

function hoverHead(group, lang) {
  const { calls: n, priced, rateMissing, other } = groupCounts(group);
  const to = group.resolved_model;
  if (priced === n) return lang === "zh" ? `${calls(n, lang)}按 ${to} 计价` : `${calls(n, lang)} priced as ${to}`;
  if (rateMissing === n) return lang === "zh" ? `${calls(n, lang)}确认为 ${to}，目录中没有它的价格` : `${calls(n, lang)} confirmed as ${to}, which has no catalog price`;
  const parts = lang === "zh"
    ? [priced > 0 && `${priced} 次已计价`, rateMissing > 0 && `${rateMissing} 次目录中没有它的价格`, other > 0 && `${other} 次缺少其他价格组件`]
    : [priced > 0 && `${priced} priced`, rateMissing > 0 && `${rateMissing} without a catalog price`, other > 0 && `${other} missing other price components`];
  const detail = parts.filter(Boolean).join(lang === "zh" ? "，" : ", ");
  return lang === "zh" ? `${calls(n, lang)}确认为 ${to}：${detail}` : `${calls(n, lang)} confirmed as ${to}: ${detail}`;
}

// 菜单栏「按模型」悬停：每个映射组两行（次数与目标、依据），最多三组，其余合成一行。
// 数据是 PricingRow.mappings（MappingGroup 加 from_date、until_date）。
export const HOVER_MAPPING_LIMIT = 3;
export function mappingHoverLines(mappings, lang, refYear) {
  const sorted = orderedMappings(mappings);
  const lines = sorted.slice(0, HOVER_MAPPING_LIMIT).flatMap((item) => {
    if (isFact(item)) {
      return [hoverHead(item, lang), lang === "zh" ? "依据：响应自身记录的实际模型，只作用于这些响应" : "Basis: the model each response reported, for those responses only"];
    }
    const range = dayRange({ from: item.from_date, until: item.until_date }, lang, refYear);
    const basis = lang === "zh" ? `依据：厂商确认 ${range} ${scopeRoute(item.scope, lang)}的实际模型` : `Basis: vendor-confirmed model on the ${scopeRoute(item.scope, lang)}, ${range}`;
    return [hoverHead(item, lang), basis];
  });
  const rest = sorted.length - HOVER_MAPPING_LIMIT;
  if (rest > 0) lines.push(lang === "zh" ? `另有 ${rest} 段映射` : `${rest} more ${rest === 1 ? "mapping" : "mappings"}`);
  return lines;
}

// 悬停的原因行。有映射组的行：组内的缺价与其他短缺由映射行说明，原因行只写没经任何映射组解释的调用自己的原因
// （PricingRow.unmapped_reasons），不借用组内事件的原因；没有映射组的行照旧用整行的原因。
export function hoverReasonCodes(item) {
  if (!item.mappings) return item.reasons;
  return (item.unmapped_reasons ?? []).map((reason) => (reason === "model_mapping_unproven" ? "model_mapping_unproven_rest" : reason));
}
