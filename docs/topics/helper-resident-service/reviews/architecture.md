---
status: active
topic: helper-resident-service
subject: architecture.md
---

# architecture.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6.0/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`HRS-R1-F1` [P1] — D4 建议数值与 2026-12-19 真实用户「先测基线再定数值」决定冲突**
  - **位置**：`docs/topics/helper-resident-service/architecture.md:7, 72`
  - **说明**：`architecture.md:72` 将空闲 CPU 增量 ≤0.2 个百分点、RSS 增量 ≤32 MiB、启动数与中位延迟各降 ≥10% 等数值作为 D4 推荐门槛，与真实用户 2026-12-19「采样前不定数值，待 T2 与 I3 基线实测回报后再定」的决定冲突；须将数值降格为候选指标参考并改写为基线后由用户定值的两步流程。完整风险、依据与修复见[需求记录](requirements.md)。
  - 处置：OPEN

- **`HRS-R1-F2` [P1] — 常驻 Go 子进程未处理进程全局 SQLite 读连接池（`processReadPools`）滞留与所有权会话释出顺序**
  - **位置**：`docs/topics/helper-resident-service/architecture.md:11, 23, 26, 32`
  - **风险**：架构要求「不跨请求复用已批准身份、连接或数据」「取消立刻隔离回调，关闭事务及句柄再确认」「空闲子进程只阻塞读管道，零 Store、事务、计时探测、扫描或状态锁」（`tasks.md:43` 亦要求验证「句柄清零」）。但现行 Go 存储层中，`store.OpenReadOnly`、`store.OpenSessionsReadOnly` 与 `store.OpenServingGenerationReader` 均通过 `acquireReadOnlySQL` 使用进程全局缓存 `processReadPools`（`db.SetMaxIdleConns(1)`）；单次请求调用 `core.Close()` / `reader.Close()` 仅把引用计数 `entry.users` 减为 0，不会关闭底层 `*sql.DB` 及 `agentdeck.sqlite3`/`sessions.sqlite3`（含 WAL/SHM）文件描述符，除非显式调用 `store.CloseReadPools()`。同时，`platform.GuardStateRoot` 会在进程内长期持有 `stateOwnership.lock`，归属复查失败或退出时若未先 `store.CloseReadPools()` 再 `platform.ReleaseStateOwnership()`，既违背空闲零句柄承诺、会在维护/`backup restore`/重建替换数据库文件时滞留旧 inode，也违反 `ReleaseStateOwnership` 要求「所有数据库池先关闭」的前置契约。
  - **依据**：`internal/store/read_pool.go:35-177, 205-225`；`internal/store/serving_generation.go:163, 196`；`internal/store/antigravity_proof.go:208`；`internal/platform/state_ownership.go:71-147`。
  - **建议修复**：在 `architecture.md` 明确常驻子进程每次请求完成或取消确认前必须排空/关闭读连接池（调用 `store.CloseReadPools()` 或为常驻模式提供非池化只读打开），使空闲态 SQLite FD 真正归零；并明确归属失效、协议错误、`stop`/EOF 的退场顺序为「取消在途查询 → 等待查询退出并 `store.CloseReadPools()` → `platform.ReleaseStateOwnership()` → 退出进程」。
  - 处置：OPEN

- **`HRS-R1-F3` [P1] — 重叠顶栏按钮直发原 helper 实际会阻塞排队并触发重复探测**
  - **位置**：`docs/topics/helper-resident-service/architecture.md:38, 48`（联动影响 `docs/topics/helper-resident-service/tasks.md:55`）
  - **风险**：`architecture.md:38, 48` 要求「禁止先排队待空闲再将冲突请求变成一次新探测」「若 Swift 单飞会遮住按钮，立即把该动作送原 helper 做非阻塞准入，在途时返回忙且不启动第二次探测」。但现行 Go 端 `desktopManualQuotaRefreshes` 与 `quotaProbeInFlight` 均只是单进程内 `sync.Map`，跨进程竞争依赖 `store.AcquireQuotaRefreshLockBefore(ctx, root.Root(), cutoff)`，会**阻塞等待直到 `cutoff`（最多约 45–50 秒）**，并非非阻塞。当周期性 `desktop quota-refresh` 在途持锁时，若 Swift 另起有限 helper 跑 `desktop quota-refresh --manual`，后者会等前次探测释锁后立即获锁并**再发一次 `agy usage --json` 与 `claude -p /usage`**，造成重复探测，违背 A7–A9「合并不得提升权限或重复探测。在途 Antigravity 查询期间，计划读取跳过，人工请求返回忙碌」。此外，`EmbeddedHelperRunner.swift:3403-3410` 现状也是等待前一个 `active.task.value` 后递归重跑 `.explicitManual`，且 `tasks.md:55` 将需适配的 Go 文件误写为 `cmd/agentdeck/desktop.go`（实际在 `cmd/agentdeck/quota.go`）。
  - **依据**：`cmd/agentdeck/quota.go:518, 530-586`；`internal/quota/scheduler.go:94-111`；`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:3401-3410`；`docs/topics/v0-11-0-contract/tasks.md:76-82`。
  - **建议修复**：在 `architecture.md` 明确进程内与跨进程在途冲突的非阻塞准入机制（App 内已有在途额度操作时按客户端直接返回忙且不入队重跑；跨进程需在 `cmd/agentdeck/quota.go` 明确零等待/非阻塞尝试获取 `quota-refresh.lock` 或按既有 `ErrQuotaDeliveryBusy` / `ErrStateBusy` 返回忙的准入路径，避免等锁后二次探测）；同步将 `tasks.md:55` 的 Go 文件路径更正为 `cmd/agentdeck/quota.go`（及受影响的 `internal/quota`）。
  - 处置：OPEN

- **`HRS-R1-F4` [P1] — 「进程交接协议」遗漏多项 T6 依赖前提，且未覆盖现行 `AgentDeckApp.swift` 退出顺序倒置与异步排空约束**
  - **位置**：`docs/topics/helper-resident-service/architecture.md:52-60`
  - **风险**：逐项核对 T6 对本协议的假设与现行代码，存在六处实质缺口，尚不可被 T6 直接引用：
    1. **缺少交接期维护保持**：未定义交接期间如何阻止 App、CLI 及现行 `SMAppService` 登录项（开机启动）重新拉起常驻进程或重入。
    2. **替换期终端 CLI 语义缺失且现行代码存在静默回退 `~/.agentdeck-dev` 风险**：`architecture.md:58` 仅写「不得阻断无关 CLI 查询」，未区分隔离根 CLI 与真实状态根 CLI，也未约定替换期间终端访问真实状态的 CLI 必须得到 `ownership_busy` 或 `owner_running` 且不得静默改用 `~/.agentdeck-dev`。现行 `internal/installation/state.go:24-43` 先调 `ResolveInstallationForState()` 检查 `os.Lstat(receipt.Executable)`，未命中即直接选 `.agentdeck-dev` 而不检查 `ownership.lock`，若替换窗口中旧路径短暂消失或回执未同步，终端 CLI 会静默改用开发状态目录。
    3. **常驻子进程的共享所有权会话与排他锁最终判据不明确**：`architecture.md:57` 仅提 App 关闭 ownership session，未明确常驻 Go 子进程经 `platform.GuardStateRoot` 同样以 `LOCK_SH` 持有 `ownership.lock`，未明确 T6 取得 `ownership.lock` `LOCK_EX` 为「无写入者/无真实状态会话」的最终判据，也未说明崩溃后内核自动释放 `flock` 不留阻碍排他锁的残留（前提是无孤儿继承锁或管道写端 FD）。
    4. **未要求单调时钟**：2 秒、5 秒、60 秒超时（L56、L58）未指定使用单调时钟（`ContinuousClock` / Go monotonic clock），易受校时或睡眠唤醒影响。
    5. **未显式声明 Widget 与持久项边界**：交接协议节未写明「Widget 扩展不持有所有权会话（不占 `ownership.lock`）」及「T4 不安装引用旧 helper 路径的持久项」。
    6. **未处理现行 App 退出路径的顺序倒置与主线程死锁风险**：现行 `apps/macos/AgentDeckApp/AgentDeckApp.swift:482-498` 的 `applicationWillTerminate` 第一行即调用 `helperRunner.closeOwnershipSession()`（早于 `stopAppWork()`、`telemetrySettings.stop()` 与原子写结束），违背 L57 顺序；且 `applicationWillTerminate` 同步跑在 `@MainActor`，阻塞等待 `@MainActor` 回调或 `WidgetSnapshotPublisher` 原子写会导致主线程死锁，且不拦截 `SIGTERM`。
  - **依据**：`docs/topics/helper-resident-service/architecture.md:52-60`；`apps/macos/AgentDeckApp/AgentDeckApp.swift:482-498`；`internal/platform/ownership_lock.go:44-87`；`internal/platform/state_ownership.go:95-147`；`internal/installation/state.go:24-43`；`internal/installation/installation.go:75-83`；`apps/macos/AgentDeckWidget/AgentDeckWidgets.swift:1-80`。
  - **建议修复**：补全 `architecture.md`「进程交接协议」：明确有限时（全部按单调时钟计，超时走回退并释放已取锁）的「收敛并退出」触发与完成信号（含 AppKit `applicationShouldTerminate` `.terminateLater` + `SIGTERM` 路由及修正 `closeOwnershipSession()` 后置顺序）；明确 App 与常驻子进程均以 `LOCK_SH` 持 `ownership.lock`、Widget 不持所有权会话、T6 取得 `ownership.lock` `LOCK_EX` 为无写入者最终判据、崩溃后 `flock` 自动释放无残留；补充交接期维护保持以防 App/CLI/`SMAppService` 登录项重拉常驻进程，且不安装引用旧路径的持久项；明确区分隔离根 CLI 与真实状态根 CLI，确保替换窗口真实状态 CLI 返回 `ownership_busy`/`owner_running` 而绝不静默回退 `~/.agentdeck-dev`（并标明与 T6 协调替换序或状态选择守卫）。
  - 处置：OPEN

- **`HRS-R1-F6` [P2] — 对 `ReadOrBootstrapServingSnapshot` / `prepareServingSnapshot` 现状事实陈述失实**
  - **位置**：`docs/topics/helper-resident-service/architecture.md:12, 26`
  - **风险**：`architecture.md:12` 称 `wire v2 调 ReadOrBootstrapServingSnapshot，可引导；prepareServingSnapshot 持发布锁写临时文件并 Renameat`，并据此在 L26 写出「涉及可能写入的 miss 后禁止自动重放」。经逐行核实，`ReadOrBootstrapServingSnapshot`（`internal/desktop/serving_cache.go:169-203`）的两条回退分支均以 `persist = false` 调用 `prepareServingSnapshot(ctx, request, ..., false)`，从不获取 `serving-snapshot.lock`，也不写临时文件或 `Renameat`；只有 `PublishServingSnapshot`（L163，由 `scanruntime` 调用）传 `persist = true`。误判现状会让后续实现与评审混淆 `desktop snapshot --wire-version 2` 的写入边界。
  - **依据**：`cmd/agentdeck/desktop.go:100-108`；`internal/desktop/serving_cache.go:163-220, 289-320`。
  - **建议修复**：更正 `architecture.md:12` 为：`ReadOrBootstrapServingSnapshot` 在未命中时以 `persist=false` 调 `prepareServingSnapshot` 做内存回退构建（不持发布锁也不写文件），真正持 `serving-snapshot.lock` 写临时文件并 `Renameat` 的是 `PublishServingSnapshot`（`persist=true`）；常驻快路径仅抽「已验证命中分支 + 显式 miss」的理由改述为隔离 `Build`/`BuildToday`/`doctor` 全量重建成本与后续 T2 引导演进，并同步修订 L26「涉及可能写入的 miss」措辞。
  - 处置：OPEN

- **`HRS-R1-F7` [P2] — 刷新权限表未明确「顶栏按钮的普通 AppKit action（含键盘触发）」走 `--legacy-manual`**
  - **位置**：`docs/topics/helper-resident-service/architecture.md:40-46`
  - **风险**：现行实现中 `StableRefreshNSButton` 仅在左键指针点击（`mouseDown`）或 VoiceOver（`accessibilityPerformPress()`）时走 `refreshFromButton()`（`--manual`）；普通 AppKit `activate(_:)`（含按钮获键盘焦点后按空格/回车触发，或 `performClick`）走 `model.refresh()` -> `--legacy-manual`（Antigravity 仅读本地）。现表第 2 行只写「⌘R、切换及其他旧手动」，第 3 行写「指针或 VoiceOver 激活顶栏按钮」，未明示「顶栏按钮的普通 AppKit action（含键盘触发）」归属第 2 行，存在实现时误给键盘触发提权或漏测该分支的风险。
  - **依据**：`apps/macos/AgentDeckApp/MenuBarSurfaceView.swift:948-975`；`apps/macos/AgentDeckApp/MenuBarViewModel.swift:2012-2029`；`docs/specs/cli-manual.md:1360-1365, 1584-1587`；`docs/specs/cli-design.md:3344-3351`。
  - **建议修复**：在 `architecture.md:44` 第 2 行显式列出「⌘R、Provider 切换、顶栏刷新按钮的普通 AppKit action（含键盘焦点触发）及其他旧手动」，并要求任务 6 对照测试按钮的指针/VoiceOver 激活与普通 AppKit/键盘激活两条路径。
  - 处置：OPEN

- **`HRS-R1-F8` [P2] — 匿名管道 Swift 父端 `FD_CLOEXEC` 与子端副本关闭契约未落笔**
  - **位置**：`docs/topics/helper-resident-service/architecture.md:21`
  - **说明**：`architecture.md:21` 仅笼统要求「其他子进程不得继承写端」，未明确 Swift 父端创建管道时必须设置 `FD_CLOEXEC`（或 `posix_spawn` `POSIX_SPAWN_CLOEXEC_DEFAULT`）并在子进程启动后立即关闭子端副本，以免并发拉起的兄弟子进程继承写端导致 App 退出/崩溃后常驻子进程收不到 EOF。完整风险、依据与任务层修复见[任务记录](tasks.md)。
  - 处置：OPEN

- **`HRS-R1-F9` [P2] — 稳定契约变更提案漏列 `cli-design.md` 中直接受影响的既有条文**
  - **位置**：`docs/topics/helper-resident-service/architecture.md:76`
  - **风险**：提案列出了 `cli-design.md` 的 `Non-Goals`、`Standing principles`、`Foreground Watch` 与桌面 `Boundary`，但漏列两处直接相关条文：（1）`### Serving Publications and Optional Telemetry`（`docs/specs/cli-design.md:1903`）明文规定 `The default engine remains finite.`；（2）`### Desktop Application` -> `Ownership and state path`（`docs/specs/cli-design.md:3315-3325`）未覆盖常驻只读子进程同样以共享方式持有所有权会话并逐次校验根。若收口时未同步修订，稳定契约内部将残留矛盾条文；同时 `cli-manual.md` 未具体点名受影响小节。
  - **依据**：`docs/specs/cli-design.md:59, 156, 1903, 3236, 3315-3325, 4086`；`docs/specs/cli-manual.md:52-127, 1523-1597`。
  - **建议修复**：在 `architecture.md:76` 增补 `cli-design.md` 的 `Serving Publications and Optional Telemetry`（限定默认写引擎与 CLI 仍有限，仅 App 私有只读子进程可复用）与 `Desktop Application -> Ownership and state path`，并具体列出 `cli-manual.md` 的 `安装身份与状态目录` 与 `桌面应用（边界、退出）`。
  - 处置：OPEN

#### 🟡 建议改进

- **`HRS-R1-F10` [P3] — 以集成检查禁止的旧符号名 `DesktopRefreshScheduler` 指代事件源模块**
  - **位置**：`docs/topics/helper-resident-service/architecture.md:30`
  - **风险**：`DesktopRefreshScheduler` 仅保留为文件名（`DesktopRefreshScheduler.swift`），该符号名已被删除且由 `scripts/check-desktop-refresh-integration.sh:23` 明文禁止（出现即检查失败）。直接写「`DesktopRefreshScheduler 仍是事件来源`」易误导实施者重新引入违禁标识符。
  - **依据**：`apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift:52, 336, 407, 466`；`scripts/check-desktop-refresh-integration.sh:23`。
  - **建议修复**：改写为 `DesktopRefreshScheduler.swift` 中的 `DesktopSourceChangeMonitor`、`ClaudeQuotaFileWatcher`、`DesktopAutomaticUpdates`、`DesktopRefreshPeriodicDriver` 仍是事件来源，`EmbeddedHelperRunner.swift` 的 `DesktopRefreshCoordinator` 唯一安排 App 工作。
  - 处置：OPEN

#### 🟢 优点

- **锁与扫描运行时现状分析准确**：准确核实 `internal/scanruntime/scanruntime.go:480-510, 697, 1952-1974`（`Serve` 在 `net.ListenUnix` 前持 `scan.lock` 至返回才释放、`accept` 校验 `StateID`/`Home`/`Scope`/`AppOwned`、`WithMaintenance`/`AcquireMaintenance` 共用 `scan.lock` 屏障）、`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:1196-1206`（终态后最多 2 秒有界等待 `scan.lock` 释放）、`internal/store/store.go:1128-1152`（`state.lock` 与 `scan.lock` 分离）及 `internal/store/antigravity_proof.go:484-485, 580-591`（证明轮绑定 `scan.lock` 令牌，在 `scan.lock` 下、`state.lock` 外保留，写完关闭）。
- **只读进程边界与白名单选择合理**：不把 `Serve` 改成长驻写服务，避免长期阻挡维护或产生双写；核实 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:201-368, 629-641, 864-964` 每次建 `Process` 并先查受保护根、`internal/desktop/session_scope.go:147-270` 为纯只读且整批锁代际、`internal/desktop/serving_cache.go:177-198, 356-472` 命中后需重投影订阅与 `refreshLockHealth`，确实不能仅凭文件存在或裸 `ReadServingSnapshot` 返回。
- **T2 与 I3 假设清单结构清晰**：`T2-L`、`T2-C`、`T2-P` 与 `I3` 的接口与实测前提分项清楚，且不越界定义 T5 外观或 T7 账号规则。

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
  - 只读代码检索（`rg` / 文件读取核对 `cmd/agentdeck`、`internal/desktop`、`internal/scanruntime`、`internal/store`、`internal/quota`、`internal/platform`、`internal/installation`、`apps/macos`、`docs/specs`）：均退出码 `0`。
- **未覆盖范围**：按只读设计评审预算未运行 Go/Swift/Xcode 测试套件、未编译、未启动 App、未访问真实 `~/.agentdeck`；未核查 T2、I3、T6 独立工作树内尚未合入基线的草稿；不涉及系统辅助功能验收。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`HRS-R2-F1` [P2] — 按钮准入未定义「在途本地重验」的处理，常见情形下用户的显式刷新会被判忙丢弃**
  - **位置**：`docs/topics/helper-resident-service/architecture.md:48, 55, 61, 63`（联动 `docs/topics/helper-resident-service/tasks.md:84`）
  - **风险**：修订稿把按钮准入改为「动作进入协调器时立即判定，已在途的客户端计划跳过、人工返回忙……不入队」（`architecture.md:61`），跨进程改为零等待试取全根 `quota-refresh.lock`，冲突时「人工按原 ErrStateBusy 返回」（`architecture.md:63`）。但设计没有区分「在途查询」与「在途但零主动查询的本地重验」：
    1. App 内：`~/.claude.json` 变化即触发 `requestLocalQuotaRefresh()`（`apps/macos/AgentDeckApp/AgentDeckApp.swift:603-606`），Claude 使用期间这类 `--local-only` 操作很频繁。现行代码在活动操作为 `localOnly` 时让后到请求先等本地完成再执行（`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:3408-3409`）。新规则下，若把在途本地重验算作「在途」，按钮直接返回忙；若立即放行，按钮的 helper 又会撞上本 App 本地重验持有的锁，因为 `collectDesktopQuotaRefresh` 对包括 `TriggerLocalOnly` 在内的所有触发都先取 `quota-refresh.lock`（`cmd/agentdeck/quota.go:568-585, 599`），零等待试取必然失败并返回 `ErrStateBusy`；若先等本地完成，又与「禁止先排队待空闲」（`architecture.md:48`）的字面要求冲突。三条路径里只有最后一条符合契约，但文档没有选定它。
    2. 跨进程：`quota statusline` 控制命令（`cmd/agentdeck/quota_statusline_control.go:71`）和 `quota sample`（`internal/quota/sample.go:131`）也持有同一把锁，其中部分路径不执行任何探测（例如 Antigravity 测量「从不执行命令」，见 `docs/specs/cli-manual.md:1416`）。零等待试取会把这些非探测持锁也判为忙。
    现行契约只在「已有查询在途时人工请求为 busy」（`docs/specs/cli-manual.md:1380`；版本契约 A7–A9「在途 Antigravity 查询期间……人工请求返回忙碌」，`docs/topics/v0-11-0-contract/tasks.md:82`），没有授权在无探测在途时丢弃用户的显式请求。任务 6 的排列只覆盖「周期、旧手动、按钮」（`tasks.md:84`），不含本地重验，测试也发现不了这个问题。
  - **依据**：见上列文件与行号。
  - **建议修复**：在 `architecture.md` 刷新权限一节明确「在途」只指对该客户端的主动探测；App 内在途本地重验与按钮的关系写成确定规则（例如按钮在已在途的本地重验完成后、在同一次准入中继续，期间不另行入队，也不产生额外探测），并说明跨进程零等待试取遇到非探测持锁者时如何处理：要么收窄本地/非探测路径的持锁范围，要么在稳定契约变更提案中如实列出「任何持锁即判忙」这一扩大的忙语义，交用户决定。任务 6 增加「本地重验在途 + 按钮」「非探测进程持锁 + 按钮」两组排列，断言按钮不会在无探测在途时被判忙，或者行为符合获批的扩大语义。
  - 处置：OPEN

- **`HRS-R2-F2` [P2] — 交接协议的异步退出缺少可验证的完成信号载体，时限也与 T6 的等待窗口不对齐**
  - **位置**：`docs/topics/helper-resident-service/architecture.md:73, 81`（联动 `docs/topics/helper-resident-service/tasks.md:92, 96`）
  - **风险**：H1 写「完成后回复 AppKit 并让 T6 根据该 id 的排空结果和实际退出判定」「丢失完成信号不得推定成功」（`architecture.md:73`），但没有定义排空结果写在哪里、由谁写、包含哪些结果类别，也没有规定 T6 在「进程已退出但未见排空结果」时应当中止还是回退。T6 的更新进程是 App 复制出来的独立进程组，App 随后自行退出（T6 草稿 `docs/topics/auto-update/architecture.md:360-361`，该工作树），因此 App 对 AppKit 的回复对它不可见。时限方面，H1 没有给出 App 侧排空的上限：要等有限调用、回调和原子写收尾，只有子进程有 2 秒/5 秒上限；H9 给出的「交接总限 60 秒」（`architecture.md:81`）与 T6 的「等待旧 App 进程结束，限时 30 秒」（T6 草稿 `docs/topics/auto-update/architecture.md:365-366`）没有对应关系。App 排空若超过 30 秒，T6 会按失败重拉旧 App，与 T4 认定的「仍在合法排空」相冲突。这样一来，T6 依赖的 H1 无法给出可测的通过或失败判据，任务 8、9 也无法据此写出确定的断言。
  - **依据**：`docs/topics/helper-resident-service/architecture.md:73, 75, 81`；T6 草稿 `docs/topics/auto-update/architecture.md:360-368, 424`。
  - **建议修复**：在 H1/H3 中指定排空结果的载体，例如在 H3 的交接锁保护下写入保持记录的同一 id 条目，取值至少区分「已排空」「排空超时」「被拒」；给出 App 侧排空上限（按单调时钟，且明确小于或等于 T6 的等待窗口），或把 T6 的等待窗口写为由 T4 提供的参数；写明「已退出但无排空结果」一律视为未排空并中止替换。任务 8、9 增加相应断言：结果条目存在且与 id、构建匹配，超时路径可观测。
  - 处置：OPEN

#### 🟡 建议改进

无

#### 🟢 优点

- **现状陈述已与源码逐行一致**：`AgentDeckApp.swift:541-546` 的退出顺序（先 `closeOwnershipSession`）、`EmbeddedHelperRunner.swift:3400-3414` 的等待分支、`cmd/agentdeck/quota.go:520-582` 与 `internal/quota/scheduler.go:94-111` 的进程内单飞、`store.AcquireQuotaRefreshLock`（`internal/store/store.go:1194-1196`，`timeout=0` 即一次试取，已有 `quota_statusline_control.go:71` 先例）、`serving_cache.go:169-226` 的 `persist` 分支、`read_pool.go` 与 `serving_generation.go:163, 196` 的池化读取、`state_ownership.go:142-149`、`ownership_lock.go:44-87` 的 `LOCK_SH`/`LOCK_EX`、`installation/state.go:24-43` 与 `installation.go:75-83`，均已逐项核实无误。
- **逐请求资源归还顺序成立**：`architecture.md:34-36` 要求停派生、等协程、关句柄、`CloseReadPools()`、确认两库及 WAL/SHM FD 清零后才发终态，清理失败使会话失效；退场时先封闭入口、排空，再 `ReleaseStateOwnership()`，清理不可证则退出，由内核释放 flock。按 `read_pool.go` 的「活跃租约退役后释放时关闭」语义，崩溃、超时强杀和取消三种路径都不会留下持有 FD 的孤儿，也不会提前解锁。
- **父端 FD 隔离已写全**：`architecture.md:25` 规定 `POSIX_SPAWN_CLOEXEC_DEFAULT`、创建即设 `FD_CLOEXEC`、无法原子设置时串行保护、spawn 后立即关闭子端副本，且兄弟进程不得继承写端或所有权 FD。
- **只读与非安装隔离成立**：白名单只含 session-scope 和 serving 的已验证命中分支，需要内存构建时返回 miss，交有限命令处理（`architecture.md:29`）。命中分支的 `refreshLockHealth` 与 `GuardStateRoot` 内的 `bindSourceDevice(…, false)` 均不写入；隔离构建不持安装锁，禁止回退真实根（`architecture.md:27`）。
- **H1–H10 与 T6 假设逐项对应**：H2（LOCK_EX 为最终判据）、H3（维护保持与登录项重入）、H4（选根前守卫，禁止落到 `~/.agentdeck-dev`）、H6（flock 无残留）、H8、H9（单调时钟）与 T6 草稿 `auto-update/architecture.md:424-433` 一致；H10 如实写出 T4 无法保证注册保持，改由 T6 核验，属于对假设的明示修订。维护顺序与 T2 草稿 `incremental-ingest/architecture.md:85-87` 的意向锁协议一致。
- **契约变更提案已列全且不超出 D3**：补入 `Serving Publications and Optional Telemetry`（`docs/specs/cli-design.md:1902`）、`Ownership and state path`（`docs/specs/cli-design.md:3315-3324`）、第 16 条与手册的「安装身份与状态目录」「桌面应用」及遥测章节（`docs/specs/cli-manual.md:52, 1523, 1542`），只允许 App 通过继承管道托管从属只读进程，CLI 守护化禁令、watch 前台和无监听均保留。

#### 📝 总结

- **评审者与方法**：独立冷上下文复评 Worker，Claude Code `claude-opus-5-5`，未参与起草或修复。逐条对照第 1 轮记录 `docs/topics/helper-resident-service/reviews/architecture.md` 读修订稿；对作者修订过的每条事实陈述回到源码逐行核对；对新增设计从崩溃、超时、取消、本地重验并发、跨进程持锁和异步退出几个方向构造反例；把 H1–H10 与 T6 草稿对照，维护协议与 T2 草稿对照，按钮分流与 T5 草稿对照。
- **Reviewed state**：
  - 分支：`t3/helper-resident-service-design`，基线 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`
  - `docs/topics/helper-resident-service/requirements.md`：`05efd7d85518cd654ba15f8f6e4eda5b7574544b`
  - `docs/topics/helper-resident-service/architecture.md`：`98bcb1c845d11671af20504baabb10a198574cef`
  - `docs/topics/helper-resident-service/tasks.md`：`8507deb8b98abde9aed428bb8cfb3cc914d897a8`
- **证据命令与退出码**：
  - `git hash-object`（三份草稿）：退出码 0，与派发 blob 一致。
  - 只读源码核对（`sed -n`/`rg`，涉及 `apps/macos/AgentDeckApp/AgentDeckApp.swift`、`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift`、`apps/macos/AgentDeckApp/MenuBarSurfaceView.swift`、`cmd/agentdeck/{quota,quota_statusline_control,desktop}.go`、`internal/quota/{scheduler,sample}.go`、`internal/store/{store,read_pool,serving_generation}.go`、`internal/desktop/{serving_cache,desktop}.go`、`internal/platform/{state_ownership,ownership_lock,source_device}.go`、`internal/installation/{state,installation}.go`、`scripts/check-desktop-refresh-integration.sh`、`docs/specs/cli-design.md`、`docs/specs/cli-manual.md`）：均退出码 0。
  - 相邻草稿只读核对（T6 `auto-update/architecture.md`、T2 `incremental-ingest/architecture.md`、T5 `menubar-popover-simplification/{architecture,tasks}.md`）：退出码 0。
  - `python3 scripts/check-docs.py`：退出码 0（仅结构检查）。
- **未覆盖范围**：未运行测试套件、未构建或启动 App、未读写真实 `~/.agentdeck` 或真实 App Group；I3 草稿未逐行核对，本稿对 I3 只有假设清单；T6、T2、T5 草稿仍在修订，接口对照以当前快照为准；未读 Beads 原评论。

#### 上轮发现处置

- `HRS-R1-F1`：CLOSED。`architecture.md:93-95` 已删除全部候选数值，改为先测基线、主控报告、用户定阈值，未填时不得判达标或默认切换。完整处置见[需求记录](requirements.md)。
- `HRS-R1-F2`：CLOSED。`architecture.md:34-36` 写明逐请求停工、等协程、关句柄、`store.CloseReadPools()`、确认两库及 WAL/SHM FD 清零后才发终态；退场顺序为封闭入口、取消、排空、`platform.ReleaseStateOwnership()`、退出。引用的 `read_pool.go:37, 156-168, 197-221`、`serving_generation.go:163, 196`、`state_ownership.go:142-144` 已核实。
- `HRS-R1-F3`：CLOSED。`architecture.md:61-63` 改为 App 内立即判定不入队，跨进程用 `store.AcquireQuotaRefreshLock(ctx, root.Root(), 0)` 一次试取，冲突不记尝试、不等待解锁后再探测；任务路径已改为 `cmd/agentdeck/quota.go`。修订后暴露的本地重验与非探测持锁问题另列为 `HRS-R2-F1`。
- `HRS-R1-F4`：CLOSED。六处缺口均已补上：H3 维护保持（含 SMAppService 登录启动）；H4 选根前守卫与禁止回退 `~/.agentdeck-dev`；H2/H6 的 LOCK_SH 持有、LOCK_EX 最终判据和 flock 无残留；H9 单调时钟；H8/H10 的持久项与 Widget 边界；H1 改为 `applicationShouldTerminate` 返回 `.terminateLater`、SIGTERM 汇入同一异步任务、`closeOwnershipSession` 后置（现状 `AgentDeckApp.swift:541-546` 已核实）。异步退出的信号载体与时限对齐另列为 `HRS-R2-F2`。
- `HRS-R1-F6`：CLOSED。`architecture.md:16` 已更正为内存构建两分支 `(false,false)`、`(true,false)`，且只有 `PublishServingSnapshot` 传 `persist=true` 持锁写临时文件并 `Renameat`，与 `serving_cache.go:169-226, 312, 577` 一致。`architecture.md:29` 的 miss 措辞同步修订。
- `HRS-R1-F7`：CLOSED。`architecture.md:53` 第 2 行显式列出「顶栏普通 AppKit action（含键盘激活、performClick）」走 `--legacy-manual`，与 `MenuBarSurfaceView.swift:948-975` 及 T5 草稿一致；任务 6 已要求分别测试两条路径。
- `HRS-R1-F8`：CLOSED。`architecture.md:25` 写明父端 `POSIX_SPAWN_CLOEXEC_DEFAULT`/`FD_CLOEXEC` 与关闭子端副本的契约。任务层处置见[任务记录](tasks.md)。
- `HRS-R1-F9`：CLOSED。`architecture.md:101-103` 补入 `Serving Publications and Optional Telemetry`、`Ownership and state path`、第 16 条，以及手册的具体小节（含遥测章节 `cli-manual.md:1523`「不启用独立常驻引擎」所在部分）。
- `HRS-R1-F10`：CLOSED。`architecture.md:40` 改为以文件名 `DesktopRefreshScheduler.swift` 加具体类型名表述；`scripts/check-desktop-refresh-integration.sh:22` 只扫描 App/Shared 源码中的 `DesktopRefreshScheduler\b` 符号，不受影响。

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

- **按端查询标记与现有锁路径核对严谨**：核对全部非测试生产路径后，持有 `quota-refresh.lock` 的仅有 `cmd/agentdeck/quota.go:577`、`cmd/agentdeck/quota_statusline_control.go:71` 与 `internal/quota/sample.go:131`。`docs/topics/helper-resident-service/architecture.md:59-66` 准确区分不探测的持锁路径（`.claude.json` 本地重验、`--local-only`、statusline 控制、未到期周期、采样取消/重放及 `internal/quota/antigravity_sample.go:14` 的 Antigravity 采样）与真实外部探测（`internal/quota/antigravity_refresh.go:217` 的能力检查/主调用/获准附加调用、`internal/quota/refresh_schedule.go:228-460` 的 Codex/Claude 外部探测及 `internal/quota/sample.go:180` 的 Codex/Claude 采样 probe）。
- **锁序无死锁且崩溃自愈**：查询方先持 `quota-refresh.lock`、通过门禁后再取按物理根和客户端划分的私有 `flock` 独占标记，并在子进程回收后释放；检查方在进入根锁等待前及等待轮询中以独立描述符非阻塞试取 `LOCK_SH` 并立即释放，绝不持标记等待根锁或执行 I/O，消除了反向持锁死锁与跨客户端误吞；进程崩溃由内核释放 `flock`，杜绝残留恒真标记；获锁后重核设置、身份、到期、取消与同周期已完成结果，兜底了短探测竞态，避免重复探测或丢弃按钮。
- **H1/H9 跨进程交接载体与时限模型自洽**：`architecture.md:87-99` 采用旧 App 与独立更新进程专属的一对匿名单向管道（遵守 `FD_CLOEXEC` 与子端关闭规则），结果管道由 App 单一写入最多 4 KiB 的单条 JSON 行（`drained`/`refused`/`timed_out`），写后关端；T6 在退出先到时读尽缓冲，缺失、截断、重复、错代、超时、拒绝或无帧 EOF 一律中止且不得以进程消失或取得 `LOCK_EX` 放行。
- **统一单调时钟与阶段预算严格闭合**：全流程使用同一启动代 macOS `mach_continuous_time` 换算持续时间（包含睡眠，唤醒先检截止，不传进程私有时钟，不逐阶段重置 `t0`）。只读子进程 2 秒/5 秒回收计入 App 25 秒排空，T6 30 秒内确认有效 `drained` 与实际退出（5 秒收尾余量），随后最多 5 秒且不越 `t0 + 35` 秒取得 `ownership.lock` `LOCK_EX`（对齐 `internal/platform/ownership_lock.go:15` 的 5 秒等待与 T6 交接时限），H3 保持转交受锁替换阶段，新版 60 秒确认另计。
- **前两轮结论与相邻专题接口未回退**：第 1 轮已关闭的 `HRS-R1-F1` 至 `F4`、`F6` 至 `F10` 均保持完整，包括 `store.CloseReadPools()` 与 `platform.ReleaseStateOwnership()` 退场顺序、父端 `POSIX_SPAWN_CLOEXEC_DEFAULT`/`FD_CLOEXEC`、普通 AppKit action 走 `--legacy-manual`、维护意向锁与 T2 草稿 `docs/topics/incremental-ingest/architecture.md:85-87` 对齐、稳定契约变更范围及无 D4 预设数值。

#### 📝 总结

- **评审者与方法**：独立冷上下文复评 Worker（Antigravity harness，Gemini 4 Neon，High 档位），未参与起草与修复。逐条复核 `HRS-R2-F1` 与 `HRS-R2-F2` 修订内容，对照仓库源码核实全部 `quota-refresh.lock` 持锁者、真实探测路径、锁顺序、并发与崩溃语义，核对 H1/H9 匿名管道、单调时钟、睡眠唤醒与阶段时限的闭合性，并与版本契约、T2 草稿及 T6 约定接口对齐。
- **Reviewed state**：
  - 分支：`t3/helper-resident-service-design`，基线 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`
  - `docs/topics/helper-resident-service/requirements.md`：`05efd7d85518cd654ba15f8f6e4eda5b7574544b`
  - `docs/topics/helper-resident-service/architecture.md`：`8915015aec072b4e519ff00934c92e0480bfc7e1`
  - `docs/topics/helper-resident-service/tasks.md`：`80c3f9c126d6f73ac2ca102594324fcc63346669`
- **证据命令与退出码**：
  - `git rev-parse`、`git hash-object`（三份草稿）、`git status --short`：退出码 0，blob 与派发一致。
  - `python3 scripts/check-docs.py`：退出码 0（仅结构检查）。
  - 源码只读检索与逐行核对（`rg` 及文件读取 `cmd/agentdeck/{quota,quota_statusline_control}.go`、`internal/quota/{scheduler,refresh_schedule,sample,antigravity_refresh,antigravity_sample}.go`、`internal/desktop/desktop.go`、`internal/store/store.go`、`internal/platform/{ownership_lock,state_ownership}.go`、`apps/macos/AgentDeckApp/AgentDeckApp.swift`、`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift`）：退出码 0。
  - 邻近文档与约束检索（版本契约、T2 架构草稿、T6 目录检索及三份草稿关键字检查）：退出码 0。
- **未覆盖范围**：按只读复评预算未运行测试套件、未编译或启动 App、未访问真实状态目录或 App Group；T6 架构草稿正按 T4 交接协议修订中，本轮仅核对 T4 输出给 T6 的协议与时限自洽性，不评审 T6 草稿本身；不验收系统辅助功能与 Tab 键盘导航。

#### 上轮发现处置

- `HRS-R2-F1`：CLOSED。`docs/topics/helper-resident-service/architecture.md:59-66` 已明确区分真实在途外部查询与非探测持锁者：App 按钮不向本地任务转交权限、不递归重跑、不启动第二个 manual，立即发起一次有限准入；新增按物理根和客户端划分的私有 `flock` 查询标记（查询方在通过门禁、发起外部查询前取独占，子进程回收后释放；检查方在等待根锁前及等待轮询中非阻塞试取共享锁并立即释放），非探测路径（本地重验、statusline 控制、未到期、采样重放、Antigravity 采样）不取标记，崩溃由内核释放；仅确认的同端在途查询固化排除该端，其余端独立继续，非探测持锁则按原 `AcquireQuotaRefreshLockBefore` 截止预算等待并在获锁后重核状态，超时走原资源超时路径且不误报查询在途。与源码 `cmd/agentdeck/quota.go:568-601`、`cmd/agentdeck/quota_statusline_control.go:71`、`internal/quota/sample.go:131-181`、`apps/macos/AgentDeckApp/AgentDeckApp.swift:603-606`、`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:3397-3428` 核对一致。
- `HRS-R2-F2`：CLOSED。`docs/topics/helper-resident-service/architecture.md:76, 84, 87-99` 已定义旧 App 与独立更新进程间的专属匿名单向管道对及单条有界 JSON 结果帧（最多 4 KiB，回显身份字段、`status` 取 `drained`/`refused`/`timed_out` 及相对 `t0` 的 `elapsed_ms`），明确写后关端、退出先到读尽缓冲，以及崩溃/强杀/截断/重复/错代/无帧 EOF/超时均按未排空中止并记录类别；统一使用同机同启动代 `mach_continuous_time` 起点 `t0`（含睡眠、唤醒先检截止、不重置），给出闭合时限（子进程 2/5 秒、App 25 秒、T6 等待有效结果与实际退出 30 秒、随后最多 5 秒且不越 `t0 + 35` 秒取 `LOCK_EX`、H3 保持转交受锁替换阶段、新版 60 秒确认另计），与 T6 交接时限对齐。

## Round 4 — 2026-12-20

### 📋 设计文档复评

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`HRS-R4-F1` [P2] — 撤销交接结果管道后，H1 与 H2 仍残留旧交接完成信号与 `ack` 表述**
  - **所属文档与位置**：`docs/topics/helper-resident-service/architecture.md:76–77`
  - **事实**：`docs/topics/helper-resident-service/architecture.md:74` 已明确「T4 与 T6 之间不设私有交接 id 或外部管道。沿用原条款编号，撤销 H3、H9」，并删除了原「完成后先按下述协议报告」及整节 4 KiB 结果管道。但同节第 76 行（H1 末尾）仍保留「已接受 CLI 义务继续，**丢失完成信号不得推定成功**。」；同时第 77 行（H2）仍保留「进程列表、**ack** 或 PID 消失均不足以证明独占」。
  - **为什么是问题**：第 76 行的「丢失完成信号不得推定成功」原为第 2–3 轮旧更新器结果管道（`drained`/`refused`/`timed_out` 完成信号）的约束（见 `docs/topics/helper-resident-service/reviews/architecture.md` Round 2 `HRS-R2-F2`）。撤销外部结果管道后，H1 不再向外部发送任何完成信号（对 AppKit 是进程内 `reply(toApplicationShouldTerminate:)`，Sparkle 2.11.0 仅由 `Sparkle/InstallerProgress/InstallerProgressAppController.m:319–355` 通过 KVO 监听宿主进程 `isTerminated`），保留该句与第 74 行「不设私有交接 id 或外部管道」自相矛盾，易误导实现者以为 H1 仍需维护某种跨进程完成信号（扫描终态在全文统一称为「成功终态」/`RoundTerminal`，并非 H1 的完成信号）。第 77 行 H2 的「`ack`」同理属于原交接协议残留，本文其余位置仅在第 28 行将 `ack` 定义为常驻读通道的 `hello/ack`，AgentDeck 自有安装器并不存在退出 `ack` 协议。
  - **修法方向**：删除 `architecture.md:76` 末尾的「，丢失完成信号不得推定成功」（保留「已接受 CLI 义务继续。」；若确需强调扫描终态语义，改按 `RoundTerminal`/成功终态表述），并将 `architecture.md:77` 的「进程列表、ack 或 PID 消失均不足以证明独占」收紧为「进程列表或 PID 消失均不足以证明独占」。
  - **处置**：OPEN

- **`HRS-R4-F2` [P2] — H4 对非原子移包缺失窗口中「已启动、未选根 CLI」的源码路径与原因陈述不完整，与现行源码执行顺序不符**
  - **所属文档与位置**：`docs/topics/helper-resident-service/architecture.md:78`
  - **事实**：`docs/topics/helper-resident-service/architecture.md:78`（H4）写：「已启动、尚未按默认规则选根的 CLI 若在窗口内检查到回执所指可执行文件缺失，会得到 `receipt_missing` 并选入 `~/.agentdeck-dev`（`internal/installation/installation.go:78–81`、`internal/installation/state.go:24–42`）。」
  - **为什么是问题**：逐行核对现行源码 `internal/installation/installation.go:48–88`，`Resolver.Resolve()` 在检查回执与 `os.Lstat(receipt.Executable)`（第 78–81 行返回 `receipt_missing`）**之前**，先在第 61–64 行调用 `r.self()`（第 48–58 行：`os.Executable()` 后执行 `filepath.EvalSymlinks(path)`），失败即直接返回 `Identity{Reason: "executable_unresolved"}`。在 macOS 上，Go 标准库 `os/executable_darwin.go` 的 `os.Executable()` 返回进程启动时记录的原始可执行路径（移包前的 `.../AgentDeck.app/Contents/Helpers/agentdeck` 或指向它的符号链接）。因此，由旧包内 helper 已启动、尚未按默认规则选根、随后在非原子移包缺失窗口内进入 `StateRootWithHome()` 的 CLI，执行 `filepath.EvalSymlinks(path)` 时会先因原路径已移开返回 `ENOENT`，主路径实际得到的是 **`executable_unresolved`（`internal/installation/installation.go:48–64`）**，而非 `receipt_missing`；仅当移包恰好落在 `r.self()` 完成之后与第 78 行 `os.Lstat(receipt.Executable)` 之间的极窄竞态窗口内（或 CLI 本身来自包外其他可执行文件，但后者移包前已是 `receipt_other_executable`，原本就选入 `~/.agentdeck-dev`），才会命中 `receipt_missing`（`installation.go:78–81`）。两种原因均因 `Installed == false` 经 `internal/installation/state.go:24–42` 选入 `~/.agentdeck-dev`（同理，已选真实根的 CLI 在窗口内经 `internal/platform/state_ownership.go:100–120, 128–137` 重验返回 `state_ownership_refused` 时，其底层原因也以 `executable_unresolved` 为主、竞态下为 `receipt_missing`）。下游 `docs/topics/helper-resident-service/tasks.md:114` 任务 9 要求「用隔离副本分别模拟原子交换和非原子移包，控制启动、默认选根与重验时点，逐项断言 H4 的结果」，若按当前 H4 字面只断言 `receipt_missing`，真实进程测试将因实际返回 `executable_unresolved` 而失败或被迫绕开 `r.self()` 构造失真夹具。
  - **修法方向**：修订 `architecture.md:78`（H4），写明在非原子移包缺失窗口内，已启动且尚未按默认规则选根的已安装 CLI 在 `Resolver.Resolve()` 中优先因自身路径 `EvalSymlinks` 失败得到 `executable_unresolved`（`internal/installation/installation.go:48–64`），若 `self()` 早于移包完成而在 `os.Lstat(receipt.Executable)` 命中缺失则得到 `receipt_missing`（`internal/installation/installation.go:78–81`）；两者均因 `Installed == false` 经 `internal/installation/state.go:24–42` 选入 `~/.agentdeck-dev`（并可同步注明已选真实根 CLI 重验返回 `state_ownership_refused` 时的对应底层原因）。
  - **处置**：OPEN

#### 🟡 建议改进

无

#### 🟢 优点

- **T4 自身运行保证完整未削弱**：H1 统一排空顺序（封闭准入与发布、推进代次、停监听/定时器/接收端、撤销 App 兴趣与额度探测、发 `stop` 并关管道、等待只读子进程清池退出、有限调用/回调/原子写收尾、最后 `closeOwnershipSession`）、只读子进程 2 秒终止/5 秒强杀回收、H6 不继承锁与管道及 EOF 自停清池释锁、H7 仅 App 托管与按需重建、H8 不装 LaunchAgent 或外部持久项、H10 有效发布后 Widget 重载，以及 H2 对 AgentDeck 自有安装器的 `LOCK_EX` 独占锁与 T2 维护屏障顺序均完整保留。
- **25 秒排空预算与 AppKit / Sparkle 2.11.0 语义相容**：`architecture.md:86–93` 将 25 秒排空预算改为从 App 首次进入 `draining` 起以 `mach_continuous_time` 计（含睡眠、唤醒先检截止）、重复退出请求共用原任务与截止、超时记为排空未达标但继续安全收尾而不提前解锁或回复退出、不强杀共享写者。经核对 Sparkle 2.11.0 源码（`Sparkle/InstallerProgress/InstallerProgressAppController.m:319–355, 375–385` 与 `Autoupdate/AppInstaller.m:405–414, 697–704, 788, 792–857`），Sparkle 通过 `[runningApplication terminate]` 发送普通 Apple quit 事件并允许应用延迟或取消退出，重入 Stage 2 时可能再次发送 `sendTerminationSignal`，且通过 KVO 监听 `isTerminated` 等待宿主实际退出、无宿主退出超时、不会强杀宿主；该设计与 AppKit `.terminateLater`（等待异步 `reply(toApplicationShouldTerminate:)` 且不得重复回复）及 Sparkle 2.11.0 行为完全相容。
- **条款编号清晰且与 T6 依赖对齐**：第 74 行明示「沿用原条款编号，撤销 H3、H9」，全文对 H1、H2、H4–H8、H10 的交叉引用自洽，且完整覆盖 T6 新设计（`docs/topics/auto-update/architecture.md`）声称依赖的 H1、H6–H8、H10，未删去 T6 所需约定。

#### 📝 总结

- **评审者与方法**：独立冷上下文只读复评 Worker（Antigravity harness，Gemini Neon，High 档位），未参与起草与修复。逐行核对 `git diff HEAD -- docs/topics/helper-resident-service`、历史评审 Round 1–3、`internal/installation/{installation,state}.go`、`internal/platform/{ownership_lock,state_ownership}.go`、`apps/macos/AgentDeckApp/AgentDeckApp.swift`、Go 标准库 `os/executable_darwin.go`、Sparkle 2.11.0 源码（`Autoupdate/AppInstaller.m`、`Sparkle/InstallerProgress/InstallerProgressAppController.m`、`Sparkle/Autoupdate/TerminationListener.m`）及 T6 新设计文档，并运行仓库文档检查脚本。
- **Reviewed state**：
  - 分支：`t3/helper-resident-service-design`，基线 HEAD `c55b80c3`
  - `docs/topics/helper-resident-service/requirements.md`：`8e48e58f1b1eeb0a6797705a59d8673dfadd683a`
  - `docs/topics/helper-resident-service/architecture.md`：`558a38bbed695e119c9b0fb27337b32708c0033f`
  - `docs/topics/helper-resident-service/tasks.md`：`1d347dd27792b942e713fc6d5a9b81b1f546557d`
- **证据命令与结果**：
  - `git rev-parse`、`git hash-object`、`git status -s`、`git diff HEAD -- docs/topics/helper-resident-service`、`git diff --check -- docs/topics/helper-resident-service`：退出码 0，blob 一致。
  - `python3.14 scripts/check-docs.py` 与 `bash scripts/check-topic-docs.sh helper-resident-service`：退出码 0（仅结构检查）。
  - 源码只读核对：`internal/installation/installation.go:48–88`、`internal/installation/state.go:1–43`、`internal/platform/ownership_lock.go:1–122`、`internal/platform/state_ownership.go:1–150`、`apps/macos/AgentDeckApp/AgentDeckApp.swift:510–570`、`$(go env GOROOT)/src/os/executable_darwin.go`：退出码 0。
  - 联网只读核对 Sparkle 2.11.0 源码（GitHub tag `2.11.0`）：`Autoupdate/AppInstaller.m`、`Sparkle/InstallerProgress/InstallerProgressAppController.m`、`Sparkle/Autoupdate/TerminationListener.m`：退出码 0。
  - 关键字残留检索与 T6 新设计核对（`docs/topics/auto-update/{requirements,architecture,tasks,ux/desktop-update}.md`）：退出码 0。
- **未覆盖范围**：只读复评未运行 Go/Xcode 测试套件、未构建或启动 App、未触碰真实状态目录或 App Group、未写 Beads 或 CEv1；不重新评审 Round 3 已通过且未改动的设计决定；不验收系统辅助功能与 Tab 键盘导航。

#### 上轮发现处置

Round 3 已 `PASS` 且无遗留开放发现；本轮因改接 Sparkle 2 引入的修订暴露两项 P2 新发现（`HRS-R4-F1`、`HRS-R4-F2`），须修复后复评。

## Round 5 — 2026-12-20

### 📋 设计文档确认复评

📊 综合评分：10/10

Verdict: PASS

Completion gate: VERIFIED

#### 上轮发现处置

- **`HRS-R4-F1`：CLOSED。** `docs/topics/helper-resident-service/architecture.md:76–77` 的 H1 删去「丢失完成信号不得推定成功」，H2 删去 `ack`；第 28 行的 `hello/ack` 属于 App 与只读子进程配对。H1 仍将用户普通退出、Sparkle 请求退出和 SIGTERM 汇入同一个异步幂等排空任务；先封闭准入和发布，等子进程清池退出及有限调用、回调和已进入的原子写收尾，再关闭所有权会话，最后回复普通退出请求或结束 SIGTERM 路径。保留已接受 CLI 义务；第 85–92 行的排空超时也不允许提前解锁或退出。H2 仍要求 App 和受保护 Go 子进程在各自退场前持同一 `ownership.lock` 的 `LOCK_SH`，AgentDeck 自有安装器在 App 退出后取得并持续持有 `LOCK_EX`；进程列表或 PID 消失不足以证明独占。涉及数据维护时再按序取得 T2 意向与扫描屏障，不持这些锁等 App 退出。Sparkle 不参与这套锁约定，与已通过的边界一致。
- **`HRS-R4-F2`：CLOSED。** `docs/topics/helper-resident-service/architecture.md:78` 的 H4 与源码中的三个结果一致：

  | 非原子移包时点 | CLI 结果 |
  | --- | --- |
  | 旧包已移走、新包尚未就位，从缺失路径新启动 | 进程无法启动，未进入 `Resolver.Resolve()`。 |
  | 从旧包启动，尚未默认选根 | `r.self()` 先经 `filepath.EvalSymlinks`；路径已经缺失时得到 `executable_unresolved`，只有在 `r.self()` 成功后、回执目标的 `os.Lstat` 前移包并被该检查命中时，才由该分支得到 `receipt_missing`。两者均为 `Installed == false`，此 Cask 场景不触发 Formula 回执续领，因此选择并守卫默认隔离根 `~/.agentdeck-dev`。 |
  | 已选真实根，随后重验命中任一缺失情形 | 重新解析身份并拒绝真实根，返回 `state_ownership_refused`，结构化错误保留相应 `Reason`；`RevalidateOwnership` 另标记 `Revoked: true`。 |

  源码依据：`internal/installation/installation.go:48–88,112–135`、`internal/installation/state.go:24–42`、`internal/platform/state.go:52–59`、`internal/platform/state_ownership.go:36–63,100–138` 和 `cmd/agentdeck/main.go:521–524,716–720`。`docs/topics/helper-resident-service/tasks.md:114` 的任务 9 通过 H4 引用这些预期值，按字面即可逐项断言：原子交换核对路径连续；非原子移包控制启动、选根与重验时点，分别检查启动失败、默认隔离、拒绝真实根及相应原因。窄竞态可在隔离夹具中将移包同步到 `r.self()` 成功之后、目标 `Lstat` 之前，保留真实的自身路径解析。`docs/topics/helper-resident-service/requirements.md:31` 的 A10 仍指向装配候选上的联验；任务 9 的模拟范围与之相容。

#### 本轮新发现

无。通读 `git diff HEAD -- docs/topics/helper-resident-service/architecture.md`，按 Round 4 记录的原句和修复范围核对本次修订；稳定契约同步提案也引用 H4 的实际启动、重验与默认选根行为。产品已接受的非原子移包窗口不计为发现。

#### 评审方法与证据

- **评审者与方法：** 独立冷上下文只读 Worker；T3 Code / OpenCode，`openai/gpt-6.2-sol`，`high` 档位。核对 Round 4 发现原文、候选差异、未改的需求与任务引用，并沿 macOS 可执行路径、安装身份、状态选根、所有权重验和 CLI 错误映射做静态检查。
- **被评审状态：** `t3/helper-resident-service-design`，HEAD `c55b80c3`；未提交的 `docs/topics/helper-resident-service/architecture.md` 经 `git hash-object` 确认为 `db1f76b624962308d8375a639934bccbe9d64704`。参照文件 `requirements.md`、`tasks.md` 的 blob 分别为 `8e48e58f1b1eeb0a6797705a59d8673dfadd683a`、`1d347dd27792b942e713fc6d5a9b81b1f546557d`，均与 Round 4 一致。
- **检查结果：** `git diff --check HEAD -- docs/topics/helper-resident-service/architecture.md`、`/usr/local/bin/python3.14 -B scripts/check-docs.py` 和 `bash scripts/check-topic-docs.sh helper-resident-service` 均退出 0，未报告缺失的本地链接。文档检查只提供结构证据；本轮未运行任务 9 的进程夹具或 A10 的 Sparkle 联验。
