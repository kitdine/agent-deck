---
status: active
created: 2026-11-28
---

# Claude 本地额度 — Widget

范围：Widget 中 Claude 部分因本地优先采集产生的差异。尺寸、选端、窗口取舍和观测时间与 [订阅额度的 Widget UX](../../subscription-quota/ux/widget-quota.md) 相同；登录行与身份呈现与 [订阅账号与套餐辨识的 Widget UX](../../subscription-account-identity/ux/widget.md) 相同。本文只写差异。

本文为 surface final，已与审定的 [`architecture.md`](../architecture.md) 对齐，数据需求的答复见其 A15。本文与原型冲突时以原型为准。需求见 [requirements.md](../requirements.md) 第 5、6 条。

## 1. 样例来源

| 状态 | 原型入口（小组件页，`小号端 / Small client` 选 Claude） | 证明什么 |
| --- | --- | --- |
| W1 同账号已确认 | `quota=claudeLocalConfirmed` | 三个尺寸都不显示 `账号未确认`；large 登录行不加后缀；按模型窗口沿用各尺寸的取舍规则 |
| W2 归属未确认 | `quota=claudeLocalUnconfirmed` | 三个尺寸都显示 `账号未确认`；large 登录行加 `· 与额度关联未确认` |
| W3 登录变化，旧额度失效 | `quota=claudeLocalContextChanged` | 与现有 `contextChanged` 相同：small、medium 显示无数据与原因；large 不生成 Claude 块 |
| W4 多个按模型窗口 | `quota=claudeLocalManyModels` | 两个按模型窗口（含长模型名）加归属句时 medium 与 large 的容量上限 |

标本位于 [`prototype/specimens/`](../../../../prototype/specimens/)：

- W1、W2：`{confirmed,unconfirmed}-widget-small-{zh-light,en-dark}-148.png`，以及 `{confirmed,unconfirmed}-widget-{medium,large}-{zh-light,en-dark}-286.png`；
- W3：`context-changed-widget-small-zh-light-148.png`、`context-changed-widget-{medium,large}-zh-light-286.png`；
- W4：`many-models-widget-{medium,large}-{zh-light,en-dark}-286.png`。

## 2. 与 Codex 的对齐

| 元素 | Codex 现状 | 本主题之后的 Claude |
| --- | --- | --- |
| 标题行短句 `账号未确认` | 不显示 | 按 `attribution_confirmed`：为 true 时不显示，为 false 时显示 |
| large 登录行后缀 | `confirmed` 时无后缀；`unconfirmed` 时加 `· 与额度关联未确认` | 按 `identity.quota_association`，规则与 Codex 相同 |
| 窗口取舍 | small 显示最紧的窗口；medium、large 显示全部窗口 | small 相同，按模型窗口参与比较；medium、large 显示全部窗口，直到下文的容量上限。上限只作用于 Claude，Codex 的窗口取舍不变 |
| 失效 | 失效的端在 large 不生成块 | 相同 |

Claude 块继续不显示套餐，理由沿用订阅账号与套餐辨识 Widget UX：套餐属于身份侧，放在额度数字旁会读成这些数字属于该套餐。

## 3. 状态矩阵

| 状态 | small | medium | large |
| --- | --- | --- | --- |
| W1 | 最紧窗口 `Fable · 7 天窗 41%`、重置倒计时；页脚 `2m读取` | 三个窗口：5 小时窗、7 天窗、`Fable · 7 天窗`；页脚 `2m读取` | Claude 块显示三个窗口；登录行 `当前登录 c***e@example.test`，无后缀 |
| W2 | 同 W1；`账号未确认` 位于重置倒计时之下、页脚之上；页脚 `2m读取` | 同 W1；`账号未确认` 位于窗口行之下、页脚之上；页脚 `3m读取` | 同 W1；`账号未确认` 位于 Claude 块的标题行；登录行加 `· 与额度关联未确认`；页脚 `3m读取` |
| W3 | `无额度数据` / `登录已变化` | 同 small | 不生成 Claude 块，保留 Codex 块；页脚按现有规则显示读取时间。只有没有任何可用块时，页脚才说明失效原因 |
| W4 | 不受影响，仍显示最紧窗口 | 有归属句时最多 3 行：5 小时窗、7 天窗、`Fable · 7 天窗`，省去用量最低的 Opus 窗 | 双块时 Claude 块最多 4 行，四个窗口全部显示；Codex 块不受此上限影响 |

标本数据中 Fable 被设为最紧的窗口，用来检验 small 尺寸下带模型名的标签。

规则：

- **页脚时间**：沿用 [订阅额度 Widget UX 的页脚规则](../../subscription-quota/ux/widget-quota.md#freshness-belongs-in-the-frame-footer)，显示该尺寸实际显示的窗口中最旧的观测时间。W2 中 5 小时窗于 14:27:30 观测，其余于 14:28:30：small 只显示 Fable，页脚为 `2m`；medium 与 large 显示 5 小时窗，页脚为 `3m`。旧快照没有每窗观测时间时，回退到客户端级时间。
- **归属在哪一层判定**：`attribution_confirmed` 与 `identity.quota_association` 在客户端投影上按需求第 6 条计算一次，覆盖该客户端的全部窗口，不按 Widget 尺寸重新判定。small 只显示 Fable，但 5 小时窗缺证据，所以仍显示 `账号未确认`。这与 Codex 相同：归属是客户端级事实，不随显示哪一行而改变。
- **容量上限**：尺寸固定，内容不滚动。实测：
  - medium（286 × 148）有归属句时只能放 3 行，第 4 行会压在 `账号未确认` 上；没有归属句时可放 4 行，第 4 行进入页脚上方的留白但不与文字重叠，这与现有 `codexPlus` 在 medium 下的表现相同。因此 medium 有归属句时上限 3 行，否则 4 行，现有 Codex 渲染不变。
  - large（286 × 330）两个客户端块各带登录行时，Claude 块上限 4 行；只有 Claude 一个块时上限 11 行（严格测量中文可放 11 行、英文 12 行，取较小值）。
  - 超出上限时，先保留共享窗口（5 小时、7 天），再按用量从高到低选取按模型窗口，其余省去，不加「还有 N 个」之类的提示。省去的窗口仍在菜单栏中完整显示。small 不受影响。
  - 上限与选取只作用于 Claude 块。Codex 块保持现行取舍：即使 Codex 窗口多于上述行数，也与现在的渲染完全相同。

- **探测失败但保留窗口**：本主题不改变 Widget 对失败客户端的现行规则，因此菜单栏 L6 在 Widget 上没有新标本。现有原型会在 Widget 上隐藏带失败的客户端，而原生代码保留它并加上部分数据不可用的限定语，两者不一致；这在本主题之前就存在，记为 Beads `ad-c6cp`，不在本主题内处理。

## 4. 文案

| 位置 | zh | en |
| --- | --- | --- |
| 按模型窗口标签 | `Fable · 7 天窗` | `Fable · 7d window` |
| 标题短句（未确认） | `账号未确认` | `account unconfirmed` |
| large 登录行后缀（未确认） | `· 与额度关联未确认` | `· quota unconfirmed` |
| 失效（small、medium） | `无额度数据` / `登录已变化` | `No quota data` / `Sign-in changed` |

全部为现有文案，本主题没有新增 Widget 文案。

## 5. 数据需求

Widget 通过 App Group 读取桌面快照，本界面请 [`architecture.md`](../architecture.md) 确认快照携带以下字段，或说明拒绝的理由：

| 字段 | 用途 |
| --- | --- |
| Claude 的 `attribution_confirmed` | 标题短句 |
| Claude 的 `identity.quota_association` | large 登录行后缀 |
| 按模型窗口的窗口键、显示名、窗口跨度与使用比例 | 窗口行及 small 的最紧窗口比较 |
| 失效状态与原因 | W3 |
| 每个窗口的观测时间 | 页脚的最旧窗口时间 |

App Group 中较旧的发布格式按现行兼容策略处理，架构须说明新字段对旧 Widget 构建的影响。

## 6. 标本能证明什么

标本确定层级、文案和各尺寸的状态覆盖。它们不能证明原生 WidgetKit 的排版、时间线刷新和 App Group 读取；这些在实现任务中按原生 WidgetKit 验收方法确认。原型的 `widgetContrast` 对比度检查因 `axe-core` 未安装而没有运行，记为未执行；在实现任务的原生验收中补做。
