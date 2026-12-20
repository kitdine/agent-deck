// 菜单栏面板的条件总览（?surface=cases）。每个条件一个稳定 id，旧链接由下方别名表解析。
// q 是页面参数，缺省为中文、深色、420；act 是打开后自动做的几步（见 runSteps）；frame 说明截哪一块：
// panel 为整个面板（收起节律、不滚动），window 为真实高度的面板，menubar 连同菜单栏图标，board 为四列金额标本。
const one = (id, title, q = {}, extra = {}) => ({ id, title, q, ...extra });
const CLIENTS = [["all", "全部"], ["codex", "Codex"], ["claude", "Claude"]];
const PERIODS = [["today", "今日"], ["7d", "7 天"], ["30d", "30 天"]];
const matrix = (page, base = {}) =>
  CLIENTS.flatMap(([client, c]) => PERIODS.map(([period, p]) => one(`${page}-${client}-${period}`, `${c} · ${p}`, { ...base, client, period })));
const looks = (page, base = {}) => [
  one(`${page}-light`, "浅色", { ...base, theme: "light" }),
  one(`${page}-en`, "英文", { ...base, lang: "en" }),
  ...(["header", "usage", "sessions"].includes(page) ? [one(`${page}-default`, "默认", base)] : []),
  one(`${page}-light-en`, "浅色英文", { ...base, theme: "light", lang: "en" }),
];
const reads = (page, base = {}) => [
  one(`${page}-first-read`, "首次读取中", { ...base, scan: "importing", prior: "0" }),
  one(`${page}-refreshing`, "刷新中，保留旧数据", { ...base, refresh: "refreshing" }),
];
const END = { act: [["scroll", "end"]], frame: "window" };
const focus = (selector) => ({ act: [["focus", selector]] });
const open = (index) => ({ act: [["click", ".asc-row", index], ["blur"]] });
const copy = (kind) => ({ act: [["clipboard"], ["click", ".asc-row", 0], ["click", `[data-asc-copy="${kind}"]`, 0], ["blur"]] });
const flat = (cases) => cases.flat();

const page = (id, title, tab, groups) => ({ id, title, groups: groups.map(([name, cases]) => ({ title: name, cases: flat(cases).map((item) => ({ ...item, q: { ...(tab ? { tab } : {}), ...item.q } })) })) });
const pickerEntry = ["click", "[data-provider-switch-entry]"];
const pickerSearch = ".psp-search input";
const pickRelay = [pickerEntry, ["input", pickerSearch, "relay primary"], ["click", '[data-picker-row="option"]']];
const confirmRelay = [...pickRelay, ["click", "[data-picker-confirmation] .psp-primary"]];

export const MENUBAR_PAGES = [
  page("header", "顶栏", "usage", [
    ["客户端 × 金额", [
      ["complete", "partial", "split", "none"].map((money, index) =>
        one(`header-money-${money}`, ["完整", "≈ 部分", "一端没有", "都没有"][index], { money }, { frame: "menubar" })),
      one("header-money-board", "四种金额并排", { surface: "pricing-menubar" }, { frame: "board" }),
    ]],
    ["刷新", [
      ["refreshing", "failed", "storageFailed", "recovered"].map((refresh, index) =>
        one(`header-refresh-${refresh.toLowerCase()}`, ["刷新中", "刷新失败", "写入失败", "已恢复"][index], { refresh }, { frame: "menubar" })),
      one("header-scan-line", "扫描中的细线", { scan: "importing" }, { frame: "menubar" }),
      one("header-hover-scan", "悬停细线", { scan: "importing", hint: "scan" }, { frame: "menubar" }),
      one("history-preparation-zh", "后台整理历史记录", { serving: "history", theme: "light" }),
      one("history-preparation-zh-30", "后台整理 · 30 天等待", { serving: "history", period: "30d", theme: "light" }),
      one("history-preparation-en", "后台整理 · 英文", { serving: "history", period: "30d", lang: "en" }),
      one("history-preparation-unknown", "尚未确定文件总数", { serving: "history-checking", period: "7d" }),
      one("history-preparation-independent", "保留独立会话告警", { serving: "history", period: "30d", auxMenu: "defaultUnknown" }),
      one("history-preparation-picker", "后台整理时查看 Provider", { serving: "history", lang: "en" }, { act: [pickerEntry] }),
      one("history-preparation-failed", "后台整理失败", { serving: "history-failed", period: "7d" }),
      one("history-preparation-ready", "历史窗口已就绪", { serving: "rebuilding", period: "7d" }),
      one("history-preparation-ready-all-empty", "历史已就绪 · 全部为零", { serving: "rebuilding", state: "empty", period: "30d" }),
      one("history-preparation-narrow-client-empty", "历史准备中 · 客户端今日无数据", { serving: "history", client: "claude", period: "30d", tab: "breakdown", emptyUsageClient: "claude" }),
      one("history-preparation-withheld-today", "历史准备中 · 今日零值待确认", { serving: "history-withheld", theme: "light" }, { frame: "menubar" }),
    ]],
    ["悬停", [one("header-hover-money", "悬停 ⓘ", { hint: "money" }, { frame: "menubar" })]],
    ["外观", [looks("header").map((item) => ({ ...item, frame: "menubar" }))]],
  ]),
  page("provider-switch", "Provider 切换", "usage", [
    ["目录与确认", [
      one("provider-switch-catalog", "目录与当前路由", {}, { act: [pickerEntry] }),
      one("provider-switch-claude-targets", "Claude 的多个目标", {}, { act: [
        pickerEntry, ["click", '[data-picker-client][aria-selected="false"]'], ["click", '[data-picker-row="disclosure"]'],
      ] }),
      one("provider-switch-all", "全部与不可用原因", {}, { act: [
        pickerEntry, ["input", pickerSearch, "relay"], ["click", '[data-picker-filter="all"]'], ["click", '[data-picker-row="disclosure"]'],
      ] }),
      one("provider-switch-keys", "搜索 Down 后的焦点", {}, { act: [
        pickerEntry, ["input", pickerSearch, "relay primary"], ["key", "ArrowDown"], ["expect", '[data-picker-row="option"]:focus'],
      ] }),
      one("provider-switch-no-match", "无匹配", {}, { act: [pickerEntry, ["input", pickerSearch, "missing-name"]] }),
      one("provider-switch-no-routes", "无当前路由", { providerSwitch: "no-routes" }, { act: [pickerEntry] }),
      one("provider-switch-no-candidates", "无候选", { providerSwitch: "no-candidates" }, { act: [pickerEntry] }),
      one("provider-switch-only-unavailable", "只有不可用项", { providerSwitch: "only-unavailable" }, { act: [pickerEntry] }),
      one("provider-switch-schema", "数据库版本过新", { state: "schema" }, { act: [pickerEntry] }),
      one("provider-switch-no-snapshot", "尚无可用快照", { state: "unavailable" }),
      ["light", "dark"].flatMap((theme) => ["zh", "en"].map((lang) =>
        one(`provider-switch-confirm-420-${theme}-${lang}`, `长目标确认 · 420 · ${theme} · ${lang}`, { theme, lang }, { act: [
          pickerEntry, ["input", pickerSearch, "sharedworkspace"], ["click", '[data-picker-row="option"]'],
        ] }))),
    ]],
    ["操作与读回", [
      ["progress", "pending-readback", "failed", "indeterminate", "indeterminate-read"].map((scenario) =>
        one(`provider-switch-${scenario}`, scenario, { providerSwitch: scenario })),
      one("provider-switch-accepted", "接纳新当前路由", {}, { act: [
        ...confirmRelay, ["expect", '[data-picker-current] b[title="relay-hk"]'],
      ] }),
      one("provider-switch-readback-failed", "读回失败，保留旧路由", { providerSwitch: "read-fails" }, { act: [
        ...confirmRelay, ["expect", ".psp-notice"],
      ] }),
    ]],
  ]),
  page("notice", "提示条", "quota", [
    ["无需横条", [
      one("notice-warning", "警告", { quota: "unifiedReal" }),
      one("notice-scan-live", "正在扫描，无健康点", { quota: "unifiedReal", health: "scanLive" }),
      one("notice-state-live", "正在写入状态", { quota: "unifiedReal", health: "stateLive" }),
    ]],
    ["出横条", [
      ["legacy", "ownerUnknown", "extensionStale", "discoveryFailed", "syncIncomplete", "combined"].map((health, index) =>
        one(`notice-${health.toLowerCase()}`, ["旧版锁", "占用者未知", "扩展清单过期", "发现失败", "同步未完成", "多项"][index], { quota: "unifiedReal", health })),
      one("notice-schema", "数据库版本过新", { quota: "unifiedReal", state: "schema" }),
      one("notice-refresh-failed", "刷新失败", { quota: "unifiedReal", refresh: "failed" }),
    ]],
    ["价目表时效（codex-auto-review-pricing 候选）", [
      one("notice-price-stale", "过期 · 只点小点，不出横条", { quota: "unifiedReal", health: "priceStale" }),
      one("health-price-stale", "健康页 · 过期", { quota: "unifiedReal", health: "priceStale" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
      one("health-price-stale-failed", "健康页 · 过期且上次更新失败", { quota: "unifiedReal", health: "priceStaleFailed" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
      one("health-price-stale-unconfirmed", "健康页 · 过期且缺少在线确认记录（下限）", { quota: "unifiedReal", health: "priceStaleUnconfirmed" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
      one("health-price-stale-crossed", "健康页 · 已发布快照越过 30 天（读取与重建一致）", { quota: "unifiedReal", health: "priceStaleCrossed" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
      one("health-price-current-failed", "健康页 · 未过期但上次更新失败（不点小点）", { quota: "unifiedReal", health: "priceCurrentFailed" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
      one("health-price-unverified-failed", "健康页 · 只有年龄下限且上次更新失败（不点小点）", { quota: "unifiedReal", health: "priceUnverifiedFailed" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
      one("health-price-time-missing", "健康页 · 时刻缺失（原型参照：恢复已有发布，随后刷新失败）", { quota: "unifiedReal", health: "priceTimeMissing", refresh: "failed" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
      one("health-price-time-future", "健康页 · 时刻晚于本机", { quota: "unifiedReal", health: "priceTimeFuture" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
      one("health-price-current", "健康页 · 更新成功后恢复正常", { quota: "unifiedReal", health: "priceCurrent" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
      one("health-price-stale-en", "健康页 · 过期 · English", { quota: "unifiedReal", health: "priceStale", lang: "en" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
      one("health-price-time-missing-failed", "健康页 · 时刻缺失且上次更新失败（失败在上一年；原型参照：恢复已有发布，随后刷新失败）", { quota: "unifiedReal", health: "priceTimeMissingFailed", refresh: "failed" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
      one("health-price-time-future-failed", "健康页 · 首次出现时刻晚于本机且上次更新失败", { quota: "unifiedReal", health: "priceTimeFutureFailed" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
      one("health-price-failed-no-time", "健康页 · 不满 1 天 · 失败记录没有时刻", { quota: "unifiedReal", health: "priceFailedNoTime" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
      one("health-price-one-day-en", "健康页 · 1 天且上次更新失败 · English", { quota: "unifiedReal", health: "priceCurrentOneDayFailed", lang: "en" }, { act: [["click", ".health-entry", 0], ["blur"]] }),
    ]],
  ]),
  page("quota", "额度", "quota", [
    ["额度", [
      [["unifiedReal", "日常"], ["bothOfficial", "两端官方"], ["codexPlus", "Codex Plus"], ["claudeLocalConfirmed", "Claude 已关联"], ["claudeLocalUnconfirmed", "Claude 未关联"], ["claudeLocalManyModels", "多个按模型窗口"], ["longPlan", "超长套餐名"]]
        .map(([quota, title]) => one(`quota-${quota.toLowerCase()}`, title, { quota })),
    ]],
    ["异常", [
      [["stale", "过期"], ["parseFailed", "读取失败"], ["claudeLocalUsageFailedRetained", "读取失败，保留旧窗口"], ["contextChanged", "登录已变化"], ["contextKeyReset", "旧额度无法关联"], ["signedOut", "未登录"], ["claudeApiKey", "Claude 用 API 密钥"], ["neverProbed", "还没读过"], ["readingOff", "关闭读取"]]
        .map(([quota, title]) => one(`quota-${quota.toLowerCase()}`, title, { quota })),
    ]],
    ["悬停", [one("quota-hover-assoc-codex", "账号关联", { quota: "unifiedReal", hint: "assoc-codex" }), one("quota-hover-assoc-claude", "未关联", { quota: "claudeLocalUnconfirmed", hint: "assoc-claude" })]],
    ["外观", [looks("quota", { quota: "unifiedReal" }), reads("quota", { quota: "unifiedReal" })]],
  ]),
  page("reset", "重置弹框", "quota", [
    ["位置", [
      one("reset-right", "向左弹出", { quota: "resetDetails", flyout: "codex", anchor: "right" }, { frame: "window" }),
      one("reset-left", "向右弹出", { quota: "resetDetails", flyout: "codex", anchor: "left" }, { frame: "window" }),
      one("reset-overlay", "盖在面板上", { quota: "resetDetails", flyout: "codex" }, { frame: "window", viewportWidth: 460 }),
    ]],
    ["外观", [
      one("reset-light", "浅色", { quota: "resetDetails", flyout: "codex", anchor: "right", theme: "light" }, { frame: "window" }),
      one("reset-en", "英文", { quota: "resetDetails", flyout: "codex", anchor: "right", lang: "en" }, { frame: "window" }),
    ]],
  ]),
  page("usage", "用量", "usage", [
    ["客户端 × 时段", [matrix("usage")]],
    ["金额", [["partial", "split", "none"].map((money, index) => one(`usage-money-${money}`, ["≈ 部分", "一端没有", "都没有"][index], { money }))]],
    ["节律", [
      one("usage-rhythm", "整块", {}, END),
      one("usage-rhythm-light", "浅色", { theme: "light" }, END),
      one("usage-rhythm-collapsed", "两张图都收起", {}, { act: [["click", ".rhythm-toggle", 0], ["click", ".rhythm-toggle", 1], ["blur"], ["scroll", "end"]], frame: "window" }),
      [["active", "活跃"], ["busiest", "最忙"], ["quietest", "最闲"], ["peak-window", "高峰"], ["rhythm", "近 30 天"]].map(([hint, title]) =>
        one(`usage-hover-${hint}`, `悬停「${title}」`, {}, { act: [["scroll", "[data-rhythm=hour-of-week]"], ["hover", `[data-hint="${hint}"]`]], frame: "window" })),
    ]],
    ["状态", [one("usage-empty", "没有用量", { state: "empty" }), one("usage-unavailable", "不可用", { state: "unavailable", usageUnreadable: "1" }), one("usage-aged", "过期", { state: "aged" }), one("usage-schema", "数据库版本过新", { state: "schema" }), reads("usage")]],
    ["外观", [looks("usage")]],
  ]),
  page("breakdown", "构成", "breakdown", [
    ["客户端 × 时段", [matrix("breakdown", { bd: "full" })]],
    ["模型", [
      one("breakdown-models-1", "1 个", { bd: "m1" }),
      one("breakdown-models-3", "3 个", { bd: "m3" }),
      one("breakdown-models-4", "4 个", { bd: "m4" }),
      one("breakdown-models-14", "14 个 · 收起", { bd: "full", period: "30d" }),
      one("breakdown-models-14-open", "14 个 · 展开", { bd: "full", period: "30d", bdExpanded: "1" }),
      one("breakdown-models-long", "超长名", { bd: "long" }),
      one("breakdown-models-same", "同名跨客户端", { bd: "same" }),
      one("breakdown-models-unknown", "没有模型名", { bd: "unknown" }),
    ]],
    ["Token 构成", [
      one("breakdown-mix-even", "四类都有", { bd: "mixEven" }),
      one("breakdown-mix-no-write", "没有缓存写", { bd: "full", client: "codex" }),
      one("breakdown-mix-io", "只有输入输出", { bd: "mixIO" }),
      one("breakdown-mix-tiny", "一类不到 0.1%", { bd: "mixTiny" }),
      one("breakdown-hover-write", "悬停缓存写入", { bd: "mix1h", hint: "bd-mix-write" }),
    ]],
    ["客户端小计", [
      one("breakdown-clients-both", "两端都有", { bd: "full" }),
      one("breakdown-clients-zero", "一端为 0", { bd: "oneClient" }),
      one("breakdown-clients-hidden", "只选一端，不出现", { bd: "full", client: "claude" }),
    ]],
    ["悬停与焦点", [
      one("breakdown-hover-model", "悬停模型", { bd: "full", hint: "bd-0" }),
      one("breakdown-hover-client", "悬停客户端小计", { bd: "full", hint: "bd-client-claude" }),
      one("breakdown-focus-model", "键盘聚焦", { bd: "full" }, focus('[data-hint="bd-0"]')),
    ]],
    ["状态", [one("breakdown-empty", "没有用量", { state: "empty" }), one("breakdown-missing", "数据不可用", { bd: "domainMissing" }), reads("breakdown", { bd: "full" })]],
    ["外观", [looks("breakdown", { bd: "full" }), one("breakdown-scroll-end", "滚到客户端小计", { bd: "full", period: "30d", bdExpanded: "1" }, { act: [["scroll", '[data-bd-card="clients"]']], frame: "window" })]],
  ]),
  page("attribution", "归因", "attribution", [
    ["客户端 × 时段", [matrix("attribution", { bd: "full" })]],
    ["归因质量", [one("attribution-quality-all", "全部可确定", { bd: "qAll" }), one("attribution-quality-mixed", "有推断与未归因", { bd: "qMixed" }), one("attribution-quality-none", "全部未归因", { bd: "qNone" })]],
    ["按服务商", [
      one("attribution-providers-1", "1 个", { bd: "p1" }),
      one("attribution-providers-2", "2 个与未知服务商", { bd: "full" }),
      one("attribution-providers-4", "4 个，含长名", { bd: "p4" }),
      one("attribution-providers-tiers", "每个多档", { bd: "pTiers" }),
      one("attribution-providers-unknown", "未知最多，仍在最后", { bd: "pUnknown", client: "codex" }),
      one("attribution-providers-none", "一个没有价格", { bd: "pNone" }),
    ]],
    ["按模型", [
      one("attribution-models-1", "1 个", { bd: "m1" }),
      one("attribution-models-4", "4 个", { bd: "m4" }),
      one("attribution-models-14", "14 个 · 收起", { bd: "full", period: "30d" }),
      one("attribution-models-14-open", "14 个 · 展开", { bd: "full", period: "30d", bdExpanded: "1" }),
      one("attribution-models-statuses", "含 —", { bd: "statuses" }),
      one("attribution-models-zero", "含 $0.00", { bd: "rowZero" }),
      one("attribution-models-partial", "含 ≈", { bd: "partial" }),
      one("attribution-models-unknown", "没有模型名", { bd: "unknown" }),
      one("attribution-models-mapped", "按日期映射 · ≈", { bd: "mapped", period: "30d" }),
      one("attribution-models-unproven", "实际模型未确认 · —", { bd: "mappedNone", period: "30d" }),
      one("attribution-models-mapped-multi", "同一标签两段映射 · 全部经映射 · 不认得的标签", { bd: "mappedMulti", period: "30d", bdExpanded: "1" }),
    ]],
    ["执行档", [
      one("attribution-tiers-standard", "只有标准，没有这张卡", { bd: "full" }),
      one("attribution-tiers-fast", "标准 + 快速", { bd: "tiersFast" }),
      one("attribution-tiers-ultra", "标准 + 快速 + 极速", { bd: "tiersUltra" }),
      one("attribution-tiers-unknown", "含未知", { bd: "tiersUnknown" }),
    ]],
    ["计价覆盖", [
      one("attribution-coverage-100", "100%", { bd: "full" }),
      one("attribution-coverage-one", "缺 1 个模型", { bd: "cov1" }),
      one("attribution-coverage-many", "缺 8 个 · 收起", { bd: "covMany" }),
      one("attribution-coverage-many-open", "缺 8 个 · 展开", { bd: "covMany" }, { act: [["click", "[data-pricing-card] .bd-more", 0], ["blur"]] }),
      one("attribution-coverage-none", "全部没有价格", { bd: "allNone" }),
      one("attribution-coverage-zero", "全是 $0.00", { bd: "allZero", client: "codex" }),
    ]],
    ["悬停与焦点", [
      one("attribution-hover-provider", "悬停服务商", { bd: "pTiers", hint: "at-provider-0" }),
      one("attribution-hover-unknown", "悬停未知服务商", { bd: "pTiers", hint: "at-provider-2" }),
      one("attribution-hover-model", "悬停模型", { bd: "full", hint: "at-0" }),
      one("attribution-hover-partial", "悬停 ≈ 的模型", { bd: "statuses", hint: "at-1" }),
      one("attribution-hover-none", "悬停没有价格的模型", { bd: "statuses", hint: "at-3" }),
      one("attribution-hover-mapped", "悬停按日期映射的模型", { bd: "mapped", period: "30d", hint: "at-2" }),
      one("attribution-hover-unproven", "悬停实际模型未确认的模型", { bd: "mappedNone", period: "30d", hint: "at-2" }),
      one("attribution-hover-mapped-en", "悬停映射 · English", { bd: "mapped", period: "30d", hint: "at-2", lang: "en" }),
      one("attribution-hover-mapped-multi-en", "悬停两段映射 · 1 call · 跨年 · English", { bd: "mappedMulti", period: "30d", hint: "at-2", lang: "en" }),
      one("attribution-hover-mapped-full", "悬停全部经映射计价 · 跨年", { bd: "mappedMulti", period: "30d", hint: "at-3" }),
      one("attribution-hover-mapped-no-rate", "悬停身份已证实但目标没有价格", { bd: "mappedNoRate", period: "30d", hint: "at-2" }),
      one("attribution-hover-unknown-label", "悬停身份表与目录都不认得的标签", { bd: "mappedMulti", period: "30d", bdExpanded: "1", hint: "at-6" }),
      one("attribution-hover-mapped-split", "悬停同日两段映射 · 组内部分缺价 · 其余原因", { bd: "mappedSplit", period: "30d", hint: "at-2" }),
      one("attribution-hover-mapped-split-en", "悬停同日两段映射 · 组内部分缺价 · English", { bd: "mappedSplit", period: "30d", hint: "at-2", lang: "en" }),
      one("attribution-hover-mapped-response-fact", "悬停单笔响应事实 · 目标没有价格", { bd: "mappedFact", period: "30d", hint: "at-2" }),
      one("attribution-focus-model", "键盘聚焦", { bd: "full" }, focus('[data-hint="at-0"]')),
    ]],
    ["状态", [one("attribution-empty", "没有用量", { state: "empty" }), one("attribution-missing", "数据不可用", { bd: "domainMissing" }), reads("attribution", { bd: "full" })]],
    ["外观", [looks("attribution", { bd: "full" }), one("attribution-scroll-end", "滚到计价覆盖", { bd: "full", period: "30d", bdExpanded: "1" }, { act: [["scroll", '[data-bd-card="coverage"]']], frame: "window" })]],
  ]),
  page("sessions", "会话", "sessions", [
    ["范围 × 时段", [["work", "auxiliary", "all"].flatMap((auxDefault, index) => PERIODS.map(([period, p]) => one(`sessions-${auxDefault}-${period}`, `${["工作", "辅助", "全部"][index]} · ${p}`, { auxDefault, period })))]],
    ["客户端", [one("sessions-codex", "Codex", { client: "codex" }), one("sessions-claude", "Claude", { client: "claude" })]],
    ["按项目", [
      one("sessions-projects-1", "1 个", { auxMenu: "projects1" }),
      one("sessions-projects-6", "6 个", { auxMenu: "projects6" }),
      one("sessions-projects-9", "9 个 · 收起", { auxMenu: "projects9" }),
      one("sessions-projects-9-open", "9 个 · 展开", { auxMenu: "projects9", projects: "1" }),
      one("sessions-projects-15-open", "15 个 · 展开，最多 12 个", { auxMenu: "projects15", projects: "1" }),
    ]],
    ["最近", [
      one("sessions-titles", "有标题、无标题、超长标题", { auxMenu: "titles" }),
      one("sessions-auxiliary-kinds", "辅助里的三种后台", { auxMenu: "auxKinds", auxDefault: "auxiliary" }),
      one("sessions-all-tags", "全部，辅助带标记", { auxMenu: "auxKinds", auxDefault: "all" }),
      one("sessions-durations", "部分没有时长", { auxMenu: "durations" }),
      one("sessions-durations-none", "全部没有时长", { auxMenu: "durationsNone" }),
    ]],
    ["详情", [
      one("sessions-detail-list", "点开前的列表", { auxMenu: "details" }),
      one("sessions-detail-scroll-before", "有滚动 · 点开前", { auxMenu: "details" }, { act: [["scroll", ".asc-row", 1]], frame: "window" }),
      one("sessions-detail-scroll-after", "有滚动 · 点开后", { auxMenu: "details" }, { act: [["scroll", ".asc-row", 1], ["click", ".asc-row", 1], ["blur"]], frame: "window" }),
      one("sessions-detail-work", "工作 · 有标题", { auxMenu: "details" }, open(0)),
      one("sessions-detail-hover", "悬停「分类」", { auxMenu: "details", hint: "origin" }, open(0)),
      one("sessions-detail-auxiliary", "辅助", { auxMenu: "details", auxDefault: "auxiliary" }, open(0)),
      one("sessions-detail-untitled", "没有标题", { auxMenu: "details" }, open(3)),
      one("sessions-detail-corrected", "已修正", { auxMenu: "details" }, open(1)),
      one("sessions-detail-corrected-hover", "已修正 · 悬停", { auxMenu: "details", hint: "origin" }, open(1)),
      one("sessions-detail-long", "没有时长、超长标题", { auxMenu: "details" }, open(2)),
      one("sessions-detail-copied-id", "复制了会话 ID", { auxMenu: "details" }, copy("id")),
      one("sessions-detail-copied-command", "复制了修正命令", { auxMenu: "details" }, copy("command")),
      one("sessions-detail-light", "浅色", { auxMenu: "details", theme: "light" }, open(0)),
      one("sessions-detail-en", "英文 · 已修正 · 悬停", { auxMenu: "details", lang: "en", hint: "origin" }, open(1)),
    ]],
    ["悬停与操作", [
      one("sessions-hover-scope", "悬停范围说明", { hint: "sessions" }),
      one("sessions-hover-duration", "悬停 ≈ 时长", { auxMenu: "durations", hint: "duration" }),
      one("sessions-hover-project", "悬停 ≈ 的项目", { auxMenu: "durations", hint: "project-0" }),
      one("sessions-hover-project-long", "悬停放不下的项目", { auxMenu: "titles", hint: "project-1" }),
      one("sessions-hover-title", "悬停超长标题", { auxMenu: "titles", hint: "session-2" }),
      one("sessions-copy-menu", "右键复制会话 ID", {}, { act: [["menu", ".asc-row", 1]] }),
      one("sessions-focus-row", "键盘聚焦", {}, focus(".asc-row")),
    ]],
    ["状态", [
      one("sessions-empty-work", "没有工作会话", { auxMenu: "empty" }),
      one("sessions-empty-auxiliary", "没有辅助会话", { auxMenu: "empty", auxDefault: "auxiliary" }),
      one("sessions-empty-all", "没有会话", { state: "empty", auxDefault: "all" }),
      one("sessions-unavailable", "会话数据不可用", { auxMenu: "unavailable" }),
      one("sessions-legacy", "旧版本没有分类", { auxMenu: "legacy" }),
      one("sessions-default-unknown", "默认范围未知", { auxMenu: "defaultUnknown" }),
      one("sessions-loading", "正在读取辅助", { auxMenu: "loading", auxData: "everyday" }),
      one("sessions-failed", "辅助读取失败，保留旧数据", { auxMenu: "failed", auxData: "everyday" }),
      one("sessions-stale", "上次的数据", { auxMenu: "stale", auxData: "everyday" }),
      reads("sessions"),
    ]],
    ["外观", [
      looks("sessions"),
      one("sessions-en-all", "浅色英文 · 全部", { auxMenu: "auxKinds", auxDefault: "all", theme: "light", lang: "en" }),
      one("sessions-scroll-end", "滚到会话末尾", {}, { act: [["scroll", ".asc-list"]], frame: "window" }),
    ]],
  ]),
];

export const MENUBAR_CASES = MENUBAR_PAGES.flatMap((item) => item.groups.flatMap((group) => group.cases.map((entry) => ({ frame: "panel", page: item.id, group: group.title, ...entry }))));

const healthEntry = ["click", ".health-entry"];
const healthBack = ["click", ".detail-head button"];
const agyCard = ".quota-client[data-client='antigravity']";
const t5Case = (id, q, act = []) => ({ id: `t5-${id}`, q, act, frame: "window" });
export const T5_MENUBAR_CASES = [
  t5Case("main-zh-dark", { tab: "usage", health: "combined" }, [
    healthEntry, ["expect", ".detail-head"], healthBack,
    pickerEntry, ["expect", ".provider-switch-picker"], ["click", ".psp-back"],
    ["expect", ".popover:not(:has(.provider-switch-picker)) .health-entry"], ["click", ".menubar-item"], ["click", ".menubar-item"],
  ]),
  t5Case("health-en-light", { lang: "en", theme: "light", health: "combined", tab: "usage" }, [healthEntry]),
  t5Case("refresh-en-dark", { lang: "en", refresh: "failed", tab: "usage" }),
  t5Case("agy-en-light", { lang: "en", theme: "light", agy: "confirmed", client: "antigravity", tab: "quota" }, [["scroll", agyCard]]),
  t5Case("agy-zh-light", { theme: "light", agy: "retained", client: "antigravity", tab: "quota", width: "280" }, [["scroll", agyCard]]),
  ...[["en", "dark"], ["zh", "light"]].map(([lang, theme]) =>
    t5Case(`picker-${lang}-${theme}`, { lang, theme, tab: "usage" }, [
      pickerEntry, ["input", pickerSearch, "sharedworkspace"], ["click", '[data-picker-row="option"]'],
      ["expect", "[data-picker-confirmation]"],
    ])),
];

// 历史链接沿用原场景的参数与操作，目录只列现行条件。
const legacyIds = new Map([
  ["header-280", "header-default"],
  ["usage-280", "usage-default"],
  ["sessions-280", "sessions-default"],
  ["quota-280", "quota-unifiedreal"],
  ["notice-280", "notice-combined"],
  ["health-price-stale-en-280", "health-price-stale-en"],
  ["reset-280-side", "reset-right"],
  ["reset-280-over", "reset-overlay"],
  ["usage-rhythm-280", "usage-rhythm"],
  ["breakdown-280", "breakdown-clients-both"],
  ["breakdown-hover-280", "breakdown-hover-model"],
  ["breakdown-280-open", "breakdown-models-14-open"],
  ["breakdown-280-long", "breakdown-models-long"],
  ["attribution-280", "attribution-providers-2"],
  ["attribution-280-partial", "attribution-models-partial"],
  ["attribution-providers-280", "attribution-providers-4"],
  ["sessions-detail-scroll-280-before", "sessions-detail-scroll-before"],
  ["sessions-detail-scroll-280-after", "sessions-detail-scroll-after"],
  ["sessions-detail-280", "sessions-detail-work"],
  ["sessions-detail-280-hover", "sessions-detail-hover"],
  ["sessions-detail-280-long", "sessions-detail-long"],
  ["sessions-failed-280", "sessions-failed"],
  ["sessions-280-all", "sessions-all-tags"],
  ["sessions-280-titles", "sessions-titles"],
  ["sessions-280-en-all", "sessions-en-all"],
]);

export function menubarCase(id) {
  const current = legacyIds.get(id) ?? id.replace(/^provider-switch-confirm-280-/, "provider-switch-confirm-420-")
    .replace(/-280-light-en$/, "-light-en");
  return T5_MENUBAR_CASES.find((item) => item.id === current) ?? MENUBAR_CASES.find((item) => item.id === current);
}
export const caseQuery = (item) => `?${new URLSearchParams({ case: item.id, lang: "zh", theme: "dark", ...item.q, width: "420" })}`;

const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
async function step([kind, selector, index = 0]) {
  const node = () => document.querySelectorAll(selector)[index];
  if (kind === "click") node().click();
  else if (kind === "input") {
    const field = document.querySelector(selector);
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(field, index);
    field.dispatchEvent(new InputEvent("input", { bubbles: true, data: index }));
  } else if (kind === "key") {
    document.activeElement.dispatchEvent(new KeyboardEvent("keydown", { key: selector, bubbles: true, cancelable: true }));
  } else if (kind === "expect") {
    for (let tries = 0; tries < 60 && !node(); tries += 1) await wait(50);
    if (!node()) throw new Error(`missing ${selector}`);
  }
  else if (kind === "focus") {
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab" }));
    node().focus({ focusVisible: true });
  } else if (kind === "blur") document.activeElement.blur();
  else if (kind === "menu") {
    const box = node().getBoundingClientRect();
    node().dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, clientX: box.left + 120, clientY: box.top + 22 }));
  } else if (kind === "clipboard") Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async () => {} } });
  else if (kind === "hover") {
    node().dispatchEvent(new MouseEvent("mouseover", { bubbles: true }));
    for (let tries = 0; tries < 40 && !document.querySelector(".hint-bubble"); tries += 1) await wait(100);
  } else if (kind === "scroll") {
    const area = document.querySelector(".popover .scroll");
    area.scrollTo(0, selector === "end" ? area.scrollHeight : area.scrollTop + node().getBoundingClientRect().bottom - area.getBoundingClientRect().bottom + 20);
  }
  await wait(80);
}

// 打开 ?case=<id> 时自动走到那个状态；失败写进标题，出图脚本据此报错。
export async function runCase() {
  const params = new URLSearchParams(window.location.search);
  const id = params.get("case");
  if (params.get("embed") === "1") document.documentElement.dataset.embed = "";
  if (!id) return;
  const item = menubarCase(id);
  try {
    if (!item) throw new Error("unknown case");
    await wait(300);
    for (const entry of item.act ?? []) await step(entry);
    if (item.viewportWidth && window.innerWidth <= item.viewportWidth) {
      await step(["expect", ".quota-flyout-overlay"]);
      const panel = document.querySelector(".popover").getBoundingClientRect();
      const flyout = document.querySelector(".quota-flyout-overlay").getBoundingClientRect();
      if (panel.width !== 420 || flyout.left < panel.left || flyout.right > panel.right) throw new Error("invalid overlay bounds");
    }
    document.documentElement.dataset.case = "ready";
  } catch (error) {
    document.documentElement.dataset.case = `failed: ${error.message}`;
  }
}
