// Render the shared prototype from its offline build. All cases are synthetic.
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { once } from "node:events";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { AGY_FIXTURE_SESSION_ID } from "../src/antigravity.js";
import { AGY_CLI, agyTranscripts } from "../src/antigravityCli.js";
import { quota } from "../src/data.js";
import { paletted } from "./paletted-png.mjs";

const root = fileURLToPath(new URL("../", import.meta.url));
const repo = fileURLToPath(new URL("../../", import.meta.url));
const output = join(repo, "docs/archive/topics/antigravity-support/ux/prototype");
const preview = join(root, "preview.html");
const axe = readFileSync(createRequire(import.meta.url).resolve("axe-core/axe.min.js"), "utf8");
assert(existsSync(preview), "Run npm run build:single first");
const cases = [];
const usageKinds = ["magnitude", "composition", "trust", "rhythm"];
const vendorKeys = Object.fromEntries(quota("unifiedReal").clients.map(({ client, windows }) => [client, windows.map(({ key }) => key)]));
vendorKeys.antigravity = ["fixture:short", "fixture:long", "fixture:flash"];
function add(id, query, target, { shot = false, contrast = true, openSheet = false, disableStatusline = false } = {}) {
  cases.push({
    id, target, query, shot, contrast, openSheet, disableStatusline,
    selector: { menubar: ".popover", settings: openSheet ? ".as-sheet" : ".settings-window",
      widget: '[data-widget-kind="quota"]', cli: ".agy-cli-specimen" }[target] ?? `[data-widget-kind="${target}"]`,
  });
}
for (const lang of ["zh", "en"]) for (const theme of ["light", "dark"]) {
  for (const width of ["420", "280"]) {
    for (const tab of ["usage", "sessions", "quota"]) {
      const name = tab === "quota" ? "confirmed" : tab;
      add(`menubar-${name}-${lang}-${theme}-${width}`, {
        agy: "confirmed", tab, client: "antigravity", lang, theme, width,
      }, "menubar", { shot: tab === "quota" || (width === "280" && ((tab === "usage" && lang === "en" && theme === "dark") || (tab === "sessions" && lang === "zh" && theme === "light"))) });
    }
    add(`menubar-unconfirmed-${lang}-${theme}-${width}`, {
      agy: "unconfirmed", tab: "quota", lang, theme, width,
    }, "menubar", { shot: lang === "en" && theme === "dark" && width === "280" });
  }
  for (const agy of ["reading_off", "confirmed", "no_existing_statusline", "managed", "write_refused", "restore_incomplete", "owner_mismatch",
    "config_changed", "disable_write_refused", "safe_disable", "non_subscription", "route_conflict", "route_unknown"]) {
    add(`settings-${agy}-${lang}-${theme}`, { agy, settings: "1", settingsPane: "quota", lang, theme }, "settings", {
      shot: (["reading_off", "restore_incomplete"].includes(agy) && lang === "zh" && theme === "light") ||
        (["confirmed", "no_existing_statusline", "managed", "write_refused", "owner_mismatch", "config_changed", "disable_write_refused", "safe_disable", "route_unknown"].includes(agy) && lang === "en" && theme === "dark"),
      disableStatusline: ["config_changed", "disable_write_refused"].includes(agy),
    });
  }
  for (const agy of ["confirmed", "unconfirmed", "never_probed", "context_changed", "non_subscription", "non_subscription_discarded", "signed_out", "identity_key_reset", "identity_expired", "route_conflict", "reading_off", "unknown_percent", "overflow_windows", "reset_due"]) {
    const widgetClient = agy === "confirmed" ? "codex" : "antigravity";
    const widgetSecondClient = { confirmed: "antigravity", overflow_windows: "claude", reset_due: "none" }[agy] ?? "codex";
    add(`widget-${agy}-${lang}-${theme}`, {
      agy, surface: "widgets", widgetClient, widgetSecondClient, agyUsage: "antigravity", lang, theme,
    }, "widget", { shot: (["confirmed", "context_changed", "unknown_percent", "reset_due"].includes(agy) && lang === "zh" && theme === "light") ||
      (["unconfirmed", "never_probed", "reading_off", "overflow_windows", "non_subscription", "non_subscription_discarded", "unknown_percent", "reset_due"].includes(agy) && lang === "en" && theme === "dark") });
  }
  for (const kind of usageKinds) {
    const name = kind === "magnitude" ? "usage" : kind;
    add(`widget-${name}-${lang}-${theme}`, {
      agy: "confirmed", surface: "widgets", agyUsage: "antigravity", lang, theme,
    }, kind, { shot: lang === "en" && theme === "dark" });
    add(`widget-${name}-legacy-${lang}-${theme}`, {
      agy: "legacy_usage", surface: "widgets", agyUsage: "antigravity", lang, theme,
    }, kind, { shot: kind === "magnitude" && lang === "en" && theme === "dark" });
  }
}
for (const agy of ["never_probed", "signed_out", "non_subscription", "non_subscription_discarded", "route_conflict", "route_unknown", "context_changed", "identity_key_reset", "retained", "credits", "parse_failed", "unknown_percent"]) {
  const lang = agy === "context_changed" ? "zh" : "en";
  const theme = lang === "zh" ? "light" : "dark";
  const width = lang === "zh" ? "420" : "280";
  add(`menubar-${agy}-${lang}-${theme}-${width}`, { agy, tab: "quota", lang, theme, width }, "menubar", { shot: true });
}
for (const agy of ["unknown_percent", "credits"]) {
  add(`menubar-${agy}-zh-light-280`, { agy, tab: "quota", lang: "zh", theme: "light", width: "280" }, "menubar", { shot: true });
}
for (const tab of ["usage", "breakdown", "attribution", "sessions"]) {
  add(`menubar-manual-${tab}-en-dark-280`, { agy: "never_probed", tab, lang: "en", theme: "dark", width: "280" }, "menubar");
}
for (const [lang, theme] of [["en", "dark"], ["zh", "light"]]) {
  add(`settings-sessions-${lang}-${theme}`, { agy: "confirmed", settings: "1", settingsPane: "sessions", lang, theme },
    "settings", { shot: true, openSheet: true });
}
add("settings-safe_disable-after-en-dark", { agy: "safe_disable", settings: "1", settingsPane: "quota", lang: "en", theme: "dark" },
  "settings", { shot: true, disableStatusline: true });
for (const [name, slots, lang, theme, shot] of [
  ["default", {}, "en", "light", true],
  ["solo", { widgetClient: "antigravity", widgetSecondClient: "none" }, "en", "light", true],
  ["duplicate", { widgetClient: "antigravity", widgetSecondClient: "antigravity" }, "en", "dark", true],
  ["dual", { widgetClient: "claude", widgetSecondClient: "antigravity" }, "zh", "dark", true],
  ["none-readable", { widgetClient: "antigravity", widgetSecondClient: "claude", agySelected: "" }, "en", "dark", false],
  ["not-selected", { widgetClient: "antigravity", widgetSecondClient: "claude", agySelected: "claude" }, "en", "light", true],
  ["second-not-selected", { widgetClient: "claude", widgetSecondClient: "antigravity", agySelected: "claude" }, "zh", "light", false],
  ["single-codex", { widgetClient: "codex", widgetSecondClient: "none" }, "en", "light", false],
]) {
  add(`widget-${name}-${lang}-${theme}`, { agy: "confirmed", surface: "widgets", ...slots, lang, theme }, "widget", { shot });
}
for (const agyCli of Object.keys(AGY_CLI)) {
  add(`cli-${agyCli}-en-dark`, { surface: "cli", agyCli, lang: "en", theme: "dark" }, "cli", {
    shot: ["pending-start", "pending-finish", "measurement-conflict", "tokens-window-unverified", "complete", "quota-unknown-percent", "quota-credits"].includes(agyCli), contrast: false,
  });
}
add("cli-pending-start-zh-light", { surface: "cli", agyCli: "pending-start", lang: "zh", theme: "light" }, "cli", { contrast: false });

function browserChecks(item, vendorKeys, sessionID) {
  const result = [];
  const zh = item.query.lang === "zh";
  const verify = (ok, message) => { if (!ok) result.push(message); };
  const widgets = [...document.querySelectorAll(item.selector + " .widget")];
  const bound = (node, box, vertical = true) => {
    const rect = node.getBoundingClientRect();
    const outer = box.getBoundingClientRect();
    return rect.width > 0 && rect.height > 0 && rect.left >= outer.left - 1 && rect.right <= outer.right + 1 &&
      (!vertical || (rect.top >= outer.top - 1 && rect.bottom <= outer.bottom + 1));
  };
  const renderedText = (node) => {
    const range = document.createRange();
    range.selectNodeContents(node);
    return range;
  };
  if (item.target === "menubar") {
    const popover = document.querySelector(".popover");
    verify(popover.getBoundingClientRect().width === Number(item.query.width), "incorrect popover width");
    const buttons = [...popover.querySelectorAll(".segmented.clients button")];
    verify(buttons.length === 4, "four client filters required");
    verify(buttons[3]?.textContent.includes("≈"), "Antigravity partial amount lost its qualifier");
    buttons.forEach((button) => {
      const text = document.createRange();
      text.selectNodeContents(button.firstChild);
      verify(bound(text, button) && bound(button.querySelector("b"), button), "clipped filter " + button.textContent);
    });
    verify([...popover.querySelectorAll('[role="tab"][data-tab]')].map((tab) => tab.dataset.tab).join(",") ===
      "quota,usage,breakdown,attribution,sessions", "missing or reordered tab");
    const providerSummary = popover.querySelector("[data-provider-summary]");
    verify(providerSummary, "missing Provider summary");
    verify(!providerSummary.textContent.includes("Antigravity"), "Provider summary includes Antigravity");
    const refresh = popover.querySelector(".refresh");
    verify(refresh.getAttribute("aria-label") === (zh ? "手动刷新" : "Manual Refresh") && refresh.title.includes("⌘R"), "wrong refresh name or help");
    if (item.query.tab === "quota") {
      const card = popover.querySelector('.quota-client[data-client="antigravity"]');
      verify(!!card, "missing Antigravity quota card");
      if (item.query.agy === "confirmed") {
        verify([...popover.querySelectorAll(".quota-client[data-client]")].map((node) => node.dataset.client).join(",") ===
          "codex,claude,antigravity", "Widget slot limit affected the menu bar");
      }
      if (card) {
        verify(bound(card, popover, false), "card crosses popover width");
        card.querySelectorAll(".quota-window-line > *, .quota-missing > *, .quota-failure, .quota-credits-summary").forEach((node) =>
          verify(bound(node, card, false) && node.scrollWidth <= node.clientWidth + 2, "clipped quota value " + node.textContent));
        const hasWindows = !!card.querySelector(".quota-window-line");
        const expected = ["confirmed", "unconfirmed", "retained", "credits", "unknown_percent"].includes(item.query.agy);
        verify(hasWindows === expected, "wrong quota window state");
        if (item.query.agy === "retained") verify(card.querySelector(".quota-failure")?.textContent === "probe failed", "retained windows lost their failure");
        if (item.query.agy === "parse_failed") verify(card.querySelector(".quota-missing small")?.textContent === "output shape not recognized", "parse failure copy changed");
        if (item.query.agy === "unknown_percent") {
          const reset = card.querySelector(".quota-window-values b");
          verify(reset?.textContent === (zh ? "该客户端不提供此字段" : "this client does not report it") && bound(renderedText(reset), card, false), "unknown reset shown incorrectly or clipped");
          verify(card.querySelector(".quota-window-values strong")?.textContent === "—", "unknown percent rendered as a known value");
          verify(!!card.querySelector(".bar-track") && !card.querySelector(".bar-track i"), "unknown percent must show an empty track");
          verify(!card.querySelector(".quota-window-remaining") && !/\b120\b|次请求|\brequests\b/.test(card.textContent), "menu bar exposed a raw quota amount or unit");
        }
        if (["non_subscription", "non_subscription_discarded"].includes(item.query.agy)) {
          const discarded = item.query.agy === "non_subscription_discarded";
          verify(card.querySelectorAll(".quota-missing").length === 1 && !card.querySelector(".quota-alerts-note, .quota-attribution"), "duplicated non-subscription message");
          verify(card.querySelector(".quota-missing b")?.textContent === (discarded ? "Discarded" : "Not applicable"), "mixed up first gate and discarded quota");
          if (!discarded) verify(!card.querySelector(".quota-identity"), "initial non-subscription shows a sign-in summary");
        }
        if (item.query.agy === "credits") {
          const credit = card.querySelector(".quota-credits-summary");
          const reset = card.querySelector(".quota-allowance");
          verify(credit && reset && credit.title === "Antigravity /credits" &&
            credit.querySelector("b").textContent === (zh ? "已读取" : "Reported") &&
            credit.querySelector("span").getBoundingClientRect().left === reset.querySelector("span").getBoundingClientRect().left,
            "Credits not separate from aligned official resets");
        }
      }
    }
  } else if (item.target === "settings") {
    if (item.openSheet) {
      const sheet = document.querySelector(item.selector);
      const picker = sheet.querySelector(".as-lookup-bar [role=radiogroup]");
      const input = sheet.querySelector("[data-as-id]");
      const inputStyle = getComputedStyle(input);
      const canvas = document.createElement("canvas").getContext("2d");
      const room = input.clientWidth - parseFloat(inputStyle.paddingLeft) - parseFloat(inputStyle.paddingRight);
      const fitsInput = (value, style) => {
        canvas.font = `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
        return canvas.measureText(value).width <= room;
      };
      verify(!!picker.querySelector('[data-as-client-option="antigravity"]') && bound(picker, sheet), "missing or clipped classification picker choice");
      verify(input.getBoundingClientRect().top >= picker.getBoundingClientRect().bottom && bound(input, sheet), "lookup controls overlap or clip");
      verify(input.placeholder === (zh ? "完整会话 ID" : "Complete session ID") && fitsInput(input.placeholder, getComputedStyle(input, "::placeholder")), "session ID placeholder is clipped");
      verify(fitsInput(sessionID, inputStyle), "complete session UUID does not fit");
    } else {
      const field = document.querySelector('[data-field="agyStatusline"]');
      const switcher = field.querySelector('[role="switch"]');
      const clients = [...document.querySelectorAll(".settings-checks.is-agy label")];
      verify(clients.map((node) => node.textContent.trim()).join(",") === "Codex,Claude,Antigravity", "wrong Settings clients");
      clients.forEach((node) => verify(bound(node, document.querySelector(item.selector), false), "clipped Settings client"));
      verify(document.querySelector('#settings-tab-quota span').textContent === (zh ? "额度" : "Quota") &&
        document.querySelector('[data-field="quotaClients"] .settings-label > span').textContent === (zh ? "客户端" : "Clients"), "wrong Settings tab or client copy");
      const reading = document.querySelector("#settings-quotaProbe-hint").textContent;
      const interval = document.querySelector("#settings-quotaInterval-hint").textContent;
      verify(reading.includes("official") && reading.includes(zh ? "不读取任何凭证" : "reads no credentials") &&
        reading.includes(zh ? "原生个人订阅路由" : "native personal subscription route") &&
        interval.includes(zh ? "按此间隔用官方 agy usage 读取" : "official agy usage command at this interval") &&
        interval.includes(zh ? "读取开启、已选 Antigravity、路由适用" : "quota reading is on, Antigravity is selected, the route is eligible") &&
        interval.includes(zh ? "其他情况下后台只检查本地状态" : "Otherwise the background only checks local state") &&
        !interval.includes(zh ? "立即查询" : "right away") &&
        !reading.includes(zh ? "手动刷新" : "Manual Refresh"), "reading and interval copy boundary lost");
      const hint = field.querySelector("#settings-agyStatusline-hint").textContent;
      if (["confirmed", "no_existing_statusline"].includes(item.query.agy)) {
        const existing = item.query.agy === "confirmed";
        const copy = existing ? (zh ? "将串接已有命令。" : "Will chain your existing command.")
          : (zh ? "当前没有已配置的 statusLine 命令。" : "No statusLine command is currently configured.");
        verify(hint.endsWith(copy), "missing safe prior command preview");
      }
      const disabled = ["reading_off", "owner_mismatch", "config_changed", "route_unknown", "route_conflict", "non_subscription"].includes(item.query.agy) ||
        (item.query.agy === "safe_disable" && item.disableStatusline);
      const managed = ["managed", "disable_write_refused", "config_changed"].includes(item.query.agy) ||
        (item.query.agy === "safe_disable" && !item.disableStatusline);
      verify(switcher.disabled === disabled, "wrong StatusLine switch availability");
      verify(switcher.getAttribute("aria-checked") === String(managed), "wrong StatusLine consent");
      if (["safe_disable", "route_unknown", "route_conflict", "non_subscription"].includes(item.query.agy)) {
        verify(hint.includes(zh ? "当前路由无法采集个人订阅额度" : "Personal subscription quota cannot be captured for this route"), "missing route gate guidance");
      }
      if (disabled) verify(item.query.agy !== "reading_off" || clients.every((node) => node.firstChild.disabled), "reading off leaves checkbox enabled");
      const tone = { write_refused: "bad", disable_write_refused: "bad", restore_incomplete: "warn", owner_mismatch: "warn", config_changed: "warn" }[item.query.agy];
      if (tone) {
        const error = field.querySelector(".settings-error small");
        const expected = getComputedStyle(error).getPropertyValue("--" + tone).trim();
        const probe = document.createElement("span");
        probe.style.color = expected;
        probe.hidden = true;
        field.append(probe);
        verify(!!error.querySelector("svg") && getComputedStyle(error).color === getComputedStyle(probe).color, "wrong inline tone");
        verify(error.scrollWidth <= error.clientWidth + 2, "clipped inline outcome");
        const expectedText = {
          disable_write_refused: zh ? "已保留原状态" : "The previous state was kept",
          config_changed: "agentdeck doctor",
        }[item.query.agy];
        if (expectedText) verify(error.textContent.includes(expectedText), "wrong refusal or configuration change prompt");
        probe.remove();
      }
    }
  } else if (item.target !== "cli") {
    verify(widgets.length === 3, "expected three Widget sizes");
    if (widgets.length !== 3) return result;
    const dims = [[155, 155], [338, 155], [338, 354]];
    widgets.forEach((widget, index) => {
      const { width, height } = widget.getBoundingClientRect();
      verify(width === dims[index][0] && height === dims[index][1], "wrong Widget canvas size");
      widget.querySelectorAll(".w-quota-row, .w-quota-client, .w-quota-signed-in, .w-attribution, .w-quota-status, .w-quota-none, header small, footer, .w-headline, .w-support, .w-list, .w-note, .w-stats, .w-calendar, .w-heat").forEach((node) =>
        verify(bound(node, widget), "clipped Widget content " + node.textContent));
    });
    widgets[0].querySelectorAll(".w-attribution, .w-model .model-name").forEach((node) =>
      verify(bound(renderedText(node), node), "clipped Small Widget text " + node.textContent));
    if (item.target === "widget") {
      const [small, medium, large] = widgets;
      const primary = item.query.widgetClient ?? "codex";
      const secondary = item.query.widgetSecondClient ?? "claude";
      const expected = secondary === "none" || secondary === primary ? [primary] : [primary, secondary];
      const names = { codex: "Codex", claude: "Claude", antigravity: "Antigravity" };
      const readingClients = item.query.agySelected?.split(",") ?? Object.keys(names);
      const gate = (client) => item.query.agy === "reading_off" ? "probe_disabled" : readingClients.includes(client) ? null : "not_selected";
      const gateCopy = { probe_disabled: zh ? "未读取" : "Not read", not_selected: zh ? "未在设置中选中" : "Not selected in Settings" };
      const primaryPicker = document.querySelector("[data-quota-client]");
      const secondaryPicker = document.querySelector("[data-quota-second-client]");
      const options = (select) => [...select.options].map(({ value, text }) => `${value}:${text}`).join(",");
      const clientOptions = "codex:Codex,claude:Claude,antigravity:Antigravity";
      verify(primaryPicker?.value === primary && primaryPicker.labels[0].firstChild.textContent.trim() === (zh ? "客户端" : "Client") &&
        options(primaryPicker) === clientOptions, "incorrect primary quota picker");
      verify(secondaryPicker?.value === secondary && secondaryPicker.labels[0].firstChild.textContent.trim() === (zh ? "第二客户端（大号）" : "Second client (Large)") &&
        options(secondaryPicker) === `none:${zh ? "无" : "None"},${clientOptions}`, "incorrect Large second quota picker");
      const clients = [...large.querySelectorAll(".w-quota-client")];
      verify(clients.map((node) => node.dataset.client).join(",") === expected.join(","), "Large lost or reordered a client slot");
      verify(large.querySelector("header small").textContent === (expected.length === 1 ? names[primary] : zh ? "已选客户端" : "Selected clients"), "Large scope header mismatch");
      clients.forEach((slot) => {
        const client = slot.dataset.client;
        verify(slot.querySelector("header strong")?.textContent === names[client], "Large slot lost its client label");
        verify(!!slot.querySelector(".w-quota-row, .w-quota-status"), "Large slot lacks primary window or reason");
        slot.querySelectorAll(".w-quota-row, .w-quota-signed-in, .w-attribution, .w-quota-status, .w-quota-overflow").forEach((node) =>
          verify(bound(node, slot), "Large slot overflow " + node.textContent));
        const reason = gate(client);
        if (reason) {
          verify(slot.querySelector(`[data-quota-status="${reason}"] b`)?.textContent === gateCopy[reason] &&
            !slot.querySelector(".w-quota-row, .w-quota-signed-in, .w-quota-plan"), "Large read gate lost its status or exposed old data");
        }
      });
      for (const widget of [small, medium]) {
        verify(widget.querySelector("header small").textContent === names[primary], "single-client header mismatch");
        verify(!widget.textContent.includes("@"), "Small or Medium exposes an account label");
        const reason = gate(primary);
        if (reason) verify(widget.querySelector(`[data-quota-status="${reason}"]`)?.textContent === gateCopy[reason] &&
          !widget.querySelector(".w-track"), "Small or Medium read gate missing");
      }
      if (["confirmed", "unconfirmed"].includes(item.query.agy)) {
        const rowKeys = (scope) => [...scope.querySelectorAll("[data-window-key]")].map((row) => row.dataset.windowKey).join(",");
        if (!gate(primary)) verify(rowKeys(medium) === vendorKeys[primary].join(","), "Medium reordered full vendor window set");
        clients.filter((slot) => !gate(slot.dataset.client)).forEach((slot) => {
          verify(rowKeys(slot) === vendorKeys[slot.dataset.client].join(",") && !slot.querySelector(".w-quota-overflow"), "Large reordered or trimmed a full vendor window set");
          if (clients.length === 2) {
            verify(slot.getBoundingClientRect().height >= 120 && parseFloat(getComputedStyle(slot.querySelector(".w-quota-row span")).fontSize) > 8.5 &&
              slot.querySelector(".w-track").getBoundingClientRect().height >= 2.5, "normal two-slot quota layout needlessly compressed");
          }
        });
      }
      if (item.query.agy === "overflow_windows") {
        const [agy, claude] = clients;
        const rows = agy.querySelectorAll(".w-quota-row");
        verify(rows.length >= 3 && rows.length < 12 && rows[0].dataset.windowKey === "fixture:flash" &&
          rows[1].dataset.windowKey === "fixture:short" && rows[2].dataset.windowKey === "fixture:long", "trimming lost priority windows");
        verify(agy.getBoundingClientRect().height > claude.getBoundingClientRect().height, "dense block did not borrow unused height");
        clients.forEach((slot) => {
          const total = slot === agy ? 12 : vendorKeys.claude.length + 4;
          const omitted = total - slot.querySelectorAll(".w-quota-row").length;
          const indicator = slot.querySelector(".w-quota-overflow");
          verify(omitted > 0 ? indicator?.textContent === `+${omitted}` && !!indicator.getAttribute("aria-label") : !indicator,
            "incorrect omitted window count");
          verify(slot.classList.contains("is-one-line") && !!slot.querySelector(".w-quota-signed-in"), "dense rows lost compact layout or login line");
        });
      }
      if (item.query.agy === "identity_expired") {
        const agy = large.querySelector('[data-client="antigravity"]');
        verify(!agy.querySelector(".w-quota-signed-in") && !!agy.querySelector(".w-attribution"), "expired identity leaked or hid attribution");
      }
      const agy = large.querySelector('[data-client="antigravity"]');
      if (["non_subscription", "non_subscription_discarded"].includes(item.query.agy)) {
        const discarded = item.query.agy === "non_subscription_discarded";
        const nonSubscription = zh ? "非订阅登录" : "Not a subscription sign-in";
        const label = discarded ? (zh ? "已失效" : "Discarded") : nonSubscription;
        for (const status of [small.querySelector(".w-quota-none"), medium.querySelector(".w-quota-none"), agy.querySelector(".w-quota-status b")]) {
          verify(status?.textContent === label, "Widget mixed up first gate and discard");
        }
        const footer = small.querySelector("footer");
        verify(discarded ? footer?.textContent === nonSubscription : !footer, "wrong Small status footer");
        [small.querySelector(".w-quota-none"), footer].filter(Boolean).forEach((node) =>
          verify(renderedText(node).getClientRects().length <= 2, "Small quota status exceeds two lines"));
      }
      if (item.query.agy === "unknown_percent") {
        const unknownReset = zh ? "重置时间未报告" : "Reset not reported";
        for (const view of [small, medium, agy]) {
          verify(view.querySelector(".quota-digits")?.textContent === "—" && !view.querySelector(".w-track i"), "Widget unknown percent gained a fill or number");
          verify(!/\b120\b|次请求|\brequests\b/.test(view.textContent), "Widget exposed a raw quota amount or unit");
          const reset = view.querySelector(".w-support, .w-quota-row b");
          verify(reset && (reset.textContent === unknownReset || (reset.textContent === "—" && reset.title === unknownReset)), "Widget unknown reset copy was lost");
        }
      }
      if (item.query.agy === "reset_due") {
        widgets.forEach((widget) => verify(widget.querySelector("footer")?.textContent === (zh ? "刚刚更新" : "Updated now"), "incorrect fresh update copy"));
        verify(small.querySelector(".w-support")?.textContent === (zh ? "即将重置" : "resetting now"), "wrong due reset copy");
      }
    } else {
      const legacy = item.query.agy === "legacy_usage";
      const today = zh ? "今天" : "Today";
      const month = zh ? "30 天" : "30 Days";
      const usesPeriodScope = ["magnitude", "composition"].includes(item.target);
      widgets.forEach((widget, index) => {
        const header = widget.querySelector(".widget > header");
        const period = item.target === "rhythm" || (usesPeriodScope && index === 2) ? month : today;
        const combined = index !== 0 && usesPeriodScope;
        verify(header.querySelector("small").textContent === (combined ? `Antigravity · ${period}` : period) &&
          (combined || header.querySelector(".w-scope-client")?.textContent === "Antigravity"), "usage lost client or period");
        verify(!!widget.querySelector("[data-usage-unavailable]") === legacy, "missing usage scope not isolated");
        if (legacy) verify(!widget.querySelector(".w-headline, .w-row, .w-heat"), "legacy scope used fallback data");
      });
      if (!legacy) {
        if (item.target === "magnitude") widgets.forEach((widget) => verify(widget.textContent.includes("≈"), "partial pricing lost its qualifier"));
        if (item.target === "composition") {
          widgets.forEach((widget) => verify(/Gemini/i.test(widget.textContent), "wrong composition client data"));
          verify(widgets[2].querySelector('[data-token-component="cacheWrite"] b')?.textContent === "0" &&
            !widgets[2].querySelector(".w-divider .tone-text-warn"), "zero cache writes shown as billed");
        }
        if (item.target === "trust") verify(!widgets[2].querySelector("[data-widget-provider-quality]") &&
          widgets[2].textContent.includes("gemini-fixture-unpriced") && widgets[2].textContent.includes("80%"), "wrong provider or missing pricing coverage");
        if (item.target === "rhythm") verify(widgets[1].querySelectorAll(".w-heat i").length === 168, "missing selected-client hour buckets");
      }
    }
  }
  return result;
}

async function browserInteraction(item, sessionID) {
  // The interaction may run in a background DevTools target with no paint clock.
  const tick = () => new Promise((resolve) => setTimeout(resolve, 0));
  const qs = (selector) => document.querySelector(selector);
  const until = async (ready) => {
    for (let attempts = 0; attempts < 60; attempts += 1) {
      if (ready()) return true;
      await new Promise((resolve) => setTimeout(resolve, 50));
    }
    return false;
  };
  const { id } = item;
  if (id === "widget-default-en-light") {
    const quota = qs('[data-widget-kind="quota"]');
    const smallAndMedium = () => [...quota.querySelectorAll(".widget-small, .widget-medium")].map((node) => node.textContent).join("\n");
    const largeClients = () => [...quota.querySelectorAll(".widget-large [data-client]")].map((node) => node.dataset.client).join(",");
    const change = async (selector, value) => {
      const picker = qs(selector);
      picker.value = value;
      picker.dispatchEvent(new Event("change", { bubbles: true }));
      await tick();
    };
    const unchanged = smallAndMedium();
    for (const [value, expected] of [["none", "codex"], ["codex", "codex"], ["antigravity", "codex,antigravity"]]) {
      await change("[data-quota-second-client]", value);
      if (smallAndMedium() !== unchanged || largeClients() !== expected) return "second dropdown changed Small/Medium or rendered the wrong Large slots";
    }
    await change("[data-quota-client]", "claude");
    const labels = [...quota.querySelectorAll(".widget-small > header small, .widget-medium > header small")].map((node) => node.textContent);
    if (labels.join(",") !== "Claude,Claude" || largeClients() !== "claude,antigravity") return "primary dropdown did not update all sizes";
  }
  if (item.target === "menubar" && item.query.agy === "never_probed") {
    const button = qs(".popover .refresh");
    const card = () => qs('.quota-client[data-client="antigravity"]');
    const quotaTab = qs('[data-tab="quota"]');
    const activeTab = qs(`[data-tab="${item.query.tab}"]`);
    const idle = () => until(() => button.getAttribute("aria-disabled") !== "true");
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "r", metaKey: true }));
    await tick();
    if (!await idle()) return "keyboard refresh did not settle";
    quotaTab.click();
    await tick();
    if (!card() || card().querySelector(".quota-window-line")) return "keyboard refresh produced a mock active reading or lost the card";
    activeTab.click();
    await tick();
    if (activeTab.getAttribute("aria-selected") !== "true") return "manual refresh did not start from the requested tab";
    button.click();
    await tick();
    if (!await idle()) return "button refresh did not settle";
    quotaTab.click();
    await tick();
    if (!card()?.querySelector('.card-head small[title*="/quota"]')) return "Manual Refresh did not show the mock manual source";
  }
  if (item.target === "settings" && ["reading_off", "write_refused", "managed", "safe_disable", "config_changed", "disable_write_refused"].includes(item.query.agy)) {
    const scenario = item.query.agy;
    const agy = qs('[data-field="agyStatusline"] [role="switch"]');
    const claude = qs('[data-field="quotaStatusline"] [role="switch"]');
    const claudeBefore = claude.getAttribute("aria-checked");
    const readSwitch = qs('[data-field="quotaProbe"] [role="switch"]');
    const outcome = () => qs('[data-field="agyStatusline"] .settings-error').textContent.trim();
    if (scenario === "reading_off") {
      readSwitch.click();
      await tick();
      if (!agy.disabled) return "discovery turned on a dependent Antigravity control";
      const checkboxes = qs('[data-field="quotaClients"]').querySelectorAll("input");
      checkboxes[2].click();
      await tick();
      if (agy.disabled || agy.getAttribute("aria-checked") !== "false") return "selecting Antigravity granted capture";
    }
    if (scenario === "config_changed") {
      readSwitch.click();
      await tick();
      return readSwitch.getAttribute("aria-checked") === "true" && agy.getAttribute("aria-checked") === "true" && outcome().includes("agentdeck doctor")
        ? null : "the parent switch bypassed the changed configuration guard";
    }
    agy.click();
    await tick();
    if (agy.getAttribute("aria-checked") !== String(scenario === "reading_off" || scenario === "write_refused")) return "wrong consent after action";
    if (claude.getAttribute("aria-checked") !== claudeBefore) return "Antigravity action changed Claude consent";
    if (outcome()) return "successful action retained an old error";
    if (scenario === "safe_disable" && !agy.disabled) return "safe disable let a blocked route re-enable capture";
  }
  if (item.openSheet) {
    const unmatchedHint = () => qs("[data-as-summary]")?.textContent.match(/\d+ not applied|\d+ 个未生效/)?.[0];
    const previousUnmatched = unmatchedHint();
    qs('[data-as-client-option="antigravity"]').click();
    const input = qs("[data-as-id]");
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(input, sessionID);
    input.dispatchEvent(new Event("input", { bubbles: true }));
    await tick();
    qs("[data-as-find]").click();
    if (!await until(() => qs("[data-as-result] .as-id")?.textContent === sessionID)) return "complete Antigravity session ID did not resolve";
    qs('[data-as-choice-option="auxiliary"]').click();
    if (!await until(() => [...document.querySelectorAll('[data-as-row][data-matched="true"] .as-id')].some((row) => row.textContent === sessionID))) {
      return "saved Antigravity session override was not applied";
    }
    if (previousUnmatched !== unmatchedHint()) return "applied Antigravity session counted as unmatched";
  }
  if (id === "widget-usage-legacy-en-dark" || id === "widget-rhythm-en-dark") {
    const select = qs("[data-agy-usage-client]");
    const heat = () => [...document.querySelectorAll('[data-widget-kind="rhythm"] .widget-medium .w-heat i')].map((node) => node.className).join(",");
    const before = heat();
    select.value = "all";
    select.dispatchEvent(new Event("change", { bubbles: true }));
    await tick();
    if (qs("[data-usage-unavailable]") || !qs('[data-widget-kind="magnitude"] .w-headline') || !heat()) return "All clients could not render legacy usage scopes";
    if (heat() === before) return "Rhythm did not switch from Antigravity to All clients";
  }
  return null;
}

const hash = (bytes) => createHash("sha256").update(bytes).digest("hex");
const checkOnly = process.argv.includes("--check");
const profile = mkdtempSync(join(tmpdir(), "antigravity-specimens-"));
const chrome = spawn(process.env.CHROME ?? "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  ["--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "--no-first-run",
    "--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding",
    "--disable-background-timer-throttling", "--hide-scrollbars", "about:blank"],
  { stdio: ["ignore", "ignore", "pipe"] });
const closed = once(chrome, "exit");
let socket;
const problems = [];
const captures = {};
const css = "*,*::before,*::after{animation:none!important;transition:none!important;caret-color:transparent!important}.stage-controls,.scan-stage-controls,.stage>label,.hint{display:none!important}";
const expanded = ".popover{height:auto!important;max-height:none!important}.popover .scroll{overflow:visible!important;flex:none!important;padding-bottom:14px}";

try {
  const endpoint = await new Promise((resolve, reject) => {
    let log = "";
    const timeout = setTimeout(() => reject(new Error("Chrome did not open DevTools")), 10000);
    chrome.once("error", (error) => { clearTimeout(timeout); reject(error); });
    chrome.stderr.on("data", (chunk) => {
      log = (log + chunk).slice(-2048);
      const match = log.match(/DevTools listening on (ws:\S+)/);
      if (match) { clearTimeout(timeout); resolve(match[1]); }
    });
  });
  socket = new WebSocket(endpoint);
  await Promise.race([once(socket, "open"), once(socket, "error").then(() => { throw new Error("DevTools connection failed"); })]);
  const pending = new Map();
  let serial = 0;
  socket.addEventListener("message", ({ data }) => {
    const message = JSON.parse(data);
    const callback = pending.get(message.id);
    if (callback) callback(message);
  });
  function send(method, params = {}, sessionId) {
    return new Promise((resolve, reject) => {
      const id = ++serial;
      const timer = setTimeout(() => { pending.delete(id); reject(new Error(`${method} timed out`)); }, 15000);
      pending.set(id, (message) => {
        clearTimeout(timer);
        pending.delete(id);
        if (message.error) reject(new Error(message.error.message));
        else resolve(message.result);
      });
      socket.send(JSON.stringify({ id, method, params, sessionId }));
    });
  }
  if (!checkOnly) mkdirSync(output, { recursive: true });
  const viewport = { width: 1280, height: 1400, deviceScaleFactor: 1, mobile: false };
  async function render(item) {
    const { targetId } = await send("Target.createTarget", { url: "about:blank" });
    const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
    const call = (method, params) => send(method, params, sessionId);
    const evaluate = async (expression) => {
      const { result, exceptionDetails } = await call("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
      if (exceptionDetails) throw new Error(exceptionDetails.exception?.description ?? exceptionDetails.text);
      return result.value;
    };
    try {
      await call("Emulation.setDeviceMetricsOverride", viewport);
      await call("Page.navigate", { url: pathToFileURL(preview).href + "?" + new URLSearchParams(item.query) });
      const firstSelector = item.openSheet ? "[data-as-manage]" : item.selector;
      const ready = await evaluate(`new Promise(resolve=>{const start=Date.now(); const wait=()=>document.querySelector(${JSON.stringify(firstSelector)})?resolve(true):Date.now()-start>5500?resolve(false):setTimeout(wait,40);wait()})`);
      assert(ready, "surface did not render");
      await evaluate(`document.fonts.ready.then(()=>{const style=document.createElement("style");style.textContent=${JSON.stringify(css)};document.head.append(style);return true})`);
      if (item.openSheet) await evaluate('document.querySelector("[data-as-manage]").click(); new Promise(done=>setTimeout(done,0,true))');
      if (item.disableStatusline) {
        await evaluate('document.querySelector("[data-field=agyStatusline] [role=switch]").click(); new Promise(done=>setTimeout(done,0,true))');
      }
      const issues = await evaluate(`(${browserChecks})(${JSON.stringify(item)},${JSON.stringify(vendorKeys)},${JSON.stringify(AGY_FIXTURE_SESSION_ID)})`);
      assert(issues.length === 0, [...new Set(issues)].join("; "));
      if (item.target === "cli") {
        const printed = await evaluate(`Object.fromEntries([...document.querySelectorAll(".terminal")].map(t=>[t.dataset.format,Object.fromEntries([...t.querySelectorAll("[data-stream]")].map(n=>[n.dataset.stream,n.textContent]))]))`);
        for (const [format, streams] of Object.entries(printed)) {
          assert.equal(streams.stdout, AGY_CLI[item.query.agyCli][format].stdout);
          assert.equal(streams.stderr, AGY_CLI[item.query.agyCli][format].stderr);
        }
      }
      if (item.contrast) {
        await evaluate(axe + "\ntrue");
        const violations = await evaluate(`axe.run(document.querySelector(${JSON.stringify(item.selector)}),{runOnly:["color-contrast"],resultTypes:["violations"]}).then(r=>r.violations.flatMap(v=>v.nodes.map(n=>n.target.join(" ")+": "+(n.any[0]?.message??v.id))))`);
        assert(violations.length === 0, `${violations.length} contrast violations. ${violations.slice(0, 2).join("; ")}`);
      }
      if (item.shot && !checkOnly) {
        await call("Page.bringToFront");
        const clip = await evaluate(`(()=>{if(${item.target === "menubar"}){const s=document.createElement("style");s.textContent=${JSON.stringify(expanded)};document.head.append(s)}
          const r=document.querySelector(${JSON.stringify(item.selector)}).getBoundingClientRect();
          return {x:Math.floor(r.left+scrollX),y:Math.floor(r.top+scrollY),width:Math.ceil(r.width),height:Math.ceil(r.height),scale:1}})()`);
        const captureBeyondViewport = clip.x + clip.width > viewport.width || clip.y + clip.height > viewport.height;
        const { data } = await call("Page.captureScreenshot", { format: "png", clip, captureBeyondViewport });
        const bytes = paletted(Buffer.from(data, "base64"));
        const file = item.id + ".png";
        writeFileSync(join(output, file), bytes);
        captures[file] = hash(bytes);
      }
      const interaction = await evaluate(`(${browserInteraction})(${JSON.stringify(item)},${JSON.stringify(AGY_FIXTURE_SESSION_ID)})`);
      assert(interaction === null, interaction);
    } finally {
      await send("Target.closeTarget", { targetId });
    }
  }
  const queue = [...cases];
  // Keep screenshots in one foreground target at a time. Checks can use background targets.
  await Promise.all(Array.from({ length: checkOnly ? 4 : 1 }, async () => {
    for (let item = queue.shift(); item; item = queue.shift()) {
      try { await render(item); } catch (error) { problems.push(`${item.id}: ${error.message}`); }
    }
  }));
} finally {
  socket?.close();
  if (chrome.pid) { chrome.kill(); await closed; }
  rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
}
if (problems.length) {
  console.error(problems.join("\n"));
  process.exit(1);
}

const files = execFileSync("git", ["ls-files", "-z", "--cached", "--others", "--exclude-standard", "--",
  "prototype/src", "prototype/tools", "prototype/public", "prototype/index.html", "prototype/vite.config.js",
  "prototype/package.json", "prototype/package-lock.json", "prototype/README.md"], { cwd: repo })
  .toString().split("\0").filter(Boolean).sort();
const sources = Object.fromEntries(files.map((path) => [path, hash(readFileSync(join(repo, path)))]));
const transcript = agyTranscripts();
const manifestCases = cases.map(({ id, target, query, contrast, shot, openSheet, disableStatusline }) => ({
  id, target, query, contrast, ...(openSheet && { openSheet }), ...(disableStatusline && { disableStatusline }), file: shot ? id + ".png" : null,
}));
if (!checkOnly) {
  writeFileSync(join(output, "cli-transcripts.txt"), transcript);
  captures["cli-transcripts.txt"] = hash(transcript);
  writeFileSync(join(output, "manifest.json"), JSON.stringify({
    schema_version: 1,
    fixture: "antigravity-support",
    sources,
    cases: manifestCases,
    files: Object.fromEntries(Object.entries(captures).sort()),
  }, null, 2) + "\n");
}
const manifest = readFileSync(join(output, "manifest.json"));
const recorded = JSON.parse(manifest);
assert.deepEqual(recorded.sources, sources);
assert.deepEqual(recorded.cases, manifestCases);
assert.deepEqual(Object.keys(recorded.files).sort(), ["cli-transcripts.txt", ...manifestCases.flatMap(({ file }) => file ? [file] : [])].sort());
assert.deepEqual(readdirSync(output).sort(), ["manifest.json", ...Object.keys(recorded.files)].sort());
for (const [file, sha] of Object.entries(recorded.files)) assert.equal(hash(readFileSync(join(output, file))), sha, file);
assert.equal(recorded.files["cli-transcripts.txt"], hash(transcript));
console.log(`${cases.length} browser cases passed. ${Object.keys(recorded.files).length} artifacts verified.`);
console.log(`manifest.json SHA-256 ${hash(manifest)}`);
