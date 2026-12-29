import assert from "node:assert/strict";
import test from "node:test";
import { readFileSync } from "node:fs";
import { MENUBAR_CASES, menubarCase, caseQuery } from "./menubarCases.js";
import { LARGE, MAX_FONT, MIN_FONT, edgeGap, groupHeight, lendQuotaBlockHeight, solveQuotaBlocks, solveQuotaLayout } from "./quotaLayout.js";

// 量字宽用一个与字号成正比的假量具：这些测试只管版式规则，不管某个字体的实际字宽。
const measure = (text, size) => [...text].reduce((sum, char) => sum + (char.charCodeAt(0) > 0x2e80 ? 1 : 0.52), 0) * size;

// 画布尺寸来自原型实测：medium 内容区 262 × 85（中文）；large 内容区高 267，两端上下
// 等分、间距 8、端块上下内边距 5；单个端块内边距 12；端块行宽 245。
const MEDIUM = { height: 85, width: 262, aim: 0.93 };
const DUAL = { height: (267 - 8) / 2 - 10, width: 245, aim: 0.96 };
const SOLO = { height: 267 - 24, width: 245, aim: 0.84 };
const TYPE = ["font", "percentFont", "countdownFont", "noteFont", "titleFont", "bar", "inner"];

function rows(count, client = "claude") {
  return Array.from({ length: count }, (_, index) => {
    const shared = index < 2;
    const window = { key: `${client}-${index}`, label: shared ? null : `${client} model ${index}`, used_percent: 5 + ((index * 7) % 90) };
    return { window, name: shared ? "7 天窗" : "Model name · 7 天窗", countdown: "0d0h", resets: "0d0h后重置", percent: "00%" };
  });
}

const NOTICE = { notice: true };
const BLOCK = { headerParts: ["Claude", "账号未确认"], loginParts: ["当前登录 c***e@example.test", "· 与额度关联未确认"] };
const blockParts = (input) => ({ header: !!input.headerParts, login: !!input.loginParts });
const medium = (count, extra = {}, client = "claude") => solveQuotaLayout({ ...MEDIUM, rows: rows(count, client), measure, ...extra });
const blockInput = (area, count, client = "claude", extra = {}) => ({ ...area, rows: rows(count, client), measure, ...BLOCK, ...extra });
const dual = (codex, claude) => {
  const inputs = [blockInput(DUAL, codex, "codex"), blockInput(DUAL, claude)];
  return { inputs, layouts: solveQuotaBlocks(inputs) };
};
const solo = (count, client = "claude") => {
  const inputs = [blockInput(SOLO, count, client)];
  return { inputs, layouts: solveQuotaBlocks(inputs) };
};
const keys = (list) => list.map((window) => window.key);

test("large lends unused block height to dense rows while keeping the donor's windows", () => {
  const inputs = [blockInput(DUAL, 3, "codex"), blockInput(DUAL, 12)];
  const adjusted = lendQuotaBlockHeight(inputs);
  assert.ok(adjusted[0].height < inputs[0].height && adjusted[1].height > inputs[1].height);
  assert.equal(adjusted[0].height + adjusted[1].height, inputs[0].height + inputs[1].height);
  const [donor, receiver] = solveQuotaBlocks(adjusted);
  assert.deepEqual(keys(donor.windows), keys(inputs[0].rows.map(({ window }) => window)));
  assert.ok(receiver.windows.length > solveQuotaBlocks(inputs)[1].windows.length);
  assert.ok(donor.height <= adjusted[0].height + 0.01 && receiver.height <= adjusted[1].height + 0.01);

  const equal = [blockInput(DUAL, 1, "codex"), blockInput(DUAL, 3)];
  assert.deepEqual(lendQuotaBlockHeight(equal), equal);
  const crowded = [blockInput(DUAL, 12, "codex"), blockInput(DUAL, 12)];
  assert.deepEqual(lendQuotaBlockHeight(crowded), crowded);
});

for (const [name, extra] of [["with the notice", NOTICE], ["without the notice", {}]]) {
  test(`medium ${name}: 2 to 6 windows are all shown, in vendor order, and fit`, () => {
    for (let count = 2; count <= 6; count += 1) {
      const layout = medium(count, extra);
      assert.equal(layout.capacity, null);
      assert.deepEqual(keys(layout.windows), keys(rows(count).map((row) => row.window)));
      const height = groupHeight(layout, count, layout.gap, extra);
      assert.ok(height <= MEDIUM.height + 0.01, `${count} rows: ${height}`);
      assert.ok(layout.font >= MIN_FONT && layout.font <= MAX_FONT);
      assert.equal(layout.percentFont, layout.font, "medium rows keep the percentage at the name size");
      assert.ok(layout.countdownFont >= MIN_FONT && layout.noteFont >= MIN_FONT);
      if (count >= 3) assert.ok(height >= MEDIUM.height * 0.85, `${count} rows fill only ${height / MEDIUM.height}`);
    }
  });
}

test("medium: one window takes the headline, for Codex and Claude alike", () => {
  for (const client of ["codex", "claude"]) {
    for (const extra of [{}, NOTICE]) {
      const layout = medium(1, extra, client);
      assert.ok(layout.headline >= 30 && layout.headline <= 52, `headline ${layout.headline}`);
      assert.equal(layout.percentFont, layout.headline);
      assert.ok(layout.font <= MAX_FONT && layout.countdownFont >= MIN_FONT);
      assert.ok(groupHeight(layout, 1, layout.gap, extra) <= MEDIUM.height + 0.01);
    }
  }
});

test("medium: two or more windows are window rows, never side by side", () => {
  for (let count = 2; count <= 12; count += 1) {
    const layout = medium(count);
    assert.equal(layout.headline, undefined, `${count} windows`);
    assert.ok(["two", "one"].includes(layout.mode));
  }
});

test("medium: two rows are enlarged, three and more keep thin bars", () => {
  const pair = medium(2);
  assert.equal(pair.font, MAX_FONT);
  assert.ok(pair.bar > 4.5 && pair.bar <= 7, `bar ${pair.bar}`);
  assert.ok(pair.gap <= 22);
  for (const count of [3, 6, 12]) {
    const layout = medium(count, NOTICE);
    assert.ok(layout.bar >= 2.5 && layout.bar <= 4.5, `${count} rows: bar ${layout.bar}`);
  }
});

const DUAL_CASES = [[1, 2], [1, 3], [2, 2], [2, 3], [3, 3], [1, 4], [3, 6]];

test("large dual: both blocks share one type scale and one bar", () => {
  for (const [codex, claude] of DUAL_CASES) {
    const { inputs, layouts } = dual(codex, claude);
    // 单行布局没有名称与条之间的间距，两端布局不同时只有这一项可以不同。
    const mixed = layouts[0].mode !== layouts[1].mode;
    for (const key of TYPE) if (!(mixed && key === "inner")) assert.equal(layouts[0][key], layouts[1][key], `${codex}+${claude}: ${key} differs`);
    layouts.forEach((layout, index) => {
      const count = inputs[index].rows.length;
      assert.equal(layout.capacity, null);
      assert.deepEqual(keys(layout.windows), keys(inputs[index].rows.map((row) => row.window)));
      assert.ok(groupHeight(layout, count, layout.gap, blockParts(inputs[index])) <= DUAL.height + 0.01, `${codex}+${claude} block ${index}`);
    });
  }
});

test("large: only a lone block with one window takes the headline, no larger than medium's", () => {
  for (const client of ["codex", "claude"]) {
    const { inputs, layouts } = solo(1, client);
    const [layout] = layouts;
    assert.ok(layout.headline >= 30 && layout.headline <= 52, `headline ${layout.headline}`);
    assert.ok(layout.headline <= medium(1, {}, client).headline + 1e-9, "never a bigger number than medium");
    assert.equal(layout.percentFont, layout.headline);
    assert.equal(layout.capacity, null);
    assert.deepEqual(keys(layout.windows), keys(inputs[0].rows.map((row) => row.window)));
    assert.ok(layout.noteFont >= MIN_FONT && layout.noteFont <= 10);
    assert.ok(groupHeight(layout, 1, layout.gap, blockParts(inputs[0])) <= SOLO.height + 0.01);
  }
  // 放不下时回到窗口行，窗口不丢
  const wide = rows(1).map((row) => ({ ...row, name: "A".repeat(80) }));
  const [fallback] = solveQuotaBlocks([{ ...blockInput(SOLO, 1), rows: wide }]);
  assert.equal(fallback.headline, undefined);
  assert.equal(fallback.windows.length, 1);
});

test("large: every other block is window rows", () => {
  for (let count = 1; count <= 12; count += 1) {
    const cases = [dual(count, 3), dual(1, count), dual(1, 1), ...(count > 1 ? [solo(count), solo(count, "codex")] : [])];
    for (const { layouts } of cases) {
      for (const layout of layouts) {
        assert.equal(layout.headline, undefined);
        assert.ok(["two", "one"].includes(layout.mode));
        assert.ok(layout.percentFont <= MAX_FONT + LARGE.percentExtra, `percent ${layout.percentFont}`);
        assert.ok(layout.percentFont - layout.font <= LARGE.percentExtra + 1e-9);
        assert.ok(layout.font >= MIN_FONT && layout.countdownFont >= MIN_FONT && layout.noteFont >= MIN_FONT);
      }
    }
  }
});

test("large percentage is a little larger than the medium rows for the same windows", () => {
  for (const [codex, claude] of [[1, 2], [1, 3], [2, 2], [2, 3]]) {
    const { layouts } = dual(codex, claude);
    for (const extra of [{}, NOTICE]) {
      assert.ok(layouts[1].percentFont > medium(claude, extra).percentFont, `${codex}+${claude}`);
    }
  }
  for (const count of [2, 3]) {
    const { layouts } = solo(count);
    assert.ok(layouts[0].percentFont > medium(count).percentFont);
    assert.ok(layouts[0].bar > medium(count).bar, `${count} rows: large bar ${layouts[0].bar} medium ${medium(count).bar}`);
  }
});

test("large bars only thicken when no block has more than two rows", () => {
  for (const layouts of [solo(2).layouts, dual(1, 2).layouts, dual(2, 2).layouts]) {
    for (const layout of layouts) assert.ok(layout.bar > LARGE.bar.thin && layout.bar <= LARGE.bar.full, `bar ${layout.bar}`);
  }
  for (const layouts of [solo(3).layouts, dual(1, 3).layouts, dual(2, 3).layouts, dual(1, 6).layouts]) {
    for (const layout of layouts) assert.ok(layout.bar <= LARGE.bar.thin + 1e-9, `bar ${layout.bar}`);
  }
  // 单块 3 行有余量：条仍细，名称与条之间照样拉开。
  assert.ok(solo(3).layouts[0].inner > LARGE.inner.thin + 1, `inner ${solo(3).layouts[0].inner}`);
});

test("large: three rows fill at least three quarters of their block", () => {
  for (const { inputs, layouts } of [solo(3), dual(3, 3)]) {
    layouts.forEach((layout, index) => {
      const height = groupHeight(layout, 3, layout.gap, blockParts(inputs[index]));
      assert.ok(height >= inputs[index].height * 0.75, `fill ${height / inputs[index].height}`);
    });
  }
});

test("large: the shared signed-in size shrinks until the longest line fits", () => {
  const loginParts = ["Signed in a***e@example.test", "· quota unconfirmed"];
  const width = (size) => loginParts.reduce((sum, part) => sum + measure(part, size) * 1.02, 4);
  const narrow = (width(MIN_FONT) + width(10)) / 2;
  const inputs = [blockInput(DUAL, 1, "codex", { width: narrow, loginParts }), blockInput(DUAL, 2, "claude", { width: narrow })];
  const layouts = solveQuotaBlocks(inputs);
  assert.equal(layouts[0].noteFont, layouts[1].noteFont);
  assert.ok(layouts[0].noteFont >= MIN_FONT && layouts[0].noteFont < 10, `note ${layouts[0].noteFont}`);
  assert.ok(width(layouts[0].noteFont) <= narrow + 0.01);
  // 登录行放不下不能把窗口行的字号一起压小
  const wide = solveQuotaBlocks([blockInput(DUAL, 1, "codex"), blockInput(DUAL, 2)]);
  assert.ok(Math.abs(layouts[0].percentFont - wide[0].percentFont) < 1e-6);
});

test("type only tightens as rows are added, within one layout mode", () => {
  for (const solveAt of [(n) => medium(n, NOTICE), (n) => solo(n).layouts[0], (n) => dual(1, n).layouts[1]]) {
    let previous = null;
    for (let count = 3; count <= 12; count += 1) {
      const layout = solveAt(count);
      if (layout.capacity != null) break;
      if (previous && previous.mode === layout.mode) assert.ok(layout.font <= previous.font + 1e-6, `${count} rows grew the type`);
      previous = layout;
    }
  }
});

test("medium spacing follows the available height continuously", () => {
  for (const count of [3, 4, 6]) {
    let previous = null;
    for (let height = 80; height <= 130; height += 0.25) {
      const layout = solveQuotaLayout({ ...MEDIUM, height, rows: rows(count), measure });
      if (previous && previous.mode === layout.mode) {
        assert.ok(Math.abs(layout.font - previous.font) < 0.25, `font jumps at ${height}`);
        assert.ok(Math.abs(layout.gap - previous.gap) < 1.5, `gap jumps at ${height}`);
        assert.ok(Math.abs(layout.rowHeight - previous.rowHeight) < 0.5, `row height jumps at ${height}`);
      }
      previous = layout;
    }
  }
});

test("past what the canvas holds, shared windows stay first, then the highest used share", () => {
  const all = rows(40);
  const named = all.slice(2).map((row) => row.window).sort((a, b) => b.used_percent - a.used_percent);
  const order = [all[0].window, all[1].window, ...named];
  const cases = [
    [(list) => solveQuotaLayout({ ...MEDIUM, rows: list, measure, ...NOTICE }), NOTICE, MEDIUM],
    [(list) => solveQuotaLayout({ ...MEDIUM, rows: list, measure }), {}, MEDIUM],
    [(list) => solveQuotaBlocks([blockInput(DUAL, 1, "codex"), { ...blockInput(DUAL, 1), rows: list }])[1], blockParts(BLOCK), DUAL],
    [(list) => solveQuotaBlocks([{ ...blockInput(SOLO, 1), rows: list }])[0], blockParts(BLOCK), SOLO],
  ];
  for (const [solveList, parts, area] of cases) {
    const layout = solveList(all);
    assert.ok(layout.capacity >= 6 && layout.capacity < 40, `capacity ${layout.capacity}`);
    assert.equal(layout.windows.length, layout.capacity);
    assert.deepEqual(keys(layout.windows), keys(order.slice(0, layout.capacity)));
    // 归属短句、登录行仍在要放下的内容里
    assert.ok(groupHeight(layout, layout.capacity, layout.gap, parts) <= area.height + 0.01);
    // 再多一行就放不下，所以报告的就是临界行数
    assert.equal(solveList(all.slice(0, layout.capacity + 1)).capacity, layout.capacity);
    assert.ok(edgeGap(layout.gap) >= 1);
  }
});

test("text wider than the row never costs a window row", () => {
  const long = "A".repeat(80);
  for (const count of [1, 2, 3, 6]) {
    const wide = rows(count).map((row) => ({ ...row, name: long }));
    const middle = solveQuotaLayout({ ...MEDIUM, rows: wide, measure, ...NOTICE });
    assert.equal(middle.headline, undefined);
    const block = solveQuotaBlocks([
      { ...blockInput(DUAL, count), rows: wide, headerParts: [long], loginParts: [long] },
      blockInput(DUAL, 1, "codex"),
    ])[0];
    for (const layout of [middle, block]) {
      assert.equal(layout.capacity, null);
      assert.equal(layout.windows.length, count);
      assert.equal(layout.font, MIN_FONT, "an overlong name must not let the type grow");
    }
  }
});

test("Codex and Claude follow the same rule", () => {
  for (const count of [1, 2, 3, 6, 40]) {
    for (const pick of [(client) => medium(count, {}, client), (client) => solo(count, client).layouts[0]]) {
      const claude = pick("claude");
      const codex = pick("codex");
      assert.equal(codex.mode, claude.mode);
      assert.equal(codex.windows.length, claude.windows.length);
      assert.equal(codex.capacity, claude.capacity);
      assert.equal(codex.percentFont, claude.percentFont);
    }
  }
});

test("菜单栏现行目录与说明一致，只提供 420 pt", () => {
  const ids = new Set(MENUBAR_CASES.map(({ id }) => id));
  assert.equal(ids.size, MENUBAR_CASES.length);
  for (const item of MENUBAR_CASES) {
    assert.doesNotMatch(item.id + item.title, /280|窄面板/);
    assert.equal(item.q.width, undefined, item.id);
  }
  const readme = readFileSync(new URL("../README.md", import.meta.url), "utf8");
  const table = readme.split("<!-- menubar-cases:start -->")[1].split("<!-- menubar-cases:end -->")[0];
  const expand = (id) => {
    const group = id.match(/\{([^}]*)\}/);
    return group ? group[1].split(",").flatMap((part) => expand(id.replace(group[0], part))) : [id];
  };
  const listed = [...table.matchAll(/\x60([a-z]+-[a-z0-9{},-]+)\x60/g)].flatMap(([, id]) => expand(id));
  assert.deepEqual(new Set(listed), ids);
});

test("旧菜单栏链接保留长名、确认、重试、健康和滚动操作", () => {
  for (const [old, current] of [
    ["breakdown-280-long", "breakdown-models-long"],
    ["provider-switch-confirm-280-light-en", "provider-switch-confirm-420-light-en"],
    ["sessions-failed-280", "sessions-failed"],
    ["health-price-stale-en-280", "health-price-stale-en"],
    ["sessions-detail-scroll-280-after", "sessions-detail-scroll-after"],
    ["quota-280-light-en", "quota-light-en"],
  ]) {
    assert.equal(menubarCase(old)?.id, current);
  }
  const legacy = { id: "history-preparation-picker", q: { width: "280", lang: "en" } };
  assert.equal(new URLSearchParams(caseQuery(legacy)).get("width"), "420");
  const overlay = menubarCase("reset-280-over");
  assert.equal(overlay.id, "reset-overlay");
  assert.equal(overlay.viewportWidth, 460);
  assert.equal(overlay.q.flyout, "codex");
  assert.equal(new URLSearchParams(caseQuery(overlay)).get("width"), "420");
});
