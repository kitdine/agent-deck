import test from "node:test";
import assert from "node:assert/strict";
import { HEALTH_RECOVERY, HEALTH_DOT_ONLY, CLI_HEALTH_RECOVERY } from "./healthRecovery.js";
import { catalogs } from "./i18n.js";
import { cases } from "../tools/source-health-specimens.mjs";

test("source health groups share doctor values and never request a banner", () => {
  assert.equal(new Set(cases.map(c => c.id)).size, 12);
  for (const { q: { health, lang } } of cases) {
    const rows = HEALTH_RECOVERY[health].checks.filter(c => c.status === "warning");
    assert.deepEqual(rows, JSON.parse(CLI_HEALTH_RECOVERY[health].json).checks);
    assert(HEALTH_DOT_ONLY.includes(health));
    assert.equal(rows[0].reason, "source_format_unrecognized");
    assert.equal(rows.length, health === "sourceFormat" ? 1 : 2);
    assert.equal(new Set(rows.map(c => c.reason)).size, rows.length);
    assert(catalogs[lang].states.healthRecoveryVariants[health]);
    assert.match(catalogs[lang].status.healthNamedDetails.source(rows[0]).cause, /已计入的用量保留不变|Usage already counted is kept/);
  }
});

test("location and reason fall back independently", () => {
  const [other, generic] = HEALTH_RECOVERY.sourceFallback.checks.slice(-2);
  const copy = catalogs.zh.status.healthNamedDetails.source;
  assert.equal(copy(other).location, "其他会话目录");
  assert.deepEqual(copy(generic), { location: "Claude 项目目录", cause: "文件无法读取。" });
});
