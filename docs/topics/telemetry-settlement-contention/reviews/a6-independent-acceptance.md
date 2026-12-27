---
status: active
topic: telemetry-settlement-contention
subject: a6-independent-acceptance
---

# a6-independent-acceptance 任务评审

候选是分支 `t3/telemetry-settlement-contention` 上的未提交改动：四个测试文件（`internal/store/telemetry_settle_lock_test.go`、`internal/store/i3_measure_test.go`、`internal/usage/publication_lock_test.go`、`internal/usage/i3_measure_test.go`）与本专题 `architecture.md` 的验收摘要，没有生产代码。指纹按 `git diff HEAD -- . ':!docs'`（含未跟踪文件）计算。作者为 Claude Opus 5.6（high）。两轮评审者都是 Antigravity `gemini-4-neon`（high），与作者不同 harness；Round 1 为独立冷会话，Round 2 在同一评审线程复评。

测量在首次扫描提速补丁之上进行，该补丁另有评审记录 [first-scan-speedup](first-scan-speedup.md)。Round 1 时补丁的六个文件以未提交形式在工作树里，Round 2 之前已单独提交。

## Round 1 — 2026-12-25

### 📋 任务评审

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: NOT_VERIFIED

HEAD `86aa4c9f0015310ac9b7599b216e5843c8a1ff32`，代码指纹 `a5f93bbcc6415da93dced1602b19c32aa4f84e50`，文档指纹 `667f8def1ac56a0b8f17efea2007c23655537f3f`，开始与结束一致。结论为 PASS，两条 P3 按项目规则先修再关门禁。

#### 验收结果

A6 共 31 项逐项判定，25 项达标，6 项未达标。评审从原始数据独立重算，逐项与作者一致，没有粉饰或反转。

- 首次结算中位数大幅下降：四档分别由 145,354、5,592、294,518、84,446 毫秒降到 187、149、297、501 毫秒。
- 未达标的 6 项全部是重复结算：8656x124、12510x141 与 frozen 三档的重复结算和重复写者等待，中位数没有降低 20%，p90 都在限内。
- 入口在有未达标门槛时以非零退出，12510x141 与 frozen 两档的非零退出是预期行为。

用户已决定重复结算不再优化。这 6 项按契约门槛如实记为未达标，不调整口径，由版本契约处置。

#### 已核对

- 测量入口只在测试文件里，显式启用，不改变生产行为；常规测试不访问外部输入。
- 9 种坏输入全部被拒绝；3 份损坏样本都只给出无结论。
- A1/I3 对账独立抽查（v0.10.0 发布态升级与复扫）一致。
- `architecture.md` 验收摘要如实写出未达标结论。
- 作者同候选整包：`internal/store` 300 个用例通过、8 个跳过；`internal/usage` 592 个用例通过、2 个跳过。

#### 建议改进

- **TSC-T4-R1-01（P3）发布测量入口缺两项输入校验。** `internal/usage/i3_measure_test.go` 的入口没有校验清单里的 SQLite 版本字段，也没有拒绝负的 `I3_WARMUP`。处置：CLOSED，Round 2。
- **TSC-T4-R1-02（P3）验收摘要一处数字偏小。** 「最多多 0.3 ms」的未舍入差为 +0.3652 ms。处置：CLOSED，Round 2。

## Round 2 — 2026-12-26

### 📋 任务评审

📊 综合评分：10/10

Verdict: PASS

Completion gate: VERIFIED

HEAD `356ec57bda716af3ee32eab28474203e43a852a2`，代码指纹 `3306de543edf85c7f7c7e90fce0c40923954457f`，文档指纹 `64f7c9c607a5f508724a47d68b53c7488d633337`，开始与结束一致。

#### 发现关闭

- **TSC-T4-R1-01 CLOSED。** 入口在触碰输出目录之前校验清单 SQLite 版本，拒绝负的 `I3_WARMUP` 与负的 `I3_PAIRS`。新增 `TestI3MeasurePublicationInputs`（7 组）。评审在真实入口上用不符的版本、缺版本字段、`I3_WARMUP=-1`、负的 `I3_PAIRS` 各跑一次，全部被拒绝，输出目录没有留下文件；去掉任一校验，新增用例都出现 `--- FAIL`，无编译失败。
- **TSC-T4-R1-02 CLOSED。** 改为「最多比对照多约 0.4 ms（12,510 / 3 档改键，3.258 → 3.623 ms）」，与 Round 1 的复算一致，同段没有残留的旧数。

没有新增发现。

#### 改动边界

相对 Round 1，文档只改一行，回退该行后文档指纹精确还原为 Round 1 的值；代码只改 `internal/usage/i3_measure_test.go`，其余三个测试文件未动，没有生产代码改动。已提交的首扫补丁六个文件与补丁逐字节一致。

#### 验证范围

Round 2 只改了测量入口的输入校验与一行文档，正式计时没有重跑，31 项判定沿用 Round 1 核对过的数据。Round 2 候选上跑的是定向用例与文档检查；修后没有重跑两个整包，由合并前的 CI 承担。

#### 遗留

- 6 项重复结算未达标，交版本契约按用户决定记录。
- 没有验证 v0.9.0 直接升级，没有跑 race、全仓库套件与原生测试。
- 本任务结果不代表组合后的 A6 可以放行，组合头由 `incremental-ingest` 的 `settlement-integration` 核定。
