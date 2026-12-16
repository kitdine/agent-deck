---
status: historical
retired: 2026-12-16
created: 2026-12-08
updated: 2026-12-14
---

# 菜单栏：计价依据、未计价原因与价目表时效警告

本文处于**终版阶段**，已与第 10 轮评审通过的定稿 [architecture.md](../architecture.md) 对齐；需求见
[requirements.md](../requirements.md)。版式和金额写法以共享 [产品原型](../../../../../prototype/README.md) 为准：

- 金额只有 `$`、`≈$`、`—` 三种写法；
- 说明文字放在悬停里，计价覆盖放在归因页最后；
- 健康问题只在页脚健康图标点小点，横条只留给必须处理的事。

本专题不新增卡片、横条或金额写法。修订记录：

- 回应需求评审 Round 1 的 CARP-R1-F2、F3，Round 2 的 CARP-R2-F2、F3、F5；
- 回应 Round 3 的 CARP-R3-F2（已证身份但缺费率与未知标签分开写）、CARP-R3-F3（时刻异常与最近一次失败并存）；
- 回应本文框架评审 Round 1 的 CARP-MB-R1-F1 至 F3；
- 对齐架构评审 Round 1 的 CARP-ARCH-R1-F6（本文框架评审已通过，只改受它影响的部分）：映射组按组内已计价、目标缺价、
  其余三分计数，悬停组头据此写部分计价；组次序按区间起点的真实时刻；「其余调用」的原因只取没经映射的调用；
  新增单笔响应事实组的依据句、A3-SPLIT 与单笔响应事实缺价两组悬停标本。既有标本在本轮重新渲染后 SHA-256 不变，直接复用。
- 回应终版对齐评审 Round 5 的 CAP-UXMB-FA-F1 至 F3：声明终版阶段；规则 9、规则 10 与验收按 architecture.md §B4 补全重投影的
  四项前提、提示条只在主面板、目录损坏时同内容成功更新须重启宿主才在应用中可见；补全英文悬停组头；写明未计价标识的名字沿用
  主线 `UnpricedIdentifierName.shown`。标本不变。

成员 B 的健康页按用户 2026-12-08 的决定（「CLI 提示，同时在菜单栏健康页显示一个警告」）设计。目录损坏时按用户同日的第二项决定
「沿用现有桌面恢复」：本轮只改两个时刻缺失场景的标本与验收条款，其余标本与文案不变。

## 先说明数据来源

生产身份表里的 `codex-auto-review` 没有任何已证实区间（requirements.md「证据核对」），所以用真实数据时，
菜单栏**不会出现**按映射计价的金额；会出现的是 `codex-auto-review` 的「实际模型未经确认」原因。
映射展示只能用合成夹具证明机制：

- F-PRICING-1 的合成标签 `acme-route-alias`：3 次调用的端点都已证为官方、凭据为 API key，其中 2 次落在区间内、
  按 `gpt-5.4` 映射，1 次在区间外未计价，金额 `≈$0.03`。
- F-PRICING-3 的合成标签 `relay-pool-alias`（两段区间、两个目标、一次路由未证）、`steady-alias`（全部经映射计价）
  与 `fixture-mystery-model`（身份表与目录都不认得），时钟 2027-01-02T12:00:00Z，用来证明多区间、多渠道、跨年与单次调用的写法。
- F-PRICING-1 的单元级补充「已证身份但缺费率」：同一区间改为解析到目录中没有的 `fixture-unlisted-model`；
  另一条单元级补充是单笔响应事实确认为 `fixture-unlisted-model`、目标缺价（与 CLI 的 `invocation-response-fact-no-rate` 同一笔）。
- 架构夹具 A3-SPLIT 的 `split-alias`（architecture.md §A3，时钟 2027-01-02T12:00:00Z）：同一天相接的两段区间，第二段的目标
  10:00 才有价格，组内 1 次缺价、1 次有价；另有 1 次路由未证。CLI 与 Widget 用同一组调用。
- 标签行的金额、次数、依据日期、适用渠道和原因与夹具一致。面板上其余各行（Claude、`gpt-6.2-sol` 等）
  是原型现有的 30 天基线数据，只用来提供版面上下文，不属于夹具；面板顶部的日期也属于基线。
- 原生验收必须改用只含夹具的固定时钟快照，见文末「验收」。

## 成员 A：归因页「按模型」与「计价覆盖」

模型行仍按观测名显示，金额写法跟随该行的计价状态。依据只出现在悬停说明里，按以下顺序排列：

1. 金额行，沿用现有写法。
2. 每个映射组两行。映射组是同一标签、同一区间（或同一单笔响应事实目标）的调用，组头按组内三个计数写（architecture.md §A3）：
   - 全部已计价：「`N` 次按 `目标模型` 计价」/「`N` calls priced as `target`」；
   - 全部缺价：「`N` 次确认为 `目标模型`，目录中没有它的价格」/「`N` calls confirmed as `target`, which has no catalog price」；
   - 部分：「`N` 次确认为 `目标模型`：`k` 次已计价，`m` 次目录中没有它的价格[，`r` 次缺少其他价格组件]」/
     「`N` calls confirmed as `target`: `k` priced, `m` without a catalog price[, `r` missing other price components]」，
     两种语言都省略为 0 的一项；
   - 英文三种组头在 `N` 为 1 时都写「1 call」（与原型 `pricingBasis.js` 的 `hoverHead` 相同）；
   - 第二行：区间组写「依据：厂商确认 `日期范围` `适用渠道`路由的实际模型」；单笔响应事实组写「依据：响应自身记录的实际模型，只作用于这些响应」/「Basis: the model each response reported, for those responses only」。
3. 原因行，每种原因一行：
   - 行内已有映射时，未证实的原因改用「其余调用……」句式。原因取 `unmapped_reasons`，只来自没经任何映射组解释、仍未计价的调用，
     不借用组内缺价；
   - 目标缺价已由映射组的组头说明，不再重复「没有这个模型的价格」；
   - 身份表与目录都不认得的标签照旧写「没有这个模型的价格」，不说模型已确认。

**映射组的次序与上限：** 区间组按区间起点的真实时刻升序，起点相同按目标模型名升序；单笔响应事实组排在区间组之后。
显示用的 `from_date` 不参与排序，所以同一天相接的两段仍按真实先后排列（A3-SPLIT）。最多 3 组，其余合成一行
「另有 N 段映射」/「N more mappings」，完整列表见 CLI 的 `MAPPED`。

**渠道词表与次序：** 区间的适用范围只有一种端点（已证为官方），凭据渠道按固定次序排列，与数据里的书写次序无关：

| 渠道值 | 中文 | English |
| --- | --- | --- |
| `api_key` | API key | API key |
| `personal_subscription` | 个人订阅 | personal subscription |
| `enterprise_usd` | Enterprise USD | Enterprise USD |

- 一个渠道：「官方 API key 路由」/「official API key route」；
- 多个渠道：「官方 API key、个人订阅、Enterprise USD 路由」/「official API key, personal subscription, Enterprise USD routes」；
- 词表外的取值（加载器不允许，旧应用读到新值时）按原码排在最后。

**日期：**

- 按 UTC 日历日书写，与 CLI 的 UTC 时刻一致。终点写已证实区间终点（不含）前一刻所在的日期：
  F-PRICING-1 的区间止于 2026-08-18T06:00:00Z，写「8月18日」。需要精确时刻时看 CLI 的 `MODEL MAPPING`。
- 两端不同年，或与当前时刻（原型是夹具时钟）不在同一年时，两端都写年份；同一天只写一次。
- 中文「2026年12月28日–2027年1月2日」，英文「Dec 28, 2026 – Jan 2, 2027」。

| 情形 | 金额 | 悬停（中文） | Hover (English) |
| --- | --- | --- | --- |
| 部分调用已映射，其余未确认（F-PRICING-1 `acme-route-alias`） | `≈$0.03` | 2 次按 gpt-5.4 计价 / 依据：厂商确认 8月12日–8月18日 官方 API key 路由的实际模型 / 其余调用的实际模型没有来源确认 | 2 calls priced as gpt-5.4 / Basis: vendor-confirmed model on the official API key route, Aug 12 – Aug 18 / No source confirms the model for the other calls |
| 两段区间、两个目标、其余未确认（F-PRICING-3 `relay-pool-alias`） | `≈$0.03` | 2 次按 gpt-5.4 计价 / 依据：厂商确认 2026年12月28日–2027年1月2日 官方 API key 路由的实际模型 / 1 次按 gpt-5.6-luna 计价 / 依据：厂商确认 1月2日–1月8日 官方 API key、个人订阅路由的实际模型 / 其余调用的实际模型没有来源确认 | 2 calls priced as gpt-5.4 / Basis: vendor-confirmed model on the official API key route, Dec 28, 2026 – Jan 2, 2027 / 1 call priced as gpt-5.6-luna / Basis: vendor-confirmed model on the official API key, personal subscription routes, Jan 2 – Jan 8 / No source confirms the model for the other calls |
| 全部经映射计价，区间跨年（F-PRICING-3 `steady-alias`） | `$0.03` | 2 次按 gpt-5.4 计价 / 依据：厂商确认 2026年12月1日–2027年1月31日 官方 API key 路由的实际模型 | 2 calls priced as gpt-5.4 / Basis: vendor-confirmed model on the official API key route, Dec 1, 2026 – Jan 31, 2027 |
| 已证身份但缺费率（F-PRICING-1 单元级补充） | `—` | 1 次确认为 fixture-unlisted-model，目录中没有它的价格 / 依据：厂商确认 8月12日–8月18日 官方 API key 路由的实际模型 | 1 call confirmed as fixture-unlisted-model, which has no catalog price / Basis: vendor-confirmed model on the official API key route, Aug 12 – Aug 18 |
| 单笔响应事实，目标缺价（单元级补充） | `—` | 1 次确认为 fixture-unlisted-model，目录中没有它的价格 / 依据：响应自身记录的实际模型，只作用于这些响应 | 1 call confirmed as fixture-unlisted-model, which has no catalog price / Basis: the model each response reported, for those responses only |
| 同一天相接两段、组内部分缺价、其余未确认（A3-SPLIT `split-alias`） | `≈$0.02` | 1 次按 gpt-5.4 计价 / 依据：厂商确认 1月2日 官方 API key 路由的实际模型 / 2 次确认为 fixture-late-model：1 次已计价，1 次目录中没有它的价格 / 依据：厂商确认 1月2日–1月8日 官方 API key 路由的实际模型 / 其余调用的实际模型没有来源确认 | 1 call priced as gpt-5.4 / Basis: vendor-confirmed model on the official API key route, Jan 2 / 2 calls confirmed as fixture-late-model: 1 priced, 1 without a catalog price / Basis: vendor-confirmed model on the official API key route, Jan 2 – Jan 8 / No source confirms the model for the other calls |
| 全部未确认（生产 `codex-auto-review`） | `—` | 实际模型没有来源确认，这些调用没有计价 | No source confirms the model; these calls are unpriced |
| 实验 ID | `—` | 实验模型，厂商未公布价格 | Experimental model, no published price |
| 身份表与目录都不认得（F-PRICING-3 `fixture-mystery-model`，与现有未知模型相同） | `—` | 没有这个模型的价格 | No price for this model |

上表省略每格开头的金额行。悬停文案由 `prototype/src/pricingBasis.js` 的 `mappingHoverLines` 生成，
`src/pricingBasis.test.js` 断言单次调用的英文、跨年日期、多渠道、组次序、部分计价的组头与单笔响应事实的依据句；
「其余调用」原因由同一文件的 `hoverReasonCodes` 从 `unmapped_reasons` 得出。`src/pricingCli.test.js` 断言 A3-SPLIT 的
悬停组次序与计数与 CLI、Widget 相同。

- 适用渠道写区间登记的范围；端点未证或凭据不在范围内的调用不按映射计价，落在「其余调用」里。
- 计价覆盖卡：未计价标识的卡片照旧只列名字，不加原因，因为原因已经在按模型的悬停里写明。
  覆盖百分比按调用计算，已映射且有价的调用计入「有价」。部分映射的标签与目标缺价的标签都在未计价名单里。
- 未计价标识的名字沿用主线 `782fbcbd` 的 `UnpricedIdentifierName.shown`（菜单栏在 `MenuBarPanelViews.swift:379` 调用），本专题
  不改：没有模型部分的标识（客户端没有写模型名）不显示空名，空串写「客户端未记录模型的用量」/「Usage without a model name」，
  以 `/` 结尾的写成客户端前缀加这句，例如 `antigravity/客户端未记录模型的用量`（architecture.md §A3「兼容性」）。

主金额 `≈` 旁的说明（`hint=money`）按原因码汇总，新增两条原因短语：

| 原因码 | 中文 | English |
| --- | --- | --- |
| `model_mapping_unproven` | 实际模型未经确认 | Model not confirmed |
| `model_experimental` | 实验模型 | Experimental model |

`model_unresolved` 沿用「没有价格的模型」/「Model without a price」，只说没有价格，不说模型是否已确认。

### 标本（成员 A）

原型位置：`npm run build:single` 后打开 `preview.html`，入口是菜单栏条件总览；
图片由 `node tools/menubar-specimens.mjs` 生成，放在 `prototype/specimens/v080-menubar/<id>.png`。

| 条件 id | 证明什么 |
| --- | --- |
| `attribution-models-mapped` | F-PRICING-1：合成标签行显示 `≈$0.03`；`codex-auto-review` 行显示 `—`；两者都在未计价名单里 |
| `attribution-models-unproven` | 只有生产条目时，`codex-auto-review` 行显示 `—` 并进入未计价名单 |
| `attribution-models-mapped-multi` | F-PRICING-3 展开全部行：部分映射 `≈`、全部经映射 `$`、两个未计价标签 `—` |
| `attribution-hover-mapped` | 中文悬停：映射次数、目标模型、依据日期与适用渠道、「其余调用」原因 |
| `attribution-hover-unproven` | 中文悬停：没有「其余」二字的原因句 |
| `attribution-hover-mapped-en` | 英文、280 宽下的折行 |
| `attribution-hover-mapped-multi-en` | 英文、280 宽：两段映射按起点排列、「1 call」、跨年日期、两个渠道的固定次序 |
| `attribution-hover-mapped-full` | 中文：全部经映射计价的标签没有原因行，跨年区间两端写年份 |
| `attribution-hover-mapped-no-rate` | 中文：身份已证实但目标没有价格，不重复「没有这个模型的价格」 |
| `attribution-hover-unknown-label` | 中文：身份表与目录都不认得的标签只写「没有这个模型的价格」 |
| `attribution-hover-mapped-split` | 中文 A3-SPLIT：同一天两段按真实起点排列（gpt-5.4 在前）；第二组组头写「2 次确认为 fixture-late-model：1 次已计价，1 次目录中没有它的价格」；「其余调用」原因只来自没经映射的那 1 次 |
| `attribution-hover-mapped-split-en` | 英文、280 宽下同一悬停的折行 |
| `attribution-hover-mapped-response-fact` | 中文：单笔响应事实组写已证目标与缺价，依据句是「响应自身记录的实际模型」，不写日期与渠道 |

![部分映射的悬停说明](../../../../../prototype/specimens/v080-menubar/attribution-hover-mapped.png)

![两段映射的英文悬停](../../../../../prototype/specimens/v080-menubar/attribution-hover-mapped-multi-en.png)

![目标缺价的悬停说明](../../../../../prototype/specimens/v080-menubar/attribution-hover-mapped-no-rate.png)

![同一天两段、组内部分缺价的悬停说明](../../../../../prototype/specimens/v080-menubar/attribution-hover-mapped-split.png)

### 数据需求（成员 A）

| 元素 | 字段 | 现状 |
| --- | --- | --- |
| 原因行 | `PricingRow.unpriced_reasons`，可出现新原因码 | 字段已有（`internal/usage/presentation_pricing.go`），只需新增取值，并在 Swift 中加文案 |
| 映射组 | 每个模型行的 `mappings[]`（映射组次序）：`evidence_class`、`resolved_model`、`rule_id`、`effective_from`、`scope`（`endpoint`、`include_channels`）、`calls`、`priced_calls`、`rate_missing_calls`，另加显示用的 `from_date`、`until_date`（单笔响应事实组为 null） | 新增，见 architecture.md §A3 |
| 「其余调用」 | 每个模型行的 `unmapped_unpriced_calls`、`unmapped_reasons` | 新增，见 architecture.md §A3 |
| 主金额原因 | 时段 `pricing.reasons` 中的新原因码 | 字段已有 |

## 成员 B：健康页「价目表时效」（用户决定 B1）

### 规则

健康页的「价目表时效」一行由三类输入决定，判定与文案只有一份来源：原型 `prototype/src/priceFreshnessHealth.js`
（`judgePriceFreshness`、`priceFreshnessCopy`），实现对应 architecture.md §B4。

1. **时效决定状态：** `stale`、`unknown` 为警告，页脚健康图标点小点；`current`、`unverified` 为正常。所有状态都**不出横条**：
   处理动作只能在终端完成，而且价目表过期不妨碍查看数据。
2. **依据性质决定天数措辞：**
   - 确切依据：「最近一次在线确认是 N 天前」；1 天写「1 天前」/「1 day ago」；不满 1 天写「在 24 小时内做过在线确认」/
     「confirmed online within the last 24 hours」。
   - 下限依据：「没有在线确认记录（来自文件导入，或是 AgentDeck 开始记录确认之前的数据），至少已有 N 天」，不说成从未在线更新；
     不满 1 天写「在本机出现不到 1 天」/「first seen here less than a day ago」，英文 1 天写「at least 1 day old」。
3. **最近一次更新失败单独成段：** 时效一段、失败一段，失败不改变状态。何时写失败段：
   - 依据时刻可用时：失败晚于依据时刻，或失败记录没有可用时刻（无法证明已被之后的确认取代），原因为 `price_update_failed`；
     早于依据时刻的失败已被之后的确认取代，不再提示；
   - 依据时刻缺失或晚于本机时：没有可比的依据，只要最近一次尝试是失败就写失败段；原因仍是时刻异常的原因码，状态仍为警告，不显示天数。
4. **失败时刻的写法：** 原生按本机当前时区显示，并写时区缩写（例如「1月7日 19:30 GMT+8」）；原型与夹具固定 UTC，所以标本写「UTC」。
   与当前时刻不在同一年时写出年份（「2026年12月31日 23:30 UTC」）。失败记录没有可用时刻时写「记录里没有失败时刻」，不编造时刻。
5. **时刻异常：** 代码 `price_catalog_age_unknown`，原因 `price_catalog_time_missing` 或 `price_catalog_time_in_future`。
   晚于本机的时刻按依据性质点名：最近一次在线确认的时刻，或这份价目表在本机首次出现的时刻。
6. **下一步说清会清除什么：** 警告行写「成功后此项恢复正常」；时效正常、只有失败段的行本来就是正常，写「成功后不再显示这条失败说明」。
   时刻晚于本机时先请用户核对系统时间。
7. 凡是展开的行都写只读说明「只有运行这条命令时才联网；健康检查和菜单栏只读本地记录」，并有命令 `agentdeck price update`
   和「复制更新命令」按钮。按钮只复制命令，不在应用里执行任何东西。
8. 没有目录时这一行不出现，由现有「价目表」检查报告 `price_catalog_missing`，避免重复报警。
9. **恢复与读取：**
   - 用户在终端成功运行 `agentdeck price update`（包括下载到相同内容）后，下一次桌面快照构建时这一行恢复「正常」，小点随之消失。
   - 已发布快照的这一行随带依据时刻、依据性质和最近一次尝试。同一当地日内读取时，用同一判定、只凭行内信息和当前时刻重算，
     与同一时刻重建的结果（状态、代码、原因、天数、文案）完全相同；缺少依据时刻的行读取时保持不变。这个行级重判只看时间、
     不读数据库；读取命令照常读本地 revision，发布后记录有变化、且规则 10 列出的其余前提都成立时，按变化后的记录重新判定这一行。
     全程不联网。
   - 跨当地日时，前一日的已发布快照不复用：读取改走当日引导构建（不带健康行），正常刷新后这一行与同一时刻重建相同。
10. **目录损坏时（用户决定 2026-12-08：「沿用现有桌面恢复」）：** 两个时刻缺失场景只在当前目录自身的时刻损坏时出现
    （requirements.md R9），这时计价报错，健康页能看到这一行的只有下面第一种状态（architecture.md §B4「目录损坏时的桌面」）：
    - 已有同一当地日的发布：应用启动时恢复读取它，金额是上次的，快照标记过期；健康页各行来自那份发布。这一行只在四项前提同时
      成立时按变化后的记录重新判定为时刻缺失（有失败时另起一段）：发布后本地记录有变化（`UsageRevision` 不同）；发布中的健康
      部分可用；发布已有这一行；时效事实读取成功，且当前目录存在、可以辨认（architecture.md §B4「从提交到桌面可见」第 2 步）。
      前提不全时保留发布时的这一行，发布里没有这一行就不新增。
    - 随后的刷新因计价错误没有新发布，发布不变，之后再刷新仍是这样。提示条「刷新失败 · 正在显示上次数据」只在主面板显示；
      健康页没有提示条，只有两页共用的页头，页头照现有逻辑显示刷新失败与「重试」。
    - 没有可用发布：按现有冷启动错误处理，显示「首次刷新失败 · 还没有可显示的数据」，不承诺显示这一行；`doctor` 照常给出。
    - 同内容的成功更新写入在线确认，但不修复已损坏的目录，计价仍报错、刷新仍失败。运行中的应用不重新读取，手动刷新后健康页
      不变；退出并重新启动宿主后，启动时的恢复读取才把这一行显示为正常。金额与提示条不变。失败的更新同样只写记录，运行中的
      应用也不因它重新判定这一行。

检查行名称为「价目表时效」/「Price catalog age」，位置跟在现有「价目表」检查之后，顺序与 `doctor` 相同。

### 各场景的状态与文案

时钟 `2027-01-07T12:00:00Z`（F-PRICING-2）。跨阈值一行是 `2027-01-10T12:00:00Z` 时的结果：另一当地日发布的快照此时已失效，
原生经当日引导构建与正常刷新得到这一行，与同一时刻重建相同；原型断言的是行级样本，即同一行内数据在该时刻重判得到同一结果
（`src/priceFreshnessHealth.test.js`）。下表由原型生成，文案逐字符一致；
四段依次为时效、**失败**（只在需要时出现）、下一步与只读说明，用「/」分隔。

| 条件 id | 状态 | 代码 | 原因 | 天数 | 中文 | English |
| --- | --- | --- | --- | --- | --- | --- |
| `health-price-stale` | 警告，点小点 | `price_catalog_stale` | `price_catalog_stale` | 37 | 价目表最近一次在线确认是 37 天前，已超过 30 天。 / 在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后此项恢复正常。 / 只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。 | The price catalog was last confirmed online 37 days ago, which is over 30 days. / Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this check clears after it succeeds. / Only that command contacts the network; health checks and the menu bar read local records only. |
| `health-price-stale-failed` | 警告，点小点 | `price_catalog_stale` | `price_update_failed` | 37 | 价目表最近一次在线确认是 37 天前，已超过 30 天。 / **最近一次更新于 1月7日 11:30 UTC 失败，现有价目表没有改动。** / 在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后此项恢复正常。 / 只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。 | The price catalog was last confirmed online 37 days ago, which is over 30 days. / **The last update failed on Jan 7, 11:30 UTC; the current catalog is unchanged.** / Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this check clears after it succeeds. / Only that command contacts the network; health checks and the menu bar read local records only. |
| `health-price-stale-unconfirmed` | 警告，点小点 | `price_catalog_stale` | `price_catalog_unconfirmed` | 48 | 这份价目表没有在线确认记录（来自文件导入，或是 AgentDeck 开始记录确认之前的数据），至少已有 48 天，已超过 30 天。 / 在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后此项恢复正常。 / 只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。 | This catalog has no online confirmation on record (a file import, or data from before AgentDeck kept confirmations) and is at least 48 days old, which is over 30 days. / Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this check clears after it succeeds. / Only that command contacts the network; health checks and the menu bar read local records only. |
| `health-price-stale-crossed` | 警告，点小点 | `price_catalog_stale` | `price_update_failed` | 31 | 价目表最近一次在线确认是 31 天前，已超过 30 天。 / **最近一次更新于 1月6日 09:00 UTC 失败，现有价目表没有改动。** / 在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后此项恢复正常。 / 只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。 | The price catalog was last confirmed online 31 days ago, which is over 30 days. / **The last update failed on Jan 6, 09:00 UTC; the current catalog is unchanged.** / Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this check clears after it succeeds. / Only that command contacts the network; health checks and the menu bar read local records only. |
| `health-price-current-failed` | 正常，不点小点 | — | `price_update_failed` | 18 | 价目表最近一次在线确认是 18 天前，仍在 30 天内。 / **最近一次更新于 1月7日 11:30 UTC 失败，现有价目表没有改动。** / 在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后不再显示这条失败说明。 / 只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。 | The price catalog was last confirmed online 18 days ago, still within 30 days. / **The last update failed on Jan 7, 11:30 UTC; the current catalog is unchanged.** / Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this failure note goes away after it succeeds. / Only that command contacts the network; health checks and the menu bar read local records only. |
| `health-price-unverified-failed` | 正常，不点小点 | — | `price_update_failed` | 2 | 这份价目表没有在线确认记录（来自文件导入，或是 AgentDeck 开始记录确认之前的数据），至少已有 2 天，仍在 30 天内。 / **最近一次更新于 1月7日 11:30 UTC 失败，现有价目表没有改动。** / 在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后不再显示这条失败说明。 / 只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。 | This catalog has no online confirmation on record (a file import, or data from before AgentDeck kept confirmations) and is at least 2 days old, still within 30 days. / **The last update failed on Jan 7, 11:30 UTC; the current catalog is unchanged.** / Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this failure note goes away after it succeeds. / Only that command contacts the network; health checks and the menu bar read local records only. |
| `health-price-time-missing` | 警告，点小点 | `price_catalog_age_unknown` | `price_catalog_time_missing` | — | 价目表缺少可用的时刻记录，无法计算时效。 / 在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后此项恢复正常。 / 只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。 | The price catalog has no usable recorded time, so its age cannot be computed. / Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this check clears after it succeeds. / Only that command contacts the network; health checks and the menu bar read local records only. |
| `health-price-time-future` | 警告，点小点 | `price_catalog_age_unknown` | `price_catalog_time_in_future` | — | 价目表最近一次在线确认的时刻晚于本机当前时间，无法计算时效。 / 先核对系统时间，再在终端运行 agentdeck price update 重新确认；成功后此项恢复正常。 / 只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。 | The price catalog's last online confirmation is later than this Mac's clock, so its age cannot be computed. / Check the system clock, then run agentdeck price update in a terminal to confirm the catalog again; this check clears after it succeeds. / Only that command contacts the network; health checks and the menu bar read local records only. |
| `health-price-current` | 正常，不点小点 | — | — | 0 | 正常（不展开） | OK (not expanded) |
| `health-price-time-missing-failed` | 警告，点小点 | `price_catalog_age_unknown` | `price_catalog_time_missing` | — | 价目表缺少可用的时刻记录，无法计算时效。 / **最近一次更新于 2026年12月31日 23:30 UTC 失败，现有价目表没有改动。** / 在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后此项恢复正常。 / 只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。 | The price catalog has no usable recorded time, so its age cannot be computed. / **The last update failed on Dec 31, 2026, 23:30 UTC; the current catalog is unchanged.** / Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this check clears after it succeeds. / Only that command contacts the network; health checks and the menu bar read local records only. |
| `health-price-time-future-failed` | 警告，点小点 | `price_catalog_age_unknown` | `price_catalog_time_in_future` | — | 这份价目表在本机首次出现的时刻晚于本机当前时间，无法计算时效。 / **最近一次更新于 1月7日 11:30 UTC 失败，现有价目表没有改动。** / 先核对系统时间，再在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后此项恢复正常。 / 只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。 | The time this catalog was first seen on this Mac is later than this Mac's clock, so its age cannot be computed. / **The last update failed on Jan 7, 11:30 UTC; the current catalog is unchanged.** / Check the system clock, then run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this check clears after it succeeds. / Only that command contacts the network; health checks and the menu bar read local records only. |
| `health-price-failed-no-time` | 正常，不点小点 | — | `price_update_failed` | 0 | 价目表在 24 小时内做过在线确认，仍在 30 天内。 / **最近一次更新失败，记录里没有失败时刻；现有价目表没有改动。** / 在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后不再显示这条失败说明。 / 只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。 | The price catalog was confirmed online within the last 24 hours, still within 30 days. / **The last update failed, and the record has no time for it; the current catalog is unchanged.** / Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this failure note goes away after it succeeds. / Only that command contacts the network; health checks and the menu bar read local records only. |
| `health-price-one-day-en` | 正常，不点小点 | — | `price_update_failed` | 1 | 价目表最近一次在线确认是 1 天前，仍在 30 天内。 / **最近一次更新于 1月7日 11:30 UTC 失败，现有价目表没有改动。** / 在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后不再显示这条失败说明。 / 只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。 | The price catalog was last confirmed online 1 day ago, still within 30 days. / **The last update failed on Jan 7, 11:30 UTC; the current catalog is unchanged.** / Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this failure note goes away after it succeeds. / Only that command contacts the network; health checks and the menu bar read local records only. |

`health-price-one-day-en` 的标本是英文；其余健康页标本是中文。按钮文案：「复制更新命令」/「Copy update command」。

`health-price-time-missing` 与 `health-price-time-missing-failed` 的文案与状态如上表；它们在原生中只出现于规则 10 的第一种状态，
所以这两张标本同时呈现那种外围状态：页头为刷新失败（「18分钟前」与「重试」），主金额是上次的数据。

### 标本（成员 B）

`notice-price-stale` 证明主面板在过期时只点小点、不出横条；上表每个条件 id 各有一张健康页标本；
`health-price-stale-en-280` 证明英文在 280 宽下的折行。

![价目表过期且上次更新失败的健康页](../../../../../prototype/specimens/v080-menubar/health-price-stale-failed.png)

![未过期但上次更新失败的健康页](../../../../../prototype/specimens/v080-menubar/health-price-current-failed.png)

![时刻缺失且上次更新失败的健康页（原型参照：已有发布被恢复，随后刷新失败）](../../../../../prototype/specimens/v080-menubar/health-price-time-missing-failed.png)

两张时刻缺失标本是原型参照，不是原生截图：条件带 `refresh: "failed"`，用原型已有的刷新失败呈现表示规则 10 的第一种状态；
主金额与其余检查行取原型基线数据。原生的真实截图在任务 #8 的原生验收中取得。

原型的 `health-recovery-probe`（`preview.html?healthProbe=1`，菜单栏面与 `&surface=cli`）逐状态核对：

- 选中同一共享状态；
- 不出横条；
- 健康行保留精确的 `code`；
- 只给可复制的安全动作，复制有反馈；
- 可以返回主面板；
- CLI 面的检查行与 `doctor` 标本逐字符一致。

### 数据需求（成员 B）

| 元素 | 字段 | 现状 |
| --- | --- | --- |
| 检查行 | `HealthCheck`：`name=price_freshness`、`status`、`code`、`count`、`resource=price_catalog`、`reason`、`action_kind=update_prices`、`recovery_command` | 结构已有，取值新增，需要进入健康词表与 Swift 白名单，见 architecture.md §B4 |
| 读取时重判与失败段 | 同一行的 `basis_at`、`age_basis`、`last_update_outcome`、`last_update_at`（可选；失败记录没有可用时刻时省略） | 新增可选字段，见 architecture.md §B4 |
| 检查名与文案 | `DesktopCopy.healthCheckNameKeys` 与按规则拼接的时效、失败、下一步、只读说明，中英文 | 新增 |
| 复制按钮 | `action_kind=update_prices` 时的按钮文案 | 新增；旧版应用读到未知的 `action_kind` 时只禁用动作，状态照常显示 |

## 状态覆盖

成员 A：部分映射、两段区间与两个目标、全部经映射、全部未确认、已证身份但缺费率、单笔响应事实缺价、同一天相接两段与组内部分缺价、
身份表与目录都不认得、实验 ID、主金额原因汇总；另外覆盖 420 与 280 宽、中英文和深浅色（沿用 `looks` 条件）。实验 ID 只有文案，没有单独标本。

成员 B：上表十三个场景（含时刻异常与失败并存、失败没有时刻、0 天与 1 天、跨年失败时刻）、主面板只点小点，以及英文窄宽。

## 验收

- 成员 A：在原生隔离宿主（architecture.md C 节的 Widget 验收宿主，它同时运行菜单栏）上分别加载只含
  F-PRICING-1（时钟 2026-08-18T12:00:00Z，今日、7 天、30 天结果相同）与只含 F-PRICING-3（时钟 2027-01-02T12:00:00Z）的
  夹具，检查按模型各行、悬停的映射组（次数、目标、日期、渠道、次序、上限）与原因、计价覆盖与未计价名单，覆盖中英文、深浅色和
  280 宽。宿主经限定夹具的验收时钟（architecture.md §C2「时钟」）在夹具时刻渲染，不平移数据、不改系统时间，日期与跨年写法
  按夹具原值核对。
- 成员 B：在原生隔离宿主（architecture.md C 节，`run-macos-acceptance-app.sh --test-home`）上用 F-PRICING-2 的记录逐一构建上表场景的快照，核对状态、小点、代码、原因、天数与文案；
  失败时刻在本机时区与 UTC 各核对一次；再在宿主运行时执行一次成功更新与一次失败更新，确认手动刷新后健康页恢复或出现失败段
  （architecture.md §B4「从提交到桌面可见」）；最后按 architecture.md §C2「跨年与跨阈值」核对两个跨阈值用例（验收时钟写明 UTC）：
  跨当地日时旧快照失效，经引导构建与正常刷新等于同一时刻重建；同日读取跨阈值读到同一发布，行内重判等于同一时刻重建。
- 成员 B 的两个时刻缺失场景用真实可达的损坏验收（requirements.md 成员 B 验收第 7 条，任务 #8）：损坏之前先有一次正常发布，
  发布的健康部分可用、已有这一行；写入损坏后再启动宿主。分别核对：
  - 已有发布：v2 读取的发布 ID 与损坏前相同、快照标记过期、主金额与损坏前相同、健康页的这一行为时刻缺失（第二个场景带失败段）；
    主面板的提示条为刷新失败，健康页没有提示条、共用页头为刷新失败；截取真实截图，与上文两张原型参照对照并记录差异；
  - 后续刷新失败：手动刷新后发布 ID、金额、健康页与提示都不变；
  - 同内容成功更新：在「已有发布」的状态下运行一次同内容的成功更新，`doctor` 与 v2 读取的这一行都变为正常，计价仍报错；
    宿主运行中手动刷新仍失败、健康页不变，退出并重新启动宿主后健康页才显示正常；
  - 没有发布：先写入损坏再首次启动，显示「首次刷新失败 · 还没有可显示的数据」，不检查健康页的这一行。
- 标本只证明层级、文案和窄宽折行，不证明原生字体、VoiceOver 读序和真实快照；两张时刻缺失标本另外只是规则 10 外围状态的原型参照。

## 标本校验值

图片位于 `prototype/specimens/v080-menubar/`，由 `node tools/menubar-specimens.mjs` 生成。

| 文件 | SHA-256 |
| --- | --- |
| `attribution-hover-mapped-en.png` | `f1f7259d6226769446585391064eb31ad0a34de1586c64b417d371b0e4ab5fb4` |
| `attribution-hover-mapped-full.png` | `5bbac321cd5de406a440ec09610e63e4ae750d5de38e7ea7b184c0bac29cf29d` |
| `attribution-hover-mapped-multi-en.png` | `59dd88f521b835e1bf5c4370774d4a1e186a890d94ea18cc4dc7a5ad6cc861f4` |
| `attribution-hover-mapped-no-rate.png` | `790c72ce65f4b11ac73feb0d94a742e5b27a307b4a3e710621b0afef607f280c` |
| `attribution-hover-mapped-response-fact.png` | `29ac1171482caf5f2a493286f9cc3cb8d844d0bbde1b5def0c277e26aa22c9fc` |
| `attribution-hover-mapped-split-en.png` | `2ad3e7c69031f13eddfaf5ad33c0d5bc4f9390a2497a5ec21d2c76b5385301a5` |
| `attribution-hover-mapped-split.png` | `dbaa823ee17a69343894b141a0c11662d5f7740a9c975bc117232ab2210d847d` |
| `attribution-hover-mapped.png` | `cf918e09360266febb3dadab4755ddcf225fe0edc0d26abeff2e3720f4f51fca` |
| `attribution-hover-unknown-label.png` | `41a7a42e04a9bf47f82af99157c166f1f92ad7f482b12d9a6c1bfdcea5c21354` |
| `attribution-hover-unproven.png` | `3c0ddd278358ded2eb0d51504db4e52037d8187e99fa1813bdf6ed715d4e4a8e` |
| `attribution-models-mapped-multi.png` | `a044bf9a23d38a48c98f707a301060e3bb696aa90bc267141c66d3e86c43e257` |
| `attribution-models-mapped.png` | `d4b0bf7acd85fd65567944a09ecb7d2016ad1de85abbec26bc8da389eaee7c1f` |
| `attribution-models-unproven.png` | `6f2645e870aac0eefdfc7bd6c7a9450e5f0265cad835c632294825004cdb97c9` |
| `health-price-current-failed.png` | `b2b36bb6c4ae38967eada5f41788990fce95b6fd2d1fea38dc4c14e825da8712` |
| `health-price-current.png` | `bf2dbd4551f22c50a15cc118009d643f52b09c6be731afcd93072ffb05a27721` |
| `health-price-failed-no-time.png` | `cf079009d796eebc993f1322ccb2966ac28ebc1320f0f7dc82f841c07674d2fd` |
| `health-price-one-day-en.png` | `d2bd0dd081f5d9f374f635077f360427971322e2a5161d74107cdaa31d18a31d` |
| `health-price-stale-crossed.png` | `3ca19bf82ac5559f4489c077efd9b5a087990dbe79557a5618b95959e41f3dca` |
| `health-price-stale-en-280.png` | `8f1b6efa87b1911e3e84db60c8baa1f38ae14df5057b8b2ca907c2097357a7d9` |
| `health-price-stale-failed.png` | `43cc4d3b970ecae135a16706a5206ff3e0253e07991d5afbfe805b1eab0f34cd` |
| `health-price-stale-unconfirmed.png` | `1a8c994b7367973faa81b0df1bb3617f4acfd3e74f225a416b43209b2dc8d987` |
| `health-price-stale.png` | `5b96d564e61f705394624fa979ac069bc4c2a734bfcc91d57b1029e2ab206dce` |
| `health-price-time-future-failed.png` | `e5b7cee0abeafd9d6aa61ba4c14fedebe176a5f6d672b71ec8d9519f96d5ca73` |
| `health-price-time-future.png` | `924e630bde744c5cbc5e509429a6711f123b8091ecbea1b295c91855d97ebc50` |
| `health-price-time-missing-failed.png` | `372994c2bfeaf8b23b69e1ea867d896135999d6933b42e0ff4f4833f72eed04a` |
| `health-price-time-missing.png` | `f8b4ea33096b97f4a659baa5d1d76ee36d1375061648e2a71deb77a7f900a84a` |
| `health-price-unverified-failed.png` | `c17d9114f166c0dca946f4f9d60f27ffd4cb1740615a0c081aa74f97d04b2470` |
| `notice-price-stale.png` | `932254ce435a02e9622547b43b7956b8628d2f15ebff59399f97f89b75caa6ff` |

原型源文件的改动与边界见 architecture.md「共享原型入口」。

健康页外框（用户 2026-12-13 裁定）：

- 检查行与折叠行的外观以原型 `HealthDetail` 为准（用户 2026-12-14 裁定「原生全部改成原型的样子」）：状态字按
  `tone-text-*` 取色（正常绿、警告橙、失败红），行首没有图标，带说明的行在状态字右侧没有展开箭头（整行仍是原生
  折叠控件）；行间以 1 pt `--line-soft` 分隔；名称 12 pt medium、状态字 12 pt semibold、说明 11 pt `--dim` 且缩进
  12 pt；「返回」为强调蓝 `--info`；页脚说明 11 pt `--dim`；折叠行是 `--muted` 文字加箭头，上方有分隔线。图标去掉后，
  状态文字仍在每一行的辅助功能标签里。英文计数文案在数量为 1 时用单数（`1 check passed`、`1 call`），中文不变。
- 原生展开行的 32 pt 标题区在分隔线下方垂直居中，第一段说明紧接标题区。原型补齐检查名旁的数量角标和说明首行的原因标签，文字与原生一致。时效天数、数据库版本和 Hook 丢弃数在说明中显示一次。
- 正常检查收进一行「N 项检查正常」/「N checks passed」，默认收起。规则与 `docs/specs/cli-design.md`
  「Health lists issues first and folds passed checks behind one "N checks passed" row」及原生一致：未通过的检查在前；
  价目表时效带失败段时即使正常也留在外面；价格目录与价目表时效相邻。原型 `HealthDetail` 已按此改写，上列健康页标本随之重出。
- 标题前的警告图标只在有检查未通过时显示（用户 2026-12-14 裁定）。检查行按与页脚小点相同的规则判定，正在进行的
  扫描两处都不算。快照备注显示本地化说明并点亮页脚小点。标题图标仍由检查行状态决定。例如 `health-price-current` 与「正常但最近一次更新
  失败」的几张标本没有图标。
- 命令行只放可原样运行的命令（`docs/specs/cli-design.md`「Doctor」）。doctor 给不出命令的检查行只显示按 `code` 本地化的
  说明文字，没有等宽命令，也没有复制按钮。
- 页头从不截断数据龄。420 宽下应用名与完整数据龄放不下时（英文、刷新失败且数据龄为「Last updated N days ago」），
  隐藏名称、保留图标（用户 2026-12-14 裁定），该图标在辅助功能树中以应用名命名。
- 原生健康页与原型一致的另外几处：检查行放在一张卡片里；复制按钮带 1 pt 边框和抬升底色（没有分类动作的
  恢复命令行同样如此），命令与按钮并排时共一条中线；页脚为「这些检查来自 agentdeck doctor，可在终端运行以查看
  修复建议。」/「These checks come from agentdeck doctor; run it in a terminal for the recovery steps.」
- 折叠区与可展开的检查行都是原生 `DisclosureGroup(isExpanded:)`，外观由 `HealthDisclosureStyle` 提供（整行为一个 plain 按钮、
  只有折叠行画行尾 chevron、展开内容在下方），外观见上。辅助功能树因此是每处一个带 `AXPress` 的 `AXDisclosureTriangle`：
  `AXValue` 为 0/1，按压后展开内容随之出现与消失；行级标签仍是 `accessibilityText(expanded:)`（名称、状态，展开时再加原因、
  说明、影响）；展开区里的复制按钮是它自己的 `AXButton`。不要把 `DisclosureGroup` 放进 `.accessibilityRepresentation`
  （会得到一个匿名 `AXGroup` 加一个没有 `AXPress` 的三角，VoiceOver 无法展开），也不要只给它补 `.accessibilityAction`
  （三角本身仍然没有 `AXPress`）。`HealthDisclosureAccessibilityTests` 读取真实的辅助功能树来保护这一点；它不替代用 VoiceOver 的实机验收。
