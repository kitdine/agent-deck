---
status: historical
retired: 2026-12-16
topic: codex-session-tree-attribution
subject: contract-closure
---

# 会话树稳定契约与手册评审

## Round 1 — 2026-12-10

Verdict: FAIL

Completion gate: FAILED

评分：首轮评审未给出数值评分。

独立 Claude Opus 5.5 high 冷评核对了基线 `c733ad30` 上的 CLI 设计、手册和 TUI 文案，三文件差异 SHA-256 为 `e786fdf1610807af5192742cd35ad4ee61541cbef72dbaf679ab0aab4ea36d5a`。命令示例、Guardian 归属、根与节点计数、项目与最近列表的排序、Widget 摘要、TUI 空态和旧版本兼容均已对照源码。两个用例固定搜索分页键；空态的相邻分支有测试，但现有测试未直接断言该句完整文案。

- **CSTA-CLOSURE-R1-F1 · P3 · open**。稳定设计将窗口内节点的入选条件写成整棵根的入选条件。若只有子会话在窗口内，根仍计入会话数，根自身的已知时长按窗口裁剪。
- **CSTA-CLOSURE-R1-F2 · P3 · open**。专题需求表把 `session search` 的分页元数据总数写在 `documents` 键下。已发布 v0.9.0 和当前生产使用 `data.pagination.search.total`。`documents` 是结果内容所在的字段。只需勘误需求表。

R1 参考既有 L0 检查，另查了差异空白及文档三方合并可能的冲突。实际合入当前 main 时仍须核对版本 48 与 #131 的版本 47 历史条目和更新日期。实际 Widget 系统验收留到 RC。

## Round 2 — 2026-12-10

评分：9/10（文档内容）

Verdict: PASS

Completion gate: VERIFIED

独立 Claude Opus 5.5 high 在 `c733ad30` 上复核四份文档，差异 SHA-256 为 `29ee5e1087aa2d546e0ca0afc668b03e5948d62f806e70ce27866aa3df16d377`。本轮按源码核对两个修订及其对既有表述的影响；其他命令、Guardian 归属、兼容、空态与排序条款沿用首轮已通过部分。

- **CSTA-CLOSURE-R1-F1 · closed**。时间窗按节点自身最后活动判断，匹配后代可选入已证根。项目和时长取根自身的元数据；根完全在窗前时，已知裁剪时长为零。
- **CSTA-CLOSURE-R1-F2 · closed**。需求表改为 `data.pagination.search.total`，与当前代码和已发布字段一致。`documents` 仍承载结果，`session_selection.selected_session_count` 仍是分页前匹配的唯一会话节点数。

复评时专题结构、差异与仓库空白检查通过。`check-docs.py` 当时因本评审记录首轮缺少门禁字段而退出 1。主控补全记录后，仓库文档、专题结构、空白和差异检查均以 0 退出，四份受评文档的差异摘要与送审值相同。CEv1 对本轮候选的三项准则均返回通过。版本 47 与 48 的相邻历史条目另在真实合并结果上核对。
