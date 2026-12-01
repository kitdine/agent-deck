import assert from "node:assert/strict";
import test from "node:test";
import { catalogs } from "./i18n.js";
import { modelMoneyStatus, moneyStatus, moneyText } from "./money.js";

for (const [status, expected] of [["exact", "$19.58"], ["partial", "≈$19.58"], ["none", "—"]]) {
  test(`${status} amount`, () => {
    assert.equal(moneyText(19.58, status, "zh"), expected);
    assert.equal(moneyText(19.58, status, "en"), expected);
  });
}

test("a known zero is not an absent amount", () => {
  assert.equal(moneyText(0, "exact", "zh"), "$0.00");
  assert.equal(moneyText(null, "exact", "zh"), "—");
});

test("one client without amounts leaves the other approximate", () => {
  assert.deepEqual(["all", "codex", "claude"].map((client) => moneyStatus("split", client)), ["partial", "none", "partial"]);
  assert.equal(modelMoneyStatus("split", { model: "gpt-5.5", client: "codex" }), "none");
});

test("panel copy names no pricing basis", () => {
  const strings = [];
  const walk = (node) => {
    if (typeof node === "string") strings.push(node);
    else if (Array.isArray(node)) node.forEach(walk);
    else if (node && typeof node === "object") Object.values(node).forEach(walk);
  };
  for (const lang of ["zh", "en"]) walk(catalogs[lang]);
  assert.deepEqual(
    strings.filter((text) => /等价|参考|已知 ?API|金额不可用|API equivalent|API reference|Known API|Cost unavailable/i.test(text)),
    [],
  );
});
