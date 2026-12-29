---
status: active
topic: incremental-ingest
subject: change-set
---

# change-set 任务评审

候选始终是分支 `t3/incremental-ingest-design` 在 HEAD `d1880b0a3e207d570a4587cbf79123553aaebc1e` 上的未提交改动。指纹按 `git diff HEAD -- . ':!docs'`（含未跟踪文件）计算。

## Round 1 — 2026-12-24

### 📋 任务评审

📊 综合评分 6.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审方法：独立冷会话。作者为 Codex gpt-6.3-astra（medium），评审为 Codex gpt-6.2-sol（high）的新冷会话。同一 harness 的依据：当时 Claude 已有三条线在跑，Antigravity 的周额度只剩 11%；评审换了模型并且不带作者上下文。候选指纹 `da50f45cc4c1d361bb8575f3a7805d76b0bd6091`，5 个文件，+923。

#### 🔴 必须修复的问题

1. **II-T5-R1-F1（P2，CLOSED，Round 2）跨库重启后的重派给已完成的域升代。** 一个域已经消费完待办，另一个域在重启后重派同一请求时，已完成的域被重新登记并升了代。
2. **II-T5-R1-F2（P2，CLOSED，Round 4）多会话归档留下无法消费的会话待办。** 一份文件归属多个会话并被归档时，登记的会话待办没有任何写入方能完成它。Round 2 重开，Round 3 的修法又带出备份问题，到 Round 4 才关闭。
3. **II-T5-R1-F3（P2，CLOSED，Round 2）同一捕获代的伴随来源被重新登记待办。**
4. **II-T5-R1-F4（P2，CLOSED，Round 2）依赖成环时没有回退。**
5. **II-T5-R1-F5（P3，CLOSED，Round 2）两处测试缺对照组。**

另外要求 `internal/ingest/ingest.go` 新增的 `Source.Format`、`Serves`、`SourcesFor` 与 claude-compact-usage 分支提交 `ff299812` 的同名声明对齐，以后者为准。

## Round 2 — 2026-12-24

### 📋 任务复评

📊 综合评分 6.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审方法：同一评审者（Codex gpt-6.2-sol，high）在原评审线程里复评。修复由作者线程完成。候选指纹 `5d41825c8d8d5f994e05880440d48f8469f4b336`，5 个文件，+1430。修复新增交接结构 `ingest.UsageReplayGroup`，三个符号已与 `ff299812` 逐字一致。

#### 🔴 必须修复的问题

Round 1 的 F1、F3、F4、F5 关闭，F2 重开。新发现：

1. **II-T5-R2-F1（P1，CLOSED，Round 3）仅用量的多会话归档没有可完成的登记路径。** 修复在写入方入口到位前直接返回不支持，待办因此永远无法完成。
2. **II-T5-R2-F2（P2，CLOSED，Round 3）伴随项在同一捕获代取得普通侧的新证明后无法重判。**
3. **II-T5-R2-F3（P2，CLOSED，Round 3）登记凭据跳过了未完成的闭包。**
4. **II-T5-R2-F4（P3，CLOSED，Round 3）会话索引 epoch 缺候选断言。**

## Round 3 — 2026-12-24

### 📋 任务复评

📊 综合评分 6.8/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审方法：同一评审者（Codex gpt-6.2-sol，high）复评。作者线程的档位从 medium 升到 high。候选指纹 `ef27f223da667b4e1a0c8908727fcbb90f06a649`，7 个文件，+1926/−4；本轮起改动触及 versioned-client-adapters 留下的 `internal/ingest/replay_pending.go`。五个包顶层 1129 通过、0 失败、1 跳过。

#### 🔴 必须修复的问题

Round 2 的四项关闭。新发现：

1. **II-T5-R3-F1（P2，CLOSED，Round 4）成员清单对象使便携备份校验失败。** 上一轮把成员清单作为对象放进 `completed_sources` 的首项，备份校验只接受路径字符串。
2. **II-T5-R3-F2（P2，CLOSED，Round 4）伴随文件离盘后，旧历史遮盖了未决状态。**
3. **II-T5-R3-F3（P2，CLOSED，Round 4）首次出现的会话来源在重启后残留会话待办。**
4. **II-T5-R3-F4（P3，CLOSED，Round 4）归档组的测试漏核会话行删除。**

连续三轮分数没有上升，路由做了两处调整：作者线程换成 Codex gpt-6.2-sol（high），并要求先做一次持久状态自查再修；复评换成与作者不同 harness 的新冷会话。修复方向由主控给定：`completed_sources` 恢复为纯路径数组，成员清单另存。

## Round 4 — 2026-12-24

### 📋 任务复评

📊 综合评分 8.6/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审方法：新的独立冷会话，Claude Opus 5.6（high），与作者不同 harness。候选指纹 `e3226a78ed39e175ec6525cf904ad615dc053821`，8 个文件，+2317/−11，评审开始与结束时一致。修复后 `completed_sources` 是纯路径数组；用量成员清单存核心 `settings` 的 `scan.replay-members.*` 键，会话清单存待办行带版本前缀的 `evidence_digest`。作者的自查另外查出并修了两处状态缺口。

#### 🔴 必须修复的问题

Round 3 的四项与 Round 1 的 F2 全部关闭，生产代码不需要再改。唯一的新发现：

1. **II-T5-R4-F1（P3，CLOSED，Round 5）四处关键分支缺少能击杀的断言。** 分别去掉 `replay_pending.go` 换代时清旧清单、`replay_pending.go` 合并写入方成员、`ingest.go` 同代重绑保留旧成员、`change_set.go` 未读的新证明优先这四处后，候选的 `TestChangeSet` 用例仍全部通过，评审的独立探针都能抓到。

#### 🟢 验收核对

- 成员清单的新存放方式成立：半完成状态下的备份、恢复、续跑实测通过，备份校验没有放宽；`evidence_digest` 的读取方逐个核对，没有把它当作原摘要比较的；清单键有界，完成后归零。
- `replay_pending.go` 的改动没有让既有调用方退化，也没有引入重复计或漏清。
- 18 组状态探针没有发现正常使用能走到的行为缺陷。
- 三个 `ingest` 符号与 `ff299812` 逐字一致。

#### 实际运行的命令与结果

六个包顶层 1186 通过、0 失败、1 跳过（`TestCompressedRolloutScale`，需要显式提供合成语料），其中包含任务节点名的 `./internal/scanruntime` 与 `./internal/ingest`。`make vet` 与 `git diff --check` 通过。14 个变异中候选用例击杀 8 个，4 个只有独立探针能击杀（即 F1），另 2 个没有找到能区分的场景。

## Round 5 — 2026-12-24

### 📋 任务复评

📊 综合评分 9.4/10

Verdict: PASS
Completion gate: VERIFIED

评审方法：Round 4 的同一评审者（Claude Opus 5.6，high）在原评审线程里做窄复核。候选指纹 `8b0e3a487a30dc06261b9579a74f36651cb0daca`，9 个文件，+2504/−11，评审开始与结束时一致。相对上一候选只新增 `internal/scanruntime/change_set_state_test.go`（187 行）；排除该文件后复算的指纹等于 Round 4 评过的 `e3226a78ed39e175ec6525cf904ad615dc053821`，生产代码未变。

#### 🔴 必须修复的问题

无。II-T5-R4-F1 关闭，本轮没有新发现，五轮的发现全部关闭。

评审在纯拷贝里逐个施加四个变异，每次四条新用例一起跑：每个变异都只让对应的一条用例失败，另外三条通过，没有构建失败。

| 变异位置 | 击杀它的用例 |
| --- | --- |
| `replay_pending.go` 换代时清旧清单 | `TestChangeSetEvidenceReplacementRemovesSupersededManifests` |
| `replay_pending.go` 合并写入方成员 | `TestChangeSetWriterMembersCompleteUnboundRequest` |
| `ingest.go` 同代重绑保留旧成员 | `TestChangeSetReducedRedispatchPreservesUnreadMember` |
| `change_set.go` 未读的新证明优先 | `TestChangeSetOffDiskUnreadCompanionProofStaysPending` |

#### 🟡 观察

- Round 4 里没有找到区分场景的两个变异不是等价变异，评审用探针测到了差异，但在当前真实使用下走不到，不计入结论。变异前后的用量相同，差别只在会话待办何时结束。一处需要含多个会话且从未提交过检查点的文件，冻结样本的 4918 份 JSONL 里是 0 份；另一处需要同一会话有第二种登记原因，目前代码里只登记 `evidence` 一种。`serving-batches` 若接入第二种原因或给 Codex 派发多会话关系，要同时补这两条用例。
- `usage-coverage` 与本任务合并时，删除会话待办必须走 `CompleteUsageReplayWithMembers`，只替换占位函数会残留一个清单键。
- 会话在待办期间被归档移走时，旧路径的待办会长期保留。它不引起重读，也不影响计量，`session-coverage` 与 `serving-publication` 不能把它直接当成覆盖不完整。
- 待办文件中途追加另一会话的记录时，只靠持久状态不会收敛。冻结样本里没有多会话文件，`usage-coverage` 与 `serving-batches` 接线时加一条用例。

#### 实际运行的命令与结果

经 `scripts/run-go-test.sh -timeout 60m -p 1`，HOME 与状态目录为临时目录。`./internal/scanruntime` 整包顶层 165 通过、0 失败、1 跳过（`TestCompressedRolloutScale`）。`./internal/ingest` 在本轮没有重跑：它的内容与 Round 4 相同，沿用 Round 4 六个包的结果。按任务级别没有跑全量与 race。
