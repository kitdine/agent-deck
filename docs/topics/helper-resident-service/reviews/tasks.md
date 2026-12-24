---
status: active
topic: helper-resident-service
subject: tasks.md
---

# tasks.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`HRS-R1-F1` [P1] — `1. load-control` 依赖「D4 预批」与真实用户「先测基线再定数值」决定形成死锁**
  - **位置**：`docs/topics/helper-resident-service/tasks.md:27, 35, 51, 71, 75`
  - **说明**：`tasks.md:35` 让 `1. load-control` 依赖「D4 预批」，与真实用户 2026-12-19「先由基线实测回报再定 D4 数值」的决定矛盾并导致 `1 → 5 → 7 → 8 → 9 / 10 → 11` 级联死锁；应解除 `1. load-control` 对 D4 的依赖，改为仅阻塞 `10. load-comparison` 的达标判定与 `11. resident-default`。完整风险、依据与修复见[需求记录](requirements.md)。
  - 处置：OPEN

- **`HRS-R1-F3` [P1] — 任务 6 `refresh-intent` 误列 Go 文件路径且未覆盖跨进程非阻塞准入改造**
  - **位置**：`docs/topics/helper-resident-service/tasks.md:55`
  - **说明**：`tasks.md:55` 将额度入口适配文件误写为 `cmd/agentdeck/desktop.go`，而 `newDesktopQuotaRefreshCommand` 与阻塞等待 `quota-refresh.lock` 的 `collectDesktopQuotaRefresh` 实际位于 `cmd/agentdeck/quota.go`；须修正文件路径并匹配非阻塞准入设计。完整风险、依据与修复见[架构记录](architecture.md)。
  - 处置：OPEN

- **`HRS-R1-F5` [P1] — Swift/Xcode 定向验证命令、测试目标名与 `project.pbxproj` 变更范围均不符合仓库规范**
  - **位置**：`docs/topics/helper-resident-service/tasks.md:29, 47, 51, 55, 59, 63, 67, 75`
  - **风险**：
    1. **测试目标名与命令偏离 canonical Xcode scheme 且缺少隔离**：`apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme` 声明的三个测试目标是 `AgentDeckSharedTests`、`AgentDeckAppTests`、`AgentDeckWidgetTests`；`apps/macos/Package.swift:4-5` 明确注明 SwiftPM 仅用于无 Xcode 时演练 `AgentDeckShared`（且无 Xcode 的 Command Line Tools 不带 XCTest，见 `scripts/test-macos-app.sh:138`）。`tasks.md:29` 笼统写成「测试在 AgentDeckTests」（混淆目录名与目标名），并在任务 4、5、6、7、11 直接使用裸命令 `swift test --package-path apps/macos --filter ...`，既未注入隔离 `HOME` / `AGENTDECK_TEST_HOME` / SwiftPM 缓存目录（违背 L29 隔离约束），也不验证 canonical Xcode 工程，且无法运行 `AgentDeckAppTests` 与 `AgentDeckWidgetTests`。
    2. **遗漏 `AgentDeckAppTests` 定向验收**：任务 6 须验证顶栏按钮指针/VoiceOver 与普通 AppKit action/键盘触发的分流（位于 `AgentDeckApp/MenuBarSurfaceView.swift` 与 `MenuBarViewModel.swift`），任务 8 直接修改 `AgentDeckApp/AgentDeckApp.swift`，但两者均未纳入 `AgentDeckAppTests` 定向检查。
    3. **漏列 `project.pbxproj` 注册**：`apps/macos/AgentDeck.xcodeproj/project.pbxproj` 使用显式 `PBXFileReference` / `PBXBuildFile` 登记每个源文件与测试文件。任务 4、5、6、7、9 新增 `ResidentHelperSession.swift` 及各 `Resident*Tests.swift` 却全部漏列 `project.pbxproj`，会导致 Xcode 构建漏编新文件或在并行派发时直接冲突。
  - **依据**：`apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:33-62`；`apps/macos/Package.swift:1-29`；`apps/macos/AgentDeck.xcodeproj/project.pbxproj:20, 113, 126, 163, 338, 358, 690, 709`；`scripts/test-macos-app.sh:91-154`。
  - **建议修复**：
    1. 在「验证约定」明确使用与 `AgentDeck` scheme 一致的三个测试目标名（`AgentDeckSharedTests`、`AgentDeckAppTests`、`AgentDeckWidgetTests`），将任务 4、5、6、7、8、9、11 的定向命令改为隔离环境（临时 `HOME` / `CFFIXED_USER_HOME` / `AGENTDECK_TEST_HOME` / `TEST_RUNNER_AGENTDECK_TEST_HOME` + `scripts/macos-build-lock.sh`）下的 `xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck -configuration Debug -derivedDataPath <isolated> CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= -only-testing:<Target>/<TestClass> test`。
    2. 为任务 6、8 补上 `AgentDeckAppTests` 定向测试（任务 6 覆盖按钮指针/VoiceOver 与普通 AppKit/键盘激活；任务 8 覆盖 `AgentDeckApp` 退出排空与睡眠唤醒）。
    3. 在所有新增 Swift 源码/测试的任务中显式列出 `apps/macos/AgentDeck.xcodeproj/project.pbxproj` 并标注串行。
  - 处置：OPEN

- **`HRS-R1-F8` [P2] — 任务依赖与并行边界有误（`read-routing` 误依赖 `load-control`；Swift 父端管道 `FD_CLOEXEC` 隔离漏测；共享文件未显式排序）**
  - **位置**：`docs/topics/helper-resident-service/tasks.md:27, 43, 47, 51, 63, 67, 71`（联动影响 `docs/topics/helper-resident-service/architecture.md:21`）
  - **风险**：
    1. `5. read-routing`（L51）只在隔离标志下接线三类只读路由并运行单元测试，完全不消费 `scripts/test-resident.sh control` 或 I3 性能基线，却声明依赖 `1. load-control` 与 I3 前提，不必要地拖延后续 `7 → 8 → 9` 开发。
    2. 匿名管道由 Swift 父进程创建，若父端未设置 `FD_CLOEXEC` 或未在 spawn 后立即关闭子端副本，并发拉起的兄弟子进程（如脱离的 `scan-worker` 或 OTel 接收端）可能继承管道写端，导致 App 退出/崩溃后常驻 Go 子进程收不到 EOF 并持续占住 `ownership.lock`。但 `tasks.md` 仅在 Go 侧 `3. pipe-server`（L43）列了「继承泄漏」，未在 Swift 父侧 `4. pipe-client`（L47）提出测试要求。
    3. 无显式先后依赖的任务存在多处同文件重叠：`9. update-boundary` 与 `10. load-comparison` 共编 `scripts/test-resident.sh`；`5. read-routing` 与 `6. refresh-intent` 共编 `Shared/EmbeddedHelperRunner.swift`；`8. app-handoff` 复用 `scripts/test-resident.sh` 却未显式列出对 `1. load-control` 的依赖（移除 `5 → 1` 后依赖将断裂）。
  - **依据**：`docs/topics/helper-resident-service/tasks.md:43-71`；`docs/topics/helper-resident-service/architecture.md:21, 56`。
  - **建议修复**：
    1. 将 `5. read-routing` 的依赖改为 `2–4` 与 T2-P；让 `8. app-handoff` 显式依赖 `1, 6, 7`（因复用任务 1 创建的 `scripts/test-resident.sh` 框架）。
    2. 在 `architecture.md:21` 明确 Swift 父端 `FD_CLOEXEC` 与子端副本关闭契约，并在 `4. pipe-client`（`tasks.md:47`）补充并发拉起兄弟子进程验证写端不泄漏及关端即 EOF 的用例。
    3. 在 `tasks.md` 显式列出共享文件串行组（`EmbeddedHelperRunner.swift`、`scripts/test-resident.sh`、`project.pbxproj`），确保每项可独立派发。
  - 处置：OPEN

#### 🟡 建议改进

无

#### 🟢 优点

- **Go 验证包装与收口命令符合仓库规范**：所有 Go 测试命令均经 `scripts/run-go-test.sh` 执行且 `-race` 参数位置正确；L0/L2/L3 收口命令涉及的 `Makefile` 目标（`vet`、`build-all`、`check-arm64-size`、`check-whitespace`）及 `scripts/test-macos-app.sh`、`scripts/check-docs.py` 均经核实真实存在。
- **隔离与持久记录纪律明确**：L29 明确限定在隔离 `HOME`、状态根、Debug 身份和独立 App Group 执行，禁止触碰真实状态与按名清理，长期数据存放与正式记录不依赖临时路径，符合项目持久记录规则。
- **核心任务切分粒度与 A5/A6/A7/A10 映射清晰**：11 项任务覆盖基线对照、只读提取、管道服务/客户端、路由接线、刷新权限、扫描排空、生命周期交接、更新对端模拟、同负载对比与默认切换，且明确未获授权的 T6 模拟不计 A10 通过。

#### 📝 总结

- **评审者与方法**：独立冷上下文 Worker，Antigravity `gemini-4-neon` high，请求 `v0110-t4-design-review-01`（作者为 Codex `gpt-6.3-astra`）。只读核对设计文档、版本契约、Beads 记录与仓库现行源码，并运行 `python3 scripts/check-docs.py`。
- **Reviewed state**：
  - 分支：`t3/helper-resident-service-design`
  - 基线 HEAD：`24b081e1ee789595abe661b077a5c3151a28bf27`
  - `docs/topics/helper-resident-service/requirements.md`：`89be837b64b72f4813ba9244f5c163644801de3d`
  - `docs/topics/helper-resident-service/architecture.md`：`96d400cc511f110d56701248a2661acd5da1c33b`
  - `docs/topics/helper-resident-service/tasks.md`：`df520faa3a0683a194026ebe96fe44f93a70c9a5`
- **证据命令与退出码**：
  - `git rev-parse`、`git status --short`、`git hash-object`（三份草稿）、`python3 scripts/check-docs.py`、`agentdeck-bd show ad-helper-resident-service`：退出码 `0`（`check-docs.py` 通过结构检查）。
  - `git hash-object` 核对 `v0-11-0-contract/tasks.md`：退出码 `0`（实测 `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`）。
  - 只读代码检索（`rg` / 文件读取核对 `Makefile`、`scripts/run-go-test.sh`、`scripts/test-macos-app.sh`、`apps/macos/Package.swift`、`apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme`、`apps/macos/AgentDeck.xcodeproj/project.pbxproj`、`cmd/agentdeck/quota.go`、`apps/macos/AgentDeckTests`）：均退出码 `0`。
- **未覆盖范围**：按只读设计评审预算未运行 Go/Swift/Xcode 测试套件、未编译、未启动 App、未访问真实 `~/.agentdeck`；未核查 T2、I3、T6 独立工作树内尚未合入基线的草稿；不涉及系统辅助功能验收。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`HRS-R2-F1` [P2] — 任务 6 的排列不含在途本地重验与非探测持锁**：设计层的缺口见[架构记录](architecture.md)。任务层需在 `docs/topics/helper-resident-service/tasks.md:84` 补上「本地重验在途 + 按钮」「非探测进程持锁 + 按钮」两组排列与断言。处置：OPEN
- **`HRS-R2-F2` [P2] — 任务 8、9 缺少对异步退出完成信号与时限的断言**：设计层的缺口见[架构记录](architecture.md)。架构定义载体与上限后，`docs/topics/helper-resident-service/tasks.md:92, 96` 需断言排空结果条目与 id、构建匹配，并覆盖超时与「已退出但无结果」路径。处置：OPEN

#### 🟡 建议改进

- **`HRS-R2-F3` [P3] — `scripts/test-resident-xcode.sh` 的核心调用没有先构建内嵌 helper，在干净工作树上无法执行，也可能用到旧 helper**
  - **位置**：`docs/topics/helper-resident-service/tasks.md:44-58`
  - **风险**：脚本片段在加锁后直接执行 `xcodebuild … test`。但 AgentDeck 目标的「Embed AgentDeck Helper」构建阶段要求 `$(PROJECT_DIR)/build/agentdeck` 已存在，否则报 `Embedded AgentDeck helper is missing` 并退出 1（`apps/macos/AgentDeck.xcodeproj/project.pbxproj:610`）。本复评对象工作树中 `apps/macos/build` 不存在。仓库现有入口 `scripts/test-macos-app.sh:60-72` 会先构建验收用 helper，并在锁定的 helper/产物根下执行 `scripts/build-macos-app.sh`，之后才运行测试；`scripts/build-macos-app.sh:15-19` 专门说明了固定路径下误用旧 helper 的风险。任务 4 只要求沿用「宿主隔离、构建产物清理与退出码传播」，没有要求先构建 helper，也没有像 `test-macos-app.sh` 那样传入 `AGENTDECK_MACOS_LOCKED_HELPER_ROOT`/`AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT`。任务 5–9、11 依赖的常驻入口（任务 3 新增）必须编进这个 helper，否则定向测试要么失败，要么跑在旧 helper 上，得到无效结论。
  - **依据**：`apps/macos/AgentDeck.xcodeproj/project.pbxproj:610`；`scripts/test-macos-app.sh:60-72, 75-95`；`scripts/build-macos-app.sh:15-19`；`scripts/macos-build-lock.sh:6-20, 35-37`。
  - **建议修复**：在任务 4 的脚本约定中写明：先在锁定的 helper 根下按 `scripts/test-macos-app.sh` 的方式构建当前工作树的 Debug/验收 helper（包含任务 3 的常驻入口），再执行 `xcodebuild`；helper 缺失或构建失败即停止。同时沿用该脚本的锁定根环境变量和夹具根隔离。
  - 处置：OPEN

#### 🟢 优点

- **D4 依赖已解环**：`tasks.md:64` 的 `load-control` 只依赖 T2-L/C/P、I3 候选与同负载输入，不依赖 D4 数值；`tasks.md:100` 只在用户填写数值后才允许判定达标，未填写时只报告分布；`tasks.md:104` 的默认切换以用户定值且达标为前提。设计批准不受阻。
- **依赖无环，共享文件有序**：逐项核对依赖为 1←外部；2←T2-P；3←2；4←3；5←2–4；6←5；7←5,6；8←1,6,7；9←8；10←1,8,9；11←9,10，无环。`EmbeddedHelperRunner.swift`（5→6→7→8→11）、`scripts/test-resident.sh`（1→8→9→10）、`project.pbxproj`（4→5→6→7→8→9→11）的串行顺序与依赖方向一致；`DesktopRefreshScheduler.swift`（6、8）、`ResidentHelperSession.swift`（4、5）、`internal/desktop`（2、3）的重叠也已被依赖排好顺序。
- **Xcode 定向命令已对齐 canonical scheme**：使用 `AgentDeck` scheme 的 `AgentDeckSharedTests`、`AgentDeckAppTests`、`AgentDeckWidgetTests`（`apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:38, 48, 58`），隔离 `HOME`/`CFFIXED_USER_HOME`/`AGENTDECK_TEST_HOME`/`TEST_RUNNER_AGENTDECK_TEST_HOME`，加 `macos-build-lock.sh` 锁，新增文件逐项注册到 `project.pbxproj`。`lock_macos_build`、`macos_child` 均存在（`scripts/macos-build-lock.sh:6, 35`）。Go 测试一律经 `scripts/run-go-test.sh`，且只跑定向测试；全量测试留到评审通过后由 CI 或一次回归执行。
- **隔离纪律明确**：`tasks.md:42` 要求临时 HOME、隔离状态、Debug 身份与隔离 App Group，禁止真实客户端、真实安装、生产状态和按名清理，只从封存语料克隆；任务 9 写明模拟不计入 A10 通过。
- **验收项不含系统辅助功能或 Tab 键盘导航**：任务 6 用单测直接调用显式 press 回调与 action 分支，没有开启或驱动 VoiceOver。

#### 📝 总结

- **评审者与方法**：独立冷上下文复评 Worker，Claude Code `claude-opus-5-5`，未参与起草或修复。逐条对照第 1 轮记录 `docs/topics/helper-resident-service/reviews/tasks.md`；逐任务核对依赖图与文件范围的重叠；核对验证命令中的脚本、函数、scheme 测试目标与 Xcode 构建阶段是否真实存在；对照 T5 草稿 `menubar-popover-simplification/tasks.md:75` 确认测试文件不重叠。
- **Reviewed state**：
  - 分支：`t3/helper-resident-service-design`，基线 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`
  - `docs/topics/helper-resident-service/requirements.md`：`05efd7d85518cd654ba15f8f6e4eda5b7574544b`
  - `docs/topics/helper-resident-service/architecture.md`：`98bcb1c845d11671af20504baabb10a198574cef`
  - `docs/topics/helper-resident-service/tasks.md`：`8507deb8b98abde9aed428bb8cfb3cc914d897a8`
- **证据命令与退出码**：
  - `git hash-object`（三份草稿）：退出码 0，与派发 blob 一致。
  - 只读核对 `scripts/run-go-test.sh`、`scripts/test-macos-app.sh`、`scripts/macos-build-lock.sh`、`scripts/build-macos-app.sh`、`apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme`、`apps/macos/AgentDeck.xcodeproj/project.pbxproj`（`rg`/`sed -n`）：均退出码 0。
  - `ls apps/macos/build`：退出码 1（目录不存在，佐证 `HRS-R2-F3`）。
  - `python3 scripts/check-docs.py`：退出码 0（仅结构检查）。
- **未覆盖范围**：未运行任何测试或脚本、未构建或启动 App、未读写真实 `~/.agentdeck` 或真实 App Group；`scripts/test-resident.sh` 与 `scripts/test-resident-xcode.sh` 尚未存在，只能按文本审查其约定。

#### 上轮发现处置

- `HRS-R1-F1`：CLOSED。`load-control` 已解除对 D4 的依赖，只有 `load-comparison` 的达标判定与 `resident-default` 受 D4 数值约束。完整处置见[需求记录](requirements.md)。
- `HRS-R1-F3`：CLOSED。任务 6 的 Go 路径已改为 `cmd/agentdeck/quota.go` 与 `internal/quota/scheduler.go`（`tasks.md:84`），并写明 App 内在途直接结算、跨进程零等待试取、释放前已返回且释放后无追加探测。修订后暴露的新排列缺口另列为 `HRS-R2-F1`。
- `HRS-R1-F5`：CLOSED。验证约定改用 `AgentDeck` scheme 的三个测试目标与隔离环境下的 `xcodebuild -only-testing`（`tasks.md:42-58`）；任务 6、8 已加入 `AgentDeckAppTests`；所有新增 Swift 源码和测试均写明工程注册，并给出串行顺序（`tasks.md:38`）。脚本缺少先构建 helper 一步，另列为 `HRS-R2-F3`。
- `HRS-R1-F8`：CLOSED。`read-routing` 改为依赖 2–4 与 T2-P（`tasks.md:80`）；`app-handoff` 显式依赖 1、6、7（`tasks.md:92`）；任务 4 增加并发兄弟进程的 `FD_CLOEXEC`、父端关闭子端副本、断亲立即 EOF 用例（`tasks.md:76`）；三组共享文件的串行顺序已列出（`tasks.md:36-38`）。

## Round 3 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无

#### 🟡 建议改进

无

#### 🟢 优点

- **内嵌 helper 构建与新鲜度判据真实可执行**：`docs/topics/helper-resident-service/tasks.md:44-74` 准确对接 `apps/macos/AgentDeck.xcodeproj/project.pbxproj:610`（`Embed AgentDeck Helper` 固定读取 `apps/macos/build/agentdeck`）、`scripts/macos-build-lock.sh:6-37`（`lock_macos_build` 与 `macos_child`）、`scripts/build-macos-app.sh:13-114` 与 `scripts/test-macos-app.sh:60-72`。脚本外层全程持有工作树与产物锁，直接调用 `scripts/build-macos-app.sh` 继承 FD 8/9（不用 `macos_child` 包裹嵌套构建），清除 `AGENTDECK_GO_TAGS` 以从当前含任务 3 的源码重编 Debug helper，将验收 helper 限定在隔离 `$sandbox` 夹具路径；通过构建前后源码指纹、`test -x`、`cmp` 逐字节比对、测试前后 `shasum -a 256 -c` 及任务 4 的隔离握手测试防止旧二进制复用，拒绝以时间戳或文件存在替代。
- **任务 6、8、9 与架构新增判据逐项对齐**：任务 6（`tasks.md:102`）补齐按端查询标记的进程内/跨进程阻塞、四类非探测持锁后按按钮、采样实际探测、等待中转为探测、同时试取、身份变更、取消与超时反例；任务 8（`tasks.md:110`）补齐可控连续时钟的 2/5 秒升级与 25 秒排空上限及单帧 `drained`/`refused`/`timed_out` 断言；任务 9（`tasks.md:114`）补齐独立更新进程夹具对 30 秒双条件、退出先到读缓冲、缺帧/重复/错代/拒绝/超时/睡眠跨界中止、5 秒且不越 `t0 + 35` 秒取锁、H3 保持转交及后续确认独立计时的断言。
- **依赖图无环且共享文件严格串行**：11 项任务依赖关系为 `1 ← 外部`、`2 ← T2-P`、`3 ← 2`、`4 ← 3`、`5 ← 2–4`、`6 ← 5`、`7 ← 5, 6`、`8 ← 1, 6, 7`、`9 ← 8`、`10 ← 1, 8, 9`、`11 ← 9, 10`，严格无环。全部共享文件（`EmbeddedHelperRunner.swift` 按 `5 → 6 → 7 → 8 → 11`、`scripts/test-resident.sh` 按 `1 → 8 → 9 → 10`、`project.pbxproj` 按 `4 → 5 → 6 → 7 → 8 → 9 → 11`，以及 `ResidentHelperSession.swift`、`DesktopRefreshScheduler.swift`、`internal/desktop`、`cmd/agentdeck`）均已按依赖序排他写入，不存在无序重叠。
- **定向验证与隔离边界符合仓库规范**：Go 测试一律经 `scripts/run-go-test.sh` 跑定向 `-run`，Xcode 测试一律经 `scripts/test-resident-xcode.sh` 跑 canonical scheme 的 `AgentDeckSharedTests`、`AgentDeckAppTests`、`AgentDeckWidgetTests`；隔离 `HOME`/`CFFIXED_USER_HOME`/`AGENTDECK_TEST_HOME`/`TEST_RUNNER_AGENTDECK_TEST_HOME` 与 `/private/tmp/agentdeck-macos-xctest.XXXXXX`（与 `internal/installation/native_fixture_test.go:24` 校验匹配），不读写真实 `~/.agentdeck`、真实 App Group 或运行中安装；L2/L3 收口目标（`vet`、`build-all`、`check-arm64-size`、`check-whitespace`）均经核实在 `Makefile` 中存在；不涉及系统辅助功能与 Tab 键盘导航验收。

#### 📝 总结

- **评审者与方法**：独立冷上下文复评 Worker（Antigravity harness，Gemini 4 Neon，High 档位），未参与起草与修复。逐条核对 `HRS-R2-F1`、`HRS-R2-F2`、`HRS-R2-F3` 在任务层的落地情况，逐行核查 `scripts/test-resident-xcode.sh` 脚本约定与现有 `scripts/{macos-build-lock,build-macos-app,test-macos-app,run-go-test,check-macos-widget-intents,unregister-macos-bundles}.sh`、`project.pbxproj`、`AgentDeck.xcscheme`、`Makefile` 及 `native_fixture_test.go` 的兼容性，并复查依赖图、文件边界与三份文档一致性。
- **Reviewed state**：
  - 分支：`t3/helper-resident-service-design`，基线 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`
  - `docs/topics/helper-resident-service/requirements.md`：`05efd7d85518cd654ba15f8f6e4eda5b7574544b`
  - `docs/topics/helper-resident-service/architecture.md`：`8915015aec072b4e519ff00934c92e0480bfc7e1`
  - `docs/topics/helper-resident-service/tasks.md`：`80c3f9c126d6f73ac2ca102594324fcc63346669`
- **证据命令与退出码**：
  - `git rev-parse`、`git hash-object`（三份草稿）、`git status --short`：退出码 0，blob 与派发一致。
  - `python3 scripts/check-docs.py`：退出码 0（仅结构检查）。
  - 仓库脚本与构建配置只读核对（`scripts/{macos-build-lock,build-macos-app,test-macos-app,run-go-test,check-macos-widget-intents,unregister-macos-bundles}.sh`、`apps/macos/AgentDeck.xcodeproj/project.pbxproj:595-630`、`apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:38,48,58`、`Makefile`、`internal/installation/native_fixture_test.go:18-53`）：退出码 0。
- **未覆盖范围**：按只读复评预算未执行 `scripts/test-resident-xcode.sh`、`scripts/test-resident.sh` 或任何 Go/Xcode 测试套件，未构建或启动 App，未访问真实状态目录或 App Group；新增脚本尚未创建，仅按设计文本与现有脚本契约审查其可执行性；不验收系统辅助功能与 Tab 键盘导航。

#### 上轮发现处置

- `HRS-R2-F1`：CLOSED。`docs/topics/helper-resident-service/tasks.md:102`（任务 6 `refresh-intent`）已同步更新 Go/Swift 文件范围（补入 `internal/quota/sample.go` 及同包实际探测入口）与按端查询标记验证用例，完整覆盖 App 内与独立进程真实查询阻塞、`.claude.json` 本地重验 / `--local-only` / Antigravity `quota sample` / statusline 控制四类非探测持锁后再按按钮，以及采样实际探测、等待中转为探测、同时试取、身份变更、取消和超时反例。
- `HRS-R2-F2`：CLOSED。`docs/topics/helper-resident-service/tasks.md:110, 114`（任务 8 `app-handoff`、任务 9 `update-boundary`）已补齐可控连续时钟下的 2/5 秒子进程回收、25 秒 App 排空上限、独立读端对 `drained`/`refused`/`timed_out` 单帧身份与 `elapsed_ms` 核对，以及独立更新进程夹具对 30 秒双条件、退出先到读缓冲、缺帧/重复/错代/拒绝/超时/睡眠跨界中止、5 秒且不越 `t0 + 35` 秒取锁、H3 保持转交和后续确认独立计时的断言。
- `HRS-R2-F3`：CLOSED。`docs/topics/helper-resident-service/tasks.md:44-74`（验证约定与 `scripts/test-resident-xcode.sh`）已补齐先锁工作树与产物根、直接调用 `scripts/build-macos-app.sh` 继承 FD 8/9 重建当前 Debug helper、隔离准备验收 helper 与夹具、构建前后源码指纹、`test -x`、`cmp` 逐字节校验、测试前后 `shasum -a 256 -c` 及任务 4 协议握手验证，并禁止以时间戳或旧文件存在代替。

## Round 4 — 2026-12-20

### 📋 设计文档复评

📊 综合评分：9/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无

#### 🟡 建议改进

无。本轮新发现 `HRS-R4-F1`、`HRS-R4-F2` 均归属 `docs/topics/helper-resident-service/architecture.md`。任务 9（`docs/topics/helper-resident-service/tasks.md:114`）以条款引用「逐项断言 H4 的结果」，未硬编码 `receipt_missing`，待 `architecture.md` 修正 H4 原因路径后 `tasks.md` 无需改字即可对齐（若修复时变动了任务边界或测试文件范围，再按影响复核 `tasks.md`）。

#### 🟢 优点

- **旧更新器义务清理彻底**：`docs/topics/helper-resident-service/tasks.md:10–16` 已将三份文档的 `Review` 列复置为 `[ ]`；第 34 行移除「和 T6 安装守卫」；任务 8（第 110 行）移除了 `t0` 与独立读端对 `drained`/`refused`/`timed_out` 单帧的断言；任务 9（第 114 行）移除了对 T6 确认协议的阻塞依赖、`internal/installation/state.go` 与 `internal/platform/ownership_lock.go` 的保持检测/选根前守卫改造、以及 30/35 秒双条件和保持转交夹具；任务 11（第 122 行）将前提收紧为「H1 普通退出交接稳定」。全文无已撤销条款（H3、H9、结果管道、30/35 秒、维护保持、选根前守卫）的残留引用。
- **任务 8、9、11 与修订后架构一致，任务 9 仍有清晰实质内容与可执行边界**：
  - 任务 8（`app-handoff`，第 110 行）明确验证用户普通退出、模拟 `NSRunningApplication.terminate()` 与 `SIGTERM` 均进入 H1 幂等异步排空，覆盖只读子进程 2/5 秒回收、清池先于解锁、原子发布后 `closeOwnershipSession`、H1 起算 25 秒预算含睡眠及超时不提前解锁或退出，以及六种生命周期并发 CLI 操作。
  - 任务 9（`update-boundary`，第 114 行）保留了独立且必要的外部更新边界验证：在隔离安装中从外部请求普通退出、观察宿主实际退出、核对进程树无孤儿且 App 与子进程无残留锁；并用隔离副本分别模拟原子交换与非原子移包，控制 CLI 启动、默认选根与重验时点，逐项断言 H4 结果并确认无双写者；同时明确模拟不替代 T6 在装配候选上的 Sparkle 联验。
  - 任务 9 范围文件（`AgentDeckAppTests/ResidentHandoffTests.swift` 含 `project.pbxproj` 工程注册、`scripts/test-resident.sh handoff`）与执行命令（`bash scripts/test-resident-xcode.sh AgentDeckAppTests/ResidentHandoffTests`、`bash scripts/test-resident.sh handoff`）具体可执行，与第 36–38 行共享文件串行顺序（`scripts/test-resident.sh` 按 `1 → 8 → 9 → 10`、`project.pbxproj` 按 `4 → 5 → 6 → 7 → 8 → 9 → 11`）及现有测试目标目录完全一致，任务依赖图保持严格无环。

#### 📝 总结

- **评审者与方法**：独立冷上下文只读复评 Worker（Antigravity harness，Gemini Neon，High 档位），未参与起草与修复。逐行核对 `git diff HEAD -- docs/topics/helper-resident-service`、历史评审 Round 1–3、修订后的 `requirements.md` 与 `architecture.md`、测试目录布局及共享文件串行顺序，并运行仓库文档结构与专题检查脚本。
- **Reviewed state**：
  - 分支：`t3/helper-resident-service-design`，基线 HEAD `c55b80c3`
  - `docs/topics/helper-resident-service/requirements.md`：`8e48e58f1b1eeb0a6797705a59d8673dfadd683a`
  - `docs/topics/helper-resident-service/architecture.md`：`558a38bbed695e119c9b0fb27337b32708c0033f`
  - `docs/topics/helper-resident-service/tasks.md`：`1d347dd27792b942e713fc6d5a9b81b1f546557d`
- **证据命令与结果**：
  - `git rev-parse`、`git hash-object`、`git status -s`、`git diff HEAD -- docs/topics/helper-resident-service`、`git diff --check -- docs/topics/helper-resident-service`：退出码 0，blob 一致，无空白问题。
  - `python3.14 scripts/check-docs.py`：退出码 0（仅文档结构检查，不代表语义通过或完成门禁）。
  - `bash scripts/check-topic-docs.sh helper-resident-service`：退出码 0。
  - 测试目标目录核对（`apps/macos/AgentDeckAppTests`、`apps/macos/AgentDeckTests`、`apps/macos/AgentDeckWidgetTests`）：退出码 0，全部存在。
  - 全文残留关键字检索：`tasks.md` 零残留命中。
- **未覆盖范围**：只读复评未运行 `scripts/test-resident-xcode.sh`、`scripts/test-resident.sh` 或任何 Go/Xcode 测试套件，未构建或启动 App，未触碰真实状态目录或 App Group，未写 Beads 或 CEv1；不重新评审 Round 3 已通过且未改动的内容；不验收系统辅助功能与 Tab 键盘导航。

#### 上轮发现处置

Round 3 已 `PASS` 且无遗留开放发现；本次针对引入 Sparkle 2 的修订（文档矩阵、共享文件说明及任务 8、9、11）完整自洽，无新发现。

## Round 5 — 2026-12-24

### 📋 文档评审

📊 综合评分：10/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 📝 总结

- Reviewed state：分支 `t3/helper-resident-service-design`，HEAD `eee8a3343c84dd7d289779ac25ab0f16b75b3196`，`docs/topics/helper-resident-service/tasks.md` blob `564b1be7f917f6dd9e8c9700cec8a883dcf7b865`。
- 起因。同步与 `quota-stability` 的共享文件写入顺序，只改任务 6 一行。此前各轮通过的其余内容未改。
- 评审者与方法。执笔为 Claude `claude-opus-5-6`，`low`。评审为 OpenCode `openai/gpt-6.2-sol`，`low`，独立冷会话，与执笔不同 harness。只读核对差异、同文件其余排号或顺序说法，以及 Go 与 Swift 当前的核心版本号。
- 核对结论。三个交接文件均存在。先由 `quota-stability` 任务 12 在现有锁上完成接线，再由本专题任务 6 调整权限和锁粒度，并保留对方的回归用例。改动符合主控裁定，本专题不占迁移号。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh helper-resident-service`、`git diff --check` 均退出 0。未运行产品测试。
- 范围限制。评审时 `quota-stability` 的 `tasks.md` 仍写着相反顺序，由该专题任务 4 和 12 的本轮改动同步。同步前两份文档互相等待，任务 6 不得开工。
