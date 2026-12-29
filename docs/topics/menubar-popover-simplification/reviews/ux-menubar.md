---
status: active
topic: menubar-popover-simplification
subject: ux/menubar.md
---

# ux/menubar.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**MPS-R1-F3 · P2 · ux/menubar.md 第 11–19、41–53 行，tasks.md 第 9–33 行**

- 风险：所引图片只能证明旧布局，其中 picker 标本的条件明确是 280 pt。去掉摘要后右下 Health 的定位、420 pt 长名称、中英文与浅深色的呈现都没有渲染证据。补齐标本又被排在尚未通过评审的分解任务里，顺序倒置。
- 依据：`prototype/src/menubarCases.js` 第 48 行的 picker 标本条件为 280 pt。`docs/documentation-workflow.md` 第 189–205、354–365 行要求渲染证据绑定具体内容，最终 UX 先于分解批准。
- 💡 修复：共享原型出图属于本专题 UX 设计工作。先在原型里做出去摘要后的 420 pt 标本并登记内容标识，再评审最终 UX，然后才批准实施分解。
- 处置：OPEN，Beads `ad-menubar-popover-simplification-doc-ux-menubar`。

#### 🟡 建议改进

无其他发现。

#### 🟢 优点

交互差量明确：删除底部服务商摘要与 280 pt 分支，顶部切换、返回、回读、刷新入口和 Health 沿用现有行为。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，OpenCode `openai/gpt-6.2-sol`，请求 `v0110-t5-design-review-01`，未参与起草。作者为 Codex `gpt-6.2-sol`。同一份批量报告覆盖本专题四份文档，各文档结论分别记录。只读对照版本契约 T5 行与 A8、A9、刷新权限对照，以及原生实现、原型、现行规格和手册。主控抽查 F1、F2、F4 的证据属实后记录结论。
- Reviewed state：分支 `t3/menubar-popover-simplification`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交草稿 blob：requirements.md `339a75dae789697d4c269ab2612a00aab25f128f`，architecture.md `083e4660f17dd21f16c28d3e65e991f16c199096`，ux/menubar.md `9ff5fb802e2d6dce2c8d9c70f599290c10afd3ed`，tasks.md `7bc9b73e2863352a43141d677b313777d9c72ab0`。评审首尾两次哈希一致。
- 证据：`python3 scripts/check-docs.py` 退出 0，仅为结构检查。未构建或启动 App，未运行 XCTest、Go 或 Node 测试，未生成新标本。系统辅助功能与 Tab 导航按项目约定不验收。
- 本发现同时约束 tasks.md 的任务顺序，在两份记录里用同一编号。

#### 下一步指令

修复：menubar-popover-simplification / reviews/ux-menubar.md / MPS-R1-F3

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 🟢 优点

- 七张 420 pt（2 倍像素 `896×1576`）标本已补齐并逐张以 Git blob 绑定，覆盖中英文、浅深色、主面板、Health 详情、刷新失败、Antigravity 确认与旧 `width=280` 保留读数、以及长 Provider/凭据名二次确认。
- 逐图人工目视核验与文档描述完全一致：底部服务商摘要、文案及竖线均已移除，右下 Health 按钮与警示点/选中态保留在同一底边；长名称在列表省略并在确认区完整换行无裁切无重叠；两张 Antigravity 额度标本均清晰展示 `82%` 读数且与同窗既有观感一致。
- 共享原型改动克制（`Popover.jsx`、`Stage.jsx`、`ProviderSwitchPicker.jsx`、`PricingSpecimens.jsx`、`i18n.js`、`styles.css`、`menubarCases.js`、`menubar-specimens.mjs`、`t5-menubar-checks.mjs`），全量 323 项原型单测全部通过，未改动任何归档专题标本字节。

#### 📝 总结

- 评审者与方法：独立冷上下文复评 Worker（Antigravity / Gemini Neon，High 档位），未参与起草或修复。只读核对修订后的 `docs/topics/menubar-popover-simplification/ux/menubar.md`、第 1 轮记录 `docs/topics/menubar-popover-simplification/reviews/ux-menubar.md`、原型改动与定向断言 `prototype/tools/t5-menubar-checks.mjs`，并逐张打开全部七张 PNG 标本图片进行目视核验及 `git hash-object` 字节比对。
- Reviewed state：分支 `t3/menubar-popover-simplification`，基线 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob：`docs/topics/menubar-popover-simplification/requirements.md` `339a75dae789697d4c269ab2612a00aab25f128f`、`docs/topics/menubar-popover-simplification/architecture.md` `57fd275d3d3e148b314eda621232de274d6381a4`、`docs/topics/menubar-popover-simplification/ux/menubar.md` `fdd9fce2c9ca7b98abebffcd42cca3fefe8f302c`、`docs/topics/menubar-popover-simplification/tasks.md` `5ad51095c0e7454cfb5f9f6769e8fde82727830e`。七张标本 blob 全部一致：`t5-main-zh-dark.png` `40b94792e58de025d85e2f16b87a7ecfd01ee5b0`、`t5-health-en-light.png` `743226657881510869c98ed6e5f30543d362321b`、`t5-refresh-en-dark.png` `f48cc2db9987e439af2258bd0ef828d11873b61f`、`t5-agy-en-light.png` `a1b09be5399ecbade6407d674c8bbba0cf4c7d54`、`t5-agy-zh-light.png` `4b3ec87bcc9fcec241313803a65be132c23b60bc`、`t5-picker-en-dark.png` `893ab1e5594c3b940b5aab6178e303e892528590`、`t5-picker-zh-light.png` `5e4071f7414ed8716196ab868d667088b4d1459f`。
- 证据：`python3 scripts/check-docs.py`（退出码 `0`，仅结构检查）；`git diff --check`（退出码 `0`）；`node --test prototype/src/i18n.test.js prototype/src/providerSwitchPicker.test.js prototype/src/quotaLayout.test.js`（41/41 通过，退出码 `0`）；`node --test prototype/src/*.test.js`（323/323 通过，退出码 `0`）；七张标本 PNG 尺寸核验均为 `896×1576`（2× 含四周 14 px 留白的 420×760 面板）且人工目视核验通过；`git diff --stat -- docs/archive prototype/specimens prototype/tools/antigravity-specimens.mjs` 为空。
- 未覆盖范围：未重新运行无头 Chrome 出图或覆盖标本，未构建或启动 macOS App，未执行 XCTest 或 Go 测试，未查询或写入 Beads 与 CEv1；系统辅助功能与 Tab 导航按项目规则不验收。

#### 上轮发现处置

- `MPS-R1-F3`：**CLOSED**。依据：作者已先在共享原型中移除底部服务商摘要与 280 pt 渲染路径（`prototype/src/Popover.jsx:1638-1647,1927-1931,2209-2220`、`prototype/src/Stage.jsx:49-218`、`prototype/src/styles.css:1687-1725`），在 `docs/topics/menubar-popover-simplification/ux/prototype/` 产出全部七张 420 pt 标本并在 `docs/topics/menubar-popover-simplification/ux/menubar.md:36-56` 登记了逐张 Git blob 与可复现 `--t5 --check` 命令。逐图目视核验确认全部七张图均满足 420 宽度、无底部摘要、右下 Health 保留、中英文与浅深色成立、长名完整换行不重叠、`82%` 额度可读；最终 UX 已先于任务分解就绪。
