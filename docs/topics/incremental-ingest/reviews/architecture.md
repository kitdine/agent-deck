---
status: active
topic: incremental-ingest
subject: architecture.md
---

# architecture.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`II-R1-F1`** · **P1** · 违反“来源删除不撤回用量”全版本规则，且“先撤回再接管”存在静默丢用量反例
  - **位置**：`docs/topics/incremental-ingest/architecture.md:21,27-28,34,40`（联动 `docs/topics/incremental-ingest/requirements.md:17,59`、`docs/topics/incremental-ingest/tasks.md:112`）
  - **风险**：
    1. **语义违背用户决定**：`docs/topics/incremental-ingest/requirements.md:17` 笼统保留“缺失来源既有冻结和撤回规则”，`docs/topics/incremental-ingest/architecture.md:21` 将“撤回”作为 T1 通用接口假设，`docs/topics/incremental-ingest/architecture.md:27` 对两域统一写“移除”而未区分用量域“只冻结不撤回”与会话索引域“移除搜索投影”，容易导致 T2/T3/T8 在文件或数据库会话被删除/移走时撤回已计入用量。
    2. **数据正确性反例（静默清零/丢用量）**：`docs/topics/incremental-ingest/architecture.md:28` 要求“先处理原所有者的安全撤回或替换，再准入接管者”，而 `docs/topics/incremental-ingest/architecture.md:34` 规定单源提交且批回滚后逐源重试。在跨来源接管场景（副本接管、表示切换、遥测/补扫接管）下，若原所有者 A 先在事务 1 中被撤回并提交，而接管者 B 在事务 2 中因 `source_changed`、不可读、取消或进程崩溃失败，系统将落入“A 已撤回、B 未写入”的中间状态，导致已计入用量被静默清零。
  - **依据**：
    - Beads `ad-v0-11-0-contract-assemble` 2026-12-19 真实用户产品决定：已计入用量不因来源记录删除/移走而撤回，对所有客户端生效；来源缺失后保留已计入量，恢复后按原键只计一次；仅另一来源接管排重与原位修订更正不算撤回。
    - `docs/specs/cli-design.md:2157`：“A missing source keeps its committed usage facts through routine scan and explicit rebuild.”
    - 现行用量域 `internal/usage/usage.go:2729-2765`（`retainMissing` 仅置 `changed_at=-1` 保留事实）、会话域 `internal/session/session.go:1481-1535`（`removeMissingGuarded` 删除搜索文档）、遥测接管 `internal/store/telemetry.go:62-75`（`telemetry_jsonl_retracts_otel` 在插入 JSONL 同事务内原子撤回 OTel，绝不先撤后写）。
  - **建议修复**：
    1. 逐处修订 `docs/topics/incremental-ingest/requirements.md:17,59`、`docs/topics/incremental-ingest/architecture.md:21,27-28,40`：明确所有客户端用量域在来源删除/移走时只冻结检查点、永久保留已计入用量，恢复后按原键去重仅计一次；仅会话搜索索引执行缺失文档移除；“撤回”一词严格限定为跨来源接管排重（如 OTel 被本地记录接管）与原位修订更正。
    2. 将 `docs/topics/incremental-ingest/architecture.md:28` 的接管执行规则改为：**接管者写入与原归属排重必须在同一原子事务内完成**（或维持高优先级先写、原冻结贡献仅在新归属按稳定键成功 upsert 后替换），禁止出现先撤回原所有者再提交接管者的两步窗口。
    3. 在 `docs/topics/incremental-ingest/tasks.md:112`（Task 12 `upgrade-parity`）补充“删除/移走来源不撤回用量、恢复后按原键不重计、接管中断不静默清零”的明确验证用例。
  - 处置：OPEN

- **`II-R1-F2`** · **P1** · 面向 T4 的锁、维护防饥饿、回执、取消检查点与新旧版本兼容矩阵约定不完整
  - **位置**：`docs/topics/incremental-ingest/architecture.md:42-48`（联动 `docs/topics/incremental-ingest/tasks.md:98-102`）
  - **风险**：T4（`helper-resident-service`）切换常驻前强依赖 T2 冻结锁、取消、回执与发布契约。当前文本仅做定性概述，缺少以下五项落地契约，T4 实施时会因协议缺口被迫返工或引发维护饥饿、取消失控、新旧混跑失败：
    1. **空闲释放与维护防饥饿机制缺失**：`docs/topics/incremental-ingest/architecture.md:44` 称“维护通过 `AcquireMaintenance` 竞争同一把扫描锁，停止新准入、等待在途退出”，但现行 `AcquireMaintenance` 只做 `store.AcquireScanLock`，根本没有通知 worker 停止新准入的机制；文档既未给出有限 worker 空闲释放时限，也未定义常驻模式下如何阻止连续后继轮无限抢占 `scan.lock` 导致维护饥饿。
    2. **回执生命周期与重复请求契约缺失**：`docs/topics/incremental-ingest/architecture.md:45` 未约定 `scan-receipts.json` 中 App 与 CLI 回执的持久化与恢复差异（崩溃后仅恢复含 CLI 义务的轮次、纯 App 轮标为 cancelled）、同 `RequestID` 重复请求的幂等重放与参数冲突拒绝、以及容量/过期清理上限。
    3. **取消最迟检查点与释放上限缺失**：未定义取消信号最迟在哪个检查点生效（批间、单源读取/解码循环、压缩流/SQLite `busy_timeout` 边界），也未定义从取消到协程全部退出并释放 `scan.lock` 的可测时间上限。
    4. **终态顺序含糊**：`docs/topics/incremental-ingest/architecture.md:45` 仅写“终态可先通知，后继写者必须实际获锁”，未区分单域等待（`ScopeUsage`/`ScopeSession`）与全量等待（`ScopeBoth`）在“域提交 -> 覆盖终结 -> 遥测结算 -> 最终发布 -> 写回执终态 -> 通知订阅者 -> 释放 `scan.lock`”中的严格顺序。
    5. **完全缺失新旧版本兼容矩阵**：未列出 `core_schema`（Go 与 Swift）、`scanruntime.ProtocolVersion`、`receiptJournalVersion`、`servingFormatVersion`/`servingContentVersion` 及 `usage_parser_version` 变化时，新旧 CLI / helper / App / 快照间的保留、重建与拒绝矩阵。
  - **依据**：
    - 版本契约 `docs/topics/v0-11-0-contract/tasks.md:54,71` 与本轮 T4 依赖要求。
    - 现行实现：`internal/scanruntime/scanruntime.go:40-43`（`ProtocolVersion=3`、`defaultIdleTimeout=1s`）、`internal/scanruntime/scanruntime.go:887-925`（`recoverReceipts`）、`internal/scanruntime/scanruntime.go:1719-1765`（`complete` 与 `scopeDone`）、`internal/scanruntime/scanruntime.go:1965-1975`（`AcquireMaintenance`）；`internal/scanruntime/receipts.go:16-20,120-260`；`internal/desktop/serving_cache.go:29-37`；`apps/macos/AgentDeckShared/DesktopWire.swift:1981-2004`。
  - **建议修复**：在 `docs/topics/incremental-ingest/architecture.md:42-48` 补齐上述 5 项具体契约（含维护让锁/停准入信号机制、有限 worker 空闲释放上限、回执表状态机与重放规则、最迟取消检查点与释放上限、单域/全量终态事件序列、新旧版本兼容矩阵表格），并在 `docs/topics/incremental-ingest/tasks.md:98-102`（Task 10 `round-recovery`）对齐对应实现与测试范围。
  - 处置：OPEN

- **`II-R1-F3`** · **P1** · 非文件/数据库来源与 T1 不透明来源键在存储主键及覆盖账本上的契约空白
  - **位置**：`docs/topics/incremental-ingest/architecture.md:18-19,29,38`
  - **风险**：
    1. `docs/topics/incremental-ingest/architecture.md:18-19` 明确“路径仅用于打开和诊断”且“数据库来源也能声明一致快照及修订或删除，禁止以文件长度或最大行号替代”，但现行覆盖账本 `source_domain_checkpoints` 以 `(inventory_id, source_path)` 为主键，并硬性依赖整型 `captured_end >= 0` 和 `committed_end = captured_end` 判定覆盖完成。文档未定义数据库型来源（T3 OpenCode）如何写入 `AcceptInventory` / `CommitSourceCoverage` / `FinishInventory`，实施时会迫使 T3 伪造整型长度（直接违背第 19 行）或推翻 Task 2/6/7 的表结构设计。
    2. `docs/topics/incremental-ingest/architecture.md:38` 仅写“添加可空的来源键、游标证明及分域兼容版本”，未说明在 `usage_source_files(path PRIMARY KEY)` 与 `session_sources(source_path PRIMARY KEY)` 仍以路径为主键的前提下，不透明来源键的唯一性约束、无文件数据库来源的存储键编码、以及跨客户端同名会话如何通过客户端命名空间彻底隔离且在中断恢复后保证游标与已提交内容同代。
  - **依据**：
    - `internal/store/serving_generation.go:75`（`source_domain_checkpoints` DDL）。
    - `internal/store/source_coverage.go:86,208,272`（按 `source_path`、`identity` 及整型 `committed_end = captured_end` 提交与验收覆盖）。
    - `internal/store/migrations.go:42`（`usage_source_files` 主键 `path`）、`internal/store/store.go:80`（`session_sources` 主键 `source_path`）。
  - **建议修复**：在 `docs/topics/incremental-ingest/architecture.md:26-38` 补明两项契约：1）三张来源/覆盖表（`usage_source_files`、`session_sources`、`source_domain_checkpoints`）如何承载 T1 不透明来源键与客户端命名空间（唯一键与旧行迁移映射规则，防止跨客户端冲突与无路径数据库来源碰撞）；2）`AcceptInventory`/`CommitSourceCoverage`/`FinishInventory` 对非文件/数据库快照上界的表示与核验方式（例如透明透传 T1 捕获证明/上界令牌而不伪造字节偏移），以及单域中断重启后如何比对已提交代际与检查点游标。
  - 处置：OPEN

- **`II-R1-F4`** · **P1**（跨文档引用，全文见 [任务记录](tasks.md)）
  - **位置**：`docs/topics/incremental-ingest/architecture.md:38-39`
  - **说明**：核心 schema 升级兼容核对仅提及 `serving_schema.go`，遗漏 Swift 侧 `apps/macos/AgentDeckShared/DesktopWire.swift` 原生上限与兼容表及金标夹具的同步约束，详见 [任务记录](tasks.md) `II-R1-F4`。
  - 处置：OPEN

- **`II-R1-F8`** · **P2** · 普通路径 `SettleTelemetry` 双重调用现状及 `ScopeUsage`/会话失败下的结算归属未澄清
  - **位置**：`docs/topics/incremental-ingest/architecture.md:40`（联动 `docs/topics/incremental-ingest/architecture.md:11`、`docs/topics/incremental-ingest/tasks.md:104-108`）
  - **风险**：`docs/topics/incremental-ingest/architecture.md:40` 称“T2 通过 `telemetry.SettleAndProject` 调用，不嵌套来源写事务”，但现行已就绪普通路径（`executeDiscovered`）在同一轮中会先由 usage 协程直接调用一次 `core.SettleTelemetry`，再由 session 协程通过 `settleAndClassify` -> `telemetry.SettleAndProject` 调用第二次 `core.SettleTelemetry`。若实现时直接删掉 usage 协程内调用，`ScopeUsage` 前台调用者（仅等待 `r.usageDone`）或 session 失败轮次会漏掉遥测结算；若不说明地保留两次调用，则与 I3/A6 重复结算与写者等待的整合边界存在歧义。
  - **依据**：
    - `internal/scanruntime/scanruntime.go:1353`（usage 协程直接调用 `core.SettleTelemetry`）与 `internal/scanruntime/scanruntime.go:1417`（session 协程调用 `r.settleAndClassify` -> `telemetry.SettleAndProject`）。
    - `internal/scanruntime/serving.go:478`（分批路径仅末尾调用一次 `settleAndClassify`）。
    - `internal/telemetry/projection.go:34-63`（`telemetry.SettleAndProject` 内部调用 `core.SettleTelemetry`）。
  - **建议修复**：在 `docs/topics/incremental-ingest/architecture.md:40` 明确普通路径与分批路径的结算触发约定：说明 `executeDiscovered` 下的 `ScopeUsage` 与 session 失败回退是否继续保留 usage 域完成前的结算，以及如何避免正常双域轮次下重复执行两次 `SettleTelemetry`。
  - 处置：OPEN

#### 🟡 建议改进

无

#### 🟢 优点

- **现行代码路径核对准确**：`docs/topics/incremental-ingest/architecture.md:11-13` 关于 `servingSettled`、`executeServingDiscovered`、`servingSourceBatches`（本地日 mtime 或 UTC 日期路径切 64）、四类差异全空 + `PreparedSourcesUnchanged` 折单元数据批、`PlanForCoordinator`/`PlanForCoordinatorWithUnreadablePaths`/`Seal`、`internal/session/reread_plan.go`、`internal/store/source_coverage.go` 分段暂存切头，以及核心 schema 当前为 41（`internal/store/store.go:35-36`）和会话补列位于 `internal/store/store.go:202-285` 的事实陈述均核实属实。
- **T1 职责边界克制**：`docs/topics/incremental-ingest/architecture.md:16-22` 未越界定义客户端日志格式或来源身份解析规则（仅第 4 条“撤回”与存储映射需按 `II-R1-F1`、`II-R1-F3` 收口）。
- **与 I3 的迁移串行顺序清晰**：明确 T2 冻结头后交 I3 串行计算下一版本、无 DDL 不占版本、不嵌套来源写事务。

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

- **`II-R2-F1`** · **P1** · 升级两库 `ServingStorageVersion`（`session_schema`）缺少跨端兼容契约、旧库迁移路径及连带修改边界
  - **位置**：`docs/topics/incremental-ingest/architecture.md:25,97-105`（联动 `docs/topics/incremental-ingest/tasks.md:48-68,118`）
  - **风险**：
    1. `docs/topics/incremental-ingest/architecture.md:25` 决定重建两库 `source_domain_checkpoints` 并“同步升级两库 serving 存储版本、触发器、索引、读写与恢复校验”，这意味着 `store.ServingStorageVersion` 将从 `1` 升至 `2`，Go 发布的每一份 serving 快照头中的 `generation.session_schema` 将变为 `2`。但现行 Swift 校验 `DesktopServingSnapshotV2.validate()` 硬编码 `generation.sessionSchema == 1`，`EmbeddedHelperRunner.swift` 多处做严格等值比对，`DesktopWireTests.swift` 显式断言 `"session_schema": 2` 解码失败，`MenuBarViewModelTests.swift` 有 4 处夹具硬编码 `"session_schema": 1`；若架构未明确 `session_schema` 的跨端上限与兼容规则并同步任务清单，macOS App 将拒收所有真实 serving 快照，且 `AgentDeckSharedTests`、`AgentDeckAppTests` 立即失败。
    2. `docs/topics/incremental-ingest/architecture.md:97-105` 的“新旧组合”矩阵未列出 `ServingStorageVersion` / `session_schema` 一行。Go 侧 `createServingStorage` 当前遇到 `version != ServingStorageVersion` 直接报错且无 `1 -> 2` 迁移分支；`ServingGenerationReader.Read` 仅校验 `sessions.sqlite3` 的 `SessionSchema != ServingStorageVersion`（报普通错误而非 `SchemaAhead`）而不校验 `core` 的 `serving_generation.schema_version`；`serving_cache.go:456` 在 `old.SessionSchema != identity.SessionSchema` 时直接拒绝升级前保留的完整快照（且第 326 行仍硬编码 `40 -> 41` 保护判断）；`backup.go` 硬编码 `sessionSnapshotSchemaVersion = 1` 且 `OpenSessionsReadOnly` 不检查 `serving_generation.schema_version`。单库已升至版本 2、另一库仍在版本 1 的中间态或旧快照保留策略均无契约。
  - **依据**：
    - `internal/store/serving_generation.go:18,69-88,188-206`（`const ServingStorageVersion = 1`、`createServingStorage` 无迁移分支、`ServingGenerationReader.Read` 的 `SessionSchema != ServingStorageVersion` 严格判断）。
    - `internal/desktop/serving_cache.go:326-329,456`（`old.SessionSchema != identity.SessionSchema` 拒绝旧快照；升级保护分支硬编码 `AntigravityProofSchemaVersion`/`AntigravitySchemaVersion`）。
    - `apps/macos/AgentDeckShared/DesktopWire.swift:2066`（硬编码 `generation.sessionSchema == 1`）、`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2933,3026,3040`、`apps/macos/AgentDeckTests/DesktopWireTests.swift:49`（断言 `"session_schema": 2` 抛错）、`apps/macos/AgentDeckTests/EmbeddedHelperRunnerTests.swift:1028`、`apps/macos/AgentDeckAppTests/MenuBarViewModelTests.swift:125,225,554,1205`。
    - `cmd/agentdeck/serving_schema_contract_test.go:21-29`（仅守卫 `maximumSupportedCoreSchema`，未守卫 `ServingStorageVersion`/`sessionSchema`）。
    - `internal/backup/backup.go:590,1103`（`sessionSnapshotSchemaVersion = 1`）与 `internal/store/store.go:149-178`（`OpenSessionsReadOnly` 不检查 `serving_generation.schema_version`）。
  - **建议修复**：
    1. 在 `docs/topics/incremental-ingest/architecture.md:25,97-105` 明确 `ServingStorageVersion`（`session_schema`）从 `1 -> 2` 的双库幂等迁移方式、只读打开与超前版本拒绝规则、单库先升中间态处理、升级前 `session_schema=1` 快照是要求重建还是允许按前驱兼容保留，以及 `backup` 侧 `sessionSnapshotSchemaVersion` 的导出/恢复口径，并在“新旧组合”矩阵增补 `ServingStorageVersion` / `session_schema`（Go 与 Swift 上限及兼容判定）一行。
    2. 在 `docs/topics/incremental-ingest/tasks.md:48-68,118` 同步要求任务 2 与任务 11 更新 `DesktopWire.swift`、`EmbeddedHelperRunner.swift`、`serving_schema_contract_test.go` 及 `apps/macos/AgentDeckAppTests/MenuBarViewModelTests.swift`，并将原生 XCTest 覆盖明确为 `AgentDeckSharedTests` 与 `AgentDeckAppTests`。
  - 处置：OPEN

- **`II-R2-F2`** · **P1** · 改写时的“歧义暂缓 + 不推进游标 + 整源回滚”缺少判定边界与收敛条件，会导致永久少计与无限全量重试
  - **位置**：`docs/topics/incremental-ingest/architecture.md:58`（联动 `docs/topics/incremental-ingest/tasks.md:82,124`）
  - **风险**：
    1. **删行/截短后再追加的永久少计反例**：`docs/topics/incremental-ingest/architecture.md:58` 规定“重写同时有缺项和无法排除换键的新增项时，保留原量、暂缓歧义项，不推进该来源游标，记录部分覆盖并定向重试”，但通篇未定义哪些新增记录属于“可排除换键的独立新记录”、哪些属于“无法排除换键的歧义项”（且同段否定了仅凭时间、同额、同会话或累计散列变化判断）。在实际会发生的“文件删去一条旧记录或截短末尾后，同一会话继续追加新轮次 `K3, K4...`”场景下，重读必然同时观测到旧键缺失与新键新增；若无法将 `K3, K4...` 判定为独立新增，这些真实用量会被一直暂缓且游标永不推进，造成永久少计。
    2. **无收敛退出条件导致死循环重读与永久 `partial`**：即便确属无证据的换键改写，源文件与数据库在重试期间不会自动产生新证据；“不推进游标 + 定向重试”会让后续每一轮扫描都从偏移 0 重读整份文件并重复失败，来源覆盖永久维持 `partial`（持续告警并阻断零值就绪），同时破坏 A5 稳态零变化读量与耗时门槛。
    3. **同段内处理粒度自相矛盾**：前句要求“保留原量、暂缓歧义项”（局部暂缓），紧接后句又规定“证据不足时整源回滚”（整源事务回滚），二者互斥；若整源回滚，连同一来源中已确定的缺项脱离与独立新记录也无法落盘。
  - **依据**：
    - `docs/topics/incremental-ingest/architecture.md:58`（第 3–5 句）。
    - `internal/usage/usage.go:1640-1672`（删行、截短或同大小改写均置 `sourceMutated=true` 并回退 `cursor=0` 全量重读）。
  - **建议修复**：
    1. 在 `docs/topics/incremental-ingest/architecture.md:58` 明确“独立新增项”与“换键歧义项”的确定性边界：由稳定客户端原生标识生成记录键且适配器未声明可漂移的新记录（如不同 `message.id`、独立 `codex:response:` 摘要或逻辑主键），在改写场景下作为独立新记录正常入账、缺项正常 `detached` 并推进游标；仅对键可能因改写漂移的记录族（如含可变累计值的 Codex 旧式散列键）或适配器显式声明缺证映射的记录进入歧义处理。
    2. 为无证据换键歧义定义**绑定物理代际与解析修订的隔离/记住终态**（同 T1 记住失败语义：记录受控诊断、维持覆盖 `partial`，在同一物理代际与修订下不再每轮盲目重读，直至来源变化、新证据入库或修订升级时再重判），并明确区分“歧义项局部隔离”与“非法/循环/跨端/冲突更正映射时的整源回滚”。
    3. 在 `docs/topics/incremental-ingest/tasks.md:82,124` 同步验证“删行/截短后继续追加不永久少计”与“无证据换键不引发无限重读”。
  - 处置：OPEN

- **`II-R2-F3`** · **P2** · 普通轮单次结算在 `ErrTelemetrySourceIdentityPending` 路径下会跳过可证 OTel 撤回并丢失会话域待定错误
  - **位置**：`docs/topics/incremental-ingest/architecture.md:69`（联动 `docs/topics/incremental-ingest/tasks.md:118`）
  - **风险**：现行普通轮 `executeDiscovered` 中，当 `finishUsageInventory` 因旧 Codex 来源缺线程身份返回 `store.ErrTelemetrySourceIdentityPending` 时，usage 协程直接 `r.failUsage` 返回，跳过随后的 `core.SettleTelemetry`；此前依赖 session 协程调用 `settleAndClassify` → `telemetry.SettleAndProject` 再执行一次 `core.SettleTelemetry`，完成“对已有 JSONL 证据的线程提交可证 OTel 撤回、投影撤回结果、分类可读会话，并返回 `ErrTelemetrySourceIdentityPending` 以阻止推进 `watch.fingerprint.session`”。按 `docs/topics/incremental-ingest/architecture.md:69` 改为“usage 唯一结算 + session 仅投影”且“usage 提前失败时会话仅投影已确认结果”后，若 `ErrTelemetrySourceIdentityPending` 仍被当作 usage 提前失败跳过结算，本轮既不再提交可证 OTel 撤回，又会让 session 仅读旧投影而误报 `completed` 并推进 `watch.fingerprint.session`，破坏与分批路径及 I3 语义的一致性。
  - **依据**：
    - `internal/scanruntime/scanruntime.go:1349-1357,1417-1426`（`finishUsageInventory` 返回错误即早退跳过 `core.SettleTelemetry`；session 依据 `settleAndClassify` 错误决定是否推进 `watch.fingerprint.session`）。
    - `internal/scanruntime/serving.go:79-91,516-548`（`finishUsageInventory` 返回 `ErrTelemetrySourceIdentityPending`；分批路径在 `err == nil || errors.Is(err, store.ErrTelemetrySourceIdentityPending)` 时仍执行 `settleAndClassify`）。
    - `internal/store/telemetry.go:435-439,533` 与 `internal/scanruntime/source_identity_test.go:44-82`（身份待定时仍须提交并投影可证撤回、分类可读会话并传播 `ErrTelemetrySourceIdentityPending`）。
  - **建议修复**：在 `docs/topics/incremental-ingest/architecture.md:69` 明确区分 `ErrTelemetrySourceIdentityPending` 与硬失败：普通轮中 `finishUsageInventory` 返回 `ErrTelemetrySourceIdentityPending` 且核心库可用时，usage 在置 `usageDone` 前仍须执行唯一一次只提交可证撤回的 `core.SettleTelemetry`，并保存该待定终态后再以待定错误结束 usage；session 等待 `usageDone` 后投影本次撤回结果、执行 `sessionorigin.Reconcile`，并沿用该 `ErrTelemetrySourceIdentityPending` 终态（不推进 `watch.fingerprint.session`）。在 `docs/topics/incremental-ingest/tasks.md:118` 补测该普通轮路径。
  - 处置：OPEN

- **`II-R2-F4`** · **P2** · 取消的 2 秒释放上限与 `finishDomainInventory` 及非保留写路径的 5 秒 `busy_timeout` 冲突
  - **位置**：`docs/topics/incremental-ingest/architecture.md:86`（联动 `docs/topics/incremental-ingest/tasks.md:38,106,109`）
  - **风险**：`docs/topics/incremental-ingest/architecture.md:86` 要求“SQLite 等锁分片至多 100 ms，遵守原总预算并恢复连接超时……正常可中断 I/O 从取消到释放不超过 2 秒；注入持续锁竞争、背压和压缩读验证”。但现行代码仅对 `beginSourcePublication`、`beginSessionPublicationOnConn` 和 `beginReservedWrite` 实现了 10 ms 可取消轮询；扫描轮内的其余写操作（`store/source_coverage.go` 的 `AcceptInventory`/`stageInventory`/`switchCoverageHead`/`abandonInventories`/`reclaimSupersededInventories` 与非 `complete` 状态的 `FinishInventory`，以及 `store/source_failures.go` 的 `SaveSourceFailures`/`MarkInventorySourceFailures`）均直接在 `busy_timeout(5000)` 连接上执行，持续锁竞争下单次即可阻塞 5 秒不响应取消。此外，取消收尾调用的 `finishDomainInventory`（`internal/scanruntime/serving.go:39-49`）为 `core` 与 `sessions` 分别新建 2 秒 `context.Background()` 并调用未分片的 `FinishInventory(..., "paused")`，持续锁竞争下串行收尾可达 4–10 秒，无法满足 2 秒上限；而 `tasks.md:106` 未列入 `store/source_coverage.go`、`store/source_failures.go` 与 `store/perf_tx.go`，实施者无权修改这些阻塞点。
  - **依据**：
    - `internal/store/store.go:44`（`writablePragmas = "_pragma=busy_timeout(5000)..."`）与 `internal/store/perf_tx.go:23-68`（`openWritableSQL`/`openStoreSQL` 连接工厂）。
    - `internal/store/source_coverage.go:77-98,134-174,257-325`（仅 `state == "complete"` 走 `beginReservedWrite`，其余均走裸 `DB.BeginTx`/`ExecContext`）。
    - `internal/store/source_failures.go:53,80`（裸 `SetSetting`/`ExecContext`）。
    - `internal/scanruntime/serving.go:39-49,483-485`（`finishDomainInventory` 独立 2 秒 `context.Background()` 并对两库串行调用）。
  - **建议修复**：
    1. 在 `docs/topics/incremental-ingest/architecture.md:86` 明确扫描轮内所有 SQLite 写路径（含清单暂存、切换、暂停收尾与失败保存）均使用 ≤ 100 ms 可取消等锁分片，并规定取消后的 `paused` 清单收尾共享剩余的 2 秒取消预算（超时即放弃写 `paused`，由下轮 `AbandonScanInventories` 按既有恢复协议接管）。
    2. 在 `docs/topics/incremental-ingest/tasks.md:106`（任务 10）补齐 `store/source_coverage.go`、`store/source_failures.go` 及/或 `store/perf_tx.go` 文件范围。
  - 处置：OPEN

#### 🟡 建议改进

无

#### 🟢 优点

- **维护防饥饿协议与 T4 草稿完全对齐且无反向死锁**：`docs/topics/incremental-ingest/architecture.md:74-80` 设计的“物理根维护意向锁 + 扫描准入独立 FD 非阻塞试取 + 持扫描锁者绝不反向阻塞等待意向锁 + 100 ms 探测并跳过空闲期”协议，核对相邻草稿 `helper-resident-service/architecture.md:51` 后口径完全一致，能避免连续刷新压测下的维护饥饿与交叉死锁。
- **回执生命周期与现有实现核对精准**：`docs/topics/incremental-ingest/architecture.md:82-86` 中 15 分钟过期、256 活跃/256 过期墓碑上限、参数冲突拒绝、仅恢复未完成 CLI 义务、纯 App 轮标取消及 `installedReceiptError` 保留实际落盘状态的约定，与 `internal/scanruntime/receipts.go:16-35,120-260` 和 `internal/scanruntime/scanruntime.go:680-750,880-937` 完全一致。
- **跨来源原子接管与 T8/T3/I3 边界清晰**：`docs/topics/incremental-ingest/architecture.md:45,60-65` 消除了上轮“先撤后写”的静默清零窗口，明确接管者 B 先验证再与旧归属 A 排重在同一核心事务内完成；串行迁移（T1 → T2 → T8 两表 → I3 索引）及 I3 独占 `store/telemetry.go` 边界与相邻草稿一致。
- **与 T1 差异显式透明**：`docs/topics/incremental-ingest/architecture.md:33-37` 诚实列明与 T1 草稿 `f3d69259` 的三处差异，未隐式假定未落地的 T1 接口。

#### 📝 总结

- **评审者与方法**：独立冷上下文复评 Worker（只读），Antigravity `Gemini Neon (XHigh)`。逐条复核第 1 轮发现 `II-R1-F1`–`II-R1-F4`、`II-R1-F8`，对新增保留/更正映射/歧义暂缓、逻辑覆盖令牌、维护意向锁与取消预算、普通轮单次结算逐项做数据正确性与崩溃/并发反例分析，并与现行源码及 T1/T3/T4/T8/I3 相邻草稿交叉核对接口。
- **Reviewed state**：
  - 分支：`t3/incremental-ingest-design`
  - 基线 HEAD：`24b081e1ee789595abe661b077a5c3151a28bf27`
  - `docs/topics/incremental-ingest/requirements.md`：`1a78d3b35da933310a200c37708984d3b50e947a`
  - `docs/topics/incremental-ingest/architecture.md`：`46e93f207ba591cdc400d64ec35719671e52cd1b`
  - `docs/topics/incremental-ingest/tasks.md`：`e330699f26457ffac8af1913824576b728bd89b0`
- **证据命令与退出码**（全部只读）：
  1. `git hash-object` 三文档核对 + `python3 scripts/check-docs.py`（退出码 `0`）+ `git show --stat e385e969 bff3569f` — 退出码 `0`。
  2. 全仓检索 `ServingStorageVersion` / `session_schema` / `sessionSchema` / `compatibleCoreSchema` / `maximumSupportedCoreSchema` / `beginReservedWrite` / `busy_timeout` / `ErrTelemetrySourceIdentityPending` — 退出码 `0`。
  3. 逐文件精读 `internal/store/{store,migrations,serving_generation,source_coverage,source_failures,telemetry,perf_tx}.go`、`internal/usage/{usage,source_pipeline,cold_publish,codex_response_ledger,ingestion_statements,publication_lock}.go`、`internal/session/{source_pipeline,reread_plan}.go`、`internal/ingest/{rollout,pipeline}.go`、`internal/scanruntime/{scanruntime,serving,receipts,source_identity_test,serving_telemetry_coverage_test}.go`、`internal/telemetry/projection.go`、`internal/desktop/{serving_schema,serving_cache}.go`、`internal/backup/backup.go`、`apps/macos/AgentDeckShared/{DesktopWire,EmbeddedHelperRunner}.swift`、`apps/macos/AgentDeckTests/DesktopWireTests.swift`、`apps/macos/AgentDeckAppTests/MenuBarViewModelTests.swift` 及 T1/T3/T4/T8/I3 相邻架构草稿 — 退出码 `0`。
- **需 T1 修订配合的接口点**：
  1. T1 须将 D2 收敛为全端永久保留，消除与 T2 任务 6 的写入口重复实现（T1 负责 `sourceid.Detached`、键稳定规则与黑盒契约测试）。
  2. T1 须为各适配器声明记录键稳定性/可漂移属性及有证据异键映射钩子，并与 T2 修订后的歧义边界及代际隔离终态在 `adaptertest` 中对齐。
  3. T1 须在适配器接口中补齐非文件来源的覆盖上界令牌生成与校验、会话逻辑游标持久化契约、提交前容器代际复验、跨源依赖枚举与可取消读取接口。
- **未覆盖范围**：按验证预算未运行任何 Go/Swift 测试套件，未重做性能基线测量，未访问真实 `~/.agentdeck` 或真实客户端目录。

#### 上轮发现处置

- **`II-R1-F1`** · **CLOSED**：`docs/topics/incremental-ingest/architecture.md:45,56-62` 已落地全端永久保留、区分用量脱离与会话搜索移除，并将跨来源接管改为“先验证接管者 B，再在同一核心事务内完成换主/排重”，消除了上轮先撤后写的静默清零窗口。新引入的改写歧义暂缓边界与收敛缺陷另记为 `II-R2-F2`。
- **`II-R1-F2`** · **CLOSED**：`docs/topics/incremental-ingest/architecture.md:72-107` 已补齐 T4 所需的维护意向锁防饥饿、1 秒空闲/2 秒释放上限、回执状态机与容量过期、取消检查点与 2 秒上限、三 Scope 完成顺序及 5 项新旧版本兼容矩阵。新增协议暴露的两项具体缺口（`ServingStorageVersion` 矩阵遗漏与非保留 SQLite 写路径/取消收尾的 5 秒 `busy_timeout` 阻塞）另记为 `II-R2-F1`、`II-R2-F4`。
- **`II-R1-F3`** · **CLOSED**：`docs/topics/incremental-ingest/architecture.md:15-31` 已定义三表沿用 `sourceid.Key.Stored`、会话逻辑游标独立表、`source_domain_checkpoints` 的 `bound_kind`/`captured_token`/`committed_token` 重建与 CHECK 约束、非文件 `-1` 哨值隔离及同代发布核验。因方案新决定升级两库 `ServingStorageVersion` 导致的跨端与旧库契约空白另记为 `II-R2-F1`。
- **`II-R1-F4`** · **CLOSED**：`docs/topics/incremental-ingest/architecture.md:65` 已补充核心 schema 升级同步 Go 上限、`serving_schema.go`、Swift `DesktopWire.swift` 上限与兼容表、跨端契约、v1 金标与旧库测试的约束，并与 [任务记录](tasks.md) 任务 2、11 对齐。因升级 `ServingStorageVersion` 引入的 `session_schema` 联动缺口另记为 `II-R2-F1`。
- **`II-R1-F8`** · **CLOSED**：`docs/topics/incremental-ingest/architecture.md:67-69` 已澄清普通轮 `executeDiscovered` 现行重复调用现状，改为 usage 在 `usageDone` 前唯一结算并保存轮内结果，保障 `ScopeUsage` 提前返回与会话失败时仍结算、正常双域与分批路径均仅结算一次。拆开后在 `ErrTelemetrySourceIdentityPending` 路径下暴露的回归缺口另记为 `II-R2-F3`。

## Round 3 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`II-R3-F1` · P1 · 双库升级断点对旧会话写者没有可实施的准入约定。**
  - 位置：`docs/topics/incremental-ingest/architecture.md:84-85`、`:132`；联动 `docs/topics/incremental-ingest/tasks.md:50`、`:135`。
  - 风险：core 已提交 v2、会话还在 v1 时崩溃，维护锁随进程退出释放。旧客户端重新启动，旧 core 拒绝超前，但旧 worker 仍打开会话库，并可以写该域清单。上轮要求的混版拒写无法由新读者的成对版本检查兑现。反向断点也要核对仍处 v1 的 core 写入口。
  - 依据：`internal/scanruntime/scanruntime.go:1144-1157` 独立打开会话库，`:1195-1199` 在任一域打开失败时仍可进入普通轮，`:1212-1220` 对成功打开的会话库执行废弃清单。`internal/store/store.go:57-108` 的旧会话打开只检查自己的库，部分初始化在末尾 serving 版本检查之前。`docs/specs/cli-design.md:4193-4197` 已明确 core 超前无法保护独立会话库。新候选的预排空与下次补迁移之间缺少准入保证。
  - 建议修复：明确现有安装与维护交接中，谁在单库提交到恢复完毕期间隔离旧入口，以及独立旧 CLI 不受该交接控制时的支持边界和恢复行为。任务 2 注入第一库提交后退出，分别启动可达旧 App/helper/CLI 入口核对拒写或获批的安全退路，再由新进程补齐。两库同为 v2 前拒绝发布。
  - 处置：OPEN

- **`II-R3-F3` · P1 · 缺证候选缺少可复用的身份、存储和重判接口。**
  - 位置：`docs/topics/incremental-ingest/architecture.md:36`、`:67-72`；联动 `docs/topics/incremental-ingest/tasks.md:99`、`:141`。
  - 风险：旧键 A、B 缺席，新键 X、Y 均可能与其中任一个重叠时，没有合法的单个 old_key 可以给候选占位。沿用 T1 更正表键会碰撞、覆盖某条待核或要求尚未证明的配对。T2 已允许提交续读游标，候选一旦没被完整持久化，下轮同代跳读、新证明只重判指定键的路径可能永久漏计。后续加读一个稳定键也不能用来消除与它无关的待核。
  - 依据：`docs/topics/versioned-client-adapters/architecture.md:153-180` 没有记录族稳定性及三态证明接口，`:349-351` 和 `docs/topics/versioned-client-adapters/tasks.md:129-131` 要求整源暂停且保留旧游标；`docs/topics/versioned-client-adapters/architecture.md:368` 的映射以 `(client, old_key)` 唯一，并把待核作为状态。T2 `:70-71` 则要求逐项持久化、游标同事务推进、新证明重判后逐项清除。双方未定候选的无配对身份、查询及清除条件。旧式真实记录可共用会话、回合和时间，不能拿它们当排他键。
  - 建议修复：T1 在 `:156`、`:168-180`、`:349` 补记录族与三态证据输出，明确已保留旧键、独立新增和换键证据的边界。T1 在 `:350-351`、`:368` 及任务 5 对齐逐项提交，约定使用现有证据表或同迁移内的表示，为未配对候选定义独立于 old_key 的最小标识、输入与证据代、定向查询、单项消歧和提交条件。T2 在本文件 `:67-72` 对齐失败记忆与恢复，在任务 6、12 用两旧两新重叠、仅新增一个无关稳定键和重启后仅补一项证明验收。保持同代待核终态、无证明不猜数。
  - 处置：OPEN

- **`II-R3-F4` · P1 · T8 依赖放行未纳入今日优先，重放选择还会漏掉仅有未决证据的会话。**
  - 位置：`docs/topics/incremental-ingest/architecture.md:42-43`、`:61`；联动 `docs/topics/incremental-ingest/tasks.md:93`、`:99`、`:111`、`:117`。
  - 风险：今天新发现的伴随文件与历史普通日志属于同一会话，普通日志仍未验证或不可读。仅把依赖加进并集并按日期切批，允许今天的伴随项先入账并发布，随后才发现普通助手已计同笔用量。仅按存在 `.record` 的会话选择也会漏掉已经移走伴随文件、但仍有未决证据的会话。
  - 依据：`docs/topics/incremental-ingest/architecture.md:42-43` 的通用闭包没有明确消费 T8 提供的组内前置放行状态，`:61` 声称支持 W1–W5 却把升级选择限定于存在 `.record`。受核对的 `docs/topics/claude-compact-usage/architecture.md:130-133`、`:197-201` 要求首次发现或相关未决项在切批前纳入，普通依赖先过门，失败不推进就绪与游标，恢复有定向待办。
  - 建议修复：任务 5 与 8 明确消费 T8 提供的依赖集合和逐项可提交状态，今日优先只能从当前已放行的批次选取，冷写、普通和 serving 共用放行条件；任务 6 保持原子入账。以首次发现伴随、历史依赖不可读或取消、只剩未决状态三例对口验证。具体 Claude 配对仍由 T8 决定。
  - 处置：OPEN

- **`II-R3-F2` · P2 · 备份段改写了空目录和可选会话库契约。**
  - 位置：`docs/topics/incremental-ingest/architecture.md:86`；联动 `docs/topics/incremental-ingest/tasks.md:50`。
  - 风险：原文写「通过组合校验后才替换，失败保留原两库」及「无会话备份按原规则新建 v2 会话库」。按字面实现会新增覆盖非空状态根的能力，并在恢复未携带会话库时提前创建库。对含会话备份还需比对归档中实际两库 serving 版，只有成对校验后才可把暂存结果安装到目标。
  - 依据：`docs/specs/cli-design.md:4178-4191` 只接受不存在或空的目标，失败仅清理本次材料，缺会话库保持 absent。`internal/backup/backup.go:604-621` 分别验证数据库后预留空目标，`:775` 后仅对归档包含的会话库处理；`:1019-1022` 现有 core 清单值是 core_schema，不能据此认为 core serving 版本已被配对检查。
  - 建议修复：沿用现有恢复入口及目标边界。明确成对导出与暂存迁移时如何从两库实值检查 v1/v2、拒绝半迁移和伪报，说明无会话归档的恢复结果仍无会话库，首次需要会话写入才初始化 v2。验证非空目标保持前态、`--include-sessions` 与不携带会话两条路径，以及暂存失败清理。
  - 处置：OPEN

#### 🟡 建议改进

无另外发现。[任务记录](tasks.md) 的 `II-R3-F5` 是原生三目标验证缺口。

#### 🟢 优点

- byte 检查点当前确实两列 `NOT NULL`，并用整数端点相等判定覆盖。证据为 `internal/store/serving_generation.go:70-86`、`internal/store/source_coverage.go:208` 和 `:272`、`:348`。T1 `docs/topics/versioned-client-adapters/architecture.md:269-272` 的 logical 行确实要求 NULL，且现有 Go reader 只对会话检查当前 serving 版。按指定设计，两库都须升级；仅升 core 或以零占位无法保护旧会话写路。
- 独立项、脱离、待核和读取游标同事务，以及同一证据代不自动重读，把解析进度与计量完整性分开。其余路径保持原键恢复只计一次、失配不发布和换主原子。非法映射整源回滚是硬错误，固定代应从事务外存失败结果；可证的缺项、追加与更正在当轮终结，缺证只达到运行上的待核终态，A1 仍未完成。
- 冻结证据只支持当前样本有限结论：2,305 个 Codex 完整前缀匹配（3 个变长），4,918 个 Claude 尾锚匹配（1 个变长），38,875 个活跃 Claude 已计旧键可找回。R2 的 `keys.sql:2` 统计的是按会话、回合和时间分组的旧式 Codex 已计行，多个键并未表明旧项消失加新项出现。265 组、2,849 条不能据此认作漂移，也不能据此逐笔确立独立执行。该静态样本未显示 A1 会被此类歧义触发，但不是 v0.10.0 到候选的重放，不能认证追加部分、版本改键或传递依赖后的候选表现。无相反证据时采用最小逐项隔离，A1 用真实候选标明触发项、已证项与未决项；无需为不可判定的输入引入自动补算。
- 取消按单个绝对截止共享，两个库的 paused 写总预算至 +1.5 秒。下轮只废弃未终结清单并复证，已提交事实按幂等键重用。T4 的只读子进程 2 秒请求终止、5 秒回收和 App 25 秒排空独立，未被借来延长扫描。

#### 📝 总结

- 评审者与方法：T3 Code 的 Codex harness 全新冷会话，`gpt-6.2-sol`（`xhigh`），与作者同 harness、不同模型（作者为 `gpt-6.3-astra`）。只读核对候选、上轮正式记录、基线源码及相邻接口。
- Reviewed state：基线 `24b081e1ee789595abe661b077a5c3151a28bf27`。`requirements.md` 为 `1a78d3b35da933310a200c37708984d3b50e947a`，`architecture.md` 为 `3fff2a1a7e23efb80f1b45a256756896c57611cc`，`tasks.md` 为 `0fdc92468c8893b73ff40ea054b65ec50adcf2c3`。
- 证据命令：在指定工作树执行 `git hash-object docs/topics/incremental-ingest/{requirements,architecture,tasks}.md`、`git rev-parse HEAD`、`git branch --show-current`，退出码均为 0。`python3 scripts/check-docs.py` 退出 0，仅验证现有仓库文档结构。
- 未覆盖范围：Go、Swift 与原生 XCTest、实际双库迁移及混版部署、双库锁竞争计时、语料重放与性能复测均未执行。未访问真实状态或客户端目录，未写仓库、Beads 或 CEv1。
- T1 对照 `architecture.md` blob 为 `735ac8718cbc1766b040a3aeaa4230997803b202`，`tasks.md` 为 `477dc479098b781cebc319287b729442c14e3635`。逻辑令牌、捕获、复验、关闭及写入口分工已有可用边界（T1 架构 `:246-272`、`:397-407`）。记录族证据、未配对候选寻址与逐项契约须按 `II-R3-F3` 同步。
- 私有 serving 版本矩阵已给出新版仅消费 v2、旧版拒读 v2。Widget 的公开快照仍为 v1，现有读者只识别其公开格式（`apps/macos/AgentDeckShared/AppGroupSnapshotStore.swift:4-20`、`apps/macos/AgentDeckWidget/WidgetSnapshot.swift:252-269`）。因此旧宿主和新宿主发布的合法公开 v1 都应能被新旧 Widget 读取，宿主在交接前核验私有代际，再按整批发布。混版或半迁移期间只允许保留仍可用的既有批次或显示不可用。此矩阵没有原生运行证据。
- 第一轮已关闭的用户范围、全端保留和事务接管、非文件键与两域归属、结算次数和性能门槛没有被撤销。本轮只要求兑现现有边界与验证。

#### 上轮发现处置

- **`II-R2-F1` · OPEN。** `docs/topics/incremental-ingest/architecture.md:80-87`、`:131-132` 已补版本矩阵、双库事务、Go/Swift 同步及超前拒读，但旧写者可在 core 迁移后的断点进入 v1 会话库。备份恢复边界有实质偏离。见 `II-R3-F1`、`II-R3-F2`。
- **`II-R2-F2` · OPEN。** `docs/topics/incremental-ingest/architecture.md:67-72` 已消除同代无限全读并把正常待核与非法映射分开。逐项安全推进仍缺可持久化的候选身份和 T1 三态证据接线。见 `II-R3-F3`。
- **`II-R2-F3` · CLOSED。** `docs/topics/incremental-ingest/architecture.md:91-95` 规定身份待定仍结算一次、推送已提交结果再唤醒会话，会话投影、分类并携同一错误，不推进指纹。与 `internal/scanruntime/serving.go:77-92`、`:539-546`、`internal/store/telemetry.go:435-438`、`:527-535` 的现状对照成立，任务 11 指定待定、已证更正、会话归类和指纹断言。
- **`II-R2-F4` · CLOSED。** `docs/topics/incremental-ingest/architecture.md:113-117` 逐类纳入暂存、头切换、回收、失败记录和非 complete 收尾，并从物理连接开始分片、共用取消截止、恢复连接配置。弥补 `internal/scanruntime/serving.go:46-55` 的独立 2 秒收尾及 `internal/store/store.go:44` 的 5 秒等待。任务 10 加入修改范围及双库、trace 开关、回收和释放的验证。

## Round 4 — 2026-12-19

### 📋 文档评审

📊 综合评分：7.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`II-R3-F1` · P1 · 同路径 cask 升级成功不能证明旧写者已经退出。** 关联 `II-R2-F1`。
  - 位置：`docs/topics/incremental-ingest/architecture.md:78-81`、`docs/topics/incremental-ingest/architecture.md:102-104`，联动 `docs/topics/incremental-ingest/tasks.md:50-52`。
  - 真实场景：已安装的 helper 正在运行 `watch --domains usage`。Homebrew 替换同一位置的 App 与 helper 后，新 helper 用原路径、原渠道登记。仓库真实 Homebrew 回归用例要求升级成功、旧进程仍活着、收据未变，且没有 `owner_running`。这是受管渠道自身的升级路径，无须用户另存旧 CLI 或指定自定义根。
  - 依据：`packaging/homebrew/agentdeck-app.rb.tmpl:54-63`、`packaging/homebrew/agentdeck-app.rb.tmpl:83-96` 保留收据、退出 App，以同一路径登记。`internal/installation/install.go:394-400`、`internal/installation/install.go:466-490` 明确在独占锁忙、同一有效路径与渠道、无 Source 的 cask 登记中返回成功且 `Unchanged=true`。`scripts/test-cask-real-brew.sh:226-270` 覆盖该组合。`internal/installation/installation.go:69-88` 按路径核验，`internal/platform/state_ownership.go:98-125` 保护访问使用共享锁。`cmd/agentdeck/main.go:3614-3626` 缓存核心连接，`internal/watch/watch.go:75-113` 仅在发现变化后进入扫描锁，`cmd/agentdeck/main.go:3780-3799` 在批后释放。单次取得扫描锁也不能证明旧进程已退出。
  - 风险：按第 81 行把登记成功当作排空凭证，新版可能在旧写者仍有连接且可再次进入期间先迁移核心库。若在两库之间退出，旧写路仍有机会操作 v1 会话域，旧连接也不能靠重新打开核心时的版本检查保护。独立打开和单域写入见 `internal/scanruntime/scanruntime.go:1140-1157`、`internal/scanruntime/scanruntime.go:1195-1219` 和 `internal/store/store.go:57-108`。真实升级用例证明的是进程共存，本轮没有实际造成混版写入。
  - 建议修复：保留现行 cask 幂等登记和失败恢复语义。明确受保护根首次迁移前由哪个新版入口独立确认旧持有者已退出、怎样防止重新准入，以及无法确认时如何在写第一库前返回忙、之后安全续迁。若采用现有独占归属锁，写明它与本进程共享锁、扫描锁的获取顺序及负责文件。任务 2 增加同路径登记返回 unchanged 且旧 watch 仍存活的夹具，核对排空前两库未变，排空后注入第一库提交即退出并续迁。保留另存旧 CLI、自定义根及配套备份分支。
  - 处置：OPEN

#### 🟡 建议改进

无独立新增发现。T1 与 T3 尚待明确的接口列在总结，供装配核对。

#### 🟢 优点

- `docs/topics/incremental-ingest/architecture.md:19-25`、`docs/topics/incremental-ingest/architecture.md:58-66` 已与 `docs/topics/versioned-client-adapters/architecture.md:162-164`、`docs/topics/versioned-client-adapters/architecture.md:284-288`、`docs/topics/versioned-client-adapters/architecture.md:364-368`、`docs/topics/versioned-client-adapters/architecture.md:389` 对齐。会话逻辑游标独立落表，逐笔归属复用 T1 更正证据。缺证保留旧量与 partial，已证独立项和读取上界一起提交，迟到证明只重判相关项。失败读取、取消和非法映射保持原提交。未发现仍要求自建第二份映射、给文件行添逻辑游标列或因局部语义缺证冻结整源的引用。
- `docs/topics/incremental-ingest/architecture.md:38-48` 将未知归属、未决证据、历史普通来源提交放在伴随项入账和发布之前，符合 `docs/topics/claude-compact-usage/architecture.md:130-135`、`docs/topics/claude-compact-usage/architecture.md:147`。今日优先不再越过依赖。
- `docs/topics/incremental-ingest/architecture.md:70-84`、`docs/topics/incremental-ingest/architecture.md:88-94` 区分核心编号、两库 serving 版与公开格式，保留 I3 按实际索引决定是否占号、待定仍做一次已证结算与会话投影的分工。对照 `docs/topics/telemetry-settlement-contention/tasks.md:42-44`、`docs/topics/telemetry-settlement-contention/architecture.md:19-28`。

#### 📝 总结

- 评审者与方法：Codex 同 harness 全新冷会话，`gpt-6.3-astra`（`xhigh`），与修复者 `gpt-6.2-sol` 不同模型。只读复查前三轮处置链、候选契约、相邻专题、安装和数据库代码、真实升级用例及冻结计数方法。受管升级排空仍无可依赖的准入证明。
- Reviewed state：分支 `t3/incremental-ingest-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`architecture.md` blob `176a6fbfeee89fbb895403f9ffd7d303f35c5645`，联读 `tasks.md` blob `e7f7550da7f27aaccf1b8d88c75021da2d00e1e0`。`requirements.md` 仅核对 blob `1a78d3b35da933310a200c37708984d3b50e947a` 不变。
- 证据命令：`git branch --show-current`、`git rev-parse HEAD`、`git hash-object docs/topics/incremental-ingest/{requirements,architecture,tasks}.md`、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。专题未跟踪，最后一项不覆盖专题新文件。文档检查调用的 `make check-whitespace` 包含未跟踪文件，结构通过不代表语义通过。
- 样本核对：对冻结快照 `20261210T042849` 的核心库及 WAL 同份私有副本执行 `sqlite3 -readonly` 聚合，退出 0。按来源路径族、`changed_at>=0`、同端同路径关联、唯一事件键和偏移小于游标核计，Codex 2,305 个活跃来源、146,314 个不同旧键，Claude 4,918 个活跃来源、38,875 个不同旧键，偏移均在各自已读范围。另排除两端已标缺失 196、1,117 个及其他来源 120 个。副本已清理。
- 证据边界：核查的计数程序只对 Claude 直接构造会话内旧键缺席与新键集合，键形符合 `internal/usage/usage.go:2415-2439`，未复验 Token 合法性。Codex 的分组容器未填入差集，其零值本身无证明力。能支持有限结论的是记录的 2,305 个解码前缀摘要全部一致，加上独立核对的旧键偏移均在界内。摘要定义见 `internal/ingest/rollout.go:258-264`。在旧解析口径下未见可证的两旧缺席同时两新出现。3 个追加后缀、跨版本换键及历史改写频率均不能由此排除。带状态克隆报告过路径重定位不完整，不作 A1 或 A5 通过证据。
- T1 对照 blob 为 `7c00e22b340ccba54bc3fa023e49dd9a0aa48016`、`685b429e18b5ed0e141126beb5a51889ce4c9568`。由 T1 统一 `docs/topics/versioned-client-adapters/tasks.md:136-138` 的冲突游标表述，并明确多个待核项关联同一旧键时如何读回、按单项和证据代条件清除。T2 已采用 T1 架构提供的候选身份和读写语义。
- T3 对照架构 blob `a0b05e71107df014eeae7dcabc3a74653ce99b4c`。`docs/topics/incremental-ingest/architecture.md:23-31`、`docs/topics/incremental-ingest/architecture.md:52-54` 覆盖核心库空观测、全历史读回、首批原子转换、失败恢复和后续 WAL 不纳入本轮。单成员覆盖条件与首次登记条件分属两个对象。T2 仅概述首批准入复核与下轮处理，装配时应与 T3 确认 `docs/topics/opencode-support/architecture.md:87-97` 的捕获登记版本及轮次条件、`docs/topics/opencode-support/architecture.md:144-149` 的通知后排下一轮。后者已由 T2 引用的 `docs/topics/versioned-client-adapters/architecture.md:287` 规定。未发现 T2 明示相反处理。
- 未覆盖范围：未重算全部正文摘要或重放语料，未执行 Go、Swift、XCTest、Homebrew 实装、混版迁移、锁竞争或性能测量。未改仓库、Beads 或 CEv1。

#### 上轮发现处置

- **`II-R2-F1` · OPEN**。`docs/topics/incremental-ingest/architecture.md:76-84`、`docs/topics/incremental-ingest/architecture.md:128-133` 已覆盖双库版本、恢复和快照矩阵。受管旧写者排空仍被 `II-R3-F1` 阻断。
- **`II-R2-F2` · CLOSED**。`docs/topics/incremental-ingest/architecture.md:58-66` 与 `docs/topics/incremental-ingest/tasks.md:134`、`docs/topics/incremental-ingest/tasks.md:176` 区分独立新增、语义缺证和硬失败。同代跳读，纯追加读已证后缀，新证据触发局部重判，未解差异阻断 A1。
- **`II-R3-F1` · OPEN**。`docs/topics/incremental-ingest/architecture.md:80-81` 已如实限定独立旧程序与自定义根，符合 `docs/specs/cli-design.md:4193-4199`、`docs/specs/cli-design.md:4214-4220`。同路径 cask 忙锁成功分支仍漏，见严重问题。
- **`II-R3-F2` · CLOSED**。`docs/topics/incremental-ingest/architecture.md:82`、`docs/topics/incremental-ingest/tasks.md:52` 恢复空目标、缺会话保持缺席、失败权限回滚，并在暂存迁移前后核两库实版和清单。符合 `docs/specs/cli-design.md:4178-4191`、`internal/backup/backup.go:604-640`、`internal/backup/backup.go:775-789` 和 `internal/backup/backup.go:1019-1023`。
- **`II-R3-F3` · CLOSED**。`docs/topics/incremental-ingest/architecture.md:60-66` 按客户端、候选键和证明范围标识待核，关联可能的旧键，保留旧量且不预占别名。`docs/topics/incremental-ingest/tasks.md:176` 验共享旧证据、解一留一、重启零正文、迟到消歧。上游物理表示仍须按总结确认。
- **`II-R3-F4` · CLOSED**。`docs/topics/incremental-ingest/architecture.md:44-48` 在切批前纳入仅剩未决证据的会话，普通依赖提交后才准入，未知或受阻时不发布完整值。`docs/topics/incremental-ingest/tasks.md:128`、`docs/topics/incremental-ingest/tasks.md:146-152` 指定替身和恢复检查。

## Round 5 — 2026-12-19

### 📋 文档评审

📊 综合评分：8.0/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`II-R5-F1` · P1 · 零成员容器缺少独立复验与有版本条件的提交。**
  - 位置见 `docs/topics/incremental-ingest/architecture.md:19-31`、`:35-39`，联动 `docs/topics/incremental-ingest/tasks.md:50,142,154,160`。
  - 真实场景是 OpenCode 刚初始化还没有会话，或已登记的同库删除了最后一个会话。枚举后、发布前，用户恢复备份或替换了所选库。已打开的旧视图仍能读完，新对象可能已有用量。此时没有任何成员可触发 `Revalidate(LogicalMark, Prepared)`，首次空观测甚至还没有 L。无需构造非法成员。
  - 依据见 T1 `docs/topics/versioned-client-adapters/architecture.md:281-305,309-315,458,466`。T2 仍指定旧稿 `7c00e22b`，列出的复验与逐行提交依赖成员、Prepared 和令牌。第 31 行虽有空库登记和首批原子转换，却没有给出零成员时独立的复验对象、登记版本条件及收尾读回门槛。现行 `internal/store/source_coverage.go:270-291,348-358` 的计数判定在零项时满足 0＝0＝0。即使还有其他客户端，它们全部成功也不能证明这个空容器仍有效。
  - 风险是把旧库的空结果当成当前完整覆盖，误判缺席或发布假零，首批还可能接续失效的登记。后续正常写入同库 WAL 与替换对象必须分开处理。
  - 建议按 T1 当前稿更新第 19 行的接口依据及第 24–31 行。独立传递 `ContainerCapture` 和按域的 `DomainManifest`，空集合也保留摘要。首次空观测、已知谱系空集和首批准入分别处理。提交和发布前调用 `RevalidateContainer` 核对当前对象、原读视图、清单和连续性或首入凭据。核心事务以客户端、槽、登记版本、轮次、epoch 及捕获代为条件，首次按无前态插入，更新须命中恰好一项。空集把证明、登记或缺席差集与空覆盖一起提交，首批同事务提交谱系及首批事实、游标和覆盖，收尾沿用该轮接受的登记版本再复验。`FinishInventory` 和 `ReadSourceCoverage` 要查验已提交证明与清单。冲突保留旧发布与历史，同库未破坏原视图的 WAL 更新排到下一轮。
  - 处置：OPEN

- **`II-R5-F2` · P2 · 待核项缺少按证据版本替换、清除及未计候选消失的处理。**
  - 位置见 `docs/topics/incremental-ingest/architecture.md:19,58-66`，联动 `docs/topics/incremental-ingest/tasks.md:142,184`。
  - 真实场景是遥测先入账，迟到的同线程日志缺少逐笔配对依据，已读到上界但新增项待核。后续补入的证据可改变候选关联的旧键集合，候选也可能在消歧前被截短或重写移走。该状态无需两旧两新同时发生。独立导入、接收与结算入口见 `cmd/agentdeck/telemetry.go:464-476`、`internal/telemetry/reconcile.go:149-170,194-200`。T1 第 145、154、162 行规定这一先后次序的处理。现有 `internal/telemetry/ownership_test.go:153-190` 只说明迟到次序已有测试，不证明冻结样本发生过该冲突。
  - 依据见 T1 `docs/topics/versioned-client-adapters/architecture.md:394,416-420,458`。T2 第 66 行要求补计或合并后清对应项，未规定同一候选证据变更时的版本条件，也未覆盖已经证实消失、从未计入且无须补计或合并的终态。按来源代际复核无法区分同一待核主键先后的两版证明。
  - 风险是未计候选已经消失仍持续 partial，或旧判断清掉更新后的待核证明。已读游标已经推进，同代跳读无法从正文补回误清项。
  - 建议在第 60、66 行直接复用 T1 的 `kind=pending` 标识与版本接口，按客户端、规范执行线程及区间读回全部相关候选及版本。关联旧键集合或证明变动时递增版本，换身份时按原主键和版本替换。消歧或证实未计候选消失时，仅按 `(client, 'pending', evidence_key, expected_evidence_version)` 删除一行，与计量决定及覆盖更新同事务。零命中回滚后读新版本重试。不得按关联旧键批删，剩余候选继续 partial，消失的未计项不补量、不撤旧量。
  - 处置：OPEN

#### 🟡 建议改进

无独立建议。以上两项均限于 T2 对 T1 新接口的接入及验证。

#### 🟢 优点

- 同路径 cask 升级与数据库首次迁移已分开。`packaging/homebrew/agentdeck-app.rb.tmpl:54-76,83-96`、`internal/installation/install.go:369-401,466-490` 和 `scripts/test-cask-real-brew.sh:226-280` 支持旧 watch 存活、登记成功且收据不变的组合。`cmd/agentdeck/ownership.go:26-30` 让安装命令避开状态打开。第 87–95 行没有改变 postflight、忙锁幂等登记或旧包恢复时重新登记的行为，符合 `docs/specs/cli-design.md:633-661`。
- `internal/platform/state_ownership.go:66-74,98-149`、`internal/platform/ownership_lock.go:14,37-84` 和 `cmd/agentdeck/main.go:426-432` 证明同一系统账号下的进程共享锁与独占锁互斥，等待上限五秒。旧 watch 缓存 core，轮间释放扫描锁仍持共享归属，见 `cmd/agentdeck/main.go:3614-3626,3780-3799`、`internal/watch/watch.go:56-113`。新版须在通常的 `prepareOwnershipCommand` 之前分流，短探测释放后独占，嵌套守卫复用，再按扫描锁、状态锁顺序进入。现行维护和 worker 路径见 `internal/scanruntime/scanruntime.go:480-495,1962-1974,2092-2104`。未见必须反向等待的路径。
- 忙退前不经可写打开。现有 `state migrate` 仅打开 core，见 `cmd/agentdeck/main.go:3367-3380`，任务 2 要改造该入口。短探测可沿用 `internal/store/store.go:588-618` 的隔离读取思路，避免普通只读 SQLite 连接改变 WAL 辅助文件。持状态锁可用 `OpenWithLockHeld` 避免重取。核心迁移按持久版本跳过已提交步骤，见 `internal/store/migrations.go:757-801`。崩溃后归属 flock 随进程退出释放，扫描锁及状态锁文件由既有死进程回收逻辑处理，见 `internal/store/store.go:1324-1363,1517-1554`。2/1 断点先复核再补会话库，未齐不发布。
- `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:560-617,714-725,754-757,865-868` 允许在首次查询后、取得共享锁前调用配对 helper，持锁重查失败可释放。App 启动先恢复，再启动监听和周期工作，见 `apps/macos/AgentDeckApp/AgentDeckApp.swift:517-528`。第 89 行要求忙时不得回落，需在现有 `cmd/agentdeck/desktop_state_location.go:28-36` 的拒绝分支区分。
- 第 25、54、58–66 行对已读待核和读取、取消或提交失败的游标处理与 T1 一致。第 70、78–83 行保留逐库升级和恢复约束。删除及移走不撤回已计用量，搜索缺席与计量保留分离。未发现本轮迁移差量与版本契约第 54–56、67–73 行或 `docs/specs/cli-design.md:336-352,4178-4220,4292-4298` 的新增行为冲突。

#### 📝 总结

- 评审者为独立冷会话 Codex，`gpt-6.3-astra`（`xhigh`）。方法为第四轮对象差量、锁与进程生命周期静态推演、SQL 判定及跨专题逐项比对。上轮升级问题已闭合，当前阻断项为 `II-R5-F1`、`II-R5-F2`。
- Reviewed state 为 `t3/incremental-ingest-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`architecture.md` blob `4b252ef2214624263af9df71bcc5c462d12d8355`，联读 `tasks.md` blob `d064e6f7e62c77447f0013bc7faa367e712d4362`，需求参照 `1a78d3b35da933310a200c37708984d3b50e947a`。对照第四轮架构 `176a6fbfeee89fbb895403f9ffd7d303f35c5645`、最新 T1 架构 `fdd2d34ead7b160aa70476b13e54ca37e13b9694` 和版本契约任务 `783fd0e48a7a84f0231b0d4aa15d1bdec1c5b305`。T2 引用的旧 T1 对象在本树不可取，接口结论直接以指定的最新 T1 与 T2 现稿为据。
- `git rev-parse HEAD`、`git hash-object`、`python3 scripts/check-docs.py`、`git diff --check`、`/bin/bash -n scripts/test-cask-real-brew.sh` 均退出 0。专题文件未跟踪，Git 空白检查未覆盖它们。文档检查只认证结构。未运行产品或原生测试、真实 brew、迁移、锁竞争或性能验收。以上为设计可实施性判断，忙退零写和续迁效果仍待夹具实测。未写仓库、Beads 或 CEv1。

#### 上轮发现处置

- **`II-R2-F1` · CLOSED**。第 76–95、137–144 行的双库版本、拒收、备份和受管交接已连通，关联 `II-R3-F1` 关闭。
- **`II-R2-F2` · CLOSED**。第 54、58–66 行保留独立新增、已读待核与硬失败的不同处理。
- **`II-R3-F1` · CLOSED**。第 87–95 行以首次写前独占归属作为准入条件，处理同路径登记成功且旧持有者仍存活、同进程持锁、App 启动和断点恢复。
- **`II-R3-F2` · CLOSED**。第 81 行仍保留两库实版、空目标、缺会话和失败恢复限制。
- **`II-R3-F3` · CLOSED**。第 66 行和任务 12 已区分候选与关联旧键，并要求解一留一。新接口的证据版本和候选消失分支单列 `II-R5-F2`。
- **`II-R3-F4` · CLOSED**。第 44–48 行仍含仅剩未决证据的会话及跨批前置约束。

## Round 6 — 2026-12-20

### 📋 文档评审

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。两项第五轮发现均已关闭，未发现需要新增编号的实施、计量或升级缺陷。

#### 🟡 建议改进

无。

#### 🟢 优点

- **空容器也有独立证明。** 对照 T1 `docs/topics/versioned-client-adapters/architecture.md:271–315,458–466`，本稿第 19、23–32、36–38、59 行直接消费 `ContainerCapture`、`DomainManifest` 和可取消的 `RevalidateContainer`。现行 `internal/store/source_coverage.go:270–277,348–358` 在期望、实际、完成数均为零时可通过计数检查。新设计在写入、收尾及读回要求独立容器证据与空输入摘要。枚举后换库或原视图失效不能确认缺席，原视图仍有效的同库 WAL 后写留至下轮。仅用量的 OpenCode 在会话域不设容器覆盖或占位行。
- **首次空观测、同库删至零和首批有不同的提交条件。** 第 28–32 行的无前态插入和按客户端、槽、登记版本、轮次、epoch、捕获代恰好命中一项，约束了三条路径。已知空集的缺席差集与证明及覆盖一起提交。首次准入将谱系与首批事实、游标、覆盖绑定，成员齐备后仍按本轮接受的版本复验收尾。冲突只回滚当前事务，已计历史与旧有效发布保留。谱系取证仍归 T3。
- **待核证据沿用 T1。** 对照 T1 第 145、154、173、387–420、458–460 行，本稿第 78–90 行沿用逐笔证明、同一更正证据表及单项版本。已读欠证与硬失败有不同的游标结果。候选消失须完整复证，只清未计项，不补计、不撤旧量。共享旧键的其他候选仍为 partial。来源删除或移走不改变已计量，有证据的接管排重与原位更正原子完成，符合需求第 17–20、62 行。
- **T3 四态可由最近一次提交判定。** 对照 `docs/topics/opencode-support/reviews/architecture.md` 第六轮第 290、297 行，本稿第 40–51 行以物理根、客户端、槽限定同一只读视图。读失败、超时、代际冲突或证明不能匹配归入证据不可确认。可证明无登记才返回未登记。已登记时区分最近已提交的缺库或不可读终态与仍匹配的有效覆盖。首批未齐不能用批次证明充当全槽成功，已复验的空清单可以证明真零。失效与覆盖终态、修订一起提交，保留原成功观测。其他客户端或全局修订不解除失效，只有本槽成功复证并提交才推进观测。
- **可实施边界清楚。** `internal/store/source_coverage.go:279–305` 在终态事务推进修订，随后会回收过时清单。第 42、51 行将最近状态保存在核心登记中，可按槽读回，不依赖旧清单长期留存。`internal/store/serving_generation.go:110–139` 有 200 ms 的身份读取预算。`internal/desktop/serving_cache.go:462–508` 允许同日旧发布在修订变化时标旧后返回，因此即使无新文件也需要这次独立查询。T2 提供证据，T3 负责冷读投影与 Widget 宿主发布。T3 的 `OCS-R6-F1` 不由本稿关闭。

#### 📝 总结

- 独立冷会话 Codex，`gpt-6.3-astra`（`xhigh`）。以第五轮架构 `4b252ef2214624263af9df71bcc5c462d12d8355` 为差量基线，按 T1 已提交条款、T3 第六轮待办、覆盖 SQL 和冷读路径静态复评。未发现平行登记、待核机制或依赖 T1 尚未声明的接口。T2 新增的是本专题负责的持久化与查询。
- Reviewed state 为 `t3/incremental-ingest-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/incremental-ingest/architecture.md` blob `ab51289b07f10db9f1e16a719537195367c635a7`，联读 `tasks.md` blob `46a72a8221391a3e0ca2ea02ae3ab8f2f133ae44`，需求 `1a78d3b35da933310a200c37708984d3b50e947a`。T1 提交 `1efa2d1adc1b1f177bfcac63e5516bc877235014` 的架构及工作区文件均为 `fdd2d34ead7b160aa70476b13e54ca37e13b9694`，T3 评审记录为 `46de786d4436a070be23795e672279380f69825c`。
- 对照版本契约 `docs/topics/v0-11-0-contract/tasks.md:54–56,67–73` 与 `docs/specs/cli-design.md:336–352,633–661,1774–1820,1893–1909,2128–2138,4178–4220,4292–4298`，未见差量改变迁移顺序、公开格式、分域终态、历史留存或 T8 放行条件。
- `git rev-parse`、`git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。两份候选未跟踪，分别执行 `git diff --no-index --check /dev/null <候选>` 均退出 1，无空白诊断。设计判断未验证运行时延、进程竞争或故障恢复。未执行产品测试、真实 brew 或原生验收，未操作实际用户状态、安装、Beads 或 CEv1。

#### 上轮发现处置

- **`II-R5-F1` · P1 · CLOSED**。第 24–38、59 行已补零成员独立复验、按版本和捕获代条件提交、首批后收尾及覆盖读回。任务 2、6、8、9 覆盖反例。
- **`II-R5-F2` · P2 · CLOSED**。第 86–90 行按原主键和证据版本替换或单项清除，零命中回滚重试，完整复证消失与读取失败分开。任务 6、12 覆盖。
- **`II-R2-F1`、`II-R3-F1`、`II-R3-F2` · CLOSED**。第 94–119、159–168 行保留短探测释放、独占归属后依次取扫描锁与状态锁、忙退不写、2/1 断点续迁和配套备份恢复。
- **`II-R2-F2`、`II-R3-F3` · CLOSED**。第 78–90 行保留已证独立项、上界续读和多候选逐项处置。
- **`II-R3-F4` · CLOSED**。第 62–68、80 行保留仅剩未决证据的依赖、跨批前置、冷写及发布前放行，T8 装配仍须复验。
- **`II-R1-F1`、`II-R1-F2`、`II-R1-F3`、`II-R1-F4`、`II-R1-F8`、`II-R2-F3`、`II-R2-F4` · CLOSED**。第 19–38、76–80、94–107、121–157 行保留身份和覆盖、留存、双端版本、结算投影、维护与取消边界，未见回归。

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

- Reviewed state：HEAD `549acab9435c53408e6fe5cda08ead7bcbaf87b2`，`docs/topics/incremental-ingest/architecture.md` blob `ddeb4110a2a178f7b569d01fd80777dbb838dab0`。
- 起因。`opencode-support` 的设计修订定稿后，本文档同步了逻辑记录分页入账、当前对账投影、OpenCode 导入让出时的请求交接和回执义务。Round 6 通过的其余内容未改。
- 评审者与方法。执笔为 Codex `gpt-6.2-sol`，`high`。评审为 Claude `claude-opus-5-6`，`high`，与执笔不同 harness，此前评过 `opencode-support` 的设计修订。三次核对同步差异，分数 8、8、9.5，第三次通过。对照 `internal/scanruntime` 源码和 `docs/specs/cli-design.md` 推演，只读，未运行产品测试。
- 发现及处置。
  - **SYNC-R1-F1（P2）：CLOSED**。请求交接原先没有定义义务起止。现写明含用量域的请求只等接受后首个冻结的历史扫描代完成或真实失败，之后不延长。
  - **SYNC-R1-F3（P3）：CLOSED**。确认缺席时保留原事件键和来源，只改当前可见性并进入留存，与 `versioned-client-adapters` 一致。
  - **SYNC-R2-F1（P2）：CLOSED**。原文要求一次写入里既转移请求又写原轮终态，而会话域要等 `usageDone` 才有结果，两边互等。现拆成两次写入：第一次只转移请求并先于 `usageDone` 持久化，原轮按现有次序收尾后第二次写入其余回执与整轮终态。两次之间退出时按持久归属和 `Observation` 顺序恢复，三个退出时刻都有唯一去向。
  - **SYNC-R2-F2（P2）：CLOSED**。转轮后进度序号原先从零开始。现按订阅严格递增，转轮不发旧轮的 `completed` 和后继轮的 `waiting`，与 NDJSON 约定和 Swift 端检查一致。计数按当轮清单计算，可以回落。
  - **SYNC-R2-F3（P3）：CLOSED**。缺库、不可读或结构不支持等清单失败按实际结果结束，不等冻结代，也不续排。
  - **SYNC-R2-F4（P3）：CLOSED**。等待期间的进度表现已写明，手册交接见任务记录。
- 主控裁定。回执保持统一等待：含用量域的请求一律等一整轮，不按客户端隔离，也不限时返回部分结果。依据是现行规则本来就是一次请求等一整轮并覆盖全部客户端，新客户端沿用既有规则，首次导入是一次性的。这不是用户决定，可被推翻。
- 残余限制。
  - OpenCode 首次导入期间，任何含用量域的请求都可能等数分钟，包括只查 Codex 或 Claude 的请求，没有固定上限。12 万条约 5 分钟、50 万条约 15 至 25 分钟都是推算，须由任务 9 和 `opencode-support` 的任务 3a 实测。
  - 导入期间 App 整次刷新和 Widget 更新会推迟。菜单栏仍有发布，转轮时可能晚一小段，因为转移后的订阅收不到原轮最后一次发布。
  - 转轮后计数和 App 进度条会回落，大会话完成前数字可能停住。界面不说明正在等 OpenCode，只在手册说明。
  - `usage signals` 没有 `--no-scan`，导入期间只能等待。
  - 导入期间会话被删或库被替换时，该次请求以部分结果结束，由后续扫描补齐。
- 给任务 9、10 的提示。「没有剩余 CLI 义务」沿用现行口径：单域结果已落盘而整轮未结束的 CLI 回执仍算未完成义务，现有 `TestScopedTerminalReceiptRetainsGlobalRecoveryObligation` 不得为此改动。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh incremental-ingest`、`git diff --check` 均退出 0。
- 范围限制。两次写入与跨轮进度由源码推演确认，没有可执行复现。未核对 `claude-compact-usage`、I3、`quota-stability` 的文档是否需要同步新的迁移次序。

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

- Reviewed state：分支 `t3/incremental-ingest-design`，HEAD `5c333d60c873956cc53fb1c7e2e3e9f0ac4ec6ab`，`docs/topics/incremental-ingest/architecture.md` blob `fab2f356b4508391c780d72f59be06614f0cb571`。
- 起因。同步核心迁移的装配次序。主控裁定为 `versioned-client-adapters` 42、本专题 `checkpoint-upgrade` 43、`claude-compact-usage` 44、`logical-record-pages` 45，I3 仅在需要新增 DDL 时占 46，`quota-stability` 最后装配，取 47 或 46。Round 7 通过的其余内容未改。
- 评审者与方法。执笔为 Claude `claude-opus-5-6`，`low`，发现后的措辞由主控按评审给出的替换原文改入。评审为 OpenCode `openai/gpt-6.2-sol`，`low`，独立会话，与执笔不同 harness。只读，未运行产品测试。首次核对 88/100 未通过，修订后复核 100/100。
- 发现及处置。
  - **ORDER-R1-F1（P2）：CLOSED**。迁移次序一段仍写「I3 原暂列 45」，`quota-stability` 只写统一排号。现写明 I3 仅在需要新增 DDL 时占 46，`quota-stability` 最后装配，取 47 或 46，它分支上的 43 是暂号。
  - **ORDER-R1-F2（P3）：CLOSED**。兼容表的「现行含 40→41」与当前上限 43 同行，易读作 43 可以复用旧快照。现写明 40→41 是保留的历史兼容对，43 不复用旧核心版本快照。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh incremental-ingest`、`git diff --check` 均退出 0。
- 范围限制。排号以最终装配时主控核定为准。

## Round 9 — 2026-12-26

### 📋 任务 9 架构修订评审

📊 综合评分 7.5/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

HEAD `89c1f2c3a5747effc1b4f2ecd749ad10d2ae6f77`，架构 blob `ba66427a80bb2042ef9c1b248120a07285465c4f`。Codex Sol 独立核对首轮保留段落，Antigravity Gemini Neon 独立核对后续三处修订。采用有未决项的保留段落评分，后续三处单独评分 9.5/10。

#### 🔴 必须修复的问题

- **DOCBASE-F1（中，OPEN）** 第 32 行将换库撤回写成两域清单都降级。OpenCode 只有用量域，健康会话可继续完整。应限定受影响域。
- **DOCBASE-F2（中，OPEN）** 第 204–206 行要求所有恢复都先重写确认。同代已有持久页时可直接续读，须区分尚无同代进度的冻结与恢复。

#### 🟡 建议改进

- **DOCBASE-F3（低，OPEN）** 第 240–242 行笼统等同物理文件和容器成员的失败计数。可恢复的物理文件失败可计入 skipped，失败成员仍可只在分母内。
- **DOCBASE-F4（低，OPEN）** 第 45、84 行把增长未知后的退避写成所有检查的时间保证。应限定本轮自动续排，新请求仍能触发检查。

#### 🟢 优点

后续修订明确执行前维护复核、按请求返回问题与全槽读取的共同期限。

#### 📝 总结

结构检查通过。四处语义偏差须改，代码复评另有冷读未达标项，不能从文档推定实现通过。

## Round 10 — 2026-12-26

### 📋 任务 9 架构文字复评

📊 综合评分 9.5/10

✅ Verdict: PASS
Completion gate: VERIFIED

Antigravity Gemini Neon xhigh 独立复评 Codex 修订。HEAD `89c1f2c3a5747effc1b4f2ecd749ad10d2ae6f77`，架构 blob `4600de1ad2ccbb0247eb9d9cb62df8c457596073`，起止一致。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

- DOCBASE-F1 CLOSED。第 32 行按适用域撤回完成记录，OpenCode 的用量清单降级不影响健康会话域。
- DOCBASE-F2 CLOSED。第 203–207 行区分首次冻结和同代已有持久页的恢复，后者校验通过即可续读。
- DOCBASE-F3 CLOSED。第 241–245 行注明容器成员读失败不增加已提交或跳过数；分批文件按子批接受与处理之差结算。
- DOCBASE-F4 CLOSED。第 45、84 行明确增长错误本身不触发自动续排，退避期内新获准的扫描仍可检查增长。

#### 📝 总结

复用上轮对维护、回执与冷读预算文字的核对。文档结构检查、专题检查及这两份文档的差异检查均退出 0。此次通过只覆盖架构文字，冷读代码与真实维护验收单独判定。

## Round 11 — 2026-12-26

### 📋 冷读与多容器撤回说明复评

📊 综合评分 9.5/10

✅ Verdict: PASS
Completion gate: VERIFIED

Antigravity Gemini Neon xhigh 独立核对第 32、63、65 行的四处增量。HEAD `89c1f2c3a5747effc1b4f2ecd749ad10d2ae6f77`，架构 blob `b3bc1727b67e26987c94ee96fa04b5a23b1e3569`。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

多槽和多容器撤回均按实际时刻取最早上界，缺失或无法解析时置空。已有未知覆盖不会因部分证据升级，删除警告前同时核对用量和会话两域。明确区分 SQLite 的 20 ms 等锁配置与身份和槽证据的 200 ms 读取预算。

#### 📝 总结

文档结构、专题检查和同一文件的差异检查均退出 0。四处修订没有新增发现。本轮只判断文档，不认定整个首屏在 200 ms 内完成。

## Round 12 — 2026-12-26

### 📋 任务 10 架构增量评审

📊 综合评分 10/10

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

Codex Astra medium 独立冷会话核对由 Sol 编写的文档。HEAD `6835caf8128e430a165c050a9c7e0a894b62e6f1`，架构 blob `e5903c460a46e23dbc4939a7104eab3405fea7c3`。

#### 🔴 必须修复的问题

无文档发现。

#### 🟡 建议改进

无。

#### 🟢 优点

明确维护排空、恢复确认和共享取消预算的适用条件，区分接单协议 4、回执格式 1 和 2、公开 wire。说明解析修订失配时的重建与跨端交接。

#### 📝 总结

结构、专题及限定差异检查均通过。判定范围是文档陈述。旧库迁移准入的代码偏差见[任务 10 评审](round-recovery.md)，实现修订后须核对其影响。

## Round 13 — 2026-12-26

### 📋 任务 10 扫描迁移准入增量评审

📊 综合评分 9.5/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

HEAD `6835caf8128e430a165c050a9c7e0a894b62e6f1`，送审 blob `fe494e3e0094868ccfae4b595574893db44f1868`。Codex Astra medium 独立冷会话按现文、需求及任务 10 第二轮反例核对。上轮未提交的对象无法直接比较，增量边界依据上轮记录确定。

#### 🔴 必须修复的问题

无高优先级发现。

#### 🟡 建议改进

**II-ARCH-R13-F1（P3，OPEN）** 架构列出了共用扫描封装，读者仍可能将此前的用量报告预检与新根初始化回退归入纯查询例外。须在扫描触发迁移段明确这两步也遵循相同准入。

#### 🟢 优点

归属复验、共享意向下的单次非阻塞试锁、争用等待、取消和持锁复核的顺序明确。维护已持独占意向时，空闲的扫描锁不构成迁移许可。

#### 📝 总结

专题结构、链接与限定差异检查通过。独立评审建议通过，主控采纳上述范围内的补充要求，修订后仅复核该项及相邻约束。代码结论仍以[任务 10 评审](round-recovery.md)为准。

## Round 14 — 2026-12-26

### 📋 任务 10 扫描迁移准入定向复评

📊 综合评分 10/10

✅ Verdict: PASS
Completion gate: VERIFIED

HEAD `6835caf8128e430a165c050a9c7e0a894b62e6f1`，送审 blob `2e6517539602e60ed585d736ef6b643a003a728d`。Codex Astra medium 独立冷会话仅复核前轮发现及相邻约束。候选首尾一致，限定路径差异检查退出码为 0。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

II-ARCH-R13-F1 closed: 架构“扫描触发的迁移”段明确要求，实际触发有限扫描的用量报告，其共用扫描请求前的预检和新根初始化回退都遵守相同准入。

#### 🟢 优点

触发条件限定在有限扫描，保留纯查询、显式迁移及独立维护的原语义。维护独占意向期间，即使扫描锁空闲也不得抢先迁移。

#### 📝 总结

文档增量通过。此次静态复核未执行产品测试，任务 10 的迁移准入仍以[代码评审](round-recovery.md)和对应的验证结果为准。

## Round 15 — 2026-12-26

### 📋 任务 11 结算归属增量评审

📊 综合评分 10/10

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

HEAD `f84ec74c46df41235e6f6852e89c850b75e7b5c4`，架构 blob `6f327e67cbeefbe006f1a22b30e953aad2fb3440`。Codex Astra medium 独立冷会话核对结算归属段与增量入库、遥测结算两份契约。仅评本轮规范增量。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

普通轮在用量完成信号前保存唯一结算结果，分批轮在收尾结算一次。两阶段身份待定均保留已确认变化，延后清理保护上次有效边界。覆盖状态和修订同事务更新。独立导入、接收通知和扫描屏障的职责明确。

#### 📝 总结

五项规范核对和文档结构、链接、空白检查通过。实现仍需核实准备批次失败时的提交计数。文档评审没有执行产品测试或组合 A6。

## Round 16 — 2026-12-26

### 📋 任务 11 覆盖可见性与恢复约束复评

📊 综合评分 10/10

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

HEAD `f84ec74c46df41235e6f6852e89c850b75e7b5c4`，架构 blob `51765c1bf14aa9fa798e60beb92053699a2f7b7c`。Codex Astra medium 独立冷会话复核“覆盖与清理”段及直接相关约束。

#### 🔴 必须修复的问题

无规范发现。

#### 🟡 建议改进

无。

#### 🟢 优点

普通轮和分批轮的本轮输入与独立读者可使用的边界已分开。未确认前不能报告完整，写入失败、取消和重开都保留这一要求。库存 ID、当前头、核心代次和修订更新共同限制结果发布。

#### 📝 总结

文档覆盖了[任务 11 首轮评审](settlement-integration.md)发现的事务间读取和取消后重开两条路径。实现的修复与回归结果仍须独立复评。

## Round 17 — 2026-12-26

### 🔄 仅元数据轮与身份待定复评

📊 综合评分 10/10

✅ Verdict: PASS
Completion gate: VERIFIED

HEAD `f84ec74c46df41235e6f6852e89c850b75e7b5c4`，架构 blob `87b660c05b97fa923c28b6b3ec93944b4f1efda5`，实现差异指纹 `8a1f74850349eb85345e68e14f2a63ec277c05fe`。Codex GPT-6.3 Astra medium 独立冷会话静态对照新增的仅元数据分批轮、身份待定两段和直接约束。逆向应用后与第 16 轮的文档内容相同。

#### 🔴 发现状态

前轮无未决文档项。II-SI-R2-F1 closed: 会改变覆盖依据的收尾写入须在用量凭据封存与会话终态之前完成。II-SI-R1-F1 closed: 部分覆盖条件下执行一次轮内结算并保留待定，未确认覆盖不得提前报告完整。II-SI-R1-F2 closed: 沿用任务 11 的提交计数裁决，本轮未更改计数语义。

#### 🟡 新发现

无。

#### 🟢 优点

区分有正文时首个安全批后尝试今日发布和仅元数据时确认后尝试发布。外部迟到写入仍受库存、当前头、核心代次与修订检查。

#### 📝 总结

复核仅针对文档，未重复运行产品测试。运行证据与实现裁决见[结算整合复评](settlement-integration.md)。
