// 自动更新（T6）标本：菜单栏右键菜单的更新项与设置「通用」页的「应用更新」组。
// Sparkle 的标准窗口不在原型里仿画。
//
//   npm --prefix prototype run --offline build:single
//   node prototype/tools/auto-update-specimens.mjs [--check]
//
// 读取被 Git 忽略的 prototype/preview.html，只用合成数据；Chrome 使用临时配置、
// 禁止任何域名解析。Chrome 在自己的进程组中启动；结束时只按本脚本持有的 PID
// 与进程组收尾（先 CDP Browser.close，再 SIGTERM、SIGKILL），每步都有时限，
// 从不按名称结束进程。退出码：0 成功，1 渲染或比对失败，2 仅浏览器收尾失败。
import assert from "node:assert/strict";
import { spawn, execFileSync } from "node:child_process";
import { mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const worktree = fileURLToPath(new URL("../../", import.meta.url));
const output = join(worktree, "prototype/specimens/auto-update");
const preview = pathToFileURL(join(worktree, "prototype/preview.html"));
const check = process.argv.includes("--check");
const profile = await mkdtemp("/private/tmp/agentdeck-au-render.");
const manifest = {};
const gitBlob = (file) => execFileSync("git", ["hash-object", file], { cwd: worktree, encoding: "utf8" }).trim();

const chrome = spawn(process.env.CHROME ?? "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", [
  "--headless=new", "--no-first-run", "--remote-debugging-port=0", `--user-data-dir=${profile}`,
  "--disable-background-networking", "--disable-component-update", "--disable-sync", "--no-proxy-server",
  "--host-resolver-rules=MAP * ~NOTFOUND", "--hide-scrollbars", "about:blank",
], { env: { ...process.env, HOME: profile, CFFIXED_USER_HOME: profile }, stdio: ["ignore", "ignore", "pipe"], detached: true });
const chromeGroup = chrome.pid;
const chromeExited = new Promise((resolve) => chrome.once("exit", resolve));
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const within = (promise, ms) => Promise.race([promise.then(() => true, () => true), sleep(ms).then(() => false)]);
let send = null;
let renderError = null;

let connection;
try {
  await render();
} catch (error) {
  renderError = error;
} finally {
  await finish();
}

async function render() {
  const address = await new Promise((resolve, reject) => {
    let log = "";
    const timeout = setTimeout(() => reject(new Error("Chrome did not start")), 10_000);
    chrome.once("error", reject);
    chrome.stderr.on("data", (chunk) => {
      log += chunk;
      const endpoint = log.match(/DevTools listening on (ws:\S+)/);
      if (endpoint) {
        clearTimeout(timeout);
        resolve(endpoint[1]);
      }
    });
  });
  connection = new WebSocket(address);
  await new Promise((resolve, reject) => {
    connection.addEventListener("open", resolve, { once: true });
    connection.addEventListener("error", reject, { once: true });
  });
  let serial = 0;
  const pending = new Map();
  connection.addEventListener("message", ({ data }) => {
    const response = JSON.parse(data);
    const waiter = pending.get(response.id);
    if (!waiter) return;
    pending.delete(response.id);
    clearTimeout(waiter.timeout);
    if (response.error) waiter.reject(new Error(response.error.message));
    else waiter.resolve(response.result);
  });
  send = (method, params = {}, sessionId) => new Promise((resolve, reject) => {
    const id = ++serial;
    const timeout = setTimeout(() => { pending.delete(id); reject(new Error(`Timed out: ${method}`)); }, 15_000);
    pending.set(id, { resolve, reject, timeout });
    connection.send(JSON.stringify({ id, method, params, sessionId }));
  });

  // kind 为 "menu" 时先在菜单栏图标上触发右键，再截取菜单；"settings" 截取设置窗口。
  async function shoot(name, query, kind) {
    const { targetId } = await send("Target.createTarget", { url: "about:blank" });
    const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
    const call = (method, params) => send(method, params, sessionId);
    const evaluate = async (expression) => {
      const { result, exceptionDetails } = await call("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true });
      if (exceptionDetails) throw new Error(exceptionDetails.exception?.description ?? JSON.stringify(exceptionDetails));
      return result.value;
    };
    try {
      await call("Emulation.setDeviceMetricsOverride", { width: 1240, height: 1400, deviceScaleFactor: 2, mobile: false });
      const url = new URL(preview);
      url.search = query;
      await call("Page.navigate", { url: url.href });
      const waitFor = (selector) => evaluate(`new Promise((resolve, reject) => {
        const until = Date.now() + 5000;
        (function ready() {
          if (document.querySelector(${JSON.stringify(selector)})) resolve();
          else if (Date.now() > until) reject(new Error("Missing " + ${JSON.stringify(selector)}));
          else requestAnimationFrame(ready);
        })();
      })`);
      const selector = kind === "menu" ? ".menubar-menu" : ".settings-window";
      if (kind === "menu") {
        await waitFor(".menubar-item");
        await evaluate(`document.querySelector(".menubar-item").dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true }))`);
      }
      await waitFor(selector);
      const box = await evaluate(`(async () => {
        const style = document.createElement("style");
        style.textContent = "*,*::before,*::after { animation:none!important;transition:none!important;caret-color:transparent!important }";
        document.head.append(style);
        await document.fonts.ready;
        await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
        const target = document.querySelector(${JSON.stringify(selector)});
        const scenario = new URLSearchParams(location.search).get("appUpdate");
        if (${kind === "menu"}) {
          const items = [...target.querySelectorAll(":scope > button")];
          const at = items.findIndex(item => item.hasAttribute("data-update-menu"));
          if (at < 1 || !items[at - 1].classList.contains("menu-settings")) throw Error("Update item must follow Settings");
          if (items[at + 1]?.hasAttribute("data-update-menu") !== false) throw Error("Update item must precede About");
          const expectedDisabled = scenario === "checking";
          if (items[at].disabled !== expectedDisabled) throw Error("Unexpected menu item disabled state for " + scenario);
          if (scenario === "available" && items[at].getAttribute("data-update-menu") !== "available") throw Error("Missing available marker");
        } else {
          const group = target.querySelector("[data-update-group]");
          if (!group || group.hidden) throw Error("App Updates group missing");
          const general = target.querySelector('[data-group="general"]');
          if (general.compareDocumentPosition(group) & Node.DOCUMENT_POSITION_PRECEDING) throw Error("App Updates must follow General");
          const [check, install] = group.querySelectorAll('[role="switch"]');
          if (check.getAttribute("aria-checked") === "false" && (!install.disabled || install.getAttribute("aria-checked") !== "false")) {
            throw Error("Install switch must show off and disabled while checks are off");
          }
          const checkButton = group.querySelector("[data-update-check]");
          if (checkButton.disabled !== (scenario === "checking")) {
            throw Error("Unexpected check button disabled state for " + scenario);
          }
          for (const item of group.querySelectorAll(".settings-label, .settings-control")) {
            if (item.scrollWidth > item.clientWidth + 1) throw Error("Clipped: " + item.textContent.slice(0, 60));
          }
        }
        const rect = target.getBoundingClientRect();
        return { x: Math.floor(rect.left + scrollX), y: Math.floor(rect.top + scrollY),
          width: Math.ceil(rect.width), height: Math.ceil(rect.height), scale: 1 };
      })()`);
      const response = await call("Page.captureScreenshot", { format: "png", captureBeyondViewport: true, clip: box });
      if (name === "settings-auto-en-light") {
        await evaluate(`(async () => {
          const group = document.querySelector("[data-update-group]");
          const [check, install] = group.querySelectorAll('[role="switch"]');
          if (check.getAttribute("aria-checked") !== "true" || install.getAttribute("aria-checked") !== "true") {
            throw Error("Expected both switches on initially");
          }
          check.click();
          await new Promise(resolve => requestAnimationFrame(resolve));
          if (check.getAttribute("aria-checked") !== "false" || !install.disabled || install.getAttribute("aria-checked") !== "false") {
            throw Error("Expected install switch to show off and disabled when checks turn off");
          }
          check.click();
          await new Promise(resolve => requestAnimationFrame(resolve));
          if (check.getAttribute("aria-checked") !== "true" || install.disabled || install.getAttribute("aria-checked") !== "true") {
            throw Error("Expected install switch to restore on when checks turn back on");
          }
        })()`);
      }
      const pixels = Buffer.from(response.data, "base64");
      const filename = `${name}.png`;
      const file = join(output, filename);
      if (!check) await writeFile(file, pixels);
      else assert.deepEqual(pixels, await readFile(file), `${filename} differs from the recorded rendering`);
      manifest[filename] = { query, git_blob: gitBlob(file) };
      console.log(`${filename} ${box.width}×${box.height}`);
    } finally {
      await send("Target.closeTarget", { targetId });
    }
  }

  await mkdir(output, { recursive: true });
  await shoot("menu-check-en-light", "appUpdate=on&lang=en&theme=light", "menu");
  await shoot("menu-check-zh-dark", "appUpdate=on&lang=zh&theme=dark", "menu");
  await shoot("menu-available-en-dark", "appUpdate=available&lang=en&theme=dark", "menu");
  await shoot("menu-available-zh-light", "appUpdate=available&lang=zh&theme=light", "menu");
  await shoot("menu-checking-en-light", "appUpdate=checking&lang=en&theme=light", "menu");
  await shoot("menu-checking-zh-dark", "appUpdate=checking&lang=zh&theme=dark", "menu");
  await shoot("settings-on-en-light", "settings=1&appUpdate=on&serving=disk&lang=en&theme=light", "settings");
  await shoot("settings-on-zh-dark", "settings=1&appUpdate=on&serving=disk&lang=zh&theme=dark", "settings");
  await shoot("settings-off-en-dark", "settings=1&appUpdate=off&serving=disk&lang=en&theme=dark", "settings");
  await shoot("settings-off-zh-light", "settings=1&appUpdate=off&serving=disk&lang=zh&theme=light", "settings");
  await shoot("settings-auto-en-light", "settings=1&appUpdate=auto&serving=disk&lang=en&theme=light", "settings");
  await shoot("settings-checking-en-light", "settings=1&appUpdate=checking&serving=disk&lang=en&theme=light", "settings");
  await shoot("settings-checking-zh-dark", "settings=1&appUpdate=checking&serving=disk&lang=zh&theme=dark", "settings");
  const sources = ["src/App.jsx", "src/Settings.jsx", "src/appUpdate.js", "src/appUpdate.test.js", "src/styles.css", "tools/auto-update-specimens.mjs"];
  const source_blobs = Object.fromEntries(sources.map((source) => [source, gitBlob(join(worktree, "prototype", source))]));
  const evidence = JSON.stringify({ schema_version: 1, source_blobs, specimens: manifest }, null, 2) + "\n";
  if (check) assert.equal(await readFile(join(output, "manifest.json"), "utf8"), evidence);
  else await writeFile(join(output, "manifest.json"), evidence);
}

// 进程组里仍有成员时 kill(-pgid, 0) 成功；组已空时抛 ESRCH。
function groupAlive() {
  if (!chromeGroup) return false;
  try {
    process.kill(-chromeGroup, 0);
    return true;
  } catch (error) {
    return error.code === "EPERM";
  }
}

function signalGroup(signal) {
  try { process.kill(-chromeGroup, signal); } catch { /* 组已空 */ }
}

async function groupGone(ms) {
  const until = Date.now() + ms;
  while (groupAlive()) {
    if (Date.now() > until) return false;
    await sleep(100);
  }
  return true;
}

async function finish() {
  let cleanupError = null;
  try {
    if (send && connection?.readyState === WebSocket.OPEN) await within(send("Browser.close"), 3_000);
    connection?.close();
    if (!(await within(chromeExited, 5_000)) || !(await groupGone(1_000))) {
      signalGroup("SIGTERM");
      if (!(await groupGone(3_000))) {
        signalGroup("SIGKILL");
        if (!(await groupGone(2_000))) cleanupError = new Error(`Chrome process group ${chromeGroup} did not exit`);
      }
    }
  } catch (error) {
    cleanupError = error;
  }
  chrome.stderr?.destroy();
  await rm(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 }).catch((error) => { cleanupError ??= error; });
  if (renderError) {
    console.error(renderError.stack ?? String(renderError));
    if (cleanupError) console.error(`browser cleanup also failed: ${cleanupError.message}`);
    process.exit(1);
  }
  if (cleanupError) {
    console.error(`renderings passed; browser cleanup failed: ${cleanupError.message}`);
    process.exit(2);
  }
  process.exit(0);
}
