import { test } from "node:test";
import assert from "node:assert/strict";
import { noticeFor, observe, samples } from "./usageRound.js";

test("only a linked, completed, scoped, positive usage total can be shown", () => {
  for (const key of ["zero", "missing", "invalid", "unknown", "unlinked", "usageFailed", "cancelled", "sessionOnly", "restored", "running"]) {
    assert.equal(noticeFor(samples[key]), null, key);
  }
  for (const count of [null, "3", 1.1, Infinity, Number.MAX_SAFE_INTEGER + 1]) {
    assert.equal(noticeFor({ ...samples.complete, count }), null);
  }
  assert.deepEqual(noticeFor(samples.sessionFailed), { count: 3, partial: false });
  assert.deepEqual(noticeFor(samples.bothIssues), { count: 3, partial: true });
  assert.deepEqual(noticeFor({ ...samples.complete, path: "/synthetic", client: "codex" }), { count: 3, partial: false });
});

test("terminal is idempotent, new starts withdraw, CLI and late deliveries are inert", () => {
  const initial = { round: 1, key: "complete" };
  const end = (round, key) => ({ type: "end", round, key });
  assert.equal(observe(initial, end(1, "complete")), initial);
  const running = observe(initial, { type: "start", round: 2 });
  assert.equal(noticeFor(samples[running.key]), null);
  for (const state of [initial, running]) {
    assert.equal(observe(state, { type: "cli", round: 3, key: "one" }), state);
    assert.equal(observe(state, end(0, "partial")), state);
  }
  const settled = observe(running, end(2, "zero"));
  assert.equal(settled.key, "zero");
  assert.equal(observe(settled, end(1, "complete")), settled);
  assert.equal(observe(settled, {type: "start", round: 2}), settled);
  assert.deepEqual(observe(settled, end(3, "one")), { round: 3, key: "one" });
});
