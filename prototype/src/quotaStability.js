import { quota, quotaMeta } from "./data.js";

const copy = {
  zh: {
    unavailable: "额度暂不可用", expired: "已过期", retained: "上次", missing: "无百分比",
    expiredFull: "读数已过期", retainedFull: "上次读数", missingFull: "未报告百分比",
    history: "本期待更新", previous: "上期", unconfirmed: "账号未确认", failed: "更新失败",
    empty: { no_reading: "尚无读数", unavailable: "额度暂不可用", context_changed: "账号已切换",
      signed_out: "已退出", non_subscription: "非订阅", identity_key_reset: "等待重新确认" },
  },
  en: {
    unavailable: "Quota temporarily unavailable", expired: "Expired", retained: "Last", missing: "No %",
    expiredFull: "Reading expired", retainedFull: "Last reading", missingFull: "No percentage",
    history: "Pending", previous: "Last period", unconfirmed: "Unconfirmed", failed: "Update failed",
    empty: { no_reading: "No reading yet", unavailable: "Quota temporarily unavailable", context_changed: "Account changed",
      signed_out: "Signed out", non_subscription: "No subscription", identity_key_reset: "Awaiting verification" },
  },
};

export const quotaUnavailable = (lang) => copy[lang].unavailable;
export const quotaStabilityCopy = (lang) => copy[lang];

export function quotaReadAge(observed, lang) {
  if (observed == null) return lang === "zh" ? "读取时间未知" : "Read time unknown";
  const minutes = Math.max(0, Math.floor((quotaMeta.now - observed) / 60));
  if (!minutes) return lang === "zh" ? "刚刚" : "Just now";
  const [value, zh, en] = minutes < 60 ? [minutes, "分钟", "min"]
    : minutes < 1440 ? [Math.floor(minutes / 60), "小时", "h"] : [Math.floor(minutes / 1440), "天", "d"];
  return lang === "zh" ? `${value} ${zh}前` : `${value} ${en} ago`;
}

export function quotaWindowStatus(window, lang, compact = false) {
  if (!window.displayState) return null;
  const key = window.displayState;
  const text = copy[lang][compact ? key : `${key}Full`] ?? copy[lang][key];
  return text ? { key, text } : null;
}

// 没有窗口的卡片说什么：原因一个词，失败过的另有一行「更新失败」，不写解析细节。
// 从未探测不是失败；只有 Antigravity 另带手动更新提示。
export function quotaEmptyState(entry, lang) {
  const text = copy[lang].empty[entry.empty_state];
  const neverProbed = entry.failure === "never_probed";
  return text ? { key: entry.empty_state, text, cause: entry.failure && !neverProbed ? copy[lang].failed : null,
    manualHint: neverProbed && entry.client === "antigravity" } : null;
}

const at = quotaMeta.now;
const window = (key, duration, used, displayState, minutesAgo, label, label_zh) => ({
  key, label, label_zh, window_minutes: duration, used_percent: used, displayState,
  observed_at: at - minutesAgo * 60,
  resets_at: displayState === "history" ? at - 120 : at + (duration === 300 ? 83 * 60 : 2 * 86400),
});

function claudeWindows(longNames) {
  const windows = [
    window("five_hour", 300, 24, null, 1),
    window("seven_day", 10080, 65, "retained", 5),
  ];
  if (longNames) windows.push(window("seven_day_model:long", 10080, 38, "retained", 8,
    "Claude Research With an Extended Context Model Name for Readability",
    "Claude 长上下文企业研究预览模型超长名称显示校验"));
  return windows;
}

const reading = (client, windows, failure = null, confirmed = true) => ({
  client, applicable: true, windows, observed_at: Math.max(...windows.map((w) => w.observed_at), 0), failure,
  attribution_confirmed: confirmed, stale: false, stability: true,
  source: { claude: "claude_local_cache", antigravity: "antigravity_quota", codex: "codex" }[client],
});

// 合成的当前登录。有窗口时与额度同号；新代还没有读数时，登录与额度的关联未确认。
const signedIn = (email_masked, quota_association = "confirmed") => ({
  state: "identified", freshness: "current", email_masked, quota_association,
  observed_at: at - 60, current_until: at + 600,
});

const empty = (client, empty_state, { failure = null, failure_detail = null, identity = null } = {}) => ({
  ...reading(client, [], failure), observed_at: null, empty_state, failure_detail, identity,
});

// 没有窗口的卡片，与正常卡片同屏。
function emptyCardClients(scenario) {
  const codex = { ...reading("codex", [window("codex", 300, 57, null, 3), window("codex_secondary", 10080, 38, null, 3)]),
    identity: signedIn("a***e@example.test") };
  if (scenario === "card-withdrawn")
    return [codex, empty("claude", "context_changed"), empty("antigravity", "identity_key_reset")];
  if (scenario === "card-no-reading")
    return [codex, empty("claude", "no_reading", { identity: { ...signedIn("b***o@example.test", "unconfirmed"),
      // 载荷里有组织、登录套餐和解析细节，卡片都不显示。
      organization_name: "Acme Studio",
      plan_display: { state: "known", name: "Claude Max 5x", short_name: "Max 5x", basis: "mapping", raw: [], reason: null } } }),
      empty("antigravity", "no_reading", { failure: "parse_failed", failure_detail: "missing_line" })];
  // 提示很高，只选两端才能完整露出。
  if (scenario === "card-never-probed-antigravity")
    return [codex, empty("antigravity", "no_reading", { failure: "never_probed" })];
  if (scenario === "card-never-probed")
    return [codex, empty("claude", "no_reading", { failure: "never_probed" }),
      { ...reading("antigravity", [window("gemini-5h", 300, 24, null, 6, "Gemini")]), identity: signedIn("c***l@example.test") }];
  return [codex, empty("claude", scenario === "card-non-subscription" ? "non_subscription" : "unavailable"),
    { ...reading("antigravity", [window("gemini-5h", 300, 24, null, 6, "Gemini")]), identity: signedIn("c***l@example.test") }];
}

export function quotaStabilityPayload(scenario, size) {
  if (scenario?.startsWith("card-")) return { available: true, clients: emptyCardClients(scenario) };
  if (scenario === "unavailable") return { available: false, clients: [] };
  if (scenario === "withdrawn") {
    return { available: true, clients: [{
      ...reading("antigravity", []), quota_context: { invalidated_at: at, reason: "identity_key_reset" },
    }] };
  }
  if (scenario === "offline" || scenario === "offline-reset") {
    // Reuse a signed snapshot. An elapsed identity deadline alone cannot change its contents.
    const signed = quota("unifiedReal").clients.find((entry) => entry.client === "codex");
    const windows = scenario === "offline" ? [window("codex", 300, 57, null, 18)]
      : [window("codex", 300, 82, "history", 18), window("codex_secondary", 10080, 57, size === "small" ? "history" : null, 22)];
    return { available: true, clients: [{ ...signed, stability: true,
      windows, observed_at: at - 18 * 60,
      identity: { state: "identified", freshness: "current", email_masked: "a•••@example.com",
        quota_association: "confirmed", observed_at: at - 18 * 60, current_until: at - 8 * 60 },
      plan: "Plus", plan_display: null, failure: null, stale: false, attribution_confirmed: true,
      stopped: true }] };
  }
  const history = window("gemini-5h", 300, 82, "history", 12, "Gemini");
  const weekly = window("gemini-weekly", 10080, 57, null, 6, "Gemini");
  const expired = window("3p-5h", 300, 43, "expired", 42, "Claude and GPT");
  const claude = reading("claude", claudeWindows(scenario === "menubar"), "parse_failed");
  const codex = reading("codex", [window("codex", 300, 82, "history", 12)]);
  if (scenario === "menubar") {
    return { available: true, clients: [
      { ...codex, identity: signedIn("a***e@example.test") },
      { ...claude, failure_detail: "missing_line", identity: signedIn("b***o@example.test") },
      reading("antigravity", [expired], null, false),
    ] };
  }
  const windows = scenario === "history" ? [history, window("3p-5h", 300, 94, "history", 20, "Claude and GPT")]
      : size === "small" ? [history, weekly]
        : [window("gemini-5h", 300, 0, null, 1, "Gemini"), weekly, expired,
          window("3p-weekly", 10080, null, "missing", 1, "Claude and GPT")];
  return { available: true, clients: [codex, claude, reading("antigravity", windows, null, false)] };
}
