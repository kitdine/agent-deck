---
status: active
topic: versioned-client-adapters
subject: contract-reconciliation
---

# contract-reconciliation 任务评审

Beads `ad-versioned-client-adapters-contract-reconciliation`。任务 11 把专题已交付的规则写回 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md`。同一候选还带任务 8 留到 T5 装配后的整页脚复核，以及评审中确认的一处所有权清单缺口；任务 8 的复核结论另记在 [health-unrecognized-copy](health-unrecognized-copy.md)。

候选在分支 `t3/versioned-client-adapters` 上分两层：并入 `main`（`886d2d2e16f5998d8a69c36fe6eeb6baacb0e7d5`）的合并结果，树对象 `d0ab74f711833a66014c6fd0d66c6c7d1ed3dc4a`，四轮评审期间未变；其上的未提交改动按 `git diff | git hash-object --stdin` 计指纹。作者为 Claude Opus 5.5。四轮评审者都是 Codex `gpt-6.2-sol`（high），与作者不同 harness；Round 1 为独立冷会话，其后在同一评审线程复评。

## Round 1 — 2026-12-25

### 📋 任务评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

候选指纹 `7d42253534f3ab6023169ce40f5f5c859c09e759`，开始与结束一致。两处合并冲突的解法保留了双方行为，自动合并的文件没有语义冲突。

#### 严重问题

- **VCA-CLOSE-R1-F1（P2）所有权屏障清单缺三条命令。** `TestOwnershipLeafInventory` 在候选与 `main` 上同样失败：95 个可运行命令只登记了 92 个，缺 `quota.sample.start`、`finish`、`cancel`。这条用例只在 `agentdeck_acceptance` 标签下编译，常规 CI 不运行。处置：CLOSED，Round 2。
- **VCA-CLOSE-R1-F2（P2）迟到 JSONL 与线程标记的表述与实现不符。** 实现只在线程最后一份 OTel 贡献被替换时移除标记。处置：CLOSED，Round 2。
- **VCA-CLOSE-R1-F3（P2）手册漏写 `usage rebuild` 同时返回的格式原因警告。** 处置：CLOSED，Round 2。

#### 建议改进

- **VCA-CLOSE-R1-F4（P3）schema 42 回填的表述不准。** 处置：CLOSED，Round 2。
- **VCA-CLOSE-R1-F5（P3）备份恢复后候选证据的状态没有写明。** 处置：CLOSED，Round 2。
- **VCA-CLOSE-R1-F6（P3）专题架构的一句把 T2 的写入口写成 T1 的事实。** 处置：CLOSED，Round 2。

## Round 2 — 2026-12-25

### 📋 任务复评

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

候选指纹 `a3cff276a7e3049e85230970c028d84acc2b1eb7`，开始与结束一致。Round 1 的六项全部关闭，生产代码没有改动。三条采样命令补入屏障用例，九个分支通过；评审者的两项变异都被预期断言发现。三条命令在显式指向真实状态的分支都被拒绝，屏障本身没有缺口。`cli-design.md` 保留版本 55 并修订同一条变更记录，合规。

#### 严重问题

- **VCA-CLOSE-R2-F1（P2）修订引入两处偏差。** 规格把已证明独立的 JSONL 执行写成待核；手册把 OTel 等价判定写成比较金额，实现比较的是模型、UTC 记账日和完整 token 向量。处置：CLOSED，Round 3。

#### 建议改进

- **VCA-CLOSE-R2-F2（P3）专题架构把数据库来源集成的替身限制扩大到了 T1 已有直接测试的接口。** 处置：CLOSED，Round 3。

## Round 3 — 2026-12-25

### 📋 任务复评

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

候选指纹 `486f05b1075eababc69277915543848ce8d8f391`，开始与结束一致，本轮只有文档增量。Round 2 的两项关闭；作者扩查时另改的四处（JSONL 证据范围、JSONL 先计入的情形、旧式回退、两处用词）逐句核对通过。内部原因码 `no_jsonl_evidence` 不写入稳定规格，评审认为合适。任务 8 的装配后复核在本轮确认通过。

#### 严重问题

- **VCA-CLOSE-R3-F1（P2）时间证明漏了一种情形。** 没有响应 ID 的本机观测可以没有记录时间，只要本机接收时间早于已核实的执行开始；规格把记录时间写成了必要条件。手册也没有限定这条时间判定只适用于没有响应 ID 的观测。处置：CLOSED，Round 4。

#### 建议改进

- **VCA-CLOSE-R3-F2（P3）两句概括失真。** 变更记录把直接抑制写成等待；手册把旧式回退限定为旧版程序留下的用量，实现不判断程序版本。处置：CLOSED，Round 4。

## Round 4 — 2026-12-25

### 📋 任务复评

📊 综合评分：10/10

Verdict: PASS

Completion gate: VERIFIED

候选指纹 `6ec0a61b7852459ada9067e97466a545936ad6fa`，开始与结束一致。主控按 Round 3 给出的最小修法原文改入四句，评审逐句对照实现后确认两项关闭，没有新发现。

#### 结论与依据

- 稳定规格新增「Source Identity, Formats, and Retention」一节，并改正按会话或整线程撤出的旧说法：逐观测结算区分独立计入、等价替换、终态抑制和未决重叠；已计入的用量不撤回，改写后消失的记录转为脱离。
- 手册只写用户可见的行为，包括 `usage rebuild` 对无法识别来源同时返回的重建失败与来源警告。
- 所有权屏障清单补齐三条采样命令，只改测试。

#### 验证

- L0 点名命令 `python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh versioned-client-adapters`、`git diff --check` 退出 0；评审者另跑 `make check-whitespace` 与 `git diff --cached --check`，同样退出 0。
- Round 2：带 `agentdeck_acceptance` 标签的所有权定向用例 9 个顶层、15 个子用例通过。
- Round 1：`internal/desktop` 与 `internal/store` 定向 77 个顶层用例通过，原型检查 334 项通过。

#### 残余风险与限制

- `cmd/agentdeck` 整包与全量套件没有在本机运行，由 PR 的 CI 覆盖。
- 从 v0.9.0 状态直接升级到候选时 Codex 用量重复计入的问题，在本任务评审期间由另一条线发现，正在诊断。它不在本任务的范围内，但稳定规格描述的不撤回与脱离规则可能随修法调整，届时须同步。
