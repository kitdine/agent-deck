---
status: active
topic: incremental-ingest
subject: scan-metrics
---

# scan-metrics 任务评审

## Round 1 — 2026-12-23

### 评审信息

- **对象**：专题 `incremental-ingest`，任务 1 `scan-metrics`（分支 `t3/incremental-ingest-design`，HEAD `3b15e5a2`）
- **评审者与运行环境**：独立冷评审者（Reviewer，第 1 轮，只读），Antigravity harness，Gemini Neon（`gemini-4-neon`），High 档位。作者为 Codex（`gpt-6.2-sol`，high）。
- **变更范围**：`internal/ingest/metrics.go`、`internal/ingest/metrics_test.go`（新增）、`internal/ingest/rollout.go`、`internal/ingest/rollout_test.go`、`internal/perftrace/perftrace.go`、`internal/perftrace/perftrace_test.go`（共 6 个文件，479 行新增、22 行删除，未越界修改接线点或文档）
- **开始指纹**：`4cb6a7f63be4784e93179623b7637d38e646d5cf`（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）
- **结束指纹**：`4cb6a7f63be4784e93179623b7637d38e646d5cf`（前后一致，工作树无改动，无未跟踪残留文件）

### 评审方法与执行验证

逐行对照 `docs/topics/incremental-ingest/tasks.md`（「执行约束」与「1. `scan-metrics`」）、`requirements.md`、`architecture.md`，以及仓库内 `internal/ingest/ingest.go`、`internal/ingest/antigravity.go`、`internal/store/perf_tx.go`、`internal/session/{rollout.go,reread_plan.go,session.go}`、`internal/usage/usage.go`、`internal/scanruntime/{scanruntime.go,profile_test.go}`、`cmd/agentdeck-perf/{stats.go,oracle.go,batch.go}` 与 `apps/macos/` 既有消费者，并执行以下只读与隔离副本验证：

1. **包级单元测试**：`scripts/run-go-test.sh ./internal/ingest ./internal/perftrace`
   - 结果：退出码 `0`
   - `internal/ingest`：顶层用例执行 `155`、通过 `155`（含子测试共 `402` 次 `=== RUN`，`0` 失败、`0` 跳过）
   - `internal/perftrace`：顶层用例执行 `8`、通过 `8`（`0` 失败、`0` 跳过）
   - 合计：顶层用例 `163/163` 通过；核对新增与修改用例均实际执行并通过：`TestScanMetricsClassifiesWork`、`TestScanMetricsNilsAndDuplicateWraps`、`TestRolloutMetricsCalibratesPlainAndCompressed`（`plain`、`compressed`）、`TestRolloutMetricsCountsSeparateVerificationReads`、`TestRolloutMetricsCountsBytesReturnedWithFailure`（`rollout.jsonl`、`rollout.jsonl.zst`）、`TestRolloutMetricsCancellation`（`rollout.jsonl`、`rollout.jsonl.zst`、`after_first_read`）、`TestRolloutLongRecordAndDecodedBudget`、`TestScanTransactionMeasurementAndPublicationMarkers`
2. **竞态检测测试**：`scripts/run-go-test.sh -race ./internal/ingest ./internal/perftrace`
   - 结果：退出码 `0`
   - `internal/ingest`：顶层用例执行 `155`、通过 `155`；`internal/perftrace`：顶层用例执行 `8`、通过 `8`
   - 合计：顶层用例 `163/163` 通过，未检出数据竞争
3. **差异格式检查**：`git diff --check HEAD -- . ':!docs'`，退出码 `0`
4. **独立变异测试**：在临时副本中对 `internal/ingest/metrics.go`、`internal/ingest/rollout.go`、`internal/perftrace/perftrace.go` 依次注入 8 项行为破坏（M1–M8），经 `scripts/run-go-test.sh` 运行定向测试；`8/8` 全部击杀且无 `build failed`，结束后已删除全部临时目录

### 逐项判断

1. **任务范围与边界**：**通过**。仅交付三个文件的可选计量接口、分类计数器及对应单测；未提前触碰归属任务 6、7、8、9 的调用点接线或任务 13 的正式回调校验。
2. **计量口径与去重**：**通过**。
   - 六类读取口径与 `requirements.md`、`architecture.md` 一致：`ReadPlain`（`plain_read_bytes`）、`ReadCompressed`（`compressed_read_bytes`）、`ReadDecompressed`（`decompressed_bytes`）、`ReadVerification`（`verification_read_bytes`）、`ReadSnapshot`（`snapshot_read_bytes`）、`ReadLog`（`log_read_bytes`）；五类批次计数（`body_batches` 含 `priority_body_batches`、`confirmation_batches`、`usage_coverage_batches`、`session_coverage_batches`）命名均符合 `perftrace` 标识符约束且与既有 `scan.end` 键无冲突。
   - 物理读取汇总正确排除解码输出：既有 `read_bytes`、`read_calls`、`read_ns` 仅覆盖 `readLegacy | ReadPlain | ReadLog`；`ClassifiedCounts()` 将解码输出单独记为 `decompressed_bytes`。
   - 读取出错时已交付字节正确计入：`measuredInput.Read`（`internal/ingest/metrics.go:118-134`）按实际返回的 `n` 累加，与 `err` 是否非 nil 无关。
   - 重复包裹保护有效：`MeasureRead`（`internal/ingest/metrics.go:38-46`）识别已包裹流并保持首个计量器所有权；压缩流将物理输入与解码输出分别包裹一次，独立复验读经 `ExtendPrefixWithMetrics` 记为 `ReadVerification`。
3. **可选性与空计量安全**：**通过**。既有 `Counts()` 输出的 10 个键与语义不变；新增接口均为显式取用。`nil` 计量器在全部入口安全；非法 `ReadKind` 与越界 `BatchKind` 被安全忽略；`perftrace` 关闭时 `MeasureTransactions()` 返回的闭包恒返回 `nil`。
4. **`rollout.go` 既有语义保持**：**通过**。`ReadRollout` 与 `ExtendPrefix` 以 `nil` 计量器委托给 `*WithMetrics` 入口；类型断言在包裹前对原始 `file` 完成；`measuredInput.Read` 原样透传 `(n, err)`；预取消与中途取消语义及零额外读取保持；错误判定路径未变。
5. **`perftrace` 兼容性**：**通过**。`PublicationAttempt`（`publication.attempt`）已注册到 `goStages`；`cmd/agentdeck-perf`、`internal/scanruntime/profile_test.go` 及 `apps/macos/` 的既有消费者按明确阶段名匹配，不受新标记影响。`recorder.write`（`internal/perftrace/perftrace.go:257-287`）统计 `tx.core.*` 以及排除 `tx.session.reread_*` 后的 `tx.session.*`，仍完整写出嵌套标记。
6. **并发安全**：**通过**。`Metrics` 全部字段均为 `atomic.Int64`；`perftrace.recorder` 的 `transactions` 与 `rollbacks` 受互斥锁保护；两包 `-race` 通过。
7. **测试质量**：**通过**。新增单测覆盖分类读取、批次归并、空计量与重复包裹、普通与压缩流精确字节校准、文件增长后的独立复验与篡改拒绝、带字节报错、预取消与首读后取消，以及 `perftrace` 事务与回滚差值、嵌套 `reread_*` 排除和 `publication.attempt`、`publication.commit` 顺序。

### 发现清单

无

### 变异验证清单

| 编号 | 文件 | 变异内容 | 击杀结果（`--- FAIL:` 行） |
| --- | --- | --- | --- |
| M1 | `internal/ingest/metrics.go` | 移除 `MeasureRead` 中的重复包裹检查 | `--- FAIL: TestScanMetricsNilsAndDuplicateWraps` |
| M2 | `internal/ingest/metrics.go` | 将 `ReadDecompressed` 误并入旧读取汇总 | `--- FAIL: TestScanMetricsClassifiesWork`；`--- FAIL: TestRolloutMetricsCalibratesPlainAndCompressed/compressed` |
| M3 | `internal/ingest/metrics.go` | 分类读取计数改为仅在 `err == nil` 时累加 | `--- FAIL: TestRolloutMetricsCountsBytesReturnedWithFailure`（`rollout.jsonl`、`rollout.jsonl.zst`） |
| M4 | `internal/ingest/metrics.go` | `body_batches` 漏计优先正文批 | `--- FAIL: TestScanMetricsClassifiesWork` |
| M5 | `internal/ingest/rollout.go` | 移除压缩分支的物理输入计量 | `--- FAIL: TestRolloutMetricsCalibratesPlainAndCompressed/compressed`；`--- FAIL: TestRolloutMetricsCountsBytesReturnedWithFailure/rollout.jsonl.zst` |
| M6 | `internal/ingest/rollout.go` | 独立复验改为不计量 | `--- FAIL: TestRolloutMetricsCountsSeparateVerificationReads` |
| M7 | `internal/perftrace/perftrace.go` | 移除对 `tx.session.reread_` 的排除 | `--- FAIL: TestScanTransactionMeasurementAndPublicationMarkers` |
| M8 | `internal/perftrace/perftrace.go` | 从阶段白名单移除 `PublicationAttempt` | `--- FAIL: TestScanTransactionMeasurementAndPublicationMarkers` |

### 结论与评分

- **结论**：`PASS`
- **评分**：`9.5/10`

Verdict: PASS
Completion gate: VERIFIED
