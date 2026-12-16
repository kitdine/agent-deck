---
status: historical
retired: 2026-12-16
topic: antigravity-t3-acp-source
subject: acp-source-discovery
---

# acp-source-discovery 评审记录

## Round 1 — 2026-12-09

### 📋 独立代码评审

📊 综合评分 7/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-acp-source-discovery-review-r1`。Claude Code 在全新冷上下文评审，实际模型 Claude Sonnet 5.5；派发时指定 effort 为 xhigh，评审自报约为 medium。实现作者是 Claude Code 的 Claude Opus 5.5。评审与作者同属一个 harness：Antigravity 的周额度当时约剩 24%，按项目规则由不同模型的全新冷会话承担独立评审。工作树 HEAD `b86b150d`，候选十个文件尚未提交：`internal/ingest/antigravity.go` blob 前缀 `d64ed2fa`、`ingest.go` `a9d284fa`、`source_failure.go` `2d090a09`、`antigravitytest/fixture.go` `e2a00f33`，以及 `internal/ingest`、`scanruntime`、`usage`、`session`、`doctor`、`backup` 各自的 `antigravity_acp_test.go`，前缀依次为 `0f89eee0`、`92175890`、`ea9e64de`、`f2a6e854`、`64b908cb`、`cf34d184`。评审开始与结束时 blob 相同，变异在临时副本里执行。产品代码符合架构第 3 至 7 节与第 11 节，任务清单的 17 项变异全部被击杀，隐私实测没有泄漏；因两项 P2 与六项 P3 未关闭而判 FAIL。

### 🟡 待修复发现

- **ASD-R1-F1 · P2 · open**。位置：`internal/ingest/antigravity.go:1393`。`antigravityLogsAbsent` 里「不是不存在的错误即未知」没有用例，把错误当作不存在的变异存活。关闭条件：新增用例，枚举完整、ACP 根的 `brain/` 无权限、会话已知而摘要行已删，断言 `PlanHidden` 不移除且保留身份为 `unreadable`、`AntigravityGone` 为假、`proof.Gone` 为假；该变异出现失败行。
- **ASD-R1-F2 · P2 · open**。位置：`antigravity.go:1291-1306`。删除证明的 `Gone` 对 ACP 根日志的检查没有用例，把范围缩成只看原生三根的变异存活；这是提交前的最后一道防线。关闭条件：新增用例，健康 ACP 根里有日志但没有摘要行，`Capture` 非空而 `Gone` 为假；再补一例，捕获后日志在 ACP 根重现，`Commit` 被拒；该变异出现失败行。
- **ASD-R1-F3 · P3 · open**。位置：`antigravity.go:143-170`。根级记录的合并与不稳定语义没有用例，「枚举期间实例消失」在 ingest 层也没有；只取第一个类别、把不稳定问题算成稳定这两项变异存活。关闭条件：用合成的 `AntigravityRootEnumeration` 做单测，覆盖同键两类别合成一条且身份为排序后的类别列表、含不稳定问题时 `NeedsRetry` 为真、`changed` 类问题下 `PlanHidden` 不移除且 `NeedsRetry` 为真；两项变异各出现失败行。
- **ASD-R1-F4 · P3 · open**。位置：`antigravity.go:475`。`unreadable:held` 的第二前提没有用例，把检查缩成只看原生三根的变异存活。关闭条件：新增用例，日志在健康 ACP 根、另一实例有稳定问题时保留身份是 `unreadable`；该变异出现失败行。
- **ASD-R1-F5 · P3 · open**。位置：`antigravity.go:262`、`288`。失败根的探测门控与贡献家族两条规则没有用例，探测所有 ACP 根、不把日志所在的根计入贡献家族这两项变异存活。关闭条件：前者补用例；后者补用例，或论证等价并删掉这一行。
- **ASD-R1-F6 · P3 · open**。位置：`antigravity.go:174`、`206`。`antigravityRecordError` 剥掉 `PathError` 没有用例，改回带路径的错误后全部用例通过。关闭条件：新增用例，断言 ACP 根摘要失败记录的 `ReadError` 文本里没有实例目录名；该变异出现失败行。
- **ASD-R1-F7 · P3 · open**。位置：`antigravity.go:335`。跨家族项目借用的冲突分支没有用例，变异的结果取决于 map 迭代顺序。关闭条件：一个会话同时被原生与 ACP 两个家族列出、同一 `project_id` 对应不同工作区，断言借用到的项目为空且结果稳定。
- **ASD-R1-F8 · P3 · open**。位置：`antigravity.go:1356`，被 `ingest.go:263-271` 的 `PlanHidden` 循环调用。`antigravityRootRecorded` 对每个已知路径遍历整张 `observed`；5,000 个已知路径、30,000 个无关来源、3 个实例时 `PlanHidden` 候选约 21 秒，基线约 9.5 秒。不是正确性问题。关闭条件：在循环前算一次；发现阶段的 `logsAbsent` 在未失败时复用同一轮枚举；用基准或单测在 1,000 与 100,000 个来源下给出同量级的每路径耗时。

### 已核对成立的部分

`ingest.go` 只改了 `PlanHidden` 的一行，`antigravity_generations.go` 未动。误删四条、摘要改写三种状态、隔离的四种失败都有实现与用例并经变异证实。评审另写的探针在候选上通过：摘要行已删而日志在健康 ACP 根时三处判定都不移除；ACP 根 `brain/` 无权限时同样不移除；另一实例有稳定问题时日志还在的会话保持 `unreadable`；健康 ACP 根里未被摘要列出的日志不影响原生维护会话。隐私方面，评审在含副本、冲突副本、只有备用日志的 ACP 根上扫描两轮，并对六种失败各扫两轮，在两个库、扫描结果 JSON 与状态目录字节里都搜不到实例目录名。作者自报的八项里，同键多类别合并、剥成 errno、失败根下的探测不进复核集合、doctor 计数为 1、以检查点整行不变加覆盖状态代替「没重读字节」、不断言执行器调用次数这六项评审判可接受；「枚举期间实例消失」的缺口并入 F3，性能并入 F8。

### 证据与未审范围

三条 done-when 命令退出 0，26 个 `TestAntigravityACP*` 顶层用例通过；vet、gofmt 通过；`internal/ingest` 的定向 race 退出 0。评审另设的变异里 9 项被击杀，9 项存活并归入 F1 至 F7；一项基线既有条件的变异在定向集里存活，不属本任务改动，未列为发现。没有审 `platform.EnumerateRoots` 的内部实现、任务 3 与 `cmd/agentdeck` 的端到端，没有运行全量套件与全包 race。原生根整体不可读时只在 ACP 摘要里列出的会话会变成不可读，这一点只做了静态阅读，沿用既有保守规则，未验证。

## Round 2 — 2026-12-09

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: FAILED

差异复评，请求 `v0100-acp-source-discovery-review-r2`，由 Round 1 的评审 Claude Code Claude Sonnet 5.5 在原评审线程进行，自报 effort 约为 medium。本轮修复作者是 Antigravity 的 Gemini 4 Neon high，请求 `v0100-acp-source-discovery-repair-r1`，与评审不同 harness。HEAD `b86b150d`，本轮改动三个文件：`internal/ingest/antigravity.go` blob `62a0136219080eaf74281c9dd5ffce5a55eec2af`、`ingest.go` blob `ebcfa7edc09258165c52329c8ff6f8b032cc6c36`、`antigravity_acp_test.go` blob `177b414030d2a7b970d0e3711fc84f97d4ad3ff9`，其余七个候选文件与 Round 1 相同；评审开始与结束时 blob 相同，没有越界改动。

### 发现处置

**ASD-R1-F1 至 F8 closed**。F1 至 F4、F6、F7 与 F5 第一条各有新增用例，评审读了断言并在临时副本里重跑 Round 1 存活的变异，全部出现失败行。F5 第二条：修复者论证 `families[root.Family] = true` 一行等价无效并删除；评审逐条路径读代码确认，另做 600 个固定种子随机场景的差分测试，保留与删除该行的完整输出 0 差异，删除不改变移除、保留、隔离与项目借用的结果。F8：`PlanHidden` 在循环前算一次根级记录，评审确认循环内写入的路径不会改变它的取值；误删一线每条路径仍各枚举一次，`Gone` 仍重新枚举；基准在 10 轮采样下 1,000 与 100,000 个来源的每路径耗时持平，把逐路径扫描放回去则后者高出约 45%。任务清单的 17 项变异在新代码上全部重跑并被击杀。评审更正 Round 1 的一个数字：根级记录单次耗时在安静环境下约为当时所报的三分之一，修复仍然正确，收益比当时写的小。

### 🟡 待修复发现

- **ASD-R2-F1 · P2 · open**。位置：`antigravity.go:464`，`validateSummaryReplacement` 里的 `antigravityLogsGone` 检查。F8 之后发现阶段不再重新枚举，这是摘要改写唯一的判定当下枚举守卫；删掉它的变异通过全部用例。评审的探针在候选上通过、在该变异下失败，守卫在代码里是完整的，缺的是用例。关闭条件：新增用例，发现之后、读取之前出现带该会话日志的新实例，或出现无权限的新实例，`ReadAntigravity` 返回 `ErrSourceChanged` 且不解码；该变异出现失败行。
- **ASD-R2-F2 · P3 · open**。位置：`antigravity.go:365-370`。失败态下 `rewriteDeferred` 要求所有已枚举根下日志都不存在，没有用例；发现阶段只看原生三根的变异存活，后果是另一个健康 ACP 根里还有日志时推迟被误记住、不再重试。关闭条件：新增用例，某实例摘要不可读、另一个健康实例里有该会话日志、CLI 根里的日志已删，断言返回普通的 `ErrSourceChanged` 而不是推迟的哨兵错误，且 `NeedsRetry` 为真；该变异出现失败行。

### 证据与未审范围

三条 done-when 命令、vet、gofmt、`internal/ingest` 的定向 race 退出 0，33 个 `TestAntigravityACP*` 顶层用例通过。32 项变异里 30 项被击杀，2 项存活并归入上面两项。架构第 3 节「贡献家族」的后半句在代码里已无对应实现而在所有可达路径上空成立，留待任务 4 收尾时修订文档，不列为发现。没有运行全量套件与全包 race，没有审 `platform.EnumerateRoots` 内部、任务 3 与端到端。

## Round 3 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.5/10

Verdict: PASS

Completion gate: VERIFIED

差异复评，请求 `v0100-acp-source-discovery-review-r3`，评审同前两轮，Claude Code Claude Sonnet 5.5，自报 effort 约为 medium。本轮修复作者是 Antigravity 的 Gemini 4 Neon high，请求 `v0100-acp-source-discovery-repair-r2`，只改了 `internal/ingest/antigravity_acp_test.go`，blob `a7911ba30af929cc4ae6c406fc30f23297fdb3af`；评审删去新增的 75 行后重算哈希等于上一轮的 blob，既有断言逐字节未动。产品代码与 Round 2 相同，`antigravity.go` 为 `62a01362…`、`ingest.go` 为 `ebcfa7ed…`。HEAD `b86b150d`，评审开始与结束时十个候选文件的 blob 相同。

**ASD-R2-F1、ASD-R2-F2 closed**。`TestAntigravityACPSummaryRewriteRechecksEnumerationAtDecision` 先确认发现期只有摘要且日志缺席，再在发现之后制造带日志的新实例或不可读的新实例，断言返回普通的 `ErrSourceChanged` 且不解码；删掉提交前重新枚举的变异使两个子例失败。`TestAntigravityACPDeferredRewriteRequiresAbsentACPLogs` 断言另一个健康根里还有日志时返回的不是推迟的哨兵错误且必须重试；发现期只看原生三根的变异使两个子例失败。评审另加的四项相关变异也都被击杀。至此三轮的十项发现全部关闭，本轮没有新发现。

三条 done-when 命令、vet、gofmt、`internal/ingest` 的定向 race 退出 0。没有运行全量套件与全包 race；以 root 身份运行时无权限用例的行为没有验证。CEv1 对内容状态 `df7cb0bcde508b6e797ea35390242f508d40848aea4a46252b3c30b82055fe7a` 返回 VERIFIED，四项准则全部通过。

留给任务 4 的事项：架构第 3 节「贡献家族」后半句在代码里已无对应实现，收尾时修订文档。
