---
status: historical
retired: 2026-12-16
created: 2026-12-09
---

# 缺陷：身份刷新争用下的 StatusLine 采集测试在竞态运行中偶发超时

Beads `ad-bug-statusline-capture-identity-refresh-race-flake`。v0.10.0，P3，Lane A。
分支 `t3/statusline-capture-race-flake-fix`，基线 `72bf95eaf228271392bf61d181b409753831aeee`。

## 现象

2026-12-09 `main` 分支 CI 运行 `48149359737`（提交 `72bf95ea`）的 Go race (0) 分片中，`internal/quota` 的 `TestStatusLineCaptureContendsWithClaudeIdentityRefresh` 在 `internal/quota/claude_local_commit_test.go:413` 失败，报错：

```text
claude_local_commit_test.go:413: outcome=0 expected=1: context deadline exceeded
```

失败点位于身份刷新提交（`ApplyClaudeIdentity` 返回 `WriteCommitted`）之后的第二次 `capture.RecordStatusLineCapture` 调用（期望 `WriteDropped`，实际得到 `WriteUnresolved` 与 `context.DeadlineExceeded`）。该用例自 2026-11-29（提交 `e06709eb`）引入后未修改；同提交 Release Preflight 与另一 race 分片均通过。

在本机隔离基线（Go 1.27.4、`darwin/amd64`、隔离 `HOME`/`TMPDIR`/`GOCACHE`）直接复现：

- 基线竞态运行 `scripts/run-go-test.sh ./internal/quota -run '^TestStatusLineCaptureContendsWithClaudeIdentityRefresh$' -race -count=10`：10 次中失败 2 次，均在 `claude_local_commit_test.go:413` 报 `outcome=0 expected=1: context deadline exceeded`，单次耗时 `4.09s`–`6.27s`，退出码 1。
- 基线非竞态对照 `scripts/run-go-test.sh ./internal/quota -run '^TestStatusLineCaptureContendsWithClaudeIdentityRefresh$' -count=10`：10/10 全部通过，单次总耗时 `0.49s`–`0.61s`（含 40 步核心库建表迁移与首次 200ms 争用等待），退出码 0。

## 根因

分类：测试缺陷（墙钟时限耦合，非生产时限不足或锁泄漏）。

1. **生产契约确认**：`RecordStatusLineCapture`（`internal/quota/identity_reconfirmation.go:184`）固定通过 `quotaWrite(ctx, 200*time.Millisecond, ...)` 写入，与 `cmd/agentdeck/quota_capture.go:43`（`quotaCaptureStoreTimeout = 200 * time.Millisecond`）及 `cmd/agentdeck/quota_capture.go:38-42` 注释写明的 Claude 采集尽力而为契约一致（`docs/specs/cli-manual.md:1175` 是 Antigravity 采集的同类条款）；生产上每次采集都是独立进程并冷开核心库（`cmd/agentdeck/quota_capture.go:118`、`internal/quota/statusline.go:152`），「连接被丢弃后同一连接池第二次冷建」只在测试里出现；当 `!refresh` 写操作耗尽截止时间时，`cleanupImmediate`（`internal/quota/identity_write.go:46-57, 163-188`）按既有设计标记 `driver.ErrBadConn` 并立即关闭连接，避免在清理阶段继续拖延用户状态栏刷新。`ApplyClaudeIdentity` 在 `writeImmediate` 返回前已完成 `COMMIT`、`cleanupImmediate` 与 `conn.Close()`，释放了 SQLite 写锁，不存在锁残留。
2. **测试失效机理**：用例打开独立连接池 `captureCore` 后，首次 `capture.RecordStatusLineCapture`（第 405 行）在刷新事务持锁期间故意耗尽 200ms 期限，触发 `cleanupImmediate` 将 `captureCore.DB` 唯一的连接标记为 `driver.ErrBadConn` 并销毁。刷新提交后，第二次 `capture.RecordStatusLineCapture`（第 412 行）在 200ms 真实墙钟预算内调用 `s.db.Conn(ctx)`，被迫冷建一条新的 `modernc.org/sqlite` 连接、执行 DSN pragma、读取/设置 `PRAGMA busy_timeout`、`BEGIN IMMEDIATE` 并查询 `readClaudeContext`。在 `-race` 模式下，纯 Go 转译的 `modernc.org/sqlite` 受竞态插桩开销影响约慢 10 倍（即便按本机 `-race` 约为 CI 2 倍折算，CI 节点瞬时 CPU/IO 抖动仍可使冷连接打开与查询越过 200ms 墙钟）。此外，刷新协程 `ApplyClaudeIdentity` 自身使用 1s 墙钟 `refreshWrite` 预算，在重度 CPU 争抢下同样可能被墙钟误伤。
3. **与历史同类修复一致**：`docs/archive/fixes/quota-capture-200ms-test-flake.md`（提交 `a472815e`）与 `internal/quota/refresh_write_test.go`、`internal/quota/antigravity_statusline_test.go` 均通过 Go `testing/synctest` 虚拟时钟隔离 200ms 生产期限，同时保留生产代码与真实 200ms 契约不变。

## 修复边界

- 仅修改 `internal/quota/claude_local_commit_test.go` 中的 `TestStatusLineCaptureContendsWithClaudeIdentityRefresh`：
  - 将用例主体包裹在 `synctest.Test` 虚拟时钟气泡内，使 `RecordStatusLineCapture` 的 200ms 写入预算与 `ApplyClaudeIdentity` 的 1s 刷新预算按虚拟时钟推进，不受 `-race` 插桩与宿主机 CPU/IO 抖动干扰。
  - 参照提交 `a472815e`，因 `store.Open` 会调用 `primeServingReadPool` 在气泡内预热全局 `processReadPools`，在进入气泡前及气泡退出前调用 `store.CloseReadPools()`，确保所有 `database/sql` 连接池及其后台 `connectionOpener` 协程在同一气泡边界内干净回收。
- 首次采集与仍持锁的刷新事务争用，用例断言采集返回 `WriteUnresolved` 且错误非空。刷新返回 `WriteCommitted` 后，用例断言旧身份的第二次采集返回 `WriteDropped`，并核对 `capture.Windows` 为空。前述 200ms 截止时间耗尽和随后冷建连接是 Darwin 上的故障诊断；断言只检查这些可观察结果。
- 不修改任何生产代码、`200ms` 生产默认值或其他测试文件。

## 验证

候选以基线 `72bf95eaf228271392bf61d181b409753831aeee` 加 `internal/quota/claude_local_commit_test.go`（blob `4360385c8a172a1abc063dd2c3108cde00c21192`，二进制 diff SHA-256 `c64097074e3b1d25855b3f910fde10a4ecbe5ac587723acf4c9869d823fe3180`）标识。全部测试在 Go 1.27.4、`darwin/amd64` 下通过 `scripts/run-go-test.sh` 执行，且 `HOME`、`TMPDIR`、`GOCACHE` 均指向新建隔离临时目录，未读写本机真实状态。

- **50 次竞态重复**：`scripts/run-go-test.sh ./internal/quota -run 'TestStatusLineCaptureContendsWithClaudeIdentityRefresh' -race -count=50`，50/50 通过（总耗时 `535.660s`，单次在宿主机波动下最高达 `23.91s` 仍零超时失败），退出码 0。
- **人为加压竞态重复**：在 2 个并发后台 CPU 满载进程叠加 `-cpu 1` 下执行 `scripts/run-go-test.sh ./internal/quota -run 'TestStatusLineCaptureContendsWithClaudeIdentityRefresh' -race -cpu 1 -count=20`，20/20 通过（总耗时 `225.954s`，单次峰值 `26.02s`），退出码 0。
- **包内无筛选回归**：`scripts/run-go-test.sh ./internal/quota`，全部通过（总耗时 `347.588s`），退出码 0。
- **变异核对**：临时修改 `internal/quota/identity_reconfirmation.go` 的 `RecordStatusLineCapture`，绕过 `CaptureBlocked` 门禁与 `claudeBaselineEvidence` 不匹配丢弃逻辑后运行 `scripts/run-go-test.sh ./internal/quota -run '^TestStatusLineCaptureContendsWithClaudeIdentityRefresh$'`，用例正常编译并在 `claude_local_commit_test.go:428` 触发 `--- FAIL: TestStatusLineCaptureContendsWithClaudeIdentityRefresh`（`outcome=2 expected=1: <nil>`），退出码 1；随后立即恢复 `internal/quota/identity_reconfirmation.go` 并确认其 diff 为 0 字节。

## Round 1 — 2026-12-09

### 📋 独立评审与定向运行验证

📊 综合评分 9/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-statusline-race-flake-review-01`。Claude Code 在独立冷上下文评审，实际模型 Claude Opus 5.5，effort 按派发配置为 high，作者是 Antigravity Gemini 4 Neon。工作区 HEAD `72bf95eaf228271392bf61d181b409753831aeee`，`internal/quota/claude_local_commit_test.go` blob `4360385c8a172a1abc063dd2c3108cde00c21192`，送审时修复记录 blob `6b56ea1b4a3c2fe4b293124fea820f7ed7bf1f3c`，均与送审值一致。差异只有测试文件，没有生产代码改动。没有 P1 或 P2 发现。一项只涉及本记录引用的 P3 已在登记本轮时关闭。

### 根因归类

判定为测试缺陷，不是生产时限不足。

- 评审在临时副本里加打点核实了链路：第一次采集的 `BEGIN IMMEDIATE` 被刷新事务挡住，到时限后返回上下文错误；清理时 `cleanupImmediate` 在 `PRAGMA busy_timeout=0` 这一步已越过时限，把连接标记为 `driver.ErrBadConn` 并丢弃（`internal/quota/identity_write.go:163-188`）；第二次采集进入时连接池为空，只能在 200ms 预算内冷建连接，在 `-race` 和 CI 负载下可能超过墙钟 200ms。
- 生产路径里没有「同一连接池第二次采集」：`cmd/agentdeck/quota_capture.go:109-118` 每次状态栏调用都是新进程，在 `quotaCaptureStoreTimeout` 内执行 `store.OpenExistingCurrent`，之后 `internal/quota/statusline.go:152` 只调用一次 `RecordStatusLineCapture` 并忽略返回结果。身份刷新持锁期间丢一次采样属于 `quota_capture.go:38-42` 写明的尽力而为契约。
- 生产写入预算在 `identity_reconfirmation.go:184` 仍是 200ms，没有改动。

### 改用虚拟时钟后的保护

用例主体逐字未变，只是包进 `synctest.Test` 并加上前后两处 `CloseReadPools`。三组断言都在：持锁期间的采集返回 `WriteUnresolved` 且带错误；刷新返回 `WriteCommitted`；刷新后旧身份的采集返回 `WriteDropped` 且 `Windows` 为空。唯一失去的覆盖是不经过时钟的纯 CPU 层面变慢，这正是本次要消除的偶发来源。

### `synctest` 气泡的用法

- 气泡内的协程都能持久阻塞：刷新协程阻塞在气泡内创建的通道上，`database/sql` 的 `connectionOpener` 属于气泡内打开的 DB，modernc 的 `interruptOnDone` 在 `select` 里等 `ctx.Done()`。
- darwin 上 SQLite 的 busy 等待经 `vendor/modernc.org/libc/libc_darwin.go:186-191` 的 `Xusleep` 调用 `time.Sleep`，在气泡内走虚拟时间。CI 的 `go_checks` 和 `race` 都跑在 `macos-15`。
- 进入气泡后的 `defer store.CloseReadPools()` 是必需的，否则全局读连接池的后台协程会让 `synctest.Test` 无法退出。写法与 `refresh_schedule_test.go:333` 一致。`internal/quota` 没有 `t.Parallel()`，清理全局连接池不影响别的用例。

### 🟡 发现

- **SLR-R1-F1 · P3 · 只涉及文档 · 已关闭**：根因第 1 条把 `docs/specs/cli-manual.md:1175` 引作 Claude 采集的尽力而为契约依据，而该处讲的是 `quota capture --client antigravity`。主控在登记本轮时把引用改为 `cmd/agentdeck/quota_capture.go:38-42`，保留 manual 引用并注明它是 Antigravity 的同类条款，另补一句生产上每次采集都是独立进程。测试文件的 blob 不变。

### 证据

环境：Go 1.27.4，darwin/amd64，HOME、TMPDIR、GOCACHE、CLAUDE_CONFIG_DIR 都指向新建的隔离目录。变异在独立副本中逐个从干净状态施加，判定以 `--- FAIL` 行为准，并确认没有 `build failed`。

| 对象 | 命令 | 结果 |
| --- | --- | --- |
| 候选 | `scripts/run-go-test.sh ./internal/quota -run 'TestStatusLineCaptureContendsWithClaudeIdentityRefresh' -race -count=10` | 退出 0，10/10 通过，包用时 82.710 秒 |
| M0 未变异对照 | `scripts/run-go-test.sh ./internal/quota -run '^TestStatusLineCaptureContendsWithClaudeIdentityRefresh$'` | 通过，退出 0 |
| M1b 同时绕过采集门禁与基线不匹配检查 | 同上 | `--- FAIL`，`claude_local_commit_test.go:428: outcome=2 expected=1`，退出 1 |
| M2 采集写入时限改为 0 | 同上 | `--- FAIL`，`:428: outcome=0 expected=1: context deadline exceeded`，退出 1 |
| M3 刷新在使身份失效的提交后仍占写锁 | 同上 | `--- FAIL`，`:428: outcome=0 expected=1: context deadline exceeded`，退出 1 |
| M5 采集时限调到 10s | 同上 | `--- FAIL`，`:423: outcome=0 expected=2: context deadline exceeded`，退出 1 |
| M1a 只绕过采集门禁 | 同上 | 通过，退出 0：基线不匹配检查仍会丢弃旧身份采样 |
| M1c 只忽略基线不匹配 | 同上 | 通过，退出 0：门禁仍会丢弃旧身份采样 |

### 未审范围

- 没跑整包、全仓、其他包的 race 和 Swift。作者记录的 50 次 race、加压 20 次和整包回归没有复跑。
- 没在 Linux 上实测。Linux 上 busy 等待走真实 `nanosleep`，断言按代码推断仍成立；CI 不在 Linux 上跑 Go 测试。
- 范围外的观察：M1a 和 M1c 显示采集门禁与基线比对在这个用例里互为冗余，任何一个单独失效都抓不到。用例主体与基线逐字相同，这是既有的测试强度问题，不属于本次修复范围，另记 Beads 跟进。
- CI 运行 `48149359737` 的原始日志没有读取。

### 门禁

主控登记 CEv1：WorkUnit `fix:statusline-capture-identity-refresh-race-flake`，必需判据 `independent-review`，内容状态 `fix:statusline-capture-identity-refresh-race-flake:state:99c2708c61aa2fb303583c739028f77b35174264d5c8bf20c313df411ada975c`。该摘要是一行「路径 blob」文本 `internal/quota/claude_local_commit_test.go 4360385c8a172a1abc063dd2c3108cde00c21192` 加换行的 SHA-256，基于 HEAD `72bf95eaf228271392bf61d181b409753831aeee`。写入后查询门禁，唯一的必需判据有绑定该状态的通过证据，结果为 VERIFIED。全量套件尚未在这一内容上运行，留给提交后的 CI。
