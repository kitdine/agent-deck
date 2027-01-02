---
status: active
created: 2026-12-19
updated: 2026-12-24
---

# OpenCode 本地用量：文档和任务

本表是 v0.11.0 T3 的设计分解。已确认选择见[需求](requirements.md#范围与来源)。
2026-12-23 用户改动了准入与大库读取两条规则，六份文档随之修订并于 2026-12-24 重新通过评审，
结论见各自的评审记录；[架构记录](reviews/architecture.md)的 Round 12 写有这次修订的完整经过与残余限制。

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
| 3. `retained-scan-and-replay` | [x] | [x] |
| 3a. `segmented-capture` | [x] | [x] |
| 4. `reconcile-projection` | [x] | [x] |
| 5. `combined-usage` | [x] | [x] |
| 6. `cli-reconcile` | [x] | [x] |
| 7. `desktop-usage-wire` | [x] | [x] |
| 8. `menubar-usage` | [ ] | [ ] |
| 9. `widget-usage` | [ ] | [ ] |
| 10. `isolated-acceptance` | [ ] | [ ] |

2026-12-23 用户决定改动两条规则：可读的新库自动计入并去重；大库改成分段读取，本版修掉。
前者并入任务 3，后者为新任务 `segmented-capture`，编号 3a 使其余编号和锚点不变。两者改同两组
文件，须串行：3 → 3a → 4–10。任务 3 不依赖分页写入口。T2 任务 6 → `logical-record-pages` →
`logical-current-projection`；T2 任务 8 使用历史接口与当前工作的替身，任务 9 依赖任务 8 及当前投影/冷读接口，
均不等待 T3 3a。3a 等两项新任务及 8、9 的替身合同后做真实组合验收。任务 1、2 的勾选记录的是
当时的合同；其中被新规则替代的捕获行为，由任务 3 和 3a 改写并验收。历史扫描覆盖和当前定稿独立验收。

| 任务 | 预计改动 | 预计轮次 |
| --- | --- | --- |
| 3（按新准入规则收口，含同号记录定序） | 生产代码净减约 400–600 行；用例改写约 500–700 行 | 修复 1 轮，评审 1–2 轮 |
| 3a | 生产代码改写约 800–1,000 行；用例约 1,000–1,300 行 | 开发 1 轮，评审与修复 2–3 轮 |
| T2 `logical-record-pages`（历史，L3） | 单一迁移及其兼容联动、历史页/本轮确认/收尾、冷读证明和备份 | 先独立验收 |
| T2 `logical-current-projection`（当前，L3） | 当前暂存切换、留存快照、重试状态、混合计数和 revision；复用前项模式 | 前项通过后独立验收 |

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
  核对逻辑键字符集/长度、同长度修订、缺失与零、顺序无关摘要、存活枚举不产生缺席键，
  会话域始终为空。读取后用第二连接分别追加、原位更新，验证已读数和令牌仍可提交；
  中途换文件、取消或错令牌须拒绝并释放。
  核对 Capture 独立返回三种状态的容器登记，Enumerate 交付按键排序的域清单。
  首次空观测和已有 `L` 时的零成员都须返回 0 与空输入摘要，成员复验调用为零；
  RevalidateContainer 必须执行，换对象、错清单或首入前提冲突均拒绝。
  换库的准入与账本结果见任务 3，分段后的捕获用例见任务 3a。

### 2. `native-token-records`

- 文件：`internal/ingest/opencode_records.go`、同名 `_test.go`；只写数据投影和解码，
  不碰公共键、CLI 或持久化。
- 依赖：任务 1 的读视图；T1 能报告格式形态及 fork 证据范围。
- L2 定向：`scripts/run-go-test.sh ./internal/ingest -run '^TestOpenCodeRecords'`。
  核对允许读取的字段，测试五列、未知/错误值、不完整/晚完成、原位修订、
  带用量的失败、压缩开始与真正事件时间区分、无日期、fork 不重计、跨 Provider
  同名和午夜/DST；断言原始五列及现有四片折算不会重复包含推理。不读取会话正文。

### 3. `retained-scan-and-replay`

- 文件为 `internal/scanruntime/opencode_scan.go`、`internal/ingest/opencode_snapshot.go` 的准入与时间投影、
  各自同名 `_test.go`。依赖任务 1–2、T1 发现、逻辑清单和键，以及本分支已有的登记、库存和覆盖原语。
  整成员阶段以事实账本和历史项目归属替身验收，登记、库存、覆盖与回滚使用真实核心库事务。不等 T2 任务 6
  的生产整成员入口并入，也不建过渡桥接或另设生产账本。任务 3 的 PASS 证明在上述边界内的准入、去重及定序
  决策和登记/覆盖事务；不证明真实 T2 持久事实、历史归属、当前投影或生产发布已接线或验收。
- 按[来源准入](architecture.md#来源准入与记账键)为每槽固定一个 L，只读标准位置。已有 L 时适配器不再
  发起首入；隔离夹具验证可读替换及恢复时同原生键净增零，独有键正常入账。持久登记端拒绝同槽二次
  首入和跨槽借用 L 由 T2 任务 6a 交付，本任务不等待其分页写入口。删除对不同库的
  创建见证、WAL 连续性证明、跨谱系隔离、锚点、专用收尾和 `unproven`。已入账事实不伴随源缺席删除。
  以消息修订时间比较用量，以会话水位比较项目；项目改变但时间相同保持历史项目，当前按源。较新同值
  推进水位而不造消费。现有整成员读取、原容量限额和源事务内不等待核心锁的过渡路径保留，到 3a 替换。
- L3 定向执行 `scripts/run-go-test.sh ./internal/ingest -run '^TestOpenCode'` 和
  `scripts/run-go-test.sh ./internal/scanruntime -run '^TestOpenCodeScan'`，两包以 `-race` 重跑同一选择器。
- `TestOpenCodeScanSourceChanges` 固定 A 为一笔 10。分别验同对象清空、兼容原位迁移、全新空库后写
  （包括跨进程和等候）、仅有项目的新库、非空新库、原样副本并增写、副本先增写、原位覆盖后增写、
  放回 A、同号异值、交替增长。新键 300 后为 2/310，再追加 7 为 3/317；观察到真空的轮次当前可确认为空，
  整体账本仍 1/10；放回 A 保持 3/317。核对当前可见、缺席及历史留存的不同，重启和强制重放净增零。
  另外注入首批遇忙后下一轮成功，旧轮不得收尾；跨轮可读替换不得产生基于谱系未证的隔离终态。
  真实登记在首批已提交、尚未完成覆盖时的既有冷读占位保留，不算该隔离终态。
- `TestOpenCodeScanNewerRecordWins` 先备份 P 再移 Q，首次在 Q 计入后放回 P；真实移回 P 后使用传入
  的较新时间。另测 P→Q→P 仅看到两次 P，恢复 Q 不改历史；相等时间发生认领，当前 Q 而历史仍 P，
  后续可比较的明确移动才更新；较旧、等时和缺定序证据的同键异值不改已计贡献，可信较新值只替换一笔。
  测较新同值确实推进水位且不写额外消费，时钟回拨不撤回，原生导入重新定位仍按 ID 去重。
- 零成员空观测、同轮对象/轮次/登记与令牌失败须独立验证。覆盖和登记错配不当真零，空域不造检查点。
  容器首入 L 随首笔原子提交、失败重开恢复、旧写者迟到和核心写锁竞争；会话域没有该端的来源或覆盖，
  其他客户端的库存与总量不受影响。在正常同库追加与更新发生于捕获后时，只按已取得的视图提交，
  后继轮再计新增或更正。

### 3a. `segmented-capture`

- 文件为 `internal/ingest/opencode_snapshot.go`、`internal/ingest/opencode_records.go` 的定向 fork 输入、
  `internal/scanruntime/opencode_scan.go` 与同名测试。任务 3 评审通过后启动；T2 `logical-record-pages` 和
  `logical-current-projection`、任务 8 的时片及任务 9 的发布和后继轮均在替身上先交付。任务 8 等历史接口，
  任务 9 等任务 8 和当前投影接口，两者都不等 3a 或任务 3 的真实账本接线。3a 须取得随 6a、6b
  交付的 T2 持久实现和任务 8、9 的调度/发布接缝后，才做真实组合验收。
  对外协调与迁移排号由主控负责。不把独立的 T2 实现加到本节代码范围。复用 T1 任务 9a
  （`opencode-conformance`）的替身契约，用实际适配器验证专用历史页、历史成员完成与当前定稿
  不充当通用整成员结果。错前态或令牌拒绝，历史页只交付事实和位置，当前按同一视图定稿；
  与 T2 6a 的持久单槽防线、6b 的当前投影一起做组合验收。
- 按[两条发布轴](architecture.md#分段读取与两条发布轴)实现历史分页、独立当前定稿、定向 fork 核验、范围续读、
  观测和让出接线。删除旧整库投影、四项容量上限、整库摘要和专用无等待写连接。严禁在源读事务内等待核心锁；
  历史只送白名单字段，当前只在有界内存向私有工作清单流式投影后再关闭源事务和提交。
  OpenCode 的生产历史写入经 6a 页入口，当前经 6b 定稿入口。沿用 T2 共享事务和逐笔修订原语，OpenCode
  的扫描、watch、重放、续跑和定稿不另保留调用通用整成员写入口的路径。
- L3 定向执行 `scripts/run-go-test.sh ./internal/ingest -run '^TestOpenCode'` 与
  `scripts/run-go-test.sh ./internal/scanruntime -run '^TestOpenCodeScan'`，两包各以 `-race` 重跑。
  单独执行 `scripts/run-go-test.sh ./internal/scanruntime -run '^TestOpenCodeSegmentedScale$' -v`。
- `TestOpenCodeScanProductionLedger` 是 3a 的真实持久记账门槛。用隔离 HOME 下的合成 OpenCode 库、真实
  AgentDeck 核心库及 T2 6a/6b 生产入口覆盖首计、强制重放、可读替换后放回原库、同键更正、确认缺席及失败
  回滚，不使用替身账本代替断言。首计查实际 `opencode:<L>:<E(message_id)>` 键及五列（输入、输出、推理、
  缓存读取、缓存写入），重放净增零，可读替换只增独有键。可信较新同键只替换一笔，非 Input 列单列更正
  仍反映到原始贡献；较旧异值保留旧历史。缺席后历史键和值留存、当前按 6b 独立更新；故障注入断言该页
  事实、位置与覆盖不部分提交、先前已提交页及最后成功定稿保留，重开后续读不重复计。用独立 SQL/手算
  核对逐键五列、版本前后和两轴状态，不以价格、总 Token 或记录数代替。
- `TestOpenCodeScanActiveSessionProgress`。单会话 5,001 条已结算记录，每页并发追加 1 条或 12 条。三代逐项
  对照每一代有限上界与首次计入的精确键，证明后续行不被偷算为已覆盖。普通短会话也跨枚举、读前追加。
  关闭预读缓存或极小读取批次后进度仍前进，普通活跃会话无需停写便可入账。
- `TestOpenCodeScanNeverEmptySource`。完整清单列出 A，新建 B 后再删除 A。历史与当前分别验证旧轮不可发布
  完整空结果、不得推断 A 缺席。后继轮才确认 A 缺席、B 在场、历史保留。已明确观察到真正空库的正对照。
- `TestOpenCodeScanChangesBetweenPages`。对照[页间变化表](architecture.md#页间变化)逐行跑；已建立 SQLite
  读快照后更新值、项目、后缀，页内不拼源版本。含实际并发的 P→Q、撤销 1,500 条到 100 条（历史页已见
  768 条时保留 768、当前 100）、相等时间认领及回退、同 inode 恢复与路径替换（只用临时闭合/可读 fixture）、
  删后导回同 ID 重排 seq、父边界删掉/失败、压缩原位完成但会话累计不变。恢复旧库 C/A=10、历史为 12，
  分别核对当前五列、Provider、日期、聚合、留存键及总账。连续两代核对幂等。
- `TestOpenCodeScanHistoryAndReconciliation`。从已有可见会话预读新事实再删除、取消或跨进程重开。
  历史完成的会话当前可为未知或标旧，定稿成功不会把未完成的历史置完整。超限只影响该会话当前投影，
  其他会话与客户端照常；缩小数据后重试能定稿。测试早读的终态后续撤销时历史保留，先前没有读到则
  不补造；证明游标无缓存时可靠、换对象或确认导入重排时不沿用旧位置作覆盖。
- `TestOpenCodeScanYieldsToOtherClients`。真实 T2 接线，文件来源分别在首轮今日发布后追加现有日志、创建
  新日志；逐一验证有显式等待、只有文件变化及持续等待过多个时片。长任务含首次导入、强制重放、旧会话
  突然进入正文读取及仅头部/当前定稿。验证等待受实际安全单位约束，预算与归属记录在证据；其他端新事实在
  OpenCode 历史全部结束前出现。OpenCode 同样获得公平进度；不靠外部新请求推进后继。App 取消和仍有
  CLI 请求时，按 T2 [OpenCode 用量义务](../incremental-ingest/architecture.md#回执与取消)检查同一
  RequestID 的交接、重连、取消与维护排空：含用量域一律等待 accepted 后首个冻结的历史代结束，
  更晚的代不延长；只等用量域也不会先收到旧轮的部分终态。通常条件下两轴成功各一次，不因软让出抬高任何成功时间。
- `TestOpenCodeScanReusesUnchangedMembers`。2,400 会话合成 12 万条首次已完整后，向其中一个会话追加一条。
  校验这是一个**新历史代**，已完成的其余成员以旧收据绑定本轮令牌后归入新覆盖，正文解码和当前投影行写入仅来自变化的会话；完全无变化的后继轮两项均为 0。
  另测压缩原位完成、消息删除、会话删除、旧备份原位恢复、换库、取消/重开及强制重放，确认变化成员不误跳过。
- `TestOpenCodeScanResumeAndColdRead`。跨 R1/R2 的两成员导入，R1 完成 A，只写 B 首页；R2 用 A 收据确认
  新令牌不重读正文，B 继续并达成完整。拒绝把旧轮令牌、换对象或错登记的收据用作证明。另测首次首页写入
  非可见来源行、暂停后冷读四态仍 unconfirmed 但 OpenCode 附带有效的已计历史和当前待处理；
  从上次不可用恢复有有效收据时可解释为恢复，故障新确认撤销覆盖。删除从未定稿的占位仅经完整名单裁决。
- `TestOpenCodeScanRetainedAndRetryStates`。定稿 A/B 后历史先入仍活跃的新消息 C，旧留存、值和时刻不变；
  期间更正也只能影响历史。确定删掉消息后下次定稿才纳入当代留存；确认整会话缺席时在同一事务固化全部已提交历史，已定稿和从未定稿两条路径都要测。一轮高负载超时保持 pending，之后成功；
  三次独立失败且能证明大规模才出限，低频复核、截短、强制刷新和换库分别验证。
- **规模接线。** 多会话均摊至少 21 万条，同投影口径越过旧 20 万行与 64 MiB；普通单会话集中至少 6 万条；
  大量短会话至少 2 万个；另以注入预算验证极端会话长期不能定稿仍能交付整个历史范围。前两类实际规模
  不得借极端限制验收。输出源页和定稿视图的 P95/最长、堆峰值、暂存量、真实核心写入与等待、历史和定稿
  观察时间；SQL 独立对照五列及数量。重启、再写一笔、无变化重扫和时片续跑要验证没有总量变化或停滞；
  单个页超时缩页、最小页持续超时不挡健康范围，已提交历史与最后定稿不丢。
- 每个轴做真正的取消、回滚、重启、不可读、空范围、文件替换；便携备份验其不会把旧对象进度恢复为新证据。
  任务 1/2 的 WAL、格式、权限/隐私、零成员、父边界用例，任务 3 的准入/定序用例，均在新链路复验。
  有缺列、无日期、模型同名和等长晚写的白名单投影回归。验证所有已发布结果不从未切换的暂存源读取。

### 4. `reconcile-projection`

本轮验收增加：只依当前定稿的规范行算 C/A；历史五列只参与留存和历史展示。测试还原较小旧值时当前差额与历史无关、缺席与无法定稿区分。

- 文件：`internal/usage/opencode_reconcile.go`、同名 `_test.go`；
  按 T2 提供的发布事实查询，不单独开生产写入口或占迁移号。
- 依赖：任务 2–3a，T2 可读当前清单和持久事实。
- L2 定向：`scripts/run-go-test.sh ./internal/usage -run '^TestOpenCodeReconcile'`。
  用独立手算向量核对逐行逐列、稳态零、正/负/混合差、空值、未知列、同名项目及模型、
  项目净抵消、留存子集、合格压缩无日期及溢出；`C` 与 `A` 取自同一个定稿视图，尚未定稿的会话差额为未知；断言从未把累计、差额或留存量
  再加入当前对账，也未移入综合聚合。

### 5. `combined-usage`

本轮验收增加：综合用量只读历史账本及历史覆盖；新增历史范围完整但当前 `session_view_limit` 的正对照，并验证历史水位定序与价格派生。

- 文件：`internal/usage/usage.go`、`session_usage.go`、`presentation.go` 的消费接口，
  `internal/usage/request_pricing.go` 的 InvocationPricing 和
  `catalog_pricing.go` 的 evaluateCatalog（含早退与缺价），`pricing_report.go`、`presentation_pricing.go`、`projected_events.go`
  的身份折叠/分区接缝，以及 `internal/usage/opencode_report.go` 和同名 `_test.go`。
  本任务提供独立综合用量客户端准入；不扩 `sessionorigin` 或信号客户端枚举。
- 依赖：任务 2–3a 与 T2 已发布事实；和任务 4 不共用生产文件。
- L2 定向：`scripts/run-go-test.sh ./internal/usage -run '^TestOpenCodeCombinedUsage'`。
  摘要、期间、会话、旧/新日桶、全端/单端、全量和分区投影对照；五列中推理不
  重复。用两个 OpenCode Provider 的同名模型，一端有可信目录价而无实付依据，
  另一端缺价；核对 Token 行、映射、缺价原因/次数、分区重读、CLI/桌面价格行标识及
  覆盖。以[合成费率](architecture.md#费用沿用现行规则)核对两笔 76+39 和一笔缺价 115，
  调用对象到全量/分区折叠均保留三元键，字符串缺价清单按限定名去重。单端和 All
  显示成本小计 0.23/0.83，实付已知小计 0/0.60，完整实付均未知。保持现有三端键，
  无日期压缩不虚填。同期项目数和有界安全标签按已证关系从留存账本去重投影。

### 6. `cli-reconcile`

本轮验收增加：核对 JSON 两个来源状态及各自时间，文本的预读中、长期无法定稿、缓存与缺库各能区分；当前未知输出 null 或 n/a。
按[当前定稿与当前缺席第 4 条](architecture.md#当前定稿与当前缺席)补齐共享扫描请求与调度接线：显式刷新携带稳定的重放代，同一请求最多立即重试一次；调度器给出正向的独占证明；普通查询和 `--no-scan` 不绕开退避。上述两项接线完成后，由本任务打开 OpenCode 默认采集入口（在默认格式注册表登记 `FormatOpenCodeSQLite` 并启用 `clientDatabases` 返回 OpenCode 容器槽，同步更新原默认关闭守卫用例）；未完成这两项接线前不得打开默认采集入口。

- 文件：`cmd/agentdeck/main.go` 的 `newUsageCommand` 注册点、
  `cmd/agentdeck/usage_reconcile.go`、`usage_stats_layout.go`、`usage_stats_text.go`、
  `usage_stats_viewer.go`、`pricing_text.go` 的 mappingSummaryFields 和
  `usage_family_text.go` 摘要接缝，及 `usage_reconcile_test.go`、`usage_stats_open_code_test.go`、
  定向 Darwin PTY 用例（复用现有终端测试接缝）；
  `internal/scanruntime/scanruntime.go`、`internal/scanruntime/serving.go`、`internal/scanruntime/opencode_scan.go`（扫描请求重放代、调度器独占证明及默认容器入口）及测试
  `internal/scanruntime/scanruntime_test.go`、`internal/scanruntime/sweep_requests_test.go`、`internal/scanruntime/opencode_scan_test.go`、`internal/scanruntime/opencode_scan_worker_test.go`；
  以及 `internal/ingest/format.go` 与 `internal/ingest/opencode_snapshot_test.go`（默认格式注册）。
  普通、JSON 和交互共用用量准入，OpenCode 单端绕过工作信号查询；
  保持 `usage signals` 和 `internal/usage/signals_report.go` 的客户端准入。
- 公共文档交接（由任务 10 统一落笔）：见[任务 6 公共契约条款稿](#任务-6-公共契约条款稿)。核对[cli-manual.md 命令表](../../specs/cli-manual.md#L521-L528)和
  [读取根](../../specs/cli-manual.md#L529-L541)。`usage scan` 增列 OpenCode，
  写明仅读 `$HOME/.local/share/opencode/opencode.db`，不读 `XDG_DATA_HOME` 改道位置；
  补 `usage reconcile` 必选客户端、分组、过滤、分页、`--no-scan`、文本与 JSON 示例。
  在[报表说明](../../specs/cli-manual.md#L693-L719)、[Provider 说明](../../specs/cli-manual.md#L727-L745)
  与[交互及活动](../../specs/cli-manual.md#L769-L784)区分 stats 四端、signals 原三端及
  单端无工作信号的表现。仅 `--client opencode --provider <id>` 精确匹配原生 ID，
  原有运行时名称语义保留。
  cli-design.md 的[产品范围和计量目标](../../specs/cli-design.md#L19-L42)、
  [命令总览](../../specs/cli-design.md#L193)、[行式报表范围](../../specs/cli-design.md#L1334-L1339)、
  [来源和准入](../../specs/cli-design.md#L1381-L1387)、[客户端边界](../../specs/cli-design.md#L1611-L1612)、
  [扫描与只读报告](../../specs/cli-design.md#L1832-L1846)、[统计、信号和筛选](../../specs/cli-design.md#L2226-L2311)
  及[模型活动](../../specs/cli-design.md#L2371)。写清五列、留存和对账口径，勿将
  OpenCode 列作 JSONL、会话正文、工作信号、Hook、Provider 切换或订阅来源。
- 依赖：任务 4–5 与最终 CLI UX 评审通过。
- L2 定向：`scripts/run-go-test.sh ./cmd/agentdeck -run '^TestUsage(ReconcileOpenCode|StatsOpenCode|SummaryOpenCode)'`。
  扫描与注册接线按 L3：`scripts/run-go-test.sh ./internal/ingest -run '^Test(OpenCode|FormatRegistry)'` 与
  `scripts/run-go-test.sh ./internal/scanruntime -run '^TestOpenCodeScan'`，两包各以 `-race` 重跑；
  请求重放代与独占证明的新用例须落在该选择器内。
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
  对账核对缺库、不可读均不能报告当前空库，保留原时间、原因和已有历史；换成另一份
  可读库时显示新库的当前值，旧库用量列入留存。综合报表与原端对照既有扫描及存储模式下的文本与 JSON 告警；
  支持 `--no-scan` 的命令不触源。对照命令帮助、参数正反例与同一夹具的 text/JSON
  逐项核对本任务交给任务 10 的手册与规格条款稿，包括 scan 四端、标准根及任务 1 改道负例、reconcile 示例、
  stats 可用、signals 拒绝和同名模型按 Provider 分开。正式手册及规格由任务 10 核对；
  执行 `python3 scripts/check-docs.py`。

#### 任务 6 公共契约条款稿

正式手册与规格由任务 10 落笔。下文按落点列出。带「核对」的句子注明对应用例，用例均在 `cmd/agentdeck`。

##### `docs/specs/cli-manual.md`

###### 命令表

`usage scan` 行改为：

> 增量扫描本地 Codex、Claude（含 compact 伴随记录）、Antigravity 和 OpenCode（macOS）用量来源

新增一行：

> | `usage reconcile` | 对照 OpenCode 数据库自己保存的全历史累计与仍在库中的消息明细，并另列已从库中删除、但已计入的留存用量 | `--client`、`--group-by`、`--project`、`--session`、`--page`、`--limit`、`--no-scan` | `--client opencode` 必填，其他客户端按参数错误拒绝；`--group-by` 为 `project`（默认）、`session`、`provider`、`model` 或 `day`；`--page` 从 1 起，默认 1；`--limit` 为 1–200，默认 20；`--no-scan` 只读已存结果，不打开 OpenCode 数据库 | `agentdeck usage reconcile --client opencode --group-by session` |

`usage stats` 行补一句：

> `--client opencode` 可用，但没有工作信号。

核对：`TestUsageReconcileOpenCodeArguments`、`TestUsageStatsOpenCodeKeepsOtherClients`。

###### 客户端与读取根

原句「`usage stats|signals --client` 接受 `codex`、`claude`、`antigravity`」拆成两句：

> `usage stats --client` 接受 `codex`、`claude`、`antigravity`、`opencode`。`usage signals --client` 接受前三个，传入 `opencode` 按参数错误拒绝，退出码 `2`。

新增 OpenCode 段：

> OpenCode 只读取 `$HOME/.local/share/opencode/opencode.db`，不读 `XDG_DATA_HOME` 改道后的数据库。读取以只读方式进行。库缺失时不报错，已计用量保留。升级前的旧状态可用 `--no-scan` 读取，显示没有缓存，不触发升级。数据库内的提示词、标题和项目路径不写入 AgentDeck，也不输出。OpenCode 来源目前只在 macOS 上读取。

核对：`TestUsageReconcileOpenCodeStandardRootOnly`、`TestUsageReconcileOpenCodeOlderState`、`TestUsageReconcileOpenCodeSourceStates`、`TestUsageReconcileOpenCodeJSON`。

###### 显式扫描与重试

> OpenCode 会话的当前对账若因读取超时等原因未完成，会按退避时间重试。`agentdeck scan` 与 `usage scan` 会让每个等待中的会话立即重试一次，同一次请求不会重复重试。`agentdeck scan --scope session` 也读取用量，因此同样重试，但命令只等会话部分完成。报表自带的扫描、`session scan`、`watch` 和 App 刷新都按退避时间等待，重启后的读取超时也不提前消耗等待中的重试。未变化的会话仍只核对头部，不重读正文。

核对：`TestUsageReconcileOpenCodeRetryDelay`；同一请求只试一次、不重读正文、`--scope session` 与重启后的退避由 `internal/scanruntime` 的 `TestOpenCodeScanRefresh*`、`TestOpenCodeScanHeadTimeoutKeepsPersistedDelay` 核对。

> `usage scan` 与 `usage rebuild` 输出的 `imported` 包含 OpenCode 新计入的用量记录，`updated` 包含被更正的记录。每条更正同时计入 JSON 的 `replaced`；与 Antigravity 相同，OpenCode 来源只经被更正的记录计入 `replaced`，重建重读未变的会话不计。来源删除后用量仍保留，`removed` 恒为 0。`files` 仍只计日志文件，不含 OpenCode 数据库。

核对：`TestUsageCountsOpenCodeCorrections`。

###### `usage rebuild` 与前台 `watch`

> `usage rebuild` 从头重读 OpenCode 数据库的全部会话。已计用量不撤回，只按来源的新值更正。数据库读不了或格式不受支持时，命令成功返回 `partial: true`，警告为 `usage_source_rebuild_failed`（读取期间来源变化时为 `usage_source_unstable`）及具体来源原因；已计用量和 watch 检查点保持原样，后续扫描会读完余下部分。数据库已不存在时与缺失的日志文件一样，不算失败。
>
> 前台 `watch` 的 `usage` 域包含 OpenCode。它按数据库文件与 WAL 的元数据判断变化，不为此打开数据库。格式不受支持或数据库消失时报告一次 `source_unreadable`，直到来源变化；其他读取失败报告 `scan_pending` 并在下一轮重试。来源没有变化时不扫描、不写库；等待重试的会话在 OpenCode 下一次变化或下一次查询时再试。`changes` 按用量记录计数，含 OpenCode 新计入和更正的记录，不计会话数或数据库数。
>
> OpenCode 未变时前台 `watch` 不重新读取它，其他来源变化、`watch` 重启，或之前运行过 `usage scan`、报表自带的扫描、`usage rebuild`，都不改变这一点。唯一例外是上次读取失败且仍需重试，此时下一轮扫描会再读。
>
> OpenCode 的检查点单独保存。扫描和重建只在数据库完整读完后更新它；仍有内容待读或读取失败时不更新。前台 `watch` 另有一种情况也会更新：数据库处于已记住的终态不可读（格式不受支持、数据库消失），报告一次后不再重试，直到来源变化。部分失败的重建不移动任何检查点。
>
> 存在 Antigravity 目录时同样如此：`usage` 与 `session` 两个域的检查点各自单独保存 Antigravity 部分，`scan`、`usage scan`、`session scan`、`usage rebuild` 与 `session rebuild` 之后，来源未变就不再扫描、不写库。旧版本留下的检查点继续有效；若旧版本的扫描已丢掉其中的 Antigravity 部分，升级后首轮多扫描一次。
>
> `--domains usage` 的各轮扫描不打开也不创建会话数据库。唯一例外是首轮之前：旧版本状态需要升级时，与其他写命令一样完成升级，这时可能读取或升级已有的会话数据库，但不会新建。

核对：`TestUsageRebuildReadsOpenCode`、`TestUsageRebuildKeepsUnreadOpenCode`、`TestWatchReadsOpenCode`、`TestWatchRetriesUnreadableOpenCode`、`TestWatchCheckpointOutlivesScans`、`TestWatchReadsOnlyChangedOpenCode`、`TestWatchCheckpointKeepsAntigravity`、`TestOpenCodeScanHeldRebuildGoesOn`、`TestOpenCodeScanSettlesWatchFingerprint`。

###### `doctor` 与健康状态

> 最近一次扫描读不了 OpenCode 数据库时，`doctor` 与 App 健康列表显示 `source_unreadable`，`resource` 为 `opencode_db`，`reason` 说明原因，格式不受支持时为 `opencode_unsupported_schema`。不显示文件路径。重新读完数据库后消失。从未有过数据库不算问题。

核对：`TestOpenCodeSourceFailureReachesHealth`、`TestOpenCodeScanFailureIsKeptForHealth`、`TestHealthVocabularyMatchesTheDesktopFixture`。

###### `usage reconcile` 说明（新小节）

> 项目与会话分组列出五列 Token：Input、Output、Reasoning、Cache read、Cache write。每列有三个数：
>
> - `Database total`：OpenCode 为该会话保存的累计。
> - `Attributed`：仍在库中、已完成且可归属的消息合计。
> - `Difference`：前者减后者。正数带 `+`，负数带 `-`。它不是漏计量，也不加入任何用量总数。
>
> `Retained usage` 是消息或会话从库中删除后，AgentDeck 保留的已计用量，单独列出，不参与差额。`provider`、`model`、`day` 分组只列 `Attributed`。模型行写成 `provider/model`，不同 Provider 的同名模型分行。日期按本机时区。
>
> `--project` 与 `--session` 接受原生 ID，也接受 JSON 中的完整限定 ID。原生 ID 对应多个对象时按参数错误拒绝，需改用限定 ID。先筛选，再分组和排序，最后分页。没有匹配时退出 `0`，显示 `No matching rows on this page.`。
>
> 标题下依次是历史覆盖与当前对账两个状态，各有自己的时间。会话暂时无法对账时，当前各列为 `n/a`，上次完整对账的数值以 `Cached …` 另列并带时间。数据库缺失、不可读或格式不受支持时同样如此，不会显示成空库。
>
> `--no-scan` 没有核对来源，因此各分组的当前数值也是 `n/a`，已存数值以 `Cached …` 另列。上次扫描确认为空库时也不显示 `No OpenCode usage in this database.`，只显示 `Stored results` 与 `No matching rows on this page.`；该空库文案只用于本次扫描刚确认的结果。已确认从库中消失的会话仍显示 `Source row not present` 与留存用量。

文本示例（合成数据，非终端输出；完成扫描后的当前结果）：

```text
$ agentdeck usage reconcile --client opencode --group-by session
OpenCode usage - All history - Session
History coverage: complete | 2026-08-18 07:00:00 America/Los_Angeles
Current reconciliation | Checked: 2026-08-18 07:01:00 America/Los_Angeles

session-02 (Project Alpha | project-01)
Token column        Database total   Attributed    Difference
Input                          120          100           +20
Output                          19           24            -5
Reasoning                        3            3             0
Cache read                      64           64             0
Cache write                      0            0             0
Comparison: mixed
Checked: 2026-08-18 07:01:00 America/Los_Angeles
Retained usage (separate): Input 25; Output 4; Reasoning 0; Cache read 10; Cache write 0
Coverage: 0 pending, 0 unattributed, 0 without a usage date

Difference = database total - attributed.
Coverage: 0 pending, 0 unattributed, 0 without a usage date
Page 1 | 1 result
```

同一数据加 `--no-scan --group-by model`：

```text
$ agentdeck usage reconcile --client opencode --group-by model --no-scan
OpenCode usage - All history - Model
History coverage: complete | 2026-08-18 07:00:00 America/Los_Angeles
Stored results | Sources were not scanned (--no-scan).
Current reconciliation unavailable: Sources were not scanned (--no-scan).
Attributed only
Current attributed: n/a
Last complete reconciliation | 2026-08-18 07:00:00 America/Los_Angeles
Cached provider-a/model-x  Input 40  Output 10  Reasoning 2  Cache read 24  Cache write 0
Cached provider-b/model-x  Input 60  Output 14  Reasoning 1  Cache read 40  Cache write 0
Coverage: n/a pending, n/a unattributed, n/a without a usage date
Page 1 | 2 results
```

彩色终端用 `—` 与 `·` 作分隔，无色输出用 ASCII。少于 80 列或表格放不下时逐列堆叠，不截断 ID。

JSON 示例（`--group-by model --no-scan` 的 `data`）：

```json
{
  "source": {
    "state": "cached", "reason": "no_scan", "cached": true, "as_of": "2026-08-18T14:00:00Z",
    "history_coverage": {"state": "complete", "as_of": "2026-08-18T14:00:00Z"},
    "reconciliation": {"state": "unavailable", "reason": "no_scan", "as_of": null, "snapshot_as_of": null, "pending_count": null, "unavailable_count": null}
  },
  "group_by": "model",
  "filters": {"client": "opencode"},
  "page": 1, "limit": 20, "total_rows": 2,
  "coverage": {"pending": null, "unattributed": null, "without_usage_date": null},
  "rows": [
    {"provider_id": "provider-a", "model_id": "model-x", "attributed": null, "last_snapshot": {"as_of": "2026-08-18T14:00:00Z", "attributed": {"input": 40, "output": 10, "reasoning": 2, "cache_read": 24, "cache_write": 0}}},
    {"provider_id": "provider-b", "model_id": "model-x", "attributed": null, "last_snapshot": {"as_of": "2026-08-18T14:00:00Z", "attributed": {"input": 60, "output": 14, "reasoning": 1, "cache_read": 40, "cache_write": 0}}}
  ]
}
```

> `command` 为 `usage.reconcile`，时间固定 UTC。`source.state` 取 `current`、`cached`、`absent`、`unsupported`、`unavailable`、`not_scanned`。有旧结果时为 `cached`，`reason` 说明原因：`no_scan`、`scan_incomplete`、`missing`、`unreadable`、`unproven`、`opencode_unsupported_schema`。`cached` 时各行的当前数值为 `null`，旧值与时间在该行的 `last_snapshot`；项目行的快照是各会话最后定稿之和，另有 `retained_as_of`。Provider、模型、日行只在有旧值时才有 `last_snapshot`。未知数值为 `null`，不写成 `0`。`rows` 始终是数组。扫描失败时 `partial: true` 并带 `scan_incomplete`；历史未读全时带 `source_coverage_partial`。单个会话无法对账不算 `partial`。

核对：`TestUsageReconcileOpenCodeText`、`…JSON`、`…LastSnapshot`、`…MixedScope`、`…SourceStates`、`…FiltersAndPages`、`…Widths`、`…Streams`。

###### 报表、Provider 与活动

> OpenCode 计入 `usage summary`、`usage stats` 与 `usage sessions`。它的 Provider 是客户端记录的原生 ID。`usage stats --client opencode --provider <id>` 按原生 ID 精确匹配；其他客户端和未限定客户端时，`--provider` 仍是运行时 Provider 名称。模型行、映射行与缺价行写成 `provider/model`，同名模型不合并，一侧缺价不影响另一侧。JSON 另有 `provider_id`。
>
> OpenCode 没有工作信号。`usage stats --client opencode` 的文本在 `WARNINGS` 显示 `Work signals unavailable for OpenCode.`；JSON 没有工作信号，也不带描述信号会话范围的 `session_selection`，`warnings` 含 `work_signals_unavailable`，不因此标记 `partial`；交互视图在 `COVERAGE → WARNINGS` 的详情里显示同一句。`--activity` 仍须与 `--model` 同用，OpenCode 模型显示 `Tool activity unavailable for OpenCode.`，多个 Provider 有同名模型时也只显示一次。未限定客户端时，工作信号只统计原三端。

核对：`TestUsageStatsOpenCodeText`、`…JSON`、`…Interactive`、`…MissingPriceKeys`、`…KeepsOtherClients`、`TestUsageSummaryOpenCode`。

##### `docs/specs/cli-design.md`

- **产品范围与目标**：OpenCode（客户端 ID `opencode`，显示名 `OpenCode`）只加入本地用量与计价。它不是 JSONL 来源，不加入会话正文与搜索、工作信号、Hook、Provider 切换、`run`、`shell` 和订阅额度。
- **命令总览**：`agentdeck usage scan|summary|stats|signals|reconcile|sessions|diagnose|rebuild`。
- **行式报表范围**：`usage reconcile` 用行式文本，不用 ASCII 网格。不截断，宽度不足时堆叠。
- **来源和准入**：唯一来源是 `$HOME/.local/share/opencode/opencode.db`，只读打开，不接受改道位置。需要文件创建时间作对象证明，目前只有 macOS 提供。
- **客户端边界**：`usage stats` 四端，`usage signals` 三端。
- **扫描与只读报告**：`scan` 与 `usage scan` 是用户的显式刷新，请求 ID 作为重放代：每个等待中的会话在一次请求内最多立即重试一次，进程中断后续接也不再加一次。`scan --scope session` 的用量部分同样如此，调用方只等会话。隐式扫描遵守退避。`--no-scan` 不打开来源，已存数值只作旧快照。
- **重建、watch 与诊断**：同上文「`usage rebuild` 与前台 `watch`」及「`doctor` 与健康状态」。一次重建分配新的重放代并持久保存，中断或失败后由后续扫描在同一代内读完，不重复读取。Foreground Watch 一节「只在来源变化后打开写库」不变，会话重试到期不算来源变化。`--domains usage` 的旧状态升级例外沿用「No round of `watch --domains usage` opens…」一段的原文，不改。
- **计数**：`replaced` 一段（`cli-design.md` 的 `usage scan`/`usage rebuild` JSON 计数，手册计数表）把「an Antigravity source adds to it only through updated events」扩为包括 OpenCode。同段“强制重建的 Codex 与 Claude 来源计入 `replaced`”原文不变，代码已与它一致（`TestRebuildCountsCheckpointedSourcesAsReplaced`）。
- **统计、信号和筛选**：同上文「报表、Provider 与活动」。
- **对账口径**：五列为 Input、Output、Reasoning、Cache read、Cache write，按 OpenCode 原始列，不按计价口径合并 Reasoning。`Difference = Database total − Attributed`。留存独立，不进差额。对账数值不进入任何综合总量和金额。
- **模型活动**：OpenCode 模型没有工具明细，显示不可用，不显示 0 次。

#### 评审与复评修复范围

范围补充（R5-01 评审与复评修复）：打开默认采集入口后，本任务同时负责 OpenCode 的全量重建、前台监视与来源健康，并收敛与之共用的检查点和重建计数。

- `agentdeck usage rebuild` 用任务 3a 的分段重放从头重读 OpenCode 数据库。失败时返回 `partial` 与来源原因，保留旧事实和 watch 检查点，后续扫描读完同一重放代；数据库不存在不算失败。
- `usage scan` 与 `usage rebuild` 的 `imported`、`updated` 包含 OpenCode 用量记录，每条更正同时计入 `replaced`；`removed` 恒为 0，`files` 不含数据库。
- 前台 `agentdeck watch` 的 `usage` 域按主库与 WAL 元数据观察 OpenCode，经分段入口写入。已有可用且已确认的 OpenCode 指纹时，稳态元数据未变就跳过读库，包括重启后只有其他来源变化的情况。上次读取失败且仍需重试时继续读库。`changes` 按新计入和更正的用量记录计数。等待重试的会话在 OpenCode 下一次变化或下一次查询时再试。
- OpenCode 的检查点单独保存。扫描与重建只在数据库完整读完后更新；前台 `watch` 还会在确认已记住的终态不可读（格式不受支持、数据库消失）后更新，报告一次即停。普通扫描与重建不得使其失效，部分失败的重建不移动任何检查点。
- 并入：Antigravity 部分在 `usage` 与 `session` 两个域的检查点中同样单独保存，普通扫描与重建不得覆盖。具有可用且已确认的来源指纹时，稳态重启 `watch` 不触发扫描，也不写检查点或库存。完整的旧单键检查点可直接参与比较，稳定时静默兼容。旧单键已经丢失 Antigravity 片段时，首轮只为补确认扫描一次，之后按稳态判断。
- 并入：强制重建从头重读的已有 Codex 与 Claude 来源按 `cli-design.md` 计入 `replaced`，来源首次读取不计。只改计数条件，不改契约。
- `--domains usage` 的各轮扫描不打开会话数据库；唯一例外是首轮之前的旧状态升级，与主契约一致。App 的 FSEvents 监视仍归任务 9。
- `--no-scan` 与扫描失败时不得把已存的空库当作当前空库陈述。
- 最近一次扫描的 OpenCode 数据库故障持久保存，进入 `doctor` 与桌面健康；`opencode_db`、`opencode_unsupported_schema` 在 Go、共用夹具和 Swift 词表同步登记。托管原生须实际执行 `DesktopWireTests/testEveryHealthValueGoEmitsDecodesUnchanged`、`DesktopWireTests/testHealthCheckPrivacyAssertions`、`MenuBarViewModelTests/testUnreadableSessionFilesShowLocationAndReasonInBothLanguages`。
- 增加文件：`internal/scanruntime/{held_databases,receipts}.go`、`internal/store/source_failures.go`、`internal/usage/{usage,opencode_reconcile,claude_model_calls}.go`、`internal/sessionorigin/reducer.go`、`internal/ingest/opencode_snapshot.go`、`internal/doctor/vocabulary_test.go`、`desktop/fixtures/v1/health-vocabulary.json`、`apps/macos/AgentDeckShared/DesktopWire.swift`、`apps/macos/AgentDeckApp/{DesktopCopy.swift,Localizable.xcstrings}`、`apps/macos/AgentDeckAppTests/MenuBarViewModelTests.swift`，及测试 `cmd/agentdeck/{usage_open_code_sources,watch_antigravity_checkpoint,antigravity,antigravity_acp}_test.go`、`internal/scanruntime/{held_databases,opencode_scan_refresh}_test.go`、`internal/usage/{rebuild_counts,no_withdrawal}_test.go`、`internal/ingest/adaptertest/{fixtures.go,contract_test.go}`。
- 增加文件（托管 CI 修复）：`internal/store/store.go`、`internal/doctor/{doctor,launchservices}.go`，及测试 `internal/store/watch_checkpoint_test.go`、`internal/doctor/launchservices_test.go`、`cmd/agentdeck/{main,ownership_packages_acceptance}_test.go`、`internal/scanruntime/{opencode_scan_page_change,round_recovery,state_isolation}_test.go`。扫描、各域前台 `watch` 与扩展同步在没有对应来源时不写空设置、不推进订阅投影修订号；检查点经同一事务结算，来源消失后清空已存的值。测试中的 App 登记检查改用替身，真实登记检查仍由专门用例覆盖。
- 增加定向：`scripts/run-go-test.sh ./cmd/agentdeck -run '^Test(OpenCodeSourceFailureReachesHealth|UsageRebuild(Reads|KeepsUnread)OpenCode|UsageCountsOpenCodeCorrections|Watch(Reads|RetriesUnreadable|ReadsOnlyChanged)OpenCode|WatchCheckpoint(OutlivesScans|KeepsAntigravity))$'`、`scripts/run-go-test.sh ./internal/usage -run '^Test(RebuildCounts|Claude(NoWithdrawalReplay|Replay)|.*Conformance)'`、`scripts/run-go-test.sh ./internal/doctor ./internal/sessionorigin ./internal/ingest/adaptertest`。`internal/scanruntime` 与 `internal/ingest` 的新用例落在原选择器内。
- 任务 10 按[任务 6 公共契约条款稿](#任务-6-公共契约条款稿)更新两份公共文档的 rebuild、watch、扫描计数与健康说明，并做四端组合验收。

### 7. `desktop-usage-wire`

本任务交付 Go 侧公开 v1 字段、编码与共用夹具；混合态夹具含 1 个正常、1 个待处理、1 个确认超限会话，两类计数各为 1，历史完整时 All 的历史 partial 为假。Swift 解码及旧版 v1 缺字段的原生兼容归任务 9。

- 文件：`internal/desktop/{desktop,serving_cache}.go` 的公开用量编码接缝及
  `internal/desktop/{opencode_usage,session_scope}_test.go`，`desktop/fixtures/v1/` 的 OpenCode 公开合成夹具。
  T2 当前投影任务提供内部状态读口，任务 5 提供已计历史与价格投影。本任务负责 Go 编码和金标，
  收束 DTO、范围以及允许的元数据；既有 Swift/Widget 源码、原生断言和会话 scope 生产名单不纳入修改。
- 公共文档交接（由任务 10 统一落笔）：[cli-design.md 桌面 v1](../../specs/cli-design.md#L3121-L3152)、
  [cli-manual.md 桌面投影](../../specs/cli-manual.md#L1480-L1494)。明确用量和计价
  增加 OpenCode，缺范围、真空与部分覆盖分开；会话索引、工作信号、会话范围和
  Widget 会话摘要保持原名单及适用的 12 项批次。由本任务用下列 Go 选择器核对公开字段和生产者名单，
  任务 9 消费同一夹具核对原生名单。执行 `python3 scripts/check-docs.py`。
- 依赖：任务 5、T2 同代发布及[四态查询](architecture.md#桌面-v1-范围准入)、
  T5/T7 装配边界确认。须能从另一进程同时看见失效、覆盖终态及修订。
- L2 定向：`scripts/run-go-test.sh ./internal/desktop -run '^TestOpenCodeDesktopUsage'`。
  本项从扫描提交验证新负载，文件事件到扫描请求的前置入口和串联验收由任务 9 负责。
  验证 Today/历史发布等同全量 oracle，旧没有 scope、真空、有旧数据且源失败、
  混合覆盖、模型维度、观测不被其他端刷新，以及 App Group 白名单和大小。
  固定时钟和原三端数据，比较从未登记且无库时新旧 v1 字节，断言用量、计价、
  小计均无新端条目，All 与全局覆盖不变。另出已登记后缺源保留旧值、已登记且
  当前真空为零两组 fixture，分别验证 Today 和历史。与任务 5 共用投影名单接缝。
  在上述 Go 选择器内新增 `TestOpenCodeDesktopUsageZeroThenMissing` 和
  `TestOpenCodeDesktopUsageMixedReconciliation`，按
  [现有生产者比对方式](../../../internal/desktop/fixtures_test.go#L26-L65)生成并逐字节校验
  `desktop/fixtures/v1/snapshot-opencode-zero.json`、`snapshot-opencode-missing.json` 和
  `snapshot-opencode-reconciliation-mixed.json`。旧无 OpenCode 范围沿用原 v1 夹具。
  同日同状态根，Codex 有事件、其余域与旧端完整，先成功扫空库再移走库并完成扫描。
  比对公开 v1 完整负载：首次 partial 为假且期间和小计均有零；随后 partial 为真、
  有 `source_coverage_partial`，该端各族不可用、空数组、无计价范围和零小计。
  同验不可读、缓存命中、Today 及完整 serving 路径（Today 可另有告警），
  另以今日空、近七日有留存验证仅省略失效零、历史保留一次，健康端和 All 不减。
  **OCS-R7-F1** 在同一选择器内，另将 A 换为能正常打开的另一份库。扫描照常提交有效覆盖，
  v1 不带该端的 partial 和告警，A 的昨日用量仍计入七日、三十日合计，新库用量各计一次。
  登记与覆盖证据不匹配、查询超时或修订冲突独立验证，不能写成已提交失效或推断真零。
  对照夹具固定同日、同一健康 Codex 和相同事件，分别让 Claude 与 OpenCode 来源
  不可读且覆盖已提交为部分。比较新完整 serving 的 partial、覆盖告警、无数据时
  的不可用范围及健康端和有证历史；按[范围准入](architecture.md#桌面-v1-范围准入)
  单验 OpenCode 省略失效零期间与小计，不要求旧端占位小计逐字相同。
  另用同一对照夹具在仅提交覆盖变化、旧完整文件仍有效时冷读，核对两端均沿用
  原发布 ID、stale 判定与原嵌套负载的用量字段；新完整文件成功替换后读到新覆盖。
  供应 App 专用期间项目摘要、基础模型和计价行的兼容限定名、同行可选原生字段；
  App Group 不含项目摘要。每种投影均测试价格开启和缺投影回退、仅 OpenCode
  两行进入 All 前四、分隔符冲突、各 115 和总量 230，定价投影小计 0.23/0.83 与
  Provider 已知小计 0/0.60 分离。`session_scope_test.go` 的 `TestOpenCodeDesktopUsageKeepsSessionScopeContract`
  在全端今日固定代际核对合法 12 项及其它客户端字段，原生可读性由任务 9 验证。

### 8. `menubar-usage`

本任务负责菜单栏界面验收。用任务 7 的混合态夹具和任务 9 先交的 App 模型，在 Health 检查列表之后按
MB-OC-MIXED 核对 OpenCode 前缀、中英文全文和底栏提示表现。健康端与 All 历史时效独立。

- 文件：`apps/macos/AgentDeckApp/{MenuBarSurfaceView,MenuBarPanelViews,SessionScopeController}.swift` 的用量、
  会话面板、接入和显示，以及 `apps/macos/AgentDeckAppTests/MenuBarPanelTests.swift`。与 T5 串行写同一窗口文件。
  共用 Swift 解码、`MenuBarViewModel.swift`、App 双语键和 Health 提示判断由任务 9 交付；本任务消费其结果，
  核对真实面板、说明位置与底栏显示。不改 Provider 切换和 T7。
- 公共文档交接（由任务 10 统一落笔）：[cli-design.md 共用客户端筛选](../../specs/cli-design.md#L3329-L3330)、
  [适用面板](../../specs/cli-design.md#L3352-L3362)、[面板内容](../../specs/cli-design.md#L3378-L3405)
  和 [cli-manual.md 筛选说明](../../specs/cli-manual.md#L1589-L1593)。按 T5 合入后的
  420 pt 窗口写 All、Codex、Claude、Antigravity、OpenCode；用量会话可读，来源和
  工作信号不可用。对照下列面板断言核对五项共用筛选与独立额度名单，执行
  `python3 scripts/check-docs.py`。
- 依赖：任务 7 的 Go 编码及公开夹具、T5 的 420 pt 基线及菜单栏最终 UX 评审。任务 9 先交共用
  Swift 解码、独立用量名单、`provider_id` 和 App 模型/文案这一接缝，任务 8 随后验收界面。
  不等待任务 9 的 Widget 及文件事件全部收口，任务 9 的接缝也不依赖任务 8。
- L2 定向：上述 XCTest 命令分别用 `target=AgentDeckAppTests/MenuBarPanelTests/testOpenCodeUsageScopes` 和
  `target=AgentDeckAppTests/MenuBarPanelTests/testOpenCodeReconciliationNoteInHealthDetail`。
  后者在 OpenCode 和 All 的既有说明区验证 MB-OC-MIXED 的完整中英文文本，在其他筛选验证省略；仅有该说明时
  底栏不显示橙点，按钮可访问名称不含 `DesktopCopy.healthAttention` 对应的本地化文本。任务 9 验收模型的判定与既有告警的优先级。
  `testOpenCodeUsageScopes` 核对五项、现有回退、金额/覆盖与缺卡、期间与 Health 返回；确认 OpenCode 不发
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

本轮验收增加：复用任务 7 的 WD-OC-MIXED 混合态夹具。OpenCode 量级和构成大号在页脚区域显示紧凑对账计数，小号和中号只把计数追加到读数或不可用原因的辅助功能说明。来源观测时间在大号及中号构成可见，在其余小、中号只进入辅助功能说明。特大对比只在 OpenCode 行显示紧凑计数，有读数时放在计价覆盖副标下，无读数时放在不可用原因下；来源观测时间在端名下。省略零项，均为零或名单未知时省略计数。

第二段范围说明：除 Widget 用量分支外，本段按用户确认的原型与登记图，把量级、构成、可信度、节律、对比五类卡的无读数状态、页脚、图例、金额标记和计数位置对齐到原生实现，并补上随时间变化的时间线条目与老化档位重载。`internal/telemetry` 两条不稳定接收器用例的仅测试修正也并入本段。

第四段范围说明：Codex 会在会话期间一直打开会话文件，Claude 何时关闭没有公开说明；写入方不关闭文件时，目录级文件事件不报告写入，菜单栏和 Widget 要等文件关闭或其他来源变化才更新。这是 main 上的既有行为。用户 2027-01-01 裁定「本版在 T3 里一并修 (Recommended)」，把第三段给 OpenCode 数据库加的文件级监听用到 Codex 与 Claude 的活跃会话文件上，随本专题交付。先用隔离目录里的合成写入确认问题成立，再实现。规则见[来源事件与自动刷新](architecture.md#来源事件与自动刷新)的“链接的会话目录”和“活跃会话文件”。Antigravity 不在本段范围。没有可见的文案、布局或元素变化，稳定契约由任务 10 统一落笔。

- 文件：`apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift` 的来源根和分类、
  `apps/macos/AgentDeckApp/AgentDeckApp.swift` 的监视回调接线，
  `apps/macos/AgentDeckTests/DesktopRefreshSchedulerTests.swift` 和
  `apps/macos/AgentDeckAppTests/DesktopPreferencesTests.swift`；
  `apps/macos/AgentDeckShared/{DesktopWire,WidgetClientComparison,AppGroupSnapshotStore}.swift` 的用量接缝，
  `apps/macos/AgentDeckApp/{MenuBarViewModel,DesktopCopy}.swift`、
  `apps/macos/AgentDeckApp/Localizable.xcstrings` 和 `apps/macos/AgentDeckAppTests/MenuBarViewModelTests.swift`。
  负责共用解码、菜单栏 App 模型接入、对账说明/Health 提示判断及 App 双语键；
  启动协调器、发布器和卡片语义比较沿用现有实现。
  在 `apps/macos/AgentDeckTests/DesktopRefreshCoordinatorTests.swift` 补同情形对照。覆盖
  `apps/macos/AgentDeckWidget/{WidgetSnapshot,WidgetDomain,WidgetIntents,WidgetViews}.swift` 的用量分支、
  `apps/macos/AgentDeckWidget/Localizable.xcstrings` 与 `apps/macos/AgentDeckWidgetTests/WidgetPresentationTests.swift`。
  此任务独占共用 Swift/Widget 解码与用量名单，消费任务 7 公开夹具；`DesktopSessionScopeSelectionV1.clients`、
  `WidgetSessionScopeBatch.swift` 的 12 项合同不改。在 `apps/macos/AgentDeckTests/DesktopWireTests.swift`
  验证两类名单、旧/新增用量发布与会话批次兼容，`provider_id` 参与模型及计价行身份。
  XL 比较脚注使用现有时效槽，补双语的无数量文案；额度 intents 不变。
- 公共文档交接（由任务 10 统一落笔）：cli-design.md 的 [FSEvents 来源列表](../../specs/cli-design.md#L3650-L3659)、
  [文件事件触发的有限更新](../../specs/cli-design.md#L1977-L1980)、[自动刷新](../../specs/cli-design.md#L3756-L3768)、
  [用量 WidgetClient](../../specs/cli-design.md#L3810-L3812)、
  [XL 用量比较](../../specs/cli-design.md#L3875-L3897)与[同代发布](../../specs/cli-design.md#L3899-L3910)；
  cli-manual.md 的[监视与限频](../../specs/cli-manual.md#L1680-L1691)、
  [四种用量卡选择](../../specs/cli-manual.md#L1723-L1725)和[对比读法](../../specs/cli-manual.md#L1754-L1769)。
  列出标准目录、主库、WAL、SHM、journal 和只请求来源刷新；用量枚举含 All 与四端，
  XL 固定四行取同一发布、同一期间、共享刻度，保留旧配置和缺项回退。额度卡、
  额度 intents 及会话批名单不变。用下列文件事件、配置和比较用例逐项核对。
  第四段的约定写入“文件事件触发的有限更新”“自动刷新”和手册“监视与限频”三处：
  - Codex 与 Claude 的会话在客户端保持文件打开时也触发来源刷新，不必等文件关闭；30 秒
    限频、手动刷新和额度规则不变。
  - 已经报告过的写入，在文件关闭时通常不再触发。例外：监视器记住的版本超过 1024 个时，从
    最旧的开始忘记，直到剩下 512 个；正在监视、等待打开、等待报告和刚报告的文件不在其中。
    让出监视名额后被忘记的文件，关闭时会再触发一次。多出的一次只是重复刷新，不改变用量，
    仍受限频约束。
  - 每端只对最近写入的 16 个会话文件这样做；两端链接到同一个目录时合用 32 个，一端的大量
    新会话可以占满它们。其余会话的写入，要等文件关闭、前面的会话被删除、移走或压缩而
    空出名额后由普查补上，或其他来源触发的完整刷新成功后才显示。只刷新额度不会补上。
  - `.codex/sessions`、`.codex/archived_sessions` 与 `.claude/projects` 是符号链接，或位于
    链接之后时，监视随读取器到实际位置，边界指回
    [来源根的链接规则](../../specs/cli-design.md#L1433-L1439)和[手册对应说明](../../specs/cli-manual.md#L885-L887)。
    监视与读取有两处差异：
    - 单个会话文件本身是链接时，读取器会读它，监视不跟随；目标的写入要等其他来源触发刷新
      时才显示。
    - 监视期间改指 `~/.codex`、`~/.claude` 等上级链接，或多级链接的中间一级，不会马上跟随。
      写入新目标本身不算数；要等其他已监视位置有一次实际生效的变化（重复通知被略去的不算），
      或重新开启自动更新、重启 App。
  - Antigravity 的监视不变，写入方保持文件打开时仍要等文件关闭。
- 依赖：任务 1 的 HOME 标准目录、任务 3a 的扫描入口、任务 7 的 Go 发布和公开夹具、Widget 最终标本评审。
  先交任务 8 消费的共用 Swift 解码及 App 模型/文案接缝。该接缝和本任务的 Widget/自动刷新验收
  均不依赖任务 8。App 入口文件与其他专题串行整合，沿用 T5 窗口基线和 T7 额度规则，
  不改变共用启动门控、App Group 写入时机或重载条件。
- L2 定向：上述 XCTest 命令分别使用
  `target=AgentDeckSharedTests/DesktopWireTests/testOpenCodeUsageAndSessionBatchScopes`、
  `target=AgentDeckWidgetTests/WidgetPresentationTests/testOpenCodeUsageScopes` 和
  `target=AgentDeckAppTests/MenuBarViewModelTests/testOpenCodeReconciliationNoteDoesNotRaiseHealthAttention`；
  `make check-widget-sandbox`。验证 4 用量卡及 XL 第四行、旧 widget 配置/旧快照、
  独立源失败和整文件失败、时区/老化、同刻度和金额/覆盖分离。合法旧 12 项在
  同代、同时间全部被接收；错代、缺项或 15 项仍须拒绝；旧用量发布缺 OpenCode 只
  让其范围不可用，其余端与会话批继续可读。用临时 fixture。对照同代发布及缺端
  fixture 检查规格四行、顺序和取数，核对额度与会话名单未扩，运行 `python3 scripts/check-docs.py`。
  以任务 7 三组新发布冷读 App Group，验证未登记不补行，旧 Widget 原范围完整，
  新单端和 XL 第四行缺范围时不可用，登记后失效与当前真零分开。
  Shared 选择器用 `desktopFixtureData` 核对任务 7 同日 zero/missing v1 的期间和小计，
  另验混合名册两个计数、旧版缺扩展、同代 12 项和 `provider_id`。App 模型选择器覆盖仅有对账说明时
  `healthDetail.notes` 可读、`healthAttention == nil`、`hasProblem == false`；
  已有 `source_coverage_partial` 备注单独存在或与对账说明并存，均为 warning；失败检查并存时仍为 error。
  判定继续只看已有检查严重度和由公开告警派生的原 `healthNotes`；新对账说明仅在组合展示 notes 时附加，
  不写入 `snapshot.warnings`。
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
  失效零省略和健康用量保留，成功发布后从临时 App Group 回读。换库后的入账归
  扫描端，不以事件次数代替入账断言。共用启动、发布和重载限制保持不变。

- L3，第四段活跃会话文件。均为 `AgentDeckAppTests/DesktopPreferencesTests` 下的真实文件事件用例，
  会话文件的位置与记录形状取自现有读取器的夹具，写入方保持描述符打开：
  `testHeldTranscriptWritesCountOnce` 对 Codex 与 Claude 分别核对持续写入、关闭、写完即关、
  限频与开关，间隔开的每次写入恰好请求一次；`testNewAndReplacedTranscriptsAreFollowed` 核对新会话、
  压缩与原位替换；`testMovedAndDeletedTranscriptsAreLetGo` 核对文件或目录移走、返回与删除后的
  跟随和释放；`testWatchedTranscriptsHaveALimit` 按系统实际打开的描述符核对每端 16 个、
  两端合计 32 个的上限，含大量新会话与立即关开自动更新；
  `testTranscriptsThatGiveWayCountOnce` 核对让出名额的会话关闭时不重复请求；
  `testFreshReportsAreNotForgotten` 把记住的版本数调到很小，核对普查和单个事件刚报告的文件、
  等待打开的文件都不因修剪而重复请求，等待期间的新写入仍计一次；
  `testReportsStayKnownWhenLinksLeadBack` 核对会话目录改指他处再改回后，已报告的会话关闭时
  不重复请求；
  `testFreedPlaceGoesToTheNextTranscript` 核对压缩空出的名额由其余会话补上；
  `testLinkedTranscriptFoldersAreFollowed` 核对来源根或其上级是链接时的新会话、链接改指与
  悬空目标出现；`testLinkedTranscriptFoldersInTheHomeCountOnce` 核对链接目标与 OpenCode 的流
  重叠以及链接的归档目录；`testNestedTranscriptFoldersKeepTheirShares` 核对链接目标互相包含时
  两端各自轮换、名额互不影响；`testTranscriptFoldersCanBeOne` 核对两端链接到同一个目录；
  `testArchiveWithinAnotherFolderCounts` 核对归档目录位于另一端目录之内时按各自规则判定；
  `testStoppingEndsTheSurvey` 让普查依次停在它查看的每一项，核对停止后不再查看其他项、不监视
  任何文件；
  `testEventsReportedToBothStreamsCountOnce` 另含两条流重叠时的持续写入。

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

本轮验收增加：真实组合夹具复用两条轴和时片合同，从旧备份恢复，跨进程接续，核对历史与当前观测时间、份额和原因。
另用实际 CLI 和跨进程 worker 联验任务 6 的显式刷新重放代（同一请求最多立即重试一次、普通查询与 `--no-scan` 不绕开退避）及调度器正向独占证明，并有共享负载下不得判为超限的负对照；核对任务 6 打开的默认采集入口在真实 CLI 与跨进程 worker 上生效。

- 文件：`cmd/agentdeck/opencode_acceptance_test.go`、`cmd/agentdeck/testdata/opencode/`，以及本专题对
  `docs/specs/cli-design.md`、`docs/specs/cli-manual.md` 的公共说明。任务 6–9 各交对应条款，
  只有本任务写这两份公共文档。CLI 输入见[任务 6 公共契约条款稿](#任务-6-公共契约条款稿)。
  保留 fixture 预期和独立 SQL/手算对账；同一冻结候选的结果交主控，
  本任务不修改版本契约或全局状态。
- 依赖：任务 1–9（含 3a）及稳定的 T1/T2/T5 组合候选。
- L3 定向：`scripts/run-go-test.sh ./cmd/agentdeck -run '^TestOpenCodeAcceptance'`。
  `TestOpenCodeAcceptanceUpgrade` 比较 v0.10.0 升级、以同样留存事实基线全新构建、
  重放两次、删除后恢复与取消重试的四客户端逐日、会话、模型、来源计数；单列从未
  观察过删除行的新库差异。各客户端在源删除后历史不减，既有来源接管仍只计一次。
  使用真实 v0.10.0 格式 fixture。加入 A → 另一份非空库 B → A，
  两库含同号与不同号记录，核对每个键只计一次、两库独有用量都在；另测旧库副本恢复和中断重启，验证双域发布同代且该端会话域零占位。
  用独立 CLI 进程依次完成建表空库扫描后退出、首次消息完成后扫描、再次重放，
  对照已登记空观测、首笔仅一次、净增零；再换全新空库，旧账不减、当前累计为真零且不得重置首入。
  捕获后提交同库追加及更新，核对本轮旧上界和下轮新值，每个会话的累计与明细出自同一个定稿视图；中途换文件时
  旧发布不变，下一轮从新文件计入。
  `TestOpenCodeAcceptanceReconcile` 检查 A3 五列和所有反例，包括实际空和缺
  `event`、两个 Provider 的同名模型、正/负差及无可信日期压缩。复用任务 7–9 的
  Go、Swift 定向证据，将同输入 CLI/菜单栏/Widget 用量、价格覆盖与对账数值独立对照，
  确认没有额度项或订阅调用。按任务 6、7、9、8 的交接说明核对内容后统一更新两份公共文档，
  不重做各任务的定向验收。联合验收前逐项核对 CLI 帮助与读取根、桌面范围、
  菜单栏五项筛选、监视来源、Widget 枚举和四行比较结果，原三端信号、额度、会话批、
  全文索引、扩展与备份范围不变。执行 `python3 scripts/check-docs.py`。
  真实冻结 OpenCode 语料如未纳入
  现有项目封存工具，须先批准合规封存路径，不能把本次设计观测当候选验收。
  两类证据分别记录候选、样本标识、命令、预期、实测和缺口。全套回归只在相关独立
  评审通过后按项目 L2/L3 运行一次，可复用同内容 CI。
