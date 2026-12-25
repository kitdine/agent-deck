---
status: active
topic: incremental-ingest
subject: usage-coverage
---

# usage-coverage 任务评审

候选始终是分支 `t3/incremental-ingest-usage-coverage` 在 HEAD `d1880b0a3e207d570a4587cbf79123553aaebc1e` 上的未提交改动。指纹按 `git diff HEAD -- . ':!docs'`（含未跟踪文件）计算。作者为 Claude Opus 5.6，四轮评审都由其他 harness 的独立会话完成。

## Round 1 — 2026-12-24

### 📋 任务评审

📊 综合评分 5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审方法：独立冷会话，Codex gpt-6.3-astra（high）。候选指纹 `b055817cbb33c4a68b1064080dea3c66399c8909`。

#### 🔴 必须修复的问题

1. **II-T6-R1-F1（P1，CLOSED，Round 2）已被替代的旧值重新成为当前值。**
2. **II-T6-R1-F2（P1，CLOSED，Round 2）没有原生 ID 的等价执行跨来源重计。**
3. **II-T6-R1-F3（P2，CLOSED，Round 2）暂缓的接管仍会提交回调里的写入。**
4. **II-T6-R1-F4（P2，CLOSED，Round 2）内容未变的来源绕过本轮暂缓决定。**
5. **II-T6-R1-F5（P2，CLOSED，Round 2）执行线程和位置重新确定后，旧待核仍在。**
6. **II-T6-R1-F6（P2，CLOSED，Round 2）单会话分派后归档追加了会话，中断恢复会一直重读。**

## Round 2 — 2026-12-24

### 📋 任务复评

📊 综合评分 6/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审方法：独立冷会话，OpenCode gpt-6.2-sol（high）。候选指纹 `df2b596667d4fa4297a35c5ac320bc896f7d8a99`，17 个文件，+4414/−44。Round 1 的六项全部关闭。

#### 🔴 必须修复的问题

1. **II-T6-R2-F1（P1，CLOSED，Round 3）同笔身份或未见过的修订被当作减量授权。** 换源或备份恢复会把已计 20 减为 10。
2. **II-T6-R2-F2（P1，CLOSED，Round 3）同一完整清单里有两种表示时，点名证明被丢弃。**
3. **II-T6-R2-F3（P1，CLOSED，Round 3）点名已登记的旧别名仍漏掉历史事实。**
4. **II-T6-R2-F4（P2，CLOSED，Round 3）按会话缩小查询，丢掉仍属于原来源的事实。**
5. **II-T6-R2-F5（P2，CLOSED，Round 3）重建把未完成的重放报告为无警告成功。**

## Round 3 — 2026-12-24

### 📋 任务复评

📊 综合评分 6/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审方法：Round 2 的同一评审者在原线程复评。候选指纹 `182bfe8fa624b87557af4a4c8335af80553cc1d8`，17 个文件，+5021/−45。Round 2 的五项全部关闭。

#### 🔴 必须修复的问题

1. **II-T6-R3-F1（P1，CLOSED，Round 4）枚举顺序决定首次金额和竞争更正的结果。**
2. **II-T6-R3-F2（P1，CLOSED，Round 4）一次确证的配对被当成另一候选独立的证明。**
3. **II-T6-R3-F3（P1，CLOSED，Round 4）迟到的同笔证明无法收敛已计的两份，也不报告欠证。**
4. **II-T6-R3-F4（P2，CLOSED，Round 4）原件只是追加了内容，副本先提交也能抢走归属。**
5. **II-T6-R3-F5（P2，CLOSED，Round 4）本来源的缺项没有按记录族隔离。**

三轮的 P1 都来自无原生 ID 记录的跨键比较。目前没有客户端向这个逐笔入口提交无主键记录，主控因此把任务范围收窄为只接受带原生稳定主键的记录，其余明确拒绝并回滚。文件来源原有的比较路径不变。

## Round 4 — 2026-12-24

### 📋 任务复评

📊 综合评分 8/10

Verdict: PASS
Completion gate: VERIFIED

评审方法：独立冷会话，Codex gpt-6.2-sol（high）。OpenCode 在本轮因额度中断，没有给出结论。候选指纹 `94b4d9338f50a3e3c240c0b235ec693efda5324e`，17 个文件，+4345/−45，评审开始与结束时一致。

评审者的原始结论是 FAIL，唯一依据是下面的 F1。主控核实后裁定 F1 不修并关闭，由此判 PASS。Round 3 的五项已由评审者关闭：F1、F4 有定向证据，F2、F3、F5 随范围收窄不再适用。

#### 🔴 必须修复的问题

无。

#### 🟡 不修并关闭

- **II-T6-R4-F1（P1，CLOSED，Round 4，不修）两份同会话的旧式 Codex 日志同时可见，且同一回合的数值不同，两个值各自计入。** 评审复现得到 23，按合同应为 17 加 1 项待核。基线 `d1880b0a` 有同样的结果，不是本候选引入的。
  - 不修的依据：冻结的真实语料有 2305 个会话，每个会话只有 1 份日志，文件名没有重复；候选重建出的库里没有跨来源的重复回合。Codex 归档时移动文件，不留原件。没有找到会同时留下两份异值日志的真实操作。
  - 处置：作为已知边界写进架构文档。用户手工复制并改动过日志时仍可能多计。

#### 清单外文件

任务清单没有列出下列文件，两位评审者都核对过，均属任务 6 的行为，没有无关的产品改动：

| 文件 | 理由 |
| --- | --- |
| `usage/logical_source.go` | 逻辑库来源的逐笔账本、游标、证据与覆盖 |
| `usage/replay_group.go` | 归档重放组的绑定与条件收尾，防止重读卡死 |
| `usage/request_facts.go` | 修订历史与执行线程的私有存储字段，不改报告结构，不加迁移 |
| `usage/source_plan.go` | 物理来源规划不把数据库会话当成丢失的文件 |
| `usage/source_replay.go` | 重读时继承仍应保留的待核项 |
| `ingest/adaptertest` 的 `fixtures.go`、`suite.go` | 让共享一致性用例走真实写入路径 |

#### 实际运行的命令与结果

经 `scripts/run-go-test.sh -timeout 60m -p 1`，HOME 与状态目录为临时目录，计数为顶层通过／失败／跳过。

| 对象 | 结果 |
| --- | --- |
| `./internal/usage` 整包 | 582/0/0 |
| `./internal/store` 整包 | 269/0/3 |
| `./internal/ingest` 整包 | 160/0/0 |
| `./internal/ingest/adaptertest` 整包 | 5/0/0 |
| `./internal/scanruntime`、`./internal/session` 定向 | 6/0/0、5/0/0 |
| 任务 5 与任务 6 装配探针 | 4/0/0 |
| 变异 | 16/16 击杀，都有 `--- FAIL`，无编译失败 |

L3 的竞态检查由另一个会话对同一指纹执行：六个包分 18 组，1415 通过、0 失败、3 跳过，没有 DATA RACE。

#### 没有覆盖的内容

- `TestCompressedRolloutScale` 没有参加竞态检查，它需要显式提供合成语料。
- 适配器一致性里 Sidecar 的 7 个子用例仍跳过，要等任务 5 合并后的实际发现接线。
- 逐笔入口只用替身验证，没有读取真实的 OpenCode 库。真实持久记账由 opencode-support 的任务 3a 验收，通过之前不能宣称 OpenCode 用量可用。
