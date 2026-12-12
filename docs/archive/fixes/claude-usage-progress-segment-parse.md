---
status: historical
retired: 2026-12-11
created: 2026-12-11
---

# 缺陷：Claude CLI 2.1.340 额度进度段导致用量文本解析失败

Beads `ad-bug-claude-usage-progress-segment-parse`，v0.10.0，P1，Lane A。

## 现象

2026-12-09 记录的 Claude CLI 2.1.340 输出在百分比与重置时间之间增加进度段。会话为 `32% used · 1h 3m of 5h · resets`，全模型周窗为 `44% used · day 4 of 7 · resets`，Fable 周窗仍为 `29% used · resets`。当时菜单栏显示缺少额度行。未取得那次 App 探测的原始输出，具体的 `missing_line` 原因尚未确认。

## 根因

`internal/quota/claude.go` 的共享行匹配要求 `used · resets` 相邻。上述会话及周窗前缀存在，但进度段使原有模式无法匹配，复现的是 `shape_invalid`。缺少共享行前缀的对照才报 `missing_line`。

## 修复边界

仅在已观察到的两种共享行上接受可选的相应进度段。会话解析五小时内的时分结构，周窗解析七天内的天数结构。保留旧格式、可选的按模型窗口、百分比、时区与重置时间判定。未知形状依既有规则拒绝。按模型行的畸形对照仍保留正确的共享行并报告无法解析的模型键。

实际观察到的进度段只有 `1h 3m of 5h` 和 `day 4 of 7`。会话允许从 `0h 0m` 到 `5h 0m`、要求同时写出小时和分钟，周窗允许第 1 至 7 天，这些边界均为推定。尚未确认真实 CLI 在首小时的写法。若共享行只写 `45m of 5h` 或采用其他不符合上述结构的进度格式，本次探测会明确报 `shape_invalid`。

## 验证

基线 `159f1bdaeb268fabc98ccb9e02bec9288de14d28`，两文件候选树 `0b4c4cf05b2741503d3b3c997478b964834a4566`，相对基线规范差异 SHA-256 `70477ab9b86903be69868d5196916a745097f0211d13a33ce524e015fb6d6151`。以工单两条共享窗口输入和合成 Fable 重置时刻在离线环境验证。

- 项目 Go wrapper 对 `./internal/quota -run '^TestClaudeUsageProgressSegments$'` 修复前退出 1。双进度段、两种混排和时区异常四例未通过。修复后退出 0，14 个子用例通过。
- 既有文本解析、时区、探测及模型窗口回归 16 个顶层用例通过，连同子用例共 29 项。定向 vet 与差异空白检查通过。
- 尚未通过在线 Claude 或实际安装版探测复验。本轮依据为已观察共享行和合成对照。

## Review — Round 1

Verdict: FAIL

Completion gate: NOT_VERIFIED

2026-12-11，Claude Code Opus 5.5 high 独立冷评代码树 `0b4c4cf05b2741503d3b3c997478b964834a4566`。基线复现四处失败，候选 14 个进度段子用例及额度包 414 个顶层用例通过。定向 vet、格式和空白检查通过。离线探针核对了会话与两类周窗的百分比和重置时间。共享行缺失、时区错误和模型行异常仍按原分类处理。未发现需要修改生产解析逻辑的问题。

- **F1 · P3 · open**。放宽小时上限、接受五小时后附加分钟、允许省略小时的三个变异均通过原测试。拒绝表须分别用 `6h 0m`、`5h 1m`、`45m` 检查 `shape_invalid` 和空窗口，逐一证明变异会触发断言。
- **F2 · P3 · open**。修复边界须区分两个实测进度段和推定范围，说明首小时若采用纯分钟格式的结果。

送复评的代码树为 `95849fc824e54d3fb86a60a7fa9e1b033473bf3f`，相对基线的规范差异 SHA-256 为 `a67bdb9af13768b1c9d6d81932005fd6edee2e282850127d4c341eb966e46b68`。相对首轮仅新增三个拒绝用例。上文已补充样本边界，历史 App 提示仍缺少现场输出。

## Review — Round 2

Verdict: PASS

Completion gate: VERIFIED

2026-12-11，Claude Code Opus 5.5 high 独立冷复评上述代码树和修复记录 `4cb6c574d0fa309d79d0d546f13126969a2c41e6`，无新增发现。生产文件与首轮相同，复用首轮额度包及 vet 结果。

- **F1 · closed**。隔离导出运行 `scripts/run-go-test.sh ./internal/quota -run '^TestClaudeUsageProgressSegments$'`，17 个子用例通过。三个变异分别放宽小时上限、允许五小时后再加分钟、允许省略小时。对应的 `hours_beyond_window`、`minute_past_window`、`minutes_without_hours` 均在拒绝断言处失败。每次恢复原文件并核对内容后，17 个子用例全部通过。格式与差异空白检查通过。
- **F2 · closed**。记录明确列出实测的两个进度段、推定的时分与周窗边界，以及首小时纯分钟写法的失败结果。未把本次离线解析结果外推到历史 App 探测。

CEv1 `fix:claude-usage-progress-segment-parse` 在上述两文件候选上通过兼容性、严格解析、回归与独立评审四项准则。未运行真实 Claude 或 App。
