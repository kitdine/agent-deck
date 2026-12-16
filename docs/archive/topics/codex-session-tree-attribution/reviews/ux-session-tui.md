---
status: historical
retired: 2026-12-16
topic: codex-session-tree-attribution
subject: ux/session-tui.md
---

# ux/session-tui.md 评审记录

## Round 1 — 2026-12-08

### 📋 独立设计评审

📊 综合评分 7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

评审对象 blob `e21fb2f2057824a62283081b2de1c39fd67dd06a`，SHA-256 `8092b3ab167de9f62270ca1c9fc828896782222b34aeac0a6edce29632d3a0be`。标本身份同上。范围为框架和终版同批。

### 🔴 必须修复

- **TUI-R1-F1 · P2 · open**。标本用单字符 ID，证明不了真实宽度下的层级和角色。
  - 基线 `sessionBrowserLayoutFor` 的 SESSION 列在 80 列时宽 18、118 列时宽 34，而 Codex 线程 ID 是 36 字符。
  - 标本把缩进、分支符、ID、角色依次拼接后从尾部截断。换成真实 ID，最先被裁掉的是角色，与第 26 行"优先保住选择符、分支状态与角色"相反。
  - 第 52 行要求的 CJK 标题也没有样例。
  - 关闭条件：用真实长度 ID 重做 80 和 120 列标本，确定角色与 ID 的排布和裁剪顺序，并补一个 CJK 样例。

### 🟡 其他待修复事项

- **TUI-R1-F2 · P3 · open**。三处新定义的状态或规则没有标本：第 22 行浏览器列表的 `PARTIAL` 提示行、第 26 行的 `depth N`、范围摘要里未知根非零。`48×10` 的叶节点帧已用 9 行，再加提示行刚好满，需要标本证明选中项仍在屏内。

### 🟢 已覆盖的行为

七个场景的标本与表格一致：根列表 2 根、多层展开、窄窗叶节点、R 的父 C 和根 P、根用量四行与金额三态、关系不全时的 `—` 和 `≈$0.00`、`40×8` 的尺寸提示。键位表、终端约束和供数字段在架构供数表中都有对应行。

### 📝 限制

没有核对基线浏览器是否已占用 Left/Right 键，这一点留给复评。

### 证据绑定

独立评审者为 Claude Code Fable 5.2 high，请求 `v0100-tree-design-reconcile-03`。工作区 HEAD 为 `3f5530da178557eeaa29b5d0dc737b2efd21a294`，产品基线为 `e36484927f09d91987567da8dd989fb3c533852d`。`bash scripts/check-topic-docs.sh codex-session-tree-attribution` 和 `python3 scripts/check-docs.py` 均退出 0。 三个共享原型源文件按路径排序，以 `路径 空格 Git blob 换行` 求 SHA-256，标本指纹为 `8cfe3203e6cad7a98a2d8c9458a58f97fcc503e0a33c19af6bf0b2109af98862`；独立评审核对了 10 个场景与 4 种尺寸。 主控对该候选的 CEv1 查询返回 `missing_work_unit`。

## Round 2 — 2026-12-08

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

独立审查由 Claude Code Fable 5.2 high 冷上下文完成，请求 `v0100-tree-four-docs-rereview-02`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `ce8c20d52aceb4724d7e18c8e8d327eb99231b98`，产品基线 `e36484927f09d91987567da8dd989fb3c533852d`。 标本清单指纹为 `dda2b2f3ce18fd87a3693e0780c754f3b555519e1ccf4e234542ea01a5bd9a1b`。

| 发现 | 状态 | 证据 |
| --- | --- | --- |
| TUI-R1-F1 · P2 | closed | 标本改用 36 字符 ID。80 列为 `[-] 20000… Spawn`、`d4 [+] 8… Guardian`（正好 18 列），120 列为 `depth 4 [+] 80000000-000… Guardian`；始终从 ID 尾部裁剪，角色完整。预览行有 CJK 标题，48 列按显示宽度裁到 48。 |
| TUI-R1-F2 · P3 | closed | `browser-partial` 三种尺寸都有 PARTIAL 行、`depth N` 和 `3 sessions · 1 unknown`；`48x10` 正好 10 行，选中行、`[+]`、角色和 `row 5/8` 都在屏内。 |
| R1 留给复评的键位核对 | 已核对 | 基线浏览态 `apply`（`session_browser.go` L107–L154）没有 left/right 分支，可以留给树。列宽 18 和 34、80 列以下两行也与基线 L577–L590 相符。 |
| TUI-R2-F1 · P3 | new | 见下。 |

**TUI-R2-F1：PARTIAL 提示有两处没定。**

- **与既有提示行并存。** 基线浏览器已有一行 `PARTIAL: classification coverage incomplete (…)`，并为它多占一行（`session_browser.go` L164–L167、L503–L527）。来源不可读时，分类缺口和角色缺证会同时出现。第 22、30 行没写两条提示是合并还是各占一行；各占一行时 `48×10` 需要 11 行，超出 1 行。
- **旧索引没有重扫指引。** CLI 对同一原因给 `Session tree index needs a rescan.` 和 `Run: agentdeck session scan`，TUI 只用泛化的 `Some session links are unavailable.`。架构第 79 行规定此时已证根可以是 0，但 TUI 没写这个空列表用哪条文案；基线在 Work 范围会显示 `Press s to choose All.`，对这种情况是误导。
- **关闭条件。** 写明两条提示的并存规则和 `48×10` 的行预算，补旧索引的文案与零根状态。

依赖：第 22 行的 `—` 与基线查看器的 `Unavailable` 是否一致，跟随 UXC-R2-F1 的取舍。

### 证据绑定

独立复评核对了冻结原件与基线，重新生成 14 个场景 × 4 个终端尺寸。56 个组合的行数和列宽均在范围内。专题结构与 Markdown 检查退出 0。此次未运行产品测试、浏览器渲染或历史样本复算。主控查询该文档精确状态的 CEv1 门禁，初始结果为 `missing_work_unit`。

## Round 3 — 2026-12-08

### 📋 独立复评

📊 综合评分 9/10

Verdict: PASS

Completion gate: VERIFIED

OpenCode 的冷上下文独立复评采用配置 `openai/gpt-6.2-sol max`，请求 `v0100-tree-three-rereview-03`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `3c6185af4852a7336a3b4bd0e907f15617bbd2c3`，基线 `e36484927f09d91987567da8dd989fb3c533852d`。共享原型清单指纹 `5b8faa6347811e059faec0178debb6eaf6767ef1c6b3e0fab12970e42d10746f`。

### 发现和处置

- **TUI-R2-F1 closed。** `browser-combined@48x10` 恰好 10 行、最宽 48 列，只有一条合并提示，仍显示选中的 `[+]` Guardian、`row 5/8` 和帮助。`browser-reindex` 与 `browser-scope-empty` 均为 5 行，分别显示重扫指令和 `Press s to choose All.`；范围与退出键都在。
- **无新发现。** TUI-R1-F1、TUI-R1-F2 及键位核对沿用 R2。新小计金额和 CLI 约定一致。当前 TUI 终版复评可复用；若后续修订改变该表面的提示、供数或标本，只复评受影响部分。

### 证据与适用范围

专题文档检查退出 0。复评在 Node 中直接核对受影响的合成场景与基线源码。实际原生产品、历史副本与 L3 运行验收另有工作项。冻结需求和已通过的任务分解继续适用。主控的初次 CEv1 查询在该文档候选上返回 `missing_work_unit`。
