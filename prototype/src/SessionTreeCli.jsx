import { useState } from "react";
import { SESSION_TREE_CASES, SESSION_TREE_SIZES, sessionTreeSpecimen } from "./sessionTreeCli.js";

export function SessionTreeCli() {
  const params = new URLSearchParams(window.location.search);
  const requestedCase = params.get("sessionTree");
  const requestedSize = params.get("treeSize");
  const [state, setState] = useState(Object.hasOwn(SESSION_TREE_CASES, requestedCase) ? requestedCase : "roots");
  const [size, setSize] = useState(Object.hasOwn(SESSION_TREE_SIZES, requestedSize) ? requestedSize : "80x24");
  const { command, columns, rows, text, json, excerpt } = sessionTreeSpecimen(state, size);

  return <section aria-label="Session tree CLI specimens">
    <p className="cli-note">Synthetic session data</p>
    <label>Scenario <select value={state} onChange={(event) => setState(event.target.value)}>
      {Object.entries(SESSION_TREE_CASES).map(([key, entry]) => <option key={key} value={key}>{entry.label}</option>)}
    </select></label>{" "}
    <label>Terminal size <select value={size} onChange={(event) => setSize(event.target.value)}>
      {Object.entries(SESSION_TREE_SIZES).map(([key, [cols, lines]]) => <option key={key} value={key}>{cols} × {lines}</option>)}
    </select></label>
    <p><code>$ {command}</code></p>
    <div className="terminal">
      <div className="terminal-bar"><span>{rows ? `Terminal frame · ${columns} × ${rows}` : `${excerpt ? "stdout excerpt" : "stdout"} · ${columns} columns`}</span></div>
      <pre data-session-tree-state={state} data-session-tree-size={size} tabIndex={0}>
        <code style={{display: "block", width: `${columns}ch`, minHeight: rows ? `${rows * 1.65}em` : undefined}}>{text}</code>
      </pre>
    </div>
    {json && <div className="terminal">
      <div className="terminal-bar"><span>JSON · stdout</span></div>
      <pre tabIndex={0} data-session-tree-json={state}><code><b>$ {command.replace("--interactive", "--tokens")} --format json</b>{"\n"}{JSON.stringify(json, null, 2)}</code></pre>
    </div>}
  </section>;
}
