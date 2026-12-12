---
status: active
created: 2026-12-08
updated: 2026-12-12
---

# v0.10.0 版本契约（草案）

来源：`ad-v0100-iteration`。2026-12-08 用户指定「现在并行设计开发，到本地评审验收；Git 交付另定」，并于同日决定把 `codex-auto-review-pricing` 与 `antigravity-t3-acp-source` 纳入 v0.10.0。2026-12-09 用户决定两件事：其一，计价与会话树保持两个独立成员并串行推进（原话「那两个任务就不能串行吗  只有会话树完成并pr合并后 才开始执行计价任务」）；其二，`ad-iw8e` 调查出的两个 `internal/scanruntime` 缺陷「两个都纳入本版」，按 Lane A 交付。同日用户又决定纳入两条 Lane A 修复线：`ad-eu0w`（原话「纳入本版修」）与 `ad-0zhl`（原话「都纳入本版」，该决定同时覆盖四个 usage-scan 计数器的 specs 定义，已随 `c0ffcb2c` 写入）。本契约选择版本成员并定义版本联合验收；各专题或缺陷记录拥有各自的需求、技术方案和验收细则。

契约草案所在分支为 `t3/v0100-contract-design`，起草基线 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`（首稿提交 `08427e35`）。首稿时核对的 GitHub `main` 为 `e36484927f09d91987567da8dd989fb3c533852d`；截至 2026-12-09 仓库 `main` 为 `fe82b2f9`（含 v0.9.0 与 PR122–125），本草案与各成员基线暂不统一刷新，各成员合入前以届时 `main` 为基线并由各自任务核对。该 HEAD 只标识草案的起草基线；实际装配时重新核对目标主线及成员内容。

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
| 1. `assemble` | [ ] | [ ] |
| 2. `v0-10-0-contract` | [ ] | [ ] |

## 版本成员

2026-12-10，用户将 macOS 小组件的超大号布局、现有尺寸的字体和进度条可读性合并为一个功能，纳入本版，并明确超大号应覆盖额度以外的用途，可以新增小组件种类。2026-12-11，用户确认启动已登记的八张工单，随后选定两项新功能和四项账本修复。新增功能、Claude 额度文本兼容性和两条账本修复线分别列入下表。每项的设计、实现及验收按实际交付核证。

2026-12-12，用户确认将已有的 Codex 账本失效佐证问题转为 Lane B，并将含百分号路径的会话备份误读作为独立 Lane A 修复纳入本版。前者沿用原工单，后者新增一个成员。

| 来源 | 所属专题或处置 | 独立验收边界 |
| --- | --- | --- |
| `ad-macos-widget-readability` | `macos-widget-readability`：改善现有五种卡片在小、中、大号下的文字和进度条。超大号同时覆盖三端额度和至少一个非额度信息场景。优先设计新增的「客户端用量对比」；同时评估项目与会话活动、按重置时间排列的额度日程、模型构成与用量节律等场景。 | 超大号额度卡始终保留 Codex、Claude、Antigravity 三端，主副选择只决定顺序。只展示已报告的窗口、已用百分比和重置时间，缺数、归属未确认、过期或失效均在该端原位说明。额度编辑选项只列实际客户端，旧配置中的 `none` 只作为迁移输入。中号重排后仍拥挤时允许缩字，保留全部窗口和状态提示。非额度超大号须支持普通大号难以清楚完成的对比或定位任务；新增种类与既有种类的具体布局在专题设计中评审。 |
| `ad-bug-codex-subagent-rollout-attribution` | Lane B：`codex-session-tree-attribution`（分支 `t3/codex-session-tree-attribution`，已有提交 `fb9d152f`、`a6b73a8e`、`a107285f`、`9245bb1c`（任务 3 `terminal-and-json`，已通过评审并提交，分支 HEAD）；文档与任务进度见该专题 `tasks.md`） | 分别核对节点自身、通过引用聚合的全部后代和 Guardian 单独小计的用量及花费；树合计包含这三部分。发起者和响应 ID 均已确认、且仅在父侧观察到的 Guardian 请求，暂归发起会话所在树的 Guardian 小计，树和全局各计一次；不计入父自身，不创建虚构子会话，也不增加会话数。找到匹配子记录后，从 Guardian 小计移到子会话自身。普通 fork 独立归属，不计入父会话的后代。逐请求优先采用新格式 `token_usage_record`，仅该请求缺少新格式记录时回退旧格式；排除继承段，覆盖 19 个跨 turn 压缩对的去重，保持既有 schema 不变。 |
| `ad-codex-auto-review-pricing` | `codex-auto-review-pricing` 成员 A（任务 #1–#5；分支 `t3/codex-auto-review-pricing-design`，设计文档集与原型已提交（`8f3e9e38`、`22713796`），`9daf12e3` 为合并 `origin/main` 的提交，#1 首轮评审记录于 `0b2bc702`，结论 FAIL；#1 实现代码未提交，按串行决定暂停；文档评审、界面终版阶段与任务进度见该专题 `tasks.md` 及 `reviews/`） | 建立分层模型身份判定（免费政策 → 身份 → 费率），依据可核验证据区分 `response_fact`、`client_named_model`、`scoped_vendor_identity`（须同时命中时刻、端点 `official/exact` 及逐响应明写的凭据渠道证据）、`display_name`、`experimental` 与未知。生产身份表当前仅收 `codex-auto-review` 为 `display_name`、不含已证实区间，无 `response_fact` 且免费政策不适用的调用记为 `model_mapping_unproven`；区间映射、切分与 `response_fact` 路径经注入夹具身份表核对，保持缺证部分可见且不把推断或推定渠道呈现为计价依据。CLI、菜单栏与 Widget 一致呈现映射依据、部分计价与未计价原因；编译期计价版本纳入身份表摘要触发缓存失效；在隔离原生宿主与 2,226 个历史来源文件副本上完成对账，不改核心 schema、请求计价版本与桌面计价呈现版本，以计价架构评审通过的内容为准。 |
| `ad-price-catalog-staleness-hint` | `codex-auto-review-pricing` 成员 B（任务 #6–#9；分支 `t3/codex-auto-review-pricing-design`，设计文档集与原型已提交（`8f3e9e38`、`22713796`），`9daf12e3` 为合并 `origin/main` 的提交，#6 首轮评审记录于 `0b2bc702`，结论 FAIL；#6 的未提交实现在独立分支 `t3/pricing-catalog-freshness`（从 `fe82b2f9` 建立），按串行决定暂停；文档评审、界面终版阶段与任务进度见该专题 `tasks.md` 及 `reviews/`） | 在 `settings` 按 `content_sha256` 记录最近一次成功在线确认与最近一次更新尝试（文件导入永不算确认，内置快照沿用其 `retrieved_at`）。按 30 天（720 小时）界定 `current`、`stale`、`unverified`、`unknown`（区分 `time_missing` 与 `time_in_future`）、`unavailable`；`price status`、`usage summary|stats|sessions`（信封顶层价目表时效对象与 `stale` 时的 `price_catalog_stale` 警告）、`doctor` 与菜单栏健康页价目表时效检查项按统一时效规则判定（具体字段名与检查名以成员文档为准；`stale`/`unknown` 告警并点亮页脚点，正常带失败行仅展开不提示条）。目录损坏时 `price status` 与费用报告保留基线报错与退出码，桌面沿用现有恢复并在同日读取已有发布时按条件重投影；不自动联网，Widget 不显示时效，不改核心 schema，以计价架构评审通过的内容为准。 |
| `ad-antigravity-t3-acp-root-as-source` | `antigravity-t3-acp-source`（分支 `t3/9380ae2b`，已有提交 `b0d33b5d`（设计文档集）、`f3c911de`（任务 1）、`18e068de`（任务 2）、`b86b150d`（任务 3）、`c0ffcb2ccce1d7e558c1fcd00fd91e271296d21b`（任务 4 `acp-acceptance`，已提交并推送，同一提交把四个 usage-scan 计数器的定义写入稳定 specs）；文档与任务进度见该专题 `tasks.md`） | 枚举 `<home>/.t3/userdata/providers/antigravity/<实例>/antigravity-acp`（安全字符集名、256 子项 / 64 根上限、逐级 `O_NOFOLLOW` 白名单，仅读摘要库及侧车、两种日志和补全用会话库，排除 `settings.json`/`cache/`/`log/` 与自定义 `T3CODE_HOME`）。与原生根按逻辑 CLI 路径和响应键去重（主日志优先，CLI → App → IDE → ACP 按实例名升序）；按家族隔离摘要复核、项目借用与失败，任一根失败或枚举不完整时阻止误删与摘要改写；归入 `official`、`exact`、`effective_route`、`personal_subscription`。`watch` 指纹与 Desktop FSEvents 只请求来源刷新而不触发直接本地额度重检；不可读记录使用不含实例目录名的记录键，两个数据库、输出及便携备份不落盘、不输出实例目录名；保持 Core Schema 40、解析器、读取器、wire 与 App Group 版本不变；完成合成夹具测试、隔离冻结真实副本对账及英文发布说明条目。 |
| `ad-empty-state-lock-blocks-all-scans` | Lane A，按 2026-12-08 用户决定防止新版产生空锁或残缺锁（分支 `t3/empty-state-lock-triage`，已有提交 `990278b0`、`a4011f28`；评审与状态见该分支修复记录） | 新版只在锁内容完整后发布。发布前进程中断时，后续扫描仍可取锁。旧版遗留的空锁或残缺锁保留原文件，经人工确认后恢复。活跃持有者在整个持有期间保有独占权，正常释放后才交给下一位持有者。 |
| `ad-bug-statusline-capture-identity-refresh-race-flake` | Lane A，test-only 修复（分支 `t3/statusline-capture-race-flake-fix`，已有提交 `988a1743`、`0e99729e`；评审与状态见该分支修复记录） | 仅修改 `internal/quota/claude_local_commit_test.go` 与其修复记录，不修改生产代码及 `200ms` 生产期限。在虚拟时钟气泡内隔离竞态等待并按气泡边界回收全局读池，保留首次争用 `WriteUnresolved`、刷新提交后旧身份 `WriteDropped` 与空 `capture.Windows` 断言，通过竞态重复及变异核对。 |
| `ad-iw8e` | Lane A，按 2026-12-09 用户决定纳入 `internal/scanruntime` 的两个缺陷（分支 `t3/fix-scan-runtime-stale-round`，从 `main` 的 `fe82b2f9` 建立，独立复评 PASS，已提交 `f2219bab1e95f03dabb8c258e7562ffa42e31535` 并推送到该分支，未开 PR；修复记录 `docs/fixes/scan-runtime-stale-round.md` 已随该提交落地） | 两个缺陷各自的复现、修复与验收标准以该修复记录为准，本契约不复述缺陷内容。修复完成后按其记录核对范围，不改变其他成员的验收；交付前须先在届时 `main` 上重核与其他成员的文件交集（见下文第 6 点）。改动文件清单以该修复记录为准。 |
| `ad-eu0w` | Lane A，按 2026-12-09 用户决定纳入（原话「纳入本版修」）：watch 陈旧清单扫描（修复记录 slug `watch-stale-inventory-scan`，分支 `t3/watch-stale-inventory-scan`，从 `main` 的 `fe82b2f9` 建立；独立复评 PASS，修复提交 `a0fbf6067b3f768626345ab99d9d1efc51fbfa89` 与记录更正提交 `68d4abbdb0d112f2a9ce68aa1078eda24bf41b2c`，均已推送，未开 PR） | 复现、修复与验收标准以该修复记录为准，本契约不复述缺陷内容。修复完成后按其记录核对范围，不改变其他成员的验收；交付前须先在届时 `main` 上计算与其他成员的文件交集并写入该修复记录。改动文件清单以修复记录为准。 |
| `ad-0zhl` | Lane A，按 2026-12-09 用户决定纳入（原话「都纳入本版」）。Antigravity 读取计量修复 `fc0eb426` 已随 ACP [PR #133](https://github.com/kitdine/agent-deck/pull/133) 合入 `1d5eb399`。 | [归档修复记录](../../archive/fixes/antigravity-read-bytes-untraced.md) 第 3 轮评审通过，修复证据已核验。四个 usage-scan 计数器的定义随 ACP 任务 4 提交 `c0ffcb2c` 写入稳定 specs。组合验收仍须执行第 8 项。 |
| `ad-bug-claude-usage-progress-segment-parse` | Lane A，兼容 Claude CLI 2.1.340 `/usage` 的共享窗口进度段。 | 对照新旧及混合格式，核对会话、全模型周窗及按模型周窗的百分比和重置时间。陌生格式仍按原有错误分类处理。 |
| `ad-bug-widget-intent-options-stale-after-upgrade` | Lane B，`widget-intent-diagnostics`。主动 `doctor --full` 的只读安装包诊断与手工指引。 | 核对同一发布的宿主与扩展的两组主副槽。区分声明差异、证据不足与实际编辑器表现。规范安装与隔离升级分别验收。 |
| `ad-antigravity-torn-line-residual-cases` | Lane B，`antigravity-torn-proof`。双向共享经核验的取代证明、主备交接回归与菜单栏本轮汇总。 | 保留两个索引独立解析和提交，禁止用短前缀或互相背书放宽保护。由本专题引入 Core Schema 41。 |
| `ad-bug-codex-ledger-stale-proof` | Lane B，`codex-guardian-evidence`。记录实际互证关系，撤销失效的运行绑定并处理迟到副本。 | 不增加 SQLite 表或列。既有独立证据足够或所有可行历史结论一致时保留计量。缺证且结论有歧义时保留发生事实及既有冲突警告，待新证据再结算。按第 11 项核对。 |
| `ad-bug-backup-sqlite-uri-root` | Lane A，独立修复显式包含会话时对状态根路径的误读。 | 备份只包含所选根的会话。以第 14 项核对相邻目录并存和不存在两种情况。 |
| `ad-bug-codex-rollout-chunk-parity` | Lane A，原生用量行计数及完整累计区间去重。 | 限定为已接纳原生行的忽略计数、已证明完整覆盖的累计区间。部分重叠不推断差额。 |

**关联验收。** 会话树的四张账本工单按联合验收第 11 项逐一核对。未证实的输入形态只保留回归调查，不据此引入新的归属或性能规则。测试修复 `ad-bug-session-tree-stats-fixture-clock` 保留四处 30 天统计断言，`ad-bug-serving-first-batch-empty-index` 仅修午夜测试夹具与索引保护，保留 28 tokens、历史阻塞和最终覆盖判据。

**已合入的标本修复。** `ad-antigravity-cli-specimen-source-label` 已随 [PR #124](https://github.com/kitdine/agent-deck/pull/124) 合入。四组额度文本、两张截图、JSON 原键及产物摘要的核证见[归档修复记录](../../archive/fixes/antigravity-cli-specimen-source-label.md)。该项不重复装配。

两个计价成员分别核对并记录结果，装配时按同一完整专题纳入。对计价结果检查 CLI、菜单栏和 Widget 的实际渲染：计价依据与部分未计价状态均可辨认。Memories 来源仅作为会话归属设计输入，仍 deferred，不纳入实现与版本验收。

**新成员范围、非目标与发布载体。**
- `widget-intent-diagnostics` 仅补充正常主动 full 的文本与 JSON。现有登记五态、健康计数、quick 和桌面路径不变。由专题说明同版识别、使用限制和安全核对步骤，版本收口时合入 CLI 规范、手册及发布说明。
- `antigravity-torn-proof` 只在同一状态根、会话和物理文件上核实完整前缀与取代关系。菜单栏仅显示 App 收到的本轮所有客户端合计，不新增来源明细。由专题交付稳定契约变更和升级、备份、退回及首次无证明的限制，版本收口时核入规范、手册与发布说明。
- `codex-auto-review-pricing`：涵盖成员 A（#1 `identity-table`、#2 `identity-resolution`、#3 `identity-reporting`、#4 `identity-desktop`、#5 `identity-acceptance`）与成员 B（#6 `catalog-freshness`、#7 `freshness-reporting`、#8 `freshness-acceptance`、#9 `freshness-health`）。非目标：生产身份表不设未经证实的推断区间；不读取 `raw_response_completed.guardian`（由 `codex-session-tree-attribution` 承担）；不改核心 schema、请求计价版本与桌面计价呈现版本，以计价架构评审通过的内容为准；不在 Widget 显示价目表时效，不新增系统通知，不自动联网。稳定契约回写载体为其 `tasks.md`「主题收尾：稳定契约回写」（覆盖 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md`）。发布说明条目专节已在其 `tasks.md` 的「发布说明条目」落地（随 `8f3e9e38` 提交，其 `tasks.md` 评审 Round 10 通过），以其为载体；本契约不写正文。其 `tasks.md` 的「开始条件」仍按旧的两类实现基线写法，待按用户 2026-12-09 的串行决定对齐。
- `antigravity-t3-acp-source`：涵盖 4 个任务（1. `acp-root-admission`、2. `acp-source-discovery`、3. `acp-watch-refresh`、4. `acp-acceptance`）。非目标：本版不标示「经 T3 派发」；不做存量导入的应用内提示；不为经 T3 派发的会话另设辅助会话规则；不支持自定义 `T3CODE_HOME` 或其他 T3 提供方；不将 ACP 路径纳入扩展清点、额度门禁、StatusLine 或可执行文件查找；不修改 T3 文件；不提升 Core Schema 40 及任何解析器、读取器、wire 或 App Group 版本。发布说明载体为其 `tasks.md#发布说明条目`（英文，`## Features` 与 `## Upgrade and Compatibility`，覆盖需求第 17 项六点且不含具体 Token 或金额数字，并写明删去 v0.9.0 与 v0.9.0-rc.4 的已知局限条目）；稳定契约回写载体为其 `architecture.md#12-契约改动清单`。

**成员间重叠、Schema 版本与合入顺序。**
- **本版最终目标为 Core Schema 41。** 2026-12-11 用户确认「接受 schema 41，保留完整共享证明，并尽量复用兼容的旧快照」。下条中的 40 是此前成员各自的基线。核心库升级由 `antigravity-torn-proof` 单独承担，其他成员不另占版本号。同步核对 Go、Swift 的版本上限、备份还原和桌面发布兼容性。新版本仍须校验身份、代际、窗口及其他失效条件，不能仅凭版本号复用。旧程序打开新版库会遇到 `schema_ahead`。降级须配合升级前备份和匹配的旧程序，先评估新增数据，禁止直接改低版本号。本契约不授权迁移或恢复真实数据。
- **账本与计价。** 主线 `cd8dd626` 已包含会话树合并提交 `6355a28b`。累计区间去重候选 `6902f1be` 将用量解析版本从 15 升到 16。组合核对时先纳入该变更，再核 `codex-guardian-evidence` 的来源重读、冻结历史和互证恢复，避免重复入账、转移佐证或丢失运行绑定。以最终实现核对解析版本，不预设该专题另占版本号。计价成员 A 的 C3 对账两侧须使用一致的账本规则，先核对身份键集合，差集非空即停并报告；历史对账只支持其实际比较的候选。需要再次读取历史副本时另核授权。
- **备份与双库证明。** 独立备份修复和 `antigravity-torn-proof` 均涉及 `internal/store/store.go` 的文件路径处理，且会话备份读取与证明清除先后作用于同一份快照。后合入者须按实际提交复核路径编码、只读与非创建约束，联合执行第 13、14 项。不得为解决冲突回退任一方的保护。
- **Core Schema 与版本常量**：小组件成员加入前，已核对的成员沿用 Core Schema 40。`empty-state-lock` 仅改锁发布；`statusline-capture-race-flake-fix` 仅改测试；`codex-session-tree-attribution` 只调整解析游标版本与派生缓存头 `TreeIndex`；`codex-auto-review-pricing` 不改核心 schema、请求计价版本和桌面计价呈现版本；`antigravity-t3-acp-source` 不改 schema、解析器、读取器、wire 和 App Group 版本。`ad-iw8e`、`ad-eu0w` 和读取计量修复按各自评审的实际改动清单核对。新小组件所需的快照字段、Intent 选项及旧配置兼容性在其架构阶段逐项确认，装配时再核对版本影响。
- **文件、接口与金标/夹具交叉**：
  1. `codex-auto-review-pricing`（9 个任务）与 `codex-session-tree-attribution` 的逐任务交集与性质如下（两成员各自文档与任务进度见各自 `tasks.md`）。**依据与时点声明**：下表文件集合取自 2026-12-09 的成员任务矩阵（`codex-auto-review-pricing` 任务矩阵已通过评审，其「开始条件」待按串行决定对齐）以及 `codex-session-tree-attribution` 已提交改动（`a6b73a8e` 与 `9245bb1c`，后者为 `terminal-and-json`（任务 3）在 `cmd/agentdeck` 的改动）；只覆盖任务矩阵明确点名的文件，矩阵未点名的测试文件不在交集统计内；各任务实现前须在届时基线重新计算交集。

     | 计价任务 | 与会话树重叠的文件／生成基线 | 性质（文本层或语义） |
     | --- | --- | --- |
     | #1 `identity-table` | `internal/usage/request_pricing.go`、`internal/usage/usage.go`（`a6b73a8e`）；另有派生缓存头耦合（`internal/desktop/derived_cache.go`） | **文本层**（同文件不同区域改动）；另：`internal/desktop/derived_cache.go` 的缓存头同时含计价编译版本与会话树新增的树索引标识（`TreeIndex`），#1 改变计价编译版本后，涉及该缓存头的端到端缓存失效与复用回归由 #4 在含后者的基线上验证 |
     | #2 `identity-resolution` | `internal/usage/usage.go`、`internal/usage/request_pricing.go`、`internal/usage/catalog_pricing_test.go`（`a6b73a8e`） | **语义交叉** + 文本层：`a6b73a8e` 在 `internal/usage/usage.go` 修改了 `readPriceResolver.priceForEvent`，对非执行作用域事件（如仅父侧观测到的 Guardian 转发响应）直接返回未归因路由，计价 #2 的路由取证与诊断路由判定均依赖该方法，这一交叉由计价 #2 在其包级验证里、于届时基线上核对，计价任务矩阵须在该任务开工前补入对应验证条目；`internal/usage/catalog_pricing_test.go` 亦不只是文本层，`a6b73a8e` 改写了其中涉及 Guardian 与懒回填用例的行为期望（旧版来源须先整体重放且内部继承 meta 不重置已证 owner 设置），属于计价 #2 须保持通过的基线变化；`request_pricing.go` 为文本层重叠 |
     | #3 `identity-reporting` | `internal/usage/usage.go`、`internal/usage/pricing_report.go`（`a6b73a8e`）；`cmd/agentdeck/main.go`（`terminal-and-json`（任务 3）） | **语义交叉** + 文本层：`a6b73a8e` 改写了 `usage.go` 的树作用域汇总遍历并在 `pricing_report.go` 新增树计价折算合并，须与 #3 的映射与未计价汇总口径一致；`cmd/agentdeck/main.go` 为文本层重叠，且 #3 经 `pricing_text.go` 输出的调用明细由会话树 `terminal-and-json`（任务 3）改动的 `session show` 与交互式查看器路径（`session_show_text.go`、`session_viewer.go`、`session_viewer_data.go`）消费 |
     | #4 `identity-desktop` | `internal/usage/presentation.go`（`a6b73a8e`，仅追加一行树告警）；缓存头与夹具生成器基线是验证依赖，不是改动重叠（计价任务矩阵中 #4 不改 `internal/desktop/derived_cache.go` 与 `internal/desktop/fixtures_test.go`） | **文本层**（`presentation.go` 相邻位置）+ **验证依赖**：`internal/desktop/derived_cache.go` 的缓存头同时含计价编译版本与会话树新增的树索引标识（`TreeIndex`），#4 负责的缓存失效与复用回归须在含后者的头部上验证。`a6b73a8e` 改动了夹具生成器 `internal/desktop/fixtures_test.go`，但未改动 `desktop/fixtures/v1/snapshot-complete.json`、`snapshot-empty-client.json`、`cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json` 与 `gui-json-contract.json`；这些产物仍在 #4 的实现基线（含会话树的 `main`）上重新生成（#4 不改 `cmd/agentdeck/main.go` 与 `internal/usage/usage.go`） |
     | #5 `identity-acceptance` | `cmd/agentdeck/main.go`（`terminal-and-json`（任务 3）；若 #6/#7 先实现则复用该处改动）；原生验收共用脚本与宿主（见第 4 点） | **文本层**（与 `terminal-and-json`（任务 3）改动位置分离）；但专题内依赖 #3、#4，历史副本对账须以含会话树的 `main` 为合并基，且与会话树 `isolated-acceptance` 共用注册检查脚本与本机 WidgetKit 宿主 |
     | #6 `catalog-freshness` | `internal/usage/usage.go`（`a6b73a8e`）；`cmd/agentdeck/main.go`（`terminal-and-json`（任务 3）） | **文本层**（改动位于价格状态与时钟接入路径，与会话树改动位置分离；无上游计价任务依赖） |
     | #7 `freshness-reporting` | `internal/usage/usage.go`（`a6b73a8e`）；`cmd/agentdeck/main.go`（`terminal-and-json`（任务 3）） | **语义交叉** + 文本层：`a6b73a8e` 重构了会话列表与统计读取路径，会话树 `terminal-and-json`（任务 3）调整了 `cmd/agentdeck/main.go` 中的 `usage sessions` 调用、信封覆盖包装及文本渲染入口；计价任务矩阵对旧 `usage sessions` 调用与渲染形态的假定在含会话树的 `main` 上会过期，#7 须按该基线的实际形态接入信封顶层价目表时效字段、警告与文本提示（具体字段名以成员文档为准） |
     | #8 `freshness-acceptance` | 无直接文件重叠 | **零直接文件重叠**，但在 `codex-auto-review-pricing` 内部依赖 #7 与 #9，须待两者在含会话树的 `main` 上完成后推进 |
     | #9 `freshness-health` | `cmd/agentdeck/main.go`（`terminal-and-json`（任务 3）；#9 只在 `doctor` 命令传入 `Now`）、`internal/desktop/serving_cache_test.go`（`a6b73a8e` 在 `TestServingSnapshotHonorsTheRequestedRecentLimit` 内改 6 行；#9 改动的测试位置实现时核对） | **文本层**：无语义交叉。`a6b73a8e` 虽改动夹具生成器 `internal/desktop/fixtures_test.go`，但未改动三份夹具产物，#9 不改该生成器，产物仍在其实现基线（含会话树的 `main`）上重新生成 |

     另：两成员设计阶段均触及共享原型 `prototype/src/Cli.jsx`（会话树提交 `fb9d152f` 与计价设计稿（`8f3e9e38`）修改位置隔行，三方合并无冲突）。

     **重叠表更正（2026-12-09，依据只读调研并经核对）：** (a) 上表 #4、#9 与会话树的重叠只在文本层与验证依赖，没有语义交叉，原表对这两行的性质写得过重；(b) 表中未单列一项键空间变化：`a6b73a8e` 的 Codex 响应账本把 Codex rollout 的用量事件键改为 `codex:response:<响应摘要>:<scope>:<thread>`（`codexLedgerKey`，`scope` 取 `execution` 或 `guardian`，`thread` 是锚定线程；归并范围与锚定线程进入键，物理路径不进入；会话树 `architecture.md` 所述「响应命名空间与响应 ID」是另一层的去重候选键，不是事件键全文）。只有响应账本事件使用该命名空间，且重置读取某 Codex rollout 来源时，该来源的非账本事件被删除后重建（`internal/usage/usage.go` 的 `NOT GLOB 'codex:response:*'` 删除语句）。`session_id` 取值：执行记录为执行线程；仅在父侧观察到、尚未匹配子记录的 Guardian 记录为发起线程，键的 `scope` 为 `guardian`；归属未定的记录同样落在发起线程，证据里的范围标为 `unplaced`；已匹配到子执行记录的 Guardian 请求，`session_id` 为子执行线程，键仍以 `guardian` 加发起线程锚定。`ParserVersion` 由 10 升为 12。计价 #2、#3、#5、#7 读取的会话与请求键空间因此依赖会话树的数据模型（#5 对账导出以 `client` 与 `event_key` 摘要为身份键），依赖是单向的：会话树分支不引用计价的身份表、`ModelResolution` 或价目表时效；(c) 以 `git merge-tree --write-tree` 只读核对，`t3/codex-auto-review-pricing-design`（`0b2bc702`）与 `t3/codex-session-tree-attribution`（`9245bb1c`）互相合并 0 冲突；计价工作树里尚未提交的 #1 改动（`internal/usage/usage.go`、`internal/usage/request_pricing.go`）与会话树改动的行区间也不相交。该结论只覆盖这两个提交与当时的未提交改动，不代替各任务实现前在届时基线上重新计算交集。
  2. `codex-auto-review-pricing` 内部共用文件：`cmd/agentdeck/main.go` 由 #3、#5、#6、#7、#9 共用（#4 不改此文件）；`internal/usage/usage.go` 由 #1、#2、#3、#6、#7 共用（#4 不改此文件）；`cmd/agentdeck/e2e_test.go` 由 #6、#7、#9 共用（#5 与 #8 不改此文件）；`cmd/agentdeck/testdata/phase7/gui-json-contract.json` 由 #3、#4、#6、#7、#9 共用；#4 与 #9 共用 `apps/macos/AgentDeckShared/DesktopWire.swift`、`apps/macos/AgentDeckApp/DesktopCopy.swift`、`MenuBarViewModel.swift`、`Localizable.xcstrings` 及三份桌面逐字节生成产物（`desktop/fixtures/v1/snapshot-complete.json`、`desktop/fixtures/v1/snapshot-empty-client.json`、`cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`），#9 另改 `desktop/fixtures/v1/health-vocabulary.json`、`desktop/fixtures/v1/verify.swift` 与 `internal/doctor/doctor_test.go`。专题内部的任务依赖与金标再生次序以 `codex-auto-review-pricing` 通过评审后的 `tasks.md` 为准。
  3. `antigravity-t3-acp-source`（任务 1–4）与 `codex-session-tree-attribution`（任务 1–5，含 `a6b73a8e`）无生产代码文件重叠；ACP 任务 3 修改 `internal/watch/watch.go`（`AntigravityFingerprint`），与 `ad-eu0w`、`ad-iw8e` 的改动文件不同，三者的文件级与合并级结果见下文第 6 点；任务 4 修改 `cmd/agentdeck/e2e_test.go`（与 `codex-auto-review-pricing` #6、#7、#9 共用该文件）。ACP 任务 4 设有 `cmd/agentdeck/testdata/phase7/gui-json-contract.json` 形状不变的停止规则（变化即停下来报告）；当 `codex-auto-review-pricing`（#3/#4/#6/#7/#9）合法改变并重生成该金标时，ACP 任务 4 的停止规则以届时 `main` 上的该金标为基线（仅校验 ACP 自身改动不引入形状变化，而非要求金标停留在计价合入前的旧形状）。
  4. 原生验收脚本与宿主共用：`codex-session-tree-attribution` 的 `isolated-acceptance`（任务 4）与 `codex-auto-review-pricing` #5 共用 `scripts/check-macos-widget-registration.sh`（#5 扩展该脚本的注册前检查选项并保持默认调用行为不变）与本机 WidgetKit 宿主。会话树任务 4 使用当时已有的默认注册检查，完成本专题的原生验收。计价 #5 在会话树合入后扩展该脚本；届时在同一宿主串行核对原有默认调用和新增的注册前检查。

     **WidgetKit 实机时段由版本主控统一签发。** 此规则应用于会话树任务 4、小组件可读性任务 4 和计价任务 5。版本主控在 Beads 的 `ad-v0-10-0-contract-assemble` 中按 Mac 记录项目内机器代号、验收任务、轮次和唯一执行者。同一台 Mac 的所有账户共用一项占用记录。执行者须在启动隔离 App、读取首次登记基线或进行任何宿主操作前，核对该记录明确将本轮签发给自己。准备合成夹具和离线分析可并行。

     执行者完成本轮移卡、注销、夹具清理和正式登记复查后回报结果，由版本主控记录释放，再签发下一轮。中断、清理失败或无法复查时保留原占用。主控先确认原执行者已停止，再在同一轮记录唯一获准接手者，由其完成原轮收尾。未收到释放记录前，其他任务和账户均须等待。初次启用排班或主控交接时，先核对既有验收是否尚在进行或遗留登记，将未完成轮次纳入占用记录。时段签发仅协调同机执行，操作本身仍遵守该专题已有授权。
  5. 规范文档与版本历史交叉：`antigravity-t3-acp-source` 任务 4、`codex-session-tree-attribution` 的 `contract-closure`（任务 5）与 `codex-auto-review-pricing` 主题收尾均修改 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md`。其中 `antigravity-t3-acp-source` 任务 4 已明确在 `docs/specs/cli-design.md` 末尾版本历史表新增版本行，其余成员是否新增版本行视各自收尾而定；凡同时修改该表的成员，后合入者须基于届时最新 `main` 顺延版本号。
  6. `empty-state-lock-triage`（`internal/store/store.go`、`internal/store/lock_publication_test.go` 与修复记录）及 `statusline-capture-race-flake-fix`（`internal/quota/claude_local_commit_test.go` 与修复记录）的无文件或夹具重叠结论，仅覆盖当时已比较的成员。新小组件专题需逐项核对 Widget 视图、展示模型、配置、共享原型及测试与会话树、计价等成员的交集。
     三条 Lane A 修复不适用上句的无重叠结论，按实际文件交集如下（只读核对：文件清单取自提交差异，合并结果取自 `git merge-tree --write-tree`；结论只覆盖这些提交，其后的新提交须重核）：
     - `ad-iw8e`（提交 `f2219bab`）改 `internal/scanruntime/scanruntime.go`、`serving.go`、`serving_test.go`、`stale_round_test.go` 与其修复记录。修复记录已落地，写明改动文件，并记录与会话树分支、ACP 分支没有同文件改动。会话树改的是同包另两个测试文件 `codex_rollout_attribution_test.go`、`source_path_test.go`，ACP 新增的是 `antigravity_acp_test.go`，均非同一文件。`f2219bab` 与 ACP `c0ffcb2c`、与会话树 `9245bb1c` 的合并均无冲突。
     - `ad-eu0w`（提交 `a0fbf606`）改 `cmd/agentdeck/main.go`、`cmd/agentdeck/antigravity_test.go` 与其修复记录。ACP 分支在 `git diff fe82b2f9...c0ffcb2c`（相对其与 `fe82b2f9` 的 merge-base `72bf95ea` 的自身改动）中未改这两个文件（它改 `internal/watch/watch.go` 的原生指纹函数及 `cmd/agentdeck/e2e_test.go`、`antigravity_acp_test.go`），故文件级无交集；会话树 `9245bb1c` 的改动含 `cmd/agentdeck/main.go`，计价 #3、#5、#6、#7、#9 同样改该文件，文件级有交集，计价各任务的交集待其在含会话树的 `main` 上开工时重核。`a0fbf606` 与 `c0ffcb2c`、与 `9245bb1c` 的合并均无冲突；`watch-stale-inventory-scan` 记录预告的快照构造冲突在这些提交上未出现，语义核对仍须做（见合入顺序）。
     - `ad-0zhl` 的改动文件以 `fc0eb426` 相对其父提交的差异为准。与 `1d5eb399` 至 `159f1bda` 的后续主线改动相交的生产文件为 `internal/session/session.go` 和 `internal/usage/usage.go`。装配时还须按实际组合候选重算交集，核对两域读取、重试与残片证明对计量的影响。
     - `a0fbf606` 与 `f2219bab` 互相合并无冲突；ACP `c0ffcb2c` 与会话树 `9245bb1c` 之间，两者各自相对其与 `fe82b2f9` 的 merge-base（ACP 为 `72bf95ea`，会话树为 `3f5530da`）的自身改动，即 `git diff fe82b2f9...<提交>`，没有同文件，合并无冲突。本节文件集合均按这一写法取得。
- **合入顺序与实现基线**（区分「整个专题的合入」与「任务的实现基线」；计价任务按下述串行顺序在含会话树的 `main` 上实施，上表「性质」列只决定开工时的重核重点）：
  - 两个独立 Lane A 修复（`empty-state-lock-triage` 提交 `990278b0`、`a4011f28`，`statusline-capture-race-flake-fix` 提交 `988a1743`、`0e99729e`）与当时已核对的成员无重叠（见文件与夹具交集第 6 点），获交付授权后可优先合入 `main`。
  - **合并注意（`ad-eu0w` 与 ACP）**：`watch-stale-inventory-scan` 修复记录的两轮评审小节与 Beads `ad-eu0w` 的评论预告：`t3/watch-stale-inventory-scan` 与 ACP 成员分支 `t3/9380ae2b` 都改了 watch 的快照构造那几行、装配时会冲突（`scan-runtime-stale-round` 记录的结论相反）；`ad-eu0w` 修复记录的「与其他分支的交集核对」一节已更正这条预告，该记录更正已通过独立文档评审并以提交 `68d4abbdb0d112f2a9ce68aa1078eda24bf41b2c` 提交、推送（只改修复记录，代码与测试仍是 `a0fbf606` 的内容），Beads `ad-eu0w` 已追加更正评论；只读合并在 `a0fbf606` 与 `c0ffcb2c` 上未出现文本冲突（ACP 改在 `internal/watch/watch.go`，`ad-eu0w` 改在 `cmd/agentdeck/main.go`）。无论是否冲突，合并后都必须核对 ACP 的根覆盖仍在原生指纹函数内。
  - `ad-iw8e`、`ad-eu0w`（Lane A）获交付授权后，合入 `main` 前须以届时 `main` 重核第 6 点的交集并写入各自修复记录：`ad-iw8e` 的记录已含对会话树与 ACP 的核对，基线变动后重核；`ad-eu0w` 的记录已含对 ACP `c0ffcb2c`、会话树 `9245bb1c`、扫描修复 `f2219bab` 的交集核对，基线变动后同样以届时 `main` 重核；装配后的语义核对（ACP 根覆盖仍在原生指纹函数内）尚未执行。文件交集若非空，后合入者基于届时最新 `main` 重核。
  - `antigravity-t3-acp-source`（任务 1–4）与 `codex-session-tree-attribution`（任务 1–5，含 `a6b73a8e`）无生产文件重叠，可并行实施并各自按整专题合入 `main`；两者仅在收尾阶段共用 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md`，后合入者基于届时最新 `main` 文本叠加修改（若同时更新版本历史表则顺延版本号）。
  - `codex-session-tree-attribution` 与 `codex-auto-review-pricing` 的基线与合入边界：
    - **串行顺序（用户 2026-12-09 决定，原话「那两个任务就不能串行吗  只有会话树完成并pr合并后 才开始执行计价任务」）**：`codex-session-tree-attribution` 与 `codex-auto-review-pricing` 仍是两个独立成员，不合并。计价的实现任务（#1 至 #9）在会话树专题完成、其 PR 合入 `main` 之后才开始或继续；计价的设计文档工作（架构、任务矩阵、界面文档与评审）不受此限。此前「计价任务先行在当前 `main` 上并行实现」「实现基线待用户在合入后的 `main` 与会话树分支提交之间决定」的写法由本决定取代：计价各任务的实现基线统一为含会话树的 `main`，不再分两类基线。
    - 会话树先合入的顺序只约束计价实现。按用户 2026-12-10 的交付授权，已完成并通过门禁的独立修复与 ACP 成员可各自开 PR，完成 CI 和评审后合入 main。
    - **合入后的重核重点**（计价各任务在含会话树的 `main` 上开工时逐项重核，不再区分先后两类）：#1、#6 的文本层重叠与 #1 的派生缓存头耦合（其端到端回归在 #4 于含 `TreeIndex` 的基线上验证；#6 的 `e2e_test.go` 与 `gui-json-contract.json` 在该基线上重核并按需再生）；#2、#3、#4、#7、#9 的语义交叉、键空间依赖与夹具再生（重点核对 `readPriceResolver.priceForEvent` 语义交叉、`catalog_pricing_test.go` 行为期望、`derived_cache.go` 缓存头耦合、会话树 `terminal-and-json`（任务 3）后的 `usage sessions` 与 `session show` 形态，并在该基线上再生桌面与端到端金标）；专题内依赖它们的验收任务（#5 依赖 #3/#4，#8 依赖 #7/#9）随其后。会话树任务 4、5 若再引入代码修复，计价相应任务在开工时已含其合入内容。
  - 各成员合入前均以届时 `main` 为基线并由各自任务核对（ACP 与计价在 `cmd/agentdeck/e2e_test.go`、`gui-json-contract.json` 与 `docs/specs/` 上的交叉按上文规则处理）；本契约草案与各成员设计基线暂不统一刷新。

## 联合验收

小组件联合验收覆盖普通超大号在桌面和通知中心的实际呈现。用同一份数据核对五种卡片原有尺寸的窗口名、数值和轨道，包括中号四个额度窗口连同状态提示均可读；用一端缺数据而另两端正常的样例核对超大号额度卡。系统额度编辑器中不能出现「无」，已有配置应能正常打开，并在超大号补齐三端。非额度超大号须能在相同时段直接比较客户端或完成专题已评审的其他新增信息任务；核对缺数和部分计价，不把缺失值当零。验证中英文、长标签、明暗或单色呈现、辅助功能可读性及会话树和计价原有口径。专题收口时将最终种类、支持尺寸、配置迁移及显示语义同步到稳定产品契约与使用说明。

额度卡以来源实际报告过或有供应方依据的窗口组合验收，保留窗口、重置时间及状态。人为增加模型数量的压力样本只用于检查布局极限。旧大号原位升级时，副端为空且公开配置不能区分历史来源的，保留主端单列；用户主动选择不同副端并保存后再显示第二列。验收另覆盖明确保存的双端、重复端和旧版「无」，并用未编辑对照卡检查打开、退出及重启是否改变显示。

以下各项以同一组合候选为准。第 1 至 9 项用可重复输入验证，第 10 项在 RC 实机时段核验升级，第 11 项按账本回归场景分别记录来源依据与结果。第 12、13 项核对两个新增专题与旧成员的交互，第 14 项核对会话备份的来源隔离。涉及正式安装的步骤另行授权。

1. 两个进程竞争同一把锁时，只有一个能取得它。让持有者保持活跃并在持有期间再次发起竞争，确认锁未被替换、竞争者始终无法取锁或开始扫描；持有者正常释放后，确认下一位持有者能取锁并完成扫描。新版进程在发布前中断后，后续扫描应能完成。分别预置旧版空锁和残缺锁，确认系统提示人工处理且保留原文件，再在隔离夹具中完成人工确认与恢复，验证扫描恢复。
2. 同一组合夹具包含用量可区分且非零的父自有请求、子与更深层后代的自有请求、独立普通 fork 的自有请求，以及发起者和响应 ID 均已确认的 Guardian 请求，并同时包含有价与未计价调用。逐请求预先列出归属、用量、按已确认计价依据算出的金额及未知金额项；未知金额保持未计价，不按零元处理。分别核对父自身、全部后代、Guardian 小计、树合计、独立 fork 和全局合计。仅有父侧记录时，Guardian 请求只进发起会话所在树的 Guardian 小计，父自身与会话数不变；匹配子记录到达后，该请求从小计移至真实子会话，不再单计。重复输入、重扫及子记录先到时，每个请求在其所属树和全局各计一次，最终归属一致；同一计价依据下，迁移前后的树与全局计价总额稳定，未知金额仍可见。
3. 针对同一数据和相同汇总口径查看 CLI、菜单栏、Widget 实际输出；金额、计价依据及部分未计价状态在相应投影中一致：在默认构建下核对生产身份表（无 `response_fact` 且非免费的 `codex-auto-review` 呈现 `model_mapping_unproven`）；注入夹具身份表下的已证实区间、`response_fact` 与部分缺价状态核对走计价成员带验收标签的构建与验收宿主，该路径的证据不构成对发布构建的证明。单独用过期和未过期的本地价目表核对 CLI `price status`、费用报告、`doctor` 时效提示及菜单栏健康页价目表时效警告与同日重判（具体字段名与检查名以成员文档为准）。交叉核对 `usage sessions` 输出：同一结果中同时携带会话树字段与信封顶层的价目表时效字段（具体字段名以两成员文档为准），原有数组形状不变，既有警告码与 `partial` 语义保持，两个成员新增的警告并存。
4. 在隔离临时 home 中预置原生 Antigravity 根与多个合成 ACP 实例根（含跨根同 `conversation_id` 副本、主备日志、缺模型名需补全会话库、`app_data_dir` 合法与非法样本、白名单外 `settings.json`/`cache/`/`log/` 标记、零值时间摘要行及虚构实例目录名）。核对首次扫描、`usage`/`session`/`doctor`/`backup`/`watch` 与 Desktop 监视路由：同一次响应只计一次、按优先级去重并归入 `official`、`exact`、`effective_route`、`personal_subscription`；任一 ACP 根不可读或超上限时，原生会话与其他正常 ACP 实例不重读、不标部分覆盖且不误删或误改写为只有摘要；删除实例且完整重枚举后索引移除而历史用量保留；ACP 事件只请求来源刷新而不触发直接本地额度重检，`watch` 对稳定根级问题不反复重扫；两个数据库字节、扫描警告、JSON/NDJSON、`doctor`、Desktop 健康与便携备份归档均不含白名单外标记或实例目录名。另在隔离冻结副本上按执行守卫完成真实副本对账，并核对 `antigravity-t3-acp-source` 英文发布说明条目。
5. 核对 `statusline-capture-race-flake-fix` 在组合候选上的范围与稳定性：除 `internal/quota/claude_local_commit_test.go`（及其修复记录）外无该成员引入的生产代码差异，`200ms` 生产期限保持不变，并在组合候选上重复运行对应竞态用例全部通过。
6. 核对 `ad-iw8e` 在组合候选上的范围与稳定性：以其修复记录登记的验收标准与改动文件为准，在组合候选上重跑该记录指定的回归并全部通过，确认实际改动文件与记录一致、无记录之外的生产代码差异，且修复记录中的交集核对结果在组合候选上仍成立。本条不复述缺陷内容。
7. 核对 `ad-eu0w` 在组合候选上的范围与稳定性：以其修复记录（`watch-stale-inventory-scan`）登记的验收标准与改动文件为准，在组合候选上重跑该记录指定的回归并全部通过，确认实际改动文件与记录一致、无记录之外的生产代码差异，且修复记录中的交集核对结果在组合候选上仍成立，并确认 ACP 根覆盖仍在原生指纹函数内、快照没有在共享函数之外另行拼接原生指纹。本条不复述缺陷内容。
8. 在实际组合候选上按 [`ad-0zhl` 归档记录](../../archive/fixes/antigravity-read-bytes-untraced.md) 复跑两域读取、协调器隔离、追加、冲突副本、证据与备用日志恢复、服务收尾和发布重试的定向回归。核对实际记录流的读量、前缀校验的排除规则及未开启跟踪时的行为。记录候选提交、与 `fc0eb426` 的交集、命令和结果。原修复通过及中间基线复跑均不替代本项，装配不得跳过。
9. 用已记录的 Claude CLI 2.1.340 共享窗口样本、旧格式与混排对照，验证进度段不改变百分比或重置时刻。分别验证共享行缺失、未知形状、时区异常及单模型异常的处理。历史菜单栏提示的成因依实际探测输出核实，单独的解析器用例只证明相应输入行为。
10. 由 Widget 任务 4 在 RC 隔离时段核对四条原位升级路径。保留 v0.7.5 直升、经 v0.9.0 不编辑及只改主端三条路径。第四条直接从 `72bf95ea` 的隔离构建新建测试卡后升级。v0.9.0-rc.4 和 v0.9.0 同源，build 32 仅标识现场报告。各路径使用专属测试身份、位置与递增构建号。分别记录双包声明、原卡与新增对照卡的中英文选项、退出写回、保存 Antigravity、重载与重启后的回读。异常时先保存证据，沿用既有隔离及收尾要求。
11. 按 AD134-RC-20261212 的回归输入先核对准确性和归属，后核对读取成本。每组分别记录真实可达依据、复现结果及未证情形。
    - `ad-bug-codex-rollout-chunk-parity`：同一轮两次旧记录先到、等量 U、累计 U 与 2U，核对全读、各分段与重建均为 2U。旧 100/100、原生 200/300、原生 300/600、旧 300/600 的对照总量为 600。另核已导入的原生用量行不会再增加 `ignored_non_usage`。
    - `ad-bug-codex-ledger-stale-proof`：同位改写保留响应键时，核对旧来源绑定失效与合法新来源重绑。原来源已互证 100，新来源仅报 200、随后再报 300 或同批给出两者，均保留 100，直至有新独立佐证或原互证确因改写而撤销。副本接管归属不能继承原佐证。对等价的有效观察历史，核对同批、分批、重扫和重建的请求次数、计量、归属、警告与运行绑定。两执行线程曾共同匹配同一 Guardian 时，不能仅因该请求端消失就把一笔 200 计为 400。用同轮多个来源变化验证不会依据尚未更新的旧记录撤销已成立的互证。分别覆盖从 v0.9.0 升级时来源可读和已缺失、旧账本无关联信息、旧程序回写及无变化扫描。证据不足且可能历史会改变结论时，核对仅保留发生事实、沿用 `session_tree_response_conflict`，新独立证据到达后能重新结算。不得推定已丢失的历史关系。
    - `ad-bug-codex-rollout-resume-evidence`：Guardian 根轮次证据互相矛盾时，全读与续读都应拒绝不一致的绑定，归属和告警相同。开头第 17 个未证实轮次的证据迟到时，分段续读应完整恢复该轮次的归属，并与同一输入的全读结果一致。
    - `ad-bug-codex-rollout-unpaired-reread`：超过 8 个未配对的 raw 响应后追加无关原生响应，回归预期为继续增量读取、不触发整体重读，既有计量与归属均不退化。记录两次追加各自的读量。该探针的预期与原架构允许的溢出回退分别记录，是否新增性能约束待可达性核证后裁定。

12. 在包含计价任务 9 的组合候选中，对照同一构建禁用新增探测的结果，核对主动 full 四类结论、局部差异、原卡写回风险和不打开原卡的做法。原有时效检查、登记结果和计数不变。只有另获授权才能在对应 RC 或正式版的规范安装上只读核验，缺证时原单保持未验证。不得以包内声明推断系统缓存或编辑器已恢复。
13. 隔离验证核心库 40 至 41 升级、旧程序拒绝新库、迁移中断与备份恢复。Go 和 Swift 对仍符合条件的 40 快照应一致复用，对其他校验不通过的旧发布应一致拒绝。按残片需求核对双向收敛、重建、整体替换、文件身份复用的可证边界、主备交接和本轮提示。用量监视不打开或创建会话库及侧文件。验证部分来源未读与会话失败均不会被计数提示遮盖。联合检查 Codex 游标升级不会错误撤销 Antigravity 证明，原位可读来源的重复差额得到纠正，已删除或升级前迁走的冻结差额可能保留，须列入已知局限。

14. 在隔离环境并置字面名为 `run%41` 与 `runA` 的状态根，写入可区分的合成会话。显式包含会话时，分别备份并解密核对，再恢复到各自的隔离空目标。归档和恢复结果均须只含所选根的会话，含已提交的 WAL 数据。另用只有 `run%41` 的独立夹具验证单根备份。不含会话时归档不含会话库。核对两份源库未被改写、缺失库未被创建，及与第 13 项组合时的旧布局兼容、导出与恢复分别清除证明和保留检查点。

## 装配与版本收口

- 本地候选：逐项核对成员自己的评审与验收输入，记录实际候选的基线、成员内容标识和联合验收结果。结果只覆盖该本地候选。
- `assemble`：另获 Git 交付授权后，依 [版本装配](../../../.agent-instructions/branching.md#merging-is-a-contract-topic-action) 核对实际 `main` 及成员提交，分类装配操作，在 `reviews/assemble.md` 记录源、目标与结果标识、独立集成评审和适用证据。评估与本地候选的差异，复核受影响的联合验收条件。
- `v0-10-0-contract`：以实际装配结果为准，核对各项入选成员验收与版本联合验收，统筹 `docs/specs/cli-design.md`、`docs/specs/cli-manual.md` 与版本发布说明的收口，按[文档工作流](../../documentation-workflow.md#status-ownership-across-worktrees)完成版本契约与集成状态的收口。其中，除 `antigravity-t3-acp-source` 与 `codex-auto-review-pricing` 各自的发布说明载体外，`codex-session-tree-attribution`（Codex 用量与会话解析版本升级导致的首次整体重读及旧版回退/混用影响）与 `empty-state-lock-triage`（新版原子发布锁及旧版或断电遗留空锁、残缺锁保留原文件并经人工确认后恢复的用户可见行为）两项的升级、回退与已知局限条目，由本任务在统筹发布说明时依据各成员架构文档与修复记录产出。发布以另行授权的确切候选和[发布门禁](../../../.agent-instructions/branching.md#releasing)为准。
