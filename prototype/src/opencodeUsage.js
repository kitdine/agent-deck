// Synthetic facts shared by the OpenCode CLI, popover and Widget specimens.
export const openCodeClients = ["all", "codex", "claude", "antigravity", "opencode"];
export const openCodePeriods = ["today", "7d", "30d"];
export const signalWarning = "Work signals unavailable for OpenCode.";

const current = [
  { provider: "provider-a", columns: [40, 10, 2, 24, 0], priced: true },
  { provider: "provider-b", columns: [60, 14, 1, 40, 0], priced: false },
];
const removed = { provider: "provider-a", columns: [25, 4, 0, 10, 0], priced: true };
const sum = (values) => values.reduce((total, value) => total + value, 0);
const addColumns = (rows) => [0, 1, 2, 3, 4].map((index) => sum(rows.map(({ columns }) => columns[index])));
const weighted = (part, total) => total ? part / total * 100 : 0;
const date = new Date(Date.UTC(2026, 7, 18));
const labels = ["Input", "Output", "Reasoning", "Cache read", "Cache write"];

export const ledgerTotal = sum(addColumns([...current, removed]));
export const currentTotal = sum(addColumns(current));
export const otherClients = [
  { client: "codex", tokens: 350, cost: 0.30, calls: 2 },
  { client: "claude", tokens: 300, cost: 0.20, calls: 2 },
  { client: "antigravity", tokens: 260, cost: 0.10, calls: 1 },
];

// Synthetic USD per million tokens, not a real catalog entry or a bill.
const rates = [2000, 2000, 2000, 2000, 2000];
const catalogUSD = (rows) => sum(addColumns(rows.filter(row => row.priced))
  .map((quantity, i) => quantity * rates[i])) / 1_000_000;

export function openCodeView(client, period, scenario = "current", surface = "menu") {
  const active = scenario !== "legacy" && scenario !== "zero";
  const unavailable = client === "opencode" && scenario === "legacy";
  const facts = active ? [...current, removed] : [];
  const calls = client === "opencode" ? facts.length : (otherClients.find((item) => item.client === client)?.calls ?? 5 + facts.length);
  const priced = client === "opencode" ? facts.filter((event) => event.priced).length : calls - Number(client === "all" && active);
  const openRows = current.map((event, index) => ({
    client: "opencode", model: "model-x", provider: event.provider, tone: index ? "model-b" : "model-a",
    tokens: active ? sum(event.columns) + (event.provider === removed.provider ? sum(removed.columns) : 0) : 0,
    calls: active ? (event.provider === removed.provider ? 2 : 1) : 0,
    cost: event.priced && surface === "menu" ? catalogUSD(facts.filter(row => row.provider === event.provider)) : null,
    status: event.priced && surface === "menu" ? "exact" : "none", reasons: event.priced ? [] : ["model_unresolved"],
  })).filter((row) => row.calls > 0);
  const clients = [...otherClients, { client: "opencode", tokens: active ? ledgerTotal : 0, cost: surface === "widget" ? null : catalogUSD(facts), calls: facts.length }];
  const selection = clients.filter((item) => client === "all" || item.client === client);
  const providerOnly = surface === "widget" && client === "opencode";
  const cost = providerOnly ? null : Number(sum(selection.map((item) => item.cost)).toFixed(6));
  const tokens = sum(selection.map((item) => item.tokens));
  const status = providerOnly || unavailable ? "none" : priced === calls ? "exact" : "partial";
  const [input, output, reasoning, cacheRead, cacheWrite] = addColumns(facts);
  const includesOpenCode = active && selection.some((item) => item.client === "opencode");
  const otherTokens = tokens - (includesOpenCode ? ledgerTotal : 0);
  const parts = client === "opencode" || client === "all" ? [input + otherTokens, output + reasoning, cacheRead, cacheWrite] : [tokens, 0, 0, 0];
  const mix = ["input", "output", "cacheRead", "cacheWrite"].map((key, index) => ({
    key, tokens: parts[index], value: parts[index], hour: 0, tone: ["model-a", "model-b", "model-c", "warn"][index],
    share: weighted(parts[index], tokens),
  }));
  const models = [...selection.filter((item) => item.client !== "opencode").map((item) => ({
    ...item, model: `${item.client}-model`, tone: "model-c", status: "exact", reasons: [],
  })), ...((client === "all" || client === "opencode") ? openRows : [])].map((row) => ({
    ...row, share: weighted(row.tokens, tokens),
  }));
  const totals = { status, tokens, events: calls, sessions: calls ? selection.filter((row) => row.calls > 0).length : 0, cost,
    input: parts[0], output: parts[1], cacheRead: parts[2], cacheWrite: parts[3] };
  const observation = (seen) => seen ? totals : { ...totals, tokens: 0, cost: 0, events: 0, sessions: 0 };
  const daily = Array.from({ length: 90 }, (_, index) => {
    const day = new Date(date);
    day.setUTCDate(date.getUTCDate() - 89 + index);
    const item = observation(index === 89);
    return { iso: day.toISOString().slice(0, 10), date: day, totals: item, value: item.cost,
      costIncomplete: index === 89 && status !== "exact" && tokens > 0 };
  });
  const days = { today: 1, "7d": 7, "30d": 30 }[period];
  const window = daily.slice(-days);
  const chart = period === "today" ? Array.from({ length: 24 }, (_, hour) => ({
    key: hour, hour, kind: "hour", totals: observation(hour === 14), cost: observation(hour === 14).cost,
  })) : window.map((day) => ({ ...day, key: day.iso, cost: day.value, kind: "day" }));
  const coverage = weighted(priced, calls);
  const quality = ["determinable", "inferred", "unattributed"].map((key, index) => ({
    quality: key, key, status, cost: index ? 0 : cost, share: cost == null ? null : index ? 0 : 100,
    tokens: index === (cost == null ? 2 : 0) ? tokens : 0,
  }));
  const identifiers = active && (client === "all" || client === "opencode") ? ["provider-b / model-x"] : [];
  return {
    client, period, totals, status, factor: 1, unavailable, chart, daily, window, models, quality, tiers: [], providerQuality: [],
    pricingComplete: status === "exact", hasCostEstimate: cost != null,
    pricing: { pricedEvents: priced, unpricedEvents: calls - priced, coverage, identifiers, reasons: [] },
    averagePerDay: (cost ?? 0) / days, peak: daily.at(-1), sessions: { projects: totals.sessions, project: client === "opencode" && active ? "Project Alpha" : null },
    tokenMix: mix, cacheHitShare: weighted(cacheRead, tokens),
    breakdown: { client, period, missing: unavailable, models, totals, mix, quality, tiers: [],
      providers: [], clients, coverage: { share: coverage, unpriced: identifiers } },
  };
}

export function comparisonSpecimen(scenario) {
  const clients = Object.fromEntries(openCodeClients.slice(1).map((client) => {
    const view = openCodeView(client, "today", scenario, "widget");
    const { tokens, events, cost } = view.totals;
    return [client, view.unavailable ? undefined : {
      periods: { available: true, item: { period: "today", totals: {
        tokens, events, pricing_complete: view.pricingComplete,
        provider_cost: cost == null ? null : String(cost), known_provider_cost: String(cost ?? 0),
      } } },
      pricing: { available: true, item: { period: "today", priced_events: view.pricing.pricedEvents, unpriced_events: view.pricing.unpricedEvents } },
      series: { available: true, kind: "hour", items: view.chart.map((item) => ({ hour: item.hour, tokens: item.totals.tokens })) },
    }];
  }));
  return { period: "today", refresh: "normal", generatedAgoMinutes: 0, clients };
}

export const observationUTC = "2026-08-18T14:01:00Z";
export const cachedUTC = "2026-12-19T14:00:00Z";
const zone = "America/Los_Angeles";
export function localInstant(instant) {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: zone, year: "numeric", month: "2-digit", day: "2-digit",
    hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23",
  }).formatToParts(new Date(instant));
  const t = Object.fromEntries(parts.map(({ type, value }) => [type, value]));
  return `${t.year}-${t.month}-${t.day} ${t.hour}:${t.minute}:${t.second} ${zone}`;
}

export function openCodeTranscript() {
  const view = openCodeView("opencode", "today");
  const cumulative = [120, 19, 3, 64, 0];
  const attributed = addColumns(current);
  const signed = (value) => value > 0 ? `+${value}` : String(value);
  return {
    stats: [
      "📊 USAGE STATS · TODAY",
      `Aug 18, 2026 - Aug 18, 2026 · ${zone} · hour · tokens · 3 events`,
      "",
      "┌" + "─".repeat(39) + "┬" + "─".repeat(40) + "┐",
      `│ ${"TOKENS".padEnd(37)} │ ${"COST".padEnd(38)} │`,
      `│ ${String(view.totals.tokens).padEnd(37)} │ ${("≈$" + view.totals.cost.toFixed(2)).padEnd(38)} │`,
      "├" + "─".repeat(39) + "┼" + "─".repeat(40) + "┤",
      `│ ${"SESSIONS".padEnd(37)} │ ${"AVG COST / SESSION".padEnd(38)} │`,
      `│ ${String(view.totals.sessions).padEnd(37)} │ ${("≈$" + (view.totals.cost / view.totals.sessions).toFixed(2)).padEnd(38)} │`,
      "├" + "─".repeat(39) + "┼" + "─".repeat(40) + "┤",
      `│ ${"PEAK TOKENS".padEnd(37)} │ ${"PRICED EVENTS".padEnd(38)} │`,
      `│ ${String(view.totals.tokens).padEnd(37)} │ ${(view.pricing.coverage.toFixed(2) + "%").padEnd(38)} │`,
      "└" + "─".repeat(39) + "┴" + "─".repeat(40) + "┘",
      "",
      "MAPPED   provider-a/model-x → catalog-x · 2 calls · response fact, per response",
      "UNPRICED provider-b/model-x (no price for this model)",
      "",
      "⚠ WARNINGS " + "─".repeat(69), `! ${signalWarning}`,
    ].join("\n"),
    reconcile: [
      "OpenCode usage — All history — Session", `Source: current  As of: ${localInstant(observationUTC)}`,
      "", "session-02 (Project Alpha · project-01)", "Token column   Database total   Attributed   Difference",
      ...labels.map((label, index) => `${label.padEnd(14)}${String(cumulative[index]).padStart(15)}${String(attributed[index]).padStart(13)}${signed(cumulative[index] - attributed[index]).padStart(13)}`),
      "Comparison: mixed", "Difference = database total - attributed.",
      "Retained usage (separate): Input 25; Output 4; Reasoning 0; Cache read 10; Cache write 0",
      "Coverage: 0 pending, 0 unattributed, 0 without a usage date", "Page 1 · 1 result",
    ].join("\n"),
  };
}
