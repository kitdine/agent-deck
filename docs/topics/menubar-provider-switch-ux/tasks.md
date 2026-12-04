---
status: draft
created: 2026-12-03
---

# 菜单栏 Provider 切换任务

本候选对应 `ad-menubar-provider-switch-ux`。现有行为和源码以 `origin/main`
的 `fdca44bdacd311825845ab1056a6defd233dce29` 为对照。[获选交互稿](../../../prototype/experiments/provider-switch-redesign/search-first-portable.html)
绑定用户消息 `1472f0a7-e9b2-4d2d-9c7a-a92da6633a65`。源摘要见
[菜单栏设计](ux/menubar.md#获选标本)。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [ ] |
| ux/menubar.md | [x] | [ ] |
| architecture.md | [x] | [ ] |
| tasks.md | [x] | [ ] |

[需求](requirements.md)定义范围和验收。[菜单栏设计](ux/menubar.md)固定获选画面
与真实切换规则的对应关系。[架构](architecture.md)确定字段来源、写入职责和接入点。
这三份文档、任务表和获选交互稿一起走设计评审。共享原型接入后的渲染和真实
NSPopover 归任务 2 验收。

当前候选的设计证据由上述文档和获选交互稿的仓库副本组成。工作区的旧
`ux/prototype/`、`ProviderSwitch.jsx`、`providerSwitch.css` 与其它实验 HTML
是历史探索。交付按下列各任务的文件范围与新生成的对应证据选取。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `provider-picker-components` | [x] | [x] |
| 2. `provider-picker-integration` | [ ] | [ ] |

### 1. `provider-picker-components`

依赖本候选的设计评审。独占新增 `ProviderSwitchPickerModel.swift`、
`ProviderSwitchPickerView.swift`、`ProviderSwitchPickerTests.swift`、
`ProviderSwitchRenderingTests.swift` 和这些文件在 `AgentDeck.xcodeproj/project.pbxproj`
的 App / AppTests Sources 登记。占用该工程文件前复核归属。局部原型文件为
`prototype/src/ProviderSwitchPicker.jsx`、`providerSwitchPicker.css`、
`providerSwitchPicker.js` 和 `providerSwitchPicker.test.js`。
按现有资格投影完整选项，定向验证混合组、搜索凭据名称、当前组保护、完整目标身份
和读回状态。L2 证据包括 App scheme 的新模型与渲染 XCTest 和
`node --test prototype/src/providerSwitchPicker.test.js`。组件进入正常构建和测试
目标后才能完成本任务。

### 2. `provider-picker-integration`

依赖任务 1 的组件和验证用例。等 Antigravity 共享改动合入 `main`，由同一负责人
从最新 `origin/main` 接入。原生范围包括 `MenuBarSurfaceView.swift`、
`MenuBarViewModel.swift`、`DesktopCopy.swift`、`Localizable.xcstrings` 和相关
测试及夹具，新增 `ProviderSwitchPopoverTests.swift` 并登记 AppTests Sources。
共享原型接入头部、正文、场景、文案及标本，路径见 [架构](architecture.md#共享原型接入)。
稳定交互同步到 `docs/specs/cli-design.md` 的 **Menu-bar surface**、
**Schema-ahead presentation** 和 **The one write**。

L2 验证覆盖任务 1 用例、既有切换和刷新回归、双语键及受影响原生渲染。AppTests
在实际 Popover 中通过可控 host 和 transport 验证写入结果与读回。真实菜单栏的人机
验收使用隔离状态根和合成 Provider，检查原生键盘、焦点、VoiceOver 和布局。共享
原型运行 Provider 切换定向场景。范围见 [NSPopover 验收](ux/menubar.md#验收)。
迭代与评审阶段执行定向检查，评审通过后对最终候选执行所需集成检查。
