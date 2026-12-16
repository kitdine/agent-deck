---
status: historical
retired: 2026-12-16
topic: codex-auto-review-pricing
subject: tasks.md
---

# tasks.md 评审记录

## Round 1 — 2026-12-08

### 📋 独立设计评审

📊 综合评分 7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

冷上下文 Codex gpt-6.2-sol max，请求 `v0100-pricing-architecture-tasks-01`。候选 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `634a2a3768d4c09ae66ee696187d286357c8b4a9`，产品基线 `e36484927f09d91987567da8dd989fb3c533852d`。

### 🔴 必须修复

- **`CARP-TASKS-R1-F1` · MAJOR**。`identity-acceptance` 列了三端验收，却没有固定可运行 WidgetKit 的隔离入口。现有菜单栏验收脚本会删除 `.app/Contents/PlugIns`。最小关闭判据是在 #5 分别落定真实 CLI、原生菜单栏和保留已签名 Widget 扩展的隔离宿主，明确夹具如何进入隔离 App Group。WidgetKit 实测覆盖小号、中号、大号、完整且无供应商分区、无映射场景。#5 继续承担隔离历史副本的金额、计价数量和额度资格对照，记录基线、候选、固定时钟与副本身份。 任务 #5 · 菜单栏脚本 · Widget 验收
- **`CARP-TASKS-R1-F2` · MAJOR**。缓存和离线验收的归属不完整。#1 只验证身份表摘要，#4 验证直接投影与旧快照解码，缺少仅改身份表时的实际缓存复用回归。#9 检查下一次构建是否重跑 doctor，仍可绕过普通读取继续返回旧行的问题。#6 又承担全部 B5 只读验收，而报告和健康路径分别由后置的 #7、#9 改动。最小关闭判据是由 #4 验证两类缓存的身份表失效，由 #9 经正常发布和读取入口验证同字节成功与失败记录，由 #6、#7、#9 各自对其新增查看路径断言零 HTTP 调用。#8 在隔离宿主核对健康页恢复。 任务 #1 · 任务 #4 · 任务 #6–#9
- **`CARP-TASKS-R1-F3` · MAJOR**。两个实施链的终点都只落到验收，矩阵没有给 `docs/specs/` 的契约收尾指定责任。项目要求主题在最后任务通过评审并满足证据门禁后，把稳定契约回写 `docs/specs/`。最小关闭判据是在现有九锚点后声明主题收尾负责人、触发条件和目标章节，至少覆盖 `cli-design.md` 的价目表、调用计价和桌面健康契约，以及 `cli-manual.md` 中受影响的用户命令说明。版本合同继续承载成员选择与组装。 任务矩阵 · 主题收尾规则

### 🟡 建议改进

无。

### 🟢 已成立的分解

九个锚点齐全。A 的执行顺序为 `1 → 2 → {3, 4} → 5`，B 为 `6 → {7, 9} → 8`。两个成员可分别实现、验收。它们共同编辑 `PriceStatus` 和 `renderPriceStatus`，合入时需核对 `model_identities` 与 `freshness` 同时保留。任务矩阵已把隔离历史对照放到 A 的验收边界，把健康页原生检查放到 B 的验收边界。 任务矩阵

### 📝 实施与复核边界

三个发现闭合后，再按修订后的架构核对 #2 的路由与诊断一致性、#3–#4 的混合计价供数，以及 #6 的内置同摘要场景。上游需求、最终 UX 的验收场景、隔离宿主或主题收尾归属有变化时，只复核受影响锚点。后续实现按 L2 验证计价、JSON 和快照契约，涉及事务与发布并发时补对应的定点 L3 验证。

专题文档结构检查通过，定点核对了未提交文档的空白和本地引用。主控的精确 CEv1 查询返回 `missing_work_unit`。本次只审设计的供数与可实施性。

## Round 2 — 2026-12-08

### 📋 独立复评

📊 综合评分 8.2/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

冷上下文 Codex gpt-6.2-sol，请求 `v0100-pricing-arch-tasks-rereview-02`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，原件 blob `a140a7be896f12cf5ecac55bb3dcb29cae182e5c`，产品基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`。

### 发现处置

**CARP-TASKS-R1-F1 · MAJOR · open**。#5、#8 已分别指定保留扩展的 Widget 宿主及菜单栏隔离宿主。固定时钟仍需覆盖真实 CLI 与健康重建入口，注册前后校验须区分，两条快照命令须包含 JSON 参数。#5 的历史对账要能辨认所用 2,226 文件隔离副本，核对其来源摘要、基线、候选和计算时钟。

**CARP-TASKS-R1-F2 · MAJOR · open**。#4 已覆盖派生及发布缓存的身份表失效，#6、#7、#9 分别负责对应路径零 HTTP。#9 要从 UpdateModelsDev 的同字节成功和失败一路验证现有快照的普通读取、正常重新发布及恢复。#3 的离线清单还须包含 `session show --tokens` 和 `usage sessions` 的调用页。

CARP-TASKS-R1-F3 closed。已指定主控在最后适用任务复评和证据门禁完成时回写 cli-design.md 与 cli-manual.md。九个实施锚点与两条依赖链继续有效。

### 证据与边界

两份候选及四份冻结参照指纹吻合。专题文档、链接和局部空白检查通过，A3-SPLIT 定向测试 3/3 通过。同日读取保留发布 ID、跨日引导与后续刷新有各自验收。CEv1 查询本轮送审原件返回 missing_work_unit。原生签名／注册、固定时钟与副本对账尚待实施。

## Round 3 — 2026-12-08

### 📋 独立复评

📊 综合评分 8.1/10

Verdict: FAIL

Completion gate: FAILED

Codex gpt-6.2-sol，派发 effort 为 max，冷上下文请求 `v0100-pricing-arch-tasks-r3-01`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，评审文档 blob `e1cc19c2ce82d9a48a8568f584d7a60e3fd831a5`，源码参照 `782fbcbd9f8b0170824b11bbfd270c150539d88a`。

### 发现处置

**CARP-TASKS-R1-F1 · MAJOR · open**。#5、#8 已区分原生宿主、时钟、快照命令和注册前后检查。还需将 #5 的来源集合限定为预检确认的两个 rollout 来源目录，只计算获批的 2,226 个来源文件。按相对路径排序计算文件摘要与清单摘要，运行前后对同一集合复算。已有可信摘要时比对，首次实算记录为本次观察；隔离 HOME 中的数据库、缓存和运行状态排除在外。换时对账须固定同一事件集合、可比的业务量。#5 的验收须能脱离 B 的 #9 独立完成，B 的五条时钟检查归 #8。

CARP-TASKS-R1-F2 closed。#3 已包括调用明细页的零 HTTP 断言，#4 负责两类缓存失效。#6、#7、#9 各自覆盖其入口，#9 从 UpdateModelsDev 经普通读到重新发布与恢复。CARP-TASKS-R1-F3 的规范回写责任沿用 R2 关闭证据。

**CARP-TASKS-R3-F1 · MAJOR · open**。#6 至 #9 把纯年龄证据缺失和费率目录硬损坏合成同一验收要求。按是否能计价拆开，#6 核对 price status 及既有退出语义，#7 核对三个报告及部分金额，#8 核对原生时效行，#9 核对 quick/full 和两类快照的诊断路径。需覆盖有效活动目录与损坏的未选目录并存，防止错误归因。

### 证据与边界

架构和矩阵分别裁决。独立复评以正常入口、UTC 时间和合成 SQL 对照发现问题，预检曾确认 2,226 个来源可读，尚未建立历史内容相等的证据。CEv1 对本候选返回 FAILED。原生签名注册、WidgetKit 排版、菜单栏刷新及真实副本对账在产品任务中执行。

### 2026-12-08 后续定向核对

请求 `v0100-pricing-reachability-r4-01` 在矩阵 `2e4d692ea9d22b1bb696f98a8b215484597365e6` 上确认 **CARP-TASKS-R1-F1 closed**。#5 与 #8 各自拥有隔离宿主与所需时钟，两个已批准来源目录共 2,226 个文件。来源集合的身份由相对路径、来源标识和逐文件摘要固定，有可信参照才比对，只读原件并在每次对账后复算。#5 的逐事件集合比对仍由 CARP-ARCH-R3-F2 承接。

**CARP-TASKS-R3-F1 仍开放**。两类时效用例和硬错误已经分开，需把 #6/#7 的实际错误、#8 原生 App 的 v2 冷启动与已有发布、#9 的 quick/full、v1 与 v2 诊断分别落实。时间字段损坏时保留 price status 现有退出语义，桌面沿用旧快照／冷启动与刷新错误路径，按真实用户在本会话的两项选择执行。B 时钟验收为五组共六条命令，需分别检查两条 wire-version 命令。本节不单独裁决整份新矩阵。

## Round 4 — 2026-12-08

### 📋 独立复评

📊 综合评分 8.2/10

Verdict: FAIL

Completion gate: FAILED

Codex gpt-6.2-sol，派发 effort 为 max，冷上下文请求 `v0100-pricing-user-contract-arch-tasks-01`。HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `945cc715b0e93fb44729db71a34332a801343696`，产品基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`。

### 发现处置

**CARP-TASKS-R3-F1 · MAJOR · open**。#6 增加旧数据库激活时刻的回退和孤立坏目录导致的 priceHistory 独立错误；#7 按各费用报告实际查询断言；#9 分别断言 quick/full、v1、v2 冷启动原错与完整发布包装错误。#8 的 B 独立夹具先经正常扫描生成一笔已知的非零金额，确认发布含可用健康部分和已有时效行，随后损坏目录，分别核对旧金额和重投影结果。写明隔离场景如何稳定提供同字节更新成功及失败；B6 的 v2 组须显式切换到 1 月 8 日的发布/读取时刻，其余检查使用各自规定的 1 月 7 日时钟。

**CARP-ARCH-R3-F2 由 #5 承接，仍开放**。历史导出必须能用两版各自的接口取得分类依据，保护逐响应凭据、实际模型、免费政策、部分已知金额及额度原因。只读事件键摘要可用于对齐，缺键、重复键和集合差异须可检出。同一来源集合、时间窗和基准时钟是两个版本分别可复现的输入。

CARP-TASKS-R1-F1、F2、F3 维持关闭。#5 的 Widget 与历史对账、#8 的菜单栏宿主可独立运行；#7、#9 分别依赖 #6，#8 在二者之后。#1–#4 和 A3 依据仍可复用。

### 证据与边界

两张勾选矩阵的送审状态及受影响正文均已核对。CLI、菜单栏的架构最终对齐仍待确认，Widget 的 4/4 门禁不受本轮发现影响。两份文档的综合检查表完成 58/60。CEv1 对本轮矩阵原件返回 FAILED，真实对账、签名、截图与系统宿主验证仍待实施。

## Round 5 — 2026-12-09

### 📋 独立复评

📊 综合评分 8.6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-pricing-arch-tasks-r5-02`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 xhigh，作者为 Claude Code。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，送审文档 blob `96d91d34b8e764fb8622446e7b87177fafeea270`，对照 `architecture.md` blob `e5a1dc7325d065d262eed2f5b861cb7b7b7e52a6` 与产品代码基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`。

### 逐项处置

- **CARP-TASKS-R3-F1 · closed**。#5 至 #9 的验收分工可独立执行。#5 独立持有 Widget 与菜单栏宿主及 `seed-pricing`，不依赖 #9 与成员 B。#6 分开纯输入样板、确认损坏、目录与模型行及 JSON 损坏、激活时刻回退、孤立目录损坏，并写明至少两行目录。#7 按三个报告的实际查询分别断言。#8 拥有独立宿主、`seed-freshness` 与 `price-update --respond`，分别核验恢复旧金额与取得新健康行，以及冷启动、刷新失败和重启后显示 `ok`。#9 在 Go 层分别断言 quick 与 full `doctor`、v1、v2 已有发布、v2 冷启动原错、完整构建包装错误与 `refresh-indexes`。v2 路径与四项前提与基线的 `internal/desktop/serving_cache.go`、`cmd/agentdeck/desktop.go` 及两份 Swift 文件一致。
- **CARP-ARCH-R3-F2 由 #5 承接的部分 · closed**。公共导出文件与适配、依据列不反推、已知小计比较、拒绝条件、合成对照、同钟与换时比对及 2,226 来源清单复算均已落定。
- 此前已关闭的 CARP-TASKS-R1-F1、F2、F3 维持 closed。

### 🔴 待修复发现

- **CARP-TASKS-R5-F1 · P2 · open**。`tasks.md:338`、`343`、`352-358` 的 #7 要求断言 `usage sessions` JSON 的 `price_catalog`，`tasks.md:124-131` 的 #3 要求 `price list` 输出 JSON `identities`，两者在基线上的 `data` 都是数组，对应 CARP-ARCH-R5-F1。#7 的文件清单也没有 `cmd/agentdeck/usage_family_text.go`，采用信封字段时还缺 `internal/output/output.go`。关闭条件：随架构修订同步 #3 与 #7 的 JSON 断言路径，并补全文件清单。
- **CARP-TASKS-R5-F2 · P2 · open**。`tasks.md:228-233` 的 #5 直接引用 §C3 第 5 步过宽的放行条件，对应 CARP-ARCH-R5-F2。关闭条件：随架构收窄谓词，并在 `TestPricingReconcileExportControls` 的验收条款里补充对越界原因变化的负例拒绝断言。
- **CARP-TASKS-R5-F3 · P3 · open**。四处细节：`tasks.md:325-326` 的 #6 断言目录时刻损坏时两者都报错，需写明至少两行目录；`452-455` 的 #9 第四项前提同 CARP-ARCH-R5-F3；`137` 的 #3 把调用明细写成「`usage sessions` 的调用页」，基线入口是 `session show <id> --tokens` 与交互式 tokens 视图；`344` 的 #7 写三个报告都带 `--no-scan`，基线 `usage sessions` 没有该标志。关闭条件：逐处更正。

### 证据与未审范围

只读核对了任务 #1 至 #9 引用的既有文件路径与测试名。未运行任何测试、脚本或原生构建。矩阵勾选与门禁由主控处理。

### 下一步指令

修复：codex-auto-review-pricing / architecture.md, tasks.md

## Round 6 — 2026-12-09

### 📋 独立复评

📊 综合评分 8.9/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-pricing-arch-tasks-r6-01`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 xhigh，作者为 Claude Code。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，送审文档 blob `a92331dc3a86b3900553d5ab188d0f182eb794cc`，对照 `architecture.md` blob `e17ee5b565637bb5b209794d840a02365ba79eb4`、`ux/cli.md` blob `7549a9519d15792ca0981d954f044212d10ee625` 与产品代码基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`。

### 逐项处置

- **CARP-TASKS-R5-F1 · P2 · closed**。任务 #3（`tasks.md:124-139`）与 #7（`354-372`、`389-390`）已同步信封顶层字段的裁定：#3 写明 `price list <标签>` 的 `identities` 在信封顶层、`data` 仍是数组；#7 写明三条报告命令的 `price_catalog` 在信封顶层，`usage stats` 与 `session_selection` 并列且 `--interactive` 不包装，并补齐了 `internal/output/output.go`、`cmd/agentdeck/usage_family_text.go` 与 `cmd/agentdeck/usage_stats_text.go`。
- **CARP-TASKS-R5-F2 · P2 · closed**。任务 #5（`tasks.md:236-247`）已同步九项收窄的放行谓词与三个越界负例。
- **CARP-TASKS-R5-F3 · P3 · closed**。#6（`335`、`340-342`）注明了至少两行目录的前提；#9（`481-485`、`513-514`）写明了第四项前提并补了两个替身断言；#3（`144-146`）更正了调用明细入口；#7（`372-373`）把 `--no-scan` 断言限定在 `usage summary` 与 `usage stats`。
- 此前已关闭的 CARP-TASKS-R1-F1 至 F3、R3-F1 维持 closed。

### 🔴 新发现

- **CARP-TASKS-R6-F1 · P2 · open**，对应 `CARP-ARCH-R6-F1`。位置：`tasks.md:308`、`368-369`、`498`。#6、#7、#9 要求更新金标，其中 #7 明确以 `UPDATE_AGENTDECK_GOLDEN=1` 重新生成 `gui-json-contract.json`，但三个任务的内容、文件清单与验证条款都没有纳入 `cmd/agentdeck/e2e_test.go`，也没有要求在 `TestIsolatedEndToEndFlow` 中固定 `commandNow`。后果见架构记录的同号发现。
  - 关闭条件：在 #6 的文件清单与内容中纳入 `cmd/agentdeck/e2e_test.go`，要求把 `commandNow` 固定为 `2026-12-02T13:00:00Z`，`t.Cleanup` 恢复，`runClientNow` 维持原值；在 #7 与 #9 的金标再生条目中注明沿用该固定时钟。
- **CARP-TASKS-R6-F2 · P3 · open**。位置：`tasks.md:132-136`。任务 #3 的文件清单有三处不完整：
  1. `135` 把 `gui-json-contract.json` 的受影响范围只写作 `price.status` 的 `data`，漏掉 #3 为 `Summary` 新增的 `mapped_models`、`unpriced_models` 与为 `StatsReport` 新增的 `mapped_models`；`UPDATE_AGENTDECK_GOLDEN=1` 的生成逻辑在 `cmd/agentdeck/e2e_test.go:346-357`，不在 `contract_test.go`。
  2. `132` 漏掉负责 `usage summary` 文本渲染的 `cmd/agentdeck/usage_family_text.go`。
  3. `133-134` 漏掉承载 `PriceListAt` 与 `reportPriceList` 的 `internal/usage/price_reporting.go:20-24`。
  - 关闭条件：补全文件清单，注明金标经 `cmd/agentdeck/e2e_test.go` 生成，把括号说明补全为 `usage.summary`、`usage.stats` 与 `price.status` 的 `data`。

### 证据与未审范围

只读核对 #3、#5、#6、#7、#9 及对照的架构、CLI 文档与基线文件。未改动的任务沿用既有结论。没有运行任何测试或脚本。

## Round 7 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.0/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-pricing-arch-tasks-r7-01`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 high，作者为 Claude Code。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，送审文档 blob `24ce48ddf9b4cf5b90d9b20bf2d2db3d5a7247f7`，对照 `architecture.md` blob `6109acd034d5eeb2714e0e4dd1316f302e1f54f2` 与产品代码基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`。

### 逐项处置

- **CARP-TASKS-R6-F1 · P2 · closed**。#6（`tasks.md:307-310`、`318-320`、`358-361`）把 `cmd/agentdeck/e2e_test.go` 纳入内容、文件清单与验证，固定 `commandNow` 并断言 `price status` 的值；#7（`377-378`、`385`、`387`、`410-413`）与 #9（`501-505`、`525-530`、`585-590`）沿用该时钟并补了值断言；#3（`137-140`）与 #4（`178-180`）按 #6 是否已合入分情况处理。
- **CARP-TASKS-R6-F2 · P3 · closed**。任务 #3 的文件清单（`133`、`135`、`137-140`）补齐了两个文件，金标范围与生成位置的说明准确。
- 作者自查新增的三份 `2026-08-13T10:00:00Z` 产出：再生命令、测试名与断言和基线事实一致，不与冻结文档冲突，但引出下面三项发现。
- 此前已关闭的发现维持 closed。

### 🔴 新发现

- **CARP-TASKS-R7-F1 · P2 · open**，对应 `CARP-ARCH-R7-F1`。位置：`tasks.md:503-506`、`518-530`、`588-596`。任务 #9 的内容、文件清单与验证只列了 `DesktopWire.swift`，没有纳入 `desktop/fixtures/v1/verify.swift`。重新生成的 v1 夹具带 `update_prices`，该校验器解码失败。关闭条件：在 #9 的三处纳入该文件，要求更新 `HealthActionKind` 或采用与 `DesktopWire.swift` 一致的降级解码，并运行校验覆盖五份 v1 夹具。
- **CARP-TASKS-R7-F2 · P2 · open**，对应 `CARP-ARCH-R7-F2`。位置：`tasks.md:178-183`、`189-190`。#4 修改 `PresentationPricingItem`，纳入了 `desktop/fixtures/v1`，却漏了同样受影响的 `cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`，照当前清单落地会让 `TestSnapshotPerformanceContractSyntheticCorpus` 失败。关闭条件：在 #4 的内容、文件清单与验证补入该金标与生成方式。
- **CARP-TASKS-R7-F3 · P3 · open**，对应 `CARP-ARCH-R7-F3`。位置：`tasks.md:503-505`、`588-590`。没有写明 `synthetic-snapshot.json` 的健康汇总会由 `healthy` 变为 `degraded`，以及三份产出的 `problems` 各加一。关闭条件：在这两处写明实际变化。

### 证据与未审范围

只读核对 #3、#4、#6、#7、#9 的改动区段与依赖链，对照架构、四份冻结文档与基线源码。未改动的任务沿用既有结论。没有运行任何测试或脚本。

## Round 8 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.2/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-pricing-design-review-r8`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 medium。本轮修订作者是 Claude Code 的 Claude Opus 5.5。送审文档 blob `4d10ed2ba038d8ad43b27b26245a5463ec326a11`，源码核对以主线 `782fbcbd` 为基线。

### 上一轮发现的处置

- **CARP-TASKS-R7-F1 · P2 · closed**。`tasks.md:219-220`、`558-559`、`576`、`652-653` 把 `verify.swift` 的枚举与五份夹具校验纳入任务 #9 与任务 #4 的复跑。
- **CARP-TASKS-R7-F2 · P2 · closed**。`tasks.md:185-197`、`205-206`、`217-218` 把性能快照金标纳入任务 #4。
- **CARP-TASKS-R7-F3 · P3 · closed**。`tasks.md:543-547`、`650-651` 的健康汇总变化与基线实际值一致。

### 🔴 新发现

- **CAP-TASKS-R8-F1 · P2 · open**，对应 CAP-ARCH-R8-F1。位置：`tasks.md:128-131`、`138`、`157-158`，任务 #3。内容、文件清单与验证三处都沿用了测试名误指，并遗漏 `TestUsageStatsTopFlagExplicitZeroRestoresFullText`（`501` 起，`515`）与 `TestUsageStatsUnpricedModelsAreCappedOnlyInText` 第 `235` 行的全文断言。关闭条件：随架构同步补齐四条测试与第 `235` 行的处理。

### 证据与未审范围

通读了全文并与架构的清点逐行对应。任务 #6 拥有的 `commandNow` 及任务 #7、#9 的沿用无矛盾。没有运行测试。

## Round 9 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.0/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-pricing-design-review-r9`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 high，作者为 Claude Code 的 Claude Opus 5.5。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，产品代码基线 `782fbcbd9f8b0170824b11bbfd270c150539d88a`，评审开始与结束时候选 blob 相同。范围限定为第 8 轮发现、用户关于 `UNPRICED` 行不截断的决定、主控定的三条默认、本轮新增段落与原型两个文件。 文档 blob `d0e004de3f4954eff8f3dfa5311dac301a151579`。

### 上一轮发现的处置

- **CAP-TASKS-R8-F1 · P2 · closed**。任务 #3 的内容、文件清单与验证同步补齐了四条受影响测试、第 235 行的改法与新增的两组测试，与架构 §D 第 4 行一致。

### 🔴 待修复发现

- **CAP-TASKS-R9-F1 · P2 · open**。位置：`tasks.md:33-36`、`49-50`。「开始条件」写会话树整个专题先合入 `main`，凡有文件重叠的任务都以合入后的 `main` 为基线。已通过评审的版本契约（分支 `t3/v0100-contract-design` 提交 `277f6c50`）把整专题合入次序与任务实现基线分开：#1、#6 可在当前 `main` 上先行实现，合流时变基并重核；#2、#3、#4、#7、#9 及依赖它们的 #5、#8 以含会话树任务 1 至 3 已评审代码为基线，承载形式待用户决定后在契约登记。现有表述错误转述了契约，会挡住 #1、#6 开工，并把第二类任务的门槛抬高到会话树任务 4、5 也合入之后。第 49-50 行另漏了 `a6b73a8e` 对 `internal/usage/catalog_pricing_test.go` 中 Guardian 与懒回填用例行为期望的改写。关闭条件：区分整专题合入次序与任务实现基线；按契约写明两类任务的开工条件与合流时的变基重核责任，包括 #1 的缓存头回归归 #4、#6 的 `e2e_test.go` 与金标在合流时重核，以及会话树任务 4、5 再引入代码修复时由计价相应任务变基重核；在第 49-50 行补上行为期望的变化，写明 #2 须保持这些期望通过。
- **CAP-TASKS-R9-F2 · P3 · open**。位置：`tasks.md:768`。「发布说明条目」规定成员 A 与成员 B 可以分别选入版本，共用的评审步骤 4 却无条件要求写明 `price update` 是唯一联网的路径，而它只属于成员 B。关闭条件：把这一项核对限定为成员 B。

### 证据与未审范围

「开始条件」引用的 `a6b73a8e` 的 12 个文件及符号经源码核对属实。「发布说明条目」的载体归属、英文与分组规范、v0.9.0 已知局限原句及两个成员各 6 条要点核对准确。三项 L0 检查退出 0。第 1 至 8 轮已稳定且本轮未改动的章节没有重审。

## Round 10 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.6/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-pricing-design-review-r10`。Antigravity 在独立冷上下文只读差异复评，实际模型 Gemini 4 Neon，thought level 为 high，作者为 Claude Code 的 Claude Opus 5.5。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，评审开始与结束时候选 blob 相同。 文档 blob `cf954bb43ecb695f7ccd29ccfb86775a4fb24f6e`，上一轮为 `d0e004de3f4954eff8f3dfa5311dac301a151579`。

### 上一轮发现的处置

- **CAP-TASKS-R9-F1 · P2 · closed**。「开始条件」把整专题合入次序与任务实现基线分开，按版本契约 `277f6c50` 写明两类任务：#1、#6 可在当前 `main` 上先行实现，合流时变基重核，#1 的缓存头回归归 #4，#6 的 `e2e_test.go` 与 `gui-json-contract.json` 在合流时重核；#2、#3、#4、#7、#9 及 #5、#8 以含会话树任务 1 至 3 已评审代码的基线实现，承载形式以契约登记的用户决定为准，会话树任务 4、5 再引入修复时由相应任务变基重核。第 64-66 行补上了 `a6b73a8e` 对 `TestModelsDevCodexSettingsOnCompressedAndLazyBackfill` 行为期望的改写，评审对照该提交核对属实。文首第 10 行、任务 #4 与 #5 的基线说法同步对齐，评审逐项对照契约，没有更严或更松之处。
- **CAP-TASKS-R9-F2 · P3 · closed**。发布说明评审步骤 4 的联网路径核对限定为成员 B。

### 本轮新增内容的核对

- 作者自行加的约束成立：两类实现基线都须含 `782fbcbd`。评审用 `git merge-base --is-ancestor` 证实会话树分支的 `3f5530da`、`a6b73a8e`、`9245bb1c` 都不含它，当前 `main` 含它。这条约束与契约不矛盾，是承载形式为分支提交时必需的说明。
- 第 70-76 行对会话树任务 3 提交 `9245bb1c` 交叉面的描述，评审对照源码逐条核对属实。
- 契约里的两条没有写进本文档：与会话树 `isolated-acceptance` 共用注册脚本和 WidgetKit 宿主须串行，以及 `cli-design.md` 版本历史表顺延版本号。评审判定都不构成缺口：前者是版本契约与主控编排的职责，后者属主题收尾，本文档没有与之矛盾的句子。

没有新发现，此前各轮没有未关闭的发现。三项 L0 检查退出 0。本轮未改动的任务正文沿用此前各轮的结论。

## Round 11 — 2026-12-10

Verdict: PASS

Completion gate: VERIFIED

本轮仅核对任务 5 新增的同机调度入口。启动宿主和注册前检查都须先核对版本主控签发，异常时保留原轮。既有的其他登记保护、系统授权和只清理本轮验收对象的要求继续适用。开始计价实现的时间遵循版本契约，以会话树 PR 已合入 main 为前提。

送审 blob `ec59cdee956a6e667fb5ff7dc2525f8510a595cc`，CEv1 文件状态 `06e00b4f581d20ac1ec76164c41a1c48a1720818c8a6e9254a559b5219b17e52` 的三项准则通过。

OpenCode（openai/gpt-6.2-sol，xhigh）独立静态复核。四个专题结构、34 条本地链接及锚点、四份任务文档差异空白检查通过。未操作真实 WidgetKit 或运行原生构建。
