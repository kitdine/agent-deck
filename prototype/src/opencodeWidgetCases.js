// 小组件用量卡的状态标本（opencode-support 任务 9）。全部是合成数据。
// 每条给出一张卡：种类、尺寸、客户端、快照状态。渲染见 OpenCodeSpecimens.jsx，
// 出图与量余量见 tools/opencode-widget-cards.mjs。
import { rhythm, widgetScope } from "./data.js";
import { usageSpecimen } from "./readabilityData.js";
import { comparisonSpecimen, openCodePeriods, openCodeView } from "./opencodeUsage.js";

const NOW = {};
const MINUTES = { ageMinutes: 5 };
const OLD = { ageMinutes: 23 * 60 };
const PARTIAL = { ageMinutes: 59, partial: true };
const OLD_PARTIAL = { ageMinutes: 23 * 60, partial: true };
// 有观测时间就是来源没有读全，快照总带「有缺失」。
const OBSERVED = { observedMinutes: 180, partial: true };
const COUNTS = { reconciliation: { unavailable: 1, pending: 1, overBudget: true } };
const WORK = { sessions: { scope: "work", count: 12, unknown: 0 } };
const OC_SESSIONS = { sessions: { scope: null, count: 1 } };

// 登记总览的会话行。OpenCode 没有会话来源批次，会话数取自用量记录，单独占一行。
export const overviewState = (client, size, view) => (client === "opencode"
  ? { sessions: { scope: null, count: view[size === "large" ? "30d" : "today"].totals.sessions } } : null);

const views = (build) => Object.fromEntries(openCodePeriods.map((period) => [period, build(period)]));

// 有计价缺口但推断与未归因都是 $0.00。
const zeroTiers = (view) => ({ ...view, quality: view.quality.map((tier, index) => ({ ...tier, cost: index ? 0 : view.totals.cost, share: index ? 0 : 100 })) });

const FOUR = [["model-x", "provider-a", 96], ["model-x", "provider-b", 64], ["model-y", "provider-a", 45], ["model-z", "provider-b", 25]];
const fourModels = (view) => ({ ...view, models: FOUR.map(([model, provider, tokens], index) => ({
  client: "opencode", model, provider, tokens, share: tokens / 230 * 100, tone: ["model-a", "model-b", "model-c", "model-d"][index],
})) });

const openCodeTop = (view) => ({ ...view, client: "all", models: fourModels(view).models });

// Go 给没有 Token 的时段照样发布读数：峰值是时段的第一天，缓存命中是 0。
const emptyPeriod = (view) => ({ ...view, peak: view.window[0], cacheHitShare: 0 });

// 有调用但 Token 为 0：三次调用都已计价，金额是 $0.00。
const CALLS = 3;
function callsOnly() {
  const idle = usageSpecimen("claude", "idle");
  return { ...idle, views: views((period) => {
    const view = idle.views[period];
    return {
      ...emptyPeriod(view), totals: { ...view.totals, events: CALLS, sessions: 1, cost: 0 }, hasCostEstimate: true, pricingComplete: true,
      pricing: { ...view.pricing, pricedEvents: CALLS, unpricedEvents: 0, coverage: 100, identifiers: [] },
    };
  }) };
}
// 同上，但没有估价：OpenCode 只有今天一次调用。
const unpricedCalls = () => ({ rhythm: rhythm.claude, views: views((period) => {
  const view = openCodeView("opencode", period, "current", "widget");
  const empty = (totals) => ({ ...totals, tokens: 0, input: 0, output: 0, cacheRead: 0, cacheWrite: 0 });
  const daily = view.daily.map((day) => ({ ...day, totals: empty(day.totals) }));
  return emptyPeriod({
    ...view, totals: { ...empty(view.totals), events: 1 }, daily, window: daily.slice(-view.window.length),
    pricing: { ...view.pricing, pricedEvents: 0, unpricedEvents: 1, coverage: 0 },
  });
}) });
// 30 天里只有 25 天前有用量，计价有缺口。小号的 7 天和中号的 20 天里都没有。
const quietDays = () => ({ rhythm: rhythm.codex, views: views((period) => {
  const month = widgetScope("codex", "30d");
  const used = month.daily.at(-26);
  const idle = usageSpecimen("codex", "idle").views[period];
  const daily = idle.daily.map((day) => (day.iso === used.iso ? used : day));
  const window = daily.slice(-idle.window.length);
  return period === "30d" ? { ...month, totals: used.totals, averagePerDay: used.totals.cost / 30, peak: used, daily, window }
    : emptyPeriod({ ...idle, daily, window });
}) });
function callsOnlyComparison() {
  const specimen = comparisonSpecimen("current");
  const { claude } = specimen.clients;
  return { ...specimen, clients: { ...specimen.clients, claude: {
    periods: { ...claude.periods, item: { ...claude.periods.item, totals: { tokens: 0, events: CALLS, pricing_complete: true, provider_cost: "0", known_provider_cost: "0" } } },
    pricing: { ...claude.pricing, item: { ...claude.pricing.item, priced_events: CALLS, unpriced_events: 0 } },
    series: { ...claude.series, items: claude.series.items.map((item) => ({ ...item, tokens: 0 })) },
  } } };
}

// 中号量级的限定语按 30 天：今天计价完整，或者今天无估价，30 天都只有部分金额。
const onlyToday = (edit) => () => ({ views: views((period) => (period === "today" ? edit : (view) => view)(widgetScope("codex", period))), rhythm: rhythm.codex });
const priced = (view) => ({ ...view, pricingComplete: true });
const unestimated = (view) => ({ ...view, hasCostEstimate: false, pricingComplete: false, totals: { ...view.totals, cost: null } });

// 没有未计价的标识，但服务商成本不完整。
const costGap = (view) => ({ ...view, pricingComplete: false, pricing: { ...view.pricing, coverage: 100, unpricedEvents: 0, identifiers: [] },
  providerQuality: view.providerQuality.map((item) => ({ ...item, incomplete: true })) });

// 同一天用了五个服务商，又有未计价的标识。快照按名称给出服务商。
const PROVIDERS = [["Official", 5.18], ["Provider-A", 0.85], ["Provider-B", 2.36], ["Provider-C", 9.42], ["Provider-D", 1.77]];
const fiveProviders = (view) => ({ ...view, providerQuality: PROVIDERS.map(([provider, cost]) => ({ provider, cost, share: 100, incomplete: provider === "Provider-B" })) });

const fourSubtotals = (view) => {
  const antigravity = widgetScope("antigravity", view.period ?? "30d");
  return { ...view, clientSubtotals: [...view.clientSubtotals,
    { client: "antigravity", cost: antigravity.totals.cost, pricingComplete: antigravity.pricingComplete },
    { client: "opencode", cost: null, hasCostEstimate: false, pricingComplete: false }] };
};

// 5,000 次调用里有 1 次未计价，实际覆盖 99.98%。
const PRICED = 4999;
const nearlyPriced = (view) => ({ ...view, providerQuality: view.providerQuality.map((item) => ({ ...item, incomplete: true })),
  pricing: { ...view.pricing, pricedEvents: PRICED, unpricedEvents: 1, coverage: PRICED / (PRICED + 1) * 100, identifiers: ["customer-ranker-v1"] } });
const editedComparison = (edit, rest) => () => {
  const specimen = comparisonSpecimen("current");
  return { ...specimen, ...rest, clients: { ...specimen.clients, ...edit(specimen.clients) } };
};
const nearlyPricedComparison = editedComparison(({ codex }) => ({ codex: { ...codex,
  periods: { ...codex.periods, item: { ...codex.periods.item, totals: { ...codex.periods.item.totals, pricing_complete: false, provider_cost: null } } },
  pricing: { ...codex.pricing, item: { ...codex.pricing.item, priced_events: PRICED, unpriced_events: 1 } } } }));

const noPeriods = { periods: { available: false } };
// OpenCode 的历史只恢复了一部分：今天还没有数据，7 天和 30 天有，用量都在昨天。
const withoutToday = (period) => {
  const view = openCodeView("opencode", period, "current", "widget");
  if (period === "today") return { ...view, missing: true };
  const [yesterday, today] = view.daily.slice(-2);
  const daily = [...view.daily.slice(0, -2), { ...today, date: yesterday.date }, { ...yesterday, date: today.date }];
  return { ...view, daily, peak: { ...view.peak, date: yesterday.date } };
};
const withoutPeriod = ({ opencode }) => ({ opencode: { ...opencode, periods: { available: true, item: null } } });
// 只缺所选时段，就是历史只恢复了一部分。
const noPeriodComparison = editedComparison(withoutPeriod, { partial: true });
const partialComparison = editedComparison(() => ({}), { partial: true });
// 每天 0 点到 1 点，今天的按小时走势只有一格。
const firstHourComparison = editedComparison((clients) => Object.fromEntries(Object.entries(clients).map(([client, item]) =>
  [client, { ...item, series: { ...item.series, items: [{ hour: 0, tokens: item.periods.item.totals.tokens }] } }])));
const unreadComparison = editedComparison((clients) => Object.fromEntries(Object.keys(clients).map((client) => [client, noPeriods])), { usageUnread: true, partial: true });
const noDataComparison = editedComparison(() => ({ claude: noPeriods }));

// 首次导入历史期间只发布今天的用量，走势只有一天。大号选了今天。
function oneDay() {
  const view = widgetScope("all", "today");
  const today = { ...view, daily: view.daily.slice(-1), averagePerDay: view.totals.cost, peak: view.daily.at(-1) };
  const absent = { ...today, missing: true };
  return { rhythm: rhythm.all, views: { today, "7d": absent, "30d": absent } };
}
function oneDayToday() {
  const specimen = oneDay();
  return { ...specimen, period: "today", views: { ...specimen.views, "30d": specimen.views.today } };
}
// OpenCode 读不到，留存的用量都在 31 到 90 天之前：30 天内没有活动，90 天里有三天。
function oldHistory() {
  const view = (period) => {
    const current = openCodeView("opencode", period, "current", "widget");
    const [empty, used] = [current.daily[0].totals, current.daily.at(-1).totals];
    return { ...current, totals: { ...current.totals, tokens: 0, events: 0 },
      daily: current.daily.map((day, index) => ({ ...day, totals: [20, 26, 41].includes(index) ? used : empty })) };
  };
  return { views: views(view), rhythm: usageSpecimen("claude", "idle").rhythm };
}

// 组件配置里选了 30 天。小号写的就是 30 天的用量。
const thirtyDays = (client, month = widgetScope(client, "30d")) =>
  ({ period: "30d", views: { today: month, "7d": month, "30d": month }, rhythm: rhythm[client] });

const costToday = (amount) => (view) => ({ ...view, totals: { ...view.totals, cost: amount } });

const DATA = {
  "codex-idle": () => usageSpecimen("codex", "idle"),
  "codex-hundred": () => ({ views: views((period) => costToday(123.45)(widgetScope("codex", period))), rhythm: rhythm.codex }),
  "codex-thousand": () => ({ views: views((period) => costToday({ today: 1234.56, "7d": 8641.92, "30d": 37036.8 }[period])(widgetScope("codex", period))), rhythm: rhythm.codex }),
  codex: () => ({ views: views((period) => widgetScope("codex", period)), rhythm: rhythm.codex }),
  "codex-thirty-days": () => thirtyDays("codex"),
  "codex-gap-zero": () => ({ views: views((period) => zeroTiers(widgetScope("codex", period))), rhythm: rhythm.codex }),
  "codex-priced-today": onlyToday(priced),
  "codex-unestimated-today": onlyToday(unestimated),
  "codex-nearly-priced": () => ({ views: views((period) => nearlyPriced(widgetScope("codex", period))), rhythm: rhythm.codex }),
  "codex-cost-gap": () => ({ views: views((period) => costGap(widgetScope("codex", period))), rhythm: rhythm.codex }),
  "all-five-providers": () => ({ views: views((period) => fiveProviders(widgetScope("all", period))), rhythm: rhythm.all }),
  "all-four-clients": () => ({ views: views((period) => fourSubtotals(widgetScope("all", period))), rhythm: rhythm.all }),
  "claude-calls-only": callsOnly,
  "opencode-calls-unpriced": unpricedCalls,
  "codex-quiet-days": quietDays,
  "codex-quiet-days-month": () => thirtyDays("codex", quietDays().views["30d"]),
  claude: () => ({ views: views((period) => widgetScope("claude", period)), rhythm: rhythm.claude }),
  antigravity: () => ({ views: views((period) => widgetScope("antigravity", period)), rhythm: rhythm.antigravity ?? rhythm.claude }),
  "all-one-day": oneDay,
  "all-one-day-today": oneDayToday,
  "opencode-old-history": oldHistory,
  all: () => ({ views: views((period) => widgetScope("all", period)), rhythm: rhythm.all }),
  opencode: () => ({ views: views((period) => openCodeView("opencode", period, "current", "widget")), rhythm: rhythm.claude }),
  "opencode-without-today": () => ({ views: views(withoutToday), rhythm: rhythm.claude }),
  "opencode-four": () => ({ views: views((period) => fourModels(openCodeView("opencode", period, "current", "widget"))), rhythm: rhythm.claude }),
  "all-opencode-top": () => ({ views: views((period) => openCodeTop(openCodeView("opencode", period, "current", "widget"))), rhythm: rhythm.claude }),
};
const CLIENT = { "opencode-calls-unpriced": "opencode", "codex-quiet-days": "codex", "codex-quiet-days-month": "codex", "codex-thirty-days": "codex", "all-one-day": "all", "all-one-day-today": "all", "opencode-old-history": "opencode", "codex-priced-today": "codex", "codex-unestimated-today": "codex", "codex-cost-gap": "codex", "codex-nearly-priced": "codex", "all-five-providers": "all", "all-four-clients": "all", "claude-calls-only": "claude",
  "codex-hundred": "codex", "codex-thousand": "codex", "codex-idle": "codex", "codex-gap-zero": "codex", "opencode-without-today": "opencode", "opencode-four": "opencode", "all-opencode-top": "all" };

const entry = (kind, size, data, name, state, title) => ({
  id: `${kind}-${size}-${data}-${name}`, kind, size, client: CLIENT[data] ?? data, specimen: DATA[data], state, title,
});
// 没有用量可读。missing：旧版本发布的快照里没有所选的客户端。unread：整块用量没有读到，这时快照总带「有缺失」。
// noData：客户端在快照里，但没有任何用量数据，例如从没用过 Claude。
// noPeriod：客户端有用量，只缺这张卡要写的时段。OpenCode 的历史只恢复了一部分时缺今天；
// 首次导入历史期间只有今天，缺 7 天、30 天和节律。
const unavailable = (reason, name, title, state = MINUTES) => (kind, size, client) =>
  ({ id: `${kind}-${size}-${client}-${name}-5m`, kind, size, client, unavailable: reason, state, title });
const missing = (kind, size) => unavailable("noScope", "missing", "快照缺少该客户端")(kind, size, "opencode");
const unread = unavailable("unread", "unread", "整块用量没有读到", { ...MINUTES, partial: true });
const noData = (kind, size) => unavailable("noPeriods", "no-data", "客户端在快照里，没有用量数据")(kind, size, "claude");
const RECOVERING = { ...MINUTES, ...OBSERVED, ...COUNTS };
const noPeriod = (kind, size) => unavailable("noPeriod", "no-period", "今天还没有数据，7 天和 30 天有", RECOVERING)(kind, size, "opencode");
const firstImport = unavailable("noPeriod", "first-import", "首次导入历史期间，只有今天的用量", { ...MINUTES, partial: true });
const ONLY_TODAY = "首次导入历史期间，走势只有今天一天";
const oldActivity = (size) => entry("rhythm", size, "opencode-old-history", "5m-observed", { ...MINUTES, ...OBSERVED }, "OpenCode 读不到，留存的用量都在 31 到 90 天之前");
const idleToday = (size) => ({ id: `trust-${size}-codex-idle-5m`, kind: "trust", size, client: "codex", trust: "noActivity", state: MINUTES, title: "今天一次调用也没有" });
const unattributed = (size) => ({ id: `trust-${size}-opencode-unattributed-5m`, kind: "trust", size, client: "opencode", trust: "unattributed",
  state: { ...MINUTES, ...OBSERVED }, title: "今天没有归因数据" });
const ONE_SESSION = { sessions: { scope: "work", count: 1, unknown: 0 } };
const withoutTokens = (kind, size) => entry(kind, size, "claude-calls-only", "5m", { ...MINUTES, ...(kind === "magnitude" && size !== "medium" ? ONE_SESSION : null) }, "有调用，Token 为 0");
const withoutPrice = (size) => entry("magnitude", size, "opencode-calls-unpriced", "5m", { ...MINUTES, ...(size === "medium" ? null : OC_SESSIONS) }, "有调用，Token 为 0，没有估价");
const FOOTERS = [["now", NOW, "刚更新"], ["5m", MINUTES, "5 分钟前"], ["23h", OLD, "超过 6 小时"], ["59m-partial", PARTIAL, "有缺失"]];

export const WIDGET_CASES = [
  ...["magnitude", "composition", "trust", "rhythm"].flatMap((kind) => FOOTERS.map(([name, state, title]) =>
    entry(kind, "small", "codex", name, { ...state, ...(kind === "magnitude" ? WORK : null) }, title))),
  entry("trust", "small", "codex-gap-zero", "5m", MINUTES, "计价有缺口，两档都是 $0.00"),
  entry("trust", "small", "claude", "5m", MINUTES, "计价完整，不加 ≈"),
  entry("magnitude", "small", "all", "5m", { ...MINUTES, ...WORK }, "全部客户端"),
  entry("magnitude", "small", "opencode", "5m", { ...MINUTES, ...OC_SESSIONS }, "无估价"),
  entry("magnitude", "small", "codex-hundred", "5m", { ...MINUTES, ...WORK }, "金额满 100"),
  entry("magnitude", "small", "codex-thousand", "5m", { ...MINUTES, ...WORK }, "金额满 1,000"),
  entry("magnitude", "small", "codex", "5m-many-sessions", { ...MINUTES, sessions: { scope: "work", count: 1234, unknown: 567 } }, "会话数很大"),
  entry("magnitude", "small", "codex", "5m-retained-sessions", { ...MINUTES, sessions: { scope: "work", count: 12, unknown: 0, retainedMinutes: 180 } }, "会话计数沿用旧批次"),
  entry("magnitude", "small", "codex", "5m-retained-thousands", { ...MINUTES, sessions: { scope: "work", count: 1234, unknown: 0, retainedMinutes: 59 } }, "会话数满 1,000 且沿用旧批次"),
  entry("magnitude", "small", "codex", "5m-ten-thousand-sessions", { ...MINUTES, sessions: { scope: "work", count: 12345, unknown: 567 } }, "会话数满 10,000"),
  entry("magnitude", "small", "codex", "5m-no-sessions", { ...MINUTES, sessions: { unavailable: true } }, "会话范围不可用"),
  entry("magnitude", "small", "codex-idle", "5m", { ...MINUTES, sessions: { scope: "work", count: 0, unknown: 0 } }, "无活动"),
  entry("magnitude", "small", "codex-thirty-days", "5m", { ...MINUTES, sessions: { scope: "work", count: 48, unknown: 2 } }, "选了 30 天"),
  entry("composition", "small", "codex-thirty-days", "59m-partial", PARTIAL, "选了 30 天，有缺失"),
  entry("composition", "small", "opencode", "5m", MINUTES, "带提供方"),
  entry("composition", "small", "all-opencode-top", "5m", MINUTES, "全部客户端，最大模型来自 OpenCode"),
  entry("trust", "small", "opencode", "5m", MINUTES, "无金额，读 Token 数"),
  entry("rhythm", "small", "opencode", "59m-partial", PARTIAL, "有缺失"),
  ...["magnitude", "composition", "rhythm"].map((kind) => withoutTokens(kind, "small")),
  withoutPrice("small"),
  entry("magnitude", "small", "codex-quiet-days-month", "5m", { ...MINUTES, sessions: { scope: "work", count: 2, unknown: 0 } }, "选了 30 天，用量在 25 天前，柱图的 7 天里没有"),
  missing("magnitude", "small"),
  ...["magnitude", "composition", "trust", "rhythm"].map((kind) => unread(kind, "small", "all")),
  unread("magnitude", "small", "claude"),
  ...["magnitude", "rhythm"].map((kind) => noData(kind, "small")),
  ...["magnitude", "composition"].map((kind) => noPeriod(kind, "small")),
  ...["all", "claude"].map((client) => firstImport("rhythm", "small", client)),
  entry("magnitude", "small", "all-one-day", "5m", { ...MINUTES, partial: true, sessions: { unavailable: true } }, ONLY_TODAY),
  oldActivity("small"),
  unattributed("small"),
  idleToday("small"),

  entry("magnitude", "medium", "codex", "5m", MINUTES, "计价有缺口"),
  entry("magnitude", "medium", "codex-priced-today", "5m", MINUTES, "今天计价完整，30 天不完整"),
  entry("magnitude", "medium", "codex-unestimated-today", "5m", MINUTES, "今天无估价，30 天有部分金额"),
  entry("magnitude", "medium", "codex-thousand", "5m", MINUTES, "金额满 1,000"),
  entry("magnitude", "medium", "codex", "23h-partial", OLD_PARTIAL, "旧快照且有缺失"),
  entry("magnitude", "medium", "opencode", "5m-observed", { ...MINUTES, ...OBSERVED, ...COUNTS }, "OpenCode 有观测时间"),
  entry("trust", "medium", "codex", "5m", MINUTES, "计价有缺口"),
  entry("trust", "medium", "opencode", "5m-observed", { ...MINUTES, ...OBSERVED, ...COUNTS }, "OpenCode 有观测时间"),
  entry("rhythm", "medium", "codex", "5m", MINUTES, "常规"),
  entry("rhythm", "medium", "antigravity", "5m", MINUTES, "客户端名最长"),
  entry("rhythm", "medium", "opencode", "5m-observed", { ...MINUTES, ...OBSERVED, ...COUNTS }, "OpenCode 有观测时间"),
  entry("composition", "medium", "all", "5m", MINUTES, "四个模型"),
  entry("composition", "medium", "opencode-four", "5m-observed", { ...MINUTES, ...OBSERVED, ...COUNTS }, "OpenCode 四个模型，有观测时间与计数"),
  ...["magnitude", "composition", "rhythm"].map((kind) => withoutTokens(kind, "medium")),
  withoutPrice("medium"),
  entry("magnitude", "medium", "codex-quiet-days", "5m", MINUTES, "30 天里只有 25 天前有用量，柱图的 20 天里没有"),
  missing("magnitude", "medium"),
  unread("magnitude", "medium", "all"),
  unread("magnitude", "medium", "claude"),
  noData("magnitude", "medium"),
  entry("magnitude", "medium", "opencode-without-today", "5m-observed", RECOVERING, "今天还没有数据，7 天和 30 天有"),
  noPeriod("composition", "medium"),
  firstImport("rhythm", "medium", "all"),
  entry("magnitude", "medium", "all-one-day", "5m", { ...MINUTES, partial: true }, ONLY_TODAY),
  oldActivity("medium"),
  unattributed("medium"),
  idleToday("medium"),
  entry("trust", "medium", "codex-nearly-priced", "5m", MINUTES, "5,000 次调用里有 1 次未计价"),

  entry("magnitude", "large", "codex", "5m", { ...MINUTES, ...WORK }, "常规"),
  entry("magnitude", "large", "opencode", "23h-crowded", { ...OLD_PARTIAL, ...OBSERVED, ...COUNTS, ...OC_SESSIONS }, "OpenCode 最挤：旧快照、有缺失、观测时间、计数"),
  entry("magnitude", "large", "opencode", "23h-crowded-chart64", { ...OLD_PARTIAL, ...OBSERVED, ...COUNTS, ...OC_SESSIONS, chartHeight: 64 }, "同一状态，走势图压到下限"),
  entry("composition", "large", "opencode-four", "23h-crowded", { ...OLD_PARTIAL, ...OBSERVED, ...COUNTS }, "OpenCode 最挤"),
  entry("trust", "large", "opencode", "23h-crowded", { ...OLD_PARTIAL, ...OBSERVED, ...COUNTS }, "OpenCode 最挤。这张卡没有计数，计数行只用来量余量"),
  entry("rhythm", "large", "opencode", "23h-crowded", { ...OLD_PARTIAL, ...OBSERVED, ...COUNTS }, "OpenCode 最挤。这张卡没有计数，计数行只用来量余量"),
  entry("trust", "large", "all-five-providers", "5m", MINUTES, "五个服务商，按金额从高到低，放不下的合成一行"),
  entry("trust", "large", "all-five-providers", "5m-observed", { ...MINUTES, ...OBSERVED }, "五个服务商，另有观测行。全部客户端不显示观测时间，这一行只用来量余量"),
  entry("trust", "large", "codex-cost-gap", "5m", MINUTES, "没有未计价标识，成本仍不完整"),
  entry("composition", "large", "all-four-clients", "5m", MINUTES, "客户端小计四端等分"),
  ...["magnitude", "composition", "rhythm"].map((kind) => withoutTokens(kind, "large")),
  withoutPrice("large"),
  missing("magnitude", "large"),
  unread("magnitude", "large", "all"),
  unread("magnitude", "large", "claude"),
  noData("magnitude", "large"),
  entry("magnitude", "large", "opencode-without-today", "5m-observed", { ...RECOVERING, ...OC_SESSIONS }, "今天还没有数据，7 天和 30 天有"),
  ...["magnitude", "composition", "rhythm"].map((kind) => firstImport(kind, "large", "all")),
  entry("magnitude", "large", "all-one-day-today", "5m", { ...MINUTES, partial: true, sessions: { unavailable: true } }, `${ONLY_TODAY}。选了今天`),
  oldActivity("large"),
  unattributed("large"),
  idleToday("large"),
  entry("trust", "large", "codex-nearly-priced", "5m", MINUTES, "5,000 次调用里有 1 次未计价"),

  { id: "comparison-xl-nearly-priced", kind: "comparison", size: "xl", state: {}, specimen: nearlyPricedComparison, title: "Codex 5,000 次调用里有 1 次未计价" },
  { id: "comparison-xl-unread", kind: "comparison", size: "xl", state: {}, specimen: unreadComparison, title: "整块用量没有读到" },
  { id: "comparison-xl-no-data", kind: "comparison", size: "xl", state: {}, specimen: noDataComparison, title: "Claude 在快照里，没有用量数据" },
  { id: "comparison-xl-no-period", kind: "comparison", size: "xl", state: {}, specimen: noPeriodComparison, title: "OpenCode 今天还没有数据，其他时段有" },
  { id: "comparison-xl-no-period-counts-observed", kind: "comparison", size: "xl", state: { ...COUNTS, ...OBSERVED }, specimen: noPeriodComparison, title: "OpenCode 今天还没有数据，带对账计数与观测时间" },
  { id: "comparison-xl-partial", kind: "comparison", size: "xl", state: {}, specimen: partialComparison, title: "快照有缺失" },
  { id: "comparison-xl-first-hour", kind: "comparison", size: "xl", state: {}, specimen: firstHourComparison, title: "每天 0 点到 1 点，今天的走势只有一格" },
  { id: "comparison-xl-calls-only", kind: "comparison", size: "xl", state: {}, specimen: callsOnlyComparison, title: "Claude 有调用，Token 为 0" },
  { id: "comparison-xl-current", kind: "comparison", size: "xl", state: {}, title: "四行，无计数" },
  { id: "comparison-xl-counts", kind: "comparison", size: "xl", state: COUNTS, title: "四行，OpenCode 带对账计数" },
  { id: "comparison-xl-counts-observed", kind: "comparison", size: "xl", state: { ...COUNTS, ...OBSERVED }, specimen: partialComparison, title: "四行，带对账计数与观测时间" },
];
