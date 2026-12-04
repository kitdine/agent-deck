// 额度小组件 medium 与 large 端块的版式（ux/widget.md「放下全部内容，且居中填满」）。
//
// 纯函数，不读 DOM：输入可用高度、行宽、行数、固定内容和一个量字宽的函数，输出
// 一组尺寸。原型是设计真相，原生照同一套算式实现。长度单位在 286 宽画布上 1px = 1pt。
//
// 一个“组”从上到下是：端块标题（只有 large 有）、窗口行、归属短句（只有 medium）、
// 当前登录行（只有 large）。组整体在内容区里垂直居中，由调用方的居中布局完成。
//
// 两个连续参数决定全部尺寸：
//   t ∈ [0,1]  字号，行高、条粗、行内间距跟着走
//   s ∈ [0,1]  字号到顶（或被行宽卡住）之后还有余量时，条与行内间距放松
// 其余余量交给间距：行距 gap 单独解出；同一端块的窗口行之间用同一个 gap。
//
// 画法（ux/widget.md「用户选定的画法」）：
//   medium  只有 1 个窗口时用大号百分比：左侧窗口名与整句重置倒计时，右侧百分比
//           30 到 52，下方整宽进度条。其余一律是窗口行；2 个窗口时把条、行内间距与
//           行距放大。
//   large   单块只有 1 个窗口时用与 medium 相同的大号百分比（上限同为 52）。其余是
//           窗口行，单块与双块同一套行样式，百分比比名称最多大 2（到 14）；双块的两个
//           端块字号与条粗完全相同，各自只解自己的行距。
// 4 个及以上窗口没有另设的画法。
import { fitWindows } from "./quotaRows.js";

export const MIN_FONT = 8.5;
export const MAX_FONT = 12;
export const LINE_RATIO = 1.22; // 行高 = 字号 × 1.22
const COLUMN_GAP = 6; // 行内列距
const MIN_BAR_LENGTH = 24; // 单行时进度条至少这么长
const LOGIN_CHROME = 4; // 登录行上方的分隔线 1 与内边距 3
const MIN_ROW_GAP = { two: 2.5, one: 1.5 };
const WIDTH_SAFETY = 1.02; // 量字宽与实际排版的余量
const FEW = { bar: 7, inner: 8, gap: 22 }; // medium 的 2 行放大时的上限
// large 窗口行：百分比比名称大多少、进度条（thin 为 3 行及以上的上限，full 为每个端块
// 都不超过 2 行且有余量时的上限）、行内间距与行距上限。
export const LARGE = { percentExtra: 2, bar: { thin: 5, full: 7.5 }, inner: { thin: 2.5, full: 6 }, maxGap: 28 };

const lerp = (from, to, amount) => from + (to - from) * amount;
const clamp = (value, low, high) => Math.min(high, Math.max(low, value));
const round = (value) => Math.round(value * 100) / 100;

export function metrics(mode, t, s) {
  const font = lerp(MIN_FONT, MAX_FONT, t);
  const line = font * LINE_RATIO;
  const noteFont = lerp(MIN_FONT, 10, t); // 归属短句与登录行
  const titleFont = lerp(10, 11.5, t); // 端块标题
  const two = mode === "two";
  const bar = (two ? lerp(2.5, 3.8, t) : lerp(3, 4, t)) + (two ? 0.7 : 0.5) * s;
  const inner = two ? lerp(1, 2.2, t) + 1.3 * s : 0;
  return {
    mode,
    font,
    percentFont: font,
    countdownFont: lerp(MIN_FONT, 10.5, t),
    noteFont,
    titleFont,
    line,
    noteLine: noteFont * LINE_RATIO,
    titleLine: titleFont * LINE_RATIO,
    bar,
    inner,
    rowHeight: two ? line + inner + bar : Math.max(line, bar),
    preferredGap: two ? lerp(4, 9, t) : lerp(2, 6, t),
  };
}

// s 放大行内间距；thick 为真时同时加粗进度条。
export function largeMetrics(mode, t, s, thick = true) {
  const font = lerp(MIN_FONT, MAX_FONT, t);
  const percentFont = font + LARGE.percentExtra * t;
  const line = percentFont * LINE_RATIO;
  const noteFont = lerp(MIN_FONT, 10, t);
  const titleFont = lerp(10, 11.5, t);
  const two = mode === "two";
  // 两种布局同一条粗公式，混用时两个端块的条仍一样粗（放大只发生在两行布局上，s 此时为 0）。
  const bar = lerp(lerp(2.5, LARGE.bar.thin, t), LARGE.bar.full, thick ? s : 0);
  const inner = two ? lerp(lerp(1, LARGE.inner.thin, t), LARGE.inner.full, s) : 0;
  return {
    mode,
    font,
    percentFont,
    countdownFont: lerp(MIN_FONT, 11, t),
    noteFont,
    titleFont,
    line,
    noteLine: noteFont * LINE_RATIO,
    titleLine: titleFont * LINE_RATIO,
    bar,
    inner,
    rowHeight: two ? line + inner + bar : Math.max(line, bar),
    // 字号越大、条越粗，行与行之间至少要留这么多，行才分得开。
    comfortGap: two ? lerp(MIN_ROW_GAP.two, 5, t) + 5 * s : lerp(MIN_ROW_GAP.one, 3, t),
  };
}

// 标题、短句、登录行与窗口行之间的间距跟着行距走（行距的七成），行距拉开时它们
// 一起拉开，整组保持同一种节奏；上限只防止它们和行完全脱开。
const EDGE_MAX = 26;
export const edgeGap = (gap) => clamp(gap * 0.7, 1, EDGE_MAX);

export function groupHeight(m, rows, gap, { header = false, notice = false, login = false }) {
  const edge = edgeGap(gap);
  return (
    (header ? m.titleLine + edge : 0) +
    rows * m.rowHeight +
    Math.max(0, rows - 1) * gap +
    (notice ? edge + m.noteLine : 0) +
    (login ? edge + m.noteLine + LOGIN_CHROME : 0)
  );
}

// 行宽约束只用来限制字号放大：在放得下的字号里，名称、倒计时、百分比与端块标题都
// 不截断，单行时名称列之后还留得下进度条。某段文字在最小字号下也比行宽长时
// （超长的套餐名、邮箱或厂商额度名），它按原有规则省略，绝不因此少显示窗口行。
function widthFits(m, input) {
  const { width, rows, headerParts, measure } = input;
  const text = (value, size, weight) => measure(value, size, weight) * WIDTH_SAFETY;
  const widest = (key, size, weight) => rows.reduce((most, row) => Math.max(most, text(row[key], size, weight)), 0);
  const name = widest("name", m.font, 400);
  const countdown = widest("countdown", m.countdownFont, 500);
  const percent = widest("percent", m.percentFont, 700);
  const rowWidth =
    m.mode === "two"
      ? name + countdown + percent + 2 * COLUMN_GAP
      : name + countdown + percent + MIN_BAR_LENGTH + 3 * COLUMN_GAP;
  if (rowWidth > width) return false;
  if (headerParts) {
    const [client, ...rest] = headerParts;
    const header = text(client, m.titleFont, 650) + rest.reduce((sum, part) => sum + COLUMN_GAP + text(part, m.noteFont, 400), 0);
    if (header > width) return false;
  }
  return true;
}

// 单调谓词在 [low, high] 上的最大可行值；low 必须可行。
function largest(low, high, fits) {
  if (fits(high)) return high;
  let a = low;
  let b = high;
  for (let i = 0; i < 40; i += 1) {
    const mid = (a + b) / 2;
    if (fits(mid)) a = mid;
    else b = mid;
  }
  return a;
}

function solveMode(mode, input) {
  const { height, aim, rows } = input;
  const count = rows.length;
  const parts = { header: !!input.headerParts, notice: !!input.notice, login: !!input.loginParts };
  const minGap = MIN_ROW_GAP[mode];
  const tall = (t, s, gap) => groupHeight(metrics(mode, t, s), count, gap, parts);
  // 能不能放下只看高度。
  if (tall(0, 0, minGap) > height) return null;

  const few = count <= 2;
  const target = Math.max(height * aim, tall(0, 0, minGap));
  const widthOk = (t) => widthFits(metrics(mode, t, 0), input);
  const widthLimit = widthOk(0) ? largest(0, 1, widthOk) : 0;
  // 1 到 2 行：字号放到上限，只要画布放得下；3 行及以上：在首选行距下尽量用大字号。
  const budget = few ? height : target;
  const sized = (t) => tall(t, 0, metrics(mode, t, 0).preferredGap) <= budget;
  const t = sized(0) ? largest(0, widthLimit, sized) : 0;
  const relaxed = (s) => tall(t, s, metrics(mode, t, s).preferredGap) <= target;
  const s = t >= widthLimit - 1e-6 && relaxed(0) ? largest(0, 1, relaxed) : 0;
  let m = metrics(mode, t, s);

  let gap;
  if (few && mode === "two" && t >= 1 - 1e-6) {
    // 只有 1、2 行且字号已到顶：条、行内间距与行距一起放大，把内容撑起来。
    const base = m;
    const grown = (r) => {
      const bar = lerp(base.bar, FEW.bar, r);
      const inner = lerp(base.inner, FEW.inner, r);
      return { ...base, bar, inner, rowHeight: base.line + inner + bar };
    };
    const spread = (r) => lerp(base.preferredGap, FEW.gap, r);
    const room = (r) => groupHeight(grown(r), count, spread(r), parts) <= target;
    const r = room(0) ? largest(0, 1, room) : 0;
    m = grown(r);
    gap = spread(r);
    if (groupHeight(m, count, gap, parts) > height) gap = largest(minGap, gap, (g) => groupHeight(m, count, g, parts) <= height);
    return { ...m, t, s, gap, edge: edgeGap(gap), height: groupHeight(m, count, gap, parts) };
  }
  if (few) {
    gap = tall(t, s, m.preferredGap) <= height ? m.preferredGap : largest(minGap, m.preferredGap, (g) => tall(t, s, g) <= height);
  } else {
    gap = tall(t, s, minGap) <= target ? largest(minGap, height, (g) => tall(t, s, g) <= target) : minGap;
  }
  return { ...m, t, s, gap, edge: edgeGap(gap), height: tall(t, s, gap) };
}

// 放不下时按取舍规则找出能显示的最多行；solve(subset) 放不下时返回 null。
function trimmed(rows, solve, selectWindows = fitWindows) {
  const windows = rows.map((row) => row.window);
  for (let capacity = rows.length - 1; capacity >= 1; capacity -= 1) {
    const kept = selectWindows(windows, capacity);
    const layout = solve(kept.map((window) => rows.find((row) => row.window === window)));
    if (layout) return { ...layout, windows: kept, capacity };
  }
  return null;
}

// medium。rows: [{ name, countdown, resets, percent, window }]。返回版式与实际显示的窗口。
export function solveQuotaLayout(input) {
  const { rows } = input;
  const all = rows.map((row) => row.window);
  const large = rows.length === 1 ? solveHeadline(input) : null;
  if (large) return { ...large, windows: all, capacity: null };
  const full = solveMode("two", input) ?? solveMode("one", input);
  if (full) return { ...full, windows: all, capacity: null };

  // 单行最小尺寸也放不下：画布容纳不了。按取舍规则显示放得下的部分。
  const part = trimmed(rows, (subset) => solveMode("one", { ...input, rows: subset }), input.selectWindows);
  return part ?? { ...metrics("one", 0, 0), t: 0, s: 0, gap: MIN_ROW_GAP.one, edge: 1, height: 0, windows: [], capacity: 0 };
}

/* ---------------------------------------------------- large 端块 */

const blockParts = (input) => ({ header: !!input.headerParts, notice: false, login: !!input.loginParts });
const blockHeight = (input, count, m, gap) => groupHeight(m, count, gap, blockParts(input));

// 双块先等分；紧凑行仍放不下时，可以借用另一块放下全部紧凑行后的余量。
export function lendQuotaBlockHeight(inputs) {
  if (inputs.length !== 2 || inputs.some((input) => input.rows.length === 0)) return inputs;
  const tightest = largeMetrics("one", 0, 0);
  const minima = inputs.map((input) => blockHeight(input, input.rows.length, tightest, MIN_ROW_GAP.one));
  const receiver = minima.findIndex((height, index) => height > inputs[index].height);
  if (receiver === -1) return inputs;
  const donor = 1 - receiver;
  const borrowed = Math.min(minima[receiver] - inputs[receiver].height, inputs[donor].height - minima[donor]);
  if (borrowed <= 0) return inputs;
  return inputs.map((input, index) => ({ ...input, height: input.height + (index === receiver ? borrowed : -borrowed) }));
}

// 一个端块单独能用到多大的字号：先两行布局，最小尺寸也放不下才用单行。
function largeType(mode, input) {
  const { height, aim, rows } = input;
  const count = rows.length;
  if (blockHeight(input, count, largeMetrics(mode, 0, 0), MIN_ROW_GAP[mode]) > height) return null;
  const fits = (t) => {
    const m = largeMetrics(mode, t, 0);
    return blockHeight(input, count, m, m.comfortGap) <= height * aim && widthFits(m, input);
  };
  return { mode, t: fits(0) ? largest(0, 1, fits) : 0, rows, windows: rows.map((row) => row.window), capacity: null };
}

// inputs: 每个端块一项 { height, aim, width, rows, headerParts, loginParts, measure }。
// 返回与之一一对应的版式；字号与条粗在各端块之间相同。
export function solveQuotaBlocks(inputs) {
  // 单独一个端块且只有 1 个窗口：沿用 medium 单窗口的大号百分比。放不下时照常用窗口行。
  const lone = inputs.length === 1 && inputs[0].rows.length === 1 ? solveHeadline(inputs[0]) : null;
  if (lone) return [{ ...lone, windows: inputs[0].rows.map((row) => row.window), capacity: null }];
  const types = inputs.map(
    (input) =>
      largeType("two", input) ??
      largeType("one", input) ??
      trimmed(input.rows, (subset) => {
        const headerParts = input.showOverflow ? [...input.headerParts, `+${input.rows.length - subset.length}`] : input.headerParts;
        return largeType("one", { ...input, rows: subset, headerParts });
      }, input.selectWindows) ??
      { mode: "one", t: 0, rows: [], windows: [], capacity: 0 },
  );
  const t = Math.min(...types.map((type) => type.t));
  // 有余量时放大行内间距；进度条只在每个端块都不超过 2 行时加粗，3 行起保持细条。
  const thick = types.every((type) => type.rows.length <= 2);
  const s = types.some((type) => type.mode !== "two")
    ? 0
    : Math.min(
        ...types.map((type, index) => {
          const input = inputs[index];
          const fits = (value) => {
            const m = largeMetrics("two", t, value, thick);
            return blockHeight(input, type.rows.length, m, m.comfortGap) <= input.height * input.aim;
          };
          return fits(0) ? largest(0, 1, fits) : 0;
        }),
      );
  const noteFont = Math.min(lerp(MIN_FONT, 10, t), ...inputs.map(loginFont));
  return types.map((type, index) => {
    const input = inputs[index];
    const m = { ...largeMetrics(type.mode, t, s, thick), noteFont, noteLine: noteFont * LINE_RATIO };
    const count = type.rows.length;
    const tall = (gap) => blockHeight(input, count, m, gap);
    const minGap = MIN_ROW_GAP[type.mode];
    const target = Math.max(input.height * input.aim, tall(minGap));
    const gap = largest(minGap, LARGE.maxGap, (value) => tall(value) <= target);
    return { ...m, t, s, gap, edge: edgeGap(gap), height: tall(gap), windows: type.windows, capacity: type.capacity };
  });
}

/* ---------------------------------------------------- 单个窗口的大号百分比 */

// min/max 是百分比字号范围；maxGap 之后不再拉开，整组靠居中。
const HEADLINE = { min: 30, max: 52, minGap: 6, maxGap: 30 };
const HEADLINE_SPLIT = 10; // 左侧文字与百分比之间

export function headlineMetrics(size) {
  const font = MAX_FONT;
  const countdownFont = font - 1;
  const line = font * LINE_RATIO;
  const countdownLine = countdownFont * LINE_RATIO;
  const noteFont = 10;
  const percentLine = size * 1.08;
  const bar = clamp(size * 0.17, 5, 8);
  const inner = clamp(size * 0.13, 3, 7);
  return {
    mode: "stack",
    font,
    percentFont: size,
    countdownFont,
    noteFont,
    titleFont: 11.5,
    headline: size,
    line,
    countdownLine,
    percentLine,
    noteLine: noteFont * LINE_RATIO,
    titleLine: 11.5 * LINE_RATIO,
    bar,
    inner,
    rowHeight: Math.max(percentLine, line + countdownLine) + inner + bar,
  };
}

function headlineWidthFits(m, input) {
  const { width, rows, measure } = input;
  const text = (value, size, weight) => measure(value, size, weight) * WIDTH_SAFETY;
  return rows.every(
    (row) =>
      text(row.percent, m.headline, 700) + HEADLINE_SPLIT + Math.max(text(row.name, m.font, 400), text(row.resets, m.countdownFont, 500)) <= width,
  );
}

// 登录行取放得下的最大字号（8.5 到 10）。最小字号也放不下的超长邮箱照原有规则省略。
function loginFont(input) {
  const { loginParts, width, measure } = input;
  if (!loginParts) return 10;
  const fits = (amount) => {
    const size = lerp(MIN_FONT, 10, amount);
    return loginParts.reduce((sum, part) => sum + measure(part, size, 400) * WIDTH_SAFETY, 4 * (loginParts.length - 1)) <= width;
  };
  return lerp(MIN_FONT, 10, fits(0) ? largest(0, 1, fits) : 0);
}

// 放不下时返回 null，调用方回到窗口行。
function solveHeadline(input) {
  const { height, aim } = input;
  const { min, max, minGap, maxGap } = HEADLINE;
  // medium 的固定内容是归属短句；large 端块是块头与登录行。
  const parts = { header: !!input.headerParts, notice: !!input.notice, login: !!input.loginParts };
  const noteFont = input.loginParts ? loginFont(input) : 10;
  const at = (size) => ({ ...headlineMetrics(size), noteFont, noteLine: noteFont * LINE_RATIO });
  const tall = (size, gap) => groupHeight(at(size), 1, gap, parts);
  const target = height * aim;
  const fits = (size) =>
    tall(size, minGap) <= target &&
    headlineWidthFits(at(size), input) &&
    // 块头（端名与归属短句）也不能被挤掉；这里只借行宽检查里的块头部分。
    (!input.headerParts || widthFits(at(size), { ...input, rows: [] }));
  if (!fits(min)) return null;
  const size = largest(min, max, fits);
  const gap = largest(minGap, maxGap, (g) => tall(size, g) <= target);
  return { ...at(size), t: 1, s: 1, gap, edge: edgeGap(gap), height: tall(size, gap) };
}

// 版式写成 CSS 变量，样式表里只消费，不另算。
export function layoutStyle(layout, pad) {
  const px = (value) => `${round(value)}px`;
  return {
    "--q-font": px(layout.font),
    "--q-percent": px(layout.percentFont),
    "--q-countdown": px(layout.countdownFont),
    "--q-note": px(layout.noteFont),
    "--q-title": px(layout.titleFont),
    "--q-line": px(layout.line),
    "--q-note-line": px(layout.noteLine),
    "--q-title-line": px(layout.titleLine),
    "--q-bar": px(layout.bar),
    "--q-inner": px(layout.inner),
    "--q-row": px(layout.rowHeight),
    "--q-gap": px(layout.gap),
    ...(layout.headline == null
      ? {}
      : {
          "--q-headline-line": px(layout.percentLine),
          "--q-countdown-line": px(layout.countdownLine),
        }),
    "--q-edge": px(layout.edge),
    ...(pad == null ? {} : { "--q-pad": px(pad) }),
  };
}
