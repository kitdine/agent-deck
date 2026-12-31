---
status: active
topic: versioned-client-adapters
subject: otel-undercount-wiring
---

# Codex 遥测少计：第二段接线（任务 12）

本记录覆盖任务 12 `otel-undercount-wiring`：把第一段的补计规则接入接收、结算、迁移与调度，并记录性能验收条款。第一段的评审见 [otel-undercount-rules.md](otel-undercount-rules.md)。设计各轮评审在实现开始前完成，结论为通过，不在本记录逐轮展开。

实现分三部分评审：遥测接收端、I/O 故障取证补丁、补计调度。作者为 Codex（gpt-6.3-astra 与 gpt-6.2-sol），评审者为 Claude opus-5-6，冷会话，与作者不同 harness。各轮只跑定向用例与改到的整包；任务级 L3 的整包、`-race`、原生与 Linux 证据在并入 `main` 并重新登记核心 schema 版本号之后取得，因此本记录各轮的完成门禁均为 `NOT_VERIFIED`。

## Round 1 — 2026-12-29

### 📋 任务评审

范围：遥测接收端。发现 T1-OTEL-R7-F1 至 F4。

📊 综合评分 84/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-29

### 🔄 修复复评

T1-OTEL-R7-F1 至 F4 关闭。新增两项仅涉及测试的 P3：T1-OTEL-R8-F1、F2。

📊 综合评分 95/100

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 3 — 2026-12-29

### 📋 任务评审

范围：接收端增量与 I/O 故障取证补丁首评。接收端 96 分，T1-OTEL-R8-F1、F2 关闭。取证补丁 86 分：IO-F1（P2，取证用的故障 VFS 有 8 处指针转换使 `go vet` 失败），IO-F2 至 F4（P3）。

📊 综合评分 86/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 4 — 2026-12-29

### 🔄 修复复评

IO-F1 至 F4 关闭，无新增。接收端与取证补丁须一起交付。

📊 综合评分 97/100

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 5 — 2026-12-29

### 📋 任务评审

范围：补计调度。发现 SCHED-F1、SCHED-F2。

📊 综合评分 88/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 6 — 2026-12-29

### 🔄 修复复评

SCHED-F1、F2 关闭。修复期间 `internal/store` 整包暴露出一条来源索引结算计划测试失败：调度把聚合读与初始化写拆开后，测试的语句分类过时；核实三条聚合路径仍走索引后改准测试并加了禁用索引的变异。

新增 SCHED-R1（P2）：一批补计达到 6 条及以上时，持锁内的合并查询会遍历整个会话。新增 SCHED-R2（P3）：含放置时不提前聚合这一点没有测试约束。

📊 综合评分 90/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 7 — 2026-12-29

### 🔄 修复复评

SCHED-R1、R2 关闭：14 种批次大小的合并查询均按键查找，1 至 256 键新旧输入逐行相等。作者报告的基线风险（观测状态更新从 3 键起切换索引）不列为发现：它属于新旧调度共同的底座，代价随线程数而不随键数。

新增 SCHED-R3（P3）：测试缺少「锁内全量聚合 0 次」的断言。

📊 综合评分 97/100

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 8 — 2026-12-29

### 🔄 修复复评

SCHED-R3 关闭，本轮只改测试。SCHED-F1、F2、R1、R2、R3 全部关闭。评审未验证长读跨检查点与超长同到期队列两种情形。产品代码就此定稿。

📊 综合评分 99/100

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 9 — 2026-12-31

### 📋 文档评审

范围：任务 12 在 `requirements.md`、`architecture.md`、`tasks.md` 的条目与性能验收条款，作者 Codex gpt-6.3-astra。测量数字、三次用户裁定的原话、最终判据与五项已知代价核对无误。

发现 OTEL-DOC-R1-F1 至 F13（P2 七项、P3 六项），主要是：把由冻结快照升级而成的库写成合成负载；预热次数写错；500 ms 上限没有写成立条件；漏写设计要求的未决线程复查与退避；任务条目没有覆盖公共文档更新与两个起点的真实数据验收。

评审同时指出两点需用户裁定：空闲不足的样本里出现过超过 500 ms 的值；设计的三类负载中只有一类做了安静重测。用户于 2026-12-31 裁定「只在安静条件下成立」与「只要求绝对上限」，已写入需求。

📊 综合评分 82/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 10 — 2026-12-31

### 🔄 修复复评

OTEL-DOC-R1-F1 至 F13 全部关闭。评审用原始统计重算，确认另两类负载的工作样本都不超过 500 ms、并发窗无 BUSY 外泄。

新增 OTEL-DOC-R2-F1（P2，任务条目的 race 命令没有显式超时）与 R2-F2 至 F6（P3，用户裁定的含义被多加限定、超限样本的对象与主因没有分清、术语未解释）。

📊 综合评分 94/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 11 — 2026-12-31

### 🔄 修复复评

OTEL-DOC-R2-F1 至 F6 全部关闭，无新增，首轮各项无回退。评审重算确认：新调度在空闲率达标的样本中没有超过 500 ms。

本轮通过只针对三份文档。任务 12 尚缺：并入 `main` 并重新登记核心 schema 版本号后的 L3 整包与 `-race`、原生与 Linux 托管证据、两个起点的真实数据验收、稳定规格与发版说明的同步。

📊 综合评分 98/100

Verdict: PASS
Completion gate: NOT_VERIFIED
