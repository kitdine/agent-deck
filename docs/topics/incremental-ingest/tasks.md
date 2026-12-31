---
status: active
created: 2026-12-19
updated: 2026-12-29
---

# 增量入库任务分解

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| architecture.md | [x] | [x] |
| `ux/` | n/a | n/a |
| tasks.md | [x] | [x] |

[需求](requirements.md)与[架构](architecture.md)为设计候选。无新增字段、展示状态或文案。2026-12-19 用户已批准 A5 实际提速目标及全端用量保留规则。分解已就绪，依次复核边界、接口与架构、分解，评审与开发派发另行记录。

2026-12-24 按 T3 `opencode-support` 定稿 `1b9d50dbc05912d65e3e617d72475d10bf2fe1d8` 新增 6a、6b 两个任务，并更新受影响的条文。编号 6a、6b 使 1–13 的编号和锚点不变。已完成任务的勾选记录的是当时的合同。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `scan-metrics` | [x] | [x] |
| 2. `checkpoint-upgrade` | [x] | [x] |
| 3. `usage-plan` | [x] | [x] |
| 4. `session-plan` | [x] | [x] |
| 5. `change-set` | [x] | [x] |
| 6. `usage-coverage` | [x] | [x] |
| 6a. `logical-record-pages` | [x] | [x] |
| 6b. `logical-current-projection` | [x] | [x] |
| 7. `session-coverage` | [x] | [x] |
| 8. `serving-batches` | [x] | [x] |
| 9. `serving-publication` | [x] | [x] |
| 10. `round-recovery` | [x] | [x] |
| 11. `settlement-integration` | [x] | [x] |
| 12. `upgrade-parity` | [x] | [x] |
| 13. `scan-acceptance` | [ ] | [ ] |

## 执行约束

全部依赖专题设计获批。采用需求中的 A5 门槛，依赖 T1 的实施等接口通过评审。除明示仓库根相对路径外，路径相对 `internal/`，每项含对应包同主题测试，未列文件均排除，尤其客户端格式、计量规则、I3 查询实现和 T4 托管。共享文件串行。命令从仓库根执行，修改的小包整包运行，核对日志中列明用例实际执行，新用例在该项补齐，不能只靠旧测试或空匹配。L2、L3 的广覆盖由主控在相关评审通过后按项目规则一次安排，可复用同提交 CI。

### 1. `scan-metrics` · L2

仅交付 ingest/metrics.go、ingest/rollout.go 和 perftrace/perftrace.go 的可选计量接口、分类计数器及单测。校准已知大小普通和压缩流、失败、取消与空计量，避免重复包裹。接线分别归 6、7、8、9，正式回调校验归 13。

`scripts/run-go-test.sh ./internal/ingest ./internal/perftrace`

### 2. `checkpoint-upgrade` · L3

依赖 T1 任务 3–5。范围 store/store.go、store/migrations.go、store/serving_generation.go、store/source_coverage.go、store/source_failures.go、store/logical_source_registry.go、backup/backup.go。实现 serving 存储 1→2、bytes/logical 令牌覆盖、独立 `session_logical_cursors` 与会话域待办、只读版本检查及备份验证。核心库复用 T1 映射和用量待办，按状态根、客户端和槽保存 T3 谱系历史、空库登记及最近已提交可用性。登记和覆盖接入 T1 容器证明、域清单、登记版本和捕获代。为冷读提供有界只读的单槽查询，区分未登记、有效覆盖、登记后缺库或不可读、证据不可确认。验证旧行、键冲突、错代令牌、零成员缺证明或缺空摘要时不得读为 complete。查询单独验证跨进程和受控读失败，不访问来源。四态与 `TestContainerCoverageLifecycle` 保持不变，OpenCode 跨轮可读替换的准入和首页、恢复当轮的冷读由任务 6a 在其上加层。迁移头先交 T8 两表（44），再交任务 6a（45），最后交 I3 核对等价索引，I3 仅在需要新增 DDL 时占 46。

**首次迁移入口与夹具。** 本项另含 `internal/platform/{state_ownership,ownership_lock}.go`、`internal/installation/state.go`、`internal/scanruntime/scanruntime.go`、`cmd/agentdeck/{main,desktop_state_location}.go` 和对应测试。CLI 与 worker 复用 `state migrate` 的迁移函数，Go 根选择和短只读探测在持久共享会话前完成，Swift 使用下列联动文件在长驻共享会话前经配对 helper 续迁。验证归属独占 → scan.lock → state.lock、嵌套守卫复用租约、同进程共享租约冲突返回忙及只读从不升级。

迁移夹具使用临时受保护账号和两个子进程，仅操作隔离 App 路径与数据库。以 `scripts/test-cask-real-brew.sh` 的同路径场景为参照，直接调用登记入口，无需本机 brew。旧 watch 打开并缓存 v1 core、持有共享归属，但在轮间放开扫描锁。原子替换夹具路径的可执行文件后，核对同渠道登记成功、`Unchanged=true`、收据原样且旧 watch 仍存活。新版 `state migrate`、普通写入口及 worker 分别报忙。以无输入变化的夹具比对数据库含 WAL 的内容、版本、修订和覆盖头均未变，没有新版发布。另用进程内已持共享锁及保护根 App 启动替身验证无自锁，覆盖共享锁下重查仍待迁时先释放再重试，忙时不会使用开发根。

只停本夹具的旧 PID 并确认退出。新版取得独占后让另一进程尝试共享准入，确认其不能访问半迁移状态。注入第一库提交即退出，保留 2/1 断点。下一新版复验 core 并只补会话库，双库一致前无正常扫描或派生发布，续迁后核对历史与覆盖。反向混版、另存未登记旧 CLI、自定义根和旧版向空目标恢复配套备份分别验收。含会话导出/恢复验证实版匹配、伪报与半迁移拒绝，不含会话保持缺席，另验非空目标不变与暂存失败只清理本次文件。

**任务 2、11 的 schema 联动范围（仓库根相对）**。依据 e385e969、bff3569f，仅调整因版本变化受影响的断言、兼容分支及金标，不批量抬高旧版样例。

- `internal/desktop/{serving_schema,serving_cache}.go` 及对应测试、`internal/desktop/{antigravity_proof_serving,subscription_identity}_test.go`，`apps/macos/AgentDeckShared/{DesktopWire,EmbeddedHelperRunner}.swift`。同步 Go/Swift 的 core_schema 与 session_schema 上限及逐版本兼容表。移除会话版 1 固定准入，严格核对当前版 2 和组合代际，覆盖同版、允许前驱、拒绝前驱、超前及升级前完整快照重建。
- `apps/macos/AgentDeckVerification/main.swift`、`apps/macos/AgentDeckTests/{DesktopWireTests,DesktopRefreshCoordinatorTests,EmbeddedHelperRunnerTests}.swift`、`apps/macos/AgentDeckAppTests/MenuBarViewModelTests.swift`、`apps/macos/AgentDeckWidgetTests/WidgetTimelineTests.swift`、`cmd/agentdeck/serving_schema_contract_test.go`（增加 Go ServingStorageVersion 对 Swift 会话上限和实际校验分支的独立守卫，单独改变 session_schema 验证 1、2、3，不与其他坏字段混测）、`cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`、`desktop/fixtures/v1/verify.swift` 及同目录 `snapshot-{complete,empty-client,schema-ahead}.json`，保留 partial、legacy 对照。
- `internal/store/{serving_generation,antigravity_proof_schema,session_columns}_test.go`、`internal/store/*migration_test.go`、`internal/backup/backup_test.go`、`internal/doctor/doctor_test.go`、`cmd/agentdeck/{main,quota_session_reporting,source_coverage}_test.go`、`internal/quota/identity_storage_test.go`、`internal/sessionorigin/selection_test.go`、`internal/usage/{request_facts,request_pricing}_test.go`。

任务 2 和 11 的组合头共用下列命令。日志逐项核对 AntigravityProofServing、ConcurrentOpenersAddTheSessionColumnsOnce、RequestFacts、RequestPricing、StoredOnlyCoverage、DesktopBootstrapUsesSeparateVersionedStream 及 NativeServingReaderSupportsCurrentCoreSchema。Swift 在子 shell 使用本轮独占的临时目录。

```bash
set -eu
scripts/run-go-test.sh ./internal/platform ./internal/installation ./internal/scanruntime ./internal/store ./internal/desktop ./internal/doctor ./internal/backup ./internal/quota ./internal/sessionorigin ./internal/usage ./cmd/agentdeck
(
  umask 077
  root=$(mktemp -d /private/tmp/agentdeck-t2-swift.XXXXXX)
  trap 'rm -rf "$root"' EXIT
  export HOME="$root/home" TMPDIR="$root/tmp" AGENTDECK_ACCEPTANCE_ACCOUNT_HOME="$root/account"
  export CLANG_MODULE_CACHE_PATH="$root/modules" SWIFTPM_MODULECACHE_OVERRIDE="$root/modules"
  export SWIFTPM_CONFIG_DIR="$root/config" SWIFTPM_SECURITY_DIR="$root/security" SWIFTPM_CACHE_DIR="$root/cache"
  mkdir -p "$HOME" "$TMPDIR" "$AGENTDECK_ACCEPTANCE_ACCOUNT_HOME" "$root"/{modules,config,security,cache}
  set -- "$PWD"/desktop/fixtures/v1/snapshot-{complete,partial,empty-client,legacy,schema-ahead}.json
  swift desktop/fixtures/v1/verify.swift "$@"
  swift run --disable-sandbox --package-path "$PWD/apps/macos" --scratch-path "$root/build" AgentDeckFoundationVerifier "$@"
)
```

两个任务共用下面的原生验收命令，或取精确提交 CI 的同等证据。新增方法为 `testRestoreRejectsMixedServingStorageVersion`、`testProtectedMigrationPrecedesSharedOwnershipSession`、`testMixedServingStorageKeepsLastValidWidgetBatch` 和 `testPublicV1BatchesFromBothServingStorageVersions`，均用私有目录与模拟 helper 或公开批次金标。Shared 检查恢复根、私有版本拒收和先迁移后建共享会话，App 检查混版和半迁移不替换公开批次，Widget 以私有临时目录读回两代宿主写出的公开 v1，另验缺批、超前和混代。保留已有根重查、稀疏快照和读取失败用例。逐项核对结果包中的具名方法均执行且通过，三个目标各有实测结果。无 Xcode 时继续单记 Foundation，原生门槛留待执行。

```bash
(
  set -eu
  umask 077
  xcodebuild -version
  t2_native=$(mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXX)
  mkdir -p "$t2_native/home" "$t2_native/tmp"
  export AGENTDECK_MACOS_BUILD_DIR="$t2_native/build"
  export AGENTDECK_APP_CONFIGURATION=Debug
  unset AGENTDECK_ALLOW_DEBUG_REAL_STATE TEST_RUNNER_AGENTDECK_ALLOW_DEBUG_REAL_STATE
  source scripts/macos-build-lock.sh
  lock_macos_build "$PWD" "$AGENTDECK_MACOS_BUILD_DIR"
  # Keep DerivedData and the result bundle for inspection and subsequent cleanup.
  env HOME="$t2_native/home" CFFIXED_USER_HOME="$t2_native/home" TMPDIR="$t2_native/tmp" \
    AGENTDECK_MACOS_LOCKED_HELPER_ROOT="$macos_locked_helper" \
    AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT="$macos_locked_products" \
    bash scripts/build-macos-app.sh
  macos_child env HOME="$t2_native/home" CFFIXED_USER_HOME="$t2_native/home" TMPDIR="$t2_native/tmp" \
    AGENTDECK_TEST_HOME="$t2_native/home" TEST_RUNNER_AGENTDECK_TEST_HOME="$t2_native/home" \
    TEST_RUNNER_CFFIXED_USER_HOME="$t2_native/home" TEST_RUNNER_HOME="$t2_native/home" \
    TEST_RUNNER_TMPDIR="$t2_native/tmp" \
    xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck -configuration Debug \
      -destination 'platform=macOS' -derivedDataPath "$t2_native/build/DerivedData" \
      -resultBundlePath "$t2_native/serving.xcresult" \
      -only-testing:AgentDeckSharedTests/DesktopWireTests/testServingSchemaCompatibilityMatrix \
      -only-testing:AgentDeckSharedTests/EmbeddedHelperRunnerTests/testRestoreUsesEachQueriedRootInsteadOfHomeOrCachedPath \
      -only-testing:AgentDeckSharedTests/EmbeddedHelperRunnerTests/testRestoreKeepsSparseHealthServedWithEmptyChecksAndRejectsNullChecks \
      -only-testing:AgentDeckSharedTests/EmbeddedHelperRunnerTests/testRestoreRejectsMixedServingStorageVersion \
      -only-testing:AgentDeckSharedTests/EmbeddedHelperRunnerTests/testProtectedMigrationPrecedesSharedOwnershipSession \
      -only-testing:AgentDeckSharedTests/DesktopRefreshCoordinatorTests/testServingSchemaUpgradeRetainsOldFullUntilSuccessfulRetry \
      -only-testing:AgentDeckAppTests/MenuBarViewModelTests/testMixedServingStorageKeepsLastValidWidgetBatch \
      -only-testing:AgentDeckWidgetTests/WidgetTimelineTests/testTypedReaderOutcomesCoverContainerMissingUnsafeOversizedDecodeAndVersion \
      -only-testing:AgentDeckWidgetTests/WidgetTimelineTests/testPublicV1BatchesFromBothServingStorageVersions \
      CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= test
)
```

### 3. `usage-plan` · L2

依赖 1、2。范围 usage/usage.go、usage/source_plan.go。把完整 Inventory 和分批 PlanForCoordinator 分开，保留隐藏、待移除、强制重建、原生游标及追加退回。复用 T1 分域重放与经过验证的发现，测迁移不取 HOME、空身份不作 Codex 证据、未变文件只补身份元数据、稳定空明文完整覆盖。

`scripts/run-go-test.sh ./internal/usage`

### 4. `session-plan` · L2

依赖 1、2。范围 session/session.go、session/unchanged.go、session/fact_repair.go。提供分源可复用证明与修复集合，保留全局不可读路径；只需事实修复不强制重读正文。验证单域失效、零 ctime 和迟到改写。

`scripts/run-go-test.sh ./internal/session`

### 5. `change-set` · L2

依赖 3、4。范围 scanruntime/change_set.go、ingest/ingest.go。组装 T1 分域存活清单、完整差集和依赖闭包。核心只写用量待办，会话表启用后才在会话事务按域登记，验空集合、中断重启和按代清标。用 T8 替身覆盖首次发现、历史和已移走但仍未决的伴随来源。普通来源归属未知先等解析，并保留双域共享读取。

`scripts/run-go-test.sh ./internal/scanruntime ./internal/ingest`

### 6. `usage-coverage` · L3

依赖 1、3。范围 usage/usage.go、usage/source_pipeline.go、usage/cold_publish.go、usage/ingestion_statements.go、usage/codex_response_ledger.go、store/source_coverage.go、store/logical_source_registry.go。接入读取和覆盖计量。接续 T1 逐笔写路、记录族和证明钩子，复用更正证据表、原生账本与用量诊断。测无 ID 的独立、等价和重叠待核。证据不足只隔离受影响区间，独立项和续读上界同事务提交。按 T1 待核主键、规范执行线程、区间读回各候选、关联旧键集合与证据版本。条件替换和清除须核对单项版本。冷写与逐批都先检查 T8 放行，接管原子。

用替身分别核对 `ObservedEmpty`、已知同库删至零的 `KnownLineage` 和 `FirstAdmission`。零成员仍执行 `RevalidateContainer`，成员复验零次，不造占位。首次按无前态插入，其余按客户端、槽、登记版本、轮次、epoch 与捕获代恰好更新一项。已知空集原子提交缺席差集、证明与覆盖。首批原子提交登记、事实、游标及覆盖，未齐保持未完成。验证空库登记后另启进程接纳获证首批，重放净增零，已有历史的空替换不能重新领谱系。确认登记后缺库、不可读或欠证时，该槽失效、覆盖终态和修订一次提交，成功观测仍为原值。

OpenCode 跨轮可读库准入的持久单槽检查由 6a 承接，当前定稿由 6b 承接。两项沿用本任务交付的整成员接口、事务与修订史。本任务保留现有通用夹具和验收口径。

`scripts/run-go-test.sh ./internal/usage ./internal/store`

### 6a. `logical-record-pages` · L3

**依赖。** 任务 6 的整成员写入口和逻辑登记。以单用量域替身验收，不依赖任务 6b、8、9 或 T3 任务 3a；组合接口验收使用 T1 任务 9a（`opencode-conformance`）的替身契约。

**迁移号。** 本任务持有唯一的新核心迁移，暂占 45，代码用具名常量，版本装配时统一改号。当前串行顺序为 `versioned-client-adapters` 41→42、`incremental-ingest` 43、`claude-compact-usage` 44、本任务 45。I3 先核对索引等价性（列序、谓词和排序规则），仅在需要新增 DDL 时占 46，否则不占号。T7 最后装配：I3 有新增 DDL 时取 47，否则取 46。装配时以主控核定为准。`QuotaRetentionSchemaVersion` 在 T7 分支上暂为 43，装配时按此改号。本任务不额外推进会话库模式或 serving 存储版。

**范围。** `internal/usage/logical_source.go` 及同包历史页、按键事实和冷读适配器及测试，`internal/store/{store,migrations,logical_source_registry,source_coverage,serving_generation}.go` 及测试，`internal/backup/backup.go` 及测试，以及下表的版本联动。交付两个新表、槽内扫描字段和历史入口，当前任务复用现有模式。

- `CommitHistoryPage` 条件校验本轮、epoch、容器和成员令牌、L、登记、源对象、前一游标与有限范围。首页同时建非可见的逻辑来源占位、登记 L、事实与位置；已存在的来源行维持可见性。对已计记录事务内核对 `source_revision`，可信同值的新水位不走无条件替换。无日期晋升及历史去重原子。页不挂接当前行、不确认当前缺席。
- `ConfirmHistoryMember` 核对本轮活跃成员、epoch、登记、L、文件对象、续读摘要、旧收据前态与新令牌，
  分两种模式确认新库存行。**同代跨轮**按持久完成范围确认；R1 完成 A，B 只写一半，R2 同代确认 A、
  续 B，最后用 R2 的令牌收尾。**新代复用**另需上一代可复用收据和本轮新取得的完整头部、上界均匹配，
  没有强制重放、换库、已知恢复或版本/fork 失效，才在同一事务生成新历史代的收据并确认该成员。新代 G+1
  若 A 未变、B 追加，A 零正文，B 从头核对；不导入旧库存行，失配成员不得用旧收据收尾。
- 历史任务拥有 `head_evidence.history`。第一正文页前保存同一冻结上界对应的完整头部为待验证证据，
  跨轮继续仍只用于首尾比较。全部正文范围已处理，末尾另一次完整头部与首部、对象、续读摘要及上界相符时，
  在范围完成事务写上可跨代资格。若头部无法完整核对或期间有变化，清除跨代资格，保留同代完成范围和历史，
  后继代有必要再读；不把末页的新头部签给旧页。换文件和已知原位恢复使旧收据失效，未标记回退造成头部或
  关系变化也须重读；删整个会话在完整名单中处理，不对它生成活跃成员收据。
- 保留 `ReadContainerCoverage` 四态与 `TestContainerCoverageLifecycle`。OpenCode 专用冷读在同一只读事务验证持久的首次页/恢复收据与槽、登记版、epoch、L、有效库存状态，才解释为历史部分和当前待处理。更晚的缺库或失败使它失效。状态可跨进程，无需活跃扫描器。
- 更新历史聚合、版本标记、两表、备份恢复和 revision。历史贡献、成功覆盖与可见状态变更触发对应失效，纯游标推进/暂存/同值水位不伪造当前发布。保持通用 `CommitMembers`、`MarkAbsent` 和其它客户端路径。

**OpenCode 持久登记验收。** `internal/store/logical_source_registry.go` 与同名测试归 6a 的 OpenCode
接线。事务内针对该客户端、槽及登记版本约束 `admitLineage` 与登记更新：已有 `L` 时只接带该 `L`
的 `KnownLineage`，空清单仍可接；拒绝 `FirstAdmission`、改成另一 `L` 或取用别槽的记账范围。
尚无 `L` 时保留真实空观测的独立分支；非空可读库可直接首入，不要求先观察空库。两个并发首入提案只允许一个生效，另一项须读回已登记值。
新增已登记再首入、同槽新文件沿用 L、空替换、别槽 L、竞争首入和轮内换对象的用例，核对拒绝时不改登记、
事实和库存。`TestContainerLineageHistoryIsNeverReused` 的通用多谱系断言保留，6a 将该夹具从 OpenCode 换成另一个已登记客户端（例如 Codex 的合成数据库夹具），不得把它改成通过 OpenCode 分配第二个 `L`。OpenCode 用独立夹具验收单槽协议；`TestContainerCoverageLifecycle` 原四态断言不变。
四态取值、`TestContainerCoverageLifecycle` 与其它客户端登记行为保持该任务原契约。

**版本联动文件**（核对 `93470a74` 的 42、`2a56fd03` 的 43、`e385e969` 的 41。只更新依赖当前版的断言，保留特意测试的前驱、不兼容与超前金标）：

| 入口 | 责任 |
| --- | --- |
| `internal/store/{store,migrations,serving_generation}.go` | Go `CurrentSchemaVersion`、迁移与 revision；本项不抬会话版与 ServingStorageVersion。 |
| `internal/desktop/{serving_schema,serving_cache,desktop}.go`、`internal/desktop/{serving_schema,antigravity_proof_serving,subscription_identity}_test.go`、`cmd/agentdeck/{desktop,desktop_state_location}.go` | Go 桌面允许矩阵、真实发布与旧快照失效。旧完整快照不能证明新增对账字段。 |
| `apps/macos/AgentDeckShared/{DesktopWire,EmbeddedHelperRunner}.swift`、`apps/macos/AgentDeckVerification/main.swift`、`cmd/agentdeck/serving_schema_contract_test.go` | Swift `maximumSupportedCoreSchema`、前驱矩阵、真实解码；Foundation 原生上限和 Go/Swift 守卫。保持会话版的单独断言。 |
| `desktop/fixtures/v1/verify.swift`、`desktop/fixtures/v1/snapshot-{complete,partial,empty-client,legacy,schema-ahead}.json`、`cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json` | 当前金标与超前拒收，保留 legacy、部分覆盖和空客户端对照。 |
| `apps/macos/AgentDeckTests/{DesktopWireTests,DesktopRefreshCoordinatorTests,EmbeddedHelperRunnerTests}.swift`、`apps/macos/AgentDeckAppTests/MenuBarViewModelTests.swift`、`apps/macos/AgentDeckWidgetTests/WidgetTimelineTests.swift` | 版本矩阵、混代拒收、桌面切换、当前/旧批次及 Widget 公开 v1 验证。 |
| `internal/store/{incremental_ingest_migration,serving_generation,antigravity_proof_schema,session_columns,source_row_identity,logical_source_registry}_test.go`、`internal/store/storetest/incremental_ingest.go`、`internal/store/*migration_test.go`、`internal/scanruntime/state_migration_test.go` | 旧库、重复迁移、条件覆盖、兼容和回滚。scanruntime 的 `storetest.CoreSchema42` 保持历史 42，使用真实旧形状或降级夹具移除 42 后增加的表、列、索引及触发器；不能抬旧版样例绕过入口。 |
| `internal/backup/{backup.go,backup_test.go,serving_storage_test.go,source_row_identity_test.go,antigravity_proof_test.go,antigravity_proof_acceptance_persistence_test.go}`、`internal/doctor/doctor_test.go`、`cmd/agentdeck/{main,quota_session_reporting,source_coverage,state_migration_acceptance}_test.go`、`internal/quota/identity_storage_test.go`、`internal/sessionorigin/selection_test.go`、`internal/usage/{request_facts,request_pricing}_test.go` | 旧新备份的 schema 清单、两轴历史保真及只读/超前拒绝，联动版本敏感 fixture。恢复清旧扫描对象和未发布暂存，备份包格式保持。 |

**验收。** 本任务拥有 `TestLogicalRecordPages` 下列具名子用例，执行时核对各自确实运行：

- `FirstAdmission`、`EmptyManifest`：首页原子占位，真实空名单。
- `EqualsWholeWrite`、`PageRollback`：相同观察集合分多页与整写、事务和重启。
- `ResumeSameSweep`、`ReusePriorSweep`、`RejectsStaleOrChanged`：同代跨轮、新历史代零正文复用、旧轮令牌拒绝，
  以及头尾不符、换文件、已知恢复、原位变更、删会话、格式/fork/重放变化。
- `Undated`、`NeverCompletesCurrent`、`OtherClients`：无日期晋升，历史完整不会盖章当前，既有客户端保持。
- `ColdRead`、`Backup`：已提交首页后的 unconfirmed、旧不可用后恢复、更晚失败、便携和持久证据。
  对照旧版 `TestContainerCoverageLifecycle`，跑组合核心版样例及原生接受/拒收。

```sh
scripts/run-go-test.sh ./internal/usage ./internal/store ./internal/backup -run '^TestLogicalRecordPages|^TestContainerCoverageLifecycle$'
scripts/run-go-test.sh -race ./internal/usage ./internal/store -run '^TestLogicalRecordPages|^TestContainerCoverageLifecycle$'
scripts/run-go-test.sh ./cmd/agentdeck -run '^TestNativeServingReader(RequiresCurrentSessionStorage|SupportsCurrentCoreSchema)$'
scripts/run-go-test.sh ./internal/store ./internal/desktop ./internal/scanruntime ./internal/backup ./internal/doctor ./internal/quota ./internal/sessionorigin ./internal/usage ./cmd/agentdeck
```

原生与金标按任务 2 的临时 HOME 流程，包括 `swift desktop/fixtures/v1/verify.swift`、Foundation verifier 和
Shared/App/Widget 的定向原生测试，或精确候选的等价 CI。任务 11 以最终组合头再核上限、混版拒绝、升级后重建与备份恢复。

### 6b. `logical-current-projection` · L3

**依赖。** 任务 6a 的模式、兼容与冷读证据，加任务 6 的整成员接口。不依赖 T3 3a；组合接口验收使用 T1 任务 9a（`opencode-conformance`）的当前定稿替身契约。本项不升 schema，无额外迁移号。
任务 8 用替身验证预算和公平，任务 9 依赖任务 8 与本入口的状态合同，真实发布留给 3a。

**范围。** `internal/usage` 当前投影入口和内部状态读口、`internal/store` 当前指针与 revision 原语及测试。
T3 3a 取得真实源视图并接线；T3 7 交付公开桌面 v1 字段、Go 编码与共用金标；T3 9 持有 Swift/Widget 解码及 App 模型接缝，
本任务不改 `internal/desktop` 的 wire。CLI 和界面渲染归 T3 6、8、9。

- 接纳同一个源只读视图产生的规范当前投影及成员清单，分批暂存不可见；最后事务校验轮次、清单、对象、视图、
  旧指针和暂存完整，切换同代当前投影。指针和旧缓存不受失败、退出或后续历史页影响。只完整清单确认缺席。
- 在打开当前视图前冻结该会话已提交历史字典，把未在**全部现存键**里的那部分固化为本次留存；后进历史键、历史
  更正、未完成或无日期但仍存在的记录均不能制造已删除。一次完整当前名单证实整会话缺席，在当次事务
  写入观察点前的全部已提交历史为留存，和缺席状态同成败；包括曾定稿与从未定稿。名单与提交之间不穿插
  同槽历史写入，若打断须重新取完整名单。保留最后完整正代以 `last_snapshot` 标旧；缺席的本次留存使用
  既有 retained 类型的保留代，不复用旧定稿金额。重新出现的新定稿清缺席留存。
- 负责定稿提交时写 `head_evidence.current`，其头部必须来自生成 C/A 的同一读视图。未变化再次核对只推进
  `current_verified_at`，保持旧投影、旧留存和原快照时间。区分一次超时待重试和确认超限，交付独立的
  待处理/不可用计数及混合名册的当前读取值。revision 只随可见变更，不随暂存。
- 本任务拥有 `TestLogicalCurrentProjection`：
  - `KeepsCurrentAttached`、`PublishesCurrentOnly`、`DiscardCurrentStaging`、`CurrentRollback`：旧备份 C/A=10
    历史 12、正在入账的历史不改当前、旧向量原子切换，取消、失败、重启和重复当前提交不造历史。
  - `RetainedAtSnapshot`、`RetainedOnAbsence`：定稿 A/B 后仍在源的 C 先入历史，不误报留存；曾定稿、
    从未定稿两种会话确认缺席时留存全部已提交历史，C/A/D 未知，综合历史不减。恢复原键净增为零。
  - `RechecksUnchanged`、`RetryStatus`、`MixedRoster`：再次核对推进核对时间但保持实际定稿时间；
    单次超时、确认超限、低频重试与缩小恢复；1 正常/1 待处理/1 超限及未知名册，内部读口仍给可比较合计，
    历史完整不因当前错误降级。公开 Go 金标归 T3 7，原生旧 v1 解码与混合态兼容归 T3 9，均在本任务之外。

```sh
scripts/run-go-test.sh ./internal/usage ./internal/store -run '^TestLogicalCurrentProjection'
scripts/run-go-test.sh -race ./internal/usage ./internal/store -run '^TestLogicalCurrentProjection'
scripts/run-go-test.sh ./internal/usage ./internal/store
```

### 7. `session-coverage` · L3

依赖 1、4、6。范围 session/session.go、session/source_pipeline.go、session/reread_plan.go、session/rollout.go。接入会话 ReadRollout 压缩、验证与覆盖批计数，复用会话库独立逻辑游标和待办，与投影和覆盖同事务。用双域假适配器测试持久层，用仅用量假适配器验证会话域零占位，OpenCode 属于这一类，没有搜索域覆盖。接入分段复验与普通逐源回退，复用同连接删除计划，外部提交后失效。验证批中变化、回滚、下轮续读。

`scripts/run-go-test.sh ./internal/session ./internal/scanruntime`

### 8. `serving-batches` · L3

依赖 1、5、6a、7，当前定稿以任务 6b 的替身验收，不等待 T3 任务 3a。范围 scanruntime/serving.go、scanruntime/scanruntime.go、scanruntime/serving_batches_test.go、scanruntime/profile_test.go、ingest/antigravity.go、ingest/antigravity_generations.go。接入正文批、普通读取、原生快照及验证字节、驱动回滚统计和 ScanEnd；T3 在捕获点消费计量接口。验证捕获、枚举、读取及成员和容器复验均可取消。夹具在零成员完整枚举后、提交前替换容器或使原视图失效，必须拒绝该候选的缺席和完整空覆盖；OpenCode 下一轮遇到可读的替换库时正常接纳。另注入登记版本失配以及首批提交后收尾冲突，保留已计历史和旧发布。一般来源的同谱系后续 WAL 未破坏原视图时按已捕获上界提交并排下轮；OpenCode 同一对象上的后来写入不扩大本轮上界，新增工作进入后继轮。完整枚举才处理缺席，双域共享流只计一次。普通与分批路径消费同一计划及逐项放行状态，日期优先只能挑已放行项，必要历史前置先处理，未齐不推进受阻检查点。用替身验证历史依赖不可读、取消和仅剩未决状态，恢复沿待办。分离正文与确认，全清单计进度。固定 516 来源双状态四格，校验正文准入、删除一次、零变化和晚变。保持原生晚变场景的历史处理与 partial 证据。

**OpenCode 时片。** 按[时片、让出与后继轮](architecture.md#opencode-时片让出与后继轮)交付工作单位、公平调度和文件变化检测。替身的工作单位覆盖会话清单、会话头部、历史正文页和当前定稿。分别验证有等待请求、只有文件变化、没有等待三种情况；已有会话突然暴涨、其他端续写已有文件和新建会话文件时都能让出。连续文件变化、难定稿的会话和反复失败的最小页都不能占满时片，文件来源和 OpenCode 每轮各有进展。取消时在途源读事务及时结束。

`scripts/run-go-test.sh ./internal/scanruntime ./internal/ingest`

### 9. `serving-publication` · L3

本任务还涉及 `internal/store/logical_source_registry.go` 中的容器完成撤回、原观察时刻恢复与槽证据查询，以及 `internal/usage/logical_history.go` 中用于识别同内容换库的历史进度对象标识和对应回归测试。装配时将 `PublishObservedSnapshot` 纳入手工所有权清单复核。

依赖 8 以及任务 6a 的冷读接口和 6b 的状态接口，不等待 T3 任务 3a。范围 scanruntime/serving.go、desktop/serving_cache.go、scanruntime/profile_test.go。分别记录尝试和 PublicationCommit，覆盖 T3 仅用量的同代发布和 T8 冷写、逐批 compact。发布前复验容器，按该轮已接受登记版本及捕获代收尾，错代、半完成、轮内换对象、无当前证据或有效零成员证明失效时不能发布完整空覆盖，不提高该槽时效。用替身验证首次发现今日伴随、历史前置失败时今日及最终均不发布伪完整结果，生产对口在 T8 装配复验。首个有效今日结果及时发布，合并无新增结果的中间派生，验证失败重试、完整历史保护、最终发布和订阅合并。原单必须同时核对 8、9 和 13。

为 T3 冷读接上任务 2 的只读查询。用子进程发布一次有效真零，另一进程提交缺库或不可读终态后在写新 serving 文件之前退出。新进程在来源仍缺席、无后继轮的条件下查询四态，核对失效、覆盖与修订同代，并保留最后成功观测、旧发布文件和已计历史。证据读失败单列欠证夹具。替换库拆成三组夹具：

1. 轮内换对象，或没有当前证据，拒绝发布。
2. 跨轮换成另一份可读库，正常完成，不报欠证。
3. 首页已提交而四态未变，新进程按 6a 的专用冷读得到历史部分和当前待处理。其后提交缺库或读取失败，该解释失效。

另保留一份可读的早期 `update_pending` 文件，再由另一进程提交槽失效。冷读须从原文件返回，核对用量覆盖、最后成功观测上界、用量警告及会话域仍需的警告，保留原文件和已计历史。核对核心 `epoch` 和用量 `revision`，错代或超时时槽证据为未知，不展示未证零。既有文件的前后身份读取和全部槽证据共用同一个 200 ms 截止时间。今日自举的取连接、枚举和全槽查询合计最多 200 ms。两者均服从调用方更早的截止时间。分别覆盖多槽、连接等待、错代及期限内读取成功。

真实缺库、覆盖矛盾和查询失败继续分别判定。推进全局修订或刷新其他客户端，断言本槽仍失效。该槽成功复证后才可解除失效并推进观测。

**让出后的发布与后继轮。** 依照[回执与取消](architecture.md#回执与取消)实现 OpenCode 的固定历史代义务、
同 ID 交接与域等待，范围含 `scanruntime/receipts.go`、`scanruntime/scanruntime.go` 的限定接缝及其测试。
含用量域的请求一视同仁，不使用 CLI 的客户端筛选。替身验证原轮按实际范围发布 partial，目标历史代完成
或真实失败之后原域条件满足才回终态；已终态与仅会话域保留原轮，ScopeBoth 不拼接两轮。

- **有限返回。** G 已冻结且后续继续写入时接受用量请求；请求固定等待 G+1，既不提前用 G 满足，也不被
  G+2 及后续持续追加延长。没有新的源写入也安排目标代。覆盖目标代实际失败与同 ID 恢复后的归属。
- **同轮不同目标。** 让两个用量请求同轮结束，只有一份回执的目标代未满足。核对按 `RequestID` 返回、持久化与终态重放，仅给未满足且没有真实失败说明的请求补记相应分页槽的问题。另验真实域失败仍由适用请求共享。
- **维护与自动后继。** 前轮发布期间已排入后继，执行前才出现维护意向。核对执行屏障处取消未认领的自动后继，排空有已接受 CLI 义务的轮次，保留同 ID 重连和重放。此处使用维护接缝，真实意向锁、连续刷新下取锁及跨进程验收归任务 10 与 T4。
- **同轮用量与会话请求交接。** 在同一普通轮安排 `ScopeUsage` 和 `ScopeSession`，让出导致用量请求
  改挂后继。先持久化只转移该用量请求的第一次写入，再发原轮 `usageDone`；会话请求按原轮分类并返回，
  原轮正常发布收尾后才持久写整轮终态。断言无互等、会话不转轮、用量未先收到旧轮 partial terminal。
- **跨轮进度流。** 同一订阅连续跨至少两轮，后继内部序号从头开始但发出的序号严格递增。交接不发原轮
  `completed` 或后继 `waiting`，正常完成仅发一次 `completed` 与一个最终 result。按现行 NDJSON 和 Swift
  解码规则验收，核对计数可下降但分母仍为当轮全清单；不新增字段和文案。
- **冻结前失败。** 分别以已登记槽缺库及结构不支持的替身取清单，验证原请求按实际失败结束，不冻结假空代、
  不为该失败自动续排，也不推进原成功观测。冻结后的未读范围、成员消失或换对象另验真实部分/失败关闭；
  正常让出仍续读同一代。
- 同测已有后继、无外部请求时自动续排、重连、参数冲突、取消、旧轮迟到结果、回执写入失败与目录同步失败。
  维护前后分别验证不新增队列、仅排空已接受轮和不造完整。历史与当前成功时间分别推进，健康来源照常发布。
  普通非 OpenCode 的回执时序继续用原夹具；记录首次导入的实际等待，核对时片与安全单位的估算。

评审期间定向复现受影响路径。通过后按本页执行约束核对四包覆盖，入口为 `scripts/run-go-test.sh ./internal/scanruntime ./internal/desktop ./internal/store ./internal/usage`。确认日志中实际执行了 `TestWithdrawContainerRestoresTheObservation`、`TestContainerCoverageReadFailuresProveNothing`、`TestLogicalRecordPages`、`TestUsageScanMeasuresItsReads` 及新增发布、回执和冷读回归。

### 10. `round-recovery` · L3

新增验证文件为 `internal/scanruntime/round_recovery_test.go` 与 `internal/store/scan_write_test.go`，分别覆盖有限 worker 的维护与恢复、双库持续占锁下的写入取消。解析版本的补充范围见第 5 项。

依赖 9。范围 scanruntime/scanruntime.go、scanruntime/receipts.go、scanruntime/serving.go、store/store.go、store/source_coverage.go、store/source_failures.go、store/perf_tx.go、ingest/rollout.go、ingest/pipeline.go、usage/source_pipeline.go、session/source_pipeline.go。按架构 T4 五项约定完成有限 worker 交接，常驻托管仍归 T4。

1. 实测空闲释放、连续后继与维护意向、维护超时及持有者崩溃，无第二写者。
   在 `cmd/agentdeck/main.go` 和 `cmd/agentdeck/desktop.go` 核对有限扫描的迁移准入，包括触发扫描的用量报告预检和新根回退。`internal/scanruntime/state_migration_test.go` 与 `cmd/agentdeck/scan_migration_test.go` 对照包级请求、公开扫描和至少一个 worker 或桌面入口，验证维护持独占意向时旧库及半迁移库不变，释放后可续迁且原计量保留。`--no-scan`、显式迁移、独立维护与其他非扫描入口维持各自语义。
2. 覆盖回执参数冲突、重复、容量和过期，重启仅恢复 CLI 义务、纯 App 取消。
3. 批间、单源、压缩、通道阻塞及每类 SQLite 写入分别取消。双库持续占锁，分别打开和关闭 trace，核对暂存、切头、废弃、回收、失败保存和暂停均分片等待。两库共用取消后 2 秒，1.5 秒后不再写 paused，检查未完成项下轮回收、连接设置恢复及至释放锁的总时长。
4. 逐事件核对三种 Scope 的覆盖、结算、发布、终态回执、回复和释放顺序，含写回执失败。
5. 验证协议与回执版本拒绝、快照格式与内容版本、解析修订及核心版本双向矩阵。复用任务 2 跨端证据，变化由 11 收口。
   私有接单协议从 3 升到 4，验证异版不接单、旧进程释放后同一请求重连。分别核对按绑定选择的回执格式 1 和 2，保持公开 wire 不变。
   解析修订的读取校验与回归仅涉及 `internal/desktop/serving_cache.go` 和 `internal/desktop/serving_schema_test.go`。使用校验和有效的快照，分别核对当前修订命中、较旧和较新修订均拒收，并验证有限命令按原规则重建。与 T4 汇合时再核对只读命中和回退。
6. OpenCode 历史代跨轮、跨进程恢复时，用有效收据确认本轮的新库存令牌。跨历史代先核对当前头部，再签发新收据。旧写者和旧轮令牌不能收尾。使用任务 9 的交接结果，在目标代绑定安装前后和第一次转移写入前退出；另注入第一次写入已安装、第二次整轮终态尚未安装时退出。令较早接受的用量请求已转到后继、原轮仍有较晚接受的会话请求，验证按轮 `Observation` 先恢复原轮再接续后继，原会话请求不移动且转移请求只恢复一次。原轮若无剩余 CLI 义务则不重开，已落盘的单域结果仍可重放。后来的代不能改写绑定；同 RequestID 重连、纯 App 取消和维护排空至多一个已排后继按原规则验证。

单独验证命令行迁移准入，逐项核对四个测试及其子用例的执行结果。报告触发扫描时，新根回退在未获准前不得建库，获准后应可初始化。

`scripts/run-go-test.sh -v -run '^(TestScanCommandMigrationAdmission|TestScanPreflightKeepsOwnershipBoundary|TestExplicitStateMigrationKeepsItsOwnAdmission|TestUsageReportScanNewRoot)$' ./cmd/agentdeck`

任务复评通过后执行五包验证。

`scripts/run-go-test.sh ./internal/scanruntime ./internal/store ./internal/ingest ./internal/usage ./internal/session`

### 11. `settlement-integration` · L3

任务 10 交付头 `f84ec74c46df41235e6f6852e89c850b75e7b5c4` 已包含 `5be12192` 合入的 T8 真实请求索引迁移 44、任务 6a 的逻辑页迁移 45 及无新增 DDL 的 I3 实现。复用该组合的迁移验证，按变更影响复核 Go 与 Swift 的版本矩阵和同负载整轮结算。与 T4 汇合时复测严格读取、显式未命中及有限入口的一次只读回退。

I3 交接另有两项必须单独核验。

1. `finishUsageInventory` 已成功、随后 `SettleTelemetry` 才返回身份待定时，本轮覆盖须为 `partial`。在 `internal/store/source_coverage.go` 及对应测试中按当前头与库存 ID 限定写入，保留修订及上次有效边界。覆盖写入失败须传播，旧轮不得覆盖新头，其他终态的约束不变。普通和分批路径都要核实。运行 `AGENTDECK_I3_STRICT_PARTIAL=1 scripts/run-go-test.sh -v -run '^TestI3Entry$/^settlementPendingCoverageIsPartial$' ./internal/scanruntime`，跳过或未运行均不能放行组合 A6。
2. 在 `cmd/agentdeck/telemetry_test.go` 的 `TestI3EntryImport` 按实际命令调用计数，分别核对准备、结算和投影的调用条件。以在命令协调层重复调用整个 `Reconciler.Settle` 的变异验证断言。运行 `scripts/run-go-test.sh -v -run '^TestI3EntryImport$' ./cmd/agentdeck`。

首轮修复增补两项验证，适用于普通轮和分批轮。

- 在结算前后用独立读连接检查未确认的本轮库存。读者不得把它视为完整，独立结算不得把它用作有效边界。覆盖写入失败、取消、重开和库存恢复后仍须满足此约束。核对上次有效边界、已提交计量、修订和重试结果。`internal/store/telemetry.go` 的变更限于轮内凭据与边界核验，沿用 I3 查询和写者等待策略。回归见 `internal/scanruntime/settlement_integration_test.go` 和 `internal/scanruntime/settlement_visibility_test.go`。
- 在 `internal/store/telemetry_ownership.go` 按提交成功的行数报告来源身份变化。首批提交失败时返回零更新，后批失败时保留已提交前缀和错误。通过 `internal/store/telemetry_ownership_commit_test.go`、`internal/usage/source_identity_commit_test.go` 对照独立连接读回的身份与返回值。

依赖 10。先在任务 10 交付头验证结算，再在隔离组合候选上核对 T8、任务 6a 及 I3 的实际依赖，不重新套用已合入的迁移。任务 6b 无额外迁移号。按当前组合，T7 的 `QuotaRetentionSchemaVersion` 拟接在 45 后取 46，后续新增迁移仍由版本契约统一核定。只依赖下游迁移候选，不要求整个下游专题先合入主线。范围 scanruntime/scanruntime.go、scanruntime/serving.go、telemetry/projection.go、scanruntime/serving_telemetry_coverage_test.go、scanruntime/source_identity_test.go、store/checkpoint_upgrade_test.go、telemetry/projection_test.go 和任务 2 的 schema 联动集合。接入轮内唯一结算与独立投影，普通轮 ScopeUsage 返回前已结算，会话失败仍结算，正常双域与分批均只结算一次。覆盖用量失败、投影失败、迟到重试和独立遥测入口。注入普通轮 finishUsageInventory 身份待定，断言唯一结算提交已证 OTel 更正、保留未证贡献、会话投影及分类仍执行、两域均传播待定且 watch.fingerprint.session 不前进。逐项确认 TestUsagePublicationSurvivesSessionFailure、TestIdentityPendingStillClassifiesReadableSessions、TestIdentityIncompleteInventoryCannotReportCompleted 执行。核对 I3 同规模首次与重复竞争、迁移空间及增删改报告，重复零新增。T2 核定组合头，分别核对核心库与会话库的版本，暂占号在此按实际装配顺序统一。按任务 2 命令验证最终 Go/Swift 核心与会话双上限、混版拒绝、旧库、升级后重建、备份、金标及原生接受与拒绝，并复跑任务 6a 的定向命令，整轮基线交 T4。I3 查询实现不在本项。

`scripts/run-go-test.sh ./internal/scanruntime ./internal/store ./internal/telemetry ./internal/usage`

### 12. `upgrade-parity` · L2

依赖 10、11。范围 scanruntime/upgrade_parity_test.go、usage/upgrade_parity_test.go、session/upgrade_parity_test.go。按 A1 矩阵建立独立预期，升级、新建、追加、重复重建逐列比对，覆盖同名、旧和未知格式、迁移、删除恢复与中断。逐端验证来源删除或移走不减已计量，恢复和副本按原键只计一次；单条 Codex 10 删行后仍为 10，截短和库内删消息同验。区分搜索移除与历史保留。同一轮扫描发现删行或截短及后续追加的 K3、K4 时，验证旧量保留且独立新增逐笔一次。缺少独立证明的累计差额不得跨缺口再加旧量，须关联缺失旧键转入待核，覆盖保持 `partial`。核对换键有证据更正、无证据只隔离受影响区间且同代再扫与重启零正文读、独立新增和续读上界提交、证明变化后定向消歧。用共享旧键的多候选夹具验证解一留一。迟到证明改变关联集合并递增版本，旧版本的条件删除须零命中、回滚并按新版本重试。再用完整复证确认一个未计候选因截短消失，只清该项，不增用量也不减旧量。其余项继续 partial，最后一项解决且覆盖复验后才完成。读取失败、取消、不完整清单均不得清除。保留非法映射回滚、改写与修订并发及脱离后复扫验收。未解差异仍阻断 A1。OpenCode 的增量与重放只在同一已观察历史集和同一最终当前视图下比较，早先读到、后来撤销的事实单列保留，不算差异。对 A→B 接管注入 source_changed、不可读、取消、提交前后崩溃，断言不清零、不双计。T3、T8 装配后重核新增交互。

**已知限制（2026-12-29 用户决定不修复，调整验收契约）。** Codex 运行期间，若外部程序原地截短日志，AgentDeck 恰在截短后、下一次追加前扫描并提交了较低的累计值，而 Codex 仍沿用截短前的计数器，下一次追加会按累计差额入账。差额包含已保留的旧量，因而多计且不提示。多计的用量会一直保留，后续扫描和显式重建都不会纠正。即使记录同时提供单笔值和累计值也会触发。此情形按现行行为做回归对照，不阻断 A1。

冻结快照 `20261210T042849` 中，累计差额大于单笔值的断点极少，只见于个别早期版本，近几个月未见。即使将这些断点全部归因于截短并假设扫描恰好落在截短与追加之间，估算的多计占比也极小。快照中未发现只能由外部原地截短解释的迹象。

`scripts/run-go-test.sh ./internal/scanruntime ./internal/usage ./internal/session`

### 13. `scan-acceptance` · L3

依赖 11、12。范围 scanruntime/profile_test.go、scanruntime/serving_batches_test.go 和隔离测量记录。增加有效回调判定测试，拒绝旧代、不可用、错列、非完整零值和多批小计；无匹配即失败，缓存等待另记。运行结构回归后按[基线与批准方案](requirements.md)做五场景实测，保存输入摘要、候选、命令、逐轮时间与覆盖。单列原单条件、工作量和处置，独立核对 A1、A5、A6 交集。OpenCode 分别报告头部扫描量、正文读取量、写入行数、发布时延和两条轴的状态，不把零正文写成零来源读取。合成回归不能替代完整语料或版本验收。交主控按交付结果更新原单，专题收口再同步稳定契约，并在 `cli-manual.md` 的用量报表说明写明：OpenCode 首次导入可能需要数分钟，包括带 `--client` 的查询；`usage stats` 与 `usage summary` 可用 `--no-scan` 先查看已有数据。

`scripts/run-go-test.sh ./internal/scanruntime`


#### 正式 A5 对照入口

对照编译自 `v0.10.0^{commit}`，记录 SHA，候选编译自实际装配 SHA。两侧使用同一份私有 `a5-probe.go`，只接 `scanruntime.Client{ForceLocal: true, AppOwned: true}` 的 `ScopeBoth` 和发布回调。用 acceptance 标签挂现有受限账号解析器。探针、复现和计数文件放 `$HOME/.local/state/agentdeck-controller/v0.11.0/incremental-ingest/r3/`。由本任务先在小夹具校准两侧相同的采样定义。trace 使用同一只读计量口径，现行码缺少分项计数的部分用任务 1 的相同观测点构建专用对照，仅加计量接线并留存补丁与二进制摘要。不得把现行缺失的字节数当零或把候选采样开销算作收益。

**复制与种子检查。** 完整语料复用预制 v0.9.0 配对的 `stable`、`c`、旧二进制和原沙箱。下面从两个已就位的精确候选工作区构建，不操作预制原件。使用其原临时根是为了保留绝对路径，目录已占用即退出。APFS 副本 inode 仍可能改变，须在副本恢复检查点配对，不能把拷贝扰动计进升级。小样本用首轮 516 来源选择和哨兵，另从封存快照 `scripts/real-corpus.sh clone 20261210T042849 "$slice_clone"` 创建隔离输入，命令非零或存在 PARTIAL 则不计。`slice_clone` 为本轮独占临时根下不存在的目标。两个语料规模分别报结果。

```bash
set -euo pipefail
umask 077
t2_a5="$HOME/.local/state/agentdeck-controller/v0.11.0/incremental-ingest/r3"
t2_prepared="$HOME/.local/state/agentdeck-controller/corpus-prepared/20261210T042849-v0.9.0"
t2_trial=/private/tmp/adrc.v91YRa
test ! -e "$t2_trial"
mkdir -m 700 "$t2_trial" "$t2_trial/a" "$t2_trial/t" "$t2_trial/diag"
for item in stable c old profile run; do
  /bin/cp -cRp "$t2_prepared/$item" "$t2_trial/$item"
done
test ! -e "$t2_trial/c/PARTIAL"
test -s "$t2_trial/stable/agentdeck.sqlite3"
test -s "$t2_trial/stable/sessions.sqlite3"
/bin/cp -cRp "$t2_trial/stable" "$t2_trial/o"
# 先从隔离副本的原始记录验证 UTC 日，再加入哨兵。旧版首次扫描及两类种子必须使用已加入哨兵的副本。
/usr/local/bin/python3 "$t2_a5/prepare-a5-day.py" prepare "$t2_trial/c/home" "${day_utc:?}" \
  "$t2_trial/expect.json" "$t2_trial/diag/day-before-old.json" \
  "$t2_trial/diag/sentinel-base.jsonl" "$t2_trial/diag/sentinel-append.jsonl"
A5_REQUIRE_CLEAN=1 bash "$t2_a5/build-a5-probe.sh" "$reference_repo" "$t2_trial/reference" "$t2_trial/diag/reference" "$candidate_repo" "$t2_trial/expect.json"
A5_REQUIRE_CLEAN=1 bash "$t2_a5/build-a5-probe.sh" "$candidate_repo" "$t2_trial/candidate" "$t2_trial/diag/candidate" "$candidate_repo" "$t2_trial/expect.json"
"$t2_trial/run" old "$t2_trial/c/home" "$t2_trial/o" "" ndjson scan > "$t2_trial/diag/old.ndjson"
jq -es 'last | .type=="result" and .partial==false and .data.usage.state=="completed" and .data.session.state=="completed"' "$t2_trial/diag/old.ndjson"
```

`reference_repo` 和 `candidate_repo` 是调用前绑定并核实内容状态的两个工作区。`run` 在内核沙箱中设置隔离 HOME、备用账号、短 TMPDIR 和 UTC，限制真实用户目录与网络。只操作独占临时根，采样后只保留聚合记录，再清理本轮副本。若旧 worker 启动，等本轮扫描锁释放且进程退出再复制状态，不按名称停止进程。

比较副本两库实际 schema、旧清单计数与端点、实际源路径和源证明。用同一 `o` 路径和同一份输入原地复扫旧版预热，验证两域、逐源归属和用量与配对基准一致。复制导致旧 checkpoint 需要重新认证时，先在复制的已计库上让旧版离线稳定并复验收敛，复用现有已计状态，成本另记。无法证明源路径都指向副本、检查点确与副本匹配或两域完整，则该轮无资格。不得清库、改写预制原件或把 PARTIAL 当作直升起点。已稳定后只按试次复制状态库，固定输入文件的路径与 inode，不在配对内重克隆输入。

- **跨级首扫**。等旧 worker 退出，将旧版稳定的 `o` 复制为只读种子 `seed9`，两侧从它分别恢复到 `o`。按同样操作移走副本的 serving 文件，计时从旧账首次进入参考版或候选版，保留迁移，按同一快照和旧检查点配对。
- **v0.10.0 直升**。从 `seed9` 启动参考版预热，待两域完整并实际读回 `SessionPrepared` 后复制状态作为 `seed10`。对照与候选分别从 `seed10` 恢复并以同样方式移走副本快照，直接运行首轮。验明两侧起点均为 v0.10.0 库，旧账匹配且未提前运行目标版迁移。冷显示以读回判据确认，避免把就绪分流差异混入升级成本。
- **四格稳态**。每侧每试次在同一个 `o` 的新副本上用该侧探针 `warm` 模式预热到实际 SessionPrepared，预热不计时。保留文件为 ready，按相同动作移走本轮副本 serving 文件为 cold。不从另一状态根搬快照。零变化直接请求，单源先对两侧同路径哨兵追加相同的定稿字节。两次试验之间在原 inode 上恢复哨兵内容，再从状态种子恢复和预热，不简单沿用上一试次的检查点。启动前核验实际就绪状态和两侧可比较内容，否则本试次作废。

稳定后保存种子并生成直升起点的命令如下。先确认上一试次进程已退出，两库完整且无活动写者。`day_utc` 固定为夹具业务日。试次恢复先把本轮旧 `o` 移出，然后恢复所选种子。稳态试次为各侧通过 warm 模式构建符合自身版本的快照后，才按条件移走。

```bash
/bin/cp -cRp "$t2_trial/o" "$t2_trial/seed9"
t2_a5_restore_seed() {
  case "$1" in seed9|seed10) ;; *) return 2;; esac
  test -s "$t2_trial/$1/agentdeck.sqlite3"
  test -s "$t2_trial/$1/sessions.sqlite3"
  test ! -e "$t2_trial/o/scan.lock"
  if test -d "$t2_trial/o"; then
    old_state=$(mktemp -d "$t2_trial/retired.XXXXXX")
    /bin/mv "$t2_trial/o" "$old_state/o"
    /bin/rm -rf "$old_state"
  fi
  /bin/cp -cRp "$t2_trial/$1" "$t2_trial/o"
}
t2_a5_restore_seed seed9
"$t2_trial/run" reference "$t2_trial/c/home" "$t2_trial/o" "" json warm "$day_utc" -
/bin/cp -cRp "$t2_trial/o" "$t2_trial/seed10"
# Before each measured run restore seed9 or seed10 as described above.
# For a matching cold start remove only the private copy of the snapshot:
if test -f "$t2_trial/o/desktop-serving-snapshot.json"; then
  /bin/rm "$t2_trial/o/desktop-serving-snapshot.json"
fi
```

单源格将 `diag/sentinel-append.jsonl` 追加到隔离 HOME 的 `.codex/sessions/agentdeck-a5-sentinel.jsonl`。用 `diag/sentinel-base.jsonl` 原位恢复该文件，保留 inode，再按上述步骤恢复种子。日期校验在每一计时试次启动前执行，两侧采用相同流程。

每一试次在本轮已有 `o`、独立预期 `expect.json` 与空私有 trace 目录后，用以下相同入口。`side` 只取 reference 或 candidate，`scenario` 只取 ready、cold、upgrade，`day_utc` 是两侧共同的 UTC 业务日。warm 调用也走此入口，trace 参数为空且预期参数为 `-`。

```bash
/usr/local/bin/python3 "$t2_a5/prepare-a5-day.py" verify "$t2_trial/c/home" "$day_utc" \
  "$t2_trial/expect.json" "$t2_trial/diag/$trial_id-day.json"
mkdir -m 700 "$t2_trial/trace-$trial_id"
"$t2_trial/run" "$side" "$t2_trial/c/home" "$t2_trial/o" "$t2_trial/trace-$trial_id" json \
  "$scenario" "$day_utc" "$t2_trial/expect.json" "$t2_trial/diag/$side/build.json" \
  "$t2_trial/diag/$trial_id-day.json" > "$t2_trial/diag/$trial_id.ndjson"
jq -es 'any(.[]; .kind=="callback" and .first_valid==true) and (last | .kind=="done" and .final_ready)' \
  "$t2_trial/diag/$trial_id.ndjson"
```

同一参考表独立列出各 Token 列和业务日，验证回调由该请求生成、发布标识区别于计时前缓存且代际可用。检查两侧均记录本轮终态、清单与结算完成后的时长，成功发布取 trace 的 `publication.commit`，CPU 取探针进程资源，按任务 1 的分类核对正文、验证和数据库读取量及事务。按需求先预热、再至少五组交替配对，固定场景和输入，记录拒绝轮与原因、命令、版本、资源负载和聚合结果。完整语料和定量夹具均按已批准门槛独立报告。原始回调和完整源信息留在本轮临时根。
