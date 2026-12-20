import { useEffect, useRef, useState } from "react";
import { CaretRight, Check, WarningCircle } from "@phosphor-icons/react";
import { Popover, caseView } from "./Popover.jsx";
import { useProviderSwitchSession } from "./ProviderSwitchPicker.jsx";
import { DEFAULT_PREFS, SettingsWindow } from "./Settings.jsx";
import { catalogs, formatTokens } from "./i18n.js";
import { moneyStatus, moneyText } from "./money.js";
import { StageControls, useStagePrefs } from "./Stage.jsx";
import { ScanStageControls, useScanScenario } from "./ScanProgress.jsx";
import { AUX_MENUBAR_STATES } from "./AuxiliarySessions.jsx";
import { SETTINGS_SCENARIOS, initialAuxSettings, auxiliarySettingsTransition } from "./auxiliarySettingsModel.js";
import { ServingStageControls, useServingScenario } from "./ServingSnapshot.jsx";
import { TELEMETRY_SCENARIOS, TelemetryStageControls } from "./TelemetrySettings.jsx";
import { agyScenario, agySettingsState } from "./antigravity.js";
import { appUpdateScenario, menuUpdateLabel } from "./appUpdate.js";

// 菜单栏图标：左键开关 popover，右键或双击弹出原生风格菜单。
// 设置 / 检查更新 / 关于 / 退出 都在这个菜单里，所以 popover 底部不必再堆入口。
function MenuBarMenu({ lang, prefs, onPrefs, onSettings, onClose, appUpdate = null }) {
  const dict = catalogs[lang];
  const ref = useRef(null);
  const [submenu, setSubmenu] = useState(false);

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

  const values = [
    ["cost", dict.settings.valueCost],
    ["tokens", dict.settings.valueTokens],
    ["icon", dict.settings.valueIcon],
  ];

  return (
    <div className="menubar-menu" ref={ref} role="menu">
      <div className="submenu-anchor" onMouseEnter={() => setSubmenu(true)} onMouseLeave={() => setSubmenu(false)}>
        <button type="button" role="menuitem" className="has-submenu" aria-expanded={submenu}>
          {dict.settings.menubarValue}
          <CaretRight size={12} />
        </button>
        {submenu && (
          <div className="submenu" role="menu">
            {values.map(([key, label]) => (
              <button
                type="button"
                role="menuitemradio"
                aria-checked={prefs.menubarValue === key}
                key={key}
                onClick={() => {
                  onPrefs({ ...prefs, menubarValue: key });
                  onClose();
                }}
              >
                {prefs.menubarValue === key ? <Check size={12} weight="bold" /> : <i />}
                {label}
              </button>
            ))}
          </div>
        )}
      </div>
      <hr />
      <button type="button" role="menuitem" className="menu-settings" onClick={onSettings}>
        {dict.menu.settings}
        <small>⌘,</small>
      </button>
      {/* 只有带 Sparkle feed 的发布构建才有这一项；后台发现更新时标题改为「有可用更新…」，检查进行中禁用。 */}
      {appUpdate && (
        <button
          type="button"
          role="menuitem"
          disabled={!appUpdate.canCheck}
          data-update-menu={!appUpdate.canCheck ? "checking" : appUpdate.pending ? "available" : "check"}
        >
          {menuUpdateLabel(lang, appUpdate)}
        </button>
      )}
      <button type="button" role="menuitem">
        {dict.menu.about}
      </button>
      <hr />
      <button type="button" role="menuitem">
        {dict.menu.quit}
        <small>⌘Q</small>
      </button>
    </div>
  );
}

export function App() {
  const stage = useStagePrefs();
  const scan = useScanScenario();
  const serving = useServingScenario();
  const { lang, theme, state, width, quota, money, refresh, health, anchor } = stage;
  const dict = catalogs[lang];
  const params = new URLSearchParams(window.location.search);
  const agy = agyScenario();
  const appUpdate = appUpdateScenario(params.get("appUpdate"));
  const providerSwitch = useProviderSwitchSession(params.get("providerSwitch"));
  const [open, setOpen] = useState(true);
  const [menu, setMenu] = useState(false);
  const [settings, setSettings] = useState(params.get("settings") === "1");
  const [telemetryScenario, setTelemetryScenario] = useState(TELEMETRY_SCENARIOS.includes(params.get("telemetry")) ? params.get("telemetry") : "unknown");
  const [prefs, setPrefs] = useState(() => ({
    ...DEFAULT_PREFS,
    periodicRefresh: serving.enabled ? true : DEFAULT_PREFS.periodicRefresh,
    ...(agy ? agySettingsState(agy) : null),
  }));
  const [client, setClient] = useState("all");
  const [auxScenario, setAuxScenario] = useState(params.get("auxMenu") || "normal");
  const auxEnabled = params.has("auxMenu");
  const auxSettingsEnabled=params.has('auxSettings') || !!agy;
  const [auxSettingsModel,setAuxSettingsModel]=useState(()=>initialAuxSettings(params.get('auxSettings')||'normal'));
  const auxDispatch=event=>setAuxSettingsModel(current=>auxiliarySettingsTransition(current,event));
  // 舞台控件只属于原型：设置窗口关着时在页面顶部，开着时排在窗口上方，不再浮盖在窗口上。
  const auxStage=auxSettingsEnabled&&<div className="scan-stage-controls as-stage" aria-label="Settings specimen controls">
    <label>Settings scenario (stage) <select data-as-stage value={auxSettingsModel.scenario} onChange={e=>auxDispatch({type:'scenario',value:e.target.value})}>{SETTINGS_SCENARIOS.map(key=><option key={key}>{key}</option>)}</select></label>
    {!settings&&<button type="button" data-as-open onClick={()=>setSettings(true)}>Open settings (stage)</button>}
    <button type="button" data-as-complete disabled={!['loading','saving'].includes(auxSettingsModel.status)} onClick={()=>auxDispatch({type:'complete'})}>Complete pending (stage)</button>
    <small>Sample IDs: codex/task-01 · claude/old-01 · claude/maint-1</small>
  </div>;

  useEffect(() => {
    const onKey = (event) => {
      if ((event.metaKey || event.ctrlKey) && event.key === ",") {
        event.preventDefault();
        setSettings(true);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const menubarClient = prefs.menubarScope === "follow" ? client : "all";
  const view = caseView(money, menubarClient, "today");
  const schema = state === "schema";
  // schema 态下没有可显示的数值，因此标题为空——与「仅图标」偏好逐字节相同。
  // 一个永久条件不能和一个偏好长得一样，所以角标是这一态唯一还看得见的信号。
  const value =
    (state === "unavailable" || (scan.enabled && !scan.hasSnapshot)
      || (serving.enabled && (!serving.hasSnapshot || serving.usagePreparing) && !schema))
      ? "—"
      : schema
        ? ""
        : prefs.menubarValue === "tokens"
          ? formatTokens(state === "empty" ? 0 : view.totals.tokens)
          : state === "empty"
            ? moneyText(0, "exact", lang)
            : moneyText(view.totals.cost, view.status, lang);

  return (
    <main className="stage" data-theme={theme}>
      <StageControls prefs={stage} showAnchor showMoney showRefresh showHealth />
      {!settings&&params.has("auxSettings")&&auxStage}
      {auxEnabled && <label style={{padding:'8px 20px'}}> {lang === 'zh' ? '辅助会话标本状态（舞台）' : 'Auxiliary session scenario (stage)'} <select value={auxScenario} onChange={e=>setAuxScenario(e.target.value)}>{AUX_MENUBAR_STATES.map(value=><option key={value}>{value}</option>)}</select></label>}
      {scan.enabled && !serving.enabled && <ScanStageControls scan={scan} lang={lang} attached={open} />}
      {serving.enabled && <ServingStageControls serving={serving} lang={lang} />}
      {!settings && params.has("telemetry") && <TelemetryStageControls lang={lang} scenario={telemetryScenario} onScenario={setTelemetryScenario} />}
      <div className="stage-body" data-anchor={anchor}>
        <div className="menubar-strip">
          <div className="menubar-item-wrap">
            <button
              type="button"
              className={`menubar-item${open ? " open" : ""}${schema ? " badged" : ""}`}
              aria-expanded={open}
              aria-label={schema ? dict.status.badgedSchemaSignal : dict.app}
              onClick={() => setOpen((current) => !current)}
              onDoubleClick={() => setMenu(true)}
              onContextMenu={(event) => {
                event.preventDefault();
                setMenu(true);
              }}
            >
              <img src="/agentdeck-ad.png" alt="" width={17} height={17} />
              {schema && <WarningCircle className="menubar-badge" size={11} weight="fill" aria-hidden="true" />}
              {prefs.menubarValue !== "icon" && value !== "" && <strong>{value}</strong>}
            </button>
            {menu && (
              <MenuBarMenu
                lang={lang}
                prefs={prefs}
                onPrefs={setPrefs}
                onSettings={() => {
                  setMenu(false);
                  setSettings(true);
                }}
                onClose={() => setMenu(false)}
                appUpdate={appUpdate}
              />
            )}
          </div>
          <p className="hint">{dict.menu.hint}</p>
        </div>
        {open && (
          <Popover
            lang={lang}
            state={serving.enabled && ["partial", "mixed"].includes(serving.phase) ? "partial" : state}
            quotaState={quota}
            money={money}
            refreshScenario={refresh}
            healthRecovery={health}
            width={width}
            scan={scan.enabled && !serving.enabled ? scan : null}
            serving={serving.enabled ? serving : null}
            onClientChange={setClient}
            auxScenario={auxEnabled ? auxScenario : null}
            auxDefaultPreference={auxSettingsEnabled ? { value: auxSettingsModel.defaultScope, confirmed: auxSettingsModel.defaultConfirmed } : null}
            agy={agy}
            providerSwitch={providerSwitch}
          />
        )}
      </div>
      {settings && (
        <div className="window-backdrop" onMouseDown={() => setSettings(false)}>
          <div onMouseDown={(event) => event.stopPropagation()}>
            {params.has("auxSettings") && auxStage}
            {!auxSettingsEnabled && <TelemetryStageControls lang={lang} scenario={telemetryScenario} onScenario={setTelemetryScenario} />}
            <SettingsWindow lang={lang} prefs={prefs} onChange={setPrefs} onClose={() => setSettings(false)} telemetryScenario={telemetryScenario} eventDriven={serving.enabled} auxSettings={auxSettingsEnabled ? {model:auxSettingsModel,dispatch:auxDispatch} : null} tabbed={params.get("settingsTabs") !== "0"} initialPane={params.get("settingsPane")} agy={agy} appUpdate={appUpdate} />
          </div>
        </div>
      )}
    </main>
  );
}
