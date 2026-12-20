---
status: active
topic: auto-update
subject: update-menu-entry
---

# update-menu-entry 任务评审

## Round 1 — 2026-12-20

## 📋 auto-update / update-menu-entry 独立评审

📊 综合评分 8/10

❌ 评审结论

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 🔴 严重问题（必须修复）

无 P0、P1。未发现当前产品实现违反菜单或联网契约。以下两项测试缺口均有独立变异复现，修复后需复评。

### 🟡 改进建议

- **AU-T3-R1-F1 · P2 · 后台提醒测试绕过了真正接收 Sparkle 事件的桥。** `apps/macos/AgentDeckAppTests/UpdateMenuTests.swift:237–295,304–307` 对前四个回调直接读取或调用 `AppUpdater`，对工厂收到的 delegate 只检查 selector 是否存在。只有会话结束真正经过桥。定时检查在非立即聚焦时发现更新，Sparkle 在主队列把 `handleShowingUpdate=false` 交给桥，此时 Sparkle 不主动显示窗口。仅把 `apps/macos/AgentDeckApp/AppUpdater.swift:156` 主线程分支转发的实参固定为 `true`，就会漏掉唯一的菜单提示，但 5 条菜单测试全部通过。建议从工厂捕获的真实 delegate 进入，用离线的更新项和状态夹具执行协议回调，覆盖两种焦点决策、待处理标题与 Observation、用户关注和会话结束复原。可用 Sparkle 的空更新项及支持解码的状态对象，无需创建真实更新器。复评应让此次常量转发变异在待处理断言处失败。
- **AU-T3-R1-F2 · P2 · 点击测试无法区分未作答和显式拒绝自动检查。** `apps/macos/AgentDeckAppTests/UpdateMenuTests.swift:14–22,193–235` 只点击了待处理状态下的可用项，自动检查和下载初值均为 `false`，最后只读布尔值。用户第一次启动、尚未回答询问时可点普通的「检查更新…」。在 `apps/macos/AgentDeckApp/MenuBarItemController.swift:895–899` 激活后、检查前加入 `updater.automaticallyChecksForUpdates = false`，5 条菜单测试仍全部通过。Sparkle 2.11.0 的 `SPUUpdater.m:1033–1040` 将赋值传给 `SPUUpdaterSettings.m:229–235`，即使同值也会写入 `SUEnableAutomaticChecks`。下次启动时 `SPUUpdater.m:433–445` 因已有答复跳过询问，也会影响此前已开启自动检查的用户。建议在替身记录两个偏好的 setter 调用，分别点击普通和待处理菜单项，断言激活后恰好检查一次、偏好零写入。至少覆盖未作答和已开启两种初态，复评应检出同值写入变异。

### 🟢 做得好的地方

- `MenuBarItemController.swift:837–899` 每次展开时按可用性重建菜单。新项紧邻「设置…」和「关于 AgentDeck」，无快捷键。构建、AppKit 自动验证和动作入口均检查可检查状态，验证器只对更新动作附加限制，其他既有目标动作返回真。点击先激活再调用一次检查。待处理时只切换标题，沿用同一动作。
- `AgentDeckApp.swift:267–269,495–497` 直接安装应用委托，先持有更新器再创建菜单控制器。`MenuBarItemController.swift:101–114,130–144` 延迟查询委托，委托类型不匹配或更新器未就绪时返回空，宿主测试也验证了默认入口隐藏更新项。该路径在 NSApplication 创建后执行。
- `AppUpdater.swift:128–205,249–258,298–305,366–410,427–446` 保留 Release、非 XCTest、两个去空白后非空键的创建条件。更新器强持有桥，桥弱引用 owner，Sparkle 控制器及标准驱动弱持有 delegate。同步查询在主线程，状态回调在主线程直接更新，另有主队列转发分支。可观察的存储属性未标为忽略，置位及两类复原均有 Observation 断言。未见实际路径会提前释放桥、形成环或把标志卡在真。
- 对照 `prototype/src/appUpdate.js:6–29,77–79` 及六张菜单标本，通常与待处理标题分别为「检查更新…」/「Check for Updates…」和「有可用更新…」/「Update Available…」，检查中禁用。`DesktopCopy.swift:557–558,1063` 与 `Localizable.xcstrings:5130–5161` 同步增补两个键。`DesktopCopyTests.swift:261–303` 仅排除这两个清单键，其余键沿用原有两种语言和禁词列表。项目文件第 118、217、419、758 行仅新增一对不同的文件与构建对象及测试分组、Sources 引用，未重复注册。

### 📝 总结

**对象与方法**　T3 Code 的 Codex harness，`gpt-6.3-astra`，推理档位 `high`。独立冷评审。按任务 3 与「顺序与文件交接」、架构「菜单入口与后台提醒」、桌面 UX、需求 C1、项目 Allowed connectivity 和任务 2 已通过的复评，核对候选、原型、上游源码与独立 L2 定向运行。任务 3 明列七个文件。第八个 `AgentDeckAppTests/AppUpdaterTests.swift:68` 仅为现有 spy 补上工厂协议新增的参数，属于编译所需的最小适配，未改断言。未提前实现任务 4。

**Sparkle 证据**　SPM 检出与锁文件一致，2.11.0，修订 `bef2743ccad93e1c04e70c44cd80252d90d2637f`。离线阅读 `SPUStandardUserDriverDelegate.h:92–189` 的 gentle reminders 接口文档及实现。检出中未附官网独立教程，按禁网要求未在线读取。

- `SPUUserDriver.h:33–35` 规定主线程调用。`SPUStandardUserDriver.m:161–167,289–317,369–446,928–942` 与桥的五个 selector 相符。支持标志为真，焦点决策原样返回。主动检查走 YES，定时检查返回 NO 后下一轮主队列交由应用提示。窗口成为 key 且应用活跃，或用户直接选择安装、跳过、稍后，均会通知关注。`SPUUIBasedUpdateDriver.m:282–299,323–324,452–459` 和 `SPUScheduledUpdateDriver.m:69–106` 表明显示阶段已进入后，中止或出错时会走标准驱动清场，结束回调复原。更早的静默失败尚未置位。
- `SPUStandardUpdaterController.m:48–73,104–107` 和 `SPUUpdater.m:169–190,426–480,531–541,725–755,922–926` 表明创建时只安排下一轮启动调度，新增 user driver delegate 不参与同意判断。已有定时同意时仍按原规则调度。询问或更新窗口在场时只前置窗口，其他可检查状态下建立一次主动检查。产品点击路径未调用自动检查或下载的 setter，未代答标准询问。任务 2 的系统上报关闭和自动更新键未预设保持不变。上述为源码与替身证据，未发真实请求或执行发布包验收。

**验证结果**

- 从 `afb08939` 用 `git archive HEAD` 建基线副本，另用 `git clone --local --single-branch --branch t3/auto-update-design` 建候选，`git apply --intent-to-add` 仅应用 apps 差异。克隆指纹与原候选相同。两个副本使用同一 helper 的副本及独立 SPM 缓存、DerivedData。Xcode 26.4（17E192）。`plutil -lint apps/macos/AgentDeck.xcodeproj/project.pbxproj` 和 `git diff --check HEAD -- apps` 均通过。
- 按 `t6_xctest` 展开执行下列命令。每个选择器单独传入 `-only-testing:`，每次使用新的合规测试 HOME 和结果目录，同一副本复用自己的 DerivedData。xcodebuild 自身 HOME 未变。用 `xcrun xcresulttool get test-results tests --path "$result"` 核对实际用例。候选 `AgentDeckAppTests/UpdateMenuTests` 5/5、`AgentDeckAppTests/DesktopCopyTests` 18/18、`AgentDeckAppTests/AppUpdaterTests` 9/9，共 32/32 通过，无跳过。

```sh
env -u AGENTDECK_ALLOW_DEBUG_REAL_STATE TEST_RUNNER_AGENTDECK_TEST_HOME="$test_home" \
  timeout -k 20 "$seconds" xcodebuild -project apps/macos/AgentDeck.xcodeproj \
  -scheme AgentDeck -configuration Debug -destination 'platform=macOS' \
  -derivedDataPath "$dd" -parallel-testing-enabled NO \
  CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= \
  -clonedSourcePackagesDirPath "$spm" -disableAutomaticPackageResolution -skipPackageUpdates \
  -resultBundlePath "$result" "${selectors[@]}" test
```

- 首次候选冷构建 700 秒超时，退出 124。随后候选 `test-without-building` 与初次基线 `test` 因我选用的临时 HOME 前缀不符合宿主保护条件，在引导阶段退出 65，实际执行零条，均排除。改为 `/private/tmp/agentdeck-macos-xctest.XXXXXX` 隔离根下各次独立 home 后，候选定向 `test` 成功。
- **既有单例判定**　每次仅选 `AgentDeckAppTests/ProviderSwitchPopoverTests/testTypedFailureRetryAndFailedReadbackKeepTrustedRoute`。前 3 组先基线后候选运行 `test`，后 4 组反序运行 `test-without-building`。基线 7 次中 6 过 1 败（第 7 次），候选 7 次中 5 过 2 败（第 1、7 次）。三次失败均为 `ProviderSwitchPopoverTests.swift:127` 的 `.succeeded(...) != .idle`。基线同样复现，属于既有时序问题，不计任务 3 发现。没有证据证明高负载是必要条件。
- `ProviderSwitchPopoverTests.swift:92–127,306–338` 单击打开 popover，未触发右击或双击菜单，新增闭包仅被保存，未调用 `buildMenu()`、菜单验证或更新动作。`EmbeddedHelperRunner.swift:2699–2709,3150–3188,3678–3685` 先置成功，再等待刷新，返回后才复原。`MenuBarViewModel.swift:1681–1689` 分别读取刷新失败与切换状态。第 123 行等待失败提示并不保证第 127 行已回到空闲。相邻用例第 77–79 行单独等待空闲。
- **四次独立变异**　每次只修改临时副本一个位置，单跑相关测试类，限时 240 秒，结束逐字节恢复。① 向非白名单 `Quit AgentDeck` 的简中译文加入「检查更新…」，`DesktopCopyTests` 17 过 1 败，第 300 行命中，退出 65。② 桥的主线程转发固定为真，`UpdateMenuTests` 5/5 通过，退出 0，见 F1。③ 点击时写入自动检查关闭，5/5 通过，退出 0，见 F2。②③ 均确认目标 Swift 文件重新编译。④ 仅去掉点击动作的 `canCheckForUpdates` 守卫，4 过 1 败，第 214–215、231–232 行命中，退出 65。恢复后副本指纹与开始一致。
- 基线按准确路径调用 `bash scripts/unregister-macos-bundles.sh`。候选构建目录命名为 `DD-c`，清理时只在送入 Bash 的脚本文本中将临时目录匹配限制到该次的 `AgentDeck.app` 与 `AgentDeckWidget.appex` 两个准确路径。未改磁盘脚本。注销命令返回成功，脚本忽略底层工具错误。已删除两处临时根目录。

**被评审状态**　分支 `t3/auto-update-design`，开始及实测基线 HEAD `afb08939f12d0b28b62128478b1fe11e1fe2c493`，结束 HEAD `8ed26d625c3306b1c3156da6c6eb46a9eff3a377`。两者的 apps 树均为 `2115cc98193e2ddeb36682c02bf25583efb23f54`，本轮引用的任务、架构、需求、UX、任务 2 评审、项目规则和原型无差异。`git diff HEAD -- apps | git hash-object --stdin` 开始与结束均为 `bbebaf5720fe9a4d059f85405fafd296e14e67f9`，八文件共 +553/−15。

## Round 2 — 2026-12-20

## 📋 auto-update / update-menu-entry 独立复评

📊 综合评分 9/10

✅ 评审结论

Verdict: PASS
Completion gate: VERIFIED

### 🔁 上轮问题处置

- **AU-T3-R1-F1 · P2 · CLOSED。**
  - **调用路径**：`apps/macos/AgentDeckAppTests/UpdateMenuTests.swift:177–196` 从替身工厂取回 `makeController(userDriverDelegate:)` 实际收到的对象，桥接器把这个对象作为目标。第 110–156 行用 `SPUStandardUserDriverDelegate.h:102,134,161,175,189` 的原样 selector 取实现并调用，先断言能响应。这与 `SPUStandardUserDriver.m:164,291–315,369–424,933–934` 先检查 `respondsToSelector:`、再发消息的派发方式等价。
  - **测试内容**：第 390–456 行依次经桥调用五个回调，再断言 `AppUpdater` 的可观察结果：支持标志；两种焦点决策；`handleShowingUpdate` 为真时（定时与用户发起两种状态）不置位；为假时置位，带 Observation 通知和菜单标题；收到用户关注后复原；会话结束后复原。第 301–302 行的中文待处理标题、第 367 行的点击前置状态也都经桥进入。
  - **变异结果**：本轮做了五个独立变异，均以运行时断言失败变红，见下文清单。
  - **为什么选择器字符串能检出改名**：桥类继承 NSObject，但没有标 `@objcMembers`。它的方法只因满足 `@objc` 协议要求才暴露给 Objective-C。若 Sparkle 改了 selector，Swift 方法不再匹配协议，就不会暴露，测试的响应断言随即失败，不会静默通过。
- **AU-T3-R1-F2 · P2 · CLOSED。**
  - **替身计数**：第 17–28、38–46 行在 `didSet` 中对两个偏好计数。Swift 的 `didSet` 在同值赋值时也会触发，`seedPreferences` 设定初值后把计数清零。
  - **测试覆盖**：第 305–388 行覆盖四种点击态：普通标题下初值为假、为真，待处理标题下初值为假、为真。每次都断言恰好一次检查、先激活再检查、两项写入为零、值不变。禁用态下直接调用动作，同样断言零检查、零写入。
  - **变异结果**：本轮做了三个变异，均变红。其中写入 `true` 的变异在初值为真、值不变的态下由第 360 行的写入计数单独检出，证明同值写入可被发现。

### 🔴 严重问题（必须修复）

无。

### 🟡 改进建议

无新发现。

### 🔍 专项判断：测试中 Sparkle 对象的来源

结论：写法正当，不构成发现。

- **构造方式**：
  - `UpdateStateFixtureCoder`（第 87–108 行）是 `NSCoder` 子类，只覆写了 `allowsKeyedCoding`、`decodeInteger(forKey:)` 与 `decodeBool(forKey:)`。它经 `SPUUserUpdateState.h:65` 公开声明的 `NSSecureCoding` 调用 `initWithCoder:`。按 `SPUUserUpdateState.m:41–47`，`initWithCoder:` 只读一个整数键和一个布尔键，然后转到 `initWithStage:userInitiated:`。真实运行时在 `SPUUIBasedUpdateDriver.m:242` 用的是同一个初始化器，因此测试拿到的对象与真实对象同类、同值。
  - 整个过程不依赖私有布局，不用 KVC 写私有 ivar，也不用归档字节。
  - `SUAppcastItem.emptyAppcastItem` 是 `SUAppcastItem.h:431–437` 带文档的公开类方法。
- **小版本升级时的失效方式**：
  - 夹具忽略键名，所以键改名时测试仍能工作。
  - 若 Sparkle 改为解码对象，`NSCoder` 基类的对象解码方法会抛 Objective-C 异常，测试进程崩溃。
  - 若类改名或不再遵循 `NSCoding`，第 199、206 行的 `XCTUnwrap` 会抛错。
  - 以上都会让测试显式变红，不会静默通过。
- **等价性**：产品桥完全不读 `update` 与 `state` 两个实参（`AppUpdater.swift:141–200`），断言只依赖焦点布尔和 `handleShowingUpdate`。所以夹具的取值不影响结论，只需对象类型真实，这一点已满足。
- **替代方案**：测试目标没有直接链接 Sparkle（`project.pbxproj` 中只有 App 目标的 Frameworks 引用了 Sparkle）。若改为 `import Sparkle` 做类型化调用，需要改项目链接，还可能在宿主进程中重复加载框架。用 `NSKeyedUnarchiver` 加类名映射构造则更复杂。现有写法在不改项目文件的前提下最简单，而且等效。

### 🟢 做得好的地方

- **经过真实入口**：五个回调都从工厂捕获的同一对象进入，与 Sparkle 的派发方式一致。四种点击态和禁用态一起覆盖了「只同意那一次检查、不改动、不代答」的已定前提。
- **断言不互相掩盖**：大用例中除取菜单项外都是非抛出断言，一处失败不会掩盖其余。各用例自建 `AppUpdater`、替身和工厂，不依赖执行顺序。`AGENTDECK_TEST_LOCALE` 在 `setUp`、`tearDown` 中保存并还原。`emptyAppcastItem` 是不可变单例，共享没有副作用。
- **第 1 轮确认的覆盖仍在，未见放宽**：
  - 项的位置与双语标题：第 271–303 行。
  - 不可用时不出现：显式为空、缺键、宿主默认入口三种，第 236–269 行。
  - 禁用与可点击：直接构建、`NSMenu.update()` 与 `validateMenuItem` 三条路径，第 316–324、335–341、371–377 行。
  - 先激活再检查：第 345、359、382 行。
  - 桥由更新器强持有、释放时无环：第 458–474 行。
  - 白名单：`DesktopCopyTests` 18/18。

### 📝 总结

**对象与方法**

- **评审者**：Claude Code harness，Claude Opus 5.5（`claude-opus-5-5`），按会话默认档位运行，没有单独指定 effort。只读独立冷复评。
- **读过的材料**：第 1 轮记录；`tasks.md` 任务 3 与「定向 XCTest」；候选的 8 个 apps 文件差异；作者修复证据（只作输入）。
- **Sparkle 源码**：检出修订 `bef2743ccad93e1c04e70c44cd80252d90d2637f`（2.11.0），读了 `SPUUserUpdateState.h/.m`、`SPUUserUpdateState+Private.h`、`SUAppcastItem.h/.m`、`SPUStandardUserDriverDelegate.h`、`SPUStandardUserDriver.m`、`SPUUIBasedUpdateDriver.m`。
- **未读的内容**：同一工作树中 `.github/`、`scripts/`、`Makefile` 下另一位作者的改动不在本评审范围，没有读来下结论。只按精确路径使用了 HEAD 中未改动的 `scripts/unregister-macos-bundles.sh`。

**产品代码未变的核对**

- 第 1 轮的候选状态已无法取得：git 对象库中没有 `bbebaf57…`。
- 增删行数一致：本轮 8 个文件共 +701/−15。`UpdateMenuTests.swift` 从 327 行增到 475 行，多出 148 行，扣掉后正好是第 1 轮记录的 +553/−15。其余 7 个文件的增删行数与第 1 轮相同。
- 行号锚点一致：第 1 轮引用的行号在当前文件中逐一落到相同内容上，包括 `AppUpdater.swift:128、156、249–258、298–305、366–410、427–446`，`MenuBarItemController.swift:101–114、837–899、895–899`，`DesktopCopy.swift:557–558、1063`，`AppUpdaterTests.swift:68`，`project.pbxproj` 第 118、217、419、758 行。
- 修改时间可以解释：`AppUpdater.swift` 与 `MenuBarItemController.swift` 的修改时间晚于第 1 轮。其中 `AppUpdater.swift` 的修改时间与作者 `mutations.txt` 的写入时间相同，到秒。这说明作者在共享工作树中原地做了变异再还原，与上面的内容核对相符。这是流程层面的观察，候选内容没有偏离，不计为发现。

**未覆盖但不计为发现**

桥的非主线程 `DispatchQueue.main.async` 分支没有测试覆盖。`SPUUserDriver.h:33–35` 规定用户驱动在主线程调用，`SPUStandardUserDriver.m` 的所有委托调用都在主线程或主队列上，所以这些分支在 Sparkle 契约下走不到。按口径不计。

**命令与结果**

- **临时副本**：`mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXX` 建隔离根。用 `git clone --local --single-branch --branch t3/auto-update-design` 建副本，HEAD 为 `8ed26d62`。`git apply --intent-to-add` 只应用 apps 的 `--binary` 差异，克隆中 `git diff HEAD -- apps | git hash-object --stdin` 为 `eadac7c380c94dfcea231a85586e4a0198b6ef03`。复制了工作树已有的 SPM 缓存与 Debug helper。
- **静态检查**：`plutil -lint apps/macos/AgentDeck.xcodeproj/project.pbxproj` 返回 OK，`git diff --check HEAD -- apps` 退出 0。
- **定向运行**：按 `t6_xctest` 展开执行，xcodebuild 自身的 HOME 不变。每次运行使用新的 `TEST_RUNNER_AGENTDECK_TEST_HOME="$root/home-<label>"`（mode 700）、独立 DerivedData 与结果目录，另加 `-clonedSourcePackagesDirPath "$root/spm" -disableAutomaticPackageResolution -skipPackageUpdates` 与 `timeout -k 20`：

```sh
env -u AGENTDECK_ALLOW_DEBUG_REAL_STATE TEST_RUNNER_AGENTDECK_TEST_HOME="$home" \
  timeout -k 20 "$secs" xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck \
  -configuration Debug -destination 'platform=macOS' -derivedDataPath "$root/DD" -parallel-testing-enabled NO \
  CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= \
  -clonedSourcePackagesDirPath "$root/spm" -disableAutomaticPackageResolution -skipPackageUpdates \
  -resultBundlePath "$root/res-$label.xcresult" "${selectors[@]}" test
xcrun xcresulttool get test-results tests --path "$root/res-$label.xcresult"
```

- **未变异的候选**：3 个选择器一起运行，冷构建在高负载下（load average 约 93）完成，退出 0。xcresult 中 `UpdateMenuTests` 5/5、`DesktopCopyTests` 18/18、`AppUpdaterTests` 9/9 通过，共 32/32，无跳过。
- **变异**：每个变异只改临时副本中的一处，单独运行 `UpdateMenuTests`，限时 560 秒，结束后按备份逐字节还原并比对。日志中确认目标 Swift 文件重新编译，无 `BUILD FAILED`，失败均为运行时 `XCTAssert`。8/8 击杀：

| 编号 | 变异 | 退出 | 命中断言（`UpdateMenuTests.swift`） |
| --- | --- | --- | --- |
| B1 | 桥的 `willHandleShowingUpdate` 主线程分支固定转发 `true`（第 1 轮点名） | 65 | 302、373、423–425、435、437、444、453 |
| B2 | 桥的 `didReceiveUserAttention` 主线程分支不转发 | 65 | 437–439 |
| B3 | 桥的 `willFinishUpdateSession` 主线程分支不转发 | 65 | 453–455 |
| B4 | 桥的焦点决策向 owner 转发固定 `true`，兜底也为 `true` | 65 | 414 |
| B5 | 桥的 `supportsGentleScheduledUpdateReminders` 取反 | 65 | 398 |
| C1 | 点击时在激活后写 `automaticallyChecksForUpdates = false` | 65 | 346、360、362、383、385 |
| C2 | 点击时写 `automaticallyChecksForUpdates = true` | 65 | 346、348、360、383、385 |
| C3 | 点击时以同值写 `automaticallyDownloadsUpdates` | 65 | 347、361、384 |

- **清理**：全部变异还原后，克隆中的指纹仍为 `eadac7c3…`。确认隔离根下没有本轮进程，再按精确路径执行 `bash scripts/unregister-macos-bundles.sh "$root"`，退出 0；`lsregister -dump` 中该根目录的条目数为 0。之后删除隔离根。没有访问真实 `~/.agentdeck`、App Group 或运行中的安装，没有发出网络请求。

**被评审状态**

分支 `t3/auto-update-design`，开始与结束的 HEAD 均为 `8ed26d625c3306b1c3156da6c6eb46a9eff3a377`。`git diff HEAD -- apps | git hash-object --stdin` 开始与结束均为 `eadac7c380c94dfcea231a85586e4a0198b6ef03`。评审期间没有修改工作树中的任何文件。
