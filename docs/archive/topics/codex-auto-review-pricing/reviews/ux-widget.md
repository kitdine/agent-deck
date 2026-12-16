---
status: historical
retired: 2026-12-16
topic: codex-auto-review-pricing
subject: ux/widget.md
---

# widget 框架评审

## Round 1 — 2026-12-08

### 📋 独立框架评审

📊 综合评分 7.2/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

独立审查看到了大号混合映射及同一标签未计价原因、中号覆盖和无映射场景。当前标本没有完整约定全部映射以及同一标签多个目标的情形。

### 待修复事项

- **CARP-WG-R1-F1 · P2 · open**（独立报告 WG-F1）。大号依据便签由不完整标记控制。全部经映射且价格完整时会丢失依据；只移除开关又会误报金额不完整。设计中补完整计价分支、信息底色和依据，中号省略无意义的未计价零项，补标本与相应断言。
- **CARP-WG-R1-F2 · P2 · open**（独立报告 WG-F2）。大号映射依据缺少适用渠道，投影字段也没有渠道，和需求三端验收冲突。增加可读的紧凑渠道依据与相应供数，用同标签混合夹具核对英文折行及金额状态。与需求 CARP-R2-F4 一起验收。
- **CARP-WG-R1-F3 · P3 · open**（独立报告 WG-F3）。同一标识映射多个目标时，中号应按唯一标识计数，大号只列一次该标识剩余的未计价调用，各目标行需独立键。修正基线大号仅显示首项的描述，增加可区分多个目标的夹具。

### 证据与边界

Antigravity Gemini 4 Neon high 独立冷评审 `v0100-pricing-ux-framework-01`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 Git blob `d9da28dff833ada8b413d6737c8da95b6d302d80`。以文档 SHA-256 表中列出的标本为范围，按路径排序串联 `路径 空格 Git blob 换行` 的清单 SHA-256 为 `cee4b2e2b357298fb46e2661f19d1476047bdbe7b9e6f0c37db17f78a272074f`。独立审查复用了原型测试并定向运行 Widget 和时效测试，10/10 通过。主控核对标本清单与文件指纹，CEv1 对该候选返回 `missing_work_unit`。本轮为设计框架审查，原生运行和最终架构供数在其对应阶段核验。

## Round 2 — 2026-12-08

### 📋 独立复评

📊 综合评分 8.6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

Antigravity Gemini 4 Neon high，冷上下文请求 `v0100-pricing-ux-rereview-02`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `7d205c34b873b1f3eaf11dc341fc5f5196dd0a7a`。文档所列标本按路径排序的清单 SHA-256 为 `4a5c9c2a886697530973047770e9ddb58bedfbbfb326e6c3f15c5f3d6b98f26b`。

### 发现处置与验收依据

CARP-WG-R1-F1 closed：满覆盖且有映射时保留依据，用信息色且省去不完整说明。CARP-WG-R1-F2 closed：大号每个目标行均可读到适用渠道。CARP-WG-R1-F3 closed：标识去重、多目标行键和本标签其余调用的展示均已修正。

**CARP-WG-R2-F1 · P3 · open**。大号便签的四行预算漏算额外未映射标识所需的“另有”行。复评在 F-PRICING-1 再加一条未知模型的输入中观察到三条内容行、一条“另有”和一条结尾说明，共五行。六种组合可复核。需按所有未显示标识预留“另有”行，保持相关行整组显示或整组折叠。更新 `pricingBasisLines`、文档规则和边界断言，检查内容行、汇总行与说明之和不超过四。原生字体换行后的实际高度另在隔离 WidgetKit 上验收。

复评在同一候选上核对 43 个已声明标本和源文件指纹，四组定向测试 38/38 通过，分别对照 CLI、菜单栏及 Widget 已声明场景和文本。框架证据不涵盖真实系统宿主。主控查询了本候选的独立文档门禁，初次返回 `missing_work_unit`。

## Round 3 — 2026-12-08

### 📋 独立复评

📊 综合评分 8.4/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

Codex gpt-6.2-sol max，冷上下文请求 `v0100-pricing-cli-widget-r3`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `e8eb39dd877513ef30bfa4b67e8bad84db9af84f`。标本按路径和 Git blob 排序汇总，清单 SHA-256 为 `9cfd96e6d6602f5edc454e70f68169f26f8c4ad52ace1726071348c2e7a3a270`。

### 发现处置与验收依据

**CARP-WG-R2-F1 · P3 · open**。之前添加一个未知标识的反例已修复。若可见映射组 calls=2、pricedCalls=1、rateMissingCalls=0，组内已显示 1 missing other prices，随后又把该标识计入“另有”。分别放入 3、2、1 个这类标识，4、3、2 行预算分别产生 5、4、3 行。只汇总可见行尚未解释的标识，保留整组与结尾说明，并对三个预算逐一断言。

**CARP-WG-R3-F1 · P3 · open**。输入空标识时只显示“另有 1 项未计价”，输入 `antigravity/` 时误称模型缺价。两种输入均须保留主线 782fbcbd 的“客户端未记录模型的用量”语义，覆盖实际可见的原型输出。

R1 三项维持 closed。12 项标本指纹全部匹配。已有定向测试与 CLI 共 28/28 通过，独立边界输入复现超预算及空标识回归。中文混合样例三行、英文四行的 PNG 目视可读。CEv1 查询返回 missing_work_unit。原生折行与裁切仍待隔离 WidgetKit 验收。

## Round 4 — 2026-12-08

### 📋 独立复评

📊 综合评分 8.8/10

Verdict: FAIL

Completion gate: FAILED

Antigravity Gemini 4 Neon high，冷上下文请求 `v0100-pricing-surfaces-r4-01`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `3005711b50e10bd6a5656f973ca077a34f41dbb8`。按路径排序并以空格分隔路径与 Git blob 的清单 SHA-256 为 `c55c5015a570b8d90c0fe287e95d0a5f2e57d8ef63cb0df0e8d0aa1a2c3a28f9`。

### 发现处置

CARP-WG-R2-F1 closed。中英文 4、3、2 行预算分别容纳 4、3、2 行。可见映射行已说明某项缺其他组件时，“另有”不重复计数，预算缩小时整组折叠。CARP-WG-R3-F1 closed。空标识与 `antigravity/` 的中英文呈现保留“客户端未记录模型的用量”。R1 的三项关闭结论沿用。条件式人工步骤与当前隔离验收设计一致。

**CARP-WG-R4-F1 · P3 · open**。组件缺价落入 model_unresolved 默认文案。已知模型 gpt-5.4 仅缺 output 时，标识行写成“没有价格的模型”；已映射标签剩余一笔仅缺 cache_write 时，“其余”行也这样写。两处均应复用菜单栏的 partly_unpriced（“部分调用没有价格”／Some calls are unpriced）。保留模型身份未证、实验模型、已知目标缺费率和空标识各自文案。要求中英文各覆盖标识行及“其余”行，更新测试、文档原因表与受影响清单。

### 证据与边界

17 项清单与单文件指纹吻合。复评直接核对新增 4 张与 split 的 2 张 PNG，检查中英排版、空标识和计数。四份局部原型测试共 53 项通过，新增独立探针复现组件文案错误。门槛回退在 Widget 文档中编号为规则 9，架构与原型的旧编号应在相关修订时对齐。CEv1 对当前文档与标本清单返回 FAILED。原生 WidgetKit 的字体、裁切、无供应商分区时的覆盖百分比和 App Group 隔离仍归实施验收。

## Round 5 — 2026-12-08

### 📋 独立复评

📊 综合评分 9.5/10（Widget 框架）

Verdict: PASS

Completion gate: VERIFIED

Antigravity，实际模型 Gemini 4 Neon high。冷上下文请求 `v0100-pricing-widget-r5-01`。HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `c30e38de4d45d195484059fd59f0913f3998d1a2`。17 项文档登记清单按相对路径排序，以空格分隔路径与 Git blob，SHA-256 为 `e756c28c46e98d1a1705df68c94d8de710d4c3713f90f7d210d712be01d60e1f`。

### 发现处置

**CARP-WG-R4-F1 closed**。命名模型标识行和映射组的“其余”行在缺失 output、cache_write、component_unmetered 等组件，或收到未知原因时，均显示“部分调用没有价格”。R4 记录转述的英文不准确。主线 782fbcbd 的 DesktopCopy.moneyPartlyUnpriced 和当前标本原文为 “Some calls have no price”。模型级原因、缺模型名的记录和已确认目标缺费率仍使用各自的表达。R1 至 R3 的关闭项继续有效，本轮无新增发现。

### 证据与交接

独立评审逐项核对 17 个文件、12 张登记图的身份、实际 Swift 中英文词条，目视检查完整、部分、split、空模型图，以另外构造的输入覆盖两类行、两种语言及混合原因。完整变体和不完整变体都遵守 4/3/2 行预算。作者四组定向测试 56 项通过，独立评审再运行同四个测试文件及专门探针，退出 0。原生字体回退、无供应商分区的覆盖百分比、VoiceOver 和系统宿主渲染留给 #5。

CEv1 的框架、标本与 L0 三项已核实，final_alignment 等待已评准的 Widget 投影和 #5 独立宿主／时钟合同。当前 A3 投影、原因和 C2 宿主与此稿一致。损坏目录下 price status 的退出语义属于成员 B，单独改变该语义无需重开 Widget 文案或行数评审。

终版对齐核对。独立架构复核 `v0100-pricing-reachability-r4-01` 确认 #5 的 Widget 隔离宿主和三条时钟命令可由成员 A 独立执行。与 R5 已核对的 A3 映射、原因及布局一起，Widget 设计的 final_alignment 准则已满足，精确候选 CEv1 返回 VERIFIED 4/4。上述 3/4 是该次对齐前的观察。原生字体、VoiceOver、真实宿主及截图仍在 #5 验收。

## Round 6 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.5/10

Verdict: PASS

Completion gate: VERIFIED

终版对齐的影响评估轮。请求 `v0100-pricing-ux-final-alignment-review-02` 的冷上下文评审 Claude Code Claude Sonnet 5.5 在复评 CLI 与菜单栏文档时指出本文第 9 行仍声明框架阶段，记为 **CAP-UXWG-FA-F1 · P2**，并裁定：Round 5 的内容评审与终版对齐核对仍然有效，修复只需核对改动限于阶段声明，不需要重做内容评审。作者 Claude Code Claude Opus 5.5 按请求 `v0100-pricing-ux-widget-stage-01` 修复，文档 blob 由 `c30e38de4d45d195484059fd59f0913f3998d1a2` 变为 `d32d8efa84fb18c0700dba2923d37f674c9e3730`，工作区 HEAD `9daf12e3f8a51608382d2fc150ab67fbccf3dc71`。

- **CAP-UXWG-FA-F1 · P2 · closed**。主控逐行读了相对 HEAD 的差异：front matter 的 `updated` 改为 2026-12-09；开头的阶段声明改为终版阶段并注明已与第 10 轮评审通过的定稿 architecture.md 对齐，措辞与 ux/menubar.md 相同，原句后半部分原样折到下一行；修订记录末尾新增一行。共 3 行删除与新增对应、1 行新增，规则、原因短语表、标本登记与验收条款没有任何改动。

影响评估：改动不触及 Round 5 核对过的任何规则、文案或标本，17 项登记清单与原型不变，Round 5 的框架、标本与终版对齐证据继续适用于新 blob。五项 L0 检查由作者运行，退出 0。本轮没有重新查看 PNG，没有做原生渲染验收；原生字体、VoiceOver、真实宿主及截图仍在任务 #5 验收。此前各轮没有未关闭的发现。

CEv1 对三份 UX 文档的当前内容状态 `75ae7dd5e4e3a4251bec9992e9828de63ccb145815555df321f318f8076c8f1e` 返回 VERIFIED，四项准则全部通过。

## Round 7 — 2026-12-11

Verdict: FAIL

Completion gate: NOT_VERIFIED

Claude Code Opus 5.5 high 独立核对原生文案，基线 `28423cbd`，文档 `1098dbbd26bc48e78338c0654e1b63c00dcdd54c`。IDR-R2-F4 指出的现有呈现段已对齐原生。文档结构、链接与空白检查通过。原有计数、原因短语、行数预算和布局规则未变，仍可复用第 5、6 轮相应结论。

- **F-a · P3 · open**。网页用语的限定还需覆盖改动表、规则 8 和各场景正文，明确原生验收取值。
- **F-b · P3 · open**。标本表的 `Widgets.jsx` 摘要对应冻结版，整合 #135 后当前实现已有变化。应明确清单适用的提交和后续变化。

## Round 8 — 2026-12-11

Verdict: FAIL

Completion gate: NOT_VERIFIED

Claude Code Opus 5.5 high 独立冷复评，基线 `28423cbd`，文档 `6a4e0f6e5ac1845577944b7ba09f157567c362bc`。文档、专题、空白及差异检查通过。

- **F-a · closed**。勘误已覆盖改动表、规则 8、场景正文及表格、标本和截图。原生用语与需求 R4 和固定代码树一致。
- **F-b · closed**。冻结提交 `8f3e9e38` 的 17 个摘要均匹配。按路径排序，每项写入路径、空格、40 位 Git blob 和换行，冻结清单 SHA-256 为 `e756c28c46e98d1a1705df68c94d8de710d4c3713f90f7d210d712be01d60e1f`。在 `28423cbd` 上仅 `Widgets.jsx` 变化，清单 SHA-256 为 `dc1173429b484a3dc73080bf88333717b352799af2e80a501fc1f563623960fd`。未重新渲染图片。
- **N1 · P3 · open**。改动表之后说明原生完整态的段落仍引用网页名称「计价覆盖」。应改用「定价覆盖」。

## Round 9 — 2026-12-11

Verdict: PASS

Completion gate: VERIFIED

Claude Code Opus 5.5 high 独立冷复评。**N1 · closed**。原生完整态说明已写成「定价覆盖」，与原生文案勘误和需求 R4 一致。基线 `28423cbd`，文件 `64a96962cea28454c6b1a06d6fcca2502c8062b1`。只逆转一个字即可恢复第 8 轮文档。空白检查通过，沿用上轮的结构检查和 17 项冻结标本核对。原生代码和实际系统边距不在本轮范围。

本次按单份 Widget 文档和第 8 轮所列冻结清单核证。CEv1 状态 `5aa445dca22dc0a4ea006422567f261cbb1fe05c43ecb9c49d71aab09555dc13` 的四项准则全部通过。评审误用写入选项处理空输入，主控确认对应 Git 对象为零字节，源文档、HEAD 和暂存区未受影响。
