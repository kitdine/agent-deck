---
status: historical
retired: 2026-12-16
created: 2026-12-08
updated: 2026-12-11
---

# 架构：模型身份层与价目表时效

本文是契约草案，依据 [requirements.md](requirements.md)，为 [ux/cli.md](ux/cli.md)、
[ux/menubar.md](ux/menubar.md) 和 [ux/widget.md](ux/widget.md) 请求的每个字段给出供给方式或拒绝理由。

- 代码位置以工作区 HEAD `3f5530da` 为准。主线已前进到 `782fbcbd`（合入 PR122），实现与验证以它为基准；
  逐项对照见下文「主线 782fbcbd 的兼容」。
- 两个成员没有共享代码路径，可以独立实现、独立验收。

本稿回应需求评审 Round 1 的 CARP-R1-F2 至 F4、Round 2 的 CARP-R2-F1 至 F6、Round 3 的 CARP-R3-F1 至 F3
（连同 CARP-R2-F2、CARP-R2-F4），以及三份界面框架评审 Round 1 请求的供数：

- 生产身份表不含任何已证实区间；
- 撤销上一稿「额度样本会因映射改变」的说法，因为生产数据没有任何金额变化；
- 时效依据改为按内容摘要记录的在线确认；
- 补齐 B1 健康页的 doctor 检查、词表和读取时重判；
- 身份、路由覆盖、费率与免费政策分层判断，单笔响应事实不生成区间；
- 免费识别看原始日志标签或活动标记，不看 `ActualModel` 覆盖后的模型（A2）；
- 区间按「端点 + 凭据渠道」两部分的可证路由命中，不命中时用 `unproven_detail` 细分（A1、A2）；
- `usage stats` 与 `usage summary` 共用 `mapped_models`、`unpriced_models`；菜单栏与 Widget 的映射带适用范围，
  Widget 投影按标识分组、每个目标一项（A3）；
- 健康行的判定与文案只有一份规则，读取与重建一致；时刻异常时也写明最近一次失败（B4）。

本稿另回应架构评审 Round 1 的 CARP-ARCH-R1-F1 至 F6、任务矩阵评审的 CARP-TASKS-R1-F1 至 F3，以及界面复评的 CARP-CLI-R2-F1、
CARP-WG-R2-F1。各项都已对照工作区 HEAD 的现有实现核对：

- 时效判定按 `usage` ← `doctor` ← `desktop` 单向分层：`usage` 只给纯事实与判定函数，`doctor` 生成检查行，桌面读取复用 `doctor`
  的同一函数，不形成导入环（B4）；
- 可证路由的端点与凭据各自取证，凭据只认与该响应绑定、明写的渠道事实，由路由推定的个人订阅与 `ChatGPT` 标记都不算；诊断与明细
  为身份候选取同一条路由（A2）；
- 身份表摘要进入两类缓存实际比较的 `CompiledPricingVersion()`（A5）；
- `price update` 提交后（revision 改变），同一当地日读取已发布快照时从只读核心库重投影时效行，下一次正常刷新再发布从数据库
  判定的行（B4）；
- 在线确认按当前内容摘要选取，内置快照的原始字节经文件导入后仍沿用内置确认（B1、B2）；
- 三端共用「映射组」投影：组内已计价、目标缺价、其余三分计数，按真实起点排序，「其余调用」的原因只取没经映射的调用；
  架构夹具 A3-SPLIT 断言三端一致（A3）；单笔响应事实缺价时写出已证目标（A2、A3）；
- 原生验收宿主：菜单栏与 WidgetKit 各自的隔离入口、夹具如何进入隔离 App Group、怎样证明系统真的渲染了（C 节）。

本稿还按主控的证据对齐请求 `v0100-pricing-evidence-alignment-01` 修订三处：

- requirements.md「可证路由」已同步为同一条凭据规则；Codex 现有来源为何证明不了凭据，经上游结构核对（A2）；
- 原生验收改用限定夹具的验收时钟，生成端与消费端都在夹具时刻渲染，不平移数据、不改系统时间（C2）；
- 对照主线 `782fbcbd`（PR122）写明接口兼容与验证基准（「主线 782fbcbd 的兼容」）。

随后按当地日边界请求 `v0100-pricing-day-boundary-01` 澄清读取语义：同一当地日内只凭注入时钟越过阈值时，读取只做行级重判；
跨日的旧快照失效，经当日引导构建与正常刷新得到与重建相同的结果；两个跨阈值用例写明 UTC 时区（B4、C2）。

本轮按联合修复请求 `v0100-pricing-joined-repair-02` 回应架构复评 Round 2 的 CARP-ARCH-R1-F4、CARP-ARCH-R2-F1 至 F3：

- `cmd/agentdeck` 只有一个进程时钟 `commandNow`。它经 `price` 命令、`usage` 报告窗口、`doctor` 与桌面健康重建到达各自的服务，
  并用不同于墙钟的时刻断言；两条快照命令都带 `--format json`（B6、C2）。
- 时效事实不经计价用的目录行读取（B2）。上一稿为当前目录时刻无法解析新增的出口已在下一轮撤销，见下文。
- 从提交到桌面可见的回归从 `UpdateModelsDev` 进入，用替身 HTTP 分别给出相同字节与失败；降级用例只在身份与 revision 核对
  通过之后注入时效读取错误（B4）。
- 注册检查分为注册前与注册后两种模式；历史副本对账写明副本身份（C2、C3）。

本轮按兼容修复请求 `v0100-pricing-compat-repair-03` 回应架构复评 Round 3 的 CARP-ARCH-R2-F2、CARP-ARCH-R3-F1、F2，不扩张公共契约：

- 撤销上一稿的 `catalog_error` 成功信封、`price_catalog_invalid` 检查与 full 模式省略诊断。费率是否可用、当前内容是否可辨认、
  年龄依据是否存在分开判断，分成四种情形；费率目录真损坏时保持基线的出口与严重性，时效只在当前内容可辨认时经 `doctor` 与
  健康页给出。「费率可用而没有年龄依据」在基线中没有正常入口，按真实矛盾写明证据（B2、B3、B4）。
- 验收时钟：#5 只验收成员 A 用到的三条命令，#8 在 #7、#9 之后验收 B6 验证表的各组命令（B6、C2）。
- 历史副本对账只计主控指定的两个来源目录中的 2,226 个文件；按显式 UTC 范围与固定分组比较同一组事件的业务字段，不比较
  `range.to` 或整个 JSON（C3）。

本轮按 `v0100-pricing-confirmed-semantics-01` 落实用户 2026-12-08 的两项产品决定（版本 assemble 留存
`a74359cf-da48-5f6b-ad23-4cd48592a38d`），并回应独立复评 R4 的未关闭项：

- CLI：「保留现有报错（推荐）。调整两项原生验收和截图，用单元测试覆盖单独的"时效未知"文案。」目录损坏时 `price status` 的文本与
  JSON 都保持基线的真实错误与退出码 1，「时效未知」的成功画面只作纯函数与渲染器的单元样板（B2、B3）。
- 桌面：「沿用现有桌面恢复（推荐）。已有快照可显示上次金额并标记过期；冷启动按现有错误处理。新增时效提示按实际能取得的数据验收。」
  v1 与 App 使用的 v2 分别写明，已有发布、没有发布与后续刷新失败各有可断言的状态（B4「目录损坏时的桌面」）。
- 当前目录的辨认要求它至少有一行能联接的模型价格，与基线联接一致；孤立目录不能取代基线可选的目录。费率或别名 JSON 损坏不归为
  时刻缺失（B2）。
- 历史副本对账先证明两边是同一个逐事件键集合，再按基线分类比较业务字段；证据入口复用 `PriceInvocations`（C3，CARP-ARCH-R3-F2）。
- B6 的验收分工：#5 三条命令，#8 在 #7、#9 之后执行五组共六条命令，含 v1 与 v2 各一条（B6）。

本轮按 `v0100-pricing-data-acceptance-repair-04` 回应架构复评 Round 4 的 CARP-ARCH-R2-F2、CARP-ARCH-R3-F2 与任务矩阵复评
Round 4 的 CARP-TASKS-R3-F1。各项先在主线 `782fbcbd` 上核对反例，再改写：

- 激活时刻缺失、为空串或为零值时，按主线回退到该目录的 `imported_at`；非空却无法解析才算损坏。孤立目录的时刻损坏只让经
  `priceHistory` 左联接的入口报错，计价读取照常按另一份目录成功。各类损坏按入口逐项列出（B2「按入口核对」）。
- 已有发布的读取先过身份、校验和、版本与当地日检查，才可能复用旧发布 ID 与金额；时效行的替换另有四项前提，并给出旧发布没有这一行、
  事实读取失败两个对照。冷启动读取返回 `TodayPresentation` 的原错，只有完整构建才加 `prepare desktop usage and pricing` 包装，
  两类错误各有实际命令（B4）。
- B1 的两个键写在 `activateModelsDevCatalog` 返回之后，避开它对 serving revision 的保存与恢复（B1）。
- 历史副本对账改为公共导出文件加版本适配：逐列写明来源，候选专有列待 #5 实现；基线一侧已在 `782fbcbd` 的干净副本上用合成数据
  定向编译并运行（C3）。窗口取自已入库事件，计算时刻显式给出，不随本机时钟或成员 B 是否合入变化。
- #8 的成员 B 验收用自己的合成来源与隔离的更新入口，五组命令的时钟逐组写明（B4、B6）。

本轮按 `v0100-pricing-arch-tasks-repair-05` 回应架构复评 Round 5 的 CARP-ARCH-R5-F1 至 F4 与任务矩阵复评 Round 5 的
CARP-TASKS-R5-F1 至 F3，各项先用 `git show 782fbcbd:<path>` 核对：

- 三个费用报告的 `price_catalog` 与 `price list` 的 `identities` 放在 `output.Envelope` 的顶层可选字段，与 `session_selection`
  同一方式，各命令 `data` 的形状不变；逐命令位置、写出路径与金标见 B3「JSON 位置」，ux/cli.md 同步改一句（主控裁定，R5-F1）。
- 历史对账第 5 步的放行谓词收窄为九项条件同时成立、其余共享列相等，合成对照补三个越界负例（C3，R5-F2）。
- 时效行替换的第四项前提改为读事实成功，且当前目录存在并可辨认（B4，R5-F3）。
- 「按入口核对」第 1 行注明至少两行目录；`--no-scan` 只属于 `usage summary` 与 `usage stats`；调用明细的入口是
  `session show <id> --tokens` 与交互式会话查看器的 TOKENS 区（R5-F4）。C3 引用的 `request_pricing.go` 行号按主线核对无误，不改。

本轮按 `v0100-pricing-arch-tasks-repair-07` 回应架构复评 Round 6 的 CARP-ARCH-R6-F1 与任务矩阵复评 Round 6 的
CARP-TASKS-R6-F1、F2，两条时钟链路先在主线 `782fbcbd` 上核对：

- 端到端金标测试 `TestIsolatedEndToEndFlow` 把 `commandNow` 与 `desktopNow` 固定为同一时刻 2026-12-02T13:00:00Z，`runClientNow`
  不变；由 #6 加入，之后重新生成这份金标的任务沿用。金标只记结构，#6、#7、#9 在这个测试里另断言时效的值（B3「JSON 位置」、
  B6「端到端金标的时钟」）。
- 以 2026-08-13T10:00:00Z 生成的桌面 v1 夹具与快照性能金标同样会多出 `price_freshness` 行。这个时刻早于内置快照的获取时刻，
  按 B2 为 `time_in_future`，由 #9 重新生成（B6）。

本轮按 `v0100-pricing-arch-tasks-repair-08` 回应架构复评 Round 7 的 CARP-ARCH-R7-F1 至 F3，并按主控要求对受影响的产物做一次
穷尽清点。各项先在主线 `782fbcbd` 上核对：

- 独立校验器 `desktop/fixtures/v1/verify.swift` 自带一份 `HealthActionKind`，以合成解码严格拒绝未知值。#9 在其中加入 `update_prices`
  并保持严格解码，再按 README 对五份 v1 夹具运行，结果须通过（B4「词表与白名单」、B6，R7-F1）。
- #4 新增的 `mapped_identifiers` 会进入两份 v1 生成夹具与快照性能金标，这三份由 #4 重新生成。#9 是否已合入，只决定其中的健康部分
  有没有时效行（A3、B6，R7-F2）。
- 三份固定时刻产出的健康汇总，按主线逐项写准（B6，R7-F3）。
- 新增「D. 受影响产物清点」一节。它逐项列出本设计改动的对外数据形状、会随之失效的产物、更新方式与负责任务，并写明检索过但不受
  影响的类别及依据。清点另外找出三组会失效的既有测试，以及两处另存的字段或取值清单，都已归入 #3、#7、#9。

本轮按 `v0100-pricing-design-repair-09` 回应架构复评 Round 8 的 CAP-ARCH-R8-F1，并落实用户 2026-12-09 的决定：新增的
`UNPRICED` 行不截断（ux/cli.md 同步增补一条）。各项先在主线 `782fbcbd` 上核对：

- D 节第 4 行改正测试名，列全按全文统计 `unpriced-` 的四条测试与各自断言的改法；另补两处会随新行失效的断言：
  `TestModelsDevCLIUsesSingleFormattedCost` 的统计文本输入，以及 `TestUsageStatsBalancedBaselinesAtFixtureWidths` 的哈希基线（R8-F1）。
- 对 D 节全部「测试名＋行号」与「行号所在位置」的引用逐条核对归属，改正第 1、2、10 行和「检索过、确认不受影响的类别」表中的
  几处，B6 中的同类引用一并改正；检索词补上全文计数与版面判断用到的词。
- 主控按「沿用主线既有行为」定下三项默认（ux/cli.md 同一条增补）：`unpriced_models` 为空时不输出新的 `UNPRICED` 行，原型
  `mappingSummaryLines` 随之修正并补断言，全部标本文本不变；`usage summary` 没有 `Pricing` 的合成分支保持主线现状；`--top` 的帮助
  文本由 #3 改为只指 `UNPRICED MODELS` 列表（A3「两个报告的文本」、D 节第 4 行）。

### 主线 782fbcbd 的兼容

工作区 HEAD 与主线之间，本文引用的文件有以下差异。前三项在原基线 `e3648492` 之前已合入主线，后两项来自 PR122：

| 位置 | 主线现状 | 对本设计的影响 |
| --- | --- | --- |
| `catalog_pricing.go`、`request_pricing.go` | Antigravity 计价分支 | 引用的行号段语义不变 |
| `internal/desktop/serving_cache.go` | 发布文档另有 `content_version`（`servingContentVersion`），读取时一并比较；下文引用的行号在主线上后移 5 行 | A5 的失效仍走 `CompiledPricingVersion()`。升级后的首次读取已因版本串加入身份表摘要而失效，不必另升 `servingContentVersion` |
| `internal/doctor/doctor.go` 的位置 | 下文引用的行号在主线上后移 6 行：`usage.New` 在 589，`prices` 检查与非 full 返回在 625-637 | 无语义影响 |
| `PriceDiagnostics`（主线 `usage.go:2705`） | 返回值增加 `modelNotRecorded`：没有模型名的事件先计数并跳过（2739-2742），不计入未计价模型；取路由的条件在 2746-2754。doctor 在 full 模式下另报 `model_not_recorded`（`ok`，只报次数） | A2 的身份候选判断放在这次跳过之后。身份表标签都非空，空模型名永远不是身份候选，所以 `modelNotRecorded` 的计数不变 |
| 空模型名的显示 | CLI 写 `(no model)`（`modelNotRecordedText`，用于 `usage summary` 模型行与 `usage stats` 的 `UNPRICED MODELS`）；菜单栏未计价名单与 Widget 首个未计价标识经 `UnpricedIdentifierName.shown` 写「Usage without a model name」；健康词表 `names` 已有 `model_not_recorded` | 新增的文本与原生呈现在显示观测名时沿用这套替代文字（A3）；词表只追加 B4 的值 |

验证基准：任务 #1 至 #9 在 `782fbcbd` 或更新的主线上实现，PR122 新增或改动的定向测试保持通过：

- Go：`TestPriceDiagnosticsValidatesLiteLLMProvenanceAndCountsDistinctModels`、
  `TestFullCheckReportsUsageWithoutAModelNameApartFromUnpricedModels`、`TestUsageSummaryTextNamesUsageWithoutAModel`、
  `TestUsageStatsNamesUnpricedUsageWithoutAModel`、`TestBundledCatalogCarriesEveryUserSpecifiedAlias`、`TestModelsDevBillingRates`；
- Swift：`testUnpricedIdentifierWithoutAModelIsShownInWords`。

内置目录版本为 `bundled-models-dev-g741613dd8745`。`gui-json-contract.json` 与 `health-vocabulary.json` 以主线版本为底更新；
`gui-json-contract.json` 在固定时钟下重新生成（B6「端到端金标的时钟」）。会随本设计失效的金标、夹具、校验器与既有测试，完整
清单见「D. 受影响产物清点」。

## A. 模型身份层

### A1 身份表

新增内置文件 `internal/usage/model-identities.json`，随二进制编译，离线可用。它不从网络更新，不被
`price update` 覆盖，也不接受用户导入。

生产内容：

```json
{
  "schema_version": 1,
  "sha256": "<规范化内容摘要，同 price-rules-v2 的规则>",
  "entries": [
    {
      "id": "openai.codex.auto-review",
      "client": "codex",
      "label": "codex-auto-review",
      "state": "display_name",
      "note": "Server-routed Auto-review slug; the client log records only the slug, and the rollout persists no server-reported model.",
      "sources": [
        {"url": "https://github.com/openai/codex/commit/65cc12d72e25723aece48edd6ff93dd288b6c042", "revision": "65cc12d72e25723aece48edd6ff93dd288b6c042", "verified_on": "2026-12-08", "kind": "upstream_code"}
      ],
      "public_statements": [
        {"publisher": "OpenAI", "url": "https://openai.com/safety-alignment/auto-review/", "published_on": "2026-04-30", "verified_on": "2026-12-08",
         "quote": "Auto-review uses GPT-5.4 Thinking (low reasoning)."},
        {"publisher": "OpenAI", "url": "https://x.com/OpenAI/status/2082878180478910571", "published_on": "2026-07-30", "verified_on": "2026-12-08",
         "quote": "We’re also upgrading Auto-review in the ChatGPT app and Codex CLI from GPT-5.4 to GPT-5.6 Luna."}
      ],
      "intervals": []
    }
  ]
}
```

已证实区间的结构（生产为空，只在夹具中出现，见 F-PRICING-1 与 F-PRICING-3）：

```json
{
  "id": "fixture.acme-route-alias.gpt-5.4",
  "evidence_class": "scoped_vendor_identity",
  "resolves_to": "gpt-5.4",
  "provider": "openai",
  "from": "2026-08-12T00:00:00Z",
  "to": "2026-08-18T06:00:00Z",
  "scope": {"endpoint": "official", "include_channels": ["api_key"]},
  "sources": [
    {"url": "https://example.invalid/fixture-vendor-statement", "revision": "fixture", "verified_on": "2026-08-18", "kind": "vendor_dated",
     "quote": "<厂商原文：写明标签或路由、执行模型、适用范围与生效区间>"}
  ]
}
```

加载规则（加载器在构建期测试中校验，任何违反都让测试失败）：

- `state` 取 `display_name` 或 `experimental`。`priced` 与 `unknown` 是计算出的状态，不进入表；
  `confirmed_alias` 是 `display_name` 条目在某个区间内的解析结果。
- `intervals[].evidence_class` 只允许 `scoped_vendor_identity`。区间左闭右开，起止都是带时区的 instant。
  同一条目的区间不能重叠。
- 每个区间至少有一个 `kind` 为 `vendor_dated` 的来源，并带 `quote`。上游代码、发布记录只能作为辅助来源，
  不能单独支撑区间。
- `public_statements` 只是可审计的背景资料，不参与解析。加载器不允许从中派生区间。
- `resolves_to` 是身份，不是费率。目标在当前目录中没有价格时，身份仍算已证实，计价结果为 `model_unresolved`
  （已证身份但缺费率，requirements R1），不报错，以免目录刷新让加载失败；`price status` 报告这类区间的计数（A4）。
- `scope` 必填。`scope.endpoint` 只能是 `official`；`scope.include_channels` 非空，只列区间记录写明适用的凭据渠道，
  取凭据渠道值 `api_key`、`personal_subscription`、`enterprise_usd`（与 `catalogSubscription` 同一词表，但命中只看调用级凭据证据，
  见 A2）。不允许 `third_party` 与 `unknown`，也不提供排除式写法：第三方与自定义网关由网关解释标签（E7），渠道与端点都必须是
  这笔调用可证的属性（A2「可证路由」）。
- 显示与输出按固定次序列渠道：`api_key`、`personal_subscription`、`enterprise_usd`，与文件中的次序无关。
- 运行时只接受内置表；测试通过注入加载夹具表（F-PRICING-1），生产代码路径不读取测试目录。原生验收用的夹具表只经带构建标签
  `pricingacceptance` 的验收入口加载（C 节），默认构建不包含该入口。当前生效的表（内置或注入）的摘要进入
  `CompiledPricingVersion()`（A5）。
- 现有 `price-rules-v2.json` 的 `alias_to` 仍是「找到模型之后再换费率模型」的机制，本专题不改它。
  它要求源模型已在目录中、不能有终点、禁止以公告为依据（`price_rules.go:288-306`），因此不能承载身份。

**为什么不扩展 `price-rules-v2.json`：** 规则集的摘要参与官方规则集的导入与回放（`price override --file`），
身份是「日志名代表什么模型」，属于另一类事实。混在一起会让 `alias_to` 有两种语义，而且导入的规则集
可能携带身份条目、扩大用户覆盖面。

### A2 解析顺序与计价

修改 `invocationRules.evaluateCatalog`（`internal/usage/catalog_pricing.go:347` 起）：在确定 `modelID`
之后、查询目录之前插入解析步骤。Antigravity 分支不变。

```text
modelID = evidence.ActualModel ?: event.Model                 （现有逻辑；ActualModel 即 response_fact，只作用于这一笔）
guardianLabel = evidence.Activity == "guardian_approval" || event.Model == "codex-auto-review"
                                                               （改动：原为 modelID == "codex-auto-review"）
Guardian 免费规则判断，标签条件改用 guardianLabel                 （现有 383-401 行，其余条件与位置不变；适用即返回 $0）
model, overrides = models.model(modelID, at)                   （现有逻辑；命中即 client_named_model 或 response_fact）
if evidence.ActualModel != "" && evidence.ActualModel != event.Model:
    resolution = response_fact(event.Model → evidence.ActualModel)        （改动：响应事实也写解析结果）
    out.PricedModel = evidence.ActualModel
    if model.id == "": resolution.rateMissing = true; out.Reasons = [model_unresolved]; return   （已证目标但缺费率）
else if model.id == "" && 身份表中有 client、label 都匹配 modelID 的条目:
    route = provableRoute(attribution, evidence)               （endpoint、channel、attribution，见下）
    resolution = identities.resolve(entry, at, route)
    switch resolution.state:
    case confirmed_alias:     （时刻在区间内、route.endpoint == scope.endpoint、route.channel ∈ scope.include_channels）
        model, overrides = models.model(resolution.resolvedModel, at)
        out.PricedModel = resolution.resolvedModel
        if model.id == "": resolution.rateMissing = true; out.Reasons = [model_unresolved]; return   （已证身份但缺费率）
    case display_name:        （unproven_detail：no_interval、outside_interval、route_not_covered）
        out.Reasons = [model_mapping_unproven]; return
    case experimental:   out.Reasons = [model_experimental]; return
```

- **四层顺序：** 免费政策 → 身份 → 费率（requirements R1）。三种计价预期各有一条路径：免费返回 $0；
  已证身份且有费率走完整计价；已证身份但缺费率返回 `model_unresolved`。
- **逐响应事实只作用于这一笔：** `ActualModel` 有值时直接按它查目录，不查身份表；它不写入身份表，也不改变同一标签
  其他响应的解析。目标在调用时刻没有费率时，与已证身份一样写 `rate_missing` 与 `model_unresolved`，`PricedModel` 写目标，
  CLI 明细与汇总据此说出已证目标缺价，不写成未知模型（A3，CARP-CLI-R2-F1）。Codex 解析器目前不填 `ActualModel`（E8、E9），
  这是为日后的 `response_fact` 留的入口，本专题不改解析器。
- **目录优先：** 标签本身有目录价时不查身份表。
- **免费规则在前，看原始标签：** 位置不变；标签条件由 `modelID == "codex-auto-review"` 改为看 `event.Model`，
  活动标记条件不变。Codex 解析器不填 `ActualModel`，生产中两者相同，2026-10-06 之后订阅或未知路由调用的 $0 结果和额度排除
  与现在相同（R3）。日后有 `response_fact` 时，原始标签为 `codex-auto-review` 的订阅调用仍按免费计；免费结果的 `PricedModel`
  沿用现有写法（`modelID`）。由 F-PRICING-1 单元级的免费与响应事实交叉用例断言。
- **可证路由（CARP-ARCH-R1-F2）：** `provableRoute` 只读现有证据，不新增持久字段。端点与凭据分别取证，各自独立成立：
  - `endpoint`：路由归因 `provider == "official"` 且 `quality == "exact"` 时为 `official`；`validThirdPartyRoute`
    （`request_pricing.go:370`）成立时为 `third_party`；其他情况为空（不可证）。
  - `channel`：调用级凭据证据，只取与这笔响应绑定、请求事实里明写的 `evidence.Channel`（`api_key`、`personal_subscription`、
    `enterprise_usd`），没有时为空。例如 Antigravity 的原生渠道只在事实按 `planner_response` 绑定到该响应时才带出
    （`request_pricing.go:50-65`）。`catalogSubscription`（`catalog_pricing.go:538`）在 `Channel` 为空时，会凭 `ChatGPT` 标记或单凭
    `official/exact` 路由推定 `personal_subscription`；这是计费推定，不进入 `channel`。`ChatGPT` 标记由解析器把
    `auth_mode == "chatgpt"` 与「`requires_openai_auth` 且 provider 为官方」合并而成（`request_facts.go:98-107`），后者不能证明
    这笔调用实际用的凭据，所以整个标记都不算。
  - `attribution`：路由归因质量，原样输出，供 CLI 说明端点为何不可证。

  与需求的关系：requirements.md「可证路由」已改为同一条规则，计费渠道（含推定）与凭据证据分开写明。夹具中凭据为 API key 或
  个人订阅的调用（F-PRICING-1、F-PRICING-3、A3-SPLIT）都按明写的 `pricing.channel` 构造，已通过评审的正负例期望不变。

  命中要求时刻、端点、凭据三者同时成立。时刻在某个区间内但端点或凭据不成立时，`unproven_detail` 为 `route_not_covered`，
  并带上该区间的 `rule_id`、`scope` 与来源；时刻不在任何区间内为 `outside_interval`；条目没有区间为 `no_interval`。
- **计费不变：** `catalogSubscription`、BILLING PATH、PLAN STATUS、额度资格与 Guardian 免费判断仍用现有的计费渠道（含推定）。
  身份层只是不把推定当凭据：同一笔调用可以 `route.channel` 为空，而 BILLING PATH 仍写个人订阅
  （ux/cli.md `invocation-official-no-credential`）。
- **现有来源为何证明不了凭据：** Codex 解析器只写 `ChatGPT` 标记与 Guardian 活动（`request_facts.go:109-125`），从不写
  `Channel`。按上游结构核对（requirements.md E11），现在能读到的 Codex 记录里也没有可以改写成 `Channel` 的绑定事实：
  - `thread_settings` 是线程级设置快照，`ThreadSettingsSnapshot` 中没有 `auth_mode`、`requires_openai_auth` 或其他凭据字段；
  - `session_meta` 的 `creator_account_id` 是创建线程时的 ChatGPT 账户，恢复时不更新；
  - `token_count` 的 `rate_limits` 来自会话保存的最近一次额度快照（`send_token_count_event`），不是产生这次用量的响应。

  所以已入库的 Codex 调用凭据都为未知，不会命中区间；生产身份表没有区间，这不改变任何结果。本专题不改解析器，也不为此另立前置
  任务：哪天解析器能从某个来源写出绑定到单次响应的 `Channel`，`provableRoute` 按同一规则计入。原生验收用带构建标签的夹具字段写明
  凭据（C 节），不改变默认构建的解析。
- **诊断与明细取同一条路由：** `PriceDiagnostics`（`usage.go:2704`）目前只为 `codex-auto-review`、非标准执行档或
  Guardian 活动调用 `priceForEvent` 取路由（`usage.go:2738-2745`），其余事件传空路由。标准执行档的 `acme-route-alias`
  因此在诊断中端点为空、落入未计价，在明细中却能命中区间。改为：事件是身份候选（身份表中有 client、label 都匹配
  `event.Model` 的条目）时同样取路由。`catalogCoverage` 与明细由此得到相同的 endpoint 与 channel，再调用同一个解析函数。
  主线 PR122 在这段之前先跳过没有模型名的事件并计入 `modelNotRecorded`（主线 `usage.go:2739-2742`），取路由条件在 2746-2754；
  身份候选判断加在跳过之后，函数签名与 `modelNotRecorded` 的含义都不变。
- 映射后的计价走现有的完整路径：上下文分档、执行档、订阅长上下文豁免、速度倍率、组件来源，
  `selection.model` 与 `subscription.model` 都使用目标模型 ID。
- 新增原因码放在 `request_pricing.go` 的常量区：`reasonMappingUnproven = "model_mapping_unproven"`、
  `reasonExperimental = "model_experimental"`。
- **分别断言**（任务 #2）：
  1. 官方端点、`official/exact`、请求事实没有凭据的调用落在 API key 区间内：`route_not_covered`，`route.channel` 为空；
     BILLING PATH 仍为个人订阅，PLAN STATUS 与额度资格与改动前相同；
  2. 标准执行档的 `acme-route-alias`，请求事实明写 `api_key`、端点官方：明细按 gpt-5.4 计价，`PriceDiagnostics` 的未计价
     模型数不含它；同一调用改为 fast 执行档时结论相同，证明取路由不再依赖执行档条件；
  3. 现有 Guardian 免费与额度资格用例不变。

**对现有数据的影响：** 生产身份表没有区间，按上面的路径，身份层在生产中只会改变一类调用：日志标签为
`codex-auto-review`、改动前为 `model_unresolved`、没有 `ActualModel`、免费政策不适用。它们仍未计价，原因改为
`model_mapping_unproven`。其他调用的金额、计价状态与额度资格**预期**不变；这是预期，不是断言，由 requirements.md
成员 A 验收第 4 条在新的隔离副本上按类别实测核对。凭据只认明写证据这一改动只影响是否命中区间，生产中同样没有金额变化。

### A3 报告与桌面字段

**映射组（三端共用，CARP-ARCH-R1-F6）。** 一个观测标签在报告时段内，经身份区间或单笔响应事实确认了目标的调用，按组聚合：

| 字段 | 含义 |
| --- | --- |
| `evidence_class` | `scoped_vendor_identity`（区间组）或 `response_fact`（单笔响应事实组） |
| `resolved_model` | 已确认的目标模型 |
| `rule_id`、`effective_from`、`effective_until`、`scope` | 区间组为该区间的 ID、起止 instant 与适用范围；响应事实组为 null |
| `calls` | 组内调用数 |
| `priced_calls` | 组内完整计价的调用数 |
| `rate_missing_calls` | 组内目标在调用时刻没有费率的调用数 |

- 分组键：区间组为（标签、`rule_id`）；响应事实组为（标签、`response_fact`、`resolved_model`）。目录按调用时刻查价，
  同一区间内目标可以一部分调用有价、另一部分没有，所以缺价按调用计数，不是组的布尔值。
- 恒等式：`calls = priced_calls + rate_missing_calls + 其余`，「其余」是缺其他价格组件的调用（例如缓存写入没有费率）。
- 次序：区间组按 `effective_from` 的 instant 升序，同一起点再按 `resolved_model`；响应事实组排在区间组之后，按 `resolved_model`。
  菜单栏的 `from_date` 只用于显示、不参与排序，所以同一 UTC 日相接的两段仍按真实起点排列。
- 标签级剩余：`unmapped_unpriced_calls` 是该标签没经任何映射组解释、仍未计价的调用数；`unmapped_reasons` 是这些调用自己的
  原因码，按 `model_experimental`、`model_mapping_unproven`、`model_unresolved`、其他组件原因的优先级排列。组内的缺价与
  缺组件不进入这两个字段，所以「其余调用」的原因只来自该标签尚未解释的事件。
- 都在读取时由逐笔计价结果聚合，写进现有的报告与呈现快照，不新增持久结构。

**架构夹具 A3-SPLIT**（时钟 2027-01-02T12:00:00Z；原型 `breakdownCases.js` 的 `F_PRICING_SPLIT_ROWS`、`widgetPricing.js` 的
`split`、`pricingCli.js` 的 `stats-split`）。夹具身份表给 `split-alias` 两段相接区间，范围都是官方 API key：

| 段 | 区间 | 目标 |
| --- | --- | --- |
| S1 | [2027-01-02T00:00Z, 2027-01-02T09:00Z) | `gpt-5.4` |
| S2 | [2027-01-02T09:00Z, 2027-01-09T00:00Z) | `fixture-late-model`，夹具目录中它的价格从 2027-01-02T10:00Z 起生效 |

| 调用（2027-01-02，UTC） | 结果 |
| --- | --- |
| 02:00，明写 API key、端点官方 | S1，按 gpt-5.4 计 0.0145 |
| 09:30，同上 | S2，目标此刻没有价格，计入 `rate_missing_calls` |
| 11:00，同上 | S2，按 fixture-late-model 的价格计 0.0048 |
| 11:30，明写 API key、端点未证 | 不命中，`model_mapping_unproven` |

三端投影必须相同：两组 S1（`calls` 1、`priced_calls` 1、`rate_missing_calls` 0）与 S2（2、1、1），S1 在前（数据中 S2 写在前面，
两段的 UTC 日期相同）；`unmapped_unpriced_calls` 为 1，`unmapped_reasons` 为 `[model_mapping_unproven]`；行合计 4 次、已计价 2 次、
金额 0.0193、覆盖率 50%。由投影字段重建：各组 `calls` 之和加 `unmapped_unpriced_calls` 等于 4（本夹具没有经目录直接计价的调用）；
各组 `priced_calls` 之和等于 2；行的 `reasons` 是 `unmapped_reasons` 与组内缺价（`model_unresolved`）的并集。原型的
`pricingCli.test.js` 断言 CLI DTO、菜单栏行与 Widget 组三者的次序、计数与剩余字段相同；Go 实现用同一夹具断言三端
（任务 #2、#3、#4）。

| 请求方 | 字段 | 供给 |
| --- | --- | --- |
| CLI 调用明细 | `InvocationPricing.ModelResolution`，对应 JSON `model_resolution` | 新增结构：`state`（`response_fact`、`confirmed_alias`、`display_name`、`experimental`）、`evidence_class`、`observed_model`、`resolved_model`、`rate_missing`（`confirmed_alias` 与 `response_fact`）、`rule_id`、`effective_from`、`effective_until`、`route`（`endpoint`、`channel`、`attribution`，`channel` 只是明写的凭据证据，见 A2）、`scope`（涉及区间时）、`unproven_detail`（只在 `display_name`）、`sources`、`public_statements`。观测名是 `client_named_model`、免费政策适用、或目录与身份表都不认得时为 nil 并省略。`PricedModel` 写入目标模型 |
| CLI 调用明细 `PRICE RULE` | `PricingReport.Sources` | 映射区间作为一条来源追加，`RuleID` 为区间 ID |
| `usage stats`、`usage summary` 的映射 | `StatsReport.MappedModels` 与 `Summary.MappedModels`，类型同为 `[]MappedModel`，对应 JSON `mapped_models` | 新增，两个报告共用：`client`、`model`（观测名）加映射组的全部字段。按 `model` 升序，同一 `model` 内按映射组次序。没有映射时为空数组 |
| `usage stats`、`usage summary` 的未计价 | `StatsReport.UnpricedModels`（已有）与 `Summary.UnpricedModels`（新增，复用 `StatsUnpricedModel`），对应 JSON `unpriced_models` | `client`、`model`、`missing_components`（现有，覆盖该模型全部未计价调用），新增 `unmapped_unpriced_calls`、`unmapped_reasons`；按 `client`、`model` 升序（现有次序）。`missing_components` 新增取值 `model_mapping_unproven`、`model_experimental` |
| 两个报告的文本 | 同一个渲染函数 | 先逐个映射组输出 `MAPPED`，再输出一行 `UNPRICED`；`unpriced_models` 为空时不输出 `UNPRICED`，`usage summary` 没有 `Pricing` 的合成分支保持主线现状、两类行都不输出（ux/cli.md）。`UNPRICED` 的原因短语只看两组字段：`unmapped_reasons` 非空时取主原因；否则该模型有 `rate_missing_calls > 0` 的组时写 `confirmed model has no price`；其余只写模型名（ux/cli.md） |
| 菜单栏按模型悬停 | `PricingRow.Mappings []PricingRowMapping`，对应 JSON `mappings`；`PricingRow.UnmappedUnpricedCalls`、`UnmappedReasons`，对应 `unmapped_unpriced_calls`、`unmapped_reasons` | 新增：每项是映射组的全部字段（`effective_until` 除外），另加显示用的 `from_date`、`until_date`（UTC 日历日：起点所在日、终点前一刻所在日；响应事实组为 null）。悬停按映射组次序排列，组头按三分计数写全部已计价、全部缺价或部分，「其余调用」的原因取 `unmapped_reasons` |
| 菜单栏原因 | `PricingRow.UnpricedReasons`、时段 `pricing.reasons` | 已有字段，新增取值；Swift 在 `DesktopCopy` 中加文案并扩展 `MenuBarViewModel.reasonCopies`。实验 ID 和未证实各有自己的句子；行上有 `rate_missing_calls > 0` 的组时，`model_unresolved` 由组头说明（「确认为 X，目录中没有它的价格」），不再单列「没有这个模型的价格」 |
| Widget 中号「映射 N」、大号分组与组行 | `PresentationPricingItem.MappedIdentifiers []PresentationMappedIdentifier`，对应 JSON `mapped_identifiers` | 新增，按 `identifier` 升序：`identifier`、`unmapped_unpriced_calls`、`unmapped_reasons`、`groups[]`（映射组字段，`effective_until` 除外，按映射组次序）。没有映射时为空数组。中号 N 为条目数，M 为 `unpriced_identifiers` 与仍有未计价调用（组内缺价、缺组件或剩余）的已映射标识的并集大小 |
| Widget 大号原因短语 | `PresentationPricingItem.UnpricedReasons map[string]string`，对应 JSON `unpriced_reasons` | 新增：每个**没有任何映射组**的未计价标识到它的主原因码，优先级同上。已映射标识的「其余」原因取它自己的 `unmapped_reasons`，不放在这里。短语与菜单栏 `reasonCopies` 同一规则：`model_unresolved`、`model_mapping_unproven`、`model_experimental` 各有短语，其余原因码（如已知模型只缺某个价格组件时的 `component_unmetered`）写「部分调用没有价格」，标识行与「其余」行相同（ux/widget.md 原因表，CARP-WG-R4-F1） |

兼容性：

- 桌面投影的 `PricingPresentation.Version` 与 presentation 的版本都保持不变，字段只增加。
- Swift 对未知原因码已有回退：`reasonCopies` 把非 `model_unresolved` 的原因归为「部分调用没有价格」。
  旧应用和旧 Widget 读新快照时忽略新字段，呈现与改动前相同。
- 本稿的映射组替换了上一稿的 `rate_missing` 布尔、`targets[]`、`mapped_events`、`unmapped_unpriced_events`。它们都没有实现或发布，
  不涉及兼容。
- 空模型名（主线 PR122）：JSON 中 `unpriced_models[].model` 仍为空串；它永远没有映射组，`unmapped_reasons` 照常计算。文本里
  新的 `UNPRICED` 行与 PR122 已有的 `UNPRICED MODELS`、`usage summary` 模型行一样写 `modelNotRecordedText`（`(no model)`），
  原因短语按同一张表取。菜单栏与 Widget 显示未计价标识时一律经 `UnpricedIdentifierName.shown`，包括 Widget 大号便签中
  没有映射组的标识。PR122 已有的这些输出保持不变。

需要更新的金标与夹具（以主线 `782fbcbd` 的版本为底，逐项依据见「D. 受影响产物清点」第 6、7 行）：

- `cmd/agentdeck/testdata/phase7/gui-json-contract.json`：以 `UPDATE_AGENTDECK_GOLDEN=1` 运行 `TestIsolatedEndToEndFlow` 重新生成，
  时钟见 B6「端到端金标的时钟」。`desktop.snapshot` 的计价项多出 `mapped_identifiers`。`PricingRow` 的新字段只有在空值时也写出，
  才会进入 `data.pricing` 的结构。
- 逐字节比对的三份生成产出（CARP-ARCH-R7-F2）。`mapped_identifiers` 在没有映射时为空数组，所以每个计价项都会多出这个键；
  `unpriced_reasons` 在空值时是否写出，取决于实现采用的空值写法：
  - `desktop/fixtures/v1/snapshot-complete.json`（9 个计价项）与 `snapshot-empty-client.json`（6 个），命令为
    `AGENTDECK_UPDATE_FIXTURES=1 scripts/run-go-test.sh ./internal/desktop -run TestCanonicalFixturesAreReproducibleProducerOutput`
    （主线 `desktop/fixtures/v1/README.md:18`）；
  - `cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`（9 个），命令为
    `AGENTDECK_UPDATE_SNAPSHOT_PERFORMANCE_FIXTURE=1 scripts/run-go-test.sh ./cmd/agentdeck -run '^TestSnapshotPerformanceContractSyntheticCorpus$'`
    （主线 `cmd/agentdeck/testdata/snapshot-performance/README.md:13-15`；测试在 `snapshot_performance_contract_test.go:327`，
    写出在 `1289-1292`）。

  两处生成前都先把快照顶层的 `pricing` 置空（主线 `internal/desktop/fixtures_test.go:151`、
  `snapshot_performance_contract_test.go:356-360`），所以 `PricingRow` 的新字段不会进入这三份文件。三份文件里的
  `unpriced_identifiers` 都是空数组，也没有映射。
- #9 是否已合入：已合入时，三份文件的健康部分已经有 `price_freshness` 行（B6「端到端金标的时钟」末段），#4 重新生成后健康部分与
  生成前逐字节相同；未合入时，健康部分与主线相同。两种情况下，#4 带来的差异都只在 `pricing.items[]` 中。
- Swift：`apps/macos/AgentDeckTests/DesktopWireTests.swift` 与 Widget 解码测试。新字段在 Swift 中是可选的，以下旧形状的输入照常
  解码，不重新生成：`snapshot-legacy.json`、手写的 `pricing-display.json`，以及 `apps/macos/AgentDeckAppTests/MenuBarCases/*.json`。

### A4 `price status` 与 `price list`

- `PriceStatus` 的结果新增 `model_identities` 对象（JSON 为 `data.model_identities`，主线 `PriceStatus` 的 `data` 本来是对象）：
  `schema_version`、`sha256`、`entries`、`intervals`、
  `unpriced_targets`（目标在当前目录中没有价格的区间数）。文本在规则集摘要行之后加一行（ux/cli.md）。
- `PriceList` 在过滤条件等于身份表标签时：
  - 有已证实区间：列出各区间目标模型的费率，并在表后输出映射行；
  - 没有已证实区间：输出身份状态与 `public_statements`，并注明不参与计价。

  `EffectivePrice` 不变，新增独立的 `IdentityNotes` 结果，由文本层在表后渲染。JSON 的 `data` 仍是 `[]EffectivePrice` 数组（主线
  `usage.go:2697`；金标 `gui-json-contract.json` 中 `price.list` 的 `data` 为数组），身份说明放在信封顶层的 `identities` 数组，
  即 `output.Envelope` 新增的可选字段，写出方式见 B3「JSON 位置」（CARP-ARCH-R5-F1）；过滤条件不是身份表标签时没有这个字段。
  `identities` 每项：
  `id`、`client`、`label`、`state`、`used_for_pricing`（有已证实区间时为 true）、`intervals[]`（`id`、`resolves_to`、
  `target_priced`、`effective_from`、`effective_until`、`scope`、`sources`）、`public_statements[]`（`publisher`、`url`、
  `published_on`、`verified_on`、`quote`）。完整列表不输出身份说明，避免淹没费率表。

### A5 缓存与复算

两类缓存实际比较的是 `usage.CompiledPricingVersion()`（`usage.go:561`），它目前只返回内置价目表版本（CARP-ARCH-R1-F3）：

- 派生缓存：写入 `derivedSnapshotCacheHeader.CompiledPricing`（`derived_cache.go:132`），复用前逐字段比较（`:230`）；
- 发布快照：写入 `servingDocument.CompiledPricing`（`serving_cache.go:341`），读取时不等即 `ErrServingInvalid`（`:387-391`），
  `ReadOrBootstrapServingSnapshot` 随即回退到不持久化的当日引导构建，下一次正常刷新再发布。

改动：`CompiledPricingVersion()` 返回内置价目表版本加当前生效身份表的摘要，例如 `<内置版本>;identities=<sha256>`。
当前生效的表是内置表，或测试与带标签验收入口注入的夹具表（A1、C 节），所以注入不同的表同样让两类缓存失效。
`loadInvocationRules`（`request_pricing.go:312` 起）仍把同一摘要写入 `out.digest`，报告的 `RuleSet` 随之变化。

- 生产中身份表随二进制编译，只在升级时改变，与内置价目表换版走同一条失效路径；
- 计价在读取时完成，不改写存储的事件，也不升级 schema 或解析器版本；
- 旧消费者不受影响：版本串只在进程内比较，新增的投影字段都是可选字段。

验证（任务 #4）：目录、数据库与时间窗都不变，只把注入的身份表从 A 换成 B：派生缓存不复用，重新投影后映射组改变；
已发布快照读取返回 `ErrServingInvalid`，`ReadOrBootstrapServingSnapshot` 给出按 B 投影的结果；换回 A 时同样失效。
另断言只改身份表时 `RuleSet` 摘要改变、内置价目表版本不变。

## B. 价目表时效

### B1 记录：在线确认与更新尝试

现状：

- 联网下载与文件导入都经 `UpdateModelsDev`（`price_update.go:35`）进入 `importParsedCatalog`（`:121`），
  `source_url` 相同，无法区分；
- 目录行以内容决定版本，重复导入保留首次的 `effective_from`；
- 失败不留任何记录。

不改 schema，在已有的 `settings` 表中新增两类键：

| 键 | 值 | 写入时机 |
| --- | --- | --- |
| `price_catalog_confirmed_online:<content_sha256>` | 该内容最近一次成功在线确认的 UTC 时刻（RFC 3339） | 联网下载成功导入后，在 `importParsedCatalog` 的同一事务内写入；内容已存在（重复下载）时同样更新为本次时刻。文件导入**不写** |
| `price_update_last_attempt` | JSON：`at`、`acquisition`（`download` 或 `file`）、`outcome`（`succeeded` 或 `failed`）、`error_class` | 每次 `price update` 结束时写一次：成功时与导入同一事务；失败时在独立的小事务中写入，不触碰目录表 |

- 键里的 `content_sha256` 与 `price_catalogs.content_sha256` 相同，是原始字节的 SHA-256（`price_update.go:65`）。
  因此「文件导入了已确认过的相同字节」自然沿用那次确认（R8）。
- `error_class` 取值：`network`、`http_status`、`invalid_catalog`、`storage`，由 `UpdateModelsDev` 的错误路径归类。
  错误原文不写入，避免把路径或响应内容带进状态。
- 内置快照的确认不写键。内置快照的原始 models.dev 字节有自己的摘要（`bundledCatalogOrigin.ContentSHA256`，生成器对原始字节
  取 SHA-256，与 `UpdateModelsDev` 的摘要同一算法；`ImportBundledCatalog` 把它写进内置目录行的 `content_sha256`）。
  读取时按当前内容摘要选取确认（B2），内置 `retrieved_at` 适用于摘要等于这个值的任何目录，不限于 `bundled_models_dev`。
- 写入失败不影响导入结果的语义：确认键与导入同一事务，一起成功或一起回滚；
  失败记录写不进去时只丢失这条记录，原错误照常返回。
- **写入位置（serving revision）：** 成功时的确认键与 `price_update_last_attempt` 写在 `activateModelsDevCatalog` 返回之后、
  `tx.Commit` 之前（主线 `price_update.go:186-190`）。同一版本再次下载时，激活函数走同选择路径：先读 `serving_generation.revision`，
  再写激活时刻，最后把 revision 写回读到的值（`price_update.go:229-245`）。写进这段保存与恢复之间的改动会被一并还原，读取就
  发现不了变化（B4 第 2 步）。激活函数在本次时刻不晚于已存激活时刻时直接返回（`price_update.go:212-213`），settings 的 upsert
  在值不变时不更新（`price_update.go:236-237`，触发器只在真正写入时推进 revision）。所以测试的确认时刻与已存的激活时刻、上一次
  确认都不相同，并断言提交后 revision 大于发布时的值（B4 验证）。

**为什么不加列：** 加列要升级核心 schema，会连带修改 Go/Swift 兼容、原生上限、金标与 schema 测试。
这里只需要按内容记一个时刻，`settings` 已被 `active_models_dev_activated_at`（`price_update.go:197`）用作同类用途。

### B2 时效计算

新增纯数据 `usage.PriceFreshnessFacts`（当前目录是否存在、按摘要选出的确认时刻与来源、首次出现时刻、最近一次更新尝试）与
纯函数 `usage.CatalogFreshness(now time.Time, facts PriceFreshnessFacts) Freshness`。事实由只读方法读取（B4「数据」）。

依据：

| 当前目录 | 依据 | `basis` | 天数性质 |
| --- | --- | --- | --- |
| 当前内容摘要有适用的确认（见下） | 该确认时刻 | `online_confirmation` | 确切 |
| 没有适用的确认 | 该内容的首次出现时刻 | `content_lower_bound` | 下限 |
| 依据时刻缺失或无法解析 | — | `none` | `unknown`，`unknown_reason=time_missing` |
| 依据时刻晚于 `now` | 该时刻 | 保留依据性质：`online_confirmation` 或 `content_lower_bound` | `unknown`，`unknown_reason=time_in_future` |
| 没有目录 | — | — | `unavailable` |

**按摘要选取确认（CARP-ARCH-R1-F5）：** 记当前目录的 `content_sha256` 为 d，适用的确认取以下两者中较晚的一个：

- `price_catalog_confirmed_online:d` 键的时刻，`confirmation_source` 为 `download`；
- d 等于内置快照的原始摘要时，内置 `retrieved_at`，`confirmation_source` 为 `bundled_snapshot`。

两者都没有时没有适用的确认。内置目录本身的 d 就是内置原始摘要，结果与上一稿相同；用 `--file` 导入内置快照的相同字节后，
当前目录换成用户目录，但 d 不变，仍沿用内置确认，不降为下限；导入不同字节时 d 没有任何确认，按下限计；之后联网重下载写入
更晚的确认键，以它为准。文件导入从不写确认键，也不改已有的确认时刻（R8）。ux/cli.md 的 `file-of-bundled`、`file-unverified`、
`file-of-confirmed`、`redownload-same` 与 `alternation-redownload` 分别对应这几种情形。

首次出现时刻 `first_seen_at`：

- 取 `price_catalogs` 中同一 `content_sha256` 的最小 `effective_from`；
- d 等于内置原始摘要时，再与内置 `retrieved_at` 取较早者；
- 升级前的旧数据也按这条规则得到下限，所以「旧数据」与「只经文件导入」走同一分支。两者的措辞都是「没有在线确认记录」，
  不说成从未在线更新：旧数据可能曾经下载过，只是当时不记确认。

输出 `basis_at` 为依据时刻（时刻缺失时为 null）。晚于本机时保留依据性质，文本据此说明晚于本机的是最近一次在线确认
还是首次出现时刻。

计算：

- `age = now − basis_time`，`age_days = floor(age / 24h)`；
- `stale_at = basis_time + 720h`；
- `state`：
  - `age > 720h` 为 `stale`；
  - 否则依据确切为 `current`，依据为下限为 `unverified`。

所有时刻都是 UTC instant，不受时区与夏令时影响；文本层只在显示时换成本地时区。
`now` 由 `Service.now()` 提供，SQL 中不使用 `now`，避免隐性读取墙钟。

当前目录沿用 `priceListAt` 的选择（`catalog_rows.go:164`）：用户激活时刻与内置快照获取时刻中较新者。
来源交替因此自然成立：时效始终看当前生效内容的摘要，切回曾经确认过的内容时立即用回那次（或更新的）确认。

**三项分开判断（CARP-ARCH-R2-F2）：**

- **费率可用：** 基线 `loadCatalogRows`（`catalog_rows.go:14-58`）对整个联接逐行解析，包括历史目录与模型：目录与模型的
  `effective_from`、`imported_at`、激活行的激活时刻、费率与别名 JSON。任一失败都在选择当前目录之前返回错误，`priceListAt`、
  基线 `PriceStatus`（主线 `usage.go:2659-2669`）与依赖计价的入口随之失败。本专题不改这条规则。
- **当前内容可辨认：** `ReadPriceFreshnessFacts` 不调用 `loadCatalogRows` 或 `priceListAt`，只读目录级字段：
  - `price_catalogs` 中 models.dev 行的 `version`、`source_kind`、`content_sha256`、`effective_from`、`imported_at` 原文；
  - `active_models_dev_catalog`、`active_models_dev_activated_at` 与 B1 的两类键；
  - 内置快照的版本、`retrieved_at` 与原始摘要。

  每个时刻单独解析。当前目录与 `currentCatalogRows` 用同一个只看目录级字段的选择函数：
  - **候选资格：** 只有至少一行 `model_prices` 能联接的 models.dev 目录才是候选
    （`EXISTS (SELECT 1 FROM model_prices WHERE catalog_version=c.version)`）。基线 `loadCatalogRows` 以 `model_prices` 联接
    `price_catalogs`（`catalog_rows.go:15-19`），没有模型行的目录根本不进入 `selectedModelsDevUser`，激活设置指向它也不会被选中。
    这里取同一资格，只看行是否存在，不读模型行的其他列；
  - `active_models_dev_catalog` 指向一份有资格的目录时，用户目录就是它（与 `priceLayerBefore` 先排激活行一致），不看它的
    `effective_from`。指向的目录没有模型行（孤立目录）或不存在时，这条设置不选出任何目录，与基线一样在其余候选中按现有次序选；
  - 没有可用的激活设置时，在候选之间按现有次序选，所需的 `effective_from` 或 `imported_at` 有一个无法解析就不可辨认；
    只有一个候选时不需要比较；
  - 用户目录与内置快照按 `modelsDevUserFirst`（主线 `catalog_rows.go:67-69`）比较激活时刻：用户目录的时刻不早于内置快照的获取
    时刻，用户目录就是当前目录。激活时刻的取法与主线 `loadCatalogRows`、`modelsDevActivation` 逐项相同，区分「没有」与「损坏」：
    - 选中的是激活行，且 `active_models_dev_activated_at` 缺失或为空串：主线不解析它（`catalog_rows.go:44`）；解析结果为零值时
      同样当作没有。这三种都回退到这一行的 `imported_at`（`catalog_rows.go:82-87`）。只写了激活版本、没有激活时刻的旧数据库因此
      照常辨认：这份目录的 `imported_at` 不早于内置快照的获取时刻，它就是当前目录；
    - 激活时刻非空却无法解析：主线 `loadCatalogRows` 在 `catalog_rows.go:45-47` 报错，计价入口随之失败；时效不可辨认，不产生时效行；
    - 选中的不是激活行：取这一行的 `imported_at`；
    - 激活设置指向孤立目录或不存在的目录：主线只为能联接、且被激活的行解析激活时刻（`catalog_rows.go:15-19`、`44`），这条时刻无论
      好坏都不被读取，计价照常；时效也不读它。

    所需的 `imported_at` 无法解析时不可辨认，主线在 `catalog_rows.go:41-43` 同样报错。

  可辨认时，当前摘要是选中目录的 `content_sha256`；当前为内置快照时，是内置原始摘要。所有字段都可解析时，两处选出同一版本，
  由定向测试在 F-PRICING-2 的全部来源场景上断言。
- **年龄依据：** 按上文规则取。确认键的值无法解析时，这条确认不适用；首次出现时刻只取可解析的 `effective_from`。最近一次尝试的
  JSON 无法解析时当作没有记录；只有 `at` 无法解析时，按「失败没有可用时刻」处理。

**四种情形：**

| 情形 | 数据 | 计价与既有输出 | 时效 |
| --- | --- | --- | --- |
| 1 可计价、没有年龄依据 | 费率可用，当前内容可辨认，既没有适用的确认，也没有可用的首次出现时刻 | 全部照旧：`price status` 的 STATUS 表与既有字段、报告金额与部分计价、quick 与 full 的诊断行 | `unknown`、`time_missing`，计入的失败照常写明。没有正常入口，只作单元样板（见下） |
| 2 确认值损坏、有首次出现 | 当前摘要的确认键值无法解析，内置确认不适用，首次出现时刻可用；当前目录也可以是经激活时刻回退选出的（见上） | 照旧，确认键不在计价读取之内 | `content_lower_bound`：`unverified` 或 `stale`，措辞「没有在线确认记录」 |
| 3 当前目录损坏 | 当前目录的时刻、它某个模型行的时刻、非空却无法解析的激活时刻，或费率、别名 JSON 无法解析 | 保持基线：`price status`、`price list` 与三个报告报错退出（B3）；`doctor` 在 `checkUsage` 出错后追加 `usage: error (schema_incompatible)`（主线 `doctor.go:181-182`）；桌面见 B4「目录损坏时的桌面」 | 只用目录级字段计算。当前目录自身的 `effective_from` 损坏且没有适用的确认时为 `time_missing`；有确认时按确认计算。模型行的时刻、费率或别名 JSON 损坏不改变目录级字段，按真实依据得出 `current`、`unverified` 或 `stale`，不归为时刻缺失。激活时刻损坏时不可辨认，不产生时效行 |
| 4 历史目录损坏 | 当前目录 A 完好，另一份未被选中的目录 B 的目录时刻或 B 的一个模型行（时刻或 JSON）无法解析 | 与情形 3 相同：基线在选择之前出错，出口不归因于 A | A 可辨认时按 A 自己的确认与首次出现计算；B 的摘要与 A 不同，B 的坏行不进入 A 的依据。摘要相同时只取可解析的时刻 |

**用户批准的两项损坏情形：** 情形 3 中「当前目录自身的 `effective_from` 损坏、没有适用的确认」，分为没有与有最近一次失败两种，
即 F-PRICING-2 的「时刻缺失」与「时刻缺失且更新失败」。只有这两种会得到 `time_missing`；其他损坏要么按真实依据计算，要么不可辨认。

**孤立目录：** 激活设置指向没有模型行的目录 A，另有一份有模型行的目录 B。基线按 B 计价（B 损坏时按情形 3 报错），时效同样以 B
为当前目录：B 的 `effective_from` 损坏且没有适用的确认时为 `time_missing`，A 的确认与首次出现都不参与。孤立目录不能取代基线
可选择的目录。

A 自己的目录时刻损坏不属于上面四种情形：计价可用，只有经 `priceHistory` 的入口报错。`priceHistory`（主线 `usage.go:2573-2656`）
用左联接读全部目录，包括孤立目录；目录行多于一行时按 `effective_from`、`imported_at` 排序，比较时逐个解析，失败就返回
`invalid price catalog time: …`（`usage.go:2612-2632`）。`PriceStatus` 先调用 `priceListAt`（按 B 成功），再调用
`priceHistory`（`usage.go:2666-2672`）。夹具至少有 A、B 两行目录，排序必然比较到 A；只有一行时排序不比较，测不出这个错误。

**按入口核对（CARP-ARCH-R2-F2）：** 下表按主线逐个入口写明是否读到损坏的数据。计价读取指 `openPricingRead` → `loadReadPriceRows`
→ `loadCatalogRows`（`request_pricing.go:204-240`、`usage.go:3367-3408`），只读能联接的目录行。三个费用报告都经它：`usage summary`
经 `SummaryRange`（`usage.go:3021`），`usage stats` 经 `Stats`（`usage.go:4003`），`usage sessions` 经 `Sessions`（`usage.go:4326`）。
同样经它的还有 `PriceInvocations` 与桌面的用量、发布。`price list` 经 `priceListAt` 与 `loadInvocationRules`
（`price_reporting.go:24-40`），同样只读联接行，`loadInvocationRules` 不解析 models.dev 目录的时刻。表中「当前目录」都可联接。

| 损坏（夹具） | 计价读取与 `price list` | `priceHistory`（`price status` 第二步、`price history`） | `price status` | `doctor` | 时效 |
| --- | --- | --- | --- | --- | --- |
| 当前目录自身的 `effective_from`（两项获准情形） | 失败，`catalog_rows.go:33-35` | 目录至少两行时也会失败：排序比较器每次比较都解析两行的 `effective_from` 与 `imported_at`（`usage.go:2613-2621`）；只有这一行目录时不比较，`price history` 成功 | 第一步失败，退出 1，原文是 `time.Parse` 错误 | 时效行，再 `usage: error (schema_incompatible)` | 没有适用的确认时为 `time_missing`，有确认时按确认 |
| 激活时刻非空却无法解析，激活目录可联接 | 失败，`catalog_rows.go:45-47` | 不读激活时刻 | 第一步失败，退出 1 | 没有时效行，只有 `usage: error` | 不可辨认 |
| 孤立目录 A 的 `effective_from` 或 `imported_at`；B 可联接、完好且被选中 | 不读 A，按 B 成功；报告带 B 的 `price_catalog` | 读到 A，排序时失败 | 第一步成功，第二步失败，退出 1，原文前缀为 `invalid price catalog time: ` | 时效行（按 B），再 `usage: error` | 按 B |
| 未被选中的可联接目录 B 的 `effective_from`；当前目录 A 完好 | 失败，错误来自 B 的行，`catalog_rows.go:33-35` | 也会失败 | 第一步失败，退出 1 | 时效行（按 A），再 `usage: error` | 按 A |
| B 的一个模型行的 `effective_from` | 失败，`catalog_rows.go:37-39` | 不读模型行时刻，`price history` 成功 | 第一步失败，退出 1 | 同上 | 按 A |
| 某个模型行的费率 JSON（A 或 B） | 失败，`catalog_rows.go:49-51` | 逐目录解析费率 JSON，也失败（`usage.go:2633-2654`） | 第一步失败，退出 1 | 时效行，再 `usage: error` | 按当前目录的真实依据，不是 `time_missing` |
| 某个模型行的别名 JSON（A 或 B） | 失败，`catalog_rows.go:52-56` | 不读别名，`price history` 成功 | 第一步失败，退出 1 | 同上 | 同上 |

- 第一步失败时，`price status` 的输出与 B3 相同：标准输出为空，文本与 JSON 的标准错误分别是原文与 `runtime_error` 信封。孤立目录
  一行只多了前缀。历史目录或模型行损坏时，错误来自 B 的行，不归因于 A，也不把 A 说成损坏。
- 桌面：计价读取失败的各行，`Build` 的用量部分不可用，完整发布失败，冷启动读取报错（B4「目录损坏时的桌面」）。孤立目录一行的用量
  与发布照常，按 B 计价。派生缓存的有效期查询读全部目录与模型的 `effective_from`（`internal/desktop/derived_cache.go:174-187`）：
  A 的 `effective_from` 损坏时这条查询失败，读取未命中，`Build` 改走 `loadUsage`（`desktop.go:300-305`）；扫描进程写派生缓存同样
  失败，错误被忽略（`scanruntime.go:1314`、`serving.go:478`）。A 的 `imported_at` 损坏不影响这条查询。健康部分同 `doctor` 的
  quick 模式。

情形 3、4 与上表各行都不新增任何公共字段、检查代码或成功信封，也不省略基线的诊断行。`price update` 不会重写已损坏的行：同一版本走
`ON CONFLICT(version) DO NOTHING`（`price_update.go:132-133`），本专题不承诺重新下载能修复它。成功下载写入的确认键只影响时效行，
时效行因此恢复正常，计价错误仍在。

**情形 1 没有正常入口（真实矛盾）：**

- 基线中费率可用，就意味着当前用户目录自己的 `effective_from` 已被 `loadCatalogRows` 解析成功（`catalog_rows.go:33-35`），
  而这一行就在「同摘要的最小 `effective_from`」的取值范围内，所以首次出现时刻必然存在；当前为内置快照时，内置 `retrieved_at`
  必然适用。同一列同时决定费率读取能否成功与首次出现时刻。
- 正常入口写不出别的组合：
  - `UpdateModelsDev` 自 `1768d880`（最早见于 v0.8.0-rc.2）到 `782fbcbd` 一直这样写入：`effective_from` 是获取时刻的
    RFC 3339 文本，`content_sha256 = hash(原始字节)`，`version = "models-dev-" + 同一摘要`（`price_update.go:51-66`、`131-133`，
    `models_dev.go:149`）；
  - `importParsedCatalog` 自 `57330f13` 起拒绝无效摘要（`price_update.go:122-124`），两列都是 `NOT NULL`（`migrations.go:49`）；
  - 更早的 LiteLLM 与官方目录永远不是当前目录：`currentCatalogRows` 只在内置快照与 models.dev 用户目录之间选。
- 需求允许的其他来源证据也不给出这种组合：「升级前的旧数据」按 R8 与 F-PRICING-2「旧数据」应得到首次出现时刻的下限
  （`unverified`），不能当作缺失；「缺少可信内容关联」在正常数据里不存在，因为版本号本身携带同一摘要。
- 因此 F-PRICING-2 的「时刻缺失」「时刻缺失且更新失败」只能以情形 3 构造：当前用户目录自身的 `effective_from` 损坏，没有适用的
  确认，分别没有与有最近一次失败，即上文用户批准的两项损坏情形。时效与需求一致：`unknown`、`time_missing`，健康页
  `price_catalog_age_unknown` / `price_catalog_time_missing`，不写天数，失败另起一段。

**用户决定（2026-12-08）：** 保留现有报错，不新增公共契约，上一稿的 `catalog_error` 不恢复。据此：

- 这两个场景下 `price status` 的文本与 JSON 都按基线报错，退出码 1（B3）；quick 与 full `doctor` 先给出时效行，再给出基线的
  `usage: error (schema_incompatible)`（B4）。
- 桌面沿用现有恢复（B4「目录损坏时的桌面」）。App 里能看到这一行的只有一种状态：已有同一当地日的发布被恢复，随后刷新失败。
  ux/menubar.md 的两张时刻缺失标本改为这种状态的原型参照；真实截图属于 #8 的原生验收。
- 情形 1 的判定与文案仍按 R9 实现，由纯函数 `JudgeFreshness`、`CatalogFreshness` 与渲染器以纯输入（`basis_at` 为空）断言（L1）。
  ux/cli.md 与原型「计价」页签的 `time-missing`、`time-missing-failed` 是这种输入下的渲染器单元样板，原型不给它们加命令提示符，
  它们也不作为任何命令或 App 的输出证据。不构造会被基线拒绝的整目录夹具，也不绕过入口冒充情形 1。

### B3 CLI 输出

| 位置 | 供给 |
| --- | --- |
| `price status` JSON | `data.freshness`（字段见 ux/cli.md），`retrieved_at` 保留原值 |
| `price status` 文本 | `renderPriceStatus`（`cmd/agentdeck/main.go:5510`）在 STATUS 表后输出四行，必要时加一句动作提示 |
| `usage summary` / `usage stats` / `usage sessions` JSON | 信封顶层的 `price_catalog`（下文「JSON 位置」），是 `freshness` 的子集：`state`、`unknown_reason`、`basis`、`basis_at`、`confirmed_online_at`、`confirmation_source`、`age_days`、`age_is_lower_bound`、`stale_after_days`、`stale_at`；`stale` 时在 `warnings` 追加 `price_catalog_stale` |
| 上述三个报告的文本 | 只在 `stale` 时输出一行；依据为下限时换用另一句 |

报告在读取计价数据的同一只读事务中，额外读取当前目录行、同内容的首次出现时刻和两类 `settings` 键，
不增加独立事务，不访问网络。`usage summary`、`usage stats` 带 `--no-scan` 时同样带这些字段；`usage sessions` 本来不扫描来源，
没有这个标志（主线 `main.go:4274`、`4342`、`4394-4397`）。

**JSON 位置（CARP-ARCH-R5-F1，主控裁定）：** 不改任何命令 `data` 的形状。下表按主线 `782fbcbd` 的返回类型与金标
`cmd/agentdeck/testdata/phase7/gui-json-contract.json` 的 `success_schema` 核对：

| 命令 | 主线的 `data` | 本专题新增内容的 JSON 位置 |
| --- | --- | --- |
| `usage summary` | 对象，`Summary`（`usage.go:3016`、`3020`） | 信封顶层 `price_catalog` |
| `usage stats` | 对象，`StatsReport`（`usage.go:3989`）；信封已有顶层 `session_selection` | 信封顶层 `price_catalog`，与 `session_selection` 并列 |
| `usage sessions` | 数组，`[]SessionSummary`（`usage.go:4325`） | 信封顶层 `price_catalog`；`data` 仍是数组 |
| `price list` | 数组，`[]EffectivePrice`（`usage.go:2697`） | 过滤条件等于身份表标签时为信封顶层 `identities`（A4）；`data` 仍是数组 |
| `price status` | 对象，`map[string]any`（`usage.go:2659`） | `data.freshness` 与 `data.model_identities`（A4），对象内新增键 |

数组挂不了属性。主线给 `data` 附加元数据的办法是 `output.Envelope` 的顶层可选字段 `session_selection`，注释写明它不改变 `Data`
的形状（`internal/output/output.go:15-17`）：命令把结果包成 `withSessionSelection`（`cmd/agentdeck/session_origin.go:178-190`），
写出函数解开后填入信封（`cmd/agentdeck/main.go:4788-4797`、`4861-4874`）。`usage stats` 的 `data` 是对象，`session_selection`
照样在顶层；所以三个报告的 `price_catalog` 都放在顶层，消费方用同一路径读取，与 requirements R11「JSON 始终带同一个时效对象」
一致。做法：

- `output.Envelope` 新增 `PriceCatalog any`（`json:"price_catalog,omitempty"`）与 `Identities any`（`json:"identities,omitempty"`），
  注释同 `SessionSelection`。三个报告成功时总有 `price_catalog`；`identities` 只在 `price list <标签>` 出现。
- 三个报告的服务方法在同一只读事务中算出 `price_catalog`，以新增的返回值交给命令，不进入 `Summary`、`StatsReport`、
  `SessionSummary` 的 JSON 字段。三个 `RunE`（主线 `main.go:4254-4273`、`4279-4331`、`4394-4397`）把结果与它一起包装；
  `writeUsageEnvelope`（`4861-4905`）像解开 `session_selection` 一样解开它：JSON 写入信封顶层，文本经 `usageTextRenderOptions`
  （`usage_stats_text.go:115-124`）交给 `renderUsageFamilySummary`、`renderUsageFamilySessions`（主线 `usage_family_text.go:51`、
  `144`）与 `renderUsageStatsWithOptions`（`usage_stats_text.go:135`），在 ux/cli.md 规定的位置输出那一行。
- `usage stats --interactive` 与 `session_selection` 一样不包装：查看器要求 `data` 是 `usage.StatsReport`（`main.go:4239-4248`），
  交互模式在 4310-4311、4327-4328 返回原值。查看器不显示这一行，ux/cli.md 也没有为它规定输出。
- `price list` 的 `RunE`（`main.go:4623-4647`）在有身份说明时把结果与 `identities` 一起包装。`writePriceEnvelope`（`4907-4930`）
  目前不解包，要同样解开：JSON 写入信封顶层，文本交给 `renderPriceList`（`main.go:5529`）在表后输出。`renderPriceText` 按
  `[]usage.EffectivePrice` 断言 `data` 的类型（4946-4951），所以要先解包。
- 金标：以 `UPDATE_AGENTDECK_GOLDEN=1` 运行 `TestIsolatedEndToEndFlow` 重新生成 `gui-json-contract.json`（主线
  `cmd/agentdeck/e2e_test.go:346-357`，只重写 `leaf_commands` 与 `contracts`）。
  `usage.summary`、`usage.stats`、`usage.sessions` 的 `success_schema` 多出顶层 `price_catalog`，`price.status` 的 `data` 多出
  `freshness` 与 `model_identities`；生成时的 `price list --at …`（`e2e_test.go:214`）不带标签，`price.list` 的结构不变。全局
  `success_fields` 不随生成改写，只列必有字段，与 `session_selection` 一样不加入可选字段。重新生成前，这个测试须已把
  `commandNow` 与 `desktopNow` 固定为同一时刻 2026-12-02T13:00:00Z（B6「端到端金标的时钟」，CARP-ARCH-R6-F1）；否则三个报告的
  `warnings` 随运行日期变化，`desktop.snapshot` 的时效行也与同一测试中 `doctor --full` 的结果不一致。
- 同步项：ux/cli.md「JSON」一节原写三个报告「的 `data` 新增 `price_catalog` 对象」，同一批修订中只把这一句改为信封顶层；
  两个报告 JSON 示例本来就把 `price_catalog` 与 `warnings` 并列，`price list` 示例的 `identities` 也在顶层，都不用改。

**四种情形下的出口（CARP-ARCH-R2-F2）：** `PriceStatus` 在同一只读事务里先读时效事实，再调用 `priceListAt`。

- 情形 1、2：STATUS 表与既有字段照旧，四行与动作提示按 `freshness` 输出。ux/cli.md 的 `time-missing`、`time-missing-failed`
  是情形 1 的渲染器单元样板，不是命令输出。目录可以正常计价时，`price status` 的金额、全部既有字段与 `doctor` 的完整诊断
  保持原有的成功合同。
- 情形 3、4（用户决定保留现有报错）：`priceListAt` 的错误照旧返回，不输出 `freshness`，不新增字段或文本。出口就是基线
  `execute`（主线 `cmd/agentdeck/main.go:469-481`）对未分类错误的处理：标准输出为空，退出码 1（`errorExitCode`）。
  - 文本：标准错误写错误原文一行（`renderCommandErrorText` 的兜底 `fmt.Fprintln(w, err)`）。`effective_from` 为 `not-a-time` 时是
    Go `time.Parse` 的原文 `parsing time "not-a-time" as "2006-01-02T15:04:05.999999999Z07:00": cannot parse "not-a-time" as "2006"`；
  - JSON（`--format json`）：标准错误写一行错误信封，`command` 为 `price.status`，`data` 为 null，`error.code` 为 `runtime_error`，
    `error.message` 为同一原文，没有 `details`；信封的 `generated_at` 是 `execute` 读的墙钟，本专题不改，验收时不比较。

  最近一次更新是否失败不影响这两种输出。逐字标本见 ux/cli.md。
- `price status` 的错误也可能来自第二步 `priceHistory`：孤立目录的时刻损坏时，第一步按另一份目录成功，第二步报错，退出码与两种
  输出的形式同上，原文多出前缀 `invalid price catalog time: `（B2「按入口核对」）。
- `price list` 与三个费用报告各自按实际查询保持基线（B2「按入口核对」）：它们只经计价读取，不调用 `priceHistory`。计价读取失败的
  损坏让它们照旧报错退出 1；孤立目录的时刻损坏不进入计价读取，报告照常成功，`price_catalog` 按选中的目录给出。

### B4 健康检查（用户决定 B1）

**一份判定，单向依赖（CARP-ARCH-R1-F1）：** `doctor` 已导入 `usage`（`doctor.go:583` 用 `usage.New` 建服务），`desktop`
导入两者，所以判定按 `usage` ← `doctor` ← `desktop` 的方向分三层，`usage` 不引用 `doctor`：

- `usage`：纯数据与纯判定，不产生检查行。
  - `PriceFreshnessInputs`：行内输入，即 `basis_at`（依据时刻，缺失时为空）、`age_basis`（`online_confirmation` 或
    `content_lower_bound`）、`last_update_outcome` 与 `last_update_at`（最近一次更新尝试，B1）；
  - `PriceFreshnessFacts.Inputs()` 由 B2 的事实得到这组输入；
  - `JudgeFreshness(now, in) FreshnessJudgement`：`state`、`unknown_reason`、`age_days`、`stale_at` 与「失败是否计入」，是时效的
    唯一判定。`CatalogFreshness`（B2）调用它，所以 CLI 与健康行同出一源。
- `doctor`：新文件 `internal/doctor/price_freshness.go` 的 `PriceFreshnessCheck(in usage.PriceFreshnessInputs, now time.Time) Check`
  是唯一的行判定：调用 `usage.JudgeFreshness`，按下表取 `status`、`code`、`reason`、`count`，并把四个输入写回行内。
- `desktop`：重建快照时经 `doctor.Check` 得到这一行；读取已发布快照时把行内四个字段解析成 `usage.PriceFreshnessInputs`，
  调用同一个 `doctor.PriceFreshnessCheck`（见下文「读取时重判」与「从提交到桌面可见」）。

同一时刻、同一输入下三处结果完全相同。原型 `prototype/src/priceFreshnessHealth.js` 的 `judgePriceFreshness` 是
`doctor.PriceFreshnessCheck` 的设计样板，`src/priceFreshnessHealth.test.js` 断言跨阈值读取与重建一致。

**取值：**

**失败是否计入**（与 CLI 的动作提示同一条规则，requirements R10）：

- 依据时刻可用时，最近一次尝试失败，并且失败晚于依据时刻或失败没有可用时刻（`last_update_at` 为空），就计入；
- `unknown` 时依据时刻无从比较，最近一次尝试失败就计入。

| 时效 | 最近一次尝试 | `status` | `code` | `reason` | `count` |
| --- | --- | --- | --- | --- | --- |
| `current`、`unverified` | 没有计入的失败 | `ok` | — | — | `age_days` |
| `current`、`unverified` | 失败计入 | `ok` | — | `price_update_failed` | `age_days` |
| `stale` | 失败计入 | `warning` | `price_catalog_stale` | `price_update_failed` | `age_days` |
| `stale`，依据为下限 | 没有计入的失败 | `warning` | `price_catalog_stale` | `price_catalog_unconfirmed` | `age_days` |
| `stale`，依据确切 | 没有计入的失败 | `warning` | `price_catalog_stale` | `price_catalog_stale` | `age_days` |
| `unknown`，时刻缺失 | 任意；失败计入时追加失败说明 | `warning` | `price_catalog_age_unknown` | `price_catalog_time_missing` | 省略 |
| `unknown`，时刻晚于本机 | 任意；失败计入时追加失败说明 | `warning` | `price_catalog_age_unknown` | `price_catalog_time_in_future` | 省略 |
| `unavailable` | — | 不产生这一行 | | | |

`unknown` 行的原因始终是时刻异常本身；失败由行内的 `last_update_outcome`、`last_update_at` 表达，文案据此追加失败说明。

- 警告行与带 `reason` 的正常行都带 `resource=price_catalog`、`action_kind=update_prices`、`recovery_command=agentdeck price update`。
- 所有行都带 `basis_at`（缺失时省略）、`age_basis`、`last_update_outcome`、`last_update_at`（失败没有可用时刻时省略），供读取时重判。
- 位置：`doctor.go` 中现有 `prices` 检查之后、`if report.Mode != "full"` 返回之前（`doctor.go:619-631`），
  非 full 模式也产生这一行，桌面每次构建快照时都能拿到。
- 数据：`usage.ReadPriceFreshnessFacts(ctx, q)` 在调用方给的只读连接上开一次只读事务，按 B2「三项分开判断」的规则读目录级
  字段、同摘要的首次出现时刻与 B1 的两类键，返回 `PriceFreshnessFacts`（含当前内容是否可辨认）；它不经 `loadCatalogRows`。服务方法
  `service.PriceFreshness(ctx)` 是它的包装，供 `price status`、报告与 doctor 使用。
- 四种情形（B2，CARP-ARCH-R2-F2）：`checkUsage` 在调用 `PriceStatus` 之前读时效事实。
  - `PriceStatus` 成功时（情形 1、2 与正常目录），先追加基线的 `prices` 行，再追加 `price_freshness` 行；full 模式下
    `PriceDiagnostics` 及其三行与主线相同。
  - `PriceStatus` 出错时（情形 3、4），当前内容可辨认就先追加 `price_freshness` 行，再按基线返回错误，由 `doctor.Check` 追加
    `usage: error (schema_incompatible)`；不可辨认时不产生这一行。基线的退出码、严重性与缺失的行（`prices` 与 full 的三行）都不变。
    quick 与 full 相同：用户批准的两项损坏情形下这一行为 `warning`、`price_catalog_age_unknown` / `price_catalog_time_missing`，
    不写天数，计入的失败另起一段；模型行或费率、别名 JSON 损坏时这一行按真实依据判定，不是时刻缺失。
    孤立目录的时刻损坏让 `PriceStatus` 在第二步 `priceHistory` 出错，当前内容按另一份目录可辨认，所以同样先有这一行（按那份目录
    判定），再有 `usage: error (schema_incompatible)`（B2「按入口核对」）。
  - 时效读取本身的数据库错误与 `checkUsage` 的其他读取一样返回错误；当前目录不可辨认不算错误。
  - 不新增检查代码；健康词表只追加下文列出的值。
- `doctor` 文本头部沿用主线 `renderDoctorText`（`cmd/agentdeck/main.go:5657`）：括号里依次是 `code` 与非零的 `count`，与有没有
  `reason` 无关；JSON 的 `count` 是 `omitempty`，0 天时省略（CARP-CLI-R4-F2）。
- `doctor` 文本沿用现有格式；`ok` 行带 `reason` 时同样输出原因、说明与重试命令（ux/cli.md）。

**文案：** 由同一行数据拼接，规则只有一份（requirements R11），分四段，各管一件事：

- `cause`：时效或时刻异常。时效决定是否警告；依据性质决定天数措辞（下限写「没有在线确认记录」，括注只列两种可能来源）；
  0 天写「在 24 小时内做过在线确认」或「在本机出现不到 1 天」，英文 1 天用单数；时刻异常写各自原因、不写天数；
- `failure`：失败计入时出现，与 `cause` 分段，写失败时刻；没有可用时刻时写「记录里没有失败时刻」；
- `next`：下一步。`ok` 行写「成功后不再显示这条失败说明」，警告行写「成功后此项恢复正常」，时刻晚于本机时先核对系统时间；
- `effect`：只读说明，凡是展开的行都带。

失败时刻按本机时区写月日、时分与时区缩写，不同年时写出年份；原型与标本固定为 UTC。Swift 与 `doctor` 文本按这一规则实现，
逐场景文案见 ux/menubar.md 与 ux/cli.md 由原型生成的表。

**词表与白名单：**

- `desktop/fixtures/v1/health-vocabulary.json`：
  - `names` 加 `price_freshness`；
  - `reasons` 加 `price_catalog_stale`、`price_catalog_unconfirmed`、`price_catalog_time_missing`、
    `price_catalog_time_in_future`、`price_update_failed`；
  - `resources` 加 `price_catalog`；
  - `action_kinds` 加 `update_prices`。

  `internal/doctor/vocabulary_test.go` 会强制这些值进入词表。它从 `internal/doctor` 非测试文件的 `Check{}` 字面量与 `check.X =`
  赋值中取值；取值不是字符串字面量时，要先在 `vocabularyExpressions` 中登记，否则测试报错（主线 `vocabulary_test.go:36`、`73-85`、
  `97-123`）。所以 `price_freshness.go` 里的名称、五个原因、资源与动作都必须能被它收集到。词表的重新生成命令是
  `AGENTDECK_UPDATE_FIXTURES=1 scripts/run-go-test.sh ./internal/doctor -run '^TestHealthVocabularyMatchesTheDesktopFixture$'`
  （`:193-194`）。
- Swift `DesktopHealthCheckV1`（`DesktopWire.swift:1635` 起）：`HealthActionKind` 加 `updatePrices = "update_prices"`，
  `validResources` 与 `validReasons`（主线 `1657`、`1662`）加上述值。新增的四个可选字段要同时写进 `CodingKeys`、`init(from:)` 和手写的
  `encode(to:)`。`encode(to:)` 逐个列出字段（主线 `1775-1788`），漏掉的字段在重新编码时会丢失。旧版应用读到未知值时，按现有的
  fail-closed 规则只禁用动作，状态照常显示（`DesktopWire.swift:1748-1770`）。另有两条 Swift 测试按 `health-vocabulary.json` 逐值核对：
  `testEveryHealthValueGoEmitsDecodesUnchanged`（`DesktopWireTests.swift:1019` 起）要求每个原因、资源与动作都能原样解码；
  `testEveryHealthCheckGoEmitsHasANameInBothLanguages`（`MenuBarViewModelTests.swift:1338` 起）要求每个名称都有中英文。
- 独立校验器 `desktop/fixtures/v1/verify.swift`（CARP-ARCH-R7-F1）：它不导入 `AgentDeckShared`，自带一份 `HealthActionKind`
  （主线 `verify.swift:325-330`，只有四个值）。`DesktopHealthCheckV1.actionKind` 用合成解码（`341`），遇到未知值时整份夹具解码失败；
  `resource`、`reason` 是字符串，新增的四个字段不在它的类型里，解码时会被忽略。#9 重新生成的 `snapshot-complete.json` 与
  `snapshot-empty-client.json` 中，这一行是警告行，带 `action_kind: update_prices`。所以 #9 在这份枚举中加入
  `case updatePrices = "update_prices"`，并保持严格解码，不改为降级。
  - 理由：README 写明这些夹具同时供 Go 合同测试与 Swift 解码核对使用，这个校验器不需要 Xcode 工程就能运行（主线
    `desktop/fixtures/v1/README.md:3-6`、`33`）。它要证明的是：生成端的当前输出能按 v1 类型原样解码。严格解码时，Go 词表与校验器
    之间的漂移或拼写错误会直接报错；改为降级则会把这类漂移掩盖掉。旧应用遇到未知值只禁用动作，属于 App 解码器的向前兼容，
    由上一条及 `DesktopWireTests` 覆盖，不由这个校验器负责。
  - 运行：按 README 对五份 v1 夹具执行 `swift desktop/fixtures/v1/verify.swift …`（`README.md:36-41`），退出码须为 0。CI 不运行这个
    命令：`make test-macos-app`（主线 `.github/workflows/ci.yml:225`）在有 XCTest 时跑 Xcode 测试；只有命令行工具时，跑导入了
    `AgentDeckShared` 的 `AgentDeckFoundationVerifier`（`scripts/test-macos-app.sh:137-154`，源码在
    `apps/macos/AgentDeckVerification/main.swift`）。两条路径都不执行 `verify.swift`，所以由 #9 显式运行；#4 重新生成夹具后，也同样运行一次。

**文案落点（Swift）：**

- `DesktopCopy.healthCheckNameKeys` 加 `"price_freshness": "Price catalog age"`；
- 拼接规则与片段进入 `Localizable` 的中英文；
- 「复制更新命令」只复制 `recovery_command`。

**健康页呈现：**

- `MenuBarViewModel.healthAttention` 把 `price_freshness` 的警告计入页脚小点；带 `reason` 的正常行展开说明但不计入小点；
- 横条的选择规则把它排除在外，与 `state_lock`、`scan_lock` 的处理相同（原型 `HEALTH_DOT_ONLY`）。

**读取时重判（只用行内数据）：**

- doctor `Check`（`doctor.go:27`）与桌面 `HealthCheck`（`desktop.go:227`）新增可选字段 `basis_at`、`age_basis`、
  `last_update_outcome`、`last_update_at`，由 `healthCheck()`（`desktop.go:1086`）透传；旧应用忽略未知键。
- `refreshLockHealth`（`desktop.go:966`，由 `ReadOrBootstrapServingSnapshot` 在 `serving_cache.go:175` 调用）扩展为也处理
  `price_freshness` 行：把行内四个字段解析成输入，以桌面服务的时钟 `s.now()` 调用 `doctor.PriceFreshnessCheck`，替换整行；
  行内没有这些字段时保持原样；汇总计数按现有的状态差值规则调整。
- 这一步是行级重判，不读数据库、不联网。越过 720 小时阈值、未来时刻到来这类只随时间变化的结论，因此在读取时与同一时刻的
  重建一致。整条读取命令照常读本地状态身份与 revision（`ReadServingSnapshot` 现有行为），发布后本地记录有变化时还读变化后的
  记录（下文第 2 步）；需求只要求行级重判不读数据库，不要求整条命令零数据库访问。
- **当地日窗口：** `ReadServingSnapshot` 只接受与读取时刻同一当地日窗口的发布（`serving_cache.go:409-417`），行内重判因此只在
  同一当地日内发生。跨日时旧窗口的发布返回 `ErrServingInvalid`，`ReadOrBootstrapServingSnapshot` 改走当日引导构建 `BuildToday`
  （`serving_cache.go:198`、`83-130`），它不带健康行、只给 `health_unavailable`；随后的正常刷新经 `Build` 重建这一行，最终与同一
  候选在同一输入时刻的重建一致。本专题不改这个窗口，也不让陈旧快照跨日复用。

**从提交到桌面可见（CARP-ARCH-R1-F4）：** 同字节重下载只改确认键，失败只写最近一次尝试，都不改目录与事件，不能依赖计价摘要
或派生缓存的失效。路径固定为：

1. 提交：`price update` 在导入事务（成功）或独立小事务（失败）中写 B1 的 `settings` 键。`settings` 在 serving revision 的
   触发表中（`initializeServingStorage`，主线 `serving_generation.go:32-37`、`92-108`，插入、更新、删除都推进），提交即推进
   revision；派生缓存的世代表不含 `settings`，不受影响。例外是激活函数的同选择路径：它保存并还原 revision，激活时刻的改变本身
   不推进 revision，所以 B1 的两个键写在它返回之后（B1「写入位置」）。
2. 读取已发布快照（同一当地日）：`ReadOrBootstrapServingSnapshot` → `ReadServingSnapshot`。读取依次核对发布文件的属性、格式与
   内容版本、计价编译版本（`CompiledPricingVersion`）、校验和、投影版本、状态身份与 epoch、schema、当地日窗口与生成时刻（主线
   `serving_cache.go:381-422`），再读当前世代并核对身份（423-429）。任一项不符返回 `ErrServingInvalid`，改走引导构建。全部通过、
   而 `UsageRevision` 不同时，返回这份发布，发布 ID 与金额都是发布时的，头部 `freshness` 为 `stale`（现有，430-432）。

   新增的时效行替换在现有的 Subscription 重投影之后（436-444，它已在每次读取时打开只读核心库），四项前提同时成立才发生：
   - 上述比较发现 `UsageRevision` 不同，即发布后本地记录有变化；
   - 发布中的健康部分 `available` 为 true；
   - 健康部分已有 `price_freshness` 行；
   - 同一只读句柄经 `desktop.Service` 的时效读取注入点（默认即 `usage.ReadPriceFreshnessFacts`，只供测试替换）读事实成功，且事实
     表明当前目录存在并可辨认（CARP-ARCH-R5-F3）。这个函数是本专题新增的，主线没有；按 B2 与上文 B4 的「数据」，没有目录
     （`unavailable`）与当前内容不可辨认都不算读取错误，返回的错误为 nil，只看错误就会用不代表当前目录的事实重算这一行。

   前三项在读事实之前检查，不成立就不读。四项都成立时以 `doctor.PriceFreshnessCheck(facts.Inputs(), now)` 替换这一行，
   汇总计数按状态差值调整。前提不全时保留发布时的行，没有这一行就不新增，与 Subscription「只有这一节可丢弃」的处理相同；
   读取仍返回旧发布 ID 与金额。两个对照：
   - 发布里没有这一行：revision 不同、事实读取成功，读取仍返回它，金额照旧，不出现时效行；下一次成功的完整发布才带上这一行。
     正常升级时，旧版本写出的发布因 `CompiledPricingVersion` 加入身份表摘要（A5）在第一次读取时已不符，改走引导构建，不到这一步；
     本专题写出的发布在发布时时效读取遇到数据库错误时，`checkUsage` 照常返回错误（上文 doctor 的「四种情形」），健康部分可用而没有这一行。
     验证以改写持久发布构造这种发布；
   - 事实读取失败，或读取成功但没有目录、当前内容不可辨认：保留发布时的行，金额照旧（下文验证的「降级」用例）。

   revision 相同时发布时的行内输入就是当前事实，不重读，只由随后的 `refreshLockHealth` 做行内重判；重投影后它的输入已是最新，
   结果不变；没有重投影时，它仍负责跨阈值重判。这条路径服务 App 启动时的恢复读取（`EmbeddedHelperRunner.startInitialRefresh`，
   主线 2800-2831，这是 App 唯一的 v2 读取）与 `agentdeck --format json desktop snapshot --wire-version 2`。运行中的 App 不会因
   提交而重读；跨日读取不走这一步，见上文「当地日窗口」。
3. 下一次正常刷新：App 的任一刷新触发（启动、定时、唤醒、来源变化、手动、切换服务商、快捷键刷新）都以扫描轮次的
   `publishFinalServing`（`scanruntime/serving.go:499`）→ `PublishServingSnapshot` → `Build` 结束。`Build` 无论派生缓存是否命中
   都调用 `loadHealth`（`desktop.go:300-314`），即重新运行 `doctor.Check`，新发布的快照带上从数据库判定的行，App 随之显示。
   计价目录损坏时这一步没有新发布，见下文「目录损坏时的桌面」。

因此提交之后，恢复读取立刻得到新结论，运行中的 App 在下一次刷新时得到；用户可用手动刷新立即触发。CLI 的 `price status` 与
报告每次都读数据库，没有这个间隙。

验证（任务 #9，CARP-ARCH-R1-F4）：从真实的 `UpdateModelsDev` 进入，确认键与失败记录都由更新服务自己写入，测试不直接写
`settings`。夹具与时钟（时区 UTC）：

- 播种：`usage.Service{Now: 2026-12-09T12:00:00Z}` 以替身 HTTP 返回字节 A，调用 `UpdateModelsDev(ctx, "", client)`，写入 A 的
  目录、确认键与成功记录；
- 发布：`desktop.Service{Now: 2027-01-08T11:50:00Z}` 经 `PublishServingSnapshot` 发布完整快照，`price_freshness` 为 `ok`、29 天；
- 计数：替身客户端记录请求次数；`usage.PriceHTTPClient` 换成调用即失败并计数的构造函数，桌面各入口不得调用它。

各用例都从这份发布出发：

1. **同字节成功：** 11:59:00Z 以替身再返回字节 A。断言：
   - `UpdateModelsDev` 成功，替身恰好被请求一次，确认键更新为 11:59:00Z，最近一次尝试为 `succeeded`；
   - `active_models_dev_activated_at` 已改为 11:59:00Z，说明走的是同选择路径；`serving_generation.revision` 仍大于发布头部的
     `UsageRevision`，说明推进来自写在激活函数之后的两个键（B1「写入位置」）。两个键若写进保存与恢复之间，这条断言失败，读取也不会
     重投影；
   - 12:02:00Z 的 `ReadOrBootstrapServingSnapshot` 返回同一发布 ID，头部 `freshness` 为 `stale`，说明走的是对已有快照的普通读取；
     这一行为 `ok`、0 天、没有 `reason`，取自数据库，而不是行内重判得出的 `stale`、30 天；
   - 12:03:00Z 再走一次 `PublishServingSnapshot`，持久发布中的这一行同样为 `ok`、0 天。
2. **失败：** 11:59:00Z 替身返回 HTTP 404，这个状态不重试（`retryablePriceStatus`）。断言：
   - `UpdateModelsDev` 返回错误，替身恰好被请求一次，目录与确认键不变，最近一次尝试为 `failed`、`http_status`，时刻 11:59:00Z；
   - 12:02:00Z 的读取返回同一发布 ID，这一行为 `stale`、30 天、`price_update_failed`，带失败时刻；
   - 重新发布得到相同的行；
   - 随后以替身再返回字节 A 成功更新，读取与重新发布都恢复 `ok`，失败段消失。
3. **降级：** 重复用例 1 的提交，再把时效读取注入点换成返回错误的替身。断言：
   - 读取返回同一发布 ID，头部 `freshness` 为 `stale`，可见状态身份与 revision 的核对都已通过；用量与金额与发布时相同；
   - 注入点恰好被调用一次，而且是在 Subscription 重投影之后；
   - 这一行保留发布时的输入，经 `refreshLockHealth` 在 12:02:00Z 行内重判为 `stale`、30 天，不是 `ok`；
   - 随后正常重新发布，这一行为 `ok`。

   另把注入点换成成功返回、但事实为「没有目录」与「当前内容不可辨认」的替身，各重复一次，断言与上面前三条相同（CARP-ARCH-R5-F3）。

   基线的「只读库打不开」改动的是身份与 revision 核对本身，会让读取失效、走引导构建，验证不到这条降级，不再用作这一用例。
4. **发布里没有这一行：** 发布后把持久发布改写成不含 `price_freshness` 行、其余不变的同日发布（按现有文档格式重算校验和），再做
   用例 1 的提交。断言读取返回同一发布 ID 与发布时的金额，头部 `stale`，健康部分仍没有这一行，时效读取注入点调用 0 次；随后
   `PublishServingSnapshot` 的发布带上这一行，为 `ok`。

四个用例都断言 `usage.PriceHTTPClient` 的调用次数为 0。

另按需求 F-PRICING-2 的两个跨阈值用例分别断言：

- 同日读取跨阈值（时区 UTC，2027-01-08T11:58:00Z 发布、12:02:00Z 读取，其间不提交任何记录）：读取返回这份已发布快照，
  这一行经行内重判为 `stale`、30 天，与 12:02:00Z 的重建相同；revision 未变，所以不调用 `ReadPriceFreshnessFacts`（测试注入
  调用即失败的事实读取）；
- 已发布快照跨阈值（2027-01-07T12:00:00Z 发布、2027-01-10T12:00:00Z 读取）：读取得到 `BuildToday` 的结果，不带健康行；随后一次
  `PublishServingSnapshot` 的这一行为 `stale`、31 天，与该时刻的重建相同；行级样本另以 `refreshLockHealth` 对 01-07 的行在 01-10
  重判，得到同一结果。

两个跨阈值用例同样向 `Service` 注入调用即失败的 HTTP 客户端。

**目录损坏时的桌面（用户决定 2026-12-08）：** 「沿用现有桌面恢复」，不新增出口。以下按主线 `782fbcbd` 核对，v1 与 App 使用的
v2 分开写：

本段的「损坏」指 B2「按入口核对」中让计价读取失败的各行；孤立目录的时刻损坏不影响桌面的用量与发布。

- **v1**（`agentdeck --format json desktop snapshot --wire-version 1`，`cmd/agentdeck/desktop.go:110-120`）：`Build` 照常完成。
  `loadUsage` 的计价错误只让用量部分不可用（`usageErr`，警告 `usage_unavailable`，`partial` 为 true；`internal/desktop/desktop.go:465-466`、
  `634-639`）；健康部分仍经 `loadHealth` → `doctor.Check`（quick）得到，`price_freshness` 与 `usage: error (schema_incompatible)`
  同时在场。命令写出信封，退出 0：用量错误与健康行并存。App 不用这条命令，它只是 CLI 与 #9 的证据入口，不能代替 v2 的证据。
- **v2**（`agentdeck --format json desktop snapshot --wire-version 2`，`cmd/agentdeck/desktop.go:100-108` → `ReadOrBootstrapServingSnapshot`，
  `serving_cache.go:170-204`）：
  - 已有可用发布（同一当地日，B4 第 2 步的各项检查都通过，按发布所含的最近会话数读取，即 App 的请求）：返回这份发布，发布 ID
    不变，金额是发布时的。损坏写入改动了 `price_catalogs` 或 `model_prices`，它们在 serving revision 的触发表中，所以头部
    `freshness` 为 `stale`。发布含可用的健康部分与这一行时，第 2 步的重投影只读目录级字段，不受损坏影响，这一行替换为当前事实，
    例如 `time_missing`，失败另起一段；前提不全时保留发布时的行（第 2 步的两个对照）。
  - 没有可用发布（首次、发布属于前一当地日，或检查不符）：改走 `prepareServingSnapshot(todayOnly=true)` → `BuildToday`
    （`serving_cache.go:203`、`227-234`、`88-136`）。`TodayPresentation` 经计价读取失败，`BuildToday` 把这个错误原样返回
    （`serving_cache.go:112-114`），`prepareServingSnapshot` 也原样返回（232-233），不加包装。命令不输出快照，标准错误为一行
    `runtime_error` 信封（`command` 为 `desktop.snapshot`，`message` 为计价读取的原文，例如 `effective_from` 损坏时的 `time.Parse`
    原文），退出 1。
  - 已有发布、但请求的最近会话数多于发布所含：只读取请求要求完整准备（`serving_cache.go:191-198`），走 `Build`，`usageErr` 在
    `serving_cache.go:235-236` 被包装为 `prepare desktop usage and pricing: …`。实际命令：发布含 6 个会话（`DefaultRecentLimit`）、
    会话总数至少 7 时执行 `agentdeck --format json desktop snapshot --wire-version 2 --recent-limit 7`，标准错误信封的 `message`
    以这个前缀开头，退出 1。App 按发布所含的数量请求，不走这条路径。
- **发布**：`PublishServingSnapshot` 走同一完整构建，返回同一包装错误。扫描轮次的 `publishFinalServing`（`scanruntime/serving.go:499-516`）
  只对 `ErrServingChanged` 重试，其他错误不记录、不外报，这一轮没有发布，已有的发布文件不被覆盖。CLI 上可见的入口是
  `agentdeck --format json desktop refresh-indexes`：扫描本身不读计价，照常完成，命令退出 0，`warnings` 不提发布；随后 v2 读取的
  发布 ID 不变。包装错误因此只能在 Go 层的 `PublishServingSnapshot` 与上一条 v2 命令上断言。
- **App**（`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift`）：`startInitialRefresh`（2800-2831）先以 v2 读取恢复，成功且
  当时还没有快照就安装它；读取失败时静默跳过（`try?`）。这是 App 唯一的 v2 读取。启动刷新与之后的每次刷新都经
  `desktop bootstrap`（`cmd/agentdeck/desktop.go:247-307`），没有发布的轮次按刷新失败处理，`publishFailure`（3495-3526）置
  `.degraded(previous: latestSnapshot, issue:)`，内存中的快照保持不变。提示文案是现有的 `DesktopCopy.refreshFailedShowingPrevious`
  与 `DesktopCopy.firstRefreshFailed`。
- **呈现位置**：提示条 `NoticeStripView` 只在主面板内容中渲染（`MenuBarSurfaceView.swift:608-611`）；健康页以 `HealthDetailView`
  替换这部分内容（339-343），不含提示条。两页共用页头（219、351-380），页头照现有逻辑显示刷新控件与刷新结果。

可断言的状态（#8 原生验收；#9 在 Go 层断言其中的读取与发布）：

| 状态 | v2 读取（CLI 核验） | 金额与过期 | 健康页与时效行 | 主面板提示条 |
| --- | --- | --- | --- | --- |
| 已有发布：损坏之前已有同日发布，损坏之后启动 App | 返回损坏前的发布 ID，头部 `stale` | 发布时的金额 | 可打开；各行来自那份发布，`price_freshness` 经重投影为 `time_missing`，第二个场景带失败段 | 启动刷新没有新发布：「刷新失败 · 正在显示上次数据」 |
| 没有发布：损坏之后首次启动，或发布属于前一当地日 | 退出 1，标准错误为计价读取原文的错误信封，没有发布 ID | 没有金额 | 没有快照，不承诺显示时效行；`doctor` 与 v1 照常给出这一行 | 「首次刷新失败 · 还没有可显示的数据」 |
| 后续刷新失败：在第一行的状态下手动刷新或等待定时刷新 | 发布 ID 与刷新前相同 | App 仍显示内存中的快照 | 与刷新前相同；App 不重新读取，即使期间有新的提交 | 仍为「刷新失败 · 正在显示上次数据」 |

- 最新时效只在 App 的实际入口取得它时可见：重投影后的行只随 v2 的恢复读取（App 启动时）进入 App；计价恢复之前没有新发布，
  运行中的 App 不会刷新出新的这一行。验收按 v2 读取与 App 的实际呈现断言，不用 wire v1 或只合成的行冒充 v2 的证据。
- 提示条只在主面板；健康页没有提示条，只有两页共用的页头（上文「呈现位置」）。验收在主面板核对提示条，在健康页核对检查行。
- 同字节成功更新写入确认键：CLI 的 v2 读取立即把这一行重投影为 `ok`；目录仍损坏、计价仍报错，刷新照样失败。运行中的 App 不重新
  读取，手动刷新后健康页不变；退出并重新启动宿主，启动恢复读取才显示 `ok`。金额与提示条不变。成功更新不保证修复已坏目录（B2）。
- 失败的更新同样只写记录：运行中的 App 不因它或随后失败的手动刷新而重投影。
- 正常、没有损坏的目录不受影响：主金额、未过期时的查看与成员 A 的呈现都按前文，不经这条路径。

### B5 不联网的保证

时效与健康逻辑不引用 `newPriceHTTPClient`、`fetchPriceBody`。每条新增或改动的查看入口由改动它的任务各自断言零 HTTP 调用：
测试向 `Service` 注入一个调用即失败的 HTTP 客户端，并断言调用次数为 0。

| 入口 | 负责任务 |
| --- | --- |
| `price status`（`freshness` 与身份表行）、`price list <标签>` 的身份说明 | #6（时效）、#3（身份说明） |
| `usage summary`、`usage stats`、`usage sessions` 信封顶层的 `price_catalog` 与警告；`usage summary`、`usage stats` 另测 `--no-scan`（`usage sessions` 没有这个标志） | #7 |
| `doctor` 的 `price_freshness` 行；桌面 `Build`、`PublishServingSnapshot`、`ReadOrBootstrapServingSnapshot` 的重投影与行内重判 | #9 |
| `usage stats`、`usage summary` 的 `mapped_models`、`unpriced_models`；调用明细的 `MODEL MAPPING`、`PRICE RULE` 与 `model_resolution`：`session show <id> --tokens`（文本与 JSON）和交互式会话查看器（`session --interactive`、`session show <id> --interactive`）的 TOKENS 区。两处都由 `requestPricingFields(…, true)` 渲染（主线 `pricing_text.go:61`；`session_show_text.go:462`、`session_viewer_data.go:230`），数据都来自 `SessionUsagePage`；`usage sessions` 只列会话汇总，没有调用明细 | #3 |
| 桌面映射组投影 | #4 |

### B6 当前时刻的来源（CARP-ARCH-R2-F1）

基线里，固定 `desktopNow` 与 `time.Local` 管不到以下入口：

- `doctor.Service` 有 `Now` 字段但从不使用，`checkUsage` 用 `usage.New` 建服务时不设 `Now`（主线 `doctor.go:589`）；
- `doctor` 命令（`cmd/agentdeck/main.go:3783`）与桌面 `loadHealth`（`desktop.go:924-927`）构造 `doctor.Service` 时都不传 `Now`；
- `price` 命令的 `withUsage`（`main.go:4603-4614`）与 `usage` 命令的服务（`main.go:4207`）都不设 `Now`；
- `usage summary`、`usage stats` 的窗口取 `time.Now()`（`main.go:4267`、`4296`）；
- 结果信封的 `generated_at` 也取 `time.Now()`（`main.go:4792`、`4821`、`4869`、`4912`）。

`usage.Service.now()` 在 `Now` 为空时读墙钟（`usage.go:495-499`），所以这些入口都读墙钟。设计如下：

- `cmd/agentdeck` 新增唯一的进程时钟 `var commandNow = time.Now`。现有的 `desktopNow` 与 `runClientNow` 改为默认转调它
  （`func() time.Time { return commandNow() }`），测试单独替换它们的写法不受影响。
- 本专题经过的命令入口都取 `commandNow`：
  - 新增 `newUsageService(database, home)`，建服务后设 `Now: commandNow`，`price` 与 `usage` 两处 `withUsage` 都用它；
  - 报告窗口 `resolveUsageRange(..., commandNow(), ...)`，以及 `displayTimezoneName`（`main.go:4589`）；
  - `doctor` 命令构造 `doctor.Service{..., Now: commandNow}`；
  - 上面四处结果信封都用 `commandNow()`。
- `doctor.Service` 新增 `now()`（`Now` 为空时读墙钟）。`checkUsage` 建服务后设 `service.Now = s.now`；`price_freshness` 行以
  `s.now()` 调用 `PriceFreshnessCheck`。
- `desktop.Service.loadHealth` 构造 `doctor.Service` 时传 `Now: s.Now`。`refreshLockHealth` 的时效重判用 `s.now()`（B4）。
  桌面 `Build`、`ReadServingSnapshot` 与扫描进程的发布构建已由 `desktopNow` 与 `CacheNow` 取时刻（C2「时钟」）。
- 默认构建的 `commandNow` 就是 `time.Now`，`doctor` 与桌面在 `Now` 为空时同样读墙钟，所以默认行为不变。带
  `pricingacceptance` 标签的构建在 `init` 中按验收时钟改写 `commandNow` 与 `time.Local`（C2），不再单独改写 `desktopNow`。
- 端到端金标测试 `TestIsolatedEndToEndFlow` 单独替换了 `desktopNow`，被替换后它不再转调 `commandNow`，所以测试要把 `commandNow`
  一并固定为同一时刻，见下文「端到端金标的时钟」。

验证（L2，任务 #6、#7、#9 各自负责所改的入口）：测试把 `commandNow` 固定为 2027-01-07T12:00:00Z，把 `displayLocation` 固定为 UTC。
这个时刻与运行测试时的墙钟不同。播种时用 `usage.Service{Now: 2026-12-09T12:00:00Z}` 经替身 HTTP 下载字节 A，所以只有固定
时钟真正到达入口，才会得到 29 天；读墙钟则得到另一个天数或 `time_in_future`。逐条以 `--format json` 断言：

| 命令 | 断言 | 任务 |
| --- | --- | --- |
| `agentdeck --format json price status` | `data.freshness`：`state=current`、`age_days=29`、`stale_at=2027-01-08T12:00:00Z`；`generated_at` 为固定时刻 | #6 |
| `agentdeck --format json usage summary daily`、`agentdeck --format json usage stats --period today` | 播种 2027-01-06T12:00:00Z 与 2027-01-07T10:00:00Z 各一笔事件，报告只含后者（当日窗口是 2027-01-07，UTC）；信封顶层 `price_catalog.age_days=29` | #7 |
| `agentdeck --format json doctor` | `price_freshness` 行 `status=ok`、`count=29`、`basis_at=2026-12-09T12:00:00Z` | #9 |
| `agentdeck --format json desktop snapshot --wire-version 1` | 健康部分的 `price_freshness` 行同上；此行经 `Build` → `loadHealth` → `doctor.Check` 得到 | #9 |
| `agentdeck --format json desktop snapshot --wire-version 2` | 先以 `desktop.Service{Now: 2027-01-08T11:50:00Z}` 发布（这一行为 `ok`、29 天），再把 `commandNow` 设为 2027-01-08T12:02:00Z 读取：返回同一发布 ID，这一行经 `refreshLockHealth` 重判为 `stale`、30 天。读墙钟时当日窗口不符，会走引导构建 | #9 |

另有包内测试：`doctor.Service{Now: 固定}.Check` 与 `desktop.Service{Now: 固定}.Build` 的这一行同上，`doctor.Service{}` 在 `Now`
为空时仍读墙钟。

归属（CARP-ARCH-R3-F1）：两个成员都要让验收时钟到达各自的 CLI 验收命令，所以 `commandNow`、`newUsageService` 与 `usage` 报告
窗口的接入由先合入的一方加入（成员 B 的 #6、#7，或成员 A 的 #5），另一方复用。`doctor` 与桌面健康重建的接入只有成员 B 需要，
属于 #9。验收分在两处，互不依赖：

- #5 只验收成员 A 用到的三条命令：`agentdeck --format json usage stats --period all --no-scan`、
  `agentdeck --format json usage summary daily` 与 `agentdeck --format json desktop snapshot --wire-version 1`。断言报告的窗口与
  `generated_at`、快照用量部分的 `from` 与 `to` 都取时钟文件的时刻，不断言健康行（属于 #9）。#5 不依赖 #9。
  成员 A 的夹具事件在 2027 年，`--period all` 的上界也取当前时刻；墙钟早于最早事件时，`resolveUsageRange` 把上界改为最早事件
  之后一天（`main.go:4501-4504`），窗口与夹具预期不符，所以这条命令必须由验收时钟到达。
- #8 依赖 #7、#9，在两者合入之后，以带 `pricingacceptance` 标签的构建与验收时钟执行上表五组、共六条命令（第二组是两条报告
  命令；v1 与 v2 各一条），逐条断言表中结果。同一个隔离 HOME，时钟逐组设定：
  1. 播种：29 天场景（经真实 `UpdateModelsDev` 在 2026-12-09T12:00:00Z 确认字节 A）、成员 B 自己的合成 Codex 会话文件（两笔事件，
     2027-01-06T12:00:00Z 与 2027-01-07T10:00:00Z）与时钟 2027-01-07T12:00:00Z。以这个时钟执行第一至第四组；
  2. `agentdeck acceptance set-clock --at 2027-01-08T11:50:00Z`，执行 `agentdeck --format json desktop refresh-indexes`，完成一轮
     扫描与发布；随即以第五组的 v2 命令记下发布 ID，这一行为 `ok`、29 天；
  3. `agentdeck acceptance set-clock --at 2027-01-08T12:02:00Z`，执行第五组的 v2 命令：发布 ID 与第 2 步相同，这一行为 `stale`、
     30 天。

  第 2 步的读取只是记下发布 ID 的准备，不是第六条命令。时钟没有到达读取时当日窗口不符，第 3 步会走引导构建，发布 ID 随之不同。

**端到端金标的时钟（CARP-ARCH-R6-F1）：** `gui-json-contract.json` 由 `TestIsolatedEndToEndFlow`（主线
`cmd/agentdeck/e2e_test.go:30`）重新生成（B3「JSON 位置」）。`commandNow` 在主线上不存在，是本专题新增的；这个测试在 `34-41`
只固定了 `runClientNow`（2026-07-14T00:00:00Z）与 `desktopNow`（2026-12-02T13:00:00Z），并在 `t.Cleanup` 中恢复。接入
`commandNow` 之后，测试里的命令读两个时钟：

| 命令（主线 `e2e_test.go` 行） | 当前时刻取自 |
| --- | --- |
| `usage summary`、`usage stats`（两次）、`usage sessions`（175、176、178、193，都在 `price update` 之前） | `commandNow`，经 `newUsageService` |
| `price update`（204）：获取、导入与激活时刻，以及 B1 的确认键与最近一次尝试 | `commandNow`；`UpdateModelsDev` 与它调用的 `importParsedCatalog` 取 `s.now()`（主线 `price_update.go:51`、`133`、`186`） |
| `price status`（211） | `commandNow`；`PriceStatus` 取 `s.now()`（主线 `usage.go:2665`） |
| `desktop snapshot --wire-version 1`（235）的健康部分 | `desktopNow`（主线 `desktop.go:97`），经 `loadHealth` 传给 `doctor.Service` |
| `doctor --full`（271） | `commandNow` |

只固定 `desktopNow` 时，墙钟进入金标：

1. 三个报告在 `price update` 之前运行，当前目录是内置快照，依据为内置 `retrieved_at` 2026-11-30T14:26:17Z
   （主线 `internal/usage/model-prices.json:9`）。墙钟过了 2026-12-30T14:26:17Z 就是 `stale`，`warnings` 追加 `price_catalog_stale`。
   金标只记结构：空数组记作 `[]`，非空数组记元素的结构（`jsonValueSchema`，主线 `e2e_test.go:669-671`），于是
   `assertCommandContracts`（`698-713`）失败。
2. `price update` 以墙钟写入确认时刻，桌面却在 2026-12-02T13:00:00Z 判定：依据晚于当前时刻，这一行为 `warning`
   （`price_catalog_age_unknown`，原因 `price_catalog_time_in_future`，B2、B4）；`doctor --full` 以墙钟判定为 `ok`。重新生成会把
   这条警告的结构固化进 `desktop.snapshot` 的金标，与同一测试的 `doctor` 矛盾。

做法：

- 在 `34-41` 同一处把 `commandNow` 固定为 2026-12-02T13:00:00Z，与 `desktopNow` 共用一个时刻值，在同一个 `t.Cleanup` 中恢复；
  `runClientNow` 保持 2026-07-14T00:00:00Z。取 `desktopNow` 的时刻，是因为主线为 Antigravity 观测视图把它固定在这里（提交
  `7a5a34fe`），改动它会牵动那组断言。`price update`、`price status`、`desktop snapshot` 与 `doctor --full` 由此共用同一时刻。
- 这个时刻在主线上核对过：不早于内置 `retrieved_at`，且在其后 720 小时内，所以 `price update` 之前的内置目录为 `current`；
  激活时刻不早于内置获取时刻，`price update` 下载的目录随即成为当前目录（`modelsDevUserFirst`，主线 `catalog_rows.go:67-69`、
  `101-104`），之后三条命令都是 0 天、`basis_at` 为这个时刻。它晚于测试的全部夹具时刻（2026-07-14 的运行与事件、2026-11-20 的
  Antigravity 观测、`price list --at` 的 2026-11-27）。`usage stats` 用显式的 `--from`、`--to`，不带周期的 `usage summary` 取全部
  事件（主线 `usage.go:3016-3018`），当前目录的选择不看当前时刻（`catalog_rows.go:91-104`）；随之固定的只是这些命令记录与计价读取用的
  当前时刻（如 `openPricingRead(ctx, s.now())` 的截止时刻），与桌面相同。主线 `doctor.Service` 的 `Now` 从不使用
  （`doctor.go:67`），所以 `doctor --full` 读到固定时刻只影响新增的这一行。
- 金标只记结构，状态写错而结构相同时照样通过，所以各任务在这个测试里另断言值：#7 断言 `price update` 之前三个报告的信封顶层
  `price_catalog.state` 为 `current`、`warnings` 不含 `price_catalog_stale`；#6 断言 `price status` 的 `data.freshness` 为
  `current`、`age_days` 为 0、`basis_at` 为 2026-12-02T13:00:00Z；#9 断言 v1 健康部分与 `doctor --full` 的这一行都为 `ok`、
  没有 `reason`、`basis_at` 同为这个时刻。
- 归属：固定 `commandNow` 由 #6 加入；`commandNow` 由 #5 先引入时，这一处仍由 #6 加。#6 写入 B1 的确认时刻并输出 `price status`
  的时效；会随日期变化的报告 `price_catalog`（#7）与时效行（#9）都依赖 #6；#5 不重新生成这份金标。#3、#4 在 #6 之后合入时
  沿用这个时钟；在 #6 之前合入时，测试里还没有本专题随日期变化的输出，照常生成，不引入也不依赖它。
- 内置快照更新后（主线 `bundled_catalog_gen_test.go:43` 固定了当前的获取时刻），`retrieved_at` 移出上述范围时这些断言直接失败，
  届时一并调整这个共用的时刻，并核对 Antigravity 观测的断言。D 节第 11、14 行有四个既有测试固定在同一时刻，届时一起调整。

另有以固定时刻生成、健康部分会多出这一行的产出，由 #9 重新生成。#4 为计价项的新键也会重新生成这三份文件，见 A3：

| 产出 | 重新生成 | 时刻 | 健康汇总：主线 → #9 之后 |
| --- | --- | --- | --- |
| `desktop/fixtures/v1/snapshot-complete.json` | `AGENTDECK_UPDATE_FIXTURES=1 scripts/run-go-test.sh ./internal/desktop -run TestCanonicalFixturesAreReproducibleProducerOutput`（主线 `internal/desktop/fixtures_test.go:31`；`desktop/fixtures/v1/README.md:18`） | `fixtureNow`，2026-08-13T10:00:00Z（`fixtures_test.go:23`） | `degraded`、`healthy: false`、`problems` 3、`warnings` 3、`errors` 0 → `problems` 4、`warnings` 4，其余不变 |
| `desktop/fixtures/v1/snapshot-empty-client.json` | 同上 | 同上 | `degraded`、`healthy: false`、`problems` 1、`warnings` 1、`errors` 0 → `problems` 2、`warnings` 2，其余不变 |
| `cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json` | `AGENTDECK_UPDATE_SNAPSHOT_PERFORMANCE_FIXTURE=1 scripts/run-go-test.sh ./cmd/agentdeck -run '^TestSnapshotPerformanceContractSyntheticCorpus$'`（主线 `cmd/agentdeck/testdata/snapshot-performance/README.md:13-15`；测试在 `snapshot_performance_contract_test.go:327`，写出在 `1289-1292`） | `snapshotPerformanceNow`，2026-08-13T10:00:00Z（同文件 `:34`） | `healthy`、`healthy: true`、`problems` 0、`warnings` 0、`errors` 0 → `degraded`、`healthy: false`、`problems` 1、`warnings` 1 |

汇总规则（CARP-ARCH-R7-F3）以主线 `Report.add` 为准（`internal/doctor/doctor.go:670-685`）。报告初始为 `healthy`（`installation.go:23-27`）；
每个非 `ok` 行使 `problems` 加一，并把 `healthy` 置为 false；`warning` 行另使 `warnings` 加一，没有 `error` 时状态记为 `degraded`。
三份文件都没有 `error` 行，所以新增的 `warning` 行使 `problems` 与 `warnings` 各加一，`errors` 不变。前两份原本就是 `degraded`，
第三份由 `healthy` 变为 `degraded`。新行位于 `prices` 之后、`sessions` 之前。

两份 v1 夹具的新行带 `"action_kind": "update_prices"`，而主线独立校验器 `desktop/fixtures/v1/verify.swift` 的 `HealthActionKind`
只有四个值，并且严格解码。#9 在其中加入 `update_prices`，重新生成后按 `desktop/fixtures/v1/README.md:36-41` 对五份 v1 夹具运行它，
退出码须为 0（B4「词表与白名单」，CARP-ARCH-R7-F1）。

同一测试生成的其余产出不变：

- `snapshot-partial.json` 与 `snapshot-schema-ahead.json` 打不开数据库，`doctor` 在 `database` 行之后直接返回（主线 `doctor.go:105-115`），
  没有 `usage` 与 `prices` 行，也就没有这一行；
- `subscription-antigravity.json` 只有订阅部分。

这两处测试不执行 `price update`，当前目录是内置快照。生成时刻早于内置 `retrieved_at`，按 B2、B4，这一行为 `warning`（原因
`price_catalog_time_in_future`）。这是该时刻下的正确输出，不随运行日期变化，所以不改这些测试的时刻。性能合同测试不断言健康部分：
`assertCompleteDesktopRefresh`（主线 `snapshot_performance_contract_test.go:1033-1036`）只检查刷新的 `partial`、`warnings`，以及用量、
会话是否成功；辅助函数 `captureSnapshotPerformanceReference`（`1043` 起，测试在 `344`、`372`、`394` 调用）只在 `1056-1058` 检查快照的
`partial`。健康部分只经 `360` 的逐字节比对进入这个测试，所以除这份金标外，它的断言都不变。
以这三份产出断言健康部分的测试都按检查名查找，不断言汇总计数（D 节「检索过、确认不受影响的类别」）。

各任务的验收责任（TASKS-R1-F1 与 ARCH-R3-F1 已独立关闭，这里不增加任务之间的依赖）：

| 任务 | 负责 | 层级 |
| --- | --- | --- |
| #5 | 上述三条成员 A 命令 | 带标签构建的定向测试 |
| #6 | 第一组 `price status`：固定时钟下的 `freshness` 与 `generated_at`；目录损坏时文本与 JSON 保持基线报错、退出码 1（B3）；激活时刻的回退、孤立目录经 `priceHistory` 的错误（B2「按入口核对」）；`TestIsolatedEndToEndFlow` 固定 `commandNow` 并断言 `price status` 的时效值（「端到端金标的时钟」） | L2 |
| #7 | 第二组两条报告命令：窗口、`generated_at` 与 `price_catalog`；三个报告按各自的实际查询，在各类损坏下报错或照常成功（B2「按入口核对」）；端到端测试中 `price update` 之前三个报告的 `price_catalog` 值 | L2 |
| #9 | 第三至第五组：`doctor`、v1、v2 的这一行；目录损坏时 quick 与 full `doctor` 的时效行、v1 的健康部分；v2 的已有发布、冷启动原错与完整构建包装错误三条读取；重投影的前提与两个对照（B4）；端到端测试中 v1 与 `doctor --full` 的这一行，以及两类固定时刻产出的重新生成 | L2 |
| #8 | 在 #7、#9 合入之后按「归属」的三步时钟执行五组六条命令；在原生隔离宿主上验收健康页场景与 B4「目录损坏时的桌面」的三种 App 状态 | 带标签构建的命令验收与人工验收 |

## C. 原生验收宿主（CARP-TASKS-R1-F1）

本节只是验收设计，未在本机执行；现阶段不安装、不注册，也不操作真实的 App Group。执行时遇到系统授权提示、容器已被占用，或自动化
完成不了某一步，按下文各处写明的方式停下或交给用户；下列未验证条件如实列出。

### C1 两种宿主

| 用途 | 入口 | 是否注册 Widget |
| --- | --- | --- |
| 成员 B 的健康页（只需菜单栏） | 现有 `scripts/run-macos-acceptance-app.sh`，新增 `--test-home <目录>`，使用已播种的隔离 HOME（任务 #8 实现） | 否：脚本删除 `Contents/PlugIns`，不进入 Widget 画廊 |
| 成员 A 的菜单栏悬停、主金额说明与 Widget 可信度小号、中号、大号 | 新脚本 `scripts/run-macos-widget-acceptance.sh`（任务 #5 实现）；这个宿主同时运行菜单栏 | 是：保留已签名的 Widget 扩展 |

两个成员各用自己的入口，互不依赖。`--test-home` 只接受 `/private/tmp/agentdeck-menubar-acceptance.` 前缀下、属主为当前用户、
权限 0700 的目录，与 Debug 宿主接受的隔离 HOME 前缀一致；不给时行为与现在相同（新建空 HOME）。

成员 B 的宿主同样用带 `pricingacceptance` 标签的内嵌 helper 构建（任务 #8），因为生成端要读验收时钟。启动宿主之前，对隔离 HOME
执行 `agentdeck acceptance seed-freshness --scenario <F-PRICING-2 场景>`，按场景原值写入目录行、B1 的两类键与验收时钟
（C2「时钟」）。带标签与默认构建的差别只有 C2 列出的几项，时效判定、发布与读取都走产品路径。两个成员各自新增带标签的文件；
`acceptance` 父命令、`AGENTDECK_GO_TAGS` 与 helper、App 两端的验收时钟由先合入的一方加入，另一方复用；Widget 一端只有成员 A 需要。

**成员 B 的播种与更新入口（CARP-TASKS-R3-F1）：** 两条命令都只在带标签的构建中存在，只接受与 `--test-home` 相同前缀、属主与
权限的 HOME，不依赖成员 A 的 `seed-pricing`、夹具身份表或夹具凭据字段。

- `seed-freshness --scenario <场景>`：
  - 把带标签文件内置的合成 models.dev 字节 A 写到 `<HOME>/.agentdeck-acceptance/models-dev-a.json`。字节 A 能被 `modelsDevCatalog`
    解析，摘要不同于内置快照，其中模型 M 的输入与输出费率非零；
  - 按场景的确认时刻，以返回字节 A 的本地替身 `http.Client` 调用真实的 `UpdateModelsDev(ctx, "", client)`，确认键与成功记录由
    更新服务自己写入；文件导入的场景改用 `UpdateModelsDev(ctx, path, nil)`。场景里的失败同样经替身（HTTP 404 或连接错误）调用一次，
    由更新服务写入失败记录。只有更新服务写不出的场景值（例如升级前没有确认记录的旧数据）才直接写入；
  - 写入成员 B 自己的合成 Codex 会话文件（`<HOME>/.codex/sessions/…`）：普通响应，模型 M，固定 token 数，没有夹具字段。事件时刻
    按场景给出：损坏场景在验收时钟的当地日内，主金额因此含这笔；B6 场景为两笔（B6「归属」）；
  - 输出这笔事件的预期金额（按字节 A 的费率算出，非零）并写入验收时钟。
- `agentdeck acceptance price-update --respond <文件|status:404|error:network>`：以同一种本地替身调用真实的 `UpdateModelsDev`，
  更新时刻取验收时钟，输出替身被请求的次数。同字节成功即 `--respond <HOME>/.agentdeck-acceptance/models-dev-a.json`。

更新确实成功、revision 推进并且可见，按以下各项判定：

- 命令退出 0，替身恰好被请求一次；
- `agentdeck --format json price status` 的 `data.freshness.confirmed_online_at` 等于验收时钟，`last_update.outcome` 为 `succeeded`；
- 随后的 v2 读取发布 ID 不变、头部为 `stale`，说明发布后 revision 已变；这一行按新事实重投影（B4 第 2 步，前提都成立时）。

失败时命令退出 1，`last_update.outcome` 为 `failed`，`error_class` 为 `http_status` 或 `network`，`at` 是验收时钟；v2 读取的
头部同样为 `stale`，这一行带失败段。目录损坏时 `price status` 本身报错，改用 `doctor` 的这一行核对。重试修不好已损坏的目录行，旧发布也不一定有
这一行（B4）。

### C2 Widget 验收脚本

- **身份：** 用 `AGENTDECK_APP_CONFIGURATION=Debug` 构建，只接受 Debug 身份：应用 `com.kitdine.agentdeck.debug`、扩展
  `com.kitdine.agentdeck.debug.widget`、App Group `<TEAM>.group.com.kitdine.agentdeck.debug`。读到其他身份即退出，绝不动发布版身份与容器。
- **签名：** 只用团队签名（`AGENTDECK_ACCEPTANCE_SIGN_IDENTITY`，或钥匙串中第一个 Developer ID / Apple Development 身份），先签扩展、
  再签应用，并保留构建产物中的 entitlements（`codesign -d --entitlements` 取出后回签）；没有 Team ID 即退出。ad-hoc 签名会让扩展读
  App Group 时被 TCC 拦截，显示「无法读取小组件数据」。签名后运行现有 `scripts/check-widget-sandbox.sh`。
- **放置与注册：** 副本放在已忽略的 `apps/macos/build/widget-acceptance/`。注册检查分两种模式（CARP-ARCH-R2-F3），都由
  `scripts/check-macos-widget-registration.sh` 执行，候选路径为验收副本中的扩展：
  - 现有脚本只在 `pluginkit` 列出的扩展路径恰好一条且等于候选时退出 0；空清单与其他路径都退出 1。这是注册后的检查，发布工作流
    （`release.yml`、`cask-recovery.yml`）照旧使用，不改它的默认行为。
  - 任务 #5 新增 `--before-registration`：清单为空，或只有候选路径（上一次验收留下的注册）时退出 0；出现任何其他路径都退出 1，
    并打印清单。注册前用这个模式；退出 1 就停止并请用户处理，不自动注销别人的注册（同一 bundle ID 的多个构建会让 Widget 意图元数据
    过期，出现骨架占位）。
  - 注册验收副本之后用默认模式，必须恰好得到候选这一条。
  - 脚本新增 `AGENTDECK_PLUGINKIT`，默认 `/usr/bin/pluginkit`，与 `unregister-macos-bundles.sh` 的 `AGENTDECK_LSREGISTER` 同一做法。
    新测试 `scripts/test-macos-widget-registration.sh` 用替身输出逐一断言两种模式的退出码：

    | `pluginkit` 列出的路径 | 注册前模式 | 注册后模式 |
    | --- | --- | --- |
    | 无 | 0 | 1 |
    | 只有候选 | 0 | 0 |
    | 只有其他路径 | 1 | 1 |
    | 候选与其他路径 | 1 | 1 |
- **隔离 HOME：** `mktemp -d /private/tmp/agentdeck-menubar-acceptance.XXXXXX`，权限 0700；宿主以 `AGENTDECK_TEST_HOME` 启动，
  helper 只读写这个 HOME。
- **带标签的 helper：** 构建时给内嵌 helper 加 `-tags pricingacceptance`（任务 #5 为 `build-macos-app.sh` 增加可选的
  `AGENTDECK_GO_TAGS`，默认空，发布构建不设）。带标签的构建多出三样东西，默认构建都没有：
  - `agentdeck acceptance seed-pricing --fixture <F-PRICING-1|F-PRICING-3|F-PRICING-3-complete|unproven>`：只在 HOME 匹配上述前缀且
    状态根为空时运行，按夹具原值写入合成的 Codex 会话文件（`<HOME>/.codex/sessions/…`）、夹具身份表
    （`<HOME>/.agentdeck-acceptance/model-identities.json`）与该夹具的验收时钟；
  - 解析器在会话设置里读一个夹具字段 `agentdeck_acceptance_credential`，写成请求事实的 `Channel`；身份表加载器读上面的夹具表；
  - 验收时钟的读取与 `agentdeck acceptance set-clock`（见下）。

  事件经正常扫描入库，后续计价、缓存与投影都走产品路径。不直接写数据库：来源文件不存在的事件会被扫描清除。默认构建下
  `agentdeck acceptance` 是未知命令、夹具字段被忽略，由任务 #5 的定向测试断言。
- **时钟（限定夹具的验收时钟）：** 不平移数据，不改系统时间，也不新增环境变量。播种命令把夹具时钟写进
  `<HOME>/.agentdeck-acceptance/clock.json`：`{"schema_version": 1, "now": "<夹具时钟>", "time_zone": "UTC"}`；`time_zone` 省略时
  沿用系统时区，供「本机时区」那一遍核对。需要第二个时刻的场景用 `agentdeck acceptance set-clock --at <instant>` 改写。
  文件不存在时一切照旧；存在但校验失败时 helper 报错、App 启动失败，不悄悄回退到墙钟。三个使用者各从现有注入点接入：
  - helper（生成端）：带标签文件的 `init` 在 HOME 通过与 `--test-home` 相同的前缀、属主与 0700 检查后读文件，设置进程时钟
    `commandNow`（B6），并把 `time.Local` 设为文件中的时区。`commandNow` 经 B6 列出的入口到达 `price` 命令、`usage` 报告窗口、
    `doctor` 与桌面健康重建；`desktopNow`（`cmd/agentdeck/desktop.go:25`）默认转调它，再流到 `desktop.Service.Now` 与
    `scanruntime.Client.Now`，后者经请求的 `CacheNow` 让扫描进程的发布构建使用同一时刻（`scanruntime.go:717-729`、
    `serving.go:266-269`）。带标签的构建写入不同于墙钟的时钟文件后，#5 执行 B6「归属」列出的成员 A 三条命令，#8 在 #7、#9 合入后执行 B6 验证表的
    五组、共六条命令，各自断言（CARP-ARCH-R3-F1）。时钟本身由先合入的一方实现，另一方复用。扫描进程是同一个带标签的二进制、同一个 HOME，时区也一致，所以 `ReadServingSnapshot` 的时区与当日窗口
    校验照常成立。
  - App（消费端，菜单栏）：只在 Debug 构建（`#if DEBUG`）且 `debugTestHome` 给出隔离 HOME 时读同一个文件，把固定时刻传给现有的
    `MenuBarViewModel(now:)` 与 `DesktopRefreshCoordinator(wallNow:)`（`EmbeddedHelperRunner.swift:2772`），并设置进程内的
    `NSTimeZone.default`。本专题新增的、取决于当前时刻的菜单栏格式化（悬停日期是否写年份、失败时刻）都从 `MenuBarViewModel`
    的时钟取值，不用 `Date()` 默认参数。宿主经现有的 `open -n --env AGENTDECK_TEST_HOME` 得到隔离 HOME，时钟在文件里；
    隔离模式下内嵌 helper 只拿到 `HOME`、`LANG`、`LC_ALL`、`PATH`（`AgentDeckApp.swift:145-147`），`TZ` 本来就传不到 helper。
  - Widget（消费端）：扩展由系统启动，不继承任何环境，只读 Debug App Group 容器。桥接时把时钟文件与快照一起写进容器
    （`acceptance-clock.json`）。Debug 构建的扩展读到它时，把固定时刻传给构造 `WidgetSurfaceModel` 的 `now`（`WidgetViews.swift:287`、
    `WidgetTimeline.swift:188`；可信度视图的 `aging`、`old` 标记按它计算，`WidgetDomain.swift:331-337`），并设置 `NSTimeZone.default`。
    时间线条目的 `date` 与刷新策略仍用系统时刻：WidgetKit 按条目日期安排显示，未来日期的条目在那之前不会出现。
  - 发布产物：Go 默认构建没有带标签的文件；Release 与 Perf 配置不定义 `DEBUG`（`project.pbxproj` 已核对，Perf 只定义
    `AGENTDECK_PERF`），这几段 Swift 代码不进入发布产物。
- **跨年与跨阈值：** F-PRICING-3 按夹具原值 2027-01-02T12:00:00Z 渲染，悬停中的跨年日期直接按需求原文核对。F-PRICING-2 的
  两个跨阈值用例（任务 #8）都把验收时钟的 `time_zone` 写明为 `UTC`，helper 与 App 都按它设定进程时区，当地日与宿主的系统时区无关。
  读取结果用带标签 helper 执行 App 恢复时调用的同一条命令 `agentdeck --format json desktop snapshot --wire-version 2` 取得，
  输出带发布 ID；同一时刻的重建用 `agentdeck --format json desktop snapshot --wire-version 1`（只构建、不发布）取得。这个命令
  不给 `--format json` 时报 `desktop snapshot requires --format json` 并退出（`cmd/agentdeck/desktop.go:76-78`）。
  - 同日读取跨阈值：时钟 2027-01-08T11:58:00Z 启动宿主，等发布后健康页为 `current`、29 天、带失败段，用读取命令记下发布 ID，
    退出宿主，`set-clock --at 2027-01-08T12:02:00Z`。这时读取输出的发布 ID 与 11:58:00Z 那次相同，证明读到的是已发布快照；这一行
    经行内重判为 `stale`、30 天、带失败段，与重建相同。再启动宿主截图。两个时刻都在 UTC 正午前后，不靠近日界。
  - 已发布快照跨阈值：时钟 2027-01-07T12:00:00Z 启动宿主，等发布后为 `current`、28 天、带失败段，退出宿主；
    `set-clock --at 2027-01-10T12:00:00Z`。旧窗口的发布失效，读取输出不是 01-07 那次发布（发布 ID 不同），没有健康行，警告含
    `health_unavailable`（`BuildToday`）；重建为 `stale`、31 天、带失败段。再启动宿主，正常刷新之后健康页与重建相同。
- **进入 App Group：** 宿主把快照写到 `<HOME>/app-group/`，不写真实容器。扩展只读 Debug App Group 容器，所以需要桥接，并先确认
  没有别人在用这个容器：
  - 运行中的 Debug 身份应用只能是验收副本路径下的宿主（按 bundle ID 查询，例如 `lsappinfo find bundleid=com.kitdine.agentdeck.debug`），
    注册检查只有验收副本；任一不满足就停止，请用户处理；
  - 把 `~/Library/Group Containers/<TEAM>.group.com.kitdine.agentdeck.debug/` 中现有的快照与时钟文件备份到隔离根，
    记下 SHA-256，再在同一目录内写临时文件、改名替换（原子），然后用宿主的 `--reload-widget-timelines` 刷新时间线；
  - 之后每次写入与最后恢复之前，先确认容器里的文件仍是本脚本上一次写入的内容（第一次为备份时的内容）。不一致说明另有写者，
    立即停止，不再写入也不恢复，把两份摘要报告给用户。

  只动这个 Debug 容器中的快照与 `acceptance-clock.json` 两个文件。
- **怎样证明系统真的渲染了：**
  - 注册：注册后模式的 `check-macos-widget-registration.sh` 退出 0，即 `com.kitdine.agentdeck.debug.widget` 只有一条注册，路径指向
    验收副本；
  - 签名与容器归属：`codesign -dv` 的 TeamIdentifier 与 App Group 前缀一致；桥接后容器中快照的 SHA-256 等于 `<HOME>/app-group/` 中的源文件；
  - 渲染：在桌面添加小号、中号、大号「可信度」Widget 并截图，截图中出现只属于夹具的文字（例如 `acme-route-alias`、
    「映射 1 · 未计价 2」），这些文字不可能来自真实数据。自动化完成不了添加 Widget 时（以往记录中 computer-use 操作不了 Widget
    编辑器，本次在当时确认），由用户添加；截图时系统弹出屏幕录制授权提示，由用户处理后继续。
- **场景：** F-PRICING-1；F-PRICING-3（多段、四行预算）；F-PRICING-3 的完整变体（信息底色、没有结尾句、没有供应商分区）；
  没有映射（`unproven`）。中文大号在原生字体下放不下时，核对是否按 ux/widget.md 规则 9 整组回退。
- **清理：** 移除桌面上的验收 Widget（自动化做不到时由用户移除）；退出宿主；只注销验收副本路径（`lsregister -u`、`pluginkit -r`）；按上面的摘要核对后，
  把备份的 Debug 容器快照与时钟文件恢复原状（原来没有就删除）；删除隔离根。只有出现骨架占位且报 `Failed to instantiate` 时，
  才需要重启 `chronod`、`linkd`；这会影响本机所有 Widget，超出隔离范围，遇到时先报告再定。

未验证条件：脚本与验收时钟都未实现、未在本机运行。`pluginkit` 能否注册 `apps/macos/build/` 下的副本、`lsappinfo` 查询的输出形式、
扩展进程中设置 `NSTimeZone.default` 是否作用于 WidgetKit 视图的日期格式、Widget 的刷新时机与定时刷新的实际间隔，都要在第一次运行时
确认并写入验收记录。已核对的是代码路径：时钟注入点、隔离模式下 helper 的环境、Debug 与 Release、Perf 的编译条件。

### C3 历史副本对账

金额、计价数量与额度资格的对照在已批准的历史副本上做，不进宿主，按 requirements.md 成员 A 验收第 4 条分类计数（任务 #5）。
本设计阶段不读取、不复制这份副本；下列步骤在实施时执行。导出与比对只读核心库，只经 `usage` 包，不调用报告、`price status` 或
`doctor`。所以成员 B 是否已合入不影响它们；样本范围只由来源集合与已入库的事件决定，与本机时钟无关。

**来源集合（CARP-TASKS-R1-F1）：** 主控派发 #5 时给出两个已批准的会话来源目录，或与之等价的显式文件集合。只有其中的 2,226 个
来源文件属于对账范围。路径与已有的参考摘要（如果有）都由派发说明给出，本文不记录路径，也不写摘要值。

1. **来源清单：** 对来源集合中的每个文件取 SHA-256，按「来源目录标识/相对路径」排序，生成每行「路径、空格、SHA-256」的清单，
   记录文件数与清单本身的 SHA-256。
   - 文件数不是 2,226 就停止，向主控报告。
   - 派发说明带有可信的参考摘要时才比对，不符就停止；没有参考摘要时，这次结果作为首次观察写入验收记录，不当作已核对。
2. **计算环境：** 每次计算用一个新的隔离 HOME，以 APFS 克隆（`cp -c -R`）把两个来源目录放到 HOME 中扫描器读取的对应位置，
   原副本只读。AgentDeck 的数据库、缓存与运行状态随 HOME 新建，不在来源清单之内，也不参与清单比对。
   - 基线：#5 实现时的合并基（`782fbcbd` 或更新的主线）的默认构建；候选：#5 送审提交的默认构建。记录两者的提交 SHA、二进制
     SHA-256 与内置目录版本。成员 B 是否已在合并基中，只决定基线是哪个提交，不改变来源、窗口与计算时刻。隔离 HOME 里没有用户
     目录，计价只用内置目录。
   - 每个 HOME 先运行 `agentdeck usage scan`。
   - 窗口：第一次基线扫描后运行 `TestPricingReconcileWindow`（第 3 步的公共部分）。它只读核心库全部 `usage_events.event_at`，
     报告最早与最晚事件的 UTC 日期，起始日期与结束日期分别取这两个日期。之后每次导出都用这组日期；窗口来自已入库的事件，不读
     本机时钟。
   - 计算时刻：显式给出，都不早于结束日期次日 00:00:00Z（早于它的导出被拒绝）。第一次比对两边用同一个计算时刻 T1；候选另用更晚的
     T2 复算（第 6 步）。
3. **导出（CARP-ARCH-R3-F2）：** 基线没有输出逐事件键与计价依据的命令，报告 JSON 只有聚合值；`PriceInvocations` 的
   `Subscription.Channel` 与 `PricedModel` 是计价结果，还原不出依据。导出由两份带 `//go:build agentdeck_acceptance` 标签的测试
   文件组成，默认构建与普通测试都不包含：
   - 公共部分 `internal/usage/pricing_reconcile_export_acceptance_test.go`：列序与格式、身份键、校验、写入与读回、比对、分类与汇总、
     合成对照，以及 `TestPricingReconcileWindow`、`TestPricingReconcileExport`、`TestPricingReconcileCompare`、
     `TestPricingReconcileExportControls`。基线与候选逐字节相同，记录它的 SHA-256；
   - 版本适配 `internal/usage/pricing_reconcile_adapter_acceptance_test.go`：只实现 `reconcileAdapt(ctx, service, from, to)`，在同一
     只读事务中逐事件给出各列。基线一份，只读主线内部接口；候选一份，在相同的列之外填候选专有列。两份各记录 SHA-256。基线在干净
     检出中只加入这两个文件，不改生产代码。合并基不是 `782fbcbd` 时，先在合并基上编译基线适配，编译不过就按合并基改写并记录。

   `TestPricingReconcileExport` 的输入是环境变量：状态根、HOME、起止 UTC 日期、计算时刻、输出文件；缺一项就跳过。它以只读方式
   打开核心库（`store.OpenReadOnly`），建 `usage.New(core, home)`，把 `Now` 设为计算时刻，交给适配。基线适配的读取路径与
   `PriceInvocations` 相同：`openPricingRead(ctx, now)` → `visit(InvocationPricingFilter{From, To})` → 每个事件 `priceDetailed`
   （主线 `request_pricing.go:171-193`、`251-257`、`263-312`）。它另外读 `visit` 交出的 `storedEvent` 与路由归因，这些是
   `evaluateCatalog` 实际读的依据（`catalog_pricing.go:354-366`）。`From` 为起始日期 00:00:00Z，`To` 为结束日期次日 00:00:00Z
   （不含），与 `TZ=UTC` 下 `usage stats --from <起始> --to <结束>` 的窗口相同：`--to` 含当天，`resolveUsageRange` 给它加一天
   （主线 `main.go:4456-4460`），`visit` 的上界同样不含（`request_pricing.go:283-287`、`307`）。

   **列与来源：** 每个事件一行，制表符分隔、LF 结尾，按身份键排序；字段里的反斜杠、制表符与换行都转义。文件头记录格式版本
   `agentdeck-pricing-reconcile/1`、适配名、窗口、计算时刻、知识截止、规则集摘要与行数。

   | 列 | 含义 | 基线（`782fbcbd`）来源 |
   | --- | --- | --- |
   | `key` | `client`、NUL、`event_key` 拼接后的 SHA-256，固定 64 个十六进制字符 | 公共部分计算，不输出原始 `event_key` |
   | `client`、`event_at` | 客户端；调用时刻（UTC，秒） | `storedEvent.Client`；`visit` 解析出的时刻 |
   | `raw_model` | 日志原始标签 | `storedEvent.Model`，即 `ObservedModel` |
   | `activity` | 活动标记 | 依据的 `Activity`。依据与 `evaluateCatalog` 取法相同：Antigravity 取 `antigravityPricingEvidence`，其余取请求事实的 `Pricing` |
   | `actual_model` | 这笔响应自己的实际模型证据 | 依据的 `ActualModel`。Codex 解析器从不写它（A2），真实数据中应为空 |
   | `explicit_channel` | 与响应绑定、明写的凭据渠道 | 依据的 `Channel` |
   | `chatgpt_marker` | ChatGPT 标记 | 依据的 `ChatGPT` |
   | `route_provider`、`route_quality`、`route_reason`、`route_third_party` | 路由归因的提供方、质量与原因；是否为有效第三方路由 | `priceForEvent` 返回的 `eventAttribution`；`validThirdPartyRoute`（`request_pricing.go:378-380`） |
   | `priced_model` | 计价所用的模型 | `InvocationPricing.PricedModel` |
   | `status`、`currency`、`amount`、`known_amount` | 计价状态、币种、金额（不完整时为 `null`）、已知小计 | `APIEquivalent` 的 `Status`、`Currency`、`Amount`、`KnownAmount` |
   | `billing_channel` | 计费渠道，含推定 | `Subscription.Channel`（`catalogSubscription`，`catalog_pricing.go:538-570`） |
   | `plan_status`、`plan_activity`、`quota_eligibility`、`quota_reason`、`policy_id` | 订阅侧结果、额度资格与理由、命中的政策 | `Subscription` 的同名字段 |
   | `free_policy_hit` | 免费政策真实命中 | `Subscription.Status == "free_activity"`。只有 Guardian 免费分支写这个值（`catalog_pricing.go:391-400`）；`policy_id` 也会写长上下文豁免（`420-424`），不能单独代表免费 |
   | `reasons` | 原因码，排序后以逗号连接 | `InvocationPricing.Reasons` |
   | `resolution_state`、`resolution_evidence`、`resolved_model`、`rate_missing`、`unproven_detail`、`proven_endpoint`、`proven_channel` | 身份层结果（候选专有） | 基线写 `n/a`。候选依次取 `InvocationPricing.ModelResolution`（A3）的 `state`、`evidence_class`、`resolved_model`、`rate_missing`、`unproven_detail`、`route.endpoint`、`route.channel`，为 nil 时都为空；待 #5 实现 |

   - 依据列只取 `evaluateCatalog` 实际读的依据，不从结果反推：`actual_model` 不由 `priced_model` 推出，`explicit_channel` 与
     `chatgpt_marker` 不由 `billing_channel` 推出。同一个 `personal_subscription` 可以来自 ChatGPT 标记，也可以来自 `official/exact`
     路由推定（`catalog_pricing.go:545`），只有依据列分得开。
   - 公共部分拒绝以下导出：`client` 或 `event_key` 为空；身份键重复；事件时刻不在窗口内；行数不等于不同身份键的个数。导出不写会话
     ID、来源路径、事件原文或原始 `event_key`。
   - 每次导出另按 UTC 日期、客户端与币种汇总事件数、完整计价数、金额、已知小计与额度资格数，写进测试日志。

   **合成对照（不需要历史副本）：** `TestPricingReconcileExportControls` 在临时状态中导入内置目录，写入九个合成事件，调用当前版本的
   适配，断言结果相同的事件在导出中分得开：
   - 同一 `billing_channel`（`personal_subscription`）：一笔只有 ChatGPT 标记，另一笔只有 `official/exact` 会话路由；
   - 同一 `priced_model` 与 `raw_model`：一笔没有 `ActualModel` 证据，另一笔有；
   - 同为 `amount=null`：一笔模型无法识别（`unavailable`，没有已知小计），另一笔执行档没有费率（`partial`，已知小计非零）；
   - Guardian 三笔：免费规则生效前一笔，生效后订阅一笔（免费命中），生效后明写 API key 一笔（不免费），供分类核对。

   它还断言：重复键、空键与窗口外事件被拒绝；写入后读回不变；比对能定位删去的键与改动的列；第 5 步的谓词只放行九项条件全部
   成立的原因变化。三个负例在内存中改写导出构造（CARP-ARCH-R5-F2）：同样的原因变化分别出现在原始标签不是 `codex-auto-review`、
   客户端不是 `codex`、`actual_model` 非空的事件上，三者都被比对器报为缺陷。不同计算时刻不能当作同钟比对。基线与候选都要运行它。

   **基线探针（2026-12-08，`782fbcbd` 的干净副本，只用合成数据）：** 副本中只加入上述两份文件，另加一个只为探针播种的文件（不属于
   设计）。以 `scripts/run-go-test.sh -tags agentdeck_acceptance` 定向编译运行（Go 1.27.4），结果如下：
   - `TestPricingReconcileExportControls` 通过：
     - ChatGPT 标记一笔：`chatgpt_marker=true`，路由 `unknown/unattributed`；路由一笔：`false`，`official/exact`。两笔都是
       `personal_subscription`、`included`、`eligible`；
     - 有无 `ActualModel` 的两笔：`priced_model` 都是 `gpt-6.2-astra`，金额都是 0.120000000，只有 `actual_model` 不同；
     - 无法识别模型一笔：`unavailable`、`known_amount=null`；`flex` 执行档一笔：`partial`、`known_amount=0.120000000`、原因
       `mode_price_unavailable`。两笔 `amount` 都是 `null`；
     - Guardian 免费一笔：`free_policy_hit=true`、`policy_id=openai.codex.guardian.free.2026-10-06`、`quota_reason=guardian_free`。
   - 同一份合成状态经 `TestPricingReconcileWindow` 得到 2026-09-30 至 2026-11-23（9 个事件）。以 2026-11-24T00:00:00Z 与
     2027-01-15T00:00:00Z 两个计算时刻导出，9 行逐字节相同，只有文件头的计算时刻与知识截止不同；早于窗口末端的计算时刻被拒绝。
     `TestPricingReconcileCompare` 的同钟比对与换时比对都是 0 个缺陷；把两个不同计算时刻当作同钟比对时报错。
   - 探针的比对器当时只按收窄前的四项条件放行（基线原因、`free_policy_hit`、候选原因、`resolution_state`）；第 5 步收窄后的
     谓词与三个负例还没有运行，由 #5 在基线与候选上各运行一次。
   - 这只证明基线一侧能编译、能分类、能比对。候选适配与候选专有列尚未实现，真实历史副本也没有运行，不能当作对账结果。
4. **同一集合：** `TestPricingReconcileCompare` 读两份导出（路径由环境变量给出；同钟比对要求计算时刻相同）。先要求窗口相同，
   再比较身份键集合。基线与候选比一次，候选的两次计算再比一次。
   - 报告两边的键数、只在一边出现的键数，以及可定位的差集：每个差异键的身份键、`client`、UTC 时刻与原始标签。
   - 差集不为空就停止，作为缺陷报告给主控，不做业务比较。
5. **业务字段：** 集合相同后，按身份键逐事件比较全部共享列，包括依据列与结果列。
   - 只允许一种变化（CARP-ARCH-R5-F2）。放行谓词要求下面九项同时成立，且 `reasons` 以外的共享列两边全部相等：
     - 共享列：`client` 为 `codex`；`raw_model` 为 `codex-auto-review`；`actual_model` 为空串；`free_policy_hit` 为 `false`；
       基线 `reasons` 恰为 `model_unresolved`，候选 `reasons` 恰为 `model_mapping_unproven`；
     - 候选专有列：`resolution_state` 为 `display_name`，`resolution_evidence` 为 `unverifiable`，`unproven_detail` 为 `no_interval`。

     这正是 requirements R3 与验收第 4 条允许改变的一类：日志标签为 `codex-auto-review`、没有 `response_fact`、免费政策不适用；
     生产条目只有这个 Codex 标签且没有区间（R2），ux/cli.md 的 E4 示例给出同样的三个身份层取值。列名与取值都按第 3 步的列定义，
     布尔值写 `false`，空值写空串。其余任何差异，包括同样的原因变化出现在别的标签、别的客户端或带 `actual_model` 的事件上，
     都列出身份键与列名，作为缺陷报告。
   - 原始标签为 `codex-auto-review` 的事件按验收第 4 条分类：
     - 调用时刻相对 2026-10-06 07:13 UTC；
     - 可证端点（`official/exact` 路由为官方，有效第三方路由为第三方，其余不可证）与明写的凭据渠道，都取依据列；
     - 免费政策是否命中（`free_policy_hit`）；
     - 有无 `response_fact`，即候选的 `actual_model` 是否非空；
     - 改动前的计价状态与原因。

     每类按币种分别汇总两边的事件数、完整计价数、金额、已知小计与额度资格数；任何一类不同都是缺陷。
   - 再按 UTC 日期与客户端汇总全部事件，写入验收记录。
6. **另一计算时刻：** 候选以更晚的 T2 再导出一次，起止日期不变。用换时比对（`AGENTDECK_RECONCILE_SAME_CLOCK=0`）与 T1 的导出比较，
   集合与每一列都相同。导出不含 `generated_at` 或 `range.to`，也不比较任何命令的整个 JSON。
7. **来源不变：** 全部计算之后，对每个 HOME 中同一组 2,226 个来源文件按第 1 步的排序与格式重算清单，结果都与第 1 步相同，
   证明计算没有改动来源。

验收记录写明：

- 来源集合的描述（引用派发说明，不写本机路径）；
- 文件数与清单摘要，并注明是首次观察还是与参考比对的结果；
- 基线与候选、内置目录版本，公共导出文件与两份适配的 SHA-256；
- 窗口及其来源（第一次基线扫描后的 `TestPricingReconcileWindow`），每次导出的计算时刻与导出文件的 SHA-256；
- 基线与候选各自的合成对照结果；
- 各次的键数、不匹配键数与差集，逐键差异，分类汇总与日期汇总；
- 与 2026-12-06 已有观察的对照。

## D. 受影响产物清点（CARP-ARCH-R7）

Round 5 至 Round 7 的发现属于同一类问题：线格式的结构、枚举值或健康行改了，文件清单却漏掉了随之失效的金标、夹具或独立校验器。
本节逐一检查本设计新增或改动的对外数据形状，在主线 `782fbcbd` 上找出所有会序列化、解码、逐字节比对或另存副本的位置，并写明
更新方式与负责任务。下文行号均按主线；「重新生成」的命令都经 `scripts/run-go-test.sh` 执行。tasks.md 各任务的内容、文件清单与
验证，都按本表核对过。

**检索范围与检索词：** 用 `git grep` 检索主线的全部已跟踪文件，并逐个读取命中的位置。范围包括：

- Go 源码与测试；
- `cmd/agentdeck/testdata`、`internal/*/testdata` 下的全部文件；
- `desktop/fixtures/v1` 的全部 11 个文件；
- `apps/macos` 的 Swift 源码与测试，含 `AgentDeckVerification` 与 `AgentDeckAppTests/MenuBarCases`；
- `scripts`、`.github/workflows`、`prototype` 与 `docs/specs`。

检索词按用途分组：

- 另存的枚举副本：既有取值 `synchronize_inventory`、`manual_prerequisite`；
- 计价形状与摘要：`unpriced_identifiers`、`unpriced_reasons`、`rule_set`、`compiled_pricing`、`CompiledPricingVersion`、`RuleSet`；
- 取值会变的数据：`codex-auto-review`、`model_unresolved` 及其常量 `reasonModel`；
- 断言健康汇总或检查列表的测试：`"prices"`、`Healthy`、`Problems`、`Warnings`、`Checks[`、`len(report.Checks)`、`).Check(`、
  `reportContract`、`healthAttention`、`issueCodes`；
- 随日期变化的报告断言：`"usage", "summary"`、`"usage", "stats"`、`"usage", "sessions"`，以及对 `Warnings` 的精确比较；
- 统计或包含报告文本的断言：`unpriced-`、`UNPRICED`、`(no model)`、`modelNotRecordedText`、`sha256.Sum256(output`，以及判断版面
  与取首个包含行的 `isTwoColumnStatsLayout`、`responsiveLayoutFor`、`usageStatsLineContaining`；
- 读取者：`health-vocabulary`、`pricing-display`、`session-scope-batch`、`MenuBarCases`、`verify.swift`、`AgentDeckFoundationVerifier`、
  `prototype/`、`go:embed`；
- `settings` 键的清单：`active_models_dev_activated_at`、`FROM settings`。

**受影响的产物（15 行）：**

| # | 改动（设计位置） | 受影响的产物与更新方式 | 负责 |
| --- | --- | --- | --- |
| 1 | 身份表摘要进入 `CompiledPricingVersion()` 与 `RuleSet`（A5） | 不需重新生成，没有金标或夹具记录这两个值：版本串只出现在 `internal/usage/model-prices.json`；带值的 `rule_set` 只出现在手写的 `pricing-display.json`，Swift 不核对它；金标只记 `"string"`；两类缓存测试自己写入 `"older-compiled-fixture"`（`internal/desktop/derived_cache_test.go:430`，在 `TestDerivedSnapshotCacheRepricesAfterCompiledCatalogChangeWithoutScan` 内；`internal/desktop/serving_cache_test.go:439`，在 `TestServingSnapshotBootstrapsAfterCompiledCatalogChangeWithoutScan` 内）；既有测试对 `RuleSet` 只做相对比较。生成夹具写出前会清空顶层 `pricing`（`internal/desktop/fixtures_test.go:151`，辅助函数 `encodeFixture` 内），所以不含 `rule_set` | #1 |
| 2 | 新原因码 `model_mapping_unproven`、`model_experimental`（A2、A3） | Swift 文案（`DesktopCopy`、`MenuBarViewModel.reasonCopies` 与 Widget 原因短语）按 A3「菜单栏原因」与 ux/widget.md 原因表新增。Swift 把原因当字符串解码，没有白名单（`DesktopWire.swift:251`），解码不用改。生产中只有一类 `codex-auto-review` 调用的原因由 `model_unresolved` 改为 `model_mapping_unproven`（A2「对现有数据的影响」）。`desktop/fixtures/v1`、`cmd/agentdeck/testdata` 的 JSON 金标与 `e2e_test.go` 都没有这两个取值。`MenuBarCases` 的 5 份输入以 `codex-auto-review` 作模型名，其中 3 份时段的 `pricing.reasons` 为 `model_unresolved`：它们是不重新生成的旧输入，没有映射组的行照旧呈现 `model_unresolved`（A3「菜单栏原因」），读取它们的测试只比较视图模型与渲染结果，不断言原因文案。`usage-stats-balanced.txt` 含这个模型名，但没有读取者（下表）。Go 测试中断言 `reasonModel` 的只有 `antigravity_pricing_test.go:78`（Antigravity 分支不变）与 `usage_test.go:3978`（模型为 `zzz-unknown`）。涉及 `codex-auto-review` 的既有测试只断言金额、状态、计数或占比，不断言原因：`catalog_pricing_test.go:70-86` 与 `bundled_coverage_test.go:45` 走免费政策；`catalog_pricing_test.go:745-749` 的非免费用例只断言 `pricingUnavailable`；`TestModelsDevDiagnosticsUsesPaidGuardianRoute`（`pricing_repair_test.go:444-456`，这个模型在 `447`）只核对 `PriceDiagnostics` 的计数；`usage_test.go:1080-1096`、`3688`、`4165` 只核对计数、金额与占比；`TestUsageSummaryAndSessionsUseSharedTerminalPrimitives`（`main_test.go:1345` 起，这个模型在 `1356`）与 `TestUsageStatsBalancedTextLayout`（`usage_stats_text_test.go:17` 起，在 `32` 断言包含）以合成数据做包含判断。`usage_stats_text_test.go:1584` 不是测试，而是共用夹具 `usageStatsTextFixture`（`1565` 起）中的一个模型行：模型行不写原因，用这个夹具的测试不受原因变化影响；其中逐字节比对整段输出的哈希测试会因新的 `UNPRICED` 行改变，见第 4 行。`docs/specs/cli-design.md` 由主题收尾时回写 | #2 取值，#4 文案 |
| 3 | 调用明细的 `model_resolution` 与 `PRICE RULE` 映射来源（A3） | 金标 `session.show` 的结构不变：`model_resolution` 为 nil 时省略，端到端测试的夹具里没有身份表标签（`e2e_test.go` 中没有 `codex-auto-review`）。文本由 #3 按 ux/cli.md 标本断言 | #3 |
| 4 | 报告的 `mapped_models`、`usage summary` 新增的 `unpriced_models`、条目新增的 `unmapped_unpriced_calls` 与 `unmapped_reasons`，以及文本的 `MAPPED`、`UNPRICED`（A3） | 金标：`usage.summary` 的 `data` 多出两个键，`usage.stats` 多出 `mapped_models`；金标中 `unpriced_models` 为 `[]`，条目的新键不进入结构。按 A3 重新生成。文本：新的 `UNPRICED` 行按 ux/cli.md 不截断，写全部未计价模型的观测名，不带客户端前缀；`UNPRICED MODELS` 列表的条目写作 `Codex/unpriced-00 · output`，仍按默认 12 条与 `--top` 截断。会失效的断言有三组，都由 #3 修改。（1）`usage_stats_text_test.go` 中以 `strings.Count(text, "unpriced-")` 统计全文的四条测试，报告都没有 `Totals.Pricing`，都有 13 个未计价模型（`codex` 的 `unpriced-00` 至 `unpriced-12`）：`TestUsageStatsUnpricedModelsAreCappedOnlyInText`（`216-243`；`227` 要求计数为 12，单条省略的页脚现为 `+1 more unpriced model in JSON`，`230-234` 要求 `unpriced-00` 至 `unpriced-11` 出现，`235` 要求全文不含 `unpriced-12`）、`TestUsageStatsTopFlagOmittedKeepsSharedTopNDefaults`（`437-458`，`444` 要求 12）、`TestUsageStatsTopFlagPositiveOverridesAllListedCaps`（`460-499`，`474` 要求 3 且有 `+10 more unpriced models in JSON`）与 `TestUsageStatsTopFlagExplicitZeroRestoresFullText`（`501-532`，`515` 要求 13 且没有这个页脚）。新行使这四处全文计数各多 13，`235` 也会因新行含 `unpriced-12` 而失败。改法：计数只统计列表条目（例如统计 `Codex/unpriced-`），期望值仍为 12、12、3、13，页脚按省略数量选择名词词形；`230-234` 的逐项检查同样限定在列表内；`235` 拆成两条：列表不含 `Codex/unpriced-12`（截断边界不变），新的 `UNPRICED` 行连同续行含 `unpriced-12`；四条测试另断言新行列出全部 13 个名字，默认、`--top 3` 与 `--top 0` 下都一样。`444` 中 `model-`、`prov-` 与 `SESSION Codex/` 的计数不变。`TestUsageStatsTopFlagDoesNotAffectTrendOrClients`（`334-388`）只断言 TREND 与 CLIENTS，`main_test.go` 的 `TestUsageStatsTopFlagOverridesTextCapsButNotJSON`（`3232` 起）只在 `🤖 MODELS` 到 `CLIENTS` 之间计数（`3265-3279`），新行不在其中，两者都不受影响。（2）`contract_test.go` 的 `TestModelsDevCLIUsesSingleFormattedCost`（`675-721`）：`702-707` 只把 `fixture-alpha\x1b[31m` 与 `fixture-beta` 写进 `stats.Totals.Pricing.UnpricedModels`，`713` 要求全文恰有一处 `UNPRICED fixture-alpha, fixture-beta`、没有转义字符、没有 `COVERAGE ─`。新行改读 `stats.UnpricedModels`（夹具中只有 `claude-fable-5`），这个计数会变为 0。改法：保留 `Totals.Pricing`（它选中生产分支），把这两个名字（含带转义序列的那个）写进 `stats.UnpricedModels`，替换夹具原有的条目；`713` 的三项断言不变，其中「没有转义字符」继续约束新行对模型名做终端清洗（主线 `unpricedModelText` 用 `output.SanitizeTerminalCell`）。`676-700` 断言 `requestPricingFields(…, false)`，不变：`details` 为假时的输出仍供 `session show` 的会话汇总使用（主线 `session_show_text.go:420`），只是 `usage summary`（主线 `usage_family_text.go:63`）不再从中取 `UNPRICED`。（3）`TestUsageStatsBalancedBaselinesAtFixtureWidths`（`usage_stats_text_test.go:1066-1092`）以 SHA-256 锁定 `usageStatsTextFixture()` 在 10 种宽度下的整段输出（基线在 `1069-1080`，在 `1087` 比较）。这个夹具没有 `Totals.Pricing`，`UnpricedModels` 为 `claude-fable-5`（`1620`），新行会改变全部 10 个哈希；#3 逐个宽度核对输出后重新填写。以下测试用同一夹具或含未计价模型的合成报告断言版面，或取首个包含某个标记的行；新行只在覆盖区块末尾增加一行，预期仍通过，#3 必须运行：`TestUsageStatsWideLayoutAndColorAreDeterministic`（`62` 起，140 列两栏）、`TestUsageStatsResponsiveThresholdPreservesWidestTrendFormats`（`813` 起，112、119 列单栏，120 列两栏）、`TestUsageStatsStacksImbalancedColumnsByRenderedHeight`（`1438` 起，160 列单栏）、`TestUsageStatsCostTextDistinguishesCompletePartialAndUnavailable`（`1294` 起，`1336` 取首个含 `partial-model`、`unpriced-model` 的行，须仍是模型行），以及 `usage_stats_layout_test.go` 的 `TestUsageStatsResponsiveLayoutHonorsBalanceAndValueThresholds`（`51` 起）。如果版面改变，作为输出变化提交评审，不改期望值。其余命中都不受影响：文本测试只做包含判断，或断言模型行的 `STATUS`；`pricing_repair_test.go:914-927` 与 `internal/doctor/doctor_test.go:523` 是不渲染报告文本的计价与诊断数据；`bundled_coverage_test.go` 的命中在注释与错误信息里。`unpriced_models` 为空时不输出新行，与主线两条生产路径相同；`usage summary` 没有 `Pricing` 的合成分支保持主线现状，走到它的 `TestPhase9TextAndJSONGoldenContracts`（`main_test.go:579` 起）与 `TestUsageSummaryAndSessionsUseSharedTerminalPrimitives` 只做包含判断：这两点都不使既有测试失效。`usage stats` 的 `--top` 帮助文本（主线 `main.go:4344`）由 #3 改为只指 `UNPRICED MODELS` 列表：检索 `Text-list cap`、`MODELS/PROVIDERS/UNPRICED` 与 `--top`，这段文本在主线只出现于这一处，没有测试、金标或补全脚本断言它；`--help` 测试只针对根命令与 `shell`（`shell_init_test.go:484-522`），补全脚本由 cobra 在运行时生成，`scripts/test-completion-install.sh` 不含这段文本；`docs/specs/cli-manual.md:685-690` 写的本来就是 `UNPRICED MODELS` 列表，措辞仍成立，主题收尾在「Usage」写入新行时注明它不受 `--top` 影响。`UNPRICED` 行的写法以 ux/cli.md 为准 | #3 |
| 5 | `price status` 的 `data.model_identities` 与身份表行；`price list <标签>` 信封顶层的 `identities`（A4） | 金标 `price.status` 的 `data` 按 B3「JSON 位置」重新生成。它与第 10 行是同一份文件，后合入的任务在前者的结果上生成。`price.list` 的结构不变，因为生成时不带标签（`e2e_test.go:214`）；全局 `success_fields` 也不变 | #3 |
| 6 | `PricingRow` 的 `mappings`、`unmapped_unpriced_calls`、`unmapped_reasons`（A3） | 金标 `desktop.snapshot` 中 `data.pricing.scopes[].periods[]` 下的各行：新字段只有在空值时也写出，才会改变结构（现有的 `unpriced_reasons` 为 `omitempty`，`presentation_pricing.go:40`）；按 A3 重新生成。逐字节产出不受影响，因为两处生成都会清空顶层 `pricing`（A3）。Swift 侧更新 `DesktopPricingRowV1`（`DesktopWire.swift:243` 起）与 `MenuBarViewModel`。以下是旧形状的输入：手写的 `pricing-display.json`（由 `MenuBarChromeTests.swift:47`、`DesktopWireTests.swift:45` 读入），以及 5 份 `MenuBarCases/*.json`（每份含 8 至 14 个行级 `unpriced_reasons`）；新字段可选，它们照常解码，不重新生成 | #4 |
| 7 | `PresentationPricingItem` 的 `mapped_identifiers`、`unpriced_reasons`（A3） | 逐字节产出：`snapshot-complete.json`、`snapshot-empty-client.json`、`synthetic-snapshot.json`，命令及 #9 是否已合入时的差别见 A3「需要更新的金标与夹具」。金标 `desktop.snapshot` 的 `data.usage.presentation.scopes[].pricing.items[]` 按 A3 重新生成。Swift：`DesktopUsagePricingItemV1`（`DesktopWire.swift:868-883`，合成解码）的新字段可选，`MenuBarCases/*.json`（每份 9 个计价项）照常解码；Widget 的副本 `WidgetDomain.swift:909-914` 随之增加字段；App Group 文件直接保存线类型（`AppGroupSnapshotStore.swift:367`），新字段会随之写入。独立校验器不受影响：`verify.swift` 的计价项只解码 `period`（`verify.swift:219-221`），`AgentDeckFoundationVerifier` 只核对三个时段（`AgentDeckVerification/main.swift:58`）。#4 仍按 README 运行一次 `verify.swift` | #4 |
| 8 | 新内置文件 `internal/usage/model-identities.json`（A1） | 没有产物需要更新：没有测试列举 `internal/usage` 的内嵌文件（`go:embed` 只有 `usage.go:35` 一处）；`scripts/check-privacy.sh` 只匹配密钥格式（`:4`），公开说明中的 URL 与引文不会触发它 | #1 |
| 9 | B1 的两类 `settings` 键 | 保留 schema 和 `internal/store/testdata/agentdeck-v6.sql`。`usage_test.go` 中六个经 `capturePriceState` 比较状态的 `TestUpdateModelsDev…` 用例同步核对新增键，`pricing_repair_test.go` 的 `TestModelsDevActivationPrecedenceAndCompiledFallback` 核对文件重导入经 `price_update_last_attempt` 推进 serving revision。备份以 `VACUUM INTO` 复制整库，只删除本机额度设置（`internal/backup/backup.go:241`、`321`），新键随备份保留 | #6 |
| 10 | `price status` 的 `data.freshness` 与文本四行（B3） | 金标 `price.status` 由 #6 重新生成（B3「JSON 位置」、B6）。既有的 `price status` 命令测试只做包含与字段判断，不受影响：`TestPriceCommandsUseReadableDedicatedRenderers`（`main_test.go:2992` 起），以及 `TestPriceUpdateGoldenUsesInjectedTransport`（`contract_test.go:616-673`）在 `647-657` 运行的 `price status`，它只比较 `content_sha256` | #6 |
| 11 | 报告信封顶层的 `price_catalog`、`warnings` 中的 `price_catalog_stale` 与文本提示行（B3） | 金标：三个报告的 `success_schema`，由 #7 重新生成。会随日期失效的既有测试有两个，都在 `main_test.go`，都以墙钟运行报告：`TestUsageNoScanUsesStoredAggregateUntilDefaultScan`（`994` 起；运行 `usage stats --period all` 与 `usage summary`，在 `1100-1105` 精确比较 `warnings`），以及 `TestUsageStatsUsesFiveMinutePriceForMissingCacheTTL`（`3180` 起，`3202-3212` 要求 `warnings` 恰为 `["source_coverage_unknown"]`）。2026-12-30T14:26:17Z 之后内置快照变为 `stale`，`warnings` 会多出 `price_catalog_stale`。#7 在这两个测试中把 `commandNow` 固定为 2026-12-02T13:00:00Z，断言不变。时刻与理由同 B6「端到端金标的时钟」；两者的窗口取全部事件或显式日期，固定时刻后仍包含夹具事件。报告 `warnings` 的取值没有副本：主线只有 `usageWarningScanIncomplete`（`main.go:4852`），Swift 与夹具中都没有 | #7 |
| 12 | `price_freshness` 行的取值：名称、两个代码、五个原因、资源、`update_prices` 与恢复命令（B4） | 需要更新的有三处：`health-vocabulary.json` 及 `vocabulary_test.go` 的严格取值；Swift 的 `HealthActionKind`、`validResources`、`validReasons` 与两条 Swift 词表测试；独立校验器 `verify.swift` 的枚举（CARP-ARCH-R7-F1）。三处的做法与命令都见 B4「词表与白名单」。以下副本不受影响：`MenuBarCases/*.json` 只含既有的动作取值；`cmd/agentdeck/main.go:486-543` 中的 `action_kind` 属于状态锁的错误信封，不是健康词表；`renderDoctorText`（`main.go:5657`）不按动作分支；App Group 的 `issueCodes` 白名单（`AppGroupSnapshotStore.swift:750-763`）不含新代码，Widget 也不读健康部分；原型已在设计阶段加入这些取值，产品测试不读取原型；`docs/specs/cli-design.md`（`4039-4070`）由主题收尾时回写 | #9 |
| 13 | `price_freshness` 行的四个可选字段（B4） | Go：`doctor.Check` 与桌面 `HealthCheck` 透传。金标 `doctor` 与 `desktop.snapshot` 的 `checks[]`：`jsonValueSchema` 对数组记录互不相同的元素结构（`e2e_test.go:652-690`），这一行的字段组合构成新的元素结构，由 #9 重新生成。Swift：`DesktopHealthCheckV1` 的 `CodingKeys`、`init(from:)` 与手写的 `encode(to:)`（B4）。`verify.swift` 的检查类型不含这四个字段，合成解码会忽略它们 | #9 |
| 14 | 健康汇总多出一行（B4、B6） | 逐字节产出：三份文件的汇总按 B6 的表变化，用 B6 中的命令重新生成。以真实状态运行 `doctor.Check` 并精确断言汇总的既有测试，都在 `internal/doctor/doctor_test.go`：`TestCheckReportsLockClassificationAndLifecycle`（`41` 起，`Now` 为 2026-07-23，在 `136-139` 断言）里这一行恒为 `time_in_future` 警告，`problems` 与 `warnings` 会立刻各加一；`TestCheckReportsInsecureStatePermissionsWithoutRepairingThem`（`151` 起，在 `171-174` 断言）与 `TestCheckQuickAndFullPreserveExistingDatabasesAndEntries`（`284` 起，在 `330-333` 期望 `healthy`）不设 `Now`，读墙钟，2026-12-30T14:26:17Z 之后会多出 `stale` 警告。#9 让这三个测试不随运行日期变化：第一个保留原时刻，期望值各加一；后两个在 `Service` 上把 `Now` 设为 2026-12-02T13:00:00Z，期望值不变 | #9 |
| 15 | C3 历史对账的导出列 | 没有既有产物：导出由两份新增的、带 `agentdeck_acceptance` 标签的测试文件实现，格式版本为 `agentdeck-pricing-reconcile/1`；主线中没有它的读取者、金标或副本 | #5 |

**检索过、确认不受影响的类别：**

| 类别 | 结论与依据 |
| --- | --- |
| 其余 `testdata` | `cmd/agentdeck/testdata/ownership-golden.json`、`phase7/watch-events.ndjson`，`internal/desktop/testdata/subscription-identity-v1.json`，以及 `internal/quota/testdata` 的 19 个文件，都不含计价或健康字段 |
| `cmd/agentdeck/testdata/usage-stats-balanced.txt` | 主线中没有读取者：`TestUsageStatsBalancedGolden`（`usage_stats_text_test.go:898-906`）只做包含判断，这个文件只被归档文档引用 |
| `desktop/fixtures/v1` 的其余文件 | `snapshot-partial.json`、`snapshot-schema-ahead.json` 没有 `usage`、`prices` 行，也没有计价项（B6）；`snapshot-legacy.json` 是手写的，没有这些部分；`subscription-antigravity.json` 只有订阅部分；`session-scope-batch.json` 没有计价与健康键，`AGENTDECK_UPDATE_FIXTURES=1` 会同时重写它（`widget_summary_test.go:473-485`），但内容不变 |
| 以合成数据或相对比较断言健康的测试 | `internal/desktop/desktop_test.go` 的 `TestHealthSnapshotCopiesSupportedCountAndOmitsZero`（`42-65`）与 `TestHealthSnapshotPopulatesAdditiveFieldsFromDoctorChecks`（`67` 起，断言在 `100-175`），`serving_health_sparse_test.go`，`cmd/agentdeck` 与 `internal/desktop` 各一处的 `launchservices_test.go`，`main_test.go:618-623`（`TestPhase9TextAndJSONGoldenContracts` 内的 doctor 文本），`EmbeddedHelperRunnerTests.swift` 的 `testRestoreKeepsSparseHealthServedWithEmptyChecksAndRejectsNullChecks`（`1042-1061`），都用合成报告；`internal/doctor/launchservices_test.go` 的计数断言只针对用 `add` 单独构造的报告，其中真实运行 `Check` 的两处只按检查名查找；`internal/desktop/serving_health_test.go:90`（`TestServingPublicationIgnoresItsPublishersOwnScanLock` 内）与 `135`、`149`（`TestServingReadReEvaluatesLockRowsOfAPersistedPublication` 内）比较的是同一时刻构建的结果。要求恰有两项检查的断言（`internal/doctor/installation_test.go:48`，在 `TestInstallationCheckPrecedesStateAndHasNoPath` 内；带标签的 `ownership_packages_acceptance_test.go:209-212`，在探针函数 `ownershipPackageProbe` 内）针对状态所有权被拒的部分报告，它在打开数据库之前返回。`AppGroupSnapshotStoreTests.swift:998-1001`（`testProjectionFiltersRawDiagnosticTextAndUnknownCodes` 内）精确断言 `issueCodes`，但输入由 partial 夹具改成，partial 不变，新代码也不在白名单内。以规范夹具断言健康的测试只按检查名或代码查找（`DesktopWireTests.swift:382`，在 `testCanonicalCompleteAndPartialFixturesDecode` 内；`1042`，在 `testHealthCheckPrivacyAssertions` 内；`AgentDeckVerification/main.swift:122-123`）；`MenuBarChromeTests.swift` 的 `testRequestPricingSpecimenRendersAt280And420InBothLanguages`（`35` 起）与 `testEmptyRequestPricingPeriodShowsZeroInMenuBar`（`87` 起）只检查金额与渲染；`internal/desktop/desktop_test.go:488`（`TestCanonicalFixturesDecodeAndExcludeForbiddenKeys` 内）只检查信封的 `partial` 与 `warnings` |
| 性能合同测试的其余断言 | 见 B6：除逐字节比对外，只检查刷新与快照的 `partial`、`warnings` 和成功标志 |
| 其余报告与 `price` 命令测试 | `cmd/agentdeck` 的 12 个测试文件中共有 41 处运行这三个报告。除第 11 行的两个测试与端到端测试外，其余都不精确比较 `warnings` 或整段文本。`TestUsageSummaryShortcutsAndStatsJSONContract`（`main_test.go:3089` 起）只检查键是否存在；PR122 的两条文本测试只做包含判断（`usage_family_text_test.go:116` 起、`usage_stats_text_test.go:1626` 起）。`price` 命令：`price status` 见第 10 行；`TestPriceCommandsUseReadableDedicatedRenderers`（`main_test.go:2992` 起）以不在身份表中的 `gpt-fixture` 运行 `price list`，没有身份说明（A4），只做包含判断；端到端金标的 `price.list` 不带标签（第 5 行） |
| JSON 键的守卫 | `TestJSONCommandsUseSyntheticStateAndDoNotExposeSecrets`（`contract_test.go:269-331`）在 `316` 调用辅助函数 `assertNoExportedJSONFields`（`333` 起），由它拒绝大写字母开头的键（`333-345`）。新增结构都带小写的 JSON 标签；若漏写标签，由这个测试发现 |
| CI 与校验器入口 | `make test-macos-app`（`ci.yml:225`）不运行 `verify.swift`（B4）。`AgentDeckFoundationVerifier` 导入 `AgentDeckShared`，随 #4、#9 的类型一起更新；它对规范夹具只断言 `complete` 的信封、三个时段与 schema-ahead 的两个代码（`AgentDeckVerification/main.swift:58`、`84-125`） |
| 命令清单与补全 | 默认构建不新增命令或标志，所以金标的 `leaf_commands` 与 shell 补全不变；`agentdeck acceptance` 只存在于带标签的构建 |
| `MenuBarCases` 的读取 | 5 份文件由 `MenuBarPanelTests.swift` 的辅助函数 `url(_:)`（`1528-1530`）按名读取。渲染全部原型条件的 `testPrototypeCaseRenderings` 只在设置了 `AGENTDECK_MENUBAR_CASES` 等变量时运行（`1505-1509`），所以原型新增的条件不需要补文件 |
| 原型 | 本专题的原型改动已在设计阶段完成并冻结。产品测试中只有 `cmd/agentdeck/quota_local_projection_test.go:145` 读取原型标本，属于 `claude-local-quota` 专题；`prototype/tools/menubar-specimens.mjs` 只核对原型自己的标本。用户 2026-12-13 裁定后，健康页外框另有一处改动（见下节末行）；`MenuBarChromeTests.testHealthDetailFollowsThePrototypeChrome` 读取原型 `src/i18n.js` 的两条 `healthNote`，核对原生页脚与原型逐字一致 |

## 共享原型入口

本专题在共享原型中改动以下文件。除末行外，均只增加本专题的状态，不改变已有状态的输出：

| 文件 | 改动 | 与其他专题的边界 |
| --- | --- | --- |
| `prototype/src/priceFreshnessHealth.js`、`priceFreshnessHealth.test.js` | 新文件：健康行的唯一判定、失败是否计入、读取时重判、四段中英文文案、时区与年份、`doctor` 文本与 JSON（头部与 `count` 省略同主线）；十三个 F-PRICING-2 健康场景 | 本专题独有 |
| `prototype/src/healthRecovery.js` | 由 `PRICE_HEALTH_ROWS` 生成十三个 `price*` 状态与 `doctor` 字符标本（JSON 面板经 `priceDoctorJson`）；导出 `HEALTH_DOT_ONLY` | `HEALTH_RECOVERY_STATES` 列表追加在末尾；`HEALTH_DOT_ONLY` 收编原有的 `stateLive`、`scanLive`，取值不变 |
| `prototype/src/Popover.jsx` | `TRANSIENT_HEALTH` 改为引用 `HEALTH_DOT_ONLY`；`recoveryDetail` 先查按检查名注册的文案函数（`healthNamedDetails`），再查 `code:reason` 组合键；`update_prices` 时按钮文案为「复制更新命令」；文案有 `failure` 段时另起一段 | 只有 `price_freshness` 注册了检查名文案，原有状态的查找结果不变 |
| `prototype/src/health-recovery-probe.js` | 横条判断改用 `HEALTH_DOT_ONLY`；没有 `reason` 的状态跳过 reason 检查 | 原有状态的断言不变 |
| `prototype/src/i18n.js` | 健康检查名、`healthNamedDetails`（转调 `priceFreshnessCopy`）、复制按钮；归因原因与映射悬停；Widget 依据文案 | 只新增键 |
| `prototype/src/breakdownCases.js`、`Attribution.jsx` | F-PRICING-1（`FIXTURE_ROWS`，含单笔响应事实缺价的 `responseFactNoRate`）、F-PRICING-3（`F_PRICING_3_ROWS`）与 A3-SPLIT（`F_PRICING_SPLIT_ROWS`）的归因行，映射组字段同 A3；悬停追加映射行，原因码取 `pricingBasis.js` 的 `hoverReasonCodes` | 只在 `mapped`、`mappedNone`、`mappedMulti`、`mappedNoRate`、`mappedSplit`、`mappedFact` 六个新场景中出现 |
| `prototype/src/pricingBasis.js`、`pricingBasis.test.js` | 新文件：适用范围的渠道词表与次序、日期范围、映射组次序（`orderedMappings`）与三分计数（`groupCounts`）、悬停映射行与「其余调用」原因（三端共用） | 本专题独有 |
| `prototype/src/widgetPricing.js`、`widgetPricing.test.js` | 新文件：Widget 的 fixture、multi、complete、split、unproven、partial、no-model、no-model-client 场景，中号计数与大号分组、行数预算与高度回退、「另有」计数、原因短语（组件缺价复用 `partly_unpriced`）与没有模型名的标识的唯一规则及夹具断言 | 本专题独有 |
| `prototype/src/Widgets.jsx` | 引用 `widgetPricing.js` 的 `?widgetPricing=` 场景、`PricingBasisNote`（测得溢出时按 ux/widget.md 规则 9 减行重排）、中号覆盖标签 | 不带参数时画廊与输出不变 |
| `prototype/src/pricingCli.js`、`pricingCli.test.js`、`PricingCli.jsx` | 新文件：由 DTO 生成的 CLI 字符标本（含没有模型名的两个报告与 `doctor --full`、缺年龄依据时照旧带 STATUS 表的 `price status` 渲染器单元样板，由 `PRICING_CLI_UNIT_SAMPLES` 标出，页签中不加命令提示符；按主线规则只写非零 `count` 的 `doctor` 头部）、文本可由 JSON 复算的断言、`unpriced_models` 为空时不输出 `UNPRICED` 行的断言、A3-SPLIT 三端一致的断言、「计价」页签组件 | 本专题独有 |
| `prototype/src/Cli.jsx` | 只有四处单行改动：导入 `PricingCli`（放在 `healthRecovery.js` 导入之后）；`useState` 初值在 `?pricingCli` 时为 `pricing`；`quota json` 按钮后加 `pricing` 按钮；`engine` 分支所在行加 `pricing` 分支 | 见下文 |
| `prototype/src/menubarCases.js`、`README.md` | 新增本专题的条件与说明行；两个时刻缺失的健康页条件带 `refresh: "failed"`，是「已有发布被恢复、随后刷新失败」的原型参照（B4「目录损坏时的桌面」） | 只追加；`refresh` 沿用原型已有的刷新失败呈现 |
| `prototype/src/Popover.jsx`（`HealthDetail`、`healthListSections`）、`styles.css`、`i18n.js`（`healthPassed`）、`probe.js`、`README.md` | 用户 2026-12-13 裁定：健康页把正常检查收进「N 项检查正常」折叠行，默认收起，规则同原生 `HealthDetailModel.listSections` 与 `docs/specs/cli-design.md`；`probe` 断言默认收起与展开；十四张 `health-price-*` 标本重出 | 改变所有健康状态的健康页输出（正常检查默认收起）；`healthProbe` 的结果不变 |

**与会话树隔离专题的边界：** `codex-session-tree-attribution` 的工作区（分支 `t3/codex-session-tree-attribution`，
2026-12-08 只读核对其未提交改动）在共享原型中只改 `Cli.jsx`，并新增 `SessionTreeCli.jsx`、`sessionTreeCli.js`。
它在 `Cli.jsx` 中改的是 `AuxiliaryCli` 导入之后、`initialActive` 首行、`auxiliary` 按钮之后、`auxiliary` 分支所在行。
本专题的四处改动都与之隔着未改动的行：

- 用 `git merge-file` 以 HEAD 为基线三方合并两边的 `Cli.jsx`，结果 0 冲突；
- 其余共享文件两边没有交集。

## 不做的设计

- 不读取 rust-v0.175 起写入父线程的 `raw_response_completed.guardian` 记录。解析、归位与按响应去重由既有缺陷
  `ad-bug-codex-subagent-rollout-attribution` 及会话树专题 `codex-session-tree-attribution` 承担；
  本专题对交来的每笔响应按它携带的证据走同一套免费政策与身份规则。
- 不为身份表提供用户覆盖或导入。用户网关映射仍走现有 `price override` 的用户别名。
- 不改 `RequestPricingVersion`，不改核心 schema。
- 不在 Widget 显示时效，不新增系统通知，不自动联网。

## 验证级别建议

| 范围 | 级别 | 说明 |
| --- | --- | --- |
| 身份表加载与校验、`JudgeFreshness`、`CatalogFreshness` 与 `doctor.PriceFreshnessCheck` 纯函数 | L1 | 定向单测 |
| `evaluateCatalog` 解析与诊断取路由、确认键与失败记录写入（经 `UpdateModelsDev`）、报告 JSON、doctor 检查、四种情形、孤立目录与按入口核对的各类损坏（B2）、目录损坏时的 v1 与 v2 及重投影的前提与对照（B4）、桌面投影、缓存失效、读取时重投影与重判、进程时钟到达各入口（B6）、金标（端到端金标按 B6「端到端金标的时钟」生成） | L2 | 定向测试；按 Project Rules，Go 核心契约变化需要 `scripts/run-go-test.sh ./...`，只在评审 PASS 后跑一次，CI 可以替代 |
| Swift 解码白名单、文案与 Widget 解码；独立校验器 `verify.swift` | L2 | 用隔离脚本跑 macOS 测试；按 `desktop/fixtures/v1/README.md` 对五份 v1 夹具运行 `verify.swift`（#4、#9，B4「词表与白名单」） |
| 注册检查的两种模式 | L1 | `scripts/test-macos-widget-registration.sh`，替身 `pluginkit` 输出，不查询系统注册 |
| C3 的合成对照（`TestPricingReconcileExportControls`） | L2 | 带 `agentdeck_acceptance` 标签的定向测试，不需要历史副本；基线与候选各运行一次 |
| 原生菜单栏与 Widget 验收、隔离副本测量（含 C3 的导出测试） | 人工验收 | 只在 C 节的隔离宿主和隔离副本上进行，不接触真实状态；Widget 验收只动 Debug App Group 中两个文件与验收副本的注册，容器被占用时停止 |
