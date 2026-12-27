// Preserve the archived IDs and width query values for legacy-link coverage.
const panelWidth = 420;
const sample = (usageRound, lang, width, theme, count, partial = false, failed = false) => ({
  id: [usageRound, lang, width, theme].join("-"), frame: "window",
  q: { usageRound, lang, width, theme, tab: "usage" }, panelWidth, count, partial, failed,
});

export const cases = [
  sample("complete", "zh", 420, "dark", 3),
  sample("complete", "en", 280, "light", 3),
  sample("one", "en", 420, "dark", 1),
  sample("large", "zh", 280, "light", 1234567890),
  sample("partial", "zh", 280, "dark", 3, true),
  sample("partial", "en", 420, "light", 3, true),
  sample("sessionFailed", "zh", 420, "light", 3, false, true),
  sample("bothIssues", "en", 280, "dark", 3, true, true),
  sample("usageFailed", "zh", 280, "dark", null, false, true),
  sample("running", "en", 420, "light", null),
  sample("zero", "zh", 420, "dark", null),
  sample("restored", "zh", 280, "light", null),
];

export async function verify(run, item, check) {
  await run(`(${inPage.toString()})(${JSON.stringify(item)}, ${check})`);
}

// Runs in a private Chrome profile against the single-file build.
async function inPage({ q, panelWidth, count, partial, failed }, check) {
  const el = (selector) => document.querySelector(selector);
  const assert = (value, name) => { if (!value) throw Error(name); };
  const settle = () => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  const start = Date.now();
  while (!el(".popover .usage-round-status")) {
    if (Date.now() - start > 10000) throw Error("usage round not mounted");
    await new Promise(resolve => setTimeout(resolve, 40));
  }
  await document.fonts.ready;
  await settle();
  const zh = q.lang === "zh";
  function expect(n, limited = false, failure = false) {
    const panel = el(".popover").getBoundingClientRect();
    assert(Math.abs(panel.width - panelWidth) <= 1, "panel width");
    const note = el("[data-usage-notice]");
    const live = document.querySelectorAll(".usage-round-status [role=status]");
    assert(live.length === 1 && live[0].ariaLive === "polite" && live[0].ariaAtomic === "true", "live region");
    assert(Boolean(el("[data-serving-retry]")) === failure, "retained failure action");
    assert(Boolean(note) === (n !== null), "notice visibility");
    if (!note) return;
    assert(live[0].contains(note) && !note.querySelector("a,button,[tabindex]"), "reading order or focus");
    const number = n.toLocaleString(zh ? "zh-CN" : "en-US");
    const scope = zh ? "本轮用量扫描 · 所有客户端合计" : "This usage scan · All clients combined";
    const result = zh ? `跳过了 ${number} 条格式损坏的记录` : `Skipped ${number} malformed ${n === 1 ? "record" : "records"}`;
    const detail = zh ? "部分来源未能读取，仅统计本轮已返回的记录。" : "Some sources couldn’t be read. Only reported counts are included.";
    assert(note.textContent === scope + result + (limited ? detail : ""), "scope/count/coverage");
    const rect = note.getBoundingClientRect();
    assert(rect.left >= panel.left && rect.right <= panel.right &&
      rect.top >= panel.top && rect.bottom <= el(".clients").getBoundingClientRect().top && rect.height > 0, "notice bounds");
    for (const child of [note, ...note.querySelectorAll("div,strong")]) {
      assert(child.scrollWidth <= child.clientWidth + 1 && child.scrollHeight <= child.clientHeight + 1, "text clipped");
    }
    assert(el(".popover .scroll").clientHeight > 0, "body not accessible");
  }
  expect(count, partial, failed);
  if (!check) return;
  const click = async selector => { el(selector).click(); await settle(); };
  const pick = async key => {
    const select = el("[data-usage-stage] select");
    select.value = key;
    select.dispatchEvent(new Event("change", { bubbles: true }));
    await settle();
  };
  if (failed) {
    await click("[data-serving-retry]");
    expect(null);
  }
  if (q.usageRound === "restored") {
    await click("[data-round-finish]");
    expect(3);
  }
  if (q.usageRound !== "complete") return;
  await click(".clients button:nth-child(2)");
  await click(".periods button:nth-child(2)");
  assert(el(".clients button:nth-child(2)").ariaSelected === "true" &&
    el(".periods button:nth-child(2)").ariaSelected === "true", "filter not changed");
  expect(3);
  await click("[data-round-cli]");
  expect(3);
  await click("[data-round-start]");
  expect(null);
  await click("[data-round-late]");
  expect(null);
  await pick("zero");
  expect(null);
  await click("[data-round-cli]");
  expect(null);
  await click("[data-round-finish]");
  expect(3);
  await pick("one");
  expect(1);
  for (const key of ["missing", "invalid", "unknown", "unlinked", "cancelled", "sessionOnly", "restored"]) {
    await click("[data-round-finish]");
    expect(3);
    await pick(key);
    expect(null);
  }
  await click("[data-round-finish]");
  document.dispatchEvent(new KeyboardEvent("keydown", {key:"r", metaKey:true, bubbles:true}));
  await settle();
  expect(null);
  await pick("partial");
  expect(3, true);
}
