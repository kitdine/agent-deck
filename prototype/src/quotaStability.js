import { quota, quotaMeta } from "./data.js";

const copy = {
  zh: {
    unavailable: "额度暂不可用", expired: "已过期", retained: "上次读数", missing: "无百分比",
    expiredFull: "读数已过期", retainedFull: "保留上次读数", missingFull: "未报告百分比",
  },
  en: {
    unavailable: "Quota temporarily unavailable", expired: "Expired", retained: "Last reading", missing: "No %",
    expiredFull: "Quota reading expired", retainedFull: "Showing last reading", missingFull: "Percentage not reported",
  },
};

export const quotaUnavailable = (lang) => copy[lang].unavailable;

export function quotaWindowStatus(window, lang, compact = false) {
  if (!window.displayState) return null;
  const key = window.displayState;
  const text = copy[lang][compact ? key : `${key}Full`] ?? copy[lang][key];
  return text ? { key, text } : null;
}

const at = quotaMeta.now;
const resets = { fiveHours: at + 83 * 60, week: at + 2 * 86400 };
const window = (key, duration, used, displayState, minutesAgo, label, label_zh) => ({
  key, label, label_zh, window_minutes: duration, used_percent: used, displayState,
  observed_at: at - minutesAgo * 60,
  resets_at: duration === 300 ? resets.fiveHours : resets.week,
});

function claudeWindows(longNames) {
  const windows = [
    window("five_hour", 300, 24, null, 1),
    window("seven_day", 10080, 65, "retained", longNames ? 11 : 5),
  ];
  if (longNames) {
    windows.push(
      window("seven_day_model:long", 10080, 38, "retained", 15,
        "Claude Research With an Extended Context Model Name for Readability",
        "Claude 长上下文企业研究预览模型超长名称显示校验"),
    );
  }
  return windows;
}

const antigravityWindows = [
  window("gemini-5h", 300, 42, null, 1, "Gemini"),
  window("gemini-weekly", 10080, 57, "retained", 6, "Gemini"),
  { ...window("3p-5h", 300, null, "expired", 42, "Claude and GPT"), resets_at: null },
  window("3p-weekly", 10080, null, "missing", 1, "Claude and GPT"),
];

const reading = (client, windows, failure = null) => ({
  client, applicable: true, windows, observed_at: at - 60, failure,
  attribution_confirmed: true, stale: false, source: client === "claude" ? "claude_local_cache" : "antigravity_quota",
});

export function quotaStabilityPayload(scenario) {
  if (scenario === "unavailable") return { available: false, clients: [] };
  const claude = reading("claude", claudeWindows(scenario === "menubar"), "parse_failed");
  if (scenario === "menubar") return { available: true, clients: [claude] };
  if (scenario === "withdrawn") {
    return { available: true, clients: [{
      ...reading("antigravity", []), quota_context: { invalidated_at: at, reason: "identity_key_reset" },
    }] };
  }
  const codex = quota("unifiedReal").clients.find((entry) => entry.client === "codex");
  const antigravity = reading("antigravity", antigravityWindows, "probe_failed");
  return { available: true, clients: [codex, claude, antigravity] };
}
