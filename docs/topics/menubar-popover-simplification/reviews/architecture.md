---
status: active
topic: menubar-popover-simplification
subject: architecture.md
---

# architecture.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**MPS-R1-F1 · P2 · architecture.md 第 39–44 行，刷新权限表**

- 风险：表中把「人员激活顶栏手动刷新按钮」直接映射成 `--manual`，没有写明普通 AppKit action 即使由键盘触发也走旧手动权限。照此实施可能扩大 Antigravity 主动查询权限。
- 依据：使用手册第 1603–1605 行只给指针或 VoiceOver 激活显式权限。`apps/macos/AgentDeckApp/MenuBarSurfaceView.swift` 第 948–977 行按激活方式分流，`apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift` 第 439–466 行断言普通 `performClick` 为 legacy。
- 💡 修复：把两类入口分别列入表中，写明按钮显示「重试」时沿用相同分流。
- 处置：OPEN，Beads `ad-menubar-popover-simplification-doc-arch`。

**MPS-R1-F2 · P2 · architecture.md 第 27 行，原型文案迁移**

- 风险：只列出迁移 `dict.footer.providers`，随后要求移除摘要字典。确认态仍读取另外两个键，照清单执行会缺文案或渲染失败。
- 依据：`prototype/src/ProviderSwitchPicker.jsx` 第 225 行读取 `dict.footer.providers`，第 236、238 行读取 `dict.footer.current` 与 `dict.footer.switchTo`。主控已核对这三行。
- 💡 修复：三个仍在用的键及双语译文一并迁到 picker 字典，以确认态渲染作回归检查。
- 处置：OPEN，Beads `ad-menubar-popover-simplification-doc-arch`。

#### 🟡 建议改进

无其他发现。

#### 🟢 优点

原生 FooterView 的摘要标识、悬停全文、竖线和独立 Health 按钮，以及 picker 仍使用的 `footerProviderUnavailable`，都与源码一致。五份原生用例夹具的宽度均为 420。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，OpenCode `openai/gpt-6.2-sol`，请求 `v0110-t5-design-review-01`，未参与起草。作者为 Codex `gpt-6.2-sol`。同一份批量报告覆盖本专题四份文档，各文档结论分别记录。只读对照版本契约 T5 行与 A8、A9、刷新权限对照，以及原生实现、原型、现行规格和手册。主控抽查 F1、F2、F4 的证据属实后记录结论。
- Reviewed state：分支 `t3/menubar-popover-simplification`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交草稿 blob：requirements.md `339a75dae789697d4c269ab2612a00aab25f128f`，architecture.md `083e4660f17dd21f16c28d3e65e991f16c199096`，ux/menubar.md `9ff5fb802e2d6dce2c8d9c70f599290c10afd3ed`，tasks.md `7bc9b73e2863352a43141d677b313777d9c72ab0`。评审首尾两次哈希一致。
- 证据：`python3 scripts/check-docs.py` 退出 0，仅为结构检查。未构建或启动 App，未运行 XCTest、Go 或 Node 测试，未生成新标本。系统辅助功能与 Tab 导航按项目约定不验收。
- 两项发现都在本文档内，修复后复评。

#### 下一步指令

修复：menubar-popover-simplification / reviews/architecture.md / MPS-R1-F1、MPS-R1-F2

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

- 刷新权限映射与源码逐项吻合：明确区分顶栏按钮的普通 AppKit action（含键盘激活与通用 `performClick`）走 `--legacy-manual`、指针或 VoiceOver 显式激活回调走 `--manual`，并说明「重试」按钮沿用相同分流，避免扩大 Antigravity 主动探测权限。
- 原型文案迁移与实现同步：`dict.footer.{providers,current,switchTo}` 已完整迁至 `dict.picker.{providers,confirmCurrent,switchTo}`，并保留 `dict.picker.current` 原义，双语单元测试与确认态标本均已覆盖。
- 原生几何常量、偏好键清单、删除库存与保留消费者边界清晰，引用的 Swift 文件与行号均与当前仓库一致。

#### 📝 总结

- 评审者与方法：独立冷上下文复评 Worker（Antigravity / Gemini Neon，High 档位），未参与起草或修复。只读核对修订后的 `docs/topics/menubar-popover-simplification/architecture.md`、第 1 轮记录 `docs/topics/menubar-popover-simplification/reviews/architecture.md`，以及 `apps/macos/`、`prototype/`、`docs/specs/cli-manual.md` 与 `docs/specs/cli-design.md` 的实际实现。
- Reviewed state：分支 `t3/menubar-popover-simplification`，基线 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob：`docs/topics/menubar-popover-simplification/requirements.md` `339a75dae789697d4c269ab2612a00aab25f128f`、`docs/topics/menubar-popover-simplification/architecture.md` `57fd275d3d3e148b314eda621232de274d6381a4`、`docs/topics/menubar-popover-simplification/ux/menubar.md` `fdd9fce2c9ca7b98abebffcd42cca3fefe8f302c`、`docs/topics/menubar-popover-simplification/tasks.md` `5ad51095c0e7454cfb5f9f6769e8fde82727830e`。
- 证据：`python3 scripts/check-docs.py`（退出码 `0`，仅结构检查）；`git diff --check`（退出码 `0`）；`node --test prototype/src/i18n.test.js prototype/src/providerSwitchPicker.test.js prototype/src/quotaLayout.test.js`（41/41 通过，退出码 `0`）；`node --test prototype/src/*.test.js`（323/323 通过，退出码 `0`）。源码核对覆盖 `apps/macos/AgentDeckApp/MenuBarSurfaceView.swift:134-164,948-978,1033-1046,1474-1496`、`apps/macos/AgentDeckApp/MenuBarItemController.swift:701-710`、`apps/macos/AgentDeckApp/MenuBarViewModel.swift:1676-1677,2010-2030`、`apps/macos/AgentDeckApp/DesktopPreferences.swift:5-48,80-87`、`apps/macos/AgentDeckApp/DesktopCopy.swift:12,503-504,966,1047,1119`、`apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift:439-467`、`prototype/src/i18n.js:11,17,604,610`、`prototype/src/ProviderSwitchPicker.jsx:225,236,238`、`docs/specs/cli-manual.md:1603-1605`。
- 未覆盖范围：未重新出图，未构建或启动 macOS App，未执行 XCTest 或 Go 测试，未查询或写入 Beads 与 CEv1；系统辅助功能与 Tab 导航按项目规则不验收。

#### 上轮发现处置

- `MPS-R1-F1`：**CLOSED**。依据：`docs/topics/menubar-popover-simplification/architecture.md:39-45` 已在刷新权限表中分列「顶栏按钮的普通 AppKit action，含键盘激活及通用 `performClick`」（映射为 `--legacy-manual`，Antigravity 仅读本地、主动探测为零）与「指针激活顶栏按钮，或 VoiceOver 调用其显式激活回调」（映射为 `--manual`，每次动作一次），并在第 45 行明确「重试」为同一按钮、沿用相同分流，且准确对应 `apps/macos/AgentDeckApp/MenuBarSurfaceView.swift:948-978`、`apps/macos/AgentDeckApp/MenuBarViewModel.swift:2010-2029`、`apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift:439-467` 及 `docs/specs/cli-manual.md:1603-1605`。
- `MPS-R1-F2`：**CLOSED**。依据：`docs/topics/menubar-popover-simplification/architecture.md:27` 已将 `dict.footer.{providers,current,switchTo}` 一并迁为 `dict.picker.{providers,confirmCurrent,switchTo}`，保留中英文三对译文及原 `dict.picker.current` 语义；源码核对 `prototype/src/i18n.js:11,17,604,610`、`prototype/src/ProviderSwitchPicker.jsx:225,236,238`、`prototype/src/i18n.test.js:29-38` 及全原型 `rg` 确认已无 `dict.footer` 或 `schemaSignalFooter` 残留消费者，且中英文确认态标本均正确显示三组文案。
