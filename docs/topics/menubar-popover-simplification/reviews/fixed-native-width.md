---
status: active
topic: menubar-popover-simplification
subject: fixed-native-width
---

# fixed-native-width 任务评审

## Round 1 — 2026-12-19

### 📋 任务评审

📊 综合评分：8/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 严重问题

- **MPS-T2-R1-F1**（严重度：P2）
  - **位置：** `apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift:3253-3256`（原 `testWideRawQuotaPlanLeavesOnlyReadTimeVisibleAt280Points` 删除处），对应生产布局 `apps/macos/AgentDeckApp/MenuBarPanelViews.swift:1710-1728`
  - **风险：** 删除 `testWideRawQuotaPlanLeavesOnlyReadTimeVisibleAt280Points` 后，420 pt 卡片下再无渲染测试验证“超宽套餐胶囊（含 `raw_only` 或长套餐名）必须截断自身，同时保持卡片头部的读取时间（`observed_at`）完整可见”。一旦 `QuotaPanelView` 头部中 `readingCaption` 的 `layoutPriority(2)` 或套餐胶囊的尾截断约束回退，长套餐名在 420 pt 宽度下同样会挤压或截断读取时间，现有测试套件不会失败。
  - **依据：**
    - `docs/topics/menubar-popover-simplification/ux/menubar.md` 明确要求“长计划名或窗口名优先让读数与时间可见，源信息仍能在既有提示内读到”；`docs/topics/menubar-popover-simplification/tasks.md` 任务 2 要求“更新 280 专用额度名称与刷新截图用例，保留长名裁切和数字空间保护”。
    - 逐条核对被删断言在 420 pt 下的剩余覆盖：不显示来源名（`Codex app-server`）仍由 `testUnifiedQuotaCardsRenderConfirmedCodexAndClaude` 覆盖；短套餐 `Pro 100` 单行完整显示仍由 `testQuotaIdentityCardsRenderAt420PointsInBothLanguagesAndThemes` 与 `testUnifiedQuotaCardsRenderConfirmedCodexAndClaude` 覆盖；64 字符长套餐名截断仍由 `testQuotaIdentityCardsRenderAt420PointsInBothLanguagesAndThemes` 覆盖。但该用例虽渲染了 64 个 `W` 的长套餐，却未断言读取时间文案（`Read ... ago` / `...前读取`）可见；`testPlanPositionOnTheRenderedCard` 新增的 `L1` 检查使用的是仅 5 字符的短套餐 `max5x`，`testUnifiedQuotaCardsRenderConfirmedCodexAndClaude` 使用的是短套餐 `Pro 100`/`Max 5x`，均无法触发头部水平空间竞争。
    - 触发该风险的真实场景：420 pt 菜单栏中 Codex 或 Claude 返回较长的未映射原始套餐名或长企业版套餐名（约 35–64 字符）且携带正常 `observed_at` 读取时间时，卡片内部宽度为 372 pt，套餐胶囊与 `Codex` 标题及右侧读取时间直接竞争同一行水平空间。
  - **建议修复：** 在 `apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift` 恢复一条 420 pt 渲染回归（例如将原用例迁移为 420 pt 并使用在 372 pt 内宽下必然触发截断的长 `raw_only` 套餐名，或在 `testQuotaIdentityCardsRenderAt420PointsInBothLanguagesAndThemes` 的长套餐卡片中补充对读取时间 `observed_at` 可见且来源名不可见的 OCR 断言），确保长套餐截断且不挤掉读取时间在 420 pt 下持续受护。
  - **处置：OPEN**

#### 建议改进

- **MPS-T2-R1-F2**（严重度：P3）
  - **位置：** `apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift:4167-4183`（`testQuotaSignInWrapsWholeItemsAndKeepsThemWithinTheCard`），对应生产布局 `apps/macos/AgentDeckApp/MenuBarPanelViews.swift:2547-2576`
  - **风险：** 迁移时直接删去了 `280` 宽度循环分支，但保留了原输入尺寸 `[85, 9, 90, 9, 111]`（总宽 304 pt）。在 420 pt 卡片内宽 `inner = 372` pt 下，所有元素全部落在单行（`items = [0, 1, 2, 3, 4]`，`minY == 0`），`QuotaIdentityDetailLayout.arrangement(width:sizes:)` 的折行与丢弃行尾分隔符分支（`x + separator.width + size.width > width`）在该单元测试中已完全不再执行。
  - **依据：**
    - 真实场景：420 pt 卡片在同时展示长组织名、登录套餐与上次读取/原因明细时，详情总宽可超过 372 pt（同文件 `testWrappedQuotaSignInPixelsHaveNoUnusedSeparatorInEitherLanguage` 与 `testWrappedQuotaSignInRendersNoDanglingSeparator` 已为 420 pt 调长组织名以触发真实折行）。
    - 虽然双元素折行有像素回归覆盖，但 `testQuotaSignInWrapsWholeItemsAndKeepsThemWithinTheCard` 是唯一直接检验多元素局部折行（前两项同处首行、舍弃索引 3 分隔符、末项折到第二行 `minX == 0`、`minY == 15` 且各矩形无重叠不越界）的几何单元测试；当前改动使其名实不符，失去了折行几何断言的区分力。
  - **建议修复：** 在 `testQuotaSignInWrapsWholeItemsAndKeepsThemWithinTheCard` 中，于 `inner = 372` 下保留单行用例的同时，增加一组总宽超过 372 pt 的真实明细尺寸（例如 `[140, 9, 140, 9, 130]`），继续断言折行后索引为 `[0, 1, 2, 4]`、末项落在 `minX == 0` 与 `minY == 15`、且所有帧不越界不重叠。
  - **处置：OPEN**

#### 优点

- **生产代码收敛干净且边界严格：** `apps/macos/AgentDeckApp/MenuBarSurfaceView.swift:134-150` 将 `MenuBarGeometry.width` 收敛为编译期常量 `420`，彻底移除 `narrowWidth`、`isNarrow` 与 `DEBUG` 下的 `AGENTDECK_TEST_WIDTH` 覆盖入口；`MenuBarItemController.swift:695-710` 在首开、重开、锚定显示、预热和屏幕高度变化路径上统一使用 `MenuBarGeometry.width`，设置变更（`DesktopPreferences`）仅更新状态栏项文本与周期开关，无法改变弹窗宽度。
- **范围控制准确无越界：** `ProviderSwitchPickerView.swift:535` 保留 420 pt 对应的列表高度上限 `204`（与 `prototype/src/providerSwitchPicker.css:144` 一致）；`MenuBarRows.swift:138-145,293-301` 与 `MenuBarPanelViews.swift` 全部收敛到原 420 pt 分支间距与单行统计卡排列，与 `ux/menubar.md` 一致；`FooterView` 与 `StableRefreshControl` 未越界触及任务 3（移除底栏摘要）或任务 4（刷新入口回归）。
- **新增固定宽度与偏好保护回归具有真实区分力：** `apps/macos/AgentDeckAppTests/ProviderSwitchPopoverTests.swift:161-208`（`testFixedWidthOnOpenAndReopenPreservesPreferencesWithAndWithoutLegacy280`）在未设与显式设置 `AGENTDECK_TEST_WIDTH=280` 两种输入下，使用独立 `UserDefaults` 套件预置 6 项已知偏好，走真实 `MenuBarItemController` 首开、同窗切入/返回 Health 与 Provider 切换页、关闭再重开，同时断言 `popover.hosting.bounds.width == 420`（检测 AppKit 容器宽度）、`hosting.sizeThatFits(in: CGSize(width: 600, ...)).width == 420`（检测 SwiftUI 根视图布局宽度）、同窗身份未重建，以及 `defaults.persistentDomain(forName: suite)` 键值与打开前完全一致；任一宽度或偏好回退都会使其失败，非恒真断言。
- **多处 420 pt 几何与折行测试迁移到位：** `testQuotaTwoLineFallbackKeepsTheCompleteLabelAndAlignedPercentColumn`、`testWrappedQuotaSignInPixelsHaveNoUnusedSeparatorInEitherLanguage` 与 `testWrappedQuotaSignInRendersNoDanglingSeparator` 均相应加长测试文本，使两行回退与折行去分隔符在 420 pt 内宽下依然真实触发；`testAdjacentExpandedRowsLeaveSpaceOnBothSidesOfSecondTitleAt420Points` 与 `testQuotaWindowKeepsFittingNamesAndTruncatesOnlyLongNamesAt420` 在 420 pt 下仍保持有效几何与截断区分力。

#### 总结

- **评审者与方法：** 独立评审 Worker（Antigravity harness，Gemini Neon (High)，全新冷上下文，与实现者 Codex harness 不同 harness），只读审读全部 11 个改动文件、关联生产源码与 `docs/topics/menubar-popover-simplification/{tasks,requirements,architecture,ux/menubar}.md`，核对实现者本轮测试清单与失败日志记录，并在隔离临时 HOME 中独立构建并运行定向 XCTest（含解锁后重跑全部 11 条窗口激活/焦点类用例）。
- **Reviewed state：** 分支 `t3/menubar-popover-simplification`，HEAD `6e09ea43dbf3bf0f68cf7fa25ce7df984702b514`，`git diff HEAD -- apps/macos`（11 个文件），内容指纹 `495e2b1182ff29f716c2523662c9353e501f32f1`。未触碰 `prototype/` 与仓库任何文件。
- **专项核查结论：**
  1. **正确性与旧偏好兼容：** 固定 420 pt 在首开、重开、同窗切入/返回 Health 与 Provider 切换页及设置变更后全部生效；`apps/macos/AgentDeckApp/` 中无残留 `isNarrow`/`narrowWidth`/`AGENTDECK_TEST_WIDTH` 分支或 280 专用死代码（`HealthActionLayout` 的 `width < 320` 为通用窄容器折行保护，`CreditsPlacement.width = 256` 为飞出层自身宽度）。按 `architecture.md`，App 从未持久化宽度偏好键，运行时采用行为兼容（无输入或旧 `AGENTDECK_TEST_WIDTH=280` 均直接取常量 420，不读写或清理偏好域，保留其他合法键）。
  2. **测试删除与迁移核查：** 除 `MPS-T2-R1-F1`（删除 `testWideRawQuotaPlanLeavesOnlyReadTimeVisibleAt280Points` 丢失长套餐下读取时间可见性保护）和 `MPS-T2-R1-F2`（`testQuotaSignInWrapsWholeItemsAndKeepsThemWithinTheCard` 未适配 420 pt 折行输入）外，其余 17 项改名/迁移用例均仅移除 280 重复循环并保留了 420 pt 有效覆盖。另注：`testQuotaIdentityCardsRenderAt420PointsInBothLanguagesAndThemes` 移除了 `if width == 280` 下的 `XCTAssertFalse(joined.contains(longMailbox))`，经实测 `longMailbox` 在 11 pt SF 字体下宽约 322 pt，加标签与图标后英文 447 pt、中文 425 pt 均超 372 pt 内宽，现有 `measured.width <= inner + 1` 与单行 `avery... .org` 断言已可捕获尾截断、折行与卡片撑宽（修复上述发现时可顺手恢复该否定断言；另有两处不影响行为的微小残留：`MenuBarRows.swift:292` 的 `StatGrid` 注释仍提及两列排列，`HealthDisclosureAccessibilityTests.swift:124` 分隔线像素探针仍采样 `x = 279` 而非 `419`，不记为阻塞发现）。
  3. **实现者报告的 11 条激活/焦点类失败用例逐条判定与解锁后重跑：**
     - 逐条读码并核对实现者首轮失败日志与断言行号后确认，11 条失败全部发生在窗口激活/主窗口（`isKeyWindow` / `NSApp.isActive`）前置断言处，原因确为当时系统锁屏前台为 `com.apple.loginwindow`，与本次宽度改动无关：
       - `MenuBarPanelTests/testClosingPopoverResetsTheSessionFocusOutline`（原失败于 `MenuBarPanelTests.swift:1136` `waitForKeyWindow`）→ 解锁后重跑 **Passed**（6s）
       - `MenuBarPanelTests/testEachSessionFocusKeyShowsTheOutlineAfterMouseInput`（原失败于 `1136` `waitForKeyWindow`）→ 解锁后重跑 **Passed**（13s）
       - `MenuBarPanelTests/testEscapeDismissesTheHintBeforeClosingTheSessionDetail`（原失败于 `1479` `XCTAssertTrue(opened.window.isKeyWindow)`）→ 解锁后重跑 **Passed**（5s）
       - `MenuBarPanelTests/testForeignWindowReturnDoesNotShowTheSessionFocusOutline`（原失败于 `1136` `waitForKeyWindow`）→ 解锁后重跑 **Passed**（4s）
       - `MenuBarPanelTests/testOpenDetailUsesRefreshedRowAndOutlivesItsPlaceInRecent`（原失败于 `1288` `XCTAssertTrue(opened.window.isKeyWindow)`）→ 解锁后重跑 **Passed**（7s）
       - `MenuBarPanelTests/testRecentRowAndBackHandleReturnAndSpaceAfterFocusMoves`（原失败于 `1208` `XCTAssertTrue(opened.window.isKeyWindow)`）→ 解锁后重跑 **Passed**（18s）
       - `MenuBarPanelTests/testResetDetailsKeepTheSameWindowThroughATriggerClick`（原失败于 `1136` `waitForKeyWindow`）→ 解锁后重跑 **Passed**（5s）
       - `MenuBarPanelTests/testSessionKeyboardFocusDrawsOutlinesAfterMouseInput`（原失败于 `1136` `waitForKeyWindow`）→ 解锁后重跑 **Passed**（7s）
       - `MenuBarPanelTests/testSessionMouseFocusDoesNotDrawOutlines`（原失败于 `1136` `waitForKeyWindow`）→ 解锁后重跑 **Passed**（7s）
       - `MenuBarPanelTests/testWindowMonitorDismissesHintsOnMouseDownAndEscape`（原失败于 `1445` `XCTAssertTrue(opened.window.isKeyWindow)`）→ 解锁后重跑 **Passed**（7s）
       - `MenuBarViewModelTests/testDateEventsInvalidateRenderedSurfacesWithoutRefreshOrFilterChanges`（原失败于 `MenuBarViewModelTests.swift:268` `frontmost=com.apple.loginwindow, active=false, key=false`）→ 解锁后重跑 **Passed**（19s）
- **证据命令与退出码（均在分支 `t3/menubar-popover-simplification`、HEAD `6e09ea43dbf3bf0f68cf7fa25ce7df984702b514`、`apps/macos` diff 指纹 `495e2b1182ff29f716c2523662c9353e501f32f1` 下执行）：**
  1. `git diff --check HEAD -- apps/macos` → 退出码 `0`（无空白/换行错误）。
  2. `git diff HEAD -- apps/macos | git hash-object --stdin` → 退出码 `0`，输出 `495e2b1182ff29f716c2523662c9353e501f32f1`。
  3. 隔离定向 XCTest 第一轮（`HOME`/`CFFIXED_USER_HOME`/`AGENTDECK_TEST_HOME`/`TEST_RUNNER_AGENTDECK_TEST_HOME` 指向私有临时目录，`-derivedDataPath` 独立，覆盖 `HealthDisclosureAccessibilityTests/testAdjacentExpandedRowsLeaveSpaceOnBothSidesOfSecondTitleAt420Points`、`ProviderSwitchRenderingTests`、`ProviderSwitchPopoverTests`、`DesktopPreferencesTests` 以及 `MenuBarChromeTests`/`MenuBarPanelTests`/`MenuBarViewModelTests` 全部 33 个被改动非激活方法；开始时锁屏 `CGSSessionScreenIsLocked=1`，运行尾段已解锁）：`xcodebuild ... test` → 退出码 `0`，`xcrun xcresulttool get test-results tests` 实测 `Passed: 71, Failed: 0, Skipped: 0`。退出时已通过 `scripts/unregister-macos-bundles.sh` 注销临时目录内构建产物并清理临时目录。
  4. 隔离定向 XCTest 第二轮（解锁自查确认 `CGSSessionScreenIsLocked: nil`、`frontmost: com.google.Chrome`，私有临时目录隔离重跑实现者清单中的全部 11 条窗口激活/焦点类用例）：`xcodebuild ... test` → 退出码 `0`，`xcrun xcresulttool get test-results tests` 实测 `Passed: 11, Failed: 0, Skipped: 0`（11 条均有实际执行记录并通过）。退出时已通过 `scripts/unregister-macos-bundles.sh` 注销临时目录内构建产物并清理临时目录。
- **未覆盖范围：**
  - 系统辅助功能（VoiceOver 等）与 Tab 键盘导航依项目常设禁令未执行（`ProviderSwitchPopoverTests/testKeyboardInActiveProductionPopover` 属此类，跳过或未纳入验收均不计缺口）。
  - 本轮评审按定向验证规则仅运行 71 条改动/新增关联用例及 11 条激活/焦点类用例，未重跑任务 2 七组选择器中其余未改动用例的全集及全量 macOS/Go 套件；完整回归留待修复 `MPS-T2-R1-F1` 与 `MPS-T2-R1-F2` 并复评 PASS 后由收口或 CI 覆盖。
  - 独立签名验收 App（`run-macos-acceptance-app.sh`）空域与多语言外观矩阵属于任务 5 `native-acceptance`，不在任务 2 验收边界内。

## Round 2 — 2026-12-20

### 📋 任务评审

📊 综合评分：10/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

无新增问题。

#### 🟡 建议改进

无新增发现。

#### 🟢 优点

- 真实宿主测试覆盖无宽度输入和旧 `AGENTDECK_TEST_WIDTH=280` 两种首开和重开路径。在 Health 与 Provider 同窗切页时，分别测量 AppKit 宿主和 SwiftUI 根视图的 420 pt 宽度，并比较六项已知偏好的持久化键值。
- 菜单、长名、额度百分比、飞出层、列表限高和标题优先级沿用原 420 pt 路径。定向套件覆盖双语和浅深外观，Provider 窗口激活及搜索焦点断言均实际通过。

#### 📝 总结

- 第 2 轮冷上下文独立复评由 Codex harness 的 GPT-6.2 Sol（high）执行。对照需求、架构、任务 2 完成条件及上轮发现，审阅了 `apps/macos/` 中四个产品文件和七个测试文件的全部候选差量，并在隔离 XCTest 宿主执行定向回归和局部产品变异。
- HEAD 为 `5a50cf7cf1053c9974af53f79122c4c4e575310f`。与上轮 HEAD 之间的提交在 `apps/` 下无差量。候选与变异恢复后的 `git diff HEAD -- apps | git hash-object --stdin` 均为 `077ce2502ac527c99ee50422e405f1def650d64b`。
- 两条上轮发现均关闭。候选的七组选择器经定向复跑累计 294 项通过，1 项按默认配置跳过。两处变异触发对应断言，变异文件已逐字节恢复。

#### 上轮发现处置

- **MPS-T2-R1-F1（P2）— CLOSED。** `apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift:3256` 固定时钟，在 420 pt 的渲染图中验证长原始套餐保留前缀、裁去尾标记，并以连续词序匹配完整读取时间。将 `apps/macos/AgentDeckApp/MenuBarPanelViews.swift:1726` 的读取时间优先级从 2 改为 -2 后，OCR 仍识别到套餐前缀和截断文本，但缺少 `read 5 minutes ago`，用例在 3281 行失败。
- **MPS-T2-R1-F2（P3）— CLOSED。** `apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift:4196` 保留 304 pt 单行对照，并以 428 pt 明细触发 372 pt 内宽的折行，明确断言丢弃索引 3 的分隔符、末项原点为 `(0, 15)`、内容不重叠且不越界。将 `apps/macos/AgentDeckApp/MenuBarPanelViews.swift:2563` 的折行条件改为只比较当前项的宽度后，用例在 4205、4206、4207、4210 行失败。结果宽度为 428 pt、分隔符仍在，末项留在 `(298, 0)`。

#### 验证命令与结果

以下 `t5_xctest` 沿用 `tasks.md` 的定向 XCTest 配方，使用临时宿主、临时派生数据、关闭并行和签名，并用仓库的 bundle 注销脚本清理本轮产物。保留测试退出码，从 `xcresult` 回收实际执行数。

```bash
AGENTDECK_MACOS_BUILD_DIR="$review_root/preflight" AGENTDECK_APP_CONFIGURATION=Debug bash scripts/build-macos-app.sh

t5_xctest AgentDeckAppTests/MenuBarChromeTests AgentDeckAppTests/MenuBarPanelTests \
  AgentDeckAppTests/MenuBarViewModelTests AgentDeckAppTests/ProviderSwitchRenderingTests \
  AgentDeckAppTests/ProviderSwitchPopoverTests AgentDeckAppTests/DesktopPreferencesTests \
  AgentDeckAppTests/HealthDisclosureAccessibilityTests/testAdjacentExpandedRowsLeaveSpaceOnBothSidesOfSecondTitleAt420Points \
  -skip-testing:AgentDeckAppTests/MenuBarPanelTests/testEachSessionFocusKeyShowsTheOutlineAfterMouseInput

t5_xctest AgentDeckAppTests/DesktopPreferencesTests/testRealHomeAndForeignPrefixesNeverReachAnAcceptanceClock

t5_xctest AgentDeckAppTests/MenuBarChromeTests/testWideRawQuotaPlanTruncatesWithoutClippingReadTimeAt420Points \
  AgentDeckAppTests/MenuBarChromeTests/testQuotaSignInWrapsWholeItemsAndKeepsThemWithinTheCard
```

- Debug 前置构建退出 0。
- 七组选择器首轮退出 65，293 通过、1 失败、1 跳过。分组通过数为 Chrome 113、Panel 51、ViewModel 92、Provider 渲染 4、Provider 弹窗 7、偏好 25、Health 1。首轮把进程 `HOME` 和 AgentDeck 夹具设为同一个临时目录，使 `testRealHomeAndForeignPrefixesNeverReachAnAcceptanceClock` 误把合法夹具作为应拒绝的输入。原型导出用例 `testPrototypeCaseRenderings` 因未设置导出参数而跳过。含 Tab 键事件的会话焦点用例按限制排除，系统辅助功能未执行。
- 偏好用例将进程 `HOME` 和 AgentDeck 夹具改为两个独立临时目录后复跑，退出 0，1 通过、0 失败、0 跳过。以上两次候选运行合计确认 294 个唯一用例通过。
- 变异轮退出 65，0 通过、2 失败、0 跳过。两个用例均进入 XCTest 执行并触发上述断言。所有三次 `xcrun xcresulttool get test-results summary` 均退出 0。
- 变异后对原文件执行 `cmp`，退出 0。恢复后的候选指纹与入口一致。
