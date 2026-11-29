// claude-local-quota 的 `agentdeck quota` 字符标本。
//
// 行格式逐项照抄 cmd/agentdeck/quota.go 的 renderQuotaText：头行、归属句、
// `%-32s %s  %s%s` 的窗口行（每行带自己的 observed 与 via）、重置次数（只在有值时）、
// 本地观察到的重置。数字取自与 popover、小组件同一份 QUOTA_VARIANTS，三个界面无法各说各话。
// 时区固定写 UTC，让标本与运行它的机器无关。输出是单一英文的，不随语言切换。
import { quotaPercent } from "./quotaPercent.js";
import { quota, quotaMeta } from "./data.js";

export const CLI_QUOTA_STATES = ["claudeLocalConfirmed", "claudeLocalUnconfirmed"];

// 只有 CLI 的内存投影会出现的情形，菜单栏与小组件没有对应状态，所以不进 quota=：
// 库里存着账号 A 和它的窗口；文件的 oauthAccount 已经是账号 B，内嵌缓存仍属于 A
// （accountUuid 不一致）。结果是丢弃 A 的缓存，A 的已存窗口也不展示；身份显示 B，
// 与额度的关联未确认。命令不写库，所以没有 quota_context；这是一次没有可显示窗口的
// 投影而不是探测失败，failure 为 null。
export const CLI_FILE_IDENTITY_CASE = "fileIdentityChanged";
// 这两种情形没有窗口，JSON 页用既有的终端块同时给出文本（它们不在两态文本页里）。
export const CLI_TEXT_ON_JSON_PAGE = [CLI_FILE_IDENTITY_CASE, "claudeLocalContextChanged"];

function cliClients(variant) {
  if (variant !== CLI_FILE_IDENTITY_CASE) return quota(variant).clients;
  const codex = quota("claudeLocalConfirmed").clients.find((entry) => entry.client === "codex");
  const accountB = quota("claudeLocalContextChanged").clients.find((entry) => entry.client === "claude");
  const now = quotaMeta.now;
  return [
    codex,
    {
      ...accountB,
      quota_context: null,
      reset_allowance_reason: "not_reported",
      // 身份来自这次命令读到的文件，观测时刻就是读取时刻。
      identity: { ...accountB.identity, observed_at: now, attempted_at: now, current_until: now + 600 },
    },
  ];
}

const CLIENT_NAMES = { codex: "Codex", claude: "Claude" };
const REASONS = { not_reported: "not reported" };

function instant(seconds) {
  return `${new Date(seconds * 1000).toISOString().slice(0, 19).replace("T", " ")} UTC`;
}

function windowName(window) {
  const minutes = window.window_minutes;
  const length = minutes % 1440 === 0 ? `${minutes / 1440}-day` : `${minutes / 60}-hour`;
  return window.label ? `${window.label} (${length})` : `${length} window`;
}

export function quotaCliClientText(client) {
  // 与实现一致：没有来源或观测时间时，头行直接省略那一段。
  const header = [
    CLIENT_NAMES[client.client],
    client.plan ? `plan ${client.plan}` : `plan ${REASONS[client.plan_reason]}`,
    ...(client.source ? [`via ${client.source}`] : []),
    ...(client.observed_at != null ? [`observed ${instant(client.observed_at)}`] : []),
  ];
  const lines = [header.join(", ")];
  if (!client.attribution_confirmed) lines.push("  account attribution cannot be confirmed");
  // 与实现一致：并列时保留先出现的那个窗口。
  const tightest = client.windows.reduce((worst, item) => (worst == null || item.used_percent > worst.used_percent ? item : worst), null);
  for (const window of client.windows) {
    const percent = quotaPercent(window.used_percent).padStart(5);
    // 只有与卡片最新读取不同源的窗口才在数据里单独带时刻与来源。
    lines.push(
      `  ${windowName(window).padEnd(32)} ${percent}  resets ${instant(window.resets_at)}${window === tightest ? "  tightest" : ""}` +
        `  (observed ${instant(window.observed_at ?? client.observed_at)})  (via ${window.source ?? client.source})`,
    );
  }
  // 与实现一致：没有重置次数就不打印这一行。有则逐项写剩余与总数，缺的一项写原因；
  // 两项都说不出时同样不打印。
  const allowance = client.reset_allowance;
  if (allowance && (allowance.remaining != null || allowance.total != null)) {
    const details = [];
    for (const [field, word] of [["remaining", "remaining"], ["total", "total"]]) {
      if (allowance[field] != null) details.push(`${allowance[field]} ${word}`);
      else if (allowance[`${field}_reason`] != null) details.push(`${word} ${REASONS[allowance[`${field}_reason`]]}`);
    }
    lines.push(`  reset allowance: ${details.join(", ")}`);
  }
  if (client.observed_reset_at != null) lines.push(`  last observed reset: ${instant(client.observed_reset_at)}`);
  return lines.join("\n");
}

export function quotaCliText(variant) {
  return cliClients(variant).map(quotaCliClientText).join("\n\n");
}

/* ------------------------------------------------------------ JSON 标本 */

// `agentdeck --format json quota` 里的 Claude 客户端对象。真实命令输出一行信封
// （schema_version、command、generated_at、data、warnings、partial），本对象是
// data.clients[] 里的一项；这里只做缩进。字段名与顺序逐项照抄
// internal/desktop 的 SubscriptionClient、SubscriptionWindow、SubscriptionIdentity、
// SubscriptionPlan、SubscriptionContext。
//
// 取值按架构定稿：来源与窗口键见 A4、A13，身份与套餐来源见 A2、A3，无窗口时的
// failure、reset_allowance_reason、plan_reason、quota_context 见 A9 的表——已失效与
// 换号缓存滞后时 failure 都是 null。raw[].field 写厂商自己的字段名。
export const CLI_JSON_STATES = ["claudeLocalConfirmed", "claudeLocalUnconfirmed", "claudeLocalContextChanged"];

function rfc3339(seconds) {
  return seconds == null ? null : new Date(seconds * 1000).toISOString().replace(".000Z", "Z");
}

function wirePlan(plan) {
  if (!plan) return null;
  return {
    state: plan.state,
    name: plan.name,
    short_name: plan.short_name,
    basis: plan.basis,
    source: plan.source,
    raw: plan.raw.map(({ field, value }) => ({ field, value })),
    reason: plan.reason,
  };
}

// 默认 quota.interval。投影给出的 current_until 是身份观测时间加两个间隔。
const DEFAULT_INTERVAL_SECONDS = 300;

function wireIdentity(identity) {
  return {
    state: identity.state,
    unknown_reason: identity.unknown_reason,
    freshness: identity.freshness,
    current_until: identity.freshness === "current" ? rfc3339(identity.observed_at + 2 * DEFAULT_INTERVAL_SECONDS) : null,
    observed_at: rfc3339(identity.observed_at),
    attempted_at: rfc3339(identity.attempted_at),
    failure: identity.failure,
    failure_at: rfc3339(identity.failure_at),
    source: identity.source,
    email_masked: identity.email_masked,
    organization_kind: identity.organization_kind,
    organization_name: identity.organization_name,
    plan_display: wirePlan(identity.plan_display),
    quota_association: identity.quota_association,
  };
}

export function quotaCliJson(variant) {
  const client = cliClients(variant).find((entry) => entry.client === "claude");
  const tightest = client.windows.length
    ? client.windows.reduce((worst, item) => (item.used_percent > worst.used_percent ? item : worst))
    : null;
  const value = {
    plan_display: null,
    identity: wireIdentity(client.identity),
    failure_detail: null,
    quota_context: client.quota_context
      ? { invalidated_at: rfc3339(client.quota_context.invalidated_at), reason: client.quota_context.reason }
      : null,
    client: client.client,
    applicable: client.applicable,
    applicable_reason: null,
    source: client.source,
    observed_at: rfc3339(client.observed_at),
    stale: client.stale,
    attribution_confirmed: client.attribution_confirmed,
    plan: client.plan,
    plan_reason: client.plan_reason,
    windows: client.windows.map((window) => ({
      key: window.key,
      label: window.label,
      window_minutes: window.window_minutes,
      window_minutes_reason: null,
      used_percent: window.used_percent,
      resets_at: rfc3339(window.resets_at),
      resets_at_reason: null,
      observed_at: rfc3339(window.observed_at ?? client.observed_at),
      source: window.source ?? client.source,
    })),
    tightest_window_key: tightest ? tightest.key : null,
    reset_allowance: null,
    reset_allowance_reason: client.reset_allowance_reason,
    observed_reset_at: rfc3339(client.observed_reset_at),
    failure: client.failure ?? null,
  };
  return JSON.stringify(value, null, 2);
}
