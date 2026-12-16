---
status: historical
retired: 2026-12-16
topic: antigravity-t3-acp-source
subject: tasks.md
---

# tasks.md 评审记录

## Round 1 — 2026-12-09

### 📋 独立评审

📊 综合评分 6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-agy-acp-design-review-01`。Antigravity 在独立冷上下文只读评审，实际模型 Gemini 4 Neon，thought level 为 high，作者为 Claude Code。工作区 HEAD `72bf95eaf228271392bf61d181b409753831aeee`，即产品代码基线。 送审文档 blob `87fa7bb403973c4cb83e4aa617f82524ce33eda6`。受需求与架构阻塞，本文另有五项 P2、三项 P3。

文档矩阵通过结构检查。四项任务「任务 1，然后任务 2 与任务 3 并行，最后任务 4」的拓扑与文件划分整体成立，真实副本对账已限定在隔离副本与隔离主目录。

### 🔴 待修复发现

- **AAS-TASKS-R1-F1 · P2 · open**。`tasks.md:43`、`46`、`58`、`63`。需求 4 要求扫描后标记内容不出现在任何库和输出里。任务 1 结束时没有调用方，无法运行扫描；任务 2 与任务 4 都没有承接。关闭条件：把扫描级的标记防泄露验证归入任务 2 或任务 4 并写进用例列表。
- **AAS-TASKS-R1-F2 · P2 · open**。`tasks.md:77`、`79`、`85`。任务 3 的范围漏了 `DesktopSourceChangeMonitor.receive`，用例没有断言 ACP 各类事件下直接额度重检的调用次数为 0。高频追加合并属于 `DesktopRefreshCoordinator`，而完成条件只筛选 `DesktopRefreshSchedulerTests`。关闭条件：补入 `receive` 及其断言，并让合并用例与筛选目标一致。
- **AAS-TASKS-R1-F3 · P2 · open**。`tasks.md:108-117`。真实副本对账只在第 7 步约束评审记录不写正文，第 3 至 6 步没有禁止执行时读取或打印正文、原始行、标题、工作区路径和实例目录名。关闭条件：统计脚本只提取结构化数值与模型名并只输出汇总；第 3、5 步只跑聚合查询，不跑会话列表、搜索与详情；差额解释只基于聚合计数。
- **AAS-TASKS-R1-F4 · P2 · open**。`tasks.md:58-71`。任务 2 承担隐私边界却只标 L2，完成条件没有 `scripts/check-privacy.sh`；`:62` 保留了「用例通过则不做隔离改动」的退路，而基线已确定会翻转；用例缺少跨根摘要观测隔离、不可读或超上限时禁止误删等断言。关闭条件：升为 L3 并加入隐私检查；删去退路；随架构修订同步文件范围与用例。
- **AAS-TASKS-R1-F5 · P2 · open**。`tasks.md:95`。发布说明条目只随交接提交，没有持久载体，冷上下文评审无法核对，也没写分组与语言。关闭条件：指定持久载体，例如本文件的专节，并写明对照需求第 17 项六点与发布说明规范的验收步骤。
- **AAS-TASKS-R1-F6 · P3 · open**。`tasks.md:38`、`85`。任务 3 依赖的 Swift 隔离辅助函数引用自另一个活动专题的任务文件，该专题归档后链接失效。关闭条件：内联该函数或引用稳定脚本。
- **AAS-TASKS-R1-F7 · P3 · open**。`tasks.md:60`。`internal/ingest/antigravity_generations.go` 不含根列表硬编码，预期只需补回归测试。关闭条件：注明这一点。
- **AAS-TASKS-R1-F8 · P3 · open**。`tasks.md:31`、`45`。任务 2 与任务 3 都依赖任务 1 的枚举输出。关闭条件：在任务 1 写明枚举方法返回有序根列表、不可读记录与截断标记，作为共享契约。

### 证据与未审范围

`scripts/check-topic-docs.sh antigravity-t3-acp-source` 与 `scripts/check-docs.py` 均退出 0。只读核对了文档工作流、评审记录规范、验证层级矩阵与任务引用的测试入口。未执行任务里的任何测试命令或对账步骤。

### 下一步指令

修复：antigravity-t3-acp-source / requirements.md, architecture.md, tasks.md

## Round 2 — 2026-12-09

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-agy-acp-design-rereview-02`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 high。初稿作者是 Claude Code 的 Claude Fable 5.2，本轮修订作者是 Claude Code 的 Claude Opus 5.5。工作树 HEAD `72bf95eaf228271392bf61d181b409753831aeee`，送审文档 blob `5be55975f2349b77db4056e5aa189d5145de1404`。

### 上一轮发现的处置

- **AAS-TASKS-R1-F1 · P2 · closed**。`tasks.md:75`、`87` 与 `128` 承接了扫描级标记防泄露验证。
- **AAS-TASKS-R1-F2 · P2 · closed**。`tasks.md:104`、`109-111`、`118` 补入 `receive` 与单事件判定、ACP 各事件下额度请求为零的断言，并按名字运行两条现有的合并用例，用例名在 `apps/macos/AgentDeckTests/DesktopRefreshCoordinatorTests.swift:866`、`1086` 逐字存在。
- **AAS-TASKS-R1-F3 · P2 · closed**。`tasks.md:146-160` 新增三条执行守卫，对账只用聚合查询。
- **AAS-TASKS-R1-F4 · P2 · closed**。`tasks.md:80-97` 把任务 2 升为 L3 并加入隐私检查，删去退路，补齐先失败用例与变异。
- **AAS-TASKS-R1-F5 · P2 · closed**。`tasks.md:125`、`131`、`162-181` 设立「发布说明条目」专节，写明语言、分组与核对步骤。
- **AAS-TASKS-R1-F6 · P3 · closed**。`tasks.md:39-52` 内联了 `agentdeck_slice_swift()`。
- **AAS-TASKS-R1-F7 · P3 · closed**。`tasks.md:78` 注明 `internal/ingest/antigravity_generations.go` 没有根列表，只补回归用例。
- **AAS-TASKS-R1-F8 · P3 · closed**。`tasks.md:31`、`60` 在任务 1 明确了共享的枚举契约。

四项任务的文件范围覆盖各自要求改动的文件。任务 1 先行，任务 2 与任务 3 文件不重叠可并行，任务 4 依赖前三项通过评审。任务 2 的 13 项变异中，除第 10 项外都有对应断言。

### 🔴 新发现

- **AAS-TASKS-R2-F1 · P2 · open**。位置：`tasks.md:88`。任务 2 要求断言不可读的根在 `doctor` 里显示为 `antigravity-acp`。`doctor` 清空路径，不输出这个名字（`internal/doctor/doctor.go:614-624`、`internal/doctor/rollout_test.go:42-50`），该断言无法通过。关闭条件：改为分别断言扫描警告与 `SourceIssues` 显示末级名字和原因码，`doctor` 输出检查名、资源、原因码与计数且不含实例目录名。
- **AAS-TASKS-R2-F2 · P2 · open**。位置：`tasks.md:81-90`。第 10 项变异「`logsAbsent` 在有问题时为真」在用例列表里没有对应断言。`logsAbsent` 只作用于 `validateSummaryReplacement`（`internal/ingest/antigravity.go:221`、`305-316`、`643-646`），现有用例没有 ACP 根及根问题的场景。另外配合 AAS-ARCH-R2-F2，`89` 的有界重试用例应补入「保留记录从被稳定根问题挡住切换为日志尚在但缺摘要时，不再命中已知失败，恢复重试」的断言。关闭条件：补齐这两项断言，使 13 项变异都有明确的击杀用例。
- **AAS-TASKS-R2-F3 · P3 · open**。位置：`tasks.md:167`、`175`。只提到 `v0.9.0-rc.4` 的已知局限条目。评审核对 `git tag -l -n200 v0.9.0`，基线提交上的标签 `v0.9.0` 带有相同的条目。关闭条件：在这两处同时标明 `v0.9.0`。

### 证据与未审范围

只读通读任务矩阵全文与 Round 1 记录，核对了 `.agent-instructions/project-rules.md:65-112`、`379-405` 及上文引用的源码与测试。三项文档检查均退出 0。没有执行任务中的任何测试、变异或真实副本对账。

## Round 3 — 2026-12-09

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-agy-acp-design-rereview-03`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 high。本轮修订作者是 Claude Code 的 Claude Opus 5.5。工作树 HEAD `72bf95eaf228271392bf61d181b409753831aeee`，即已发布的 v0.9.0 的标签提交，送审文档 blob `a8629ca1a4dbab62ec439fbf919d84be6bb0fa25`。

### 上一轮发现的处置

- **AAS-TASKS-R2-F1 · P2 · closed**。`tasks.md:94` 与 `151` 按三种渲染面分别断言，对照源码这些断言都可以通过。
- **AAS-TASKS-R2-F2 · P2 · open**，部分修复。
  - 已补齐：`tasks.md:85-86` 的两条误删用例、`92` 的根顺序用例、`95` 的身份切换用例，夹具与断言清晰可执行。14 项变异中第 1 至 9 项和第 11 至 14 项都能被对应用例独立击杀。
  - 仍未关闭：第 10 项变异「`logsAbsent` 在有问题时为真」，位置 `tasks.md:88`、`109`。`validateSummaryReplacement`（`internal/ingest/antigravity.go:305-316`）依次检查 `logsAbsent`（`306`）、文件校验（`309`）、`antigravityLogsGone`（`312`）。架构要求 `antigravityLogsGone` 在重新枚举有问题或截断时返回假。`tasks.md:88` 写的两个夹具，即某个 ACP 实例无权限与根数超上限，都属于枚举问题。施加变异后 `306` 被绕过，但 `312` 仍因枚举问题返回假，用例继续通过，变异存活。
  - 关闭条件：在 `tasks.md:88` 补一例「某个 ACP 根的摘要库不可读、而枚举本身完整无截断」的场景。这时 `312` 返回真、`309` 返回空，`306` 成为唯一守卫，变异可被稳定击杀。
- **AAS-TASKS-R2-F3 · P3 · closed**。`tasks.md:9`、`190`、`198` 同时标明 v0.9.0 与 v0.9.0-rc.4，两个标签的已知局限条目都已核对。

### 新发现

无。收敛架构的 AAS-ARCH-R3-F1 时，可在 `tasks.md:86` 顺带断言该竞态下保留记录的身份为 `unreadable`。

### 证据与未审范围

逐行核对了 `tasks.md:9`、`81-114`、`130-131`、`151-152`、`190`、`198` 与上文引用的源码行。三项文档检查均退出 0。没有运行任何测试、变异或真实副本对账。

## Round 4 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.5/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-agy-acp-design-review-r4`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 medium。本轮修订作者是 Claude Code 的 Claude Opus 5.5。工作树 HEAD `72bf95eaf228271392bf61d181b409753831aeee`，送审文档 blob `118be89546ea8629c0d774abb555bb98e6cd4e6a`。

### 上一轮发现的处置

- **AAS-TASKS-R2-F2 · P2 · closed**。`tasks.md:88-91`、`112` 在摘要改写的第一种状态补了「某个 ACP 根的摘要库无读权限、其 `brain/` 可读、枚举完整无截断」夹具。对照 `internal/ingest/antigravity.go:305-316`，该场景下文件校验（`309`）通过，`antigravityLogsGone`（`312`）返回真，只有 `logsAbsent`（`306`）拦下改写，第 10 项变异可被稳定击杀。

### 变异表推演

逐项推演了 `tasks.md:101-119` 的全部 17 项变异。每一项都有对应用例击杀，且没有被其他守卫遮蔽而存活的情况。本轮新增的三项：

- 第 15 项「`unreadable:held` 不要求已有根级记录」：`tasks.md:86` 的竞态里只缺第一前提，去掉它会产出 `unreadable:held` 且 `NeedsRetry` 为假。
- 第 16 项「推迟改写的哨兵错误不标 `Remembered`」：`tasks.md:90` 的实例无权限轮中该会话的扫描错误会要求重试。
- 第 17 项「推迟改写的缓存条目标为不需重试」：问题消除后代次不变，`Known` 短路，下一轮无法复核并改写，违背 `tasks.md:88`、`90`。

### 新发现

无。

### 证据与未审范围

核对了全文、任务拓扑、文件边界、验证分级以及与需求和架构的一致性。隐私范围按用户 2026-12-09 的决定判断：实例目录名的约束只适用于从目录结构派生的数据，会话正文原样存储。没有运行任何测试或变异。证据门禁针对三份文档的内容状态 `e46c9450e9766dbcd528e344b19ed94b90a66b4592e440ad9d8d14108374edb1`。
