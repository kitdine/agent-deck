---
status: active
topic: menubar-popover-simplification
subject: health-only-footer
---

# health-only-footer 任务评审

## Round 1 — 2026-12-20

### 📋 任务评审

AgentDeck v0.11.0 T5 `menubar-popover-simplification / health-only-footer`，2026-12-20。总分 **8/10**。

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **MPS-T3-R1-F1（P2，OPEN）— 长服务商名和凭据名在确认界面被截断时，回归仍通过。** `apps/macos/AgentDeckAppTests/ProviderSwitchPopoverTests.swift:262` 检查可访问性文本有全名、确认按钮可用，却未检查绘制出来的文本。只给 `ProviderSwitchPickerView.swift:487` 的 `valuePair` 和 `targetDetails` 加 `.lineLimit(1)` 后，XCTest 仍 1/1 通过。原生确认画面中，两处都变成单行省略，`provider-detail` 和 `Suffix` 消失。中性对照里候选行仍可省略，确认区两处完整换行，确认按钮在画面内。长无空格凭据名有现实输入路径，`internal/providermeta/metadata.go:21` 接受无长度上限的合规字符串并转为小写。建议用 420 pt 下的原生渲染断言保护确认及失败详情中的尾部标记和动作可达性，保留列表省略的对照。

#### 🟡 建议改进

- **MPS-T3-R1-F2（P3，OPEN）— 底栏告警点消失后，Health 回归仍通过。** `apps/macos/AgentDeckAppTests/ProviderSwitchPopoverTests.swift:519` 的 `assertHealthEntry` 校验标签和命中框。只把 `MenuBarSurfaceView.swift:1453` 的告警圆点设为透明后，告警用例仍 1/1 通过。原生主面板和已选中的 Health 详情都失去右下琥珀色点，标签、按压和选中背景仍在。中性对照用同一用量索引和价格目录过期告警夹具，两个画面均有点。建议在真实宿主的右下入口区域断言告警点可见，并用健康态作无点对照。

#### 🟢 设计符合性

- 普通、切换失败后返回以及 schema 降级主面板均去掉旧 Provider 摘要。底栏只留右下 Health、横向边界及原底色，左侧为空。旧摘要的竖线和悬停全文已移除。顶部 Provider 仍打开同窗 picker，picker 提供当前路由和连接方式。
- 四组中英浅深色的原生主面板附件均已目视核对。原生 Health 命中框为 33 × 38 pt，实测贴右与贴底，按钮内以矩形作为命中范围。原型是 34 CSS px 宽、38 CSS px 高，原型旧基线也为 34 CSS px。两端均延续各自的按钮尺寸和位置。与中文深色主面板及英文浅色 Health 标本对照，原生有同样的单入口结构、横线、底栏告警点及选中背景。
- 通过真实隔离 popover 的 Health 按钮打开同窗详情并返回。普通健康态右下无点，告警对照图为琥珀色，schema 诊断附件为红色。schema 提示可打开详情，夹具显示数据库 99、本应用支持 41 及升级建议。常规 Health 恢复文案与动作另由 `MenuBarChromeTests` 的定向用例覆盖。
- 对生产消费者检索和 JSON 逐键比对确认，删除 `providerRoutesText`、`footer`、`FooterModel`、`SwitchClientSection`、`SwitchOptionRow`、`SwitchTargetChoice` 及目标标签拼装后无遗留生产引用。字符串表只删 `Providers`、`Unavailable · app is older`、`Switch in progress`，其余键和值无差量。`Provider unavailable` 的英文、简中条目原样保留，生产消费者改用 `DesktopCopy.pickerProviderUnavailable`。
- 10 个候选文件均在任务 3 所有权内。刷新派发与权限、版本原生联合验收、Widget、CLI、快照 wire 及原型均无候选差量。

#### 断言迁移核对

| 原保护 | 迁移后的保护与判断 |
| --- | --- |
| 选中目标只开确认和成功后读回 | `SwitchFlowTests` 从 picker 选实际目标，断言确认前零传输、同一服务商和凭据及连接方式、正好一次替代刷新，读回后当前路由为 `aigocode`。`testPendingReopenAndAcceptedReadbackKeepExactClaudeTarget` 在传输及读回途中仍看到旧 Claude 路由，读回后返回 Health 再重开 picker 确认新路由，并检查原客户端、面板和期间。 |
| 已类型化失败与不确定结果保留可信状态 | `testTypedFailureLeavesPresentedStateUnchangedAndShowsTheCodeOnly` 断言错误码与 `official`，原生 `testTypedFailureRetryAndFailedReadbackKeepTrustedRoute` 检查失败及读回失败的可信旧路由、上次读取标记和返回时摘要缺席。丢路由变异同时击中两层断言。不确定结果仍有独立状态及读回用例。 |
| 切换中每项不可操作 | `testEveryOtherOptionIsBlockedWhileASwitchIsInFlight` 检查不能浏览和选择、不能换客户端、仍显示在途文案，并逐一尝试实际就绪项。放开选项守卫会留下在途确认目标，断言立即失败。旧摘要专用的阻塞文案随投影移除。 |
| 无候选时仍有当前路由 | `testCurrentRoutesRemainVisibleWhenNoCandidatesAreOffered` 检查顶部入口可用、从真实 picker 投影读得 `official`、候选组为空。 |
| 分组、当前项和多目标 | `MenuBarViewModelTests` 验证隔离客户端、当前路由不出现在候选组、唯一就绪项可直达、阻塞项保留原因，多目标无直接选项且展开顺序和完整目标一致。原生 `testWarningHealthAndMultipleTargetsSurvivePickerReturn` 展开同一服务商并看到 wrapper/direct 两项，返回 Health 状态保留。 |
| schema 回退 | 视图模型断言迁到独立提示、空当前路由及选择禁用，原生矩阵迁到同窗 Health 原因、升级建议、菜单栏标记、双语及旧摘要缺席。矩阵还分别验证确认和重试在正常状态启用、回退后禁用，且传输记录不变。该矩阵的候选原命令在本轮路径限制下跳过，替代路径仅作诊断，见下文。 |

#### 验证命令与结果

- 独立冷上下文 Worker，T3 Code 的 Codex harness，实际模型 `gpt-6.2-sol`，档位 `high`。macOS 26.7.4、Xcode 26.4。按任务 3 与 Project Rules 做源码审阅、原生行为与渲染检查及逐项变异。候选 HEAD 为 `8297de88b7a1eb23d418be4d2ac476503ba74ba6`。入口与结束用 `git diff HEAD -- apps | git hash-object --stdin` 均得到 `a13e74c621c0fa5194fe61cfff4459ed1fbd9e55`，10 文件、+276/−251。候选工作树只读，`git diff --check HEAD -- apps` 通过。
- 复制候选到独有的 `/private/tmp/agentdeck-macos-xctest.*`。用 `AGENTDECK_MACOS_BUILD_DIR="$review_root/build" AGENTDECK_APP_CONFIGURATION=Debug bash scripts/build-macos-app.sh` 前置构建，退出 0。XCTest 使用 `xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck -configuration Debug -destination 'platform=macOS'`、上述根内的 `-derivedDataPath` 与独立 `-resultBundlePath`，使用 `-parallel-testing-enabled NO CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY=`。进程 HOME 与夹具 HOME 分开，宿主启动前注入 `TEST_RUNNER_AGENTDECK_TEST_HOME`。复用同一构建产物的单节点选择用 `test-without-building`。以 `xcrun xcresulttool get test-results summary` 读取数量。
- 五类 `-only-testing:AgentDeckAppTests/<类>` 通过 **239**、失败 **0**、跳过 **0**。分别为 `ProviderSwitchPopoverTests` 9、`SwitchFlowTests` 7、`MenuBarViewModelTests` 92、`MenuBarChromeTests` 113、`DesktopCopyTests` 18，活跃 popover 用例通过。系统辅助功能和 Tab 导航未执行。
- `SchemaSignalAcceptanceTests/testSchemaSignalMatrixEntryIsExplicitAndIsolated` 通过 **1**。`TEST_RUNNER_AGENTDECK_TEST_SCHEMA_ACCEPTANCE=1` 下单选 `SchemaSignalAcceptanceTests/testSchemaSignalNativeMatrix`，候选的 xcresult 显示 **0 通过、1 跳过**。原因是测试入口要求 `/private/tmp/agentdeck-menubar-acceptance.*`，本轮硬约束仅允许 `/private/tmp/agentdeck-macos-xctest.*`。在临时副本仅扩展测试入口接受本轮已隔离路径，保持启动前 opt-in、真实夹具与断言后，矩阵诊断对照 **1 通过、0 跳过**。这项对照及下表的 schema 变异均不充抵原路径验收。
- `npm --prefix prototype run --offline build:single` 成功。`node prototype/tools/menubar-specimens.mjs --t5 --check --only '^t5-(?!health-en-light$)'` 检查 6 例，5 例匹配，`t5-agy-zh-light` 在批量中报 PNG 字节差异。用同一构建单独出图，`cmp` 与入库图逐字节相同。`--t5 --check --only '^t5-health-en-light$'` 单独通过 1 例。目视核对来自 xcresult 的候选主面板附件及诊断的正常、告警、已选中和 schema 降级原生画面。

#### 独立变异

一次构建临时副本，用宿主环境开关逐项启用单个行为差量，每轮用同一 `xcodebuild … test-without-building -only-testing:AgentDeckAppTests/<用例>` 定向执行。中性对照 5/5 通过，schema 路径诊断对照另 1/1 通过。

| 变异 | 定向用例和观察 | 结果 |
| --- | --- | --- |
| 恢复左侧带旧 identifier 的 Provider 摘要 | `testProductionLayoutAndRouteLabelsAt420AcrossLanguagesAndAppearances`，四组合的摘要缺席和可信名称不泄漏断言失败。 | 击杀，1 失败 |
| Health 从右移到左 | 同一用例。右边界实测 46 pt，面板右边界 433 pt，超过 1 pt 容差。 | 击杀，1 失败 |
| 隐藏 Health 注意圆点 | `testWarningHealthAndMultipleTargetsSurvivePickerReturn`。主面板与 Health 详情的右下告警点在原生渲染中均消失。 | 存活，1 通过，F2 |
| 确认区的服务商名和凭据名限制为单行 | `testLongProviderAndCredentialRemainReadableWithoutFooterSummary`。原生画面中两名均截断，可访问性仍读得全名。 | 存活，1 通过，F1 |
| 在途时放开目标选择 | `testEveryOtherOptionIsBlockedWhileASwitchIsInFlight`，`pendingConfirmation` 错误留下 `codex/aigocode/work/wrapper`。 | 击杀，1 失败 |
| 类型化失败时清空当前路由 | `testTypedFailureLeavesPresentedStateUnchangedAndShowsTheCodeOnly` 读到 nil，`testTypedFailureRetryAndFailedReadbackKeepTrustedRoute` 也失去可信路由。 | 击杀，2 失败 |
| schema 回退时强制启用确认按钮 | `testSchemaSignalNativeMatrix`，中英两轮的 `XCTAssertFalse(buttonEnabled(confirm))` 失败。 | 击杀，1 失败 |
| schema 回退时强制启用重试按钮 | `testSchemaSignalNativeMatrix`，中英两轮的 `XCTAssertFalse(buttonEnabled(retry))` 失败。 | 击杀，1 失败 |

8 个独立变异，6 个被运行时断言击杀、2 个存活。变异合计执行 9 个 XCTest 用例，7 失败、2 通过、0 跳过。实现方首批「17 条相关用例中 11 条失败」缺少逐变异的用例映射，单凭这个汇总无法判定原批次哪些变异存活。本轮分别启用并查看原生渲染，独立证实 F1、F2 的漏测。

#### 📝 总结

候选底栏及 picker 的职责符合设计，迁移保护了切换读回、失败保留可信路由、在途阻止、无候选和分组多目标。两个可见回归仍能通过现有测试，任务 3 首轮评审为 FAIL。

## Round 2 — 2026-12-20

### 📋 任务复评

AgentDeck v0.11.0 T5 `menubar-popover-simplification / health-only-footer` 第二轮独立复评，2026-12-20。总分 **10/10**。

Verdict: PASS

Completion gate: VERIFIED

#### 评审方法与执行者

- 冷上下文、只读的独立评审 Worker。T3 Code 中的 Claude Code harness，实际模型 `claude-opus-5-5`（Opus 5.5），档位 `high`。macOS 26.7.4、Xcode 26.4。系统辅助功能（VoiceOver 等）与 Tab 键盘导航按项目规则未开启、未驱动、未列入验收。
- 先通读 AGENTS.md、tasks.md 任务 3、上轮 Round 1 记录，再审阅候选测试差量与生产差量，按任务 3 原命令实跑，最后在工作树之外的独立副本中做环境开关变异与外观/语言稳健性探针。
- 候选：HEAD `8297de88`，分支 `t3/menubar-popover-simplification`，`apps/` 下 10 个未提交文件，+340/−251。入口与结束时 `git diff HEAD -- apps | git hash-object --stdin` 均为 `afedb3b5976ed575aa876a5593c76bd2846457a4`，与派发指纹一致。`git diff --check HEAD -- apps` 通过。工作树全程未写入。
- 本轮差量范围：10 个文件中只有 `ProviderSwitchPopoverTests.swift` 的修改时间晚于 Round 1 记录写入时间，其余 9 个文件早于该记录，与「本轮只改测试」一致。

#### 上轮发现处置

- **MPS-T3-R1-F1（P2）— CLOSED。** `testLongProviderAndCredentialRemainReadableWithoutFooterSummary`（`apps/macos/AgentDeckAppTests/ProviderSwitchPopoverTests.swift:262`）现在在真实注入宿主的确认页和失败详情页分别调用 `assertWrappedTarget`（同文件 `:561`）。该断言按可访问性帧裁取 `cacheDisplay` 渲染位图，逐行统计文字墨迹带：标题加服务商至少 3 带，凭据详情至少 2 带，并要求操作按钮帧非空、位于面板内且可用。独立变异中，只把 `valuePair` 的值文本设为 `.lineLimit(1)` 时，`:587` 报 `("2") is less than ("3") - heading and provider does not wrap`，用例失败。只把 `targetDetails` 设为 `.lineLimit(1)` 时报 `("1") is less than ("2") - credential does not wrap`，用例失败。两项在默认环境以及 `zh-Hans`/深色下都被击杀，均为运行时断言失败，不是编译失败。
- **MPS-T3-R1-F2（P3）— CLOSED。** `assertHealthEntry`（`:523`）在原生 Health 按钮右上 6×6 pt 圆点区域采样告警色覆盖率：告警态要求 `> 0.4`，健康态要求恰为 `0`。告警用例 `testWarningHealthAndMultipleTargetsSurvivePickerReturn` 在主面板和已选中的 Health 详情各断言一次，schema 矩阵用例也在红色 schema 告警下断言。圆点透明（`.opacity(0)`）与圆点移除两种变异都在 `:548` 报 `("0.0") is not greater than ("0.4") - Missing Health attention dot`，被击杀；zh-Hans/深色下透明变异同样被击杀。反向变异在健康态画一个橙色圆点，`testProductionLayoutAndRouteLabelsAt420AcrossLanguagesAndAppearances` 在四组中英浅深色的主面板及选中详情中全部报 `("0.8333333333333334") is not equal to ("0.0")`，证明健康态断言能识别多出的圆点。未变异对照在四组外观语言组合下健康态均为 0，没有误报。
- **上轮附带指出的矩阵跳过问题 — 已解决。** 按 tasks.md 原命令 `T5_SCHEMA_MATRIX=1 t5_xctest AgentDeckAppTests/SchemaSignalAcceptanceTests/testSchemaSignalNativeMatrix` 实跑。函数自动取 `/private/tmp/agentdeck-menubar-acceptance.*` 根，在宿主启动前注入 `TEST_RUNNER_AGENTDECK_TEST_HOME` 与 `TEST_RUNNER_AGENTDECK_TEST_SCHEMA_ACCEPTANCE=1`。xcresult 汇总为 1 项、1 通过、0 失败、0 跳过，测试节点 `SchemaSignalAcceptanceTests/testSchemaSignalNativeMatrix()` 通过，用时 13.4 s，确实执行而非跳过。报告目录已迁到隔离 HOME 下的 `schema-acceptance` 子目录。

#### 新断言的稳健性

- **阈值有余量，且对应语义边界。** 文字带断言比较的是「行数」：变异后服务商为 2 带（下限 3），凭据为 1 带（下限 2），差值正好是单行与换行的区别，不是为当前像素调出的数值。墨迹判定用绿色通道行内对比度 `> 0.15`，浅色与深色主题下都成立。圆点覆盖率阈值 0.4，实测满圆点约 0.83，余量约一倍；健康态要求 0，四组组合与选中背景下实测均为 0。
- **不依赖语言或外观。** 未变异对照在默认环境、`en`/浅色、`en`/深色、`zh-Hans`/浅色、`zh-Hans`/深色下通过（负载正常时），三类变异在 `zh-Hans`/深色下仍被击杀。
- **重复结果一致。** 默认环境下，新增两条用例在原命令重跑和两次独立对照中共通过 3 次；`testProductionLayout…` 在原命令重跑及对照中通过 2 次。
- **观察，不列为发现。** 机器被其他 Worker 的并行编译压到 load average 300–650 时，`testLongProvider…` 在 `zh-Hans`/深色下未变异失败 3/5 次。失败点为 `:281` 等待失败文案的 3 s 时限，失败时可访问性树只剩主面板。负载降到约 110–135 后，与工作树逐字节相同的测试文件在同一组合下 4/4 通过，另有 7 次带诊断输出的运行全部通过。默认环境下该用例未出现失败。同一高负载期间，候选未改动的旧用例 `testIndeterminateResultSurvivesMatchingReadbackAndReopen` 也在 3 s 等待处失败过一次（见下）。两者均归因于环境负载下的固定时限，属于测试套件既有的等待约定，在正常负载下不能复现，不作为本候选的发现。

#### 任务 3 符合性与边界

- 生产差量与 Round 1 审阅时相同：底栏改为只有右下 Health 入口（`HealthFooterView`），保留横线、底色与告警点；删除 `provider-picker.summary`、`providerRoutesText` 及相关投影；`Providers`、`Unavailable · app is older`、`Switch in progress` 三个文案键已删除。`Provider unavailable` 改由 `DesktopCopy.pickerProviderUnavailable` 消费。检索 `schemaSignalFooter|footerProviders|footerProviderUnavailable|switchOptionBlocked|providerRoutesText|FooterModel|SwitchOptionRow|SwitchTargetChoice|SwitchClientSection|model.footer` 在 `apps/` 下无生产引用，唯一命中是 `assertNoSummary` 中的反向断言。
- 测试迁移满足任务 3 条款：普通、失败返回、schema 降级主面板都断言摘要缺席；picker 当前路由与返回上下文有保护；schema 矩阵迁为真实 popover 内可见、可打开 Health 的提示，并断言可读原因与升级建议、Provider 确认和重试在降级时禁用且传输记录不变、摘要缺席，同时保留菜单栏标记与本地化断言。
- `Fixture` 由 `private` 改为模块内可见，供同属任务 3 所有权的 `MenuBarChromeTests.swift` 中的 schema 矩阵复用，没有越界。
- 未见任务 4（刷新入口、注入 transport 的显式刷新授权）或任务 5（原生联合验收、稳定规格收口）的差量。任务 2 的 420 pt 宿主与旧 280 输入用例 `testFixedWidthOnOpenAndReopenPreservesPreferencesWithAndWithoutLegacy280` 在原命令中通过，没有回退任务 1、2 已交付的行为。

#### 所跑命令与结果

全部在工作树之外的独立副本 `/private/tmp/agentdeck-macos-xctest.*` 中执行。构建与 XCTest 使用隔离 DerivedData 和隔离测试 HOME，取消 `AGENTDECK_ALLOW_DEBUG_REAL_STATE`，关闭签名。测试宿主取自 DerivedData，未触达真实 `~/.agentdeck`、真实 App Group、已安装 App 或已注册 Helper。xcresult 数量由 `xcrun xcresulttool get test-results summary` 读取。

| 命令 | 结果 |
| --- | --- |
| `AGENTDECK_APP_CONFIGURATION=Debug bash scripts/build-macos-app.sh`（前置构建） | 退出 0 |
| `t5_xctest` 五类（`ProviderSwitchPopoverTests SwitchFlowTests MenuBarViewModelTests MenuBarChromeTests DesktopCopyTests`），首次 | 239 项：238 通过、1 失败、0 跳过。失败项为未改动的 `testIndeterminateResultSurvivesMatchingReadbackAndReopen`（`:156` 的 3 s 等待超时），排在任何新增用例之前，当时本评审的变异副本正在并行编译。该用例随后单独执行 3/3 通过。此次不作为证据。 |
| `t5_xctest` 五类，无本评审并行负载时重跑（证据） | **239 项：239 通过、0 失败、0 跳过**（9 / 7 / 92 / 113 / 18），xcodebuild 退出 0 |
| `t5_xctest AgentDeckAppTests/SchemaSignalAcceptanceTests/testSchemaSignalMatrixEntryIsExplicitAndIsolated` | **1 项：1 通过、0 失败、0 跳过** |
| `T5_SCHEMA_MATRIX=1 t5_xctest AgentDeckAppTests/SchemaSignalAcceptanceTests/testSchemaSignalNativeMatrix` | **1 项：1 通过、0 失败、0 跳过**，方法名在 xcresult 中存在，不是跳过 |

#### 独立变异

在第二个独立副本中给生产代码加入只在 `AD_MUT` 环境开关为对应值时生效的变异，开关未设置时行为与候选一致。一次 `build-for-testing` 后用 `test-without-building` 定向执行，宿主环境经 `TEST_RUNNER_` 传入，每轮使用新的隔离 HOME。

| 变异 | 定向用例与观察 | 结果 |
| --- | --- | --- |
| 对照（无变异），默认环境 ×2 | `testLongProvider…`、`testWarningHealth…`、`testProductionLayout…` | 3/3、2/2 通过 |
| 服务商值文本 `.lineLimit(1)` | `testLongProvider…`，`:587` 文字带 2 < 3 | 击杀，1 失败 |
| 凭据详情 `.lineLimit(1)` | `testLongProvider…`，`:587` 文字带 1 < 2 | 击杀，1 失败 |
| 告警点透明 | `testWarningHealth…`，`:548` 覆盖率 0.0 ≤ 0.4 | 击杀，1 失败 |
| 告警点移除 | `testWarningHealth…`，`:548` 覆盖率 0.0 ≤ 0.4 | 击杀，1 失败 |
| 健康态多画橙点 | `testProductionLayout…`，`:549` 四组组合均为 0.833 ≠ 0 | 击杀，1 失败 |
| 服务商单行 / 凭据单行 / 告警点透明，`zh-Hans` 深色 | 同上三处断言 | 各击杀，3 失败 |
| 对照，`zh-Hans`/`en` × 浅色/深色 | `testLongProvider…`、`testWarningHealth…` | 正常负载下全部通过（高负载期间见上文观察） |

9 个变异运行全部被运行时断言击杀，0 存活，无编译失败。

#### 新发现

无。

#### 📝 总结

两项上轮发现均已关闭：确认页与失败详情的长服务商名、长凭据名单行截断，以及 Health 告警点隐藏，现在都会被基于真实渲染位图的断言捕获，健康态没有误报。原命令下 schema 矩阵确实执行并通过。候选仍满足任务 3 的范围与验收条款，没有越界或回退。任务 3 第二轮复评为 PASS；证据门禁由主控按 CEv1 流程另行处理。
