---
status: active
created: 2026-11-18
---

# CLI 计价展示

2026-11-30 用户决定，CLI 只显示一个 `COST`。该决定取代原来的 API 等价、渠道估算、参考与已知小计显示顺序。

| 状态 | 文本示例 | JSON `pricing.cost` |
| --- | --- | --- |
| 完整 | `USD 0.24` | `complete`，`amount` 和 `known_amount` 为相同十进制字符串 |
| 部分 | `≈USD 0.24` | `partial`，`known_amount` 有值 |
| 无金额 | `Unavailable` | `unavailable`，两个金额字段为 `null` |
| 已计价零额 | `USD 0.00` | `complete`，保留零 |

文本保留两位小数，正额不足一分时显示 `<$0.01`。缺价模型使用 `UNPRICED` 列表。

`usage stats` 使用计价金额计算排序、峰值和占比，缺价组仍保留 token 和调用数。 `session show --tokens` 显示逐调用 token 数、执行档、单价、来源和适用的订阅政策。 `pricing.unpriced_models` 指明有缺项的模型。

运行 `agentdeck price update` 拉取当前目录。用 `agentdeck price update --file snapshot.json` 重放本地固定快照。 `price status` 和 `price history` 提供来源、版本和摘要。[CLI 手册](../../../specs/cli-manual.md#price)
