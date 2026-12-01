import assert from "node:assert/strict";
import test from "node:test";
import { AUX_SCOPES, SESSION_CASES, sessionCase } from "./sessionCases.js";
import { projectKey, projectLabel, projectRows } from "./sessionProjects.js";
import { sessionsOf, sessionStats } from "./data.js";

test("a session without a project belongs to its client's chats", () => {
  assert.equal(projectLabel(projectKey({ client: "claude", project: null }), "zh"), "Claude 对话");
  assert.equal(projectLabel(projectKey({ client: "codex", project: null }), "en"), "Codex chat");
  assert.equal(projectLabel(projectKey({ client: "codex", project: "headroom" }), "zh"), "headroom");
});

test("missing durations are counted, not added as zero", () => {
  const { projects } = projectRows([
    { client: "codex", project: "a", minutes: 10 },
    { client: "codex", project: "a", minutes: null },
    { client: "codex", project: "b", minutes: null },
  ]);
  assert.deepEqual(projects, [
    { key: "a", sessions: 2, minutes: 10, missing: 1 },
    { key: "b", sessions: 1, minutes: 0, missing: 1 },
  ]);
});

test("twelve projects are listed and the rest only counted", () => {
  const rows = projectRows(sessionCase("projects15"));
  assert.equal(rows.projects.length, 12);
  assert.equal(rows.more, 3);
  assert.equal(rows.total, 15);
});

for (const period of ["today", "7d", "30d"]) {
  test(`${period}: project rows add up and work plus auxiliary is all`, () => {
    const all = sessionsOf("all", period);
    const { projects, more, total } = projectRows(all);
    assert.equal(more, 0);
    assert.equal(projects.reduce((sum, row) => sum + row.sessions, 0), all.length);
    assert.equal(total, sessionStats("all", period).projects);
    const kinds = all.map((item) => item.kind);
    assert.equal(kinds.filter((kind) => kind === "work").length + kinds.filter((kind) => kind === "auxiliary").length, all.length);
  });
}

test("every case has sessions in some scope", () => {
  assert.deepEqual(AUX_SCOPES, ["work", "auxiliary", "all"]);
  for (const id of SESSION_CASES) assert.ok(sessionCase(id).length > 0, id);
});

test("the longest project comes first even with fewer sessions", () => {
  const session = (project, minutes) => ({ client: "codex", project, minutes });
  const rows = projectRows([session("many", 5), session("many", 5), session("long", 60)]).projects;
  assert.deepEqual(rows.map((row) => row.key), ["long", "many"]);
});
