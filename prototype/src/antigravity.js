export const QUOTA_CLIENT_ORDER = ["codex", "claude", "antigravity"];
export const QUOTA_SECONDARY_CLIENTS = ["none", ...QUOTA_CLIENT_ORDER];
export const AGY_FIXTURE_SESSION_ID = "00000000-0000-4000-8000-000000000001";

export const agyCopy = {
  zh: {
    manual: "手动刷新",
    manualHelp: "手动刷新。⌘R 仅读取 Antigravity 本地状态。",
    policy: "状态栏可在使用时提供读数。读取开启、已选 Antigravity、路由适用，且 agy 1.5.22 及以上的响应格式已受支持时，按读取间隔查询额度，已有较新的读数时跳过。「手动刷新」同样需要路由适用，以及受支持的版本和响应格式。",
    settingsReading: "Codex 和 Claude 仅在 provider 为 official 时读取，使用本机已登录的客户端。Antigravity 仅适用于原生个人订阅路由。AgentDeck 不读取任何凭证。",
    settingsPolicy: "读取开启、已选 Antigravity、路由适用，且 agy 1.5.22 及以上的响应格式已受支持时，按此间隔用官方 agy usage 读取额度，已有较新的读数时跳过。其他情况下后台只检查本地状态和状态栏读数。手动刷新同样需要读取开启、已选、路由适用，以及受支持的版本和响应格式。",
    neverProbed: "尚未读到额度",
    signedOut: "未登录订阅账号",
    apiKey: "Gemini API key 模式不提供订阅额度",
    routeConflict: "当前路由不适用个人订阅额度",
    routeUnknown: "无法确认个人订阅路由",
    consent: "启用 Antigravity 状态栏通路",
    consentHint: "更新 ~/.gemini/antigravity-cli/settings.json 中的 statusLine，保留默认栏。关闭后恢复原配置。",
    chainExisting: "将串接已有命令。",
    chainNone: "当前没有已配置的 statusLine 命令。",
    prerequisite: "先开启「读取额度」并选择 Antigravity。",
    off: "未启用",
    managed: "由此安装管理",
    owner: "由另一安装管理",
    refused: "无法更新 Antigravity 状态栏设置，开关仍关闭。修改权限后可重新开启。",
    disableRefused: "无法更新 Antigravity 状态栏设置，已保留原状态。",
    incomplete: "已停止 Antigravity 状态栏捕获，未恢复此前设置。请检查 ~/.gemini/antigravity-cli/settings.json。",
    ownerMismatch: "另一安装管理此状态栏命令。请运行 agentdeck doctor 查看恢复步骤。",
    configChanged: "Antigravity 状态栏配置已变化。请运行 agentdeck doctor 查看恢复步骤。",
    routeBlocked: "当前路由无法采集个人订阅额度。",
    quotaClient: "客户端",
    quotaSecondClient: "第二客户端（大号）",
    quotaNone: "无",
    selectedClients: "已选客户端",
    notSelected: "未在设置中选中",
    omittedWindows: (count) => `另有 ${count} 个额度窗口`,
    creditsReported: "已读取",
  },
  en: {
    manual: "Manual Refresh",
    manualHelp: "Manual Refresh. ⌘R reads Antigravity locally.",
    policy: "The status line can supply readings during use. When quota reading is on, Antigravity is selected, the route is eligible, and the response format of agy 1.5.22 or later is supported, quota is queried at the read interval unless a recent reading exists. Manual Refresh also requires an eligible route and a supported version and response format.",
    settingsReading: "Codex and Claude use their signed-in local client when the provider is official. Antigravity requires the native personal subscription route. AgentDeck reads no credentials.",
    settingsPolicy: "When quota reading is on, Antigravity is selected, the route is eligible, and the response format of agy 1.5.22 or later is supported, quota is read with the official agy usage command at this interval, skipped when a recent reading exists. Otherwise the background only checks local state and status-line readings. Manual Refresh also requires reading on, Antigravity selected, an eligible route, and a supported version and response format.",
    neverProbed: "Quota not observed yet",
    signedOut: "Not signed in to a subscription",
    apiKey: "Subscription quota unavailable in Gemini API key mode",
    routeConflict: "Personal subscription quota is unavailable for this route",
    routeUnknown: "Personal subscription route could not be verified",
    consent: "Enable Antigravity status-line capture",
    consentHint: "Updates statusLine in ~/.gemini/antigravity-cli/settings.json and keeps the default bar. Turn off to restore the previous setting.",
    chainExisting: "Will chain your existing command.",
    chainNone: "No statusLine command is currently configured.",
    prerequisite: "Turn on Read quota and select Antigravity.",
    off: "Off",
    managed: "Managed by this installation",
    owner: "Managed by another installation",
    refused: "Could not update Antigravity status-line settings. Capture stayed off. Try enabling it again after checking permissions.",
    disableRefused: "Could not update Antigravity status-line settings. The previous state was kept.",
    incomplete: "Antigravity status-line capture stopped. The previous setting could not be restored. Check ~/.gemini/antigravity-cli/settings.json.",
    ownerMismatch: "Another installation manages this status-line command. Run agentdeck doctor for recovery steps.",
    configChanged: "Antigravity status-line settings changed. Run agentdeck doctor for recovery steps.",
    routeBlocked: "Personal subscription quota cannot be captured for this route.",
    quotaClient: "Client",
    quotaSecondClient: "Second client (Large)",
    quotaNone: "None",
    selectedClients: "Selected clients",
    notSelected: "Not selected in Settings",
    omittedWindows: (count) => `${count} more quota ${count === 1 ? "window" : "windows"}`,
    creditsReported: "Reported",
  },
};

export function agyScenario() {
  return typeof window === "undefined" ? null : new URLSearchParams(window.location.search).get("agy");
}

export function agyReadingClients(params) {
  const value = params.get("agySelected");
  return value === null ? QUOTA_CLIENT_ORDER : QUOTA_CLIENT_ORDER.filter((client) => value.split(",").includes(client));
}

export function agyWidgetClients(client = "codex", secondClient = "claude") {
  return [...new Set([client, secondClient].filter((value) => QUOTA_CLIENT_ORDER.includes(value)))];
}

export function agyWidgetWindows(windows, capacity) {
  if (windows.length <= capacity) return windows;
  if (capacity === 0) return [];
  const used = (window) => window.used_percent ?? -1;
  const primary = windows.reduce((best, window) => used(window) > used(best) ? window : best);
  const shared = (window) => ["fixture:short", "fixture:long"].includes(window.key);
  const other = windows.filter((window) => window !== primary);
  const secondary = [...other.filter(shared), ...other.filter((window) => !shared(window)).sort((left, right) => used(right) - used(left))];
  return [primary, ...secondary].slice(0, capacity);
}

export function agyQuotaEntry(scenario, now) {
  const before = now - 120;
  const after = now - 60;
  const statusline = "antigravity_statusline";
  const manual = "antigravity_quota";
  const currentIdentity = {
    state: "identified", freshness: "current", email_masked: "e***e@example.test",
    current_until: now + 600, observed_at: before, attempted_at: before,
    quota_association: "confirmed", source: statusline, plan_display: null,
  };
  const windows = [
    { key: "fixture:short", label: null, window_minutes: 300, used_percent: 40, resets_at: now + 3 * 3600 },
    { key: "fixture:long", label: null, window_minutes: 10080, used_percent: 18, resets_at: now + 4 * 86400 },
    { key: "fixture:flash", label: "Gemini Flash", window_minutes: 10080, used_percent: 82, resets_at: now + 4 * 86400 },
  ].map((window) => ({ ...window, source: statusline, observed_at: before }));
  const base = {
    client: "antigravity", applicable: true, applicable_reason: null, failure: null, failure_detail: null,
    quota_context: null, observed_at: before, stale: false, source: statusline,
    plan: null, plan_reason: "not_reported", plan_display: null, identity: currentIdentity,
    attribution_confirmed: true, windows, tightest_window_key: "fixture:flash",
    reset_allowance: null, reset_allowance_reason: "not_reported", observed_reset_at: null,
  };
  const empty = {
    ...base, windows: [], identity: null, observed_at: null, source: null,
    attribution_confirmed: false, tightest_window_key: null,
  };
  switch (scenario) {
    case "reading_off": return { ...empty, failure: "probe_disabled" };
    case "not_selected": return { ...empty, failure: "not_selected" };
    case "never_probed": return { ...empty, failure: "never_probed" };
    case "route_conflict":
    case "route_unknown":
    case "non_subscription":
      return { ...empty, applicable: false, applicable_reason: scenario };
    case "signed_out":
      return { ...empty, failure: "signed_out", identity: { state: "signed_out", observed_at: after, attempted_at: after } };
    case "signed_out_discarded":
    case "non_subscription_discarded": {
      const reason = scenario === "signed_out_discarded" ? "signed_out" : "non_subscription";
      return { ...empty, identity: { state: reason, observed_at: after, attempted_at: after },
        quota_context: { reason, invalidated_at: after } };
    }
    case "context_changed":
      return { ...empty, quota_context: { reason: scenario, invalidated_at: after },
        identity: { ...currentIdentity, email_masked: "n***w@example.test", quota_association: "unconfirmed", observed_at: after } };
    case "identity_key_reset": return { ...empty, quota_context: { reason: scenario, invalidated_at: after } };
    case "identity_expired":
      return { ...base, attribution_confirmed: false,
        identity: { ...currentIdentity, freshness: "expired", current_until: now, quota_association: "unconfirmed" } };
    case "retained":
      return { ...base, observed_at: now - 7200, windows: windows.map((window) => ({ ...window, observed_at: now - 7200 })),
        stale: true, failure: "probe_failed" };
    case "parse_failed": return { ...empty, source: manual, observed_at: after, failure: "parse_failed" };
    case "unknown_percent":
      return { ...base, windows: [{ ...windows[0], used_percent: null, remaining_amount: 120, resets_at: null, resets_at_reason: "not_reported" }], tightest_window_key: null };
    case "reset_due":
      return { ...base, observed_at: now, windows: [{ ...windows[0], resets_at: now, observed_at: now }], tightest_window_key: windows[0].key };
    case "overflow_windows":
      return {
        ...base,
        attribution_confirmed: false,
        identity: { ...currentIdentity, quota_association: "unconfirmed" },
        windows: [...windows, ...Array.from({ length: 9 }, (_, index) => ({
          ...windows[2], key: `fixture:extra:${index}`, label: `Gemini fixture ${index + 1}`, used_percent: 17 + index,
        }))],
      };
    case "unconfirmed":
    case "credits": {
      const entry = {
        ...base, source: manual, observed_at: after, attribution_confirmed: false,
        identity: { ...currentIdentity, quota_association: "unconfirmed" },
        windows: [{ ...windows[0], source: manual, observed_at: after, used_percent: 46 }, ...windows.slice(1)],
      };
      return scenario === "credits"
        ? { ...entry, credits_reported: true, credits_source: "antigravity_credits",
          reset_allowance: { remaining: 2, total: null }, reset_allowance_reason: null }
        : entry;
    }
    default: return base;
  }
}

export function agyQuotaPayload(payload, scenario, now) {
  return {
    ...payload,
    clients: [
      ...payload.clients.map((entry) => {
        if (scenario === "reading_off") return { ...entry, failure: "probe_disabled", windows: [] };
        if (scenario !== "overflow_windows" || entry.client !== "claude") return entry;
        const extra = Array.from({ length: 4 }, (_, index) => ({
          ...entry.windows[0], key: `fixture:claude:extra:${index}`, label: `Claude fixture ${index + 1}`, used_percent: 32 + index * 7,
        }));
        return { ...entry, windows: [...entry.windows, ...extra] };
      }),
      agyQuotaEntry(scenario, now),
    ],
  };
}

export function agySettingsState(scenario) {
  const routeBlocked = ["safe_disable", "non_subscription", "route_conflict", "route_unknown"].includes(scenario);
  return {
    quotaProbe: scenario !== "reading_off",
    quotaClients: scenario === "reading_off" ? ["codex", "claude"] : QUOTA_CLIENT_ORDER,
    agyStatusline: ["managed", "safe_disable", "config_changed", "disable_write_refused"].includes(scenario),
    agyExistingStatusline: !["reading_off", "no_existing_statusline"].includes(scenario),
    agyRouteBlocked: routeBlocked,
    agyStatuslineIssue: ["write_refused", "restore_incomplete", "owner_mismatch"].includes(scenario) ? scenario : null,
  };
}
