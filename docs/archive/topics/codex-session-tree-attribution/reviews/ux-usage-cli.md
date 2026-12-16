---
status: historical
retired: 2026-12-16
topic: codex-session-tree-attribution
subject: ux/usage-cli.md
---

# ux/usage-cli.md 评审记录

## Round 1 — 2026-12-08

### 📋 独立设计评审

📊 综合评分 7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

评审对象 blob `c4c112c59a690c0a42386a39b3be350cb6652c2a`，SHA-256 `6922011a6d7c2ae5574cf74c49cda938d7c0f62a896a99e2b17c23672aa396c5`。标本为 `sessionTreeCli.js` `69e50982994ea4be1f8e6f1cdb9ddf7f77157684`、`SessionTreeCli.jsx` `d066a85f5efe55fd386c8418ad439f89fdc8265d`、`Cli.jsx` `09dc5cd45c5de186ac75c3be5ea54dae8d84dcc2`。范围为框架和终版同批。

### 🔴 必须修复

- **UXC-R1-F1 · P2 · open**。第 16、23、25 行定义的几个状态没有标本，其中一处没有文案。
  - `usage sessions` 在关系不全或旧索引下的文本和 JSON 没有标本，现有 partial 标本只覆盖 `session show --tokens` 的 G。
  - "文本汇总提示未连接数量"没有给出英文文案，也没说未连接节点在文本树里放在哪。
  - `session_tree_reindex_required` 没有任何场景。
  - 只有后代或独立 Guardian 有账的补充行（零自身事件、空 `first_at`）没有标本。
  - 父 rollout 被归档或不可读是常见情况，实现者只能自行发明布局和文案。
  - 关闭条件：为这些状态补文案和标本，并在架构供数表里登记未连接数量的来源。

### 🟡 其他待修复事项

- **UXC-R1-F2 · P3 · open**。标本里部分金额与 OUTPUT 列粘连。`show@80x24` 输出 `GUARDIAN          30      8      6≈$0.00`，`usage@48x10` 输出 `36≈$0.09` 和 `11≈$0.05`。COST 列宽 6 放不下 `≈` 前缀，而第 18 行声明行模式可用于脚本和管道。加宽金额列或规定分隔。
- **UXC-R1-F3 · P3 · open**。第 15 行"同级按 first time 再按稳定 ID 排序"没有方向。标本里 C（10:04）排在 G（10:02）前面只是语料数组的顺序。写明升降序并让标本按规则排序。

### 🟢 已覆盖的行为

- 五个场景的数值与文档逐项一致：100/95/30/225；C 的 50/15/20/85；账本 285/103/42；归位后 G 30→40、P 后代 105、Guardian 20、合计 225；补价后 `provider_cost` 从 `null` 变为 `"0.11"`，共 7 笔。
- JSON 标本保留了基线 envelope 和 `SessionSummary` 的字段集；数组顺序与基线 `ORDER BY first_at DESC` 一致；`guardian` 键按第 26 行可省略。

### 📝 限制

没有构建 `preview.html`，也没有在浏览器里看等宽渲染。

### 证据绑定

独立评审者为 Claude Code Fable 5.2 high，请求 `v0100-tree-design-reconcile-03`。工作区 HEAD 为 `3f5530da178557eeaa29b5d0dc737b2efd21a294`，产品基线为 `e36484927f09d91987567da8dd989fb3c533852d`。`bash scripts/check-topic-docs.sh codex-session-tree-attribution` 和 `python3 scripts/check-docs.py` 均退出 0。 三个共享原型源文件按路径排序，以 `路径 空格 Git blob 换行` 求 SHA-256，标本指纹为 `8cfe3203e6cad7a98a2d8c9458a58f97fcc503e0a33c19af6bf0b2109af98862`；独立评审核对了 10 个场景与 4 种尺寸。 主控对该候选的 CEv1 查询返回 `missing_work_unit`。

## Round 2 — 2026-12-08

### 📋 独立复评

📊 综合评分 7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

独立审查由 Claude Code Fable 5.2 high 冷上下文完成，请求 `v0100-tree-four-docs-rereview-02`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `6d38978102f1d7d8dfc652b641dadd2da1d0bd11`，产品基线 `e36484927f09d91987567da8dd989fb3c533852d`。 标本清单指纹为 `dda2b2f3ce18fd87a3693e0780c754f3b555519e1ccf4e234542ea01a5bd9a1b`。

| 发现 | 状态 | 证据 |
| --- | --- | --- |
| UXC-R1-F1 · P2 | closed | 第 16–18、26 行补了三种状态的英文文案和位置；`usage-unlinked`、`usage-reindex`、`usage-no-self` 的文本与 JSON 和表格逐项一致；架构第 99 行登记了未连接数量来源。 |
| UXC-R1-F2 · P3 | closed | 第 20 行写明至少一格分隔；`show` 和 `usage` 标本现为 `6 ≈$0.00`、`36 ≈$0.09`，不再粘连。 |
| UXC-R1-F3 · P3 | closed | 第 15 行写明 `first_at` 倒序、空时间在后、同值按 `(client, session_id)` 升序；标本中 P 下 C（10:04）先于 G（10:02），`usage-no-self` 里 F 先于 P。 |
| UXC-R2-F1 · P2 | new | 见下。 |

**UXC-R2-F1：文本标本不是基线渲染的形态，文档又要求沿用基线，两者无法同时满足。**

- **版式。** 基线 `usage sessions` 每行是带标签的响应式字段：`CLIENT codex  SESSION <id>  FIRST (PST) …  INPUT 100 …  COST …  STATUS none`，窄屏整字段换到 `↳` 续行，标题是 `📚 USAGE SESSIONS`（`usage_family_text.go` L140–L192，`main_test.go` L1398 有断言）。标本是带表头的列表、`codex P` 合并单元格和 `FIRST/LAST (PST)` 合并行。
- **同一问题波及 `session show --tokens`。** 基线是 `TOKENS`、`INVOCATIONS` 两节的字段行（`session_show_text.go` L80–L90），标本是 `USAGE · P` 加表格。
- **文档自相矛盾。** 第 15、20 行写「复用原有会话列」「保留现有宽列、紧凑和续行规则」，第 48 行的 `DESC` 缩写和第 52 行「用字符标本检查布局」却以标本的固定列为准。原型 README 第 77 行声明 CLI 页是逐字符真实输出。
- **金额写法与稳定规范冲突。** 第 48 行规定无金额用 `—`，标本用 `$0.04`。基线经 `apiReportText` 输出 `USD 0.04`、`≈USD …`、`Unavailable`（`pricing_text.go` L14–L38），`cli-manual.md` 第 557–559 行明文写 `Unavailable`。
- **JSON 标本缺 `pricing`。** 基线 `Sessions` 对每行都写 `pricing`（`usage.go` L4369），文本 COST 取自它。四个新用量块只列了 catalog 和 provider 金额，没说文本小计行显示哪个金额。R1「保留了 SessionSummary 字段集」的判断在这一点上不成立。
- **关闭条件。** 二选一：按基线渲染形态重做文本标本；或写明标本只约束分组、顺序、标签和文案，字段版式与金额写法以基线为准。同时定下 `—` 与 `Unavailable` 的取舍及其对非 Codex 行的影响，并说明用量块是否带 `pricing`。

### 证据绑定

独立复评核对了冻结原件与基线，重新生成 14 个场景 × 4 个终端尺寸。56 个组合的行数和列宽均在范围内。专题结构与 Markdown 检查退出 0。此次未运行产品测试、浏览器渲染或历史样本复算。主控查询该文档精确状态的 CEv1 门禁，初始结果为 `missing_work_unit`。

## Round 3 — 2026-12-08

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

OpenCode 的冷上下文独立复评采用配置 `openai/gpt-6.2-sol max`，请求 `v0100-tree-three-rereview-03`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `c25f67c61406817ea10a1f31ea4da8a28576269d`，基线 `e36484927f09d91987567da8dd989fb3c533852d`。共享原型清单指纹 `5b8faa6347811e059faec0178debb6eaf6767ef1c6b3e0fab12970e42d10746f`。

### 发现和处置

- **UXC-R3-F1 · P3 · open。** 标本的定价折叠 固定输出 `pricing.reasons=[]`。`usage-linked` 的 Guardian 块有一笔 20 input 的缺价调用，`show` 和 `usage` 的 Guardian、TOTAL 也都含该调用，但均没有缺价原因。这与 CLI 合同第 30 行和[基线定价折叠](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/internal/usage/pricing_report.go#L161-L198)不符。关闭条件：在语料中指定可核验的缺价原因，并让它随调用进入相关块；补价后该原因消失。只有模型已知才要求 `unpriced_models`。
- **UXC-R2-F1 closed。** 对照 rc.3，`usage-reference@80x24` 和 Codex 窄屏标本恢复了标题、独立时区字段、带标签折行和 `↳ CACHE READ`；`show` 恢复 `TOKENS` / `INVOCATIONS` 字段行。非 Codex 沿用现有入口及旧价格回退。既有 JSON 行恢复 `pricing`；树块的 `cost` 与 `api_equivalent` 同值，已核对完整 `USD 0.04`、部分 `≈USD 0.09` 和 `Unavailable` 对应的十进制字符串与 `null`。
- **沿用关闭证据：** UXC-R1-F1、UXC-R1-F2、UXC-R1-F3。字段布局和金额类型的证据可复用；CLI 终版待新发现关闭。

### 证据与适用范围

专题文档检查退出 0。复评在 Node 中直接核对受影响的合成场景与基线源码。实际原生产品、历史副本与 L3 运行验收另有工作项。冻结需求和已通过的任务分解继续适用。主控的初次 CEv1 查询在该文档候选上返回 `missing_work_unit`。

## Round 4 — 2026-12-08

### 📋 独立复评

📊 综合评分 7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

OpenCode 冷上下文请求 `v0100-tree-coverage-rereview-04`，配置 `openai/gpt-6.2-sol max`。文档 blob `bcca30785df298300db988e1a6f425b3270c8902`，工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，产品基线 `e36484927f09d91987567da8dd989fb3c533852d`。共享原型清单 SHA-256 为 `d6bda313cefdf1ae3452aad60d633ba029019a2ff2625d629fe96601137d09ec`。

### 关闭项和新发现

**UXC-R3-F1 closed**。缺价原因随具体调用进入相应块及总量。缺价调用独占 Guardian 小计时金额是 `null`，未知模型不产生模型名称；补价后从约 USD 0.09 收敛到 USD 0.11，token 和响应数稳定。R1 与 R2 关闭项均保持有效。

- **UXC-R4-F1 · P2 · open**。原型 `slices` 把节点自身与后代的冲突布尔值合并后传给 DESCENDANTS。只在父自身有冲突时，空的后代被标为不可用，有完整计价子节点时其 USD 0.03 又被降为近似金额。应按各分项实际包含的发生事实传播缺口。验收应在同一棵树内区分父自身冲突、价格完整的子节点、仅发起方确认的 Guardian 缺口，验证各自分项和 TOTAL 的完整性。
- **UXC-R4-F2 · P3 · open**。子节点冲突已让祖先树覆盖不完整，但 `usage sessions` 文本行只读取自身的警告，仍可能显示 `STATUS none`。让行状态取相应树覆盖，同时保持自身金额和调用页的计量口径。用有父行、仅子冲突的文本和 JSON 对照验收。

### 证据与范围

专题结构与 Markdown 检查退出 0。独立复评在 Node 直接计算并对照未决、执行补证和价格补证场景的顺序与重复输入，未运行生产 CLI、原生宿主、持久化重放或 L3。独立抽查六组既有 TUI 输出等价，任务分工与验收责任不受本轮修订影响。主控查询精确文档状态，CEv1 返回 `missing_work_unit`。

## Round 5 — 2026-12-08

### 📋 独立复评

📊 综合评分 9/10

Verdict: PASS

Completion gate: VERIFIED

Antigravity 独立冷上下文复评使用 `gemini-4-neon-high`，请求 `v0100-tree-bucket-rereview-05`。文档 blob `b4a223ff1a2ac267edee996b9a7079055b754638`，工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，产品依据 `e36484927f09d91987567da8dd989fb3c533852d`。共享原型三源清单 SHA-256 为 `743db6e9d8bd11cc7a6fa4d2b1c6a62462d792c21132cfac2a1250103dc63efb`。

### 处置与证据

- **UXC-R4-F1 closed**。SELF、DESCENDANTS 和 GUARDIAN 分别计算缺口，仅向包含该份额的 TOTAL 汇总。P 自身有冲突时，完整后代仍显示 USD 0.03；只知 Guardian 发起方时，P 自身 USD 0.04 与后代 USD 0.03 保持完整，Guardian 为 null，树合计为约 USD 0.07。独立根 F 仍为完整 USD 0.05。确认同一笔 C 响应 120 input 并获得费率后，P 的合计为 300 input、USD 0.09，缺口消失，仅增加一笔可计量调用。
- **UXC-R4-F2 closed**。仅 C 的执行记录冲突时，P 文本行既显示完整自身 COST USD 0.04，也显示 STATUS session_tree_response_conflict。P 的自身 JSON 原因仍为空，树和空调用页的信封保留部分覆盖。旧金额、非 Codex 输出、缺价原因和分页的关闭证据保持适用。无新增发现。

复评直接核对 31 个合成场景。84 个 CLI 宽度组合无越界，40 个 TUI 情形保持此前认可的结果。专题文档及 Markdown 检查退出 0。已批准需求、TUI 和矩阵的工作范围继续适用。产品扫描、持久化重放、原生界面及完整运行验收各在其实施任务验证。
