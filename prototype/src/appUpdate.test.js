import assert from "node:assert/strict";
import test from "node:test";
import {
  APP_UPDATE_SCENARIOS,
  appUpdateCopy,
  appUpdateScenario,
  effectiveAutoInstall,
  initialAppUpdateSettings,
  lastCheckedText,
  menuUpdateLabel,
  setAutoCheck,
  setAutoInstall,
} from "./appUpdate.js";

test("both languages carry the same copy keys", () => {
  assert.deepEqual(Object.keys(appUpdateCopy.zh).sort(), Object.keys(appUpdateCopy.en).sort());
});

test("the menu item switches only on a pending gentle reminder", () => {
  assert.equal(menuUpdateLabel("en", appUpdateScenario("on")), "Check for Updates…");
  assert.equal(menuUpdateLabel("en", appUpdateScenario("checking")), "Check for Updates…");
  assert.equal(menuUpdateLabel("en", appUpdateScenario("available")), "Update Available…");
  assert.equal(menuUpdateLabel("zh", appUpdateScenario("available")), "有可用更新…");
});

test("automatic install is never effectively on while automatic checks are off", () => {
  for (const scenario of Object.values(APP_UPDATE_SCENARIOS)) {
    const state = initialAppUpdateSettings(scenario);
    assert.ok(state.autoCheck || !effectiveAutoInstall(state));
  }
});

test("turning automatic checks off shows automatic install as off and restores it when re-enabled", () => {
  let state = initialAppUpdateSettings(appUpdateScenario("auto"));
  assert.equal(state.autoCheck, true);
  assert.equal(effectiveAutoInstall(state), true);

  state = setAutoCheck(state, false);
  assert.equal(state.autoCheck, false);
  assert.equal(effectiveAutoInstall(state), false);
  assert.equal(state.storedAutoInstall, true);

  // Disabled switch ignores writes while automatic checks are off (SPUUpdaterSettings.m:330-334).
  state = setAutoInstall(state, false);
  assert.equal(state.storedAutoInstall, true);

  state = setAutoCheck(state, true);
  assert.equal(state.autoCheck, true);
  assert.equal(effectiveAutoInstall(state), true);
});

test("checking in progress disables manual check while a pending gentle reminder stays enabled", () => {
  assert.equal(appUpdateScenario("checking").canCheck, false);
  assert.equal(appUpdateScenario("available").canCheck, true);
  assert.equal(appUpdateScenario("on").canCheck, true);
  assert.equal(appUpdateScenario("off").canCheck, true);
  assert.equal(appUpdateScenario("auto").canCheck, true);
});

test("a missing check date reads as not checked yet", () => {
  assert.equal(lastCheckedText("en", appUpdateScenario("off")), "Not checked yet");
  assert.equal(lastCheckedText("zh", appUpdateScenario("on")), "上次检查：今天 14:02");
});

test("unknown scenarios render nothing", () => {
  assert.equal(appUpdateScenario(null), null);
  assert.equal(appUpdateScenario("toString"), null);
});
