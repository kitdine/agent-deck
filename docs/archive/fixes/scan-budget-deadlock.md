---
status: historical
created: 2026-11-29
retired: 2026-11-30
---

# 缺陷：共享扫描在大的普通会话与压缩会话并存时卡死

Beads：`ad-bug-scan-budget-deadlock`。v0.8.0-rc.1 预检前的隔离真实状态复验发现。

## 现象

2026-11-29 用 `main` `8313192d7e6c8c8bc528fa31ee3077c920c9a056` 在真实状态的只读快照与会话文件的克隆上执行 `usage scan`（快照为核心 schema 36，5034 个来源，其中 1713 个 `.jsonl.zst`）。扫描停在 3167/5034，worker 不再占用 CPU，也不报错。重启后再次停在 170/5034。

停住时的 goroutine：共享读取器的调度在 `Coordinator.acquire` 等预算，12 个读取 goroutine 全部空闲，用量侧的归约在 `prepareSource` 等共享流。

## 根因

共享读取与归约结果共用一份 64 MiB 预算（`internal/ingest/ingest.go` 的 `Coordinator`）。普通来源的读取按解码权重计，超过约 1 MiB 的来源权重大于整份预算，只有预算完全空出来才放行。归约结果在写入前占着预算，写入按来源顺序进行。

压缩会话由用量与会话两侧自己读取，不经共享读取器，会先于排在它前面的普通来源完成并占住预算。写入在等前面的来源，前面的来源在等预算，互相等待。PR #93 引入压缩来源后才会出现；此前的来源都按共享读取器的放行顺序完成。

### 分类过慢

修复卡死后扫描能继续，但个别来源的分类要 6.7–20 秒。原因是这份真实数据库缺少版本 26 建的索引 `usage_tool_calls_turn`（schema 版本已到 36，与全新库相比只差这个索引和一处列顺序）。没有它时 `sourceTurnShapesSQL` 对每个轮次扫描全部工具调用；建上索引后同一会话 0.009 秒，结果相同。生产代码没有删除该索引的路径，推断由开发期构建的迁移造成，未能复现来源。

## 修复边界

1. 没有读取在进行时，下一个来源一定放行，不论归约结果占用多少预算；其余读取仍受预算约束。
2. 预算与读取计数在成功、失败与取消后都归零。
3. 不改变来源的读取顺序、写入顺序、事务边界与结果。
4. 升级到核心 schema 39（未发布，最近发布版为 36）时补建缺失的 `usage_tool_calls_turn`，定义与版本 26 相同。已到 39 的库只可能来自开发构建，不处理。

## 验证

- `TestOrderedReadsHeadSourceWhileLaterResultsHoldBudget` 复现等待环：后面的结果先占满预算，再开始前面来源的共享读取。旧实现超时失败，修复后通过；另一组预算下同样成立。
- `TestCoordinatorAdmitsOneReadBeyondTheBudget`：归约结果占满预算时放行一个读取，第二个仍等待，读取结束后继续，计数归零。
- 三项变异被击杀：恢复旧条件、取消预算约束、不减读取计数。
- `TestClaudeLocalQuotaMigrationRestoresToolCallTurnIndex`：schema 36 的库不论有没有该索引，升级后定义都一致。删除语句、交换前两列、改成部分索引三项变异被击杀。
- 全量 `go test -p 1 ./...` 与 `go vet ./...` 通过；`internal/ingest`、`internal/store` race 通过。
- 隔离真实状态复验（schema 36 的只读快照与会话文件克隆，5046 个来源，其中 1713 个 `.jsonl.zst`，路径改写到副本）：首次 `usage scan` 113 秒完成，第二、三次新增与更新均为 0；`session scan` 跳过全部来源；`quick_check` 为 `ok`，schema 39，Parser 9。Codex 事件 15764 → 128792（最早 2026-04-02），新增键 113515 个，留存的键数值变化 0。消失的 484 个键全部是 OTel 事件，所属 11 个会话改由恢复的 JSONL 计量：8 个子线程的事件数、输入与输出 token 与原值逐项相等并归入父会话，3 个会话的总量不低于原值。

## Review — Round 1 — 2026-11-29

### 📋 扫描预算修复评审

📊 总分 9.5/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`（`high`），冷上下文只读，请求 `v080-fix-scan-budget-review-e11-r1`。作者为 Claude Code 主控。
- **Reviewed state**：`8313192d7e6c8c8bc528fa31ee3077c920c9a056` 加未提交的 `internal/ingest` 改动，不含测试超时与迁移改动。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

完成门禁：NOT_VERIFIED

## Review — Round 2 — 2026-11-29

### 📋 迁移补索引与全部差异复评

📊 总分 9.4/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`（`medium`），冷上下文只读，请求 `v080-fix-scan-budget-review-r2`。
- **Reviewed state**：`8313192d7e6c8c8bc528fa31ee3077c920c9a056` 加全部未提交差异（迁移、迁移测试、扫描修复与测试超时）。
- **Method**：静态评审、定向 race 测试、Go overlay 变异、100 万行合成库建索引约 3.1 秒。未跑全量与真实状态。

#### 🔴 必须修复

无。

#### 🟡 建议改进

- SCAN-R2-F1（P3）：迁移测试只核对索引的前三列，会接受同名的部分索引。已改为比对完整定义，部分索引变异被击杀。由 PR 上的 GitHub Codex 评审确认。

完成门禁：NOT_VERIFIED

## Review — Round 3 — 2026-11-30

### 📋 PR #95 的终轮复评

📊 总分 9.5/10

✅ Verdict: PASS

- **Reviewer**：GitHub Codex（`chatgpt-codex-connector`），在 PR #95 上评审。
- **Reviewed state**：`f89bd7da6b9d7db2a65d30d88d6d5984478c3152`，没有发现主要问题。
- **Method**：对 PR 差异的静态评审，不执行测试。

#### 🔴 必须修复

无。SCAN-R2-F1 在该提交中关闭。

#### 🟡 建议改进

无。

#### 📝 总结

PR 的 9 项 CI 检查在该提交上全部通过。合并提交 `878a62b2c0a2755e4d1103d97afd38a5955c3997`，tree `3c23000f744ec9adff8ca0a2e2290e07667a6583`，等于 `f89bd7da` 的 tree。

完成门禁：VERIFIED（`fix:scan-budget-deadlock`，3/3）
