---
status: active
created: 2026-12-19
updated: 2026-12-20
---

# OpenCode 本地用量：文档和任务

本表是 v0.11.0 T3 待复评的设计分解。已确认选择见[需求](requirements.md#范围与来源)。
R1 按 UX 框架评审，本轮按 R2 修订最终 UX 候选及内容标识。先复核架构和最终
[CLI](ux/cli.md)、[菜单栏](ux/menubar.md)、[Widget](ux/widget.md) 标本与合同，
再评审分解；不得沿用框架结论跳过最终 UX 评审。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| architecture.md | [x] | [x] |
| ux/cli.md | [x] | [x] |
| ux/menubar.md | [x] | [x] |
| ux/settings.md | n/a | n/a |
| ux/widget.md | [x] | [x] |
| tasks.md | [x] | [x] |

复用 `ad-opencode-support-doc-req`、`ad-opencode-support-doc-arch`、
`ad-opencode-support-doc-tasks`、`ad-opencode-support-doc-ux-cli`：
分别负责范围、来源/计量合同、分解和 CLI 交互。复用
`ad-opencode-support-doc-ux-menubar`（现有用量筛选与视图加入 OpenCode）和
`ad-opencode-support-doc-ux-widget`（已有用量卡、系统编辑器及对比）。
`ad-opencode-support-doc-ux-settings` 为 n/a：没有 OpenCode 专属设置、额度账号、
凭据、探测、Provider 切换或开关；WidgetKit 的客户端选择归 Widget 文档。
现存协调任务及其依赖由主控处置，不能把历史任务默认为已完成。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `source-snapshot` | [x] | [x] |
| 2. `native-token-records` | [x] | [x] |
| 3. `retained-scan-and-replay` | [ ] | [ ] |
| 4. `reconcile-projection` | [ ] | [ ] |
| 5. `combined-usage` | [ ] | [ ] |
| 6. `cli-reconcile` | [ ] | [ ] |
| 7. `desktop-usage-wire` | [ ] | [ ] |
| 8. `menubar-usage` | [ ] | [ ] |
| 9. `widget-usage` | [ ] | [ ] |
| 10. `isolated-acceptance` | [ ] | [ ] |

以下文件范围是拟定边界；T1/T2 评审确定包名与共享接缝后统一校准，再分别派工。
命令中的测试名是该任务应增加的可执行验收入口（现基线尚无这些用例）。
测试一律用临时 HOME、源和 AgentDeck 状态目录；真实验收另按项目的冻结语料规则。
原生定向测试使用 `AgentDeck` scheme 和下列运行方式，每项替换 `target`（该变量由
任务给出）；测试只用注入的临时 fixture，不读写真实 App Group、不启动已安装实例：

```sh
set -eu
: "${target:?set the scoped XCTest target/class/method}"
test_root=$(mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXX)
trap 'rm -rf -- "$test_root"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir -p "$test_root/home"
env HOME="$test_root/home" CFFIXED_USER_HOME="$test_root/home" \
  AGENTDECK_TEST_HOME="$test_root/home" TEST_RUNNER_AGENTDECK_TEST_HOME="$test_root/home" \
  xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck \
  -configuration Debug -derivedDataPath "$test_root/DerivedData" \
  -resultBundlePath "$test_root/Selected.xcresult" \
  CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= \
  -only-testing:"$target" test
xcrun xcresulttool get test-results summary --path "$test_root/Selected.xcresult"
xcrun xcresulttool get test-results tests --path "$test_root/Selected.xcresult"
```

执行者须在清理前或上述输出中核对具体目标/类/方法与实际通过用例数；
每条单方法选择应至少执行并通过预期方法，不接受 `Executed 0 tests`、仅跳过、
宿主 `unsafeHome` 或意外执行其他 Target 的结果。仅清理本命令创建的临时根。
`TEST_RUNNER_` 传参用在宿主 XCTest，目标名是 `AgentDeckSharedTests`、
`AgentDeckAppTests`、`AgentDeckWidgetTests`。系统辅助功能与 Tab 导航按项目规则
不执行；可做不改系统设置的进程内视图树断言。

本轮已在共享 `prototype/` 渲染最终 UX 候选；定向命令为
`node --test prototype/src/opencodeUsage.test.js` 与
`node prototype/tools/opencode-specimens.mjs`（先在 `prototype/` 运行 `npm run build:single`）。
标本与内容标识见各 UX。T5 先合并，共用菜单栏文件串行整合；T7 独立拥有额度与账号。
`antigravity-specimens.mjs --check` 固定整套共享原型的源码哈希；OpenCode 的共享接缝
会使历史源码身份不同，不能把该比较失败当作渲染回归。此轮不运行全量检查来判定
OpenCode，也不重写 Antigravity 归档清单或图片；本专题单独验证、记录标本。

### 1. `source-snapshot`

- 文件：`internal/ingest/opencode_snapshot.go`、同名 `_test.go`；
  按[标准读取位置](architecture.md#标准读取位置)从传入的 HOME 发现库，接 T1 公共发现和格式派发，
  不修改别的客户端适配器。
- 依赖：T1 稳定源身份、快照和格式边界评审通过。
- L3 定向：`scripts/run-go-test.sh ./internal/ingest -run '^TestOpenCodeSnapshot'`；
  `scripts/run-go-test.sh -race ./internal/ingest -run '^TestOpenCodeSnapshot'`。
  在隔离 HOME 下设置指向另一临时目录的 `XDG_DATA_HOME`。标准与改道位置各放
  可区分的合成库，只能打开 `$HOME/.local/share/opencode/opencode.db`；若只有改道库
  且未登记，结果为未发现，改道库打开次数为零，不报错、不影响健康端。
  验证 WAL 中未 checkpoint 的提交可见、事务内读一致、写者近邻切换、
  取消释放、缺库和未知布局分流，`event` 空或缺时仍能读。
  依[谱系判据](architecture.md#库谱系与捕获证明)测试首次登记、同库移动、同源恢复、
  A → 已证独立 B → A 同号、未知替换隔离再复证、旧快照不能回滚更正。核对逻辑键
  字符集/长度、同长度修订、缺失与零、顺序无关摘要、存活枚举不产生缺席键，
  会话域始终为空。固定读视图后用第二连接分别追加、原位更新，验证原读数和令牌
  仍可提交；换库、不连续恢复、视图失效、取消或错令牌须拒绝并释放。用空观测
  及完整无历史基线模拟重新打开后的首次非空准入，另测有历史的空替换不走首入。
  核对 Capture 独立返回三种状态的容器证明，Enumerate 交付按键排序的域清单。
  首次空观测和已证同库零成员都须返回 0 与空输入摘要，成员复验调用为零；
  RevalidateContainer 必须执行，换对象、失效视图、错清单、首入或谱系证据冲突均拒绝。

### 2. `native-token-records`

- 文件：`internal/ingest/opencode_records.go`、同名 `_test.go`；只写数据投影和解码，
  不碰公共键、CLI 或持久化。
- 依赖：任务 1 的读视图；T1 能报告格式形态及 fork 证据范围。
- L2 定向：`scripts/run-go-test.sh ./internal/ingest -run '^TestOpenCodeRecords'`。
  核对允许读取的字段，测试五列、未知/错误值、不完整/晚完成、原位修订、
  带用量的失败、压缩开始与真正事件时间区分、无日期、fork 不重计、跨 Provider
  同名和午夜/DST；断言原始五列及现有四片折算不会重复包含推理。不读取会话正文。

### 3. `retained-scan-and-replay`

- 文件：`internal/scanruntime/opencode_scan.go`、同名 `_test.go`；
  只接 T1 来源发现与 T2 写入口。T2 负责公共事务、迁移和历史保留不变量。
- 依赖：任务 1–2、T1 清单及键、T2 迁移及持久历史能力。
- L3 定向：`scripts/run-go-test.sh ./internal/scanruntime -run '^TestOpenCodeScan'`；
  `scripts/run-go-test.sh -race ./internal/scanruntime -run '^TestOpenCodeScan'`。
  验证缺源/坏格式/旧写者迟到不覆盖现有代，完整清单缺席只标可见性、恢复净增为 0，
  同键更正替换一个贡献，未确认旧恢复不回滚更正。验证取消或失败不推进游标；
  记录一源变化、零变化和读写量，以及跨客户端同 ID 互不影响。
  接 T2 持久谱系与历史证明读写。跨重启验证 A → B → A、未决 B、同库会话删除恢复
  与更正；对照历史键及当期清单，错代、提交令牌不符或零行更新整批不可发布。
  在捕获与复验之间持续提交同库 WAL，断言本轮仅覆盖捕获上界、下轮收到待核并
  各应用一次新增和更正，第三轮净增零。换库或失效回滚，不切发布。仅完整同谱系
  存活清单可计算缺席，缺席不建检查点。验证零成员空观测独立持久化、重开读回、
  首次建谱系与首批事实原子提交，提交前后崩溃恢复、并发版本冲突均不重计。
  验证条件插入、登记版本/轮次/epoch/捕获代不符回滚，首批已提交而未收尾不能发布，
  外轮不得代为收尾。零成员也原子提交容器复验证明、空清单、空覆盖及适用的登记
  或缺席差集，缺容器证明或空摘要不符时终结和回读均不得确认完整。
  两域同轮同代但成员独立，断言会话域无该端容器覆盖、来源行、游标、检查点，其他端成员不变。

### 4. `reconcile-projection`

- 文件：`internal/usage/opencode_reconcile.go`、同名 `_test.go`；
  按 T2 提供的发布事实查询，不单独开生产写入口或占迁移号。
- 依赖：任务 2–3，T2 可读当前清单和持久事实。
- L2 定向：`scripts/run-go-test.sh ./internal/usage -run '^TestOpenCodeReconcile'`。
  用独立手算向量核对逐行逐列、稳态零、正/负/混合差、空值、未知列、同名项目及模型、
  项目净抵消、留存子集、合格压缩无日期及溢出；断言从未把累计、差额或留存量
  再加入当前对账，也未移入综合聚合。

### 5. `combined-usage`

- 文件：`internal/usage/usage.go`、`session_usage.go`、`presentation.go` 的消费接口，
  `internal/usage/request_pricing.go` 的 InvocationPricing 和
  `catalog_pricing.go` 的 evaluateCatalog（含早退与缺价），`pricing_report.go`、`presentation_pricing.go`、`projected_events.go`
  的身份折叠/分区接缝，以及 `internal/usage/opencode_report.go` 和同名 `_test.go`。
  本任务提供独立综合用量客户端准入；不扩 `sessionorigin` 或信号客户端枚举。
- 依赖：任务 2–3 与 T2 已发布事实；和任务 4 不共用生产文件。
- L2 定向：`scripts/run-go-test.sh ./internal/usage -run '^TestOpenCodeCombinedUsage'`。
  摘要、期间、会话、旧/新日桶、全端/单端、全量和分区投影对照；五列中推理不
  重复。用两个 OpenCode Provider 的同名模型，一端有可信目录价而无实付依据，
  另一端缺价；核对 Token 行、映射、缺价原因/次数、分区重读、CLI/桌面价格行标识及
  覆盖。以[合成费率](architecture.md#费用沿用现行规则)核对两笔 76+39 和一笔缺价 115，
  调用对象到全量/分区折叠均保留三元键，字符串缺价清单按限定名去重。单端和 All
  显示成本小计 0.23/0.83，实付已知小计 0/0.60，完整实付均未知。保持现有三端键，
  无日期压缩不虚填。同期项目数和有界安全标签按已证关系从留存账本去重投影。

### 6. `cli-reconcile`

- 文件：`cmd/agentdeck/main.go` 的 `newUsageCommand` 注册点、
  `cmd/agentdeck/usage_reconcile.go`、`usage_stats_layout.go`、`usage_stats_text.go`、
  `usage_stats_viewer.go`、`pricing_text.go` 的 mappingSummaryFields 和
  `usage_family_text.go` 摘要接缝，及 `usage_reconcile_test.go`、`usage_stats_open_code_test.go`、
  定向 Darwin PTY 用例（复用现有终端测试接缝）。
  普通、JSON 和交互共用用量准入，OpenCode 单端绕过工作信号查询；
  保持 `usage signals` 和 `internal/usage/signals_report.go` 的客户端准入。
- 文档：同步 [cli-manual.md 命令表](../../specs/cli-manual.md#L521-L528)和
  [读取根](../../specs/cli-manual.md#L529-L541)。`usage scan` 增列 OpenCode，
  写明仅读 `$HOME/.local/share/opencode/opencode.db`，不读 `XDG_DATA_HOME` 改道位置；
  补 `usage reconcile` 必选客户端、分组、过滤、分页、`--no-scan`、文本与 JSON 示例。
  在[报表说明](../../specs/cli-manual.md#L693-L719)、[Provider 说明](../../specs/cli-manual.md#L727-L745)
  与[交互及活动](../../specs/cli-manual.md#L769-L784)区分 stats 四端、signals 原三端及
  单端无工作信号的表现。仅 `--client opencode --provider <id>` 精确匹配原生 ID，
  原有运行时名称语义保留。
  同步 cli-design.md 的[产品范围和计量目标](../../specs/cli-design.md#L19-L42)、
  [命令总览](../../specs/cli-design.md#L193)、[行式报表范围](../../specs/cli-design.md#L1334-L1339)、
  [来源和准入](../../specs/cli-design.md#L1381-L1387)、[客户端边界](../../specs/cli-design.md#L1611-L1612)、
  [扫描与只读报告](../../specs/cli-design.md#L1832-L1846)、[统计、信号和筛选](../../specs/cli-design.md#L2226-L2311)
  及[模型活动](../../specs/cli-design.md#L2371)。写清五列、留存和对账口径，勿将
  OpenCode 列作 JSONL、会话正文、工作信号、Hook、Provider 切换或订阅来源。
- 依赖：任务 4–5 与最终 CLI UX 评审通过。
- L2 定向：`scripts/run-go-test.sh ./cmd/agentdeck -run '^TestUsage(ReconcileOpenCode|StatsOpenCode|SummaryOpenCode)'`。
  对照 stdout、stderr、text/JSON、旧快照、筛选/分页/窄宽、当前差额与留存分开；
  对 `usage stats --client opencode` 分别断言普通文本统计和不可用文案、JSON 有统计
  且省略信号、返回稳定告警，PTY 交互有统计且只在 `COVERAGE → WARNINGS` 详情提示；不能有查询错误、假零或
  出口码变化。检查单独 `usage signals --client opencode` 仍按旧协议拒绝，现有三端
  的 stats/signals 与 summary/sessions JSON 形状未变。
  summary 和 stats 同测 text/JSON：同名一侧缺价，另测两侧分别缺费率、缺组件，
  交换顺序核查 missingRates 按三元键写入及查找、映射/原因及次数不串。
  无 signals 有 pricing 时映射和缺价各出现一次，单端 ≈$0.23、All ≈$0.83，
  `known_provider_cost` 不增加。固定洛杉矶夏冬两个样例，核对当前/缓存文本
  07:01:00 和 06:00:00 加时区、JSON 原 UTC 时刻、统计 KPI 及未节选区域原布局。
  对账核对缺库、不可读和成功读回的已提交谱系欠证均不能报告当前空库，保留原时间、
  原因和已有历史。综合报表与原端对照既有扫描及存储模式下的文本与 JSON 告警；
  支持 `--no-scan` 的命令不触源。对照命令帮助、参数正反例与同一夹具的 text/JSON
  逐项核对手册及规格，包括 scan 四端、标准根及任务 1 改道负例、reconcile 示例、
  stats 可用、signals 拒绝和同名模型按 Provider 分开；
  执行 `python3 scripts/check-docs.py`。

### 7. `desktop-usage-wire`

- 文件：`internal/desktop/desktop.go`、`serving_cache.go`、用量投影接缝与 `opencode_usage_test.go`，
  `desktop/fixtures/v1/` 合成 fixture；不改订阅 DTO 或设置。Go 与 Swift
  使用同一组公开 fixture，由本任务定义字段形状。`internal/desktop/session_scope.go`
  只是固定 12 项合同的验证边界，不扩名单；在 `session_scope_test.go` 增定向回归。
- 文档：同步 [cli-design.md 桌面 v1](../../specs/cli-design.md#L3121-L3152)、
  [cli-manual.md 桌面投影](../../specs/cli-manual.md#L1480-L1494)。明确用量和计价
  增加 OpenCode，缺范围、真空与部分覆盖分开；会话索引、工作信号、会话范围和
  Widget 会话摘要保持原名单及适用的 12 项批次。用下列 Go/Swift 夹具核对字段和名单，
  执行 `python3 scripts/check-docs.py`。
- 依赖：任务 5、T2 同代发布及[四态查询](architecture.md#桌面-v1-范围准入)、
  T5/T7 装配边界确认。须能从另一进程同时看见失效、覆盖终态及修订。
- L2 定向：`scripts/run-go-test.sh ./internal/desktop ./internal/scanruntime -run '^TestOpenCodeDesktopUsage'`。
  本项从扫描提交验证新负载，文件事件到扫描请求的前置入口和串联验收由任务 9 负责。
  验证 Today/历史发布等同全量 oracle，旧没有 scope、真空、有旧数据且源失败、
  混合覆盖、模型维度、观测不被其他端刷新，以及 App Group 白名单和大小。
  固定时钟和原三端数据，比较从未登记且无库时新旧 v1 字节，断言用量、计价、
  小计均无新端条目，All 与全局覆盖不变。另出已登记后缺源保留旧值、已登记且
  当前真空为零两组 fixture，分别验证 Today 和历史。与任务 5 共用投影名单接缝。
  在上述 Go 选择器内新增 `TestOpenCodeDesktopUsageZeroThenMissing`，按
  [现有生产者比对方式](../../../internal/desktop/fixtures_test.go#L26-L65)生成并逐字节校验
  `desktop/fixtures/v1/snapshot-opencode-zero.json` 和 `snapshot-opencode-missing.json`。
  同日同状态根，Codex 有事件、其余域与旧端完整，先成功扫空库再移走库并完成扫描。
  比对公开 v1 完整负载：首次 partial 为假且期间和小计均有零；随后 partial 为真、
  有 `source_coverage_partial`，该端各族不可用、空数组、无计价范围和零小计。
  同验不可读、缓存命中、Today 及完整 serving 路径（Today 可另有告警），
  另以今日空、近七日有留存验证仅省略失效零、历史保留一次，健康端和 All 不减。
  **OCS-R7-F1** 在同一选择器内，另将 A 换为能正常打开但谱系无法证明的备份。
  隔离候选并提交欠证，下一进程成功读回匹配登记和覆盖修订的第四态，重新构建
  v1 必须与缺库、不可读同类，保留原成功观测及昨日有量的七日、三十日合计。
  查询超时或修订冲突独立验证，不能写成已提交失效或推断真零。复证后只解除本端缺口。
  对照夹具固定同日、同一健康 Codex 和相同事件，分别让 Claude 与 OpenCode 来源
  不可读且覆盖已提交为部分。比较新完整 serving 的 partial、覆盖告警、无数据时
  的不可用范围及健康端和有证历史；按[范围准入](architecture.md#桌面-v1-范围准入)
  单验 OpenCode 省略失效零期间与小计，不要求旧端占位小计逐字相同。
  另用同一对照夹具在仅提交覆盖变化、旧完整文件仍有效时冷读，核对两端均沿用
  原发布 ID、stale 判定与原嵌套负载的用量字段；新完整文件成功替换后读到新覆盖。
  供应 App 专用期间项目摘要、基础模型和计价行的兼容限定名、同行可选原生字段；
  App Group 不含项目摘要。每种投影均测试价格开启和缺投影回退、仅 OpenCode
  两行进入 All 前四、分隔符冲突、各 115 和总量 230，定价投影小计 0.23/0.83 与
  Provider 已知小计 0/0.60 分离。新/旧 producer 均以全端今日固定代际，验证合法 12 项与其他客户端继续可读。

### 8. `menubar-usage`

- 文件：`apps/macos/AgentDeckApp/MenuBarViewModel.swift`、`MenuBarSurfaceView.swift`、
  `MenuBarPanelViews.swift` 的用量/会话分支、`SessionScopeController.swift`
  的同步、重试和显示入口、用量相关文案与 `AgentDeckAppTests/MenuBarPanelTests.swift`；
  与 T5 串行写同一窗口文件。不改 Provider 切换和 T7。
- 文档：同步 [cli-design.md 共用客户端筛选](../../specs/cli-design.md#L3329-L3330)、
  [适用面板](../../specs/cli-design.md#L3352-L3362)、[面板内容](../../specs/cli-design.md#L3378-L3405)
  和 [cli-manual.md 筛选说明](../../specs/cli-manual.md#L1589-L1593)。按 T5 合入后的
  420 pt 窗口写 All、Codex、Claude、Antigravity、OpenCode；用量会话可读，来源和
  工作信号不可用。对照下列面板断言核对五项共用筛选与独立额度名单，执行
  `python3 scripts/check-docs.py`。
- 依赖：任务 7、T5 的 420 pt 基线及菜单栏最终 UX 评审；任务 9 先交独立用量名单、
  `provider_id` 和覆盖的 Swift 解码接缝。本任务只消费，不写共用 Swift wire。
- L2 定向：上述 XCTest 命令，`target=AgentDeckAppTests/MenuBarPanelTests/testOpenCodeUsageScopes`。
  核对五项、现有回退、金额/覆盖与缺卡、期间与 Health 返回；确认 OpenCode 不发
  origin 请求，健康的旧 12 项不被切换清掉。进程内用量→会话→构成→会话及换期间，
  核对计数 1、Project Alpha、仅来源/正文/信号降级，未知项目、真空及旧发布缺 scope
  分开。切入时旧请求晚到、重试和刷新均验证该端请求数为零，切回原端可读。
  冻结旧 App 解码和计价开关两种行 ID，读任务 7 新 All；同名两行排序变化不串行。
  冻结旧 App 的 desktopSnapshotIsPartial 判定；原端完整且从未登记时新发布不触发
  partial，反例注入全不可用 OpenCode 行须触发。新 App 保持第五项，缺范围仅该端
  不可用，登记后失败标旧或不可用，当前确认空才显示零。
  同一选择器以测试文件所在目录相对路径 `../../../desktop/fixtures/v1/` 依次读任务 7
  的 zero、missing 两份 JSON。冻结 `24b081e1` 的旧 v1 解码、部分判定及 All 构成行逻辑，
  忽略新增字段，验证从无部分提示且有 OpenCode 零行变为有部分提示且无该零行；
  Codex 和 All 读数不变，另验留存期间小计仍在。以上断言针对新生成并被接受的负载。
  新 App 断言筛选、主金额和归因的 ≈$0.23/≈$0.83、单模型 $0.23 与 —、延迟说明。

### 9. `widget-usage`

- 文件：`apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift` 的来源根和分类、
  `AgentDeckApp/AgentDeckApp.swift` 的监视回调接线，
  `AgentDeckTests/DesktopRefreshSchedulerTests.swift`、`AgentDeckAppTests/DesktopPreferencesTests.swift`；
  `apps/macos/AgentDeckShared/DesktopWire.swift`、`WidgetClientComparison.swift`、
  App Group 的用量投影接缝。启动协调器、发布器和卡片语义比较沿用现有实现。
  在 `AgentDeckTests/DesktopRefreshCoordinatorTests.swift` 补同情形对照。覆盖
  `AgentDeckWidget/{WidgetSnapshot,WidgetDomain,WidgetIntents,WidgetViews}.swift`
  的用量分支、`AgentDeckWidgetTests/WidgetPresentationTests.swift`。此任务持有共用
  Swift 解码接缝与用量名单；`DesktopSessionScopeSelectionV1.clients`、
  `WidgetSessionScopeBatch.swift` 的 12 项合同不改。在 `AgentDeckTests/DesktopWireTests.swift`
  验证两类名单、旧/新增用量发布与会话批次兼容，`provider_id` 参与模型及计价行身份。
  XL 比较脚注使用现有时效槽，补双语的无数量文案；额度 intents 不变。
- 文档：同步 cli-design.md 的 [FSEvents 来源列表](../../specs/cli-design.md#L3342-L3351)、
  [自动刷新](../../specs/cli-design.md#L3448-L3459)、[用量 WidgetClient](../../specs/cli-design.md#L3496-L3499)、
  [XL 用量比较](../../specs/cli-design.md#L3562-L3584)与[同代发布](../../specs/cli-design.md#L3586-L3592)；
  同步 cli-manual.md 的[监视与限频](../../specs/cli-manual.md#L1597-L1610)、
  [四种用量卡选择](../../specs/cli-manual.md#L1637-L1640)和[对比读法](../../specs/cli-manual.md#L1668-L1679)。
  列出标准目录、主库、WAL、SHM、journal 和只请求来源刷新；用量枚举含 All 与四端，
  XL 固定四行取同一发布、同一期间、共享刻度，保留旧配置和缺项回退。额度卡、
  额度 intents 及会话批名单不变。用下列文件事件、配置和比较用例逐项核对。
- 依赖：任务 1 的 HOME 标准目录、任务 3 的扫描入口、任务 7 的桌面发布和 Widget 最终标本评审。
  App 入口文件与其他专题串行整合，沿用 T5 窗口基线和 T7 额度规则，
  不改变共用启动门控、App Group 写入时机或重载条件。
- L2 定向：上述 XCTest 命令分别使用
  `target=AgentDeckSharedTests/DesktopWireTests/testOpenCodeUsageAndSessionBatchScopes` 和
  `target=AgentDeckWidgetTests/WidgetPresentationTests/testOpenCodeUsageScopes`；
  `make check-widget-sandbox`。验证 4 用量卡及 XL 第四行、旧 widget 配置/旧快照、
  独立源失败和整文件失败、时区/老化、同刻度和金额/覆盖分离。合法旧 12 项在
  同代、同时间全部被接收；错代、缺项或 15 项仍须拒绝；旧用量发布缺 OpenCode 只
  让其范围不可用，其余端与会话批继续可读。用临时 fixture。对照同代发布及缺端
  fixture 检查规格四行、顺序和取数，核对额度与会话名单未扩，运行 `python3 scripts/check-docs.py`。
  以任务 7 三组新发布冷读 App Group，验证未登记不补行，旧 Widget 原范围完整，
  新单端和 XL 第四行缺范围时不可用，登记后失效与当前真零分开。
  Shared 选择器用 `desktopFixtureData` 核对任务 7 同日两份 v1 的期间和小计。
  Widget 选择器从测试文件目录相对读取同一对文件（路径同任务 8），沿
  [现有转码链](../../../apps/macos/AgentDeckWidgetTests/WidgetTestFixtures.swift#L10-L15)
  冻结 `24b081e1` 的宿主和旧 Widget 读取逻辑，在临时 App Group 冷读。验证旧 All
  有数据、partial 从假变真且出现对应提示，旧投影中该端从可读零变为无期间值，
  Codex 和有效留存仍可读；不要求旧 Widget 能选择 OpenCode。转码用例只验新负载兼容。
  对任务 7 新 All 分别用新旧宿主重编码，冻结旧解码器及旧 Widget 行 ID，冷读
  App Group。计价开关两路、可选字段丢失均验证前四两行可辨、唯一、无重复加总；
  新读者两种副标和回退标签均可读。XL 目录覆盖 2/3，金额 —，All 已知小计 0.60。

#### 文件事件触发自动刷新（OCS-R8-F1）

本任务负责[来源事件与自动刷新](architecture.md#来源事件与自动刷新)。按上方隔离
XCTest 命令分别执行以下新增选择器，真实文件事件仅用临时 HOME、数据根与 App Group。

- L2，`target=AgentDeckSharedTests/DesktopRefreshSchedulerTests/testOpenCodeSourceEvents`。
  复用[分类与批次测试](../../../apps/macos/AgentDeckTests/DesktopRefreshSchedulerTests.swift#L275-L330)，
  对照 Claude 的项目 JSONL，核对隔离 HOME 下监视目标与任务 1 的标准目录一致；
  主库、WAL、SHM、journal 及目标目录的有效事件，
  已收到的恢复标记和混合批次。分类测试不证明系统会通知订阅祖先替换。逐项断言纯 OpenCode
  只请求来源刷新，旧端额度事件仍保留；其他根、相似前缀、嵌套同名文件、备份和设置均忽略。
- L3，`target=AgentDeckAppTests/DesktopPreferencesTests/testOpenCodeAutomaticSourceRefresh`。
  XCTest 宿主默认禁用自动刷新，保持此保护；将生产监视器与开关、回调的组装提取为
  App 内可注入入口，在用例中仅对临时根显式启动。参照[真实 FSEvents 用例](../../../apps/macos/AgentDeckTests/DesktopRefreshSchedulerTests.swift#L550-L598)，
  保持实际订阅路径、其祖先和目标目录稳定存在。等监视就绪且背景事件平静后，
  分别单独写入、移走、原子替换目录内的 Claude JSONL 和 OpenCode 主库，另测仅
  WAL 写入。订阅祖先替换按[共有限制第 5 项](architecture.md#与既有客户端一致的已知限制)
  处理，不要求自动重绑。每例只由文件事件驱动，
  不用手动刷新、唤醒、其他端事件或直接调用入队方法补触发。核对生产回调进入
  `.sourceChange`、纯 OpenCode 直接额度回调为零。用可控时钟验证限频、运行中合并
  一次后续请求及关闭时清除待排请求；关闭后重复三类变更均不触发，重开只按原规则核对。
  沿同一入队请求运行既有全刷，使用任务 7 的隔离输入核对已确认空库移走后的部分覆盖、
  失效零省略和健康用量保留，成功发布后从临时 App Group 回读。替换库的谱系判断归
  扫描端，不以事件次数代替入账断言。共用启动、发布和重载限制保持不变。

#### 与既有客户端的对照

复用任务 7 的 Claude / OpenCode 夹具，按[共有限制](architecture.md#与既有客户端一致的已知限制)
对照同条件行为，不把滞后本身规定为必须保留的产品特性。

- **OCS-R7-F2** 在上面的 Widget 选择器核对昨日有量、今日失效时两端七日合计、
  连续日序列、XL 七日趋势及量级和节律日历按同一规则读取。区分日序列补零与
  今日汇总是否存在；新 OpenCode 负载缺今日项时 XL 今日行不可用。另验真实零和
  有事件依据的零值，不因失效删除历史。
- **OCS-R7-F3** 用上述隔离 XCTest 命令新增
  `target=AgentDeckSharedTests/DesktopRefreshCoordinatorTests/testOpenCodeRestoreParity`。
  复用[恢复屏障与启动回退](../../../apps/macos/AgentDeckTests/DesktopRefreshCoordinatorTests.swift#L435-L451)，
  同日同身份、额度不变，分别让两端先装完整零值再放行含失效的迟到恢复，以及
  先恢复再阻塞或令全刷失败。对照协调器接受的快照与临时 App Group 是否写入，
  验证两端遵循相同门控。随后成功全刷并发布新负载，核对部分提示和健康端读数。
  不要求冷安装单独写入或迟到结果越过已接受的完整发布。

### 10. `isolated-acceptance`

- 文件：`cmd/agentdeck/opencode_acceptance_test.go` 与其合成 `testdata/opencode/`；
  保留 fixture 预期和独立 SQL/手算对账。同一冻结候选的结果交主控记录到联合验收，
  本任务不修改版本契约或全局状态。
- 依赖：任务 1–9 及稳定的 T1/T2/T5 组合候选。
- L3 定向：`scripts/run-go-test.sh ./cmd/agentdeck -run '^TestOpenCodeAcceptance'`。
  `TestOpenCodeAcceptanceUpgrade` 比较 v0.10.0 升级、以同样留存事实基线全新构建、
  重放两次、删除后恢复与取消重试的四客户端逐日、会话、模型、来源计数；单列从未
  观察过删除行的新库差异。各客户端在源删除后历史不减，既有来源接管仍只计一次。
  使用真实 v0.10.0 格式 fixture。加入持久谱系 A → 已证 B → A 同号、未知替换隔离、
  同源恢复和中断重启，验证双域发布同代且该端会话域零占位。
  用独立 CLI 进程依次完成建表空库扫描后退出、首次消息完成后扫描、再次重放，
  对照已登记空观测、首笔仅一次、净增零；再换未知空库，旧账不减且不得重置首入。
  捕获后提交同库追加及更新，核对本轮旧上界和下轮新值各自累计/明细同代，替换或
  视图失效时旧发布不变。
  `TestOpenCodeAcceptanceReconcile` 检查 A3 五列和所有反例，包括实际空和缺
  `event`、两个 Provider 的同名模型、正/负差及无可信日期压缩。复用任务 7–9 的
  Go、Swift 定向证据，将同输入 CLI/菜单栏/Widget 用量、价格覆盖与对账数值独立对照，
  确认没有额度项或订阅调用。任务 6、7、9、8 对两份现行文档的修改按此顺序串行
  整合，随前序改动按条款校准位置。联合验收前逐项核对 CLI 帮助与读取根、桌面范围、
  菜单栏五项筛选、监视来源、Widget 枚举和四行比较结果，原三端信号、额度、会话批、
  全文索引、扩展与备份范围不变。执行 `python3 scripts/check-docs.py`。
  真实冻结 OpenCode 语料如未纳入
  现有项目封存工具，须先批准合规封存路径，不能把本次设计观测当候选验收。
  两类证据分别记录候选、样本标识、命令、预期、实测和缺口。全套回归只在相关独立
  评审通过后按项目 L2/L3 运行一次，可复用同内容 CI。
