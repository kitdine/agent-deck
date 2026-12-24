// 自动更新（v0.11.0 T6）只画 AgentDeck 自己的两处界面：菜单栏右键菜单里的更新项，
// 和设置「通用」页的「应用更新」组。检查、下载、安装与重启都用 Sparkle 的标准窗口，
// 这里不仿画。设置组的状态全部来自 Sparkle 的 SPUUpdater 属性，没有自己的状态机。
// 设计见 docs/topics/auto-update/ux/desktop-update.md。

export const appUpdateCopy = {
  zh: {
    menuCheck: "检查更新…",
    menuAvailable: "有可用更新…",
    group: "应用更新",
    autoCheck: "自动检查更新",
    autoCheckHint: "每天向 GitHub 检查一次新的正式版。请求不含本机用量或账号数据。",
    autoInstall: "自动下载并安装",
    autoInstallHint: "下载新版本，在退出 AgentDeck 时安装。",
    checkNow: "检查更新…",
    version: (version) => `当前版本 ${version}`,
    lastChecked: (when) => `上次检查：${when}`,
    neverChecked: "尚未检查",
    today: (time) => `今天 ${time}`,
  },
  en: {
    menuCheck: "Check for Updates…",
    menuAvailable: "Update Available…",
    group: "App Updates",
    autoCheck: "Automatically check for updates",
    autoCheckHint: "Checks GitHub for a new release once a day. Requests contain no usage or account data.",
    autoInstall: "Automatically download and install",
    autoInstallHint: "Downloads new versions and installs them when AgentDeck quits.",
    checkNow: "Check for Updates…",
    version: (version) => `Version ${version}`,
    lastChecked: (when) => `Last checked: ${when}`,
    neverChecked: "Not checked yet",
    today: (time) => `Today at ${time}`,
  },
};

// 场景只是 SPUUpdater 几个属性的合成取值：
// automaticallyChecksForUpdates、automaticallyDownloadsUpdates、lastUpdateCheckDate、
// canCheckForUpdates，以及 gentle reminder 是否有待处理的更新（只影响菜单项标题）。
export const APP_UPDATE_SCENARIOS = {
  on: { autoCheck: true, autoInstall: false, lastChecked: "14:02", pending: false, canCheck: true },
  off: { autoCheck: false, autoInstall: false, lastChecked: null, pending: false, canCheck: true },
  auto: { autoCheck: true, autoInstall: true, lastChecked: "09:30", pending: false, canCheck: true },
  available: { autoCheck: true, autoInstall: false, lastChecked: "14:02", pending: true, canCheck: true },
  checking: { autoCheck: true, autoInstall: false, lastChecked: "14:02", pending: false, canCheck: false },
};

export const APP_UPDATE_VERSION = "0.11.0";

export function appUpdateScenario(name) {
  return Object.hasOwn(APP_UPDATE_SCENARIOS, name ?? "") ? { name, ...APP_UPDATE_SCENARIOS[name] } : null;
}

// 对应 Sparkle 2.11.0 SPUUpdaterSettings.m:229-248, 313-341：
// 不设 SUAllowsAutomaticUpdates 时，关闭自动检查会使 automaticallyDownloadsUpdates
// 有效值变为 false，同时保留底层 SUAutomaticallyUpdate 偏好；重开自动检查时恢复原偏好。
export function initialAppUpdateSettings(scenario) {
  return {
    autoCheck: Boolean(scenario.autoCheck),
    storedAutoInstall: Boolean(scenario.autoInstall),
  };
}

export function effectiveAutoInstall(state) {
  return Boolean(state.autoCheck && state.storedAutoInstall);
}

export function setAutoCheck(state, enabled) {
  return { ...state, autoCheck: Boolean(enabled) };
}

export function setAutoInstall(state, enabled) {
  if (!state.autoCheck) return state;
  return { ...state, storedAutoInstall: Boolean(enabled) };
}

export function menuUpdateLabel(lang, scenario) {
  const copy = appUpdateCopy[lang];
  return scenario.pending ? copy.menuAvailable : copy.menuCheck;
}

export function lastCheckedText(lang, scenario) {
  const copy = appUpdateCopy[lang];
  return scenario.lastChecked ? copy.lastChecked(copy.today(scenario.lastChecked)) : copy.neverChecked;
}
