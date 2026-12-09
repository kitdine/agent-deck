---
status: historical
topic: menubar-provider-switch-ux
subject: provider-picker-components
retired: 2026-12-09
---

# Provider 切换独立组件评审

## Round 1 — 2026-12-03

### 📋 独立组件评审

📊 综合评分：7/10

✅ 评审结论：FAIL

### 🔴 需要修复的问题

**PICK-R1-F1 · P2 · 候选行密度。** 获批稿将名称和详情并排放入至少 33 px 的主行。候选原生与共享原型均上下排列，固定高度内列表可见项变少。恢复单行排列，保留完整的悬停和无障碍文本。 [获批稿的仓库副本](../../../../../prototype/experiments/provider-switch-redesign/search-first-portable.html#L58) · [SwiftUI](../../../../../apps/macos/AgentDeckApp/ProviderSwitchPickerView.swift#L347) · [原型样式](../../../../../prototype/src/providerSwitchPicker.css#L138)

**PICK-R1-F2 · P2 · 长字段的渲染断言。** 280/420 pt 测试查找无障碍标签并附加 PNG。即使目标名称被限制在一行，标签仍可能包含完整名称，布局回归可以通过现有断言。分别测量 Provider 名与凭据的实际多行布局，并用单行限制证明断言能检测截断。 [渲染用例](../../../../../apps/macos/AgentDeckAppTests/ProviderSwitchRenderingTests.swift#L9) · [确认目标](../../../../../apps/macos/AgentDeckApp/ProviderSwitchPickerView.swift#L442)

### 🟡 其他需要修复的问题

**PICK-R1-F3 · P3 · 反馈一致性和覆盖。** 共享原型缺少 helper 限定的失败说明。schema 信号使重试不可用时，关闭按钮的 Return 行为与原生不同。成功呈现和另一个客户端的确认隔离缺少直接断言。Swift 测试名声称覆盖过滤交互，实际只调用模型的只读搜索。统一失败说明和关闭行为，补对应覆盖，按实际行为命名测试。 [组件](../../../../../prototype/src/ProviderSwitchPicker.jsx#L95) · [模型用例](../../../../../apps/macos/AgentDeckAppTests/ProviderSwitchPickerTests.swift#L89)

### 🟢 已核对行为

逐选项 `ready` 判定、当前 Provider 组保护、混合组选取、已发布顺序、完整目标身份和读回分离均与契约相符。四个 Swift 文件已登记在相应 App 与 AppTests Sources。

### 📝 汇总

- 已评内容为 HEAD `fdca44bdacd311825845ab1056a6defd233dce29` 与九文件摘要 `919774ca109885139b2c6d6991c964ccd1d6a3dd66e5fc9337c37730f38a0a03`。已核对获批原型摘要 `3429910d3b85a46a9d94dbdfff9771b4443875b45dd98d13f7f4ade64e37e6a3`。
- Claude Opus 5.5 High Standard 通过前台冷上下文代理 `ab62b0bd0dc349803` 独立检查组件、测试、工程登记与获批稿。主控对照源码复核发现。 [独立组件冷审](t3-thread://v2/c6d049e3-1017-4466-98c4-a21ca02073c0/thread:delegated-task:command%3Amcp%3A9a692845-2950-40a8-ba02-c6302496332d%3Adelegate-task%3Av090-provider-picker-components-review-919774ca)
- `node --test prototype/src/providerSwitchPicker.test.js` 通过 7 项，`plutil -lint apps/macos/AgentDeck.xcodeproj/project.pbxproj` 通过。主控核对同候选的定向 XCTest 原始记录，6 项模型和 3 项渲染通过。冷审未重复运行 XCTest。
- 原生搜索框 Down 到列表焦点及焦点环仍需宿主验证。冷审从源码发现 plain 按钮缺少同类视图使用的显式焦点配置，实际按键路径尚未测得。真实菜单栏 Popover 和 VoiceOver 的验收由接入任务执行。
- 证据门禁：NOT_VERIFIED。当前 Task WorkUnit 在项目证据命名空间尚未登记，且候选有上述开放发现。

### 下一步指令

修复：menubar-provider-switch-ux / provider-picker-components（PICK-R1-F1、PICK-R1-F2、PICK-R1-F3）

## Round 2 — 2026-12-03

### 📋 独立组件定向复评

📊 综合评分：9/10

✅ 复评结论：PASS

### 🔴 需要修复的问题

无。

### 🟡 其他需要修复的问题

无。

### 🟢 发现处置

- **PICK-R1-F1 已关闭。** 原生和原型均以单行显示左侧名称与右侧详情，主行 33 pt，子行 30 pt。两档宽度的原生截帧显示选中标记仍可见。长名称可通过悬停与无障碍标签读取。
- **PICK-R1-F2 已关闭。** 实际 SwiftUI 确认页在 280 pt 时，长 Provider 和长凭据分别增加 60、65 pt。420 pt 时分别增加 30、39 pt。每个字段单独替换，三次渲染均使用竖排比较布局。强制任一字段单行后，对应高度增量在两档宽度均降至 0 pt，相应两条断言失败。当前截图显示示例文本完整换行。新增断言保护单行回归，其阈值仍允许某些多行截断。
- **PICK-R1-F3 已关闭。** 两端显示同一条带限定的失败说明，schema 超前时 Return 在终态执行关闭。该按键分支已核对源码。定向测试验证成功反馈与发布路由分离、不同客户端隔离待确认状态，Swift 模型用例按读回行为命名。

### 📝 汇总

- 已评内容为 HEAD `fdca44bdacd311825845ab1056a6defd233dce29` 与九文件 SHA-256 `2f6b62e7fe42f017c66ae8a87157afe9e86875c5d1ed66225acfccb52fe1daa8`。获批原型 SHA-256 为 `3429910d3b85a46a9d94dbdfff9771b4443875b45dd98d13f7f4ade64e37e6a3`。
- Claude Opus 5.5 Medium Standard 的前台冷审代理 `aacc97ead253bb7d4` 核对三项发现、相关差异和精确状态证据。主控核对候选绑定、XCTest 结果及单行变异日志。 [独立组件定向复评](t3-thread://v2/c6d049e3-1017-4466-98c4-a21ca02073c0/thread:delegated-task:command%3Amcp%3A9a692845-2950-40a8-ba02-c6302496332d%3Adelegate-task%3Av090-provider-picker-components-r2-2f6b62e7)
- `AgentDeck` scheme 定向执行 `ProviderSwitchPickerTests` 与 `ProviderSwitchRenderingTests`，通过 6 项模型与 4 项渲染测试。每种单行变异的 `xcodebuild` 以 65 退出并报告两条预期断言。复评员实际执行 `node --test prototype/src/providerSwitchPicker.test.js`，通过 8 项。
- 隔离测试面板在投递按键前未成为 key window。真实状态栏弹窗的搜索焦点、输入法、屏幕阅读器、原生暗色按钮对比度和重开路径由接入任务验收。
- 证据门禁：VERIFIED。WorkUnit `menubar-provider-switch-ux:provider-picker-components` 的两项必需准则均已绑定到当前九文件候选。

### 任务检查点

任务 `provider-picker-components` 的定向评审已通过。提交建议在交付授权明确后执行，范围限于当前已验收的组件。推送建议随主界面接入和真实菜单栏弹窗验收的功能交付执行。
