---
status: active
topic: auto-update
subject: update-settings-group
---

# update-settings-group 任务评审

## Round 1 — 2026-12-20

## 📋 评审结论：auto-update / update-settings-group

- **评审者与模型**：独立冷评审者（Reviewer），Gemini Neon (High)（Antigravity）
- **对象**：`docs/topics/auto-update/tasks.md`「### 4. `update-settings-group`」（分支 `t3/auto-update-design`，基线 `HEAD 0b02bb33`，未提交改动 6 个文件 `+365/−0`：`apps/macos/AgentDeck.xcodeproj/project.pbxproj`、`apps/macos/AgentDeckApp/DesktopCopy.swift`、`apps/macos/AgentDeckApp/Localizable.xcstrings`、`apps/macos/AgentDeckApp/SettingsWindowView.swift`、`apps/macos/AgentDeckAppTests/DesktopCopyTests.swift`、`apps/macos/AgentDeckAppTests/UpdateSettingsTests.swift`）
- **候选指纹**：
  - 开始核对：`git diff HEAD -- apps | git hash-object --stdin` = `4d8ba6174d1b2b5b82e62fb246d5d9a1ac8c509a`（一致）
  - 结束核对：`git diff HEAD -- apps | git hash-object --stdin` = `4d8ba6174d1b2b5b82e62fb246d5d9a1ac8c509a`（一致，工作树未改动）

### 方法

1. 逐项对照 `docs/topics/auto-update/tasks.md`（任务 4）、`docs/topics/auto-update/ux/desktop-update.md`（「设置通用页应用更新」及原型标本）与 `docs/topics/auto-update/architecture.md`（「设置组」）。
2. 检查 `apps/macos/AgentDeck.xcodeproj/project.pbxproj` 注册完整性并执行 `plutil -lint`；解析并校验 `apps/macos/AgentDeckApp/Localizable.xcstrings` 的 JSON 合法性与 `en` / `zh-Hans` 译文完整性。
3. 核对 Sparkle 2.11.0 实际源码（`SPUUpdater.h`、`SPUUpdaterSettings.m`、`SPUAutomaticUpdateDriver.m`）与仓库打包配置（`apps/macos/AgentDeckApp/Info.plist`、`scripts/package-macos-app.sh`）。
4. 在隔离临时副本中按 `tasks.md` 的 `t6_xctest` 方式运行基线定向 XCTest（`UpdateSettingsTests` 与 `DesktopCopyTests`），以 `xcrun xcresulttool get test-results tests` 统计真实执行数与通过数。
5. 在隔离临时副本中对 `apps/macos/AgentDeckApp/SettingsWindowView.swift` 生产代码实施 14 项定向变异（含模型层 10 项与视图层 4 项），逐项检查运行时失败的用例名。
6. 在隔离临时副本中以离屏渲染（2x 像素，不操作屏幕窗口）导出 7 张通用页与对照页截图，逐张人工检查并与同页/同窗既有分组及原型标本比对。
7. 实验结束后按精确路径调用 `scripts/unregister-macos-bundles.sh` 注销构建产物并删除临时副本。

### 逐覆盖点判断

| 覆盖点 | 实现位置 | 测试位置 | 结论 |
| --- | --- | --- | --- |
| 1. 双向绑定 | `apps/macos/AgentDeckApp/SettingsWindowView.swift:15-30, 249-262`；`apps/macos/AgentDeckApp/AppUpdater.swift:275-315` | `apps/macos/AgentDeckAppTests/UpdateSettingsTests.swift:38-55` | **部分满足（测试缺口）**：生产实现经 `UpdateSettings.checks` / `downloads` 直接绑定 `AppUpdater`，但测试未实例化 `SettingsPaneView` 且 `SettingsUpdaterStub.observeChanges` 为空，交换两个开关绑定（`M11`）及外部变更驱动视图更新均未被保护（见 `AU-T4-R1-F1`）。 |
| 2. 不写 AgentDeck 自定义偏好键 | `apps/macos/AgentDeckApp/SettingsWindowView.swift:6-50`（仅通过 `AppUpdater` 读写 `SPUUpdater`，未改 `DesktopPreferences` 或写 `UserDefaults`） | `apps/macos/AgentDeckAppTests/UpdateSettingsTests.swift:57-64` | **满足**：`testBindingsDoNotCreateAppPreferences` 验证操作前后 `UserDefaults.standard` 不变，`M3` 被击杀。 |
| 3. 自动检查关闭时自动下载有效值为关且禁用、底层偏好保留、重开后恢复 | `apps/macos/AgentDeckApp/SettingsWindowView.swift:20-29, 254-256`；与 Sparkle 2.11.0 `SPUUpdaterSettings.m:229-248, 313-341` 一致 | `apps/macos/AgentDeckAppTests/UpdateSettingsTests.swift:66-81` | **部分满足（视图测试缺口）**：`UpdateSettings` 层逻辑与测试有效（`M4`、`M5` 被击杀），但视图层 `.disabled(!updates.downloadsEnabled)` 未被测试覆盖（`M14` 逃逸，见 `AU-T4-R1-F1`）。 |
| 4. 上次检查为空或有值时的文案（及版本行与双语文案） | `apps/macos/AgentDeckApp/SettingsWindowView.swift:38-49`；`DesktopCopy.swift:570-577, 1075-1078`；`Localizable.xcstrings` | `apps/macos/AgentDeckAppTests/UpdateSettingsTests.swift:83-94`；`DesktopCopyTests.swift:260-325` | **部分满足（测试缺口）**：生产代码和词典正确，`M6`、`M7` 被击杀；但视图层文案键引用未被测试保护（`M12` 逃逸，见 `AU-T4-R1-F1`），且未对当日时间验证 `doesRelativeDateFormatting = true`（见 `AU-T4-R1-F2`）。 |
| 5. `canCheckForUpdates` 为假时按钮禁用 | `apps/macos/AgentDeckApp/SettingsWindowView.swift:31-36, 259-260` | `apps/macos/AgentDeckAppTests/UpdateSettingsTests.swift:96-108` | **部分满足（视图测试缺口）**：`UpdateSettings.canCheck` 与 `checkNow()` 守卫有效（`M8`、`M9` 被击杀），但视图层按钮 `.disabled(!updates.canCheck)` 与点击回调未被测试覆盖（`M14` 逃逸，见 `AU-T4-R1-F1`）。 |
| 6. 更新器不可用时整组不出现 | `apps/macos/AgentDeckApp/SettingsWindowView.swift:10-13, 171-173` | `apps/macos/AgentDeckAppTests/UpdateSettingsTests.swift:110-113` | **部分满足（视图测试缺口）**：`UpdateSettings.init?` 在 `nil` / 不可用时返回 `nil`（`M10` 被击杀），但 `SettingsPaneView.page` 的条件显示分支未被测试覆盖，可用时整组隐藏（`M13`）完全逃逸（见 `AU-T4-R1-F1`）。 |

### 产品规则核对

1. **未经用户同意不发任何请求**：通过。`UpdateSettings` 与 `SettingsPaneView` 仅读取状态，不主动触发 `checkForUpdates()`，仅在用户显式点击按钮或切换开关时写入；`AppUpdater.swift` 未修改。
2. **用户点「检查更新」只触发那一次检查、不改自动检查设置**：通过。`UpdateSettings.checkNow()` 仅调用 `updater.checkForUpdates()`，不修改 `automaticallyChecksForUpdates` 或 `automaticallyDownloadsUpdates`（`M9` 被击杀）。
3. **自动下载安装默认关闭**：通过。`apps/macos/AgentDeckApp/Info.plist` 未预设 `SUAutomaticallyUpdate` 等 4 个自动更新键，沿用 Sparkle 默认关闭。
4. **系统信息上报关闭**：通过。`apps/macos/AgentDeckApp/Info.plist:29-30` 固定 `SUEnableSystemProfiling = false`，本次未修改。
5. **开发与测试构建无更新器（整组不出现）**：通过。`AppUpdater.shouldCreateController` 在 `.debug`、`.perf`、`XCTestConfigurationFilePath != nil` 或缺键时均返回 `false`，`UpdateSettings(appUpdater)` 返回 `nil`；渲染对照图 `general-en-light-unavailable.png` 确认整组不出现。
6. **不新增 AgentDeck 自己的偏好键**：通过。未修改 `DesktopPreferences.swift`，不写 `UserDefaults`（`M3` 被击杀）。

### 工程注册与本地化核对

- **`project.pbxproj`**：`plutil -lint apps/macos/AgentDeck.xcodeproj/project.pbxproj` 返回 `OK`。`UpdateSettingsTests.swift` 已正确注册至 `PBXBuildFile`（`A10000000000000000000085`）、`PBXFileReference`（`A20000000000000000000085`）、`AgentDeckAppTests` 分组与 `AgentDeckAppTests` Sources 构建阶段，四处引用一致。
- **`Localizable.xcstrings`**：JSON 解析合法（共 776 个键）；本次新增 8 个设置组键与任务 3 的 2 个菜单键在 `en` 与 `zh-Hans` 下均存在、状态均为 `translated`，逐字匹配 `ux/desktop-update.md` 表格；`DesktopCopyTests` 18/18 通过，且 `testNoStringOffersAnUpdateCheck` 白名单同步收紧。

### 渲染对照结论与 Sparkle 事实核对

离屏 2x 渲染图已保存至评审输出目录（均在宽度 460pt 下渲染，画布加高 240pt 对照采样差异像素均为 `0`，无行挤压或截断）：

- `general-en-light-on.png`（460.0 × 504.0 pt）：英文浅色，自动检查开、自动下载关、上次检查为当日 14:02（`Last checked: Today at 2:02 PM`）、检查按钮可用。
- `general-zh-dark-on.png`（460.0 × 452.0 pt）：中文深色，自动检查开、自动下载关、上次检查为当日 14:02（`上次检查：今天 14:02`）、检查按钮可用。
- `general-zh-light-off.png`（460.0 × 452.0 pt）：中文浅色，自动检查关、自动下载显示为关且禁用、显示「尚未检查」、检查按钮可用。
- `general-en-dark-off.png`（460.0 × 504.0 pt）：英文深色，自动检查关、自动下载显示为关且禁用、显示「Not checked yet」、检查按钮可用。
- `general-zh-dark-checking.png`（460.0 × 452.0 pt）：中文深色，`canCheckForUpdates = false`，按钮「检查更新…」明确呈现禁用灰态。
- `general-en-light-unavailable.png`（460.0 × 308.0 pt）：英文浅色，更新器不可用，整组完全不出现。
- `quota-en-light-disabled-ref.png`（460.0 × 648.0 pt）：英文浅色，同窗既有 Quota 页禁用开关参考。

**视觉与布局对照结论**：
1. **组件与层级一致性**：分组标题「应用更新 / App Updates」复用 `group(title)`（`.caption.weight(.semibold)`、`DesktopVisualTheme.dim`），与「菜单栏 / Menu bar」完全一致；组间距 18pt、组内行间距 `MenuBarGeometry.betweenRows` 与 `Divider()`、双开关 `.toggleStyle(.switch)` + `DesktopVisualTheme.accent`、说明文字 `.caption` + `DesktopVisualTheme.dim`、行首基线对齐均与同页既有分组一致。
2. **禁用态外观**：按钮在 `general-zh-dark-checking.png` 中变灰禁用清晰；自动下载开关在 `general-zh-light-off.png` / `general-en-dark-off.png` 中的禁用态外观与同窗既有 `quota-en-light-disabled-ref.png` 中禁用态开关一致（注：代码上 `SettingsWindowView.swift:254-256` 将 `.disabled(!updates.downloadsEnabled)` 施加在整个 `updateToggle` 行，而同文件其余开关施加在 `Toggle` 上；因 `SettingsRow` 内文本显式指定颜色，实测视觉一致且行内无其他交互控件，属风格差异而非视觉缺陷）。
3. **文案与本地化**：中英文通顺自然、一一对应，未暴露协议字段或内部键名；测试宿主构建下版本行显示 `Version 0.6.0` / `当前版本 0.6.0`（来自当前 `MARKETING_VERSION`），符合读取 `CFBundleShortVersionString` 的契约。
4. **窗口高度**：新增分组后通用页自然高度英文 504.0pt、中文 452.0pt，显著低于 Quota 页 648.0pt；叠加窗口标题栏与工具栏（约 80pt）后总高约 532–584pt，远低于 900pt 屏幕限制（875pt）及 `SettingsPaneView.maximumHeight(visibleHeight: 800)`（660pt），未溢出或截断。
5. **说明文字与 Sparkle 2.11.0 实际行为核对（属实）**：
   - 「每天向 GitHub 检查一次新的正式版。请求不含本机用量或账号数据。」：经核对 Sparkle 2.11.0 `SPUUpdaterSettings.m:403-412`，`defaultUpdateCheckInterval` 为 `60 * 60 * 24`（24 小时）；`Info.plist` 不预设 `SUScheduledCheckInterval` 且固定 `SUEnableSystemProfiling = false`；`scripts/package-macos-app.sh:68` 生产 `SUFeedURL` 固定为 `https://github.com/kitdine/agent-deck/releases/latest/download/appcast.xml`（仅指向正式版）。陈述属实。
   - 「下载新版本，在退出 AgentDeck 时安装。」：经核对 Sparkle 2.11.0 `SPUAutomaticUpdateDriver.m:67, 102-125`，开启 `automaticallyDownloadsUpdates` 后以 `requiresSilentInstall:YES` 在后台静默下载，且本项目 `updaterDelegate: nil` 未覆写 `willInstallUpdateOnQuit`，默认在应用退出时安装。陈述属实。

### 发现

#### AU-T4-R1-F1（P2）：`UpdateSettingsTests` 未驱动真实 `SettingsPaneView`，4 项视图层核心变异全部逃逸
- **证据**：
  - `apps/macos/AgentDeckAppTests/UpdateSettingsTests.swift:38-115` 全部 6 个用例仅直接调用独立结构 `UpdateSettings`，从未构建或挂载 `SettingsPaneView`；且 `SettingsUpdaterStub.observeChanges`（第 19–23 行）为空实现，未验证外部变更经 `AppUpdater` 的 `@Observable` 通知驱动设置页刷新。
  - 在隔离临时副本中直接变异生产代码 `apps/macos/AgentDeckApp/SettingsWindowView.swift`，以下 4 项回归均未被捕获（24/24 全部通过，退出码 0）：
    - `M11_view_swap_toggles`：交换 `SettingsPaneView.updateRows`（251–256 行）中两个开关的 `isOn` 绑定（`updates.checks` ↔ `updates.downloads`）；
    - `M12_view_wrong_copy_keys`：将 `SettingsPaneView.page`（172 行）组标题键 `DesktopCopy.settingsAppUpdates` 错用为 `DesktopCopy.settingsGroupMenuBar`；
    - `M13_view_hide_when_available`：将 `SettingsPaneView.page`（171 行）改为 `if false, let updates = UpdateSettings(appUpdater)`，使更新器可用时整组仍不显示；
    - `M14_view_drop_disabled_and_action`：移除 `SettingsPaneView.updateRows`（254–261 行）的 `.disabled(!updates.downloadsEnabled)`、`.disabled(!updates.canCheck)` 并将按钮动作改为空闭包 `{}`。
- **建议**：在 `UpdateSettingsTests.swift` 中通过离屏 `NSHostingView` 挂载真实的 `SettingsPaneView(pane: .general, ..., appUpdater: ...)`，并让 `SettingsUpdaterStub.observeChanges` 发出属性变更通知，补齐视图层断言：
  1. 更新器可用时渲染出组标题、两项开关（分别对应各自文案与绑定）、版本/上次检查行与检查按钮；更新器不可用或为 `nil` 时整组不出现。
  2. 经视图层真实控件触发开关与按钮，验证两个开关分别写入正确属性（击杀绑定互换）、关闭自动检查时自动下载控件实际处于禁用态且显示为关、`canCheckForUpdates == false` 时按钮控件实际禁用、点击按钮实际触发 `checkForUpdates()` 且不改写自动检查偏好。
  3. 外部修改 `SettingsUpdaterStub` 状态并通知观察者后，验证 `SettingsPaneView` 显示随之更新。

#### AU-T4-R1-F2（P3）：`testLastCheckAndBundleVersion` 未保护相对日期格式化行为
- **证据**：
  - `apps/macos/AgentDeckApp/SettingsWindowView.swift:46` 为满足 UX 文档「上次检查：今天 14:02 / Last checked: Today at 14:02」启用了 `formatter.doesRelativeDateFormatting = true`。
  - `apps/macos/AgentDeckAppTests/UpdateSettingsTests.swift:87-91` 仅使用固定历史时间（`Date(timeIntervalSince1970: 1_600_000_000)`，2020 年）构造断言，且断言侧 `DateFormatter` 未设置 `doesRelativeDateFormatting = true`。若生产代码删除 `doesRelativeDateFormatting = true`，当日检查文案将退化为绝对日期，现有测试无法捕获。
- **建议**：在 `UpdateSettingsTests` 中补充当日时间（例如 `Date()`）的断言（至少验证英文与简体中文下与启用 `doesRelativeDateFormatting = true` 的结果一致，且区别于禁用相对日期的输出）。

### 变异表

在隔离临时副本中对 `apps/macos/AgentDeckApp/SettingsWindowView.swift` 逐一注入变异并运行 `UpdateSettingsTests` + `DesktopCopyTests`（共 14 项）：

| 编号 | 变异描述 | 结果 | 运行时断言失败的用例名 |
| --- | --- | --- | --- |
| `M1_checks_write` | `UpdateSettings.checks` setter 取反写入（`!$0`） | KILLED | `UpdateSettingsTests/testBindingsReflectControllerAndWriteBothPreferences()`, `UpdateSettingsTests/testDisablingChecksPreservesDownloadAndRestoresEffectiveValue()` |
| `M2_downloads_read` | `UpdateSettings.downloads` getter 恒返回 `false` | KILLED | `UpdateSettingsTests/testBindingsReflectControllerAndWriteBothPreferences()`, `UpdateSettingsTests/testDisablingChecksPreservesDownloadAndRestoresEffectiveValue()` |
| `M3_custom_defaults` | `UpdateSettings.checks` setter 额外写 `UserDefaults.standard` 键 | KILLED | `UpdateSettingsTests/testBindingsDoNotCreateAppPreferences()` |
| `M4_downloads_enabled` | `UpdateSettings.downloadsEnabled` 去掉 `updater.automaticallyChecksForUpdates &&` | KILLED | `UpdateSettingsTests/testDisablingChecksPreservesDownloadAndRestoresEffectiveValue()` |
| `M5_retain_download_pref` | `UpdateSettings.checks` 关闭时清零 `updater.automaticallyDownloadsUpdates = false` | KILLED | `UpdateSettingsTests/testDisablingChecksPreservesDownloadAndRestoresEffectiveValue()` |
| `M6_last_checked_nil` | `UpdateSettings.lastChecked` 在 `nil` 时返回空串 `""` | KILLED | `UpdateSettingsTests/testLastCheckAndBundleVersion()` |
| `M7_last_checked_date` | `UpdateSettings.lastChecked` 格式化偏移 +86400s 的错误日期 | KILLED | `UpdateSettingsTests/testLastCheckAndBundleVersion()` |
| `M8_can_check_busy` | `UpdateSettings.canCheck` 恒返回 `true` | KILLED | `UpdateSettingsTests/testBusyDisablesCheckAndManualCheckDoesNotOptIn()` |
| `M9_manual_no_optin` | `UpdateSettings.checkNow()` 顺带开启 `updater.automaticallyChecksForUpdates = true` | KILLED | `UpdateSettingsTests/testBusyDisablesCheckAndManualCheckDoesNotOptIn()` |
| `M10_unavailable_omit` | `UpdateSettings.init?` 去掉 `updater.isAvailable` 守卫 | KILLED | `UpdateSettingsTests/testUnavailableUpdaterOmitsGroup()` |
| `M11_view_swap_toggles` | `SettingsPaneView.updateRows` 互换两个开关的 `isOn` 绑定 | **SURVIVED** | 无（24/24 全部通过） |
| `M12_view_wrong_copy_keys` | `SettingsPaneView.page` 组标题误用 `DesktopCopy.settingsGroupMenuBar` | **SURVIVED** | 无（24/24 全部通过） |
| `M13_view_hide_when_available` | `SettingsPaneView.page` 改为 `if false, let updates = UpdateSettings(appUpdater)` | **SURVIVED** | 无（24/24 全部通过） |
| `M14_view_drop_disabled_and_action` | `SettingsPaneView.updateRows` 移除两个 `.disabled(...)` 且清空按钮动作 | **SURVIVED** | 无（24/24 全部通过） |

（注：`M1_checks_write` 首次尝试省略 `$0` 导致 Swift 编译报错，未计入有效击杀；修正为合法语法 `!$0` 后重测 `M1_checks_write_v2`，确认被运行时断言击杀。）

### 测试执行数与通过数

- 基线运行（隔离副本，`t6_xctest` 隔离方式，`xcresulttool` 统计）：
  - 总执行：**24**，通过：**24**，失败：**0**，跳过：**0**
  - 其中 `UpdateSettingsTests`：**6 / 6** 通过；`DesktopCopyTests`：**18 / 18** 通过。

### 评分与结论

- **评分**：7.5 / 10（生产代码结构清晰、规则遵守到位、双语文案与渲染排版质量高，但单元测试停留在 `UpdateSettings` 值封装层而未覆盖 `SettingsPaneView` 真实视图接线，导致 4 项视图层核心变异全部逃逸）

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-20

## 📋 评审结论：auto-update / update-settings-group（复评）

- **评审者与模型**：独立冷评审者（Reviewer），Claude Opus 5.5（Claude Code，`claude-opus-5-5`），只读评审，未改工作树、未写 Beads 与 CEv1。
- **对象**：`docs/topics/auto-update/tasks.md`「### 4. `update-settings-group`」，链接的 `ux/desktop-update.md`「设置通用页应用更新」与 `architecture.md`「设置组」。分支 `t3/auto-update-design`，基线 `HEAD 0b02bb33`，未提交改动 `apps/` 下 6 个文件 `+517/−0`。
- **候选指纹**（`git diff HEAD -- apps | git hash-object --stdin`）：
  - 开始核对：`821cb7d8bcf5c0ae37d155cfca8952d6bfd580f2`（一致）
  - 结束核对：`821cb7d8bcf5c0ae37d155cfca8952d6bfd580f2`（一致，工作树未被改动）
- **产品文件未变的核对**：用主控证据目录里保存的第 1 轮测试文件（`task4-evidence/r1/before.swift`，119 行）替换当前 `UpdateSettingsTests.swift` 的 diff 段，其余 5 个文件取当前 diff，重建出的整体 diff 哈希为 `4d8ba6174d1b2b5b82e62fb246d5d9a1ac8c509a`，与第 1 轮记录的候选指纹逐字节一致。结论：本轮只改了 `apps/macos/AgentDeckAppTests/UpdateSettingsTests.swift`，产品代码、文案、词典、`project.pbxproj` 与第 1 轮完全相同，第 1 轮已确认的渲染对照、文案属实性、工程注册与产品规则结论继续有效，本轮不重做。

### 方法

1. 逐行阅读新版 `UpdateSettingsTests.swift`（271 行）、生产代码 `SettingsWindowView.swift` 的 `UpdateSettings` 与 `SettingsPaneView.updateRows`、`AppUpdater.swift` 的 Observation 接线（`observeChanges` → `notifyChange`，各 getter 的 `access(keyPath:)`），以及共用测试设施 `HostedWindow`、`AXProbe`、`TestAccessibilityTree`（`HealthDisclosureAccessibilityTests.swift`）与 `DesktopLocale`（`DesktopCopy.swift`）。
2. 在自建临时根 `/private/tmp/agentdeck-macos-xctest.<随机>` 中复制 `git ls-files apps/macos desktop/fixtures scripts` 与 `apps/macos/build/agentdeck`，`diff -r` 确认 `AgentDeckApp`、`AgentDeckAppTests` 与工作树一致。按 `tasks.md` 的 `t6_xctest` 方式运行：`env -u AGENTDECK_ALLOW_DEBUG_REAL_STATE TEST_RUNNER_AGENTDECK_TEST_HOME=<临时根>/home xcodebuild ... -derivedDataPath <临时根>/DerivedData -parallel-testing-enabled NO CODE_SIGNING_ALLOWED=NO ...`；未替换 xcodebuild 自身的 HOME。全程只串行起一个 xcodebuild。
3. 在同一临时副本中逐个注入 14 个变异（第 1 轮的 M11–M14、F2 对应的删除相对日期格式化，以及 9 个新增变异），每个变异只跑 `AgentDeckAppTests/UpdateSettingsTests` 整类，从日志中提取 `error: -[... testX] : XCTAssert...` 行判定击杀；跑完立即从工作树原文件还原。
4. 为验证新发现的补测手段是否可行，在临时副本中追加一个仅存在于临时副本的探针用例，分别在基线与相应变异下各跑一次（不计入候选测试数）。
5. 结束时按精确路径 `bash scripts/unregister-macos-bundles.sh <临时根>` 注销构建产物并删除临时根；只停止过自己启动的进程，未使用 pkill/killall，未触碰真实 `~/.agentdeck`、App Group、运行中的安装。

### 旧发现逐项判断

#### AU-T4-R1-F1（P2）：未驱动真实 `SettingsPaneView` —— **已关闭**（遗留一处同类缺口另记为 AU-T4-R2-F1）

- **确实经过真实视图**：`generalPane(_:)`（第 160–168 行）以 `SettingsPaneView(pane: .general, ..., appUpdater: updater, scrolls: false)` 构造真实通用页，放进 `HostedWindow`（`NSHostingView` + 未上屏的 `NSWindow`，`orderFront: false`）。偏好用 `isolatedDefaults()`，Quota、Telemetry 控制器用测试夹具，不碰真实偏好域。
- **控件从辅助树取得并操作**：开关用 `host.node(role: "AXCheckBox", label: t(key))` 按文案取节点，读 `value`（"0"/"1"），用 `AXProbe.press`（`accessibilityPerformPress`）点击。按钮用 `role: "AXButton"` 取节点。禁用态读辅助元素自身的 `accessibilityEnabled`。标题、说明、版本行、上次检查文案用 `host.shows`（遍历辅助树的 label/value）断言。新的 4 条视图层用例没有任何一处调用独立结构 `UpdateSettings` 来代替视图断言。
- **状态变化走真实通知路径**：`SettingsUpdaterStub.observeChanges` 不再是空实现，而是保存回调，各属性 `didSet` 发出对应的 `UpdaterObservedProperty`。`AppUpdater.init` 用 `created.observeChanges { self?.notifyChange(for:) }` 接上，所以 `stub.lastUpdateCheckDate = date`、`stub.canCheckForUpdates = true`、`stub.automaticallyChecksForUpdates = false` 这些外部改动都经过 `AppUpdater` 的 Observation 失效刷新同一个已挂载视图，测试随后从辅助树重新读值。变异 N3、N6 删掉 `AppUpdater` 对应 getter 的 `access(keyPath:)` 后，视图不再刷新，用例在明确断言上失败，证明断言依赖这条通知路径（见变异表）。
- **第 1 轮的 4 个存活变异全部被运行时断言击杀**：M11（第 227/229/231/234/235/236/242/249 行）、M12（第 187 行 `XCTAssertTrue failed - App Updates`）、M13（除 `XCTUnwrap` 找不到节点外，还有第 187 行对标题、两条说明、"Not checked yet" 的明确 `XCTAssertTrue` 失败，以及第 190、198 行）、M14（第 223、241、260、267 行）。
- **遗留**：第 1 轮建议要求两个开关"分别对应各自文案与绑定"。现在标签与绑定的配对有保护（M11 被杀），但两条说明文字只断言"出现在页面某处"，不断言属于哪个开关；互换两条说明的变异 N7 存活。归为新发现 AU-T4-R2-F1，不影响 F1 主体关闭。

#### AU-T4-R1-F2（P3）：未保护相对日期格式化 —— **已关闭**

- `testTodayUsesRelativeDateInBothLanguages`（第 133–158 行）对 `en` 与 `zh-Hans` 两种语言，取当前时刻写入 `stub.lastUpdateCheckDate`，同时断言 `settings.lastChecked` 不等于绝对日期格式（`XCTAssertNotEqual`），并等于开启 `doesRelativeDateFormatting` 时的输出。
- M15（删除生产代码 `formatter.doesRelativeDateFormatting = true`）被击杀，失败断言为第 155 行 `XCTAssertNotEqual failed: ("Last checked: Dec 20, 2026 at 3:36 PM") is equal to (...) - en`、`("上次检查：2026年12月20日 15:36") is equal to (...) - zh-Hans`，以及第 156 行 `expected Last checked: Today at 3:36 PM` / `expected 上次检查：今天 15:36`。
- 语言切换是真实生效的：`DesktopLocale.override` 每次调用都现读 `getenv("AGENTDECK_TEST_LOCALE")`，`t()` 与 `lastChecked` 的格式化 locale 都取自它，没有缓存；`defer` 会恢复原环境变量，所以不依赖执行顺序。
- 跨午夜处理成立：`date` 固定在循环开头取值，`before` 在读取前、`after` 在读取后各算一次相对格式。若午夜落在两者之间，实际值会是 `before`（"今天"）或 `after`（"昨天"）之一，`contains` 断言都能接受；而"昨天 23:59"与绝对格式依然不同，`XCTAssertNotEqual` 不会误报。若午夜落在 `date` 与 `before` 之间，三者都是"昨天"，同样通过。

### 新发现

#### AU-T4-R2-F1（P3）：两条开关说明文字没有与各自开关配对断言，互换说明的变异存活

- **证据**：
  - `SettingsPaneView.updateRows` 用两次相邻的 `updateToggle(label, note, isOn:)` 调用分别渲染两行，`note` 同时用作行内说明与开关的 `.accessibilityHint`。这与 M11（互换绑定）是同类的相邻参数抄错。
  - 测试只在 `testGeneralPaneShowsApprovedCopyAndObservesLastCheck` 第 185–188 行用 `host.shows(t(note))` 断言两条说明各自"出现在页面上"。
  - 变异 N7：把两次 `updateToggle` 的第二个参数互换（"自动检查"行显示"下载新版本，在退出 AgentDeck 时安装"，"自动下载"行显示"每天向 GitHub 检查一次……请求不含本机用量或账号数据"），`UpdateSettingsTests` 11/11 全部通过、退出码 0。用户看到的会是错位的行为说明，涉及网络请求与隐私的陈述被挂到错误的开关上。
- **补测手段已验证可行**：在临时副本中追加探针用例，对每个开关节点读 `toggle.object.value(forKey: "accessibilityHelp")` 并与 `t(对应 note)` 比较。基线下该断言通过；N7 下两条都明确失败：`XCTAssertEqual failed: ("Checks GitHub for a new release once a day. ...") is not equal to ("Downloads new versions and installs them when AgentDeck quits.") - help of Automatically download and install`，另一开关同理。（按完全相等的 label 查说明文字节点查不到，因为说明并非独立的辅助节点，所以按行坐标配对不如读 hint 简单。）
- **建议**：在 `testGeneralPaneSwitchesWriteAndReflectUpdaterChanges` 或 `testGeneralPaneShowsApprovedCopyAndObservesLastCheck` 中，对 `checks()`、`downloads()` 两个节点各断言 `accessibilityHelp` 等于各自说明文案，杀掉 N7。改动仅限测试文件，几行即可。

### 变异表

所有变异只在临时副本的 `SettingsWindowView.swift` / `AppUpdater.swift` 中注入，每个变异只运行 `AgentDeckAppTests/UpdateSettingsTests` 整类（11 条）。全部是运行时断言失败，没有一个是编译失败。

| 编号 | 变异 | 结果 | 失败用例与断言（行号指 `UpdateSettingsTests.swift`） |
| --- | --- | --- | --- |
| M11 | `updateRows` 互换两个开关的 `isOn` 绑定 | KILLED | `testGeneralPaneSwitchesWriteAndReflectUpdaterChanges`：L227 `XCTAssertTrue failed`、L229 `("0") is not equal to ("1")`、L231、L232 `("Optional(false)") is not equal to ("Optional(true)")`、L234、L235、L236、L242、L249 |
| M12 | 组标题改用 `DesktopCopy.settingsGroupMenuBar` | KILLED | `testGeneralPaneShowsApprovedCopyAndObservesLastCheck`：L187 `XCTAssertTrue failed - App Updates` |
| M13 | `if false, let updates = UpdateSettings(appUpdater)`（可用时也不显示） | KILLED | `testGeneralPaneShowsApprovedCopyAndObservesLastCheck`：L187 `XCTAssertTrue failed - App Updates` / 两条说明 / `Not checked yet`，L190、L198；另有 `testGeneralPaneSwitches...`、`testGeneralPaneCheckButton...` 的 L171 `XCTUnwrap` 找不到节点及 L227、L234、L235 明确断言 |
| M14 | 删除两个 `.disabled(...)` 并清空按钮动作 | KILLED | `testGeneralPaneSwitchesWriteAndReflectUpdaterChanges`：L223、L241 `XCTAssertFalse failed`；`testGeneralPaneCheckButtonTracksAvailabilityAndChecksOnce`：L260 `XCTAssertFalse failed`、L267 `("0") is not equal to ("1")` |
| M15 | 删除 `formatter.doesRelativeDateFormatting = true` | KILLED | `testTodayUsesRelativeDateInBothLanguages`：L155 `XCTAssertNotEqual failed ... - en` / `- zh-Hans`，L156 `expected Last checked: Today at ...` / `expected 上次检查：今天 ...` |
| N1 | 点"检查更新…"时先写一次 `checks.wrappedValue = checks.wrappedValue`（写自动检查偏好，值不变） | KILLED | `testGeneralPaneCheckButtonTracksAvailabilityAndChecksOnce`：L268 `XCTAssertEqual failed: ("1") is not equal to ("0")`（`checkWrites`） |
| N2 | 只删下载开关的 `.disabled(!updates.downloadsEnabled)`（自动检查关时仍可操作） | KILLED | `testGeneralPaneSwitchesWriteAndReflectUpdaterChanges`：L223、L241 `XCTAssertFalse failed` |
| N3 | `AppUpdater.lastUpdateCheckDate` 去掉 `access(keyPath:)`（通知后上次检查文案不刷新） | KILLED | `testGeneralPaneShowsApprovedCopyAndObservesLastCheck`：L198 `XCTAssertTrue failed`、L199 `XCTAssertFalse failed` |
| N4 | 不可用时仍显示分组标题（`group(...) { if let updates ... }`） | KILLED | `testGeneralPaneOmitsWholeGroupWithoutUpdater`：L210 `XCTAssertFalse failed - App Updates`（`nil` 与 Debug 两种不可用各一次） |
| N5 | 只删按钮的 `.disabled(!updates.canCheck)` | KILLED | `testGeneralPaneCheckButtonTracksAvailabilityAndChecksOnce`：L260 `XCTAssertFalse failed` |
| N6 | `AppUpdater.canCheckForUpdates` 去掉 `access(keyPath:)`（按钮可用性不随通知刷新） | KILLED | `testGeneralPaneCheckButtonTracksAvailabilityAndChecksOnce`：L264 `XCTAssertTrue failed`、L265 `("Optional(false)") is not equal to ("Optional(true)")`、L267 |
| N7 | 互换两个开关的说明文字 | **SURVIVED** | 无（11/11 通过）；见 AU-T4-R2-F1 |
| N8 | 下载开关恒 `.disabled(true)` | KILLED | `testGeneralPaneSwitchesWriteAndReflectUpdaterChanges`：L231、L232、L234、L236、L242、L245、L246 |
| N9 | 视图层下载开关显示值忽略有效值（`downloads || !downloadsEnabled`） | KILLED | `testGeneralPaneSwitchesWriteAndReflectUpdaterChanges`：L224、L240 `XCTAssertEqual failed: ("1") is not equal to ("0")` |

合计 14 个：13 个被击杀，1 个存活（N7）。

### 测试执行数与通过数

- 基线第 1 遍（`t6_xctest AgentDeckAppTests/UpdateSettingsTests AgentDeckAppTests/DesktopCopyTests`，`xcresulttool get test-results summary`）：总数 **29**，通过 **29**，失败 0，跳过 0（`UpdateSettingsTests` 11/11，`DesktopCopyTests` 18/18）。
- 基线第 2 遍（`UpdateSettingsTests` 整类）：**11/11** 通过。
- 基线第 3 遍（14 个变异跑完并还原后，`UpdateSettingsTests` 整类）：**11/11** 通过。
- 每个变异的运行中，与该变异无关的用例全部通过，没有出现间歇失败。
- 作者自报的 31/31 是 11 + 18 再加另 2 条用例的选择，与本次 29 条不矛盾。

### 其他观察

1. **稳定性**：新的视图用例在未上屏窗口（`orderFront: false`）中运行，不依赖屏幕焦点或前台窗口。`TestAccessibilityTree` 只在本进程内打开 `AXEnhancedUserInterface` 并按引用计数恢复，`close()` 用 `defer` 保证执行。视图用例里上次检查用固定的 2020 年时间，不受真实时钟影响。每个用例自建桩与视图，`AGENTDECK_TEST_LOCALE` 用 `defer` 恢复，不依赖执行顺序。`settle()` 是固定 5×30ms 的让步加布局，在高负载下三遍基线和 14 次变异运行都没有出现时序失败。
2. `enabled(_:)` 辅助函数先断言节点响应 `isAccessibilityEnabled`，再读值，避免因节点类型不对而默默得到 `nil`，写法合理。
3. 桩的 `automaticallyDownloadsUpdates` getter 模拟 Sparkle 的有效值语义（`automaticallyChecksForUpdates && storedDownload`），`checkWrites` 计数让"手动检查不改自动检查偏好"在视图层也有保护（N1 被杀）。
4. 第 1 轮已有的 `testBindingsDoNotCreateAppPreferences` 只读 `UserDefaults.standard`，不写；本轮未改，不作为新问题。

### 评分与结论

- **评分**：9.0 / 10。第 1 轮两项发现都已实质关闭：真实视图挂载、经辅助树操作、经 `observeChanges` 通知路径刷新都得到证实，第 1 轮 4 个存活变异与相对日期变异都有明确断言击杀，新增的 8 个视图与通知层变异也全部被杀。扣分原因是两条开关说明与各自开关的配对仍无保护（AU-T4-R2-F1，P3），按"任何未关闭发现（含 P3）即 FAIL"的规则判 FAIL。修复只需在测试中加几行 `accessibilityHelp` 断言。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 3 — 2026-12-20

## 📋 复评结论：auto-update / update-settings-group（第 3 轮）

- **评审者与模型**：独立冷评审者（Reviewer），GPT-6.2 Sol（OpenCode，`openai/gpt-6.2-sol`）。
- **对象**：`docs/topics/auto-update/tasks.md` 的任务 4 `update-settings-group`；分支 `t3/auto-update-design`，`HEAD 0b02bb33`，候选为 `apps/` 下 6 个文件的未提交改动。
- **候选指纹**：开始与结束分别运行 `git diff HEAD -- apps | git hash-object --stdin`，均为 `01b4bf5a893e89a501750661ceb554dd83b58c58`。

### 方法

核对新增用例、所挂载的通用页与辅助功能节点取值路径；在自建 `mktemp` 源码副本内原样加载 `tasks.md` 定义的 `t6_xctest`，串行运行候选与两项变异。保留 `xcodebuild` 进程原有的 `HOME`，每次运行单独使用 `TEST_RUNNER_AGENTDECK_TEST_HOME` 与 `-derivedDataPath`。以 `xcresulttool` 的测试总览和用例树核对执行数、通过数和失败用例，以 XCTest 日志确认具体断言。三次运行结束后均按各自的精确路径调用 `scripts/unregister-macos-bundles.sh` 并删除临时目录。

### AU-T4-R2-F1（P3）：已关闭

`apps/macos/AgentDeckAppTests/UpdateSettingsTests.swift:160–172,180–200` 中，新增用例为每种语言分别通过 `generalPane` 挂载真实的 `SettingsPaneView(pane: .general, ...)`。它按 `AXCheckBox` 和已本地化的开关标签定位两个控件，读取各控件自身的 `accessibilityHelp`，分别与 `t(DesktopCopy.settingsCheckAutomaticallyNote)` 和 `t(DesktopCopy.settingsInstallAutomaticallyNote)` 比较。`apps/macos/AgentDeckApp/SettingsWindowView.swift:249–272` 的 `updateToggle` 将同一个说明参数用于行内文本和开关的 `.accessibilityHint`。因此，即使两条文本都还出现在页面上，只要挂错开关，控件级断言也会失败。

### 产品文件核对

从当前 `UpdateSettingsTests.swift` 的 diff 段去掉第 180–201 行（新增用例及其后的空行），按剩余 271 行重算该段的 blob 标识和 hunk 行数，其余 5 个文件的 diff 原样保留。重建出的完整 `apps/` diff 指纹为 `821cb7d8bcf5c0ae37d155cfca8952d6bfd580f2`，与第 2 轮记录一致。本轮只增加了这 22 行测试，产品代码、文案、词典与工程文件均未变。

### 变异验证

两项变异均只运行 `AgentDeckAppTests/UpdateSettingsTests/testGeneralPanePairsEachSwitchWithItsOwnHelpInBothLanguages`。各自的 `.xcresult` 均记录执行 1 条、失败 1 条、跳过 0 条，`xcodebuild` 退出码均为 65。失败来自下表的运行时断言。

| 变异 | 失败用例与断言 |
| --- | --- |
| N7：互换 `SettingsWindowView.swift:251,254` 的两个开关说明键 | `testGeneralPanePairsEachSwitchWithItsOwnHelpInBothLanguages`，`UpdateSettingsTests.swift:197`，4 条 `XCTAssertEqual` 失败。英文和简体中文下，自动检查开关读成下载说明，自动下载开关读成检查说明。 |
| 近邻变异：只将自动检查开关的说明键改成 `settingsInstallAutomaticallyNote`，保留自动下载行 | 同一用例、同一行，2 条 `XCTAssertEqual` 失败，仅英文和简体中文的「自动检查更新」断言失败。中文实际为「下载新版本，在退出 AgentDeck 时安装。」，期望为「每天向 GitHub 检查一次新的正式版。请求不含本机用量或账号数据。」 |

### 候选测试结果与稳定性

- `t6_xctest AgentDeckAppTests/UpdateSettingsTests AgentDeckAppTests/DesktopCopyTests`：执行 **30**，通过 **30**，失败 **0**，跳过 **0**，退出码 **0**。`UpdateSettingsTests` 为 **12/12**，`DesktopCopyTests` 为 **18/18**。
- 用例在主执行器上运行，且本次关闭了 XCTest 并行。用例进入时保存 `AGENTDECK_TEST_LOCALE`，即使抛错也会通过 `defer` 恢复原值；若原来未设置则清除。每种语言都先设置覆盖值，再挂载独立的离屏宿主并在该次循环结束时关闭；语言选择实时读取，不继承上一用例的设置。未发现明显的执行顺序依赖或不稳定因素。

### 新发现

无。第 1 轮的 `AU-T4-R1-F1`、`AU-T4-R1-F2` 沿用第 2 轮的关闭结论；本轮关闭 `AU-T4-R2-F1`。

**评分：10 / 10**（本轮限定范围内，候选定向测试全部通过，历史与近邻变异均在预期断言上失败。）

Verdict: PASS
Completion gate: VERIFIED
