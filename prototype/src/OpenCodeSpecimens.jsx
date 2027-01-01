import { useEffect, useRef, useState } from "react";
import { ChartBar, ChartPieSlice, ClockCounterClockwise, ShieldCheck } from "@phosphor-icons/react";
import { Popover } from "./Popover.jsx";
import { CompareCard } from "./Readability.jsx";
import { Composition, Frame, Magnitude, Rhythm, SpokenCounts, Trust, WidgetReadabilityContext, WidgetUsageStateContext, usageHeader } from "./Widgets.jsx";
import { ReadPercent, ReadTrack } from "./ReadabilityTrack.jsx";
import { catalogs } from "./i18n.js";
import { rhythm } from "./data.js";
import { comparisonSpecimen, openCodeClients, openCodePeriods, openCodeTranscript, openCodeView } from "./opencodeUsage.js";
import { WIDGET_CASES, overviewState } from "./opencodeWidgetCases.js";
import { measureWidget } from "./widgetFit.js";
import { observedText, reconciliationCounts } from "./widgetUsageCopy.js";
import "./opencodeSpecimens.css";

const cards = [
  ["magnitude", Magnitude, ChartBar], ["composition", Composition, ChartPieSlice],
  ["trust", Trust, ShieldCheck], ["rhythm", Rhythm, ClockCounterClockwise],
];
const sizes = ["small", "medium", "large"];
// 用量读不到时的正文：两行字。第二行的原因与特大对比的行同文。
const unavailableCopy = {
  zh: { all: "数据不可用", client: "该端用量数据不可用", unattributed: "暂无归因数据", noActivity: "无活动",
    reasons: { noScope: "快照缺少该客户端", unread: "数据未读到", noPeriods: "用量时段不可用", noPeriod: "所选时段没有数据项" } },
  en: { all: "Data unavailable", client: "Usage unavailable for this client", unattributed: "No attribution data", noActivity: "No activity",
    reasons: { noScope: "Snapshot has no entry for this client", unread: "Data not read", noPeriods: "Usage periods unavailable", noPeriod: "No entry for this period" } },
};
const useReadability = { exactFill: true };

function NoticeFrame({ kind, size, lang, client, children }) {
  return (
    <Frame kind={kind} size={size} lang={lang} {...usageHeader(kind, size, catalogs[lang], client)} Icon={cards.find((item) => item[0] === kind)[2]}>
      {children}
    </Frame>
  );
}

// 用量读不到：快照缺少该客户端、整块用量没有读到，或者该客户端没有任何用量数据。四种卡、三个尺寸画法相同。
function UnavailableUsage({ reason, ...props }) {
  const copy = unavailableCopy[props.lang];
  return (
    <NoticeFrame {...props}>
      <p className="rd-q-none" data-oc-missing={reason}>
        <b>{props.client === "all" ? copy.all : copy.client}</b><small>{copy.reasons[reason]}</small>
        <SpokenCounts {...props} />
      </p>
    </NoticeFrame>
  );
}

// 可信度没有可读的归因：今天一次调用也没有时写「无活动」，今天没有归因数据时写「暂无归因数据」。
// 三个尺寸写同一句，中、大号保留计价覆盖，没有数就写 —。
function TrustNotice({ reason, ...props }) {
  const { lang, size } = props;
  const dict = catalogs[lang];
  const idle = reason === "noActivity";
  const unknown = lang === "zh" ? (idle ? "无需计价的调用" : "计价不可用") : idle ? "Nothing to price" : "Pricing unavailable";
  const text = <b>{unavailableCopy[lang][reason]}</b>;
  if (size === "small") return <NoticeFrame {...props}><p className="rd-q-none">{text}</p></NoticeFrame>;
  if (size === "medium") return (
    <NoticeFrame {...props}>
      <p className="rd-q-none">{text}</p>
      <div className="w-coverage" style={{ marginTop: "auto" }}>
        <div><span>{dict.attribution.coverage}</span><ReadPercent value={null} format={String} lang={lang} as="strong" className="tone-text-info" unknown={unknown} /></div>
        <ReadTrack value={null} tone="info" />
      </div>
    </NoticeFrame>
  );
  return (
    <NoticeFrame {...props}>
      <span className="w-eyebrow">{dict.widgets.measurement}</span>
      <p className="rd-q-none" style={{ flex: "none", marginTop: 2 }}>{text}</p>
      <div className="w-divider"><span className="w-eyebrow">{dict.attribution.coverage}</span><ReadPercent value={null} format={String} lang={lang} as="small" unknown={unknown} /></div>
    </NoticeFrame>
  );
}

function OpenCodeWidgetSpecimens({ lang, scenario, gallery }) {
  const dict = catalogs[lang];
  const [client, setClient] = useState("opencode");
  const views = Object.fromEntries(openCodePeriods.map((period) => [period, openCodeView(client, period, scenario, "widget")]));
  const active = views.today.totals.events > 0;
  const schedule = {
    ...rhythm.claude, activeDays: Number(active), busiestDay: 2, quietestDay: 0, peakStart: 14, peakEnd: 15,
    cells: rhythm.claude.cells.map((cell) => ({
      ...cell, intensity: active && cell.weekday === 2 && cell.hour === 14 ? 5 : 0,
    })),
  };
  const specimen = { views, rhythm: schedule };
  if (!gallery) {
    return (
      <div className="rd oc-capture oc-native" data-oc-ready="comparison">
        <CompareCard lang={lang} sampleKey={scenario} specimen={comparisonSpecimen(scenario)} clientOrder={openCodeClients.slice(1)} />
      </div>
    );
  }
  return (
    <div className="rd oc-capture oc-native" data-oc-ready="widget">
      <label className="oc-widget-picker">
        {lang === "zh" ? "客户端" : "Client"}{" "}
        <select value={client} onChange={(event) => setClient(event.target.value)}>
          {openCodeClients.map((item) => <option key={item} value={item}>{dict.clients[item]}</option>)}
        </select>
      </label>
      <WidgetReadabilityContext.Provider value={useReadability}>
        <div className="oc-widget-grid">
          {cards.flatMap(([kind, Renderer]) => sizes.map((size) => (
            <div key={`${kind}-${size}`} className="oc-widget-item" data-oc-widget={`${kind}-${size}`}>
              {views.today.unavailable ? (
                <UnavailableUsage kind={kind} size={size} lang={lang} client={client} reason="noScope" />
              ) : kind === "trust" && !active ? <TrustNotice kind={kind} size={size} lang={lang} client={client} reason="noActivity" />
                : <WidgetUsageStateContext.Provider value={overviewState(client, size, views)}>
                  <Renderer size={size} lang={lang} usageClient={client} specimen={specimen} />
                </WidgetUsageStateContext.Provider>}
            </div>
          )))}
        </div>
      </WidgetReadabilityContext.Provider>
    </div>
  );
}

// 一张卡一条状态。标题里的余量由页面当场量出。
function WidgetCase({ item, lang }) {
  const ref = useRef(null);
  const [fit, setFit] = useState(null);
  useEffect(() => {
    const timer = setTimeout(() => setFit(measureWidget(ref.current)), 60);
    return () => clearTimeout(timer);
  }, []);
  const Renderer = cards.find(([kind]) => kind === item.kind)?.[1];
  const names = { magnitude: "量级", composition: "构成", trust: "可信度", rhythm: "节律", comparison: "客户端对比" };
  const sizeNames = { small: "小号", medium: "中号", large: "大号", xl: "特大" };
  return (
    <figure className="oc-card" data-oc-card={item.id} data-oc-fit={fit ? JSON.stringify(fit) : undefined}>
      <figcaption>
        <b>{sizeNames[item.size]}{names[item.kind]}</b>
        {item.title}
        {fit && <>{item.title ? " · 余量 " : "余量 "}{fit.spare}{item.size === "large" && item.kind === "magnitude" && fit.chart != null ? `，走势图 ${fit.chart}` : ""}</>}
      </figcaption>
      <div className="rd oc-capture oc-native" ref={ref} style={item.state.chartHeight ? { "--rd-chart-max": `${item.state.chartHeight}px` } : undefined}>
        {item.kind === "comparison" ? (
          <CompareCard lang={lang} sampleKey="current" specimen={item.specimen?.() ?? comparisonSpecimen("current")} clientOrder={openCodeClients.slice(1)}
            notes={{ opencode: { counts: reconciliationCounts(item.state.reconciliation, lang), observation: observedText(item.state.observedMinutes, lang) } }} />
        ) : (
          <WidgetReadabilityContext.Provider value={useReadability}>
            <WidgetUsageStateContext.Provider value={item.state}>
              {item.unavailable ? <UnavailableUsage kind={item.kind} size={item.size} client={item.client} lang={lang} reason={item.unavailable} />
                : item.trust ? <TrustNotice kind="trust" size={item.size} client={item.client} lang={lang} reason={item.trust} />
                : <Renderer size={item.size} lang={lang} usageClient={item.client} specimen={item.specimen()} />}
            </WidgetUsageStateContext.Provider>
          </WidgetReadabilityContext.Provider>
        )}
      </div>
    </figure>
  );
}

function OpenCodeWidgetCases({ lang, only }) {
  return (
    <div className="oc-cards" data-oc-ready="cards">
      {WIDGET_CASES.filter((item) => !only || item.id === only).map((item) => <WidgetCase key={item.id} item={item} lang={lang} />)}
    </div>
  );
}

function OpenCodeCliSpecimen() {
  const transcript = openCodeTranscript();
  return (
    <div className="oc-capture oc-terminal-pair" data-oc-ready="cli">
      {Object.entries(transcript).map(([key, text]) => (
        <div className="terminal" key={key} data-oc-terminal={key}>
          <div className="terminal-bar"><i /><i /><i /><span>{key === "stats" ? "agentdeck usage stats --client opencode --period today · stdout excerpts" : "agentdeck usage reconcile --client opencode --group-by session · stdout"}</span></div>
          <pre><code>{text}</code></pre>
        </div>
      ))}
    </div>
  );
}

export function OpenCodeSpecimens() {
  const params = new URLSearchParams(window.location.search);
  const lang = params.get("lang") === "zh" ? "zh" : "en";
  const theme = params.get("theme") === "dark" ? "dark" : "light";
  const scenario = params.get("oc") ?? "current";
  const surface = params.get("surface");
  return (
    <main className="stage oc-stage" data-theme={theme}>
      {surface === "cli" ? <OpenCodeCliSpecimen /> :
        surface === "widget-cards" ? <OpenCodeWidgetCases lang={lang} only={params.get("card")} /> :
        surface === "widgets" || surface === "widget-readability" ? (
          <OpenCodeWidgetSpecimens lang={lang} scenario={scenario} gallery={surface === "widgets"} />
        ) : (
          <div className="oc-capture" data-oc-ready="menubar">
            <Popover lang={lang} width="420" initialTab="usage" embedded
              usageSpecimen={{ clients: openCodeClients, view: (client, period) => openCodeView(client, period, scenario) }} />
          </div>
        )}
    </main>
  );
}
