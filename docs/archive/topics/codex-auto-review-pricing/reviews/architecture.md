---
status: historical
retired: 2026-12-16
topic: codex-auto-review-pricing
subject: architecture.md
---

# architecture.md 评审记录

## Round 1 — 2026-12-08

### 📋 独立设计评审

📊 综合评分 5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

冷上下文 Codex gpt-6.2-sol max，请求 `v0100-pricing-architecture-tasks-01`。候选 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `14544816ac833adee1b01515c82c40b7965723db`，产品基线 `e36484927f09d91987567da8dd989fb3c533852d`。

### 🔴 必须修复

- **`CARP-ARCH-R1-F1` · BLOCKER**。§B4 把 `PriceFreshnessCheck` 放在 `usage` 并返回 `doctor.Check`，而 `doctor` 已导入 `usage`。按设计落地会形成 Go 导入环。最小关闭判据是固定单向依赖，由 `usage` 提供纯时效数据，`doctor` 层生成检查行，桌面读取和重建复用同一判定。 架构 §B4 · 现有导入 · [Go 规范](https://go.dev/ref/spec#Import_declarations)
- **`CARP-ARCH-R1-F2` · MAJOR**。§A2 的可证路由会产生两种相反的错误。`catalogSubscription` 可仅凭 `official/exact` 在缺少凭据证据时推定 `personal_subscription`。`PriceDiagnostics` 又只为 Guardian 和特定执行档取路由，普通官方 API key 的 `acme-route-alias` 在明细中能命中区间，在诊断中却会因端点为空而落入未计价。最小关闭判据是明确调用级凭据的取证条件，让明细与诊断为身份候选取得同样的端点和渠道。分别断言缺凭据证据的官方调用、普通档别名的正例，以及既有免费和额度资格。 架构 §A2 · 渠道推定 · 诊断取路由
- **`CARP-ARCH-R1-F3` · MAJOR**。§A5 只把身份表摘要写入报告 `RuleSet`。派生缓存和发布快照校验的是 `CompiledPricingVersion()`，当前它返回内置价目表版本。仅更新身份表时，旧快照仍可复用，继续显示旧原因或缺少映射。最小关闭判据是让两个缓存的实际复用校验都感知身份表变化，并验证目录、数据库和时间窗不变时会重新投影，同时保留旧消费者的可选字段兼容。 架构 §A5 · 派生缓存 · 发布快照
- **`CARP-ARCH-R1-F4` · MAJOR**。§B4 把只改时效记录的刷新路径留到实现时决定。`settings` 写入会推进 serving revision，但读取旧发布快照时，revision 差异只会把快照标为 `stale`，读取仍返回旧健康行。`price update` 本身也只返回更新结果。同字节重下载后可以继续显示旧警告，失败后也可能看不到新的失败说明。最小关闭判据是写明事务提交到下一次正常桌面刷新之间的重建或发布路径，用已有完整快照分别验证同字节成功和仅写失败记录。跨 720 小时的重判继续只用快照行内数据。 架构 §B4 · revision 触发器 · 旧快照复用 · 更新命令
- **`CARP-ARCH-R1-F5` · MAJOR**。§B1–B2 把内置确认限制在 `bundled_models_dev` 来源。现有生成器保存的是原始 models.dev 字节的 SHA-256。用 `--file` 导入这份相同字节并激活用户目录后，按设计会丢掉已知确认，降为年龄下限。最小关闭判据是依据当前内容摘要选取适用的确认，覆盖内置同字节文件导入、不同字节文件导入和后续在线重下载。文件导入保留已有确认时刻。 架构 §B2 · 需求 R7–R8 · 内置原始摘要
- **`CARP-ARCH-R1-F6` · MAJOR**。§A3 的菜单栏和 Widget 映射组只有总次数与一个 `rate_missing`。同一区间内，目标模型可在一条有生效时刻的官方覆盖之前缺价、之后有价。CLI 能用 `calls=2, priced_calls=1` 表示部分计价，GUI 的单一布尔值会把两次都说成已计价或都说成缺价。菜单栏按截断后的 `from_date` 排序也无法保留同日两段的真实先后。最小关闭判据是投影保留组内计价、缺费率和其余未计价的依据及计数，按真实起点排序。用同一夹具断言三端结果，并验证「其余调用」的原因来自该标签尚未解释的事件。 架构 §A3 · 按调用时刻查价 · CLI 部分计价

### 🟡 建议改进

无。

### 🟢 已成立的设计

生产身份表允许零个确证区间，公开说明保留为背景，`ActualModel` 只用于所在响应。Guardian 仍按原始标签或活动标记先判断免费与额度排除。时效部分区分在线确认、文件导入和失败，严格超过 720 小时才过期。查看路径使用本地记录，失败记录只持久化分类。旧 Swift 解码器对未知健康动作会保留状态并禁用动作。 架构 §A1 · Swift 解码

### 📝 实施与复核边界

当前候选仍需闭合上述契约才能交付实施。需求中的凭据取证、免费政策、确认来源或刷新承诺变化，三端供数字段变化，以及基线的计价分派或快照复用变化，都需要复核关联条款。

专题文档结构检查通过，定点核对了未提交文档的空白和本地引用。主控的精确 CEv1 查询返回 `missing_work_unit`。本次只审设计的供数与可实施性。

## Round 2 — 2026-12-08

### 📋 独立复评

📊 综合评分 7.8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

冷上下文 Codex gpt-6.2-sol，请求 `v0100-pricing-arch-tasks-rereview-02`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，原件 blob `72d3c4e3714b3cb3c8f8f6e2a03c839eccdb3551`，产品基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`。

### 发现处置

**CARP-ARCH-R1-F4 · MAJOR · open**。发布后按 revision 重投影及正常重建的设计成立。当前回归直接写设置，不能验证更新服务实际写入确认和失败记录。应从 UpdateModelsDev 进入，以替身 HTTP 返回相同字节及失败，分别经过已有快照的普通读取和正常重新发布。验证降级时，在状态身份与 revision 核对成功之后，单独注入时效数据读取错误。

**CARP-ARCH-R2-F1 · MAJOR · open**。只给 desktopNow 和 time.Local 赋值无法控制 doctor、price 命令、stats/summary 窗口和桌面健康重建。基线 desktop.Service.loadHealth 创建 doctor.Service 时未传 Now。规定固定时钟如何到达所有这些实际入口，以不同于墙钟的用例核对。两种 wire-version 的 snapshot 命令均须指定 `--format json`。

**CARP-ARCH-R2-F2 · MAJOR · open**。活动目录的 effective_from 不能解析时，loadCatalogRows 提前退出，PriceStatus 和 doctor 可能到不了时效行。需要普通 price status、doctor 及完整快照在此夹具上报告 time_missing 和最近一次失败，保留确有目录错误时的计价语义。

**CARP-ARCH-R2-F3 · MINOR · open**。现有注册检查仅在候选扩展已唯一注册时通过。注册前允许空清单，遇到其他路径须停止；注册后用现有唯一候选路径检查。基线合成检查空清单、唯一候选、其他路径的退出码分别为 1、0、1。

CARP-ARCH-R1-F1、F2、F3、F5、F6 均 closed。单向导入、逐响应凭据与既有计费独立、身份表摘要使两类缓存失效、按内容摘要复用确认、三端按真实起点排序及组内计数均已核实。

### 证据与边界

文档结构、链接和局部空白检查通过。A3-SPLIT 三项定向测试通过，同日和跨日的 UTC 算术与当前合同一致。主控核对基线的健康服务构造、目录时刻解析、快照参数和注册判定。CEv1 查询本候选返回 missing_work_unit。真实更新链、隔离宿主与历史副本验收在实施阶段执行。

## Round 3 — 2026-12-08

### 📋 独立复评

📊 综合评分 8.2/10

Verdict: FAIL

Completion gate: FAILED

Codex gpt-6.2-sol，派发 effort 为 max，冷上下文请求 `v0100-pricing-arch-tasks-r3-01`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，评审文档 blob `5eedfe89aec4f9b1e30b89de90ff9f5f6276be0b`，源码参照 `782fbcbd9f8b0170824b11bbfd270c150539d88a`。

### 已关闭发现

CARP-ARCH-R1-F4 closed。用真实 UpdateModelsDev 和替身 HTTP 验证同字节成功及一次 404，检查提交、普通读取保留发布 ID、正常重新发布及恢复，读取失败在身份与 revision 核对后定点注入。CARP-ARCH-R2-F1 closed。commandNow 已覆盖 CLI、费用报告窗口、doctor 和桌面健康重建，两条快照命令显式选择 JSON。独立算例得到同日 29→30 天、跨日 28→31 天。CARP-ARCH-R2-F3 closed。四种注册清单在注册前预期为 0/0/1/1，注册后按现有脚本为 1/0/1/1。R2 已关闭的 CARP-ARCH-R1-F1、F2、F3、F5、F6 沿用。

### 待修复发现

**CARP-ARCH-R2-F2 · MAJOR · open**。基线 loadCatalogRows 在选目录前遍历联表，包括历史目录和模型。有效的活动目录 A 与历史目录 B 并存时，B 的目录时刻或模型时刻不可解析都会使读取失败，新设计却返回 A 的版本和 catalog_error，错误归因给 A。A 的在线确认值无效、仍有有效首次出现时刻时，应沿用年龄下限。若 A 的费率 JSON 损坏则计价读取本来就失败，同字节重下载也不保证改写现有坏行。

分别定义可确定的内容、可用费率及年龄证据。费率可用时保留原字段、金额、部分计价及完整诊断，加上所需时效字段。只有确认和可信首次出现证据均缺失时才给 time_missing，有适用失败则追加说明。分别验证活动目录、历史目录、单个历史模型的真实错误，保持基线报错及严重性，不把 B 的错误算给 A。硬损坏时的新成功信封、catalog_error、第二条 prices 警告及 full 成功报告主动省略诊断没有产品授权。时效行在能独立识别当前内容时仍可给出；缺失证据应有经普通入口可达的独立样例。

**CARP-ARCH-R3-F1 · MAJOR · open**。§C2 要求 #5、#8 中先实现者跑五条命令，#5 单独实施时缺少成员 B 的 #9 健康供数。#5 验证 A 使用的命令，#8 在 #7、#9 完成后验证全表，共享时钟可由先实现者提供。

**CARP-ARCH-R3-F2 · MAJOR · open**。§C3 的全 JSON 相等断言在两个计算时刻必然产生伪差异。`usage stats --period all` 的 data.range.to 取当前时刻，忽略 generated_at 仍无法相等。固定 UTC 窗口和分组，或只对同一事件集比较计价次数、金额及额度资格。

### 证据与边界

核对候选及参照指纹、链接和局部空白。独立评审用内存 SQLite 执行基线目录读取查询，检查活动与历史数据、注册规则和 UTC 算例。菜单栏的 28 个标本及已成立三项证据可沿用至相应合同发生变化，最后一项须与修订后通过评审的架构对齐。CEv1 对本候选返回 FAILED。真实更新链、原生宿主及历史对账仍待实施。

### 2026-12-08 定向复核与产品决定

请求 `v0100-pricing-reachability-r4-01` 对后续候选 `fb13a9c609ccafff2bdb28fdb79536a80444da31` 于产品基线 782fbcbd 作定向复核。本节保留单项结论，R3 的评分属于前一候选。

- **CARP-ARCH-R3-F1 closed**。A 的 #5 可独立验证 stats、summary daily 及 v1 桌面用量窗口，#8 在 #7 和 #9 后承担五组共六条命令。
- **CARP-ARCH-R3-F2 仍开放**。显式 UTC 日期和 day 分组已消除 range.to 随时钟变化的伪差异；还须核对相同窗口中逐事件键集合，再比计价数、金额、额度资格及原因，第二时刻复算同一集合。尽可能复用已有 PriceInvocations 提供的事件身份及资格证据。
- **CARP-ARCH-R2-F2 仍开放**。正常导入能读取费率时，当前目录自己的 effective_from 可解析并属于首次出现时刻的候选集合；缺失在线确认时仍有下限。内置快照有 retrieved_at。只缺年龄的成功画面可以通过纯输入验证。活动、未活动或历史模型行损坏时，要按基线实际错误出口及可证的目录身份分别断言。只读选择也须沿用至少一条可联接模型行的资格；没有模型行的孤立目录不能只凭激活键当作当前内容。
- **原生供数**。完整 v1 构建能提供健康信息，并可同时给出 usage_unavailable。App 的正常入口是 v2。无发布时引导构建可能失败，有有效同日旧发布时可能读到带过期标记的旧金额，重新发布遇 usageErr 退出。分别核对冷启动、读取已有发布和刷新失败的可见状态；不能将 v1 的输出当作 App 已显示新诊断的证据。

同日，用户在本次 v0.10.0 主控会话中决定保留损坏目录时 price status 的现有报错，并沿用现有桌面恢复。两项决定将进入修订稿及其独立评审。时间提示按每个入口实际能取得的数据验收。

## Round 4 — 2026-12-08

### 📋 独立复评

📊 综合评分 8.4/10

Verdict: FAIL

Completion gate: FAILED

Codex gpt-6.2-sol，派发 effort 为 max，冷上下文请求 `v0100-pricing-user-contract-arch-tasks-01`。HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `85eb75a93b3529a190976d8b801ea60b355da753`，产品基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`。

### 发现处置

**CARP-ARCH-R2-F2 · MAJOR · open**。当前目录时刻损坏时，price status 的非零退出、两种输出的 stderr 及 quick/full doctor 的既有错误均已核实。剩余三处须按基线入口分别说明。

- 激活键指向有模型联接行的 A、激活时刻缺失或为零，而 A 的 imported_at 比内置快照新时，modelsDevActivation 回退到 imported_at。确认无效且首次出现证据可用时，仍可给年龄下限。
- 孤立 A 只有目录行且其时刻损坏。计价的内联接可选 B，price status 的 priceHistory 另用左联接读取 A，排序比较时可能单独报错。另列可联接的历史目录或模型时刻损坏，以及费率或别名 JSON 损坏的行为，按实际选中的内容计算时效。
- 同日旧发布通过身份、校验和、版本及范围检查时，可能恢复旧 ID 与金额并标记过期。更新健康行另要求 revision 变化、已有可用健康部分与对应行、独立时效读取成功。无可用发布时 BuildToday 直接返回 TodayPresentation 错误，完整发布才可能返回 prepare desktop usage and pricing 包装。刷新失败后内存快照继续显示，新的时效行须有成功的 v2 读取或发布为依据。用独立断言固定金额、发布和健康行。

**CARP-ARCH-R3-F2 · MAJOR · open**。固定 UTC 窗口并按逐事件键对齐已写入 C3。基线 PriceInvocations 的渠道与模型是计价结果，不能用这两列还原官方端点证据、逐响应凭据或 ActualModel。两笔 personal_subscription 可能分别来自精确官方路由推定和 ChatGPT 标记。须提供能在基线与候选实际运行的只读导出，按键补充两边对应的证据字段，拒绝空键和重复键，先比缺失／新增事件，再比较计价、免费政策、额度资格与原因。部分计价需比较 KnownAmount；两条 Amount 同为 null 时仍可能有不同已知小计。首次用相同时钟，后续用同一事件集合换时复核。来源文件清单的 2,226 项身份另行验证。

此前已关闭的架构 R1-F1～F6、R2-F1、R2-F3、R3-F1 均沿用。成员 A 的三条独立命令和 B 的五组六条命令分工成立。

### 证据与边界

独立评审对照产品基线、候选与四份参照稿，核对 19 项共享原型源清单及 #1–#4、A3/C2 的复用范围。主控核对 modelsDevActivation、priceHistory 与逐调用计价结果的字段。CEv1 对本轮原件返回 FAILED。CLI 与菜单栏设计已分别通过表面评审，终版对齐限于尚在修订的供数与验收。原生宿主与历史副本留给实施验收。

## Round 5 — 2026-12-09

### 📋 独立复评

📊 综合评分 8.6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-pricing-arch-tasks-r5-02`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 xhigh，作者为 Claude Code。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，送审文档 blob `e5a1dc7325d065d262eed2f5b861cb7b7b7e52a6`，产品代码基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`。四份冻结文档只作对齐依据。

### 逐项处置

- **CARP-ARCH-R2-F2 · closed**。旧数据库回退规则、孤立目录与「按入口核对」七行表与基线逐项一致。`loadCatalogRows` 以内联接读取，只在行已激活且激活时刻非空时解析（`internal/usage/catalog_rows.go:44-48`）；`modelsDevActivation` 在激活时刻为零值时回退 `imported_at`（`82-87`）。激活设置指向没有模型行的目录 A 时，没有联接行满足激活条件，计价按 B 进行。`priceHistory` 以左联接读入全部目录，目录多于一行时在排序比较器里解析时刻，失败返回 `invalid price catalog time: `（`internal/usage/usage.go:2612-2632`）；`PriceStatus` 先调 `priceListAt` 再调 `priceHistory`。B1 写入位置与 B4 桌面恢复路径也与基线一致。
- **CARP-ARCH-R3-F2 · closed**。历史对账改用带 `agentdeck_acceptance` 构建标签的公共导出文件与基线、候选适配，在同一只读事务读取 `evaluateCatalog` 使用的原始依据。`actual_model` 取 `evidence.ActualModel`，`explicit_channel` 与 `chatgpt_marker` 取 `evidence.Channel` 与 `evidence.ChatGPT`，都不从结果列反推。结果列含 `amount` 与 `known_amount`，能区分 `unavailable` 与 `partial`。身份键与拒绝条件具体可执行。第 5 步放行条件过宽另立 CARP-ARCH-R5-F2。
- 此前已关闭的 CARP-ARCH-R1-F1 至 F6、R2-F1、R2-F3、R3-F1 维持 closed。

### 🔴 待修复发现

- **CARP-ARCH-R5-F1 · P2 · open**。`architecture.md:598` 把 `usage summary`、`usage stats`、`usage sessions` 的 JSON 统一写成 `data.price_catalog`，`architecture.md:369` 写 `price list` 的 JSON 有 `identities` 数组但没有指明位置。基线中 `usage.Service.Sessions` 返回 `[]SessionSummary`，`PriceList` 返回 `[]EffectivePrice`，金标 `cmd/agentdeck/testdata/phase7/gui-json-contract.json` 固定 `usage.sessions` 与 `price.list` 的 `data` 为 JSON 数组，数组无法挂属性。基线对数组型 `data` 增加元数据的既有做法是 `output.Envelope` 的顶层可选字段，如 `session_selection`，其注释写明不改变 `Data` 的形状。关闭条件：在 §B3 与 §A4 写明这两个字段在 JSON 中的确切位置；采用信封顶层字段时登记与冻结文档 `ux/cli.md` 中「`usage sessions` 的 `data` 新增 `price_catalog` 对象」一句的同步项。
- **CARP-ARCH-R5-F2 · P2 · open**。`architecture.md:1194-1196` 的 §C3 第 5 步只检查基线原因为 `model_unresolved`、`free_policy_hit=false`、候选原因为 `model_mapping_unproven`、`resolution_state=display_name` 且只有 `reasons` 一列不同。需求 `requirements.md:209-210`、`503-505` 允许改变的只有 `client=codex`、原始标签 `codex-auto-review`、没有 `ActualModel` 的调用。候选若把未知模型、非 Codex 事件或带 `actual_model` 的事件误判为同样的原因变化，比对会报 0 缺陷。关闭条件：放行谓词同时要求 `client == "codex"`、`raw_model == "codex-auto-review"`、`actual_model == ""`、`free_policy_hit == false`、基线 `reasons == "model_unresolved"`、候选 `reasons == "model_mapping_unproven"`、`resolution_state == "display_name"`、`resolution_evidence == "unverifiable"`、`unproven_detail == "no_interval"`，其余共享列全部相等；`TestPricingReconcileExportControls` 补负例。
- **CARP-ARCH-R5-F3 · P3 · open**。`architecture.md:750-753` 的时效行替换第四项前提只写「读事实成功」。当前目录不可辨认或没有目录时 `ReadPriceFreshnessFacts` 也返回 nil 错误，只判错误会把空输入误算成 `price_catalog_time_missing`。关闭条件：写明「读事实成功，且当前目录存在并可辨认」，否则保留发布时的行。
- **CARP-ARCH-R5-F4 · P3 · open**。四处表述精度：`architecture.md:545` 表第 1 行漏注 `priceHistory` 失败需要至少两行目录；`880` 把 `usage sessions` 与 `--no-scan` 并列，基线该命令没有这个标志；`882` 称「`usage sessions` 的调用页」，基线的调用明细在 `session show <id> --tokens` 与 `session --interactive` 的 tokens 视图；`1134` 引用的 `request_pricing.go` 行号在基线上偏移 4 行，实际为 `175-197`、`255-261`、`267-312`。关闭条件：逐处更正。

### 证据与未审范围

只读核对，基线文件经 `git show 782fbcbd:<path>` 读取，覆盖 `internal/usage` 的目录选择、计价、对账依据与价目更新，`internal/desktop` 与 `internal/scanruntime` 的发布与刷新，`cmd/agentdeck` 的 JSON 信封与金标，以及 `apps/macos` 的 `EmbeddedHelperRunner.swift` 与 `MenuBarSurfaceView.swift`。未运行产品、测试或文档脚本，未做原生构建，未读取真实状态。主控另行核对了 CARP-ARCH-R5-F1 的基线事实：两处金标 `data` 均为数组，`output.Envelope` 只有 `session_selection` 一个附加字段。

### 下一步指令

修复：codex-auto-review-pricing / architecture.md, tasks.md

## Round 6 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.0/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-pricing-arch-tasks-r6-01`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 xhigh，作者为 Claude Code。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，送审文档 blob `e17ee5b565637bb5b209794d840a02365ba79eb4`，产品代码基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`。四份冻结文档只作对齐依据。

### 逐项处置

- **CARP-ARCH-R5-F1 · P2 · closed**。各命令 `data` 形状不变，`price_catalog` 与 `identities` 放在 `output.Envelope` 顶层的可选字段，`price status` 保持 `data.freshness` 与 `data.model_identities`。`architecture.md:373`、`380-386`、`610-612`、`619-653`、`935`、`973` 与基线一致：五个命令的 `data` 形状与金标 `cmd/agentdeck/testdata/phase7/gui-json-contract.json` 吻合；写出与解包路径逐行吻合，包括 `output.Envelope`（`internal/output/output.go:15-17`）、`withSessionSelection`（`cmd/agentdeck/session_origin.go:178-190`）、`writeUsageEnvelope`（`cmd/agentdeck/main.go:4861-4905`）、`writePriceEnvelope`（`main.go:4907-4930`）与交互式 `usage stats` 不包装（`main.go:4239-4248`）。
- **CARP-ARCH-R5-F2 · P2 · closed**。`architecture.md:1253-1261` 已把第 5 步放行谓词收窄为九项同时成立且其余共享列两边全等。九个列名与取值和第 3 步列定义（`1197-1213`）、`requirements.md:202`、`209-210`、`503-505` 及 `ux/cli.md:225-240` 一致。`1229-1231` 补了三个越界负例，`1245-1246` 如实注明 2026-12-08 的基线探针用的是旧条件。
- **CARP-ARCH-R5-F3 · P3 · closed**。`ReadPriceFreshnessFacts` 在基线上不存在，是本专题新增的函数。`architecture.md:801-803`、`806-807`、`812` 已把第四项前提补全为「读事实成功，且事实表明当前目录存在并可辨认」，`855` 补了两个成功返回替身的降级断言。
- **CARP-ARCH-R5-F4 · P3 · closed**。至少两行目录的前提（`549`、`559`）、`usage sessions` 没有 `--no-scan`（`616-617`、`935`）、调用明细的实际入口（`937`）都已更正。`request_pricing.go` 行号的争议裁决为作者正确，Round 5 的「偏移 4 行」判断有误：基线上 `PriceInvocations` 为 `171-193`，`priceDetailed` 为 `251-257`，`visit` 为 `263-265`，`visitPage` 为 `267-312`。
- 此前已关闭的 CARP-ARCH-R1-F1 至 F6、R2-F1 至 F3、R3-F1、R3-F2 维持 closed。

### 🔴 新发现

- **CARP-ARCH-R6-F1 · P2 · open**。位置：`architecture.md:648-651`，联动 `952-961`。本轮新增的金标再生说明要求以 `UPDATE_AGENTDECK_GOLDEN=1` 运行 `TestIsolatedEndToEndFlow`（`cmd/agentdeck/e2e_test.go:346-357`）重新生成 `gui-json-contract.json`，但没有规定在该测试里固定 `commandNow`。基线上有两处确定的失效：
  1. `e2e_test.go:34-41` 只替换了 `runClientNow` 与 `desktopNow`，`commandNow` 是墙钟。`e2e_test.go:175`、`176`、`193` 的三条报告命令在 `price.update`（`204`）之前运行，命中内置目录（`internal/usage/model-prices.json:7` 的 `retrieved_at` 为 `2026-11-30T14:26:17Z`）。2026-12-30 之前生成的金标锁定 `"warnings": []`，过了 `2026-12-30T14:26:17Z` 三条命令都会追加 `price_catalog_stale`，`assertCommandContracts`（`e2e_test.go:698-707`）必然失败。
  2. 当天运行时，`e2e_test.go:204` 的 `price.update` 以墙钟写入确认时刻，随后 `e2e_test.go:235` 的 `desktop.snapshot` 经 `cmd/agentdeck/desktop.go:97` 使用硬编码的 `desktopNow = 2026-12-02T13:00:00Z`。依据时刻晚于当前时刻，`price_freshness` 行落入未来时刻警告，并被固化进金标，与同一测试 `271` 行 `doctor --full` 的结果矛盾。
  - 关闭条件：在金标再生一段及 `952-961` 的对应位置写明，`TestIsolatedEndToEndFlow` 须把 `commandNow` 一并固定为与 `desktopNow` 相同的 `2026-12-02T13:00:00Z`，在 `t.Cleanup` 中恢复，`runClientNow` 保持 `2026-07-14T00:00:00Z`，使 `price.update` 前的内置目录恒为 `current`，四条命令共用同一时刻。

### 证据与未审范围

只读核对，基线代码事实全部经 `git show 782fbcbd:<path>` 取得。未改动的章节沿用既往结论。没有运行产品、测试、原型测试或文档检查脚本，没有读取真实本机 AgentDeck 状态。

## Round 7 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.0/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-pricing-arch-tasks-r7-01`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 high，作者为 Claude Code。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，送审文档 blob `6109acd034d5eeb2714e0e4dd1316f302e1f54f2`，产品代码基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`。四份冻结文档只作对齐依据。

### 逐项处置

- **CARP-ARCH-R6-F1 · P2 · closed**。`architecture.md:107-115`、`135-136`、`658-664`、`978-979`、`1016-1060`、`1077-1079`、`1398` 闭合了端到端金标的时钟问题。
  - 各命令读哪个时钟的表（`1021-1027`）与基线一致，`965-975` 的接入设计足以让每一行成立：四次报告命令（`cmd/agentdeck/e2e_test.go:175`、`176`、`178`、`193`）、`price update`（`204`）、`price status`（`211`）与 `doctor --full`（`271`）读 `commandNow`，`desktop snapshot`（`235`）读 `desktopNow`。
  - 固定为 `2026-12-02T13:00:00Z` 后，`price update` 之前内置目录距 `retrieved_at`（`internal/usage/model-prices.json:9`，`2026-11-30T14:26:17Z`）不到两天，恒为 `current`；之后三条命令共用同一时刻，没有未来时刻警告。与测试内其余夹具时刻和断言没有冲突。
  - 固定时钟归 #6，#7、#9 沿用，#3、#4 的条件写法成立，没有任务依赖尚未引入的固定时钟。
  - 作者指出的上一轮两处引用偏差属实：`retrieved_at` 在第 9 行；`price update` 之前还有第 178 行的第二次 `usage stats`。
- 作者自查新增的三份固定在 `2026-08-13T10:00:00Z` 的产出（`architecture.md:1061-1071`）：生成方式、固定时刻与结论属实。`desktop/fixtures/v1/snapshot-complete.json` 与 `snapshot-empty-client.json` 由 `TestCanonicalFixturesAreReproducibleProducerOutput`（`internal/desktop/fixtures_test.go:23`、`31-65`）生成，`cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json` 由 `TestSnapshotPerformanceContractSyntheticCorpus`（`cmd/agentdeck/snapshot_performance_contract_test.go:34`、`327`、`1289-1305`）生成。把未来时刻警告固化进这三份夹具不与四份冻结文档冲突。但这处改动连带暴露了下面三项发现。
- 此前已关闭的发现维持 closed。

### 🔴 新发现

- **CARP-ARCH-R7-F1 · P2 · open**。位置：`architecture.md:758-770`、`1061-1071`。重新生成的两份 v1 夹具里，新增的 `price_freshness` 警告行按 `architecture.md:725` 带 `"action_kind": "update_prices"`。主线 `desktop/fixtures/v1/verify.swift:325-330` 独立定义了只有四项的 `HealthActionKind` 枚举，`341` 行用编译器合成的解码，没有 `DesktopWire.swift:1758-1765` 的未知值降级。按 `desktop/fixtures/v1/README.md:36-41` 运行 `swift desktop/fixtures/v1/verify.swift` 时会因未知值解码失败。设计只在 `768` 行要求更新 `DesktopWire.swift`。关闭条件：在这两处要求同步更新 `desktop/fixtures/v1/verify.swift`，并要求 #9 对五份 v1 夹具运行该校验通过。
- **CARP-ARCH-R7-F2 · P2 · open**。位置：`architecture.md:375-379`、`1061-1070`。`360-361` 为 `internal/usage/presentation.go:140-146` 的 `PresentationPricingItem` 新增 `mapped_identifiers`（没有映射时为空数组）与 `unpriced_reasons`。`synthetic-snapshot.json` 含 `.data.usage.presentation.scopes[].pricing.items[]`，`TestSnapshotPerformanceContractSyntheticCorpus`（`cmd/agentdeck/snapshot_performance_contract_test.go:356-360`）保留这部分并逐字节比对。任务 #4 修改该结构时这条测试必然失败，需要重新生成该金标。需更新金标的列表漏了它，`1061-1070` 也只写由 #9 重新生成。关闭条件：在 `375-379` 补入该金标及生成方式，在 `1061-1070` 写明 #4 同样重新生成这三份产出，并说明 #9 是否已合入时的差别。
- **CARP-ARCH-R7-F3 · P3 · open**。位置：`architecture.md:1068-1070`。只概括为「健康汇总的警告数加一」。实际上三份产出的 `problems` 与 `warnings` 都加一；`synthetic-snapshot.json` 在主线上是 `healthy`，新增警告行后变为 `degraded`、`healthy: false`，性能合同测试只断言 `!partial` 与警告切片为空，不受影响。关闭条件：写准三份产出健康汇总的变化。

### 证据与未审范围

只读核对本轮全部改动区段，基线代码事实经 `git show 782fbcbd:<path>` 取得，覆盖 `cmd/agentdeck/e2e_test.go`、`desktop.go`、`main.go`、`contract_test.go`、`snapshot_performance_contract_test.go`，`internal/usage` 的目录、更新与报告代码，`internal/doctor/doctor.go`，`internal/desktop/desktop.go`、`fixtures_test.go`，`desktop/fixtures/v1/README.md`、`verify.swift` 与五份夹具。未改动的章节沿用既有结论。没有运行产品、测试或检查脚本，没有读取真实本机状态。

## Round 8 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.2/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-pricing-design-review-r8`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 medium。本轮修订作者是 Claude Code 的 Claude Opus 5.5。送审文档 blob `6d10b6b5d217600ed14e0c6370500dec7280d06b`，源码核对以主线 `782fbcbd` 为基线。

### 上一轮发现的处置

- **CARP-ARCH-R7-F1 · P2 · closed**。`architecture.md:807-819`、`1123-1125`、`1466`、`1529` 把 `desktop/fixtures/v1/verify.swift` 纳入任务 #9：`HealthActionKind` 新增 `update_prices`，保持严格解码，并对五份 v1 夹具运行校验。
- **CARP-ARCH-R7-F2 · P2 · closed**。`architecture.md:387-406`、`1110-1116`、`1461` 把性能快照金标纳入任务 #4，再生命令与 9、6、9 个计价项数和基线一致。
- **CARP-ARCH-R7-F3 · P3 · closed**。`architecture.md:1112-1121` 的三份产出健康汇总变化与基线实际值一致。

### 受影响产物清点的核对

评审独立检索了基线的 Go 与 Swift 源码、测试、金标、夹具与脚本。清点的第 1 至 3 行、第 5 至 15 行属实且已落到任务；11 类不受影响的结论都成立。`commandNow` 固定为 `2026-12-02T13:00:00Z` 并由任务 #6 拥有，与任务矩阵一致。

### 🔴 新发现

- **CAP-ARCH-R8-F1 · P2 · open**。位置：`architecture.md:1458`，清点第 4 行。基线 `cmd/agentdeck/usage_stats_text_test.go` 的证据：
  1. 测试名误指。文档把第 `444`、`474` 行的统计归给 `TestUsageStatsTopFlagDoesNotAffectTrendOrClients`，它只断言 `CLIENTS` 与 `TREND`。这两行分别属于 `TestUsageStatsTopFlagOmittedKeepsSharedTopNDefaults`（`437` 起）与 `TestUsageStatsTopFlagPositiveOverridesAllListedCaps`（`460` 起）。
  2. 遗漏 `TestUsageStatsTopFlagExplicitZeroRestoresFullText`（`501` 起，第 `515` 行按全文统计 `unpriced-` 为 13）。新增 `UNPRICED` 行后计数变化，必然失败。
  3. 遗漏 `TestUsageStatsUnpricedModelsAreCappedOnlyInText` 第 `235` 行的全文断言。新行若不截断会出现 `unpriced-12`，该断言失败。
  4. `usage_stats_layout.go:371-401` 的 `responsiveCoverageLines` 有两个分支，上述四条测试走合成夹具分支。两个分支的行为要结合下面的产品决定写明。
  关闭条件：更正第 4 行，列全四条测试的名称与行号，并按产品决定写明第 `235` 行的处理。

### 待产品决定

`ux/cli.md:707`、`716` 规定在覆盖区块末尾输出一行 `UNPRICED`，但没有规定未计价模型很多时是否截断、是否受 `--top` 影响，以及在 `usage stats` 的合成夹具分支上如何与已有的 `UNPRICED MODELS` 并存。`docs/specs/cli-design.md` 只规定 `--top` 作用于共享 top-N 列表，推不出答案。评审判定这是会阻碍任务 #3 实现与验收的真实缺口，已交用户决定。

### 证据与未审范围

用 `git show`、`git grep` 与 `jq` 在基线上核对。没有运行测试、构建或产品。

## Round 9 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.6/10

Verdict: PASS

Completion gate: NOT_VERIFIED

请求 `v0100-pricing-design-review-r9`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 high，作者为 Claude Code 的 Claude Opus 5.5。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，产品代码基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`，评审开始与结束时候选 blob 相同。范围限定为第 8 轮发现、用户关于 `UNPRICED` 行不截断的决定、主控定的三条默认、本轮新增段落与原型两个文件。 文档 blob `d59cb4aa3cb621979e1980c10fc65d2940df542b`。

- **CAP-ARCH-R8-F1 · P2 · closed**。§D 第 4 行更正了测试名的归属，列全四条按全文统计未计价模型的测试及行号，写明 `TestUsageStatsTopFlagDoesNotAffectTrendOrClients` 不受影响，并按产品决定把第 235 行的断言拆成「列表不含第 12 项」与「新 `UNPRICED` 行含第 12 项」。评审对照基线逐条核对了第五项 `TestModelsDevCLIUsesSingleFormattedCost` 与第六项 `TestUsageStatsBalancedBaselinesAtFixtureWidths`，两者存在且确实受影响；检索其余渲染 `usage stats` 与 `usage summary` 的测试，没有发现遗漏。
- 用户决定与三条默认在 A3、§D 第 4 行与 `ux/cli.md`、`tasks.md`、原型之间一致：空列表不输出 `UNPRICED` 行；`usage summary` 没有 `Summary.Pricing` 的合成分支保持主线现状；`--top` 的帮助文本由任务 #3 改写。
- 本轮同时修正的 §B6 与 §D 其余 13 处函数名和行号引用，对照基线全部吻合。

没有新发现。评审指出一处不影响契约的笔误：第 127 行的修订摘要把编号写成 `CARP-ARCH-R8-F1`，随任务矩阵的修订一并更正。门禁待任务矩阵通过后与整套设计文档一并登记。

## Round 10 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.6/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-pricing-design-review-r10`。Antigravity 在独立冷上下文只读差异复评，实际模型 Gemini 4 Neon，thought level 为 high，作者为 Claude Code 的 Claude Opus 5.5。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，评审开始与结束时候选 blob 相同。 文档 blob `8114fcd0ad04326ca7bbf13c004c56b198d72d17`。相对第 9 轮通过的 `d59cb4aa3cb621979e1980c10fc65d2940df542b`，差异只有第 127 行把编号 `CARP-ARCH-R8-F1` 更正为 `CAP-ARCH-R8-F1`，评审用差异核对确认没有其他改动。没有新发现，其余章节沿用第 9 轮结论。
