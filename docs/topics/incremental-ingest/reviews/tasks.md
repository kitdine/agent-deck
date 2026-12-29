---
status: active
topic: incremental-ingest
subject: tasks.md
---

# tasks.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`II-R1-F4`** · **P1** · 核心 schema 版本升级遗漏 Swift 兼容、原生上限、金标与旧 schema 连带修改
  - **位置**：`docs/topics/incremental-ingest/tasks.md:40,50-54,104-108`（联动 `docs/topics/incremental-ingest/architecture.md:38-39`）
  - **风险**：`docs/topics/incremental-ingest/tasks.md:40` 规定“路径相对 `internal/`……未列文件均排除”，Task 2（`checkpoint-upgrade`）范围仅列 `store/store.go`、`store/migrations.go`、`desktop/serving_schema.go`。一旦核心 schema 从 41 推进到 42（或 I3 串行后再升 43），未同步 Swift 原生上限与兼容表、跨端契约测试、v1 夹具及旧 schema 测试将导致：1）macOS App 拒收所有真实 serving 快照；2）`cmd/agentdeck` 跨端契约测试与 `desktop/fixtures/v1/verify.swift` 及跨包迁移测试立即失败；3）独立派发的 Worker 因越界限制无法完成修复。
  - **依据**：
    - 仓库 schema 40->41 实绩：提交 `e385e969`（20 文件）与 `bff3569f`（18 文件）。
    - `cmd/agentdeck/serving_schema_contract_test.go:15-28`（硬编码 `wantSchema = 41` 强制校验 Go `CurrentSchemaVersion` 与 Swift `maximumSupportedCoreSchema` 一致）。
    - Swift 侧硬编码：`apps/macos/AgentDeckShared/DesktopWire.swift:1981-2004`、`apps/macos/AgentDeckVerification/main.swift:126-159`、`apps/macos/AgentDeckTests/DesktopWireTests.swift:10-25,420`、`apps/macos/AgentDeckTests/DesktopRefreshCoordinatorTests.swift:285,331-439`、`apps/macos/AgentDeckTests/EmbeddedHelperRunnerTests.swift:1239`。
    - 金标/夹具与旧 schema 测试：`desktop/fixtures/v1/verify.swift:430`、`desktop/fixtures/v1/snapshot-complete.json`、`desktop/fixtures/v1/snapshot-empty-client.json`、`desktop/fixtures/v1/snapshot-schema-ahead.json`、`cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`、`internal/store/serving_generation_test.go:37-49`，以及 `internal/store/*migration_test.go`、`internal/backup/backup_test.go`、`internal/doctor/doctor_test.go`、`cmd/agentdeck/*_test.go`。
  - **建议修复**：
    1. 在 `docs/topics/incremental-ingest/architecture.md:38-39` 明确 schema 版本推进必须同步 Go 兼容表、Swift `DesktopWire.swift` 上限与兼容表及金标夹具。
    2. 在 `docs/topics/incremental-ingest/tasks.md:50-54`（Task 2）显式列出发生 DDL 升级时需连带修改的仓库根相对路径（上述 Swift 文件、金标夹具、`cmd/agentdeck/serving_schema_contract_test.go` 及受影响旧 schema 测试），并在验证命令中补齐 `./cmd/agentdeck -run TestNativeServingReaderSupportsCurrentCoreSchema`、旧 schema 迁移测试及 Swift 夹具/兼容检查；在 Task 11（`docs/topics/incremental-ingest/tasks.md:104-108`）明确与 I3 串行整合后组合版本上限的同步归属。
  - 处置：OPEN

- **`II-R1-F1`** · **P1**（跨文档引用，全文见 [架构记录](architecture.md)）
  - **位置**：`docs/topics/incremental-ingest/tasks.md:112`
  - **说明**：Task 12（`upgrade-parity`）需明确覆盖 2026-12-19 全版本“来源删除/移走不撤回已计入用量、恢复后按原键不重计、接管中断不静默清零”的验证矩阵，详见 [架构记录](architecture.md) `II-R1-F1`。
  - 处置：OPEN

- **`II-R1-F2`** · **P1**（跨文档引用，全文见 [架构记录](architecture.md)）
  - **位置**：`docs/topics/incremental-ingest/tasks.md:98-102`
  - **说明**：Task 10（`round-recovery`）需在架构补齐 T4 所需的维护防饥饿、回执、取消检查点与释放上限、终态顺序及兼容矩阵后同步对齐实现与验证范围，详见 [架构记录](architecture.md) `II-R1-F2`。
  - 处置：OPEN

- **`II-R1-F5`** · **P2** · Task 1（`scan-metrics`）文件范围与交付目标自相矛盾且依赖未闭环
  - **位置**：`docs/topics/incremental-ingest/tasks.md:40,42-46`
  - **风险**：Task 1 要求“分列普通、压缩输入、验证和快照字节……记录正文批、覆盖批、尝试、成功、回滚和整轮终点”，但文件范围仅列 `ingest/metrics.go`、`ingest/rollout.go`、`scanruntime/profile_test.go`、`perftrace/perftrace.go`，且第 40 行明文“未列文件均排除”。独立派发时 Worker 既无权修改 `ReadRollout` 的真实调用方，也无权在 `serving.go`/`scanruntime.go`/`serving_cache.go` 增加批次与发布计数；若强行扩展文件范围，又会与未依赖 Task 1 的 Task 3/4/6/7 产生并发冲突。
  - **依据**：
    - `ingest.ReadRollout` 调用方在 `internal/usage/usage.go:1563` 与 `internal/session/rollout.go:38`。
    - `perftrace.PublicationCommit` 在 `internal/desktop/serving_cache.go:345`；`perftrace.ScanEnd` 在 `internal/scanruntime/scanruntime.go:1710`；分批与发布循环在 `internal/scanruntime/serving.go:308-425`。
    - `docs/topics/incremental-ingest/tasks.md:56-82` 中仅 Task 8 依赖 Task 1，Task 3/4/6/7 均不依赖 Task 1。
  - **建议修复**：二选一收口：要么明确 Task 1 仅完成 `Metrics`/`perftrace` 计数器与 `ReadRollout` 可选计量接口（单测校准），并将压缩流传入、验证/快照读量及正文批/覆盖批/发布尝试埋点明确归入对应文件所属任务（Task 6/7/8/9）；要么将必需的调用点文件列入 Task 1 并在共享文件下游任务补充对 Task 1 的依赖。
  - 处置：OPEN

- **`II-R1-F6`** · **P2**（跨文档引用，全文见 [需求记录](requirements.md)）
  - **位置**：`docs/topics/incremental-ingest/tasks.md:12,14,40,44`
  - **说明**：仍保留“性能目标待用户批准”前置条件，且 `tasks.md` 矩阵自身仍处于 `Draft: [ ]` 草案状态，未满足评审通过条件，详见 [需求记录](requirements.md) `II-R1-F6`。
  - 处置：OPEN

- **`II-R1-F8`** · **P2**（跨文档引用，全文见 [架构记录](architecture.md)）
  - **位置**：`docs/topics/incremental-ingest/tasks.md:104-108`
  - **说明**：Task 11（`settlement-integration`）需在架构澄清普通路径 `SettleTelemetry` 双重调用及 `ScopeUsage`/会话失败下的结算归属后同步核对集成测试与边界，详见 [架构记录](architecture.md) `II-R1-F8`。
  - 处置：OPEN

#### 🟡 建议改进

无

#### 🟢 优点

- **共享文件多数已串行排序**：`internal/usage/usage.go`（Task 3 -> 6）、`internal/session/session.go`（Task 4 -> 7）、`internal/scanruntime/serving.go`（Task 8 -> 9 -> 10）、`internal/scanruntime/profile_test.go`（Task 1 -> 13）均通过依赖链串行，单项粒度适中。
- **验证命令规范且定向**：全部 13 项任务的 Go 验证命令均经 `scripts/run-go-test.sh` 执行并使用定向 `-run` 过滤，符合“不无条件跑全量测试套件”的约束；原扫描单验收明确联动 Task 8、9、13 并交主控在交付后更新处置。

#### 📝 总结

- **评审者与方法**：独立冷上下文评审 Worker（只读），Antigravity `gemini-4-neon` high，请求 `v0110-t2-design-review-01`；文档作者为 Codex `gpt-6.3-astra`。对照版本契约、2026-12-19 真实用户两项决定、现行源码、基线脚本与原始输出及文档规范逐项核实。
- **Reviewed state**：
  - 分支：`t3/incremental-ingest-design`
  - 基线 HEAD：`24b081e1ee789595abe661b077a5c3151a28bf27`
  - `docs/topics/incremental-ingest/requirements.md`：`0e7460bb17df6134190481a3fecd2c33692143b6`
  - `docs/topics/incremental-ingest/architecture.md`：`3b3413280c0d5b21cc49ee3affca8676be3a3713`
  - `docs/topics/incremental-ingest/tasks.md`：`8cb5add398efad84e516683583c62b0e183d838e`
- **证据命令与退出码**（全部只读）：
  1. `git rev-parse`/`status`/`hash-object` 三文档核对 + `python3 scripts/check-docs.py`（输出 `Document structural checks passed; no semantic PASS or CE gate is certified.`）+ 只读 `agentdeck-bd show`（`ad-ingest-redesign`、`ad-bug-scan-round-full-batches-on-any-change`、`ad-v0-11-0-contract-assemble`）+ 基线目录列出 — 退出码 `0`。
  2. 基线 `sizes.txt`/`*.txt`/`*.load` 读取、`git diff --stat v0.10.0..HEAD -- internal cmd go.mod vendor`、`fd` 文件清单与 `rg` schema 41 引用检索 — 退出码 `0`。
  3. 跨仓 `compatibleCoreSchema`/`maximumSupportedCoreSchema`/`CurrentSchemaVersion` 检索 — 退出码 `0`。
  4. `internal/{usage,session,store,ingest,scanruntime,telemetry}` 关键符号与 `tasks.md` 既有测试名检索 — 退出码 `0`。
  5. `git show --stat e385e969 bff3569f` 与 `AcquireMaintenance`/`retainMissing`/`migrateSessionSchema` 检索 — 退出码 `0`。
  6. `source_domain_checkpoints` DDL 定位（首次查 `migrations.go`/`store.go` 无匹配退出码 `1`，随后在 `internal/store/` 命中 `internal/store/serving_generation.go:75` 退出码 `0`）。
  7. `ReadRollout` 调用点、`perftrace.PublicationCommit`/`ScanEnd` 埋点与 `tasks.md` 测试正则核验 — 退出码 `0`。
- **未覆盖范围**：按验证预算未运行任何 Go/Swift 测试套件，未重做性能基线测量，未直接读取并行起草中的 T1/I3/T4 专题草稿文档，未访问真实 `~/.agentdeck`。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`II-R2-F1`** · **P1**（跨文档引用，全文见 [架构记录](architecture.md)）
  - **位置**：`docs/topics/incremental-ingest/tasks.md:48-68,118`
  - **说明**：任务 2（`checkpoint-upgrade`）按架构升级两库 `ServingStorageVersion`（`session_schema` 从 `1` 升至 `2`），但联动文件清单仅对照未改 `ServingStorageVersion` 的 `e385e969`/`bff3569f`，遗漏硬编码 `"session_schema": 1` 的 `apps/macos/AgentDeckAppTests/MenuBarViewModelTests.swift`（且第 38 行明文排除未列文件），亦未要求同步 `DesktopWire.swift:2066` 的 `sessionSchema` 校验、`cmd/agentdeck/serving_schema_contract_test.go` 的 `session_schema` 契约守卫及原生 `AgentDeckAppTests` 覆盖；任务 11 组合头复核同受影响。详见 [架构记录](architecture.md) `II-R2-F1`。
  - 处置：OPEN

- **`II-R2-F2`** · **P1**（跨文档引用，全文见 [架构记录](architecture.md)）
  - **位置**：`docs/topics/incremental-ingest/tasks.md:82,124`
  - **说明**：任务 6（`usage-coverage`）与任务 12（`upgrade-parity`）须在架构补明“独立新增项 vs 换键歧义项”的确定性边界及代际隔离收敛终态后，同步补充“删行/截短后继续追加不永久少计”和“无证据换键不触发无限全量重读”的实现与验收用例。详见 [架构记录](architecture.md) `II-R2-F2`。
  - 处置：OPEN

- **`II-R2-F3`** · **P2**（跨文档引用，全文见 [架构记录](architecture.md)）
  - **位置**：`docs/topics/incremental-ingest/tasks.md:118`
  - **说明**：任务 11（`settlement-integration`）须在架构补齐普通轮 `ErrTelemetrySourceIdentityPending` 下 usage 仍执行只做可证撤回的单次结算并向 session 传播待定错误后，同步补测该路径下的可证撤回提交、可读会话分类及不推进 `watch.fingerprint.session`。详见 [架构记录](architecture.md) `II-R2-F3`。
  - 处置：OPEN

- **`II-R2-F4`** · **P2**（跨文档引用，全文见 [架构记录](architecture.md)）
  - **位置**：`docs/topics/incremental-ingest/tasks.md:38,106,109`
  - **说明**：任务 10（`round-recovery`）要求在持续锁竞争下验证取消到释放 ≤ 2 秒，但文件范围未列入含 5 秒裸 `busy_timeout` 写路径的 `store/source_coverage.go`、`store/source_failures.go` 及连接工厂 `store/perf_tx.go`（且第 38 行明文排除未列文件），需随架构补齐取消预算和文件范围。详见 [架构记录](architecture.md) `II-R2-F4`。
  - 处置：OPEN

- **`II-R2-F5`** · **P2** · 任务 6 遗漏 `usage/ingestion_statements.go`，任务 2、11 定向测试正则漏跑已修改或声明覆盖的核心测试文件
  - **位置**：`docs/topics/incremental-ingest/tasks.md:38,51-53,56,62-66,82,118,120`
  - **风险**：
    1. **任务 6 文件范围缺漏**：`docs/topics/incremental-ingest/tasks.md:38` 规定“未列文件均排除”，任务 6（`usage-coverage`，`tasks.md:82`）需改造脱离保留、更正映射校验、跨键原子接管与非文件 `-1` 哨值隔离，但未列入定义 `lookupUsageEventSQL`、`upsertUsageEventSQL`、`prepareIngestion`、`backfillRequestFactsSQL` 的 `internal/usage/ingestion_statements.go`，独立派发时 Worker 无权更新预编译语句。
    2. **任务 2 Go 测试正则漏跑 5 个联动测试文件**：`docs/topics/incremental-ingest/tasks.md:62` 的 `-run 'Test(CheckpointUpgrade|LogicalCoverage|.*Schema|.*Migration|.*Upgrade|AntigravityProofServingGenerationBoundaries)'` 对任务 2 在第 51–53 行声明修改的以下 5 个测试文件匹配数为 `0`：`internal/desktop/antigravity_proof_serving_test.go`（10 个 `TestAntigravityProofServing*`，直接守卫 `serving_cache.go` 升级保留语义）、`internal/store/session_columns_test.go`（`TestConcurrentOpenersAddTheSessionColumnsOnce`）、`internal/usage/request_facts_test.go`（5 个 `TestRequestFacts*`）、`internal/usage/request_pricing_test.go`（3 个 `TestRequestPricing*`）、`cmd/agentdeck/source_coverage_test.go`（3 个 `TestStoredOnlyCoverage*`/`TestDesktopBootstrapUsesSeparateVersionedStream`），违反第 38 行“必须看到相关测试实际运行，不能只靠旧测试或空匹配”。
    3. **任务 11 测试正则漏跑身份待定与会话失败回归测试**：任务 11（`tasks.md:118,120`）要求覆盖“用量失败、身份待定、投影失败”，但 `-run 'Test(CompletedRoundsRetainCoverage|CheckpointUpgrade|.*Settle|.*Projection|ScopeUsageSessionFailure)'` 未匹配 `internal/scanruntime/source_identity_test.go` 中的 3 个核心既有回归用例（`TestUsagePublicationSurvivesSessionFailure`、`TestIdentityPendingStillClassifiesReadableSessions`、`TestIdentityIncompleteInventoryCannotReportCompleted`）。
    4. **任务 2 Swift 命令缺少隔离环境参数**：`tasks.md:56` 要求 Swift 命令使用隔离账号和临时 HOME，但第 66 行 `swift run --package-path apps/macos --scratch-path /private/tmp/agentdeck-t2-swift-build AgentDeckFoundationVerifier "$@"` 未显式携带 `scripts/test-macos-app.sh:138-149` 所需的 `--disable-sandbox` 与 `HOME`/`CLANG_MODULE_CACHE_PATH`/`SWIFTPM_*` 隔离变量，直接照抄执行会污染真实 `$HOME` 缓存或在受限沙箱下失败。
  - **依据**：
    - `internal/usage/ingestion_statements.go:13-62`。
    - 只读核验 `func Test` 命名清单：`internal/desktop/antigravity_proof_serving_test.go:87-469`、`internal/store/session_columns_test.go:50`、`internal/usage/request_facts_test.go:18-285`、`internal/usage/request_pricing_test.go:71-225`、`cmd/agentdeck/source_coverage_test.go:17-112`、`internal/scanruntime/source_identity_test.go:16-127`。
    - `scripts/test-macos-app.sh:138-149`。
  - **建议修复**：
    1. 在 `docs/topics/incremental-ingest/tasks.md:82`（任务 6）文件范围补充 `usage/ingestion_statements.go`。
    2. 在 `docs/topics/incremental-ingest/tasks.md:62`（任务 2）的 `-run` 正则中补全 `AntigravityProofServing|ConcurrentOpenersAddTheSessionColumnsOnce|RequestFacts|RequestPricing|StoredOnlyCoverage|DesktopBootstrapUsesSeparateVersionedStream`；在第 64–66 行命令中按 `scripts/test-macos-app.sh:138-149` 显式传入临时 `HOME`、`--disable-sandbox` 与 `CLANG_MODULE_CACHE_PATH`/`SWIFTPM_*` 隔离路径。
    3. 在 `docs/topics/incremental-ingest/tasks.md:120`（任务 11）的 `-run` 正则中补全 `UsagePublicationSurvivesSessionFailure|IdentityPendingStillClassifiesReadableSessions|IdentityIncompleteInventoryCannotReportCompleted`。
  - 处置：OPEN

#### 🟡 建议改进

无

#### 🟢 优点

- **依赖拓扑无环且共享文件严格串行**：逐对核对任务 1–13 依赖图（`1,2 -> 3,4 -> 5; 3 -> 6 -> 7 -> 8(5,7) -> 9 -> 10 -> 11 -> 12 -> 13`），所有可并行任务对（`1||2`、`3||4`、`4||6`、`5||6`、`5||7`）文件范围零重叠；全部共享文件（`store/source_coverage.go`、`store/store.go`、`ingest/rollout.go`、`usage/usage.go`、`usage/source_pipeline.go`、`session/session.go`、`session/source_pipeline.go`、`scanruntime/{serving,scanruntime,profile_test}.go`、`desktop/serving_cache.go`）均已按依赖链严格串行。
- **核心 schema 40→41 历史连带清单全量覆盖**：逐文件比对提交 `e385e969`（18 个代码/测试文件）与 `bff3569f`（16 个代码/测试文件），所有核心 schema 连带文件均已进入任务 2 与任务 11 清单，且任务 11 在不要求下游整专题先合入主线的前提下明确了隔离组合候选核定最终头的路径。
- **任务 1 拆界与接线分工清晰**：任务 1 收敛为可选计量接口与单测，接线归入对应文件所属任务（6、7、8、9），验证命令均经 `scripts/run-go-test.sh` 执行且保持定向范围，避免无条件全量套件。

#### 📝 总结

- **评审者与方法**：独立冷上下文复评 Worker（只读），Antigravity `Gemini Neon (XHigh)`。逐条复核第 1 轮发现 `II-R1-F1`、`II-R1-F2`、`II-R1-F4`、`II-R1-F5`、`II-R1-F6`、`II-R1-F8`，核对 `e385e969`/`bff3569f` 实际文件集、任务依赖有向无环图、并行文件重叠、文件范围完整性、Go/Swift 定向命令可执行性与匹配覆盖。
- **Reviewed state**：
  - 分支：`t3/incremental-ingest-design`
  - 基线 HEAD：`24b081e1ee789595abe661b077a5c3151a28bf27`
  - `docs/topics/incremental-ingest/requirements.md`：`1a78d3b35da933310a200c37708984d3b50e947a`
  - `docs/topics/incremental-ingest/architecture.md`：`46e93f207ba591cdc400d64ec35719671e52cd1b`
  - `docs/topics/incremental-ingest/tasks.md`：`e330699f26457ffac8af1913824576b728bd89b0`
- **证据命令与退出码**（全部只读）：
  1. `git hash-object` 三文档核对 + `python3 scripts/check-docs.py`（退出码 `0`）+ `git show --stat --oneline e385e969 bff3569f` — 退出码 `0`。
  2. 逐路径核验 `tasks.md` 全部列出文件存在性、`Makefile`/`apps/macos/Package.swift`/`apps/macos/AgentDeck.xcodeproj/project.pbxproj`/`scripts/test-macos-app.sh`/`desktop/fixtures/v1/verify.swift`/`apps/macos/AgentDeckVerification/main.swift` 核对 — 退出码 `0`。
  3. 逐包核验 `tasks.md` 全部 13 项任务的 Go `-run` 正则与实际 `func Test` 匹配数 — 退出码 `0`。
  4. 全仓检索硬编码 schema `41` 与 `session_schema`/`sessionSchema` 引用位置 — 退出码 `0`。
- **未覆盖范围**：按验证预算未运行任何 Go/Swift 测试套件，未重做性能测量，未访问真实 `~/.agentdeck` 或真实客户端目录。

#### 上轮发现处置

- **`II-R1-F4`** · **CLOSED**：`docs/topics/incremental-ingest/tasks.md:50-68,118` 已完整纳入 `e385e969` 与 `bff3569f` 的全部核心 schema 联动文件（含 `DesktopWire.swift`、`EmbeddedHelperRunner.swift`、`AgentDeckVerification/main.swift`、三个 `AgentDeckTests` 测试、`serving_schema_contract_test.go`、v1 金标及旧库测试）并补充任务 11 组合头同步。因新方案升级 `ServingStorageVersion` 引发的 `MenuBarViewModelTests.swift`/`session_schema` 缺口与任务 2 正则漏匹配另记为 `II-R2-F1`、`II-R2-F5`。
- **`II-R1-F1`** · **CLOSED**：`docs/topics/incremental-ingest/tasks.md:82,124` 已在任务 6、任务 12 明确补齐逐端删除/移走不减量、单条 Codex 10 删行仍为 10、截短、库内删消息、原键恢复只计一次及 A→B 接管中断注入验证。改写歧义暂缓的新增边界验证另记为 `II-R2-F2`。
- **`II-R1-F2`** · **CLOSED**：`docs/topics/incremental-ingest/tasks.md:106-114`（任务 10）已与架构 T4 五项约定对齐实现与验证要点。取消 2 秒上限下 SQLite 等锁阻塞的文件范围缺口另记为 `II-R2-F4`。
- **`II-R1-F5`** · **CLOSED**：`docs/topics/incremental-ingest/tasks.md:42-44` 将任务 1 收敛为仅交付 `ingest/metrics.go`、`ingest/rollout.go`、`perftrace/perftrace.go` 的可选计量接口与单测，真实接线明确归入任务 6、7、8、9，下游任务 3、4、6、7、8 均已显式依赖任务 1，无越界与依赖断裂。
- **`II-R1-F6`** · **CLOSED**：`docs/topics/incremental-ingest/tasks.md:12,14,38` 已将 `tasks.md` 矩阵的 `Draft` 勾选为 `[x]`，移除性能目标待批前置条件与草案免责表述。
- **`II-R1-F8`** · **CLOSED**：`docs/topics/incremental-ingest/tasks.md:118`（任务 11）已对齐普通轮单次结算、`ScopeUsage` 提前返回与会话失败仍结算及分批路径单次结算的集成验证。拆分后 `ErrTelemetrySourceIdentityPending` 路径的新增回归风险另记为 `II-R2-F3`。

## Round 3 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- 任务 2、11 的混版迁移和备份验证须兑现 [架构记录](architecture.md) 的 `II-R3-F1`、`II-R3-F2`。
- 任务 6、12 的逐项待核必须落到已对齐的 T1 接口，见 [架构记录](architecture.md) 的 `II-R3-F3`。
- 任务 5、6、8、9 缺 T8 首次发现、未决重放和前置放行，见 [架构记录](architecture.md) 的 `II-R3-F4`。

- **`II-R3-F5` · P2 · 原生门槛遗漏 Widget 的目标和定向命令。**
  - 位置：`docs/topics/incremental-ingest/tasks.md:52-60`、`:135`。
  - 风险：任务声称核验 Widget 的公开批次兼容，但只点名 Shared 与 App 的四个测试类，成功日志可以完全没有 Widget 读回。`make test-macos-app` 会跑整个共享 scheme，且无 Xcode 时回落 Foundation，无法当作这项定向原生验收的唯一命令。
  - 依据：`apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:31-61` 已有 `AgentDeckSharedTests`、`AgentDeckAppTests`、`AgentDeckWidgetTests`；`scripts/test-macos-app.sh:77-95` 为全 scheme，`:104-120` 展示已有 XCTest 定向过滤与隔离方式，`:137-154` 为无 Xcode 的回落。Widget 只验公开 v1（`apps/macos/AgentDeckWidget/WidgetSnapshot.swift:252-269`），`apps/macos/AgentDeckWidgetTests/WidgetTimelineTests.swift:334-338` 已有私有目录发布夹具。
  - 建议修复：在任务 2、11 给出可执行的隔离 Xcode 命令或仓库既有隔离入口配合定向参数，明确三目标的测试类/方法、专用 DerivedData、HOME/CFFIXED_USER_HOME 与测试宿主传递、私有 App Group 夹具。验证受支持的新旧公开 v1 交叉读回，以及缺批、不支持版本和混版助手不能覆盖有效批次。可用精确提交 CI 出具原生结果；Foundation 作为单独的结构证据。
  - 处置：OPEN

- **`II-R3-F6` · P2 · 正式 A5 缺少两侧可复现的隔离起点和等价观测入口。**
  - 位置：`docs/topics/incremental-ingest/tasks.md:145-149`；判据来自 `docs/topics/incremental-ingest/requirements.md:24-38`、`:46-58`。
  - 风险：任务 13 只给候选测试包命令，未指定由哪个对照版本和候选入口共同记录可用性及精确今日列，也未说明如何在配对轮重建两个实际就绪档的旧库检查点。复制快照文件或沿用半覆盖克隆都可能把一侧误判为未就绪或把升级改成空库。旧探针只记录首条原始回调，无法重用其时间作正式首次有效基线。
  - 依据：`docs/topics/incremental-ingest/requirements.md:24-26` 明确旧库依赖原路径、inode，旧探针未采 `Usage.Available`，`:36` 有带快照却读回未就绪实例，`:58` 要求逐轮验停点和两条升级线。`scripts/real-corpus.sh:249-264` 对两份旧库做起点检查和隔离迁移，`:265-285` 已区分 `PARTIAL`。原先的 R2 白名单克隆测量只覆盖候选形态分析，不符合正式升级验收起点。
  - 建议修复：把现有任务 13 的范围写成能执行的同探针双侧测量，按需求分别固定 v0.10.0 直升和跨级种子，经运行时验证两域和真实就绪状态。调用前确认隔离 HOME、状态根和客户端读路径均限定在副本，验旧检查点与来源身份，拒绝 `PARTIAL`、空库降级和任一读取指向真实目录。用等价探针同时采本轮有效今日各列、成功发布次数和完成时间，按需求预注册的比值及结构上限验收。无需扩大五场景或新增生产指标。
  - 处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

- 本专题 13 项显式内部依赖无环。共享文件按其修改链排序，例如 `store/source_coverage.go` 经任务 2、6、10，`desktop/serving_cache.go` 经任务 2、9、11，`scanruntime/profile_test.go` 经任务 8、9、13。下游 T8 两表及 I3 索引候选放在组合验证，仍需明确任务 5 至 9 靠前置接口和测试替身完成自身验收，生产配对由后续专题接入。
- Go 命令分包执行，通过规定脚本。`scripts/run-go-test.sh:39` 实际带 `-count=1 -v`，原漏跑用例可从日志确认；两个 Swift 夹具入口均接收五个位置参数，`desktop/fixtures/v1/verify.swift:511`、`apps/macos/AgentDeckVerification/main.swift:8` 与任务 2 匹配。任务 2 的临时 Swift 缓存和隔离选项已补齐。
- `docs/topics/incremental-ingest/requirements.md:48-58` 的门槛可判定：升级完成 ≤85%、CPU ≤90%，未就绪单源完成 ≤85%、CPU ≤95%、最多一个正文批与两次发布。其余时延、CPU 按表各 ≤105%，独立验证完整性。任务 13 已覆盖首次有效回调的判定用例，缺的是上述正式对照的起点与采样方法。

#### 📝 总结

- 评审者与方法：T3 Code 的 Codex harness 全新冷会话，`gpt-6.2-sol`（`xhigh`），与作者同 harness、不同模型（作者为 `gpt-6.3-astra`）。只读核对候选、上轮正式记录、基线源码及相邻接口。
- Reviewed state：基线 `24b081e1ee789595abe661b077a5c3151a28bf27`。`requirements.md` 为 `1a78d3b35da933310a200c37708984d3b50e947a`，`architecture.md` 为 `3fff2a1a7e23efb80f1b45a256756896c57611cc`，`tasks.md` 为 `0fdc92468c8893b73ff40ea054b65ec50adcf2c3`。
- 证据命令：在指定工作树执行 `git hash-object docs/topics/incremental-ingest/{requirements,architecture,tasks}.md`、`git rev-parse HEAD`、`git branch --show-current`，退出码均为 0。`python3 scripts/check-docs.py` 退出 0，仅验证现有仓库文档结构。
- 未覆盖范围：Go、Swift 与原生 XCTest、实际双库迁移及混版部署、双库锁竞争计时、语料重放与性能复测均未执行。未访问真实状态或客户端目录，未写仓库、Beads 或 CEv1。
- 版本装配顺序以 `docs/topics/v0-11-0-contract/tasks.md:52-59` 为边界，A1、A2 和 A5 以 `:67-71` 为判据。涉及的后继接口需在派发前对口锁定，任务本身仍可依各依赖完成一轮。未通过项集中在已有迁移、逐项放行和验收的实施边界。

#### 上轮发现处置

- **`II-R2-F1` · OPEN。** `docs/topics/incremental-ingest/tasks.md:50-58`、`:135` 已补 Go/Swift、原生 App 夹具、旧库与组合头，但 `II-R3-F1` 的断点仍可放行旧会话写者，`II-R3-F2` 的备份兼容仍未保持现行边界。见 [架构记录](architecture.md)。
- **`II-R2-F2` · OPEN。** `docs/topics/incremental-ingest/tasks.md:99`、`:141` 已覆盖独立项追加、同代零正文、非法映射回滚与迟到证据，但任务 6 还不能按 T1 的现有证据键和整源暂缓契约完成逐项落账。见 [架构记录](architecture.md) 的 `II-R3-F3`。
- **`II-R2-F3` · CLOSED。** 任务 11（`docs/topics/incremental-ingest/tasks.md:135-137`）已注明普通轮待定注入、单次已证更正、投影分类、两域错误及会话指纹不前进，保留三项完整执行断言。
- **`II-R2-F4` · CLOSED。** 任务 10（`docs/topics/incremental-ingest/tasks.md:123-131`）纳入三处缺失文件、所有库存写类别、双库共享限时、trace 两条连接路径及超时后回收。
- **`II-R2-F5` · CLOSED。** 任务 6 范围含 `usage/ingestion_statements.go`。任务 2、11 以指定整包调用覆盖原来漏掉的用例，任务 2 带五份 fixture、临时 HOME、模块缓存、SwiftPM 目录、scratch path 和 `--disable-sandbox`。`II-R3-F5` 是额外的原生验收缺口。

## Round 4 — 2026-12-19

### 📋 文档评审

📊 综合评分：7.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`II-R3-F1` · P1 · 任务 2 缺少同路径升级时旧写者仍在运行的验收。** 见 `docs/topics/incremental-ingest/reviews/architecture.md` 本轮同号发现，关联 `II-R2-F1`。`docs/topics/incremental-ingest/tasks.md:50-52` 预设旧入口已退出，只测另存程序和自定义根无法验证受管交接。按 `scripts/test-cask-real-brew.sh:226-270` 增加同渠道原路径登记返回 unchanged、旧 watch 跨升级存活的情形。明确负责排空的入口和最小文件范围，断言旧写者在场时不写第一库，排空后再做断点续迁。处置：OPEN
- **`II-R3-F5` · P2 · 三目标命令已列 Widget，但 Shared 整类选择仍缺必备的原生归属夹具。**
  - 位置：`docs/topics/incremental-ingest/tasks.md:79-111`，任务 11 在 `docs/topics/incremental-ingest/tasks.md:170` 复用。
  - 真实场景：在完整 Xcode、无预设夹具环境的机器上按任务 2 运行。第 106 行选择整个 `EmbeddedHelperRunnerTests`，会包含扩展里的 `testNativeHelperAndGoReceiptDriverShareOwnershipLock`。该方法先强制解包 `AGENTDECK_NATIVE_FIXTURE_ROOT`，随后执行私有目录中的 `native-driver` 和验收专用 helper。
  - 风险：首次解包即会失败。只添加环境变量后，目录中仍缺驱动和验收 helper。即便五类中的快照断言全部正确，任务 2、11 给出的本地原生命令仍不能通过。
  - 依据：`apps/macos/AgentDeckTests/EmbeddedHelperRunnerTests.swift:683`、`apps/macos/AgentDeckTests/EmbeddedHelperRunnerTests.swift:811-840`。`scripts/test-macos-app.sh:61-85` 为此单独建账号、编译带 `agentdeck_acceptance` 的私有 helper 与 `native-driver`、登记并传递夹具根。候选命令只构建产品和传递测试主目录。`scripts/macos-build-lock.sh:6-19`、`scripts/macos-build-lock.sh:34-37` 的锁与子进程处理没有补建夹具。
  - 建议修复：将该类选择收窄到本任务所需的快照、恢复和混版拒收方法，明确新加方法名并逐项验日志。若保留整类，则复用现有脚本的独立夹具准备、宿主传参和清理，保留 Widget 私有目录及三目标实际运行断言。不要求扩展正式套件。
  - 处置：OPEN

#### 🟡 建议改进

无独立新增发现。上面两项沿用原编号。

#### 🟢 优点

- `docs/topics/incremental-ingest/tasks.md:40-60`、`docs/topics/incremental-ingest/tasks.md:114-184` 的 13 项内部依赖无环，覆盖计量、分域规划、共享读取、事务、发布、恢复、结算及验收。共享的覆盖写入按 2 → 6 → 10，快照缓存按 2 → 9 → 11，性能夹具按 8 → 9 → 13 串行。T8 先用替身，接入后再核生产路径。T8 两表和 I3 索引候选按迁移头交接，见 `docs/topics/claude-compact-usage/tasks.md:36-37`、`docs/topics/claude-compact-usage/tasks.md:59-60`、`docs/topics/telemetry-settlement-contention/tasks.md:42-44`。与 `docs/topics/v0-11-0-contract/tasks.md:54-56` 顺序一致。
- Go 检查调用仓库包装器，`scripts/run-go-test.sh:39` 透传包参数并输出详细测试名。任务 2 的 schema、旧库与金标用例及任务 11 的三个具名场景能定位，后者见 `internal/scanruntime/source_identity_test.go:16`、`internal/scanruntime/source_identity_test.go:44`、`internal/scanruntime/source_identity_test.go:84`。
- `docs/topics/incremental-ingest/tasks.md:62-76` 的两个 Swift 入口接收同组五个金标，见 `desktop/fixtures/v1/verify.swift:511`、`apps/macos/AgentDeckVerification/main.swift:8`、`scripts/test-macos-app.sh:137-154`。原生部分的构建目录、Debug、嵌套锁传递、独占 DerivedData、测试宿主目录、scheme 和三目标五类均可对应 `scripts/build-macos-app.sh:14-22`、`scripts/test-macos-app.sh:71-95`、`scripts/test-macos-app.sh:104-120` 和 `apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:31-61`。Widget 公开批次和 Foundation 证据已分开。
- `docs/topics/incremental-ingest/tasks.md:189-220`、`docs/topics/incremental-ingest/tasks.md:224-258` 区分跨级、直升和四格稳态。按同一输入路径在副本上重稳旧检查点，分别保存两种种子，冷启动只移走副本快照，按实际读回判定是否就绪。小样本克隆参数、无状态路径与 PARTIAL 拒绝可对照 `scripts/real-corpus.sh:229-264`、`scripts/real-corpus.sh:265-285`。原扫描单和 A5 仍分别验收。

#### 📝 总结

- 评审者与方法：Codex 同 harness 全新冷会话，`gpt-6.3-astra`（`xhigh`），与修复者 `gpt-6.2-sol` 不同模型。只读逐项检查依赖、文件归属、参数、测试选择与实际夹具前提，对照既有记录、版本契约、相邻设计和两个历史版本的源代码。任务 2、11 的受管交接和原生入口尚不能按文档完成验收。
- Reviewed state：分支 `t3/incremental-ingest-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`tasks.md` blob `e7f7550da7f27aaccf1b8d88c75021da2d00e1e0`，联读 `architecture.md` blob `176a6fbfeee89fbb895403f9ffd7d303f35c5645`。`requirements.md` 仅核对 blob `1a78d3b35da933310a200c37708984d3b50e947a` 不变。
- 证据命令：`git branch --show-current`、`git rev-parse HEAD`、`git hash-object docs/topics/incremental-ingest/{requirements,architecture,tasks}.md`、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。专题未跟踪，最后一项不检查这些新文件。文档检查中的 `make check-whitespace` 包含未跟踪文件。提取 5 个 Bash 块执行 `/bin/bash -n` 退出 0，相关包装器、构建与运行脚本的 `/bin/bash -n` 均退出 0。两段 `jq -es` 在合成成功记录上均退出 0，未以此代替实测。
- A5 起点核对：`git rev-parse 'v0.9.0^{commit}'` 和 `git rev-parse 'v0.10.0^{commit}'` 均退出 0，分别为 `72bf95eaf228271392bf61d181b409753831aeee`、`c7a310e4636169c55389940b7aa070daa67fdb96`。`shasum -a 256` 退出 0，预制旧程序摘要 `69c6ad12896caeee32848eb6cb9aae9246b9441abafa431b5d836fa2620675ab` 与预制说明相符。两库非空、复制源齐备，预制输入未见 PARTIAL。运行器接收二进制名、HOME、状态根、trace、格式五项后透传其余参数，设 UTC、备用账号、短临时目录。沙箱限制真实用户根与网络，允许试次根写入。旧程序的 NDJSON 末帧字段见 v0.9.0 的 `cmd/agentdeck/main.go:2016-2046`。
- A5 采样核对：探针摘要 `bc192d8f834ad5a2e8516dc3c8948a1fd980c8a60b14bf604087aff11aaf81a5`。两侧共用受限账号标签、overlay 构建和 ForceLocal、AppOwned、ScopeBoth。探针接收状态根、格式、模式、UTC 日、预期文件，warm 可用 `-`。计时前后读取 SessionPrepared，回调比较新发布标识、日窗、可用性、完整 Token 映射，零值另查完整覆盖。对照 v0.10.0 的 `internal/scanruntime/scanruntime.go:189-206`、`internal/scanruntime/scanruntime.go:257-263`、`internal/scanruntime/serving.go:606-636`、`internal/desktop/serving_cache.go:299-305`、`internal/desktop/serving_cache.go:338-348`、`internal/perftrace/perftrace.go:199-211` 和 `internal/perftrace/perftrace.go:251-265`，回调可合并，成功发布另按实际落盘标记计数。代际有效性和新增计量仍由任务 1、13 对两侧校准后验明。验收范围见 `docs/topics/v0-11-0-contract/tasks.md:67-72`。
- 协作边界：任务 6、12 依 T1 逐笔接口核验共享旧键的单项读回与条件清除。任务 2、6、8、9 对接 T3 的首入登记版本、轮次条件和获知新 WAL 后排下一轮。任务 5、6、8、9 与 T8 复核真实配对和历史前置。未将上游待确认细节另列为 T2 发现。
- 未覆盖范围：未编译运行探针，未执行 Go、Swift、Xcode、真实升级、性能复测或 A1/A5/A6 验收。未改仓库、Beads 或 CEv1。

#### 上轮发现处置

- **`II-R2-F1` · OPEN**。`docs/topics/incremental-ingest/tasks.md:50-60`、`docs/topics/incremental-ingest/tasks.md:170` 已覆盖组合头、跨端和旧库，受管交接仍见 `II-R3-F1`。
- **`II-R2-F2` · CLOSED**。`docs/topics/incremental-ingest/tasks.md:134`、`docs/topics/incremental-ingest/tasks.md:176` 覆盖独立追加、跨缺口、同代跳读、证明变化、非法映射回滚与恢复。
- **`II-R3-F1` · OPEN**。`docs/topics/incremental-ingest/tasks.md:52` 未覆盖同路径登记成功、旧进程仍存活的受管升级，见严重问题。
- **`II-R3-F2` · CLOSED**。`docs/topics/incremental-ingest/tasks.md:50-52` 包含匹配实版、伪报和半迁移拒绝、无会话保持缺席、非空目标和失败清理。
- **`II-R3-F3` · CLOSED**。`docs/topics/incremental-ingest/tasks.md:134`、`docs/topics/incremental-ingest/tasks.md:176` 复用 T1，指定两旧两新共享证据、解一留一和重启验证。
- **`II-R3-F4` · CLOSED**。`docs/topics/incremental-ingest/tasks.md:128`、`docs/topics/incremental-ingest/tasks.md:134`、`docs/topics/incremental-ingest/tasks.md:146-152` 覆盖仅剩未决、普通依赖失败或取消、日期准入、冷写与发布。
- **`II-R3-F5` · OPEN**。`docs/topics/incremental-ingest/tasks.md:79-111` 已补 Widget 和隔离参数，整类过滤仍选中无夹具即失败的方法，见严重问题。
- **`II-R3-F6` · CLOSED**。`docs/topics/incremental-ingest/tasks.md:187-258` 已给定双侧隔离起点、预热与恢复顺序、就绪判据、等价回调和终态入口。此处只判定验收设计，实际提速尚未测量。

## Round 5 — 2026-12-19

### 📋 文档评审

📊 综合评分：8.0/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`II-R5-F1` · P1 · 任务 2、6、8、9 的空容器验收无法识别遗漏独立复验的实现。**
  - 位置见 `docs/topics/incremental-ingest/tasks.md:50,142,154,160` 和 `docs/topics/incremental-ingest/architecture.md:19,24-31`。与架构本轮同号。
  - 首次初始化的空库或最后一个会话被删除的已知库都没有成员。若完整枚举后、提交前恢复了另一份库，原视图尚可读，成员复验调用次数为零。任务 6 现有空库重启、首批获证与陌生空替换用例，不能单独验证这次替换发生在捕获之后。任务 8 的换库检查未指定零成员，按非空来源验证即可通过。
  - 依据见 T1 `docs/topics/versioned-client-adapters/architecture.md:281-305,309-315,458`。现行 `internal/store/source_coverage.go:270-291,348-358` 在期望数、实际数及完成数都为零时可以完成。仅检验成员令牌会把失效空清单发布为完整，或错误标记已知库缺席。
  - 建议按 T1 给任务 2 的登记表和覆盖读回加入容器证明、域清单、登记版本和捕获代。任务 6 用适配器替身区分未分配谱系空库、已知同库删至零和首批，断言零成员仍调用 `RevalidateContainer`，不调用成员复验、不造占位。按客户端、槽、登记版本、轮次、epoch 和捕获代条件插入或更新，首入与首批原子，已知空集随缺席差集提交。任务 8、9 在枚举后换库、原视图失效、登记版本失配和首批后收尾冲突时验证拒绝、保留历史及旧发布。另验同库后续 WAL 未破坏原视图时本轮可提交，排下轮读取。缺容器证明或空摘要时读回不得 complete。
  - 处置：OPEN

- **`II-R5-F2` · P2 · 任务 6、12 只验解一留一，漏验过期证据和未计候选消失。**
  - 位置见 `docs/topics/incremental-ingest/tasks.md:142,184` 和 `docs/topics/incremental-ingest/architecture.md:60-66`。与架构本轮同号。
  - 遥测先计、迟到日志缺少等价证据时，新增项可先进入待核。后续证明改变关联集合，同一候选仍可能欠证，之后原文又因正常截短而不再包含该候选。参见 T1 `docs/topics/versioned-client-adapters/architecture.md:145,154,162,394,416-420,458` 和独立入口 `internal/telemetry/reconcile.go:149-170,194-200`。该分支无需假设冻结语料曾出现两旧两新的改写。
  - 当前用例能拦住按共享旧键批删，却不能区分按待核主键无条件删除和带证据版本的单项删除。未计候选消失也不走补计或合并。两种遗漏分别可能丢新证明或让已无候选的范围一直 partial，重启后的同代跳读不会修补误删。
  - 建议任务 6 复用 T1 待核主键和版本接口，按规范执行线程及区间读回各候选、关联集合与版本。任务 12 在现有共享旧键用例中补入迟到证明，验证集合改变使版本递增、旧版本清除命中零行、同事务回滚并按新版本重试。另验完整复证后只清消失的未计候选，已计量不减、不新增，其他候选仍在且仍 partial，最后一项解决后才能恢复完整。取消或读失败不能当成消失。
  - 处置：OPEN

#### 🟡 建议改进

无独立新增建议。上述两项复用现有任务、文件与替身即可验证。

#### 🟢 优点

- 第 52–56 行把同渠道原路径登记、旧进程保持共享锁、三种新版入口忙退、两库含 WAL 不变、第一库提交即退出和新版续迁拆成可观察的检查点。与 `internal/installation/install.go:394-400,466-490`、`internal/watch/watch.go:56-113`、`cmd/agentdeck/main.go:3614-3626,3780-3799`、`scripts/test-cask-real-brew.sh:226-280` 一致。明确保留 cask 的原有登记和失败恢复。第 52、60 行覆盖 Go 预检及 Swift 持锁前迁移所需入口。
- 第 83、109–118 行九个选择器均精确到方法。Shared 六项、App 一项、Widget 两项。五个现有方法依次定位到 `apps/macos/AgentDeckTests/DesktopWireTests.swift:6`、`apps/macos/AgentDeckTests/EmbeddedHelperRunnerTests.swift:914,1042`、`apps/macos/AgentDeckTests/DesktopRefreshCoordinatorTests.swift:336`、`apps/macos/AgentDeckWidgetTests/WidgetTimelineTests.swift:274`。第 83 行明确新增 `testRestoreRejectsMixedServingStorageVersion`、`testProtectedMigrationPrecedesSharedOwnershipSession`、`testMixedServingStorageKeepsLastValidWidgetBatch`、`testPublicV1BatchesFromBothServingStorageVersions`。
- `apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:31-61` 启用三目标。选择器不会选中 `EmbeddedHelperRunnerTests.swift:811-825` 的 `testNativeHelperAndGoReceiptDriverShareOwnershipLock`，夹具变量与 `native-driver` 要求位于该方法内。第 178 行的组合头复核复用同一命令。静态核对不代表新增方法已经实现或执行。
- 第 142、178、184 行保留已读欠证与独立项共同提交、身份待定投影与一次结算、逐端删除和恢复不减量的验收。版本契约 `docs/topics/v0-11-0-contract/tasks.md:54-56,67-73` 的装配次序及 A1、A5、A6 边界保持。未见本轮差量与 `docs/specs/cli-design.md:336-352,633-661,1774-1815,4178-4220,4292-4298` 的新增行为冲突。

#### 📝 总结

- 评审者为独立冷会话 Codex，`gpt-6.3-astra`（`xhigh`）。按第四轮差量静态检查文件范围、夹具、原生选择器、准入时序及 T1 持久层验收。上轮三项已关闭。余下 `II-R5-F1`、`II-R5-F2` 分别要求验证独立容器和逐项待核版本。
- Reviewed state 为 `t3/incremental-ingest-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`tasks.md` blob `d064e6f7e62c77447f0013bc7faa367e712d4362`，联读 `architecture.md` blob `4b252ef2214624263af9df71bcc5c462d12d8355`，需求参照 `1a78d3b35da933310a200c37708984d3b50e947a`。对照第四轮任务 `e7f7550da7f27aaccf1b8d88c75021da2d00e1e0`、最新 T1 架构 `fdd2d34ead7b160aa70476b13e54ca37e13b9694` 和版本契约任务 `783fd0e48a7a84f0231b0d4aa15d1bdec1c5b305`。
- `git rev-parse HEAD`、`git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。专题未跟踪，最后一项未覆盖专题新文件。抽取 5 段 Bash 合并执行 `/bin/bash -n` 退出 0，对 `scripts/test-cask-real-brew.sh`、`scripts/macos-build-lock.sh`、`scripts/build-macos-app.sh` 分别执行 `/bin/bash -n` 均退出 0。结构与语法检查不认证语义或完成门禁。
- 未运行 Go、Swift、XCTest、真实 brew、升级、性能或产品验收。未接触实际安装、用户状态或 App Group。未改仓库、Beads 或 CEv1。

#### 上轮发现处置

- **`II-R2-F1` · CLOSED**。第 50–68、178 行包含双库与组合头、备份和受管写者交接。
- **`II-R2-F2` · CLOSED**。第 142、184 行保留独立新增和语义待核的续读、同代跳读及失败回滚。
- **`II-R3-F1` · CLOSED**。第 52–56 行覆盖同路径登记未变而旧 watch 存活、首写前拒绝、同进程冲突与断点续迁。
- **`II-R3-F2` · CLOSED**。第 56 行仍核对实版、半迁移拒绝、无会话保持缺席、非空目标及失败清理。
- **`II-R3-F3` · CLOSED**。第 142、184 行保留多候选不互盖和单项消歧。T1 新增版本条件与消失处理另见 `II-R5-F2`。
- **`II-R3-F4` · CLOSED**。第 136、142、154、160 行保留未决依赖前置、失败阻断和发布保护。
- **`II-R3-F5` · CLOSED**。第 83、109–118、178 行按九个具名方法验证三目标，排除依赖专用驱动的方法。
- **`II-R3-F6` · CLOSED**。第 187–266 行的 A5 双侧隔离与采样流程相对第四轮未改，复用其设计结论，未实测提速。

## Round 6 — 2026-12-20

### 📋 文档评审

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。第五轮两处验收缺口均已补齐，未发现会造成错误实施、计量偏差或升级损坏的新问题。

#### 🟡 建议改进

无。

#### 🟢 优点

- **空集合反例分到了实际负责的任务。** 第 50 行任务 2 验证缺容器证明、缺空摘要、令牌错代不能读为 complete。第 144 行任务 6 区分 `ObservedEmpty`、同库删至零的 `KnownLineage` 和 `FirstAdmission`。零成员要求容器复验、成员复验零次且无占位，区分首次条件插入与带登记版本、轮次、epoch、捕获代的单行命中。另进程首批准入与重放零增量可检查登记的持久性。
- **时序用例可区分换库和正常 WAL 写入。** 第 156、162 行任务 8、9 在零成员完整枚举后、提交前换库或使原视图失效，要求拒绝缺席判定和完整空覆盖。另测版本失配、首批后收尾冲突、发布前复验及正常同谱系后写。仅靠 `internal/store/source_coverage.go:270–277,348–358` 的计数相等不能通过这些用例。对齐 T1 `docs/topics/versioned-client-adapters/architecture.md:281–315,458–466` 和本专题架构第 24–38 行。
- **待核用例能识别错误的删除条件。** 第 142、188 行任务 6、12 复用 T1 第 394、416–420、458 行的主键和版本，按规范执行线程、区间读回关联集合。共享旧键时解一留一，迟到证明改变关联集合后旧版本删除必须零命中、回滚并重试。未计候选因截短消失，完整复证后仅清该项，已计量不减、未计量不补，剩余项保持 partial。读失败、取消和不完整清单都不能触发清除。与独立新增、续读上界和有证更正一起核对，符合需求第 19、62 行。
- **T3 依赖有独立验收路径。** 第 50、144、164 行任务 2、6、9 对应单槽只读查询、原子失效和跨进程冷读。按状态根、客户端、槽核验无登记、有效覆盖、登记后缺库或不可读、证据不可确认。已证空覆盖与查询失败、替换未证分测。一个进程提交真零，另一进程提交失效后在写新文件前退出，随后无来源、无后继轮也能读回失效、覆盖及同代修订。推进全局修订或更新其他端不能刷新成功观测，仅本槽复证成功解除失效。契合 `docs/topics/opencode-support/reviews/architecture.md:290,297`。旧发布可以在修订不同时继续返回，见 `internal/desktop/serving_cache.go:462–508`。T3 仍负责验证冷读投影及 Widget 宿主重发，本轮未据此关闭 `OCS-R6-F1`。
- **装配与回归范围保持。** 第 136、142、156、162、188 行仍要求在切批前纳入未决依赖，冷写和逐批检查放行，历史前置失败时今日与最终都不能发布伪完整结果。替身验证后仍在 T8 装配复验。第 182 行仅用下游迁移候选复核组合头，符合版本契约的装配顺序。

#### 📝 总结

- 独立冷会话 Codex，`gpt-6.3-astra`（`xhigh`）。以第五轮任务 `d064e6f7e62c77447f0013bc7faa367e712d4362` 为差量基线，逐项对照接口、任务文件范围、反例注入位置、预期断言与测试选择器。未发现另建证据表、平行登记或要求 T1 交付未承诺的生产实现。
- Reviewed state 为 `t3/incremental-ingest-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/incremental-ingest/tasks.md` blob `46a72a8221391a3e0ca2ea02ae3ab8f2f133ae44`，联读 `architecture.md` blob `ab51289b07f10db9f1e16a719537195367c635a7`，需求 `1a78d3b35da933310a200c37708984d3b50e947a`。T1 提交 `1efa2d1adc1b1f177bfcac63e5516bc877235014` 架构 `fdd2d34ead7b160aa70476b13e54ca37e13b9694`，T3 第六轮评审记录 `46de786d4436a070be23795e672279380f69825c`。
- 对照 `docs/topics/v0-11-0-contract/tasks.md:54–56,67–73` 与 `docs/specs/cli-design.md:336–352,633–661,1774–1820,1893–1909,2128–2138,4178–4220,4292–4298`。未见差量与归属、分域执行、旧发布保留、删除恢复或双库升级约束冲突。
- `git rev-parse`、`git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 及提取本稿 5 段 Bash 后的 `/bin/bash -n` 均退出 0。两份候选未跟踪，分别执行 `git diff --no-index --check /dev/null <候选>` 均退出 1，无空白诊断。语法检查未执行命令块。未运行产品测试、XCTest、真实 brew、迁移或性能验收，未接触真实用户状态、App Group、运行中安装、Beads 或 CEv1。

#### 上轮发现处置

- **`II-R5-F1` · P1 · CLOSED**。任务 2、6、8、9 已覆盖空清单读回、独立复验、无前态插入、错代拒收和首批后条件收尾。
- **`II-R5-F2` · P2 · CLOSED**。任务 6、12 已覆盖单项版本替换与清除、过期回滚重试及未计候选消失，不依赖两旧两新同时发生。
- **`II-R2-F1`、`II-R3-F1`、`II-R3-F2` · CLOSED**。第 50–64、182 行保留同路径旧 watch 存活、独占归属后按序加锁、忙退两库含 WAL 不变、2/1 续迁、混版拒绝与备份恢复。
- **`II-R2-F2`、`II-R3-F3` · CLOSED**。第 142、188 行保留独立项提交、同代跳读、单项消歧和失败保护。
- **`II-R3-F4` · CLOSED**。第 136、142、156、162、188 行的 T8 前置、失败阻断和生产装配复验未削弱。
- **`II-R3-F5` · CLOSED**。第 83、109–118、182 行保留 Shared 六项、App 一项、Widget 两项。五个现有方法见 `apps/macos/AgentDeckTests/DesktopWireTests.swift:6`、`EmbeddedHelperRunnerTests.swift:914,1042`、`DesktopRefreshCoordinatorTests.swift:336` 和 `apps/macos/AgentDeckWidgetTests/WidgetTimelineTests.swift:274`。其余四个明确为待新增方法，未选入依赖专用驱动的第 811 行方法。三目标见 `apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:38,48,58`。
- **`II-R3-F6` · CLOSED**。第 192–270 行 A5 双侧隔离与配对采样段相对第五轮未变，未实测提速。
- **`II-R1-F1`、`II-R1-F2`、`II-R1-F4`、`II-R1-F5`、`II-R1-F6`、`II-R1-F8`、`II-R2-F3`、`II-R2-F4`、`II-R2-F5` · CLOSED**。第 11–44、50–68、142、170–188 行的分工、用量保留、计量、覆盖、版本联动、取消与结算验收均保留。

## Round 7 — 2026-12-24

### 📋 文档评审

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 📝 总结

- Reviewed state：HEAD `549acab9435c53408e6fe5cda08ead7bcbaf87b2`，`docs/topics/incremental-ingest/tasks.md` blob `b4f50ff819df5d3e623f7755d791b2711b114641`。
- 起因。同步 `opencode-support` 的设计修订。新增任务 `6a logical-record-pages` 与 `6b logical-current-projection`，依赖为 6 → 6a → 6b；任务 8 依赖 1、5、6a、7 并用 6b 的替身验收；任务 9 依赖 8 及 6a、6b 的接口；任务 9、10、13 补了回执交接、跨轮进度和手册交接的验收。已完成任务的正文未改。
- 评审者与方法。执笔为 Codex `gpt-6.2-sol`，`high`。评审为 Claude `claude-opus-5-6`，`high`，与执笔不同 harness。三次核对同步差异，分数 8、8、9.5，第三次通过。只读，未运行产品测试。
- 发现及处置。
  - **SYNC-R1-F1（P2）：CLOSED**。任务 9、10 补了请求绑定与交接的用例。
  - **SYNC-R2-F1（P2）：CLOSED**。任务 9 补「用量与会话请求同轮且发生转移」，旧写法下该用例会卡死；任务 10 补「两次写入之间退出」，仍按接受时间排序就会失败。
  - **SYNC-R2-F2（P2）：CLOSED**。任务 9 补跨轮进度流用例。
  - **SYNC-R2-F3（P3）：CLOSED**。任务 9 补缺库与结构不支持两例。
  - **SYNC-R2-F4（P3）：CLOSED**。任务 13 的手册交接写明首次导入可能要数分钟，`usage stats` 与 `usage summary` 可用 `--no-scan` 先看已有数据。评审从源码确认这两条命令都有该参数。
- 迁移号，主控裁定。任务 6a 的核心迁移暂占 45 并用具名常量，版本装配时统一改号。6b 没有额外迁移号。
- 未受影响。任务 6、6a、6b、8 相对上一次核对逐字未变。给 `opencode-support` 任务文档的补丁可原样应用。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh incremental-ingest`、`git diff --check` 均退出 0。
- 范围限制。未评审任务 6 的实现候选。未核对 `claude-compact-usage`、I3、`quota-stability` 的文档。

## Round 8 — 2026-12-24

### 📋 文档评审

📊 综合评分：10/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 📝 总结

- Reviewed state：分支 `t3/incremental-ingest-design`，HEAD `5c333d60c873956cc53fb1c7e2e3e9f0ac4ec6ab`，`docs/topics/incremental-ingest/tasks.md` blob `60d1c6c6f1a4185773ea7e9f6d7f29120f79bf59`。
- 起因。同步核心迁移的装配次序。主控裁定为 `versioned-client-adapters` 42、本专题 `checkpoint-upgrade` 43、`claude-compact-usage` 44、`logical-record-pages` 45，I3 仅在需要新增 DDL 时占 46，`quota-stability` 最后装配，取 47 或 46。Round 7 通过的其余内容未改。
- 评审者与方法。执笔为 Claude `claude-opus-5-6`，`low`，发现后的措辞由主控按评审给出的替换原文改入。评审为 OpenCode `openai/gpt-6.2-sol`，`low`，独立会话，与执笔不同 harness。只读，未运行产品测试。首次核对 88/100 未通过，修订后复核 100/100。
- 发现及处置。
  - **ORDER-R1-F1（P2）：CLOSED**。任务 6a 仍写「I3 原暂列 45」，任务 11 未写明 `quota-stability` 最后装配。两处现与裁定一致。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh incremental-ingest`、`git diff --check` 均退出 0。
- 范围限制。排号以最终装配时主控核定为准。

## Round 9 — 2026-12-26

### 📋 任务 9 范围与验证入口评审

📊 综合评分 7.5/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

Antigravity Gemini Neon 独立核对任务 9 的范围、交接及验证命令。HEAD `89c1f2c3a5747effc1b4f2ecd749ad10d2ae6f77`，任务表 blob `989b9b8ced8da073e1747cfb44478877881df568`。

#### 🔴 必须修复的问题

- **II-T9D-F1（P2，OPEN）** 第 302 行仅选旧 store 测试，漏掉新增容器撤回用例与整个 usage 包。须保留四包验证入口，记录实际运行的重点用例。

#### 🟡 建议改进

- **II-T9D-F2（P3，OPEN）** 第 266 行漏写容器完成撤回和观察时间恢复职责，须补齐写入边界。

#### 🟢 优点

已区分任务 9 的维护接缝和后续真实维护验收，列出回执、早期发布、读预算及装配所有权复核。

#### 📝 总结

文档结构检查不覆盖测试命令的实际范围，以上两项待修订后复评。

## Round 10 — 2026-12-26

### 📋 任务 9 范围与验证入口复评

📊 综合评分 9.5/10

✅ Verdict: PASS
Completion gate: VERIFIED

Antigravity Gemini Neon xhigh 独立复评，HEAD `89c1f2c3a5747effc1b4f2ecd749ad10d2ae6f77`，任务表送审 blob `26f0f0453d61a4dc34b40fe9993d770bef334cb9`。恢复两项文档 Review 后为 `397f238eb60b2d7cf8c6ca6c84baaf12f08781b0`。仅撤去这两个勾选即可复现送审 blob。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

- II-T9D-F1 CLOSED。验证入口覆盖 scanruntime、desktop、store 和 usage 四包，明确核对撤回、证据读取、历史页和读取计量用例的实际执行。
- II-T9D-F2 CLOSED。任务 9 范围已列出容器撤回、原观察时刻恢复、槽查询和历史进度对象标识。

#### 📝 总结

送审时文档结构、专题及差异检查均退出 0。任务 9 的 Dev 和 Review 在第三轮代码修复期间均留空。本轮仅判断任务表内容，未运行产品测试。

## Round 11 — 2026-12-26

### 📋 任务 10 验证范围和任务 11 交接评审

📊 综合评分 10/10

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

Codex Astra medium 独立冷会话对照任务分解、实现与合并基线。HEAD `6835caf8128e430a165c050a9c7e0a894b62e6f1`，送审任务表 blob `9defeb05b35f7d9d1ac13234a1e1f11c3211c038`。

#### 🔴 必须修复的问题

无文档发现。

#### 🟡 建议改进

无。

#### 🟢 优点

覆盖恢复、双库写入取消和补充的桌面解析修订校验。后续验证从已含真实迁移 44 和逻辑页 45 的基线继续，保留组合与跨端复验。

#### 📝 总结

文档结构、专题和限定差异检查均通过。送审时任务 10 已交独立代码评审。代码评审发现维护准入缺口后撤去 Dev 勾选，保留本轮文档裁决。状态同步及后续范围变化需绑定最终内容。

## Round 12 — 2026-12-26

### 📋 任务 10 扫描迁移准入增量评审

📊 综合评分 9.5/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

HEAD `6835caf8128e430a165c050a9c7e0a894b62e6f1`，送审 blob `2bba83a08d9088ca2b18207e668f14c172b10461`。Codex Astra medium 独立冷会话按现文、需求及任务 10 第二轮反例核对。上轮未提交的对象无法直接比较，增量边界依据上轮记录确定。

#### 🔴 必须修复的问题

无高优先级发现。

#### 🟡 建议改进

**II-TASKS-R12-F1（P3，OPEN）** 任务 10 的五包验证不包含 `cmd/agentdeck`，仅执行已列命令会漏掉公开扫描回归。须单列命令行迁移准入测试和逐项执行结果核对。

#### 🟢 优点

列明报告预检、新根回退及非扫描对照。对于已有库，维护等待期间须同时核对版本与计量，能够区分仅返回等待和实际阻止迁移。

#### 📝 总结

专题结构、链接与限定差异检查通过。独立评审建议通过，主控采纳上述范围内的补充要求，修订后仅复核该项及相邻约束。代码结论仍以[任务 10 评审](round-recovery.md)为准。

## Round 13 — 2026-12-26

### 📋 任务 10 扫描迁移准入定向复评

📊 综合评分 10/10

✅ Verdict: PASS
Completion gate: VERIFIED

HEAD `6835caf8128e430a165c050a9c7e0a894b62e6f1`，送审 blob `136219be0a38f63f4dc8e5814ff4fef97d67d268`。Codex Astra medium 独立冷会话仅复核前轮发现及相邻约束。候选首尾一致，限定路径差异检查退出码为 0。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

II-TASKS-R12-F1 closed: 任务 10 已单列命令行迁移准入验证。核对了脚本、包路径、锚定正则与四个顶层测试的声明，要求逐项查看测试和子用例结果。

#### 🟢 优点

文档明确新根未获准前不得建库，获准后可初始化。命令行定向验证与复评通过后的五包验证分别列出，避免漏掉公开命令。

#### 📝 总结

文档增量通过。此次静态复核未执行产品测试，任务 10 的迁移准入仍以[代码评审](round-recovery.md)和对应的验证结果为准。

## Round 14 — 2026-12-26

### 📋 任务 11 的 I3 交接增量评审

📊 综合评分 10/10

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

HEAD `f84ec74c46df41235e6f6852e89c850b75e7b5c4`，送审任务表 blob `8d6e750d5e97221d56bb5934c52b480b2e6efb53`。Codex Sol max 独立冷会话核对本轮增量与相邻架构、I3 入口和验收约定。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

明确了在覆盖终结后才发生身份待定时，写入须匹配当前头和库存 ID，保留上次有效边界。严格子例必须实际执行并通过。CLI 导入要求按命令调用计数，重复整个结算调用须触发行为断言。

#### 📝 总结

任务表与专题结构、差异空白及两条验收命令的语法核对均通过。本轮只审任务分解。产品测试、变异及组合 A6 仍须独立验收。

## Round 15 — 2026-12-26

### 📋 任务 11 修复验证范围评审

📊 综合评分 8.5/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

HEAD `f84ec74c46df41235e6f6852e89c850b75e7b5c4`，送审任务表 blob `6391406ec6d410c4d0e0048113e345f0755ab0fb`。Antigravity Gemini 4 Neon xhigh 独立冷会话审阅首轮修复验证要求和命令。

#### 🔴 必须修复的问题

**II-TASKS-R15-F1（P2，OPEN）** 新增的来源身份提交回归位于 `internal/usage`，任务 11 所列整包命令遗漏该包，单独按清单执行会漏验。

#### 🟡 建议改进

补齐可见性测试的路径与库存恢复场景。

#### 🟢 优点

未决覆盖、保留已提交前缀和 I3 职责范围均与架构一致。

#### 📝 总结

结构、语法和空白检查通过。修订验证范围后再复核。

## Round 16 — 2026-12-26

### 📋 任务 11 整包范围复评

📊 综合评分 10/10

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

HEAD `f84ec74c46df41235e6f6852e89c850b75e7b5c4`，送审任务表 blob `33715dcc4dd582e1c38904feb90d03a59ff42eab`。Codex Sol max 独立冷会话核对命令范围、可见性测试路径和库存恢复判据。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

II-TASKS-R15-F1 closed: 任务 11 自列整包命令已包含 `./internal/usage`，覆盖新增的来源身份提交回归。补全可见性测试路径与库存恢复要求。

#### 🟢 优点

验证清单区分命令入口、严格待定子例和整包回归。

#### 📝 总结

结构、链接、空白和三条命令的语法检查通过。此结论仅覆盖任务表修订，运行结果仍由代码验收核定。

## Round 17 — 2026-12-26

### 🔄 任务 11 结算整合与验证范围复评

📊 综合评分 10/10

✅ Verdict: PASS
Completion gate: VERIFIED

HEAD `f84ec74c46df41235e6f6852e89c850b75e7b5c4`，任务表 blob `d9f0d6a6dc205416151d5c4bd7dee0430259bcfb`，架构 blob `87b660c05b97fa923c28b6b3ec93944b4f1efda5`。Codex GPT-6.3 Astra medium 独立冷会话核对交付头至当前的三个差异块、任务 2 和 6a 的引用及架构第 17 轮约束。第 16 轮原文未能从对象库取回，本轮直接评审当前内容。

#### 🔴 发现状态

II-TASKS-R15-F1 closed: 整包回归命令覆盖 `./internal/usage`、`./internal/store`、`./internal/scanruntime` 和 `./internal/telemetry`。第 15 轮两条相邻建议已落实，任务表点明独立读者的可见性测试路径，以及取消、失败、重开与库存恢复的检查要求。

#### 🟡 新发现

无。任务 11 的开发与评审勾选对应[代码第 3 轮复评](settlement-integration.md)。实现证据与交付仍须另行核对。

#### 🟢 点名验证

核实仅元数据收尾、部分覆盖、单次结算和已提交计数在两条扫描路径上的要求。CLI 重复调用变异与独立接收循环分开检查。保留双库版本、任务 6a、同规模竞争及严格待定子例要求。

#### 📝 总结

当前任务表及架构的链接、结构、全文空白和差异空白检查均退出 0。CEv1 对当前任务表内容的独立评审与文档检查两项均满足。本轮没有新增产品运行证据。
