import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
import { buildSync } from "esbuild";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { catalogs, formatTokens } from "./i18n.js";
import { WIDGET_CASES } from "./opencodeWidgetCases.js";
import { reconciliationCounts, reconciliationSpoken } from "./widgetUsageCopy.js";

const { outputFiles: [bundle] } = buildSync({
  stdin: { contents: 'export * from "./OpenCodeSpecimens.jsx"; export * from "./Widgets.jsx";', resolveDir: fileURLToPath(new URL(".", import.meta.url)), loader: "js" },
  bundle: true, platform: "node", format: "cjs", external: ["react", "react/*", "react-dom", "react-dom/*"], jsx: "automatic",
  loader: { ".css": "empty", ".png": "empty", ".svg": "empty" }, logLevel: "error", write: false,
});
const shared = { exports: {} };
globalThis.window = { location: { search: "" } };
new Function("require", "module", "exports", bundle.text)(createRequire(import.meta.url), shared, shared.exports);
const { Composition, Magnitude, OpenCodeSpecimens, WidgetReadabilityContext, WidgetUsageStateContext } = shared.exports;

const card = (id, lang) => {
  globalThis.window.location.search = `?surface=widget-cards&oc=current&lang=${lang}&card=${id}`;
  return renderToStaticMarkup(createElement(OpenCodeSpecimens));
};
const words = (html) => html.replaceAll(/<[^>]+>/g, "\n").split("\n").map((part) => part.trim()).filter(Boolean);
// 隐藏文字前后读出来的内容。
function around(html) {
  const parts = html.split(/<span class="visually-hidden" data-rd-spoken-counts="true">([^<]*)<\/span>/);
  return { spoken: parts.filter((_, index) => index % 2), before: words(parts[0]), after: words(parts.at(-1)) };
}

test("small and medium speak the reconciliation once, right after the reading or the reason", () => {
  const noPeriod = { zh: "所选时段没有数据项", en: "No entry for this period" };
  let checked = 0;
  for (const { id, kind, size, state, unavailable, specimen } of WIDGET_CASES.filter((item) => item.kind !== "comparison" && item.state.reconciliation)) {
    for (const lang of ["zh", "en"]) {
      const html = card(id, lang);
      const sentence = reconciliationSpoken(state.reconciliation, lang);
      const { spoken, before } = around(html);
      const where = `${id} ${lang}`;
      assert.ok(!html.match(/<article[^>]*>/)[0].includes(sentence), `${where}: the card's name`);
      if (size === "large" || (kind !== "magnitude" && kind !== "composition")) {
        assert.deepEqual(spoken, [], where);
        continue;
      }
      assert.deepEqual(spoken, [sentence], where);
      if (unavailable) assert.equal(before.at(-1), noPeriod[lang], where);
      else if (kind === "magnitude") assert.equal(before.at(-1), formatTokens(specimen().views["30d"].totals.tokens), where);
      else {
        assert.match(before.at(-1), /%$/, where);
        assert.ok(!html.split("data-rd-spoken-counts")[1].includes("w-row"), `${where}: after the last row`);
      }
      checked += 1;
    }
  }
  assert.equal(checked, 12);
});

const specimenOf = (id) => WIDGET_CASES.find((item) => item.id === id).specimen();
const COUNTS = { unavailable: 1, pending: 1, overBudget: true };
const draw = (Card, size, lang, usageState, specimen) => around(renderToStaticMarkup(createElement(WidgetReadabilityContext.Provider, { value: { exactFill: true } },
  createElement(WidgetUsageStateContext.Provider, { value: usageState }, createElement(Card, { size, lang, usageClient: "opencode", specimen })))));

test("a small card with a reading ends it with the reconciliation, before its sessions and trend", () => {
  const specimen = () => specimenOf("magnitude-small-opencode-5m");
  const state = { reconciliation: COUNTS, sessions: { scope: null, count: 1 } };
  for (const lang of ["zh", "en"]) {
    const render = (Card, usageState) => draw(Card, "small", lang, usageState, specimen());
    const { usageState, ofTokens } = catalogs[lang].widgets;
    const magnitude = render(Magnitude, state);
    assert.deepEqual(magnitude.spoken, [reconciliationSpoken(state.reconciliation, lang)]);
    assert.ok(magnitude.before.at(-1).endsWith(usageState.allUsage), magnitude.before.join("|"));
    assert.equal(magnitude.after[0], usageState.sessionsOnly("1"));
    const composition = render(Composition, state);
    const view = specimen().views.today;
    assert.equal(composition.before.at(-1), ofTokens(formatTokens(view.models[0].tokens), formatTokens(view.totals.tokens)));
    assert.equal(composition.spoken.length, 1);
    for (const Card of [Magnitude, Composition]) assert.deepEqual(render(Card, { reconciliation: { unavailable: 0, pending: 0 } }).spoken, []);
  }
});

test("an idle composition speaks the reconciliation after its one line, and large only draws it", () => {
  const specimen = specimenOf("composition-small-claude-calls-only-5m");
  for (const lang of ["zh", "en"]) {
    const sentence = reconciliationSpoken(COUNTS, lang);
    const { callsWithoutTokens } = catalogs[lang].widgets.usageState;
    for (const size of ["small", "medium"]) {
      const { spoken, before } = draw(Composition, size, lang, { reconciliation: COUNTS }, specimen);
      assert.deepEqual([spoken, before.at(-1)], [[sentence], callsWithoutTokens], `${size} ${lang}`);
    }
    const large = draw(Composition, "large", lang, { reconciliation: COUNTS }, specimen);
    assert.deepEqual(large.spoken, []);
    assert.ok(large.before.includes(reconciliationCounts(COUNTS, lang)), large.before.join("|"));
  }
});

test("each client subtotal of the large composition says whether its own amount is partial", () => {
  for (const lang of ["zh", "en"]) {
    const text = words(card("composition-large-all-four-clients-5m", lang));
    const title = text.indexOf(catalogs[lang].breakdown.subtotals);
    assert.deepEqual(text.slice(title + 1, title + 9), ["Codex", "≈$125", "Claude", "$26.90", "Antigravity", "≈$25.76", "OpenCode", "—"], lang);
  }
});
