// node tools/menubar-specimens.mjs --source-health [--check]
import { HEALTH_RECOVERY } from "../src/healthRecovery.js";
import { catalogs } from "../src/i18n.js";

export const shelf = "versioned-client-adapters";
export const cases = ["sourceFormat", "sourceMixed", "sourceFallback"].flatMap(health =>
  ["zh", "en"].flatMap(lang => ["light", "dark"].map(theme => ({
    id: [health, lang, theme].join("-"), frame: "window",
    q: { health, lang, theme, width: 420, tab: "usage" },
  }))),
);

export async function verify(run, { q }) {
  const dict = catalogs[q.lang].status;
  const groups = HEALTH_RECOVERY[q.health].checks.filter(c => c.name === "source")
    .map(c => [dict.checks.source, String(c.count), dict.checkStatus.warning, ...Object.values(dict.healthNamedDetails.source(c))]);
  await run(`(${inspect.toString()})(${JSON.stringify(groups)})`);
}

async function inspect(groups) {
  const el = selector => document.querySelector(selector);
  const assert = (ok, why) => { if (!ok) throw Error(why); };
  const start = Date.now();
  while (!el(".popover .health-entry")) {
    assert(Date.now() - start < 10000, "missing popover");
    await new Promise(resolve => setTimeout(resolve, 40));
  }
  await document.fonts.ready;
  assert(el(".popover").offsetWidth === 420 && !el("[data-provider-summary]")?.offsetWidth, "T5 layout");
  assert(el(".health-entry.has-warn i") && !el(".notice"), "warning dot only");
  el(".health-entry").click();
  await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  const rows = [...document.querySelectorAll('[data-health-code="source_unreadable"]')];
  assert(rows.length === groups.length && el(".health-fold") && !el(".health-copy-action"), "grouping or actions");
  let bottom = el(".detail-head").getBoundingClientRect().bottom;
  for (const [index, row] of rows.entries()) {
    const rect = row.getBoundingClientRect();
    assert(rect.top >= bottom - 1 && rect.bottom <= el(".health-entry").getBoundingClientRect().top, "row overlap");
    bottom = rect.bottom;
    const cells = [...row.querySelectorAll(".health-check-name b,.health-check-count,strong,.row-detail p")];
    assert(JSON.stringify(cells.map(n => n.textContent)) === JSON.stringify(groups[index]), "row copy");
    for (const cell of cells) {
      const r = cell.getBoundingClientRect();
      assert(r.left >= rect.left && r.right <= rect.right && r.bottom <= rect.bottom &&
        cell.scrollWidth <= cell.clientWidth + 1 && cell.scrollHeight <= cell.clientHeight + 1, "clipped " + cell.textContent);
    }
  }
}
