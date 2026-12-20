---
status: active
topic: menubar-popover-simplification
subject: requirements.md
---

# requirements.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无针对本文档的发现。同批其余三份文档的发现见各自记录。

#### 🟢 优点

覆盖 T5 交付边界、A8 与 A9 的分工，以及 Widget、CLI 窄终端和 T7 账号状态规则的边界。核实未发现已出货的持久化宽度键：原生默认 420，只有 DEBUG 的 `AGENTDECK_TEST_WIDTH=280` 读入 280，当前偏好键、菜单栏设置及 `v0.5.0`、`v0.10.0` 历史均无宽度读写。旧 280 pt 兼容只需验证 DEBUG 启动输入失效且原有偏好保留，不需要新增迁移键。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，OpenCode `openai/gpt-6.2-sol`，请求 `v0110-t5-design-review-01`，未参与起草。作者为 Codex `gpt-6.2-sol`。同一份批量报告覆盖本专题四份文档，各文档结论分别记录。只读对照版本契约 T5 行与 A8、A9、刷新权限对照，以及原生实现、原型、现行规格和手册。主控抽查 F1、F2、F4 的证据属实后记录结论。
- Reviewed state：分支 `t3/menubar-popover-simplification`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交草稿 blob：requirements.md `339a75dae789697d4c269ab2612a00aab25f128f`，architecture.md `083e4660f17dd21f16c28d3e65e991f16c199096`，ux/menubar.md `9ff5fb802e2d6dce2c8d9c70f599290c10afd3ed`，tasks.md `7bc9b73e2863352a43141d677b313777d9c72ab0`。评审首尾两次哈希一致。
- 证据：`python3 scripts/check-docs.py` 退出 0，仅为结构检查。未构建或启动 App，未运行 XCTest、Go 或 Node 测试，未生成新标本。系统辅助功能与 Tab 导航按项目约定不验收。
- 完成门禁未查询：同专题其余文档仍在修复，文档集的证据登记待整体通过后一并核对。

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

- 固定 420 pt 宽度、移除底部服务商摘要、保留顶部 Provider 切换与右下 Health、维持既有刷新权限及 T4/T7/Widget/CLI 边界的表述清晰稳定。
- 明确按项目常设规则将系统辅助功能与 Tab 键盘导航标注为未执行、单独核对 ⌘R，且未越权宣称 A8/A9 已通过。
- 第 1 轮已通过评审，本轮在 `architecture.md`、`ux/menubar.md` 与 `tasks.md` 修订及 420 pt 原型标本落地后，需求边界与验收口径依然一致、未被架空。

#### 📝 总结

- 评审者与方法：独立冷上下文复评 Worker（Antigravity / Gemini Neon，High 档位），未参与起草或修复。只读核对工作区文档哈希、`v0-11-0-contract` 的 T5/A8/A9 及刷新权限对照，以及同专题修订后的 `architecture.md`、`ux/menubar.md`、`tasks.md` 与共享原型改动。
- Reviewed state：分支 `t3/menubar-popover-simplification`，基线 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob：`docs/topics/menubar-popover-simplification/requirements.md` `339a75dae789697d4c269ab2612a00aab25f128f`（较第 1 轮未变更）、`docs/topics/menubar-popover-simplification/architecture.md` `57fd275d3d3e148b314eda621232de274d6381a4`、`docs/topics/menubar-popover-simplification/ux/menubar.md` `fdd9fce2c9ca7b98abebffcd42cca3fefe8f302c`、`docs/topics/menubar-popover-simplification/tasks.md` `5ad51095c0e7454cfb5f9f6769e8fde82727830e`。契约 `docs/topics/v0-11-0-contract/tasks.md` blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534` 核对一致。
- 证据：`python3 scripts/check-docs.py`（退出码 `0`，仅结构检查）；`git diff --check`（退出码 `0`）；`node --test prototype/src/i18n.test.js prototype/src/providerSwitchPicker.test.js prototype/src/quotaLayout.test.js`（41/41 通过，退出码 `0`）；`node --test prototype/src/*.test.js`（323/323 通过，退出码 `0`）。
- 未覆盖范围：未重新出图，未构建或启动 macOS App，未执行 XCTest 或 Go 测试，未查询或写入 Beads 与 CEv1；系统辅助功能与 Tab 导航按项目规则不验收。

#### 上轮发现处置

无针对本文档的第 1 轮发现。本文档第 1 轮已 `PASS`，本轮复核确认 blob `339a75dae789697d4c269ab2612a00aab25f128f` 未变动，且同专题其余三份文档的修复未与本文档冲突或架空其目标与验收边界。
