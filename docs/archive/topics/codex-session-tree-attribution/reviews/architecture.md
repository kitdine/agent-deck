---
status: historical
retired: 2026-12-16
topic: codex-session-tree-attribution
subject: architecture.md
---

# architecture.md 评审记录

## Round 1 — 2026-12-08

### 📋 独立设计评审

📊 综合评分 7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

评审对象 blob `80d51989b2aaab0f5c1b285ecaefd2a9bf9ec169`，SHA-256 `594a0ba65a7637240bc73b9887d91e917ed1c544c89cebcfef46850c7035576c`。

### 🔴 必须修复

- **ARCH-R1-F1 · P2 · open**。角色证据缺失的记录没有成员规则。
  - 第 59、63 行说旧索引可读、不从旧 `parent_id` 猜边；第 63 行只规定了"没有可信根的已知帮手"被排除。
  - 尚未重读或来源不可读的旧记录既不是已知根，也不是已知帮手。它们是否按自身身份进入桌面根集、浏览器列表和 `usage stats` 的根数没有写。
  - 两种读法会让升级后的桌面会话数相差很大。
  - 关闭条件：写明这类记录在三处的计入方式和对应的覆盖标记，并加一条验收。
- **ARCH-R1-F2 · P2 · open**。去重主键里的"响应命名空间"没有定义。
  - 第 32、44 行四次使用该词，却没有说明由哪些已证字段组成。
  - 也没有说明父侧 raw 事件（只有响应 ID、发起轮次和模型）与子侧记录各自如何取得同一个命名空间。
  - 定义过宽会把不同响应合成一笔，过窄会让父子不归位而重复计。
  - 关闭条件：列出组成字段、两侧的取得方式，以及同来源内同 ID 而用量不同时的处理。

### 🟡 其他待修复事项

- **ARCH-R1-F3 · P3 · open**。没有说明旧版本二进制读写同一库的后果。基线 `usageParserOutdated` 用 `version != ParserVersion` 判定，会话索引同样用不等比较，而本设计不升 schema，旧版本不会被拒绝。回退或并存时，旧版本会按旧口径全量重读改写，并把独立小计行算作发起线程自身。写明收敛行为和读侧影响。
- **ARCH-R1-F4 · P3 · open**。两个锚点偏移。
  - 第 15 行"父关系提取"链到 `record_facts.go#L48`，那是 `codexFacts`；`codexParent` 在 L72–L81。
  - 第 28 行"上游 fork 过滤"链到 `history.rs#L279`，过滤 `TokenUsageRecord` 和 `RawResponseCompleted` 的分支在 L287–L292。
- **ARCH-R1-F5 · P3 · open**。第 87 行"任一正式修复以主控分派的两轮边界为准"是会话级流程约定，与项目规则的修复不设轮数上限不一致。从合同文档中移除。

### 🟢 已覆盖的行为

- 其余基线锚点均与源码相符，包括：来源发现接受 `.jsonl.zst`，`session_metadata` 已有三列，旧解析器的 `session_id` 优先逻辑，Guardian 免费政策的条件，`usage_request_facts` 表。
- 无 schema 的历史重扫有可实施路径：`ParserVersion` 重读机制、来源重置删除、`usage_source_files` 的 `parser_version` 和 `codex_cumulative_json` 列均已存在。
- 第 52 行关于基线 upsert 不替换 `session_id` 和 `event_id` 的判断正确。
- Swift 侧没有直接查询用量表，"沿用 Swift"成立。

### 📝 依赖

UXC-R1-F1 的修复可能新增一个供数字段。除此之外，两份 UX 的发现不改变本文的供数字段集。

### 证据绑定

独立评审者为 Claude Code Fable 5.2 high，请求 `v0100-tree-design-reconcile-03`。工作区 HEAD 为 `3f5530da178557eeaa29b5d0dc737b2efd21a294`，产品基线为 `e36484927f09d91987567da8dd989fb3c533852d`。`bash scripts/check-topic-docs.sh codex-session-tree-attribution` 和 `python3 scripts/check-docs.py` 均退出 0。 主控对该候选的 CEv1 查询返回 `missing_work_unit`。ARCH-R1-F5 仅修正产品文档的位置与表述。来源缺陷对实施修复的预算仍由其 Beads 记录管理。

## Round 2 — 2026-12-08

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

独立审查由 Claude Code Fable 5.2 high 冷上下文完成，请求 `v0100-tree-four-docs-rereview-02`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `c975c191beb5bb19df51628d0d30664bc4ffe955`，产品基线 `e36484927f09d91987567da8dd989fb3c533852d`。

| 发现 | 状态 | 证据 |
| --- | --- | --- |
| ARCH-R1-F1 · P2 | closed | 第 75–79 行的表写明三类记录在浏览器、桌面根集和 `usage stats` 的计入方式与覆盖标记；第 81 行加了 P 与旧节点 X 的验收。与冻结需求第 32、69 行一致。 |
| ARCH-R1-F2 · P2 | open，收窄为 P3 | 见下。 |
| ARCH-R1-F3 · P3 | closed | 第 69 行写了旧版只读、回写、交替发布和新版收敛。三个锚点相符：`codex_signals.go` L15–L17 的不等比较，`session.go` L350 的 `parser != ParserVersion`，`session_usage.go` L86 按 `session_id` 计数。 |
| ARCH-R1-F4 · P3 | closed | `record_facts.go#L72-L81` 正好是 `codexParent`。上游 `history.rs` 在该提交的 L288–L293 是过滤 `TokenUsageRecord` 和 `RawResponseCompleted` 的分支，候选锚点 L287–L293 已覆盖（经 `gh api` 读取核对）。 |
| ARCH-R1-F5 · P3 | closed | 全文和 `tasks.md`、两份 UX 中都搜不到「两轮」「主控分派」。 |

**ARCH-R1-F2 的残留。** 组成字段（第 44 行）和两侧取得方式（第 46–50 行的表）已写清，主要风险解除。R1 关闭条件的第三项「同来源内同 ID 而用量不同」仍推不出结果：

- 同一来源内两条记录的候选键完全相同。
- 第 52 行说「不能靠优先级消解」「仅可独立证实的请求进入各自账项」。
- 第 58 行又把 `event_key` 定为响应主键，两条无法各自入账。
- 「按子侧主证据记一笔」只覆盖父子配对。

实现者要自己决定留哪一条。关闭条件：补一句同来源同键、用量矛盾时入账哪一条、如何标缺口，使冷发布、增量与重放结果相同。

依赖：UXC-R2-F1 若决定给用量块加 `pricing`，第 98 行的供数行要同步。

提请主控留意一个已写明的产品后果，不算发现：按第 79 行，升级后到重扫完成前，桌面和浏览器的会话数只计已证根，可能暂时降到 0 并标部分覆盖。这与冻结需求一致，但用户会看到。

### 证据绑定

独立复评核对了冻结原件与基线，重新生成 14 个场景 × 4 个终端尺寸。56 个组合的行数和列宽均在范围内。专题结构与 Markdown 检查退出 0。此次未运行产品测试、浏览器渲染或历史样本复算。主控查询该文档精确状态的 CEv1 门禁，初始结果为 `missing_work_unit`。

## Round 3 — 2026-12-08

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

OpenCode 的冷上下文独立复评采用配置 `openai/gpt-6.2-sol max`，请求 `v0100-tree-three-rereview-03`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `6ece49b2afb521bf8484b20f792176e281fc695a`，基线 `e36484927f09d91987567da8dd989fb3c533852d`。

### 发现和处置

- **ARCH-R3-F1 · P2 · open。** 同键冲突规则 定义了 `session_tree_response_conflict`，并要求聚合、分页前过滤未计量占位。但供数表和 CLI 覆盖合同未确定如何把这个原因带到输出。反例：P 是已证根，唯一响应的向量为 100/120，均未获独立证明。没有缺父或旧索引；过滤后可以没有可计量行，而[基线空聚合](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/pricing_report.go#L133-L140)会给完整零额。关闭条件：明确从过滤前的发生事实取得覆盖缺口，并绑定到相关 CLI 文本、JSON 行和无行时的信封；用该反例钉住缺口可见且不产生伪零或调用。
- **ARCH-R1-F2 closed。** 同逻辑来源同键先折叠相同向量；100/120 无独立证据时保留一条未计量发生事实，撤回旧计量并在同一事务重算。冷发布、反序、追加和重放按同一规则收敛。独立证据唯一证实 120 后只计一笔；执行方仍以独立证据决定，只有已证明同请求的子侧执行才能从父侧 Guardian 小计归位。该判定通过设计推演核对。
- **沿用关闭证据：** ARCH-R1-F1、ARCH-R1-F3、ARCH-R1-F4、ARCH-R1-F5。树用量 `PricingReport` 的供数与 CLI 一致。归并、事务与供数的已核实部分可复用；架构整体待冲突覆盖的读侧合同补齐。

### 证据与适用范围

专题文档检查退出 0。复评在 Node 中直接核对受影响的合成场景与基线源码。实际原生产品、历史副本与 L3 运行验收另有工作项。冻结需求和已通过的任务分解继续适用。主控的初次 CEv1 查询在该文档候选上返回 `missing_work_unit`。

## Round 4 — 2026-12-08

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

OpenCode 冷上下文请求 `v0100-tree-coverage-rereview-04`，配置 `openai/gpt-6.2-sol max`。文档 blob `c9e6720a154482e0bf3b1e029d383ac85a41a277`，工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，产品基线 `e36484927f09d91987567da8dd989fb3c533852d`。

### 关闭项和新发现

**ARCH-R3-F1 closed**。过滤前的发生事实已进入同一快照的覆盖投影。只有一笔 100/120 冲突时，节点与空结果信封仍保留原因，已计量调用为 0，无伪调用。混合场景保留可计量的 USD 0.04 和分页中的缺口。独立证据后来唯一确认 120 后只计一笔，补价得到 USD 0.02。R1 和 R2 既有关闭结论仍有效。

- **ARCH-R4-F1 · P2 · open**。第 64–66 行没有规定未计量的发生事实具体影响哪一块。仅能确认请求方 P、仍不知执行子线程时，样例却把 P 自身的独立计价调用降为部分价格。补充按证据所有者的覆盖规则，明确执行方已证、仅发起方已证时 SELF、祖先 DESCENDANTS、Guardian 与 TOTAL 哪些受影响；`data.usage` 只随其自身实际范围变化。用同树内未受影响的分项证明其完整性，不让一个节点的缺口污染整棵树的每个分项。

### 证据与范围

专题结构与 Markdown 检查退出 0。独立复评在 Node 直接计算并对照未决、执行补证和价格补证场景的顺序与重复输入，未运行生产 CLI、原生宿主、持久化重放或 L3。独立抽查六组既有 TUI 输出等价，任务分工与验收责任不受本轮修订影响。主控查询精确文档状态，CEv1 返回 `missing_work_unit`。

## Round 5 — 2026-12-08

### 📋 独立复评

📊 综合评分 9/10

Verdict: PASS

Completion gate: VERIFIED

Antigravity 独立冷上下文复评使用 `gemini-4-neon-high`，请求 `v0100-tree-bucket-rereview-05`。文档 blob `0f17c6fbef10a5fead96bcbb1a68e871a4b18b7e`，工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，产品依据 `e36484927f09d91987567da8dd989fb3c533852d`。共享原型三源清单 SHA-256 为 `743db6e9d8bd11cc7a6fa4d2b1c6a62462d792c21132cfac2a1250103dc63efb`。

### 处置与证据

**ARCH-R4-F1 closed**。第 64–70 行明确了覆盖缺口随发生事实的归属传播。执行者已知时，它影响执行节点自身、相应祖先的后代和合计。仅发起方已知时，它影响对应 Guardian 小计和包含该小计的合计。没有可计量项且存在缺口时金额不可用，只有确实为空且覆盖完整才为零。单节点调用分页仍取自身口径，节点、树与信封各自的覆盖不会因分页而消失。获得可证向量和执行者后，同事务移归和清除缺口。R1 至 R3 的所有关闭项仍有效，无新发现。

复评直接核对 31 个合成场景。84 个 CLI 宽度组合无越界，40 个 TUI 情形保持此前认可的结果。专题文档及 Markdown 检查退出 0。已批准需求、TUI 和矩阵的工作范围继续适用。产品扫描、持久化重放、原生界面及完整运行验收各在其实施任务验证。
