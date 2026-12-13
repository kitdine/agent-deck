---
status: active
created: 2026-12-12
updated: 2026-12-12
---

# Codex Guardian 互证与历史计量

来源为 `ad-bug-codex-ledger-stale-proof`。2026-12-12 用户确认转入 Lane B，优先避免误计，不新增 SQLite 表或列。保留原缺陷记录和已确认的运行绑定撤销条件。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| architecture.md | [x] | [x] |
| tasks.md | [x] | [x] |
| `ux/` | n/a | n/a |

本专题修正内部计量与归属，沿用既有的冲突警告和展示方式。没有新增界面、命令或公共字段。若设计改变可见交互，须重新核对文档范围。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `evidence-codec` | [x] | [x] |
| 2. `source-proof` | [x] | [x] |
| 3. `settlement` | [x] | [x] |
| 4. `proof-plan` | [x] | [x] |
| 5. `ledger-swap` | [x] | [x] |
| 6. `scan-round` | [x] | [x] |
| 7. `read-view` | [x] | [x] |
| 8. `report-snapshot` | [x] | [x] |
| 9. `cache-guard` | [x] | [x] |
| 10. `integration` | [x] | [x] |
| 11. `compatibility` | [ ] | [ ] |
| 12. `recovery-cost` | [ ] | [ ] |

## 执行边界

以 `395f5330` 的[需求](requirements.md)（`c16a5df6`）和[架构](architecture.md)（`d4b14d03`）为准。下文 § 指架构章节。12 项共同覆盖[验收反例](requirements.md#验收反例)和 v0.10.0 契约联合验收第 2、11 项中本专题的责任。保留已有的冲突提示、显示文案和公开协议，故不单列 UX。发生新的用户可见交互或架构取舍时先回到相关文档评审。

- 本专题、`main` 的 `2419a2dc` 和 #139 的 `0f48b8f0` 共有祖先 `159f1bda`。保留专题 `usage.go` 的同位置改写撤销、既有缺失替代行为及四个账本回归中的有效约束。保留主线 `commandNow` 及会话树、首批快照测试的时钟修订。#139 相对架构核对时的 `96c2a186` 已变基，用量包内容未变。
- #139 先合入主线，#138 在该基线上完成最终集成。开发期间分别记录各自提交、组合树及差异。正式接通前核实实际汇合点的解析版本、读写入口和同名文件，尤其是 #139 的累计区间、Antigravity 的批处理和发布收尾、计价的请求读取与投影。共享文件的后合入者核对双方保留的语义并做交互复评。不得移植其他专题的实现来宣称本项完成。
- R9 未提交稿包括 `internal/usage/codex_response_ledger.go`（`1382e1a6`）、`internal/usage/codex_ledger_stale_proof_test.go`（`3990c276`）和 `docs/archive/fixes/codex-ledger-stale-proof.md`（`1c4c4b73`）。三份原件单独保留。各项从明确提交的干净副本开始，不能覆盖、清理或把原稿直接暂存到交付中。第 10 项按已审契约逐例核对 R9 的取舍，旧修复记录不在产品任务改动范围内。
- R9 以旧键推断互证的路径只作反例来源。已提交的 `TestCodexLedgerMissingSourceReplacement` 对表示数量的断言与 R9 不同。两者都要求合法迟到请求端接管后只计一次 100。验收检查事件键、实际持有者、发生和实测数、历史关系以及后续异量争议。只有逐源撤销仍得相同结论时才允许压缩等价表示。真实 `StartRun/EndRun` 与人工注入回退值分别记录。

## 依赖与验证

| 阶段 | 顺序与完成条件 |
| --- | --- |
| 证据与规则 | 1 → 2、3。2 与 3 可在分开的文件中并行。固定端点、代、分量约束、未决关系和结算输入输出，旧格式读写不丢失已有字段。 |
| 写入与读取 | 2+3 → 4，3 → 5、7，4+5 → 6，6+7 → 8 → 9。5 与 7 共享的结算结果类型由 3 负责。仅分属不同文件的读写工作可并行。 |
| 接通 | 6+9 → 10。第 1–9 项只提供内部能力，测试直接调用实际新函数、事务和两个入口适配器。第 10 项统一切换生产调用与缓存版本，移除旧写入路径并同步受影响测试。禁止临时放行不完整票、先发布新写旧读、靠运行开关或双账本过渡。接通前不声称用户路径已修复。 |
| 验收 | 10 → 11、12。隔离执行，可并行。11 的外部组合前提单列，12 不必等待外部计价线。两项及全专题所需门禁齐全才进入收口。 |

**共享文件。** 为减少冲突，1 用私有编解码与游标文件，2 负责来源解析与归约，3 用新文件。4 在 `usage.go` 只改计划与准备，5 只在新文件内处理事务迁移，6 接续 4 的准备与写入接口。7 在新文件和 `request_pricing.go` 完成读取核心，`usage.go` 共同修改按 4 → 6 → 8 → 10 串行。8 → 9 串行交接覆盖与桌面读取。6 → 10 串行处理 serving。原有两份 R9 同名文件只在 10 集中按干净基线改，1 至 9 可用内部包装承载端点及暂存数据。若拟提前改共享文件，须在依赖项完成后基于其实际内容重新核对，禁止覆盖同版本其他专题的修改。

**路径与选择器。** 下文 U、R、S、D、I、C 分别代表 `internal/usage`、`internal/scanruntime`、`internal/store`、`internal/desktop`、`internal/ingest`、`cmd/agentdeck`。花括号逐文件展开，带“新”为建议新增。路径限所列职责，已有接口足够就不修改调用方。选择器按对应包执行 `scripts/run-go-test.sh ./internal/usage -run '^(TestGuardianEvidenceCodec|TestGuardianLegacyMemberConstraints)$'`（第 1 项示例），跨包分别选取并核对每项运行，拟新增名要随实现更新，零匹配或跳过不算通过。L3 并发与恢复另用同一包装加 `-race`，性能数字单独在无 race 环境测。已有选择器用于保持基线行为，新增选择器须直接观测本项新行为。各开发、修复、评审轮限相关定向选择和相应构建、格式、vet。最终相关内容评审通过后按项目矩阵一次运行更广回归，含核心 `scripts/run-go-test.sh ./...`，相同提交已有等价 CI 则复用。文档 L0 按项目入口检查专题集合、链接、评审、空白和差异。下列测试名均为建议执行项，未运行。已有测试按专题起点核对，新增测试与基准待实施。#139 自有的 4 个选择器、C3 合成控制和 R9 草稿示例单列。

**证据与接入。** 每项依据实际前置提交开发，独立评审和适用证据门禁通过后再交给后续项。第 1–9 项以内部接口和隔离测试验证，不改变用户路径的结算、覆盖状态或缓存版本。第 10 项以前只在新函数中实现下述接入逻辑，生产调用仍沿原路径。第 10 项接通所有适配器并消除旧调用，不能依靠测试专用生产分支。第 11、12 项只补测试、夹具和验证证据，产品偏差回到责任项。

**验证环境。** 使用私有 HOME、状态根、缓存、临时目录及离线 vendor。逐次核对实际命中数和未验证范围。每项允许修改所列新文件和同包直接相关的现有用例，新增名为建议，其他包仅按明确列出的接口调整。旧版程序必须在独立副本生成合成库，禁止不同写者同时持有同一份库。用例的预期结果按有效观察历史比较，真实多出一轮有效互证、替代或撤销时不要求仅凭相同最终目录重现历史。

## 任务范围与验收

### 1. evidence-codec · L2 · 无前置 · 架构 §2、§5.1

- `U/{request_facts,codex_signals}.go`，新 `U/{codex_evidence,codex_evidence_test}.go`。给现有私有 JSON 增加可选版本、逻辑代、成员和端点定位、按用途区分的六项值与掩码、联合约束、组引用、有效与未知关系、撤销和待完成标志。规范去重、排序、长度与缺值编码、摘要和原字段复核。保留旧游标快速路径、定价和其他字段，不新增 SQLite 对象、公开字段或外部账本，不保存正文或原 ID。
- 在 `RequestFacts.Scan` 解码前从原始 JSON 识别每个成员的 Facts 键，区分可信原件、顶层赢家、缺键、人工 null、裁剪和混写。exact 四项入账中有正量且匹配失败时，可信成员 null 或执行端可达的 rollout_settings 要求归零的 cached/cache-write 至少一个原日志 null。单零锁定，双零只保存联合约束。四项无正量、不可达设置、无解、冲突副本不据此否决完整票。匹配指针区分显式零和省略。reasoning/total、独立旧式 last、累计差分、各旧尾分别判断。未知重编码不能变为已证。
- 已有 U `TestRequestFactsFollowSameCallAndSurviveScanRetry`、`TestRequestFactsLegacyReadOnlyLeavesEvidenceAbsent`、`TestCodexSignalUpgradeReplaysOnlyOutdatedSources`。新增 U `TestGuardianEvidenceCodec`、`TestGuardianLegacyMemberConstraints`，逐项断言反解、再编码、跨行矛盾、幂等和对外隐私。

### 2. source-proof · L2 · 依赖 1 · §2、§4.2、§7

- `U/codex_rollout.go`，新 `U/{codex_source_proof,codex_source_proof_test}.go`。沿用 owner、继承排除和请求边界，在默认填值前采 execution、两种 raw、原生累计、旧式 last/total。覆盖 `observeExact`、`reduce`、旧先写、迟到开口、压缩配对、尾部回填及溢出重放。普通 raw 只关联同源代同执行 turn 同请求，双写须满足原有累计条件。价格上下文与计量身份分离。保留无争议主记录准入，六项齐全相等才可互证。
- 已有 U `TestCodexRolloutAttributionDualWritePairsFirstCompatibleAtEverySplit`、`TestCodexRolloutAttributionNativePricingUsesSettingsAtResponse`、`TestCodexRolloutAttributionForkExcludesInheritedWithOrWithoutOriginal`、`TestCodexRolloutAttributionTailReadBound`。新增 U `TestGuardianSourceProofEndpoints`，比对分段和从头解析的端点、存在性、资格及本地撤销。#139 组合另由 11 检查。

### 3. settlement · L2 · 依赖 1 · §4.1–4.2、§5.2

- 新 `U/{codex_settlement,codex_settlement_test}.go`。写入、重建和读取共用纯结算逻辑，明确只读、逐源提交与整轮完成所允许的证据。物理键不能充当证据。先用响应摘要、直接根父、请求端、父回合及执行上下文分组，交叠排他分配。按独立发生选择短键或确定扩展键，保留独立 42 与未定位单次发生。禁止同 ID 传递合并和遍历顺序抢占。
- 再按同一端点在所有配对共用的约束检查实际票、替代、仅缺失和真撤销。对可能改变结果的相容历史求反例，包含从未相遇。保留独立量、唯一答案和未决关系。只在是否计量、次数或向量不定时排除未定 token 和金额并报 `session_tree_response_conflict`。仅位置不定时保留一次全局量和归属缺口。空解、取消、超限不能推出成功。数值确定后再选承载者。
- 已有 U `TestCodexRolloutAttributionConflictsRetainOccurrenceAndIndependentExecutions`、`TestCodexRolloutAttributionUnplacedResponseCountsOnce`。新增 U `TestGuardianSettlementHistories`、`TestGuardianParentTurnKeys`。覆盖原有 100 互证与新来源单报 200 后再报 300 或同批报告、独立证据接管、多边分别撤销、甲乙及第三种历史、同父双回合 242 和短键复用。首次迟到 G100 可接管、不得补票，再失 G 后 C100/200 不能据此取 100。

### 4. proof-plan · L3 · 依赖 2、3 · §2、§3.1、§5.3–5.4、§8

- `U/usage.go` 的 `PlanForCoordinator`、`scanInventory` 的跳过分类、`prepareSourceWithReplay`、`preparedSource.weight`，新 `U/{codex_proof_plan,codex_proof_plan_test}.go`。复用 `I/ingest.go` 的协调器、捕获校验和 `I/rollout.go` 的 `ReadRollout`、`MatchPrefix`，默认不改共享读协议。
- 首轮按键前缀流式普查并左连成员与检查点，覆盖无 Facts、非赢家、另一键、只有一份、全缺失、已拆分与旧写者回写。同版本也检查。两处跳过判定 之前规划，后批才出现的对端在收尾前去重补齐，不能重新等待已消费流。仅对仍可能成立且补查会影响资格的记录补证，不能因当前量唯一漏掉本轮可证关系。某端已知缺项、联合约束不可能完整或值不等，两端均不为此对打开。明文按界完整行，压缩按解码偏移合并，有合法理由才单源重放。验证身份、捕获和检查点后回填，保持游标、累计、运行和重置统计。不可读留未知并按现行条件重试。
- 已有 U `TestIncrementalScanReadsNoUnchangedContentAndOnlyAppendSuffix`、`TestScanRereadsPreservedMtimeRewriteBeforeSuffixAnchor`、`TestCompressedRolloutContinuityAndMissingSourceRetention`、`TestUpgradeBackfillRetriesFailedSource`。新增 U `TestGuardianProofReadBudget`、`TestGuardianGenerationContinuity`，按源记录打开次数与字节，覆盖重读、追加、等价压缩、真截断、缺失复用和无痕变化的能力边界。

### 5. ledger-swap · L3 · 依赖 3 · §3.2、§4.3

- 新 `U/{codex_ledger_swap,codex_ledger_swap_test}.go`。以一个摘要的全部行和事务内当前状态为输入。先暂存旧键、运行区间、绑定、事件回退及承载者，再撤旧建新，重写关系与组引用、旧新会话汇总。重复目标键在变更前拒绝整个摘要。保持 `codex:response:` 摘要首段与原查询范围，覆盖短键和扩展键混写、级联删除、占用旧键及退回短键。
- 同执行仅换键、缺失或无变化重建保留有效依据。真改写即使同键同偏移也同步撤销 `usage_run_sources`、`usage_run_bindings` 和 `usage_events.run_id`，新执行只按自身范围重新绑定。未计量、未定位和更换持有者不得借用旧 Provider、倍率或运行。保持已提交 `publishPrepared` 的撤销能力。
- 已有 U `TestCodexLedgerSamePositionResetRevokesRun`、`TestRebuildPreservesStableRunBindings`、`TestRolloutPlainReappearancePreservesExistingRunBinding`、`TestSessionRebuildPreservesUnchangedRowsAndRemovesEmptySessions`。新增 U `TestGuardianLedgerSwapAtomicity`、`TestGuardianRunBindingMigration`，用两个连接核对可见快照、冲突键及撤回/重绑间失败回滚。

### 6. scan-round · L3 · 依赖 4、5 · §3、§5、§8

- `U/{usage,source_pipeline,cold_publish}.go`，新 `U/{codex_scan_round,codex_scan_round_test}.go`。`R/serving.go` 与新 `R/guardian_round_test.go` 承接跨批协调，`R/scanruntime.go` 普通共享路径只按需传递。外层持有完整清单和起点，`usageWriter` 在事务提交成功后才记本源结论。覆盖未变、复用、补证、缺失、失败、检查点竞争重备、512 行或 25 ms 合批与保存点回滚。冷写、仅补事实、`publishPrefix` 不绕过同源去重、工具、信号、OTel 排他、游标与覆盖的一致发布。不能确认早期前缀无关时走完整来源事务。
- 逐源撤销立即生效，保住未受影响原证和失败高优先级来源。临时结果持久标未完成，禁止旧新交叉配对、提前裁剪、永久替代或重复计量。外层收尾重新核实两端、代、检查点、所有批次与并发变化，仅对共同有效且依赖齐全的端点签发。按摘要原子提交，未完成可从新清单恢复，未变不重写。
- 调整 `Scan/ScanInventory`、逆序 `Rebuild`、共享 `FinalizeInventory` 三条路径。无差量、仅移除、无批次、全缺失都须完成核对，消除仅在 recovering 或 PendingMissing 时结算的限制。避免 0 批次先走非 batch ScanInventory 又重复收尾。按实际重试条件在关系结算和允许的缺失处理后推进指纹。`R/serving.go` 每批新建 Service 并共享同一轮，保留真正未变单批优化，取消仅凭 metadataOnly 提前完成。两域分别收尾、准备身份、核对头和 epoch、捕获与提交终点、失败和待核状态后各完成一次。允许批间发布实际未完成覆盖。真正已证空的今日结果仍早于全局派生。无跨库事务承诺。
- 已有 U `TestParallelReduceMatchesSerialPublication`、`TestColdPublicationFailureRollsBackAllBatches`、`TestLargeFirstImportBlocksMatchSingleTransaction`、`TestFinalizedInventorySettlesOnlyWithoutRetries`，R `TestServingFirstBatchPublishesBeforeHistoryAndRetainsFullInventory`、`TestServingMetadataOnlyNoopProvesTodayZeroBeforeGlobalDerivation`、`TestServingEmptyInventoryReconcilesLikeOrdinaryScan`、`TestIdentityIncompleteInventoryCannotReportCompleted`。新增 U `TestGuardianRoundCommitBoundaries`，R `TestGuardianBatchFinalization`。断言每个提交切点、重试与零工作路径的实际次数。

### 7. read-view · L3 · 依赖 3 · §4.3、§5.1–5.2、§6

- `U/{request_pricing,session_tree,session_usage,session_quota}.go`，新 `U/{codex_read_view,codex_read_view_test}.go`。复用 `openPricingRead` 的同一只读事务，按完整摘要读原键和约束，先结算发生与差量，再按原时刻精度和键排序，最后才做实测、窗口、模型、会话、树、分区筛选、计数和分页。不能由 SQL 缺事实回退值认定实测或签发新票。对旧账本中仍有独立证据的数量和所有相容历史一致的量保持可见。
- 为 `usage.go` 中的直接读取准备同源接口，交由 8 接入。统一 `visit/visitPage`、`PriceInvocations`、`events/eventsRangeFiltered`、`ReadSessionRows`、`readSessionUsageOnce` 的独立 COUNT、调用条目和额度调用集。发生未定时不占页、不计金额和调用，缺口块为 null，已证空才为零。核对 guardian/self/descendants/total、未定位、根数与独立 42。树代际改变有界整次重读。
- 取物理与投影两侧受影响会话并集，用全时域执行重算 first_at、last_at 和独立的进程 started_at，覆盖普通行、工具、跨分区及运行映射。200 撤下后普通 42 的归属、渠道、原因、倍率和额度须等于正式撤下后重算，加入更早进程起点与精确运行对照。禁止单连接读事务内重入 Store.DB。
- 已有 U `TestRequestPricingReadsAdmittedInvocationsAndSharedAmounts`、`TestRequestPricingReadOnlyCatalogWithoutFactsTables`、`TestCodexSessionTreeUsageReadsFollowOneCommit`、`TestCodexSessionTreeUsageReadsBoundAVectorThatKeepsMoving`、`TestCodexSessionTreeGuardianMovesAndRootDenominators`。新增 U `TestGuardianReadProjection`、`TestGuardianProjectedSessionSpan`，覆盖跨窗口寄存、空页、只见 42 与缺失事实。

### 8. report-snapshot · L3 · 依赖 6、7 · §6

- `S/source_coverage.go`，`U/{usage,signals_report,signals_batch,signals_cost,signals_metrics}.go`，`C/{main,source_coverage,session_origin}.go`。新 `S/source_coverage_snapshot_test.go`、`U/codex_report_snapshot_test.go`、`C/guardian_no_scan_test.go`。接入 7 的直接事件和工具跨度读取。让 `ReadSourceCoverage` 复用可接收现有事务的内部查询，保留缺表、头、epoch、清单状态、计数和错误语义。信号只调整相关读取边界。
- 非交互统计默认读取全部信号。让 `WorkflowMetrics` 的 `workflowSessionStarts` 和 `workflowCalls` 与活动成本、工具统计、用量、选期、来源覆盖及警告使用同一个核心库只读事务。只调整查询入口及事务传递，复用现有算法。禁止在该事务内重入 `Store.DB`。会话范围仍只筛选信号，用量合计保持原范围。
- `C/session_origin.go` 只调整 `scopedSignals` 的报告回调衔接。无索引及允许回退的路径也要一次读完报告。有索引时在报告事务外沿用 `Reader.Select` 的筛选和代际复核，每次回调重取完整报告。若选择窗口取决于数据，须与报告事务内确定的范围核对。窗口或代际变化时丢弃整份结果，有界重试，不能复用上一次的用量或信号。保留现有筛选不可用和重试耗尽语义。
- 取一次 now、时区与定价截止。把 `resolveUsageRange` 中依赖数据的 all 起点移入同一读取，取投影最早发生与已分类信号起点较早者，均空才回退当天。无期间 summary 仍为全量。`SummaryRange` 与 `readStats` 均先看发生、收警告、后计价，替换命令回调后另查覆盖的路径。命令须在事务成功结束后统一输出，保留筛选、JSON partial、文本标准错误与退出语义。响应、价格、来源覆盖三类警告独立合并。
- `usage summary --no-scan`、`usage stats --no-scan`、桌面免扫描只依据同一已提交快照，禁止开来源、枚举、启动扫描、迁移、变更游标及写入缓存。补回文件未提交前不改结论。覆盖未知、partial、update_pending、旧 schema 不可用、全缺失仍有独立量。保持 `usage sessions` 空结果和 `session show --tokens`、查看器适用警告，不增公开字段。
- 已有 C `TestStoredOnlyCoverageWarningsAndNoMigration`、`TestStoredOnlyCoverageReadFailureIsNotSuccessfulPartialData`、`TestUsageNoScanUsesStoredAggregateUntilDefaultScan`、`TestSessionShowTokensUsesEventTimeUsageAndInvocationPagination`、`TestQuotaSessionReportLegacySchemaIsReadOnly`，S `TestSourceCoverageCommitRollbackAndFiniteInventory`。新增 C `TestGuardianNoScanSnapshot`，U `TestGuardianReportReadCut`，S `TestGuardianCoverageReadTx`。选期后、计价后、仅改覆盖时插入并发提交，验证单次输出不混代。
- 在 `TestGuardianNoScanSnapshot` 中，分别以无会话索引和正常会话筛选执行非交互 `usage stats --no-scan`。在读取用量后、两次工作流查询之间分别用第二连接提交新用量、已分类回合、编辑记录和覆盖状态。核对总量、范围内工作流指标、覆盖状态和警告完全对应同一次提交前或提交后的结果。再核对筛选重试、回退及单连接读池，不能混用快照或等待自身占用的连接。

### 9. cache-guard · L3 · 依赖 8 · §6

- `U/{projected_events,presentation}.go`，`D/{desktop,derived_cache,serving_cache}.go`，为 10 准备 `D/serving_cache_test.go` 受影响的旧断言，新 `U/codex_projected_cache_test.go`、`D/guardian_cache_test.go`。`S/{usage_partitions,serving_generation,derived_generation}.go` 用作核对现有能力，禁止新增触发器或迁移。
- `presentationInputsOnce`、`Build/loadUsage`、`BuildToday`、`prepareServingSnapshot` 共用已核对投影与核心覆盖。窗口、模型、归属或跨度变化核对旧新全部分区和普通行。仅 Facts、非赢家、运行区间、清单状态变化及 dirty 合并都要检出。核心/会话 epoch、revision、schema、树、覆盖头和状态、时间、完成数、窗口、价格及内容前后校验，必要时私有摘要补足或绕过不可验证的路径。校验失败只读重算，有限重试耗尽按不可用处理。
- 接通时递增私有 `projectedEventAlgorithmVersion`、`derivedSnapshotCacheAlgorithmVersion`、`servingContentVersion`（专题起点 9、4、3，按实际汇合点取值）。保留 envelope、wire、公开 header。D 的 `TestServingSnapshotRetainsRevisionStaleDataAndRejectsEpoch` 以 core.SetSetting 触发旧 stale 命中，需保留 epoch 拒绝并分测用量代变化必须失效、可证无关的会话侧陈旧展示。用量失效时禁止返回或写回旧的 200。
- 已有 U `TestPresentationTreeWarningsAgreeAcrossFullIncrementalAndCachedReads`、`TestProjectedPresentationMatchesFullOracleThroughCorrections`，S `TestUsagePartitionSessionSpansAndPricingInvalidation`，D `TestDerivedSnapshotCacheMissDoesNotWriteAndRejectsClockRollback`、`TestServingSnapshotRechecksIdentityAfterRead`、`TestServingSnapshotReadOnlyBootstrapAndTodayOracle`。新增 U `TestGuardianPartitionDependencies`，D `TestGuardianCacheReadParity`。分别强制有效命中、失效回退和无缓存直读，同证据的用量、金额、树、覆盖与警告一致，旧冲突与旧无警告均不得遮挡恢复。

### 10. integration · L3 · 依赖 6、9 · §1–6、§9

- `U/{codex_response_ledger,codex_ledger_stale_proof_test,usage,source_pipeline,cold_publish,request_facts,codex_signals,codex_rollout,request_pricing,projected_events}.go`，`R/{serving,scanruntime}.go`，`C/main.go`，`D/{desktop,derived_cache,serving_cache,serving_cache_test}.go`。仅限接入既有组件、移除被替代的分支、切换版本与同步直接受影响的断言。新 `U/codex_guardian_integration_test.go`、`R/guardian_integration_test.go`。覆盖第 1–9 项列出的必要入口文件，包括会话、信号、来源覆盖和缓存适配器，限于改接已验证的调用。若还有未完成的核心算法，退回所属项，避免在此重复实现。
- 将 `publishCodexResponses`、`retireMissingCodexRepresentations`、`publishCodexLedger` 的生产调用统一接到 3、5、6，连通新旧游标和成员、普通/重建/共享/用量单域扫描、读取和桌面缓存。验证前置函数真正被调用，去除以当前赢家、changed_at、仅旧键、同量副本或逐源临时共存推断互证的路径。删除依赖表示数量的错误假设，保留验证旧行为的阳性对照。
- 已有 U `TestCodexLedgerMissingSourceReplacement`、`TestCodexLedgerMismatchedGuardianKeepsHistory`、`TestCodexLedgerMissingSourceKeepsIndependentExecution`、`TestCodexLedgerSamePositionResetRevokesRun`，R `TestCodexRolloutAttributionRoundPublishesCanonicalOwner`，C `TestCodexSessionTreeGuardianSubtotalLeavesTheRequesterWhenTheChildProvesIt`、`TestCodexSessionTreeConflictingResponseIsACoverageGapNotAnAmount`，D `TestCodexSessionTreeDesktopCountsProjectsCoverageAndWindow`。新增 U `TestGuardianLifecycleReplay`、R `TestGuardianWholeRoundParity`。草稿的 `TestCodexLedgerEstablishedGuardianVoteLifecycle` 等不在提交内，不能列作现有通过项。
- 等价起点分别走普通首扫和重建，正反文件序、追加切分、同批与迟到、单批多批、未变重扫和重启。覆盖 Multi 删 G 后一次 200 未定位，Order 的旧 C200 不与新 A200 相遇且保住 100，Late 的重用 G 路径不能补票，Binding 仅换键不丢运行。每一切点查成员、边、发生、实测、六项、事件键、物理持有者、运行区间/绑定/回退、Provider、树各块、金额、额度和警告，不能只比总和。

### 11. compatibility · L3 · 依赖 10 · §2、§5–7、§9

- 新 `U/{codex_guardian_compat_test,codex_guardian_pricing_test}.go`、`C/guardian_upgrade_test.go`，按需新增隔离合成来源 `U/testdata/codex_guardian/`。旧程序在各自私有隔离根正常写出、同一份起点复制后按不同入口读取。记录实际写者提交和格式，旧格式等价构造、人工注入分列。禁止真实历史数据和私有原型成为通过依据。
- 已有 U `TestUpgradeBackfillsRequestFactsOnce`、`TestCodexRolloutAttributionRereadRetractsFromAnotherSourcesRow`、`TestRequestPricingHistoricalRatesThroughTheReader`、`TestModelsDevDiagnosticsUsesPaidGuardianRoute`。新增 U `TestGuardianWriterRoundTrip`、`TestGuardianPricingKeySet`，C `TestGuardianUpgradeNoScan`。覆盖 v0.9.0 旧式 123、G 存在首扫一次 200 并在删除后保持、升级前无 G 且无原生旧量时两独立执行 400。含原生成员旧写者、专题新→旧部分/全部回写→新、同版本、已拆分、全缺失、暂不可枚举和补回。R9 如经授权复现须单独标为草稿。
- 旧库字段对照固定 B100 和同源普通 raw100 为 (100,10,20,1,2,120)，B200 明写 (200,10,20,0,2,220)，G200 省略或原日志 null。可信原件排除 200，免扫描、普通首扫、重启、重建均应保住一笔 100，首扫不为该对补读。交换两端测执行上下文，换 cached 重做，再测双零只知至少一项无值。显式零阳性在两票同时有效时冲突，去掉 raw100 后共同有效可确认 200。无正量、reasoning 未知、裁剪、来源不明及原键被人为置空依可核实条件求解。能改变结论才降级，未提交补证不改读数。
- #139 自有 `U/codex_chunk_parity_test.go` 的 `TestCodexChunkCoveredInterval`、`TestCodexChunkUnprovenInterval`、`TestCodexChunkPriorDualAndNextRequest`、`TestCodexChunkUpgradeFifteen` 在 `96c2a186`、`0f48b8f0` 及含该线的组合树中可选。新增 U `TestGuardianIntervalInteraction` 置于具备区间能力的组合验收范围，缺少区间能力时本项组合验收保持未完成。先分别验证两线再验同一组合树。保留 observe/observeExact 返回值、complete、coveredInterval、intervalEnd 和 revisit。版本 15→16 的重放与关系补证共用捕获分别记账。100+200+300 只计 600，不再加差分 500，断链或无证不推残差，raw 不增调用。不要移植 #139 的生产改动到本专题。
- C3 依据 `codex-auto-review-pricing` 架构对象 `8114fcd0ad04326ca7bbf13c004c56b198d72d17`。`U/pricing_reconcile_{export,adapter}_acceptance_test.go` 不在三个指定提交内。`TestPricingReconcileExportControls` 是该线带 `-tags agentdeck_acceptance` 的合成选择器，待有对应文件后在相同组合口径下核对。专题自身以合成数据检验键非空、唯一、行数、窗口及 `SHA-256(client + NUL + event_key)`。两种顺序重放同键集，父回合扩缩键须有预期差集，独立核对定价证据补撤时的计量不变。禁止把预期换键当作 C3 豁免。
- 正式 C3 同钟比较须固定 Guardian 与 #139 的计量版本，先窗口后全键集，差集非空即停报主控。键集相同后只允许 Codex、原标签 codex-auto-review、实际模型空、免费未命中、基线及候选 reasons 分别为 model_unresolved 和 model_mapping_unproven、候选 display_name/unverifiable/no_interval 九项同时成立且其他共享列相等。候选换时 T2 重算、来源不变检查仍归该线。此处只交合成控制和接口前提，不能代替原线正式验收或擅自调整冻结基线。

### 12. recovery-cost · L3 · 依赖 10 · §3、§6、§8–9

- 新 `U/{codex_guardian_recovery_test,codex_guardian_scale_test}.go`、`R/guardian_restart_test.go`、`D/guardian_recovery_test.go`。只补隔离故障与规模验证。已有 U `TestPublicationWaitPreservesSourceAndCancellation`、`TestFailedRebuildKeepsOwnerTransferPending`、`TestCompressedHistoryCancellationResumesWithoutOpeningCommittedFiles`，R `TestRecoveredServingRoundCompletesAfterCrashedInventoryAcceptance`、`TestServingClosingScanKeepsAcceptedCursorAndNextRoundImportsAppend`，S `TestInventoryLaterBatchFailureDiscardsStagingAndKeepsHead`，D `TestDerivedSnapshotCachePublisherRejectsConcurrentGenerationChange`。新增 U `TestGuardianRecoveryCuts`、`TestGuardianEvidenceGrowth`、`BenchmarkGuardianSettlementScale`，R `TestGuardianRestartConvergence`，D `TestGuardianRecoveryCacheParity`。基准单用 `scripts/run-go-test.sh ./internal/usage -run '^$' -bench '^BenchmarkGuardianSettlementScale$' -benchmem`。
- 注入来源保存点、冷写前缀、批间、换键撤回与绑定中间、关系提交前后、两域先后完成、快照发布前后中断。含同位改写、并发检查点变动、不可读恢复、取消、内存/SQL/磁盘限制。验证失败回滚边界、无关来源提交、无半轮签发、无重复事件或孤立运行、头/epoch/覆盖不虚标及下一轮收敛。覆盖无来源、混合来源、旧缓存和仅覆盖变化。
- 分别放大来源数、事实字节、单摘要键数 k、表示 n、实际及未决关系 e、改写比例、压缩范围、读取差量。记录普查次数、目标/无关来源字节、保留事实体积、峰值内存、写事务时长、取消与重试。检查每个来源不会重复做全账本扫描，证据齐备的未变来源不重开、不重复写入，等价副本轮换不随轮次增长。按同一摘要的键数 k、成员数 n、关系数 e 核对原列表 `O(k·n)` 和新增 `O(n+e+k)`，密集边可达平方，联合搜索有指数风险。超限不得截断后作肯定结论。相同基线同数据报告差异，不凭空设性能阈值。

## 需求覆盖

| 需求场景或架构责任 | 首要任务 | 组合验证 |
| --- | --- | --- |
| 身份、分量、原件、跨游标、新旧双写与隐私 | 1、2 | 4、11 |
| 100 保留、独立接管、同量不转票、争议与真撤销 | 3、5 | 10、11 |
| 甲乙历史、目录不可枚举、未知关系及可选字段 | 1、3、4 | 7、8、11 |
| Multi、独立 42、同父多回合、键迁移、Binding | 3、5、7 | 10、11 |
| 首次匹配、接管后异量、Order、Late、部分覆盖 | 3、4、6 | 10、12 |
| 首扫、混写、无变化、批间临时结果与整轮恢复 | 4、5、6 | 10、11、12 |
| 全局、树、空页、跨度、期间、警告与额度 | 7、8 | 9、10、11 |
| 免扫描、三层缓存、并发头变化和提交后恢复 | 7、8、9 | 11、12 |
| #139、价格证据与 C3 键集 | 2、3、7 | 11 |
| 增长、回收、有限读取与失败预算 | 1、3、4、6、9 | 12 |

专题收口时按文档工作流核对稳定契约和归档。实施及验收只使用隔离合成数据，禁止修改用户状态、迁移真实数据库或再次读取历史副本。不得改变 SQLite 结构、价格规则、公开输出或其他专题的交付范围。
