---
status: active
created: 2026-12-31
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
动作仍走已有的 `--legacy-manual` 路径。见 [CLI 设计](../specs/cli-design.md)
和 [CLI 手册](../specs/cli-manual.md)。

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
