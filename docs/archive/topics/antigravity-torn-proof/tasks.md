---
status: historical
retired: 2026-12-16
created: 2026-12-11
updated: 2026-12-15
---

# Antigravity 残片证明与本轮扫描提示

来源为 `ad-antigravity-torn-line-residual-cases`（Lane B）。[需求](requirements.md)、[架构](architecture.md)与[菜单栏终版](ux/menubar.md)限定实现范围。本专题只增加一处可见说明，复用[共享原型](../../../../prototype/README.md#菜单栏本轮用量汇总)。菜单栏只接收本轮汇总，不能读取日志或证明。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| ux/menubar.md | [x] | [x] |
| architecture.md | [x] | [x] |
| tasks.md | [x] | [x] |

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `proof-record` | [x] | [x] |
| 2. `schema-41` | [x] | [x] |
| 3. `serving-compatibility` | [x] | [x] |
| 4. `portable-proof-removal` | [x] | [x] |
| 5. `prefix-validation` | [x] | [x] |
| 6. `publication-coordination` | [x] | [x] |
| 7. `usage-publication` | [x] | [x] |
| 8. `session-publication` | [x] | [x] |
| 9. `scan-entrypoints` | [x] | [x] |
| 10. `proof-acceptance` | [x] | [x] |
| 11. `round-observation` | [x] | [x] |
| 12. `menubar-notice` | [x] | [x] |
| 13. `native-acceptance` | [x] | [x] |

## 执行边界

分解依据为需求 `cb4d368c`、菜单栏终版 `7e948681` 和 `7306e17c` 修订的架构 `c25bd471`。以下 R1–R9 指[需求验收](requirements.md#验收)的九组，§ 指[架构](architecture.md)章节。每项须在文档集及所列前置任务通过相应评审和门禁后开始。1 与 2 可各自起步，3、4 分别承接 2。7、8 共用 5、6 的约定，9 才向生产入口提供能力。11 在 3 后串行修改同一 Swift 协调器，12 承接 11。10 汇合存储、采集与运行时，13 汇合 10 和 12。实际基线变更时先核对文件交集、版本常量、测试前提和已审语义。相同文件串行落地，不用中间提交独立安装、升级或发布。

- 版本基准为 `40f9d528:docs/topics/v0-10-0-contract/tasks.md`，联合验收第 8、11、13 项的交集由 10、13 交给版本主控复核。仅本专题占用 Core Schema 41。其他成员的 40 是各自基线。遇版本冲突交回裁定，不自行顺延。保持会话 schema 1、Antigravity 读取规则 6、现有解析版本归属、计价、wire、清单和 App Group 协议。不得把支持 schema 41 等同于信任所有旧发布。
- 每项限列出的文件、同包直接对应测试及必要的合成夹具。新增文件名为建议落点。共享代码由对应项负责，验收项仅补验收测试和合成样例，发现偏差回到责任项。禁止改源日志、猜测缺失调用和金额、扩展枚举或访问权限、增加共享账本、修改客户端配置、改价格或会话检索规则、处理另案的五类损坏证据。保持命令、公共字段、警告、退出码及双域独立结果。没有新设置、Widget、通知、下钻或后台任务。未声明的契约或界面变化先回到设计评审。
- 本分解不授权实施、真实数据访问、真实迁移、清除、恢复、降级、联网、系统设置变更、安装或发布。下列命令用于相应工作获准后。仅用临时私有 HOME、合成机器身份、假凭据、隔离状态根与受控来源。隔离库的迁移、故障与还原须先确认全部路径及程序身份，使用可丢弃副本和空恢复目标。禁止借用真实库、客户端、凭据或生产副本。合成反例标明可达性，不能据此认定真实客户端缺陷。

### 验证约定

第 3、11 项的 Swift 定向验证使用下列函数。每次在项目原生构建锁内运行，沿用隔离测试配置、配套 helper 和产物清理约定。

```bash
agentdeck_torn_swift() (
  set -euo pipefail
  root= action=test
  if [[ ${1:-} == verify-fixtures ]]; then
    action=run
    shift
  fi
  root=$(mktemp -d /private/tmp/agentdeck-macos-swift.XXXXXX)
  trap 'rm -rf "$root"' EXIT
  mkdir -p "$root/home" "$root/tmp"
  export HOME="$root/home" CFFIXED_USER_HOME="$root/home" AGENTDECK_TEST_HOME="$root/home" TMPDIR="$root/tmp"
  export CLANG_MODULE_CACHE_PATH="$root/modules" SWIFTPM_MODULECACHE_OVERRIDE="$root/modules"
  if [[ $action == run ]]; then
    set -- desktop/fixtures/v1/snapshot-{complete,partial,empty-client,legacy,schema-ahead}.json
    swift desktop/fixtures/v1/verify.swift "$@"
    set -- AgentDeckFoundationVerifier "$@"
  fi
  swift "$action" --package-path apps/macos --scratch-path "$root/swift" "$@"
)
```

按[项目规则](../../../../.agent-instructions/project-rules.md#testing-and-verification--测试与验证)逐项记录候选提交及相关内容摘要、环境、命令、命中用例、观察和未验证项。下文新增的测试名前缀是实现要求。零命中须修正选择器。开发、修订和评审只做列出的定向检查及受影响格式、静态检查，测试不得联网。Go 使用仓库包装器。Swift 使用隔离测试 HOME、私有构建目录与配套 helper。

- L0 文档运行 `python3 -B scripts/check-docs.py`，含文档结构、链接、专题发现、`make check-whitespace` 与 `git diff --check HEAD`。不代表语义评审或证据门禁通过。
- L1 局部行为用定向测试。L2 共享解析、持久化与协议另需受影响子系统回归。L3 在 L2 上按实际风险加迁移、并发、隐私、构建与隔离运行验证。整体按 L3。相关最终改动评审通过后才扩大验证一次，Go 核心变更用 `scripts/run-go-test.sh ./...`，并发路径用 `scripts/run-go-test.sh -race ./internal/ingest ./internal/usage ./internal/session ./internal/scanruntime ./internal/store ./cmd/agentdeck`，结合 `make vet`、`make test-macos-app`、`make check-privacy`，按构建影响选 `make build-all` 与 `make check-arm64-size`。同提交同环境等价 CI 计入，复用未失效证据。L4 `make release-verify` 仅属另行授权的发布预检。
- 单域先行用实际 `usage.Service.Scan`、`session.Scan` 和各自重建入口，显式提供获准能力。全局 `--scope` 只改等待与呈现。每组新根，同根开两库，用 `internal/ingest/antigravitytest/fixture.go` 和真实扫描形成检查点。逐轮核对结果、警告、持久事件与分类、可搜文档、检查点、证明和失败状态。不得手填证明、检查点或篡改 inode 来证明可达。畸形编码和异常库结构仅供拒绝测试。

## 任务边界与定向验证

### 1. proof-record

无任务前置，L2。§1、§2、§7 编码与 ID，支撑 R1–3、R6–7。限 `internal/ingest/antigravity_proof.go` 及测试。实现不访问库的记录编解码与发布判定，供两端复用。P 是当前发布，E 至多一份，只指向另一端指定旧 P。

- 逐字段遵循格式 1 的大端布局、用途前缀与长度编码。绑定域、受管根及实际库身份、逻辑来源与会话、选中日志的完整设备号和 inode。仅存摘要，不存路径或账号。使用非零随机 ID，不以 ID、时间或游标排序。严格分离原前缀摘要与哈希内部状态。
- `scripts/run-go-test.sh ./internal/ingest -run '^TestAntigravityProofRecord'`。验证独立期望字节、159/288 字节往返与 NULL。拒绝非 BLOB、错长、尾随、未知版本、错域或标志、零 ID、非正或越界游标、绑定及行摘要矛盾、干净边界越过当前 P 或等长异摘要。对端旧游标可长于改写后的文件。目标换代只令 E 无法命中，坏记录不解除本端旧保护。依 §2.1 状态表逐项判定保留、换代、撤销和禁止转签。

### 2. schema-41

无任务前置，L3。§4 专列和版本迁移、§7 升级，支撑 R3、R7。限 `internal/store/{store,migrations,schema_probe}.go`、相关建表和列校验、`internal/doctor/doctor_test.go`、`cmd/agentdeck/main_test.go`。不在这里启用共享读写。

- 新库和升级库均为 `usage_source_files` 与 `session_sources` 增加可空 `antigravity_proof BLOB`。状态锁下将核心 40→41 增列和版本同事务提交，`CurrentSchemaVersion=41`。会话经 `OpenSessions` 独立、可重入增列。存量及非目标行 NULL，不扫历史、不回填、不改事实、检查点或桌面 epoch。旧库只读缺列按 NULL 投影，不查询缺列、不迁移。拒绝核心 40 私加同名列或值、41 缺列、同名列类型或可空性错误，不删库。
- `scripts/run-go-test.sh ./internal/store ./internal/doctor ./cmd/agentdeck -run 'Test(AntigravityProofSchema|ConcurrentOpenersAddTheSessionColumnsOnce|StateMigrateTextAndJSONUpgradeSchema12|DoctorCLIReportsExactSchemaMatrixWithoutSQLLeakage|CheckOlderAndFutureSchemasAreSafeAndReadable|CheckUsageSchemaMatrixNeverLeaksSQL)'`。将新库模拟为 schema 12 的夹具须先移除新增的 antigravity_proof 列，再按既有降版准备步骤验证完整迁移；保留真实核心 40 上私加同名列的拒绝对照。检查新建、旧库只读无写、并发打开、事务中断回滚与重试、异常列、已存/支持版本和升级指引。用隔离旧 40 程序实际拒开 41，新程序拒开 42，均报 `schema_ahead`。旧独立会话入口没有这道核心门禁，不支持新旧写者混用。3 负责同步 Swift 上限，4 负责归档路径。
- 第 2 项同时维护以下旧库合成夹具。降版前先删除新增证明列，备份清单与未来版本拒绝对照分别取当前版本和当前版本加一。执行 `scripts/run-go-test.sh ./internal/usage ./internal/sessionorigin ./internal/quota ./internal/desktop ./internal/backup -run '^Test(RequestFactsLegacyReadOnlyLeavesEvidenceAbsent|RequestPricingReadOnlyCatalogWithoutFactsTables|Schema34ReadOnlyKeepsLegacyOriginUntilNormalUpgrade|QuotaIdentityReadOnlySchemaMatrix|SubscriptionLegacyProjection|ServingClaudeLocalQuotaSchemaRetainsCompatiblePredecessors|AntigravityBackupScrubsAndRestoresSchema39|RestoreQuotaIdentityCompactsExternalEmptyTable|AntigravityBackupRoundTripPreservesPortableOriginsAndHistory)$'`。保留旧版本的原行为断言，第 3 项另验兼容矩阵和金标，第 4 项另验备份中的证明清除。

### 3. serving-compatibility

第 2、3 项连续交付。第 2 项升级核心常量后只核验其限定的迁移用例，尚未对齐 Swift 和金标，不能宣称包级通过或单独合入主线。第 3 项负责完成以下配套修改后再验证两端。

- 更新 `cmd/agentdeck/serving_schema_contract_test.go` 的双端上限和报错期望，执行 `scripts/run-go-test.sh ./cmd/agentdeck -run '^TestNativeServingReaderSupportsCurrentCoreSchema$'`。
- 用 `AGENTDECK_UPDATE_FIXTURES=1 scripts/run-go-test.sh ./internal/desktop -run '^TestCanonicalFixturesAreReproducibleProducerOutput$'` 再生 `desktop/fixtures/v1/` 下的 `snapshot-schema-ahead.json`、`snapshot-complete.json` 和 `snapshot-empty-client.json`。用 `AGENTDECK_UPDATE_SNAPSHOT_PERFORMANCE_FIXTURE=1 scripts/run-go-test.sh ./cmd/agentdeck -run '^TestSnapshotPerformanceContractSyntheticCorpus$'` 再生 `cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`。关闭再生开关后各跑一次。相对于同一实现基线，只允许首份的核心支持值 `supported_count` 和后三份的核心版本 `count` 由 40 变为 41。保留计价等成员的字段，核对其他文件未发生变化。
- 更新 `desktop/fixtures/v1/verify.swift`、`apps/macos/AgentDeckVerification/main.swift` 和 `apps/macos/AgentDeckTests/DesktopWireTests.swift` 中的 schema-ahead 支持值为 41，保留未来版本 99。`apps/macos/AgentDeckTests/AppGroupSnapshotStoreTests.swift` 负责验证夹具解码和投影。
- 在 `apps/macos/AgentDeckVerification/main.swift` 和 `apps/macos/AgentDeckTests/DesktopRefreshCoordinatorTests.swift` 同步调整上限矩阵。断言上限为 41，接受 41→41、40→41，拒绝 31…39→41、41→40 和未来版本 42，保留历史矩阵及无关断言。执行 `agentdeck_torn_swift --filter 'DesktopRefreshCoordinatorTests/testServingAcceptsKnownSchemasAndRejectsUnknownFutureSchema'`，确认命中并通过。
- 执行 `agentdeck_torn_swift verify-fixtures`，依 [v1 夹具说明](../../../../desktop/fixtures/v1/README.md) 将五个相同输入依次交给独立脚本和 `AgentDeckFoundationVerifier`。再执行 `agentdeck_torn_swift --filter 'DesktopWireTests/testSchemaAheadFixtureDecodesVersionsAndHookRefusals|AppGroupSnapshotStoreTests/testWidgetProjectionPreservesCLIWireValuesAcrossCoverageStates'`，确认两项均执行并通过。若需使用 Xcode 测试宿主，沿用隔离脚本的锁、临时目录、定向选择和清理规则。

前置 2，L3。§4 桌面发布、§7 双端矩阵，支撑 R5、R9。限 `internal/desktop/{serving_schema,serving_cache}.go`、`internal/store/serving_generation.go` 的相关验证、`apps/macos/AgentDeckShared/{DesktopWire,EmbeddedHelperRunner}.swift`、`AgentDeckVerification/main.swift` 及对应 Go、DesktopWire、DesktopRefreshCoordinator 测试。

- Go 与 Swift 同一矩阵，Swift 上限同步为 41。仅增加 stored=40、current=41 一对。验 41→41、40→40，拒 39→41、41→40、未来版本及历史例外传递，保留每条历史分支。由 Go 生成可验证的完整 40 发布，仅升级库。helper 仍核对归属、类型、权限、大小、摘要、格式、内容、编译计价、信封和投影、根、两库 epoch、会话 schema、日期、日窗口、时区及读前后库身份。复用命中只标 `stale`，保留旧 schema、ID、代、双域 revision、日期和覆盖，不扫描、不改盘。验证 revision 差异及计价到期标旧、订阅按当前库重投影且失败仅影响订阅。
- 逐个破坏上述硬条件，含 v0.9.0 内容 2 缺当前版本 3 的会话树警告、计价指纹变化、损坏和缺失。拒用旧 ID，只读回退限当日已提交事实，`schema_ahead` 不回退。派生缓存仍严格校验，v1 导出和 App Group 快照不能作活跃发布。
- Swift 消费对应 helper 信封。合法同身份 40 全量遇 41 较窄首批、失败仍留旧日期、覆盖、旧数据标记和重试，合格 41 全量再替换。换身份或无合法旧数据走原加载、部分或首次失败。拒跨 schema 延迟安装及迟到 40 覆盖 41，单验队列释放和恢复竞态。
- `scripts/run-go-test.sh ./internal/desktop ./internal/store -run 'Test(ServingCoreSchemaCompatibility|AntigravityProofServing)'`，`agentdeck_torn_swift --filter 'Desktop(Wire|RefreshCoordinator)Tests/testServingSchema'`。两端逐格比结果，保留原校验与解码失败对照。

### 4. portable-proof-removal

前置 2，L3。§4 备份与退回、§7 升级，支撑 R3、R6。限 `internal/backup/backup.go`、`backup_test.go` 与同包定向测试。清除两库新列中的证明值并折叠清理结果只作用于备份的私有副本。新版 CLI 打开核心源库时仍可能先迁移。恢复校验清单实际核心版本及完整性，目标可扫描前再次清空，保留事实和本端前缀，沿原规则更新 epoch。

- `scripts/run-go-test.sh ./internal/backup -run 'Test(AntigravityProofPortable|RestoreRejectsUnsupportedSessionSchema)'`。对照仅核心、双库、旧归档缺列、版本不符、损坏和中断。检查源库前后、解包库、空闲页与 WAL，无可恢复证明。本项以隔离副本的非空哨兵验证物理清除，哨兵不作取证输入。10 再以真实扫描正例验证备份和恢复独立清除，不能靠全 NULL 输入通过。隔离 40 程序拒绝 41 归档。
- 退回优先选理解 41 且停用发借证的构建，写入清理失效授权，保留本端保护。旧程序路线只在隔离副本演练。用匹配的旧版将所选升级前备份恢复到单独的空目标，再把归档内容与当前状态对比。比对覆盖备份执行期间及之后的新增、修改和删除，不能只按清单创建时间筛选。禁止降低版本号、覆盖或自动降级。无法保证识别外部原身份逐字节回滚。

### 5. prefix-validation

前置 1，L2。§1、§2.1–2.2、§3 成本，R1–4、R6–7。限 `internal/ingest/{antigravity,antigravity_generations,ingest,rollout}.go` 中的身份、前缀与记录读取，及同包测试。沿用 `antigravityReaderVersion=6`，不改选源和解析结果。

- 优先本端有效检查点。仅同文件旧前缀不符且完整读取将因残片被拒时才可借证。先获候选再从零解析，在原流式摘要中同时核对 E 的干净边界与提供方当前 P，等长只核一次。按原字节包含 LF、空行及越过的残片，排除未闭合尾行，核对正游标、完整 LF、捕获范围和 SHA-256。不能恢复对端解析状态、跳过其游标、置真 `Append` 或 `PreservedPrefix`。禁止额外全读和缓存全文。
- 发 E 要求双方同规则的合格旧 P、同一物理日志、独立从零读得可识别记录、两个旧前缀均不延续、无残片、无冲突或待决校验。旧边界越过新文件、非 LF 或摘要不符表明不延续。即使全补回也不算干净。强读、元数据或解析版本变化本身不构成改写。借证只解除该一项拒收。其余不可识别、超限、完成证据异常及主备不合格照旧处理。
- `scripts/run-go-test.sh ./internal/ingest -run '^TestAntigravity(ProofPrefix|Torn|PrimaryFallback|SummaryHandoff)'`。反例含较短边界匹配而已发布尾部截断、同长改一字节、截在行内、同 inode 改名损坏、只剩残片。核对不同物理文件按首次读取、摘要交接与备用 256 MiB 上限，不伪造 inode 复用。无能力时原拒收仍有效。

### 6. publication-coordination

前置 1、2，L3。§1 身份、§3 全节，R2–3、R6–8。限 `internal/store/antigravity_proof.go`、`antigravity_proof_conn.go` 的已有句柄校验、点查与事务协调，`internal/store/{store,read_pool,perf_tx}.go` 中必要的开库、逐连接身份与租约处理，`internal/ingest/antigravity_proof_source.go` 的来源绑定及同包定向测试。只定义两域可共用的访问边界，生产装配归 9。

- 按 §1 和 §3 核验每条物理连接从首次路径解析、打开、池内空闲与跨轮复用到实际关闭和清理结束的身份。受管根、各级上级目录及主库的解析须保持稳定。正常写入、WAL 首读与轮转、检查点、侧文件重建及日志更替仍应可用。用共享池耗尽、同池其他租户仍在时本租约关闭、`run%41` 与 `runA` 两根和换根期间打开连接再恢复原路径的对照，核对私有读、普通批次与独占事务。已观察的错绑不能因路径复原而放行。写入被拒时两库不变，释放错绑连接后健康连接仍能提交。
- 每轮复核受管状态根与已授权的真实库文件。绑定逻辑来源、摘要归属、会话、所选物理文件，拒绝别名、换根、失效句柄、跨根同字节副本或裸 DB 推断。不能确认排他边界和全部写者遵约时禁用发借证。不找库、不建库、不迁对端、不修权限、不改共享超时。独立非等待读，缺库、缺列、锁忙、无连接即退回本端。
- 扫描锁在状态锁之前。全轮各批共用按逻辑来源的协调对象。普通两端写可并行，从修改前标记至实际提交或回滚，覆盖删除及撤销。准备时点查对端已提交 P/E 及有效性，立即释放。可能发借证先结束本端批事务，在无写者时独占来源，以新读视图复核同一行和失败状态，关闭后才开本端单来源事务，保护到实际结束。不得跨库保留事务、使用 ATTACH、持事务等待、在重试事务内回查对端或以保存点释放代替提交。竞争时先结束或回滚，事务外按原限额重备。重备前按架构 §3 做不持资源、事件唤醒、每轮累计不超过 2 秒的等待。
- `scripts/run-go-test.sh -race ./internal/store -run '^TestAntigravityProofCoordination'`。确定性屏障覆盖未提交、两次观察间换代或删除、普通批在写与双端争用、取消、忙锁、提交失败。断言无脏读、等待环、泄露或跨端回滚。每候选每次准备最多两次主键点查，禁止轮询或按步骤查询。记录峰值与释放，新增内存每在途来源常数。

### 7. usage-publication

前置 4、5、6，L3。§1–4，R1–4、R6–8。限 `internal/usage/{antigravity,usage,source_pipeline,source_identity}.go`、对应测试。覆盖普通来源分批、需发布用量的原生 Antigravity 来源独立提交、复用检查点的覆盖确认可分批、`scanFileMode`、强制重建、清理与重放。保持 `turn_id`、`codex_cumulative_json` 与原前缀格式。历史事件保留、按步骤去重和冲突处理不变。仅成功读取按 `Torn - Recovered` 汇总。

- 7、8 各自在本域落实本段。检查点读取、相等比较、upsert、复制和失效路径显式处理证明，事务内 `checkpointCurrent` 包含原字节。复核准备观察、根、来源代、主备、副本、摘要、用过的补回日志和完成证据，提交前再验。P/E 与本端数据同事务。借证失效放弃借证写，只有发证条件消失时可独立提交且不发 E。跳过不改 ID、不补空列。首发仅 P，无物理日志、仅摘要或零游标不发。完整验证后同边界同摘要同资格留 ID，推进换 ID，两者只可原样沿用仍有效的 E，不延长干净边界或改绑。真实改写、换源、撤销后再发、读取规则换代均换 ID。仅独立干净改写可新发 E。借证仅新 P，不转签。
- 清除、删除、移源、冲突、受限保留和待重放删除行或清空列，保留应受保护的本端前缀。用量冲突保留已核验事件却无新检查点时同事务撤旧授权。完全回滚无新发布，旧 P 可作恢复目标，失败未解除禁借出。用量重建仍保护旧前缀，可按同一资格借证或发证。
- `scripts/run-go-test.sh ./internal/usage -run '^TestAntigravity(ProofUsage|UsageKeepsSteps|UsageReadsATorn|ReadBytes)'`。核对同内容重建、追加、完整重放、冲突撤销、回滚、旧行合法追加、无证损坏重写和仅追加正常行仍拒收。增量 `source_unreadable`，重建 `usage_source_rebuild_failed`，失败不充作成功计数。

### 8. session-publication

前置 4、5、6，L3。§1–4，R1–4、R6–7。限 `internal/session/{antigravity,session,source_pipeline}.go`、对应测试。按 7 的两域共用规则独立实现 `ScanOptions`、批量与直接写、删除、`saveSource`、`restoreSources` 和重建。保留本端 `parser_context`。普通借证从零替换文档。显式会话重建按首次读取，不借不发 E，同内容成功也换新 P。来源失败恢复旧文档、元数据及前缀，新列置 NULL，保留摘要交接校验。会话从不贡献提示数字。

- `scripts/run-go-test.sh ./internal/session -run '^TestAntigravity(ProofSession|ProofHandoff|ReadBytes)'`。验证可识别的损坏重写仅会话重建可接纳、仅残片保留旧文档并报失败。实际搜索断言同路径异文件、备用转主、主消失转备用，主日志优先、备用资格与唯一补回窗口滚动遵原规则。旧步骤 1 文档退出，4、6 可查，补回才有 5，不能因借证失败另选文件。

### 9. scan-entrypoints

前置 7、8，L3。§3、§7 并发及监视，R1–3、R6–8。限 `internal/scanruntime/{scanruntime,serving,antigravity_cleanup}.go`、`cmd/agentdeck/{main,desktop}.go` 的调用装配、同包测试。覆盖常规全局、App 启动、`executeServingDiscovered` 全批次、重试、收尾核对和双域监视。只在原权限内且两库已验证时传递 6 的能力。用量重建仅在维护锁和授权下用已开或允许的既有库只读入口。会话重建、清除、恢复不借。裸服务、查询和无能力调用不自动寻找对端。

- 按 §3 跨轮重新绑定，核对分批、重试及降级路径。仅对端失效时保留独立合格的本端提交。本端写入身份不明则拒绝，回滚并释放已取得的保护，不能沿降级路径绕过写入资格。连接身份按架构 §3 以实际打开的主库文件判定：普通批有界换连接重开。最后一次核验仍无法判明身份时只拒收 Antigravity 来源，与证明无关的来源照常处理。核对两域返回可重试的 `source_proof_unverifiable`，同名 `source_unreadable` 另列，连接恢复后自动补入。
- `newWatchCommand` 的 `watch --domains usage` 从入口不给会话能力，不取 E、不观察会话旧 P 发新 E。无库、已有库持新证和禁止访问分别监测会话库、WAL、SHM、journal 的打开与创建尝试，包括只读、预热、重试及跨轮复用，均为零且无库仍缺失。合法追加可用，无法取证时拒收损坏改写、保留旧发布。恢复权限后正常扫描核验已有证据收敛。独占监视漏见的改写不保证事后补证。
- `scripts/run-go-test.sh -race ./internal/scanruntime ./cmd/agentdeck -run '^TestAntigravityProof(Round|Watch|Race)'`。以屏障逐项覆盖 §7 并发组，含准备后换代、提交前删源或换主备、同时追加、读中又追加、双端分别提交失败与取消。验证 `SameGeneration` 和集合校验，最后通过观察后追加留待下一轮。对端稍晚提交允许本轮拒收，日志不变下轮可重试，`FailureCache` 不永久跳过且根级重试仍有界。核对失败域不撤销成功域，观测与单域降级无隐式扫描。

### 10. proof-acceptance

前置 3、4、9，L3。R1–4、R6–8 全组，§7 前八组。限 `internal/{scanruntime,usage,session,backup,desktop}`、`cmd/agentdeck` 的 `antigravity_proof*_test.go`、既有合成夹具与配套 Swift 测试。复用 2–9 未失效证据。新增跨路径断言用 `scripts/run-go-test.sh ./internal/scanruntime ./internal/usage ./internal/session ./internal/backup ./internal/desktop ./cmd/agentdeck -run '^TestAntigravityProofAcceptance'`。逐组保留以下可核对的观察。并按 §7 联合核对双向收敛、普通双域并行、外部日志更替及 §3 成本上限。可观察错配须有拒绝证据。两次观察间无痕切换只核对保证边界和风险披露，不据可见错配的测试声称能检测所有切换。

1. R1 严格用需求 A、K、B 与调用顺序。双方 A 183/183，K+A 220 仅用量、仅会话、用量后会话三组，初始及干净轮均计 0。追加半 B 到 311，先行端先读，前两组另一端未调用。用量先行与双端组追加计 1、收敛计 0，会话先行组追加未调用量、收敛计 1。收敛与原样复扫均先用量后会话，已读端跳过，复扫均计 0。验干净边界 220 没有随 P 推进，接收方从头读；311/311 前缀一致，Alpha 一次用量且可查、Beta 不可查。另用新库按基线顺序追加后直接双端成功计 1。各组完整重写至 402/402，计 0，Beta 可查、总共两次用量。
2. R2、R6、R7 双向替换可见内容、不同步骤并追加残片和正常尾部，核对领先端再扫后仍不漏步、旧用量保留、文档更新。对照双方未见干净改写、仅共同 A 而本端 A+B 被截回、仅对端首见 K+A、仅会话重建、跨根、同字节重发新 ID、提供方尾部丢失及借证后反向引用。对端再接受残片也不能背书。原样和仅追加正常记录均拒收，旧数据、B 和受保护证明保留。恢复自身前缀或完整干净重写 K+A+B 后恢复，Beta 无重复。
3. R3、R4、R8 合并核对 7–9 的故障、重建、监视及三种真实异文件交接。会话重建成功不解除用量拒收。步骤 1 后新文件含 4、半条 5、6，查文档及用量 `turn_index=2,5,7`，重建无重复，未补回首次计 1、复扫 0。主日志有唯一可补回的备用步骤 5 时增加一次用量和文档，计 0。记录实际文件身份差异，同 inode 改名不是复用实证。
4. 以真实 40 旧行对照新建 41。无旧 P 的第一次干净改写只有 P，另一端仍拒不匹配的残片，不能事后补 E。双方各自已有 P 后再独立干净改写才可发 E。按 §2.1 逐次交换域，核对改写又改回、读取规则变化、两类同内容重建、仅追加、未闭合尾行与旧 ID 撤销。带真实 P/E 的单库及双库逐一验证 4，另用隔离的含证明恢复输入验证入口主动清除。核对停用发借证后的本端保护。沿用 3 的同组 Go/Swift 兼容矩阵。
5. 对照 §3 成本，普通未变和正常追加对端零查，记录候选点查、摘要边界、文件读取、提交和在途峰值。按 [ad-0zhl 归档记录](../../fixes/antigravity-read-bytes-untraced.md) 核对 `fc0eb426`，契约 `40f9d528` 已更正早期状态。运行 `scripts/run-go-test.sh ./internal/usage ./internal/session ./internal/scanruntime -run '^TestAntigravityReadBytes'`。两个消费者各按实际记录流返回字节累计，含跨根副本、证据重读、备用补回、冲突、关闭批次和发布重试、失败取消已读部分。前缀校验、锚点回看、发现探测及 SQLite 复制排除。核对轮次协调器隔离、关闭跟踪及 `read_calls/read_ns`，不得为借证另扫日志。
6. #139 本地修复 `f301d461` 将 `usage.ParserVersion` 从 15 升至 16，基线会话解析 6 与 Antigravity 读取规则 6 分属不同契约。本专题不改这些常量。以可达旧检查点触发无关解析版本重读，验证相同绑定、相同规则、全部旧前缀和提交资格均有效且边界未变时 ID/E 保留，不能仅因升版发 E、撤证或强制双域重扫。读取规则实际变化时拒旧证且保留本端保护。含 #139 的组合候选另跑 `scripts/run-go-test.sh ./internal/usage -run '^TestCodexChunk'` 及交互用例，原位可读的普通和压缩来源在完整区间对照（旧 100/100、原生 200/300、原生 300/600、旧 300/600）由 1,100 纠正至 600，分段与重建一致，未证实部分不推算，已接纳原生行不重复计忽略。删除或升级前迁走的旧差额可能冻结。未含该成员时只报本专题结果，向版本主控列明待验项。版本主控在实际组合提交重算两线交集、记录命令和结果，按契约第 8、11、13 项联合复核，不能以中间候选替代。

### 11. round-observation

前置 3，L3。R5、R9，§5.1–5.4、§7 M1–M4 与终版供数。限 `apps/macos/AgentDeckShared/{EmbeddedHelperRunner,DesktopWire}.swift` 的私有适配和协调器、`AgentDeckTests/{EmbeddedHelperRunner,DesktopRefreshCoordinator}Tests.swift`、`cmd/agentdeck/desktop_test.go`、`main_test.go` 与 `internal/scanruntime` 对应测试。使用实际 Go 编码器生成受控流，核对配套构建、命令、版本、事件形态与省略语义，不扩展 wire。

- M1 实际主刷新开始分配本地代与调用标识。v2 `desktop.bootstrap` 校验同次终态的 `terminal.data.round_id` 格式，并据该 ID 去重。v1 双域 `scan` 以同一受管进程、当前代和唯一末尾 `result` 关联，不要求远端轮号。M2 仅同一终态 `data.usage.state=completed`。M3 只取该对象 `changes.malformed` 正 Int64，缺失、null、字符串、布尔、小数、溢出、零、负数隐藏。App 只取 Go 终态合计，不另加批次、会话、重试、进度或历史计数。
- M4 已证实当前语义的配套 helper 中，`usage.source_issues` 非空数组为部分，空数组或确定按 `omitempty` 省略为无已报告问题。只传有无问题。旧版能力不明、类型错、部分标志无法解释或范围未知隐藏。不能只看 schema、顶层 partial、健康状态或会话问题。用量失败、未参与、未完成或分批共同失败即使带 3 也隐藏。
- 关联、行数与大小、顺序、完整性、归属和域状态一并核验。v1 在退出码和严格成功解码前提取观察，v2 在快照成功判定前提取。合法的会话单独失败含相符非零退出仍可带有效统计，保留原失败、警告、退出码和重试。无 publication 不凭计数构造成功。取消、超时、归属拒绝、截断、乱序、无终态和结算前重复冲突不采信。统计独坏不破坏合法快照；v2 一次结算后不因重复终态、进度或后续会话批次重结算，批次失败独立处理。
- 主执行器同代一次交付可选观察与原快照结果。实际新轮立即撤旧，无最短展示时间；仅收到可信新终态直接替换或清空。旧代迟到无效。合并、等待、排队未执行、只刷额度、旧快照和 CLI 独自消费都不启动新轮。无额外进程或查询。仅当前观察和去重标识留内存，退出丢弃。
- `scripts/run-go-test.sh ./cmd/agentdeck ./internal/scanruntime -run '^TestUsageRound(Streams|Coverage)'` 与 `agentdeck_torn_swift --filter '(EmbeddedHelperRunner|DesktopRefreshCoordinator)Tests/testUsageRound'`。两流逐项跑上述正反例及两个客户端 1+2、部分仍 3、仅会话问题、会话失败、用量失败、旧版未知与连续换轮。逐项对比原成功解码和公开结果。

### 12. menubar-notice

前置 11，L2，局部展示按 L1 定向核对。R5、R9，§5.4 及[终版文案](ux/menubar.md#文案)、布局和操作。限 `apps/macos/AgentDeckApp/{MenuBarViewModel,MenuBarSurfaceView,DesktopCopy}.swift`、`AgentDeckAppTests/{MenuBarViewModel,DesktopCopy}Tests.swift`。原型与标本只作对照。

- 扫描状态末尾、切换客户端之前、滚动区外显示。保留进度、失败和重试在前。用终版间距、次级底色、图标、字号及等宽数字，范围与结果同时出现，部分时第三行完整显示。按语言分组、英文仅 1 用单数，不缩写、不截断、不限单行。隐藏时连间距撤下，无徽章、悬停、关闭或下钻。换客户端、时段、页签、展开项目汇总及收起重开均不改数。完全重读按本轮结果显示。
- 会话失败时分别验本轮独立有效快照用自身日期、仅旧快照留旧日期、无快照留首次失败和重试。计数不能更新日期、范围、金额、覆盖或成功状态。沿用 `refreshAnnouncement` 一次礼貌播报原状态、范围、完整数字与单位及必要限定；不拼重试标题。静态顺序可读、图标隐藏、重试独立可聚焦，撤下不念零、重绘不补播。
- 在 `scripts/test-macos-app.sh` 的隔离环境、构建锁、测试宿主与清理条件下执行定向 `xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck -configuration Debug -derivedDataPath "$derived_data" CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= test -only-testing:AgentDeckAppTests/MenuBarViewModelTests -only-testing:AgentDeckAppTests/DesktopCopyTests`。断言中英文、1、3、长数、Int64 上界、部分与失败并存、隐藏和一次播报。空选择或仅共享层验证不能判定 App 通过。

### 13. native-acceptance

前置 10、12，L3。R5、R9、§7 原生边界及联合验收第 13 项。限 `apps/macos/AgentDeckAppTests` 的菜单栏验收夹具、`AgentDeckTests` 的受控事件对照和下节发布说明载体。使用现有隔离启动方式，禁止向产品加入舞台控件、验收开关和新的数据来源。

1. 核对[共享原型](../../../../prototype/README.md#菜单栏本轮用量汇总)与[终版 12 张标本](ux/menubar.md#可回放标本)。沿用树 `0f4b7372` 的 21 个相关文件。执行 `(cd prototype && node --test src/usageRound.test.js && node tools/menubar-specimens.mjs --usage-round --check && cd specimens/usage-round && shasum -a 256 -c SHA256SUMS)`。对照 complete、one、large、partial、sessionFailed、bothIssues、usageFailed、zero、running、restored，以及缺失、非法、未知、未关联、取消、仅会话的操作。英文窄宽页头既有溢出不在本次修复范围；旧目录切换提供方标本差异单列，不批量重生。网页状态区包含重试按钮，日期为合成值，不能证明原生朗读、焦点、真实供数或日期正确。
2. 仅在获准的可交互隔离 macOS 时段核验候选 Debug App、配套 helper、签名、独有标识、临时测试 HOME/状态根、隔离偏好及无 Widget 插件。按 `scripts/run-macos-acceptance-app.sh` 的隔离约束用独有未占用后缀启动，例如 `bash scripts/run-macos-acceptance-app.sh "$suffix"`，只用合成日志，不启用额度通知或网络。不能确认隔离、构建身份、桌面解锁或辅助功能条件时报告未验项目，不操作已安装实例或改系统权限。结束只退出本次进程，按 `bash scripts/run-macos-acceptance-app.sh --cleanup "$suffix"` 与脚本提示核对、清理本次副本、注册和私有根。
3. 实际启动恢复含兼容 40 快照无提示；启动扫描、手动点击、⌘R、后台文件变更分别取当前有效终态。两客户端 1+2 仅显 3，部分仍 3 带限定语，单会话失败或并存部分时复核 12 的三种日期与重试。失败重试立即撤旧。用量失败带 3、零、无可信终态都隐藏。换筛选、重复交付、重开无增量。另一客户端立即触发新轮撤 3，迟到旧终态不能恢复，新轮 0 隐藏。仅收到新终态可直接换 1。CLI 独自消费对有无提示均无影响，退出重启不补播。分别记录真实刷新路径与受控 v1/v2 注入路径，不能把模拟故障写成真实发生。
4. 中英文、明暗、280/420 宽度检验长数与部分说明完整换行、动态字号、下方滚动与重试可达性。实际键盘、焦点恢复和 VoiceOver 检验 12 的完整一次播报与独立重试。检查界面、日志、偏好、缓存、快照、通知和 Widget，新增统计不持久化，无来源问题明细、路径、账号、提示词、正文、证明或轮次明细泄露。按候选和场景分列原型、自动化、隔离原生和实际辅助功能证据。缺失的观察保持未验证，不以截图或编译补足。

**2026-12-15 裁决。** 上述第 2、4 条关于实际辅助功能、键盘导航与激活、焦点恢复及动态字号的验收取消，以 App 发出的只读 AX 通知核对播报内容与次数，保留鼠标重试验收；小组件动态隐私转入 RC 验收。

**验收结论。** 共享原型与 12 张标本、受控 v1/v2 事件、定向宿主测试及隔离 Debug App 分开核对。

- 产品树 `2161a19de054ea36012718224db76034a3ef0752` 标识最终原生候选的产品源码，也是隔离运行构建和宿主补测的共同基线。
- 隔离运行树 `03b067588578f67741b129965f5be1eb0507d6a4` 在产品树上加入验收环境补丁。该构建的正式原生复验通过此前待验证的 11 条，覆盖原生启动与由旧 helper 生成的兼容 Schema 40 快照、手动鼠标刷新零轮、⌘R 与后台正数轮、CLI 独自消费、真退出后换进程重启、首轮无快照时注入的会话库失败及重试入口，以及冷启动恰一次 AX 通知。鼠标零轮见旧提示撤下且只发更新状态，⌘R 零轮单独核对无计数播报。最终候选另在 4.07、4.08 补验英文暗色 420 宽度的长数 123,456,789 和完整的部分来源限定。隔离运行使用合成数据，抽查了 App 界面、偏好、缓存和发布快照，清理了副本、私有根和注册。既有 helper 收据和内部诊断照常保留。
- 宿主补测树 `f76adc4331be6d25828a481d206ed216e51df90f` 在产品树上加入定向 XCTest，实跑覆盖 Schema 40 启动恢复无旧计数重播及提示占高时的宿主内真实滚动（4.10）。

沿用旧树 `79de1633` 的静态界面证据另计 11 条。3.19、3.20、3.22、3.24 分别为客户端筛选、时段筛选、页签切换、收起重开不增加计数。4.01–4.06 为中文暗色 420、中文浅色 280、英文浅色 280 各自的长数及部分来源限定排版。4.17 为重绘、重开及切换筛选时不补播。

**覆盖边界。** 项目只有汇总和展开，无项目筛选，3.21 不适用。鼠标重试通过。动态字号、键盘导航及系统辅助功能按裁决未执行。4.10 在宿主内以四种语言和宽度组合驱动真实 `NSScrollView`，验证末项可滚达并点击；原指定 XCUITest 的跨进程手势和实际状态栏弹出层未验证，主控已告知此替代方式，用户未提出异议。仅有旧快照时的会话失败日期、部分来源与会话失败并存的三种快照状态和联合播报，以及失败终态带正数、重复或迟到终态、仅凭可信新终态换数，均有受控自动化覆盖，对应形态未做最终原生复验。原型十位数与 Int64 上界未做原生扫描，小组件动态可见输出待 RC，失败页头截断专项取消，面板重定位转独立工作。

## 稳定契约回写

13 核对全表、汇集 §6 差异与发布说明。核对 CLI 设计契约、使用手册和英文升级说明均写明受管根与上级目录稳定前提、移动或替换前关闭全部连接（含池中空闲连接）、无痕切换可能无法识别，以及 SQLite 正常侧文件轮转和外部日志更替仍受支持。最后任务通过评审且相关证据门禁满足后，由主控在专题收口边界据最终实现回写以下权威并做 L0、语义核对和受影响内容的评审与证据核验。不得用最后任务提前宣告专题或版本完成。

- [CLI 设计契约](../../../specs/cli-design.md) 的用量采集、会话检索、全局扫描、桌面快照、桌面应用、备份与设备迁移和 schema 历史。覆盖双方资格、重建差异、拒收与恢复、主备及补回、usage-only 边界、读取计量、M1–M4 与日期、41 和独立会话增列、快照方向矩阵、不可携带证明及旧写者限制。按届时最新历史顺延文档版本。
- [使用手册](../../../specs/cli-manual.md) 对齐中英文界面与共享原型，说明首次升级无证、何时重试有效、部分来源、统计范围、数据日期、备份、升级、旧版拒绝及退回风险。与其他成员叠加，保留各自的计价和读取语义。不得承诺识别所有 inode 复用或补齐缺失调用。
- 下节供版本主控按实际组合结果、相关提交和验证范围汇入英文发布说明，联合核对 #139 限制与计量回归。集成状态、装配、归档及发布按各自权限办理。专题期间不改全局状态，不将临时材料作为正式依据。

## 发布说明条目

### Bug Fixes

- The usage and session indexes can verify an eligible clean rewrite of the same Antigravity log before accepting a later torn append. Each index reads the log and commits its results independently. Calls and costs missing from the source remain missing.
- The menu bar shows a positive count of malformed records skipped across all clients when it can verify the current usage scan's completed result and source coverage. If a notice is shown and the usage result reports source issues, the notice explains its limited coverage. A verified usage count can appear alongside an independent session failure and its retry control. Any available data keeps its own snapshot date. The notice clears when the app starts its next full refresh. The app keeps the count for the current round and never saves or replays it. A scan seen only by the CLI leaves the notice as it was.
- Usage and session scan warnings now distinguish `source_proof_unverifiable` from an unreadable log. If verification identifies the wrong database, the writer rolls back that attempt and releases the connection. An ordinary batch can retry on a fresh connection and fails if it exhausts those attempts and still identifies the wrong database. An exclusive transaction does not use this retry path. If an ordinary batch exhausts verification attempts and the connection's identity remains unknown, that scan skips the affected Antigravity sources, keeps their prior results, and retries them automatically on a later scan.

### Upgrade and Compatibility

- Back up before any new-version App, CLI, or background process first opens the state database. Use the older CLI that normally opens the data you plan to upgrade. Run `agentdeck backup create ./pre-upgrade.adb` for the default state directory. For a custom directory, pass the same `--state-dir` you normally use, as in `agentdeck --state-dir ./daily-state backup create ./pre-upgrade.adb`. Decide before creating the archive whether to add `--include-sessions` for the existing session index and its checkpoints. The command leaves any existing archive with the same filename intact. A newer CLI can migrate the core database before taking a backup. Run `agentdeck --format json backup inspect ./pre-upgrade.adb` and confirm that `data.database_schemas["agentdeck.sqlite3"]` is 40 for a pre-upgrade Schema 40 backup. That field checks the database format. The create command selects the source directory. Existing checkpoints keep their local protection. Both indexes need eligible prior publications before a later clean rewrite can establish shared proof. A first read or session rebuild alone cannot establish that proof. A session rebuild starts with a fresh read, while a usage rebuild still checks the protected prefix.
- Keep the state directory, its parent directories, and the database files in place from the first path lookup until every connection, including idle pooled connections, has closed and cleanup has finished. A temporary path change reversed between checks can go undetected. Normal SQLite side-file rotation and external log replacement remain supported.
- `watch --domains usage` never opens or creates the session database or its side files and cannot borrow a session proof. A clean rewrite missed during usage-only monitoring may be impossible to verify later.
- Under Core Schema 41, a compatible Schema 40 desktop snapshot can remain visible as stale data until a qualifying new publication is ready. Identity, date, format and pricing checks still apply. Portable backups keep portable indexed facts and protected-prefix checkpoints for included databases and omit local publication proof.
- Builds supporting only Core Schema 40 reject Schema 41 core databases and archives. The separate session database remains at schema 1 and lacks that version check. Use compatible App and CLI writers for the same state directory. Prefer a build that still supports Core Schema 41. If you need to downgrade, restore the selected pre-upgrade backup into a separate empty state directory with the matching older build. Compare the restored data with your current state before switching. Check what was added, changed, or deleted while the backup was running and afterward. The manifest creation time alone is insufficient. Editing the schema number does not downgrade the database.

### Known Limitations

- Repeating a rejected scan or appending valid records alone cannot prove a rewrite. Restore the protected prefix, complete a clean rewrite, or retry when existing proof becomes accessible. File identity checks cannot detect every instance of inode reuse.
- If you start AgentDeck using two different paths to the same home directory, such as a symlink and its target, the first scan under the new path can count malformed lines that were already counted earlier. Duplicate source and session registrations remain in the database after routine scans. In the tested Codex and Claude samples, usage events, token totals, costs, and the number of sessions listed stayed the same.
- The separate Codex parser upgrade can correct proven duplicate deltas in sources still readable in place. Frozen deltas from sources deleted or moved before the first upgraded scan may remain in totals.
