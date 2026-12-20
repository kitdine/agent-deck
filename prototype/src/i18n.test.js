import assert from "node:assert/strict";
import test from "node:test";
import { readFileSync } from "node:fs";
import { catalogs, formatHourWindow } from "./i18n.js";

// Independent strings from the native hour().minute() contract, including rollover.
for (const [lang, hour, expected] of [
  ["en", 0, "12:00\u202fAM–1:00\u202fAM"],
  ["en", 11, "11:00\u202fAM–12:00\u202fPM"],
  ["en", 15, "3:00\u202fPM–4:00\u202fPM"],
  ["en", 22, "10:00\u202fPM–11:00\u202fPM"],
  ["en", 23, "11:00\u202fPM–12:00\u202fAM"],
  ["zh", 0, "00:00–01:00"],
  ["zh", 15, "15:00–16:00"],
  ["zh", 23, "23:00–00:00"],
]) {
  test(`${lang} one-hour window at ${hour}`, () => {
    assert.equal(formatHourWindow(hour, lang), expected);
  });
}

test("Provider credential health checks use the localized provider term", () => {
  assert.equal(catalogs.zh.status.checks.provider_credential_key, "服务商凭据密钥");
  assert.equal(catalogs.zh.status.checks.provider_credential_authentication, "服务商凭据解密");
  assert.equal(catalogs.en.status.checks.provider_credential_key, "Provider credential key");
  assert.equal(catalogs.en.status.checks.provider_credential_authentication, "Provider credential decryption");
});

test("Provider picker owns the list and confirmation labels in both languages", () => {
  for (const [lang, expected] of [
    ["zh", ["服务商", "当前", "切换到"]],
    ["en", ["Providers", "Current", "Switch to"]],
  ]) {
    const { providers, confirmCurrent, switchTo } = catalogs[lang].picker;
    assert.deepEqual([providers, confirmCurrent, switchTo], expected);
    assert.equal(catalogs[lang].footer, undefined);
  }
});

// English takes a singular for one; Chinese reads the same at one and two.
const countCopy = [
  [(d) => d.money.partial, "1 call is not in this amount", "2 calls are not in this amount"],
  [(d) => d.status.healthPassed, "1 check passed", "2 checks passed"],
  [(d) => d.status.schemaSignalHookDropped, "1 Hook delivery was dropped while this AgentDeck could not open its database",
    "2 Hook deliveries were dropped while this AgentDeck could not open its database"],
  [(d) => d.rhythm.days, "1 day", "2 days"],
  [(d) => (n) => d.breakdown.panel.hintCalls(String(n), n), "1 call", "2 calls"],
  [(d) => d.picker.targets, "1 target", "2 targets"],
];
test("a count of one reads in the singular", () => {
  for (const [pick, one, two] of countCopy) {
    assert.equal(pick(catalogs.en)(1), one);
    assert.equal(pick(catalogs.en)(2), two);
    assert.equal(pick(catalogs.zh)(1), pick(catalogs.zh)(2).replace("2", "1"));
  }
  assert.deepEqual(catalogs.en.heroOne, { events: "call", sessions: "session", projects: "project" });
  assert.equal(catalogs.en.sessions.toolCallOne, "Tool call");
  assert.deepEqual(catalogs.zh.heroOne, catalogs.zh.hero);
  assert.equal(catalogs.zh.sessions.toolCallOne, catalogs.zh.sessions.toolCalls);
});

// Where a count is followed by its noun, the component has to choose the singular.
test("every count phrase in the components chooses the singular", () => {
  let sites = 0;
  for (const name of ["Popover.jsx", "Widgets.jsx"]) {
    for (const line of readFileSync(new URL(name, import.meta.url), "utf8").split("\n")) {
      // Chip and tile headings sit apart from their number.
      if (/label: dict\.hero\./.test(line)) continue;
      if (/dict\.hero[\[.]|\)\.sessions\}|\)\[key\]|\)\.events\}/.test(line)) { sites += 1; assert.match(line, /heroOne/, `${name}: ${line.trim()}`); }
      if (/dict\.sessions\.toolCalls\b/.test(line)) { sites += 1; assert.match(line, /toolCallOne/, `${name}: ${line.trim()}`); }
    }
  }
  assert.ok(sites >= 6, `only ${sites} sites found`);
});
