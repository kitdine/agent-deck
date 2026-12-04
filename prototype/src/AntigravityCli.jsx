import { useState } from "react";
import { StageControls, useStagePrefs } from "./Stage.jsx";
import { AGY_CLI } from "./antigravityCli.js";

export function AntigravityCli() {
  const stage = useStagePrefs();
  const key = new URLSearchParams(window.location.search).get("agyCli");
  const [name, setName] = useState(Object.hasOwn(AGY_CLI, key) ? key : "pending-start");
  const fixture = AGY_CLI[name];
  const zh = stage.lang === "zh";
  return (
    <main className="stage" data-theme={stage.theme}>
      <StageControls prefs={stage} showState={false} showWidth={false} showQuota={false} />
      <div className="stage-body cli-body agy-cli-specimen" data-agy-cli={name}>
        <label>
          {zh ? "终端样例" : "Terminal specimen"}{" "}
          <select value={name} onChange={(event) => setName(event.target.value)}>
            {Object.keys(AGY_CLI).map((value) => <option key={value}>{value}</option>)}
          </select>
        </label>
        {fixture.excerpt && <p className="cli-note">{zh ? "仅展示相关输出片段" : "Relevant output excerpt"}</p>}
        {["text", "json"].filter((format) => fixture[format]).map((format) => {
          const { command, stdout, stderr, exit } = fixture[format];
          return (
            <section key={format} className="terminal" data-format={format}>
              <div className="terminal-bar">
                <i /><i /><i /><span>{format === "json" ? "JSON" : zh ? "文本" : "Text"} · {zh ? "退出码" : "Exit"} {exit}</span>
              </div>
              <pre tabIndex={0}><code>$ {command}</code></pre>
              <p className="cli-note">stdout</p>
              <pre tabIndex={0}><code data-stream="stdout">{stdout}</code></pre>
              <p className="cli-note">stderr</p>
              <pre tabIndex={0}><code data-stream="stderr">{stderr}</code></pre>
            </section>
          );
        })}
      </div>
    </main>
  );
}
