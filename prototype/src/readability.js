// macos-widget-readability：候选版式的纯逻辑。没有 DOM 依赖，`node --test src/readability.test.js` 可直接验证。
// 规则出处：docs/archive/topics/macos-widget-readability/requirements.md 第 2、4、6、7、9 条。

export const REAL_CLIENTS = ["codex", "claude", "antigravity"];
export const isRealClient = (value) => REAL_CLIENTS.includes(value);
export const DEFAULT_QUOTA_CONFIG = { primary: "codex", secondary: "claude" };

/* ------------------------------------------------------------------ 读数与填充 */

// value：百分比（0–100），null 为未知。format 用各自界面现行的写法，不为提示改精度。
// trackPx 给出时判断填充是否不足一个像素。
export function barReading(value, format, trackPx = null) {
  if (value == null || Number.isNaN(value)) {
    return { known: false, zero: false, text: "—", fill: 0, roundsToZero: false, subPixel: false };
  }
  const text = format(value);
  const positive = value > 0;
  return {
    known: true,
    zero: value === 0,
    text,
    fill: Math.min(100, Math.max(0, value)),
    // 正值按现行精度写成 0：读数旁要标明实际大于零。
    roundsToZero: positive && Number.parseFloat(text.replace(/[^0-9.]/g, "")) === 0,
    subPixel: positive && trackPx != null && (Math.min(100, value) / 100) * trackPx < 1,
  };
}

/* ------------------------------------------------------------------ 客户端顺序 */

// 超大号：始终三个真实客户端。有效主端第一，有效且未排过的副端随后，其余按固定顺序补齐。
// undefined 是新卡默认，null 是已放置卡实际交付的空槽。空槽和旧 none 不触发提示。
export function resolveExtraLargeClients(primary = DEFAULT_QUOTA_CONFIG.primary, secondary = DEFAULT_QUOTA_CONFIG.secondary) {
  const order = [];
  if (isRealClient(primary)) order.push(primary);
  if (isRealClient(secondary) && !order.includes(secondary)) order.push(secondary);
  for (const client of REAL_CLIENTS) if (!order.includes(client)) order.push(client);
  const ignored = [];
  for (const [slot, value] of [["primary", primary], ["secondary", secondary]]) {
    if (!isRealClient(value) && value !== "none" && value != null) ignored.push({ slot, value });
  }
  return { order, ignored };
}

// 对旧来源不可区分的已放置大号，null 副槽保持单端。undefined 仍使用新卡默认。
export function resolveLargeClients(primary, secondary = DEFAULT_QUOTA_CONFIG.secondary) {
  const first = resolveSingleClient(primary);
  if (secondary === "none" || secondary === null) return [first];
  const second = isRealClient(secondary) ? secondary : null;
  if (second !== null && second === first) return [first];
  return [first, second];
}

// 小、中号只读主端；真正空主槽沿用 Codex 回退，不认识的取值保留不可用槽。
export function resolveSingleClient(primary = DEFAULT_QUOTA_CONFIG.primary) {
  if (primary === null) return DEFAULT_QUOTA_CONFIG.primary;
  return isRealClient(primary) ? primary : null;
}

// 模拟编辑器的可选项：主、副都只有三个真实客户端。
export const editorOptions = () => [...REAL_CLIENTS];

/* ------------------------------------------------------------------ 额度窗口分组与版式 */

function antigravityPool(window) {
  const knownSource = window.source === "antigravity_statusline" || window.source === "antigravity_quota";
  const fixedLabel = window.label === "Gemini" || window.label === "Claude and GPT";
  const knownDuration = window.window_minutes === 300 || window.window_minutes === 10080;
  return knownSource && fixedLabel && knownDuration ? `${window.source}:${window.label}` : null;
}

// 共享快照没有 pool_key。只合并连续的、来源与固定标签一致的窗口，保持发布顺序。
export function groupWindows(windows) {
  const groups = [];
  for (const window of windows) {
    const pool = antigravityPool(window);
    const group = groups.at(-1);
    if (pool !== null && group?.key === pool) group.windows.push(window);
    else groups.push({ key: pool ?? window.key, label: window.label ?? null, label_zh: window.label_zh ?? null, windows: [window] });
  }
  return groups;
}

// 只在已知组的时长互异、组序可保留且确有配对时使用并列画法。
export function pairable(windows) {
  if (windows.length < 4 || windows.some((window) => antigravityPool(window) === null)) return false;
  const groups = groupWindows(windows);
  return new Set(groups.map((group) => group.key)).size === groups.length
    && groups.every(({ windows }) => windows.length <= 2 && new Set(windows.map((window) => window.window_minutes)).size === windows.length)
    && groups.some((group) => group.windows.length === 2);
}

// 行高常量（px，原型里 1px = 1pt）。原生实现照这张表画，原型的 CSS 用同一组数。
export const METRICS = {
  head: 16, headGap: 4, status: 15, statusGap: 2, login: 15, loginGap: 4, pad: 5, blockGap: 8,
  headline: 52,
  rows: { row: 29, gap: 7 }, // 名称 12、百分比 15、重置 11，条 7
  cozy: { row: 25, gap: 6 }, // 名称 12、百分比 14、重置 11，条 6
  compact: { row: 21, gap: 4 }, // 名称 11、百分比 13、重置 11，条 5
  pairs: { title: 14, row: 20, gap: 3 }, // 池名 11，格内 11 / 13，条 5
  dense: { row: 15, gap: 3 }, // 单行：名称、条、重置、百分比同处一行，11
  dense10: { row: 13, gap: 2 }, // 同上，10：低于目标
  // 超大号的窄列：名称与百分比一行、条、重置时间一行；成对分组时池名一行，窗口竖排。
  stack: { row: 43, gap: 7, poolTitle: 14, poolRow: 37, poolRowGap: 4, poolGap: 5 },
  // 窄列里成对分组的紧凑画法：池名一行，每个窗口一行（时长、重置、百分比）加条。
  poolrows: { title: 14, row: 21, rowGap: 4, gap: 5 },
  columnHeadline: 92, columnPad: 7,
};

const VARIANT_ORDER = ["status", "headline", "rows", "cozy", "compact", "pairs", "dense", "dense10"];

// 一个端块里窗口区的高度。
export function bodyHeight(variant, windows) {
  const count = windows.length;
  if (count === 0) return 30; // 状态文案两行
  if (variant === "headline") return METRICS.headline;
  if (variant === "pairs") {
    const groups = groupWindows(windows).length;
    return groups * (METRICS.pairs.title + METRICS.pairs.row) + (groups - 1) * METRICS.pairs.gap;
  }
  const metric = METRICS[variant];
  if (!metric) throw new Error(`unknown variant ${variant}`);
  return count * metric.row + (count - 1) * metric.gap;
}

// 超大号窄列里窗口区的高度。
export function columnHeight(variant, windows) {
  if (variant === "headline") return METRICS.columnHeadline;
  if (variant === "poolrows") {
    const groups = groupWindows(windows);
    const metric = METRICS.poolrows;
    return groups.reduce((sum, group) => sum + metric.title + group.windows.length * metric.row + (group.windows.length - 1) * metric.rowGap, 0)
      + (groups.length - 1) * metric.gap;
  }
  if (variant !== "stack") return bodyHeight(variant, windows);
  const metric = METRICS.stack;
  if (!pairable(windows)) return windows.length * metric.row + (windows.length - 1) * metric.gap;
  const groups = groupWindows(windows);
  return groups.reduce((sum, group) => sum + metric.poolTitle + group.windows.length * metric.poolRow + (group.windows.length - 1) * metric.poolRowGap, 0)
    + (groups.length - 1) * metric.poolGap;
}

// 超大号的一列：available 是该列除去端名、标记行、登录行与内边距之后的高度。
// 先用竖排，放不下再依次换成紧凑行与单行；都放不下就是冲突。
export function planColumn(windows, available) {
  if (windows.length === 0) return { variant: "status", height: 0, conflict: false };
  const variants = windows.length === 1 ? ["headline", "rows"]
    : pairable(windows) ? ["stack", "poolrows", "dense", "dense10"] : ["stack", "compact", "dense", "dense10"];
  for (const variant of variants) {
    const height = columnHeight(variant, windows);
    if (height <= available) return { variant, height, conflict: false };
  }
  const variant = variants[variants.length - 1];
  return { variant, height: columnHeight(variant, windows), conflict: true };
}

// 按偏好排好的可用画法：先大后小，先改布局后缩字。只有 dense10 低于 11 pt。
export function variantsFor(windows) {
  const count = windows.length;
  if (count === 0) return ["status"];
  if (count === 1) return ["headline", "rows"];
  if (count <= 3) return ["rows", "cozy", "compact", "dense"];
  return pairable(windows) ? ["rows", "cozy", "compact", "pairs", "dense", "dense10"] : ["rows", "cozy", "compact", "dense", "dense10"];
}

export const variantBelowTarget = (variant) => variant === "dense10";
const singleLine = (variant) => variant === "dense" || variant === "dense10";

// 中号：一个端，没有端块外框。available 是页眉与页脚之间的高度。
// 放不下时 conflict 为真：不得默默裁掉，交回需求边界。
export function planMedium(windows, available) {
  const variants = variantsFor(windows);
  for (const variant of variants) {
    const height = bodyHeight(variant, windows);
    if (variant === "status" || height <= available) return { variant, height, conflict: false };
  }
  const variant = variants[variants.length - 1];
  return { variant, height: bodyHeight(variant, windows), conflict: true };
}

export function blockChrome(block) {
  const status = Number(block.status ?? 0);
  const login = Number(block.login ?? 0);
  return METRICS.head + METRICS.headGap + (status ? status * METRICS.status + METRICS.statusGap : 0) + (login ? METRICS.loginGap + login * METRICS.login : 0) + 2 * METRICS.pad;
}

// 大号：每个端块 { windows, status(标记行的行数，0 为没有), login(登录行的行数，0 为没有) }。各端按自己的内容取画法，高度按内容分配。
// 在放得下的组合里取：低于目标的块最少，其次单行画法最少，其次最深的档最浅，其次各档之和最小。
export function planBlocks(blocks, available) {
  const options = blocks.map((block) => variantsFor(block.windows));
  const heightOf = (index, variant) => blockChrome(blocks[index]) + bodyHeight(variant, blocks[index].windows);
  const gaps = METRICS.blockGap * Math.max(0, blocks.length - 1);
  let best = null;
  const walk = (index, chosen) => {
    if (index === blocks.length) {
      const total = chosen.reduce((sum, variant, at) => sum + heightOf(at, variant), 0) + gaps;
      if (total > available) return;
      const ranks = chosen.map((variant) => VARIANT_ORDER.indexOf(variant));
      const cost = [
        chosen.filter(variantBelowTarget).length,
        chosen.filter(singleLine).length,
        Math.max(...ranks),
        ranks.reduce((sum, rank) => sum + rank, 0),
      ];
      if (!best || lower(cost, best.cost)) best = { chosen: [...chosen], cost, total };
      return;
    }
    for (const variant of options[index]) walk(index + 1, [...chosen, variant]);
  };
  walk(0, []);
  if (best) return { blocks: best.chosen.map((variant, index) => ({ variant, height: heightOf(index, variant) })), total: best.total, conflict: false };
  const last = options.map((list) => list[list.length - 1]);
  const total = last.reduce((sum, variant, index) => sum + heightOf(index, variant), 0) + gaps;
  return { blocks: last.map((variant, index) => ({ variant, height: heightOf(index, variant) })), total, conflict: true };
}

function lower(left, right) {
  for (let index = 0; index < left.length; index += 1) if (left[index] !== right[index]) return left[index] < right[index];
  return false;
}

/* ------------------------------------------------------------------ 客户端用量对比 */

// sample.clients[client]：
//   scope: false 表示快照里没有这一端的作用域
//   periods: { available, item: { period, totals } | null }，金额字段沿用共享 DTO
//   pricing: { available, item: { period, priced_events, unpriced_events } | null }
//   series: { available, kind: "hour" | "day", items: [{ label, tokens }] } | undefined（旧快照没有按时序列）
// 先查可用性，再显示零：只有数据族可用且所选时段有项时，零才是真实的零。
export function comparisonRow(entry) {
  if (!entry || entry.scope === false) return { state: "unavailable", reason: "noScope" };
  if (!entry.periods?.available) return { state: "unavailable", reason: "familyUnavailable" };
  const period = entry.periods.item?.period;
  const totals = entry.periods.item?.totals;
  if (!totals) return { state: "unavailable", reason: "periodMissing" };
  return {
    state: "ok",
    tokens: totals.tokens,
    events: totals.events,
    zero: totals.tokens === 0 && totals.events === 0,
    amount: comparisonAmount(totals),
    coverage: comparisonCoverage(entry.pricing, period),
    peak: comparisonPeak(entry.series),
  };
}

const decimalCost = (value) => typeof value === "string" && /^-?\d+(\.\d+)?$/.test(value) ? Number(value) : NaN;

// 已知累加器可以在完全没有估价时编码为零。只在金额完整时接受 provider_cost 的零。
export function comparisonAmount(totals) {
  if (totals.pricing_complete === true) {
    const value = decimalCost(totals.provider_cost);
    if (Number.isFinite(value)) return { kind: "complete", value };
  }
  if (totals.pricing_complete === false) {
    const value = decimalCost(totals.known_provider_cost);
    if (Number.isFinite(value) && value > 0) return { kind: "partial", value };
  }
  return { kind: "none" };
}

// 覆盖的读法：分母 = 已计价 + 未计价事件数。分母为零写 —；大于零写百分比（可以是 0%）。
export function comparisonCoverageTitle(priced, total, lang) {
  return lang === "zh"
    ? `${total} 次调用中 ${priced} 次已计价`
    : `${priced} of ${total} ${total === 1 ? "call" : "calls"} priced`;
}

export function comparisonCoverage(pricing, period) {
  if (!pricing?.available || !pricing.item || (period !== undefined && pricing.item.period !== period)) return { kind: "unavailable" };
  const { priced_events: priced, unpriced_events: unpriced } = pricing.item;
  if (![priced, unpriced].every((count) => Number.isInteger(count) && count >= 0)) return { kind: "unavailable" };
  const total = priced + unpriced;
  if (total === 0) return { kind: "none", priced, total };
  return { kind: "percent", value: (priced / total) * 100, priced, total };
}

// 高峰：序列可用且有正值时给出位置；序列缺失与没有活动分开。
export function comparisonPeak(series) {
  if (!series?.available || !series.items.length) return { kind: "missing" };
  const max = Math.max(0, ...series.items.map((item) => item.tokens));
  if (max <= 0) return { kind: "flat", items: series.items, seriesKind: series.kind };
  const index = series.items.findIndex((item) => item.tokens === max);
  return { kind: "peak", index, label: series.items[index].label, items: series.items, max, seriesKind: series.kind };
}

// WidgetFormat.trendUsesTokens 检查实际显示的日桶；一个桶计价不完整就用 token 绘制整段。
export function magnitudeTrend(buckets) {
  const usesTokens = buckets.some((bucket) => bucket.costIncomplete);
  const values = buckets.map((bucket) => usesTokens ? bucket.totals.tokens : bucket.value ?? 0);
  const max = Math.max(0, ...values);
  const peak = max > 0 ? buckets[values.indexOf(max)] : null;
  return { values, unit: usesTokens ? "tokens" : "cost", peak, max };
}

// 颜色档与实际峰值都从逐日 token 得出；同一颜色档可以含多个不同的 token 数。
export function rhythmCalendar(days) {
  const max = Math.max(0, ...days.map((day) => day.totals.tokens));
  const cells = days.map(({ iso, date, totals }) => ({
    iso, date,
    level: totals.tokens > 0 ? Math.ceil(totals.tokens / max * 5) : 0,
    peak: max > 0 && totals.tokens === max,
  }));
  return { cells, peaks: cells.filter((cell) => cell.peak) };
}

// 三端共用一个刻度：满刻度是可用各端里最大的 token 数。
export function comparisonScale(rows) {
  return Math.max(0, ...rows.filter((row) => row.state === "ok").map((row) => row.tokens));
}

/* ------------------------------------------------------------------ 对比度 */

export function relativeLuminance([red, green, blue]) {
  const linear = (channel) => {
    const value = channel / 255;
    return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * linear(red) + 0.7152 * linear(green) + 0.0722 * linear(blue);
}

export function contrastRatio(first, second) {
  const [high, low] = [relativeLuminance(first), relativeLuminance(second)].sort((left, right) => right - left);
  return (high + 0.05) / (low + 0.05);
}
