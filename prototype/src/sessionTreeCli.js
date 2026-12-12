// Five synthetic session nodes and two Guardian responses share the terminal and JSON specimens.
const sessions = [
  { id: "P", parent: null, role: "root", first: "10:01", last: "10:10", input: 100, cached: 40, output: 20, cents: 4 },
  { id: "G", parent: "P", role: "guardian", first: "10:02", last: "10:06", input: 30, cached: 20, output: 3, cents: 0 },
  { id: "C", parent: "P", role: "spawn", first: "10:04", last: "10:08", input: 50, cached: 10, output: 5, cents: 3 },
  { id: "R", parent: "C", role: "review", first: "10:05", last: "10:07", input: 15, cached: 5, output: 2, cents: 2 },
  { id: "F", parent: null, role: "root", first: "09:58", last: "10:00", input: 60, cached: 20, output: 6, cents: 5 },
];

const byID = new Map(sessions.map((node) => [node.id, node]));
const childrenOf = (node, nodes = sessions) => nodes.filter((child) => child.parent === node.id);
const descendantsOf = (node, nodes = sessions) => childrenOf(node, nodes).flatMap((child) => [child, ...descendantsOf(child, nodes)]);
const model = (node) => node.role === "guardian" ? "codex-auto-review" : "gpt-5.6";
const capitalized = (word) => word[0].toUpperCase() + word.slice(1);
const role = (node) => node.parent ? ` ${capitalized(node.role)}` : "";
const timestamp = (time) => new Date(`2026-12-08T${time}:00-08:00`).toISOString();
const money = (cents) => (cents / 100).toFixed(2);
const partialWarning = "PARTIAL: Some session links are unavailable.";
const treeWarning = "session_tree_unresolved";
const reindexWarning = "session_tree_reindex_required";
const reindexCopy = "PARTIAL: Session tree index needs a rescan.";
const classificationWarning = "PARTIAL coverage: origin_source_unavailable";
const combinedWarning = "PARTIAL: classification and tree coverage";
const referenceZone = "America/Los_Angeles";
const usageMinWidth = 48;
const modelUnresolved = "model_unresolved";
const responseWarning = "session_tree_response_conflict";
const responseCopy = "PARTIAL: Conflicting response usage.";

const guardianResponses = [
  { id: "Q", requester: "P", at: "10:06", input: 10, cached: 3, output: 2, cents: 0, model: "codex-auto-review" },
  { id: "A", requester: "C", at: "10:08", input: 20, cached: 5, output: 4, cents: null, pricingReasons: [modelUnresolved] },
];
const linkedResponses = guardianResponses.map((call) => call.id === "Q" ? { ...call, executor: "G" } : call);
const pricedResponses = linkedResponses.map((call) => call.id === "A"
  ? { ...call, model: "gpt-5.6", cents: 2, pricingReasons: [] } : call);
const unlinkedSessions = [byID.get("F"), { ...byID.get("G"), treeWarning }];
const legacySessions = [byID.get("F"), { ...byID.get("G"), id: "L", parent: null, role: "unknown", treeWarning: reindexWarning }];
const sessionsWithoutOwn = sessions.map((node) => ["P", "F"].includes(node.id) ? { ...node, noOwn: true } : node);
const guardianOnly = [{ id: "F-guardian", requester: "F", at: "09:59", input: 10, cached: 2, output: 1, cents: 0 }];
const browserStress = [...sessions,
  { id: "U", parent: null, role: "root", classification: "Unknown", last: "09:57" },
  { id: "D", parent: "R", role: "spawn", last: "10:06" },
  { id: "L", parent: "D", role: "guardian", last: "10:06", title: "逐笔核对压缩后会话的归属与已知用量" },
  { id: "J", parent: "L", role: "review", last: "10:06" },
];

function specimenThreadID(node) {
  const number = "PCRGFUDLJ".indexOf(node.id) + 1;
  return `${number}0000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
}

function ancestry(node) {
  const chain = [];
  for (let parent = byID.get(node.parent); parent; parent = byID.get(parent.parent)) {
    chain.push(parent);
  }
  return chain;
}

function callsOf(node, responses) {
  const { input, cached, output, cents } = node;
  const own = { at: node.first, input, cached, output, cents, model: model(node) };
  return [...(node.noOwn ? [] : [own]), ...responses.filter((call) => call.executor === node.id)]
    .sort((left, right) => left.at.localeCompare(right.at));
}

function sum(calls) {
  const totals = { events: calls.length, priced: 0, input: 0, cached: 0, output: 0, cents: 0,
    unpriced: new Set(), unpricedModels: new Set(), reasons: new Set() };
  for (const call of calls) {
    totals.input += call.input;
    totals.cached += call.cached;
    totals.output += call.output;
    for (const reason of call.pricingReasons ?? []) totals.reasons.add(reason);
    if (call.cents === null) {
      if (call.model) totals.unpricedModels.add(call.model);
      if (call.input) totals.unpriced.add("input_tokens");
      if (call.cached) totals.unpriced.add("cached_input_tokens");
      if (call.output) totals.unpriced.add("output_tokens");
    } else {
      totals.priced++;
      totals.cents += call.cents;
    }
  }
  return totals;
}

function usageScope(node, { responses = guardianResponses, warning = node.treeWarning, nodes = sessions, occurrences = [] } = {}) {
  const linksMissing = Boolean(warning);
  const descendants = linksMissing ? [] : descendantsOf(node, nodes);
  const treeNodes = new Set([node, ...descendants].map((member) => member.id));
  const executionGaps = new Set(occurrences.map((fact) => fact.executor).filter(Boolean));
  const selfGap = executionGaps.has(node.id);
  const descendantGap = descendants.some((child) => executionGaps.has(child.id));
  const guardianGap = occurrences.some((fact) => !fact.executor && treeNodes.has(fact.requester));
  const treeGap = selfGap || descendantGap || guardianGap;
  const own = callsOf(node, responses);
  const descendantsOwn = descendants.flatMap((child) => callsOf(child, responses));
  const guardian = responses.filter((call) => !call.executor && treeNodes.has(call.requester));
  const slice = (label, calls, partial) => ({ label, partial, totals: partial && !calls.length ? null : sum(calls) });
  const total = slice("TOTAL", [...own, ...descendantsOwn, ...guardian], linksMissing || treeGap);
  if (warning === reindexWarning) total.totals = null;
  return {
    own, selfGap, descendants, warning,
    warnings: [...(warning ? [warning] : []), ...(treeGap ? [responseWarning] : [])],
    slices: [slice("SELF", own, selfGap), slice("DESCENDANTS", descendantsOwn, linksMissing || descendantGap),
      ...(guardian.length || guardianGap ? [slice("GUARDIAN", guardian, guardianGap)] : []), total],
  };
}

function usageFields(totals, partial = false) {
  const known = money(totals.cents);
  const complete = !partial && totals.priced === totals.events;
  const hasKnown = totals.priced > 0 || complete;
  const amount = complete ? known : null;
  const api = {
    currency: "USD", status: complete ? "complete" : hasKnown ? "partial" : "unavailable",
    amount, known_amount: hasKnown ? known : null,
  };
  return {
    tokens: {
      input_tokens: totals.input, cached_input_tokens: totals.cached, output_tokens: totals.output,
      cache_read_tokens: 0, cache_creation_tokens: 0, cache_write_5m_tokens: 0,
      cache_write_1h_tokens: 0, cache_write_tokens: 0,
    },
    catalog_base_cost: amount,
    provider_cost: amount,
    known_catalog_base_cost: known,
    known_provider_cost: known,
    unpriced_components: [...totals.unpriced].sort(),
    pricing: { version: 1, rule_set: "synthetic-fixture", cost: api, api_equivalent: api, provider_estimate: null, reference: null,
      reasons: [...totals.reasons].sort(),
      ...(totals.unpricedModels.size ? { unpriced_models: [...totals.unpricedModels].sort() } : {}) },
  };
}

function summaryFields(totals, partial) {
  const fields = usageFields(totals, partial);
  if (fields.pricing.cost.known_amount === null) {
    fields.known_catalog_base_cost = null;
    fields.known_provider_cost = null;
  }
  return fields;
}

function sessionUsage(node, calls, selfGap = false) {
  return {
    client: node.client ?? "codex", session_id: node.id,
    first_at: calls.length ? timestamp(calls[0].at) : "", last_at: calls.length ? timestamp(calls.at(-1).at) : "",
    ...summaryFields(sum(calls), selfGap), warnings: selfGap ? [responseWarning] : [],
  };
}

function treeUsage(node, { warning, descendants, warnings, slices }) {
  const linksMissing = Boolean(warning);
  const chain = ancestry(node);
  const subtotals = Object.fromEntries(slices.map(({ label, totals, partial }) => (
    [label.toLowerCase(), totals ? { event_count: totals.events, ...summaryFields(totals, partial) } : null]
  )));
  return {
    role: node.role,
    parent_session_id: linksMissing ? null : node.parent,
    root_session_id: linksMissing ? null : (chain.at(-1) ?? node).id,
    depth: linksMissing ? null : chain.length,
    scope: linksMissing ? "unknown" : "work",
    child_count: linksMissing ? null : descendants.filter((child) => child.parent === node.id).length,
    descendant_count: linksMissing ? null : descendants.length,
    coverage: warning === reindexWarning ? "unavailable" : warnings.length ? "partial" : "complete",
    warnings,
    ...subtotals,
  };
}

function envelope(command, data, warnings = []) {
  return { schema_version: 1, command, generated_at: timestamp("10:15"), data, warnings, partial: warnings.length > 0 };
}

function invocationWindow(calls, page) {
  if (page === undefined) return { calls, offset: 0 };
  const offset = page - 1;
  const visible = calls.slice(offset, offset + 1);
  const hasMore = offset + 1 < calls.length;
  const pagination = { page, limit: 1, total: calls.length, shown: visible.length, has_more: hasMore,
    ...(hasMore ? { next_page: page + 1 } : {}) };
  return { calls: visible, offset, pagination };
}

function showJSON(node, partial = false, context = {}) {
  const scope = usageScope(node, { ...context, warning: partial ? treeWarning : undefined });
  const { page } = context;
  const window = invocationWindow(scope.own, page);
  const tree = treeUsage(node, scope);
  const invocations = window.calls.map((call, index) => ({
    sequence: window.offset + index + 1, event_at: timestamp(call.at), model: call.model ?? "",
    ...usageFields(sum([call])), warnings: [],
  }));
  return envelope("session.show", {
    client: "codex", session_id: node.id, model: model(node), source_path: "", project: "demo",
    first_at: timestamp(node.first), last_at: timestamp(node.last), documents: [],
    usage: sessionUsage(node, scope.own, scope.selfGap),
    ...(invocations.length ? { invocations } : {}),
    session_tree: tree,
    ...(window.pagination ? { pagination: {
      documents: { page, limit: 1, total: 0, shown: 0, has_more: false }, invocations: window.pagination,
    } } : {}),
  }, tree.warnings);
}

function sessionRows(nodes, responses, occurrences) {
  return nodes.map((node) => {
    const scope = usageScope(node, { nodes, responses, occurrences });
    return { node, scope, data: { ...sessionUsage(node, scope.own, scope.selfGap), session_tree: treeUsage(node, scope) } };
  }).sort((left, right) => right.data.first_at.localeCompare(left.data.first_at)
    || left.data.session_id.localeCompare(right.data.session_id));
}

function sessionsProjection(nodes, responses, occurrences) {
  const candidates = sessionRows(nodes, responses, occurrences);
  const warnings = [...new Set(candidates.flatMap(({ data }) => data.session_tree.warnings))].sort();
  const rows = candidates.filter(({ scope, data }) => scope.own.length > 0 || (data.session_tree.total?.event_count ?? 0) > 0);
  return { rows, warnings };
}

function sessionsJSON(responses = guardianResponses, nodes = sessions, occurrences = []) {
  const { rows, warnings } = sessionsProjection(nodes, responses, occurrences);
  return envelope("usage.sessions", rows.map(({ data }) => data), warnings);
}

const viewportTitle = "AGENTDECK · SESSION · READ ONLY";
const browserTitle = "AGENTDECK · SESSIONS · READ ONLY";
const usageHelp = "←/→ tabs · ↑/↓ select · q/esc back";
const browserHelp = "←/→ tree · enter open · s scope · q/esc quit";
const graphemes = new Intl.Segmenter("en", { granularity: "grapheme" });

// Scope this width model to the synthetic CLI specimens, including their Han title.
function cellSize(segment) {
  return /[\p{Script=Han}\p{Extended_Pictographic}]/u.test(segment) ? 2 : 1;
}

function cellWidth(text) {
  let width = 0;
  for (const { segment } of graphemes.segment(text)) width += cellSize(segment);
  return width;
}

function fit(text, columns) {
  if (cellWidth(text) <= columns) return text;
  if (columns < 1) return "";
  let remaining = columns - 1;
  let prefix = "";
  for (const { segment } of graphemes.segment(text)) {
    const width = cellSize(segment);
    if (width > remaining) break;
    prefix += segment;
    remaining -= width;
  }
  return `${prefix}…`;
}

function columns(values, widths) {
  return values.map((value, index) => {
    const fitted = fit(value, widths[index]);
    return fitted + " ".repeat(widths[index] - cellWidth(fitted));
  }).join(" ").trimEnd();
}

function sessionCell(entry, width) {
  const { node, depth, marker } = entry;
  const suffix = role(node);
  const depthBudget = Math.max(0, width - marker.length - suffix.length - 2);
  let indent = " ".repeat(Math.min(depth * 2, depthBudget));
  if (depth > 3) {
    const long = `depth ${depth} `;
    const short = `d${depth} `;
    indent = long.length <= depthBudget ? long : short.length <= depthBudget ? short : "";
  }
  const id = fit(specimenThreadID(node), width - indent.length - marker.length - suffix.length);
  return `${indent}${marker}${id}${suffix}`;
}

function browserFrame(expanded, selected, cols, rows, nodes = sessions, coverage = {}) {
  const visible = [];
  const ordered = [...nodes].sort((left, right) => right.last.localeCompare(left.last) || left.id.localeCompare(right.id));
  const roots = ordered.filter((node) => node.parent === null);
  const unknown = roots.filter((node) => node.classification === "Unknown").length;
  function visit(node, depth = 0) {
    const children = ordered.filter((child) => child.parent === node.id);
    const open = expanded.includes(node.id);
    const marker = children.length ? (open ? "[-] " : "[+] ") : "";
    visible.push({ node, depth, marker });
    if (open) children.forEach((child) => visit(child, depth + 1));
  }
  roots.forEach((root) => visit(root));

  const current = visible.findIndex(({ node }) => node.id === selected);
  const compact = cols < 80;
  const warning = coverage.tree && coverage.classification ? combinedWarning
    : coverage.tree ? partialWarning : coverage.classification ? classificationWarning : "";
  const fixedRows = (compact ? 7 : 6) + Number(Boolean(warning));
  const limit = Math.max(1, Math.floor((rows - fixedRows) / (compact ? 2 : 1)));
  const start = Math.max(0, Math.min(current - Math.floor(limit / 2), visible.length - limit));
  const layout = cols >= 118 ? [17, 34, 24, 21, 18] : [17, 18, 13, 10, 16];
  const header = compact
    ? ["  CLASS CLIENT / SESSION", "  MODEL · PROJECT · LAST ACTIVITY"]
    : [`  ${columns(["CLASS CLIENT", "SESSION", "MODEL", "PROJECT", "LAST ACTIVITY"], layout)}`];
  const body = visible.slice(start, start + limit).flatMap((entry) => {
    const { node } = entry;
    const mark = node.id === selected ? "> " : "  ";
    const client = `${node.classification ?? "Work"} codex`;
    return compact
      ? [`${mark}${client}/${sessionCell(entry, cols - mark.length - client.length - 1)}`, `  ${model(node)} · demo · Dec 08 ${node.last}`]
      : [`${mark}${columns([client, sessionCell(entry, layout[1]), model(node), "demo", `Dec 08 ${node.last}`], layout)}`];
  });
  const choice = visible[current];
  const preview = choice.node.title
    ? `SELECTED · depth ${choice.depth} · ${choice.node.title}`
    : `SELECTED · ${fit(specimenThreadID(choice.node), 12)}${role(choice.node)} · Enter for details`;
  return [
    compact ? browserTitle : "AGENTDECK · SESSIONS · INTERACTIVE · READ ONLY",
    `Scope: Work · ${roots.length} sessions · ${unknown} unknown`,
    ...(warning ? [warning] : []), ...header, ...body, preview,
    `row ${current + 1}/${visible.length}`, browserHelp,
  ];
}

function browserEmptyFrame(reindex) {
  return [browserTitle, "Scope: Work · 0 sessions · 0 unknown",
    ...(reindex ? [reindexCopy, "Run: agentdeck session scan"]
      : ["No work sessions in this selection.", "Press s to choose All."]),
    "s scope · q/esc quit"];
}

function overviewFrame(_cols, rows) {
  const node = byID.get("R");
  const id = specimenThreadID(node);
  const header = rows >= 16 ? ["  CLIENT    codex", `  SESSION   ${id}`, `  MODEL     ${model(node)}`, "  PROJECT   demo"]
    : [`  SESSION   ${id}`];
  return [viewportTitle, "[OVERVIEW]  DOCUMENTS  ACTIVITY  TOKENS", ...header,
    `> ROLE      ${capitalized(node.role)}`, `  PARENT    ${specimenThreadID(byID.get(node.parent))}`,
    `  ROOT      ${specimenThreadID(ancestry(node).at(-1))}`, "  SCOPE     Work", `row ${header.length + 1}/${header.length + 4}`, usageHelp];
}

function apiText(report) {
  const api = report?.api_equivalent;
  if (!api || api.status === "unavailable") return "Unavailable";
  const raw = api.status === "partial" ? api.known_amount : api.amount;
  const formatted = Number(raw) > 0 && Number(raw) < 0.01 ? "<$0.01" : `USD ${raw}`;
  return api.status === "partial" ? `≈${formatted}` : formatted;
}

function amount({ totals, partial }) {
  return apiText(totals && usageFields(totals, partial).pricing);
}

function tokenFrame(node, rows, partial = false) {
  const scope = usageScope(node, { warning: partial ? treeWarning : undefined });
  const summary = scope.slices.map((slice) => {
    const { input = "—", cached = "—", output = "—" } = slice.totals ?? {};
    return `${slice.label.padEnd(13)} I ${String(input).padStart(3)}  C ${String(cached).padStart(2)}  O ${String(output).padStart(2)}  ${amount(slice)}`;
  });
  const header = [viewportTitle, "OVERVIEW  DOCUMENTS  ACTIVITY  [TOKENS]", ...(partial ? [partialWarning] : []),
    "I Input · C Cached · O Output", ...summary];
  const calls = scope.own;
  const visible = calls.slice(0, Math.max(0, rows - header.length - 2));
  const body = visible.map((call, index) =>
    `${index === 0 ? "> " : "  "}${index + 1}  ${call.model}  I ${call.input}  C ${call.cached}  O ${call.output}  ${amount({ totals: sum([call]) })}`);
  const count = `${calls.length} invocation${calls.length === 1 ? "" : "s"}`;
  const selection = body.length ? ` · row 1/${calls.length}` : "";
  return [...header, ...body, `Page 1 · ${count}${selection}`, usageHelp];
}

function displayTime(iso) {
  if (!iso) return "";
  return new Date(Date.parse(iso) - 8 * 3600_000).toISOString().slice(0, 19).replace("T", " ");
}

const cacheFields = [
  ["CACHE READ", "cache_read_tokens"], ["CACHE CREATE", "cache_creation_tokens"],
  ["WRITE 5M", "cache_write_5m_tokens"], ["WRITE 1H", "cache_write_1h_tokens"], ["CACHE WRITE", "cache_write_tokens"],
];

function primaryFields(data) {
  const warnings = [...new Set([...data.warnings, ...(data.session_tree?.warnings ?? [])])];
  return [
    ["CLIENT", data.client], ["SESSION", data.session_id],
    [`FIRST (${referenceZone})`, displayTime(data.first_at)], [`LAST (${referenceZone})`, displayTime(data.last_at)],
    ["INPUT", data.tokens.input_tokens], ["CACHED", data.tokens.cached_input_tokens],
    ["OUTPUT", data.tokens.output_tokens], ["COST", apiText(data.pricing)],
    ["STATUS", warnings.join(",") || "none"],
  ];
}

function valueWidths(rows) {
  return (rows[0] ?? []).map((_, index) => Math.max(...rows.map((row) => cellWidth(String(row[index][1])))));
}

function fieldSegments(value, width) {
  const segments = [""];
  for (const { segment } of graphemes.segment(value)) {
    const index = segments.length - 1;
    if (segments[index] && cellWidth(segments[index] + segment) > width) segments.push(segment);
    else segments[index] += segment;
  }
  return segments;
}

function fieldLines(fields, width, profile = []) {
  const lines = [];
  let line = "";
  for (const [index, [label, value]] of fields.entries()) {
    const gap = Math.max(0, (profile[index] ?? 0) - cellWidth(String(value)));
    const field = `${label} ${" ".repeat(gap)}${value}`;
    if (cellWidth(field) > width) {
      if (line) lines.push(line.trimEnd());
      line = "";
      const prefix = `${label} `;
      if (cellWidth(prefix) >= width) lines.push(...fieldSegments(prefix + value, width));
      else lines.push(...fieldSegments(String(value), width - cellWidth(prefix)).map((part, index) => `${index ? "  " : prefix}${part}`));
      continue;
    }
    if (line && cellWidth(`${line}  ${field}`) > width) {
      lines.push(line.trimEnd());
      line = "";
    }
    line = line ? `${line}  ${field}` : field;
  }
  if (line) lines.push(line.trimEnd());
  return lines;
}

function usageRow(data, width, profile) {
  const primary = fieldLines(primaryFields(data), width, profile.primary);
  const cache = cacheFields.map(([label, key]) => [label, data.tokens[key]]);
  return [...primary, ...fieldLines(cache, width - 2, profile.cache).map((line, index) => `${index ? "  " : "↳ "}${line}`)];
}

function usageProfile(data) {
  return { primary: valueWidths(data.map(primaryFields)), cache: valueWidths(data.map((row) => cacheFields.map(([label, key]) => [label, row.tokens[key]]))) };
}

function usageTitle(width) {
  const label = "📚 USAGE SESSIONS ";
  return label + "─".repeat(width - cellWidth(label));
}

function showField(label, value, width) {
  const labelWidth = Math.min(16, Math.max(10, Math.floor(width / 5)));
  const field = fit(label, labelWidth);
  const indent = " ".repeat(labelWidth + 4);
  const prefix = `  ${field}${" ".repeat(labelWidth - cellWidth(field))}  `;
  const budget = width - indent.length;
  const lines = [];
  let line = "";
  for (const word of value.split(" ")) {
    if (cellWidth(word) > budget) {
      if (line) lines.push(line);
      const segments = fieldSegments(word, budget);
      lines.push(...segments.slice(0, -1));
      line = segments.at(-1);
      continue;
    }
    if (line && cellWidth(`${line} ${word}`) > budget) {
      lines.push(line);
      line = "";
    }
    line = line ? `${line} ${word}` : word;
  }
  lines.push(line);
  return lines.map((value, index) => `${index ? indent : prefix}${value}`);
}

const cacheLine = "read 0 · create 0 · write 5m 0 · write 1h 0 · cache write 0";

function showTokenFields(slice, width) {
  const { input = "—", cached = "—", output = "—" } = slice.totals ?? {};
  return [...showField("PRIMARY TOKENS", `input ${input} · cached input ${cached} · output ${output}`, width),
    ...(slice.totals ? showField("CACHE TOKENS", cacheLine, width) : []),
    ...showField("COST", amount(slice), width)];
}

function showText(node, width, context = {}) {
  const scope = usageScope(node, context);
  const [self, ...rollups] = scope.slices;
  const gap = scope.warnings.includes(responseWarning);
  const window = invocationWindow(scope.own, context.page);
  return ["TOKENS", ...(gap ? [responseCopy] : []), self.label, ...showTokenFields(self, width),
    ...showField("WARNINGS", scope.selfGap ? responseWarning : "none", width),
    ...rollups.flatMap((slice) => [slice.label, ...showTokenFields(slice, width)]), "", "INVOCATIONS",
    ...(!window.calls.length ? [fit("No normalized invocations on this page.", width)] : []),
    fit("Sequence numbers are chronological usage positions, not conversation turns.", width),
    ...window.calls.flatMap((call, index) => ["", `INVOCATION #${window.offset + index + 1}`,
      ...showField("EVENT AT", `${displayTime(timestamp(call.at))} ${referenceZone}`, width), ...showField("MODEL", call.model || "—", width),
      ...showTokenFields({ totals: sum([call]) }, width), ...showField("WARNINGS", "none", width)])];
}

function sessionsText(width, responses = guardianResponses, nodes = sessions, occurrences = []) {
  const { rows, warnings } = sessionsProjection(nodes, responses, occurrences);
  const lines = [usageTitle(width)];
  if (warnings.includes(treeWarning)) lines.push(partialWarning);
  if (warnings.includes(reindexWarning)) lines.push(reindexCopy, "Run: agentdeck session scan");
  if (warnings.includes(responseWarning)) lines.push(responseCopy);
  if (!rows.length) return [...lines, warnings.length ? "No measurable usage sessions." : "No usage sessions."];
  const profile = usageProfile(rows.map(({ data }) => data));
  const linked = rows.filter(({ data }) => data.session_tree.root_session_id !== null);
  const unlinked = rows.filter(({ data }) => data.session_tree.root_session_id === null);

  function render({ node, data, scope }, depth) {
    const indent = "  ".repeat(depth);
    if (node.parent) lines.push(`${indent}${capitalized(node.role)}`);
    lines.push(...usageRow(data, width - indent.length, profile).map((line) => indent + line));
    for (const slice of scope.slices.slice(1)) {
      const { input = "—", cached = "—", output = "—" } = slice.totals ?? {};
      lines.push(`${indent}  ${slice.label}`);
      const values = [["INPUT", input], ["CACHED", cached], ["OUTPUT", output], ["COST", amount(slice)]];
      lines.push(...fieldLines(values, width - indent.length - 4).map((line) => `${indent}    ${line}`));
    }
  }

  function visit(row, depth = 0) {
    render(row, depth);
    linked.filter(({ node }) => node.parent === row.node.id).forEach((child) => visit(child, depth + 1));
  }
  linked.filter(({ node }) => node.parent === null).forEach((root) => visit(root));
  if (unlinked.length) {
    lines.push(`UNLINKED SESSIONS · ${unlinked.length}`);
    unlinked.forEach((row) => render(row, 0));
  }
  return lines;
}

const rcReferenceNode = { client: "claude", id: "reference-claude", first: "09:58", input: 60, cached: 20, output: 6, cents: 5 };
const rcReference = sessionUsage(rcReferenceNode, callsOf(rcReferenceNode, []));

function rcReferenceText(width) {
  return [usageTitle(width), ...usageRow(rcReference, width, usageProfile([rcReference]))];
}

export const SESSION_TREE_SIZES = { "40x8": [40, 8], "48x10": [48, 10], "80x24": [80, 24], "120x24": [120, 24] };
const browserCommand = "agentdeck session --interactive";
const showCommand = "agentdeck session show";
const usageCommand = "agentdeck usage sessions";
const parent = byID.get("P");
const guardian = byID.get("G");

// The two observations share a verified source key. Only the separate child evidence can resolve the vector.
const request = { id: "X", requester: "P", at: "10:06", cached: 40, output: 20, cents: null, pricingReasons: [modelUnresolved] };
const disputed = [{ ...request, input: 100 }, { ...request, input: 120 }];
const childEvidence = { ...request, input: 120, executor: "C" };
const priceEvidence = { ...childEvidence, model: "gpt-5.6", cents: 2, pricingReasons: [] };

function conflictFixture(observations, nodes, owner, witness) {
  const vector = (entry) => `${entry.input}/${entry.cached}/${entry.output}`;
  const variants = new Set(observations.map(vector));
  const ownerMatches = witness && (owner.executor ? witness.executor === owner.executor
    : witness.requester === owner.requester && byID.get(witness.executor)?.parent === owner.requester);
  const proved = ownerMatches && nodes.some((node) => node.id === witness.executor)
    && observations.every((entry) => entry.id === witness.id && entry.requester === witness.requester)
    && variants.has(vector(witness));
  const occurrences = !proved && variants.size > 1 ? [{ id: request.id, ...owner }] : [];
  return { nodes, responses: proved ? [witness] : [], occurrences };
}

function coverageSessions(label, { nodes, responses, occurrences }) {
  return { label, command: usageCommand, lines: (width) => sessionsText(width, responses, nodes, occurrences),
    json: () => sessionsJSON(responses, nodes, occurrences) };
}

function coverageShow(label, fixture, page, node = fixture.nodes[0]) {
  const context = { ...fixture, page };
  return { label, command: `${showCommand} ${node.id} --client codex --tokens --page ${page} --limit 1`, excerpt: true,
    lines: (width) => showText(node, width, context), json: () => showJSON(node, false, context) };
}

const parentWithoutOwn = { ...parent, noOwn: true };
const parentExecutor = { executor: "P" };
const childExecutor = { executor: "C" };
const guardianRequester = { requester: "P" };
const conflictOnly = conflictFixture(disputed, [parentWithoutOwn], parentExecutor);
const linkedWithoutOwn = [parentWithoutOwn, { ...byID.get("C"), noOwn: true }];
const bucketNodes = [parent, byID.get("C"), guardian, byID.get("F")];
const bucketParent = conflictFixture(disputed, bucketNodes, parentExecutor);
const bucketChild = conflictFixture(disputed, bucketNodes, childExecutor);
const bucketGuardian = conflictFixture(disputed, bucketNodes, guardianRequester);

export const SESSION_TREE_CASES = {
  roots: { label: "Browser · roots", command: browserCommand, frame: (cols, rows) => browserFrame([], "P", cols, rows) },
  expanded: { label: "Browser · expanded", command: browserCommand, frame: (cols, rows) => browserFrame(["P", "C"], "C", cols, rows) },
  leaf: { label: "Browser · selected Guardian", command: browserCommand, frame: (cols, rows) => browserFrame(["P", "C"], "G", cols, rows) },
  "browser-partial": { label: "Browser · depth and partial coverage", command: browserCommand,
    frame: (cols, rows) => browserFrame(["P", "C", "R", "D"], "L", cols, rows, browserStress, { tree: true }) },
  "browser-combined": { label: "Browser · classification and tree gaps", command: browserCommand,
    frame: (cols, rows) => browserFrame(["P", "C", "R", "D"], "L", cols, rows, browserStress, { tree: true, classification: true }) },
  "browser-reindex": { label: "Browser · zero verified roots", command: browserCommand, frame: () => browserEmptyFrame(true) },
  "browser-scope-empty": { label: "Browser · scope empty", command: browserCommand, frame: () => browserEmptyFrame(false) },
  overview: { label: "Overview · Review", command: `${showCommand} ${specimenThreadID(byID.get("R"))} --client codex --interactive`, frame: overviewFrame },
  tokens: { label: "Tokens · parent", command: `${showCommand} P --client codex --interactive`, frame: (_cols, rows) => tokenFrame(parent, rows) },
  partial: { label: "Tokens · missing links", command: `${showCommand} G --client codex --interactive`, frame: (_cols, rows) => tokenFrame(guardian, rows, true), json: () => showJSON(guardian, true) },
  show: { label: "session show --tokens", command: `${showCommand} P --client codex --tokens`, excerpt: true,
    lines: (width) => showText(parent, width), json: () => showJSON(parent) },
  usage: { label: "usage sessions", command: usageCommand, lines: sessionsText, json: sessionsJSON },
  "usage-reference": { label: "usage sessions · rc.3 reference", command: usageCommand, lines: rcReferenceText,
    json: () => envelope("usage.sessions", [rcReference]) },
  "usage-linked": { label: "usage sessions · Guardian linked", command: usageCommand,
    lines: (width) => sessionsText(width, linkedResponses), json: () => sessionsJSON(linkedResponses) },
  "usage-priced": { label: "usage sessions · Guardian priced", command: usageCommand,
    lines: (width) => sessionsText(width, pricedResponses), json: () => sessionsJSON(pricedResponses) },
  "usage-unlinked": { label: "usage sessions · parent unavailable", command: usageCommand,
    lines: (width) => sessionsText(width, [], unlinkedSessions), json: () => sessionsJSON([], unlinkedSessions) },
  "usage-reindex": { label: "usage sessions · legacy index", command: usageCommand,
    lines: (width) => sessionsText(width, [], legacySessions), json: () => sessionsJSON([], legacySessions) },
  "usage-no-self": { label: "usage sessions · no own calls", command: usageCommand,
    lines: (width) => sessionsText(width, guardianOnly, sessionsWithoutOwn), json: () => sessionsJSON(guardianOnly, sessionsWithoutOwn) },
  "conflict-sessions": coverageSessions("usage sessions · conflict without rows", conflictOnly),
  "conflict-show": coverageShow("session show · unresolved input", conflictOnly, 1),
  "conflict-reverse": coverageShow("session show · reversed observations", conflictFixture([...disputed].reverse(), [parentWithoutOwn], parentExecutor), 1),
  "conflict-mixed": coverageShow("session show · Guardian gap and empty page", bucketGuardian, 2),
  "conflict-linked": coverageSessions("usage sessions · execution confirmed", conflictFixture(disputed, linkedWithoutOwn, guardianRequester, childEvidence)),
  "conflict-priced": coverageSessions("usage sessions · price confirmed", conflictFixture(disputed, linkedWithoutOwn, guardianRequester, priceEvidence)),
  "bucket-parent": coverageSessions("usage sessions · conflict in parent SELF", bucketParent),
  "bucket-parent-page": coverageShow("session show · conflict in parent SELF", bucketParent, 1),
  "bucket-child": coverageSessions("usage sessions · conflict in child SELF", bucketChild),
  "bucket-child-page": coverageShow("session show · only a descendant gap", bucketChild, 2),
  "bucket-guardian": coverageSessions("usage sessions · conflict in Guardian", bucketGuardian),
  "bucket-linked": coverageSessions("usage sessions · Guardian gap resolved", conflictFixture(disputed, bucketNodes, guardianRequester, priceEvidence)),
  "bucket-independent-page": coverageShow("session show · independent root", bucketChild, 1, byID.get("F")),
};

export function sessionTreeSpecimen(state, size) {
  const entry = SESSION_TREE_CASES[state];
  const [requestedColumns, rows] = SESSION_TREE_SIZES[size];
  const columns = entry.command === usageCommand ? Math.max(usageMinWidth, requestedColumns) : requestedColumns;
  const small = entry.frame && (columns < 48 || rows < 10);
  const browser = entry.command === browserCommand;
  const lines = small
    ? [browser ? browserTitle : viewportTitle, `Terminal too small for session ${browser ? "browser" : "detail"}.`,
      "Resize to at least 48x10.", browser ? "q/esc quit" : "q/esc back"]
    : entry.frame ? entry.frame(columns, rows) : entry.lines(columns);
  const printed = entry.frame ? lines.map((line) => fit(line, columns)) : lines.flatMap((line) => {
    if (!line.startsWith("PARTIAL: ") || line.length <= columns) return [line];
    const split = line.lastIndexOf(" ", columns);
    return [line.slice(0, split), `  ${line.slice(split + 1)}`];
  });
  return { command: entry.command, columns, rows: entry.frame ? rows : null, excerpt: entry.excerpt,
    text: printed.join("\n"), json: entry.json?.() };
}
