---
status: historical
retired: 2026-12-16
created: 2026-12-08
---

# Codex 会话树与用量归属架构

[需求](requirements.md)、[会话 TUI](ux/session-tui.md) 和 [用量 CLI](ux/usage-cli.md) 的候选合同。源码基线为 `e36484927f09d91987567da8dd989fb3c533852d`。作者隔离树在 `3f5530da`。基线差异涉及共用来源设备身份、Antigravity 价格和相应规范，Codex parser、会话父字段和 TUI 入口的相关行为一致。实现基于新基线的来源身份和计价代码。

## 当前接入点

| 边界 | 基线证据及改动位置 |
| --- | --- |
| 来源 | 统一发现接受 Codex `.jsonl` 和 `.jsonl.zst`。现有逻辑 source ID、等价表示选择、捕获前缀和事务校验继续负责数据源。 [来源发现](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/ingest/ingest.go#L320) · [rollout 读取](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/ingest/rollout.go#L657) |
| 会话索引 | `extractCodex` 读取 meta，`codexParent` 可取 `parent_thread_id`、spawn 的嵌套父 ID 或 `forked_from_id`。事实投影处理大行，聚合选取现有父字段。`session_metadata` 已有 `parent_id`、`record_facts`、`parser_version`。 [父关系提取](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/session/record_facts.go#L72-L81) · [索引合并](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/session/projects.go#L412) · [现有表](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/store/store.go#L79) |
| 用量 | 旧解析器将首 meta 的 `id` 留给来源身份，但 `session` 跟随 `session_id` 和后续 meta。旧累计差分与事件键的 turn 均用此上下文。`usage_source_files` 保存游标、线程身份和累计 JSON，来源重置可在原事务中替换请求和重算 `usage_sessions`。 [旧解析器](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/usage.go#L1934) · [来源发布](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/usage.go#L1773) |
| 范围与计价 | `sessionorigin.Reader` 已按版本向量组合索引和核心状态。`SummaryRange`、`Stats`、`Sessions` 逐事件计价，`SessionUsagePage` 在一个读事务内获取自身汇总、额度估值和调用页。 [范围读取](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/sessionorigin/selection.go#L196) · [Sessions 用量](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/usage.go#L4318) · [调用页](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/session_usage.go#L45) |
| 命令 | 浏览器加载索引范围，查看器的 Tokens 清单也使用 `SessionUsagePage`。与 [现有四页和 JSON 契约](../../../specs/cli-design.md#session-experience-contract) 一起复用。 [浏览器视口](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/cmd/agentdeck/session_browser.go#L157) · [查看器加载](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/cmd/agentdeck/session_viewer_data.go#L26) |

## 来源身份与继承边界

以首次有效的源身份 meta 锚定 owner，先取 `payload.id`，旧文件缺 `id` 才使用现有的有效 ID 回退。比较使用既有客户端和线程归一口径。`payload.session_id`、`root_turn_id` 和后续旧 meta 保留为上下文证据。已建立的 owner 跨追加保持不变。普通用户 fork 的 `forked_from_id` 用于识别继承边界，不生成用于归账的边。

用一个对内容做最小投影的 Codex 归属归约供用量和元数据入口。角色和边必须来自同一个 owner meta。普通会话是 `root`，`source.subagent.thread_spawn` 是 `spawn`，`thread_source=guardian_review` 加 `source.subagent.other=guardian` 是 `guardian`，`source.subagent=review` 是 `review`。有类型证据才能从该记录取对应的直接父 ID。已有 `codexParent` 的通用 `forked_from_id` 回退可继续用于项目来源。若生产格式确实明确把某个字段标作该角色的父 ID，可按该格式验证再启用。`session_id` 与 `id` 不同、标题像助手、或出现 `forked_from_id` 都不足以确认归账边。

继承判定在配对前完成，分别保留计量上下文与旧累计基线。初始 meta 后的 fork 回放前缀，有些会出现第二个 meta，有些只有第一个。边界由首条 owner meta、正式 fork 标记、声明序号和 `task_started` 分段共同确定，按下列顺序判定。

1. **owner 的新格式请求是本地证明。** 顶层 `token_usage_record` 的 `thread_id` 等于 owner，且响应 ID、用量和外层时间有效时，文件从这一条起进入本地段。它的 turn 就是当前待定启动时，该启动已扣留的记录一并算本地。`thread_id` 属于别的线程的新格式记录和设置记录一律是继承。
2. **声明序号。** owner meta 的 `subagent_history_start_ordinal = k` 声明序号 k 之前是继承来的模型上下文，k 起才是本线程自己的记录。上游 `openai/codex` 有两处写入这个字段，含义不同：
   - **创建时写入。** `codex-rs/thread-store/src/live_thread.rs` 的 `LiveThread::create_with_inherited_model_context` 在创建分页模式的子线程时，把序号指向已落盘的继承条目之后的第一条记录（自 `rust-v0.145.0`；字段定义在 `codex-rs/protocol/src/protocol.rs` 的 `SessionMeta`）。这种文件里 k 之前只有继承条目。
   - **迁移盖章。** `codex-rs/thread-store/src/local/rollout_migration.rs` 的 `migrate_one_rollout` 对子代理 rollout 调用 `rewrite_subagent_history_boundary`（`rollout_migration/publish.rs`），把序号写成迁移时的记录数（自 `rust-v0.148.0`）。这种文件里 k 之前既有旧写入器复制的历史，也有该线程迁移前自己的工作，盖章对其中任何一段是哪一种不提供信息。

   文件里没有区分两种写入的标记。`cli_version` 也不能区分：子线程是否分页跟随父线程（`codex-rs/core/src/agent/control/spawn.rs`，已核对 `rust-v0.145.0`、`0.146.0`、`0.146.1`、`0.147.0`、`0.148.0`、`0.158.0`、`0.165.0`），没有按版本切换的分界；副本里 `cli_version` 为 0.147.0 及之后的非 fork 文件中，有 202 个的序号等于记录数，是迁移盖章的形态。判定只用文件结构：
   - 来源的记录数不超过 k 时声明尚未生效，前缀按第 3 条的形态判定。
   - 非 fork 文件出现序号 k 的记录时声明生效：k 之前按继承排除，k 起是本地。k 之前已经出现本地启动或第 1 条的证明时，文件在那里就进入了本地段，序号只保证 k 起是本地。
   - fork 文件出现序号 k 的记录、并且 k 之前出现过 `token_count`（不论数值）时，序号视为迁移盖章，不作为继承边界。k 之前维持第 3 条的形态判定：早于创建秒的启动与无自身上下文的包装段是继承，到 k 仍在等自身上下文的启动按包装段算继承，首个启动之前或缺 `started_at` 的段继续是覆盖缺口，已成立的本地 turn 保持本地。k 起是本地。k 之前出现第 1 条的证明，或晚于创建秒并带自身上下文的启动，同样说明 k 之前已有本线程的工作，处理相同。
   - fork 文件出现序号 k 的记录、并且 k 之前没有以上任何一项时，序号是继承边界：k 之前按继承排除，不看启动时间和上下文，k 起是本地。

   「k 之前有 `token_count` 即迁移盖章」依赖一条上游不变量：分页模式创建 fork 时，继承前缀里的 `token_count` 被剔除。`rust-v0.145.0` 到 `rust-v0.165.0` 的 `codex-rs/core/src/agent/control/spawn.rs` 在 fork 分支里对 `ThreadHistoryMode::Paginated` 过滤 `EventMsg::TokenCount`（同时过滤 `ItemCompleted`、`ThreadGoalUpdated`、`ThreadSettingsApplied`）；`rust-v0.169.0` 与 `main` 把它移到 `codex-rs/core/src/agent/history.rs` 的 `sanitize_forked_rollout_item`，同文件的 `keep_forked_rollout_item` 另外丢弃 `TokenUsageRecord` 与 `EventMsg::RawResponseCompleted`。已核对的是上面列出的标签，标签之间的版本没有逐个核对。所以创建时写入的序号之前不会有 `token_count`，有就只能是迁移盖章。

   隔离副本的 740 个带序号文件与此一致。fork 文件 173 个：序号小于记录数的 85 个（`cli_version` 0.147.0 到 0.169.0），k 之前的 `token_count`、owner 新格式请求、原始响应和与创建同秒并带自身上下文的启动都是 0 个；序号等于记录数的 88 个（0.144.1 到 0.146.0），k 之前全部有 `token_count`。非 fork 文件 567 个：565 个的序号等于记录数，2 个 Guardian 文件的序号小于记录数。88 个盖章 fork 里有 53 个在 k 之前只有与创建同秒启动的本地 turn，账本里是 1,065 个已入账请求。给这 53 个文件各追加一条设置记录和一个新 turn 后重扫，1,065 个请求全部保留，新增 53 个，与一次性整份读取逐行相同；把序号当继承边界的做法在同一输入上只剩 53 个。
3. **形态判定按 `task_started` 分段。** `started_at` 只有秒精度，与创建时刻比较时按秒取整。早于创建秒的启动是复制来的父 turn，它的段按继承排除。不早于创建秒的启动（含同一秒）才可能是本地：
   - 没有 fork 标记的帮手、Guardian 和 review 文件不重放生命周期行，这样的启动就是本地起点。
   - fork 文件还要等到这个启动自己的 `turn_context`（`turn_id` 相同）出现，才算本地起点。旧写入器会把复制的历史包在一个与创建同秒、没有自身上下文的合成启动里，父 turn 的启动行也可能一并复制。起点成立后，启动到上下文之间扣留的记录和之后的全部记录都属本地。
   - fork 文件里不早于创建秒、但直到下一个启动都没有自身上下文的段，按继承排除。
   - 启动缺少 `started_at` 时无法按启动时间判断，沿用旧形态的序列规则。fork 文件里，前一个启动序列已经出现自身上下文，并且到这个启动为止开头的记录都带同一个外层时刻，前一个序列按重放排除；这个启动要等自身上下文出现、记录的外层时间越过该时刻且不早于创建，才算本地起点。条件不满足时它的段不算本地也不算继承，其中的旧用量记为覆盖缺口，直到第 1 条的证明出现。首个启动之前的记录同样处理。非 fork 文件里缺 `started_at` 的启动不构成本地起点。副本的全部启动记录里只有 1 条缺 `started_at`，不在 fork 文件中，这条规则由合成 fixture 钉住。
4. **不使用固定时间窗口。** 启动带 `started_at` 时，边界只由启动时间和自身上下文决定，外层时间戳、是否与首条 meta 同一批、固定 1 秒范围都不参与。外层时间只在启动缺 `started_at` 时使用，并且只比较是否与开头批次是同一时刻，不设范围。旧 fork 写入器会把整份文件的外层时间改写成同一时刻（副本里 71 个文件如此，其中一部分在改写之后没有再追加），窗口既分不开复制历史与本地 turn，也会丢掉窗口内真实的本地 turn。两条 meta、原件存在和 token 指纹同样不是边界证明。首条 meta 缺外层时间不影响判定。

第 2 条的生效与第 1 条的迟到证明都可能改变已经读过的前缀的归属，处理方式是整份重读该来源（见[游标、替换与历史兼容](#游标替换与历史兼容)）。fork 文件在开口阶段因同秒启动而进入本地段时，序号的判定被挂起，游标记住这一点；之后 k 之前出现 `token_count`、第 1 条的证明或晚于创建秒的启动就解除挂起，到达 k 时仍挂起才触发重读并按继承边界处理。为每种支持的形态钉住边界 fixture，包含同秒启动、整份同一时刻的旧 fork、创建时写入的序号作为继承边界、迁移盖章的 fork 被追加越过序号、owner 新格式请求先于序号、缺 `started_at` 且恰好共用时间戳并紧接的本地第一笔，每种都要求逐条追加、在每条记录处切分与整份读取结果相同。

已知局限与失败方向：

- **同秒父 turn 的副本。** fork 文件的序号未生效或被视为迁移盖章时，一个与创建同秒、带自身上下文的父 turn 副本与本线程的第一个 turn 形态相同，会被算作本地，没有告警。副本里本地段内与其他来源重复的旧记录为 0 条。
- **为什么盖章文件里的同秒 turn 不按继承排除。** 第二轮评审为「序号已生效、k 之前是一个与创建同秒并带 `token_count` 的 turn」的字节期望按继承排除。这份字节不可能出自创建时写入，理由是上面的不变量；它只能是迁移盖章后又被追加的旧 fork。盖章盖的是整份既有文件，k 之前那个 turn 是父 turn 的副本还是本线程的第一个 turn，序号说不出来，只剩形态可用，而形态把它读作本地。按继承排除等于在用户恢复会话时撤销该文件此前已入账的全部本地请求并且不报缺口，副本里 53 个文件处在这个状态。序号边界本身由另一个 fixture 钉住：k 之前没有 `token_count`、有一个早于创建秒和一个与创建同秒的父 turn，k 之后是同秒启动的本线程 turn，只有 k 之后的请求和工具调用入账。
- **上游不变量被破坏时多计。** 如果上游改为在分页 fork 的继承前缀里保留 `token_count`，创建时写入的序号会被当作迁移盖章。早于创建秒的父 turn 仍按启动时间排除。与创建同秒并带自身上下文的父 turn 副本会被静默算作本地，这是多计，运行时没有告警。首个启动之前或缺 `started_at` 的启动之下的继承用量会成为可见的覆盖缺口。k 起本线程自己的请求不受影响，不会少计。验收入口的 `fork_local_copies` 交叉核对在父来源同在扫描集合内时能发现这种多计，日常扫描不能。
- **盖章文件里没有 `token_count` 时少记信号。** 迁移盖章的 fork 在 k 之前没有 `token_count`、没有 owner 新格式请求、也没有晚于创建秒的启动，之后被追加越过 k，序号会按继承边界生效。k 之前没有旧用量可丢，但那里若有与创建同秒启动的本线程 turn，它的工具与 turn 信号、以及其中的父侧 Guardian 原始响应会被静默排除。原始响应没有被用作盖章证据，因为上游对它的剔除只在 `rust-v0.169.0` 与 `main` 核对过。副本里 88 个盖章 fork 的 k 之前都有 `token_count`，没有这种文件。
- **序号生效前的一次扫描。** 创建时写入的 fork 在本线程第一条记录落盘之前被扫描时，记录数等于 k，声明尚未生效，k 之前与创建同秒并带自身上下文的父 turn 会暂时按本地发布；下一次扫描读到序号 k 的记录后整份重读并撤销。

确认继承的记录无条件排除用量、工具与 turn 信号发布，应用于用户 fork 和帮手。旧累计快照可以推进正确 counter lineage 的起始基线。首次有效本地 turn 恢复该文件自身上下文。在边界尚不能确认时，保留带独立 owner/response 证据的本地新请求。未明归属的旧段留作覆盖缺口，不把它转为祖先或子节点的花费。原件与子文件是否同时在扫描集合内不影响这一规则。上游也显式过滤 fork 初始历史中的顶层新用量和 Guardian 原始响应。 [上游 fork 过滤](https://github.com/openai/codex/blob/4a7cc49a2350e06aed1fcda8125a043bc18ed36b/codex-rs/core/src/agent/history.rs#L287-L293) · [Guardian 额外过滤](https://github.com/openai/codex/pull/65312/files)

## 请求归并

1. 有效的**顶层** `token_usage_record` 以 `payload.thread_id`、`response_id`、`turn_id`、`usage` 和外层 RFC3339 时间标识实际请求。`thread_id` 须与此来源验证出的所有者一致。去重候选键取经验证的 Codex 响应命名空间与响应 ID。执行线程是归属证据，物理路径、`session_id` 和 turn 上下文的漂移不进入响应键。仍用已验证的实际 turn 支持调用归组。`thread_token_usage`、`turn_token_usage`、`latest_token_usage_record` 和 compaction 检查点中的内嵌 token 都是累计或恢复数据。 [上游新格式协议](https://github.com/openai/codex/blob/4a7cc49a2350e06aed1fcda8125a043bc18ed36b/codex-rs/protocol/src/protocol.rs#L2648-L2661)
2. 旧记录根据实际 owner 的本地 turn/模型、`last_token_usage` 和 `total_token_usage` 构成候选。沿用当前的累计增量与 `last` 回退，基线跟同一逻辑来源的累计序列，零增量仍无调用。非零有效旧候选才可作为回退。如果历史累计快照出现在下一 turn，已消费的旧表示不可重新变成请求。保留旧格式的 42 个缺 turn 拒收和 6 个异常差分的输出口径。
3. 正常双写在同一来源和有效 owner 下按记录顺序匹配，同一实际 turn 内寻找下一条可兼容的旧用量，在下一已明确的请求边界前建立一对一关联。`usage` 与 `last` 的六项原始分量必须相等。取窗口内第一条满足条件的旧记录，结果只取决于记录顺序，与扫描在哪里中断无关。新记录的 `thread_token_usage` 与旧记录的 `total_token_usage` 是两条起点可以不同的累计序列（副本里同一文件内相差一个常量），端点相等只作为这一对的独立佐证，不相等不阻止配对。时间相同、时间近或 token 相等本身都不足以建立关联。已观察到一对跨过 40 行的普通记录，保留相同请求边界内的候选直至能结算或走来源重读。
4. 常规匹配完成后处理压缩。`compaction_response_id` 将检查点锚定到新请求。在同一已证实的本地压缩段中，仅允许把它与位置在该响应之后、分量完全一致、尚未占用且唯一的旧候选归并，允许旧上下文是另一 turn。旧候选可以在检查点之前，也可以在其后；搜索到下一条别的新请求或下一个检查点为止，不越过它们。若旧候选不唯一，保留有效的新行，未证为独立调用的旧候选待核并标记覆盖缺口。19 项实样应全部归并，各项的多计向量和两个仅新请求应分别在验收中对账。
5. 一对表示只发布新请求的 owner、时间和 `usage`。计价模型优先用响应明确给出的模型，其次用同一请求已核实的本地上下文。可用已配对旧行的模型/档位作为有来源的请求上下文；对压缩须验证关联属于压缩请求，缺证据时保留未知。服务档位沿用现有设置证据与执行证据的优先级。保留 cached input 为 input 子项、reasoning 为 output 子项，用六分量进行配对，入账键映射沿用既有中立 token 字段。原累计游标不因新请求胜出而跳过旧快照更新。

### Guardian 的父侧原始响应

上游 `#65312` 将 `event_msg/raw_response_completed` 写进发起线程的 rollout。`RawResponseCompletedEvent` 载有 `response_id`、可选 `token_usage`、`usage_metadata`，Guardian 属性给出 `parent_turn_id`、`model`、`incomplete_error`。review 与背景压缩的代码向父会话转发，分类器也可直接向请求线程写入。父侧写入不递增父会话的旧累计用量。该结构没有生成者的 `thread_id`。前序隔离样本里尚未出现此结构，源码/上游测试比对和本题合成 fixture 应分别标明。 [类型定义](https://github.com/openai/codex/blob/4a7cc49a2350e06aed1fcda8125a043bc18ed36b/codex-rs/protocol/src/protocol.rs#L2210) · [写入与测试](https://github.com/openai/codex/pull/65312/files)

入账还需要通过来源代校验、继承段排除、有效响应 ID 和有效用量检查。带 Guardian 属性的原始事件以经过验证的当前 rollout 线程为发起方，`guardian.parent_turn_id` 记录发起轮次。父侧独有时发布一笔开销，`requester` 已证、执行 `owner` 暂缺，投影为发起节点的独立 Guardian 小计。上游不推进 `token_count`，归并器也只让旧累计记录更新自己的差分游标。带用量的 `incomplete_error` 可按同一身份接纳。普通 raw、混入的继承记录、无有效用量或无法证明发起方的记录不进入此路径。类型字段不足时在对账中用未细分的 Guardian 类，避免从模型名猜测分类器或压缩。

响应候选键是经确认的 `(client, 记录协议, 归并范围, 规范线程 ID, response_id)`。`client` 为 `codex`，记录协议为 Responses rollout。归并范围区分执行线程和 Guardian 发起线程。规范线程 ID 来自该逻辑来源经验证的 owner，或已验证的实际发起方。该键是候选索引，归并还须满足证据与冲突检查。

| 表示 | 已证字段及取得方式 |
| --- | --- |
| 执行记录 | 从当前代的首条有效 `session_meta` 取得执行线程，并核对顶层 `token_usage_record.thread_id`；读取其 `response_id`。未证实与父侧同一请求时使用执行线程范围。旧 `token_count` 只有获得独立的响应关联证据才有响应 ID 候选。 |
| 父侧 Guardian | 从写入该响应的当前代 rollout 的 owner meta 取得发起线程。从 `raw_response_completed` 取得 `response_id`，从 `guardian.parent_turn_id` 取得发起轮次。父侧独有时使用 Guardian 发起线程范围。 |
| 子侧对齐到发起范围 | 用执行线程的同代 `session_meta.payload.parent_thread_id` 或类型化 `source.subagent.thread_spawn.parent_thread_id` 验证发起线程，其 ID 必须等于父侧 rollout 的 owner，响应 ID 也必须一致。发起轮次必须能从子侧请求上下文独立关联到父侧 `parent_turn_id`。只有该 `root_turn_id` 已证属于同一发起线程及请求时才用来核对，嵌套时须有原生请求关联。关联可证时两侧才使用同一 Guardian 发起线程键。 |

同 ID、计数或模型只能定位或核验候选，跨所有者归并还需要表中的原生来源与请求关联。两侧独有时保留各自可证口径，候选有冲突且无法证明是额外响应时报告覆盖缺口。已独立证明为同一请求的记录用子侧有效计量归位。若 token 分量有差异，按子侧主证据记一笔并列出差额。只有 ID 相同而同一响应仍未证实时，矛盾的用量不能靠优先级消解。仅可独立证实的请求进入各自账项；冲突候选提示部分覆盖。跨根冲突保留有独立执行证据的原归属。同一响应、用量一致而归属不明时，全局只记一次且暂缺树位置。子先到或父先到用相同规则，关联确认后在来源事务中用发起线程键结算，撤下已经单收的旧表示或执行侧键。

计价使用原始响应的模型等字段所能实证的请求事实。仅有 `guardian` 标志不能把分类器或后台压缩套用审批免费规则。已验证的模型、执行档位、渠道与适用政策交给现行定价函数。若配到子执行证据，按响应键补证重评，报出价格完整性以及已知金额的差额。实际事件时间按已证表示选取，价目与时间窗的变化与归位分别记录。仅归位时相同计价口径的树和全局金额一致。 [既有计价政策](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/catalog_pricing.go#L378-L400)

按来源记录位置确定原生响应的计价证据，同一时间戳内也按写入顺序处理。活动 turn 使用响应位置上已生效的 owner 设置；另一 turn 的迟到响应使用该响应之前最近一次对应 turn 上下文所见的设置。增量读取遇到非活动 turn 的响应、在本批找不到其先前上下文且前缀可能含有该上下文时，沿用来源整读以恢复证据。整读仍找不到先前证据时，档位为未知。迟到上下文可补模型、轮次位置和根轮关联；后到的旧表示可确认双写配对。两者均保留原生响应位置上确定的档位。解析版本 14 在下一次扫描时重读旧版 Codex 来源，并替换此前保存的请求事实。

### 同来源同键的用量矛盾

对同一逻辑来源和响应键，先折叠相同的归一化 token 向量。若向量不同，仅当现有采集范围内的独立响应事实能绑定同一请求并唯一证实一个完整向量时，才用该向量发布一笔计量。其它矛盾表示进入诊断。若只能证实响应发生过一次，在原响应键和请求事实里保留一条用量未定的发生事实，报告 `session_tree_response_conflict` 并标记覆盖部分。此状态在账本查询中先于聚合和分页过滤，存储占位不代表实测零。既有可独立证实的其它响应按原归属入账。

冷发布、增量和重放运行同一证据归约。整份重读一个来源时（追加触发的重读、解析版本升级、Rebuild），发布事务先装载来源路径是该来源的全部响应行，重读不再产出的表示随即撤销，所以追加、整份读取与重建得到同一账本。一个来源的表示还可能寄存在别的来源名下的响应行里，即跨来源归并里没有成为该行归属的一方。这类表示只在两种重读里装载并撤销：来源被改写，或来源自身的记录触发的重读（声明序号生效、迟到的本地证明），因为只有这两种情况是单个来源改变了自己产出的内容；装载要扫描全部响应的请求事实，7.3 万行时每个来源约 0.5 秒。解析版本升级与 Rebuild 逐个重读全部来源，不做这次扫描。它们重读的字节与上次相同，规则不变时产出也相同；规则变了而某个来源不再产出一条寄存在别处的表示时，这条表示会留在那一行的请求事实里，该行的归并范围与树位置维持旧结论，用量仍只记一次。能触发的数据是 fork 的复制历史里带父侧 Guardian 原始响应，上游在创建 fork 时剔除它，副本里没有。若先已发布一个向量，追加冲突候选时在同一发布事务撤下该键的旧计量并重算受影响小计。输入交换顺序不改变结算。合成验收用同键的 input 100 和 120，两者无独立证明时，应只见一条发生事实、一项用量缺口、该键无已计量 input 或金额贡献。反序、追加和重放结果相同。已有独立计量证据唯一证实 120 时才计一笔、input 120。最大值、最小值、到达顺序与父子相邻关系都不能选出获胜用量。

### 从发生事实到输出覆盖

在同一已提交读快照内，先按命令选集读取同键的已计量事件和仍未计量的发生事实。读取使用原有请求事实和能独立证明的执行或发起线程，早于计量行过滤、定价折叠与分页。私有响应身份、候选向量和来源路径留在内部。每份发生事实按当前证据分入其用量分项，覆盖原因统一为 `session_tree_response_conflict`。

- 执行者已证时，缺口属于执行节点的 `SELF`，进入其确证祖先的 `DESCENDANTS` 和包含它的 `TOTAL`。执行节点自己的后代、祖先自己的 `SELF`、`GUARDIAN` 和其余根均各自判定。
- 仅 Guardian 发起者已证时，缺口属于该发起子树的 `GUARDIAN`，传到包含该份额的祖先 `GUARDIAN` 与 `TOTAL`。发起者的已证自身调用及已证后代的执行量继续按各自准确值计价。无法证明树位置的事实仅在适用选集报告覆盖缺口。
- 每个分项只随其包含的发生事实降级。受影响块有已计量小计时保留该小计并标部分覆盖，无可计量项时该块为 `null`。已证为空且覆盖完整的分项仍为零；真正缺价的已计量调用保留 token。`pricing.reasons` 继续折叠纳入本块的调用原因，未知模型省略名称。 [基线定价折叠](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/pricing_report.go#L161-L198)

`session show` 的 `data.usage` 和调用分页取 `SELF`，`data.session_tree` 各块取自己的覆盖，envelope 取所请求的树，即使当前调用页为空。`usage sessions` 行中已计量自身的金额和数量仍取 `SELF`，文本 `STATUS` 合并自身告警及 `session_tree.warnings`，JSON 分别保留两种告警。该命令的 envelope 取过滤前的整个选集，保留 `data: []` 时的 `partial: true` 与原因。已证根 P 只有一笔 100/120 的自身冲突时，自身与合计不可用，调用页总数为零，覆盖完整且确无后代的分项仍为零。证据唯一确定向量并证明执行归属后，同一响应键在同一事务移归并清除其缺口。 [命令输出合同](ux/usage-cli.md#用量冲突的分页与空结果) · [分项真值表](ux/usage-cli.md#分项覆盖真值表)

### 单次发布与既有存储

`usage_events.event_key` 已可作为响应主键，`usage_request_facts.facts_json` 可保存可选的私有发起方、执行归属状态与来源代证据。独立小计的 `usage_events.session_id` 使用真实发起线程作为定位锚点；归属状态告诉读取端它属于 Guardian 分项。无唯一发起方的冲突响应可在可证真实来源上留一个存储锚点，账本位置标为未能归树。资金、UI 和统计投影按状态读取。新增状态缺省表示既有自身记录。保留原数据库位置、表、列、索引和 schema 版本。 [现有请求事实表](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/store/migrations.go#L345) · [现有事件 upsert 和事实写入](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/ingestion_statements.go#L13-L20)

基线 upsert 不会替换冲突行的 `session_id` 和 `event_id`。归位路径须在同一来源发布事务查出原归属，更新这两个字段及来源代，再更新归属、计价事实和受影响会话。路由与运行绑定使用可证的请求事实重判，发起线程的定位锚点不构成执行渠道证据。需要替换已接纳的旧事件键时在同一事务撤回旧表示。冷发布、增量和重放均使用相同赢家选择。对同一响应保留足以重选的最小父、子事实和来源代定位，来源重写或移除时从现有事件和请求事实定点反查受影响的响应后重选，再清除失效来源事实。优先复用有效游标，只有已受影响证据需要读取，保留现有不可读来源和部分覆盖处理。来源定位和响应 ID 摘要留在内部。验证须覆盖仅改变 owner 时也能替换的事务，以及原先存储获胜的来源被重写时仍能从另一份有效记录重选。

### 游标、替换与历史兼容

- 复用已有码流捕获、`usage_source_files` 游标与 JSON、来源版本和每来源事务。按 Codex 数据需重判的范围提高现有解析版本并从来源开头补做一次。索引里用 `record_facts` 的新位与当前 `parent_id` 表达经验证的角色和归账边。只有同一来源出版的这组事实参与归账，修复投影也要读取必要的类型字段。旧父来源供项目解析。SQL 表、列、数据库位置、磁盘分区和 schema 版本沿用。
- 追加从已验证的游标起步。既有累计 JSON 的内部游标容纳有界、无原文的候选尾、已处理的 fork 边界和本地 turn/模型状态，沿用旧 shape 的可选读取和版本化回退。有界尾存放响应 ID 摘要、候选位置和计数组，不保留正文。迟到的匹配副本、压缩锚、尾溢出或前缀变化可能碰到已发布候选时，在同一捕获代内重读必要来源，使用现有完整来源替换路径。有证据确认只涉及尾部时用增量路径。替换时重算旧 owner 和新 owner 的汇总。游标与事件、工具和 turn 信号一起提交，重试不得留下两份表示。
- 请求键保持逻辑 source 等价性。归并时使用相同的捕获代校验，避免压缩/明文、移动及重写的重复和幽灵行。保持 `scanruntime`、只读查看和现有 OTel 与 JSONL 所有权排他规则。更正 rollout 归属时，activity/tool 与 turn/work-signal 的内部关联要一起使用 canonical owner，既有安全提取、日志覆盖与 OTel 匹配门禁继续生效。
- 双写配对尾只跟踪仍可配对的最后一笔原生请求。另存最多 8 个待补模型或位置的 turn 摘要，相同 turn 的多笔请求共用一个名额。后到上下文命中时重读该来源，重新计算待补集合。溢出后，先在已提交的执行表示中核对当前来源、前缀位置和对应 turn，确认命中才整读来源。解析版本 15 在下一次扫描时重读旧版 Codex 来源一次，重建待补集合并修正已发布的位置和模型。
- 普通追加只需检查本批上下文和有界摘要。只有从既有检查点追加、待补集合已溢出、本批收到上下文且尚未确定要重读时，才查询已提交的响应事实。为覆盖寄存在其他来源账本行内的表示，查询在最坏情况下会检查整个响应账本，成本随响应行数、事实大小和表示数增长。命中后再按来源重读。正常追加读量与溢出查询耗时应分别验证。
- 旧索引可读。未取得新关系证据时不从旧 `parent_id` 猜边。升级或读取失败期间应沿用既有 source/generation 覆盖与发布标记，已发布的旧读数据只能以带旧口径说明的同一快照呈现。严格树统计使用验证过归属的事件集，并将未完成来源显式报告为部分。禁止把同一受影响来源的旧/新行同时投入新树与全局总量。不可读来源保留原有行，等可读时再在来源事务内替换。无修改的重扫复用检查点，独立检查空闲、失败恢复和旧读路径的时延。

旧二进制可打开同一库，也可写回。旧只读路径按 `usage_events.session_id` 读取，会把仍在库内的独立 Guardian 小计计进发起者的自身汇总和调用页，旧输出缺少树及新覆盖字段。旧写路径把新版 parser 代视为游标不兼容，对可读的受影响来源从头套用旧规则并改写游标。它可能恢复父子混记与继承副本，或丢掉旧解析器不采集的父侧 Guardian 响应。混用两代写入方会使两种投影交替发布。切回新版后以当前 parser 代重扫或重建两个投影，在来源事务中替换成新版唯一响应和角色事实。原始 rollout 仍在且可读时收敛到同一新版结果；不可读来源沿用部分覆盖规则。旧版回写与新版重建的验收仅在副本内执行。 [用量游标代检查](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/codex_signals.go#L15-L25) · [会话索引代检查](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/session/session.go#L350) · [旧自身调用查询](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/session_usage.go#L82-L91)

## 树、视图与计数

从同一逻辑来源的 typed edge 组装 `(client, id)` 邻接表。先读全体适用 Codex 元数据，再应用客户端、时间、查询和范围选择，避免因筛选丢掉祖先。对等价副本合并，互相矛盾的边、缺父、自指及环都作为无法证明的连接。迭代展开和后序汇总，避免深递归。没有可信根的已知帮手在全局保留自身用量，从主会话计数和面向人的树中排除。可直接按 ID 查看自身与覆盖。缺版本的老记录用覆盖状态区分“没有后代”和“尚未确认关系”。

| Codex 角色或来源证据 | 选集与覆盖 |
| --- | --- |
| 有当前或仍可验证的上一代角色事实 | 已证根进入浏览器和桌面根集，已证帮手随其可证根。来源暂不可读时用仍可验证的已发布事实，并报告来源缺口。 |
| 已知帮手但关系缺失 | 保留 CLI 节点查询和账本行，`root_session_id=null`，标记 `session_tree_unresolved`。树浏览、桌面根集与 `usage stats` 根数均略过该无根节点。已证执行用量进入全局汇总。 |
| 旧代未重读或来源不可读而角色缺证 | 保留旧口径数据与 CLI 查询，`role=unknown`、`root_session_id=null`、`session_tree_reindex_required`。桌面和浏览器只显示已验证根及部分覆盖，`usage stats` 只用已证根作会话分母并提示覆盖缺口。保留可确认的账本用量。若整个索引不可读，沿用不可用视图。若仅角色未核实，0 表示已证根数，浏览器保留 PARTIAL 和既有列表查询入口。 |

验收同一代中的已证根 P 与旧节点 X，X 仅有旧 `parent_id=P`，分别保留 X 的停留旧代与来源不可读情形。CLI 仍能查到两节点，`usage sessions` 的 X 在未连接组。桌面及浏览器只发布 P，范围覆盖为部分，`usage stats` 的根数为 1，旧用量及可证账本数据仍可核对。角色补证为独立根时才新增第二个根。角色补证为 P 的子节点时，仅将 X 加入 P 的树。

把独立的根集合键交给 reports 的会话数折叠。每个过滤或区间键只数已归属执行会话的事件触达的同一已验证根一次。金额、token、模型与 Provider 的用量统计按唯一响应折叠，独立 Guardian 开销进入用量分子，物理发起线程锚点不增加会话统计项。无用量的索引会话沿用现有选集窗口，根数取匹配索引节点所代表的根。保留根自己的项目和会话时长语义。用于计算 Work/Auxiliary 选集的类别来自根的有效分类，因而根的有效覆盖决定它的 Guardian 归到哪个范围。仍可直接查看节点的自动分类、存储的覆盖值和角色。Scope 变化不改变已入账 token、定价或全局消费范围。无可证根时用 `unknown`，在现有覆盖机制下呈现。

同一 `sessionorigin.Reader` 快照供给选中节点和对应根集。列表、搜索和工作信号继续使用入选节点，分页前按节点自身有效分类计算 `session_selection.unknown_count`。桌面在同一向量内用根集汇总会话数、时长、项目和来源未知数，再按根自身末次活动生成有界 `recent[]`。原有索引行的身份、分类和分页仍供查询调用者使用。Widget 保持从同代桌面视图接收摘要，按既有覆盖规则保留 `unknown_count` 数字或显式 `null`。统计事件窗口与桌面索引末次活动窗口沿用各自条件。字段和验收数值见 [计数与分页契约](requirements.md#计数与分页契约)。

各节点自身折叠已归属执行事件。后代折叠所有子节点的自身和后代自身，独立 Guardian 小计折叠本节点及其所有已连后代所发起、仍无可证执行方的响应。每级合计相加这三个互斥分项。全局消费从唯一响应账本折叠。只有同一币种且口径相容的成本可直接相加，缺定价证据时保留已知金额与未定价项。仅有独立小计的真实发起会话在 `Usage.Sessions` 的树视图中可补充可查的元数据行，自身字段仍以实际执行请求计算。

所有按自身取数的读路径先用同一归属状态筛选，再聚合或裁页。`SessionUsagePage` 的调用总数、取页、缓存榜的逐节点切片、`usage_sessions` 派生时段与固定选择的 `quota_valuation` 都采用执行侧口径。独立小计仍使用已入账事件的同一定价读快照，与自身和后代分项一起返回。Guardian 原始事件不会替发起线程补造调用记录、工具/turn 信号或节点。 [旧分页计数](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/session_usage.go#L69-L91) · [现有逐会话派生](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/usage.go#L2359-L2391)

## 快照与字段

用量读接口从同一选集供给计量行及过滤前的覆盖投影。直接查看按请求节点和对应树取覆盖，会话用量报告按整个匹配选集取覆盖，分页与空数组不会丢失发生事实的原因码。 [覆盖输出](#从发生事实到输出覆盖)

| 表面需要 | 提供方式 |
| --- | --- |
| 节点、角色、父、根、深度、孩子和后代计数 | session 索引的 typed owner/edge、一份记录一致的关系图。根和计数随同一快照提供给 TUI 与 CLI。 `parent_id` 单列不能直接成为公开边。 |
| Work/Auxiliary、计数和影响面 | 在 `sessionorigin.Reader` 的向量范围内先解图再选集，根的有效分类决定节点入选。`Stats`、`Presentation` 的会话数统计对应事件所触达的根，desktop Go 的视图统计对应索引选集的根。原有直接分类读和覆盖写继续依据节点，Popover 和 Widget 消费有界根摘要。 |
| 无会话库的 usage 读 | 保留只读缺库处理。当前 source 版本的 canonical owner 与 typed 关系可从核心既有来源游标的最小字段投影。只有索引库存在的零用量节点通过索引补充。两个快照报告同一来源却给出冲突身份时为部分。缺可验证角色的旧 core 保留旧读通道的覆盖提示。 |
| 自身、后代自身、独立 Guardian 小计、合计 | 同一个定价读快照按执行节点与发起锚点批量归约，扩展 `Sessions` 与 `SessionUsagePage` 的读取边界。事件内计价一次，按已证实后代在内存后序折叠。每个已知用量块提供同组事件折叠出的 `PricingReport`，`cost` 与 `api_equivalent` 同值，文本沿用后者的完整、部分或不可用金额。计价完整性同时反映该块归属覆盖与缺价调用。`session show --tokens` 的调用页和额度仍按所选执行节点，树及已知成本在同一读快照返回。 |
| `usage sessions` 未连接数量与旧索引提示 | 从同组可输出账本行取得 `session_tree.root_session_id` 和覆盖原因。未连接数量等于根 ID 为 `null` 的 Codex 行数，`session_tree_reindex_required` 与 `session_tree_unresolved` 分别驱动对应英文提示。文本将该组放在已验证树之后，JSON 仍沿用平面行序。 |
| 路径、关系状态、警告 | 新的 JSON 字段只输出已允许的 canonical ID、类型、数字和稳定原因码。不传 raw 响应 ID、rollout 路径、提示、环境、工具 payload 或账户标识。终端的选中 ID 按既有安全输出规则呈现。旧、部分和无图状态用警告与 null 表达，勿伪造父边和零用量。 |

两库读取复用当前版本向量与重试设施，短事务读取后释放。详情请求先定拓扑集合，再做一次价格快照下的有界 ID 批量读取，结束前校验向量。稳定时可缓存图节点/索引。同一 UI 阅读使用一致的 epoch/revision，更新冲突返回现有可重试或部分状态。保持浏览器只读索引路径，进入 Tokens 才取子树用量。读取只从已提交状态投影，避免逐节点扫描所有调用、按键全库读取和新的持久缓存。

## 交接分解

摄取先提供可重放账本与角色证据，树投影在同代账本和索引上归算，命令及桌面读取投影。实现边界、定向验证、隔离副本验收与稳定规范收尾见 [任务分解](tasks.md#tasks)。
