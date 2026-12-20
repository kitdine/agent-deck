import { useState } from "react";
import { ChartBar, ChartPieSlice, ClockCounterClockwise, ShieldCheck } from "@phosphor-icons/react";
import { Popover } from "./Popover.jsx";
import { CompareCard } from "./Readability.jsx";
import { Composition, Frame, Magnitude, Rhythm, Trust, WidgetReadabilityContext, usageHeader } from "./Widgets.jsx";
import { catalogs } from "./i18n.js";
import { rhythm } from "./data.js";
import { comparisonSpecimen, openCodeClients, openCodePeriods, openCodeTranscript, openCodeView } from "./opencodeUsage.js";
import "./opencodeSpecimens.css";

const cards = [
  ["magnitude", Magnitude, ChartBar], ["composition", Composition, ChartPieSlice],
  ["trust", Trust, ShieldCheck], ["rhythm", Rhythm, ClockCounterClockwise],
];
const sizes = ["small", "medium", "large"];
const missing = { zh: "该端用量数据不可用", en: "Usage unavailable for this client" };
const useReadability = { exactFill: true };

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
      <div className="rd oc-capture" data-oc-ready="comparison">
        <CompareCard lang={lang} sampleKey={scenario} specimen={comparisonSpecimen(scenario)} clientOrder={openCodeClients.slice(1)} />
      </div>
    );
  }
  return (
    <div className="oc-capture" data-oc-ready="widget">
      <label className="oc-widget-picker">
        {lang === "zh" ? "客户端" : "Client"}{" "}
        <select value={client} onChange={(event) => setClient(event.target.value)}>
          {openCodeClients.map((item) => <option key={item} value={item}>{dict.clients[item]}</option>)}
        </select>
      </label>
      <WidgetReadabilityContext.Provider value={useReadability}>
        <div className="oc-widget-grid">
          {cards.flatMap(([kind, Renderer, Icon]) => sizes.map((size) => (
            <div key={`${kind}-${size}`} className="oc-widget-item" data-oc-widget={`${kind}-${size}`}>
              {views.today.unavailable ? (
                <Frame kind={kind} size={size} lang={lang} {...usageHeader(kind, size, dict, client)} Icon={Icon}>
                  <p className="w-quota-none" data-oc-missing>{missing[lang]}</p>
                </Frame>
              ) : <Renderer size={size} lang={lang} usageClient={client} specimen={specimen} />}
            </div>
          )))}
        </div>
      </WidgetReadabilityContext.Provider>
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
