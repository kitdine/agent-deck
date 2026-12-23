---
status: active
topic: versioned-client-adapters
subject: client-scoped-ownership
---

# client-scoped-ownership 任务评审

## Round 1 — 2026-12-20

# 评审：versioned-client-adapters / client-scoped-ownership（任务 4）R1

## 评审元数据

- 评审对象：任务 4 `client-scoped-ownership`，与任务 3 `source-row-identity` 合成一个候选（共用 41→42 迁移）。迁移、身份与 schema 联动的核对见 `source-row-identity.md`。
- 判据：`docs/topics/versioned-client-adapters/tasks.md` 第 4 节，`architecture.md`「遥测替代判据」「无 ID 的续写边界」及其夹具表、「持久化」中的待核条款。主控裁定 1–4 为已定前提：不要求「已证一对一请求映射」和「有证据更正」，跨来源迟到 Guardian 归任务 5，评审重心放在无 ID 规则（替代判据第 3、4 条与续写边界）。全版本不撤回规则重点核对。
- 评审方法：冷上下文、只读。逐行阅读 `internal/store/{telemetry,telemetry_ownership,telemetry_execution,usage_correction_evidence}.go`、`internal/usage/{usage,telemetry_execution,codex_rollout,codex_response_ledger,source_pipeline,source_identity}.go`、`internal/telemetry/decode.go` 的改动及全部新增和被修改的测试，对照设计逐条核对三条入口（导入 `ApplyTelemetryObservations`、扫描发布 `publishPrepared`/`publishPrefix`、周期结算 `SettleTelemetry`）。在工作树之外的临时副本（`/private/tmp/vcar.*/mut`，复制前核对指纹一致）里做了两类只读实验：一是探针用例复现撤回路径；二是对续写边界的 8 个谓词逐个变异，跑 `internal/usage` 的 `SourceRow|Telemetry|T3|Identity` 用例，逐个核对是否出现 `--- FAIL` 且没有编译失败。未修改被评审工作树的任何受跟踪文件，未写 Beads/CEv1。
- 实际 harness / 模型 / 档位：Claude Code（T3 Code 委派的评审子代理）/ Claude Opus 5.5（`claude-opus-5-5`）/ 会话默认档位。
- 分支与 HEAD：`t3/versioned-client-adapters`，HEAD `9aaa0a93`。
- 候选指纹（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）：开始 `ed1312337f5068ee9f25d7b938ffb14ef22d4b31`，结束 `ed1312337f5068ee9f25d7b938ffb14ef22d4b31`，评审期间未变。

## 逐项核对

- **撤出路径已移除。** 触发器 `telemetry_jsonl_retracts_otel` 由迁移删除；`RetractTelemetryForJSONLThreads`、`retractTelemetryThread`、`retractConflicting`、`retractIncompleteTelemetry`、`publishFacts` 里的整线程撤出和 `SaveSourceThreadIdentities` 里的撤出全部删除。冲突投递只把未计的同键观测标为 conflict（`markUncountedTelemetryConflicts`），旧接收器留下的不完整观测只隔离未计的（`quarantineUncountedIncompleteTelemetry`），都不删已计贡献。唯一还会删贡献的是 `replaceTelemetryContribution`，它在同一事务里写入等价 JSONL 并登记别名，需要非空响应 ID 且向量完整等价，真实数据下不可达（裁定 1）。
- **三条入口共用判据。** 导入时 `suppressCoveredTelemetry`、结算时逐条 `reconcilePendingTelemetry`、扫描发布后 `Finalize` 都走 `reconcilePendingTelemetry`；反向顺序由 `Admit` 在发布事务里逐笔准入，同事务提交或整体回滚。分块首导在线程已有观测时不再分块（`publishPrefix` 回到单事务）。
- **执行证据的事实与客户端谓词。** `rolloutExecutionFacts` 要求 `e.client='codex'`、正量、旧式或已计原生执行，来源行 `s.client='codex' AND s.source_kind='transcript' AND lower(s.thread_id)=?`；孤儿只认已存执行证明或 `kind=detached`。父会话记账、子线程执行的用例按执行线程命中，他端来源、未知客户端、逻辑来源、他端事件、Guardian、未计量、零量、他线程各有用例，去掉对应谓词都会失败（`TestSourceRowTelemetryOwnershipRequiresMeasuredCodexTranscriptOfExecutionThread`）。大小写 UUID 有用例。
- **第 3 条（JSONL 先计）。** 无 ID 待定观测遇同线程已计正量执行即写 `jsonl_owned/jsonl_overlap_suppressed`，条件为同键、`pending`、无贡献；同时清掉它自己的待核行。之后只按观测键幂等，不再复开。原生与旧式两种多回合、重开核心库、追加 C 仍计都有用例（`TestSourceRowTelemetrySuppressedObservationStaysTerminalThroughAppendAndReopen`）。
- **第 4 条与续写边界（OTel 先计）。** `Admit` 拿每条已计无 ID 观测比较：只有 `source='receiver'`、开始下界严格晚于首次接收上界、`record_at` 为空或不晚于接收时间才排除；同秒按秒起点保守处理。开始时间取原生 `task_started.started_at`，要求同回合 `turn_context` 在它之后、计量行之前；任务开始回拨或同回合两个开始值即置粘性 `LocalClockConflict`；旧式另要求 `last_token_usage` 合法、与归约计量一致、有所有者；来源必须是当前 `~/.codex/sessions` 下、未压缩、未改写、文件名线程与元数据线程一致。未排除的候选写待核、不入账，A 的旧量保留。夹具表的 14/17、同秒、缺开始、异源导入、累计跨度不明、原生时基冲突、非本机副本各有子用例。
- **来源起始时间按客户端隔离。** `rebuildSessions` 三个分支都限定 `f.client`，测试加了同会话号的 Claude 行和未知行。
- **顺带修复 `tool_token_count`。** Codex 0.175.0 的完成事件把总量写在 `tool_token_count`（主控测量报告引用了 Codex 源码），候选只在 `response.completed` 且没有 `total_token_count` 时采用它，优先级正确。计量资格只看输入和输出，所以不改变哪些观测可计；新值会参与「总量≠输入+输出」的无效判定，与总量本义一致。`Record.Key()` 剥掉别名来的总量，已入 journal 的记录重放仍得同一投递键；`telemetryConflicts` 只在两边都有总量时比较，旧观测总量为空不会被误判冲突。已入账数据的判定不变。

## 发现

### VCA-T4-R1-F1（P2）：重置时先整源删事件，再经新准入门重新准入，已计的续写用量被撤回；残留旧偏移待核行

- 位置：`internal/usage/usage.go:1979-1983`（重置时 `DELETE FROM usage_events WHERE source_path=? AND event_key NOT GLOB 'codex:response:*'`，基线既有）与 `internal/usage/usage.go:2005-2016`（候选新增的逐笔准入）；`internal/usage/telemetry_execution.go:16-35`（`sourceMutated` 时不算本机来源，开始下界失效）；`internal/store/telemetry_execution.go:162-166` 与 `internal/store/usage_correction_evidence.go:45-58`（待核主键含 `RangeStart=Offset`）。
- 事实：旧式事件的准入对每条重新产出的事件都执行，不看它在这次发布前是否已经计入。原生路径在 `internal/usage/codex_response_ledger.go:416` 豁免了已计量的同键行，旧式路径没有对应豁免。重置分支先删掉本源全部旧式事件，再让准入门判定；来源一旦被判 `sourceMutated`，`localCodexExecutionSource` 返回 false，B、C 失去开始下界，被当成与 OTel A 可能重叠而进入待核，不再写回。
- 复现（临时副本中的探针用例，不在交付内容里）：OTel A=10 先计，本机 rollout 含 A、B=4、C=3，首扫总量 17；把 `session_meta` 改一个字段重写文件（计量行不变），再扫一次，总量变成 10，待核行 4 条：A 的旧偏移行残留，另有 A、B、C 的新偏移行。对照：同一夹具跑 `usage rebuild` 时来源仍在本机树内、未改写，B、C 重新准入，总量保持 17。
- 为什么是问题：违反全版本不撤回规则。已计入的 B、C 因为来源被改写就从账上消失。基线在这种情况下会把整源重新入账（同时撤 OTel），候选反而少计。另外，设计「持久化」要求待核项换身份时按原主键加版本条件替换、不留旧代重复项；偏移变化后的旧待核行没人清，覆盖永久停在 partial。
- 真实触发：一条 Codex 线程的无 ID OTel 先已计（JSONL 晚到），本机 rollout 的续写回合已经按续写边界入账，之后这份 rollout 已提交的字节被改写或截断（`sourceMutated`，基线用 `source_resets` 计数）。触发面窄，但没有任何数据前提是不可能的。
- 修法方向：在执行重置删除之前记下本源已计的旧式事件键，准入只对这次发布新增的键生效，已计键按原值写回，与原生路径的豁免对齐；或者把重置删除限定在不再产出的键上（这是任务 5 的完整形态，任务 4 至少不能让准入门扩大撤回面）。同一处为待核项补上换身份时按原主键加版本替换旧行。用探针场景补一条回归用例：改写后总量保持 17，待核只剩 A 一条。

### VCA-T4-R1-F2（P1）：既有防重复用例 `TestRolloutCanonicalUnregisteredFactPreventsOTelDuplication` 失败，留存孤儿事实所在线程的 OTel 被重复计量

- 位置：`internal/store/telemetry_ownership.go:122-160`（`readTelemetrySourceThreads` 去掉了按 rollout 文件名给孤儿事实定线程的证据，来源消失后就绪判定放行）、`internal/store/telemetry_execution.go:254-264`（孤儿只认已存执行证明或 `kind=detached`）；断言在 `internal/usage/rollout_repair_test.go:289-303`。
- 事实：用例里有一条没有来源行的留存 Codex 事实（`archived_sessions` 下已消失的 `.jsonl.zst`，文件名是子线程 UUID），同一子线程有一条待定 OTel。基线把它保留为 `jsonl_owned` 以防重复；候选把它结算为 `otel_owned`，报 `owned={Owned:2 Retracted:0 Restored:2}`，同一执行在 JSONL 和 OTel 各计一次。整包与单独重跑都失败，作者没有更新或说明这条用例。
- 为什么是问题：套件变红。更关键的是一条已有的防重复保护没有替代就消失了。设计第 1 条确实规定文件名不能作已计执行证据，孤儿事实应从「已保存的执行证明」取线程；但基线留下的孤儿旧式事实没有这种证明，迁移也没有补，于是这类线程在候选下没有任何保护。
- 真实触发：这条用例来自基线修复 58cee8a7（保留已压缩和已消失 rollout 的用量），说明「来源已消失、事实留存」在真实库里存在。之后同一线程再出现待定 OTel，就会重复计量：典型来源是 `readmitTelemetry` 在准入定义扩大后把旧 `capture_only` 观测放回 `pending`，或升级时仍处于待定的观测。
- 修法方向（要主控裁定，二选一并写进记录）：(a) 恢复保护：迁移或身份扫描时，对仍有来源行与 `thread_id` 的 Codex 来源，为将来会成为孤儿的事实保存执行线程证明（如 `kind=detached` 或等价记录）；对已经没有来源行的存量孤儿，只阻止新的 OTel 准入（不撤已计），不把文件名当成计量证据。(b) 接受残余：明确设计允许这类重复，改写这条用例并在设计和测试里记录这个已接受的风险。无论选哪种，都不能保留一条失败的既有用例。

### VCA-T4-R1-F3（P2）：续写边界的多项拒绝条件没有测试保护，去掉后用例仍全过

- 位置：`internal/usage/codex_rollout.go:587`（任务开始回拨或同回合两个开始值时置 `LocalClockConflict`）、`internal/usage/codex_rollout.go:172-177`（`bound` 要求同回合 `turn_context` 在开始之后）、`internal/usage/codex_rollout.go:653`（旧式要求有所有者）、`internal/usage/telemetry_execution.go:16-35`（`sourceMutated`、压缩副本、`~/.codex/sessions` 目录限定）。测试在 `internal/usage/source_row_identity_test.go:110-201`。
- 事实：临时副本中逐个变异并跑 `SourceRow|Telemetry|T3|Identity`：
  - 去掉 rollout 侧时基冲突（M1）：0 失败。
  - 本机目录放宽到 `~/.codex`，归档目录也算本机（M2）：0 失败。
  - 去掉「turn_context 在开始之后」（M3）：0 失败。
  - 去掉 `sourceMutated` 守卫（M5）：0 失败。
  - 去掉压缩副本守卫（M6b）：0 失败。
  - 去掉旧式所有者校验（M7）：0 失败。
  - 对照：去掉观测侧时基冲突（M4b）有 1 个子用例失败；去掉「开始严格晚于接收」（M8）有 6 个子用例失败。

  另外，任务 4 测试要点点名的「继承」完全没有用例（分叉子 rollout 继承父回合的 `task_started`）。`native_copy_without_local_identity` 只覆盖文件名不规范这一条，时基冲突只测了原生。OTel 先计这一顺序没有「重新打开核心库」和「迟到证据」，也没有断言「抑制与待核的覆盖结果不同」。
- 为什么是问题：任务 4 要求「同秒、缺回合开始、继承和不可验证时基不放行」「去掉任一事实或客户端谓词时测试必须失败」。上面这些条件正是真实数据走的无 ID 续写路径能否放行 B、C 的关键（裁定 4 把评审重心放在这里），一旦回退会静默多计，现有测试抓不住。
- 修法方向：在 OTel 先计的表驱动用例里补子用例，每个只破坏一个条件：任务开始回拨、同回合两个开始值、`turn_context` 在开始之前、无所有者的旧式行、来源在 `archived_sessions`、`.zst` 副本、改写后的来源（可与 F1 的回归合并）、分叉继承的父回合开始。期望都是 B、C 不放行。顺带补上重开核心库和「抑制完整、待核 partial」的覆盖断言。

## 被修改的既有断言

逐条核对，下列改动都有正当理由，没有为通过而放宽仍应成立的保护：

- `TestSettlementPreservesAlreadyCountedLegacyIncompleteContributions`、`TestConflictingDeliveryKeepsAlreadyCountedObservation`、`TestServeReconcilesNewBackgroundUsageAndRetainsItAfterConflictingDelivery`、`TestReconcilerDoesNotProjectConflictingNormalizationWithoutCountedChange`：依据不撤回规则和裁定 2。
- `TestJSONLExecutionSuppressesUncountedOTel` 删去「只有元数据的 rollout 也算证据」，`TestLateRolloutMetadataKeepsOTelContribution` 与 `TestIdentitySweep65OwnedSourcesAndFailedSourceRecovery` 改为元数据不撤 OTel：依据替代判据第 5 条和 10→10 夹具。
- `TestT3TelemetryIgnoresRolloutFilenameAsOwnershipEvidence`、`TestSourceIdentityWaitsForSwitchedRepresentation`、`TestIdentityMissingCanonicalClaudeAndRetainedFacts`：依据第 1 条「文件名不能作证据」。其中留存孤儿的情形与 F2 同源，这些用例改得与设计一致，但同类的 `rollout_repair_test.go` 漏改。
- `TestLateEquivalentJSONLTakesOverInTheSameTransaction` 的会话起止断言从精确值放宽为「非空且相等」：夹具里 JSONL 事件时间直接取自 OTel 向量，原断言的前提已不成立，可以接受。
- `TestUnreadableRolloutBlocksOnlyNewOTelOwnership` 改为保留已计 OTel、JSONL 待核：符合第 4 条。

## 所跑命令与结果

测试一律经 `scripts/run-go-test.sh`，HOME 与 TMPDIR 指向临时目录，`GOTOOLCHAIN=local`；变异与探针只在工作树之外的临时副本里做，用 `go test -mod=vendor -count=1`。

| 命令 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh ./internal/telemetry/...`（整包，与 sourceid/ingest/backup 同批） | ok |
| `scripts/run-go-test.sh ./internal/store/... -run 'Migrat\|Schema\|SourceIdentity\|SourceRow\|Backfill\|TestAntigravityProofServingGenerationBoundaries\|Telemetry\|Settle\|Ownership'`，以及 `./internal/store/...` 整包 | 都 ok |
| `scripts/run-go-test.sh ./internal/usage/... -run 'SourceRow\|Checkpoint\|Inventory\|Session\|CrossClient\|Telemetry\|Format\|Replay\|ParserVersion\|Rollout\|SourceIdentity'` | FAIL：`TestRolloutCanonicalUnregisteredFactPreventsOTelDuplication`（F2）、`TestReplayMarkersPersistOnlyTheUsageClosureInTheCoreTransaction`（见 VCA-T3-R1-F1） |
| `scripts/run-go-test.sh ./internal/usage/...` 整包；三条失败用例单独重跑 | FAIL，同上，另加 `TestLargeFirstImportBlocksMatchSingleTransaction`（见 VCA-T3-R1-F2）；都是确定性失败 |
| 临时副本探针 `TestZZProbeRewriteWithdrawsCountedContinuation` / `TestZZProbeRebuildKeepsCountedContinuation` | 改写：17→10，待核 4 条；重建：17→17 |
| 临时副本变异 M1–M8（选择器 `SourceRow\|Telemetry\|T3\|Identity`） | M1、M2、M3、M5、M6b、M7 都是 0 失败；M4b 1 个子用例失败，M8 6 个子用例失败；没有编译失败的计入结果 |

未跑：`-race`（另有 Worker 负责）、`make vet`、真实语料复验（任务 10）。

## 评分

6/10。去除整线程撤出、三入口共用判据、执行线程与客户端谓词、JSONL 先计的终态抑制都做得干净，`tool_token_count` 的兼容也正确；但出现了一条由新准入门引出的撤回路径，一条既有防重复用例失败且背后的保护没有替代，续写边界多项拒绝条件缺少能失败的测试。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-20

# 复评：versioned-client-adapters / client-scoped-ownership（任务 4）R2

## 评审元数据

- 评审对象：任务 4 `client-scoped-ownership`，与任务 3 `source-row-identity` 合成一个候选（共用 41→42 迁移）。迁移、身份与 schema 联动见 `source-row-identity.md`。
- 判据：`docs/topics/versioned-client-adapters/tasks.md` 第 4 节，`architecture.md`「遥测替代判据」「无 ID 的续写边界」及其夹具表、「持久化」的待核条款；第 1 轮记录 `reviews/client-scoped-ownership.md` 的 Round 1。已定前提：全版本不撤回规则；主控裁定（不实现「已证一对一请求映射」与「有证据更正」，跨来源迟到 Guardian 与脱离历史排重归任务 5，真实数据全部走无 ID 规则）；主控对 `VCA-T4-R1-F2` 的裁定（恢复 58cee8a7 的新准入保护，只挡新增、零撤回）。
- 评审方法：冷上下文、只读。逐行阅读本轮修复：`internal/usage/telemetry_execution.go`（`prepareCodexReset`、`reconcilePreparedRollout`、`localCodexExecutionSource`）、`internal/usage/usage.go` 的重置与准入段、`internal/store/telemetry_execution.go` 的 `Admit` 与待核替换、`internal/store/telemetry_ownership.go` 的孤儿查询与 `retainedLegacy`、`internal/store/telemetry.go` 的结算，以及 `internal/usage/source_row_identity_test.go`、`rollout_repair_test.go`、`source_identity_test.go` 的新增与改写用例。在工作树之外的临时副本（复制后逐文件比对与工作树一致）里做了三类实验：一是改写/截断探针，覆盖第 1 轮之外的变体；二是对续写边界与孤儿保护的谓词逐个变异，核对 `--- FAIL` 且无 `build failed`；三是对执行证据查询做 `EXPLAIN QUERY PLAN`。另用 `git archive HEAD` 导出的基线副本对照一处行为是否为基线既有。六个受影响包整包运行。未修改被评审工作树的任何受跟踪文件，未写 Beads、CEv1。
- 实际 harness / 模型 / 档位：Claude Code（T3 Code 委派的评审子代理）/ Claude Opus 5.5（`claude-opus-5-5`）/ 会话默认档位。
- 分支与 HEAD：`t3/versioned-client-adapters`，HEAD `9aaa0a93`。
- 候选指纹（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）：开始 `7e3b076ab3ee2c75abab38899b1e00913e2d4902`，结束 `7e3b076ab3ee2c75abab38899b1e00913e2d4902`，评审期间未变。

## 上轮各项处置

### VCA-T4-R1-F1：OPEN（撤回已修好；原生路径的旧偏移待核行仍残留，P3）

已修好的部分：

- `prepareCodexReset`（`internal/usage/telemetry_execution.go:79-111`）在重置删除之前，在同一事务里记下本源已计的旧式事件键；本线程（或改写前的线程）仍有已计 OTel 贡献时，跳过整源删除（`internal/usage/usage.go:1993`），已计键原值保留，不再经准入门；只有新出现的键走 `Admit`。没有已计 OTel 时回到基线的删除再写入，已计键同样不经准入门直接写回。准入门因此不再扩大撤回面。
- 旧式事件键不含字节偏移，改写平移偏移后键不变，不会重复计量。
- 旧式候选在 `sourceMutated` 时带 `RebindPending`，`Admit` 按来源、族与候选键找到唯一旧待核行，用 `ReplacePendingUsageEvidence` 按原主键加版本替换（`internal/store/telemetry_execution.go:177-201`）。
- 回归用例 `TestSourceRowTelemetryResetKeepsCountedLegacyAndRebindsPendingRange` 覆盖改写平移加追加 D、截断 C、重开核心库再扫。变异 M11（去掉「有已计 OTel 即保留」）使截断子用例失败，M12（关掉 RebindPending）使改写子用例失败。

我在临时副本里补跑了第 1 轮之外的变体（OTel A=10 先计，rollout A、B=4、C=3）：

| 变体 | 旧式 | 原生 |
| --- | --- | --- |
| 连续两次改写，中间与之后各重开核心库 | 17 不变，键不变，待核始终 1 行且换到新偏移 | 17 不变，键不变；待核 1→2→3 行 |
| 改写后追加本机新回合 E=2 | 19，E 正常入账，待核 1 行 | 19；待核 2 行 |
| 截断 C 后追加 E=2 | 19，C 保留 | 16（C 被撤回，见下方观察 1，基线既有） |
| 改写、截断、再改写，最后重开 | 17 不变，待核 1 行 | 14（同上）；待核 3 行 |

旧式路径全部符合预期。仍未关闭的部分：

- 位置：`internal/usage/telemetry_execution.go:62`（`RebindPending` 只对 `family == "codex_legacy"` 置位），原生响应在 `internal/usage/codex_response_ledger.go:430` 以 `"codex_response"` 调同一入口，因此每次改写都在新偏移 `PutPendingUsageEvidence`，旧偏移的同一候选（候选键同为该响应的 `codex:response:<digest>:execution:<thread>`）不被替换。
- 事实：上表原生列，连续两次改写后同一个 A 有 3 条待核行，重开核心库与无变化扫描都不清理。
- 为什么是问题：设计「持久化」要求待核项换身份时按原主键加版本替换，不留旧代重复项；第 1 轮 F1 的修法方向已点名这一点，本轮复评要求原生与旧式都看。旧行没有任何路径清理，同一候选在待核表里重复，后续消歧或诊断（任务 5 的 `usage_evidence_conflict`）会看到多份；`ReadSourceCoverage` 只要存在待核行就报 `partial`（`internal/store/source_coverage.go:373`），A 将来即使消歧，残留行仍让覆盖停在 `partial`。不影响计量总额，所以降为 P3。
- 真实触发：一条 Codex 线程的无 ID OTel 先计，本机 rollout 是原生格式（`token_usage_record`），其中被 OTel 覆盖的回合已进入待核，之后这份 rollout 已提交的字节被改写（`source_resets` 计数）。真实 OTel 的响应 ID 全为空，原生记录在这种情况下同样走无 ID 规则，触发条件与第 1 轮 F1 相同。
- 修法方向：让原生族在 `sourceMutated` 时也带 `RebindPending`（候选键按响应摘要唯一，现有的「来源、族、候选键唯一匹配」判据可直接复用），并在回归用例里补原生子用例：改写后待核仍只有 1 行且换到新偏移。

### VCA-T4-R1-F2：CLOSED

按主控裁定判断：

- 只针对已有正量旧式事实。`orphanCodexFactPathsSQL` 对没有来源行的 Codex 事实路径额外返回「是否含正量、非原生的旧式事实」（`internal/store/telemetry_ownership.go:95-104`），只有规范 rollout 名且该值为真才进入 `retainedLegacy`（`:164`）。原生事实、零量事实、非规范名都不进入。
- 文件名没有成为计量证据。`retainedLegacy` 只在 `SettleTelemetry` 的升格前分支里读取（`internal/store/telemetry.go:479`），不进入 `rolloutExecutions`、`Admit`、`reconcilePendingTelemetry`，不让任何 JSONL 事实变成已计，也不参与时间或身份比较。升格到 `otel_owned` 的唯一写入点就在这里（全库只有 `telemetry.go:492` 一处 `SET state='otel_owned'`），所以导入与扫描两条入口不会绕过它。
- 只挡新增、零撤回。分支只处理状态为 `pending`、未被执行证据挡住、响应 ID 为空的观测，经 `suppressPendingTelemetry` 改为 `jsonl_owned/jsonl_retained_legacy_suppressed`，该更新带 `state='pending' AND NOT EXISTS(贡献)` 条件；已计的 `otel_owned` 不进分支，之后的 `ensureContributions` 照常补回缺失贡献；不写待核、不触发整线程撤出。
- 用例：`TestRolloutCanonicalUnregisteredFactPreventsOTelDuplication` 恢复通过（基线断言 `Retracted=1` 改为 0，符合不撤回规则），新增 `TestRolloutCanonicalOrphanOnlyGuardsNewTelemetryOwnership` 断言先计的观测与他线程观测都保留贡献、同线程新观测被挡、历史用量不变、待核表为空。变异 M9（去掉这一分支）使这两条和 `TestIdentityMissingCanonicalClaudeAndRetainedFacts` 失败。

保护的范围限定本身没有用例钉住，见 `VCA-T4-R2-F2`。

### VCA-T4-R1-F3：CLOSED

`TestSourceRowTelemetryRejectsUnprovenRolloutContinuation`、`TestSourceRowLegacyChronologyRequiresAnExecutionOwner` 与重置回归用例补齐了第 1 轮点名的七项拒绝条件。逐项只破坏一个条件，结果都是断言失败：

| 条件 | 变异 | 失败的子用例 |
| --- | --- | --- |
| rollout 侧时基冲突：开始回拨 | M1a | `rollout_clock_backwards` |
| rollout 侧时基冲突：同回合两个开始值 | M1b2 | `conflicting_start_for_turn` |
| 本机目录限定（放宽到 `~/.codex`） | M2 | `archived_directory` |
| 同回合 `turn_context` 在开始之后 | M3 | `context_before_start` |
| 改写守卫 `sourceMutated` | M4 | `TestSourceRowTelemetryResetKeepsCountedLegacyAndRebindsPendingRange/truncate=false` |
| 压缩副本守卫 | M5b | `compressed_copy` |
| 旧式所有者校验 | M6 | `TestSourceRowLegacyChronologyRequiresAnExecutionOwner/owner=false` |
| 继承边界（分叉前缀当成本线程记录） | M7 | `inherited_start`，以及基线既有的分叉归因用例 |

M1b 与 M5 第一次写法造成编译失败（变量或导入未使用），换成不改变量引用的写法（M1b2、M5b）后均为断言失败，计入的是后者。第 1 轮附带的两点：OTel 先计顺序的重开核心库已由重置回归用例覆盖；抑制不留待核行（`TestSourceRowTelemetrySuppressedObservationStaysTerminalThroughAppendAndReopen`），待核行使覆盖为 `partial`、清除后回到 `complete`（`internal/store/source_row_identity_test.go:362-367`），两者覆盖结果不同已有保护。

## 新发现

### VCA-T4-R2-F1（P3）：本机来源判定的「文件名线程等于元数据线程」条件没有用例保护

- 位置：`internal/usage/telemetry_execution.go:22`（`id != p.thread.String` 时不算本机来源）；相关用例 `TestSourceRowTelemetryIndependentLocalContinuationKeepsUnprovenPriorUsage/native_copy_without_local_identity` 只用了非规范文件名 `copied`，在前一个 `!ok` 就返回。
- 事实：变异 M8 把这一条件换成 `id == ""`（等于去掉），选择器内全部用例通过，0 失败，无编译失败。
- 为什么是问题：设计要求续写证明排除复制回放，任务 4 要求「去掉任一事实或客户端谓词时测试必须失败」。规范文件名的线程与首个 `session_meta` 线程不一致，正是一份 rollout 不是该线程本机原件的信号；去掉后这类文件的后续回合会拿到本机开始下界，与已计无 ID OTel 重叠的用量可能被放行，现有测试抓不住。
- 真实触发：`~/.codex/sessions` 下文件名 UUID 与首个元数据线程不同的规范 rollout，例如复制或恢复后改名的副本、旧版分叉写法；条件本身是防御性的，只有它被回退时才会影响计量。
- 修法方向：在续写边界的表驱动用例里加一个子用例：文件名用另一个合法线程 UUID 的规范名、元数据线程为 `childThread`，期望 B、C 不放行、总量保持 10。

### VCA-T4-R2-F2（P3）：孤儿保护的「正量」「旧式」限定没有用例钉住

- 位置：`internal/store/telemetry_ownership.go:100-101`（`event_key NOT GLOB 'codex:response:*'` 与正量条件）、`:164`（`canonical && countedLegacy`）。
- 事实：三个变异都让选择器全部通过：M10 去掉 `countedLegacy`（任何规范名孤儿都保护），M10b 去掉旧式限定（原生孤儿也保护），M10c 去掉正量限定（零量孤儿也保护）。
- 为什么是问题：主控裁定把这一用法限定为「给已有正量旧式事实保留新准入保护」，代码目前确实如此，但没有测试固定这一边界。限定一旦被放宽，只有原生或零量事实的消失 rollout 也会把同线程新到的无 ID OTel 终态抑制，造成少计；任务 4 同样要求去掉任一事实谓词时测试失败。
- 真实触发：rollout 已消失或压缩、库里只剩该文件的原生 Guardian/未计量行或零量行，同线程之后来了待定 OTel。触发窄，但数据形态在真实库里存在（58cee8a7 保留的就是这类消失来源的事实）。
- 修法方向：在 `TestRolloutCanonicalOrphanOnlyGuardsNewTelemetryOwnership` 旁加两个对照：规范名孤儿只有零量旧式事实、只有原生未计量事实时，同线程新观测按常规升格为 `otel_owned`。

## 修复有没有引入新问题

- 撤回路径：未发现新的。保留分支只跳过删除；准入门只作用于新键。原生截断撤回已计 C 是基线行为（见观察 1）。
- 重复计量：旧式键与偏移无关，改写不产生新键；原生按响应摘要成键。探针各变体都没有重复键。
- 跨客户端：`prepareCodexReset` 查询限定 `client='codex'`，执行证据查询限定 Codex 转录来源。
- 事务边界：快照、保留判定、准入、`Finalize`、待核替换都在发布事务内；孤儿保护在结算事务内。
- 大库扫描：本轮新增的查询（`prepareCodexReset` 按 `source_path` 走 `usage_events_source`，孤儿查询的 `EXISTS` 同样走该索引）都是按来源定位，没有新增全表扫描。

## 观察（不列为发现）

1. 原生 rollout 截断后，已计的原生响应 C 被撤回（17→14）。用 `git archive HEAD` 导出的基线副本跑同一夹具、且不放任何 OTel，结果同样是 17→14，说明这是基线响应账本既有的行为，与任务 4 的准入门无关；它属于任务 5「原生响应唯一表示被删、截断」的范围，请任务 5 的评审用这一夹具核对。
2. `rolloutExecutions` 的查询计划是 `SEARCH e USING INDEX usage_events_client_session (client=?)`，每次调用都遍历全部 Codex 事件（冻结语料约 14.6 万行）。它由 `Finalize`、结算中每个有待定观测的线程、导入时的 `suppressCoveredTelemetry` 调用。这在第 1 轮候选里就已存在，不是本轮修复引入；稳态下待定观测很少，建议任务 10 在真实语料上实测升级首轮结算耗时。

## 所跑命令与结果

测试一律经 `scripts/run-go-test.sh` 在被评审工作树里运行，HOME 与 TMPDIR 指向会话临时目录，`GOTOOLCHAIN=local`，Go 1.27.4。探针与变异只在临时副本里用 `go test -mod=vendor -count=1` 运行，用完删除。本机负载 75–160，没有出现超时。

| 命令 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh ./internal/usage/...`（整包） | ok，545s；510 个顶层用例通过，0 失败 |
| `scripts/run-go-test.sh ./internal/store/...`（整包） | ok；243 通过，3 个按环境跳过的辅助/锁用例 |
| `scripts/run-go-test.sh ./internal/telemetry/...` | ok；51 通过 |
| `scripts/run-go-test.sh ./internal/ingest/...` | ok；149 通过 |
| `scripts/run-go-test.sh ./internal/backup/...` | ok；48 通过 |
| `scripts/run-go-test.sh ./internal/desktop/...` | ok；135 通过，2 个性能剖析用例按环境跳过 |
| `make vet`、`make check-whitespace`、`git diff --check` | 都 ok |
| 临时副本探针：旧式与原生各 4 个改写/截断变体 | 旧式 4/4 符合预期；原生改写后待核行累积（F1 残留），原生截断撤回 C（基线既有，观察 1） |
| 基线副本对照：原生截断、无 OTel | HEAD 与候选都是 17→14 |
| 临时副本变异基线（选择器 `SourceRow\|Telemetry\|T3\|Identity\|RolloutCanonical\|Rollout\|TestReplayMarkersPersist\|TestLargeFirstImport\|Settle\|Ownership`，`internal/usage` 与 `internal/store`） | 0 失败 |
| 变异 M1a、M1b2、M2、M3、M4、M5b、M6、M7、M9、M11、M12 | 都有 `--- FAIL`、无编译失败 |
| 变异 M8、M10、M10b、M10c | 0 失败（R2-F1、R2-F2） |
| `EXPLAIN QUERY PLAN`：`rolloutExecutions`、`BeginRolloutSettlement` 查询、孤儿查询 | 见观察 2；后两者分别走 `telemetry_observations_state` 与 `usage_events_source` |

未跑：`-race`（另有 Worker 负责）、真实语料复验（任务 10）。

## 评分

8/10。第 1 轮三项里，撤回路径、孤儿重复计量与续写边界的测试缺口都实质修好，六个包整包全绿，旧式路径在多种改写变体下稳定；剩下原生路径的旧偏移待核行未替换，另有两处谓词缺少能失败的用例，都是 P3，但按口径仍需关闭。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 3 — 2026-12-20

# 复评：versioned-client-adapters / client-scoped-ownership（任务 4）R3

## 评审元数据

- 评审对象：任务 4 `client-scoped-ownership`，与任务 3 `source-row-identity` 合成一个候选（共用 41→42 迁移）。任务 3 的本轮复核见 `source-row-identity.md`。
- 判据：`docs/topics/versioned-client-adapters/tasks.md` 第 4 节，`architecture.md`「遥测替代判据」「无 ID 的续写边界」及其夹具表、「持久化」的待核条款；前两轮记录 `docs/topics/versioned-client-adapters/reviews/client-scoped-ownership.md` 的 Round 1 与 Round 2。已定前提：全版本不撤回规则；主控裁定（不实现「已证一对一请求映射」与「有证据更正」，跨来源迟到 Guardian 与脱离历史排重归任务 5，真实数据全部走无 ID 规则）；主控对 `VCA-T4-R1-F2` 的裁定（恢复基线 58cee8a7 对存量孤儿事实的新准入保护，只挡新增、零撤回）。Round 2 留下的两项观察（原生截断撤回已计用量归任务 5、`rolloutExecutions` 遍历耗时归任务 10）不在本轮发现范围。
- 评审方法：冷上下文、只读，聚焦 Round 2 遗留的三项 P3 与回归面核查。开工先核对工作树分支、HEAD 与候选指纹，并检查全部 55 个改动文件的修改时间与差异范围，确认本轮产品代码仅改动 `internal/usage/{codex_response_ledger,telemetry_execution,usage}.go`，测试仅改动 `internal/usage/{source_row_identity_test,rollout_repair_test}.go`。将工作树完整复制到独立临时副本（排除 `.git`、`.codegraph`、`.build`，复制后 `diff -rq` 确认逐文件一致），全部测试、原生改写/截断/安全回退探针及 7 项定向变异均在临时副本中以临时 `HOME`/`TMPDIR`/`GOCACHE` 执行，结束后删除临时副本。未对被评审工作树做任何修改，未写 Beads、CEv1。
- 实际 harness / 模型 / 档位：Antigravity（T3 Code 委派的评审子代理）/ Gemini Neon（`gemini-4-neon`）/ High 档位。
- 分支与 HEAD：`t3/versioned-client-adapters`，HEAD `9aaa0a93`。
- 候选指纹（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）：开始 `99050afb054304a8c96048136ce7aaa5f20686f3`，结束 `99050afb054304a8c96048136ce7aaa5f20686f3`，评审期间未变。

## 上轮各项处置

### VCA-T4-R1-F1：CLOSED

第 2 轮已确认旧式路径的撤回与待核重绑定关闭，本轮核查余项——原生族（`codex_response`）在来源改写时的待核替换与安全性：

- **代码实现。** `internal/usage/telemetry_execution.go:37,59` 将 `reconcilePreparedRollout` 的 `rebindPending` 改为显式入参，并抽出 `uniqueRolloutCandidateKeys(events []Event) map[string]bool`（`:113-120`，按 map 存在性判定唯一性，同一键出现 2 次或以上均置 `false`）。`internal/usage/codex_response_ledger.go:413-434` 在 `publishCodexResponses` 中于 `p.sourceMutated` 为真时计算 `rebindPending = uniqueRolloutCandidateKeys(settled)` 并传入 `reconcilePreparedRollout`；`internal/usage/usage.go:1992-1994,2022` 对旧式路径同样按 `uniqueRolloutCandidateKeys(p.events)` 传参。
- **不改变已计用量。** `publishCodexResponses`（`:419-420`）对 `existing` 中已计量的原生行直接跳过 `reconcilePreparedRollout`，因此已计入的原生续写行 B、C 不会因改写或待核重绑定被撤回；已计 OTel 贡献同样保持不变。
- **候选键不唯一或多行匹配时的安全性。** 写入侧当 `settled` 或 `p.events` 出现重复候选键时 `uniqueRolloutCandidateKeys` 返回 `false`（关闭重绑定）；存储侧 `RolloutSettlement.Admit`（`internal/store/telemetry_execution.go:177-194`）按 `(SourcePath, RecordFamily, CandidateKey)` 精确匹配旧待核行，命中多于 1 行时直接退回 `PutPendingUsageEvidence`，不覆盖或误删既有行，也不触及其他候选、其他来源或其他记录族的待核行。
- **独立探针验证（临时副本 `TestZZR3NativeVariants`，OTel A=10 先计，原生 rollout 含 A=10、B=4、C=3）。**
  - `double_rewrite_and_reopen`：连续改写两次、中间与之后各关闭并重开核心库再扫，总量始终 17、已计事件键不变，待核始终 1 行且每次随偏移更新为新的 `evidence_key` 与 `[offset, offset+1)`，重开后不重复替换。
  - `rewrite_then_append`：改写后追加本机新回合 E=2，总量升至 19、E 正常入账，待核仍为 1 行。
  - `rewrite_truncate_rewrite_reopen`：改写→截断 C→再改写→重开核心库，待核始终保持 1 行并换到最新偏移，不再 1→2→3 累积（最终总量 14 为基线既有的原生截断行为，即 Round 2 观察 1，归任务 5）。
  - `two_pending_candidates_and_cross_isolation`：同写改写并追加 D=2（A、D 均待核），再注入同键异源与同键同源异族（`codex_legacy`）两条干扰待核行后再次改写；A、D 各自只替换自身旧偏移行，两条干扰行保持原样（待核共 4 行）。
  - `multiple_old_matching_rows_do_not_clobber`：手工为同一 `(source_path, codex_response, candidate_key)` 预置 2 条不同偏移旧待核行后改写，旧行均不被删除，安全退回新增（共 3 行）。
- **回归用例与变异。** 新增 `TestSourceRowTelemetryResetKeepsCountedLegacyAndRebindsPendingRange/native_rewrites` 覆盖原生连续双改写与两次重开核心库；变异 `M-native-rebind`（关闭原生 `rebindPending`）使该子用例以 `--- FAIL` 报错、无编译失败，变异 `M12-legacy-rebind`（关闭旧式 `rebindLegacyPending`）使 `truncate=false` 子用例以 `--- FAIL` 报错、无编译失败。

### VCA-T4-R2-F1：CLOSED

- `internal/usage/source_row_identity_test.go:126` 新增 `TestSourceRowTelemetryIndependentLocalContinuationKeepsUnprovenPriorUsage/native_copy_thread_mismatch`，使用本机目录 `~/.codex/sessions` 下规范文件名 `rollout-2026-10-01T00-00-00-<otherThread>.jsonl` 与元数据线程 `childThread` 不一致的夹具，断言 B、C 不放行、总量维持 10。
- 变异 `M8-thread-mismatch`（将 `internal/usage/telemetry_execution.go:22` 的 `id != p.thread.String` 替换为 `id == ""`）使 `native_copy_thread_mismatch` 以 `--- FAIL` 断言失败、无编译失败。

### VCA-T4-R2-F2：CLOSED

- `internal/usage/rollout_repair_test.go:346-379` 新增 `TestRolloutCanonicalOrphanRequiresPositiveLegacyFact`，包含三个子用例：仅正量原生 Guardian（`native_only`）、仅零量旧式事实（`zero_legacy_only`）、正量原生与零量旧式并存（`positive_native_and_zero_legacy`），三者均断言同线程新无 ID OTel 正常升格为 `otel_owned` 并计入贡献。
- 三项定向变异均以 `--- FAIL` 断言失败、无编译失败：
  - `M10-counted-legacy`（去掉 `internal/store/telemetry_ownership.go:164` 的 `countedLegacy` 限定）：三个子用例全部失败。
  - `M10b-legacy-kind`（去掉 `internal/store/telemetry_ownership.go:100` 的 `event_key NOT GLOB 'codex:response:*'` 限定）：`native_only` 与 `positive_native_and_zero_legacy` 失败。
  - `M10c-positive-usage`（去掉 `internal/store/telemetry_ownership.go:101` 的正量限定）：`zero_legacy_only` 与 `positive_native_and_zero_legacy` 失败。

## 修复有没有引入新问题

- **改动面收敛。** 对比 Round 2 状态，产品代码改动仅限 `internal/usage/{codex_response_ledger,telemetry_execution,usage}.go`，全部服务于 `VCA-T4-R1-F1` 余项的原生待核重绑定与唯一候选键检查，未动及 `internal/store` 或其他包的产品代码。
- **撤回路径与重复计量。** 未引入新的删除或撤回路径；`rebindPending` 仅作用于被准入门拒绝的待核证据表 `usage_correction_evidence`，已计原生与旧式事件及已计 OTel 贡献不受影响，原生与旧式探针均无重复键或重复计量。
- **跨客户端与事务边界。** 改动全部限定在 `client == "codex"` 且 `event.SourcePath == p.entry.Path` 路径内，待核查询与替换与主发布同在一个事务内提交或回滚，未拆分事务。
- **查询扫描。** 复用既有的按 `(client, kind='pending', thread_id)` 范围查询，每个结算事务至多加载一次 `batch.oldPending`，无新增全表扫描。
- **任务 3 影响。** 本轮未触及迁移 41→42、来源行身份、重放待办、`format_id`、备份或 schema 联动，任务 3 的 PASS 结论仍成立（详见 `source-row-identity.md`）。

## 新发现

无。

## 所跑命令与结果

测试一律在独立临时副本中经 `scripts/run-go-test.sh` 执行，使用独立临时 `HOME`、`TMPDIR` 与 `GOCACHE`，`GOTOOLCHAIN=local`，Go 1.27.5；高负载下无固定时限超时。空白与 diff 检查对被评审工作树只读执行。

| 命令 | 结果 |
| --- | --- |
| 临时副本 `make vet` | ok |
| 工作树只读 `make check-whitespace`、`git diff --check HEAD -- . ':!docs'` | 都 ok |
| 临时副本 `scripts/run-go-test.sh -p 1 -timeout 25m ./internal/store/... ./internal/usage/...` | `internal/store` ok（134.84s，顶层 243 PASS / 0 FAIL / 3 SKIP）；`internal/usage` ok（446.33s，顶层 511 PASS / 0 FAIL / 0 SKIP） |
| 临时副本探针 `TestZZR3NativeVariants`（5 个子用例） | 全部 PASS（4.93s） |
| 临时副本变异 `M-native-rebind`（关闭原生 `rebindPending`） | `--- FAIL: .../native_rewrites`，无 `build failed` |
| 临时副本变异 `M12-legacy-rebind`（关闭旧式 `rebindLegacyPending`） | `--- FAIL: .../truncate=false`，无 `build failed` |
| 临时副本变异 `M8-thread-mismatch`（去掉 `id != p.thread.String`） | `--- FAIL: .../native_copy_thread_mismatch`，无 `build failed` |
| 临时副本变异 `M10-counted-legacy`（去掉 `countedLegacy` 限定） | `--- FAIL: .../native_only`、`zero_legacy_only`、`positive_native_and_zero_legacy`，无 `build failed` |
| 临时副本变异 `M10b-legacy-kind`（去掉非原生限定） | `--- FAIL: .../native_only`、`positive_native_and_zero_legacy`，无 `build failed` |
| 临时副本变异 `M10c-positive-usage`（去掉正量限定） | `--- FAIL: .../zero_legacy_only`、`positive_native_and_zero_legacy`，无 `build failed` |
| 临时副本变异 `M11-preserve-counted-legacy`（取消已有 OTel 时的保留） | `--- FAIL: .../truncate=true`，无 `build failed` |

未跑：`-race`（另有 Worker 负责）、全量套件、xcodebuild、真实语料复验（任务 10）。

## 评分

9/10。Round 2 遗留的三项 P3 均已按设计关闭，独立探针覆盖了原生双改写、追加、截断再改写及多候选/多旧行安全回退，7 项变异全部以断言失败捕获，`internal/store` 与 `internal/usage` 整包全绿且改动面干净收敛。未满分是因为 `-race` 由独立 Worker 负责且真实语料复验留归任务 10。

Verdict: PASS
Completion gate: VERIFIED
