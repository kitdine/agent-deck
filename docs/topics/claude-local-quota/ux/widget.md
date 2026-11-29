---
status: active
created: 2026-11-28
---

# Claude 本地额度 — Widget

范围：额度 Widget 的 Codex 与 Claude 两端，包括 Claude 本地优先采集带来的变化与用户 2026-11-28、29 决定的统一版式、配色与套餐。尺寸、选端和观测时间与 [订阅额度的 Widget UX](../../subscription-quota/ux/widget-quota.md) 相同；登录行与身份呈现与 [订阅账号与套餐辨识的 Widget UX](../../subscription-account-identity/ux/widget.md) 相同。版式、窗口取舍、配色与套餐以本文为准。

本文为 surface final，已与审定的 [`architecture.md`](../architecture.md) 对齐，数据需求的答复见其 A15。本文与原型冲突时以原型为准。需求见 [requirements.md](../requirements.md) 第 5、6 条。

## 1. 样例来源

| 状态 | 原型入口（小组件页，`小号端 / Small client` 选 Claude） | 证明什么 |
| --- | --- | --- |
| W1 同账号已确认 | `quota=claudeLocalConfirmed` | 三个尺寸都不显示 `账号未确认`；large 登录行不加后缀；按模型窗口沿用各尺寸的取舍规则 |
| W2 归属未确认 | `quota=claudeLocalUnconfirmed` | 三个尺寸都显示 `账号未确认`；large 登录行加 `· 与额度关联未确认` |
| W3 登录变化，旧额度失效 | `quota=claudeLocalContextChanged` | 与现有 `contextChanged` 相同：small、medium 显示无数据与原因；large 不生成 Claude 块 |
| W4 多个按模型窗口 | `quota=claudeLocalManyModels` | 两个按模型窗口（含长模型名）加归属句时，medium 与 large 放下全部内容 |

标本位于 [`prototype/specimens/`](../../../../prototype/specimens/)：

- W1、W2：`{confirmed,unconfirmed}-widget-small-{zh-light,en-dark}-148.png`，以及 `{confirmed,unconfirmed}-widget-{medium,large}-{zh-light,en-dark}-286.png`；
- W3：`context-changed-widget-small-zh-light-148.png`、`context-changed-widget-{medium,large}-zh-light-286.png`；
- W4：`many-models-widget-{medium,large}-{zh-light,en-dark}-286.png`。

## 2. 与 Codex 的对齐

| 元素 | Codex 现状 | 本主题之后的 Claude |
| --- | --- | --- |
| 标题行短句 `账号未确认` | 不显示 | 按 `attribution_confirmed`：为 true 时不显示，为 false 时显示 |
| large 登录行后缀 | `confirmed` 时无后缀；`unconfirmed` 时加 `· 与额度关联未确认` | 按 `identity.quota_association`，规则与 Codex 相同 |
| 窗口取舍 | small 显示最紧的窗口；medium、large 显示全部窗口 | small 相同，按模型窗口参与比较；medium、large 显示全部窗口，按下文规则居中填满，放不下时收紧，Codex 与 Claude 用同一规则 |
| 失效 | 失效的端在 large 不生成块 | 相同 |

Claude 块的套餐与 Codex 用同一位置和样式，取值按[菜单栏「套餐的位置」](menubar.md)的规则 1 至 3，两端相同：

1. 额度侧有可显示的套餐时显示它，不看身份与关联。Codex 有额度侧套餐而关联未确认时，标题仍显示该套餐。
2. 额度侧确实没有套餐（不含来源冲突与原值不可安全显示）时，才看身份侧：身份为 `identified` 且为当前、`identity.quota_association` 为 `confirmed`、客户端投影至少有一个窗口、身份侧是单个可显示的值，显示身份侧套餐。
3. 其余情形（额度侧来源冲突或原值不可安全显示、关联未确认、没有窗口、身份过期、身份侧冲突或为两个原值）不显示套餐；Widget 没有登录套餐行。

套餐不得挤压窗口、读数与页脚，放不下时先截断套餐（尾部省略号，完整短名在无障碍名称中；原生小组件没有悬停提示）。取代此前「Claude 块不显示套餐」（用户 2026-11-29 决定）。

## 3. 状态矩阵

| 状态 | small | medium | large |
| --- | --- | --- | --- |
| W1 | 最紧窗口 `Fable · 7 天窗 41%`、重置倒计时；页脚 `2m读取` | 三个窗口：5 小时窗、7 天窗、`Fable · 7 天窗`；页脚 `2m读取` | Claude 块标题旁为套餐 `Max 5x`，显示三个窗口；登录行 `当前登录 c***e@example.test`，无后缀 |
| W2 | 同 W1；`账号未确认` 位于重置倒计时之下、页脚之上；页脚 `2m读取` | 三个窗口全部显示：5 小时窗、7 天窗、`Fable · 7 天窗`；`账号未确认` 位于窗口行之下、页脚之上；页脚 `3m读取` | 同 W1 但没有套餐；`账号未确认` 位于 Claude 块的标题行；登录行加 `· 与额度关联未确认`；页脚 `3m读取` |
| W3 | `无额度数据` / `登录已变化` | 同 small | 不生成 Claude 块，保留 Codex 块；页脚按现有规则显示读取时间。只有没有任何可用块时，页脚才说明失效原因 |
| W4 | 不受影响，仍显示最紧窗口 | 四个窗口全部显示：5 小时窗、7 天窗与两个按模型窗口；有归属句时同样全部显示 | 四个窗口全部显示；Codex 块同样按下文规则居中填满 |

套餐只在 large 出现，small 与 medium 不显示套餐（两端相同）。标本数据中 Fable 被设为最紧的窗口，用来检验 small 尺寸下带模型名的标签。

规则：

- **页脚时间**：沿用 [订阅额度 Widget UX 的页脚规则](../../subscription-quota/ux/widget-quota.md#freshness-belongs-in-the-frame-footer)，显示该尺寸实际显示的窗口中最旧的观测时间。W2 中 5 小时窗于 14:27:30 观测，其余于 14:28:30：small 只显示 Fable，页脚为 `2m`；medium 与 large 显示 5 小时窗，页脚为 `3m`。旧快照没有每窗观测时间时，回退到客户端级时间。
- **归属在哪一层判定**：`attribution_confirmed` 与 `identity.quota_association` 在客户端投影上按需求第 6 条计算一次，覆盖该客户端的全部窗口，不按 Widget 尺寸重新判定。small 只显示 Fable，但 5 小时窗缺证据，所以仍显示 `账号未确认`。这与 Codex 相同：归属是客户端级事实，不随显示哪一行而改变。
- **放下全部内容，且居中填满**：尺寸固定，内容不滚动。用户于 2026-11-28 要求「必须放下所有内容」「美观好看、居中、不留太多空白」，取代此前的行数上限。medium 与 large 的客户端块显示全部窗口，连同归属句、登录行与页脚，不省略、不裁切、不加「还有 N 个」。Codex 与 Claude 用同一规则，用户当日同意。布局规则：
  - **连续伸缩**：行距、进度条粗细与行内间距随可用高度连续伸缩，不按档位跳变。行数少时放松，行数多时收紧；名称与进度条能分两行时分两行，放不下时同处一行。
  - **居中**：标题、窗口行、归属句与登录行作为一个整体在内容区垂直居中，上下空白之差不超过 1 pt；各窗口行的间距相等。
  - **主要场景优先**：用户于 2026-11-28 指出现实中 Codex 99% 以上只有一个窗口，Plus 为两个，要求把这两个场景设计好，而不是为更多窗口设计。标本与渲染只用真实场景的数据：Codex 1 个窗口为 7 天窗，Codex Plus 2 个窗口为 5 小时窗与 7 天窗，都没有专属额度名；Claude 2 个窗口为 5 小时窗与 7 天窗，3 个为再加 Fable。已退役的型号不得出现在本主题的标本中。以上为设计重点，须美观、居中、留白均衡；更多窗口只要求完整不裁切，不作为美观的设计目标，也不为它们增加布局分支。
  - **留白均衡**：1 到 2 行时用较大的字号、较粗的进度条与较宽的间距把内容撑起来，不留大片空白；3 行时内容高度占内容区（标题栏与页脚之间）的比例，medium 不低于 85%，large 不低于 75%。
  - **字号**：名称与百分比 8.5 pt 至 12 pt，行数少时用较大字号；倒计时与归属句不小于 8.5 pt。百分比与倒计时不得省去。
  - **单行布局**：名称、倒计时、进度条、百分比同处一行时，进度条占满名称列之后的全部剩余宽度，各行进度条左边对齐、右边对齐，名称列宽取本块最长名称，不留大段空白。
  - **与现状的关系**：本规则会改变 Codex 与 Claude 在窗口较少时的间距与字号，目的是居中并填满；颜色、文案、行的顺序与内容不变。small 不受影响。
- **以原型为准，原生对齐原型**：原型的画法本来就比现有原生紧凑、美观，并符合 [订阅额度的 Widget UX](../../subscription-quota/ux/widget-quota.md) 已审定的规则，现有原生偏离了它们：medium 多一行端名（已审定规则要求端名在框头）、进度条更粗、重置倒计时紧跟名称，large 没有左侧色条与浅色底。实现按原型的画法改：medium 不单列端名；进度条为细条，名称在左，重置倒计时与百分比右对齐在同一行；large 每个端块有左侧色条与浅色底，端名在块头。
- **用户选定的画法**（2026-11-28，依据原型标本）：
  - Codex 只有 1 个窗口的 medium：左侧窗口名与整句重置倒计时，右侧大号百分比（原型上限 52 pt），下方一条进度条。
  - Codex 有 2 个窗口的 medium：两行窗口行，不并列成两列。
  - large 的双块与单块都用统一的窗口行样式，百分比与进度条比 medium 稍大，Codex 与 Claude 观感一致；不用超大数字。
  - 颜色与原型统一：进度条为蓝色，达到 75% 起为紫色，90% 起沿用现有告警色。百分比数字为正文色（黑），达到 75% 起为紫色，90% 起为告警色；紫色与告警色的数字在浅色下须加深到可读，正文字号对比度不低于 4.5:1，大号数字不低于 3:1。small 的颜色随之统一。
  - large 单块只有 1 个窗口时（例如 Claude 不可用而只剩 Codex Pro），沿用 medium 单窗口的大号数字画法，字号不超过 medium 的 52 pt，不用更大的数字；其余单块与双块仍用窗口行。1 个窗口的 Claude medium 按同一规则用大号数字。
  - 大号百分比与 large 的窗口行百分比不受「字号」条 12 pt 上限约束（large 行百分比不超过 14 pt、行进度条不超过 7.5 pt；大号画法的进度条不超过 8 pt）；整句倒计时不受「百分比与倒计时同一行右对齐」约束。
- **实测要求**：在原生画布（medium 338 × 155、large 338 × 354）按整行几何实测中文与英文，验证 Codex 1 到 2 个窗口、Claude 2 到 3 个窗口（含归属句与登录行）在 medium、large 双块与单块下完整、居中、留白均衡，4 到 6 个窗口只验证完整不裁切；实测最大行数见下表。窗口多到单行也放不下时，画布本身容纳不了，按共享窗口在前、再按用量从高到低的次序显示能放下的部分，不得遮挡归属句、登录行与页脚；这一情形须有测试，并在评审记录中说明临界行数。

  原生画布实测（`testQuotaTruncationKeepsTheMostImportantRowsAndCoversNothing`，中英文结果相同；small 按设计只显示一个窗口）：

  | 场景 | 两行布局最多 | 完整显示最多 | 从几行起舍弃窗口 |
  | --- | ---: | ---: | ---: |
  | medium，Codex | 6 | 9 | 10 |
  | medium，Claude 带归属句 | 5 | 8 | 9 |
  | large 单块，Claude 带归属句 | 16 | 23 | 24 |
  | large 双块，Codex 固定 2 行，Claude 的行数 | 6 | 17 | 18 |

- **探测失败但保留窗口**：本主题不改变 Widget 对失败客户端的现行规则，因此菜单栏 L6 在 Widget 上没有新标本。现有原型会在 Widget 上隐藏带失败的客户端，而原生代码保留它并加上部分数据不可用的限定语，两者不一致；这在本主题之前就存在，记为 Beads `ad-c6cp`，不在本主题内处理。

## 4. 文案

| 位置 | zh | en |
| --- | --- | --- |
| 按模型窗口标签 | `Fable · 7 天窗` | `Fable · 7d window` |
| 标题短句（未确认） | `账号未确认` | `account unconfirmed` |
| large 登录行后缀（未确认） | `· 与额度关联未确认` | `· quota unconfirmed` |
| 失效（small、medium） | `无额度数据` / `登录已变化` | `No quota data` / `Sign-in changed` |

除下列一条外均为现有文案。新增：大号画法的整句重置倒计时 `%@后重置` / `resets in %@`。

## 5. 数据需求

Widget 通过 App Group 读取桌面快照，本界面请 [`architecture.md`](../architecture.md) 确认快照携带以下字段，或说明拒绝的理由：

| 字段 | 用途 |
| --- | --- |
| Claude 的 `attribution_confirmed` | 标题短句 |
| Claude 的 `identity.quota_association` | large 登录行后缀 |
| 按模型窗口的窗口键、显示名、窗口跨度与使用比例 | 窗口行及 small 的最紧窗口比较 |
| 失效状态与原因 | W3 |
| 每个窗口的观测时间 | 页脚的最旧窗口时间 |
| 满足规则 2 时的身份侧套餐短名与状态（App Group 的 `identity.plan_display`），以及 `identity.current_until` | large 的套餐与到期隐藏 |

App Group 中较旧的发布格式按现行兼容策略处理，架构须说明新字段对旧 Widget 构建的影响。

## 6. 标本能证明什么

标本确定层级、文案和各尺寸的状态覆盖。它们不能证明原生 WidgetKit 的排版、时间线刷新和 App Group 读取；这些在实现任务中按原生 WidgetKit 验收方法确认。原型的 `widgetContrast` 对比度检查因 `axe-core` 未安装而没有运行，记为未执行；在实现任务的原生验收中补做。
