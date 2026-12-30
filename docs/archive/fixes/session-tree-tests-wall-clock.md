---
status: historical
created: 2026-12-30
retired: 2026-12-30
---

# 缺陷：目录价快照满 30 天后，五项 Codex 会话树测试因额外警告失败

## 现象

在干净的 main 提交 `1022237addead68be47f3c9ca3b84c2654c6d631` 上，
2026-12-30 15:00:08 UTC 执行以下定向测试，退出码为 1。

```sh
scripts/run-go-test.sh -p 1 -timeout 60m -count=1 \
  -run '^TestCodexSessionTreeUsageSessionsJSONKeepsFlatRowsAndAddsTheTree$' ./cmd/agentdeck
```

失败输出节选（省略会话数据和部分目录字段）如下。

```text
session_tree_command_test.go:192: complete tree reported coverage gaps: map[command:usage.sessions … partial:false … state:stale] schema_version:1 warnings:[price_catalog_stale]]
--- FAIL: TestCodexSessionTreeUsageSessionsJSONKeepsFlatRowsAndAddsTheTree (1.07s)
```

同文件的以下四项测试也在该提交上定向复现。前三项预期的
`session_tree_unresolved` 和最后一项预期的 `session_tree_response_conflict`
后都多出了 `price_catalog_stale`，顶层 `partial` 仍为 true。

- `TestCodexSessionTreeUnlinkedChildStaysQueryableAndOutOfTheRoots`
- `TestCodexSessionTreeRestoredUsageWithoutSourcesStaysUnresolved`
- `TestCodexSessionTreeReadButUnknownDoesNotAskForRescan`
- `TestCodexSessionTreeConflictingResponseIsACoverageGapNotAnAmount`

## 根因

`tools/genprices/main.go` 固定了随仓快照的获取时间
`2026-11-30T14:26:17Z`。隔离状态没有更新的在线确认，
`internal/usage/catalog_freshness.go` 使用该时间判断目录年龄。
加上 30 × 24 小时为 `2026-12-30T14:26:17Z`，严格超过该时刻才过期。

测试固定了 11 月 12 日的事件和 UTC 显示时区，却让 `usage sessions`
按实际命令时间判断目录时效。[CLI 契约](../../specs/cli-design.md)
要求过期时在顶层追加警告。五项测试精确比较顶层警告，因此即使树覆盖状态
保持不变，也会随执行日期改变结果。

## 修复边界

仅在 `cmd/agentdeck/session_tree_command_test.go` 的上述五项测试中调用
已有的 `useCommandClock`，由测试清理函数恢复原时钟。沿用同文件统计查询的
`2026-12-02T13:00:00Z`，此时事件仍在 30 天窗口内，目录已获取且有效。
保留原有警告和覆盖断言，主例另查 `generated_at` 和目录状态 `current`，
以便快照更换后能发现夹具时间早于快照的问题。产品代码和目录快照保持不变。

## 验证

用以下选择器运行该文件全部 14 个顶层测试，全部通过。

```sh
cases=$(sed -n 's/^func \(Test[^ (]*\)(.*/\1/p' cmd/agentdeck/session_tree_command_test.go | paste -sd '|' -)
scripts/run-go-test.sh -p 1 -timeout 60m -count=1 -run "^($cases)$" ./cmd/agentdeck
```

另用 Go 的 `-overlay` 仅替换该测试文件，在副本末尾添加测试初始化函数，
将默认 `commandNow` 设为 `2027-12-30T15:00:00Z`，定向运行上述五项，全部通过。
在相同副本上只删除五行 `useCommandClock(t, treeReportClock)` 后，
五项均在原警告断言失败，退出码为 1，无构建错误。主例再次得到
`partial:false` 和 `warnings:[price_catalog_stale]`。未调整系统时间。
`go vet ./cmd/agentdeck` 通过。

## Review — Round 1

2026-12-30。冷上下文独立评审，只读。评审者为 Codex（codex-plus 账号）`gpt-6.2-sol`，medium 档。作者为 Codex（主账号）`gpt-6.3-astra`，medium 档。按项目约定，两个账号视为不同 harness。

评审对象为 Beads `ad-fix-session-tree-tests-wall-clock` 在分支 `fix/session-tree-tests-wall-clock` 上的未提交候选。评审前后 HEAD 均为 `1022237addead68be47f3c9ca3b84c2654c6d631`，全量候选指纹均为 `8c5d3d33b6330348be3a5ec640a500977e14460a`（在临时索引中计算相对 HEAD 的差异哈希，真实索引未变）。差异仅含 `cmd/agentdeck/session_tree_command_test.go` 新增 12 行和本记录新增 68 行。生产源码、依赖和快照均未改动。

📊 综合评分：100/100

Verdict: PASS

Completion gate: VERIFIED

### 根因与修复边界

评审者从命令时钟追踪到报告写出。隔离夹具以随仓快照为准，2026-12-30 14:26:17 UTC 恰满 30 天，严格超过该时刻才过期。此时追加 `price_catalog_stale` 并保持原有 `partial` 符合 CLI 契约。

五项用例串行执行，均通过 `useCommandClock` 固定到 2026-12-02 13:00 UTC，由 Cleanup 恢复时钟。该时刻与 `statsAtTreeFixtureTime` 一致，目录约两天，事件约 20 天，仍在查询窗口内。局部统计 helper 恢复调用前的时钟。旧断言全部保留，主例新增对 `generated_at` 和 `price_catalog.state == current` 的校验。

### 同因用例与范围外观察

从 `usageReportWithPriceCatalog` 追踪到 `usage summary`、非交互 `usage stats` 和 `usage sessions`，回查非 vendor Go 测试的动态命令、helper、警告比较、原始输出和 golden 断言，并静态核对 Swift、Python 入口与夹具。同因用例仅有“现象”所列五项，与作者名单一致。其他相关路径已有固定时钟、允许追加警告或不经过该警告写出路径。保留当前快照时，枚举范围内未发现一年后会因此失败的其他断言。

滚动窗口已有固定时钟，desktop 会话窗口显式传入 `--as-of`。显示时区日期边界和洛杉矶夏令时回拨属于独立契约，均仅作观察。

### 评审者的验证

评审者核对了 main 五项失败的历史日志。本记录前四节与源码、日志及独立复验一致。以下结果对应上述候选，`$five` 为五个顶层测试名的锚定并集。

- `heavy scripts/run-go-test.sh -p 1 -timeout 60m -run "$five" ./cmd/agentdeck` 退出 0。加 `-overlay="$future"` 将默认 `commandNow` 设为 2027-12-30 15:00 UTC，五项通过。相同时钟下另选 13 项相邻用例也全部通过。
- 改用 `-overlay="$mutant"`，在远期副本中仅删除五处 `useCommandClock(t, treeReportClock)`。退出 1，五项均在原警告断言失败，含一个失败子测 `restored_into_an_empty_home`，无构建失败。主例仍为 `partial:false`、`warnings:[price_catalog_stale]`，其余四项在原警告后追加同一警告。未改系统时钟。
- `heavy go vet ./cmd/agentdeck`、`git diff --check` 和临时索引下的 `git diff --cached --check HEAD` 均退出 0。
- 追加本节前，`/usr/local/bin/python3 scripts/check-docs.py` 退出 1，唯一报错为本记录的 `round section 1: review state is incomplete or unparseable`。当时尚缺评审结论和门禁字段，评审者未将其列为发现。

### 发现与处置

P1、P2、P3 均无发现，无需处置。

### 未验证事项

评审限于本地定向验证和静态检查。评审者未运行整包、`-race`、Swift/Python 测试套件、原生 App 或托管 CI，未执行门禁、Beads 或交付操作。记录本轮时，评审通过后的整包与 `-race` 验证尚未完成，CEv1 尚未写入。

### 证据收口

评审通过后，候选原样提交为 `a75583f644d1ba9d79688b270efd8cd190fffce3`，测试文件与评审及验证时逐字节一致，该提交相对候选只多出本节之前的评审记录。由另一 harness（Grok `grok-4.7`）在候选上串行执行：`./cmd/agentdeck -run SessionTree` 通过 34 项、跳过 1 项；同一命令加 `-race` 通过 34 项、跳过 1 项，无数据竞争；`./cmd/agentdeck` 整包通过 668 项、跳过 5 项；`go vet ./cmd/agentdeck` 无输出。四条命令均无失败与超时。`cmd/agentdeck` 整包 `-race` 未在本机执行，由本修复 PR 的 Linux race 分片覆盖。

完成证据记在 CEv1 工作单元 `fix:session-tree-tests-wall-clock` 下，内容状态为提交 `a75583f6` 上测试文件与本记录的树哈希，评审与 L2 两项判据各有一条通过证据，门禁查询结果为 VERIFIED。本记录随修复在同一 PR 中归档。
