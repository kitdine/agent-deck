---
status: historical
created: 2026-12-01
retired: 2026-12-09
---

# Antigravity — 菜单栏

Stage: final，2026-12-03 修订草案（未修订条款沿用 Stage 7a 与 [architecture.md](../architecture.md) §8 的对账及 Round 3 评审与原型证据。§3 标题行、§4 的刷新相关四行、§5「手动动作说明」和 §6 末行按官方 `agy usage` 修订，待重新评审，不沿用旧评审结论）

在菜单栏查看 Antigravity 的用量、会话、原生额度和登录关联。沿用 v0.8.0 面板、[统一额度卡](../../../../topics/claude-local-quota/ux/menubar.md#2-与-codex-的对齐)和[主题需求](../requirements.md)。Go 发布脱敏视图。面板看到的是当前投影和最近有效观测。

## 1. 样例来源

共享[产品原型](../../../../../prototype/README.md#antigravity-框架标本)使用实际 Popover、筛选条、额度卡和页脚组件。所有值均为合成数据。入口参数中的 `lang=zh` 代表 zh-Hans。

| 场景 | 共享原型入口 | 渲染标本与证明点 |
| --- | --- | --- |
| 用量与会话 | `?agy=confirmed&tab=usage&client=antigravity`、`?agy=confirmed&tab=sessions&client=antigravity` | 五页签、四端全名与选择态在 280 pt 可读。[用量](prototype/menubar-usage-en-dark-280.png) · [会话](prototype/menubar-sessions-zh-light-280.png) |
| 被动读数及手动读数 | `?agy=confirmed&tab=quota`、`?agy=unconfirmed&tab=quota` | 脱敏邮箱右侧关联图标区分已确认与未确认。[确认](prototype/menubar-confirmed-zh-light-420.png) · [未确认](prototype/menubar-unconfirmed-en-dark-280.png) |
| 尚无读数、签出 | `agy=never_probed`、`signed_out` | 首次无读数与明确签出各有原因。[尚未观测](prototype/menubar-never_probed-en-dark-280.png) · [签出](prototype/menubar-signed_out-en-dark-280.png) |
| 首次 API key 与旧额度失效 | `agy=non_subscription`、`non_subscription_discarded` | 首次只呈现门禁原因，旧额度失效显示独立状态。[不适用](prototype/menubar-non_subscription-en-dark-280.png) · [已失效](prototype/menubar-non_subscription_discarded-en-dark-280.png) |
| 阻断路由、路由不明 | `agy=route_conflict`、`route_unknown` | 显示各自的理由并隐藏数字。[非个人](prototype/menubar-route_conflict-en-dark-280.png) · [未知](prototype/menubar-route_unknown-en-dark-280.png) |
| 换号、身份密钥重置 | `agy=context_changed`、`identity_key_reset` | 清空前代窗口和旧登录身份。[换号](prototype/menubar-context_changed-zh-light-420.png) · [密钥重置](prototype/menubar-identity_key_reset-en-dark-280.png) |
| 保留旧读数、解析失败 | `agy=retained`、`parse_failed` | 探测失败保留合格旧窗口与原年龄，解析失败说明格式原因。[保留](prototype/menubar-retained-en-dark-280.png) · [解析失败](prototype/menubar-parse_failed-en-dark-280.png) |
| 未知占比和重置 | `agy=unknown_percent` | 投影含原始余量时，百分比仍为 `—`，轨道无填充，保留未知重置理由并省略余量行。[未知 en](prototype/menubar-unknown_percent-en-dark-280.png) · [未知 zh](prototype/menubar-unknown_percent-zh-light-280.png) |
| Credits 与重置次数 | `agy=credits` | 两个独立左标签右值行，与窗口及登录分开。[Credits en](prototype/menubar-credits-en-dark-280.png) · [Credits zh](prototype/menubar-credits-zh-light-280.png) |

额度场景均追加 `tab=quota`。2026-12-03 修订已把共享原型的 `policy` 文案改为 §5 的新说明，并用现有生成器重出含该说明的 23 张额度页标本（上表 16 张及 `menubar-confirmed` 的其余 7 个语言、外观和宽度组合）。复评修复后按 §5 资格文案再次重出同一组 23 张。这些标本待随修订复评，用量与会话标本不受影响、保留原字节。截图展开滚动内容以显示整张卡，宽度和原生窗口内的垂直滚动分别验收。浏览器标本验证布局、文案和交互顺序。原生无障碍读序、字体和跨进程刷新由 G1、G2、G4 和隔离测试验证。[标本 manifest](prototype/manifest.json)

## 2. 布局与筛选

- 用量与会话共用现行客户端选择、周期和回退；顺序固定为「全部 · Codex · Claude · Antigravity」。切换客户端同步更新主金额、用量、构成、归因、会话、会话来源和信号。变更筛选不触发额度探测。全部用量包含辅助手段消耗，`work|auxiliary|all` 只改变会话及受范围控制的信号统计。
- 两行等高胶囊保留客户端全名和其范围金额。420 pt 等分四格；280 pt 压缩格内留白和金额的次要精度，保留四个完整客户端名称、可见焦点、选中态和无障碍全名。可用宽度不足四格最小值时换成两行等宽格，顺序不变。示例英文窄宽保留 `Antigravity`。已知金额、部分金额、无可信价格分别沿用原金额、`≈`、`—`，空范围与部分/不可用范围分别呈现。
- 用量页与会话页保持原区域顺序和滚动行为；缺少新客户端 scope 的旧 wire 显示局部不可用，明确的空 scope 才显示空状态。列表没有可用标题时沿用可见预览或既有回退，不展示隐藏文本。区分来源静默、部分发现、索引中、过期和已确认消失。筛选选择保留至既有重置边界。
- 页脚 Provider 摘要、入口、选择菜单和确认保持 Codex、Claude 两行。Antigravity 的账单渠道在用量/归因里随证据展示，个人官方额度适用性由额度卡反馈，均不产生可切换项目。当前 CLI 路由不能回填历史账单或推断固定为订阅。

## 3. 统一额度卡

选中客户端按 Codex、Claude、Antigravity 排列。额度读取关闭沿用统一入口和设置引导；未选择 Antigravity 时不添加该卡。打开读取且选择该端后，显示卡名及有证据的状态，即使从未成功读到。保留现有滚动区、固定页头/页脚、全宽窗口行。

| 卡片区域 | 显示规则 |
| --- | --- |
| 标题和来源 | 标题 `Antigravity`。右侧取有效合并窗口最新观测的相对读取时间，过期另加标记，失效写 `—`。悬停和无障碍名称携带识别出的来源名；未知来源只播报时距。窗口行的读取时距与卡头不同才重复标时，自己的来源随提示。本地检查、文件 mtime 和旧缓存重放都不推进观测时间，只有状态栏捕获或官方额度查询（人工或计划读取）的新观测才推进。 |
| 套餐 | 有安全的额度侧套餐时按统一规则使用胶囊，重复的登录套餐省略。额度侧缺失时仅当当前已识别身份、全窗口同账号、至少有一窗，且身份套餐可安全单值显示时使用身份侧胶囊。读数不提供套餐时省略套餐行，冲突、不可安全显示仍沿用现有提示，有限的安全原值依统一规则只出现在登录明细中。 |
| 失败和窗口 | 同代普通刷新失败可保留有效旧窗口，失败行位于窗口之前，年龄超限时显示过期。缺窗时用原因行。禁用桶省略，未知百分比显示 `—` 和无填充。未知重置在原倒计时列使用 `resets_at_reason` 的本地化理由，例如「该客户端不提供此字段 / this client does not report it」，无理由时用 `—`。已报告的重置时刻到期后才显示「即将重置」。 |
| 原始余量 | 合法非负整数 `remaining_amount` 无单位，只留在 JSON 投影。菜单栏省略余量行和单位，百分比未知时对应位置仅显示 `—`。未知池、跨度、精度各自保留未知。 |
| 重置及 Credits | 有已验证的剩余重置次数时显示「官方重置次数」行，有本地重置观测时显示独立的「本地观察到重置」行。适用的 Credits 在这些行之后单独呈现，沿用统一双栏，左列 `Credits`，右列 `已读取 / Reported`，`Antigravity /credits` 进入悬停与无障碍名称。额度卡沿用 v0.8.0 的账号账单余额披露约束，估值使用独立窗口数据。 |
| 登录两行 | 第一行放当前或上次登录及脱敏邮箱。`identified` 的关联图标紧贴邮箱右侧，悬停显示关联文案，整条登录的无障碍名称包含同一语义。第二行按顺序放安全组织、未在标题重复展示的登录套餐、上次读取时间与原因，可按项换行。已有窗口、归属未确认且无可显示图标时，登录底部使用统一归属短句。归属计算包含被裁减的所有窗口。窗口过期可与已确认账号共存，身份过期时归属降为未确认。签出、非订阅、未知仅显示各自适用的安全身份状态。 |

## 4. 状态与动作

| 状态 | 行为与反馈 |
| --- | --- |
| 原生个人路由静态适用，首次尚未观测 | `never_probed`。卡片无数字，提供「手动刷新」现有动作、计划读取和被动捕获说明。静态默认 OAuth 路由与 onboarding 只能说明适用性，不能证明登录。 |
| StatusLine 捕获 | 被授权命令链产生窗口。当前 `identified`、未过期且全部窗口对同一账号有证据才显示已确认。单个窗口缺少证据时仍可显示合格读数，关联未确认。 |
| 正在手动刷新 | 复用顶栏全局刷新图标按钮。任一页签的人手点击在读取开启、已选、路由适用时可触发一次额度查询。`agy` 1.5.22 及以上且有已登记 usage 形状时为 `agy usage --json`，明确识别且有已登记形状的旧版为 `/quota`，版本未知、不受支持或缺少登记形状时不查询并显示现有失败原因。同账号当前证据明确适用时在同一预算内再查一次 `/credits`。保留当前合格窗口和年龄，忙时抑制重复启动，失败后可重试。 |
| `⌘R` | 保留现有快捷键的全局刷新入口，并在分发时区分按钮动作与快捷键。`⌘R` 对 Antigravity 只更新本地投影。Codex 和 Claude 继续使用各自在原生 `requestFullRefresh(trigger: .manual)` 中的行为。 |
| 计划读取与本地检查 | App 启动、唤醒、来源变化和定时完整刷新及 30 秒检查共用同一到期判断，未到期时只更新本地投影和时效，重复触发不多查。`⌘R` 和 Provider 切换对 Antigravity 只读本地。读取开启、已选、路由适用、`agy` 1.5.22 及以上且有已登记 usage 形状时，读取间隔到期且没有足够新的读数时后台最多执行一次 `agy usage --json`，结果像其他官方读数一样更新窗口与读取时间，不显示进行中状态，失败时按现有失败行和退避处理。旧版只读本地。StatusLine 自己产生新观测时可更新卡片。额度页按 §5 说明计划读取与手动入口。 |
| 官方额度查询合格但无可比较账号 | 本代身份已识别、有可比较基线且基线密钥就是本机当前密钥时，新窗口沿用该账号并保持已确认，不带可比较邮箱的 StatusLine 帧同理；没有这样的身份或读数结束了签出状态时标未确认（2026-12-08 起）。 |
| `signed_out` | 仅明确认证提示或明确签出的 StatusLine 才证明退出。手动命令立即取消回收，卡片显示未登录并清除旧窗口、套餐关联和测量；重新登录由用户在原生客户端完成，面板不弹认证输入。 |
| 首次 `non_subscription` | `modelProvider == "gemini"` 优先。`applicable: false`、`applicable_reason: non_subscription`，`failure` 与 `quota_context` 均为空。只呈现「不适用」和 Gemini API key 原因。 |
| GCP、企业、ADC 或未知路由 | 经验证的非个人路线不适用；未知配置表示不可判定，暂停主动、捕获与采样，隐藏不允许投影的数值。仅确认实际改道时永久作废旧上下文。 |
| 有前代额度的 `context_changed`、`signed_out`、`non_subscription`、`identity_key_reset` | `applicable: true`、`failure: null`、`quota_context` 有 `invalidated_at` 与原因。优先显示「已失效」和切换原因，移除旧窗口、读时、套餐和重置行。新身份安全可用时显示新身份和未确认关联，失效投递被拒绝。 |
| 源不可用、无合格窗口 | 区分未知理由、探测失败和解析失败。已认定的来源和诊断原因经过本地化映射，未知值降级至安全通用文案。无读数不显示 0%。 |

## 5. 文案

产品文案随应用语言；菜单项、卡片、读屏使用同套语义。时距与窗标签为动态值。

| 位置或条件 | zh-Hans | en |
| --- | --- | --- |
| 客户端筛选 | 全部 · Codex · Claude · Antigravity | All · Codex · Claude · Antigravity |
| 页签 | 额度 · 用量 · 构成 · 归因 · 会话 | Quota · Usage · Breakdown · Attribution · Sessions |
| 时间、窗口 | 2分钟前读取 · 已过期 / 5 小时窗 / 7 天窗 | read 2 minutes ago · Stale / 5h window / 7d window |
| 来源依次 | Antigravity 状态栏 / Antigravity /quota / Antigravity /credits | Antigravity status line / Antigravity /quota / Antigravity /credits |
| 顶栏刷新无障碍标签 | 手动刷新 | Manual Refresh |
| 顶栏刷新 tooltip | 手动刷新。⌘R 仅读取 Antigravity 本地状态。 | Manual Refresh. ⌘R reads Antigravity locally. |
| 暂无读数 | 尚未读到额度 | Quota not observed yet |
| 手动动作说明 | 状态栏可在使用时提供读数。读取开启、已选 Antigravity、路由适用，且 agy 1.5.22 及以上的响应格式已受支持时，按读取间隔查询额度，已有较新的读数时跳过。「手动刷新」同样需要路由适用，以及受支持的版本和响应格式。 | The status line can supply readings during use. When quota reading is on, Antigravity is selected, the route is eligible, and the response format of agy 1.5.22 or later is supported, quota is queried at the read interval unless a recent reading exists. Manual Refresh also requires an eligible route and a supported version and response format. |
| 刷新失败/解析失败 | 探测失败 / 输出格式无法识别 | probe failed / output shape not recognized |
| 不可用与未知百分比 | 不可用 / — | Unavailable / — |
| 未知重置 | 该客户端不提供此字段 / — | this client does not report it / — |
| 当前/上次身份 | 当前登录 / 上次识别的登录 | Signed in / Last known sign-in |
| 关联 | 与额度同一账号 / 与额度的账号关联未确认 | Same account as quota / Not confirmed as the quota account |
| 无安全身份但有窗口 | 无法确认账号归属 | account attribution unconfirmed |
| 登录状态 | 当前身份未知 / 未登录订阅账号 / 当前不是订阅登录 | Current identity unknown / Not signed in to a subscription / Not a subscription sign-in |
| 读取关闭或端未选 | 未读取 | Not read |
| Gemini API key | Gemini API key 模式不提供订阅额度 | Subscription quota unavailable in Gemini API key mode |
| GCP、企业或 ADC | 当前路由不适用个人订阅额度 | Personal subscription quota is unavailable for this route |
| 未知路由 | 无法确认个人订阅路由 | Personal subscription route could not be verified |
| 失效与原因 | 已失效 / 登录上下文已变化，旧额度已失效 / 已退出订阅登录，旧额度已失效 / 已切换为非订阅登录，旧额度已失效 / 无法与此前登录比较，旧额度已失效 | Discarded / Sign-in context changed; earlier quota discarded / Signed out of the subscription; earlier quota discarded / Switched to a non-subscription sign-in; earlier quota discarded / Cannot compare with the earlier sign-in; earlier quota discarded |
| 重置与 Credits | 官方重置次数 / 本地观察到重置 / Credits · 已读取 | Official resets / Locally observed reset / Credits · Reported |

## 6. 数据需求

后续架构逐行供给或说明拒绝原因。新取值不得改变 Codex/Claude 有效旧数据的显示。

| 字段或行为 | 用途与约束 |
| --- | --- |
| scope `all\|codex\|claude\|antigravity`、周期、时区范围、覆盖、发布状态及时间 | 用量和会话筛选、空/部分/首次/过期/读取失败、旧 wire 局部兼容。 |
| 用量成本状态/金额/币种、Token 组分、模型 slug 和价格覆盖、原生账单证据 `subscription\|api_key\|unknown` 对现有线值的映射 | 主金额和胶囊、构成/归因、可定价和未知；不从现时设置倒推历史。 |
| client + session ID、可见标题/预览、项目、模型、时间、时长、来源分类与 Work Signals 派生 | Session 明细及 scope，保持可见文本白名单，派生缺失显示 unknown。 |
| Provider 选择数据与操作域；Antigravity 原生路线适用性 | 前者仍限 Codex/Claude，后者用于额度门禁和本地诊断。 |
| 读取和选择、`available`、`applicable`、`applicable_reason`、`failure`、`failure_detail`、手动 in-flight 和终态 | 区分读取关闭、未选、`never_probed`、签出、非订阅、非个人路由、未知、超时、解析失败、无可用数据。 |
| 客户端/窗口 source、实际 `observed_at`、`stale`、窗口稳定 key、池、标签、跨度、可空百分比、精度、可空重置及原因 | 来源、紧张度、窗口行和观测时间。菜单栏省略 `remaining_amount`，不渲染上下文使用量，拒绝未知转 0。 |
| `plan`、`plan_reason`、`plan_display`、`reset_allowance`/原因、`observed_reset_at`、可选已验证 Credits 状态/来源 | 卡头与登录套餐去重；重置次数及 Credits 分开，不能供应的安全字段按缺省省略。 |
| `identity` 状态、新鲜度/到期、脱敏邮箱、可安全组织/套餐、最近读取原因、`identity.quota_association`、`attribution_confirmed` | 登录两行，Go 在裁减前按全部窗口确认，Swift 不接收邮箱原值或比较摘要。 |
| `quota_context.invalidated_at`、`reason=context_changed\|signed_out\|non_subscription\|identity_key_reset`、发布资格/代次 | 丢弃旧读数和阻止迟到数据显示，永久失效与临时门禁分别处理。 |
| 人工来源的刷新触发和同一次完成状态、计划读取结果、可用性错误、原生执行门禁 | 按钮有界等待、失败与重试。30 秒检查不各自启动命令，后台只在计划读取到期时运行一次 `agy usage --json`。 |
