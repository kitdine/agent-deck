// opencode-support：用量卡的页脚、附加行与会话行文案，以及用量卡的数字写法。
// 每条文案见 docs/topics/opencode-support/ux/widget.md 的文案表。
import { catalogs, formatNumber, formatTokens } from "./i18n.js";
import { fixedHalfEven, quotaPercent } from "./quotaPercent.js";

// 用量卡的数字写法与原生 WidgetFormat 相同；百分比用 quotaPercent。菜单栏和归档的现行画法仍用 i18n.js 里的写法。
// 金额满 1,000 写 $1.2k，按两位小数会进到 1,000 的也算；compact 时满 100 不带小数。
// 恰好一半时取偶，与原生和菜单栏相同。
export function widgetCost(value, { compact = false } = {}) {
  const whole = compact && value >= 99.995;
  const amount = whole ? Number(fixedHalfEven(value, 0)) : value;
  if (amount >= 999.995) return `$${fixedHalfEven(amount / 1000, 1)}k`;
  return `$${whole ? amount : fixedHalfEven(amount, 2)}`;
}

// 画出来的那几天都没有 Token 时，量级不画走势和日期刻度；只有一天时也不画。所选时段另有 Token 也一样。
export const drawsTrend = (days) => days.length > 1 && days.some((day) => day.totals.tokens > 0);

// 会话数满 10,000 用本地化短写，完整数字由辅助功能读出。
export function widgetCount(value, lang) {
  if (value < 10_000) return formatNumber(value, lang);
  return new Intl.NumberFormat(catalogs[lang].locale, { notation: "compact", maximumFractionDigits: 1 }).format(value);
}

const OLD_MINUTES = 6 * 60;

function units(minutes) {
  if (minutes < 60) return [Math.floor(minutes), "minute"];
  if (minutes < 1440) return [Math.floor(minutes / 60), "hour"];
  return [Math.floor(minutes / 1440), "day"];
}

export function shortAge(minutes, lang) {
  const [value, unit] = units(minutes);
  return lang === "zh" ? `${value}${{ minute: "分钟", hour: "小时", day: "天" }[unit]}前` : `${value}${unit[0]} ago`;
}

function fullUpdate(minutes, lang) {
  const { widgets } = catalogs[lang];
  if (minutes < 1) return widgets.updatedNow;
  const [value, unit] = units(minutes);
  const relative = new Intl.RelativeTimeFormat(catalogs[lang].locale).format(-value, unit);
  return minutes > OLD_MINUTES ? widgets.usageState.lastUpdated(relative) : widgets.updated(relative);
}

// 小号：固定一行。有缺失时时间与分隔点都收紧，短词接在后面。
// 中、大号：完整说法，限定语靠右。
export function usageFooter({ ageMinutes = 0, partial = false, observedMinutes = null, reconciliation = null }, { lang, size, period, pricing, drawsObservation }) {
  const copy = catalogs[lang].widgets.usageState;
  const full = fullUpdate(ageMinutes, lang);
  const observation = observedMinutes == null ? null : copy.observed(shortAge(observedMinutes, lang));
  const separator = partial ? "·" : " · ";
  const age = ageMinutes >= 1 ? shortAge(ageMinutes, lang) : partial ? copy.now : full;
  return {
    old: ageMinutes > OLD_MINUTES,
    update: size === "small" ? [period, age].filter(Boolean).join(separator) : full,
    qualifier: !partial ? null : size === "small" ? `·${copy.partialShort}` : copy.partial,
    observation: drawsObservation ? observation : null,
    counts: size === "large" ? reconciliationCounts(reconciliation, lang) : null,
    spoken: [size === "small" ? period : null, full, partial ? copy.partial : null, pricing, drawsObservation ? null : observation].filter(Boolean).join(" · "),
  };
}

export function reconciliationCounts(counts, lang) {
  if (!counts || counts.unavailable + counts.pending === 0) return null;
  return catalogs[lang].widgets.usageState.reconcile(counts.unavailable, counts.pending);
}

// 完整说法，只进辅助功能：小、中号的量级和构成不画计数，附在说明末尾。
export function reconciliationSpoken(counts, lang) {
  if (!counts || counts.unavailable + counts.pending === 0) return null;
  return catalogs[lang].widgets.usageState.reconcileSpoken(counts.unavailable, counts.pending, counts.overBudget);
}

// 大号可信度放不下的服务商合成一行，名称和金额由辅助功能读出。
export function hiddenProviders(items, lang) {
  const text = catalogs[lang].widgets.usageState.moreProviders(items.length);
  return { text, spoken: [text, ...items.map((item) => `${item.name} ${item.amount}`)].join(", ") };
}

export function observedText(minutes, lang) {
  return minutes == null ? null : catalogs[lang].widgets.usageState.observed(shortAge(minutes, lang));
}

// 可信度分档的读数。没有金额时改用 Token 数，Antigravity 仍写 —；有计价缺口时金额前加 ≈，$0.00 也加，
// 因为小号上推断与未归因常常都是 $0.00，不加就看不出缺口。
export function tierReading(tier, view, lang) {
  const copy = catalogs[lang].widgets.usageState;
  if (view.hasCostEstimate === false && tier.tokens != null && view.client !== "antigravity") {
    return { tokens: true, text: formatTokens(tier.tokens), spoken: `${formatTokens(tier.tokens)} ${copy.tokens}` };
  }
  if (view.hasCostEstimate === false) return { text: "—", spoken: "—" };
  const text = `${view.pricingComplete ? "" : "≈"}${widgetCost(tier.cost)}`;
  return { text, spoken: text };
}

// 计价覆盖与菜单栏同一规则：还有未计价的调用时最多写 99.9%。轨道仍按实际比例画。
export const coveragePercent = (value, unpriced) => quotaPercent(unpriced > 0 ? Math.min(99.9, value) : value);

// 沿用旧批次的小号会话行，从长到短。放不下时中文再省去「会话」，与英文同形；英文本来就没有这个词。
function retainedForms(lead, scope, count, age) {
  return [...new Set([lead, `${scope} ${count}`])].flatMap((head) => [`${head} · ${age}`, `${head}·${age}`]);
}

// 会话行。有会话范围时写范围、数量与未知数；OpenCode 没有会话来源批次，只写用量记录里的会话数。
// 大号写全。小号只有一行：给出从长到短的写法，取第一个放得下的；计数沿用旧批次时用它的时间代替未知数。
export function sessionRow(sessions, lang, size) {
  const copy = catalogs[lang].widgets.usageState;
  const noun = catalogs[lang][sessions.count === 1 ? "heroOne" : "hero"].sessions;
  if (sessions.unavailable) return { texts: [size === "small" ? copy.sessionsUnavailable : copy.sessionScopeUnavailable], spoken: copy.sessionScopeUnavailable };
  const count = widgetCount(sessions.count, lang);
  const spokenCount = `${formatNumber(sessions.count, lang)} ${noun}`;
  if (!sessions.scope) return { texts: [copy.sessionsOnly(count)], spoken: spokenCount };
  const scope = copy.scopes[sessions.scope];
  const [unknown, spokenUnknown] = sessions.unknown == null ? ["—", "—"] : [widgetCount(sessions.unknown, lang), formatNumber(sessions.unknown, lang)];
  const { retainedMinutes } = sessions;
  const retained = retainedMinutes == null ? null : fullUpdate(retainedMinutes, lang);
  const full = [`${scope.short} ${count} ${noun}`, `${copy.unknown} ${unknown}`, retained].filter(Boolean).join(" · ");
  const lead = copy.sessionLead(scope.short, count);
  return {
    old: retainedMinutes > OLD_MINUTES,
    texts: size !== "small" ? [full] : retained ? retainedForms(lead, scope.short, count, shortAge(retainedMinutes, lang))
      : [`${lead} · ${copy.unknown} ${unknown}`, `${lead}·${copy.unknown} ${unknown}`, lead],
    spoken: [scope.spoken, spokenCount, `${copy.unknown} ${spokenUnknown}`, retained].filter(Boolean).join(" · "),
  };
}
