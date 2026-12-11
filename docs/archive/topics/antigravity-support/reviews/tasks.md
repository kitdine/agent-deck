---
status: historical
topic: antigravity-support
subject: tasks.md
retired: 2026-12-09
---

# 评审记录：antigravity-support / tasks.md

## Round 1 — 2026-12-01

### 📋 评审报告：antigravity-support / tasks.md

📊 综合评分: 72/100

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

- **TASKS-R1-F1** `[P1]` [tasks.md:49-50](../tasks.md#L49-L50)（关联 [tasks.md:68-69](../tasks.md#L68-L69)） — **`internal/quota/state.go` 在全部分片中完全缺位，导致 Schema 40 窗口持久形态、同刻手动优先合并与防未知/禁用行污染 `ApplyObservation` 失去落点**
  - **行为风险**：[tasks.md:40](../tasks.md#L40) 规定共享文件以各切片所列符号划界，但切片 1 与切片 4 均漏列 `internal/quota/state.go`，导致 `Observation` 缺少 Schema 40 字段、`Accept`/`SelectObservation` 缺少 Antigravity 同刻优先 `antigravity_quota`、且 `ApplyObservation` 无法排除 `used_percent_known=0` 与禁用行。
  - **证据**：[state.go:10-120](../../../../../internal/quota/state.go#L10-L120)、[store.go:129-133](../../../../../internal/quota/store.go#L129-L133)、[architecture.md:136](../architecture.md#L136)、[architecture.md:309](../architecture.md#L309)。
  - 💡 **定向修复**：在切片 1 补列 `internal/quota/state.go` 的 `Observation` Schema 40 字段扩展与兼容读写；在切片 4 补列 `Accept`/`SelectObservation`（Antigravity 同刻优先 `antigravity_quota`）与 `ApplyObservation`（`used_percent_known=0` 及禁用行不参与差值重置且不污染 `Prior`）及 `state_test.go` 回归测试。
  - **处置**：`-> open`

- **TASKS-R1-F2** `[P1]` [tasks.md:69](../tasks.md#L69)（关联 [tasks.md:88-91](../tasks.md#L88-L91)、[tasks.md:95-97](../tasks.md#L95-L97)） — **架构 §7.1/§7.3 新增的 `selected_clients` Wire/App Group 字段在切片 4、7、8 全链条落空**
  - **行为风险**：架构要求以显式 `selected_clients` 区分「未在设置中选中」与「旧 wire 缺端」，但全仓尚无该字段且切片 4、7、8 均未分配生产、解码、App Group 透传与 Widget 读取回退。
  - **证据**：[subscription.go:17-22](../../../../../internal/desktop/subscription.go#L17-L22)、[architecture.md:327](../architecture.md#L327)、[architecture.md:366](../architecture.md#L366)。
  - 💡 **定向修复**：在切片 4（或切片 7 Go 同步）明确由 `SubscriptionSnapshot` 输出 additive `selected_clients`；在切片 7 明确由 `DesktopWire.swift`、`AppGroupSnapshotBytes.swift`、`WidgetSnapshotPublisher.swift` 解码透传；在切片 8 明确 `WidgetDomain.swift` `presentedQuotaClients` 消费并保留旧快照缺席回退。
  - **处置**：`-> open`

- **TASKS-R1-F3** `[P1]` [tasks.md:50-52](../tasks.md#L50-L52)（关联 [tasks.md:63-64](../tasks.md#L63-L64)、[tasks.md:69-71](../tasks.md#L69-L71)、[tasks.md:88-91](../tasks.md#L88-L91)） — **四类跨切片强耦合契约金标、AST 词表校验与 Swift Verifier 文件边界/生成命令缺漏，定向单测放行而全量回归必挂**
  - **行为风险**：(1) `session_scope.go`、`cmd/agentdeck/desktop.go`、`widget_summary_test.go`、`session-scope-batch.json` 及 Swift `DesktopSessionScopeSelectionV1.clients` / 9→12 断言缺漏；(2) `internal/doctor/vocabulary_test.go` 未列于切片 4/7；(3) `synthetic-snapshot.json`（`AGENTDECK_UPDATE_SNAPSHOT_PERFORMANCE_FIXTURE=1`）与 `phase7/gui-json-contract.json`（`UPDATE_AGENTDECK_GOLDEN=1`）未纳入对应切片；(4) `AgentDeckVerification/main.swift`、`desktop/fixtures/v1/verify.swift`、`DesktopWireTests.swift`、`DesktopRefreshCoordinatorTests.swift`、`serving_schema_contract_test.go` 硬编码 Schema 39/三端范围未补锚点。
  - **证据**：[session_scope.go:51-169](../../../../../internal/desktop/session_scope.go#L51-L169)、[widget_summary_test.go:23-485](../../../../../internal/desktop/widget_summary_test.go#L23-L485)、[vocabulary_test.go:136-203](../../../../../internal/doctor/vocabulary_test.go#L136-L203)、[snapshot_performance_contract_test.go:1277](../../../../../cmd/agentdeck/snapshot_performance_contract_test.go#L1277)、[e2e_test.go:314-325](../../../../../cmd/agentdeck/e2e_test.go#L314-L325)、[serving_schema_contract_test.go:15-27](../../../../../cmd/agentdeck/serving_schema_contract_test.go#L15-L27)、[main.swift:37-151](../../../../../apps/macos/AgentDeckVerification/main.swift#L37-L151)、[verify.swift:383-465](../../../../../desktop/fixtures/v1/verify.swift#L383-L465)。
  - 💡 **定向修复**：在切片 1、3、4、5、7 分别补齐上述文件边界、金标更新环境变量、AST 词表测试命令与 Swift Verifier 精确锚点。
  - **处置**：`-> open`

- **TASKS-R1-F4** `[P1]` [tasks.md:89-91](../tasks.md#L89-L91)（关联 [tasks.md:95-97](../tasks.md#L95-L97)） — **切片 7（22 个 Swift 文件）与切片 8（11 个纯 Swift 文件）将全部 Swift 编译与定向 XCTest 推至任务 9，纯 Swift 切片在自身 L3 验收中零编译零单测证据**
  - **行为风险**：违背 [project-rules.md:76-103](../../../../../.agent-instructions/project-rules.md#L76-L103) 在本层运行定向验证的要求，导致切片 7、8 评审与 CEv1 门禁缺乏编译和运行时单测证据。
  - **证据**：[tasks.md:91](../tasks.md#L91)、[tasks.md:97](../tasks.md#L97)、[check-widget-sandbox.sh:50-108](../../../../../scripts/check-widget-sandbox.sh#L50-L108)。
  - 💡 **定向修复**：为切片 1（涉及 `DesktopWire.swift`）、切片 7 与切片 8 指定快速定向 Swift 编译/单测入口（`swift test --package-path apps/macos --filter ...` 与隔离 `HOME` 的定向 `xcodebuild -only-testing:<TestTarget>/<TestClass>`），保留 `bash scripts/test-macos-app.sh` 为任务 9 最终全量门禁。
  - **处置**：`-> open`

#### 🟡 建议改进（推荐修复）

- **TASKS-R1-F5** `[P2]` [tasks.md:41](../tasks.md#L41)（关联 [reviews/ux-settings.md:98](./ux-settings.md#L98)） — **`tasks.md:41` 仍宣称四份 UX 为 `framework` 待对账（与同工作树已完成的 Stage 7a `final` 状态冲突），且 `reviews/ux-settings.md` 误引不存在的 `§6`**
  - **行为风险**：同工作树中文档集状态表述自相矛盾，且 `ux/settings.md` 数据需求位于 `## 5. 数据需求`。
  - **证据**：[tasks.md:41](../tasks.md#L41)、[ux/settings.md:77-88](../ux/settings.md#L77-L88)、[architecture.md:375](../architecture.md#L375)、[reviews/ux-settings.md:98](./ux-settings.md#L98)。
  - 💡 **定向修复**：更新 `tasks.md:41` 准确反映 Stage 7a 已零实质变更升格为 `final` 并于 `reviews/ux-*.md` 登记证据复用；将 `reviews/ux-settings.md:98` 中的 `本文 §6` 修正为 `本文 §5`（已由主控同步修正）。
  - **处置**：`-> open`

- **TASKS-R1-F6** `[P2]` [tasks.md:75-78](../tasks.md#L75-L78) — **切片 5 声明「`doctor` 的可执行发现复用存在性查找」并跑 `./internal/doctor`，但文件清单漏列 `internal/doctor/` 且未界定与 `vocabulary_test.go` 的约束边界**
  - **行为风险**：未列明 `internal/doctor/` 消费文件及不得擅自新增未登记 `Check.Name` 的约束，实施时易与 `vocabulary_test.go` 及 `MenuBarViewModelTests.swift` 强白名单冲突。
  - **证据**：[tasks.md:75-78](../tasks.md#L75-L78)、[doctor.go:72](../../../../../internal/doctor/doctor.go#L72)、[vocabulary_test.go:55-204](../../../../../internal/doctor/vocabulary_test.go#L55-L204)、[architecture.md:94](../architecture.md#L94)。
  - 💡 **定向修复**：在切片 5 明确导出 `internal/quota` 只读可执行存在性查找函数，补列 `internal/doctor/` 实际消费/测试锚点，并注明不得擅自新增架构 §3.1 未登记的 `Check.Name`。
  - **处置**：`-> open`

#### 🟢 优点

- 9 个切片覆盖全部核心契约，DAG 无环，所引 ~95 处既有仓内路径与精确行号全部实测存在，3 条架构 Round 2 衔接提示均已落位，严格坚守 Option B ToS 红线与项目包装脚本规范。

#### 📝 总结

- **Reviewed state**: `HEAD=51a1acfabf8375830c8dd9aa52364cc0366acfef`, `docs/topics/antigravity-support/tasks.md` blob `1f33da3905e1a7d949522e44f0a7b6d7adfbb44d`, CEv1 content SHA-256 `4aeb531b8d2ab6600541ec5940c586be1c16b4ed864087917ecda6c7cbc7093f`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立评审（`antigravity` / `gemini-4-neon-xhigh`，Round 1）；主控线程核验后落盘。Target Class: `Design or Contract`，覆盖 [tasks.md](../tasks.md) 与 Stage 7a 四份 UX `final` 升格。
- **Evidence**: `check-topic-docs.sh`、`check-docs.py`、`check-review-records.py`、`make check-whitespace`、`git diff --check` 全退出码 `0`；核对 Go/Swift 金标、AST 词表、Verifier 与 XCTest 源码锚点定位 6 项发现。
- **裁决说明**：存在 4 项 P1 与 2 项 P2 切片边界/校验缺口，依零延期规则裁决为 `FAIL`，交 `codex / gpt-6.2-sol @ max + priority` 定向修复后进入 Round 2 复评。
- **Completion gate**: `NOT_VERIFIED`

## Round 2 — 2026-12-01

### 📋 复评报告：antigravity-support / tasks.md（Round 2）

📊 综合评分: 84/100

✅ 结论: FAIL

#### Round 1 问题逐项复核（`TASKS-R1-F1`–`TASKS-R1-F6`）

| 编号 | 级别 | 复核结论 | 修复落点与独立核验证据 |
| --- | --- | --- | --- |
| **TASKS-R1-F1** | `P1` | **closed** | [tasks.md:99](../tasks.md#L99) 与 [tasks.md:129-130](../tasks.md#L129-L130) 补齐 `internal/quota/{state.go,state_test.go}` 在切片 1、4 的归属与验收。 |
| **TASKS-R1-F2** | `P1` | **closed** | [tasks.md:131](../tasks.md#L131)、[tasks.md:153](../tasks.md#L153)、[tasks.md:180](../tasks.md#L180) 实现 `selected_clients` 全链路闭环。 |
| **TASKS-R1-F3** | `P1` | **closed** | [tasks.md:47-52](../tasks.md#L47-L52)、[tasks.md:100-109](../tasks.md#L100-L109)、[tasks.md:120-124](../tasks.md#L120-L124)、[tasks.md:154-173](../tasks.md#L154-L173) 补齐四类跨切片契约金标、AST 词表与 Swift Verifier 锚点。 |
| **TASKS-R1-F4** | `P1` | **closed** | [tasks.md:54-92](../tasks.md#L54-L92)、[tasks.md:107-109](../tasks.md#L107-L109)、[tasks.md:161-174](../tasks.md#L161-L174)、[tasks.md:183-188](../tasks.md#L183-L188) 补齐切片 1、7、8 隔离定向 Swift/XCTest 入口。 |
| **TASKS-R1-F5** | `P2` | **closed** | [tasks.md:41](../tasks.md#L41) 已同步 Stage 7a `final` 升格与证据复用，[reviews/ux-settings.md:98](./ux-settings.md#L98) 已修正为 `本文 §5`。 |
| **TASKS-R1-F6** | `P2` | **closed** | [tasks.md:138](../tasks.md#L138) 明确 `internal/quota` 导出只读查找、`managed_command_owner` 归切片 4 及新增 `Check.Name` 白名单约束。 |

#### 🔴 严重问题（必须修复）

- **TASKS-R2-F1** `[P1]` [tasks.md:161-174](../tasks.md#L161-L174)（关联 [tasks.md:152-155](../tasks.md#L152-L155)） — **切片 7 定向 Swift 校验漏列两处会被本切片改动直接破坏的既有测试（`MenuBarChromeTests` 与 `EmbeddedHelperRunnerTests`）**
  - **行为风险**：[MenuBarChromeTests.swift:210-242](../../../../../apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift#L210-L242) 断言 `button.keyEquivalent == "r"`，[EmbeddedHelperRunnerTests.swift:289-327](../../../../../apps/macos/AgentDeckTests/EmbeddedHelperRunnerTests.swift#L289-L327) 断言旧 `manual: true` 传 `--manual` 及单 `state_root_id`，均被切片 7 定向过滤遗漏。
  - 💡 **定向修复**：在切片 7 明确同步更新 `MenuBarChromeTests.swift:241-242` 与 `EmbeddedHelperRunnerTests.swift:289-327`；在 [tasks.md:161](../tasks.md#L161) `--filter` 补入 `EmbeddedHelperRunnerTests/testQuota`（及新增 `Antigravity` 用例，避开依赖 `AGENTDECK_NATIVE_FIXTURE_ROOT` 的用例），并在 [tasks.md:165-174](../tasks.md#L165-L174) 补入 `-only-testing:AgentDeckAppTests/MenuBarChromeTests`。
  - **处置**：`-> open`

- **TASKS-R2-F2** `[P1]` [tasks.md:105](../tasks.md#L105)（关联 [tasks.md:124](../tasks.md#L124)、[tasks.md:133](../tasks.md#L133)） — **切片 1、3、4 的定向 Go `-run` 过滤正则漏掉本切片必破/必改的既有契约测试**
  - **行为风险**：切片 1 漏掉 `TestServingClaudeLocalQuotaSchemaRetainsCompatiblePredecessors`、`TestClaudeLocalQuotaMigrationPreservesQuotaRows`、`TestQuotaSampleNumberedUpgrade`、`TestPortableQuotaIdentityScrubsCoreBytes`；切片 3 漏掉 `TestCanonicalFixturesDecodeAndExcludeForbiddenKeys`、`TestSessionsPeriodsAreProducerComputedForEveryScope`、`TestDesktopSessionScopeCommand`；切片 4 漏掉 `TestManagedCommandOwnerCases` 与既有 `TestApplyObservation*`/`TestSelectObservation*`/`TestAccept*`。
  - 💡 **定向修复**：在切片 1、3、4 分别扩充 `-run` 覆盖上述全部必破/必改测试，并在切片 1、3 显式注明同步更新对应旧 schema 39 / 9 项断言测试文件。
  - **处置**：`-> open`

#### 🟡 建议改进（推荐修复）

- **TASKS-R2-F3** `[P2]` [tasks.md:49-52](../tasks.md#L49-L52) — **共用金标验证命令更新 `gui-json-contract.json` 后未不带更新变量复跑 `TestIsolatedEndToEndFlow`**
  - **行为风险**：[e2e_test.go:314-331](../../../../../cmd/agentdeck/e2e_test.go#L314-L331) 在 `UPDATE_AGENTDECK_GOLDEN=1` 时写完金标提前 `return`，跳过了 `assertCommandContracts` 与凭据防泄漏断言。
  - 💡 **定向修复**：将 [tasks.md:51](../tasks.md#L51) 改为不带 `UPDATE_AGENTDECK_GOLDEN` 复跑 `scripts/run-go-test.sh ./cmd/agentdeck -run '^Test(IsolatedEndToEndFlow|GUIJSONContractFixture)$'`。
  - **处置**：`-> open`

#### 📝 总结

- **Reviewed state**: `HEAD=51a1acfabf8375830c8dd9aa52364cc0366acfef`, `docs/topics/antigravity-support/tasks.md` blob `cae8c2921c39bf41ead6025eb2c6f349347e24b1`, CEv1 content SHA-256 `8c357272e393ba291a83396d3a671624e90c2fed4d7bc48cc1200be5494997f4`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立复评（`antigravity` / `gemini-4-neon-xhigh`，Round 2）；主控线程核验后落盘。Target Class: `Design or Contract`，覆盖 [tasks.md](../tasks.md) 与 ~105 处仓内路径/命令校验。
- **Evidence**: `check-topic-docs.sh`、`check-docs.py`、`check-review-records.py`、`make check-whitespace`、`git diff --check` 全部退出码 `0`；核实 Go/Swift 既有测试方法名与过滤正则定位 3 项盲区。
- **裁决说明**：Round 1 全部 6 项已闭合，但存在 2 项 P1 与 1 项 P2 定向验证过滤盲区，依零延期规则裁决为 `FAIL`，按两轮失败升级策略交 `codex / gpt-6.2-astra @ high + priority` 精准补齐后进入 Round 3 复评。
- **Completion gate**: `NOT_VERIFIED`

## Round 3 — 2026-12-01

### 📋 复评报告：antigravity-support / tasks.md（Round 3）

📊 综合评分: 98/100

✅ 结论: PASS

#### Round 2 问题逐项复核（`TASKS-R2-F1`–`TASKS-R2-F3`）

| 编号 | 级别 | 复核结论 | 修复落点与独立核验证据 |
| --- | --- | --- | --- |
| **TASKS-R2-F1** | `P1` | **closed** | [tasks.md:156](../tasks.md#L156)、[tasks.md:162](../tasks.md#L162)、[tasks.md:168](../tasks.md#L168) 补齐 `MenuBarChromeTests`（[MenuBarChromeTests.swift:241-242](../../../../../apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift#L241-L242)）与 `EmbeddedHelperRunnerTests/testQuota`（[EmbeddedHelperRunnerTests.swift:289-327](../../../../../apps/macos/AgentDeckTests/EmbeddedHelperRunnerTests.swift#L289-L327)，避开依赖 `AGENTDECK_NATIVE_FIXTURE_ROOT` 的用例），新增用例约定 `testQuotaAntigravity` 前缀。 |
| **TASKS-R2-F2** | `P1` | **closed** | 切片 1（[tasks.md:99-105](../tasks.md#L99-L105)）覆盖 36 项迁移/serving/备份测试；切片 3（[tasks.md:121-124](../tasks.md#L121-L124)）覆盖 23 项 Desktop scope/batch 测试（含 `TestBuildReadsCompleteIsolatedSnapshot`）；切片 4（[tasks.md:130-133](../tasks.md#L130-L133)）覆盖 15 项 `managed_command` 与 `state_test.go` 回归测试。 |
| **TASKS-R2-F3** | `P2` | **closed** | [tasks.md:47-52](../tasks.md#L47-L52) 在 `UPDATE_AGENTDECK_GOLDEN=1` 更新后不带更新变量复跑 `TestIsolatedEndToEndFlow` 与 `TestGUIJSONContractFixture`。 |

#### 🟢 复核结论

- Round 1 与 Round 2 全部 9 项发现均已闭环，无新增缺陷或回归；全部 5 项只读文档/评审校验退出码 `0`。

#### 📝 总结

- **Reviewed state**: `HEAD=51a1acfabf8375830c8dd9aa52364cc0366acfef`, `docs/topics/antigravity-support/tasks.md` blob `58279bc58da1a7dc4a46c519595124400d35ff4c`, CEv1 content SHA-256 `607da7e569c4165b7a81dd922164549fcda268d91e2c65009f5bbf91912625cf`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立复评（`antigravity` / `gemini-4-neon-xhigh`，Round 3，针对 `TASKS-R2-F1..F3` 升级修复）；主控线程核验并完成 CEv1 门禁后落盘。
- **Evidence**: `bash scripts/check-topic-docs.sh antigravity-support`、`python3 scripts/check-docs.py`、`python3 scripts/check-review-records.py`、`make check-whitespace`、`git diff --check` 全部退出码 `0`；静态与工具链核验确认全部 Go `-run`、Swift `--filter` 与 `-only-testing` 精确命中目标测试。
- **裁决说明**：裁决为 `PASS`，CEv1 门禁 `3/3 VERIFIED`，整套 7/7 设计文档全部通过，可进入 9 个实施切片的编码阶段。
- **Completion gate**: `VERIFIED`

## Round 4 — 2026-12-03

### 官方 usage 修订独立评审

✅ 结论: FAIL

- 证据门禁：FAILED

Codex Sol `high` 冷评审读取当前专题修订。协调侧核对文档 blob `5b749a25bcee433049e604c26b3c34552cf043fb`、原型清单（适用时）及 43 路径修订摘要 `a840dc3a2633d2896de8c95adfa4d185c9465e4dba03ccba7f4d28e59785670f`。本轮引用和发现绑定此内容状态。原评审历史继续保留。

- **AGYU-TASK-R4-F1 · 增量验收遗漏恢复和在途换号。** 明确只有旧版已登记形状的冷启动、同一本机二进制在版本退避后恢复、共用周期入口与本地入口边界，以及 A 到 B 换号后拒绝迟到 A 窗口和归属。

修订后的这部分契约需要重新独立评审。

## Round 5 — 2026-12-03

### 官方 usage 修订定向复评

✅ 结论: PASS

- 证据门禁：VERIFIED

Codex GPT-6.2 Astra `high` 独立复评，重算 43 路径摘要 `fc290ab1a25a0c0aaa77e0db611ddc40889f2d6ea2f99306bdfbb70be4520820`，与派发候选一致。本文档 blob 为 `e6472764f40f1748d03edbb8645dfbe8a65e26f9`。复用已有文档结构和差异检查，实查原型清单。

- **AGYU-TASK-R4-F1 已关闭。** Task 9 增量验收覆盖旧版冷启动、同一二进制暂时不可用后的恢复、周期和本地入口、在途换号冲突。

本轮接受此文档的局部内容，范围契约证据随上游执行分流闭合。

### 证据补记 — 2026-12-03

原复评后只同步 Documents 的六个评审勾选。任务范围、前置与验收内容保留原复评结论，已核验同步前后的内容关联。 当前文档 blob 为 `ad7f5d2b60eaef89d96f263b51a9455d154fe0c0`，证据门禁已由待范围契约证据推进为 `VERIFIED`。
