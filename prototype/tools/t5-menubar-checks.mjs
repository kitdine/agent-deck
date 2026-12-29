import assert from "node:assert/strict";
import { catalogs } from "../src/i18n.js";

function layoutInPage() {
  const popover = document.querySelector(".popover");
  const footer = popover.querySelector(".health-footer");
  const health = footer.querySelector(".health-entry");
  const panelBox = popover.getBoundingClientRect();
  const footerBox = footer.getBoundingClientRect();
  const healthBox = health.getBoundingClientRect();
  const confirm = popover.querySelector("[data-picker-confirmation]");
  const comparison = confirm?.querySelector(".psp-comparison");
  const credential = confirm?.querySelector(".psp-details");
  const within = (node, container) => {
    const range = document.createRange();
    range.selectNodeContents(node);
    const text = range.getBoundingClientRect();
    const box = container.getBoundingClientRect();
    return text.left >= box.left - 1 && text.right <= box.right + 1 && text.bottom <= panelBox.bottom;
  };
  const quota = popover.querySelector('.quota-client[data-client="antigravity"]');
  const flash = [...(quota?.querySelectorAll(".quota-window-line") ?? [])]
    .find((line) => line.textContent.includes("Gemini Flash"));
  const readout = flash?.querySelector(".quota-window-values strong");
  const readoutBox = readout?.getBoundingClientRect();
  const scrollBox = popover.querySelector(".scroll")?.getBoundingClientRect();
  const retry = popover.querySelector("header button.refresh.failed");

  return {
    width: panelBox.width,
    language: document.documentElement.lang,
    theme: document.documentElement.dataset.theme,
    legacy: !!document.querySelector(".popover.narrow, [data-provider-summary], .stage-controls [data-value='280']"),
    healthAtRight: healthBox.width > 0 && Math.abs(healthBox.right - footerBox.right) < 1 &&
      Math.abs(footerBox.bottom - panelBox.bottom) <= 2,
    onlyHealth: footer.children.length === 1,
    healthOpen: health.getAttribute("aria-expanded") === "true" && !!popover.querySelector(".detail-head"),
    healthAttention: !!health.querySelector("i"),
    retry: retry && !retry.disabled ? retry.textContent.trim() : null,
    quotaReadable: readout?.textContent === "82%" && within(readout, quota) &&
      readoutBox.top >= scrollBox.top && readoutBox.bottom <= scrollBox.bottom,
    quotaText: quota?.textContent,
    quotaLayout: readout && {
      value: readout.textContent,
      row: flash.getBoundingClientRect().toJSON(),
      readout: readoutBox.toJSON(),
      scroll: scrollBox.toJSON(),
    },
    comparisonLabels: [...(comparison?.querySelectorAll("small") ?? [])].map((label) => label.textContent),
    providerList: popover.querySelector(".psp-list")?.getAttribute("aria-label"),
    confirmButton: confirm?.querySelector(".psp-primary")?.textContent,
    longNamesFit: !!comparison && !!credential &&
      comparison.textContent.includes("international-support-gateway".repeat(3)) &&
      credential.textContent.includes("SharedWorkspaceCredential".repeat(3)) &&
      within(comparison, comparison) && within(credential, credential),
  };
}

export async function verifyT5(run, item) {
  const locale = catalogs[item.q.lang ?? "zh"];
  const layout = await run(`(${layoutInPage.toString()})()`);
  assert.equal(layout.width, 420, "popover width");
  assert.equal(layout.language, item.q.lang === "en" ? "en" : "zh-Hans", "language");
  assert.equal(layout.theme, item.q.theme ?? "dark", "theme");
  assert.equal(layout.legacy, false, "legacy width or Provider summary is still exposed");
  assert.ok(layout.onlyHealth, "footer contains more than Health");
  if (item.id.startsWith("t5-picker-")) {
    assert.deepEqual(layout.comparisonLabels, [locale.picker.confirmCurrent, locale.picker.switchTo]);
    assert.equal(layout.providerList, locale.picker.providers);
    assert.equal(layout.confirmButton, locale.picker.confirm);
    assert.ok(layout.longNamesFit, "Provider or credential name is missing or clipped");
    return;
  }
  assert.ok(layout.healthAtRight, "Health moved away from the bottom trailing edge");
  if (item.id.startsWith("t5-agy-")) {
    assert.ok(layout.quotaReadable,
      `Antigravity readout is missing or clipped: ${layout.quotaText ?? "no card"} (${JSON.stringify(layout.quotaLayout)})`);
  }
  if (item.id === "t5-health-en-light") assert.ok(layout.healthOpen, "Health detail did not open");
  if (item.id === "t5-main-zh-dark") assert.ok(layout.healthAttention, "Health attention marker is missing");
  if (item.id === "t5-refresh-en-dark") assert.equal(layout.retry, locale.retry);
}
