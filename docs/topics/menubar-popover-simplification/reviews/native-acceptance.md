---
status: active
topic: menubar-popover-simplification
subject: native-acceptance
---

# native-acceptance 任务评审

## Round 1 — 2026-12-20

## 📋 任务 5 `native-acceptance` 独立冷评审

### 评审者与模型

- 角色：独立冷评审者（Reviewer），只读评审；未修改仓库内任何文件，未执行 commit、push、Beads 或 CEv1 写入。
- 实际运行模型与档位：Gemini Neon（High 档位，经 Antigravity 运行时执行）。

### 对象与四个指纹

- 专题与任务：`menubar-popover-simplification` / 任务 5 `native-acceptance`（依据 `docs/topics/menubar-popover-simplification/tasks.md`、`ux/menubar.md`、`requirements.md`）。
- 工作树分支与基线：`t3/menubar-popover-simplification`，`HEAD` = `042f5bfd`（任务 1–4 已提交，当前仅工作区 4 处未提交修改）。
- 开始与结束两次指纹核对结果：**全部一致**。

| # | 候选部分 | 预期 / 开始指纹 | 结束指纹 | 核对结果 |
| --- | --- | --- | --- | --- |
| 1 | 测试改动（`apps/macos/AgentDeckAppTests/ProviderSwitchPopoverTests.swift`，+309/−26，无生产改动） | `d3a84624b1426165b43b1c098b59b2e2dd78249a` | `d3a84624b1426165b43b1c098b59b2e2dd78249a` | 一致 |
| 2 | 稳定规格（`docs/specs/cli-design.md`、`docs/specs/cli-manual.md`） | `534808d9e9fdcce8a4a877313ef701d0941b3758` | `534808d9e9fdcce8a4a877313ef701d0941b3758` | 一致 |
| 3 | 任务文档（`docs/topics/menubar-popover-simplification/tasks.md`） | `81dbcd957e70b8c6ffb63d1787ea34d56dee1984` | `81dbcd957e70b8c6ffb63d1787ea34d56dee1984` | 一致 |
| 4 | 实机与覆盖证据目录（`native-acceptance.md`、`screenshots/`、`xctest-attachments/`、`ax/`、`coverage/` 全文件 SHA-256 聚合） | `573384db487fa8915d8352464a6e6e03a32a0606` | `573384db487fa8915d8352464a6e6e03a32a0606` | 一致 |

### 评审方法

1. 只读审阅 `ProviderSwitchPopoverTests.swift` 全文及 diff、相关原生视图与测试夹具（`MenuBarSurfaceView.swift`、`MenuBarItemController.swift`、`ProviderSwitchPickerView.swift`、`MenuBarChromeTests.swift`、`MenuBarViewModelTests.swift`、`AppTestFixtures.swift`）。
2. 只读审阅 `tasks.md`、`requirements.md`、`ux/menubar.md` 及两份稳定规格 diff，执行 `/usr/local/bin/python3.14 scripts/check-docs.py` 与 `git diff --check HEAD`，并全局检索两份规格中残留的 `280`、`footer`、`summary`、`页脚`、`摘要`、`宽度` 等词条。
3. 审阅外部证据 `native-acceptance.md`、`readings.txt`、`coverage/summary.md`、`coverage/selected-readings.md`、`coverage/mutations.md`、`coverage/diagnostic-pointer*.txt`，核对 `ax/` 导出中的滚动坐标与设置页控件，并抽查实机截图与 XCTest 附件 PNG 的像素尺寸及画面内容（未启动验收 App、未操作屏幕窗口或移动真实光标）。
4. 在独立临时副本中逐字执行 `tasks.md` 的 `t5_xctest` 16 项命令块；在还原干净源码后复用构建产物连续执行两遍 `ProviderSwitchPopoverTests` 整类；在临时副本中实施 9 项独立变异验证（覆盖全部 7 项指定变异，另加「无旧 ID 的失败态摘要」与「长 Provider 强制单行」2 项）；结束后按精确路径运行 `scripts/unregister-macos-bundles.sh` 注销临时产物并删除全部临时目录。

### 测试判断

1. **真实 `NSPopover` 宽测与截图**：
   - `Fixture(model:..., measuresContentSize: true)` 向 `MenuBarItemController` 注入真实的 `NSPopover()` 并通过 `button.performClick(nil)` 实际展示弹窗。
   - `recordCell`（`ProviderSwitchPopoverTests.swift:881-897`）在每一测点同格校验 `popover.isShown`、同一窗口（`hosting.window === window && page.window === window`），并直接断言四组实测宽度：`popover.contentSize.width == 420`（±0.01）、`hosting.bounds.width == 420`（±0.5）、`NSHostingController.sizeThatFits == 420`（±0.5）、当前页 `NSScrollView.bounds.width == 420`（±0.5），同步调用 `assertNoSummary` 并输出 `A9 width | ...` 日志与 `XCTAttachment` PNG（840×1520 px）。
   - 5 个启用 `measuresContentSize: true` 的用例在 16 项运行中共产出 64 格（空偏好 3 + 缺省/280 往返 16 + 正常四组 12 + 失败/长名/额度/Health 四组 28 + 指针路径 5），全部实测为 `420.0 / 420.0 / 420.0 / 420.0`。
   - Health 页宽度变异（`HealthDetailView` 设为 360 pt）在 `testEmptyPreferencesFirstOpenMeasuresMainProviderAndHealth` 第 307 行以 `360.0 != 420.0` 立即失败，证明子页 `NSScrollView` 视口宽度确被实测而非只测外框。
2. **四组语言外观下的失败态与长名称**：
   - `testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances` 遍历 `["en", "zh-Hans"] × ["light", "dark"]` 四组，逐格在真实 `NSPopover` 中渲染并断言：长名确认、长名切换失败（像素墨迹带数校验真实换行、动作按钮可见且启用）、首次读取失败（独立错误态、`freshnessText == nil`、Retry 与 Health 可见）、保留读数刷新失败（保留读数与完整数据时间、Retry 与 Health 可见）、额度缺失（`quotaNoWindows` + `quotaReasonNeverProbed`）、Health 告警（像素级采样 6 pt 告警点）及 Health 详情与返回；末尾校验 `recorded` 列表恰好覆盖全部 28 格（4 × 7），跳过任意一格会被第 405 行断言拦截。
   - **发现的缺口（见 `MPS-T5-R1-F2`）**：失败格的「无摘要」检查仅依赖 `assertNoSummary()` 对旧标识 `provider-picker.summary` 与旧版本文案的否定，未校验底部页脚区域是否只有 `health.entry`，也未在保留失败格断言已发布路由名（`trusted-codex` / `trusted-claude`）或摘要文案缺席。实测在失败态注入无旧 ID 的 `Text("Providers: Codex · trusted-codex")` 时，该用例以退出码 0 逃逸通过。
3. **进程内合成指针路径与返回后滚动位置**：
   - `Fixture.click(screen:tracksMouse:)` 构造绑定到 `controller.shownPopoverWindow` 的 `NSEvent.mouseEvent`（`mouseMoved` / `leftMouseDown` / `leftMouseUp`），断言 `window === hosting.window`、`hosting.bounds.contains(...)` 与 `event.window === window`，通过 `NSApp.sendEvent` / `NSApp.postEvent` 仅向测试自身弹窗投递事件，不移动真实光标，也不直接调用 SwiftUI action。
   - 合成点击落空变异（将点击点改到弹窗内空白角 `(2, 2)`）导致后续目标等待超时并在第 926 行失败，证明流程确实由合成鼠标命中驱动。
   - 滚动位置由测试直接滚动实际 `NSClipView` 并读回 `clip.bounds.origin`，进入 Provider → 选中候选 → 取消 → 返回后实测 `restored.contentView.bounds.origin`（日志实测 `0.0 -> 120.0 -> 120.0`），归零变异在第 448 行以 `0.0 != 120.0` 失败，取消失效变异在第 441 行失败。
4. **用例稳定性与隔离**：
   - 偏好域：使用独立 `UUID` 套件并在 `defer` 清理；空偏好用例首尾断言套件为空；`AGENTDECK_TEST_WIDTH`、`AGENTDECK_TEST_LOCALE`、`AGENTDECK_TEST_APPEARANCE` 均在 `defer` 恢复。
   - 不依赖真实光标位置与执行顺序；在本次前台会话中，`ProviderSwitchPopoverTests` 整类两遍（13/13、13/13）及 16 项定向运行（16/16）均无失败、无跳过，包括 `testTypedFailureRetryAndFailedReadbackKeepTrustedRoute` 三轮均一次通过。
   - **发现的稳定性缺陷（见 `MPS-T5-R1-F1`）**：`testPointerCancelReturnRestoresFiltersAndScrollThenOpensHealthAndRetries`（第 417–426 行）调用 `NSApp.setActivationPolicy(.regular)` 与 `NSApp.activate(ignoringOtherApps: true)` 并以硬等待断言 `NSApp.isActive` 及 `NSApp.keyWindow === window && window.isKeyWindow`，直接依赖桌面屏幕焦点与前台激活，在无头/锁屏/非前台运行时会硬失败。

### 任务文档判断

- **命令块与选择器一致性**：`tasks.md` 任务 5 命令块列出 16 个选择器，全部在 `apps/macos/AgentDeckAppTests/` 中存在精确同名方法；逐字照抄 `tasks.md` 的 `t5_xctest` 定义与 16 项命令块可在临时副本中直接执行，实际执行数 = 16，通过 = 16，失败 = 0，跳过 = 0。
- **覆盖层级标注准确性**：
  - 任务 5 正文已如实区分「真实 `NSPopover`、单独渲染的视图及视图模型」三层。
  - 表中第 7 行明确标出渲染测试为 en/light 与 zh-Hans/dark 两组、视图模型另验失败状态；第 9 行明确标出为单独渲染 420 pt 额度区域；其余 11 行（含 3 个新增用例与 2 个扩展用例）均为真实 `NSPopover` 宿主用例；第 14 行明确独立签名验收 App 覆盖空态与启动边界，有长名/失败/额度快照的场景由注入宿主覆盖。
  - 未发现 `tasks.md` 将未覆盖项写成已覆盖的情况。

### A9 对照表与实机证据核查

#### 实机证据文档如实性

- 抽查 `A-empty-first-main.png`、`A-empty-status-menu.png`、`A-empty-settings-general.png`、`B1-zhHans-light-pre-provider-main.png`、`B1-zhHans-light-post-provider-main.png`、`B2-zhHans-dark-first-health.png`、`B4-en-dark-first-provider.png` 及全部 36 张截图尺寸：弹窗截图全部为 892×1572 px（2×，对应 446×786 pt，即 420 pt 内容 + 两侧各 13 pt 边框装饰），与 `readings.txt` 中 `popoverAX=446 hostingAX=420 windowW=446 screenshotPx=892` 完全一致。
- 截图视觉与 `ax/` 导出证实：页脚仅右下 Health 图标且无摘要；状态栏菜单与设置四页（General / Sessions / Live usage / Quota）均无宽度选项；B1–B4 指针进出 Provider 后 Codex、7天/7D、用量/Usage 保持选中，且「节律 / Rhythm」标题 y 坐标进出前后一致（zh-Hans：`592 -> 228 -> 228`；en：`591 -> 241 -> 241`；`native-acceptance.md` 将 B1 滚动前写为 591，实为 592，属 1 pt 笔误、不影响滚动保持结论）。
- 未发现把没做的写成做了：`native-acceptance.md` 如实披露 R0 首开漏采并以 Run A 补齐、未在实机伪造失败/长名/额度快照、系统辅助功能与 Tab 导航登记为未执行。
- 两项需知悉的文档口径差异（不构成仓库缺陷）：
  1. `native-acceptance.md` 成稿于补强 3 条新用例之前，其第 2 节和第 5 节反映的是旧 13 项快照；后续 16 项 64 格实测记录在 `coverage/summary.md` 与 `coverage/selected-readings.md`。
  2. `native-acceptance.md` 第 2.1 节 #13 与第 5 节将 `MenuBarChromeTests/testKeyboardAndNativeRefreshActionsKeepTheirQuotaAuthorityOnRetry` 误记为「独立视图」，实际源码（`MenuBarChromeTests.swift:613`）挂载的是 `ProviderSwitchPopoverTests.Fixture`（真实 `NSPopover`），属低估而非夸大。

#### A9 逐格对照表（综合实机观察 + 16 项 XCTest）

| A9 测点 | 实机观察 | 用例与覆盖层级 | 仍无覆盖 / 边界 | 结论 |
| --- | --- | --- | --- | --- |
| 空偏好首开宽度 420（主 / Provider / Health） | Run A：446 / 420，含截图 | `testEmptyPreferencesFirstOpenMeasuresMainProviderAndHealth`（真实 `NSPopover`，3 格 420 + 截图 + 空域未写入） | — | 已覆盖 |
| 旧 `AGENTDECK_TEST_WIDTH=280` 与无覆盖：首开 / 重开 / 子页 420 及偏好保持 | B1–B4 四组 280 输入首开/重开/子页 446/420；R0 仅重开 | `testFixedWidthOnOpenAndReopenPreservesPreferencesWithAndWithoutLegacy280`（真实 `NSPopover`，16 格 420 + 截图 + 6 项偏好保持） | — | 已覆盖 |
| 无 280 宽度选项（状态栏菜单与设置页） | Run A：状态栏菜单与设置四页均无宽度选项，留图与 AX | 历史任务 1/2 原型与偏好测试（本轮 16 项未重复测设置 UI） | — | 实机已观察 |
| 同格直读 `NSPopover.contentSize.width` + SwiftUI 根 / 子页宽度并留图 | 进程外仅测外窗 AX 446 / 承载视图 AX 420 + 截图 | 5 个真实 `NSPopover` 用例共 64 格，均直读 `contentSize` / `hosting` / `sizeThatFits` / `pageScroll` = 420.0 并附 840×1520 PNG | — | 真实弹窗已全覆盖 |
| 四组语言外观：正常态主面板 / Health（无告警）/ Provider 确认与路由标签 | B1–B4（空态，含安装告警） | `testProductionLayoutAndRouteLabelsAt420AcrossLanguagesAndAppearances`（真实 `NSPopover`，12 格 420 + 截图 + 无摘要 + 无告警点 + 路由/凭据/方式） | — | 已覆盖 |
| 四组语言外观：长 Provider 与长凭据换行、动作可达、无摘要 | 无（按前提由注入宿主覆盖） | `testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances`（真实 `NSPopover`，四组 × 确认/失败 8 格，像素换行 + 按钮可达 + 420 + 截图）；`testLongProviderAndCredentialRemainReadableWithoutFooterSummary`（单组补测关闭与返回） | 长额度计划/窗口名由任务 2 独立视图用例覆盖，不在本轮 16 项真实弹窗内 | Provider/凭据已覆盖；长额度名仅独立视图既有证据 |
| 四组语言外观：刷新失败且保留读数（读数/时间/Retry/Health 可见、失败态无摘要） | 无（按前提由注入宿主覆盖） | `testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances`（真实 `NSPopover`，四组 `retained failure`）；`testTypedFailureRetryAndFailedReadbackKeepTrustedRoute`（真实 `NSPopover`，单组读回失败）；`testRefreshFailureAndFirstUseRenderAt420PointsInBothLanguagesAndThemes`（独立视图 2 组）；`MenuBarViewModelTests` 2 项（视图模型） | 失败格无摘要断言在无旧 ID 回归时逃逸（`MPS-T5-R1-F2`） | **有缺陷（FAIL）** |
| 四组语言外观：首次读取失败（独立错误态、无成功时间、Retry/Health 可见、失败态无摘要） | 无（空 HOME 为空态而非读失败；按前提由注入宿主覆盖） | `testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances`（真实 `NSPopover`，四组 `first failure`）；`testRefreshFailureAndFirstUseRenderAt420PointsInBothLanguagesAndThemes`（独立视图 2 组）；`MenuBarViewModelTests` 1 项（视图模型） | 同受 `MPS-T5-R1-F2` 无旧 ID 摘要断言缺口影响 | **有缺陷（FAIL）** |
| 四组语言外观：额度缺失与提示 | 无（空 HOME 未开启额度探测；按前提由注入宿主覆盖） | `testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances`（真实 `NSPopover`，四组 Codex `never_probed`）；`testMissingFailureAndAttributionRowsAreQuietInBothClients`（独立 `QuotaPanelView` 420，Codex + Claude × 四组 × 8 状态） | 真实弹窗内仅注入 Codex 单端 `never_probed`（双端全状态由独立视图覆盖） | 已覆盖（分层组合） |
| 四组语言外观：Health 提醒（提醒点、详情、返回） | Run A、B1–B4（四组均实机见安装告警点、详情与返回） | `testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances`（真实 `NSPopover`，四组告警点像素断言 + 详情 + 返回）；`testWarningHealthAndMultipleTargetsSurvivePickerReturn`（单组进出 Provider 保持） | — | 已覆盖 |
| 指针进入 Provider、确认、取消、返回、筛选与滚动恢复、Health 与重试 | A、B1–B4（四组真实指针进出 Provider 与 Health；B1–B4 实证筛选与滚动保持；无确认/取消/重试） | `testPointerCancelReturnRestoresFiltersAndScrollThenOpensHealthAndRetries`（真实 `NSPopover`，单组 en/系统，进程内合成左键，滚动 `0->120->120`，零切换写入，5 格 420 + 截图）；`testPendingReopenAndAcceptedReadbackKeepExactClaudeTarget`（真实 `NSPopover` 上下文恢复）；`testKeyboardInActiveProductionPopover`（真实 `NSPopover` Escape 取消/返回） | 1）指针用例硬依赖前台激活与 key window（`MPS-T5-R1-F1`）；2）指针确认/取消/重试仅跑单语言外观，且指针退出 Health 走底栏 `health.entry` 切换而非顶栏「返回」（顶栏返回已由实机四组指针覆盖） | **有缺陷（FAIL）** |
| 仅浏览/重开不追加数据或额度请求 & ⌘R / 原生按钮 / 指针刷新权限 | 未测 | `testOpenBrowseAndReturnDoNotRequestDataOrQuota`（真实 `NSPopover`）；`testKeyboardAndNativeRefreshActionsKeepTheirQuotaAuthorityOnRetry`（真实 `NSPopover`） | 实机未测 ⌘R（由注入宿主真实弹窗覆盖） | 已覆盖 |
| 系统辅助功能（VoiceOver 等）与 Tab 键盘导航 | 未执行 | 未执行 | 按项目常设规则永不验收，登记为未执行 | 未执行（符合前提） |
| 装配后同轮额度与刷新实测 / Widget 各尺寸 / CLI 窄终端 | 不在本任务 | 分别归版本契约 A8/A9 及既有独立证据 | 不在本任务范围 | 按边界排除 |

#### 完成条件判断

- L3 所需实机证据与 16 项定向通过均已具备，系统辅助功能与 Tab 导航按规则记为未执行；但因 `ProviderSwitchPopoverTests` 存在两项待收口 P2 缺陷（前台焦点硬依赖、失败态无摘要断言对无旧 ID 摘要逃逸），本轮尚不满足通过条件。

### 规格逐处判断

执行 `/usr/local/bin/python3.14 scripts/check-docs.py` 返回 `Document structural checks passed; no semantic PASS or CE gate is certified.`，锚点与交叉引用完好；`git diff --check HEAD` 退出 0；全篇搜索无残留 `280` 或菜单栏旧页脚/旧摘要说法；改动中未暴露任何内部键名。

| 文件与位置 | 改动内容 | 与已提交实现/原型核对 | 结论 |
| --- | --- | --- | --- |
| `docs/specs/cli-design.md:850` | Antigravity 节将「menu-bar provider footer and switcher stay two-client」改为「The Provider switcher in the menu-bar header is for Codex and Claude only.」 | 与任务 3 移除底栏摘要、保留顶栏两客户端切换一致 | 准确 |
| `docs/specs/cli-design.md:3269` | 历史准备计数换行去掉「including at 280 points」，改为「The file count stays together if the status wraps.」 | 与 `MenuBarViewModel.historyPreparationText` 用不换行空格（`\u{00A0}`）拼接计数一致 | 准确 |
| `docs/specs/cli-design.md:3326` | 客户端筛选全名去掉「at 280 and 420 points」，改为「The menu-bar client filter shows the full names All, Codex, Claude, and Antigravity.」 | 与 `MenuBarClientFilters` 420 pt 固定宽实现一致 | 准确 |
| `docs/specs/cli-design.md:3349-3360` | Menu-bar surface 改为页脚仅有右侧 Health 控件、弹窗固定 420 points 宽；保留顶栏 Provider 搜索页、返回恢复上下文及独立状态语义 | 与 `MenuBarGeometry.width = 420`、`HealthFooterView` 与 `ux/menubar.md` 一致 | 准确 |
| `docs/specs/cli-design.md:3423` | Schema-ahead 原因展示表面去掉「Provider summary」，保留不可用面板正文与只读 Provider 切换页 | 与 `MenuBarSurfaceView`、`ProviderSwitchPickerView` 一致 | 准确 |
| `docs/specs/cli-manual.md:140` | 两端 Provider 边界去掉菜单栏 Provider 页脚，改为「菜单栏顶栏的 Provider 切换只覆盖 Codex 和 Claude。」 | 与实现及 `cli-design.md` 一致 | 准确 |
| `docs/specs/cli-manual.md:1583-1590` | 菜单栏表面注明弹窗固定 420 点、通知条可打开「运行状况」、页脚仅有右下「运行状况」入口、顶栏 Provider 按钮在同窗打开两客户端切换页 | 与实现及原型一致；第 1596–1609 行刷新触发规则、Widget 节与 CLI 窄终端说明均未误改 | 准确 |

### 发现

#### MPS-T5-R1-F1（P2）：指针路径回归用例硬依赖桌面激活与 key window，违反稳定性要求

- **位置**：`apps/macos/AgentDeckAppTests/ProviderSwitchPopoverTests.swift:417-426`
- **证据**：
  - `testPointerCancelReturnRestoresFiltersAndScrollThenOpensHealthAndRetries` 在测试体内执行：
    - `NSApp.setActivationPolicy(.regular)`
    - `NSApp.activate(ignoringOtherApps: true)`
    - `try await wait { NSApp.isActive }`
    - `window.makeKeyAndOrderFront(nil)`
    - `try await wait { NSApp.keyWindow === window && window.isKeyWindow }`
  - 同文件第 548–560 行的 `testKeyboardInActiveProductionPopover` 已因隔离测试宿主在后台/无头/非前台桌面下无法保证激活或持焦而显式使用 `XCTSkipUnless`；而本用例直接硬等待 `NSApp.isActive` 与 `window.isKeyWindow`（3 秒即以 `XCTUnwrap` 失败），既会抢夺桌面焦点，又会在锁屏、无头或用户切换窗口的并发环境下稳定失败（测试作者预跑日志 `diagnostic-pointer1.txt` 亦在第 426 行出现过该失败）。该用例属于 `ProviderSwitchPopoverTests`，会随任务 2/3/4/5 与整类测试一起执行。
- **建议**：
  - 移除对前台桌面激活的硬依赖：先验证在 `keylessAnchor: true` + `orderFrontRegardless()` 条件下，不调用 `NSApp.activate(ignoringOtherApps: true)`、不等待 `NSApp.isActive` / `isKeyWindow`，直接向测试弹窗窗口投递绑定 `windowNumber` 的鼠标事件（`window.sendEvent` 或 `NSApp.sendEvent`）即可稳定触发全部控件并在失焦状态下通过；若 macOS SwiftUI 按钮确需窗口为 key 才能响应鼠标事件，则须与 `testKeyboardInActiveProductionPopover` 保持一致的前提处理并记录清楚，而非以无保护硬失败污染非前台回归。

#### MPS-T5-R1-F2（P2）：失败态「无摘要」断言仅查旧标识与旧版本文案，无法拦截无旧 ID 的页脚摘要回归

- **位置**：`apps/macos/AgentDeckAppTests/ProviderSwitchPopoverTests.swift:355-378, 752-756`
- **证据**：
  - `Fixture.assertNoSummary` 仅断言 `!has(id: "provider-picker.summary")` 以及 `labels` 不包含 `"Unavailable · app is older"` / `"不可用 · 应用版本过旧"`。
  - 在 `testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances` 的四组 `first failure` 与 `retained failure` 测点中，未像 `testProductionLayoutAndRouteLabelsAt420AcrossLanguagesAndAppearances`（第 232 行）那样断言页面标签不含已发布路由名（如 `trusted-codex`），也未校验主面板底部 `MenuBarGeometry.footerHeight`（38 pt）页脚区域内除 `health.entry` 外无其他可见或可访问节点。
  - **独立变异复现**：在临时副本的 `MenuBarSurfaceView.swift` 中，于 `HealthFooterView(model: model)` 前添加条件分支：仅当 `model.refreshActionState == .failed` 时渲染 `Text("Providers: Codex · trusted-codex")`（不附带已删除的 `provider-picker.summary` 标识）。构建通过后运行 `testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances`，**用例以退出码 0 全部通过（53.324 s）**，未能检出失败态页脚摘要回归。
- **建议**：
  - 强化 `assertNoSummary()`（或在主面板及失败格补充直接断言）：校验主面板/失败态窗口底部 `MenuBarGeometry.footerHeight` 区域内相交的可访问元素仅包含 `health.entry`（左侧无占位文本或控件），并在含快照的保留失败格同时断言 `labels` 不含已发布路由名（如 `trusted-codex` / `trusted-claude`）及 `"Providers"` / `"服务商"` 摘要文案；随后以无旧 ID 失败态摘要变异复验，确认运行时断言失败。

### 变异表

在独立临时副本中单次编译通过后，逐项注入环境变量单独运行目标用例（均非编译失败）：

| # | 变异 | 目标用例 | 退出码 | 运行时断言 / 结果 | 判定 |
| --- | --- | --- | --- | --- | --- |
| 1 | 宽度改为 421 pt（`MenuBarItemController.swift` `popover.contentSize.width = 421`） | `ProviderSwitchPopoverTests/testEmptyPreferencesFirstOpenMeasuresMainProviderAndHealth` | 65 | `XCTAssertEqualWithAccuracy` 失败：`421.0 != 420.0`（第 300、303、307 行） | 杀死 |
| 2 | 失败态恢复旧摘要（带 `provider-picker.summary` 标识） | `ProviderSwitchPopoverTests/testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances` | 65 | `XCTAssertFalse` 失败（第 322 行，共 8 处） | 杀死 |
| 3 | 失败态恢复页脚摘要（不带已删除的 `provider-picker.summary` 标识，直接渲染 `Providers: Codex · trusted-codex`） | `ProviderSwitchPopoverTests/testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances` | **0** | **用例通过（53.324 s），未检出** | **逃逸（见 `MPS-T5-R1-F2`）** |
| 4 | 跳过 `zh-Hans` / `dark` 语言外观格 | `ProviderSwitchPopoverTests/testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances` | 65 | `XCTAssertEqual` 失败：实录 21 格不等于预期 28 格（第 405 行） | 杀死 |
| 5 | 返回主面板后滚动归零（`scroll.position.scrollTo(y: 0)`） | `ProviderSwitchPopoverTests/testPointerCancelReturnRestoresFiltersAndScrollThenOpensHealthAndRetries` | 65 | `XCTAssertEqualWithAccuracy` 失败：`0.0 != 120.0 +/- 1.0`（第 448 行） | 杀死 |
| 6 | 取消按钮不生效（no-op） | `ProviderSwitchPopoverTests/testPointerCancelReturnRestoresFiltersAndScrollThenOpensHealthAndRetries` | 65 | `XCTUnwrap` 失败：`Expected popover state was not reached`（第 441 行） | 杀死 |
| 7 | Health 页宽度改为 360 pt（`HealthDetailView` `.frame(width: 360)`） | `ProviderSwitchPopoverTests/testEmptyPreferencesFirstOpenMeasuresMainProviderAndHealth` | 65 | `XCTAssertEqualWithAccuracy` 失败：`360.0 != 420.0 +/- 0.5 - A9 empty preferences first open Health`（第 307 行） | 杀死 |
| 8 | 合成点击落空（将鼠标事件坐标改为弹窗内空白点 `(2, 2)`） | `ProviderSwitchPopoverTests/testPointerCancelReturnRestoresFiltersAndScrollThenOpensHealthAndRetries` | 65 | `XCTUnwrap` 失败：`Missing pointer target relay-codex · staff · wrapper`（第 926 行） | 杀死 |
| 9 | 长 Provider 强制单行（`.lineLimit(1)`） | `ProviderSwitchPopoverTests/testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances` | 65 | `XCTAssertGreaterThanOrEqual` 失败：`2 < 3 - heading and provider does not wrap`（第 800 行，共 8 处） | 杀死 |

### 测试执行数与通过数

- `tasks.md` 任务 5 逐字 `t5_xctest` 16 项定向运行（临时副本）：执行 **16**，通过 **16**，失败 **0**，跳过 **0**；64/64 格宽测均为 `content=420.0 root=420.0 page=420.0 host=420.0`；指针滚动实测 `0.0 -> 120.0 -> 120.0`。
- `ProviderSwitchPopoverTests` 整类第 1 遍（还原干净副本、独立隔离 HOME）：执行 **13**，通过 **13**，失败 **0**，跳过 **0**。
- `ProviderSwitchPopoverTests` 整类第 2 遍（还原干净副本、独立隔离 HOME）：执行 **13**，通过 **13**，失败 **0**，跳过 **0**。
- `testTypedFailureRetryAndFailedReadbackKeepTrustedRoute` 在以上三轮中均首次通过，未发生偶发失败。
- 文档结构检查（`scripts/check-docs.py`）：通过；`git diff --check HEAD`：通过。
- 临时构建产物已通过 `scripts/unregister-macos-bundles.sh` 注销，临时工作树副本、临时 XCTest 根与日志目录均已删除并确认不存在。

### 未执行项

- 系统辅助功能（VoiceOver 等）：未执行（项目常设规则）。
- Tab 键盘导航：未执行（项目常设规则）。
- 实机验收副本上的失败态、长名称与额度快照：未执行（无法在不伪造的前提下于空 HOME 验收副本构造，按任务节安排由注入宿主 XCTest 覆盖）。
- 装配后的同轮额度与刷新实测：未执行（归版本契约 A8、A9 联合验收，不在本任务）。
- Widget 各支持尺寸与 CLI 窄终端：本轮未重跑（按任务节沿用各自既有独立证据）。

### 评分

- **8.0 / 10**（稳定规格与任务文档收口准确、实机证据诚实且 64 格宽测与 8/9 项变异扎实，扣分项为新增指针用例硬依赖前台激活焦点 `MPS-T5-R1-F1` 与失败格无摘要断言对无旧 ID 回归逃逸 `MPS-T5-R1-F2`）。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-23

### 评审者与模型

- 角色：独立冷复评者（Reviewer，第 2 轮），只读。
- 实际运行模型：Claude Opus 5.5（`claude-opus-5-5`），经 Claude Code 运行，派发档位 high。第 1 轮评审者为 Antigravity 上的 Gemini Neon；修复作者为 Codex `gpt-6.2-sol`（high）。
- 结论：**PASS，评分 9.0/10**。两项 P2 都已关闭，修复没有带来新问题。

### 指纹核对

| # | 候选部分 | 预期 | 开始 | 结束 |
| --- | --- | --- | --- | --- |
| 0 | `HEAD` | `042f5bfd9150509f42819af469904764d2773ad3` | 一致 | 一致 |
| 1 | 测试（`git diff HEAD -- apps`，只有 `ProviderSwitchPopoverTests.swift`） | `8eea111d59e70d9ae496ccfab18b159d10a79d42` | 一致 | 一致 |
| 2 | 稳定规格（`git diff HEAD -- docs/specs`） | `534808d9e9fdcce8a4a877313ef701d0941b3758` | 一致 | 一致 |
| 3 | 任务文档（`tasks.md`） | `81dbcd957e70b8c6ffb63d1787ea34d56dee1984` | 一致 | 一致 |

第 2、3 部分指纹没有变化，第 1 轮已判通过的规格 diff、任务文档和实机证据本轮不重审。

### 方法

1. 读第 1 轮评审全文与作者的修复证据；作者自报只作输入。
2. 读候选测试 diff 全文，重点读指针用例、`Fixture` 初始化、元素遍历、`assertNoSummary`、`click(id:label:)`、`clickRefreshButton`、`click(screen:trackingButton:)` 和 `recordCell`，对照 `MenuBarSurfaceView.swift` 的相关实现。
3. 在独立临时副本里逐字执行 `tasks.md` 任务 5 节的 `t5_xctest` 16 条命令块，再跑三遍 `ProviderSwitchPopoverTests` 整类，每遍使用新的隔离测试 HOME。
4. 另建变异副本，变异由环境变量开关、只构建一次；先跑不开变异的对照（2/2 通过），再逐项开启。另用 `TEST_RUNNER_AGENTDECK_TEST_REQUIRE_BACKGROUND_POINTER=1` 跑一次指针用例，要求每次投递时宿主都不活动、不在前台。
5. 没有跑全量套件与 Go 测试；没有读写真实状态目录、真实 App Group 或已安装的 App；没有驱动系统辅助功能，也没有测 Tab 导航。结束时按精确路径注销临时构建产物并删除临时目录。

### 测试执行数与通过数

| 运行 | 执行 | 通过 | 失败 | 说明 |
| --- | ---: | ---: | ---: | --- |
| `tasks.md` 逐字 `t5_xctest` 16 条 | 16 | 16 | 0 | 64 个测点全部为 420 pt；指针 7 次投递均为 `active=false frontmost=false key=false`；滚动 `0.0 -> 120.0 -> 120.0` |
| 整类第 1 遍 | 13 | 12 | 1 | `testKeyboardInActiveProductionPopover` 在第 575 行失败：未到达预期弹窗状态 |
| 键盘用例单独复跑 | 1 | 1 | 0 | — |
| 整类第 2 遍 | 13 | 12 | 1 | `testOpenBrowseAndReturnDoNotRequestDataOrQuota` 在第 485 行失败：claude 的调用序列少一项 |
| 浏览用例单独复跑 | 1 | 1 | 0 | — |
| 整类第 3 遍 | 13 | 13 | 0 | 包括两条修复相关用例 |
| 变异副本对照（不开变异） | 2 | 2 | 0 | 指针用例和失败格矩阵用例 |
| 要求后台投递的指针运行 | 1 | 1 | 0 | 7 次投递均为后台状态 |

整类前两遍的失败不计为本候选的发现：两条失败用例的方法体都不在候选 diff 的改动区间内，也不调用指针路径或 `assertNoSummary`；两遍运行时 load average 在 583–957 之间，同期用例耗时拉长到正常的 1.6–2 倍；单独复跑都通过；负载降到 178–260 后的第 3 遍整类 13/13 通过。已知偶发用例 `testTypedFailureRetryAndFailedReadbackKeepTrustedRoute` 本轮全部一次通过。

### 逐项判定

#### `MPS-T5-R1-F1`（P2）：已关闭

- **不再依赖前台激活和 key window。** 指针用例（`ProviderSwitchPopoverTests.swift:411-463`）用无边框锚窗并只调用 `orderFrontRegardless()`；用例内已无 `NSApp.activate`、`NSApp.isActive` 或 key window 的等待。激活相关代码只剩基线既有的键盘用例、非无焦点锚窗的既有分支和诊断输出。
- **由合成鼠标事件实际命中驱动。** `click(screen:trackingButton:)`（第 970–1002 行）构造绑定当前弹窗的 `mouseMoved`、`leftMouseDown`、`leftMouseUp`，断言事件窗口就是当前弹窗、点击点在承载视图内，再经 `window.sendEvent` 投递，不调用任何 SwiftUI action。Retry 是原生 `NSButton`：先用 `hitTest` 断言命中点落在该按钮上，预排同窗的 `mouseUp`，再把合成的 `mouseDown` 交给按钮自己的鼠标跟踪循环。这条路径跳过了 NSWindow 对未激活 App 首击的过滤；因为命中经过断言、触发只走 AppKit 跟踪循环，并有 Retry 落空变异证实，接受这个做法。
- **不依赖真实光标位置**，事件坐标完全来自目标帧。
- **返回后滚动保持仍被断言**（第 443–444 行，x 与 y，误差 1 pt）。
- **实测：** 全部 29 次投递时宿主都处于 `active=false frontmost=false key=false`，用例均通过。

| 变异 | FAIL 行 | 判定 |
| --- | --- | --- |
| 合成点击全部改落到页脚左侧空白 | `ProviderSwitchPopoverTests.swift:961`：`XCTUnwrap failed … Missing pointer target` | 击杀 |
| 只让 Retry 点击落空 | `ProviderSwitchPopoverTests.swift:994`：`The retry point must hit the native button in the test window` | 击杀 |
| 生产代码在 Provider 页关闭时把滚动归零 | `ProviderSwitchPopoverTests.swift:443`：`("0.0") is not equal to ("120.0")` | 击杀 |

#### `MPS-T5-R1-F2`（P2）：已关闭

- **文本检查。** `assertNoSummary`（第 742–769 行）先否定旧标识 `provider-picker.summary`，再否定摘要文案（中英文）、旧版本不可用文案以及调用方传入的名称。
- **页脚几何检查。** 不处于 Provider 页时，在承载视图底部 `MenuBarGeometry.footerHeight` 高的区域里收集带 id、带文本或属于控件角色的节点，结果必须恰好是 `["health.entry"]`。
- **失败格的覆盖。** 首次失败格和保留失败格都在第 376 行显式调用，禁止名称为已发布路由 `trusted-codex`、`trusted-claude` 加凭据 `staff`、`team`；每格再经 `recordCell` 调用一次无参版本；四组语言外观共 8 个失败格。

| 变异 | FAIL 行 | 判定 |
| --- | --- | --- |
| 复现第 1 轮逃逸的变异：失败态在页脚前插入不带旧 ID 的 `Text("Providers: Codex · trusted-codex")` | 第 376 行与第 321 行各 8 处：`Unexpected Provider summary` | 击杀 |
| 失败态在页脚前只注入路由名 `Text("Codex · trusted-codex")` | 第 376 行 8 处：`Unexpected Provider summary` | 击杀 |
| 失败态在页脚左侧叠加不含关键词或名称的 `Text("Codex · ready")` | 第 376 行与第 321 行各 8 处：`Footer entries` 不等于 `["health.entry"]` | 击杀 |

#### 修复是否引入新问题

没有削弱原有断言：宽度四项、截图、28 格完整性、滚动 x 和 y、取消后零切换写入、`refreshCount == 3` 都还在。没有新的环境依赖：`AGENTDECK_TEST_REQUIRE_BACKGROUND_POINTER` 只在显式设置时生效。没有让其它用例变得不稳定。

### 新发现

无。

边界说明（不构成发现）：页脚几何检查只覆盖底部 38 pt 区域；正常态下在页脚上方插入一行不含摘要文案或名称的文本，只能靠各用例已有的标签断言兜底。这不在 F2 的范围内，也不是本次修复引入的。

Verdict: PASS
Completion gate: VERIFIED

## Round 3 — 2026-12-23

### 评审信息

- **结论：PASS，综合评分 9/10。** 本轮评审的是 PR 153 上的评审评论与 CI 失败对应的修复，没有 P0 至 P2，也没有新的 P3。
- **评审者：** 独立冷评审者，新会话；Claude `claude-opus-5-6`，派发档位 `medium`。修复者为 Codex `gpt-6.2-sol`（high）。
- **候选：** `t3/menubar-popover-simplification`，HEAD `249d5ed3da4ab4de3e2f72bcdd2c513ee9dce6f3`，工作区 5 个文件未提交（+35/−33）。
- **开始指纹：** `1234cc10794c7b4f25408513ceaa1ccabb30f306`；**结束指纹：** 相同（`git diff HEAD | git hash-object --stdin`）。
- **方法：** 冷读全部差量；在临时克隆里套用同一差量后运行各入口；旧版脚本对照、宽度变异、独立的 SwiftUI 布局实验和限定的 XCTest；只读核对 CI 日志与历史。工作树未修改。
- **未覆盖：** CI 所用 arm64、macOS 26.7.3、Xcode 26.6 上的实际结果；完整的 Swift 与 Go 套件；`internal/quota` 的 race 版本；归档版标本工具的检查。
- **合并前提：** `PR153-CI1` 须由新提交上的 desktop 作业通过来确认，本机无法证明。

### 处理的事项

| 事项 | 来源 | 判断 |
| --- | --- | --- |
| `PR153-F1`（P2）：usage-round 检查仍按 280 pt 断言面板宽度 | PR 评审评论 | 关闭。`--usage-round --check` 12 个场景、0 问题；旧脚本对同一页面报 5 个问题，全部是 `width=280` 的场景；把预期宽度改成 400 后 12 个场景全部失败。12 个 ID 与旧 `width` 查询参数都保留，交互步骤未改；宽度断言前移到提示判空之前，没有提示的场景现在也检查宽度。并发由 4 改为 1 只影响稳定性。 |
| `PR153-F2`（P2）：`check:menubar` 对冻结的 v0.8.0 图片目录核对，默认出图会覆盖冻结图 | PR 评审评论 | 关闭。`npm run check:menubar` 290 个场景、0 问题；脚本不再读取冻结目录；三种模式不带 `--out` 出图时都写到新建的系统临时目录并打印路径；`--out` 缺目录、`--catalog` 不带 `--check` 时拒绝执行。未发现其它会必然失败或改写冻结目录的菜单栏标本入口。 |
| `PR153-CI1`：desktop 作业中 `ProviderSwitchPopoverTests` 的长名称用例失败 | CI | 代码修复成立，待 CI 确认。四处失败都是滚动视口 421 pt 而内容、根视图与承载视图为 420 pt。独立布局实验：420 pt 容器里放入宽出 1 pt 的内容，不加约束或只加外层宽度约束时视口为 421，加内层约束或两层都加时为 420。多出的 1 pt 落在 12 pt 的右侧内边距里，不裁文字；更大的溢出仍由换行断言（名称、凭据与按钮区域不得超出面板 1 pt 以上，并按渲染像素核对换行）保护。高度未约束，纵向滚动不变。本机 64 条宽度记录全部为 420，但本机修复前也是 420，只说明没有回归；CI 上 1 pt 的具体来源未查明。 |
| `PR153-CI2`：Linux race 分片中 `internal/quota` 的 `TestAntigravityRefreshSharedDeadlineCreditsEvidenceAndWindowAge` 失败 | CI | 与本分支无关，未改代码。本分支相对 main 在 `internal`、`cmd`、`vendor`、`go.mod`、`go.sum`、`scripts`、`.github` 和 `Makefile` 上零差异。报错为 `quota delivery guard unavailable` 加 `context deadline exceeded`，用例 7.17 秒即失败而总时限为 50 秒，同一分片整包耗时 465 秒。最近 60 次 CI 运行的失败日志中该用例只在本次失败；其中 17 次被取消、另有一些跳过 race，实际跑过该用例的次数少于 60。 |

改动只涉及这四项，没有跳过用例，Swift 测试没有改动。

### 观察

- 本专题标本 `t5-agy-zh-light` 在批量检查与单独复跑时都报字节差异，用修复前的脚本检查则通过，新旧脚本出的图与登记图哈希一致；专题记录里早有同样的漂移，本次修复没有改到它的渲染。不计为发现。
- 同时启动三个检查时 Chrome 未能在 10 秒内连上，错开启动后正常；该时限不在本次差量内。

### 命令与结果

| 范围 | 结果 |
| --- | --- |
| `npm run check:menubar` | 290 项，0 问题 |
| `node tools/menubar-specimens.mjs --catalog --check` | 290 项，0 问题 |
| `node tools/menubar-specimens.mjs --usage-round --check` | 12 项，0 问题 |
| 本专题标本检查，非 Health 组 | 6 项，1 项为上述漂移 |
| 本专题标本检查，Health 详情 | 1 项，0 问题 |
| README 所列原型单测 | 通过 |
| `ProviderSwitchRenderingTests` | 4/4 通过 |
| `ProviderSwitchPopoverTests` | 首跑 12/13；失败项因评审者未提供隔离验收 helper，补齐后单独通过 |
| `check-docs.py`、`git diff --check` | 通过 |

冻结目录未变：`usage-round` 的 `SHA256SUMS` 前后都是 12/12；`prototype/specimens` 与本专题标本目录的合并 SHA-256 前后一致；工作树的 `git status --short` 前后只有 5 个待评审文件。

Verdict: PASS
Completion gate: VERIFIED
