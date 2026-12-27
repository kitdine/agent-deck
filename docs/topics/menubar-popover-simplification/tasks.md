---
status: active
created: 2026-12-19
updated: 2026-12-19
---

# 菜单栏 Popover 简化任务

本表是待评审的实施分解。[最终 UX 与共享原型标本](ux/menubar.md#420-pt-标本)已作为前置设计产物。下列原生命令供实施及验收 Worker 使用，本轮未运行。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| ux/menubar.md | [x] | [x] |
| architecture.md | [x] | [x] |
| tasks.md | [x] | [x] |

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `prototype-catalog-cleanup` | [x] | [x] |
| 2. `fixed-native-width` | [x] | [x] |
| 3. `health-only-footer` | [x] | [x] |
| 4. `refresh-entry-regression` | [x] | [x] |
| 5. `native-acceptance` | [x] | [x] |

## 顺序与文件交接

边界、架构和带标本的最终 UX 先于分解评审。任务 1–5 在分解获准后启动。任务 1 与任务 2 可并行；任务 3 接收任务 2 写过的 Swift 文件和测试，串行交接。任务 4、5 接续验证。T4、T7 可同时准备各自范围；共用文件采用单一写入者，最终候选共同覆盖 A7–A9。

### 1. `prototype-catalog-cleanup`

- **范围。** 复用已出图的 T5 原型，在 `prototype/src/{menubarCases.js,Cases.jsx,probe.js,scan-probe.js,measure.js,contract.js,quotaLayout.test.js}`、菜单栏专用样式和 `prototype/README.md` 清理可见的 280 条件、失效断言和旧摘要选择器。保留历史场景 ID 的链接兼容，280 宽度输入归一为 420。将仍有效的长名、重试、Health、额度和滚动用例迁到现行 420 目录。小视口飞出层仍用 420 面板与可用视口验证。照原有本地化检查核对 Antigravity 并保留 Widget、CLI 自有条件。
- **标本边界。** 当前 T5 标本在 `docs/topics/menubar-popover-simplification/ux/prototype/`，继续用 `--t5` 定向检查。若复核发现当前目录检查要更新目录清单，实施任务维护该清单及定向入口，使其和冻结目录分开。保留历史候选下的 `prototype/specimens/v080-menubar`、`usage-round`、其他已被归档专题钉住的图片及所有归档引用。尤其是 [计价专题记录](../../archive/topics/codex-auto-review-pricing/ux/menubar.md) 钉住的共享 Health 图片。归档版 `prototype/tools/antigravity-specimens.mjs --check` 将全量原型源码、工具及用例与归档清单比对，新候选即使正确渲染也会出现源哈希不符。若实施需保留该检查入口，按清单原候选检验历史；现行 T5 用下列 Antigravity 定向浏览器检查，留存原归档字节与清单。轮次图片如要更新，只写现行独立输出目录及相应清单。
- **完成条件。** L1。现行目录无窄屏入口，普通及旧宽度链接显示同一面板，Antigravity 现行确认与失败保留场景均显示额度且无服务商摘要。验收后续布局差量时在本专题目录更新相关图片和 UX 内容标识，并按影响重新评审现行 UX。原型依赖与 Chrome 已就绪时执行：

```sh
npm --prefix prototype run --offline build:single
node --test prototype/src/i18n.test.js prototype/src/quotaLayout.test.js
node prototype/tools/menubar-specimens.mjs --t5 --check --only '^t5-(?!health-en-light$)'
node prototype/tools/menubar-specimens.mjs --t5 --check --only '^t5-health-en-light$'
node prototype/tools/menubar-specimens.mjs --catalog --check --only '^reset-overlay$'
```

### 2. `fixed-native-width`

- **范围。** `apps/macos/AgentDeckApp/{MenuBarItemController,MenuBarSurfaceView,MenuBarPanelViews,MenuBarRows,ProviderSwitchPickerView}.swift` 的几何和 280 专用分支；`apps/macos/AgentDeckAppTests/{MenuBarCaseRendering,MenuBarChromeTests,MenuBarPanelTests,MenuBarViewModelTests,ProviderSwitchRenderingTests,ProviderSwitchPopoverTests,HealthDisclosureAccessibilityTests,DesktopPreferencesTests}.swift` 的宽度夹具。保持 420 渲染、标题优先级、列表高度上限、长行、悬停和飞出层边界。
- **测试迁移。** 将 `testRequestPricingSpecimenRendersAt280And420InBothLanguages`、`testHealthRecoveryActionFitsNarrowAndWidePopoverInBothLanguages`、`testConfirmationRendersFullRouteAndTargetAtBothWidths`、`testConfirmationWrapsProviderAndCredentialIndependentlyAtBothWidths` 等改为 420 下仍有用的双语断言。将 `testAdjacentExpandedRowsLeaveSpaceOnBothSidesOfSecondTitleAt280Points` 迁为同文件的 `testAdjacentExpandedRowsLeaveSpaceOnBothSidesOfSecondTitleAt420Points` 几何用例，删除只断言 280 特有折叠的冗余分支。更新 280 专用额度名称与刷新截图用例，保留长名裁切和数字空间保护。随用例移除临时环境变量和重复截图，保留一条旧 `AGENTDECK_TEST_WIDTH=280` 兼容测试。现有 `MenuBarCases/*.json` 五份已为 420，保留其内容语义。
- **完成条件。** L2。普通和传入旧 280 的真实宿主及同窗子页均测为 420，设置域的已知合法偏好不因打开而被重写。用[定向 XCTest](#定向-xctest) 运行下列选择器。

```bash
t5_xctest AgentDeckAppTests/MenuBarChromeTests AgentDeckAppTests/MenuBarPanelTests \
  AgentDeckAppTests/MenuBarViewModelTests AgentDeckAppTests/ProviderSwitchRenderingTests \
  AgentDeckAppTests/ProviderSwitchPopoverTests AgentDeckAppTests/DesktopPreferencesTests \
  AgentDeckAppTests/HealthDisclosureAccessibilityTests/testAdjacentExpandedRowsLeaveSpaceOnBothSidesOfSecondTitleAt420Points
```

### 3. `health-only-footer`

- **依赖与范围。** 任务 2。拥有 `apps/macos/AgentDeckApp/{MenuBarSurfaceView,MenuBarViewModel,ProviderSwitchPickerView,DesktopCopy}.swift`、`Localizable.xcstrings` 的相关条目；`apps/macos/AgentDeckAppTests/{ProviderSwitchPopoverTests,SwitchFlowTests,MenuBarViewModelTests,MenuBarChromeTests,DesktopCopyTests}.swift` 的旧摘要依赖及新增回归。保留 Health 入口与样式，删除摘要节点、孤立样式和文案。
- **测试迁移。** `ProviderSwitchPopoverTests` 的 `provider-picker.summary` 断言改查切换页当前路由及返回上下文，另断言普通/旧版本及失败主面板都没有摘要。`SwitchFlowTests` 以真实 picker 投影取得目标和核对读回；`MenuBarViewModelTests`、`MenuBarChromeTests` 把 `model.footer` 检查改为剩余 schema 提示、picker 禁用和当前路由语义。删除旧投影后检查对应字符串无孤立消费者。
- **完成条件。** L2。健康/有警示、正常/降级、成功/失败、双语浅深色状态都保留具有原语义的 Health、顶部选择和返回；长名仍然可读。运行下列三个定向选择。schema 夹具使用 `desktop/fixtures/v1/snapshot-schema-ahead.json`，迁移 `SchemaSignalAcceptanceTests/testSchemaSignalNativeMatrix` 中的 `model.footer` 断言为真实 popover 内可见且可打开 Health 的 schema 提示、可读原因、Provider 确认和重试禁用、摘要缺席；保留已有菜单栏图标标记及本地化断言。该方法处于独立测试类，规定的验收 HOME 与 opt-in 必须在宿主启动前传入。迁移其固定报告目录为隔离测试 HOME 下的子目录。结果日志及 xcresult 必须显示该方法通过，出现 skip、零项执行或缺少名称均不作为证据。

```bash
t5_xctest AgentDeckAppTests/ProviderSwitchPopoverTests AgentDeckAppTests/SwitchFlowTests \
  AgentDeckAppTests/MenuBarViewModelTests AgentDeckAppTests/MenuBarChromeTests AgentDeckAppTests/DesktopCopyTests
t5_xctest AgentDeckAppTests/SchemaSignalAcceptanceTests/testSchemaSignalMatrixEntryIsExplicitAndIsolated
T5_SCHEMA_MATRIX=1 t5_xctest AgentDeckAppTests/SchemaSignalAcceptanceTests/testSchemaSignalNativeMatrix
```

### 4. `refresh-entry-regression`

- **依赖与范围。** 任务 3。测试写入范围为 `apps/macos/AgentDeckAppTests/{MenuBarChromeTests,ProviderSwitchPopoverTests,SwitchFlowTests}.swift` 和 `apps/macos/AgentDeckTests/{DesktopRefreshCoordinatorTests,DesktopRefreshSchedulerTests}.swift` 的入口覆盖。生产改动限于 `AgentDeckApp.swift` 内 App 与测试共用的周期检查构造、可注入等待的循环和 ⌘R 转发，保留原请求、节拍及准入条件。以注入 transport、命令记录、虚拟时间和隔离快照检验独立 ⌘R、成功切换、普通 AppKit action（`performClick`）、指针按钮及两类重试、周期和在途交错。仅打开或返回不产生新增请求。复用已有合并及客户端模拟，补齐 T5 入口无人发出显式授权的反例。合并语义或账号策略问题交 T4 或 T7。
- **完成条件。** L2。分别断言两端实际请求类型和命令计数；按钮无显式动作时不能以合并取得显式刷新权限；相同请求的合并不会重复探测。测试仅记录合成客户端调用。先在仓库根目录的 Bash 会话中加载下方[定向 XCTest](#定向-xctest) 的函数定义。函数构建独立的 `agentdeck_acceptance` helper，并在宿主启动前经 `TEST_RUNNER_AGENTDECK_NATIVE_FIXTURE_ROOT` 传入夹具根。缺少 helper 或变量时测试必须失败。检查 xcresult 的选择器下均有实际用例和成功断言，跳过与 0 项执行均不计证据。装配后再依 [架构](architecture.md) 以相同发布周期的数据核对 A7–A9；合成覆盖如实标明。

```bash
t5_xctest AgentDeckAppTests/MenuBarChromeTests AgentDeckAppTests/ProviderSwitchPopoverTests \
  AgentDeckAppTests/SwitchFlowTests AgentDeckSharedTests/DesktopRefreshSchedulerTests \
  AgentDeckSharedTests/DesktopRefreshCoordinatorTests
```

### 5. `native-acceptance`

- **依赖与范围。** 任务 1–4 及适用独立评审。证据归本专题任务评审记录，依据 [UX](ux/menubar.md) 与 [需求](requirements.md) 的矩阵。验收用私有物理临时 HOME、合成快照、独立测试偏好套件及独立签名验收 bundle。记录候选标识、隔离输入、状态与结果。只操作本轮启动的应用。
- **A9 可复现输入与测点。** 以下选择器分别覆盖真实 `NSPopover`、单独渲染的视图及视图模型。A9 仍按中英文 × 浅深色四组逐格验收长名称、刷新失败且保留读数、首次读取失败、额度缺失及 Health 提醒；以指针进入、展示确认、取消、返回、查看 Health 和重试，核对原面板、客户端、期间及滚动位置恢复，时间、重试、额度提示、Health 可见，失败态没有摘要。每格分别读取 `NSPopover.contentSize.width` 与承载的 SwiftUI 根/同窗子页布局宽度，以 420 pt 为准，允许仅边框装饰造成的外窗差异，并记录两个读数及截图。独立用例的局部断言按下表记录。

| 隔离入口 | 输入与动作 | 应留证据 |
| --- | --- | --- |
| `ProviderSwitchPopoverTests/testFixedWidthOnOpenAndReopenPreservesPreferencesWithAndWithoutLegacy280` | 两个独立偏好套件分别清除或设置 `AGENTDECK_TEST_WIDTH=280`，均预置 `desktop.menuBarValue=tokens`、`desktop.menuBarScope=followPanel`、`desktop.periodicRefresh=false` 及三项额度偏好，注入合成正常快照。每组首开和重开均进入 Health 与 Provider 页再返回。 | 同格核对 NSPopover 内容宽度、承载视图、SwiftUI 根及当前页视口均为 420，首开、切页、返回及重开都留图并直接断言无摘要。预置偏好域保持相符，退出恢复环境变量。 |
| `ProviderSwitchPopoverTests/testProductionLayoutAndRouteLabelsAt420AcrossLanguagesAndAppearances` | 用 `AGENTDECK_TEST_LOCALE` 的 `en`、`zh-Hans` 与 `AGENTDECK_TEST_APPEARANCE` 的 `light`、`dark` 四组注入正常快照。打开 Health 并返回，再打开 Provider 页、选中 Codex 候选并显示确认。 | 四组的主面板、Health 与 Provider 确认页同窗，内容、根及页宽均为 420，逐格留图。检查无摘要、健康态无告警点，以及当前路由、凭据及连接方式。 |
| `ProviderSwitchPopoverTests/testLongProviderAndCredentialRemainReadableWithoutFooterSummary` | 选择长 Provider 与长凭据，确认后注入切换失败，关闭失败提示并返回。 | 核对完整名称在确认与失败详情换行、相应操作可达、返回后没有摘要。 |
| `ProviderSwitchPopoverTests/testKeyboardInActiveProductionPopover` | 在测试弹窗内以 Escape 取消待确认切换，再以 Escape 返回主面板。 | 取消清除待确认目标，返回仍保留 popover，未发出切换写入。 |
| `ProviderSwitchPopoverTests/testPendingReopenAndAcceptedReadbackKeepExactClaudeTarget` | 在 Codex、Breakdown、7 天及 Health 上下文里切换 Claude，等待读回后从 Picker 返回。 | 核对恢复的客户端、面板、期间和 Health 状态，以及实际记录的切换目标和刷新次数。 |
| `ProviderSwitchPopoverTests/testWarningHealthAndMultipleTargetsSurvivePickerReturn` | 注入 Health 告警与多目标候选，打开详情、进入 Provider 页浏览目标后返回。 | 主面板和返回后的 Health 详情均保留告警点，详情仍可关闭，页脚无摘要。 |
| `MenuBarChromeTests/testRefreshFailureAndFirstUseRenderAt420PointsInBothLanguagesAndThemes`、`MenuBarViewModelTests/testRetainedSnapshotIsShownWhenRefreshTimesOut`、`MenuBarViewModelTests/testRefreshPresentationMatrixKeepsAgeAttemptAndPublicationIndependent` | 分别注入已有读数时的刷新失败和首次读取失败。渲染测试使用英文浅色、简中深色两组，视图模型另验失败状态。 | 保留两组 420 pt 视图截图；断言有旧读数时保留读数和时间、有重试提示，首次失败显示独立错误态且没有成功数据时间。 |
| `ProviderSwitchPopoverTests/testTypedFailureRetryAndFailedReadbackKeepTrustedRoute` | Provider 切换失败后重试，再注入读回失败。 | 仍显示已确认路由、上次读取和刷新失败提示；返回后没有摘要。记录重试目标及读回次数断言。 |
| `MenuBarChromeTests/testMissingFailureAndAttributionRowsAreQuietInBothClients` | 单独渲染 420 pt 额度区域，覆盖 Codex、Claude 的额度缺失及读失败等状态，遍历中英文、浅深色。 | 核对额度卡缺失及失败提示。 |
| `ProviderSwitchPopoverTests/testOpenBrowseAndReturnDoNotRequestDataOrQuota`、`MenuBarChromeTests/testKeyboardAndNativeRefreshActionsKeepTheirQuotaAuthorityOnRetry` | 浏览双端 Provider、进入及离开 Health 并重开；另用独立键盘入口、刷新控件的程序化动作和指针动作触发失败与重试。 | 核对浏览及重开不追加数据或额度请求；按触发路径记录实际合成调用及重试按钮状态。 |
| `ProviderSwitchPopoverTests/testEmptyPreferencesFirstOpenMeasuresMainProviderAndHealth` | UUID 空偏好套件首开，访问 Provider 与 Health。 | 同格核对主面板与两个同窗子页的内容和布局宽度，直接断言无摘要并留图。 |
| `ProviderSwitchPopoverTests/testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances` | 在真实弹窗分别注入长名称、首次失败、保留读数的刷新失败、额度缺失及 Health 告警，遍历中英文与浅深色。 | 确认及失败详情的长名称换行和操作可达，刷新失败保留读数和时间，首次失败显示独立提示，额度缺失与告警可见，失败格无摘要。逐格记录宽度与截图。 |
| `ProviderSwitchPopoverTests/testPointerCancelReturnRestoresFiltersAndScrollThenOpensHealthAndRetries` | 向测试弹窗投递进程内左键事件，进入 Provider、选择候选、取消、返回、查看 Health 并重试刷新。 | 核对取消无切换写入、原面板及筛选与实际滚动位置保持、Health 与刷新可达。关键页面同窗、同格测宽并留图。 |
| 独立签名验收 App | `run-macos-acceptance-app.sh` 使用唯一后缀创建独立签名 Debug App 与新的空 HOME。以空域运行，点击真实状态栏图标并重开，核对窗口宽度、启动及可用入口空态、无宽度选项和无摘要。正常退出后，在四个独立私有 HOME 上用下列 `open -n --env` 明确传入语言、外观及需要的旧宽度输入。验证原生呈现与启动边界。 | 记录签名 bundle 后缀、当次 HOME 标识、语言与模式、首开/重开宽度及空态画面。有长名称、操作失败或额度快照的可复现场景由注入宿主覆盖。空态结果单独记录。 |

```bash
t5_xctest AgentDeckAppTests/ProviderSwitchPopoverTests/testFixedWidthOnOpenAndReopenPreservesPreferencesWithAndWithoutLegacy280 \
  AgentDeckAppTests/ProviderSwitchPopoverTests/testProductionLayoutAndRouteLabelsAt420AcrossLanguagesAndAppearances \
  AgentDeckAppTests/ProviderSwitchPopoverTests/testLongProviderAndCredentialRemainReadableWithoutFooterSummary \
  AgentDeckAppTests/ProviderSwitchPopoverTests/testKeyboardInActiveProductionPopover \
  AgentDeckAppTests/ProviderSwitchPopoverTests/testPendingReopenAndAcceptedReadbackKeepExactClaudeTarget \
  AgentDeckAppTests/ProviderSwitchPopoverTests/testWarningHealthAndMultipleTargetsSurvivePickerReturn \
  AgentDeckAppTests/MenuBarChromeTests/testRefreshFailureAndFirstUseRenderAt420PointsInBothLanguagesAndThemes \
  AgentDeckAppTests/MenuBarViewModelTests/testRetainedSnapshotIsShownWhenRefreshTimesOut \
  AgentDeckAppTests/MenuBarViewModelTests/testRefreshPresentationMatrixKeepsAgeAttemptAndPublicationIndependent \
  AgentDeckAppTests/ProviderSwitchPopoverTests/testTypedFailureRetryAndFailedReadbackKeepTrustedRoute \
  AgentDeckAppTests/MenuBarChromeTests/testMissingFailureAndAttributionRowsAreQuietInBothClients \
  AgentDeckAppTests/ProviderSwitchPopoverTests/testOpenBrowseAndReturnDoNotRequestDataOrQuota \
  AgentDeckAppTests/MenuBarChromeTests/testKeyboardAndNativeRefreshActionsKeepTheirQuotaAuthorityOnRetry \
  AgentDeckAppTests/ProviderSwitchPopoverTests/testEmptyPreferencesFirstOpenMeasuresMainProviderAndHealth \
  AgentDeckAppTests/ProviderSwitchPopoverTests/testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances \
  AgentDeckAppTests/ProviderSwitchPopoverTests/testPointerCancelReturnRestoresFiltersAndScrollThenOpensHealthAndRetries

# 一次性启动验收副本，完成空域首开后退出该进程。
bash scripts/run-macos-acceptance-app.sh t5popover
# 每个组合退出上次副本后，使用一份新的物理 HOME。
t5_native_home=$(mktemp -d /private/tmp/agentdeck-menubar-acceptance.XXXXXX)
open -n --env AGENTDECK_TEST_HOME="$t5_native_home" \
  --env AGENTDECK_TEST_WIDTH=280 --env AGENTDECK_TEST_LOCALE=zh-Hans \
  --env AGENTDECK_TEST_APPEARANCE=light \
  apps/macos/build/acceptance/AgentDeckAcceptance-t5popover.app
# 复用上面的启动命令，另取 HOME，分别替换为 zh-Hans/dark、en/light、en/dark。
# 仅在本轮副本已退出后清理。
bash scripts/run-macos-acceptance-app.sh --cleanup t5popover
```

- **完成条件。** L3。核对原生定向用例实际通过，与已有证据一起按 A9 逐格登记。Widget 各支持尺寸及 CLI 窄终端采用各自的已有独立证据；装配后的同轮额度与刷新实测进入 A8、A9 记录。系统辅助功能和 Tab 导航按项目规则记为未执行。
- **稳定规格收口。** 到已授权的专题收口边界更新产品规格。[`cli-design.md`](../../specs/cli-design.md) 逐项处理 Desktop Application 的历史准备计数换行（第 3272 行）、客户端筛选全名（第 3330 行）、Menu-bar surface 宽度及摘要（第 3353–3359 行）、schema 不可用原因所在表面（第 3426 行），并调整 Antigravity 说明中的双端 Provider footer/switcher（第 852 行）。[`cli-manual.md`](../../specs/cli-manual.md) 处理两端 Provider 边界（第 142 行）和菜单栏表面、两端页脚的说明（第 1585–1590 行）。继续保留两端切换、独立 Health 和原刷新权限，核对手册第 1603–1605 行及规格 Quota refresh triggers 的触发规则。Widget 及 CLI 窄终端仅做边界回归。

### 定向 XCTest

在仓库根目录用 Bash 定义以下函数，再执行对应任务的选择器。构建阶段沿用调用者的 HOME 和 PATH，以便 mise 解析工具链。仅通过测试运行器变量向宿主传入隔离 HOME。每次调用先构建 Debug 应用所需的仓库本地 helper，再按 `scripts/test-macos-app.sh` 的约定另建验收 helper。后者限定在本轮普通 XCTest 根目录下，供任务 4 的合成客户端回放使用，不能用产品或已安装的 helper 替代。schema 矩阵仍以独立验收 HOME 启动。默认退出时注销构建产物并清理临时目录；如需提取结果，设置 `T5_KEEP_RESULTS=1` 并在取证后清理打印的目录。

```bash
t5_xctest() (
  set -e
  t5_test_root=$(mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXX)
  t5_home_root=$t5_test_root
  trap '
    bash scripts/unregister-macos-bundles.sh "$t5_test_root"
    if [[ ${T5_KEEP_RESULTS:-0} == 1 ]]; then
      echo "XCTest root $t5_test_root, HOME root $t5_home_root"
    else
      rm -rf -- "$t5_test_root" "$t5_home_root"
    fi
  ' EXIT
  if [[ ${T5_SCHEMA_MATRIX:-0} == 1 ]]; then
    t5_home_root=$(mktemp -d /private/tmp/agentdeck-menubar-acceptance.XXXXXX)
  fi
  mkdir -m 700 "$t5_home_root/home" "$t5_test_root/account"
  mkdir -p "$t5_test_root/AgentDeck.app/Contents/Helpers"
  export GOCACHE=/private/tmp/agent-deck-go-build GOMODCACHE=/private/tmp/agent-deck-go-mod
  unset AGENTDECK_ALLOW_DEBUG_REAL_STATE
  AGENTDECK_MACOS_BUILD_DIR="$t5_test_root" AGENTDECK_APP_CONFIGURATION=Debug \
    bash scripts/build-macos-app.sh
  go build -mod=vendor -tags agentdeck_acceptance \
    -o "$t5_test_root/AgentDeck.app/Contents/Helpers/agentdeck" ./cmd/agentdeck
  t5_selectors=()
  for t5_target in "$@"; do
    t5_selectors+=("-only-testing:$t5_target")
  done
  env -u AGENTDECK_ALLOW_DEBUG_REAL_STATE \
    TEST_RUNNER_HOME="$t5_home_root/home" TEST_RUNNER_CFFIXED_USER_HOME="$t5_home_root/home" \
    TEST_RUNNER_AGENTDECK_NATIVE_FIXTURE_ROOT="$t5_test_root" \
    TEST_RUNNER_AGENTDECK_TEST_HOME="$t5_home_root/home" \
    TEST_RUNNER_AGENTDECK_TEST_SCHEMA_ACCEPTANCE="${T5_SCHEMA_MATRIX:-0}" \
    xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck \
      -configuration Debug -destination 'platform=macOS' \
      -derivedDataPath "$t5_test_root/DerivedData" -parallel-testing-enabled NO \
      CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= \
      -resultBundlePath "$t5_test_root/results.xcresult" "${t5_selectors[@]}" test
  xcrun xcresulttool get test-results tests --path "$t5_test_root/results.xcresult"
)
```
