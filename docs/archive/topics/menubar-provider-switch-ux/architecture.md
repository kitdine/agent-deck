---
status: historical
created: 2026-12-03
updated: 2026-12-03
retired: 2026-12-09
---

# 菜单栏 Provider 切换 · 实现设计

[需求](requirements.md)确定范围，[菜单栏设计](ux/menubar.md)记录获选稿和交互。源码对照取自工位 HEAD 及本地 remote-tracking `origin/main` 的 `fdca44bdacd311825845ab1056a6defd233dce29`。本地 `main` 为 `abd5cb3260289200c6529a9bdf3fa9ffcfdd057f`，下列 App 与共享原型接入文件在两者上内容一致。

## 字段与权限

| 内容 | 当前来源 | 实现约束 |
| --- | --- | --- |
| 可信路由 | `MenuBarViewModel.snapshot` 读 `presentation.snapshot?.data`；`DesktopProviderRouteV1` 提供 `client`、`provider`、`viaWrapper`、`selectedAt` | 切换页与概览摘要读同一已接纳快照。当前凭据未知；展示 Provider 与接入方式。无该客户端 route 时显示不可用提示。 |
| 候选与凭据 | `snapshot.provider.candidates[].options[]` 的 `client`、`provider`、`credential`、`viaWrapper`、`ready`、`reasonCode`；凭据清单记录名称和绑定 | 只按选项中的凭据名称搜索及展示。候选级 `ready`、凭据清单以及渲染标签均不能授予选项资格。 |
| 候选资格与原因 | `MenuBarViewModel.footer` 的客户端和当前组保护，`reasonCopy`。Go `providerCandidateOptions` / `providerOptionReason` 生成逐选项资格 | 新模型按同一资格投影完整选项，保留禁用及原因。当前组只作固定摘要。现有 `FooterModel` 中的可用目标和首条原因由同一投影提供。schema 只读及进行中阻塞由宿主施加，不改快照中的 `ready`。 |
| 确认与执行对象 | `DesktopProviderSwitchOptionV1.id` / `ProviderSwitchTarget` 以客户端、Provider、可选凭据和接入方式标识；`pendingConfirmation` 储存已选值 | 直接传所选 `ProviderSwitchTarget(option)`，文本、过滤、客户端切换或重排不重建 ID。重试仅用控制器保存的目标。 |
| 异步与读回 | `SwitchController.state.target`、`SwitchPresentation.blocksSurface` 与刷新协调器；`publishSuccess` 接纳有效代际快照，`publishFailure` 保留原快照 | 呈现状态与读回各自独立。成功不能填充当前路由；刷新失败以既有失败通知和「上次读取」呈现旧值。待确认即使读回了相同的 Provider 和接入方式，也不能由此确定凭据或宣布成功。 |

字段位置见 [DesktopWire.swift](../../../../apps/macos/AgentDeckShared/DesktopWire.swift#L338-L433)、[MenuBarViewModel.swift](../../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift#L1494-L1606)、[desktop.go](../../../../internal/desktop/desktop.go#L559-L613) 和 [刷新协调器](../../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L3294-L3309)。

写入沿用 `confirmSwitch` → `SwitchController.start` → `ProviderSwitching` → `EmbeddedHelperRunner.switchProvider`。helper 继续传递 `--quiet --format json provider use <name> --client <client> [--credential <name>] [--via] --no-shell-setup`。CLI 继续验证 Provider、凭据、客户端绑定和配置写入权限，沿用现有锁、备份和错误分类。选择页不接触凭据秘密，不自行写配置。 [现有命令构造](../../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L1164-L1198) · [稳定 CLI 规格](../../../specs/cli-design.md#provider-and-credential-management)

`SwitchControllerState` 保持 `idle`、`inFlight`、`succeeded`、`failed`、`indeterminate` 五态。确认是 `idle` 加 `pendingConfirmation` 的视图状态。只有 `idle` 可开始新切换，只有失败和待确认可重试。关闭 popover 不取消已启动的写入，重开根据控制器状态恢复切换页及该操作的客户端。进行中复用 `blocksSurface` 对原有和新加操作的全局阻塞。失败与待确认留在切换页，关闭结果后恢复返回和客户端选择。成功与待确认各请求一次 `.providerSwitch` 替换刷新，复用既有协调、跟随轮次与退避豁免。成功态沿用替换刷新返回或 10 秒的清除条件。确认提交 `pendingConfirmation` 中保存的原目标，helper 和 CLI 执行现有的最终资格和权限检查。 [现有控制器与触发器](../../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L2414-L2540) · [宿主动作](../../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift#L1805-L1822)

## 原生接入

| 路径与位置 | 接入 |
| --- | --- |
| 新 `apps/macos/AgentDeckApp/ProviderSwitchPickerModel.swift`、`ProviderSwitchPickerView.swift` | 先做只读投影、搜索分组和选择页布局。投影接收已发布的路由/选项及状态，视图接收明确输入与选择、返回、确认、取消、重试、关闭回调。搜索、展开、滚动与短暂焦点留在切换器视图状态。 |
| `MenuBarViewModel.swift` 的 `footer`、`switchPresentation` 与动作段 | 以现有 `snapshot`、`hasSchemaSignal`、`reasonCopy` 和 `switchController.state` 接投影；从资格模型取目标，设置 `pendingConfirmation` 后调用现有动作。保留 `FooterModel` 与原分组用例可观察的资格语义，避免在两处独立判定。读回提示取现有刷新状态。 |
| `MenuBarSurfaceView.swift` 的 `body`、`header`、`dataSurface`、`FooterView` | 在顶栏品牌与刷新区域接入按钮，用切换页替换正文；保留用量页局部状态。页脚只留路由摘要和 Health。移除旧页脚子弹层及用量页确认卡接入，同步迁移仍引用旧视图的渲染执行点。复用现有尺寸和宿主。 |
| `DesktopCopy.swift`、`Localizable.xcstrings` | 加入 UX 新文案和现有 `allKeys` 清单。先复用资格原因、类型化失败和动作文案。 |
| 新 `apps/macos/AgentDeckAppTests/ProviderSwitchPickerTests.swift`、`ProviderSwitchRenderingTests.swift`、`ProviderSwitchPopoverTests.swift` | 先以合成选项及 `WireFixture` 做模型与离屏渲染。接入后，Popover 用例以 `makeModel(host:transport:)` 注入现有测试传输，将模型交给实际 `MenuBarItemController` 走生产宿主的打开、关闭与重开。 |

`MenuBarViewModel.snapshot`、`hasSchemaSignal`、`reasonCopy`、`MenuBarGeometry` 与 `t` 在 App target 内可访问。`targetChoiceLabel`、`MenuBarSurfaceView.header` 和 `dataSurface` 为文件内私有实现，独立文件使用完整目标字段和本地化组装，入口及正文切换由现有文件接入。当前 `MenuBarChromeTests` 直接离屏渲染 `ProviderMenuView` 两级。若移除该类型，同次接入须迁移对应断言至新选择视图。 [视图入口](../../../../apps/macos/AgentDeckApp/MenuBarSurfaceView.swift#L203-L352) · [旧渲染测试](../../../../apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift#L1127)

Xcode 项目使用显式文件引用与 Sources phase。独立组件在任务 1 中与新模型及渲染测试
一起登记 `PBXFileReference`、`PBXBuildFile`、对应 group 和 App / AppTests
的 `PBXSourcesBuildPhase`。先通过现有 scheme 证明新文件能编译并运行定向用例。
任务 2 接入真实视图后登记 Popover 测试。 [项目 App 与 AppTests Sources](../../../../apps/macos/AgentDeck.xcodeproj/project.pbxproj#L623-L705)

## 共享原型接入

- `prototype/src/Popover.jsx` 现有 `ProviderMenu` / `ConfirmDialog`、`providerMenu` / `pending`、`choose` 和窗口键处理，以及头部、页脚和末尾 toast 是接入点。入口和正文交给独立组件，既有刷新、健康、用量状态仍由 `Popover` 持有。仅切换页消费搜索和 Esc 键；原型只模拟切换。
- 获选稿由新的 `ProviderSwitchPicker.jsx` 与 `providerSwitchPicker.css` 接入。
  投影和搜索从组件复用 `providerSwitchPicker.js`，定向调用同一逻辑跑
  `node --test prototype/src/providerSwitchPicker.test.js`。切换器样式局部导入。
- `Popover` 现有摘要从 `quota(quotaVariant).routes ?? PROVIDER.routes` 派生。将模拟路由状态提升到可共享的位置，保持概览与切换页一致，同时保留额度样例自己的归因输入。用 `data.js` 的 `PROVIDER` 合成数据扩充长名、缺失、混合目标；`i18n.js` 补中英检索和反馈文案。
- `App.jsx` 负责传递场景参数给 `Popover`，`menubarCases.js` 定义条件及查询串，`tools/menubar-specimens.mjs` 重放条件并输出 PNG。确定性进行中与终态由场景注入。原生离屏测试可用 `WireFixture` 构造等价快照，也可为 `MenuBarCaseRendering.swift` 提供同一条件下的 wire JSON。截图工具本身不输出 wire JSON。把标本加到共享原型 README 的裁决表。 [Popover.jsx](../../../../prototype/src/Popover.jsx#L1542) · [原型标本入口](../../../../prototype/README.md#菜单栏条件总览v080-菜单栏改版) · [Swift wire 读入](../../../../apps/macos/AgentDeckAppTests/MenuBarCaseRendering.swift#L39)

## 与获选稿的差异

| 对照点 | 本稿处理 |
| --- | --- |
| 演示默认开启且预选 `official` | 该起始状态用于展示布局。真实打开先聚焦搜索，等待用户选择。共享的静态确认标本可预置选中。 |
| 演示排除当前完整 tuple，可能保留同名的其它目标 | Go 用完整 tuple 生成 `already_selected`。当前 App 按 Provider 名保护当前组，route 字段也缺少凭据。本专题沿用 App 的整组资格。 |
| 演示可匹配模式、原因及「主路由」等合成别名 | 产品匹配 Provider 和凭据显示名；选项文本用现有字段。wire 没有路由别名字段。 |
| 演示确认后立即更新当前使用，只画成功 | 共享原型可以复现模拟即时更新，也要提供可控读回的各终态。原生以接纳快照更新，依据真实结果显示进度、失败和待确认。 |
| 演示窄宽隐藏新鲜度，没有真实的刷新、Health 和键盘宿主 | 真实界面保留这些入口及刷新失败。280 pt 可收起顶栏新鲜度文字；保留可访问的刷新状态和动作。焦点、按键优先级及滚动需真实 NSPopover 验收。 |

## 并行接入与验证

`feature/antigravity-support` 截至 `8a61cea5` 的分支差异包括 `MenuBarSurfaceView.swift`、
`MenuBarViewModel.swift`、`DesktopCopy.swift`、`Localizable.xcstrings`、
`AppTestFixtures.swift`、`DesktopCopyTests.swift`、`MenuBarChromeTests.swift`，
以及 `prototype/src/{App.jsx,Popover.jsx,data.js,i18n.js,styles.css}` 和原型 README。
该提交的 diff 中，Xcode 工程文件无改动。任务 1 开工前复核工程登记文件的当前归属。
`main` 已提供 `ProviderSwitching`、`SwitchController`、切换目标 wire 和 `.providerSwitch` 回读。
任务 2 从最新 `origin/main` 先接入并按本主题独立验收。
两条分支仍共用部分 App 和原型文件。后合入的分支更新基线时，复核头部、Esc、刷新、场景传递、夹具和文案键。

实现后的定向 XCTest 经 `AgentDeck.xcodeproj` / `AgentDeck` scheme，按 [test-macos-app.sh](../../../../scripts/test-macos-app.sh#L72-L99) 的临时 HOME、`AGENTDECK_TEST_HOME` 和 `TEST_RUNNER_AGENTDECK_TEST_HOME` 隔离。App 目标用 `xcodebuild test -only-testing:AgentDeckAppTests/<Class>`，检查新模型与布局类、`SwitchFlowTests`、`MenuBarViewModelTests` 的两项 Provider 分组用例、`DesktopCopyTests` 的双语及键唯一性和迁移后的 `MenuBarChromeTests.testApprovedDarkPopoverAndSettingsRenderingsAreAttached`。真实 Popover 结果覆盖用 `makeModel(host:transport:)` 组装已有协调器及可控传输，再按 `MenuBarChromeTests` 的可见锚点打开生产 `MenuBarItemController`。刷新协调专项用 `xcodebuild test -only-testing:AgentDeckSharedTests/DesktopRefreshCoordinatorTests/testProviderSwitchDuringFullRefreshCreatesExactlyOneFollowUp`。共享原型用 `npm run build:single` 加 `node tools/menubar-specimens.mjs --only '^provider-switch'`，用隔离浏览器验证键盘、对比度和布局。真实宿主与人工验收分工见 [菜单栏设计](ux/menubar.md#验收)。
