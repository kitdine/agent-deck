---
status: historical
retired: 2026-12-11
created: 2026-12-11
---

# 缺陷：会话树统计的固定输入落在滚动窗口之外

Beads `ad-bug-session-tree-stats-fixture-clock`。将计价专题任务 7 已评审的时钟修复单独移植到主线，供其他分支使用。

## 现象

2026-12-12 UTC，[PR #130 的 Go 检查](https://github.com/kitdine/agent-deck/actions/runs/48922880397/job/150466174295)和 [PR #136 的 Go 检查](https://github.com/kitdine/agent-deck/actions/runs/48924090359/job/150470259383)均在会话树根节点统计、Guardian 小计、未链接子节点及旧记录四处得到零合计。两个工作流的 `verify` 均因 `GO_CHECKS_RESULT=failure` 退出。

## 根因

样本写入日期固定为 2026-11-12，四个用例却以运行日为基准执行 `usage stats --period 30d`。运行日期推移后，报告窗口不再包含样本。两个分支与主线的测试文件均为 `4337108ee5ffe185870d7a8b15cd3bab6ccd39e5`。

## 修复边界

在 `cmd/agentdeck/main.go` 中为统计窗口引入默认值为 `time.Now` 的 `commandNow`。仅在上述四次同步调用期间固定到 2026-12-02 13:00 UTC，退出时恢复原时钟。`cmd/agentdeck/session_tree_command_test.go` 与专题提交 `28423cbd` 完全相同，保留 30 天窗口、计量、金额、归属及平均值断言。未引入价目表时效功能。

## 验证

基线 `159f1bdaeb268fabc98ccb9e02bec9288de14d28`，代码树 `7d590a9ebcc2091833e929c54173d30ddbf5539b`，两文件 `git diff --binary --full-index --no-ext-diff` 的 SHA-256 为 `23a67e59fa484bbb1ced7789a258a805e3af66c7c2b385cca4852f94ae579571`。

用隔离 HOME 和合成样本，在 UTC 下执行以下命令。

```sh
scripts/run-go-test.sh ./cmd/agentdeck -run '^TestCodexSessionTree(ListSearchStatsAndDesktopAgree|GuardianSubtotalLeavesTheRequesterWhenTheChildProvesIt|UnlinkedChildStaysQueryableAndOutOfTheRoots|LegacyRowAsksForARescanAndKeepsItsStoredNumbers)$'
```

基线四例全部在统计断言失败。候选四例通过，定向 `-race` 也通过。私有对照把时钟改到 2026-12-12，四例再次在原断言失败。定向构建、vet、格式和空白检查通过。

## Review — Round 1

Verdict: PASS

Completion gate: VERIFIED

2026-12-11，Claude Code Opus 5.5 high 独立冷评上述代码树，无阻塞或遗留发现。私有导出在 UTC 下复现基线四例失败，候选四例通过。将固定时钟改到 2026-12-13 后，四例均在原统计断言失败。复用作者定向竞态结果。复核通过 vet、格式和空白检查。

四处调用均保留原断言。包内未使用并行测试，时钟在同步调用结束后通过 `defer` 恢复。产品默认仍读墙钟。与计价专题 `28423cbd` 的合并预演只有时钟声明处冲突，保留专题的声明块后 `main.go` 与专题版本一致。

评审时误在源工作区执行一次 `git write-tree`，返回基线已有树 `1027f00b298d90fda9945b5adb1a705d42573eac`。主控复核 HEAD、空暂存区及差异摘要均与送审状态一致。CEv1 `fix:session-tree-stats-fixture-clock` 的范围、回归、定向检查和独立评审四项准则全部通过。
