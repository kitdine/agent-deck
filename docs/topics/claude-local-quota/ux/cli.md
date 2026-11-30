---
status: active
created: 2026-11-28
---

# Claude 本地额度 — CLI

范围：`agentdeck quota` 的文本与 JSON 输出中 Claude 部分的差异，以及该命令新增的本地读取。其余输出结构由 `cmd/agentdeck/quota.go` 的现行渲染与 [CLI 手册](../../../specs/cli-manual.md) 定义，本文不重述。CLI 输出只有英文。

本文为 surface final，已与审定的 [`architecture.md`](../architecture.md) 对齐，数据需求的答复见其 A15。本文与原型冲突时以原型为准。需求见 [requirements.md](../requirements.md) 第 2、5、6 条。

## 1. 样例来源

原型 CLI 页的 `quota` 页签，在 `quota=claudeLocalConfirmed` 或 `quota=claudeLocalUnconfirmed` 下出现，页内同时显示这两个状态。标本为 [`prototype/specimens/claude-local-quota-both-cli-en-dark-1106.png`](../../../../prototype/specimens/claude-local-quota-both-cli-en-dark-1106.png)。

该页按 `renderQuotaText` 的行格式逐项重写：头行、归属句、`%-32s` 对齐的窗口行（每行带自己的观测时间与来源）、有次数时的重置次数。数据与菜单栏、Widget 共用同一份原型数据，三个界面无法各说各话。时间固定写 UTC，使标本与运行它的机器无关。原型没有运行真实 CLI。

## 2. 文本输出

以下为原型按现行 `renderQuotaText` 格式生成的 Claude 部分原文（Codex 部分省略；Codex 只有下文「重置次数」规则的变化，百分比写法本已如此）。窗口标签用 `%-32s` 填充，这是最小宽度：更长的标签不会截断，行会相应变长，与现行 Go 输出一致。

已确认（C1）：

```text
Claude, plan not reported, via claude_local_cache, observed 2026-08-18 14:28:30 UTC
  5-hour window                      22%  resets 2026-08-18 17:50:00 UTC  (observed 2026-08-18 14:28:30 UTC)  (via claude_local_cache)
  7-day window                       18%  resets 2026-08-24 19:30:00 UTC  (observed 2026-08-18 14:28:30 UTC)  (via claude_local_cache)
  Fable (7-day)                      41%  resets 2026-08-24 19:30:00 UTC  tightest  (observed 2026-08-18 14:28:30 UTC)  (via claude_local_cache)
```

未确认（C2）：

```text
Claude, plan not reported, via claude_local_cache, observed 2026-08-18 14:28:30 UTC
  account attribution cannot be confirmed
  5-hour window                      22%  resets 2026-08-18 17:50:00 UTC  (observed 2026-08-18 14:27:30 UTC)  (via claude_statusline)
  7-day window                       18%  resets 2026-08-24 19:30:00 UTC  (observed 2026-08-18 14:28:30 UTC)  (via claude_local_cache)
  Fable (7-day)                      41%  resets 2026-08-24 19:30:00 UTC  tightest  (observed 2026-08-18 14:28:30 UTC)  (via claude_local_cache)
```

规则：

- **重置次数**：剩余或总数至少有一个时照旧输出；两者都没有（包括 `reset_allowance` 为 null）时不输出这一行（用户 2026-11-28 决定，Codex 与 Claude 相同，取代此前的 `reset allowance: not reported`）。JSON 的 `reset_allowance` 与 `reset_allowance_reason` 不变。
- **百分比**：整数（与最近整数相差不到 0.05）不带小数，否则一位，按二进制值舍入、恰好一半时取偶（与 Go 的 `%.1f`、C 的 `printf` 相同，例如 0.25 为 0.2%），与菜单栏、Widget 相同；即现行 `quotaPercentText`。
- **归属句**：按 `attribution_confirmed`：为 true 时不输出 `account attribution cannot be confirmed`，与 Codex 相同；为 false 时照旧输出。
- **按模型窗口**：沿用 Codex 每模型窗口的现有行格式，标签为 `<模型显示名> (<窗口跨度>)`，例如 `Fable (7-day)`。`tightest` 标记在所有窗口中比较，包括按模型窗口。
- **来源与时间**：本地缓存的来源值为 `claude_local_cache`。头行写合并后观测时间最新的窗口的来源与时间；每行写自己的来源与观测时间，与现行渲染一致。缓存窗口的观测时间是缓存的 `fetchedAtMs`。C2 中 5 小时窗来自取不到账号比较值的 StatusLine 捕获，所以它的行写 `via claude_statusline`，且它是缺少同账号证据的窗口。
- **套餐**：头行的套餐是额度侧字段，Claude 的额度来源不提供套餐，因此仍为 `plan not reported`。
- **身份**：订阅账号与套餐辨识规定 CLI 文本不输出身份行，本主题保持不变；身份与 `quota_association` 只出现在 JSON 中。

## 3. JSON 输出

`agentdeck --format json quota` 的 `data.clients[]` 中 Claude 对象的变化。字段名为现有名称，新取值按架构 A2、A3、A4、A13 命名。

| 字段 | 变化 |
| --- | --- |
| `attribution_confirmed` | 按需求第 6 条计算，可以为 true |
| `source`、`windows[].source` | 新增取值 `claude_local_cache` |
| `windows[]` | 可以包含按模型窗口：`label` 为模型显示名，`key` 为 `seven_day_model:<slug>`（例如 `seven_day_model:fable`），并带 `window_minutes`、`used_percent`、`resets_at`、`observed_at`、`source` |
| `tightest_window_key` | 可以指向按模型窗口 |
| `identity.quota_association` | 原来对 Claude 恒为 null，现为 `confirmed`、`unconfirmed` 或 null，取值同需求第 6 条 |
| `identity.source` | 新增 `claude_local_config` |
| `identity.plan_display` | 来源改为本地文件；`raw[]` 按架构 A3 列出 `organizationType` 与 `organizationRateLimitTier` 中的安全原值（两个、一个或没有）；映射成功时 `state` 为 `known`，未收录组合或只有一个安全值时为 `raw_only`，都为空或任一不安全时为 `missing` 且 `raw[]` 为空 |

JSON 标本（只展开 Claude 对象）位于 [`prototype/specimens/`](../../../../prototype/specimens/)：`claude-local-quota-cli-json-{confirmed,unconfirmed,context-changed}.txt` 与对应的 `*-cli-json-en-dark-1106.png`。三段的差别：

| 字段 | confirmed | unconfirmed | context-changed |
| --- | --- | --- | --- |
| `attribution_confirmed` | `true` | `false` | `false` |
| `identity.quota_association` | `"confirmed"` | `"unconfirmed"` | `"unconfirmed"`（新登录已识别，卡片没有窗口） |
| `windows` | 三个窗口，均为 `claude_local_cache` | 5 小时窗为 `claude_statusline`，观测于 14:27:30 | `[]` |
| `quota_context` | null | null | `{"invalidated_at": …, "reason": "context_changed"}` |

身份不是 `identified` 时，`identity.quota_association` 为 null，与 Codex 现有行为相同。新增的取值与窗口不改变现有字段的类型。按架构 A13 与 A14，`docs/specs/cli-manual.md` 新增一条约定：JSON 消费者须容忍未知的来源值、窗口键与原因值。

## 4. 本地读取

用户于 2026-11-27 选定：`agentdeck quota` 在显示前读一次本地 `.claude.json`，在内存中与已存状态合并后展示，不运行 `claude` 命令，也不写入。文本与 JSON 使用同一份内存投影。命令说明中的 "It reads stored state only, probes no client, and writes nothing" 改为说明它还读取本地缓存文件，并且仍不探测、不写入。

按以下顺序判定，先命中的规则生效；已存状态为任何原因的失效而文件已识别账号、且无法确认为同一账号时，不论有无密钥，都按规则 5；确认为同一账号的仍按规则 6：

| 顺序 | 情形 | 是否读文件 | 显示的窗口 | 归属 |
| --- | --- | --- | --- | --- |
| 1 | 门禁关闭（读取开关、客户端选择或官方服务商不允许），或尚无数据库（全新安装，门禁默认关闭） | 否 | 与现在相同 | 与现在相同 |
| 2 | 文件不存在、不可读或无法解析 | 读取失败 | 只显示已存状态；不新增错误行，退出码不变 | 按已存状态 |
| 3 | `oauthAccount` 缺失，或其邮箱、组织为空以致比较值无法派生 | 是 | 只显示已存状态 | 按已存状态 |
| 4 | 尚无身份密钥或已存身份（例如从未运行过刷新），且已存状态不是失效 | 是 | 缓存有效时只显示文件窗口；缓存作废时没有窗口 | 未确认 |
| 5 | 文件身份与已存的当前身份不一致，包括已存状态为已退出、非订阅等失效而文件已识别账号 | 是 | 新身份优先：已存窗口属于旧账号，不显示；缓存有效时只显示文件窗口，缓存作废时没有窗口 | 未确认；`identity` 显示新身份 |
| 6 | 文件身份与已存身份一致 | 是 | 缓存有效时逐窗口取观测时间较新者（文件窗口按 `fetchedAtMs`），并按架构 A4 的修剪条件在内存中去掉缓存 `limits[]` 已不再列出的按模型窗口；缓存作废时只显示已存窗口 | 按需求第 6 条计算 |

「缓存有效」指文件内缓存的 `accountUuid` 与 `oauthAccount.accountUuid` 一致，否则整份缓存作废。

标本：原型 CLI 页以 `cliCase=fileIdentityChanged&cliTab=json` 打开，文件为 `prototype/specimens/claude-local-quota-cli-json-file-identity-changed.txt`、`claude-local-quota-cli-text-file-identity-changed.txt` 与 `claude-local-quota-file-identity-changed-cli-json-en-dark-1106.png`。

第 5 行覆盖缓存滞后的组合：已存身份是 A，文件的 `oauthAccount` 已是 B，而内嵌缓存仍属 A。此时 A 的缓存作废，A 的已存窗口也不显示，文本与 JSON 都不再展示或确认 A 的额度：Claude 文本块只有头行与归属句两行，没有窗口行，也没有重置次数行；JSON 为 `windows: []`、`attribution_confirmed: false`，`identity` 为已识别的 B，`quota_association` 为 `unconfirmed`。

## 5. 数据需求

本界面请 [`architecture.md`](../architecture.md) 供给以下内容，或说明拒绝的理由：

| 字段或行为 | 用途 |
| --- | --- |
| `claude_local_cache` 来源值 | 头行与窗口行 |
| 按模型窗口的标签、跨度与键 | 窗口行与 `tightest` |
| CLI 内存投影：门禁、身份比较、合并与失败处理 | 第 4 节 |
| 每窗口的来源与观测时间 | 窗口行 |
| `identity.quota_association` 与 `attribution_confirmed` 的计算，及身份侧套餐投影和本地来源名 | JSON 第 3 节 |
| 失效后重置次数等字段的原因取值：架构 A9 定为 `failure` null、`reset_allowance_reason` 为 `not_reported`，标本已据此更新，文本为头行与归属句（`claude-local-quota-cli-text-context-changed.txt`） | context-changed 的 JSON 与文本 |
| 第 5 行内存投影的取值：现行代码在没有已存观测时输出 `never_probed` 与 `Claude: no figures, not yet observed`；本界面要求 `failure` 与 `quota_context` 为 null、`reset_allowance_reason` 为 `not_reported`，文本为头行与归属句；架构 A9 采纳 | 换号且缓存滞后时的文本与 JSON |

## 6. 标本能证明什么

标本确定行格式、对齐与两种状态的差异，并证明窗口行在 32 列标签宽度内放得下 `Fable (7-day)`。它不能证明真实 CLI 的输出；实现任务须用隔离夹具运行真实命令，并与本文对照。
