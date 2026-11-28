---
status: active
created: 2026-11-28
---

# Claude 本地额度 — 菜单栏

范围：菜单栏「额度」页中 Claude 卡片因本地优先采集产生的差异。页签条、卡片顺序、窗口行、重置三语义、额度时间与 [订阅额度的菜单栏 UX](../../subscription-quota/ux/menubar-quota.md) 相同；身份区域的布局、行 a 至 d 与 [订阅账号与套餐辨识的菜单栏 UX](../../subscription-account-identity/ux/menubar.md) 相同。本文不重述它们，只写差异。

本文为 surface final，已与审定的 [`architecture.md`](../architecture.md) 对齐，数据需求的答复见其 A15。本文与原型冲突时以原型为准。需求见 [requirements.md](../requirements.md) 第 5、6、7 条。

## 1. 样例来源

样例来自共享产品原型 [`/prototype/`](../../../../prototype/)，以下 `quota=` 变体由本主题新增。

| 状态 | 原型入口 | 证明什么 |
| --- | --- | --- |
| L1 本地读取，同账号已确认 | `claudeLocalConfirmed` | 顶部归属句消失；行 d 为确认文案；按模型窗口行；来源为本地缓存；套餐 Max 5x |
| L2 本地读取，归属未确认 | `claudeLocalUnconfirmed` | 顶部归属句显示；行 d 为未确认文案；缺证据的窗口来自无比较值的 StatusLine 捕获 |
| L3 登录变化，旧额度失效 | `claudeLocalContextChanged` | 卡片沿用现有「已失效」；身份区域显示新登录并标为关联未确认 |
| L4 未收录的套餐组合 | `claudeLocalRawPlan` | 登录套餐行同时显示两个安全原值，不判为冲突 |
| L5 多个按模型窗口 | `claudeLocalManyModels` | 两个按模型窗口（含长模型名）与归属句同时出现时的容量与窄宽度表现 |
| L6 探测失败但保留窗口 | `claudeLocalUsageFailedRetained` | 失败显示与已确认的归属可以同时出现 |
| 既有状态 | 不变 | 本主题没有改动任何既有 `quota=` 变体的渲染；192 个既有页面的产品 DOM 与改动前一致 |
| 窄宽度 / 英文 | stage bar 选 `280 pt` / `EN` | 窄宽度下的标签取舍 |

渲染标本位于 [`prototype/specimens/`](../../../../prototype/specimens/)，文件名以 `claude-local-quota-` 开头：

- L1、L2：`{confirmed,unconfirmed}-popover-{zh,en}-{light,dark}-{420,280}.png`，共 16 张；
- L3：`context-changed-popover-{zh,en}-light-420.png`、`context-changed-popover-en-dark-280.png`；
- L4：`raw-plan-popover-{zh,en}-light-420.png`、`raw-plan-popover-en-dark-280.png`；
- L5：`many-models-popover-{zh-light-420,en-dark-280}.png`；
- L6：`usage-failed-retained-popover-{zh,en}-light-420.png`、`usage-failed-retained-popover-en-dark-280.png`。

截图时展开了滚动区域，因此图片高度不代表面板的实际高度。原型改动与标本的内容标识由本文评审记录中的 manifest SHA-256 绑定。

## 2. 与 Codex 的对齐

Claude 卡片改用 Codex 卡片现有的表现，不新增元素种类。

| 元素 | Codex 现状 | Claude 现状 | 本主题之后的 Claude |
| --- | --- | --- | --- |
| 卡片顶部归属句 | `attribution_confirmed` 为 true 时不显示 | 始终显示 `无法确认账号归属` | 按 `attribution_confirmed` 显示或隐藏，与 Codex 相同 |
| 身份区域行 d | 按 `quota_association` 显示确认或未确认 | 不显示 | 按 `quota_association` 显示，文案与 Codex 相同 |
| 按模型的窗口行 | `codexPlus` 中按 limitId 多行 | 只有 5 小时与 7 天 | 增加 `Fable · 7 天窗` 这类行，复用同一组件 |
| 来源行 | 来源名 · 读取时间 | `claude /usage` 或 `Claude 状态栏` | 新增来源值 `claude 本地缓存` |
| 套餐 | 额度侧标题胶囊 + 身份侧登录套餐 | 额度侧写 `额度来源不提供套餐`，身份侧来自 `auth status` | 额度侧不变；身份侧登录套餐改从本地文件读取 |

套餐仍属于身份侧：本地文件中提供套餐的是 `oauthAccount`，额度缓存本身不含套餐，所以额度侧继续显示 `额度来源不提供套餐`。不在卡片标题上增加套餐胶囊。

## 3. 状态矩阵

| 状态 | 顶部归属句 | 窗口 | 来源行 | 身份区域 |
| --- | --- | --- | --- | --- |
| L1 | 不显示 | 5 小时窗、7 天窗、`Fable · 7 天窗` | `claude 本地缓存 · 2分钟前读取` | 当前登录、组织与登录套餐 `Max 5x`、读取时间、行 d `与此卡额度为同一账号` |
| L2 | `无法确认账号归属` | 同 L1 | `claude 本地缓存 · 2分钟前读取` | 同 L1，行 d 为 `与此卡额度的账号关联未确认` |
| L3 | `无法确认账号归属` | 由一行「已失效」替代，原因为 `登录上下文已变化，旧额度已失效`；与原生门控一致，没有窗口时不显示额度侧套餐行与官方重置次数行 | `—` | 新登录的脱敏邮箱、组织与登录套餐、读取时间，行 d 为 `与此卡额度的账号关联未确认`（Claude 的行 d 依赖架构 A13 放开只对 Codex 开放的限制） |
| L4 | 同 L1 | 同 L1 | 同 L1 | 登录套餐行显示 `claude_team · default_claude_team` |
| L5 | 同 L2 | 5 小时窗、7 天窗、`Fable · 7 天窗`、`Opus 5.5 (1M context) · 7 天窗` | 同 L2 | 同 L2 |
| L6 | 不显示 | 三个窗口全部保留；窗口之前加一行失败说明 `探测失败`，沿用归属句的样式与现有文案 | `claude 本地缓存 · 2分钟前读取` | 同 L1，行 d 为 `与此卡额度为同一账号` |

规则：

- **确认条件**：顶部归属句与行 d 的确认文案取决于同一组条件：身份为 `identified` 且为当前；卡片至少显示一个窗口；每个显示的窗口都有同账号证据。见需求第 6 条。
- **卡头的来源与时间**：取合并后观测时间最新的那个窗口的来源和观测时间。缓存窗口的观测时间是缓存的 `fetchedAtMs`，不是 AgentDeck 读文件的时间。例：缓存于 14:20 获取、14:30 被读取，StatusLine 于 14:25 捕获了 5 小时窗；14:25 晚于 14:20，所以 5 小时窗取 StatusLine 的值，卡头显示 `Claude 状态栏` 与 14:25。
- **L2 的数据**：标本中缓存于 14:28:30 获取，且这次缓存没有 5 小时项；5 小时窗来自 14:27:30 的 StatusLine 捕获，取不到账号比较值，所以它是缺证据的窗口。最新的窗口是缓存窗口，卡头显示 `claude 本地缓存`。
- **L3**：新登录已识别，但卡片上没有带证据的窗口，因此行 d 为未确认。身份不是 `identified`（已退出、非订阅、未知）时，行 d 不出现，沿用现有 M3、M5 的呈现。
- **L4**：登录套餐行同时显示两个安全原值 `claude_team · default_claude_team`，满足需求第 7 条；悬停提示与无障碍名称同样包含两个值。现有登录套餐行不换行、超长时省略；只在显示两个原值时允许换行（英文 280 pt 下折成两行），用现有文字样式，不新增组件。
- **L5**：两个按模型窗口与归属句同时出现时，菜单栏在 420 与 280 pt 下都没有溢出或省略；280 pt 按窄宽度规则出现三行 `7 天窗`。
- **其他情形的归属**：以下情形沿用现有样式，只写本主题带来的取值：

  | 情形 | 卡片 | 顶部归属句 | 行 d |
  | --- | --- | --- | --- |
  | 本地来源暂时不可用，回到 v0.7.5 路径（需求第 4 条） | 已存窗口照常显示；之后到来的窗口来自 `claude /usage` 文字或 StatusLine | 按实际显示的窗口计算：已存的缓存窗口保留其证据，后来的文字或无比较值的 StatusLine 窗口没有证据 | 身份为 `identified` 时，按同一结果显示确认或未确认 |
  | `/usage` 普通探测失败（超时、退出失败等），已存窗口保留（L6） | 已存窗口照常显示，沿用现有失败显示 | 按保留的窗口与当前身份计算；保留的缓存窗口有证据且身份为当前时为已确认，不显示 | 同左 |
  | `/usage` 解析失败（`parse_failed`） | 沿用现有呈现：不显示窗口，卡头使用失败时间 | 显示（没有窗口） | 身份为 `identified` 时显示未确认 |
  | 失败之后读到观测时间更新的有效缓存或 StatusLine | 卡片改为显示新窗口，不再显示失败 | 按第 6 条重新计算 | 按第 6 条重新计算 |
  | 卡片没有窗口（如从未读到额度） | 沿用现有空状态 | 显示 | 身份为 `identified` 时显示未确认；否则不显示 |
  | 身份到期（`freshness` 不是 `current`，现有 M10） | 窗口照常显示 | 显示 | `quota_association` 为 `unconfirmed`，显示未确认文案；邮箱沿用 M10 的「上次识别的登录」呈现 |
  | 额度过期（数据年龄超过允许值） | 按现有规则标为过期 | 不受影响，仍按第 6 条计算 | 不受影响 |

  额度过期与身份到期是两件事：前者只影响窗口的新旧标记，后者使归属不能确认。
- **过期**：沿用现有过期判定，只是数据年龄改按缓存的获取时间计算。空闲时 `/usage` 间隔加倍，数据年龄可能超过允许值，这时按现有规则显示过期，不新增标签。

## 4. 文案

| 位置 | zh | en |
| --- | --- | --- |
| 来源行（本地缓存） | `claude 本地缓存 · 2分钟前读取` | `claude local cache · read 2 minutes ago` |
| 顶部归属句（未确认） | `无法确认账号归属` | `account attribution unconfirmed` |
| 窗口标签（420 pt） | `5 小时窗`、`7 天窗`、`Fable · 7 天窗` | `5h window`、`7d window`、`Fable · 7d window` |
| 身份区域 | `当前登录 c***e@example.test`；`组织: Kitdine Labs · 登录套餐: Max 5x` | `Signed in c***e@example.test`；`Organization: Kitdine Labs · Sign-in plan: Max 5x` |
| 行 d（已确认） | `与此卡额度为同一账号` | `Same account as this quota` |
| 行 d（未确认） | `与此卡额度的账号关联未确认` | `Not confirmed as the account behind this quota` |
| 套餐悬停提示（已映射） | `Claude Max 5x（原值 claude_max）` | `Claude Max 5x (raw value claude_max)` |
| 套餐悬停提示（未收录） | `claude_team（原值 claude_team · default_claude_team）` | `claude_team (raw values claude_team · default_claude_team)` |
| 失效（L3） | `已失效`、`登录上下文已变化，旧额度已失效` | `Discarded`、`Sign-in context changed; earlier quota discarded` |
| 探测失败但保留窗口（L6） | `探测失败` | `probe failed` |

除本地缓存来源名与未收录套餐的双原值提示外，其余文案都是现有文案。

## 5. 窄宽度

280 pt 下沿用 [订阅额度菜单栏 UX 的窄宽度规则](../../subscription-quota/ux/menubar-quota.md#narrow-bound)：按模型窗口的标签去掉模型名，只保留窗口跨度，完整标签保留在悬停提示和无障碍名称中。因此 L1、L2 在 280 pt 下会出现两行 `7 天窗`。这与 Codex 多额度行在窄宽度下的现有表现相同；本主题不改变该规则。测量工具在菜单栏的 48 个新状态用例上没有报告溢出或截断（L1 至 L6 共 6 个状态，各有中英文、浅深色、420 与 280 pt 共 8 个组合）；其中 L6 在中英文、浅深色、420 与 280 pt 的 8 个组合上另做了严格几何检查（内容超出卡片、相邻内容重叠、文字省略、横向溢出），全部通过。

## 6. 数据需求

本界面请 [`architecture.md`](../architecture.md) 供给以下字段，或说明拒绝的理由：

| 字段 | 用途 |
| --- | --- |
| Claude 的 `attribution_confirmed`，按需求第 6 条计算 | 顶部归属句 |
| Claude 的 `identity.quota_association`（`confirmed` / `unconfirmed` / null） | 行 d |
| 每个窗口的来源与观测时间，以及是否带同账号证据 | 确认条件与来源行 |
| 按模型窗口的稳定窗口键、模型显示名与窗口跨度 | 窗口行标签，以及窄宽度下的完整标签 |
| 新的来源值（本地缓存），及其本地化名称 | 来源行 |
| 来自本地文件的套餐投影：映射名、短名，以及两个安全原值 | 登录套餐与悬停提示 |
| 登录变化时的失效原因，以及新登录的身份 | L3 |
| 卡头使用的最新窗口来源与观测时间、额度是否过期、`/usage` 失败是否已被更新数据取代 | 卡头、过期标记、失败显示 |
| 失效后重置次数等字段的原因取值：架构 A9 统一为 `not_reported`；原生对无窗口卡片隐藏该行的门控保持不变，L3 标本已据此更新 | L3 |

## 7. 标本能证明什么

标本确定层级、文案、状态覆盖，以及 280 pt 下的折行与截断。它们不能证明原生字体排版、动态字体、无障碍朗读顺序和运行时的正确性。这些留在实现任务的原生验收中；VoiceOver 检查按常设授权跳过并记为未执行。原型的 `widgetContrast` 对比度检查因 `axe-core` 未安装没有运行，该检查不覆盖菜单栏。
