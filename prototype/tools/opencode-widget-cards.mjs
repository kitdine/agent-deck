// 小组件用量卡的状态标本（opencode-support 任务 9）：逐卡出图并量余量。
//   node tools/opencode-widget-cards.mjs --check          只检查，不写文件；另核对登记图的哈希
//   node tools/opencode-widget-cards.mjs --out <dir>      每张卡一个 PNG，另写 fit.json（登记图用 --images-only 省去）
//   --card <id>                                           只画一张，用来复核
// 先 npm run build:single。用系统 Chrome（CHROME 可改路径）。
// 每张图都在只有这一张卡的页面里画：整页里各卡的位置带小数，描边会差几个像素。
// 各画两次；字节不同时重画，最多四次，取有两次一致的那份。
// 量到的是 Chrome 对网页原型的排版，不是 macOS 原生渲染，也不是真实小组件画布。
import { spawn } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { WIDGET_CASES } from "../src/opencodeWidgetCases.js";
import { catalogs } from "../src/i18n.js";
import { drawsTrend, reconciliationSpoken } from "../src/widgetUsageCopy.js";
import { registryProblems } from "./opencode-registry.mjs";

const args = process.argv.slice(2);
const option = (name) => (args.includes(name) ? args[args.indexOf(name) + 1] : null);
const out = option("--out") && resolve(option("--out"));
if (!out && !args.includes("--check")) throw new Error("pass --check or --out <dir>");
const preview = new URL("../preview.html", import.meta.url).href;
const single = option("--card");
const LOOKS = [["zh", "light"], ["en", "dark"]];
const MIN_SPARE = 3;

const profile = mkdtempSync(join(tmpdir(), "oc-widget-cards-"));
const chrome = spawn(process.env.CHROME ?? "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  ["--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "--no-first-run", "--disable-background-networking", "--disable-background-timer-throttling", "--disable-renderer-backgrounding", "--disable-backgrounding-occluded-windows", "--hide-scrollbars", "--force-color-profile=srgb", "about:blank"],
  { stdio: ["ignore", "ignore", "pipe"] });
const stop = async () => {
  if (chrome.exitCode === null) {
    const closed = new Promise((done) => chrome.once("exit", done));
    chrome.kill();
    await closed;
  }
  rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
};
const limit = (promise, ms, label) => {
  let timer;
  return Promise.race([promise, new Promise((_, fail) => { timer = setTimeout(() => fail(new Error(`${label} timed out`)), ms); })]).finally(() => clearTimeout(timer));
};

// 画面上没有、只进辅助功能的内容。小、中号的量级和构成在读数或原因后面读出对账计数，可信度和节律不读，卡片名称里也没有；
// 合成一行的服务商读出名称和金额。
function spokenProblem(id, lang, { name, notes, more }) {
  const { kind, size, state } = WIDGET_CASES.find((item) => item.id === id);
  if (size !== "small" && size !== "medium") return more.text && !/\$\d/.test(more.spoken) ? `"${more.text}" does not speak its amounts` : null;
  const counts = reconciliationSpoken(state.reconciliation, lang);
  const expected = counts && (kind === "magnitude" || kind === "composition") ? [counts] : [];
  if (notes.map((note) => note.text).join() !== expected.join()) return expected.length ? "reconciliation is not spoken once" : "reconciliation does not belong here";
  if (counts && name.includes(counts)) return "reconciliation is in the card's name";
  return notes.every((note) => note.after) ? null : "reconciliation follows no reading";
}

// 量级画不画走势只看画出来的那几天。不画时中号的价格限定语写在三列下面；时段没有 Token 时大号底部不写日期和缓存命中。
const TREND_DAYS = { small: 7, medium: 20, large: 90 };
function trendProblem(id, lang, { chart }, text) {
  const { kind, size, specimen, unavailable } = WIDGET_CASES.find((item) => item.id === id);
  if (kind !== "magnitude" || unavailable) return null;
  const month = specimen().views["30d"];
  const expected = drawsTrend(month.daily.slice(-TREND_DAYS[size]));
  if ((chart != null) !== expected) return expected ? "the trend is missing" : "an empty trend is drawn";
  const { usage, widgets } = catalogs[lang];
  const qualified = !month.missing && !month.pricingComplete && month.totals.cost > 0;
  if (size === "medium" && !expected && text.includes(widgets.usageState.costIncomplete) !== qualified) return "the price qualifier is wrong";
  if (size !== "large" || month.totals.tokens > 0) return null;
  return [usage.peak, usage.cacheHit].every((label) => new RegExp(`${label} (—|\\$0\\.00)( |$)`).test(text)) && text.includes(`${usage.cacheHit} —`) ? null : "an empty period has a peak day or a cache share";
}

const problems = [];
const fits = {};
try {
  const endpoint = await limit(new Promise((done) => {
    let text = "";
    chrome.stderr.on("data", (chunk) => { text += chunk; const match = text.match(/ws:\/\/\S+/); if (match) done(match[0]); });
  }), 15_000, "Chrome start");
  const socket = new WebSocket(endpoint);
  await limit(new Promise((done) => socket.addEventListener("open", done, { once: true })), 5_000, "socket");
  let serial = 0;
  const waiting = new Map();
  socket.addEventListener("message", ({ data }) => {
    const message = JSON.parse(data);
    const entry = waiting.get(message.id);
    if (!entry) return;
    waiting.delete(message.id);
    message.error ? entry.fail(new Error(message.error.message)) : entry.done(message.result);
  });
  const send = (method, params = {}, sessionId) => limit(new Promise((done, fail) => {
    waiting.set(++serial, { done, fail });
    socket.send(JSON.stringify({ id: serial, method, params, sessionId }));
  }), 45_000, method);

  async function render(lang, theme, card) {
    const { targetId } = await send("Target.createTarget", { url: "about:blank", newWindow: true });
    const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
    const call = (method, params) => send(method, params, sessionId);
    const evaluate = async (expression) => {
      const { result, exceptionDetails } = await call("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
      if (exceptionDetails) throw new Error(exceptionDetails.exception?.description ?? exceptionDetails.text);
      return result.value;
    };
    try {
      await call("Page.enable");
      await call("Page.addScriptToEvaluateOnNewDocument", { source: 'window.__errors=[];addEventListener("error",(event)=>window.__errors.push(String(event.message)))' });
      await call("Emulation.setDeviceMetricsOverride", { width: 1560, height: 6000, deviceScaleFactor: 2, mobile: false });
      const query = new URLSearchParams({ surface: "widget-cards", oc: "current", lang, theme, ...(card && { card }) });
      await call("Page.navigate", { url: `${preview}?${query}` });
      // 用定时器轮询：后台窗口里 requestAnimationFrame 不触发。
      const ready = await evaluate(`new Promise((done)=>{const t=Date.now();const poll=()=>{const all=[...document.querySelectorAll("[data-oc-card]")];if(all.length&&all.every((n)=>n.dataset.ocFit))done(true);else if(Date.now()-t>40000)done(false);else setTimeout(poll,50)};poll()})`);
      if (!ready) throw new Error(`cards did not render (${lang}, ${card ?? "all"}): ${await evaluate("window.__errors.slice(0,2).join()+' '+document.querySelectorAll('[data-oc-card]').length+' cards, '+document.querySelectorAll('[data-oc-fit]').length+' measured'")}`);
      await evaluate("document.fonts.ready.then(()=>new Promise((done)=>setTimeout(done,200)))");
      const cards = await evaluate(`[...document.querySelectorAll("[data-oc-card]")].map((n)=>{const r=n.getBoundingClientRect();const s=n.querySelector(".widget");return{id:n.dataset.ocCard,fit:JSON.parse(n.dataset.ocFit),text:s.innerText.replace(/\\s+/g," ").trim(),label:[...s.querySelectorAll("footer[aria-label]")].map((f)=>f.getAttribute("aria-label")).join(),name:s.getAttribute("aria-label")??"",notes:[...s.querySelectorAll("[data-rd-spoken-counts]")].map((n)=>({text:n.textContent,after:n.parentElement.textContent.split(n.textContent)[0].trim()})),more:(({innerText:text,ariaLabel:spoken})=>({text,spoken:spoken??""}))(s.querySelector("[data-rd-more-providers]")??{innerText:""}),overflow:s.scrollHeight>s.clientHeight+1||s.scrollWidth>s.clientWidth+1,clip:{x:r.x,y:r.y+scrollY,width:r.width,height:r.height,scale:1}}})`);
      const shots = new Map();
      for (const item of out && card ? cards : []) {
        const { data } = await call("Page.captureScreenshot", { format: "png", clip: item.clip, captureBeyondViewport: true });
        shots.set(item.id, data);
      }
      return { cards, shots };
    } finally {
      await send("Target.closeTarget", { targetId }).catch(() => {});
    }
  }

  if (out) mkdirSync(out, { recursive: true });
  await Promise.all(LOOKS.map(async ([lang, theme]) => {
    const { cards } = await render(lang, theme, single);
    for (const { id, fit, text, label, overflow, ...voice } of cards) {
      const where = `${id} ${lang}`;
      for (const problem of [spokenProblem(id, lang, voice), trendProblem(id, lang, fit, text)]) if (problem) problems.push(`${where}: ${problem}`);
      const shoot = async () => (await render(lang, theme, id)).shots.get(id);
      const seen = out ? await Promise.all([shoot(), shoot()]) : [];
      let image = seen[0] === seen[1] ? seen[0] : null;
      for (let tries = 0; out && image === null && tries < 4; tries += 1) {
        const next = await shoot();
        if (seen.includes(next)) image = next;
        seen.push(next);
      }
      if (out && image === null) problems.push(`${where}: no two renders agree`);
      else if (seen.length > 2) console.log(`re-rendered ${where}`);
      fits[`${id}|${lang}`] = { ...fit, text, label };
      if (overflow) problems.push(`${where}: content leaves the card`);
      if (fit.spare < MIN_SPARE) problems.push(`${where}: spare height ${fit.spare}`);
      for (const line of fit.tightest) if (line.slack < 0) problems.push(`${where}: "${line.text}" needs ${line.width} of ${line.limit}`);
      if (image) writeFileSync(join(out, `${id}-${lang}-${theme}.png`), Buffer.from(image, "base64"));
    }
  }));
  socket.close();
} finally {
  await stop();
}
if (out && !single && !args.includes("--images-only")) writeFileSync(join(out, "fit.json"), `${JSON.stringify(fits, null, 1)}\n`);
if (!out) problems.push(...registryProblems().problems);
for (const problem of problems) console.log(`FAIL ${problem}`);
console.log(`${Object.keys(fits).length} cards ${out ? "rendered" : "checked"}, ${problems.length} problems`);
process.exit(problems.length ? 1 : 0);
