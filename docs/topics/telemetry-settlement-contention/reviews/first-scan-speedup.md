---
status: active
topic: telemetry-settlement-contention
subject: first-scan-speedup
---

# first-scan-speedup 补丁评审

首次扫描提速补丁不是 `tasks.md` 里的编号任务。它在本专题任务 4 的测量中被提出，目的是让升级后的首次扫描回到旧版同一量级，由版本契约的 RC 门槛承接。候选是六个文件的改动：`internal/usage` 下的 `codex_history.go`、`codex_response_ledger.go`、`cold_publish.go`（仅注释）、`request_pricing.go`、`source_pipeline.go`，以及新增的 `first_scan_test.go`。没有 schema 与文档改动。

作者为 Claude Opus 5.6（medium）。两轮评审者都是 Codex `gpt-6.2-sol`（high），与作者不同 harness；Round 1 为独立冷会话，Round 2 在同一评审线程复评。评审从 Git 对象导出干净基线，在私有副本上应用补丁，作者工作树里的其他未提交改动没有进入评审。

## Round 1 — 2026-12-25

### 📋 任务评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

候选为基线 `d885eb97313ce0d1bbf8b09cde4c5be3258fe58d` 加补丁，补丁 SHA-256 `819e642c7f17588cc679085250ffd1bbe8af362df7b983d7d98062bc6b1b718a`，代码指纹 `e36af6917c36bcfe38a53a1d94776dc3f6e7d1f4`。

#### 严重问题

无。

#### 建议改进

- **FSC-R1-F1（P3）运行区间检查逐源扫描整张区间索引。** 新增的预检按 `path` 查 `usage_run_sources`，该表唯一索引首列是 `run_id`，未命中时走整张覆盖索引并持有来源写事务。托管 `agentdeck run` 之后新增、归档或压缩改名的 Codex 文件会触发。按 24 次运行乘 1,200 个来源的形状构造，未命中一次执行 86,414 条 SQLite VM 指令，按 `(run_id,path)` 查只需 163 条。基线没有这个预检。处置：CLOSED，Round 2。

#### 已核对的边界

- 事务归属：估计写入量达到 512 的来源先提交前一批；事务里已有待提交来源时仍建来源 savepoint；Antigravity 涉及现行原生来源或旧原生 checkpoint 时仍建 savepoint。
- 已提交前缀：超过 512 条通用事件的首读仍按原合同分块提交，510 至 513 条四组在基线与补丁上行为相同，解除故障后都收敛到输入条数。
- 双写与待核：旧键在通用事件写完后才采样；批量别名只收集已入账的响应；带运行区间的双写仍逐条入账。
- 日分区：只改变 SQLite 对 client 谓词的取索引方式，上下界、排序与 Go 侧半开区间比较不变。

#### 独立逐表对账

从真实语料的私有克隆选 12 份 Codex、5 份 Claude 来源，基线与补丁用同一输入、同一时区，在禁外网的临时 HOME 与独立状态根运行。空库场景两侧 1,090 条用量事件、1,090 条请求事实，60 张表中 52 张全列一致；v0.9.0 跨级首轮与重扫两侧各 1,179 条，60 张表中 57 张全列一致。不一致的表只在时间戳与运行标识类字段上有差异。

#### A5 证据的限定

作者的两对交替计时支持提速方向：v0.9.0 跨级完成比 0.640、0.684，v0.10.0 直升 0.720、0.719。这些数字不是正式 A5 成绩。正式判定要用 `incremental-ingest` 任务 13 认可的最终组合候选，预热后至少五对交替测量，并从 `ForceLocal + AppOwned + ScopeBoth` 的请求与发布回调取数。

## Round 2 — 2026-12-25

### 📋 任务评审

📊 综合评分：9/10

Verdict: PASS

Completion gate: VERIFIED

候选为同一基线加替代补丁，补丁 SHA-256 `56ec56fe86b47f585c244e2b6c1cb2d1a6635df99ffea1b6d34d5c204344ea0c`，代码指纹 `77b60f9531beb14e44e297905245e07e4eeb4da5`。入库时在 HEAD `86aa4c9f0015310ac9b7599b216e5843c8a1ff32` 上对这六个文件重算指纹，结果相同；本专题任务 4 的独立评审也逐字节核对过工作树中的六个文件与补丁一致。

相对 Round 1 的差异只有两处：`codex_response_ledger.go` 增 24 行减 8 行，把运行区间预检延后、缓存并改走索引；`first_scan_test.go` 增 105 行减 1 行，补两个用例并强化双写既有用例。

#### 发现关闭

- **FSC-R1-F1 CLOSED。** 预检改为从 `usage_runs` 遍历 run，用 `run_id=? AND path=?` 查主键。定向用例在库内捕获实际 SQL 并检查查询计划为按复合键查找。纯旧式来源与无双写的首次来源零次预检，同一来源的两个合格双写分组只预检一次。同一探针下未命中从 86,414 条指令降到 163 条，命中从 3,615 条降到 21 条。

没有新增发现。

#### 已核对的边界

- 批写资格的判定在 Round 1 与 Round 2 之间按五个布尔量穷举 32 组全同，新增用例固定的是既有行为。
- 带双写的用例只把区间内两条响应绑定到对应 run；已登记来源在运行区间内追加无双写响应时，也只绑定新增的两条。
- 前缀提交、整事务回滚、Antigravity 保护、旧键采样、待核别名过滤与日分区筛选不受本轮差异影响，Round 1 的逐表对账可以复用。

#### 验证

| 证据 | 结果 |
| --- | --- |
| 评审独立 Go 定向 | 11 过 0 败 0 跳过，含子用例 13 项 |
| 作者同候选 `internal/usage` 整包 | 顶层 590 过，含子用例 1,664 过 14 跳过 0 败 |
| 评审独立 SQL 与分支变异探针 | 2 项全部检出 |
| 作者 Go 变异 | 10 项全部出现预期的 `--- FAIL`，无编译失败 |

14 个跳过都是 `TestUsageAdapterConformance` 的 DBSession 与 Sidecar 子用例，补丁没有改这个测试。

#### 遗留

- `serving=true` 的 race 子场景在干净基线上同样复现共用 15 秒总期限超时，没有证据归因于本补丁，该子场景仍缺通过记录。
- 正式 A5 验收待最终组合候选，由版本装配承接。
