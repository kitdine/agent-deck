---
status: historical
retired: 2026-12-19
created: 2026-12-10
updated: 2026-12-19
---

# macOS 小组件可读性与超大号布局

来源为 `ad-macos-widget-readability`。用户将字体、进度条和超大号布局选为 v0.10.0 的同一功能。现有五类卡片的小、中、大号均纳入可读性核对。额度超大号始终显示三端，额度编辑器只列真实客户端；中号保留全部窗口。超大号还须覆盖非额度用途，优先设计独立的客户端用量对比，并评估项目与会话活动、重置日程、模型构成和活动节律。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| ux/widget.md | [x] | [x] |
| architecture.md | [x] | [x] |
| tasks.md | [x] | [x] |

需求、架构与[最终界面](reviews/ux-widget.md)均已通过独立评审。原生实现以实际报告的窗口、可见窗口的读取时间、可信费用及公开配置为输入；系统卡面和编辑器原位升级原计划在隔离宿主上另验；VoiceOver 另验为历史计划，已被用户决定和项目规则取代，不再执行系统辅助功能验收。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `usage-readability` | [x] | [x] |
| 2. `quota-cards` | [x] | [x] |
| 3. `client-comparison` | [x] | [x] |
| 4. `isolated-widget-acceptance` | [x] | [x] |
| 5. `contract-closure` | [x] | [x] |

### 2026-12-17 实机结果与收口边界

2026-12-19 用户确认小组件已验收通过并要求关闭专题。本版以以下四项真机
观察及已交付的稳定规格为准。后文保留原验收计划供追溯，未执行或未证实的
细项不再作为本版关闭条件。

任务 4 的原位升级按用户决定以真实机器从 v0.9.0-rc.4 升至 v0.10.0-rc.1
（`c7a310e4`）的观察替代。用户在系统编辑器中确认额度卡 Client 下拉包含
Antigravity，Trust 中号和大号的计价说明正常，小组件未显示隐私内容，
客户端用量对比和超大号额度卡的排版正常。这些观察不代表[版本联合验收第 10 项](../../../topics/v0-10-0-contract/tasks.md#联合验收结果)整项通过。
下文原计划的三条旧版隔离升级路径均未执行，第四条隔离新卡升级路径也未证明。
未证明编辑器没有「无」选项，也未证明保存、退出写回、双语、重载和重启后的
对照回读；各尺寸量测或同代数值逐项核对亦未证明。用户确认的是卡面隐私，
扫描动态及持久化隐私检查未证明。动态字体未执行，系统辅助功能
（含 VoiceOver）与键盘导航按用户决定永久排除。

发布提交的 Go 同代与计价定向测试及 Swift CI 夹具补证见[版本联合验收第 3 项补证](../../../topics/v0-10-0-contract/tasks.md#第-3-项与小组件发布提交定向补证)。它们与上述四项用户真机观察分别记录；未留存同一次发布的三端同屏逐项读数，自动化不能替代该见证。

任务 5 已对照两份稳定规格，六种卡片的 17 个尺寸组合、文字与微量标记、
旧卡配置迁移、三端额度窗口、对比口径及数据时效已写入。实机所见的选项和
排版与已记录行为一致。[第 3 轮评审](reviews/contract-closure.md)及其 3/3 门禁
只覆盖预 RC 规格。最终处置见[任务 4 实机验收](reviews/isolated-widget-acceptance.md)
和[任务 5 规格复核](reviews/contract-closure.md)。五项任务均已完成，专题已关闭。

交付目标为六种小组件、17 个支持的种类与尺寸组合。实施依据为 [需求](requirements.md)、[架构](architecture.md)及[最终界面和标本](ux/widget.md)。先完成共用读数与轨道，再依次落地额度卡和客户端对比卡。各项可独立评审。

### usage-readability

**范围与所有权。** 在 `apps/macos/AgentDeckWidget/` 的 `WidgetViews.swift`、`WidgetDomain.swift`、`WidgetCopy.swift` 与 `Localizable.xcstrings` 中，改共用框头、页脚、字号、比例条和四种已有用量卡的 S/M/L 分支。保留现有 kind、配置、量纲、作用域和适用的辅助字号布局。已有模型、文案及图表组件优先复用。

| 种类 | 可判定的交付行为 |
| --- | --- |
| Magnitude | S 能读出金额与 token，M 可对照三个时段，L 显示统计与峰值。7/20/90 个走势桶在可见范围出现不完整费用时切换为 token；完整计价时用金额。坐标轴和朗读对应同一组桶。保留 S/L 原有会话范围行。 |
| Composition | S 识别首位模型，M 比较模型份额，L 可读互斥 token 分项和分端小计。堆叠段按扣除间距后的真实宽度绘制；正值不足一个物理像素时在对应分项增加提示。覆盖精确零、未知、微量、长模型名和单模型。 |
| Trust | M/L 从同一端 today 的已计价、未计价事件数判断覆盖。上游同写 `0.00` 时，0/0 显示 `—`，0/3 显示 `0%`。缺计价、0.04%、0.2% 及正常非零值有可区分的读数、填充与辅助名称。L 在没有服务商行时仍能读到已有覆盖和未计价摘要。 |
| Rhythm | S 读活跃天数和最忙线索，M 读周内逐小时的强弱，L 的 90 天日历按逐日 token 着色、标出峰值日期并朗读。验证无活动、只有一天活跃、真正并列，以及金额并列但 token 不同。 |

**验证。** 版式和本地化按 L1，Trust 的字段判定按 L2。使用 `WidgetPresentationTests`、`WidgetCopyTests`，以现有 `testChartsAndDerivedFactsReadTheProjectionSeries`、`testAccessibilityDescriptorsNameMetricsAndSummarizeCharts` 和 typed failure 用例为入口补上述断言。核对单端小号的种类名、中英文、缺数和部分状态。三种读数在单色下可辨，舍入为零的正值有可见提示与朗读，填充保留实际比例。原生几何和真实宿主见任务 4。

### quota-cards

**范围与所有权。** 在任务 1 的共用组件上实现 Quota S/M/L/XL。负责 `WidgetIntents.swift` 的额度参数、`AgentDeckWidgets.swift` 的额度注册、`WidgetTimeline.swift` 的额度时间线，以及 Domain、Views、Copy 和双语资源的额度分支。保留已有 kind、Intent、参数键和真实枚举值。其余卡片不消费额度配置。

- 小号显示最紧的一窗，其时间取自该窗。中、大号及 XL 都保留所示客户端的全部实报窗口、各自重置与状态。中号先分组重排，必要时缩字；大号各端块按内容分配高度。XL 恒有 Codex、Claude、Antigravity 三端，主副只定顺序，缺数、失效、过期或不可读均在对应端显示。有来源、标签和时长依据时才配对。保留 75% 与 90% 的额度警示，并用数字和填充长度支持单色识读。
- 以 Codex 主周窗和命名限额、Claude 共享窗及实报 Fable 周窗、Antigravity 两池四窗验收。中号四窗、登录关联未确认、归属未确认及过期同时可读。窗口数跟随实际发布。用一窗 5 分钟、另两窗 2 小时核对小号与多窗时间；分别覆盖逐窗缺时回退本端、两级都缺。过期身份/套餐与有效额度窗口分开处理，XL 的第三端也参与可见身份期限的时间线更新。
- 新卡默认 Codex/Claude。旧大号副槽公开实返空且历史不可辨时保留主端；打开不改、退出、重载、重启均不增加第二列。主动保存不同真实副端后才显示双端，相同端去重。显式保存值、宿主已物化的值、字面 `none` 和未知值分别验证。XL 空主端和空副端均按有效槽和固定次序补齐。中英文系统编辑器的主、副列表各提供三个真实客户端。

**验证。** 选择、渲染、时间及状态按 L2，AppIntents 元数据与已放置配置升级按 L3。扩展 `WidgetTimelineTests/testQuotaSlotsUseLegacyDefaultsAndPreserveEveryExplicitChoice`、`testLoginExpiresFromTheSameSnapshotAtEachVisibleLargeDeadline` 和 `WidgetPresentationTests/testQuotaFooterUsesOldestDisplayedObservationRatherThanFreshSnapshotTime`；覆盖所有实报窗口 key、两个对称的空槽、不可用与未知。运行额度文案测试与 `scripts/check-macos-widget-intents.sh <app-path>`。单测注入只证明取值后的处理；实际编辑器及原位迁移由任务 4 核实。

额度选项的持久断言归任务 2：核对两个枚举的可选值、顺序和中英文显示名都对应三个真实客户端。旧值的兼容表示与公开候选列表分开验。任务 2 先在现有 Intent 检查脚本中核对 App 和扩展构建出的 `extract.actionsdata` 的额度选项；任务 3 接续同一脚本，只增加新对比 Intent 的检查。元数据、Swift 枚举和系统编辑器各有自己的见证。

### client-comparison

**范围与所有权。** 新增独立的 `com.kitdine.agentdeck.widget.clientComparison`，仅声明普通 `.systemExtraLarge`，period 可选 today（默认）、7d 或 30d。此项拥有 `WidgetSnapshot.swift` 的窄 DTO 变更、`AgentDeckShared/WidgetSemanticProjection.swift` 的新增或受影响 kind 字段、宿主 `AgentDeckApp.swift` 显式 reload 列表；在任务 2 之后接手注册、Intent 元数据检查脚本、时间线、共用展示与本地化中的对比分支。复用 v1 生产端、共享文件与原子发布器。

- 单次读取同一发布，根据端、可用的数据族和唯一期间项取值，固定三端顺序，token 条共用可用端最大值为刻度。仓库夹具 `desktop/fixtures/v1/snapshot-complete.json` 提供不可用作用域占位，以及 Codex today 无估价、覆盖 100% 的输入。另设可用期间的真实零、缺期间、完整零金额及可信部分 3.25 美元的合成对照。金额、覆盖和序列独立降级。
- Widget 可选读取已发布的日界。按发布当地日期取今日小时桶或 7/30 日的日桶，显示可用峰值；覆盖缺序列、旧包、跨午夜、DST、等峰及全零。读取失败保留 kind 和期间。最大辅助字号下可将趋势图缩为峰值标签，三端及其状态仍然可见。新卡统计三个客户端的全部用量。
- 按每种卡实际消费字段核对 reload。具体端的 totals、期间、P/U、所用桶与日界的变化应更新对比卡；仅改模型、质量、会话摘要、订阅、`all` 等非消费输入时按架构核对其真正受影响的种类。额度第三端的变化可刷新 Quota。冷起覆盖六种，无可见变化、失败或被超越的发布不误报成功重载。时效以同一比较时刻比较；15 分钟进入 aging，超过 6 小时标过期，保留最后更新时间。

**验证。** DTO/展示按 L2，发布与刷新按 L3。覆盖 `WidgetPresentationTests`、`WidgetTimelineTests`、`AppGroupSnapshotStoreTests/testKindSemanticFieldsRouteToAffectedWidgets`、`testFirstPublicationReloadsEveryWidgetKindExactlyOnce`、`testSummaryChangeReloadsOnlyMagnitude`、`testPostCommitDurabilityFailureIsIndeterminateAndReloadsNothing` 及 `MenuBarChromeTests/testStandaloneReloadIncludesEveryWidgetKind`。在私有目录经真实 writer 和 reader 核对一次发布的输出；对每一类更动断言确切刷新集合、17 个支持组合和意外 family 的降级。构建时核对新 Intent 在宿主与扩展元数据中均可找到，执行 `make check-widget-sandbox`。

### isolated-widget-acceptance

**L3，依赖前三项的已评审候选。** 可提前准备合成窗口及升级夹具；实际注册、改尺寸、编辑和重新加载使用明确获准且可唯一识别的隔离身份。先用原生画布逐项量测，再在真实桌面和通知中心观察所放置的卡片。

1. **环境。** 固定候选及嵌入 CLI、隔离签名、bundle 与扩展标识、Group、来源和状态目录；跨历史版本原位更新时保持同一测试身份与安装位置。核对严格签名与 `scripts/check-macos-widget-registration.sh <app-path>` 的唯一登记。通知专用 `run-macos-acceptance-app.sh` 会剥掉扩展。使用保留扩展的隔离宿主和实际可读的专属 Group；若 Debug App 把文件写入测试 HOME，受控地向专属容器交接已验证的同一份字节，记录两端摘要、代际与刷新来源。刷新使用隔离候选自己的入口。
2. **可读性。** 桌面和通知中心分别添加、配置和呈现两种 XL，在原位置检查五个既有 kind 的 S/M/L。用相同输入、语言和尺寸与 v0.9.0 比较，现有尺寸的字号和条粗至少维持原值。记录实际内容框、原生字号和条粗、窗口 key 集合、首处裁切或遮挡。规定日常组合的信息文字达到 11 pt 设计目标，低于目标的条件遵循已审 UX。浅深色下填充对轨道、轨道对底色分别达到 3:1。在淡化、单色外观下核文字和比例。历史计划曾要求在系统增强对比度下核文字和比例，并以 VoiceOver 核对实际端序、数值、重置、时间和原因；系统辅助功能验收均按用户决定和项目永久规则不执行，不列为待办。最大辅助字号的注入证据另列。遇有来源依据且可复现的实际溢出，记录原始形状和渲染条件再回需求。
3. **原位升级。** 按[架构第 4 节](architecture.md)执行 v0.7.5 直接升级、经过 v0.9.0 不编辑和仅改主端再升级三条路径。各自保存升级前实际 S/M/L 画面、公开参数与相同快照。逐槽取证 v0.9.0 主、副能否保存空值。中英文分别观察新版编辑器是否只有三项、能否清空、初始选中态、打开退出不改、主动保存、重载及未编辑对照卡重启。XL 原位改尺寸能否保留实例另验。宿主已把值物化时记录实际回读；整个 Intent 读回失败和合成注入均不能证明旧卡真的返回空槽。
4. **同代数值。** 在私有状态固定时区、候选与输入，通过同一嵌入 CLI 的 `desktop snapshot --wire-version 1` 获取一次 envelope，核对送入发布器的这份数据、`generated_at`、Group 摘要，以及系统所见卡面对应的发布。分别核对三端的 token、金额状态、P/U、峰值和额度窗口，不用第二次独立采样替代同代见证。未观察到实际数值的组合记录为待验或失败。Magnitude 的本专题识读与会话树的根数、Unknown 和已有占位故障分别记录。

任务 4 的准备与收尾由同一执行者负责。历史标签和候选均从固定源码构建，各跳沿用同一专属 App/扩展 ID、App Group 和测试安装位置，构建号递增。禁止使用正式标识、正式容器、`/Applications/AgentDeck.app` 和发布安装包。验收前只读记录正式 App 及扩展的标识、位置和登记条目。有正式安装时核实扩展唯一登记在该 App 中，无正式安装时记录缺席。若基线异常，保留现场并暂停注册。本专题、会话树和计价各用不同隔离身份。同一台 Mac 一次只运行其中一项 WidgetKit 宿主验收，跨 macOS 账户也须串行。启动 App 或读取首次登记基线前，执行者须在版本主控的 `ad-v0-10-0-contract-assemble` 记录中确认本机、本轮时段已签发给自己。测试卡移除、注销清理和正式登记复查结束后由主控记录释放。中断或复查失败保留原轮占用，主控确认原执行者停止后指定一人接手原轮收尾，释放后才签发下一轮。

按[架构第 7 节](architecture.md)核对一端缺数而另两端正常的 XL。记录所见快照来自正常发布、启动恢复还是仅额度更新的合并，并按该次发布核对字节与卡面。完成整条原位升级序列后移除本轮新放置的测试卡，注销隔离 App 及其扩展，清理本次创建且已确认归属的 Group 夹具和临时安装。失败或中断时也应收尾，复查正式登记与基线相同、临时登记和卡片已移除，逐项记录结果；无法确认归属的既有卡片或数据保留并报告。

### contract-closure

**L0，依赖任务 4 的适用评审与门禁。** 将支持的六个 kind/17 个组合、字号与微量标记、额度编辑/旧卡迁移、三端窗口、客户端对比的口径和时效更新到 [CLI 设计](../../../specs/cli-design.md)与[使用说明](../../../specs/cli-manual.md)。核对实际配置操作、真实零与缺数、读取失败和部分估价。验证入口为 `bash scripts/check-topic-docs.sh macos-widget-readability`、`python3 scripts/check-docs.py`、`make check-whitespace` 及 `git diff --check`。版本联合验收使用届时实际组合候选，分别记录默认构建与计价注入构建。

RC 前，在任务 4 的适用自动化准则通过后，可先整理并评审已验证行为的文档。
任务表中的第 5 项记录完整收口状态。任务 4 的 RC 实机验收完成后，按实测复核
配置、迁移、同代读数和实际呈现，再更新第 5 项的完成状态。

## 调度与验证入口

任务 1、2、3 依次交接对 Widget Domain、Views、Copy、双语资源和共同测试的写入。各自独占的试验、DTO 和合成数据设计可并行准备；涉及 WidgetKit 宿主的注册和升级统一遵守任务 4 的整机互斥时段。会话树提供已有会话行和发布语义。计价产品实现按版本契约等待会话树合入 main；计价真正开始时，对 Trust、Timeline、共享原型、生成夹具和稳定文档重新核对文件交集，再串行整合相同文件。

**定向 XCTest。** 复用 [test-macos-app.sh](../../../../scripts/test-macos-app.sh) 的 Xcode 分支。完整脚本是回归入口；定向运行在同样的受锁测试流程中给 `xcodebuild test` 传入 `-only-testing:目标/测试类/方法` 和本次独有的 `-resultBundlePath`。例如 `AgentDeckWidgetTests/WidgetPresentationTests/testChartsAndDerivedFactsReadTheProjectionSeries`。执行契约如下。

1. 父 shell 加载 [macos-build-lock.sh](../../../../scripts/macos-build-lock.sh)，用 `lock_macos_build` 同时持有工作树 helper 锁及本轮产品根锁。在同一临界区内调用 [build-macos-app.sh](../../../../scripts/build-macos-app.sh)，按现有测试脚本传递锁根与文件描述符，同一产品根下复用本轮 DerivedData。Xcode 用 `macos_child` 启动，沿用私有 HOME、CFFIXED_USER_HOME、测试宿主环境及目标需要的 fixture/peers。
2. 构建前设置退出及信号收尾。成功、失败或中断均先回收本轮新产生的进程，再按绝对路径调用 [unregister-macos-bundles.sh](../../../../scripts/unregister-macos-bundles.sh) 注销本次 DerivedData 的 `Build/Products/Debug/AgentDeck.app`、同级 `AgentDeckWidget.appex` 和私有 XCTest 临时根里创建的包，复查后再释放双锁。清理仅针对本次所有的产物。
3. 从本次 xcresult 按目标、类、方法记录实际执行、成功、失败和跳过数。每个必验方法均须有自己的执行记录且结果为通过，整次命令须成功退出。零命中、方法被跳过或其他方法通过均不能补足该方法的证据。Widget 展示、时间线和文案类所在目标是 `AgentDeckWidgetTests`，`AppGroupSnapshotStoreTests` 是 `AgentDeckSharedTests`，`MenuBarChromeTests` 是 `AgentDeckAppTests`。

产品任务评审采用与其改动对应的定向检查，最终候选统一执行受影响的 macOS 回归；精确提交上适用的 CI 可以复用。SwiftPM 与网页标本各只证明其运行层，L4 发布预检由版本发布工作负责。
