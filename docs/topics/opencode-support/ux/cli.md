---
status: active
created: 2026-12-19
updated: 2026-12-19
---

# OpenCode 综合用量与对账：CLI 最终设计候选

沿用现有综合用量的视图；全历史累计和当前明细的比较使用独立行式命令。
两者的字段与不同分母见[架构](../architecture.md#三种数字与消费口径)。

## 现有综合报表

| 入口 | OpenCode 用量 |
| --- | --- |
| `usage summary [daily\|weekly\|monthly]` | 默认总量含已记账 OpenCode 有日期明细；范围、隐式扫描与 `--no-scan` 原有语义不变。 |
| `usage stats`、`usage stats --client opencode`（含现有 `--interactive`） | 未限客户端时 OpenCode 纳入 `All` 和客户端排行；选中 OpenCode 时趋势、缓存、会话和模型使用该客户端数据。`--client opencode --provider <id>` 匹配原生 Provider ID；同名模型行带 Provider，不合并。 |
| `usage sessions` | 现有会话用量表含 OpenCode 会话统计（以已记账明细推出）；不新增全文、会话操作或信号。 |

不在上述视图加累计、差额或新的全屏状态。沿用已定价/未定价、范围级失败和已有
`partial`/`warnings`。按[现行显示成本](../../../specs/cli-manual.md#L608-L620)
读取 `pricing.cost`，完整显示金额，部分显示 ≈ 加已算小计，无已计价调用沿用原不可用
文案。已知实付仍只取有支付依据的部分，缺实付不抹去可计价调用。
summary、stats 的 `MAPPED` 和 `UNPRICED` 以 `provider/model` 表示该端模型，按
客户端、原生 Provider 与原模型联结缺价原因，不能把另一端同名模型的缺价传过来。
JSON 的结构化映射和缺价行给出 `provider_id`，原字符串数组采用可辨限定名。
未掌握 OpenCode
信号分类时不把缺失当成 0 次操作。

OpenCode 单端 `usage stats` 三条输出路径都成功返回统计。普通文本在现有
`WARNINGS` 区显示新增英文 `Work signals unavailable for OpenCode.`。JSON 省略
`data.signals`，外层 `warnings` 含 `work_signals_unavailable`，功能缺口本身不置
`partial`；现有交互统计在 `COVERAGE → WARNINGS` 详情显示同一句。
`--activity` 仍要求 `--model`，模型工具明细在 OpenCode 显示不可用。
`usage signals --client opencode` 仍返回不支持客户端的参数错误。综合信号只计算
原三端；综合用量含 OpenCode。

## 命令与输出层级

```text
agentdeck usage reconcile --client opencode
  [--group-by project|session|provider|model|day]
  [--project <id>] [--session <id>]
  [--page <n>] [--limit <n>] [--no-scan] [--format text|json]
```

`--client opencode` 必填；缺失、其他客户端、非法分组及无效分页按现有参数错误协议
处理。不存在的有效键或互不匹配的项目/会话组合返回空结果。先应用精确 ID 筛选，
再分组排序，最后分页。默认 `project`、第 1 页、20 行；`--limit` 上限 200，
文字与 JSON 一致。日按新到旧；项目用显示名后按 ID、会话按 ID、Provider 和模型用
原生 ID 字典序（模型先 Provider）。分页不会改变覆盖和差额的筛选范围。项目和会话
组为全历史，列 `Database total / Attributed / Difference`；其余组只列
`Attributed`（日组只显示有可靠事件日期的当前明细，按本机时区）。项目/会话另显示
`Retained usage`，是已确认从当前库消失的既有计量；与前三列独立，不充当差额成分。

默认先走复用的扫描协调入口，再读本地发布代际；`--no-scan` 仅读旧代际的数据，
不打开 OpenCode SQLite。顶部依次标明范围、来源状态、数据时间；
项目与会话按原生 ID 显示，JSON 返回完整限定号；歧义裸号按参数错误提示改用限定号。
随后为分组、五列、
覆盖与分页。少读、等待、失败的原因不显示文件路径。成功只读空库与无匹配项不是错误，
单次命令部分成功沿用现行 envelope 的 `partial`/`warnings`，没有可读的 AgentDeck
状态且无法产生响应时才使用现行错误 envelope 和对应非零退出。

## 状态与英文终端标本

沿用[共享 Product Prototype 的 CLI surface](../../../../prototype/README.md)
的英文逐字符输出、普通行式视图、无数据状态和 stderr 进度层；下面是该层级下的
新增字符标本（合成值）。共享舞台 `preview.html?surface=cli&oc=current` 在同一页
呈现综合统计和独立对账，前者含同名模型、缺价及信号不可用，后者明确区分两种
五列向量、差额和留存。文本保持英文，浅/深两种主题按现有惯例。标本说明层级和
文案，不构成命令运行证明；最终 UX 和标本须先于分解获批。

两张图使用同一合成输入。命令和 `stdout excerpts` 在终端标题栏，统计仅节选
[既有抬头、两列 KPI、映射与告警](../../../../cmd/agentdeck/usage_stats_layout.go#L21-L73)；
趋势、排行、缓存、覆盖和详情等未截入，正式输出保持原顺序与宽度规则。对账独立展示。
230 个已记账 Token 包括留存的 39；两次有价调用共 115 Token，按合成响应映射及
每百万 2,000 USD 计 ≈$0.23，另一次缺价。全部客户端显示 ≈$0.83，已知实付仍 $0.60。
[时间](../../../specs/cli-design.md#L4877-L4908)按机器本地显示至秒并标时区；下列
当前例的 `reconciliation.as_of` 为 `2026-08-18T14:01:00Z`，代表最近核对；完整定稿可能早于这一时间。
缓存例的 `last_snapshot.as_of` 为 `2026-12-19T14:00:00Z`。自动化输出保持 UTC。

| 标本 | 核对 | Git blob |
| --- | --- | --- |
| [cli-en-light.png](prototype/cli-en-light.png) | 英文浅色。综合统计和独立对账同页对照。 | `c994de71e865e21226f9a9d56913056ae872ed18` |
| [cli-en-dark.png](prototype/cli-en-dark.png) | 英文深色。覆盖和信号告警均可辨认。 | `cff2957e79a05693787805fd11021fb124a4a9d4` |

```text
OpenCode usage — All history — Session
History coverage: complete · 2026-08-18 07:00:00 America/Los_Angeles
Current reconciliation · Checked: 2026-08-18 07:01:00 America/Los_Angeles

session-02 (Project Alpha · project-01)
Token column        Database total   Attributed    Difference
Input                          120          100           +20
Output                          19           24            -5
Reasoning                        3            3             0
Cache read                      64           64             0
Cache write                      0            0             0
Comparison: mixed
Difference = database total - attributed.
Retained usage (separate): Input 25; Output 4; Reasoning 0; Cache read 10; Cache write 0
Coverage: 0 pending, 0 unattributed, 0 without a usage date
Page 1 · 1 result
```

```text
OpenCode usage — All history — Model
History coverage: complete · 2026-08-18 07:00:00 America/Los_Angeles
Current reconciliation · Checked: 2026-08-18 07:01:00 America/Los_Angeles
Attributed only
provider-a/model-x  Input 40  Output 10  Reasoning 2  Cache read 24  Cache write 0
provider-b/model-x  Input 60  Output 14  Reasoning 1  Cache read 40  Cache write 0
Page 1 · 2 results
```

```text
OpenCode usage — Session
History coverage: complete · 2026-12-20 06:00:00 America/Los_Angeles
session-02 · Current reconciliation unavailable: session exceeds the read budget.
Current input: database total n/a · attributed n/a · difference n/a · retained n/a
Last complete reconciliation · 2026-12-19 06:00:00 America/Los_Angeles
Cached input: database total 120 · attributed 100 · difference +20 · retained 25
```

| 状态 | 用户可见行为 |
| --- | --- |
| 刷新中/等待 | 复用扫描协调的 stderr 进度。默认读取请求可取消；stdout 不先输出不完整 JSON。 |
| 当前、真零、空页 | 当前成功代际显示 `Current reconciliation` 与对应时间；真实 0 显示 `0`。当前库没有会话显示 `No OpenCode usage in this database.`；筛选/分页无匹配显示 `No matching rows on this page.` |
| 当前、部分归属 | `Coverage: … pending, … unattributed, … without a usage date`；已知数仍可读；未知列用 `n/a`；差额方向与 `partial` 独立，负数显示 `-`、正数显示 `+`，不可比较不显示 0。 |
| 完整清单确认会话缺席 | `Source row not present`；当前 C/A 和差额均为 `n/a`。 `Retained usage (separate)` 显示确认缺席时、该观察点之前的全部已计历史。已定稿后删除和从未定稿即删除采用相同口径。旧定稿里的留存若另列，仍标旧、不冒充这次的留存。恢复不产生新消费。 |
| 旧结果 | 当前数值均为 n/a；另列 `Last complete reconciliation`、旧时间及 `Cached …`。 `--no-scan` 的原因另标，不能把旧数值放进当前字段。 |
| 未安装/无库，首次无缓存 | `OpenCode database not found.`，不提示登录，不把未安装画成零计量；若之前已登记则显示旧结果和来源缺失。 |
| 未知格式、不可用，首次无缓存 | `OpenCode database format is not supported.` 或 `OpenCode usage unavailable.`，无数值；先前成功的用量可保留并带明确原因。 |
| `--no-scan` 未有成功结果 | `No cached OpenCode usage. Run without --no-scan.`；明确未读取，不推断未安装。 |

### 历史覆盖与当前对账

综合命令仍显示历史覆盖。对账结果标题之后、首个会话行之前显示范围状态；单会话行在标识后显示自身原因。
混合范围显示具体计数：例如现有 3 个会话，1 个可对账，1 个待对账，1 个超限。首行英文
`Current reconciliation: 1 unavailable · 1 pending`，中文「当前对账：1 个不可用 · 1 个待处理」。
三个会话按既有筛选和分组顺序保留，已完成行正常展示。项目行按列汇总已定稿、C 和 A 可比较的会话，显示
这部分的小计与不可比较会话数；只有没有可比较成员的列为 null，真正确认的空范围才为 0。Provider、模型和
日分组只累加可用的当前明细，对部分覆盖照常标缺口；不合计 C 或差额。单会话超限英文用
`Current reconciliation unavailable: session exceeds the read budget.`，中文用「当前对账不可用：会话超出读取预算。」
普通超时显示 `Current reconciliation timed out; retry scheduled.`／「本次当前对账超时，已安排重试。」。
当前值和留存未知显示 n/a，缓存向量仅在“最后完整对账”分段显示。上方第三个标本与下方 JSON 为同一行的
合成对照。混合范围标本的用量和历史金额按实际历史覆盖展示，不出现“没有用量”。

项目行标本 CLI-OC-PROJECT-MIXED，三个会话中仅一个可比较：

```text
Project Alpha · Current reconciliation: 1 unavailable · 1 pending
Input: database total 120 · attributed 100 · difference +20
Coverage: partial · 1 comparable, 2 not comparable
Comparable sessions checked through: 2026-08-18 07:01:00 America/Los_Angeles
```

中文「覆盖：部分 · 1 个可比较，2 个不可比较」。小计不含两条未定稿数据；JSON 的向量在有可比较成员的列
仍然给值，项目行用 `comparable_sessions=1`、`not_comparable_sessions=2` 表达覆盖。
`comparison` 继续输出原有方向枚举，不新增 partial 枚举。确认缺席不参与这些 C/A 小计，保留本次留存向量和 `retained_as_of`，例如未曾定稿的会话删掉时
`C / A / difference = null`，已提交的 100 仍显示为本次留存 100。

精确会话筛选先限定相关成员。按项目筛选后的 Provider、模型与日分组共用该筛选范围的覆盖，
明细行继续只列已核对的 A。

`source.as_of` 等于最后完整历史覆盖的 `history_coverage.as_of`。`reconciliation.as_of` 仅给当前成功核对的时间，
头部复用时可以推进。会话的 `reconciliation.snapshot_as_of` 是生成 C/A 的源读视图时间，保持原值直到下一次定稿。
范围展示参与可用合计的最早核对时间，不假设有单一快照时间。只有旧定稿时，旧向量和时间在本行的
`last_snapshot`；确认缺席的新留存不放进旧快照。机器输出固定 UTC。

```json
{
  "schema_version": 1,
  "command": "usage reconcile",
  "generated_at": "2026-12-20T14:01:00Z",
  "partial": false,
  "warnings": [],
  "error": null,
  "data": {
    "source": {
      "state": "current", "reason": null, "cached": false,
      "as_of": "2026-12-20T14:00:00Z",
      "history_coverage": {"state": "complete", "as_of": "2026-12-20T14:00:00Z"},
      "reconciliation": {
        "state": "unavailable", "reason": "session_view_limit", "as_of": null,
        "snapshot_as_of": null, "pending_count": 0, "unavailable_count": 1
      }
    },
    "group_by": "session",
    "filters": {"client": "opencode"},
    "page": 1, "limit": 20, "total_rows": 1,
    "coverage": {"pending": 0, "unattributed": 0, "without_usage_date": 0},
    "rows": [{
      "session_id": "session-02",
      "source_member_state": "present",
      "reconciliation": {"state": "unavailable", "reason": "session_view_limit", "as_of": null, "snapshot_as_of": null},
      "cumulative": null, "attributed": null, "difference": null, "retained": null, "retained_as_of": null,
      "comparison": "unknown",
      "last_snapshot": {
        "as_of": "2026-12-19T14:00:00Z",
        "cumulative": {"input": 120, "output": 19, "reasoning": 3, "cache_read": 64, "cache_write": 0},
        "attributed": {"input": 100, "output": 24, "reasoning": 3, "cache_read": 64, "cache_write": 0},
        "difference": {"input": 20, "output": -5, "reasoning": 0, "cache_read": 0, "cache_write": 0},
        "retained": {"input": 25, "output": 4, "reasoning": 0, "cache_read": 10, "cache_write": 0},
        "comparison": "mixed"
      }
    }]
  }
}
```

## 可读性、输入与机器契约

- AgentDeck 支持的 macOS 终端和重定向都走同一行式路径；80 列及以上按显示单元
  对齐，40–79 列堆叠长维度与五项列，不隐藏差号、数据状态或差额解释；不足 40 列
  仍逐字段输出，由终端换行。按显示单元处理 CJK、组合字符和 emoji；剔除来源的换行、
  控制字符和 ANSI，长标签可以换行、不能截断唯一 ID。高度不限制内容，靠外部滚动与分页。
- 不读 stdin，不要确认键、raw mode、光标动画或备用屏。Ctrl-C/取消走现有命令上下文
  并释放读视图；`NO_COLOR`/`--no-color`/`TERM=dumb`/管道无 ANSI，不靠颜色传递状态，
  无装饰版使用 ASCII 分隔。`--quiet` 不消音失败/缺口告警，报表仍在 stdout。
- JSON 复用现有 `schema_version`、`command`、`generated_at`、`data`、`warnings`、
  `partial`、`error`。`data` 给 `source {state,reason,as_of,cached}`、`group_by`、
  `filters`、`page`、`limit`、`total_rows`、`coverage`、`rows`；源对象的两个轴及各自时间见上例。`day` 组额外给出
  `timezone`。来源状态至少区分
  `current`、`cached`、`absent`、`unsupported`、`unavailable` 和 `not_scanned`；
  有旧代时原因通过 `reason` 说明。项目/会话行有 `attributed`、`cumulative`、
  `difference`、`comparison`、`retained` 及源成员状态；Provider/模型/日行只需
  `attributed` 和维度键。待完成、无归属、无日期分别计数。
  向量顺序约定为 `input`、`output`、`reasoning`、`cache_read`、`cache_write`；
  JSON 每列整数或 `null`，不可供应的整组省略，`rows` 始终为数组。不含价格、
  配额、提示词或路径。供应与来源见[架构](../architecture.md#cli-与桌面字段供应)。
- 验证使用合成样本比对 text/JSON 方向、真正 0 和 `null`、中文长标签、
  40/80/120 宽度、管道、ANSI 与 stderr 隔离；断言筛选在分页前、同名不同 Provider
  分行、`--no-scan` 的源打开次数和跨午夜日期。对照删除前后综合量守恒，
  以及综合命令缺价、不合并同名模型且不改变既有客户端输出。没有新全屏或键盘状态。
