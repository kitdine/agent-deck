import { createContext, useContext, useLayoutEffect, useRef, useState } from "react";
import { AUX_WIDGET_STATES, auxiliaryWidgetProjection } from "./auxiliaryWidget.js";
import { ChartBar, ChartPieSlice, ClockCounterClockwise, Gauge, ShieldCheck, WarningCircle } from "@phosphor-icons/react";
import { CLIENTS, quota, quotaMeta, rhythm, specimenQuota, vendorLabel, widgetScope } from "./data.js";
import { catalogs, formatCost, formatDate, formatHourRangeShort, formatShare, formatTokens, spokenMaskedEmail } from "./i18n.js";
import { LARGE_BASIS_ROWS, MIN_BASIS_ROWS, WIDGET_PRICING, pricingBasisLines, pricingBasisVisible, widgetCoverageLabel } from "./widgetPricing.js";
import { layoutStyle, lendQuotaBlockHeight, solveQuotaBlocks, solveQuotaLayout } from "./quotaLayout.js";
import { identityIsCurrent, identityPillPlan, quotaAssociationConfirmed, quotaSidePlan } from "./quotaPlan.js";
import { quotaPercent } from "./quotaPercent.js";
import { StageControls, useStagePrefs } from "./Stage.jsx";
import { ModelLabel, modelKey } from "./ModelLabel.jsx";
import { ReadPercent, ReadTrack } from "./ReadabilityTrack.jsx";
import { magnitudeTrend, rhythmCalendar } from "./readability.js";
import { coveragePercent, drawsTrend, hiddenProviders, reconciliationSpoken, sessionRow, tierReading, usageFooter, widgetCost } from "./widgetUsageCopy.js";
import { agyCopy, agyQuotaPayload, agyReadingClients, agyWidgetClients, agyWidgetWindows, QUOTA_CLIENT_ORDER, QUOTA_SECONDARY_CLIENTS } from "./antigravity.js";

// 尺寸按真机比例：small 正方，medium 与 small 同高、约两倍宽，large 与 medium 同宽、约 2.2 倍高。
// large 不再是横跨整行的宽条——那个比例真机上不存在，会让人高估它能放下的内容。
// 桶数是 ux/widget.md:133-135 的规格，不是随手取的：small 7、medium 20、large 90。
// 故意不导出：contract.js 另抄一份文档的数字去断言，两边各自独立写下同一个规格，
// 改错了才会对不上。共用一个常量的话，改常量会同时挪动渲染和期望，断言就永远为真。
const SMALL_BUCKETS = 7;
const MEDIUM_BUCKETS = 20;
const LARGE_BUCKETS = 90;

const KINDS = [
  { key: "magnitude", Icon: ChartBar },
  { key: "composition", Icon: ChartPieSlice },
  { key: "trust", Icon: ShieldCheck },
  { key: "rhythm", Icon: ClockCounterClockwise },
  { key: "quota", Icon: Gauge },
];

function widgetPricingScenario() {
  return typeof window === "undefined" ? null : WIDGET_PRICING[new URLSearchParams(window.location.search).get("widgetPricing")] ?? null;
}

// 完整时用信息底色（依据是说明，不是警告）；不完整时沿用现有警告底色。
const NOTE_TONE = { info: { background: "color-mix(in srgb, var(--info) 13%, transparent)" }, warn: undefined };

// 高度回退（ux/widget.md 与 widgetPricing.js 规则 9）：折行后放不下时用同一预算函数减一行重排，直到放得下或到 MIN_BASIS_ROWS。
// 换语言时由调用处的 key 重新挂载，从 LARGE_BASIS_ROWS 重新开始。
function PricingBasisNote({ pricing, dict }) {
  const ref = useRef(null);
  const [rows, setRows] = useState(LARGE_BASIS_ROWS);
  useLayoutEffect(() => {
    const body = ref.current?.closest(".widget-body");
    if (body && rows > MIN_BASIS_ROWS && body.scrollHeight > body.clientHeight + 1) setRows(rows - 1);
  });
  const basis = pricingBasisLines(pricing, dict, rows);
  return (
    <div ref={ref} className="w-note" data-widget-pricing-basis={basis.tone} data-basis-rows={rows} style={NOTE_TONE[basis.tone]}>
      <span style={basis.tone === "info" ? { color: "var(--info)" } : undefined}>{basis.title}</span>
      {basis.lines.map((line) => <strong key={line.key} data-basis-line={line.kind} data-basis-key={line.key} aria-label={line.full} style={line.text === line.full ? undefined : { paddingLeft: 10 }}>{line.text}</strong>)}
      {basis.more && <small>{basis.more}</small>}
      {basis.note && <small>{basis.note}</small>}
    </div>
  );
}

const WidgetRefreshContext = createContext("fresh");
// 对照页用同一个用量标本绘制两侧；此上下文只选择候选画法。
export const WidgetReadabilityContext = createContext(null);
const AuxiliaryWidgetContext = createContext(null);
// 用量卡的快照状态（opencode-support）：更新时间、缺失、来源观测时间、对账计数、会话行。
// 只有候选画法读它。
export const WidgetUsageStateContext = createContext(null);
const FRESH_USAGE = {};

function ScopedSessionCount({period,lang}) {
  const mode=useContext(AuxiliaryWidgetContext);
  if(!mode)return null;
  const zh=lang==='zh';const p=auxiliaryWidgetProjection(period,mode.scope,mode.state);
  const label={work:zh?'工作':'Work',auxiliary:zh?'辅助':'Aux',all:zh?'全部':'All'}[p.scope];
  const copy=!p.available?(zh?'会话范围不可用':'Session scope unavailable'):`${label} ${p.count} ${zh?'会话':p.count===1?'session':'sessions'} · ${zh?'未知':'Unknown'} ${p.unknown===null?'—':p.unknown}`;
  return <span role="group" data-aw-count data-aw-scope={p.scope??'unavailable'} data-aw-period={period} aria-label={!p.available?copy:`${copy.replace('Aux ','Auxiliary ')} · ${period==='today'?(zh?'今天':'Today'):(zh?'近30天':'30 days')}`} style={{display:'block',fontSize:'9px',lineHeight:'12px',whiteSpace:'normal'}}><span aria-hidden="true">{copy}</span></span>;
}

export function refreshPresentation(scenario, dict) {
  switch (scenario) {
    case "aging": return { footer: dict.widgets.refresh.aging };
    case "old":
    case "hostAbsent": return { footer: dict.widgets.refresh.old };
    case "unchanged": return { footer: dict.widgets.refresh.unchanged };
    case "missing": return { failure: dict.widgets.refresh.missing };
    case "containerUnavailable": return { failure: dict.widgets.refresh.containerUnavailable };
    case "readFailed": return { failure: dict.widgets.refresh.readFailed };
    case "unsupported": return { failure: dict.widgets.refresh.unsupported };
    default: return { footer: dict.widgets.updatedNow };
  }
}

export function WidgetLoadFailure({ copy }) {
  return (
    <div className="widget-load-failure">
      <WarningCircle size={18} weight="fill" />
      <strong>{copy.title}</strong>
    </div>
  );
}

const READABILITY_USAGE_COPY = {
  zh: { shortTitles: { magnitude: "量级", composition: "构成", trust: "可信度", rhythm: "节律" }, noActivity: "无活动", noEstimate: "无估价", peak: "峰值", tied: (count) => `并列 ${count} 天`, tokenTrend: "Token 走势", costTrend: "费用走势", tinyShare: "微量" },
  en: { shortTitles: { magnitude: "Usage", composition: "Mix", trust: "Trust", rhythm: "Rhythm" }, noActivity: "No activity", noEstimate: "No estimate", peak: "Peak", tied: (count) => `${count} tied`, tokenTrend: "Token trend", costTrend: "Cost trend", tinyShare: "Tiny share" },
};

// 观测时间：大号四种卡和中号构成各占一行，其余只进辅助功能说明。
const drawsObservation = (kind, size) => size === "large" || (size === "medium" && kind === "composition");

// 小、中号的量级和构成不画对账计数，只读出来：紧接在读数或读不到的原因后面，与原生同一位置。
// 用隐藏文字而不是给读数另起名称，读数本身照常逐段读出。
export function SpokenCounts({ kind, size, lang }) {
  const candidate = useContext(WidgetReadabilityContext)?.exactFill;
  const usageState = useContext(WidgetUsageStateContext) ?? FRESH_USAGE;
  const spoken = candidate && size !== "large" && (kind === "magnitude" || kind === "composition")
    ? reconciliationSpoken(usageState.reconciliation, lang) : null;
  return spoken && <span className="visually-hidden" data-rd-spoken-counts>{spoken}</span>;
}

export function Frame({ kind, size, lang, scopeText, scopeClient, children, Icon, footText, pricing, headerLegend }) {
  const dict = catalogs[lang];
  const scenario = useContext(WidgetRefreshContext);
  const candidate = useContext(WidgetReadabilityContext)?.exactFill;
  const usageState = useContext(WidgetUsageStateContext) ?? FRESH_USAGE;
  const shortHeader = candidate && size === "small" && !!scopeClient;
  const title = dict.widgets.kinds[kind].title;
  const presentation = refreshPresentation(scenario, dict);
  const footer = presentation.failure?.footer ?? footText ?? presentation.footer;
  const shortPeriod = scopeText === dict.periods["30d"] ? (lang === "zh" ? "30 天" : "30d") : scopeText;
  const usageFoot = candidate && kind !== "quota" && scenario === "fresh" && !footText ? usageFooter(usageState, {
    lang, size, period: shortHeader ? shortPeriod : null, pricing, drawsObservation: drawsObservation(kind, size),
  }) : null;
  const accessibilityStatus = presentation.failure?.title ?? usageFoot?.spoken ?? footer;
  return (
    <article className={`widget widget-${size}`} aria-label={[title, dict.widgets.sizes[size], scopeClient, scopeText, accessibilityStatus].filter(Boolean).join(" · ")}>
      <header className={scopeClient ? `w-header-scoped${shortHeader ? " rd-small-scope" : ""}` : undefined}>
        <span data-rd-kind-title={shortHeader ? kind : undefined}>
          <Icon size={12} weight="fill" />
          {shortHeader ? READABILITY_USAGE_COPY[lang].shortTitles[kind] : title}
        </span>
        {headerLegend}
        {!shortHeader && <small>{scopeText}</small>}
        {scopeClient && <small className="w-scope-client">{scopeClient}</small>}
      </header>
      <div className="widget-body">{presentation.failure ? <WidgetLoadFailure copy={presentation.failure} /> : children}</div>
      {usageFoot ? <>
        <footer className="rd-usage-foot" aria-label={usageFoot.spoken}>
          <span className={usageFoot.old ? "rd-foot-old" : undefined} data-rd-foot-update>{usageFoot.update}</span>
          {usageFoot.qualifier && <span data-rd-foot-qualifier>{usageFoot.qualifier}</span>}
        </footer>
        {usageFoot.observation && <small className="rd-foot-note" data-rd-observation>{usageFoot.observation}</small>}
        {usageFoot.counts && <small className="rd-foot-note" data-rd-reconciliation>{usageFoot.counts}</small>}
      </> : footer && <footer>{shortHeader ? `${shortPeriod} · ${footer}` : footer}</footer>}
    </article>
  );
}

function MiniBars({ values, tone = "info", style, unit, label }) {
  const max = Math.max(...values, 0.0001);
  const exact = useContext(WidgetReadabilityContext)?.exactFill;
  // 候选：零值不画柱，正值按比例且至少 1px（走势柱不是占比条，1px 即它的可见提示）。
  const height = (value) => {
    const share = value / max * 100;
    if (exact) return value <= 0 ? "0" : `max(1px, ${share}%)`;
    return unit === "tokens" ? `max(3px, ${share}%)` : `${Math.max(3, share)}%`;
  };
  return (
    <div className="mini-bars" style={style} data-rd-trend={label ? unit : undefined}
      role={label ? "img" : undefined} aria-label={label}>
      {values.map((value, index) => (
        <i key={index} className={`tone-${tone}`} data-zero={exact && value <= 0 ? "" : undefined} style={{ height: height(value) }} />
      ))}
    </div>
  );
}

// 90 天在 286px 宽里画成柱子每根只有 3px，会糊成栅栏，所以 large 用面积曲线
function AreaChart({ values, height = 62, unit, label }) {
  const max = Math.max(...values, 0.0001);
  const step = 100 / Math.max(1, values.length - 1);
  const points = values.map((value, index) => [index * step, 100 - (value / max) * 100]);
  const line = points.map(([x, y], index) => `${index === 0 ? "M" : "L"}${x.toFixed(2)},${y.toFixed(2)}`).join(" ");
  // 只有一个值时与原生相同，什么也画不出。
  const area = `${line} L${values.length > 1 ? 100 : 0},100 L0,100 Z`;
  return (
    <svg className="area" viewBox="0 0 100 100" preserveAspectRatio="none" style={{ height }}
      data-rd-trend={label ? unit : undefined} role={label ? "img" : undefined} aria-label={label} aria-hidden={label ? undefined : "true"}>
      <path className="area-fill" d={area} />
      <path className="area-line" d={line} vectorEffect="non-scaling-stroke" />
    </svg>
  );
}

function UsageTrend({ buckets, lang, large, minHeight, named }) {
  const candidate = useContext(WidgetReadabilityContext)?.exactFill;
  if (!buckets.length) return null;
  const copy = READABILITY_USAGE_COPY[lang];
  const { unit, values, peak, max } = magnitudeTrend(buckets);
  const usesTokens = unit === "tokens";
  const range = `${formatDate(buckets[0].date, lang)} – ${formatDate(buckets.at(-1).date, lang)}`;
  const high = peak ? `${copy.peak} ${formatDate(peak.date, lang)}, ${usesTokens ? formatTokens(max) : usageCost(max, lang, candidate)}` : candidate ? widgetCost(0) : copy.noActivity;
  const label = named ? `${usesTokens ? copy.tokenTrend : copy.costTrend} · ${range} · ${high}` : undefined;
  return large ? <AreaChart values={values} height={58} unit={unit} label={label} />
    : <MiniBars values={values} unit={unit} label={label} style={minHeight ? { minHeight, marginTop: 4 } : undefined} />;
}

function TrendAxis({ buckets, lang, note }) {
  if (!buckets.length) return null;
  return (
    <div className="w-axis">
      <span>{formatDate(buckets[0].date, lang)}</span>
      {note && <span>{note}</span>}
      <span>{formatDate(buckets.at(-1).date, lang)}</span>
    </div>
  );
}

function WRow({ label, value, share, tone, lang, dot, children }) {
  const exact = useContext(WidgetReadabilityContext)?.exactFill;
  if (exact) return (
    <div className="w-row">
      <div>
        <span>
          {dot && <i className={`dot tone-${tone}`} />}
          {label}
        </span>
        <b>{value}</b>
        <ReadPercent value={share} format={quotaPercent} lang={lang} />
      </div>
      <ReadTrack value={share} tone={tone} />
      {children}
    </div>
  );
  return (
    <div className="w-row">
      <div>
        <span>
          {dot && <i className={`dot tone-${tone}`} />}
          {label}
        </span>
        <b>{value}</b>
        <strong>{formatShare(share, lang)}</strong>
      </div>
      <div className="w-track">
        <i className={`tone-${tone}`} style={{ width: `${Math.max(share, 1.5)}%` }} />
      </div>
    </div>
  );
}

function WStats({ items }) {
  return (
    <div className="w-stats" style={{ "--columns": items.length }}>
      {items.map((item) => (
        <div key={item.label}>
          {/* qualifier 归到标签那一行：large 已经顶到 330 pt，chip 再加一行就溢出；
              而值那一行放不下完整日期——"$11.89" 36 pt 加 "8月17日" 34 pt 超出 72 pt
              的内容宽度会被 ellipsis 吃掉。标签行只用 61 pt，日期能保持完整格式。 */}
          <span>
            {item.label}
            {item.sub && <em>· {item.sub}</em>}
          </span>
          <strong>{item.value}</strong>
        </div>
      ))}
    </div>
  );
}

function Heat({ lang, data, compact = false }) {
  const dict = catalogs[lang];
  return (
    <div className={`w-heat${compact ? " compact" : ""}`}>
      {[1, 2, 3, 4, 5, 6, 0].map((weekday) => (
        <div key={weekday}>
          <span>{dict.rhythm.weekdaysShort[weekday]}</span>
          <div>
            {data.cells
              .filter((cell) => cell.weekday === weekday)
              .map((cell) => (
                <i key={cell.hour} className={`level-${cell.intensity}`} />
              ))}
          </div>
        </div>
      ))}
    </div>
  );
}

function WLegend({ lang }) {
  const dict = catalogs[lang];
  return (
    <div className="w-legend">
      <span>{dict.rhythm.low}</span>
      <div>
        {[0, 1, 2, 3, 4, 5].map((value) => (
          <i key={value} className={`level-${value}`} />
        ))}
      </div>
      <span>{dict.rhythm.high}</span>
    </div>
  );
}

// 页头行里的图例。页头放不下时只留色块，低与高两个字省去。
function HeaderLegend({ lang }) {
  const ref = useRef(null);
  const [bare, setBare] = useState(false);
  useLayoutEffect(() => {
    const header = ref.current.closest("header");
    if (!bare && header.scrollWidth > header.clientWidth) setBare(true);
  });
  return <div ref={ref} className={bare ? "rd-legend-bare" : undefined} aria-hidden="true"><WLegend lang={lang} /></div>;
}

/* ------------------------------------------------------------------ 四个族 */

// selected 是组件配置里选的时段。没有给出时，大号画 30 天，其他画今天。
export function usageHeader(kind, size, dict, client, selected) {
  const periodFamily = kind === "magnitude" || kind === "composition";
  const fixed = kind === "rhythm" ? "30d" : !periodFamily || size === "medium" ? "today" : selected ?? (size === "large" ? "30d" : "today");
  const period = fixed === "today" ? dict.widgets.periodToday : dict.periods[fixed];
  const label = client === "all" ? dict.widgets.allClients : dict.clients[client];
  if (periodFamily && size !== "small") return { scopeText: `${label} · ${period}` };
  return { scopeText: period, scopeClient: client === "all" ? undefined : label };
}

// 没有 Token 时的一句话。候选画法把有调用与没有活动分开写。
const idleText = (view, lang, candidate) => (candidate && view.totals.events > 0
  ? catalogs[lang].widgets.usageState.callsWithoutTokens : READABILITY_USAGE_COPY[lang].noActivity);

// 候选画法用小组件自己的金额写法，现行画法沿用共用的写法。
const usageCost = (cost, lang, candidate, options) => (candidate ? widgetCost(cost, options) : formatCost(cost, lang, options));

function scopedAmount(cost, view, lang, options, candidate = false) {
  if (view.hasCostEstimate === false) return "—";
  const partial = (candidate || view.client === "antigravity") && !view.pricingComplete && cost > 0;
  return `${partial ? "≈" : ""}${usageCost(cost, lang, candidate, options)}`;
}

// 小号会话行：按顺序取第一个放得下的写法，完整说法由辅助功能读出。
function SessionLine({ row }) {
  const ref = useRef(null);
  const [index, setIndex] = useState(0);
  useLayoutEffect(() => {
    const node = ref.current;
    if (index < row.texts.length - 1 && node.scrollWidth > node.clientWidth) setIndex(index + 1);
  });
  return <small className={`w-support rd-session-row${row.old ? " rd-foot-old" : ""}`} ref={ref} aria-label={row.spoken}>{row.texts[index]}</small>;
}

// 两档金额：一行放得下就用一行，放不下各占一行。
function TierLines({ items }) {
  const ref = useRef(null);
  const [split, setSplit] = useState(false);
  useLayoutEffect(() => {
    const node = ref.current;
    if (!split && node.scrollWidth > node.clientWidth) setSplit(true);
  });
  return (
    <small className={`w-support rd-tiers${split ? " is-split" : ""}`} ref={ref} aria-label={items.map((item) => item.spoken).join(" · ")}>
      {split ? items.map((item) => <span key={item.key}>{item.text}</span>) : <span>{items.map((item) => item.text).join(" · ")}</span>}
    </small>
  );
}

function WidgetShare({ value, lang, as: Tag = "strong", ...props }) {
  const candidate = useContext(WidgetReadabilityContext)?.exactFill;
  if (candidate) return <ReadPercent value={value} format={quotaPercent} lang={lang} as={Tag} {...props} />;
  return <Tag {...props}>{value == null ? "—" : formatShare(value, lang)}</Tag>;
}

export function Magnitude({ size, lang, usageClient = "all", specimen }) {
  const auxiliary=useContext(AuxiliaryWidgetContext);
  const candidate = useContext(WidgetReadabilityContext)?.exactFill;
  const dict = catalogs[lang];
  const copy = READABILITY_USAGE_COPY[lang];
  const today = specimen?.views.today ?? widgetScope(usageClient, "today");
  const week = specimen?.views["7d"] ?? widgetScope(usageClient, "7d");
  const month = specimen?.views["30d"] ?? widgetScope(usageClient, "30d");
  const incomplete = !(size === "large" ? month : today).pricingComplete;
  const usageState = useContext(WidgetUsageStateContext) ?? FRESH_USAGE;
  const sessions = candidate && usageState.sessions ? sessionRow(usageState.sessions, lang, size) : null;
  const allUsage = dict.widgets.usageState.allUsage;
  const header = usageHeader("magnitude", size, dict, usageClient, specimen?.period);
  const idle = (view) => !!specimen && view.hasCostEstimate !== false && !view.totals.tokens;
  const condition = (view) => view.hasCostEstimate === false ? copy.noEstimate : idle(view) ? idleText(view, lang, candidate) : null;
  const canChart = (buckets, view) => (candidate || idle(view) ? drawsTrend(buckets) : buckets.length > 1);

  if (size === "small" && candidate) {
    const buckets = month.daily.slice(-SMALL_BUCKETS);
    const status = condition(today);
    return (
      <Frame kind="magnitude" size={size} lang={lang} {...header} Icon={ChartBar} pricing={status ?? (incomplete ? dict.widgets.usageState.costIncomplete : null)}>
        {/* 「无估价」与主读数同一行：页脚只有一行，正文也没有多余的一行。 */}
        <div className="rd-headline-row">
          <strong className="w-headline accent">
            {/* 满 100 时不带小数，与中号三个时段同一写法：28 号字放不下 ≈$123.45。 */}
            {today.hasCostEstimate === false ? "—" : `${incomplete ? "≈" : ""}${widgetCost(today.totals.cost, { compact: true })}`}
          </strong>
          {status === copy.noEstimate && <small>{status}</small>}
        </div>
        <small className="w-support">
          {idle(today) ? status : <>{formatTokens(today.totals.tokens)} · {auxiliary || sessions ? allUsage : `${today.totals.sessions} ${(today.totals.sessions === 1 ? dict.heroOne : dict.hero).sessions}`}</>}
          {auxiliary && <ScopedSessionCount period="today" lang={lang} />}
        </small>
        <SpokenCounts kind="magnitude" size={size} lang={lang} />
        {sessions && <SessionLine key={lang} row={sessions} />}
        {canChart(buckets, today) && <UsageTrend buckets={buckets} lang={lang} named={!!specimen} />}
      </Frame>
    );
  }

  if (size === "small") {
    const buckets = month.daily.slice(-SMALL_BUCKETS);
    return (
      <Frame kind="magnitude" size={size} lang={lang} {...header} Icon={ChartBar}>
        <strong className="w-headline accent">
          {today.hasCostEstimate === false ? "—" : `${incomplete ? "≈" : ""}${formatCost(today.totals.cost, lang)}`}
        </strong>
        <small className="w-support">
          {formatTokens(today.totals.tokens)} · {auxiliary?(lang==='zh'?'全部消耗':'All usage'):`${today.totals.sessions} ${(today.totals.sessions === 1 ? dict.heroOne : dict.hero).sessions}`}
          {auxiliary&&<ScopedSessionCount period="today" lang={lang} />}
        </small>
        {condition(today) && <small className="w-support rd-usage-condition">{condition(today)}</small>}
        {canChart(buckets, today) && <UsageTrend buckets={buckets} lang={lang} minHeight={auxiliary ? 14 : condition(today) ? 16 : undefined} named={!!specimen} />}
      </Frame>
    );
  }

  if (size === "medium") {
    // 20 根柱子是 medium 的规格，不是 30；轴的起点必须跟着这 20 天走，
    // 否则轴说的是 30 天前而柱子画的是 20 天。
    const mediumBuckets = month.daily.slice(-MEDIUM_BUCKETS);
    // 候选：限定语写在日期刻度行中间，与下面的柱图一样说的是 30 天。不画柱图时写在三列下面。
    const status = condition(month) ?? (candidate && !month.missing && !month.pricingComplete ? dict.widgets.usageState.costIncomplete : null);
    return (
      <Frame kind="magnitude" size={size} lang={lang} {...header} Icon={ChartBar} pricing={status}>
        <div className="w-periods">
          {[
            [dict.periods.today, today],
            [dict.periods["7d"], week],
            [dict.periods["30d"], month],
          ].map(([label, value]) => (
            <div key={label}>
              <span>{label}</span>
              <strong>{value.missing ? "—" : scopedAmount(value.totals.cost, value, lang, { compact: true }, candidate)}</strong>
              {/* 成本单独一个数没法自检，token 紧跟在下面——每个尺寸都一样 */}
              <small>{value.missing ? "—" : formatTokens(value.totals.tokens)}</small>
              {label === dict.periods["30d"] && <SpokenCounts kind="magnitude" size={size} lang={lang} />}
            </div>
          ))}
        </div>
        {canChart(mediumBuckets, month) ? (
          <>
            <UsageTrend buckets={mediumBuckets} lang={lang} named={!!specimen} />
            <TrendAxis buckets={mediumBuckets} lang={lang} note={status} />
          </>
        ) : status && <small className="w-support rd-usage-condition">{status}</small>}
      </Frame>
    );
  }

  const largeBuckets = month.daily.slice(-LARGE_BUCKETS);
  // 没有 Token 的时段也有「第一天」和 0% 的读数，都不写。
  const empty = idle(month) || (candidate && !month.totals.tokens);
  return (
    <Frame kind="magnitude" size={size} lang={lang} {...header} Icon={ChartBar} pricing={condition(month) ?? (incomplete ? dict.widgets.usageState.costIncomplete : null)}>
      <div className="w-hero">
        <strong className="accent">
          {month.hasCostEstimate === false ? "—" : `${incomplete ? "≈" : ""}${usageCost(month.totals.cost, lang, candidate)}`}
        </strong>
        {(condition(month) || incomplete) && <em className="w-flag">{condition(month) ?? dict.status.costIncomplete(month.pricing.unpricedEvents)}</em>}
      </div>
      <small className="w-support">
        {formatTokens(month.totals.tokens)} · {auxiliary||sessions?allUsage:`${month.totals.sessions} ${(month.totals.sessions === 1 ? dict.heroOne : dict.hero).sessions}`}
        {auxiliary&&<ScopedSessionCount period="30d" lang={lang} />}
      </small>
      {sessions && <SessionLine key={lang} row={sessions} />}
      <div className="w-periods tight">
        {[
          [dict.periods.today, today],
          [dict.periods["7d"], week],
        ].map(([label, value]) => (
          <div key={label}>
            <span>{label}</span>
            <strong>{value.missing ? "—" : scopedAmount(value.totals.cost, value, lang, { compact: true }, candidate)}</strong>
          </div>
        ))}
      </div>
      {canChart(largeBuckets, month) && <>
        <UsageTrend buckets={largeBuckets} lang={lang} large named={!!specimen} />
        <TrendAxis buckets={largeBuckets} lang={lang} />
      </>}
      <WStats
        items={[
          { label: dict.usage.avgPerDay, value: scopedAmount(month.averagePerDay, month, lang, undefined, candidate) },
          {
            label: dict.usage.peak,
            value: scopedAmount(month.peak.totals.cost, month, lang, undefined, candidate),
            sub: empty ? null : formatDate(month.peak.date, lang),
          },
          { label: dict.usage.cacheHit, value: candidate
            ? <ReadPercent value={empty ? null : month.cacheHitShare} format={quotaPercent} lang={lang} as="span" />
            : month.cacheHitShare == null ? "—" : formatShare(month.cacheHitShare, lang) },
        ]}
      />
    </Frame>
  );
}

function TokenMix({ items, lang, candidate }) {
  const stack = useRef(null);
  const [tiny, setTiny] = useState([]);
  const dict = catalogs[lang];
  useLayoutEffect(() => {
    if (!candidate || !stack.current) return;
    const face = stack.current;
    const measure = () => {
      const next = items.filter((item, index) => item.share > 0 && face.children[index].getBoundingClientRect().width < 1).map((item) => item.key);
      setTiny((current) => current.join() === next.join() ? current : next);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(face);
    return () => observer.disconnect();
  }, [candidate, items]);
  return (
    <>
      <div className="w-stack" ref={stack}>
        {items.map((item) => (
          <i key={item.key} data-rd-segment={item.key} className={`tone-${item.tone}`} style={{ width: `${item.share}%` }} />
        ))}
      </div>
      <div className="w-mix">
        {items.map((item) => (
          <div key={item.key} data-token-component={item.key}>
            <span>
              <i className={`dot tone-${item.tone}`} />
              {dict.breakdown[item.key]}
              {candidate && tiny.includes(item.key) && <em className="rd-mix-tiny" data-rd-mix-tiny>{READABILITY_USAGE_COPY[lang].tinyShare}</em>}
            </span>
            <b>{formatTokens(item.value)}</b>
            <WidgetShare value={item.share} lang={lang} as="small" />
          </div>
        ))}
      </div>
    </>
  );
}

// 小号构成的标签行。标签与客户端名不截断，只有提供方名称可以在尾部截断，全名进标题属性。
// 英文带一个限定语时标签缩成 Top；客户端与提供方同时出现时两者占满一行，分隔点收紧，标签只进辅助功能说明。
function TopModelLabel({ client, provider, dict }) {
  const both = client && provider;
  const lead = both ? [client] : [client || provider ? dict.widgets.usageState.topShort : dict.widgets.topModel, client];
  const spoken = [dict.widgets.topModel, client, provider].filter(Boolean).join(" · ");
  return (
    <span className="w-eyebrow rd-top-model" title={spoken}>
      <span>{lead.filter(Boolean).join(" · ")}</span>
      {provider && <span className="rd-provider">{both ? `·${provider}` : ` · ${provider}`}</span>}
    </span>
  );
}

export function Composition({ size, lang, usageClient = "all", specimen }) {
  const useReadability = useContext(WidgetReadabilityContext)?.exactFill;
  const usageState = useContext(WidgetUsageStateContext) ?? FRESH_USAGE;
  const dict = catalogs[lang];
  const period = size === "large" ? "30d" : "today";
  const view = specimen?.views[period] ?? widgetScope(usageClient, period);
  const top = view.models[0];
  const header = usageHeader("composition", size, dict, usageClient, specimen?.period);
  const topClient = top?.client?.trim();
  const smallClient = view.client === "all" && topClient && topClient !== "all" ? dict.clients[topClient] ?? topClient : null;
  if (!top && specimen) return (
    <Frame kind="composition" size={size} lang={lang} {...header} Icon={ChartPieSlice}>
      <p className="rd-q-none"><b>{idleText(view, lang, useReadability)}</b><SpokenCounts kind="composition" size={size} lang={lang} /></p>
    </Frame>
  );

  if (size === "small") {
    const provider = top.client === "opencode" ? top.provider : null;
    return (
      <Frame kind="composition" size={size} lang={lang} {...header} Icon={ChartPieSlice}>
        {/* 候选：客户端挪到标签行，模型名独占一行，少截断。 */}
        {useReadability ? <TopModelLabel client={smallClient} provider={provider} dict={dict} />
          : <span className="w-eyebrow">{dict.widgets.topModel}</span>}
        <strong className="w-model">
          {useReadability ? <span className="model-name" title={top.model}>{top.model}</span> :
            <ModelLabel model={top} scopeClient={view.client} lang={lang} />}
        </strong>
        <WidgetShare value={top.share} lang={lang} className="w-headline model-b" />
        {useReadability ? <ReadTrack value={top.share} tone="model-b" /> : <div className="w-track">
          <i className="tone-model-b" style={{ width: `${top.share}%` }} />
        </div>}
        <small className="w-support">{dict.widgets.ofTokens(formatTokens(top.tokens), formatTokens(view.totals.tokens))}</small>
        <SpokenCounts kind="composition" size={size} lang={lang} />
      </Frame>
    );
  }

  if (size === "medium") {
    return (
      <Frame kind="composition" size={size} lang={lang} {...header} Icon={ChartPieSlice}>
        {/* 四行加观测行时行距与轨道间距收到 0，行高仍是 14。 */}
        <div className={`w-list${useReadability && usageState.observedMinutes != null && view.models.length > 3 ? " rd-tight" : ""}`}>
          {view.models.slice(0, 4).map((model, index, shown) => (
            <WRow key={modelKey(model)} dot label={<ModelLabel model={model} scopeClient={view.client} lang={lang} fullName={useReadability} />} value={formatTokens(model.tokens)} share={model.share} tone={model.tone} lang={lang}>
              {index === shown.length - 1 && <SpokenCounts kind="composition" size={size} lang={lang} />}
            </WRow>
          ))}
        </div>
      </Frame>
    );
  }

  return (
    <Frame kind="composition" size={size} lang={lang} {...header} Icon={ChartPieSlice}>
      <span className="w-eyebrow">{dict.breakdown.models}</span>
      <div className="w-list">
        {view.models.slice(0, 4).map((model) => (
          <WRow key={modelKey(model)} dot label={<ModelLabel model={model} scopeClient={view.client} lang={lang} fullName={useReadability} />} value={formatTokens(model.tokens)} share={model.share} tone={model.tone} lang={lang} />
        ))}
      </div>
      <div className="w-divider">
        <span className="w-eyebrow">{dict.breakdown.tokenMix}</span>
        {view.totals.cacheWrite > 0 && <small className="tone-text-warn">{dict.breakdown.cacheWriteBilled}</small>}
      </div>
      <TokenMix items={view.tokenMix} lang={lang} candidate={useReadability} />
      {usageClient === "all" && <div className="w-inline" style={useReadability ? { gridTemplateColumns: `repeat(${view.clientSubtotals.length}, minmax(0, 1fr))` } : undefined}>
        <span>{dict.breakdown.subtotals}</span>
        {view.clientSubtotals.map((item) => (
          <strong key={item.client}>
            {useReadability
              ? <><span>{dict.clients[item.client]}</span><b>{scopedAmount(item.cost, item, lang, { compact: true }, true)}</b></>
              : <>{dict.clients[item.client]} {formatCost(item.cost, lang, { compact: true })}</>}
          </strong>
        ))}
      </div>}
    </Frame>
  );
}

export function Trust({ size, lang, usageClient = "all", specimen }) {
  const useReadability = useContext(WidgetReadabilityContext)?.exactFill;
  const dict = catalogs[lang];
  const base = specimen?.views.today ?? widgetScope(usageClient, "today");
  const scenario = specimen ? null : widgetPricingScenario();
  const view = scenario ? { ...base, pricing: scenario, pricingComplete: scenario.complete } : base;
  const noDenominator = specimen && view.pricing.pricedEvents + view.pricing.unpricedEvents === 0;
  const coverageValue = useReadability && noDenominator ? null : view.pricing.coverage;
  const coverageUnknown = noDenominator ? (lang === "zh" ? "无需计价的调用" : "Nothing to price") : undefined;
  const coverageReading = (as, className) => useReadability
    ? <ReadPercent value={coverageValue} format={(value) => coveragePercent(value, view.pricing.unpricedEvents)} lang={lang} as={as} className={className} unknown={coverageUnknown} data-coverage={coverageValue ?? "none"} />
    : null;
  const header = usageHeader("trust", size, dict, usageClient);
  const pricing = view.pricingComplete ? null : dict.widgets.usageState.costIncomplete;
  const tierAmount = (tier) => useReadability ? tierReading(tier, view, lang).spoken : scopedAmount(tier.cost, view, lang);
  const [determinable, inferred, unattributed] = view.quality;
  const tones = { determinable: "good", inferred: "model-b", unattributed: "warn" };

  if (size === "small" && useReadability) {
    const copy = dict.widgets.usageState;
    const lead = tierReading(determinable, view, lang);
    return (
      <Frame kind="trust" size={size} lang={lang} {...header} Icon={ShieldCheck} pricing={pricing}>
        {/* Token 数在各卡都不带单位；整张卡都是 Token 数时单位写在标签行。 */}
        <span className="w-eyebrow">{dict.attribution.determinable}{lead.tokens ? `·${copy.tokens}` : ""}</span>
        {lead.tokens ? <strong className="w-headline good">{lead.text}</strong>
          : <WidgetShare value={determinable.share} lang={lang} className="w-headline good" />}
        <ReadTrack value={determinable.share} tone="good" />
        <TierLines key={lang} items={[inferred, unattributed].map((tier) => {
          const reading = tierReading(tier, view, lang);
          const label = dict.attribution[tier.quality];
          return { key: tier.quality, text: `${label} ${reading.text}`, spoken: `${label} ${reading.spoken}` };
        })} />
      </Frame>
    );
  }

  if (size === "small") {
    return (
      <Frame kind="trust" size={size} lang={lang} {...header} Icon={ShieldCheck}>
        <span className="w-eyebrow">{dict.attribution.determinable}</span>
        <WidgetShare value={determinable.share} lang={lang} className="w-headline good" />
        <div className="w-track">
          <i className="tone-good" style={{ width: `${determinable.share}%` }} />
        </div>
        <small className="w-support">
          {dict.attribution.inferred} {scopedAmount(inferred.cost, view, lang)} · {dict.attribution.unattributed}{" "}
          {scopedAmount(unattributed.cost, view, lang)}
        </small>
      </Frame>
    );
  }

  if (size === "medium") {
    return (
      <Frame kind="trust" size={size} lang={lang} {...header} Icon={ShieldCheck} pricing={pricing}>
        <div className="w-list">
          {view.quality.map((tier) => (
            <WRow
              key={tier.quality}
              label={dict.attribution[tier.quality]}
              value={tierAmount(tier)}
              share={tier.share}
              tone={tones[tier.quality]}
              lang={lang}
            />
          ))}
        </div>
        <div className="w-coverage">
          <div>
            <span data-widget-pricing-summary={view.pricing.mapped?.length > 0 ? "" : undefined}>
              {widgetCoverageLabel(view.pricing, dict)}
            </span>
            {coverageReading("strong", "tone-text-info") ?? <strong className="tone-text-info">{formatShare(view.pricing.coverage, lang)}</strong>}
          </div>
          {useReadability ? <ReadTrack value={coverageValue} tone="info" /> : <div className="w-track">
            <i className="tone-info" style={{ width: `${view.pricing.coverage}%` }} />
          </div>}
        </div>
      </Frame>
    );
  }

  return (
    <Frame kind="trust" size={size} lang={lang} {...header} Icon={ShieldCheck} pricing={pricing}>
      <span className="w-eyebrow">{dict.widgets.measurement}</span>
      <WidgetShare value={determinable.share} lang={lang} className="w-headline good" />
      <small className="w-support">{dict.widgets.determinateCost}</small>
      <div className="w-list gap">
        {view.quality.slice(1).map((tier) => (
          <WRow
            key={tier.quality}
            label={dict.attribution[tier.quality]}
            value={tierAmount(tier)}
            share={tier.share}
            tone={tones[tier.quality]}
            lang={lang}
          />
        ))}
      </div>
      <div className="w-divider">
        <span className="w-eyebrow">{view.providerQuality.length ? dict.attribution.byProvider : dict.attribution.coverage}</span>
        {coverageReading("small") ?? <small>{formatShare(view.pricing.coverage, lang)}</small>}
      </div>
      {view.providerQuality.length > 0 && <ProviderRows key={lang} items={view.providerQuality} lang={lang} fold={useReadability}
        amount={(item) => `${item.incomplete ? "≈" : ""}${usageCost(item.cost, lang, useReadability)}`} />}
      {view.pricing.mapped && pricingBasisVisible(view.pricing) && <PricingBasisNote key={lang} pricing={view.pricing} dict={dict} />}
      {!view.pricingComplete && !view.pricing.mapped && view.pricing.identifiers.length > 0 && <div className="w-note">
        <span>{dict.attribution.unpriced}</span>
        <strong>{view.pricing.identifiers[0]}</strong>
        <small>{dict.attribution.incompleteNote}</small>
      </div>}
      {/* 没有未计价的标识、成本仍不完整时，底部写一行。 */}
      {useReadability && !view.pricingComplete && !(view.pricing.unpricedEvents > 0) && <small className="w-support" style={{ marginTop: "auto", color: "var(--rd-note)" }}>{dict.widgets.usageState.costIncomplete}</small>}
    </Frame>
  );
}

// 按服务商的行。候选画法按金额从高到低列，放不下时减一行，其余合成一行；映射计价依据先收到最少的行数。
function ProviderRows({ items, lang, fold, amount }) {
  const dict = catalogs[lang];
  const ref = useRef(null);
  const [shown, setShown] = useState(items.length);
  useLayoutEffect(() => {
    const body = ref.current?.closest(".widget-body");
    const basis = body?.querySelector("[data-basis-rows]");
    if (!fold || !body || shown <= 1 || Number(basis?.dataset.basisRows) > MIN_BASIS_ROWS) return;
    if (body.scrollHeight > body.clientHeight) setShown(shown - 1);
  });
  const sorted = fold ? items.toSorted((left, right) => right.cost - left.cost) : items;
  const rows = sorted.slice(0, shown);
  const name = (item) => dict.clients[item.provider] ?? item.provider;
  const hidden = rows.length < items.length
    ? hiddenProviders(sorted.slice(shown).map((item) => ({ name: name(item), amount: amount(item) })), lang) : null;
  return (
    <div ref={ref} className="w-list" data-widget-provider-quality>
      {rows.map((item) => (
        <WRow key={item.provider} label={name(item)} value={amount(item)} share={item.share} tone="good" lang={lang} />
      ))}
      {hidden && <small className="w-support" data-rd-more-providers aria-label={hidden.spoken}>{hidden.text}</small>}
    </div>
  );
}

export function Rhythm({ size, lang, usageClient = "all", specimen }) {
  const candidate = useContext(WidgetReadabilityContext)?.exactFill;
  const dict = catalogs[lang];
  const copy = READABILITY_USAGE_COPY[lang];
  const data = specimen?.rhythm ?? rhythm[usageClient];
  const header = usageHeader("rhythm", size, dict, usageClient);
  const idle = data.activeDays === 0;
  const noTokens = idle && specimen ? idleText(specimen.views["30d"], lang, candidate) : copy.noActivity;

  if (size === "small") {
    return (
      <Frame kind="rhythm" size={size} lang={lang} {...header} Icon={ClockCounterClockwise}>
        <span className="w-eyebrow">{dict.widgets.activeDays}</span>
        <strong className="w-headline accent">
          {data.activeDays}
          <em> / 30</em>
        </strong>
        <small className="w-support">
          {idle ? noTokens : dict.widgets.busiestAt(dict.rhythm.weekdays[data.busiestDay], formatHourRangeShort(data.peakStart, data.peakEnd, lang))}
        </small>
      </Frame>
    );
  }

  if (size === "medium") {
    // 候选：图例放页头行，钟点刻度占满整宽，与下面的格子对齐。
    if (candidate) return (
      <Frame kind="rhythm" size={size} lang={lang} {...header} Icon={ClockCounterClockwise} headerLegend={<HeaderLegend key={lang} lang={lang} />}>
        <div className="w-hour-axis" aria-hidden="true">
          {["00", "06", "12", "18", "24"].map((mark) => <span key={mark}>{mark}</span>)}
        </div>
        {idle ? <p className="rd-q-none"><b>{noTokens}</b></p> : <Heat lang={lang} data={data} compact />}
      </Frame>
    );
    return (
      <Frame kind="rhythm" size={size} lang={lang} {...header} Icon={ClockCounterClockwise}>
        <div className="w-axis-row">
          <div className="w-hour-axis" aria-hidden="true">
            {["00", "06", "12", "18", "24"].map((mark) => (
              <span key={mark}>{mark}</span>
            ))}
          </div>
          <WLegend lang={lang} />
        </div>
        {idle ? <p className="rd-q-none"><b>{noTokens}</b></p> : <Heat lang={lang} data={data} compact />}
      </Frame>
    );
  }

  const daily = (specimen?.views["30d"] ?? widgetScope(usageClient, "30d")).daily.slice(-LARGE_BUCKETS);
  const { cells, peaks } = rhythmCalendar(daily);
  const dates = peaks.length <= 2 ? peaks : peaks.slice(-1);
  return (
    <Frame kind="rhythm" size={size} lang={lang} {...header} Icon={ClockCounterClockwise}>
      <div className="w-axis-row">
        <span className="w-eyebrow">{dict.rhythm.hourOfWeek}</span>
        <WLegend lang={lang} />
      </div>
      <div className="w-hour-axis" aria-hidden="true">
        {["00", "06", "12", "18", "24"].map((mark) => (
          <span key={mark}>{mark}</span>
        ))}
      </div>
      {idle ? <small className="w-support">{noTokens}</small> : <Heat lang={lang} data={data} />}
      <div className="w-divider">
        <span className="w-eyebrow">{dict.widgets.context90}</span>
        {daily.length > 0 && <small>{formatDate(daily[0].date, lang)} – {formatDate(daily.at(-1).date, lang)}</small>}
      </div>
      <div className="w-calendar" role={peaks.length ? "img" : undefined} aria-label={peaks.length ? `${dict.widgets.context90} · ${copy.peak} ${peaks.map((day) => formatDate(day.date, lang)).join(", ")}` : undefined}>
        {cells.map((cell) => (
          <i key={cell.iso} className={`level-${cell.level}`} data-rd-day={cell.iso} data-rd-peak-day={candidate && cell.peak ? cell.iso : undefined} />
        ))}
      </div>
      {candidate && peaks.length > 0 && <div className="rd-calendar-peaks">
        <span>{copy.peak}</span>
        {dates.map((day) => <time key={day.iso} dateTime={day.iso}>{formatDate(day.date, lang)}</time>)}
        {peaks.length > 1 && <span>· {copy.tied(peaks.length)}</span>}
      </div>}
      <WStats
        items={[
          { label: dict.rhythm.active, value: `${data.activeDays} / 30` },
          { label: dict.rhythm.busiest, value: idle ? "—" : dict.rhythm.weekdays[data.busiestDay] },
          { label: dict.rhythm.quietest, value: idle ? "—" : dict.rhythm.weekdays[data.quietestDay] },
        ]}
      />
    </Frame>
  );
}

// 额度。小组件的刷新目标是 3–5 分钟，而额度探测刻意更慢，所以这里显示的
// 一定是一个比小组件自身周期更旧的数字——每个尺寸都必须带上读取时刻，
// 否则用户会把上一次探测的百分比当成此刻的百分比。
//
// 尺寸决定信息量，不决定信息种类：
//   small  只放最紧的那个窗口，一个百分比加一条倒计时
//   medium 每个 official 客户端一行，仍只取各自最紧的窗口
//   large  展开到每个窗口，并带上官方重置次数
// 三个尺寸都用 bothOfficial 变体：一个尺寸展示门禁、另一个展示满额数据，
// 会让同一张画板上的三张卡互相矛盾。
function worstWindow(entry) {
  if (!entry.applicable || entry.windows.length === 0) return null;
  return entry.windows.reduce((worst, item) => (item.used_percent > worst.used_percent ? item : worst));
}

export function quotaWidgetTone(percent) {
  if (percent >= 90) return "warn";
  if (percent >= 75) return "model-b";
  return "model-a";
}

function quotaAgo(observedAt, now) {
  const minutes = Math.max(0, Math.round((now - observedAt) / 60));
  if (minutes < 1) return "<1m";
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h`;
  return `${Math.floor(hours / 24)}d`;
}

export function quotaWidgetAge(observedAt, now, dict, agy) {
  if (observedAt == null) return "";
  const ago = quotaAgo(observedAt, now);
  if (!agy) return dict.quota.observedAt(ago);
  return now - observedAt < 60 ? dict.widgets.updatedNow : dict.widgets.updated(ago);
}

// 页脚时间取本尺寸实际显示的窗口里最旧的那次观测：一张卡只有它最陈旧的数字
// 那么新。窗口不带自己的时刻时沿用端级时刻。
export function oldestDisplayedAt(shown) {
  const times = shown
    .flatMap(({ entry, windows }) => windows.map((window) => window.observed_at ?? entry.observed_at))
    .filter((value) => value != null);
  return times.length ? Math.min(...times) : null;
}

export function quotaEta(resetsAt, now) {
  if (resetsAt == null) return "—";
  const minutes = Math.max(0, Math.floor((resetsAt - now) / 60));
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h`;
  const days = Math.floor(hours / 24);
  return `${days}d${hours % 24 ? `${hours % 24}h` : ""}`;
}

// 窗口标签必须带上额度名称。Codex Plus 的四个窗口里有两对跨度相同——主限额和
// 每模型限额各有一个 5 小时窗与 7 天窗——只写跨度会得到两组一模一样的标签，
// 读者无法分辨 62% 是账号主限额还是某个模型的限额。
export function widgetWindowLabel(window, dict) {
  const span = dict.quota.windowMins(window.window_minutes);
  return window.label ? `${vendorLabel(window, dict)} · ${span}` : span;
}

const quotaWindowPercent = (window) => window.used_percent == null ? "—" : quotaPercent(window.used_percent);
export function quotaWindowReset(window, dict, now) {
  if (window.resets_at == null) return window.resets_at_reason === "not_reported" ? dict.widgets.resetNotReported : "—";
  return window.resets_at <= now ? dict.quota.resetsNow : dict.quota.resetsIn(quotaEta(window.resets_at, now));
}

const quotaAttributionText = (entry, dict) => entry.client === "antigravity" ? dict.widgets.quotaAttribution : dict.quota.attributionShort;

// 归属说明必须是看得见的一行，不能只塞进 title 或辅助名称：需求 11 要的是
// 「屏幕上说出来」，一个读屏才听得到的声明保护不了用眼睛看数字的人。
// 三个尺寸都用短式，因为 148px 的卡放不下整句，而"放不下"不是省略的理由。
function QuotaAttribution({ entry, lang }) {
  if (entry.attribution_confirmed !== false) return null;
  return <small className="w-attribution">{quotaAttributionText(entry, catalogs[lang])}</small>;
}

// large 端块标题上的套餐，两端同一规则（quotaPlan.js）：额度侧有套餐显示它的短名；没有时，
// 只有身份当前且关联已确认、身份侧是单个值时显示身份侧短名。small 与 medium 不显示套餐。
// 套餐按可用宽度省略，不参与版式求解，所以从不挤压窗口、读数与页脚。
export function widgetQuotaPlanLabel(entry, now) {
  if (quotaSidePlan(entry) === "plan") return entry.plan_display === undefined ? entry.plan : entry.plan_display.short_name;
  return identityPillPlan(entry, now)?.short_name ?? null;
}

// large 端块底部的当前登录行：显示条件与关联后缀只在这里判定，版式与渲染共用。
export function quotaLogin(entry, now) {
  const email = identityIsCurrent(entry.identity, now) && entry.identity.email_masked ? entry.identity.email_masked : null;
  // Codex 缺值按未确认处理；Claude 只在载荷明确给出 unconfirmed 时加后缀。
  const unconfirmed =
    !!email &&
    (entry.client === "codex"
      ? !quotaAssociationConfirmed(entry, now)
      : entry.identity?.quota_association === "unconfirmed" || entry.windows.length === 0);
  return { email, unconfirmed };
}

// 版式要知道内容区实际有多大（中英文页眉页脚高度不同）。渲染后量一次，绘制前改好。
const FALLBACK_BOX = { width: 262, height: { medium: 85, large: 267 }, family: "system-ui" };

function useMeasuredBox() {
  const ref = useRef(null);
  const [box, setBox] = useState(null);
  useLayoutEffect(() => {
    const node = ref.current;
    if (!node) return;
    const next = { width: node.clientWidth, height: node.clientHeight, family: getComputedStyle(node).fontFamily };
    setBox((current) =>
      current && current.width === next.width && current.height === next.height && current.family === next.family ? current : next,
    );
  });
  return [ref, box];
}

let measureContext = null;
const textMeasure = (family) => (text, size, weight) => {
  measureContext ??= document.createElement("canvas").getContext("2d");
  measureContext.font = `${weight} ${size}px ${family}`;
  return measureContext.measureText(text).width;
};

// 倒计时与百分比用等宽数字，量宽时一律按 0 的宽度算。
const tabular = (text) => text.replace(/\d/g, "0");

function layoutRows(windows, dict, lang, now) {
  return windows.map((window) => ({
    window,
    name: widgetWindowLabel(window, dict),
    countdown: tabular(quotaEta(window.resets_at, now)),
    resets: tabular(quotaWindowReset(window, dict, now)),
    percent: tabular(quotaWindowPercent(window)),
  }));
}

// large：端块上下等分（间距 8），端块内左侧色条 3、左内边距 8、右内边距 6。
const SPLIT_GAP = 8;
const BLOCK_SIDES = 3 + 8 + 6;
const BLOCK_PAD = { dual: 5, solo: 12 };
const FILL_AIM = { medium: 0.93, dual: 0.96, solo: 0.84 };

// 每个端块的求解输入；字号与条粗由 solveQuotaBlocks 对全部端块一起决定。
function blockInput(entry, count, area, dict, lang, now, showOverflow) {
  const solo = count === 1;
  const pad = solo ? BLOCK_PAD.solo : BLOCK_PAD.dual;
  const height = solo ? area.height : (area.height - SPLIT_GAP * (count - 1)) / count;
  const login = quotaLogin(entry, now);
  return {
    pad,
    height: height - 2 * pad,
    aim: solo ? FILL_AIM.solo : FILL_AIM.dual,
    width: area.width - BLOCK_SIDES,
    showOverflow,
    selectWindows: entry.client === "antigravity" ? agyWidgetWindows : undefined,
    rows: layoutRows(entry.windows, dict, lang, now),
    // 套餐名按设计可省略，不参与字号约束；端名与归属短句不可省略。
    headerParts: [
      dict.clients[entry.client],
      ...(entry.attribution_confirmed === false ? [quotaAttributionText(entry, dict)] : []),
    ],
    loginParts: login.email
      ? [dict.widgets.quotaSignedIn(login.email), ...(login.unconfirmed ? [`· ${dict.widgets.quotaAssociationUnconfirmed}`] : [])]
      : null,
    measure: textMeasure(area.family),
  };
}

// 大号百分比只出现在 medium 的单个窗口上，倒计时写成整句（与 small 相同）。
const isHeadline = (layout) => layout.headline != null;
const layoutClass = (layout) => (isHeadline(layout) ? "is-headline" : `is-${layout.mode}-line`);

function QuotaRow({ window, layout, dict, lang, now }) {
  const eta = quotaEta(window.resets_at, now);
  const label = widgetWindowLabel(window, dict);
  const reset = quotaWindowReset(window, dict, now);
  return (
    <div className="w-quota-row" data-window-key={window.key}>
      <div>
        <span title={label}>{label}</span>
        <b title={reset} aria-label={reset}>{isHeadline(layout) ? reset : eta}</b>
        {/* 数字：正文色，75% 起紫、90% 起告警色 */}
        <strong className={`quota-digits ${quotaWidgetTone(window.used_percent)}`}>
          {quotaWindowPercent(window)}
        </strong>
      </div>
      <div className="w-track">
        {window.used_percent != null && <i
          className={`tone-${quotaWidgetTone(window.used_percent)}`}
          style={{ width: `${window.used_percent}%` }}
        />}
      </div>
    </div>
  );
}

function QuotaClientBlock({ entry, size, lang, now, windows, layout, status = null, omitted = 0 }) {
  const dict = catalogs[lang];
  const planLabel = widgetQuotaPlanLabel(entry, now);
  const login = size === "large" ? quotaLogin(entry, now) : { email: null, unconfirmed: false };
  const signedInEmail = login.email;
  const showAssocUnconfirmed = login.unconfirmed;
  const signedInAriaLabel = signedInEmail
    ? `${dict.widgets.quotaSignedIn(spokenMaskedEmail(signedInEmail, dict))}${
        showAssocUnconfirmed
          ? `${lang === "zh" ? "，" : ", "}${dict.widgets.quotaAssociationUnconfirmed}`
          : ""
      }`
    : null;

  return (
    <section
      className={status ? "w-quota-client w-quota-state-slot" : `w-quota-client w-fit-group ${layoutClass(layout)}`}
      style={status ? undefined : layoutStyle(layout, layout.pad)}
      data-client={entry.client}
    >
      <header>
        <strong>{dict.clients[entry.client]}</strong>
        {planLabel && (
          <small className="w-quota-plan" title={planLabel}>
            {planLabel}
          </small>
        )}
        {!status && <QuotaAttribution entry={entry} lang={lang} />}
        {omitted > 0 && (
          <small className="w-quota-overflow" role="group" aria-label={agyCopy[lang].omittedWindows(omitted)}
            title={agyCopy[lang].omittedWindows(omitted)}><span aria-hidden="true">+{omitted}</span></small>
        )}
      </header>
      {status ? <div className="w-quota-status" data-quota-status={status.reason}><b>{status.label}</b>{status.detail && <small>{status.detail}</small>}</div> : <div className="w-quota-client-windows">
        {windows.map((window) => (
          <QuotaRow key={`${entry.client}-${window.key}`} window={window} layout={layout} dict={dict} lang={lang} now={now} />
        ))}
      </div>}
      {signedInEmail && (
        <div className="w-quota-signed-in" role="group" aria-label={signedInAriaLabel}>
          <span className="w-quota-signed-in-text" aria-hidden="true">
            {dict.widgets.quotaSignedIn(signedInEmail)}
          </span>
          {showAssocUnconfirmed && (
            <span className="w-quota-signed-in-assoc" aria-hidden="true">
              {`· ${dict.widgets.quotaAssociationUnconfirmed}`}
            </span>
          )}
        </div>
      )}
    </section>
  );
}

// 无数据卡的脚注必须说出真实原因。写死 never_probed 会在「读取已关闭」时
// 告诉用户"尚未成功探测"，把一个开关问题说成一个故障。
// 本尺寸下的最终形态由 ux/widget-quota.md 的设计轮次裁定；这里只保证
// 现在说的是实话。
function QuotaNoData({ size, lang, scopeText, reason = "never_probed", status = null }) {
  const dict = catalogs[lang];
  const invalidationText = {
    context_changed: dict.widgets.quotaContextChanged,
    signed_out: dict.widgets.quotaContextChanged,
    non_subscription: dict.widgets.quotaContextChanged,
    identity_key_reset: dict.widgets.quotaIdentityKeyReset,
  };
  const footText = status ? status.detail ?? "" : invalidationText[reason] ?? dict.quota.reasons[reason] ?? dict.quota.reasons.never_probed;
  return (
    <Frame
      kind="quota"
      size={size}
      lang={lang}
      scopeText={scopeText}
      Icon={Gauge}
      footText={footText}
    >
      <p className="w-quota-none" data-quota-status={status?.reason}>
        {status?.label ?? (reason === "probe_disabled" ? dict.quota.readingOff : dict.widgets.quotaNoData)}
      </p>
    </Frame>
  );
}

export function agyQuotaStatus(entry, dict, lang) {
  const discarded = entry?.applicable !== false && entry?.failure !== "probe_disabled" ? entry?.quota_context?.reason : null;
  const reason = discarded ?? entry?.applicable_reason ?? entry?.failure ?? "never_probed";
  const copy = agyCopy[lang];
  if (discarded) {
    const detail = { signed_out: dict.quota.identity.signedOut, non_subscription: dict.widgets.nonSubscription,
      context_changed: dict.widgets.quotaContextChanged, identity_key_reset: dict.widgets.quotaIdentityKeyReset }[reason];
    return { reason, label: dict.quota.discarded, detail };
  }
  if (reason === "non_subscription") return { reason, label: dict.widgets.nonSubscription };
  if (reason === "never_probed") return { reason, label: copy.neverProbed };
  if (reason === "probe_disabled") return { reason, label: dict.quota.readingOff };
  if (reason === "not_selected") return { reason, label: copy.notSelected };
  return { reason, label: dict.quota.unavailable, detail: dict.quota.reasons[reason] };
}

// payload / reading 只由可读性对照板注入，用来让「当前」与「候选」画同一份合成数据。
export function QuotaWidget({ size, lang, quotaVariant = "normal", widgetClient = "codex", widgetSecondClient = "claude", agy = null, payload: injectedPayload = null, reading = null }) {
  const dict = catalogs[lang];
  const params = new URLSearchParams(window.location.search);
  const now = quotaMeta.now;
  const payload = injectedPayload ?? (agy ? agyQuotaPayload(quota("unifiedReal"), agy, now) : specimenQuota(quota(quotaVariant), params));
  const readingClients = reading ?? (agy ? agyReadingClients(params) : []);
  const [areaRef, area] = useMeasuredBox();
  const measured = area ?? { width: FALLBACK_BOX.width, height: FALLBACK_BOX.height[size] ?? FALLBACK_BOX.height.large, family: FALLBACK_BOX.family };
  // 身份上下文有效且读取开启时，探测失败仍可展示上次取得的额度窗口。
  const entryContextInvalidated = (entry) => entry.quota_context != null;
  const available = payload.clients.filter(
    (entry) =>
      entry.applicable &&
      entry.failure !== "probe_disabled" &&
      !entryContextInvalidated(entry) &&
      (!agy || readingClients.includes(entry.client)) &&
      entry.windows.length > 0,
  );
  // 注入样本时页脚带上「已过期」，与原生页脚的限定语一致；既有标本不受影响。
  const staleShown = (entries) => !!injectedPayload && entries.some((entry) => entry.stale && entry.windows.length > 0);
  const quotaFooter = (age, hasFailure, stale = false) => [age, hasFailure && dict.status.partial, stale && dict.quota.stale].filter(Boolean).join(" · ");
  // 无数据时的原因取自实际载荷，而不是假设成「尚未探测」。
  const allProbeDisabled = payload.clients.every((entry) => entry.failure === "probe_disabled");
  const selectedClient = payload.clients.find((item) => item.client === widgetClient);
  const invalidatedClient = payload.clients.find(entryContextInvalidated);
  const configuredStatus = (client, entry) => {
    if (allProbeDisabled) return agyQuotaStatus({ failure: "probe_disabled" }, dict, lang);
    if (!readingClients.includes(client)) return agyQuotaStatus({ failure: "not_selected" }, dict, lang);
    return agyQuotaStatus(entry, dict, lang);
  };
  const smallMediumReason = allProbeDisabled
    ? "probe_disabled"
    : selectedClient?.quota_context?.reason ?? "never_probed";
  const largeNoDataReason = allProbeDisabled
    ? "probe_disabled"
    : invalidatedClient?.quota_context?.reason ?? "never_probed";

  // small 与 medium 都只呈现配置里选定的那一端；它们的差别是深度，不是范围。
  // 选定端无数据时不偷换成另一端——配置说 Codex 却看到 Claude，配置就不可信了。
  if (size === "small" || size === "medium") {
    const entry = available.find((item) => item.client === widgetClient);
    if (!entry) return <QuotaNoData size={size} lang={lang} scopeText={agy ? dict.clients[widgetClient] : ""}
      reason={smallMediumReason} status={agy ? configuredStatus(widgetClient, selectedClient) : null} />;
    const ageOf = (windows) => quotaWidgetAge(oldestDisplayedAt([{ entry, windows }]) ?? entry.observed_at, now, dict, agy);

    if (size === "small") {
      // small 只有一个数字的位置，所以给已用最高的那个窗口——会先挡住工作的
      // 是它，而不是返回顺序里的第一个。
      const window = entry.client === "antigravity" ? agyWidgetWindows(entry.windows, 1)[0] : worstWindow(entry);
      const age = ageOf([window]);
      return (
        <Frame
          kind="quota"
          size={size}
          lang={lang}
          scopeText={dict.clients[entry.client]}
          Icon={Gauge}
          footText={quotaFooter(age, entry.failure != null, staleShown([entry]))}
        >
          <span className="w-eyebrow" title={widgetWindowLabel(window, dict)}>
            {widgetWindowLabel(window, dict)}
          </span>
          <strong className={`w-headline quota-digits ${quotaWidgetTone(window.used_percent)}`}>
            {quotaWindowPercent(window)}
          </strong>
          <div className="w-track">
            {window.used_percent != null && <i
              className={`tone-${quotaWidgetTone(window.used_percent)}`}
              style={{ width: `${window.used_percent}%` }}
            />}
          </div>
          <small className="w-support">{quotaWindowReset(window, dict, now)}</small>
          <QuotaAttribution entry={entry} lang={lang} />
        </Frame>
      );
    }

    // medium：同一端的全部窗口。官方重置次数不进小组件——小组件回答
    // 「还剩多少额度」，而重置次数是一项需要读状态与到期日才有意义的账户资产，
    // 一个没有展开位置的表面放一个孤零零的计数，只会引出它答不了的问题。
    const layout = solveQuotaLayout({
      height: measured.height,
      aim: FILL_AIM.medium,
      width: measured.width,
      rows: layoutRows(entry.windows, dict, lang, now),
      selectWindows: entry.client === "antigravity" ? agyWidgetWindows : undefined,
      notice: entry.attribution_confirmed === false,
      measure: textMeasure(measured.family),
    });
    return (
      <Frame
        kind="quota"
        size={size}
        lang={lang}
        scopeText={dict.clients[entry.client]}
        Icon={Gauge}
        footText={quotaFooter(ageOf(layout.windows), entry.failure != null, staleShown([entry]))}
      >
        <div className="w-fit-medium" ref={areaRef}>
          <div className={`w-fit-group ${layoutClass(layout)}`} style={layoutStyle(layout)}>
            <div className="w-quota-rows">
              {layout.windows.map((window) => (
                <QuotaRow key={window.key} window={window} layout={layout} dict={dict} lang={lang} now={now} />
              ))}
            </div>
            <QuotaAttribution entry={entry} lang={lang} />
          </div>
        </div>
      </Frame>
    );
  }

  const configuredClients = agy ? agyWidgetClients(widgetClient, widgetSecondClient) : [];
  const slots = agy ? configuredClients.map((client) => {
    const entry = payload.clients.find((item) => item.client === client);
    if (available.includes(entry)) return { entry, status: null };
    const status = configuredStatus(client, entry);
    const visibleIdentity = !allProbeDisabled && readingClients.includes(client) ? entry : null;
    return { entry: { ...visibleIdentity, client, windows: [] }, status };
  }) : available.map((entry) => ({ entry, status: null }));
  const scopeText = agy ? configuredClients.length === 1 ? dict.clients[configuredClients[0]] : agyCopy[lang].selectedClients : dict.widgets.allClients;
  if (slots.length === 0)
    return <QuotaNoData size={size} lang={lang} scopeText={scopeText} reason={largeNoDataReason}
      status={agy ? agyQuotaStatus({ failure: "not_selected" }, dict, lang) : null} />;
  const equalInputs = slots.map(({ entry }) => blockInput(entry, slots.length, measured, dict, lang, now, !!agy));
  const inputs = agy ? lendQuotaBlockHeight(equalInputs) : equalInputs;
  const gridTemplateRows = inputs !== equalInputs ? inputs.map(({ height, pad }) => `${height + 2 * pad}px`).join(" ") : undefined;
  const blocks = solveQuotaBlocks(inputs).map((layout, index) => ({
    ...slots[index],
    layout: { ...layout, pad: inputs[index].pad },
    windows: layout.windows,
  }));
  const observedAt = oldestDisplayedAt(blocks);
  const age = observedAt != null
    ? quotaWidgetAge(observedAt, now, dict, agy)
    : agy ? "" : dict.quota.reasons.never_probed;
  return (
    <Frame
      kind="quota"
      size={size}
      lang={lang}
      scopeText={scopeText}
      Icon={Gauge}
      footText={quotaFooter(age, blocks.some(({ entry, windows }) => windows.length > 0 && entry.failure != null), staleShown(blocks.map(({ entry }) => entry)))}
    >
      <div className="w-quota-split" ref={areaRef} style={gridTemplateRows ? { gridTemplateRows } : undefined}>
        {blocks.map(({ entry, windows, layout, status }) => (
          <QuotaClientBlock
            key={entry.client}
            entry={entry}
            size={size}
            lang={lang}
            now={now}
            windows={windows}
            layout={layout}
            status={status}
            omitted={agy ? entry.windows.length - windows.length : 0}
          />
        ))}
      </div>
    </Frame>
  );
}

const RENDERERS = { magnitude: Magnitude, composition: Composition, trust: Trust, rhythm: Rhythm, quota: QuotaWidget };

function Group({ kind, Icon, lang, quotaVariant, widgetClient, widgetSecondClient, agy = null, usageClient }) {
  const dict = catalogs[lang];
  const Renderer = RENDERERS[kind];
  const unavailable = kind !== "quota" && usageClient && !CLIENTS.includes(usageClient);
  return (
    <section className="widget-group" data-widget-kind={kind}>
      <div className="group-head">
        <span>
          <Icon size={16} weight="fill" />
          <strong>{dict.widgets.kinds[kind].name}</strong>
        </span>
        <p>{dict.widgets.kinds[kind].question}</p>
      </div>
      <div className="widget-grid">
        <div className="size-tag tag-small">{dict.widgets.sizes.small}</div>
        <div className="size-tag tag-medium">{dict.widgets.sizes.medium}</div>
        <div className="size-tag tag-large">{dict.widgets.sizes.large}</div>
        {["small", "medium", "large"].map((size) => unavailable ? (
          <Frame key={size} kind={kind} size={size} lang={lang} {...usageHeader(kind, size, dict, usageClient)} Icon={Icon}>
            <p className="w-quota-none" data-usage-unavailable>{dict.widgets.scopeUnavailable}</p>
          </Frame>
        ) : <Renderer key={size} size={size} lang={lang} quotaVariant={quotaVariant} widgetClient={widgetClient}
          widgetSecondClient={widgetSecondClient} agy={agy} usageClient={usageClient} />)}
      </div>
    </section>
  );
}

export function WidgetGallery() {
  const prefs = useStagePrefs();
  const { lang, theme } = prefs;
  const dict = catalogs[lang];
  const params=new URLSearchParams(window.location.search);
  const agy=params.get("agy");
  const usageOptions=["all","codex","claude","antigravity"];
  const [usageClient,setUsageClient]=useState(usageOptions.includes(params.get("agyUsage"))?params.get("agyUsage"):"all");
  const secondClient = params.get("widgetSecondClient");
  const [widgetSecondClient, setWidgetSecondClient] = useState(QUOTA_SECONDARY_CLIENTS.includes(secondClient) ? secondClient : "claude");
  const quotaCopy = agyCopy[lang];
  const enabled=params.has('auxWidget');
  const [awState,setAwState]=useState(params.get('auxWidget')||'normal');
  const [awScope,setAwScope]=useState(params.get('awScope')||'work');
  const [awDefault,setAwDefault]=useState(params.get('awDefault')||'work');
  return (
    <main className={`board${agy ? " agy-widget-board" : ""}`} data-theme={theme}>
      <StageControls prefs={prefs} showState={false} showWidgetRefresh showWidgetClient={!agy} />
      {agy && <div className="scan-stage-controls">
        <label>{lang === "zh" ? "用量客户端（舞台）" : "Usage client (stage)"} <select data-agy-usage-client value={usageClient} onChange={(event) => setUsageClient(event.target.value)}>
          {usageOptions.map((client) => <option key={client} value={client}>{client === "all" ? dict.widgets.allClients : dict.clients[client]}</option>)}
        </select></label>
        <label>{quotaCopy.quotaClient} <select data-quota-client value={prefs.widgetClient} onChange={(event) => prefs.setWidgetClient(event.target.value)}>
          {QUOTA_CLIENT_ORDER.map((client) => <option key={client} value={client}>{dict.clients[client]}</option>)}
        </select></label>
        <label>{quotaCopy.quotaSecondClient} <select data-quota-second-client value={widgetSecondClient} onChange={(event) => setWidgetSecondClient(event.target.value)}>
          {QUOTA_SECONDARY_CLIENTS.map((client) => <option key={client} value={client}>{client === "none" ? quotaCopy.quotaNone : dict.clients[client]}</option>)}
        </select></label>
      </div>}
      {enabled&&<div style={{padding:'12px',display:'flex',gap:'12px',flexWrap:'wrap'}} aria-label="Auxiliary Widget specimen controls">
        <label>State (stage) <select data-aw-state value={awState} onChange={e=>setAwState(e.target.value)}>{AUX_WIDGET_STATES.map(s=><option key={s}>{s}</option>)}</select></label>
        <label>Published scope (stage) <select data-aw-scope-select value={awScope} onChange={e=>setAwScope(e.target.value)}>{['work','auxiliary','all'].map(s=><option key={s}>{s}</option>)}</select></label>
        <label>Saved default (stage) <select data-aw-default value={awDefault} onChange={e=>setAwDefault(e.target.value)}>{['work','auxiliary','all'].map(s=><option key={s}>{s}</option>)}</select></label>
        <span>{lang==='zh'?'仅展示受影响的 Magnitude；保存默认不会改写已发布快照。':'Affected Magnitude specimens only; saving a default does not relabel published data.'}</span>
      </div>}
      <header className="board-head">
        <h1>{dict.widgets.boardTitle}</h1>
        <p>{dict.widgets.boardSubtitle}</p>
      </header>
      <WidgetRefreshContext.Provider value={enabled&&['pending','stale'].includes(awState)&&!['missing','containerUnavailable','readFailed','unsupported'].includes(prefs.widgetRefresh)?'old':prefs.widgetRefresh}>
        <AuxiliaryWidgetContext.Provider value={enabled?{state:awState,scope:awScope}:null}>
        <div className="board-grid">
          {(!agy&&enabled?KINDS.filter(x=>x.key==='magnitude'):params.has('widgetPricing')?KINDS.filter(x=>x.key==='trust'):KINDS).map(({ key, Icon }) => (
            <Group key={key} kind={key} Icon={Icon} lang={lang} quotaVariant={prefs.quota} widgetClient={prefs.widgetClient}
              widgetSecondClient={widgetSecondClient} agy={agy} usageClient={agy ? usageClient : undefined} />
          ))}
        </div>
        </AuxiliaryWidgetContext.Provider>
      </WidgetRefreshContext.Provider>
    </main>
  );
}
