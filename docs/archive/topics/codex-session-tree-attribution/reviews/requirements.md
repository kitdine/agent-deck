---
status: historical
retired: 2026-12-16
topic: codex-session-tree-attribution
subject: requirements.md
---

# Codex 会话树与用量归属需求评审

## Round 1 — 2026-12-08

### 📋 评审报告

📊 综合评分 7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

评审对象为 `requirements.md`。工作区 HEAD 为 `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob 为 `9ad5f8760fdbfdd240e6271c6f765a9f4e323f9d`，SHA-256 为 `2ac26d68c2ee304d21e8411d9c96bf7a3ceee3eb4169fa724f08fbe7db3de435`。独立评审由 Claude Code Fable 5.2 high 在冷上下文完成，任务为 `v0100-tree-boundary-review-01`。产品依据为 `e36484927f09d91987567da8dd989fb3c533852d`。主控以 `git rev-list --left-right --count HEAD...e3648492` 观察到 0 和 16，起草 HEAD 是产品基线的祖先。UX、架构和任务矩阵仅用于理解上下文。

### 🔴 必须修复

- **REQ-R1-F1 · P2 · open**。第 29、31、39 行同时要求按根计会话数及保留现有分页。带子代理的列表或搜索结果可能有多个可返回行。若分页总数采用根数，客户端将得到相互矛盾的总数和续页信号。应点明哪些字段数结果行，哪些指标及每会话平均按根计算，说明列表和搜索是否保留帮手行。用同一根的多条结果验收分页及根数。依据为现行 CLI 规范的分页、选择计数和桌面投影条款，以及 `cmd/agentdeck/session_origin_acceptance_test.go` 的分页断言。
- **REQ-R1-F2 · P2 · open**。第 19、47 行提到新表示和 Guardian 原始响应，没有规定父侧响应与子线程用量同时出现、或仅有父侧响应时的账本结果。若将父侧响应作为额外请求，合计会重复，也可能错记为父线程自身支出。要写明何种顶层记录可以确定生成者，父侧记录能佐证什么，只有父侧证据时如何报告覆盖缺口。响应相邻、模型、父 ID 或父 turn 均不能证明具体子线程归属。对应验收必须能分别核对已归属金额和缺口。

### 🟡 其他待修复事项

- **REQ-R1-F3 · P3 · open**。第 42 行把改写稳定规范和 Git 交付并列为产品非目标。收尾需要同步被会话统计、Guardian 范围和新用量记录扩展的规范。说明产品边界、收尾文档责任和当前 Git 授权各自适用的阶段。
- **REQ-R1-F4 · P3 · open**。第 8、12 行使用了不完整的规划 ID 和偏移的代码锚点。规划记录是 `ad-v0100-iteration`。基线的 `extractCodex` 从第 1800 行开始，检查 `payload.id` 后回退到 `payload.session_id`。将引用定位到该代码。

### 🟢 已覆盖的行为

文档定义了自身与全部后代用量、全局按请求去重、普通 fork 独立、继承历史排除，以及旧格式回退。19 个跨轮次配对的历史复核基准为 input 7,049,168、cached input 2,099,080、output 28,941。已要求重扫幂等和隔离副本对账，保留原有 schema，并将 Memories 留作设计输入。

### 📝 证据与结论

评审核对了当前需求与源码的对应关系、前提、场景覆盖、决策完整性、一致性、跨表面计数、隐含假设及实际约束。评审前后文档指纹一致。`bash scripts/check-topic-docs.sh codex-session-tree-attribution` 退出 0。历史样本数来自已有调查，本轮未重测。评审读取了现行规范、基线的 `internal/session/session.go`、`internal/usage/usage.go` 及来源记录。父侧原始响应的上游版本细节仍需在实现验证中绑定。CEv1 对该文档 HEAD 加 blob 的查询返回 `missing_work_unit`，没有可复用的通过证据。

四项发现均留在本需求的修复轮次。架构里关于旧段归属不明时的历史用量保留，由 `ad-codex-session-tree-attribution-doc-arch-design` 的评审核对。

## Round 2 — 2026-12-08

### 📋 需求独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

独立评审由 Claude Code Fable 5.2 high 冷上下文执行，请求 `v0100-tree-req-rereview-02`。工作区 HEAD 为 `3f5530da178557eeaa29b5d0dc737b2efd21a294`，需求 blob 为 `0fb153efe14aecc39a434166daeecac17b722ee1`，SHA-256 为 `b05755795cd887ef26697182cb67f4b6a88cc596e3feaed9ecac3db0d3947799`。产品依据为 `e36484927f09d91987567da8dd989fb3c533852d`。

### 🟢 上轮处置

- **REQ-R1-F1 closed**。列表与搜索分清会话行、文档及根统计单位，并用同根多行说明续页。
- **REQ-R1-F2 closed**。区分子线程自有请求和父侧佐证，保留已能独立归属的用量。不同上游来源的父侧独有记录另见本轮 F1。
- **REQ-R1-F3 closed**。明确产品非目标、规范收尾责任和 Git 交付授权。
- **REQ-R1-F4 closed**。`ad-v0100-iteration` 和 `extractCodex` 锚点已定位到实际来源。

### 🔴 必须修复

- **REQ-R2-F1 · P2 · open**。第 25、65 行把仅有父侧记录等同于一笔无法归属的请求。上游不仅记录带子线程的审查，还把后台压缩和分类请求的逐响应精确用量写入请求方 rollout。分类器本来就可能没有子线程或子 rollout，这些记录也不进入请求方累计 token。现稿会从全局已知用量中漏掉它们。关闭条件为区分已知发起方与可证执行子线程，对同一响应只入账一次，说明父侧独有时的所有权、真实 token 与计价政策，以及以后出现子侧记录如何收敛。隔离数据按类别对账，明确金额无法证明时的展示。[上游 PR 65312](https://github.com/openai/codex/pull/65312)
- **REQ-R2-F2 · P2 · open**。第 56、63 行未指明桌面各字段统计的对象。产品基线对桌面会话总数和最近集合按索引会话行断言一致。修复须逐项注明 `counts.sessions`、项目及其余项目的 sessions、`recent[]`、两种覆盖/选择 unknown 计数和 App Group `session_scope_summary` 的单位，保持平均值和根统计可核对，并更新与当前兼容契约的对照和样例。

### 🟡 其他待修复事项

- **REQ-R2-F3 · P3 · open**。第 25 行链接落在 token 分量结构。应指向上游固定提交的 `TokenUsageRecord`，含 `thread_id` 和 `response_id` 字段。[协议原件](https://github.com/openai/codex/blob/4a7cc49a2350e06aed1fcda8125a043bc18ed36b/codex-rs/protocol/src/protocol.rs#L2648-L2661)

### 📝 证据与结论

评审者核对了上游 PR 和协议源码，并在候选上运行 `bash scripts/check-topic-docs.sh codex-session-tree-attribution`，退出 0。基线 `cmd/agentdeck/session_origin_acceptance_test.go` 的对应断言涉及桌面会话数、最近会话和未知分类计数。主控读回了上游 PR 关于独立记录、请求方 turn、响应、模型和排除累计用量的说明。CEv1 对该文档指纹返回 `missing_work_unit`。此前已核实的继承排除、普通 fork 独立、重扫幂等及 schema 边界继续有效。本轮未重测历史样本，UX、架构和矩阵需在其自身评审中核对新口径。

## Round 3 — 2026-12-08

### 📋 独立设计评审

📊 综合评分 9/10

Verdict: PASS

Completion gate: VERIFIED

评审对象 blob `20bfeb17fa35cda0f36845299b68e4d1ba6104a4`，SHA-256 `b8136fb8a764934e3fc101a03c793d68abdc67c6caf10b3ef110ef024fba7c45`。范围限于 R2 三项发现的关闭及其改动的影响；R1 四项沿用 R2 的关闭结论，未重审。

### 🟢 上轮处置

- **REQ-R2-F1 closed**。
  - 第 29、30、37–39 行区分了发起方已证和执行方已证，并写明父侧独有响应在发起树独立小计和全局各计一次。
  - 匹配到子记录后转归子节点自身，发起节点自身、真实节点集合和根数不变。
  - 同一计价口径下归位不改变总 token、金额和请求数；补全计价证据是对同一笔响应的重评；金额无证据时保留实测 token 和未知状态。
  - 第 96、97 行给出按类别对账和双向到达顺序的验收。
  - 上游事实已核对：PR 65312 已于 2026-12-02 合并，`RawResponseCompletedEvent` 带 `response_id`、可选 `guardian{parent_turn_id, model, incomplete_error}` 和 `token_usage`，没有执行线程 ID；PR 说明写明这些记录不进入线程累计、不进入 fork 历史。
- **REQ-R2-F2 closed**。
  - 第 67–79 行逐项规定了 `counts.sessions`、`projects[]` 与 `projects_more`、`recent[]`、`origin_coverage.unknown_count` 和 App Group 条目的单位。
  - 这些字段及覆盖约束可在基线定位，根计数为本题明确的行为变化。涉及的基线有：`session_scope.go` L473–510 的视图生成、`WidgetSessionScopeBatch.swift` 的 `unknownCount` 规则（未知数不得超过会话数，覆盖不完整时为显式 `null`）、验收测试 L195–232 的等式。
  - 第 84–94 行的验收值逐项复算成立：四节点的 CLI 4 行、5 文档、未知 2；桌面根 2、未知根 1、时长 900000 ms、最近 `[U,P]`；平均 150 token 和 $0.30；14 根 13 项目的 `projects_more={1,2}`。
- **REQ-R2-F3 closed**。第 25 行链接指向固定提交的 L2648–L2661，正是含 `thread_id` 和 `response_id` 的 `TokenUsageRecord`。PR 的 files 链接属于已合并 PR，且固定提交在其合并提交之后（领先 202、落后 0）。

### 🟢 已核对的影响

- 第 63 行只让已归属执行事件触达根。因此一个只含独立 Guardian 小计的分组或窗口，会出现会话数 0 而用量非零。基线 `usage.go` L4174 在会话数为 0 时不输出平均值，所以"沿用已有语义"有着落。
- 第 53 行的规范同步范围覆盖了桌面根数和 Guardian 范围两处对现行 `cli-design.md` 的改动。

### 📝 限制

没有重测历史样本数（339、19、2、6、42 和 68,316、2、73,020）。上游分类器"可以没有子 rollout"依据的是 PR 说明和文件清单，没有逐文件读 diff。

### 证据绑定

独立评审者为 Claude Code Fable 5.2 high，请求 `v0100-tree-design-reconcile-03`。工作区 HEAD 为 `3f5530da178557eeaa29b5d0dc737b2efd21a294`，产品基线为 `e36484927f09d91987567da8dd989fb3c533852d`。`bash scripts/check-topic-docs.sh codex-session-tree-attribution` 和 `python3 scripts/check-docs.py` 均退出 0。 主控登记该候选的文档边界、验收可观察性和结构检查证据后，CEv1 门禁为 3/3，缺失、失效及未决项均为空。2026-12-06 的会话树来源决定已登记在 `ad-bug-codex-subagent-rollout-attribution`，Guardian 的工作或辅助范围跟随根。
