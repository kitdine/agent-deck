---
status: active
topic: opencode-support
subject: combined-usage
---

# 任务 5 combined-usage 评审

## Round 1 — 2026-12-29

### 📋 任务评审

📊 综合评分 74/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 评审元数据与范围

- **被评审状态**：分支 `t3/opencode-usage-design`，基线 `HEAD` 为 `aa5a9cb9475442d1e7f1ca34c2520d678b75b757`（短哈希 `aa5a9cb9`），含 8 个已跟踪修改文件（`internal/usage/{catalog_pricing,presentation,presentation_pricing,pricing_report,projected_events,request_pricing,session_usage,usage}.go`）与 2 个未跟踪新文件（`internal/usage/opencode_report.go`、`internal/usage/opencode_report_test.go`）。已跟踪 diff 指纹（`git diff HEAD | git hash-object --stdin`）为 `06524a5910f30fc5be8a022d82988af4a3c262a7`；新文件 blob hash 分别为 `internal/usage/opencode_report.go` `eec0bc33ac5a6a7d457932e1fe24ab319d5b8e11`、`internal/usage/opencode_report_test.go` `1c6aa05801f06adf405a190c420965ec243aa382`。评审前后工作树与指纹一致，`git diff --check HEAD` 与 `gofmt -l` 均无输出。
- **作者与评审者**：实现作者为 Codex Plus 账号（`gpt-6.2-sol`，`high`）；评审者为 Antigravity（`gemini-4-neon`，`high`），独立只读冷上下文会话。
- **方法与范围**：逐条对照任务 5 验收条款、专题架构与稳定规格，结合源码走读、`./internal/usage` 整包测试、6 项 `-overlay` 变异测试与定向 `-overlay` 复现。不修改工作树源码，所有测试均在隔离临时目录与合成夹具上运行。

#### 核查与验证摘要

- 核心计量与计价逻辑扎实：归一化五列且推理随归一化 `output_tokens` 计一次、OpenCode 缓存写走 `cache_write_tokens`、OpenCode 实付抑制（`Legacy.ProviderCost == nil` 且 `KnownProviderCost == "0.000000000"`）、三元模型键 `(client, model, provider)` 跨 Provider 隔离与缺价限定名转义去重、历史水位定序与当前 `session_view_limit` 正对照、无日期压缩不虚填且部分历史下已证实事实仍可见、项目数按 `(lineage, project_id)` 去重与标签过滤上限（128 UTF-8 字节、最多 32 条）、以及 `KnownUsageClient` 独立准入均通过核验。
- 现有三端（Codex、Claude、Antigravity）无回归；投影版本 10→11 重建经定向 `-overlay` 复现确认：旧版缓存自动进入重建并精确重建 1 个分区（`rebuildReads=1`），结果与全量 `Presentation` 一致，随后热读 `warmReads=0`。未登记 OpenCode 时查询次数预算保持常量（`PriceDiagnostics=9`、`Summary=8`、`Sessions=12`、`Stats=13`）。
- **测试命令与结果**：
  - `./scripts/run-go-test.sh -p 1 ./internal/usage`：退出 `0`，耗时 `359.502s`，722 个顶层用例通过，1537 个子用例通过，0 失败，2 跳过（`TestI3MeasurePublicationWorker`、`TestI3MeasurePublication`）。
  - 6 项 `-overlay` 变异（选择器 `^TestOpenCodeCombinedUsage`，无 `build failed`）：
    - M1（删除 `usage.go:5175` 全端 `--provider` 对 OpenCode 隔离）：退出 `0`，逃逸。
    - M2（删除 `presentation.go:527` 完整空范围准入条件）：退出 `0`，逃逸。
    - M3（删除 `presentation.go:408` OpenCode `providerKey` 原生分组）：退出 `0`，逃逸。
    - M4（`projected_events.go:257` 分区缓存置 `Project: nil`）：退出 `1`，被 3 个用例击杀。
    - M5（`catalog_pricing.go:324` OpenCode 缓存写置 `0`）：退出 `1`，被 4 组用例击杀。
    - M6（`catalog_pricing.go:859` 禁用 OpenCode 实付置空）：退出 `1`，被 `TestOpenCodeCombinedUsageInvocationIdentityAndQualification` 击杀（检测到 `KnownProviderCost: 0.030000000`）。

#### 🔴 必须修复的问题

- `T5-R1-F1`（P2，`internal/usage/opencode_report.go:53-96`）历史覆盖状态偏离 `complete|partial|unavailable` 契约：并发读取报错时未触发 `rereadTree` 重试而静默返回契约外的 `"unknown"`；`OpenCodeHistoryUnproven`（缺库、不可读、备份恢复后未确认）全部折叠为 `"partial"`，导致 `"unavailable"` 不可达。
  - **证据**：定向 `-overlay` 复现中，`InvalidateContainer(..., store.ContainerMissing)` 使 `store.ReadOpenCodeHistory` 返回 `State=ContainerUnavailable (3), History=OpenCodeHistoryUnproven (0)`，但 `Summary().OpenCodeHistory` 返回 `State:"partial"`；`ContainerUnconfirmed + OpenCodeHistoryUnproven` 及从未完整即缺失亦均返回 `State:"partial"`；并发报错分支经代码路径确认直接返回 `State:"unknown"`。
  - **处置**：需修复并关闭；改为按三态模型严格区分 `partial` 与 `unavailable`（保留最后完整 `AsOf`），并发冲突按 `errTreeMoved` 有界重试。
- `T5-R1-F2`（P2，`internal/usage/opencode_report_test.go:160-269`）3 项任务 5 契约断言存在测试覆盖缺口。
  - **证据**：`-overlay` 变异 M1（全端 `Stats(Client:"", Provider:...)` 隔离 OpenCode 原生 Provider）、M2（已确认空库的完整 OpenCode `Presentation` 范围返回零而非不可用）、M3（`PricingPresentation` 的 `Providers` 行保留 OpenCode 原生 Provider 身份与 `ProviderID`）均以退出 `0` 通过全部 `^TestOpenCodeCombinedUsage`。
  - **处置**：需补齐对应测试断言并在复评中验证三项变异均被击杀。

#### 🟡 建议改进

- `T5-R1-F3`（P3，`internal/usage/opencode_report.go:54-76`）`openCodeHistoryCoverage` 在持有 `r.tx` 期间再向 `r.db` 借第二条连接查代际，并逐槽调用 `store.ReadOpenCodeHistory` 造成单槽额外 10 条 SQL / 3 事务 / 4 次 stat 的放大与非原子窗口，在 `MaxOpenConns(1)` 连接池下会死锁（生产默认无上限，定为 P3）。
  - **证据**：源码路径确认每次已登记 OpenCode 的汇总/展示读取都会借用第二连接并跨事务读取覆盖。
  - **处置**：与 `T5-R1-F1` 一并收口，消除额外连接与跨事务窗口。
- `T5-R1-F4`（P3，`internal/usage/usage.go:5155`）`readStats` 在全端（`options.Client == ""`）显式传入 `options.Sessions` 时仍对 OpenCode 跳过会话筛选，使未选中的 OpenCode 事件混入结果（当前 CLI `usage stats` 未向该字段传值，定为 P3）。
  - **证据**：源码路径确认筛选豁免未限定于 `options.Client == openCodeUsageClient`。
  - **处置**：按专题架构将豁免收紧到显式 OpenCode 单端并补测。

#### 范围外既有代码发现

- `T5-R1-OOS1`（P3，范围外，`internal/usage/session_tree.go:608`）会话列表按 `a.FirstAt > b.FirstAt` 做 RFC3339Nano 字符串降序。由于 Go 的 `RFC3339Nano` 会在整秒省略小数点与尾零且 ASCII 中 `'Z' (0x5A) > '.' (0x2E)`，真实数据中两会话首事件落在同一秒且较早会话恰为整秒、较晚会话带小数秒时，排序会颠倒。
  - **证据**：四端入库均使用 `UTC().Format(time.RFC3339Nano)`，代码路径确认该问题在真实多会话并发场景下可发生，属任务 5 范围外既有代码。
  - **处置**：不阻塞任务 5，原建议由主控在 Beads 挂低优载体；主控决定在本任务修复轮内就地修复。

#### 未验证

仓库全量测试与 `-race` 竞态检查；`cmd/agentdeck`、`internal/desktop` 及 macOS App / Widget 原生测试（属任务 6–9）；真实 `~/.agentdeck` 与真实 OpenCode 数据库；`ReadOpenCodeHistory` 并发两视图不一致分支未单独注入并发钩子运行 race 复现（经源码路径确认）。

## Round 2 — 2026-12-30

### 🔄 第一轮修复独立复评

📊 综合评分 96/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

#### 评审元数据与范围

- **被评审状态**：分支 `t3/opencode-usage-design`，基线 `HEAD` 为 `aa5a9cb9475442d1e7f1ca34c2520d678b75b757`（短哈希 `aa5a9cb9`），含 10 个已跟踪修改文件（`internal/usage/{catalog_pricing,presentation,presentation_pricing,pricing_report,projected_events,request_pricing,session_tree,session_tree_test,session_usage,usage}.go`）与 2 个未跟踪新文件（`internal/usage/opencode_report.go`、`internal/usage/opencode_report_test.go`）。已跟踪 diff 指纹为 `b08696a62f0ab642a759fd45c9ef17c6cf36c786`；新文件 blob hash 分别为 `internal/usage/opencode_report.go` `69a4a97654e20186d22d1204bd1e929e51d7a28b`、`internal/usage/opencode_report_test.go` `d0cfbe1cce0542bf44181df2baf438db7c69624e`（含新文件的全量候选 SHA-256 为 `acf1405a48a5e505e11c6c140246019f7b0de349767fc64c1faa19d13ca38f75`）。评审前后工作树与指纹一致，`git diff --check HEAD` 与 `gofmt -l` 均无输出。该候选随后由主控原样提交为 `188b2de0f7955e6b72bb34fa3f25ba4dca7d3c99`，提交内容与本轮评审指纹一致。
- **作者与评审者**：第 1 轮修复由 Codex Plus 账号（`gpt-6.2-sol`，`high`）完成代码改动后因额度用尽中断，由 Codex 主账号（`gpt-6.2-sol`，`high`）接手核对后沿用该候选并补齐验证；评审者为 Antigravity（`gemini-4-neon`，`high`），同一评审线程的独立只读复评。
- **方法与范围**：逐行核对修复代码与专题架构、`internal/store/logical_source_registry.go` 对齐关系，运行 `./internal/usage` 整包测试与 7 项 `-overlay` 变异验证。

#### 首轮发现关闭判定

- T5-R1-F1 closed: `internal/usage/opencode_report.go:35-155` 现严格输出 `complete|partial|unavailable` 三态并移除 `"unknown"`。`openCodeHistoryEvidenceSQL` 与 `store.queryContainerCoverage`/`store.queryOpenCodeHistory` 逐条对齐（`logical_container_registrations.availability` 仅有四态约束且首次写入 `'unproven'`）；`foldOpenCodeHistoryCoverage` 默认 `"unavailable"`，仅全完整且水位可解析时为 `"complete"`，存在 `OpenCodeHistoryPartial` 或多槽含部分/完整时为 `"partial"`，`OpenCodeHistoryUnproven`（缺库、不可读、epoch 失效）归入 `"unavailable"` 并保留已证实的 `AsOf`；SQLite `SQLITE_BUSY`/`SQLITE_LOCKED` 映射为 `errTreeMoved` 走 `rereadTree` 有界重读，其他非取消错误失败关闭为 `"unavailable"`。`TestOpenCodeCombinedUsageEmptyCoverageInOneSnapshot` 逐项与 `store.ReadOpenCodeHistory` 对照，变异 M4 被击杀。
- T5-R1-F2 closed: `internal/usage/opencode_report_test.go` 补齐 `TestOpenCodeCombinedUsageProviderAndSessionFilters`、`TestOpenCodeCombinedUsageEmptyCoverageInOneSnapshot` 与 `presentation_full_cold_and_warm` 中 All/OpenCode 的 `PricingPeriod.Providers` 断言；首轮逃逸的 M1、M2、M3 在本轮全部被稳定击杀（均退出 `1` 且无 `build failed`）。
- T5-R1-F3 closed: `request_pricing.go` 移除 `pricingRead.db`，`openCodeHistoryCoverage` 直接在计价只读事务 `r.tx` 内执行单条 `openCodeHistoryEvidenceSQL`，消除逐槽双事务冷读及持有 `r.tx` 时借第二连接的隐患。单连接池（`SetMaxOpenConns(1)`）下 `Summary` 通过无死锁；事务开启后并发提交 `InvalidateContainer` 时同事务快照保持一致、不混用新旧证据；未登记 OpenCode 时查询次数仍为零增量，已登记时仅同事务多 1 条 SQL。
- T5-R1-F4 closed: `internal/usage/usage.go:5150-5156` 将工作信号会话筛选豁免收紧为 `filterSessions := options.Client != openCodeUsageClient`，与专题架构原文一致。全端 `Sessions == nil` 照常包含四端，显式传 `StatsOptions.Sessions` 时尊重其精确选择，变异 M6 被击杀。
- T5-R1-OOS1 closed: 主控决定在本任务内就地修复。`internal/usage/session_tree.go:535-615` 直接复用 `read.visit` 解析后的首事件 `firstAt time.Time` 并以 `aStart.Compare(bStart) > 0` 降序排序，空首事件零值行仍排在有事件时间的会话之后、同刻退回 `Client`/`SessionID` 字典序。`session_tree_test.go:70-86` 新增 `TestSessionRowsOrderFirstEventByAbsoluteTime` 通过并击杀变异 M7。

无新增发现（0 P1，0 P2，0 P3）。

#### 证据与验证结果

- **评审者执行**：
  - `./scripts/run-go-test.sh -p 1 ./internal/usage`：退出 `0`，耗时 `387.423s`，725 个顶层用例通过，1537 个子用例通过，0 失败，2 跳过（`TestI3MeasurePublicationWorker`、`TestI3MeasurePublication`）。`TestPriceReadPathsKeepQueryCountConstantForLargeFixture` 与 `TestStatsAggregatesOneIndexedRangeIntoBalancedReport` 均通过。
  - 7 项 `-overlay` 变异测试（均无 `build failed`）：
    - M1（`usage.go:5177` 移除全端 `--provider` 隔离）：退出 `1`，击杀（`TestOpenCodeCombinedUsageProviderAndSessionFilters` 第 313 行，`provider-b` 混入 15 Token）。
    - M2（`presentation.go:527` 移除完整空范围准入条件）：退出 `1`，击杀（`TestOpenCodeCombinedUsageEmptyCoverageInOneSnapshot` 第 371 行，`available=false`）。
    - M3（`presentation.go:408` 移除 OpenCode `providerKey` 分组）：退出 `1`，击杀（`presentation_full_cold_and_warm` 第 238 行，`Key:unknown ProviderID: Tokens:230`）。
    - M4（`opencode_report.go:129` 默认 `"unavailable"` 改回 `"partial"`）：退出 `1`，击杀（`TestOpenCodeCombinedUsageEmptyCoverageInOneSnapshot` 第 406 行）。
    - M5（`opencode_report.go:88` `r.epoch=d.epoch` 改为 `1=1`）：退出 `0`，核实为纵深防御等价（`complete` 分支同时由第 100 行 `r.coverage_epoch=r.serving_epoch` 守卫，`r.epoch=d.epoch` 另行保护 `partial` 分支并与 `store.queryOpenCodeHistory` 1:1 对齐，不构成缺陷）。
    - M6（`usage.go:5154` 恢复全端对 OpenCode 跳过 `options.Sessions`）：退出 `1`，击杀（`TestOpenCodeCombinedUsageProviderAndSessionFilters` 第 320 行，仅选 Claude 时 Tokens 变为 90）。
    - M7（`session_tree.go:609` 恢复 `a.FirstAt > b.FirstAt` 文本降序）：退出 `1`，击杀（`TestSessionRowsOrderFirstEventByAbsoluteTime` 第 84 行）。
- **修复接手作者核验**：定向 10 顶层 + 3 子用例通过（`2.838s`）、6 项 `-overlay` 变异全击杀、`./internal/usage` 整包 725 顶层 + 1537 子用例通过（`335.738s`）、`go vet ./internal/usage` 与 `gofmt -l`、`git diff --check HEAD` 均通过。

#### 未验证与完成门禁说明

- **Completion gate 维持 `NOT_VERIFIED`**：待评审后的本机任务级运行（含 `-race`）与 topic PR 上的托管 Linux `-race` 门禁通过后再行放行。
- 本轮未执行仓库全量测试、`-race`、`cmd/agentdeck`、`internal/desktop`、macOS App / Widget 原生测试及真实 OpenCode 数据库验收；`openCodeHistoryReadFailure` 中 `SQLITE_BUSY`/`SQLITE_LOCKED` → `errTreeMoved` 分支经静态核对确认，未单独构造 SQLite 锁冲突注入用例。
