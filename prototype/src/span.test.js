import assert from "node:assert/strict";
import test from "node:test";
import { spanText } from "./span.js";

for (const [minutes, expected] of [
  [0, "0m"], [59.9, "59m"], [60, "1h"], [95, "1h35m"], [24 * 60, "1d"], [12 * 1440 + 8 * 60 + 59, "12d8h"], [-5, "0m"],
]) {
  test(`${minutes} minutes`, () => assert.equal(spanText(minutes), expected));
}
