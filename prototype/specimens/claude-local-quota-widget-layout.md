# claude-local-quota 小组件版式标本索引

规则见 [`ux/widget.md`](../../docs/topics/claude-local-quota/ux/widget.md) 第 3 节（含「用户选定的画法」），
算式见 [`../src/quotaLayout.js`](../src/quotaLayout.js)。文件名省略前缀 `claude-local-quota-`。`*` 代表
`zh-light` 与 `en-dark` 两张。

页面入口：`?surface=widgets&quota=<状态>&widgetClient=<端>`，附加参数 `claudeRows=N`、`codexRows=N`、
`solo=claude|codex`。表中状态省略前缀 `claudeLocal`。

窗口数据只用真实场景：Codex 1 个窗口为 7 天窗；Codex Plus 2 个窗口为 5 小时窗与 7 天窗；都没有专属额度名。
Claude 2 个窗口为 5 小时窗与 7 天窗，3 个再加 Fable。

## medium（286 × 148）

| 场景 | 画法 | 标本 | 入口 |
| --- | --- | --- | --- |
| Codex 1 个窗口 | 大号百分比 | `fill-codex1-widget-medium-*-286.png` | `Confirmed`、`widgetClient=codex`、`codexRows=1` |
| Codex Plus 2 个窗口 | 两行窗口行 | `fill-codex2-widget-medium-*-286.png` | 同上，`codexRows=2` |
| Claude 2，无归属短句 | 窗口行 | `fill-claude2-confirmed-widget-medium-*-286.png` | `Confirmed`、`claudeRows=2` |
| Claude 2，有归属短句 | 窗口行 | `fill-claude2-unconfirmed-widget-medium-*-286.png` | `Unconfirmed`、`claudeRows=2` |
| Claude 3，无归属短句（W1） | 窗口行 | `confirmed-widget-medium-*-286.png` | `Confirmed` |
| Claude 3，有归属短句（W2） | 窗口行 | `unconfirmed-widget-medium-*-286.png` | `Unconfirmed` |
| 无额度数据（W3；单张 `zh-light`） | — | `context-changed-widget-medium-zh-light-286.png` | `ContextChanged` |

## large（286 × 330）

双块都是窗口行；单块只有 1 个窗口时用与 medium 单窗口相同的大号百分比（上限 52 pt），其余单块是窗口行。

「带归属短句」指 Claude 端块标题带 `账号未确认`。

| 场景 | 带归属短句 | 不带 | 入口 |
| --- | --- | --- | --- |
| 双块 Codex 1 + Claude 3 | `unconfirmed-widget-large-*-286.png`（W2） | `confirmed-widget-large-*-286.png`（W1） | `Unconfirmed` / `Confirmed` |
| 双块 Codex Pro 100 + Claude Max 5x（浅色中文） | — | [`real-widget-large-zh-light-286.png`](claude-local-quota-real-widget-large-zh-light-286.png) | `quota=unifiedReal` |
| 双块 Codex 2 + Claude 3 | `fill-dual-codex2-claude3-unconfirmed-widget-large-*-286.png` | `fill-dual-codex2-claude3-confirmed-widget-large-*-286.png` | 同上，`codexRows=2` |
| 双块 Codex 2 + Claude 2 | `fill-dual-codex2-claude2-unconfirmed-widget-large-*-286.png` | `fill-dual-codex2-claude2-confirmed-widget-large-*-286.png` | 同上，`codexRows=2`、`claudeRows=2` |

| 单块场景 | 画法 | 标本 | 入口 |
| --- | --- | --- | --- |
| Codex 1 | 大号百分比 | `fill-solo-codex1-widget-large-*-286.png` | `Unconfirmed`、`solo=codex`、`codexRows=1` |
| Codex 1（W3，Claude 失效；单张 `zh-light`） | 大号百分比 | `context-changed-widget-large-zh-light-286.png` | `ContextChanged` |
| Codex 2 | 窗口行 | `fill-solo-codex2-widget-large-*-286.png` | `Unconfirmed`、`solo=codex`、`codexRows=2` |
| Claude 2 | 窗口行 | `fill-solo-claude2-unconfirmed-widget-large-*-286.png` | `Unconfirmed`、`solo=claude`、`claudeRows=2` |
| Claude 3 | 窗口行 | `fill-solo-claude3-unconfirmed-widget-large-*-286.png` | `Unconfirmed`、`solo=claude`、`claudeRows=3` |

只有 1 个窗口的 Claude medium（以及单块）按同一规则用大号百分比，不另存标本，入口加 `claudeRows=1`。

## 4 到 6 个窗口：只验证完整不裁切

medium 与 large 各用 W4（Claude 4 个窗口，含长模型名与归属短句）：
`many-models-widget-{medium,large}-*-286.png`，入口 `ManyModels`。5、6 个窗口没有单独标本，只做过几何
检查。

## 颜色

进度条：75% 以下蓝、75% 起紫、90% 起告警色。百分比数字：正文色，75% 起紫、90% 起告警色；浅色外观下紫色
数字比进度条深。示例数据没有 90% 以上的窗口，告警色没有标本。

## small

版式与原来相同，数字颜色按上面的规则：`{confirmed,unconfirmed}-widget-small-*-148.png` 与
`context-changed-widget-small-zh-light-148.png`。

## 临界行数（原型画布实测，单行最小尺寸）

| 位置 | 中文 | 英文 |
| --- | --- | --- |
| medium 带归属短句 | 6 | 6 |
| medium 不带归属短句（Claude、Codex） | 7 | 7 |
| large 双块，每块（Claude、Codex） | 7 | 7 |
| large 单个端块 | 18 | 18 |

超过临界行数时先留通用窗口，再按已用比例从高到低，归属短句、登录行与页脚不被遮挡。原生画布与字体不同，
临界行数须在原生上另行实测。
