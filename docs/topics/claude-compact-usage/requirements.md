---
status: active
created: 2026-12-19
updated: 2026-12-19
---

# Claude compact 用量采集与计量

## 来源

- 版本成员：v0.11.0 契约 T8（`v0-11-0-contract` 的「版本成员」表），联合验收 A1、A4。T1 `versioned-client-adapters` 提供来源身份、游标和重放接口，T2 `incremental-ingest` 统筹核心写入口与迁移顺序。本专题只判定 compact 调用本身。
- Beads：`ad-ingest-redesign` 中的 I4；`ad-v0110-iteration` 的调研汇总评论 `ca20f8df-f4e3-5177-8dc8-5f0c3f65ff27` 与选题评审评论 `22ce9fd7-d4eb-574c-a8b9-489396fa75db`（评审条目 P1 R1-05）。
- 规划基线：`main` 的 `24b081e1ee789595abe661b077a5c3151a28bf27`。本文的代码引用以该基线为准。

## 问题

在已核对的样本中，Claude Code 从 2.1.339 起把上下文压缩等辅助模型调用写入会话目录下的 `subagents/model-calls/calls.jsonl.record`。每次调用写一对记录：送出（`sent`）和返回（`came`）。compact 的返回带有完整的 `usage`，普通会话 JSONL 里没有对应的助手记录。AgentDeck 现行发现只接受 `.jsonl`，Claude 解析只接受 `type=assistant`，所以这部分用量从未入账。

### 已核实的观察

冻结语料快照 `20261210T042849`（`MANIFEST.sha256` 的 SHA-256 为 `9896ea95a19f687476c760c3b415d88dbabbc62a022943af77a5b467d9c44060`）的克隆上，只读统计结构和计数：

| 项 | 计数 |
| --- | --- |
| `.record` 文件 | 10 个，共 82 行，全部为 `type=attachment`、`attachment.type=model_call` |
| 送出 / 返回 | 41 / 41，每个返回的 `parentUuid` 都指向同文件内的送出记录 |
| 返回按 `attachment.source` | `compact` 29（全部带 `usage`），`recap` 8、`WebSearch` 2、`WebFetch` 2（均无 `usage`） |
| 29 次 compact | 分属 8 个会话；`sessionId` 都等于所在会话目录名；`requestId` 两两不同；`isAnswered=true`、`stop_reason=end_turn`；`usage.iterations` 都只有一项且 `type=message`，四列与顶层相等；用量都非零；缓存写 5m 与 1h 之和都等于 `cache_creation_input_tokens` |
| compact 的模型 | `claude-opus-5-5` 17、`claude-fable-5-2` 10、`claude-sonnet-5-5` 2（取自配对送出记录的 `attachment.sent.model`） |
| compact 的生产者版本 | 2.1.339 有 12 次，2.1.340 有 17 次 |
| compact 四列合计 | 输入 117744、输出 392829、缓存读 12918328、缓存创建 51912 |
| 与普通记录的重叠 | 29 个 `requestId` 只出现在 `.record` 中，任何会话或子代理 JSONL 都没有 |
| 与旧账本的重叠 | 快照附带的 AgentDeck 状态中，29 次 compact 所属的 8 个会话均已有 Claude 用量；按会话和四列比对，或按 `requestId` 比对，都找不到对应事件 |
| `agentId` | 29 次都没有同名 `subagents/agent-<id>.jsonl` 或 `.meta.json`，compact 不是子代理会话 |
| 压缩边界 | 主会话 JSONL 共有 105 条 `system/compact_boundary`（`auto` 89、`manual` 16）。只有 2.1.339 和 2.1.340 的 29 条有逐次调用记录。2.1.322–2.1.337 的 76 条没有逐次用量来源 |
| 其他新记录 | 主会话与子代理 JSONL 中共 39320 条 `api-request`，均无 `usage`。`querySource` 分别为 `sdk` 34041、`repl_main_thread` 4218、`agent:builtin:general-purpose` 1048、`agent:builtin:web-fetch` 13 |

调研时本机分时只读数据（R2–R4，非冻结快照）给出：27 个 `.record` 文件，98 送出、98 返回，66 次带用量的返回都是 `source=compact`，分属 19 个会话。按 `cost-state` 累计增量核账：40 次单次四列精确吻合，6 次只有组内合计吻合（3 个双次区间），20 次证据不足（10 次区间另有其他用量，10 次早于首个可比边界）。冻结快照按同一方法核账：17 次单次吻合，6 次组内吻合（3 个双次区间），3 次无前置累计，3 次混有其他用量；61 个无 compact 的对照区间中有 6 个非零残差，没有一个等于任何 compact 四元组。核账只说明这些调用是独立发生的用量，不证明实际收费金额。核账方法见 [架构](architecture.md#核账方法与四类样本)。

### 现行代码的限制

- 发现：[`internal/ingest/ingest.go` L332–L334](../../../internal/ingest/ingest.go#L332-L334) 对 Claude 只接受 `.jsonl` 后缀，`.jsonl.record` 不进入来源清单。
- 解析：[`internal/usage/usage.go` L2404–L2440](../../../internal/usage/usage.go#L2404-L2440) 只从 `type=assistant` 的 `message.usage` 产生事件，键为 `claude:<sessionId>:<message.id>`。把 `.record` 改名为 `.jsonl` 也不产生事件（R3 已验证）。
- 请求号：普通助手记录的顶层 `requestId` 不入库，现有账本无法回答某个请求是否已被普通记录计入。
- 回读：[`internal/usage/codex_signals.go` L15–L17](../../../internal/usage/codex_signals.go#L15-L17) 在全局解析版本上调时跳过已存版本从 9 到原当前版本的 Claude 来源，单靠升版本不能补扫历史。

## 目标

1. 识别 `.record` 中的 compact 调用，按下文的准入规则把应计调用计入 Claude 用量，归属到正确的会话、模型和日期。
2. 跨来源只计一次：普通助手记录、子代理记录、重复归档的 `.record` 和定向重读都不能让同一请求出现两次。
3. 迟到助手唯一、等量地接管同一执行时总量不变。异量只能凭独立更正证据改变已计值。
4. 已计入的用量不因来源删除或移走而撤回；来源恢复或定向重读后按原键只计一次。
5. 升级首扫补读全部现存记录文件，逐次审查用量证据。

## 非目标

- 不从 `cost-state` 累计差额、`compact_boundary` 的 `preTokens`/`postTokens` 或任何汇总推算单次用量。没有逐次 `usage` 的压缩（例如 2.1.337 及更早版本的 76 条边界）不入账。
- 不把组内合计或混合残差分摊到单次调用、模型、日期或费用。
- 不计入 `recap`、`WebSearch`、`WebFetch` 的调用；它们在样本中没有 `usage`。所有非 compact 的 `model_call` 即使带用量也只记诊断（D2）。
- 不推定实际收费。金额沿用现有 Claude 计价与路由归因，含义与其他 Claude 调用相同。
- 不新增 CLI 字段、桌面 wire 字段、菜单栏或 Widget 元素。用量变化经现有字段体现，`ux/` 不适用。
- 不改 Codex 的 compaction 配对，不接入 Claude OTel，不改会话索引、搜索、工作信号或工具活动的口径。
- 不重复定义公共来源身份、游标、迁移顺序或写入口。它们分属 T1、T2，本专题列出所需假设。

## 计量规则

以下规则逐次判定，与核账分类无关。核账只用于验收。

### 识别

一次 compact 调用由同一 `.record` 文件里的一对记录组成：

- 送出记录：`type=attachment`，`attachment.type=model_call`，`attachment.source=compact`，含 `attachment.sent`。
- 返回记录：同样的三个字段，含 `attachment.came`，且 `parentUuid` 等于送出记录的 `uuid`。

来源文件必须位于 `~/.claude/projects/<项目>/<会话>/subagents/model-calls/` 下，文件名以 `.jsonl.record` 结尾。其他位置的 `.record` 不读。

### 准入

返回记录同时满足下列条件时为应计调用：

1. **独立。** `came.isAnswered=true`；`came.requestId` 非空；配对送出记录给出非空且不是 `<synthetic>` 的模型；记录的 `sessionId` 等于所在会话目录名；返回 `timestamp` 可按 RFC3339Nano 解析；顶层 `came.usage` 四列齐全，四列和提供的缓存拆分均为非负整数。
2. **未被其他来源覆盖。** 同一 Claude 会话的主日志、子代理、归档及保留历史中没有已计同一请求，也没有尚不能排除重叠的记录。先在同轮核实普通来源，包括文件名不能证明归属的首见归档。读完日志不能替代逐笔判断。缺 `requestId` 的普通消息仍按原规则计量，只有与另一表示可能重叠时才保留先计一方、隔离新候选。其他会话及有独立执行证据的消息不受影响。
3. **用量非零。** 四列之和大于零。

不满足 1 或 3 的调用不入账，计入来源诊断。满足 1、3 但被覆盖的调用由覆盖它的记录计量。

### 取值与归属

- 用量取顶层 `came.usage`：`input_tokens`、`output_tokens`、`cache_read_input_tokens`、`cache_creation_input_tokens`，以及 `cache_creation` 的 5m、1h 拆分。`usage.iterations` 只作核对，从不与顶层相加。
- 会话取记录的 `sessionId`；模型取配对送出记录的 `attachment.sent.model`；时间取返回记录的 `timestamp`，按该时间归日。
- 不归入任何子代理子树，不占用会话轮次。

### 排重与接管

- 键由会话和 `requestId` 构成，与普通助手记录的 `message.id` 键分属不同命名空间。
- 同请求多条返回或多份归档，同模型、同归日、同用量和拆分的重复表示只计一次。路径优先级只在同值副本间决定归属。原件缺失、截断或移走后，旧副本不得回写已证实的新值。
- 迟到助手先按同一消息归并流式多行。同会话同请求的多条消息能唯一归到同一执行且等量时只计一次。助手与 compact 唯一配对且等量时，同一事务写入助手并排除 compact，净增量为零。
- 四列不同、仅看到部分回复或配对不明时，保留旧量，记待核诊断，覆盖为 `partial`，不猜测、不分摊。只有可复验的原位修订或旧解析错误才能更正。正常独立新增照计，证据未变化不重复读，新证据到达时只重判受影响项。
- 重复读取、定向重读和重放对同一内容的净增量为零。

### 来源删除与恢复

真实用户 2026-12-19 定下全部客户端通用的规则，原话为「只要用了就是用了…删了也还是在的 不存在什么撤回」（由主控 handler 在本次派发中转述）。据此：

- 整份来源或会话目录删除、移走时保留已计用量。文件截断、删行或改写时，未再出现的已计事件脱离原来源并保留，普通日志与 `.record` 均适用。
- 来源恢复、移回或被定向重读时，按原键只计一次，不产生第二份。
- 同一执行的等量接管属于排重，有独立证据的原位修订属于更正，均不因来源消失而触发。

### 历史补扫

升级首扫补读扫描时现存的全部 `.record`，上限为这些文件中逐条满足准入条件并排重后的调用。每次调用必须自带用量证据。更早版本没有逐次用量记录的压缩不推算、不补。升级、全新建库和单次 `usage rebuild` 在输入稳定可读时均须同轮完成，不依赖再次扫描。

## 影响面

- CLI `usage`、`session` 报表与桌面快照中的 Claude Token、金额和会话用量会因新入账的 compact 调用增加，字段不变。发布说明须披露统计口径变化，由版本收口负责。
- 会话列表、搜索、工作信号、工具活动不受影响。
- 稳定契约 [`docs/specs/cli-design.md`](../../specs/cli-design.md) 的「Usage Collection and Attribution」来源清单和 Claude 计量规则在专题收口时同步，见 [tasks.md](tasks.md)。

## 验收

对应契约 A4，并在 A1 的升级、全新建库、增量追加和重复重建对照中核对 Claude 逐日用量。

1. 四类样本分别覆盖：单次可归属、多次仅合计吻合、无前置累计、混有其他用量。分类方法固定在 [架构](architecture.md#核账方法与四类样本)，实施前不改。
2. 从原始 `.record` 独立列出每个应计调用的预期会话、模型、日期和各 Token 列。预期清单不经产品代码生成。
3. 以相同输入剔除目标调用及其副本后独立建出的账本为基线，首次计入后的净增量与预期逐项吻合，不多不少。
4. 逐次核对迟到助手出现、重启和补齐后的结果。等量接管净增为零，异量无证保持原值，有证更正只发生一次。
5. 重复扫描、定向重读、来源移走再恢复的净增量均为零。移走、截断、删行和改写后保留原有用量，重建不能清掉脱离事件。
6. 顶层与 `iterations` 不重复相加。
7. 同请求多条返回、重复归档、来源移走和定向重读后仍只计一次。过期副本不能降低已计用量，未知归属未解决前不能发布为完整。
8. 缺请求号或缺历史证明时区分已证独立与重叠未决，双向到达均不得双计。核账只有组内或混合证据时仍只按各自 `.record` 的独立证据计量，无法唯一归属的残差不分摊。
9. 调研的 66 次与快照的 29 次只作样本来源，不作补扫数量或收费的承诺。

## 已定决策

依据 2026-12-19 真实用户决定与沿用既有口径的指示，由主控转述并登记于 Beads `ad-v0-11-0-contract-assemble`。

| 编号 | 本版规则 |
| --- | --- |
| D1 | 「补读现存的全部记录文件」，按[历史补扫](#历史补扫)逐次判定 |
| D2 | 只准入 `source=compact`，其他带用量的 `model_call` 只记诊断 |
| D3 | 按普通 Claude 调用的模型目录、执行档、缓存拆分和会话路由计价，不推定实际收费 |
| D4 | 并入现有用量字段，本版不单列 compact 小计 |
