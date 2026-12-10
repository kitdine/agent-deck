---
status: historical
topic: antigravity-support
subject: agy-schema-backup
retired: 2026-12-09
---

# 评审记录：antigravity-support / agy-schema-backup

## Round 1 — 2026-12-01

### 📋 代码评审报告：antigravity-support / agy-schema-backup（Slice 1）

📊 综合评分: 86/100

✅ 结论: FAIL

#### 🟡 建议改进（阻塞，必须修复）

- **T1-R1-F1** `[P2]` [store.go:502](../../../../../internal/store/store.go#L502)（关联 [store.go:706](../../../../../internal/store/store.go#L706)、[store.go:442](../../../../../internal/store/store.go#L442)、[quota_antigravity_migration_test.go:235](../../../../../internal/store/quota_antigravity_migration_test.go#L235)） — **新版拒绝 Schema 41 时仍会改写数据库或创建侧车文件**
  - **行为风险**：[store.go:502](../../../../../internal/store/store.go#L502) 先执行侧车准备、权限调整和可写 SQLite 连接（`PRAGMA journal_mode=WAL`），随后才判定 `schema_ahead`。实测复现：(1) 已提交 WAL 夹具被 `state migrate` 拒绝（`41 > 40`）时，主库 SHA-256 被改写且原有 WAL/SHM 消失；(2) DELETE 模式夹具被拒绝后多出三个空侧车。现有测试仅比较单个主库文件字节，未能捕获两类退化。
  - 💡 **定向修复**：将已有 Core 数据库的版本判定移至侧车准备、权限调整和可写 SQLite 连接之前（复用 [store.go:442](../../../../../internal/store/store.go#L442) 稳定只读快照探测，不修改原库且能读到 WAL 中最新提交版本）；回归测试从 `store.Open` / `state migrate` 入口同时覆盖 DELETE 模式与含未 checkpoint 已提交 WAL 的 Schema 41 夹具，逐文件校验主库及 `-wal`/`-shm`/`-journal` 存在性、字节与权限完全不变。
  - **处置**：`-> open`

- **T1-R1-F2** `[P2]` [quota_antigravity_migration_test.go:230](../../../../../internal/store/quota_antigravity_migration_test.go#L230)（关联 [architecture.md:315](../architecture.md#L315)） — **旧版拒绝 Schema 40 的测试仅调用整数比较 `checkSchemaAhead(40, 39)`，未覆盖真实打开入口，且未如实界定已分发历史 v39 二进制与 v40+ 写前拒绝边界**
  - **行为风险**：实测本机已编译的历史 v39 二进制打开 DELETE 模式 Schema 40 库时，虽正确返回 `40 > 39` 退出 1 且拒绝业务写入/迁移，但因其历史可写入口先执行 `PRAGMA journal_mode=WAL` 仍改变了 DELETE 主库文件头字节；而新增测试仅调 `checkSchemaAhead(40, 39)` 无法验证真实打开路径。
  - 💡 **定向修复**：(1) 将测试改为基于真实 Schema 40 SQLite 数据库走真实打开路径（参数化版本上限 `39` 或等价入口）验证返回 `ErrSchemaAhead`、零 DDL/业务行变更且不破坏库内容（同时在修完 `T1-R1-F1` 的写前探测路径下验证主库与侧车字节/存在性零改动）；(2) 在 [architecture.md:315](../architecture.md#L315) 如实界定：v40+ 二进制打开 `>40` 库保证写前文件与侧车字节零改动；已分发的历史 v39 二进制打开 Schema 40 保证拒绝迁移/业务写入/降级/空库覆盖（不再对已发布的旧二进制虚承诺字节级无 WAL 头变更）。
  - **处置**：`-> open`

#### 🟢 优点

- Schema 39 → 40 的 7 条 `ALTER TABLE`、双槽 4 种合法约束、`registered_boot=''` 与按客户端删除触发器与 [architecture.md](../architecture.md) §6 逐字一致，单事务迁移、失败回滚与重试验证扎实。
- 额度持久化准确区分已知 `0%` / 未知占比、空 `resets_at` 往返、余量 `0` / `NULL` 且未知/禁用行不污染 `Prior` 历史。
- Go/Swift Serving 上限 `40`、Foundation Verifier `--recent-limit 6` 与生产契约一致；便携备份导出与恢复共用清理函数覆盖 6 张本机额度表与 `quota.statusline*`，三端 `origin_overrides` 往返完整。

#### 📝 总结

- **Reviewed state**: `HEAD=7f23488ffa0149d12a14383fea4e78b2f6584a6e`, Slice 1 (`agy-schema-backup`) working tree 25 files (`23 M + 2 ??`), content SHA-256 `58aa7e4b9b96eb543f755c0ac018725fdf7678d5e98c343c0247141a0448da91`。
- **Reviewer / Method / Scope**: 冷上下文独立代码评审（`codex` / `gpt-6.2-astra @ high + priority`，由 Decisions API `gpt-6-luna` 选型，异模型审计 `gpt-6.2-sol` 产出）；主控核验后落盘。Target Class: `Production Code & Tests`。
- **Evidence**: 独立复跑切片 1 四包 Go 定向测试 + CLI 契约测试（`-count=1`，无更新变量）、`make vet`、`check-privacy.sh`、`make check-whitespace`、`git diff --check`、隔离 Swift `DesktopWireTests`/`DesktopRefreshCoordinatorTests`（114/114）、`AgentDeckFoundationVerifier` 与 `verify.swift` 均通过；另独立构建 CLI 实测 `41 > 40` 与 `40 > 39` 复现两项 P2。
- **裁决说明**：存在 2 项 P2（`T1-R1-F1` 真实写前拒绝缺陷、`T1-R1-F2` 真实打开路径测试缺口与历史 v39 边界澄清），依零延期规则裁决为 `FAIL`，定向修复后进入 Round 2 复评。
- **Completion gate**: `NOT_VERIFIED`

---

## Round 2 — 2026-12-01

### 📋 代码复评报告：antigravity-support / agy-schema-backup（Slice 1）

📊 综合评分: 90/100

✅ 结论: FAIL

#### 🟡 建议改进（阻塞，必须修复）

- **T1-R2-F1** `[P2]` [schema_probe.go:63](../../../../../internal/store/schema_probe.go#L63)（关联 [store.go:514](../../../../../internal/store/store.go#L514)） — **非空回滚日志阻断受支持数据库打开与 SQLite 崩溃恢复**
  - **行为风险**：`schemaProbeSnapshot` 只要发现 `-journal` 文件大小非零，即返回 `active rollback journal`。正常 `store.Open`/`store.OpenExisting` 必须先通过此探测，导致两类合法受支持 Schema 40 场景均被拒绝：(1) `journal_mode=PERSIST` 正常提交关闭后留下非空全零头 `-journal`（实测 21,032 字节），`state migrate` 退出 1；(2) DELETE 模式未提交写进程崩溃后留下可恢复热日志（实测 9,728 字节，头 `d9d505f920a163d7`），`state migrate` 退出 1，阻断 SQLite 正常崩溃恢复（正常 SQLite 恢复后 `integrity_check=ok` 且版本仍为 40）。
  - 💡 **定向修复**：在私有快照目录中同时克隆/复制 `-journal`（以及存在的 `-wal`），由 SQLite 在**私有副本**上打开并完成热日志回滚或忽略失效 PERSIST 日志，从而判定恢复后的已提交 `user_version`；同时保持原始主库及 `-wal`/`-shm`/`-journal` 零改动（包括超前 Schema 41 带热日志或 PERSIST 日志的拒绝场景）。补齐 `PERSIST` 提交后非空日志与 DELETE 崩溃热日志两类回归用例。
  - **处置**：`-> open`

#### ✅ 上轮问题闭合

- **T1-R1-F1** `-> fixed`：实测 `store.Open`、`store.OpenExisting` 与真实 CLI `state migrate` 在 Schema 41 × DELETE / 未 checkpoint WAL 矩阵下均退出 1 并报告 `41 > 40`，主库及 `-wal`/`-shm`/`-journal` 存在性、SHA-256 与权限零改动，同进程 POSIX 锁保留（[store.go:512](../../../../../internal/store/store.go#L512)、[quota_antigravity_migration_test.go:239](../../../../../internal/store/quota_antigravity_migration_test.go#L239)、[sqlite_lock_unix_test.go:128](../../../../../internal/store/sqlite_lock_unix_test.go#L128)）。
- **T1-R1-F2** `-> fixed`：已改用真实迁移的 Schema 40 数据库以版本上限 `39` 走真实打开路径覆盖 DELETE/WAL 两种模式，且 [architecture.md:315](../architecture.md#L315) 如实界定已发布历史 v39 二进制的边界并通过 `check-topic-docs.sh`（[quota_antigravity_migration_test.go:230](../../../../../internal/store/quota_antigravity_migration_test.go#L230)）。

#### 📝 总结

- **Reviewed state**: `HEAD=7f23488ffa0149d12a14383fea4e78b2f6584a6e`, Slice 1 (`agy-schema-backup`) working tree 31 files (`28 M + 3 ??`), content SHA-256 `b2eaca0eb07f26d9336654b7df7ce6d00e64b7ff12d9cf643ab8799f8a5f5e06`。
- **Reviewer / Method / Scope**: 冷上下文独立复评（`codex` / `gpt-6.2-astra @ medium + priority`，由 Decisions API `gpt-6-luna` 选型）；主控核验后落盘。Target Class: `Production Code & Tests`。
- **Evidence**: `./internal/store` 全包与三项 CLI 定向回归（含 `TestStateMigrateTextAndJSONUpgradeSchema12`）及 `check-topic-docs.sh` 均通过，复核前/后指纹一致；独立 CLI 实测复现 `PERSIST` 非空日志与 DELETE 热日志被拒。
- **裁决说明**：Round 1 两项 P2 已全部闭合，但新增 1 项 P2（`T1-R2-F1`），依零延期规则裁决为 `FAIL`，升级至 `gpt-6.2-astra @ xhigh + priority` 执行定向修复后进入 Round 3 复评。
- **Completion gate**: `NOT_VERIFIED`

---

## Round 3 — 2026-12-01

### 📋 代码复评报告：antigravity-support / agy-schema-backup（Slice 1）

📊 综合评分: 100/100

✅ 结论: PASS

#### ✅ 上轮问题闭合

- **T1-R2-F1** `-> fixed`：`schema_probe.go` 现将主库及存在的 `-wal`、`-journal` 一并克隆/复制到 `0600` 可写私有快照目录，持锁路径校验文件身份/大小/mtime、无锁路径额外复读哈希，由 SQLite 在私有副本以 `mode=rw` 完成回滚日志恢复后再读取 `PRAGMA user_version` 并清理目录（[schema_probe.go:28](../../../../../internal/store/schema_probe.go#L28)、[schema_probe.go:87](../../../../../internal/store/schema_probe.go#L87)、[store.go:454](../../../../../internal/store/store.go#L454)、[store.go:512](../../../../../internal/store/store.go#L512)）。新增 8 项回归测试矩阵（[quota_antigravity_migration_test.go:362](../../../../../internal/store/quota_antigravity_migration_test.go#L362)）及复评独立探针实测覆盖 `PERSIST` 零头日志、`DELETE` 崩溃热日志（`d9d505f920a163d7`）、`TRUNCATE` 零字节日志以及未 checkpoint WAL + 遗留零头日志共存：Schema 40 均正常恢复打开且 `integrity_check=ok`，Schema 41（含 `0400` 只读源库与日志）均返回 `ErrSchemaAhead` 且源文件与全部 sidecar 存在性、SHA-256、权限零改动。

#### 📝 总结

- **Reviewed state**: `HEAD=7f23488ffa0149d12a14383fea4e78b2f6584a6e`, Slice 1 (`agy-schema-backup`) working tree 31 files (`28 M + 3 ??`), content SHA-256 `3d08146eadd51b714a4f4b0ee9bb74a18df97a8c464914a742a439a2852656dd`。
- **Reviewer / Method / Scope**: 冷上下文独立复评（`codex` / `gpt-6.2-astra @ high + priority`，由 Decisions API `gpt-6-luna` 选型）；主控核验后落盘。Target Class: `Production Code & Tests`。
- **Evidence**: Round 3 独立复跑 `./internal/store` 全包（含同进程 POSIX 锁保留）、CLI 升级/Serving 契约回归与 TRUNCATE/WAL+stale-journal 探针全部通过，且复核前后候选指纹完全一致；Round 1 的隔离 Swift 测试（114/114）、Foundation Verifier 与 `verify.swift` 证据在未变动 Swift/fixture 上持续有效。
- **Post-PASS 全包门禁捕获（阻塞 `VERIFIED`）**：PASS 后执行 `./internal/quota ./internal/desktop ./internal/backup` 整包回归时，`internal/desktop`（33.3s）与 `internal/backup`（142.4s）全绿，但 `internal/quota` 中 9 组现有 Claude 本地额度测试失败（`claude_local_commit_test.go`、`claude_schedule_test.go`、`sample_test.go`、`refresh_test.go`）：`store.go:170` 在切片 1 将零值 `resets_at` 改为写入 `""` 后，[claude_schedule.go:35](../../../../../internal/quota/claude_schedule.go#L35) 仍直接 `time.Parse(timeLayout, reset)` 导致 `parsing time "" as RFC3339Nano` 报错（`T1-R3-G1` `[P1]`）。该回归须在提交前修复并通过 `./internal/quota` 全包验证与 Round 4 复评。
- **裁决说明**：Round 3 精准复评确认 `T1-R2-F1` 闭合，但 PASS 后整包门禁捕获现有 `internal/quota` 回归（`T1-R3-G1`），撤回门禁放行并进入定向修复与 Round 4 复评。
- **Completion gate**: `NOT_VERIFIED`

---

## Round 4 — 2026-12-01

### 📋 代码复评报告：antigravity-support / agy-schema-backup（Slice 1）

📊 综合评分: 100/100

✅ 结论: PASS

#### ✅ 上轮问题闭合

- **T1-R3-G1** `-> fixed`：[claude_schedule.go:35](../../../../../internal/quota/claude_schedule.go#L35) 已改为调用 `parseOptionalQuotaTime(reset)`，空串 `""` 与旧版零值 `0001-01-01T00:00:00Z` 统一解析为 `time.Time{}`，保持窗口相等性、跨重置判断与重试语义一致，同时非法非空时间仍报错。跨 `internal/` 与 `cmd/` 独立审计 `resets_at`、`observed_reset_at`、`credits_observed_at`、`prior_observed_at` 的全部 SQL 读取路径，确认无遗漏的空串解析失败点。

#### 📝 总结

- **Reviewed state**: `HEAD=7f23488ffa0149d12a14383fea4e78b2f6584a6e`, Slice 1 (`agy-schema-backup`) working tree 32 files (`29 M + 3 ??`), content SHA-256 `cb7be2e4bf308b5ed371d56a7358dce3b689256d86ba5f5bea83713fab75165b`。
- **Reviewer / Method / Scope**: 冷上下文独立复评（`codex` / `gpt-6.2-astra @ medium + priority`）；主控核验后落盘。Target Class: `Production Code & Tests`。
- **Evidence**: Round 4 独立复跑 `scripts/run-go-test.sh ./internal/quota -count=1` 全包通过（104.456s），复核前后指纹完全一致；同基线已通过 `./internal/store`、`./internal/desktop`（33.347s）、`./internal/backup`（142.424s）、CLI 升级/Serving/性能契约回归、隔离 Swift 测试（114/114）、`AgentDeckFoundationVerifier`、`verify.swift`、`make vet`、`check-privacy.sh`、`make check-whitespace`、`git diff --check`、`check-topic-docs.sh`、`check-docs.py` 与 `check-review-records.py`。
- **裁决说明**：全部阻塞发现（`T1-R1-F1`、`T1-R1-F2`、`T1-R2-F1`、`T1-R3-G1`）均已闭合，四个受影响 Go 包及 Swift/契约套件全部通过，裁决为 `PASS`。
- **Completion gate**: `VERIFIED`
