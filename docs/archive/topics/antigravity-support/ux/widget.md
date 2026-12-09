---
status: historical
created: 2026-12-01
retired: 2026-12-09
---

# Antigravity — Widget

Stage: final（已与审定的 [architecture.md](../architecture.md) §8 完成对账，无实质变更，复用 Round 2 评审与原型证据）

把 Antigravity 加入 AgentDeck 的用量与额度 Widget。尺寸影响显示深度，选定的客户端决定范围。规则以[主题需求](../requirements.md)为准，现有视图与额度读法见[额度 Widget](../../../../topics/subscription-quota/ux/widget-quota.md)和[统一额度 Widget](../../../../topics/claude-local-quota/ux/widget.md)。读取 App Group 的脱敏快照，并沿用现有 WidgetKit 时间线。

## 1. 样例来源

共享[产品原型](../../../../../prototype/README.md#antigravity-框架标本)采用 Widget 画框和生产方向的长度/字号约束。`widgetClient` 是额度主槽，`widgetSecondClient` 是 Large 第二槽，`agySelected` 模拟 Settings 启用读取的客户端，`agyUsage` 是用量配置。两个额度槽可在舞台下拉框中切换。以下示例均从 `?surface=widgets&agy=...` 开始。

| 场景 | 参数 | 渲染标本与证明点 |
| --- | --- | --- |
| Magnitude、Composition、Trust、Rhythm | `agy=confirmed&agyUsage=antigravity` | 范围和周期、部分金额；Gemini 模型与零缓存写；定价覆盖及无 Provider 行；所选范围的活动。[用量](prototype/widget-usage-en-dark.png) · [构成](prototype/widget-composition-en-dark.png) · [归因](prototype/widget-trust-en-dark.png) · [节律](prototype/widget-rhythm-en-dark.png) |
| 旧用量 wire | `agy=legacy_usage&agyUsage=antigravity` | 旧 wire 缺 Antigravity scope 时，各家族保留所选范围及缺失提示。浏览器还检查 `All clients` 可读。[局部不可用](prototype/widget-usage-legacy-en-dark.png) |
| Large 双槽组合 | 默认、`widgetClient=codex&widgetSecondClient=antigravity`、`widgetClient=claude&widgetSecondClient=antigravity` | 按槽位顺序呈现两块、可容纳时的原厂窗序、登录信息。[默认](prototype/widget-default-en-light.png) · [Codex + Antigravity](prototype/widget-confirmed-zh-light.png) · [Claude + Antigravity](prototype/widget-dual-zh-dark.png) |
| Large 单端 | `widgetClient=antigravity&widgetSecondClient=none` 或 `widgetSecondClient=antigravity`（主槽仍为 Antigravity） | 第二槽为「无」或重复时只呈现一个端块。[第二槽为无](prototype/widget-solo-en-light.png) · [去重](prototype/widget-duplicate-en-dark.png) |
| 双端多窗裁减 | `agy=overflow_windows&widgetClient=antigravity&widgetSecondClient=claude` | 双块让渡高度和紧凑行排版，保留首要窗口、归属与登录，`+N` 表示省略数。[多窗](prototype/widget-overflow_windows-en-dark.png) |
| 已配端未在设置中选中、读取关闭 | `agySelected=claude&widgetClient=antigravity&widgetSecondClient=claude`、`agy=reading_off&widgetClient=antigravity&widgetSecondClient=codex` | 原槽保留端名和实际状态。[未在设置中选中](prototype/widget-not-selected-en-light.png) · [读取关闭](prototype/widget-reading_off-en-dark.png) |
| 归属未确认、无观测、已失效 | `agy=unconfirmed`、`never_probed`、`context_changed` | 未确认归属、首次缺失原因、换号后丢弃旧额度各自可读。[未确认](prototype/widget-unconfirmed-en-dark.png) · [无观测](prototype/widget-never_probed-en-dark.png) · [换号](prototype/widget-context_changed-zh-light.png) |
| 非订阅登录与旧额度失效 | `agy=non_subscription`、`non_subscription_discarded` | 首次门禁与失效分开，Small 状态及脚注各自至多两行。[首次不适用](prototype/widget-non_subscription-en-dark.png) · [旧额度失效](prototype/widget-non_subscription_discarded-en-dark.png) |
| 未知百分比与重置 | `agy=unknown_percent` | 原始余量存在时，三种尺寸的 Antigravity 百分比均为 `—`，轨道无填充并省略余量行。单窗口显示未知重置原因，紧凑行保留可读提示。[en](prototype/widget-unknown_percent-en-dark.png) · [zh](prototype/widget-unknown_percent-zh-light.png) |
| 已到重置时刻、刚更新 | `agy=reset_due&widgetClient=antigravity&widgetSecondClient=none` | 已知重置时刻到期及最新观测年龄的双语文本。[en](prototype/widget-reset_due-en-dark.png) · [zh](prototype/widget-reset_due-zh-light.png) |

[标本 manifest](prototype/manifest.json)绑定共享源码及各组合的 SHA-256。浏览器测量验证固定检测尺寸下布局、对比度和溢出。G3 在 macOS 编辑并安装 Widget 验证强制尺寸、无障碍读序和动态字号；G4 验证快照失效和账号隔离。

## 2. 配置与尺寸

`WidgetClient` 由 Magnitude、Composition、Trust、Rhythm 四个用量家族共用。选项依次为 `all`、`codex`、`claude`、`antigravity`，默认 `All clients`。全部汇总包含当前快照中的客户端及全部会话消耗，包括辅助会话。数量、金额和时间使用各自 scope 的投影。

| 家族 | 已有行为与 Antigravity 数据 |
| --- | --- |
| Magnitude / 用量 | 保留所选端和周期的金额、Token、会话计数、趋势与统计。Small、Medium、Large 分别保留 7、20、90 个趋势桶。能定价的部分以 `≈` 标金额并保留覆盖和未定价原因。无可信金额时使用 `—`，仍可用 Token 提供趋势。 |
| Composition / 构成 | 保留小尺寸首模型和占比、中尺寸模型行、大尺寸模型与 Token 组分。Antigravity 使用逻辑输入、输出、缓存读取，`cacheWrite == 0`，缓存写行可显示 0，缓存写计费提示只在写入为正时出现。`All clients` 才使用跨端小计。 |
| Trust / 归因 | 沿用今日可确定、推断、未归因、定价覆盖及未定价标识。Antigravity 只使用已发布的归因和原生账单证据，缺证明的 Provider 归因保留未归因，所选端无 AgentDeck Provider 行。已知部分金额保留 `≈`，缺估值金额使用 `—`。All 仅在有证据的旧客户端显示其 Provider 明细。 |
| Rhythm / 节律 | 沿用近 30 天活跃天数、最忙时段及小时热力图，Large 保留 90 日背景。活动以所选 scope 的桶与时间为准，价格不完整时仍可读活动。 |

Magnitude、Composition 的 Medium/Large 头部使用 `<客户端> · <周期>`，原型标本分别为 `Antigravity · Today`、`Antigravity · 30 Days`。框架采用原生 `WidgetHeaderPresentation` 的组合方式，原型英文现有阶段文案用 `30 Days`，`WidgetCopy` 现行本地化为 `30 days`。Small 保留周期在标题右侧，配置了具体客户端时另有可读范围标签。Trust、Rhythm 的标题右侧沿用 Today 和 30 日固定周期，Antigravity 配置另列范围标签。

| 参考尺寸 | Quota |
| --- | --- |
| Small 155 × 155 pt 方形检测画布 | 唯一配置端、首要窗口、已用百分比、重置倒计时和归属短句，或明确状态。 |
| Medium 338 × 155 pt | 唯一配置端、所有放得下的窗口。单窗口可用大号百分比，多窗按同一求解规则。 |
| Large 338 × 354 pt | 两个显式下拉槽。依主槽、第二槽顺序呈现 1–2 个客户端，省略「无」及重复选择。 |

保留 `com.kitdine.agentdeck.widget.quota` kind 和 `QuotaWidgetIntent` 的主槽 `@Parameter(title: "Client", default: .codex) var client: QuotaWidgetClient?`。枚举为 `codex | claude | antigravity`，沿用已安装 Widget 的有效 `client`。新增 `@Parameter(title: "Second client (Large)", default: .claude) var secondClient: QuotaWidgetSecondaryClient?`，枚举为 `none | codex | claude | antigravity`，缺省值为 Claude。Small、Medium 忽略第二槽。未识别的配置值显示明确的不可用状态，并保留其他 Widget 的有效配置。额度槽只提供上述枚举选项。

Small、Medium 标题显示主槽客户端。Large 的顺序由 `[client, secondClient]` 决定，过滤 `none` 后保留同客户端的第一次出现。单块标头使用客户端名，双块标头用「已选客户端」，每块都带所配置的客户端名。门禁关闭、设置未选、首次无数据和过期失效各自显示状态并保留原槽。需要同时查看三个订阅时，可以将一个双端 Large 与第三端的 Small 或 Medium 并排放置。

## 3. Large 单块与双块布局

1. 保留外框、页头、内边距和新鲜度脚注，复用 v0.8.0 的单块及[双块高度让渡](../../../../../apps/macos/AgentDeckWidget/WidgetDomain.swift#L540-L542)。正文高约 264 pt，扣除双块之间 8 pt 后初始各约 128 pt。紧凑行放不下的端块可以借用另一端留足固定内容和紧凑行后的余量。共用求解器以最紧约束决定行字号和条粗，每块独立计算行距并将内容居中。单块复用已有大号布局，单窗口可用大号百分比。正文按实际固定边界求解，WidgetKit 真机复核缩放和边距。
2. 每块读序为客户端名、窗口或可用性、归属/登录信息。预留客户端标题、首要行、归属短句和适用的登录行。紧凑首要行保留可读的窗口标签、百分比和重置。超长安全标签允许定点省略，完整名称留给读屏。非必需套餐标签先让位。
3. Small 选最高已用占比，同值按原厂顺序。占比全部未知时选稳定首窗并显示 `—`。Medium 和 Large 依次尝试两行窗口样式和紧凑单行样式，完整容纳时保留与菜单栏一致的原厂顺序。容量不足才选保留子集。Antigravity 先保留 Small 的首要窗口，再按稳定原厂顺序保留其余共享窗口，剩余位置按有证据的已用占比降序补齐，未知占比排后，同值稳定。Codex 和 Claude 沿用其共享窗优先、其余按已用占比降序的既定选窗规则。归属和紧张度始终基于完整窗口集。[既有选窗契约](../../../../topics/claude-local-quota/ux/widget.md)
   - Large 的端块裁减次要窗口时，在块头以 `+N` 标示实际省略窗口数，并为读屏提供完整说明。`remaining_amount` 只留在 JSON 投影。小组件省略原始余量行和单位，缺百分比时仍只在百分比位置显示 `—`。
4. 无窗块以真实原因替代正文，区分「未读取」「未读到额度」「不可用」「非订阅登录」「已失效」。首次非订阅门禁使用 `applicable: false` 和空 `quota_context`，正文为「非订阅登录」。已有个人额度失效时用 `applicable: true`、`failure: null` 和有效 `quota_context`，正文为「已失效」并给出简短原因。Small 的状态和脚注各最多两行。普通失败保留配置范围及实际资格。有效窗口的脚注取本尺寸实际显示窗口中最早的观测时刻，过期可与其他端的空状态同屏。
5. 仅 Large 可在 `identified`、`freshness=current`、`entry.date < current_until` 且已发布脱敏邮箱时显示「当前登录」行。归属未确认时仍明确标注，空间紧张先省略套餐。没有可显示身份时，已有未知归属窗口仍保留归属短句。到期、未知、明确退出、非订阅不显示旧邮件。失效且已识别了新而安全的登录，可以显示新登录并标未确认。缩短标签时仍需完整读出客户端及状态。

## 4. 状态矩阵

| 快照与端状态 | 四个用量家族 | Quota |
| --- | --- | --- |
| 当前可读 | Magnitude 用所选周期总量，Composition 用同范围模型和组分，Trust 用今日归因及覆盖，Rhythm 用活动桶 | 单端/各已选端的首窗，可容纳时加入次窗 |
| 缺少 Antigravity scope 的旧 wire | 四个家族均保留配置的 Antigravity 名和周期，正文显示所选客户端数据不可用。`All clients` 与 Codex/Claude 继续使用合法旧快照 | 保留所配端名，缺失用本端状态。已有 Codex/Claude 正常显示 |
| 部分数据或过期 | Magnitude 与 Trust 将已知部分金额标为近似，Composition 与 Rhythm 保留可用的 Token 和活动，现行覆盖和时效标记继续生效 | 有效旧窗口按现有时效，归属另按身份时效 |
| 开关关闭 / 端未选 | 用量继续可读 | 配置的端仍显示，分别提示「未读取」或「未在设置中选中」。 |
| 静态适用但尚无观测 | 不受额度可用性影响 | `never_probed`，暂无数字，文案说明尚未读到 |
| 签出、Gemini API key、非个人或不明原生路线 | 按已发布用量和已证实渠道展示 | 显示未登录、非订阅登录或不可用。前代额度失效见下一行 |
| `context_changed\|signed_out\|non_subscription\|identity_key_reset` | 既有用量可用 | 不得从 App Group 回退旧窗口，所选端仍在 Large 中；已获准的新身份单独显示 |
| 当前身份与所有窗口同账号 / 未确认 / 身份到期 | 不受归属控制 | 已确认省略警示，未确认显示短句。尺寸裁减不可让状态转为已确认 |
| 快照缺失 / 容器不可用 / 读取失败 / schema 不支持 | 现有全局文案 | 全局文案优先，无窗口、旧百分比或登录值 |

颜色沿用正常、75% 起与 90% 起的额度阈值，状态和百分比同时用文字表达，未知值用可读占位符。浅色、深色和双语验证正文、弱文字、门禁状态、条以及高用量数字对比度。Widget 的刷新请求只依照当前 WidgetKit 时间线和已有共享快照，无主动额度入口。

## 5. 文案

| 位置 | zh-Hans | en |
| --- | --- | --- |
| 用量客户端 | 客户端 · 全部客户端 · Codex · Claude · Antigravity | Client · All clients · Codex · Claude · Antigravity |
| 额度主槽 | 客户端 · Codex · Claude · Antigravity | Client · Codex · Claude · Antigravity |
| 额度第二槽 | 第二客户端（大号） · 无 · Codex · Claude · Antigravity | Second client (Large) · None · Codex · Claude · Antigravity |
| Large 范围 | 已选客户端 | Selected clients |
| Gallery 家族名 | 金额 / 构成 / 可信度 / 节奏 / 额度 | Magnitude / Composition / Trust / Rhythm / Quota |
| 配置意图标题 | AgentDeck 用量 / AgentDeck 额度 | AgentDeck usage / AgentDeck quota |
| 卡片框头 | 用量 / 构成 / 归因 / 活动 / 额度 | Usage / Breakdown / Attribution / Activity / Quota |
| Antigravity 额度归属 | 账号未确认 | Account attribution unconfirmed |
| 登录与后缀 | 当前登录 %@ · 与额度关联未确认 | Signed in %@ · quota unconfirmed |
| 供显示状态 | 未读取 / 未在设置中选中 / 尚未读到额度 / 不可用 / 已失效 | Not read / Not selected in Settings / Quota not observed yet / Unavailable / Discarded |
| Large 省略窗口数 | `+N`，读屏「另有 N 个额度窗口」 | `+N`, spoken as `N more quota windows` (`1 more quota window` for one) |
| 不可用原因 | 未登录订阅账号 / 非订阅登录 / 当前路由不适用个人订阅额度 | Not signed in to a subscription / Not a subscription sign-in / Personal subscription quota is unavailable for this route |
| 已失效后的短原因（非订阅） | 非订阅登录 | Not a subscription sign-in |
| 过期、读取时间 | 已过期 / 刚刚更新 / %@更新 | Stale / Updated now / Updated %@ |
| 重置与缺失 | %@后重置 / 即将重置 / 重置时间未报告 / — | resets in %@ / resetting now / Reset not reported / — |
| 旧 wire 局部缺失 | 所选客户端的用量数据不可用 | Usage data unavailable for this client |

Antigravity 标本在英文归属行使用 `WidgetCopy` 的完整键文案 `Account attribution unconfirmed`。已发货的 Codex/Claude 继续使用 `Localizable.xcstrings` 的 `account unconfirmed`。Small 与单窗 Medium 显示整句重置时间或缺失原因，紧凑窗口行的未知重置用 `—`，可读提示保留原因。

## 6. 数据需求

App Group 按界面白名单发布，WidgetKit 直接消费。架构给出每项的供给或拒绝理由。

| 字段或行为 | 用途与约束 |
| --- | --- |
| AppIntent 枚举、默认及旧值读取 | Usage 使用 `WidgetClient` 含 All。Quota 保留 kind 及 `client: QuotaWidgetClient?`（默认 Codex），增加 Large 的 `secondClient: QuotaWidgetSecondaryClient?`（默认 Claude、可选 `none`）。按配置顺序去重。 |
| 发布版本、新鲜度、section 可读性、设置读取名单与门禁状态 | 设置名单提供可读资格。Widget 按自身槽位保留端块，明确未知、关闭、未选、不可用、丢弃与未观测，支持现有快照版本局部降级。 |
| scope、时间范围、用量 Token 组分/计数、模型、定价覆盖与部分金额、归因质量、Provider、活动桶、工作会话覆盖 | 四家族按同一所选范围读取。Antigravity 的 `cacheWrite` 为 0，支持已知部分成本及无 AgentDeck Provider 行。缺失 scope 与空 scope 独立降级。 |
| 每端 `client`、可展示窗口 key/label/跨度/排序、可空百分比和重置、观测时刻、紧张度、`failure` 和 `quota_context.reason` | Large 渲染 1–2 块，选首窗、裁减并计算 `+N`，确定脚注及未读或失效原因。Widget 展示白名单省略 `remaining_amount`。 |
| `attribution_confirmed`、安全套餐、`identity.state`、`freshness`、`current_until`、`identity.quota_association` 与可选 `email_masked` | Large 登录和关联状态，按 entry 时间再判断。Small/Medium 只消费归属短句语义。 |
| 隐私和投递版本 | 白名单拒绝账号原值、摘要、组织名、配置/命令、路径、原始来源、采样/估值、状态栏管理或 Credits 明细。可展示邮箱仅用已脱敏投影，绝不由 Widget 从原值加工。 |
