---
status: active
topic: menubar-popover-simplification
subject: tasks.md
---

# tasks.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**MPS-R1-F3 · P2 · tasks.md 第 9–33 行**

- 与 [UX 记录](ux-menubar.md) 的同号发现为同一问题：标本出图被排在分解任务里，而最终 UX 必须先于分解批准。
- 💡 修复：标本移到 UX 设计阶段完成，分解不再包含首次出图。
- 处置：OPEN，Beads `ad-menubar-popover-simplification-doc-tasks`。

**MPS-R1-F4 · P2 · tasks.md 第 66–81、105–111 行，测试选择器**

- 风险：任务 5 用源码目录名 `AgentDeckTests` 作为 `-only-testing` 的目标名，命令不会选中任何用例。任务 4 要迁移的旧 schema 与 footer 断言中，有一项在独立的 `SchemaSignalAcceptanceTests` 里，不属于 `MenuBarChromeTests` 选择器，并且有独立的 opt-in 和 HOME 条件。
- 依据：`apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme` 中的测试目标是 `AgentDeckSharedTests`、`AgentDeckAppTests`、`AgentDeckWidgetTests`，主控已核对。`apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift` 第 2940–2992 行为该独立用例类。
- 💡 修复：纠正共享目标选择器；为保留的 schema 行为指定能实际执行的定向断言，并核对所选用例确实运行、未被跳过。
- 处置：OPEN，Beads `ad-menubar-popover-simplification-doc-tasks`。

**MPS-R1-F5 · P2 · tasks.md 第 83–87 行，A9 验收步骤**

- 风险：只给了一个默认启动命令，没有可复现的旧输入、全新安装、语言与外观组合、长名称和失败状态输入，A9 无法照做。
- 依据：`scripts/run-macos-acceptance-app.sh` 第 132–149 行默认只建空 HOME 且只显式传 HOME。原生外观（`MenuBarSurfaceView.swift` 第 1033–1044 行）与本地化（`DesktopCopy.swift` 第 1119 行）是独立输入。
- 💡 修复：逐个隔离入口列明输入、动作、宽度测点和结果归属：空域首开；带旧 DEBUG 输入与已有合法偏好的首开、重开和子页；中英文、浅深色、长名称和失败场景。注明哪些由真实 popover 的注入宿主证明，哪些由独立验收 App 证明。
- 处置：OPEN，Beads `ad-menubar-popover-simplification-doc-tasks`。

**MPS-R1-F6 · P2 · tasks.md 第 46–56 行，标本更新与历史证据**

- 风险：现行标本更新与历史证据冻结之间没有可执行的分界。Antigravity 标本生成器的输出目录在归档专题内，它的检查要求归档清单匹配当前全量源码和用例，T5 改动后无法原样通过，直接重出又会覆盖历史。
- 依据：`prototype/tools/antigravity-specimens.mjs` 第 16–21 行的输出目录和第 616–643 行的检查。`docs/archive/topics/codex-auto-review-pricing/ux/menubar.md` 第 247 行引用 v080 Health 图片，第 319 行锁定其哈希。
- 💡 修复：为受影响的现行 T5 标本和定向检查指定独立的输出位置与命令，保留历史候选的字节和引用；用现行 Antigravity 菜单栏用例验证无摘要且额度仍可读。
- 处置：OPEN，Beads `ad-menubar-popover-simplification-doc-tasks`。

#### 🟡 建议改进

**MPS-R1-F7 · P3 · tasks.md 第 87 行，稳定规格收口**

- 风险：收口只列出 `Menu-bar surface` 段，其他仍承诺 280 pt 或 Provider 页脚的条文会被漏掉。
- 依据：`docs/specs/cli-design.md` 第 3272、3330、3426 行和 `docs/specs/cli-manual.md` 第 1585–1590 行。
- 💡 修复：在已有的稳定规格收口任务里列齐这些差量，保留刷新权限条款。
- 处置：OPEN，Beads `ad-menubar-popover-simplification-doc-tasks`。

#### 🟢 优点

原生文件的交接已经串行，草稿点名的五个待迁移 XCTest 都存在。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，OpenCode `openai/gpt-6.2-sol`，请求 `v0110-t5-design-review-01`，未参与起草。作者为 Codex `gpt-6.2-sol`。同一份批量报告覆盖本专题四份文档，各文档结论分别记录。只读对照版本契约 T5 行与 A8、A9、刷新权限对照，以及原生实现、原型、现行规格和手册。主控抽查 F1、F2、F4 的证据属实后记录结论。
- Reviewed state：分支 `t3/menubar-popover-simplification`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交草稿 blob：requirements.md `339a75dae789697d4c269ab2612a00aab25f128f`，architecture.md `083e4660f17dd21f16c28d3e65e991f16c199096`，ux/menubar.md `9ff5fb802e2d6dce2c8d9c70f599290c10afd3ed`，tasks.md `7bc9b73e2863352a43141d677b313777d9c72ab0`。评审首尾两次哈希一致。
- 证据：`python3 scripts/check-docs.py` 退出 0，仅为结构检查。未构建或启动 App，未运行 XCTest、Go 或 Node 测试，未生成新标本。系统辅助功能与 Tab 导航按项目约定不验收。
- 五项发现均须修复后复评。

#### 下一步指令

修复：menubar-popover-simplification / reviews/tasks.md / MPS-R1-F3、MPS-R1-F4、MPS-R1-F5、MPS-R1-F6、MPS-R1-F7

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

- 五项任务边界与串行文件交接清晰（任务 1 与任务 2 可并行，任务 3 串行承接任务 2 的 Swift 文件，任务 4–5 接续回归与原生验收），所有列举的原型与 Swift 源文件、测试类及方法名、夹具与脚本路径均与仓库现状一致。
- 定向 XCTest 封装 `t5_xctest` 正确使用 `AgentDeckSharedTests` 与 `AgentDeckAppTests` 目标名，隔离临时 HOME 与 DerivedData，并在 `T5_SCHEMA_MATRIX=1` 时满足 `SchemaSignalAcceptanceTests` 的路径前缀与 opt-in 门禁，同时通过 `xcresulttool` 排除 skip 与 0 项执行。
- 任务 5 将注入宿主实时 `NSPopover` 验证与独立签名验收 App 清晰分工，完整覆盖空域首开、旧 `AGENTDECK_TEST_WIDTH=280` 兼容、三项既有偏好保留、四组中英文×浅深色组合、长名与失败场景，且明确排除系统辅助功能与 Tab 导航验收。
- 稳定规格收口列齐了 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md` 中全部残余的 280 pt 与菜单栏 Provider 页脚条文。

#### 📝 总结

- 评审者与方法：独立冷上下文复评 Worker（Antigravity / Gemini Neon，High 档位），未参与起草或修复。只读核对修订后的 `docs/topics/menubar-popover-simplification/tasks.md`、第 1 轮记录 `docs/topics/menubar-popover-simplification/reviews/tasks.md`，并逐项校验 Xcode scheme、全部引用的 Swift 测试类/方法、`scripts/build-macos-app.sh`、`scripts/run-macos-acceptance-app.sh`、归档标本状态及 `docs/specs/cli-design.md`、`docs/specs/cli-manual.md` 行号。
- Reviewed state：分支 `t3/menubar-popover-simplification`，基线 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob：`docs/topics/menubar-popover-simplification/requirements.md` `339a75dae789697d4c269ab2612a00aab25f128f`、`docs/topics/menubar-popover-simplification/architecture.md` `57fd275d3d3e148b314eda621232de274d6381a4`、`docs/topics/menubar-popover-simplification/ux/menubar.md` `fdd9fce2c9ca7b98abebffcd42cca3fefe8f302c`、`docs/topics/menubar-popover-simplification/tasks.md` `5ad51095c0e7454cfb5f9f6769e8fde82727830e`。
- 证据：`python3 scripts/check-docs.py`（退出码 `0`，仅结构检查）；`git diff --check`（退出码 `0`）；`node --test prototype/src/i18n.test.js prototype/src/providerSwitchPicker.test.js prototype/src/quotaLayout.test.js`（41/41 通过，退出码 `0`）；`node --test prototype/src/*.test.js`（323/323 通过，退出码 `0`）；核验 `apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:37-58` 测试目标为 `AgentDeckSharedTests`、`AgentDeckAppTests`、`AgentDeckWidgetTests`；核验全部 27 个引用文件及全部 7 个点名测试方法与 12 个测试类真实存在；核验 `apps/macos/AgentDeckAppTests/MenuBarCases/*.json` 五份夹具宽度均为 `420`；核验 `git diff --stat -- docs/archive prototype/specimens prototype/tools/antigravity-specimens.mjs` 无改动；核验 `docs/topics/menubar-popover-simplification/tasks.md` 无未包装的 `go test` 命令（本专题不涉及 Go 代码修改）。
- 未覆盖范围：未构建或启动 macOS App，未运行 XCTest 或 Go 测试，未重新出图，未查询或写入 Beads 与 CEv1；系统辅助功能与 Tab 导航按项目规则不验收。

#### 上轮发现处置

- `MPS-R1-F3`：**CLOSED**。依据：`docs/topics/menubar-popover-simplification/tasks.md:9,28,31-43` 已将最终 UX 与七张 420 pt 标本确立为前置设计产物，任务 1 `prototype-catalog-cleanup` 改为复用已出图原型并清理目录 280 条件与旧摘要选择器，不再承担首次出图，顺序倒置已消除。
- `MPS-R1-F4`：**CLOSED**。依据：任务 4（`docs/topics/menubar-popover-simplification/tasks.md:69`）已将共享测试选择器纠正为 `AgentDeckSharedTests/DesktopRefreshSchedulerTests` 与 `AgentDeckSharedTests/DesktopRefreshCoordinatorTests`（与 `apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:37-38` 一致）；任务 3（`docs/topics/menubar-popover-simplification/tasks.md:59-65`）及 `t5_xctest`（第 120–139 行）显式迁移并执行独立测试类 `AgentDeckAppTests/SchemaSignalAcceptanceTests/testSchemaSignalMatrixEntryIsExplicitAndIsolated` 与 `T5_SCHEMA_MATRIX=1 t5_xctest AgentDeckAppTests/SchemaSignalAcceptanceTests/testSchemaSignalNativeMatrix`，满足 `apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift:2941-2951` 的 HOME 前缀与 `AGENTDECK_TEST_SCHEMA_ACCEPTANCE=1` 要求，并以 `xcresulttool` 校验实际执行非跳过。
- `MPS-R1-F5`：**CLOSED**。依据：任务 5（`docs/topics/menubar-popover-simplification/tasks.md:74-108`）已按三个隔离入口列明可复现输入、动作、宽度双测点（`NSPopover.contentSize.width` 与 SwiftUI 根/子页宽度）与证据归属：`testFreshAndLegacyInputsKeep420PointPopover` 覆盖空偏好首开及预置三项既有偏好（`desktop.menuBarValue=tokens`、`desktop.menuBarScope=followPanel`、`desktop.periodicRefresh=false`，与 `apps/macos/AgentDeckApp/DesktopPreferences.swift:5-48,80-87` 一致）叠加 `AGENTDECK_TEST_WIDTH=280` 的首开/重开/切页；`test420PointPopoverLanguageAppearanceAndFailureMatrix` 覆盖 `AGENTDECK_TEST_LOCALE`×`AGENTDECK_TEST_APPEARANCE` 四组组合、长名与四类失败/告警快照；独立签名验收 App 命令与 `scripts/run-macos-acceptance-app.sh:75-156` 一致并显式传入四组独立 HOME、语言、外观及旧宽度输入。
- `MPS-R1-F6`：**CLOSED**。依据：任务 1（`docs/topics/menubar-popover-simplification/tasks.md:37-43`）明确将 T5 现行标本限定在 `docs/topics/menubar-popover-simplification/ux/prototype/` 并使用 `--t5 --check` 验证，明确保留 `prototype/specimens/v080-menubar`、`usage-round`、归档专题锁定图片（含 `docs/archive/topics/codex-auto-review-pricing/ux/menubar.md`）及归档版 `antigravity-specimens.mjs` 字节与清单，并说明现行 Antigravity 验证改由 T5 定向标本承担；核验工作树中归档标本与清单零改动。
- `MPS-R1-F7`：**CLOSED**。依据：任务 5 稳定规格收口（`docs/topics/menubar-popover-simplification/tasks.md:111`）已列齐 `docs/specs/cli-design.md:852,3272,3330,3353-3359,3426` 及 `docs/specs/cli-manual.md:142,1585-1590` 的全部 280 pt 与菜单栏 Provider 页脚条文，并明确保留 `docs/specs/cli-manual.md:1603-1605` 及 `Quota refresh triggers` 的刷新权限规则。
