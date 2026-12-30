---
status: historical
created: 2026-12-29
retired: 2026-12-29
---

# 缺陷：schema probe 子进程在上下文取消时返回 signal: killed 而非取消错误

载体 `ad-bug-schema-probe-cancel-reports-signal-killed`；v0.11.0，Lane A。基线为 `main` `874a996397c062f744e17350b24e0d27d6cc1840`。

## 现象

macOS CI `go_checks`（`macos-15`）在同一天内于两条互不相关的分支上两次触发完全相同的偶发失败，唯一对应报错为 `main_test.go:5892: signal: killed`：

- 分支 `t3/incremental-ingest-usage-coverage`（PR #166，head `d1479b1f`，run `52541374763` / job `162614855620`）：`TestScanWorkerUpgradesOldState/old_pair` 失败（`0.19s`），同组 `index_without_a_core` 通过（`0.31s`），`cmd/agentdeck` 其余用例全部通过。
- 分支 `t3/helper-resident-service-design`（head `ec789644`，基于 `main` `874a9963`，run `52467763982` / job `162317280070`）：`TestScanWorkerUpgradesOldState/old_pair` 同样报 `main_test.go:5892: signal: killed`（`0.15s`），同组 `index_without_a_core` 通过（`0.25s`）。

修复前在本机隔离环境下定向重复运行 `TestScanWorkerUpgradesOldState` 共 75 次（单用例 20 次全过、前置相邻用例组合 5 次全过、单用例 50 次失败 4 次），50 次批次失败率为 8%（4/50，累计 4/75 ≈ 5.3%），4 次均复现逐字一致的 `main_test.go:5892: signal: killed`（落在 `index_without_a_core`），证实两个子用例共用同一竞态窗口且与前后用例污染无关。

## 根因

该失败由生产代码缺陷（主因）与测试时序竞态（次因）叠加触发：

1. **生产缺陷（`internal/store/schema_probe.go`）**：
   - `streamSchemaProbeFile`（通过 `/bin/cat` 复制探测侧车文件）与同类 `cloneSchemaProbeFile`（通过 `/bin/cp -c` 克隆探测文件）均使用 `exec.CommandContext(ctx, ...)`。
   - 当调用方在子进程已经启动后取消或超时 `ctx` 时，Go 标准库 `os/exec.CommandContext` 向子进程发送 `SIGKILL` 终止它，`command.Run()` 返回 `*exec.ExitError`（字符串为 `signal: killed`），并不包装也不匹配 `context.Canceled` / `context.DeadlineExceeded`。
   - 两函数原先未把由本命令取消动作造成的 `SIGKILL` 终止归类为 `ctx.Err()`，导致 `streamSchemaProbeFile` 直接向上层返回裸 `signal: killed`、`cloneSchemaProbeFile` 返回 `copy schema probe file: signal: killed`，破坏了调用方（`Open` / `OpenBefore` / `MigrateState` / `scan-worker`）基于 `errors.Is(err, context.Canceled)` 与 `context.DeadlineExceeded` 的既有取消契约。
2. **测试时序竞态（`cmd/agentdeck/main_test.go`）**：
   - `scanWorkerUpgrades` 轮询 `store.StateMigrationPending` 仅检查 `agentdeck.sqlite3` 与 `sessions.sqlite3` 的版本号。
   - `migrateStateLocked` 在升级完两库并关闭 `sessions.sqlite3` 后，测试轮询立刻看到 `pending == false` 并调用 `cancel()`；但此时 worker 仍在执行升级收尾 `clearSessionUpgrade` → `OpenBefore` → `probeCoreVersion` → `schemaProbeFiles` → `streamSchemaProbeFile`（由于第一次 `OpenBefore` 的 `primeServingReadPool` 令 `-wal` 保留在盘上，macOS 必走硬链接 + `/bin/cat` 复制 `-wal`）。
   - 测试自身的 `cancel()` 通过 `CommandContext` 杀掉正在运行的 `/bin/cat` 子进程，于是 `scanWorkerUpgrades` 收到裸 `signal: killed` 并在 `main_test.go:5892` 判定失败。

## 修复边界

- `internal/store/schema_probe.go`：
  - 新增 `runSchemaProbeCommand` 与 `exitedBySIGKILL`，统一包裹 `streamSchemaProbeFile` 与 `cloneSchemaProbeFile` 的 `exec.CommandContext` 执行：
    - 若上下文在子进程启动前已结束，`command.Run()` 直接返回 `ctx.Err()` 并保持原样透传；
    - 若子进程已启动，仅当本命令的 `command.Cancel` 成功触发终止**且**子进程退出状态确为 `syscall.SIGKILL`（`WaitStatus.Signaled() && Signal() == SIGKILL`）且 `ctx.Err() != nil` 时，才归类返回 `ctx.Err()`（`cloneSchemaProbeFile` 继续以 `copy schema probe file: %w` 包装以保留错误链）；
    - 若子进程自身以非零退出码结束、被外部 `SIGKILL` 杀掉或发生独立 I/O 失败，即使随后观测到 `ctx.Err() != nil`，仍保留原始 `*exec.ExitError` 与退出码，避免晚到取消覆盖真实复制失败。
  - 提取包内测试替换点 `schemaProbeCP = "/bin/cp"`（与既有 `schemaProbeSQLite` 同风格）。
  - 锁与清理边界（沿用既有实现，未改变策略）：`openAtExistingRootBefore` 在探测前已取得 `state.lock`，探测出错时在写入源库之前返回并通过 `defer` 释放持有的 `state.lock`；`schemaProbeFiles` 通过 `defer cleanup()` 调用 `removeSchemaProbe`，小文件探测目录在当前进程同步删除，达到 `schemaProbeAsyncCleanupBytes`（16 MiB）的非硬链接 macOS 克隆探测目录继续走既有的异步 `/bin/rm -rf` 删除路径（小库单测验证即时无残留，大库异步清理完成时点不在本修复改动范围内）。
- `internal/store/schema_probe_test.go`（无平台构建标签，覆盖 macOS 与 Linux）：
  - 新增 `TestStreamSchemaProbeFileCancellationAndFailureClassification` 及共享同步/晚到取消辅助类型，用 FIFO 就绪同步与有界等待覆盖 `/bin/cat` 在 `context.Canceled`、`context.DeadlineExceeded` 下的取消分类、先以退出码 1 失败后晚到取消时保留 `*exec.ExitError`（退出码 1），以及普通非取消失败保留退出码 1。
  - 新增 `TestRunSchemaProbeCommandClassificationBoundaries`，分别独立保护 `runSchemaProbeCommand` 归类规则的两个条件：`Cancel` 返回 `nil` 但子进程以非零退出码 7 退出时保留退出码 7（保护 `exitedBySIGKILL`），以及子进程被外部 `SIGKILL` 结束后才晚到取消时保留原信号错误而非取消错误（保护 `killedByCancel`）。
- `internal/store/schema_probe_darwin_test.go`（macOS 专有）：
  - 新增 `TestCloneSchemaProbeFileCancellationAndFailureClassification`，通过 `$0` 相对目录定位 FIFO（不在 shell 脚本内拼接路径引号）并加有界就绪/收尾等待，覆盖经 `Open` 触发的 `cloneSchemaProbeFile` 在 `context.Canceled`、`context.DeadlineExceeded`、含撇号临时目录（`apostrophe_dir`）下的取消分类与小库源状态/临时目录/锁清理，以及晚到取消与普通失败保留退出码 1。
- `cmd/agentdeck/main_test.go`：
  - `scanWorkerUpgrades` 拆出 `scanWorkerUpgradesWithPoll` 并新增 `sessionUpgradePendingNote` 可观察完成条件：轮询等待 `store.StateMigrationPending == false` 且 `state.session_storage_upgrade` 收尾标记已清除后再调用 `cancel()`；若 worker 在轮询期间因空闲以 `nil` 正常退出，则停止轮询、不再重复接收 `done`，交由后续版本、收尾标记与无残留锁断言验证；仅当 worker 返回非 `nil` 错误时立即失败。另增确定性子用例 `exits cleanly on idle before first poll` 覆盖「worker 先正常退出且升级已完成」路径。
- **不在范围内**：不改变正常探测与链接回退行为，不改变 16 MiB 以上大库克隆的异步删除策略，不引入新用户可见行为，不修改升级锁序，不运行全仓 Go 套件或 macOS 原生 App 测试；Linux 侧仅以 `GOOS=linux go vet` 与测试二进制编译验证，实机运行由 Linux CI 覆盖。

## 验证

所有 Go 测试均在隔离临时 `HOME` / `TMPDIR` 下经单槽封装与 `scripts/run-go-test.sh -p 1` 前台顺序运行：

| 检查项 | 结果 |
| --- | --- |
| `go vet -mod=vendor ./internal/store ./cmd/agentdeck`（macOS）与 `GOOS=linux go vet -mod=vendor ./internal/store` | 均通过，退出码 0，无输出（另以 `GOOS=linux go test -mod=vendor -c ./internal/store` 验证 Linux 测试二进制编译通过） |
| `./internal/store` 普通整包 | 307 通过、0 失败、8 跳过（退出码 0） |
| `./internal/store` 新增与改动用例 `-race -count=20`（`TestStreamSchemaProbeFileCancellationAndFailureClassification`、`TestRunSchemaProbeCommandClassificationBoundaries`、`TestCloneSchemaProbeFileCancellationAndFailureClassification`） | 各 20/20 通过，0 失败，0 数据竞态（退出码 0） |
| `./cmd/agentdeck -run '^TestScanWorkerUpgradesOldState$' -count=100`（普通） | 100/100 通过（300/300 子用例），0 失败（修复前 50 次单跑失败 4 次，失败率 8%） |
| `./cmd/agentdeck -race -run '^TestScanWorkerUpgradesOldState$' -count=20` | 20/20 通过（60/60 子用例），0 失败，0 数据竞态（退出码 0） |
| 轮询停顿对照探针（`-overlay` 将轮询间隔临时拉长至 3 秒） | `TestScanWorkerUpgradesOldState` 全部 3 个子用例通过，不再因空闲退出误报失败 |
| 变异 1（去掉 `runSchemaProbeCommand` 中的 `killedByCancel` 条件） | `TestRunSchemaProbeCommandClassificationBoundaries/external_sigkill_before_late_cancel/{canceled,deadline_exceeded}` 均 `--- FAIL` |
| 变异 2（去掉 `runSchemaProbeCommand` 中的 `exitedBySIGKILL` 条件） | `TestRunSchemaProbeCommandClassificationBoundaries/cancel_returns_nil_but_child_exits_nonzero/{canceled,deadline_exceeded}` 均 `--- FAIL` |
| 变异 3（将 `scanWorkerUpgradesWithPoll` 改回 worker 返回即 `t.Fatalf`） | `TestScanWorkerUpgradesOldState/exits_cleanly_on_idle_before_first_poll` `--- FAIL` |
| `/usr/local/bin/python3 scripts/check-docs.py` | 仅报本文件尚缺主控填写的 `Review` 节（唯一报错，符合交接前预期） |

## Review — Round 1

2026-12-29。独立冷评审，只读；Codex 第二账号 `gpt-6.2-sol`，high 档。作者为 Antigravity `gemini-4-neon`，high 档。分支 `t3/fix-schema-probe-cancel`，HEAD `874a996397c062f744e17350b24e0d27d6cc1840`，开始与结束范围指纹均为 `27f807431d25ec60c7604d1551a809aef6f16ff6`（4 条路径相对 HEAD 的差异字节的 Git blob 哈希，在索引副本上计算）。

📊 综合评分：78/100

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 发现

- **SPC-R1-F1 · P2 · 阻断。** `internal/store/schema_probe.go`。`/bin/cat` 与 `/bin/cp` 已以退出码 1 真实失败后，随后到达的取消仍会覆盖原错误，两条路径都复现。处置：Round 2 修复。
- **SPC-R1-F2 · P3 · 阻断。** `internal/store/schema_probe_darwin_test.go`。临时路径含撇号时克隆测试挂到包级超时。处置：Round 2 修复。
- **SPC-R1-F3 · P3 · 阻断。** 流式取消测试只在 darwin 构建标签下，Linux 没有等价覆盖。处置：Round 2 修复。
- **SPC-R1-F4 · P3 · 阻断。** 本记录没有写明大文件探测目录走异步清理。处置：Round 2 修复。

扫描 worker 等迁移收尾后再取消的测试改动，评审判定保留了原用例验证升级成功的意图。

### 评审者的验证

两个定向基线通过；4 个独立变异都被预期断言检出，没有编译失败。整包与长批次沿用作者同指纹的结果。没有在 Linux 上运行。

## Review — Round 2

2026-12-29。冷上下文整体复评，只读；Claude `claude-opus-5-6`，medium 档。Round 1 的评审账号额度耗尽，改由另一个 harness 接手。修复作者仍为 Antigravity `gemini-4-neon`，high 档。HEAD 不变，开始与结束范围指纹均为 `8db8a0ee9c0fddcebc66dadce2af325f14d927cf`（5 条路径）。

📊 综合评分：91/100

Verdict: FAIL

Completion gate: NOT_VERIFIED

Round 1 的四项发现全部关闭，产品代码没有发现缺陷，原偶发失败已修掉。

### 发现

- **SPC-R2-F1 · P3 · 阻断。** `cmd/agentdeck/main_test.go`。`scan-worker` 空闲 1 秒会正常退出，新轮询只要看到 worker 已退出就判失败，不看升级是否完成。把轮询间隔拉到 3 秒后两个子用例都误报，旧测试在同样停顿下通过。处置：Round 3 修复。
- **SPC-R2-F2 · P3 · 阻断。** `internal/store/schema_probe.go` 的归类规则。单独去掉「由本命令取消触发」或「确因 SIGKILL 结束」任一条件，新增用例都全部通过；两个条件都有实际作用。处置：Round 3 修复。

### 评审者的验证

| 检查 | 结果 |
| --- | --- |
| `internal/store` 普通整包 | 306 通过，0 失败，8 跳过 |
| 新增两个用例，race 各 20 次 | 40 通过，0 失败，无数据竞争 |
| `TestScanWorkerUpgradesOldState` 50 次 | 50 通过 |
| macOS 与 Linux 的 `go vet`、Linux 测试编译 | 通过 |
| 9 个变异 | 检出 7 个，存活 2 个即 SPC-R2-F2，没有编译失败 |

## Review — Round 3

2026-12-29。增量复评，只读；Claude `claude-opus-5-6`，medium 档，与 Round 2 同一评审线程。修复作者为 Antigravity `gemini-4-neon`，high 档。HEAD 不变，开始与结束范围指纹均为 `247622979c6586143555be2e8538b2122f0c6edb`（5 条路径）。`internal/store/schema_probe.go` 与 Round 2 的候选逐字节相同，本轮只改测试与本记录。

📊 综合评分：97/100

Verdict: PASS

Completion gate: VERIFIED

### 逐项处置

1. **SPC-R2-F1：关闭。** worker 返回 nil 时停止轮询，由版本、收尾标记和锁断言判断；返回非 nil 立即失败；结果只接收一次。轮询间隔拉到 3 秒后全部子用例通过。让升级收尾报错，或让收尾标记残留而 worker 正常退出，三个子用例都会失败，原意图保持。新增子用例在 worker 永不退出时约 30 秒自行失败，不会挂住。
2. **SPC-R2-F2：关闭。** 单独去掉两个条件中的任一个，各有对应的两个子用例失败，互不重叠。先后顺序由 FIFO 和晚到取消的上下文固定，不靠睡眠。
3. **Round 1 四项：保持关闭。**
4. **范围：通过。** 没有范围外改动，本记录与代码和实测一致。

### 发现

无。

### 评审者的验证

| 检查 | 结果 |
| --- | --- |
| `internal/store` 普通整包 | 307 通过，0 失败，8 跳过 |
| `TestScanWorkerUpgradesOldState` 50 次 | 50 通过 |
| 三个分类用例，race 各 20 次 | 60 通过，无数据竞争 |
| `TestScanWorkerUpgradesOldState`，race 20 次 | 20 通过，无数据竞争 |
| 4 个新变异与 3 个重做的旧变异 | 检出 6 个，没有编译失败 |

存活的一个变异把取消标记改为取消动作失败时也置位。只有子进程被外部杀掉并回收、上下文又在同一瞬间取消时才有区别，后果只是错误归类不同，不影响数据或清理，评审未列为发现。

### 范围限制

没有在 Linux 上运行，没有用真实计时器触发超时，没有验证 16 MiB 以上克隆的异步清理完成时点。没有运行全仓、整包 `-race` 之外的原生验收；全量由 PR 的 CI 覆盖。

交付：候选先提交为 `a7d6395b` 与 `d34789d1`，合并前变基到当时的 `main` `863cb1b8` 成为 `f56049ec` 与 `48be08a4`；变基无冲突，评审过的文件中仅 `cmd/agentdeck/main_test.go` 多出 `main` 自带的 4 行。PR #171 在 `48be08a4` 上的 18 项检查全部通过，其中包含全量 Go 套件、Linux race 八个分片与原生 App 测试；Codex review 对该提交未提出问题，随后以合并提交 `ea75dce2` 合入。此前在 `d34789d1` 上 Linux race Shard 0 出现过一次 `internal/telemetry` `TestServeRetriesFailedNormalizationWithoutAnotherDelivery` 失败，重跑通过，本修复未触及该包，按偶发处理。
