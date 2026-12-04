export const pickerClients = ["codex", "claude"];

export function providerSwitchTargetID({ client, provider, credential, viaWrapper }) {
  return [client, provider, credential ?? "", viaWrapper ? "via" : "direct"].join("\0");
}

const searchText = (value) => value.normalize("NFKC").toLowerCase();

function groupOptions(provider, options) {
  const readyOptions = options.filter((option) => option.ready);
  const directOption = readyOptions.length === 1 ? readyOptions[0] : null;
  const disclosedOptions = directOption ? options.filter((option) => !option.ready)
    : options.length > 1 ? options : [];
  return { provider, options, readyOptions, directOption, disclosedOptions };
}

export function projectProviderSwitchPicker({
  client, routes, options = [], query = "", filter = "available", pending = null,
  operation = { kind: "idle" }, schema = false, lastRead = false,
}) {
  const supported = pickerClients.includes(client);
  const currentRoute = supported ? routes?.find((route) => route.client === client) ?? null : null;
  const terms = searchText(query).split(/\s+/u).filter(Boolean);
  const grouped = new Map();
  for (const option of options) {
    if (!supported || option.client !== client || option.provider === currentRoute?.provider) continue;
    if (!grouped.has(option.provider)) grouped.set(option.provider, []);
    grouped.get(option.provider).push(option);
  }
  const available = [];
  const unavailable = [];
  for (const [provider, group] of grouped) {
    const name = searchText(provider);
    const matches = group.filter((option) => {
      const credential = searchText(option.credential ?? "");
      return terms.every((term) => name.includes(term) || credential.includes(term));
    });
    if (!matches.length) continue;
    const matched = groupOptions(provider, matches);
    if (matched.readyOptions.length === 0) unavailable.push(matched);
    else available.push(filter === "available" ? groupOptions(provider, matched.readyOptions) : matched);
  }
  const idle = operation.kind === "idle";
  return {
    currentRoute,
    available,
    unavailable,
    allCount: available.length + unavailable.length,
    hasGroups: grouped.size > 0,
    allowsBrowsing: idle || operation.kind === "succeeded",
    allowsChoosing: idle && supported && routes != null && !schema,
    confirmingTarget: idle && pending?.client === client ? pending : null,
    operation,
    hasRetryableResult: operation.kind === "failed" || operation.kind === "indeterminate",
    showsLastRead: lastRead || operation.kind === "indeterminate",
  };
}

const routeFor = ({ client, provider, viaWrapper }) => ({ client, provider, viaWrapper });

export function providerReadRoutes(routes, overrides) {
  const remaining = { ...overrides };
  const published = routes.map((route) => {
    const accepted = remaining[route.client] ?? route;
    delete remaining[route.client];
    return accepted;
  });
  return [...published, ...Object.values(remaining)];
}

export function initialProviderSwitchSession(scenario, target) {
  const operation = { kind: "idle" };
  const state = { operation, readback: null, overrides: {} };
  switch (scenario) {
    case "progress": return { ...state, operation: { kind: "inFlight", target } };
    case "pending-readback": return { ...state, operation: { kind: "succeeded", target }, readback: { kind: "waiting" } };
    case "readback-failed": return { ...state, readback: { kind: "failed" } };
    case "failed": return { ...state, operation: { kind: "failed", target, code: "state_busy" } };
    case "indeterminate": return { ...state, operation: { kind: "indeterminate", target } };
    case "indeterminate-read":
      return { ...state, operation: { kind: "indeterminate", target }, overrides: { [target.client]: routeFor(target) } };
    default: return state;
  }
}

export function providerSwitchTransition(state, event) {
  const { operation, readback } = state;
  switch (event.type) {
    case "confirm":
      if (operation.kind !== "idle") return state;
      return { ...state, operation: { kind: "inFlight", target: event.target, simulated: true } };
    case "retry":
      if (!["failed", "indeterminate"].includes(operation.kind)) return state;
      return { ...state, operation: { kind: "inFlight", target: operation.target, simulated: true } };
    case "receipt": {
      if (operation !== event.request || operation.kind !== "inFlight") return state;
      const next = { kind: event.kind, target: operation.target, code: event.code };
      return { ...state, operation: next,
        readback: event.kind === "failed" ? readback : { kind: "waiting", operation: next, simulated: true } };
    }
    case "readback": {
      if (readback !== event.request || readback?.kind !== "waiting") return state;
      const { target } = readback.operation;
      const next = operation === readback.operation && operation.kind === "succeeded" ? { kind: "idle" } : operation;
      return { ...state, operation: next, readback: event.failed ? { kind: "failed" } : null,
        overrides: event.failed ? state.overrides : { ...state.overrides, [target.client]: routeFor(target) } };
    }
    case "dismiss":
      return operation.kind === "inFlight" ? state : { ...state, operation: { kind: "idle" } };
    default: return state;
  }
}
