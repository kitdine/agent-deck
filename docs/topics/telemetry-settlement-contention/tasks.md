---
status: active
created: 2026-12-19
updated: 2026-12-24
---

# 遥测结算与 SQLite 写入竞争：任务

2026-12-19 用户已批准[性能门槛和全客户端保留规则](requirements.md)，依据为 Beads `ad-v0-11-0-contract-assemble` 评论。按[架构](architecture.md)先验证非唯一索引。实现须等适用文档评审通过，表内任务尚未开始。以下 `TestI3…` 和测量参数为实施时须提供的定向入口。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| architecture.md | [x] | [x] |
| tasks.md | [x] | [x] |
| `ux/` | n/a | n/a |

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `lock-and-ownership-oracle` | [x] | [x] |
| 2. `indexed-source-evidence` | [x] | [x] |
| 3. `t2-writer-compatibility` | [x] | [x] |
| 4. `a6-independent-acceptance` | [x] | [x] |
| 5. `freeze-t4-baseline` | [ ] | [ ] |

### 1. `lock-and-ownership-oracle`

- 范围：`internal/store/telemetry_ownership_test.go`、`internal/store/telemetry_settle_lock_test.go`、`internal/telemetry/ownership_test.go`。锁定当前 EXISTS 的比较边界，区分旧同 ID 检查点和客户端限定事实。固定首次／重入以及同值权威事实接管（只计一份、净用量不变）的预期；将有证更正、仅检查点出现、来源删除单列，不能用旧版本的计数变化视为全部合法。仅在旧版复现未完成清单阻止新增、已有贡献保留的行为；模拟途中取消及外部写者提交，覆盖旧快照失败和保留写者的差别。
- 在旧头单独运行 `TestLateRolloutFileRetractsOnTheNextSettle`，以 `TestI3OwnershipCheckpointOnly` 复现已计入后仅出现检查点便扣量，记录前后键和各 Token 列。旧行为只作反例，不作为装配后的通过条件。T1/T2 修复时同步调整受影响的旧测试预期，装配后按任务 3 判定。
- 依赖：不等 T2 迁移。L1/L2 本轮定向验证：

```sh
scripts/run-go-test.sh ./internal/store ./internal/telemetry ./internal/usage -run 'Test(SettleTelemetry|I3Ownership|I3Deferred|LateRolloutFileRetractsOnTheNextSettle|PreparedRetractionProjectsAndRetries|TelemetrySettlementAndRetractionPreserveCompletedFileCoverage|UnreadableRolloutBlocksOnlyNewOTelOwnership|UnpublishedRolloutOfAcceptedInventoryBlocksItsThread)'
```

### 2. `indexed-source-evidence`

- 依赖任务 1，无需等待 T2 `settlement-integration` 或 `scan-acceptance`。独立索引判定可提前开展；正式迁移按 T1 42 → T2 基础步 `checkpoint-upgrade` 43 → T8 两表 44 → T2 6a `logical-record-pages` 45 → I3 的现行排号，接收已核定的迁移头、最终查询、排序规则、旧行策略和 T2 写入口。I3 有新增 DDL 时取实际前驱加一，现行排 46；无 DDL 不占号，装配时以主控核定为准。
- 范围为 `internal/store/{migrations,store}.go`、新增 `internal/store/telemetry_source_index_migration_test.go`。按[装配查询与索引对照](architecture.md#装配查询与索引对照)冻结 T1/T2 逐观测结算的实际 SQL，按热点表、连接键和谓词推导索引。仅在保留来源等值查询时比较会话号单列与带客户端复合索引。逐项核实计划中的定位键、剩余过滤及结果等价性。无热点或无收益时不建索引、不升版本，交版本契约处置。已有等价索引按架构的隔离条件只在私有对照移除该索引，交任务 4 量化收益。复用时不重复建、不升版本、不改兼容上限和金标。
- 仅在需要新索引时，由本任务负责该步迁移及以下联动，T2 `settlement-integration` 再核定组合头。验证 v0.10.0 旧库升级、紧邻旧头、新库、幂等重开、失败时 DDL 与元数据一同回滚、重试、并发打开、超前拒绝与配套备份恢复。只增索引不改变投影，接受紧邻前驱的有效完整快照，验证同版、允许前驱、拒绝的旧代、错代和超前代，不能放宽其他校验。
- 参照 `e385e969`、`bff3569f`，同步 `internal/desktop/{serving_schema,serving_cache}.go` 及测试、`apps/macos/AgentDeckShared/{DesktopWire,EmbeddedHelperRunner}.swift` 的适用上限与兼容路径，核对 `cmd/agentdeck/serving_schema_contract_test.go`、`apps/macos/AgentDeckVerification/main.swift`、`apps/macos/AgentDeckTests/{DesktopWireTests,DesktopRefreshCoordinatorTests,EmbeddedHelperRunnerTests}.swift`。同步 `desktop/fixtures/v1/verify.swift`、同目录 `snapshot-{complete,empty-client,schema-ahead}.json` 和 `cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`，保留 partial、legacy 及真实旧代样例。
- 仅调整受新头影响的旧库断言，核对 `internal/store` 的迁移、serving generation、会话列与证明测试，`internal/{backup,doctor,quota,sessionorigin,usage,desktop}` 的恢复、诊断、身份、选择、请求事实、计价和快照测试，以及 `cmd/agentdeck/{main,quota_session_reporting,source_coverage}_test.go`。下列 L2/L3 首条无论是否迁移都跑，其余用于新头，补跑实际修改且正则未选中的用例。在隔离账号的仓库根用 Bash 执行。新头开发与评审时须核验下列三个 XCTest 类均实际运行，零匹配或仅 Foundation 成功不算通过。无完整 Xcode 时记录原生定向未执行和原因。全量 `make test-macos-app` 或精确提交 CI 留至评审通过后。

```bash
set -eu
scripts/run-go-test.sh ./internal/store -run 'Test(I3SourceIndex|I3Ownership|MigrationApplyFailureRollsBackDDLAndPreservesCommittedSchema|MigrationsRejectUnknownNewerSchema|OpenRespectsMigrationLock)'
scripts/run-go-test.sh ./cmd/agentdeck -run '^TestNativeServingReaderSupportsCurrentCoreSchema$'
scripts/run-go-test.sh ./internal/store ./internal/desktop ./internal/backup ./internal/doctor ./internal/quota ./internal/sessionorigin ./internal/usage ./cmd/agentdeck -run 'Test(.*Schema|.*Migration|.*Upgrade|AntigravityProofServingGenerationBoundaries)'
(
  umask 077
  root=$(mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXXXX)
  case "$root" in /private/tmp/agentdeck-macos-xctest.?*) ;; *) exit 1 ;; esac
  cleanup_i3() {
    if [ -d "$root/AgentDeck.app" ]; then
      macos_child bash scripts/unregister-macos-bundles.sh "$root" || true
    fi
    rm -rf -- "$root"
  }
  trap cleanup_i3 EXIT
  trap 'exit 130' INT TERM HUP
  export HOME="$root/home" TMPDIR="$root/tmp/" CFFIXED_USER_HOME="$root/home"
  export AGENTDECK_TEST_HOME="$HOME" TEST_RUNNER_AGENTDECK_TEST_HOME="$HOME"
  export CLANG_MODULE_CACHE_PATH="$root/modules" SWIFTPM_MODULECACHE_OVERRIDE="$root/modules"
  export SWIFTPM_CONFIG_DIR="$root/config" SWIFTPM_SECURITY_DIR="$root/security" SWIFTPM_CACHE_DIR="$root/cache"
  mkdir -p "$HOME" "$TMPDIR" "$root"/{modules,config,security,cache}
  set -- "$PWD"/desktop/fixtures/v1/snapshot-{complete,partial,empty-client,legacy,schema-ahead}.json
  swift desktop/fixtures/v1/verify.swift "$@"
  swift run --package-path apps/macos --scratch-path "$root/swift-build" --cache-path "$root/cache" \
    --config-path "$root/config" --security-path "$root/security" AgentDeckFoundationVerifier "$@"

  xcodebuild -version || { echo '未执行原生定向测试，缺少完整 Xcode' >&2; exit 1; }
  source scripts/macos-build-lock.sh
  export AGENTDECK_MACOS_BUILD_DIR="$root/products"
  lock_macos_build "$PWD" "$AGENTDECK_MACOS_BUILD_DIR"
  mkdir -p "$root/account" "$root/AgentDeck.app/Contents/Helpers"
  macos_child go build -mod=vendor -tags agentdeck_acceptance -o "$root/AgentDeck.app/Contents/Helpers/agentdeck" ./cmd/agentdeck
  macos_child bash scripts/run-go-test.sh ./internal/installation -c -o "$root/native-driver"
  macos_child env AGENTDECK_NATIVE_FIXTURE_ROOT="$root" AGENTDECK_NATIVE_FIXTURE_ACTION=register \
    bash scripts/run-go-test.sh ./internal/installation -run '^TestNativeOwnershipFixture$'
  AGENTDECK_MACOS_LOCKED_HELPER_ROOT="$macos_locked_helper" \
    AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT="$macos_locked_products" \
    AGENTDECK_APP_CONFIGURATION=Debug bash scripts/build-macos-app.sh
  macos_child env AGENTDECK_NATIVE_FIXTURE_ROOT="$root" TEST_RUNNER_AGENTDECK_NATIVE_FIXTURE_ROOT="$root" \
    xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck -configuration Debug \
    -derivedDataPath "$root/products/DerivedData" CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= \
    -only-testing:AgentDeckSharedTests/DesktopWireTests \
    -only-testing:AgentDeckSharedTests/DesktopRefreshCoordinatorTests \
    -only-testing:AgentDeckSharedTests/EmbeddedHelperRunnerTests test
)
```

### 3. `t2-writer-compatibility`

- 依赖任务 2 和 T2 已定的写入口及调用约定。在隔离夹具按同一 T2 时序驱动核心，独立验证不依赖 `settlement-integration` 的代码或完成状态。范围为 `internal/store/telemetry.go` 的共享查询及写者等待、同包 `telemetry_{ownership,settle_lock}_test.go`、`internal/usage/publication_lock_test.go`、`internal/scanruntime/source_identity_test.go`、`internal/telemetry/ownership_test.go` 及 `cmd/agentdeck/telemetry_test.go` 的定向用例。已有入口等价时只验证。复用 T2 保留写者、取消、退出及同事务发布边界，禁止新建第二套写入口。
- `TestI3AssemblyEvidence` 核对 T1 的候选身份。仅已知 Codex rollout 来源可参与匹配，未知旧行和同号其他客户端不作证据。覆盖混合重复键、NULL、空串、大小写、仅小写 `otel:`、规范线程和孤儿事件。仅有元数据或分页缺口不阻挡满足准入与等待期的观测。按[独立预期](architecture.md#组合-a6-的独立预期)在同一初始账本分别运行 `TestI3AssemblyLedger` 的仅检查点／未完成、同线程部分替代、同笔同值接管和无证冲突用例，交换到达顺序。同响应 10 与 12 无独立修订证据时，两序均保留先计、另一项待核并标部分覆盖；仅当受支持生产者提供可验证且绑定同一执行的新旧修订顺序时，补两序最终为 12 的正例。当前无此来源，有证更正正例记不适用，禁止以到达顺序、版本、累计值或较大值替代。逐会话逐 Token 列核对旧新贡献键、替代事实、配对依据、标记与差额，覆盖提交前后中断与重跑。使用独立输入覆盖整源缺失、移走、归档、文件内删行、截短、数据库删消息及恢复用例，Codex 删行后原 10 输入仍为 10。删除类用例位于 `internal/usage/assembly_removal_test.go`；数据库删消息以 Antigravity 会话库仍可读、单条 generation 计量记录被删为准。来源身份与账本缺口交 T1/T2 修复，未闭合不得通过组合 A6。
- 在已有 `TestI3Entry` 夹具中分别注入普通轮收尾身份待定但核心可用且结算成功、收尾成功但结算身份待定。两例均断言用量域仅结算一次，只提交已证 OTel 接管更正、保留未证贡献且不新增不确定归属，保存已提交变化和待定错误后以待定失败，再置 `usageDone`。会话域随后投影本轮提交、分类可读会话并传播同一 `store.ErrTelemetrySourceIdentityPending`，不补结算。两域均不报 `completed`，覆盖仍为 `partial`，`watch.fingerprint.session` 不前进。实际入口由 T2 `settlement-integration` 实现和核验。结算才返回待定的分支，现行 `FinishInventory` 只改 `pending` 库存，收尾后无法转为 `partial`，基线相同。该缺口转交 T2 任务 11 `settlement-integration`，严格判据保留为 `TestI3Entry/settlementPendingCoverageIsPartial`，当前跳过，设 `AGENTDECK_I3_STRICT_PARTIAL=1` 强制执行。该判据通过前，组合 A6 不得放行。
- `TestI3Writer` 和 `TestI3Entry` 用独立夹具按[调用表](architecture.md#现行调用和锁边界)断言顺序与次数。普通轮用量成功时结算一次，会话不补结算，分批成功轮双域收尾后一次。覆盖 `ScopeUsage`、会话失败、用量提前失败、身份待定、投影失败和迟到证据。导入与接收每次独立调用各结算一次，核对准备、投影重试和通知条件。分别计发布尝试与成功数，确保失败不虚报、重试不重复发布。扫描与独立入口的产品改造归 T2 协调。T2 `settlement-integration` 在实际入口复核这些预期，任务 5 查验组合结果。L3 定向验证如下。

```sh
scripts/run-go-test.sh ./internal/store ./internal/usage ./internal/scanruntime ./internal/telemetry ./cmd/agentdeck -run 'Test(SettleTelemetry|I3Writer|I3Assembly|I3Entry|PreparedRetractionProjectsAndRetries|RemovedSourceRetainsCheckpointsEventsRunsAndSessionAggregation|SourcePublicationSerializesExternalWriter|PublicationWaitPreservesSourceAndCancellation|PublicationLockHonorsTimeoutAndRestoresConnection|UsagePublicationSurvivesSessionFailure)'
```

### 4. `a6-independent-acceptance`

依赖任务 2、3。使用已交接的迁移头、写入口、独立夹具、负载定义和计时口径。两侧固定相同单次核心调用，不依赖 T2 组合任务或 A5 成绩。必须交付仓库内可重跑的隔离测量入口，范围为 `internal/store/telemetry_settle_lock_test.go`、`internal/usage/publication_lock_test.go` 及本专题 `architecture.md` 验收摘要。测量用例显式启用，常规测试不访问外部输入。实施后串行运行以下 L2/L3 命令，`I3_MANIFEST` 指向交付的只读输入清单，`I3_OUT` 指向空的私有输出目录。驱动必须校验版本及摘要，只在临时 HOME 和状态根的副本运行，缺输入、污染、未执行或样本不足均不出通过结论。

```sh
set -eu
: "${I3_MANIFEST:?}" "${I3_OUT:?}"
export I3_MANIFEST I3_OUT
export I3_MEASURE=1 I3_PAIRS=11 I3_WARMUP=1 I3_CASES=8656x124,12510x3,12510x141,frozen
scripts/run-go-test.sh -p 1 ./internal/store ./internal/usage -run '^TestI3Measure(Settlement|Migration|Publication)$' -timeout 60m
python3 scripts/check-docs.py
git diff --check
```

按[重跑和交接](architecture.md#重跑和交接)提交 A1/I3 升级、新建、追加与重建对账，A6 独立报告含计划、首次与重复完整事务、写等待、迁移、空间、500 行增删改和实际发布代价，逐项判定已定门槛。报告和入口可复跑、对账一致且门槛满足后，单独评审本任务，交 T2 `settlement-integration` 核定组合头，无需等待任务 5。未达标、无法隔离或对账失败均报告版本契约。

### 5. `freeze-t4-baseline`

依赖任务 4 及 T2 `settlement-integration` → `upgrade-parity` → `scan-acceptance` 通过评审。范围仅为本专题 `architecture.md` 的冻结摘要与去敏交接记录。核对实际入口的调用顺序、次数、失败恢复及 A1 对账。对比任务 4 与组合头的查询、锁与写入口、库版本、输入和计时条件。若有变化，按任务 4 命令用新清单和空输出目录重跑受影响的 A6 对照，A5 受影响时由 T2 按 `scan-acceptance` 的原命令重测。候选和条件未变时复用已有证据。

L2/L3 交接检查须从清单还原同负载，核验任务 4 的 A6 入口和 T2 的 A5 实测驱动、完整命令与参数都能由 T4 `load-control` 直接使用。核对五场景逐轮记录与分阶段计时，含首扫、就绪和未就绪各自的零变化、单源变化。缺驱动、版本或输入不匹配、缺样本或门槛未满足时不冻结。完成以下 L0 检查并独立评审后交 T4，T4 先复跑按次路径，再仅切换生命周期，D4 数值由用户看过基线后另定。

```sh
python3 scripts/check-docs.py
git diff --check
```

### 共同交付字段

两次交接均随附精确提交和树、夹具及查询版本、索引定义、库版本、工具链、机器与 WAL 设置、清单格式及输入摘要、隔离恢复步骤、预热与执行顺序、每档首次和重复各自的有效／失败次数、逐轮原始数据、配对编号和统计口径。写者分列探针码、等待连接各次扩展码、`t0`、`t1`、获锁、超时／取消、写入、提交／回滚、读回与清理。任务 5 追加 A5 分阶段计时和发布记录。去敏后持久留存，接收方须能据此恢复同一负载。各轮只做定向检查，最终评审通过后按项目规则复用或补齐更广验证。
