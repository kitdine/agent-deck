---
status: historical
created: 2026-12-31
retired: 2026-12-31
---

# 缺陷：菜单栏刷新显示结果后，收尾期间再次激活被丢弃

## 现象

通道 A，Beads `ad-fix-refresh-press-dropped`，目标分支 `main`。
由顶栏按钮发起的一轮刷新已显示「已更新」或「重试」，按钮已恢复可用，
但本轮的额度查询或小组件快照发布仍在收尾。此时再用指针或 VoiceOver 激活
按钮，第二次动作不会进入刷新协调器，也就没有手动额度请求或后继数据刷新。

## 影响

数据刷新成功后再次激活和数据刷新失败后按「重试」都可能遇到此问题。
窗口取决于显示数据结果后，本轮的额度查询、结果合入及适用的小组件发布
还有多久才结束。App 给 `desktop quota-refresh` 命令设置了 55 秒超时，
因此额度等待可能使丢弃窗口远长于小组件发布本身。55 秒是单条命令的超时，
实际窗口长度待测。

指针和 VoiceOver 的有效按钮动作各应发送一次 `--manual`。⌘R 和通用按钮
动作仍走已有的 `--legacy-manual` 路径。见 [CLI 设计](../../specs/cli-design.md)
和 [CLI 手册](../../specs/cli-manual.md)。

## 根因

在基线 `314c1cbd93d7be063fa58d008f2313dd2b9890b2` 上，
`MenuBarViewModel.refreshFromButton()` 同步设置 `explicitRefreshPending`，
并在 `requestExplicitManualRefresh()` 返回后才清除。
生产 App 通过 `DesktopHost` 走完整刷新的 bootstrap 分支，额度任务与数据
导入并发。`publishSuccess()` 先安装新快照并将 `fullAttempt` 设为 `.succeeded`，
再等待对应的小组件发布。数据导入失败时，`publishFailure()` 将状态设为
`.failed`，该分支跳过数据快照发布。两条路径仍要等待 `quotaTask.value`，
额度结果如更新现有快照，还会发布一次小组件快照。

按钮依 `isRefreshing` 在数据终态后恢复可用。若先前请求尚在等待收尾，
`explicitRefreshPending` 仍为真，第二次动作还未登记为后继请求就被拦下。

## 修复边界

协调器记录最近一次按钮授权的完整刷新进入 `.running` 时的代次。
`MenuBarViewModel` 用该代次保护从接受一次按下到对应刷新开始的窗口。
刷新真正运行时，现有 `isRefreshing` 继续拦截重复动作。数据已显示成功或
失败、上一轮仍在等待额度或完成小组件发布时，下一次按下可用新的代次发起
一次显式手动请求，由原有协调器在上一轮结束后处理。旧请求返回时，只能
清除自己登记的代次。

变更只涉及按钮派发保护。按钮启用条件、键盘路径、协调器的合并和限频、
小组件发布顺序与 App Group 写入条件均沿用现有实现。

## 验证

- `MenuBarChromeTests.testRefreshButtonDispatchesAgainWhileWidgetPublicationIsPending`
  通过注入的小组件会话摘要读取器暂停第一次发布。用例确认菜单栏已成功、
  Widget 尚无发布结果，再执行第二次按钮动作。释放发布后，断言只有两轮数据
  刷新、每轮的 helper 参数恰有一次 `--manual`，并验证最终快照属于第二轮。
  恢复旧判断时，第二次进入 `refreshFromButton()` 即返回，测试只能收到第一轮
  命令和快照。此为源码推演，旧实现上的原生失败结果待取得。
- 成功或失败后仍在等待额度的情形通过源码核对。显式轮开始时记录代次，
  两种数据终态均解除 `isRefreshing` 检查，额度任务仍在途也可登记后继动作。
- `MenuBarChromeTests.testRefreshButtonStillRejectsRepeatPressesBeforeStartAndWhileRunning`
  分别在首次任务开始前和宿主仍在刷新时重复调用按钮入口，断言全程只有一次
  显式额度请求和一轮数据刷新。
- 两个用例使用注入的宿主与额度替身。发布用例通过唯一临时目录构造快照存储，
  通过异步完成信号释放发布，不需要等待固定的时间窗口。
- 托管 macOS CI 待在候选上编译并运行两条用例及原有 App 测试。需要记录逐例
  运行结果，并用旧判断对照首条用例的失败。这两项原生证据本地未取得。

## Review — Round 1

2026-12-31。冷上下文独立评审，只读。评审者为 Claude `claude-opus-5-6`，high 档。作者为 Codex（主账号）`gpt-6.2-sol`，high 档。

评审对象为 Beads `ad-fix-refresh-press-dropped` 的未提交候选。评审前后 HEAD 均为 `314c1cbd93d7be063fa58d008f2313dd2b9890b2`，已跟踪文件的差异指纹（`git diff HEAD | git hash-object --stdin`）均为 `54ed567cbf2e24e884122ab3ad930ba215bf3c27`，本记录当时的 blob 为 `7f9a6cd9`。差异含 `MenuBarViewModel.swift`、`EmbeddedHelperRunner.swift`、`MenuBarChromeTests.swift` 与本记录。

📊 综合评分：90/100

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 已验证行为

根因与修法成立。评审者自写状态模型，穷举主 actor 步骤的交错（最多 3 次按下、1 次唤醒请求、每轮成功或失败）：旧实现有 24 个「收尾中且没有待处理按下，却被丢弃」的状态，新实现 753 个可达状态中为 0，接受次数恒等于显式轮次，没有残留标记。同一次激活不会发两次 `--manual`；开始前与进行中的重复按下仍被拦截；旧等待者晚返回只清自己登记的代次；取消与退出不会卡死按钮。共享文件只新增一个只读代次和一行赋值，不参与合并、限频、发布或等待者处理。作者列出的 12 条既有用例与评审者补查的用例均判断为不受影响。

### 发现与处置

- `RPD-R1-F1`（P3）：本记录把丢弃窗口写成只取决于小组件收尾，漏掉生产路径上并发额度查询的等待，也漏掉失败后按「重试」的情形。App 给额度命令设了 55 秒超时，窗口可能远长于小组件发布。代码已覆盖这两种情形，问题只在记录。处置为更正现象、根因、修复边界与验证各节。

### 未验证事项

未编译、未运行任何 Swift 代码或 XCTest，关于编译和用例结果的判断均为静态阅读。旧实现上的原生失败结果未取得。实际窗口长度未测量。

## Review — Round 2

2026-12-31。同一评审线程的独立只读复评，评审者与作者同首轮。

评审对象为修复第 1 轮后的未提交候选。评审前后 HEAD 均为 `314c1cbd93d7be063fa58d008f2313dd2b9890b2`，差异指纹仍为 `54ed567cbf2e24e884122ab3ad930ba215bf3c27`，本记录 blob 为 `cfc189bebe5333e49440af709fc4a8fec198f296`。相对首轮只改了本记录。

📊 综合评分：100/100

Verdict: PASS

Completion gate: VERIFIED

### 发现关闭判定

- `RPD-R1-F1` closed：数据成功后再次激活、失败后按「重试」、结果显示后仍在等待并发额度查询三种情形均已写入，并限定为由顶栏按钮发起的一轮，与源码一致。55 秒写明是单条额度命令的超时，实际窗口待测。验证一节注明额度等待情形只经源码核对。

无新增发现。

### 评审者的验证

`git diff --check` 退出 0。追加评审节前 `python3 scripts/check-docs.py` 退出 1，唯一诊断为本记录缺少可解析的评审轮次。

### 未验证事项

复评时未编译、未运行 XCTest，两项原生证据在复评后取得，见下节。实际丢弃窗口的长度未测量。本机没有构建或运行 Swift。

### 证据收口

复评通过后，候选原样提交为 `5805c7424c3b31f874c86985c765ac7bbcf63b2e`，三个代码文件与复评时逐字节一致；两轮评审记录提交为 `7ee1f1c88b6e07276e351af3776fbc85ed98cf08`。「验证」一节里写作待取得的两项原生证据由托管 macOS CI 给出：

- 修复分支在 `7ee1f1c8` 上的运行 52943696723 全部作业通过，含 `desktop`、`go_checks`、`verify` 与 Linux race 的 8 个分片。`MenuBarChromeTests` 的 `testRefreshButtonDispatchesAgainWhileWidgetPublicationIsPending` 与 `testRefreshButtonStillRejectsRepeatPressesBeforeStartAndWhileRunning` 均通过。
- 旧判断对照：在 `7ee1f1c8` 之上只把 `MenuBarViewModel.swift` 还原为基线 `314c1cbd` 的内容，得到不合并的对照提交 `13302fe049491365a56ddd7c3b063b4577619d56`。它的运行 52943701562 中 `desktop` 失败：App 测试执行 534 项、跳过 4 项、失败 4 处，4 处断言失败全部在 `testRefreshButtonDispatchesAgainWhileWidgetPublicationIsPending` 内，该用例等待约 5 秒后失败；第二条新用例通过，其余作业全部通过。

完成证据记在 CEv1 工作单元 `fix:refresh-press-dropped` 下，内容状态为基线 `314c1cbd` 上差异指纹 `54ed567cbf2e24e884122ab3ad930ba215bf3c27` 的候选，评审与 L2 两项判据各有一条通过证据，门禁查询结果为 VERIFIED。本记录随修复在同一 PR 中归档。
