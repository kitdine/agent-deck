import { projectKey } from "./sessionProjects.js";
import { agyScenario, QUOTA_CLIENT_ORDER } from "./antigravity.js";

// 一份数据，popover 与 widget 共用。
// 所有派生值（各期总额、峰值、活跃天、最忙星期）都从 90 天日序列与 7x24 网格算出，
// 不写死，因此两个界面之间以及同一屏的各个图表之间不会互相矛盾。
//
// 字段命名对齐 internal/usage/presentation.go 的投影：
//   scopes[].periods[].totals / average_per_day / peak / cache_hit_share / models
//   scopes[].daily.items[]        90 天
//   scopes[].quality.items[]      归因质量三档，可带 provider
//   scopes[].pricing              coverage / unpriced_identifiers
//   scopes[].rhythm               7x24 cells + active_days + busiest/quietest
//   sessions.items[]              client / model / project / first_at / last_at
//   health                        status / problems / warnings / checks[]

const TODAY = new Date(Date.UTC(2026, 7, 18)); // 2026-08-18，周二
const DAYS = 90;
const AGY_SCENARIO = agyScenario();
const READABILITY_SURFACE = typeof window !== "undefined" && new URLSearchParams(window.location.search).get("surface") === "widget-readability";
const INCLUDE_AGY = AGY_SCENARIO !== "legacy_usage" && (AGY_SCENARIO !== null || READABILITY_SURFACE);
const USAGE_CLIENTS = INCLUDE_AGY ? QUOTA_CLIENT_ORDER : ["codex", "claude"];

// 确定性伪随机，保证每次刷新看到的是同一份数据
function rng(seed) {
  let state = seed >>> 0;
  return () => {
    state = (state * 1664525 + 1013904223) >>> 0;
    return state / 4294967296;
  };
}

// 星期权重只有这一份：日序列、7x24 网格、活跃天数全部由它派生，
// 否则会出现"热图说周日不干活、日历却显示周日有花费"这种同屏互相打脸的情况。
export const WEEKDAY_WEIGHT = [0.1, 0.86, 1.0, 0.94, 0.9, 0.66, 0.2]; // 周日..周六
const weekdayWeight = WEEKDAY_WEIGHT;
const spikes = { 88: 1.9, 74: 1.55, 61: 1.4, 45: 1.6, 22: 1.45 }; // 若干个尖峰日

function buildDaily() {
  const random = rng(20260818);
  const rows = [];
  for (let index = 0; index < DAYS; index += 1) {
    const date = new Date(TODAY);
    date.setUTCDate(date.getUTCDate() - (DAYS - 1 - index));
    const weekday = date.getUTCDay();
    const base = weekdayWeight[weekday];
    const noise = 0.55 + random() * 0.9;
    const idle = base < 0.3 && random() < 0.72 ? 0 : 1; // 周末多数整天没干活
    const weight = base * noise * (spikes[index] ?? 1) * idle;
    rows.push({ date, weekday, weight });
  }
  return rows;
}

const rawDaily = buildDaily();

// 把 30 天窗口缩放到 $151.52，与实现里那张截图的量级对齐
const last30Weight = rawDaily.slice(DAYS - 30).reduce((sum, row) => sum + row.weight, 0);
const COST_SCALE = 151.52 / last30Weight;
const CLAUDE_SHARE = 0.176;

function splitByClient(weight, index) {
  const random = rng(index * 7919 + 13);
  const drift = 0.72 + random() * 0.62;
  const claude = Math.min(0.42, CLAUDE_SHARE * drift);
  return { codex: weight * (1 - claude), claude: weight * claude };
}

// 每美元对应的会话数。Claude 一侧含大量后台会话，所以单位金额的会话数更多。
const SESSIONS_PER_DOLLAR = { codex: 1.2, claude: 6, antigravity: 3 };

function dayTotals(weight, seed, client) {
  if (weight <= 0) {
    return { cost: 0, tokens: 0, input: 0, output: 0, cacheRead: 0, cacheWrite: 0, events: 0, sessions: 0, widgetSessions: 0 };
  }
  const random = rng(seed);
  const cost = weight * COST_SCALE;
  // 缓存命中率在 60%~80% 之间浮动，token 与成本不是简单线性，避免看起来像同一根柱子
  const cacheHit = 0.6 + random() * 0.2;
  const tokens = Math.round(cost * (1.55e6 + random() * 4e5));
  const cacheRead = Math.round(tokens * cacheHit);
  const writeShare = 0.03 + random() * 0.05;
  const cacheWrite = client === "antigravity" ? 0 : Math.round(tokens * writeShare);
  const output = Math.round(tokens * (0.05 + random() * 0.03));
  const input = Math.max(0, tokens - cacheRead - cacheWrite - output);
  const events = Math.max(1, Math.round(cost * 7.4 + random() * 6));
  const extra = random() * 1.4;
  return {
    cost,
    tokens,
    input,
    output,
    cacheRead,
    cacheWrite,
    events,
    sessions: Math.max(1, Math.round(cost * SESSIONS_PER_DOLLAR[client] + extra)),
    widgetSessions: Math.max(1, Math.round(cost * 0.31 + extra)),
  };
}

const daily = rawDaily.map((row, index) => {
  const split = splitByClient(row.weight, index);
  const codex = dayTotals(split.codex, index * 31 + 1, "codex");
  const claude = dayTotals(split.claude, index * 31 + 2, "claude");
  const antigravity = dayTotals(row.weight * 0.17, index * 31 + 3, "antigravity");
  const byClient = { codex, claude, antigravity };
  return {
    date: row.date,
    iso: row.date.toISOString().slice(0, 10),
    weekday: row.weekday,
    codex,
    claude,
    antigravity,
    all: mergeTotals(USAGE_CLIENTS.map((client) => byClient[client])),
  };
});

function mergeTotals(list) {
  return list.reduce(
    (acc, item) => ({
      cost: acc.cost + item.cost,
      tokens: acc.tokens + item.tokens,
      input: acc.input + item.input,
      output: acc.output + item.output,
      cacheRead: acc.cacheRead + item.cacheRead,
      cacheWrite: acc.cacheWrite + item.cacheWrite,
      events: acc.events + item.events,
      sessions: acc.sessions + item.sessions,
      widgetSessions: acc.widgetSessions + item.widgetSessions,
    }),
    { cost: 0, tokens: 0, input: 0, output: 0, cacheRead: 0, cacheWrite: 0, events: 0, sessions: 0, widgetSessions: 0 },
  );
}

export const CLIENTS = ["all", ...USAGE_CLIENTS];
export const PERIODS = ["today", "7d", "30d"];
const PERIOD_DAYS = { today: 1, "7d": 7, "30d": 30 };

function sliceOf(client, period) {
  return daily.slice(DAYS - PERIOD_DAYS[period]).map((row) => row[client]);
}

function periodTotals(client, period) {
  return mergeTotals(sliceOf(client, period));
}

function peakOf(client, period) {
  const rows = daily.slice(DAYS - PERIOD_DAYS[period]);
  let best = rows[0];
  rows.forEach((row) => {
    if (row[client].cost > best[client].cost) best = row;
  });
  return { date: best.date, iso: best.iso, totals: best[client] };
}

// 模型构成：每个客户端有自己的模型，份额随周期轻微漂移，但四个模型的占比之和恒为 100%
const MODEL_DEFS = [
  { model: "gpt-5.6-sol", client: "codex", base: 0.62, tone: "model-a" },
  { model: "claude-opus-5", client: "claude", base: 0.14, tone: "model-b" },
  { model: "codex-auto-review", client: "codex", base: 0.16, tone: "model-c" },
  { model: "gpt-5.5", client: "codex", base: 0.08, tone: "model-d" },
  ...(INCLUDE_AGY ? [{ model: "gemini-4-neon-xhigh", client: "antigravity", base: 0.16, tone: "model-d" }] : []),
];

function modelsOf(client, period) {
  // 全部视图是两端之和，同一屏的模型金额与客户端金额因此加得起来。
  if (client === "all") {
    const total = periodTotals("all", period).tokens;
    return USAGE_CLIENTS
      .flatMap((name) => modelsOf(name, period))
      .map((model) => ({ ...model, share: total === 0 ? 0 : (model.tokens / total) * 100 }))
      .sort((left, right) => right.share - left.share);
  }
  return driftedModels(client, period);
}

function driftedModels(client, period) {
  const pool = MODEL_DEFS.filter((item) => client === "all" || item.client === client);
  const random = rng(PERIODS.indexOf(period) * 977 + CLIENTS.indexOf(client) * 31 + 5);
  const drifted = pool.map((item) => ({ ...item, raw: item.base * (0.82 + random() * 0.36) }));
  const sum = drifted.reduce((acc, item) => acc + item.raw, 0);
  const totals = periodTotals(client, period);
  return drifted
    .map((item) => ({
      model: item.model,
      client: item.client,
      tone: item.tone,
      share: (item.raw / sum) * 100,
      tokens: Math.round((item.raw / sum) * totals.tokens),
      cost: (item.raw / sum) * totals.cost,
    }))
    .sort((left, right) => right.share - left.share);
}

// 归因质量：可确定 / 推断 / 未归因。codex 的可确定比例略低于 claude。
const QUALITY_BASE = {
  all: [0.972, 0.026, 0.002],
  codex: [0.965, 0.032, 0.003],
  claude: [0.994, 0.006, 0],
  antigravity: [0, 0, 1],
};

function qualityOf(client, period) {
  const totals = periodTotals(client, period);
  const shares = QUALITY_BASE[client];
  const names = ["determinable", "inferred", "unattributed"];
  return names.map((quality, index) => ({
    quality,
    share: shares[index] * 100,
    cost: totals.cost * shares[index],
  }));
}

function providerQualityOf(client, period) {
  return ["codex", "claude"].filter((name) => client === "all" || name === client).map((client) => ({
    provider: client,
    cost: periodTotals(client, period).cost,
    share: QUALITY_BASE[client][0] * 100,
  }));
}

const PRICING_REASONS = ["model_unresolved"];
const PRICING = {
  all: { coverage: 98.6, unpricedEvents: 14, identifiers: ["customer-ranker-v1", "gpt-5.6-sol-preview"], reasons: PRICING_REASONS },
  codex: { coverage: 98.1, unpricedEvents: 14, identifiers: ["customer-ranker-v1", "gpt-5.6-sol-preview"], reasons: PRICING_REASONS },
  claude: { coverage: 100, unpricedEvents: 0, identifiers: [], reasons: [] },
  antigravity: { coverage: 80, unpricedEvents: 2, identifiers: ["gemini-fixture-unpriced"], reasons: PRICING_REASONS },
};

// 执行档。Claude 只有标准档；未知档位是没有读到档位证据的那一部分。
const TIERS = {
  all: [["standard", 0.81], ["fast", 0.16], ["unknown", 0.03]],
  codex: [["standard", 0.77], ["fast", 0.19], ["unknown", 0.04]],
  claude: [["standard", 1]],
  antigravity: [["unknown", 1]],
};

function tiersOf(client, period) {
  const totals = periodTotals(client, period);
  const tones = { standard: "model-a", fast: "model-b", unknown: "warn" };
  return TIERS[client].map(([tier, share]) => ({ tier, share: share * 100, cost: totals.cost * share, tone: tones[tier] }));
}

// 7x24 活动网格，近 30 天。最忙/最闲的星期由网格自己算出来，不另外写死。
function buildRhythm(client) {
  const random = rng(CLIENTS.indexOf(client) * 101 + 77);
  const cells = [];
  const dayWeight = WEEKDAY_WEIGHT;
  for (let weekday = 0; weekday < 7; weekday += 1) {
    for (let hour = 0; hour < 24; hour += 1) {
      const afternoon = Math.max(0, 1 - Math.abs(hour - 15) / 7);
      const morning = Math.max(0, 1 - Math.abs(hour - 10) / 5) * 0.55;
      const night = hour >= 22 || hour <= 1 ? 0.22 : 0;
      const shape = Math.max(afternoon, morning, night);
      const value = shape * dayWeight[weekday] * (0.72 + random() * 0.56);
      cells.push({ weekday, hour, intensity: Math.max(0, Math.min(5, Math.round(value * 5))) });
    }
  }
  const perDay = new Array(7).fill(0);
  cells.forEach((cell) => {
    perDay[cell.weekday] += cell.intensity;
  });
  const order = perDay.map((total, weekday) => ({ weekday, total })).sort((a, b) => b.total - a.total);
  const activeDays = daily.slice(DAYS - 30).filter((row) => row[client].cost > 0).length;
  const peakCell = cells.reduce((best, cell) => (cell.intensity > best.intensity ? cell : best), cells[0]);
  const peakHours = cells
    .filter((cell) => cell.weekday === peakCell.weekday && cell.intensity >= peakCell.intensity - 1)
    .map((cell) => cell.hour);
  return {
    cells,
    perDay,
    activeDays,
    busiestDay: order[0].weekday,
    quietestDay: order[order.length - 1].weekday,
    peakStart: Math.min(...peakHours),
    peakEnd: Math.max(...peakHours) + 1,
    longestStreak: longestStreak(client),
    lateNightShare: shareOfHours(cells, (hour) => hour >= 22 || hour <= 5),
    weekendShare: shareOfDays(perDay, [0, 6]),
  };
}

function longestStreak(client) {
  let best = 0;
  let run = 0;
  daily.forEach((row) => {
    if (row[client].cost > 0) {
      run += 1;
      best = Math.max(best, run);
    } else {
      run = 0;
    }
  });
  return best;
}

function shareOfHours(cells, predicate) {
  const total = cells.reduce((sum, cell) => sum + cell.intensity, 0);
  const part = cells.filter((cell) => predicate(cell.hour)).reduce((sum, cell) => sum + cell.intensity, 0);
  return total === 0 ? 0 : (part / total) * 100;
}

function shareOfDays(perDay, days) {
  const total = perDay.reduce((sum, value) => sum + value, 0);
  const part = days.reduce((sum, day) => sum + perDay[day], 0);
  return total === 0 ? 0 : (part / total) * 100;
}

// 会话。快照有 client / model / project / 起止时间，没有单条会话的成本，所以这里也不编成本。
// 会话按每天每客户端的会话数逐条生成，因此"今日 4 会话"与按项目分组之和永远相等——
// 两套口径各算各的，正是同一屏自相矛盾的来源。
const PROJECTS = ["agent-deck", "teslector", "ai-tools", "headroom", "codegraph"];
const TITLES = ["计价改用 models.dev", "菜单栏逐页确认", "新增规则组", "整理发布说明", "修复会话起止时间", "额度弹框对齐"];

// 会话分类在采集侧自动完成；这里按来源给出同样的结果：claude-mem 的观察会话、Codex 自动
// 评审、只跑本地命令的会话归辅助，其余归工作。
function sessionOrigin(client, random) {
  const draw = random();
  if (client === "antigravity") return { kind: "work", model: "gemini-4-neon-xhigh" };
  if (client === "codex") {
    if (draw < 0.1) return { kind: "auxiliary", model: null, project: "@codex-background", minutes: null };
    return draw < 0.3 ? { kind: "auxiliary", model: "codex-auto-review" } : { kind: "work", model: draw < 0.85 ? "gpt-5.6-sol" : "gpt-5.5" };
  }
  if (draw < 0.4) return { kind: "auxiliary", model: "claude-opus-5", project: "claude-mem" };
  if (draw < 0.52) return { kind: "auxiliary", model: null, project: "@claude-background", minutes: null };
  return { kind: "work", model: "claude-opus-5" };
}

function buildSessions() {
  const items = [];
  daily.forEach((row, dayIndex) => {
    USAGE_CLIENTS.forEach((client, clientIndex) => {
      const count = row[client].sessions;
      if (row[client].cost <= 0) return;
      const random = rng(dayIndex * 131 + clientIndex * 17 + 18);
      const naming = rng(dayIndex * 59 + clientIndex * 23 + 7);
      for (let index = 0; index < count; index += 1) {
        const origin = sessionOrigin(client, random);
        const duration = Math.round(origin.kind === "auxiliary" ? 2 + random() * 9 : 8 + random() * 126);
        // 今天的数据时刻是 14:30，会话都在它之前结束。
        const lastAt = new Date(row.date.getTime() + (14 * 60 + 27 - Math.floor(random() ** 2 * 420)) * 60e3);
        const bare = origin.kind === "work" && random() < 0.2;
        const named = naming();
        const title = origin.kind === "work" && named < 0.6 ? TITLES[Math.floor(named * 10)] : "";
        items.push({
          sessionId: `s-${row.iso}-${client}-${index}`,
          client,
          kind: origin.kind,
          model: origin.model,
          title,
          project: origin.project !== undefined ? origin.project : bare ? (client === "codex" ? "@chatgpt" : null) : PROJECTS[Math.floor(random() * PROJECTS.length)],
          firstAt: new Date(lastAt.getTime() - duration * 60e3),
          lastAt,
          minutes: origin.minutes === null || bare ? null : duration,
        });
      }
    });
  });
  return items.sort((left, right) => right.lastAt - left.lastAt);
}

const sessions = buildSessions();

export function sessionsOf(client, period) {
  const from = new Date(TODAY);
  from.setUTCDate(from.getUTCDate() - (PERIOD_DAYS[period] - 1));
  return sessions.filter(
    (item) => (client === "all" || item.client === client) && item.lastAt >= from,
  );
}

export function sessionStats(client, period) {
  const scoped = sessionsOf(client, period);
  return {
    count: scoped.length,
    projects: new Set(scoped.map(projectKey)).size,
  };
}

// 下面三块目前的投影里没有对应字段，是这一版原型提出的采集需求，界面上会明确标注。
// 未采集态：一份早于本能力的快照解码出来的样子。保留它，因为旧快照仍会命中这条路径。
export const PENDING_CAPTURE = {
  activity: [
    { key: "coding", share: 58, cost: 3.06, events: 24, tone: "model-a" },
    { key: "debugging", share: 21, cost: 1.11, events: 9, tone: "warn" },
    { key: "conversation", share: 12, cost: 0.63, events: 6, tone: "model-b" },
    { key: "delegation", share: 9, cost: 0.48, events: 4, tone: "model-c" },
  ],
  workflow: { firstEditMinutes: 2, filesTouched: 7, retries: 3, editsPerSession: 4, topFile: "tasks.md", topFileCount: 4 },
  tooling: { calls: 82, groups: 4, rows: [], topServer: "codegraph", topServerCalls: 5 },
};

// 已采集态。四个大类各自带子类，子类的 share/cost/events 之和等于所属大类。
// 工具那一块只有次数和占比：token 由 turn 消耗，工具调用本身不花钱，给它标金额
// 等于把一个归因当成实测值。活动类型的金额是成立的，它归给真正消耗 token 的 turn。
export const WORK_SIGNALS = {
  activity: [
    {
      key: "coding",
      share: 52,
      cost: 2.74,
      events: 21,
      tone: "model-a",
      sub: [
        { key: "feature", share: 24, cost: 1.26, events: 9 },
        { key: "refactoring", share: 13, cost: 0.69, events: 5 },
        { key: "testing", share: 9, cost: 0.47, events: 4 },
        { key: "maintenance", share: 6, cost: 0.32, events: 3 },
      ],
    },
    {
      key: "debugging",
      share: 24,
      cost: 1.27,
      events: 10,
      tone: "warn",
      sub: [
        { key: "investigation", share: 9, cost: 0.48, events: 4 },
        { key: "repair", share: 15, cost: 0.79, events: 6 },
      ],
    },
    {
      key: "conversation",
      share: 15,
      cost: 0.79,
      events: 8,
      tone: "model-b",
      sub: [
        { key: "exploration", share: 8, cost: 0.42, events: 4 },
        { key: "brainstorming", share: 4, cost: 0.21, events: 2 },
        { key: "planning", share: 3, cost: 0.16, events: 2 },
      ],
    },
    {
      key: "delegation",
      share: 9,
      cost: 0.48,
      events: 4,
      tone: "model-c",
      sub: [
        { key: "subagent", share: 6, cost: 0.32, events: 3 },
        { key: "workflow", share: 3, cost: 0.16, events: 1 },
      ],
    },
  ],
  workflow: {
    firstEditMinutes: 2,
    filesTouched: 7,
    // 返工：同一文件 编辑 -> 跑了个非查看类命令 -> 又编辑，计一次。
    retries: 3,
    editsPerSession: 4,
    topFile: "tasks.md",
    topFileCount: 4,
  },
  tooling: {
    calls: 82,
    groups: 4,
    rows: [
      { key: "bash", calls: 32, share: 39 },
      { key: "read", calls: 27, share: 33 },
      { key: "edit", calls: 14, share: 17 },
      { key: "mcp", calls: 9, share: 11 },
    ],
    topServer: "codegraph",
    topServerCalls: 5,
  },
};

// 默认标本带一条不需要处理的警告：它只进健康详情和页脚图标上的小点，不出警示条。
export const HEALTH = {
  status: "warning",
  problems: 1,
  warnings: 1,
  checks: [
    { name: "state_root_permissions", status: "ok" },
    { name: "provider_credential_key", status: "ok" },
    { name: "usage_index", status: "ok" },
    { name: "price_catalog", status: "ok" },
    { name: "session_index", status: "ok" },
    { name: "launchservices", status: "warning" },
  ],
};

// schema-version-signal 这一条件下 doctor 的返回。稳定码与两个版本号的键名由
// docs/topics/schema-version-signal/architecture.md 的 C1 与 C2 决定：码是
// `schema_ahead`（不是 `unknown_schema`——那个码同时还盖着三种元数据损坏，没有版本
// 对可报），库里的版本走既有的 `count`，这个二进制支持的版本走新增的 `supported_count`。
// 两个键名跟 wire 走，因为这两个对象就是那份 wire payload 的替身。
export const HEALTH_SCHEMA = {
  status: "unhealthy",
  problems: 1,
  warnings: 0,
  errors: 1,
  checks: [
    { name: "state_permissions", status: "ok" },
    { name: "state_lock", status: "ok" },
    { name: "database", status: "failed", code: "schema_ahead", count: 999, supported_count: 23 },
  ],
};

// 同一条件叠加其他问题：助手连不上（S2）＋另一项检查也没过（S4）。
// 第二项检查用 `hook_deliveries`，因为那是契约保证会与本条件同时出现的那一条：
// architecture.md 的 C5 规定 Hook 投递被本条件拒绝时留下一份有界记录，doctor 在
// 条件仍然成立时把它报成一条 warning，于是 health.problems 变成 2。
// 这一态存在的目的是并列比较排布——因由的位次、以及计数条什么时候才是信息。
export const HEALTH_SCHEMA_STACKED = {
  status: "unhealthy",
  problems: 2,
  warnings: 1,
  errors: 1,
  checks: [
    { name: "state_permissions", status: "ok" },
    { name: "state_lock", status: "ok" },
    { name: "hook_deliveries", status: "warning", code: "hook_deliveries_dropped", count: 137 },
    { name: "database", status: "failed", code: "schema_ahead", count: 999, supported_count: 23 },
  ],
};

export const PROVIDER = {
  routes: [
    { client: "codex", provider: "aigocode", viaWrapper: true },
    { client: "claude", provider: "official", viaWrapper: false },
  ],
  options: [
    { client: "codex", provider: "aigocode", credential: "Personal", viaWrapper: true, ready: true },
    { client: "codex", provider: "official", viaWrapper: false, ready: true },
    { client: "codex", provider: "relay-hk", credential: "Team Primary", viaWrapper: true, ready: true },
    { client: "codex", provider: "relay-hk", credential: "Team Backup", viaWrapper: false, ready: false, reasonCode: "credential_missing" },
    { client: "codex", provider: "international-support-gateway".repeat(3), credential: "SharedWorkspaceCredential".repeat(3), viaWrapper: true, ready: true },
    ...["team-api", "northstar", "relay-jp", "studio", "research", "review-lab", "edge-sg"]
      .map((provider) => ({ client: "codex", provider, viaWrapper: false, ready: true })),
    { client: "codex", provider: "legacy-proxy", viaWrapper: true, ready: false, reasonCode: "wrapper_not_configured" },
    { client: "claude", provider: "official", credential: "Personal", viaWrapper: false, ready: true },
    { client: "claude", provider: "relay-hk", credential: "Team Primary", viaWrapper: true, ready: true },
    { client: "claude", provider: "relay-hk", credential: "Team Backup", viaWrapper: false, ready: true },
    { client: "claude", provider: "aigocode", viaWrapper: true, ready: false, reasonCode: "wrapper_not_configured" },
  ],
};

export function scope(client, period) {
  const totals = periodTotals(client, period);
  const days = PERIOD_DAYS[period];
  const peak = peakOf(client, period);
  const series = daily.map((row) => ({ iso: row.iso, date: row.date, value: row[client].cost, totals: row[client] }));
  return {
    client,
    period,
    totals,
    averagePerDay: totals.cost / days,
    peak,
    cacheHitShare: totals.tokens === 0 ? 0 : (totals.cacheRead / totals.tokens) * 100,
    models: modelsOf(client, period),
    tiers: tiersOf(client, period),
    quality: qualityOf(client, period),
    providerQuality: providerQualityOf(client, period),
    pricing: PRICING[client],
    daily: series,
    window: series.slice(DAYS - days),
    tokenMix: [
      { key: "input", value: totals.input, tone: "model-a" },
      { key: "output", value: totals.output, tone: "model-b" },
      { key: "cacheRead", value: totals.cacheRead, tone: "model-c" },
      { key: "cacheWrite", value: totals.cacheWrite, tone: "warn" },
    ].map((item) => ({ ...item, share: totals.tokens === 0 ? 0 : (item.value / totals.tokens) * 100 })),
    clientSubtotals: USAGE_CLIENTS.map((name) => {
      const part = periodTotals(name, period);
      return { client: name, cost: part.cost, pricingComplete: PRICING[name].unpricedEvents === 0, tokens: part.tokens, share: totals.tokens === 0 ? 0 : (part.tokens / periodTotals("all", period).tokens) * 100 };
    }),
    sessions: sessionStats(client, period),
    pricingComplete: PRICING[client].unpricedEvents === 0,
  };
}

// 小组件不在本轮裁决范围：会话数与模型分布沿用改前的样本，画面因此与改前一致。
export function widgetScope(client, period) {
  const view = scope(client, period);
  return {
    ...view,
    totals: { ...view.totals, sessions: view.totals.widgetSessions },
    models: driftedModels(client, period),
  };
}

export const rhythm = Object.fromEntries(CLIENTS.map((client) => [client, buildRhythm(client)]));

// 趋势图按周期换用不同的桶：今日按小时，7 天与 30 天按日
export function buckets(client, period) {
  if (period !== "today") {
    return scope(client, period).window.map((row) => ({
      key: row.iso,
      date: row.date,
      cost: row.value,
      totals: row.totals,
      kind: "day",
    }));
  }
  const totals = periodTotals(client, "today");
  const random = rng(9091 + CLIENTS.indexOf(client));
  const shape = [];
  for (let hour = 0; hour < 24; hour += 1) {
    const afternoon = Math.max(0, 1 - Math.abs(hour - 15) / 7);
    const morning = Math.max(0, 1 - Math.abs(hour - 10) / 5) * 0.6;
    shape.push(Math.max(afternoon, morning) * (0.55 + random() * 0.85) * (hour > 17 ? 0.25 : 1));
  }
  const sum = shape.reduce((acc, value) => acc + value, 0);
  return shape.map((value, hour) => ({
    key: `h${hour}`,
    hour,
    cost: (value / sum) * totals.cost,
    totals: {
      cost: (value / sum) * totals.cost,
      tokens: Math.round((value / sum) * totals.tokens),
      events: Math.max(1, Math.round((value / sum) * totals.events)),
    },
    kind: "hour",
  }));
}

export const meta = { today: TODAY, days: DAYS, firstDate: daily[0].date, lastDate: daily[DAYS - 1].date };

/* ------------------------------------------------------------------ 订阅额度 */

// 订阅额度。字段名跟 wire 走，因为这个对象就是那份 wire payload 的替身——
// 与 HEALTH_SCHEMA 同样的理由：一个能被 diff 的对象，比一段描述更能评审。
//
// 三种 reset 语义在结构上就分开，不靠文案区分：
//   resets_at         窗口自然重置的时刻（每个 window 自带）
//   reset_allowance   官方给的重置次数（只有 Codex 有）
//   observed_reset_at AgentDeck 本地观察到 used_percent 掉下去的时刻
// 把任意两个画进同一行，就是 requirements.md「三类 reset 保持分离」那条的反例。
//
// 每个字段的缺失都必须带原因：`null` 加一个 *_reason，而不是 0 或者不渲染这一行。
// 例外是 reset_allowance：为 null 时菜单栏与 CLI 文本都不画这一行，两端同一规则；
// reset_allowance_reason 仍留在数据与 CLI JSON 里。
// Claude 不报 plan 与重置次数，这是产品事实，不是数据没准备好。

const QUOTA_NOW = Date.UTC(2026, 7, 18, 14, 30) / 1000; // 与 TODAY 同一天，便于对齐倒计时
const LONG_PLAN_NAME = "A".repeat(64);

// 未报告的原因取值。闭集，界面据此选文案，不接受自由文本。
export const QUOTA_REASONS = [
  "not_reported", // 客户端根本不提供这个字段
  "not_official", // 当前 provider 不是 official，不探测
  "never_probed", // 还没成功探测过
  "probe_failed", // 探测失败（子进程非零退出、超时）
  "parse_failed", // 拿到输出但形状不认识
  "not_consented", // statusline 通路未获用户同意
  "probe_disabled", // 用户把「读取额度」关掉了，什么都没问
];

// 厂商给出的额度名原样显示，这个机制不变。示例数据里的专属额度名是中性占位，
// 原型有中英两种语言，所以各写一份；CLI 输出只有英文，取 label。
export const SAMPLE_LIMIT_LABEL = { label: "Sample model limit", label_zh: "专属额度示例" };
export const vendorLabel = (window, dict) => (dict.locale.startsWith("zh") && window.label_zh) || window.label;

function codexClient(overrides = {}) {
  return {
    client: "codex",
    applicable: true,
    source: "codex_app_server",
    observed_at: QUOTA_NOW,
    stale: false,
    plan: "prolite",
    plan_reason: null,
    plan_display: {
      state: "known",
      name: "ChatGPT Pro 100",
      short_name: "Pro 100",
      basis: "mapping",
      source: "codex_rate_limits",
      raw: [{ field: "planType", value: "prolite" }],
      reason: null,
    },
    failure_detail: null,
    quota_context: null,
    identity: {
      state: "identified",
      unknown_reason: null,
      freshness: "current",
      current_until: QUOTA_NOW + 600,
      observed_at: QUOTA_NOW - 120,
      attempted_at: QUOTA_NOW - 120,
      failure: null,
      failure_at: null,
      source: "codex_account_read",
      email_masked: "a***e@example.test",
      organization_name: "Acme Studio",
      organization_kind: "workspace",
      quota_association: "unconfirmed",
      plan_display: {
        state: "known",
        name: "ChatGPT Pro 100",
        short_name: "Pro 100",
        basis: "mapping",
        source: "codex_account_read",
        raw: [{ field: "planType", value: "prolite" }],
        reason: null,
      },
    },
    windows: [
      {
        key: "codex",
        label: null, // 主限额没有 limit_name，界面回落到客户端名
        window_minutes: 10080,
        used_percent: 79,
        resets_at: QUOTA_NOW + 5 * 86400 + 3 * 3600,
      },
      {
        key: "codex_bengalfox",
        ...SAMPLE_LIMIT_LABEL,
        window_minutes: 300,
        used_percent: 12,
        resets_at: QUOTA_NOW + 2 * 3600 + 40 * 60,
      },
      {
        key: "codex_bengalfox_secondary",
        ...SAMPLE_LIMIT_LABEL,
        window_minutes: 10080,
        used_percent: 4,
        resets_at: QUOTA_NOW + 6 * 86400,
      },
    ],
    // remaining 有值，total 没有：厂商只列当前可见的额度，
    // 算不出总数就不算，requirements.md 的开放问题 1。
    reset_allowance: {
      remaining: 3,
      total: null,
      total_reason: "not_reported",
      // 明细来自 rateLimitResetCredits.credits[]。id 与 description 不进界面：
      // 前者是账号内标识，后者是厂商营销文案。
      credits: [
        { key: "c1", title: "Full reset", status: "available", granted_at: QUOTA_NOW - 18 * 86400, expires_at: QUOTA_NOW + 12 * 86400 },
        { key: "c2", title: "Full reset", status: "available", granted_at: QUOTA_NOW - 5 * 86400, expires_at: QUOTA_NOW + 25 * 86400 },
        { key: "c3", title: "Full reset", status: "available", granted_at: QUOTA_NOW - 4 * 86400, expires_at: QUOTA_NOW + 26 * 86400 },
      ],
    },
    reset_allowance_reason: null,
    billing: { has_credits: false, unlimited: false, balance: "0" },
    account_id: "codex-account-a",
    // Codex 回了 accountId，归属可确认；Claude 两条通路都没有，见下。
    attribution_confirmed: true,
    observed_reset_at: QUOTA_NOW - 4 * 86400,
    ...overrides,
  };
}

function claudeClient(overrides = {}) {
  return {
    client: "claude",
    applicable: true,
    source: "claude_statusline",
    observed_at: QUOTA_NOW - 90,
    stale: false,
    plan: null,
    plan_reason: "not_reported",
    plan_display: null,
    failure_detail: null,
    quota_context: null,
    identity: {
      state: "identified",
      unknown_reason: null,
      freshness: "current",
      current_until: QUOTA_NOW + 600,
      observed_at: QUOTA_NOW - 120,
      attempted_at: QUOTA_NOW - 120,
      failure: null,
      failure_at: null,
      source: "claude_auth_status",
      email_masked: "c***e@example.test",
      organization_name: "Kitdine Labs",
      organization_kind: "organization",
      quota_association: null,
      plan_display: {
        state: "known",
        name: "Claude Pro",
        short_name: "Pro",
        basis: "mapping",
        source: "claude_auth_status",
        raw: [{ field: "subscriptionType", value: "pro" }],
        reason: null,
      },
    },
    windows: [
      { key: "five_hour", label: null, window_minutes: 300, used_percent: 22, resets_at: QUOTA_NOW + 3 * 3600 + 20 * 60 },
      { key: "seven_day", label: null, window_minutes: 10080, used_percent: 3, resets_at: QUOTA_NOW + 6 * 86400 + 5 * 3600 },
    ],
    reset_allowance: null,
    reset_allowance_reason: "not_reported",
    billing: null,
    account_id: null,
    // Claude 没有账号标识可拿。这不是"暂时缺数据"，是产品已接受的降级，
    // 界面必须把它说出来——requirements.md 的 Named gap 与验收 11。
    attribution_confirmed: false,
    observed_reset_at: null,
    ...overrides,
  };
}

// 变体。默认这一支必须与 PROVIDER.routes 一致：那份 fixture 给 Codex 选的是
// aigocode，所以默认状态下 Codex 根本不该被探测。这不是"数据缺失"，是本主题
// 最重要的那条门禁规则——非 official 不探测——在默认标本上就该看得见。
//
// 需要 Codex 满额报告的变体自带 routes 覆盖，页脚跟着同一个对象走，
// 两者因此无法各说各话。
const AIGOCODE_ROUTES = [
  { client: "codex", provider: "aigocode", viaWrapper: true },
  { client: "claude", provider: "official", viaWrapper: false },
];

const OFFICIAL_ROUTES = [
  { client: "codex", provider: "official", viaWrapper: false },
  { client: "claude", provider: "official", viaWrapper: false },
];

const CODEX_NOT_OFFICIAL = codexClient({
  applicable: false,
  source: null,
  plan: null,
  plan_reason: "not_official",
  plan_display: null,
  identity: null,
  quota_context: null,
  windows: [],
  reset_allowance: null,
  reset_allowance_reason: "not_official",
  billing: null,
  account_id: null,
  observed_at: null,
  observed_reset_at: null,
});

// claude-local-quota：Claude 额度本地优先。确认态与未确认态的窗口和百分比完全相同，
// 只差归属证据——确认态每个显示窗口都有同账号证据；未确认态缺证据的是 5 小时窗：
// 它来自一次没有取到账号比较值的 StatusLine 捕获。界面不标出是哪一个窗口。
// 按模型的窗口沿用 Codex 多额度行的形状：额度名进 label，跨度进 window_minutes。
//
// 名称按架构定稿：额度来源 claude_local_cache，按模型窗口键 seven_day_model:<slug>
// （architecture.md A4），本地文件的身份来源与套餐来源 claude_local_config（A2、A3）。
const [CLAUDE_FIVE_HOUR, CLAUDE_SEVEN_DAY] = claudeClient().windows;
const CLAUDE_LOCAL_WINDOWS = [
  CLAUDE_FIVE_HOUR,
  { ...CLAUDE_SEVEN_DAY, used_percent: 18 },
  // 刻意让按模型窗口成为最紧的那个：small 尺寸才会显示带额度名的标签。
  { key: "seven_day_model:fable", label: "Fable", window_minutes: 10080, used_percent: 41, resets_at: CLAUDE_SEVEN_DAY.resets_at },
];

// StatusLine 的值要在窗口合并里胜出又不改变卡片来源行（来源行取最新窗口的来源），
// 只有一种情形：这次缓存读取没有 5 小时项，且捕获早于缓存的读取时刻。
const CLAUDE_UNPROVEN_WINDOWS = [
  { ...CLAUDE_FIVE_HOUR, source: "claude_statusline", observed_at: QUOTA_NOW - 150 },
  ...CLAUDE_LOCAL_WINDOWS.slice(1),
];

const CLAUDE_MAX_5X_PLAN = {
  state: "known",
  name: "Claude Max 5x",
  short_name: "Max 5x",
  basis: "mapping",
  source: "claude_local_config",
  raw: [
    { field: "organizationType", value: "claude_max" },
    { field: "organizationRateLimitTier", value: "default_claude_max_5x" },
  ],
  reason: null,
};

// 合成的未收录组合：不映射、不判冲突。可见短文按既有 raw_only 规则取第一个原值。
const CLAUDE_UNMAPPED_PLAN = {
  state: "raw_only",
  name: "claude_team",
  short_name: "claude_team",
  basis: "raw",
  source: "claude_local_config",
  raw: [
    { field: "organizationType", value: "claude_team" },
    { field: "organizationRateLimitTier", value: "default_claude_team" },
  ],
  reason: null,
};

// 容量标本：未确认态再加一个长名字的按模型周窗口，共四个窗口。
const CLAUDE_MANY_MODEL_WINDOWS = [
  ...CLAUDE_UNPROVEN_WINDOWS,
  { key: "seven_day_model:opus-5-5-1m-context", label: "Opus 5.5 (1M context)", window_minutes: 10080, used_percent: 9, resets_at: CLAUDE_SEVEN_DAY.resets_at },
];

function claudeLocalClient({ confirmed, plan = CLAUDE_MAX_5X_PLAN, windows = confirmed ? CLAUDE_LOCAL_WINDOWS : CLAUDE_UNPROVEN_WINDOWS }) {
  const base = claudeClient();
  return claudeClient({
    source: "claude_local_cache",
    attribution_confirmed: confirmed,
    windows,
    identity: {
      ...base.identity,
      source: "claude_local_config",
      quota_association: confirmed ? "confirmed" : "unconfirmed",
      plan_display: plan,
    },
  });
}

// 身份变化：卡片按既有 contextChanged 的样子失效，身份区域是新识别的登录。新身份
// 已识别而卡上没有任何带证据的窗口，所以关联取 unconfirmed。
function claudeLocalContextChangedClient() {
  return claudeClient({
    // 原型的既有状态沿用原有呈现；这个定稿状态按原生门控画无窗口卡片（A9），见
    // Popover.jsx 的 nativeEmptyCard。标记只给原型用，不是 wire 字段。
    native_empty_card: true,
    source: null,
    observed_at: null,
    windows: [],
    reset_allowance: null,
    reset_allowance_reason: "not_reported",
    observed_reset_at: null,
    quota_context: { invalidated_at: QUOTA_NOW - 60, reason: "context_changed" },
    identity: {
      ...claudeClient().identity,
      observed_at: QUOTA_NOW - 60,
      attempted_at: QUOTA_NOW - 60,
      source: "claude_local_config",
      email_masked: "n***w@example.test",
      quota_association: "unconfirmed",
      plan_display: CLAUDE_MAX_5X_PLAN,
    },
  });
}

// Codex Plus：主限额同时有 5 小时与 7 天两个窗口。采样账号是 prolite，主限额
// 只回了 7 天窗，照着它写死会得到一个「主限额没有 5 小时窗」的错误契约。
const CODEX_PLUS = codexClient({
  plan: "plus",
  plan_display: {
    state: "raw_only",
    name: "plus",
    short_name: "plus",
    basis: "raw",
    source: "codex_rate_limits",
    raw: [{ field: "planType", value: "plus" }],
    reason: null,
  },
  identity: {
    state: "identified",
    unknown_reason: null,
    freshness: "current",
    current_until: QUOTA_NOW + 600,
    observed_at: QUOTA_NOW - 120,
    attempted_at: QUOTA_NOW - 120,
    failure: null,
    failure_at: null,
    source: "codex_account_read",
    email_masked: "a***e@example.test",
    organization_name: "Acme Studio",
    organization_kind: "workspace",
    quota_association: "unconfirmed",
    plan_display: {
      state: "raw_only",
      name: "plus",
      short_name: "plus",
      basis: "raw",
      source: "codex_account_read",
      raw: [{ field: "planType", value: "plus" }],
      reason: null,
    },
  },
  windows: [
    { key: "codex_primary", label: null, window_minutes: 300, used_percent: 45, resets_at: QUOTA_NOW + 3 * 3600 + 10 * 60 },
    { key: "codex_secondary", label: null, window_minutes: 10080, used_percent: 62, resets_at: QUOTA_NOW + 4 * 86400 },
    { key: "codex_bengalfox_primary", ...SAMPLE_LIMIT_LABEL, window_minutes: 300, used_percent: 12, resets_at: QUOTA_NOW + 2 * 3600 + 40 * 60 },
    { key: "codex_bengalfox_secondary", ...SAMPLE_LIMIT_LABEL, window_minutes: 10080, used_percent: 4, resets_at: QUOTA_NOW + 6 * 86400 },
  ],
});

// 小组件版式标本的舞台参数（只在小组件页读取，不带参数时载荷原样返回）：
//   claudeRows=N / codexRows=N 让该端恰好有 N 个窗口，先用状态自带的窗口，再从下面补；
//                                codexRows=1 是现实中最常见的只有 7 天窗，codexRows=2 是
//                                Plus 的 5 小时窗与 7 天窗，两者都没有按额度命名的行；
//   solo=claude / solo=codex     另一端走非 official，large 只剩这一个端块。
const SPECIMEN_EXTRA_WINDOWS = {
  claude: [
    ["seven_day_model:opus-5-5-1m-context", { label: "Opus 5.5 (1M context)" }, 9],
    ["seven_day_model:sonnet-5-5", { label: "Sonnet 5.5" }, 27],
    ["seven_day_model:haiku-5-5", { label: "Haiku 5.5" }, 6],
  ],
  codex: ["B", "C", "D"].map((tag, index) => [
    `codex_sample_${tag.toLowerCase()}`,
    { label: `${SAMPLE_LIMIT_LABEL.label} ${tag}`, label_zh: `${SAMPLE_LIMIT_LABEL.label_zh} ${tag}` },
    31 + index * 7,
  ]),
};

export function specimenQuota(payload, params) {
  const solo = ["claude", "codex"].includes(params.get("solo")) ? params.get("solo") : null;
  const wanted = { claude: Number(params.get("claudeRows")) || 0, codex: Number(params.get("codexRows")) || 0 };
  if (!solo && !wanted.claude && !wanted.codex) return payload;
  return {
    ...payload,
    clients: payload.clients.map((client) => {
      if (solo && client.client !== solo) return { ...client, applicable: false, windows: [], identity: null };
      const count = wanted[client.client];
      if (!count || client.windows.length === 0) return client;
      if (client.client === "codex" && count <= 2) {
        const main = CODEX_PLUS.windows.filter((window) => !window.label);
        return count === 2
          ? { ...CODEX_PLUS, windows: main }
          : { ...client, windows: client.windows.filter((window) => !window.label && window.window_minutes === 10080).slice(0, 1) };
      }
      const present = new Set(client.windows.map((window) => window.key));
      const resetsAt = client.windows[client.windows.length - 1].resets_at;
      const extra = SPECIMEN_EXTRA_WINDOWS[client.client]
        .filter(([key]) => !present.has(key))
        .map(([key, label, used]) => ({ key, ...label, window_minutes: 10080, used_percent: used, resets_at: resetsAt }));
      return { ...client, windows: [...client.windows, ...extra].slice(0, count) };
    }),
  };
}

// 本主题状态里的 Codex 用现实中最常见的形态：只有一个 7 天窗，没有按额度命名的行
// （ux/widget.md「主要场景优先」）。codexClient() 为其他主题的状态共用，保持原样。
const CODEX_WEEKLY_ONLY = codexClient({ windows: codexClient().windows.filter((window) => !window.label) });

// 统一卡片真实场景样例：两端均为 official、已确认同账号，只有数据不同。
const UNIFIED_REAL_CODEX = codexClient({
  observed_at: QUOTA_NOW,
  windows: [
    { key: "codex", label: null, window_minutes: 10080, used_percent: 91, resets_at: QUOTA_NOW + 22 * 3600 },
  ],
  observed_reset_at: QUOTA_NOW - 4 * 86400,
  attribution_confirmed: true,
  identity: {
    ...codexClient().identity,
    email_masked: "k***e@example.test",
    organization_name: "Acme Studio",
    organization_kind: "workspace",
    quota_association: "confirmed",
  },
});

const UNIFIED_REAL_CLAUDE = claudeLocalClient({
  confirmed: true,
  plan: CLAUDE_MAX_5X_PLAN,
  windows: [
    { key: "five_hour", label: null, window_minutes: 300, used_percent: 10, resets_at: QUOTA_NOW + 2 * 3600 },
    { key: "seven_day", label: null, window_minutes: 10080, used_percent: 5, resets_at: QUOTA_NOW + 6 * 86400 + 18 * 3600 },
    { key: "seven_day_model:fable", label: "Fable", window_minutes: 10080, used_percent: 0, resets_at: QUOTA_NOW + 6 * 86400 + 18 * 3600 },
  ],
});
UNIFIED_REAL_CLAUDE.observed_reset_at = QUOTA_NOW - 2 * 3600;

export const QUOTA_VARIANTS = {
  // 默认：Codex 走第三方 provider，不探测；Claude 是 official，走状态栏
  normal: { routes: AIGOCODE_ROUTES, clients: [CODEX_NOT_OFFICIAL, claudeClient()] },

  // 统一卡片真实场景：Codex Pro 100 单周窗 + 剩 3 次，Claude Max 5x 三窗 + 本地重置，均已确认
  unifiedReal: { routes: OFFICIAL_ROUTES, clients: [UNIFIED_REAL_CODEX, UNIFIED_REAL_CLAUDE] },

  // 两侧都是 official，Codex 满额报告——这一支才是字段最全的标本
  bothOfficial: { routes: OFFICIAL_ROUTES, clients: [codexClient(), claudeClient()] },

  // Codex Plus：主限额的 5 小时窗与 7 天窗都在，共四个窗口
  codexPlus: { routes: OFFICIAL_ROUTES, clients: [CODEX_PLUS, claudeClient()] },

  // claude-local-quota：每个显示窗口都有同账号证据 / 其中一个没有 / 身份变化后失效 / 未收录的套餐组合 / 多个按模型窗口
  claudeLocalConfirmed: { routes: OFFICIAL_ROUTES, clients: [CODEX_WEEKLY_ONLY, claudeLocalClient({ confirmed: true })] },
  claudeLocalUnconfirmed: { routes: OFFICIAL_ROUTES, clients: [CODEX_WEEKLY_ONLY, claudeLocalClient({ confirmed: false })] },
  claudeLocalContextChanged: { routes: OFFICIAL_ROUTES, clients: [CODEX_WEEKLY_ONLY, claudeLocalContextChangedClient()] },
  claudeLocalRawPlan: { routes: OFFICIAL_ROUTES, clients: [CODEX_WEEKLY_ONLY, claudeLocalClient({ confirmed: true, plan: CLAUDE_UNMAPPED_PLAN })] },
  claudeLocalManyModels: { routes: OFFICIAL_ROUTES, clients: [CODEX_WEEKLY_ONLY, claudeLocalClient({ confirmed: false, windows: CLAUDE_MANY_MODEL_WINDOWS })] },
  // /usage 普通探测失败（不是解析失败），发生在这次有效的本地读取之后，此前的缓存窗口
  // 保留。归属按保留窗口与当前身份计算：窗口都有证据、身份是当前的，所以仍是已确认。
  // 之后若读到观测时间更新的有效缓存，失败行就被取代。
  claudeLocalUsageFailedRetained: { routes: OFFICIAL_ROUTES, clients: [CODEX_WEEKLY_ONLY, { ...claudeLocalClient({ confirmed: true }), failure: "probe_failed" }] },

  // 边界：额度侧来源冲突与原值不可安全显示的提示，以及两个同跨度、前缀相同的长名称。
  quotaEdgeCases: {
    routes: OFFICIAL_ROUTES,
    clients: [
      { ...CODEX_WEEKLY_ONLY, plan_display: { state: "conflict", name: null, short_name: null, raw: [{ field: "planType", value: "pro" }, { field: "accountPlan", value: "plus" }] } },
      {
        ...claudeLocalClient({
          confirmed: true,
          windows: [
            ...CLAUDE_LOCAL_WINDOWS,
            { key: "seven_day_model:long-a", label: "Extraordinarily Long Model Family Preview Alpha", window_minutes: 10080, used_percent: 12, resets_at: CLAUDE_SEVEN_DAY.resets_at },
            { key: "seven_day_model:long-b", label: "Extraordinarily Long Model Family Preview Beta", window_minutes: 10080, used_percent: 7, resets_at: CLAUDE_SEVEN_DAY.resets_at },
          ],
        }),
        plan_display: { state: "missing", name: null, short_name: null, raw: [], reason: "unsafe_value" },
      },
    ],
  },

  // Claude 未同意状态栏通路，回落到 /usage 散文
  prose: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient(),
      claudeClient({ source: "claude_usage_prose", observed_at: QUOTA_NOW - 240 }),
    ],
  },

  // 散文形状变了：拿到输出但读不懂。不吐半个数，也不把旧值当现值。
  parseFailed: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient(),
      claudeClient({
        source: "claude_usage_prose",
        windows: [],
        failure: "parse_failed",
        failure_detail: "shape_invalid",
        observed_at: QUOTA_NOW - 20,
      }),
    ],
  },

  // M7b：缺少约定的额度行
  parseFailedMissingLine: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient(),
      claudeClient({
        source: "claude_usage_prose",
        windows: [],
        failure: "parse_failed",
        failure_detail: "missing_line",
        observed_at: QUOTA_NOW - 30,
      }),
    ],
  },

  // M7c：重置时间或时区无法解析
  parseFailedTimezone: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient(),
      claudeClient({
        source: "claude_usage_prose",
        windows: [],
        failure: "parse_failed",
        failure_detail: "timezone_unresolved",
        observed_at: QUOTA_NOW - 30,
      }),
    ],
  },

  // 两侧都过期：数字还在，但必须标为陈旧并带观察时刻
  stale: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient({ stale: true, observed_at: QUOTA_NOW - 3 * 3600 }),
      claudeClient({ stale: true, observed_at: QUOTA_NOW - 5 * 3600 }),
    ],
  },

  // 重置明细：普通到期、临近到期、来源给出的未知标题、已使用。
  resetDetails: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient({
        reset_allowance: {
          remaining: 3,
          total: null,
          total_reason: "not_reported",
          credits: [
            { key: "c1", title: "Full reset", status: "available", granted_at: QUOTA_NOW - 18 * 86400, expires_at: QUOTA_NOW + 12 * 86400 + 8 * 3600 },
            { key: "c2", title: "Full reset", status: "available", granted_at: QUOTA_NOW - 28 * 86400, expires_at: QUOTA_NOW + 2 * 86400 + 6 * 3600 },
            { key: "c3", title: "Goodwill reset", status: "available", granted_at: QUOTA_NOW - 4 * 86400, expires_at: QUOTA_NOW + 25 * 86400 + 16 * 3600 },
            { key: "c4", title: "Full reset", status: "used", granted_at: QUOTA_NOW - 30 * 86400, expires_at: QUOTA_NOW + 86400 },
          ],
        },
      }),
      claudeClient(),
    ],
  },

  // 用户把「读取额度」关掉了。与"门禁不适用"和"探测失败"都不是一回事：
  // 什么都没问，而且开关就在设置里。已读到的观测仍在库里，只是不展示。
  readingOff: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient({
        source: null,
        observed_at: null,
        windows: [],
        plan: null,
        plan_reason: "probe_disabled",
        plan_display: null,
        identity: null,
        quota_context: null,
        reset_allowance: null,
        reset_allowance_reason: "probe_disabled",
        billing: null,
        observed_reset_at: null,
        failure: "probe_disabled",
      }),
      claudeClient({
        source: null,
        observed_at: null,
        windows: [],
        plan_display: null,
        identity: null,
        quota_context: null,
        reset_allowance_reason: "probe_disabled",
        failure: "probe_disabled",
      }),
    ],
  },

  // 从未成功探测过。与"探测失败"是两件事，文案不同。
  neverProbed: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient({
        source: null,
        observed_at: null,
        windows: [],
        plan: null,
        plan_reason: "never_probed",
        plan_display: null,
        identity: null,
        quota_context: null,
        reset_allowance: null,
        reset_allowance_reason: "never_probed",
        billing: null,
        observed_reset_at: null,
        failure: "never_probed",
      }),
      claudeClient({
        source: null,
        observed_at: null,
        windows: [],
        plan_display: null,
        identity: null,
        quota_context: null,
        reset_allowance_reason: "never_probed",
        failure: "never_probed",
      }),
    ],
  },

  // M1：两端身份已识别；Codex 与额度的账号关联未确认
  identityUnconfirmed: {
    routes: OFFICIAL_ROUTES,
    clients: [codexClient(), claudeClient()],
  },

  // M2：共同键当前未证实，仅用于状态覆盖
  identityConfirmed: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient({
        identity: {
          ...codexClient().identity,
          quota_association: "confirmed",
        },
      }),
      claudeClient(),
    ],
  },

  // M3：身份未知 / 上次读取（Codex 有旧值但本轮探测失败，Claude 无旧值且字段不完整）
  identityUnknown: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient({
        identity: {
          ...codexClient().identity,
          state: "unknown",
          unknown_reason: "probe_failed",
          freshness: "last_read",
          current_until: null,
          observed_at: QUOTA_NOW - 3 * 3600,
          attempted_at: QUOTA_NOW - 60,
          failure: "probe_failed",
          failure_at: QUOTA_NOW - 60,
          quota_association: null,
        },
      }),
      claudeClient({
        identity: {
          state: "unknown",
          unknown_reason: "incomparable",
          freshness: "last_read",
          current_until: null,
          observed_at: null,
          attempted_at: QUOTA_NOW - 60,
          failure: "incomparable",
          failure_at: QUOTA_NOW - 60,
          source: "claude_auth_status",
          email_masked: null,
          organization_name: null,
          organization_kind: null,
          quota_association: null,
          plan_display: null,
        },
      }),
    ],
  },

  // 邮箱过期（无探测失败，但 current_until 已过）：Widget large 隐藏邮箱，Popover 标为上次识别的登录
  expiredMailbox: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient({
        identity: {
          ...codexClient().identity,
          freshness: "current",
          current_until: QUOTA_NOW - 60,
          observed_at: QUOTA_NOW - 3 * 3600,
          attempted_at: QUOTA_NOW - 3 * 3600,
        },
      }),
      claudeClient({
        identity: {
          ...claudeClient().identity,
          freshness: "current",
          current_until: QUOTA_NOW - 60,
          observed_at: QUOTA_NOW - 3 * 3600,
          attempted_at: QUOTA_NOW - 3 * 3600,
        },
      }),
    ],
  },

  // M4：Claude 登录上下文变化，旧额度已失效并被主动丢弃
  contextChanged: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient(),
      claudeClient({
        source: null,
        observed_at: null,
        windows: [],
        reset_allowance: null,
        reset_allowance_reason: "not_reported",
        observed_reset_at: null,
        quota_context: {
          invalidated_at: QUOTA_NOW - 60,
          reason: "context_changed",
        },
        identity: {
          state: "identified",
          unknown_reason: null,
          freshness: "current",
          current_until: QUOTA_NOW + 600,
          observed_at: QUOTA_NOW - 60,
          attempted_at: QUOTA_NOW - 60,
          failure: null,
          failure_at: null,
          source: "claude_auth_status",
          email_masked: "n***w@example.test",
          organization_name: "Kitdine Labs",
          organization_kind: "organization",
          quota_association: null,
          plan_display: {
            state: "known",
            name: "Claude Pro",
            short_name: "Pro",
            basis: "mapping",
            source: "claude_auth_status",
            raw: [{ field: "subscriptionType", value: "pro" }],
            reason: null,
          },
        },
      }),
    ],
  },

  // M5b：Claude 切换为 API key / 非订阅登录（旧额度失效）；Codex 仍有效（D3）
  claudeApiKey: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient(),
      claudeClient({
        source: null,
        observed_at: null,
        windows: [],
        reset_allowance: null,
        reset_allowance_reason: "not_reported",
        observed_reset_at: null,
        quota_context: {
          invalidated_at: QUOTA_NOW - 60,
          reason: "non_subscription",
        },
        identity: {
          state: "non_subscription",
          unknown_reason: null,
          freshness: "current",
          current_until: QUOTA_NOW + 600,
          observed_at: QUOTA_NOW - 60,
          attempted_at: QUOTA_NOW - 60,
          failure: null,
          failure_at: null,
          source: "claude_auth_status",
          email_masked: null,
          organization_name: null,
          organization_kind: null,
          quota_association: null,
          plan_display: null,
        },
      }),
    ],
  },

  // 关联秘密重置导致无法与此前登录比较（identity_key_reset）
  contextKeyReset: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient(),
      claudeClient({
        source: null,
        observed_at: null,
        windows: [],
        reset_allowance: null,
        reset_allowance_reason: "not_reported",
        observed_reset_at: null,
        quota_context: {
          invalidated_at: QUOTA_NOW - 60,
          reason: "identity_key_reset",
        },
        identity: {
          state: "identified",
          unknown_reason: null,
          freshness: "current",
          current_until: QUOTA_NOW + 600,
          observed_at: QUOTA_NOW - 60,
          attempted_at: QUOTA_NOW - 60,
          failure: null,
          failure_at: null,
          source: "claude_auth_status",
          email_masked: "n***w@example.test",
          organization_name: "Kitdine Labs",
          organization_kind: "organization",
          quota_association: null,
          plan_display: {
            state: "known",
            name: "Claude Pro",
            short_name: "Pro",
            basis: "mapping",
            source: "claude_auth_status",
            raw: [{ field: "subscriptionType", value: "pro" }],
            reason: null,
          },
        },
      }),
    ],
  },

  // A5.6：失效后首次成功获取新鲜 usage（清空 quota_context，恢复新窗口且归属仍未确认）
  contextRecovered: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient(),
      claudeClient({
        source: "claude_usage_prose",
        observed_at: QUOTA_NOW - 15,
        quota_context: null,
        windows: [
          { key: "five_hour", label: null, window_minutes: 300, used_percent: 8, resets_at: QUOTA_NOW + 4 * 3600 + 45 * 60 },
          { key: "seven_day", label: null, window_minutes: 10080, used_percent: 2, resets_at: QUOTA_NOW + 6 * 86400 + 22 * 3600 },
        ],
        identity: {
          state: "identified",
          unknown_reason: null,
          freshness: "current",
          current_until: QUOTA_NOW + 600,
          observed_at: QUOTA_NOW - 15,
          attempted_at: QUOTA_NOW - 15,
          failure: null,
          failure_at: null,
          source: "claude_auth_status",
          email_masked: "n***w@example.test",
          organization_name: "Kitdine Labs",
          organization_kind: "organization",
          quota_association: null,
          plan_display: {
            state: "known",
            name: "Claude Pro",
            short_name: "Pro",
            basis: "mapping",
            source: "claude_auth_status",
            raw: [{ field: "subscriptionType", value: "pro" }],
            reason: null,
          },
        },
      }),
    ],
  },

  // M5：Claude 退出订阅登录（旧额度失效）；Codex 切为非订阅（D3：额度不失效）
  signedOut: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient({
        identity: {
          state: "non_subscription",
          unknown_reason: null,
          freshness: "current",
          current_until: QUOTA_NOW + 600,
          observed_at: QUOTA_NOW - 60,
          attempted_at: QUOTA_NOW - 60,
          failure: null,
          failure_at: null,
          source: "codex_account_read",
          email_masked: null,
          organization_name: null,
          organization_kind: null,
          quota_association: null,
          plan_display: null,
        },
      }),
      claudeClient({
        source: null,
        observed_at: null,
        windows: [],
        reset_allowance: null,
        reset_allowance_reason: "not_reported",
        observed_reset_at: null,
        quota_context: {
          invalidated_at: QUOTA_NOW - 60,
          reason: "signed_out",
        },
        identity: {
          state: "signed_out",
          unknown_reason: null,
          freshness: "current",
          current_until: QUOTA_NOW + 600,
          observed_at: QUOTA_NOW - 60,
          attempted_at: QUOTA_NOW - 60,
          failure: null,
          failure_at: null,
          source: "claude_auth_status",
          email_masked: null,
          organization_name: null,
          organization_kind: null,
          quota_association: null,
          plan_display: null,
        },
      }),
    ],
  },

  // M6：Claude 套餐来源冲突
  planConflict: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient(),
      claudeClient({
        identity: {
          ...claudeClient().identity,
          plan_display: {
            state: "conflict",
            name: null,
            short_name: null,
            basis: null,
            source: "claude_auth_status",
            raw: [
              { field: "subscriptionType", value: "pro" },
              { field: "planTier", value: "max_5x" },
            ],
            reason: null,
          },
        },
      }),
    ],
  },

  // F1：合成的 64 字符官方展示名，用于验证窄宽度省略。
  longPlan: {
    routes: OFFICIAL_ROUTES,
    clients: [
      codexClient({
        plan_display: {
          state: "known",
          name: LONG_PLAN_NAME,
          short_name: LONG_PLAN_NAME,
          basis: "vendor_display_name",
          source: "codex_rate_limits",
          raw: [{ field: "planType", value: "prolite" }],
          reason: null,
        },
        identity: {
          ...codexClient().identity,
          plan_display: {
            state: "known",
            name: LONG_PLAN_NAME,
            short_name: LONG_PLAN_NAME,
            basis: "vendor_display_name",
            source: "codex_account_read",
            raw: [{ field: "planType", value: "prolite" }],
            reason: null,
          },
        },
      }),
      claudeClient({
        identity: {
          ...claudeClient().identity,
          plan_display: {
            state: "known",
            name: LONG_PLAN_NAME,
            short_name: LONG_PLAN_NAME,
            basis: "vendor_display_name",
            source: "claude_auth_status",
            raw: [{ field: "subscriptionType", value: "pro" }],
            reason: null,
          },
        },
      }),
    ],
  },
};


export const QUOTA_STATES = Object.keys(QUOTA_VARIANTS);

export function quota(variant) {
  return QUOTA_VARIANTS[variant] ?? QUOTA_VARIANTS.normal;
}

export const QUOTA_ALERTS = {
  enabled: false,
  thresholds: [75, 90],
  notifyOnReset: true,
  statuslineConsented: false,
};

export const quotaMeta = { now: QUOTA_NOW };
