---
status: historical
retired: 2026-12-19
created: 2026-12-08
updated: 2026-12-19
---

# v0.10.0 版本契约

来源：`ad-v0100-iteration`。2026-12-08 用户指定「现在并行设计开发，到本地评审验收；Git 交付另定」，并于同日决定把 `codex-auto-review-pricing` 与 `antigravity-t3-acp-source` 纳入 v0.10.0。2026-12-09 用户决定两件事：其一，计价与会话树保持两个独立成员并串行推进（原话「那两个任务就不能串行吗  只有会话树完成并pr合并后 才开始执行计价任务」）；其二，`ad-iw8e` 调查出的两个 `internal/scanruntime` 缺陷「两个都纳入本版」，按 Lane A 交付。同日用户又决定纳入两条 Lane A 修复线：`ad-eu0w`（原话「纳入本版修」）与 `ad-0zhl`（原话「都纳入本版」，该决定同时覆盖四个 usage-scan 计数器的 specs 定义，已随 `c0ffcb2c` 写入）。本契约选择版本成员并定义版本联合验收；各专题或缺陷记录拥有各自的需求、技术方案和验收细则。

2026-12-16 核对的装配基线为 `363ce4fe16a25f4ebf6501536ad0ea0e73c906f6`。PR #130 已通过 `ae469710` 纳入主线至计价合并提交 `bb438fd6`。下表记录产品成员在主线上的实际合并点。装配评审、联合验收与发布分别核定，不能由提交可达性推断。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| tasks.md | [x] | [x] |
| requirements.md | n/a | n/a |
| architecture.md | n/a | n/a |
| `ux/` | n/a | n/a |

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `assemble` | [x] | [x] |
| 2. `v0-10-0-contract` | [x] | [x] |

2026-12-19 完成版本契约核对。[契约文档](reviews/tasks.md)和
[装配任务](reviews/assemble.md)在交付提交 `ed90cb4a` 上的证据各通过 3/3，
历史评审保留当时的门禁状态。发布记录、修复归档和小组件专题通过
[PR #151](https://github.com/kitdine/agent-deck/pull/151) 合入 `1afab427`。
[任务 2 复评](reviews/v0-10-0-contract.md)确认成员、发布说明和验收结果已核对。
下文保留原计划，实际覆盖范围见[联合验收结果](#联合验收结果)。
第 3 项为部分验证，第 11 项的合成 `2U` 判据未达标。

## 版本成员

2026-12-10，用户将 macOS 小组件的超大号布局、现有尺寸的字体和进度条可读性合并为一个功能，纳入本版，并明确超大号应覆盖额度以外的用途，可以新增小组件种类。2026-12-11，用户确认启动已登记的八张工单，随后选定两项新功能和四项账本修复。后续范围调整见成员表。

2026-12-12，用户确认将已有的 Codex 账本失效佐证问题转为 Lane B，并将含百分号路径的会话备份误读作为独立 Lane A 修复纳入本版。前者沿用原工单，后者新增一个成员。2026-12-14，用户依据真实数据核实结果将前者移出本版，见成员表。

| 来源 | 所属专题或处置 | 独立验收边界 |
| --- | --- | --- |
| `ad-macos-widget-readability` | [macos-widget-readability](../../topics/macos-widget-readability/tasks.md)，PR #135（`159f1bda`）。改善五种既有卡片，增加超大号额度和独立的超大号「客户端用量对比」。 | 超大号额度卡始终保留 Codex、Claude、Antigravity 三端，主副选择只决定顺序。只展示已报告的窗口、已用百分比和重置时间，缺数、归属未确认、过期或失效均在该端原位说明。额度编辑选项只列实际客户端，旧配置中的 `none` 只作为迁移输入。中号重排后仍拥挤时允许缩字，保留全部窗口和状态提示。客户端用量对比按同一时段展示三端的用量、费用及计价覆盖。原位升级见第 10 项。 |
| `ad-bug-codex-subagent-rollout-attribution` | Lane B，[codex-session-tree-attribution](../../topics/codex-session-tree-attribution/tasks.md)，PR #134（`6355a28b`）。 | 分别核对节点自身、通过引用聚合的全部后代和 Guardian 单独小计的用量及花费；树合计包含这三部分。发起者和响应 ID 均已确认、且仅在父侧观察到的 Guardian 请求，暂归发起会话所在树的 Guardian 小计，树和全局各计一次；不计入父自身，不创建虚构子会话，也不增加会话数。找到匹配子记录后，从 Guardian 小计移到子会话自身。普通 fork 独立归属，不计入父会话的后代。逐请求优先采用新格式 `token_usage_record`，仅该请求缺少新格式记录时回退旧格式；排除继承段，覆盖 19 个跨 turn 压缩对的去重，保持既有 schema 不变。 |
| `ad-codex-auto-review-pricing` | [codex-auto-review-pricing](../../topics/codex-auto-review-pricing/tasks.md) 成员 A（任务 #1–#5），PR #148（`bb438fd6`）。 | 建立分层模型身份判定（免费政策 → 身份 → 费率），依据可核验证据区分 `response_fact`、`client_named_model`、`scoped_vendor_identity`（须同时命中时刻、端点 `official/exact` 及逐响应明写的凭据渠道证据）、`display_name`、`experimental` 与未知。生产身份表当前仅收 `codex-auto-review` 为 `display_name`、不含已证实区间，无 `response_fact` 且免费政策不适用的调用记为 `model_mapping_unproven`；区间映射、切分与 `response_fact` 路径经注入夹具身份表核对，保持缺证部分可见且不把推断或推定渠道呈现为计价依据。CLI、菜单栏与 Widget 一致呈现映射依据、部分计价与未计价原因；编译期计价版本纳入身份表摘要触发缓存失效；在隔离原生宿主与 2,226 个历史来源文件副本上完成对账，不改核心 schema、请求计价版本与桌面计价呈现版本，以计价架构评审通过的内容为准。 |
| `ad-price-catalog-staleness-hint` | [codex-auto-review-pricing](../../topics/codex-auto-review-pricing/tasks.md) 成员 B（任务 #6–#9），PR #148（`bb438fd6`）。 | 在 `settings` 按 `content_sha256` 记录最近一次成功在线确认与最近一次更新尝试（文件导入永不算确认，内置快照沿用其 `retrieved_at`）。按 30 天（720 小时）界定 `current`、`stale`、`unverified`、`unknown`（区分 `time_missing` 与 `time_in_future`）、`unavailable`；`price status`、`usage summary|stats|sessions`（信封顶层价目表时效对象与 `stale` 时的 `price_catalog_stale` 警告）、`doctor` 与菜单栏健康页价目表时效检查项按统一时效规则判定（具体字段名与检查名以成员文档为准；`stale`/`unknown` 告警并点亮页脚点，正常带失败行仅展开不提示条）。目录损坏时 `price status` 与费用报告保留基线报错与退出码，桌面沿用现有恢复并在同日读取已有发布时按条件重投影；不自动联网，Widget 不显示时效，不改核心 schema，以计价架构评审通过的内容为准。 |
| `ad-antigravity-t3-acp-root-as-source` | [antigravity-t3-acp-source](../../topics/antigravity-t3-acp-source/tasks.md)，PR #133（`1d5eb399`）。 | 枚举 `<home>/.t3/userdata/providers/antigravity/<实例>/antigravity-acp`（安全字符集名、256 子项 / 64 根上限、逐级 `O_NOFOLLOW` 白名单，仅读摘要库及侧车、两种日志和补全用会话库，排除 `settings.json`/`cache/`/`log/` 与自定义 `T3CODE_HOME`）。与原生根按逻辑 CLI 路径和响应键去重（主日志优先，CLI → App → IDE → ACP 按实例名升序）；按家族隔离摘要复核、项目借用与失败，任一根失败或枚举不完整时阻止误删与摘要改写；归入 `official`、`exact`、`effective_route`、`personal_subscription`。`watch` 指纹与 Desktop FSEvents 只请求来源刷新而不触发直接本地额度重检；不可读记录使用不含实例目录名的记录键，两个数据库、输出及便携备份不落盘、不输出实例目录名；该成员自身保持 Core Schema 40、解析器、读取器、wire 与 App Group 版本不变；完成合成夹具测试、隔离冻结真实副本对账及英文发布说明条目。 |
| `ad-empty-state-lock-blocks-all-scans` | Lane A，[empty-state-lock-blocks-all-scans](../../fixes/empty-state-lock-blocks-all-scans.md)，PR #128（`42249495`）。2026-12-08 用户决定防止新版产生空锁或残缺锁。 | 新版只在锁内容完整后发布。发布前进程中断时，后续扫描仍可取锁。旧版遗留的空锁或残缺锁保留原文件，经人工确认后恢复。活跃持有者在整个持有期间保有独占权，正常释放后才交给下一位持有者。 |
| `ad-bug-statusline-capture-identity-refresh-race-flake` | Lane A，[statusline-capture-identity-refresh-race-flake](../../fixes/statusline-capture-identity-refresh-race-flake.md)，PR #129（`67c9b93d`）。仅修改测试。 | 仅修改 `internal/quota/claude_local_commit_test.go` 与其修复记录，不修改生产代码及 `200ms` 生产期限。在虚拟时钟气泡内隔离竞态等待并按气泡边界回收全局读池，保留首次争用 `WriteUnresolved`、刷新提交后旧身份 `WriteDropped` 与空 `capture.Windows` 断言，通过竞态重复及变异核对。 |
| `ad-iw8e` | Lane A，[scan-runtime-stale-round](../../fixes/scan-runtime-stale-round.md)，PR #126（`dbf253e1`）。2026-12-09 用户决定纳入两个扫描缺陷。 | 两个缺陷各自的复现、修复与验收标准以该修复记录为准，本契约不复述缺陷内容。在组合候选上按联合验收第 6 项复核。 |
| `ad-eu0w` | Lane A，[watch-stale-inventory-scan](../../fixes/watch-stale-inventory-scan.md)，PR #127（`1453e3eb`）。2026-12-09 用户决定「纳入本版修」。 | 复现、修复与验收标准以该修复记录为准，本契约不复述缺陷内容。在组合候选上按联合验收第 7 项复核。 |
| `ad-0zhl` | Lane A，按 2026-12-09 用户决定纳入（原话「都纳入本版」）。Antigravity 读取计量修复 `fc0eb426` 已随 ACP [PR #133](https://github.com/kitdine/agent-deck/pull/133) 合入 `1d5eb399`。 | [归档修复记录](../../fixes/antigravity-read-bytes-untraced.md) 第 3 轮评审通过，修复证据已核验。四个 usage-scan 计数器的定义随 ACP 任务 4 提交 `c0ffcb2c` 写入稳定 specs。组合验收见第 8 项。 |
| `ad-bug-claude-usage-progress-segment-parse` | Lane A，Claude CLI 2.1.340 共享窗口进度段，PR #136（`2419a2dc`）。 | 对照新旧及混合格式，核对会话、全模型周窗及按模型周窗的百分比和重置时间。陌生格式仍按原有错误分类处理。 |
| `ad-bug-widget-intent-options-stale-after-upgrade` | 2026-12-14 用户决定停止 `widget-intent-diagnostics`，转入 `macos-widget-readability / isolated-widget-acceptance`。 | 在 RC 干净升级路径验证 Client 下拉列表包含 Antigravity，见第 10、12 项。 |
| `ad-antigravity-torn-line-residual-cases` | Lane B，[antigravity-torn-proof](../../topics/antigravity-torn-proof/tasks.md)，PR #147（`8ade95c9`）。 | 保留两个索引独立解析和提交，禁止用短前缀或互相背书放宽保护。由本专题引入 Core Schema 41。 |
| `ad-bug-codex-ledger-stale-proof` | 已移出本版（2026-12-14）。原为 Lane B，`codex-guardian-evidence`。 | 不交付。用户在真实数据副本核实后决定「放弃整条线」：工单与修复记录所列 9 条发现的成立条件在冻结语料中计数均为 0，主线与候选导入 199,546 条用量事件逐行一致、金额相同，候选的全量导入耗时约为主线的 3.6 倍。用户决定放弃 PR #138，关闭不合入，分支与记录保留。 |
| `ad-bug-backup-sqlite-uri-root` | Lane A，独立修复显式包含会话时对状态根路径的误读。 | 备份只包含所选根的会话。修复已随 PR #142（`e7cff5ae`）合入，由其自身的回归测试核对。2026-12-14 用户确认摘除原联合验收第 14 项。该路径问题由已合入的 PR #142 回归覆盖，归档修复记录尚无实际用户受影响的证据。 |
| `ad-bug-codex-rollout-chunk-parity` | Lane A，原生用量行计数及完整累计区间去重，PR #139（`391f9d42`）。 | 限定为已接纳原生行的忽略计数、已证明完整覆盖的累计区间。部分重叠不推断差额。 |
| `ad-bug-codex-rollout-resume-evidence` | 2026-12-14 用户确认重新规划时关闭，未认定为缺陷，移出本版。 | 经核对 Codex 写入器源码，实际写入器不会产生 Guardian 根轮次证据互相矛盾或第 17 个未证实轮次的证据迟到这两种形态。 |
| `ad-bug-codex-rollout-unpaired-reread` | 2026-12-14 用户确认重新规划时关闭，未认定为缺陷，移出本版。 | Codex 写入器不会持久化普通 raw 响应，真实数据中也未发现该形态。 |

**关联验收。** 2026-12-14 重新规划后，本版仅保留一张账本工单 `ad-bug-codex-rollout-chunk-parity`，按联合验收第 11 项核对。未证实的输入形态只保留回归调查，不据此引入新的归属或性能规则。测试修复 `ad-bug-session-tree-stats-fixture-clock`（PR #137，`cd8dd626`） 保留四处 30 天统计断言，`ad-bug-serving-first-batch-empty-index`（PR #140，`15b437dd`） 仅修午夜测试夹具与索引保护，保留 28 tokens、历史阻塞和最终覆盖判据。

**已合入的标本修复。** `ad-antigravity-cli-specimen-source-label` 已随 [PR #124](https://github.com/kitdine/agent-deck/pull/124)（`ad1fe89f`）合入。四组额度文本、两张截图、JSON 原键及产物摘要的核证见[归档修复记录](../../fixes/antigravity-cli-specimen-source-label.md)。该项不重复装配。

**其他已合入修复。** 桌面扫描期间来源变化的处理见 PR #145（`e3e899ab`），菜单栏所选标签页见 PR #144（`73fac3c2`），隔离验收副本的偏好设置见 PR #143（`e3010025`）。

**构建与验证。** PR #130 同时交付主线复用相同内容的 PR 检查（`23afb346`）、Go race 分片（`7be78c77`）及 Linux 构建和测试适配（`167afd26`）。三项均不计入产品成员，发行平台仍为 macOS。

两个计价成员分别核对并记录结果，已按同一完整专题纳入。对计价结果检查 CLI、菜单栏和 Widget 的实际渲染：计价依据与部分未计价状态均可辨认。Memories 来源仅作为会话归属设计输入，仍 deferred，不纳入实现与版本验收。

**新成员范围、非目标与发布载体。**
- 2026-12-14 用户决定停止 Widget 声明诊断专题，不增加主动 `doctor --full` 的安装包诊断。工单 `ad-bug-widget-intent-options-stale-after-upgrade` 的实际编辑器检查由小组件任务 4 在 RC 时执行。
- `antigravity-torn-proof` 只在同一状态根、会话和物理文件上核实完整前缀与取代关系。菜单栏仅显示 App 收到的本轮所有客户端合计，不新增来源明细。由专题交付稳定契约变更和升级、备份、退回及首次无证明的限制，版本收口时核入规范、手册与发布说明。
- `codex-auto-review-pricing`：涵盖成员 A（#1 `identity-table`、#2 `identity-resolution`、#3 `identity-reporting`、#4 `identity-desktop`、#5 `identity-acceptance`）与成员 B（#6 `catalog-freshness`、#7 `freshness-reporting`、#8 `freshness-acceptance`、#9 `freshness-health`）。非目标：生产身份表不设未经证实的推断区间；不读取 `raw_response_completed.guardian`（由 `codex-session-tree-attribution` 承担）；不改核心 schema、请求计价版本与桌面计价呈现版本，以计价架构评审通过的内容为准；不在 Widget 显示价目表时效，不新增系统通知，不自动联网。稳定契约回写载体为其 `tasks.md`「主题收尾：稳定契约回写」（覆盖 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md`）。发布说明条目专节已在其 `tasks.md` 的「发布说明条目」落地（随 `8f3e9e38` 提交，其 `tasks.md` 评审 Round 10 通过），以其为载体；本契约不写正文。
- `antigravity-t3-acp-source`：涵盖 4 个任务（1. `acp-root-admission`、2. `acp-source-discovery`、3. `acp-watch-refresh`、4. `acp-acceptance`）。非目标：本版不标示「经 T3 派发」；不做存量导入的应用内提示；不为经 T3 派发的会话另设辅助会话规则；不支持自定义 `T3CODE_HOME` 或其他 T3 提供方；不将 ACP 路径纳入扩展清点、额度门禁、StatusLine 或可执行文件查找；不修改 T3 文件；不提升 Core Schema 40 及任何解析器、读取器、wire 或 App Group 版本。发布说明载体为其 `tasks.md#发布说明条目`（英文，`## Features` 与 `## Upgrade and Compatibility`，覆盖需求第 17 项六点且不含具体 Token 或金额数字，并写明删去 v0.9.0 与 v0.9.0-rc.4 的已知局限条目）；稳定契约回写载体为其 `architecture.md#12-契约改动清单`。

**成员间重叠、Schema 版本与合入顺序。**
- **本版最终目标为 Core Schema 41。** 2026-12-11 用户确认「接受 schema 41，保留完整共享证明，并尽量复用兼容的旧快照」。此前成员各自以 40 为基线。核心库升级由 `antigravity-torn-proof` 单独承担，其他成员不另占版本号。同步核对 Go、Swift 的版本上限、备份还原和桌面发布兼容性。新版本仍须校验身份、代际、窗口及其他失效条件，不能仅凭版本号复用。旧程序打开新版库会遇到 `schema_ahead`。降级须配合升级前备份和匹配的旧程序，先评估新增数据，禁止直接改低版本号。本契约不授权迁移或恢复真实数据。
- **账本与计价。** 会话树合入后，PR #139 的 `283e0f20` 将用量解析版本从 15 升到 16。计价随后以包含去重修复的主线交付。计价成员 A 的 C3 对账两侧须使用一致的账本规则，先核对身份键集合，差集非空即停并报告；历史对账只支持其实际比较的候选。需要再次读取历史副本时另核授权。
- **备份与双库证明。** 独立备份修复和 `antigravity-torn-proof` 均涉及 `internal/store/store.go` 的文件路径处理，且会话备份读取与证明清除先后作用于同一份快照。按 #142、#147 的组合结果复核路径编码、只读与非创建约束，在第 13 项中联合核对。不得为解决冲突回退任一方的保护。
- **合入顺序。** 2026-12-09 用户决定会话树和计价保持独立，计价实现须在会话树 PR 合入后推进，设计不受此限。2026-12-10 用户授权已通过门禁的独立修复与 ACP 各自交付。实际合入顺序为 ACP #133、会话树 #134、小组件 #135、残片处理 #147、计价 #148，各修复的合并点见成员表。
- **交叉核对。** 2026-12-09 的设计交集分析及更正保留在本契约的历史版本（`363ce4fe`）。当时的无冲突结论只适用于当时比较的提交。组合候选须核对以下交互。
  1. 会话树的响应键、Guardian 发起者与子会话归属决定计价使用的请求集合。核对身份依据、部分计价、报告信封、树告警、派生缓存中的 `TreeIndex` 和计价编译版本，并对照桌面及端到端夹具。
  2. 小组件与计价共用展示模型及快照。核对原配置、缺数、计价依据、期间和跨日重判。ACP、会话树、小组件、残片处理、计价的规范改动依次见 CLI 设计版本 47 至 51。
  3. `ad-eu0w` 原先预告的 ACP 快照构造冲突已由 `68d4abbd` 更正。仍须核对 `AntigravityFingerprint` 覆盖 ACP，扫描轮次与清单观察一致，并按第 8 项复核 `fc0eb426` 与后续用量、会话及残片处理的交集。
  4. 原生验收脚本与宿主共用：`codex-session-tree-attribution` 的 `isolated-acceptance`（任务 4）与 `codex-auto-review-pricing` #5 共用 `scripts/check-macos-widget-registration.sh`（#5 扩展该脚本的注册前检查选项并保持默认调用行为不变）与本机 WidgetKit 宿主。会话树任务 4 使用当时已有的默认注册检查，完成本专题的原生验收。计价 #5 在会话树合入后扩展该脚本，保留默认调用。

     **WidgetKit 实机时段由版本主控统一签发。** 此规则应用于会话树任务 4、小组件可读性任务 4 和计价任务 5。版本主控在 Beads 的 `ad-v0-10-0-contract-assemble` 中按 Mac 记录项目内机器代号、验收任务、轮次和唯一执行者。同一台 Mac 的所有账户共用一项占用记录。执行者须在启动隔离 App、读取首次登记基线或进行任何宿主操作前，核对该记录明确将本轮签发给自己。准备合成夹具和离线分析可并行。

     执行者完成本轮移卡、注销、夹具清理和正式登记复查后回报结果，由版本主控记录释放，再签发下一轮。中断、清理失败或无法复查时保留原占用。主控先确认原执行者已停止，再在同一轮记录唯一获准接手者，由其完成原轮收尾。未收到释放记录前，其他任务和账户均须等待。初次启用排班或主控交接时，先核对既有验收是否尚在进行或遗留登记，将未完成轮次纳入占用记录。时段签发仅协调同机执行，操作本身仍遵守该专题已有授权。

## 联合验收

小组件联合验收覆盖普通超大号在桌面和通知中心的实际呈现。用同一份数据核对五种卡片原有尺寸的窗口名、数值和轨道，包括中号四个额度窗口连同状态提示均可读；用一端缺数据而另两端正常的样例核对超大号额度卡。系统额度编辑器中不能出现「无」，已有配置应能正常打开，并在超大号补齐三端。非额度超大号须能在相同时段直接比较客户端或完成专题已评审的其他新增信息任务；核对缺数和部分计价，不把缺失值当零。验证中英文、长标签、明暗或单色呈现及会话树和计价原有口径。历史计划中的系统辅助功能验收均按用户决定和项目永久规则不执行，不列为待办。专题收口时将最终种类、支持尺寸、配置迁移及显示语义同步到稳定产品契约与使用说明。

额度卡以来源实际报告过或有供应方依据的窗口组合验收，保留窗口、重置时间及状态。人为增加模型数量的压力样本只用于检查布局极限。旧大号原位升级时，副端为空且公开配置不能区分历史来源的，保留主端单列；用户主动选择不同副端并保存后再显示第二列。验收另覆盖明确保存的双端、重复端和旧版「无」，并用未编辑对照卡检查打开、退出及重启是否改变显示。

以下各项以同一组合候选为准。第 1 至 9 项用可重复输入验证，第 10 项在 RC 实机时段核验升级，第 11 项只核对累计区间去重和原生用量行计数。第 12 项保留停止诊断的决定，第 13 项核对残片处理与其他成员的交互。涉及正式安装的步骤另行授权。

1. 两个进程竞争同一把锁时，只有一个能取得它。让持有者保持活跃并在持有期间再次发起竞争，确认锁未被替换、竞争者始终无法取锁或开始扫描；持有者正常释放后，确认下一位持有者能取锁并完成扫描。新版进程在发布前中断后，后续扫描应能完成。分别预置旧版空锁和残缺锁，确认系统提示人工处理且保留原文件，再在隔离夹具中完成人工确认与恢复，验证扫描恢复。
2. 同一组合夹具包含用量可区分且非零的父自有请求、子与更深层后代的自有请求、独立普通 fork 的自有请求，以及发起者和响应 ID 均已确认的 Guardian 请求，并同时包含有价与未计价调用。逐请求预先列出归属、用量、按已确认计价依据算出的金额及未知金额项；未知金额保持未计价，不按零元处理。分别核对父自身、全部后代、Guardian 小计、树合计、独立 fork 和全局合计。仅有父侧记录时，Guardian 请求只进发起会话所在树的 Guardian 小计，父自身与会话数不变；匹配子记录到达后，该请求从小计移至真实子会话，不再单计。重复输入、重扫及子记录先到时，每个请求在其所属树和全局各计一次，最终归属一致；同一计价依据下，迁移前后的树与全局计价总额稳定，未知金额仍可见。
3. 真实 WidgetKit 中的计价说明由本契约在 RC 候选上核对。针对同一数据和相同汇总口径查看 CLI、菜单栏、Widget 实际输出；金额、计价依据及部分未计价状态在相应投影中一致：在默认构建下核对生产身份表（无 `response_fact` 且非免费的 `codex-auto-review` 呈现 `model_mapping_unproven`）；注入夹具身份表下的已证实区间、`response_fact` 与部分缺价状态核对走计价成员带验收标签的构建与验收宿主，该路径的证据不构成对发布构建的证明。单独用过期和未过期的本地价目表核对 CLI `price status`、费用报告、`doctor` 时效提示及菜单栏健康页价目表时效警告与同日重判（具体字段名与检查名以成员文档为准）。交叉核对 `usage sessions` 输出：同一结果中同时携带会话树字段与信封顶层的价目表时效字段（具体字段名以两成员文档为准），原有数组形状不变，既有警告码与 `partial` 语义保持，两个成员新增的警告并存。
4. 在隔离临时 home 中预置原生 Antigravity 根与多个合成 ACP 实例根（含跨根同 `conversation_id` 副本、主备日志、缺模型名需补全会话库、`app_data_dir` 合法与非法样本、白名单外 `settings.json`/`cache/`/`log/` 标记、零值时间摘要行及虚构实例目录名）。核对首次扫描、`usage`/`session`/`doctor`/`backup`/`watch` 与 Desktop 监视路由：同一次响应只计一次、按优先级去重并归入 `official`、`exact`、`effective_route`、`personal_subscription`；任一 ACP 根不可读或超上限时，原生会话与其他正常 ACP 实例不重读、不标部分覆盖且不误删或误改写为只有摘要；删除实例且完整重枚举后索引移除而历史用量保留；ACP 事件只请求来源刷新而不触发直接本地额度重检，`watch` 对稳定根级问题不反复重扫；两个数据库字节、扫描警告、JSON/NDJSON、`doctor`、Desktop 健康与便携备份归档均不含白名单外标记或实例目录名。另在隔离冻结副本上按执行守卫完成真实副本对账，并核对 `antigravity-t3-acp-source` 英文发布说明条目。
5. 核对 `statusline-capture-race-flake-fix` 在组合候选上的范围与稳定性：除 `internal/quota/claude_local_commit_test.go`（及其修复记录）外无该成员引入的生产代码差异，`200ms` 生产期限保持不变，并在组合候选上重复运行对应竞态用例全部通过。
6. 核对 `ad-iw8e` 在组合候选上的范围与稳定性：以其修复记录登记的验收标准与改动文件为准，在组合候选上重跑该记录指定的回归并全部通过，确认实际改动文件与记录一致、无记录之外的生产代码差异，且修复记录中的交集核对结果在组合候选上仍成立。本条不复述缺陷内容。
7. 核对 `ad-eu0w` 在组合候选上的范围与稳定性：以其修复记录（`watch-stale-inventory-scan`）登记的验收标准与改动文件为准，在组合候选上重跑该记录指定的回归并全部通过，确认实际改动文件与记录一致、无记录之外的生产代码差异，且修复记录中的交集核对结果在组合候选上仍成立，并确认 ACP 根覆盖仍在原生指纹函数内、快照没有在共享函数之外另行拼接原生指纹。本条不复述缺陷内容。
8. 在实际组合候选上按 [`ad-0zhl` 归档记录](../../fixes/antigravity-read-bytes-untraced.md) 复跑两域读取、协调器隔离、追加、冲突副本、证据与备用日志恢复、服务收尾和发布重试的定向回归。核对实际记录流的读量、前缀校验的排除规则及未开启跟踪时的行为。记录候选提交、与 `fc0eb426` 的交集、命令和结果。原修复通过及中间基线复跑均不替代本项，装配不得跳过。
9. 用已记录的 Claude CLI 2.1.340 共享窗口样本、旧格式与混排对照，验证进度段不改变百分比或重置时刻。分别验证共享行缺失、未知形状、时区异常及单模型异常的处理。历史菜单栏提示的成因依实际探测输出核实，单独的解析器用例只证明相应输入行为。
10. 由 Widget 任务 4 在 RC 隔离时段核对四条原位升级路径。保留 v0.7.5 直升、经 v0.9.0 不编辑及只改主端三条路径。第四条直接从 `72bf95ea` 的隔离构建新建测试卡后升级。v0.9.0-rc.4 和 v0.9.0 同源，build 32 仅标识现场报告。各路径使用专属测试身份、位置与递增构建号。分别记录双包声明、原卡与新增对照卡的中英文选项、退出写回、保存 Antigravity、重载与重启后的回读。在干净升级路径上直接检查系统编辑器的 Client 下拉列表是否包含 Antigravity，记录实际选项，不以包内声明代替。异常时先保存证据，沿用既有隔离及收尾要求。
11. 仅核对 `ad-bug-codex-rollout-chunk-parity`。按 AD134-RC-20261212 的回归输入记录来源依据、复现结果及未证情形。同一轮两次旧记录先到、等量 U、累计 U 与 2U，核对全读、各分段与重建均为 2U。旧 100/100、原生 200/300、原生 300/600、旧 300/600 的对照总量为 600。另核已导入的原生用量行不会再增加 `ignored_non_usage`。

12. 2026-12-14 用户决定停止 `widget-intent-diagnostics`。原工单的 Client 下拉检查并入 `macos-widget-readability / isolated-widget-acceptance`，按第 10 项在 RC 干净升级路径核验。本项保留编号，不再单独验收诊断功能。
13. 隔离验证核心库 40 至 41 升级、旧程序拒绝新库、迁移中断与备份恢复。Go 和 Swift 对仍符合条件的 40 快照应一致复用，对其他校验不通过的旧发布应一致拒绝。按残片需求核对双向收敛、重建、整体替换、文件身份复用的可证边界、主备交接和本轮提示。用量监视不打开或创建会话库及侧文件。验证部分来源未读与会话失败均不会被计数提示遮盖。联合检查 Codex 游标升级不会错误撤销 Antigravity 证明，原位可读来源的重复差额得到纠正，已删除或升级前迁走的冻结差额可能保留，须列入已知局限。会话备份的导出与恢复分别清除证明和保留检查点，并兼容旧布局。在获支持的隔离状态根上执行包含会话的备份，核对所选会话来源、源库及其 WAL 不被改写，来源缺失时不创建源库或侧文件。

## 装配与版本收口

- 本地候选：逐项核对成员自己的评审与验收输入，记录实际候选的基线、成员内容标识和联合验收结果。结果只覆盖该本地候选。
- `assemble`：依 [版本装配](../../../../.agent-instructions/branching.md#merging-is-a-contract-topic-action) 核对合并时的 `main` 与上述已装配成员提交，分类装配操作，在 `reviews/assemble.md` 记录源、目标与结果标识、独立集成评审和适用证据。评估与本地候选的差异，复核受影响的联合验收条件。
- `v0-10-0-contract`：以实际装配结果为准，核对各项入选成员验收与版本联合验收，统筹 `docs/specs/cli-design.md`、`docs/specs/cli-manual.md` 与版本发布说明的收口，按[文档工作流](../../../documentation-workflow.md#status-ownership-across-worktrees)完成版本契约与集成状态的收口。其中，除 `antigravity-t3-acp-source` 与 `codex-auto-review-pricing` 各自的发布说明载体外，`codex-session-tree-attribution`（Codex 用量与会话解析版本升级导致的首次整体重读及旧版回退/混用影响）与 `empty-state-lock-triage`（新版原子发布锁及旧版或断电遗留空锁、残缺锁保留原文件并经人工确认后恢复的用户可见行为）两项的升级、回退与已知局限条目，由本任务在统筹发布说明时依据各成员架构文档与修复记录产出。发布以另行授权的确切候选和[发布门禁](../../../../.agent-instructions/branching.md#releasing)为准。

## 联合验收结果

[装配评审第 23 轮](reviews/assemble.md)记录的组合候选为
`167afd26706a4ebfc018645d3e65f20a94c44ee1`，包含 `bb438fd6` 的全部产品成员。
下表中「组合」指该候选。后续 PR #130（`b0576478`）修复文件身份复用时的会话
索引保护，PR #149（`8328a308`）修复会话树重扫提示和全文索引重读，PR #150
（`c7a310e4`）更新扫描进度与历史准备提示，并跨批复用重读计划。下表分别标明
组合、成员和 RC 的依据，未将整张表记作在发布提交上逐项重跑。

| 项 | 状态 | 结果与适用范围 |
| --- | --- | --- |
| 1 | 已验证 | 组合的锁竞争、释放交接、发布前中断和旧空锁、残缺锁恢复通过。旧锁保留原文件，确认无持有者后人工处理。 |
| 2 | 已验证 | 组合核对树内自身、后代、Guardian 小计、独立 fork 与全局用量及计价。匹配子记录到达后归属迁移，树和全局不重复计费，未知金额保持未计价。 |
| 3 | 已验证部分范围 | 组合核对计价身份、缺价、价目表时效和会话树输出，含隔离 App 与 Swift 投影。默认表缺证时保留 `model_mapping_unproven`，注入区间只证明夹具行为。RC 实机由用户查看 Trust 中号和大号的计价说明，显示正常。未见用同一数据对 CLI、菜单栏和真实 Widget 的金额、计价依据及部分未计价状态逐项对账的记录。发布提交定向补证及边界见下文。 |
| 4 | 已验证，执行守卫有保留 | 组合的 ACP 与原生来源去重、隔离、刷新和隐私检查通过。冻结副本 15,559 笔调用和三项 token 合计相符，两次用量扫描各有一条不可读来源。[成员验收](../../topics/antigravity-t3-acp-source/reviews/acp-acceptance.md)保留执行守卫偏差及 NOT_VERIFIED 门禁。英文发布说明已列 ACP。 |
| 5 | 已验证 | 组合的 StatusLine 竞态检查通过。该成员只改测试及记录，生产期限仍为 200 ms。 |
| 6 | 已验证 | 组合通过 [ad-iw8e](../../fixes/scan-runtime-stale-round.md) 的扫描轮次回归与范围检查。 |
| 7 | 已验证 | 组合通过 [ad-eu0w](../../fixes/watch-stale-inventory-scan.md) 的清单变化和监视回归，ACP 由共享原生指纹覆盖。 |
| 8 | 发布提交定向合成回归通过 | 第 23 轮记录组合读取计量回归通过，但组合复跑完整命令未留存。[原修复](../../fixes/antigravity-read-bytes-untraced.md)命令不能替代组合记录。发布提交上的定向补证及覆盖边界见下文。 |
| 9 | 已验证 | 组合通过 Claude CLI 2.1.340 进度段、新旧混排及异常解析检查。未取得当时 App 探测原文，[历史菜单栏提示的成因](../../fixes/claude-usage-progress-segment-parse.md)仍未证实。 |
| 10 | 按用户决定以真机结果关闭，隔离矩阵未执行 | 2026-12-17 用户确认以真机 v0.9.0-rc.4 → v0.10.0-rc.1 观察替代，系统额度编辑器 Client 下拉含 Antigravity。v0.7.5 直升、经 v0.9.0 不编辑、经 v0.9.0 只改主端三条隔离路径未执行，第四条隔离新卡升级路径未证明。编辑器没有「无」选项，以及保存、退出写回、双语、重载和重启后的对照回读均未证明。详见[小组件任务 4](../../topics/macos-widget-readability/tasks.md#isolated-widget-acceptance)。 |
| 11 | 部分通过，`2U` 未达标 | [成员回归](../../fixes/codex-rollout-chunk-parity.md)及发布提交仓库用例的 600 对照、原生行忽略计数通过。装配记录未单列切分结果。发布提交的三种合成顺序中，一种符合 `2U`，两种超出，生产可达性未证实。处置见下文。矛盾的 Guardian 证据不在本版。 |
| 12 | 不适用 | 2026-12-14 用户停止 `widget-intent-diagnostics`，无单独诊断验收。系统编辑器检查归第 10 项。 |
| 13 | 已验证，旧版拒绝采用替代验证 | 组合通过残片收敛、两库独立性、快照兼容、扫描提示及迁移恢复检查。隔离备份可恢复仅在 WAL 中的记录，源库及 WAL 摘要不变，缺库时未新建库或侧文件。旧版拒绝新库由 v0.9.0 库测试验证，未启动旧 CLI 或遍历其他历史构建的证明。RC 真机完成 40 → 41。 |

### 第 3 项与小组件发布提交定向补证

2026-12-18 在发布提交 `c7a310e4636169c55389940b7aa070daa67fdb96` 的隔离归档（tree `bbba6c8a79306f9f7583a16d81edfb72afa79fe1`）中，隔离 HOME、缓存和状态，设置 `GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local`，运行已有定向测试。第一条命令的十项测试使用 Go 1.27.4，后两条命令的七项测试未单独记录 Go 版本。

```sh
scripts/run-go-test.sh -p=1 -run '^(TestWidgetBatchMatchesTheSelectionOracleForEveryClientAndPeriod|TestSessionScopeGenerationIsSharedAcrossSelectionsAndMatchesTheReader|TestSessionScopeBatchEqualsTheTwelvePinnedReads|TestSessionScopeBatchNeverSplicesGenerations|TestPinnedGenerationIsUnavailableOnceTheGenerationMoves|TestPricingIdentitySwitchInvalidatesDerivedAndServingWithoutScan|TestUsageSnapshotPublishesPricingCompleteness|TestUsageReportCatalogFollowsItsPricingSnapshot|TestIdentityResolutionPricingFixtures|TestIdentityReportingSharedCoverage)$' ./internal/desktop ./internal/usage ./cmd/agentdeck
scripts/run-go-test.sh -p=1 ./internal/usage -run '^TestModelIdentityProductionTable$'
scripts/run-go-test.sh -p=1 ./cmd/agentdeck -run '^(TestPriceStatusFreshnessSpecimensFromRealUpdates|TestDoctorPriceFreshnessSpecimens|TestUsageReportFreshnessStatesAndOfflinePaths|TestUsageReportFreshnessPreservesAmountsPartialAndWarnings|TestCodexSessionTreeUsageSessionsJSONKeepsFlatRowsAndAddsTheTree|TestCodexSessionTreeUnlinkedChildStaysQueryableAndOutOfTheRoots)$'
```

三条命令均退出 0，17 个顶层测试通过。前十项覆盖 12 个客户端与期间选择的固定代际、批次不拼接、计价身份变更后的缓存失效、价目表快照及注入身份夹具；后七项覆盖生产身份表内容和完整性、价目表时效、报告及会话树。生产表测试本身未断言 CLI 对缺少 `response_fact` 的非免费调用输出 `model_mapping_unproven`。价目表下载样本使用内存 HTTP 替身，报告读取拒绝网络。会话树与时效测试使用不同夹具，未证明同一 `usage sessions` 结果同时包含树字段、顶层时效字段、两种新增警告及正确的 `partial` 语义；也未覆盖带验收标签的身份夹具路径或真实用户语料。

同一提交的 [Actions 发布预检 macOS job](https://github.com/kitdine/agent-deck/actions/runs/50096725033/job/154591366601) 在 macOS 26、Xcode 26.6 运行 `make test-macos-app` 与 `make check-widget-sandbox`：Shared 286 项、App 485 项（4 项跳过）、Widget 118 项，均零失败，静态沙盒检查 PASS。App 的两个 `SettingsRestartAcceptanceTests` 阶段随后在独立 test-host 调用通过；`MenuBarPanelTests.testPrototypeCaseRenderings` 因未设置输出环境变量跳过，`SchemaSignalAcceptanceTests.testSchemaSignalNativeMatrix` 为 opt-in 而跳过。自动化包括同一 v1 发布的文件写读、计价和时效投影，以及 12 个客户端与期间的预制 Go 结果夹具；后者使用模拟 reader，其同代断言是会话数。原生视图渲染使用测试画布，extra-large 尺寸为合成尺寸；静态沙盒检查不证明运行时沙盒。上述自动化不证明真实系统 WidgetKit 卡面或三端计价对账。

用户已确认的四项真机观察及其边界见[小组件任务记录](../../topics/macos-widget-readability/tasks.md#2026-12-17-实机结果与收口边界)。未留存同一次 envelope、发布器输入、Group 摘要与系统卡面之间的关联及 CLI、菜单栏和 Widget 的同屏逐项读数；第 3 项保留部分验证结论。小组件专题按用户确认的实机范围关闭。

### 第 8、11 项发布提交定向补证

2026-12-18 离线使用合成数据和隔离状态，测试正式发布提交
`c7a310e4636169c55389940b7aa070daa67fdb96`，tree
`bbba6c8a79306f9f7583a16d81edfb72afa79fe1`；原修复
`fc0eb4267fc58fbcd6fd4c39738a7f1a341f5c89` 是其祖先。原修复的 12 个 Go 文件中
三个测试文件在发布提交未变，其余九个生产文件有后续变更：
`internal/ingest/{antigravity.go,antigravity_generations.go,ingest.go}`、
`internal/scanruntime/serving.go`、
`internal/session/{antigravity.go,session.go,source_pipeline.go}`、
`internal/usage/{antigravity.go,usage.go}`，合计新增 2,022 行、删除 522 行。
此补证不补写第 23 轮组合候选缺失的命令记录。

第 8 项指定夹具通过：两域全读、不变、追加分别计 668、0、334 字节，追加排除
前缀校验读取；冲突副本三轮为 3,128、562、562 字节，一致副本追加为 1,336 字节；
证据与备用日志恢复为 5,364 字节、24 次读取、导入 3 条。协调器计量隔离和并发
构造通过；服务收尾批次为 272 字节／4 次，含重试的 `scan.end` 为 408 字节／6 次，
未启用跟踪时不分配计量器；发布重试为 303 字节／4 次，共享来源收尾不计入跟踪。
普通定向运行及相关三包 race 通过。该证据仅覆盖这些合成夹具及断言，未测量真实
语料、数据库副本字节或发现阶段读取。

第 11 项仓库 `TestCodexChunkCoveredInterval` 的全读、每个记录边界切分、逐行追加及
各自重建均保留 `[100, 200, 300]`，合计 600；原生行追加为 `imported=1`、
`ignored_non_usage=0`，重建不额外增加忽略数。Guardian、普通 raw 诊断及 17 个未证明
区间反例的仓库用例通过。归档记录引用上游采样及复议循环支持该 600 对照的写入
顺序，数字为合成数据；此次未重新访问上游。

额外临时探针超出原工单范围，使用相同树与 turn 的两条旧记录 `U/U`、`U/2U`，
令 `U=100`，再追加原生记录。全读、各边界切分、逐行追加和重建结果分别为：

- 追加一条 `U/2U`：200，符合预期 200。
- 追加一条 `U/U`：300，预期 200。
- 依次追加 `U/U`、`U/2U`：400，预期 200。

**第 11 项的 `2U` 判据。** 上述三组输入都满足判据中“两条旧记录先到”的合成前提。
全读、各边界切分、逐行追加及重建中，只有追加第二端点的结果符合 `2U`。
只追加第一端点得到 `3U`，依次追加两个端点得到 `4U`，均未达标。
不能用 600 对照、行计数或不同读法间的一致性代替 `2U` 判定。

**本版处置。** PR #139（`391f9d42`）交付完整累计区间去重和原生行诊断。
原工单 `ad-bug-codex-rollout-chunk-parity` 将等量旧记录先写的真实场景交由版本核对。
已留存的上游写入依据只支持 600 对照的顺序，冻结语料的逐日总量对账也不能证明
这三种顺序在生产中发生或不会发生。按用户要求，边界修复须有真实场景依据，
不再新增人为测试。本版以记录上述未达标结果和适用限制结束该项核对，保留
`2U` 未通过的结论，未改配对规则。若后续取得对应的真实写入顺序，再按原判据复核。

使用 `go1.27.4 darwin/amd64`，关闭网络依赖解析并使用隔离 HOME、临时目录和 Go 缓存，
执行命令及退出码如下。`TestEvidence*` 为当次额外临时探针，非仓库持久测试；混合
命令的失败必须与其中通过的仓库用例区分。

```sh
scripts/run-go-test.sh ./internal/scanruntime -run '^(TestAntigravityReadBytes.*|TestServingClosingScanKeepsSharedReadsOutsideTrace)$' -p=1 # 0
scripts/run-go-test.sh ./internal/usage -run '^(TestAntigravityReadBytesStayWithCoordinator|TestCodexChunk.*|TestEvidenceEqualOldFirst)$' -p=1 # 1，仅双原生记录探针失败，选中仓库用例通过
scripts/run-go-test.sh ./internal/session -run '^TestAntigravityReadBytesMeasureNativePublicationRetry$' -p=1 # 0
scripts/run-go-test.sh ./internal/usage -run '^TestEvidenceEqualOldFirstSingleNative$' -p=1 # 0，第二端点为 200
scripts/run-go-test.sh ./internal/usage -run '^TestEvidenceEqualOldFirstNativeFirst$' -p=1 # 1，第一端点为 300
scripts/run-go-test.sh ./internal/scanruntime -run '^(TestAntigravityReadBytes.*|TestServingClosingScanKeepsSharedReadsOutsideTrace)$' -race -p=1 # 0
scripts/run-go-test.sh ./internal/usage -run '^TestAntigravityReadBytesStayWithCoordinator$' -race -p=1 # 0
scripts/run-go-test.sh ./internal/session -run '^TestAntigravityReadBytesMeasureNativePublicationRetry$' -race -p=1 # 0
```

原第 14 项已按用户决定摘除，含特殊字符路径的备份由 [PR #142 的成员回归](../../fixes/backup-sqlite-uri-root.md)
覆盖。PR #138 整条线放弃。系统辅助功能与键盘导航永久排除，动态字体未执行，
弹出面板在副显示器上的表现未实测。用户另确认小组件卡面未显示隐私内容，
扫描动态及持久化隐私检查未证明；Client comparison 与超大号额度卡排版正常。

### 小组件联合验收的共同要求

本节开头的小组件共同要求没有在 RC 上逐类执行，各类依据如下。

- **有成员依据**：窗口名、数值、轨道、缺数、部分计价、中英文、长标签和明暗
  外观由[小组件专题](../../topics/macos-widget-readability/tasks.md)前三项任务的自动化与
  已有评审覆盖，依据是隔离投影与渲染，不是真实桌面卡面。
- **RC 真机由用户确认**：额度编辑器 Client 下拉含 Antigravity，Trust 中号和
  大号的计价说明，两种超大号卡片的排版，卡面没有隐私内容。
- **未执行**：桌面与通知中心的逐尺寸量测，同一份数据下各卡片的逐项核对，
  一端缺数的超大号额度卡实机样例，旧配置与未编辑对照卡的回读，单色与淡化
  外观的实机呈现。
- **不验收**：辅助功能可读性按用户决定永久排除。

小组件任务 5 已完成稳定规格复核。未执行的实机细项按原状保留。

## 升级与发布结果

- 冻结语料 `20261210T042849` 从 v0.9.0 的状态副本原位升级。CLI 在
  `8328a308` 上逐日对账 6,501 个值无差异，文档 95,922 条、事件 205,961 条，
  搜索及备份恢复通过。App 在 `7abf3ca3` 上首扫 1,002 秒，逐日对账
  6,240 个值无差异。该提交到发布提交没有 Go 差异，App 的实际计时仍归原候选。
- 2026-12-17 真机从 v0.9.0-rc.4 升级到 v0.10.0-rc.1，核心库从 40 升至 41。
  App 首扫 929 秒，无扫描失败，今天、7 天、30 天均有三端数据，`doctor` 报告
  0 个错误。用户决定首扫性能优化和解析方案重设计交由 `ad-ingest-redesign`
  承接，尚未安排版本。
- [v0.10.0-rc.1](https://github.com/kitdine/agent-deck/releases/tag/v0.10.0-rc.1)
  和 [v0.10.0](https://github.com/kitdine/agent-deck/releases/tag/v0.10.0)
  均已发布，标签同指 main 的 `c7a310e4636169c55389940b7aa070daa67fdb96`。
  发布预检 50096725033 通过，含桌面测试及三个 macOS 竞态分片。RC 发布
  50135421401 和正式发布 50217428096 成功，安装包校验值、公证和 CLI 提交号
  均核对一致。PR #150 的真实 Homebrew 检查三次因无 macOS runner 未运行，
  合并时按用户决定跳过。随后在同一发布提交的 main 运行 50096607499 通过。
- 已对照[稳定设计](../../../specs/cli-design.md)、[手册](../../../specs/cli-manual.md)
  和正式标签的英文说明。覆盖 ACP 历史补入、计价依据与价目表时效、小组件、
  Codex 用量解析 10 → 16 与会话解析 6 → 7 的首次整体重读、原子发布锁及旧锁
  人工恢复、核心库升级前备份与回退。旧写入器不可混用，回退至仅支持 40 的
  版本须恢复匹配的升级前备份。已删除或提前迁走的来源可能保留冻结的重复差额。
  同一主目录使用不同路径拼写可能重复登记来源和会话，并重复统计损坏行。

### 记录归档边界

会话树、ACP 来源、Antigravity 残片和计价四个专题已于 2026-12-16 归档。
小组件专题按用户确认的真机验收范围于 2026-12-19 关闭并归档。下列修复已随本版发布，
各自末轮均为 PASS，交付状态上的门禁依据齐全，已于 2026-12-17 完成证据收尾并
按[修复记录规则](../../../documentation-workflow.md#fix-records)归档。

- PR #130 的 [main 检查复用](../../fixes/main-push-ci-reuse.md)和 [Go 竞态分片](../../fixes/go-race-linux-shards.md)。
- PR #149 的[会话树重扫提示](../../fixes/session-tree-false-reindex-notice.md)。
- PR #149、#150 的[会话索引重读](../../fixes/session-reread-full-index-scan.md)和 PR #150 的[升级扫描进度](../../fixes/desktop-upgrade-scan-progress.md)。
