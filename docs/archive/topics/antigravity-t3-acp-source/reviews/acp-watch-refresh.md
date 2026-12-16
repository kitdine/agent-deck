---
status: historical
retired: 2026-12-16
topic: antigravity-t3-acp-source
subject: acp-watch-refresh
---

# acp-watch-refresh 评审记录

## Round 1 — 2026-12-09

### 📋 独立代码评审

📊 综合评分 7/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-acp-watch-refresh-review-r1`。Claude Code 在独立冷上下文评审，实际模型 Claude Sonnet 5.5；派发时指定 effort 为 high，评审自报实际为 low。实现作者是 Antigravity 的 Gemini 4 Neon，thought level 为 medium。工作树 HEAD `f3c911de`，候选为 `internal/watch/watch.go` blob `de5eccabfb393a98c73450c751dbb18c631ba4d1`、`internal/watch/antigravity_test.go` blob `cb561185ef78f4bc8f1e05c99378e97b9aff752d`、`apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift` blob `0178376944b272a66e9278660b4907d7bf75b479`、`apps/macos/AgentDeckTests/DesktopRefreshSchedulerTests.swift` blob `6c869379f921550ccdf3e159f56cc15b540a18e7`。变异都在临时副本里进行，评审开始与结束时四个文件与给定 blob 相同。实现没有发现缺陷，没有 P1 或 P2；因三项 P3 未关闭而判 FAIL。

### 🟡 待修复发现

- **AWR-R1-F1 · P3 · open**。位置：`internal/watch/watch.go` 的 ACP 部分写入枚举摘要的那一行。把枚举摘要置空后 Go 的 5 个用例全部通过。评审用探针确认这不是等价变异：实例目录从无权限换成符号链接，实例名、根数与合格子项数都不变，原实现前后指纹不同，变异下相同。架构第 7 节要求问题类别变化时指纹变化。关闭条件：新增一个只有枚举摘要能区分的用例，该变异出现失败行。
- **AWR-R1-F2 · P3 · open**。位置：`DesktopRefreshSchedulerTests.swift` 的 `testAntigravityACPRoutingMatchesGoPathShapes`，实现为 `isAntigravityACPInstanceName`。把字母下界放宽到 `@`、字母上界放宽到 `[`、数字上界放宽到 `:` 的三个变异都存活。拒绝用例只有空格、点开头与 129 字节；Go 一侧的成对用例同样没有边界外字符。关闭条件：Go 与 Swift 的拒绝列表各加同一组边界外名字，至少含 `@`、`[`、`:`、`/`、反引号、`{` 与一个非 ASCII 字符，三个变异各出现失败行；Go 的目录例子补上 128 字节的合规实例名，与 Swift 对齐。
- **AWR-R1-F3 · P3 · open**。位置：`DesktopRefreshScheduler.swift` 的 `receive` 对多个事件的汇总。把「或」累积改成赋值后 Swift 用例全部通过。同一批事件里日志写入之后跟着 `settings.json` 改写时，变异会丢掉来源变化。关闭条件：让汇总可测，加一个同批多事件用例，该变异出现失败行。

### 已核对成立的部分

实现符合架构第 7 节，只改了任务「范围内」的内容，合并策略、额度路径与 `AgentDeckApp.swift` 未动。Go 一侧只通过 `EnumerateRoots` 取得 ACP 根。评审把 HEAD 与候选的指纹函数放在 6 种没有 ACP 容器的合成 home 上对比，结果逐字相同。ACP 事件请求额度恒为假；符号链接事件与白名单外路径两者都为假；覆盖 home 的丢事件仍两者都为真；既有 `.gemini` 用例没有被改弱。`receive` 委托给提取出的判定函数后，评审逐行对照原逻辑，单事件部分等价。真实事件用例只在临时 home 进行，每段等待最多 3 秒，单独连跑 6 次全过，`request` 次数为 2 或 3，`quotaRequest` 每次为 0。

### 证据与未审范围

Go 定向命令 5 个用例通过；Swift done-when 共 22 条通过；vet、gofmt、隐私检查退出 0。Go 变异 8 项：3 项击杀，枚举摘要 1 项存活并记为 F1，另 4 项存活但不列为发现，其中 3 项是被其他输入或检查覆盖的冗余，1 项是 `brain` 列目录出错改回返回错误，该分支无法用夹具触发。Swift 变异 13 项：9 项击杀，4 项存活并归入 F2、F3。任务清单的六项变异评审核实了五项。评审记录一处风险但未列为发现：`settings.json` 一步用 450 毫秒内不得有 `request` 的负向断言，慢机器上可能受前一步尾随事件影响。没有运行全量 Go 套件、全包 race 与全量 Swift 套件，没有评审 `DesktopRefreshCoordinator` 的合并行为。

## Round 2 — 2026-12-09

### 📋 独立复评

📊 综合评分 9/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-acp-watch-refresh-review-r2`。Claude Code 在独立冷上下文复评，实际模型 Claude Sonnet 5.5；派发时指定 effort 为 medium，评审自报为低档。修复作者是 Antigravity 的 Gemini 4 Neon，thought level 为 medium。工作树 HEAD `f3c911de`，候选为 `internal/watch/watch.go` blob `de5eccabfb393a98c73450c751dbb18c631ba4d1`（与第 1 轮相同）、`internal/watch/antigravity_test.go` blob `7f28f94105dbaad3294b3122bb5cf318ac8ec01c`、`apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift` blob `856d357f1cb631bdb39915ca4e62514fb060c543`、`apps/macos/AgentDeckTests/DesktopRefreshSchedulerTests.swift` blob `7d721483f410ac95b598dbf56c1fb8854f9e4317`，评审结束时四个文件与开始时相同。任务 1 的 `internal/platform` 没有被改动。

### 上一轮发现的处置

- **AWR-R1-F1 · P3 · closed**。新用例 `TestAntigravityWatchACPEnumDigestDistinguishesIssueCategory` 把同名实例目录先设为无权限、再换成符号链接，根数与合格子项数都不变，只有枚举摘要能区分。把枚举摘要置空的变异只让这一条用例失败。
- **AWR-R1-F2 · P3 · closed**。Go 与 Swift 的拒绝列表成对加入 `@`、`[`、`:`、反引号、`{`、`,`、非 ASCII 字符等边界外实例名，两边都有 128 字节合规名的正例。路径里的 `/` 会被切成多个分量，两边改为把它直接交给实例名函数断言。Swift 的三个边界变异各出现失败行。
- **AWR-R1-F3 · P3 · closed**。`receive` 的多事件汇总提取为 `evaluateEvents`。评审对照 HEAD 的原 `receive` 逐项核对，行为不变，合并策略未动。把「或」累积改成赋值的变异让 `testAntigravityACPBatchEvaluationPreservesSourceChangeAcrossTrailingIgnoredEvents` 失败，该用例覆盖正序、倒序与原生额度事件混合三种情形。

### 第 1 轮风险项

真实事件用例加入了静默等待：连续 250 毫秒没有新的 `request` 才进入下一步，总超时 3 秒。原有断言都保留。评审单独连跑 5 次全过。

### 证据与未审范围

本轮没有新发现，此前各轮没有未关闭的发现，既有用例没有被改弱或删除。Go 定向命令 6 个用例通过；Swift done-when 共 23 条通过；vet、gofmt、隐私检查退出 0。五个变异都出现失败行，没有编译失败。第 1 轮已核实的其余变异本轮没有重做。没有运行全量 Go 套件、全包 race 与全量 Swift 套件，留待 PR CI；没有评审 `DesktopRefreshCoordinator` 的合并行为。
