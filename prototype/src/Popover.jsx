import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { agyCopy, agyQuotaPayload, QUOTA_CLIENT_ORDER } from "./antigravity.js";
import { ScanStatus, ScanEmptyPopover, HistoryPreparationStatus } from "./ScanProgress.jsx";
import { AuxiliarySessions, sessionCaseTotals } from "./AuxiliarySessions.jsx";
import { ServingStatus, ServingEmptyPopover } from "./ServingSnapshot.jsx";
import { Hint, HintProvider, useHintLayer } from "./Hint.jsx";
import { ProviderSwitchPicker, useProviderSwitchSession } from "./ProviderSwitchPicker.jsx";
import { quotaEmptyState, quotaReadAge, quotaStabilityCopy, quotaUnavailable, quotaWindowStatus } from "./quotaStability.js";
import { pickerClients, providerReadRoutes, providerSwitchTargetID } from "./providerSwitchPicker.js";
import { AttributionPanel } from "./Attribution.jsx";
import { BreakdownPanel } from "./Breakdown.jsx";
import { breakdownCase, breakdownOf, breakdownParams } from "./breakdownCases.js";
import { modelMoneyStatus, moneyFactor, moneyStatus, moneyText } from "./money.js";
import { spanText } from "./span.js";
import {
  ArrowClockwise,
  ArrowsLeftRight,
  CaretDown,
  CaretLeft,
  CaretRight,
  ChartBar,
  ChartPieSlice,
  Check,
  ClockCounterClockwise,
  Code,
  FileText,
  Gauge,
  Heartbeat,
  Info,
  SealCheck,
  SealQuestion,
  ShieldCheck,
  SpinnerGap,
  Warning,
  WarningCircle,
  Wrench,
} from "@phosphor-icons/react";
import {
  HEALTH,
  HEALTH_SCHEMA,
  HEALTH_SCHEMA_STACKED,
  PENDING_CAPTURE,
  PROVIDER,
  WORK_SIGNALS,
  buckets,
  meta,
  quota,
  quotaMeta,
  rhythm,
  scope,
  vendorLabel,
} from "./data.js";
import { creditStatusLabel, identityIsCurrent, identityPillPlan, quotaAssociationConfirmed, quotaSidePlan } from "./quotaPlan.js";
import { quotaPercent } from "./quotaPercent.js";
import {
  catalogs,
  formatDate,
  formatHourRange,
  formatHourRangeShort,
  formatHourWindow,
  formatNumber,
  formatShare,
  formatTokens,
  formatWeekdayDate,
  relativeTime,
  spokenMaskedEmail,
} from "./i18n.js";
import { HEALTH_DOT_ONLY, HEALTH_RECOVERY } from "./healthRecovery.js";

// 额度排在第一位，并且是默认页：一个被排到首位却不是默认打开的 tab，等于
// 用位置说它最重要、又用默认值说它不是。
// 与 styles.css 的 .quota-flyout 一致；判断左右要用真实宽度，不能靠估。
const FLYOUT_WIDTH = 256;
const FLYOUT_GAP = 10;
// 从触发行移到明细要跨过 FLYOUT_GAP。间隙由 .quota-flyout 的 ::before 补成
// 可悬停区域，这个宽限只用来吸收两个指针事件之间的那一拍。
const CREDITS_CLOSE_GRACE = 160;

// 触发行和明细之间的实际空白不是 CSS 里那 10px：明细定位在面板坐标系上，
// 触发行还隔着卡片内边距和面板内边距，实测约 35px，而且随宽度和主题变。
// 所以通路不能用一个写死的伪元素去铺，只能按两个真实 rect 算。
// 只读指针位置、不铺任何覆盖层，因此不会替面板内容吃掉悬停。
function withinCreditsRegion(x, y, trigger, flyout) {
  const inside = (rect) => x >= rect.left && x <= rect.right && y >= rect.top && y <= rect.bottom;
  if (inside(trigger) || inside(flyout)) return true;
  // 水平通路：明细在触发行右侧或左侧时，两者之间那条带子也算"正在路上"。
  // 覆盖式布局两个矩形本来就重叠，没有通路可言。
  let lo;
  let hi;
  if (flyout.left >= trigger.right) {
    lo = trigger.right;
    hi = flyout.left;
  } else if (flyout.right <= trigger.left) {
    lo = flyout.right;
    hi = trigger.left;
  } else {
    return false;
  }
  if (x < lo || x > hi) return false;
  // 纵向取两者的并集而不是交集：斜着慢慢挪过去的人不该掉出通路。
  return y >= Math.min(trigger.top, flyout.top) && y <= Math.max(trigger.bottom, flyout.bottom);
}

const TABS = [
  { key: "quota", Icon: Gauge },
  { key: "usage", Icon: ChartBar },
  { key: "breakdown", Icon: ChartPieSlice },
  { key: "attribution", Icon: ShieldCheck },
  { key: "sessions", Icon: Code },
];

// 数据状态。normal 以外的五种都是这一版新增的，用来检验界面在数据不好时还站不站得住。
export const SURFACE_STATES = ["normal", "empty", "aged", "partial", "pending", "unavailable", "schema", "schemaStacked"];

// 本条件的两种排布：仅此一项问题，以及叠加其他问题。
const SCHEMA_STATES = ["schema", "schemaStacked"];

function refreshPresentation(scenario, state) {
  const ordinaryAge = state === "aged" ? 512 : 0;
  switch (scenario) {
    case "refreshing": return { status: "refreshing", issue: null, age: 4 };
    case "failed": return { status: "failed", issue: "retainedFailure", age: 18 };
    case "storageFailed": return { status: "idle", issue: "storageFailure", age: 0 };
    case "wake": return { status: "refreshing", issue: null, age: 487 };
    case "recovered": return { status: "success", issue: null, age: 0 };
    case "firstFailure": return { status: "failed", issue: "firstFailure", age: 0 };
    default: return { status: "idle", issue: null, age: ordinaryAge };
  }
}

export function moneyView(money, client, period) {
  const view = scope(client, period);
  const factor = moneyFactor(money, client, scope("claude", period).totals.cost, view.totals.cost);
  const scaled = (item) => ({ ...item, cost: item.cost * factor });
  return {
    ...view,
    factor,
    totals: scaled(view.totals),
    averagePerDay: view.averagePerDay * factor,
    peak: { ...view.peak, totals: scaled(view.peak.totals) },
    quality: view.quality.map(scaled),
    tiers: view.tiers.map(scaled),
  };
}

// 构成页与归因页的条件标本（?bd=）：菜单栏、客户端切换与主金额都用这一份数据。
export function caseView(money, client, period) {
  const { id } = breakdownParams();
  const view = moneyView(money, client, period);
  if (!id) {
    const statusOf = (item) => (item?.model ? modelMoneyStatus(money, item) : moneyStatus(money, item?.client ?? client));
    return { ...view, status: moneyStatus(money, client), breakdown: breakdownOf(view, statusOf) };
  }
  const data = breakdownCase(id, client, period);
  return {
    ...view,
    totals: { ...view.totals, ...data.totals },
    sessions: { ...view.sessions, projects: data.totals.projects },
    pricing: { ...view.pricing, unpricedEvents: data.models.filter((item) => item.status !== "exact").reduce((sum, item) => sum + item.calls, 0), reasons: [...new Set(data.models.flatMap((item) => item.reasons))] },
    status: data.totals.status,
    breakdown: data,
  };
}

// 正常时只写时距；超过 6 小时才写「上次更新于」。
function freshnessText(minutes, lang) {
  if (minutes < 1) return catalogs[lang].status.justNow;
  if (minutes > 6 * 60) return relativeTime(minutes, lang);
  return plainAgo(minutes * 60, lang);
}

// schema 两态的健康负载与其余六态不同：它们是本条件下 doctor 的实测返回及其叠加变体。
function healthOf(state, recovery = "baseline") {
  if (recovery !== "baseline" && HEALTH_RECOVERY[recovery]) {
    const health = HEALTH_RECOVERY[recovery];
    const checks = health.checks.map((check) => {
      const normalScan = check.name === "scan_lock" && check.reason === "lock_live";
      const exemptRegistration = check.name === "launchservices" &&
        ["launchservices_conflict", "launchservices_stale", "launchservices_unknown"].includes(check.code);
      return check.status === "warning" && (normalScan || exemptRegistration) ? { ...check, status: "ok" } : check;
    });
    return { ...health, checks };
  }
  if (state === "schema") return HEALTH_SCHEMA;
  if (state === "schemaStacked") return HEALTH_SCHEMA_STACKED;
  return HEALTH;
}

function useDict(lang) {
  return catalogs[lang];
}

function Bar({ share, tone, muted }) {
  return (
    <div className={`bar-track${muted ? " muted" : ""}`}>
      <i className={`tone-${tone}`} style={{ width: `${Math.max(share, share > 0 ? 1.5 : 0)}%` }} />
    </div>
  );
}

function Row({ label, glyph, value, share, tone, lang }) {
  return (
    <div className="data-row">
      <div>
        <span>
          {glyph}
          {label}
        </span>
        <b>{value}</b>
        <strong>{formatShare(share, lang)}</strong>
      </div>
      <Bar share={share} tone={tone} />
    </div>
  );
}

function ScaledStatText({ as: Tag, children, size, minimumScale, className, lineKind }) {
  const ref = useRef(null);
  useLayoutEffect(() => {
    const node = ref.current;
    let active = true;
    const fit = () => {
      if (!active || !node.clientWidth) return;
      node.style.fontSize = `${size}px`;
      const range = document.createRange();
      range.selectNodeContents(node);
      if (range.getBoundingClientRect().width <= node.clientWidth) return;
      // 固定 letter-spacing 不随字号缩放，单次宽度比会留下几个像素截断。
      // 在原生允许的字号区间中量真实文本，最小字号仍放不下时保留 ellipsis。
      let lower = size * minimumScale;
      let upper = size;
      for (let step = 0; step < 8; step += 1) {
        const candidate = (lower + upper) / 2;
        node.style.fontSize = `${candidate}px`;
        if (range.getBoundingClientRect().width <= node.clientWidth) lower = candidate;
        else upper = candidate;
      }
      node.style.fontSize = `${lower}px`;
    };
    fit();
    const observer = new ResizeObserver(fit);
    observer.observe(node);
    document.fonts.ready.then(fit);
    return () => { active = false; observer.disconnect(); };
  }, [children, size, minimumScale]);
  return <Tag ref={ref} data-stat-line={lineKind} className={className} style={{ fontSize: size }}>{children}</Tag>;
}

export function StatGrid({ items, testId, fitLast }) {
  return (
    <div
      className="stat-grid"
      data-testid={testId}
      data-fit-last={fitLast || undefined}
      data-dense={items.length > 3 ? "1" : undefined}
      style={{ "--columns": items.length }}
    >
      {items.map((item) => (
        <Hint as="div" id={item.id} label={`${item.label} ${item.value}`} lines={item.hint ?? []} key={item.id ?? item.label} data-stat-chip={item.id}>
          <ScaledStatText as="span" lineKind="label" size={10} minimumScale={0.72}>{item.label}</ScaledStatText>
          <ScaledStatText as="strong" lineKind="value" size={12} minimumScale={0.7} className={item.tone ? `tone-text-${item.tone}` : undefined}>{item.value}</ScaledStatText>
          {item.note && <ScaledStatText as="small" lineKind="note" size={10} minimumScale={0.72}>{item.note}</ScaledStatText>}
        </Hint>
      ))}
    </div>
  );
}

function EmptyNote({ text }) {
  return <p className="empty-note">{text}</p>;
}

/* ---------------------------------------------------------------- 趋势图 */

function TrendChart({ data, lang, state, status }) {
  const dict = useDict(lang);
  const [hover, setHover] = useState(null);
  const [pinned, setPinned] = useState(null);
  const [focus, setFocus] = useState(0);
  const listRef = useRef(null);
  const active = pinned ?? hover;
  // 没有金额时柱高改用 Token，不画一排零。
  const size = (item) => (status === "none" ? item.totals.tokens : item.cost);
  const max = Math.max(...data.map(size), 0.0001);
  const peakIndex = data.reduce((best, item, index) => (size(item) > size(data[best]) ? index : best), 0);
  const money = (item) => moneyText(item.cost, status, lang);

  const move = (delta) => {
    const next = Math.min(data.length - 1, Math.max(0, focus + delta));
    setFocus(next);
    setHover(next);
    listRef.current?.querySelectorAll(".bar")[next]?.focus();
  };

  const label = (item) =>
    item.kind === "hour" ? formatHourRange(item.hour, item.hour + 1) : formatDate(item.date, lang);

  if (state === "empty") {
    return (
      <div className="trend">
        <div className="bars empty" aria-hidden="true">
          {data.map((item) => (
            <span key={item.key} className="bar-ghost" />
          ))}
        </div>
        <EmptyNote text={dict.status.empty} />
      </div>
    );
  }

  return (
    <div className="trend">
      <div
        className="bars"
        ref={listRef}
        role="group"
        aria-label={`${dict.usage.trend} · ${data.length}`}
        onMouseLeave={() => setHover(null)}
      >
        {data.map((item, index) => (
          <button
            type="button"
            key={item.key}
            className={`bar${active === index ? " active" : ""}${index === peakIndex ? " peak" : ""}`}
            tabIndex={index === focus ? 0 : -1}
            aria-label={`${label(item)} ${money(item)} ${formatTokens(item.totals.tokens)} tokens`}
            onMouseEnter={() => setHover(index)}
            onFocus={() => {
              setFocus(index);
              setHover(index);
            }}
            onBlur={() => setHover(null)}
            onClick={() => setPinned(pinned === index ? null : index)}
            onKeyDown={(event) => {
              if (event.key === "ArrowRight") {
                event.preventDefault();
                move(1);
              }
              if (event.key === "ArrowLeft") {
                event.preventDefault();
                move(-1);
              }
              if (event.key === "Home") {
                event.preventDefault();
                move(-data.length);
              }
              if (event.key === "End") {
                event.preventDefault();
                move(data.length);
              }
            }}
          >
            <span style={{ height: `${Math.max(2, (size(item) / max) * 100)}%` }} />
          </button>
        ))}
      </div>
      <div className="axis" aria-hidden="true">
        {data[0].kind === "hour" ? (
          <>
            <span>{dict.usage.hourAxis.start}</span>
            <span>{dict.usage.hourAxis.mid}</span>
            <span>{dict.usage.hourAxis.end}</span>
          </>
        ) : (
          <>
            <span>{formatDate(data[0].date, lang)}</span>
            <span>{formatDate(data[data.length - 1].date, lang)}</span>
          </>
        )}
      </div>
      <div className={`readout${active == null ? " idle" : ""}`} role="status">
        {active != null && (
          <>
            <strong>{label(data[active])}</strong>
            <span>{money(data[active])}</span>
            <span>{formatTokens(data[active].totals.tokens)}</span>
            <span>
              {formatNumber(data[active].totals.events, lang)} {(data[active].totals.events === 1 ? dict.heroOne : dict.hero).events}
            </span>
            {pinned != null && <i className="pin" aria-hidden="true" />}
          </>
        )}
      </div>
    </div>
  );
}

/* ------------------------------------------------------------ 四个 tab 面板 */

function UsagePanel({ view, lang, state, money }) {
  const dict = useDict(lang);
  const status = moneyStatus(money, view.client);
  const data = buckets(view.client, view.period).map((item) => ({ ...item, cost: item.cost * view.factor }));
  // 今日只有一天，"日均"和"峰值日"都等于当日总额，说了等于没说；
  // 这一档换成当天最贵的那个小时与事件数。
  const today = view.period === "today";
  const busiest = today && state !== "empty" ? data.reduce((best, item) => (item.cost > best.cost ? item : best), data[0]) : null;
  return (
    <section className="panel">
      <div className="card">
        <TrendChart data={data} lang={lang} state={state} status={status} />
        <StatGrid
          items={
            state === "empty"
              ? [
                  { label: dict.usage.peak, value: "—" },
                  { label: dict.hero.events, value: "0" },
                  { label: dict.usage.cacheHit, value: "—" },
                ]
              : today
              ? [
                  {
                    label: `${dict.usage.peak} ${formatHourRangeShort(busiest.hour, busiest.hour + 1, lang)}`,
                    value: moneyText(busiest.cost, status, lang),
                  },
                  { label: dict.hero.events, value: formatNumber(view.totals.events, lang) },
                  { label: dict.usage.cacheHit, value: formatShare(view.cacheHitShare, lang) },
                ]
              : [
                  { label: dict.usage.avgPerDay, value: moneyText(view.averagePerDay, status, lang) },
                  {
                    label: `${dict.usage.peak} ${formatDate(view.peak.date, lang)}`,
                    value: moneyText(view.peak.totals.cost, status, lang),
                  },
                  { label: dict.usage.cacheHit, value: formatShare(view.cacheHitShare, lang) },
                ]
          }
        />
      </div>
    </section>
  );
}

const SIGNALS = [
  { key: "activity", Icon: Code, tone: "info" },
  { key: "workflow", Icon: FileText, tone: "model-b" },
  { key: "tooling", Icon: Wrench, tone: "accent" },
];

/* ------------------------------------------------------------ 额度面板 */

// 倒计时而不是时钟时间：有用的问题是"还有多久能用"，不是"几点解封"。
// 跨时区、跨夏令时的时钟时间还需要读者自己换算，倒计时不需要。
// 裸时距与整句分开：把 resetsIn("12d") 再套进 creditExpires 会得到
// 「12d后重置到期」。凡是需要时距的地方取 etaText，需要整句的地方才包一层。
function etaText(target, now) {
  return spanText((target - now) / 60);
}

function resetEta(resetsAt, now, dict, reason) {
  if (resetsAt == null) return dict.quota.reasons[reason] ?? "—";
  if (resetsAt - now <= 0) return dict.quota.resetsNow;
  return dict.quota.resetsIn(etaText(resetsAt, now));
}

// 同一套阈值供 popover 与 widget 使用，一个颜色在两处含义相同。
export function quotaTone(percent) {
  if (percent >= 90) return "warn";
  if (percent >= 75) return "model-b";
  return "model-a";
}

// relativeTime() 返回的是"上次更新于 X 前"这样的整句，套进"X 读取"会得到病句。
// 额度这里要的是裸时距，所以直接走 Intl，不复用那个带语境的封装。
function plainAgo(seconds, lang) {
  const dict = catalogs[lang];
  const minutes = Math.max(0, Math.round(seconds / 60));
  // null 而不是 status.justNow：那个键是"刚刚更新"整句，套进"X读取"会得到
  // "刚刚更新读取"。不到一分钟另有专门文案，由调用方选。
  if (minutes < 1) return null;
  const formatter = new Intl.RelativeTimeFormat(dict.locale, { numeric: "auto" });
  if (minutes < 60) return formatter.format(-minutes, "minute");
  if (minutes < 60 * 24) return formatter.format(-Math.round(minutes / 60), "hour");
  return formatter.format(-Math.round(minutes / 1440), "day");
}

// 窗口跨度总是完整可见；放不下时只截断型号，全称在 title 里。窄边界也保留型号：
// 去掉型号会让同一张卡出现两行一样的「7 天窗」，分不清谁是谁。
// 同跨度的多个窗口在截断时尾部加序号，避免看起来是同一行。
function WindowLabel({ window, windows, dict }) {
  const span = dict.quota.windowMins(window.window_minutes);
  const model = useRef(null);
  const [cut, setCut] = useState(false);
  useLayoutEffect(() => {
    const node = model.current;
    if (!node) return undefined;
    const measure = () => setCut(node.scrollWidth > node.clientWidth + 1);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    observer.observe(node.closest(".quota-client"));
    return () => observer.disconnect();
  }, [window, span]);
  const peers = windows.filter((item) => item.label && item.window_minutes === window.window_minutes);
  const ordinal = cut && peers.length > 1 ? ` · #${peers.indexOf(window) + 1}` : "";
  return (
    <span className="quota-window-label" title={windowTitle(window, dict)}>
      {window.label && (
        <span className="quota-window-model" ref={model}>
          {vendorLabel(window, dict)}
        </span>
      )}
      <span className="quota-window-span">{(window.label ? ` · ${span}` : span) + ordinal}</span>
    </span>
  );
}

function windowTitle(window, dict) {
  const span = dict.quota.windowMins(window.window_minutes);
  return window.label ? `${vendorLabel(window, dict)} · ${span}` : span;
}

const CONTEXT_REASON_KEY = {
  context_changed: "changed",
  signed_out: "signedOut",
  non_subscription: "nonSubscription",
  identity_key_reset: "keyReset",
};

// 缺失字段的唯一渲染方式。带原因，不带原因就不该调用它。
// 四个词对应四件事，选词由原因或上下文失效决定，不由调用点各自判断：
//   not_official   不适用——产品故意没问，provider 不是 official
//   probe_disabled 未读取——用户把读取关了，谁也没问
//   invalidated    已失效——曾读到过，因已知登录变化被主动丢弃
//   其余           不可用——问了，客户端没答上来
// 把选词收在这里，是因为散在各个调用点的布尔标志迟早会有一处写反，
// 而写反的代价是告诉用户「坏了」，其实什么都没坏。
export function missingWord(reason, dict, invalidatedReason = null) {
  if (invalidatedReason || reason === "context_changed" || reason === "identity_key_reset") return dict.quota.discarded;
  if (["not_official", "non_subscription", "route_conflict", "route_unknown"].includes(reason)) return dict.quota.notApplicable;
  if (reason === "probe_disabled" || reason === "not_selected") return dict.quota.readingOff;
  return dict.quota.unavailable;
}

function contextInvalidatedText(invalidatedReason, dict) {
  const key = CONTEXT_REASON_KEY[invalidatedReason];
  return (key && dict.quota.context?.[key]) ?? dict.quota.context?.changed ?? invalidatedReason;
}

function QuotaMissing({ label, reason, detail = null, invalidatedReason = null, dict, reasonText = null }) {
  const detailText =
    !invalidatedReason && reason === "parse_failed" && detail
      ? dict.quota.parseDetail?.[detail] ?? null
      : null;
  return (
    <div className="quota-missing">
      <span>{label}</span>
      <b>{missingWord(reason, dict, invalidatedReason)}</b>
      <small>
        {invalidatedReason
          ? contextInvalidatedText(invalidatedReason, dict)
          : reasonText ?? dict.quota.reasons[reason] ?? reason}
      </small>
      {detailText && <small className="quota-missing-detail">{detailText}</small>}
    </div>
  );
}

function planDisplayInfo(planDisplay, fallbackPlan, dict, lang) {
  if (planDisplay === undefined) {
    if (!fallbackPlan) return null;
    return {
      text: fallbackPlan,
      fullName: fallbackPlan,
      help: fallbackPlan,
      conflict: false,
      missing: false,
      isCompact: fallbackPlan.length <= 16,
    };
  }
  if (planDisplay === null) return null;
  if (planDisplay.state === "conflict") {
    const rawList = (planDisplay.raw ?? [])
      .map((item) => `${item.field}: ${dict.quota.planDisplay.raw(item.value)}`)
      .join(" · ");
    const help = rawList
      ? lang === "zh"
        ? `${dict.quota.planDisplay.conflict}（${rawList}）`
        : `${dict.quota.planDisplay.conflict} (${rawList})`
      : dict.quota.planDisplay.conflict;
    return {
      text: dict.quota.planDisplay.conflict,
      fullName: dict.quota.planDisplay.conflict,
      help,
      conflict: true,
      missing: false,
      isCompact: false,
    };
  }
  if (planDisplay.state === "missing" || !planDisplay.short_name) {
    return {
      text: null,
      fullName: null,
      help: null,
      conflict: false,
      missing: true,
      missingReason: planDisplay.reason ?? null,
      isCompact: false,
    };
  }
  // 未映射且来源给出两个原值时，两个都要看得见（requirements.md 第 7 条）；
  // 悬停说明与朗读同样列出全部。
  const rawValues = planDisplay.state === "raw_only" ? (planDisplay.raw ?? []).map((item) => item.value) : [];
  const text = rawValues.length > 1 ? rawValues.join(" · ") : planDisplay.short_name;
  const fullName = planDisplay.name ?? planDisplay.short_name;
  const rawValue = planDisplay.raw?.[0]?.value;
  const rawNote =
    rawValues.length > 1
      ? dict.quota.planDisplay.rawList(rawValues.join(" · "))
      : rawValue
        ? dict.quota.planDisplay.raw(rawValue)
        : null;
  const help = rawNote ? (lang === "zh" ? `${fullName}（${rawNote}）` : `${fullName} (${rawNote})`) : fullName;
  return {
    text,
    fullName,
    help,
    speech: rawValues.length > 1 ? help : fullName,
    rawPair: rawValues.length > 1,
    conflict: false,
    missing: false,
    isCompact: text.length <= 16,
  };
}

function plansMatch(a, b) {
  if (!a || !b || a.missing || b.missing || a.conflict || b.conflict) return false;
  return (a.text ?? a.fullName) === (b.text ?? b.fullName);
}

function QuotaIdentity({ entry, lang, now }) {
  const dict = useDict(lang);
  const identity = entry.identity;
  const attributionFallback = entry.attribution_confirmed === false && (entry.client !== "antigravity" || entry.windows.length > 0);
  if (!identity) {
    // 规则 6：没有身份区域且归属未确认时，在卡片底部同一位置单独显示归属句。
    if (!attributionFallback) return null;
    return (
      <div className="quota-attribution-foot">
        <span className="quota-attribution">{dict.quota.attributionUnconfirmed}</span>
      </div>
    );
  }

  const hasEmail =
    !!identity.email_masked && (identity.state === "identified" || identity.state === "unknown");
  const isIdentifiedCurrent = identityIsCurrent(identity, now);
  const hasPastStatus =
    identity.freshness === "last_read" &&
    (identity.state === "signed_out" || identity.state === "non_subscription");
  const isExpiredOrLastRead =
    hasPastStatus ||
    (hasEmail &&
      (identity.state === "unknown" ||
        identity.freshness === "last_read" ||
        (typeof identity.current_until === "number" && now >= identity.current_until)));
  const rowALabel = isExpiredOrLastRead ? dict.quota.identity.lastKnown : dict.quota.identity.title;
  const statusWord =
    identity.state === "signed_out"
      ? dict.quota.identity.signedOut
      : identity.state === "non_subscription"
        ? dict.quota.identity.nonSubscription
        : dict.quota.identity.unknown;
  const statusLabel = hasPastStatus ? dict.quota.identity.pastStatus(statusWord) : statusWord;

  // 规则 5：组织与工作区一律写「组织」（en: Organization），两端相同。
  const orgName = hasEmail && identity.organization_name ? identity.organization_name : null;
  const orgDisplay = orgName ? `${dict.quota.identity.organization}: ${orgName}` : null;

  const quotaPlan = planDisplayInfo(entry.plan_display, entry.plan, dict, lang);
  const idPlan = hasEmail ? planDisplayInfo(identity.plan_display, null, dict, lang) : null;
  // 身份侧套餐已经在标题胶囊里时，这里不再重复，只留组织。
  const idPlanInPill = identityPillPlan(entry, now) != null;
  const showIdPlan =
    !idPlanInPill &&
    !!idPlan &&
    !idPlan.missing &&
    (idPlan.conflict || !quotaPlan || quotaPlan.missing || !plansMatch(idPlan, quotaPlan));

  // 关联图标放在邮箱旁，文案进入其提示和卡片的无障碍名称。
  // A6：非 identified（包括仍带旧邮箱的 unknown）没有关联项。
  const showAssoc = hasEmail && identity.state === "identified";
  const assocConfirmed = showAssoc && quotaAssociationConfirmed(entry, now);
  const assocText = showAssoc
    ? assocConfirmed
      ? dict.quota.identity.associationConfirmed
      : dict.quota.identity.associationUnconfirmed
    : null;
  const fallbackAttribution =
    !showAssoc && attributionFallback ? dict.quota.attributionUnconfirmed : null;

  // 规则 5：读取时间只在身份不是「已识别且当前」时出现（上次读取 · …，以及 unknown 的原因）。
  const idAgo =
    !isIdentifiedCurrent && identity.observed_at != null ? plainAgo(now - identity.observed_at, lang) : null;
  const timeText =
    isIdentifiedCurrent || identity.observed_at == null
      ? null
      : isExpiredOrLastRead
        ? dict.quota.identity.lastRead(idAgo ?? dict.quota.justRead)
        : idAgo == null
          ? dict.quota.justRead
          : dict.quota.observedAt(idAgo);
  const reasonText =
    !isIdentifiedCurrent && identity.unknown_reason
      ? dict.quota.identity.reasons[identity.unknown_reason] ?? identity.unknown_reason
      : null;

  const colon = lang === "zh" ? "：" : ": ";
  const detailItems = [];
  // 没有读数的卡片（T7）：登录区只留账号一行，不带组织与登录套餐。
  const accountOnly = entry.stability && entry.windows.length === 0;
  if (orgDisplay && !accountOnly) {
    detailItems.push({
      key: "org",
      node: (
        <span className="quota-identity-org" title={orgDisplay}>
          {orgDisplay}
        </span>
      ),
      speech: orgDisplay,
    });
  }
  if (showIdPlan && !accountOnly) {
    detailItems.push({
      key: "plan",
      node: (
        <span
          className={`quota-identity-plan${idPlan.conflict ? " is-conflict" : ""}${idPlan.rawPair ? " is-raw-pair" : ""}`}
          title={idPlan.help}
        >
          {`${dict.quota.identity.planPrefix}: ${idPlan.text}`}
        </span>
      ),
      speech: `${dict.quota.identity.planPrefix}${colon}${idPlan.speech ?? idPlan.fullName}`,
    });
  }
  if (assocText) {
    detailItems.push({
      key: "assoc",
      node: <span className="quota-identity-assoc">{assocText}</span>,
      speech: assocText,
    });
  } else if (fallbackAttribution) {
    detailItems.push({
      key: "attribution",
      node: <span className="quota-attribution">{fallbackAttribution}</span>,
      speech: fallbackAttribution,
    });
  }
  if (timeText) {
    detailItems.push({
      key: "time",
      node: <span className="quota-identity-time">{timeText}</span>,
      speech: timeText,
    });
  }
  if (reasonText) {
    detailItems.push({
      key: "reason",
      node: <span className="quota-identity-reason">{reasonText}</span>,
      speech: reasonText,
    });
  }

  const comma = lang === "zh" ? "，" : ", ";
  const name = hasEmail
    ? `${rowALabel}${colon}${spokenMaskedEmail(identity.email_masked, dict)}`
    : statusLabel;
  const head = `${dict.clients[entry.client]} ${name}`;
  const speechDetails = detailItems.map((item) => item.speech);
  const ariaLabel = speechDetails.length ? `${head}${comma}${speechDetails.join(comma)}` : head;

  return (
    <div className="quota-identity" role="group" aria-label={ariaLabel}>
      <div className="quota-identity-row">
        {hasEmail ? (
          <>
            <span className="quota-identity-label">{rowALabel}</span>
            <span className="quota-identity-account">
              <b
                className={`quota-identity-email${isExpiredOrLastRead ? " is-dim" : ""}`}
                title={identity.email_masked}
              >
                {identity.email_masked}
              </b>
              {assocText && (
                <Hint id={`assoc-${entry.client}`} className={`quota-assoc-mark${assocConfirmed ? " is-confirmed" : ""}`} lines={[assocText]}>
                  {assocConfirmed ? <SealCheck size={13} weight="fill" /> : <SealQuestion size={13} />}
                </Hint>
              )}
            </span>
          </>
        ) : (
          <b className="quota-identity-status">{statusLabel}</b>
        )}
      </div>

      {detailItems.length > 0 && (
        <div className={`quota-identity-details${detailItems.every((item) => item.key === "assoc") ? " is-marked" : ""}`} aria-hidden="true">
          {detailItems.map((item, index) => (
            <span className="quota-identity-item" data-item={item.key} key={item.key}>
              {index > 0 && <span className="quota-identity-sep">{" · "}</span>}
              {item.node}
            </span>
          ))}
        </div>
      )}
    </div>
  );
}

function QuotaClient({ entry, lang, now, openCredits, closeCredits, creditsOpenFor }) {
  const dict = useDict(lang);
  // 明细向右弹出，不在卡片里就地展开：就地展开会把下面的窗口和
  // 「本地观察到重置」整段推走，而这几行恰恰是读者要拿来对照的。
  // 弹层由 Popover 渲染，这里只上报锚点位置——面板 overflow: hidden，
  // 卡片内部的绝对定位元素出不去。
  const anchor = useRef(null);
  const credits = entry.reset_allowance?.credits ?? [];
  const creditsOpen = creditsOpenFor === entry.client;
  // ?flyout=<client> 直接展开明细，只供标本截图。
  useEffect(() => {
    if (new URLSearchParams(window.location.search).get("flyout") !== entry.client || credits.length === 0) return undefined;
    const opening = window.setTimeout(() => openCredits(entry, anchor.current), 150);
    return () => window.clearTimeout(opening);
  }, []);
  // 悬停即展开：明细是「看一眼」的信息，不是需要确认的动作，多一次点击
  // 只是把成本转嫁给每一次查看。键盘焦点走同一条路径，所以读屏与鼠标一致。
  const showCredits = () => credits.length > 0 && openCredits(entry, anchor.current);
  // 离开触发行不等于结束阅读——指针可能正朝明细走。真正的关闭交给延后的
  // 那一拍，进入明细会把它取消掉。
  const hideCredits = () => credits.length > 0 && closeCredits();
  const notApplicable = !entry.applicable;
  const invalidatedReason = notApplicable ? null : entry.quota_context?.reason ?? null;
  // 标题胶囊：额度侧有套餐就显示它；没有时，满足 quotaPlan.js 规则 2 的身份侧套餐放在
  // 同一位置，悬停与朗读用身份侧的完整名与原值。其余情形没有胶囊。
  const sidePlan = quotaSidePlan(entry);
  const identityPlan = identityPillPlan(entry, now);
  const pill =
    sidePlan === "plan"
      ? planDisplayInfo(entry.plan_display, entry.plan, dict, lang)
      : identityPlan
        ? planDisplayInfo(identityPlan, null, dict, lang)
        : null;
  // 没有套餐不画缺失行。只保留额度侧自己报的两种提示：来源冲突与原值不可安全显示。
  // 冲突没有原因键，直接传冲突文案（QuotaMissing 对未知键原样显示）。
  const planNotice =
    sidePlan === "conflict" ? dict.quota.planDisplay.conflict : sidePlan === "unsafe" ? "plan_unsafe" : null;
  // 原生 quotaCard（MenuBarPanelViews.swift）：额度级套餐行只在显示窗口的分支里，
  // 所以无窗口的卡片不出现它。只对带标记的定稿状态启用，既有状态的呈现不变。
  const nativeEmptyCard = entry.native_empty_card === true && entry.windows.length === 0;
  const ago = entry.observed_at == null ? null : plainAgo(now - entry.observed_at, lang);
  const age = entry.stability ? quotaReadAge(entry.observed_at, lang) : entry.observed_at == null ? null : ago == null ? dict.quota.justRead : dict.quota.observedAt(ago);
  // 规则 1：标题右侧只写读取时间（过期时加 · 已过期，失效或无读取时间时为 —），
  // 来源名置于悬停提示与无障碍名称；未识别的来源只有时间。
  const headSource = entry.source ? dict.quota.sources[entry.source] ?? null : null;
  // T7：没有窗口的卡片把状态词放在标题行的读取时间位置，不画缺失行。
  const emptyState = entry.stability ? quotaEmptyState(entry, lang) : null;
  const headText = invalidatedReason || age == null ? "—" : entry.stale ? `${age} · ${dict.quota.stale}` : age;
  const headHelp =
    invalidatedReason || age == null
      ? undefined
      : [headSource, age, entry.stale ? dict.quota.stale : null].filter(Boolean).join(" · ");

  // 读取关闭是全局状态，不是这一端的字段缺失：套餐与窗口会一起变成几行同样
  // 的「未读取」，读者要读几遍才知道是同一件事。卡片因此收成
  // 一行——保留端名，说清是什么状态，其余留给面板末尾那句提示。
  if (entry.failure === "probe_disabled") {
    return (
      <div className="card quota-client" data-client={entry.client}>
        <div className="card-head">
          <strong>{dict.clients[entry.client]}</strong>
          <small>—</small>
        </div>
        <QuotaMissing label={dict.quota.title} reason="probe_disabled" dict={dict} />
      </div>
    );
  }

  return (
    <div className={`card quota-client${emptyState ? " is-empty-title" : ""}`} data-client={entry.client}>
      <div className="card-head">
        <strong>{dict.clients[entry.client]}</strong>
        {pill?.text ? (
          <span
            className={`quota-plan${pill.isCompact ? " is-compact" : ""}`}
            title={pill.help}
            aria-label={pill.help}
          >
            {pill.text}
          </span>
        ) : null}
        {emptyState ? <b data-quota-empty={emptyState.key}>{emptyState.text}</b> : (
          <small title={headHelp} aria-label={headHelp}>
            {headText}
          </small>
        )}
      </div>

      {/* 最近一次探测失败而此前的窗口仍保留：位于窗口之前。没有窗口的失败仍走下面的缺失行。 */}
      {!notApplicable && !invalidatedReason && entry.failure && entry.windows.length > 0 && (
        <p className="quota-failure">{entry.stability ? quotaStabilityCopy(lang).failed : dict.quota.reasons[entry.failure] ?? entry.failure}</p>
      )}

      {entry.stability && !entry.attribution_confirmed && (
        <p className="quota-failure" data-marker="attribution">{lang === "zh" ? "账号未确认" : "Account unconfirmed"}</p>
      )}
      {emptyState ? emptyState.cause ? <p className="quota-failure">{emptyState.cause}</p>
        // 原生在卡片内嵌一张 PanelNote，这里用同样的卡片与说明样式。
        : emptyState.manualHint && <div className="card" data-quota-manual-hint><EmptyNote text={agyCopy[lang].policy} /></div> : notApplicable ? (
        <QuotaMissing label={dict.quota.noWindows} reason={entry.applicable_reason ?? "not_official"} dict={dict} />
      ) : invalidatedReason ? (
        <QuotaMissing
          label={dict.quota.title}
          reason={entry.failure}
          invalidatedReason={invalidatedReason}
          dict={dict}
        />
      ) : entry.windows.length === 0 ? (
        <QuotaMissing
          label={dict.quota.noWindows}
          reason={entry.failure ?? "not_reported"}
          detail={entry.failure_detail}
          dict={dict}
          reasonText={entry.client === "antigravity" && entry.failure === "never_probed" ? agyCopy[lang].neverProbed : null}
        />
      ) : (
        entry.windows.map((window) => {
          const winAgo = window.observed_at == null ? null : plainAgo(now - window.observed_at, lang);
          const winAge = entry.stability ? quotaReadAge(window.observed_at, lang) :
            window.observed_at == null ? null : winAgo == null ? dict.quota.justRead : dict.quota.observedAt(winAgo);
          // 规则 3：进度条下只在窗口读取时间文字与标题不同时显示自己的读取时间，来源名在悬停。
          const status = quotaWindowStatus(window, lang);
          const showWinAge = !!winAge && (entry.stability || winAge !== age || status != null);
          const winSourceKey = window.source ?? entry.source;
          const winSource = winSourceKey ? dict.quota.sources[winSourceKey] ?? null : null;
          const winHelp = showWinAge ? [winSource, winAge].filter(Boolean).join(" · ") : undefined;
          return (
            <div className="data-row" key={window.key} data-quota-window={window.displayState !== undefined ? window.key : undefined}>
              <div className="quota-window-line">
                <WindowLabel window={window} windows={entry.windows} dict={dict} />
                <span className="quota-window-values">
                  {status?.key === "history" ? (
                    <b className="quota-previous">{quotaStabilityCopy(lang).previous} {window.used_percent == null ? "—" : quotaPercent(window.used_percent)}</b>
                  ) : <>
                    <b>{resetEta(window.resets_at, now, dict, window.resets_at_reason)}</b>
                    <strong>{window.used_percent == null ? "—" : quotaPercent(window.used_percent)}</strong>
                  </>}
                </span>
              </div>
              {status?.key === "history" ? null : window.used_percent == null
                ? <div className="bar-track" />
                : <Bar share={window.used_percent} tone={status?.key === "expired" ? "info" : quotaTone(window.used_percent)} />}
              {(status || showWinAge) && (
                <small className="quota-window-meta" data-window-status={status?.key} title={winHelp}
                  aria-label={status ? [status.text, winHelp].filter(Boolean).join(" · ") : winHelp}>
                  {[status?.text, showWinAge ? winAge : null].filter(Boolean).join(" · ")}
                </small>
              )}
            </div>
          );
        })
      )}

      {/* 官方重置次数：与上面的窗口重置是两件事，所以自成一行且另有标题。没有这个值时
          整行不画，不留标签、原因或占位；原因仍在数据与 JSON 里。两端同一规则。 */}
      {entry.reset_allowance?.remaining != null && (
        <div
          className={`quota-allowance${credits.length ? " expandable" : ""}`}
          ref={anchor}
          tabIndex={credits.length ? 0 : undefined}
          role={credits.length ? "button" : undefined}
          aria-expanded={credits.length ? creditsOpen : undefined}
          aria-haspopup={credits.length ? "dialog" : undefined}
          onMouseEnter={showCredits}
          onMouseLeave={hideCredits}
          onFocus={showCredits}
          onBlur={hideCredits}
        >
          <span>{dict.quota.allowance}</span>
          <b>
            {dict.quota.allowanceRemaining(entry.reset_allowance.remaining)}
            {credits.length > 0 && <CaretRight size={11} weight="bold" />}
          </b>
        </div>
      )}

      {/* 本地观察到的重置：第三类语义，永远不与上面两类共用标签 */}
      {entry.observed_reset_at != null && (
        <div className="quota-observed">
          <span>{dict.quota.observedReset}</span>
          <b>{plainAgo(now - entry.observed_reset_at, lang) ?? dict.quota.justRead}</b>
        </div>
      )}

      {!notApplicable && !invalidatedReason && entry.credits_reported && (
        <div className="quota-credits-summary" title={dict.quota.sources[entry.credits_source]}
          role="group" aria-label={`Credits · ${agyCopy[lang].creditsReported} · ${dict.quota.sources[entry.credits_source]}`}>
          <span>Credits</span>
          <b>{agyCopy[lang].creditsReported}</b>
        </div>
      )}

      {planNotice && !nativeEmptyCard && <QuotaMissing label={dict.quota.plan} reason={planNotice} dict={dict} />}

      {!notApplicable && (!entry.stability || entry.attribution_confirmed) && <QuotaIdentity entry={entry} lang={lang} now={now} />}
    </div>
  );
}

// 侧边弹层。锚在触发它的那一行上、面板之外，主面板一行不动，读者可以同时
// 看见「剩 3 次」和它的明细。左右由实际可用空间决定，不写死一侧——菜单栏图标
// 可以在屏幕任意位置，固定朝右会在靠近右缘时把明细推出屏幕。
// 临近到期：剩余不超过三天。
const EXPIRES_SOON = 3 * 86400;

function CreditsFlyout({ entry, lang, now, top, above, arrow, side, onClose, nodeRef }) {
  const dict = useDict(lang);
  const ref = nodeRef;
  useEffect(() => {
    const onDown = (event) => {
      if (!ref.current?.contains(event.target)) onClose();
    };
    const onKey = (event) => {
      if (event.key === "Escape") onClose();
    };
    window.addEventListener("mousedown", onDown);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("mousedown", onDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [onClose]);
  // 覆盖在面板内时不压页脚：下方放不下就翻到触发行上方。
  const [lift, setLift] = useState(null);
  useLayoutEffect(() => {
    setLift(null);
    const footer = ref.current?.parentElement?.querySelector("footer");
    if (side !== "overlay" || !footer) return;
    const height = ref.current.offsetHeight;
    if (top + height > footer.offsetTop - 6 && above - height - 6 >= 8) setLift(above - height - 6);
  }, [side, top, above, entry]);

  const credits = entry.reset_allowance?.credits ?? [];
  return (
    <div
      className={`quota-flyout quota-flyout-${side}`}
      style={{ top: `${lift ?? top}px`, "--arrow-top": `${arrow}px` }}
      ref={ref}
      role="dialog"
      aria-label={`${dict.quota.allowance} · ${dict.clients[entry.client]}`}
    >
      <i className="quota-flyout-arrow" aria-hidden="true" />
      <strong className="quota-flyout-head">
        {dict.quota.allowance} · {dict.clients[entry.client]}
      </strong>
      <ul className="quota-credits">
        {credits.map((credit) => {
          const available = credit.status === "available";
          const soon = available && credit.expires_at - now <= EXPIRES_SOON;
          const status = available ? null : creditStatusLabel(dict.quota.creditStatus, credit.status);
          return (
            <li key={credit.key} className={available ? undefined : "is-spent"}>
              <span>{dict.quota.creditTitles[credit.title] ?? credit.title}</span>
              {/* 可用的写到期倒计时；其余只写状态。未知状态不显示，也不把来源的原始值放到界面上。 */}
              {status ? (
                <b>{status}</b>
              ) : (
                <b className={soon ? "is-soon" : undefined}>{dict.quota.creditExpires(etaText(credit.expires_at, now))}</b>
              )}
              <small>{dict.quota.creditGranted(plainAgo(now - credit.granted_at, lang) ?? dict.quota.justRead)}</small>
            </li>
          );
        })}
      </ul>
    </div>
  );
}

function QuotaPanel({ lang, variant, openCredits, closeCredits, creditsOpenFor, agy, presentation }) {
  const dict = useDict(lang);
  const now = quotaMeta.now;
  const payload = presentation ?? (agy ? agyQuotaPayload(quota("unifiedReal"), agy, now) : quota(variant));
  if (payload.available === false && presentation) {
    return <section className="panel" role="status"><div className="card" data-quota-unavailable><EmptyNote text={quotaUnavailable(lang)} /></div></section>;
  }
  // 提示只出现一次。两张卡各挂一句「去设置里开」，读者会以为是两个开关。
  const readingOff = payload.clients.every((entry) => entry.failure === "probe_disabled");
  return (
    <section className="panel">
      {payload.clients.map((entry) => (
        <QuotaClient
          key={entry.client}
          entry={entry}
          lang={lang}
          now={now}
          openCredits={openCredits}
          closeCredits={closeCredits}
          creditsOpenFor={creditsOpenFor}
        />
      ))}
      {readingOff && <p className="quota-alerts-note">{dict.quota.readingOffHint}</p>}
      {agy && !presentation && !readingOff && <p className="quota-alerts-note" data-agy-manual-policy>{agyCopy[lang].policy}</p>}
    </section>
  );
}

function SignalCards({ lang, state, onSignal }) {
  const dict = useDict(lang);
  return (
    <div className="signal-grid">
      {SIGNALS.map(({ key, Icon, tone }) => (
        <button type="button" key={key} className="signal-card" onClick={() => onSignal(key)}>
          <span>
            <Icon size={14} weight="bold" className={`tone-text-${tone}`} />
            {dict.sessions[key]}
            <CaretRight size={12} />
          </span>
          {state === "pending" ? (
            <strong className="pending-flag">{dict.sessions.pending}</strong>
          ) : (
            <ScaledStatText as="strong" lineKind="signal" size={12} minimumScale={0.7}>{signalSummary(key, lang, state)}</ScaledStatText>
          )}
        </button>
      ))}
    </div>
  );
}

// pending 是可读旧快照缺少工作信号字段的状态；unavailable 留给整份快照不可读。
function signalsFor(state) {
  return state === "pending" ? PENDING_CAPTURE : WORK_SIGNALS;
}

function signalSummary(kind, lang, state) {
  const dict = catalogs[lang];
  const data = signalsFor(state);
  if (kind === "activity") {
    const top = data.activity[0];
    return `${dict.sessions.activityKinds[top.key]} ${formatShare(top.share, lang)}`;
  }
  if (kind === "workflow") {
    return `${dict.sessions.firstEdit} ${spanText(data.workflow.firstEditMinutes)}`;
  }
  return `${formatNumber(data.tooling.calls, lang)} ${data.tooling.calls === 1 ? dict.sessions.toolCallOne : dict.sessions.toolCalls}`;
}

// 一个大类一行，点开露出它的子类。子类只在这一层出现：概览行始终是四个，
// 面板宽度是固定的 280pt，八个并列的类别在那个宽度里读不成。
function ActivityRow({ item, lang, money, expanded, onToggle }) {
  const dict = useDict(lang);
  return (
    <>
      <button
        type="button"
        className={`activity-row${expanded ? " is-open" : ""}`}
        aria-expanded={expanded}
        onClick={onToggle}
      >
        <CaretRight size={11} className="activity-caret" />
        <Row
          label={dict.sessions.activityKinds[item.key]}
          value={moneyText(item.cost, moneyStatus(money, "all"), lang)}
          share={item.share}
          tone={item.tone}
          lang={lang}
        />
      </button>
      {expanded && (
        <div className="activity-sub">
          {item.sub.map((child) => (
            <div className="list-row" key={child.key}>
              <b>{dict.sessions.subKinds[child.key]}</b>
              <small>{formatShare(child.share, lang)}</small>
              <strong>{moneyText(child.cost, moneyStatus(money, "all"), lang)}</strong>
            </div>
          ))}
        </div>
      )}
    </>
  );
}

function SignalDetail({ kind, lang, state, money, onBack }) {
  const dict = useDict(lang);
  const { Icon, tone } = SIGNALS.find((item) => item.key === kind);
  const data = signalsFor(state);
  const pending = state === "pending";
  const [open, setOpen] = useState(null);
  return (
    <section className="panel">
      <div className="detail-head">
        <button type="button" onClick={onBack}>
          <CaretLeft size={14} />
          {dict.sessions.back}
        </button>
        <span>
          <Icon size={15} weight="bold" className={`tone-text-${tone}`} />
          {dict.sessions[kind]}
        </span>
      </div>
      {pending && (
        <div className="pending-banner">
          <Warning size={14} weight="fill" />
          <span>{dict.sessions.pendingHint}</span>
        </div>
      )}
      {kind === "activity" && (
        <div className="card">
          {data.activity.map((item) =>
            item.sub ? (
              <ActivityRow
                key={item.key}
                item={item}
                lang={lang}
                money={money}
                expanded={open === item.key}
                onToggle={() => setOpen(open === item.key ? null : item.key)}
              />
            ) : (
              <Row
                key={item.key}
                label={dict.sessions.activityKinds[item.key]}
                value={moneyText(item.cost, moneyStatus(money, "all"), lang)}
                share={item.share}
                tone={item.tone}
                lang={lang}
              />
            ),
          )}
        </div>
      )}
      {kind === "workflow" && (
        <>
          <div className="metric-grid">
            {[
              { label: dict.sessions.firstEdit, value: spanText(data.workflow.firstEditMinutes), note: dict.sessions.median },
              { label: dict.sessions.filesTouched, value: formatNumber(data.workflow.filesTouched, lang) },
              { label: dict.sessions.retries, value: formatNumber(data.workflow.retries, lang), note: dict.sessions.retriesNote },
              { label: dict.sessions.editsPerSession, value: formatNumber(data.workflow.editsPerSession, lang) },
            ].map((item) => (
              <div key={item.label}>
                <span>{item.label}</span>
                <strong>{item.value}</strong>
                {item.note && <small>{item.note}</small>}
              </div>
            ))}
          </div>
          <div className="inline-row">
            <span>{dict.sessions.topFile}</span>
            <strong>
              {data.workflow.topFile} ×{data.workflow.topFileCount}
            </strong>
          </div>
        </>
      )}
      {kind === "tooling" && (
        <>
          <div className="card">
            {data.tooling.rows.map((item) => (
              <div className="list-row" key={item.key}>
                <b>{dict.sessions.toolKinds[item.key]}</b>
                <small>
                  {formatNumber(item.calls, lang)} {item.calls === 1 ? dict.sessions.toolCallOne : dict.sessions.toolCalls}
                </small>
                <strong>{formatShare(item.share, lang)}</strong>
              </div>
            ))}
            {data.tooling.rows.length === 0 && <EmptyNote text={dict.sessions.pendingHint} />}
          </div>
          <div className="inline-row">
            <span>{dict.sessions.topServer}</span>
            <strong>
              {data.tooling.topServer} · {formatNumber(data.tooling.topServerCalls, lang)}
            </strong>
          </div>
        </>
      )}
    </section>
  );
}

// D6：标记只是指针，解释在面板体里。四个面板各自换成归因后的不可用行，
// 而不是整屏接管——整屏接管是 unavailable 态（连快照都没有）的处理。
function SchemaPanel({ lang, label }) {
  const dict = useDict(lang);
  return (
    <section className="panel">
      <div className="card">
        <div className="domain-missing">
          <WarningCircle size={20} />
          <strong>{dict.status.schemaSignalSectionUnavailable}</strong>
          <small>{label}</small>
        </div>
      </div>
    </section>
  );
}

/* ------------------------------------------------------------------ 节律块 */

function RhythmBlock({ lang, state, money }) {
  const dict = useDict(lang);
  const data = rhythm.all; // 固定近 30 天全部客户端，不受上方筛选影响
  const peak = data.cells.reduce((best, cell) => cell.intensity > best.intensity ? cell : best, data.cells[0]);
  const [hover, setHover] = useState(null);
  const calendar = useMemo(() => scope("all", "30d").daily, []);
  const maxDaily = Math.max(...calendar.map((item) => item.totals.tokens), 1);
  const level = (value) => (value <= 0 ? 0 : Math.min(5, Math.max(1, Math.ceil((value / maxDaily) * 5))));

  if (state === "unavailable" || SCHEMA_STATES.includes(state)) return null;

  return (
    <section className="rhythm" aria-labelledby="rhythm-title">
      <div className="rhythm-head">
        <h2 id="rhythm-title">
          <ClockCounterClockwise size={15} weight="bold" />
          {dict.rhythm.title}
        </h2>
        <Hint id="rhythm" className="rhythm-scope" label={dict.rhythm.window} lines={[dict.rhythm.scope]}>
          {dict.rhythm.window}
        </Hint>
      </div>
      <StatGrid
        testId="rhythm-summary"
        fitLast={lang === "en"}
        items={[
          { id: "active", label: dict.rhythm.active, value: `${data.activeDays} / 30`, tone: "accent", hint: [dict.rhythm.activeHint(data.activeDays)] },
          { id: "busiest", label: dict.rhythm.busiest, value: dict.rhythm.weekdays[data.busiestDay], hint: [dict.rhythm.mostTokens(dict.rhythm.weekdays[data.busiestDay])] },
          { id: "quietest", label: dict.rhythm.quietest, value: dict.rhythm.weekdays[data.quietestDay], hint: [dict.rhythm.leastTokens(dict.rhythm.weekdays[data.quietestDay])] },
          { id: "peak-window", label: dict.rhythm.peak, value: formatHourWindow(peak.hour, lang), hint: [dict.rhythm.mostTokens(`${dict.rhythm.weekdays[peak.weekday]} ${formatHourWindow(peak.hour, lang)}`)] },
        ]}
      />

      <RhythmCard id="hour-of-week" title={dict.rhythm.hourOfWeek} note={hover ? `${dict.rhythm.weekdays[hover.weekday]} ${formatHourRange(hover.hour, hover.hour + 1)}` : ""} dict={dict}>
      <div className="hour-axis" aria-hidden="true">
        {["00", "06", "12", "18", "24"].map((mark) => (
          <span key={mark}>{mark}</span>
        ))}
      </div>
      <div className="heat" onMouseLeave={() => setHover(null)}>
        {[1, 2, 3, 4, 5, 6, 0].map((weekday) => (
          <div className="heat-row" key={weekday}>
            <span>{dict.rhythm.weekdaysShort[weekday]}</span>
            <div>
              {data.cells
                .filter((cell) => cell.weekday === weekday)
                .map((cell) => (
                  <i
                    key={cell.hour}
                    className={`level-${cell.intensity}`}
                    onMouseEnter={() => setHover(cell)}
                    title={`${dict.rhythm.weekdays[weekday]} ${formatHourRange(cell.hour, cell.hour + 1)}`}
                  />
                ))}
            </div>
          </div>
        ))}
      </div>

      </RhythmCard>
      <RhythmCard id="calendar" title={dict.rhythm.calendar} dict={dict}>
      <div className="calendar" aria-label={dict.rhythm.calendar}>
        {calendar.map((item) => (
          <i
            key={item.iso}
            className={`level-${level(item.totals.tokens)}`}
            title={`${formatWeekdayDate(item.date, lang)} · ${moneyText(item.value, item.value === 0 ? "exact" : moneyStatus(money, "all"), lang)}`}
          />
        ))}
      </div>
      </RhythmCard>

      <StatGrid
        items={[
          { label: dict.rhythm.streak, value: dict.rhythm.days(data.longestStreak) },
          { label: dict.rhythm.lateNight, value: formatShare(data.lateNightShare, lang) },
          { label: dict.rhythm.weekend, value: formatShare(data.weekendShare, lang) },
        ]}
      />
    </section>
  );
}

// 节律图各自一层外框，可折叠，带自己的图例。
function RhythmCard({ id, title, note, dict, children }) {
  const [open, setOpen] = useState(true);
  return (
    <div className="card rhythm-card" data-rhythm={id}>
      <button type="button" className="rhythm-toggle" aria-expanded={open} onClick={() => setOpen((value) => !value)}>
        <span>{title}</span>
        <small>{note}</small>
        {open ? <CaretDown size={11} /> : <CaretRight size={11} />}
      </button>
      {open && (
        <>
          {children}
          <Legend dict={dict} />
        </>
      )}
    </div>
  );
}

function Legend({ dict }) {
  return (
    <div className="legend" aria-hidden="true">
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

/* ------------------------------------------------------- 状态条 / 服务商 / 弹窗 */

const TRANSIENT_HEALTH = HEALTH_DOT_ONLY;

// 提示条只在需要用户处理时出现；警告与正在进行的操作只在健康详情里，页脚图标带一个小点。
// 提示条统一放在内容区顶部：它是内容的一部分，跟着内容滚，
// 既不像浮层那样压住下面的数据，也不去挤已经很窄的 footer。
function Notices({ lang, state, healthRecovery, refreshIssue, onOpenHealth }) {
  const dict = useDict(lang);
  const schema = SCHEMA_STATES.includes(state);
  const health = healthOf(state, healthRecovery);
  const failing = health.checks.filter((check) => check.status !== "ok");
  const rows = [];
  if (state === "unavailable" && refreshIssue !== "firstFailure") rows.push({ key: "unreadable", tone: "bad", text: dict.status.unreadable });
  if (refreshIssue === "retainedFailure") rows.push({ key: "refresh", tone: "bad", text: dict.status.refreshRetained, announce: false });
  if (refreshIssue === "storageFailure") rows.push({ key: "storage", tone: "warn", text: dict.status.storageFailed, announce: false });
  if (refreshIssue === "firstFailure") rows.push({ key: "first-refresh", tone: "bad", text: dict.status.firstRefreshFailed, announce: false });
  // 刷新不上的快照没法断言这个条件此刻还成立，只能断言取快照时成立，所以它排在因由前面。
  if (state === "schemaStacked") rows.push({ key: "offline", tone: "bad", text: dict.status.offline });
  // 因由排在症状前面，而症状不再单独成行：partial 说的是这一条已经解释过的事。
  if (schema) {
    rows.push({ key: "schema", tone: "bad", text: dict.status.schemaSignalNotice, action: onOpenHealth });
  }
  if (healthRecovery !== "baseline") {
    const scenarios = healthRecovery === "combined" ? ["stateLive", "extensionStale"] : [healthRecovery];
    for (const scenario of scenarios) {
      // 正在运行的扫描或状态操作会自己结束，不是要用户处理的问题。
      if (TRANSIENT_HEALTH.includes(scenario)) continue;
      rows.push({
        key: `health-recovery.${scenario}`,
        tone: scenario === "syncIncomplete" ? "bad" : "warn",
        text: dict.status.healthRecoveryNotices[scenario],
        action: onOpenHealth,
      });
    }
  }
  // 计数条只在还有别的东西可数时才是信息：problems === 1 时它说的正是上面那一行。
  const countIsRedundant = schema && failing.length <= 1;
  const failed = failing.filter((check) => check.status === "failed");
  if ((schema ? failing : failed).length > 0 && state !== "unavailable" && !countIsRedundant && healthRecovery === "baseline") {
    rows.push({
      key: "health",
      tone: "bad",
      text: schema
        ? dict.status.healthProblem(failing.length)
        : dict.status.healthFailed(dict.status.checks[failed[0].name] ?? dict.status.checks.other, failed.length),
      action: onOpenHealth,
    });
  }
  // 独立会话库不可读不是核心库版本超前的后果；URL 开关覆盖两者并存的标本。
  if (schema && new URLSearchParams(window.location.search).get("sessions") === "unavailable") {
    rows.push({ key: "sessions_unavailable", tone: "warn", text: dict.status.warningSessionsUnavailable });
  }
  if (rows.length === 0) return null;
  return (
    <div className="notices">
      {rows.map((row) =>
        row.action ? (
          <button type="button" key={row.key} className={`notice tone-${row.tone}`} onClick={row.action}>
            <Warning size={13} weight="fill" />
            <span>{row.text}</span>
            <CaretRight size={12} />
          </button>
        ) : (
          <div key={row.key} className={`notice tone-${row.tone}`} role={row.announce === false ? undefined : "status"}>
            <WarningCircle size={13} weight="fill" />
            <span>{row.text}</span>
          </div>
        ),
      )}
    </div>
  );
}

// 健康详情做成二级页面，和工作信号详情同一套模式：
// 展开式的行内列表要么挡住内容，要么把 footer 顶变形，这里两个问题都不存在。
function recoveryDetail(check, dict) {
  const key = check.code === "lock_live" ? `${check.resource}Live` : check.code;
  const named = dict.status.healthNamedDetails?.[check.name];
  if (typeof named === "function") return named(check);
  const details = dict.status.healthRecoveryDetails;
  const detail = details[`${key}:${check.reason}`] ?? details[key] ?? null;
  return typeof detail === "function" ? detail(check) : detail;
}

function HealthCopyAction({ check, detail, dict }) {
  const [copied, setCopied] = useState(false);
  const command = check.recovery_command ?? check.diagnostic_command ?? null;
  const copyValue = check.copy_kind === "manual_prerequisite" ? detail?.manual : command;
  if (!copyValue) return null;
  const label = check.copy_kind === "manual_prerequisite"
    ? dict.status.copySafetySteps
    : check.action_kind === "synchronize_inventory"
      ? dict.status.copySyncCommand
      : check.action_kind === "update_prices"
        ? dict.status.copyUpdateCommand
        : dict.status.copyDiagnosticCommand;
  const copy = async () => {
    await navigator.clipboard?.writeText(copyValue);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1600);
  };
  return (
    <div className="health-copy-action" data-action-kind={check.action_kind ?? "none"}>
      {command && <code>{command}</code>}
      <button type="button" onClick={copy}>{label}</button>
      <span role="status" aria-live="polite">{copied ? dict.status.copied : ""}</span>
    </div>
  );
}

// 与原生 HealthDetailModel.listSections 同一规则（cli-design.md「Health lists issues first and folds
// passed checks behind one "N checks passed" row」）：未通过的检查在前、各自保持 doctor 次序；
// 价目表时效即使正常，带失败段时也留在外面；价格目录与价目表时效始终相邻。其余收进折叠行。
function healthListSections(checks, dict) {
  const problem = (check) => check.status !== "ok";
  const ordered = [...checks.filter(problem), ...checks.filter((check) => !problem(check))];
  const opens = (check) => problem(check) || (check.name === "price_freshness" && !!recoveryDetail(check, dict)?.failure);
  const visible = ordered.filter(opens);
  const folded = ordered.filter((check) => !opens(check));
  const catalog = ordered.find((check) => check.name === "prices");
  const age = ordered.find((check) => check.name === "price_freshness");
  if (!catalog || !age) return { visible, folded };
  const pair = [catalog, age];
  const keepTogether = (group) => {
    const first = group.findIndex((check) => pair.includes(check));
    if (first < 0) return group;
    const rest = group.filter((check) => !pair.includes(check));
    return [...rest.slice(0, first), ...pair, ...rest.slice(first)];
  };
  return opens(catalog) || opens(age)
    ? { visible: keepTogether(visible), folded: folded.filter((check) => !pair.includes(check)) }
    : { visible, folded: keepTogether(folded) };
}

function HealthDetail({ lang, state, healthRecovery, onBack }) {
  const dict = useDict(lang);
  const health = healthOf(state, healthRecovery);
  const [showsPassed, setShowsPassed] = useState(false);
  const { visible, folded } = healthListSections(health.checks, dict);
  // 2026-12-14 裁定：只在有检查未通过时显示标题前的警告图标（与页脚小点同一判定）。
  const hasProblem = health.checks.some((check) => check.status !== "ok");
  return (
    <section className="panel">
      <div className="detail-head">
        <button type="button" onClick={onBack}>
          <CaretLeft size={14} />
          {dict.sessions.back}
        </button>
        <span>
          {hasProblem && <Warning size={15} weight="fill" className="tone-text-warn" />}
          {dict.status.healthTitle}
        </span>
      </div>
      <div className="card">
        {visible.map((check) => <HealthCheckRow key={JSON.stringify([check.name, check.code, check.resource, check.reason])} check={check} dict={dict} />)}
        {folded.length > 0 && (
          <>
            <button
              type="button"
              className="list-row health-fold"
              aria-expanded={showsPassed}
              aria-controls="health-folded-checks"
              onClick={() => setShowsPassed((value) => !value)}
            >
              <span>{dict.status.healthPassed(folded.length)}</span>
              <small />
              <strong>{showsPassed ? <CaretDown size={11} /> : <CaretRight size={11} />}</strong>
            </button>
            <div id="health-folded-checks" className="health-folded" hidden={!showsPassed}>
              {folded.map((check) => <HealthCheckRow key={JSON.stringify([check.name, check.code, check.resource, check.reason])} check={check} dict={dict} />)}
            </div>
          </>
        )}
      </div>
      <p className="detail-note">{dict.status.healthNote}</p>
    </section>
  );
}

function HealthCheckRow({ check, dict }) {
  const detail = recoveryDetail(check, dict);
  const reason = detail?.location ?? dict.status.healthReasonLabels[check.reason];
  // Catalog age, schema version, and dropped Hook deliveries are already spelled out below.
  const count = check.count > 0 && check.name !== "price_freshness"
    && !["schema_ahead", "hook_deliveries_dropped"].includes(check.code) ? check.count : null;
  const expanded = check.code === "schema_ahead" || check.code === "hook_deliveries_dropped" || !!detail;
  return (
    <div className={`list-row${expanded ? " expanded" : ""}`} data-health-code={check.code ?? "ok"}>
      <span className="health-check-name">
        <b>{dict.status.checks[check.name] ?? dict.status.checks.other}</b>
        {count !== null && <span className="health-check-count">{count}</span>}
      </span>
      <small />
      <strong className={check.status === "failed" ? "tone-text-bad" : check.status === "warning" ? "tone-text-warn" : "tone-text-good"}>
        {dict.status.checkStatus[check.status]}
      </strong>
      {/* 两行都是散文：这一条没有可运行的命令，所以既不等宽也没有复制按钮。 */}
      {check.code === "schema_ahead" && (
        <div className="row-detail">
          <p>{dict.status.schemaSignalCause(check.count, check.supported_count)}</p>
          <p>{dict.status.schemaSignalRecovery}</p>
        </div>
      )}
      {/* 丢弃计数是这一条唯一的信息量，不给它因由行就只剩一个没有解释的警告。
          同样没有可运行的命令，所以只有一行、没有复制按钮。 */}
      {check.code === "hook_deliveries_dropped" && (
        <div className="row-detail">
          <p>{dict.status.schemaSignalHookDropped(check.count)}</p>
        </div>
      )}
      {detail && (
        <div className="row-detail health-recovery-detail">
          {reason && <p className="health-check-reason">{reason}</p>}
          <p>{detail.cause}</p>
          {detail.failure && <p data-health-failure>{detail.failure}</p>}
          {detail.next && <p>{detail.next}</p>}
          {detail.effect && <p>{detail.effect}</p>}
          {detail.manual && <p><strong>{dict.status.manualPrerequisite}</strong> {detail.manual}</p>}
          <HealthCopyAction check={check} detail={detail} dict={dict} />
        </div>
      )}
    </div>
  );
}

function initialParam(name, values, fallback) {
  const value = typeof window === "undefined" ? null : new URLSearchParams(window.location.search).get(name);
  return values.includes(value) ? value : fallback;
}

export function Popover(props) {
  return props.providerSwitch ? <PopoverSurface {...props} /> : <StandalonePopover {...props} />;
}

function StandalonePopover(props) {
  const providerSwitch = useProviderSwitchSession();
  return <PopoverSurface {...props} providerSwitch={providerSwitch} />;
}

export const POPOVER_WIDTH = "420";

function PopoverSurface({
  lang, state = "normal", quotaState = "normal", money = "normal", initialTab = null,
  refreshScenario = "idle", healthRecovery = "baseline", embedded = false,
  scan = null, serving = null, onClientChange, auxScenario = null, auxDefaultPreference = null,
  agy = null, providerSwitch, quotaPresentation = null,
}) {
  const dict = useDict(lang);
  const width = POPOVER_WIDTH;
  const schema = SCHEMA_STATES.includes(state);
  const clients = agy ? ["all", ...QUOTA_CLIENT_ORDER] : ["all", "codex", "claude"];
  const [client, setClientState] = useState(() => initialParam("client", clients, "all"));
  const [agyQuota, setAgyQuota] = useState(agy);
  const setClient = (value) => {
    setClientState(value);
    onClientChange?.(value);
  };
  const [period, setPeriod] = useState(() => initialParam("period", ["today", "7d", "30d"], "today"));
  // ?tab= 与 ?signal= 让每个面板都能直接链接过去，评审时不必一路点过来
  const params = typeof window === "undefined" ? null : new URLSearchParams(window.location.search);
  const [auxSelection, setAuxSelection] = useState(() => ({
    scope: auxDefaultPreference && !auxDefaultPreference.confirmed ? null : ['loading','failed'].includes(auxScenario) ? 'work' : auxDefaultPreference?.value || (['work','auxiliary','all'].includes(params?.get('auxDefault')) ? params.get('auxDefault') : 'work'),
    scenario: auxScenario,
  }));
  const auxScope = auxSelection.scope;
  const auxDefaultUnavailable = auxScenario === 'defaultUnknown' || (auxDefaultPreference !== null && !auxDefaultPreference.confirmed);
  useEffect(() => {
    if (auxDefaultPreference !== null) setAuxSelection(current => ({...current,
      scope: !auxDefaultPreference.confirmed ? null : current.scope ?? auxDefaultPreference.value,
    }));
  }, [auxDefaultPreference?.confirmed, auxDefaultPreference?.value]);
  const setAuxScope = scope => setAuxSelection(current => ({...current, scope}));
  useEffect(() => {
    setAuxSelection(current => ({scope: auxDefaultPreference && !auxDefaultPreference.confirmed ? null : ['loading','failed'].includes(auxScenario) ? 'work' : current.scope, scenario: auxScenario}));
  }, [auxScenario]);
  const [tab, setTab] = useState(() => {
    const value = params?.get("tab") ?? initialTab;
    return TABS.some((item) => item.key === value) ? value : TABS[0].key;
  });
  const [signal, setSignal] = useState(() => {
    const value = params?.get("signal");
    return ["activity", "workflow", "tooling"].includes(value) ? value : null;
  });
  // 额度状态由舞台上方独立开关传入；它与 usage 的 state 正交。
  const quotaVariant = quotaState;
  const visibleTabs = quotaVariant === "readingOff" ? TABS.filter((item) => item.key !== "quota") : TABS;
  const presentedTab = quotaVariant === "readingOff" && tab === "quota" ? "usage" : tab;
  const { state: providerState, dispatch: providerDispatch, scenario: providerScenario } = providerSwitch;
  const providerOperation = providerState.operation;
  const providerWriting = providerOperation.kind === "inFlight";
  const providerReading = providerState.readback?.kind === "waiting";
  const providerReadFailed = providerState.readback?.kind === "failed";
  const providerRoutes = schema ? [] : providerReadRoutes(
    providerScenario === "no-routes" ? [] : quota(quotaVariant).routes ?? PROVIDER.routes, providerState.overrides);
  const providerOptions = schema || providerScenario === "no-candidates" ? [] : providerScenario === "only-unavailable"
    ? PROVIDER.options.filter((item) => !item.ready) : PROVIDER.options;
  const initialRefresh = refreshPresentation(refreshScenario, state);
  const [refreshStatus, setRefreshStatus] = useState(initialRefresh.status);
  const [refreshIssue, setRefreshIssue] = useState(initialRefresh.issue);
  const [ageMinutes, setAgeMinutes] = useState(initialRefresh.age);
  const [pickerClient, setPickerClient] = useState(() => providerOperation.target?.client ?? (providerReadFailed ? "codex" : null));
  const [pending, setPending] = useState(null);
  const pickerEntry = useRef(null);
  const savedUsageScroll = useRef(null);
  const [healthOpen, setHealthOpen] = useState(false);
  // 弹层锚在面板坐标系里：卡片在可滚动区内，滚动后它的 offsetTop 会变，
  // 所以位置在打开的那一刻用两个 rect 相减算出来，不缓存卡片的布局位置。
  const [creditsFlyout, setCreditsFlyout] = useState(null);
  const rootRef = useRef(null);
  const hintLayer = useHintLayer(rootRef);
  // 关闭要延后一拍，因为「离开触发行」和「进入明细」是两个先后到达的事件：
  // 立刻关闭会在指针还在 10px 间隙里时把明细卸载掉，用户永远够不到它。
  // 进入明细会取消这次关闭，此后只要指针还在明细上就不再有计时器——
  // 阅读期间不会被任何超时打断，这不是"把定时器调长一点"。
  const creditsHold = useRef(null);
  const creditsNode = useRef(null);
  const cancelCreditsClose = useCallback(() => {
    window.clearTimeout(creditsHold.current);
    creditsHold.current = null;
  }, []);
  const closeCreditsSoon = useCallback(() => {
    window.clearTimeout(creditsHold.current);
    creditsHold.current = window.setTimeout(() => setCreditsFlyout(null), CREDITS_CLOSE_GRACE);
  }, []);
  const openCredits = useCallback((entry, anchorNode) => {
    window.clearTimeout(creditsHold.current);
    creditsHold.current = null;
    if (!entry || !anchorNode || !rootRef.current) {
      setCreditsFlyout(null);
      return;
    }
    const rootBox = rootRef.current.getBoundingClientRect();
    const anchorBox = anchorNode.getBoundingClientRect();
    // 左右由实际可用空间决定：菜单栏图标可能贴着屏幕右缘，固定朝右会把明细
    // 推出可视区。右侧放不下就朝左，两侧都放不下才盖在面板内侧。
    const room = FLYOUT_WIDTH + FLYOUT_GAP;
    const side =
      rootBox.right + room <= window.innerWidth
        ? "right"
        : rootBox.left - room >= 0
          ? "left"
          : "overlay";
    // 明细标题行约 38，箭头对准触发行中线；覆盖在面板内时排在触发行下方并与卡片同宽。
    const middle = anchorBox.top - rootBox.top + anchorBox.height / 2;
    const top = side === "overlay" ? anchorBox.bottom - rootBox.top + 6 : Math.max(8, middle - 30);
    setCreditsFlyout({ client: entry.client, entry, anchorNode, side, top, above: anchorBox.top - rootBox.top, arrow: middle - top });
  }, []);
  const attempts = useRef(0);
  const timer = useRef(null);

  useEffect(
    () => () => {
      window.clearTimeout(timer.current);
      window.clearTimeout(creditsHold.current);
    },
    [],
  );

  useEffect(() => {
    const next = refreshPresentation(refreshScenario, state);
    setRefreshStatus(next.status);
    setRefreshIssue(next.issue);
    setAgeMinutes(next.age);
    attempts.current = ["failed", "storageFailed", "firstFailure"].includes(refreshScenario) ? 1 : 0;
  }, [refreshScenario, state]);

  // 弹层锚在某一次布局中的按钮上；切额度状态、切宽度或滚动后那个坐标都失效。
  // 与其让明细漂在旧位置，直接关闭，下一次打开再从当前 rect 计算。
  useEffect(() => {
    setCreditsFlyout(null);
  }, [quotaVariant, width]);

  // 明细打开期间，唯一的判据是指针到底在不在「触发行 + 通路 + 明细」里。
  // 之前靠 mouseleave/mouseenter 配一个宽限：那只在指针一口气跨过去时成立，
  // 慢慢挪或者在通路里停一下，宽限就先到期了。位置是可以直接问的，不必猜。
  useEffect(() => {
    if (!creditsFlyout) return undefined;
    const onMove = (event) => {
      const trigger = creditsFlyout.anchorNode?.getBoundingClientRect();
      const flyout = creditsNode.current?.getBoundingClientRect();
      if (!trigger || !flyout) return;
      if (withinCreditsRegion(event.clientX, event.clientY, trigger, flyout)) {
        cancelCreditsClose();
      } else {
        closeCreditsSoon();
      }
    };
    // 指针整个移出窗口时不再有 mousemove，单靠上面那条判据会一直开着。
    const onOut = (event) => {
      if (!event.relatedTarget) closeCreditsSoon();
    };
    window.addEventListener("mousemove", onMove);
    document.addEventListener("mouseout", onOut);
    return () => {
      window.removeEventListener("mousemove", onMove);
      document.removeEventListener("mouseout", onOut);
    };
  }, [creditsFlyout, cancelCreditsClose, closeCreditsSoon]);

  const view = useMemo(() => caseView(money, client, period), [money, client, period]);
  const caseTotals = sessionCaseTotals(client, period, auxSelection.scenario);
  const unavailable = state === "unavailable" || refreshIssue === "firstFailure";
  const mixed = serving?.phase === "mixed";
  const missingHistory = serving?.missingHistory.includes(period);
  const missingPeriod = (serving?.phase === "midnight" && period === "today") || missingHistory;
  const historyScan = !schema && !unavailable ? serving?.historyScan : null;
  const preparingHistoryDate = missingHistory && historyScan;
  const preparingUsage = historyScan && serving.usagePreparing;
  const preparingDate = preparingHistoryDate || preparingUsage;
  const effectiveState = unavailable ? "unavailable" : state;
  const emptyUsageClient = serving?.emptyUsageClient === client;
  const missingUsageDomain = view.breakdown.missing || emptyUsageClient;
  const unreadableUsage = unavailable && new URLSearchParams(window.location.search).get("usageUnreadable") === "1";
  const noData = unavailable || schema || missingPeriod || missingUsageDomain || preparingUsage;
  const sessionScopeUnavailable = auxDefaultUnavailable || auxScope === null;
  const historyPanelPreparing = (key) => preparingDate && key !== "quota"
    && (!emptyUsageClient || serving.missingHistory.length === 2)
    && (key === "sessions" ? !sessionScopeUnavailable : !view.breakdown.missing);

  const refresh = useCallback((manualAgy = false) => {
    if (providerWriting || providerReading) return;
    if (scan) {
      if (!scan.active) scan.restart();
      return;
    }
    if (refreshStatus === "refreshing") return;
    window.clearTimeout(timer.current);
    attempts.current += 1;
    setRefreshStatus("refreshing");
    setRefreshIssue(null);
    timer.current = window.setTimeout(() => {
      if (manualAgy === true && ["never_probed", "retained", "parse_failed", "confirmed", "context_changed"].includes(agyQuota)) {
        setAgyQuota("unconfirmed");
      }
      if (attempts.current === 1) {
        setRefreshStatus("failed");
        setRefreshIssue(unavailable ? "firstFailure" : "retainedFailure");
        return;
      }
      setRefreshStatus("success");
      setRefreshIssue(null);
      setAgeMinutes(0);
      timer.current = window.setTimeout(() => setRefreshStatus("idle"), 1600);
    }, 1100);
  }, [scan, refreshStatus, unavailable, providerWriting, providerReading, agyQuota]);

  function returnFromPicker() {
    setPending(null);
    setPickerClient(null);
    pickerEntry.current?.focus();
  }

  function togglePicker() {
    if (pickerClient !== null) {
      returnFromPicker();
    } else {
      savedUsageScroll.current = rootRef.current?.querySelector(".scroll")?.scrollTop ?? 0;
      hintLayer.hide();
      setCreditsFlyout(null);
      setPickerClient(providerOperation.target?.client ?? (pickerClients.includes(client) ? client : "codex"));
    }
  }

  useLayoutEffect(() => {
    if (pickerClient !== null || savedUsageScroll.current === null) return;
    const scroll = rootRef.current?.querySelector(".scroll");
    if (scroll) scroll.scrollTop = savedUsageScroll.current;
    savedUsageScroll.current = null;
  }, [pickerClient]);

  useEffect(() => {
    const onKey = (event) => {
      if (event.defaultPrevented || event.isComposing) return;
      if (event.key === "Escape" && pickerClient === null && signal) setSignal(null);
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "r") {
        event.preventDefault();
        if (!providerWriting && !providerReading) {
          if (serving) serving.requestRefresh();
          else refresh();
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [pickerClient, signal, refresh, serving, providerWriting, providerReading]);

  const heroCost = noData ? null : state === "empty" ? 0 : view.totals.cost;
  const heroStatus = noData ? "none" : state === "empty" ? "exact" : view.status;
  const healthChecks = healthOf(state, healthRecovery).checks;
  const healthTone = healthChecks.some((check) => check.status === "failed")
    ? "bad"
    : healthChecks.some((check) => check.status !== "ok")
      ? "warn"
      : null;
  const pickerDisabled = (unavailable && !schema) || ["inFlight", "failed", "indeterminate"].includes(providerOperation.kind);
  const entry = (loading = false) => (
    <button type="button" ref={pickerEntry} className="provider-switch-entry" data-provider-switch-entry
      disabled={loading || pickerDisabled} aria-expanded={pickerClient !== null} aria-label={dict.picker.title}
      title={loading || unavailable ? dict.picker.noRoute : dict.picker.title} onClick={togglePicker}>
      <ArrowsLeftRight size={14} aria-hidden="true" />{dict.picker.entry}
    </button>
  );

  const visibleRefreshStatus = serving && !schema ? (serving.phase === "failed" ? "failed" : serving.active ? "refreshing" : "idle") : scan ? (scan.active ? "refreshing" : scan.phase === "completed" ? "success" : "idle") : refreshStatus;
  const refreshAnnouncement =
    refreshIssue === "retainedFailure"
      ? dict.status.refreshRetained
      : refreshIssue === "storageFailure"
        ? dict.status.storageFailed
        : refreshIssue === "firstFailure"
          ? dict.status.firstRefreshFailed
          : visibleRefreshStatus === "refreshing"
            ? dict.refreshing
            : visibleRefreshStatus === "success"
              ? dict.updated
              : "";
  if (scan && !scan.hasSnapshot) return <ScanEmptyPopover scan={scan} lang={lang} width={width} headerAction={entry(true)} />;
  if (serving && !serving.hasSnapshot && !schema) return <ServingEmptyPopover serving={serving} lang={lang} width={width} headerAction={entry(true)} />;

  return (
    <HintProvider value={hintLayer}>
    <section
      ref={rootRef}
      data-testid="menubar-popover"
      data-agy={agy ?? undefined}
      data-scan-enabled={scan ? "true" : undefined}
      data-scan-snapshot={scan ? (scan.published ? "new" : "previous") : undefined}
      data-serving-snapshot={serving ? (serving.phase === "memory" ? "current" : "retained") : undefined}
      className={`popover${embedded ? " embedded" : ""}${
        creditsFlyout ? " flyout-open" : ""
      }`}
      style={{ "--popover-w": `${width}px` }}
      data-width={width}
      data-health-scenario={healthRecovery}
      aria-label={dict.app}
    >
      {creditsFlyout && (
        <CreditsFlyout
          side={creditsFlyout.side}
          entry={creditsFlyout.entry}
          lang={lang}
          now={quotaMeta.now}
          top={creditsFlyout.top}
          above={creditsFlyout.above}
          arrow={creditsFlyout.arrow}
          onClose={() => {
            cancelCreditsClose();
            setCreditsFlyout(null);
          }}
          nodeRef={creditsNode}
        />
      )}
      <header>
        <div className="brand">
          <img src="/agentdeck-ad.png" alt="" width={22} height={22} />
          <strong>{dict.app}</strong>
        </div>
        <div className="header-right">
          {!unavailable && !preparingUsage && (
            <span className="freshness">
              {visibleRefreshStatus === "success" ? dict.status.justNow : freshnessText(serving?.ageMinutes ?? ageMinutes, lang)}
            </span>
          )}
          {entry()}
          <button
            type="button"
            className={`refresh${visibleRefreshStatus === "failed" ? " failed" : ""}`}
            onClick={agy ? () => refresh(true) : serving ? serving.requestRefresh : refresh}
            disabled={providerWriting || providerReading}
            aria-disabled={providerWriting || providerReading || (scan ? scan.active : visibleRefreshStatus === "refreshing")}
            aria-label={agy ? agyCopy[lang].manual : visibleRefreshStatus === "failed" ? dict.refreshRetryLabel : `${dict.refresh} ⌘R`}
            title={agy ? agyCopy[lang].manualHelp : undefined}
          >
            {visibleRefreshStatus === "failed" ? (
              <WarningCircle size={14} weight="fill" />
            ) : visibleRefreshStatus === "refreshing" ? (
              <SpinnerGap size={15} className="spin" />
            ) : visibleRefreshStatus === "success" ? (
              <Check size={15} weight="bold" />
            ) : (
              <ArrowClockwise size={15} />
            )}
            {visibleRefreshStatus === "failed" && <span>{dict.retry}</span>}
          </button>
        </div>
        {!scan && !serving && (
          <span className="visually-hidden" role="status" aria-live="polite" aria-atomic="true">
            {refreshAnnouncement}
          </span>
        )}
      </header>

      {historyScan && <>
        <ServingStatus serving={serving} lang={lang} period={period} quiet />
        <HistoryPreparationStatus scan={historyScan} lang={lang} />
      </>}
      {pickerClient !== null && (
        <ProviderSwitchPicker lang={lang} client={pickerClient} routes={providerRoutes} options={providerOptions}
          pending={pending} operation={providerOperation} schema={schema}
          lastRead={providerReading || providerReadFailed || refreshIssue === "retainedFailure"}
          readingRoute={providerReading} refreshFailure={providerReadFailed || refreshIssue === "retainedFailure" ? dict.status.refreshRetained : null}
          onChangeClient={setPickerClient} onBack={returnFromPicker} onSelect={setPending}
          onCancel={() => setPending(null)} onConfirm={(target) => {
            if (!pending || providerSwitchTargetID(pending) !== providerSwitchTargetID(target)) return;
            providerDispatch({ type: "confirm", target: pending });
            setPending(null);
          }} onRetry={() => providerDispatch({ type: "retry" })} onDismiss={() => providerDispatch({ type: "dismiss" })} />
      )}
      <div className="provider-usage" hidden={pickerClient !== null} inert={pickerClient !== null || providerWriting}>
      {scan && <ScanStatus scan={scan} lang={lang} quiet />}
      {serving && !schema && !historyScan && <ServingStatus serving={serving} lang={lang} period={period} quiet />}
      <div className={`segmented clients${agy ? " is-agy" : ""}`} role="tablist" aria-label={dict.clients.all}>
        {clients.map((key) => (
          <button
            type="button"
            key={key}
            role="tab"
            aria-selected={client === key}
            className={client === key ? "active" : ""}
            onClick={() => setClient(key)}
          >
            {dict.clients[key]}
            <b>{noData ? "—" : state === "empty" ? moneyText(0, "exact", lang) : moneyText(caseView(money, key, period).totals.cost, caseView(money, key, period).status, lang, { compact: true })}</b>
          </button>
        ))}
      </div>

      <div className="hero">
        <div>
          <span>
            {dict.periods[period]}
            {!preparingHistoryDate && ` · ${period === "today"
              ? formatWeekdayDate(meta.today, lang)
              : `${formatDate(view.window[0].date, lang)} – ${formatDate(meta.today, lang)}`}`}
          </span>
          <div className="hero-amount">
            <strong>{heroCost == null ? "—" : moneyText(heroCost, heroStatus, lang)}</strong>
            {!noData && heroStatus !== "exact" && (
              <Hint
                as="button"
                type="button"
                id="money"
                className="hint-icon"
                titled
                label={dict.money.why}
                lines={[
                  heroStatus === "none" ? dict.money.none : dict.money.partial(view.pricing.unpricedEvents || 1),
                  ...view.pricing.reasons.map((reason) => dict.attribution.reasons[reason]),
                ]}
                onClick={() => {
                  setTab("attribution");
                  setSignal(null);
                  setHealthOpen(false);
                }}
              >
                <Info size={14} />
              </Hint>
            )}
          </div>
        </div>
        <div>
          <strong>{noData ? "—" : formatTokens(state === "empty" ? 0 : view.totals.tokens)} <small>Token</small></strong>
          <span className="hero-counts">
            {noData
              ? schema
                ? dict.status.schemaSignalSectionUnavailable
                : preparingDate || (missingPeriod && !missingHistory) ? dict.historyPreparation.period : dict.status.unavailable
              : [
                  ["events", view.totals.events],
                  ["sessions", mixed ? null : caseTotals?.sessions ?? view.totals.sessions],
                  ["projects", mixed ? null : caseTotals?.projects ?? view.sessions.projects],
                ].map(([key, count], index) => (
                  <span key={key}>
                    {count == null ? "—" : formatNumber(state === "empty" ? 0 : count, lang)} {(count === 1 && state !== "empty" ? dict.heroOne : dict.hero)[key]}
                    {index < 2 ? " · " : ""}
                  </span>
                ))}
          </span>
        </div>
      </div>

      <div className="segmented periods" role="tablist" aria-label={dict.periods.today}>
        {["today", "7d", "30d"].map((key) => (
          <button
            type="button"
            key={key}
            role="tab"
            aria-selected={period === key}
            className={period === key ? "active" : ""}
            onClick={() => setPeriod(key)}
          >
            {dict.periodsShort[key]}
          </button>
        ))}
      </div>

      <nav className="tabs" role="tablist" aria-label={dict.tabs.usage}>
        {visibleTabs.map(({ key, Icon }) => (
          <button
            type="button"
            key={key}
            data-tab={key}
            role="tab"
            aria-selected={presentedTab === key}
            aria-label={dict.tabs[key]}
            title={dict.tabs[key]}
            className={presentedTab === key ? "active" : ""}
            onClick={() => {
              setTab(key);
              setSignal(null);
              setCreditsFlyout(null);
            }}
          >
            <Icon size={14} weight={presentedTab === key ? "fill" : "regular"} />
            <span className="tab-label">{dict.tabs[key]}</span>
            {(schema || (!historyPanelPreparing(key) && (
              (state === "partial" && key === "attribution")
              || (key === "quota" && quotaPresentation?.available === false)
              || (missingHistory && key !== "quota")
              || (missingUsageDomain && ["usage", "breakdown", "attribution"].includes(key))
            ))) && (
              <i className="tab-warn" aria-label={schema ? dict.status.schemaSignalSectionUnavailable : dict.status.partial} />
            )}
          </button>
        ))}
      </nav>

      <div
        className="scroll"
        onScroll={() => {
          setCreditsFlyout(null);
          hintLayer.hide();
        }}
      >
        {healthOpen ? (
          <HealthDetail lang={lang} state={state} healthRecovery={healthRecovery} onBack={() => setHealthOpen(false)} />
        ) : schema ? (
          <>
            <Notices lang={lang} state={effectiveState} healthRecovery={healthRecovery} refreshIssue={refreshIssue} onOpenHealth={() => setHealthOpen(true)} />
            <SchemaPanel lang={lang} label={dict.tabs[presentedTab]} />
          </>
        ) : historyPanelPreparing(presentedTab) && presentedTab !== "sessions" ? (
          <div className="unavailable" data-history-panel-preparing data-domain-unavailable={period}><p>{dict.historyPreparation.panel}</p></div>
        ) : (missingHistory || (emptyUsageClient && ["usage", "breakdown", "attribution"].includes(presentedTab)))
          && !unavailable && !historyPanelPreparing(presentedTab) && presentedTab !== "quota"
          && (presentedTab !== "sessions" || !sessionScopeUnavailable) ? (
          <div className="card domain-missing">
            <WarningCircle size={26} />
            <strong>{dict.status.partial}</strong>
            <small>{dict.tabs[presentedTab]}</small>
          </div>
        ) : mixed && (presentedTab === "quota"
          || (presentedTab === "sessions" && !sessionScopeUnavailable && !historyPanelPreparing(presentedTab))) ? (
          <div className="unavailable" data-domain-unavailable={missingPeriod ? period : presentedTab}><p>{lang === "zh" ? "该窗口或数据域尚未准备好，完成后会自动显示" : "This window or data domain is not ready; it will appear when prepared"}</p></div>
        ) : missingPeriod && !missingHistory && presentedTab !== "quota" ? (
          <div className="unavailable"><p>{dict.historyPreparation.panel}</p></div>
        ) : unavailable ? (
          <>
            <Notices lang={lang} state={effectiveState} healthRecovery={healthRecovery} refreshIssue={refreshIssue} onOpenHealth={() => setHealthOpen(true)} />
            <div className="unavailable">
              <WarningCircle size={26} />
              <p>{refreshIssue === "firstFailure" ? dict.status.noDataYet : unreadableUsage ? dict.status.openToRefresh : dict.status.unavailable}</p>
            </div>
          </>
        ) : (
          <>
            <Notices lang={lang} state={effectiveState} healthRecovery={healthRecovery} refreshIssue={refreshIssue} onOpenHealth={() => setHealthOpen(true)} />
            {presentedTab === "usage" && <UsagePanel view={view} lang={lang} state={state} money={money} />}
            {presentedTab === "breakdown" && <BreakdownPanel data={view.breakdown} lang={lang} state={state} width={width} />}
            {presentedTab === "attribution" && <AttributionPanel data={view.breakdown} lang={lang} state={state} width={width} />}
            {presentedTab === "quota" && (
              <QuotaPanel
                lang={lang}
                variant={quotaVariant}
                openCredits={openCredits}
                closeCredits={closeCreditsSoon}
                creditsOpenFor={creditsFlyout?.client ?? null}
                agy={agyQuota}
                presentation={quotaPresentation}
              />
            )}
            {presentedTab === "sessions" && (
              signal ? (
                <SignalDetail kind={signal} lang={lang} state={state} money={money} onBack={() => setSignal(null)} />
              ) : sessionScopeUnavailable ? (
                <section className="panel" data-aux-default-unavailable role="status">
                  <div className="card asc-empty">
                    <WarningCircle size={20} />
                    <span>{dict.sessions.defaultUnknown}</span>
                  </div>
                </section>
              ) : (
                <AuxiliarySessions
                  lang={lang}
                  client={client}
                  period={period}
                  scope={auxScope}
                  onScope={setAuxScope}
                  scenario={state === "empty" ? "empty" : auxSelection.scenario ?? "everyday"}
                  retaining={visibleRefreshStatus === "refreshing"}
                  onRetry={() => setAuxSelection({ scope: "auxiliary", scenario: "normal" })}
                  preparingDateCopy={historyPanelPreparing(presentedTab) ? dict.historyPreparation.panel : null}
                  signals={<SignalCards lang={lang} state={state} onSignal={setSignal} />}
                  StatGrid={StatGrid}
                />
              )
            )}
            {!mixed && <RhythmBlock lang={lang} state={state} money={money} />}
          </>
        )}
      </div>

      <footer className="health-footer">
        <button
          type="button"
          style={quotaPresentation ? { minHeight: "inherit" } : undefined}
          className={`health-entry${healthTone ? ` has-${healthTone}` : ""}`}
          aria-label={healthTone ? `${dict.status.healthTitle} · ${dict.status.healthAttention}` : dict.status.healthTitle}
          aria-expanded={healthOpen}
          onClick={() => setHealthOpen((value) => !value)}
        >
          <Heartbeat size={15} />
          {healthTone && <i aria-hidden="true" />}
        </button>
      </footer>
      </div>
      {hintLayer.layer}
    </section>
    </HintProvider>
  );
}
