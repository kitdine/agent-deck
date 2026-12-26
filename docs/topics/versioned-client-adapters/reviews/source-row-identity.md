---
status: active
topic: versioned-client-adapters
subject: source-row-identity
---

# source-row-identity 任务评审

## Round 1 — 2026-12-20

# 评审：versioned-client-adapters / source-row-identity（任务 3）R1

## 评审元数据

- 评审对象：任务 3 `source-row-identity`，与任务 4 `client-scoped-ownership` 合成一个候选（共用 41→42 迁移）。任务 4 的结论另见 `client-scoped-ownership.md`。
- 判据：`docs/topics/versioned-client-adapters/tasks.md` 第 3 节，`architecture.md` 的「来源键」「会话身份」「重放」「持久化」「备份」各节。主控裁定 1–4 及全版本不撤回规则作为已定前提，不据此下发现。
- 评审方法：冷上下文、只读。逐文件阅读 `git diff HEAD`（迁移、`source_row_identity`、`usage_correction_evidence`、`replay_pending`、备份校验、`usage.go` 读写路径、Go/Swift schema 上限与夹具、全部新增和被修改的测试），对照设计条款；用 sqlite3 单独验证 `usage_replay_pending` 的 AUTOINCREMENT 代号在 upsert 下单调递增；按任务 3 验证清单跑定向 Go 测试，再对 `internal/usage`、`internal/store` 整包复核既有测试；Swift 夹具校验器单独运行。未修改工作树任何受跟踪文件，未写 Beads/CEv1。
- 实际 harness / 模型 / 档位：Claude Code（T3 Code 委派的评审子代理）/ Claude Opus 5.5（`claude-opus-5-5`）/ 会话默认档位。
- 分支与 HEAD：`t3/versioned-client-adapters`，HEAD `9aaa0a93`。
- 候选指纹（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）：开始 `ed1312337f5068ee9f25d7b938ffb14ef22d4b31`，结束 `ed1312337f5068ee9f25d7b938ffb14ef22d4b31`，评审期间未变。

## 逐项核对

1. **迁移 41→42。** 每步一个事务（`internal/store/migrations.go` 的 `migrate`），语句与 `backfillSourceRowIdentity` 失败即回滚、版本号最后写。四列、证据表（`(client,kind,evidence_key)` 主键、`evidence_version`）、待办表（`(client,domain,target_kind,target_key)` 唯一，`domain='usage'` 约束）与设计一致；同步 `DROP TRIGGER telemetry_jsonl_retracts_otel`，新建库同样经过这一步。回填只读库内 `usage_events` 客户端集合、保留键形与 `agy:` 身份（`sourceid.ParseStored`，Home 为空，不猜根），冲突和无事件行留空；按来源行走 `usage_events_source` 索引，`ADD COLUMN` 带常量默认值，不重写大表、不打开来源。`coreProofSchema` 对版本 ≥42 要求四个 TEXT 列、两表齐全且旧触发器不存在，否则 `ErrUnknownSchema`。中断、重进、只读旧库、超前库均有测试并通过。
2. **来源行身份与客户端限界。** 新写入与 `checkpointOnly`、无变化覆盖、无库存号的标注路径都经 `FillUsageSourceIdentity`，带「无他端事件」「`agy:` 只能是 antigravity」「已有值不覆盖」条件，不打开正文（`TestSourceRowDiscoveryLabelsUnchangedCheckpointWithoutOpeningBody`）。`rebuildSessions` 三个分支的起始时间都按客户端限定；`readTelemetrySourceThreads`、`UnassessedSources`、`SaveSourceThreadIdentities`、`FindCommittedUsage` 改为限定 `client='codex' AND source_kind='transcript'`。`Inventory` 对客户端为空的旧行放宽了待办匹配，但最终用发现得到的 `entry.Client` 过滤（`slices.Contains(previous.replayClients, entry.Client)`），不会把他端待办算到本端；预审的 F2 已无实际影响。
3. **重放待办代次。** 同原因同摘要不增代、新原因或新摘要分配新代号（AUTOINCREMENT，删除后重建也不复用，已用 sqlite3 验证）；`CompleteUsageReplay` 只按捕获代删除，源级有更新请求时不把会话标完成；会话重试只为缺行成员补建、不覆盖已有源级证据（预审 F1 已修，`TestSourceRowSessionReplayRetryPreservesNewerSourceEvidence`）。`DomainSession` 返回 `ErrReplayDomainUnsupported`。生产代码目前没有 `MarkReplay`/`MarkSessionReplay` 调用者，待办路径只由测试驱动，这与任务 2/3 的接线范围一致。
4. **`CompleteUsageReplay` 写死默认注册表（预审 F3，作者保留现状）。** 生产路径只用 `ingest.DefaultRegistry()`，且生产中没有任何会话级登记调用；不存在会话待办由非默认注册表登记、却由默认注册表清除的真实调用路径。作者保留现状的依据成立，本轮不下发现。T3/T8 若引入独立注册表，需要在接线时一并提供 `(*Registry).CompleteUsageReplay`。
5. **备份与恢复。** 新表新列随快照往返；`validatePortableUsageEvidence` 在导出和恢复两侧都校验别名、脱离、待核引用与客户端一致、待办 JSON 结构、来源行客户端/种类一致；清空待核 `read_generation` 并升版本，迫使重新取证。schema 41 旧备份恢复后经迁移补齐身份（`TestBackupRestoreUpgradesSchema41SourceIdentity`）。`internal/backup` 整包通过。
6. **schema 上限联动。** Go `CurrentSchemaVersion=42`、`compatibleServingCoreSchema` 对 42 只接受同版本；Swift `maximumSupportedCoreSchema=42`，`compatibleCoreSchema` 保留 40→41 分支、不给 41→42 放行；首个超前值滚动到 43；`serving_cache.go` 的保留分支仍只针对 40→41；`desktop/fixtures/v1/*`、`synthetic-snapshot.json`、`AgentDeckFoundationVerifier` 断言同步。`doctor`、`identity_snapshot`、`main.go`、`serving_generation`、`session_origin_derive` 都引用常量。`TestAntigravityProofServingGenerationBoundaries`、`TestCanonicalFixturesAreReproducibleProducerOutput`、`TestSnapshotPerformanceContractSyntheticCorpus`、两个 `TestStoredOnlyCoverage*`、`TestNativeServingReaderSupportsCurrentCoreSchema` 均实际运行并通过；`verify.swift` 校验 5 个夹具通过。
7. **不撤回。** 迁移、身份标注、备份恢复和待办清除都不删除用量事件；待办在场时重置跳过整源删除。非待办重置的 `DELETE FROM usage_events WHERE source_path=?` 是基线既有、按分工归任务 5；它和任务 4 新准入门组合出的撤回见 `VCA-T4-R1-F1`。

## 发现

### VCA-T3-R1-F1（P1）：既有用例 `TestReplayMarkersPersistOnlyTheUsageClosureInTheCoreTransaction` 在候选上失败

- 位置：`internal/usage/format_registry_test.go:196`（断言）；行为变化来自 `internal/ingest/replay_pending.go:13-25`（`MarkReplay` 改写 `usage_replay_pending`，不再写 `parser_version=-1`），以及从 `internal/ingest/replay.go` 删除的旧实现。
- 事实：该用例仍断言 `MarkSessionReplay` 后 Claude A 的 `parser_version` 变为 `replayParserVersion`（-1），实际仍是 16，报 `a.jsonl version = 16, want -1`。单独重跑同样失败，是确定性失败。作者为任务 3 跑的选择器 `SourceRow|Checkpoint|Inventory` 不含它，但任务 2 的 `Replay` 选择器与全量套件都会跑到它。
- 为什么是问题：套件变红，PR CI 无法通过。这条用例原本保护「只登记 A 的用量闭包、B 与会话域不动、回滚无痕、重放净变零」，候选把机制换成待办表后，没有把这些保护迁移到新的观测点，旧断言就此作废。
- 触发：`scripts/run-go-test.sh ./internal/usage/... -run 'TestReplayMarkersPersistOnlyTheUsageClosureInTheCoreTransaction'`，或任何包含该用例的 CI。
- 修法方向：把版本号断言改成核对 `usage_replay_pending` 的行（只有 Claude A 的会话与源目标、回滚后无行、重复登记同代），保留其余库存与重放净变零断言；不要整段删除。

### VCA-T3-R1-F2（P2）：分块首导时 `format_id` 取决于末块是否还有事件，与单事务导入不一致（既有用例失败）

- 位置：`internal/usage/usage.go:2071-2076`（只在 `len(p.events) != 0 || len(p.codexResponses) != 0` 时写 `format_id`），与 `internal/usage/source_pipeline.go` 的 `publishPrefix`（前面各块提交后把 `p.events` 截到末块）组合。
- 事实：`TestLargeFirstImportBlocksMatchSingleTransaction`（`internal/usage/source_pipeline_test.go:172`）整包运行与单独重跑都失败：分块导入得到 `format_id=''`，单事务导入得到 `format_id=codex-rollout/v1`，其余列逐字相同。
- 为什么是问题：设计要求「格式号只在实际识别成功时写」，这条来源已经识别并导入了 900 条用量，却因为分块位置留空，同一来源的持久化身份随写入路径而变。今天空值按默认格式处理，所以计量不受影响；但这条用例专门保护「分块提交与单事务提交结果相同」，它现在是红的，CI 不能通过。T2 以后按 `format_id` 选格式时，这类行还会被误当成「未识别」。
- 触发：首次导入的大 rollout，事件与工具行合计超过 `writeTxRows`，且末块没有事件。冷启动首导真实存在。
- 修法方向：判断「是否识别出格式」改用本次准备阶段的事实（如解析出的事件总数或 `r["imported"]`），或在 `publishPrefix` 截断前记下来；不要用末块剩余事件判断。修好后这条既有用例应原样通过。

## 所跑命令与结果

测试一律经 `scripts/run-go-test.sh`，HOME 与 TMPDIR 指向临时目录（`/private/tmp/vcar.*`），`GOTOOLCHAIN=local`。评审期间 mise 把 Go 从 1.27.4 换到了 1.27.5，前几轮用 1.27.4，复核和整包用 1.27.5。

| 命令 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh ./internal/sourceid/... ./internal/ingest/... ./internal/telemetry/... ./internal/backup/...`（小包整包） | 全部 ok（backup 553s） |
| `scripts/run-go-test.sh ./internal/store/... -run 'Migrat\|Schema\|SourceIdentity\|SourceRow\|Backfill\|TestAntigravityProofServingGenerationBoundaries\|Telemetry\|Settle\|Ownership'` | ok |
| `scripts/run-go-test.sh ./internal/store/...`（整包复核） | ok（104s） |
| `scripts/run-go-test.sh ./internal/usage/... -run 'SourceRow\|Checkpoint\|Inventory\|Session\|CrossClient\|Telemetry\|Format\|Replay\|ParserVersion\|Rollout\|SourceIdentity'` | FAIL：`TestReplayMarkersPersistOnlyTheUsageClosureInTheCoreTransaction`、`TestRolloutCanonicalUnregisteredFactPreventsOTelDuplication` |
| `scripts/run-go-test.sh ./internal/usage/...`（整包复核） | FAIL：上面两条加 `TestLargeFirstImportBlocksMatchSingleTransaction`；三条单独重跑都是确定性失败 |
| `scripts/run-go-test.sh ./internal/doctor/... ./internal/desktop/... -run 'Schema\|Serving\|Snapshot\|TestCanonicalFixturesAreReproducibleProducerOutput'` | ok |
| `scripts/run-go-test.sh ./cmd/agentdeck -run 'Schema\|OldStore\|TestStoredOnlyCoverage\|TestSnapshotPerformanceContractSyntheticCorpus\|TestNativeServingReaderSupportsCurrentCoreSchema'` | ok；日志确认清单点名的六个顶层用例实际 PASS |
| `swift desktop/fixtures/v1/verify.swift desktop/fixtures/v1/snapshot-{complete,partial,empty-client,legacy,schema-ahead}.json`（临时 HOME 与模块缓存） | `verified desktop wire v1 Swift fixtures: 5` |
| sqlite3 内存库验证 `generation INTEGER PRIMARY KEY AUTOINCREMENT` 在 `ON CONFLICT DO UPDATE SET generation=excluded.generation` 下单调、删除后不复用 | 符合预期 |

未跑：`-race`（另有 Worker 负责）、原生 xcodebuild 选择器与 `AgentDeckFoundationVerifier` 的 `swift run`（本机负载 80–150）、`make vet`、真实语料复验（任务 10）。

## 评分

7/10。迁移、回填、身份限界、待办代次、备份校验和 schema 联动都扎实，预审的有效项已修；但候选让两条既有用例变红，其中一条暴露了格式号随写入路径变化的实际偏差，不能交付。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-20

# 复评：versioned-client-adapters / source-row-identity（任务 3）R2

## 评审元数据

- 评审对象：任务 3 `source-row-identity`，与任务 4 `client-scoped-ownership` 合成一个候选（共用 41→42 迁移）。任务 4 的结论另见 `client-scoped-ownership.md`。
- 判据：`docs/topics/versioned-client-adapters/tasks.md` 第 3 节，`architecture.md` 的来源行身份、重放、持久化与迁移各节；第 1 轮记录 `reviews/source-row-identity.md` 的 Round 1。全版本不撤回规则与主控裁定作为已定前提。
- 评审方法：冷上下文、只读。先核对候选指纹；逐行阅读两条第 1 轮发现涉及的修复（`internal/usage/format_registry_test.go` 的改写、`internal/usage/source_pipeline.go` 与 `internal/usage/usage.go` 的 `recognizedUsagePrefix`），对照原用例与设计；在工作树之外的临时副本（复制后逐文件比对与工作树一致）里对两处修复各做变异，确认改动后的用例在行为回退时以断言失败报错；六个受影响包整包运行，并跑任务 3 验证清单中其余非 race 命令。第 1 轮已确认的部分（迁移、回填、客户端限界、待办代次、备份往返、schema 上限与金标）没有全量重做，但用整包结果和任务 3 清单命令确认没有回退。未修改被评审工作树的任何受跟踪文件，未写 Beads、CEv1。
- 实际 harness / 模型 / 档位：Claude Code（T3 Code 委派的评审子代理）/ Claude Opus 5.5（`claude-opus-5-5`）/ 会话默认档位。
- 分支与 HEAD：`t3/versioned-client-adapters`，HEAD `9aaa0a93`。
- 候选指纹（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）：开始 `7e3b076ab3ee2c75abab38899b1e00913e2d4902`，结束 `7e3b076ab3ee2c75abab38899b1e00913e2d4902`，评审期间未变。

## 上轮各项处置

### VCA-T3-R1-F1：CLOSED

`TestReplayMarkersPersistOnlyTheUsageClosureInTheCoreTransaction`（`internal/usage/format_registry_test.go:116`）把版本号断言换成读 `usage_replay_pending`，原用例保护的三项行为都还在，且比原来更严：

- 只持久化用量闭包：提交后恰好两行，即 Claude 的 `session/A` 和 Claude A 的 `source` 目标；会话 A 里的 Codex 事件与来源 B 都不进入待办。四种非法标记与会话域标记被拒后没有任何待办行，解析版本也不变。
- 与核心事务同提交：标记在调用方事务内可见（同一事务里计数为 2），回滚后表为空、版本不变。
- 同原因重复登记不增代：第二次登记后两行与代号逐字相同；重放成功后待办清空、事件数不变、第二次库存不再列为变更。

变异确认：让 `Dependencies` 不按客户端过滤（MT1）或让同原因同摘要的重复登记分配新代（MT2），这条用例都以断言失败报错，没有编译失败。整包运行通过。

### VCA-T3-R1-F2：CLOSED

`publishPrefix` 每提交一块就记下这块是否含用量事件（`internal/usage/source_pipeline.go:426`），末块发布时按「已提交前缀含事件，或本块仍有事件或原生响应」决定是否写 `format_id`（`internal/usage/usage.go:2094`）。这正是整次导入的事件集合是否非空，与单事务导入的判据一致。标志只由已提交、已解析的用量事件置位，从未识别的来源不会产生事件，不会被误标为已识别；块提交失败时标志不置位，重新准备的来源从零开始。

`TestLargeFirstImportBlocksMatchSingleTransaction` 整包与选择器运行都通过。变异 M13（去掉前缀标志，回到只看末块）使这条用例失败，没有编译失败。

## 修复引入的新问题

未发现。两处修复只改测试观测点和一个布尔标志，没有新的写入路径、事务拆分或额外扫描。`format_id` 仍取客户端默认格式而不是实际识别结果，这属于任务 2/7 的范围，与本轮修复无关。

## 新发现

无。

## 所跑命令与结果

测试一律经 `scripts/run-go-test.sh` 在被评审工作树里运行，HOME 与 TMPDIR 指向会话临时目录，`GOTOOLCHAIN=local`，Go 1.27.4。变异只在临时副本里用 `go test -mod=vendor -count=1` 运行。本机负载 75–160，没有出现超时。

| 命令 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh ./internal/usage/...`（整包） | ok，545s；510 个顶层用例通过，0 失败 |
| `scripts/run-go-test.sh ./internal/store/...`（整包） | ok，138s；243 通过，3 个按环境跳过的辅助/锁用例 |
| `scripts/run-go-test.sh ./internal/ingest/...` | ok；149 通过 |
| `scripts/run-go-test.sh ./internal/telemetry/...` | ok；51 通过 |
| `scripts/run-go-test.sh ./internal/backup/...` | ok，665s；48 通过 |
| `scripts/run-go-test.sh ./internal/desktop/...` | ok，116s；135 通过，2 个性能剖析用例按环境跳过 |
| `scripts/run-go-test.sh ./internal/doctor/... -run 'Schema\|Serving\|Snapshot\|TestCanonicalFixturesAreReproducibleProducerOutput'` | ok；2 通过 |
| `scripts/run-go-test.sh ./cmd/agentdeck -run 'TestNativeServingReaderSupportsCurrentCoreSchema\|Schema\|OldStore\|TestStoredOnlyCoverage\|TestSnapshotPerformanceContractSyntheticCorpus'` | ok；11 通过，日志确认 `TestNativeServingReaderSupportsCurrentCoreSchema`、`TestSnapshotPerformanceContractSyntheticCorpus`、`TestStoredOnlyCoverageWarningsAndNoMigration`、`TestStoredOnlyCoverageReadFailureIsNotSuccessfulPartialData` 实际 PASS |
| 清单点名用例 | `TestAntigravityProofServingGenerationBoundaries`（store 整包）、`TestCanonicalFixturesAreReproducibleProducerOutput`（desktop 整包）实际 PASS |
| `swift desktop/fixtures/v1/verify.swift desktop/fixtures/v1/snapshot-{complete,partial,empty-client,legacy,schema-ahead}.json`（临时 HOME 与模块缓存） | `verified desktop wire v1 Swift fixtures: 5` |
| `make vet` | ok |
| `make check-whitespace`、`git diff --check` | 都 ok |

第 1 轮的三条确定性红用例（`TestReplayMarkersPersistOnlyTheUsageClosureInTheCoreTransaction`、`TestLargeFirstImportBlocksMatchSingleTransaction`、`TestRolloutCanonicalUnregisteredFactPreventsOTelDuplication`）都在整包日志里 PASS。

未跑：`-race`（另有 Worker 负责）、原生 xcodebuild 选择器与 `AgentDeckFoundationVerifier` 的 `swift run`（本轮修复没有改到原生读者或夹具，Swift 夹具校验已通过）、真实语料复验（任务 10）。

## 变异

临时副本里先跑一次未变异的基线选择器（`SourceRow|Telemetry|T3|Identity|RolloutCanonical|Rollout|TestReplayMarkersPersist|TestLargeFirstImport|Settle|Ownership`，`internal/usage` 与 `internal/store`），0 失败；之后每次只改一处，跑完还原：

| 变异 | 结果 |
| --- | --- |
| MT1：`Dependencies` 不按客户端过滤 | `TestReplayMarkersPersistOnlyTheUsageClosureInTheCoreTransaction` 断言失败 |
| MT2：同原因同摘要重复登记也分配新代 | 同上，断言失败 |
| M13：`format_id` 只看末块事件 | `TestLargeFirstImportBlocksMatchSingleTransaction` 断言失败 |

三项都有 `--- FAIL` 行，没有 `build failed`。

## 评分

9/10。两条发现都按设计修好，改写后的用例比原用例保护得更严，变异证实断言有效；六个受影响包整包全绿，任务 3 清单其余命令通过。未满分是因为原生选择器与 Foundation 验证器本轮未重跑（无相关改动）。

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 3 — 2026-12-20

# 复评：versioned-client-adapters / source-row-identity（任务 3）R3

## 评审元数据

- 评审对象：任务 3 `source-row-identity`，与任务 4 `client-scoped-ownership` 合成一个候选（共用 41→42 迁移）。任务 4 的本轮复评见 `client-scoped-ownership.md`。
- 判据：`docs/topics/versioned-client-adapters/tasks.md` 第 3 节与 Round 2 评审记录 `docs/topics/versioned-client-adapters/reviews/source-row-identity.md`（Round 2 已判 PASS，无新发现）。本轮聚焦核对任务 4 修复是否触及任务 3 范围，以及任务 3 的 PASS 结论是否仍成立。
- 评审方法：冷上下文、只读。核对分支、HEAD 与候选指纹，检查全部 55 个改动文件的修改时间与差异范围，逐段复核共享文件 `internal/usage/usage.go` 中的任务 3 相关路径；在独立临时副本（复制后 `diff -rq` 确认逐文件一致）中运行 `make vet` 与 `internal/store`、`internal/usage` 整包测试并核对任务 3 关键顶层用例实际通过，结束后删除临时副本。未修改被评审工作树，未写 Beads、CEv1。
- 实际 harness / 模型 / 档位：Antigravity（T3 Code 委派的评审子代理）/ Gemini Neon（`gemini-4-neon`）/ High 档位。
- 分支与 HEAD：`t3/versioned-client-adapters`，HEAD `9aaa0a93`。
- 候选指纹（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）：开始 `99050afb054304a8c96048136ce7aaa5f20686f3`，结束 `99050afb054304a8c96048136ce7aaa5f20686f3`，评审期间未变。

## 上轮各项处置

- `VCA-T3-R1-F1`、`VCA-T3-R1-F2` 已在 Round 2 均标为 **CLOSED**，Round 2 无遗留开放项。
- **本轮改动范围核查：** 对比 Round 2 状态，本轮仅改动 `internal/usage/{codex_response_ledger,telemetry_execution,usage}.go` 及 `internal/usage/{source_row_identity_test,rollout_repair_test}.go` 五个文件。任务 3 涉及的 41→42 迁移（`internal/store/migrations.go`）、来源行身份与更正证据表（`internal/store/{source_row_identity,usage_correction_evidence}.go`）、重放待办（`internal/ingest/replay_pending.go`、`internal/usage/format_registry_test.go`）、分块前缀标志（`internal/usage/source_pipeline.go`）、备份恢复（`internal/backup/`）、核心 schema 上限与 Go/Swift 夹具（`internal/desktop/`、`cmd/agentdeck/`、`apps/macos/`、`desktop/fixtures/v1/`）均未触及。共享文件 `internal/usage/usage.go` 中仅调整了旧式路径向 `reconcilePreparedRollout` 传递 `rebindLegacyPending` 参数，未改 `format_id`（`p.recognizedUsagePrefix || len(p.events) != 0 || len(p.codexResponses) != 0`）、`FillUsageSourceIdentity`、`CompleteUsageReplay`、`Inventory` 或 `rebuildSessions`。
- **结论延续：** Round 2 的 PASS 结论继续成立。

## 新发现

无。

## 所跑命令与结果

测试在独立临时副本中经 `scripts/run-go-test.sh` 执行，使用临时 `HOME`、`TMPDIR` 与 `GOCACHE`，`GOTOOLCHAIN=local`，Go 1.27.5；空白与 diff 检查对被评审工作树只读执行。

| 命令 | 结果 |
| --- | --- |
| 临时副本 `make vet` | ok |
| 工作树只读 `make check-whitespace`、`git diff --check HEAD -- . ':!docs'` | 都 ok |
| 临时副本 `scripts/run-go-test.sh -p 1 -timeout 25m ./internal/store/... ./internal/usage/...` | `internal/store` ok（134.84s，顶层 243 PASS / 0 FAIL / 3 SKIP）；`internal/usage` ok（446.33s，顶层 511 PASS / 0 FAIL / 0 SKIP）；日志确认 `TestAntigravityProofServingGenerationBoundaries`、`TestReplayMarkersPersistOnlyTheUsageClosureInTheCoreTransaction`、`TestLargeFirstImportBlocksMatchSingleTransaction` 均 PASS |

未跑：`-race`（另有 Worker 负责）、未改动的其余包与 Swift/xcodebuild 选择器（均沿用 Round 2 已通过的同一内容状态，未受本轮改动影响）。

## 评分

9/10。本轮修复未触及任务 3 任何代码与夹具，共享文件的任务 3 路径保持原样，`internal/store` 与 `internal/usage` 整包及静态检查全绿，Round 2 的 PASS 结论继续有效。

Verdict: PASS
Completion gate: VERIFIED
