// macos-widget-readability：小组件可读性对照板。
// 同一份合成数据、同一画布，左边是现行画法（Widgets.jsx 原样），右边是候选。
// 入口：?surface=widget-readability（舞台导航里的「小组件对照」）。
// 这是网页原型：字号与几何是浏览器的渲染结果，超大号画布是近似值，都不是 macOS 实测。
import { useEffect, useState } from "react";
import { ChartBar, ChartPieSlice, ClockCounterClockwise, Gauge, Scales, ShieldCheck } from "@phosphor-icons/react";
import { vendorLabel, quotaMeta } from "./data.js";
import { catalogs, formatCost, formatDate, formatTokens, spokenMaskedEmail } from "./i18n.js";
import { quotaPercent } from "./quotaPercent.js";
import {
  DEFAULT_QUOTA_CONFIG, METRICS, REAL_CLIENTS, barReading, comparisonCoverageTitle, comparisonRow, comparisonScale, editorOptions, groupWindows, pairable, planBlocks, planColumn, planMedium,
  resolveExtraLargeClients, resolveLargeClients, resolveSingleClient, variantBelowTarget,
} from "./readability.js";
import {
  COMPARE_SAMPLE_KEYS, CONFIG_PRESETS, CONFIG_PRESET_KEYS, QUOTA_SAMPLE_KEYS, USAGE_CLIENTS, compareSample, quotaReading, quotaSample, usageSpecimen,
} from "./readabilityData.js";
import { ReadPercent, ReadTrack } from "./ReadabilityTrack.jsx";
import { StageControls, useStagePrefs } from "./Stage.jsx";
import {
  Composition, Frame, Magnitude, QuotaWidget, Rhythm, Trust, WidgetLoadFailure, WidgetReadabilityContext,
  agyQuotaStatus, oldestDisplayedAt, quotaEta, quotaLogin, quotaWidgetTone, quotaWindowReset, refreshPresentation, usageHeader, widgetQuotaPlanLabel, widgetWindowLabel,
} from "./Widgets.jsx";
import { runReadabilityAudit } from "./readabilityAudit.js";
import "./readability.css";
import { quotaReadAge, quotaStabilityCopy, quotaWindowStatus } from "./quotaStability.js";

const NOW = quotaMeta.now;

// 画布（px = pt）。小、中、大号沿用原型既有画布；超大号取两张中号加间距的宽度、大号的高度，是近似值。
export const CANVAS = { small: [148, 148], medium: [286, 148], large: [286, 330], xl: [584, 330] };
// 页眉与页脚之间的高度：画布高 − 上下内边距 22 − 页眉 14 + 5 − 页脚 14 + 5。
const BODY = { small: 88, medium: 88, large: 270, xl: 270 };

const COPY = {
  zh: {
    nav: "小组件对照", title: "小组件可读性对照", subtitle: "同一份合成数据、同一画布：左边现行，右边候选。网页原型，不是 macOS 实测。",
    current: "现行", candidate: "候选", candidateOnly: "仅候选标本", sizes: { small: "小", medium: "中", large: "大", xl: "超大（近似画布）" },
    rendering: "呈现", full: "全彩", mono: "单色（模拟）", caseLabel: "对照", all: "全部",
    sharedPool: "通用额度", above: "大于零", unknown: "未知", unknownChoice: "已保存的客户端选择无法识别，未采用",
    conflict: "放不下：设计冲突，须报告", oldest: (age) => `最旧读数 ${age}前`, timeUnknown: "读取时间未知", unknownClient: "未知客户端", unknownDetail: "已保存的客户端选择无法识别",
    attribution: "额度归属未确认", attributionFull: "额度账号归属未确认",
    association: "登录关联未确认", associationFull: "登录与额度的关联未确认", login: (email) => `登录 ${email}`, partialShort: "部分缺失",
    span: (minutes) => (minutes % 1440 === 0 ? `${minutes / 1440} 天` : `${Math.round(minutes / 60)} 小时`), dueShort: "即将",
    editorTitle: "模拟编辑器（舞台）", editorNote: "保存后可重载页面核对。系统编辑器的选中态与写回待原生验收。",
    edit: "打开编辑器", close: "关闭", save: "保存", missingSlot: "未保存客户端", legacySlot: "旧值「无」",
    saved: "起始配置（注入）", primary: "客户端", secondary: "第二客户端", notListed: (value) => `已保存：${value}（不在列表中）`,
    presets: {
      fresh: "新卡默认 Codex / Claude", missingSecondary: "旧大号 Codex / 空副端", legacyNone: "旧配置：Claude / 无", nonePrimary: "旧配置：无 / Antigravity", duplicate: "副端与主端相同",
      xlMissingPrimary: "超大号 空主端 / Antigravity", xlMissingSecondary: "超大号 Antigravity / 空副端", savedPair: "已保存 Antigravity / Claude",
      unknownPrimary: "主端无法识别 / 无", unknownPrimaryClaude: "主端无法识别 / Claude", unknownSecondary: "副端无法识别",
    },
    compare: {
      title: "客户端对比", question: "谁用得多、花得多？", client: "客户端", tokens: "Token", amount: "金额", coverage: "计价覆盖", trend: "走势与高峰",
      scale: "三端共用刻度", sameSnapshot: "三端取自同一份快照", incomplete: "不完整", noEstimate: "无估价", pricingUnavailable: "计价不可用",
      noDenominator: "无需计价的调用", priced: (priced, total) => (priced === total ? "全部已计价" : `${total - priced} 次未计价`), peak: (label) => `高峰 ${label}`,
      noSeries: "无走势数据", noActivity: "无活动", unavailable: "该端用量数据不可用", stale: "已过期",
      reasons: { noScope: "快照未提供这一端", familyUnavailable: "数据未读到", periodMissing: "所选时段没有数据项" },
      hour: (hour) => `${hour}时`, updated: (minutes) => `${minutes} 分钟前更新`,
      samples: {
        full: "三端齐全", oneUnavailable: "一端不可用", trueZero: "一端真实为零", money: "金额三种读法", pricingUnavailable: "仅计价不可用",
        publishedAmounts: "发布字段中的缺价、部分金额与完整零",
        oldSnapshot: "旧快照", mixedToday: "今天 · 无分母、零和极小覆盖", tinyCoverage: "0.2% 覆盖", stale: "快照已过期", readFailed: "读取快照失败",
      },
    },
  },
  en: {
    nav: "Widget compare", title: "Widget readability comparison", subtitle: "Same synthetic data, same canvas: current on the left, candidate on the right. A web prototype, not a macOS measurement.",
    current: "Current", candidate: "Candidate", candidateOnly: "Candidate-only specimen", sizes: { small: "Small", medium: "Medium", large: "Large", xl: "Extra large (approximate canvas)" },
    rendering: "Rendering", full: "Full colour", mono: "Monochrome (simulated)", caseLabel: "Case", all: "All",
    sharedPool: "Shared limit", above: "above zero", unknown: "Unknown", unknownChoice: "An unrecognized saved client choice was skipped",
    conflict: "Does not fit: design conflict, report it", oldest: (age) => `Oldest reading ${age} ago`, timeUnknown: "Read time unknown", unknownClient: "Unknown client", unknownDetail: "The saved client choice was not recognized",
    attribution: "Quota owner unclear", attributionFull: "Quota account ownership unconfirmed",
    association: "Sign-in link unverified", associationFull: "Sign-in link to quota unconfirmed", login: (email) => `Login ${email}`, partialShort: "Partial",
    span: (minutes) => (minutes % 1440 === 0 ? `${minutes / 1440}-day` : `${Math.round(minutes / 60)}-hour`), dueShort: "now",
    editorTitle: "Mock editor (stage)", editorNote: "Reload the page to check the saved selection. System editor selection and write-back await native acceptance.",
    edit: "Open editor", close: "Close", save: "Save", missingSlot: "No client saved", legacySlot: "Legacy none",
    saved: "Starting configuration (injected)", primary: "Client", secondary: "Second client", notListed: (value) => `Saved: ${value} (not in the list)`,
    presets: {
      fresh: "New defaults: Codex / Claude", missingSecondary: "Old large: Codex / missing second client", legacyNone: "Legacy: Claude / none", nonePrimary: "Legacy: none / Antigravity", duplicate: "Second equals first",
      xlMissingPrimary: "Extra large: missing client / Antigravity", xlMissingSecondary: "Extra large: Antigravity / missing second client", savedPair: "Saved: Antigravity / Claude",
      unknownPrimary: "Unknown first / none", unknownPrimaryClaude: "Unknown first / Claude", unknownSecondary: "Unknown second",
    },
    compare: {
      title: "Client comparison", question: "Who used and spent the most?", client: "Client", tokens: "Tokens", amount: "Amount", coverage: "Pricing coverage", trend: "Trend and peak",
      scale: "same scale", sameSnapshot: "All three from one snapshot", incomplete: "incomplete", noEstimate: "no estimate", pricingUnavailable: "no pricing data",
      noDenominator: "Nothing to price", priced: (priced, total) => (priced === total ? "All priced" : `${total - priced} unpriced`), peak: (label) => `Peak ${label}`,
      noSeries: "No trend data", noActivity: "No activity", unavailable: "Usage data unavailable for this client", stale: "Stale",
      reasons: { noScope: "Not in this snapshot", familyUnavailable: "Data not read", periodMissing: "No entry for this period" },
      hour: (hour) => `${String(hour).padStart(2, "0")}:00`, updated: (minutes) => `Updated ${minutes}m ago`,
      samples: {
        full: "All three", oneUnavailable: "One unavailable", trueZero: "One true zero", money: "Three amount readings", pricingUnavailable: "Pricing only unavailable",
        publishedAmounts: "Published amounts: missing, partial and complete zero",
        oldSnapshot: "Old snapshot", mixedToday: "Today · no denominator, zero and tiny coverage", tinyCoverage: "0.2% coverage", stale: "Stale snapshot", readFailed: "Snapshot read failed",
      },
    },
  },
};

/* ------------------------------------------------------------------ 框 */

function RdFrame({ size, Icon, title, scope, scopeNote, footer, footerNote, label, children, kind }) {
  return (
    <article className={`widget widget-${size} rd-card`} data-rd-kind={kind} data-rd-size={size} aria-label={label}>
      <header>
        <span><Icon size={13} weight="fill" />{title}</span>
        <small className="rd-scope">
          {scope}
          {scopeNote && <em className="rd-flag" data-marker={scopeNote.key} title={scopeNote.full}>{scopeNote.text}</em>}
        </small>
      </header>
      <div className="widget-body">{children}</div>
      <footer>
        <span>{footer}</span>
        {footerNote && <em className="rd-flag">{footerNote}</em>}
      </footer>
    </article>
  );
}

/* ------------------------------------------------------------------ 额度：候选 */

function ago(observedAt) {
  const minutes = Math.max(0, Math.round((NOW - observedAt) / 60));
  if (minutes < 1) return "<1m";
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  return hours < 24 ? `${hours}h` : `${Math.floor(hours / 24)}d`;
}

function readingAge(shown, lang, shared = false) {
  const numericOrUnreported = shown.map(({ entry, windows }) => ({ entry, windows: windows.filter((window) => !withdrawnWindow(window)) }));
  const oldest = oldestDisplayedAt(numericOrUnreported);
  const missing = numericOrUnreported.some(({ entry, windows }) => windows.some((window) => (window.observed_at ?? entry.observed_at) == null));
  if (shown.length && shown.every(({ entry }) => entry?.stability)) {
    const prefix = shared ? (lang === "zh" ? "最早 " : "Oldest ") : "";
    return { age: missing ? COPY[lang].timeUnknown : prefix + quotaReadAge(oldest, lang), unknownAge: "" };
  }
  const format = shared ? COPY[lang].oldest : catalogs[lang].quota.observedAt;
  return { age: oldest == null ? "" : format(ago(oldest)), unknownAge: missing ? COPY[lang].timeUnknown : "" };
}

const readingTime = ({ age, unknownAge }) => [age, unknownAge].filter(Boolean).join(" · ");

function clientView(client, payload, reading, dict, lang) {
  if (client == null) {
    // 小、中、大号：不认识的取值留在原位置并显示不可用（与现行相同），候选补一句原因。
    return { client: null, name: COPY[lang].unknownClient, windows: [], markers: [], status: { reason: "unrecognized", label: dict.quota.unavailable, detail: COPY[lang].unknownDetail } };
  }
  const entry = payload.clients.find((item) => item.client === client);
  const allDisabled = payload.clients.every((item) => item.failure === "probe_disabled");
  const usable = !!entry && entry.applicable && entry.failure !== "probe_disabled" && entry.quota_context == null && reading.includes(client) && entry.windows.length > 0;
  const name = dict.clients[client];
  if (!usable) {
    const status = allDisabled ? agyQuotaStatus({ failure: "probe_disabled" }, dict, lang)
      : !reading.includes(client) ? agyQuotaStatus({ failure: "not_selected" }, dict, lang)
        : agyQuotaStatus(entry, dict, lang);
    // 没有读数时仍说明当前登录的是谁（与现行一致），只要载荷带着这一端的身份。
    return { client, name, windows: [], markers: [], status, login: entry && reading.includes(client) ? quotaLogin(entry, NOW) : null };
  }
  const markers = [];
  if (entry.stale) markers.push({ key: "stale", text: dict.quota.stale });
  if (entry.failure != null) markers.push({ key: "partial", text: entry.stability ? quotaStabilityCopy(lang).failed : dict.status.partial });
  if (entry.attribution_confirmed === false) markers.push({ key: "attribution", text: entry.stability ? quotaStabilityCopy(lang).unconfirmed : COPY[lang].attribution, full: COPY[lang].attributionFull });
  return {
    client, name, entry, windows: entry.windows, markers, status: null,
    ...readingAge([{ entry, windows: entry.windows }], lang),
    plan: entry.stopped ? entry.plan : widgetQuotaPlanLabel(entry, NOW),
    login: entry.stopped ? { email: entry.identity.email_masked, unconfirmed: false } : quotaLogin(entry, NOW),
  };
}

// 行内的短写法：只在窄格与单行里用；完整句子在该行的无障碍名称里。
const resetShort = (window, copy) => {
  if (window.resets_at == null) return "—";
  return window.resets_at <= NOW ? copy.dueShort : quotaEta(window.resets_at, NOW);
};
const percentOf = (window, lang, className = "") => (
  <ReadPercent value={window.used_percent} format={quotaPercent} lang={lang} className={`quota-digits ${window.displayState === "expired" ? "info" : quotaWidgetTone(window.used_percent)} ${className}`} />
);
const withdrawnWindow = (window) => window.displayState === "expired" && window.used_percent == null;
const trackOf = (window) => withdrawnWindow(window) || window.displayState === "history" ? null : <ReadTrack value={window.used_percent}
  tone={window.displayState === "expired" ? "info" : quotaWidgetTone(window.used_percent)} />;
const spoken = (window, dict, lang) => {
  const reading = barReading(window.used_percent, quotaPercent);
  const above = reading.roundsToZero ? `（${COPY[lang].above}）` : "";
  return [widgetWindowLabel(window, dict), `${reading.known ? reading.text : COPY[lang].unknown}${above}`,
    quotaWindowStatus(window, lang)?.text, window.displayState === "history" ? quotaStabilityCopy(lang).previous : withdrawnWindow(window) ? null : quotaWindowReset(window, dict, NOW)].filter(Boolean).join(" · ");
};

function StabilityRow({ window, lang, compact = false }) {
  const dict = catalogs[lang];
  const copy = COPY[lang];
  const previous = window.displayState === "history";
  return (
    <div className="qs-row" data-window-key={window.key} data-period={previous ? "previous" : "current"}>
      <div className="qs-title">
        <QuotaColumnLabel window={window} dict={dict} span={copy.span} />
        <QuotaWindowMark window={window} lang={lang} />
        {previous ? (
          <span className="quota-previous">{quotaStabilityCopy(lang).previous} {window.used_percent == null ? "—" : quotaPercent(window.used_percent)}</span>
        ) : <>
          {compact && trackOf(window)}
          {compact && <span className="rd-q-reset">↻ {resetShort(window, copy)}</span>}
          {percentOf(window, lang)}
        </>}
      </div>
      {!compact && <div className="qs-detail">
        <span data-read-age>{quotaReadAge(window.observed_at, lang)}</span>
        {!previous && <>
          {trackOf(window)}
          <span className="rd-q-reset">↻ {resetShort(window, copy)}</span>
        </>}
      </div>}
    </div>
  );
}

function QuotaWindowMark({ window, lang }) {
  const status = quotaWindowStatus(window, lang, true);
  if (!status) return null;
  return <small className="rd-q-mark" data-window-status={status.key} title={quotaWindowStatus(window, lang).text}>
    {status.text}
  </small>;
}

function QuotaColumnLabel({ window, dict, span }) {
  const label = widgetWindowLabel(window, dict);
  if (!Number.isFinite(window.window_minutes) || window.window_minutes <= 0) {
    return <span className="rd-q-name" title={label}>{label}</span>;
  }
  return <>
    <span className="rd-q-span" data-quota-span>{span(window.window_minutes)}</span>
    {window.label && <span className="rd-q-name" title={label}>{vendorLabel(window, dict)}</span>}
  </>;
}

// variant：headline / rows / cozy / compact / pairs / dense / dense10 / stack（超大号的窄列）
function QuotaWindows({ windows, variant, lang, width = BLOCK_TEXT_WIDTH, preserveSpan = false, compact = false }) {
  const dict = catalogs[lang];
  const copy = COPY[lang];
  if (windows.some((w) => w.displayState !== undefined) && (windows.length > 1 || windows[0].displayState === "history")) {
    return <div className="qs-rows">{windows.map((window) => (
      <StabilityRow key={window.key} window={window} lang={lang} compact={compact} />
    ))}</div>;
  }
  if (variant === "headline") {
    const window = windows[0];
    return (
      <div className="rd-q-headline" role="group" aria-label={spoken(window, dict, lang)} data-window-key={window.key}>
        <div className="rd-q-hl-text">
          {preserveSpan ? <QuotaColumnLabel window={window} dict={dict} span={copy.span} />
            : <span className="rd-q-name">{widgetWindowLabel(window, dict)}</span>}
          <QuotaWindowMark window={window} lang={lang} />
          <span className="rd-q-reset">{quotaWindowReset(window, dict, NOW)}</span>
        </div>
        {percentOf(window, lang, "rd-q-hl-pct")}
        {trackOf(window)}
      </div>
    );
  }
  if (variant === "pairs" || variant === "poolrows" || (variant === "stack" && pairable(windows))) {
    return (
      <div className={`rd-q-pools rd-q-${variant}`}>
        {groupWindows(windows).map((group) => (
          <div className="rd-q-pool" key={group.key}>
            <div className="rd-q-pool-title">{(group.label && vendorLabel(group, dict)) || copy.sharedPool}</div>
            <div className="rd-q-cells">
              {group.windows.map((window) => (
                <div className="rd-q-row" key={window.key} role="group" aria-label={spoken(window, dict, lang)} data-window-key={window.key}>
                  <div className="rd-q-line">
                    <span className={preserveSpan ? "rd-q-span" : "rd-q-name"} data-quota-span={preserveSpan ? "" : undefined}>{copy.span(window.window_minutes)}</span>
                    <QuotaWindowMark window={window} lang={lang} />
                    {variant !== "stack" && <span className="rd-q-reset">{resetShort(window, copy)}</span>}
                    {percentOf(window, lang)}
                  </div>
                  {trackOf(window)}
                  {variant === "stack" && <span className="rd-q-reset">{quotaWindowReset(window, dict, NOW)}</span>}
                </div>
              ))}
            </div>
          </div>
        ))}
      </div>
    );
  }
  // 宽松的两档把重置时间写成整句；名称、整句与百分比一行放不下时改用短写法，名称不截断。
  const roomy = variant === "rows" || variant === "cozy";
  const sentenceFits = (window) => textWidth(widgetWindowLabel(window, dict), 400, 12) + 6 + textWidth(quotaWindowReset(window, dict, NOW), 400)
    + 6 + textWidth(window.used_percent == null ? "—" : quotaPercent(window.used_percent), 650, variant === "rows" ? 15 : 14) + 2 <= width;
  const sentence = roomy && windows.every(sentenceFits);
  return (
    <div className={`rd-q-rows rd-q-${variant}`}>
      {windows.map((window) => {
        const label = widgetWindowLabel(window, dict);
        if (variant === "dense" || variant === "dense10") {
          return (
            <div className="rd-q-row rd-q-oneline" key={window.key} role="group" aria-label={spoken(window, dict, lang)} data-window-key={window.key}>
              <span className="rd-q-name" title={label}>{label}</span>
              <QuotaWindowMark window={window} lang={lang} />
              {trackOf(window)}
              <span className="rd-q-reset">{resetShort(window, copy)}</span>
              {percentOf(window, lang)}
            </div>
          );
        }
        return (
          <div className="rd-q-row" key={window.key} role="group" aria-label={spoken(window, dict, lang)} data-window-key={window.key}>
            <div className="rd-q-line">
              {preserveSpan ? <QuotaColumnLabel window={window} dict={dict} span={copy.span} />
                : <span className="rd-q-name" title={label}>{label}</span>}
              <QuotaWindowMark window={window} lang={lang} />
              {variant !== "stack" && <span className="rd-q-reset">{sentence ? quotaWindowReset(window, dict, NOW) : resetShort(window, copy)}</span>}
              {percentOf(window, lang)}
            </div>
            {trackOf(window)}
            {variant === "stack" && <span className="rd-q-reset">{quotaWindowReset(window, dict, NOW)}</span>}
          </div>
        );
      })}
    </div>
  );
}

// 端块标记行要占几行：读数时间与各标记按 11px 排，放不下就折行。版式规划按这个行数留高度。
// 原生实现用系统的文字测量做同一件事；这里用 canvas 量，字体取页面实际字体。
const BLOCK_TEXT_WIDTH = CANVAS.large[0] - 2 * 11 - 3 - 8 - 6;
const COLUMN_TEXT_WIDTH = Math.floor((CANVAS.xl[0] - 2 * 11 - 2 * 10) / 3) - 3 - 8 - 6;
let measurer = null;
function textWidth(text, weight, size = 11) {
  measurer ??= document.createElement("canvas").getContext("2d");
  measurer.font = `${weight} ${size}px ${getComputedStyle(document.body).fontFamily}`;
  return Math.ceil(measurer.measureText(text).width);
}
// 额度归属紧跟端名，端名那一行放不下时落到标记行。
// 标记行放读数时间、已过期、部分不可用，放不下就折行。返回各处放什么，以及标记行的行数。
function blockMarks(view, available = BLOCK_TEXT_WIDTH) {
  if (view.status) return { headerFlag: null, line: [], lines: 0, ageInHeader: false };
  const markers = view.unknownAge ? [...view.markers, { key: "time", text: view.unknownAge }] : view.markers;
  const attribution = markers.find((marker) => marker.key === "attribution") ?? null;
  const others = markers.filter((marker) => marker.key !== "attribution");
  const headerBase = textWidth(view.name, 650, 12) + (view.plan ? 6 + textWidth(view.plan, 400) : 0);
  const flagWidth = attribution ? 6 + textWidth(attribution.text, 600) : 0;
  const ageWidth = view.age ? 6 + textWidth(view.age, 400) : 0;
  const inHeader = !!attribution && headerBase + flagWidth + (others.length === 0 ? ageWidth : 0) <= available;
  const line = inHeader ? others : markers;
  if (line.length === 0) return { headerFlag: inHeader ? attribution : null, line, lines: 0, ageInHeader: true };
  let lines = 1;
  let used = textWidth(view.age, 400);
  for (const marker of line) {
    const next = textWidth(marker.text, 600);
    if (used === 0) used = next;
    else if (used + 8 + next > available) { lines += 1; used = next; } else used += 8 + next;
  }
  return { headerFlag: inHeader ? attribution : null, line, lines, ageInHeader: false };
}
const statusLines = (view, available = BLOCK_TEXT_WIDTH) => blockMarks(view, available).lines;
// 登录先试整句，再试已遮蔽的登录名加关联状态。窄列给关联状态独立一行。
function loginLayout(view, lang, available = COLUMN_TEXT_WIDTH) {
  const email = view.login?.email;
  if (!email) return { lines: 0 };
  if (!view.login.unconfirmed) return { lines: 1 };
  const room = available - 4 - textWidth(COPY[lang].association, 600);
  if (textWidth(catalogs[lang].widgets.quotaSignedIn(email), 400) <= room) return { lines: 1 };
  if (textWidth(email, 400) <= room) return { lines: 1, bare: true };
  return { lines: 2 };
}

function QuotaLoginLine({ login, lang, layout = "block", stacked = false, bare = false }) {
  if (!login?.email) return null;
  const dict = catalogs[lang];
  const copy = COPY[lang];
  const full = dict.widgets.quotaSignedIn(login.email);
  const label = dict.widgets.quotaSignedIn(spokenMaskedEmail(login.email, dict));
  const shown = bare || layout === "small" ? login.email : layout === "medium" ? copy.login(login.email) : full;
  return (
    <div className={`rd-q-login rd-q-login-${layout}${stacked ? " is-stacked" : ""}`} data-rd-login role="group"
      aria-label={login.unconfirmed ? `${label} · ${copy.associationFull}` : label}>
      <span title={full} aria-hidden="true">{shown}</span>
      {login.unconfirmed && <em data-marker="association" title={copy.associationFull} aria-hidden="true">{copy.association}</em>}
    </div>
  );
}

function QuotaStatus({ status }) {
  return (
    <div className="rd-q-none" data-quota-status={status.reason}>
      <b>{status.label}</b>
      {status.detail && <small>{status.detail}</small>}
    </div>
  );
}

function QuotaBlock({ view, variant, lang, height, textWidthAvailable = BLOCK_TEXT_WIDTH, preserveSpan = false }) {
  const marks = blockMarks(view, textWidthAvailable);
  const login = loginLayout(view, lang, textWidthAvailable);
  return (
    <section className="rd-q-block" data-client={view.client ?? "unrecognized"} data-variant={variant} data-plan-height={height ?? undefined}>
      <header>
        <strong>{view.name}</strong>
        {view.plan && <small className="rd-q-plan" title={view.plan}>{view.plan}</small>}
        {marks.headerFlag && <em className="rd-flag" data-marker="attribution" title={marks.headerFlag.full ?? marks.headerFlag.text}>{marks.headerFlag.text}</em>}
        {!view.status && marks.ageInHeader && <small className="rd-q-age">{view.age}</small>}
      </header>
      {marks.lines > 0 && (
        <div className="rd-q-status">
          {view.age && <span>{view.age}</span>}
          {marks.line.map((marker) => <em key={marker.key} data-marker={marker.key} title={marker.full ?? marker.text}>{marker.text}</em>)}
        </div>
      )}
      {view.status ? <QuotaStatus status={view.status} /> : <QuotaWindows windows={view.windows} variant={variant} lang={lang} width={textWidthAvailable} preserveSpan={preserveSpan} />}
      <QuotaLoginLine login={view.login} lang={lang} stacked={login.lines === 2} bare={login.bare} />
    </section>
  );
}

export function QuotaCandidate({ size, lang, payload, reading = REAL_CLIENTS, primary, secondary, preserveXLSpan = false }) {
  const dict = catalogs[lang];
  const copy = COPY[lang];
  const title = dict.widgets.kinds.quota.title;
  const view = (client) => clientView(client, payload, reading, dict, lang);
  const footerOf = (views, shared) => readingTime(readingAge(views.filter((item) => !item.status), lang, shared));

  if (size === "small" || size === "medium") {
    const item = view(resolveSingleClient(primary));
    const login = item.login?.email ? item.login : null;
    // 小号头部放不下「未知客户端」，原因写在正文里。
    const frame = { size, Icon: Gauge, title, kind: "quota", scope: item.client == null && size === "small" ? "" : item.name };
    if (item.status) {
      return (
        <RdFrame {...frame} footer="" label={`${title} · ${item.name} · ${item.status.label}`}>
          <QuotaStatus status={item.status} />
          <QuotaLoginLine login={login} lang={lang} layout={size} stacked={size === "small" && login?.unconfirmed} />
        </RdFrame>
      );
    }
    const stateNotes = item.markers.filter((marker) => marker.key !== "attribution").map((marker) => marker.text);
    const attributionMarker = item.markers.find((marker) => marker.key === "attribution");
    if (size === "small") {
      const history = item.windows.filter((w) => w.displayState === "history");
      const current = item.windows.filter((w) => w.displayState !== "history" && !withdrawnWindow(w));
      const candidates = current.filter((w) => w.used_percent != null);
      const previous = !candidates.length && history.length > 0;
      if (previous) candidates.push(history.reduce((a, b) => a.observed_at >= b.observed_at ? a : b));
      if (!candidates.length) candidates.push(...current);
      if (candidates.length === 0) {
        const status = { reason: "expired", label: quotaWindowStatus(item.windows[0], lang, true).text };
        return <RdFrame {...frame} footer="" label={status.label}><QuotaStatus status={status} /></RdFrame>;
      }
      const window = item.client === "antigravity"
        ? candidates.reduce((best, each) => ((each.used_percent ?? -1) > (best.used_percent ?? -1) ? each : best))
        : candidates.reduce((best, each) => (each.used_percent > best.used_percent ? each : best));
      const compact = !!(attributionMarker || login || window.displayState);
      const age = readingTime(readingAge([{ entry: item.entry, windows: [window] }], lang));
      const smallFooter = [age, ...item.markers.filter((marker) => marker.key !== "attribution").map((marker) => marker.key === "partial" && !item.entry.stability ? copy.partialShort : marker.text)].join(lang === "zh" ? "·" : " · ");
      const spokenFooter = [age, ...stateNotes].join(" · ");
      return (
        <RdFrame {...frame} footer={smallFooter} label={`${title} · ${item.name} · ${spoken(window, dict, lang)}${attributionMarker ? ` · ${attributionMarker.full}` : ""} · ${spokenFooter}`}>
          <div className={`rd-q-small${compact ? " has-note" : ""}`} data-window-key={window.key}>
            {item.entry.stability && item.plan && <span className="rd-q-plan">{item.plan}</span>}
            <span className="rd-q-name" title={widgetWindowLabel(window, dict)}>{widgetWindowLabel(window, dict)}</span>
            {previous ? <>
              <QuotaWindowMark window={window} lang={lang} />
              <span className="quota-previous">{quotaStabilityCopy(lang).previous} {quotaPercent(window.used_percent)}</span>
            </> : <>
            <div className="rd-q-line">
              {percentOf(window, lang, "rd-q-hl-pct")}
              {compact && <span className="rd-q-reset" title={quotaWindowReset(window, dict, NOW)}>{resetShort(window, copy)}</span>}
            </div>
            {trackOf(window)}
            <QuotaWindowMark window={window} lang={lang} />
            {!compact && <span className="rd-q-reset">{quotaWindowReset(window, dict, NOW)}</span>}
            </>}
            {attributionMarker && <span className="rd-q-note" data-marker="attribution" title={attributionMarker.full}>{attributionMarker.text}</span>}
            <QuotaLoginLine login={login} lang={lang} layout="small" stacked={login?.unconfirmed} />
          </div>
        </RdFrame>
      );
    }
    const footer = [readingTime(item), ...stateNotes].join(" · ");
    const plan = planMedium(item.windows, BODY.medium - (login ? 15 : 0));
    return (
      <RdFrame {...frame} scopeNote={attributionMarker} footer={footer} footerNote={plan.conflict ? copy.conflict : null}
        label={`${title} · ${item.name}${attributionMarker ? ` · ${attributionMarker.full}` : ""} · ${footer}`}>
        <div className="rd-q-medium" data-variant={plan.variant} data-conflict={plan.conflict ? "true" : undefined} data-below-target={variantBelowTarget(plan.variant) ? "true" : undefined}>
          <QuotaWindows windows={item.windows} variant={plan.variant} lang={lang} width={CANVAS.medium[0] - 2 * 11} compact />
        </div>
        <QuotaLoginLine login={login} lang={lang} layout="medium" />
      </RdFrame>
    );
  }

  if (size === "large") {
    const views = resolveLargeClients(primary, secondary).map(view);
    const footer = footerOf(views, views.length > 1);
    const plan = planBlocks(views.map((item) => ({ windows: item.windows, status: statusLines(item), login: loginLayout(item, lang, BLOCK_TEXT_WIDTH).lines })), BODY.large);
    return (
      <RdFrame size={size} Icon={Gauge} title={title} kind="quota" scope={views.length === 1 ? views[0].name : ""}
        footer={footer}
        footerNote={plan.conflict ? copy.conflict : null}
        label={[title, ...views.map((item) => item.name), footer].filter(Boolean).join(" · ")}>
        <div className="rd-q-blocks" data-conflict={plan.conflict ? "true" : undefined} data-solo={views.length === 1 ? "true" : undefined}>
          {views.map((item, index) => (
            <QuotaBlock key={item.client ?? `slot-${index}`} view={item} variant={plan.blocks[index].variant} lang={lang} height={plan.blocks[index].height} />
          ))}
        </div>
      </RdFrame>
    );
  }

  const resolved = resolveExtraLargeClients(primary, secondary);
  const views = resolved.order.map(view);
  const footer = footerOf(views, true);
  // 每列各自规划：除去端名、标记行、登录行与内边距之后的高度留给窗口。
  const columns = views.map((item) => {
    const login = loginLayout(item, lang).lines;
    const status = statusLines(item, COLUMN_TEXT_WIDTH);
    const chrome = 2 * METRICS.columnPad + METRICS.head + METRICS.headGap + (status ? status * METRICS.status + METRICS.statusGap : 0) + (login ? METRICS.loginGap + login * METRICS.login : 0);
    return planColumn(item.windows, BODY.xl - chrome);
  });
  const columnConflict = columns.some((column) => column.conflict);
  return (
    <RdFrame size="xl" Icon={Gauge} title={title} kind="quota" scope=""
      footer={footer}
      footerNote={[columnConflict && copy.conflict, resolved.ignored.length > 0 && copy.unknownChoice].filter(Boolean).join(" · ")}
      label={[title, ...views.map((item) => item.name), footer].filter(Boolean).join(" · ")}>
      <div className="rd-q-columns" data-rd-xl-order={resolved.order.join(",")} data-rd-ignored={resolved.ignored.map((item) => item.slot).join(",")} data-conflict={columnConflict ? "true" : undefined}>
        {views.map((item, index) => (
          <QuotaBlock key={item.client} view={item} lang={lang} variant={item.status ? "status" : columns[index].variant}
            textWidthAvailable={COLUMN_TEXT_WIDTH} preserveSpan={preserveXLSpan} />
        ))}
      </div>
    </RdFrame>
  );
}

/* ------------------------------------------------------------------ 客户端用量对比（超大号，新种类） */

function compareLabel(item, kind, lang) {
  const copy = COPY[lang].compare;
  return kind === "hour" ? copy.hour(item.hour) : formatDate(item.date, lang);
}

export function CompareCard({ sampleKey, lang }) {
  const dict = catalogs[lang];
  const copy = COPY[lang].compare;
  const sample = compareSample(sampleKey);
  const rows = REAL_CLIENTS.map((client) => ({ client, row: comparisonRow(sample.clients[client]) }));
  const scale = comparisonScale(rows.map((item) => item.row));
  const period = sample.period === "today" ? dict.widgets.periodToday : dict.periods[sample.period];
  const refresh = refreshPresentation(sample.refresh, dict);
  const footer = sample.refresh === "old" ? `${refresh.footer} · ${copy.stale}` : copy.updated(sample.generatedAgoMinutes);
  return (
    <RdFrame size="xl" Icon={Scales} title={copy.title} kind="compare" scope={period}
      footer={refresh.failure?.footer ?? `${footer} · ${copy.sameSnapshot}`}
      label={`${copy.title} · ${period} · ${refresh.failure?.title ?? footer}`}>
      {refresh.failure ? <WidgetLoadFailure copy={refresh.failure} /> : <div className="rd-c" data-rd-compare={sampleKey} role="table">
        <div className="rd-c-head" role="row">
          <span role="columnheader">{copy.client}</span>
          <span role="columnheader">{copy.tokens}<em>{copy.scale}</em></span>
          <span role="columnheader">{copy.amount}</span>
          <span role="columnheader">{copy.coverage}</span>
          <span role="columnheader">{copy.trend}</span>
        </div>
        {rows.map(({ client, row }) => (
          <div className="rd-c-row" role="row" key={client} data-client={client} data-state={row.state}>
            <strong className="rd-c-client" role="rowheader">{dict.clients[client]}</strong>
            {row.state !== "ok" ? (
              <div className="rd-c-unavailable" role="cell" data-reason={row.reason}>
                <b>{copy.unavailable}</b>
                <small>{copy.reasons[row.reason]}</small>
              </div>
            ) : (
              <>
                <div className="rd-c-tokens" role="cell" data-tokens={row.tokens}>
                  <b>{formatTokens(row.tokens)}</b>
                  <ReadTrack value={scale > 0 ? (row.tokens / scale) * 100 : 0} tone="info" />
                </div>
                <div className="rd-c-amount" role="cell" data-amount={row.amount.kind}>
                  {row.amount.kind === "complete" && <b>{formatCost(row.amount.value, lang)}</b>}
                  {row.amount.kind === "partial" && <><b>≈{formatCost(row.amount.value, lang)}</b><small className="rd-warn">{copy.incomplete}</small></>}
                  {row.amount.kind === "none" && <><b>—</b><small>{copy.noEstimate}</small></>}
                </div>
                <div className="rd-c-coverage" role="cell" data-coverage={row.coverage.kind}>
                  {row.coverage.kind === "percent" && (
                    <>
                      <ReadPercent value={row.coverage.value} format={quotaPercent} lang={lang} as="b" />
                      <ReadTrack value={row.coverage.value} tone="good" />
                      <small title={comparisonCoverageTitle(row.coverage.priced, row.coverage.total, lang)}>{copy.priced(row.coverage.priced, row.coverage.total)}</small>
                    </>
                  )}
                  {row.coverage.kind !== "percent" && <>
                    <ReadPercent value={null} format={quotaPercent} lang={lang} as="b" unknown={row.coverage.kind === "none" ? copy.noDenominator : copy.pricingUnavailable} />
                    <ReadTrack value={null} /><small>{row.coverage.kind === "none" ? copy.noDenominator : copy.pricingUnavailable}</small>
                  </>}
                </div>
                <div className="rd-c-trend" role="cell" data-peak={row.peak.kind}>
                  {row.peak.kind === "missing" && <small>{copy.noSeries}</small>}
                  {row.peak.kind === "flat" && <><div className="rd-c-bars is-flat" /><small>{copy.noActivity}</small></>}
                  {row.peak.kind === "peak" && (
                    <>
                      <div className="rd-c-bars" aria-hidden="true">
                        {row.peak.items.map((item, index) => (
                          <i key={index} data-peak={index === row.peak.index ? "true" : undefined}
                            style={{ height: item.tokens <= 0 ? "0" : `max(1px, ${(item.tokens / row.peak.max) * 100}%)` }} />
                        ))}
                      </div>
                      <small>{copy.peak(compareLabel(row.peak.items[row.peak.index], row.peak.seriesKind, lang))}</small>
                    </>
                  )}
                </div>
              </>
            )}
          </div>
        ))}
      </div>}
    </RdFrame>
  );
}

/* ------------------------------------------------------------------ 对照板 */

function Pair({ id, caption, current, candidate, lang, note }) {
  const copy = COPY[lang];
  return (
    <div className="rd-pair" data-rd-pair={id}>
      {caption && <div className="rd-pair-caption">{caption}</div>}
      <div className="rd-pair-cards">
        {current && (
          <figure data-rd-variant="current" data-rd-card={id}>
            <figcaption>{copy.current}</figcaption>
            {current}
          </figure>
        )}
        <figure data-rd-variant="candidate" data-rd-card={id}>
          <figcaption>{current ? copy.candidate : copy.candidateOnly}</figcaption>
          <div className="rd">{candidate}</div>
        </figure>
      </div>
      {note && <p className="rd-pair-note">{note}</p>}
    </div>
  );
}

function QuotaPair({ id, size, sampleKey, primary, secondary = "none", lang, caption, note }) {
  const sample = quotaSample(sampleKey);
  const reading = quotaReading(sample);
  return (
    <Pair id={id} lang={lang} caption={caption} note={note}
      current={size !== "xl" ? (
        <QuotaWidget size={size} lang={lang} agy="default" payload={sample} reading={reading} widgetClient={primary} widgetSecondClient={secondary} />
      ) : null}
      candidate={<QuotaCandidate size={size} lang={lang} payload={sample} reading={reading} primary={primary} secondary={secondary} />} />
  );
}

const USAGE_KINDS = [
  { key: "magnitude", Renderer: Magnitude, Icon: ChartBar },
  { key: "composition", Renderer: Composition, Icon: ChartPieSlice },
  { key: "trust", Renderer: Trust, Icon: ShieldCheck },
  { key: "rhythm", Renderer: Rhythm, Icon: ClockCounterClockwise },
];

const CANDIDATE_USAGE = { exactFill: true };

function UsagePairs({ lang, usageClient, variant, kinds = USAGE_KINDS, sizes = ["small", "medium", "large"], prefix = "usage", label }) {
  const dict = catalogs[lang];
  const specimen = usageSpecimen(usageClient, variant);
  return kinds.flatMap(({ key, Renderer }) => sizes.map((size) => {
    const card = <Renderer size={size} lang={lang} usageClient={usageClient} specimen={specimen} />;
    return (
      <Pair key={`${key}-${size}`} id={`${prefix}-${key}-${size}`} lang={lang}
        caption={[dict.widgets.kinds[key].name, COPY[lang].sizes[size], label].filter(Boolean).join(" · ")}
        current={card}
        candidate={<WidgetReadabilityContext.Provider value={CANDIDATE_USAGE}>{card}</WidgetReadabilityContext.Provider>} />
    );
  }));
}

const usageKinds = (...keys) => USAGE_KINDS.filter(({ key }) => keys.includes(key));

const SLOT_PARAMS = { primary: "rdPrimary", secondary: "rdSecondary" };

function MockEditor({ lang, config, saveConfig, preset, setPreset }) {
  const [draft, setDraft] = useState(null);
  const dict = catalogs[lang];
  const copy = COPY[lang];
  const options = editorOptions();
  const select = (slot) => {
    const value = draft[slot] === undefined ? DEFAULT_QUOTA_CONFIG[slot] : draft[slot];
    const listed = options.includes(value);
    const savedLabel = value === null ? copy.missingSlot : value === "none" ? copy.legacySlot : copy.notListed(value);
    return (
      <label>
        {copy[slot]}
        <select data-rd-editor={slot} value={listed ? value : "__saved"} onChange={(event) => setDraft({ ...draft, [slot]: event.target.value })}>
          {!listed && <option value="__saved" disabled>{savedLabel}</option>}
          {options.map((client) => <option key={client} value={client}>{dict.clients[client]}</option>)}
        </select>
      </label>
    );
  };
  const dirty = draft !== null && Object.keys(SLOT_PARAMS).some((slot) => draft[slot] !== config[slot]);
  return (
    <div className="rd-editor" data-rd-editor-panel>
      <strong>{copy.editorTitle}</strong>
      <label>
        {copy.saved}
        <select data-rd-preset value={preset} onChange={(event) => { setDraft(null); setPreset(event.target.value); }}>
          {CONFIG_PRESET_KEYS.map((key) => <option key={key} value={key}>{copy.presets[key]}</option>)}
        </select>
      </label>
      <button type="button" data-rd-edit aria-expanded={draft !== null} onClick={() => setDraft(draft === null ? config : null)}>
        {draft === null ? copy.edit : copy.close}
      </button>
      {draft !== null && <>
        {select("primary")}
        {select("secondary")}
        <button type="button" data-rd-save disabled={!dirty} onClick={() => { saveConfig(draft); setDraft(null); }}>{copy.save}</button>
      </>}
      <p>{copy.editorNote}</p>
    </div>
  );
}

const CASES = [
  "quota-daily", "quota-counts", "quota-states", "quota-identity", "quota-freshness", "quota-tiny", "quota-xl", "quota-config", "compare", "compare-vs-large", "usage", "usage-partial", "usage-edge", "usage-unavailable",
];

export function ReadabilityBoard() {
  const prefs = useStagePrefs();
  const { lang, theme } = prefs;
  const copy = COPY[lang];
  const dict = catalogs[lang];
  const partialClient = USAGE_CLIENTS.includes("antigravity") ? "antigravity" : "codex";
  const params = new URLSearchParams(window.location.search);
  const [mono, setMono] = useState(params.get("rdMono") === "1");
  const [only, setOnly] = useState(CASES.includes(params.get("rdCase")) ? params.get("rdCase") : "all");
  const [preset, setPresetKey] = useState(CONFIG_PRESET_KEYS.includes(params.get("rdPreset")) ? params.get("rdPreset") : "fresh");
  const [config, setConfig] = useState(() => {
    const base = CONFIG_PRESETS[preset];
    return Object.fromEntries(Object.entries(SLOT_PARAMS).map(([slot, key]) => [slot, params.get(key) ?? base[slot]]));
  });
  const setPreset = (key) => {
    const url = new URL(window.location.href);
    for (const param of Object.values(SLOT_PARAMS)) url.searchParams.delete(param);
    url.searchParams.set("rdPreset", key);
    window.history.replaceState(null, "", url);
    setPresetKey(key);
    setConfig(CONFIG_PRESETS[key]);
  };
  const saveConfig = (next) => {
    const url = new URL(window.location.href);
    for (const [slot, key] of Object.entries(SLOT_PARAMS)) {
      if (next[slot] !== config[slot]) url.searchParams.set(key, next[slot]);
    }
    window.history.replaceState(null, "", url);
    setConfig(next);
  };
  const [xlSample, setXlSample] = useState(QUOTA_SAMPLE_KEYS.includes(params.get("rdQuota")) ? params.get("rdQuota") : "daily");
  const [compareKey, setCompareKey] = useState(COMPARE_SAMPLE_KEYS.includes(params.get("rdCompare")) ? params.get("rdCompare") : "full");
  const configSizes = preset === "xlMissingPrimary" || preset === "xlMissingSecondary" ? ["xl"] : ["small", "medium", "large", "xl"];
  const show = (id) => only === "all" || only === id;

  useEffect(() => {
    // 版式（含不足一像素的判断）在提交阶段就已算完；稍等一拍后给出就绪信号，检查工具以此为准。
    // 用定时器而不是 requestAnimationFrame：后台窗口里后者可能不触发。
    const timer = setTimeout(() => {
      document.documentElement.dataset.rd = "ready";
      if (params.get("rdAudit") === "1") {
        const out = document.getElementById("rd-audit-out");
        if (out) out.textContent = JSON.stringify(runReadabilityAudit(), null, 2);
      }
    }, 80);
    return () => { clearTimeout(timer); delete document.documentElement.dataset.rd; };
  });

  const sizeTag = (size) => copy.sizes[size];
  return (
    <main className={`board rd-board${mono ? " rd-mono" : ""}`} data-theme={theme}>
      <StageControls prefs={prefs} showState={false} showWidth={false} showQuota={false} />
      <div className="scan-stage-controls rd-stage">
        <label>{copy.rendering} <select data-rd-rendering value={mono ? "mono" : "full"} onChange={(event) => setMono(event.target.value === "mono")}>
          <option value="full">{copy.full}</option>
          <option value="mono">{copy.mono}</option>
        </select></label>
        <label>{copy.caseLabel} <select data-rd-case-select value={only} onChange={(event) => setOnly(event.target.value)}>
          <option value="all">{copy.all}</option>
          {CASES.map((id) => <option key={id} value={id}>{id}</option>)}
        </select></label>
      </div>
      <header className="board-head">
        <h1>{copy.title}</h1>
        <p>{copy.subtitle}</p>
      </header>

      {show("quota-daily") && (
        <section className="rd-case" data-rd-case="quota-daily">
          <h2>{dict.widgets.kinds.quota.name} · {lang === "zh" ? "日常识读" : "Everyday reading"}</h2>
          <div className="rd-grid">
            <QuotaPair id="quota-m-agy4" size="medium" sampleKey="daily" primary="antigravity" lang={lang} caption={`${sizeTag("medium")} · Antigravity 4`} />
            <QuotaPair id="quota-l-1v3" size="large" sampleKey="daily" primary="codex" secondary="claude" lang={lang} caption={`${sizeTag("large")} · Codex 1 + Claude 3`} />
            <QuotaPair id="quota-l-4v3" size="large" sampleKey="daily" primary="antigravity" secondary="claude" lang={lang} caption={`${sizeTag("large")} · Antigravity 4 + Claude 3`} />
            <QuotaPair id="quota-s-agy" size="small" sampleKey="daily" primary="antigravity" lang={lang} caption={`${sizeTag("small")} · Antigravity`} />
          </div>
        </section>
      )}

      {show("quota-counts") && (
        <section className="rd-case" data-rd-case="quota-counts">
          <h2>{dict.widgets.kinds.quota.name} · {lang === "zh" ? "已知窗口组合" : "Reported window shapes"}</h2>
          <div className="rd-grid">
            <QuotaPair id="quota-s-codex" size="small" sampleKey="healthy" primary="codex" lang={lang} caption={`${sizeTag("small")} · Codex 1`} />
            <QuotaPair id="quota-m-codex1" size="medium" sampleKey="healthy" primary="codex" lang={lang} caption={`${sizeTag("medium")} · Codex 1`} />
            <QuotaPair id="quota-m-codex2" size="medium" sampleKey="codexTwo" primary="codex" lang={lang} caption={`${sizeTag("medium")} · Codex 2`} />
            <QuotaPair id="quota-m-codex-reported" size="medium" sampleKey="codexReported" primary="codex" lang={lang}
              caption={`${sizeTag("medium")} · ${lang === "zh" ? "Codex 主周窗与命名限额" : "Codex weekly and named limit"}`} />
            <QuotaPair id="quota-m-claude2" size="medium" sampleKey="claudeTwo" primary="claude" lang={lang}
              caption={`${sizeTag("medium")} · ${lang === "zh" ? "Claude 共享窗口" : "Claude shared windows"}`} />
            <QuotaPair id="quota-m-claude3" size="medium" sampleKey="healthy" primary="claude" lang={lang}
              caption={`${sizeTag("medium")} · ${lang === "zh" ? "Claude 有 Fable 周窗" : "Claude with Fable weekly"}`} />
            <QuotaPair id="quota-m-agy-no-source" size="medium" sampleKey="agyNoSource" primary="antigravity" lang={lang}
              caption={`${sizeTag("medium")} · ${lang === "zh" ? "Antigravity 缺窗口来源" : "Antigravity without window source"}`} />
            <QuotaPair id="quota-l-solo1" size="large" sampleKey="healthy" primary="codex" secondary="none" lang={lang} caption={`${sizeTag("large")} · Codex 1`} />
            <QuotaPair id="quota-l-solo4" size="large" sampleKey="healthy" primary="antigravity" secondary="none" lang={lang} caption={`${sizeTag("large")} · Antigravity 4`} />
          </div>
        </section>
      )}

      {show("quota-states") && (
        <section className="rd-case" data-rd-case="quota-states">
          <h2>{dict.widgets.kinds.quota.name} · {lang === "zh" ? "状态与长文案" : "States and long copy"}</h2>
          <div className="rd-grid">
            <QuotaPair id="quota-l-mixed" size="large" sampleKey="mixed" primary="codex" secondary="claude" lang={lang} caption={`${sizeTag("large")} · Codex / Claude`} />
            <QuotaPair id="quota-l-route" size="large" sampleKey="mixed" primary="antigravity" secondary="codex" lang={lang} caption={`${sizeTag("large")} · Antigravity / Codex`} />
            <QuotaPair id="quota-m-route" size="medium" sampleKey="mixed" primary="antigravity" lang={lang} caption={`${sizeTag("medium")} · Antigravity`} />
            <QuotaPair id="quota-s-route" size="small" sampleKey="mixed" primary="antigravity" lang={lang} caption={`${sizeTag("small")} · Antigravity`} />
            <QuotaPair id="quota-m-partial" size="medium" sampleKey="mixed" primary="codex" lang={lang} caption={`${sizeTag("medium")} · Codex`} />
            <QuotaPair id="quota-s-partial" size="small" sampleKey="mixed" primary="codex" lang={lang} caption={`${sizeTag("small")} · Codex`} />
            <QuotaPair id="quota-l-assoc" size="large" sampleKey="assoc" primary="codex" secondary="claude" lang={lang} caption={`${sizeTag("large")} · ${copy.association}`} />
            {["large", "medium", "small"].map((size) => (
              <QuotaPair key={size} id={`quota-${size[0]}-worst`} size={size} sampleKey="worst" primary="antigravity" secondary="claude" lang={lang}
                caption={`${sizeTag(size)} · ${lang === "zh" ? "过期、读取失败、归属和关联未确认" : "Stale, partial, ownership and sign-in link unconfirmed"}`} />
            ))}
          </div>
        </section>
      )}

      {show("quota-identity") && (
        <section className="rd-case" data-rd-case="quota-identity">
          <h2>{lang === "zh" ? "额度归属与登录关联" : "Quota ownership and sign-in link"}</h2>
          <div className="rd-grid">
            {Object.entries({
              owner: copy.attribution,
              assoc: copy.association,
              both: `${copy.attribution} · ${copy.association}`,
            }).flatMap(([sampleKey, label]) => ["small", "medium", "large", "xl"].map((size) => (
              <QuotaPair key={`${sampleKey}-${size}`} id={`identity-${sampleKey}-${size}`} size={size} sampleKey={sampleKey} primary="codex" lang={lang}
                caption={`${sizeTag(size)} · Codex · ${label}`} />
            )))}
          </div>
        </section>
      )}

      {show("quota-tiny") && (
        <section className="rd-case" data-rd-case="quota-tiny">
          <h2>{lang === "zh" ? "零、很小的正值与未知" : "Zero, tiny positive values and unknown"}</h2>
          <div className="rd-grid">
            <QuotaPair id="quota-l-tiny" size="large" sampleKey="tiny" primary="claude" secondary="none" lang={lang} caption={`${sizeTag("large")} · 0 / 0.04 / 0.2 / —`} />
            <QuotaPair id="quota-m-tiny" size="medium" sampleKey="tiny" primary="claude" lang={lang} caption={`${sizeTag("medium")} · 0 / 0.04 / 0.2 / —`} />
            <QuotaPair id="quota-l-ladder" size="large" sampleKey="ladder" primary="claude" secondary="none" lang={lang} caption={`${sizeTag("large")} · 50 / 78 / 93 / 100`} />
          </div>
        </section>
      )}

      {show("quota-freshness") && (
        <section className="rd-case" data-rd-case="quota-freshness">
          <h2>{lang === "zh" ? "实际显示窗口的读数时间" : "Reading times of displayed windows"}</h2>
          <div className="rd-grid">
            {[
              ["readingTimes", lang === "zh" ? "Fable 5 分钟，其他窗口 2 小时" : "Fable 5 minutes, other windows 2 hours", ["small", "medium", "large", "xl"]],
              ["readingTimeFallback", lang === "zh" ? "Fable 缺时间，沿用端级 11 分钟" : "Fable uses client reading of 11 minutes", ["small"]],
              ["readingTimeUnknown", lang === "zh" ? "Fable 与端级均缺时间" : "No reading time for Fable or client", ["small", "medium", "large", "xl"]],
            ].flatMap(([sampleKey, label, sizes]) => sizes.map((size) => (
              <QuotaPair key={`${sampleKey}-${size}`} id={`freshness-${sampleKey}-${size}`} size={size} sampleKey={sampleKey} primary="claude"
                lang={lang} caption={`${sizeTag(size)} · ${label}`} />
            )))}
          </div>
        </section>
      )}

      {show("quota-xl") && (
        <section className="rd-case" data-rd-case="quota-xl">
          <h2>{dict.widgets.kinds.quota.name} · {sizeTag("xl")}</h2>
          <div className="scan-stage-controls rd-stage">
            <label>{lang === "zh" ? "样本" : "Sample"} <select data-rd-quota value={xlSample} onChange={(event) => setXlSample(event.target.value)}>
              {QUOTA_SAMPLE_KEYS.map((key) => <option key={key} value={key}>{key}</option>)}
            </select></label>
          </div>
          <div className="rd-grid">
            <QuotaPair id={`quota-xl-${xlSample}`} size="xl" sampleKey={xlSample} primary="codex" secondary="claude" lang={lang} />
            <QuotaPair id={`quota-l-for-xl-${xlSample}`} size="large" sampleKey={xlSample} primary="codex" secondary="claude" lang={lang}
              caption={`${sizeTag("large")} · ${lang === "zh" ? "同一份数据" : "same data"}`} />
          </div>
        </section>
      )}

      {show("quota-config") && (
        <section className="rd-case" data-rd-case="quota-config">
          <h2>{lang === "zh" ? "配置：只列真实客户端，旧取值不丢" : "Configuration: real clients only, old values kept"}</h2>
          <MockEditor lang={lang} config={config} saveConfig={saveConfig} preset={preset} setPreset={setPreset} />
          <div className="rd-grid" data-rd-config={JSON.stringify(config)}>
            {configSizes.map((size) => (
              <Pair key={size} id={`config-${size === "xl" ? size : size[0]}`} lang={lang} caption={sizeTag(size)}
                candidate={<QuotaCandidate size={size} lang={lang} payload={quotaSample("healthy")} {...config} />} />
            ))}
          </div>
        </section>
      )}

      {show("compare") && (
        <section className="rd-case" data-rd-case="compare">
          <h2>{copy.compare.title} · {sizeTag("xl")}</h2>
          <div className="scan-stage-controls rd-stage">
            <label>{lang === "zh" ? "样本" : "Sample"} <select data-rd-compare-select value={compareKey} onChange={(event) => setCompareKey(event.target.value)}>
              {COMPARE_SAMPLE_KEYS.map((key) => <option key={key} value={key}>{copy.compare.samples[key]}</option>)}
            </select></label>
          </div>
          <div className="rd-grid">
            <Pair id={`compare-${compareKey}`} lang={lang} candidate={<CompareCard sampleKey={compareKey} lang={lang} />} />
          </div>
        </section>
      )}

      {show("compare-vs-large") && (
        <section className="rd-case" data-rd-case="compare-vs-large">
          <h2>{lang === "zh" ? "客户端对比与大号卡片的 30 天用量" : "30-day usage in client comparison and large cards"}</h2>
          <div className="rd-grid">
            <Pair id="compare-full" lang={lang} candidate={<CompareCard sampleKey="full" lang={lang} />} />
            <UsagePairs lang={lang} usageClient="all" kinds={usageKinds("composition", "magnitude")} sizes={["large"]} prefix="compare-large" />
          </div>
        </section>
      )}

      {show("usage") && (
        <section className="rd-case" data-rd-case="usage">
          <h2>{lang === "zh" ? "用量类卡片 · 小、中、大" : "Usage cards · small, medium, large"}</h2>
          <div className="rd-grid"><UsagePairs lang={lang} usageClient="all" /></div>
        </section>
      )}

      {show("usage-partial") && (
        <section className="rd-case" data-rd-case="usage-partial">
          <h2>{lang === "zh" ? "用量类卡片 · 计价不完整与覆盖无分母" : "Usage cards · incomplete pricing and coverage without a denominator"}</h2>
          <div className="rd-grid">
            <UsagePairs lang={lang} usageClient={partialClient} prefix="partial" />
            <UsagePairs lang={lang} usageClient={partialClient} variant="coverageNone" kinds={usageKinds("trust")} sizes={["medium", "large"]} prefix="nodenominator" label={copy.compare.noDenominator} />
            <UsagePairs lang={lang} usageClient={partialClient} variant="noEstimate" kinds={usageKinds("trust")} sizes={["medium", "large"]} prefix="zerocoverage" label="0%" />
            <UsagePairs lang={lang} usageClient={partialClient} variant="rounded" kinds={usageKinds("trust")} prefix="roundedcoverage" label="0.04%" />
            <UsagePairs lang={lang} usageClient={partialClient} variant="subpixel" kinds={usageKinds("trust")} sizes={["medium"]} prefix="subpixelcoverage" label="0.2%" />
          </div>
        </section>
      )}

      {show("usage-edge") && (
        <section className="rd-case" data-rd-case="usage-edge">
          <h2>{lang === "zh" ? "无活动、缺数与小占比" : "No activity, missing estimates and tiny shares"}</h2>
          <div className="rd-grid">
            <UsagePairs lang={lang} usageClient="codex" variant="idle" kinds={usageKinds("magnitude", "composition", "rhythm")} sizes={["large"]} prefix="idle" label={copy.compare.noActivity} />
            <UsagePairs lang={lang} usageClient="codex" variant="oneDay" kinds={usageKinds("rhythm")} sizes={["small", "medium", "large"]} prefix="oneday" label={lang === "zh" ? "仅一天有活动" : "One active day"} />
            <UsagePairs lang={lang} usageClient="codex" variant="tokenTie" kinds={usageKinds("rhythm")} sizes={["large"]} prefix="tied" label={lang === "zh" ? "Token 峰值并列，金额不同" : "Tied token peaks, different costs"} />
            <UsagePairs lang={lang} usageClient="codex" variant="costTie" kinds={usageKinds("rhythm")} sizes={["large"]} prefix="tied-cost" label={lang === "zh" ? "金额并列，Token 峰值唯一" : "Tied costs, one token peak"} />
            <UsagePairs lang={lang} usageClient="codex" variant="tinyModel" kinds={usageKinds("composition")} sizes={["medium", "large"]} prefix="tiny-model" label="0.04% / 0.2%" />
            <UsagePairs lang={lang} usageClient="codex" variant="microLeader" kinds={usageKinds("composition")} sizes={["small"]} prefix="micro-leader"
              label={lang === "zh" ? "只发布一项模型明细" : "One published model row"} />
            <UsagePairs lang={lang} usageClient="codex" variant="unestimatedTrend" kinds={usageKinds("magnitude")} prefix="noestimate" label={copy.compare.noEstimate} />
          </div>
        </section>
      )}

      {show("usage-unavailable") && (
        <section className="rd-case" data-rd-case="usage-unavailable">
          <h2>{lang === "zh" ? "用量类卡片 · 数据不可用" : "Usage cards · data unavailable"}</h2>
          <div className="rd-grid">
            {USAGE_KINDS.flatMap(({ key, Icon }) => ["small", "medium", "large"].map((size) => (
              <Pair key={`${key}-${size}`} id={`unavailable-${key}-${size}`} lang={lang} caption={`${dict.widgets.kinds[key].name} · ${sizeTag(size)}`}
                candidate={(
                  <WidgetReadabilityContext.Provider value={CANDIDATE_USAGE}>
                    <Frame kind={key} Icon={Icon} size={size} lang={lang} {...usageHeader(key, size, dict, "all")}>
                      <p className="rd-q-none"><b>{dict.widgets.scopeUnavailable}</b></p>
                    </Frame>
                  </WidgetReadabilityContext.Provider>
                )} />
            )))}
          </div>
        </section>
      )}

      <pre id="rd-audit-out" className="rd-audit" aria-label="readability audit" />
    </main>
  );
}

export const READABILITY_CASES = CASES;
export { METRICS };
