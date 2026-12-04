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
