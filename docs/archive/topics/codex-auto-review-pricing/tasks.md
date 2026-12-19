---
status: historical
retired: 2026-12-16
created: 2026-12-08
updated: 2026-12-16
---

# Codex Auto-review 计价与价目表时效任务

来源：Beads `ad-codex-auto-review-pricing`、`ad-price-catalog-staleness-hint`。设计时的代码位置以工作区 HEAD `3f5530da` 为准；
主线已前进到 `782fbcbd`（合入 PR122），各任务的实现基线都含它、按「开始条件」分两类，接口兼容与需保持通过的测试见 architecture
「主线 782fbcbd 的兼容」。版本成员由 v0.10.0 的 contract topic 承载。
两个成员（A、B）可以分别开发、分别验收，互不依赖。

## 归档说明

计价依据与健康页交互见[菜单栏设计](ux/menubar.md)。

2026-12-16，PR #148 合入 `main`（`bb438fd6`）。专题的任务和文档工单均已关闭。
提交 `74a7ed71f09b885bb22c90ca5d04b871cbc908f5` 的专题完成证据门禁为 `VERIFIED`，
覆盖 `tasks`、`contracts` 和 `suite`。GitHub Actions 运行 49797504435 第 5 次尝试的所有作业均通过。

本专题归档时，真实 WidgetKit 计价说明留给 RC 核对。2026-12-17 用户确认
中号和大号 Trust 卡的计价说明正常。三端同数据对账的范围见
[v0.10.0 联合验收结果](../v0-10-0-contract/tasks.md#联合验收结果)。
以下保留专题执行时的设计、任务及验收范围。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| ux/cli.md | [x] | [x] |
| ux/menubar.md | [x] | [x] |
| ux/widget.md | [x] | [x] |
| architecture.md | [x] | [x] |
| tasks.md | [x] | [x] |

UX 文档的 Draft 对应框架阶段，终版阶段在架构评审之后进行。成员 B 的桌面呈现已由用户 2026-12-08 决定
（CLI 提示加菜单栏健康页警告），Widget 的计价依据按 Round 1 CARP-R1-F3 在可信度视图中呈现，不再有待定选项。

以下任务条目由设计子代理在 Round 1 至 Round 3 修复、界面框架评审修复与架构、任务矩阵评审 Round 1 修复中起草，对应修订后的文档集；
矩阵中的勾选与评审状态由主控维护。

## 开始条件

本专题的 architecture 与 tasks（含「发布说明条目」）通过评审后，按 v0.10.0 版本契约的「合入顺序与实现基线」推进。

- 会话树专题完整合入 `main` 后，任务 #1 至 #9 开始或恢复实现。统一基线为包含该合并及文首 `782fbcbd` 的 `main`。PR #134 已合入于 `6355a28`，各任务按届时主线重新核对交集。
- #1 的计价编译版本与会话树 `TreeIndex` 在 #4 核对端到端缓存失效及复用。#6 在该基线上核对 `e2e_test.go` 与
  `gui-json-contract.json`，按实际变化更新金标。
- #2、#3、#4、#7、#9 逐项核对下列语义交叉和受影响的桌面及端到端金标。#5 依赖 #3、#4，#8 依赖 #7、#9。
- 核对：各任务开工前以本任务的实现基线、合入前以届时的 `main`，核对 architecture 中与本任务有关的现状描述与行号，与描述不符时
  先报告，不按旧描述实现。文首以 `782fbcbd` 为行号基线的声明保持不变，现在不按会话树分支改写行号。会话树已提交的 `a6b73a8e`
  （任务 1、2）和 `9245bb1c`（任务 3，分支 `t3/codex-session-tree-attribution`）与本专题有以下交叉面，开工时逐项核对（文件与
  函数名按这两个提交，以实现基线中的代码为准）：
  - `internal/usage/usage.go` 的 `readPriceResolver.priceForEvent`：对执行范围之外的 Codex 响应（Guardian 转发的响应），先于路由查找
    直接返回未归属路由。#2 的 `provableRoute` 以它返回的路由归因判断端点，`PriceDiagnostics` 也为身份候选调用它取路由
    （architecture §A2）；Guardian 免费规则读 `catalogSubscription` 的计费渠道，而后者凭这个路由认定第三方，并在没有明写凭据时凭
    `official/exact` 路由推定个人订阅（主线 `catalog_pricing.go:379-384`、`538-554`，requirements R3）；§C3 对账导出的 `route_*` 列
    也取自它（#5）。#2 核对这类响应的端点取证、免费判断、额度资格与诊断计数，#5 核对对账导出与放行谓词。
  - `internal/usage/usage.go` 的 `Stats` 改为经 `rereadTree` 重试调用 `readStats`，`Sessions` 与共用的事件读取（`requestEventSelect`、
    `eventsRange`）也有改动，`ParserVersion` 升为 12：#1 的 `CompiledPricingVersion`、#2 的覆盖检查调用处、#3 的 `StatsReport` 与
    `Summary` 新字段、#6 的 `PriceStatus`、#7 在同一只读事务中读取时效事实的位置随之核对；architecture §A2、§A3、§B3 与 §D 引用的
    `usage.go` 行号要重新确认。
  - `internal/usage/request_pricing.go`（#1 的规则摘要、#2 的原因码与 `ModelResolution`），以及
    `pricing_report.go`、`presentation.go`、`projected_events.go`、`session_usage.go`（#3 的报告字段与调用明细的数据来源
    `SessionUsagePage`，#4 的桌面投影）。
  - 测试与夹具：`internal/usage/catalog_pricing_test.go`、`pricing_repair_test.go`、`usage_test.go`（architecture §D 第 2 行以它们的
    行号说明既有测试不受影响，#2 按新位置复核）。`a6b73a8e` 对 `catalog_pricing_test.go` 不只是行号位移：它改写了其中涉及 Guardian
    与懒回填的用例 `TestModelsDevCodexSettingsOnCompressedAndLazyBackfill` 的行为期望，解析器版本 9 的旧来源即使字节未变也要先整体
    重放一次，同一 rollout 内继承的 `session_meta` 不重置已证 owner 的执行设置、不移动它后面的请求；#2 须保持这些期望通过。
    `internal/desktop/derived_cache.go` 在缓存头新增 `TreeIndex` 校验，与 #1 的计价编译版本、#4 的两类缓存复用回归同属缓存复用
    校验；`internal/desktop/fixtures_test.go`、`serving_cache_test.go` 是 §D 第 1 行的依据，也关系到 #4、#9 重新生成的 v1 夹具与
    快照性能金标。
  - 会话树任务 3（`terminal-and-json`，`9245bb1c`）改变了 `cmd/agentdeck` 中 `usage sessions` 与 `session show` 的调用形态。
    `usage sessions` 改读 `ReadSessionRows`（`a6b73a8e` 新增于 `internal/usage/session_tree.go`），`RunE` 返回它的 `partial` 与
    `warnings`，JSON 仍是数组，文本改由新文件 `session_tree_output.go` 的 `renderUsageSessionsReport` 输出。`session show --tokens`
    的 JSON 新增 `session_tree`，树覆盖不全时经 `withSessionTreeCoverage` 与 `writeResult` 新增的 `unwrapEnvelopeCoverage` 标为
    `partial`；文本的用量摘要与交互式查看器 TOKENS 区的摘要对树节点改用树的用量（`session_show_text.go`、`session_viewer.go`、
    `session_viewer_data.go`）。#3 的调用明细（`session show <id> --tokens` 与查看器的 TOKENS 区）与 #7 的 `usage sessions` 信封、
    `warnings` 与文本提示，按实现基线中的这一形态接入。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `identity-table` | [x] | [x] |
| 2. `identity-resolution` | [x] | [x] |
| 3. `identity-reporting` | [x] | [x] |
| 4. `identity-desktop` | [x] | [x] |
| 5. `identity-acceptance` | [x] | [x] |
| 6. `catalog-freshness` | [x] | [x] |
| 7. `freshness-reporting` | [x] | [x] |
| 8. `freshness-acceptance` | [x] | [x] |
| 9. `freshness-health` | [x] | [x] |

### 1. `identity-table`（成员 A）

- 范围：architecture §A1、§A4 的加载与校验部分、§A5。
- 内容：
  - 新增 `model-identities.json`：只有 `codex-auto-review` 一个条目，状态 `display_name`，`intervals` 为空，
    附 E3、E4 两条公开说明。
  - 加载器、校验、`sha256` 规范化；测试专用的夹具表注入入口（F-PRICING-1 的 `fixture.acme-route-alias`，
    F-PRICING-3 的 `fixture.relay-pool-alias`、`fixture.steady-alias`）。
  - 把身份表摘要写入 `loadInvocationRules` 的 digest；`CompiledPricingVersion()` 返回内置价目表版本加当前生效身份表的摘要
    （内置或注入的夹具表，architecture §A5），让派生缓存与发布快照的复用校验感知身份表变化。
- 文件：
  - `internal/usage/model-identities.json`（新增）
  - `internal/usage/model_identity.go`（新增）
  - `internal/usage/model_identity_test.go`（新增）
  - `internal/usage/request_pricing.go`
  - `internal/usage/usage.go`（`CompiledPricingVersion`）
- 验证：L1。覆盖校验失败的各种情形：
  - 区间重叠；
  - 起止不是 instant；
  - `evidence_class` 不是 `scoped_vendor_identity`；
  - 缺少 `vendor_dated` 来源或 `quote`；
  - `scope` 缺失；`scope.endpoint` 不是 `official`；`scope.include_channels` 缺失、为空，或含 `third_party`、`unknown`；
  - 试图从 `public_statements` 派生区间；
  - 摘要不符。

  另断言生产表没有任何区间；只换注入的身份表时 `CompiledPricingVersion()` 与 `RuleSet` 摘要都改变、内置价目表版本不变。
  两类缓存的端到端复用回归由 #4 负责。

### 2. `identity-resolution`（成员 A，依赖 1）

- 范围：architecture §A2。
- 内容：
  - 在 `evaluateCatalog` 中按「免费政策 → 身份 → 费率」加入解析步骤，`catalogCoverage` 路径同步；
    `ActualModel` 只作用于所在的一笔响应。
  - Guardian 免费规则的标签条件改看原始日志标签 `event.Model`，不看 `ActualModel` 覆盖后的模型（architecture §A2）。
  - `provableRoute`：端点与凭据各自取证。端点取路由归因（`official` 且 `exact`、`validThirdPartyRoute`、其余不可证）；
    凭据只取与该响应绑定、请求事实里明写的 `evidence.Channel`，`catalogSubscription` 由 `ChatGPT` 标记或 `official/exact` 推定的
    个人订阅不算（architecture §A2）。区间按时刻、端点、凭据三者同时成立命中，不命中时填 `unproven_detail`。计费渠道、PLAN STATUS
    与额度资格不变。不改 Codex 解析器。
  - `PriceDiagnostics` 为身份候选（身份表中有匹配 client、label 的条目）同样调用 `priceForEvent` 取路由，与明细一致。判断放在
    PR122 跳过空模型名事件之后，四个返回值与 `modelNotRecorded` 的含义不变。
  - 单笔 `response_fact` 也写 `ModelResolution`；目标缺费率时 `rate_missing` 为真、`PricedModel` 为目标、原因 `model_unresolved`。
  - 新增两个原因码，填充 `ModelResolution`（含 `route`、`scope`、`rate_missing`、`unproven_detail`）。
- 文件：
  - `internal/usage/catalog_pricing.go`
  - `internal/usage/request_pricing.go`
  - `internal/usage/usage.go`（覆盖检查调用处）
  - `internal/usage/catalog_pricing_test.go`
- 验证：L2，`internal/usage` 包定向用例：
  - F-PRICING-1 的 E1–E5 逐笔断言状态、原因码、`unproven_detail` 和金额，E2 与 E3 跨区间终点；
  - F-PRICING-3 的 P1–P10 逐笔断言，P4 与 P9 跨两段相接区间的边界；
  - requirements.md F-PRICING-1 单元级补充的每一项：同一区间的路由负例（API key 端点未证、第三方、都不可证、
    官方但凭据为个人订阅、官方但请求事实没有凭据）各自断言 `route` 与 `route_not_covered`；已证身份但缺费率；
    未知标签 `fixture-mystery-model`；单笔 `response_fact` 不推广，目标缺费率时写 `rate_missing` 与目标；免费；
    免费与响应事实交叉（$0、`free_activity`、额度样本排除、计价方案）；`experimental`；目录优先；区间重叠加载失败；
  - architecture §A2 的三条分别断言：没有凭据证据的官方调用不命中且计费、额度资格不变；标准执行档、明写 `api_key` 的
    `acme-route-alias` 在明细中计价、在 `PriceDiagnostics` 中不计入未计价，改为 fast 执行档结论相同；现有 Guardian 免费与额度资格不变；
  - architecture §A3 的 A3-SPLIT 逐笔断言：02:00 落 S1 计价，09:30 落 S2 缺费率，11:00 落 S2 按 10:00 生效的价格计价，
    11:30 端点未证为 `model_mapping_unproven`；
  - 三种计价预期（免费、已证身份且有费率、已证身份但缺费率）各自独立断言；
  - 生产表下没有 `response_fact` 且免费政策不适用的 `codex-auto-review` 调用为 `model_mapping_unproven`；
  - 只有 `ChatGPT` 标记、没有 `Channel` 的 Codex 调用（与现有解析器的产出相同）凭据为空，计费渠道仍为个人订阅；
  - 空模型名事件仍只计入 `modelNotRecorded`，不进入身份候选；
  - 现有 guardian 用例与 PR122 的 `TestPriceDiagnosticsValidatesLiteLLMProvenanceAndCountsDistinctModels`、
    `TestModelsDevBillingRates` 保持通过。

### 3. `identity-reporting`（成员 A，依赖 2）

- 范围：architecture §A3（CLI 部分）、§A4 的 status 与 list 输出、ux/cli.md 成员 A。
- 内容：
  - 调用明细的 `MODEL MAPPING` 与 `PRICE RULE` 追加；
  - `usage stats` 与 `usage summary` 共用的 `MappedModel` DTO 与渲染函数：每个映射组一项（architecture §A3 的映射组字段，
    含 `evidence_class`、`priced_calls`、`rate_missing_calls`，按真实起点排序，响应事实组在后），先 `MAPPED` 后 `UNPRICED`；
    `unpriced_models` 为空时不输出 `UNPRICED`，与主线相同（实现以 ux/cli.md 为准，原型 `mappingSummaryLines` 已同步）；`usage summary`
    没有 `Pricing` 的合成分支保持主线现状，两类行都不输出；`unpriced_models` 新增 `unmapped_unpriced_calls`、`unmapped_reasons`；`UNPRICED` 的原因短语先看 `unmapped_reasons`，为空时
    再看缺费率的映射组（`confirmed model has no price`），与未知标签的 `no price for this model` 区分；`usage summary` 新增
    `unpriced_models`；
  - 空模型名（PR122）：新的 `UNPRICED` 行写 `(no model)`，JSON 的 `model` 仍为空串；PR122 已有的 `UNPRICED MODELS` 条目与
    `usage summary` 模型行不变（architecture §A3「兼容性」）；
  - `price list` 的身份说明与公开说明，`price status` 的身份表行；
  - 对应的 JSON（位置按 architecture §B3「JSON 位置」，CARP-TASKS-R5-F1）：调用明细的 `model_resolution`；两个报告 `data`
    对象内的 `mapped_models`、`unpriced_models`；`price status` 的 `data.model_identities`；`price list <标签>` 的信封顶层
    `identities`，`data` 仍是 `[]EffectivePrice` 数组。`output.Envelope` 新增可选字段 `Identities`，`price list` 的 `RunE` 包装、
    `writePriceEnvelope` 解包，与 `session_selection` 同一方式。
  - `usage stats` 的 `--top` 帮助文本（主线 `main.go:4344`）改为只指 `UNPRICED MODELS` 列表；只有这一处文案变化（architecture
    §D 第 4 行）。改后全文：

    ```text
    Text-list cap for MODELS/PROVIDERS/UNPRICED MODELS/per-model CACHE/cache sessions: unset keeps each section's default cap, 0 shows every row, N overrides the cap to N. TREND, CLIENTS and the UNPRICED line are unaffected; --format json always has every row.
    ```

  - 随新的 `UNPRICED` 行失效的既有断言（architecture §D 第 4 行）。新行按 ux/cli.md 不截断，列出全部未计价模型，不受 `--top`
    影响；`UNPRICED MODELS` 列表仍按默认 12 条和 `--top` 截断，JSON 列出全部。新行的写法以 ux/cli.md 为准。按第 4 行逐条修改：
    - `cmd/agentdeck/usage_stats_text_test.go` 中按全文统计 `unpriced-` 的四条测试：`TestUsageStatsUnpricedModelsAreCappedOnlyInText`
      （`227` 的计数、`230-234` 的逐项检查与 `235` 的「全文不含 `unpriced-12`」）、`TestUsageStatsTopFlagOmittedKeepsSharedTopNDefaults`
      （`444`）、`TestUsageStatsTopFlagPositiveOverridesAllListedCaps`（`474`）与 `TestUsageStatsTopFlagExplicitZeroRestoresFullText`
      （`515`）。计数与逐项检查限定在列表条目内，期望值与页脚断言不变；`235` 改为列表不含 `Codex/unpriced-12`、新行含 `unpriced-12`；
      四条测试另断言新行在默认、`--top 3` 与 `--top 0` 下都列出全部 13 个名字。
    - `cmd/agentdeck/contract_test.go` 的 `TestModelsDevCLIUsesSingleFormattedCost`：把两个名字改写进 `stats.UnpricedModels`，保留
      `Totals.Pricing`，`713` 的三项断言不变；`requestPricingFields` 在 `details` 为假时的输出不变，`usage summary` 不再从中取 `UNPRICED`。
    - `TestUsageStatsBalancedBaselinesAtFixtureWidths` 的 10 个 SHA-256 基线：逐个宽度核对输出后重新填写。
- 文件：
  - `cmd/agentdeck/pricing_text.go`
  - `cmd/agentdeck/main.go`（`renderPriceStatus`、`renderPriceList`、`price list` 的 `RunE`、`writePriceEnvelope`；`usage stats` 的
    `--top` 帮助文本，主线 `:4344`）
  - `internal/output/output.go`（`Envelope.Identities`）
  - `cmd/agentdeck/usage_stats_layout.go` 与其他 stats 渲染文件
  - `cmd/agentdeck/usage_family_text.go`（`usage summary` 的文本，`renderUsageFamilySummary`，主线 `:51`）
  - `cmd/agentdeck/usage_stats_text_test.go`：四条按全文统计 `unpriced-` 的既有测试（主线 `:216`、`:437`、`:460`、`:501` 起）与
    `TestUsageStatsBalancedBaselinesAtFixtureWidths` 的哈希基线（主线 `:1066` 起）
  - `cmd/agentdeck/contract_test.go`：`TestModelsDevCLIUsesSingleFormattedCost` 的统计文本输入（主线 `:702-713`）
  - `cmd/agentdeck/main_test.go`：`--top` 帮助文本的新断言（主线没有断言这段文本的测试）
  - `internal/usage/usage.go`（`StatsReport`、`Summary`、`PriceStatus`、`PriceList`）
  - `internal/usage/price_reporting.go`（`price list --at` 用的 `PriceListAt` 与两条路径共用的 `reportPriceList`，主线 `:20-24`）
  - `internal/usage/pricing_report.go`
  - 金标 `cmd/agentdeck/testdata/phase7/gui-json-contract.json`（`usage.summary`、`usage.stats` 与 `price.status` 的 `data`）：
    以 `UPDATE_AGENTDECK_GOLDEN=1` 运行 `TestIsolatedEndToEndFlow` 重新生成，生成逻辑在主线 `cmd/agentdeck/e2e_test.go:346-357`；
    `cmd/agentdeck/contract_test.go` 只读取这份金标（`loadGUIContract`，主线 `:48`）。#6 已合入时这个测试已固定 `commandNow`
    （architecture §B6「端到端金标的时钟」），照此生成；#6 未合入时测试里还没有本专题随日期变化的输出，#3 不引入也不依赖这个时钟。
- 验证：L2，`cmd/agentdeck` 与 `internal/usage` 定向测试。JSON 位置单独断言：`agentdeck --format json price list codex-auto-review`
  的 `identities` 在信封顶层、与 ux/cli.md 示例一致，`data` 仍是数组；完整列表与不是身份表标签的过滤没有 `identities` 字段；
  `price status` 的身份表摘要在 `data.model_identities`。文本金标与 ux/cli.md 的成员 A 标本逐字符一致，
  包括五个路由负例（含 `invocation-official-no-credential`）、缺费率、未知标签、单笔响应事实缺价
  （`invocation-response-fact-no-rate`）与免费交叉的调用明细，以及 `summary-response-fact`、`stats-split` 两个汇总；
  在 `NO_COLOR` 和窄终端两种条件下都要核对；`usage stats` 与 `usage summary` 的 `mapped_models`、`unpriced_models` 相同。
  以下入口各自在注入调用即失败的 HTTP 客户端下断言零 HTTP 调用（architecture §B5）：`price list <标签>` 的身份说明、
  `price status` 的身份表行、两个报告的映射字段，以及调用明细的 `MODEL MAPPING`、`PRICE RULE` 与 JSON `model_resolution`：
  `session show <id> --tokens` 与交互式会话查看器 TOKENS 区的数据函数（architecture §B5；两处共用 `requestPricingFields`，
  `usage sessions` 没有调用明细，CARP-TASKS-R5-F3）。PR122 的 `TestUsageSummaryTextNamesUsageWithoutAModel`、
  `TestUsageStatsNamesUnpricedUsageWithoutAModel`、`TestFullCheckReportsUsageWithoutAModelNameApartFromUnpricedModels` 保持通过。
  architecture §D 第 4 行的四条计数测试改在列表条目内计数后通过，截断与页脚断言不变，新行在默认、`--top 3` 与 `--top 0` 下都列出
  全部名字；`TestModelsDevCLIUsesSingleFormattedCost` 改输入后 `713` 照旧通过；哈希基线按核对过的输出更新。第 4 行列出的版面测试与
  取首个包含行的测试不改期望值并通过；版面若有改变，作为输出变化提交评审。
  另补三条用例：`unpriced_models` 为空时，`usage stats` 的两个分支与 `usage summary` 都没有新的 `UNPRICED` 行，有映射组时只有
  `MAPPED` 行，没有 `Totals.Pricing` 的分支照旧写 `No unpriced models in this range.`；没有 `Pricing` 的合成 `usage summary`
  文本与主线相同，不含 `MAPPED` 与新的 `UNPRICED` 行；`usage stats` 的 `top` 标志说明与上文全文一致。
  另用 PR #122 的输入（`client=antigravity`、`model=""`、`missing_components=["output"]`）断言（CARP-CLI-R3-F1）：
  - `usage stats` 与 `usage summary` 的新 `UNPRICED` 行都写 `(no model)`，JSON 的 `model` 仍为空串；
  - 同一状态下 `doctor --full` 的 `model_not_recorded` 仍是独立的 `ok` 信息行，`count` 等于空模型名的事件数，这些事件不计入
    doctor 的 `unpriced_models` 计数。

  文本与 ux/cli.md 的 `stats-no-model`、`summary-no-model` 标本逐字符一致。

### 4. `identity-desktop`（成员 A，依赖 2）

- 范围：architecture §A3（桌面与 Widget 部分）、ux/menubar.md 成员 A、ux/widget.md。
- 内容：
  - `PricingRow.Mappings`（映射组字段加显示用的 `from_date`、`until_date`）与 `PricingRow.UnmappedUnpricedCalls`、
    `UnmappedReasons`；`PresentationPricingItem.MappedIdentifiers`（按标识分组：`groups[]` 为映射组字段，另有
    `unmapped_unpriced_calls`、`unmapped_reasons`）与只含未映射标识的 `UnpricedReasons`（architecture §A3）。
  - Swift 解码与文案：`DesktopCopy`、`MenuBarViewModel.reasonCopies` 和悬停说明；组次序按真实起点；组头按三分计数写全部已计价、
    全部缺价或部分；单笔响应事实组的依据句；「其余调用」原因取 `unmapped_reasons`；渠道词表与次序同原型 `src/pricingBasis.js`；
    缺费率映射与未知标签各用自己的句子。
  - Widget 可信度中号覆盖标签（按不同标识计数，未计价为 0 时省略）与大号「计价依据」便签：分组、组内计数、续行、
    每行独立的键、4 行预算（先为「另有」行与结尾句留位）、「另有」行、完整时信息底色且不写结尾句，以及规则 9 的高度回退
    （`ViewThatFits` 按 4、3、2 行候选），规则见 ux/widget.md 与原型 `src/widgetPricing.js`；完整且有映射时覆盖百分比仍可见。
  - 显示未计价标识时一律经 PR122 的 `UnpricedIdentifierName.shown`，包括大号便签中没有映射组的标识；没有模型部分的标识（空串或
    以 `/` 结尾）不附原因短语（ux/widget.md 规则 5）。「另有」只汇总可见行还没有交代的标识，组行写出组内缺价或缺其他价格时
    即已交代（规则 7）。
  - 大号便签的原因短语与菜单栏主金额说明同一规则（ux/widget.md 原因表，CARP-WG-R4-F1）：`model_unresolved`、
    `model_mapping_unproven`、`model_experimental` 各有短语，其余原因码（如已知模型只缺某个价格组件时的 `component_unmetered`）
    在标识行与「其余」行都写 `DesktopCopy.moneyPartlyUnpriced`，不落入「没有价格的模型」。
  - 金标与夹具（architecture §A3「需要更新的金标与夹具」、§D 第 6、7 行，CARP-TASKS-R7-F2）：
    - `gui-json-contract.json` 以实现基线（「开始条件」）中的版本为底，由 `TestIsolatedEndToEndFlow` 重新生成。#6 已合入时，沿用其中固定的
      `commandNow`（architecture §B6「端到端金标的时钟」）；未合入时，测试里还没有本专题随日期变化的输出。
    - 逐字节比对的三份生成产出中，每个计价项都多出 `mapped_identifiers`（没有映射时为空数组）。
      - `desktop/fixtures/v1/snapshot-complete.json` 与 `snapshot-empty-client.json`：以
        `AGENTDECK_UPDATE_FIXTURES=1 scripts/run-go-test.sh ./internal/desktop -run TestCanonicalFixturesAreReproducibleProducerOutput`
        重新生成。
      - `cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`：以
        `AGENTDECK_UPDATE_SNAPSHOT_PERFORMANCE_FIXTURE=1 scripts/run-go-test.sh ./cmd/agentdeck -run '^TestSnapshotPerformanceContractSyntheticCorpus$'`
        重新生成。

      三份都以 2026-08-13T10:00:00Z 生成。#9 已合入时，其中已有 `time_in_future` 的时效行（§B6），#4 重新生成后健康部分保持不变；
      未合入时，健康部分与实现基线中的相同。两种情况下，差异都只在 `pricing.items[]` 中。
    - Swift 新字段可选。以下旧形状的输入不重新生成：`snapshot-legacy.json`、手写的 `pricing-display.json`，以及
      `apps/macos/AgentDeckAppTests/MenuBarCases/*.json`。
- 文件：
  - `internal/usage/presentation_pricing.go`、`internal/usage/presentation.go`
  - `cmd/agentdeck/testdata/phase7/gui-json-contract.json`（以 `UPDATE_AGENTDECK_GOLDEN=1` 运行 `TestIsolatedEndToEndFlow`）
  - `desktop/fixtures/v1/snapshot-complete.json`、`snapshot-empty-client.json`（以 `AGENTDECK_UPDATE_FIXTURES=1` 运行
    `TestCanonicalFixturesAreReproducibleProducerOutput`）
  - `cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`（以 `AGENTDECK_UPDATE_SNAPSHOT_PERFORMANCE_FIXTURE=1`
    运行 `TestSnapshotPerformanceContractSyntheticCorpus`）
  - `apps/macos/AgentDeckShared/DesktopWire.swift`
  - `apps/macos/AgentDeckApp/DesktopCopy.swift`、`MenuBarViewModel.swift`、`Localizable.xcstrings`
  - `apps/macos/AgentDeckWidget/WidgetDomain.swift`、`WidgetViews.swift`
  - 对应的 Swift 测试
- 验证：
  - L2：Go 定向测试，以及 `internal/desktop` 定向回归；F-PRICING-1、F-PRICING-3、完整变体与 A3-SPLIT 的投影字段逐项断言，
    A3-SPLIT 的菜单栏行、Widget 项与 #3 的 CLI DTO 次序、计数、剩余字段相同。
  - 缓存复用的端到端回归（architecture §A5）：目录、数据库与时间窗不变，只把注入的身份表从 A 换成 B，派生缓存不复用、
    投影改变；已发布快照读取返回 `ErrServingInvalid`，`ReadOrBootstrapServingSnapshot` 给出按 B 的结果；换回 A 时同样失效。
  - 桌面映射组投影在注入调用即失败的 HTTP 客户端下零 HTTP 调用。
  - 重新生成的三份逐字节产出，与生成前相比差异只在 `pricing.items[]`：每项多出 `mapped_identifiers`（空数组），`unpriced_reasons`
    是否出现取决于实现的空值写法；健康部分与生成前逐字节相同。#9 已合入时，健康部分包含 `price_freshness` 行；未合入时，与实现基线中的相同。
  - 按 `desktop/fixtures/v1/README.md` 对五份 v1 夹具运行 `swift desktop/fixtures/v1/verify.swift …`，退出码为 0。它的计价项只解码
    `period`（architecture §D 第 7 行）。
  - 用隔离脚本跑 macOS Swift 测试，包括旧快照（没有新字段）的解码，覆盖 `snapshot-legacy.json`、`pricing-display.json` 与 5 份
    `MenuBarCases/*.json`；以及 Widget 便签的行与键、中号计数、4、3、2 行三个候选的预算边界；
    PR122 的 `testUnpricedIdentifierWithoutAModelIsShownInWords` 保持通过。另断言复评 Round 3 的两组反例（原型
    `src/widgetPricing.test.js` 的同名用例）：3、2、1 个 `calls=2、priced_calls=1、rate_missing_calls=0` 的已映射标识在 4、3、2 行
    预算下只有组行与结尾句、没有「另有」；空串与 `antigravity/` 在便签中写「客户端未记录模型的用量」及其前缀形式，不写原因短语。
    另断言复评 Round 4 的反例：`gpt-5.4` 只缺 output 的标识行、已映射标识只缺 cache_write 的「其余」行在中英文下都写
    「部分调用没有价格」/ `Some calls have no price`，未证身份、实验模型、已证目标缺费率与空标识的写法不变。
- 原型：菜单栏与 Widget 标本已在设计阶段生成，见 ux/menubar.md、ux/widget.md。终版阶段如有改动，同步更新标本。

### 5. `identity-acceptance`（成员 A，依赖 3、4）

运行宿主或注册前检查前，在版本主控的 `ad-v0-10-0-contract-assemble` 记录中确认本机、本轮时段已签发给自己。此时段与会话树任务 4、小组件任务 4 跨账户共用。须等主控确认前轮收尾并记录释放；中断时按原轮记录接手清理。计价实现仍在会话树合入后开始。

- 范围：requirements 成员 A 验收第 3、4 条；architecture §C2、§C3。
- 内容：
  - 实现 Widget 验收宿主 `scripts/run-macos-widget-acceptance.sh`（architecture §C2）：Debug 身份检查、团队签名并保留 entitlements、
    注册检查、隔离 HOME、Debug App Group 的在用检查（只有验收副本的宿主在运行）、桥接与备份恢复（每次写入与恢复前核对摘要，
    不一致即停止）、`--reload-widget-timelines`、清理。这个宿主同时运行菜单栏，成员 A 的菜单栏与 Widget 验收都在它上面做。
  - 注册检查分两种模式（architecture §C2，CARP-ARCH-R2-F3）：`check-macos-widget-registration.sh` 新增 `--before-registration`
    （清单为空或只有候选路径时通过，出现其他路径即退出 1）与 `AGENTDECK_PLUGINKIT`；不带选项时行为不变，仍要求恰好一条候选
    注册，发布工作流照旧使用。注册前用前一种，注册后用后一种。
  - 带 `pricingacceptance` 标签的验收入口：`build-macos-app.sh` 新增可选的 `AGENTDECK_GO_TAGS`（默认空）；`agentdeck acceptance
    seed-pricing --fixture <F-PRICING-1|F-PRICING-3|F-PRICING-3-complete|unproven>` 按夹具原值写合成 Codex 会话文件、夹具身份表与
    验收时钟；解析器读夹具字段 `agentdeck_acceptance_credential` 写成 `Channel`；身份表加载器读隔离 HOME 中的夹具表。
  - 验收时钟（architecture §C2「时钟」、§B6）：带标签的 helper 读 `<HOME>/.agentdeck-acceptance/clock.json`，设置进程时钟
    `commandNow` 与 `time.Local`，并提供 `agentdeck acceptance set-clock`；`desktopNow`、`runClientNow` 默认转调 `commandNow`。
    #6、#7 尚未合入时，`commandNow`、`newUsageService` 与 `usage` 报告窗口的接入由本任务加入（§B6「归属」），已合入则复用。
    Debug App 在隔离 HOME 下读同一文件，注入 `MenuBarViewModel(now:)`、`DesktopRefreshCoordinator(wallNow:)` 并设置
    `NSTimeZone.default`；Debug Widget 读容器中的 `acceptance-clock.json`，注入 `WidgetSurfaceModel` 的 `now`，条目日期不变。
    helper 与 App 两端若 #8 已合入则复用，Widget 一端由本任务实现。
  - 在宿主中按 architecture §C2 的场景，对 CLI 文本、CLI JSON、菜单栏（归因页悬停与主金额说明）和 Widget（可信度小号、中号、大号）
    逐一做渲染验收：F-PRICING-1；F-PRICING-3（多段映射、四行预算）；F-PRICING-3 的完整变体（信息底色、没有结尾句、没有供应商分区）；
    没有映射。记录每个场景大号便签实际取的行数候选。证明系统真的渲染了：注册只有验收副本、Team ID 与 App Group 前缀一致、桥接文件的
    SHA-256 与源一致、用户截图中出现只属于夹具的文字。
  - 在已批准的历史副本上，改动前后各算一次，按 requirements.md 成员 A 验收第 4 条的维度分类计数，核对只有
    「`model_unresolved`、没有身份依据、免费政策不适用」一类的原因改变，各类的已计价数量、金额与额度资格不变，其他差异作为
    缺陷报告。按 architecture §C3 执行：
    - 来源集合（CARP-TASKS-R1-F1）：只计主控派发时给出的两个已批准会话来源目录（或等价的显式文件集合）中的 2,226 个来源文件；
      隔离 HOME 中的数据库、缓存与运行状态不在其内。首次计算逐文件 SHA-256 与按路径排序的清单摘要；文件数不是 2,226 就停止；
      派发说明带有可信参考摘要时才比对，没有时这次结果只作首次观察记录；
    - 每次计算用新的隔离 HOME，以 APFS 克隆放入来源，先运行 `agentdeck usage scan`；基线为实现时的合并基（含会话树任务 1 至 3
      已评审的产品代码与 `782fbcbd`，见「开始条件」）的默认构建，候选为送审提交的默认构建，记录两者的提交 SHA、二进制 SHA-256 与
      内置目录版本。成员 B 是否已合入只决定基线是哪个提交；
    - 导出（CARP-ARCH-R3-F2）：新增公共导出文件与候选适配（都带 `agentdeck_acceptance` 标签），按 architecture §C3 的列表逐事件
      导出：身份键（`client`、NUL、`event_key` 的 SHA-256）、UTC 时刻、原始标签与活动标记、`ActualModel` 证据、明写的凭据渠道、
      ChatGPT 标记、路由归因、计价模型、计价状态、币种、金额与已知小计、计费渠道、订阅结果、额度资格与理由、免费政策命中、原因，
      以及候选专有的身份层各列。依据列只取 `evaluateCatalog` 实际读的依据，不由结果反推。基线在干净检出中只加入公共文件与基线
      适配，不改生产代码；基线适配已在 `782fbcbd` 上探针验证（architecture §C3），合并基不同时先在合并基上编译；
    - 窗口与计算时刻：第一次基线扫描后由 `TestPricingReconcileWindow` 读已入库事件的最早与最晚 UTC 日期，结束日期含当天，取
      `[起始 00:00Z, 结束次日 00:00Z)`，之后不变。计算时刻显式给出，不早于结束日期次日 00:00Z，两边第一次用同一时刻。窗口与
      时刻都不读本机时钟；
    - 合成对照：`TestPricingReconcileExportControls` 在基线与候选上各运行一次。三组对照（同计费渠道不同依据、同计价模型不同
      `ActualModel` 证据、同为空金额不同已知小计）都分得开，重复键、空键与窗口外事件被拒绝。比对器放行九项条件全部成立的原因
      变化；三个负例在内存中改写导出构造，同样的原因变化出现在原始标签不是 `codex-auto-review`、客户端不是 `codex`、
      `actual_model` 非空的事件上，三者都被报为缺陷（architecture §C3，CARP-TASKS-R5-F2）。2026-12-08 的基线探针用的是收窄前的
      放行条件，收窄后的谓词与负例由本任务首次运行；
    - 先证同一集合：`TestPricingReconcileCompare` 对基线与候选、候选的两次计算各比一次键集合，报告键数、不匹配键数与可定位的差集
      （身份键、`client`、UTC 时刻、原始标签；不含原始键、会话或路径）。差集不为空就停止并报告；
    - 再比业务字段：按键逐列比较全部共享列，只放行 architecture §C3 第 5 步那一种原因变化：`client` 为 `codex`、`raw_model` 为
      `codex-auto-review`、`actual_model` 为空、`free_policy_hit` 为 `false`、基线 `reasons` 恰为 `model_unresolved`、候选
      `reasons` 恰为 `model_mapping_unproven`、`resolution_state` 为 `display_name`、`resolution_evidence` 为 `unverifiable`、
      `unproven_detail` 为 `no_interval`，九项同时成立且其余共享列全部相等；否则都是缺陷。`codex-auto-review` 事件按验收第 4 条
      分类，按币种汇总两边的计价数、金额、已知小计与额度资格；再按 UTC 日期汇总全部事件；
    - 候选在更晚的计算时刻再导出一次，换时比对的集合与每一列都相同；不比较 `generated_at`、`range.to` 或任何命令的整个 JSON；
    - 计算之后对同一组 2,226 个文件按同样的排序与格式重算清单，与首次结果相同，确认来源未被改动。

    验收记录写明 architecture §C3 列出的各项，并与 2026-12-06 的已有观察对照。
  - 发布说明条目：按[发布说明条目](#发布说明条目)专节的要求，把成员 A 的条目文本写进该专节的成员 A 代码块，随本任务一起送评审。
- 文件：
  - `scripts/run-macos-widget-acceptance.sh`（新增）
  - `scripts/check-macos-widget-registration.sh`（`--before-registration`、`AGENTDECK_PLUGINKIT`）与
    `scripts/test-macos-widget-registration.sh`（新增）
  - `scripts/build-macos-app.sh`（`AGENTDECK_GO_TAGS`）
  - `cmd/agentdeck/main.go`（`commandNow`、`newUsageService` 与报告窗口；#6、#7 先合入时复用）
  - `cmd/agentdeck/acceptance_pricing.go`、`internal/usage/acceptance_pricing.go`（新增，`//go:build pricingacceptance`）
  - `cmd/agentdeck/acceptance_clock.go`（新增，带标签；#8 先合入时复用）
  - `internal/usage/pricing_reconcile_export_acceptance_test.go`（公共部分）与 `internal/usage/pricing_reconcile_adapter_acceptance_test.go`
    （候选适配；基线另用一份基线适配），都新增，`//go:build agentdeck_acceptance`，architecture §C3
  - `apps/macos/AgentDeckApp/AgentDeckApp.swift`（Debug 隔离模式下的时钟注入；#8 先合入时复用）
  - `apps/macos/AgentDeckWidget/WidgetTimeline.swift`、`WidgetViews.swift`（Debug 下的时钟读取与注入）
  - 定向测试：
    - 默认构建下 `agentdeck acceptance` 为未知命令、夹具字段被忽略、身份表不读隔离 HOME、`clock.json` 被忽略；
    - 带标签时 `commandNow` 与 `time.Local` 取文件值、校验失败报错；时钟文件的时刻与墙钟不同，独立验收成员 A 用到的三条命令
      （architecture §B6「归属」，CARP-ARCH-R3-F1）：`agentdeck --format json usage stats --period all --no-scan` 与
      `agentdeck --format json usage summary daily` 的窗口与 `generated_at`、`agentdeck --format json desktop snapshot
      --wire-version 1` 用量部分的 `from` 与 `to` 都取文件时刻；不断言健康行，不依赖 #9。§B6 验证表的五组、共六条命令由 #8 负责；
    - 注册检查的两种模式：`scripts/test-macos-widget-registration.sh` 用替身 `pluginkit` 输出，逐一断言 §C2 表中四种清单的退出码；
    - 对账导出的合成对照：`scripts/run-go-test.sh -tags agentdeck_acceptance -run '^TestPricingReconcileExportControls$' ./internal/usage`
      在候选上通过，并在基线的干净检出（只加公共文件与基线适配）上通过；
    - Swift 下读到时钟文件时 `WidgetSurfaceModel` 用固定时刻而条目日期不变
  - 验收记录
  - 本文「发布说明条目」专节的成员 A 代码块
- 验证：定向测试（L2）；Widget 验收宿主与注册检查的离线替身测试（L1）用 `make check-macos-widget-acceptance`，即
  `bash scripts/test-macos-widget-registration.sh` 与 `python3 -I -B scripts/test-macos-widget-acceptance.py`：只用替身
  `pluginkit` 与内存宿主，不需要桌面会话、签名身份，不注册真实 bundle，也不碰真实状态，CI 的 `desktop` 任务与 `release-verify`
  都会运行；真实宿主 `scripts/run-macos-widget-acceptance.sh` 只在原生时段运行，不接入 CI。其余为人工验收，现阶段不执行。
  执行时遇到系统授权提示、容器已被占用或自动化完成不了的步骤，按 architecture §C2 处理。全量测试在评审 PASS 后跑一次，
  或由 CI 代替。发布说明条目为 L0，按专节列出的步骤评审。

收尾结论与范围：载体具备合成身份夹具、CLI 核对和 Widget 宿主的离线替身检查。
真实副本对账绑定原先的候选和获准来源，组合树仍需判断能否复用或重测。菜单栏渲染
按最终候选和桌面时段验收。真实 WidgetKit 移至 RC。

### 6. `catalog-freshness`（成员 B）

- 范围：architecture §B1、§B2、§B3 的 `price status`、§B5、§B6 的 `price` 命令入口。
- 内容：
  - 在 `settings` 中记录 `price_catalog_confirmed_online:<content_sha256>` 与 `price_update_last_attempt`，
    失败路径归类 `error_class`。成功时两个键写在 `activateModelsDevCatalog` 返回之后、提交之前，不写进它对 serving revision 的
    保存与恢复之间（architecture §B1「写入位置」）。
  - 在 `usage` 中实现纯数据 `PriceFreshnessFacts`、`PriceFreshnessInputs`，纯判定 `JudgeFreshness` 与 `CatalogFreshness`，
    只读读取 `ReadPriceFreshnessFacts` 与服务方法 `PriceFreshness`（architecture §B2、§B4）；`usage` 不引用 `doctor`。
  - 按当前内容摘要选取确认：确认键与「摘要等于内置原始摘要时的内置 `retrieved_at`」取较晚者；首次出现时刻同样计入内置时刻。
  - `PriceStatus` 输出 `freshness`（含 `basis_at`；晚于本机时保留依据性质），`price status` 文本输出四行与动作提示；
    `FIRST SEEN` 不注明来源，下限措辞不断定内容来源。
  - 最近一次失败是否计入，按 requirements R10 的同一条规则（时刻异常时只要失败；失败没有时刻时照样计入并写「时刻未记录」）。
  - 四种情形（architecture §B2、§B3，CARP-ARCH-R2-F2）：`ReadPriceFreshnessFacts` 只读目录级字段、逐个解析时刻，不经
    `loadCatalogRows`，并给出当前内容是否可辨认；当前目录的选择与 `currentCatalogRows` 共用一个只看目录级字段的函数。
    候选只限至少有一行 `model_prices` 能联接的 models.dev 目录，激活设置指向孤立目录时不选它。激活时刻缺失、为空串或为零值时
    按主线 `modelsDevActivation` 回退到该行的 `imported_at`，非空却无法解析才不可辨认。
    `PriceStatus` 先读时效事实再调用 `priceListAt`：费率可用时（情形 1、2）STATUS 表与既有字段照旧，只按 `freshness` 输出时效行；
    费率目录损坏时（情形 3、4）按用户 2026-12-08 的决定保留基线报错：文本与 JSON 都由 `execute` 输出错误、退出码 1，不输出时效，
    不新增字段（architecture §B3）。孤立目录的时刻损坏让第二步 `priceHistory` 报错，同样保持基线出口。`price list` 与计价路径不变。
  - 进程时钟（architecture §B6）：`cmd/agentdeck` 新增 `commandNow` 与 `newUsageService`，`price` 命令的服务与结果信封都取它；
    `desktopNow`、`runClientNow` 默认转调它。#5 先合入时复用。
  - 端到端金标的时钟（architecture §B6「端到端金标的时钟」，CARP-TASKS-R6-F1）：在 `TestIsolatedEndToEndFlow` 替换
    `runClientNow`、`desktopNow` 的同一处（主线 `cmd/agentdeck/e2e_test.go:34-41`）把 `commandNow` 固定为 2026-12-02T13:00:00Z，
    与 `desktopNow` 共用一个时刻值，在同一个 `t.Cleanup` 中恢复；`runClientNow` 保持 2026-07-14T00:00:00Z。`commandNow` 由 #5
    先引入时，这一处仍由本任务加。随后以 `UPDATE_AGENTDECK_GOLDEN=1` 运行这个测试重新生成 `gui-json-contract.json`。
- 文件：
  - `internal/usage/price_update.go`
  - `internal/usage/usage.go`（`PriceStatus`）
  - `internal/usage/catalog_rows.go`（只看目录级字段的目录选择函数）
  - `internal/usage/catalog_freshness.go`（新增）
  - `internal/usage/catalog_freshness_test.go`（新增）
  - `internal/usage/usage_test.go`（既有更新测试核对时效设置）
  - `internal/usage/pricing_repair_test.go`（文件重导入与 serving revision）
  - `cmd/agentdeck/desktop.go`（`desktopNow` 默认使用 `commandNow`）
  - `cmd/agentdeck/main.go`（`renderPriceStatus`、`commandNow`、`newUsageService`）
  - `cmd/agentdeck/e2e_test.go`（`TestIsolatedEndToEndFlow` 固定 `commandNow`，断言 `price status` 的时效值）
  - 金标 `cmd/agentdeck/testdata/phase7/gui-json-contract.json`（`price.status` 的 `data.freshness`），以及 `price status` 文本与
    JSON 的标本金标
- 验证：L2。覆盖 F-PRICING-2 表中全部场景（含恰好 1 天、失败没有时刻、时刻缺失且失败、首次出现晚于本机且失败），以及：
  - 720h 边界；
  - 跨夏令时；
  - 替身 HTTP 的成功、同内容与失败；同内容下载走激活函数的同选择路径，时刻与已存激活时刻不同，提交后 `serving_generation.revision`
    大于下载前；
  - 文件导入不调用 HTTP；
  - 文件导入内置快照的相同字节沿用内置确认（`file-of-bundled`）、导入不同字节按下限、之后联网重下载以新确认为准；文件导入不改已有确认时刻；
  - 缺年龄依据与硬错误分开断言（CARP-TASKS-R3-F1）：
    - 缺年龄依据（情形 1）在基线中没有正常入口（architecture §B2「情形 1 没有正常入口」），只以 `CatalogFreshness` 的纯输入与渲染器
      单元测试断言 `unknown`、`time_missing`，有失败时带失败；渲染结果与 ux/cli.md 的 `time-missing` 单元样板一致，不作为命令输出；
    - 确认值损坏（情形 2，损坏夹具，不是正常入口）：当前摘要的确认键值无法解析，`price status` 照常成功，`freshness` 为
      `content_lower_bound`；
    - 当前目录损坏（情形 3，当前用户目录的 `effective_from` 为 `not-a-time`、没有确认键；最近一次失败没有与有各一）：
      `price status` 文本的标准输出为空、标准错误为 `time.Parse` 原文、退出码 1；`--format json` 的标准错误为一行
      `runtime_error` 错误信封（`command=price.status`、`data` 为 null、`message` 同原文，不比较 `generated_at`），退出码 1；
      `price list` 与基线相同；两种格式都没有 `freshness`（ux/cli.md 逐字标本）；
    - 当前目录的费率 JSON 损坏（时刻完好、有确认键）：`price status` 同样报错；`PriceFreshness` 按确认得出真实天数，不是 `time_missing`；
    - 激活时刻的回退（旧数据库，正常入口可达；architecture §B2「当前内容可辨认」）：激活设置指向可联接的 A，
      `active_models_dev_activated_at` 缺失、为空串、为零值各一例。A 的 `imported_at` 晚于内置快照的获取时刻时，两处选择都得到 A，
      `price status` 成功；再把 A 的确认键值改成无法解析（首次出现时刻可用），`freshness` 为 `content_lower_bound` 的下限。A 的
      `imported_at` 早于内置快照时，两处都选内置快照；
    - 激活时刻非空却无法解析（激活的 A 可联接）：`price status` 文本与 JSON 都报错、退出 1，原文是 `time.Parse` 错误；
      `ReadPriceFreshnessFacts` 不可辨认；
    - 孤立目录、B 损坏（激活设置指向没有模型行的 A，A 有确认键；B 有模型行、`effective_from` 为 `not-a-time`、没有确认键）：
      `ReadPriceFreshnessFacts` 辨认出 B，结果为 `time_missing`，不用 A 的确认；
    - 孤立目录自身的时刻损坏（architecture §B2「按入口核对」）：已激活的 A 只有目录行，`effective_from` 为 `not-a-time`；B 有模型行、
      完好、有确认键。夹具至少有 A、B 两行目录，`priceHistory` 的排序才会比较到 A。`price status` 文本与 JSON 都退出 1，原文以
      `invalid price catalog time: ` 开头；`price history` 同样报错；`price list` 与 `PriceFreshness` 成功，时效按 B 为 `current`；
    - 历史目录损坏（情形 4，已激活的 A 完好、未被选中的 B 有一个模型行时刻无法解析）：`price status` 与基线相同地报错；
      `ReadPriceFreshnessFacts` 仍辨认出 A，按 A 的确认得到 `current`，不是 `time_missing`；
    - 各类损坏下 `price history` 的结果按实际查询分开断言：B 的模型行时刻或别名 JSON 损坏时 `price status` 报错而 `price history`
      成功；费率 JSON 损坏时两者都报错；目录时刻损坏时，夹具至少有两行目录，两者都报错（`priceHistory` 的排序才会比较到这一行）。
      另以只有当前目录一行的夹具断言：当前目录的 `effective_from` 损坏时 `price status` 报错，`price history` 成功
      （CARP-TASKS-R5-F3）；
    - 所有时刻都可解析时，两处目录选择在 F-PRICING-2 全部来源场景下得到同一版本；
  - `price status` 在注入调用即失败的 HTTP 客户端下零 HTTP 调用；
  - 进程时钟：`commandNow` 固定为 2027-01-07T12:00:00Z、确认在 2026-12-09T12:00:00Z 时，`agentdeck --format json price status`
    的 `age_days` 为 29、`generated_at` 为固定时刻（architecture §B6 验证表第一组）；
  - 端到端（architecture §B6「端到端金标的时钟」）：`TestIsolatedEndToEndFlow` 中 `price status`（主线 `e2e_test.go:211`）的
    `data.freshness` 为 `current`、`age_days` 为 0、`basis_at` 为 2026-12-02T13:00:00Z；重新生成的 `gui-json-contract.json` 中
    `price.status` 的 `data` 多出 `freshness`。

  文本与 JSON 金标与 ux/cli.md 标本逐字符一致。

### 7. `freshness-reporting`（成员 B，依赖 6）

- 范围：architecture §B3、§B6 的报告入口、ux/cli.md 成员 B 的报告部分。
- 内容：
  - `usage summary`、`usage stats`、`usage sessions` 的信封顶层增加 `price_catalog`（字段集与位置见 architecture §B3「JSON 位置」，
    CARP-TASKS-R5-F1），`warnings` 增加 `price_catalog_stale`；三个命令 `data` 的形状不变，`usage sessions` 仍是数组。
    `output.Envelope` 新增可选字段 `PriceCatalog`；三个服务方法在同一只读事务中算出它，以新增的返回值交给命令；三个 `RunE`
    包装、`writeUsageEnvelope` 解包，与 `session_selection` 同一方式；文本经 `usageTextRenderOptions` 交给三个渲染函数。
    `usage stats --interactive` 不包装，查看器不变。
  - 文本在 `stale` 时输出提示行，确切与下限两种句子。
  - 报告窗口 `resolveUsageRange`、`displayTimezoneName` 与结果信封取 `commandNow`，`usage` 命令的服务经 `newUsageService`
    （architecture §B6）；#5 先合入时复用。
  - 端到端金标：沿用 #6 在 `TestIsolatedEndToEndFlow` 固定的 `commandNow`（architecture §B6「端到端金标的时钟」，
    CARP-TASKS-R6-F1），以 `UPDATE_AGENTDECK_GOLDEN=1` 运行这个测试重新生成，并加入下文验证中的值断言。
  - 随日期变化的既有测试（architecture §D 第 11 行）：`cmd/agentdeck/main_test.go` 中的
    `TestUsageNoScanUsesStoredAggregateUntilDefaultScan` 与 `TestUsageStatsUsesFiveMinutePriceForMissingCacheTTL` 以墙钟运行报告，
    并精确比较 `warnings`。内置快照在 2026-12-30T14:26:17Z 之后变为 `stale`，`warnings` 会多出 `price_catalog_stale`。两个测试都把
    `commandNow` 固定为 2026-12-02T13:00:00Z（同 §B6），断言不变。
- 文件：
  - `internal/output/output.go`（`Envelope.PriceCatalog`）
  - `internal/usage/usage.go`（`Summary`、`SummaryRange`、`Stats`、`Sessions` 在同一只读事务中读时效事实）
  - `cmd/agentdeck/main.go`（三个报告的 `RunE`、`writeUsageEnvelope`）
  - `cmd/agentdeck/usage_family_text.go`（`renderUsageFamilySummary`、`renderUsageFamilySessions`）
  - `cmd/agentdeck/usage_stats_text.go`（`usageTextRenderOptions`、`renderUsageStatsWithOptions`）
  - `cmd/agentdeck/e2e_test.go`（`price update` 之前三个报告的时效值断言）
  - `cmd/agentdeck/main_test.go`（上述两个既有测试固定 `commandNow`，主线 `:994`、`:3180` 起）
  - 金标 `cmd/agentdeck/testdata/phase7/gui-json-contract.json`（三个报告的 `success_schema` 多出顶层 `price_catalog`；以
    `UPDATE_AGENTDECK_GOLDEN=1` 运行 `TestIsolatedEndToEndFlow` 重新生成，沿用 #6 固定的时钟）与对应测试
- 验证：L2，三个报告各自在 `stale`（确切、下限）、`current`、`unverified`、`unknown` 下的文本与 JSON。JSON 断言
  `price_catalog` 在信封顶层，`data` 与主线同形（`usage sessions` 为数组），`usage stats` 的 `session_selection` 照旧并列；
  `usage stats --interactive` 照常打开查看器。三个报告在注入调用即失败的 HTTP 客户端下零 HTTP 调用；`usage summary`、
  `usage stats` 另以 `--no-scan` 各测一次，`usage sessions` 没有这个标志（CARP-TASKS-R5-F3）。缺年龄依据与硬错误分开断言
  （architecture §B2「四种情形」，CARP-TASKS-R3-F1）：
  - 缺年龄依据（情形 1，没有正常入口）：以纯输入断言 `price_catalog` 子集为 `unknown`、`time_missing`，`age_days`、`stale_at` 为
    null，不追加 `price_catalog_stale` 警告，报告文本不增加行；金额与部分计价不读时效；
  - 确认值损坏（情形 2，损坏夹具）：三个报告照常成功，`price_catalog.basis` 为 `content_lower_bound`，金额与同一事件在未损坏
    副本上的结果相同；
  - 当前目录损坏（情形 3）与历史目录损坏（情形 4，已激活的 A 完好）：三个报告的退出码与错误与基线相同，不用这份数据计价，
    也不输出 `price_catalog`。
  - 按各报告的实际查询逐个断言（architecture §B2「按入口核对」）。三个报告都只经计价读取：`usage summary` 经 `SummaryRange`，
    `usage stats` 经 `Stats`，`usage sessions` 经 `Sessions`，都调用 `openPricingRead`，都不调用 `priceHistory`。夹具与 #6 相同：
    - 当前目录的 `effective_from`、历史目录的 `effective_from`、历史模型行的 `effective_from`、费率 JSON、别名 JSON、非空却无法
      解析的激活时刻，各一例：每个报告都退出 1，标准错误为对应原文（时刻为 `time.Parse` 原文，JSON 为解析错误原文），没有
      `price_catalog`；
    - 孤立目录自身的时刻损坏：三个报告照常成功，金额与去掉 A 的同一副本相同，`price_catalog` 按 B；
    - 激活时刻回退（旧数据库）：三个报告照常成功，`price_catalog` 按 A。

  进程时钟按 architecture §B6 验证表第二组断言：`agentdeck --format json usage summary daily` 与
  `agentdeck --format json usage stats --period today` 只含 2027-01-07 的事件，信封顶层 `price_catalog.age_days` 为 29。

  端到端（architecture §B6「端到端金标的时钟」）：`TestIsolatedEndToEndFlow` 中 `price update` 之前的 `usage summary`、两次
  `usage stats` 与 `usage sessions`（主线 `e2e_test.go:175`、`176`、`178`、`193`）的信封顶层 `price_catalog.state` 为 `current`，
  `warnings` 不含 `price_catalog_stale`。

  `TestUsageNoScanUsesStoredAggregateUntilDefaultScan` 与 `TestUsageStatsUsesFiveMinutePriceForMissingCacheTTL` 固定 `commandNow` 后，
  按原有断言通过；它们的窗口取全部事件或显式日期，固定时刻后仍包含夹具事件（architecture §D 第 11 行）。

### 8. `freshness-acceptance`（成员 B，依赖 7、9）

- 范围：requirements 成员 B 验收；architecture §C1，以及 §C2 的「时钟」与「跨年与跨阈值」。
- 内容：
  - `scripts/run-macos-acceptance-app.sh` 新增 `--test-home <目录>`（只接受 `/private/tmp/agentdeck-menubar-acceptance.` 前缀、
    属主为当前用户、权限 0700），不给时行为不变；宿主用带 `pricingacceptance` 标签的内嵌 helper 构建。
  - 成员 B 自己的播种与更新入口（architecture §C1「成员 B 的播种与更新入口」），不依赖成员 A 的 `seed-pricing`、夹具身份表或夹具
    凭据字段：
    - `agentdeck acceptance seed-freshness --scenario <场景>` 在启动宿主前写入字节 A、经本地替身调用真实 `UpdateModelsDev` 得到的
      目录行与 B1 两类键、成员 B 自己的合成 Codex 会话文件（模型 M、固定 token 数），输出预期金额（非零）并写入验收时钟；
    - `agentdeck acceptance price-update --respond <文件|status:404|error:network>` 以本地替身调用真实 `UpdateModelsDev`，定义隔离
      场景中的同字节成功（`--respond` 字节 A）与失败（`status:404`），输出替身被请求的次数。
  - 验收时钟的 helper 与 App 两端（architecture §C2「时钟」），#5 已合入时复用；本任务不需要 Widget 一端。helper 一端设置进程时钟
    `commandNow` 与 `time.Local`，经 architecture §B6 的入口到达 `price` 命令、`usage` 报告窗口、`doctor` 与桌面健康重建。
  - 两个跨阈值用例按 architecture §C2「跨年与跨阈值」，验收时钟写明 UTC。读取用 `agentdeck --format json desktop snapshot
    --wire-version 2`，重建用 `agentdeck --format json desktop snapshot --wire-version 1`：
    - 同日读取跨阈值（2027-01-08T11:58:00Z 发布、12:02:00Z 读取）：核对读到的是同一发布、行内重判结果等于重建；
    - 已发布快照跨阈值（01-07 发布、01-10 读取）：核对旧窗口失效、读取为不带健康行的引导构建，再启动宿主后正常刷新的结果
      等于重建。
  - 在隔离状态中复现 F-PRICING-2 的场景，检查 CLI 文本、JSON 与 `doctor` 行。
  - 目录损坏只用真实可达的损坏（requirements 成员 B 验收第 7 条；architecture §B2、§B4「目录损坏时的桌面」；用户 2026-12-08 决定）。
    `seed-freshness` 新增只在带标签构建中存在的 `--damage <current-catalog-time|history-catalog-time|history-model-time>`，在宿主
    没有运行时对隔离状态写入损坏，写入照常推进 serving revision：
    - 当前目录损坏（两项获准情形）：当前用户目录为文件导入、没有确认键，`effective_from` 改为 `not-a-time`；第二个场景另有
      2026-12-31T23:30:00Z 的网络失败记录（播种经替身调用 `UpdateModelsDev` 写入）。先写 CLI 检查，再按三种状态分别核验：
      - CLI：`price status` 的文本与 JSON 按 ux/cli.md 的基线报错、退出码 1；quick 与 full `doctor` 的时效行为 `time_missing`，
        第二个场景带失败段，随后是 `usage: error (schema_incompatible)`；v1 退出 0，`warnings` 含 `usage_unavailable`，健康部分
        同时有时效行与这条错误；
      - 已有数据：损坏之前启动宿主，启动刷新完成扫描与发布。用 v2 读取记下发布 ID，核对主金额等于播种输出的预期金额（非零），
        健康部分可用、已有 `price_freshness` 行。退出宿主、写入损坏、再启动。v2 读取返回同一发布 ID，头部 `freshness` 为 `stale`，
        金额与损坏前相同，`price_freshness` 为 `time_missing`（第二个场景带失败段）。App 的主面板保留上次金额，提示条为「刷新失败 ·
        正在显示上次数据」；健康页有这一行，没有提示条，页头为现有的刷新状态。截取两个场景的真实截图，与 ux/menubar.md 的两张原型
        参照对照并记录差异；
      - 已有恢复后刷新失败：在上一状态手动刷新一次。v2 读取的发布 ID 不变，App 的金额、健康页与提示条都不变（App 用内存中的快照，
        不重新读取）；
      - 没有有效发布：在新的隔离状态中先写入损坏再首次启动。v2 读取退出 1，标准错误为计价读取原文的 `runtime_error` 信封，不带
        `prepare desktop usage and pricing` 前缀；App 显示「首次刷新失败 · 还没有可显示的数据」；`doctor` 与 v1 的健康部分照常给出
        时效行；
      - 在「已有数据」状态下执行 `agentdeck acceptance price-update --respond <字节 A>`：命令退出 0、替身被请求一次；`doctor` 的这一行
        变为 `ok`；v2 读取发布 ID 不变、头部 `stale`、这一行为 `ok`，计价仍报错。宿主运行中时手动刷新仍失败、健康页不变；退出并重启
        宿主后启动恢复读取才显示 `ok`。
    - 历史目录损坏：已激活的 A 有确认键（2026-12-20T09:10:02Z），未被选中的 B 的 `effective_from` 改为 `not-a-time`：时效按 A
      为 18 天，不是时刻缺失；现有入口照旧报错，错误来自 B，A 本身完好。
    - 历史模型行损坏：同上，改的是 B 的一个模型行的 `effective_from`，结果同上；`price history` 照常成功。

    不用 wire v1 或只合成的行冒充 v2 与 App 的证据；不假定重试能修复坏行，也不假定任何旧发布一定含这一行。
  - 在原生隔离宿主上检查健康页十三个场景：各种警告、时刻异常同时失败、带失败说明的正常行、恢复正常与两个跨阈值用例
    （ux/menubar.md「验收」）；两个时刻缺失场景就是上一条「已有数据」状态下的健康页；失败时刻按本机时区显示时区缩写，不同年时
    写年份；
  - 宿主运行时，在没有损坏的 29 天场景上分别执行一次 `price-update --respond <字节 A>`（同字节成功）与一次
    `price-update --respond status:404`（失败）。每次先按 architecture §C1 的判定核对更新确实成功或失败、v2 读取头部为 `stale`，再
    手动刷新，确认新发布的健康页恢复或出现失败段（architecture §B4「从提交到桌面可见」）。
  - architecture §B6 验证表的五组六条命令按 §B6「归属」的三步执行：第一至第四组在 2027-01-07T12:00:00Z；第五组先
    `set-clock --at 2027-01-08T11:50:00Z`、`desktop refresh-indexes` 发布并记下发布 ID，再 `set-clock --at 2027-01-08T12:02:00Z`
    执行 v2 命令。
  - 发布说明条目：按[发布说明条目](#发布说明条目)专节的要求，把成员 B 的条目文本写进该专节的成员 B 代码块，随本任务一起送评审。
- 文件：`scripts/run-macos-acceptance-app.sh`、`cmd/agentdeck/acceptance_freshness.go`（新增，带标签）、
  `cmd/agentdeck/acceptance_clock.go` 与 `apps/macos/AgentDeckApp/AgentDeckApp.swift`（#5 先合入时复用）、对应定向测试、验收记录，
  以及本文「发布说明条目」专节的成员 B 代码块。
- 验证：定向测试（L2）：
  - 默认构建下没有 `seed-freshness`、`price-update`、`set-clock`，`clock.json` 被忽略；`--test-home` 拒绝前缀外的目录；
  - 带标签时时钟文件校验失败报错；`--damage` 只在带标签的构建中存在，只写所选的一处损坏；
  - `seed-freshness` 的目录行、确认键与失败记录，除 architecture §C1 列出的例外，都由真实的 `UpdateModelsDev` 写入，替身被请求的
    次数符合场景；播种输出的预期金额等于扫描后同一事件的计价金额；
  - `price-update --respond <字节 A>` 成功、替身被请求一次、确认键等于验收时钟、revision 大于更新前；`--respond status:404` 退出 1、
    只写失败记录（`http_status`）；两者都不调用 `usage.PriceHTTPClient`；
  - 时钟文件写 2027-01-07T12:00:00Z（不同于墙钟），在 #7、#9 合入之后以带标签的构建按 architecture §B6「归属」的三步逐条执行
    验证表的五组、共六条命令（都带 `--format json`，第二组两条报告命令，v1 与 v2 各一条）：第一至第四组用这个时钟；第五组在
    2027-01-08T11:50:00Z 经 `desktop refresh-indexes` 发布并记下发布 ID，在 2027-01-08T12:02:00Z 执行 v2 命令。结果与表中相同
    （CARP-ARCH-R3-F1）。

  其余为人工验收。发布说明条目为 L0，按专节列出的步骤评审。

收尾结论与范围：载体具备隔离时钟、时效命令、健康页和面板修复，原生证据
分别绑定各自候选。合入前按最后送审树核对健康页和面板。系统辅助功能和键盘导航
不纳入验收，动态字号未执行。计数行沿用原生表现。矮屏缩高及上下拼接屏未实测，
本轮不修改显示器设置。

### 9. `freshness-health`（成员 B，依赖 6）

- 范围：architecture §B4、§B6 的 `doctor` 与桌面健康入口、ux/menubar.md 成员 B、ux/cli.md 的 `doctor` 检查行。
- 内容：
  - `doctor.PriceFreshnessCheck(in usage.PriceFreshnessInputs, now)`：放在新文件 `internal/doctor/price_freshness.go`，调用
    `usage.JudgeFreshness`，doctor 与桌面读取共用；依赖方向 `usage` ← `doctor` ← `desktop`，没有导入环。取值表与「失败是否计入」
    见 architecture §B4。
  - doctor 检查 `price_freshness`，放在 `prices` 之后、非 full 模式返回之前；`Check` 新增 `basis_at`、`age_basis`、
    `last_update_outcome`、`last_update_at`。
  - 四种情形（architecture §B4，CARP-ARCH-R2-F2）：`checkUsage` 在调用 `PriceStatus` 之前读时效事实。`PriceStatus` 成功时照旧追加
    `prices`，再追加 `price_freshness`，full 的诊断与主线相同；`PriceStatus` 出错时，当前内容可辨认就先追加 `price_freshness`，
    再按基线返回错误，由 `doctor.Check` 追加 `usage: error (schema_incompatible)`；不可辨认时不产生这一行。quick 与 full 相同。
    不新增检查代码。
  - `doctor` 文本头部沿用主线 `renderDoctorText`：只写非零的 `count`，与有没有 `reason` 无关（CARP-CLI-R4-F2）。
  - 时钟（architecture §B6，CARP-ARCH-R2-F1）：`doctor.Service` 新增 `now()` 并在 `checkUsage` 中设 `service.Now = s.now`；
    `doctor` 命令传 `Now: commandNow`；`desktop.Service.loadHealth` 传 `Now: s.Now`；`refreshLockHealth` 的时效重判用 `s.now()`。
  - 端到端金标与固定时刻的产出（architecture §B6「端到端金标的时钟」，CARP-TASKS-R6-F1、CARP-TASKS-R7-F3）：
    - 沿用 #6 在 `TestIsolatedEndToEndFlow` 中固定的 `commandNow`，以 `UPDATE_AGENTDECK_GOLDEN=1` 运行这个测试，重新生成
      `gui-json-contract.json` 中 `doctor` 与 `desktop.snapshot` 的结构，并加入下文验证中的值断言。
    - 另以 §B6 表中的命令，重新生成三份以 2026-08-13T10:00:00Z 生成的产出：`desktop/fixtures/v1/snapshot-complete.json`、
      `snapshot-empty-client.json` 与 `cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`。这个时刻早于内置快照的
      获取时刻，其中的这一行为 `warning`（原因 `price_catalog_time_in_future`），属预期，不改这些测试的时刻。
    - 三份产出的 `problems` 与 `warnings` 各加一，`errors` 都不变：
      - `snapshot-complete.json` 由 3、3 变为 4、4，状态仍为 `degraded`；
      - `snapshot-empty-client.json` 由 1、1 变为 2、2，状态仍为 `degraded`；
      - `synthetic-snapshot.json` 由 0、0 变为 1、1，状态由 `healthy` 变为 `degraded`，`healthy` 变为 false。
    - 这不影响性能合同测试的断言，它只经逐字节比对读取健康部分（§B6）。以这些产出断言健康部分的既有测试，只按检查名查找（§D）。
  - 以真实状态精确断言 `doctor` 汇总的既有测试（architecture §D 第 14 行），都在 `internal/doctor/doctor_test.go`：
    - `TestCheckReportsLockClassificationAndLifecycle` 以 2026-07-23 运行，这一行恒为 `time_in_future` 警告，期望的 `problems` 与
      `warnings` 各加一；
    - `TestCheckReportsInsecureStatePermissionsWithoutRepairingThem` 与
      `TestCheckQuickAndFullPreserveExistingDatabasesAndEntries` 读墙钟，改为在 `Service` 上把 `Now` 设为 2026-12-02T13:00:00Z
      （同 §B6），期望不变。
  - 健康词表与 Swift 白名单：名称、五个原因、资源、`update_prices` 动作（architecture §B4「词表与白名单」）。
    - `vocabulary_test.go` 只收集字符串字面量，以及已在 `vocabularyExpressions` 登记的表达式，所以 `price_freshness.go` 的取值要能被它
      收集到。
    - Swift 的四个新字段要同时写进 `CodingKeys`、`init(from:)` 和手写的 `encode(to:)`。
  - 独立校验器 `desktop/fixtures/v1/verify.swift`（CARP-TASKS-R7-F1）：在它自带的 `HealthActionKind` 中加入
    `case updatePrices = "update_prices"`，保持严格解码，理由见 architecture §B4。重新生成夹具后，按 README 对五份 v1 夹具运行它。
  - 桌面 `HealthCheck` 透传这四个字段；`refreshLockHealth` 在读取时只用行内数据、以同一函数重判 `price_freshness` 行。
  - `ReadServingSnapshot` 在现有检查都通过之后，于 Subscription 重投影之后替换 `price_freshness` 行，四项前提同时成立才替换：
    发布后 `UsageRevision` 改变、发布的健康部分 `available`、健康部分已有这一行、经桌面服务的时效读取注入点（默认
    `usage.ReadPriceFreshnessFacts`）用同一只读句柄读事实成功，且事实表明当前目录存在并可辨认（没有目录与不可辨认都不是读取
    错误，CARP-TASKS-R5-F3）。前三项在读事实之前检查。前提不全时保留发布时的行，没有这一行就不新增；revision 相同时只做行内
    重判（architecture §B4「从提交到桌面可见」）。当地日窗口不改，跨日旧快照照常失效。
  - 目录损坏时的桌面沿用现有恢复（architecture §B4「目录损坏时的桌面」，用户 2026-12-08 决定）：不改 `prepareServingSnapshot`、
    `BuildToday`、`publishFinalServing` 与 App 的失败处理，只由重投影让已有发布带上当前的时效行。
  - Swift 文案按 requirements R11 与 architecture §B4 的四段规则实现：检查名、天数措辞（含 0 天与 1 天）、失败段与时刻
    （本机时区、时区缩写、跨年写年份、没有时刻）、按行状态区分的下一步、只读说明、时刻异常、「复制更新命令」，中英文；
    警告计入页脚小点，带原因的正常行只展开不计入，横条排除。
- 文件：
  - `internal/doctor/doctor.go`、`internal/doctor/price_freshness.go`（新增）、`internal/doctor/vocabulary_test.go`
  - `internal/doctor/doctor_test.go`（三个精确断言汇总的既有测试，主线 `:41`、`:151`、`:284` 起）
  - `cmd/agentdeck/main.go`（`doctor` 命令的 `Now`）
  - `desktop/fixtures/v1/health-vocabulary.json`（以 `AGENTDECK_UPDATE_FIXTURES=1` 运行 `TestHealthVocabularyMatchesTheDesktopFixture`）
  - `desktop/fixtures/v1/verify.swift`（`HealthActionKind` 加 `update_prices`）
  - `internal/desktop/desktop.go`、`internal/desktop/serving_cache.go` 与对应测试
  - `apps/macos/AgentDeckShared/DesktopWire.swift`
  - `apps/macos/AgentDeckApp/DesktopCopy.swift`、`MenuBarViewModel.swift`、`Localizable.xcstrings`
  - `apps/macos/AgentDeckApp/MenuBarSurfaceView.swift`（价目表两行相邻、带失败说明的正常时效行默认展开）
  - `cmd/agentdeck/e2e_test.go`（v1 健康部分与 `doctor --full` 的时效值断言）与金标
    `cmd/agentdeck/testdata/phase7/gui-json-contract.json`（`doctor`、`desktop.snapshot`）
  - `desktop/fixtures/v1/snapshot-complete.json`、`snapshot-empty-client.json`（`AGENTDECK_UPDATE_FIXTURES=1` 运行
    `TestCanonicalFixturesAreReproducibleProducerOutput`）与 `cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`
    （`AGENTDECK_UPDATE_SNAPSHOT_PERFORMANCE_FIXTURE=1` 运行 `TestSnapshotPerformanceContractSyntheticCorpus`）
  - `doctor` 文本测试（主线同类测试在 `cmd/agentdeck/main_test.go`）与对应的 Swift 测试，含按词表逐值核对的
    `DesktopWireTests.testEveryHealthValueGoEmitsDecodesUnchanged` 与 `MenuBarViewModelTests.testEveryHealthCheckGoEmitsHasANameInBothLanguages`
- 验证：L2：
  - doctor 在 F-PRICING-2 健康十三个场景下的行，与 ux/menubar.md、ux/cli.md 的生成表逐项一致；
  - 时刻异常同时失败：原因仍为时刻异常、不显示天数、带失败段；失败没有时刻：照样计入；
  - 两个跨阈值用例（architecture §B4 验证）：同日读取跨阈值经 `ReadOrBootstrapServingSnapshot` 返回同一发布，这一行经行内
    重判与 12:02:00Z 的重建相同，且不调用 `ReadPriceFreshnessFacts`；已发布快照跨阈值的读取得到不带健康行的 `BuildToday` 结果，
    随后一次发布与 01-10 的重建相同；行级样本另以 `refreshLockHealth` 对 01-07 的行在 01-10 重判，得到同一结果；
  - 行级重判不读数据库：注入失败的数据库句柄后仍能完成重判；
  - 从提交到桌面可见（architecture §B4 验证的四个用例，CARP-ARCH-R1-F4）：确认键与失败记录都由真实的 `UpdateModelsDev` 写入，
    替身 HTTP 分别给出相同字节与 HTTP 404，测试不直接写 `settings`。各用例从 2027-01-08T11:50:00Z 发布的完整快照出发：
    - 同字节成功（11:59:00Z，不同于已存的激活时刻）：`active_models_dev_activated_at` 变为 11:59:00Z（同选择路径），
      `serving_generation.revision` 大于发布头部的 `UsageRevision`；12:02:00Z 的 `ReadOrBootstrapServingSnapshot` 返回同一发布 ID、
      头部 `stale`，这一行为 `ok`、0 天；之后的 `PublishServingSnapshot` 同样为 `ok`；
    - 失败：读取与重新发布都为 `stale`、30 天、`price_update_failed` 并带失败时刻；再次同字节成功后恢复 `ok`；
    - 降级：时效读取注入点返回错误，并且只在身份与 revision 核对通过、Subscription 重投影之后被调用一次；读取返回同一发布 ID 与
      发布时的金额，这一行保留发布时的输入，经行内重判为 `stale`、30 天，之后的重新发布为 `ok`；注入点改为成功返回「没有目录」
      与「当前内容不可辨认」的事实，各重复一次，结果相同；
    - 发布里没有这一行：把持久发布改写成不含这一行的同日发布（重算校验和）后做同字节成功的提交；读取返回同一发布 ID、发布时的
      金额与头部 `stale`，仍没有这一行，注入点调用 0 次；随后的发布带上这一行，为 `ok`；
    - 替身被请求的次数符合各用例，`usage.PriceHTTPClient` 的调用次数为 0；
  - 缺年龄依据与硬错误分开断言（architecture §B2「四种情形」，CARP-TASKS-R3-F1）：
    - 缺年龄依据（情形 1，没有正常入口）：以 `PriceFreshnessCheck` 的纯输入断言 `warning`、`price_catalog_age_unknown` /
      `price_catalog_time_missing`、不写天数，计入失败时带失败段；
    - 当前目录损坏（情形 3：当前用户目录的 `effective_from` 无法解析、没有确认键）：普通与 full `doctor` 的退出码、
      `usage: error (schema_incompatible)` 与缺失的行都与基线逐行相同，另有 `price_freshness` 行为 `time_missing`（有失败时带
      失败段），位于这条错误之前；`agentdeck --format json desktop snapshot --wire-version 1` 退出 0，`warnings` 含
      `usage_unavailable`、`partial` 为 true，健康部分同时有这一行与这条错误；同一损坏但有确认键时，这一行按确认计算；
    - 孤立目录自身的时刻损坏（夹具同 #6）：quick 与 full `doctor` 都先有按 B 判定的这一行，再有 `usage: error`；v1 的用量照常、
      没有 `usage_unavailable`，健康部分同 `doctor` 的 quick 模式；
    - 激活时刻回退（旧数据库，夹具同 #6）：这一行按 A 判定；A 的确认键值无法解析时为下限；
    - 历史目录损坏（情形 4：已激活的 A 完好、未被选中的 B 的目录时刻或一个模型行时刻无法解析，各一例）：`price_freshness` 按 A
      为 `ok`、18 天，不是 `time_missing`；`usage` 的基线错误照旧；
    - 当前目录的费率或别名 JSON 损坏（时刻完好、有确认键）：这一行按确认为 `ok`、18 天，不是 `time_missing`，`usage` 的基线错误
      照旧；
    - 孤立目录（激活设置指向没有模型行的 A；B 有模型行、`effective_from` 损坏、没有确认键）：这一行按 B 为 `time_missing`；
    - 目录损坏时的 v2（architecture §B4「目录损坏时的桌面」；损坏取情形 3 的当前目录 `effective_from`），服务方法与实际命令分别
      断言：
      - 已有发布：损坏之前以 `PublishServingSnapshot` 发布（健康部分可用、已有这一行），写入损坏后 `ReadOrBootstrapServingSnapshot`
        与 `agentdeck --format json desktop snapshot --wire-version 2` 都返回同一发布 ID、头部 `freshness` 为 `stale`、用量与金额与
        发布时相同，`price_freshness` 经重投影为 `time_missing`（有失败时带失败段）；
      - 冷启动原错：在没有有效发布的状态中写入损坏，`ReadOrBootstrapServingSnapshot` 返回 `BuildToday` 的原错；同一条 v2 命令退出 1，
        标准错误为一行 `runtime_error` 信封（`command` 为 `desktop.snapshot`），`message` 是 `time.Parse` 原文，不以
        `prepare desktop usage and pricing` 开头；
      - 完整构建的包装错误：`PublishServingSnapshot` 返回以 `prepare desktop usage and pricing: ` 开头的错误，已有发布文件的字节不变；
        已有发布含 6 个会话、会话总数为 7 时，`agentdeck --format json desktop snapshot --wire-version 2 --recent-limit 7` 退出 1，
        信封的 `message` 以同一前缀开头；
      - 扫描轮次：`agentdeck --format json desktop refresh-indexes` 退出 0，之后 v2 读取的发布 ID 不变；
      - 同字节成功更新之后，读取把这一行重投影为 `ok`，`PublishServingSnapshot` 仍返回同一包装错误；
    - 不可辨认：没有激活设置、有两份可联接的 models.dev 目录，选择要比较的其中一份 `effective_from` 无法解析；或激活时刻非空却
      无法解析。都不产生 `price_freshness` 行，其余与基线相同；
    - `doctor` 头部：0 天且有失败时不写 `count=0`、JSON 省略 `count`；18 天、没有原因时写 `(count=18)`（ux/cli.md）；
  - 进程时钟（architecture §B6 验证表第三至第五组）：`commandNow` 固定为 2027-01-07T12:00:00Z 时，`agentdeck --format json doctor` 与
    `agentdeck --format json desktop snapshot --wire-version 1` 的这一行为 `ok`、29 天；以 2027-01-08T11:50:00Z 发布后在 12:02:00Z
    执行 `agentdeck --format json desktop snapshot --wire-version 2`，返回同一发布 ID，这一行为 `stale`、30 天；
    `doctor.Service{}` 在 `Now` 为空时仍读墙钟；
  - 端到端（architecture §B6「端到端金标的时钟」）：`TestIsolatedEndToEndFlow` 中 `desktop snapshot --wire-version 1`（主线
    `e2e_test.go:235`）健康部分与 `doctor --full`（`271`）的 `price_freshness` 都为 `ok`、没有 `reason`、`basis_at` 为
    2026-12-02T13:00:00Z，与 #6 断言的 `price status` 相同；
  - 重新生成的 `snapshot-complete.json`、`snapshot-empty-client.json` 与快照性能金标中，这一行的位置与取值如下：
    - 位于 `prices` 之后、`sessions` 之前；
    - `status` 为 `warning`，`code` 为 `price_catalog_age_unknown`，`reason` 为 `price_catalog_time_in_future`，`action_kind` 为
      `update_prices`；
    - `basis_at` 为内置 `retrieved_at`。

    健康汇总按 architecture §B6 的表变化：`problems` 与 `warnings` 各加一，`errors` 不变，快照性能金标由 `healthy` 变为 `degraded`、
    `healthy` 为 false。同一测试生成的 `snapshot-partial.json`、`snapshot-schema-ahead.json`、`subscription-antigravity.json` 不变；
  - 按 `desktop/fixtures/v1/README.md` 对五份 v1 夹具运行 `swift desktop/fixtures/v1/verify.swift …`，退出码为 0。对照：夹具已重新
    生成、`verify.swift` 的枚举尚未加入 `update_prices` 时，同一命令失败（architecture §B4）；
  - `internal/doctor/doctor_test.go` 的三个既有测试按 architecture §D 第 14 行通过：第一个测试的期望值各加一，后两个在固定的 `Now` 下
    期望不变；
  - Swift 的两条词表测试覆盖全部新取值；
  - doctor 检查与桌面 `Build`、`PublishServingSnapshot`、`ReadOrBootstrapServingSnapshot` 在注入调用即失败的 HTTP 客户端下零 HTTP 调用；
  - 汇总计数调整；
  - 旧应用遇到未知 `action_kind` 时只禁用动作；
  - 词表测试。

  另用隔离脚本跑 macOS Swift 测试。

## 发布说明条目

本节是本专题发布说明条目的持久载体。成员 A 的条目由 #5、成员 B 的条目由 #8 写进本节末尾各自的代码块，随该任务一起送评审，评审
只以本节文本为准。两个成员可以分别选入版本，只选入一个时只用它的条目。发版时由发版准备把选入成员的条目并入版本的发布说明；本专题
不创建标签，也不发布，条目进入实际发布说明是发版时的核对项。

- 语言：英文，与已发布标签的发布说明相同。
- 分组：按 [项目规则](../../../../.agent-instructions/project-rules.md) 发布说明一节的规范分组；兼容、回退与局限沿用已发布的 v0.9.0
  所用的 `## Upgrade and Compatibility` 与 `## Known Limitations`。成员 A 的计价依据与原因写在 `## Improvements`，成员 B 的价目表
  时效写在 `## Features`；两者的升级影响与回退要求写在 `## Upgrade and Compatibility`，局限写在 `## Known Limitations`。
- 内容：逐点覆盖下列要点，命令、字段与检查名用 ux 文档和实现中的写法；不写真实副本的金额、调用次数或模型名单；按项目规则附上
  相关的拉取请求或提交标识，合并前无法确定的编号由发版准备补上。本专题不删除 v0.9.0 的任何已知局限，其中「Codex transcripts
  record neither service tier, endpoint nor region」一条仍然成立。

成员 A 的要点（requirements R1–R6）：

1. 内置、离线的模型身份表：日志标签只在厂商证实的区间内，并且这笔调用的端点与凭据都在区间范围内时，才按目标模型计价；不凭公开
   说明、上下文窗口或调用数量推断（R1、非目标）。
2. `codex-auto-review` 是唯一的生产条目，身份未证实（`display_name`），没有已证实区间：这类调用仍未计价，原因由「没有这个模型的
   价格」改为「模型未证实」（`model_mapping_unproven`）；2026-10-06 起的 Guardian 免费规则、额度样本排除与路由判断不变（R2、R3）。
3. 三端都能看到计价依据与未计价原因：调用明细的 `MODEL MAPPING` 与 `PRICE RULE`；`usage stats`、`usage summary` 的 `MAPPED` 行与
   带原因短语的 `UNPRICED` 行，`UNPRICED` 列出全部未计价模型、不受 `--top` 影响；`price list <标签>` 的身份说明与 `price status`
   的身份表行；菜单栏归因页「按模型」悬停；Widget 可信度视图的计价依据（R4）。
4. 新增的 JSON 字段：调用明细的 `model_resolution`；两个报告的 `mapped_models`，`usage summary` 新增 `unpriced_models`，条目新增
   `unmapped_unpriced_calls` 与 `unmapped_reasons`；`price status` 的 `data.model_identities`；`price list <标签>` 信封顶层的
   `identities`；桌面快照的 `mappings`、`mapped_identifiers` 与 `unpriced_reasons`（architecture §A3、§A4）。
5. Upgrade and Compatibility：计价在读取时完成，不改写已存储的事件，不升级 schema 或解析器版本；身份表摘要进入计价编译版本，升级后
   桌面缓存与派生报表会重新计算（R6）；JSON 与桌面字段只增加，旧应用与旧 Widget 忽略新字段；除上述原因变化外，金额、计价状态与
   额度资格预期不变，以成员 A 验收第 4 条的实测为准（R3）。回退到旧版本不需要额外操作：没有持久化的改动，缓存按计价编译版本重算。
6. Known Limitations：在出现厂商证实的区间之前，`codex-auto-review` 一直未计价；身份表内置于程序、随版本更新，不读取用户目录；
   现有 Codex 日志不记录与单笔响应绑定的凭据，日后即使有已证实区间，Codex 调用也要有这种证据才能命中（requirements「可证路由」）。

成员 B 的要点（requirements R7–R13）：

1. 价目表时效的依据是最近一次成功的在线确认：成功的 `price update` 下载（内容与当前生效内容相同即算确认），以及内置快照的获取
   时刻（只用于与它内容相同的目录）；文件导入永不算确认（R7、R8）。
2. `price status` 新增 `CATALOG AGE`、`CONFIRMED ONLINE`、`FIRST SEEN`、`LAST UPDATE` 各行与 JSON `freshness`；三个费用报告的
   信封顶层新增 `price_catalog`，超过 30 天（`stale`）时输出一行提示，并在 `warnings` 中加入 `price_catalog_stale`（R9、R11）。
3. `doctor` 与菜单栏健康页新增价目表时效检查（`price_freshness`；健康页写「Price catalog age」，带「Copy update command」按钮，
   动作 `update_prices`）；记录最近一次更新尝试，失败按 R10 的规则写明（R10、R11）。
4. 成功运行 `price update`（包括下载到相同内容）后立即恢复为 `current`，健康页在下一次快照构建后恢复（R12）。
5. Upgrade and Compatibility：不改 schema，只在 `settings` 表新增两类键（architecture §B1）；升级前导入、没有确认记录的目录按首次
   出现时刻显示年龄下限（`NO ONLINE CONFIRMATION ON RECORD`），直到下一次成功的 `price update`；与内置快照内容相同的目录按它的
   获取时刻算已确认；旧版应用遇到新增的健康取值只禁用对应动作，状态照常显示（architecture §B4）。回退到旧版本不需要额外操作：
   主线按键名读取 `settings`，没有键名清单（architecture §D 第 9 行），旧版本不读新键。
6. Known Limitations：只有显式运行 `price update` 才联网，不自动更新，也不定时检查；30 天阈值不可配置；Widget 不显示时效；不检查
   价目表内容中的模型级时间戳，也不检查官方规则集 `price-rules-v2.json` 的核对日期（R13、非目标）。

评审按下列步骤核对：

1. 逐点对照所属成员的要点，每一点都能在条目文本里指出对应的句子。
2. 语言是英文，分组标题符合上面的约定。
3. 文本里没有真实副本的金额、调用次数或模型名单。
4. 命令、字段与检查名与 ux/cli.md、ux/menubar.md 及实现一致；成员 B 的条目还要写明 `price update` 是唯一联网的路径。
5. v0.9.0 的已知局限没有被删除或改写。

成员 A 条目文本（#5 写入）：

```text
## Improvements

- For clients other than Antigravity, use the offline model identity table when a catalog lookup misses and the response has no recorded actual model. A confirmed mapping requires an applicable vendor-proven interval plus separate evidence for the endpoint and credential channel. Public descriptions, context-window size and local call counts supply no interval proof.
- The production entry for `codex-auto-review` is a `display_name` with no confirmed interval. When it reaches this fallback and no rate applies, the reason is "model not confirmed" (`model_mapping_unproven`). Eligible Codex Guardian calls still use the free rule from 2026-10-06 07:13 UTC and stay out of quota samples. API-key and third-party routes are outside that rule.
- Show pricing evidence and unpriced reasons on the supported surfaces.
  - Invocation detail in `session show <id> --tokens` and in the interactive session viewer adds a `MODEL MAPPING` field when the identity table is used or a response-bound actual model differs from the logged label. The Guardian free rule returns before that resolution. When a confirmed mapping applies, `PRICE RULE` also lists the confirmed interval ID and its source.
  - `usage stats` and `usage summary` show a `MAPPED` line for each mapping group and an `UNPRICED` line that lists every unpriced model, with a reason phrase where the reason is known. The `UNPRICED` line is not affected by `usage stats --top`.
  - `price list <label>` explains a matching exact identity entry. `price status` shows a `model identities` line.
  - The menu-bar attribution page shows the mapping basis and the unpriced reasons in the "by model" hover.
  - When mappings exist, the medium Trust layout's coverage label shows the mapped count and, when nonzero, the unpriced identifier count. The large Trust layout can show mapping lines and unpriced reasons within a line budget. Without mappings, it can add a reason beside an unpriced identifier when one is available. The small Trust layout has no pricing-basis note.
- New JSON fields:
  - Optional `model_resolution` in the invocation pricing of `session show <id> --tokens`. With an actual model identical to the logged label, the identity table is skipped and the field is omitted.
  - `mapped_models` on `usage stats` and `usage summary`, and `unpriced_models` on `usage summary`. The `unpriced_models` entries of both reports gain `unmapped_unpriced_calls` and `unmapped_reasons`.
  - `data.model_identities` on `price status`, and optional top-level `identities` in the `price list <label>` envelope for a matching label.
  - In the desktop snapshot, model pricing rows gain `mappings`, `unmapped_unpriced_calls` and `unmapped_reasons`, and the Widget pricing items gain `mapped_identifiers` and can supply `unpriced_reasons`.
- Existing reason fields, such as `reasons`, `missing_components` and the model pricing rows' `unpriced_reasons`, can carry two new codes: `model_mapping_unproven` and `model_experimental`.

## Upgrade and Compatibility

- Pricing is computed when a report is read. The identity table does not rewrite stored events or require its own schema or usage parser version change. The identity table's digest is part of the compiled pricing version, so a cache using the previous compiled version is invalidated.
- The JSON and desktop additions are backward compatible for readers that ignore unknown fields. Older menu bars can fall back to a general unpriced explanation for an unknown reason.
- The expected effect for calls in the unresolved display-name case is a change to the reason. Amounts, pricing status and quota eligibility remain part of the release acceptance check.
- Identity resolution requires no data conversion on its own. Cache reuse remains subject to the compiled pricing version. Follow the release's database downgrade guidance when another member changes the schema.

## Known Limitations

- Without a rate or a response-bound actual model, a `codex-auto-review` call outside the eligible Guardian free rule needs a confirmed interval with matching route proof to resolve through the identity table.
- The identity table is built into the program and changes only with a release. AgentDeck does not read it from a user directory.
- Codex logs record no credential bound to an individual response, so even after a confirmed interval exists, a Codex call needs that evidence to match it.
- Codex transcripts record neither service tier, endpoint nor region, so Codex API-equivalent cost shows a reference amount or stays unavailable.
```

成员 B 条目文本（#8 写入）：

```text
## Features

- See the active price catalog's age in `price status`, in cost reports and
  in the menu bar's Health view. `price status` adds age, confirmation,
  first-seen and last-attempt details and exposes them as `data.freshness`.
  Successful summary, stats and sessions responses include a
  `price_catalog` summary in JSON. Stale reports add `price_catalog_stale` to the JSON warnings and show a text
  notice in non-interactive reports.
- Quick and full `doctor` can report `price_freshness` for a recognizable
  catalog. **Price catalog age** in Health can explain a failed latest
  attempt if its time is missing or later than the age basis, or if the
  age basis is missing or in the future.
  **Copy update command** is available when the recovery action is supported.
- An explicit online `price update` confirms the downloaded contents even
  if the bytes match the active catalog. Once those bytes are active,
  the next price read can show the new confirmation. A subsequent
  successful desktop refresh can show it in Health. A download of a
  version already present leaves its stored rows in place. A read error
  can persist after the new confirmation is recorded.

## Upgrade and Compatibility

- Catalog age records use existing settings storage. A previous file import
  with no online confirmation shows a lower bound if its first-seen date
  is known. The bundled retrieval date can act as confirmation for the
  bundled contents.
- Price-age fields and reasons are additive. Older clients can keep the
  check's existing status while omitting an unrecognized recovery action.
  A version that predates these settings ignores them. Follow the release's
  separate database downgrade guidance when other members change the schema.

## Known Limitations

- Only an explicit online `price update` contacts models.dev. AgentDeck
  schedules no catalog checks or updates. A local file import runs
  offline and adds no online confirmation.
- The catalog becomes stale after more than 30 elapsed days. The threshold
  is fixed. Widgets show no catalog-age warning. The check covers the
  active models.dev contents and excludes model timestamps and the
  official price-rule verification dates.
```

## 主题收尾：稳定契约回写

按 [Documentation Workflow](../../../documentation-workflow.md) 的主题收尾规则，把稳定契约回写 `docs/specs/`。

- 负责人：主控。主控在触发时派发一个文档任务撰写回写，经独立评审通过后与主题归档一并交付；版本成员的选择与组装仍由 v0.10.0 的
  contract topic 承载。
- 触发：主题最后一个任务（#5 与 #8 中较晚的一个）通过评审、适用的证据门禁已满足。版本合同只选入一个成员时，在该成员最后的任务
  （成员 A 为 #5，成员 B 为 #8）满足同样条件后，先回写该成员的部分。
- 目标章节：
  - `docs/specs/cli-design.md`：
    - 「Usage Collection and Attribution」：身份层解析顺序、可证路由（端点与凭据分别取证）、新原因码、单笔响应事实；
    - 「Price Catalog」与「Bundled catalog」：身份表、`price status` 与 `price list` 的身份输出、在线确认与更新尝试记录、
      时效计算与按摘要选取确认；
    - 「Serving Publications and Optional Telemetry」：`CompiledPricingVersion()` 含身份表摘要、读取时重投影时效行；
    - 「Desktop Snapshot Contract」：映射组与剩余字段、健康行的四个可选字段；
    - 「Desktop Application」：菜单栏悬停与 Widget 可信度便签的规则；
    - 「Doctor」与「Health recovery and extension inventory」：`price_freshness` 检查、词表与恢复。
  - `docs/specs/cli-manual.md`：
    - 「Usage」：`MAPPED`、`UNPRICED` 与报告的价目表时效提示；写明新的 `UNPRICED` 行不受 `--top` 影响，现有「`--top N` 覆盖这五个
      区块」一段（主线 `cli-manual.md:685-690`）写的是 `UNPRICED MODELS` 列表，保持不变；
    - 「Price」：`price status` 的时效行与身份表行、`price list` 的身份说明；
    - 「Desktop」：健康页「价目表时效」与 Widget 计价依据；
    - 「Doctor、Watch、Run、Version、Help 与 Completion」：`doctor` 的 `price_freshness` 行。
