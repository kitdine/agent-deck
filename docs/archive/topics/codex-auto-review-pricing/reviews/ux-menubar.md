---
status: historical
retired: 2026-12-16
topic: codex-auto-review-pricing
subject: ux/menubar.md
---

# menubar 框架评审

## Round 1 — 2026-12-08

### 📋 独立框架评审

📊 综合评分 8.9/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

独立评审者认可菜单栏框架的布局与交互，核对了 16 张 PNG，过期、更新失败、同内容恢复、时间异常、英文 280pt 布局均有标本。评审者建议框架通过并留三项轻微修订。主控依仓库 review-records.md 的发现关闭规则，将此文档判为需修复后复评，三项均影响本专题的实际输出。

### 待修复事项

- **CARP-MB-R1-F1 · P3 · open**（独立报告 MB-F1）。当前价目表有效且最近更新失败时，绿色正常行展开仍称成功后恢复正常。区分时效和失败提示，补只读说明，修正零天和一天的中英文措辞，更新相应标本。与 CLI-F3 共用数据。
- **CARP-MB-R1-F2 · P3 · open**（独立报告 MB-F2）。失败时刻缺少本地时区约定。补缺失或未来依据与最近更新失败共存时的提示，明确失败记录本身没有时间时的展示。与需求 CARP-R3-F3 一起验收。
- **CARP-MB-R1-F3 · P3 · open**（独立报告 MB-F3）。多区间或多渠道的悬停规则、单次调用英文及跨年日期不足。约定可核对的渠道词表、次序与日期表示，至少覆盖一笔和跨年形态。

### 证据与边界

Antigravity Gemini 4 Neon high 独立冷评审 `v0100-pricing-ux-framework-01`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 Git blob `8a37adb5335a869377498cd4d9caf4d95ac0ff3d`。以文档 SHA-256 表中列出的标本为范围，按路径排序串联 `路径 空格 Git blob 换行` 的清单 SHA-256 为 `554100437e7c3f07259a46a4f1c407c28ce220246b1b2d42a0d0d733fae3e92e`。独立审查复用了原型测试并定向运行 Widget 和时效测试，10/10 通过。主控核对标本清单与文件指纹，CEv1 对该候选返回 `missing_work_unit`。本轮为设计框架审查，原生运行和最终架构供数在其对应阶段核验。

## Round 2 — 2026-12-08

### 📋 独立复评

📊 综合评分 9.4/10

Verdict: PASS

Completion gate: NOT_VERIFIED

Antigravity Gemini 4 Neon high，冷上下文请求 `v0100-pricing-ux-rereview-02`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `26f47e371b32970dc93affdc90a561e938db308d`。文档所列标本按路径排序的清单 SHA-256 为 `35c2558bfcaf7316c84845e554f395a644c8c9fcb5df550fbea60284c0133ece`。

### 发现处置与验收依据

CARP-MB-R1-F1 closed：正常但更新失败时说明下次成功会清除失败提示，保留只读说明和正确的零天、一天措辞。CARP-MB-R1-F2 closed：失败时间、缺失或未来依据与最后一次失败组合均有明确文案。CARP-MB-R1-F3 closed：多区间、渠道、跨年日期、单复数的映射依据已有双语标本。13 个健康场景及四组悬停文本核对无差异，中文和英文 280pt 渲染体现了同一价格和时效依据。

本轮框架无开放发现。凭最终需求和架构核对供数与可见状态后，可以按内容身份复用框架结论。原生菜单栏仍待实际候选验证。

复评在同一候选上核对 43 个已声明标本和源文件指纹，四组定向测试 38/38 通过，分别对照 CLI、菜单栏及 Widget 已声明场景和文本。框架证据不涵盖真实系统宿主。主控查询了本候选的独立文档门禁，初次返回 `missing_work_unit`。

## Round 3 — 2026-12-08

### 📋 独立复评

📊 综合评分 9.5/10

Verdict: PASS

Completion gate: NOT_VERIFIED

Antigravity Gemini 4 Neon high，冷上下文请求 `v0100-pricing-req-menubar-final-01`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `25705be461cecb2460ec0516a68e292abb9a6b0c`。标本按路径和 Git blob 排序汇总，清单 SHA-256 为 `4bdb83aeb9ca21df54d92810e68703f3e5257a1989d1e8389a3be055341da6ad`。

### 发现处置与验收依据

CARP-MB-R1-F1、F2、F3 维持 closed。新增映射按真实区间起点排序，按已计价、目标缺费率及其他缺组件分别计数。未映射调用取本组剩余原因，单笔响应另写其模型依据。健康页合同区分同日重判与跨日当日引导构建后的首次正常刷新。

28 项标本 SHA-256 全部匹配，审图核对新增的中英文混合计价与响应事实三张标本。三份定向原型测试 37/37 通过。结合主线 782fbcbd 保留空模型显示及未知健康动作的解码行为。原生字体、恢复刷新及固定时钟仍归原生验收。

本轮设计 PASS。CEv1 已通过框架、标本与 L0 三项，final_alignment 等待已评架构对映射投影、健康行与刷新路径、验收入口与时钟的确认。架构调整以上任一合同后，复核受影响部分。

## Round 4 — 2026-12-08

### 📋 独立复评

📊 综合评分 9.3/10（设计契约）

Verdict: PASS

Completion gate: NOT_VERIFIED

Antigravity Gemini 4 Neon high，冷上下文请求 `v0100-pricing-user-contract-surfaces-01`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `5188f3f4bd78afd052da89a334d8c7bf05c283a6`。产品基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`。文档所列文件按路径排序的清单 SHA-256 为 `be7116ed0b6fae0b23809c6e965d04699b52a0b74bffb10eb2b09ba9f4407fbd`。

### 发现处置与验收依据

此前 R1 三项及 R3 既有关闭项沿用，本轮没有新发现。规则 10 和两张原型参照覆盖当前目录时刻损坏、以及损坏同时有上次更新失败。已有同日可用发布且 revision 变化时，v2 保留原发布 ID 和上次金额，标记过期；只有旧发布含可用健康部分和对应行时才重投影新时效。运行中的刷新出错会保留此前已装入的快照，下一次新的 v2 读取才能取得后来的确认变化。冷启动没有可用发布时沿用首次刷新失败。

主线 420pt 页头有红色重试图标和文字，280pt 窄宽只留图标。刷新失败提示条位于主面板；切换到健康页后核对时效卡及页头。订阅页签是否出现取决于 subscription.reading；两张参照图内的额度页签、固定旧金额、检查项排列不构成原生预期。#8 要从真实隔离宿主分别核对主面板和健康页并取得截图。#6/#9 还应验证同字节更新写确认时 revision 确有推进，以免沿用同一发布时继续读到旧结果。

28/28 图像与清单匹配。独立复评直接检视两个新图，核对十三个场景的双语文案、Swift 的显示分支及 Go 的 v2 读取/发布路径；四组定向原型测试 58/58 通过。CEv1 已过框架、标本和 L0，final_alignment 待与已评准的投影、恢复和验收入口对齐。

## Round 5 — 2026-12-09

### 📋 独立评审

📊 综合评分 8.4/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-pricing-ux-final-alignment-review-01`，终版对齐评审。Antigravity 在独立冷上下文只读评审，实际模型 Gemini 4 Neon，thought level 为 medium，作者为 Claude Code 的 Claude Opus 5.5。工作区 HEAD `9daf12e3f8a51608382d2fc150ab67fbccf3dc71`，对照定稿架构 `architecture.md` blob `8114fcd0ad04326ca7bbf13c004c56b198d72d17` 与 `requirements.md` blob `60e2c8de0da8bd25eda5912838abeb6bb4fac260`，评审开始与结束时文档 blob 相同。 文档 blob `5188f3f4bd78afd052da89a334d8c7bf05c283a6`，自第 4 轮后没有修订。

### 🔴 待修复发现

- **CAP-UXMB-FA-F1 · P2 · open**。位置：第 9 行。文档仍声明处于框架阶段。关闭条件：改为终版阶段并注明已与定稿架构对齐。
- **CAP-UXMB-FA-F2 · P2 · open**。位置：第 186-192 行、第 274-279 行。与架构 §B4 定稿的「目录损坏时的桌面」有三处脱节。一是重投影的前提：架构要求旧发布含可用的健康部分与 `price_freshness` 行，且事实读取成功、当前目录存在并可辨认，才替换这一行，否则保留旧行、不新增；本文档写成只要有同日发布就重判。二是提示条的归属：架构与任务 #8 写明刷新失败的提示条只在主面板显示，健康页只有共用页头；本文档把页头与提示条并列叙述，没有区分。三是可见时机：架构与任务 #8 规定目录损坏下同内容的成功更新之后，运行中的 App 手动刷新时健康页不变，须退出并重启宿主才显示正常；本文档没有交代。关闭条件：修订规则 10 与验收条款，补全这三点，与架构 §B4 对齐。
- **CAP-UXMB-FA-F3 · P3 · open**。位置：第 53-54 行、第 103-105 行。原型 `prototype/src/pricingBasis.js:89-94` 定义了全部缺价与部分计价的英文悬停组头，含 `missing other price components`，本文档规则正文只有中文模板。架构规定菜单栏的空模型名未计价标识沿用主线的 `UnpricedIdentifierName.shown`，`ux/cli.md` 与 `ux/widget.md` 都写了，本文档没有。关闭条件：补全英文模板并与原型逐字符一致；补一句说明未计价标识沿用主线的显示约定。

### 已核对成立的部分

引用的架构小节都存在且指向正确，`HealthCheck` 与 `PricingRow` 字段名与架构一致。13 个健康场景的中英文文案与原型输出零差异。登记的 28 张 PNG 的 SHA-256 全部吻合。任务矩阵对本文档的引用都指向正确内容。全文没有待定或待确认标记。三项 L0 检查退出 0。没有发现需要反改架构或任务矩阵的根因。没有逐张人工检视 PNG，没有做原生渲染验收。

## Round 6 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.2/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-pricing-ux-final-alignment-review-02`，终版对齐的差异复评。Claude Code 在全新冷上下文只读复评，实际模型 Claude Sonnet 5.5；派发时指定 effort 为 high，评审自报为低档。作者为 Claude Code 的 Claude Opus 5.5。评审与作者同属一个 harness：Antigravity 的周额度当时约剩 24%，按项目规则由不同模型的全新冷会话承担独立评审。工作区 HEAD `9daf12e3f8a51608382d2fc150ab67fbccf3dc71`，对照定稿架构 blob `8114fcd0ad04326ca7bbf13c004c56b198d72d17`，评审开始与结束时文档 blob 相同。 文档 blob `dff8dd72a12b28322917617f6e3a450630a975ae`，上一轮为 `5188f3f4bd78afd052da89a334d8c7bf05c283a6`。

- **CAP-UXMB-FA-F1 · P2 · closed**。第 9 行声明终版阶段并注明已与定稿架构对齐。
- **CAP-UXMB-FA-F2 · P2 · closed**。规则 10 写明重投影的四项前提：`UsageRevision` 不同、健康部分可用、发布已有这一行、时效事实读取成功且当前目录存在并可辨认；评审核对它与架构 §B4 是同一组条件，没有多写或少写。前提不全时保留旧行、不新增。提示条只在主面板，健康页只有共用页头。目录损坏下同内容的成功更新须重启宿主才在 App 可见，失败的更新不触发重判。规则 9 同步指向这四项前提，验收条款与任务 #8 一致。
- **CAP-UXMB-FA-F3 · P3 · closed**。英文三种悬停组头与 `prototype/src/pricingBasis.js` 逐字符一致，含 `missing other price components` 与单数 `1 call`。未计价标识沿用主线 `UnpricedIdentifierName.shown` 的说明与架构一致，评审在基线 `782fbcbd` 上核对了对应符号与中英文案。

本轮差异没有引入新发现，此前各轮没有未关闭的发现。三项 L0 检查退出 0。没有逐张查看 PNG，没有做原生渲染验收。

CEv1 对三份 UX 文档的当前内容状态 `75ae7dd5e4e3a4251bec9992e9828de63ccb145815555df321f318f8076c8f1e` 返回 VERIFIED，四项准则全部通过。
