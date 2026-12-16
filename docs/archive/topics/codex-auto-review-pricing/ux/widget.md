---
status: historical
retired: 2026-12-16
created: 2026-12-08
updated: 2026-12-11
---

# Widget：计价依据与部分计价的可见性

本文处于**终版阶段**，已与第 10 轮评审通过的定稿 [architecture.md](../architecture.md) 对齐；需求见
[requirements.md](../requirements.md)。Widget 必须自己显示计价依据和未计价原因，
不能只把用户引到菜单栏或 CLI。依据放在现有的**可信度**视图里，主版面的层级与金额写法不变；价目表时效不进入 Widget
（用户 2026-12-08 的决定只涉及 CLI 与菜单栏健康页）。

修订记录：回应需求评审 Round 1 的 CARP-R1-F3、Round 2 的 CARP-R2-F4、Round 3 的 CARP-R3-F2，本文框架评审
Round 1 的 CARP-WG-R1-F1 至 F3，以及框架复评 Round 2 的 CARP-WG-R2-F1（四行预算先为「另有」行与结尾句留位，整组显示或整组
折叠，并加边界断言）。架构评审 Round 1 的 CARP-ARCH-R1-F6 把投影改为映射组（组内已计价、目标缺价、其余三分计数，按真实起点
排序，「其余」原因只取没经映射的调用），本文的组行、数据需求与场景随之更新；新增 A3-SPLIT 场景与规则 9 的高度回退。
界面复评 Round 3 之后再修两处：「另有」只汇总可见行还没有交代的标识（CARP-WG-R2-F1，规则 7）；没有模型名的标识沿用主线
`782fbcbd` 的「客户端未记录模型的用量」，不说成没有价格的模型（CARP-WG-R3-F1，规则 5）。新增 `partial`、`no-model`、
`no-model-client` 三个场景与四张标本。
界面复评 Round 4 之后：已知模型只缺某个价格组件（主线原因码 `component_unmetered`）时，标识行与「其余」行都复用菜单栏的
`partly_unpriced`「部分调用没有价格」，不再落入 `model_unresolved` 的「没有价格的模型」（CARP-WG-R4-F1，见原因短语表）；
架构与原型中高度回退的旧编号已对齐为规则 9。标本不变。
终版对齐（CAP-UXWG-FA-F1）：只把开头的阶段声明改为终版阶段，注明已与第 10 轮评审通过的定稿 architecture.md 对齐；正文、规则与标本不变。

## 现有呈现（已在代码中核对）

**原生文案勘误（IDR-R1-F1）。** 下文改动表的前后两列、规则 8、各场景的正文与表格、标本和截图中，覆盖标签、无映射标题和不完整结尾均沿用网页标本文字。原生验收以本段和需求 R4 为准。覆盖标签统一沿用已发布的「定价覆盖」/「Pricing coverage」，有映射时在同一标签后追加映射数和适用的未计价数。例如「定价覆盖 · 映射 1 · 未计价 2」/「Pricing coverage · 1 mapped · 2 unpriced」。不完整便签结尾统一为「成本仍明确标记为不完整」/「Cost remains visibly incomplete」。无映射时的原生标题为「未定价标识符」/「Unpriced identifiers」。映射只影响说明与计数，不改变覆盖指标名称或结尾句。

- Magnitude：金额不完整时在金额前加 `≈`，并显示「成本不完整 · N 项未计价」标记。相关代码是
  `apps/macos/AgentDeckWidget/WidgetDomain.swift` 中的 `incompleteCost` 和 `WidgetViews.swift` 中的 `PricingFlag`。
- 可信度视图：
  - 小号只显示可确定比例，不显示「定价覆盖」；
  - 中号显示「定价覆盖」标签、百分比与进度条；
  - 大号有供应商分区时，分区标题右侧显示覆盖百分比。底部元素二选一：不完整时是「未定价标识符」便签（警告底色），
    只写**第一个**标识名和「成本仍明确标记为不完整」，不写其余标识的数量；完整时是「定价覆盖」条（信息底色）。

  相关代码是 `WidgetViews.swift` 中的 `UnpricedNote`、`PricingCoverage` 和 `WidgetDomain.swift` 中的 `WidgetTrustPricing`。

## 改动

| 尺寸 | 改动前 | 改动后 |
| --- | --- | --- |
| 小 | 可确定比例 | 不变。空间不足以放依据，依据在中号与大号 |
| 中 | 覆盖标签「计价覆盖」 + 百分比 + 进度条 | 有映射时覆盖标签改为「计价覆盖 · 映射 N · 未计价 M」/「Coverage · N mapped · M unpriced」；M 为 0 时省略未计价一项，写「计价覆盖 · 映射 N」/「Coverage · N mapped」。百分比与进度条不变。没有映射时保持原样 |
| 大 | 不完整：「未计价标识」便签，只写第一个标识名与「成本仍然可见地不完整」。完整：「计价覆盖」条 | 有映射时，无论完整与否，底部元素都是「计价依据 · 按日期映射」/「Pricing basis · dated mappings」便签，逐行写依据与原因（见下）。不完整时警告底色并以「成本仍然可见地不完整」结尾；完整时信息底色，不写这一句。没有映射时保持现有两种写法，只在标识名后附原因 |

完整且有映射时，依据便签取代「定价覆盖」条。覆盖百分比仍在供应商分区标题右侧；没有供应商分区时，便签标题行右侧
写覆盖百分比，写法与 `PricingCoverage` 相同，所以覆盖值不会因为改动而消失。原型的分区标题总是带覆盖百分比，
只覆盖前一种情形，后一种在原生验收中检查。

## 大号便签的规则

便签内容由原型 `prototype/src/widgetPricing.js` 的 `pricingBasisLines` 生成，规则只有一份：

1. **分组。**每个已映射的标识一组，按标识名升序。组内按映射组次序（architecture.md §A3：区间组按区间起点的 instant，
   同一起点再按目标；单笔响应事实组排在区间组之后）每个映射组一行：`标签 → 目标 · 适用范围 · 次数` /
   `label → target · scope · calls`。区间组的适用范围写渠道（见下表），单笔响应事实组写「响应记录」/`response record`。
   标题在至少有一个区间组时为「计价依据 · 按日期映射」/`Pricing basis · dated mappings`，只有单笔响应事实组时为
   「计价依据」/`Pricing basis`。
2. **组内计数。**按映射组的三个计数写次数，不把一组说成全部有价或全部缺价：

   | 组内情况 | 中文 | English |
   | --- | --- | --- |
   | 全部已计价 | `N 次` | `N calls` |
   | 全部缺价（目标没有价格） | `N 次已确认，目标没有价格` | `N calls confirmed, target has no price` |
   | 其他 | `N 次，m 次目标没有价格[，r 次缺其他价格]` | `N calls, m without a target price[, r missing other prices]` |

   `m` 是 `rate_missing_calls`，`r` 是缺其他价格组件的次数（`calls − priced_calls − rate_missing_calls`），为 0 的一项省略。
   目标没有价格写在组行里，不写成「没有价格的模型」。
3. **其余调用。**这个标识还有没经任何映射组解释、仍未计价的调用时，在它的组行之后写**一次**
   `其余 N 次 · 原因短语` / `Other N calls · reason`。N 是 `unmapped_unpriced_calls`，原因取 `unmapped_reasons` 的主原因，
   只来自这些调用，不借用组内缺价或其他标识的原因；短语按下文原因短语表。
4. **续行。**组内只有第一行写标签，后面的行省去标签并缩进；无障碍标签仍写全句（`标签 其余 N 次 · …` /
   `label, other N calls · …`）。每行有独立的键：区间组用标识加区间 ID，单笔响应事实组用标识加 `response:` 加目标，
   其余行用标识加 `rest`。同一标识的两个组不会被当成同一行。
5. **未映射的未计价标识。**第一个完全没有映射的未计价标识自成一组：`标签 · 原因短语`。已映射的标识不再以这种形式出现。
   标识没有模型部分时（客户端没有写模型名），名称与主线 `782fbcbd` 的 `UnpricedIdentifierName.shown` 相同，不附原因短语：
   空串写「客户端未记录模型的用量」/`Usage without a model name`；以 `/` 结尾的写成客户端前缀加这句，例如
   `antigravity/客户端未记录模型的用量` / `antigravity/Usage without a model name`。空串同样是一个标识，按名称升序排在最前，
   不会被当成「没有标识」而只剩「另有」行；也不会因为没有原因码而写成「没有价格的模型」。
6. **行数预算（CARP-WG-R2-F1）。**标题之下最多 4 行（`LARGE_BASIS_ROWS`），依据行、「另有」行和结尾句都算。先确定一定要有的行：
   不完整时的结尾句；规则 5 之外还有未映射的未计价标识时的「另有」行（这些标识从不单独成行）。剩下的行数放得下全部组就全部显示；
   放不下时再留一行给「另有」，其余按上面的次序**整组**放入，放不下的那一组及其后的内容都不显示，不跳着放，也不拆组。
   第一组本身就超出时：预算至少 2 行，保留它前几条组行与其余行；只有 1 行，只留它的第一条组行，其余行计入「另有」。
7. **「另有」行。**没显示的内容合成一行：`另有 N 条映射依据、M 项未计价` / `N more mappings · M more unpriced`；
   只有未计价时写 `另有 M 项未计价` / `M more unpriced`，只有映射时写 `另有 N 条映射依据` / `N more mappings`。
   N 是没显示的映射组数，M 是可见行还没有交代的未计价标识数，同一标识只算一次。一行交代了它的标识有未计价调用，当且仅当
   它是其余行、规则 5 的未映射行，或组内有未计价调用的组行（全部缺价、`m 次目标没有价格` 或 `r 次缺其他价格`）。例如一个
   `calls=2、priced_calls=1、rate_missing_calls=0` 的组行已经写出「1 次缺其他价格」，这个标识就不再计入 M；整组折叠进「另有」的
   标识才计入。因为全部组都显示时每个有未计价调用的已映射标识都已交代，规则 6 的预算不必为它们另留「另有」行。
8. **结尾与底色。**不完整时以「成本仍然可见地不完整」/「Cost remains visibly incomplete」结尾，警告底色；
   完整时不写这一句，信息底色。
9. **高度回退。**规则 6 的 4 行是逻辑行。原生字体折行后放不下时，用同一函数依次按 3 行、2 行重新分配，直到放得下：
   原生用 `ViewThatFits` 按 4、3、2 的次序给出候选，原型在测得溢出时逐级减行（`Widgets.jsx` 的 `PricingBasisNote`，
   `data-basis-rows`）。每个候选都满足规则 6，所以降级时仍按整组折叠，「另有」行与结尾句保留；2 行时只剩「另有」行与结尾句。
   不截断行，也不拆开同一组。

边界断言（`src/widgetPricing.test.js`）：

- 复评的复现输入是 F-PRICING-1 再加一个未知标签。修订后显示映射行与其余行、「另有 2 项未计价」和结尾句，共 4 行；
- fixture、multi、complete、split、unproven、partial 与一个首组超长的标识（四段区间加其余调用），各加 0–3 个未映射标识，完整与
  不完整两种，在 4、3、2 行三个候选下：依据行、「另有」行与结尾句之和不超过候选行数；有其余行就有它的组行；没显示的映射组都计入
  「另有」；全部组都显示且未映射标识不超过一个时没有「另有」行；
- 复评 Round 3 的反例（CARP-WG-R2-F1）：3、2、1 个 `calls=2、priced_calls=1、rate_missing_calls=0` 的已映射标识分别放进 4、3、2 行
  预算，中英文都只有这些组行加结尾句，分别为 4、3、2 行，没有「另有」；修复前分别多出「另有 3/2/1 项未计价」，为 5、4、3 行。
  同一输入在 3 行预算下整组折叠两组，写「另有 2 条映射依据、2 项未计价」，可见的那一组不重复计入；
- 没有模型名（CARP-WG-R3-F1）：空串与 `antigravity/` 在中英文下分别显示规则 5 的名称，不出现「没有价格的模型」；与映射组同时出现时
  它是可见的第一个未映射行；超出预算时只在「另有」中计一次。

适用渠道用菜单栏与 CLI 共用的词表与次序（`prototype/src/pricingBasis.js` 的 `scopeCompact`）：

| `include_channels` 中的值 | 中文 | English |
| --- | --- | --- |
| `api_key` | `官方 API key` | `official API key` |
| `personal_subscription` | `个人订阅` | `personal subscription` |
| `enterprise_usd` | `Enterprise USD` | `Enterprise USD` |

多个渠道按上表次序列出，中文用顿号、英文用逗号连接，例如 `官方 API key、个人订阅` / `official API key, personal subscription`。
数据里的渠道次序不影响显示。

原因短语与菜单栏主金额说明同一规则（主线 `MenuBarViewModel.reasonCopies`：`model_unresolved` 以外的原因都写
`partly_unpriced`），标识行（规则 5）与「其余」行（规则 3）共用：

| 主原因码 | 中文 | English |
| --- | --- | --- |
| `model_mapping_unproven` | 实际模型未经确认 | Model not confirmed |
| `model_experimental` | 实验模型 | Experimental model |
| `model_unresolved`（身份表与目录都不认得的标签） | 没有价格的模型 | Model without a price |
| 其他原因码，例如已知模型只缺某个价格组件时的 `component_unmetered`（`gpt-5.4` 只缺 output，或已映射标识的其余调用只缺 cache_write） | 部分调用没有价格 | Some calls have no price |

主原因按 `model_experimental`、`model_mapping_unproven`、`model_unresolved` 的次序取，都没有时取第一个原因码。最后一行与菜单栏
主金额说明的 `partly_unpriced` 是同一份文案（主线 `DesktopCopy.moneyPartlyUnpriced`），CARP-WG-R4-F1。

已证实身份（区间或单笔响应事实）但目标没有价格的情形不用 `model_unresolved` 的短语，而是写在组行里（规则 2），
不会说成标签本身没有价格，也不会把不认得的标签说成已确认。

## 中号计数

N 是已映射的**不同**标识数，一个标识有几个映射组都只算一次。M 是有未计价调用的不同标识数：
`unpriced_identifiers` 与仍有未计价调用（组内缺价、缺其他组件或其余调用）的已映射标识取并集，部分映射的标识两边都算。
名单与菜单栏计价覆盖卡一致。

## 场景

### F-PRICING-1（`widgetPricing=fixture`）

时钟 2026-08-18T12:00:00Z，覆盖 60%（3/5）。中号「计价覆盖 · 映射 1 · 未计价 2」/「Coverage · 1 mapped · 2 unpriced」。
大号（`src/widgetPricing.test.js` 断言）：

| 行 | 中文 | English |
| --- | --- | --- |
| 标题 | `计价依据 · 按日期映射` | `Pricing basis · dated mappings` |
| 映射 | `acme-route-alias → gpt-5.4 · 官方 API key · 2 次` | `acme-route-alias → gpt-5.4 · official API key · 2 calls` |
| 其余（续行） | `其余 1 次 · 实际模型未经确认` | `Other 1 call · Model not confirmed` |
| 未映射的未计价 | `codex-auto-review · 实际模型未经确认` | `codex-auto-review · Model not confirmed` |
| 结尾 | `成本仍然可见地不完整` | `Cost remains visibly incomplete` |

### F-PRICING-3（`widgetPricing=multi`）

与菜单栏 F-PRICING-3 同一组调用（requirements.md 的 F-PRICING-3；测试核对两边的次数一致）。时钟 2027-01-02T12:00:00Z，
10 次调用中 7 次有价，覆盖 70%：

- `relay-pool-alias`：两个区间，2 次映射到 `gpt-5.4`（API key），1 次映射到 `gpt-5.6-luna`（API key 与个人订阅），
  另有 1 次路由未证、未计价；
- `steady-alias`：2 次全部映射到 `gpt-5.4`；
- `codex-auto-review` 1 次、`fixture-mystery-model` 1 次未计价；`gpt-5.4` 直接命名 2 次。

中号「计价覆盖 · 映射 2 · 未计价 3」/「Coverage · 2 mapped · 3 unpriced」（`relay-pool-alias` 只算一次）。

不受行数预算限制时的完整次序：

| 组 | 中文 | English |
| --- | --- | --- |
| `relay-pool-alias` | `relay-pool-alias → gpt-5.4 · 官方 API key · 2 次` | `relay-pool-alias → gpt-5.4 · official API key · 2 calls` |
| | `→ gpt-5.6-luna · 官方 API key、个人订阅 · 1 次` | `→ gpt-5.6-luna · official API key, personal subscription · 1 call` |
| | `其余 1 次 · 实际模型未经确认` | `Other 1 call · Model not confirmed` |
| `steady-alias` | `steady-alias → gpt-5.4 · 官方 API key · 2 次` | `steady-alias → gpt-5.4 · official API key · 2 calls` |
| `codex-auto-review` | `codex-auto-review · 实际模型未经确认` | `codex-auto-review · Model not confirmed` |

大号实际显示：五条依据加结尾句放不下，留一行给「另有」、一行给结尾句，依据只剩两行。第一组三行本身就超出，
保留它的第一个目标与其余行：

| 行 | 中文 | English |
| --- | --- | --- |
| 映射 | `relay-pool-alias → gpt-5.4 · 官方 API key · 2 次` | `relay-pool-alias → gpt-5.4 · official API key · 2 calls` |
| 其余（续行） | `其余 1 次 · 实际模型未经确认` | `Other 1 call · Model not confirmed` |
| 另有 | `另有 2 条映射依据、2 项未计价` | `2 more mappings · 2 more unpriced` |
| 结尾 | `成本仍然可见地不完整` | `Cost remains visibly incomplete` |

### 完整变体（`widgetPricing=complete`）

F-PRICING-3 去掉路由未证的那 1 次、`codex-auto-review` 与 `fixture-mystery-model`，7 次全部有价，覆盖 100%。
中号「计价覆盖 · 映射 2」/「Coverage · 2 mapped」。大号信息底色，没有结尾句，四行都给依据：

| 行 | 中文 | English |
| --- | --- | --- |
| 映射 | `relay-pool-alias → gpt-5.4 · 官方 API key · 2 次` | `relay-pool-alias → gpt-5.4 · official API key · 2 calls` |
| 映射（续行） | `→ gpt-5.6-luna · 官方 API key、个人订阅 · 1 次` | `→ gpt-5.6-luna · official API key, personal subscription · 1 call` |
| 映射 | `steady-alias → gpt-5.4 · 官方 API key · 2 次` | `steady-alias → gpt-5.4 · official API key · 2 calls` |

### A3-SPLIT（`widgetPricing=split`）

architecture.md §A3 的架构夹具，与菜单栏 `mappedSplit`、CLI `stats-split` 同一组调用（`src/pricingCli.test.js` 断言三端一致）。
时钟 2027-01-02T12:00:00Z，4 次调用中 2 次有价，覆盖 50%。`split-alias` 同一天相接两段：S1 `[00:00, 09:00)` → `gpt-5.4` 1 次；
S2 `[09:00, 01-09)` → `fixture-late-model` 2 次，目标 10:00 才有价格，所以 1 次缺价、1 次有价；另有 1 次路由未证。
数据中 S2 写在前面，显示按真实起点 S1 在前。中号「计价覆盖 · 映射 1 · 未计价 1」/「Coverage · 1 mapped · 1 unpriced」。

大号放得下 4 行时：

| 行 | 中文 | English |
| --- | --- | --- |
| 映射 | `split-alias → gpt-5.4 · 官方 API key · 1 次` | `split-alias → gpt-5.4 · official API key · 1 call` |
| 映射（续行，组内部分缺价） | `→ fixture-late-model · 官方 API key · 2 次，1 次目标没有价格` | `→ fixture-late-model · official API key · 2 calls, 1 without a target price` |
| 其余（续行） | `其余 1 次 · 实际模型未经确认` | `Other 1 call · Model not confirmed` |
| 结尾 | `成本仍然可见地不完整` | `Cost remains visibly incomplete` |

原型的中文标本里，第二行在 Widget 宽度内折成两行，4 行放不下，按规则 9 回退到 3 行：第一组超出、预算只有 1 行，只留 S1 一行，
接「另有 1 条映射依据、1 项未计价」与结尾句。英文标本 4 行放得下。原生字体下实际取哪个候选，在原生验收中记录。

单笔响应事实组（单元级，`src/widgetPricing.test.js`）：标题为「计价依据」，组行为
`acme-route-alias → fixture-unlisted-model · 响应记录 · 1 次已确认，目标没有价格` /
`acme-route-alias → fixture-unlisted-model · response record · 1 call confirmed, target has no price`。

### 只有生产条目（`widgetPricing=unproven`）

`codex-auto-review` 1 次未计价，覆盖 75%。中号保持「计价覆盖」。大号保持「未计价标识」标题，写
`codex-auto-review · 实际模型未经确认` / `codex-auto-review · Model not confirmed` 与结尾句。

### 组行已交代缺价（`widgetPricing=partial`）

复评 Round 3 的输入：`partial-alias-0`、`-1`、`-2` 三个已映射标识，各有一个映射到 `gpt-5.4` 的组，2 次调用中 1 次有价、1 次缺其他
价格组件，覆盖 50%。中号「计价覆盖 · 映射 3 · 未计价 3」/「Coverage · 3 mapped · 3 unpriced」。

逻辑预算为 4 行时，三条组行加结尾句正好 4 行，没有「另有」：

| 行 | 中文 | English |
| --- | --- | --- |
| 映射 | `partial-alias-0 → gpt-5.4 · 官方 API key · 2 次，1 次缺其他价格` | `partial-alias-0 → gpt-5.4 · official API key · 2 calls, 1 missing other prices` |
| 映射 | `partial-alias-1 → …`（同上） | `partial-alias-1 → …` |
| 映射 | `partial-alias-2 → …`（同上） | `partial-alias-2 → …` |
| 结尾 | `成本仍然可见地不完整` | `Cost remains visibly incomplete` |

原型宽度下第一条组行折成两行，4 行放不下，按规则 9 回退到 3 行：只留第一组，接「另有 2 条映射依据、2 项未计价」/
`2 more mappings · 2 more unpriced` 与结尾句。可见的 `partial-alias-0` 已由组行交代，不计入「另有」；修复前这里写 3 项未计价。

### 没有模型名（`widgetPricing=no-model`、`no-model-client`）

一个没有映射、客户端没有写模型名的未计价标识，覆盖 75%。中号保持「计价覆盖」，大号保持「未计价标识」标题：

| 场景 | 标识 | 中文 | English |
| --- | --- | --- | --- |
| `no-model` | `""` | `客户端未记录模型的用量` | `Usage without a model name` |
| `no-model-client` | `antigravity/` | `antigravity/客户端未记录模型的用量` | `antigravity/Usage without a model name` |

两者都不附原因短语，以结尾句收尾。

## 原型与标本

原型入口：`preview.html?surface=widgets&widgetPricing=fixture|multi|complete|split|unproven|partial|no-model|no-model-client`，
可加 `&lang=en`、`&theme=light`。
带这个参数时画廊只显示可信度一组，便于对照。

可信度视图里的归因金额与百分比（例如「可确定 $8.81 · 97.2%」）是原型现有的基线数据，
只用来提供版面上下文，不属于夹具。计价覆盖与依据便签的数字和标识来自夹具。

下表固定在提交 `8f3e9e3822aced13bbca552dafe67e55a11ab64d` 的网页原型，按该提交的文件内容核对。整合 #135 的 `d2d68845` 更新了 `Widgets.jsx`，在 `28423cbd` 上该文件的 SHA-256 为 `4529ff5f40e9e07fe943aa14f499b5945511d3237fe49d59d076dcbdc45663d4`。其余四份源码与十二张图片保持不变。本次勘误未重新生成图片。下表中该文件的摘要仅对应冻结版本。

| 文件 | 证明什么 | SHA-256 |
| --- | --- | --- |
| `prototype/specimens/codex-auto-review-pricing-widget-trust-fixture-zh-dark.png` | 中文深色 F-PRICING-1：中号「映射 1 · 未计价 2」；大号标题、带渠道的映射行、缩进的其余行、另一标签的原因、结尾句 | `fb844019cd57ebff1612f36f62befd70e02567dcc275a3f192fdc53fcb7ba4fd` |
| `prototype/specimens/codex-auto-review-pricing-widget-trust-fixture-en-light.png` | 英文浅色 F-PRICING-1：依据行在 Widget 宽度内折行，不截断 | `b53231ef412c227f591d8164d2178f719215a5be2bb46d02ab6041a41b6a8be8` |
| `prototype/specimens/codex-auto-review-pricing-widget-trust-multi-zh-dark.png` | 中文深色 F-PRICING-3：中号按不同标识计数「映射 2 · 未计价 3」；大号四行预算、组不拆开、「另有 2 条映射依据、2 项未计价」 | `b3b616a84b696fa696198a9770f63d57b16557069f3609b52effd9f1f1200b16` |
| `prototype/specimens/codex-auto-review-pricing-widget-trust-multi-en-light.png` | 英文浅色 F-PRICING-3：最长的映射行与「另有」行在宽度内折行 | `fbc85d9e47d73b54fc4b260e55b19c5b83e3fea9e289515efe7a34b5c990f6df` |
| `prototype/specimens/codex-auto-review-pricing-widget-trust-complete-zh-dark.png` | 完整变体：中号省略「未计价 0」；大号信息底色、同一标签两个目标各自成行、没有结尾句 | `5fa99f7ef3c0ea377fe42fe23563a6283bdebb65bec2b87ff4268507042afc2e` |
| `prototype/specimens/codex-auto-review-pricing-widget-trust-unproven-zh-dark.png` | 没有映射时：中号保持原标签，大号保持「未计价标识」标题并附原因 | `b7a86aa4978facb260c23c88370441bddd0284657c35cf07c22ae9491602e848` |
| `prototype/specimens/codex-auto-review-pricing-widget-trust-split-zh-dark.png` | 中文深色 A3-SPLIT：中号「映射 1 · 未计价 1」；第二组行折行后 4 行放不下，按规则 9 回退到 3 行，整组折入「另有 1 条映射依据、1 项未计价」 | `40b66790f2d0bd064e386ebb666649cac2e0ba37125d93d9ac6653b707328b4a` |
| `prototype/specimens/codex-auto-review-pricing-widget-trust-split-en-light.png` | 英文浅色 A3-SPLIT：4 行放得下；S1 在 S2 前、组内部分缺价「2 calls, 1 without a target price」、其余原因只来自没经映射的那 1 次 | `14e5c0aac66deb93f15da07709876ec1f9564c740d80c3f877d8a443f9c2bcc7` |
| `prototype/specimens/codex-auto-review-pricing-widget-trust-partial-zh-dark.png` | 中文深色 `partial`：中号「映射 3 · 未计价 3」；首行折行后回退到 3 行，「另有 2 条映射依据、2 项未计价」不重复计入可见的那一组 | `d6fe6e96e21b4750d51b6a3ac4aee1b97ee7d6eb5d2562d5a19c40343582b51b` |
| `prototype/specimens/codex-auto-review-pricing-widget-trust-partial-en-light.png` | 英文浅色 `partial`：组行写「2 calls, 1 missing other prices」，「2 more mappings · 2 more unpriced」 | `0d9797f85e75eaa876f025ba42e8ab5d705622c3335df4a84978ba5cf453c06f` |
| `prototype/specimens/codex-auto-review-pricing-widget-trust-no-model-zh-dark.png` | 中文深色 `no-model`：空标识写「客户端未记录模型的用量」，不只剩「另有」行，不写原因短语 | `fb5a57a793ac1dd07e97e8ceeda92812ecad98b00588ff8fe6b6d963936fd239` |
| `prototype/specimens/codex-auto-review-pricing-widget-trust-no-model-client-en-light.png` | 英文浅色 `no-model-client`：`antigravity/Usage without a model name`，不写「Model without a price」 | `541627b9454501afe0e92d011cfdb0bf14553bb0eecc9be5fd6371dddcaacec4` |
| `prototype/src/widgetPricing.js` | 八个场景的映射组投影与便签、中号计数、行数预算与高度回退、「另有」计数、原因短语与没有模型名的标识的唯一规则（注释编号与本文规则 1 至 9 相同） | `2986e925351e447c6423385b80484f1996c09ee25f5bc450cd0836cd215fd3eb` |
| `prototype/src/widgetPricing.test.js` | 各场景逐行、键唯一、组不拆开、预算与三个高度候选的边界、完整分支、原因归属、与菜单栏同一组调用、复评 Round 3 的两组反例、Round 4 的组件缺价反例（中英文标识行与其余行） | `1ead341ff6fd20604f3f5fde5b51429a6c8fa5a6d78109cde097dc65aa9d7684` |
| `prototype/src/i18n.js` | Widget 便签文案，包括「客户端未记录模型的用量」/`Usage without a model name` | `d497b8e702e25ba535fbaf5628471635cbb1f5ca7566fbd6e0d9a187b5348f38` |
| `prototype/src/pricingBasis.js` | 渠道词表与次序、映射组次序与三分计数（与菜单栏、CLI 共用） | `8b1ec7347f5f893b74605c748b06dc6076a7713ef13a0b9e41542a86602bf40c` |
| `prototype/src/Widgets.jsx` | 可信度视图的便签渲染：续行缩进、每行独立键、无障碍全句、底色、规则 9 的高度回退 | `9bab7dc71f6f289013ae9e7456877c67c1df957e24523c0ec8250cd2bb22a3bd` |

全部十二张标本在 Round 4 修订后用修订后的原型重新渲染，SHA-256 全部不变，直接复用：八个场景在 4、3、2 行与中英文下，
修订前后的 `pricingBasisLines` 输出与中号标签逐项相同（48 组对照）。组件缺价的反例不在这些场景中，由
`src/widgetPricing.test.js` 断言。

![可信度视图的计价依据](../../../../../prototype/specimens/codex-auto-review-pricing-widget-trust-multi-zh-dark.png)

## 数据需求

| 元素 | 字段 | 现状 |
| --- | --- | --- |
| 覆盖百分比、`≈`、标记 | `pricing_complete`、`unpriced_components`、`PresentationPricingItem.unpriced_identifiers` | 已有 |
| 中号「映射 N」、大号分组与组行 | `PresentationPricingItem.mapped_identifiers[]`（按 `identifier` 升序）：`identifier`、`unmapped_unpriced_calls`、`unmapped_reasons`、`groups[]`（映射组次序）：`evidence_class`、`resolved_model`、`rule_id`、`effective_from`、`scope`（`endpoint`、`include_channels`）、`calls`、`priced_calls`、`rate_missing_calls` | 新增，见 architecture.md §A3 |
| 大号原因短语 | 已映射标识的其余原因取它自己的 `unmapped_reasons`；完全没有映射的未计价标识取 `PresentationPricingItem.unpriced_reasons` 中它的主原因码 | 新增，见 architecture.md §A3 |

映射在 Go 侧完成，Widget 只读计价后的投影，不读身份表，也不判断路由。旧版 Widget 读到新字段时忽略它们，呈现与改动前相同。
这些字段都在现有呈现快照里，不需要新的持久结构。

## 验收

- 在原生隔离宿主中加载 F-PRICING-1 的固定时钟夹具快照（时钟 2026-08-18T12:00:00Z），检查：
  - 小号保持现有范围，不显示覆盖与依据；
  - 中号覆盖 60%，覆盖标签为「映射 1 · 未计价 2」；
  - 大号依据便签的标题、带渠道的映射行、续行的其余原因、`codex-auto-review` 的原因与结尾句。

  覆盖中英文与深浅色。
- 加载 F-PRICING-3 快照（时钟 2027-01-02T12:00:00Z），检查中号「映射 2 · 未计价 3」，大号四行预算内的两条依据、
  「另有 2 条映射依据、2 项未计价」与结尾句，英文的最长行不被裁切。
- 加载完整变体快照，检查中号「映射 2」、大号信息底色、两个目标各自成行、没有结尾句；分别检查有与没有供应商分区时
  覆盖百分比仍然可见。
- 再加载只有生产条目的快照，检查中号与大号的无映射写法。
- 按 architecture.md §C2 的 Widget 验收宿主进行，只写 Debug App Group，不写发布版 App Group：
  - Debug 身份与团队签名；带标签的 helper 在隔离 HOME 中播种夹具与验收时钟。
  - 注册前用注册前模式检查，清单为空或只有验收副本才继续；注册后用默认模式，必须只有验收副本这一条注册。
  - 桥接前确认运行中的 Debug 应用只有验收宿主；每次写入容器与最后恢复之前核对摘要。出现其他注册、其他 Debug 应用在运行或摘要
    不符时停止，请用户处理。
  - 添加小号、中号、大号 Widget 与截图先用自动化完成。自动化做不到时（以往记录中 computer-use 操作不了 Widget 编辑器，执行时
    再确认），由用户添加；系统弹出授权提示时由用户处理，之后继续。
- 标本只证明层级、文案和折行，不证明原生字体与 WidgetKit 的实际裁切。原生实现按规则 6 的预算排版，放不下时按规则 9
  依次回退到 3 行、2 行；验收记录每个场景实际取的候选。不截断行，不拆开同一组。
