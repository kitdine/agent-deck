---
status: active
created: 2026-12-19
updated: 2026-12-19
---

# Claude compact 用量：架构

本文落实 [需求](requirements.md) 的计量规则。公共来源身份、游标、重放接口归 T1 `versioned-client-adapters`，核心写入口、迁移编号和发布归 T2 `incremental-ingest`。本文只定义 compact 判定所需的契约，并在[接口假设](#对-t1t2-的接口假设)中列出对二者的需求。T1、T2 评审结果与假设不符时，按影响修订本文并重新评审。

## 现行代码事实

基线 `24b081e1ee789595abe661b077a5c3151a28bf27`。

| 事实 | 位置 |
| --- | --- |
| Claude 根目录为 `~/.claude/projects`，与 Codex 两个根同列于 `discoveryRoots` | [`internal/ingest/ingest.go` L215–L221](../../../internal/ingest/ingest.go#L215-L221) |
| 遍历只收 `.jsonl`（Codex 另收 `.jsonl.zst`），`.jsonl.record` 被跳过 | [`internal/ingest/ingest.go` L332–L334](../../../internal/ingest/ingest.go#L332-L334) |
| `ingest.Discover` 同时供用量、会话索引和扫描运行时使用 | [`internal/usage/usage.go` L1095](../../../internal/usage/usage.go#L1095)、[`internal/session/session.go` L540](../../../internal/session/session.go#L540)、[`internal/scanruntime/scanruntime.go` L1120](../../../internal/scanruntime/scanruntime.go#L1120) |
| Claude 事件只来自 `type=assistant` 的 `message.usage`，键 `claude:<sessionId>:<message.id>`，顶层 `requestId` 不读 | [`internal/usage/usage.go` L2404–L2440](../../../internal/usage/usage.go#L2404-L2440) |
| 同键事件已有在索引中的来源时，保留路径字典序较大的一方（已消失来源不享有该优先级） | [`internal/usage/usage.go` L2463](../../../internal/usage/usage.go#L2463) |
| Claude 请求事实 `Source=claude_jsonl`、`Association=assistant_message_usage`，`usage.speed` 为 `fast` 或 `standard` 时采用该值，仅在 `speed` 字段缺失且 `service_tier=batch` 时取 `batch` | [`internal/usage/request_facts.go` L134–L151](../../../internal/usage/request_facts.go#L134-L151) |
| 全局解析版本从 16 上调时，已存版本为 9–16 的 Claude 来源不会仅因此重读 | [`internal/usage/codex_signals.go` L15–L17](../../../internal/usage/codex_signals.go#L15-L17) |
| 现有定向重放把指定来源的 `parser_version` 置为 `-1`，下次扫描从头重读 | [`internal/usage/codex_signals.go` L13](../../../internal/usage/codex_signals.go#L13)、[`internal/usage/usage.go` L2854](../../../internal/usage/usage.go#L2854) |
| 追加扫描也把来源的 `parser_version` 写为当前版本，即使只解析了新增部分 | [`internal/usage/usage.go` L2036](../../../internal/usage/usage.go#L2036) |
| 轮次 0 经 `nullableInt` 写为 `NULL`，工作信号只统计 `turn_index IS NOT NULL` | [`internal/usage/cold_publish.go` L160–L162](../../../internal/usage/cold_publish.go#L160-L162)、[`internal/usage/signals.go` L83](../../../internal/usage/signals.go#L83) |
| 消失的来源保留已提交的用量，`removed` 恒为 0；`usage rebuild` 对消失来源走保留写入 | [`docs/specs/cli-design.md` L2189–L2190](../../specs/cli-design.md#L2189-L2190)、[`internal/usage/usage.go` L855–L860](../../../internal/usage/usage.go#L855-L860) |
| `SessionStart` 的 `compact` 来源不建立路由边界，compact 沿用会话路由 | [`docs/specs/cli-design.md` L2054–L2057](../../specs/cli-design.md#L2054-L2057) |
| `Rebuild` 逆序处理清单，同优先级按路径升序发现时 `<S>/…` 会先于 `<S>.jsonl` | [ingest.go L385–389](../../../internal/ingest/ingest.go#L385-L389)、[usage.go L862–867](../../../internal/usage/usage.go#L862-L867) |
| `publishPrepared` 的 `reset` 按路径删除除 `codex:response:*` 以外的事件，初始受影响会话也按路径查找 | [usage.go L1940–1956](../../../internal/usage/usage.go#L1940-L1956)、[L2622–2639](../../../internal/usage/usage.go#L2622-L2639) |
| 新非原生来源可经 `publishFacts` 进入冷发布，按事件键与工具键查重，大来源还可提前分块提交 | [usage.go L1979](../../../internal/usage/usage.go#L1979)、[cold_publish.go L18–41](../../../internal/usage/cold_publish.go#L18-L41)、[source_pipeline.go L375–416](../../../internal/usage/source_pipeline.go#L375-L416) |
| `upsertTx` 遇到无法按 RFC3339Nano 解析的时间会返回错误 | [usage.go L2444–2449](../../../internal/usage/usage.go#L2444-L2449) |

## 来源形态

只列字段名与取值类别，取自冻结快照 `20261210T042849` 的克隆。

| 字段 | 送出记录 | 返回记录 | 用途 |
| --- | --- | --- | --- |
| `type` | `attachment` | `attachment` | 识别 |
| `attachment.type` | `model_call` | `model_call` | 识别 |
| `attachment.source` | `compact`、`recap`、`WebSearch`、`WebFetch` | 同左 | 只准入 `compact`（D2） |
| `uuid` / `parentUuid` | `uuid` | `parentUuid` 指向送出 `uuid` | 配对 |
| `sessionId` | 会话 ID | 会话 ID | 归属，须等于会话目录名 |
| `agentId` | 内部 ID | 同左 | 不对应子代理文件，不用于归属 |
| `timestamp` | 送出时间 | 返回时间 | 返回时间为事件时间 |
| `version` | 生产者版本 | 同左 | 写入请求事实 |
| `attachment.sent.model` | 模型 ID | — | 模型 |
| `attachment.sent.headerOnly`、`from.runs[]` | 内容摘要 | — | 不读 |
| `attachment.came.requestId` | — | 请求 ID | 排重键 |
| `attachment.came.isAnswered` | — | 布尔 | 准入 |
| `attachment.came.isReplyWithheld`、`stop_reason`、`hooked` | — | 标志 | 不参与准入 |
| `attachment.came.usage` | — | 顶层四列、`cache_creation` 拆分、`service_tier`、`speed`、`inference_geo`、`server_tool_use`、`output_tokens_details`、`iterations[]` | 顶层四列与拆分计量；按 `claudeRequestFacts` 判定执行档；`iterations[]` 只核对 |

### 冻结样本与规则选择

按[需求所列快照](requirements.md#已核实的观察)统计。主日志 4864 份、子代理 54 份。助手原始请求号去重 34816 个，按普通事件准入筛得 81307 行、34708 个非空请求号。212 个请求号跨会话，28 个四列有差异，全部在跨会话比较时出现。匹配必须限定 Claude 和规范会话，不能只用请求号。

| 场景 | 实测及处置依据 |
| --- | --- |
| 异量接管（第二类） | 34920 个会话内请求组、26352 个同文件同消息多行组，四列冲突均为 0。29 个 compact 请求与助手交集为 0。分段捕获可能只见部分消息，不能据最后可见值认定修订 |
| 脱离与恢复（缺失属第一类，混合代次属第二类） | 附带库 44960 笔 Claude 事件中 6085 笔来源标缺失，6005 个键不在现存日志，8 个 compact 会话两项均为 0。旧库 `detached:` 为 0，单次快照无法观察连续改写。恢复历史副本可能混代，复用逐笔证明 |
| 陈旧归档（第二类） | 10 份伴随文件中 29 次调用均有不同请求号，多返回、跨文件重复和异值副本各 0。普通助手 38959 个消息键中跨文件重复 0。移动或恢复早期备份仍可能带回旧值 |
| 缺请求号（第一类） | 9055 行、4039 条消息、4027 个会话，其中 1135 行来自 2.1.339/340。与带请求号的助手会话交集为 0，与 compact 同会话 0 行，落在同会话送出至返回区间及前后各扩 300 秒仍为 0。不能据版本排除缺号，也不把观察窗用作判据 |
| 异名归档（第二类） | 4918 份 JSONL 中路径与记录会话不符、多会话、不可读各 0。主日志按会话命名，子代理按上级会话目录归属。复制或改名后仍是发现器接受的 JSONL，文件名不能证明归属 |

这里的第一类有实际样本，第二类只采用通用保守规则。快照记录了客户端的写入结果，不能证明从未出现过其他布局或修订。

## 来源种类与发现

在 T1 的 `claude` 适配器下注册第二种格式 `claude_model_calls`（初始修订 1），来源种类为 `sidecar`，仅启用 usage 域。

- 匹配 `~/.claude/projects/<项目>/<会话>/subagents/model-calls/<名称>.jsonl.record`，深度和目录名都须吻合。其他位置的 `.record` 不进入清单。
- 只供用量使用。会话索引、搜索、工作信号、工具活动和会话来源分类不读取该格式。现行 `session.go` 直接消费 `ingest.Discover`，T1 须提供按种类过滤的发现结果，或由本专题在会话侧过滤（见 H1）。
- 来源身份、路径拼写、链接处理、不可读与消失判定沿用 Claude JSONL 的现行规则与 T1 的公共契约。
- 读取策略：文件发生任何变化时从头重读整份。独立记录路径形来源键与偏移游标，整读避免把未配对的送出记录带进游标。重读只经按键幂等写入，不产生重复。

## 解析

对一份 `.record` 按文件顺序逐行：

1. 不能解析为 JSON 对象的行计为 `malformed`。
2. `type` 不是 `attachment` 或 `attachment.type` 不是 `model_call` 的行计为 `ignored_non_usage`。
3. 送出记录登记 `uuid → (model, source, sessionId)`，须能唯一配对。
4. 返回记录按 `parentUuid` 找送出记录，产出候选调用。

候选调用的判定结果：

| 结果 | 条件 | 计数 |
| --- | --- | --- |
| `no_usage` | 无 `came.usage` | `ignored_non_usage` |
| `unsupported_source` | `source` 不是 `compact` 且带用量 | `unsupported`、`unsupported_usage` |
| `unprovable` | 未唯一配到同会话 compact 送出、未回答、请求号为空、模型为空或 `<synthetic>`、会话与目录不符、返回 `timestamp` 缺失或不能按 RFC3339Nano 解析、顶层四列不全或四列及已提供拆分中存在非整数或负数 | `unsupported`、`unsupported_usage` |
| `zero` | 顶层四列之和为 0 | `ignored_non_usage` |
| `ambiguous` | 同请求多条返回，不能按下述规则证明同值或更正 | `unsupported`、`unsupported_usage` |
| `candidate` | 其余 | 进入准入判定 |

同一文件按请求归组。模型、四列、缓存拆分与归日一致的重复表示只取一份。逐列不减不证明更正，异值交给[逐笔判定](#准入暂缓与接管)，无证据则隔离。时间非法的返回逐条拒绝，不影响其他请求。

`iterations[]` 存在且各项之和与顶层不等时，仍按顶层计量，只在测试中断言该情形不改变结果。

## 身份

| 项 | 值 |
| --- | --- |
| 事件键 | T1 固定 `claude-call:<编码会话>:<编码请求>`。规范会话与原始 `requestId` 各取非空 UTF-8 字节，分别作无填充 base64url 编码。助手仍用 `claude:<sessionId>:<message.id>`。写入、冷查、接管、脱离恢复及索引校验共用 T1 编码器（H5） |
| `event_id` | `requestId` |
| `event_at` | 返回记录 `timestamp`，按现行规则归一为 UTC |
| `model` | 送出记录 `attachment.sent.model` |
| `turn_index` | 0，写入为 `NULL`，不占轮次，不进入工作信号 |
| `source_path`、`source_offset` | `.record` 的逻辑路径和返回记录的字节偏移 |
| Token 列 | `input_tokens`、`output_tokens`、`cache_read_tokens`、`cache_creation_tokens`，有拆分时另写 `cache_write_5m_tokens`、`cache_write_1h_tokens`；与普通 Claude 事件同列同义 |
| 请求事实 | `Source=claude_model_call`、`Association=compact_model_call`，直接复用 `claudeRequestFacts` 生成后只覆盖这两个字段，保留 `speed` 缺失时的 `batch` 回退 |

## 请求号索引与覆盖证明

T8 的一个迁移仅建两个索引。`S` 为 T1 规范会话。映射、脱离证明和待核状态复用 T1，不另建差异标志或恢复队列。

```text
usage_claude_requests(session_id, request_digest, owner, event_key,
                      PRIMARY KEY(session_id, request_digest))
usage_claude_request_sources(path PRIMARY KEY)
```

- 请求表保存已计事件的持有者（`assistant` 或 `compact`）、实际事件键和请求号 SHA-256 十六进制摘要。只在事件成功落账或核实已有同一归属时登记。普通助手读取顶层 `requestId`，按 `(S, digest)` 与实际事件键核实持有者。普通消息保持原键，缺号不捏造关联。
- 来源表只证明从偏移 0 到捕获端点已按本修订处理普通日志。随检查点提交，验证过前缀的追加可续用。换代重建，只有后缀、版本已升或路径相同均不能补证。表中不写脱离键。
- 覆盖集包含 S 的普通日志、子代理、归档以及仍持有 S 用量的消失或脱离历史。按当前持有的每个事件键核对请求表与 T1 逐笔证据（旧修订、来源及范围摘要、执行身份和状态）。旧键无证据视为未知，已读缺号与从未核实分别标识。脱离时证据随键保留，恢复一笔只更新该笔并重新评估相关候选。同路径多代互不覆盖，不要求恢复整个路径。
- 完整读取只能证明处理过。仍须逐笔排除潜在重复，空集须有完整发现依据。历史缺证及无请求号均按下文规则处理，不阻塞无关用量。

## 同轮计划与提交顺序

1. T2 接受完整清单后，在选变化文件与分今日/历史批之前，按 `(claude, S, usage)` 合并已提交归属、本轮发现和未决依赖。首见或变化后没有可靠归属的普通来源先列为未知，按捕获范围内各条记录的 `sessionId` 归入所有相关会话，不凭文件名或首行放行。复用本轮普通读取，未知范围无法缩小时所有可能受影响的 Claude 伴随候选等待，其他已证独立项照常处理。
2. T1 `ReplayStep.Select` 结合运行时依赖闭包，对有伴随文件或新证据的会话，补选缺完整索引的现存普通来源做 `Full`。旧版 16、仅追加、元数据未变或伴随文件后到也适用。完整来源可复用或续读，无关会话不因 T8 全扫。
3. `usage scan`、watch、serving 与 `usage rebuild` 均在同轮先确认普通来源再判定伴随文件。历史依赖可前移，组内保留逆序优先级。并行解码不改变提交顺序，等待时不占写事务。T2 每次今日及最终发布前检查未知范围和前置提交，未齐则保留旧结果或标 `partial`，不发完整值。可读归档本轮解析后即重判。
4. 不可读、复验失败、取消或提交失败保留受阻项旧事实与检查点。使用 T1 `MarkSessionReplay` / `MarkReplay` 持久化依赖待办，前置提交不能先清掉伴随待办。中断后按未完清单和待办续接，即使伴随文件未变也处理一次，全部成功才按捕获代清除。已读完的语义缺证走下文逐项隔离，不进入失败重试。

## 准入、暂缓与接管

所有路径按捕获上界归并同一 `(S, message.id, requestId)` 的助手行。多消息只有在唯一指向同一次执行且同值时合一。先核对原持有者、脱离历史和 T1 规范键映射，再逐笔判定。

| 证据 | 处理 |
| --- | --- |
| 已证独立 | 同会话无相同请求、无待排除重叠的合法非零 compact 按键入账。普通助手沿用现有准入。不同会话、已证不同请求或由生产者明确标识为另一独立执行的记录各计一次 |
| 缺请求号或历史证明 | 没有相关 compact 时普通消息照计。对同会话另一表示，能以稳定执行证据排除重叠则独立计量，否则保留已计一方，隔离新候选。同轮都未计时普通日志先处理。已确认属于另一独立调用的普通消息（如后续同消息补齐不同请求号）不得因同会话有缺号而整体停计。缺号、时间接近或相隔、四列相等均不足以配对。两种到达顺序都检查，补获请求号后按原消息键重判 |
| 唯一等量配对 | 同会话同请求，核对模型、四列与缓存拆分一致，归日按接管后的事件时间重算。已有助手时不新增 compact。助手迟到时写入或确认助手及事实，按确切 compact 键排除旧事件和事实，保留配对映射，净增为零。不得仅凭助手索引删旧 |
| 异量或其他冲突 | 不作接管。只接受 T1/T2 验证的同执行原位修订或更正，例如对已证明相同的原始范围按修正解析规则复算并证实旧值错误。仅更正已证差值，重新等量后才可配对。最后可见行、完成标志、单调增加或路径优先都不能单独证明更正 |
| 证据仍不足 | 保留旧量，不写第二份，不分摊。复用 T1 逐项待核原因、来源范围与候选摘要，按 T2 与独立新增和已处理游标一起提交，覆盖 `partial`。同代不重读、不循环标记，未解差异阻断 A1。相关新证据、内容替换或修订变化时定向重判一次，消歧后原子补计或合并并清除对应待核 |

冷发布不能仅查 `absentUsageKeys`。`publishColdSource` 批量写之前按请求行和 T1 编码的 compact 键查重，缺号检查同会话潜在重叠。命中或不确定时整源回常规事务。涉及配对的普通日志和伴随文件禁止 `publishPrefix` 提前提交。无冲突的冷写同样登记请求与完整读取证明。

事务内复验双方代际和持有者。两个方向均显式加入 `(claude, S)` 到 `affected`，包括跨路径和脱离事件。`rebuildSessions` 刷新 `usage_sessions`，使新旧日期、模型的派生分区失效。事件、请求事实、索引、映射、诊断、汇总、检查点及覆盖一次提交，失败全部回滚，提交后重试不重复。

## 来源删除与恢复

整源消失冻结检查点和原有贡献。变化整读只重置读取位置，绕开 `publishPrepared` 的 `reset` 按路径批删。截短、删行或改写的缺项只改挂 `detached:claude:<hex>`（原 Stored 键 SHA-256），保留键、时间、模型、Token、计价、请求归属及逐笔证据，不建来源行。恢复与重建都按原键核对。仅同值副本可按优先级换主，同优先级活跃路径取字典序较大者。即使原件已脱离，旧副本的异值也不能覆盖已计值。

## 写入、发布与升级

T2 核心入口负责常规、冷写和分批事务及发布。D1 要求升级首扫读全部现存 `.record`，逐次按准入规则判断，旧版无逐次用量的压缩不推算。只对依赖集合中的普通日志补建完整索引，不按调研次数或会话数限额。T8 在 T1（42）和 T2 `checkpoint-upgrade`（43）之后，用迁移号 44 建两表；其后是 T2 `logical-record-pages`（45），I3 仅在需要新增 DDL 时占 46，以装配时主控核定为准。新计量改变事实，用量快照必须重建，Go 与 Swift 均不把前一版快照作为本版完整结果。旧备份导入后按同轮计划补齐，新备份随核心库保留两表。

## 计价与归因

compact 事件与普通 Claude 事件走同一计价和归因路径（D3）：按模型目录、请求事实中的执行档、缓存写拆分和会话路由计价；`compact` 不建立路由边界，所以按事件时间的会话路由归因。缺目录费率的模型照常列入 `unpriced_models`。不引入新的价格规则。

## 字段处置

D4 沿用现有 JSON 字段，不增加 compact 小计。只计成功提交的结果。

| 字段 | 变化 |
| --- | --- |
| `imported` | 新事件键首次落库，包括接管时新增的助手键 |
| `updated` | 已存同键事件发生实际更新。接管差异本身不另加一次 |
| `replaced` | 沿用 [CLI 计数](../../specs/cli-design.md#L2182-L2190)的事件更新与已登记来源重置、换版或强制整读计数。普通追加的整读策略不等于重置。同修订同内容幂等重放不产生事件替换，强制重建的来源计数与事件净增量分开核对 |
| `removed` | 始终为 0，接管排重不计移除 |
| `unsupported`、`unsupported_usage` | 同步记录 `unsupported_source`、`unprovable`、`ambiguous` 与无法证明覆盖的用量。按候选去重，失败重试、同代复用不增计 |
| `ignored_non_usage`、`malformed` | 前者包含非模型调用、`no_usage` 和 `zero`，后者记录不能解析的行 |

异量未证记 T1 待核原因，已证更正记更正依据，内部按规范事件键去重。保持既有部分覆盖表示，不扩展 CLI JSON、桌面 wire 或信号。

## 隐私

只解码判定和计量所需字段。键编码可逆，按逻辑标识符保护。请求索引按摘要查找，来源表只存逻辑键。诊断输出不含原始标识符、路径、正文、提示词或工具参数。

## 对 T1、T2 的接口假设

| 接口 | 装配条件及退路 |
| --- | --- |
| T1 H1、H2、H5 | 按「给 T8」注册仅 usage 的 `sidecar` 格式 `claude_model_calls`，变化整读，固定使用 `claude-call:` 编码器。会话侧缺过滤时按布局排除，不能改用其他键 |
| T1 H3、H6 | 按域选择重放、枚举已知及未知归属。若尚无首见归档归属接口，T8 在本轮普通解析后补齐关联，未明前不放行 |
| T1 H4、T2 W1、W3 | 复用逐笔证据、脱离与原子配对。冷写不支持时退回同一 SQLite 来源事务。无法保证原子性则回滚，禁止跨事务接管 |
| T2 W2 | 按装配头连续分配迁移号，由 T2 核定组合头 |
| T2 W4、W5 | 批前闭包与发布前检查覆盖首见、历史及未决依赖。按 T2 逐项隔离取代整源缺证重试，接口未齐时不发布受影响的完整结果。单列依赖读取量供 A5 核对 |

## 核账方法与四类样本

只用于验收，产品代码不实现。对每个带 compact 调用的会话：

1. 按主会话 JSONL 的文件顺序遍历。普通助手记录按 `(message.id, requestId)` 去重，累计逐模型四列的净增量。
2. 每条带 `modelUsage` 的 `cost-state` 记录给出逐模型累计值。它没有 `timestamp`，以其前一条带时间的记录近似区间端点。只比较 `startTime` 相同的相邻两条。
3. 区间残差 = `cost-state` 逐模型增量 − 区间内普通助手净增量。
4. 每次 compact 调用按返回时间放入端点包住它的区间，并分类：
   - **单次可归属**：区间只有一次调用；残差只有一个非零模型，等于该调用四列，且等于其送出模型。
   - **多次仅合计吻合**：区间有两次及以上调用；残差逐模型等于这些调用之和，不能逐次证明。
   - **无前置累计**：调用之前没有 `startTime` 相同的可比 `cost-state`。
   - **混有其他用量**：残差含其他非零量或不吻合。
5. 无 compact 的区间作对照，统计非零残差和与任何 compact 四元组相等的个数。

快照 `20261210T042849` 的结果：29 次中单次 17（覆盖 5 个会话，17 次都离区间两端超过 1 秒）、组内 6（3 个双次区间）、无前置 3、混合 3；对照区间 61 个，非零残差 6 个，与 compact 四元组相等 0 个。把子代理助手记录按时间计入残差后结果不变。

验收时：

- 预期清单直接从 `.record` 取每个应计调用的会话、模型、返回日期与各 Token 列，不经产品代码。
- 同一输入剔除全部 `.record` 建立总基线，另逐一剔除目标调用的所有副本做单项对照。每组从独立状态起算，不能从已入账的库删文件充当基线。首次计入后的净增量须与预期逐项相等。
- 四类都至少有一个样本。真实快照缺某类时用合成夹具补足，并标明为合成覆盖。
- 合成夹具另覆盖等量接管、异量隔离与有证更正、同请求多返回、陈旧副本、部分恢复、定向重读、顶层与迭代不等、无请求号双向到达、首见异名归档及不可读恢复。

可复现脚本与结果表保存在主控状态目录的 `v0.11.0/claude-compact-usage/`，只含计数、Token 整数和标识符摘要。验收记录直接写出所需数字，不以该目录作为引用。
