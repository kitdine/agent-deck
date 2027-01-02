---
status: active
created: 2026-12-19
updated: 2026-12-26
---

# T7 额度稳定性与账号关联任务

本页按已批准的 D1–D3 与两张原单的 Lane B 路线分解任务。三端桌面规则按制品依赖复评，本次修订及渲染标本须经独立复评后用于实施。 [需求](requirements.md) · [架构与诊断](architecture.md) · [菜单栏](ux/menubar.md) · [Widget](ux/widget.md)

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| ux/menubar.md | [x] | [x] |
| ux/widget.md | [x] | [x] |
| architecture.md | [x] | [x] |
| tasks.md | [x] | [x] |

CLI 和设置没有新增交互，无对应 UX 文档。文档修订阶段由 UX 修订者在复评前完成[菜单栏](ux/menubar.md)与 [Widget](ux/widget.md) 的 29 张[标本登记](ux/prototype/manifest.json)。共享原型使用 `cd prototype && npm run --offline build:single`，以 `T7_OUTPUT="$staging" node tools/quota-stability-specimens.mjs --generate` 输出至独立暂存目录，核对后只替换所选标本并登记指纹。用 `node tools/quota-stability-specimens.mjs --check` 校验选窗、准确文案、读时、轨道颜色、停运署名、控件、几何、文件哈希和复渲。7、8 使用已复评的标本。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `quota-retention-projection` | [x] | [x] |
| 2. `claude-quota-replay` | [x] | [x] |
| 3. `antigravity-quota-replay` | [x] | [x] |
| 4. `quota-wire-compatibility` | [x] | [x] |
| 5. `quota-publication-order` | [x] | [x] |
| 6. `quota-widget-storage` | [x] | [x] |
| 7. `quota-menubar-presentation` | [x] | [x] |
| 8. `quota-widget-presentation` | [x] | [x] |
| 9. `quota-trigger-acceptance` | [x] | [x] |
| 10. `quota-dual-surface-acceptance` | [ ] | [ ] |
| 11. `quota-key-reset-withdrawal` | [x] | [x] |
| 12. `quota-desktop-transport` | [x] | [x] |
| 13. `quota-native-fixture` | [x] | [x] |

## 范围与验收

4 与 12 合并执行，9 与 10 共用验收运行，各保留原锚点、独立断言和结果。下列新增选择器为计划交付的测试，须核对实际命中。边界问题先给出现实操作、必要条件、持续与恢复、用户影响；账号隔离问题必须验证。仅执行命中的定向用例。Go 从仓库根使用测试脚本，测试环境用临时 HOME、独立状态库、无真实客户端 PATH 和伪造调用替身。App/Widget 使用隔离目录初始化 App Group 快照存储和注入时钟，宿主不得触达真实 App Group 或注册的产品 Helper。L2/L3 的验证范围按 [项目矩阵](../../../.agent-instructions/project-rules.md#testing-and-verification--测试与验证) 及受影响子系统确定。独立评审通过后，最终候选的对应完整检查只运行一次。

### 共享文件顺序

| 文件或接口 | 唯一写入者的交接顺序 |
| --- | --- |
| `internal/desktop/subscription.go` | 任务 1（三端共用与 Codex）→ 2 → 12。2 完成 Claude 接点后交给 12 统一接入只读传输。 |
| `internal/desktop/subscription_antigravity.go` | 任务 3 → 11。 |
| `internal/store/{migrations,store}.go`、`internal/quota/{store,settings,claude_schedule,antigravity_schedule}.go` | 1 与迁移所有者串行登记逐窗计划与拒绝字段，交付同事务写接口和设置更新。2、3 各接入本端写者，12 验生产调度接线。本分支的 `QuotaRetentionSchemaVersion` 暂用 43，与 T2 基础步撞号。现行排号中 T7 最后装配，I3 有 DDL 时取 47，否则取 46；装配时以主控核定为准，统一改号。 |
| `cmd/agentdeck/quota.go` 和 `internal/quota/refresh_schedule.go` | 1 保留已有失败观测接点。12 先在现有权限和共享锁上交付三端传输、计划变更和受保护的明确异号处理，再由 T4 任务 6 调整权限与锁粒度。 |
| `internal/quota/sample.go` | 12 先核验采样普通回写无法绕过账号及旧观察边界，再交 T4 任务 6。 |
| `WidgetSnapshotPublisher.swift`、`EmbeddedHelperRunner.swift` 和 `DesktopRefreshCoordinatorTests.swift` | 任务 4 → 6 → 8 → 5 → 11 → 9。6 交付故障槽与撤回接口后，8 独占发布器、共享快照读写及其存储测试，完成升级沿用后交还。8 不改运行器或协调器测试。T4 稳定动作 ID、按端标记和准入后，5 独占协调器接线，11 才接密钥更换，9 只续写测试和计数。 |
| `MenuBarPanelViews.swift` 及 App 本地化 | T5 先交已通过的 420 pt 和按钮动作接口，由任务 7 独占整合。任务 8 写 Widget 目标、资源及上一行列明的共享路径，与 7 的写入范围分离，可并行。 |

共享文件交接后，定向重核受影响的上游用例和早期证据。T4 拥有探测标记，T7 拥有 Widget 授权锁。

### 1. `quota-retention-projection`

- 依赖获批修订和 SQLite 迁移所有者接口。范围 `internal/desktop/{subscription,subscription_identity,desktop,serving_cache,serving_schema}.go`、`internal/quota/{retention,model,store,identity_contract,identity_write,identity_transition,identity_reconfirmation,codex_identity,refresh_schedule,scheduler,claude_schedule,antigravity_schedule}.go`、`internal/store/{migrations,store}.go` 及对应投影、迁移、备份与兼容夹具。只调整私有证据与桌面判断。迁移串行登记 `quota_windows_v2` 的 `presentation_evidence` 和按窗可空的 `expected_update_at`、`effective_interval_seconds`，Codex `quota_envelopes_v2.rejected_through_seq` 与路线暂停用的私有 `quota_display_state`（含实际否决的缓存版本、暂停前的私有账号比较引用和适用的密钥标识）；移除候选 `claude_cache_baseline` 列；既有 schema 读者和公开 CLI 输出保持兼容。
- **保留** 每窗来源与真实观察、同代获胜窗事务、私有绑定、失败双时钟及「判据一」的严格后续顺序、跨重启与迟到拒绝。旧版本不得取代较新观察；未证实恢复只保留失败提示。向 2、3、12 交付证据、三态密钥、失效和调度结果接口。
- **删除** `retention.go` 按 `Soft`、`RetainUntil`、`AccountUntil` 限制数字的路径、`failureLimit`、`renewRetentionAccount` 和「判据二」。移除周期冻结的 `priorClaude`、只服务旧期限的最短间隔传递和 256 槽缓存；本任务用库内代次、提交序号和被否决缓存标识阻断旧观察；5、11 接手菜单栏否决，6 接手 Widget 撤回，不删除生产调度、身份当前判断或原 CLI 读龄。
- **重写** 逐窗投影、整卡聚合与兼容输出。普通失败与身份失效不清数，绕开桌面解析失败直接返回空卡的路径。先做 QS-T1-R4-F1 换钥全端撤回，再逐窗判断；QS-T1-R4-F2 用 15 改 5 分钟、过期后同号复核验证数字未消失、读时未变。按实际计划提供 E 和 D，验证原计划在重试、跨 helper 和重启后不顺延，覆盖等于 D、到 D + E 前后、休眠、时钟调整、重置和部分恢复。
- **Codex 与升级。** 区分匹配、不可比及明确矛盾；只成功一侧或复核中断不因缺证据清数。同轮矛盾否决旧序号，但本轮成功数字无署名显示，后续同轮匹配才署名。按[升级绑定](architecture.md#升级与旧版本拒绝)覆盖同根同代、错根、已否决、暂缺及更换密钥、Codex 账号摘要、空摘要和失败后原序号；旧写者迟到不得覆盖新值。
- **计划与路线。** `internal/quota/settings.go` 与受保护的额度写者同事务写入 D、E。回放 10:00 读取、10:40 重置后 60 改 5 分钟、周窗最早 10:45 过期，另验设置主动调短、重试不延期。Claude 和 Codex 分别覆盖 Provider 读不出、暂停主动读取、切第三方、切回原读时、切回前已证异号。Codex 验原账号摘要和成功序号仍可比较，Claude 非订阅清理由 2 衔接。
- L2。重写 `retention_rules_test.go`、`retention_test.go`、`subscription_retention_test.go` 的期限用例，保留原顺序反例。执行 `bash scripts/run-go-test.sh ./internal/desktop ./internal/quota -run '^(TestQuotaRetentionProjection|TestQuotaObservationDeadlines|TestQuotaSectionUnavailable|TestCodexQuotaStabilityReplay|TestQuotaDisplaySchedule|TestQuotaLegacyBinding|TestQuotaRouteResume|TestQuotaRejectedVersion|TestAntigravityProofServingReprojectsSubscription|TestCanonicalFixturesAreReproducibleProducerOutput)$'`，迁移与兼容执行 `bash scripts/run-go-test.sh ./internal/store ./internal/backup ./cmd/agentdeck -run 'QuotaRetention|ServingSchema|ServingGeneration|SourceRowIdentity|AntigravityProofSchema|PortableQuotaIdentityScrubsCoreBytes|BackupRestoreUpgradesSchema41SourceIdentity|NativeServingReaderSupportsCurrentCoreSchema|StateMigrateTextAndJSONUpgradeSchema12'`。

### 2. `claude-quota-replay`

- 依赖 1。文件为 `internal/desktop/subscription.go` 的 Claude 连接点、`subscription_claude_local_test.go`、`internal/quota/{claude_local_commit,identity_transition,identity_reconfirmation}.go` 与回放测试。分别验证失败后五小时窗恢复、周窗标上次；另一组无失败的周窗错过整轮标过期仍有数、重置后只列上期、仍列出/被明确裁掉的模型窗、共享窗补齐后整卡恢复；断言严格晚于失败的新读才能推进状态。加入本轮身份写成功而额度失败、同代和别代迟到对照。回放空闲 40／60 分钟、无本地账号文件时断网、身份复核失败、缺钥与已证换钥的混合窗，记录 I1 独立结果。
- L2，`bash scripts/run-go-test.sh ./internal/quota ./internal/desktop -run '^(TestClaudeQuotaStabilityReplay|TestClaudeLocalWindowSupersedesFailureInProjectionAndAlerts|TestSubscriptionProjectionExpiryAndFailure|TestCommitClaudeLocalModesAndCycleOrdering)$'`。
- 测试以同一 current 身份对照可比与不可比的 StatusLine、本地缓存、`/usage` 文本。无比较值的 StatusLine 和文本始终不确认窗口、不借套餐、仍保留合格读数。2 完成后移交共用投影给 12。
- 同一选择器回放同号、比较中断／超时、崩溃残留和比较记录损坏。断言原代、原读时及状态行门禁不变，去名标未确认，同号复核可恢复。仅已受理的明确异号比较结果触发账号隔离。否决已落盘或失效已提交后，重启不能恢复 A；首个匹配 B 的有效缓存直接供数。保留原有捕获同意、同 boot 开门顺序和异号迟到反例。删除未完成请求触发升代、补戳与首次样本只登记的断言。
- 在 `identity_transition.go` 非订阅身份改写前按 1 的私有表保存原账号与密钥比较引用、原窗和绑定，验证回到原订阅、切号、换钥及暂时不可比后首个异号。单纯 Provider 切换保留普通绑定。在 `CommitClaudeLocal` 的被动与用量后重读、文本、StatusLine 接入任务 1 的逐窗计划写者和账号保护。对照健康局部更新不标上次、全端失败只报一次、同端部分恢复才标余窗上次，晚到旧失败不回退。任务 12 另验采样普通回写。

### 3. `antigravity-quota-replay`

- 依赖 1，与 2 分开文件。范围 `internal/desktop/subscription_antigravity.go` 的新增显示字段、`internal/quota/{antigravity_refresh,antigravity_capture}.go` 的新证据写入和定向测试。按窗回放 direct/inherited/anonymous，身份到期后只收到部分无邮箱新窗，随后解析失败并真正换号，分别断言无证据 usage 不署旧名、四窗局部保留、原时间不变、真实零与缺比例可辨、明确异号撤回前代。接入按窗计划与路线暂停事务，在身份清理前保存原账号和密钥比较引用。先比暂存再处理恢复首帧，明确异号或换钥先销毁旧暂存，暂不可比只无署名显示且保留引用。验证逐窗 `disabled` 立即移除、较旧帧不复活、较晚可用观察恢复，覆盖 `route_unknown` 保数去名且零主动读取、切至非个人路线再切回、期间换号、连续局部帧及中断不升代。记录 I2 独立结果，现行密钥更换暖态回归由 11 验。
- L2，`bash scripts/run-go-test.sh ./internal/quota ./internal/desktop -run '^(TestAntigravityQuotaStabilityReplay|TestAntigravityRouteResume|TestAntigravitySuspendedBaseline|TestAntigravityDisabledWindowRecovery|TestAntigravityRefreshSharedDeadlineCreditsEvidenceAndWindowAge|TestAntigravityRefreshRejectsLateSettingsAndRouteChanges|TestAntigravityRefreshSignedOutAndNewAccountDoNotCarryOldWindows|TestAntigravityScheduledUsageHonorsStatusLineFreshnessAndDropsLateAccount)$'`。

### 4. `quota-wire-compatibility`

- 与 12 同批执行，先冻结其只读 helper 和三端可选展示载荷，再对接 `apps/macos/AgentDeckShared/DesktopWire.swift`、`AgentDeckTests/DesktopWireTests.swift` 与 Desktop 契约夹具。分别解码 `snapshot`、`withdrawal`、`transportFailure`；核对原读时、可空计划、重置、失败、归属、零与未报值。缺计划不报过期，缺归属不署名，混装时新版生产者不向旧格式槽写入新协议数字，各端升级前已存数字按任务 8 的规则沿用，其余域保持原规则。独立与完整路径对照。
- L2，`t7_swift 'DesktopWireTests'`。与 12 共用同一套生产者输出，用旧 reader 解码新稿，验证三端新协议的受保护数字均不写入旧格式槽，区分升级前已存数字，其他域仍可读。分别记录 Go 与 Swift 的结论。

### 5. `quota-publication-order`

- 依赖 4、6、12 和 T4 操作 ID。独占 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift` 和 `AgentDeckTests/DesktopRefreshCoordinatorTests.swift`。完整与独立刷新均使用[不显示清单](requirements.md#不显示清单)。持久化每根 `quota-withdrawals-v1.json`；启动时与库内否决合并，拒绝旧操作。按端处理可逆暂停及永久失效，不以未完成请求替代否决。
- L2，`t7_swift 'DesktopRefreshCoordinatorTests'`。接真实隔离发布器与时钟，核对同根会话库／设置读取失败保数去名、冷启无来源及暖态根不可验证时显示原因，原根重新核实后恢复。中断、未派发、超时、损坏记录、重启及同号恢复均不发升代请求；独立写者先提交 G+1、且本端观察到 G+1 之后，拒绝迟到 G。明确 B 且否决落盘后文件不可读、重启和旧回复不能恢复 A。覆盖 Codex 矛盾轮新数、Antigravity 路线未知与 Provider 切回。
- App 退出、睡眠、挂起不产生故障。恢复先核对，确认异号优先撤回。区分正常同值核验零重取、恢复首发同值也重取一次、失败待重试与并发去重。接入 6 的失败标记、运行时累计与恢复确认。同进程内重试不重新计时，进程重启从零计，已送达的拒绝或到限不被重启解除。普通同号更新中断仍使用上一组完整发布。

### 6. `quota-widget-storage`

- 依赖 4 与 12，先于 5。范围 `apps/macos/AgentDeckShared/{AppGroupSnapshotBytes,AppGroupSnapshotStore,WidgetSnapshotPublisher,WidgetSemanticProjection}.swift` 与 `AgentDeckTests/AppGroupSnapshotStoreTests.swift`。持久化三端 `quota-visibility-v1.json` 和独立 `quota-delivery-fault-v1`，实现[授权规则](architecture.md#合并与独立撤回收据f1f5)。按发布号与撤回序号拒绝旧版本，原授权无心跳超时。旧格式槽不写新协议数字，升级前记录逐端保留到首次决定，其他域不变。App 冷读与 Widget 遇待写拒绝或损坏收据时用同一判据过滤。普通同号更新分开写候选快照和原子切换的允许记录，切换前保留原组合；暂停或撤回先拒旧稿。仅内存累计本进程故障时长。
- L2，`t7_swift 'AppGroupSnapshotStoreTests'`。验证旧扩展读不到新协议的受保护数字，尚未决定的端仍能读到升级前原槽中的数字。另验证同描述符读、同号换稿两写间中断保留 A、提交后只读 B、暂停及撤回不回用 A、拒绝优先、旧发布重放、另端不受影响。区分停运无故障与运行中明确撤回写入或回读失败。核对失败累计十分钟前、到点、之后，暂停时不计入；独立槽可写、三路全断、设备恢复、回读确认及进程重启清零计时。

### 7. `quota-menubar-presentation`

- 依赖 5、最终标本及 T5 的 420 pt 集成基线。文件为 `apps/macos/AgentDeckApp/{MenuBarPanelViews,MenuBarViewModel,DesktopCopy}.swift`、`Localizable.xcstrings` 与 `AgentDeckAppTests/MenuBarPanelTests.swift`。断言健康局部更新无上次、失败后部分恢复才标上次、库失读冷暖对照、路线切回、三端短读时、上期数字与待更新分行的准确中英文、全区挂载、部分恢复、超期保数、上期历史、真实零、未确认去名、Codex 同轮与单侧更新、失效撤回及合成按钮事件。系统辅助功能和 Tab 导航按项目规则不执行。
- L2 定向，`t7_xctest -only-testing:AgentDeckAppTests/MenuBarPanelTests`。用固定时钟对照 [菜单栏](ux/menubar.md)，A9 实际呈现并入 10。

### 8. `quota-widget-presentation`

- 升级沿用同时涉及 `AgentDeckShared/{AppGroupSnapshotBytes,AppGroupSnapshotStore,WidgetSnapshotPublisher}.swift`、`AgentDeckTests/AppGroupSnapshotStoreTests.swift` 和 Widget 测试夹具。每端沿用旧数字，直至自身首次发布带可读窗口的真实读数或被明确拒绝。停读结束旧卡。四尺寸双语核对更新失败提示与首发后一致，可与账号未确认并存，成功后按端清除。真实核验失败保留数字和原读时，去掉账号与套餐并标未确认；随后仅同号重验、无新窗时不恢复署名。旧额度套餐优先，历史身份套餐不构成当前变化。核对逐端首发、拒绝错序和争用后重试。争用或写入失败时只在进程内暂存，修订须匹配旧窗与账号，不影响后继授权。九张批准标本不变。时间回拨可能重开已过期窗口或恢复旧署名，按用户决定保留这两项限制。
- 依赖 6 和已批准的 Widget 最终标本，可与 7 并行。文件为 `apps/macos/AgentDeckWidget/{WidgetTimeline,WidgetViews,WidgetDomain,WidgetSnapshot,WidgetCopy}.swift`、`Localizable.xcstrings` 与 `AgentDeckWidgetTests` 的 presentation、timeline、copy 用例。三端按原读时显示，预制超过十分钟的过期与上期条目；不得按身份截止自行去名。运行中收到实际未确认发布才去名。核对四尺寸逐窗混合周期、Small 仅剩上期保留脱敏登录与套餐、Medium 最早读时、Large 与 XL 逐窗读时、跨度不截断、过期轨道弱化、历史行无轨道和倒计时。用注入存储和时钟测试 App Group 文件失效、短文案、授权时钟及休眠唤醒。
- L2 定向，`t7_xctest -only-testing:AgentDeckWidgetTests/WidgetTimelineTests -only-testing:AgentDeckWidgetTests/WidgetPresentationTests -only-testing:AgentDeckWidgetTests/WidgetCopyTests`。同时以 SwiftPM 定向运行 `t7_swift 'AppGroupSnapshotStoreTests'`，核对待写拒绝、发表位置、争用后的补写和后继授权隔离。系统实际时间线交付并入 10。
- `snapshot`、`timeline` 均验证退出与合盖超过十分钟仍有原账号、套餐、数字和标注；预制条目仅按原计划改变时间事实。末读后、最终锁前撤回必须零旧窗，预制稿同样失效；解锁后已封装结果迟返与系统重绘分别记录。普通同号换稿中断仍取旧组合，暂停或拒绝后禁止回退；测试明确故障到限拒绝、唤醒先后两种顺序与恢复首发重取。

### 9. `quota-trigger-acceptance`

- 与 10 合并执行，计数夹具依赖 1、2、3、5、11、13 和 T4/T5 权限接口。文件限 `apps/macos/AgentDeckTests/{DesktopRefreshSchedulerTests,DesktopRefreshCoordinatorTests}.swift`、`cmd/agentdeck` 的隔离命令计数夹具与专题验收记录。验证路线暂停比较、根暂不可验与仅 Widget 改择窗均不额外探测，按三端入口表逐项验证后，再按正反顺序重叠周期、⌘R、Provider 切换、合成按钮和本地重验。三端分别检查 T4 同端在途的跳过／忙碌与单纯根锁等待。记录 Codex 身份及额度同轮和分轮次数、Claude 初始本地读、额度调用后本地回读、`auth status --json`、`/usage` 次数及 AGY 版本、usage、旧版 /quota、Credits 次数。
- L3，`t7_swift 'DesktopRefreshSchedulerTests|DesktopRefreshCoordinatorTests'` 核对入口与动作归属。复用 T4 在同候选下采集的 helper 下游计数，缺项则运行隔离替身用例 `bash scripts/run-go-test.sh ./cmd/agentdeck -run '^TestDesktopQuotaActualCallCounts$'`。覆盖 Codex 单侧到期、仅时钟变化零调用，Claude 可比新鲜／到期、不可比时 auth 与额度独立到期、仅本地及只读端点零主动命令。用动作 ID 关联实际调用和双端发布编号。仅 Swift 模式替身不算客户端调用验收。 [Claude 计数表](architecture.md#claude-调用计数r2-f5)
- 已完成。范围有四处调整：计数夹具也写在 `internal/quota` 的测试文件里，生产代码加一个未导出的观测点，Widget 择窗用例加在 `AgentDeckWidgetTests/WidgetPresentationTests.swift`，动作 ID 与实际调用的端到端贯通移到任务 10。期望与实测次数表、任务 10 交接见 [评审记录](reviews/quota-trigger-acceptance.md)。

### 10. `quota-dual-surface-acceptance`

- 依赖 1–8、11–13 与 T4/T5 对齐候选，同次运行采集 9 的调用和 10 的双端结果，分别判定。范围为本专题原生验收和发布说明交接。覆盖 I1/I2、Codex 三端一致性、现行合同恢复、整区故障、升级混装、同号换稿中断、停运混合周期与撤回故障矩阵，签署应用侧判据。系统交付尾段、重绘及撤回送达故障保护期内的残余风险交版本收口写入发布说明。
- L3，`t7_xctest -only-testing:AgentDeckAppTests/MenuBarPanelTests -only-testing:AgentDeckWidgetTests/WidgetTimelineTests` 提供进程内前置验证；A8/A9 以同周期隔离原生图面和实际调用记录为准。
- **专题收口时同步。** 任务 10 承接稳定规格核对和收口交接，最后任务通过独立评审及证据门禁后同步 [cli-design](../../specs/cli-design.md) 桌面订阅字段（3152–3169）、额度呈现和菜单栏页面（3325–3331、3378 起）、Widget 选窗、登录、套餐及发布与刷新（3514–3545、3586–3612）、三端调度、身份归属、套餐、命令兼容（3631–3698）、Antigravity 路线、窗口归属与读取（3766–3786、3837–3859、3908–3935、3950–3965）。对照 [cli-manual](../../specs/cli-manual.md) 的 quota 与 Antigravity（1260–1282、1309–1375）、桌面与菜单栏（1497–1500、1550、1601–1618）、Widget（1646–1660）。明确反转桌面 `route_unknown` 隐藏数字及无账号 usage 继承上次登录的条文：路线暂时不可读不证明退出，无证据新数署旧名可能串号。保留公开命令与采集权限。

### 11. `quota-key-reset-withdrawal`

- **恢复现行合同**，留在两个 Lane B 原单共用的 T7 专题。依赖 3、4、5、6。沿用 1 的三态密钥，单独处理 `internal/desktop/subscription_antigravity.go` 在路线早退前对照当前或暂停时的密钥引用，识别已证密钥更换、`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift` 的受信无键撤回安装及对应 producer、coordinator 测试。对照 Claude 匿名与直接混合窗换钥、暂缺密钥及 Codex 未受影响，保持其他客户端，拒收失序与不受信无键候选，由 5 的持久否决记录接收换钥并回读，覆盖换钥后写者尚未升代即重启、密钥随后缺失、旧匿名帧不能回流。另验非个人路线暂停后原身份已清、切回首帧明确异号或换钥时旧暂存先销毁；暂不可比只留未署名数字。完成后把协调器测试交给 9。
- L2，`bash scripts/run-go-test.sh ./internal/desktop -run '^TestAntigravityProvenKeyResetWithdrawal$'` 与 `t7_swift 'DesktopRefreshCoordinatorTests/testQuotaKeyResetWithdrawsWarmState'`。有键 A 启动并发布三端，在 `route_unknown` 及恢复首帧分别明确换密钥，coordinator 接收零窗撤回，保持 Claude/Codex 数据，晚到 A 无法回流。实际图面看 10。此回归独立于普通读数显示规则，历史 I2 根因仍未定位。

### 12. `quota-desktop-transport`

- 与 4 同批，依赖 1、2、3。先完成三个共享文件的传输与采样接线及回归验证，再交 T4 任务 6 调整权限与锁粒度。范围 `cmd/agentdeck/{desktop,quota}.go`、`internal/desktop/{desktop,subscription,serving_cache}.go`、`internal/quota/{refresh_schedule,sample}.go` 及对应命令和采样测试。只读入口返回真实事务根、epoch、代次、请求、比较终态和三端逐窗计划，命令不探测、不写库。生产刷新接任务 1 的计划更新及任务 2 的已证换号处理，删除未完成比较的恢复绑定、待登记基线、额外补戳和采样登记支路。
- L2，`bash scripts/run-go-test.sh ./cmd/agentdeck ./internal/desktop -run '^(TestDesktopQuotaSnapshotTransport|TestDesktopQuotaProjectionParity|TestQuotaCommandOutputCompatibility|TestDesktopQuotaRefreshClaudeIsolationBinding)$'`。经真实 helper、调度、守卫和隔离库验证同号、超时、残留、比较损坏、独立写者推进、异号及迟到请求。中断保留原代与原时刻，明确异号才撤回旧代；对照原根不可确认与原根已核实但设置不可读，核对被动与文本后重读可接受新号首窗、计划跨进程保留、公开输出不变。
- `bash scripts/run-go-test.sh ./internal/quota -run '^(TestSampleClaudeFileEndpoints|TestSampleClaudeAccountEvidenceRequiresBaseline|TestSampleClaudeRejectedObservation)$'`。在显式采样的 `recordSampleEndpoint` 验证普通回写拒绝已否决的旧账号与旧版本，可信新号首次回写不被吞掉。私有测量和估值不借普通展示证据。

### 13. `quota-native-fixture`

- 依赖 5、6 的发布编号与故障注入接口，向 9、10 提供三端原读时、有效间隔、重置、身份、密钥、停运混合周期、普通同号换稿两写间中断与独立故障槽分别推进的合成场景。独立 Worker 提供下节约定的 `scripts/run-quota-stability-acceptance.sh`、纯合成 timeline fixture、`cmd/agentdeck` Debug-only seed、专用 Debug 宿主及 Widget 的隔离桥和采样。复用当前签名检查、独占检查及隔离工作区帮助函数，测试注册时使用非生产的 App、extension、App Group ID 和 Widget kind。禁止直接复用计价入口的 `seed-pricing` 夹具。
- L2 定向，计划提供 `bash scripts/run-quota-stability-acceptance.sh self-test`。先核对 Codex 分轮、Claude 空闲及 Antigravity 局部更新的固定时序。注入错误 ID、非本轮根或存在真实容器时应在注册/发布前拒绝；快照、撤回收据和故障标记独立转送，不在桥接层拼接或刷新过期字段。没有独立签名/组、启动时用了生产身份或 Widget editor 无法人工操作时，原生检查记未验。

## A8 隔离实测步骤

以下入口由任务 13 提供，供版本装配候选验收。原型只证明合成数据的布局与文案。实测在授权的原生时段进行。

A8 分别记录应用授权、系统交付和实际重绘。确认失效立即撤回，目的组拒绝回读成功或收到明确到限标记后，两个 provider 均不得再封装旧版或复用预制稿。只在同一进程内撤回写入或回读失败时累计十分钟，重启后从零计。停运不导致任何授权、账号或套餐变化。

升级后、各端首发前分别核对旧数字、原读时和署名。持有写租约时送入真实核验失败，释放后由同一发布器重试，确认仅匹配旧记录去名，正常同号无窗不误撤，后继授权稿不受影响。成功无窗对照按用户裁定只验 Codex：旧隔离稿经核对归档后执行 `codex-failed → no-windows`，确认同号提示消失、旧数字与读时不改，并恰好触发一次生产重取；Claude 与 Antigravity 当前的成功路径不可达该状态，不适用。对照旧身份套餐与当前有效变更，核对换号先拒绝、待写拒绝在 App 冷读和 Widget 同样生效、更新失败提示按端清除。任务 8 的进程内夹具不能代替此处系统交付观察。

1. 从精确候选调用下列 `start` 命令。执行者先核签名、HEAD、App/extension/Widget kind、进程路径和测试 App Group ID，在系统临时目录创建权限为 0700 的 `agentdeck-menubar-acceptance.<run>`，检查 `realpath` 与预期物理路径一致，传给 GUI 启动器时保留原临时目录拼写。Helper 使用确认后的物理 HOME、独立 SQLite、合成回复及 restricted PATH。检测到生产身份或不能证明当前系统 Widget 属于该唯一测试 identity 时立即停止。
2. `start` 在隔离 HOME 启动并播种。App 只写隔离 `home/app-group`，桥将字节、收据和独立故障槽原样顺序同步到**专用签名测试 App Group**。桥在授权变化时与 extension 使用目的组的同一个授权锁，故障槽按真实运行状态推进。记录目的组撤回回读，区分 App 读到失效与桥实际送达。可独立阻断快照、拒绝收据、恢复允许收据或故障标记，记录源与目的指纹和错误。不能确认独立组时停止，不操作已安装 Widget；隔离 SwiftUI 预览只计进程内呈现。
3. 人员在真实 Widget 编辑器选唯一测试 kind，按四个尺寸放置。编辑器人工操作。菜单栏打开合成 App 的额度页。每次用 `step --name` 推进，记触发、desktop revision、桥后的 `publication_id` 和撤回序号。截图分别标最近已交付画面和新 entry 请求结果。WidgetKit 未给出确定交付时刻时保留观测区间或未验原因。
4. I1 执行 `cold → warm → fail → partial → same-generation-recovered → identity-expiry → switch → late → signout`，另验 40／60 分钟空闲、错过整轮、断网与重置。I2 执行 `cold → warm → expiry → partial → fail → same-generation-recovered → switch → late → signout`，对照无邮箱与有邮箱四窗。Codex 执行 `matched → identity-only → usage-only → failed → matched → conflict → switch → late → signout`。四尺寸核对原读时、未确认去名、上期单列、真实零与缺值。另验暖态 `key-reset` 及 `claude-file-veto` 的 `warm → file-b → file-unreadable → restart → writer-confirms → late`，交替完整／独立读取，B 提交前 Widget 无数、A 无回流。
5. `healthy-cadence` 覆盖 5／15／30 分钟及空闲倍增、D 与 D + E、10:40 重置后周窗最早 10:45 过期。另记录回拨后窗口重开与旧署名再现，按既定限制处理，不阻塞验收。对照健康局部更新与失败后部分恢复。`read-failure` 验普通失败长期有数、实际身份失败去名、比较超时不升代。`section-unavailable` 区分普通 WAL、已提交非法设置、暖态同根保数去名、根掉线暂停与原根重新核实、冷启无来源。各端执行未知路线、第三方与切回。
   - `stopped` 分别在退出、合盖、挂起超过十分钟后，先于 App 请求 Widget，核对原账号名、套餐、数字和原读时。推进到预定过期、已知重置与身份截止，只允许时间事实变化。核对 Large 同端上期 82% 与本期 57% 并存、Small 仅剩上期保留账号和套餐。再于停运中切号，确认仍显示上一个账号的完整内容。分别让 App 先恢复和 Widget 先请求，核对同号继续、异号撤回、未确认去名，恢复首次成功发布即使同值也恰好请求一次重取。
   - `same-account-interrupt` 在同号、同根、无待撤回且 A 已获允许时写 B，在快照回读后、允许提交前终止本轮隔离发布进程。App 未重启时两个 provider 都应读到完整 A。重启并提交后只取 B。对照已收到暂停或撤回拒绝时零旧窗，不得回用 A。
   - `withdrawal-failure` 确认切号后按下表注入写入和回读故障。核对同一进程十分钟前、到点、之后与睡眠暂停。另在 9 分 50 秒终止隔离发布进程，停 20 分钟重启，重试仍失败时重新计满十分钟；反复重启可能使旧稿停留更久。对照已到限或拒绝送达不被重启解除。分别记录旧画面、两个 provider 的新封装及系统交付。
6. `handoff-race` 对两个 provider 分别在候选末读后、最终授权锁前暂停。桥回读撤回后恢复，必须零旧窗。另在同步封装已完成、解锁后、async 返回前暂停再撤回。恢复后先前封装的 A 可以返回，记录为解锁尾段；紧接着再请求两个 provider，断言两次新封装均零旧窗。撤回后新封装旧值才违反该处验收。系统尾段和已交付画面滞留只记实测限制。
7. `collect` 写候选、场景、双时钟、触发和模拟调用数、库代、三端在两面的窗口数、desktop revision、`publication_id` 与收据序号、检测、写入和回读时刻、授权线性点、provider 返回、可观测的系统交付区间及截图。分别报告通道正常时立即撤回并回读、撤回后新封装零旧值，以及普通失败仍保留数字、双写失效且到限标记送达后零旧值、三路全断的实际限制。脱敏产物留可持久位置。退出、清理只处理本轮签名的宿主、扩展、专用容器与进程。

| `--fault` | 撤回及期限断言 |
| --- | --- |
| `snapshot-write` | 拒绝写入并回读成功，仍有 A 快照时也不得新封装 A。 |
| `deny-write` | 拒绝失败，换稿后允许号失配，等待新允许。对照写入成功但回读失败，Widget 已读到拒绝则立即执行。 |
| `approval-write` | 拒绝已送达，新稿无允许先拒读，恢复后只出现 B，首次成功请求重取。 |
| `all-writes` | 快照与拒绝均失败，独立槽可用；App 立即撤旧，故障只累计本进程运行时间，满十分钟送到限标记，阻断新封装。 |
| `all-channels` | 连故障槽也不能送达；旧完整发布仍可读时记录真实残留，不能声称 Widget 已知撤回。恢复先补拒绝，验证回读与强制重取。 |

```bash
bash scripts/run-quota-stability-acceptance.sh start --case i1 --candidate "$t7_candidate"
bash scripts/run-quota-stability-acceptance.sh step --run "$t7_run" --name cold
bash scripts/run-quota-stability-acceptance.sh step --run "$t7_run" --name warm
# 按上述次序执行其余 step，并分别启动 i2、codex、key-reset、claude-file-veto、handoff-race、healthy-cadence、read-failure、stopped、section-unavailable、same-account-interrupt。
bash scripts/run-quota-stability-acceptance.sh collect --run "$t7_run" --out "$t7_evidence_dir"
bash scripts/run-quota-stability-acceptance.sh stop --run "$t7_run"
bash scripts/run-quota-stability-acceptance.sh start --case withdrawal-failure --candidate "$t7_candidate" --fault snapshot-write
# 按同样步骤独立运行 --fault deny-write、--fault approval-write、--fault all-writes、--fault all-channels。
```

`start` 输出 `t7_run` 可用的运行引用；自测必须校验引用到唯一当前 fixture。真实切号证据要求独立确认切号前后两个不同的隔离账号上下文、生产者确认时刻和代际、晚到窗口与同期双端渲染。须用另行允许的真实受控账号/脱敏采集，合成 A/B 只验证逻辑，不能勾真实切号。历史坏帧需同次触发的脱敏原始响应结构、接收和解析分类、前后读数/代际/发布号及双端同期记录。资料不具备就分别记「真实切号未验」「历史根因未定位」。系统辅助功能与 Tab 导航按项目规则不执行，不进入剩余工作。 [现有宿主路径规则](../../../apps/macos/AgentDeckApp/AgentDeckApp.swift#L42-L61) · [既有专用桥参考](../../../scripts/macos_widget_acceptance.py#L122-L143)

版本收口的发布说明须说明：

- 升级后按端沿用旧数字。无法核验时保数去名，可能到首次发布新窗口才恢复署名。更新失败另行提示，确认换号则先撤旧数。重试前退出可能丢失进程内暂存的核验结果。系统时间回拨可能重开已过期窗口或恢复旧署名。真实升级和系统交付以任务 10 的实测为准。
- App 退出、睡眠或挂起期间，Widget 保留最后发布的账号名、套餐、数字与原读时。此时在客户端换号也仍显示上一个账号的完整内容，直到 App 恢复核验。相对时间、既定过期提示和已知重置转上期仍可变化。恢复首发请求重取，系统交付与重绘可能延迟。
- 只有同一进程运行中的撤回写入或回读失败才计十分钟。故障未到限时重启从零计，反复重启可能让旧内容留得更久。拒绝或到限信号送达后禁止新封装旧稿。若连独立信号都无法送达，Widget 无法区分故障与停运，可能继续展示最后有效发布。
- Antigravity 官方 usage 不带账号，桌面不沿用上次登录名与套餐。与带账号的 StatusLine 交替时，署名可能随证据出现或消失，合格数字保留。

## 实施任务的本机命令

以下在具备工程要求的 macOS/Xcode 环境执行。Swift test 只指向命中的测试套件。XCTest 函数沿用仓库已有的隔离构建与宿主方式，测试代码必须以独立目录注入快照存储及替身。仅清理本函数生成的目录或注册条目。

```bash
t7_swift() (
  set -euo pipefail
  t7_test_root=$(mktemp -d -t agentdeck-macos-swift)
  trap 'rm -rf "$t7_test_root"' EXIT
  mkdir -p "$t7_test_root/home"
  env HOME="$t7_test_root/home" CFFIXED_USER_HOME="$t7_test_root/home" \
    swift test --package-path apps/macos --scratch-path "$t7_test_root/swift" --filter "$1"
)
t7_xctest() (
  set -euo pipefail
  source scripts/macos-build-lock.sh
  t7_test_root=$(mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXXXX)
  t7_products="$t7_test_root/products"
  t7_home="$t7_test_root/home"
  t7_debug="$t7_products/DerivedData/Build/Products/Debug"
  trap 'macos_child bash scripts/unregister-macos-bundles.sh "$t7_debug/AgentDeck.app" "$t7_debug/AgentDeckWidget.appex" || true; rm -rf "$t7_test_root"' EXIT
  mkdir -p "$t7_home"
  lock_macos_build "$(pwd -P)" "$t7_products"
  AGENTDECK_MACOS_BUILD_DIR="$t7_products" AGENTDECK_APP_CONFIGURATION=Debug \
    AGENTDECK_MACOS_LOCKED_HELPER_ROOT="$macos_locked_helper" \
    AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT="$macos_locked_products" bash scripts/build-macos-app.sh
  macos_child env HOME="$t7_home" CFFIXED_USER_HOME="$t7_home" \
    AGENTDECK_TEST_HOME="$t7_home" TEST_RUNNER_AGENTDECK_TEST_HOME="$t7_home" \
    xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck \
    -configuration Debug -derivedDataPath "$t7_products/DerivedData" \
    CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= "$@" test
)
```
