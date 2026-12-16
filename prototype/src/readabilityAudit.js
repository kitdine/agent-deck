// macos-widget-readability：对照板的页面内检查。量的是浏览器实际渲染出的字号、几何与颜色。
// 在页面里用 ?rdAudit=1 看结果，或由 tools/widget-readability.mjs 驱动 Chrome 收集。
// 这些是网页原型的数值，不代替原生画布与真实宿主的验收。
import { contrastRatio } from "./readability.js";

const TARGET = 11;

function parseColor(text) {
  if (!text || text === "transparent") return [0, 0, 0, 0];
  let match = text.match(/^rgba?\(([^)]+)\)$/);
  if (match) {
    const parts = match[1].split(/[,\s/]+/).filter(Boolean).map(Number);
    return [parts[0], parts[1], parts[2], parts.length > 3 ? parts[3] : 1];
  }
  match = text.match(/^color\(srgb ([^)]+)\)$/);
  if (match) {
    const [channels, alpha] = match[1].split("/").map((part) => part.trim());
    const [red, green, blue] = channels.split(/\s+/).map((value) => Math.round(Number(value) * 255));
    return [red, green, blue, alpha === undefined ? 1 : Number(alpha)];
  }
  return [0, 0, 0, 0];
}

const over = (top, bottom) => {
  const alpha = top[3];
  return [0, 1, 2].map((index) => Math.round(top[index] * alpha + bottom[index] * (1 - alpha)));
};

// 元素背后实际看到的颜色：从卡片往里逐层叠加半透明底色。
function backdrop(node, card) {
  const layers = [];
  for (let current = node; current && current !== card.parentElement; current = current.parentElement) {
    layers.push(parseColor(getComputedStyle(current).backgroundColor));
  }
  return layers.reverse().reduce((color, layer) => over(layer, color), [255, 255, 255]);
}

const round = (value, digits = 2) => Number(value.toFixed(digits));

function textRuns(card) {
  const walker = document.createTreeWalker(card, NodeFilter.SHOW_TEXT);
  const runs = [];
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const text = node.textContent.trim();
    if (!text) continue;
    const parent = node.parentElement;
    const style = getComputedStyle(parent);
    if (style.display === "none" || style.visibility === "hidden") continue;
    const range = document.createRange();
    range.selectNodeContents(node);
    const rect = range.getBoundingClientRect();
    if (rect.width === 0 || rect.height === 0) continue;
    runs.push({ text, size: Number.parseFloat(style.fontSize), rect, parent });
  }
  return runs;
}

function auditCard(card, variant, id) {
  const bounds = card.getBoundingClientRect();
  const runs = textRuns(card);
  const text = (node) => node?.innerText.replace(/\s+/g, " ").trim() ?? "";
  const visible = (node) => {
    const box = node.getBoundingClientRect();
    return box.width > 0 && box.height > 0 && getComputedStyle(node).visibility === "visible"
      && box.top >= bounds.top && box.bottom <= bounds.bottom
      && box.left >= bounds.left && box.right <= bounds.right
      && node.scrollWidth <= node.clientWidth + 1;
  };
  const sizes = runs.map((run) => run.size);
  const below = new Map();
  for (const run of runs) {
    if (run.size >= TARGET) continue;
    const list = below.get(run.size) ?? [];
    if (list.length < 4 && !list.includes(run.text)) list.push(run.text.slice(0, 24));
    below.set(run.size, list);
  }
  // 出框：文字的实际位置超出卡片。
  const outside = runs
    .filter((run) => run.rect.left < bounds.left - 0.5 || run.rect.right > bounds.right + 0.5 || run.rect.top < bounds.top - 0.5 || run.rect.bottom > bounds.bottom + 0.5)
    .map((run) => run.text.slice(0, 24));
  // 被裁：内容比盒子大而盒子不让它露出来。省略号截断单列，完整文字须在 title 或无障碍名称里。
  const clipped = [];
  const truncated = [];
  for (const node of card.querySelectorAll("*")) {
    const style = getComputedStyle(node);
    const hidesX = style.overflowX !== "visible";
    const hidesY = style.overflowY !== "visible";
    if (hidesX && node.scrollWidth > node.clientWidth + 1) {
      const whole = node.textContent.trim();
      const named = node.title || node.querySelector("[title]")?.title || node.closest("[title]")?.title || node.closest("[aria-label]")?.getAttribute("aria-label") || "";
      const entry = { text: whole.slice(0, 24), full: named.includes(whole) || [...node.querySelectorAll("[title]")].some((child) => child.scrollWidth <= child.clientWidth + 1 || child.title.includes(child.textContent.trim())) };
      (style.textOverflow === "ellipsis" ? truncated : clipped).push(entry);
    }
    if (hidesY && node.scrollHeight > node.clientHeight + 1) {
      clipped.push({ text: node.classList.contains("widget") ? `card overflows by ${node.scrollHeight - node.clientHeight}px` : `cropped vertically: ${node.textContent.trim().slice(0, 24)}`, full: false });
    }
  }
  // 对比卡的格子：文字比格子宽就会压到相邻列。
  for (const cell of card.querySelectorAll(".rd-c-row > div, .rd-c-head > span")) {
    if (cell.scrollWidth > cell.clientWidth + 1) clipped.push({ text: `cell overflows: ${cell.textContent.trim().slice(0, 24)}`, full: false });
  }
  const body = card.querySelector(".widget-body");
  if (body && body.scrollHeight > body.clientHeight + 1) clipped.push({ text: `body overflows by ${body.scrollHeight - body.clientHeight}px`, full: false });

  const tracks = [];
  for (const track of card.querySelectorAll("[data-rd-track]")) {
    const clip = track.querySelector(".rd-track-clip");
    const fill = clip.querySelector("i");
    const style = getComputedStyle(clip);
    const known = track.dataset.known === "true";
    const value = known ? Number(track.dataset.value) : null;
    const width = clip.getBoundingClientRect().width;
    const fillWidth = fill ? fill.getBoundingClientRect().width : 0;
    const behind = backdrop(track.parentElement, card);
    const face = known ? over(parseColor(style.backgroundColor), behind) : behind;
    const edgeText = known ? style.boxShadow : style.borderTopColor;
    const edge = over(parseColor((edgeText.match(/(rgba?\([^)]+\)|color\(srgb [^)]+\))/) ?? [""])[0]), behind);
    tracks.push({
      kind: "candidate", value, width: round(width), height: round(track.getBoundingClientRect().height, 1),
      fill: round(fillWidth, 3), expected: value == null ? 0 : round((Math.min(100, value) / 100) * width, 3),
      tick: !!track.querySelector("[data-rd-tick]"),
      edgeVsBackdrop: round(contrastRatio(edge, behind)),
      fillVsFace: fill ? round(contrastRatio(over(parseColor(getComputedStyle(fill).backgroundColor), face), face)) : null,
    });
  }
  for (const track of card.querySelectorAll(".w-track")) {
    const fill = track.querySelector("i");
    const behind = backdrop(track.parentElement, card);
    const face = over(parseColor(getComputedStyle(track).backgroundColor), behind);
    const width = track.getBoundingClientRect().width;
    const declared = fill ? Number.parseFloat(fill.style.width) : null;
    tracks.push({
      kind: "current", value: declared, width: round(width), height: round(track.getBoundingClientRect().height, 1),
      fill: fill ? round(fill.getBoundingClientRect().width, 3) : 0, expected: declared == null ? 0 : round((declared / 100) * width, 3),
      tick: false,
      edgeVsBackdrop: round(contrastRatio(face, behind)),
      fillVsFace: fill ? round(contrastRatio(over(parseColor(getComputedStyle(fill).backgroundColor), face), face)) : null,
    });
  }

  const percents = [...card.querySelectorAll("[data-rd-percent]")].map((node) => ({
    text: node.textContent.trim(), value: node.dataset.value === "" ? null : Number(node.dataset.value),
    known: node.dataset.known === "true", roundsToZero: node.dataset.roundsZero === "true", label: node.getAttribute("aria-label"),
    visible: visible(node), hintVisible: !!node.querySelector(".rd-gt0") && visible(node.querySelector(".rd-gt0")),
    coverage: node.hasAttribute("data-coverage") || !!node.closest(".rd-c-coverage"),
  }));
  const order = card.querySelector("[data-rd-xl-order]");
  const footer = card.querySelector("footer");
  const windowKeys = [...card.querySelectorAll("[data-window-key]")].map((node) => node.dataset.windowKey);
  const clients = [...card.querySelectorAll(".rd-q-block, .w-quota-client")].map((node) => node.dataset.client);
  const kindTitle = card.querySelector("[data-rd-kind-title]");
  const calendar = card.querySelector(".w-calendar");
  const chart = card.querySelector("[data-rd-trend]");
  const area = chart?.querySelector(".area-line");
  const stack = card.querySelector(".w-stack");
  return {
    id, variant, kind: card.dataset.rdKind ?? null, size: [round(bounds.width, 0), round(bounds.height, 0)],
    minFont: sizes.length ? Math.min(...sizes) : null,
    maxFont: sizes.length ? Math.max(...sizes) : null,
    belowTarget: [...below.entries()].sort((left, right) => left[0] - right[0]).map(([size, texts]) => ({ size, texts })),
    text: text(card), header: text(card.querySelector("header")), label: card.getAttribute("aria-label"),
    caption: text(card.closest("figure").querySelector("figcaption")),
    kindTitle: kindTitle && { text: text(kindTitle), visible: visible(kindTitle) },
    candidateOnly: !card.closest(".rd-pair").querySelector('[data-rd-variant="current"]'),
    outside, clipped, truncated, tracks, percents, windows: windowKeys.length, windowKeys, clients,
    resets: [...card.querySelectorAll(".rd-q-reset")].map((node) => ({ text: text(node), visible: visible(node) })),
    markers: [...card.querySelectorAll("[data-marker]")].map((node) => ({
      key: node.dataset.marker, client: node.closest("[data-client]")?.dataset.client, text: text(node), visible: visible(node),
    })),
    logins: [...card.querySelectorAll("[data-rd-login]")].map((node) => ({
      client: node.closest("[data-client]")?.dataset.client, text: text(node.firstElementChild),
      visible: visible(node.firstElementChild), label: node.getAttribute("aria-label"),
    })),
    calendar: calendar && {
      days: calendar.childElementCount, label: calendar.getAttribute("aria-label"),
      cells: [...calendar.children].map((node) => ({
        date: node.dataset.rdDay, level: Number(node.className.replace("level-", "")),
        color: getComputedStyle(node).backgroundColor,
      })),
      marked: [...calendar.querySelectorAll("[data-rd-peak-day]")].map((node) => ({
        date: node.dataset.rdPeakDay, outlined: visible(node) && getComputedStyle(node).outlineStyle === "solid",
      })),
      dates: [...card.querySelectorAll(".rd-calendar-peaks time")].map((node) => ({ date: node.dateTime, text: text(node), visible: visible(node) })),
    },
    trend: chart && {
      unit: chart.dataset.rdTrend, label: chart.getAttribute("aria-label"),
      width: chart.getBoundingClientRect().width,
      height: chart.getBoundingClientRect().height - Number.parseFloat(getComputedStyle(chart).borderBottomWidth),
      bars: area ? null : [...chart.children].map((node) => node.getBoundingClientRect().height),
      line: area?.getAttribute("d"),
      axis: [...card.querySelectorAll(".w-axis span")].map((node) => ({ text: text(node), visible: visible(node) })),
      periodPeak: text(card.querySelector(".w-stats > div:nth-child(2)")),
    },
    stack: stack && {
      width: stack.getBoundingClientRect().width, gap: Number.parseFloat(getComputedStyle(stack).columnGap),
      segments: [...stack.children].map((node) => ({
        component: node.dataset.rdSegment, width: node.getBoundingClientRect().width,
      })),
      rows: [...card.querySelectorAll(".w-mix [data-token-component]")].map((row) => {
        const badge = row.querySelector("[data-rd-mix-tiny]");
        return {
          component: row.dataset.tokenComponent, reading: text(row.querySelector("small")),
          badge: badge && { text: text(badge), visible: visible(badge), outsideStack: badge.getBoundingClientRect().top >= stack.getBoundingClientRect().bottom },
        };
      }),
    },
    xlOrder: order ? order.dataset.rdXlOrder.split(",") : null,
    xlIgnored: order ? order.dataset.rdIgnored.split(",").filter(Boolean) : null,
    conflict: !!card.querySelector('[data-conflict="true"]'),
    // 端块：计划高度（readability.js 的 METRICS）与实际渲染高度，用来核对两边的数字一致。
    blocks: [...card.querySelectorAll(".rd-q-block[data-plan-height]")].map((node) => ({
      client: node.dataset.client, variant: node.dataset.variant, planned: Number(node.dataset.planHeight), actual: round(node.getBoundingClientRect().height, 1),
    })),
    spare: (() => {
      const body = card.querySelector(".widget-body");
      const inner = body?.firstElementChild;
      if (!body || !inner) return null;
      const used = [...inner.children].reduce((sum, child) => sum + child.getBoundingClientRect().height, 0);
      return round(body.getBoundingClientRect().height - used, 1);
    })(),
    belowTargetVariant: !!card.querySelector('[data-below-target="true"]'),
    footer: footer?.textContent.trim() ?? "",
    footerVisible: !!footer && visible(footer),
    failure: text(card.querySelector(".widget-load-failure")),
    statuses: [...card.querySelectorAll("[data-quota-status]")].map((node) => node.dataset.quotaStatus),
    compare: [...card.querySelectorAll(".rd-c-row")].map((row) => ({
      client: row.dataset.client, state: row.dataset.state,
      reason: row.querySelector("[data-reason]")?.dataset.reason ?? null,
      tokens: row.querySelector("[data-tokens]")?.dataset.tokens ?? null,
      amount: row.querySelector("[data-amount]")?.dataset.amount ?? null,
      coverage: row.querySelector("[data-coverage]")?.dataset.coverage ?? null,
      amountText: text(row.querySelector("[data-amount]")),
      coverageText: text(row.querySelector("[data-coverage]")),
      coverageTitle: row.querySelector("[data-coverage] small[title]")?.title ?? "",
      peak: row.querySelector("[data-peak]")?.dataset.peak ?? null,
      text: text(row),
    })),
  };
}

export function runReadabilityAudit() {
  const cards = [];
  for (const figure of document.querySelectorAll("figure[data-rd-variant]")) {
    const card = figure.querySelector("article.widget");
    if (card) cards.push(auditCard(card, figure.dataset.rdVariant, figure.dataset.rdCard));
  }
  const editor = [...document.querySelectorAll("[data-rd-editor]")].map((select) => ({
    slot: select.dataset.rdEditor,
    selected: select.value,
    selectedLabel: select.selectedOptions[0]?.textContent ?? null,
    options: [...select.options].filter((option) => !option.disabled).map((option) => option.value),
    labels: [...select.options].filter((option) => !option.disabled).map((option) => option.textContent),
  }));
  const config = document.querySelector("[data-rd-config]");
  return {
    theme: document.documentElement.getAttribute("data-theme"),
    lang: document.documentElement.getAttribute("lang"),
    mono: !!document.querySelector(".rd-mono"),
    target: TARGET,
    cards,
    editor,
    savedConfig: config ? JSON.parse(config.dataset.rdConfig) : null,
  };
}

if (typeof window !== "undefined") window.__rdAudit = runReadabilityAudit;
