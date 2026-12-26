---
status: active
topic: versioned-client-adapters
subject: no-withdrawal-replay
---

# no-withdrawal-replay 任务评审

## Round 1 — 2026-12-23

**评审者**：独立冷评审 Reviewer（第 1 轮，只读），Claude Code，模型 Claude Opus 5.5（`claude-opus-5-5`），派发档位 high。作者为 Codex `gpt-6.2-sol`（high）。

**对象**：分支 `t3/versioned-client-adapters`，HEAD `b25d1e2091207f7e70ed2ff4d83214518288d3ae`。候选是未提交的 24 个文件。

**指纹**（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）：开始与结束均为 `e1f2d2184843679bd0c391d5e09c1555cec77b03`。

**结论**：FAIL，评分 6/10。一项 P1（F1）、一项 P3（F2）。

### 方法

- 读了 tasks.md 任务 5 节、architecture.md 的「重放」「去重边界」「不撤回与脱离」「持久化」各节，以及 requirements.md 的「不撤回规则」。
- 读了全部生产代码 diff：`usage.go`、`source_replay.go`、`codex_history.go`、`codex_response_ledger.go`、`codex_rollout.go`、`telemetry_execution.go`、`source_pipeline.go`、`ingestion_statements.go`、`antigravity.go`、`store/source_coverage.go`、`cmd/agentdeck/main.go`，以及 `no_withdrawal_test.go` 和改动过的既有测试。
- 交叉核对了相关既有代码：`publishColdSource`、`beginSourcePublication`、`finishMissingSources`、`FindCommittedUsage`、`rolloutExecutionFacts`。
- 作者自报只当作输入。测试和探针在仓库的临时副本中运行，没有换 HOME，没有碰真实状态，评审结束时已删除。

| 命令 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh ./internal/usage/...`（首次，默认 10 分钟） | 运行到 `TestSourceTurnShapesMatchBaselineOnLongSession` 时撞到包级超时；已完成的 394 个顶层用例全部通过。当时机器负载为 240–784，判定是环境问题 |
| `scripts/run-go-test.sh -timeout 60m ./internal/usage/...`（重跑） | 519 个顶层用例通过、0 失败、0 跳过 |
| `scripts/run-go-test.sh ./internal/store/...` | 242 通过、0 失败、4 跳过（helper 子进程用例本来就跳过） |
| `scripts/run-go-test.sh ./cmd/agentdeck -run 'TestUsageDiagnoseEvidenceConflictAndStoredCoverage\|TestStoredOnlyCoverage'` | 3/3 通过 |
| `git diff --check HEAD`、`bash scripts/check-whitespace.sh` | 都通过 |
| 评审探针（临时测试文件，只在副本里） | 5 个 Claude 探针中有 4 个失败（复现 F1）；1 个 Codex 探针通过 |

没有跑 race、全仓全量、真实语料，也没有跑 `make vet`。

### 逐项判断

1. **不撤回**：成立，例外是 F1。确认截短或改写后，`detachMissingReplayFacts` 和 `mergeCodexHistory` 会把缺席的事实转成 `detached:` 键，事件键、向量、请求事实和运行绑定都保留，整源 DELETE 已经移除。来源缺失时只清除该来源的待核项，不删事件。Codex 压缩归档成 `.jsonl.zst` 不受影响。
2. **迟到 Guardian 与跨来源同一事件**：成立。等量 Guardian 归为已有表示；零量、冲突和无关联的 Guardian 记为待核并保留旧量；raw proof 保持活跃；非法 Guardian 仍被主线拒收。排重沿用任务 3 的行身份和任务 4 的客户端谓词。
3. **SQLite**：成立。发布事务先用 no-op UPDATE 拿写锁，没有新增先读后写的 deferred 路径。待核、脱离、游标和覆盖写在同一个事务里；注入点前移后的回滚测试仍然通过。生产代码没有新增墙钟读取或 SQL 时间函数。
4. **回归**：任务 3、4 的测试都通过。既有测试改断言的地方都对应「用了就是用了」规则。`replaced` 不再统计强制重读，属于 cli-design 的同步范围，归任务 11。Claude 的同键修订在改写和恢复场景下有回归，见 F1。
5. **测试质量**：大体有效。12 项变异里 10 项被击杀；M5b 存活，见 F2；M12 判定为等价变异。

### 发现清单

#### VCA-T5-R1-F1（P1）Claude 同一消息的流式修订在改写或恢复后被误判为冲突：少计用量，待核永久残留

- **位置**：`internal/usage/usage.go:2659`（`unproved := existingPath != e.SourcePath || replay.sourceMutated`）、`:2675`（`errConflictingReplay`）、`:2061`（`finalClaudeReplayEvents` 只在 `reset && !sourceMutated` 时调用）。
- **原因**：Claude 的一次读取里，同一个 `message.id` 常有多行，output 逐步增大。在来源被改写、来源路径不同（恢复到新路径）、或已有事实已经脱离而原路径追加恢复这三种情况下，读取内的每一次修订都被单独拿去和已提交的值比较，并被直接判定为未证实。比较时也不区分「本事务刚插入的行」和「事务开始前已经计入的行」。
- **复现**：每个场景都用 `claudeUsageLine`，再拼一条同 id、`output_tokens` 为 3 的 final 修订。

  | 场景 | 文件变化 | 结果 |
  | --- | --- | --- |
  | a. 改写，消息原有 | `[m0, m1(out=1), m1(out=3)]` 改成 `[m1(out=1), m1(out=3)]` | m1 仍是 3，但 pending=1 |
  | b. 改写，消息新出现 | `[m0, m9]` 改成 `[m0, m1(out=1), m1(out=3)]` | m1 入账 out=1，总 output 是 3，应为 5，并且 pending=1；随后 `Rebuild()` 加再扫描，仍是 out=1、pending=1 |
  | c. 原件删除，等价副本恢复到新路径 | 原件删除，新路径写入 `[m1(out=1), m1(out=3)]` | pending=1 |
  | d. 截短后原样追加恢复 | `[m0, m1×2]` 截成 `[m0]`，再追加 `[m1×2]` | pending=1 |

  每种情况下覆盖账本都会一直是 `failed`，`usage diagnose` 一直报 `usage_evidence_conflict`，报表一直带 `source_coverage_partial`；后续追加和 Rebuild 都清不掉。
- **影响**：场景 b 违反「不漏计」。a、c、d 是任务 5 测试要点「Claude 缺失、缩短、改写、原键恢复、同键修订」要求覆盖的场景，却产生永久的假部分覆盖。既有测试 `TestClaudeReplayUsesFinalMessageRevision` 只覆盖追加和非改写的 Rebuild。
- **建议**：所有 Claude 重放和副本路径都先按键归约到读取内最终的那次修订，再和事务开始前已提交的值比较；同一读取内的较早修订不应进入冲突判定，也不应写入待核。把场景 a–d 加成回归测试，断言总量和 pending=0；场景 b 还要断言 output=5，并断言 Rebuild 之后仍然一致。

#### VCA-T5-R1-F2（P3）`codexDigestsForSource` 按原路径反查脱离摘要这一要求没有测试保护

- **位置**：`internal/usage/codex_response_ledger.go:329`；测试在 `internal/usage/no_withdrawal_test.go:72`。
- **触发**：把第二个参数从 `sourceid.Detached(...).Stored` 改成原路径（M5b），`NoWithdrawal|CodexRolloutAttribution|Guardian|Replay` 选择器全部通过。测试只用 `alternatives=true` 调用这个函数，并直接把 history 路径当入参，绕过了「由原路径同时查它的脱离键」这条分支。补跑的「截短后按追加原样恢复」Codex 探针在变异前后都通过，暂时没能证明用户可见的后果。
- **建议**：在 `no_withdrawal_test.go` 里加一条断言：对原路径用 `alternatives=false` 查询时，也能找到原响应摘要；或者加一个只走原路径查询的场景测试。

### 变异清单

| 编号 | 变异 | 结果 |
| --- | --- | --- |
| M1 | 恢复整源 `DELETE FROM usage_events WHERE source_path=?` | 击杀（17 个顶层用例失败），如 `--- FAIL: TestClaudeNoWithdrawalReplayPreservesHistoryAndOriginalKey` |
| M2 | `detachMissingReplayFacts` 直接返回 | 击杀：`--- FAIL: TestLegacyNoWithdrawalReplayHoldsOnlyUnprovedUsage` 等 |
| M3 | `mergeCodexHistory` 不保留已计响应 | 击杀：`--- FAIL: TestCodexResponseNoWithdrawalAfterTruncateAndLateGuardian/raw_proof` 等 |
| M4 | 未证实的同键改值也允许覆盖 | 击杀：`--- FAIL: TestClaudeNoWithdrawalReplayPreservesHistoryAndOriginalKey` |
| M5 | 摘要查询去掉脱离路径（未使用 import） | 编译失败，不计击杀 |
| M5b | 同 M5，改成可编译版本 | 存活，见 F2 |
| M6 | 覆盖提交忽略待核 | 击杀：`--- FAIL: TestUsageDiagnoseEvidenceConflictAndStoredCoverage` |
| M7 | `codexDuplicateGuardian` 恒为 false | 击杀：`--- FAIL: TestCodexResponseNoWithdrawalAfterTruncateAndLateGuardian/equal_Guardian` 等 |
| M8 | 关闭累计跨断点待核 | 击杀：`--- FAIL: TestLegacyNoWithdrawalReplayHoldsOnlyUnprovedUsage` |
| M9 | 确认缺失的来源保留待核 | 击杀：`--- FAIL: TestClaudeNoWithdrawalReplayPreservesHistoryAndOriginalKey` |
| M10 | 旧式重叠不再待核 | 击杀：`--- FAIL: TestLegacyNoWithdrawalReplayHoldsOnlyUnprovedUsage`、`--- FAIL: TestScanSourceMutationScenarios` |
| M11 | Diagnose 隐藏冲突计数 | 击杀：`--- FAIL: TestUsageDiagnoseEvidenceConflictAndStoredCoverage` |
| M12 | `retireMissingCodexRepresentations` 不跳过已删来源 | 存活，判定为等价变异：随后的 `peers.add` 只接受 `changed_at>0` 的来源，已删来源本来就被拒绝 |

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-23

### 评审信息

- **结论：FAIL，综合评分 7.5/10。** 第 1 轮的四个场景与 `VCA-T5-R1-F2` 已修好；`VCA-T5-R1-F1` 还剩一个同根变体，由 `VCA-T5-R2-F1`（P2）承接。
- **评审者：** 独立冷复评者，新会话；Claude `claude-opus-5-6`，派发档位 `high`。修复者为作者线程 Codex `gpt-6.2-sol`（high）。
- **候选：** `t3/versioned-client-adapters`，HEAD `b25d1e2091207f7e70ed2ff4d83214518288d3ae`，候选未提交。
- **开始指纹：** `506f09ef372680a8db45c1c58d8c0e6980116d4e`；**结束指纹：** 相同（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）。
- **方法：** 阅读任务 5 一节、architecture 的重放、去重边界、不撤回与脱离各节、requirements 的不撤回规则、第 1 轮记录、相关生产代码与测试；自写 32 个 Claude 序列探针，在候选与 HEAD 两份副本上对照；从冻结语料的克隆中取 41 份真实 Claude 会话，每份按 6 种方式回放并对照 HEAD；10 项变异。全部在临时副本与临时 HOME、状态目录中执行，仓库未修改。
- **未覆盖：** race、全仓测试、`make vet`；整份语料首导；Codex 与 Antigravity 的真实语料回放。

### 第 1 轮发现的关闭情况

| 发现 | 判断 |
| --- | --- |
| `VCA-T5-R1-F1` | 原四个场景 a–d、它们的组合，以及 a、c、d 只有时间戳不同的真实形态，用量都正确，待核为 0。修复只覆盖「事务前已计入的是最终修订」；已计入中间修订后来源换路径、被改写或脱离仍误判为冲突，由 `VCA-T5-R2-F1` 取代。 |
| `VCA-T5-R1-F2` | 关闭。新断言对原路径用 `alternatives=false` 查询，走到由原路径查脱离键的分支；去掉该查找后 6 个子用例全部失败。 |

### 归约与清理的回归判断

| 问题 | 判断 |
| --- | --- |
| 合并掉不同的用量 | 未发现。键是会话加 `message.id`，取读取顺序的最后一条，与 HEAD 的后写覆盖一致。语料 38,959 条消息中，同文件同键的向量变化为 0，跨文件同键为 0。 |
| 同键真实冲突 | 保留原量并登记待核；同读取内两次修订、追加后重建、换新路径、两文件并存均符合预期。 |
| 分块边界两侧同键 | 首导，以及已计入中间修订后再追加大块内容，都不重复也不遗漏。 |
| 首导与增量的差别 | 41 份真实会话整份首导和切断后追加，output 合计都等于逐消息最终值，工具数一致，待核为 0。 |
| Codex 与 Antigravity | 归约与流式证明只在 Claude 路径执行，未波及；整包测试通过。 |
| 重建误清真实待核 | 未发现。真实冲突连续重建两次仍保留 1 条待核，原内容恢复后才清除。 |

### 发现清单

#### VCA-T5-R2-F1 · P2 · 已计入中间修订的 Claude 消息，在来源移动或改写后被永久判为冲突，并丢失该行的工具调用

- 位置：`internal/usage/usage.go` 约 2664 行，`unproved := existingPath != e.SourcePath || replay.sourceMutated` 为真时直接判冲突，不会走到约 2673 行的 `provesClaudeStreamCompletion`；约 1828 行，较早快照只在同路径、未改写的整读中保留；`publishFacts` 的 `rejectedOffsets` 把冲突行上的工具调用一并跳过。
- 复现（m1 有两行，output 为 1 和 3）：

| 序列 | 候选 | HEAD |
| --- | --- | --- |
| 扫描 `[m1(1)]`，移到新路径并写成 `[m1(1), m1(3)]`，再扫描 | output=1，待核 1；重建后不变 | output=3，待核 0 |
| 扫描 `[m0, m1(1)]`，改写成 `[m1(1), m1(3)]`，再扫描 | m1 停在 1，待核 1；重建后不变 | m1=3，待核 0 |
| 扫描 `[m0, m1(1)]`，截成 `[m0]`，追加 `[m1(1), m1(3)]` | m1 停在 1，待核 1 | 正确 |
| 移动、改写两种序列，两行 output 相同、只有时间不同 | 用量正确，待核 1；重建后不变 | 待核 0 |
| 扫描 `[m0, m1×2]`，在 m1 两行之间截断，再追加原行 | 用量正确，待核 1，后续追加不清；重建可清 | 待核 0 |

- 真实会话回放（41 份，切点在某条消息的两行之间）：切断后移动、切断后移动再重建、切断后原地替换三种方式下，候选 41/41 份留下待核，合计少 24 条工具调用（总数 1,510）；HEAD 无待核、工具不少。
- 触发路径的依据与限度：77.9% 的 Claude 消息有多行，首末行间隔中位数约 2 秒、p90 约 20 秒，活跃时间约 17.2% 处在某条消息的首末行之间，扫描先计入中间行是常态；语料状态库里有一份会话确实从一个项目目录移到了另一个。但那次移动时已计入的 80 条都在各自的最终行，「切在消息中间」与「移动」同时发生没有观察到实例；Claude 主动改写或截短文件也没有找到直接证据。当前语料里同一消息各行的 output 都相同，所以眼下的真实后果是待核残留与工具缺失，少计只在 output 逐行递增的记录上出现。
- 影响：该来源的计量覆盖一直是 `failed`，报表一直带 `source_coverage_partial`，诊断一直报 `usage_evidence_conflict`；移动与改写两种情况没有自愈途径。不符合 architecture「确认同键原位修订才按新值更新」与「工具和信号仍按来源重建」。HEAD 没有这个问题，属于本任务引入的回归；组合少见，定为 P2。
- 建议：首读新路径和改写重读时，也保留本次读取中被归约掉的较早快照；已计入的模型、时间和向量与其中某条较早快照完全一致时接受最终修订，跨路径或改写后不比较旧偏移，只有时间推进而 output 不变也应接受；对 Claude，冲突只拒绝用量事件，不跳过同一行的工具调用；补回归测试覆盖上表各序列，断言用量、待核为 0、工具数，以及重建后一致。

### 命令与结果

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `bash scripts/run-go-test.sh ./internal/usage -timeout 60m`（整包，拆成 3 个互斥分片） | 522 | 0 | 0 |
| `./cmd/agentdeck -run 'TestUsageDiagnoseEvidenceConflictAndStoredCoverage\|TestStoredOnlyCoverage'` | 3 | 0 | 0 |
| `./internal/store/... -run 'Telemetry\|Ownership'` | 10 | 0 | 1 |
| 评审者序列探针（32 个子用例） | 20 | 12 | 0 |

`git diff --check HEAD` 与 `scripts/check-whitespace.sh` 通过。探针的 12 个失败都属于 `VCA-T5-R2-F1`。另有 4 个 `TestPricingReconcile*` 需要 `agentdeck_acceptance` 构建标签，默认不编译。

### 变异

十项均可编译并观察到具体的 FAIL 行。

| 变异 | 观察到的 FAIL 行 |
| --- | --- |
| 不使用归约结果 | `--- FAIL: TestClaudeReplayReducesStreamedRevisionsBeforeComparison`；`--- FAIL: TestClaudeReplayReducesRevisionsBeforeFirstImportBlocks` |
| 归约保留首条 | `--- FAIL: TestClaudeReplayUsesFinalMessageRevision` |
| 冲突时允许覆盖 | `--- FAIL: TestClaudeNoWithdrawalReplayPreservesHistoryAndOriginalKey` |
| 冲突时不登记待核 | `--- FAIL: TestClaudeNoWithdrawalReplayPreservesHistoryAndOriginalKey` |
| 关闭流式完成证明 | `--- FAIL: TestClaudeRebuildResolvesPreviouslyMisclassifiedRevision/intermediate_previously_committed` |
| 流式完成证明恒成立 | `--- FAIL: TestClaudeNoWithdrawalReplayPreservesHistoryAndOriginalKey` |
| 从不清理待核 | `--- FAIL: TestClaudeRebuildResolvesPreviouslyMisclassifiedRevision` |
| 只清已解决项，不清已消失的候选 | `--- FAIL: TestClaudeRebuildResolvesPreviouslyMisclassifiedRevision/final_already_committed` |
| 整读时连真实待核一起清 | `--- FAIL: TestClaudeNoWithdrawalReplayPreservesHistoryAndOriginalKey`；`--- FAIL: TestLegacyNoWithdrawalReplayHoldsOnlyUnprovedUsage` |
| 摘要查询去掉脱离键 | `--- FAIL: TestCodexResponseNoWithdrawalAfterTruncateAndLateGuardian` |

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 3 — 2026-12-23

### 评审信息

- **结论：FAIL，综合评分 8.5/10。** `VCA-T5-R2-F1` 登记的序列全部关闭，用量和工具调用都正确。同一判据在相邻形态上仍会留下假待核，由 `VCA-T5-R3-F1`（P3）承接。
- **评审者：** 独立冷复评者，新会话；Claude `claude-opus-5-6`，派发档位 `high`。修复者为作者线程 Codex `gpt-6.2-sol`（high）。
- **候选：** `t3/versioned-client-adapters`，HEAD `b25d1e2091207f7e70ed2ff4d83214518288d3ae`，未提交。
- **开始指纹：** `7fda2744f9653401ad261ec4c9ffffd47a18b539`；**结束指纹：** 相同（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）。
- **方法：** 阅读规约、任务 5 相关章节、前两轮记录，以及 Claude 重放、待核和工具入账的代码与测试；198 格合成形态矩阵，在候选与 HEAD 副本上对照；用冻结语料的克隆回放真实会话并对照；10 项变异，另做一次判据原型验证。全部在临时副本与临时状态目录执行，仓库未修改。
- **未覆盖：** race、全仓测试、`make vet`、整份语料首导，以及 Codex 与 Antigravity 的真实语料回放。真实会话为重新抽取的 41 份，其中 1 份没有多行消息，有效 40 份。

### 此前发现的关闭情况

| 发现 | 判断 |
| --- | --- |
| `VCA-T5-R1-F1` 场景 a–d | 未退化，4 个回归子用例通过，矩阵中的对应形态也正确。 |
| `VCA-T5-R1-F2` | 未退化，6 个子用例通过。 |
| `VCA-T5-R2-F1` | 登记的序列已关闭：待核为 0、工具数为 2，重建后一致。剩余的相邻形态由 `VCA-T5-R3-F1` 承接。 |

真实会话回放（有效 40 份，切点在同一消息的两行之间，完整会话共 1,123 次工具调用）：

| 方式 | 候选待核 | HEAD 待核 | 用量与工具 |
| --- | ---: | ---: | --- |
| 切断后移动 | 0 | 0 | 两者都等于完整会话 |
| 切断后移动再重建 | 0 | 0 | 同上 |
| 切断后原地替换 | 0 | 0 | 同上 |
| 切断并移动，扫描后再追加 | 0 | 0 | 同上 |
| 截到首行后追加恢复 | 0 | 0 | 同上 |
| 完整计入后退回切断时的内容 | 40 | 0 | 候选保留原量；HEAD 有 28 份少计 |
| 旧文件与完整副本并存，再重建 | 40 | 0 | 两者都正确 |

### 形态枚举

每条消息三个修订，已计入首条、中间或末条；向量分为 output 递增与 output 相同只变时间，标「改值」的行 input 真正不同；每格依次检查增量扫描、重建与空库首导。数字为「扫描正确格数、重建正确格数 / 总格数」，按不撤回规则判定。

| 形态 | 候选 | HEAD | 说明 |
| --- | --- | --- | --- |
| 追加；逐行追加 | 13、13 / 13 | 13、13 / 13 | |
| 改写后完整；改写后再追加 | 13、13 / 13 | 13、13 / 13 | |
| 截掉末修订后追加 | 4、4 / 4 | 4、4 / 4 | |
| 脱离后一次恢复；逐行恢复 | 13、13 / 13 | 13、13 / 13 | |
| 移动（同次扫描、隔次扫描、移动后追加、逐行追加，两个路径顺序） | 54、54 / 54 | 54、54 / 54 | |
| 改值：改写、移动、并存 | 32、32 / 32 | 0、0 / 32 | 候选保留原量并记 1 条待核；HEAD 覆盖原量或不登记 |
| 较早行精确匹配，末行变小 | 6、6 / 6 | 0、0 / 6 | 候选判冲突，保留原量 |
| 较早行精确匹配，末行 output 更大 | 6、6 / 6 | 6、6 / 6 | 按流式修订接受 |
| 截到较早修订后停住 | 0、0 / 4 | 2、2 / 4 | `VCA-T5-R3-F1`；HEAD 错的 2 格是撤回用量 |
| 并存，副本停在较早修订 | 0、0 / 8 | 6、6 / 8 | `VCA-T5-R3-F1`；HEAD 错的 2 格是撤回用量 |
| 并存，路径靠后者更完整 | 19、6 / 19 | 19、19 / 19 | `VCA-T5-R3-F1`；重建先读完整者，再把旧者判为冲突 |
| 并存，路径靠前者更完整 | 8、12 / 20 | 12、12 / 20 | 候选多错的 4 格属 `VCA-T5-R3-F1`；其余 8 格是两边相同的既有行为，范围外 |
| 删去已计入的那一行，保留同消息其它行 | 0、0 / 6 | 5、5 / 6 | 没有找到真实依据，不计为发现 |

首导在改值类形态上看不到原值，与增量不同属预期；跨写入分块的结果与不跨块一致；198 格的候选工具数全部等于预期，移动、重建与并存都不重复计。

放宽没有过头：即使较早行精确匹配，末行时间倒退或任一主要分量变小时仍判冲突，不会减少已计用量。语料 38,959 条消息、42,348 次同键重复行中，向量变化 0 次，时间倒退 0 次，跨文件同键 0 次。

### 发现清单

#### VCA-T5-R3-F1 · P3 · 同一条 Claude 消息的较早修订被当成冲突，留下假待核

- 位置：`internal/usage/usage.go` 的 `upsertReplayEvent`，Claude 分支中 `older` 与 `provesClaudeStreamCompletion` 的组合判断；`internal/usage/source_replay.go` 的 `provesClaudeStreamCompletion`。
- 判据只能证明「已计入较早修订，现在读到更新的」。反过来「已计入更新的，现在读到较早的」一律判冲突，即使两行用量完全相同、只差时间；增量读取时后缀里没有较早快照，也无法证明。
- 复现（m1 两行，output 均为 5，只有时间不同）：

| 序列 | 候选 | HEAD |
| --- | --- | --- |
| A：扫描 `[m0, m1a, m1b]`，来源退回 `[m0, m1a]`，再扫描 | 用量正确，待核 1；继续追加新消息并重建后仍为 1 | 待核 0 |
| B：`a` 为 `[m0, m1a]` 且已扫描，新增完整副本 `z`，扫描后重建 | 扫描后待核 0，重建后待核 1 | 待核 0 |
| C：`k` 为 `[m0, m1a, m1b]` 且已扫描，新增停在 `[m0, m1a]` 的副本 | 用量正确，待核 1，重建不清 | 待核 0 |

- 触发依据与限度：可能的来源是把会话恢复到较早的备份，或在消息写到一半时复制了项目目录；语料中没有观察到这三种序列的实例。客户端逐行删除整条消息时，中间的待核会在该消息删完后自动清除。
- 影响：用量与工具都正确，但该来源的计量覆盖一直是 `failed`，报表带 `source_coverage_partial`，诊断报 `usage_evidence_conflict`。HEAD 没有这个待核，属于本任务引入的回归；不影响数字且触发罕见，定为 P3。
- 建议：调整判据，不再补分支。冲突由同一消息两次取值能否排序决定，而不是由本次读取里有没有旧快照决定。会话、消息 ID、模型相同，且 input 与各缓存分量相同时：时间更晚且 output 不减，接受为后续修订；时间更早且 output 不增，视为已被取代的较早修订，保留原量，不登记待核；其余组合走现有逻辑，快照证明保留为补充。评审者在临时副本里按此加了约 13 行做原型验证：三类合成格的待核全部归零，真实会话两种失败方式 40→0，改值类格仍保留原量并登记待核，相关选择器全部通过。补三个序列的回归测试，断言用量、待核、工具数和重建后一致。

### 观察

- `older` 判断没有测试保护：去掉它后现有测试全过，而「较早行精确匹配、末行变小」会把 output 从 6 撤回到 1。这种数据在语料中不存在，不列为发现；采纳上面的判据时应顺手加一条断言。
- 范围外：两文件并存、更完整的一份路径排序靠前且 output 逐行递增时，路径优先规则会停在较早的值。HEAD 相同，语料中没有这种数据。

### 命令与结果

均经 `bash scripts/run-go-test.sh` 执行。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/usage` 整包（`-timeout 60m`，4 个互斥分片） | 524 | 0 | 0 |
| `./cmd/agentdeck` 任务选择器 | 3 | 0 | 0 |
| `./internal/store/... -run 'Telemetry\|Ownership'` | 10 | 0 | 1 |

`git diff --check HEAD` 与 `scripts/check-whitespace.sh` 通过。Codex 与 Antigravity 未见波及。

### 变异

十项均可编译。七项击杀，三项存活。

| 变异 | 结果 |
| --- | --- |
| 不保留较早快照 | `--- FAIL: TestClaudeReplayCompletesPreviouslyBookedStream/move_partial_charge` |
| 任意快照都算匹配 | `--- FAIL: TestClaudeReplayConflictKeepsPublishedUsageAndCapturesTools` |
| 忽略快照时间 | 存活；语料中没有能区分它的数据 |
| 忽略快照模型 | 存活；语料中没有能区分它的数据 |
| 冲突时允许覆盖 | `--- FAIL: TestClaudeNoWithdrawalReplayPreservesHistoryAndOriginalKey` |
| 去掉 `older` 判断 | 存活，见观察 |
| 冲突行仍跳过工具 | `--- FAIL: TestClaudeReplayConflictKeepsPublishedUsageAndCapturesTools` |
| 从不清理待核 | `--- FAIL: TestClaudeRebuildResolvesPreviouslyMisclassifiedRevision/final_already_committed` |
| 追加时不回读较早待核 | `--- FAIL: TestClaudeReplayCompletesPreviouslyBookedStream/truncate_between_snapshots_then_restore_final` |
| 完成证明恒为否 | `--- FAIL: TestClaudeRebuildResolvesPreviouslyMisclassifiedRevision/intermediate_moved_by_rewrite` |

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 4 — 2026-12-23

### 评审信息

- 结论：PASS，综合评分 9.5/10。`VCA-T5-R3-F1` 及前三轮全部发现均已关闭且无退化；新排序判据没有放宽不撤回规则；无新发现。
- 评审者：独立冷复评者，第 4 轮，只读；Antigravity `gemini-4-neon`，high。修复者为 Codex `gpt-6.2-sol`，high；前三轮评审者为 Claude，本轮换了 harness。
- 候选：`t3/versioned-client-adapters`，HEAD `b25d1e2091207f7e70ed2ff4d83214518288d3ae`；候选指纹 `cb5965792312ca30a6a5b4f78b052210ff2686dc`，开始与结束一致。
- 方法：
  - 核读任务 5、需求的不撤回规则、架构的重放、去重边界、不撤回与脱离、持久化，以及本记录 Round 1–3。
  - 逐行审查 `internal/usage/usage.go` 的 `upsertReplayEvent`、`publishFacts`、`publishPrepared`、`prepareSourceWithReplay`，以及 `source_replay.go`、`ingestion_statements.go`、`no_withdrawal_test.go`、`internal/store/source_coverage.go`、`cmd/agentdeck/main.go`。
  - 在隔离临时副本与临时 HOME 中，对候选与 HEAD 各自执行独立探针：序列 A、B、C，567 格判据矩阵（扫描与重建双向），多步三修订形态回归，40 份冻结语料克隆中的真实 Claude 会话七种回放，12 项可编译变异。
- 未覆盖：`-race`、全仓测试、整份语料全量首导、Codex 与 Antigravity 的真实语料回放。

### 此前发现的关闭判断

| 发现 | 判断 | 依据 |
| --- | --- | --- |
| `VCA-T5-R1-F1` | 关闭，无退化 | `TestClaudeReplayReducesStreamedRevisionsBeforeComparison` 4 个子用例通过；独立多步形态探针在扫描与重建后用量、待核（0）与工具数均正确。 |
| `VCA-T5-R1-F2` | 关闭，无退化 | `TestCodexResponseNoWithdrawalAfterTruncateAndLateGuardian` 6 个子用例通过。 |
| `VCA-T5-R2-F1` | 关闭，无退化 | `TestClaudeReplayCompletesPreviouslyBookedStream` 6 个子用例与 `TestClaudeReplayConflictKeepsPublishedUsageAndCapturesTools` 通过；40 份真实会话的五种切断回放待核均为 0，用量与工具 40/40 等于完整首导。 |
| `VCA-T5-R3-F1` | 关闭 | `TestClaudeReplaySupersededStreamRevision`（A、B、C）与 `TestClaudeRebuildClearsSupersededRevisionEvidence` 通过。独立探针对同量与递增 output 两组共 6 格验证：扫描、重建、追加新消息及再重建后用量正确，待核与诊断冲突数均为 0。同探针在 HEAD 上，递增 output 的 A、C 把 output 从 6 撤回到 2。Round 3 留下 40 份假待核的两种形态在候选上待核均为 0。 |
| Round 3 观察：`older` 保护缺少断言 | 已补 | `TestClaudeReplayKeepsConflictingRevisionsPending/later_smaller_output` 与 `TestClaudeReplayExactSnapshotCannotWithdrawLargerOutput` 直接断言；对应变异被击杀。 |
| Round 3 观察：忽略快照时间或模型的变异存活 | 已补 | `TestClaudeReplayEqualTimeRequiresExactSnapshotEvidence` 三个子用例；对应变异被击杀。 |

`upsertReplayEvent` 的排序逻辑只作用于 Claude，Codex 与 Antigravity 路径未受影响。

### 判据核对

判据在 `upsertReplayEvent` 与 `source_replay.go` 的 `provesClaudeStreamCompletion`。567 格矩阵（3 种时间关系 × 3 种 output 关系 × 7 种向量与模型 × 9 种重放形态，扫描与重建各核一轮）中，没有任何组合出现已计入用量减少、被改写或漏记真实冲突。

| 时间 | output | input 与缓存分量 | 模型 | 处理 |
| --- | --- | --- | --- | --- |
| 任意 | 任意 | 任一不同 | 任意 | 冲突：保留原量，登记待核。该检查在排序分支之前执行。 |
| 任意 | 任意 | 相同 | 不同 | 冲突：保留原量与模型，登记待核。 |
| 相同 | 相等 | 相同 | 相同 | 等值复用，无待核。 |
| 较晚 | 不减 | 相同 | 相同 | 接受为后续修订，无待核。 |
| 较晚 | 减小 | 相同 | 相同 | 冲突，含带精确较早快照的情形。 |
| 较早 | 不增 | 相同 | 相同 | 跳过，保留较晚的已计量，不登记待核；重建时清除历史假待核。 |
| 较早 | 增大 | 相同 | 相同 | 冲突。 |
| 相同 | 减小 | 相同 | 相同 | 冲突，含验证追加或精确快照的情形。 |
| 相同 | 增大 | 相同 | 相同 | 验证追加直接接受；改写、移动或并存时须有时间、模型、向量都一致的精确较早快照，否则冲突。 |

已移除的 `older` 与 `reset` 特例原先保护的行为，现在由排序分支的严格单调条件与末尾的冲突兜底保护：output 变小只有在「较早且输入、缓存、模型一致」时才跳过，其余一律判冲突并保留原量；未改写重建时的同键更新由「较晚且不减」与「同时且增大」两条覆盖，未决待核的检查保留。

### 来源回退后工具调用数减少

裁定：合同明确规定的行为，不违反不撤回规则，不需要另作决定。

- 需求的不撤回规则写明客体是已计入的用量，并写明该规则只针对用量。
- 架构「不撤回与脱离」与任务 5 都写明工具和信号仍按来源重建。
- 候选与 HEAD 在 `publishPrepared` 的重建路径中对工具与信号的处理相同。
- 40 份真实会话「完整计入后回退到截断内容」回放中，候选与 HEAD 的工具调用总数都是 9（完整首导为 1,111），与可见前缀的独立首导一致。差别只在用量：候选 40/40 保留完整用量且待核为 0，HEAD 有 39/40 份撤回用量。

### 真实会话回放

冻结语料快照 `20261210T042849` 的克隆，40 份含多行流式助手消息与工具调用的 Claude 会话，切点在某条多行消息的首行与后续行之间。

| 回放方式 | 候选待核 | 候选用量等于完整首导 | HEAD 用量等于完整首导 | 候选工具总数 |
| --- | ---: | ---: | ---: | ---: |
| 切断后移动 | 0 | 40/40 | 40/40 | 1,111 |
| 切断后移动再重建 | 0 | 40/40 | 40/40 | 1,111 |
| 切断后原地替换 | 0 | 40/40 | 40/40 | 1,111 |
| 切断并移动，扫描后再追加 | 0 | 40/40 | 40/40 | 1,111 |
| 完整后截断再追加恢复 | 0 | 40/40 | 40/40 | 1,111 |
| 完整计入后回退到截断内容 | 0 | 40/40 | 1/40 | 9 |
| 旧文件与完整副本并存，再重建 | 0 | 40/40 | 40/40 | 1,111 |

### 新发现

无。

### 观察

- `upsertReplayEvent` 主判据的模型比较分支没有定向单测：去掉 `existingModel != e.Model` 后任务 5 选择器仍通过。实现正确，567 格探针已覆盖；真实 Claude 流式记录中同一消息 ID 不会变更模型，冻结语料 38,959 条消息中 0 例，所以不列为发现。
- 范围外，沿用 Round 3：两文件并存、路径排序靠前者更完整且 output 逐行递增时，路径优先规则保留较早值。与 HEAD 行为一致，语料中无此形态。

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh` 执行。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `-timeout 60m ./internal/usage` 整包 | 530 | 0 | 0 |
| `./cmd/agentdeck -run 'TestUsageDiagnoseEvidenceConflictAndStoredCoverage\|TestStoredOnlyCoverage'` | 3 | 0 | 0 |
| `./internal/store/... -run 'Telemetry\|Ownership'` | 10 | 0 | 1 |

- `./internal/usage` 整包包含任务 5 选择器命中的全部 68 项顶层用例。
- 包装器日志确认 `TestUsageDiagnoseEvidenceConflictAndStoredCoverage` 与两个 `TestStoredOnlyCoverage` 顶层用例实际执行。
- 跳过的一项是 `TestLockOwnershipRequiresTheCreatedNameToStillResolve`，为既有跳过。
- `make vet`、`git diff --check HEAD`、`bash scripts/check-whitespace.sh` 通过。
- 独立探针（序列 A、B、C，567 格矩阵，多步形态，40 份真实会话七种回放）全部通过。

### 变异

12 项均正常编译，击杀 11 项，存活 1 项（见观察）。

| 变异 | 结果 | FAIL 行（列一条） |
| --- | --- | --- |
| 较晚且不减的分支恒假 | 击杀 | `--- FAIL: TestClaudeReplayUsesFinalMessageRevision` |
| 较早且不增的分支恒假 | 击杀 | `--- FAIL: TestClaudeReplaySupersededStreamRevision/A_rollback_source` |
| 去掉较晚分支的 output 守卫 | 击杀 | `--- FAIL: TestClaudeReplayKeepsConflictingRevisionsPending/later_smaller_output/rewrite` |
| 去掉同时分支的 output 守卫 | 击杀 | `--- FAIL: TestClaudeReplayExactSnapshotCannotWithdrawLargerOutput/rewrite/same_time` |
| 去掉输入与缓存比较 | 击杀 | `--- FAIL: TestClaudeReplayConflictKeepsPublishedUsageAndCapturesTools` |
| 去掉模型比较 | 存活 | 无 |
| 完成证明忽略快照时间 | 击杀 | `--- FAIL: TestClaudeReplayEqualTimeRequiresExactSnapshotEvidence/different_snapshot_time` |
| 完成证明忽略快照模型 | 击杀 | `--- FAIL: TestClaudeReplayEqualTimeRequiresExactSnapshotEvidence/different_snapshot_model` |
| 假待核不清理 | 击杀 | `--- FAIL: TestClaudeRebuildClearsSupersededRevisionEvidence` |
| 冲突行跳过 Claude 工具 | 击杀 | `--- FAIL: TestClaudeReplayConflictKeepsPublishedUsageAndCapturesTools` |
| 较早但 output 更大被跳过 | 击杀 | `--- FAIL: TestClaudeReplayKeepsConflictingRevisionsPending/earlier_larger_output/rewrite` |
| 把较早跳过提到输入比较之前 | 击杀 | `--- FAIL: TestClaudeReplayKeepsConflictingRevisionsPending/earlier_changed_input/rewrite` |

Verdict: PASS
Completion gate: VERIFIED
