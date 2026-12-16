---
status: historical
retired: 2026-12-16
topic: codex-session-tree-attribution
subject: rollout-attribution
---

# rollout-attribution 评审记录

## Round 1 — 2026-12-08

### 📋 独立代码评审

📊 综合评分 5.8/10（独立报告原始评分 58/100）

Verdict: FAIL

Completion gate: FAILED

Claude Code 的 Claude Opus 5.5 在冷上下文评审，派发 effort 为 xhigh。请求 `v0100-tree-rollout-review-01`。产品工作树 HEAD 为 `3f5530da178557eeaa29b5d0dc737b2efd21a294`。14 个文件按路径排序、每行以 TAB 分隔路径、Git blob 与 SHA-256，清单 SHA-256 为 `afb18cb66ddccbabceed873391b1c00ac62253aa719713f8f5564357dc6d8f42`。独立复核将任务差异应用到产品基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`，所得清单 `48dc8b8d208a090a8b87835405f0087f02fa44728bd309a04a83f13ced9b9944` 与作者报告一致。补丁文件字节摘要由作者报告，评审独立验证了应用结果。

### 🔴 必须修复

**RAT-R1-F1 · P1 · open**。同一 turn 正常追加一对新旧用量记录时，`internal/usage/codex_rollout.go` 中持久化的 TailTurn 使归约器要求重访，扫描入口随即重读文件并在事务中重建此来源全部行。5,711,634 字节的合成 rollout 已有 3,000 对记录，追加一对后，两个候选都读取 17,169,008 字节、替换一次，耗时 5.5–5.7 秒。旧基线读取 22,102 字节、替换零次，约 10 毫秒。两边最终均有 3,001 行。另一例先开启新 turn 时只读取 19,561 字节，在同一 turn 再追加则读取 8,554,400 字节。

关闭条件为按已批准架构持久化有界的待配对尾部证据，让正常追加的读取量取决于追加量和固定边界，`replaced` 不增长。需要修正已发布旧行时才走相应恢复路径。用至少 1 MB 的源及跨两次扫描的新旧配对验证字节量、替换次数、正确计量及重建等价。耗时仅作观察。

**RAT-R1-F2 · P2 · open**。普通 spawn 子会话缺乏复制证据时，开头待定段可能被后续 task_started 当作继承丢弃。`internal/usage/codex_rollout.go` 以 Unix 秒严格大于创建时间判断新启动，丢弃时还会增加 InheritedLegacy。合成子会话有 100、200 input 两个 turn。首个启动与创建同秒时只计 200，且报告一条继承和完整覆盖。缺失 started_at 时得到零行，后续追加仍可能重放。

关闭条件为区分已证继承、已证本地以及未解决的开头段。有限证据下保留可追溯的来源覆盖缺口及可恢复的记录数与 token。来源事务、增量和重建均保持这些事实，后续出现独立证明时只能结算一次。分别覆盖同秒启动及无 started_at 的旧格式 spawn。隔离对账入口要能列出此类段。

### 其他发现及核对

**RAT-R1-F3 · P3 · closed**。评审者指出任务矩阵的三包命令未覆盖 `./cmd/agentdeck`，自包含的 ReplayManifest 测试也未配置旧二进制。主控逐项核对 `v0100-tree-rollout-impl-01` 实际执行命令、具体测试阶段、候选断言后，补充该轮产品证据。设置 AGENTDECK_TREE_REPLAY_MANIFEST 为合成清单，运行下列命令，两个命名测试均执行，包退出 0：

```bash
scripts/run-go-test.sh ./cmd/agentdeck -run '^TestCodex(RolloutAttributionReplayManifest|SessionTreeIsolatedReplay)$'
```

输出有 baseline_initial、baseline_incremental、baseline_rebuilt、candidate_after_baseline_read 和随后一次 candidate_rebuilt。基线使用量为 110 input，候选保留该笔以及 220 input 的新格式请求。旧 CLI 读取候选状态后账本相同，旧 CLI 回写后新版重建仍有上述两笔。旧版首次与增量扫描因 Unix 套接字受限，由同基线的 Go 扫描服务执行。独立评审者该轮未运行 cmd 包。该对账入口已有合成执行依据，2,226 文件的真实隔离副本对账属于后续任务。

### 🟢 已核实的行为及验证边界

两个候选上均执行 `scripts/run-go-test.sh ./internal/ingest ./internal/usage ./internal/scanruntime -run '^TestCodexRolloutAttribution'`，12 项通过。19 对跨 turn 压缩响应只计一次，input 7,049,168、cached input 2,099,080、output 28,941。仅父侧可证的 Guardian 账项独立保存，匹配到执行证据时移归一次。100/120 冲突保留未计量事实，跨根归属、来源重写和检查点中断的定向断言通过。独立评审在 782fbcbd 合成候选上另通过 11 项 PR #122 用例。全量及 race 待相应后续阶段。树投影和 CLI/TUI 输出仍归各自任务。

### 完成证据

主控按 HEAD 与上述 14 文件清单确定候选内容摘要 `bdea0d9e20592fd0573e282e9c5c5023df4b3923bcd9cdc689ba6042575823be`。CEv1 的五项任务准则中，归属去重、来源发布、合成对账入口三项有当前通过证据，有界追加与旧格式开头覆盖两项存在直接失败证据。该候选门禁为 FAILED。

## Round 2 — 2026-12-08

### 📋 独立复评

📊 综合评分 7.2/10（72/100）

Verdict: FAIL

Completion gate: FAILED

冷上下文 Claude Code，实际模型 Claude Opus 5.5，派发 effort 为 xhigh。请求 `v0100-tree-rollout-rereview-02`。HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`。14 文件候选清单 `250383e421fe8a1d1ff4cbd947ca197ae3fbe897637f11158c12677465c2d818`，应用到产品基线 782fbcbd 的清单为 `2be9055c640c1f8362fd1a44d29f1c0890ad06d3ffce38ab2d253045ed5a7390`。两份清单均经独立核对，主控另核对净补丁摘要 `a2966890cceab3b695fa23ae00cf7f264337c34bdac904cb822461e08fb70962`。

### R1 发现处置

**RAT-R1-F1 closed**。两种文件大小的普通双写追加分别读取 19,402 与 19,423 字节，跨扫描到达的旧记录分别读取 17,662 与 17,671 字节，均为零次来源替换。独立评审在约 6.2 MB、900 对记录的源上检查六种追加，读取量为 16 KiB 加追加字节数的三倍。增量账本和重建的 904 行、私有 facts 与游标 JSON 逐字相同。跨扫描压缩锚和须修正旧行的迟到精确记录仍可触发一次重放，符合架构约定。

**RAT-R1-F2 closed**。旧格式 spawn 同秒启动样本计入 200 input，另存一条 100 input 的未证开头；两次启动均无时刻时，两个未证记录共 300 input。独立证据到达后只结算一次，v11 游标重开、追加与重建都可复核。同一来源另有 3,000 input 的未明前缀时，只证明一个本地 turn 不会把该前缀移入计量。

**RAT-R1-F3 closed**。本轮评审者在 782fbcbd 合成候选上独立执行自包含的 manifest 用例。作者另在本轮修复候选配置了带旧 CLI 的合成清单，同时执行了 TestCodexSessionTreeIsolatedReplay 与 TestCodexRolloutAttributionReplayManifest，包退出 0。基线首次与增量扫描由相同基线的 Go 服务执行；实际旧 CLI 读取、回写后新版重建，旧格式 310、新格式 220 和未证开头 400 input 的分类均一致。

### 🔴 待修复发现

**RAT-R2-F1 · P2 · open**。四项原有 internal/usage 回归在 3f5530da 和 782fbcbd 两份纯基线上全部通过，在 R1 候选和 R2 两份候选上全部失败。

| 原有用例 | 观测 |
| --- | --- |
| TestModelsDevCodexSettingsOnCompressedAndLazyBackfill | 稳定 v9 来源进入重放，断言预期延迟回填。 |
| TestUpgradeBackfillKeepsUnprovenRequests | 得到三条 facts，原断言预期一条。 |
| TestUpgradeBackfillRejectsRewrittenPrefix/rewritten=true | 实际 replaced=1、source_resets=0，原断言要求一次 reset。 |
| TestModelsDevSharedPlanRequiresCoveredPrefix | 准备阶段重新打开了未变化的 v9 来源。 |

架构“游标、替换与历史兼容”允许旧 Codex 来源按新归属规则从头重判一次。需逐项说明旧断言的适用版本、是否仍应兼容，并通过入口验证一次升级及之后的稳定重扫。对确由其他现存副本拥有的调用、未证 facts、改写前缀、现用版本或适用客户端的懒回填保留明确断言。运行上述四项于两份修复候选，通过后再经项目包装器完整运行 internal/ingest、internal/usage、internal/scanruntime，核对其他原有行为。不得以整体删除测试或只放宽期望数量代替修复。

### 验证与门禁

R2 独立评审在 782fbcbd 合成候选上确认 14 项归属测试、2 项 PR #122 用例和 17 项解析版本相关回归通过。补证与发布仍在同一事务。当前 CEv1 状态摘要 `5ae23b36ee9b830429b7b2a9db1b261d36f567b0b96b202738ea658628ed1c07`，五项有通过证据，历史解析器升级兼容项有直接失败证据，门禁为 FAILED。真实 2,226 文件的分类对账、用户可见的树投影、全量与 race 留在各自验收边界。

## Round 3 — 2026-12-08

### 📋 独立复评

📊 综合评分 9/10（90/100）

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-tree-rollout-rereview-03`。Claude Code 使用独立冷上下文，模型为 Claude Opus 5.5，派发 effort 为 xhigh。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`。18 文件清单 SHA-256 为 `20a41725b039ce15f12d54e1c52e6c1f9415e6276809df9e616d295de181f0a6`。独立评审在产品基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a` 的导出上应用净补丁 `e16248bbf2c0f4257d41fd64c04dc93aa5388a911305d9cc218b0063a8206266`。18 个文件均无偏移、无模糊匹配，合成清单为 `4c70e648ae70f21c614b764e50ab3679db29d7c788a2c6426b4c991680e2fcfa`。

### 发现处置

**RAT-R2-F1 closed**。R2 到 R3 有九个文件变化。四项原有回归在两个基线上通过、旧候选上失败、两份修复候选上重新通过。独立变异验证逐项确认：

- v8/v9 Codex 来源首次按新规则重判，稳定的第二次扫描无文件读取。恢复原回填分支会破坏一次重判断言；同时撤去 Inventory 与 prepareSource 的稳定守卫会使四项用例失败。
- 另一份已登记来源拥有的行和 facts 保持一致，累计用量中不可证的 facts 仍为空。忽略所有权或放宽证据匹配都会触发失败。Claude v7/v8 继续只补可证 facts，v9–v11 的稳定来源不会重读。
- 已提交前缀被同长改写时撤销旧代 run 绑定。单纯追加保留绑定。忽略完整前缀摘要或保留过期绑定的变异均被检出。
- 会话计价状态可正确重置。旧的不透明记账标识与 OTel 线程证据分别处理。把账本 owner 当成遥测 ID、丢掉可打印旧标识或将 session_id 当作遥测证据的变异均被检出。

RAT-R1-F1、F2 保持关闭。准确候选通过有界追加和未证开头回归，完整前缀校验仅作用于需要恢复的路径。RAT-R1-F3 保持关闭。独立复评用当前 782 合成候选重跑两个合成回放测试，旧 CLI 读取和回写后新版重建均收敛。旧版首次、增量扫描由同基线 Go 服务驱动；源读取、旧 CLI 读写与新版恢复各自的证据范围可区分。没有新的产品发现。

### 验证与门禁

在普通权限、临时 HOME 运行 `scripts/run-go-test.sh ./internal/ingest ./internal/usage ./internal/scanruntime`，未指定测试名过滤或排除项，退出 0。ingest 67 项、usage 350 项、scanruntime 89 项通过。基线已有的 TestCompressedRolloutScale 因未提供可选合成规模夹具而跳过。作者环境受限的 TestWorkerAdmissionOwnershipRefusal 与 TestWorkerAdmissionOwnershipControls 都经真实本地 Unix 套接字通过，分别耗时 0.92 秒和 0.16 秒。三个包中 PR #122 涉及的 15 项测试全部通过。

CEv1 对本次内容状态 `8a453870728fd5fca6c74b6aeec514005414d65b808c631d49208783fe5ca019` 返回 VERIFIED 6/6。两次评审留下的四个发现均已处置。真实历史隔离对账、全量、race 和对外输出隐私检查按专题矩阵在后续 isolated-acceptance 执行。该验收分工同时保留旧检查点没有完整前缀摘要时的识别边界。
