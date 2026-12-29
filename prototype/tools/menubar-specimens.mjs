// 菜单栏条件总览的出图与自检。
//   node tools/menubar-specimens.mjs [--out <dir>]      出图，默认使用新的临时目录
//   node tools/menubar-specimens.mjs --only '^reset'    只出匹配的图
//   node tools/menubar-specimens.mjs --catalog --check  核对 README 和现行目录并逐项检查页面
//   node tools/menubar-specimens.mjs --usage-round --check  检查本轮用量提示
//   node tools/menubar-specimens.mjs --source-health --check  检查来源健康标本
//   node tools/menubar-specimens.mjs --t5 --check       检查 T5 专题标本
// 先 npm run build:single。用系统 Chrome（CHROME 可改路径），没有其他依赖。
import { spawn } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { MENUBAR_CASES, T5_MENUBAR_CASES, caseQuery } from "../src/menubarCases.js";
import { paletted } from "./paletted-png.mjs";
import { verifyT5 } from "./t5-menubar-checks.mjs";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const args = process.argv.slice(2);
const option = (name) => (args.includes(name) ? args[args.indexOf(name) + 1] : null);
const check = args.includes("--check");
const sourceHealth = args.includes("--source-health");
if (sourceHealth && args.includes("--usage-round")) throw new Error("--source-health and --usage-round select different specimen sets");
const round = sourceHealth ? await import("./source-health-specimens.mjs")
  : args.includes("--usage-round") ? await import("./usage-round-specimens.mjs") : null;
const t5 = args.includes("--t5");
const catalog = check && !round && !t5;
if (args.includes("--catalog") && !catalog) throw new Error("--catalog requires --check and selects the current menu bar cases only");
if (t5 && round) throw new Error("--t5 selects a different specimen set from --usage-round and --source-health");
const only = option("--only") && new RegExp(option("--only"));
const shelf = t5
  ? resolve(root, "../docs/topics/menubar-popover-simplification/ux/prototype")
  : join(root, "specimens", round?.shelf ?? "usage-round");
const outputDir = option("--out");
if (args.includes("--out") && (!outputDir || outputDir.startsWith("--"))) throw new Error("--out requires a directory");
const preview = join(root, "preview.html");
const problems = [];

if (!existsSync(preview)) {
  console.error("missing preview.html — run npm run build:single first");
  process.exit(1);
}

if (catalog) {
  const ids = new Set(MENUBAR_CASES.map((item) => item.id));
  if (ids.size !== MENUBAR_CASES.length) problems.push("duplicate case id");
  const readme = readFileSync(join(root, "README.md"), "utf8").match(/<!-- menubar-cases:start -->([\s\S]*?)<!-- menubar-cases:end -->/)?.[1] ?? "";
  // 一格里可以写 `a-{b,c}`，展开后逐个核对。
  const listed = new Set([...readme.matchAll(/`([a-z]+-[a-z0-9{},-]+)`/g)].flatMap(([, text]) => expand(text)));
  if (listed.size === 0) problems.push("README lists no case");
  for (const id of listed) if (!ids.has(id)) problems.push(`README lists unknown case ${id}`);
  for (const id of ids) if (!listed.has(id)) problems.push(`README misses ${id}`);
}

function expand(text) {
  const group = text.match(/\{([^}]*)\}/);
  return group ? group[1].split(",").flatMap((part) => expand(text.replace(group[0], part))) : [text];
}

const HIDE = "*,*::before,*::after{animation:none!important;transition:none!important;caret-color:transparent!important}.stage-controls,.scan-stage-controls,.stage>label,.hint{display:none!important}";
const FULL = ".popover{height:auto!important;max-height:none!important}.popover .scroll{overflow:visible!important;flex:none!important;padding-bottom:14px}.rhythm{display:none!important}";
const FRAME = {
  panel: { css: `${FULL}.menubar-strip{visibility:hidden}`, select: ".popover,.hint-bubble,.quota-flyout,.asc-copy-menu" },
  menubar: { css: FULL, select: ".menubar-item,.popover,.hint-bubble" },
  window: { css: ".menubar-strip{visibility:hidden}", select: ".popover,.hint-bubble,.quota-flyout" },
  board: { css: "", select: ".pricing-specimens section" },
};

const profile = mkdtempSync(join(tmpdir(), "menubar-specimens-"));
const offline = round || t5 ? ["--disable-background-networking", "--disable-component-update", "--disable-sync", "--no-proxy-server", "--host-resolver-rules=MAP * ~NOTFOUND"] : [];
const chrome = spawn(process.env.CHROME ?? "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", ["--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "--no-first-run", ...offline, "--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding", "--hide-scrollbars", "about:blank"], { stdio: ["ignore", "ignore", "pipe"] });
const endpoint = await new Promise((done, fail) => {
  let text = "";
  const timer = setTimeout(() => {
    chrome.kill();
    fail(new Error("Chrome did not expose its debugging endpoint"));
  }, 10000);
  const stop = (error) => {
    clearTimeout(timer);
    fail(error);
  };
  chrome.once("error", stop);
  chrome.once("exit", () => stop(new Error("Chrome exited before exposing its debugging endpoint")));
  chrome.stderr.on("data", (chunk) => {
    text += chunk;
    const found = text.match(/DevTools listening on (ws:\S+)/);
    if (found) {
      clearTimeout(timer);
      done(found[1]);
    }
  });
});
const socket = new WebSocket(endpoint);
await new Promise((done, fail) => {
  const timer = setTimeout(() => {
    chrome.kill();
    fail(new Error("Chrome debugging socket did not open"));
  }, 10000);
  socket.addEventListener("open", () => {
    clearTimeout(timer);
    done();
  }, { once: true });
  socket.addEventListener("error", () => {
    clearTimeout(timer);
    chrome.kill();
    fail(new Error("Chrome debugging socket failed"));
  }, { once: true });
});
const pending = new Map();
let serial = 0;
socket.addEventListener("message", ({ data }) => {
  const message = JSON.parse(data);
  const entry = pending.get(message.id);
  if (!entry) return;
  pending.delete(message.id);
  clearTimeout(entry.timer);
  message.error ? entry.fail(new Error(message.error.message)) : entry.done(message.result);
});
const send = (method, params = {}, sessionId) =>
  new Promise((done, fail) => {
    const id = ++serial;
    const timer = setTimeout(() => {
      pending.delete(id);
      fail(new Error(`${method} timed out`));
    }, 25000);
    pending.set(id, { done, fail, timer });
    socket.send(JSON.stringify({ id, method, params, sessionId }));
  });

async function shoot(item) {
  const { targetId } = await send("Target.createTarget", { url: "about:blank", newWindow: true });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  const call = (method, params) => send(method, params, sessionId);
  const run = async (expression) => {
    const { result, exceptionDetails } = await call("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
    if (exceptionDetails) throw new Error(exceptionDetails.exception?.description ?? exceptionDetails.text);
    return result.value;
  };
  try {
    const size = (height) => call("Emulation.setDeviceMetricsOverride", { width: item.viewportWidth ?? (item.frame === "board" ? 1880 : 1200), height, deviceScaleFactor: 2, mobile: false });
    await size(1700);
    await call("Page.enable");
    if (round || t5) await call("Page.bringToFront");
    const frame = FRAME[item.frame];
    await call("Page.addScriptToEvaluateOnNewDocument", {
      source: `addEventListener("DOMContentLoaded",()=>{const s=document.createElement("style");s.textContent=${JSON.stringify(HIDE + frame.css)};document.head.append(s)})`,
    });
    const query = t5 ? "?" + new URLSearchParams({ case: item.id, ...item.q })
      : round ? "?" + new URLSearchParams(item.q) : caseQuery(item);
    await call("Page.navigate", { url: pathToFileURL(preview).href + query });
    if (round) {
      await round.verify(run, item, check);
      if (check && !existsSync(join(shelf, `${item.id}.png`))) throw new Error("missing specimen");
    } else {
      const state = await run(`new Promise((done)=>{const t=Date.now();const poll=()=>{const s=document.documentElement?.dataset.case;if(s||Date.now()-t>20000)done(s??"timeout");else setTimeout(poll,50)};poll()})`);
      if (state !== "ready") throw new Error(state);
    }
    await run("new Promise((done)=>setTimeout(done,500))");
    if (t5) await verifyT5(run, item);
    const clip = await run(`(()=>{const b=[...document.querySelectorAll(${JSON.stringify(frame.select)})].map((n)=>n.getBoundingClientRect()).filter((r)=>r.width);if(!b.length)return null;const x=Math.min(...b.map((r)=>r.left))-14,y=Math.min(...b.map((r)=>r.top))-14;return{x:Math.max(0,x+scrollX),y:Math.max(0,y+scrollY),width:Math.max(...b.map((r)=>r.right))+14-Math.max(0,x),height:Math.max(...b.map((r)=>r.bottom))+14-Math.max(0,y)}})()`);
    if (!clip) throw new Error("nothing rendered");
    if (item.id.startsWith("history-preparation-")) {
      const sample = item.id.slice("history-preparation-".length);
      const count = "5,210\u00a0/\u00a07,547";
      const chinese = `正在后台整理历史记录 · ${count}，可以继续使用`;
      const english = `Organizing history in the background · ${count}. You can keep using AgentDeck.`;
      const expected = {
        zh: chinese, "zh-30": chinese, independent: chinese, en: english, picker: english, "narrow-client-empty": chinese,
        "withheld-today": chinese,
        unknown: "正在后台整理历史记录，可以继续使用",
      }[sample] ?? null;
      const withheldToday = sample === "withheld-today";
      const preparingDate = withheldToday || ["zh-30", "en", "unknown", "independent", "narrow-client-empty"].includes(sample);
      const title = sample === "unknown" ? "7 天" : sample === "en" ? "30 Days" : "30 天";
      const issue = await run(`(async () => {
        const row = document.querySelector("[data-history-preparation]");
        if ((row?.textContent.trim() ?? null) !== ${JSON.stringify(expected)}) return "wrong history preparation copy";
        const hero = document.querySelector(".hero-counts");
        const preparing = hero?.textContent.includes(${JSON.stringify(item.q.lang === "en" ? "Preparing this date window" : "正在准备所选日期")});
        if (preparing !== ${preparingDate}) return "wrong history date status";
        const periodTitle = document.querySelector(".hero > div:first-child > span")?.textContent.trim();
        if (${preparingDate && !withheldToday} && periodTitle !== ${JSON.stringify(title)}) return "unpublished history title has a date range";
        if (${withheldToday} && (!periodTitle?.startsWith("今日 · ")
          || document.querySelector(".menubar-item strong")?.textContent !== "—"
          || document.querySelector(".hero-amount strong")?.textContent !== "—"
          || Array.from(document.querySelectorAll(".clients b")).some((item) => item.textContent !== "—"))) {
          return "withheld today lost its date or showed a measured amount";
        }
        if (${sample.startsWith("ready")} && !periodTitle?.includes(" – ")) return "published history title lost its date range";
        if (${preparingDate || sample === "failed"}) {
          const initial = document.querySelector(".tabs [aria-selected=true]");
          const quota = document.querySelector('[data-tab="quota"] .tab-warn');
          for (const id of ["usage", "breakdown", "attribution", "sessions"]) {
            const independent = ${sample === "independent"} && id === "sessions";
            const waiting = ${preparingDate} && !independent;
            const tab = document.querySelector('[data-tab="' + id + '"]');
            tab.click();
            await new Promise(requestAnimationFrame);
            if (!!tab.querySelector(".tab-warn") === waiting) return "wrong history warning mark for " + id;
            if (waiting) {
              const panel = document.querySelector(".scroll [data-history-panel-preparing]");
              if (panel?.textContent !== ${JSON.stringify(item.q.lang === "en" ? "Data for this date window will appear when ready" : "所选日期的数据准备好后会自动显示")}) return "wrong history wait panel for " + id;
              if (id === "sessions" && !document.querySelector(".scroll .asc-scope button")) return "missing session scope controls";
            } else if (!document.querySelector(independent ? ".scroll [data-aux-default-unavailable]" : ".scroll .domain-missing")) {
              return "missing failure card for " + id;
            }
          }
          if (document.querySelector('[data-tab="quota"] .tab-warn') !== quota) return "history changed the quota mark";
          initial.click();
          await new Promise(requestAnimationFrame);
        }
        if (${sample === "narrow-client-empty"}) {
          const initialPeriod = document.querySelector(".periods [aria-selected=true]");
          document.querySelector(".periods button").click();
          await new Promise(requestAnimationFrame);
          if (!document.querySelector('[data-tab="breakdown"] .tab-warn')
            || document.querySelector(".scroll [data-history-panel-preparing]")) return "today lost its unavailable status";
          initialPeriod.click();
          await new Promise(requestAnimationFrame);
        }
        if (!row) {
          if (${sample === "failed"} && !document.querySelector("[data-serving-retry]")) return "missing retry";
          return "";
        }
        const rect = row.getBoundingClientRect();
        const header = document.querySelector(".popover header").getBoundingClientRect();
        const range = document.createRange();
        range.selectNodeContents(row);
        if (rect.top < header.bottom || [...range.getClientRects()].some(
          text => text.left < rect.left - 1 || text.right > rect.right + 1 || text.bottom > rect.bottom + 1
        )) return "history copy overflows its row";
        const text = row.firstChild;
        const count = ${JSON.stringify(count)};
        const start = text.textContent.indexOf(count);
        if (start >= 0) {
          range.setStart(text, start);
          range.setEnd(text, start + count.length);
          if (range.getClientRects().length !== 1) return "history count wraps";
        }
        const track = document.querySelector(".scan-line-track i");
        if (!track || Math.abs(parseFloat(track.style.width) - ${sample === "unknown" ? 14 : 14 + 70 * 5210 / 7547}) > 0.001) return "wrong scan progress";
        return "";
      })()`);
      if (issue) throw new Error(issue);
    }
    const wantsHint = item.q.hint ?? item.act?.find(([kind]) => kind === "hover")?.[1];
    if (wantsHint && !(await run(`!!document.querySelector(".hint-bubble")`))) throw new Error(`hint ${wantsHint} not shown`);
    const scrollTarget = {
      "breakdown-scroll-end": '[data-bd-card="clients"]',
      "attribution-scroll-end": '[data-bd-card="coverage"]',
    }[item.id];
    if (scrollTarget && !(await run(`(()=>{const card=document.querySelector(${JSON.stringify(scrollTarget)}).getBoundingClientRect();const view=document.querySelector(".scroll").getBoundingClientRect();return card.bottom>view.top&&card.bottom<=view.bottom})()`))) {
      throw new Error(`card end ${scrollTarget} outside viewport`);
    }
    if (item.id === "attribution-hover-none" && !(await run(`document.querySelector(".hint-bubble").textContent.includes("—")`))) {
      throw new Error("hovered model has a price");
    }
    if (check && !t5) return;
    if (clip.y + clip.height > 1700) await size(Math.ceil(clip.y + clip.height));
    // 合成器偶尔交出没画完的一帧：连拍到两张相同才算数。
    let last = null;
    for (let tries = 0; tries < 20; tries += 1) {
      const { data } = await call("Page.captureScreenshot", { format: "png", clip: { ...clip, scale: 1 } });
      if (data === last) {
        const png = paletted(Buffer.from(data, "base64"));
        const filename = join(out, `${item.id}.png`);
        if (check && !png.equals(readFileSync(filename))) throw new Error("rendered PNG differs from the recorded specimen");
        if (!check) writeFileSync(filename, png);
        return;
      }
      last = data;
      await new Promise((done) => setTimeout(done, 200));
    }
    throw new Error("screenshot never settled");
  } finally {
    await send("Target.closeTarget", { targetId });
  }
}

const out = outputDir ? resolve(outputDir) : check ? shelf : mkdtempSync(join(tmpdir(), "menubar-output-"));
if (!check) {
  mkdirSync(out, { recursive: true });
  console.log(`Specimen output: ${out}`);
}
const queue = (t5 ? T5_MENUBAR_CASES : round?.cases ?? MENUBAR_CASES).filter((item) => !only || only.test(item.id));
const total = queue.length;
if (catalog && !total) problems.push("no matching catalog cases");
if (t5 && !total) problems.push("no matching T5 cases");
await Promise.all(
  Array.from({ length: round || t5 ? 1 : 4 }, async () => {
    for (let item = queue.shift(); item; item = queue.shift()) await shoot(item).catch((error) => problems.push(`${item.id}: ${error.message}`));
  }),
);
socket.close();
const closed = new Promise((done) => chrome.once("exit", done));
chrome.kill();
await closed;
rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
for (const problem of problems) console.log(`FAIL ${problem}`);
console.log(`${total} cases ${check ? "checked" : "rendered"}, ${problems.length} problems`);
process.exit(problems.length > 0 ? 1 : 0);
