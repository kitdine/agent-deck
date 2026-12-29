---
status: active
topic: quota-stability
subject: tasks.md
---

# tasks.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**QS-R1-F2 · P2 — 只刷额度没有取得桌面新投影的路径。** `docs/topics/quota-stability/tasks.md:59` 不能只派发 Swift decoder 与契约夹具；任务还需覆盖生产者、只读命令入口及与原 CLI 的对照。见[架构记录](architecture.md)。
处置：OPEN

**QS-R1-F7 · P2 — “每次动作至多一次查询”写窄了现行权限。**
- 位置：`docs/topics/quota-stability/architecture.md:74`、`docs/topics/quota-stability/tasks.md:84`。
- 风险：按钮授权消耗一次、额度命令最多一次；现行还允许必要的版本检查，以及满足条件时独立查询 Credits。周期与旧手动对这些调用的权限不同。
- 依据：`docs/specs/cli-manual.md:1359`、`docs/specs/cli-manual.md:1368`、`docs/specs/cli-manual.md:1383`。
- 建议修复：任务 9 逐入口断言版本、额度、Credits 和本地读取的种类与次数，覆盖到期／未到期、忙碌／跳过和重叠请求的授权来源。
处置：OPEN

**QS-R1-F9 · P2 — Widget 四尺寸的新状态未获渲染覆盖。** `docs/topics/quota-stability/tasks.md:21` 指向的旧检查器固定断言三尺寸；需提供覆盖四种尺寸及 T7 新组合的定向入口。见 [Widget 记录](ux-widget.md)。
处置：OPEN

**QS-R1-F10 · P2 — A8 的双端实际呈现没有可执行步骤。**
- 位置：`docs/topics/quota-stability/tasks.md:89`。
- 风险：XCTest 目标名正确，但两个测试类的独立断言不能证明同一刷新周期的实际图面；所指原生脚本只接受计价夹具，执行 `seed-pricing`，提示检查 Trust Widget。草稿也没有交代真实切号如何和合成重放分别取证。
- 依据：`scripts/macos_widget_acceptance.py:230`、`scripts/macos_widget_acceptance.py:282`、`docs/topics/v0-11-0-contract/tasks.md:74`。
- 建议修复：指定隔离 T7 夹具、实际入口、操作顺序、同周期发布 ID 及双端实测产物；分别说明真实切号和历史坏帧的证据标准，缺失按项标未验或未定位。
处置：OPEN

**QS-R1-F11 · P2 — 草稿把系统辅助功能及 Tab 导航放进了验收。** `docs/topics/quota-stability/tasks.md:74` 的原生验收不应包含系统辅助功能或 Tab 导航；可用合成触发验证按钮权限。见[需求记录](requirements.md)。
处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

- Go 定向命令使用规定包装器。Xcode scheme 中 `AgentDeckAppTests`、`AgentDeckWidgetTests` 与所列类名一致，Shared 套件使用 SwiftPM 过滤。
- I1、I2 各自回放并记录结果；非法设置导致的整区失败与不改其他域，已有定向 Go 日志和源码可供后续复用。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，OpenCode `openai/gpt-6.2-sol`，档位 `xhigh`（线程配置回读），请求 `v0110-t7-design-review-01`；作者为 Codex `gpt-6.2-sol`。按版本契约、两张原单、现行源码、原型和已有诊断日志做只读设计评审。
- Reviewed state：分支 `t3/quota-stability-design`；HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`；`requirements.md` `b05272e4d492c70df1e41a7e4031f158dacec515`；`architecture.md` `a90f445f4fe058642f5ab721c82df949ea487fcb`；`ux/menubar.md` `1eb67d453243d448daf4c30f9f75175f61373dbe`；`ux/widget.md` `d9a7cb03b73ed75c3c501f1f1c9df734389f10fb`；`tasks.md` `41a8093fd94ce5d54ceb49e0ba75d881a4fd59bf`。版本契约 `docs/topics/v0-11-0-contract/tasks.md` blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`。
- 证据：`git hash-object`（五个文件评审前后及版本契约）、`git status`、`git rev-parse HEAD`、`BEADS_ACTOR=opencode agentdeck-bd show`（I1、I2）、`BEADS_ACTOR=opencode agentdeck-bd comments ad-v0-11-0-contract-assemble`、`python3 scripts/check-docs.py` 及 PNG 尺寸核对均退出 `0`。其余为 `rg`、`nl`、`sed`、`cat` 的只读核对。文档检查只证明结构。
- 未覆盖：未重跑 Go／Swift／Xcode 测试，未生成原型、构建 App 或实测 WidgetKit、A8/A9；未读取真实客户端、账号、状态根或 App Group。评审未修改仓库文件，未写 Beads、CEv1 或 Git。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**QS-R2-F5 · P2 — 联合验收缺 Claude 实际调用种类和次数的判据。**
- 位置及依据：`docs/topics/quota-stability/tasks.md:85-88`、`docs/topics/quota-stability/architecture.md:97-104` 只细列 AGY，Claude 仅写保持原策略。版本契约 `docs/topics/v0-11-0-contract/tasks.md:78-82` 要求逐端对照。`internal/quota/refresh_schedule.go:330-348,442-478`、`internal/quota/claude_schedule.go:72-95` 分开本地身份、auth status 回退及 /usage 调度。
- 风险：Swift 发出一次正确的入口请求仍可能在 helper 下游触发多次或错误种类的探测。当前 `apps/macos/AgentDeckTests/DesktopRefreshSchedulerTests.swift:69-101` 的模式替身只能证明请求模式，无法证明客户端实际调用。
- 建议修复：在任务 9 绑定 T4 同候选的计数证据或明确从隔离 helper 下游取数。列出 Claude 本地可比、不可比、缓存新鲜或到期、手动与仅本地、同端在途及重叠的预期，分别计 auth status、/usage 和本地读取。独立只读入口对所有外部命令恒为零。

处置：OPEN

**QS-R2-F6 · P2 — 共享文件存在两组可同时派发的写者。**
- 位置及依据：`docs/topics/quota-stability/tasks.md:52,87,97-102`、`docs/topics/v0-11-0-contract/tasks.md:58`。2 与 12 只依赖 1，均写 `internal/desktop/subscription.go`。9 与 11 同时满足条件后都要改 `apps/macos/AgentDeckTests/DesktopRefreshCoordinatorTests.swift`，11 只规定与 3、5 串行。
- 风险：并行派发会同时修改 Claude 投影和协调器测试，任务 9 还可能先于 11 采集已过时的证据。
- 建议修复：明确同文件唯一写者及顺序，例如 2→12、11→9。保留 7 与 8 各自目标内的资源文件并行，按变更影响重核早期证据。

处置：OPEN

**QS-R2-F7 · P2 — 原生脚本序列没有覆盖要求的恢复与截止。**
- 位置及依据：`docs/topics/quota-stability/tasks.md:114-132`、`docs/topics/quota-stability/requirements.md:39-42`、`docs/topics/v0-11-0-contract/tasks.md:74`。I1 没有身份到期，I2 在 fail 后直接 switch，没有同代恢复。故障组只指定 D3 前的新 entry 和重载后画面，缺撤回写失败而快照成功的独立顺序、截止边界及未重载时的观察。
- 风险：换号成功可掩盖同号解析失败后不能恢复。系统继续显示旧画面时，缺少期限前后新建 entry 的对照，无法判定是授权超期还是 WidgetKit 延迟。
- 建议修复：I1 加身份到期，I2 加同代解析失败→恢复。补仅拒绝写失败、两写均失败、D3 前/到点/后、保持不重载再触发新 entry。分记两端发布编号、收据、时钟、交付和实际截图。分开判定旧代回流阻断及 OS 已交付画面滞留。不可控重绘记实测限制。

处置：OPEN

[QS-R2-F1 至 QS-R2-F4](architecture.md) 影响第 47–57、67–73、82、102 行任务的反例和预期，须同步补齐。处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

13 项任务没有依赖环。11 独立恢复既有合同，12 有生产者和 CLI 对照，13 提供独立签名桥。两个 Localizable.xcstrings 分属不同目标。隔离 HOME 前缀符合 `apps/macos/AgentDeckApp/AgentDeckApp.swift:19-61`。

#### 📝 总结

核对现有 Go 用例、脚本包装与 Swift 测试类。Shared 由 `apps/macos/Package.swift:23-27` 绑定，三目标见 `apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:37-58`。新增用例和第 13 项脚本属计划交付，尚不能证明可运行。第 6 项可测共享存储的拒读，实际 entry 应由第 8 项 Widget 目标取证。结构检查经 `scripts/check-docs.py:54-62,201-215` 包含未跟踪专题的文档集。

评审者与方法：同一 Codex harness 全新冷会话，GPT-6.3 Astra / high，作者为另一模型 GPT-6.2 Sol。只读对照首轮记录、版本契约、现行代码和修订稿，逐项推演反例并目视核验标本。产品决定采用主控转述，未操作 Beads。

Reviewed state：分支 `t3/quota-stability-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/quota-stability/tasks.md` Git blob `902ecf66a6e2878c9e4ea4bb694c51aac1a1cc8e`，版本契约 `docs/topics/v0-11-0-contract/tasks.md` blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`。

标本身份：`docs/topics/quota-stability/ux/prototype/manifest.json` blob `80c918fa96e3944d5dfbeb2d96de818e24dd2298`，13 张 PNG 已逐一匹配两份 UX 文档列出的 Git blob 和清单 SHA-256。原型源码按 `prototype/src/` 下 main.jsx、Popover.jsx、Readability.jsx、QuotaStabilitySpecimens.jsx、quotaStability.js、quotaStability.css 和 `prototype/tools/quota-stability-specimens.mjs` 排列，blob 依次为 `f046ee3d08cf460b452307ae2a037e9affc0b4e9`、`234f229e8cd40e3d77d7de113270ea1b96fce26a`、`f1020391bb2760cd20cbd935d6b54580cfa6cc1b`、`9c7412244631fb7fa57aa3727a5ae463a7e73200`、`0fa04ee435a397feb2774caeed9ea0921c3ef804`、`98bd83d4ccaf86583ebba81b6797842d6abec4b4`、`4e2c0ffaa1b549b85b75362d386c183cf7deaf76`。

证据：`git hash-object`、`git status --short -uall`、`git diff`、`git diff --check`、`python3 scripts/check-docs.py`、`node --test prototype/src/*.test.js`（322/322）、`node prototype/tools/quota-stability-specimens.mjs --check`（13/13）均退出 0。检查复用已有单页产物（blob `8251889bfc4226bdfd04eb4ace0dacce26170a5e`），未重建。仅英文浅色不可用图复渲有 29 个像素最大通道差 1。

未覆盖：未运行 Go、Swift、Xcode、App、真实账号、真实状态目录及 App Group、系统 WidgetKit 或版本装配。未写仓库或查询完成门禁。

#### 上轮发现处置

- QS-R1-F2 CLOSED。第 62–68、102–103 行已覆盖生产者、传输、解码、错误、独立与完整读取及 CLI 对照。
- QS-R1-F7 CLOSED。第 87 行逐类计数 AGY 版本、usage、旧版与 Credits，包括空登记和忙碌。另见 QS-R2-F5 的 Claude 覆盖。
- QS-R1-F9 CLOSED。第 21、82–83 行已改为 T7 四尺寸检查和 Widget 定向目标。XL 实图的不同问题见 [QS-R2-F8](ux-widget.md)。
- QS-R1-F10 CLOSED。第 107–132 行给出专用桥、隔离账号、实际编辑器、同周期记录和双端截图，区分真实切号未验与历史根因未定位。新增故障矩阵缺口见 QS-R2-F7。
- QS-R1-F11 CLOSED。第 77、132 行明确不验系统辅助功能和 Tab 导航。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**QS-R3-F3 · P2 — 任务 5 与任务 6 缺少依赖和接线归属，`EmbeddedHelperRunner` 的 30 秒同值检查与真实 `WidgetSnapshotPublisher` 续证/撤回接口无人接通。**
- 位置：`docs/topics/quota-stability/tasks.md:44,67-69,74-76`。
- 真实触发场景：按当前源码 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2850,2901,3501-3515`，`DesktopRefreshCoordinator` 直接持有具体类 `WidgetSnapshotPublisher`，且 `publishStandaloneQuota` 在 30 秒周期检查返回与当前基线相同的健康投影（`updated == baseline`）且上次发布未失败时直接 `return`，不会调用 `snapshotPublisher`。在 `docs/topics/quota-stability/tasks.md` 中，任务 5（`quota-publication-order`，第 67–69 行）拥有 `EmbeddedHelperRunner.swift`，仅依赖任务 4 与 T4（不依赖任务 6），仅用模拟发布器测试且未列 30 秒同值续证 `verified_at`；任务 6（`quota-widget-storage`，第 74–76 行）拥有 `WidgetSnapshotPublisher.swift` 并实现健康证明、撤回收据与授权锁，但不拥有 `EmbeddedHelperRunner.swift`；任务 11 仅限 Antigravity 密钥更换，任务 9 仅写测试与计数夹具。按此拆分实施后，没有任何任务负责把 `EmbeddedHelperRunner.swift` 的 30 秒同值路径与撤回动作接到真实 `WidgetSnapshotPublisher`。
- 风险：在真实 15／30 分钟健康周期中 `verified_at` 不会被每 30 秒续写，超过 5 分钟即误入降级并在第 10 分钟撤下健康额度，使 F4 修复在端到端路径失效；同时任务 5 与任务 6 并行也会在 `WidgetSnapshotPublisher` 具体接口上产生集成缺口。
- 依据：`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2850,2901,3501-3515,3580-3614`、`docs/topics/quota-stability/architecture.md:62,97`、`docs/topics/quota-stability/tasks.md:44,67-69,74-76`。
- 建议修复：让任务 5 显式依赖任务 6（顺序为 `4 → 6 → 5 → 11 → 9`，不引入依赖环），在 `docs/topics/quota-stability/tasks.md:67-69` 明确任务 5 负责将 `EmbeddedHelperRunner.swift`（包括 `publishStandaloneQuota` 同值 30 秒核验分支与撤回路径）接入任务 6 的 `WidgetSnapshotPublisher` 接口，并补测同值复核更新 `verified_at` 且不触发 `reloadTimelines`。
- 处置：OPEN

`QS-R3-F1`（见 `architecture.md` 评审）同步涉及 `docs/topics/quota-stability/tasks.md:69`（任务 5 需补齐「写否决失败→重启→文件不可读/回到 A」与「首次缺文件加无 `.claude.json` 健康读」的回归断言）。处置：OPEN

`QS-R3-F2`（见 `architecture.md` 评审）同步涉及 `docs/topics/quota-stability/tasks.md:76,86`（任务 6 与任务 8 需补齐 30 秒续证独占写与 `timeline`/`snapshot` 共享锁重叠时的不误撤验证）。处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

- 13 项任务依赖无环，共享文件单写者交接顺序（`subscription.go`: 1 → 2 → 12；`subscription_antigravity.go`: 3 → 11；`EmbeddedHelperRunner.swift` 与 `DesktopRefreshCoordinatorTests.swift`: T4 → 5 → 11 → 9；`MenuBarPanelViews.swift` 与 App 本地化: T5 → 7，与 Widget 目标 8 并行）已消除并发写入冲突。
- 核对 T4 已通过设计（`docs/topics/helper-resident-service/architecture.md:42-60`、`tasks.md:72`）与 T5 已通过设计（`docs/topics/menubar-popover-simplification/architecture.md:10-47`、`tasks.md:45-64`），T7 声明依赖的按端查询标记、不可变动作 ID、剩余 50 秒预算、同候选计数与 420 pt 布局、按钮动作接口均真实存在且顺序正确。
- 所有引用的现有源码路径、现有 Go 测试函数名、SwiftPM 测试类、`AgentDeck.xcscheme` 中的 XCTest 目标与类名、`scripts/macos-build-lock.sh` 及 `scripts/build-macos-app.sh` 的 FD 8/9 锁继承用法均已对照仓库核实无误。
- A8 隔离实测步骤已补齐 I1 身份到期、I2 同代解析失败后恢复、`key-reset`、`claude-file-veto`、`healthy-cadence`、`handoff-race` 及四类 `--fault` 矩阵，明确区分不重载观察与新 entry 触发。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，不同 harness 的冷会话（Antigravity harness，`Gemini Neon (High)`；作者为 Codex harness `gpt-6.2-sol`）。只读对照前两轮正式评审记录、v0.11.0 版本契约、T4/T5 已通过设计、仓库源码、脚本与 Xcode scheme 核对任务边界、依赖与命令可执行性。
- Reviewed state：分支 `t3/quota-stability-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/quota-stability/tasks.md` Git blob `63d119649edea29dc738965b3e1d9ce13f9d5119`。
- 证据命令与退出码：`git rev-parse HEAD`、`git branch --show-current`、`git hash-object`、`git status --short -uall`、`git diff --check`（退出码 `0`）、`python3 scripts/check-docs.py`（退出码 `0`）、`node --test prototype/src/*.test.js`（322/322，退出码 `0`）、`node prototype/tools/quota-stability-specimens.mjs --check`（13/13，退出码 `0`），以及仓库路径、测试符号与 `AgentDeck.xcscheme` 只读核验（退出码 `0`）。
- 未覆盖范围：未执行 Go、Swift、Xcode 测试或构建；计划新增的 Go/Swift 用例与 `scripts/run-quota-stability-acceptance.sh` 尚无实现，无法实跑；未触达真实账号、状态目录或 App Group；未修改仓库文件，未写 Beads、CEv1 或 Git。关于 `tasks.md:122,130-137` 中 `handoff-race` 解锁后返回尾段及故障注入「阻断 A8」写法是否会导致验收不可通过的问题，已单列交主控提请用户裁定。

#### 上轮发现处置

- `QS-R2-F5` CLOSED。`docs/topics/quota-stability/tasks.md:89-90` 已在任务 9 明确复用 T4 同候选下游计数或运行隔离替身用例 `TestDesktopQuotaActualCallCounts`，按 `docs/topics/quota-stability/architecture.md:114-127` 逐项核对 Claude 四列调用计数，以动作 ID 关联双端发布，并明示仅 Swift 模式替身不算客户端调用验收。
- `QS-R2-F6` CLOSED。`docs/topics/quota-stability/tasks.md:38-46,54-56,67,89,101,106` 已消除两组并发共享文件写者，明确 `subscription.go`（1 → 2 → 12）、`subscription_antigravity.go`（3 → 11）、`EmbeddedHelperRunner.swift` 与 `DesktopRefreshCoordinatorTests.swift`（T4 → 5 → 11 → 9），且核对 T4/T5 前置依赖准确。任务 5 与任务 6 之间的 `WidgetSnapshotPublisher` 接线缺口另记 `QS-R3-F3`。
- `QS-R2-F7` CLOSED。`docs/topics/quota-stability/tasks.md:120-137` 已补齐 I1 `identity-expiry`、I2 `fail → same-generation-recovered`、`healthy-cadence`（5/15/30 分钟跨 t=10）、`handoff-race` 两处暂停点，以及含 `deny-write`、`approval-write`、`all-writes`、不重载留屏与 D3 前/到点/后三步的故障矩阵。
- `QS-R2-F1` 至 `QS-R2-F4` 对 `tasks.md` 的同步映射 CLOSED。任务 2、3、5、6、8、12 与 A8 步骤（`docs/topics/quota-stability/tasks.md:56,60,69,76,86,106,120-123`）已同步覆盖跨进程锁暂停点、Claude 私有拒读回放、来源准入矩阵与健康/降级时钟。新暴露的状态机、锁忙与 5/6 接线问题分别归入 `QS-R3-F1`、`QS-R3-F2`、`QS-R3-F3`。

## Round 4 — 2026-12-19

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- `QS-R4-F1` · P2，处置：OPEN。详见 `docs/topics/quota-stability/reviews/architecture.md` 同号发现。`docs/topics/quota-stability/tasks.md:63-65,79-81` 验证了中断后同代不得复活，却没有接续验证用户正常退出后，同账号持续成功写入的全新观察可以恢复。任务 5 应补该回放，若需保护写事务隔离旧窗，任务 2 先交对应写侧能力。
- `QS-R4-F2` · P2，处置：OPEN。详见 `docs/topics/quota-stability/reviews/architecture.md` 同号发现。`docs/topics/quota-stability/tasks.md:81,116-117` 分别覆盖已知代残留和冷启未知代，缺少 App 写待完成记录后、helper 固定读事务前已有独立写者推进一代的交错。任务 12 与任务 5 须共同保证实际比较的库代受到持久否决保护。注入异号后否决写失败、重启失读，断言刚被否决的较高代仍不能发布。

#### 🟡 建议改进

无其他独立项。

#### 🟢 优点

- `docs/topics/quota-stability/tasks.md:45-54,63-80,85-112,116-122` 的依赖可按 1 → 2 → 12 → 4 → 6 → 5 推进，3 在 1 后与 2 分工，11 收到 3、4、5、6 后再把测试交 9。7 接 5 和 T5，8 接 6，13 接 5、6，10 收口。T4 的动作、查询标记和 T5 的 420 pt 宿主及按钮分流与 `docs/topics/helper-resident-service/architecture.md:46-70`、`docs/topics/menubar-popover-simplification/architecture.md:9-11,39-47` 一致。
- `docs/topics/quota-stability/tasks.md:128-143,158-161` 对照 `docs/topics/v0-11-0-contract/tasks.md:74` 可分别判定应用与系统。菜单栏立即清旧。可写时十分钟内以目的组回读为准。锁前暂停跨过撤回应零旧窗，解锁后暂停允许已封装结果迟返，紧接着两个新请求均须零旧窗。双写失败在原许可期限前可见 A，到点及以后必须拒读，恢复后重新验回读。更短期限、健康 5／15／30 分钟、单写失败均有对照。
- 同一发布说明交接分别写明双写失败可能让用户暂见旧值、系统旧画面可能超过十分钟，保留对撤回后新封装旧值的失败判据。系统迟返、交付与重绘时刻无法精确观测可单列限制。

#### 📝 总结

- 评审者与方法：Codex 同一 harness 全新冷会话，独立复评模型 `gpt-6.3-astra`，档位 `xhigh`，与修复者 `gpt-6.2-sol` 不同。按依赖和共享文件交接检查实施顺序，将验收步骤对应到状态转移、真实源码、包及工程目标。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/quota-stability/tasks.md` blob `f5ac0934928310f865ce1c0a4a878069a6b2c845`。
- 证据：`git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。专题尚未跟踪，后者单独不覆盖新增文件，前者包含未跟踪文件的空白检查。对两段命令分别执行 `bash -n` 均退出 0。
- 命令核对：`apps/macos/Package.swift:14-27` 和 `apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:32-61` 可定位所列测试目标与现有类。隔离目录前缀匹配 `apps/macos/AgentDeckApp/AgentDeckApp.swift:42-61`，构建锁接口见 `scripts/macos-build-lock.sh:6-19,35`。Go 选择器中现有 9 个用例可定位。另 10 个 Go 测试、任务 11 的新 Swift 方法及任务 13 的原生脚本属于计划交付物，见 `docs/topics/quota-stability/tasks.md:43,112,121-126`。当前不能据命令形式声称这些用例已执行。
- 未覆盖范围：未运行 Go、Swift 或 Xcode 套件，未注册宿主、触达真实账号或 App Group，未进行原生 A8、系统辅助功能或 Tab 导航验收。未查询或写入完成证据。

#### 上轮发现处置

- `QS-R3-F1` CLOSED（原任务映射）。`docs/topics/quota-stability/tasks.md:81` 已要求首次或升级无记录且缺文件、写否决失败后重启失读或回到 A、未绑定残留、损坏和本轮不可判定等回放。新增两条跨请求反例见本轮严重问题。
- `QS-R3-F2` CLOSED。`docs/topics/quota-stability/tasks.md:85-86,95-97,134-135` 分别覆盖收据打开前、打开后未读完的续证替换与两个入口末端授权。健康时须有窗且无额外重载，旧续证与撤回交错不得覆盖拒绝。
- `QS-R3-F3` CLOSED。`docs/topics/quota-stability/tasks.md:51,79-80,85-86` 明定 6 交真实发布器接口、5 独占完整和独立刷新接线，覆盖 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:3498-3514` 的同值提前返回、旧候选拒收与写失败重试。`apps/macos/AgentDeckShared/WidgetSnapshotPublisher.swift:35-58` 已有可注入重载、时钟和存储的构造接口。任务 5 要求以真实发布器断言更新 `verified_at`、不换快照、不重载，15／30 分钟周期跨第十分钟仍有窗。

## Round 5 — 2026-12-19

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

**QS-R5-F1 · P2 — 退出恢复回放只覆盖能重新取得可比身份的用户**

- 位置见 `docs/topics/quota-stability/tasks.md:63–66,82–83` 与 `architecture.md:101–108`。同号架构发现的触发条件是读取及 StatusLine 已准入，终端 Claude 正常使用，桌面 helper 找不到该安装，本地文件又超出 reader 上限。用户退出时已派发的比较没有回复。重启后新的 StatusLine 帧仍可落在原代，但缺少同号升代所需的身份证明。
- 依据。`internal/quota/claude_exec.go:14–23,43–57`、`claude_local_config.go:89–106,145–151` 与 `identity_reconfirmation.go:180–215` 允许上述组合。`internal/quota/statusline_test.go:231–263` 已有初始开放、关闭、严格晚于开门的对照。任务 2 以同一 current 身份对照证据，任务 5 的失读回放提供可成功的 `auth status` 和额度读取。两组都能通过而只靠捕获的健康用户仍会长时间缺数。
- 建议修复。在 `TestClaudeQuotaStabilityReplay` 和任务 5 的协调器回放中增加两组。第一组从初始开放、无可比基线及可见匿名帧开始，派发后退出，重启后持续无可比证明，接受隔离后新采集的合格帧并仅显示未确认。第二组能重证同号，但无缓存且文本持续失败，验证新代捕获确有重新准入的途径。两组都让旧帧在隔离后迟到，断言旧数不回流、新数可见、不借旧登录或套餐、不新增主动查询。保留已证异号的拒绝对照。
- 处置为 OPEN。

**QS-R5-F2 · P2 — 恢复写请求丢掉否决代，现有分层断言仍可能全部通过**

- 位置见 `docs/topics/quota-stability/tasks.md:63–66,80–84,104–105,119–120`。任务 2 验写侧能力，任务 5 用替身读取验证协调器，任务 12 要接通写周期，所列交错断言都针对只读比较。任务 9 查主动命令计数。没有一项明确要求从实际写命令传入否决绑定并核验同号隔离结果。
- 真实场景与风险。用户派发后退出，重启已有 `vetoed(G)`，文件一直缺失，按原节拍获得同号身份和新文本。若命令解析后漏传否决代，普通同号刷新会成功写入 G。直接调用隔离能力的测试可以成功，协调器从替身收到 G+1 也会正常恢复，只读事务检查和调用次数仍可正确。实际用户两端一直拿不到 G+1。
- 依据。`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2122–2138,2161–2165` 的写命令与投影读取分开，`apps/macos/AgentDeckTests/DesktopRefreshCoordinatorTests.swift:2030–2050,2083–2094` 可独立提供回复。`cmd/agentdeck/quota.go:479–509,594` 经 `internal/desktop/desktop.go:368–384` 构造调度器，`internal/quota/refresh_schedule.go:354–388` 才进入守卫。`internal/quota/identity_transition.go:23–25,118–136` 中一般同号提交不升代。任务 2、12 列出的文件也没有明确分配服务层和调度器的传参改动。
- 建议修复。由任务 12 负责写命令至守卫的传递及必要接点，任务 5 验证实际发出的写请求包含匹配的根、epoch 和 G。复用 `cmd/agentdeck/quota_refresh_cycle_test.go:110–130` 的服务注入方式，把用例纳入任务 12 选择器。以同一初态分别传匹配绑定、无绑定、旧代或错 epoch。经真实命令解析、调度、守卫、临时库提交及回读，断言仅匹配项同号升一次，旧窗拒绝、后继新窗获准，失败时不解除，调用次数与退避不变。删掉传参时匹配分支应失败。只替换客户端，不要求真实账号。
- 处置为 OPEN。

#### 🟡 建议改进

无其他独立项。

#### 🟢 优点

- `tasks.md:66,80–84,119–120` 把入口拆成可控制的暂停点。派发前取消、派发后销毁回复分别验证原代可用与先拒再恢复。事务固定前推进代会暴露遗漏预检，固定后推进代能抓住换事务读取。先改绑再比较、否决写失败、崩溃和重启失读能抓住把 G 错当作 G+1 的保护下界。任务 12 验真实读事务与 reader 次数，任务 5 验持久记录和双端结果，职责可分别执行。
- `tasks.md:51,80–81,88–89,98–100,131–146,161–164` 保留续证、撤回、两种暂停位置和实际回读的独立预期。版本契约 A8 的应用侧时限、故障时降级到点拒绝及系统交付限制均有对应项。没有将 WidgetKit 迟返或旧画面重绘列为应用故障。

#### 📝 总结

- 评审者与方法。Codex 独立冷会话，模型 `gpt-6.3-astra`，档位 `xhigh`。核对任务依赖、源码接点与新增断言，逐项推演遗漏绑定、错用事务、保留旧窗和持续无身份几种回归。尚未实施的用例只评估可执行性。
- Reviewed state 为 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交 `docs/topics/quota-stability/tasks.md` blob `897319a4e4adefb4472511ac4901451bb7704688`。配套架构 blob `6d58786223d4b54dfe5fe94462593663cf73ad1b`。版本契约 `docs/topics/v0-11-0-contract/tasks.md:74` blob `783fd0e48a7a84f0231b0d4aa15d1bdec1c5b305`。已通过的需求、菜单栏、Widget blob 依次为 `df4bd7aa32d124d4ebce6eaf7bcf31ea5a5216bd`、`63eb58a9ea6c0a8d9a9179a8ed7e81e79dced763`、`e64bdb773b356c5a31d090fe45e80994063b0137`，均未变，未重评。
- 建议沿用 2 → 12 → 4 → 6 → 5 的交接。将回放按“本请求能否安全结清、旧观察是否已隔离、新观察能否独立准入”三个问题编排。以相同初态和预期对齐写命令、读事务与协调器，避免每个退出原因各造一套恢复规则。
- 证据。`git hash-object`、所核源码 `git diff --quiet HEAD -- …`、`python3 scripts/check-docs.py`、`git diff --check` 退出 0。专题目录未跟踪，普通 diff 不覆盖新增文档。结构检查通过，不认证语义或门禁。`python3 -B -` 临时 SQLite 实验退出 0。WAL 写入在首次读之前可见，固定后仅下一事务可见。复用当前开门 SQL，只有隔离而未确认新代时更新零行，确认代匹配后更新一行。临时目录已清理。
- 未运行产品测试或原生验收，未接触真实账号、安装或 App Group，未操作 Beads 或 CEv1。

#### 上轮发现处置

- `QS-R4-F1` CLOSED（原回放）。第 66、82–83 行已要求可证未派发和已派发失联两种退出、重启先拒、具备同号证明后隔离、旧缓存与同代新写拒绝、后继代新窗恢复和隔离失败。无可比身份的独立供数、写命令传参验证分别见 `QS-R5-F1`、`QS-R5-F2`。
- `QS-R4-F2` CLOSED。第 84、119–120 行要求真实事务固定前后分别升代，记录 reader 次数与比较代，重绑前零文件读取、无可发布窗，写否决失败重启仍拒绝实际比较代。
- `QS-R3-F1` 仍 CLOSED。第 82–84 行保留首次、升级、未绑定、损坏及同代见异号后重启的回放。
- `QS-R3-F2` 仍 CLOSED。第 89、100、138 行覆盖纯续证与两种末端授权交错。
- `QS-R3-F3` 仍 CLOSED。第 51、80–81 行明确真实发布器、完整与独立同值续证、旧候选及写入失败重试。

## Round 6 — 2026-12-20

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

**QS-R6-F1 · P2 — 任务 2、5、12 没有验证隔离完成后才重新启用 StatusLine 的恢复**

- 位置见 `docs/topics/quota-stability/tasks.md:63–66,82–84,119–121` 和 `architecture.md:94–98`。任务 2 对照持续获准和原门禁关闭，任务 5 验证两类持续供数，任务 12 验证无身份本地周期。都可以在整个恢复过程中固定捕获同意。
- 真实场景。官方 Claude 读取与选端始终有效。用户单独关闭 StatusLine，退出打断已派发的比较。在同意仍关时隔离原先开放的 G，随后用户重新启用 StatusLine。桌面仍找不到可执行文件，配置超限，只有终端持续供数。若隔离时把暂未授权记成需要重新证明身份的封闭门禁，所有已有正反用例都可能通过，用户却再也没有匿名读数。
- 依据。独立开关见 `cmd/agentdeck/quota_statusline_control.go:288–323,388–432`。启用写路由和设置，不确认 Claude 代。捕获先查设置再进入门禁，见 `cmd/agentdeck/quota_capture.go:118–145`。封闭门禁在识别帧以前即拒绝，正常开门要求已确认本代，见 `internal/quota/identity_reconfirmation.go:60–74,163–202`。缺身份且仅做本地周期时还会在 `refresh_schedule.go:330–346` 早退。
- 建议修复。任务 2 区分原有真实阻断和同意暂关。任务 12 从同一开放态分别在隔离前、隔离后开启同意，后者先完成并结清隔离，再经正常设置入口启用，运行无恢复绑定的既有本地周期，回读开门戳和代。关闭期间、旧戳、同刻及跨 boot 的帧均拒绝，新戳后的合法帧可见，零新增主动命令。设置操作不得解除真实切号、签出或密钥阻断。任务 5 核对重启后两端只有新匿名数字，没有旧归属。让实现把暂时未同意一律写成 `blocked/-1` 时，正例必须失败。
- 处置为 OPEN。

**QS-R6-F2 · P2 — 旧文件缓存被重算为边界后的观察时，现有采集戳用例仍可通过**

- 位置见 `docs/topics/quota-stability/tasks.md:59,63–66,80–84,119–121` 与 `architecture.md:71,76,95–98`。任务 1 有一般回拨，任务 2 的边界前后帧取真实单调戳，任务 5 的同代新写仍带 G，任务 12 查旧窗清除和新帧准入。都没有要求在清窗后用原文件的同一 `fetchedAtMs` 重新走后继代写入及只读叠加。
- 真实场景。隔离前 300 毫秒，Claude 更新了同号缓存。墙钟向后校正 1 秒，隔离并写戳后重启，30 秒后读到原文件。按第 71 行换算，实际单调 900000 的旧数据会变成 901000，晚于 900300 的隔离与 900320 的开门时刻，且未超过两秒容差。删除旧行、代次正确、晚到旧帧拒绝与新帧可见可以同时成立，旧文件窗却能以 G+1 再出现。
- 依据。`internal/quota/claude_local_commit.go:16–45,95–117` 从源墙钟生成窗口，写入使用接收代。`internal/quota/store.go:120–127,152–171` 在没有同键旧行时不比较前一版。`internal/quota/claude_local_projection.go:51–57,73–93` 可以将缺失键直接合入文件投影。`internal/quota/claude_local_commit_test.go:64–89` 的重复读对照保留了原行，不能覆盖清窗后的再次提交。
- 建议修复。任务 1、2 固定同一缓存和新采集对照，覆盖无回拨、等于边界、容差内反序及超差。在隔离提交、补戳与比较结清之间分别中断，重开连接后先走只读比较，再走 `--local-only` 被动提交，分别核对无旧窗、不能确认新代、不可恢复旧归属。再换成能证明晚于边界的同号新缓存，验证正常恢复。任务 12 验实际写命令和查询的隔离结果，任务 5 验旧观察不能经重发重新获准。只用换算点值与开门戳比较的实现应在容差内反序用例失败。
- 处置为 OPEN。

#### 🟡 建议改进

无其他独立项。可在已有选择器中补两组对照。真正可比的异号反例应在已建立订阅基线的组内执行，初始无基线组不能凭空断言账号不符。

#### 🟢 优点

- 任务 12 的穿透断言可以执行。`cmd/agentdeck/quota_refresh_cycle_test.go:110–166` 通过临时 HOME、临时库、客户端注入和 `runJSON` 进入实际命令，能直接查询库代和守卫镜像。`cmd/agentdeck/quota.go:479–509,568–594` 解析触发模式、获取刷新锁并加载设置，`internal/desktop/desktop.go:368–384` 实例化调度器，`internal/quota/refresh_schedule.go:129–145,354–388` 进入真实守卫。新用例要求保留这些层及事务。当前命令尚未实现恢复参数，本轮只确认测试入口和预期可行。
- 同号、同密钥的普通刷新不会升代，见 `internal/quota/identity_transition.go:15–29,118–136`。所以匹配绑定应只升一次，无绑定、旧代、错根及错 epoch 不能靠普通同号刷新伪造阳性。事务失败不得解除，提交后重放不得再升。漏传任一层会直接使匹配组的库代断言失败。任务 5 另查实际发出的请求，能辨别发送方漏参。
- 任务 5、6、8 对续证、撤回、最终封装与返回有分别可观测的断言。任务 9 从真实受控客户端出口计数，任务 10、13 保留目的组故障与系统交付区分。没有把原生验收或真实切号列作本轮已完成。

#### 📝 总结

- Reviewer / Method / Scope。Codex 独立冷会话，`gpt-6.3-astra`，`xhigh`。以身份、时钟、设置和代际交错核对任务所有者、测试入口、替身范围、数据库与双端断言，逐项推演遗漏传参、错用读事务和旧数据重新准入。
- Reviewed state 为 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交 `docs/topics/quota-stability/tasks.md` blob `be563bd0f7165168f2692e2a499aabb0590814d4`，架构 blob `c285c0e7c0a19b86b0c179f54ce3f8ef0b6b9807`。已通过的需求、菜单栏、Widget blob 依次为 `df4bd7aa32d124d4ebce6eaf7bcf31ea5a5216bd`、`63eb58a9ea6c0a8d9a9179a8ed7e81e79dced763`、`e64bdb773b356c5a31d090fe45e80994063b0137`，均未变，未重评。
- 核对 `docs/topics/v0-11-0-contract/tasks.md:74,78–82` blob `783fd0e48a7a84f0231b0d4aa15d1bdec1c5b305`、T4 `c55b80c3` 的 `architecture.md:46–70`、`tasks.md:102` 与 T5 `8297de88` 的 `architecture.md:31–47`、`tasks.md:76–82`。T4 持有按端查询标记及动作预算，T5 持有按钮与 420 pt 布局，T7 持有账号和发布判断。按单一写者串行交接共享命令及协调器后，未见接口或 A8 判据冲突。
- Evidence。`git hash-object`、额度与桌面主链 `git diff --quiet HEAD -- …`、`python3 scripts/check-docs.py`、`git diff --check` 退出 0。两份文档未跟踪，普通 diff 不覆盖其新增内容。两次 `python3 -B -` 临时实验均退出 0，目录已清理。SQLite WAL 旧事务固定 G，新事务读 G+1，重复按 G 更新零行。按草案模拟暂未授权进入封闭分支，事后同意时现行开门 SQL 三次均更新零行，确认代匹配对照更新一行。合成缓存按公式推算，回拨 0、300、1000、2100 毫秒中只有 1000 毫秒使旧缓存越界且未触发超差。实验验证条件及计算，未运行产品测试、原生验收或真实客户端，未访问真实账号、安装或 App Group，未操作 Beads 或 CEv1。

#### 上轮发现处置

- QS-R5-F1 CLOSED（原持续同意场景）。第 66、83 行要求初始开放且无可比证明、同号可重证但文本持续失败两条路径均能恢复新匿名窗，旧帧与旧归属不得恢复。同意在隔离之后才恢复的反例另见 QS-R6-F1。
- QS-R5-F2 CLOSED。第 83、119–121 行覆盖实际写请求、真实命令解析到守卫、库内结果及负对照，测试选择器包含 `TestDesktopQuotaRefreshClaudeIsolationBinding`。
- QS-R3-F1 仍 CLOSED。第 82–84 行区分首次、升级、损坏与残留。判异后崩溃不能由同代后续结果结清。
- QS-R3-F2 仍 CLOSED。第 89、100 行覆盖原子替换前后读与两类 provider 的末端共享授权，要求健康期有窗且纯续证不 reload。
- QS-R3-F3 仍 CLOSED。第 51、80–81 行明确 6 先交发布接口，5 接真实发布器并验证完整与独立同值续证、失序拒收及失败重试。
- QS-R4-F1 仍 CLOSED。第 66、83、121 行区分未派发、已派发失联和同号隔离恢复，恢复需要独立新观察。文件时间反序的单独缺口见 QS-R6-F2。
- QS-R4-F2 仍 CLOSED。第 84、120 行让独立写者在首次读前后分别升代，检查未比较时文件零读取、持久改绑、实际比较代和判异后重启拒读。

## Round 7 — 2026-12-20

### 📋 文档评审

📊 综合评分：8.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0–P2。

#### 🟡 建议改进

**QS-R7-F1 · P3：没有断言固定“隔离已提交、基线尚未登记”时只读路径的结果**

- 位置：`docs/topics/quota-stability/tasks.md:68,87,125`，对应 `architecture.md:113,115`。
  - 任务 2 的中断点写作“清窗后在基线登记、补戳和重新确认之间”，断言对象只有被动写入和文本后重读。这两条都经过写者，而写者在首次读取时本来就只登记、不发布。
  - 任务 12 要求“对照只读叠加、真实 `--local-only` 写入、用量后重读及守卫回读”，没有规定只读叠加要在首次登记之前执行。
  - 任务 5 只写到“重启、确认和重发后”。
- 可达序列：隔离提交（基线为 0），首次重读文件前中断，然后重启。下一次写周期之前，30 秒只读 `desktop quota-snapshot` 或公开 `agentdeck quota` 先读到原缓存 V1。
- 预期结果：零旧窗，Widget 显示撤回或等待。
- 漏测风险：如果实现把 0 当作普通值比较（`V1 != 0`），V1 会以 `direct` 窗出现在 G+1。上面三个任务现有的断言可能全部通过，因为只读叠加可以安排在已登记之后才执行。
- 建议修复：在任务 2 或任务 12 的同一选择器中加一组对照。隔离提交后、首次登记前中断并重开库，先执行只读叠加和公开 CLI 读取，断言零 Claude 文件窗、不写基线、库代和基线保持 0；再执行一次被动周期，断言只登记不发布；之后用同一标识再读仍然拒绝，换成不同版本才能恢复。另加一条负对照：把 0 当作普通基线比较的实现必须让该断言失败。任务 5 在 Swift 侧补同一时点的 helper 快照，断言两端都没有旧窗。

**非阻断说明（不编号）**

- 补戳分支位于 `internal/quota/refresh_schedule.go:316-329`，要放在身份与用量早退之前。按任务 12 第 122 行，这个文件归任务 12，而任务 2 的文件清单不含它。因此任务 2 第 68 行“再启用后仅下一次合格本地周期写新戳”宜在存储或事务层断言，周期级断言由任务 12 第 125 行负责。第 125 行已经覆盖周期级行为，不构成缺陷，建议在任务 2 里注明测试层级，避免两个 Worker 同时改这个文件。
- `cmd/agentdeck/quota.go` 和 `internal/quota/refresh_schedule.go` 也在 T4 任务 6 的范围内。T4 任务 6 依赖“T7 公共规则”。共享文件顺序表只列出了 Swift 协调器和 desktop 投影文件，建议补一行，写明这两个 Go 文件在 T4 与 T7 之间按版本装配顺序串行交接。上轮已经核对过，本轮新增的 `quota_statusline_control.go` 与 `settings.go` 不在 T4 写入范围内。

#### 🟢 优点

- QS-R6-F1 的测试有正有反，可以区分实现。任务 2 第 68 行经 `settings.go` 接点验证三件事：关闭期间拒绝写入，切换与清戳同事务，再启用后只由下一次合格本地周期写戳。任务 12 第 125 行从同一开放态分别在隔离前、隔离后开启同意，经真实 `quota-statusline` 入口和无恢复绑定的本地周期回读新戳，主动命令为零。“暂关一律写成 `blocked/-1`”的实现会让断言失败。任务 5 第 87 行验证双端只出现新戳之后的匿名帧。
- QS-R6-F2 的测试把评审给出的具体数值（900000、900300、900320，回拨 1 秒）固定为回放。任务 1 第 60 行覆盖同刻、回拨、前跳、超差和重启后 mono 归零；任务 2 第 68 行覆盖中断后重开库；任务 12 第 125 行在只读叠加、`--local-only`、用量后重读和守卫回读四条路径上验证，要求“只按墙钟折算”的实现失败，并有换版本的阳性对照。

#### 📝 总结

- 评审方法：Claude Code harness，模型 Opus 5.5（`claude-opus-5-5`），全新冷会话，独立 Worker，未派生子代理。逐条核对每条架构规则在任务中的所有者、测试入口、选择器和断言，并核对共享文件交接与 T4/T5 范围。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。未提交的 `docs/topics/quota-stability/tasks.md` blob 为 `420741c23626e7413010b78ca6fcacb0105f50c1`，架构 blob 为 `033fbd6a93eedfcdce821eca1d4a28287e015d4b`，都与派单一致。已通过的需求、菜单栏、Widget 和 manifest blob 分别为 `df4bd7aa32d124d4ebce6eaf7bcf31ea5a5216bd`、`63eb58a9ea6c0a8d9a9179a8ed7e81e79dced763`、`e64bdb773b356c5a31d090fe45e80994063b0137`、`da147b411021a9a826b28fe71d4ae9e0a0e94b84`，均未变化，未重评。契约 blob 为 `783fd0e48a7a84f0231b0d4aa15d1bdec1c5b305`；T4 停在 `c55b80c3`，T5 停在 `8297de88`，两者都干净。
- 命令与退出码：`git hash-object`、`git diff --quiet HEAD -- internal/quota internal/desktop cmd/agentdeck apps/macos`、`git diff --check`、`python3 scripts/check-docs.py`，全部退出 0。没有运行产品测试或原生验收，没有接触真实账号、安装或 App Group，没有操作 Beads 或 CEv1。

#### 上轮发现处置

- **QS-R6-F1：CLOSED。** 任务 2 第 68 行、任务 12 第 122 和 125 行、任务 5 第 87 行按上轮建议补齐了三组场景：隔离前开启同意、隔离后开启同意、真实阻断保持。正反断言和负对照齐全。任务 12 第 122 行把 `quota_statusline_control.go` 的原子保存划给任务 12。
- **QS-R6-F2：CLOSED。** 任务 1 第 60 行登记基线字段并覆盖时钟情形。任务 2 第 68 行用评审数值回放，覆盖中断后重开库、拒绝被动写入与文本后重读，以及换版阳性对照。任务 12 第 125 行覆盖四条路径和墙钟折算负对照。任务 5 第 87 行覆盖双端。待登记时点的只读路径缺口另记为本轮 QS-R7-F1（P3）。

#### 历史反例回放

- **QS-R3-F1 仍 CLOSED。** 任务 5 第 84 行保留首次升级缺记录、缺 `.claude.json`、未绑定冷启动和损坏记录的回放。
- **QS-R3-F2 仍 CLOSED。** 任务 6 第 92 行与任务 8 第 103 行覆盖续证替换前后的读取、共享锁可取得、reload 次数为零，以及撤回交错。
- **QS-R3-F3 仍 CLOSED。** 共享文件表第 51 行与任务 5 第 82–83 行规定由真实发布器处理完整刷新和独立同值续证、失序拒收和失败重试。
- **QS-R4-F1 仍 CLOSED。** 任务 5 第 85 行区分未派发与已派发失联，并核对实际写请求携带的绑定。
- **QS-R4-F2 仍 CLOSED。** 任务 5 第 86 行与任务 12 第 123 行让写者在事务固定前后各推进一次 G+1，并断言「未比较」、零文件读取和改绑后崩溃仍拒读。
- **QS-R5-F1 仍 CLOSED。** 任务 2 第 67 行与任务 5 第 85 行用两组持续供数用户验证仅以边界后匿名帧恢复。
- 覆盖面：架构中的每窗证据、D1/D3 时钟、只读传输、比较记录三条规则、收据与授权锁、A8、刷新权限计数，都有对应的任务、选择器和验证级别（L2/L3）。依赖顺序为 1→2→12→4→6→5→11→9，没有环。任务 10 与 13 区分了原生交付与进程内断言，真实切号与历史根因如实标为未验。

## Round 8 — 2026-12-20

### 📋 文档评审

📊 综合评分：8.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0–P2。

#### 🟡 建议改进

**QS-R8-F1 · P3　显式 Claude 采样向普通额度库回写时，待登记基线缺少明确的接入责任和断言**

- 处置为新增，OPEN。位置在 `tasks.md:49–55,65–69,123–127`，对应 `architecture.md:115–119` 的所有入口及用量后重读规则。
- 可达序列如下。
  1. 读取和 Claude 选端已开，官方路线、订阅账号 A 的比较基线及可采样会话有效。隔离推进到 G+1，保留账号比较基线，文件版本基线为 0。文件有账号 A，尚无可用额度缓存。该状态可持续到文件首次供数，无需崩溃或时钟故障。
  2. 在下一次被动写入前，用户显式开始 Claude 采样。首次读无窗口，采样的 `/usage` 使文件出现同号、时间不早于尝试起点的完整 V1。强制重读选中 V1。此时它是隔离后首个完整可比样本。
  3. 按第 115–119 行，V1 不得成为普通额度窗。若只在调度器、`CommitClaudeLocal` 和只读投影接入新判据，保留采样现有回写分支，V1 仍可直接写入 G+1 的普通窗口和 envelope。之后只读入口即使拒绝从文件叠加 V1，也已有同代库行。现有任务 12 的只读、被动周期和刷新命令用例可以全部通过。这里能确认的是普通库准入缺口，未推断存在跨号展示。
- 源码证据为 `cmd/agentdeck/quota_sample.go:20–41`、`internal/desktop/quota_sample.go:16–37`、`internal/quota/sample.go:131–190,419–454,612–729`。采样取得刷新锁并固定代次，走独立的 `probeClaude → recordSampleEndpoint`。后者核对代次和账号后直接调用 `writeQuotaWindow`，另有模型窗裁剪、envelope 和失败清理，未经过常规刷新提交。账号比对只查订阅基线（`internal/quota/identity_reconfirmation.go:78–96`）。现有 `TestSampleClaudeFileEndpoints` 与 `TestSampleClaudeAccountEvidenceRequiresBaseline` 可复用同号回写夹具。仅依靠共享刷新锁不能排除采样先取得锁的顺序。
- 💡 建议修复：由任务 2 或 12 明确承接采样对普通额度库的写入准入，若需改 `internal/quota/sample.go`，与 T4 任务 6 串行交接。用隔离的 `Sampler.Run` 夹具覆盖上述顺序，核实首次样本不作为普通窗发布、不通过普通缓存副作用清除失败，登记后同值仍拒绝，合格换版可正常写入。只移除采样回写判据应使断言失败。保留现行采样端点与估值口径（`docs/specs/cli-design.md:3738–3755`），无需扩展产品范围。

#### 🟢 优点

任务 12 在同一库内固定了只读、首次被动登记、重复版本及换版的顺序，任务 5 独立核对双端。测试可以区分错误放行和始终拒绝两种实现。

#### 📝 总结

- 评审方法采用 Codex harness，`gpt-6.3-astra`、`high`，独立冷上下文 Worker。只读对照历史记录、候选契约与本树 Go 源码，按事务与发布先后推演。该工作树无 CodeGraph 索引，采用定向源码检查。
- Reviewed state 为分支 `t3/quota-stability-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。未提交的 `architecture.md` 为 `1704819576cb0ee59aad6de570966a7e9e5b4fef`，`tasks.md` 为 `42a5939ad3ccf5dde1b8f655014d4b5d6e36cd03`。
- 已通过的 `requirements.md` 为 `df4bd7aa32d124d4ebce6eaf7bcf31ea5a5216bd`，`ux/menubar.md` 为 `63eb58a9ea6c0a8d9a9179a8ed7e81e79dced763`，`ux/widget.md` 为 `e64bdb773b356c5a31d090fe45e80994063b0137`，`ux/prototype/manifest.json` 为 `da147b411021a9a826b28fe71d4ae9e0a0e94b84`。六项 `git hash-object` 均与委派一致，四项依赖沿用原评审。
- 版本契约 `docs/topics/v0-11-0-contract/tasks.md` 为 `783fd0e48a7a84f0231b0d4aa15d1bdec1c5b305`。T4 设计在 `c55b80c3`，T5 在 `8297de88`，两处专题文档均无工作区改动。
- `git diff --quiet HEAD -- internal/quota internal/usagehook internal/store internal/desktop cmd/agentdeck apps/macos` 和 `python3 scripts/check-docs.py` 均退出 0。文档检查禁用 Python 字节码写入，专题尚未跟踪，结构检查不能证明语义或门禁。未运行产品测试、原生验收、实际客户端或采样命令，未接触真实账号、安装或 App Group，未操作 Beads 或 CEv1。

#### 上轮发现处置

- **QS-R7-F1 已关闭（CLOSED）。** 第 124–127 行将测试归到任务 12 的隔离命令选择器。库重开后先读内部快照和公开 CLI，逐次验证无旧窗、G+1 和 0 不变。再被动登记 V1 且不发布，同值拒绝，合格异值恢复。只比较 `V1 != 0` 必须击中只读断言。第 88 行补了同一时点两端无旧文件窗。新增发现涉及独立写入口，不改变本项关闭结论。
- **任务层级说明已落实。** 第 69 行把同意保存、清戳、合法后继事务和拒绝旧帧交任务 2。第 123–126 行由任务 12 独占 T7 调度改动，经真实设置与刷新入口验证无恢复绑定时的补戳及零主动命令。
- **交接顺序说明已落实。** 第 51 行与 T4 `tasks.md:100–102` 一致。T7 公共规则及 T5 触发接口先确认，T4 任务 6 落实按端准入并保留共享写锁，再交给 T7 任务 12。T4 将同包实际探测入口列入范围，T7 明写 `refresh_schedule.go` 的交接。此依赖无需等待 T7 任务 12 实施完毕。T4 文档无改动。
- 另两条说明在架构第 113、121 行处理。核对两种锁函数均使用同根 `quota-refresh.lock`。备份或其他进程回写旧标识受账号和原读龄约束，未把第三方回写假设写成已证事实。

#### 历史反例回放

- **QS-R3-F1、F2、F3 仍 CLOSED。** 任务 5 覆盖首次安装、未绑定、损坏、失联和实际同值续证。任务 6、8 覆盖续证替换前后共享锁可用、零 reload、旧续证不能覆盖撤回及两个 provider 的最终授权。
- **QS-R4-F1、F2 仍 CLOSED。** 第 86–87、124–125 行区分未派发和失联，独立写者在固定事务前推进时必须「未比较」且零文件读取，固定后仍按原事务比较。改绑后崩溃继续拒读。
- **QS-R5-F1、F2 仍 CLOSED。** 第 68、86 行保留两类持续供数者的匿名恢复。第 123–125 行要求实际发出的绑定贯穿命令、服务、调度、守卫至库内回读，缺任一层即失败。
- **QS-R6-F1、F2 仍 CLOSED。** 第 61、69、88、126 行覆盖隔离前后切换同意、真实阻断、回拨一秒、前跳、重启、同值重写及合格异值恢复。登记并发时，先固定事务的读者仍见 0，后固定的读者拒绝已登记同值。再次隔离重新置 0，旧代登记及发布均受代次重验约束。
- R1、R2 的双端呈现、独立传输、分端调用计数和原生隔离仍有承接。任务 1 → 2 → 12 → 4 → 6 → 5 → 11 → 9 的先后关系无环，任务 10 另依赖 13 与双端任务。第 138–153、168–171 行按 A8 分开可写时十分钟内撤回回读、撤回后无新封装、故障到期停止授权与系统迟返重绘。未见本轮新增死锁。唯一开放项为 QS-R8-F1。

#### 下一步指令

修复：quota-stability / tasks.md

## Round 9 — 2026-12-20

### 📋 文档评审

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

无。

#### 🟡 建议改进

无未关闭发现。

#### 🟢 优点

- 任务 2 下新增的「Claude 文件窗写入入口」清单完整枚举了全部三条生产写入路径，并与任务 2（共用事务判据与 `CommitClaudeLocal`）和任务 12（调度入口验证及 `sample.go` 独立回写接入）逐条绑定，同时明确了只读叠加、旧调度文本、StatusLine 与显式采样文本／取消／重放的非文件窗边界。
- 共享文件顺序表将 `internal/quota/sample.go` 纳入 T4 任务 6 → T7 任务 12 的串行交接，与 T4 已交付设计一致且无环。
- 任务 12 的 `TestSampleClaudeOrdinaryCacheBaseline` 用例把待登记（基线为 0）时 V1 只登记不写普通窗与 envelope 其余字段、保留现有失败与退避哨兵、维持既有采样合同与估值口径、同值可再选中对照、V2 合格发布以及定向旁路负对照全部落到可判别的表与事务断言上。

#### 写入入口核对结果

对本工作树源码全部生产写入点反向核查（`quota_windows_v2` 唯一生产 `INSERT` 位于 `internal/quota/store.go:152` 的 `writeQuotaWindow`，并追查 `writeQuotaWindow`、`Store.Record`、`CommitClaudeLocal`、`localWindows`、`readClaudeLocalConfig` 与 `rereadClaudeLocalConfig` 的全部非测试调用点），确认向普通额度库写入 Claude 文件缓存窗口的生产入口恰有三条，不存在第四条：

1. **调度周期本地被动读取（含 `--local-only`）**：`internal/quota/refresh_schedule.go:392-405` 经 `Store.CommitClaudeLocal(ClaudeLocalPassive)`（`internal/quota/claude_local_commit.go:88-147`）写入 `quota_windows_v2`（line 112）、裁剪模型窗并更新 `quota_envelopes_v2`。归属任务 2 在 `CommitClaudeLocal` 事务内执行判据，任务 12 负责调度调用参数与真实刷新入口验证。
2. **调度 `/usage` 后强制重读选中文件候选**：`internal/quota/refresh_schedule.go:484-499,532-536` 经 `Store.CommitClaudeLocal(ClaudeLocalUsageSuccess)` 走同一事务入口。归属任务 2 同一事务接入点拦截窗口、裁剪、envelope 与确认，任务 12 负责重读候选接线与验证。
3. **显式 Claude 采样开始／结束实际探测**：`internal/quota/sample.go:419-453`（`probeClaude` 选中文件缓存并经 `useClaudeLocal` 置 `SourceClaudeLocalCache`）→ `Sampler.publish`（`sample.go:545`）→ `recordSampleEndpoint`（`sample.go:612-729`）直接调用 `writeQuotaWindow`（line 680）、`pruneClaudeModelWindows`、`putSampledClaudeLocalEnvelope`、`resetClaudeIdleSchedule` 与 `finishClaudeUsage`，不经 `CommitClaudeLocal`。归属任务 12 在 T4 任务 6 移交 `sample.go` 后独占接入，复用任务 2 的事务判据。

其余非文件窗或只读路径逐一确认不向普通额度库写入 Claude 文件窗：
- 只读叠加 `SnapshotReader.ReadClaudeLocalProjection`（`internal/quota/claude_local_projection.go:24-101`，经 `cmd/agentdeck/quota.go:98` → `internal/desktop/subscription.go:157`）在只读事务 `r.tx` 上执行，零写库。
- 文本路径：旧调度 `Scheduler.Run` → `runClaudeProse`（`internal/quota/scheduler.go:258-291` → `Store.Record`）、受护 `/usage` 文本提交 `commitClaudeUsage`（`internal/quota/identity_reconfirmation.go:15-58`）与显式采样文本分支（`internal/quota/sample.go:449-452,614`）均仅写 `SourceClaudeProse`，不写文件缓存窗。
- StatusLine 路径：`cmd/agentdeck/quota_capture.go:118-145` → `RecordStatusLineCapture`（`internal/quota/identity_reconfirmation.go:180-221`）仅写 `SourceClaudeStatusLine`；其账号读取 `ReadStatusLineAccountEvidence`（`internal/quota/claude_local_config.go:147-172`）仅解码 `oauthAccount`，不读 `cachedUsageUtilization`。
- 采样取消与幂等重放：`SampleCancel` 及命中已有 `active`/`latest` 的 `SampleStart`/`SampleFinish` 在 `prepare`（`internal/quota/sample.go:147,209-243`）提前返回 `done=true`，不进入 `probe` 与 `recordSampleEndpoint`。
- Codex（`writeCodexUsage`、`runCodex`）与 Antigravity（`antigravity_capture.go`、`runAntigravitySample`）为独立客户端，不涉及 Claude 文件窗。

#### 📝 总结

- 评审方法：独立冷上下文 Worker，Antigravity harness，模型 `Gemini Neon (High)`，亲自完成、未派子代理、未修改工作树任何文件。只读对照历史 Round 1–8 评审记录、已通过架构与 UX 文档、T4 已交付设计以及本工作树 Go 源码，反向穷举全部写入入口并逐条核验归属、依赖、断言与负对照。
- Reviewed state：分支 `t3/quota-stability-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。
  - 候选 `docs/topics/quota-stability/tasks.md` Git blob：`a74e8c63129966cfd0aa11611390695ecdf4ff4a`（与派单一致）。
  - 已通过配套文件 Git blob（均与派单一致且未变化，未重评）：
    - `docs/topics/quota-stability/architecture.md`：`1704819576cb0ee59aad6de570966a7e9e5b4fef`
    - `docs/topics/quota-stability/requirements.md`：`df4bd7aa32d124d4ebce6eaf7bcf31ea5a5216bd`
    - `docs/topics/quota-stability/ux/menubar.md`：`63eb58a9ea6c0a8d9a9179a8ed7e81e79dced763`
    - `docs/topics/quota-stability/ux/widget.md`：`e64bdb773b356c5a31d090fe45e80994063b0137`
    - `docs/topics/quota-stability/ux/prototype/manifest.json`：`da147b411021a9a826b28fe71d4ae9e0a0e94b84`
  - T4 已交付参考：`docs/topics/helper-resident-service/{tasks,architecture}.md`（位于提交 `c55b80c3`，专题目录干净）。
- 命令与退出码：`git branch --show-current`、`git rev-parse HEAD`、`git hash-object`（上述六份文件）、`git diff --quiet HEAD -- internal/ cmd/ apps/`、`git status --short -uall`、`git diff --check`、`python3 scripts/check-docs.py`（输出结构检查通过，退出码 `0`）以及针对 `internal/quota/`、`internal/desktop/`、`cmd/agentdeck/` 的只读 `rg` 核对均退出 `0`。文档结构检查不认证语义或完成门禁。
- 未覆盖范围：未运行产品测试、Swift/Xcode 构建、原型重建或原生 A8 验收；未触达真实账号、状态目录、运行中安装或 App Group；未操作 Beads、CEv1 或 Git。

#### 上轮发现处置

- **QS-R8-F1：CLOSED。**
  1. **入口完整与引用准确**：`docs/topics/quota-stability/tasks.md:70-78` 列出全部三条 Claude 文件窗普通库写入入口并明确排除非文件窗与只读路径，所引源码行号（`refresh_schedule.go#L392-L405`、`#L484-L499`、`#L532-L536`、`sample.go#L419-L453`、`#L612-L729`、`sample_local_test.go#L195-L264`、`quota_sample.go#L100-L135`）均与本工作树代码逐一核实吻合。
  2. **任务归属与依赖自洽**：`tasks.md:53` 新增 `internal/quota/sample.go` 交接行，明确 T4 任务 6（`refresh-intent`）先落实显式采样的按端准入和共享锁改动，再串行交 T7 任务 12 接入普通额度库回写判据；核对 T4 `tasks.md:94-95` 与 `architecture.md:54-60`，T4 任务 6 确实包含 `internal/quota/{scheduler,sample}.go` 且仅依赖 T7 公共规则与 T5 触发接口确认，无循环依赖。T7 内任务 2 先交付共用事务判据，再由依赖任务 2 的任务 12 在 `sample.go` 复用，顺序自洽。
  3. **断言与负对照可判别**：`tasks.md:133-136` 在任务 12 下新增 `TestSampleClaudeOrdinaryCacheBaseline`（复用 `TestSampleClaudeFileEndpoints` 与 `TestSampleClaudeAccountEvidenceRequiresBaseline` 隔离夹具，保留真实 `Sampler.Run`、保代守卫与回写事务），完整覆盖：基线为 0 且预置失败／退避哨兵时，采样开始选中首个完整可比 V1 后仅在持刷新锁事务内登记 V1，普通窗口、模型键集、envelope 除基线列外字段、失败退避、重置与确认状态均保持原值；测量按 `docs/specs/cli-design.md#subscription-quota` 正常进入 `MeasurementActive` 并保留私有端点来源与观测时刻，估值不从被拒回写借重置证据也不将端点发布为普通额度；登记后以可再次被 `probeClaude` 选中的同值 V1 作对照仍拒写普通窗（避免了 `probeClaude` 因 `advanced=false` 静默回落文本分支的假通过）；随后结束采样取得合格 V2 时正常写入普通窗与 envelope 并完成测量与估值。负对照保留基线登记及调度／只读检查、仅在 `recordSampleEndpoint` 旁路拒写，V1 的普通窗或 envelope 断言必然失败，V2 阳性回放同时排除始终拒写实现。
  4. **与架构规则一致**：符合 `docs/topics/quota-stability/architecture.md:115-119` 关于 NULL／0／正值基线语义、持 `quota-refresh.lock` 首次安全重读只登记不发布、以及文本分支独立准入的全部规定，无矛盾。

#### 历史反例回放

- **QS-R3-F1、F2、F3 仍 CLOSED。** `tasks.md:54,92-97,102,113` 保留首次安装／升级缺记录、缺 `.claude.json`、未绑定与损坏记录回放；保留续证替换前后共享锁可取、零 reload 与撤回交错；保留任务 6 移交真实发布器、任务 5 接通 `publishStandaloneQuota` 同值续证与失败重试。
- **QS-R4-F1、F2 仍 CLOSED。** `tasks.md:95-96,129` 保留未派发与已派发失联区分、实际写请求持久绑定，以及独立写者在事务固定前后推进 G+1 时的「未比较」与零文件读取断言。
- **QS-R5-F1、F2 仍 CLOSED。** `tasks.md:67,95,128-130` 保留两组持续供数用户的匿名恢复与写命令→服务→调度→守卫→库内回读全链传参验证。
- **QS-R6-F1、F2 仍 CLOSED。** `tasks.md:60,68,97,128,131` 保留隔离前后切换 StatusLine 同意、清戳与下一次本地周期补戳及 `blocked/-1` 负对照；保留 900000／900300／900320 回拨 1 秒回放与墙钟折算负对照。
- **QS-R7-F1 仍 CLOSED。** `tasks.md:97,132` 保留基线为 0 首次登记前内部只读快照与公开 CLI 零旧窗、不变代与不变 0、被动首次登记、同值拒绝、换版恢复及 `V1 != 0` 负对照，以及任务 5 双端同点断言。
- 13 项任务的依赖拓扑（`1 → 2 → 12 → 4 → 6 → 5 → 11 → 9`，`3` 接 `1` 并入 `11`，`7` 接 `5` 与 T5，`8` 接 `6`，`13` 接 `5, 6`，`10` 收口）、L2/L3 验证级别及 A8 隔离实测步骤均未削弱，依赖无环。

## Round 10 — 2026-12-24

- 范围：只同步核心库迁移排号与次序的表述，不改其它要求、依赖、验收条件或任务范围。起因是一次跨专题的只读核对，发现各专题文档在 T2 新增任务 6a 之后没有同步。
- 现行排号（主控裁定，装配时以主控核定为准）：T1 42 → T2 基础步 43 → T8 两表 44 → T2 6a 45 → I3 仅在需要新增 DDL 时取实际前驱加一，现行排 46，否则不占号 → T7 取最后一个号。T2 6b、T3、T4、T6 不占号。各分支的号是具名常量的暂号。
- 执笔：OpenCode `openai/gpt-6.2-sol`（high）。评审：Antigravity `gemini-4-neon`（high），独立冷会话，不同 harness。
- 候选：HEAD `fef0d3a42cb827d40269ea26a58b94d62849396d`，文档 blob `0d028cdfe0f56332256f8698a83ae7a1cb2a89cd`。
- 评审结论：PASS，评分 99/100。排号与算术逐条一致，三个专题之间互不矛盾；逐个 hunk 对照改前原文，没有改变含义的句子；与各分支的 schema 常量和迁移注册相符；引用的任务锚点都存在；没有把暂号写成不可变事实，也没有让人误以为 I3 一定占号。
- 发现：无。本分支的 `QuotaRetentionSchemaVersion` 暂用 43，与 T2 基础步撞号，T7 最后装配时改号，现已写明。
- 检查：`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh quota-stability`、`git diff --check` 均退出 0。未运行产品测试，本轮只覆盖文档表述。

Verdict: PASS
Completion gate: VERIFIED

## Round 11 — 2026-12-26

### 📋 任务 8 配套文档评审

📊 综合评分 7.5/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

OpenCode Sol 独立核对任务 8 的文档变更、用户决定、代码复评和共享协议。HEAD `3e00fe059458a6cf192a50010ad8df559b082a75`，文档 blob `962eed65388a34d6fa72365c7f8ff94aae9e3c9e`。标本清单 SHA-256 为 `1ea053ecaa1ebfe611f6cafec3f2387e27c2ca64acc40600f45d7c4245b4d4a4`。

#### 🔴 必须修复的问题

- **QS-WP-D1-F1（P2，OPEN）** 第 54–55、105–107 行未交接共享发布器和存储测试，按原表会错分写入权并漏测待写拒绝与后继隔离。应标明 6 到 8 再到 5 的顺序及 SwiftPM 选择器。

#### 🟡 建议改进

- **QS-WP-D1-F2（P3，OPEN）** 第 96 行要求旧扩展完全读不到旧额度，与第 95 行逐端沿用矛盾。应限定为新协议受保护数字不写旧槽，并保留未决定端的旧槽对照。
- **QS-WP-D1-F6（P3，OPEN）** 配套记录 quota-widget-presentation.md 第 62、113、148 行两处回拨处置缺少可追溯的用户裁定来源。补 CLOSED 标记与原裁定定位，不重开代码评审。

#### 🟢 优点

任务 8 的 Dev 与 Review 对应第五轮代码结论。交付时序与重绘验收留在任务 10。

#### 📝 总结

文档结构、专题检查、任务 8 评审记录校验、差异和空白检查均退出 0。上述语义或记录问题须修订后复核。代码第五轮 PASS 和两处用户关闭的回拨限制保持有效。

## Round 12 — 2026-12-26

### 📋 任务 8 配套文档复评

📊 综合评分 9.5/10

✅ Verdict: PASS
Completion gate: VERIFIED

Antigravity Gemini Neon xhigh 独立只读复评。HEAD `3e00fe059458a6cf192a50010ad8df559b082a75`，文档 blob `4570b2e0fd6e91b53788fdc828cbc19959be4e2f`。复评输入为 `02860b33bd98d72d8c2b64be106e2501e2a90751`，结论后仅恢复四份文档的 Review 勾选。标本依赖清单 SHA-256 为 `1ea053ecaa1ebfe611f6cafec3f2387e27c2ca64acc40600f45d7c4245b4d4a4`。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

QS-WP-D1-F1 CLOSED。任务 6 交付协议后由 8 接管共享发布路径并增加 SwiftPM 存储验证，再交任务 5。QS-WP-D1-F2 CLOSED。旧槽不写新协议数字，尚未决定端仍可沿用本端旧数。QS-WP-D1-F6 CLOSED。任务 8 记录已为两处回拨限制补齐用户裁定及持久评论来源。

#### 📝 总结

本次修订范围内无未决发现。文档结构与专题检查通过。此处不判定系统交付或重绘。
