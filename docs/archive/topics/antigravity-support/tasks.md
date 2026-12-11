---
status: historical
created: 2026-12-01
retired: 2026-12-09
---

# Antigravity 本地支持 — 任务

来源为 Beads `ad-antigravity-support` 和用户 2026-12-01 指令。工作区 `agent-deck.topic.antigravity-support` 使用 `feature/antigravity-support`，创建基线为 `main` 的 `73e6f01dd1747cac714884ef89af1e7a70349282`（Core Schema 39）。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| ux/cli.md | [x] | [x] |
| ux/menubar.md | [x] | [x] |
| ux/settings.md | [x] | [x] |
| ux/widget.md | [x] | [x] |
| architecture.md | [x] | [x] |
| tasks.md | [x] | [x] |

本主题为 CLI、菜单栏、Settings 和 Widget 各声明一份 UX 文档，使用一份架构文档定义共享契约。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `agy-schema-backup` | [x] | [x] |
| 2. `agy-native-sources` | [x] | [x] |
| 3. `agy-observation-views` | [x] | [x] |
| 4. `agy-statusline` | [x] | [x] |
| 5. `agy-manual-refresh` | [x] | [x] |
| 6. `agy-quota-measurement` | [x] | [x] |
| 7. `agy-desktop-app` | [x] | [x] |
| 8. `agy-widgets` | [x] | [x] |
| 9. `agy-integration` | [x] | [x] |

## 开始条件与验证

- 实现交接以 `51a1acfabf8375830c8dd9aa52364cc0366acfef`（Core Schema 39）及架构 Round 2 为基线。依赖项通过评审后交接，复用其已验证接口。共享文件以下文各切片所列符号划界。任务 6 和 7 可在其前置任务交接后并行，按 `internal/desktop` 中采样服务与订阅投影的不同文件工作。[架构复评](reviews/architecture.md)
- 四份 UX 已在 Stage 7a 无实质变更升格为 `final`。各评审记录的 Stage 7a 条目已登记与架构 §8 的最终对账，以及框架评审、原型与门禁证据的复用。后续如有行为、文案、契约或标本的实质变化，须重新完成对应 UX 定稿与评审。[CLI](reviews/ux-cli.md) · [菜单栏](reviews/ux-menubar.md) · [Settings](reviews/ux-settings.md) · [Widget](reviews/ux-widget.md) · [文档工作流](../../../documentation-workflow.md)
- 2026-12-03 用户修订后，CLI、菜单栏、Settings 按官方 usage 方案重新完成受影响范围的定稿与评审。任务 5–8 记录各自已签名交付的范围，官方 usage 增量由任务 9 收口。
- 隔离 home、XCTest 宿主、状态根、SQLite/JSONL 和版本化脱敏夹具，注入记录 argv、env、时钟及调用次数的执行器。代理验证和自动化测试统一使用模拟原生命令。真实 CLI 的版本、额度查询和身份验证由操作者按 G1–G4 分别登记。原始凭据和厂商账号接口沿用需求的隐私边界。[需求与验收](requirements.md)
- Go 统一使用 `scripts/run-go-test.sh`。切片开发与评审用下列定向命令，`-run 'Antigravity'` 匹配相应新增顶层回归测试并核对实际命中。任务 1、7、8 各自完成受影响的 Swift 编译与定向 XCTest。完整 Go、涉及的 race、原生套件与构建按项目矩阵在最终相关候选 PASS 后合并执行一次，见任务 9。CLT verifier 证据仅覆盖合成 wire 契约。隐私检查使用 `bash scripts/check-privacy.sh`。证据绑定候选内容，精确提交上的等效 CI 可复用。[项目验证矩阵](../../../../.agent-instructions/project-rules.md#testing-and-verification--测试与验证)

### 共用验证命令

任务 3、4、5、7 的 CLI 或 Desktop JSON 形状发生变化时，在 `cmd/agentdeck/e2e_test.go` 的隔离流程覆盖变更，更新 `cmd/agentdeck/testdata/phase7/gui-json-contract.json`，再清除更新变量，复跑隔离流程中的命令契约与凭据防泄漏断言，并由 `cmd/agentdeck/contract_test.go` 核对入口和字段契约。

```bash
UPDATE_AGENTDECK_GOLDEN=1 scripts/run-go-test.sh ./cmd/agentdeck -run '^TestIsolatedEndToEndFlow$'
scripts/run-go-test.sh ./cmd/agentdeck -run '^Test(IsolatedEndToEndFlow|GUIJSONContractFixture)$'
```

在仓库根目录的 Bash 会话定义下列函数后运行各切片的定向命令。SwiftPM 编译 `AgentDeckShared` 并运行 `AgentDeckSharedTests`。App 与 Widget 的 XCTest 使用 Xcode 的 `AgentDeck` scheme。在工作树构建锁内先用 Debug 构建脚本产出 Xcode 工程要求的嵌入 helper，再复用同一 DerivedData。测试宿主使用独立临时 home 和 App Group，主动路径只用模拟执行器。

```bash
agentdeck_slice_swift() (
  set -euo pipefail
  swift_action=$1
  shift
  slice_root=$(mktemp -d /private/tmp/agentdeck-macos-swift.XXXXXX)
  trap 'rm -rf "$slice_root"' EXIT
  mkdir -p "$slice_root/home"
  env HOME="$slice_root/home" CFFIXED_USER_HOME="$slice_root/home" \
    swift "$swift_action" --package-path apps/macos --scratch-path "$slice_root/swift" "$@"
)

agentdeck_slice_xctest() (
  set -euo pipefail
  source scripts/macos-build-lock.sh
  slice_root=$(mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXX)
  slice_products="$slice_root/products"
  debug_products="$slice_products/DerivedData/Build/Products/Debug"
  cleanup() {
    macos_child bash scripts/unregister-macos-bundles.sh \
      "$debug_products/AgentDeck.app" "$debug_products/AgentDeckWidget.appex" || true
    rm -rf "$slice_root"
  }
  trap cleanup EXIT
  test_home="$slice_root/home"
  mkdir -p "$test_home"
  lock_macos_build "$(pwd -P)" "$slice_products"
  AGENTDECK_MACOS_BUILD_DIR="$slice_products" AGENTDECK_APP_CONFIGURATION=Debug \
    AGENTDECK_MACOS_LOCKED_HELPER_ROOT="$macos_locked_helper" \
    AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT="$macos_locked_products" bash scripts/build-macos-app.sh
  macos_child env HOME="$test_home" CFFIXED_USER_HOME="$test_home" \
    AGENTDECK_TEST_HOME="$test_home" TEST_RUNNER_AGENTDECK_TEST_HOME="$test_home" \
    xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck \
    -configuration Debug -destination 'platform=macOS' -derivedDataPath "$slice_products/DerivedData" \
    -parallel-testing-enabled NO "$@" CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= test
)
```

## 实现边界

### 1. `agy-schema-backup`

- 前置为已审定的需求、UX 输入和架构。负责架构 §3.2、§6 的 Schema 40 持久形状和备份边界。使用版本事务的 7 个加列、双槽表及按 `usage_sessions` 客户端删除的触发器。新增 `ClientAntigravity`。建立窗 known 位、可空余量/池/精度、禁用水位和 Credits 最少持久字段。旧行沿用原值，较早 schema 在同一读快照使用常量/NULL，空重置时间在 SQL `''` 和 Go 零值间往返，空 boot 保持可读并交由绑定逻辑拒绝无证据观测。写入端基于版本栅栏逐级迁移，失败全回滚，重试可通过。新旧二进制的超前库拒绝先于写库或恢复。Core 40 只采纳同版双域 Serving 发布，Swift 上限一同改为 40。旧 v1 payload 仍按局部兼容规则解码。
- 文件为 `internal/store/{store.go,migrations.go,quota_session_samples.sql}` 及新增 Schema 40 DDL，更新 `internal/store/claude_local_quota_migration_test.go` 与 `internal/store/quota_sample_migration_test.go` 中把最终升级版本固定为 39 的断言，`internal/quota/{model.go,state.go,state_test.go,store.go,identity_snapshot.go}` 中持久字段及版本读写。`state.go` 的 `Observation` 扩展 known 位、可空余量/池/精度及禁用状态，与 `store.go` 的 `writeQuotaWindow`、`queryStored`、`SnapshotReader.Windows` 同步，测试旧行缺省映射、明确未知及合法数值零的往返。业务墓碑合并、端点和界面映射分别交给任务 4、6、7。
- Serving 版本矩阵和金标涉及 `internal/desktop/{serving_schema.go,serving_schema_test.go,fixtures_test.go}`、`cmd/agentdeck/{serving_schema_contract_test.go,snapshot_performance_contract_test.go}` 和 `cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`。在 `internal/desktop/serving_schema_test.go` 更新以 39 为当前上限及发布版本的断言，保留旧版之间的兼容矩阵。Swift 对齐 `apps/macos/AgentDeckShared/DesktopWire.swift` 的 `DesktopServingGenerationV2.maximumSupportedCoreSchema` 和 `compatibleCoreSchema`。`apps/macos/AgentDeckTests/DesktopWireTests.swift` 的 `testSchemaAheadFixtureDecodesVersionsAndHookRefusals`、`apps/macos/AgentDeckTests/DesktopRefreshCoordinatorTests.swift` 的 `testServingAcceptsKnownSchemasAndRejectsUnknownFutureSchema`、`apps/macos/AgentDeckVerification/main.swift` 的 schema 上限/兼容矩阵及 `desktop/fixtures/v1/verify.swift` 的 schema-ahead 断言随 Core 40 同步。Core 40 的活跃 Serving 校验接受同版双域发布，旧 v1 兼容标本继续验证独立的解码路径。
- 备份涉及 `internal/backup/{backup.go,backup_test.go}`。导出私有副本及恢复目标同样清理 `quota_windows_v2`、`quota_envelopes_v2`、`quota_identities`、`quota_alert_notices_v2`、`quota_session_samples`、`quota_antigravity_samples` 和 `quota.statusline*`（现有 Claude 键及 Antigravity 键），按存在性兼容旧表。更新 `backup_test.go:1197-1208` 的旧导出断言，带非空哨兵同时检查六表与两端同意。复用 secure delete、checkpoint、compact、冲突保护、恢复回滚及新 snapshot epoch。接纳三端的 `origin_overrides`、保留 `origin_preferences`，继续校验键、复合唯一性、revision 和绑定。保留合规历史用量/计价及显式索引。清除派生分类与回执、私有探测/身份/命令/配置、指纹、守卫/密钥及 App Group。恢复以目标机自身原生来源重建。
- 验收 L3。以真实 SQLite 夹具覆盖 fresh、39→40、旧版读和迁移、失败重试、ahead、合法与非法槽位/窗列组合、会话删除、空 boot/重置和两域 Serving 兼容。备份/恢复往返断言三端覆盖与 revision、非法客户端拒绝、允许设置和历史事实保留、本机状态全清。用生成命令更新生产者金标并保留手写旧 wire。复跑不带更新变量的命令，核对 Schema 40、旧版和 ahead 的 Go/Swift 结果。[架构](architecture.md#6-core-schema-40-与升级)
  - `AGENTDECK_UPDATE_FIXTURES=1 scripts/run-go-test.sh ./internal/desktop -run '^TestCanonicalFixturesAreReproducibleProducerOutput$'`
  - `AGENTDECK_UPDATE_SNAPSHOT_PERFORMANCE_FIXTURE=1 scripts/run-go-test.sh ./cmd/agentdeck -run '^TestSnapshotPerformanceContractSyntheticCorpus$'`
  - `scripts/run-go-test.sh ./internal/store ./internal/quota ./internal/desktop ./internal/backup -run 'Antigravity|^TestServing|^Test(CanonicalFixturesAreReproducibleProducerOutput|ClaudeLocalQuotaMigrationPreservesQuotaRows|QuotaSampleNumberedUpgrade|PortableQuotaIdentityScrubsCoreBytes|RestoreClearsStatusLineConsentAsMachineLocal|RestoreDiscardsAccountBoundQuotaState)$'`
  - `scripts/run-go-test.sh ./cmd/agentdeck -run '^Test(NativeServingReaderSupportsCurrentCoreSchema|SnapshotPerformanceContractSyntheticCorpus)$'`
  - `agentdeck_slice_swift test --filter 'DesktopWireTests|DesktopRefreshCoordinatorTests'`
  - `agentdeck_slice_swift run AgentDeckFoundationVerifier "$PWD"/desktop/fixtures/v1/snapshot-{complete,partial,empty-client,legacy,schema-ahead}.json`
  - `swift desktop/fixtures/v1/verify.swift desktop/fixtures/v1/snapshot-{complete,partial,empty-client,legacy,schema-ahead}.json`

### 2. `agy-native-sources`

- 依赖 `agy-schema-backup`。负责架构 §1 的共同路径准入、§2.1 和 §2.2 的采集端。CLI、App 2.0、IDE 三根固定为物理 home 下的 `.gemini/antigravity-cli`、`.gemini/antigravity`、`.gemini/antigravity-ide`，逐组件和打开时重验，拒绝链接、越界、错误类型、环境重定向和非白名单。只读快照显式取摘要列，主库与 WAL/SHM 同样准入，缺可信侧车记暂不可读。摘要 URI/项目、app_data_dir、可见 title/preview、父子证据和单组件会话 ID 各按契约消费。消费 `<app-data-dir>/brain/<id>/.system_generated/logs/transcript.jsonl`。同目录的 `transcript_full.jsonl` 只在主日志不可用且形状可识别时使用，二进制 conversations 来源排除。摘要及合格日志变化同时驱动用量和会话索引。本地监听维护三个根和受限路径谓词，包括侧车、两个日志、CLI settings/onboarding 和缺目录创建，Swift FSEvents 镜像由任务 7 接入。
- 文件为 `internal/platform` 新增原生路径准入及测试，`internal/ingest/{ingest.go,pipeline.go,rollout.go}` 的发现/解析注册、新适配器与 SQLite/JSONL 夹具，`internal/scanruntime/serving.go` 和相邻扫描发布，`internal/usage/usage.go` 的游标和事件发布，`internal/session/{session.go,source_pipeline.go}` 的清单、FTS 及可见文本，`internal/activity/classify.go` 和工具元数据，`internal/watch/watch.go` 及 `cmd/agentdeck/main.go` 的 Watch 枚举入口。
- 验收 L3。验证无白名单外文件读写、活跃 WAL 的已提交视图、读取中变化不推进游标、append/partial/rotate/replace/retry、同代双域发布、CLI/App/IDE 与主备择优、冲突部分覆盖。用 `conversation_id + step_index` 的稳定事件键证明去重，`CHECKPOINT` 不写调用，验证 RFC3339 时间、原始模型、普通 input/cache read/output、溢出和未知，逻辑输入为普通 input 加 cache read。覆盖 §2.2 全部工具映射、ID/序号、planning/delegation、盐化摘要和安全结果枚举。只在 FTS 接收 `USER_INPUT` 与 `PLANNER_RESPONSE` 可见文本，用哨兵证明正文不进入 core，thinking、系统/临时文本和工具原文被过滤。暂不可读保留旧数据，所有源确认清理后删除索引而保留历史消耗，compact 重放不重计。运行 `scripts/run-go-test.sh ./internal/platform ./internal/ingest ./internal/scanruntime ./internal/usage ./internal/session ./internal/activity ./internal/watch ./cmd/agentdeck -run 'Antigravity|TailAnchorKeepsSuccessiveAppendsIncremental|MultiSessionAppendMatchesFullScan'`，竞态和隐私证据在任务 9 汇总。[架构](architecture.md#2-会话采集工作信号与计价)

### 3. `agy-observation-views`

- 依赖 `agy-native-sources`。负责架构 §1 客户端准入、§2.2 分类、§2.3 计价、§3 扩展发现和 §7.1 的 Go 用量/会话 scope。复用 V1 请求事实和 `models.dev` 分层。原样 ID/显式别名优先，第二次仅剥一次已知推理尾档，保留 raw slug，档位不映射 speed tier。按受支持第一方厂商和调用时间选费率，分别计普通与缓存组件。只用调用/可证区间的历史订阅或 Gemini API key 证据，缺证据为 `unknown`，保留可得 API 等价价、近似覆盖和 `unpriced_models`，零价须有证据。ChatGPT 政策加 `event.Client == "codex"`，Antigravity 的未证池留空以供任务 6 返回 `pool_unresolved`。
- 文件为 `internal/usage/{request_pricing.go,catalog_pricing.go,session_quota.go,signals_report.go}` 的上述消费，`internal/sessionorigin/{sessionorigin.go,selection.go}` 的三端分类和回执，`internal/extension` 的 `CanonicalID`、默认 discoverer、原生层级和能力验证，`internal/desktop/{desktop.go,session_scope.go,widget_summary_test.go}` 的用量、会话和 Widget summary scope 投影与回归测试，`cmd/agentdeck/{main.go,session_origin.go,desktop.go}` 的对应读入口、单项/批次选择、格式与回归测试。扩展按 §3 限定 `~/.gemini/config/`、App MCP 配置及 `.agents/`、`.agent/`、`_agents/`、`_agent/` 项目层级。只投影 plugin/skill/mcp 安全元数据，保留原生 ID、指纹、层级去重和冲突诊断。缺少经验证的原生开关时为只读能力，管理动作须满足已有授权与写入守卫。以正向父步骤委派及辅助用途证据或同代维护证据分类，根与未证子任务为 work，缺派生为 unknown，保留 override 优先、revision/request 重放和 All 消耗。
- `SessionScopeBatchClients` 和 `widgetBatchClients` 扩为 `all,codex,claude,antigravity`，三个周期产生 12 个同代选择。在 `internal/desktop/desktop_test.go` 和 `cmd/agentdeck/desktop_test.go` 同步更新 scope 与批次断言，客户端选择由 3 增至 4，周期组合由 9 增至 12。用同一批次结果更新 `desktop/fixtures/v1/session-scope-batch.json` 及单项读对照，保留已确认的 scope、顺序、代次和全批接受/拒绝规则。Swift 消费端与 12 项断言由任务 7 承接。
- 验收 L2。实际 CLI 和 fixture 覆盖 usage stats/signals、会话 list/search/show/exclude/classify、扩展 list/scan/show/doctor 的参数、过滤、分页、ID 冲突、局部覆盖和只读效果。原有 Provider/Credential、Run、Shell、attribution Hook 继续双端，按 CLI §1 对参数位置逐项断言 stderr/JSON/退出 2 及零副作用，`usage hook --client all` 只处理两端。验证原生命令与私有配置无泄漏、扩展发现零启动。比较多厂商、内部模型、别名尾档、缓存上下文、明确零费率、实时配置改变与历史证据，验证 Antigravity OpenAI 调用无 ChatGPT 政策。Go wire 覆盖四种选择、全统计和工作会话范围、旧缺 scope 与明确空 scope。CLI/Desktop JSON 形状变化按共用验证命令更新并验证金标。若 scope 影响性能金标，复用任务 1 的生成与验证命令。[CLI](ux/cli.md) · [架构](architecture.md#3-扩展诊断与备份)
  - `AGENTDECK_UPDATE_FIXTURES=1 scripts/run-go-test.sh ./internal/desktop -run '^Test(CanonicalFixturesAreReproducibleProducerOutput|WidgetBatchFixtureIsReproducibleProducerOutput)$'`
  - `scripts/run-go-test.sh ./internal/usage ./internal/session ./internal/sessionorigin ./internal/extension ./internal/desktop ./cmd/agentdeck -run 'Antigravity|^Test(CanonicalFixturesAreReproducibleProducerOutput|WidgetBatchFixtureIsReproducibleProducerOutput|SessionScope|WidgetBatch)|^Test(BuildReadsCompleteIsolatedSnapshot|CanonicalFixturesDecodeAndExcludeForbiddenKeys|SessionsPeriodsAreProducerComputedForEveryScope|DesktopSessionScopeCommand)$'`

### 4. `agy-statusline`

- 依赖 `agy-observation-views`。负责架构 §3.1、§4.1–4.3、§4.5 的静态与被动部分及 §7.1 的本机投递守卫。选端/读开关先判定，静态解析按 `modelProvider == "gemini"`、GCP/已证企业或 ADC、未知/不可读、缺省个人路线顺序。onboarding 只作已证辅助。首次阻断、从未采到、同代失败保留和已证旧上下文失效用各自投影。覆盖路由重新开放水位、开机单调时戳、代次/账号比较及 `route_unknown` 临时隐藏。版本化 StatusLine 拒绝重复键、超限、坏形状，限安全桶和顶层字段，百分比与无单位余量独立，优先有效绝对重置，保留未知。桶键取版本登记键或 `agy:` 加原 ID 的 SHA-256，池、共享、跨度与精度只用已证映射。`banked_resets` 依经验证的语义投影，`plan_tier` 自 2026-12-07 起只经套餐名安全过滤，缺证保持 `not_reported`。按实际时间/来源合并、同刻手动优先的规则准备窗口写入，部分帧保留顺序与年龄，禁用墓碑挡较早帧。未知占比与禁用行排除差值比较、排序和提醒，未知跨度按最早观测及两倍间隔判陈旧。用独立 `quota-identity-antigravity.key`、域分隔 HMAC 及本机 key ID 证明当前与每窗归属，全窗（含将被裁减者）有证才确认。已证换号、签出、改道或密钥重置同事务推进代次并清前代窗口、套餐、Credits、提醒、身份关联和测量。
- 文件为 `internal/quota/{settings.go,gate.go,statusline.go,model.go,state.go,state_test.go,store.go,identity_secret.go,identity_transition.go,identity_reconfirmation.go,capture_entry.go,identity_write.go,quota_delivery_guard.go,quota_delivery_file.go}` 及原生适配器/夹具，`internal/usagehook` 的 `Manager.ManagedCommands` 与状态栏配置读写，`internal/doctor/{managed_command.go,managed_command_test.go}`、`internal/desktop/{subscription.go,subscription_identity.go,subscription_test.go}` 的本地投影，`cmd/agentdeck/quota.go` 的只读 quota、settings/statusline handlers 及 `cmd/agentdeck/quota_capture.go`。由 Go 产出 §4.3 的 `statusline_clients`/`statusline_restores`，按端独立 consent、owner、安全指纹和恢复信息，旧 Claude 字段兼容。采样落定调用由任务 6 接入同一捕获事务，主动路径装配由任务 5 负责。
- 在 `internal/quota/state.go` 统一 `Accept` 与 `SelectObservation` 的按端择新规则。Antigravity 同刻优先 `antigravity_quota`，Claude 保留既有优先级。`ApplyObservation` 的差值重置只比较两侧均已知且启用的合格读数。`used_percent_known=0` 和禁用行按水位规则接纳，保留已有比较历史，禁止参与差值重置或写入 `Prior`。用 `internal/quota/state_test.go` 覆盖双向到达顺序、未知和禁用位于任一侧、墓碑后有效读数以及 Claude 优先级兼容。
- `internal/desktop/subscription.go` 的 `SubscriptionSnapshot` 由同一快照内的额度设置产出 additive `selected_clients`，区别选端事实与客户端记录的可用性。已知空选集编码为 `[]`，读取关闭仍保留选端，缺乏选端事实允许省略字段。覆盖选中但暂无行、未选、已知空集合及旧 wire 缺字段。任务 7 解码并发布 App Group，任务 8 按槽消费。
- 授权使用已有路径守卫、独立键 `quota.statusline.antigravity` 和私有恢复记录。`desktop quota-statusline` 与隐藏的 `quota capture` 按 `--client antigravity` 分发，省略客户端按 Claude 处理。启用仅替换 `statusLine` 为 `type=command`、经校验的 capture argv、`enabled=true`、`stack_with_default=true`，此前的原始 JSON 值或缺键以及默认栏和链式命令保留。Settings/statusline 读预览、写入、补偿和读回同持物理根的 `quota-refresh.lock`，忙或无变更给安全结果。验证写前记录/原子替换/指纹、提交失败、跨资源中断、重放及父选项多端撤回补偿。按端初始化四个投递对象 `quota-delivery-antigravity.lock`、`.quota-delivery-antigravity.lock.pending`、`user.agentdeck.quota-delivery-antigravity-lock` 和 `quota-delivery-antigravity.epoch`，先持守卫再写代次镜像和 SQLite，捕获只尝试已准备好的同端守卫。原命令完整 stdin/stdout 优先，反递归及超限保全输出。之后共享唯一 200ms deadline，`store.OpenExisting` 禁止创建丢失库，`BEGIN IMMEDIATE` 写前和提交前重验。回滚/PRAGMA 用剩余预算，耗尽或清理失败标为 `driver.ErrBadConn`，锁竞争 fail-open 退出 0。
- 验收 L3。隔离夹具逐项覆盖选择迁移、防隐式同意、两端均可安全撤回、读回确认、独立安全原因（含 `restore_incomplete`）、旧命令/所有权/指纹与双进程失败边界。只读 quota 同一快照、零写入和零子进程，精确文本/JSON 对照 CLI §2，未知占比 `—`、原始余量只在 JSON。doctor 只读输出 §3.1 的排序、四个新原因组合、混合 `next` 和首恢复命令，同步更新 `internal/doctor/managed_command_test.go:87` 的 `statusline-mismatch` 断言，Claude 单端恢复命令为 `agentdeck desktop quota-statusline enable --format json`。任务 7 将四个原因组合原子纳入 Go AST 词表、金标和 Swift Health。CLI/Desktop JSON 形状变化按共用验证命令更新并验证金标。运行 `scripts/run-go-test.sh ./internal/quota ./internal/usagehook ./internal/doctor ./internal/desktop ./cmd/agentdeck -run 'Antigravity|^Test(ManagedCommandOwner|ApplyObservation|SelectObservation|Accept)'` 与 `bash scripts/check-privacy.sh`。G2、G4 提供真实配置恢复和账号隔离证据。[CLI](ux/cli.md) · [Settings](ux/settings.md) · [架构](architecture.md#4-option-b-额度采集)

### 5. `agy-manual-refresh`

- 依赖 `agy-statusline`。负责架构 §1 的执行文件信任链、§4.4–4.5 主动路径和 §7.1 Go 通知。`cmd/agentdeck/quota.go` 的 `runDesktopQuotaRefresh`、提醒 envelope/ack，`internal/quota/{refresh_schedule.go,refresh_core.go,scheduler.go,alerts.go,quota_delivery_guard.go}`、Antigravity 执行器与版本形状夹具。普通/周期、`--local-only`、隐藏 `--legacy-manual` 与显式 `--manual` 按四级流转，显式标志两两互斥。Codex/Claude 旧手动路径继续由 legacy 模式触发，Antigravity 仅显式入口主动。含该端的任何周期在 refresh 锁内校准守卫及崩溃后的 epoch，以当前 SQLite 代次为准。复用物理根跨进程锁、单飞、50 秒总预算与 `RefreshCycle`，发布重验门禁/设置、水位及 `revalidate_seq`，子进程期间释放 SQLite 写事务。任务 6 接入原生命令发起前的样本绑定。
- `internal/quota` 的 Antigravity 执行器导出只读可执行存在性查找函数，主动路径与可复用的诊断查找共用信任链。优先 `exec.LookPath("agy")`，仅 `exec.ErrNotFound` 检查 `~/.local/bin/agy`。固定候选沿用 `internal/quota/claude_exec.go` 的内核顺序解析链接与 `..`，校验目录及文件所有权、写位、sticky 和 Darwin ACL。查找只验证可信绝对路径和存在性，拒绝 App Bundle 与 ACP 路径，禁止试运行。任务 5 在 `internal/quota` 交付查找和回归测试，供诊断复用。§3.1 的 `managed_command_owner` 检查及其测试由任务 4 的 `internal/doctor/{managed_command.go,managed_command_test.go}` 负责。`internal/doctor/doctor.go` 的 `Service.Check` 向 `doctor.Report` 新增 `Check.Name` 须有架构 §3.1 登记，并通过 `internal/doctor/vocabulary_test.go` 和 `apps/macos/AgentDeckAppTests/MenuBarViewModelTests.swift` 的白名单校验。
- 查找及子进程共用可信 PATH。从空环境保留允许的 HOME、私有 TMPDIR、可信 PATH 和安全 locale，剥除 `GEMINI_HOME`、全部 `AGY_*`/`ANTIGRAVITY_*` 及账号/路由/凭据/代理覆盖。无 shell、stdin EOF、限制双流、跨读边界识别 `Authentication required.` 后立即取消并回收进程组。先仅一次 `/quota`，同周期或当前同可比账号有新鲜适用证据且预算可用才查询一次 `/credits`。合格结果只发布 Credits 状态和来源。版本未登记的形状走 `parse_failed`，合成标本不登记成真机证据。保留准确的 `gate_reasons/alerts`、退出、普通失败和旧窗年龄语义。
- 提醒沿用已有阈值/重置语义，跳过未知/禁用/空重置窗口。`qa2` 带 Antigravity 代次，先校验全部 ID，再按端在守卫及同根事务复核；失效端过滤，其余幂等确认。各端 proof 从独立守卫取，响应追加 `data.state_root_ids`，旧单值仅绑定 Claude，缺 proof、不匹配或守卫忙时隔离该端。Swift 选择与发送由任务 7 消费。
- 验收 L3。argv/env/mock clock 覆盖只读存在性查找的成功、缺失及不可信路径和零子进程、CLI 参数冲突、Antigravity 所有本地入口零执行、手动每周期次数、两个调用共截止时间、条件 Credits、busy/单飞、取消回收、复位期间的旧结果、守卫各端独立、镜像崩溃校准、旧 ack 拒收。CLI/Desktop JSON 形状变化按共用验证命令更新并验证金标。运行 `scripts/run-go-test.sh ./internal/quota ./internal/desktop ./cmd/agentdeck -run 'Antigravity'`，并用 `scripts/run-go-test.sh -race ./internal/quota ./cmd/agentdeck -run 'Antigravity'` 定向查锁和投递竞争。G1、G4 分别核实真实响应及账号代次。[架构](architecture.md#44-唯一主动入口) · [CLI](ux/cli.md)

### 6. `agy-quota-measurement`

- 依赖 `agy-observation-views`、`agy-statusline` 与 `agy-manual-refresh`。负责架构 §5 全部、§6 的样本读写和中途重置保留。文件为 `internal/quota/{sample.go,sample_store.go,sample_read.go,valuation.go,valuation_amount.go}` 及等待槽实现，`internal/usage/{quota_sample.go,session_quota.go,session_usage.go}` 的只读结算接口与估值供给，`internal/desktop/quota_sample.go`，`cmd/agentdeck/{quota_sample.go,quota_valuation_text.go,session_show_text.go,session_viewer_data.go}`，以及在既有捕获/手动写入点接入绑定和落定。端点与普通窗口共用发布事务。等待槽提交即释 refresh 锁，绑定根/代次/采样 ID/随机端点 token。请求按 §5.1 的状态表精确重放、冲突、取消、未结算和旧记录失效。
- StatusLine 入场时间为精确点，同会话、在登记后、有同 boot 单调顺序或独立因果证据。手动在启动时绑定唯一等待端点并保存闭区间，发布检查原 token、代次和端点的当前状态。空 boot/无序、登记前缓存、别的会话、中段观测或取消重登记的旧响应均不得落定。合格端点存实际观测时间、安全窗口、来源与同代 HMAC/key ID。终点同一个写事务重读当前调用，同时证明 `QuotaSampleUsagePending == false` 与 `lastCallAt.Before(endpointStart)`。失败则保留 token 等下一个合格观测。中途重置在修剪或墓碑写入时把最早相关已证重置保留到同代起点，结束原子替换最近完成槽。
- 验收 L3。通过真实 CLI 与两种模拟生产入口覆盖所有登记/重放/取消/失效和文本/JSON/退出状态，特别是换号 `measurement_missing` 的专用文案。覆盖未结算信号在登记后增加、落在终点区间/边界的调用、严格截止、空 boot 与跨开机、旧 token 的回放、同端点绑一次、两槽竞争与时钟逆序。只读 Tokens 与完成结果共享 v1 估值，使用所选会话同一快照的全部调用，同步验证起点/终点等待、coverage、原标签大小写、点与区间排序（`ordersCall`）、同/异源及未知跨度/重置（`validSample`）、同 key 可比摘要（`digestsCompare`）、缺账号条件（`accountMissing` 硬拒绝仍限 Codex）、重置/他用/混合付费/未定价原因、未证池、精度缺口及可靠正变化的 API 等价公式。异源可配窗 `window_unverified`/空 assumptions，缺配窗 `window_missing`。全程无主动子进程，私有样本不进入备份或 App Group。运行 `scripts/run-go-test.sh ./internal/quota ./internal/usage ./internal/desktop ./cmd/agentdeck -run 'Antigravity'` 与 `scripts/run-go-test.sh -race ./internal/quota ./internal/usage ./cmd/agentdeck -run 'Antigravity'`。G4 单独提供真实账号失效证据。[架构](architecture.md#5-采样与估值) · [CLI](ux/cli.md)

### 7. `agy-desktop-app`

- 依赖 `agy-observation-views`、`agy-statusline`、`agy-manual-refresh`。负责架构 §7.1–7.2 的 Desktop wire、触发协调、菜单栏、Settings、Health/通知和 App Group 生产。Go `internal/desktop/subscription.go` 的 `SubscriptionWindow` 和 Swift `DesktopSubscriptionWindowV1` 同步增加 additive `shared` 布尔字段，单向投影到独立的 `AppGroupQuotaWindow`。Desktop JSON 的 `used_percent` 数值/`null` 和无单位 `remaining_amount` 各自独立，App Group 的属性和 `CodingKeys` 彻底排除 `remaining_amount`、原始 pool/precision、Credits 与其他 §7.1 私有字段。新旧百分比用 `Double?`，未知 source/reason 只局部降级，`DesktopQuotaReasonV1` 采用 `QuotaWireToken`。旧快照仅 Codex/Claude 可按既有键回退共享窗。
- 文件为 `apps/macos/AgentDeckShared/{DesktopWire.swift,AppGroupSnapshotBytes.swift,AppGroupSnapshotStore.swift,WidgetSnapshotPublisher.swift,WidgetSemanticProjection.swift,EmbeddedHelperRunner.swift,DesktopRefreshScheduler.swift}`、`apps/macos/AgentDeckApp/{AgentDeckApp.swift,MenuBarSurfaceView.swift,MenuBarViewModel.swift,MenuBarPanelViews.swift,DesktopPreferences.swift,SettingsWindowView.swift,QuotaSettingsController.swift,SessionOriginSettingsController.swift,SessionScopeController.swift,QuotaAlertNotifier.swift,DesktopCopy.swift,Localizable.xcstrings}`，`desktop/fixtures/v1/`、Swift 验证器、App/Shared 测试。Widget 的 `apps/macos/AgentDeckWidget/{WidgetSnapshot.swift,WidgetDomain.swift,WidgetViews.swift,WidgetIntents.swift}` 在此完成新窗口类型、可空数值和 Antigravity 客户端范围的兼容适配，任务 8 接手额度选窗、双槽配置和布局。
- `DesktopWire.swift` 解码任务 4 的可选 `selected_clients`。`AppGroupSnapshotBytes.swift` 声明独立的安全选端字段，`WidgetSnapshotPublisher.swift` 逐项白名单投影并保留 `nil` 与 `[]` 的区别。`WidgetSemanticProjection.swift` 在选端改变可见槽状态时触发语义 reload。验证读关闭时保留选集、旧字段缺席与显式空集合的往返，以及对原始余量和其他私有字段的过滤。Widget 槽态由任务 8 消费。
- `DesktopSessionScopeSelectionV1.clients` 接受 `all,codex,claude,antigravity`，`WidgetIntents.swift` 的 `WidgetClient` 同步 Antigravity 值。通过 `apps/macos/AgentDeckShared/WidgetSessionScopeBatch.swift` 的收集器消费任务 3 的 `desktop/fixtures/v1/session-scope-batch.json`，更新 `apps/macos/AgentDeckTests/{DesktopWireTests.swift,DesktopRefreshCoordinatorTests.swift,AppGroupSnapshotStoreTests.swift}` 与 `apps/macos/AgentDeckWidgetTests/WidgetPresentationTests.swift` 的批次及断言，从 9 到 12 项。断言四种客户端选择各有三个周期、同代且各自与单读 oracle 一致。在 `apps/macos/AgentDeckVerification/main.swift` 和 `desktop/fixtures/v1/verify.swift` 同步作用域与集合上限断言，验证旧 wire 缺端仍可独立解码。
- 实现与 Go 一致的三个原生根/侧车/日志和 CLI 静态路径 FSEvents 过滤，并以本地或周期请求刷新。四级仲裁保留独立指针和 VoiceOver 激活人手触发，移除 `StableRefreshNSButton` 的 `r` keyEquivalent，独立 `⌘R`、Provider 切换和代理旧手动请求走 legacy，验证队列归并不能升级或复用主动权限。菜单栏按 280/420 pt 四端全名、两行回退、固定头尾和独立缺口布局。额度按同代有效窗、空轨、读时、失败/失效、套餐与登录关联、重置和独立 Credits 行呈现。Settings 消费 Go 安全预览/恢复，三端选择和两路 consent，保留 5/15/30、75/90、通知设置、逐行忙/恢复/错误、开关读回。会话来源 460 pt 布局、换端清目标并保护在途 revision/request。`QuotaAlertNotifier.swift:180-186` 显式映射 `"antigravity" -> "Antigravity"`，按端核实 proof/代次和物理守卫，只有 Codex 可无守卫，旧标量仅用于 Claude。
- 同步更新 `apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift:241-242`，断言刷新按钮的 keyEquivalent 为空，移除原有 ⌘R 键位及修饰键断言。在 `apps/macos/AgentDeckTests/EmbeddedHelperRunnerTests.swift:289-327` 验证旧 `manual: true` 传 `--legacy-manual`，按 envelope 的 `data.state_root_ids` 逐端绑定，保留 Claude 的旧标量回退。新增 helper 用例以 `testQuotaAntigravity` 开头，与现有额度用例共用过滤器，避开需要 `AGENTDECK_NATIVE_FIXTURE_ROOT` 的所有权测试。
- Health 按任务 4 生产的 §3.1 原因组合 `antigravity`、`claude,antigravity`、`codex,antigravity`、`claude,codex,antigravity`，在本切片原子同步 `internal/doctor/vocabulary_test.go` 的 AST 词表、其生成的 `desktop/fixtures/v1/health-vocabulary.json`、`DesktopWire.swift` 的 `DesktopHealthCheckV1.validReasons` 和 `DesktopCopy.swift` 双语文案。保持既有 `Check.Name`、合法 action 和恢复命令优先级。先更新金标，再运行无更新变量的等值断言与 App Health 用例。
  - `AGENTDECK_UPDATE_FIXTURES=1 scripts/run-go-test.sh ./internal/doctor -run '^TestHealthVocabularyMatchesTheDesktopFixture$'`
  - `scripts/run-go-test.sh ./internal/doctor -run '^TestHealthVocabularyMatchesTheDesktopFixture$'`
- 验收 L3。保证同根单调 publication/section 可用性、发布前复核时效、门禁失效可先于其他 section 发布且旧登录与窗无回填，失败重试仅取最新。比较 Go/Swift 金标新旧、未知字段、App Group 哨兵与独立语义 reload。验证 280/420 pt 中英文全名/换行/读屏、额度卡所有状态及动作、设置 460 pt 的查找/覆盖/回执和按端失败、隔离 FSEvents、按钮合并及通知证据失效。复用任务 1 的生产者金标与 Swift verifier 命令验证本切片变更。CLI/Desktop JSON 形状变化按共用验证命令更新并验证金标。本切片完成定向编译及下列 XCTest，任务 9 运行完整原生套件。G1、G2、G4 另行记实测结果。[菜单栏](ux/menubar.md) · [Settings](ux/settings.md) · [架构](architecture.md#7-desktopapp-group-和-widgetkit)
  - `scripts/run-go-test.sh ./internal/desktop ./cmd/agentdeck -run 'Antigravity|^Test(CanonicalFixturesAreReproducibleProducerOutput|WidgetBatchFixtureIsReproducibleProducerOutput)$'` 与 `bash scripts/check-privacy.sh`。
  - `agentdeck_slice_swift test --filter 'DesktopWireTests|AppGroupSnapshotStoreTests|WidgetSessionScopeBatchTests|DesktopRefreshSchedulerTests|DesktopRefreshCoordinatorTests|EmbeddedHelperRunnerTests/testQuota'`
  - App XCTest 与 12 项 Widget 联合夹具

    ```bash
    agentdeck_slice_xctest \
      -only-testing:AgentDeckAppTests/MenuBarViewModelTests \
      -only-testing:AgentDeckAppTests/MenuBarChromeTests \
      -only-testing:AgentDeckAppTests/MenuBarPanelTests \
      -only-testing:AgentDeckAppTests/DesktopCopyTests \
      -only-testing:AgentDeckAppTests/QuotaSettingsControllerTests \
      -only-testing:AgentDeckAppTests/QuotaAlertNotifierTests \
      -only-testing:AgentDeckAppTests/SettingsWindowLayoutTests \
      -only-testing:AgentDeckAppTests/SessionOriginSettingsControllerTests \
      -only-testing:AgentDeckWidgetTests/WidgetPresentationTests/testJointFixtureCarriesGoFiguresToEveryActualClientAndPeriod
    ```

### 8. `agy-widgets`

- 依赖 `agy-desktop-app`。负责架构 §7.3 和 Widget UX 全状态。涉及 `apps/macos/AgentDeckWidget/{WidgetIntents.swift,WidgetTimeline.swift,WidgetSnapshot.swift,WidgetDomain.swift,WidgetViews.swift,WidgetCopy.swift,AgentDeckWidgets.swift,Localizable.xcstrings}`、`apps/macos/AgentDeckShared/{AppGroupSnapshotBytes.swift,WidgetSemanticProjection.swift,WidgetSnapshotPublisher.swift}` 的时效及家族刷新接口，以及 `apps/macos/AgentDeckWidgetTests`、App Group 发布和沙箱测试。
- 四个用量家族共用 `WidgetClient`，All 汇总、按端金额/Token/模型/覆盖/活动，保留 7/20/90 趋势、间隔头部文案、无价回退、零 cache write 和无 Antigravity Provider 行。额度 kind 和主槽存量配置兼容。Small/Medium 只看主槽，Large 第二槽缺省 Claude，None 与重复按顺序去掉，未知、未选、已关闭、无数据或失效各保留配置槽及安全状态。placeholder、snapshot、timeline 和 expiry entry 共用解析。Large 双块独立 `Selected clients` 标头，每块有端名，正文高度约 264 pt、间隔 8 pt、初始各 128 pt 后按需让渡，共同字号/条粗。首要窗、共享窗、已知占比降序及未知置后按 §7.3 稳定求解，未知 `QuotaTone` 为 neutral，三种尺寸显示空轨与 `—`。次窗裁减后 Large 给 `+N` 和完整读序，全量窗决定归属/紧张度，脚注取实际显示窗的最早观测。
- `apps/macos/AgentDeckWidget/WidgetDomain.swift` 的 `presentedQuotaClients` 消费任务 7 的 App Group `selected_clients`。显式选集（含 `[]`）用于判定未选，选中但缺数据按槽保留真实原因。旧快照缺字段时回退同端实际记录，缺记录为旧 wire 不可用。各槽独立处理读取关闭、数据失效和未知配置，保留配置与当前代状态。
- 验收 L3。核对三尺寸、双语/深浅/对比、全部双槽组合和放不下时让渡、不裁标题/状态/首窗/登录。覆盖显式选集/空集合/缺席回退、旧 Intent、缺/空 scope、全局不可用、未知配置、关闭/未选、不同代状态和重置时间。仅 Large 显示已准入当前遮罩登录，失效无窗只可显示新代当前登录并标未确认，entry 到时隐藏，保留原槽。发布和时间线仅读取白名单快照，验证 sandbox、写失败、旧代丢弃、语义 reload 和隐私哨兵。本切片运行下列隔离 Xcode 编译和 XCTest，再跑 `bash scripts/check-privacy.sh` 与 `bash scripts/check-widget-sandbox.sh`。任务 9 汇总完整原生套件。仅 G3 证明 WidgetKit 实机布局与无障碍，G4 核对真实新快照与新时间线账号隔离。[Widget](ux/widget.md) · [架构](architecture.md#73-widgetkit-配置与布局)

  ```bash
  agentdeck_slice_xctest \
    -only-testing:AgentDeckWidgetTests/WidgetTimelineTests \
    -only-testing:AgentDeckWidgetTests/WidgetPresentationTests \
    -only-testing:AgentDeckWidgetTests/WidgetCopyTests
  ```

### 9. `agy-integration`

- 依赖 `agy-quota-measurement`、`agy-widgets` 及其已通过评审的前置任务。覆盖架构 §8–§9 和四份 UX 的实际入口。文件范围为 `cmd/agentdeck/` 的隔离集成与已有 `*_pty_darwin_test.go`、`internal/desktop/fixtures_test.go` 与 `desktop/fixtures/v1/`、Swift App/Shared/Widget 测试和两份稳定规格。使用同一套三个来源、旧/新 schema、会话、额度和投递 fixture，串接扫描、CLI、菜单栏、Settings 与三尺寸 Widget。对照文案、窗顺序、原因/缺值、全量归属、实际观察年龄、客户端范围、测量、告警、刷新权限、迁移与可移植备份。种下原始身份、命令、路径、私有内容和余额哨兵，逐个检查其发布/便携边界。用产物生成器复现受影响金标。
- **官方 usage 修订增量。** 按架构 §4.4–4.6 和 §5.2，补齐 `internal/quota/` 的 Antigravity 执行器、刷新调度、版本与响应夹具，以及 `cmd/agentdeck/` 的入口集成保护。同步 `apps/macos/AgentDeckApp/DesktopCopy.swift`、`Localizable.xcstrings` 及对应 `DesktopCopyTests.swift` 的计划读取说明。菜单栏和 Settings 原型使用原有生成器，校对受影响文案、对应标本和 manifest。
- **增量验收。** 合成测试覆盖可信执行文件的版本能力复用和更换、版本或响应证据不足时的处置、旧版显式人工分支、计划读取到期及新鲜读数抑制、重复的 30 秒评估、单飞、退避、取消、发布前资格复验及认证快退。计划入口仅使用受支持的 `agy usage --json`，验证 Credits 与采样仍按各自的现有入口处理。分别用 Go 定向普通和 race 检查、受影响的 `DesktopCopyTests`、原型复现及 G1 签认结果覆盖增量。合并验证复用仍适用的前序证据。
- 用同一隔离夹具验证冷启动、版本退避和在途换号。只有已登记旧版形状且能力缓存为空时，显式人工入口可识别并使用已批准的旧版分支。同一可信二进制的临时 `unknown` 在版本退避后重新探测。已确认的 `unsupported` 保留至文件身份或形状登记集合变化。启动和完整刷新进入 `periodic` 时与 30 秒评估共享单一到期判断。`localOnly` 与 `legacyManual` 只读该端本地状态。计划读取在途时从账号 A 切到 B，迟到的 A 观测不能恢复窗口或确认归属。
- 验收 L3。CLI 依据 `ux/prototype/cli-transcripts.txt` 比对 UTF-8/换行、stdout/stderr 和退出码。48×10、80×24、120×40 与 resize 走真 PTY，核对非 TTY/禁色回退、CJK/组合字/emoji、选择与滚动、Esc/Ctrl-C/EOF/SIGWINCH 清理，覆盖新端与 Codex/Claude 旧语义。定向运行 `scripts/run-go-test.sh ./cmd/agentdeck ./internal/desktop -run 'Antigravity|PTY|TestCanonicalFixturesAreReproducibleProducerOutput'`。通过最后相关评审后按下列命令汇总并绑定确切候选，原生 XCTest 与真实操作者结果分别登记。
  - `scripts/run-go-test.sh ./...`
  - `scripts/run-go-test.sh -race -p 1 -timeout=30m ./internal/platform ./internal/store ./internal/ingest ./internal/scanruntime ./internal/watch ./internal/activity ./internal/usage ./internal/session ./internal/sessionorigin ./internal/extension ./internal/doctor ./internal/usagehook ./internal/quota ./internal/desktop ./internal/backup ./cmd/agentdeck`
  - `bash scripts/test-macos-app.sh` 和 `bash scripts/check-privacy.sh`，按架构 §9 补 `bash scripts/test-check-privacy.sh` 及 Widget sandbox 检查。
  - `make vet` 与 `make build-all check-arm64-size`，覆盖 Darwin arm64/amd64 生产构建及发布口径的 arm64 大小。
- 收口前核对 `docs/specs/cli-design.md`、`docs/specs/cli-manual.md` 的客户端域、扫描/Watch、用量/计价、会话/来源、扩展/诊断、Schema/备份、Option B/触发和额度/采样、Desktop/Widget 兼容条目。最后一个实现评审 PASS 且适用证据门禁解决后，将本切片的对账落到两份稳定规格，用 `make check-whitespace`、`git diff --check`、`bash scripts/check-topic-docs.sh antigravity-support`、`python3 scripts/check-docs.py` 验证文档。集成状态由版本装配登记，专题收口不编辑 `docs/status.md`。[文档工作流](../../../documentation-workflow.md#status)

## 操作者门禁

G1–G4 在发布候选（RC）阶段统一验收。专题按本任务的自动化证据完成本地签名交付，版本主控接手 PR 并在 RC 阶段逐项登记操作者结果。

| 门禁 | 关联切片 | 独立证据与阻断 |
| --- | --- | --- |
| G1 官方额度查询 | `agy-manual-refresh`、`agy-desktop-app`、`agy-integration` | 操作者登记官方 CLI 版本和脱敏 usage JSON，核对无提示、无新会话、手动查询次数、条件 Credits、卡片及认证快退。观察至少两个配置间隔，确认每个到期周期最多启动一次 usage，关闭读取或取消选择后停止。用已验证的旧版核对手动兼容与周期降级。未通过阻塞对应的主动额度路径。 |
| G2 原生 StatusLine | `agy-statusline`、`agy-desktop-app`、`agy-integration` | 真实自定义栏验证独立授权、默认栏和原 stdout、故障透传、脱敏版本字段与停用恢复。未通过阻塞被动集成。 |
| G3 WidgetKit | `agy-widgets`、`agy-integration` | 添加/编辑三尺寸，覆盖默认、交叉组合、None、重复、未选/关闭、缺值、裁减、双语、字号及读序。未通过阻塞原生 Widget 界面验收。 |
| G4 登录隔离 | `agy-statusline`、`agy-manual-refresh`、`agy-quota-measurement`、`agy-desktop-app`、`agy-widgets`、`agy-integration` | 真实换号、退出及 API key 路由验证旧窗口/通知/测量与迟到观测失效，最新已提交 App Group 和新时间线无回填。未通过阻塞账号隔离与估值验收。 |

各门禁只记录版本、脱敏结构、状态和可复查条件。尚未执行或未通过时如实保留该结果，真实响应形状与原生字段证据不足继续按架构 §4.5 安全降级。[需求](requirements.md#操作者门禁) · [验证](architecture.md#9-验证与操作者门禁)
