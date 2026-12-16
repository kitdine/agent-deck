---
status: historical
retired: 2026-12-16
created: 2026-12-08
---

# Codex 会话树与用量归属需求

来源为 `ad-bug-codex-subagent-rollout-attribution` 和 `ad-v0100-iteration`。设计以 2026-12-08 委派范围和 `e36484927f09d91987567da8dd989fb3c533852d` 的产品行为为基线。

## 问题与依据

旧计量在 `session_meta` 中优先取 `payload.session_id`，缺省时回退到 `payload.id`。会话索引的 `extractCodex` 优先用 `payload.id`，缺省时回退到 `payload.session_id`。一个帮助会话可以拥有自己的 `id`，同时在 `session_id` 中携带主会话 ID。随后回放的父会话 meta 还能改变旧解析器正在使用的计量对象。复制历史的外层时间也可能改写，使现有事件键无法消除副本。当前用量解析读取 `event_msg/token_count`。 [会话索引](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/session/session.go#L1800-L1812) · [旧用量解析](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/usage.go#L2071)

前序隔离调查确认了混合记录、仅新记录的请求、复制历史和跨 turn 压缩配对。以下数值是该调查样本的复核基准，适用于同一个授权副本。

| 已确认现象 | 本题验收口径 |
| --- | --- |
| 前序调查把 339 条旧记录算作未找到原请求的继承记录，包括旧解析器未接纳的行。它们都在 13 个整份改写为同一时刻的旧 fork 文件里，位于最后一个启动之前 | 复制历史全部排除，排除条件与原件可用性无关。保留原文件中的原有请求和 fork 后的本地请求。本地与继承的界线见[架构的继承边界](architecture.md#来源身份与继承边界)：这 339 条里有 323 个请求处在子线程自己的启动和自身 `turn_context` 之下，启动不早于创建，属于本地并入账，合计 input `26345429`、cached input `25239552`、output `134507`。另有 3 条是同一位置上累计值没有变化的重复快照，不构成请求。剩下 13 个请求所在的段没有自身上下文，沿用前面复制历史的上下文，仍按继承排除，合计 input `597365`、cached input `544512`、output `3560`。 |
| 新旧双写，另有 2 个仅新格式的请求 | 逐请求使用可验证的新表示。仅在缺少有效新表示时使用可验证的旧表示。两条仅新请求各入账一次。 |
| 19 个压缩响应的新记录在其 turn 上下文之前，旧记录落在另一 turn | 每个已确认压缩响应入账一次。多计的反例是 input `7049168`、cached input `2099080`、output `28941`。 |
| 6 个历史累计差分异常，42 个旧请求缺有效 turn | 延续既有处理，修复范围不包含补差、猜测模型或回填。 |

金额沿用每笔请求已有的计价依据、部分金额语义和 Guardian 政策。历史 `codex-auto-review` 若缺少实际模型且无适用政策，允许金额不可用。产品须保留真实 token 和未知金额状态。

上游可将 Guardian 审查、后台压缩及分类器的逐响应用量写入发起线程的 rollout。带 Guardian 归属的 `event_msg/raw_response_completed` 提供响应 ID、所报告的 token 和发起方上下文，分类器可以只有这种记录。已验证的顶层 `token_usage_record` 提供响应 ID 和执行 `thread_id`。旧格式在本地执行线程和请求可独立核实时仍可入账。 [顶层用量协议](https://github.com/openai/codex/blob/4a7cc49a2350e06aed1fcda8125a043bc18ed36b/codex-rs/protocol/src/protocol.rs#L2648-L2661) · [Guardian 父侧响应字段与写入](https://github.com/openai/codex/pull/65312/files)

## 产品行为

1. **归属。** 每笔 Codex 响应只入账一次，有明确执行证据时归属实际生成线程。`spawn`、`guardian`、`review` 使用同一树规则。节点以客户端与 canonical thread ID 唯一标识。普通用户 fork 有自己的会话树，起点前的复制历史不入账。仅发起方可证的 Guardian 响应使用下述独立小计。
2. **汇总。** 每级合计为节点自身、所有已连后代的自身，以及该子树的独立 Guardian 小计之和。后代自身与独立小计各有单一归属口径。全局、区间、模型和 Provider 按唯一响应汇总用量，包含已验证的仅父侧响应。cached input 属于 input，reasoning 属于 output。金额按适用币种和既有完整性逻辑累加。
3. **会话统计与范围。** 主会话统计与每会话平均值以根为单位，结果集及分页字段按各自集合计数。一个区间只有孩子发生用量时，仍按该区间已验证的根去重。树选择以根的工作或辅助类别为准，Guardian 随根进入相同范围。节点的角色、独立分类事实和 owner 可核对。完整性不足时明确提示。
4. **树的入口。** 浏览器和面向人的会话用量树只用已知根和可验证的后代组树。普通 fork 以根出现。父缺失、冲突和环不产生猜测边，节点自身用量仍可核对。用户可直接打开已知 ID 的子会话。
5. **兼容。** 支持基线扫描器已接受的 Codex 来源与历史旧格式。增量扫描、必要的来源重读和重建应收敛到相同的已入账事件。原文件、既有库布局、表、列和 schema 版本均沿用。沿用现有查看流程、分页、隐私白名单和 JSON 外层协议，保留非 Codex 的行为。

### Guardian 独立小计与归位

- 校验原始响应的发起线程、响应身份及用量后，父侧独有记录先记入发起会话所在树的独立 Guardian 小计。这笔开销进入祖先和全局的响应总量。发起节点的自身金额、真实子会话集合和主会话数沿用既有单位。分类器无子 rollout 也能如实计量。关系覆盖不足时报告缺口，保留有证据的全局用量。
- 同一响应后来具备可证的子线程执行证据时，用该子节点的自身入账替换发起侧独立小计。若先读到子记录，后来的同响应父侧记录只补证。保持单条账本记录，不能用父 ID、父 turn、模型、token 数值或记录相邻推断子 owner，任何有独立证据的原有请求均应保留。跨根冲突禁止按响应 ID 强行移账。有独立执行证据的记录保留原归属，冲突的父侧表示只报告覆盖缺口。同一响应可证、用量一致但缺少唯一发起方或执行方时，全局记一次可证用量并标出归属缺口。不同响应须有独立证据才能分别入账。
- 相同用量、时间和计价口径下，归位只移动该请求在树里的小计，总 token、金额和请求数一致。新证据若补全实际模型、档位、适用政策或其他计价事实，按既有规则重评同一笔响应，记录已知金额和计价完整性各自的变化。金额无证据时保留实测 token 与不可用或部分金额状态。

## 表面与边界

| 表面 | 设计范围 |
| --- | --- |
| `session --interactive`、`session show --interactive` | 根树浏览，逐节点查看；沿用列表和四页查看器。见 [会话 TUI](ux/session-tui.md)。 |
| `session show --tokens`、`usage sessions` 和相关 JSON | 自身、后代、独立 Guardian 小计、合计及覆盖状态。逐笔调用来自已证实际生成节点。见 [CLI 与 JSON](ux/usage-cli.md)。 |
| `session list`、`session search` | 保留匹配的子会话行及其可搜索文档，按根判定 Work/Auxiliary 纳入条件。保持现有 JSON 集合和分页。 |
| `usage summary`、`usage stats`、作用域 JSON | 延续现有输出形态。汇总 token 与金额按唯一响应计算，独立 Guardian 小计贡献用量和金额，主会话统计按真实根去重。缓存榜仍为逐执行节点的自身分析。 |
| Popover、Widget、Settings | 消费现有摘要，UI 无会话树明细。本题无这些界面的 UX 文档或新控件。 |

原型使用合成数据。生产改动不包括增加 Memories 采集、调整 Guardian 价格、扩大历史来源范围、恢复仍被排除的 13 个继承请求或改变额度测量。Memories 的关联只用于设计背景。真实数据验收仅在既有授权的隔离副本中执行。

专题最后一个任务通过适用评审且完成门禁已解决后，在获授权的收尾边界同步稳定规范。同步范围含用量格式优先级、会话归属与根数、Guardian 范围及受影响的 CLI/JSON 合同，以 `docs/specs/cli-design.md` 为主，相关使用说明同步到 `docs/specs/cli-manual.md`。本轮授权覆盖本地设计、开发、独立评审与验收。提交、推送、创建 PR 及合并等 Git 交付动作须另获授权。 [文档生命周期](../../../documentation-workflow.md#document-lifecycle)

## 计数与分页契约

| 字段和指标 | 计数单位 |
| --- | --- |
| `session list` 的 `data.pagination.sessions.total` | 符合筛选条件的会话行，根和入选子会话各有自己的行。 |
| `session search` 的 `data.pagination.search.total`、`session_selection.selected_session_count` | 前者为匹配文档总数，后者为这些文档所属的唯一会话节点数，均在分页之前计算。 |
| 列表和搜索的 `session_selection.unknown_count` | 入选会话节点中自身 `origin.effective` 为 `unknown` 的节点数。先应用客户端、范围和搜索条件，再在整个分页集合上计数。树根的范围决定成员能否入选，节点的独立分类事实用于这项选集诊断。 |
| `page`、`limit`、`total`、`shown`、`has_more`、`next_page` | 由各自分页集合决定。`session show` 的文档、安全活动和逐笔调用同样以所选集合的行计数。 |
| `usage stats` 的 `totals.sessions` 及各分组的 `sessions` | 按统计窗口和过滤条件内已归属执行会话的事件所触达的 `(client, root_session_id)` 去重。独立 Guardian 小计进入用量分子，发起线程的存储锚点不额外生成一个会话计数项。`average_tokens_per_session`、`average_cost_per_session` 和 `known_average_cost_per_session` 均用对应的根数作分母，并沿用已有价格完整性语义。 |

集合和续页字段的兼容依据见 [会话体验](../../../specs/cli-design.md#session-experience-contract)、[会话分类与范围](../../../specs/cli-design.md#session-origin-classification) 及 [列表分页断言](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/cmd/agentdeck/session_origin_acceptance_test.go#L195-L205)。

### 桌面与 Widget 的根投影

桌面在同一已发布向量上解析父子关系，再选取对应客户端、窗口和范围内的索引节点。窗口沿用节点末次活动落在 `[start, end)` 的规则，范围判断采用根的有效分类。按 `(client, root_session_id)` 去重形成根集。只有后代符合窗口时，也纳入该后代所归属的已验证根。非 Codex 行按原有会话身份计入。已知是子会话但缺少可信根的节点仍可在 CLI 按适用条件查询，并通过现有覆盖提示说明缺口。桌面根集只使用已验证的关系。

| `session_scope_view` 或 App Group 字段 | 发布与显示口径 |
| --- | --- |
| `counts.sessions` | 所选根集的大小。可见项目、最近列表截断和 CLI 翻页均独立于该数字。时长及其平均数使用同一根集的原有会话跨度与窗口裁剪，平均只除以有可测跨度的根数。 |
| `projects[].sessions`、`projects_more.sessions` | 每个根用自身的 canonical 项目归入一个项目组。沿用项目排序及最多 12 组的边界。`sum(projects[].sessions) + projects_more.sessions = counts.sessions`，`len(projects) + projects_more.projects = counts.projects`。 |
| `recent[]` | 从同一根集按根自身的 `last_at` 排最近顺序，返回根 ID 和根自身的项目、标题、模型、起止时间与分类。`--recent-limit` 截断这份根列表。改变它只影响最近条目，`len(recent) = min(recent_limit, counts.sessions)`。 |
| `origin_coverage.unknown_count` | 根集中有效分类为 `unknown` 的根数，范围为 `0..counts.sessions`，Auxiliary 为 0。覆盖完整性与数值分别表达，保留来源不可读和关系缺口的提示。 |
| `session_scope_summary.items[]` 的 `count` 和 `unknown_count` | 匹配同一客户端、周期、范围和发布代。`count` 取该桌面视图的 `counts.sessions`。Work/All 覆盖完整时传递桌面根未知数，覆盖不完整或该数字不可用时编码显式 `null`。Auxiliary 的已接受条目仍为 0。字段缺失和显式 `null` 按现有解码规则区分。Widget 直接呈现该摘要。 |

基线对同一选集用 CLI 会话行数断言桌面会话数，并对两端的未知数断言相等。最近条目上限足够时，基线也断言最近 ID 与 CLI 行相同。迁移后的断言以根集为桌面会话数、未知数和最近 ID 的共同来源，CLI 仍以结果会话节点为单位。项目分项求和与桌面到 App Group 的发布代校验继续适用。 [基线等式](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/cmd/agentdeck/session_origin_acceptance_test.go#L195-L232) · [桌面视图生成](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/desktop/session_scope.go#L473-L510) · [Widget 摘要映射](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/apps/macos/AgentDeckShared/WidgetSessionScopeBatch.swift#L183-L218)

## 验收边界

- 在合成样本中覆盖三层树、同根多个角色、普通 fork、父缺失、冲突和循环。账户总量等于自身事件之和，所有级别的合计可由同批记录复算。核对 Work 和 Auxiliary 各自有根的样例，且全局用量不受范围筛选影响。
- 用一个根和两个可见后代构造 3 个会话、5 个匹配文档和 3 笔已计价请求。以 `--limit 2` 翻页，列表 `total=3`、`shown` 依次为 2、1，搜索 `total=5`、`shown` 依次为 2、2、1。列表的 `next_page` 为 2，搜索依次为 2、3，两个集合末页均为 `has_more=false` 且省略 `next_page`。搜索 `selected_session_count` 始终为 3。同批 `usage stats` 和桌面主会话计数均为 1，每会话平均 token 和金额等于该树的用量总额。再用仅后代发生用量的区间核对根去重。
- 用同一当地日的四节点合成选集校验桌面迁移。P 是 Work 根，项目 Alpha，跨度 `09:00–09:09`。U 是 `unknown` 根，项目 Beta，跨度 `09:04–09:10`。P 的子节点 C 自身分类为 `unknown`，末次活动为 `09:20`；U 的 Guardian G 自身分类为 Auxiliary，末次活动为 `09:15`。两名后代各自属于不同的其他项目。所有节点各有一条命中文档，C 多一条。未知分类先用 `origin_metadata_missing`，保持来源覆盖完整。随后将 U 的未知原因改为 `origin_source_unavailable` 以产生覆盖缺口。为 Widget 分别发布已确认的 Work、All 和 Auxiliary 默认范围。

| 同一选集的观察点 | 可计算的迁移验收值 |
| --- | --- |
| CLI Work/All | 列表 4 行，搜索 5 个文档、4 个命中会话；两者分页前的 `unknown_count=2`，来自 U 和 C。G 依据 U 的范围入选。 |
| 桌面 Work/All | `counts.sessions=2`、`counts.projects=2`，Alpha 和 Beta 各为 1，`projects_more={projects:0,sessions:0}`。`counts.known_duration_ms=900000`。`--recent-limit=20` 得 `[U,P]`，改为 1 得 `[U]`。两次读取都计 2 个根、1 个未知根。 |
| Widget Work/All | 同代条目 `count=2`、`unknown_count=1`。施加覆盖缺口后一致的桌面计数仍为 2、桌面未知根为 1，Widget 条目的 `count=2`、`unknown_count=null`。Auxiliary 的选集为空，桌面和 Widget 的根数及未知数均为 0。 |
| 平均值 | 给这四个节点提供可独立归属、计价完整的请求，使 `usage stats` 总 token 为 300、Provider 金额为 $0.60。期望 `totals.sessions=2`，每会话平均 token 为 150、每会话平均成本为 $0.30。 |
| 最近窗口边界 | 把 C 的末次活动移到次日，查询次日 `today`。P 仍进入根集，`counts.sessions=1`、最近条目为 `[P]`，该条目的 `last_at` 仍为 P 在前一日的 `09:09`。裁剪后 `counts.known_duration_ms=0`。 |
| 超出项目上限 | 另造 14 个根、13 个项目，前 12 组各 1 根，最后一组 2 根且总时长最短。期望 `counts.sessions=14`，可见项目根数之和为 12，`projects_more={projects:1,sessions:2}`。最近上限为 6 时给出 6 个不同根。 |

- 检查旧单写、新单写、双写、19 个压缩配对、继承段有无原件及旧格式缺 turn。同一授权副本按本题规则实测为 68,264 个仅旧请求、2 个仅新请求、72,942 个双写请求和 78 个压缩配对，合计 141,286 个；19 个跨 turn 的压缩样本在这 78 个之内，未观测到该 Guardian 父侧事件。前序调查的读数是 68,316 / 2 / 73,020，其中 73,020 等于双写加压缩配对。它的仅旧一项是把全部来源里用量非零的旧记录按 `last` 与 `total` 去重（141,336 条）再减去双写得到的，没有应用继承、缺 turn 和累计差分规则，所以比本题多 52：多算了 42 条缺 turn 的记录和 13 条被排除且没有原件的继承记录，少算了 2 个与另一会话的记录向量完全相同的请求和 1 个 `last` 为零、只有累计差分的请求。在既有授权副本中分别对账仅父侧 Guardian、子侧已证、父子配对、计价证据补全和冲突，按可证类别提供响应数、input、cached input、output、已知金额与未计价差异。类型未知的 Guardian 独立列示。真实样本缺少的类别用合成输入覆盖并标明来源。公开记录只保存脱敏统计及候选内容身份。
- 用合成源覆盖只有父侧分类器、后台压缩或审查，子侧独有，父先子后，子先父后，重复扫描与重建，跨根冲突及同一响应的双写。仅父侧时核对发起树的独立小计和全局各加一次，自身、真实节点与根数不增。归位后核对子自身增加、祖先独立小计相应减少，两个摄取顺序和重建后的账本相同。相同价格下总量一致。为一条原本未计价的响应补入实际计价依据，核对请求数及 token 不变、已知金额与计价完整性按这一笔证据变化。跨根冲突要保留有独立归属的请求并报告缺口。在同一树的各级祖先汇总中核对同一响应仍只计一次。
- 对同一隔离来源做初次扫描、增量追加、无变化重扫和重建，覆盖压缩/解压等价副本、更新中断及不可读来源。期望同批可验证请求结果一致，旧保留状态的覆盖缺口可见。
- 以入口命令核对常规、窄幅、缺关系、空列表和部分计价状态。核对 JSON 的兼容字段、分页、空值和机器可读性，以及终端切换、恢复与只读保证。

约束与现有产品契约见 [用量采集与归因](../../../specs/cli-design.md#usage-collection-and-attribution) 和 [会话体验](../../../specs/cli-design.md#session-experience-contract)。
