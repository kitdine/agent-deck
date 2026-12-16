---
status: historical
retired: 2026-12-16
topic: antigravity-torn-proof
subject: portable-proof-removal
---

# portable-proof-removal 评审记录

## Round 1 — 2026-12-11

### 📋 备份和恢复清除证明的独立评审

📊 综合评分 7/10

✅ 初评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须核实

**ATP-PORT-R1-F1 · P2 · open**。在合成库手工加入 `fixture_invalidate_checkpoint` 触发器，在 `usage_source_files.antigravity_proof` 更新后重置游标和前缀。`internal/backup/backup.go` 的 `clearSnapshotProofs` 清空证明后，备份和独立恢复的输出游标均从 91 变为 0，前缀变空，覆盖仍为 complete 且末端为 91，SQLite 完整性检查通过。原库未变。

💡 先核对受支持的建库、迁移和归档路径是否能产生该触发器或同等行为。若可达，须在清理事务中保护非证明字段及行集合，异常时拒绝输出。

### 🟡 建议改进

无。

### 🟢 已核实的行为

隔离执行 `scripts/run-go-test.sh ./internal/backup -run 'Test(AntigravityProofPortable|RestoreRejectsUnsupportedSessionSchema)'`，四组均通过。核对两库和仅核心、旧库缺列、WAL、闲置页、epoch、损坏和中断。另行注入上述触发器后出现反例，停止扩大验证。

### 📝 证据与边界

基线 `e385e96964fdd8e29bd551be4f8728a23fd70eeb`，候选树 `08e5cd3a9b64085fec06d8ced372b940fac1dce0`，二进制补丁 SHA-256 为 `ee6a16d2429fdbad94217afeca1c0c3ebae6038741a1d051d6430191ae3490c5`。Codex 6.3 Astra xhigh 独立冷评。反例依赖人工修改，未在真实库中验证。

### 后续安排

按项目的合成数据规则核实 ATP-PORT-R1-F1 的来源和契约边界。

## Round 2 — 2026-12-11

### 📋 触发器来源与可携带事实复核

📊 综合评分 10/10

✅ 评审通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**ATP-PORT-R1-F1 · closed · NOT_REPRODUCED**。复核现行建库、迁移及 Git 历史中的触发器定义。核心 41 增加可空列，已有触发器更新派生修订号或标记覆盖待更新。未发现受支持的库及其归档会生成该清空检查点的触发器。按[项目规则](../../../../../.agent-instructions/project-rules.md#L311-L315)保留人工注入的观察，不据此更改产品。归档认证与 SQLite 完整性校验不能保证任意外加触发器的业务语义。

### 🟡 建议改进

无。

### 🟢 已核实的行为

备份只修改隔离快照。恢复在目标可用前独立清空证明。两条路径均核对残留、截断 WAL、压实并检查完整性。覆盖恢复仅适用于原先完整且不变的覆盖头，保留 pending。隔离旧版 40 程序拒绝 41 归档，未创建目标。合成旧备份恢复 42 个 token，升级后归档恢复 53 个，演示退回旧备份的差额。

### 📝 证据与边界

本轮候选与第一轮完全相同。异端额度受限，使用新的 Codex 6.3 Astra high 独立冷会话静态审查来源并沿用前轮测试。非空哨兵只验证物理清除，实际扫描生成证明的端到端验收归任务 10。没有读取或恢复用户备份。

### 任务检查点

三项证据通过。建议独立签名提交两份 backup 文件、评审记录和任务 4 矩阵行，核实提交树后推送专题分支。
