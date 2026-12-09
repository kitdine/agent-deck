---
status: historical
created: 2026-12-03
retired: 2026-12-09
---

# 菜单栏 Provider 切换任务

## 退役说明（2026-12-09）

本 topic 按用户 2026-12-09 的决定随 `v0.9.0` 收尾归档。功能已经交付并发布，但本 topic
的记录没有走完流程，下面的矩阵保留交付时的原样，归档不补记任何评审通过。

**交付事实**

- 任务 1 `provider-picker-components`：独立复评 PASS，见
  [评审记录](reviews/provider-picker-components.md)；CEv1 两项准则通过。
- 任务 2 `provider-picker-integration`：经 PR #115 于 2026-12-04 合入 `main`，合并提交
  `a7356fe733667a20e919a18ec60053a437d92bb7`，随 `v0.9.0-rc.1` 首次发布，随 `v0.9.0`
  正式版发布。PR 头 `370858e7` 的 9 项 CI 通过，同一提交的 Codex 机器人评审无发现。
  CEv1 的原生接入与原型接入两项准则通过，真实 VoiceOver 一项按用户既有授权记为未执行。
  稳定交互已同步到 `docs/specs/cli-design.md`。
- 用户 2026-12-09 报告全部人工验收在已安装的发布版本上通过。

**记录上的缺口**

- 设计文档的评审做过，但没有落成本 topic 的评审记录。设计框架冷审第一轮 FAIL
  （PSW-FW-R1-F1 至 F6），复评关闭 F1、F2、F3、F5、F6，F4 由主控改文案后未再复评。
  批准稿综合设计评审第一轮 FAIL（F1 至 F8），第二轮关闭 F1 至 F3、F5 至 F8，F4 余项由
  主控核对实物后未再复评。这些结论只记在 Beads `ad-menubar-provider-switch-ux` 的评论
  和 T3 线程里，`reviews/` 下没有对应文件，文档矩阵的 Review 列因此一直为空，头部状态
  一直是 `draft`。
- 任务 2 没有冷上下文的独立评审记录。合并依据是 PR CI、Codex 机器人评审和 CEv1 接入
  证据，不等于本项目要求的独立评审。任务矩阵也没有在交付时更新。
- `v0.9.0` 没有版本契约 topic，版本组装时没有核对成员 topic 的矩阵和评审记录。
  `v0.9.0` 正式版发布与收尾时同样没有发现，直到用户指出。

这些是流程缺口，不是已完成的评审。归档只为了让记录如实反映当前状态。

本候选对应 `ad-menubar-provider-switch-ux`。现有行为和源码以 `origin/main`
的 `fdca44bdacd311825845ab1056a6defd233dce29` 为对照。[获选交互稿](../../../../prototype/experiments/provider-switch-redesign/search-first-portable.html)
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

依赖任务 1 的组件和验证用例。由同一负责人基于最新 `origin/main` 先接入 Provider 切换。
原生范围包括 `MenuBarSurfaceView.swift`、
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
