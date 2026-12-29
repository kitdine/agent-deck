---
status: active
created: 2026-12-19
updated: 2026-12-19
---

# 菜单栏 Popover 简化架构

## 420 pt 与旧输入

[`MenuBarGeometry`](../../../apps/macos/AgentDeckApp/MenuBarSurfaceView.swift#L134) 是当前宿主和 SwiftUI 的几何来源，[`MenuBarItemController`](../../../apps/macos/AgentDeckApp/MenuBarItemController.swift#L709) 用它设置 `NSPopover.contentSize`。保留一个 420 pt 常量供宿主、根视图和尺寸环境使用，保留现有高度约束和屏幕定位。删除 `narrowWidth`、`isNarrow` 和 DEBUG 对 `AGENTDECK_TEST_WIDTH` 的读取，所有宽度专属条件收敛到原 420 pt 分支。保留对真实可用高度、长文字和弹层锚点的通用保护。

| 输入或存储 | 当前依据 | 处理规则 |
| --- | --- | --- |
| 用户持久化宽度 | [`DesktopPreferences.Key`](../../../apps/macos/AgentDeckApp/DesktopPreferences.swift#L72) 与现有设置没有这项。主线引入菜单栏时的 `f37328dc` 已使用 DEBUG 宽度环境变量。当前源码和已核对的主线历史未识别出名为宽度的正式偏好键。 | 使用行为兼容。无输入、旧 280、旧 420 或无效输入全部直接取 420；首次渲染前即确定，重启同样。宽度由常量给出，启动时无需读取、写入或清理偏好，不引入占位键、标记或迁移版本。若后来找到已出货的旧键，先用发布源证明键名和存储域，再复核是否需要显式清理；固定宽度已经使其失效。 |
| `AGENTDECK_TEST_WIDTH=280` | 同一常量处的唯一原生宽度覆盖入口。 | 旧启动配置可以仍传入该值，结果为 420。保留一条兼容回归刻意传入 280，其余测试停止设置该变量；保留独立的语言和外观覆盖。 |
| 原型 `?width=280`、舞台 `WIDTHS` | [`Stage.jsx`](../../../prototype/src/Stage.jsx) 将查询转为临时 React 状态；此路径未使用持久化存储。 | 移除舞台宽度切换控件和 280 渲染路径。缺省、`420`、`280` 或非法参数一律以 420 渲染菜单栏。旧链接的其他状态、语言和主题参数仍生效。 |
| 现行 App 偏好 | `desktop.menuBarValue`、`desktop.menuBarScope`、自动更新与额度键均各有用途。 | 以隔离域复核已有值后再打开 popover，保持原值、原作用、原域。Widget 配置使用自己的存储和尺寸。 |

## 删除库存与保留消费者

| 层 | 删除或迁移 | 保留 |
| --- | --- | --- |
| Native 布局 | 从 `dataSurface` 去除现行 `FooterView` 的摘要行、`provider-picker.summary`、摘要帮助、摘要与 Health 间竖线。保留完整 420 分支并删除 `MenuBarSurfaceView.swift`、`MenuBarPanelViews.swift`、`MenuBarRows.swift`、`ProviderSwitchPickerView.swift` 的窄宽专用代码。 | 右下 Health 动作及状态、现有底部横向边界，顶部 `providerEntry`、`StableRefreshControl`、读数年龄与重试文字。Health 与内容/切换页的层次见 [菜单栏 UX](ux/menubar.md)。 |
| Native 展示投影 | 删除 `MenuBarViewModel.providerRoutesText`，以及 `footer`、`FooterModel` 和仅为旧测试投影服务的类型/文案，前提是先核对调用者并把切换断言迁到现用 picker。 | `snapshot.provider`、当前路由、目标列表、`ProviderSwitchPickerModel`、切换操作、失败读回和归因仍有消费者。公共快照和 wire v1 形状保留。 [模型](../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift#L1672) |
| App 文案 | 移除摘要专用 `footerProviders`（服务商 / Providers）与 `schemaSignalFooter`（不可用 · 应用版本过旧 / Unavailable · app is older），同步 App 字符串表和键清单。旧测试不能再通过读底栏确认 schema 状态。 | `footerProviderUnavailable`（服务商不可用 / Provider unavailable）仍为切换页无当前路由的回退，迁到 picker 语义，保留译文。独立 schema 提示、禁用原因、重试、Health 文案继续使用。 [App 文案](../../../apps/macos/AgentDeckApp/DesktopCopy.swift) |
| 共享原型 | `Popover.jsx` 删除 `providerText`、摘要节点、相关 CSS 和专用字串。普通、内嵌和扫描占位面板均用同一 420 值，舞台无宽度控制。后续实施清理旧目录入口和 280 专用选择器，历史标本按原候选保留。 | `dict.footer.{providers,current,switchTo}` 分别迁为 `dict.picker.{providers,confirmCurrent,switchTo}`。保留服务商 / Providers、当前 / Current、切换到 / Switch to 三对译文，现有 picker 页首的 `current` 仍表示当前使用 / Current provider。Health 保留底边与右侧按钮，额度飞出层沿用底边计算。保留小视口弹层降级及 Widget、CLI 各自宽度条件。 [Popover](../../../prototype/src/Popover.jsx) · [切换页](../../../prototype/src/ProviderSwitchPicker.jsx) |

## 展示数据

继续读现有投影。顶部 Provider 切换读取已发布的路由、连接方式、候选、禁用原因、选择及读回状态。Health 读取 `healthAttention`、详情行和现有运行状态。刷新显示最近成功读数时间、独立刷新进度/失败，以及现有提示。额度卡仍使用既有菜单栏额度投影，按 T7 最终批准的共享输出核对双端一致性。没有新增字段申请，无需增加 RPC、命令标志、配置表或客户端探测。底栏聚合文本已失去消费者，展示层不再拼装。界面沿用现有可读文案。

## 刷新权限与装配

基线为 [使用手册](../../specs/cli-manual.md) 的刷新调度和 Antigravity 额度规则。以下映射只用于工程与验收，界面文案沿用现行本地化。

| 输入 | 请求类型 | Claude | Antigravity |
| --- | --- | --- | --- |
| 独立 ⌘R、实际 Provider 切换触发的刷新、其他旧手动路径 | `--legacy-manual` | 现有手动策略，保留该端准入 | 仅读本地，主动探测为零 |
| 顶栏按钮的普通 AppKit action，含键盘激活及通用 `performClick` | `--legacy-manual` | 同上 | 仅读本地，主动探测为零 |
| 指针激活顶栏按钮，或 VoiceOver 调用其显式激活回调 | `--manual`，每次动作一次 | 现有显式按钮路径及准入 | 读取关闭为零。通过客户端准入后，按能力尝试手册规定的查询及次数 |
| 启动、唤醒、来源变化、定时完整刷新与 30 秒检查 | 无标志周期请求 | 现有周期策略 | 共用到期判断。关闭、未到期或在途时不探测；到期且准入、无在途时一次 `agy usage --json`，必要时按手册最多一次版本查询。周期不查询 Credits |
| 在途及交错 | 保留原始授权来源 | 按现有调度合并 | 在途时计划读取跳过，人工请求 busy；只有实际显式按钮动作才提供其主动权限，合并不能让旧手动/周期请求继承权限或重复探测 |

保留 `StableRefreshControl` 的原生按钮身份和激活方式分流。「重试」是同一个按钮，按相同规则分流。通用 action 走 `refresh()`，⌘R 走 `refreshFromKeyboard()`，指针及 VoiceOver 显式路径走 `refreshFromButton()`；成功切换使用现有协调器路径。打开、浏览、返回切换页及进出 Health 沿用现行为。VoiceOver 属于契约对照，系统辅助功能验收依项目规则记为未执行。 [入口模型](../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift#L2010) · [按钮分流](../../../apps/macos/AgentDeckApp/MenuBarSurfaceView.swift#L948) · [通用 action 回归](../../../apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift#L439)

T4 拥有进程、调度与合并实现，T7 拥有公共账号状态和额度发布规则。两专题可并行准备，改到同一文件则排定单一写入者。候选装配后按两个客户端分别记录触发、请求、调用种类和次数、额度来源及同一发布周期的菜单栏/Widget 结果。发现规则差异交对应所有者处理，T5 的修复范围为其自身消费和动作接线。
