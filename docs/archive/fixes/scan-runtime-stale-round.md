---
status: historical
retired: 2026-12-16
created: 2026-12-09
---

# 缺陷：扫描运行时轮次终结竞态与进程内陈旧轮次复用

关联 Beads 缺陷：`ad-iw8e`（Lane A 缺陷修复，恢复既有扫描轮次契约，不引入新的用户可见行为、输出形状或优先级规则）。

## 现象

`internal/scanruntime` 存在两处轮次生命周期缺陷及一处次要锁释放时序问题：

1. **正式路径（后台分离 worker）轮次终结竞态，导致后续请求持续拿到陈旧轮次且 worker 永久不退出**：
   当前轮次完成并释放 `server.mu` 后、尚未 `close(r.done)` 的窗口内，若新请求进入 `selectRoundLocked`，会被挂入 `server.pending`。该后续轮次跑完时不会被提升或清空，`server.pending` 永久滞留一个已完成轮次。此后所有请求都直接返回该陈旧轮次、不再扫描；`server.idle()` 恒为 `false`，worker 不退出并持续持有 `scan.lock`，导致 `watch` 及维护操作持续报 `state_busy`。
2. **进程内模式（`Client.ForceLocal == true`）无条件并入未终结轮次，导致 0 间隔写入或追加的 rollout 漏扫**：
   一轮请求（如 `ScopeUsage`）在 `usageDone` 关闭后立即返回，但该轮仍在执行 session 扫描或派生缓存发布，`r.done` 尚未关闭。此时立刻写入新 rollout 或追加已有 rollout，再发起 `ScopeUsage`、`ScopeSession` 或穿插单域请求，进程内路径直接并入上一轮，返回旧结果或错过已冻结文件清单之后的变更，需到下一次扫描才自愈。
3. **次要时序（进程内 `scan.lock` 提前释放）**：
   `executeProduction` 在函数返回时即通过 `defer lock.Release()` 释放 `scan.lock`，早于 `executeWith` 调用 `r.complete()` 与 `close(r.done)`，`AcquireMaintenance` / `WithMaintenance` 理论上可在锁释放与 `r.done` 关闭之间返回。

## 影响范围

- **正式路径（后台分离 worker，`Serve` / `server`）**：受缺陷 1 影响。一旦触发窗口，受影响 `stateRoot` 上的后续 CLI/App 扫描请求均被钉死在滞留的已完成轮次，且 worker 长期占用 `scan.lock` 阻塞 `watch` 与维护命令，直到 worker 进程被外部终止。该窗口位于锁外，**真实环境中的实际发生频率未知**。
- **测试及受控进程内路径（`Client.ForceLocal == true`，含 `cmd/agentdeck` 测试二进制）**：受缺陷 2 及次要 `scan.lock` 时序影响。只要前一次单域请求返回后在同轮收尾（session/派生缓存发布）完成前以 0 间隔再次扫描，新增与追加 rollout 即会被旧轮次吞掉。

## 根因

1. **缺陷 1（`internal/scanruntime/scanruntime.go`）**：
   `round.complete()` 先调用 `r.onTerminal(result)`（即 `server.completeRound`），后者在持有 `s.mu` 时检查 `s.round == round && s.pending != nil` 并在释放 `s.mu` 后返回；`close(r.done)` 却发生在锁外。若请求在 `s.mu.Unlock()` 与 `close(r.done)` 之间进入 `selectRoundLocked`，`s.round.completed()` 仍为 `false` 且 `s.pending == nil`，于是新轮次被写入 `s.pending`（以刚结束的 `s.round` 为前驱）。当该后续轮次结束进入 `completeRound` 时，`s.round` 仍是旧轮次而非自己，条件 `s.round == round && s.pending != nil` 恒不成立，`s.pending` 永不清空，连带使 `selectRoundLocked` 与 `idle()` 永久卡在已完成轮次上。
2. **缺陷 2（`internal/scanruntime/scanruntime.go`、`internal/scanruntime/serving.go`）**：
   `localRequest` 与 `localServingRequest` 仅维护单槽 `localRounds.byState[stateRoot]`，只要 `round != nil && !round.completed() && !pausing` 就直接并入，未像 `server.selectRoundLocked` 那样检查 `!observedInventory()` 与 `covers(scope)`，也缺少 `pending` 后续轮次队列。
3. **次要时序（`internal/scanruntime/scanruntime.go`）**：
   `executeProduction` 在 `!lockHeld` 路径内 `defer lock.Release()`，导致 `executeProduction` 返回后即释放 `scan.lock`，早于外层 `executeWith` 执行 `setProcessResources`、`markEnd` 与 `complete`（含 `close(r.done)`）。

## 修复边界

### 改动文件与不变契约

- **改动文件清单**：
  - 修改 `internal/scanruntime/scanruntime.go`
  - 修改 `internal/scanruntime/serving.go`
  - 修改 `internal/scanruntime/serving_test.go`
  - 新增 `internal/scanruntime/stale_round_test.go`
  - 新增 `docs/fixes/scan-runtime-stale-round.md`
- **不变量声明**：改动严格限定在 `internal/scanruntime` 与本修复记录内；**不修改 Core Schema、SQLite 表结构或迁移、wire 协议（`wireRequest`/`wireResponse`）及任何版本常量（含 `ProtocolVersion` 等）**，也不引入新的用户可见行为、输出形状或优先级规则。

### 具体修复

- **原子终结与提升（缺陷 1）**：为 `round` 增加 `doneOnce` 与 `finishDone(err error)`，保证 `terminalErr` 写入后至多关闭一次 `r.done`。`server.completeRound` 在持有 `s.mu` 完成日志终态与 `s.pending` 提升之后、释放 `s.mu` 之前直接调用 `round.finishDone(journalErr)`；`round.complete()` 末尾再调用 `r.finishDone(terminalErr)` 作为无 `onTerminal` 或测试回调路径的幂等兜底。由此彻底消除 `s.mu` 释放与 `close(r.done)` 之间的窗口。另新增默认为空的测试接缝字段 `round.afterTerminal func()`（默认构建中生产路径恒为 `nil`，无行为变化）以支持确定性复现该窗口。
- **服务端选轮、暂停 pending 处理与取消短路（缺陷 1、`SRS-R1-F2`、`SRS-R2-F1`、`SRS-R2-F2`）**：
  - `server.selectRoundLocked` 保持原有当前轮并入条件（`!s.round.pausing && !s.round.observedInventory() && s.round.covers(scope)`，不添加冗余的 `!s.round.completed()`）；在 `s.pending != nil` 分支增加 `s.pending.mu` 下的 `!s.pending.pausing` 检查：仅当 `s.pending` 未暂停时才并入并升级 `serving`；若 `s.pending` 已因唯一 App 拥有者离开而被标为 `pausing`，则不再并入它，而是直接以 `s.round` 为前驱新建后续轮次替换 `s.pending`（不修改 `rollbackSelectedRoundLocked` 与 `idle()`）。
  - `server.launchRoundLocked` 在等待 `<-round.predecessor.done` 之后检查 `workCtx.Err()`；若该轮在排队期间已被取消，则先以 `round.setResult(Result{RoundID: round.id})` 写入 `RoundID`（`StartedAt` 保持零值，与 `recoverReceipts` 合成的取消终态形状一致），再写 `failedUsage`/`failedSession` 并调用 `round.complete()`，持久化带 `RoundID` 的终态回执并跳过 `executeWith` / `s.run`，避免已暂停轮次与新后续轮次并行扫描。
- **统一进程内选轮、后续队列与暂停 pending 处理（缺陷 2、`SRS-R1-F2`、`SRS-R2-F2`、`SRS-R3-F1`）**：
  - 为 `localRounds` 增加 `pending` 映射与 `selectLocalRoundLocked` / `launchLocalRoundLocked` / `completeLocalRound`，让 `localRequest` 与 `localServingRequest` 共用与 `server.selectRoundLocked` 一致的准入条件（`!current.pausing && !current.observedInventory() && current.covers(scope)`）。
  - 前一轮尚未观测文件清单且覆盖所需 `scope` 时，并发请求仍并入同一轮，保留既有合并语义；不满足时挂入单一 `pending` 后续轮次（并发迟到请求共享该后续轮次并按需升级 `serving`），待前驱 `<-predecessor.done` 后重新执行 `ingest.Discover` 发现新/追加文件；若 `pending` 已处于 `pausing`，同样不并入而是以 `current` 为前驱新建后续轮次替换 `localRounds.pending[stateRoot]`。
  - `launchLocalRoundLocked` 在等待 `<-r.predecessor.done` 之后检查 `workCtx.Err()`；若该轮在排队期间已被取消，则像服务端一样先写入 `r.setResult(Result{RoundID: r.id})`（`StartedAt` 保持零值，与 `recoverReceipts` 合成的取消终态形状一致），再写 `failedUsage`/`failedSession` 并调用 `r.complete()` 直接终结，不进入 `r.execute`，避免已暂停轮次与替换轮次争抢 `scan.lock` 或执行文件发现与打开数据库。
  - `completeLocalRound` 在 `localRounds.Mutex` 内原子提升 `pending` 至 `byState`（无 `pending` 时删除 `byState` 键）并调用 `r.finishDone(nil)`；不包含生产不可达的兜底分支，所有手工构造前驱的测试均显式挂载 `onTerminal` 或通过 `launchLocalRoundLocked` 启动。
- **延后释放 `scan.lock` 至轮次终结信号之后（`SRS-R1-F6` 纳入范围）**：
  - **改动内容**：在 `round.executeWith` 外层注册 `defer` 释放回调，通过 `executeProductionWithLock(ctx, stateRoot, lockHeld, &releaseLock)` 传出 `!lockHeld` 路径取得的 `lock.Release`；保留 `executeProduction(ctx, stateRoot, lockHeld)` 签名供直接调用它的既有单测自获取自释放。
  - **改动理由**：消除 `executeProduction` 返回即释放 `scan.lock`、`r.markEnd()` / `r.complete()` / `close(r.done)` 在其后执行所产生的时序窗口，避免 `AcquireMaintenance` / `WithMaintenance` 在轮次尚未终结时就取得维护锁并返回。
  - **影响面**：仅影响进程内路径（`ForceLocal`）及未预先持锁（`lockHeld == false`）的直接调用；后台分离 worker `Serve` 在整个进程生命周期内持有 `scan.lock`，行为不变；提前返回、错误路径及 panic 路径均通过外层 `defer` 保证锁释放，不泄漏锁。
- **既有单测适配**：`internal/scanruntime/serving_test.go` 中原 `TestLocalServingRejectsIncompatibleSealedRound` 依赖旧进程内路径在缺乏后续队列时返回本地专用错误；统一队列后该路径与 `server.selectRoundLocked` 对齐，改为 `TestLocalServingQueuesFollowUpForSealedRound`，继续验证已封口轮次不被修改，同时验证 serving 请求被正确排入后续轮次并完成。

## 验证

所有测试均在隔离临时目录执行，未接触真实 AgentDeck 状态、`scan.lock` 或在线 worker 进程；变异检查全部在工作树外的独立临时副本执行。

### 1. 修复前失败复现（RED）

**RED 采集时的生产代码状态**：基于 `HEAD`（`fe82b2f9`）的未修复生产逻辑，仅向 `round` 添加默认为空的测试接缝字段 `afterTerminal func()` 并在 `round.complete()` 调用（不改动任何锁、选轮或队列逻辑），用于确定性进入缺陷 1 的锁外窗口；因为复现用例直接引用该字段，将其单独放到未添加 `afterTerminal` 的原始 `HEAD` 上无法编译。

运行 `scripts/run-go-test.sh ./internal/scanruntime -run 'TestServerTerminalTransitionDoesNotStrandPendingRound|TestForceLocalZeroIntervalDiscoversNewAndAppendedRollouts|TestForceLocalObservedInventoryQueuesFollowUpEvenWhileCoversScope|TestForceLocalCoversCheckQueuesFollowUpBeforeInventoryObserved|TestForceLocalCoalescesConcurrentRequestsBeforeInventoryObserved|TestLocalRoundHoldsScanLockUntilAfterDoneCloses'`（退出码 `1`）：

- 缺陷 1：`TestServerTerminalTransitionDoesNotStrandPendingRound` 失败，断言文本 `r3 returned stale stranded pending round ...`（`--- FAIL`）
- 缺陷 2（0 间隔）：`TestForceLocalZeroIntervalDiscoversNewAndAppendedRollouts` 全部三个子用例失败：
  - `ScopeUsage_then_ScopeUsage`：`second ScopeUsage reused stale round ...`
  - `ScopeUsage_then_ScopeSession`：`ScopeSession reused stale round ...`
  - `InterleavedSingleDomainRequests`：`round 2 reused round 1 ...`
- 缺陷 2（`observedInventory`）：`TestForceLocalObservedInventoryQueuesFollowUpEvenWhileCoversScope` 失败，断言文本 `request after observedInventory joined stale round ...`
- 缺陷 2（`covers`）：`TestForceLocalCoversCheckQueuesFollowUpBeforeInventoryObserved` 失败，断言文本 `ScopeUsage joined round that no longer covered ScopeUsage: ...`
- `scan.lock` 释放时序：`TestLocalRoundHoldsScanLockUntilAfterDoneCloses` 失败，断言文本 `AcquireMaintenance inside onTerminal err = <nil>, want state_busy while round is not done`
- 既有合并基线：`TestForceLocalCoalescesConcurrentRequestsBeforeInventoryObserved` 通过（`--- PASS`）

### 2. 修复后回归与稳定性验证（Round 3 修复后，GREEN）

- `scripts/run-go-test.sh ./internal/scanruntime`：退出码 `0`（整包全部通过，耗时 4m26s）。
- `env GOCACHE=/private/tmp/agent-deck-go-build go vet -mod=vendor ./internal/scanruntime`：退出码 `0`。
- `gofmt -l internal/scanruntime`：输出为空（全部格式合规）。
- `bash scripts/check-privacy.sh`：退出码 `0`。
- `scripts/run-go-test.sh -race -timeout=15m ./internal/scanruntime -run 'TestServerTerminalTransition|TestServerDoesNotJoinPausedPendingRound|TestForceLocal|TestLocalRoundHoldsScanLock|TestLocalServingQueuesFollowUp|TestAcceptedRound|TestLateScope|TestTerminalReceiptFailure|TestRequestAfterInventoryObservation|TestServingAdmissionSealsCapability'`：退出码 `0`（耗时 2m17s，全部 18 组用例零 `DATA RACE`）。
- `scripts/run-go-test.sh -count=20 -timeout=20m ./internal/scanruntime -run 'TestServerTerminalTransition|TestServerDoesNotJoinPausedPendingRound|TestForceLocal|TestLocalRoundHoldsScanLock|TestLocalServingQueuesFollowUp|TestAcceptedRound|TestLateScope|TestTerminalReceiptFailure|TestRequestAfterInventoryObservation|TestServingAdmissionSealsCapability'`：退出码 `0`（耗时 5m25s，全部 18 组用例实测 `20/20 PASS`）。
- 历史参考：Round 2 已验证 `scripts/run-go-test.sh ./cmd/agentdeck -run 'Scan|Serving|Usage'`（退出码 `0`）与评审探针 `TestProbeLocalJoinsPausedPendingRound` / `TestProbeLocalFollowUpPromotedOnPredecessorCompletion`（退出码 `0`）；首轮曾运行整包 `-race`（`-timeout=25m`），25 分钟全程零 `DATA RACE` 但因 `-race` 下纯 Go SQLite 放大导致既有重型用例触发自身 deadline 及进程超时。

### 3. 变异验证（17 项全部命中非编译失败的 `--- FAIL`）

第 1 轮已验证 M1–M7，第 1 修复轮在工作树外独立临时副本验证 F1-M1 至 F1-M4、F2-M1、F2-M2，第 2 修复轮验证 R2-F1-M1，本修复轮在工作树外独立临时副本验证 `SRS-R3-F1` 与 `SRS-R3-F2` 对应的 3 项变异（`R3-F1-M1`、`R3-F1-M2`、`R3-F2-M1`），全部命中非编译失败的 `--- FAIL`：

| 编号 | 变异内容 | 捕获用例与失败文本 |
| --- | --- | --- |
| M1 | 还原缺陷 1 的锁外关闭（从 `server.completeRound` 移除 `round.finishDone`） | `TestServerTerminalTransitionDoesNotStrandPendingRound`：`--- FAIL`（`r3 returned stale stranded pending round`） |
| M2 | 还原缺陷 2 的无条件并入（`selectLocalRoundLocked` 仅判断 `!pausing`） | `TestForceLocalZeroIntervalDiscoversNewAndAppendedRollouts` 全部 3 个子用例 `--- FAIL`（复用陈旧轮次） |
| M3 | 去掉 `observedInventory()` 检查 | `TestForceLocalObservedInventoryQueuesFollowUpEvenWhileCoversScope`：`--- FAIL`（`request after observedInventory joined stale round`） |
| M4 | 去掉 `covers(scope)` 检查 | `TestForceLocalCoversCheckQueuesFollowUpBeforeInventoryObserved`：`--- FAIL`（`ScopeUsage joined round that no longer covered ScopeUsage`） |
| M5 | 后续轮次不重新发现文件（`r.predecessor != nil` 时复用前驱已发现列表） | `TestForceLocalObservedInventoryQueuesFollowUpEvenWhileCoversScope`：`--- FAIL`（`follow-up round did not rediscover beta-after-discovery`） |
| M6 | 并入条件改得过严导致不再合并（强制禁用当前轮次并入） | `TestForceLocalCoalescesConcurrentRequestsBeforeInventoryObserved`：`--- FAIL`（`scope usage created separate round ... instead of coalescing`） |
| M7 | 还原 `scan.lock` 在 `close(r.done)` 前释放（`executeProductionWithLock` 内直接 `defer lock.Release()`） | `TestLocalRoundHoldsScanLockUntilAfterDoneCloses`：`--- FAIL`（`AcquireMaintenance inside onTerminal err = <nil>, want state_busy`） |
| F1-M1 | 前驱完成时不把 `pending` 提升为当前轮次（`completeLocalRound` 仅 `delete(byState, stateRoot)`） | `TestForceLocalPromotesPendingOnPredecessorCompletion`：`--- FAIL`（`follow-up not promoted on predecessor completion`） |
| F1-M2 | 后续轮次不等前驱结束就开始（`launchLocalRoundLocked` 移除 `<-r.predecessor.done`） | `TestForceLocalFollowUpWaitsForPredecessorCompletion`：`--- FAIL`（`follow-up started at ... before predecessor completed at ...`） |
| F1-M3 | 进程内选轮去掉 `pausing` 检查（`selectLocalRoundLocked` 移除 `!current.pausing`） | `TestForceLocalDoesNotJoinPausingRound`：`--- FAIL`（`CLI request failed after joining pausing round`） |
| F1-M4 | 请求并入 `pending` 时不升级 `serving`（移除 `pending.serving = pending.serving \|\| serving`） | `TestForceLocalUpgradesPendingRoundForServingRequest`：`--- FAIL`（`pending serving upgrade failed: pending.serving=false`） |
| F2-M1 | 进程内允许并入已暂停的 `pending`（`selectLocalRoundLocked` 将 `!pending.pausing` 改为 `true`） | `TestForceLocalDoesNotJoinPausedPendingRound`：`--- FAIL`（`CLI request did not replace paused pending round`） |
| F2-M2 | 服务端允许并入已暂停的 `pending`（`selectRoundLocked` 将 `!s.pending.pausing` 改为 `true`） | `TestServerDoesNotJoinPausedPendingRound`：`--- FAIL`（`accept cli-2 joined paused pending`） |
| R2-F1-M1 | 服务端取消短路移除 `round.setResult(Result{RoundID: round.id})` | `TestServerDoesNotJoinPausedPendingRound`：`--- FAIL`（`paused server pending round p1 outcome={RoundID: ...}, want round ... cancelled before start`） |
| R3-F1-M1 | 去掉进程内取消短路（`launchLocalRoundLocked` 移除 `workCtx.Err()` 短路分支） | `TestForceLocalDoesNotJoinPausedPendingRound`：`--- FAIL`（`paused pending round outcome={RoundID:... StartedAt:...}, want round ... cancelled before start`） |
| R3-F1-M2 | 进程内取消短路移除 `r.setResult(Result{RoundID: r.id})` | `TestForceLocalDoesNotJoinPausedPendingRound`：`--- FAIL`（`paused pending round outcome={RoundID: StartedAt:0001-01-01 ...}, want round ... cancelled before start`） |
| R3-F2-M1 | 服务端创建替换轮次但不写入 `s.pending`（仅在 `s.pending == nil` 时写入） | `TestServerDoesNotJoinPausedPendingRound`：`--- FAIL`（`server.pending = ..., want replacement round ...`） |

### 4. 文档与空白检查

- `bash scripts/check-whitespace.sh`：退出码 `0`。
- `git diff --check`：退出码 `0`。
- `python3 scripts/check-docs.py`：退出码 `0`（无链接、格式或结构错误）。

## 未做的事

- 未运行全量 Go 测试套件（`./...`）与整包 `-race`；本修复轮按定向验证范围未重复运行 `cmd/agentdeck` 定向用例，留待复评通过后由主控或 CI 执行。
- 未修改 `cmd/agentdeck` 或其他包中的测试代码（包括现有 `waitForScanCheckpoint` 调用点），也未触碰其他分支上的测试夹具。
- 未执行 commit、push、Beads 或 CEv1 写入，未修改 `## Review — Round 1`、`## Review — Round 2` 与 `## Review — Round 3` 评审章节。

## Review — Round 1 — 2026-12-09

### 📋 独立代码评审

📊 综合评分 7/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-fix-scan-runtime-stale-round-review-r1`。Claude Code 在全新冷上下文只读评审，实际模型 Claude Opus 5.5；派发时指定 effort 为 high，评审自报按会话默认运行。作者是 Antigravity 的 Gemini 4 Neon high，与评审不同 harness。分支 `t3/fix-scan-runtime-stale-round`，HEAD `fe82b2f9`，候选未提交：`internal/scanruntime/scanruntime.go` blob `0ebb65c748d4e71621e203ede48620af342c2f97`、`serving.go` blob `236ed39e304fa21216b1128fce1b053f7f27239d`、`serving_test.go` blob `85197a4a1e20dd3f9fed5749163ce0e1d44ed389`、`stale_round_test.go` blob `61f4a07fb4a4fe53dfd768d6ba949e1a5645d67e`，本记录 blob `4942846d2a6693b2df56f10a18bb692d510cc05e`，评审开始与结束时相同。两个原缺陷的修法正确，回归用例能钉住原缺陷，没有发现锁顺序反转或死锁；因一项 P2 与五项 P3 未关闭而判 FAIL。

### 🟡 待修复发现

- **SRS-R1-F1 · P2 · open**。位置：`scanruntime.go` 的 `completeLocalRound`、`selectLocalRoundLocked`、`launchLocalRoundLocked` 等待前驱的一行。新队列机制的核心性质没有用例保护，四项变异存活：不提升 pending，评审的探针证明它不等价，后续轮次脱离追踪、第三个请求另开并行轮次；后续轮次不等前驱；进程内去掉 `pausing` 检查；并入 pending 时不升级 `serving`。关闭条件：补用例，四项变异各出现非编译失败的失败行。
- **SRS-R1-F2 · P3 · open**。位置：`selectLocalRoundLocked` 的 pending 并入分支，服务端 `selectRoundLocked` 有同样的分支。后续轮次的唯一 App 拥有者离开后该轮次被标为 `pausing` 并取消，之后到达的 CLI 请求仍会并入它，拿到失败或取消的结果。服务端路径此前就如此；进程内路径是本修复新引入的，修复前遇到 `pausing` 会新开一轮。主控决定在本修复里处理：两条路径都不并入暂停中的 pending。关闭条件：两条路径各补用例，评审的暂停探针在修复后通过。
- **SRS-R1-F3 · P3 · open**。位置：`stale_round_test.go:392` 的 20 毫秒固定睡眠，假定两个请求都已挂上后续轮次，慢机或 race 下可能偶发失败。关闭条件：改用确定性同步。
- **SRS-R1-F4 · P3 · open**。位置：`scanruntime.go:770` 新增的 `!s.round.completed()`，`completeLocalRound` 的 `else if` 分支，goroutine 内的提升。前者是冗余条件，去掉它的变异等价；后两者在生产中不可达，只服务于测试手工构造的前驱。关闭条件：删掉冗余条件或在本记录写明等价性；不可达分支改造测试使其不再需要，或加注释说明用途。
- **SRS-R1-F5 · P3 · open**。位置：本记录。没有明确的改动文件清单；没有写明不改 Core Schema 与版本常量；RED 引用的行号与当前文件对不上；RED 用例依赖新增的测试接缝，在 HEAD 上无法编译，记录没有说明 RED 是在什么生产状态上取得的；修复边界没有写服务端选轮的改动。关闭条件：五项补齐。
- **SRS-R1-F6 · P3 · open**。位置：`executeWith` 与 `executeProductionWithLock` 的锁释放。`scan.lock` 延后到轮次结束信号之后释放，对两个缺陷都不是必需的。它只影响进程内路径与未预先持锁的路径，服务端 worker 整个生命周期持锁、行为不变，出错与 panic 路径都能释放。主控决定保留并纳入范围：它消除了同一处时序里轮次未结束而锁已可被维护操作取得的窗口，有用例与变异保护。关闭条件：本记录的修复边界写明这项改动及其理由与影响面。

### 已核对成立的部分

缺陷 1 的根因成立，关闭结束信号改到服务端互斥锁内之后窗口不再存在；等待者读到的终态错误与修复前一致。后续轮次确实重新发现文件。被改写的既有用例保留了原有三项安全断言；设计文档对进程内 serving 请求没有规定，从拒绝改为排队与服务端语义一致，不改变对外行为。测试接缝是默认为空的字段，默认构建无行为差别。整包 race 超时的归因成立：作者点名的重型用例里有一个在主线上单独跑定向 race 同样失败，另两个在两边都通过。本修复与会话树分支、ACP 分支没有同文件改动，测试辅助函数与用例名没有同名冲突。`cmd/agentdeck` 里的 `waitForScanCheckpoint` 修复后仍然需要，不在本修复处理。

### 证据与未审范围

17 项变异里 9 项被击杀，4 项存活并归入 F1，3 项等价或不可达并归入 F4，1 项因写法编译失败而无效。`internal/scanruntime` 整包、`cmd/agentdeck` 定向、vet、gofmt、隐私与空白检查退出 0；新增与轮次生命周期用例的定向 race 退出 0，没有数据竞争。没有运行全量套件与整包 race，没有复跑作者的 50 次重复，服务端路径上的 F2 是从相同代码推断的，没有审回执恢复路径与 Swift 端。

## Review — Round 2 — 2026-12-09

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: FAILED

差异复评，请求 `v0100-fix-scan-runtime-stale-round-review-r2`，由 Round 1 的评审 Claude Code Claude Opus 5.5 在原评审线程进行；修复作者 Antigravity Gemini 4 Neon high，请求 `v0100-fix-scan-runtime-stale-round-repair-r1`。HEAD `fe82b2f9`，候选未提交：`scanruntime.go` blob `33c9912d9bdca2899ba9be8e328e009fa83a4e11`、`serving.go` blob `236ed39e304fa21216b1128fce1b053f7f27239d`、`serving_test.go` blob `14c86aa6a3718b4979e9a1da519a70383ad30888`、`stale_round_test.go` blob `94d04320174a62bd83d807454b14407c3e359dc6`，本记录 blob `c1c15167a55b1776f2ed0d79dea4b99f67639970`，评审开始与结束时相同，没有其他文件被改。

### 发现处置

**SRS-R1-F1 至 F6 closed**。F1：Round 1 存活的四项变异被新用例击杀，两个探针通过。F2：暂停探针通过，CLI 请求拿到新轮次并完成；两条路径「并入暂停 pending」的变异各被对应用例击杀。F3：固定睡眠全部去掉，13 个用例重复 20 次共 260 次全过，定向 race 没有数据竞争。F4：冗余条件与不可达分支已删除，改造后的用例走生产路径的终结回调，没有变弱。F5、F6：记录五项补齐，`scan.lock` 延后释放的内容、理由与影响面已写进修复边界。

服务端改动的细审：被替换的暂停 pending 一定会结束并从追踪里移除，评审连续做 4 次暂停再替换，放行后追踪归零、worker 空闲、只执行 2 次扫描；提升顺序保持串行；链长受请求数限制；暂停的只会是仅含 App 的轮次，崩溃恢复本就把它们记为取消，未完成的 CLI 轮次最多两个的不变量仍然满足；取消短路仍写终态回执；回滚恢复逻辑正确。

### 🟡 待修复发现

- **SRS-R2-F1 · P3 · open**。位置：`launchRoundLocked` 与 `launchLocalRoundLocked` 的取消短路分支。短路只写了两个域的结果并完成，没有写 `RoundID` 与 `StartedAt`，持久化进回执的结果里 `RoundID` 为空；原有两种取消终态都带 `RoundID`。目前没有调用方读取它。关闭条件：两处短路都写上 `RoundID`，形状与恢复路径的取消终态一致，并在两条路径的暂停用例里断言。
- **SRS-R2-F2 · P3 · open**。位置：`idle()` 的新条件、`rollbackSelectedRoundLocked` 的恢复分支、进程内的取消短路、两条路径「以暂停 pending 作前驱」的选择。去掉它们的五项变异都存活且判为等价：每次轮次完成都会刷新活动时间、退出时也会等待已启动的轮次，所以 `idle()` 的新条件不起作用，记录里写的理由不成立；被暂停的轮次反正会短路，回滚恢复与否、前驱取谁外部看不出差别。关闭条件：在本记录逐项写明这些是行为等价的防御性代码及理由并注明没有测试覆盖，或者删掉；更正 `idle()` 一条的理由。

### 证据与未审范围

`internal/scanruntime` 整包、`cmd/agentdeck` 定向、vet、gofmt、隐私、空白、文档检查退出 0。17 项变异被击杀，5 项等价变异归入 F2。与会话树分支和 ACP 分支没有同文件改动。没有运行全量套件与整包 race；崩溃恢复与服务端关闭时排队轮次走短路的结论是读代码推断的，没有用真实的分离 worker 进程验证。

## Review — Round 3 — 2026-12-09

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-fix-scan-runtime-stale-round-review-r3`。同一评审线程，Claude Code 的 Claude Opus 5.5，只读；作者是 Antigravity 的 Gemini 4 Neon high，与评审不同 harness。HEAD `fe82b2f9b695b54500d3da6d7ae34528e23ee5cd`，候选未提交：`internal/scanruntime/scanruntime.go` blob `78d2a378127cd2ae7a8b0716697b06d2da3df46a`、`serving.go` blob `236ed39e304fa21216b1128fce1b053f7f27239d`、`serving_test.go` blob `14c86aa6a3718b4979e9a1da519a70383ad30888`、`stale_round_test.go` blob `012ade50e95537f17b6ac079492a12c03f48169d`、本记录在追加本节之前 blob `e2a69e3ba27fa81cbe4e05d79194f3b25c45f4d6`；评审开始与结束时相同。

### 第二轮发现的处置

- **SRS-R2-F1 · closed**。服务端取消短路补写了 `RoundID`；服务端用例断言 `RoundID`、`StartedAt` 为零与回执日志内容，去掉该行的变异被击杀。进程内暂停轮次走完整执行体，`RoundID` 由执行体开头写入，用例有断言。
- **SRS-R2-F2 · closed**。`idle()` 与 `rollbackSelectedRoundLocked` 恢复为与 main 一致，进程内取消短路删除，两条路径改回以当前轮次作前驱。服务端三处删除经链探针与回滚探针核实安全：连续四次暂停再替换后只执行两次扫描，`s.rounds` 归零，没有泄漏，worker 不提前退出。删除进程内短路带出 SRS-R3-F1；评审第二轮把对应变异判为等价是错的，当时只比较了终态结果。

### 🟡 待修复发现

- **SRS-R3-F1 · P3 · open**。位置：`launchLocalRoundLocked`，以及本记录修复边界里进程内暂停轮次「在 `workCtx` 已取消时以 `cancelled` 终结」一句。被替换的暂停轮次在前驱结束后进入执行体；评审探针 40 次里 16 次它先取得 `scan.lock`，执行文件发现并尝试打开数据库失败，然后才以取消结束，替换轮次在后面每 25 毫秒重试取锁、最多等 5 秒。原因是取锁在没有截止时间时不先检查上下文。它没有写数据库是读代码的推断；文件发现超过 5 秒会让替换轮次以 `state_busy` 失败也是推断，没有复现。目前只影响仅测试使用的 `ForceLocal` 路径。关闭条件：恢复进程内取消短路并像服务端一样写入 `RoundID`；在 `TestForceLocalDoesNotJoinPausedPendingRound` 里断言暂停轮次从未执行到文件发现，使去掉短路的变异失败；本记录的描述同步。
- **SRS-R3-F2 · P3 · open**。位置：`TestServerDoesNotJoinPausedPendingRound`。服务端创建了替换轮次但不写入 `s.pending`、保留暂停轮次的变异存活；进程内的对应变异被击杀。后果是推断：其后到达的请求会各自新建轮次并同时被唤醒，而 worker 全程持有 `scan.lock`，不再靠它串行。关闭条件：断言替换后 `s.pending` 就是替换轮次，或再接受一个请求并断言它并入替换轮次，使该变异出现失败行。

### 证据与未审范围

前两轮仍适用的变异 18 项全部再次被击杀，另一项以 panic 击杀，存活一项归入 SRS-R3-F2。定向用例 18 个通过，vet 退出 0，gofmt 无输出；第一轮的两个探针通过。没有跑全量套件、整包 race 与 `cmd/agentdeck`，本轮没有重跑 `-count=20` 与定向 race，没有用真实的分离 worker 进程验证崩溃恢复。

## Review — Round 4 — 2026-12-09

### 📋 独立复评

📊 综合评分 9/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-fix-scan-runtime-stale-round-review-r4`。同一评审线程，Claude Code 的 Claude Opus 5.5，只读；作者是 Antigravity 的 Gemini 4 Neon high，与评审不同 harness。HEAD `fe82b2f9b695b54500d3da6d7ae34528e23ee5cd`，候选未提交：`internal/scanruntime/scanruntime.go` blob `b28f81f4da3e46105b583f280b99c5cd433d6847`、`serving.go` blob `236ed39e304fa21216b1128fce1b053f7f27239d`、`serving_test.go` blob `14c86aa6a3718b4979e9a1da519a70383ad30888`、`stale_round_test.go` blob `fc5d74b460d539ce3d642d28d8c571c708c17094`、本记录在追加本节之前 blob `2fb700adb5cc86a0c34546399cab769ff16c3af5`；评审开始与结束时相同，主控提交前复核一致。CEv1 边界 `fix:scan-runtime-stale-round`，候选状态摘要 `dcad3dd135e482ad49d0152e8152f6495003c398c1d2f5a5958391caae67c7e8`，四项准则都有通过证据。

### 第三轮发现的处置

- **SRS-R3-F1 · closed**。`launchLocalRoundLocked` 等到前驱结束后，轮次已被取消就写入 `RoundID` 与失败结果并终结，不进入执行体。评审把第三轮的进程内暂停轮次探针按同样的 40 次重跑：暂停轮次 40 次都没有进入文件发现、没有尝试打开数据库，替换轮次每次成功；第三轮同一探针是 16 次进入文件发现。它不再取锁是读代码的判断，短路发生在调用执行体之前。用例断言文件发现前的钩子从未触发、`StartedAt` 为零；去掉短路的变异每次因 `StartedAt` 断言失败。
- **SRS-R3-F2 · closed**。服务端用例断言替换后 `s.pending` 就是替换轮次，并再接受一个请求断言它并入；创建替换轮次但不写入 `s.pending` 的变异现在被击杀。

### 证据与未审范围

13 项变异全部出现失败行、没有编译失败：本轮指定的三项，加上对前三轮的十项回归抽查。另外三处删除没有改动，`idle()` 与 `rollbackSelectedRoundLocked` 与 main 一致；本记录正文与代码一致，没有已删除机制的残留说法。定向用例 18 个通过，vet 退出 0，gofmt 无输出。作者在同一组 blob 上跑过整包一次、轮次生命周期用例 `-count=20` 与定向 `-race`，退出 0。评审没有跑整包、`cmd/agentdeck`、全量套件与整包 race，留给提交后同一提交上的 CI；服务端链探针与回滚探针本轮没有重跑，依据是服务端生产路径相对第三轮没有变化；四轮都没有用真实的分离 worker 进程验证崩溃恢复。
