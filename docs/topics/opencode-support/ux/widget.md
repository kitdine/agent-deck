---
status: active
created: 2026-12-19
updated: 2026-12-19
---

# OpenCode 用量：Widget 最终设计候选

## 同一用量卡片与客户端维度

复用 [Widget 用量与对比](../../../specs/cli-design.md#macos-widgets) 和共享原型的
[Antigravity 用量配置](../../../../prototype/README.md#antigravity-框架标本)。
在既有用量卡片的 WidgetKit 编辑器客户端选择中追加 `OpenCode`，
原有 All 默认和已保存客户端/期间保持。卡片类型、尺寸、固定期间及系统编辑流程均不变。

| 卡片 | 显示 |
| --- | --- |
| 量级/Magnitude、构成/Composition | 小、中、大的现有布局，读所选客户端和期间的 Token 与已知金额。构成仍用四片、模型同名按 Provider 分开；小号把 Provider 放到最大模型的现有标签行，模型名单独占一行。无实付显示 `—` 或沿用部分金额。 |
| 可信度/Trust、节律/Rhythm | 小、中、大，分别固定今天及 30 天。价格覆盖从该范围自己的 priced/unpriced 计数算；正分母、已定价为零显示 0%，无分母/无价格数据沿用 `—` 和原提示。节律只用已记账期间事件，不假设未归属差额是哪一天。 |
| 客户端对比/Client comparison | Extra Large 固定客户端行增加第 4 行 `OpenCode`，排列在 Antigravity 后。复用原有列、共用 token 刻度、金额、覆盖与趋势。时效脚注中的三端限定改为新增的通用本地化键 `From the same snapshot`（取自同一份快照）；对比没有客户端选择器。在现有紧凑路径应用已支持的趋势收缩/峰值回退，优先保留四端行、Token、金额和覆盖语义。 |
| 额度/Quota | 完全沿用 T7 和当前配置。没有 OpenCode 主/副额度项；现有刷新和额度发布不启动 OpenCode 查询或修改用量时间。 |

All 和 OpenCode 读同一批已记账事件；当前库累计和 `C−A` 不进入 Widget。
All 只加 OpenCode 一次；对比从四个独立客户端用量 scope 读数据，不用 All 回算。
`WidgetClient` 的用量选择与原会话 origin 批次独立：后者仍固定 12 项且同代验证，
没有 OpenCode origin 项；选 OpenCode 时只从用量发布取已知会话计数。
旧发布没有 OpenCode 用量 scope：选 OpenCode 或对比的该行使用
[Widget 本地化键](../../../../apps/macos/AgentDeckWidget/Localizable.xcstrings#L52-L57)
`Usage unavailable for this client`（该端用量数据不可用）；对比该行的细节键
`Snapshot has no entry for this client` 为「快照缺少该客户端」。旧发布的其他三个
用量范围及有效会话批次仍可用，不能把 12 项当成缺项或改用 15 项。
反向兼容时，旧 Widget 冷读新 App Group 的 All，沿原客户端和模型行键即可区分
`provider-a/model-x` 与 `provider-b/model-x`。新 Widget 用同行扩展分别显示副标，
无扩展仍沿用可辨原标签。两行若都进前四，各 115 Token，合计只计 230。
[桌面 v1 兼容规则](../architecture.md#桌面-v1-同名模型兼容)同时约束宿主重编码。
在有效期间且确认空范围才显示真零；分段未就绪、发布过旧、一次文件读失败复用已有
提示。OpenCode SQLite 暂时失败仍可由成功发布的 host 提供留存金额/用量和原观测
提示；App Group 文件自身读取失败则按现行 Widget 规则显示失败，不能从 Widget
私缓存回填旧数。某端失败不遮住另外三端。

沿用发布时间和已有 15 分钟/6 小时老化规则，不在合并额度时推进用量时间。昨日
Today 不换算为今天；缺序列只隐藏趋势与峰值。只消费宿主发布的同一份 8 MiB 内安全
App Group 数据，无助手进程、源文件直读、会话 ID/原始元数据或协议字段露出。
数据供应见 [架构](../architecture.md#cli-与桌面字段供应)，差额详见 [CLI 对账](cli.md)。

## 共享原型与验收

| 复用的已渲染标本 | 核对 |
| --- | --- |
| [常规用量](../../../archive/topics/macos-widget-readability/ux/prototype/widget/usage-zh-light.png)、[部分用量](../../../archive/topics/macos-widget-readability/ux/prototype/widget/usage-partial-en-light.png)、[用量不可用](../../../archive/topics/macos-widget-readability/ux/prototype/widget/usage-unavailable-zh-dark.png) | 标题、空值/数值、期间、范围和覆盖用已有卡片。 |
| [对比与其他用量卡](../../../archive/topics/macos-widget-readability/ux/prototype/widget/compare-vs-large-zh-light.png)、[混合覆盖](../../../archive/topics/macos-widget-readability/ux/prototype/widget/compare-mixedToday-en-dark.png) | 同一发布和期间下，第 4 行继续用相同刻度、价格覆盖和回退；不发明新卡片。 |
| [旧发布](../../../archive/topics/macos-widget-readability/ux/prototype/widget/compare-oldSnapshot-zh-light.png)、[读失败](../../../archive/topics/macos-widget-readability/ux/prototype/widget/compare-readFailed-en-dark.png) | 客户端不支持和整区无法读取需分开。 |

以下标本复用原有卡片和比较列。OpenCode 的 230 Token 对应 66.7% 目录价覆盖，
该端 Provider 金额无实付依据显示 —，All 的已知金额仍为 ≈$0.60；
不把菜单栏有定价投影时的 ≈$0.23 作为实付补入。桌面合成用量以 UTC 日内 14 时
为峰值，CLI 对账示例机器使用洛杉矶时区。旧发布的其余三端继续读到各自值。

| 标本 | 核对 | Git blob |
| --- | --- | --- |
| [widgets-zh-light.png](prototype/widgets-zh-light.png) | 简中浅色。十二个用量卡片，小号模型与 Provider 完整。 | `6ccab63e45b4aae3a4a75583943d279ae4134870` |
| [widgets-en-dark.png](prototype/widgets-en-dark.png) | 英文深色。两条模型行和独立缺价标识。 | `750ddee21fa979d346620993d33e123a05e264eb` |
| [compare-zh-light.png](prototype/compare-zh-light.png) | 简中浅色。XL 四行共用刻度，金额和覆盖分列。 | `a000b974be43c1b74ad1a909b13f09482a5b45cf` |
| [compare-en-dark.png](prototype/compare-en-dark.png) | 英文深色。XL 四行、金额缺口与仍有覆盖。 | `f9d834f7fa57f66c8abaf31209846bc5778513bd` |
| [compare-legacy-zh-light.png](prototype/compare-legacy-zh-light.png) | 旧发布。前三行可读，OpenCode 行为简中不可用。 | `bdb8093ad1c5e42d77e1037ec2881069cbbe2705` |
| [compare-legacy-en-dark.png](prototype/compare-legacy-en-dark.png) | 旧发布。前三行可读，OpenCode 行为英文不可用。 | `adf94f0f1785dbcc1568ce91a2c2bf1f02c9adb2` |

本轮在共享原型 `preview.html?surface=widgets&oc=current` 复用四种用量卡的
Small/Medium/Large；`?surface=widget-readability&oc=current` 和 `&oc=legacy`
复用 XL 对比状态。另定向验证了真零、旧范围和独立金额/计价字段。标本中展示中英文、
浅深色，第四行无裁切和其他客户端可读。原生核对前三种尺寸及对比 XL、进程内高字号
回退、标签与旧配置兼容；同代发布和沙箱仍由原生候选验证。系统辅助功能（含
VoiceOver）及 Tab 导航按[项目规则](../../../../.agent-instructions/project-rules.md#prohibited-actions--禁止事项)
不执行，不列为后续项。终态和标本须先过最终 UX 复评，再评审分解。

## 历史覆盖与当前对账

OpenCode 量级/构成卡保留历史用量。**中号和大号**在现有覆盖/观测脚注之下用一行显示计数，空间不足可换行，
先保留历史数值和原历史覆盖；**小号**仅在现有历史数值的辅助功能说明末尾追加。**特大客户端对比**只在
OpenCode 行右侧现有覆盖副标下放一行紧凑计数，其他三行及 All 历史状态无变化。计数为 0 的部分省略，
均为 0 则整行省略。名单未知不给伪 0。首次或旧版无状态的 Widget 继续旧解码流程。

| 本地化键 | 英文（1 不可用、1 待处理） | 中文 |
| --- | --- | --- |
| `opencode.reconciliation.compact_counts` | `Reconcile: 1 unavailable · 1 pending` | `对账：1 不可用 · 1 待处理` |
| `opencode.reconciliation.accessibility_limit` | `OpenCode reconciliation: 1 session exceeds the read budget; 1 session is pending.` | `OpenCode 对账：1 个会话超出读取预算，1 个待处理。` |

按计数复用 ICU 单复数，只在确认超限时读出读取预算，普通超时按待处理读出。**混合态标本 WD-OC-MIXED**：
3 个会话，历史完整，1 个正常、1 个超限、1 个待处理。中/大号显示 `Reconcile: 1 unavailable · 1 pending`
或「对账：1 不可用 · 1 待处理」；小号历史画面不变，辅助功能读出上表完整语言；特大仅在 OpenCode 行显示
紧凑计数。它不是额度异常、无数据或 All 的历史部分覆盖。
