import { useState } from "react";
import { CliScan } from "./ScanProgress.jsx";
import { EngineCli } from "./ServingSnapshot.jsx";
import { StageControls, useStagePrefs } from "./Stage.jsx";
import { WORK_SIGNALS } from "./data.js";
import { catalogs } from "./i18n.js";
import { CLI_HEALTH_RECOVERY } from "./healthRecovery.js";
import { PricingCli } from "./PricingCli.jsx";
import { LAUNCHSERVICES } from "./launchservices.js";
import { OWNERSHIP, OWNERSHIP_STATES } from "./ownership.js";
import { AuxiliaryCli } from "./AuxiliaryCli.jsx";
import { SessionTreeCli } from "./SessionTreeCli.jsx";
import { CLI_FILE_IDENTITY_CASE, CLI_JSON_STATES, CLI_QUOTA_STATES, CLI_TEXT_ON_JSON_PAGE, quotaCliJson, quotaCliText } from "./quotaCli.js";

// CLI 原型。终端里没有布局可调，能被设计的只有三件事：分节、对齐列、以及
// 一个数字读不出来时写什么。所以这里渲染的是逐字符的真实输出，不是示意图。
// 文本本身不随语言切换：AgentDeck 的 CLI 输出是单一英文的，与面板不同。

const PAD = 16;
const BAR = 10;

function pad(label) {
  return label.padEnd(PAD, " ");
}

function bar(share) {
  const filled = Math.max(1, Math.round((share / 100) * BAR));
  return "█".repeat(filled) + "░".repeat(BAR - filled);
}

function plural(count, word) {
  return `${count} ${word}${count === 1 ? "" : "s"}`;
}

function money(value) {
  return `$${value.toFixed(2)}`;
}

function activityLines({ sub }) {
  const lines = [];
  for (const item of WORK_SIGNALS.activity) {
    const name = item.key[0].toUpperCase() + item.key.slice(1);
    lines.push(
      `${pad(name)}${bar(item.share)}  ${String(item.share).padStart(3)}%  ${money(item.cost).padStart(6)}  ${plural(item.events, "event")}`,
    );
    if (!sub) continue;
    for (const child of item.sub) {
      const childName = child.key[0].toUpperCase() + child.key.slice(1);
      lines.push(`  └ ${pad(childName).slice(0, PAD - 2)}            ${String(child.share).padStart(3)}%  ${money(child.cost).padStart(6)}  ${plural(child.events, "event")}`);
    }
  }
  return lines;
}

function workflowLines() {
  const w = WORK_SIGNALS.workflow;
  return [
    `${pad("FIRST EDIT")}${w.firstEditMinutes}m (median)`,
    `${pad("FILES TOUCHED")}${w.filesTouched}`,
    `${pad("REWORK")}${w.retries}  (edit, verify, edit again)`,
    `${pad("EDITS / SESSION")}${w.editsPerSession}`,
    `${pad("MOST TOUCHED")}${w.topFile} ×${w.topFileCount}`,
  ];
}

function toolingLines() {
  const t = WORK_SIGNALS.tooling;
  const rows = t.rows.map((item) => {
    const name = item.key === "mcp" ? "MCP" : item.key[0].toUpperCase() + item.key.slice(1);
    return `${pad(name)}${String(item.calls).padStart(3)} calls  ${String(item.share).padStart(3)}%`;
  });
  return [...rows, `${pad("TOP MCP SERVER")}${t.topServer} · ${t.topServerCalls}`];
}

// usage stats 的真实分节，取自 cmd/agentdeck/usage_stats_layout.go。
// 早前这里抄的是 usage summary 的分节，那是另一条命令。
const STATS_HEAD = [
  `${pad("TOKENS")}2,113,490`,
  `${pad("COST")}$5.28`,
  `${pad("SESSIONS")}12`,
];

const STATS_WEEKDAY = [
  `${pad("BUSIEST")}Wed · 31%`,
  `${pad("QUIETEST")}Sun · 2%`,
];

// 三段工作信号在 usage stats 里是默认输出的一部分，没有开关。一个只有
// GUI 才看得到的度量，也就是脚本读不到、diff 不出来、对不上账的度量。
const SAMPLES = [
  {
    id: "stats",
    command: "agentdeck usage stats --period 7d",
    note: { zh: "默认输出，无开关。插在 ACTIVITY BY WEEKDAY / HOUR 之后、COVERAGE 之前；此处标题是 WORK KIND，避开与既有 ACTIVITY 分节重名。", en: "Default output, no flag. Inserted after ACTIVITY BY WEEKDAY / HOUR and before COVERAGE; titled WORK KIND here to avoid colliding with the existing ACTIVITY section." },
    blocks: [
      ["📊 USAGE STATS · LAST 7 DAYS", STATS_HEAD],
      ["▦ ACTIVITY BY WEEKDAY / HOUR · TOKENS", STATS_WEEKDAY],
      ["🧭 WORK KIND", activityLines({ sub: false })],
      ["🧱 WORKFLOW", workflowLines()],
      ["🔧 TOOLING", toolingLines()],
    ],
  },
  {
    id: "signals",
    command: "agentdeck usage signals --period 7d",
    note: { zh: "单独子命令：只出三段信号，供筛选与脚本读取。", en: "The dedicated subcommand: the three sections alone, for filtering and scripting." },
    blocks: [
      ["🧭 ACTIVITY", activityLines({ sub: false })],
      ["🧱 WORKFLOW", workflowLines()],
      ["🔧 TOOLING", toolingLines()],
    ],
  },
  {
    id: "kind",
    command: "agentdeck usage signals --kind activity --sub",
    note: { zh: "--kind 收到一个模块，--sub 展开子类。面板第二层看到的同一组数字。", en: "--kind narrows to one module, --sub expands the subcategories — the same numbers the panel's second level shows." },
    blocks: [["🧭 ACTIVITY", activityLines({ sub: true })]],
  },
  {
    id: "filter",
    command: "agentdeck usage signals --activity debugging --client claude",
    note: { zh: "--activity 按类型或子类筛，与 --client、--period 组合。", en: "--activity filters by category or subcategory, and composes with --client and --period." },
    blocks: [
      [
        "🧭 ACTIVITY",
        [
          `${pad("Debugging")}${bar(100)}  100%  ${money(0.91).padStart(6)}   7 events`,
          `  └ ${pad("Investigation").slice(0, PAD - 2)}             34%  ${money(0.31).padStart(6)}   3 events`,
          `  └ ${pad("Repair").slice(0, PAD - 2)}             66%  ${money(0.60).padStart(6)}   4 events`,
        ],
      ],
    ],
  },
  {
    id: "session",
    command: "agentdeck session show 01J8F2 --activity",
    note: { zh: "单会话一行。会话级类型有定义：成本占比最高的大类，并列时取 turn 数多的。", en: "One line per session. The session-level kind is defined: the category holding the largest share of cost, ties broken by turn count." },
    blocks: [
      [
        "🗂  SESSION",
        [
          `${pad("CLIENT")}Codex`,
          `${pad("PROJECT")}agent-deck`,
          `${pad("TURNS")}18`,
          `${pad("SIGNALS")}Coding · 12 tool calls · 3 files · first edit 4m`,
        ],
      ],
    ],
  },
  {
    id: "empty",
    command: "agentdeck usage signals --period today --client codex",
    note: { zh: "不可确定与零是两回事：没有 turn 就说没有 turn，不写 0%。退出码仍是 0。", en: "Unavailable is not zero. With no turn in scope it says so rather than printing 0%. Exit code stays 0." },
    blocks: [
      ["🧭 ACTIVITY", ["No turn in the selected scope."]],
      [
        "🧱 WORKFLOW",
        [
          `${pad("FIRST EDIT")}—`,
          `${pad("FILES TOUCHED")}—`,
          `${pad("REWORK")}—`,
          `${pad("EDITS / SESSION")}—`,
          `${pad("MOST TOUCHED")}—`,
        ],
      ],
      ["🔧 TOOLING", ["No tool call in the selected scope."]],
    ],
  },
];

const JSON_SAMPLE = `$ agentdeck usage signals --period 7d --format json
{
  "period": "7d",
  "client": "all",
  "activity": {
    "available": true,
    "cost_basis": "turn",
    "kinds": [
      {
        "kind": "coding",
        "share": 52.0,
        "cost": 2.74,
        "events": 21,
        "sub": [
          { "kind": "feature", "share": 24.0, "cost": 1.26, "events": 9 }
        ]
      }
    ]
  },
  "workflow": {
    "available": true,
    "first_edit_seconds": 132,
    "files_touched": 7,
    "retries": 3,
    "edits_per_session": 4.0,
    "top_file": "tasks.md",
    "top_file_edits": 4
  },
  "tooling": {
    "available": true,
    "calls": 82,
    "groups": 4,
    "rows": [{ "kind": "bash", "calls": 32, "share": 39.0 }],
    "top_mcp_server": "codegraph",
    "top_mcp_calls": 5
  }
}`;

export function CliSurface() {
  const stage = useStagePrefs();
  const { lang, theme } = stage;
  const dict = catalogs[lang];
  // 订阅额度页签只在 quota= 指向本主题的状态时出现，既有 CLI 页面连导航都不变。
  const quotaTab = CLI_QUOTA_STATES.includes(stage.quota);
  // JSON 标本按 quota= 选中的状态给出一段；cliCase=fileIdentityChanged 是只有 CLI 才有的情形。
  const cliParams = new URLSearchParams(window.location.search);
  const jsonKey = cliParams.get("cliCase") === CLI_FILE_IDENTITY_CASE
    ? CLI_FILE_IDENTITY_CASE
    : CLI_JSON_STATES.includes(stage.quota) ? stage.quota : null;
  const jsonTab = jsonKey != null;
  // 显式且有效的 cliTab=json 压过其他查询参数；没有它时，既有链接的落点不变。
  const jsonRequested = jsonTab && cliParams.get("cliTab") === "json";
  const openJson = jsonTab && !quotaTab;
  const initialActive = jsonRequested ? "quota-json" : cliParams.has("sessionTree") ? "session-tree" : new URLSearchParams(window.location.search).has("auxiliary") ? "auxiliary" : new URLSearchParams(window.location.search).has("ownership") ? "ownership" : new URLSearchParams(window.location.search).has("engine") ? "engine" : new URLSearchParams(window.location.search).has("launchservices") ? "launchservices" : new URLSearchParams(window.location.search).has("scan")
    ? "scan"
    : new URLSearchParams(window.location.search).has("health") ? "recovery" : openJson ? "quota-json" : quotaTab ? "quota" : SAMPLES[0].id;
  const [active, setActive] = useState(cliParams.has("pricingCli") ? "pricing" : initialActive);
  const sample = SAMPLES.find((item) => item.id === active);
  const recoveryKey = stage.health === "baseline" ? "stateLive" : stage.health;
  const recovery = CLI_HEALTH_RECOVERY[recoveryKey];
  const [registrationState, setRegistrationState] = useState(new URLSearchParams(window.location.search).get("launchservices") || "conflict");
  const registration = LAUNCHSERVICES[registrationState] || LAUNCHSERVICES.unknown;
  const requestedOwnership = new URLSearchParams(window.location.search).get("ownership");
  const [ownershipState, setOwnershipState] = useState(OWNERSHIP[requestedOwnership] ? requestedOwnership : "refused_state");
  const ownership = OWNERSHIP[ownershipState];

  return (
    <main className="stage" data-theme={theme}>
      <StageControls prefs={stage} showState={false} showQuota={false} showHealth />
      <div className="stage-body cli-body">
        <nav className="cli-tabs">
          {quotaTab && <button type="button" data-cli-quota-tab className={active === "quota" ? "active" : ""} onClick={() => setActive("quota")}>quota</button>}
          {jsonTab && <button type="button" data-cli-quota-json-tab className={active === "quota-json" ? "active" : ""} onClick={() => setActive("quota-json")}>quota json</button>}
          <button type="button" data-cli-pricing-tab className={active === "pricing" ? "active" : ""} onClick={() => setActive("pricing")}>pricing</button>
          <button type="button" className={active === "auxiliary" ? "active" : ""} onClick={() => setActive("auxiliary")}>auxiliary</button>
          <button type="button" className={active === "session-tree" ? "active" : ""} onClick={() => setActive("session-tree")}>session tree</button>
          <button type="button" className={active === "engine" ? "active" : ""} onClick={() => setActive("engine")}>engine</button>
          <button type="button" className={active === "launchservices" ? "active" : ""} onClick={() => setActive("launchservices")}>launchservices</button>
          <button type="button" data-cli-ownership-tab className={active === "ownership" ? "active" : ""} onClick={() => setActive("ownership")}>ownership</button>
          <button type="button" data-cli-scan-tab className={active === "scan" ? "active" : ""} onClick={() => setActive("scan")}>scan</button>
          <button type="button" data-cli-recovery-tab className={active === "recovery" ? "active" : ""} onClick={() => setActive("recovery")}>recovery</button>
          {SAMPLES.map((item) => (
            <button type="button" key={item.id} className={item.id === active ? "active" : ""} onClick={() => setActive(item.id)}>
              {item.id}
            </button>
          ))}
        </nav>
        {active === "quota-json" && jsonTab ? <>
          <p className="cli-note">{lang === "zh" ? "claude-local-quota JSON 标本：只列 data.clients[] 里的 Claude 对象并缩进显示；真实命令把整个信封输出为一行。合成数据，不证明任何运行时行为。" : "claude-local-quota JSON specimen: only the Claude object from data.clients[], indented here; the command prints the whole envelope on one line. Synthetic data; no runtime behavior is proven."}</p>
          {CLI_TEXT_ON_JSON_PAGE.includes(jsonKey) && (
            <div className="terminal" data-cli-quota-case-text={jsonKey}>
              <div className="terminal-bar"><i /><i /><i /><span>{jsonKey === CLI_FILE_IDENTITY_CASE ? (lang === "zh" ? "文件账号已切换 · 文本" : "File identity changed · text") : `${catalogs[lang].states.quotaVariants[jsonKey]} · ${lang === "zh" ? "文本" : "text"}`}</span></div>
              <pre tabIndex={0}><code><b>$ agentdeck quota</b>{"\n"}{quotaCliText(jsonKey)}</code></pre>
            </div>
          )}
          <div className="terminal" data-cli-quota-json={jsonKey}>
            <div className="terminal-bar"><i /><i /><i /><span>{jsonKey === CLI_FILE_IDENTITY_CASE ? (lang === "zh" ? "文件账号已切换 · JSON" : "File identity changed · JSON") : catalogs[lang].states.quotaVariants[jsonKey]}</span></div>
            <pre tabIndex={0}><code><b>$ agentdeck --format json quota</b>{"\n"}{quotaCliJson(jsonKey)}</code></pre>
          </div>
        </> : active === "quota" ? <>
          <p className="cli-note">{lang === "zh" ? "claude-local-quota 字符标本：上为归属已确认，下为归属未确认；下段多一行归属句，且 5 小时窗来自没有账号比较值的 StatusLine 捕获。合成数据，时区固定 UTC，不证明任何运行时行为。" : "claude-local-quota character specimens: attribution confirmed first, unconfirmed second; the second adds the attribution line, and its 5-hour window comes from a StatusLine capture with no account comparison value. Synthetic data, fixed to UTC; no runtime behavior is proven."}</p>
          {CLI_QUOTA_STATES.map((variant) => (
            <div className="terminal" key={variant} data-cli-quota={variant}>
              <div className="terminal-bar"><i /><i /><i /><span>{catalogs[lang].states.quotaVariants[variant]}</span></div>
              <pre tabIndex={0}><code><b>$ agentdeck quota</b>{"\n"}{quotaCliText(variant)}</code></pre>
            </div>
          ))}
        </> : active === "auxiliary" ? <AuxiliaryCli /> : active === "session-tree" ? <SessionTreeCli /> : active === "ownership" ? <>
          <label>Ownership state <select value={ownershipState} onChange={(event) => setOwnershipState(event.target.value)}>{OWNERSHIP_STATES.map((state) => <option key={state}>{state}</option>)}</select></label>
          <p className="cli-note">installed-state-ownership candidate character specimens. {ownership.proves} Exit {ownership.exit}. No runtime behavior is proven.</p>
          <div className="terminal" data-cli-ownership={ownershipState} data-cli-ownership-exit={ownership.exit}><div className="terminal-bar"><i /><i /><i /><span>text · stderr then stdout</span></div><pre tabIndex={0}><code><b>$ {ownership.command}</b>{"\n"}{ownership.stderr ? <em>{ownership.stderr}</em> : null}{ownership.stdout}</code></pre></div>
          <div className="terminal"><div className="terminal-bar"><i /><i /><i /><span>--format json · {ownership.exit === 0 ? "stdout" : "stderr"}</span></div><pre tabIndex={0}><code>{ownership.json}</code></pre></div>
        </> : active === "engine" ? <EngineCli stage={stage} /> : active === "pricing" ? <PricingCli lang={lang} /> : active === "launchservices" ? <>
          <label>Registration state <select value={registrationState} onChange={(event) => setRegistrationState(event.target.value)}>{Object.keys(LAUNCHSERVICES).map((state) => <option key={state}>{state}</option>)}</select></label>
          <p className="cli-note">Candidate character specimens. Existing checks abbreviated; no native health or recovery acceptance.</p>
          <div className="terminal" data-cli-launchservices={registrationState}><div className="terminal-bar"><i /><i /><i /><span>text</span></div><pre tabIndex={0}><code><b>$ agentdeck doctor</b>{"\n"}{registration.text}</code></pre></div>
          <div className="terminal"><div className="terminal-bar"><i /><i /><i /><span>JSON success envelope</span></div><pre tabIndex={0}><code>{registration.json}</code></pre></div>
        </> : active === "scan" ? <CliScan stage={stage} /> : active === "recovery" ? <>
        <p className="cli-note">{dict.states.healthRecoveryCliNote}</p>
        <div className="terminal" data-cli-health-state={recoveryKey}>
          <div className="terminal-bar"><i /><i /><i /><span>text</span></div>
          <pre tabIndex={0}><code><b>$ {recovery.command}</b>{"\n"}{recovery.text}</code></pre>
        </div>
        <div className="terminal">
          <div className="terminal-bar"><i /><i /><i /><span>required JSON fields · container owned by architecture</span></div>
          <pre tabIndex={0}><code>{recovery.json}</code></pre>
        </div>
        </> : <>
        <p className="cli-note">{sample.note[lang]}</p>
        <div className="terminal">
          <div className="terminal-bar">
            <i />
            <i />
            <i />
            <span>{dict.sessions.signals} — agentdeck</span>
          </div>
          <pre tabIndex={0}>
            <code>
              <b>$ {sample.command}</b>
              {"\n"}
              {sample.blocks.map(([title, lines]) => (
                <span key={title}>
                  {"\n"}
                  <em>{title}</em>
                  {"\n"}
                  {lines.join("\n")}
                  {"\n"}
                </span>
              ))}
            </code>
          </pre>
        </div>
        <div className="terminal">
          <div className="terminal-bar">
            <i />
            <i />
            <i />
            <span>--format json</span>
          </div>
          <pre tabIndex={0}>
            <code>{JSON_SAMPLE}</code>
          </pre>
        </div>
        </>}
      </div>
    </main>
  );
}
