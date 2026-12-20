---
status: active
topic: menubar-popover-simplification
subject: prototype-catalog-cleanup
---

# prototype-catalog-cleanup 评审

## Round 1 — 2026-12-19

### 📋 任务评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**MPS-T1-R1-F1 · P2 · `prototype/src/menubarCases.js:413-418`、`prototype/tools/menubar-specimens.mjs:39-55`、`prototype/README.md:391-399`**

- 风险：新增的 `reset-overlay` 460 px 小视口飞出层运行时断言没有任何现行自动化检查入口执行，且目录检查脚本 `prototype/tools/menubar-specimens.mjs --check` 因无条件比对冻结目录 `prototype/specimens/v080-menubar/` 而报错退出。若后续改动破坏 460 px 视口内的飞出层边界或现行 420 目录条件，所有现行通过的检查命令都不会捕获回归。
- 依据：`docs/topics/menubar-popover-simplification/tasks.md:35-36` 要求「小视口飞出层仍用 420 面板与可用视口验证」，并明确规定「若复核发现当前目录检查要更新目录清单，实施任务维护该清单及定向入口，使其和冻结目录分开」。实核本次改动后：
  1. `node --test prototype/src/i18n.test.js prototype/src/quotaLayout.test.js` 仅检查 `menubarCase("reset-280-over")` 的静态字段，不启动浏览器或执行 `runCase()`；
  2. `node prototype/tools/menubar-specimens.mjs --t5 --check` 只遍历 7 项 `T5_MENUBAR_CASES`，不包含 `reset-overlay`；
  3. `node prototype/tools/menubar-specimens.mjs --check --only '^reset-overlay$'` 虽成功渲染 `reset-overlay`（用例本身 0 错误），但因第 39–55 行将现行 `MENUBAR_CASES` 与冻结的 `prototype/specimens/v080-menubar/*.png` 全量对账，以退出码 `1` 报告 43 项错误（12 个新增 420 ID 缺图、31 个旧 280 图无现行条件）；
  4. 评审者另用只读 headless Chrome 在 460 px 视口实测 `reset-overlay` 与 `reset-280-over` 均返回 `dataset.case === "ready"`、`panel.width === 420`、`.quota-flyout-overlay` 水平边界 `[33, 427]` 位于面板 `[20, 440]` 内，说明场景本身行为正确但缺少可重复执行的自动化检查入口。
- 💡 建议修复：保持 `prototype/specimens/v080-menubar/` 零改动，在 `prototype/tools/menubar-specimens.mjs` 为现行 420 目录提供与冻结历史目录解耦的检查入口（例如跳过历史图片目录比对的目录检查模式，并支持定向校验 `reset-overlay` 在 460 px 视口运行 `runCase()`），同步更新 `prototype/README.md` 中对应的检查命令说明（如涉及 `prototype/package.json` 的 `check:menubar` 脚本一并对齐）。
- 处置：OPEN

#### 🟡 建议改进

**MPS-T1-R1-F2 · P3 · `prototype/src/quotaLayout.test.js:286-289`、`prototype/src/menubarCases.js:368`**

- 风险：目录一致性单测对 420 宽度的断言无法捕获现行 `MENUBAR_CASES` 条目重新混入 `q.width: "280"` 的回归。
- 依据：`prototype/src/menubarCases.js:368` 的 `caseQuery(item)` 将 `width: "420"` 放在 `...item.q` 之后覆盖输出，因此 `prototype/src/quotaLayout.test.js:288` 的 `assert.equal(new URLSearchParams(caseQuery(item)).get("width"), "420")` 即使面对带 `q: { width: "280" }` 的目录项仍会通过。若某个 ID 与标题不含 `280` 或 `窄面板` 的条目（例如本次刚清理的 `history-preparation-picker`）遗留或回退 `width: "280"`，第 287–288 行均不会失败。
- 💡 建议修复：在 `prototype/src/quotaLayout.test.js:286-289` 的循环中直接断言 `item.q.width` 未设置为窄屏值（如 `assert.equal(item.q.width, undefined)`），另用显式带 `q: { width: "280" }` 的输入验证 `caseQuery` 的归一化行为。
- 处置：OPEN

**MPS-T1-R1-F3 · P3 · `prototype/README.md:475`、`prototype/src/scan-probe.js:56`**

- 风险：`prototype/README.md` 记录的扫描交互探针项数与本次修改后的 `prototype/src/scan-probe.js` 实际项数不一致。
- 依据：`prototype/src/scan-probe.js:56` 在菜单栏分支新增了 `check("loading panel is 420 pt", ...)`，在 headless Chrome 中运行 `?scan=waiting&scanProbe=1` 实测 `window.scanProbeResult.results.length === 15`（CLI 分支仍为 `11`）；`prototype/README.md:475` 仍写「当前菜单栏中英各 14 项，CLI 中英各 11 项」。
- 💡 建议修复：将 `prototype/README.md:475` 更新为「当前菜单栏中英各 15 项，CLI 中英各 11 项」。
- 处置：OPEN

#### 🟢 优点

- 历史场景 ID 兼容完整且无语义偏差：以 `HEAD` 版本的 313 个目录项对照当前 290 个目录项逐一核验，全部 35 个已移除的旧 280 ID 均能通过 `menubarCase(id)` 解析到现行 420 条件，且除 `width` 外的查询参数 `q` 与交互步骤 `act` 完全一致；直接打开 `?tab=usage&width=280` 实测面板宽度为 `420`、无 `.narrow` 类且无舞台 `280` 按钮。
- 菜单栏样式清理边界准确且无跨表面回归：`prototype/src/auxiliarySessions.css`（仅由 `prototype/src/AuxiliarySessions.jsx:3` 引入）与 `prototype/src/breakdown.css`（仅由 `prototype/src/Breakdown.jsx:7` 引入）均属菜单栏专用样式，所删规则与 `prototype/src/styles.css` 删除的规则全部限定于不再产生的 `.popover.narrow` / `.narrow` / `.popover[data-width="280"]` 选择器；Widget、CLI 自有窄条件与全部 325 项原型单测未受影响。
- 删除的 `prototype/src/contract.js` 断言经实测确属 280 专属：在 420 px 中英文下 `quotaEdgeCases` 的两条长 Claude 模型名均可完整显示（`scrollW === clientW`，无截断），不会触发 `#1`/`#2` 序号分支，而第 441–456 行的通用截断序号不变量完整保留；`prototype/src/probe.js` 更新页脚与 F1/F3/F6 断言后在浏览器中 140/140 全部通过，`?state=schema&measure=1` 报告 `NO OVERFLOW`。
- 冻结标本与归档零改动：`prototype/specimens/`、`docs/archive/`、`docs/topics/menubar-popover-simplification/ux/prototype/` 均无任何文件变更，七张 T5 标本的 Git blob 哈希与 `docs/topics/menubar-popover-simplification/ux/menubar.md` 完全一致。

#### 📝 总结

- 评审者与方法：独立冷上下文评审 Worker（Antigravity / Gemini Neon，High 档位），未参与任务 1 实施。在目标工作树只读审查 `git diff HEAD -- prototype` 全部 11 个已修改文件，逐项对照 `docs/topics/menubar-popover-simplification/tasks.md`、`requirements.md`、`architecture.md`、`ux/menubar.md` 与 `.agent-instructions/review-records.md`，重跑完成条件全部命令、全量原型单测与只读 headless Chrome 浏览器核验（涵盖 `reset-overlay` / `reset-280-over` 460 px 视口、`Cases.jsx` 嵌入宽度、`?tab=usage&width=280`、`probe=1`、`scanProbe=1`、`measure=1`、`contract=1` 及 `quotaEdgeCases` 420 px 截断核实）。
- Reviewed state：分支 `t3/menubar-popover-simplification`，HEAD `6e09ea43dbf3bf0f68cf7fa25ce7df984702b514`，范围 `prototype/` 未提交改动指纹 `904ed028b8654bcf26b5e76dd8406736d0674de7`（`git diff HEAD -- prototype | git hash-object --stdin`，构建前后一致）；`prototype/specimens`、`docs/archive`、`docs/topics/menubar-popover-simplification/ux/prototype` 零改动；未触碰同工作树 `apps/macos/` 的并行改动。
- 证据命令与退出码：
  - `git diff --check HEAD -- prototype`：退出码 `0`（无空白错误）。
  - `npm --prefix prototype run --offline build:single`：退出码 `0`（生成被忽略产物 `prototype/preview.html`，未引入新的已跟踪改动）。
  - `node --test prototype/src/i18n.test.js prototype/src/quotaLayout.test.js`：退出码 `0`（32/32 通过）。
  - `node --test prototype/src/*.test.js`：退出码 `0`（325/325 通过）。
  - `node prototype/tools/menubar-specimens.mjs --t5 --check --only '^t5-(?!health-en-light$)'`：首次退出码 `1`（`t5-agy-zh-light` 报 PNG 字节差异），第二次复跑退出码 `0`（`6 cases checked, 0 problems`）；单独重跑 `--only '^t5-agy-zh-light$'` 4 次中 2 次退出码 `0`（字节与登记哈希一致）、2 次退出码 `1`。经核对本次改动未触及任何影响 420 px Antigravity 渲染的样式或组件，此为 headless Chrome 滚动合成器的既有偶发像素漂移，非任务 1 引入缺陷。
  - `node prototype/tools/menubar-specimens.mjs --t5 --check --only '^t5-health-en-light$'`：退出码 `0`（`1 cases checked, 0 problems`）。
  - `node prototype/tools/menubar-specimens.mjs --check --only '^reset-overlay$'`：退出码 `1`（`1 cases checked, 43 problems`，均为与冻结 `prototype/specimens/v080-menubar/` 对账失败）。
  - 独立只读 headless Chrome 核验：460 px 视口 `reset-overlay` 与 `reset-280-over` 均 `dataset.case === "ready"`（`panel.width === 420`，`.quota-flyout-overlay` 落在 `[33, 427]` ⊂ `[20, 440]`）；`?surface=cases#reset-overlay` 与 `#reset-280-over` 的 iframe `maxWidth === "460px"`；`?tab=usage&width=280` 宽 `420` 且无 `.narrow`；`?probe=1` 140/140 `ALL PASS`；`?state=schema&measure=1` 输出 `NO OVERFLOW`；`?tab=quota&quota=quotaEdgeCases&contract=1` 25/25 `ALL PASS`、`?tab=quota&quota=unifiedReal&contract=1` 31/31 `ALL PASS`；`?surface=cli&scan=waiting&scanProbe=1` 11/11 通过；`?scan=waiting&scanProbe=1` 共 15 项（14 项通过，含新增 `loading panel is 420 pt`；第 4 项 `source counts represent committed work` 失败系既有 `prototype/src/ScanProgress.jsx:90` 输出 `880` 而探针匹配 `/640/`，非本次任务改动引入）。
  - `git status --short prototype/specimens docs/archive docs/topics/menubar-popover-simplification/ux/prototype`：输出为空；七张 T5 PNG 的 `git hash-object` 与 `docs/topics/menubar-popover-simplification/ux/menubar.md` 全部一致。
- 未覆盖范围：未评审或运行 `apps/macos/` 原生代码、Xcode 套件、Go 套件，未运行归档版 `prototype/tools/antigravity-specimens.mjs --check`，未读写 Beads、CEv1、真实 `~/.agentdeck` 或 App Group；系统辅助功能与 Tab 键盘导航按项目规则不验收。

## Round 2 — 2026-12-19

### 📋 任务评审

📊 综合评分：10/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

建议主控将现行目录检查命令补入 `docs/topics/menubar-popover-simplification/tasks.md:38-45` 的完成条件。现有四条命令不会运行 `reset-overlay`，而 `prototype/README.md:393-401` 已提供可执行入口并说明其范围。README 足以复现本轮检查。将命令纳入正式清单可让后续按清单执行的验收同样覆盖 460 px 视口。任务文档由主控决定是否修订。

#### 🟢 优点

- `prototype/tools/menubar-specimens.mjs:40-55` 将现行目录和 README 的全量 ID 对账与冻结标本分离，`--only` 只筛选浏览器场景。冻结目录访问探针未触发，原有模式在相同输入上与 HEAD 版输出逐字一致。
- `prototype/src/quotaLayout.test.js:283-297` 直接断言目录源字段。兼容链接的 420 归一化仍有独立断言（`prototype/src/quotaLayout.test.js:311-317`）。

#### 📝 总结

- 评审者与方法为 Codex harness 全新冷会话，模型 GPT-6.2 Sol（high），与独立实现会话的 GPT-6.3 Astra 不同。复核首轮发现与修复增量，使用实际浏览器、反向注入和 Git 字节校验。构建、浏览器和文件变异在字节核对过的暂存副本中运行。目录宽度变异仅注入测试进程。副本中的变异逐字节恢复，工作树的指纹保持一致。
- Reviewed state 为 `t3/menubar-popover-simplification`，HEAD `6e09ea43dbf3bf0f68cf7fa25ce7df984702b514`，`git diff HEAD -- prototype | git hash-object --stdin` 指纹 `7d994a293c7ee319cb4c4bb24f3a1ce262ac1dd5`，复评前后均一致。
- 完成条件四条命令及退出码如下。
  - `npm --prefix prototype run --offline build:single` 退出 0。
  - `node --test prototype/src/i18n.test.js prototype/src/quotaLayout.test.js` 退出 0，32/32 通过。
  - `node prototype/tools/menubar-specimens.mjs --t5 --check --only '^t5-(?!health-en-light$)'` 退出 0，6 项、0 问题，含 `t5-agy-zh-light`。
  - `node prototype/tools/menubar-specimens.mjs --t5 --check --only '^t5-health-en-light$'` 退出 0，1 项、0 问题。两组均首次匹配，未触发像素漂移复测。
- `node prototype/tools/menubar-specimens.mjs --catalog --check --only '^reset-overlay$'` 退出 0，1 项、0 问题。屏蔽冻结目录访问后同样退出 0。将面板宽度期望从 420 改为 421 并重建，命令退出 1，报告 `invalid overlay bounds`，实际视口 460、面板 420，面板水平区间 [20, 440]、飞出层 [33, 427]。在 README 删去本次浏览器筛选之外的 `header-light` 后，命令退出 1 并报告 `README misses header-light`。原有 `--check --only '^reset-overlay$'` 在相同现行输入上对照 HEAD 版脚本，均退出 1，输出逐字一致，43 项均为冻结标本清单差异。
- `node --test prototype/src/*.test.js` 退出 0，325/325 通过。仅向 `history-preparation-picker.q` 注入 `width: "280"` 后，定向运行目录宽度测试退出 1，错误明确为 `'280' !== undefined`。逐分支统计扫描探针并与 README 比较的断言退出 0，菜单栏 15 项，CLI 11 项。
- `git diff --check HEAD -- prototype` 退出 0。七张 T5 PNG 的 `git hash-object` 全部与 `docs/topics/menubar-popover-simplification/ux/menubar.md:39-47` 登记一致。对 `prototype/specimens`、`docs/archive` 和专题 `ux/prototype` 的 `git status --short` 输出为空。
- 未覆盖范围包括并行任务的 `apps/macos/`、Go、Xcode、归档版 Antigravity 全量检查、系统辅助功能和 Tab 导航。Beads 与 CEv1 由主控处理。本轮仅提供评审裁决及定向证据。

#### 上轮发现处置

- `MPS-T1-R1-F1` CLOSED。现行命令通过，宽度变异在 460 px 视口触发运行时错误。删除未筛选的 README ID 也会失败。冻结目录零访问，原有检查路径的行为与输出通过同输入对照。
- `MPS-T1-R1-F2` CLOSED。在现行条目注入 `q.width: "280"` 后，`prototype/src/quotaLayout.test.js:288` 在源字段取值处失败。
- `MPS-T1-R1-F3` CLOSED。`prototype/README.md:476-477` 的 15/11 与 `prototype/src/scan-probe.js:20-80` 两个分支的检查条数一致。

#### 评审后差量

- 主控收尾时 `python3 scripts/check-docs.py` 报归档文档 `docs/archive/topics/menubar-provider-switch-ux/architecture.md` 指向 `prototype/README.md` 的锚点失效：本任务改了该节标题。实现者只改 `prototype/README.md` 第 388 至 390 行，恢复原标题并把固定 420 pt 写进正文首句。候选指纹由 `7d994a293c7ee319cb4c4bb24f3a1ce262ac1dd5` 变为 `83353c7777d5ea66f265996c841abe35921346b4`。
- 主控逐行读过差量，确认 `prototype/` 除 README 该三行外无变化，`python3 scripts/check-docs.py` 退出 `0`。实现者在新指纹上重跑任务节四条命令、`--catalog` 检查与全部原型单测，均退出 `0`；非 Health 组首跑因 `t5-agy-zh-light` 既知的批量渲染像素漂移退出 `1`，复跑退出 `0`。
- 该差量不涉及本轮评审的任何判定依据，本轮结论沿用。`--catalog --check --only '^reset-overlay$'` 已按评审建议补入 `tasks.md` 任务 1 的完成命令。
- 完成门禁：CEv1 任务 WorkUnit 两项必需准则在新指纹上均有通过证据，结果 `VERIFIED`。
