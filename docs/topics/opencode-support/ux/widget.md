---
status: active
created: 2026-12-19
updated: 2026-12-31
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
旧发布没有 OpenCode 用量 scope：选 OpenCode 的用量卡和对比的该行写同样两行，用
[Widget 本地化键](../../../../apps/macos/AgentDeckWidget/Localizable.xcstrings#L63-L65)
`Usage unavailable for this client`（该端用量数据不可用）和
`Snapshot has no entry for this client`（快照缺少该客户端）。旧发布的其他三个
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
| [widgets-zh-light.png](prototype/widgets-zh-light.png) | 简中浅色。十二个用量卡片，小号模型与 Provider 完整。 | `ce1ecb5fafeb0cb7100318f68e709437cb253fd4` |
| [widgets-en-dark.png](prototype/widgets-en-dark.png) | 英文深色。两条模型行和独立缺价标识。 | `23b4d0f277f10254d1e6563f53b541b1f93c2b48` |
| [compare-zh-light.png](prototype/compare-zh-light.png) | 简中浅色。XL 四行共用刻度，金额和覆盖分列。 | `ff6b303b7bcb8fcf6d088f9d8c5539196a13be66` |
| [compare-en-dark.png](prototype/compare-en-dark.png) | 英文深色。XL 四行、金额缺口与仍有覆盖。 | `0e6b1c60eb798c27089b5125895900323542e496` |
| [compare-legacy-zh-light.png](prototype/compare-legacy-zh-light.png) | 旧发布。前三行可读，OpenCode 行为简中不可用。 | `9e0d48590baf519738468ef1a604d760654f024f` |
| [compare-legacy-en-dark.png](prototype/compare-legacy-en-dark.png) | 旧发布。前三行可读，OpenCode 行为英文不可用。 | `c829270d9da208f8450f5df272f4527e85a66584` |

本轮在共享原型 `preview.html?surface=widgets&oc=current` 复用四种用量卡的
Small/Medium/Large；`?surface=widget-readability&oc=current` 和 `&oc=legacy`
复用 XL 对比状态。另定向验证了真零、旧范围和独立金额/计价字段。标本中展示中英文、
浅深色，第四行无裁切和其他客户端可读。原生核对前三种尺寸及对比 XL、进程内高字号
回退、标签与旧配置兼容；同代发布和沙箱仍由原生候选验证。系统辅助功能（含
VoiceOver）及 Tab 导航按[项目规则](../../../../.agent-instructions/project-rules.md#prohibited-actions--禁止事项)
不执行，不列为后续项。终态和标本须先过最终 UX 复评，再评审分解。

## 历史覆盖与当前对账

OpenCode 量级/构成卡保留历史用量。**大号**在现有覆盖/观测脚注之下用一行显示计数，空间不足可换行，
先保留历史数值和原历史覆盖；**小号和中号**不显示计数，仅在现有历史数值的辅助功能说明末尾追加，
没有历史数值时追加在不可用说明末尾。**特大客户端对比**只在
OpenCode 行右侧现有覆盖副标下放一行紧凑计数，该行没有用量可读时放在两行字下面，其他三行及 All 历史状态无变化。计数为 0 的部分省略，
均为 0 则整行省略。名单未知不给伪 0。首次或旧版无状态的 Widget 继续旧解码流程。

历史覆盖为部分或不可用时，卡片还要说明来源的观测时间（`Source observed …`，「来源观测于 …」）。
四种卡的大号和中号构成在页脚下用一行显示；四种卡的小号，以及中号的量级、可信度和节律不显示这一行，
在页脚的辅助功能说明末尾读出。最大辅助字号下大号改画中号版式，按中号处理。

用户 2026-12-31 裁定以下布局：

- 中号构成有四个模型且同时有观测行和计数时，保留观测行，计数只进辅助功能说明。
- 观测时间「小中号只进辅助功能，大号缩图」。中号构成按上一条保留观测行。大号量级的走势图放得下时
  高 96，放不下时缩短，最低 64。
- 既有用量卡的超高「并入 T3 一起修」，适用于全部客户端，见
  [用量卡的版式与文案](#用量卡的版式与文案)。
- 特大客户端对比的格内间距由 3 改为 2，使四行带计数时仍有余量。归档的三行标本不变。

实现上，中号的量级与构成在所有状态下都按第一条处理，与小号既有做法一致。

| 本地化键 | 英文（1 不可用、1 待处理） | 中文 |
| --- | --- | --- |
| `opencode.reconciliation.compact_counts` | `Reconcile: 1 unavailable · 1 pending` | `对账：1 不可用 · 1 待处理` |
| `opencode.reconciliation.accessibility_limit` | `OpenCode reconciliation: 1 session exceeds the read budget; 1 session is pending.` | `OpenCode 对账：1 个会话超出读取预算，1 个待处理。` |

按计数复用 ICU 单复数，只在确认超限时读出读取预算，普通超时按待处理读出。**混合态标本 WD-OC-MIXED**：
3 个会话，历史完整，1 个正常、1 个超限、1 个待处理。大号显示 `Reconcile: 1 unavailable · 1 pending`
或「对账：1 不可用 · 1 待处理」；小号和中号历史画面不变，辅助功能读出上表完整语言；特大仅在 OpenCode 行显示
紧凑计数。它不是额度异常、无数据或 All 的历史部分覆盖。

## 用量卡的版式与文案

2026-12-31 在托管 CI 上按 155 × 155 和 338 × 155 的画布、四周各留 16 实测，改版前的小、中号用量卡有多种状态
超出可用高度，Codex 和 Claude 的卡片也一样。没有观测行、对账计数和缺失提示时，小号可信度已超出 15，
快照超过 6 小时时超出 29；中号可信度超出 15，中号节律超出 11。本节的画法适用于全部客户端。

用户同日裁定：界面上可见的文案、布局和元素，先改本文与[共享原型](../../../../prototype/README.md#opencode-小组件用量卡标本)，
出图定稿后再改原生代码。用户当日看过标本图后全部定稿，下面各表即实现依据；此后改动仍按这个顺序。

### 画布

标本按 CI 测量用的画布绘制：小 155 × 155，中 338 × 155，大 338 × 354，特大 720 × 354；四周各 16，
页头和一行页脚各占 17。小、中号正文高 89，大、特大 288；内容宽依次 123、306、306、688。
原型对照板另用 148 / 286 画布和 11 的边距，正文高 88，结论接近但不能互相代替。
16 是测试沿用的假设，macOS 的真实画布和系统边距仍未量过，网页排版也不等于原生排版。

### 版式

| 卡片 | 画法 | 状态 |
| --- | --- | --- |
| 四种卡 小 | 页脚固定一行并短写；超过 6 小时的时间用警示色；价格限定语不进页脚，由辅助功能读出 | 用户已裁定 |
| 四种卡 小 | 主读数高 30，轨道上间距 3，辅助行上间距 2，模型名上间距 1；构成的轨道高 6，可信度 7 | 沿用原型 |
| 可信度 小 | 去掉「成本不完整」一行，计价有缺口时两档金额前加 ≈ | 用户已裁定 |
| 可信度 小 | 金额是 $0.00 时也加 ≈。这两档常常都是 $0.00，不加就看不出缺口 | 用户 2026-12-31 定稿 |
| 可信度 中 | 去掉「成本不完整」一行，保留计价覆盖百分比 | 用户已裁定 |
| 可信度 中、大 | 同一金额也加 ≈，与小号一致 | 用户 2026-12-31 定稿 |
| 可信度 全部尺寸 | 三档用同一种读数：有任何一档已知金额就都写金额，一个都没有就都写 Token。Antigravity 没有金额时维持既有画法，三档都写 `—` | 随定稿原型；Antigravity 沿用 |
| 节律 中 | 图例移到页头行，紧跟标题；钟点刻度占满整宽，与格子对齐 | 用户已裁定 |
| 节律 中 | 页头放不下时图例只留色块，省去「低」「高」 | 用户 2026-12-31 定稿 |
| 量级 中 | 「无估价」「成本不完整」写在日期刻度行中间，页脚不再写；按 30 天判断，与下面的柱图相同。不画柱图时写在三列下面 | 用户 2026-12-31 定稿 |
| 量级 小 | 「无估价」跟在主读数 `—` 后面，不另占一行 | 用户 2026-12-31 定稿 |
| 量级 大 | 走势图 96，放不下时缩短，最低 64 | 用户已裁定 |
| 量级 大 | 所选时段的 Token 为 0 时，底部的峰值不带日期，缓存命中写 `—`。没有估价时日均和峰值也写 `—` | 用户 2026-12-31 定稿 |
| 构成 中 | 四个模型加观测行时，行距与轨道间距收到 0，行高仍为 14 | 用户已裁定保留观测行，间距是解法 |
| 可信度 大 | 服务商按金额从高到低列，金额相同时保持原顺序；放不下的合成一行，名称和金额读出。有映射计价依据时，先把依据减到两行，再减服务商 | 用户 2026-12-31 定稿 |
| 可信度 大 | 没有未计价标识但成本不完整时，底部写一行「成本不完整」 | 用户 2026-12-31 定稿，与原生现状相同 |
| 四种卡 全部尺寸 | 没有用量可读时，正文只有主句和原因两段，本文也称「两行字」，不带图标；宽度不足时在段内折行。主句 12 号半粗，原因 11 号灰色，间距 2，竖直居中。适用于快照缺少所选客户端、整块用量没有读到、所选客户端没有任何用量数据，以及其他时段有用量、只缺这张卡要写的时段。可信度遇到最后一种时不写这两段，改写「暂无归因数据」 | 用户 2026-12-31 定稿 |
| 四种卡 全部尺寸 | 没有用量可读时，页脚照样写更新时间、有缺失，超过 6 小时照样用警示色 | 用户 2026-12-31 定稿 |
| 量级 中、大 | 并排写的几个时段缺了哪个，那一格写 `—`，已有的时段和走势照画。大号缺的是所选时段时写两行字 | 用户 2026-12-31 定稿 |
| 量级 全部尺寸 | 走势只有一天，或者画出来的那几天都没有 Token 时，不画走势和日期刻度。小号画 7 天，中号 20 天，大号 90 天；所选时段在更早的日子有 Token，或者有调用而没有估价，都按这条判断。首次导入历史期间只发布今天的用量，属于只有一天 | 用户 2026-12-31 定稿 |
| 节律 全部尺寸 | 首次导入历史期间只有当天的用量，还没有 30 天的节律，写两行字 | 用户 2026-12-31 定稿 |
| 可信度 全部尺寸 | 今天没有归因数据时写一句，12 号半粗，不带图标。中、大号保留计价覆盖，没有数就写 `—`；中号这句在余下的高度里居中，大号紧跟在「归因质量」下面。只要客户端还有归因或用量数据，缺了今天就写这句；整块用量没有读到、快照缺少客户端、客户端没有任何用量数据时写上面的两段 | 用户 2026-12-31 定稿 |
| 可信度 全部尺寸 | 今天一次调用也没有时写「无活动」，先于上一行判断，版式相同 | 用户 2026-12-31 定稿 |
| 可信度 中、大，对比 特大 | 计价覆盖与菜单栏同一规则：还有未计价的调用时最多写 `99.9%`，轨道仍按实际比例画 | 用户 2026-12-31 定稿 |
| 节律 大 | 页脚下有附加行时，钟点刻度上下的间距先收 6 | 用户 2026-12-31 定稿 |
| 对比 特大 | 格内间距 2；对账计数在 OpenCode 行的计价覆盖副标下占一行，不折行 | 用户已裁定 |
| 对比 特大 | 有观测时间时写在 OpenCode 端名下，最多两行；该行没有用量可读时也一样，对账计数写在两行字下面。最大字号的紧凑版同样写在端名下，金额在它下面，计价覆盖与对账计数留在右侧 | 用户 2026-12-31 定稿 |
| 对比 特大 | 每天 0 点到 1 点，今天的走势只有一格，柱子铺满整列 | 用户 2026-12-31 看图后维持原生现状 |
| 对比 特大 | 快照有缺失时，页脚在更新时间后写「部分数据不可用」 | 用户 2026-12-31 看图后维持原生现状 |
| 节律 全部尺寸 | OpenCode 读不到，留存的用量都在 31 到 90 天之前：写「无活动」，大号保留 90 天活动。其他三种卡写两行字 | 用户 2026-12-31 看图后维持原生现状 |

### 文案

「读出」指只进辅助功能说明。

| 位置 | 中文 | 英文 | 状态 |
| --- | --- | --- | --- |
| 小号页脚，1 分钟内 | `今天 · 刚刚更新` | `Today · Updated now` | 沿用 |
| 小号页脚，其他时间 | `今天 · 5分钟前`、`今天 · 23小时前` | `Today · 5m ago`、`Today · 23h ago` | 用户 2026-12-31 定稿 |
| 小号页脚，有缺失 | `今天·59分钟前·缺数据`，1 分钟内写 `今天·刚刚·缺数据` | `Today·59m ago·Partial`、`Today·now·Partial` | 用户 2026-12-31 定稿 |
| 小号节律的时段 | `30 天` | `30d` | 沿用原型 |
| 选了 30 天的小号量级、构成 | `30 天` | `30d` | 沿用节律的短写；`30 Days` 加时间和 `Partial` 放不下一行 |
| 全部客户端的小号页脚 | `5分钟前`，时段已在页头 | `5m ago` | 用户 2026-12-31 定稿 |
| 小号量级，用量行 | `19.2M · 全部消耗` | `19.2M · All usage` | 沿用原型，不带 `Tokens` |
| 小号量级，会话行 | `工作 12 会话 · 未知 0` | `Work 12 · Unknown 0` | 中文沿用；英文由用户 2026-12-31 定稿 |
| 同上，仍放不下 | `工作 1,234 会话`，未知数读出 | `Work 1,234` | 用户 2026-12-31 定稿 |
| 同上，沿用旧批次 | `工作 12 会话 · 3小时前`，未知数读出 | `Work 12 · 3h ago` | 用户 2026-12-31 定稿 |
| 同上，沿用旧批次且仍放不下 | `工作 1,234 · 59分钟前`，「会话」读出，见[沿用旧批次的会话行](#沿用旧批次的会话行) | `Work 1,234 · 59m ago` | 用户 2026-12-31 定稿 |
| 会话数满 10,000 | `工作 1.2万 会话`，完整数字读出 | `Work 12.3K` | 用户 2026-12-31 定稿，沿用既有规则 |
| 同上，范围不可用 | `会话范围不可用` | `Sessions unavailable` | 中文沿用；英文由用户 2026-12-31 定稿 |
| 不带小数的金额，满 100 | `≈$123`；恰好一半时取偶，$100.50 写 `$100`，$101.50 写 `$102` | 相同 | 用户 2026-12-31 定稿，取偶与菜单栏相同 |
| 所有用量卡和特大对比，金额满 1,000 | `≈$1.2k`；四舍五入到 1,000 时也写 `$1.0k`，不写 `$1000.00` | 相同 | 用户 2026-12-31 定稿，沿用既有规则 |
| 小号量级，无活动 | 用量行写 `无活动` | `No activity` | 用户 2026-12-31 定稿 |
| 时段内有调用，Token 为 0 | 在写「无活动」的位置写 `有调用，无 Token` | `Calls, no tokens` | 用户 2026-12-31 定稿 |
| 用量卡，快照缺少所选客户端 | `该端用量数据不可用`，下一行 `快照缺少该客户端` | `Usage unavailable for this client`、`Snapshot has no entry for this client` | 用户 2026-12-31 定稿，与对比行同文 |
| 用量卡，整块用量没有读到 | 选全部客户端写 `数据不可用`，选某个客户端写 `该端用量数据不可用`，下一行 `数据未读到` | `Data unavailable` 或 `Usage unavailable for this client`、`Data not read` | 用户 2026-12-31 定稿，选某个客户端时与对比行同文 |
| 用量卡，所选客户端没有任何用量数据 | `该端用量数据不可用`，下一行 `用量时段不可用` | `Usage unavailable for this client`、`Usage periods unavailable` | 用户 2026-12-31 定稿，与对比行同文 |
| 可信度以外的用量卡，其他时段有用量，只缺所选时段；首次导入历史期间的节律 | 选全部客户端写 `数据不可用`，选某个客户端写 `该端用量数据不可用`，下一行 `所选时段没有数据项` | `Data unavailable` 或 `Usage unavailable for this client`、`No entry for this period` | 用户 2026-12-31 定稿，选某个客户端时与对比行同文 |
| 中、大号量级，缺的那个时段 | `—`，读出 `数据不可用` | `—`、`Data unavailable` | 用户 2026-12-31 定稿；读法沿用既有用词 |
| 可信度，今天没有归因数据 | `暂无归因数据`，不再读作「无活动」 | `No attribution data` | 用户 2026-12-31 定稿 |
| 可信度，今天一次调用也没有 | `无活动`；中、大号的计价覆盖写 `—`，读出 `无需计价的调用` | `No activity`；`—`、`Nothing to price` | 用户 2026-12-31 定稿；读法沿用既有用词 |
| 计价覆盖，还有未计价的调用 | 最多写 `99.9%` | 相同 | 用户 2026-12-31 定稿 |
| 量级走势，没有高峰 | 只读出 `$0.00`。画出来的走势总有一天有 Token，没有高峰就是金额都为零 | `$0.00` | 沿用已定稿的用词 |
| 大号可信度，放不下的服务商 | `另 3 个服务商` | `3 more providers`、`1 more provider` | 用户 2026-12-31 定稿 |
| 小号构成，带一个限定语 | `最大模型 · provider-a` | `Top · provider-a` | 中文沿用；英文由用户 2026-12-31 定稿 |
| 小号构成，客户端与提供方都要写 | `OpenCode·provider-a`，标签读出 | 相同 | 用户 2026-12-31 定稿 |
| 小号节律，最忙时段 | `周三 14–17 时 最忙`，星期全称读出 | `Busiest at Wed 14–17h` | 沿用原型 |
| 小号可信度，两档金额 | `推断 ≈$0.24`、`未归因 ≈$0.02` | `Inferred ≈$0.24`、`Unattributed ≈$0.02` | 用户已裁定 |
| 小号可信度，没有金额 | 标签行 `可确定·Token`，下面 `推断 0`、`未归因 230` | `Determinable·Tokens`、`Inferred 0`、`Unattributed 230` | 用户 2026-12-31 定稿 |
| 中号量级，刻度行 | `无估价`、`成本不完整` | `No estimate`、`Cost incomplete` | 用词沿用；位置由用户 2026-12-31 定稿 |
| 大号四种卡和中号构成 | `来源观测于 3小时前` | `Source observed 3h ago` | 用户已裁定 |

会话数满 10,000 时以原生既有规则为准：最多一位小数，末位是 0 就省去。英文 12,345 写 `12.3K`，12,000 写 `12K`。

提供方和模型名称来自数据，过长时在尾部截断，全名读出；标签、客户端名和数字不截断。
分隔点两侧的空格只在放不下时收掉。

### 沿用旧批次的会话行

小号量级的会话行沿用旧批次时，依次试下面的写法，取第一个放得下的，不按会话数判断（用户 2026-12-31 定稿）：

1. `工作 1,234 会话 · 59分钟前`
2. `工作 1,234 会话·59分钟前`
3. `工作 1,234 · 59分钟前`
4. `工作 1,234·59分钟前`

英文本来就不写 sessions，只有 `Work 1,234 · 59m ago` 和收掉空格两种。省去的「会话」由辅助功能读出。
下表是宽度余量：内容宽 123 减去文字宽，负数即超宽。

| 会话数 · 时间 | 第 2 种 | 第 3 种 | 英文第 1 种 |
| --- | --- | --- | --- |
| 128 · 23 小时前 | 3.7 | 用不到 | 21.4 |
| 888 · 59 分钟前 | 1.1 | 用不到 | 15.7 |
| 1,234 · 59 分钟前 | −6.4 | 12.4 | 8.1 |
| 8,888 · 23 小时前 | −8.2 | 10.6 | 9.4 |
| 88,888 · 59 分钟前，写作 `8.9万`、`88.9K` | −5.3 | 13.6 | 5.9 |

托管 CI 上用原生字体实测的结果一致：`工作 128 会话·23小时前` 余 4，`工作 1,234 会话·23小时前` 差 6。
888 这一档只余约 1，原生字体实测也余 1，仍用第 2 种。不沿用旧批次时画法不变，`工作 1,234 会话` 余 43.9。

### 原有画法与原型的对齐

用户 2026-12-31 裁定：原生卡片与原型的既有差异，本版全部按原型对齐，适用于全部客户端和尺寸。上面各表没有写到的画法如下。

| 位置 | 画法 |
| --- | --- |
| 数量 | Token 写 `1K`、`27K`、`16.4M`、`391M`、`13.3B`，与菜单栏相同；中文的单位词写 `Token` |
| 百分比 | 整数不带小数，其他写一位小数：`0%`、`5%`、`59.2%` |
| 时段名 | 英文 `7 Days`、`30 Days`；中号量级的第一列中文写「今日」，其他位置写「今天」。组件编辑器的选项名不变 |
| 中、大号可信度与节律 | 选「全部客户端」时，页头右侧只写时段 |
| 量级走势 | 小号不写单位；中号刻度行中间只写价格限定语；柱图和走势图不标峰值点 |
| 无活动 | 正文写一次「无活动」，中、大号页脚不再重复；没有可画的数据时不画图和日期刻度。时段内有调用而 Token 为 0 时，同一位置写「有调用，无 Token」；量级卡在这时又没有估价，就只写「无估价」，用量行写 `0 · 全部消耗`；可信度卡有调用而 Token 为 0 时仍写三档读数 |
| 大号量级 | 主读数 16 号，占一行；用量行不带 `Tokens`；价格标记写在主读数右侧，「无估价」「无活动」「有调用，无 Token」后不跟数量；较短的两个时段按内容宽度并排，金额满 100 不带小数 |
| 中号量级 | 三列金额满 100 不带小数 |
| 占比 | 小号构成写 `1.2M 中的 12K`、`12K of 1.2M`；占比条左端与文字对齐，微量圆点画在左侧边距里 |
| 模型行 | OpenCode 的副标在「全部客户端」下写 `OpenCode · provider-a` |
| 可信度 | 没有占比时主读数写 `—`；大号的计价覆盖百分比写在「按服务商」标题行右侧，没有服务商时标题写「计价覆盖」；未计价提示只写标识和「成本仍然可见地不完整」，数量由辅助功能读出 |
| 节律 | 时段到午夜写 `23–0`；峰值日写在日历下，最多两个，再写并列天数 |
| 大号底部三格 | 数值 13 号；标签用短写「日均」「活跃」，辅助功能读全称；峰值日期跟在「峰值」后面 |
| 特大对比 | 标题「客户端对比」；列名 `Token` 后写「共用刻度」，末列「走势与高峰」；状态写「不完整」「无估价」「计价不可用」「2,499 次未计价」；没有高峰时写「无活动」或「有调用，无 Token」；快照变旧只写在页脚。组件库里的名称仍是「客户端用量对比」 |

百分比、金额满 1,000 和会话数满 10,000 的写法，原型原来与[Widget 契约](../../../specs/cli-design.md#macos-widgets)、上面的定稿表或既有规则不同。
用户 2026-12-31 裁定按既有规则改原型，原生不变。

以下是保留的已知差异，原生维持现状：

| 位置 | 原型 | 原生 |
| --- | --- | --- |
| 小号节律主读数 | 网页行框占高 35 | 按版式表的 30，只影响文字的上下位置 |
| 中号量级的「今天」 | 列名写「今日」，页头写「今天」 | 相同，辅助功能读「今天」 |
| 主读数字体与图标 | 网页字体和网页图标 | SF Rounded 和系统图标 |
| 大号量级价格标记的数量 | 未计价的调用次数 | 未计价的分量数 |
| 映射计价依据 | 没有新画法 | 沿用现有画法 |

### 余量

余量是正文可用高度减去必需高度，单位与画布相同，由原型页面在上述画布上量出，中英文相同的只写一个数。
走势图和柱图按最低高度计入，所以有空时会先长高。

| 卡片 | 状态 | 余量 |
| --- | --- | --- |
| 小号 量级 / 构成 / 可信度 / 节律 | 四种页脚状态都相同，量级和构成选 30 天时也相同 | 11 / 3 / 5 / 24（原生节律 29） |
| 中号 量级 / 可信度 / 节律 | 全部状态 | 7 / 9 / 7 |
| 中号 构成 | 四个模型 / 另有观测行 | 4 / 3 |
| 大号 量级 | 常规 / 页脚三行，走势图按 64 计 | 65 / 37 |
| 大号 构成 / 可信度 / 节律 | 页脚三行 | 42 / 59 / 3 |
| 特大 对比 | 无计数 / 有计数 | 24 / 8 |
| 大号 可信度 | 五个服务商且有未计价提示 / 另有观测行 / 只有「成本不完整」一行 | 20 / 6 / 110 |
| 大号 构成 | 客户端小计四端 | 17 |
| 小号 量级 / 构成 / 节律 | 有调用，Token 为 0 | 29 / 73 / 24 |
| 中号 量级 / 构成 / 节律 | 有调用，Token 为 0 | 23 / 73 / 61 |
| 大号 量级 / 构成 / 节律 | 有调用，Token 为 0 | 152 / 272 / 108 |
| 小号 / 中号 / 大号 量级 | 有调用，Token 为 0，没有估价 | 29 / 23 / 152 |
| 小号 / 中号 量级 | 画出来的那几天没有 Token，30 天里更早有 | 29 / 23 |
| 小号 / 中号 / 大号 | 没有用量可读的四种状态 | 57（英文折行，27 或 41）/ 57 / 256 |
| 中号 构成 | 没有用量可读，另有观测行 | 43 |
| 中号 / 大号 量级 | 今天没有数据项，7 天和 30 天有；大号页脚三行 | 7 / 37 |
| 小号 / 中号 / 大号 可信度 | 今天没有归因数据 | 73 / 56 / 214 |
| 小号 / 中号 / 大号 可信度 | 今天一次调用也没有 | 73 / 56 / 228 |
| 小号 / 中号 / 大号 量级 | 走势只有今天一天 | 29 / 43 / 152 |
| 小号 / 中号 / 大号 节律 | 30 天内没有活动，更早有 | 24 / 61 / 83 |
| 中号 / 大号 可信度 | 还有 1 次未计价 | 9 / 63 |
| 特大 对比 | 整块用量没有读到 / 一个客户端没有用量数据，或没有所选时段 | 68 / 35 |
| 特大 对比 | OpenCode 没有所选时段，另有计数与观测时间 | 19 |

这些数只在原生按下列固定行高实现时成立：11 号字的行 14，小号主读数 30，大号量级主读数 18，
带 12 号加粗百分比的行 14，中号节律的钟点刻度 12，日期刻度 13。大号量级的走势图在上面各状态都能画满 96，
画满后余 33，最挤时余 5。

对齐之后的画法 2026-12-31 在托管 CI 上用原生字体实测过：小号量级、构成、可信度、节律余 11 / 3 / 5 / 29，
中号构成余 4，另有观测行时余 3，中号可信度余 9，节律余 7。大号量级的走势图都画满 96，常规余 33，最挤余 5。
特大对比余 24，英文带观测时间时余 22，有计数时余 14。没有卡片超高，小号没有被截断的字。

下面几种状态同日也用原生字体实测过，余量是：

| 状态 | 卡片 | 小号 | 中号 | 大号 |
| --- | --- | --- | --- | --- |
| 所选时段没有数据项，大号另有观测与计数两行 | 量级 | 58，英文折行 43 | 柱图照画，高 23 | 229 |
| 所选时段没有数据项，中号另有观测行，大号另有观测与计数两行 | 构成 | 58，英文折行 43 | 44 | 229 |
| 首次导入历史期间，选今天 | 量级 / 构成 / 节律 | 29 / 3 / 58 | 43 / 4 / 58 | 152 / 17 / 257 |
| 今天一次调用也没有 | 可信度 | 74 | 60 | 229 |

特大对比里 OpenCode 没有所选时段、另有计数与观测时间时余 20。

大号可信度的服务商行数没有上限。同时有未计价提示时，放得下 3 行；超过 3 个时写 2 行，其余合成一行。
底部没有提示时最多放得下 6 行。

### 逐卡标本

[prototype/widget-cards](prototype/widget-cards) 存放 123 种状态的标本图，每种一张简中浅色、一张英文深色，都是合成数据。
链接文字是该图 Git blob 的前 12 位。重画方法见[共享原型说明](../../../../prototype/README.md#opencode-小组件用量卡标本)。
大号可信度和节律的计数行只用来量余量，这两种卡不显示计数。

| 标本 | 状态 | 简中浅色 | 英文深色 |
| --- | --- | --- | --- |
| `magnitude-small-codex-now` | 刚更新 | [`ff45be034327`](prototype/widget-cards/magnitude-small-codex-now-zh-light.png) | [`2873e6f401c2`](prototype/widget-cards/magnitude-small-codex-now-en-dark.png) |
| `magnitude-small-codex-5m` | 5 分钟前 | [`7f201f12919c`](prototype/widget-cards/magnitude-small-codex-5m-zh-light.png) | [`1a94aca4e734`](prototype/widget-cards/magnitude-small-codex-5m-en-dark.png) |
| `magnitude-small-codex-23h` | 超过 6 小时 | [`4788af6b9124`](prototype/widget-cards/magnitude-small-codex-23h-zh-light.png) | [`1faf13e0e961`](prototype/widget-cards/magnitude-small-codex-23h-en-dark.png) |
| `magnitude-small-codex-59m-partial` | 有缺失 | [`ca845e4576ea`](prototype/widget-cards/magnitude-small-codex-59m-partial-zh-light.png) | [`148a8bf8aa22`](prototype/widget-cards/magnitude-small-codex-59m-partial-en-dark.png) |
| `composition-small-codex-now` | 刚更新 | [`4ddcff1d92a5`](prototype/widget-cards/composition-small-codex-now-zh-light.png) | [`efda265098c7`](prototype/widget-cards/composition-small-codex-now-en-dark.png) |
| `composition-small-codex-5m` | 5 分钟前 | [`f0954e11a73e`](prototype/widget-cards/composition-small-codex-5m-zh-light.png) | [`0851cdcbdd9d`](prototype/widget-cards/composition-small-codex-5m-en-dark.png) |
| `composition-small-codex-23h` | 超过 6 小时 | [`3e0c1433cf11`](prototype/widget-cards/composition-small-codex-23h-zh-light.png) | [`2e21534aa5e5`](prototype/widget-cards/composition-small-codex-23h-en-dark.png) |
| `composition-small-codex-59m-partial` | 有缺失 | [`51a8b7033493`](prototype/widget-cards/composition-small-codex-59m-partial-zh-light.png) | [`564696470a3e`](prototype/widget-cards/composition-small-codex-59m-partial-en-dark.png) |
| `trust-small-codex-now` | 刚更新 | [`787f06f93e12`](prototype/widget-cards/trust-small-codex-now-zh-light.png) | [`b12cd84afa51`](prototype/widget-cards/trust-small-codex-now-en-dark.png) |
| `trust-small-codex-5m` | 5 分钟前 | [`6af688304b77`](prototype/widget-cards/trust-small-codex-5m-zh-light.png) | [`30fa86a74d4f`](prototype/widget-cards/trust-small-codex-5m-en-dark.png) |
| `trust-small-codex-23h` | 超过 6 小时 | [`1801f60cbfc8`](prototype/widget-cards/trust-small-codex-23h-zh-light.png) | [`b7f015d549dc`](prototype/widget-cards/trust-small-codex-23h-en-dark.png) |
| `trust-small-codex-59m-partial` | 有缺失 | [`b733f57da2a6`](prototype/widget-cards/trust-small-codex-59m-partial-zh-light.png) | [`c19a603961b9`](prototype/widget-cards/trust-small-codex-59m-partial-en-dark.png) |
| `rhythm-small-codex-now` | 刚更新 | [`7d873c80430b`](prototype/widget-cards/rhythm-small-codex-now-zh-light.png) | [`137950f393f4`](prototype/widget-cards/rhythm-small-codex-now-en-dark.png) |
| `rhythm-small-codex-5m` | 5 分钟前 | [`8fd53c295264`](prototype/widget-cards/rhythm-small-codex-5m-zh-light.png) | [`24921e7e24cc`](prototype/widget-cards/rhythm-small-codex-5m-en-dark.png) |
| `rhythm-small-codex-23h` | 超过 6 小时 | [`f084463f8768`](prototype/widget-cards/rhythm-small-codex-23h-zh-light.png) | [`1195ba720d72`](prototype/widget-cards/rhythm-small-codex-23h-en-dark.png) |
| `rhythm-small-codex-59m-partial` | 有缺失 | [`1af0ecd78847`](prototype/widget-cards/rhythm-small-codex-59m-partial-zh-light.png) | [`1e6f2ceb490e`](prototype/widget-cards/rhythm-small-codex-59m-partial-en-dark.png) |
| `trust-small-codex-gap-zero-5m` | 计价有缺口，两档都是 $0.00 | [`3228f6c29577`](prototype/widget-cards/trust-small-codex-gap-zero-5m-zh-light.png) | [`0ebc2b95d14a`](prototype/widget-cards/trust-small-codex-gap-zero-5m-en-dark.png) |
| `trust-small-claude-5m` | 计价完整，不加 ≈ | [`cb9b6d781d25`](prototype/widget-cards/trust-small-claude-5m-zh-light.png) | [`233a508f7876`](prototype/widget-cards/trust-small-claude-5m-en-dark.png) |
| `magnitude-small-all-5m` | 全部客户端 | [`2a9a45022198`](prototype/widget-cards/magnitude-small-all-5m-zh-light.png) | [`2beb0fa31728`](prototype/widget-cards/magnitude-small-all-5m-en-dark.png) |
| `magnitude-small-opencode-5m` | 无估价 | [`059b386a366e`](prototype/widget-cards/magnitude-small-opencode-5m-zh-light.png) | [`4db66fb8cb85`](prototype/widget-cards/magnitude-small-opencode-5m-en-dark.png) |
| `magnitude-small-codex-hundred-5m` | 金额满 100 | [`29bd2e3386ea`](prototype/widget-cards/magnitude-small-codex-hundred-5m-zh-light.png) | [`efdec036718e`](prototype/widget-cards/magnitude-small-codex-hundred-5m-en-dark.png) |
| `magnitude-small-codex-thousand-5m` | 金额满 1,000 | [`08bc71ac6f8d`](prototype/widget-cards/magnitude-small-codex-thousand-5m-zh-light.png) | [`669d832817e9`](prototype/widget-cards/magnitude-small-codex-thousand-5m-en-dark.png) |
| `magnitude-small-codex-5m-many-sessions` | 会话数很大 | [`8e919aac9859`](prototype/widget-cards/magnitude-small-codex-5m-many-sessions-zh-light.png) | [`8860354413ed`](prototype/widget-cards/magnitude-small-codex-5m-many-sessions-en-dark.png) |
| `magnitude-small-codex-5m-retained-sessions` | 会话计数沿用旧批次 | [`97b213e1babb`](prototype/widget-cards/magnitude-small-codex-5m-retained-sessions-zh-light.png) | [`c32976faa763`](prototype/widget-cards/magnitude-small-codex-5m-retained-sessions-en-dark.png) |
| `magnitude-small-codex-5m-retained-thousands` | 会话数满 1,000 且沿用旧批次 | [`fd2c8531bc33`](prototype/widget-cards/magnitude-small-codex-5m-retained-thousands-zh-light.png) | [`fc0dddd52ce9`](prototype/widget-cards/magnitude-small-codex-5m-retained-thousands-en-dark.png) |
| `magnitude-small-codex-5m-ten-thousand-sessions` | 会话数满 10,000 | [`8c3205c2d092`](prototype/widget-cards/magnitude-small-codex-5m-ten-thousand-sessions-zh-light.png) | [`caaa82fbb85b`](prototype/widget-cards/magnitude-small-codex-5m-ten-thousand-sessions-en-dark.png) |
| `magnitude-small-codex-5m-no-sessions` | 会话范围不可用 | [`4dd4d46a4f94`](prototype/widget-cards/magnitude-small-codex-5m-no-sessions-zh-light.png) | [`9eeaf2ccf918`](prototype/widget-cards/magnitude-small-codex-5m-no-sessions-en-dark.png) |
| `magnitude-small-codex-idle-5m` | 无活动 | [`2fd312b114fe`](prototype/widget-cards/magnitude-small-codex-idle-5m-zh-light.png) | [`426631a909b9`](prototype/widget-cards/magnitude-small-codex-idle-5m-en-dark.png) |
| `magnitude-small-codex-thirty-days-5m` | 选了 30 天 | [`dfecebc5a720`](prototype/widget-cards/magnitude-small-codex-thirty-days-5m-zh-light.png) | [`25e7a8fb3fcc`](prototype/widget-cards/magnitude-small-codex-thirty-days-5m-en-dark.png) |
| `composition-small-codex-thirty-days-59m-partial` | 选了 30 天，有缺失 | [`dfe9080e4aef`](prototype/widget-cards/composition-small-codex-thirty-days-59m-partial-zh-light.png) | [`24a1f3faab6f`](prototype/widget-cards/composition-small-codex-thirty-days-59m-partial-en-dark.png) |
| `composition-small-opencode-5m` | 带提供方 | [`23fe957ad6ca`](prototype/widget-cards/composition-small-opencode-5m-zh-light.png) | [`14ee0696cc87`](prototype/widget-cards/composition-small-opencode-5m-en-dark.png) |
| `composition-small-all-opencode-top-5m` | 全部客户端，最大模型来自 OpenCode | [`a319c7daa7a5`](prototype/widget-cards/composition-small-all-opencode-top-5m-zh-light.png) | [`61b799dbf112`](prototype/widget-cards/composition-small-all-opencode-top-5m-en-dark.png) |
| `trust-small-opencode-5m` | 无金额，读 Token 数 | [`acd1bd79df2c`](prototype/widget-cards/trust-small-opencode-5m-zh-light.png) | [`3c36496bc0f4`](prototype/widget-cards/trust-small-opencode-5m-en-dark.png) |
| `rhythm-small-opencode-59m-partial` | 有缺失 | [`b5450673b088`](prototype/widget-cards/rhythm-small-opencode-59m-partial-zh-light.png) | [`eab0c0eb54c4`](prototype/widget-cards/rhythm-small-opencode-59m-partial-en-dark.png) |
| `magnitude-small-claude-calls-only-5m` | 有调用，Token 为 0 | [`0dc5d7046f96`](prototype/widget-cards/magnitude-small-claude-calls-only-5m-zh-light.png) | [`99441f71684a`](prototype/widget-cards/magnitude-small-claude-calls-only-5m-en-dark.png) |
| `composition-small-claude-calls-only-5m` | 有调用，Token 为 0 | [`276211ae3dcd`](prototype/widget-cards/composition-small-claude-calls-only-5m-zh-light.png) | [`43678534552a`](prototype/widget-cards/composition-small-claude-calls-only-5m-en-dark.png) |
| `rhythm-small-claude-calls-only-5m` | 有调用，Token 为 0 | [`ecd3de888773`](prototype/widget-cards/rhythm-small-claude-calls-only-5m-zh-light.png) | [`981708c021c8`](prototype/widget-cards/rhythm-small-claude-calls-only-5m-en-dark.png) |
| `magnitude-small-opencode-calls-unpriced-5m` | 有调用，Token 为 0，没有估价 | [`2c37d296cc61`](prototype/widget-cards/magnitude-small-opencode-calls-unpriced-5m-zh-light.png) | [`a072a2c6d03e`](prototype/widget-cards/magnitude-small-opencode-calls-unpriced-5m-en-dark.png) |
| `magnitude-small-codex-quiet-days-month-5m` | 选了 30 天，用量在 25 天前，柱图的 7 天里没有 | [`ecd3765be827`](prototype/widget-cards/magnitude-small-codex-quiet-days-month-5m-zh-light.png) | [`6eab87d55ff0`](prototype/widget-cards/magnitude-small-codex-quiet-days-month-5m-en-dark.png) |
| `magnitude-small-opencode-missing-5m` | 快照缺少该客户端 | [`2153f1952a83`](prototype/widget-cards/magnitude-small-opencode-missing-5m-zh-light.png) | [`944188029c77`](prototype/widget-cards/magnitude-small-opencode-missing-5m-en-dark.png) |
| `magnitude-small-all-unread-5m` | 整块用量没有读到 | [`96b9d7d846e5`](prototype/widget-cards/magnitude-small-all-unread-5m-zh-light.png) | [`bc39aff581be`](prototype/widget-cards/magnitude-small-all-unread-5m-en-dark.png) |
| `composition-small-all-unread-5m` | 整块用量没有读到 | [`e44cb204c3c8`](prototype/widget-cards/composition-small-all-unread-5m-zh-light.png) | [`b12f8bcf7ab0`](prototype/widget-cards/composition-small-all-unread-5m-en-dark.png) |
| `trust-small-all-unread-5m` | 整块用量没有读到 | [`19a7d0d00650`](prototype/widget-cards/trust-small-all-unread-5m-zh-light.png) | [`f67816b29f8b`](prototype/widget-cards/trust-small-all-unread-5m-en-dark.png) |
| `rhythm-small-all-unread-5m` | 整块用量没有读到 | [`36bd1530efa1`](prototype/widget-cards/rhythm-small-all-unread-5m-zh-light.png) | [`f003e26564c7`](prototype/widget-cards/rhythm-small-all-unread-5m-en-dark.png) |
| `magnitude-small-claude-unread-5m` | 整块用量没有读到 | [`f537131765b4`](prototype/widget-cards/magnitude-small-claude-unread-5m-zh-light.png) | [`9a89f5692a68`](prototype/widget-cards/magnitude-small-claude-unread-5m-en-dark.png) |
| `magnitude-small-claude-no-data-5m` | 客户端在快照里，没有用量数据 | [`710d6926d209`](prototype/widget-cards/magnitude-small-claude-no-data-5m-zh-light.png) | [`a814106324ef`](prototype/widget-cards/magnitude-small-claude-no-data-5m-en-dark.png) |
| `rhythm-small-claude-no-data-5m` | 客户端在快照里，没有用量数据 | [`0a2dbf31fa48`](prototype/widget-cards/rhythm-small-claude-no-data-5m-zh-light.png) | [`70a441d12466`](prototype/widget-cards/rhythm-small-claude-no-data-5m-en-dark.png) |
| `magnitude-small-opencode-no-period-5m` | 今天还没有数据，7 天和 30 天有 | [`22e1ec637f2e`](prototype/widget-cards/magnitude-small-opencode-no-period-5m-zh-light.png) | [`9331e2dcef2f`](prototype/widget-cards/magnitude-small-opencode-no-period-5m-en-dark.png) |
| `composition-small-opencode-no-period-5m` | 今天还没有数据，7 天和 30 天有 | [`7c4c1c769ddf`](prototype/widget-cards/composition-small-opencode-no-period-5m-zh-light.png) | [`faa9cc2119b0`](prototype/widget-cards/composition-small-opencode-no-period-5m-en-dark.png) |
| `rhythm-small-all-first-import-5m` | 首次导入历史期间，只有今天的用量 | [`6951dd8db7bf`](prototype/widget-cards/rhythm-small-all-first-import-5m-zh-light.png) | [`a78dee61d090`](prototype/widget-cards/rhythm-small-all-first-import-5m-en-dark.png) |
| `rhythm-small-claude-first-import-5m` | 首次导入历史期间，只有今天的用量 | [`19e1c0b42134`](prototype/widget-cards/rhythm-small-claude-first-import-5m-zh-light.png) | [`f4fc272baf78`](prototype/widget-cards/rhythm-small-claude-first-import-5m-en-dark.png) |
| `magnitude-small-all-one-day-5m` | 首次导入历史期间，走势只有今天一天 | [`b4df04828a3d`](prototype/widget-cards/magnitude-small-all-one-day-5m-zh-light.png) | [`b0b45146e1c9`](prototype/widget-cards/magnitude-small-all-one-day-5m-en-dark.png) |
| `rhythm-small-opencode-old-history-5m-observed` | OpenCode 读不到，留存的用量都在 31 到 90 天之前 | [`5bde1778dad4`](prototype/widget-cards/rhythm-small-opencode-old-history-5m-observed-zh-light.png) | [`58e73d299a39`](prototype/widget-cards/rhythm-small-opencode-old-history-5m-observed-en-dark.png) |
| `trust-small-opencode-unattributed-5m` | 今天没有归因数据 | [`f87b36267ac9`](prototype/widget-cards/trust-small-opencode-unattributed-5m-zh-light.png) | [`aa24d4598cc8`](prototype/widget-cards/trust-small-opencode-unattributed-5m-en-dark.png) |
| `trust-small-codex-idle-5m` | 今天一次调用也没有 | [`f2832c045e24`](prototype/widget-cards/trust-small-codex-idle-5m-zh-light.png) | [`9015cd9e245d`](prototype/widget-cards/trust-small-codex-idle-5m-en-dark.png) |
| `magnitude-medium-codex-5m` | 计价有缺口 | [`c52081326956`](prototype/widget-cards/magnitude-medium-codex-5m-zh-light.png) | [`3ecfe02a1255`](prototype/widget-cards/magnitude-medium-codex-5m-en-dark.png) |
| `magnitude-medium-codex-priced-today-5m` | 今天计价完整，30 天不完整 | [`f01a0299c5a6`](prototype/widget-cards/magnitude-medium-codex-priced-today-5m-zh-light.png) | [`c0de2fa81cef`](prototype/widget-cards/magnitude-medium-codex-priced-today-5m-en-dark.png) |
| `magnitude-medium-codex-unestimated-today-5m` | 今天无估价，30 天有部分金额 | [`88de5e13e550`](prototype/widget-cards/magnitude-medium-codex-unestimated-today-5m-zh-light.png) | [`a5029bae7b74`](prototype/widget-cards/magnitude-medium-codex-unestimated-today-5m-en-dark.png) |
| `magnitude-medium-codex-thousand-5m` | 金额满 1,000 | [`2c31fe23405e`](prototype/widget-cards/magnitude-medium-codex-thousand-5m-zh-light.png) | [`f894d411dc67`](prototype/widget-cards/magnitude-medium-codex-thousand-5m-en-dark.png) |
| `magnitude-medium-codex-23h-partial` | 旧快照且有缺失 | [`2c7285b1238b`](prototype/widget-cards/magnitude-medium-codex-23h-partial-zh-light.png) | [`bca1263e67f7`](prototype/widget-cards/magnitude-medium-codex-23h-partial-en-dark.png) |
| `magnitude-medium-opencode-5m-observed` | OpenCode 有观测时间 | [`b74ac9a43890`](prototype/widget-cards/magnitude-medium-opencode-5m-observed-zh-light.png) | [`1b58ce32b121`](prototype/widget-cards/magnitude-medium-opencode-5m-observed-en-dark.png) |
| `trust-medium-codex-5m` | 计价有缺口 | [`67683e6b1465`](prototype/widget-cards/trust-medium-codex-5m-zh-light.png) | [`46b5274ecf2b`](prototype/widget-cards/trust-medium-codex-5m-en-dark.png) |
| `trust-medium-opencode-5m-observed` | OpenCode 有观测时间 | [`174960ff2720`](prototype/widget-cards/trust-medium-opencode-5m-observed-zh-light.png) | [`1ca3be320d59`](prototype/widget-cards/trust-medium-opencode-5m-observed-en-dark.png) |
| `rhythm-medium-codex-5m` | 常规 | [`ea09d267897f`](prototype/widget-cards/rhythm-medium-codex-5m-zh-light.png) | [`a193f0430511`](prototype/widget-cards/rhythm-medium-codex-5m-en-dark.png) |
| `rhythm-medium-antigravity-5m` | 客户端名最长 | [`0b21f597238c`](prototype/widget-cards/rhythm-medium-antigravity-5m-zh-light.png) | [`826e424b6cac`](prototype/widget-cards/rhythm-medium-antigravity-5m-en-dark.png) |
| `rhythm-medium-opencode-5m-observed` | OpenCode 有观测时间 | [`84177855b505`](prototype/widget-cards/rhythm-medium-opencode-5m-observed-zh-light.png) | [`152aa00f3835`](prototype/widget-cards/rhythm-medium-opencode-5m-observed-en-dark.png) |
| `composition-medium-all-5m` | 四个模型 | [`55f9cfd453f0`](prototype/widget-cards/composition-medium-all-5m-zh-light.png) | [`7c6cb24524e9`](prototype/widget-cards/composition-medium-all-5m-en-dark.png) |
| `composition-medium-opencode-four-5m-observed` | OpenCode 四个模型，有观测时间与计数 | [`782446151ff1`](prototype/widget-cards/composition-medium-opencode-four-5m-observed-zh-light.png) | [`b1a1e774c29e`](prototype/widget-cards/composition-medium-opencode-four-5m-observed-en-dark.png) |
| `magnitude-medium-claude-calls-only-5m` | 有调用，Token 为 0 | [`1c387a9b5864`](prototype/widget-cards/magnitude-medium-claude-calls-only-5m-zh-light.png) | [`e2fcfd525ab2`](prototype/widget-cards/magnitude-medium-claude-calls-only-5m-en-dark.png) |
| `composition-medium-claude-calls-only-5m` | 有调用，Token 为 0 | [`319e0a63b35d`](prototype/widget-cards/composition-medium-claude-calls-only-5m-zh-light.png) | [`f56c38dd30ca`](prototype/widget-cards/composition-medium-claude-calls-only-5m-en-dark.png) |
| `rhythm-medium-claude-calls-only-5m` | 有调用，Token 为 0 | [`485cb5c5b812`](prototype/widget-cards/rhythm-medium-claude-calls-only-5m-zh-light.png) | [`44a80daa5863`](prototype/widget-cards/rhythm-medium-claude-calls-only-5m-en-dark.png) |
| `magnitude-medium-opencode-calls-unpriced-5m` | 有调用，Token 为 0，没有估价 | [`0d3858dbb0ca`](prototype/widget-cards/magnitude-medium-opencode-calls-unpriced-5m-zh-light.png) | [`3fe6ee213233`](prototype/widget-cards/magnitude-medium-opencode-calls-unpriced-5m-en-dark.png) |
| `magnitude-medium-codex-quiet-days-5m` | 30 天里只有 25 天前有用量，柱图的 20 天里没有 | [`b76ed9e5c690`](prototype/widget-cards/magnitude-medium-codex-quiet-days-5m-zh-light.png) | [`49ba0012f882`](prototype/widget-cards/magnitude-medium-codex-quiet-days-5m-en-dark.png) |
| `magnitude-medium-opencode-missing-5m` | 快照缺少该客户端 | [`faa019fc0cb0`](prototype/widget-cards/magnitude-medium-opencode-missing-5m-zh-light.png) | [`fa1f7fe0377e`](prototype/widget-cards/magnitude-medium-opencode-missing-5m-en-dark.png) |
| `magnitude-medium-all-unread-5m` | 整块用量没有读到 | [`618991b5e863`](prototype/widget-cards/magnitude-medium-all-unread-5m-zh-light.png) | [`4c65adbc029b`](prototype/widget-cards/magnitude-medium-all-unread-5m-en-dark.png) |
| `magnitude-medium-claude-unread-5m` | 整块用量没有读到 | [`6fc3f4bcea52`](prototype/widget-cards/magnitude-medium-claude-unread-5m-zh-light.png) | [`4dde80e19c39`](prototype/widget-cards/magnitude-medium-claude-unread-5m-en-dark.png) |
| `magnitude-medium-claude-no-data-5m` | 客户端在快照里，没有用量数据 | [`c42d0e88fdc4`](prototype/widget-cards/magnitude-medium-claude-no-data-5m-zh-light.png) | [`b1ca3e549840`](prototype/widget-cards/magnitude-medium-claude-no-data-5m-en-dark.png) |
| `magnitude-medium-opencode-without-today-5m-observed` | 今天还没有数据，7 天和 30 天有 | [`40f26c1bb71a`](prototype/widget-cards/magnitude-medium-opencode-without-today-5m-observed-zh-light.png) | [`7ecda4e22686`](prototype/widget-cards/magnitude-medium-opencode-without-today-5m-observed-en-dark.png) |
| `composition-medium-opencode-no-period-5m` | 今天还没有数据，7 天和 30 天有 | [`21da2e219433`](prototype/widget-cards/composition-medium-opencode-no-period-5m-zh-light.png) | [`e8776bb3cc93`](prototype/widget-cards/composition-medium-opencode-no-period-5m-en-dark.png) |
| `rhythm-medium-all-first-import-5m` | 首次导入历史期间，只有今天的用量 | [`179b12cfb2cb`](prototype/widget-cards/rhythm-medium-all-first-import-5m-zh-light.png) | [`2556a25079b5`](prototype/widget-cards/rhythm-medium-all-first-import-5m-en-dark.png) |
| `magnitude-medium-all-one-day-5m` | 首次导入历史期间，走势只有今天一天 | [`1d7062c1016a`](prototype/widget-cards/magnitude-medium-all-one-day-5m-zh-light.png) | [`e5d71eb1e71e`](prototype/widget-cards/magnitude-medium-all-one-day-5m-en-dark.png) |
| `rhythm-medium-opencode-old-history-5m-observed` | OpenCode 读不到，留存的用量都在 31 到 90 天之前 | [`ce5ef58dcc85`](prototype/widget-cards/rhythm-medium-opencode-old-history-5m-observed-zh-light.png) | [`2b85195a7c98`](prototype/widget-cards/rhythm-medium-opencode-old-history-5m-observed-en-dark.png) |
| `trust-medium-opencode-unattributed-5m` | 今天没有归因数据 | [`465dde7f6025`](prototype/widget-cards/trust-medium-opencode-unattributed-5m-zh-light.png) | [`fd261603c51a`](prototype/widget-cards/trust-medium-opencode-unattributed-5m-en-dark.png) |
| `trust-medium-codex-idle-5m` | 今天一次调用也没有 | [`869578edc48c`](prototype/widget-cards/trust-medium-codex-idle-5m-zh-light.png) | [`1dba9f24e041`](prototype/widget-cards/trust-medium-codex-idle-5m-en-dark.png) |
| `trust-medium-codex-nearly-priced-5m` | 5,000 次调用里有 1 次未计价 | [`084831a2587b`](prototype/widget-cards/trust-medium-codex-nearly-priced-5m-zh-light.png) | [`b288ecd1553b`](prototype/widget-cards/trust-medium-codex-nearly-priced-5m-en-dark.png) |
| `magnitude-large-codex-5m` | 常规 | [`03e36cade0b5`](prototype/widget-cards/magnitude-large-codex-5m-zh-light.png) | [`fc9616a5b4d1`](prototype/widget-cards/magnitude-large-codex-5m-en-dark.png) |
| `magnitude-large-opencode-23h-crowded` | OpenCode 最挤：旧快照、有缺失、观测时间、计数 | [`f9778bbe291c`](prototype/widget-cards/magnitude-large-opencode-23h-crowded-zh-light.png) | [`9c829a34c39b`](prototype/widget-cards/magnitude-large-opencode-23h-crowded-en-dark.png) |
| `magnitude-large-opencode-23h-crowded-chart64` | 同一状态，走势图压到下限 | [`9269c9fe9221`](prototype/widget-cards/magnitude-large-opencode-23h-crowded-chart64-zh-light.png) | [`6e55fdb94135`](prototype/widget-cards/magnitude-large-opencode-23h-crowded-chart64-en-dark.png) |
| `composition-large-opencode-four-23h-crowded` | OpenCode 最挤 | [`549435454577`](prototype/widget-cards/composition-large-opencode-four-23h-crowded-zh-light.png) | [`6d7e7709938e`](prototype/widget-cards/composition-large-opencode-four-23h-crowded-en-dark.png) |
| `trust-large-opencode-23h-crowded` | OpenCode 最挤。这张卡没有计数，计数行只用来量余量 | [`dc6459e8f198`](prototype/widget-cards/trust-large-opencode-23h-crowded-zh-light.png) | [`8d664dd6f955`](prototype/widget-cards/trust-large-opencode-23h-crowded-en-dark.png) |
| `rhythm-large-opencode-23h-crowded` | OpenCode 最挤。这张卡没有计数，计数行只用来量余量 | [`4d735ec4265a`](prototype/widget-cards/rhythm-large-opencode-23h-crowded-zh-light.png) | [`4bf8dc3eeba5`](prototype/widget-cards/rhythm-large-opencode-23h-crowded-en-dark.png) |
| `trust-large-all-five-providers-5m` | 五个服务商，按金额从高到低，放不下的合成一行 | [`0d7e5b87d40b`](prototype/widget-cards/trust-large-all-five-providers-5m-zh-light.png) | [`2af083dd97e5`](prototype/widget-cards/trust-large-all-five-providers-5m-en-dark.png) |
| `trust-large-all-five-providers-5m-observed` | 五个服务商，另有观测行。全部客户端不显示观测时间，这一行只用来量余量 | [`e190fa98d172`](prototype/widget-cards/trust-large-all-five-providers-5m-observed-zh-light.png) | [`b3de0c175d6f`](prototype/widget-cards/trust-large-all-five-providers-5m-observed-en-dark.png) |
| `trust-large-codex-cost-gap-5m` | 没有未计价标识，成本仍不完整 | [`b655455528ec`](prototype/widget-cards/trust-large-codex-cost-gap-5m-zh-light.png) | [`4282011c9c1d`](prototype/widget-cards/trust-large-codex-cost-gap-5m-en-dark.png) |
| `composition-large-all-four-clients-5m` | 客户端小计四端等分 | [`4b747d3c05f5`](prototype/widget-cards/composition-large-all-four-clients-5m-zh-light.png) | [`053d26f3ac15`](prototype/widget-cards/composition-large-all-four-clients-5m-en-dark.png) |
| `magnitude-large-claude-calls-only-5m` | 有调用，Token 为 0 | [`a78a25c7a08f`](prototype/widget-cards/magnitude-large-claude-calls-only-5m-zh-light.png) | [`1eafc8dfee5b`](prototype/widget-cards/magnitude-large-claude-calls-only-5m-en-dark.png) |
| `composition-large-claude-calls-only-5m` | 有调用，Token 为 0 | [`316a28306fb8`](prototype/widget-cards/composition-large-claude-calls-only-5m-zh-light.png) | [`9e30e1e6c6f2`](prototype/widget-cards/composition-large-claude-calls-only-5m-en-dark.png) |
| `rhythm-large-claude-calls-only-5m` | 有调用，Token 为 0 | [`371a164c053f`](prototype/widget-cards/rhythm-large-claude-calls-only-5m-zh-light.png) | [`67958afeb60f`](prototype/widget-cards/rhythm-large-claude-calls-only-5m-en-dark.png) |
| `magnitude-large-opencode-calls-unpriced-5m` | 有调用，Token 为 0，没有估价 | [`2db0439cb621`](prototype/widget-cards/magnitude-large-opencode-calls-unpriced-5m-zh-light.png) | [`5e130fb43a85`](prototype/widget-cards/magnitude-large-opencode-calls-unpriced-5m-en-dark.png) |
| `magnitude-large-opencode-missing-5m` | 快照缺少该客户端 | [`e6310631d012`](prototype/widget-cards/magnitude-large-opencode-missing-5m-zh-light.png) | [`e904d53cdee6`](prototype/widget-cards/magnitude-large-opencode-missing-5m-en-dark.png) |
| `magnitude-large-all-unread-5m` | 整块用量没有读到 | [`b3288b37d618`](prototype/widget-cards/magnitude-large-all-unread-5m-zh-light.png) | [`a15c1ec870c4`](prototype/widget-cards/magnitude-large-all-unread-5m-en-dark.png) |
| `magnitude-large-claude-unread-5m` | 整块用量没有读到 | [`d304f75cbb5f`](prototype/widget-cards/magnitude-large-claude-unread-5m-zh-light.png) | [`c2a9f05d3280`](prototype/widget-cards/magnitude-large-claude-unread-5m-en-dark.png) |
| `magnitude-large-claude-no-data-5m` | 客户端在快照里，没有用量数据 | [`3f8432907574`](prototype/widget-cards/magnitude-large-claude-no-data-5m-zh-light.png) | [`50b035764274`](prototype/widget-cards/magnitude-large-claude-no-data-5m-en-dark.png) |
| `magnitude-large-opencode-without-today-5m-observed` | 今天还没有数据，7 天和 30 天有 | [`cbef8deae442`](prototype/widget-cards/magnitude-large-opencode-without-today-5m-observed-zh-light.png) | [`649a58377f92`](prototype/widget-cards/magnitude-large-opencode-without-today-5m-observed-en-dark.png) |
| `magnitude-large-all-first-import-5m` | 首次导入历史期间，只有今天的用量 | [`27a662c9fa16`](prototype/widget-cards/magnitude-large-all-first-import-5m-zh-light.png) | [`947342b7fcde`](prototype/widget-cards/magnitude-large-all-first-import-5m-en-dark.png) |
| `composition-large-all-first-import-5m` | 首次导入历史期间，只有今天的用量 | [`ed462f86d985`](prototype/widget-cards/composition-large-all-first-import-5m-zh-light.png) | [`8db013aae8d4`](prototype/widget-cards/composition-large-all-first-import-5m-en-dark.png) |
| `rhythm-large-all-first-import-5m` | 首次导入历史期间，只有今天的用量 | [`091376706ec5`](prototype/widget-cards/rhythm-large-all-first-import-5m-zh-light.png) | [`91ae45998572`](prototype/widget-cards/rhythm-large-all-first-import-5m-en-dark.png) |
| `magnitude-large-all-one-day-today-5m` | 首次导入历史期间，走势只有今天一天。选了今天 | [`4b9b0c6241a9`](prototype/widget-cards/magnitude-large-all-one-day-today-5m-zh-light.png) | [`157aede42fe0`](prototype/widget-cards/magnitude-large-all-one-day-today-5m-en-dark.png) |
| `rhythm-large-opencode-old-history-5m-observed` | OpenCode 读不到，留存的用量都在 31 到 90 天之前 | [`3166b31a9882`](prototype/widget-cards/rhythm-large-opencode-old-history-5m-observed-zh-light.png) | [`3623084a6913`](prototype/widget-cards/rhythm-large-opencode-old-history-5m-observed-en-dark.png) |
| `trust-large-opencode-unattributed-5m` | 今天没有归因数据 | [`87e450a9aaf1`](prototype/widget-cards/trust-large-opencode-unattributed-5m-zh-light.png) | [`077fdc77bfaa`](prototype/widget-cards/trust-large-opencode-unattributed-5m-en-dark.png) |
| `trust-large-codex-idle-5m` | 今天一次调用也没有 | [`795516b2305c`](prototype/widget-cards/trust-large-codex-idle-5m-zh-light.png) | [`9f190e41f87e`](prototype/widget-cards/trust-large-codex-idle-5m-en-dark.png) |
| `trust-large-codex-nearly-priced-5m` | 5,000 次调用里有 1 次未计价 | [`05110993d44a`](prototype/widget-cards/trust-large-codex-nearly-priced-5m-zh-light.png) | [`0f2d273a4ffa`](prototype/widget-cards/trust-large-codex-nearly-priced-5m-en-dark.png) |
| `comparison-xl-nearly-priced` | Codex 5,000 次调用里有 1 次未计价 | [`3b0a26e2cdeb`](prototype/widget-cards/comparison-xl-nearly-priced-zh-light.png) | [`7ae8f43bbee1`](prototype/widget-cards/comparison-xl-nearly-priced-en-dark.png) |
| `comparison-xl-unread` | 整块用量没有读到 | [`a04eca781ab8`](prototype/widget-cards/comparison-xl-unread-zh-light.png) | [`83e888ef296f`](prototype/widget-cards/comparison-xl-unread-en-dark.png) |
| `comparison-xl-no-data` | Claude 在快照里，没有用量数据 | [`0c7207b62bd2`](prototype/widget-cards/comparison-xl-no-data-zh-light.png) | [`078ceba2e99a`](prototype/widget-cards/comparison-xl-no-data-en-dark.png) |
| `comparison-xl-no-period` | OpenCode 今天还没有数据，其他时段有 | [`48fcd1bf67da`](prototype/widget-cards/comparison-xl-no-period-zh-light.png) | [`33203341d84e`](prototype/widget-cards/comparison-xl-no-period-en-dark.png) |
| `comparison-xl-no-period-counts-observed` | OpenCode 今天还没有数据，带对账计数与观测时间 | [`9cd2c52d59e7`](prototype/widget-cards/comparison-xl-no-period-counts-observed-zh-light.png) | [`ede3f90af631`](prototype/widget-cards/comparison-xl-no-period-counts-observed-en-dark.png) |
| `comparison-xl-partial` | 快照有缺失 | [`9aab9cfc5c9a`](prototype/widget-cards/comparison-xl-partial-zh-light.png) | [`86d925484a0e`](prototype/widget-cards/comparison-xl-partial-en-dark.png) |
| `comparison-xl-first-hour` | 每天 0 点到 1 点，今天的走势只有一格 | [`6c1d0c5b050f`](prototype/widget-cards/comparison-xl-first-hour-zh-light.png) | [`6074422788b3`](prototype/widget-cards/comparison-xl-first-hour-en-dark.png) |
| `comparison-xl-calls-only` | Claude 有调用，Token 为 0 | [`b2750581182b`](prototype/widget-cards/comparison-xl-calls-only-zh-light.png) | [`668e8658d676`](prototype/widget-cards/comparison-xl-calls-only-en-dark.png) |
| `comparison-xl-current` | 四行，无计数 | [`b1693bee2775`](prototype/widget-cards/comparison-xl-current-zh-light.png) | [`c046559c3988`](prototype/widget-cards/comparison-xl-current-en-dark.png) |
| `comparison-xl-counts` | 四行，OpenCode 带对账计数 | [`701643fd819e`](prototype/widget-cards/comparison-xl-counts-zh-light.png) | [`8ce35a1d3a26`](prototype/widget-cards/comparison-xl-counts-en-dark.png) |
| `comparison-xl-counts-observed` | 四行，带对账计数与观测时间 | [`00534a381d84`](prototype/widget-cards/comparison-xl-counts-observed-zh-light.png) | [`85188cbca13f`](prototype/widget-cards/comparison-xl-counts-observed-en-dark.png) |
