---
status: active
topic: menubar-popover-simplification
subject: refresh-entry-regression
---

# refresh-entry-regression 任务评审

## Round 1 — 2026-12-20

### `refresh-entry-regression` 独立评审 R1

- **对象。** 分支 `t3/menubar-popover-simplification`，HEAD `5b894f2c5e80193152f604cf98eb4e6a8c0a9d10`；候选为未提交的纯测试改动，5 个文件 +295/−4。`git diff HEAD -- apps | git hash-object --stdin` 开始与结束均为 `90b90a5317fcd1a904dd2dc8f38ac80de6b82df2`。
- **评审方法。** 冷上下文单评审者，只读。逐条对照 `tasks.md` 任务 4 一节与 `architecture.md`「刷新权限与装配」读 diff 和相关生产代码，然后在工作树外的私有临时克隆里（候选 diff 已应用，指纹一致）做隔离构建、运行五类选择器，并针对生产代码做 9 个变异。作者证据目录只作参考，结论均由本轮独立得出。
- **实际 harness / 模型 / 档位。** Claude Code，Claude Opus 5.5（`claude-opus-5-5`），默认档位。
- **结论。** 新用例对按钮、键盘、切换、合并和打开/返回这几个入口的断言有效：本轮做的 7 个入口变异都以运行时断言失败被杀死。但「周期」入口在 App 层的实际接线没有被覆盖：测试自己构造了与生产代码等价的闭包，生产接线改坏后全部用例仍通过，且作者证据没有写明这是合成覆盖。另外，任务规定的完成命令照原样运行无法通过。共 2 项未关闭发现。

#### 范围核对

- 改动只涉及该节允许的 5 个测试文件，`AgentDeckApp`、`AgentDeckShared` 生产代码无改动。
- 新用例：`MenuBarChromeTests/testPeriodicChecksShareCadenceAndOrdinaryRequestsCannotCreateButtonAuthority`、`MenuBarChromeTests/testKeyboardAndNativeRefreshActionsKeepTheirQuotaAuthorityOnRetry`、`ProviderSwitchPopoverTests/testOpenBrowseAndReturnDoNotRequestDataOrQuota`、`DesktopRefreshCoordinatorTests/testAutomaticTriggersStayPeriodicAndOnlyButtonGrantsExplicitQuota`、`DesktopRefreshSchedulerTests/testQueuedOrdinaryQuotaBurstCannotAcquireExplicitPermission`。另外修改了既有用例 `SwitchFlowTests/testConfirmationUsesExactlyTheResolvedOption`，并新增测试支持类型 `RefreshEntryProcess`。

#### 逐条入口覆盖

| 入口或要求 | 覆盖位置 | 结论 |
| --- | --- | --- |
| 独立 ⌘R | `MenuBarChromeTests.swift:623-627`：检查菜单项为 Command+R、selector 为 `keyboardRefresh`，再直接调用注入模型的 `refreshFromKeyboard()`，断言请求为 `--legacy-manual`，两端回放各一次 Claude、Antigravity 为零 | 模型层有效（变异 M6 被杀）。App 委托 `keyboardRefresh()` 转发到模型这一段没有覆盖（M9 存活）；作者证据已写明只测注入模型。并入 F1 |
| 成功切换 | `SwitchFlowTests.swift:39-63`：轮询切换状态回到 idle，再断言 `[periodic, legacy]` 及两端回放 | 有效（M7 被杀） |
| 普通 AppKit action（`performClick`） | `MenuBarChromeTests.swift:628-629`，失败及成功两轮 | 有效（M1 被杀） |
| 指针按钮 | `MenuBarChromeTests.swift:630-631`：真实的 `NSButton.mouseDown` 加进程内 mouseUp | 有效（M5 被杀） |
| 两类重试 | `performClick` 点「重试」和指针点「重试」，各断言标题与请求类型 | 有效（M5 互换重试类型后被杀） |
| 周期 | `MenuBarChromeTests.swift:550-584`（自建 driver 闭包，手动 tick）；`DesktopRefreshCoordinatorTests.swift:844`（虚拟时钟、`.periodic` 触发） | **覆盖不实**：协调器层有效，App 层 30 秒检查的接线与节拍没有覆盖（M4a、M4c 均存活）。见 F1 |
| 在途交错 | 快照暂停期间加入 6 个普通请求，合并为一次 `legacy`；调度层的本地请求在途时排入普通请求突发 | 有效（M2、M2b 被杀） |
| 仅打开或返回不产生新增请求 | `ProviderSwitchPopoverTests.swift:290-312`：打开、进出 Health、浏览 Provider 页并返回、关闭后重开，只有初始 `periodic`，快照刷新次数为 1 | 有效（M3 打开时加请求、M3b 从 Health 返回时加请求，均被杀） |
| 按钮无显式动作时不能靠合并取得显式权限 | 同「在途交错」，另有协调器顺序用例 | 有效（M2、M2b） |
| 相同请求合并不重复探测 | 6 个加入者里有两个 `.manual`，回放 Claude 只探测一次；调度层 4 个普通请求合并为一次 `.manual` | 有效 |
| 两端实际请求类型和命令计数 | `RefreshEntryProcess.check`：App 侧精确比对 `quota-refresh` 标志与随后的只读 `quota`，再用独立的验收 helper 加白名单 PATH 下的两个合成脚本回放，逐条请求比对 Claude 与 Antigravity 的完整调用列表；读取关闭后显式请求两端调用为零 | 有效。回放之后再比对一次命令记录，可以捕获异步排队晚到的请求 |

#### 发现

**MPS-T4-R1-F1 · P2 · App 层周期检查与 ⌘R 转发的接线未被覆盖，测试只验证了自建闭包，且证据没有标明是合成覆盖**

- **位置。** `apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift:555`（`DesktopRefreshPeriodicDriver { await coordinator.requestQuotaRefresh(manual: false) }`）与 `:623-627`。生产接线在 `apps/macos/AgentDeckApp/AgentDeckApp.swift:400-402`、`:607-618`、`:582-584`，周期常量在 `apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift:473`。
- **事实。** 周期用例里的 driver 闭包由测试自己写，内容复制了生产闭包。生产环境的 30 秒循环和它选择的请求类型都不会被执行。⌘R 用例只检查了菜单项的形状，然后直接调用注入模型；菜单项的 target 是测试宿主的 App 委托，持有的是另一个模型实例。
- **变异证据。** M4a 把 `AgentDeckApp.swift:401` 改为 `manual: true`，即每次 30 秒检查都变成 `--legacy-manual`，每个周期都会探测 Claude。M4c 把 `evaluatorInterval` 改为 60 秒。两者同时存在时，新周期用例、`DesktopRefreshSchedulerTests` 和 `DesktopRefreshCoordinatorTests` 共 116 项全部通过。M9 把 `keyboardRefresh()` 改为调用 `refreshFromButton()`，即 ⌘R 获得显式探测权限，`MenuBarChromeTests` 与 `SwitchFlowTests` 共 122 项全部通过。
- **为什么是问题。** 任务 4 要求按入口断言「两端实际请求类型和命令计数」，周期入口列在其中。30 秒检查是调用次数最多、探测成本最高的入口，其请求类型完全由这一行接线决定。用例名写着「ShareCadence」，作者证据对周期也没有说明是合成覆盖；`tasks.md` 要求「合成覆盖如实标明」。⌘R 部分作者已写明，但同属这个根因。
- **触发方式。** 改动 `AgentDeckApp.swift` 的 periodic driver 闭包、30 秒常量或 `keyboardRefresh()` 转发后，任务 4 的选择器仍然全部通过。
- **修法方向。** 只改测试无法到达私有的 App 委托接线，需要主控决定：(a) 授权在 T5 自有接线范围内加一个最小的生产接缝，例如由共享工厂同时供 `AgentDeckApp` 和测试构造周期 driver 与 ⌘R 动作，测试断言该工厂产出的请求类型，并用虚拟时钟钉住 30 秒节拍；或 (b) 在任务 4 记录中明确把周期 App 层接线与 ⌘R 转发登记为未覆盖或合成覆盖并写明残余风险，同时修正用例名中的「Cadence」措辞。

**MPS-T4-R1-F2 · P3 · 任务规定的完成命令照原样运行无法通过**

- **位置。** `apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift:48`；`docs/topics/menubar-popover-simplification/tasks.md` 中的「定向 XCTest」`t5_xctest` 定义及任务 4 的完成条件。
- **事实。** `RefreshEntryProcess.check` 要求 `AGENTDECK_NATIVE_FIXTURE_ROOT` 指向一个已构建 `agentdeck_acceptance` helper、形如 `/private/tmp/agentdeck-macos-xctest.XXXXXX` 的根目录，缺少时 `XCTUnwrap` 抛错。`t5_xctest` 既不构建验收 helper，也不传 `TEST_RUNNER_AGENTDECK_NATIVE_FIXTURE_ROOT`。作者在其复现说明中改用自定义命令，`scripts/test-macos-app.sh` 会提供该变量。
- **为什么是问题。** 任务 4 的完成条件写的是「运行 `t5_xctest …`」。照原样运行，4 个调用 `check` 的用例会报错，门禁证据无法按记录的命令复现。
- **触发方式。** 按 `tasks.md` 原样定义 `t5_xctest` 并运行任务 4 的五个选择器。
- **修法方向。** 由主控更新 `t5_xctest` 约定：增加验收 helper 构建步骤并传入 fixture 根目录，或在任务 4 一节写明这一前置条件及等价命令。用例不应改为跳过，跳过不计证据。

#### 不计入本任务的观察

- 测试里的自动触发（wake、sourceChange）直接调用 `requestFullRefresh(trigger:)`，生产代码走的是 `enqueueAutomaticRefresh`。本轮对后者做的提权变异 M8 已被既有用例 `DesktopRefreshCoordinatorTests/testManualRefreshBypassesBothDeadlines` 的时序断言杀死，所以不单列发现。
- 合并语义与账号策略方面没有发现需要转交 T4 或 T7 的问题。

#### 断言强度与稳定性

- **断言强度。** 未发现恒真断言。`host.refreshCount == before + 1` 在等待计数变化之后再做精确比较；回放之后再次比对命令记录，能捕获晚到的请求；读取关闭后显式请求两端调用为零，能防止回放脚本放行一切。`RecordingQuotaRefresher` 新增的 `refreshExplicitQuota` 覆盖了协议默认实现。本轮核对过：既有用例中调用 `requestExplicitManualRefresh` 的都不使用该替身，所以不会放宽它们。
- **修改的既有用例。** `testConfirmationUsesExactlyTheResolvedOption` 原有的目标、凭据、wrapper、当前路由和「刷新恰好 +1」断言全部保留。200 ms 墙钟睡眠改为等待切换状态回到 idle；生产代码 `SwitchController` 在 await `requestFullRefresh(.providerSwitch)` 之后才置 idle，所以这一改动更确定。初始刷新改为 `manualQuota: false`，只影响前置条件。结论：未放宽原有保护。
- **墙钟依赖。** 新的 App 层用例用 10 秒上限轮询条件，不是固定睡眠。`testOpenBrowseAndReturnDoNotRequestDataOrQuota` 复用既有 Fixture 的 2–3 秒 UI 等待。共享层用例用虚拟时钟与注入 transport。本轮运行时 1 分钟负载约 50–130，新用例全部通过，没有观察到负载敏感。没有在负载 500 时专门做压力复跑，这一点列为残余。

#### 隔离核对

- App 侧的 `EmbeddedHelperRunner` 注入记录 transport，只为 `state-location` 返回合成结果，不执行产品 helper，快照存储为 nil。
- 回放使用 `FoundationEmbeddedHelperProcess`，它整体替换子进程环境（`process.environment = environment`）：HOME 与账号根都是一次性子目录，PATH 只含临时 `bin`，里面是两个合成脚本。脚本收到未知参数即以 19 退出。验收 helper 使用临时 `--state-dir`。fixture 根目录先经过路径形状与非符号链接校验。
- 本轮回放日志中 Claude 与 Antigravity 的调用都只出现在合成脚本日志里，未触达真实客户端、账号或真实状态。

#### 所跑命令与结果

所有构建与测试都在私有临时根 `/private/tmp/agentdeck-macos-xctest.<6 位>` 中进行：一份候选克隆，隔离的 HOME、`CFFIXED_USER_HOME` 与 DerivedData，未设置 `AGENTDECK_ALLOW_DEBUG_REAL_STATE`。依次构建 `go build -mod=vendor -tags agentdeck_acceptance` 验收 helper、`AGENTDECK_APP_CONFIGURATION=Debug bash scripts/build-macos-app.sh`（`AGENTDECK_MACOS_BUILD_DIR` 指向临时根）和 `build-for-testing`。之后用 `test-without-building` 运行，并通过 `TEST_RUNNER_AGENTDECK_TEST_HOME`、`TEST_RUNNER_AGENTDECK_NATIVE_FIXTURE_ROOT` 指向临时根。这与作者复现说明的方式一致，因为 `t5_xctest` 原样不可用（F2）。

- **基线：** `-only-testing:AgentDeckAppTests/MenuBarChromeTests -only-testing:AgentDeckAppTests/ProviderSwitchPopoverTests -only-testing:AgentDeckAppTests/SwitchFlowTests -only-testing:AgentDeckSharedTests/DesktopRefreshSchedulerTests -only-testing:AgentDeckSharedTests/DesktopRefreshCoordinatorTests`，xcodebuild 退出码 0。xcresult 共 247 项通过，0 失败、0 跳过；各选择器的实际执行数为 MenuBarChromeTests 115、ProviderSwitchPopoverTests 10、SwitchFlowTests 7、DesktopRefreshSchedulerTests 22、DesktopRefreshCoordinatorTests 93。6 个新增或修改的用例都在其中且通过，日志里有 4 次两端回放记录。
- **清理：** 测试宿主 `AgentDeck.app`、`AgentDeckWidget.appex` 已按精确路径用 `scripts/unregister-macos-bundles.sh` 注销，复查无残留登记，临时根已删除。只停止过本轮自己启动的后台任务，未按名称杀进程，未执行任何 Homebrew 命令，未发送系统级按键，未验收系统辅助功能或 Tab 导航。

#### 变异与结果

每批都改动临时克隆里的生产代码，重新 `build-for-testing` 成功（构建退出码均为 0），只运行相关用例，然后还原；最终克隆指纹复核为候选值。「杀死」都以 `XCTAssertEqual failed` 运行时断言为据，没有编译失败。

| 编号 | 变异 | 运行的用例 | 结果 |
| --- | --- | --- | --- |
| M1 | 按钮普通 action 改走 `refreshFromButton()`（普通动作当成显式授权） | testKeyboardAndNative… | 杀死（`MenuBarChromeTests.swift:632`，出现 `--manual`） |
| M3b | Health「返回」时多发一次 `refresh()` | testOpenBrowseAndReturn… | 杀死（`:310` 命令比对、`:311` 刷新次数 2≠1） |
| M6 | `refreshFromKeyboard()` 改发显式请求 | testKeyboardAndNative… | 杀死（`:632`） |
| M7 | 成功切换后改发显式请求 | testConfirmationUsesExactly… | 杀死（`SwitchFlowTests.swift:53`） |
| M2b | 调度层合并两次旧手动时提升为显式 | testQueuedOrdinaryQuotaBurst…、testPeriodicChecks… | 突发用例被杀死（`DesktopRefreshSchedulerTests.swift:152`）。周期用例通过，因为它走的是全量请求合并路径，符合预期 |
| M5 | 重试类型互换（失败态下指针↔普通） | testKeyboardAndNative… | 杀死（`:632`） |
| M2 | 全量刷新请求合并时，两个绕过限制的普通请求得到显式权限 | testPeriodicChecks… | 杀死（`MenuBarChromeTests.swift:584`） |
| M3 | 打开 popover 时多发一次 `refresh()` | testOpenBrowseAndReturn…，另跑 testPeriodicChecks… 及两个共享类（与 M4 同批） | 打开用例被杀死（`:310`/`:311`），其余通过 |
| M4a + M4c | App 30 秒检查改为 `manual: true`；节拍 30→60 秒 | testPeriodicChecks…、DesktopRefreshSchedulerTests、DesktopRefreshCoordinatorTests | **存活**（116 项全过），见 F1 |
| M8 | `enqueueAutomaticRefresh` 改为绕过自动限制 | 五类全选择器 | 被既有用例 `testManualRefreshBypassesBothDeadlines` 杀死（`:1336`），随后该用例挂住，整批在 1 小时后台时限被停止；进程已确认退出，变异已还原 |
| M9 | App 委托 `keyboardRefresh()` 改调 `refreshFromButton()` | MenuBarChromeTests、SwitchFlowTests | **存活**（122 项全过），见 F1 |

#### 未覆盖范围

- App 委托的 30 秒检查接线、节拍和 ⌘R 转发（F1）。
- VoiceOver 显式回调按项目规则不验收；新用例也没有覆盖 `accessibilityPerformPress` 路径，按契约记为未执行。
- 没有在 500 级负载下复跑新 UI 用例。
- 没有重做作者 27 个变异中的其余项。
- A7–A9 装配后的同周期实测不属于本任务。

#### 评分

7/10。按钮、键盘、切换、合并和打开/返回的断言有效，两端回放设计严谨，隔离到位；扣分在于周期入口的 App 层接线覆盖不实且未披露（F1），以及完成命令无法照原样复现（F2）。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-20

### `refresh-entry-regression` 独立复评 R2

- **对象。** 分支 `t3/menubar-popover-simplification`，HEAD `5b894f2c5e80193152f604cf98eb4e6a8c0a9d10`；候选为未提交改动，apps 下 6 个文件：生产文件 `apps/macos/AgentDeckApp/AgentDeckApp.swift` +30/−24，另有 5 个测试文件；文档改动为 `docs/topics/menubar-popover-simplification/tasks.md` +31/−11（候选 blob `dc994c6a22020241767d4f723ea723022f67566b`）。`git diff HEAD -- apps | git hash-object --stdin` 开始与结束均为 `af5062d4c8c6421f3cc6030b130da4874253f407`；每个变异还原后都复核到同一值。
- **评审方法。** 冷上下文单评审者，只读。先读 Round 1 记录，再逐行对照 HEAD 读生产 diff 与 `tasks.md` diff，依据为任务 4 一节、`t5_xctest` 定义、`architecture.md`「刷新权限与装配」及 `review-records.md`。之后在工作树外的私有临时克隆里应用候选 diff（指纹一致），从 `tasks.md` 原文提取 `t5_xctest` 函数，在仓库根目录用 Bash 按文档命令运行任务 4 的五类选择器，并做 7 个单项变异：每个单独构建，只跑相关用例，带时限。作者证据只作参考，结论均由本轮独立得出。
- **实际 harness / 模型 / 档位。** Claude Code，Claude Opus 5.5（`claude-opus-5-5`），默认档位。
- **结论。** 生产接缝行为不变。主控点名的三个变异（周期请求改 `manual: true`、节拍改 60 秒、⌘R 转发改走按钮路径）现在都会被运行时断言杀死，所以 R1-F1 关闭。但新周期用例声称覆盖「一次禁用、一次启用」两次检查，实际上禁用那次检查的效果观察不到：去掉循环里的读取门控后，用例照样通过；App 侧选用哪个偏好作为门控也没有任何用例覆盖。此外，文档里的 `t5_xctest` 新加了 `export HOME`，在本机默认 PATH 下第一步构建就失败，所以 R1-F2 仍然 OPEN。共 1 项新发现，1 项上轮发现未关闭。

#### 上轮发现处置

**MPS-T4-R1-F1 · CLOSED**

- **生产接缝行为不变（逐行核对）。**
  - 请求类型：`DesktopRefreshPeriodicDriver(coordinator:)`（`AgentDeckApp.swift:276-280`）仍以弱引用 coordinator 调用 `requestQuotaRefresh(manual: false)`，与 HEAD 的闭包逐字相同。App 在 `:434` 使用它。
  - 循环：`runQuotaSchedule`（`:282-290`）默认等待为 `Task.sleep(for:)`，节拍取 `Self.evaluatorInterval`，即 Shared 中未改动的 30 秒常量。循环仍然先等待再检查；等待抛错（取消）时退出，委托消失时 `quotaEnabled()` 返回 nil，循环同样退出。这与 HEAD 中「`catch { return }`」加「`guard let self else { return }`」的组合等价。`while !Task.isCancelled` 未改。
  - 隔离：`DesktopRefreshPeriodicDriver` 为 `@MainActor`，所以扩展方法与门控闭包仍在主 actor 上执行，与 HEAD 一致。
  - 引用：`quotaSchedule` 任务改为强捕获 `periodicDriver`。driver 只弱持有 coordinator，不引用委托，所以没有引用环；委托本身在 App 生命周期内常驻。
  - 启停：停止路径 `quotaSchedule?.cancel()` 和 `periodicDriver.cancel()`（`:569-570`）、唤醒观察者、`.claude.json` 文件监视都未改动，也没有引入第二个循环。
  - 注释：删掉的只是 HEAD 中 Codex PR #5 第十二轮评审的历史注释，保留了「Reading alone gates the probe, even when alert delivery is disabled」的语义。
- **⌘R。** 菜单项改为 `#selector(MenuBarViewModel.keyboardRefresh)`，target 为委托持有的同一 `model`。该方法（`:293-297`）只调用 `refreshFromKeyboard()`。HEAD 中委托上的私有转发方法已删除，仓库里没有其他调用方。`NSMenuItem.target` 是弱引用，而 model 由委托以 `private let` 强持有，所以与 HEAD 的生命周期一致。
- **测试确实经过生产构造。** 周期用例（`MenuBarChromeTests.swift:555`、`:582`）直接使用 App 所用的 `DesktopRefreshPeriodicDriver(coordinator:)` 与 `runQuotaSchedule`，没有另抄一份。虚拟等待函数只累加生产传入的时长，`:589` 钉住 `[30 s, 60 s]`。⌘R 用例从测试宿主真实主菜单取出 Command+R 菜单项，断言 selector 为 `keyboardRefresh`、target 是 `MenuBarViewModel`，再用 `NSApp.sendAction` 把同一 selector 派发给注入模型，因此覆盖到实际的转发方法。target 不是同一实例这一点由类型断言兜底；本轮也没有发送系统按键。
- **变异证据。** MA（周期请求改 `manual: true`）被杀，`:592` 末次请求出现 `--legacy-manual`。MB（`evaluatorInterval` 改 60 秒）被杀，`:589` 观察到 `[60 s, 120 s]`。MC（`keyboardRefresh` 改调 `refreshFromButton()`）被杀，`:644` 键盘请求出现 `--manual`。MG（删掉 `refresh.target = model`，即 ⌘R 静默失效）被杀，`:636` 的类型断言失败。四项都是运行时断言失败，构建均退出 0。
- **依据。** R1-F1 点名的 App 层请求类型、30 秒节拍和 ⌘R 转发现已全部受保护。门控方面的残余缺口是这次修复的用例设计新引入的，单列为 R2-F1。

**MPS-T4-R1-F2 · OPEN（P3，原因变化）**

- **已改善。** 任务 4 一节写明了前置条件：加载函数、构建独立的 `agentdeck_acceptance` helper、在启动前通过 `TEST_RUNNER_AGENTDECK_NATIVE_FIXTURE_ROOT` 传入夹具根，缺少时测试必须失败。函数中的根目录形状 `/private/tmp/agentdeck-macos-xctest.XXXXXX`（6 位）、helper 路径 `AgentDeck.app/Contents/Helpers/agentdeck`、`account` 子目录，都与 `RefreshEntryProcess.check` 和 `scripts/test-macos-app.sh` 一致。diff 只改了任务 4 一节与「定向 XCTest」，没有动任务状态表或其他任务节。用例没有被改为跳过。
- **仍未通过。** 我在仓库根目录用 Bash 加载文档原文中的函数，按任务 4 的命令执行（加 `T5_KEEP_RESULTS=1` 以便提取结果）。函数退出 1，第一步构建之前就失败：`mise ERROR go is not a valid shim`。原因是新函数在 `tasks.md:138` 执行 `export HOME="$t5_home_root/home"`，之后才调用 `bash scripts/build-macos-app.sh`（`:142`）和 `go build`（`:143`）。本机的 `bash`、`go` 由 mise shim 解析，HOME 换成空临时目录后，mise 认为全局配置未受信任，shim 就失败了。在被评审工作树里做的只读探针得到同样结果：`HOME=<临时> bash -c …` 报 `Config files in …/.config/mise/config.toml are not trusted`。HEAD 版本的 `t5_xctest` 没有导出 HOME，所以这是本次修订新引入的问题。`scripts/test-macos-app.sh` 也是用调用者自己的 HOME 构建 Go helper 和 App。
- **对照运行。** 把 PATH 里的 mise shims 目录去掉、其余不变，再执行同一函数和同一命令，退出码为 0，五类选择器全部通过（计数见下）。可见失败只取决于 PATH 中有没有 mise shim，与候选用例本身无关。
- **触发方式。** 在本项目的主力 macOS 开发机上，于默认 PATH（含 mise shims）的 Bash 会话中照 `tasks.md` 加载函数，再运行任务 4 的命令。
- **修法方向。** 不要在整个函数里导出临时 HOME。构建 App 与 `go build` 时保留调用者的 HOME，与 `test-macos-app.sh` 一致；测试 HOME 只通过 `TEST_RUNNER_AGENTDECK_TEST_HOME`、`CFFIXED_USER_HOME` 等测试专用变量和独立 DerivedData 传入。或者在文档中写明 PATH 前置条件并给出可用的等价命令。改完后按文档原文在含 mise shims 的默认 Bash 会话中复跑一次。

#### 新发现

**MPS-T4-R2-F1 · P2 · 周期用例的「禁用检查」观察不到，循环和 App 两层的读取门控都没有受保护**

- **位置。** 测试：`apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift:579-592`。生产：`apps/macos/AgentDeckApp/AgentDeckApp.swift:287-288`（循环把门控值传给 `tick`）、`:628`（App 选择 `preferences.quotaProbeEnabled` 作为门控）。
- **事实。** 用例注释写着「Advance the production loop through one disabled and one enabled check」。但虚拟等待函数不会挂起，两次检查紧接着发生。`tick` 在已有在途请求时直接返回（`DesktopRefreshScheduler.swift:485`，`quotaTask == nil` 守卫）。所以「第一次（禁用）检查就发出请求、第二次被在途去重吞掉」和「第一次跳过、第二次发出」得到的命令序列完全相同，都是 `[periodic, legacy, periodic]`。另外，用例传入的是自己写的 `quotaEnabled` 闭包，App 侧 `:628` 读的是哪个偏好，没有任何用例触及。
- **变异证据。**
  - MD 把 `:288` 改为 `await tick(quotaEnabled: true)`，即循环无视读取开关。周期用例通过（TEST=0）。
  - MF 把 `:628` 改为 `runQuotaSchedule { self == nil ? nil : true }`，即 App 不再读取偏好。`MenuBarChromeTests` 与 `SwitchFlowTests` 共 122 项全部通过。
  - 对照：ME 把等待与检查的顺序对调，即首次检查立即触发，在 `:589` 被杀，观察到 `[0 s, 30 s]`。所以失守的只是门控这一维。
- **为什么是问题。** 任务 4 一节（本次修订）要求接缝「保留原请求、节拍及准入条件」。读取开关是 requirements 规定的准入条件，而且默认关闭；HEAD 注释里记录的 Codex PR #5 P1 正是关于这个门控。用例名和注释给出了「禁用检查已验证」的保证，实际上没有验证；作者证据也说「读取偏好决定是否 tick」，没有标明这一点未被覆盖。
- **触发场景。** 读取关闭（默认）的用户。上面任一处回归后，App 每 30 秒都会启动 helper 执行 `desktop quota-refresh`。helper 侧还有一道开关（本轮回放中，读取关闭时显式请求两端调用为零），所以这是一道防线被拆掉而不被发现，而不是直接探测客户端；但 App 侧镜像偏好与核心设置不一致时，就只剩这一道防线。
- **修法方向。**
  - 让禁用检查可以观察：例如第二次 `quotaEnabled` 被调用时断言 `driver.hasActiveQuotaRequest == false`；或者在等待闭包里，第一次检查之后先 `await driver.waitForQuotaIdle()`，再比对命令记录没有增加。这只需要改测试。
  - App 门控来源：可以在已授权的接缝范围内让 `runQuotaSchedule` 接收 `DesktopPreferences`（或等价的只读来源），由扩展内部读取 `quotaProbeEnabled`，测试再用隔离的偏好套件做「关→开」切换。也可以由主控决定，把 App 侧门控来源登记为合成覆盖并写明残余风险。

#### 修复是否引入新问题

- 入口覆盖：R1 确认有效的按钮、指针、两类重试、成功切换、合并、打开/返回用例仍在，本轮基线全部通过；4 处 `Refresh entry replay` 输出与预期请求序列一致（`MenuBarChromeTests.swift:644`、`:592`，`ProviderSwitchPopoverTests.swift:310`，`SwitchFlowTests.swift:53`）。
- 断言：diff 中没有删除任何 `XCTAssert*`，也没有新增 `XCTSkip` 或按环境条件提前返回的分支。⌘R 用例从「直接调用注入模型的方法」加强为「读取真实菜单绑定，并经 selector 派发」。
- 隔离：`RefreshEntryProcess` 与 R1 相同。App 侧的 transport 只为 `state-location` 返回合成结果；回放子进程整体替换环境，HOME 与账号根都是一次性子目录，PATH 只含两个合成脚本；夹具根先经过路径形状与非符号链接校验。
- 范围：生产改动只在 `AgentDeckApp.swift`，只涉及周期 driver 构造、循环和 ⌘R 转发。`AgentDeckShared`、Widget、合并逻辑和账号策略都未改动。

#### 所跑命令与结果

所有构建与测试都在工作树外的私有克隆中进行（候选 diff 已应用，指纹一致）。测试根由文档函数自建，形如 `/private/tmp/agentdeck-macos-xctest.<6 位>`。

- **按文档原样运行：** 在仓库根目录用 Bash 加载从 `tasks.md` 提取的 `t5_xctest`，然后执行 `T5_KEEP_RESULTS=1 t5_xctest AgentDeckAppTests/MenuBarChromeTests AgentDeckAppTests/ProviderSwitchPopoverTests AgentDeckAppTests/SwitchFlowTests AgentDeckSharedTests/DesktopRefreshSchedulerTests AgentDeckSharedTests/DesktopRefreshCoordinatorTests`。退出 1，失败于 mise shim（R1-F2）。
- **去掉 mise shims 的 PATH 下运行同一函数：** 退出 0，`** TEST SUCCEEDED **`。由 `xcresulttool get test-results tests` 按套件统计：MenuBarChromeTests 115 通过、ProviderSwitchPopoverTests 10、SwitchFlowTests 7、DesktopRefreshSchedulerTests 22、DesktopRefreshCoordinatorTests 93，合计 247 项，0 失败、0 跳过。修复涉及的用例都在其中且通过。本轮 1 分钟负载约 49–97，没有出现超时，也没有重跑。
- **变异：** 每个变异只改一处，在保留的测试根上单独执行 `build-for-testing`（上限 1500 秒），再用同样的 `TEST_RUNNER_AGENTDECK_NATIVE_FIXTURE_ROOT`、`TEST_RUNNER_AGENTDECK_TEST_HOME` 执行 `test-without-building`（上限 600 秒），只跑相关的一条用例或一类用例。之后还原，并复核指纹为候选值。构建均退出 0。

| 编号 | 变异 | 运行的用例 | 结果 |
| --- | --- | --- | --- |
| MA | 接缝周期请求改 `manual: true` | testPeriodicChecks… | 杀死（`:592`，末次请求为 `--legacy-manual`） |
| MB | `evaluatorInterval` 30→60 秒 | testPeriodicChecks… | 杀死（`:589`，`[60 s, 120 s]`） |
| MC | `MenuBarViewModel.keyboardRefresh` 改调 `refreshFromButton()` | testKeyboardAndNative… | 杀死（`:644`，出现 `--manual`） |
| MD | 循环无视门控：`tick(quotaEnabled: true)` | testPeriodicChecks… | **存活**，见 R2-F1 |
| ME | 首次检查立即触发（检查在等待之前） | testPeriodicChecks… | 杀死（`:589`，`[0 s, 30 s]`） |
| MF | App 门控闭包恒为 true | MenuBarChromeTests、SwitchFlowTests | **存活**（122 项全过），见 R2-F1 |
| MG | 删除 `refresh.target = model`（⌘R 失效） | testKeyboardAndNative… | 杀死（`:636`） |

强引用 coordinator 的变异没有做：它不会产生可观察的行为差异（driver 不被 coordinator 持有，不构成引用环），所以只做了上文的代码核对。

- **清理：** 测试根按精确路径用 `scripts/unregister-macos-bundles.sh` 注销，`lsregister -dump` 复查无残留。测试根与私有克隆都已删除。只停止过本轮自己启动的任务，未按名称杀进程，未执行 Homebrew 命令，未发送系统按键，未读写真实 `~/.agentdeck` 或真实 App Group，未调用真实客户端。按项目规则，系统辅助功能与 Tab 导航不验收。

#### 未覆盖范围

- App 侧门控来源与 `quotaSchedule` 任务的实际启停（R2-F1 的 MF 部分），以及真实按键经 `NSMenu.performKeyEquivalent` 的派发（本轮按安全约束不发送系统按键）。
- 没有在 500 级负载下复跑 UI 用例。
- A7–A9 装配后的同周期实测不属于本任务。

#### 评分

7/10。生产接缝行为不变，R1-F1 点名的请求类型、节拍和 ⌘R 转发已经受到有效保护，隔离与既有覆盖也都保持住了。扣分在于新周期用例对读取门控给出了没有兑现的覆盖声明（R2-F1），以及文档命令在本机默认环境下仍然无法照原样跑通（R1-F2）。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 3 — 2026-12-20

### `refresh-entry-regression` 独立复评 R3

- **对象。** 分支 `t3/menubar-popover-simplification`，HEAD `5b894f2c5e80193152f604cf98eb4e6a8c0a9d10`；候选为未提交改动，共 7 个文件（+382/−39）：生产文件 `apps/macos/AgentDeckApp/AgentDeckApp.swift`（+31/−24），5 个测试文件（`apps/macos/AgentDeckAppTests/{MenuBarChromeTests,ProviderSwitchPopoverTests,SwitchFlowTests}.swift`、`apps/macos/AgentDeckTests/{DesktopRefreshCoordinatorTests,DesktopRefreshSchedulerTests}.swift`），以及文档 `docs/topics/menubar-popover-simplification/tasks.md`（+31/−11，blob `3eff74eaefdbc9a4704a204ae6629ce97b031e53`）。候选指纹 `git diff HEAD -- apps | git hash-object --stdin` 在复评开始与结束时核对均为 `6d82c2245e192ab1acab1d7b7195320d51374f2f`。
- **评审方法。** 冷上下文单评审者，只读，不改动工作树任何文件。逐行核对 `AgentDeckApp.swift`、`MenuBarChromeTests.swift` 与 `tasks.md` 相对 HEAD 的完整 diff，对照 `tasks.md` 任务 4 一节、`定向 XCTest`、`architecture.md`「刷新权限与装配」及 Round 1/Round 2 评审记录，检查生产接缝是否行为不变、旧发现是否真正关闭及是否引入新问题。随后在私有临时副本（排除 `.git` 与构建产物）中照 `tasks.md` 原文提取 `t5_xctest`，在默认 Bash 环境（保留调用者 `HOME` 与含 mise shims 的默认 `PATH`）直接运行任务 4 的五类选择器并核对 `xcresult` 与回放日志；最后在同一临时副本中串行执行 8 项定向生产变异，逐项确认构建成功且被具体测试用例的运行时断言杀死。结束时注销临时 bundle、删除全部临时目录并复核工作树状态与候选指纹。
- **实际 harness / 模型 / 档位。** Antigravity，Gemini Neon（High）。
- **结论。** 生产接缝与 HEAD 行为严格等价，未引入范围外改动或新缺陷。`MPS-T4-R1-F2` 与 `MPS-T4-R2-F1` 均已由直接运行与变异证据确认关闭，`MPS-T4-R1-F1` 维持关闭。文档原文中的 `t5_xctest` 在默认本机环境下照抄运行即通过（247/247，0 失败、0 跳过），8 项定向变异全部在编译通过后被对应运行时断言杀死。本轮无未关闭发现，判定 PASS。

#### 生产改动行为一致性核对

对照 `git diff HEAD -- apps/macos/AgentDeckApp/AgentDeckApp.swift`（+31/−24）与 `apps/macos/AgentDeckApp/DesktopPreferences.swift`、`apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift` 逐处核对：

| 改动处 | 核对维度 | 改动前（HEAD）与改动后对照结论 |
| --- | --- | --- |
| `DesktopRefreshPeriodicDriver.init(coordinator:)`（`AgentDeckApp.swift:275-280`）及调用处（`:435`） | 请求类型、弱引用 | 仍构造 `{ [weak coordinator] in await coordinator?.requestQuotaRefresh(manual: false) }`，与 HEAD `:400-402` 逐字等价。 |
| `DesktopRefreshPeriodicDriver.runQuotaSchedule(sleep:preferences:)`（`:282-291`）及 `startBackgroundSchedules()`（`:627-630`） | 默认值与偏好键名 | 门控读取 `preferences.quotaProbeEnabled`，对应 `DesktopPreferences.Key.quotaProbeEnabled`（`"quota.probeEnabled"`，`DesktopPreferences.swift:84, 124-126, 149`），空 `UserDefaults` 下默认返回 `false`，与 HEAD 一致。 |
| 同上 | 读取时机与取消 | 维持 `while !Task.isCancelled` 先等待后检查；默认 `sleep` 为 `Task.sleep(for: Self.evaluatorInterval)`（30 秒）；等待抛错即退出；醒来后每次调用 `preferences()`（委托释放时 `self?.preferences` 返回 `nil` 并退出，等价于 HEAD 的 `guard let self else { return }`），再现场读取 `preferences.quotaProbeEnabled` 并调用 `await tick(quotaEnabled: enabled)`，不提前缓存开关值。 |
| 同上 | 线程 / Actor 隔离与生命周期 | `DesktopRefreshPeriodicDriver`、`DesktopPreferences` 与 `AgentDeckApplicationDelegate` 均为 `@MainActor`，扩展方法及 `quotaSchedule = Task { [weak self, periodicDriver] in ... }` 全部运行在主 actor；`periodicDriver` 仅弱引用 `coordinator`，不形成引用环；`applicationWillTerminate`（`:569-570`）照旧取消 `quotaSchedule` 与 `periodicDriver`。 |
| `MenuBarViewModel.keyboardRefresh()`（`:294-298`）及 `installMainMenu()`（`:590-591`） | ⌘R 转发与菜单生命周期 | 菜单项从 `target = self`、`#selector(AgentDeckApplicationDelegate.keyboardRefresh)` 改为 `target = model`、`#selector(MenuBarViewModel.keyboardRefresh)`，内部仍只调用 `refreshFromKeyboard()`；仓库无 `validateMenuItem` 实现，`model` 由委托 `private let` 强持有，与 HEAD 行为及生命周期一致。 |

#### 上轮发现处置

**MPS-T4-R1-F1 · CLOSED（维持关闭）**

- **证据。** App 层周期请求类型（`manual: false`）、30 秒节拍（`DesktopRefreshPeriodicDriver.evaluatorInterval`）与 ⌘R 转发（`MenuBarViewModel.keyboardRefresh()`）均由共享接缝与测试覆盖；本轮变异 M4、M5、M6、M7 全部被运行时断言杀死。

**MPS-T4-R1-F2 · CLOSED**

- **位置。** `docs/topics/menubar-popover-simplification/tasks.md:76-84`（任务 4 一节）与 `:118-160`（`定向 XCTest` 中的 `t5_xctest` 定义）。
- **核对事实。** `t5_xctest` 已移除 Round 2 导致 mise shim 失败的 `export HOME=...`，明确说明构建阶段沿用调用者 `HOME` 与 `PATH`；测试宿主隔离仅通过 `TEST_RUNNER_HOME`、`TEST_RUNNER_CFFIXED_USER_HOME`、`TEST_RUNNER_AGENTDECK_TEST_HOME`、`TEST_RUNNER_AGENTDECK_NATIVE_FIXTURE_ROOT`、`TEST_RUNNER_AGENTDECK_TEST_SCHEMA_ACCEPTANCE` 与独立 `-derivedDataPath "$t5_test_root/DerivedData"` 实现，并清除 `AGENTDECK_ALLOW_DEBUG_REAL_STATE`，退出时注销临时 bundle 并清理目录。
- **运行证据。** 在默认 Bash 会话（保留调用者 `HOME`，默认 `PATH` 含 mise shims，`which bash` 指向 mise shim）中直接从 `tasks.md` 提取原文 `t5_xctest`，于临时副本根目录照抄执行任务 4 规定的五类选择器命令：退出码 `0`，日志出现 `** TEST SUCCEEDED **`，`xcresulttool` 统计 247/247 通过，0 失败、0 跳过，4 处合成回放全部记录预期双端调用。额外核对 `PATH` 前置 mise shims 目录时 `bash` 与 `go version` 均正常执行。

**MPS-T4-R2-F1 · CLOSED**

- **位置。** 生产：`apps/macos/AgentDeckApp/AgentDeckApp.swift:282-291`、`:627-630`；测试：`apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift:552-606`。
- **核对事实。**
  1. App 与测试现已共用 `DesktopRefreshPeriodicDriver.runQuotaSchedule(sleep:preferences:)` 中的 `let enabled = preferences.quotaProbeEnabled` 读取，App 侧仅传入 `{ self?.preferences }`，不再存在测试自写门控闭包绕过生产偏好选择的问题。
  2. `testPeriodicChecksShareCadenceAndOrdinaryRequestsCannotCreateButtonAuthority` 使用独立 `UserDefaults(suiteName:)` 与 `StubLoginItemRegistrar()` 构造 `DesktopPreferences`，先置 `quotaProbeEnabled = false`。在第 1 次 30 秒禁用检查结束后、第 2 次检查开始前，用例立即断言 `XCTAssertFalse(driver.hasActiveQuotaRequest)`（`:591`）、执行 `await driver.waitForQuotaIdle()`（`:592`）并断言 `afterDisabled == beforeTicks`（`:594`），从而真正观察到禁用态未触发请求；随后将 `preferences.quotaProbeEnabled = true`（`:595`）放行第 2 次 60 秒检查，最后断言 `checks == [.seconds(30), .seconds(60)]`（`:602`）、`host.refreshCount == 2`（`:604`）和 `process.check([.periodic, .legacy, .periodic])`（`:605`）。
- **变异证据。** 见下方变异表 M1（门控恒为 `true`）、M2（门控恒为 `false`）、M3a（误读 `quotaAlertsEnabled`）、M3b（误读 `automaticUpdateEnabled`）：四项变异均编译通过（`BUILD_RC=0`），并全部在 `MenuBarChromeTests/testPeriodicChecksShareCadenceAndOrdinaryRequestsCannotCreateButtonAuthority()` 中被具体运行时断言杀死（`TEST_RC=65`）。

#### 新发现

无。

- 范围与卫生：`git diff --check HEAD` 无空白或格式告警；`tasks.md` 仅修订任务 4 与 `定向 XCTest` 两处，未动状态表或其他任务；未删除任何既有断言，也未新增 `XCTSkip`。
- 隔离核对：`MenuBarChromeTests.swift:552-556` 的测试偏好套件在 `defer` 中清理；`RefreshEntryProcess` 仅对 `state-location` 返回合成结果，双端回放使用独立 `agentdeck_acceptance` helper、隔离 `HOME` / `account` / `--state-dir` 与白名单临时 `PATH` 脚本，未触达真实 `~/.agentdeck`、真实 App Group 或真实客户端。

#### 变异与结果

所有变异均在工作树外的私有临时副本中进行，复用隔离测试根的 `DerivedData` 与独立 `agentdeck_acceptance` helper；每项单独执行 `build-for-testing`（全部 `BUILD_RC=0`，确认无编译失败），随后 `test-without-building` 仅运行受影响的单个测试用例，从各次独立 `.xcresult` 与测试日志提取失败用例名及断言位置，然后还原源文件。

| 编号 | 变异位置与内容 | 运行及失败的用例名 | 失败证据与结果 |
| --- | --- | --- | --- |
| M1 | 门控恒为真：`AgentDeckApp.swift:288` 改为 `let enabled = true` | `MenuBarChromeTests/testPeriodicChecksShareCadenceAndOrdinaryRequestsCannotCreateButtonAuthority()` | **杀死**（`BUILD_RC=0`，`TEST_RC=65`；`MenuBarChromeTests.swift:591` `XCTAssertFalse failed`、`:594` 与 `:605` 命令序列不匹配） |
| M2 | 门控恒为假：`AgentDeckApp.swift:288` 改为 `let enabled = false` | `MenuBarChromeTests/testPeriodicChecksShareCadenceAndOrdinaryRequestsCannotCreateButtonAuthority()` | **杀死**（`BUILD_RC=0`，`TEST_RC=65`；`MenuBarChromeTests.swift:605` 缺少第 3 组周期命令） |
| M3a | 误读其他偏好键（告警开关）：`AgentDeckApp.swift:288` 改为 `let enabled = preferences.quotaAlertsEnabled` | `MenuBarChromeTests/testPeriodicChecksShareCadenceAndOrdinaryRequestsCannotCreateButtonAuthority()` | **杀死**（`BUILD_RC=0`，`TEST_RC=65`；`MenuBarChromeTests.swift:605` 开启 `quotaProbeEnabled` 后仍未发周期请求） |
| M3b | 误读其他偏好键（自动更新开关）：`AgentDeckApp.swift:288` 改为 `let enabled = preferences.automaticUpdateEnabled` | `MenuBarChromeTests/testPeriodicChecksShareCadenceAndOrdinaryRequestsCannotCreateButtonAuthority()` | **杀死**（`BUILD_RC=0`，`TEST_RC=65`；`MenuBarChromeTests.swift:591` `XCTAssertFalse failed`、`:594` 与 `:605` 禁用态误发周期请求） |
| M4 | 节拍间隔改掉：`DesktopRefreshScheduler.swift:473` 改为 `.seconds(60)` | `MenuBarChromeTests/testPeriodicChecksShareCadenceAndOrdinaryRequestsCannotCreateButtonAuthority()` | **杀死**（`BUILD_RC=0`，`TEST_RC=65`；`MenuBarChromeTests.swift:602` 观察到 `[60.0 seconds, 120.0 seconds]` 不等于 `[30.0 seconds, 60.0 seconds]`） |
| M5 | ⌘R 不再转发：`AgentDeckApp.swift:295-297` 清空 `keyboardRefresh()` 方法体 | `MenuBarChromeTests/testKeyboardAndNativeRefreshActionsKeepTheirQuotaAuthorityOnRetry()` | **杀死**（`BUILD_RC=0`，`TEST_RC=65`；`MenuBarChromeTests.swift:650` 抛出 `timedOut`，未触发刷新） |
| M6 | ⌘R 误升为显式按钮权限：`AgentDeckApp.swift:296` 改为 `refreshFromButton()` | `MenuBarChromeTests/testKeyboardAndNativeRefreshActionsKeepTheirQuotaAuthorityOnRetry()` | **杀死**（`BUILD_RC=0`，`TEST_RC=65`；`MenuBarChromeTests.swift:657` 键盘请求出现 `--manual` 而非 `--legacy-manual`） |
| M7 | 周期请求误改为手动：`AgentDeckApp.swift:278` 改为 `requestQuotaRefresh(manual: true)` | `MenuBarChromeTests/testPeriodicChecksShareCadenceAndOrdinaryRequestsCannotCreateButtonAuthority()` | **杀死**（`BUILD_RC=0`，`TEST_RC=65`；`MenuBarChromeTests.swift:605` 末次周期请求出现 `--legacy-manual`） |

#### 所跑命令与测试结果

- **基线命令。** 在临时副本根目录，于默认 Bash 会话中加载 `docs/topics/menubar-popover-simplification/tasks.md` 原文定义的 `t5_xctest`，执行：
  `T5_KEEP_RESULTS=1 t5_xctest AgentDeckAppTests/MenuBarChromeTests AgentDeckAppTests/ProviderSwitchPopoverTests AgentDeckAppTests/SwitchFlowTests AgentDeckSharedTests/DesktopRefreshSchedulerTests AgentDeckSharedTests/DesktopRefreshCoordinatorTests`
- **基线结果。** 退出码 `0`，`** TEST SUCCEEDED **`。`xcrun xcresulttool get test-results tests` 统计共 **247 项执行，247 项通过，0 失败，0 跳过**：
  - `AgentDeckAppTests/MenuBarChromeTests`：115 / 115 通过
  - `AgentDeckAppTests/ProviderSwitchPopoverTests`：10 / 10 通过
  - `AgentDeckAppTests/SwitchFlowTests`：7 / 7 通过
  - `AgentDeckSharedTests/DesktopRefreshSchedulerTests`：22 / 22 通过
  - `AgentDeckSharedTests/DesktopRefreshCoordinatorTests`：93 / 93 通过
- **关键用例与回放确认。** 6 个本任务新增或修订用例全部实际执行并通过；日志记录 4 处完整双端回放（`MenuBarChromeTests.swift:657`、`MenuBarChromeTests.swift:605`、`ProviderSwitchPopoverTests.swift:310`、`SwitchFlowTests.swift:53`），且读取关闭后的显式请求回放中 `claude` 与 `agy` 调用均为 `[]`。
- **清理与边界。** 结束时通过 `scripts/unregister-macos-bundles.sh` 注销临时测试根并删除临时副本与测试根，`lsregister -dump` 复查无残留；未改动工作树任何文件，未触达真实 `~/.agentdeck`、真实 App Group 或真实客户端，未执行 `brew`、`security` 或按名杀进程；工作树候选指纹结束复核仍为 `6d82c2245e192ab1acab1d7b7195320d51374f2f`。

#### 未覆盖范围

- `AgentDeckApplicationDelegate.startBackgroundSchedules()` 在真实进程启动后的任务生命周期与系统级按键经 `NSMenu.performKeyEquivalent` 的派发（受不发送系统按键约束）。
- 系统辅助功能（VoiceOver 等）与 Tab 键盘导航按项目既定规则不验收。
- A7–A9 装配后的同发布周期实测不属于本任务。

#### 评分

9/10。生产接缝精简且与 HEAD 行为严格一致，文档命令在本机默认环境下照抄即通，247/247 全部通过且 8 项涵盖门控、偏好键、节拍、⌘R 转发与请求类型的定向变异全部被运行时断言精准杀死。

Verdict: PASS
Completion gate: VERIFIED
