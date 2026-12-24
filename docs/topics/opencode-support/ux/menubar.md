---
status: active
created: 2026-12-19
updated: 2026-12-19
---

# OpenCode 用量：菜单栏最终设计候选

## 复用同一窗口

按 [共享 Product Prototype](../../../../prototype/README.md#antigravity-框架标本)
的用量状态和现行 [`MenuBarClientFilters`](../../../../apps/macos/AgentDeckApp/MenuBarSurfaceView.swift#L748-L831)
在同一个客户端筛选条追加 `OpenCode`。排列为 全部/All、Codex、Claude、
Antigravity、OpenCode；保留默认「全部」和当前期间。420 pt 标本使用五项等宽横排；
高字号等内容空间不足时复用 `ViewThatFits` 两行回退，保持顺序、选中态和可访问名称。顶部 Provider 切换和状态/刷新语义沿旧规；
既不增加 OpenCode 切换项，也不恢复底部服务商摘要或窄窗。T7 单独负责额度区。

| 现有组件 | OpenCode 进入后的行为 |
| --- | --- |
| 用量、构成 | `today/7d/30d` 用同代已记账历史：统计、峰值、走势图、缓存、客户端份额及模型行都从同一明细聚合。全端合计含 OpenCode 一次，跨 Provider 同名模型沿现有副标/悬停展示 Provider，可访问名称能分辨。四片构成的输出含推理，原始五列留在 CLI 对账。 |
| 归因、客户端筛选条金额 | 有定价投影读 API 等价显示成本，原生实付缺口不抹去可计算金额。单端 ≈$0.23、全部 ≈$0.83，缺价模型显示 —。默认只展示金额，沿用延迟悬停说明部分计价和实付未确认；无投影沿旧回退。 |
| 会话 | 同期用量里的不同会话与可核实项目使用现有计数/标签槽。全文、origin 和工作信号用原不可用态。OpenCode 出现在独立的用量筛选，不进入 Go/Swift 原 12 项会话 scope；选择 OpenCode 不发送 origin 请求。旧 12 项仍同代可读。 |
| 健康与刷新 | Priming、历史准备中、partial、当前、旧、读失败均使用现有提示、返回和 Health；不新增按钮、改变刷新授权或打开 OpenCode 网络/登录。其他客户端成功刷新不等于 OpenCode 已重新观测。 |

旧 App 读取新发布的「全部」时，模型名及定价行键均为可读的 Provider/模型，
同名两行可辨。新 App 以同行扩展显示模型和副标，不能再加一次。
见[同名兼容规则](../architecture.md#桌面-v1-同名模型兼容)。

会话页按当前期间从用量取数。示例显示 1 个会话、1 个项目和 Project Alpha；
无可靠项目数显示 —，无安全标签则省略标签。下方只提示「会话来源、正文和工作信号不可用」
（Session origin, text and work signals unavailable）。不显示来源选择、重试或假零。
切换期间、重试刷新、旧请求晚到均不发起该端来源请求或带入其他端的数据。只有缺用量
范围才采用整卡不可用。切回其他端保留原选择和有效批次。

以下状态均复用 [`DesktopCopy`](../../../../apps/macos/AgentDeckApp/DesktopCopy.swift#L49-L55)
和 [App 本地化字典](../../../../apps/macos/AgentDeckApp/Localizable.xcstrings)；使用
[`UsagePanelView` 的现有不可用分支](../../../../apps/macos/AgentDeckApp/MenuBarPanelViews.swift#L182-L197)。

| 出现条件 | 键 | 简中 / English |
| --- | --- | --- |
| 旧发布缺 OpenCode 用量、所选范围不可用，或已保留旧 OpenCode 数据但覆盖不完整 | `DesktopCopy.partial` | 部分数据不可用 / Some data unavailable |
| 缺少可显示的已选用量范围，且当前不在准备中 | `DesktopCopy.heroUnavailable` | 打开 AgentDeck 以刷新 / Open AgentDeck to refresh |
| 当前且覆盖完整，今天没有活动 | `DesktopCopy.emptyToday` | 今天还没有本地活动 / No local activity today |
| 其他期间已确认无活动 | `DesktopCopy.emptySnapshot` | 此快照中没有活动 / No activity in this snapshot |
| 有上次成功值且需表明时效 | `DesktopCopy.freshnessLastUpdated` | 上次更新于%@ / Last updated %@ |

单端不可用只标该端；切到其他客户端仍保留它们的数值。旧结果在原数据时间和提示位
呈现。界面不展示协议键、路径、累计或差额；差额只在 [CLI 对账](cli.md) 查。字段供应
见[架构](../architecture.md#cli-与桌面字段供应)。

## 共享原型与验收

| 共享组件既有标本 | 用于对照 |
| --- | --- |
| [用量 All/Today](../../../../prototype/specimens/v080-menubar/usage-all-today.png)、[Antigravity 同窗状态](../../../../prototype/README.md#antigravity-框架标本) | 同一窗口的客户端行、期间和图表层级。 |
| [部分金额](../../../../prototype/specimens/v080-menubar/usage-money-partial.png)、[旧数据](../../../../prototype/specimens/v080-menubar/usage-aged.png) | 区分部分金额与不可用，数据时间沿旧位。 |
| [无用量](../../../../prototype/specimens/v080-menubar/usage-empty.png)、[不可用](../../../../prototype/specimens/v080-menubar/usage-unavailable.png)、[部分刷新 420](../../../../prototype/specimens/usage-round/partial-en-420-light.png) | 确认空值、真零、准备中、失败和部分覆盖不是同一种状态。 |

现有图用于组件和状态对照，其中历史底栏不属于 T5 候选。新增候选使用原型
`preview.html?oc=current&tab=breakdown&client=opencode` 和
`preview.html?oc=legacy&tab=usage&client=opencode`。标准标本为 420 pt，共享原组件
画出第五项、跨 Provider 同名行、顶部 Provider 控件和右下 Health，无底部服务商摘要。
旧发布只在 OpenCode 表示部分不可用；切到 Codex 可读。标本不是原生几何或实际刷新
验证。最终 UX 复评前不得批准分解。

以下 420 pt 标本使用同一布局。会话页用相同参数将 tab 改为 `sessions`，
检查从会话到构成再返回后仍显示项目。旧发布场景的定向检查还切换到 Codex，确认读数为 350。

| 标本 | 核对 | Git blob |
| --- | --- | --- |
| [menubar-zh-light.png](prototype/menubar-zh-light.png) | 简中浅色。五项同排，同名模型分行。 | `f354b0a11b63e37a3a08bfa14fd045d209a3d5c9` |
| [menubar-zh-dark.png](prototype/menubar-zh-dark.png) | 简中深色。同一组模型与构成。 | `9523f4a1d84918d65d7f6e26b60d9a3da61ea761` |
| [menubar-en-light.png](prototype/menubar-en-light.png) | 英文浅色。筛选和面板标签完整。 | `348474af2763e092d7c45e35ee29ecc0991be900` |
| [menubar-en-dark.png](prototype/menubar-en-dark.png) | 英文深色。筛选和面板标签完整。 | `53ccf74df1d23dd0c2120309784be558915a845e` |
| [menubar-legacy-zh-light.png](prototype/menubar-legacy-zh-light.png) | 旧发布缺 OpenCode。简中不可用提示。 | `a5a56397b94d5bfb974a71a9a53daea7440e432e` |
| [menubar-legacy-en-dark.png](prototype/menubar-legacy-en-dark.png) | 旧发布缺 OpenCode。英文标签与状态标记同排。 | `4f6e59940f88a05569ebb003392e6f38abeccc31` |
| [menubar-sessions-zh-light.png](prototype/menubar-sessions-zh-light.png) | 当前。用量会话与已证项目可读。 | `5d2a27b66bc1a4cd18f436acc45566e386911dd4` |
| [menubar-sessions-en-dark.png](prototype/menubar-sessions-en-dark.png) | 当前。只降级来源、正文和工作信号。 | `30dd93fe34cc244e9c631b4d619e1e1445c3c4d5` |
| [menubar-sessions-legacy-zh-light.png](prototype/menubar-sessions-legacy-zh-light.png) | 旧发布缺范围。无会话计数。 | `e880c0c65ff463a342ed852878822b3f423b3cc0` |
| [menubar-sessions-legacy-en-dark.png](prototype/menubar-sessions-legacy-en-dark.png) | 旧发布缺范围。无回填项目。 | `caf6002cd606834016d6a75c17e6a25970c0ed7b` |

原生验收采用进程内视图树和选中态/布局断言，核对长标签、期间保持与 Health 返回、
独立用量筛选、T5 只留 420 pt 和 T7 行为未变。系统辅助功能（含 VoiceOver）与 Tab
导航按[项目规则](../../../../.agent-instructions/project-rules.md#prohibited-actions--禁止事项)
不执行，也不列为后续项。

## 历史覆盖与当前对账

复用现有 Health 详情的说明区 `HealthDetailModel.notes`。说明区位于
[检查列表之后、数据来源说明之前](../../../../apps/macos/AgentDeckApp/MenuBarSurfaceView.swift#L1143-L1159)，
由 [Health 详情模型](../../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift#L1804-L1835)传入。
OpenCode 和 All 各显示一条带 OpenCode 前缀的说明，其他客户端筛选不显示这条。只用同次发布的已知
`unavailable_count` 和 `pending_count`，零项省略，两项均为零或计数均未知时整条省略。不添检查行、
动作或按钮，保持金额、历史覆盖和其它检查的现有口径。

**底栏提示。** [现有判定](../../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift#L812-L825)对检查错误
返回 error；否则检查告警或既有 `healthNotes` 中的公开告警可返回 warning。
[按钮](../../../../apps/macos/AgentDeckApp/MenuBarSurfaceView.swift#L1506-L1527)只在该判定非空时显示提示点，
并在可访问名称加待查看提示。任务 9 把对账说明只追加到详情展示的 `HealthDetailModel.notes`，保留由公开
告警派生的 `healthNotes` 作为提示点输入，不把说明加入 `snapshot.warnings`。仅有对账说明时底栏
Health 不亮橙点、可访问名称不附加待查看提示，详情仍可进入。已有告警备注和检查告警保持橙点，有失败检查时
错误级别仍优先，详情标题的失败状态也只由检查项决定。任务 9 回归验证三种输入；任务 8 在真实底栏和详情消费结果。

| 成品文案条件 | English | 简体中文 |
| --- | --- | --- |
| 仅待处理，1 个 | `OpenCode: 1 session awaiting reconciliation.` | `OpenCode：1 个会话待对账。` |
| 仅不可用，1 个，尚无确认超限 | `OpenCode: 1 session cannot be reconciled.` | `OpenCode：1 个会话无法对账。` |
| 仅不可用，1 个，已确认超限 | `OpenCode: 1 session cannot be reconciled. A session exceeds the current reconciliation read budget.` | `OpenCode：1 个会话无法对账。有会话超出当前对账读取预算。` |
| 不可用和待处理各 1 个，尚无确认超限 | `OpenCode: 1 session cannot be reconciled · 1 session awaiting reconciliation.` | `OpenCode：1 个会话无法对账 · 1 个会话待对账。` |
| 不可用和待处理各 1 个，已确认超限 | `OpenCode: 1 session cannot be reconciled · 1 session awaiting reconciliation. A session exceeds the current reconciliation read budget.` | `OpenCode：1 个会话无法对账 · 1 个会话待对账。有会话超出当前对账读取预算。` |

使用完整的本地化模板 `opencode.reconciliation.note_pending`、`note_unavailable`、
`note_unavailable_limit`、`note_mixed`、`note_mixed_limit`（均使用相同前缀
`opencode.reconciliation.`）。按不可用、待处理顺序传入计数，英文按 ICU 单复数，完整句中仅出现一次
OpenCode 前缀。超限原因和计数同属一条说明，允许自然换行。只在已有 `session_view_limit` 时选超限模板，
一次超时仍计待处理。

**混合态标本 MB-OC-MIXED**（420 pt，历史完整，3 个会话中 1 正常）：Health 检查列表后的说明区显示上表
最后一行完整文案。示例没有其他告警或失败，底栏 Health 不显示提示点；OpenCode 及 All 历史用量继续显示。
旧客户端忽略可选字段。
