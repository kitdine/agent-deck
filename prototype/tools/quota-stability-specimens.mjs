// Exercise only T7's synthetic states against the shared offline prototype.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { once } from "node:events";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath, pathToFileURL } from "node:url";
import { agyCopy } from "../src/antigravity.js";

const mode = process.argv[2];
assert(["--generate", "--check"].includes(mode), "Choose --generate or --check");
const check = mode === "--check";
const selected = process.argv[3];
assert(process.argv.length <= 4, "Pass at most one specimen name");
const preview = new URL("../preview.html", import.meta.url);
const frozen = fileURLToPath(new URL("../../docs/topics/quota-stability/ux/prototype/", import.meta.url));
// Generation is staged outside the registered artifacts. Publish reviewed files explicitly.
const output = check ? frozen : process.env.T7_OUTPUT;
assert(output && (check || resolve(output) !== resolve(frozen)), "Set T7_OUTPUT to a staging directory");
const cases = [];
for (const scenario of ["unavailable", "menubar"]) {
  for (const lang of ["zh", "en"]) for (const theme of ["light", "dark"]) {
    cases.push({ scenario, lang, theme, name: `menubar-${scenario === "menubar" ? "mixed" : scenario}-${lang}-${theme}-420`,
      width: 420, statuses: scenario === "menubar" ? ["retained", "retained", "expired", "history"] : [],
      // The sign-in areas make the Chinese cards 12 px taller than the panel.
      scroll: scenario === "menubar" && lang === "zh" ? 16 : 0 });
  }
}
// Cards without a window.
for (const card of ["withdrawn", "no-reading", "client-unavailable", "non-subscription", "never-probed", "never-probed-antigravity"]) {
  for (const [lang, theme] of [["zh", "light"], ["en", "dark"]]) {
    cases.push({ scenario: `card-${card}`, lang, theme, name: `menubar-card-${card}-${lang}-${theme}-420`,
      width: 420, statuses: [], manualHint: agyCopy[lang].policy });
  }
}
for (const [size, lang, theme, width, height, statuses] of [
  ["small", "en", "dark", 148, 148, []],
  ["medium", "zh", "light", 286, 148, ["expired", "missing"]],
  ["large", "en", "light", 286, 330, ["expired", "missing", "retained"]],
  ["xl", "zh", "dark", 584, 330, ["expired", "missing", "retained", "history"]],
]) {
  cases.push({ scenario: "widget", size, lang, theme, name: `widget-${size}-${lang}-${theme}`, width, height, statuses });
}
cases.push({ scenario: "withdrawn", size: "small", lang: "zh", theme: "dark", name: "widget-small-withdrawn-zh-dark",
  width: 148, height: 148, statuses: [] });
cases.push({ scenario: "history", size: "small", lang: "zh", theme: "light", name: "widget-small-history-zh-light",
  width: 148, height: 148, statuses: ["history"] });
cases.push({ scenario: "offline", size: "large", lang: "zh", theme: "light", name: "widget-large-offline-zh-light",
  width: 286, height: 330, statuses: [] });
cases.push({ scenario: "offline-reset", size: "large", lang: "en", theme: "dark", name: "widget-large-offline-reset-en-dark",
  width: 286, height: 330, statuses: ["history"] });
cases.push({ scenario: "offline-reset", size: "small", lang: "zh", theme: "dark", name: "widget-small-offline-reset-zh-dark",
  width: 148, height: 148, statuses: ["history"] });
const selectedCases = selected ? cases.filter((item) => item.name === selected) : cases;
assert(selectedCases.length > 0, "Unknown T7 specimen name");

const profile = mkdtempSync(join(tmpdir(), "quota-stability-chrome."));
const chrome = spawn(process.env.CHROME ?? "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", [
  "--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "--no-first-run",
  "--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding", "--disable-background-timer-throttling",
  "--disable-background-networking", "--disable-sync", "--hide-scrollbars", "--disable-gpu",
  "--disable-lcd-text", "--force-color-profile=srgb", "about:blank",
], { stdio: ["ignore", "ignore", "pipe"] });
const exited = once(chrome, "exit");
let socket;
const pending = new Map();
let sequence = 0;
const sha256 = (bytes) => createHash("sha256").update(bytes).digest("hex");
const assets = {};

async function bounded(work, label, ms = 8000) {
  const timer = new AbortController();
  try {
    return await Promise.race([work, delay(ms, null, { signal: timer.signal }).then(() => { throw new Error(`${label} timed out`); })]);
  } finally {
    timer.abort();
  }
}

async function send(method, params = {}, sessionId) {
  const id = ++sequence;
  try {
    return await bounded(new Promise((resolve, reject) => {
      pending.set(id, (message) => message.error ? reject(new Error(message.error.message)) : resolve(message.result));
      socket.send(JSON.stringify({ id, method, params, sessionId }));
    }), method);
  } finally {
    pending.delete(id);
  }
}

function inspect(item) {
  const root = document.querySelector(item.size ? ".rd-card" : ".popover");
  const bounds = root.getBoundingClientRect();
  const errors = [];
  const status = [...root.querySelectorAll("[data-window-status]")];
  if (JSON.stringify(status.map((node) => node.dataset.windowStatus).sort()) !== JSON.stringify([...item.statuses].sort()))
    errors.push(`unexpected status markers: ${status.map((node) => node.dataset.windowStatus).join(", ")}`);
  if (bounds.width !== item.width || item.height && bounds.height !== item.height)
    errors.push(`unexpected dimensions: ${bounds.width}×${bounds.height}`);
  const health = root.querySelector(".health-entry")?.getBoundingClientRect();
  if (!item.size && (root.querySelector("[data-provider-summary]") || !root.querySelector("[data-provider-switch-entry]") ||
      !health || bounds.right - health.right > 2 || health.height < 38 || !root.querySelector(".refresh")))
    errors.push("420 pt chrome lacks a required control or has a retired summary");
  if (item.scenario === "unavailable" && (
    root.querySelectorAll("[data-quota-unavailable]").length !== 1 || root.querySelector(".quota-client")))
    errors.push("whole-section failure rendered as a client card");
  const marks = [...root.querySelectorAll(".tab-warn")].map((node) => node.closest("[data-tab]").dataset.tab).join();
  if (!item.size && marks !== (item.scenario === "unavailable" ? "quota" : ""))
    errors.push(`wrong tab marks: ${marks}`);
  if (item.scenario === "unavailable") {
    const line = root.querySelector("[data-quota-unavailable] > .empty-note");
    const note = line ? getComputedStyle(line) : {};
    if (note.fontSize !== "12px" || note.textAlign !== "center") errors.push("unavailable note lost the panel note style");
  }
  const cards = item.size ? [] : [...root.querySelectorAll(".quota-client")];
  if (cards.length && cards.map((node) => node.dataset.client).join() !==
      (item.scenario === "card-never-probed-antigravity" ? "codex,antigravity" : "codex,claude,antigravity"))
    errors.push("wrong card order");
  for (const card of cards) {
    const style = getComputedStyle(card);
    if (parseFloat(style.paddingTop) + parseFloat(style.borderTopWidth) !== 12 ||
        parseFloat(style.paddingBottom) + parseFloat(style.borderBottomWidth) !== 12)
      errors.push(`card padding differs from 12 pt: ${card.dataset.client}`);
  }
  if (item.scenario === "menubar") {
    const signedIn = cards.filter((node) => node.querySelector(".quota-identity-email")).map((node) => node.dataset.client).join();
    const notes = [...cards[1].querySelectorAll(":scope > p")].map((node) => node.textContent).join();
    if (notes !== (item.lang === "zh" ? "更新失败" : "Update failed")) errors.push(`the failure says more than it should: ${notes}`);
    if (signedIn !== "codex,claude") errors.push(`wrong sign-in areas: ${signedIn}`);
    const previous = root.querySelector(".quota-previous").getBoundingClientRect();
    const line = root.querySelector(".quota-previous").closest(".quota-window-line").getBoundingClientRect();
    if (Math.abs(previous.right - line.right) > 0.5) errors.push("last period is not flush right");
    const expected = [["five_hour", null], ["seven_day", "retained"], ["seven_day_model:long", "retained"]];
    for (const [key, mark] of expected) {
      const row = root.querySelector(`[data-quota-window="${key}"]`);
      if (!row || (row.querySelector("[data-window-status]")?.dataset.windowStatus ?? null) !== mark)
        errors.push(`incorrect status on ${key}`);
    }
    const model = root.querySelector('[data-quota-window="seven_day_model:long"] .quota-window-label');
    if (!model?.title || model.title.length < (item.lang === "en" ? 55 : 28))
      errors.push("long model name lost its full title");
  }
  if (item.scenario.startsWith("card-")) {
    const words = item.lang === "zh"
      ? { no_reading: "尚无读数", unavailable: "额度暂不可用", context_changed: "账号已切换", signed_out: "已退出", non_subscription: "非订阅", identity_key_reset: "等待重新确认" }
      : { no_reading: "No reading yet", unavailable: "Quota temporarily unavailable", context_changed: "Account changed", signed_out: "Signed out", non_subscription: "No subscription", identity_key_reset: "Awaiting verification" };
    const states = { "card-withdrawn": [null, "context_changed", "identity_key_reset"], "card-no-reading": [null, "no_reading", "no_reading"],
      "card-client-unavailable": [null, "unavailable", null], "card-non-subscription": [null, "non_subscription", null],
      "card-never-probed": [null, "no_reading", null], "card-never-probed-antigravity": [null, "no_reading"] }[item.scenario];
    cards.forEach((card, index) => {
      const word = card.querySelector("[data-quota-empty]");
      if ((word?.dataset.quotaEmpty ?? null) !== states[index]) return errors.push(`wrong state on ${card.dataset.client}`);
      if (!word) return;
      if (word.textContent !== words[states[index]]) errors.push(`wrong word: ${word.textContent}`);
      if (card.querySelector(".data-row, .bar-track, .quota-plan, .quota-credits-summary")) errors.push("a card without readings shows old figures");
      if (!word.closest(".card-head") || card.querySelector(".card-head small, .quota-missing")) errors.push("the state is not in the title line");
      // Only a failed update adds a line under the title; no state explains itself.
      const notes = [...card.querySelectorAll(":scope > p")].map((node) => node.textContent).join();
      const failed = item.scenario === "card-no-reading" && card.dataset.client === "antigravity";
      if (notes !== (failed ? item.lang === "zh" ? "更新失败" : "Update failed" : "")) errors.push(`unexpected line under the title: ${notes}`);
      if (card.querySelector(".quota-identity-org, .quota-identity-plan")) errors.push("a card without readings shows more than the account");
      const hint = card.querySelector(":scope > [data-quota-manual-hint]");
      if (!!hint !== (item.scenario === "card-never-probed-antigravity")) errors.push("wrong manual refresh hint");
      if (hint && hint.textContent !== item.manualHint) errors.push("the hint is not the native sentence");
      if (hint && hint.getBoundingClientRect().bottom > health.top) errors.push("the manual refresh hint is cut off");
      // The specimens show some of the words. Every one must fit the same place.
      const shown = word.textContent;
      const label = card.querySelector(".card-head strong");
      for (const candidate of Object.values(words)) {
        word.textContent = candidate;
        const box = word.getBoundingClientRect();
        const range = document.createRange();
        range.selectNodeContents(label);
        if (box.left < range.getBoundingClientRect().right + 8 || box.right > card.getBoundingClientRect().right - 12 ||
            box.height > 20 || word.scrollWidth > word.clientWidth + 1) errors.push(`no room for "${candidate}"`);
      }
      word.textContent = shown;
    });
  }
  const windows = [...root.querySelectorAll("[data-window-key]")].map((node) => node.dataset.windowKey);
  const expected = { small: ["gemini-weekly"], medium: ["gemini-5h", "gemini-weekly", "3p-5h", "3p-weekly"] };
  if (item.scenario === "widget" && expected[item.size] && windows.sort().join() !== expected[item.size].sort().join())
    errors.push(`wrong ${item.size} window selection`);
  const expectedClients = { large: "antigravity,claude", xl: "antigravity,claude,codex" };
  if (item.scenario === "widget" && expectedClients[item.size] && [...root.querySelectorAll("[data-client]")].map((node) => node.dataset.client).join() !== expectedClients[item.size])
    errors.push(`wrong ${item.size} client slots`);
  if (item.size === "xl") {
    const agy = root.querySelector('[data-client="antigravity"]');
    for (const [key, expectedSpan, expectedState] of [
      ["gemini-5h", "5 小时", null],
      ["gemini-weekly", "7 天", null],
      ["3p-5h", "5 小时", "expired"],
      ["3p-weekly", "7 天", "missing"],
    ]) {
      const row = agy?.querySelector(`[data-window-key="${key}"]`);
      const span = row?.querySelector("[data-quota-span]");
      const mark = row?.querySelector("[data-window-status]");
      if (!span || span.textContent !== expectedSpan || (mark?.dataset.windowStatus ?? null) !== expectedState) {
        errors.push(`XL ${key}: missing visible span or incorrect state`);
        continue;
      }
      const range = document.createRange();
      range.selectNodeContents(span);
      const text = range.getBoundingClientRect();
      const slot = row.getBoundingClientRect();
      const markBox = mark?.getBoundingClientRect();
      if (text.width <= 0 || text.left < slot.left || text.right > slot.right || text.bottom > slot.bottom ||
          text.right > (markBox?.left ?? slot.right)) {
        errors.push(`XL ${key}: clipped window span`);
      }
    }
  }
  if (item.scenario === "withdrawn" && (windows.length || root.querySelector("[data-quota-status]")?.dataset.quotaStatus !== "identity_key_reset"))
    errors.push("withdrawn entry exposed old windows or lost reason");
  const zh = item.lang === "zh";
  const expectedAge = (n) => zh ? `${n} 分钟前` : `${n} min ago`;
  function exact(node, expected) {
    if (node?.textContent.trim() !== expected)
      errors.push(`expected "${expected}", got "${node?.textContent.trim()}"`);
  }
  if (item.scenario.startsWith("offline")) {
    const login = root.querySelector("[data-rd-login] span");
    exact(login, item.size === "small" ? "a•••@example.com" : zh ? "当前登录 a•••@example.com" : "Signed in a•••@example.com");
    exact(root.querySelector(".rd-q-plan"), "Plus");
    if (root.querySelector("[data-marker]")) errors.push("absence changed attribution");
    if (item.scenario === "offline") exact(root.querySelector(".rd-percent"), "57%");
    if (item.scenario === "offline-reset" && item.size === "large") {
      const current = root.querySelector('[data-window-key="codex_secondary"]');
      exact(current?.querySelector(".rd-percent"), "57%");
      if (!current?.querySelector(".rd-track") || !current.querySelector(".rd-q-reset"))
        errors.push("current window lost progress or reset");
    }
    if (item.size === "small" && windows.join() !== "codex") errors.push("wrong last period");
  }
  if (item.size && item.scenario !== "withdrawn") {
    const minutes = item.scenario === "offline-reset" && item.size === "large" ? 22 :
      item.scenario.startsWith("offline") ? 18 : item.scenario === "history" ? 12 : item.size === "small" ? 6 : 42;
    const prefix = (item.size === "xl" || item.size === "large" && item.scenario === "widget") ? zh ? "最早 " : "Oldest " : "";
    exact(root.querySelector("footer > span"), prefix + expectedAge(minutes));
    if (item.scenario === "widget" || item.scenario === "history")
      exact(root.querySelector('[data-marker="attribution"]'), zh ? "账号未确认" : "Unconfirmed");
    if (item.scenario === "widget" && ["large", "xl"].includes(item.size))
      exact(root.querySelector('[data-marker="partial"]'), zh ? "更新失败" : "Update failed");
    for (const row of root.querySelectorAll(".qs-row")) {
      const key = row.dataset.windowKey;
      const age = { "gemini-5h": 1, "gemini-weekly": 6, "3p-5h": 42, "3p-weekly": 1,
        five_hour: 1, seven_day: 5, codex: item.scenario === "offline-reset" ? 18 : 12, codex_secondary: 22 }[key];
      const weekly = key.includes("weekly") || key === "seven_day" || key === "codex_secondary";
      exact(row.querySelector("[data-quota-span]"), weekly ? zh ? "7 天" : "7-day" : zh ? "5 小时" : "5-hour");
      if (item.size !== "medium") exact(row.querySelector("[data-read-age]"), expectedAge(age));
      if (row.dataset.period === "current") {
        exact(row.querySelector(".rd-q-reset"), weekly ? "↻ 2d" : "↻ 1h");
        if (!row.querySelector(".rd-track")) errors.push("current track missing: " + key);
      }
      if (row.querySelector('[data-window-status="expired"]')) {
        const fill = row.querySelector(".rd-track-clip > i");
        const muted = getComputedStyle(row).getPropertyValue("--rd-track-edge").trim();
        if (!fill || !/^#[a-f0-9]{6}$/i.test(muted) ||
            getComputedStyle(fill).backgroundColor !== `rgb(${muted.slice(1).match(/../g).map((v) => parseInt(v, 16)).join(", ")})`)
          errors.push("expired track not muted");
      }
    }
  }
  if (item.scenario === "menubar") {
    for (const [key, n, text] of [["five_hour", 1, ""], ["seven_day", 5, zh ? "上次读数" : "Last reading"],
      ["seven_day_model:long", 8, zh ? "上次读数" : "Last reading"], ["3p-5h", 42, zh ? "读数已过期" : "Reading expired"],
      ["codex", 12, zh ? "本期待更新" : "Pending"]]) {
      exact(root.querySelector(`[data-quota-window="${key}"] .quota-window-meta`), [text, expectedAge(n)].filter(Boolean).join(" · "));
    }
    exact(root.querySelector('[data-client="claude"] .quota-failure'), zh ? "更新失败" : "Update failed");
    exact(root.querySelector('[data-marker="attribution"]'), zh ? "账号未确认" : "Account unconfirmed");
  }
  if (item.scenario === "history" && (windows.join() !== "gemini-5h" || !root.textContent.includes("82%")))
    errors.push("expected latest previous period only");
  for (const marker of status) {
    const row = marker.closest("[data-window-key], [data-quota-window]");
    if (item.size) exact(marker, {
      expired: zh ? "已过期" : "Expired", history: zh ? "本期待更新" : "Pending",
      retained: zh ? "上次" : "Last", missing: zh ? "无百分比" : "No %",
    }[marker.dataset.windowStatus]);
    if (marker.dataset.windowStatus === "history") {
      exact(row.querySelector(".quota-previous"), zh ? "上期 82%" : "Last period 82%");
      if (row.querySelector(".rd-q-reset")) errors.push("previous period shows countdown");
    }
    if (marker.dataset.windowStatus === "expired" && !row.textContent.includes("43%"))
      errors.push("missing expired reading");
    if (marker.dataset.windowStatus === "history" && (!row.textContent.includes("82%") ||
        row.querySelector(".rd-track, .bar-track") || !row.textContent.includes(item.lang === "en" ? "Last period" : "上期")))
      errors.push("invalid previous period");
  }
  if (["widget", "menubar", "history"].includes(item.scenario) &&
      (!root.querySelector('[data-marker="attribution"]') ||
      (root.querySelector('[data-client="antigravity"]') ?? root).textContent.includes("@")))
    errors.push("unconfirmed attribution missing or named");
  if (cards.length) {
    const body = root.querySelector(".panel").getBoundingClientRect();
    const top = root.querySelector(".scroll").getBoundingClientRect().top;
    if (cards[0].querySelector(".card-head strong").getBoundingClientRect().top < top) errors.push("first card title scrolled away");
    for (const node of root.querySelectorAll(".quota-window-values, .quota-window-meta, .quota-failure, .quota-missing, .quota-identity-row, [data-quota-empty]")) {
      const rect = node.getBoundingClientRect();
      if (rect.left < body.left || rect.right > body.right || rect.bottom > Math.min(body.bottom, health.top) + 1 ||
          node.scrollWidth > node.clientWidth + 1) errors.push("clipped menu item: " + node.textContent);
    }
  }
  if (root.querySelector('[data-conflict="true"]')) errors.push("quota layout reports a fit conflict");
  if (item.size) {
    const box = root.querySelector(".widget-body").getBoundingClientRect();
    const scored = [...root.querySelectorAll("[data-window-status], [data-window-key], [data-quota-status], [data-quota-span], [data-read-age], .quota-previous, [data-rd-login] span, .rd-q-plan")];
    for (const node of scored) {
      const r = node.getBoundingClientRect();
      if (r.left < box.left - 1 || r.right > box.right + 1 || r.top < box.top - 1 || r.bottom > box.bottom + 1 ||
          node.scrollWidth > node.clientWidth + 1)
        errors.push(`clipped item: ${node.dataset.windowKey ?? node.textContent.trim()}`);
    }
  }
  return { errors, x: Math.floor(bounds.left), y: Math.floor(bounds.top),
    width: Math.ceil(bounds.width), height: Math.ceil(bounds.height) };
}

async function pixelDifference(a, b) {
  async function pixels(source) {
    const image = new Image();
    image.src = "data:image/png;base64," + source;
    await image.decode();
    const canvas = document.createElement("canvas");
    canvas.width = image.width;
    canvas.height = image.height;
    const context = canvas.getContext("2d");
    context.drawImage(image, 0, 0);
    return context.getImageData(0, 0, canvas.width, canvas.height);
  }
  const [first, second] = await Promise.all([pixels(a), pixels(b)]);
  const { width, height } = first;
  if (width !== second.width || height !== second.height) return null;
  let count = 0;
  let peak = 0;
  let x0 = width, y0 = height, x1 = 0, y1 = 0;
  for (let i = 0; i < width * height; i++) {
    const delta = Math.max(...[0, 1, 2, 3].map((offset) => Math.abs(first.data[i * 4 + offset] - second.data[i * 4 + offset])));
    if (!delta) continue;
    count++;
    peak = Math.max(peak, delta);
    const x = i % width;
    const y = Math.floor(i / width);
    x0 = Math.min(x0, x);
    y0 = Math.min(y0, y);
    x1 = Math.max(x1, x);
    y1 = Math.max(y1, y);
  }
  return { count, peak, bounds: [x0, y0, x1, y1] };
}

try {
  const endpoint = await bounded(new Promise((resolve, reject) => {
    let log = "";
    chrome.once("error", reject);
    chrome.stderr.on("data", (chunk) => {
      log = (log + chunk).slice(-2048);
      const endpoint = log.match(/DevTools listening on (ws:\S+)/);
      if (endpoint) resolve(endpoint[1]);
    });
  }), "Chrome startup", 35000);
  socket = new WebSocket(endpoint);
  await bounded(once(socket, "open"), "DevTools connection");
  socket.addEventListener("message", ({ data }) => {
    const event = JSON.parse(data);
    pending.get(event.id)?.(event);
  });

  const { targetId } = await send("Target.createTarget", { url: "about:blank" });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  const call = (method, params) => send(method, params, sessionId);
  const evaluate = async (expression) => {
    const { result, exceptionDetails } = await call("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
    if (exceptionDetails) throw new Error(exceptionDetails.exception?.description ?? exceptionDetails.text);
    return result.value;
  };
  await call("Emulation.setDeviceMetricsOverride", { width: 1000, height: 1040, deviceScaleFactor: 1, mobile: false });
  if (!check) mkdirSync(output, { recursive: true });

  const recorded = check ? JSON.parse(readFileSync(join(output, "manifest.json"), "utf8")) : null;
  if (recorded) {
    assert.equal(recorded.surface, "quota-stability");
    assert.deepEqual(Object.keys(recorded.files).sort(), cases.map((item) => `${item.name}.png`).sort());
    assert.deepEqual(recorded.pending_user_confirmation, []);
  }
  for (const item of selectedCases) {
    const url = new URL(preview);
    url.search = new URLSearchParams({ surface: "quota-stability", scenario: item.scenario, lang: item.lang,
      theme: item.theme, tab: "quota", ...(item.size ? { size: item.size } : {}) }).toString();
    const navigation = await call("Page.navigate", { url: url.href });
    assert(!navigation.errorText, navigation.errorText);
    const ready = `document.querySelector(".quota-stability-stage ${item.size ? ".rd-card" : ".popover"}") && document.readyState === "complete"`;
    let loaded = false;
    for (let i = 0; i < 45 && !loaded; i++) {
      loaded = !!await evaluate(`String(location.href) === ${JSON.stringify(url.href)} && !!(${ready})`);
      if (!loaded) await delay(50);
    }
    assert(loaded, `${item.name}: prototype never rendered (run npm run build:single)`);
    await evaluate(`document.fonts.ready.then(() => new Promise(resolve => setTimeout(resolve, 120, true)))`);
    if (item.scroll) await evaluate(`(document.querySelector(".popover .scroll").scrollTop = ${item.scroll}, new Promise(resolve => setTimeout(resolve, 60, true)))`);
    const { errors, ...clip } = await evaluate(`(${inspect.toString()})(${JSON.stringify(item)})`);
    assert.equal(errors.length, 0, `${item.name}: ${errors.join("; ")}`);
    const { data } = await call("Page.captureScreenshot", { format: "png", clip: { ...clip, scale: 1 } });
    const bytes = Buffer.from(data, "base64");
    const name = `${item.name}.png`;
    const path = join(output, name);
    assets[name] = { width: clip.width, height: clip.height, sha256: sha256(bytes) };
    if (check) {
      const saved = readFileSync(path);
      assert.deepEqual({ width: clip.width, height: clip.height, sha256: sha256(saved) }, recorded.files[name]);
      if (sha256(saved) !== assets[name].sha256) {
        const difference = await evaluate(`(${pixelDifference.toString()})(${JSON.stringify(saved.toString("base64"))},${JSON.stringify(bytes.toString("base64"))})`);
        // The artifacts themselves are hashed exactly. Chromium may rasterize a
        // few antialiased edge pixels differently between headless sessions.
        assert(difference && difference.count <= clip.width * clip.height * 0.001 && difference.peak <= 16,
          `${name}: raster difference ${JSON.stringify(difference)}`);
        if (difference.count) console.log(`${name}: edge drift ${difference.count} px, max channel delta ${difference.peak}`);
      }
    } else writeFileSync(path, bytes);
    console.log(`${item.name} ${clip.width}×${clip.height} OK`);
  }
  if (!check) {
    const manifest = { surface: "quota-stability", pending_user_confirmation: [], files: { ...recorded?.files, ...assets } };
    if (!selected) writeFileSync(join(output, "manifest.json"), JSON.stringify(manifest, null, 2) + "\n");
  }
  console.log(`T7 specimens ${check ? "verified" : "rendered"}: ${selectedCases.length}`);
} finally {
  socket?.close();
  if (chrome.pid && chrome.exitCode == null && chrome.signalCode == null) {
    chrome.kill();
    try { await bounded(exited, "Chrome exit", 3000); }
    catch {
      chrome.kill("SIGKILL");
      await bounded(exited, "Chrome cleanup", 3000);
    }
  }
  rmSync(profile, { recursive: true, force: true });
}
