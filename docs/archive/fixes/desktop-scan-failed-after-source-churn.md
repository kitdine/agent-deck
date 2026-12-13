---
status: historical
created: 2026-12-13
retired: 2026-12-13
---

# 缺陷：协调扫描进行中某个会话源被替换、移走或压缩，整轮用量以 `scan_failed` 失败

Beads `ad-bug-desktop-scan-failed-after-source-churn`，v0.10.0，Lane A。用隔离的 HOME 与状态目录复现，未接触实际用户数据。

## 现象

桌面通过 `desktop bootstrap` 驱动协调扫描（用量与会话共用一条源流）。扫描进行中，如果某个已发现的源文件被同目录原子改名替换、移出扫描目录，或被 Codex 把 `.jsonl` 压缩成 `.jsonl.zst` 并删除原文件，用量域整轮以 `scan_usage` 阶段的 `scan_failed` 失败，会话域照常完成。诊断记录里只有 `*errors.errorString`，没有已登记的哨兵错误，也没有任何源问题。

隔离测量（合成 Codex/Claude 日志，每组 50 次，在 `importing` 之后 0 到 150 毫秒内注入变化）：

| 变化 | 整轮用量失败率 | 其中 `importing+150ms` 窗口 |
| --- | ---: | ---: |
| 同目录原子替换 | 46%（23/50） | 10/10 |
| 移出扫描目录 | 42%（21/50） | 9/10 |
| `.jsonl` 压缩为 `.jsonl.zst` | 36%（18/50） | 9/10 |
| 无变化、硬链接新增、扫描前已完成的变化 | 0%（0/350） | 0 |

每次失败的下一轮无变化扫描都完全恢复，没有丢失或重复的事件。只在扫描进行中发生，扫描前后完成的变化不触发。没有证据表明实际用户的数据受损，影响是一轮误报的刷新失败。

## 根因

契约（`docs/specs/cli-design.md`）规定：带不可读来源的扫描读取其他来源，保留该来源此前已提交的数据，成功退出并报告 `partial: true` 与来源警告；不可读来源以 `reason=source_unreadable` 报告并按需重试。这些都以“单个来源失败只影响该来源”为前提。用量域用 `ingest.SourceFailure` 把来源级错误包装成 `*ingest.SourceReadError`，`scanSources` 的 `Recover` 只吸收这一类错误，其余错误会中止整轮。

`internal/usage` 的协调扫描分支有一处例外。`prepareSource` 为共享流设置的 `validateCaptured` 在校验失败时返回裸 `errUsageSourceChanged`；直读分支和会话域（`internal/session/source_pipeline.go`）都包装为来源失败。裸错在两个调用点的待遇不同：

1. `prepareSource` 内的首次校验，由函数的延迟收尾把它包装成来源失败，行为正确。
2. 来源已 reduce 完，在有序重排窗口里等待发布；`usageWriter.publish` 在发布前再次调用 `p.validate()`，此时已脱离 `prepareSource` 的收尾，裸错穿过 `Recover`，中止整轮 `ScanInventory`，被运行时折叠为 `scan_failed`。

等待窗口正是扫描进行中的这一段，所以变化落在窗口里才会触发。另有两处同类未包装点：

- 已有 Codex 检查点缺少线程标识时，`validateCaptured` 追加的文件头校验直接返回 `validateSnapshot` 的裸结果（直读分支在其上方的校验包装了，这一段没有）。文件头在原位被改写、追加的字节范围不变时，共享流校验通过而这一段失败。
- 大文件首次导入分块提交时，`usageWriter.validatePrefix` 把 `stat` 的原始错误（来源已消失）直接返回。

另有四处仍返回裸 `errUsageSourceChanged`：`usageWriter.publish` 重读后的检查点复核，`publishPrefix` 里两处 `checkpointCurrent` 判定，以及 `commitUnchangedCoverageTx` 自己对 `usage_source_files` 的查询与清单不匹配。前三处比较核心库里的检查点状态，最后一处比较库里的行与清单，都不取决于来源文件，只会因库内并发写入触发，所以不属于本缺陷。目前没有用例钉住它们“终止整轮”的行为，本修复不改动，也不新增这方面的断言。

## 修复边界

只在三处把来源变化包装为 `ingest.SourceFailure(entry.source(), …)`，与直读分支和会话域一致：

- `internal/usage/usage.go`：共享流 `validateCaptured` 的失败；
- `internal/usage/usage.go`：Codex 文件头追加校验；
- `internal/usage/source_pipeline.go`：`validatePrefix` 的 `stat` 错误。

共享流的失败保持 `errUsageSourceChanged` 作为被包装的原因，与同一失败在 `prepareSource` 中被包装后的表现一致，因此来源问题的 `reason` 仍是 `source_unreadable`，`errors.Is(err, errUsageSourceChanged)` 依旧成立。不改会话域、扫描运行时、来源问题的原因枚举、检查点语义或任何新的可见行为。

## 验证

新增 `internal/usage/source_churn_test.go`，全部在临时目录里用共享流（`ingest.Coordinator`）扫描四个来源。`Service` 新增只供测试使用的 `afterSourceReduced` 钩子（生产路径为 nil），在目标来源 reduce 完成、等待发布时触发；测试等这个信号并等第一个来源发布完成，之后才注入变化，因此注入点不依赖时间，目标 reduce 再慢也不会改变时序。

- `TestSharedStreamSourceChurnBeforePublishFailsOnlyThatSource`：Claude 与 Codex 各做同目录原子替换、移出扫描目录，Codex 再做 `.jsonl` 到 `.jsonl.zst` 的压缩，共五种组合。断言扫描错误恰为目标来源的单个 `SourceReadError`，来源问题的 `reason` 为 `source_unreadable` 且 `errors.Is(err, errUsageSourceChanged)` 成立，其余三个来源的事件已提交，换一个新服务再扫一轮无错误，事件数与最终文件一致（替换后为新内容，移出后为零，压缩后保持原一条）。
- `TestSharedStreamHeadChurnBeforePublishFailsOnlyThatSource`：Codex 检查点清空线程标识并追加后，发布前原位改写文件头；只失败该来源（`reason` 为 `source_unreadable`，`errors.Is(err, errUsageSourceChanged)` 成立），其余来源的新增事件已提交。
- `TestSharedStreamPrefixBlockChurnFailsOnlyThatSource`：超过一个写事务行数的首次导入，在分块发布时 `stat` 报告文件消失；只失败该来源，`reason` 为 `source_disappeared`（原因是 `os.ErrNotExist`，不是 `errUsageSourceChanged`），下一轮收敛并带有全部事件。

修复前（只回退三处包装，并让目标 reduce 再慢 500 毫秒）：第一个用例的五个子用例、文件头用例和前缀用例均失败，第一个用例的失败是裸的 `usage source changed during inventory scan`。同样的 500 毫秒延迟下，修复后的代码全部通过，说明测试不再因时序而失去区分力。

逐个回退或改坏包装点的变异结果（以 `--- FAIL` 行判定，无 `build failed`）：

| 变异 | 结果 |
| --- | --- |
| 共享流包装的原因改为 `ingest.ErrSourceChanged`（`reason` 变为 `source_changed`） | 被杀死：第一个用例五个子用例 |
| 共享流包装改用 `ValidateCapturedRange` 的原始错误 | 被杀死：第一个用例五个子用例 |
| `validatePrefix` 包装的原因改为 `errUsageSourceChanged`（`reason` 变为 `source_unreadable`） | 被杀死：前缀用例 |
| 共享流包装用错来源路径 | 被杀死：第一个用例五个子用例 |
| 文件头追加校验改为直接返回 nil | 被杀死：文件头用例 |
| 把上述四处并发协调错误也包装成来源失败 | 存活，无用例钉住它们的终止整轮行为（见根因） |

```sh
scripts/run-go-test.sh ./internal/usage -run 'TestSharedStream.*Churn'
scripts/run-go-test.sh -race ./internal/usage -run 'TestSharedStream.*Churn|TestFailedSourceEndsScanAndClosesDiscardedSources|TestLargeFirstImportBlocksMatchSingleTransaction|TestIdentityHeadAssessmentAndChangedRange'
go vet ./internal/usage ./internal/scanruntime ./internal/session
```

修复后三个新增用例（含 `-count=20`）、`internal/usage` 中涉及源流水线、发布锁、来源身份、Codex 压缩源与检查点的既有用例、定向竞态检测、`go vet` 与 Go 格式检查通过。只跑了定向用例；完整套件与原生桌面验收不在本记录范围。

## Review — Round 1 — 2026-12-13

- Verdict: FAIL
- Score: 7 / 10
- Completion gate: NOT_VERIFIED（评审只做独立复验；证据门禁由主控按精确内容状态查询与记录）
- Reviewer: 独立冷会话评审，Claude Opus，与作者（Claude Sonnet）不同模型；只读，未改作者工作树
- Reviewed state: HEAD `e3010025752fadf27a4737e8a31175682c61ecd5` + 未提交改动，blob：`usage.go` `5fb2dd6b`、`source_pipeline.go` `cc8c03c5`、`source_churn_test.go` `ce822c98`、本记录 `836c64fe`
- Method: 阅读 `internal/usage`、`internal/session`、`internal/ingest`、`internal/scanruntime` 源码；在私有副本里先跑基线再跑修复；六个变异、一个慢 reduce 模拟、一个前缀半写入实验；只跑定向用例

根因成立：`usageWriter.publish` 在 `prepareSourceWithReplay` 的延迟包装之外重跑 `p.validate()`，共享流 `validateCaptured`、Codex 文件头校验与 `validatePrefix` 的 `stat` 错误以非来源错误穿过 `scanSources` 的 `Recover`，中止整轮。用量发布路径上没有其他未包装的来源文件校验，会话域的发布期校验都已包装。修法正确：失败发生在任何写入之前，来源此前已提交的行保留；包装后的 `errUsageSourceChanged` 给出 `reason=source_unreadable` 且 `errors.Is` 成立；扫描运行时把该域记为带来源问题的完成，CLI 结果为 partial、退出码 0。

证据：基线上新增用例全部失败；修复后 8 PASS，`-count=20` 160 PASS，`-race -count=3` 24 PASS 无数据竞争；替换包装来源（M4）、去掉文件头校验（M5）的变异被杀死。

发现：

- **DSC-R1-F1 · P3**：测试没有钉住来源问题的 `reason` 与被包装的原因，M1、M2、M3 存活，其中包括被拒绝的 `source_changed` 方案。
- **DSC-R1-F2 · P3**：300 毫秒固定等待会静默失去区分力；目标 reduce 慢 500 毫秒时，未修复的代码全部通过。应改为 `Service` 上的确定性 reduce 后钩子。
- **DSC-R1-F3 · P3**：本记录称 `TestPublicationWaitPreservesSourceAndCancellation` 要求四处并发协调点终止整轮，但把四处都包装后该用例仍通过；并把 `commitUnchangedCoverageTx` 误归到 `checkpointCurrent`。

范围外观察 O1（既有，基线上相同）：首次导入超过一个写事务行数的来源时，前缀块已提交，随后 `validatePrefix` 判定来源消失；来源真的被移走后，这些没有检查点的前缀事件会一直残留。不扩大本修复范围，载体 `ad-bug-usage-first-import-prefix-residue`（P2，先测量再定严重度与修法）。

## Review — Round 2 — 2026-12-13

- Verdict: PASS
- Score: 9 / 10
- Completion gate: VERIFIED（主控按精确内容状态记录并复查：工作单元 `fix:desktop-scan-failed-after-source-churn`，内容状态为 `e3010025..4ef1855d` 的范围差异摘要 `7772c0958332fa37c69c667209a4bf2a3b59724d8c498dbac02fce06b6ca13ce`，三项必需条件均 pass）
- Reviewer: 新的独立冷会话复评，Claude Opus，与作者（Claude Sonnet）不同模型；只读，未改作者工作树
- Reviewed state: HEAD `e3010025752fadf27a4737e8a31175682c61ecd5` + 未提交改动，blob：`usage.go` `bc1e013c`、`source_pipeline.go` `6452fd95`、`source_churn_test.go` `5a0ffd0b`、本记录 `bdd2c9fa`
- Method: 阅读 diff 与 `scanSources`、`ingest.Ordered`、`scanInventory`；私有副本、私有 HOME、TMPDIR 与 GOCACHE 下先跑基线再跑修复；慢 reduce 对照、钩子位置对照、复做 M1–M3、另做四个变异；只跑定向用例

第 1 轮发现：

- **DSC-R1-F1 已关闭**：`requireSourceFailure` 钉住唯一失败路径、用户可见的 `reason`（共享流与文件头为 `source_unreadable`，前缀为 `source_disappeared`）以及 `errUsageSourceChanged` 是否仍为被包装的原因；M1、M2、M3 均被 `reason` 断言杀死。
- **DSC-R1-F2 已关闭**：固定等待已去掉。注入点等待只供测试使用的 `afterSourceReduced` 钩子，它在 `prepareSource` 成功后、预算预留之前触发，而有序写者此时停在第一个来源的进度回调里，所以目标已 reduce 且尚未发布。目标 reduce 慢 500 毫秒时，未修复的代码 8 个用例 ×3 全部失败，修复后全部通过。
- **DSC-R1-F3 已关闭**：四处检查点与覆盖并发点的理由与代码一致，写明目前没有用例钉住它们终止整轮的行为，不再引用 `TestPublicationWaitPreservesSourceAndCancellation`。

钩子对生产路径没有影响：字段未导出，只由测试赋值；唯一调用点做了 nil 检查，在流水线锁之外、`Reserve` 之前执行，不计入 reduce 耗时。每轮每个路径只 reduce 一次、`Processed==1` 只出现一次，channel 不会重复关闭；漏发信号会在 30 秒内明确失败，不会假通过。复评员把钩子挪到 reduce 之前，未修复的代码仍全部失败（协调器会提前读取文件），没能构造出「钩子放错位置即失去区分力」的反例，时序结论以源码阅读为准。

证据：基线 8 行 FAIL；修复后 8 PASS；`-count=20` 160 PASS；`-race -count=2` 16 PASS 无数据竞争；`go vet`、`gofmt` 干净。新增变异全部被杀死：共享流发布期校验直接返回 nil、前缀包装用错路径、文件头校验改包装为 `ingest.ErrSourceChanged`。

新发现：无。
