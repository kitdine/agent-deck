---
status: historical
created: 2026-11-30
retired: 2026-11-30
---

# 缺陷：后台会话大多显示为工作，开始时间丢失，遥测监听不启动，健康横幅误报

v0.8.0-rc.1 本机使用中发现。用户 2026-11-30 决定：分类开箱自动，不需要配置。

本记录取代归档 topic `auxiliary-session-classification` 的三条规定，归档原文不改：

1. 「cwd 只能做诊断」。现在 claude-mem 的 observer 目录，以及 SDK 会话的 `/`，是内置规则的分类依据。
2. 「claude-mem 需显式配置」。现在不配置也识别 observer 会话；显式配置的映射只是可选来源，缺失或失败不产生会话诊断。
3. 「不按 worktree 合并项目」。现在 worktree 与仓库子目录归入主仓库。

## 现象

以下为 2026-11-30 在真实状态上的只读测量。

- 最近 30 天 3,616 个会话中 2,856 个是后台会话，多数归为工作。claude-mem 的 2,478 个 observer 会话一个也没有识别；386 个只有 `/usage` 的 Claude 会话与 Codex 自动评审会话也归为工作。
- 3,137 条 Claude 会话中 3,131 条没有开始时间，显示时长未知。
- `telemetry status` 超过 120 秒不返回，App 超时 30 秒，启动后不监听 4318 端口。`telemetry_observations` 有 6,630,983 行，其中 6,618,062 行没有用量。
- 面板显示「2 项检查未通过」：一项是 LaunchServices 冲突，显示为「其他运行状态检查」；另一项是「安装」，显示「警告」且没有展开内容，而 doctor 报告它为 ok。
- 同一仓库的 worktree 各算一个项目；没有目录的会话显示「无项目」；会话没有标题，列表难以辨认。

## 根因

1. `claude-mem-sdk-map-v1` 假定 claude-mem 的 `memory_session_id` 就是 Claude 会话 ID。实测 1,443 条映射对 2,478 个会话命中 0，且规则只认 15.2.1 版并默认未配置。仅有本地命令的会话与 `guardian_review` 没有规则。
2. `mergeMeta` 与 `session_metadata` 的 upsert 都用 `<` 比较时间。没有 `timestamp` 的记录给出空串，空串小于任何时间，于是清掉已知的开始时间；之后的增量再把自己的时间写成开始时间。
3. `TelemetrySummary` 的三条查询按 `metered`、`source` 过滤，没有可用索引，读全部观察。App 只在启动时读一次状态，失败后没有重试。
4. 已发布快照里的健康行只刷新锁，`installation` 行保持发布时的值，升级后可能是旧值；这不是用户所见警告的原因。`launchservices` 没有名称；正在扫描与开发、备份构建的登记冲突也计入横幅。
5. 「安装」警告的根因在 App 的解码：`reason` 或 `resource` 不在 Swift 的已知集合时，`DesktopHealthCheckV1` 把 status 改成 `warning` 并清掉恢复命令。安装正常时 Go 发 `reason: homebrew_cask`，不在集合内，所以正常安装的机器都显示「安装 警告」，横幅多计一项。源文件读取失败、`managed_command_owner`、遥测与状态拒绝的取值同样缺失，恢复命令因此丢失。另外横幅数字取检查行数与 `health.problems` 推算值中的较大者，可以多于可见的非正常行。
6. LaunchServices 探测在负载高时超过 1 秒，报告 `launchservices_unknown` 警告。macOS 测试与构建脚本产出的 App 会被系统登记，脚本结束后不注销，留下冲突与残留登记。
7. 项目取 `cwd` 的末级目录名，worktree 与子目录不归仓库。Codex 记录没有 `cwd` 时取来源文件所在目录，即日期目录，于是出现名为「13」的项目。标题从未读取。

## 修复边界

1. 新增三条有版本、有固定优先级的内置规则，见 `cli-design.md` 的 Session Origin Classification。claude-mem 映射保留为可选来源，任何状态都不产生会话诊断。用户覆盖优先级、用量与费用总额不变。
2. 时间比较忽略空值（内存合并与 SQL）。
3. 会话索引在写事务内检查并补加事实列和来源尾锚。旧行按有界访问补全，时间、分类依据与缺失工作目录分别判定。超过 8 MiB 的记录只提取短元数据字段。写入前核对文件与索引状态，过期的计划留待下一轮。读失败每个文件代际最多试三次。扫描、重建和事实补全更正同一来源代际的开始时间时，每个副本保留最多八个历史值。覆盖可匹配任一副本的当前值或历史值，归一只在用户修订号仍一致时执行。尾锚含游标，旧版本留下的不匹配锚会触发一次有界补全。压缩来源在同一描述符内继续读到期限，进度与失败次数分别计算。无有效尾锚时必须解码到索引游标，即使已取得待补的事实。普通来源单次访问约 4 MiB，压缩来源在该轮的时间额度内使用一个解码器。
4. 遥测状态使用既有 state 索引。无用量状态先取最近 4096 行，再过滤接收器来源。窗口没有接收器记录时精确回退。其他状态和支持条目取精确最大接收时间。无用量接收器记录在一分钟内合并写入，时钟回拨后的首条照存。有用量的记录与导入记录照旧。App 读状态失败后按递增间隔重试。
5. 读取快照时重新判断 `installation` 行。`launchservices` 有名称与说明，冲突、残留与读不全只在健康详情显示为正常行；正在扫描同样处理。`launchservices_unknown` 在 doctor 中改为 `ok`，冲突与残留仍是 `warning`。状态锁占用与锁归属不明照旧提示。
6. 解码时 status 以 Go 为准，未知取值只使动作不可用。已知集合补齐 Go 的全部取值，由 `TestHealthVocabularyMatchesTheDesktopFixture` 从 Go 源码导出金标 `desktop/fixtures/v1/health-vocabulary.json`，Swift 测试逐个核对。补上凭据密钥与凭据解密的名称。没有分类动作的恢复命令（遥测、Hook 命令归属）在详情中显示。横幅数字等于详情里可见的非正常行数，不再用 `health.problems` 推算；单独列出的锁与扩展提示也在这个数内。详情先列未通过的检查，其余折叠为一行。
7. `test-macos-app.sh` 与 `build-macos-app.sh` 结束时注销各自产物目录里的 App 与扩展的登记，失败不影响结果；只注销本轮构建成功产出的 App 与扩展，以及测试脚本独占的临时根；构建失败时不动旧产物，不碰其它轮次与配置，不跟随符号链接。build 与 test 共用工作树锁与产物根锁，脚本通过文件描述符持锁直到 EXIT 清理结束。INT、TERM 和 HUP 同样覆盖清理，后到的轮次立即退出。这不改变 [lsregister-bundle-id-collision](../../fixes/lsregister-bundle-id-collision.md) 中分发测试用隔离标识的决定。
8. 项目归拢只有 `session.ProjectGroup` 一个函数，规则与顺序见 `cli-design.md` 的 Session Search；计数、列表、CLI、桌面与小组件同源；桌面、小组件、App Group 与遥测只含 label，本机 CLI JSON 的历史字段 `project`、`source_path` 不变，备份剥离本轮新增的解析路径。索引增加 `project_root`、`parent_id`、`custom_title`、`ai_title` 四列，由首次分类的补全写入，不触发全量重扫，不访问网络，不探测已删除的目录。 扫描自工作目录向上找最近仓库根，路径保护和命名 worktree 容器限制上探范围。多个同目录会话共享最近已记录根。工作目录变化时清除旧根和固定位。后续扫描仅用更近祖先或位于已存根处及其内侧的 worktree 标记刷新继承根；目录自身的根和已确认的 worktree 指向固定。祖先回退遵守更近的已知仓库边界。标记缺失、悬空或格式无效时继续上探，权限或临时读取错误在当级停止，保留已有记录。自定义 claude-mem 数据目录下的观察者会话和对应日志目录归入 claude-mem。
9. 标题取 Codex `session_index.jsonl` 与 Claude 标题记录，只用于本机面板与 CLI，不进 App Group、备份与遥测。
10. 桌面 session scope 增加可选 `projects[]` 与 `projects_more`，合计等于 `counts.sessions`；旧 wire 仍可解码。
11. 有窗口的会话汇总只计算窗口内的跨度，归属仍由最后活动时间判断。范围和项目时长按毫秒计算，旧桌面字段在输出时转成整秒。缺失值只计会话数。时间戳、单会话跨度和无窗口汇总仍使用完整时间。

残留：Documents、Desktop、Downloads 等受系统隐私保护的目录、其它卷以及符号链接后的目录不读 `.git`，其中的 worktree 按路径规则判断。没有有效标记或只找到更远祖先时保留已有根。恢复备份后，标题与仓库根由下一轮从找到的来源重新解析。

## 验证

- `TestBackgroundSessionsAreAuxiliaryWithoutConfiguration` 用脱敏的真实记录形状经 `session.Scan` 得到分类，含同名目录、含模型调用的 sdk-cli 会话、普通 Codex 子代理等反例，并核对工作加辅助等于全部、用量不变、出现模型调用后回到工作、覆盖优先。
- `TestUpgradedIndexIsCompletedOnTheFirstPass` 覆盖旧索引补全、开始时间自愈、不重扫、覆盖保留。`TestUnreadableSourceStaysWorkAndIsRetried` 覆盖来源暂缺。
- `TestRecordsWithoutTimestampKeepTheStartTime` 覆盖无时间戳记录与跨天增量。
- `TestTelemetrySummaryPlansNeverScanObservations` 断言查询计划；`TestReceiverRecordsWithoutUsageAddAtMostOneRowPerMinute` 覆盖增长与重放。
- `TestServedHealthRefreshesTheInstallationRow`、`testARunningScanIsNotANoticeAndDoesNotHideOtherProblems`、`testLaunchServicesStaysInHealthDetailWithANameAndDisablesActions`、`testAFailedLaunchStatusIsRetriedUntilTheListenerStarts`。
- `testTheHealthNoticeCountsTheRowsShownAsNotPassed`、`testHealthDetailFoldsThePassedChecks`、`TestRegistrationAccountingAndSkippedPaths`、`scripts/test-unregister-macos-bundles.sh`（用记录器代替 `lsregister`）。
- `testEveryHealthValueGoEmitsDecodesUnchanged`、`testAnInstalledCopyIsNotAProblem`、`testEveryHealthCheckGoEmitsHasANameInBothLanguages`、`testARecoveryCommandWithoutAClassifiedActionIsShown`。
- `TestProjectGroupRules` 逐条覆盖归拢规则与反例；`TestCompleteIndexRecordsRepositories` 覆盖 `.git` 文件、子模块与受保护目录；`internal/session/projects_test.go` 其余用例覆盖目录继承、旧行修复与标题；`TestSessionScopeViewProjectsAddUpToTheCounts` 覆盖合计、顺序与上限。
- `TestIndexedNestedRootsStayDistinctFromOuterRepositorySessions`、`TestAncestorSessionKeepsTwoDiscoveredChildRepositoriesSeparate` 和 `TestProjectGroupingPrefersCloserPersistedRootAcrossRows` 保护最近根和分组。
- `TestCompleteIndexRefreshesInheritedRootsAfterRepositoryAppears`、`TestCompleteIndexDoesNotOverwriteFixedRowsDuringAnInheritedRefresh`、`TestProjectRootProbeStopsOnTransientMarkerErrors`、`TestProjectRootWalkStopsAtEveryKnownWorktreeLayout` 覆盖刷新、固定指向、读取错误与容器边界；`TestProjectRootProbesMemoizeAncestorsAndRespectBudget` 覆盖共用探测与预算。
- `TestObserverProjectsRespectClientAndRepositoryBoundaries`、`TestConfiguredObserverProjectsReachSessionListAndShow` 和 `TestConfiguredObserverProjectsReachBothDesktopSessionViews` 覆盖观察者目录、自定义配置和不含 cwd 的日志目录。
- `TestFactRepairClearsAnOldProjectRootAfterADeferredCWD`、`TestLegacyAppendKeepsFixedBitUntilTheCWDChanges`、`TestLegacyFactRepairRetainsFixedBitForAnUnchangedCWD` 和 `TestFoldedProjectCarriesOnlyItsDonorsWorktreeProvenance` 覆盖索引补全、追加与副本折叠中的仓库根和固定位。
- `TestMissingProjectFallbackRespectsTheClosestKnownRepositoryBoundary` 守住删除目录回退；`TestSameInheritedRootCanBecomeAFixedWorktreePointer`、`TestLegacyExternalWorktreeRootIsNotReprobed`、`TestRepositoryMarkerUnderAFileIsAnAbsentCandidate` 覆盖同根补位、既有显式根和 ENOTDIR。 `TestCompleteIndexConvergesAfterRepositoryLayoutChanges` 和 `TestProjectRootProbeScaleSharesAncestorIO` 验证收敛及探测规模。
- `TestFartherWorktreeMarkerKeepsTheCloserStoredRoot` 覆盖外层指向、内层标记恢复和同根位置的显式指向；`TestAppendWithoutCWDOrSeedKeepsFixedBit` 守住没有 cwd 的追加；`TestMissingProjectFallbackChoosesTheClosestOfTwoBoundaries` 验证多层已知仓库的回退。
- `testSessionTitlesAndProjectsAreOptionalAndStayOutOfWidgetStorage`、`testProjectLabelsWithoutADirectoryAreLocalized`，以及备份内容断言。
- `TestOverrideFollowsACorrectedStartTime`、`TestOverrideDoesNotMoveToReplacedContent` 覆盖各种更正与替换；`internal/session/fact_repair_test.go` 覆盖续读、超长记录、代际变化、解码失败与备份后的重新解析；`TestProjectsBehindAliasesAreNotProbed` 覆盖别名。
- `TestConcurrentOpenersAddTheSessionColumnsOnce` 用 12 个连接并发打开旧索引；`TestTelemetrySummaryKeepsTheLatestTimeAfterTheClockIsSetBack`、`TestLocalCommandsByHandStayWork`、`TestTelemetryOnlySessionsAreNamedAfterTheirClass`、`TestSessionWatchRefreshesCodexTitles`、`TestSessionWatchContinuesAPendingPass`。
- 主控在真实数据的沙箱副本上复验过首轮候选：旧行全部补全，辅助会话自动归类。

## Review — Round 1

- Reviewed state: HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3`，候选 `599d667f7c150d1f5cd4c6e896041a48fc916c57`。
- Reviewer: Codex gpt-6.2-sol，冷会话只读。
- Method: 隔离副本中以合成日志、备份与并发夹具复现，定向 Go 用例与变异。
- Scope: 相对 HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3` 的本修复改动与受影响路径。真实状态、凭证、已安装 App 未接触。

### 📋 评审报告：fix / session-auto-origin

📊 总体评分：5/10

✅ 结论：FAIL

### 🔴 严重问题——必须修复

5 项 P1、7 项 P2。P1：短日志重读使已生效的用户覆盖失配；读取上限使旧开始时间永久缺失；并发打开旧索引报重复列；便携备份保留本机仓库绝对路径；符号链接别名绕过受保护目录的探测限制。P2 涉及交互式本地命令误归辅助、ChatGPT Work 匹配过宽、CLI JSON 路径口径、遥测最后接收时间倒退、标题单独更新、构建注销范围与文档旧规则。

### 🟡 建议改进

无。

### 🟢 已满足的部分

自动分类、项目归拢与健康横幅的主路径成立。

### 📝 总结

交回修复。

完成门禁：NOT_VERIFIED

## Review — Round 2

- Reviewed state: HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3`，候选 `5f9c367fa9b82d54d180e5163b8a3d8ff8bcb571`，树 `c89a1ad91357a68f8cb2072a3e5ace4896e52969`。
- Reviewer: Codex gpt-6.2-sol，冷会话只读。
- Method: 逐条复核首轮发现，注入跨库提交中断与并发用户写入，构造超长记录。
- Scope: 相对 HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3` 的本修复改动与受影响路径。真实状态、凭证、已安装 App 未接触。

### 📋 评审报告：fix / session-auto-origin

📊 总体评分：6/10

✅ 结论：FAIL

### 🔴 严重问题——必须修复

1 项 P1、7 项 P2。P1：core 提交后中断，再次更正会丢失生效覆盖。P2 涉及延迟释放撤销新覆盖、超长记录留空、计划后文件替换、晚到的 cwd、4096 行之外的遥测时间、同配置构建并发与尾部改写。

### 🟡 建议改进

无。

### 🟢 已满足的部分

首轮并发加列、备份剥离、受保护路径、本地命令、ChatGPT Work、CLI JSON、标题与文档已关闭。

### 📝 总结

覆盖迁移改为别名匹配与尾锚，交回修复。

完成门禁：NOT_VERIFIED

## Review — Round 3

- Reviewed state: HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3`，候选 `d888e1a979b3a1bb72b8db256eb8e820f6effbaf`，树 `67fbffc8b7cfb0d436e5dfc9502928e4928311c1`。
- Reviewer: Claude Code Opus 5.5，冷会话只读。
- Method: 重建 Round 2 全部反例，随机差分流式投影，真实 rc.1 二进制三步互测。
- Scope: 相对 HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3` 的本修复改动与受影响路径。真实状态、凭证、已安装 App 未接触。

### 📋 评审报告：fix / session-auto-origin

📊 总体评分：7/10

✅ 结论：FAIL

### 🔴 严重问题——必须修复

1 项 P1、1 项 P2、3 项须修 P3。P1：会话有多份来源时，更正开始时间使生效中的覆盖静默失效。P2：经 rc.1 回退写入后，旧尾锚使事实补全不能自愈。P3：压缩来源期限误计失败、构建锁的信号退出缺口、十类存活变异。

### 🟡 建议改进

无。

### 🟢 已满足的部分

流式投影与常规解析差分一致，单副本别名链、计划与应用一致性成立。

### 📝 总结

交回修复。

完成门禁：NOT_VERIFIED

## Review — Round 4

- Reviewed state: HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3`，候选 `2411e0e004fcc8fd02a27b0c284e94bd47ecb5be`，树 `0cfb1ba2d31809c260b2a089945c47b8718da482`。
- Reviewer: Claude Code Opus 5.5，冷会话只读。
- Method: 三副本随机用例 150 种子，真实 rc.1 七种序列，约 5900 会话规模收敛测试，Go 变异 30 项。
- Scope: 相对 HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3` 的本修复改动与受影响路径。真实状态、凭证、已安装 App 未接触。

### 📋 评审报告：fix / session-auto-origin

📊 总体评分：9/10

✅ 结论：FAIL

### 🔴 严重问题——必须修复

无产品缺陷。2 项 P3：关键新分支没有回归用例，七项变异存活；规范未写明压缩旧行须解码到已索引游标。

### 🟡 建议改进

无。

### 🟢 已满足的部分

Round 3 各项已关闭。三副本随机用例零丢失，规模收敛，投影差分 12 万样本零差异。

### 📝 总结

另含用户裁决：周期时长只计窗口内部分，随本轮修复实现。

完成门禁：NOT_VERIFIED

## Review — Round 5

- Reviewed state: HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3`，候选 `787837740a80f4c661c962302bce06b23bffac94`，树 `da8bed6e913e271bc8c33fb73021567055472521`。
- Reviewer: Claude Code Opus 5.5，冷会话只读。
- Method: 重建存活变异，独立随机对照周期时长（9 个时刻与时区、三窗口、三客户端、三范围），Go 变异 40 项。
- Scope: 相对 HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3` 的本修复改动与受影响路径。真实状态、凭证、已安装 App 未接触。

### 📋 评审报告：fix / session-auto-origin

📊 总体评分：9.5/10

✅ 结论：FAIL

### 🔴 严重问题——必须修复

无 P1、P2。独立评审报告建议通过并列出 8 项可接受 P3。按评审记录规则，范围内 P3 未收口不能通过，主控裁定 FAIL 并全部交回修复：跨 DST 精确用例、读失败重启、中位数截秒、缺失项目次序、旧桌面并列次序、两处冗余、升级当日旧发布说明与手册措辞。

### 🟡 建议改进

无。

### 🟢 已满足的部分

Round 4 两项已关闭。周期时长逐毫秒一致，单会话保持完整跨度。

### 📝 总结

主控在真实状态的只读副本上回放：rc.1 全新升级、退回 rc.1、再升级，会话计数、开始时间、项目与标题计数往返一致；今日与 7 天时长与独立复算逐毫秒一致。

完成门禁：NOT_VERIFIED

## Review — Round 6

- Reviewed state: HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3`，候选 `a9c266b7a618394924477c78987b78dd9b5fb973`，树 `c544e60af222b178d295c4a11398317e95ff69d2`。
- Reviewer: Claude Code Opus 5.5，冷会话只读。
- Method: 逐条复核 8 项，自造变异 19 项。
- Scope: 相对 HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3` 的本修复改动与受影响路径。真实状态、凭证、已安装 App 未接触。

### 📋 评审报告：fix / session-auto-origin

📊 总体评分：9.5/10

✅ 结论：FAIL

### 🔴 严重问题——必须修复

2 项 P3：规范一句把项目数也写成来自实时范围视图；并列次序的标签一级没有断言。

### 🟡 建议改进

无。

### 🟢 已满足的部分

八项中七项已关闭，产品改动正确。

### 📝 总结

由 Claude 主控修正一句文档与一个用例。

完成门禁：NOT_VERIFIED

## Review — Round 7

- Reviewed state: HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3`，候选 `6bf664162c4ef37734298fb75444f52f288aacca`，树 `624d66383acbf5f30dc675e31b832065d54926b3`。
- Reviewer: Codex gpt-6.2-sol，冷会话只读。
- Method: 核对文档与代码，重建两项变异。
- Scope: 相对 HEAD `fce1f5205551ff64ba13e67cc4f7985496720ca3` 的本修复改动与受影响路径。真实状态、凭证、已安装 App 未接触。

### 📋 评审报告：fix / session-auto-origin

📊 总体评分：9.5/10

✅ 结论：PASS

### 🔴 严重问题——必须修复

无开放发现。B-R6-F1、B-R6-F2 已关闭；「标签降序」「会话数先于标签」两项变异均触发目标断言。

### 🟡 建议改进

无。

### 🟢 已满足的部分

全部前轮发现已关闭。产品代码自 Round 6 起未变。

### 📝 总结

指纹 `575b9bf4ddaed419e0f6bb37231c1f5daa3b628c45520d6da1eef77f23dc91cf` 覆盖 93 个变更路径，按路径字节序连接每行 `<blob><TAB><path><LF>` 取 SHA-256；本记录不在指纹内。

复用证据：`scripts/run-go-test.sh -p 1 -timeout 40m ./...` 在 Round 6 候选上退出 0（30 个包），其后只改一个测试文件与一句文档，`internal/desktop` 整包重跑通过；`scripts/test-macos-app.sh` 在 Round 5 候选上退出 0（669 例，跳过 3，零失败，两轮设置重启验收通过），其后 Swift 与夹具未变；真实 rc.1 互测与真实副本回放见 Round 4、5。

CEv1 WorkUnit `fix:session-auto-origin`，ContentState `fix:session-auto-origin:state:575b9bf4ddaed419e0f6bb37231c1f5daa3b628c45520d6da1eef77f23dc91cf`。四项必要证据适用，缺项、失效与未决影响均为空。

完成门禁：VERIFIED

## Review — Round 8

- Reviewed state: HEAD `9d96fe3003465211fa2ea520e25f0b1e2c23c81c`，候选 `5bcfccd2fbe8fe2452843fd9ae76da057ec490e6`，树 `1b1888fc73205363d37270240a9ced37f2ba983c`。
- Reviewer: Claude Opus 5.5，冷会话只读。
- Method: 对基线与候选运行同一组探针，17 项变异。
- Scope: PR #98 合并前评审意见引出的增量（HEAD 到候选）与直接影响路径。真实状态、凭证、已安装 App 未接触。

### 📋 评审报告：fix / session-auto-origin

📊 总体评分：7.5/10

✅ 结论：FAIL

### 🔴 严重问题——必须修复

- B-R8-F1（P2）：嵌套仓库已写入最近根，归组时仍被上级仓库的会话吸走。归组改为把每个已记录根当作边界。
- B-R8-F2（P3）：向上找到的祖先根永久固定，后来 `git init` 的目录归不回自己；标记读取失败被当作无效标记继续上探。
- B-R8-F3（P3）：`.codex/worktrees`、`.t3/worktrees` 的残留目录让位给任意祖先仓库。
- B-R8-F4（P3）：上移的观察者匹配没有用例。
- B-R8-F5（P3）：本记录与本轮改动不同步。

### 🟡 建议改进

无。

### 🟢 已满足的部分

逐级路径保护、探测缓存、5 秒预算、旧索引补齐与幂等、自定义观察者目录在各入口同源，均用随机化探针或变异核对。

### 📝 总结

五项在 Round 9 的候选中修复。

完成门禁：FAILED


## Review — Round 9

- Reviewed state: HEAD `9d96fe3003465211fa2ea520e25f0b1e2c23c81c`，候选 `9563b9aab55af04ce1443957c472f71b45941acb`，树 `07f757cc4f15aaf2fde3f810cd9f764bcc5436c0`。
- Reviewer: Claude Opus 5.5，冷会话只读。
- Method: 原探针复跑、与基线逐目录比较分组、定向变异。
- Scope: PR #98 合并前评审意见引出的增量（Round 8 候选到本候选）与直接影响路径。真实状态、凭证、已安装 App 未接触。

### 📋 评审报告：fix / session-auto-origin

📊 总体评分：8.5/10

✅ 结论：FAIL

### 🔴 严重问题——必须修复

- B-R9-F1（P3）：事实补全改写工作目录时不清旧仓库根，会话被永久固定到旧根。
- B-R9-F2（P3）：重探会改写到更远的仓库。
- B-R9-F3（P3）：已删除目录的祖先回退跳过更近的已知边界。
- B-R9-F4（P3）：七处新增保护没有断言。

### 🟡 建议改进

无。

### 🟢 已满足的部分

Round 8 各项的原探针转绿；F2、F3 的残余由本轮发现跟踪。60 个随机种子、每个五轮文件系统变动均收敛。

### 📝 总结

四项在 Round 10 的候选中修复。

完成门禁：FAILED


## Review — Round 10

- Reviewed state: HEAD `9d96fe3003465211fa2ea520e25f0b1e2c23c81c`，候选 `46457e648e3f049aeffda71d7158890d7c19bd99`，树 `bd30b5ec711cc893527f5d6f76e987c57c481bf9`。
- Reviewer: Claude Opus 5.5，冷会话只读。
- Method: 原探针复跑，22 项变异。
- Scope: PR #98 合并前评审意见引出的增量（Round 9 候选到本候选）与直接影响路径。真实状态、凭证、已安装 App 未接触。

### 📋 评审报告：fix / session-auto-origin

📊 总体评分：9/10

✅ 结论：FAIL

### 🔴 严重问题——必须修复

- B-R10-F1（P3）：外层标记是 worktree 指向时，重探仍改写到更远的仓库，内层标记恢复后也不复原。
- B-R10-F2（P3）：追加不带 cwd 时保留固定位、两层边界取最近一层，两处保护没有断言。

### 🟡 建议改进

无。

### 🟢 已满足的部分

Round 9 的 F1、F3、F4 关闭，F2 主体关闭，残余由 B-R10-F1 跟踪；七项存活变异全部被击杀。

### 📝 总结

两项在 Round 11 的候选中修复。

完成门禁：FAILED


## Review — Round 11

- Reviewed state: HEAD `9d96fe3003465211fa2ea520e25f0b1e2c23c81c`，候选 `f021f9321e38fe06e4cdac257660e7b054efc155`，树 `f4fa492caffb057880d37be20b3a56b8e1671798`。
- Reviewer: Claude Opus 5.5，冷会话只读。
- Method: 原探针复跑、三类新反例、12 项变异。
- Scope: PR #98 合并前评审意见引出的增量（Round 10 候选到本候选）与直接影响路径。真实状态、凭证、已安装 App 未接触。

### 📋 评审报告：fix / session-auto-origin

📊 总体评分：9.5/10

✅ 结论：PASS

### 🔴 严重问题——必须修复

无开放发现。B-R10-F1、B-R10-F2 已关闭：原探针在 Round 10 候选上失败、在本候选上通过；重探拒绝比已写根更远的指向，新增断言击杀对应变异。

### 🟡 建议改进

无。

### 🟢 已满足的部分

12 项变异全部被正式用例击杀。首次发现、已写根处及内侧的指向、更近的普通标记、布局变化后的收敛与 3000 目录规模均正常。

### 📝 总结

`internal/session`、`internal/sessionorigin` 包测试，`internal/desktop` 与 `cmd/agentdeck` 定向用例（112 个顶层用例），受影响包 vet，`git diff --check`、`make check-whitespace`、`scripts/check-docs.py` 均退出 0。

可接受且不带后续动作：四个并发补全之间的 SQLITE_BUSY 与基线相同；首次补写 3000 个目录约 10 至 15 秒（单样本，有并行负载），稳态约 0.7 秒且不写盘。

指纹 `e4e228ed71ea3fb34b8302774a6c9bca11ad878d3c1af50fbc5e07212156d7e2` 覆盖 94 个相对 `fce1f5205551ff64ba13e67cc4f7985496720ca3` 的变更路径，算法同 Round 7，本记录不在指纹内。

CEv1 WorkUnit `fix:session-auto-origin`，ContentState `fix:session-auto-origin:state:e4e228ed71ea3fb34b8302774a6c9bca11ad878d3c1af50fbc5e07212156d7e2`。最终提交 `6b584abbe583cecd6a01dbd5b4f1da57d0e59179`（本候选并入 main，仅 `cli-design.md` 变更表冲突）上，PR CI 的 Go 检查、Go race 两个分片、桌面、portable 与文档检查全部成功，补齐 `regression-verification`；CEv1 提交状态 `fix:session-auto-origin:commit:6b584abbe583cecd6a01dbd5b4f1da57d0e59179` 四项必要证据均为 pass。

完成门禁：VERIFIED
