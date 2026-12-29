import { useEffect, useRef, useState } from "react";
import { Gauge, GearSix, Pulse, Stack, WarningCircle, X } from "@phosphor-icons/react";
import { catalogs } from "./i18n.js";
import { AuxiliarySettings } from "./AuxiliarySettings.jsx";
import { TelemetrySettings } from "./TelemetrySettings.jsx";
import { agyCopy, QUOTA_CLIENT_ORDER } from "./antigravity.js";
import "./settingsTabs.css";
import {
  APP_UPDATE_VERSION,
  appUpdateCopy,
  effectiveAutoInstall,
  initialAppUpdateSettings,
  lastCheckedText,
  setAutoCheck,
  setAutoInstall,
} from "./appUpdate.js";

// 分页设置（用户 2026-11-07 提出，2026-11-08 定为默认；?settingsTabs=0 只用于对照旧的单页长列表）。
// 一页长列表已经到 5 组 15 行、内容约 1325 px，
// 900 px 高的屏幕要滚 1.7 屏；按 macOS 偏好设置的惯例改成工具栏分页，每页都不必滚动。
// 页的划分按"用户为什么来这里"：通用（启动、更新、菜单栏外观）、会话（看谁、怎么分类）、
// 实时用量（OTel 采集）、额度（订阅额度读取与提醒）。各组的行与合同不变，只换容器。
const PANES = [
  { key: "general", Icon: GearSix, zh: "通用", en: "General" },
  { key: "sessions", Icon: Stack, zh: "会话", en: "Sessions" },
  { key: "live", Icon: Pulse, zh: "实时用量", en: "Live usage" },
  { key: "quota", Icon: Gauge, zh: "额度", en: "Quota" },
];
// 同一次 App 运行内记住上次停留的页：关窗再开回到原处，而不是每次都跳回「通用」。
let rememberedPane = null;

function SettingsTabs({ panes, value, onChange, lang }) {
  const refs = useRef({});
  const move = (event, delta) => {
    event.preventDefault();
    const index = panes.findIndex((pane) => pane.key === value);
    const next = panes[(index + delta + panes.length) % panes.length].key;
    onChange(next);
    requestAnimationFrame(() => refs.current[next]?.focus());
  };
  return (
    <div
      className="settings-tabs"
      role="tablist"
      aria-label={lang === "zh" ? "设置分页" : "Settings sections"}
      onKeyDown={(event) => {
        if (event.key === "ArrowRight") move(event, 1);
        if (event.key === "ArrowLeft") move(event, -1);
      }}
    >
      {panes.map(({ key, Icon, zh, en }) => (
        <button
          type="button"
          role="tab"
          key={key}
          id={`settings-tab-${key}`}
          data-pane={key}
          aria-selected={value === key}
          aria-controls="settings-pane"
          tabIndex={value === key ? 0 : -1}
          ref={(node) => (refs.current[key] = node)}
          onClick={() => onChange(key)}
        >
          <Icon size={20} weight={value === key ? "fill" : "regular"} aria-hidden="true" />
          <span>{lang === "zh" ? zh : en}</span>
        </button>
      ))}
    </div>
  );
}

// 设置是独立窗口，不是 popover 里的一页——macOS 上 ⌘, 打开的东西从来不长在弹出面板里。
// OTel 是 scan-performance 的设计候选；其他控件继续对应现有偏好。

// 解释文字要成为控件的 accessible description，就得有一个稳定、与语言无关的 ID：
// 屏幕阅读器读的是 aria-describedby 指向的节点，不是视觉上排在下面的那一行。
const hintId = (key) => `settings-${key}-hint`;

function Switch({ checked, onChange, label, describedBy, disabled }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      aria-describedby={describedBy}
      disabled={disabled}
      className={`switch${checked ? " on" : ""}`}
      onClick={() => onChange(!checked)}
    >
      <i />
    </button>
  );
}

function Segmented({ value, options, onChange, label, describedBy }) {
  return (
    <div className="settings-segmented" role="radiogroup" aria-label={label} aria-describedby={describedBy}>
      {options.map(([key, text]) => (
        <button
          type="button"
          role="radio"
          aria-checked={value === key}
          key={key}
          className={value === key ? "active" : ""}
          onClick={() => onChange(key)}
        >
          {text}
        </button>
      ))}
    </div>
  );
}

function Field({ id, label, hint, children, error, errorTone = "bad" }) {
  return (
    <div className="settings-field" data-field={id}>
      <div className="settings-label">
        <span>{label}</span>
        {hint && <small id={hintId(id)}>{hint}</small>}
        {/* 这个容器一直在 DOM 里，空的时候不占高度也不加间距。live region 必须先
            存在、随后才被填入内容，才会被宣布；跟着错误一起插进来的 region 通常
            不会。空 region 只有这一个，所以一次失败只宣布一次。 */}
        <div className="settings-error" role="status" aria-live="polite">
          {error && (
            <small className={`tone-text-${errorTone}`}>
              <WarningCircle size={11} weight="fill" aria-hidden="true" /> {error}
            </small>
          )}
        </div>
      </div>
      <div className="settings-control">{children}</div>
    </div>
  );
}

function AppUpdateGroup({ lang, scenario, hidden }) {
  const copy = appUpdateCopy[lang];
  const [state, setState] = useState(() => initialAppUpdateSettings(scenario));
  return (
    <div className="settings-group" data-update-group hidden={hidden}>
      <span className="settings-group-title">{copy.group}</span>
      <Field id="appUpdateCheck" label={copy.autoCheck} hint={copy.autoCheckHint}>
        <Switch
          checked={state.autoCheck}
          onChange={(value) => setState((prev) => setAutoCheck(prev, value))}
          label={copy.autoCheck}
          describedBy={hintId("appUpdateCheck")}
        />
      </Field>
      <Field id="appUpdateInstall" label={copy.autoInstall} hint={copy.autoInstallHint}>
        {/* Sparkle 有效值：自动检查关闭时显示为关且禁用，重开自动检查时恢复已保存的偏好。 */}
        <Switch
          checked={effectiveAutoInstall(state)}
          onChange={(value) => setState((prev) => setAutoInstall(prev, value))}
          label={copy.autoInstall}
          describedBy={hintId("appUpdateInstall")}
          disabled={!state.autoCheck}
        />
      </Field>
      <div className="settings-field" data-field="appUpdateNow">
        <div className="settings-label">
          <span>{copy.version(APP_UPDATE_VERSION)}</span>
          <small data-update-last-checked>{lastCheckedText(lang, scenario)}</small>
        </div>
        <div className="settings-control">
          <button type="button" className="as-button" data-update-check disabled={!scenario.canCheck}>
            {copy.checkNow}
          </button>
        </div>
      </div>
    </div>
  );
}

export function SettingsWindow({ lang, prefs, onChange, onClose, embedded = false, telemetryScenario = "unconfigured", eventDriven = false, auxSettings = null, tabbed = false, initialPane = null, agy = null, appUpdate = null }) {
  const dict = catalogs[lang];
  const windowRef = useRef(null);
  const loginRefusedOnce = useRef(false);
  // 会话页只在本主题的设置组存在时出现；其他标本没有这一页。
  const panes = PANES.filter((pane) => pane.key !== "sessions" || auxSettings);
  const [pane, setPaneState] = useState(() => {
    const wanted = rememberedPane ?? initialPane;
    return panes.some((item) => item.key === wanted) ? wanted : "general";
  });
  const setPane = (next) => {
    rememberedPane = next;
    setPaneState(next);
    // 页实例常驻，正文不再随切页重建；新页从顶部开始显示。
    document.getElementById("settings-pane")?.scrollTo(0, 0);
  };
  // 分页时所有页都挂载，只隐藏非当前页（ASC-SET-R9-F1）。卸载会丢掉组内仍需行动的状态，
  // 例如实时用量刚写入的 Codex 托管段：切走再回来后关闭采集就不会再移除它。
  const show = (key) => !tabbed || pane === key;
  const paneLabel = panes.find((item) => item.key === pane)?.[lang === "zh" ? "zh" : "en"];

  useEffect(() => {
    // 焦点给窗口本身而不是关闭按钮：Esc 照样能关，也不会在红绿灯上留一圈焦点环
    if (!embedded) windowRef.current?.focus();
  }, [embedded]);

  useEffect(() => {
    const onKey = (event) => {
      if (event.key === "Escape" && !embedded) onClose?.();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose, embedded]);

  const set = (key) => (value) => onChange({ ...prefs, [key]: value });
  const clientOrder = agy ? QUOTA_CLIENT_ORDER : ["codex", "claude"];
  const agyWords = agyCopy[lang];
  const agySelected = prefs.quotaProbe && prefs.quotaClients.includes("antigravity");
  const agyIssue = prefs.agyStatuslineIssue;
  const agyOwnedElsewhere = agyIssue === "owner_mismatch";
  const agyWriteBlocked = agyOwnedElsewhere || agyIssue === "config_changed";
  const agyCanEnable = agySelected && !prefs.agyRouteBlocked;
  const agyStatusText = agyOwnedElsewhere ? agyWords.owner : prefs.agyStatusline ? agyWords.managed : agyWords.off;
  const agyHint = [agyStatusText, agyWords.consentHint,
    !prefs.agyStatusline && (prefs.agyExistingStatusline ? agyWords.chainExisting : agyWords.chainNone),
    !agySelected && agyWords.prerequisite, prefs.agyRouteBlocked && agyWords.routeBlocked].filter(Boolean).join(" · ");
  const agyErrorText = {
    owner_mismatch: agyWords.ownerMismatch,
    write_refused: agyWords.refused,
    disable_write_refused: agyWords.disableRefused,
    restore_incomplete: agyWords.incomplete,
    config_changed: agyWords.configChanged,
  }[agyIssue];
  const toggleAgyStatusline = (value, changes = {}) => {
    if (agyWriteBlocked || (value && !agyCanEnable)) return;
    if (!value && agy === "config_changed") {
      onChange({ ...prefs, agyStatuslineIssue: "config_changed" });
      return;
    }
    if (!value && agy === "disable_write_refused" && agyIssue !== "disable_write_refused") {
      onChange({ ...prefs, agyStatuslineIssue: "disable_write_refused" });
      return;
    }
    onChange({ ...prefs, ...changes, agyStatusline: value, agyStatuslineIssue: null });
  };
  const updateQuotaPrefs = (changes) => {
    const next = { ...prefs, ...changes };
    if (agy && prefs.agyStatusline && (!next.quotaProbe || !next.quotaClients.includes("antigravity"))) {
      toggleAgyStatusline(false, changes);
    } else {
      onChange(next);
    }
  };
  const toggleQuotaClient = (client) => (enabled) => {
    const selected = new Set(prefs.quotaClients);
    if (enabled) selected.add(client);
    else if (selected.size > 1) selected.delete(client);
    const quotaClients = clientOrder.filter((value) => selected.has(value));
    updateQuotaPrefs({
      quotaClients,
      quotaStatusline: client === "claude" && !quotaClients.includes("claude") ? false : prefs.quotaStatusline,
    });
  };

  // SMAppService 真的会拒绝注册，而失败行的两条契约——"出现时被宣布"和"在下一次
  // 成功修改时清除，而不是定时消失"——只有真走一遍开关才验得到。第一次开启被拒，
  // 再开一次成功，正好把两条都走完。拒绝时只存一个布尔，文案在渲染时取，
  // 这样切换语言后失败行跟着换语言而不是留在旧语言上。
  // 状态栏通路是本产品唯一一个写别人文件的开关，所以它有两种失败，而且必须
  // 分开说：写入被拒是"没做成"——开关必须留在关闭，否则界面在替一个没发生的
  // 操作打包票；关闭时的恢复冲突是"做了一半"——AgentDeck 的命令确实移除了，
  // 但原值在此期间被改过，不能覆盖用户自己编辑的东西，所以只能报告并请人工检查。
  // 标本按 launch-at-login 已有的那条路子模拟：第一次拒绝、再来一次成功，
  // 这样"出现时被宣布"和"下一次成功修改时清除"两条契约都走得到。
  const statuslineRefusedOnce = useRef(false);
  const statuslineConflictOnce = useRef(false);
  const toggleQuotaStatusline = (value) => {
    if (value && !statuslineRefusedOnce.current) {
      statuslineRefusedOnce.current = true;
      onChange({
        ...prefs,
        quotaStatusline: false,
        quotaStatuslineWriteRefused: true,
        quotaStatuslineRestoreIncomplete: false,
      });
      return;
    }
    if (!value && prefs.quotaStatusline && !statuslineConflictOnce.current) {
      statuslineConflictOnce.current = true;
      onChange({
        ...prefs,
        quotaStatusline: false,
        quotaStatuslineWriteRefused: false,
        quotaStatuslineRestoreIncomplete: true,
      });
      return;
    }
    onChange({
      ...prefs,
      quotaStatusline: value,
      quotaStatuslineWriteRefused: false,
      quotaStatuslineRestoreIncomplete: false,
    });
  };

  const toggleLaunchAtLogin = (value) => {
    if (value && !loginRefusedOnce.current) {
      loginRefusedOnce.current = true;
      onChange({ ...prefs, launchAtLogin: false, loginItemRefused: true });
      return;
    }
    onChange({ ...prefs, launchAtLogin: value, loginItemRefused: false });
  };

  return (
    <section
      className={`settings-window${embedded ? " embedded" : ""}${auxSettings ? " as-enabled" : ""}${tabbed ? " tabbed" : ""}`}
      role="dialog"
      aria-label={dict.settings.title}
      ref={windowRef}
      tabIndex={-1}
      data-pane={tabbed ? pane : undefined}
    >
      <header>
        {!embedded && (
          <div className="traffic-lights">
            <button type="button" className="light close" onClick={onClose} aria-label={dict.settings.close}>
              <X size={8} weight="bold" />
            </button>
            <i className="light" aria-hidden="true" />
            <i className="light" aria-hidden="true" />
          </div>
        )}
        {/* 分页时标题栏显示当前页名，和 macOS 偏好设置窗口一致。 */}
        <strong>{tabbed ? paneLabel : dict.settings.title}</strong>
      </header>
      {tabbed && <SettingsTabs panes={panes} value={pane} onChange={setPane} lang={lang} />}

      <div
        className="settings-body"
        {...(tabbed ? { id: "settings-pane", role: "tabpanel", "aria-labelledby": `settings-tab-${pane}` } : {})}
      >
        <div className="settings-group" data-group="general" hidden={!show("general")}>
          <span className="settings-group-title">{dict.settings.general}</span>
          <Field
            id="launchAtLogin"
            label={dict.settings.launchAtLogin}
            hint={dict.settings.launchAtLoginHint}
            error={prefs.loginItemRefused ? dict.settings.loginItemRefused : null}
          >
            <Switch
              checked={prefs.launchAtLogin}
              onChange={toggleLaunchAtLogin}
              label={dict.settings.launchAtLogin}
              describedBy={hintId("launchAtLogin")}
            />
          </Field>
          <Field id="periodicRefresh" label={eventDriven ? (lang === "zh" ? "自动更新本地数据" : "Automatically update local data") : dict.settings.periodicRefresh} hint={eventDriven ? (lang === "zh" ? "日志变化时更新，无需设置周期。关闭后仍可手动更新；OTel 采集单独控制。" : "Update when logs change, without an interval. Manual updates remain available when off; OTel is controlled separately.") : dict.settings.periodicRefreshHint}>
            <Switch
              checked={prefs.periodicRefresh}
              onChange={set("periodicRefresh")}
              label={eventDriven ? (lang === "zh" ? "自动更新本地数据" : "Automatically update local data") : dict.settings.periodicRefresh}
              describedBy={hintId("periodicRefresh")}
            />
          </Field>
        </div>

        <div className="settings-group" hidden={!show("general")}>
          <span className="settings-group-title">{dict.settings.menubar}</span>
          <Field id="menubarValue" label={dict.settings.menubarValue} hint={dict.settings.menubarValueHint}>
            <Segmented
              value={prefs.menubarValue}
              label={dict.settings.menubarValue}
              describedBy={hintId("menubarValue")}
              onChange={set("menubarValue")}
              options={[
                ["cost", dict.settings.valueCost],
                ["tokens", dict.settings.valueTokens],
                ["icon", dict.settings.valueIcon],
              ]}
            />
          </Field>
          <Field id="menubarScope" label={dict.settings.menubarScope} hint={dict.settings.menubarScopeHint}>
            <Segmented
              value={prefs.menubarScope}
              label={dict.settings.menubarScope}
              describedBy={hintId("menubarScope")}
              onChange={set("menubarScope")}
              options={[
                ["all", dict.settings.scopeAll],
                ["follow", dict.settings.scopeFollow],
              ]}
            />
          </Field>
        </div>

        {/* 应用更新（T6）：两个开关与按钮直接绑定 Sparkle 的 SPUUpdater，没有 AgentDeck 自己的状态。
            只有带 Sparkle feed 的发布构建显示这一组。 */}
        {appUpdate && <AppUpdateGroup lang={lang} scenario={appUpdate} hidden={!show("general")} />}

        {/* 会话默认范围决定菜单栏「会话」页下次打开看什么，紧跟菜单栏组。 */}
        {auxSettings && <AuxiliarySettings lang={lang} {...auxSettings} hidden={!show("sessions")} agy={agy} />}

        <TelemetrySettings lang={lang} enabled={!!prefs.otelEnabled} onEnabled={set("otelEnabled")} scenario={telemetryScenario} hidden={!show("live")} />

        {/* 订阅额度。三个开关的层级是有依赖的，不是并列：
            不读取额度 → 状态栏通路与提醒都无从谈起；
            不开提醒 → 阈值不可编辑。禁用而不是隐藏，
            因为隐藏会让人以为产品没有这个能力。 */}
        <div className="settings-group" data-group="quota" hidden={!show("quota")}>
          <span className="settings-group-title">{agy ? dict.tabs.quota : dict.settings.quota}</span>
          <Field id="quotaProbe" label={dict.settings.quotaProbe} hint={agy ? agyWords.settingsReading : dict.settings.quotaProbeHint}>
            <Switch
              checked={prefs.quotaProbe}
              onChange={(value) => updateQuotaPrefs({ quotaProbe: value })}
              label={dict.settings.quotaProbe}
              describedBy={hintId("quotaProbe")}
            />
          </Field>
          <Field id="quotaClients" label={dict.settings.quotaClients} hint={dict.settings.quotaClientsHint}>
            <div className={`settings-checks${agy ? " is-agy" : ""}`}>
              {clientOrder.map((client) => (
                <label key={client}>
                  <input
                    type="checkbox"
                    checked={prefs.quotaClients.includes(client)}
                    disabled={!prefs.quotaProbe}
                    onChange={(event) => toggleQuotaClient(client)(event.target.checked)}
                  />
                  {dict.clients[client]}
                </label>
              ))}
            </div>
          </Field>
          <Field id="quotaInterval" label={dict.settings.quotaInterval}
            hint={agy ? `${dict.settings.quotaIntervalHint} · ${agyWords.settingsPolicy}` : dict.settings.quotaIntervalHint}>
            <Segmented
              value={prefs.quotaInterval}
              label={dict.settings.quotaInterval}
              describedBy={hintId("quotaInterval")}
              onChange={set("quotaInterval")}
              options={[
                ["5m", "5m"],
                ["15m", "15m"],
                ["30m", "30m"],
              ]}
            />
          </Field>
          {/* 写入 ~/.claude/settings.json 需要显式同意，所以提示里必须写清
              「会串接哪一条既有命令」。同意一个看不见后果的动作不算同意。 */}
          <Field
            id="quotaStatusline"
            label={dict.settings.quotaStatusline}
            hint={
              prefs.existingStatusLine
                ? `${dict.settings.quotaStatuslineHint} · ${dict.settings.quotaStatuslineChained(prefs.existingStatusLine)}`
                : `${dict.settings.quotaStatuslineHint} · ${dict.settings.quotaStatuslineNone}`
            }
            error={
              prefs.quotaStatuslineWriteRefused
                ? dict.settings.quotaStatuslineWriteRefused
                : prefs.quotaStatuslineRestoreIncomplete
                  ? dict.settings.quotaStatuslineRestoreIncomplete
                  : null
            }
            errorTone={prefs.quotaStatuslineWriteRefused ? "bad" : "warn"}
          >
            <Switch
              checked={prefs.quotaStatusline}
              onChange={toggleQuotaStatusline}
              label={dict.settings.quotaStatusline}
              describedBy={hintId("quotaStatusline")}
              disabled={!prefs.quotaProbe || !prefs.quotaClients.includes("claude")}
            />
          </Field>
          {agy && (
            <Field id="agyStatusline" label={agyWords.consent}
              hint={agyHint} error={agyErrorText} errorTone={["write_refused", "disable_write_refused"].includes(agyIssue) ? "bad" : "warn"}>
              <Switch checked={prefs.agyStatusline} label={agyWords.consent} describedBy={hintId("agyStatusline")}
                onChange={toggleAgyStatusline} disabled={agyWriteBlocked || (!prefs.agyStatusline && !agyCanEnable)} />
            </Field>
          )}
          <Field id="quotaAlerts" label={dict.settings.quotaAlerts} hint={dict.settings.quotaAlertsHint}>
            <Switch
              checked={prefs.quotaAlerts}
              onChange={set("quotaAlerts")}
              label={dict.settings.quotaAlerts}
              describedBy={hintId("quotaAlerts")}
              disabled={!prefs.quotaProbe}
            />
          </Field>
          <Field id="quotaThresholds" label={dict.settings.quotaThresholds} hint={null}>
            <Segmented
              value={prefs.quotaThresholds}
              label={dict.settings.quotaThresholds}
              onChange={set("quotaThresholds")}
              options={[
                ["75", "75%"],
                ["90", "90%"],
                ["75+90", "75% · 90%"],
              ]}
            />
          </Field>
          <Field id="quotaResetNotice" label={dict.settings.quotaResetNotice} hint={null}>
            <Switch
              checked={prefs.quotaResetNotice}
              onChange={set("quotaResetNotice")}
              label={dict.settings.quotaResetNotice}
              disabled={!prefs.quotaProbe || !prefs.quotaAlerts}
            />
          </Field>
        </div>

      </div>
    </section>
  );
}

export const DEFAULT_PREFS = {
  launchAtLogin: false,
  periodicRefresh: false,
  otelEnabled: false,
  menubarValue: "cost",
  menubarScope: "all",
  loginItemRefused: false,
  // 三个额度开关默认全关：requirements.md 的 opt-in 契约写在这里，
  // 不写在文档的散文里——默认值是唯一会被真机读到的那一份。
  quotaProbe: false,
  quotaClients: ["codex", "claude"],
  quotaStatuslineWriteRefused: false,
  quotaStatuslineRestoreIncomplete: false,
  quotaInterval: "5m",
  quotaStatusline: false,
  quotaAlerts: false,
  quotaThresholds: "75+90",
  quotaResetNotice: false,
  // 用户已有的 statusLine 命令，用于在同意前把「会串接什么」说清楚。
  existingStatusLine: "python3 ~/.claude/statusline.py",
};
