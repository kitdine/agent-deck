---
status: active
topic: claude-compact-usage
subject: compact-acceptance
---

# 任务 6 compact-acceptance 的评审

本记录覆盖任务 6 `compact-acceptance`：合成夹具验收测试、从原始记录独立列出的预期、真实语料上的隔离核账与 A1 四路径对照。候选没有改动产品与计量代码，新增 `internal/usage/claude_compact_acceptance_test.go`，修改两个既有测试文件、`internal/ingest/format.go` 的一处注释，以及 `scripts/real-corpus.sh`。

评审方法：两轮都是 Claude Opus 5.6（high），与作者不同 harness；Round 1 为独立冷会话，Round 2 在同一评审会话复评。作者为 Antigravity gemini-4-neon（high）。评审全程只读。

## Round 1 — 2026-12-25

### 📋 任务评审

📊 综合评分 8/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审对象：HEAD `aa54ba61752d129fc581ae7bdd9c57164a2d8ae9` 加未提交改动，代码指纹 `8358b0133007c29bcaa5c7b1c4e197509d5e610e`。

产品与计量没有发现缺陷。问题在验收证据与测试本身。

#### 发现

- **CCU-T6-R1-F1（P2）真实语料的复现脚本没有跑完。** 脚本停在第 5 步，`state_busy` 被吞掉，报告却写通过；对照只做了 8 个会话的切片，`analyze` 没有被调用。处置：CLOSED，Round 2。
- **CCU-T6-R1-F2（P3）两处事实与实测不符。** 未完成回执写成 258 条，实为 2 条；升级首扫 `updated=999` 没有说明。处置：CLOSED，Round 2。
- **CCU-T6-R1-F3（P3）A1 用例依赖执行顺序。** 子用例共享状态，计价参照取自产品输出。处置：CLOSED，Round 2。
- **CCU-T6-R1-F4（P3）注释声称覆盖截短，断言没有。** 处置：CLOSED，Round 2。

#### 主控处置的观察

评审在克隆语料时发现，带状态克隆会带入一份瞬态的扫描回执文件，其中未终结的回执绑定着原状态目录，使克隆上的扫描报错。主控裁定只修 `scripts/real-corpus.sh clone`，让带状态克隆不带入这份文件。产品侧的对应情形（扫描途中拷贝状态目录并换路径后扫描不自愈）是主线既有的罕见情形，不处理。

## Round 2 — 2026-12-26

### 🔄 修复复评

📊 综合评分 9.5/10

Verdict: PASS
Completion gate: VERIFIED

评审对象：同一 HEAD 加未提交改动，代码指纹 `7cd0c6f6de5b54ef3c4ae271d7a230a6154b9ec2`。首尾指纹一致，工作树状态前后相同，文档未改。相对 Round 1 只变了验收测试与 `scripts/real-corpus.sh`，产品与计量代码没有变化。

#### 发现状态

- **CCU-T6-R1-F1 CLOSED。** 复现入口合并为一个脚本。评审从新的空目录完整跑通 8 步，退出码 0。用桩程序实测，重试只针对 `state_busy`，上限 60 次，其他错误立即报错退出。`state_busy` 的解释与代码相符：`usage scan` 在用量域完成后返回，后台扫描进程仍持锁做会话域，而重建最多等 5 秒；这是正常的可重试状态。
- **CCU-T6-R1-F2 CLOSED。** 回执计数已更正。升级首扫的 999 笔由脚本对全部 44,960 笔既有事件逐键算出：999 笔只改回合号，80 笔只改来源路径，计量与归属变化为 0。
- **CCU-T6-R1-F3 CLOSED。** 5 个子用例单独跑、倒序跑都通过。4 笔计价预期改为按价目表独立手算的常量，评审按价目表复算一致。
- **CCU-T6-R1-F4 CLOSED。** 两处截短断言到位，评审做的 4 项变异全部被击杀。

没有新增发现。

#### 真实语料结果

快照 `20261210T042849`。

- 全量（4,928 个文件）：来源移走、扫描、恢复、扫描、重建后，与首扫库逐项一致。
- 8 会话切片（47 个文件）：四类样本 17、6、3、3 共 29 次，单项基线 29 项全部吻合，总基线净增 29 笔。
- 带状态克隆的旧库升级：计量与归属变化为 0。
- `scripts/real-corpus.sh` 的改动最小，不影响其他子命令；不带状态的克隆只拷贝快照的 home，不需要同样处理。

#### 观察

- 复现脚本保存了再扫与重建的计数但没有断言为 0，评审已人工核对。
- 全量语料上第二次重建明显更慢，评审测得 355 秒对 85 秒。本任务没有性能要求，供 `incremental-ingest` 的性能验收参考。

#### 验证

评审者执行：任务点名的 `TestClaudeCompactAcceptance` 打乱顺序跑两次，24 条与 23 条全部通过，无跳过；真实语料复现脚本完整一次；4 项独立变异。

未执行：三个包的整包测试、race、全仓套件与 Swift。产品代码未变，沿用作者在 Round 1 候选上的整包结果，其余由 PR 的 CI 承担。
