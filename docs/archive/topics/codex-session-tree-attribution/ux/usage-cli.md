---
status: historical
retired: 2026-12-16
created: 2026-12-08
---

# 会话用量 CLI 与 JSON

用户可从一个节点核对自身花费、多层后代和独立 Guardian 小计，也可在会话清单中沿树核对。CLI 文案为英文。共享原型用合成数据展示树分组、字段顺序和覆盖提示，`session show` 展示 `TOKENS` 与 `INVOCATIONS` 片段。字段布局与金额的依据是 rc.3 正式渲染器。 [共享 CLI 原型](../../../../../prototype/README.md) · [用量会话渲染](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/cmd/agentdeck/usage_family_text.go#L140) · [会话查看分段](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/cmd/agentdeck/session_show_text.go#L80)

## 文本

| 入口 | 显示 |
| --- | --- |
| `session show P --client codex --tokens` | 保持 `DOCUMENTS`、`TOKENS`、`INVOCATIONS`、可选安全 activity 和调用分页。`TOKENS` 内按顺序标出 `SELF`、`DESCENDANTS`、有值时的 `GUARDIAN`、`TOTAL`，使用 `PRIMARY TOKENS`、`CACHE TOKENS` 和 `COST` 字段行。逐笔页和额度测量用当前节点的自身请求。 |
| `usage sessions` | 保留 `📚 USAGE SESSIONS` 及现有 `CLIENT`、`SESSION`、独立带时区的 `FIRST`/`LAST`、token、`COST`、`STATUS` 字段。仍按整字段响应式布局呈现，窄屏的缓存字段沿用 `↳` 续行。Codex 后代按层缩进，角色是分组提示，`SESSION` 值保持会话 ID。`DESCENDANTS`、有值时的 `GUARDIAN` 和 `TOTAL` 附在该 Codex 行原有字段后。根、同级和未连接组各自按自身 `first_at` 倒序，空时间排在已有时间之后，同值按 `(client, session_id)` 升序。 |
| 父关系不可用 | 一组已发布的父子事实仍有效时可以只读呈现。当父来源归档或不可读且无法确认根时，显示 `PARTIAL: Some session links are unavailable.`，在已验证树后列出 `UNLINKED SESSIONS · N`。已知自身事件在主行可查，未知后代的 token 显示 `—`、成本显示 `Unavailable`，有可证用量的合计标作部分。 |
| 旧索引 | 角色事实待重读时显示 `PARTIAL: Session tree index needs a rescan.` 与 `Run: agentdeck session scan`。旧账本行放在未连接组，保留其已存数字和时间，树合计无可用金额，JSON 覆盖为 `unavailable`。空索引和命令失败继续使用各自现有文案。 |
| 自身为空 | 已验证节点只有后代或独立 Guardian 有用量时仍显示该节点。自身 token 为 0，`FIRST` 和 `LAST` 的值为空并沿用各自时区字段，后代或 Guardian 及合计可读。 |

按现有字段规则换行。`usage sessions` 沿用汇总渲染器的 48 列最小有效宽度，`session show` 使用其实际输出宽度。成本字段包含币种与金额，和相邻字段有空白分隔。完整金额如 `USD 0.04`，部分金额如 `≈USD 0.09`，无可信金额为 `Unavailable`，正额不足一分时沿用 `<$0.01`。空用量和已计价零额沿用现有零金额语义。非 Codex 行继续走原入口、原字段及原金额和缺价渲染，已有缺少 `pricing` 的结果沿用旧字段回退。stdout 用于数据，stderr 用于命令诊断。 [金额函数](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/cmd/agentdeck/pricing_text.go#L14-L38) · [rc.3 用量成本手册](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/docs/specs/cli-manual.md#L555-L566)

## JSON 合同

- `session show --tokens` 在 `data.session_tree` 加树投影。已有 `data.usage`、`invocations`、`pagination`、`usage.quota_valuation` 表示本节点的用量、调用页和测量。无分页参数的 JSON 保留现有完整调用集合，显式分页只影响调用的显示范围。
- `usage sessions` 保留 `data` 数组和原字段，逐个 Codex 元素加入 `session_tree`。已有 `tokens`、成本、计价、首末时间字段以自身事件计算。JSON 继续按现有行序输出，客户端可按 ID 组树。只有后代或独立 Guardian 有账的真实节点可作为补充行。旧数值字段表示零条已知自身事件，`first_at` 和 `last_at` 用现有空字符串约定。全局核对使用 `usage summary` 的唯一响应汇总。
- 未连接节点仍在原平面数组位置。`UNLINKED SESSIONS · N` 的 `N` 等于同一数组中具备 `session_tree` 且 `root_session_id` 为 `null` 的 Codex 行数。父链接缺口的行用 `session_tree_unresolved`，角色待重读的行用 `session_tree_reindex_required`。对应行及 envelope 均带原因，envelope 的 `partial` 为 `true`。有证据的父链接和已证自身数据按各自可用性保留。
- `session_tree` 的 `role` 为 `root`、`spawn`、`guardian`、`review` 或 `unknown`。`parent_session_id` 为直接可验证的父 ID，`root_session_id` 为可验证的根 ID。根的 `depth` 为 `0`，其他节点逐级加一。`scope` 为树用于选集的 `work`、`auxiliary` 或 `unknown`。`child_count` 和 `descendant_count` 只计连接证据覆盖的节点。无法求值的 ID、深度和计数用 `null`。
- `session_tree.coverage` 使用 `complete`、`partial` 或 `unavailable`，`warnings` 沿用稳定原因码数组，新增 `session_tree_unresolved` 和 `session_tree_reindex_required` 表示关系及重扫覆盖。`self` 是自身，`descendants` 是已连后代的自身，`guardian` 是该子树中执行方未证实的已入账 Guardian 响应，`total` 折叠这三个互斥分项。同一响应归位后由执行节点记为自身。关系无法核实时，`descendants` 可为 `null`，已有的可验证分项及已知合计仍可核对。
- `guardian` 是可选的用量对象，在有可归入该子树的独立 Guardian 开销或已证用量缺口时出现。只有该分项缺口而无可计量调用时为 `null`。旧输出或覆盖完整且无此分项时可省略此键，客户端显示已有分项和服务端给出的 `total`。已计量但缺定价的调用仍有真实 token 和 `event_count`，不可证明的完整金额使用 `null`。已证零价用原有金额格式呈现。
- 既有 `SessionSummary` 和 `SessionInvocation` 的 `pricing` 继续提供。四个已知树用量块同样提供现有 `PricingReport` 形状的 `pricing`，含 `cost`、等值的 `api_equivalent`、可用的 `unpriced_models` 和 `reasons`。分项文本 `COST` 从该块 `pricing.api_equivalent` 按 `apiReportText` 取得。全部计价且范围完整用 `complete` 和 `amount`；有已知金额而范围不完整或有缺价调用时用 `partial` 和 `known_amount`；没有可信金额则用 `unavailable`。缺价调用保留 token 和其计价警告，无从证明整个用量块时可返回 `null`。
- 每个存在的用量块还提供 `event_count`、完整组件 `tokens`、`catalog_base_cost`、`provider_cost`、`known_catalog_base_cost`、`known_provider_cost` 和 `unpriced_components`。四个金额字段沿用各自的归因条件与 `null` 语义。`COST` 的输入是上面的 `PricingReport`，覆盖缺口通过独立的覆盖字段和原因呈现。
- `pricing.reasons` 是该块内调用计价事实的去重合集，按原因排序。未计价调用只有已知模型才进入 `pricing.unpriced_models`。保留 `model_unresolved` 等实际原因，补证后重新折叠，消除已解决的原因。没有已知金额时 `known_amount` 和 `amount` 都为 `null`，文本成本为 `Unavailable`。 [基线折叠](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/pricing_report.go#L161-L198) · [未解析模型的原因](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/catalog_pricing.go#L403-L406)
- 非 Codex 的新增字段省略。通用 envelope 的版本、错误和值类型沿用。命令读失败用既有错误和退出码，关系部分覆盖用已有 envelope `partial` 和 `warnings` 通道，调用计价警告保持在原有层级。树字段不扩展到 desktop wire、Widget 投影或搜索文档。根的范围决定 Work/Auxiliary 的入选条件，列表和搜索的选集未知数仍统计分页前自身分类未知的入选节点。会话统计、桌面根摘要与 Widget 覆盖按各自字段契约呈现。 [计数与分页契约](../requirements.md#计数与分页契约)

### 用量冲突的分页与空结果

同键矛盾发生事实在过滤计量行之前参与覆盖投影。每份事实在当前证据下只属于一个用量分项。已证执行者的缺口进入该节点 `SELF` 及祖先 `DESCENDANTS`；仅 Guardian 发起者已证的缺口进入该节点及相关祖先的 `GUARDIAN`。两者都进入包含它的 `TOTAL`。`data.usage` 的金额和告警只取选中节点的 `SELF`，树整体的缺口通过 `data.session_tree.warnings` 和顶层 `warnings`/`partial` 提示。文本显示 `PARTIAL: Conflicting response usage.`。 [供数规则](../architecture.md#从发生事实到输出覆盖)

调用页只分页计量调用，`data.pagination.invocations.total` 是已计量调用总数。空页省略 `invocations`，显示 `No normalized invocations on this page.`，同树的 envelope 覆盖保持。若 P 是唯一冲突响应的已证执行者，`SELF` 和 `TOTAL` 为 `null`，成本 `Unavailable`。`data.usage.tokens` 的既有整数键仍表示已计量子集，价格的完整和已知金额均为 `null`。确无后代且覆盖完整的分项是零。对子树中有缺口的分项，仅保留可计量数据与已知金额，文本用 `≈USD …` 标识部分金额。已计量但缺价的调用仍有实测 token，可核实的零额继续显示 `USD 0.00`。

`usage sessions` 在筛掉不可计量记录后沿用原有行条件与数组顺序。每行的自身金额和 JSON `warnings` 保持自身口径，文本 `STATUS` 合并该行的 `warnings` 和 `session_tree.warnings`。只有子节点冲突时，祖先行可以同时显示完整自身金额和树缺口状态。同选集的未计量事实导致缺口时，envelope 即使 `data: []` 也保留 `partial: true` 和 `warnings: ["session_tree_response_conflict"]`，文本显示 PARTIAL 及 `No measurable usage sessions.`。真正的空选集沿用现有空状态。

### 分项覆盖真值表

同一小夹具有 P 自身 100 input / USD 0.04、子 C 50 / USD 0.03、子 G 30 / 已证零额，以及独立根 F 60 / USD 0.05。额外的同键 100/120 冲突按下表的证据归属入覆盖。单元格为已计量 input 和格式化成本，`null` 是无可计量项的受影响块，`省略` 是没有份额也没有缺口的可选 Guardian 块。

| 场景与观察节点 | SELF | DESCENDANTS | GUARDIAN | TOTAL | 对应命令观察 |
| --- | --- | --- | --- | --- | --- |
| `bucket-parent` 的 P，P 是冲突的已证执行者 | 100 / ≈USD 0.04 | 80 / USD 0.03 | 省略 | 180 / ≈USD 0.07 | `bucket-parent-page` 的 `data.usage` 为部分，第一页 `total=1`、`shown=1`，envelope 带缺口；健康 C 的 USD 0.03 仍完整。 |
| `bucket-child` 的 P，C 是冲突的已证执行者 | 100 / USD 0.04 | 80 / ≈USD 0.03 | 省略 | 180 / ≈USD 0.07 | P 行 `COST USD 0.04` 与 `STATUS session_tree_response_conflict` 并存，JSON 树带缺口。`bucket-child-page` 的 `data.usage` 仍完整，第 2 页 `total=1`、`shown=0` 且 envelope 部分。 |
| `bucket-guardian` 的 P，仅证明 Guardian 发起者 P | 100 / USD 0.04 | 80 / USD 0.03 | `null` | 180 / ≈USD 0.07 | `conflict-mixed` 第 2 页为空，`data.usage` 仍为 USD 0.04，节点树和 envelope 保留缺口。 |
| `bucket-child` 中的独立根 F | 60 / USD 0.05 | 0 / USD 0.00 | 省略 | 60 / USD 0.05 | F 行 `STATUS none`，`bucket-independent-page` 的 `data.usage` 与 envelope 均完整。另一个根的缺口仍出现在 `usage sessions` 命令的 envelope。 |
| `bucket-linked` 中的 P，同一 Guardian 响应已证实由 C 执行且计价 | 100 / USD 0.04 | 200 / USD 0.05 | 省略 | 300 / USD 0.09 | 只增加一笔 120 input / USD 0.02 的已计量调用，清除同键缺口，C 自身 170 / USD 0.05，F 继续完整。 |

## 逐字符与 JSON 标本

从同一 **session tree** 页签选择下列场景。打开方式和终端尺寸见 [会话 TUI 标本](session-tui.md#逐字符标本)。每个命令场景在同页显示文本和 JSON 信封。树用量标本约束新增分组、顺序、标签、文案，并按基线字段形态渲染；完整命令的其它段落仍由原生渲染器提供。`usage-reference` 是一份无树字段的 rc.3 普通输出参考，用合成 Claude 行核对标题、整字段折行、`↳`、COST 和 STATUS。 [场景渲染](../../../../../prototype/src/SessionTreeCli.jsx) · [共用语料](../../../../../prototype/src/sessionTreeCli.js)

| 场景 | 查询参数 | 可核对的行为 |
| --- | --- | --- |
| rc.3 参考行 | `?surface=cli&sessionTree=usage-reference&treeSize=80x24` | Claude 行用带标签的原版字段，`COST USD 0.05`、`STATUS none`，缓存字段以 `↳ CACHE READ` 开始，JSON 没有 `session_tree`。 |
| `session show --tokens` | `?surface=cli&sessionTree=show&treeSize=80x24` | P 的自身、后代、Guardian、合计 input 分别为 100、95、30、225。`data.usage` 的 input 为 100，`data.invocations` 只有 P 的一次调用。Guardian 小计有一笔已证零价和一笔未知价。 |
| `usage sessions` | `?surface=cli&sessionTree=usage&treeSize=48x10` | 文本按 P、C、R、G、F 组树，JSON 仍为 5 项平面数组。C 自身 input 50、后代 15、独立小计 20、合计 85。去重账本合计 285 input、103 cached、42 output，根只有 P、F。 |
| 子记录归位 | `?surface=cli&sessionTree=usage-linked&treeSize=48x10` | P 发起的一笔 10 input 的审查归到 G。G 自身 input 由 30 变为 40。P 的后代和 Guardian 小计变为 105 和 20，合计保持 225。余下的分类器未证明执行模型，其 `model_unresolved` 随 Guardian 和 TOTAL 折叠，Guardian 成本不可用。 |
| 计价证据补全 | `?surface=cli&sessionTree=usage-priced&treeSize=48x10` | 为 C 的分类器补充已证模型和 `USD 0.02` 计价。P 合计仍是 225 input，已知金额由 `USD 0.09` 变为 `USD 0.11`，对应块的 `model_unresolved` 消失。全局共 7 笔响应。 |
| 父关系不可用 | `?surface=cli&sessionTree=usage-unlinked&treeSize=48x10` | F 在已验证根区，G 在 `UNLINKED SESSIONS · 1`。G 的自身为 `USD 0.00`，后代成本为 `Unavailable`。JSON 的根为 `null`，覆盖为 `partial`。 |
| 旧索引 | `?surface=cli&sessionTree=usage-reindex&treeSize=48x10` | 未连接组中有一个旧账本行，文本提示重扫。其既有 input 为 30，`role=unknown`、`coverage=unavailable`，树合计为空。 |
| 自身为空 | `?surface=cli&sessionTree=usage-no-self&treeSize=48x10` | P 只有后代的 95 input，F 只有独立 Guardian 的 10 input。两行的自身 token 为 0，JSON 的 `first_at`、`last_at` 为空字符串。 |
| 关系不全的 `session show --tokens` JSON | `?surface=cli&sessionTree=partial&treeSize=48x10` | G 的 `parent_session_id`、`root_session_id` 与 `descendants` 为 `null`，自身仍为 `"0.00"`，已知合计保留且覆盖标为 `partial`。 |
| 同键冲突和反序 | `?surface=cli&sessionTree=conflict-show&treeSize=80x24` 与 `conflict-reverse` | 已证执行者 P 仅有冲突的 100/120 input。`SELF` 和 `TOTAL` 为 `null`，`pricing.cost` 不可用，调用页 `total=0` 且无调用。覆盖完整的空后代仍为零，反序输出一致。 |
| 过滤后无用量行 | `?surface=cli&sessionTree=conflict-sessions&treeSize=48x10` | 数组为空仍有顶层部分覆盖和冲突原因，文本给出缺口及无可计量用量说明。 |
| 有已计量项但当前页为空 | `?surface=cli&sessionTree=conflict-mixed&treeSize=80x24` | `data.usage` 显示 P 的完整自身价格 `USD 0.04`，树合计保留 `≈USD 0.07`。Guardian 缺口独立可查，第 2 页 `total=1`、`shown=0`，节点树和顶层仍带缺口。 |
| 同一冲突夹具的归位与补价 | `?surface=cli&sessionTree=conflict-linked&treeSize=48x10` 与 `conflict-priced` | 补证后仅有 C 的一笔 120 input，P 的后代和合计随之更新。价格证据到达前，自身、后代及总量折叠 `model_unresolved`；补价后原因清除，成本为 `USD 0.02`，调用数和 token 不变。 |

`DESCENDANTS`、`GUARDIAN`、`TOTAL` 是行组标签，各组按现有带标签字段布局换行。主行保留自身用量的字段含义，即使自身没有调用仍可查看该子树的已证用量。

## 验证

将同一个语料送入 `session show --tokens`、`usage sessions`、原有聚合和 TUI 查看器，核对四个分项、准确金额、未知金额和每层计数。机械比对旧 JSON 字段、可选 Guardian 字段、数组/分页类型和命令级警告。检查叶子、仅后代或独立 Guardian 有账、半棵树、跨客户端同 ID、归位、计价补证及普通 fork 的输出。验证时用字符标本检查布局，再用命令输出对账确认真实计算。
