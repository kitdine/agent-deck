---
status: historical
retired: 2026-12-19
created: 2026-12-10
---

# macOS 小组件可读性与超大号布局 · 架构契约

采用两个 XL 入口：原 Quota 增加三端布局，新种类「客户端对比」在一个时段内比较三端。两者都只读现有发布。Core wire v1、App Group schema v1、文件名、来源采集和价目计算均可沿用。需要改的是扩展的展示模型、配置元数据、布局和宿主的按种类刷新。容量验收按实际来源的窗口和状态执行。已放置旧大号的缺失副端按第 4 节保留主端单列；宿主实际交付的参数及写回行为须在隔离升级中验证。

原设计基于 `c10a194e`、需求 blob `8f3b0b5f`、界面 blob `96107f11` 及其 R3 评审。本次按 2026-12-10 的两项用户决定更新容量与旧大号回退，历史标签对照保留为迁移证据。v0.10.0 第十成员的约束以对象 `0cf96554043cce03588418e2221dc83462d92325:docs/topics/v0-10-0-contract/tasks.md` 为准。[需求](requirements.md) · [界面及标本](ux/widget.md) · [框架评审](reviews/ux-widget.md)

## 1. 数据从哪里来

**用量。** Go 的 `Service.presentationProjected` 按生产者本地日历、客户端和期间累计。`buildPresentationScope` 同时产出 periods、daily、hourly、quality、pricing、rhythm。完整构建经 `usageSnapshot` 赋入 `Usage.Presentation`，派生缓存命中时由 `applyDerivedSnapshotPayload` 还原。`BuildToday` 启动发布可只有 today，覆盖不足还可能经 `withholdUnprovenZero` 撤下用量。桌面 JSON 的 `data.usage.presentation` 由 Swift 解成 `DesktopUsagePresentationV1`。顶层请求计价数据和这一组分端展示汇总是两条不同路径。[生产](../../../../internal/usage/presentation.go) · [完整构建](../../../../internal/desktop/desktop.go) · [启动发布](../../../../internal/desktop/serving_cache.go) · [派生缓存](../../../../internal/desktop/derived_cache.go) · [桌面 wire](../../../../apps/macos/AgentDeckShared/DesktopWire.swift)

**额度。** 已有采集经 quota store、桌面的 `subscriptionWindow` 或 `subscriptionAntigravity` 组成 `data.subscription.clients[].windows[]`。`DesktopSubscriptionWindowV1` 能读取的字段多于 `AppGroupQuotaWindow` 实际编码的字段。窗口、状态、身份和套餐以宿主安全投影为准。[桌面窗口](../../../../internal/desktop/subscription.go) · [Antigravity 投影](../../../../internal/desktop/subscription_antigravity.go) · [共享字段及其编解码](../../../../apps/macos/AgentDeckShared/AppGroupSnapshotBytes.swift)

**发布与读取。** `publishWidgetSnapshot` 接受同一来源发布，可合入该发布较新的订阅段。`AppGroupDesktopSnapshotV1(envelope:sessionScopeSummary:)` 把解出的用量 presentation 带入，额度逐字段投影。`WidgetSnapshotPublisher.publish` 在提交前重新检查代次和身份有效期。`AppGroupSnapshotStore` 向同一容器原子提交 `desktop-snapshot-v1.json`。扩展通过 `WidgetSnapshotReader` 有界读取、核验 schema 1、一次解出 `WidgetDesktopSnapshotV1`，经 loader → entry → `WidgetSurfaceModel` → 视图。三端共享这个不可变 entry，发布代是这一次读到的整份字节。不能拿会话摘要的 publication ID 当作全文件代号。[宿主](../../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift) · [发布器](../../../../apps/macos/AgentDeckShared/WidgetSnapshotPublisher.swift) · [存储](../../../../apps/macos/AgentDeckShared/AppGroupSnapshotStore.swift) · [扩展读取](../../../../apps/macos/AgentDeckWidget/WidgetSnapshot.swift) · [时间线](../../../../apps/macos/AgentDeckWidget/WidgetTimeline.swift)

完整生产夹具的具体反例是 2026-08-13 10:00Z：all、Codex、Claude 各有三个期间、90 日、0–10 时共 11 桶和三条计价项。Antigravity 的作用域存在，期间不可用，四组计数都是零。另在这份合成输入的首窗注入池值和观测时间，以真实 DesktopWire 解码、AppGroupSnapshotStore.write 写私有临时目录，再经 WidgetSnapshotReader.read 读取：schema 为 1，四个作用域与桌面解码结果逐项相等，共四窗。共享字节没有 pool_key，扩展读回了注入的逐窗时间。探针未使用系统容器或注册小组件。[完整夹具](../../../../desktop/fixtures/v1/snapshot-complete.json)

## 2. 对界面第 8 节的逐项答复

| 界面所需 | 供给决定和最终界面的读法 |
| --- | --- |
| 1 · 额度池标识 | **降级。** Go 的 Antigravity 专用 MarshalJSON 可输出可空的 `pool_key`。当前两条来源共用 `antigravityBucketV1`，认识的桶给出固定英文 label 和分钟数，没有承诺 pool ID。Swift 桌面 DTO 读 poolKey，共享窗口的 CodingKeys 不含它。拒绝把任意同名、空名、通用名或哈希 key 当同池证据。只对白名单来源所给的 Antigravity 固定标签 Gemini、Claude and GPT 及其可区分的 300/10080 分钟采用 R3 成对条件。按未本地化的字段匹配，组内至多两个且时长唯一。未满足时独立成行，沿用原顺序和去重名。旧文件缺来源/标签时走普通行。不会为排版增加池采集。 |
| 2 · 各端窗口数 | **提供实际窗口集合。拒绝固定总数。** 各端已测样本、来源能力和容量核对见第 5 节。S 只选择一窗。M、L、XL 的输入是对应端的全部可读窗口。 |
| 3 · 单窗观测时间 | **提供，可缺。** `observed_at` 从 quota.Window 经桌面 DTO 进入共享窗口的 init、encode 和 decode。按实际显示窗口取各自时间，旧窗缺值回退本端 `observed_at`，端块取最早，页脚取这些端块中最早的已知值。时间不全时另标时间未知，不以快照更新时间补窗。无窗口时按原因显示，失败尝试时间不冒充额度读数。 |
| 4 · 各端状态 | **提供，可局部降级。** `quotaAccess(for:)` 先判 available、reading、selected_clients 和该端记录，再由 `WidgetQuotaStatus` 判失效、无窗口及原因。沿用 `stale`、`failure`、`attribution_confirmed`、已投影身份的 `quota_association`、`current_until`、`email_masked`，在所属端可见。过期、失败且仍有窗口、两种未确认可并发，见第 5 节。 |
| 5 · Quota XL、选项与旧配置 | **提供有条件的配置演进。** 保留原 kind 和参数身份。新增 XL 支持，候选编辑值限三端。已放置配置与主动修改的完整判定见第 4 节。系统静默替换或出现清空入口均阻断交付。 |
| 6 · 分端时段合计 | **提供。** 取同一 entry 的 `usage.presentation.scopes[client].periods.items[period].totals`，用该端已发布的 `tokens` 和 provider 金额三态。按第 3 节先验证作用域和期间。即便有全零 `client_subtotals` 也无法单独证明本端用量为零。 |
| 7 · 分端计价计数 | **提供，按期间可缺。** `presentationPricing` 给可用端的每个已构建期间写 `priced_events/unpriced_events`。启动发布可能只有 today，占位端不发项。桌面和共享使用相同的 `DesktopUsagePricingItemV1`。pricing.available=false 或缺所选期间项只降级覆盖格，金额与 token 仍按各自证据显示。损坏的必填 wire 字段沿用 decoder 的文件级错误路径。 |
| 8 · 分端日、时序列 | **提供完整发布的 90 个本地日和今日截至 through_hour 的小时桶。窄发布与旧发布按实际可用性降级。** Swift 保留 `daily.items[].date`、`hourly.items[].hour`、紧凑 value，兼读旧桶 totals。旧 wire 缺 hourly 可解为 nil。已声明的可用 hourly 形状错误会被现有 decoder 拒绝，不冒充局部缺数。范围、峰值和过期见第 3 节。 |
| 9 · 新种类和时段 | **提供。** 采用独立 `com.kitdine.agentdeck.widget.clientComparison`，只支持 `.systemExtraLarge`。新的 `WidgetConfigurationIntent` 只声明 `period: WidgetPeriod`（today 默认、7d、30d），不带客户端参数。`AppIntentTimelineProvider` 把所选期间交给固定三行模型。更新注册及刷新见第 6 节。 |

## 3. 同一份用量怎样读

1. **期间与零。** 对比卡依次检查文件读取、usage.available、presentation.available、指定端唯一作用域、periods.available、选定期间唯一项。整卡读取失败使用现有分型失败表面。发布可读而某端缺项只在该端原位说明。固定 Codex、Claude、Antigravity 次序，不依赖 `all` 作用域是否存在。期间存在且总量为零才画真实零。“无活动”还须有零事件证据。所有可用端的 token 条分母为这三端中最大 token，最大为零时都留空，不给缺端画管。使用 Core 已算好的 token，不相加原始 token 分项。对比覆盖格的分母只来自本端同期间的计价事件。
2. **金额。** 完整要求 `pricing_complete` 且 `provider_cost` 有效，包含可信的零。不完整且有可证明的正 `known_provider_cost` 才用既有 `WidgetFormat.cost` 格式显示约数和「不完整」。其余显示 `— / 无估价`。用原精度判断正值后才格式化。Core 会把没有可信金额的已知累加器也写作十进制零，不能照搬 JS 的“有数值即有估价”。不完整零无法仅凭此字段证明已知的小计。`priced_events` 采用目录计价口径，不单独证明 provider 金额。完整、缺价或可读零各自使用本次发布，禁止从别的端、总计或上一代补数。[金额及计数的产生](../../../../internal/usage/usage.go)
3. **覆盖。** 验证 pricing.available、同期间唯一项和两个非负计数。缺证据 → 计价不可用。`P+U=0` → 无需计价、虚线轨道、无百分比。`P=0,U=3` → 真 0%、空管。其余以未舍入的 `P/(P+U)` 绘制并标未计价次数。Trust 保持自己的显示精度。覆盖字符串 `0.00` 不足以区分前两种情形。质量族缺失不应抹掉独立可用的计价项。
4. **比较走势。** 从同一发布的 `usage.from/to`（生产者本地午夜和次日午夜，带偏移）确定发布所属日 D。为 Widget 的窄 usage DTO 增加对这两个**既已编码**字段的可选读取。today 只用当天 hourly 的 0…through_hour，1–24 个桶。7d、30d 分别取 D−6…D、D−29…D 的日桶，按民用日期而非固定秒数验证连续、唯一。夏令时按生产器的本地钟点分箱，不合成第 25 个小时。旧文件若缺日界，可用同代完整日序列的最后发布日校验窗口。连所属日都不能确定则该格「无走势数据」。缺所需范围、族不可用或缺 hourly 不补零、不借用其他端，也不拿昨天的小时冒充今天。逐桶取 token，最大正值定位峰值，平峰取最早一桶。全零的完整序列只画基线。token 总量条跨端同标尺，行内走势依 R3 表示各端的峰值位置，图形及无障碍名称注明范围、单位和峰值。启动发布只含 today 时，选择 7d/30d 的端若无期间项即不可用。
5. **新鲜度。** 时段固定在发布日，即使宿主跨午夜才展示也不平移旧桶。沿用 `WidgetSurfaceModel.qualifiers` 的用量年龄：自 generated_at 满 15 分钟进入 aging，超过 6 小时保留数字并显示最后更新和过期，连日期使用发布所属日。全卡读失败不拿上次解出的值作新代。刷新沿用 `WidgetTimelinePolicy` 的 3–5 分钟机会（无建议 4 分钟）。WidgetKit 决定实际调度，时间线可安排下一次显示状态变化。额度的服务端 stale、登录过期与这里的快照年龄分别处理。
6. **原有图表。** Magnitude S/M/L 从 scope.daily 的可用尾段分别最多取 7/20/90 日。任一显示桶 `value.cost_incomplete` 时整段以 `value.tokens` 作纵轴及找峰，否则用同段的 `value.provider_cost`。首尾日期、轴、可访问说明用同一数组。期间统计仍取所选 period 的 average、peak.date 和 peak.totals。图上 90 日最高点不覆盖期间统计。Rhythm 的周×时格用 rhythm 的 7×24 强度。L 的 90 日日历始终按逐日 token 分档、用原值判峰，精确最大正值全部标记。两日并列写两日，更多写最近日期和并列数，VoiceOver 读全部。零日不造峰。日期缺失、无活动、计价不全各有独立含义。[原生展示模型和格式](../../../../apps/macos/AgentDeckWidget/WidgetDomain.swift) · [原生图表](../../../../apps/macos/AgentDeckWidget/WidgetViews.swift)

缓存沿用桌面发布和其失效条件。每次生成 entry 只打开一次有界文件（上限 8 MiB），在内存索引最多三个客户端、三个期间和已有桶。配置、比较、布局均不触发扫描、SQL、CLI、网络或新缓存。旧扩展仍读 v1，新扩展保留旧两端文件、旧 hourly 缺失、旧 session_scope_summary 缺失、未知 schema、不可读文件各自既有的降级路径。不添加来源标识、原始额度池名、账户原文、项目、路径、会话标题或事件级明细。比较只显示汇总。登录只用已准入的遮蔽文案并遵守到期。

### Trust 中、大号的覆盖率

`WidgetSurfaceModel.trustPricing` 取所选客户端的 today。现在 `WidgetTrustPricing` 只把上游 coverage 字符串交给 `PricingCoverage`，致使两种含义都可显示为零。改为保留 P（priced_events）、U（unpriced_events），对不可用/缺项、无分母、有分母三种状态分别建模。M 的覆盖行、L 的覆盖区及 By provider 标题尾部共用这个结果，读数、轨道和无障碍名称也从同一结果产生。L 在 U>0 时仍保留 UnpricedNote，须能同时读到覆盖率，即使没有 provider 行。各质量层的份额仍用各层原有口径。

| 同端 today 输入 | Trust M 覆盖行 | Trust L 覆盖区 |
| --- | --- | --- |
| pricing 不可用或缺 today 项 | `—`、虚线，读「计价不可用」 | 同 M；保留可用的质量或服务商内容 |
| P=0，U=0，coverage=`0.00` | `—`、虚线，读「无需计价的调用」 | 同 M；标题尾部也不能出现 0% |
| P=0，U=3，coverage=`0.00` | 原生 `0%`、实线空管，读出三次未计价 | 同 M；未计价摘要仍在，无 provider 行也可读到真零 |
| P=1，U=2499；P=1，U=499；P=1，U=2 | 分别为 `0% >0`、`0.2%`、`33.3%` | 三例与 M 同值，同一比例的图形与提示 |

绘制比例直接取 P/(P+U)，保留未舍入值判断管外微量标记。沿用原生 `WidgetFormat.share` 的整数或一位小数精度；R3 原型写 `0.0%`，最终 UX 应注明原生的零显示为 `0%`。0.04% 的无障碍名称明确「大于零」。单元门槛为逐行在 M/L 两个 family 分别断言可见文案、填充比例、轨道样式及完整无障碍名称。特别用**同一** coverage 字符串运行前述两组零计数样例，把两例的计数组互换后断言必须失败。覆盖可用的样例提供可显示的质量主项，L 另跑有/无 provider 行两种布局。[展示模型](../../../../apps/macos/AgentDeckWidget/WidgetDomain.swift) · [Trust 与覆盖行](../../../../apps/macos/AgentDeckWidget/WidgetViews.swift)

## 4. 配置兼容与系统编辑器

现状是 `QuotaWidgetIntent.client/secondClient` 两个可选 AppEnum，默认 Codex/Claude。`QuotaWidgetSelection.init` 已把缺参数和新卡默认合并。主枚举把未知 raw 值都读成 unrecognized，副枚举把 `none` 作为可枚举的旧值。这两个合并点必须在进 family 规则前拆开。扩展的输入模型分为真实客户端、旧字面值 `none`、缺失和其余未知。未知只保留槽位/原因，不把外部原文写进 UI 或日志。新卡初始化仍给两个真实默认值。[Intent 与现状](../../../../apps/macos/AgentDeckWidget/WidgetIntents.swift) · [现行解析](../../../../apps/macos/AgentDeckWidget/WidgetDomain.swift)

### 三个标签的配置与渲染

v0.6.0（`a5e969d7`）和 v0.7.5（`2408fc96`）注册同一 quota kind、`QuotaWidgetIntent` 及 S/M/L。只有可选主端 client，可选 Codex、Claude，nil 默认 Codex。v0.9.0（`72bf95ea`）保留这些身份，加入 Antigravity 及可选 secondClient。旧声明中没有副键，宿主升版后交给 provider 的副值仍须实测。

| 已加载可用订阅时的原生规则 | S/M | L（正常字号） |
| --- | --- | --- |
| v0.6.0 | 取选中端的第一条记录 | 不读主端，取发布数组前两条。该标签没有 `quota_context`。对其生产可达的 Codex/Claude 输入，端块选择与 v0.7.5 无失效上下文的分支等价。 |
| v0.7.5 | 取选中端的第一条记录，若有失效上下文则过滤 | 任一记录有非空 `quota_context` 时，按发布顺序保留所有无失效上下文且有窗口的记录。否则取前两条，空窗也有端块。 |
| v0.9.0 | 只按有效主槽分配一端 | 先用配置决定槽位及次序，再按 `quotaAccess(for:)` 填入读数或原因。副 none 省掉该槽，有效重复值去重。 |

**同一发布的 L 对照。** 下表固定主 Codex，给 v0.9.0 的副参数注入 nil。该值是算法的测试输入，真实卡在某次升级是否交付它由下文原位验收确认。C 表示 Codex，H 表示 Claude，方括号依屏幕顺序列出全部端块。默认各记录有窗、`available=true`、`reading=true`，使用 v0.7.5 字节时没有 `selected_clients`。括号内是该端仍可见的状态。一端有窗一端空窗、主端调换等其他输入直接按前表两条规则组合，无需为每种窗口数另建历史样本。

| 共享发布或受控变体 | v0.7.5 | v0.9.0（C/nil） | 来源与验收用途 |
| --- | --- | --- | --- |
| 正常 [C,H] | [C,H] | [C,H] | 两版通常发布顺序。另以同一发布换主 H：早期仍为 [C,H]，v0.9.0 H/nil 只显示 [H]。 |
| 仅 [H]（或仅 [C]） | [H]（或 [C]） | [C(不可用),H]（或 [C,H(不可用)]） | 早期只启用一端即可生成。另用 v0.9.0 同一选择的发布，`selected_clients` 明示仅 H 或仅 C，缺席槽的原因变为「未在设置中选择」。 |
| [C 空,H 空]，无失效 | [C(空窗原因),H(空窗原因)] | [C(空窗原因),H(空窗原因)] | 未观测等可达。只有一端空时同样保留两块，另一端读数照常。 |
| [C 有窗,H 失效无窗] | [C] | [C,H(已失效)] | v0.7.5 可发布 Claude 失效。 |
| [C 空,H 失效无窗]；或只有 [H 失效无窗] | 两例均 0 块，正文「无额度数据」，页脚保留失效原因 | 分别为 [C(空窗原因),H(已失效)]、[C(不可用),H(已失效)] | 另一个端必须既未失效又有窗，才会通过 v0.7.5 的过滤。 |
| 关闭读取，发布 [C,H] 或仅 [H]，每条均 probe_disabled、空窗 | [C(未读取),H(未读取)] 或 [H(未读取)] | 两例均为 [C(未读取),H(未读取)] | `reading=false` 的可用发布仍进入额度正文。v0.9.0 对全部已配槽先判 reading，再查是否选端或有记录。 |
| 交换为 [H,C] | [H,C] | [C,H] | 顺序敏感性的防御夹具。两个标签的 `ParseProbeClients` 都把设置归一为固定顺序。 |
| [C 失效且有窗,H 健康]；把 C 改为失效无窗 | 两例均仅 [H] | 两例均 [C(已失效),H]，C 的原始窗不显示 | 读者防御夹具。两个标签的 Codex 生产分支均不写 `quota_context`。普通 Codex 探测失败并保留窗时，只要没有失效上下文，仍按普通数组比较。 |
| [C 健康,H 失效且有残窗] | [C] | [C,H(已失效)] | 同端同时有失效标记和残窗作防御输入。v0.7.5 常规 Claude 失效会删旧窗，成功重确认会清标记。 |

**外层门控与来源边界。** 两版先由 `WidgetSurfaceModel.surface` 和 `AgentDeckWidgetView` 处理：placeholder 为占位；文件缺失、不可读或 schema 不支持进入读取失败表面；已加载但订阅 available=false（含旧文件整个订阅段缺失）显示整卡不可用。这些情况没有数据端块，不能拿内部选择函数返回的槽数当作画面。上述 L 表按实际 presentation family 为 L 计算；旧版最大辅助字号若将 L 降为 M，按 M 规则记录，单列尺寸与字号。v0.7.5 只发布所选 C/H 中至少一端；v0.9.0 三端发布中的 Antigravity 超出旧读者的客户端词表，不能用该文件证明共同可读输入上的差异。

**复核依据。** 对各标签使用 `git show <tag>:<path>`。配置和渲染取 `apps/macos/AgentDeckWidget/{WidgetIntents,WidgetTimeline,WidgetDomain,WidgetViews}.swift`，v0.9.0 的 reading、selectedClients、可读窗口判定取 `apps/macos/AgentDeckShared/AppGroupSnapshotBytes.swift`。发布顺序与子集来自 `internal/quota/settings.go` 的 LoadSettings/ParseProbeClients 和 `internal/desktop/subscription.go` 的 BuildSubscription/ReadingOffSubscription。额度失效来自 `internal/desktop/subscription_identity.go` 的 projectSubscriptionFacts、`internal/quota/identity_transition.go` 的 invalidateClaude 与 `identity_reconfirmation.go` 的 CommitClaudeUsage。以最小 Swift 合成模型直接代入上述历史标签的端块选择、v0.9.0 的配置解析和访问函数，15 组端序与状态断言通过；整卡门控与生产可达性按对应标签源码核对。没有用这里的注入值推定宿主保存格式。

### 新版运行规则

本版保留各尺寸原有参数规则，并为已放置旧大号增加一项迁移例外。先看公开入口交给 provider 的值，在 `QuotaWidgetSelection.init` 应用默认值之前判断副槽是否确为 nil。旧画面用于验收，运行时不按快照中的端数或推测的原安装版本选算法。

| 保存值或操作 | S/M | L | XL |
| --- | --- | --- | --- |
| 有效主 A，异端 B | A | A、B | A、B，再补齐 |
| 有效主 A，旧副 none | A | A | A，再按固定顺序补齐。无警告 |
| 有效主 A，重复 A | A | A | A 只出现一次，再补齐 |
| 已放置旧大号，副槽实返 nil，公开信息无法区分旧来源 | 不适用，仍按主槽规则 | 保留主端单列。无须比较两种旧画面是否不同 | 不适用，仍按有效选择补齐三端 |
| 新卡默认、可辨旧来源或其他缺槽 | 保留有效主端，缺主默认 Codex | 新卡为 Codex/Claude；有公开证据可识别的旧来源沿用相应历史语义（见历史表）；v0.9.0 的缺主/副分别按 Codex/Claude，再去重 | 真正缺失的槽不参加排序，有效槽先排，再按固定顺序补齐。无警告 |
| 旧 none 在主槽，副为 Antigravity | 不可用 | 不可用、Antigravity | Antigravity、Codex、Claude。无警告 |
| 其他未知主，副为 Claude 或旧 none | 不可用 | 不可用、Claude 或仅不可用 | 有效副先排，其余补齐。提示未采用保存选择 |
| 有效主 A，其他未知副 | A | A、不可用 | A 先排再补齐。提示未采用保存选择 |
| 明确选择真实副 B 并确认 | 仍为原主 | A≠B 显示两端，A=B 显示一端 | 按新的真实选择排序。无效主时 B 第一 |

固定补齐顺序为 Codex、Claude、Antigravity。v0.9.0 的两个参数均为 Optional。缺字段或旧编辑器若能实际保存空值，交给旧解析器的 nil 走相同默认。以公开入口确实返回「Antigravity / nil」为例，v0.9.0 的 S/M 保留 Antigravity，L 曾显示 Antigravity、Claude。新版在旧 L 来源无法辨别时只显示 Antigravity；XL 应显示 Antigravity、Codex、Claude。「Antigravity / 字面 none」在 L 只有 Antigravity，XL 仍同序三端。「nil / Antigravity」在 v0.9.0 的 S/M 为 Codex，L 为 Codex、Antigravity；新版 XL 为 Antigravity、Codex、Claude。R3 的 JS large resolver 把 null 当作无副端，最终 UX 应补**真正缺失参数**的原生基线样本。旧主 none 是兼容注入，不宣称 v0.9.0 主选择器允许用户保存它。

**实现路径。** 保持 extension bundle、Widget kind、`QuotaWidgetIntent`、参数名、枚举类型及真实值的 raw ID。给主枚举增加只解码的旧 none 分支。副枚举保留同一旧分支。选择元数据（allCases、两个参数的 `supportedValues`）明确只提供三个真实值，旧值/未知不作为可选项。区分保存值的显示表示和可选项。更名「第二客户端」及本地化无需更换参数键。在隔离升版中先验证同键可选参数能否同时保留缺失信息、表示旧值并消除系统提供的清空动作。如系统仍提供清空，验证同键、同枚举、非可选参数加真实默认值及相同 supportedValues 的候选。在更改 optionality 后尤其要验证系统有没有把旧值或缺失提前归一到默认、改变 XL 顺序。非可选并不自动证明兼容。无法识别旧主 none 与未知的宿主反序列化也须记为阻断。不得通过读取系统私有配置库或升级时写新选择恢复这些区别。

### 原位升级的真实宿主验收

用同一隔离签名、bundle ID、App Group 和扩展身份做下列三条路径，各用独立的既有实例。固定同一合成发布，分别记录旧卡保存的主端、实际端名/端序/端块数、原因、尺寸/字号、编辑器可见选中态与输入代号。以紧邻升级前的最后画面记录真实变化；本次例外的预期输出按用户决定判定。由真实原位路径取得公开参数，再让两个历史渲染器对同一发布类别计算，至少覆盖上表生产可达分支。防御夹具另记，单份双端健康发布仅证明该类别。三端样本在支持它的版本使用。以下是待执行的验收。

| 路径 | 要放置和保留的实例 | 必须观察什么 |
| --- | --- | --- |
| v0.7.5 → 新版 | 主 Codex 的 S/M/L 各一张，主 Claude 的 S/M/L 各一张，共六例，直接原位升级 | 在 v0.7.5 记录六张卡各自的最后显示。S/M 核对有效主端；L 分别核对其数据决定的端数和顺序以及独立保存的主端。旧声明无副键不等于升级后 OS 会交付 nil。 |
| v0.7.5 → v0.9.0 → 新版，途中不编辑 | 对上述两主端及 S/M/L 分别保留旧实例，v0.9.0 阶段不开编辑器 | 分别记录进入 v0.9.0 后的首次画面和离开它之前的最后画面。新版与后者比较，同时保留 v0.7.5 观测定位变化发生在哪一跳。 |
| v0.7.5 → v0.9.0 → 新版，途中只改主端 | 用另一组原卡在 v0.9.0 把主端明确改为 Antigravity，副选择器不打开、不改动 | 记录保存、重载后 S/M/L 所见和 provider 得到的两槽。若确实交付 Antigravity/nil，按该例验证；若系统已将副槽具体化为 Claude 或其他状态，按实值验证并保留观察。只改主端这一操作本身不能证明副端仍为 nil。 |

**v0.9.0 旧编辑器先取证。** 在同一签名的隔离 v0.9.0 中文、英文宿主放置真实卡，分别打开主、副选择器，保持另一槽为可辨的真实端。逐槽尝试清除、退出再打开并重载，区分“根本不能清”“看似清除、保存后恢复默认”“确实保存为 nil”和“可见操作但无法证实保存值”。记录 OS、应用版本、语言、尺寸、所做操作、保存前后显示和可用的公开 Intent 读值。副槽主动选列表里的 None 单列为字面 none。旧编辑器没有 XL，保存值在 XL 的解释由同值配置及新版宿主另验。

**可清空性的实测分支。** 某槽能保存 nil，就在 v0.9.0 建立已放置卡分别保存「nil / Antigravity」和「Antigravity / nil」中可生成的情形；两槽都能保存时另验「nil / nil」。正常、重复和合法主端配旧副 none 同样保留真实卡。上述三条历史路径及每种可生成的 v0.9.0 配置，都在最后一跳分别核对 ① 原位升级后未开编辑器的结果，② 打开不改退出后的选中态、读值和画面，③ 主动选一个指定真实值后只改变预期槽，④ 经过重载/重启仍符合对应行。用独立放置的对照卡在未编辑情况下重启，避免主动修改遮住静默写回。某槽确实不能由旧编辑器清空，记录该 OS 与该槽的操作证据，才改用注入 nil 验解析；若证据不足以判断实际保存值，则该真实升级情形仍待证。另以未知 raw 和旧主 none 分别注入，不把它们折为 nil。

### 公开接口的判据与放行边界

`AppIntentTimelineProvider.snapshot(for:in:)`、`timeline(for:in:)` 给扩展的是当次已解析的 typed intent 和 family。宿主可用 `WidgetCenter.currentConfigurations()` 及 `WidgetInfo.widgetConfigurationIntent(of:)` 交叉记录 kind、family 和可读参数。回读整个 intent 失败要与成功取得 intent 且某槽为 nil 分开。SDK 26.4 的这些接口没有提供「该 widget 创建于哪个版本」「这个参数键曾否存在」「此真实值由用户选择还是系统补默认」的标记。两种历史声明中也没有可回读的逐卡迁移标记。`WidgetInfo.id` 没有承诺暴露上述来源。应用安装版本、当前枚举声明或新版才加入的哨兵均不能还原已放置卡的历史。[Apple AppIntentTimelineProvider](https://developer.apple.com/documentation/widgetkit/appintenttimelineprovider) · [Apple WidgetInfo](https://developer.apple.com/documentation/widgetkit/widgetinfo)

**已决定的旧 L 回退。** 对已放置旧 L，若成功读取的配置中 secondClient 为 nil，且公开信息无法区分它来自哪条旧路径，按用户决定「保留主端单列，用户主动选副端后才加第二列」。先保留主槽（缺主仍按原主槽规则），仅分配这一个端块，读数、不可用原因随该端正常显示。此判定与发布中有几端、有无窗口、两段旧画面是否相同无关。它可能将 v0.7.5 依发布显示的双端、或 v0.9.0 因默认 Claude 出现的双端改为单列；正是本次批准的兼容例外。

| 同一隔离实例和观察时点 | 新版大号验收 |
| --- | --- |
| 旧 L，Codex/nil，来源不可区分；从未打开编辑器。分别用双端健康与仅 Claude 有数据的发布 | 两例都只分配 Codex 端块。后者显示 Codex 本身的缺数原因，不借 Claude 的窗口。Antigravity/nil 以同法只分配 Antigravity。 |
| 打开编辑器不改退出、重载、重启；另留一张从未编辑的对照卡 | 公开读值和单列保持一致。显示一个虚假的当前副端、打开即写回副端或自动增列，均不通过。 |
| 主动选真实副端并保存 | 与主端不同才加第二列；相同仍为一列。核对重载后保存值、端数和顺序。 |

新卡明示的 Codex/Claude 默认以及已选有效副端走普通布局；字面 none、重复与未知各按上表，S/M/XL 不走这项回退。可辨来源须有**升级前已存在、升级后仍可公开读取**的依据。若宿主已将副槽默认物化为真实值，按公开返回的真实值渲染，另记是否与旧卡/编辑器相符；无法证明其来源时，验收不得将该例算作 nil 回退通过。整体 intent 读失败同样不构成副槽 nil。测试记录、当前安装版本与另一张卡的配置都不能替代缺失证据。

**XL 编辑器与排序的双向对照。** 固定填充顺序 Codex、Claude、Antigravity。对每个旧版确实可保存的空槽保留真实升级实例，分别比对首次展示、仅打开编辑器的“当前选中”标记、未改退出后的公开参数/顺序、主动保存及重载后的结果。

| 旧值，并且新版公开入口仍能识别空槽 | 未编辑 XL 的顺序 | 打开不改的失败判据 | 主动编辑的阳性对照 |
| --- | --- | --- | --- |
| 主 nil、副 Antigravity | Antigravity、Codex、Claude | 若主选择器把 Codex 标为**当前已选**而卡面第一端是 Antigravity，则编辑器与卡面矛盾。无改动退出却把主写成 Codex 或改变首端，也失败。 | 明确选 Codex 为主并保存后，回读 Codex/Antigravity，顺序为 Codex、Antigravity、Claude。 |
| 主 Antigravity、副 nil | Antigravity、Codex、Claude | 若副选择器把 Claude 标为**当前已选**而卡面第二端是 Codex，或无改动退出却写成 Claude、改变第二端，也失败。 | 明确选 Claude 为副并保存后，回读 Antigravity/Claude，顺序为 Antigravity、Claude、Codex。 |

编辑器只列三个真实端。候选列表中的首项或焦点不足以证明已选择或写回，应同时记实际选中标记、公开读值和卡面；打开后没有改动仍须与独立未编辑重启对照一致。旧副字面 none 与副 nil 在该 XL 例同序且无警告，未知副同序但要提示未采用。在新版增加 None、空行或等效清空动作均失败。若旧槽不可实际清空，按上文区分“早期没有副键”的真实路径与仅能构造的输入，注入只验排序。若系统在读取之前就将空槽物化为真实默认值，记录可观察值及实际画面；证据不足时保持待证，已证实无法同时兑现编辑器和 XL 规则时交需求裁定，不据默认外观推断历史选择。

历史 S/M/L 是否能原位改成 XL 要在宿主记录；只能新放 XL 时，新实例只证明新版编辑/排序，历史输入另验。最终 UX 补两行主副对称样本、仅打开与明确保存后的对照、字面 none 和未知提示，并标明哪些有真实升级证据。

**新版编辑器放行。** 中英系统编辑器的两个列表各恰好三个命名项，逐个检查菜单、空白行、清除按钮及键盘删除。打开旧卡不得显示虚假的当前选中端，不得自行写回。全部已有种类、尺寸、有效主端和原有单端 L 均保留，且可主动换副端后才可放行。如公开接口无法同时满足，记录系统版本、原值、打开前后显示/回读及操作，交需求与最终 UX 作决定。重新加卡无法验证既有实例的升级。

本轮在 SDK 26.4 以 `swiftc -target arm64-apple-macos26.0 -typecheck -` 对现有 Intent 的临时输入验证了**两个同名非可选参数 + 三项 supportedValues + 原默认值**的声明可编译。AppEnum 元数据提取、旧实例恢复、列表/清空按钮和系统写回只可由真正宿主裁定。[Apple AppEnum](https://developer.apple.com/documentation/appintents/appenum) · [Apple IntentParameter](https://developer.apple.com/documentation/appintents/intentparameter) · [Apple AppIntentConfiguration](https://developer.apple.com/documentation/widgetkit/appintentconfiguration)

## 5. 额度窗口、端块与容量

| 客户端 | 脱敏观测与代表性布局 | 生产读路与边界 |
| --- | --- | --- |
| Codex | `codex-cli 0.153.4` 的一次 `account/rateLimits/read` 返回 `codex` 主限额的一条周窗及命名限额 `codex_bengalfox` 的 300/10080 分钟两窗，核对该响应时须保留三条。单窗和双窗用于核对留白与排版。主限额本身同时有两槽尚未由这次实测证实。[来源实测](../../../topics/subscription-quota/requirements.md#codex--an-answering-interface) · [适配边界](../../../topics/subscription-quota/architecture.md) | `appendCodexSnapshotWindows` 逐 limit ID 发布在场的 primary、secondary。缺少/null 分 ID 表时走单一快照，显式空表可无窗。按实报记录计数。[Codex 采集](../../../../internal/quota/codex.go) |
| Claude | Claude Code 2.1.332 的已测缓存有 `five_hour`、`seven_day`。2026-11-28 真实结构补记有一个 `kind=weekly_scoped` 的 Fable 模型窗；`session`、`weekly_all` 不再各加一窗。代表组合为两个共享窗，以及两个共享窗加一个 Fable。该观测没有给出其他模型的数量。[Claude 已测事实](../../../topics/claude-local-quota/requirements.md#已测事实) | StatusLine 提供两个共享窗，受准入的本地缓存按不同模型 key 投影实际出现的 weekly_scoped，与同一上下文已有窗合并，prose 可识别模型行。遍历数组只说明能够读取更多项目，不证明实际报告数或固定上限。[StatusLine](../../../../internal/quota/statusline.go) · [本地投影](../../../../internal/quota/claude_local_projection.go) · [模型行](../../../../internal/quota/claude.go) |
| Antigravity | 现场记录四个 StatusLine 窗口。`gemini-5h`、`gemini-weekly`、`3p-5h`、`3p-weekly` 对应 Gemini、Claude and GPT 各 5 小时和 7 天。1.5.26 的仓库夹具保留实测形状，百分比等取值为合成。中号必须完整显示四窗、各自的重置及同端状态。[现场及夹具来源](../../../archive/fixes/rc3-field-defects.md) · [使用说明](../../../specs/cli-manual.md) | StatusLine 和成功、零轮的 `agy usage --json` 共用窗口命名。过滤 disabled，未知且有效的桶保留独立窗和通用名。按本次报告展示。[捕获](../../../../internal/quota/antigravity_statusline.go) · [usage 读取](../../../../internal/quota/antigravity_exec.go) |

三端均无据可定固定总窗数。R3 的原型在 `c10a194e:prototype/src/readabilityData.js` 的 overflow 中用 `Array.from({ length: 12 })` 生成 Model 1…12。早期架构稿另以两个普通窗加十个假定模型推得十二窗。这是两种人为构造，两者都没有用户或供应方实报依据。合成输入只检验布局防御，不设定需求、拆分或发布门槛。

M/L/XL 将全部可读窗交给布局，保留当前客户端的窗口次序与标签消歧。S 复用 `quotaWindows(for:family:)` 的最紧窗判定（可用的已知最大已用百分比优先，沿用该端原有排序与回退）。百分比 null → 虚线空轨和破折号。`resets_at` 缺失或 `resets_at_reason=not_reported` → 紧凑行用 `—`、完整说明「未报告重置时间」。只有已知时间已到才写「即将」/now。未来时间复用 `quotaResetETA`。不把原始余额、Unix epoch 或窗口时长当重置。不同窗的时间归到对应窗口和客户端。

**端块状态。** 读数、套餐、归属、登录、失败、过期均先由每端模型确定，再按 family 排版。用已有的 `readableWindows`、`planDisplay/eligibleIdentityPlan`、`shownLoginDeadline`、失效原因和遮蔽身份的准入。将 `quotaLogin` 当前仅 L 的限制扩到所有要求登录的尺寸，将 L 的套餐规则扩到 XL。`attribution_confirmed=false` 且有窗口时在额度端块提示归属。依据实际已发布字段，不因卡片尺寸或 Codex 当前生产默认 true 而抹掉显式 false。登录行独立按现行逐端的关联判定（Codex 缺确认、Antigravity 缺确认或额度归属未获证实、Claude 显式 unconfirmed。失效上下文保留其限制）显示关联提示。有资格显示的登录才出现，身份到期移除登录及依赖它的套餐，不移除仍有效的窗口。归属行不替代登录行。两者同时出现时，VoiceOver 也能区分。无窗口根据 `notRead/notSelected/missing/discarded` 给出本端原因。失败且保留窗口时并列「部分缺失」，过期取 Core 的 stale。逐端在头部或标记行写时间，多个端的页脚标明最旧。另一端坏掉不得改变 XL 其他两列的位置和字号。

**容量决定。** 以实际 content margins 后的可用尺寸测字，按 R3 的字号档、整句/短写、分组、换行、状态行预留和每端独立择档来排。L 对组合求可行高度，XL 等宽固定三列各自求解。现有 `QuotaWidgetFit.visible(...rows:)`、省略个数、缩小 family 后少一端、在视图外裁掉行均不能作为成功。中号首先为来源全部窗口与并发状态保留空间，按可辨的池分组、换行、调整间距，必要时才缩字。R3 已在合成画布验过 Antigravity 四窗配对、登录及过期；实机还要核对双重未确认、每窗百分比与重置、未报告重置及完整可读的状态。不能配对的真实四窗也须全部显示。XL 始终保留三个真实客户端及各端实际报告的窗口。

**容量验收按实际来源。** 对上表代表性输入比对发布中的窗口 key 集与画面中的窗口及状态。若今后有来源合同明确支持或脱敏观测到的具体组合，在原生画布重排后仍可复现溢出，记录来源/版本、窗口及状态、family、内容框、语言、字号与首处溢出，回需求第 4 条处理。人为增加模型或桶、任意压力样本压不下，只记防御测试结果。现行方案不引入分页、跳转或静默减行。

## 6. 家族注册、复用和刷新

| kind（沿用相同前缀） | family 与配置 | 保留的原生识读任务 |
| --- | --- | --- |
| magnitude | S/M/L。client + period | S 金额、token、会话行与短走势。M 三时段与近期走势。L 主读数、统计、期间峰值和会话行。S/L 按选定 client×period 使用既有 `sessionScopeRow` 的旧代与不可用判定。 |
| composition | S/M/L。client + period | S 首模型占期间总 token。M 各前列模型的占比。L 加 `DesktopTokenMix` 互斥分片、模型与客户端小计。不以展示出的前列模型之和取代期间分母。 |
| trust | S/M/L。client，固定 today | S 可确定的质量层。M 质量层与覆盖。L 保留 provider 明细、未计价摘要及适用的客户端特例。沿用同期间质量、计价的不同分母。 |
| rhythm | S/M/L。client，固定 30d | S 活跃天数与最忙线索。M 周×时。L 加日历、实际峰值日与按日统计。 |
| quota | S/M/L/XL。原主、副端 | S 一端一窗。M 一端全窗。L 一或两端全窗。XL 三端全窗及新鲜度，主副端仅决定次序。 |
| clientComparison（新） | 仅 XL。period | 三行比较 token、金额与可信程度、覆盖与峰值。读取失败仍显示正确种类和时段。一端缺数据保留行。 |

修改面在 `AgentDeckWidgetBundle`、`AppIntentConfiguration.supportedFamilies`、`AgentDeckWidgetKind`、`AppGroupWidgetKind.widgetKitKindIdentifier`、header、typed failure、placeholder、scope/period 文案和布局路由。宿主 `AgentDeckMain.widgetKinds` 的显式 reload 列表及其断言也须包含新 kind。现有四种用量卡继续按已发布的配置渲染，旧种类不改标识。SDK 的普通 `.systemExtraLarge` 从 macOS 14 可用，部署目标 26.0 已覆盖。portrait 在 macOS 不可用。只向图库申报上表 family。不支持 XL 的宿主仍提供原有家族，新种类不伪造 S/M/L 版。意外 family 的防御分支显示受支持尺寸说明，避免误路由为小号或其他 kind。真实 XL 的 content margins 和点数取宿主给出的尺寸，不把原型画布或 `WidgetLayoutContract.canvas` 的 default 小号尺寸用于 XL。[注册](../../../../apps/macos/AgentDeckWidget/AgentDeckWidgets.swift) · [宿主刷新入口](../../../../apps/macos/AgentDeckApp/AgentDeckApp.swift) · [Apple WidgetFamily](https://developer.apple.com/documentation/widgetkit/widgetfamily) · [Apple Widgets HIG](https://developer.apple.com/design/human-interface-guidelines/widgets)

**共享视觉语义。** 在 `WidgetFrame/Header/Footer`、`WidgetAccessibility`、`WidgetFormat`、`WidgetCopy` 与已有 QuotaBar、ShareTrack、TokenStackBar、热图/走势上统一字号层级和绘制。保留已有单位、精度和额度 75%/90% 阈值。浅深色实测填充对管内、轮廓对实际底色均 ≥3:1。精确比例决定填充，不设 1.5% 下限。真零空管，未知虚线。正值舍入为零则数值旁写 >0 并读出。未舍入宽度 × displayScale <1 物理像素则另画管外标记。堆叠分片在扣除间隔后的实际可填宽度判断，把微量提示放在同名分项旁。趋势柱的正值可保留一像素提示高度，零柱为零。框头/页脚、失败/降级和完整可访问名称使用同一份数据与双语资源。[布局和格式](../../../../apps/macos/AgentDeckWidget/WidgetDomain.swift) · [视图与无障碍规则](../../../../apps/macos/AgentDeckWidget/WidgetViews.swift) · [文案](../../../../apps/macos/AgentDeckWidget/WidgetCopy.swift)

**辅助显示。** 当前 `presentationFamily` 在注入 `.accessibility5` 时 L→M、M→S。应分离宿主物理 family、该 kind 的内容要求与排版深度。既有四种用量卡保留既有降深路径和失败文案。额度 M/L/XL 按真实 family 确定端数、全窗与状态，缩字前先重排，禁止通过降 family 丢字段。对比 XL 可按 R3 将金额/覆盖移至端名下，走势图缩为峰值，保留三端、期间、时效、各项读数及不可用原因。macOS 不提供 iOS 式用户 Dynamic Type。记录可用的系统文字/显示缩放、对比度、默认缩放日常距离及真实宿主表现，将注入最大字号的原生视图压力测试单列。读取 `widgetRenderingMode` 可区分 fullColor、accented、vibrant，不能保证扩展获知每项桌面淡化设置或控制最终合成。按实际单色/淡化画面验证数值、轮廓、线型和热图深浅。[Apple WidgetRenderingMode](https://developer.apple.com/documentation/widgetkit/widgetrenderingmode) · [Apple Typography HIG](https://developer.apple.com/design/human-interface-guidelines/typography)

**按 kind 失效。** 共享文件以单次写提交，但 `WidgetSemanticProjection` 按 kind 比较可见语义，`WidgetTimelineReloader` 在成功提交后只请求受影响者。冷起未知基线包含第六种，失败、被超越的代不发成功 reload。维持会话摘要仅触发 Magnitude、订阅访问/标记/显示时间及身份有效期仅触发 Quota 的隔离。所有支持的 family/配置的字段都要纳入对应 kind 的投影，而不是只哈希当前样本配置。[语义比较](../../../../apps/macos/AgentDeckShared/WidgetSemanticProjection.swift) · [发布与身份续期](../../../../apps/macos/AgentDeckShared/WidgetSnapshotPublisher.swift)

| 只改一类输入 | 必须刷新或保持的边界 |
| --- | --- |
| periods.totals，或可用性/期间变化 | Magnitude、Composition 用到了相应期间。新对比也纳入三个具体端的 periods.available、period 和消费的 totals 字段。单独变 models 触发 Composition，不应触发对比。单独变 session_scope_summary 只触发 Magnitude。 |
| 逐日桶、今日小时桶、日界 | 逐日 token 影响 Magnitude、Rhythm 与对比。逐日 cost/incomplete 影响 Magnitude。today 的 token 小时桶/through_hour 影响对比，保留当前 Rhythm 对 hourly 的投影。对比还纳入消费的日界。同数值跨日换峰值标签也须刷新。 |
| 质量与计价 | 质量变化触发 Trust。本端 pricing 的可用性、期间、P/U 变化触发 Trust 及对比。现有 Magnitude 的 PricingFlag 取期间 totals.unpriced_components 和 pricing_complete，继续按 totals 刷新。不要把组件数改称未计价事件次数。计价成员新摘要字段由读取它的 kind 触发。 |
| 客户端小计、订阅、时效 | client_subtotals 由 Composition 消费。若其显示新依赖各端 periods.available，投影应同时包含。订阅变化（含窗口时间、reset、标签、来源、身份到期）触发 Quota，三端包含未选作主副的第三端。Quota timeline 为**真实 family 全部显示端**的 login/plan 到期建 entry，沿用续期提前重投。用量可用性、partial 及年龄从旧变新要覆盖所有显示它的 kind。用判定时刻比较新旧年龄档，沿用 timeline 推进至过期，避免仅因发布心跳时间不同逐次全刷。 |

## 7. 与其他成员的交集及验收归属

会话树分支核对到 `b7f9a1e9`：读路径实际涉及 `internal/usage/presentation.go` 与桌面夹具测试，`session_scope_summary` 的 count/unknown_count 可因根归属改变。未出现该分支对 WidgetViews 的同文件修改。其任务 4 的已放置 Magnitude 真卡骨架/实际根计数核对仍由会话树成员处理。本专题保留同一 session 行及其可访问名称。对比不读会话数，也不以父子会话重新累计金额。

计价设计分支 `0b2bc702` 已改共享 `prototype/src/Widgets.jsx`、i18n 并增加 widgetPricing 标本。其 #4 计划直接修改 `WidgetDomain.swift`、`WidgetViews.swift` 的 Trust 计价摘要、`DesktopWire.swift`、Go presentation 与产出夹具。#5 使用隔离注册和 Debug 时钟，涉及 `WidgetTimeline.swift`、`WidgetViews.swift`。本专题在共享视图、选择性刷新、普通 Widgets 入口、语言/外观切换和尺寸预算上叠加，保留计价原因、分组次序、时间注入与旧字段解码。按版本固定契约，会话树先合入 main 再实施计价。本专题合入时按实际候选复核，不预判分支无冲突。三份生成夹具 snapshot-complete、snapshot-empty-client、snapshot-performance/synthetic-snapshot 及 gui-json-contract 的计价变更由 producer 所属任务再生。本专题用合成扩展样本覆盖降级，不覆盖其生成结果。成员收口在同一最新版本上叠加稳定 [产品契约](../../../specs/cli-design.md) 和 [使用说明](../../../specs/cli-manual.md)，版本层统筹历史与联合验收。

| 验收层与归属 | 输入、观察值及放行条件 |
| --- | --- |
| 展示模型/配置单元 · 本专题 | 两个方向的 v1 解码与原生注入覆盖旧两端、无 hourly、今日启动发布、缺项、真零/占位、三种金额、无分母/0%/极小覆盖。金额峰与 token 峰故意错日、并列 token 峰、无活动。用第 4 节所有行断言 ordered slots、未知提示与读数。Quota 单独测无 reset、失效、归属或关联各自发生及并发、登录到期。按实际窗 key 集检查 M/L/XL 无丢失。 |
| 合成发布与宿主侧单测 · 本专题 | 在私有临时目录把合成 desktop envelope 交给真实 AppGroup 发布器，再由 Widget reader/loader 解出同一文件。固定日期、时区、发布代及三端数值。改动上表每一类字段，记录实际 affectedKinds 和 reloader 参数。覆盖首发、无语义变化、跨午夜、旧→新、登录截止、失败/迟到发布。使用 `AppGroupSnapshotStoreTests`、`WidgetPresentationTests`、`WidgetTimelineTests` 和 `WidgetCopyTests` 的既有入口。 |
| 同源设计核对 · 本专题最终 UX | 对照 R3 的 quota-daily/counts/identity/config/xl、compare、usage-edge。每个样本保留 family、实际内容框和缩放、字号/条粗、窗口 key 与显示次序、百分比原值/文案/填充宽、reset 或原因、每端时间与资格、计价计数和三态、走势实际桶/单位/峰值、双语 VoiceOver 名称。以一致数据、语言、外观与 v0.9.0 对照。两个视觉边界达标，无错误填充、遮挡、无声截窗。最终 UX 明列安全配对条件、缺参数/未知差别、金额零证据、日界、旧大号缺副端回退与实际宿主结果。 |
| 隔离原生 · 本专题 | 同签名身份连续升级但与用户 App/容器隔离。在桌面与通知中心分别添加两个 XL，返回已放置的五种 S/M/L，按第 4 节实测中英编辑与升级。默认缩放日常坐姿完成需求第 8 条各卡识读。明暗/单色、最长原因、最大可用文字设置、中号四窗双重未确认及过期、大小端块不等行数、三端一端不可用，以及第 5 节有来源依据的窗口组合均核对实际画面。记录系统/候选/签名、family、显示设置和合成数据。注册成功或注入视图不能代替真实编辑器、VoiceOver 和宿主显示。 |
| 同代联验 · 各成员及版本装配 | 会话树负责真实 Magnitude 根数、未知根和骨架问题。计价负责生产身份/受控映射、未计价原因和 Trust 真实投影。本专题负责保留这些输出在改版后的可见性与比较口径。版本控制用同一组合候选和期间逐端与 CLI、菜单栏及 Widget 对账，区分默认构建和夹具身份表结果。 |

当前证据包括固定对象、生产与解码源码、上述合成文件往返和公开 SDK 类型检查。配置升级、真实系统 XL、宿主字形与色彩、VoiceOver、实报窗口组合的原生可读性及跨成员联合呈现仍待相应隔离验收。
