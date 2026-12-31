---
status: active
created: 2026-12-19
---

# 版本化客户端适配：任务

本专题是 v0.11.0 契约的成员 T1，来源为 Beads `ad-ingest-redesign` 与 `ad-versioned-client-adapters`。工作区是分支 `t3/versioned-client-adapters`，创建基线为 `main` `24b081e1ee789595abe661b077a5c3151a28bf27`。本文件是本专题唯一的状态权威。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| ux/cli.md | [x] | [x] |
| ux/menubar-health.md | [x] | [x] |
| architecture.md | [x] | [x] |
| tasks.md | [x] | [x] |

两份 UX 均已按[已定规则](requirements.md#新增用户可见规则)和架构完成最终核对。健康页评审须覆盖[标本及内容标识](ux/menubar-health.md#渲染标本)。以下为分解候选，先复评需求、框架、架构和最终界面，逐项通过后才能确认分解，独立裁定由主控记录。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `source-identity` | [x] | [x] |
| 2. `format-registry` | [x] | [x] |
| 3. `source-row-identity` | [x] | [x] |
| 4. `client-scoped-ownership` | [x] | [x] |
| 5. `no-withdrawal-replay` | [x] | [x] |
| 6. `quota-descriptors` | [x] | [x] |
| 7. `format-recognition` | [x] | [x] |
| 8. `health-unrecognized-copy` | [x] | [x] |
| 9. `adapter-conformance` | [x] | [x] |
| 9a. `opencode-conformance` | [x] | [x] |
| 10. `corpus-reconciliation` | [x] | [x] |
| 11. `contract-reconciliation` | [x] | [x] |
| 12. `otel-undercount-wiring` | [ ] | [ ] |

## 顺序与并行

```text
1 ──┬── 2 ── 3 ── 4 ── 5 ── 7 ──┬── 8
    └── 6                       └── 9 ──┬── 10 ──┐
                                      └── 9a ──┴── 11
第一段纯规则、T1 改键、I3、T2 逻辑页、T7 额度 ── 12（装配）
```

- 任务 2、3、4、5、7、12 都要改 `internal/usage/usage.go`，按上面的顺序串行，同一时间只有一位写入者。
- 任务 6 只动额度包，任务 1 完成后可与主线并行。
- 任务 8 对照已评审原型改原生代码，任务 7 完成后可与任务 9 并行。
- 任务 9a 依赖 9，可与任务 10 并行并在任务 11 前完成。
- 下游专题在[架构](architecture.md)评审通过后即可按文档里的接口开始设计和实现。它们在代码上依赖任务 1 至 3 落地的包、登记和新列。

## 决定与装配

D1 由任务 7、8 交付。D2 由任务 3–5 覆盖全客户端。D3 不读 Codex 状态库，只留登记扩展点。D4 由任务 6 交付。T1 先交付身份、逐笔结算与更正映射，T2 接续同一写入口、会话逻辑游标与两库覆盖事务，T3 和 T8 随后接入实际来源。I3 按任务 4 的等价基线复验。

## 验证约定

- Go 测试一律用 `scripts/run-go-test.sh`。受影响的小包整包运行，大包（`internal/usage`、`internal/session`、`internal/store`）用 `-run` 选择本任务新增和直接相关的用例。
- 实现、修复和评审各轮只跑下面列出的定向检查。全量 Go 与 macOS 套件在评审通过后各跑一次，拉取请求的 CI 在同一提交上跑过即算。
- 测试使用临时 HOME 和临时状态目录，不接触真实状态。
- 每个任务都要跑 `make check-whitespace` 与 `git diff --check`，下面不再重复。

### 原生定向验证

下列 `-only-testing:` 为交给 xcodebuild 的参数。按 [隔离脚本](../../../scripts/test-macos-app.sh#L13-L95) 制备临时宿主、helper、锁与私有 DerivedData，沿用 `/private/tmp/agentdeck-macos-xctest.XXXXXX/home`、HOME、CFFIXED_USER_HOME、AGENTDECK_TEST_HOME 和 TEST_RUNNER_AGENTDECK_TEST_HOME 及原清理步骤。只执行首个 test 调用并传入各任务选择器，确认选中用例非零。不直接运行整套脚本或后续 Settings 重启验收。仅涉及 Widget 读取时追加 `-only-testing:AgentDeckWidgetTests/WidgetTimelineTests`。不访问真实 App Group 或已安装应用。

## 1. `source-identity`

- **内容。** 新建叶子包 `internal/sourceid`：客户端常量与登记查询、来源种类、来源键的三种拼写、`PathKey`、`LogicalKey`、`Detached`、`ParseStored` 和旧行的客户端推断规则。包内不引用项目其他包。不改任何现有行为，现有代码暂不调用它。
- **文件。** `internal/sourceid/` 下的新文件及其测试。
- **依赖。** 无。
- **测试要点。** 三种拼写互不相交；逻辑形的字符集和 512 字节上限；路径含用户目录时 `LogicalKey` 拒绝；`ParseStored` 对 `agy:` 身份、`otel:`、`agentdeck://`、三个发现根下的路径和推不出的路径各有用例；`Detached` 对同一来源键稳定，对不同来源键不同。
- **验证级别。** L1。

```sh
scripts/run-go-test.sh ./internal/sourceid/...
make vet
```

## 2. `format-registry`

- **内容。** 在 `internal/ingest` 建格式登记，登记四种现有格式及其按域修订。`usageParserOutdated`、`factsOnlyUpgrade`、`sourceParserVersion` 改为查登记。`ingest.SourceClient` 与 `ingest.DiscoveredSourceGone` 保留签名，内部经登记分派。定义记录族、`CompareUsage`、活跃与脱离事实查询、`LogicalSnapshot`、独立 `ContainerCapture` 与域 manifest、零成员可调用的 `RevalidateContainer`、`DatabaseAdapter`、`ReplayFor`、`MarkReplay`、`MarkSessionReplay` 和按域发现、依赖闭包。先兼容 -1。两个持久标记入口在 T1 只支持用量域和核心库事务，随任务 3 接线。会话域只走原检查点机制，T2 建好会话库待办表后才启用完整接口。这一步不做格式识别，`Recognize` 留到任务 7。
- **文件。** `internal/ingest/` 下新增登记文件；`internal/ingest/ingest.go`；`internal/usage/codex_signals.go`、`internal/usage/usage.go` 与 `internal/usage/antigravity.go` 中的版本比较；`internal/session/session.go` 及其调用 `sourceParserVersion` 的文件；对应测试。
- **依赖。** 任务 1。
- **测试要点。** 表驱动等价测试：四个客户端名（含空名）乘以已存版本 -1 至 17，登记的判定与旧函数逐一相同，旧函数的副本留在测试里作对照。会话域同理。只提高一种格式在一个域的修订时，其他格式和另一个域的判定不变（AC7）。`ReplayStep.Select` 未选中且无依赖才升级版本。合并强制、恢复、修订、改写和迟到证据，优先于未变跳过。同端两个会话只选中 A 的主日志与用量伴随文件，B 与会话域不读。
- **验证级别。** L2。

```sh
scripts/run-go-test.sh ./internal/sourceid/... ./internal/ingest/...
scripts/run-go-test.sh ./internal/usage/... -run 'Format|Replay|ParserVersion|Inventory'
scripts/run-go-test.sh ./internal/session/... -run 'Format|Replay|ParserVersion|Unchanged'
make vet
```

## 3. `source-row-identity`

- **内容。** 核心 schema 增加一步，按[持久化](architecture.md#持久化)给 `usage_source_files` 增加 client、source_kind、format_id、adapter_cursor，并建更正证据和待办表。待核在证明表使用独立 evidence_key 与版本，必须能按范围返回关联同一旧键的多条候选并单条条件清除。新来源写入身份，回填不打开来源文件。同步接入任务 2 的用量闭包待办，验证同代幂等、失败保留与新代不误清。会话域误入核心事务必须拒绝。与任务 4 的触发器变更共用该迁移，在隔离旧库上按最终组合验证，不交付半步迁移。
- **核心 schema 联动清单。** 按 e385e969、bff3569f 及仓库的版本常量、兼容矩阵、当前/超前字面值交叉核对。只替换代表当前上限及首个超前版本的值。历史迁移阈值、40→41 和固定历史夹具保留，另测 41→新版本。T1 改变归属与报表结果，Go 和 Swift 的新版本只接受同核心版本的既存发布，不能借用 41 的发布作为新版本完成态。
  - 核心与发布读写：`internal/store/{store,migrations,schema_probe,serving_generation}.go`、`internal/desktop/{serving_schema,serving_cache}.go`、`cmd/agentdeck/main.go`、`internal/doctor/doctor.go`、`internal/backup/backup.go`、`internal/quota/identity_snapshot.go`。核对版本判定及旧发布保留，引用当前常量的消费点按其语义复核。
  - Go 测试：`internal/desktop/{antigravity_proof_serving,serving_schema,fixtures,desktop}_test.go`，`internal/store/{antigravity_proof_schema,serving_generation,schema_probe,schema_probe_darwin,store}_test.go`，`internal/backup/{antigravity_proof_acceptance_persistence,antigravity_proof,backup,origin_durability}_test.go`，`internal/doctor/doctor_test.go`，`cmd/agentdeck/{serving_schema_contract,main,schema_signal_acceptance,antigravity_integration,usage_report_store,source_coverage,quota_session_reporting}_test.go`。同轮复核历史版本消费者（核心库配额、来源与计价迁移夹具），不滚动固定迁移号。
  - 原生读者和验证器：`apps/macos/AgentDeckShared/{DesktopWire,EmbeddedHelperRunner}.swift`，`apps/macos/AgentDeckTests/{DesktopWireTests,DesktopRefreshCoordinatorTests,EmbeddedHelperRunnerTests}.swift`，`apps/macos/AgentDeckAppTests/MenuBarViewModelTests.swift`，`apps/macos/AgentDeckVerification/main.swift`（`AgentDeckFoundationVerifier`）。夹具包括 `desktop/fixtures/v1/{snapshot-complete,snapshot-empty-client,snapshot-schema-ahead}.json` 与 `verify.swift`，以及 `cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`。v1 信封版本独立于核心 schema。
- **测试要点。** 覆盖 40→41、41→新版本、全新建库、只读旧库、超前库拒绝、恢复和中断重进。空事件、冲突和无证据在迁移时留空，迁移无需 HOME。用量扫描夹具用显式嵌套临时 HOME，按真实发现根补齐身份，正文读取次数与基线相同；覆盖 494 个活跃无事件源的语料复核归任务 10。备份保留配对和脱离历史，失效证明须重取。
- **原生选择器。** `-only-testing:AgentDeckSharedTests/DesktopWireTests/testServingSchemaCompatibilityMatrix`、`-only-testing:AgentDeckSharedTests/DesktopWireTests/testServingSchemaRequiresValidatedHelperEnvelope`、`-only-testing:AgentDeckSharedTests/DesktopWireTests/testSchemaAheadFixtureDecodesVersionsAndHookRefusals`、`-only-testing:AgentDeckSharedTests/DesktopRefreshCoordinatorTests`。若辅助器或 UI 夹具有改动，仅追加对应 `EmbeddedHelperRunnerTests` 或 `AgentDeckAppTests/MenuBarViewModelTests` 的 schema 用例。
- **验证级别。** L3（迁移执行）。

```sh
scripts/run-go-test.sh ./internal/store/... -run 'Migrat|Schema|SourceIdentity|Backfill|TestAntigravityProofServingGenerationBoundaries'
scripts/run-go-test.sh ./internal/backup/... -run 'AntigravityProof|Backup|Restore'
scripts/run-go-test.sh ./internal/usage/... -run 'SourceRow|Checkpoint|Inventory'
scripts/run-go-test.sh ./internal/doctor/... ./internal/desktop/... -run 'Schema|Serving|Snapshot|TestCanonicalFixturesAreReproducibleProducerOutput'
scripts/run-go-test.sh ./cmd/agentdeck -run TestNativeServingReaderSupportsCurrentCoreSchema
scripts/run-go-test.sh ./cmd/agentdeck -run 'Schema|OldStore|TestStoredOnlyCoverage|TestSnapshotPerformanceContractSyntheticCorpus'
swift desktop/fixtures/v1/verify.swift desktop/fixtures/v1/snapshot-{complete,partial,empty-client,legacy,schema-ahead}.json
env CLANG_MODULE_CACHE_PATH="$test_root/modules" SWIFTPM_MODULECACHE_OVERRIDE="$test_root/modules" \
  SWIFTPM_CONFIG_DIR="$test_root/config" SWIFTPM_SECURITY_DIR="$test_root/security" SWIFTPM_CACHE_DIR="$test_root/cache" \
  swift run --disable-sandbox --package-path apps/macos --scratch-path "$test_root/spm" \
  AgentDeckFoundationVerifier desktop/fixtures/v1/snapshot-{complete,partial,empty-client,legacy,schema-ahead}.json
scripts/run-go-test.sh -race ./internal/store/... -run 'Migrat|SourceIdentity'
make vet
```

核对包装器输出的日志实际运行并通过这些顶层用例：`TestAntigravityProofServingGenerationBoundaries` 滚动 41/42 的当前值和首个超前值，`TestCanonicalFixturesAreReproducibleProducerOutput` 逐字比较 v1 生产者金标，`TestSnapshotPerformanceContractSyntheticCorpus` 对照 `synthetic-snapshot.json`，另有 `TestStoredOnlyCoverageWarningsAndNoMigration` 和 `TestStoredOnlyCoverageReadFailureIsNotSuccessfulPartialData`。验证回合不打开金标更新开关。

## 4. `client-scoped-ownership`

- **内容。** 按[遥测替代判据](architecture.md#遥测替代判据)统一直接查询、归一化集合、路径与孤儿证据、旧状态、触发器和显式撤出路径。来源起始时间按客户端隔离。迁移去除整线程删除，导入、扫描与结算共用逐笔事务。
- **文件。** `internal/store/{telemetry,telemetry_ownership,migrations}.go`、`internal/usage/usage.go`、`internal/telemetry/ownership_test.go` 和对应迁移、汇总测试。
- **测试要点。** 同号及大小写 UUID，Claude、Antigravity、逻辑来源、未知行和伪装路径不产生 Codex 接管。双向测试元数据 10→10、部分 6+4→10、完整替代 10→10、冲突 10/12 待核与有证据更正、迟到和旧标记、事务回滚与重启。逐笔核对事件、贡献、日期、模型、汇总和观测状态，更新旧检查点即撤出的预期。无 ID 两种到达顺序覆盖原生和旧式多回合。JSONL 先计时 OTel 到达终态抑制，覆盖完整、无贡献、无待核，追加 C 仍计。OTel A=10 先计时 rollout 补 A 并写 B=4、再追加 C=3，A 待核且保留旧量；有原生独立开始边界和本次用量证据时总额依次为 14、17。另测 B 的累计跨度不明却不阻塞 C，空事件时间改用有效本机接收上界，同秒、缺回合开始、继承和不可验证时基不放行。两顺序都核对重新打开核心库、无变化扫描、迟到证据和独立线程，核实抑制与待核有不同的覆盖结果。加父会话记账而子线程执行的无 ID 用例，执行线程命中应抑制，父线程和未知客户端行不得代作证据。去掉任一事实或客户端谓词时测试必须失败。迁移改动沿用任务 3 的 L3 矩阵，按最终内容复核受影响项。
- **验证级别。** L2。

```sh
scripts/run-go-test.sh ./internal/store/... -run 'Telemetry|Settle|Ownership'
scripts/run-go-test.sh ./internal/usage/... -run 'Session|CrossClient|Telemetry'
scripts/run-go-test.sh ./internal/telemetry/...
make vet
```

## 5. `no-withdrawal-replay`

- **内容。** 在现行入口实现[逐笔合并和响应账本](architecture.md#不撤回与脱离)。事务内更新历史、别名、请求事实、运行绑定、派生汇总和检查点，处理重放标记的代际清除。语义待核保存已计量与逐项证据，同时提交已读游标和已证独立项，计量覆盖为 partial。读取失败、取消或提交回滚时保留旧游标与已提交事实。工具和信号仍按来源重建。
- **文件。** `internal/usage/usage.go` 的 publishPrepared 和清理路径、`ingestion_statements.go`、`codex_response_ledger.go` 的 publishCodexResponses、retireMissingCodexRepresentations、settleCodexResponse、codexDigestsForSource、publishCodexLedger，`internal/store/source_coverage.go` 的部分覆盖处理、`cmd/agentdeck` 的诊断输出验证与对应测试。
- **测试要点。** Codex、Claude、Antigravity 验证缺失、缩短、改写、原键恢复、同键修订和强制重放。原生响应唯一表示被删、另一副本接手、双写、继承改判和 Guardian 分别核量。覆盖唯一测量执行缺席但仍有合法零量或冲突 Guardian、raw proof 保持活跃，历史执行维持 measured 与总量。迟到 Guardian 不复计，原路径及脱离路径都可找到原响应摘要。缺合法向量的原始 Guardian 继续由主线拒收。旧式无 ID 累计改变后不能凭同回合自动换键，旧回合待核且新回合仍提交。用 `usage diagnose --format json` 核对 `usage_evidence_conflict`，这不进入来源失败词表。截断与升级同轮、再次扫描不读正文也不自动重试、纯追加、旧键恢复、迟到证明解除待核和重启逐笔验算。验证两个候选关联同一旧键时能分别读回，清除一条保留另一条及部分覆盖，拒绝按过期证据版本清除。新 CLI 用例命名 `TestUsageDiagnoseEvidenceConflictAndStoredCoverage`，核对诊断 JSON、已读上界与欠证覆盖相互独立。恢复整源删除或绕过响应保留均须触发失败。
- **验证级别。** L2。

```sh
scripts/run-go-test.sh ./internal/usage/... -run 'Detach|NoWithdrawal|Reset|Mutat|MissingSource|Rebuild|CodexResponse|Ledger|Guardian|Correction|Replay|Diagnose'
scripts/run-go-test.sh ./cmd/agentdeck -run 'TestUsageDiagnoseEvidenceConflictAndStoredCoverage|TestStoredOnlyCoverage'
scripts/run-go-test.sh ./internal/store/... -run 'Telemetry|Ownership'
make vet
```

从包装器日志确认新增 `TestUsageDiagnoseEvidenceConflictAndStoredCoverage` 与两个既有 `TestStoredOnlyCoverage` 顶层用例实际执行，覆盖断言通过后才记录验证成功。

## 6. `quota-descriptors`

- **内容。** 在额度包里为 Codex、Claude、Antigravity 各登记一份只读描述：探测来源、形态号、形态不符时的失败分类。取值从现有代码抄录，不新造词，不改探测、调度、身份和展示。
- **文件。** `internal/quota/` 下新增一个描述文件及其测试。
- **依赖。** 任务 1。
- **测试要点。** 每个启用额度的客户端都有描述；描述里的失败分类都是现有词表里的值；OpenCode 没有描述；现有额度测试不变。
- **验证级别。** L1。

```sh
scripts/run-go-test.sh ./internal/quota/... -run 'Descriptor|Capability|Registry'
make vet
```

## 7. `format-recognition`

- **内容。** 为三种文件型现有格式实现 `Recognize`。用量域和会话域在准备阶段随流式读取判定：`Unrecognized` 的来源不发布、不前进游标、标记部分覆盖，并作为被记住的失败保存，文件或修订变化后重新判断。新增原因 `source_format_unrecognized`，进入来源问题、`doctor` 的来源检查和 Go 导出的健康词表，同时把该值加进 Swift 的原因集合以保持词表核对通过。来源行的 `format_id` 在识别后写入。
- **文件。** `internal/ingest/` 的登记、`source_failure.go` 与失败缓存；`internal/usage/` 和 `internal/session/` 的来源准备路径；`internal/doctor/`；`cmd/agentdeck/` 中依赖原因值的分支；`desktop/fixtures/v1/health-vocabulary.json` 与导出它的代码；`apps/macos/AgentDeckShared/DesktopWire.swift` 的原因集合。
- **依赖。** 任务 5。
- **测试要点。** 每种格式的识别、未定和无法识别各有夹具。覆盖前导 event_msg 后半行元数据续写、越过首批预算、无 requestId、相同 type 异构、混合有效行、压缩错误优先及新增格式解缓存。零字节与纯空白明文须完成两域覆盖，无格式告警、无用量、增长可再识别，空压缩文件和非空白半行保留原判定。夹具同时放已达到等待期的无关 OTel，证明空明文不阻断结算。按 CLI 标本断言文本通道、JSON 顶层 partial 和 scan 的 NDJSON 终态。无法识别的来源保留原有事实和游标；同一代际第二轮不重读；修订变化后重读；之后被识别时只计一次；`watch` 不进入待重试；两个域各自报告。原生选择 `-only-testing:AgentDeckSharedTests/DesktopWireTests/testEveryHealthValueGoEmitsDecodesUnchanged` 和 `-only-testing:AgentDeckSharedTests/DesktopWireTests/testHealthCheckPrivacyAssertions`。用 [real-corpus.sh](../../../scripts/real-corpus.sh) 克隆冻结语料，对 2,305 个 Codex、4,918 个 Claude、120 个 Antigravity 来源核对零误报，这一步在本任务内完成并记录来源数与结果。
- **验证级别。** L2。

```sh
scripts/run-go-test.sh ./internal/ingest/...
scripts/run-go-test.sh ./internal/usage/... -run 'Recogni|Unrecognized|SourceIssue|Failure'
scripts/run-go-test.sh ./internal/session/... -run 'Recogni|Unrecognized|SourceIssue'
scripts/run-go-test.sh ./internal/doctor/... ./internal/watch/...
scripts/run-go-test.sh ./internal/desktop/... -run 'Health|Vocabulary'
scripts/run-go-test.sh ./cmd/agentdeck/... -run 'Scan|Doctor|SourceIssue'
scripts/run-go-test.sh ./internal/store/... -run 'Coverage|TelemetryInventory'
make vet
```

## 8. `health-unrecognized-copy`

- **内容。** 按[健康页标本](ux/menubar-health.md#渲染标本)接入双语原因和现有分组。T1 按自身门禁装配；T3/T5/T7 的共享菜单栏原型先合 T5，不能倒推 T1 必须等 T5。
- **文件。** `apps/macos/AgentDeckApp/DesktopCopy.swift`、`Localizable.xcstrings` 与 `apps/macos/AgentDeckAppTests/MenuBarViewModelTests.swift`。
- **依赖。** 任务 7 和最终 UX 评审通过。
- **测试要点。** `-only-testing:AgentDeckAppTests/MenuBarViewModelTests` 中核对单组、混合、回退、恢复。T5 尚未装配时，420 pt 隔离原生比对 12 个用例的健康卡片、警告点和行为，旧服务商页脚及竖线按当时原生契约。T5 装配后比对整个页脚，确认只有靠右健康入口、没有摘要或竖线，同时移除仅 T1 场景预览旧结构的三条 CSS 并重跑 T1 标本检查。
- **验证级别。** L2，另需原生渲染比对。

## 9. `adapter-conformance`

- **内容。** 建 `internal/ingest/adaptertest` 契约测试套件，只经公开的扫描入口操作。为三个现有客户端提供夹具并跑通全部检查，另用只存在于测试里的 `db-session` 与 `sidecar` 适配器各跑一遍。夹具包含 Codex 同时写出 `item_completed` 与 `response_item` 的来源（AC10）、Codex 明文与压缩互换、归档副本、Claude 带与不带 requestId 的记录、Antigravity 原生根与 ACP 根的副本。
- **文件。** `internal/ingest/adaptertest/` 及夹具；各域调用套件的测试文件。
- **依赖。** 任务 7。
- **测试要点。** 增补同大小更新、同谱系 WAL 后续提交仍可交旧快照、部分枚举不标缺席、完整差集仅一次、首次空库登记后关闭进程并成功接首批、同谱系最后成员消失、零成员捕获后换库回滚、零成员捕获后同库 WAL 新写留到下一轮、换库同号、同库恢复、无证据隔离、取消、提交复验失败、重启、令牌不等、双域和单域缺行、伴随文件证据迟到与幂等清标。使用假快照及事务替身检验 T1 契约，空域夹具验证 0 条成员检查点及游标、独立容器复验必经、按登记版本和代条件提交。T2 接入真实覆盖表、会话逻辑游标独立表和会话库待办后复用相同用例。其余检查见[架构](architecture.md#契约测试套件)。假适配器覆盖 StableKey、DriftingKey 及 SameExecution、Independent、Unproven；规定相同证明下不反复处理，后续独立项继续推进。测试用适配器登记后，核心代码不为它们新增按客户端分支。
- **验证级别。** L2。

```sh
scripts/run-go-test.sh ./internal/ingest/...
scripts/run-go-test.sh ./internal/usage/... -run 'Conformance|Adapter'
scripts/run-go-test.sh ./internal/session/... -run 'Conformance|Adapter'
scripts/run-go-test.sh -race ./internal/ingest/adaptertest/...
make vet
```

## 9a. `opencode-conformance`

- **内容。** 按[OpenCode 的单槽登记与两条轴](architecture.md#opencode-的单槽登记与两条轴)补公共注释和替身契约。
  通用接口、键编码、其他数据库适配器和已完成任务 9 的验收保持不变。T3 任务 3 交付实际准入，T3 3a
  交付实际历史页、历史成员完成及当前定稿类型和接线；T2 6a/6b 交付持久写入口。本项不更改其实现。
- **文件。** `internal/ingest/logical_snapshot.go`、`internal/sourceid/key.go` 的相关注释；
  `internal/ingest/adaptertest/contract_test.go` 与同目录的独立 OpenCode 合同夹具。不改通用签名或键校验。
- **依赖。** 任务 9。用假结果和事务替身验收，不等 T2 6a、6b、T3 3a 或任务 10。
- **验收。** 保留不同定位段的通用键编码判断，不把它当 OpenCode 换库应换键的证据。用固定槽 `L` 的
  A→可读 B→A 夹具证明同原生 ID 的来源、会话和记录键不变，同键只计一次，独有键正常入账。轮内换对象
  拒绝、跨轮可读替换正常准入、不完整当前名单不判缺席；无成员时独立复验容器，且会话域零占位。
  单独断言历史页只提交事实和位置、旧轮收据只有经新轮令牌条件才可确认历史成员、当前定稿校验同一读视图
  与前态指针后切换。三种结果不得彼此冒用，也不得当作通用整成员完成。
- **验证级别。** L2，按假适配器检查公共类型及集成接缝。

```sh
scripts/run-go-test.sh ./internal/sourceid ./internal/ingest/adaptertest -run 'LogicalKey|DBSessionInterfaceConformance|OpenCodeContract'
scripts/run-go-test.sh -race ./internal/ingest/adaptertest -run 'DBSessionInterfaceConformance|OpenCodeContract'
```

## 10. `corpus-reconciliation`

- **内容。** 验证 AC1、AC2，复用任务 7 未变输入的 AC4 证据。仅在冻结快照 `20261210T042849` 克隆上执行。主控将构建 SHA、语料摘要、各路径计数和差异依据记入本专题评审记录，不记录正文或本机路径。
- **依赖。** 任务 9。验证级别为隔离语料验收，不替代 A1 联合验收。
- **隔离。** 用临时 HOME、TMPDIR、显式 --state-dir 及验收二进制的 AGENTDECK_ACCEPTANCE_ACCOUNT_HOME，固定时区与配置，禁用真实来源。仅操作本轮克隆。保持来源绝对路径、物理身份和时间戳不变，在同一临时来源根下串行切换独立状态副本。封存数据库前关闭本轮进程并处理 WAL，长跑用 `caffeinate -s -i`，只停自己启动的 PID。

### 步骤和判据

1. 令 AGENTDECK_CORPUS_ROOT 指向冻结库，DEST 为不存在的临时子目录。下列命令仅验证和复制输入，不产生扫描结论。

```sh
scripts/real-corpus.sh verify 20261210T042849
scripts/real-corpus.sh clone 20261210T042849 "$DEST"
```

2. 用已核对提交的 v0.10.0 验收构建在克隆上运行 `scan --format json` 至双域完成，再做一次无变化扫描确认稳定，记录两库 schema、解析修订、来源集合与检查点摘要，封存这一份状态 S。v0.9.0 只可用于制备 S，不能直接作为对照起点。
3. 复制 S 为 U0、U1，分别用 `24b081e1` 基线和候选打开并执行首扫。通过同一验收插桩记录各域实际读正文的来源键、原因及字节量（区分发现、前缀核验和解析）。要求集合相同、无额外升级重读。不得用 imported=0 推断没读。缺少可观测读集时不得判 AC1 通过。
4. 在相同输入上另建两个从未初始化的空状态目录 N0、N1，分别以两构建执行统一扫描，确认新建两库。核对 U 与 N 的共同可见明细；只有 S 中已存在而输入不再可见的历史单列保留，不把空库缺项当作撤回依据。
5. 对隔离源一次性追加已知期望的合法 Codex 和 Claude 记录，包含唯一新事件及重复记录，保存追加清单摘要。四个状态各自增量扫描，同一新键只增一次，重复键净增零。再用追加后的输入在两份新空库扫描，对照共同集合。
6. 四个已有状态各执行两轮 `usage rebuild` 和 `session rebuild`，每轮后读取提交结果和事件差集。比较相同历史下增量与两轮重放，第二轮净新增、更新和替换为零。任一域失败、意外部分覆盖或重读集合异常都单列，不用上一轮结果冒充本轮成功。
7. 每步以客户端、原生事件日期、模型、会话联合分组，核对事件键集合、各 Token 列、会话归属、重复数、不可识别数及来源重读集合。映射更正须逐笔给出旧新键摘要、原因与差值。除已证实规则差异外要求逐项相等，未解释差异阻断验收。

## 11. `contract-reconciliation`

- **内容。** 专题收尾时把已交付的规则写回稳定契约：来源身份与格式登记、按格式的修订、无法识别来源的原因与处理、不撤回与脱离、归属带客户端，明确以逐观测替代取代按会话整批撤出的旧口径。更新使用手册里来源问题原因的说明。
- **文件。** `docs/specs/cli-design.md`、`docs/specs/cli-manual.md`。`docs/status.md` 与 `docs/README.md` 在获授权的集成时由版本契约同步，不在本任务内。
- **依赖。** 任务 10、任务 9a，以及任务 1 至 9、9a 的评审和证据门禁。
- **验证级别。** L0。

```sh
python3 scripts/check-docs.py
bash scripts/check-topic-docs.sh versioned-client-adapters
git diff --check
```

## 12. `otel-undercount-wiring`

- **内容。** 将第一段纯规则接入 Codex 观测入库、日志发布、普通结算和逐线程重判。按[遥测替代判据](architecture.md#遥测替代判据)处理无响应 ID 的确定缺失、代表与暂缓。任务 4 中无 ID 的续写时间门槛只保留给旧式日志。迁移分页播种历史，核对停止与唤醒、账本和覆盖、备份恢复、状态及诊断，按[补计调度](architecture.md#otel-补计调度)验证争用、回滚和恢复。任务 12 负责同步稳定设计、手册与发版说明，说明旧终态重判、确定缺失补计、歧义待核、标记移除和升级影响。
- **提交边界。** 迁移与播种、执行准入、响应账本、历史合并、改键与来源脱离、观测入库和发布唤醒须在同一提交交付，避免只改变历史或准入而遗漏账本载入。
- **文件。**
  - `internal/store/{store,migrations,codex_recount*,telemetry*,source_coverage}.go`、`internal/store/storetest/` 及故障注入用例。
  - `internal/usage/{codex_history,codex_response_ledger,usage,telemetry_execution,request_facts,quota_sample,session_quota}.go`、`internal/telemetry/{config,journal,receiver,reconcile,status}.go`、`internal/backup/backup.go`、`internal/doctor/doctor.go`、`cmd/agentdeck/telemetry.go` 及相关测试、`internal/scanruntime/codex_recount_test.go`。
  - `internal/desktop/serving_schema.go` 及兼容测试、`desktop/fixtures/v1/`、`cmd/agentdeck/testdata/snapshot-performance/`、`apps/macos/AgentDeckShared/DesktopWire.swift`、`apps/macos/AgentDeckTests/`、`apps/macos/AgentDeckVerification/main.swift`。
  - `docs/specs/cli-design.md`、`docs/specs/cli-manual.md` 与本版发版说明。
- **依赖。** [第一段纯规则](reviews/otel-undercount-rules.md)、T1 含改键修复、I3 普通结算。装配时在 T2 逻辑页和 T7 额度迁移之后登记 `CodexRecountSchemaVersion`，同步核心、发布、桌面与恢复契约。
- **测试要点。** 双向到达、迟到投影、旧式与导入负对照、缺额、停标、续批和重启。验证正常接收、纯待定、硬错、提交前取消、提交结果未知及后续确认，逐键核对已提交前缀、未消费段、两处通知与无输入恢复。按[性能条款](requirements.md#otel-补计调度验收)核对冻结无转计入的安静重测有效样本（空闲率 ≥75% 且配对合格）。有转计入与高碰撞跨线程投影沿用此前正式矩阵，仅核对 WAL 持锁与驱动最大值各 ≤500 ms、正常接收和桌面完整读无 BUSY 外泄，不再重测。
- **真实数据验收。** 沿用任务 10 的冻结语料与隔离规则，从未经本版中间迁移的 v0.9.0、v0.10.0 原始升级快照各验一次。固定同一份来源字节，分别在独立克隆先跑未含本项的对照，再跑候选。以冻结观测与日志原文独立建立预期清单，逐键对照，按归属与执行线程、模型、UTC 日、客户端版本汇总。两臂只允许预期补计差额，其他事件不变，核对等待项、重复与撤回。报告只含计数。测量核心迁移时单列 `telemetry_observations(lower(thread_id), state)` 表达式索引建立耗时。
- **验证级别。** L3（迁移、并发与持久性）。下列为受影响包与 CLI 选择器，修复和评审轮只选相关用例。评审通过后在本地跑受影响整包和相关竞态检查，并核对 vet。托管 macOS CI 覆盖 `DesktopWireTests`、`DesktopRefreshCoordinatorTests`、`EmbeddedHelperRunnerTests`、`AgentDeckVerification` 和 `desktop/fixtures/v1/verify.swift`。普通整包与竞态检查都要显式给出超时。下列命令适用于当前分支，装配后按合入后的 Makefile 和测试包装器传入超时。

```sh
scripts/run-go-test.sh -timeout=20m ./internal/store ./internal/telemetry ./internal/desktop
scripts/run-go-test.sh -timeout=20m ./internal/usage
scripts/run-go-test.sh -timeout=20m ./internal/backup ./internal/doctor ./internal/scanruntime ./internal/session ./internal/sessionorigin
scripts/run-go-test.sh -timeout=20m ./cmd/agentdeck -run 'Telemetry|Doctor|ServingSchema'
# 评审通过后的 L3 检查
make test-race GO_RACE_TIMEOUT=75m GO_RACE_PACKAGES='./internal/store/... ./internal/telemetry ./internal/desktop ./internal/usage ./internal/backup ./internal/doctor ./internal/scanruntime ./internal/session ./internal/sessionorigin ./cmd/agentdeck'
make vet
```

## 覆盖核对

| 需求 | 任务 |
| --- | --- |
| G1 来源身份 | 1、3、4、9a |
| G2 格式登记 | 2、7 |
| G3 游标 | 2、3、9、9a |
| G4 重放 | 2、5、9、9a |
| G5 去重边界 | 4、5、9、9a |
| G6 未知格式 | 7、8 |
| G7 额度登记 | 6 |
| G8 下游接口 | 1、2、3、4、5、9、9a |
| AC1 | 10 |
| AC2 | 10、12 |
| AC3 | 4、9 |
| AC4 | 7、9 |
| AC5 | 4、5、9、12 |
| AC6 | 4、5、9 |
| AC7 | 2 |
| AC8 | 6 |
| AC9、AC10 | 9 |
