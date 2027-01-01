import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { registryProblems } from "./opencode-registry.mjs";

const preview = new URL("../preview.html", import.meta.url);
const output = new URL("../../docs/topics/opencode-support/ux/prototype/", import.meta.url);
const check = process.argv.includes("--check");
// --only <正则>：只跑名称匹配的标本，其余登记图不重写。
const only = process.argv.includes("--only") ? new RegExp(process.argv[process.argv.indexOf("--only") + 1]) : /./;
const browser = (args, input) => execFileSync("agent-browser", ["--session", `opencode-specimens-${process.pid}`, ...args], {
  encoding: "utf8", input, timeout: 15_000, stdio: ["pipe", "pipe", "pipe"],
});
const evaluate = (js) => JSON.parse(browser(["eval", "--stdin", "--json"], js)).data.result;
const text = (selector) => browser(["get", "text", selector]);
const count = (selector) => Number(browser(["get", "count", selector]).trim());
const paired = [["zh", "light"], ["en", "dark"]];
const captures = [];
function add(name, query, variants = paired, image = true) {
  if (!only.test(name)) return;
  for (const [lang, theme] of variants) captures.push({ name, query: { ...query, lang, theme }, image });
}
add("menubar", { oc: "current", tab: "breakdown", client: "opencode" }, [...paired, ["zh", "dark"], ["en", "light"]]);
add("menubar-sessions", { oc: "current", tab: "sessions", client: "opencode" });
add("menubar-sessions-legacy", { oc: "legacy", tab: "sessions", client: "opencode" });
add("menubar-legacy", { oc: "legacy", tab: "usage", client: "opencode" });
add("widgets", { oc: "current", surface: "widgets" });
add("widgets-legacy", { oc: "legacy", surface: "widgets" }, [["zh", "light"]], false);
add("compare", { oc: "current", surface: "widget-readability" });
add("compare-legacy", { oc: "legacy", surface: "widget-readability" });
add("compare-zero", { oc: "zero", surface: "widget-readability" }, [["en", "light"]], false);
add("cli", { oc: "current", surface: "cli" }, [["en", "dark"], ["en", "light"]]);

function inspect({ name, query }) {
  const zh = query.lang === "zh";
  if (name.startsWith("menubar")) {
    assert.equal(count(".segmented.clients button"), 5);
    assert.equal(count("[data-provider-summary], .popover.narrow"), 0);
    assert.equal(count("[data-provider-switch-entry], .health-entry"), 2);
    assert.equal(evaluate('document.querySelector(".popover").getBoundingClientRect().width'), 420);
    assert.equal(evaluate(`(() => {
      const tabs = document.querySelector(".segmented.clients");
      const clip = tabs.getBoundingClientRect();
      const buttons = [...tabs.querySelectorAll("button")];
      const top = buttons[0].getBoundingClientRect().top;
      return buttons.every(b => {
        const r = b.getBoundingClientRect();
        return r.top === top && r.left >= clip.left && r.right <= clip.right && b.scrollWidth <= b.clientWidth;
      });
    })()`), true, "all five filters fit the popover");
    assert.equal(evaluate(`(() => {
      const tabs = document.querySelector(".popover .tabs");
      const clip = tabs.getBoundingClientRect();
      return [...tabs.querySelectorAll("button")].every(button => {
        const bounds = button.getBoundingClientRect();
        const label = button.querySelector(".tab-label");
        return bounds.left >= clip.left && bounds.right <= clip.right && label.scrollWidth <= label.clientWidth;
      });
    })()`), true, "panel tabs fit even with unavailable-state marks");
    if (query.oc === "current") {
      assert.match(text(".hero"), /≈\$0\.23/);
      assert.match(text(".segmented.clients button:first-child"), /≈\$0\.83/);
      assert.match(text(".segmented.clients button:last-child"), /≈\$0\.23/);
    }
    if (name === "menubar-sessions") {
      assert.match(text("[data-oc-sessions]"), /Project Alpha/);
      assert.match(text(".oc-session-note"), zh ? /工作信号不可用/ : /work signals unavailable/);
      assert.equal(evaluate(`[...document.querySelectorAll("[data-oc-sessions] .card")].every(el =>
        el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight)`), true);
    } else if (name === "menubar") {
      assert.match(text(".hero"), /230 Token/);
      assert.match(text('[data-bd-card="models"]'), /provider-a[\s\S]*provider-b/);
    } else {
      assert.match(text(".domain-missing"), zh ? /部分数据不可用/ : /Some data unavailable/);
    }
  } else if (name.startsWith("widgets")) {
    assert.equal(count("[data-oc-widget]"), 12);
    for (const size of ["small", "medium", "large"]) assert.equal(count(`.widget-${size}`), 4);
    if (query.oc === "legacy") assert.equal(count("[data-oc-missing]"), 12);
    else {
      for (const size of ["small", "large"]) {
        assert.match(text(`[data-oc-widget="magnitude-${size}"]`), zh ? /230 · 全部消耗\s+会话 · 1/ : /230 · All usage\s+Sessions · 1/);
      }
      assert.match(text('[data-oc-widget="composition-small"]'), /provider-a[\s\S]*model-x/);
      assert.equal(evaluate(`(() => {
        const small = document.querySelector('[data-oc-widget="composition-small"]');
        return [...small.querySelectorAll(".w-eyebrow, .model-name")]
          .every(label => label.scrollWidth <= label.clientWidth && label.scrollHeight <= label.clientHeight);
      })()`), true, "small composition model and provider fit");
      assert.match(text('[data-oc-widget="composition-large"]'), /provider-a[\s\S]*provider-b/);
    }
  } else if (name.startsWith("compare")) {
    assert.equal(count(".rd-c-row"), 4);
    assert.equal(count('.rd-c-row[data-state="ok"]'), query.oc === "legacy" ? 3 : 4);
    assert.equal(evaluate(`(() => {
      const rows = [...document.querySelectorAll(".rd-c-row")];
      const clip = document.querySelector(".rd-c").getBoundingClientRect();
      return rows.every((row,i) => {
        const r = row.getBoundingClientRect();
        return r.bottom <= clip.bottom + 1 && (i === 0 || r.top >= rows[i-1].getBoundingClientRect().bottom)
          && [...row.children].every(child => child.getBoundingClientRect().bottom <= r.bottom + 1);
      });
    })()`), true, "all four rows fit the XL comparison");
    const row = text('.rd-c-row[data-client="opencode"]');
    if (query.oc === "legacy") assert.match(row, zh ? /快照缺少该客户端/ : /Snapshot has no entry for this client/);
    else if (query.oc === "zero") assert.equal(count('[data-client="opencode"] [data-tokens="0"]'), 1);
    else {
      assert.equal(count('[data-client="opencode"] [data-tokens="230"][role="cell"]'), 1);
      assert.equal(count('[data-client="opencode"] [data-amount="none"]'), 1);
    }
  } else {
    assert.match(text('[data-oc-terminal="stats"]'), /WARNINGS ─+\s+! Work signals unavailable for OpenCode\./);
    assert.match(text('[data-oc-terminal="stats"]'), /stdout excerpts[\s\S]*≈\$0\.23[\s\S]*MAPPED +provider-a\/model-x[\s\S]*UNPRICED provider-b\/model-x/);
    assert.equal(evaluate(`[...document.querySelectorAll(".oc-terminal-pair pre")]
      .every(pre => pre.scrollWidth <= pre.clientWidth)`), true, "terminal text fits");
    assert.match(text('[data-oc-terminal="reconcile"]'), /2026-08-18 07:01:00 America\/Los_Angeles/);
    assert.match(text('[data-oc-terminal="reconcile"]'), /Page 1 · 1 result/);
    assert.doesNotMatch(text('[data-oc-terminal="stats"]'), /Database total|Difference/);
    assert.match(text('[data-oc-terminal="reconcile"]'), /Retained usage \(separate\)/);
  }
}

// 同一个页面连续截图，圆角描边也会在两份只差一两个像素的图之间跳。
// 有一次与已有的图相同就保留它；每次都不同才是画面变了，写入最后一次画的图。
const scratch = mkdtempSync(join(tmpdir(), "opencode-specimens-"));
function capture(file) {
  const kept = existsSync(file) ? readFileSync(file) : null;
  const shot = join(scratch, "shot.png");
  for (let tries = 0; tries < (kept ? 10 : 1); tries += 1) {
    browser(["screenshot", "[data-oc-ready]", shot]);
    if (kept?.equals(readFileSync(shot))) return false;
  }
  writeFileSync(file, readFileSync(shot));
  return true;
}

if (!check) mkdirSync(output, { recursive: true });
let rendered = 0;
try {
  for (const item of captures) {
    const url = new URL(preview);
    url.search = new URLSearchParams(item.query).toString();
    browser(["open", url.href]);
    browser(["set", "viewport", "1360", "1700"]);
    try {
      browser(["wait", "[data-oc-ready]"]);
    } catch (error) {
      throw new Error(`${item.name} did not render: ${browser(["errors"]).trim() || error.message}`);
    }
    evaluate(`document.fonts.ready.then(() => {
      document.head.append(Object.assign(document.createElement("style"), {
        textContent: "*,*::before,*::after{animation:none!important;transition:none!important;caret-color:transparent!important}"
      }));
      return true;
    })`);
    inspect(item);
    assert(evaluate(`(() => {
      const capture = document.querySelector("[data-oc-ready]").getBoundingClientRect();
      const last = document.querySelector("[data-oc-ready]").lastElementChild.getBoundingClientRect();
      return capture.bottom <= innerHeight && capture.bottom - last.bottom < 8;
    })()`), "capture is cropped to content and fits the viewport");
    const filename = `${item.name}-${item.query.lang}-${item.query.theme}.png`;
    if (item.image && !check) {
      if (capture(fileURLToPath(new URL(filename, output)))) console.log(`CHANGED ${filename}`);
      rendered++;
    }
    if (item.name === "menubar-sessions") {
      for (const tab of ["breakdown", "sessions"]) {
        evaluate(`document.querySelector('[data-tab="${tab}"]').click(); true`);
        browser(["wait", tab === "sessions" ? "[data-oc-sessions]" : '[data-bd-card="models"]']);
      }
      assert.match(text("[data-oc-sessions]"), /Project Alpha/);
    }
    if (item.name === "menubar-legacy") {
      evaluate('document.querySelector(".segmented.clients button:nth-child(2)").click(); true');
      browser(["wait", ".trend"]);
      assert.match(text(".hero"), /350 Token/);
    }
    console.log(`PASS ${filename.replace(/\.png$/, "")}`);
  }
  console.log(`${captures.length} targeted browser cases passed; ${rendered} PNGs drawn.`);
} finally {
  browser(["close"]);
  rmSync(scratch, { recursive: true, force: true });
}
const { problems, count: registered } = registryProblems();
for (const problem of problems) console.log(`FAIL ${problem}`);
console.log(`${registered} registered images checked, ${problems.length} problems`);
if (problems.length) process.exitCode = 1;
