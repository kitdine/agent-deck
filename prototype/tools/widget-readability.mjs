// macos-widget-readability：对照板的出图与检查。
//   node tools/widget-readability.mjs            出图到仓库的 output/widget-readability/，并写 checks.json 与 manifest.json
//   node tools/widget-readability.mjs --check    只检查，不写文件
//   node tools/widget-readability.mjs --only '^quota'   只跑匹配的条目
//   node tools/widget-readability.mjs --out <dir>      将所选条目的全部截图写到指定目录
// 先 npm run build:single。用系统 Chrome（CHROME 可改路径），没有其他依赖。
// 量到的是 Chrome 对网页原型的渲染结果：不是 macOS 原生画布，也不是真实宿主或系统编辑器。
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { paletted } from "./paletted-png.mjs";
import { catalogs, formatDate, formatShare, formatTokens } from "../src/i18n.js";
import { quotaPercent } from "../src/quotaPercent.js";
import { usageSpecimen } from "../src/readabilityData.js";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const repo = resolve(root, "..");
const args = process.argv.slice(2);
const option = (name) => (args.includes(name) ? args[args.indexOf(name) + 1] : null);
const checkOnly = args.includes("--check");
const only = option("--only") && new RegExp(option("--only"));
const out = resolve(option("--out") ?? join(repo, "output", "widget-readability"));
const preview = join(root, "preview.html");
if (!existsSync(preview)) {
  console.error("missing preview.html — run npm run build:single first");
  process.exit(1);
}

const REAL = ["codex", "claude", "antigravity"];
// 默认只保存归档标本选用的截图。其余条目照样载入并检查，使用 --out 可保存全部截图。
const KEEP = new Set([
  "quota-daily-zh-light", "quota-counts-zh-light", "quota-states-en-light", "quota-tiny-zh-light-mono",
  "quota-identity-en-light", "quota-identity-zh-dark", "quota-config-nonePrimary-zh-light",
  "quota-config-missingSecondary-zh-light",
  "quota-freshness-zh-light", "quota-config-xlMissingPrimary-zh-light", "quota-config-xlMissingSecondary-zh-light",
  "quota-xl-daily-zh-light", "quota-xl-worst-en-light", "quota-xl-mixed-zh-dark", "quota-config-unknownPrimaryClaude-zh-light",
  "compare-full-zh-light", "compare-money-zh-light-mono", "compare-trueZero-zh-light", "compare-pricingUnavailable-en-dark",
  "compare-oldSnapshot-zh-light", "compare-oneUnavailable-en-dark", "compare-vs-large-zh-light",
  "compare-mixedToday-en-dark", "compare-tinyCoverage-zh-light", "compare-stale-zh-light", "compare-readFailed-en-dark",
  "compare-publishedAmounts-en-dark",
  "usage-zh-light", "usage-en-dark", "usage-partial-en-light", "usage-edge-en-dark", "usage-unavailable-zh-dark",
]);
const everyShot = !!option("--out");
const base = { surface: "widget-readability" };
const look = (lang, theme, mono = false) => ({ lang, theme, ...(mono ? { rdMono: "1" } : {}) });
const tag = (query) => `${query.lang}-${query.theme}${query.rdMono ? "-mono" : ""}`;

// 每个条目载入一次页面：query 决定显示什么，shots 是要存的图（选择器 → 文件名），expect 是这一页特有的检查。
const RUNS = [];
const add = (id, query, shots = [], expect = null) => RUNS.push({ id, query: { ...base, ...query }, shots: shots.filter((shot) => everyShot || KEEP.has(shot.name)), expect });

// 整板只做检查（页面很长，不截图）；截图逐条目载入，页面短，画面稳定。
const LOOKS = [["zh", "light"], ["en", "dark"], ["zh", "dark"], ["en", "light"]];
for (const [lang, theme] of LOOKS) add(`all-${tag(look(lang, theme))}`, { ...look(lang, theme), rdCase: "all" }, [], "matrix");
add(`all-${tag(look("zh", "light", true))}`, { ...look("zh", "light", true), rdCase: "all" }, [], "matrix");
const CASE_SHOTS = {
  "quota-daily": [["zh", "light"], ["en", "dark"], ["zh", "light", true]],
  "quota-counts": [["zh", "light"], ["en", "dark"]],
  "quota-states": [["en", "light"], ["zh", "dark"]],
  "quota-identity": [["en", "light"], ["zh", "dark"]],
  "quota-freshness": [["zh", "light"], ["en", "dark"]],
  "quota-tiny": [["zh", "light"], ["en", "dark"], ["zh", "light", true]],
  usage: [["zh", "light"], ["en", "dark"], ["zh", "light", true]],
  "usage-partial": [["zh", "light"], ["en", "light"]],
  "usage-edge": [["zh", "light"], ["en", "dark"], ["zh", "light", true]],
  "usage-unavailable": [["en", "light"], ["zh", "dark"]],
  "compare-vs-large": [["zh", "light"], ["en", "dark"]],
};
for (const [name, looks] of Object.entries(CASE_SHOTS)) {
  for (const [lang, theme, mono] of looks) {
    const q = look(lang, theme, mono);
    add(`case-${name}-${tag(q)}`, { ...q, rdCase: name },
      [{ name: `${name}-${tag(q)}`, selector: `[data-rd-case="${name}"]` }], name === "compare-vs-large" ? { sameRelease: "full" } : null);
  }
}
for (const [sample, lang, theme, mono] of [
  ["daily", "zh", "light", false], ["daily", "en", "dark", false], ["daily", "zh", "light", true],
  ["healthy", "en", "light", false], ["mixed", "en", "light", false], ["mixed", "zh", "dark", false], ["single", "zh", "dark", false], ["tiny", "zh", "light", false],
  ["worst", "en", "light", false], ["worst", "zh", "light", false], ["codexTwo", "en", "dark", false], ["assoc", "en", "light", false], ["assoc", "zh", "dark", false],
  ["codexReported", "en", "dark", false], ["agyNoSource", "zh", "light", false],
]) {
  const q = look(lang, theme, mono);
  add(`xl-${sample}-${tag(q)}`, { ...q, rdCase: "quota-xl", rdQuota: sample }, [{ name: `quota-xl-${sample}-${tag(q)}`, selector: '[data-rd-case="quota-xl"] .rd-grid' }], { xl: sample });
}
const PRESET_ORDER = {
  fresh: { order: REAL, ignored: [], large: ["codex", "claude"], saved: {} },
  missingSecondary: { order: REAL, ignored: [], large: ["codex"], saved: { primary: "codex", secondary: null } },
  xlMissingPrimary: { order: ["antigravity", "codex", "claude"], ignored: [], large: null, saved: { primary: null, secondary: "antigravity" } },
  xlMissingSecondary: { order: ["antigravity", "codex", "claude"], ignored: [], large: null, saved: { primary: "antigravity", secondary: null } },
  savedPair: { order: ["antigravity", "claude", "codex"], ignored: [], large: ["antigravity", "claude"], saved: { primary: "antigravity", secondary: "claude" } },
  legacyNone: { order: ["claude", "codex", "antigravity"], ignored: [], large: ["claude"], saved: { primary: "claude", secondary: "none" } },
  nonePrimary: { order: ["antigravity", "codex", "claude"], ignored: [], large: ["unrecognized", "antigravity"], saved: { primary: "none", secondary: "antigravity" } },
  duplicate: { order: ["claude", "codex", "antigravity"], ignored: [], large: ["claude"], saved: { primary: "claude", secondary: "claude" } },
  unknownPrimary: { order: REAL, ignored: ["primary"], large: ["unrecognized"], saved: { primary: "future-client", secondary: "none" } },
  unknownPrimaryClaude: { order: ["claude", "codex", "antigravity"], ignored: ["primary"], large: ["unrecognized", "claude"], saved: { primary: "future-client", secondary: "claude" } },
  unknownSecondary: { order: REAL, ignored: ["secondary"], large: ["codex", "unrecognized"], saved: { primary: "codex", secondary: "future-client" } },
};
for (const preset of Object.keys(PRESET_ORDER)) {
  for (const [lang, theme] of [["zh", "light"], ["en", "light"]]) {
    const q = look(lang, theme);
    const keep = (lang === "zh" && ["unknownPrimaryClaude", "legacyNone", "nonePrimary", "missingSecondary", "xlMissingPrimary", "xlMissingSecondary"].includes(preset)) || (lang === "en" && ["fresh", "unknownSecondary"].includes(preset));
    add(`config-${preset}-${tag(q)}`, { ...q, rdCase: "quota-config", rdPreset: preset },
      keep ? [{ name: `quota-config-${preset}-${tag(q)}`, selector: '[data-rd-case="quota-config"]' }] : [], { preset });
  }
}
const COMPARE_EXCEPTIONS = {
  oneUnavailable: ["ok", "unavailable", "ok"],
  oldSnapshot: ["ok", "ok", "unavailable"],
  readFailed: [],
};
for (const sample of ["full", "oneUnavailable", "trueZero", "money", "publishedAmounts", "pricingUnavailable", "oldSnapshot", "mixedToday", "tinyCoverage", "stale", "readFailed"]) {
  for (const [lang, theme, mono] of [["zh", "light", false], ["en", "dark", false], ...(sample === "money" ? [["zh", "light", true]] : [])]) {
    const q = look(lang, theme, mono);
    add(`compare-${sample}-${tag(q)}`, { ...q, rdCase: "compare", rdCompare: sample },
      [{ name: `compare-${sample}-${tag(q)}`, selector: '[data-rd-case="compare"] .rd-grid' }], { compare: sample });
  }
}
add("compare-vs-large-legacy", { ...look("en", "dark"), agy: "legacy_usage", rdCase: "compare-vs-large" }, [], { sameRelease: "legacy" });
for (const [id, params] of [
  ["nav-default", {}],
  ["nav-legacy", { agy: "legacy_usage", agyUsage: "antigravity" }],
  ["nav-selected", { agy: "confirmed", agyUsage: "antigravity", widgetClient: "antigravity" }],
]) {
  // Use the live links and verify both navigation directions, including explicit ordinary Widgets settings.
  add(id, { surface: "widgets", ...look("en", "dark"), ...params, rdCase: "compare-vs-large", rdMono: "1", rdAudit: "1" }, [], { nav: true });
}

/* ------------------------------------------------------------------ 检查 */

const problems = [];
const inventory = { belowTarget: [], truncated: [], conflicts: [], contrast: [], candidateContrast: [], pairs: [] };
const summary = [];
const regressions = [];

function checkCard(run, card, twin) {
  const where = `${run.id} ${card.id} ${card.variant}`;
  const fail = (text) => problems.push(`${where}: ${text}`);
  if (card.variant !== "candidate") return;
  // 报告了冲突的卡片本来就放不下：记入冲突清单，不再按出框计。
  if (card.outside.length && !card.conflict) fail(`text outside the card: ${card.outside.join(" | ")}`);
  if (card.clipped.length && !card.conflict) fail(`clipped: ${card.clipped.map((item) => item.text).join(" | ")}`);
  if (card.conflict && !/放不下|does not fit/i.test(card.footer)) fail("conflict not stated on the card");
  for (const block of card.blocks ?? []) {
    if (!card.conflict && block.variant !== "status" && Math.abs(block.actual - block.planned) > 1 && !(card.blocks.length === 1 && block.variant === "headline")) fail(`${block.client} block is ${block.actual}px, planned ${block.planned}px (${block.variant})`);
  }
  for (const item of card.truncated) {
    if (!item.full) fail(`truncated without a full name: ${item.text}`);
    inventory.truncated.push({ run: run.id, card: card.id, text: item.text });
  }
  for (const group of card.belowTarget) inventory.belowTarget.push({ run: run.id, card: card.id, size: group.size, texts: group.texts });
  if (card.conflict) inventory.conflicts.push({ run: run.id, card: card.id });
  for (const track of card.tracks) {
    inventory.candidateContrast.push({ edge: track.edgeVsBackdrop, fill: track.fillVsFace, height: track.height });
    if (Math.abs(track.fill - track.expected) > 0.6) fail(`fill ${track.fill}px, expected ${track.expected}px for ${track.value}`);
    if (track.edgeVsBackdrop < 3) fail(`track edge contrast ${track.edgeVsBackdrop}`);
    if (track.fillVsFace != null && track.fillVsFace < 3) fail(`fill contrast ${track.fillVsFace}`);
    const subPixel = track.value != null && track.value > 0 && track.expected < 1;
    if (subPixel !== track.tick) fail(`tick ${track.tick} for ${track.value} (${track.expected}px)`);
    if ((track.value === 0 || track.value == null) && track.fill !== 0) fail(`zero or unknown drew ${track.fill}px`);
  }
  for (const percent of card.percents) {
    if (percent.roundsToZero && !/>0$/.test(percent.text)) fail(`rounded-to-zero reading without the hint: ${percent.text}`);
    if (percent.roundsToZero && (!percent.hintVisible || !percent.label)) fail("rounded-to-zero reading lacks a visible or spoken hint");
    if (!percent.known && percent.text !== "—") fail(`unknown reading shows ${percent.text}`);
  }
  if (twin) {
    if (card.minFont < twin.minFont) fail(`smallest text ${card.minFont} is below the current ${twin.minFont}`);
    const thin = (item) => Math.min(...item.tracks.map((track) => track.height));
    if (card.tracks.length && twin.tracks.length && thin(card) < thin(twin)) fail(`thinnest bar ${thin(card)} is below the current ${thin(twin)}`);
    if (twin.windows && card.windows < twin.windows && !card.conflict) fail(`${card.windows} windows shown, current shows ${twin.windows}`);
    inventory.pairs.push({
      run: run.id, card: card.id,
      current: { minFont: twin.minFont, maxFont: twin.maxFont, bar: twin.tracks.length ? thin(twin) : null, windows: twin.windows },
      candidate: { minFont: card.minFont, maxFont: card.maxFont, bar: card.tracks.length ? thin(card) : null, windows: card.windows },
    });
  }
}

const EXPECT_WINDOWS = { "quota-m-agy4": 4, "quota-l-1v3": 4, "quota-l-4v3": 7, "quota-m-claude3": 3, "quota-m-codex2": 2, "quota-m-codex1": 1, "quota-l-solo4": 4, "quota-m-tiny": 4, "quota-l-tiny": 4 };

const AGY_KEYS = ["agy:cg:5h", "agy:cg:7d", "agy:gemini:5h", "agy:gemini:7d"];
const OBSERVED_MEDIUM_KEYS = {
  "quota-m-codex-reported": ["codex", "codex_bengalfox:5h", "codex_bengalfox:7d"],
  "quota-m-claude2": ["five_hour", "seven_day"],
  "quota-m-claude3": ["five_hour", "seven_day", "seven_day_model:fable"],
  "quota-m-agy-no-source": AGY_KEYS,
};

function checkFourWindowMedium(card, fail, partial = false) {
  if (!card || card.windowKeys.join() !== AGY_KEYS.join() || card.minFont < 11 || card.resets.length !== 4
      || !card.resets.every((reset) => reset.visible && reset.text !== "—")
      || !card.markers.some((marker) => marker.key === "attribution" && marker.visible)
      || !card.markers.some((marker) => marker.key === "association" && marker.visible)
      || !card.logins[0]?.visible || !/已过期|Stale/.test(card.footer)
      || (partial && !/部分|Some data unavailable/.test(card.footer))) {
    fail(`${card?.id ?? "Antigravity medium"} lost a window, reset, sign-in or status`);
  }
}

function checkIdentityAndUsage(audit, byId, fail) {
  const zh = audit.lang === "zh-Hans";
  const ownership = zh ? "额度归属未确认" : "Quota owner unclear";
  const association = zh ? "登录关联未确认" : "Sign-in link unverified";
  for (const size of ["small", "medium", "large", "xl"]) {
    for (const [key, flags] of [["owner", ["attribution"]], ["assoc", ["association"]], ["both", ["attribution", "association"]]]) {
      const card = byId(`identity-${key}-${size}`);
      const markers = card?.markers.filter((marker) => !marker.client || marker.client === "codex") ?? [];
      const login = card?.logins.find((entry) => !entry.client || entry.client === "codex");
      if (markers.map((marker) => marker.key).sort().join() !== [...flags].sort().join()
        || !markers.every((marker) => marker.visible && marker.text === (marker.key === "attribution" ? ownership : association))) {
        fail(`${card?.id ?? key} ${size} ownership/link markers ${JSON.stringify(markers)}`);
      }
      if (!login?.visible || !login.text.includes("example.test")
        || (key !== "owner" && !/关联未确认|to quota unconfirmed/.test(login.label))) fail(`${key} ${size} missing readable or named sign-in`);
    }
  }
  for (const id of ["quota-s-worst", "quota-m-worst", "quota-l-worst"]) {
    if (byId(id)?.minFont < 11) fail(`${id} shrank a supported combination below 11px`);
  }

  for (const kind of ["magnitude", "composition", "trust", "rhythm"]) {
    const card = byId(`partial-${kind}-small`);
    if (!card?.kindTitle?.visible || !card.kindTitle.text || !/Antigravity|Codex/.test(card.header)) fail(`single-client small ${kind} missing a visible kind and client`);
    for (const size of ["small", "medium", "large"]) {
      const absent = byId(`unavailable-${kind}-${size}`);
      const period = kind === "rhythm" || (["magnitude", "composition"].includes(kind) && size === "large") ? /30 天|30 Days/ : /今天|今日|Today/;
      if (!absent || !period.test(absent.header) || !/数据不可用|Usage data unavailable/.test(absent.text)) fail(`unavailable ${kind} ${size} shows the wrong period or state`);
    }
  }
  for (const kind of ["magnitude", "composition", "rhythm"]) {
    for (const variant of ["current", "candidate"]) {
      if (!/无活动|No activity/.test(byId(`idle-${kind}-large`, variant)?.text ?? "")) fail(`${variant} ${kind} lacks a readable idle state`);
    }
  }
  for (const size of ["small", "medium", "large"]) {
    for (const variant of ["current", "candidate"]) {
      const card = byId(`noestimate-magnitude-${size}`, variant);
      if (!card || !card.text.includes("—") || !/无估价|No estimate/.test(card.text) || card.text.includes("$")) fail(`${variant} ${size} shows an amount for no estimate`);
    }
  }
  for (const [id, count] of [["oneday-rhythm-large", 1], ["tied-rhythm-large", 2]]) {
    const calendar = byId(id)?.calendar;
    if (!calendar || calendar.days !== 90 || calendar.marked.length !== count || calendar.dates.length !== count
      || !calendar.marked.every((item, index) => item.outlined && calendar.dates[index].date === item.date && calendar.dates[index].visible && calendar.label.includes(calendar.dates[index].text))
      || (count === 1 && calendar.dates[0].date !== "2026-08-18")) fail(`${id} peak cells do not match the visible dates`);
  }
  if (!/1\s*\/\s*30/.test(byId("oneday-rhythm-small")?.text ?? "")) fail("small rhythm does not show one active day");

  for (const [prefix, reading, value, former] of [
    ["nodenominator", "—", null, "0.0%"],
    ["zerocoverage", "0%", 0, "0.0%"],
    ["roundedcoverage", "0%>0", 0.04, "0.0%"],
    ["subpixelcoverage", "0.2%", 0.2, "0.2%"],
  ]) {
    const id = `${prefix}-trust-medium`;
    const card = byId(id);
    if (!card?.percents.some((percent) => percent.coverage && percent.visible && percent.text === reading && percent.value === value)
      || !card.tracks.some((track) => track.value === value)
      || !byId(id, "current")?.text.includes(former)) fail(`${id} lacks the expected readings from its shared input`);
  }
  for (const size of ["medium", "large"]) {
    const card = byId(`tiny-model-composition-${size}`);
    if (!card?.percents.some((percent) => percent.value === 0.04 && percent.text === "0%>0" && percent.visible)
      || !card.percents.some((percent) => percent.value === 0.2 && percent.text === "0.2%" && percent.visible)
      || !card.tracks.some((track) => track.value === 0.04 && track.tick)) fail(`${size} composition tiny models not readable`);
  }
  if (!byId("micro-leader-composition-small")?.percents.some((percent) => percent.value === 0.04 && percent.text === "0%>0" && percent.visible)) {
    fail("small composition headline lost its above-zero hint");
  }
  for (const size of ["small", "large"]) {
    if (!byId(`roundedcoverage-trust-${size}`)?.percents.some((percent) => !percent.coverage && percent.text === "0%>0" && percent.hintVisible)) {
      fail(`trust ${size} headline lost its above-zero hint`);
    }
  }
  if (!byId("tiny-model-composition-large")?.percents.some((percent) => Math.abs(percent.value - 0.04) < 0.00001 && percent.value !== 0.04 && percent.hintVisible)) {
    fail("large composition token mix lost its above-zero hint");
  }
}

function checkSameRelease(audit, legacy, fail) {
  const card = (id, variant = "candidate") => audit.cards.find((entry) => entry.id === id && entry.variant === variant);
  const xl = card("compare-full");
  const magnitude = ["current", "candidate"].map((variant) => card("compare-large-magnitude-large", variant));
  const totals = legacy ? { tokens: 265646476, amount: "151.52", label: "266M", unpriced: 14 } : { tokens: 311311979, amount: "177.28", label: "311M", unpriced: 16 };
  const usable = xl?.compare.filter((row) => row.state === "ok") ?? [];
  const tokens = usable.reduce((sum, row) => sum + Number(row.tokens), 0);
  const unpriced = usable.reduce((sum, row) => sum + Number(row.text.match(/(\d+)\s*(?:次未计价|unpriced)/)?.[1] ?? 0), 0);
  const amount = usable.reduce((sum, row) => sum + Number(row.text.match(/\$(\d+\.\d{2})/)?.[1]), 0).toFixed(2);
  if (tokens !== totals.tokens || amount !== totals.amount || unpriced !== totals.unpriced || usable.length !== (legacy ? 2 : 3)) {
    fail(`XL release tokens=${tokens}, amount=${amount}, unpriced=${unpriced}, available clients=${usable.length}`);
  }
  if (!magnitude.every((item) => item?.text.includes(totals.amount) && item.text.includes(totals.label)
    && new RegExp(`${totals.unpriced}\\s*(?:项未计价|unpriced)`).test(item.text))) fail("large magnitude used a different amount, event count or scope");
  const composition = ["current", "candidate"].map((variant) => card("compare-large-composition-large", variant));
  if (!composition.every((item) => item && item.text.includes("Antigravity") === !legacy)) fail("large composition used a different scope");
  if (legacy && xl?.compare.find((row) => row.client === "antigravity")?.reason !== "noScope") fail("legacy XL treated its absent client as available");
  return { tokens, amount, unpriced, availableClients: usable.map((row) => row.client) };
}

function checkUsageTrends(card, lang, fail) {
  const view = usageSpecimen("codex", "unestimatedTrend").views["30d"];
  const peakLabel = lang === "zh" ? "峰值" : "Peak";
  const unitLabel = lang === "zh" ? "Token 走势" : "Token trend";
  const evidence = [];
  for (const [size, count] of [["small", 7], ["medium", 20], ["large", 90]]) {
    const days = view.daily.slice(-count);
    const values = days.map((day) => day.totals.tokens);
    const max = Math.max(...values);
    const peak = days[values.indexOf(max)];
    const endpoints = [days[0], days.at(-1)].map((day) => formatDate(day.date, lang));
    const label = `${unitLabel} · ${endpoints.join(" – ")} · ${peakLabel} ${formatDate(peak.date, lang)}, ${formatTokens(max)}`;
    for (const side of ["current", "candidate"]) {
      const rendered = card(`noestimate-magnitude-${size}`, side);
      const chart = rendered?.trend;
      if (!chart || chart.unit !== "tokens" || chart.width < 100 || chart.height < 13 || chart.label !== label) {
        fail(`${side} ${size} no-estimate trend missing its token plot, range or peak`);
        continue;
      }
      if (!rendered.text.includes("—") || !/无估价|No estimate/.test(rendered.text) || rendered.text.includes("$")) {
        fail(`${side} ${size} no-estimate amount or qualifier`);
      }
      const axis = chart.axis.filter((tick) => tick.visible).map((tick) => tick.text);
      if (size === "small" ? axis.length !== 0 : axis[0] !== endpoints[0] || axis.at(-1) !== endpoints[1]) {
        fail(`${side} ${size} axis does not match the painted bucket range`);
      }
      if (size === "large") {
        const points = [...(chart.line ?? "").matchAll(/[ML]([\d.]+),([\d.]+)/g)].map((match) => match.slice(1).map(Number));
        if (points.length !== count || !points.every(([x, y], index) => Math.abs(x - 100 * index / (count - 1)) < 0.011
          && Math.abs(y - 100 * (1 - values[index] / max)) < 0.011)) fail(`${side} large area does not plot the 90 raw token buckets`);
        if (!chart.periodPeak.includes(formatDate(view.peak.date, lang)) || !chart.periodPeak.includes("—")) {
          fail(`${side} large period peak lost its date or missing expense`);
        }
      } else {
        const floor = side === "current" ? 3 : 1;
        if (chart.bars?.length !== count || !chart.bars.every((height, index) => {
          const expected = side === "candidate" && values[index] === 0 ? 0 : Math.max(floor, chart.height * values[index] / max);
          return Math.abs(height - expected) < 0.06;
        })) fail(`${side} ${size} bars do not plot the ${count} raw token buckets`);
      }
    }
    evidence.push({ size, buckets: count, from: days[0].iso, to: days.at(-1).iso, peak: peak.iso, tokens: max, label });
  }
  return evidence;
}

function checkDailyCalendars(card, lang, fail) {
  const evidence = [];
  for (const [prefix, variant] of [["oneday", "oneDay"], ["tied", "tokenTie"], ["tied-cost", "costTie"]]) {
    const days = usageSpecimen("codex", variant).views["30d"].daily;
    const peak = Math.max(...days.map((day) => day.totals.tokens));
    const dates = days.filter((day) => day.totals.tokens === peak);
    const formatted = dates.map((day) => formatDate(day.date, lang));
    const label = `${catalogs[lang].widgets.context90} · ${lang === "zh" ? "峰值" : "Peak"} ${formatted.join(", ")}`;
    for (const side of ["current", "candidate"]) {
      const calendar = card(`${prefix}-rhythm-large`, side)?.calendar;
      if (calendar?.cells.length !== 90 || calendar.label !== label) {
        fail(`${prefix} ${side} calendar missing daily cells or token peak name`);
        continue;
      }
      const colors = new Map();
      const correctCells = calendar.cells.every((cell, index) => {
        const raw = days[index];
        const expected = Math.ceil(raw.totals.tokens / peak * 5);
        if (!colors.has(expected)) colors.set(expected, cell.color);
        return cell.date === raw.iso && cell.level === expected && cell.color === colors.get(expected);
      });
      if (!correctCells || new Set(colors.values()).size !== colors.size) fail(`${prefix} ${side} color bins differ from the daily tokens`);
      if (side === "candidate" && (calendar.marked.length !== dates.length || calendar.dates.length !== dates.length
        || !dates.every((day, index) => calendar.marked[index].date === day.iso && calendar.marked[index].outlined
          && calendar.dates[index].date === day.iso && calendar.dates[index].text === formatted[index] && calendar.dates[index].visible))) {
        fail(`${prefix} outlines or visible dates differ from the raw token maxima`);
      }
    }
    evidence.push({
      variant, label, peaks: dates.map((day) => day.iso),
      lastTwo: days.slice(-2).map((day) => ({ date: day.iso, tokens: day.totals.tokens, cost: day.value })),
    });
  }
  return evidence;
}

function checkCompositionStack(card, lang, fail) {
  const source = usageSpecimen("codex", "tinyModel").views["30d"].tokenMix;
  const tinyLabel = lang === "zh" ? "微量" : "Tiny share";
  let evidence = [];
  for (const side of ["current", "candidate"]) {
    const stack = card("tiny-model-composition-large", side)?.stack;
    if (!stack || stack.segments.length !== source.length || stack.rows.length !== source.length) {
      fail(`${side} mix stack lacks its four components`);
      continue;
    }
    const usableWidth = stack.width - stack.gap * (source.length - 1);
    const measured = source.map((item, index) => {
      const segment = stack.segments[index];
      const row = stack.rows[index];
      const positive = item.value > 0;
      const tiny = positive && segment.width < 1;
      if (segment.component !== item.key || row.component !== item.key || Math.abs(segment.width - usableWidth * item.share / 100) > 0.035
        || (!positive && segment.width !== 0)) fail(`${side} ${item.key} stack width changed its share`);
      const baseReading = side === "candidate" ? quotaPercent(item.share) : formatShare(item.share, lang);
      const roundedPositive = positive && Number.parseFloat(baseReading) === 0;
      const expectedReading = side === "candidate" && roundedPositive ? `${baseReading}>0` : baseReading;
      if (row.reading.replace(/\s/g, "") !== expectedReading) fail(`${side} ${item.key} shows the wrong percentage`);
      const wantsBadge = side === "candidate" && tiny;
      if (wantsBadge !== !!row.badge || (row.badge && (row.badge.text !== tinyLabel || !row.badge.visible || !row.badge.outsideStack))) {
        fail(`${side} ${item.key} misplaced or missing subpixel label`);
      }
      return { component: item.key, share: item.share, width: segment.width, reading: row.reading, marker: row.badge?.text ?? null };
    });
    if (side === "candidate") evidence = measured;
  }
  if (!(evidence[0]?.width > 0 && evidence[0].width < 1 && evidence[1]?.width > 0 && evidence[1].width < 1
      && evidence[2]?.width === 0 && evidence[3]?.width >= 1)) fail("fixture lost the two subpixel values, the exact zero or the wide positive control");
  return evidence;
}

function checkUsageRepair(run, audit) {
  const fail = (message) => problems.push(`${run.id}: ${message}`);
  const card = (id, side) => audit.cards.find((entry) => entry.id === id && entry.variant === side);
  const lang = audit.lang === "zh-Hans" ? "zh" : "en";
  return {
    run: run.id,
    trends: checkUsageTrends(card, lang, fail),
    calendars: checkDailyCalendars(card, lang, fail),
    stack: checkCompositionStack(card, lang, fail),
  };
}

function checkReadingTimes(run, audit) {
  const fail = (text) => problems.push(`${run.id}: ${text}`);
  const recorded = [];
  const select = (id, variant) => audit.cards.find((entry) => entry.id === id && entry.variant === variant);
  const unknownText = audit.lang === "zh-Hans" ? "读取时间未知" : "Read time unknown";
  const hasAge = (text, age) => new RegExp(`(?<!\\d)${age}`).test(text);
  for (const [sample, expected] of [
    ["readingTimes", { small: "5m", medium: "2h", large: "2h", xl: "2h" }],
    ["readingTimeFallback", { small: "11m" }],
    ["readingTimeUnknown", { small: null, medium: "2h", large: "2h", xl: "2h" }],
  ]) {
    for (const [size, age] of Object.entries(expected)) {
      const id = `freshness-${sample}-${size}`;
      const card = select(id, "candidate");
      const shown = size === "small" ? 1 : size === "xl" ? 8 : 3;
      if (!card || card.windows !== shown || !card.footerVisible || (size === "small" && card.windowKeys[0] !== "seven_day_model:fable")) {
        fail(`${id} did not show the expected windows and reading-time footer`);
        continue;
      }
      for (const text of [card.footer, card.label]) {
        const ages = ["5m", "11m", "2h"].filter((item) => hasAge(text, item));
        if (ages.join() !== (age ?? "") || text.includes(unknownText) !== (sample === "readingTimeUnknown")) fail(`${id} has the wrong time in ${text}`);
      }
      if (sample === "readingTimeUnknown" && ["large", "xl"].includes(size)
        && !card.markers.some((marker) => marker.key === "time" && marker.client === "claude" && marker.visible)) fail(`${id} lost Claude's unknown reading time`);
      if (sample === "readingTimes" && size !== "xl" && !hasAge(select(id, "current")?.footer ?? "", age)) fail(`${id} current card disagrees with the displayed-window age`);
      recorded.push({ sample, size, windows: card.windowKeys, footer: card.footer, label: card.label });
    }
  }
  return recorded;
}

function checkRun(run, audit) {
  const fail = (text) => problems.push(`${run.id}: ${text}`);
  const byId = (id, variant = "candidate") => audit.cards.find((card) => card.id === id && card.variant === variant);
  for (const card of audit.cards) {
    checkCard(run, card, card.variant === "candidate" ? byId(card.id, "current") : null);
    if (card.candidateOnly && !/仅候选标本|Candidate-only specimen/.test(card.caption)) fail(`${card.id} missing the candidate-only label`);
  }
  for (const card of audit.cards) {
    if (card.variant !== "current") continue;
    for (const track of card.tracks) inventory.contrast.push({ run: run.id, card: card.id, kind: "current", edge: track.edgeVsBackdrop, fill: track.fillVsFace, height: track.height });
  }
  const wholeBoard = run.expect === "matrix";
  if (wholeBoard || run.query.rdCase === "quota-counts") {
    for (const [id, keys] of Object.entries(OBSERVED_MEDIUM_KEYS)) {
      const card = byId(id);
      if (!card || card.windowKeys.join() !== keys.join() || card.minFont < 11 || card.resets.length !== keys.length
        || card.resets.some((reset) => !reset.visible || reset.text === "—")) fail(`${id} missed a reported window or readable reset`);
    }
    checkFourWindowMedium(byId("quota-m-agy-no-source"), fail);
  }
  if (wholeBoard || run.query.rdCase === "quota-daily") checkFourWindowMedium(byId("quota-m-agy4"), fail);
  if (wholeBoard || run.query.rdCase === "quota-states") checkFourWindowMedium(byId("quota-m-worst"), fail, true);
  if (wholeBoard) {
    for (const [id, count] of Object.entries(EXPECT_WINDOWS)) {
      const card = byId(id);
      if (!card) fail(`missing ${id}`);
      else if (card.windows !== count) fail(`${id} shows ${card.windows} windows, expected ${count}`);
    }
    const tiny = byId("quota-l-tiny");
    if (tiny) {
      const texts = tiny.percents.map((percent) => percent.text);
      if (texts.join(" ") !== "0% 0%>0 0.2% —") fail(`tiny readings are ${texts.join(" ")}`);
      const ticks = tiny.tracks.map((track) => track.tick);
      if (ticks.join() !== "false,true,true,false") fail(`tiny ticks are ${ticks.join()}`);
    }
    const route = byId("quota-l-route");
    if (route && !route.statuses.includes("route_conflict")) fail("route conflict reason missing on large");
    if (!audit.cards.some((card) => card.id === "usage-trust-medium" && card.variant === "candidate")) fail("usage cards missing");
    checkIdentityAndUsage(audit, byId, fail);
    regressions.push({ run: run.id, release: checkSameRelease(audit, false, fail), checked: ["identity", "usage-states", "tiny-readings", "rhythm-peak-days"] });
  }
  if (run.expect?.sameRelease) regressions.push({ run: run.id, release: checkSameRelease(audit, run.expect.sameRelease === "legacy", fail) });
  if (run.expect?.xl) {
    const card = audit.cards.find((item) => item.id === `quota-xl-${run.expect.xl}`);
    if (!card) fail("extra-large card missing");
    else {
      if (card.clients.length !== 3 || [...card.clients].sort().join() !== [...REAL].sort().join()) fail(`extra large shows ${card.clients.join()}`);
      if (card.xlOrder.join() !== "codex,claude,antigravity") fail(`order ${card.xlOrder.join()}`);
      if (run.expect.xl === "worst" && card.minFont < 11) fail("extra large shrank a supported combination below 11px");
      if (run.expect.xl === "codexReported" && card.windowKeys.slice(0, 3).join() !== OBSERVED_MEDIUM_KEYS["quota-m-codex-reported"].join()) fail("XL lost a reported Codex window");
    }
  }
  if (run.expect?.preset) {
    const want = PRESET_ORDER[run.expect.preset];
    if (JSON.stringify(audit.savedConfig) !== JSON.stringify(want.saved)) fail("the preset's actual saved inputs changed");
    const xl = byId("config-xl");
    const large = byId("config-l");
    if (!xl || (want.large === null ? !!large : !large)) fail("wrong families shown for the configuration sample");
    else {
      if (xl.xlOrder.join() !== want.order.join()) fail(`extra-large order ${xl.xlOrder.join()}, expected ${want.order.join()}`);
      if (xl.clients.join() !== want.order.join()) fail(`extra-large blocks ${xl.clients.join()}`);
      if (xl.xlIgnored.join() !== want.ignored.join()) fail(`ignored ${xl.xlIgnored.join()}, expected ${want.ignored.join()}`);
      const hinted = /未采用|was skipped/.test(xl.footer);
      if (hinted !== (want.ignored.length > 0) || /默认顺序|default order/.test(xl.footer)) fail(`fallback hint: ${xl.footer}`);
      if (large && large.clients.join() !== want.large.join()) fail(`large blocks ${large.clients.join()}, expected ${want.large.join()}`);
    }
    if (["fresh", "savedPair"].includes(run.expect.preset) && xl) {
      regressions.push({ run: run.id, saved: audit.savedConfig, xl: xl.clients });
    }
    if (audit.editor.length !== 2) fail(`editor has ${audit.editor.length} selects`);
    for (const select of audit.editor) {
      if (select.options.join() !== REAL.join()) fail(`${select.slot} options are ${select.options.join()}`);
      if (select.labels.some((label) => /^\s*$|none|无/i.test(label))) fail(`${select.slot} lists a none or blank option`);
      const value = want.saved[select.slot];
      const expected = value === undefined ? (select.slot === "primary" ? "codex" : "claude") : REAL.includes(value) ? value : "__saved";
      if (select.selected !== expected) fail(`${select.slot} selected ${select.selected}, expected ${expected}`);
      if (value === null && !/未保存客户端|No client saved/.test(select.selectedLabel)) fail("missing slot has no distinct display");
      if (value === "none" && !/旧值|Legacy none/.test(select.selectedLabel)) fail("literal none is not labelled as a legacy value");
    }
  }
  if (run.expect?.compare) {
    const key = run.expect.compare;
    const card = audit.cards.find((item) => item.id === `compare-${run.expect.compare}`);
    if (!card) fail("comparison card missing");
    else if (key === "readFailed") {
      if (card.compare.length || !/无法读取小组件数据|Widget data could not be read/.test(card.failure)
        || !/下次刷新|next refresh/.test(card.footer) || card.tracks.length) fail("failed read did not replace the comparison data");
    }
    else {
      const rows = Object.fromEntries(card.compare.map((row) => [row.client, row]));
      if (card.compare.map((row) => row.client).join() !== REAL.join()) fail(`row order ${card.compare.map((row) => row.client).join()}`);
      if (card.compare.map((row) => row.state).join() !== (COMPARE_EXCEPTIONS[key] ?? ["ok", "ok", "ok"]).join()) fail(`states ${card.compare.map((row) => row.state).join()}`);
      const want = {
        oneUnavailable: () => rows.claude?.reason === "familyUnavailable",
        trueZero: () => rows.antigravity?.tokens === "0" && rows.antigravity.amount === "complete" && rows.antigravity.coverage === "none" && rows.antigravity.peak === "flat",
        money: () => rows.codex?.amount === "complete" && /\$/.test(rows.codex.amountText)
          && rows.claude?.amount === "partial" && /≈\$/.test(rows.claude.amountText)
          && rows.antigravity?.amount === "none" && rows.antigravity.coverage === "percent" && /(^|[^\d.])0%/.test(rows.antigravity.text),
        publishedAmounts: () => rows.codex?.amount === "none" && rows.codex.amountText.includes("—")
          && /无估价|no estimate/.test(rows.codex.amountText) && !/≈|\$/.test(rows.codex.amountText)
          && rows.codex.coverageText.startsWith("100%")
          && rows.codex.coverageTitle === (run.query.lang === "en" ? "1 of 1 call priced" : "1 次调用中 1 次已计价")
          && rows.claude?.amount === "partial" && rows.claude.amountText.includes("≈$3.25")
          && rows.antigravity?.amount === "complete" && rows.antigravity.amountText === "$0.00",
        pricingUnavailable: () => rows.codex?.amount === "partial" && /≈\$/.test(rows.codex.text) && rows.codex.coverage === "unavailable"
          && rows.claude?.amount === "complete" && /\$[\d.]+/.test(rows.claude.text) && rows.claude.coverage === "unavailable"
          && Number(rows.claude.tokens) > 0 && rows.claude.peak === "peak",
        oldSnapshot: () => rows.antigravity?.reason === "noScope" && rows.codex?.peak === "missing" && Number(rows.codex.tokens) > 0 && /≈\$/.test(rows.codex.text),
        mixedToday: () => rows.codex?.peak === "missing" && rows.codex.amount === "partial" && /≈\$/.test(rows.codex.text)
          && rows.claude?.coverage === "percent" && /(^|[^\d.])0%/.test(rows.claude.text) && rows.antigravity?.coverage === "none"
          && card.percents.some((percent) => percent.coverage && percent.value === 0.04 && percent.text === "0%>0" && percent.visible),
        tinyCoverage: () => card.percents.some((percent) => percent.coverage && percent.value === 0.2 && percent.text === "0.2%" && percent.visible),
        stale: () => card.compare.length === 3 && /已过期|Stale/.test(card.footer) && /8小时前|8 hours ago/.test(card.footer),
        full: () => card.compare.every((row) => row.peak === "peak"),
      }[key];
      if (!want()) fail(`readings do not match the sample: ${JSON.stringify(card.compare.map(({ text, ...rest }) => rest))}`);
      if (card.compare.some((row) => /目录计价|匹配估价|Catalog rates|Rate match/.test(row.amountText))) fail("an amount claims an unsupported pricing source");
      if (key === "publishedAmounts") {
        regressions.push({
          run: run.id,
          publishedAmounts: card.compare.map(({client, amountText, coverageText}) => ({client, amountText, coverageText})),
          codexCoverageTitle: rows.codex?.coverageTitle,
        });
      }
      const scaled = card.tracks.filter((track) => track.height >= 8 && track.value != null);
      if (scaled.length && Math.max(...scaled.map((track) => track.value)) !== 100) fail("token bars do not share a scale that reaches the largest client");
    }
  }
  summary.push({ run: run.id, query: run.query, cards: audit.cards.length, candidates: audit.cards.filter((card) => card.variant === "candidate").length });
}

/* ------------------------------------------------------------------ Chrome */

const profile = mkdtempSync(join(tmpdir(), "widget-readability-"));
const chrome = spawn(process.env.CHROME ?? "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  ["--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "--no-first-run", "--disable-background-networking", "--hide-scrollbars", "--force-color-profile=srgb",
    "--disable-renderer-backgrounding", "--disable-background-timer-throttling", "--disable-backgrounding-occluded-windows"],
  { stdio: ["ignore", "ignore", "pipe"] });
const endpoint = await new Promise((done, fail) => {
  let text = "";
  chrome.on("error", fail);
  chrome.stderr.on("data", (chunk) => {
    text += chunk;
    const found = text.match(/DevTools listening on (ws:\S+)/);
    if (found) done(found[1]);
  });
});
const socket = new WebSocket(endpoint);
await new Promise((done) => socket.addEventListener("open", done));
const pending = new Map();
let serial = 0;
socket.addEventListener("message", ({ data }) => {
  const message = JSON.parse(data);
  const entry = pending.get(message.id);
  if (!entry) return;
  pending.delete(message.id);
  message.error ? entry.fail(new Error(message.error.message)) : entry.done(message.result);
});
// 每次调用都有时限：页面挂起时报错，不让整次运行卡住。
const send = (method, params = {}, sessionId) => new Promise((done, fail) => {
  const id = ++serial;
  const timer = setTimeout(() => { pending.delete(id); fail(new Error(`${method} timed out`)); }, 45000);
  pending.set(id, { done: (value) => { clearTimeout(timer); done(value); }, fail: (error) => { clearTimeout(timer); fail(error); } });
  socket.send(JSON.stringify({ id, method, params, sessionId }));
});
const HIDE = "*,*::before,*::after{animation:none!important;transition:none!important;caret-color:transparent!important}.stage-controls{display:none!important}";
const written = [];
let chromeVersion = "";

const ordinaryScope = (url) => [...new URL(url).searchParams]
  .filter(([key]) => key !== "surface" && !/^rd[A-Z]/.test(key))
  .sort().map(([key, value]) => `${key}=${value}`).join("&");
const gallerySelector = '.widget-gallery article.widget, [data-widget-kind] article.widget';
const snapshotGallery = 'JSON.stringify([...document.querySelectorAll("article.widget")].map((card)=>[card.innerText,card.getAttribute("aria-label")]))';

const configState = `(() => {
  const audit=window.__rdAudit();
  const card=(id)=>audit.cards.find((entry)=>entry.id===id);
  return {
    search:location.search, saved:audit.savedConfig,
    large:card("config-l")?.clients ?? null, xl:card("config-xl").clients, ignored:card("config-xl").xlIgnored, footer:card("config-xl").footer,
    small:card("config-s")?.header ?? null, medium:card("config-m")?.header ?? null,
    draft:Object.fromEntries(audit.editor.map((slot)=>[slot.slot,slot.selected])),
  };
})()`;

const editButton = 'document.querySelector("[data-rd-edit]").click()';
const saveButton = 'document.querySelector("[data-rd-save]").click()';
const editorAction = (evaluate, code) => evaluate(`(()=>{${code};return new Promise((done)=>setTimeout(done,60,true))})()`);

function chooseClient(evaluate, slot, choice) {
  return editorAction(evaluate, `const select=document.querySelector('[data-rd-editor="${slot}"]');
    select.value=${JSON.stringify(choice)};select.dispatchEvent(new Event("change",{bubbles:true}))`);
}

async function checkXLConfigEdits(run, start, evaluate, reload) {
  const fail = (text) => problems.push(`${run.id}: ${text}`);
  const { saved, order } = PRESET_ORDER[run.expect.preset];
  const slot = saved.primary === null ? "primary" : "secondary";
  const choice = slot === "primary" ? "codex" : "claude";
  const changed = { ...saved, [slot]: choice };
  const changedOrder = slot === "primary" ? ["codex", "antigravity", "claude"] : ["antigravity", "claude", "codex"];
  const steps = [];
  const check = async (step, expectedSlots, expectedOrder) => {
    const state = await evaluate(configState);
    if (JSON.stringify(state.saved) !== JSON.stringify(expectedSlots) || state.xl.join() !== expectedOrder.join() || state.ignored.length) {
      fail(`${step} changed the saved slots or XL order: ${JSON.stringify(state)}`);
    }
    steps.push({ step, saved: state.saved, order: state.xl });
    return state;
  };
  const opened = await check("opened", saved, order);
  if (Object.keys(start.draft).length || opened.draft[slot] !== "__saved" || opened.search !== start.search
    || !await evaluate('document.querySelector("[data-rd-save]").disabled')) fail("opening the editor materialized a default");
  await editorAction(evaluate, editButton);
  const closed = await check("closed without saving", saved, order);
  if (Object.keys(closed.draft).length || closed.search !== start.search) fail("closing without changes wrote a selection");
  await reload();
  await check("reloaded without saving", saved, order);
  await editorAction(evaluate, editButton);
  await chooseClient(evaluate, slot, choice);
  const draft = await check("selected a draft", saved, order);
  if (draft.draft[slot] !== choice || draft.search !== start.search) fail("draft choice took effect before saving");
  await editorAction(evaluate, saveButton);
  const committed = await check("saved a real client", changed, changedOrder);
  const slotParam = slot === "primary" ? "rdPrimary" : "rdSecondary";
  if (new URLSearchParams(committed.search).get(slotParam) !== choice) fail("saving did not persist the choice");
  await reload();
  await check("reloaded the saved client", changed, changedOrder);
  await editorAction(evaluate, editButton);
  const reopened = await check("reopened the saved client", changed, changedOrder);
  if (!Object.entries(changed).every(([field, value]) => reopened.draft[field] === value)) fail("the reopened editor disagrees with the saved values");
  regressions.push({ run: run.id, xlMigration: steps });
}

async function checkConfigEdits(run, start, evaluate, reload) {
  const fail = (text) => problems.push(`${run.id}: ${text}`);
  if (run.expect.preset === "unknownPrimary") {
    await chooseClient(evaluate, "secondary", "claude");
    await editorAction(evaluate, saveButton);
    const committed = await evaluate(configState);
    if (committed.xl.join() !== "claude,codex,antigravity" || committed.ignored.join() !== "primary" || committed.saved.secondary !== "claude"
      || !/未采用|was skipped/.test(committed.footer)) {
      fail("saving Claude did not promote it or preserve the unknown-choice notice");
    }
    regressions.push({ run: run.id, editedSecondary: committed.xl, ignored: committed.ignored, notice: committed.footer });
    return;
  }

  const observed = [];
  const check = (stage, state, secondary, large, xl = REAL) => {
    if (state.saved.primary !== "codex" || state.saved.secondary !== secondary || state.large.join() !== large.join()
      || state.xl.join() !== xl.join() || state.ignored.length || state.small !== start.small || state.medium !== start.medium) {
      fail(`${stage} changed saved slots or the rendered clients: ${JSON.stringify(state)}`);
    }
    observed.push({ stage, saved: state.saved, large: state.large, xl: state.xl });
  };
  const opened = await evaluate(configState);
  check("opened without editing", opened, null, ["codex"]);
  if (Object.keys(start.draft).length || opened.draft.secondary !== "__saved" || opened.search !== start.search
    || !await evaluate('document.querySelector("[data-rd-save]").disabled')) fail("opening the editor changed the slot or enabled a write");
  await editorAction(evaluate, editButton);
  const closed = await evaluate(configState);
  check("closed without saving", closed, null, ["codex"]);
  if (closed.search !== start.search || Object.keys(closed.draft).length) fail("closing an untouched editor wrote a configuration");
  await reload();
  check("reloaded without editing", await evaluate(configState), null, ["codex"]);

  await editorAction(evaluate, editButton);
  await chooseClient(evaluate, "secondary", "antigravity");
  const draft = await evaluate(configState);
  check("selected a draft", draft, null, ["codex"]);
  if (draft.draft.secondary !== "antigravity" || draft.search !== start.search) fail("selecting the draft applied before saving");
  await editorAction(evaluate, saveButton);
  const saved = await evaluate(configState);
  check("saved a different client", saved, "antigravity", ["codex", "antigravity"], ["codex", "antigravity", "claude"]);
  if (new URLSearchParams(saved.search).get("rdSecondary") !== "antigravity") fail("explicit save did not persist the second client");
  await reload();
  check("reloaded the saved different client", await evaluate(configState), "antigravity", ["codex", "antigravity"], ["codex", "antigravity", "claude"]);

  await editorAction(evaluate, editButton);
  if ((await evaluate(configState)).draft.secondary !== "antigravity") fail("the reopened editor lost the saved selection");
  await chooseClient(evaluate, "secondary", "codex");
  await editorAction(evaluate, saveButton);
  check("saved a duplicate", await evaluate(configState), "codex", ["codex"]);
  await reload();
  check("reloaded the saved duplicate", await evaluate(configState), "codex", ["codex"]);
  regressions.push({ run: run.id, migration: observed });
}

async function checkNavigation(run, evaluate, navigate, ready) {
  const fail = (text) => problems.push(`${run.id}: ${text}`);
  const linkTo = (surface) => evaluate(`[...document.querySelectorAll(".stage-nav a")].find((link)=>new URL(link.href).searchParams.get("surface")===${JSON.stringify(surface)})?.href`);
  const originalUrl = await evaluate("location.href");
  const original = await evaluate(snapshotGallery);
  const compareUrl = await linkTo("widget-readability");
  if (!compareUrl || original === "[]") return fail("ordinary gallery or compare link missing");
  await navigate(compareUrl);
  await ready('html[data-rd="ready"]');
  const incoming = await evaluate("location.href");
  const legacy = run.query.agy === "legacy_usage";
  const release = checkSameRelease(await evaluate("window.__rdAudit()"), legacy, fail);
  if (ordinaryScope(incoming) !== ordinaryScope(originalUrl)) fail("entry changed the ordinary gallery scope");
  const galleryUrl = await linkTo("widgets");
  if (!galleryUrl || [...new URL(galleryUrl).searchParams.keys()].some((key) => /^rd[A-Z]/.test(key))) return fail("return link leaked a comparison parameter");
  await navigate(galleryUrl);
  await ready(gallerySelector);
  const returned = await evaluate(snapshotGallery);
  if (ordinaryScope(galleryUrl) !== ordinaryScope(originalUrl) || original !== returned) fail("return changed the ordinary Widget data or labels");
  regressions.push({ run: run.id, ordinary: ordinaryScope(originalUrl), release, cardsCompared: JSON.parse(original).length });
}

async function visit(run) {
  const { targetId } = await send("Target.createTarget", { url: "about:blank", newWindow: true });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  const call = (method, params) => send(method, params, sessionId);
  const evaluate = async (expression) => {
    const { result, exceptionDetails } = await call("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
    if (exceptionDetails) throw new Error(exceptionDetails.exception?.description ?? exceptionDetails.text);
    return result.value;
  };
  const navigate = (url) => call("Page.navigate", { url });
  const ready = async (selector) => {
    const rendered = await evaluate(`new Promise((done)=>{const t=Date.now();const poll=()=>{if(document.querySelector(${JSON.stringify(selector)}))done(true);else if(Date.now()-t>20000)done(false);else setTimeout(poll,50)};poll()})`);
    if (!rendered) throw new Error(`missing ${selector}: ${await evaluate("JSON.stringify(window.__rdErrors.slice(0,3))+' '+location.search")}`);
    await evaluate("document.fonts.ready.then(()=>new Promise((done)=>setTimeout(done,300)))");
  };
  try {
    const size = (height) => call("Emulation.setDeviceMetricsOverride", { width: 1500, height, deviceScaleFactor: 2, mobile: false });
    await size(2000);
    await call("Page.enable");
    await call("Page.addScriptToEvaluateOnNewDocument", {
      source: `window.__rdErrors=[];addEventListener("error",(event)=>window.__rdErrors.push(String(event.message)));addEventListener("DOMContentLoaded",()=>{const s=document.createElement("style");s.textContent=${JSON.stringify(HIDE)};document.head.append(s)})`,
    });
    await navigate(`${pathToFileURL(preview).href}?${new URLSearchParams(run.query)}`);
    if (run.expect?.nav) {
      await ready(gallerySelector);
      await checkNavigation(run, evaluate, navigate, ready);
      return;
    }
    await ready('html[data-rd="ready"]');
    const startConfig = run.expect?.preset ? await evaluate(configState) : null;
    if (startConfig) await editorAction(evaluate, editButton);
    const pageHeight = await evaluate("Math.ceil(document.documentElement.scrollHeight)");
    if (run.shots.length && pageHeight > 2000) {
      await size(pageHeight + 40);
      await evaluate("new Promise((done)=>setTimeout(done,300))");
    }
    const audit = await evaluate("window.__rdAudit()");
    checkRun(run, audit);
    if (run.query.rdCase === "quota-freshness") {
      const readings = checkReadingTimes(run, audit);
      const tree = await call("Accessibility.getFullAXTree");
      const articles = new Set(tree.nodes.filter((node) => !node.ignored && node.role?.value === "article").map((node) => node.name?.value));
      if (!readings.every(({label}) => articles.has(label))) problems.push(`${run.id}: a reading time is missing from the accessible card name`);
      regressions.push({ run: run.id, readings });
    }
    if (run.query.rdCase === "usage-edge" || run.expect === "matrix") {
      const finding = checkUsageRepair(run, audit);
      if (run.query.rdCase === "usage-edge") {
        const tree = await call("Accessibility.getFullAXTree");
        const present = new Set(tree.nodes.filter((node) => !node.ignored).map((node) => node.name?.value));
        const expected = [...finding.trends, ...finding.calendars].map((item) => item.label);
        finding.accessibleNames = expected.filter((label) => present.has(label));
        if (finding.accessibleNames.length !== expected.length) problems.push(`${run.id}: chart or calendar accessibility name is missing`);
      }
      regressions.push(finding);
    }
    if (run.expect?.compare === "mixedToday") {
      const tree = await call("Accessibility.getFullAXTree");
      const names = tree.nodes.filter((node) => !node.ignored).map((node) => node.name?.value);
      const zh = audit.lang === "zh-Hans";
      const expected = zh ? ["大于零，按精度显示为 0%", "无需计价的调用"] : ["Above zero, shown as 0%", "Nothing to price"];
      if (!expected.every((name) => names.includes(name))) problems.push(`${run.id}: XL accessible names are missing for a rounded positive or an empty denominator`);
      regressions.push({ run: run.id, accessibleNames: expected.filter((name) => names.includes(name)) });
    }
    for (const shot of checkOnly ? [] : run.shots) {
      const clip = await evaluate(`(()=>{const n=document.querySelector(${JSON.stringify(shot.selector)});if(!n)return null;const r=n.getBoundingClientRect();return{x:Math.max(0,Math.floor(r.left+scrollX)-8),y:Math.max(0,Math.floor(r.top+scrollY)-8),width:Math.ceil(r.width)+16,height:Math.ceil(r.height)+16}})()`);
      if (!clip) throw new Error(`nothing matches ${shot.selector}`);
      let last = null;
      let saved = false;
      for (let tries = 0; tries < 40 && !saved; tries += 1) {
        const { data } = await call("Page.captureScreenshot", { format: "png", clip: { ...clip, scale: 1 }, captureBeyondViewport: true });
        if (data === last) {
          writeFileSync(join(out, `${shot.name}.png`), paletted(Buffer.from(data, "base64")));
          written.push(`${shot.name}.png`);
          saved = true;
        }
        last = data;
        if (!saved) await new Promise((done) => setTimeout(done, 350));
      }
      if (!saved) throw new Error(`screenshot ${shot.name} never settled`);
    }
    const reload = async () => {
      await call("Page.reload");
      await ready('html[data-rd="ready"]');
    };
    if (["unknownPrimary", "missingSecondary"].includes(run.expect?.preset)) await checkConfigEdits(run, startConfig, evaluate, reload);
    if (["xlMissingPrimary", "xlMissingSecondary"].includes(run.expect?.preset)) await checkXLConfigEdits(run, startConfig, evaluate, reload);
  } finally {
    await send("Target.closeTarget", { targetId }).catch(() => {});
  }
}

if (!checkOnly) mkdirSync(out, { recursive: true });
chromeVersion = (await send("Browser.getVersion")).product;
const queue = RUNS.filter((run) => !only || only.test(run.id));
const total = queue.length;
await Promise.all(Array.from({ length: 4 }, async () => {
  for (let run = queue.shift(); run; run = queue.shift()) await visit(run).catch((error) => problems.push(`${run.id}: ${error.message}`));
}));
socket.close();
const closed = new Promise((done) => chrome.once("exit", done));
chrome.kill();
await closed;
rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });

/* ------------------------------------------------------------------ 结果 */

const sha = (path) => createHash("sha256").update(readFileSync(path)).digest("hex");
const unique = (items, key) => [...new Map(items.map((item) => [key(item), item])).values()];
const worst = (items, pick) => (items.length ? Math.min(...items.map(pick).filter((value) => value != null)) : null);
// 页面并发载入，先到先记；按条目名排好再去重，结果与载入顺序无关。
for (const list of [inventory.belowTarget, inventory.truncated, inventory.conflicts, inventory.pairs]) {
  list.sort((left, right) => left.run.localeCompare(right.run) || left.card.localeCompare(right.card));
}
problems.sort();
const candidateTracks = {
  count: inventory.candidateContrast.length,
  edgeVsBackdropMin: worst(inventory.candidateContrast, (item) => item.edge),
  fillVsFaceMin: worst(inventory.candidateContrast, (item) => item.fill),
  heightMin: worst(inventory.candidateContrast, (item) => item.height),
};
const result = {
  kind: "macos-widget-readability-checks-v1",
  browser: chromeVersion,
  limits: "Chrome rendering of the shared web prototype on synthetic data. Not a macOS native canvas, real host, system widget editor or real upgrade; the extra-large canvas is an approximation.",
  runs: total,
  problems,
  summary: summary.sort((left, right) => left.run.localeCompare(right.run)),
  regressions: regressions.sort((left, right) => left.run.localeCompare(right.run)),
  belowTarget: unique(inventory.belowTarget, (item) => `${item.card}|${item.size}|${item.texts.join()}`).sort((left, right) => left.card.localeCompare(right.card) || left.size - right.size),
  truncated: unique(inventory.truncated, (item) => `${item.card}|${item.text}`),
  conflicts: unique(inventory.conflicts, (item) => item.card),
  currentTracks: {
    count: inventory.contrast.length,
    edgeVsBackdropMin: worst(inventory.contrast, (item) => item.edge),
    fillVsFaceMin: worst(inventory.contrast, (item) => item.fill),
    heightMin: worst(inventory.contrast, (item) => item.height),
  },
  candidateTracks,
  pairs: unique(inventory.pairs.filter((item) => /-zh-light$/.test(item.run) && !/mono/.test(item.run)), (item) => item.card),
};
for (const problem of problems) console.log(`FAIL ${problem}`);
console.log(`${total} pages ${checkOnly ? "checked" : "rendered"}, ${problems.length} problems, ${result.belowTarget.length} below-target entries, ${result.conflicts.length} conflicts`);
if (!checkOnly && (!only || option("--out"))) writeFileSync(join(out, "checks.json"), `${JSON.stringify(result, null, 2)}\n`);
if (!checkOnly && !only) {
  const sources = ["Readability.jsx", "ReadabilityTrack.jsx", "readability.css", "readability.js", "readability.test.js", "readabilityAudit.js", "readabilityData.js", "Widgets.jsx", "ModelLabel.jsx", "Stage.jsx", "data.js", "main.jsx"]
    .map((name) => join(root, "src", name));
  const files = [...sources, join(root, "tools/widget-readability.mjs"), join(root, "README.md"), join(root, "package.json"),
    join(out, "checks.json"), ...[...new Set(written)].sort().map((name) => join(out, name))];
  const manifest = { kind: "macos-widget-readability-specimen-v1", files: files.map((path) => ({ path: relative(repo, path), sha256: sha(path) })) };
  writeFileSync(join(out, "manifest.json"), `${JSON.stringify(manifest, null, 2)}\n`);
}
process.exit(problems.length > 0 ? 1 : 0);
