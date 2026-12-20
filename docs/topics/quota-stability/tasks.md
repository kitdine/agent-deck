---
status: active
created: 2026-12-19
updated: 2026-12-19
---

# T7 额度稳定性与账号关联任务

本页按已批准的 D1–D3 与两张原单的 Lane B 路线分解任务。按制品依赖独立复评，产品实施在设计复评通过后开始。 [需求](requirements.md) · [架构与诊断](architecture.md) · [菜单栏](ux/menubar.md) · [Widget](ux/widget.md)

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| ux/menubar.md | [x] | [x] |
| ux/widget.md | [x] | [x] |
| architecture.md | [x] | [x] |
| tasks.md | [x] | [x] |

CLI 和设置没有新增交互，无对应 UX 文档。最终表面的 13 个共享原型标本以本专题 manifest 登记。验证使用 `cd prototype && npm run build:single && node tools/quota-stability-specimens.mjs --check`，检验 DOM 择窗、状态归属、控件、尺寸、几何、标本指纹与实际复渲。旧 `antigravity-specimens --check` 固定三尺寸和归档时的全量源码哈希，仍用于其历史范围。 [标本 manifest](ux/prototype/manifest.json)

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `quota-retention-projection` | [ ] | [ ] |
| 2. `claude-quota-replay` | [ ] | [ ] |
| 3. `antigravity-quota-replay` | [ ] | [ ] |
| 4. `quota-wire-compatibility` | [ ] | [ ] |
| 5. `quota-publication-order` | [ ] | [ ] |
| 6. `quota-widget-storage` | [ ] | [ ] |
| 7. `quota-menubar-presentation` | [ ] | [ ] |
| 8. `quota-widget-presentation` | [ ] | [ ] |
| 9. `quota-trigger-acceptance` | [ ] | [ ] |
| 10. `quota-dual-surface-acceptance` | [ ] | [ ] |
| 11. `quota-key-reset-withdrawal` | [ ] | [ ] |
| 12. `quota-desktop-transport` | [ ] | [ ] |
| 13. `quota-native-fixture` | [ ] | [ ] |

## 范围与验收

每项建议交由一位 Worker，新增测试名是验证入口。仅执行命中的定向用例。Go 从仓库根使用测试脚本，测试环境用临时 HOME、独立状态库、无真实客户端 PATH 和伪造调用替身。App/Widget 使用隔离目录初始化 App Group 快照存储和注入时钟，宿主不得触达真实 App Group 或注册的产品 Helper。L2/L3 的验证范围按 [项目矩阵](../../../.agent-instructions/project-rules.md#testing-and-verification--测试与验证) 及受影响子系统确定。独立评审通过后，最终候选的对应完整检查只运行一次。

### 共享文件顺序

| 文件或接口 | 唯一写入者的交接顺序 |
| --- | --- |
| `internal/desktop/subscription.go` | 任务 1 → 2 → 12。2 完成 Claude 接点后交给 12 统一接入只读传输。 |
| `internal/desktop/subscription_antigravity.go` | 任务 3 → 11。 |
| `cmd/agentdeck/quota.go` 和 `internal/quota/refresh_schedule.go` | T7 公共规则与 T5 触发接口确认后，由 T4 任务 6 `refresh-intent` 先落实按端准入及共享刷新锁，再于装配候选串行交给 T7 任务 12 接入额度隔离与补戳。T4 H1–H10 的退出、进程交接及 Widget 边界按现有设计执行。 |
| `internal/quota/sample.go` | T4 任务 6 完成显式采样的按端准入和共享锁改动后，串行交给 T7 任务 12 接入 Claude 采样的普通额度库回写判据。 |
| `WidgetSnapshotPublisher.swift`、`EmbeddedHelperRunner.swift` 和 `DesktopRefreshCoordinatorTests.swift` | 任务 4 → 6 → 5 → 11 → 9。6 独占发布器，交续证与撤回接口。T4 稳定动作 ID、按端标记和准入后，5 独占协调器接线，11 才接密钥更换，9 只续写测试和计数。 |
| `MenuBarPanelViews.swift` 及 App 本地化 | T5 先交已通过的 420 pt 和按钮动作接口，由任务 7 独占整合。任务 8 只写 Widget 目标与其资源，可与 7 并行。 |

共享文件交接后，定向重核受影响的上游用例和早期证据。T4 拥有探测标记，T7 拥有 Widget 授权锁。

### 1. `quota-retention-projection`

- 依赖获批设计与 SQLite 迁移所有者接口。范围 `internal/desktop/{subscription,subscription_identity,desktop,serving_cache}.go` 的额度构建，`internal/quota` 的每窗证据、deadline 和持久字段，及对应窄范围测试。与迁移所有者串行登记可空兼容列。为 2、3 冻结证据接口，Codex 和旧 CLI 使用现有读取路径。
- L2，事务时序、错误分类、旧 schema、T±ε、实际零、跨重置、跨代、同窗及另一端重发、身份先写后失败、回拨和重启。命令 `bash scripts/run-go-test.sh ./internal/desktop ./internal/quota -run '^(TestQuotaRetentionProjection|TestQuotaObservationDeadlines|TestQuotaSectionUnavailable|TestAntigravityProofServingReprojectsSubscription|TestCanonicalFixturesAreReproducibleProducerOutput)$'`。
- 与迁移所有者登记 Claude 的一个代内缓存基线字段。用 `TestQuotaObservationDeadlines` 注入独立的墙钟和 boot/mono，覆盖同刻、回拨 1 秒、前跳、原两秒容差外及系统重启后 mono 归零。读龄和已发截止只能限制展示；墙钟变化、重复读或新 boot 均不能把旧标识变成新版本。

### 2. `claude-quota-replay`

- 依赖 1。文件为 `internal/desktop/subscription.go` 的 Claude 连接点、`subscription_claude_local_test.go`、`internal/quota/{claude_local_commit,identity_transition,identity_reconfirmation}.go` 与回放测试。分别断言五小时新窗、周窗 retained→expired→撤下、仍列出/被明确裁掉的模型窗、共享窗补齐后整卡恢复；断言严格晚于失败的新读才能推进状态。加入本轮身份写成功而额度失败、同代和别代迟到对照。记录 I1 独立结果。
- L2，`bash scripts/run-go-test.sh ./internal/quota ./internal/desktop -run '^(TestClaudeQuotaStabilityReplay|TestClaudeLocalWindowSupersedesFailureInProjectionAndAlerts|TestSubscriptionProjectionExpiryAndFailure|TestCommitClaudeLocalModesAndCycleOrdering)$'`。
- 测试以同一 current 身份对照可比与不可比的 StatusLine、本地缓存、`/usage` 文本。无比较值的 StatusLine 和文本始终不确认窗口、不借套餐、不获得旧值宽限。2 完成后移交共用投影给 12。
- 交付受保护的 Claude 代际隔离与后继捕获准入给 12 和 5。用上述 `TestClaudeQuotaStabilityReplay` 回放两组：初始开放、从未有可比身份且持续无身份来源；已重证同号但缓存缺失、文本持续失败。两组均验证隔离与开门可分次恢复，覆盖隔离后开门前中断、前一 boot、等于边界、边界前帧延迟提交及边界后新帧。旧帧与可比异号帧拒绝，新合格匿名帧在后继代可见、无旧登录／套餐与宽限。另验原门禁关闭、注销、读取关闭、隔离事务失败，以及正常取得身份和窗口后以新戳恢复原门禁，先前匿名窗不升级归属。断言不新增探测，同号隔离无切号提示。
- 同一选择器新增两条回放。先关闭 StatusLine 同意但保持读取和选端，在受保护隔离完成后再开启。用 `internal/quota/settings.go` 及存储事务接点断言关闭期间拒写、切换同事务清戳、只有合法的后继写事务才写新戳，旧戳及期间采集的帧都拒绝，真实身份阻断不解除。「下一次合格本地周期补戳」的调度断言归任务 12，其独占 T7 的 `refresh_schedule.go` 改动。缓存回放用注入时钟固定评审时序：旧缓存 mono 900000 ms，隔离 900300、开门 900320，墙钟回拨 1 秒后按旧式会误得 901000。清窗后在基线登记、补戳和重新确认之间中断并重开库，断言被动写入及文本后重读仍拒绝旧窗和旧缓存重确认；观察到不同版本后按既有准入恢复。

Claude 文件窗写入普通额度库的生产入口如下。任务 2 交付共用的代内基线判据及登记事务，任务 12 复用该判据。

| 写入入口 | 接入责任 |
| --- | --- |
| 调度周期的本地被动读取，包括 `--local-only`，经 `CommitClaudeLocal(ClaudeLocalPassive)` | 任务 2 在 `CommitClaudeLocal` 的事务内执行判据。任务 12 负责调度调用参数和真实刷新入口验证。 [被动提交](../../../internal/quota/refresh_schedule.go#L392-L405) |
| 调度的 `/usage` 调用后强制重读，文件候选被选中时经 `CommitClaudeLocal(ClaudeLocalUsageSuccess)` | 任务 2 在同一事务接入点拦截窗口、裁剪、envelope 与确认。任务 12 负责重读候选接线与验证。 [选择文件候选](../../../internal/quota/refresh_schedule.go#L484-L499) · [提交](../../../internal/quota/refresh_schedule.go#L532-L536) |
| 显式 Claude 采样的开始或结束实际进行探测，`Sampler.Run` 经 `probeClaude` 强制重读，`recordSampleEndpoint` 直接回写 | 任务 12 在独立的 `sample.go` 回写分支接入，复用任务 2 的事务判据，不依赖 `CommitClaudeLocal`。 [采样探测](../../../internal/quota/sample.go#L419-L453) · [独立回写](../../../internal/quota/sample.go#L612-L729) |

只读叠加不写库。旧调度的文本、StatusLine 帧与显式采样的文本分支不写 Claude 文件窗，采样取消或重放不走这一回写。

### 3. `antigravity-quota-replay`

- 依赖 1，与 2 分开文件。范围 `internal/desktop/subscription_antigravity.go` 的新增显示字段、`internal/quota/{antigravity_refresh,antigravity_capture}.go` 的新证据写入和定向测试。按窗回放 direct/inherited/anonymous，身份到期后只收到部分无邮箱新窗，随后解析失败并真正换号，分别断言匿名新读、旧归属撤数和不可延展。记录 I2 独立结果，现行密钥更换暖态回归由 11 验。
- L2，`bash scripts/run-go-test.sh ./internal/quota ./internal/desktop -run '^(TestAntigravityQuotaStabilityReplay|TestAntigravityRefreshSharedDeadlineCreditsEvidenceAndWindowAge|TestAntigravityRefreshRejectsLateSettingsAndRouteChanges|TestAntigravityRefreshSignedOutAndNewAccountDoNotCarryOldWindows|TestAntigravityScheduledUsageHonorsStatusLineFreshnessAndDropsLateAccount)$'`。

### 4. `quota-wire-compatibility`

- 依赖 12 的只读 helper 合同。范围 `apps/macos/AgentDeckShared/DesktopWire.swift`、`AgentDeckTests/DesktopWireTests.swift` 和 Desktop 契约夹具。解码可选展示载荷和 `snapshot`、`withdrawal`、`transportFailure`，字段缺失安全降级。对照独立/完整刷新与旧 reader，未知比例和 0 可区分。
- L2 定向，`t7_swift 'DesktopWireTests'`。

### 5. `quota-publication-order`

- 依赖 4、6 和 T4 传输/操作 ID 合同。独占 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift` 和 `AgentDeckTests/DesktopRefreshCoordinatorTests.swift`，接入只读端点和 6 的真实发布器。负责完整／独立刷新及 `publishStandaloneQuota` 同值分支：受理的 30 秒健康复核即使 `updated == baseline` 也走续证，因旧版本被拒收的同值不续证；已有发布失败仍沿既有重试。两路的失效都先提交并回读撤回，再尝试发布快照。
- L2 定向，`t7_swift 'DesktopRefreshCoordinatorTests'`。用真实 `WidgetSnapshotPublisher`、隔离 `AppGroupSnapshotStore`、注入时钟及其现有 `reloader` 测试接点，必要时让协调器注入该发布器。正常 30 秒重复同值确实更新 `verified_at`，不重写快照、不触发 reload，15／30 分钟跨第十分钟仍可读。受理失效后旧续证和迟到结果不覆盖拒绝。对照完整／独立路径和发布重试。
- 同一选择器覆盖私有请求记录。保留首次升级缺记录、缺 `.claude.json`、未绑定冷启及损坏记录的回放，按请求能否结清、旧窗是否隔离、新窗能否准入断言。
  - `pending(G)` 尚未派发时结束请求，确认原代合格新窗继续可用。已派发后丢失终态，重启先撤旧并记录**实际发出的写请求**，断言携带同根、epoch、G 的持久绑定。再分别回放无可比身份的 StatusLine-only 用户及已重证同号、文本持续失败的用户，两者仅以边界后的合格匿名帧恢复，双端保留未确认且不带旧登录或套餐。旧帧、同代新写、迟到回复及另端健康续证都不能恢复 G。
  - `pending(G)` 已落盘后令独立写者先于 helper 固定事务提交 B 于 G+1，断言先回复「未比较」、零文件读取及零可发布 Claude 窗。持久改绑后在 G+1 判异，令隔离未提交即崩溃，重启失读时仍拒绝 G+1。对照写者在事务固定后推进时，比较仍只使用已绑定的事务代。
  - 在同意先关、隔离后开的回放中，双端只恢复新开门戳后的匿名帧。在隔离已提交、基线为 0 的首个只读 helper 快照中，双端均无旧文件窗。在注入 1 秒回拨并重启、确认和重发后的回放中，边界缓存标识仍被拒绝，不能获新读时或续证。

### 6. `quota-widget-storage`

- 依赖 4，先于 5。范围 `apps/macos/AgentDeckShared/{AppGroupSnapshotBytes,AppGroupSnapshotStore,WidgetSnapshotPublisher,WidgetSemanticProjection}.swift` 与 `AgentDeckTests/AppGroupSnapshotStoreTests.swift`。发布器交付同发布号纯续证和锁内变更授权／撤回两个路径。控制记录不带账号标识，Codex 继续读旧格式。
- L2 定向，`t7_swift 'AppGroupSnapshotStoreTests'`。在收据打开前及已打开尚未读完时注入续证替换，验证共享锁均可取得、同描述符读到完整收据、授权与观察时刻不变、reload 零次。与撤回交错的旧续证必须被拒绝。继续验证 5／15／30 分钟健康态、失联、重复失败、跨端更新、重启与回拨，以及单写、双写失败的期限和其余域可读。Widget 两个 provider 由 8 验。

### 7. `quota-menubar-presentation`

- 依赖 5、最终标本及 T5 的 420 pt 集成基线。文件为 `apps/macos/AgentDeckApp/{MenuBarPanelViews,MenuBarViewModel,DesktopCopy}.swift`、`Localizable.xcstrings` 与 `AgentDeckAppTests/MenuBarPanelTests.swift`。断言全区挂载、逐窗时钟和状态、实际零、失效撤数、进程内语义与合成按钮事件。系统辅助功能和 Tab 导航按项目规则不执行。
- L2 定向，`t7_xctest -only-testing:AgentDeckAppTests/MenuBarPanelTests`。用固定时钟对照 [菜单栏](ux/menubar.md)，A9 实际呈现并入 10。

### 8. `quota-widget-presentation`

- 依赖 6 和已批准的 Widget 最终标本，可与 7 并行。文件为 `apps/macos/AgentDeckWidget/{WidgetTimeline,WidgetViews,WidgetDomain,WidgetSnapshot,WidgetCopy}.swift`、`Localizable.xcstrings` 与 `AgentDeckWidgetTests` 的 presentation、timeline、copy 用例。过期 entry 主动撤去无资格数字、登录与关联套餐，保留四种现有尺寸布局。用注入存储和时钟测试 App Group 文件失效、句读、期限及休眠/唤醒续时。
- L2 定向，`t7_xctest -only-testing:AgentDeckWidgetTests/WidgetTimelineTests -only-testing:AgentDeckWidgetTests/WidgetPresentationTests -only-testing:AgentDeckWidgetTests/WidgetCopyTests`。系统实际时间线交付并入 10。
- `snapshot`、`timeline` 均覆盖纯续证在替换前后重叠仍有窗且无需 reload、撤回在候选末读后而最终共享锁前发生必须零旧窗。另在解锁后、async 返回前暂停并撤回，容许先前已封装结果返回，下一次新封装必须零旧窗。分开授权、返回及 D3 前／到点／后。正常周期跨十分钟继续显示。XL 分窗跨度先于来源名保留。

### 9. `quota-trigger-acceptance`

- 依赖 2、3、5、11 和 T4/T5 权限接口。文件限 `apps/macos/AgentDeckTests/{DesktopRefreshSchedulerTests,DesktopRefreshCoordinatorTests}.swift`、`cmd/agentdeck` 的隔离命令计数夹具与专题验收记录。按两端入口表逐项验证后，再按正反顺序重叠周期、⌘R、Provider 切换、合成按钮和本地重验。两端分别检查 T4 同端在途的跳过／忙碌与单纯根锁等待。记录 Claude 初始本地读、额度调用后本地回读、`auth status --json`、`/usage` 次数及 AGY 版本、usage、旧版 /quota、Credits 次数。
- L3，`t7_swift 'DesktopRefreshSchedulerTests|DesktopRefreshCoordinatorTests'` 核对入口与动作归属。复用 T4 在同候选下采集的 helper 下游计数，缺项则运行隔离替身用例 `bash scripts/run-go-test.sh ./cmd/agentdeck -run '^TestDesktopQuotaActualCallCounts$'`。覆盖 Claude 可比新鲜／到期、不可比时 auth 与额度独立到期、仅本地及只读端点零主动命令。用动作 ID 关联实际调用和双端发布编号。仅 Swift 模式替身不算客户端调用验收。 [Claude 计数表](architecture.md#claude-调用计数r2-f5)

### 10. `quota-dual-surface-acceptance`

- 依赖 2、3、6–9、11、13 与 T4/T5 对齐候选。范围为本专题原生验收和发布说明交接。覆盖 I1/I2、现行合同恢复、整区故障及撤回故障矩阵，签署应用侧判据。系统交付尾段、重绘及双写故障期限前的残余风险交版本收口写入发布说明。
- L3，`t7_xctest -only-testing:AgentDeckAppTests/MenuBarPanelTests -only-testing:AgentDeckWidgetTests/WidgetTimelineTests` 提供先决的进程内验证。实际图面用下节 T7 原生入口采集，独立测试类的断言不能代替同周期双端截图。

### 11. `quota-key-reset-withdrawal`

- **恢复现行合同**，留在两个 Lane B 原单共用的 T7 专题。依赖 3、4、5、6。只处理 `internal/desktop/subscription_antigravity.go` 识别已证密钥更换、`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift` 的受信无键撤回安装及对应 producer、coordinator 测试。保持另一客户端，拒收失序与不受信无键候选，完成后把协调器测试交给 9。
- L2，`bash scripts/run-go-test.sh ./internal/desktop -run '^TestAntigravityProvenKeyResetWithdrawal$'` 与 `t7_swift 'DesktopRefreshCoordinatorTests/testQuotaKeyResetWithdrawsWarmState'`。有键 A 启动并发布两端，明确换密钥，coordinator 接收零窗撤回，保持 Claude/Codex 数据，晚到 A 无法回流。实际图面看 10。此回归无需 D1–D3 才能成立，历史 I2 根因仍未定位。

### 12. `quota-desktop-transport`

- 依赖 1、2 及上表 T4 共享 Go 文件交接，取得共用投影写入权后交付给 4。只读入口由 `cmd/agentdeck` 与 `internal/desktop/{subscription,serving_cache}.go` 共用事务内预检，元数据或不匹配请求不访问 Claude 文件，只在匹配时比较并返回同事务库代。任务 12 拥有 T7 私有恢复绑定在 `cmd/agentdeck/quota.go` 实际写命令解析、`internal/desktop/desktop.go` 的 `RefreshQuotaCycle` 与 `internal/quota/refresh_schedule.go` 的调度传递，直到 2 提供的受保护事务，并通过 `cmd/agentdeck/quota_statusline_control.go` 接入同意与清戳的原子保存。读 helper 不写或探测。既有命令权限、间隔及公共输出保持一致。
- L2，`bash scripts/run-go-test.sh ./cmd/agentdeck ./internal/desktop -run '^(TestDesktopQuotaSnapshotTransport|TestDesktopQuotaProjectionParity|TestQuotaCommandOutputCompatibility|TestDesktopQuotaRefreshClaudeIsolationBinding)$'`。读测试在事务固定前后各推进 G+1，核对实际比较代、reader 次数与无可发布窗。写测试沿用现有 `TestDesktopQuotaRefreshGuardedClaudeCycle` 的服务注入，经真实 `desktop quota-refresh` 解析、服务层、调度器、守卫、临时库提交与回读。替换范围限客户端来源及测试时钟，不替换调度、守卫或事务。
- 以同一初态独立比较匹配绑定、无绑定、旧代、错根或错 epoch、事务失败。匹配时在同号常规周期与没有可比身份的本地周期各推进一次，回读检查旧窗隔离、后继采集时钟及新窗准入。其余不执行这条升代路径或解除隔离，匹配项重放也不再升代。断言主动调用和退避沿用原规则。本地周期外部调用为零。省略任一层的绑定传递应使匹配项的数据库断言失败。 [真实写命令测试接点](../../../cmd/agentdeck/quota_refresh_cycle_test.go#L110-L130)
- 同一隔离命令夹具从已开放代分别在隔离前和隔离后开启同意。后者先完成隔离和结清，再走实际 `quota-statusline` 设置入口，无恢复绑定的原本地周期也须获取新戳，关期间和旧戳前的采集拒绝且主动命令为零。在同一缓存标识和注入的 1 秒回拨下，对照只读叠加、真实 `--local-only` 写入、用量后重读及守卫回读，断言后继代没有旧额度。换版阳性应当通过。只按墙钟折算、或把同意暂关一律写作 `blocked/-1` 时，对应断言必须失败。
- 由任务 12 用同一选择器固定待登记时点。提交隔离至 G+1、基线为 0 后，在首次登记前中断并重开隔离库，保留同号旧文件版本 V1。先分别执行内部只读快照和公开 CLI 的读取 fixture，逐次断言零旧文件窗、库代仍为 G+1、基线仍为 0。再运行一次被动周期，断言只登记 V1、仍无旧窗；以 V1 再读仍拒绝，合格换版才恢复。删除待登记检查、只比较 `V1 != 0` 的负对照必须使只读断言失败。
- **R8 采样回写。** 任务 12 独占交接后的 `internal/quota/sample.go` 回写接点及 `sample_local_test.go` 定向用例。沿用 `TestSampleClaudeFileEndpoints` 与 `TestSampleClaudeAccountEvidenceRequiresBaseline` 的隔离夹具，新增 `TestSampleClaudeOrdinaryCacheBaseline`，用 `bash scripts/run-go-test.sh ./internal/quota -run '^(TestSampleClaudeOrdinaryCacheBaseline|TestSampleClaudeFileEndpoints|TestSampleClaudeAccountEvidenceRequiresBaseline)$'`。以表和事务回读为准，替换客户端来源，不替换 `Sampler.Run`、保代守卫或回写事务。 [现有文件端点夹具](../../../internal/quota/sample_local_test.go#L195-L264)
  - 从官方已选、账号基线 A、G+1 的文件版本基线为 0 且无可用文件窗开始，为普通 envelope 预置非空的失败和退避哨兵。显式开始采样的替身 `/usage` 产生首个完整可比的 V1，断言强制重读确实选中 V1。在持刷新锁的事务只登记 V1。普通窗口与模型键集、envelope 除版本基线列外、现有失败和退避、重置及确认状态均保持原值。
  - 独立断言测量仍按现有采样合同成功开始，私有端点保留本次来源与观测时刻，当次结果沿用 `MeasurementActive` 和原有文本／JSON 语义。估值使用现有端点准入和口径，不从被拒的普通回写借重置证据或把端点当作普通额度发布。登记后以可再次被选中的同值 V1 作对照，仍无普通窗。随后让合法的结束采样取得合格 V2，普通窗和 envelope 才按原规则写入，测量完成和估值仍走现有路径。 [现有采样合同](../../specs/cli-design.md#subscription-quota) · [公开呈现](../../../cmd/agentdeck/quota_sample.go#L100-L135)
  - 负对照保留基线登记及调度和只读检查，仅在 `recordSampleEndpoint` 旁路拒写，让 V1 登记后仍进入原回写分支。V1 的普通窗口或 envelope 断言必须失败。用 V2 阳性回放排除始终拒写的实现。

### 13. `quota-native-fixture`

- 依赖 5、6 的发布编号与故障注入接口。独立 Worker 提供下节约定的 `scripts/run-quota-stability-acceptance.sh`、纯合成 timeline fixture、`cmd/agentdeck` Debug-only seed、专用 Debug 宿主及 Widget 的隔离桥和采样。复用当前签名检查、独占检查及隔离工作区帮助函数，测试注册时使用非生产的 App、extension、App Group ID 和 Widget kind。禁止直接复用计价入口的 `seed-pricing` 夹具。
- L2 定向，计划提供 `bash scripts/run-quota-stability-acceptance.sh self-test`。注入错误 ID、非本轮根或存在真实容器时应在注册/发布前拒绝；快照与撤回收据独立转送，不在桥接层拼接或刷新过期字段。没有独立签名/组、启动时用了生产身份或 Widget editor 无法人工操作时，原生检查记未验。

## A8 隔离实测步骤

以下入口由任务 13 提供，供版本装配候选验收。本轮只验证文档与原型。实测在授权的原生时段进行。

A8 按应用可控部分签署。确认失效时 App 立即清菜单栏旧读数、停续证；写入通道可用时，十分钟内提交并回读撤回。以目的组回读成功为线性点，之后两个 provider 的每个新请求都不得封装旧值。降级截止到点及以后，也不得新封装旧值。系统交付和重绘时间只记录可观测的区间与限制。

1. 从精确候选调用下列 `start` 命令。执行者先核签名、HEAD、App/extension/Widget kind、进程路径和测试 App Group ID，创建权限为 0700 的 `/tmp/agentdeck-menubar-acceptance.<run>`，检查 `realpath` 恰为对应的 `/private/tmp` 路径，将传给 GUI 启动器的拼写保持为 `/tmp`。Helper 使用确认后的物理 HOME、独立 SQLite、合成回复及 restricted PATH。检测到生产身份或不能证明当前系统 Widget 属于该唯一测试 identity 时立即停止。
2. `start` 在隔离 HOME 启动并播种。App 只写隔离 `home/app-group`，桥将字节及收据原样顺序同步到**专用签名测试 App Group**。桥在授权变化时与 extension 使用目的组的同一个授权锁，纯续证只原子替换收据。记录目的组撤回回读，区分 App 读到失效与桥实际送达。可独立阻断快照、拒绝收据、恢复允许收据或两写，记录源与目的指纹和错误。不能确认独立组时停止，不操作已安装 Widget；隔离 SwiftUI 预览只计进程内呈现。
3. 人员在真实 Widget 编辑器选唯一测试 kind，按四个尺寸放置。编辑器人工操作。菜单栏打开合成 App 的额度页。每次用 `step --name` 推进，记触发、desktop revision、桥后的 `publication_id` 和撤回序号。截图分别标最近已交付画面和新 entry 请求结果。WidgetKit 未给出确定交付时刻时保留观测区间或未验原因。
4. I1 执行 `cold → warm → fail → partial → same-generation-recovered → identity-expiry → switch → late → signout`。I2 执行 `cold → warm → expiry → partial → fail → same-generation-recovered → switch → late → signout`。在恢复前后核对代次相同、窗与年龄向前、失败提示按该端规则解除。四尺寸分别检查，Medium 作完整窗口同周期对照。另执行暖态 `key-reset`，以及 `claude-file-veto` 的 `warm → file-b → file-unreadable → restart → writer-confirms → late`，交替走完整／独立读取，确认 B 提交前 Widget 无数、A 无回流。
5. `section-unavailable` 各次从 A 正常发布开始，执行 `warm → revoke → keep-screen → entry-before-limit → entry-at-limit → entry-after-limit → recover → late`。每个时点先保持不重载记录原画面，再发新 `snapshot`／`timeline` 请求，验新封装结果并记录重载后的实际画面。双写注入使末次可信校验后十分钟为最早截止，以此断言到点及之后零旧窗。对照更短期限、回拨、App／系统重启及其他端更新。`healthy-cadence` 覆盖 5／15／30 分钟和续证替换并发，仍合格的正常数值跨第十分钟继续显示。
6. `handoff-race` 对两个 provider 分别在候选末读后、最终授权锁前暂停。桥回读撤回后恢复，必须零旧窗。另在同步封装已完成、解锁后、async 返回前暂停再撤回。恢复后先前封装的 A 可以返回，记录为解锁尾段；紧接着再请求两个 provider，断言两次新封装均零旧窗。撤回后新封装旧值才违反该处验收。系统尾段和已交付画面滞留只记实测限制。
7. `collect` 写候选、场景、双时钟、触发和模拟调用数、库代、两端窗口数、desktop revision、`publication_id` 与收据序号、检测、写入和回读时刻、授权线性点、provider 返回、可观测的系统交付区间及截图。分别报告通道正常时十分钟内回读、撤回后新封装零旧值，以及注入双写失效时到点后零旧值。脱敏产物留可持久位置。退出、清理只处理本轮签名的宿主、扩展、专用容器与进程。

| `--fault` | 撤回及期限断言 |
| --- | --- |
| `snapshot-write` | 拒绝可写且十分钟内回读成功。保留 A 快照，撤回线性点后的新封装零旧窗。 |
| `deny-write` | 仅拒绝写失败，快照成功换到 B 或空稿。换稿前可能暂用仍有效的旧许可，记录为故障限制。换稿后旧允许号失配，新封装零旧窗，直到 B 的允许收据成功。到期不得再授权 A。 |
| `approval-write` | 拒绝已写并回读，新快照就绪但新允许写失败，继续零旧窗。重试成功只出现 B。 |
| `all-writes` | 快照与拒绝均写失败，确认 App 已清旧值、停续证并留下失败记录。期限前可读的旧许可可能产生 A，单列故障限制；到点及之后的新授权必须零旧窗。恢复后另取撤回回读并重验。系统仍保留旧画面时记录重绘滞留。 |

```bash
bash scripts/run-quota-stability-acceptance.sh start --case i1 --candidate "$t7_candidate"
bash scripts/run-quota-stability-acceptance.sh step --run "$t7_run" --name cold
bash scripts/run-quota-stability-acceptance.sh step --run "$t7_run" --name warm
# 按上述次序执行其余 step，并分别启动 i2、key-reset、claude-file-veto、handoff-race、healthy-cadence。
bash scripts/run-quota-stability-acceptance.sh collect --run "$t7_run" --out "$t7_evidence_dir"
bash scripts/run-quota-stability-acceptance.sh stop --run "$t7_run"
bash scripts/run-quota-stability-acceptance.sh start --case section-unavailable --candidate "$t7_candidate" --fault snapshot-write
# 按同样步骤独立运行 --fault deny-write、--fault approval-write、--fault all-writes。
```

`start` 输出 `t7_run` 可用的运行引用；自测必须校验引用到唯一当前 fixture。真实切号证据要求独立确认切号前后两个不同的隔离账号上下文、生产者确认时刻和代际、晚到窗口与同期双端渲染。须用另行允许的真实受控账号/脱敏采集，合成 A/B 只验证逻辑，不能勾真实切号。历史坏帧需同次触发的脱敏原始响应结构、接收和解析分类、前后读数/代际/发布号及双端同期记录。资料不具备就分别记「真实切号未验」「历史根因未定位」。系统辅助功能与 Tab 导航按项目规则不执行，不进入剩余工作。 [现有宿主路径规则](../../../apps/macos/AgentDeckApp/AgentDeckApp.swift#L42-L61) · [既有专用桥参考](../../../scripts/macos_widget_acceptance.py#L122-L143)

版本收口的发布说明记录两项用户可见限制：

- 切号或注销后，WidgetKit 可能延迟返回、交付或重绘撤回前已封装的结果。系统暂留旧画面可能超过十分钟，直到系统重绘。十分钟约束应用的撤回和旧值授权期限。
- 若快照与撤回都写失败、Widget 仍能读取旧文件，降级期限内可能短暂显示旧值，最多到末次可信校验后十分钟，且受更短的业务期限限制。期限到达后进程拒绝新封装，既有画面仍待系统重绘。

## 实施任务的本机命令

以下在具备工程要求的 macOS/Xcode 环境执行。Swift test 只指向命中的测试套件。XCTest 函数沿用仓库已有的隔离构建与宿主方式，测试代码必须以独立目录注入快照存储及替身。仅清理本函数生成的目录或注册条目。

```bash
t7_swift() (
  set -euo pipefail
  t7_test_root=$(mktemp -d /private/tmp/agentdeck-macos-swift.XXXXXX)
  trap 'rm -rf "$t7_test_root"' EXIT
  mkdir -p "$t7_test_root/home"
  env HOME="$t7_test_root/home" CFFIXED_USER_HOME="$t7_test_root/home" \
    swift test --package-path apps/macos --scratch-path "$t7_test_root/swift" --filter "$1"
)
t7_xctest() (
  set -euo pipefail
  source scripts/macos-build-lock.sh
  t7_test_root=$(mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXX)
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
