import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { buildSync } from "esbuild";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { initialProviderSwitchSession, pickerClients, projectProviderSwitchPicker, providerReadRoutes, providerSwitchTargetID, providerSwitchTransition } from "./providerSwitchPicker.js";

// Exercise the shared JSX in React using Vite's JSX transformer. The component's
// stylesheet is loaded by the browser build and is irrelevant to server markup.
const { outputFiles: [bundle] } = buildSync({
  entryPoints: [fileURLToPath(new URL("./ProviderSwitchPicker.jsx", import.meta.url))],
  bundle: true, platform: "node", format: "cjs", external: ["react", "react/*"], jsx: "automatic",
  loader: { ".css": "empty" }, write: false,
});
const pickerModule = { exports: {} };
new Function("require", "module", "exports", bundle.text)(createRequire(import.meta.url), pickerModule, pickerModule.exports);
const { ProviderSwitchPicker } = pickerModule.exports;

const current = { client: "codex", provider: "trusted-route", viaWrapper: false };
const option = (provider, fields = {}) => ({ client: "codex", provider, credential: null, viaWrapper: false, ready: true, ...fields });
const ready = option("relay-hk", { credential: "Team Primary", viaWrapper: true });
const backup = option("relay-hk", { credential: "Backup", ready: false, reasonCode: "credential_missing" });

test("a simulated successful write keeps the published route until the readback is accepted", () => {
  let state = initialProviderSwitchSession("normal", ready);
  state = providerSwitchTransition(state, { type: "confirm", target: ready });
  const pending = state.operation;
  assert.strictEqual(pending.target, ready);
  assert.strictEqual(providerSwitchTransition(state, { type: "confirm", target: backup }), state);
  state = providerSwitchTransition(state, { type: "receipt", request: pending, kind: "succeeded" });
  assert.deepEqual(providerReadRoutes([current], state.overrides), [current]);
  assert.equal(state.operation.kind, "succeeded");
  state = providerSwitchTransition(state, { type: "readback", request: state.readback, failed: false });
  assert.equal(state.operation.kind, "idle");
  assert.deepEqual(providerReadRoutes([current], state.overrides), [{ client: "codex", provider: "relay-hk", viaWrapper: true }]);
});

test("failed readback retains the route, and retry uses the stored target", () => {
  let state = initialProviderSwitchSession("failed", ready);
  state = providerSwitchTransition(state, { type: "retry", target: backup });
  assert.strictEqual(state.operation.target, ready);
  state = providerSwitchTransition(state, { type: "receipt", request: state.operation, kind: "succeeded" });
  state = providerSwitchTransition(state, { type: "readback", request: state.readback, failed: true });
  assert.deepEqual(providerReadRoutes([current], state.overrides), [current]);
  assert.equal(state.readback.kind, "failed");
  assert.equal(state.operation.kind, "idle");
});

test("a matching readback never settles an indeterminate receipt", () => {
  let state = initialProviderSwitchSession("normal", ready);
  state = providerSwitchTransition(state, { type: "confirm", target: ready });
  const pending = state.operation;
  state = providerSwitchTransition(state, { type: "receipt", request: pending, kind: "indeterminate" });
  const receipt = state.operation;
  const stale = providerSwitchTransition(state, { type: "receipt", request: pending, kind: "succeeded" });
  assert.strictEqual(stale, state);
  state = providerSwitchTransition(state, { type: "readback", request: state.readback, failed: false });
  assert.strictEqual(state.operation, receipt);
  assert.strictEqual(state.operation.target, ready);
  assert.equal(providerReadRoutes([current], state.overrides)[0].provider, ready.provider);
});

test("the mixed group keeps its direct action and a separate read-only disclosure", () => {
  const props = { client: "codex", routes: [current], options: [ready, backup] };
  const available = projectProviderSwitchPicker(props).available[0];
  const all = projectProviderSwitchPicker({ ...props, filter: "all" }).available[0];
  assert.strictEqual(available.directOption, ready);
  assert.strictEqual(all.directOption, ready);
  assert.deepEqual(available.disclosedOptions, []);
  assert.deepEqual(all.disclosedOptions, [backup]);
  assert.strictEqual(all.disclosedOptions[0], backup);
  assert.equal(all.disclosedOptions[0].ready, false);
  assert.equal(all.disclosedOptions[0].reasonCode, "credential_missing");
});

test("search normalizes provider and credential terms and retains the exact full target", () => {
  const props = { client: "codex", routes: [current], options: [ready, backup], filter: "all" };
  const result = projectProviderSwitchPicker({ ...props, query: " ＲＥＬＡＹ\tＴＥＡＭ primary " });
  assert.strictEqual(result.available[0].directOption, ready);
  assert.deepEqual(providerSwitchTargetID(result.available[0].directOption).split("\0"), ["codex", "relay-hk", "Team Primary", "via"]);
  assert.notEqual(providerSwitchTargetID({ ...ready, viaWrapper: false }), providerSwitchTargetID(ready));
  for (const query of ["primary backup", "credential_missing", "wrapper"]) {
    assert.equal(projectProviderSwitchPicker({ ...props, query }).allCount, 0, query);
  }
});

test("current-name protection is client scoped and excludes every same-name target", () => {
  const claude = { client: "claude", provider: "official", viaWrapper: true };
  const options = [option(current.provider, { credential: "other", viaWrapper: true }), ready,
    option(current.provider, { client: "claude", credential: "other" }), option("other", { client: "antigravity" })];
  const routes = [current, claude];
  const codexResult = projectProviderSwitchPicker({ client: "codex", routes, options, filter: "all" });
  const claudeResult = projectProviderSwitchPicker({ client: "claude", routes, options, filter: "all" });
  assert.deepEqual(pickerClients, ["codex", "claude"]);
  assert.strictEqual(codexResult.currentRoute, current);
  assert.deepEqual(codexResult.available.map((group) => group.provider), [ready.provider]);
  assert.equal(codexResult.allCount, 1);
  assert.strictEqual(claudeResult.currentRoute, claude);
  assert.strictEqual(claudeResult.available[0].directOption, options[2]);
  assert.equal(projectProviderSwitchPicker({ client: "antigravity", routes, options }).allCount, 0);
});

test("provider counters are group counts and target counters use only matching ready options", () => {
  const office = option("many", { credential: "Office Team" });
  const spare = option("many", { credential: "Spare Team", ready: false });
  const travel = option("many", { credential: "Travel Team", viaWrapper: true });
  const options = [option("locked-first", { ready: false }), ready, backup, office, spare, travel,
    option("many", { credential: "Personal" }), option("locked-last", { ready: false })];
  const props = { client: "codex", routes: [current], options, filter: "all" };
  const all = projectProviderSwitchPicker(props);
  assert.deepEqual(all.available.map((group) => group.provider), [ready.provider, "many"]);
  assert.deepEqual(all.unavailable.map((group) => group.provider), ["locked-first", "locked-last"]);
  assert.equal(all.allCount, 4);
  const match = projectProviderSwitchPicker({ ...props, query: "many team" });
  assert.equal(match.allCount, 1);
  assert.deepEqual(match.available[0].readyOptions, [office, travel]);
  assert.deepEqual(match.available[0].disclosedOptions, [office, spare, travel]);
  const unavailableMatch = projectProviderSwitchPicker({ ...props, query: "backup", filter: "available" });
  assert.deepEqual(unavailableMatch.available, []);
  assert.deepEqual(unavailableMatch.unavailable[0].options, [backup]);
  assert.equal(unavailableMatch.allCount, 1);
});

test("the selection and the operation keep their targets through replacement and filtering", () => {
  const routes = [{ ...current, provider: ready.provider, viaWrapper: true }];
  const props = { client: "codex", routes, options: [], query: "no match", pending: ready };
  assert.strictEqual(projectProviderSwitchPicker(props).confirmingTarget, ready);
  assert.equal(projectProviderSwitchPicker({ ...props, client: "claude" }).confirmingTarget, null);
  for (const kind of ["inFlight", "failed", "indeterminate", "succeeded"]) {
    const result = projectProviderSwitchPicker({ ...props, operation: { kind, target: ready } });
    assert.strictEqual(result.currentRoute, routes[0]);
    assert.strictEqual(result.operation.target, ready);
    assert.equal(result.confirmingTarget, null);
    assert.equal(result.allowsChoosing, false);
    assert.equal(result.allowsBrowsing, kind === "succeeded");
    assert.equal(result.showsLastRead, kind === "indeterminate");
  }
});

function render(props) {
  const unexpected = () => assert.fail("Rendering must not call actions");
  return renderToStaticMarkup(createElement(ProviderSwitchPicker, {
    lang: "en", client: "codex", routes: [current], options: [ready, backup],
    onChangeClient: unexpected, onBack: unexpected, onSelect: unexpected, onConfirm: unexpected,
    onCancel: unexpected, onRetry: unexpected, onDismiss: unexpected, ...props,
  }));
}

test("rendered confirmation separates the current route and the complete saved selection", () => {
  const target = { ...ready, provider: "long-provider-".repeat(8), credential: "LongCredential".repeat(8) };
  const html = render({ pending: target });
  const currentRow = html.match(/data-picker-current="true"[^>]*>(.*?)<\/div>/u)?.[1];
  assert.match(currentRow, /Current provider.*trusted-route.*direct/u);
  assert.ok(!currentRow.includes(target.credential));
  assert.match(html, /data-picker-confirmation="true".*Current.*trusted-route.*Switch to/u);
  assert.ok(html.includes(`<b>${target.provider}</b>`));
  assert.ok(html.includes(`Codex · wrapper · ${target.credential}`));
  assert.match(html, />Cancel<\/button>.*>Confirm switch<\/button>/u);
});

test("rendered operation reports preserve the current route and explain a typed failure", () => {
  const succeeded = render({ operation: { kind: "succeeded", target: ready } });
  assert.match(succeeded, /data-picker-current="true"[^>]*>.*Current provider.*trusted-route.*direct/u);
  assert.match(succeeded, /data-picker-operation="succeeded".*Switched Codex to relay-hk.*Requested target.*relay-hk/u);
  assert.doesNotMatch(succeeded, />Retry<\/button>/u);

  const failed = render({ operation: { kind: "failed", target: ready, code: "permission_denied" } });
  assert.match(failed, /data-picker-current="true"[^>]*>.*Current provider.*trusted-route.*direct/u);
  assert.match(failed, /Switch failed · permission_denied.*AgentDeck state is unchanged as far as the helper reported/u);
  assert.match(failed, />Close<\/button>.*>Retry<\/button>/u);
});

test("rendered unknown result retains the attempted target and retry even after matching readback", () => {
  for (const route of [current, { ...current, provider: ready.provider, viaWrapper: true }]) {
    const html = render({ routes: [route], operation: { kind: "indeterminate", target: ready }, refreshFailure: "Replacement refresh failed" });
    const row = html.match(/data-picker-current="true"[^>]*>(.*?)<\/div>/u)?.[1];
    assert.ok(row.includes(`Last read</span><b title="${route.provider}">${route.provider}</b>`));
    assert.ok(!row.includes(ready.credential));
    assert.match(html, /data-picker-operation="indeterminate".*could not be confirmed.*Requested target.*relay-hk.*Codex · wrapper · Team Primary/u);
    assert.match(html, /Replacement refresh failed/u);
    assert.match(html, />Close<\/button>.*>Retry<\/button>/u);
    assert.doesNotMatch(html, /Confirm switch/u);
  }
});
