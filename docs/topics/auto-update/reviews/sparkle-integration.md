---
status: active
topic: auto-update
subject: sparkle-integration
---

# sparkle-integration 任务评审

## Round 1 — 2026-12-20

## 📋 auto-update / sparkle-integration 独立评审

📊 综合评分 7/10

❌ 评审结论

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 🔴 严重问题（必须修复）

无 P0/P1。下列 P2/P3 均为本轮待关闭的范围内发现。

### 🟡 改进建议

- **AU-T2-R1-F1 · P2 · 签名前写入的 feed 地址和关闭系统上报的设置未成为实际请求的硬边界。** `apps/macos/AgentDeckApp/AppUpdater.swift:28–33,170–178` 只用 bundle 字典检查两键是否存在，真实适配器向 Sparkle 传入 `updaterDelegate: nil`。已配置的 Release 启动后，若该账号保留了 Sparkle 支持的调试 feed 偏好，再进行一次已获同意的检查，Sparkle 会优先采用偏好的 `SUFeedURL`。同样，若已有开启的 `SUSendProfileInfo` 偏好，`SUEnableSystemProfiling=false` 只隐藏标准询问里的系统画像选项；已记录自动检查答复时不弹询问，Sparkle 仍可把画像加入到期 appcast 请求。两条路径都不需要修改已签名的 App，干净偏好下不触发。依据 Sparkle 2.11.0 的 [`SUHost.m:385–449`](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUHost.m#L385-L449)、[`SPUUpdater.m:1170–1196,1267–1305`](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L1170-L1196)、[`SPUUpdaterSettings.m:349–359`](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdaterSettings.m#L349-L359) 和 [`SUUpdatePermissionPrompt.m:59–94`](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUUpdatePermissionPrompt.m#L59-L94)。这与 `.agent-instructions/project-rules.md:281–287` 的固定发布地址和禁报画像相冲突。建议在适配器中用 [Sparkle 的现有 delegate 接口](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdaterDelegate.h#L106-L161) 固定取当前包内 feed、不给画像参数；同一机制也应保留隔离验收包内的回环地址。覆盖有旧偏好时的配置优先序，无需用真实用户偏好或发出真实请求。
- **AU-T2-R1-F2 · P2 · 属性隔离后丢失 Sparkle 的变化通知，设置组无法按契约只通过现有接口双向绑定。** `apps/macos/AgentDeckApp/AppUpdater.swift:8–22,36–55,102–128` 提供了读写属性，但真实 Sparkle 对象封在 `private` 内；`@Observable` 的这些计算属性只转发给常量持有的控制器，既无可跟踪的存储属性，也没有订阅接口。设置页打开时，若用户在 Sparkle 标准权限窗同意自动检查，或 Sparkle 后台检查开始、结束，SwiftUI 不会仅凭这些 getter 重新渲染，开关、按钮或上次检查时间可能显示旧值，直到页面因其他原因刷新。任务 3 的右键菜单每次重建时可直接取当前值，gentle reminder 回调本就由任务 3 接入。当前发现是任务 2 的适配器没有保留 `architecture.md:33–41` 约定的观察能力；不要求提前加入菜单或设置 UI。建议在真实适配器内桥接 [Sparkle 的 KVO 属性](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.h#L156-L210) 与检查日期的 [变化通知](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L507-L528)，向 `AppUpdater` 及替身提供同一可观察契约，Sparkle 仍为偏好唯一来源。
- **AU-T2-R1-F3 · P3 · Debug 守卫用例漏测实际编译配置到 `BuildKind.current` 的映射。** `apps/macos/AgentDeckAppTests/AppUpdaterTests.swift:68–113` 中，两个使用真实 `BuildKind.current` 的构造都在无更新键的 XCTest 宿主里；两个键齐全的 Debug 用例则显式传 `.debug`。如果把 `apps/macos/AgentDeckApp/AppUpdater.swift:81–89` 的 Debug 分支误改为 `.release`，前者仍被空键或 XCTest 守卫拦住，后者仍注入 `.debug`；六条用例都看不见该回归。作者的 M1 验证了 guard，未验证这个入口映射。建议把两键齐全、环境为空的 Debug 检查改为走生产默认 `BuildKind.current`，保留 spy 对零次创建的断言；Perf 与模拟宿主分支继续独立检查。此处基于逐条断言推演，未改源码跑变异。

### 🟢 做得好的地方

- 项目 `project.pbxproj:244–250,454–477,1217–1233` 与 `Package.resolved` 锁定 Sparkle 官方二进制 SPM 2.11.0，同版标签及 checkout 均指向 `bef2743ccad93e1c04e70c44cd80252d90d2637f`。九个新对象定义各唯一，均被引用，包产品仅挂到 App；Shared、Widget、测试目标的 PBX 链接设置无 Sparkle。独立读回既有 Debug 产物，确认 `@rpath`、嵌入框架及 `Autoupdate`、`Updater.app`、`XPCServices`，Shared 与 Widget 的 Mach-O 无 Sparkle 加载项。框架为 ad-hoc 签名，符合此处的 Debug 检查；发布嵌套签名属任务 5。
- `AgentDeckApp.swift:464–500` 在正常启动完成回调持有一份 `AppUpdater`。独立 Widget reload 路径在进入 App 主循环前返回；Perf 先匹配 `AGENTDECK_PERF`，Debug 匹配 `DEBUG`，目前仓库没有其他 App 配置。现有 Release、本地预构建安装路径及该 App 的测试宿主都没有两键，宿主另有 XCTest 环境守卫；`#else` 本身并不识别签名身份，发行与隔离验收用构建由当前的包内双键交接区分。
- `Info.plist:29–30` 是源 plist 唯一改动；`SUEnableSystemProfiling=false`，未预设四个自动更新键或两个打包键。Sparkle 2.11.0 在 [`SPUUpdater.m:148–192`](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L148-L192) 先做配置检查，再排入下一轮主队列；对干净偏好，首启记启动状态、自动检查为关，调度在第 536–541 行返回；第二次启动显示许可窗，答复前不调度。干净偏好没有 `SUAutomaticallyUpdate` 时自动下载安装为关。这里是对上游实际分支的源码核对；仍须处理 F1 所述已有偏好。
- App 通知资源与 2.11.0 SPM 资产的 `LICENSE` 正文（含外部组件声明）逐行对齐，仅去除行尾空格并添加标题；已生成 App 内的通知与仓库资源字节一致。测试使用临时 bundle；无键、单缺键和空白值逐条断言零次创建；两键路径的工厂调用次数、属性转发及更新动作都由产品代码经过替身，未把替身自己的默认值当成 Sparkle 行为。实际宿主还读取了打包 plist 与通知资源。

### 📝 总结

**对象与方法**　OpenCode / T3 Code 独立冷评审，实际模型 `openai/gpt-6.2-sol`，运行时未公开推理档位。按任务 2 与其文件交接、架构、需求 C1/A10、桌面 UX 及项目联网和隔离规则，对照候选、现有启动调用链、SPM 解析及 Sparkle 2.11.0 checkout。候选的七个文件均属任务 2，未提前修改任务 3–5 的界面、文案和脚本。期末工作树出现候选范围外的三个未跟踪路径；未纳入评审或改动。

**被评审状态**　分支 `t3/auto-update-design`，HEAD `636eac8fa2ee28b91f3f00bb1bb44b7ade40755f`。开始与结束的 `git diff HEAD -- apps | git hash-object --stdin` 均为 `aecb0f21f03bbf83f1d3a1692bb267c7154b55da`。

**验证结果**

- `plutil -lint apps/macos/AgentDeck.xcodeproj/project.pbxproj apps/macos/AgentDeckApp/Info.plist` 和 `git diff --check HEAD` 通过。`plutil -convert xml1 -o -` 配合 `/usr/local/bin/python3.14` 核验 PBX 对象、链接归属与 plist 差异；`git -C <Sparkle checkout> rev-parse HEAD '2.11.0^{commit}'` 两个版本解析一致。用 `cmp`、Python、`otool -L` 和 `codesign -d --verbose=2` 核对许可证、既有 Debug 产物的资源、链接、框架布局及签名。
- 一次按 `t6_xctest` 约定运行的 `xcodebuild -scheme AgentDeck -configuration Debug -destination 'platform=macOS' -parallel-testing-enabled NO -only-testing:AgentDeckAppTests/AppUpdaterTests test`，独立 HOME、`TEST_RUNNER_AGENTDECK_TEST_HOME`、DerivedData 和结果目录，复用已构建 helper 并复制本地 SPM 缓存，禁用自动解析和更新。Xcode 26.4 成功识别 Sparkle 2.11.0，随后 `CopyPNGFile` 调用 `cp` 时受本机未受信任的 mise 配置影响，构建退出 65，XCTest 执行 0 条。按精确临时目录调用 `scripts/unregister-macos-bundles.sh` 完成清理；未重跑或改变工具配置。
- 作者交付的 `xcresulttool` JSON 记录了 6 条 AppUpdater 用例通过；阅读 8 条变异日志，并对照源码复核触发条件，本轮未独立复现其通过结果。仅核对既有 Debug App 产物，没有重跑 `scripts/build-macos-app.sh`。

**未覆盖范围**　独立 XCTest 运行证据因构建环境阻塞；没有启动配置双键的真实控制器，也没有发起真实 Sparkle 网络请求或执行分发、安装。在正常 Debug 测试入口，宿主用临时 HOME、临时快照目录并压住后台刷新；正向用例只用 spy 工厂。实际 Release 请求、签名和替换仍由任务 5/8 负责。

**Task checkpoint**　上述候选需要修复 AU-T2-R1-F1 至 F3 后复评。完成门禁未核验。

## Round 2 — 2026-12-20

## 📋 auto-update / sparkle-integration 独立复评

📊 综合评分 9/10

✅ 评审结论

Verdict: PASS
Completion gate: VERIFIED

### 🔁 上轮各项处置

- **AU-T2-R1-F1 · P2 · CLOSED（按主控裁定关闭，不修）。** 该项只在账号偏好域里已存在 `SUFeedURL` 或 `SUSendProfileInfo` 时成立。本轮复核候选，没有发现正常使用下会写出这两个键的路径：`AppUpdater.swift` 只把 `SUFeedURL` 当作 Info 字典的读取键（第 215 行），全文没有 `setFeedURL`、`sendsSystemProfile` 或任何 `UserDefaults` 写入；`AppUpdater` 的写入口只有 `automaticallyChecksForUpdates` 与 `automaticallyDownloadsUpdates`（第 237–255 行），对应 Sparkle 的 `SUEnableAutomaticChecks` 与 `SUAutomaticallyUpdate`；`apps/macos` 中除 `AgentDeckApp.swift:289,495` 的持有与创建外，没有其他代码引用 `AppUpdater` 或 Sparkle。无新证据，不计入未关闭项。
- **AU-T2-R1-F2 · P2 · CLOSED。** 依据如下。
  - **覆盖面。** `UpdaterKVOBridge.observe`（`AppUpdater.swift:72–126`）为五个属性各建一个 `NSKeyValueObservation`；真实适配器 `SparkleUpdaterController.observeChanges`（第 166–178 行）按参数名一一传入 `\.canCheckForUpdates`、`\.automaticallyChecksForUpdates`、`\.automaticallyDownloadsUpdates`、`\.allowsAutomaticUpdates`、`\.lastUpdateCheckDate`，逐项读过没有错位。
  - **Sparkle 2.11.0 的 KVO 合规性。** 对照 SPM 检出（tag `2.11.0`，`bef2743ccad93e1c04e70c44cd80252d90d2637f`）。`canCheckForUpdates` 是 `@synthesize` 属性（`SPUUpdater.m:52,89`），它的全部写入点（第 570、853、924 行）都经过属性 setter，所以会自动发出 KVO。另外三个设置项通过 `keyPathsForValuesAffecting…` 依赖 `updaterSettings.*`（第 1064–1119 行），设置对象在 setter 和 `process…` 里显式调用 will/didChange（`SPUUpdaterSettings.m:94–181,293–342`）。其中 `allowsAutomaticUpdates` 是只读计算值，它的变化只来自 `processAllowsAutomaticUpdates`，而这个方法本身包着 will/didChange。`lastUpdateCheckDate` 在头文件里没有标注 KVO，但 `updateLastUpdateCheckDate`（第 521–528 行）先 will、再改 ivar 并写 `SULastCheckTime`、最后 did；全库对 `_updateLastCheckedDate` 的唯一赋值就在这里，调用点为第 588、817、850、903、929 行，getter 中的懒加载只是读取。五个属性都满足 KVO。
  - **失效与重读的时序。** 观察使用 `options: []`，不带 `.prior`，回调发生在 didChange，也就是底层值已经写入之后。`notifyChange` 里空的 `withMutation(keyPath:) {}` 会触发 `withObservationTracking` 的 onChange 和 SwiftUI 的失效；之后重读时 getter 直接读控制器，拿到的是新值。后台线程发出的 KVO 先 `DispatchQueue.main.async` 再投递，到那时值早已更新。不存在「失效先于更新」的窗口。
  - **生命周期与并发。** 引用链是单向的：AppUpdater → 令牌 → 闭包 → observations → deliver → onChange，onChange 用 `[weak self]` 回指 AppUpdater，没有环。`NSKeyValueObservation` 对被观察对象是弱引用。令牌先在锁内取出并清空 handler，再在锁外执行，因此幂等、线程安全；它的 deinit 会调用 cancel。投递在入口、主线程同步分支和异步分支内部各检查一次 `cancelled`；取消后仍在队列里的异步块会被拦下。即使漏过，onChange 持有的也是弱 self，不会访问已释放对象。主线程分支用 `MainActor.assumeIsolated`，在主线程上这是合法的；后台分支先回到主队列再断言隔离。生产中 AppUpdater 由 delegate 在整个进程生命周期内持有（`AgentDeckApp.swift:289,495`），不会遇到释放顺序问题。
  - **唯一来源。** `AppUpdater` 只有控制器和令牌两个存储属性，二者都标了 `@ObservationIgnored`。所有 getter 直接读控制器，setter 直接写控制器，没有缓存，也没有新增 AgentDeck 偏好键。
  - **替身与契约。** 替身在 `didSet` 里通知，也就是值写入之后，与真实 KVO 的 didChange 语义一致。`testObservationTracking…` 驱动的是产品类 `AppUpdater` 的 access 与 withMutation 路径，`testKVOBridge…` 驱动的是产品类 `UpdaterKVOBridge` 加一个真实的 KVO 对象，测试并不只是在验证替身自己。
- **AU-T2-R1-F3 · P3 · CLOSED。** `AppUpdaterTests.swift:133–139` 对两键齐全、环境为空的 bundle 不再传 `buildKind`，走的是生产默认值 `BuildKind.current`。我自己做的变异 M-D 把 Debug 分支改成 `.release` 后，第 138、139 行失败（`isAvailable` 为真，`creationCount` 为 1），与作者 R1-M1 的结果一致。

### 🆕 新发现

无。

### 🟢 做得好的地方

- 桥接层抽成泛型的 `UpdaterKVOBridge`，可以在不实例化 Sparkle、不写任何偏好域的前提下，用真实 KVO 对象测试五路转发、后台线程回主线程和取消，满足项目的测试隔离规则。
- `AppUpdater` 没有任何状态副本，Sparkle 是唯一来源。代码注释里写明了每个属性的 KVO 依据及其在 Sparkle 源码中的位置，本轮逐条核对属实。
- 修复只动了 `AppUpdater.swift` 和 `AppUpdaterTests.swift`，没有越界去做任务 3 的菜单、gentle reminder、`hasPendingUpdate`，也没有做任务 4 的设置界面与文案。第 1 轮已确认的部分保持不变：创建条件（第 322–342 行）、`Info.plist` 只增加 `SUEnableSystemProfiling=false`、pbxproj 接线、许可资源、`applicationDidFinishLaunching` 中的创建与持有。
- 变异强度：作者的 9 个变异加上我新做的 3 个都被对应断言抓到，都是断言失败，没有编译失败混在里面。

### 📝 总结

**对象与方法**　Claude Code（T3 Code 子代理）独立冷评审，实际模型 Opus 5.5（`claude-opus-5-5`），运行时没有给出明确的档位名。我逐行阅读了候选的 7 个文件，并对照 SPM 检出的 Sparkle 2.11.0 源码（`SPUUpdater.h/.m`、`SPUUpdaterSettings.m`、`SUHost.m`）。依据是 tasks.md 任务 2、architecture.md 的「更新器的创建」与「设置组」，以及项目的联网规则和测试隔离规则。作者证据目录只作为输入，所有结论都由本轮独立运行得出。

**被评审状态**　分支 `t3/auto-update-design`，HEAD `0967f38a`。开始与结束时 `git diff HEAD -- apps | git hash-object --stdin` 均为 `a37a0b446639bd58ade91b35d9b705166eb2a87e`，变异期间的临时指纹为 `b6fb0c51…`，还原后重新核对一致。工作树中 `scripts/test-render-appcast.sh` 和两个未跟踪的评审文件不在本轮范围内，没有读取、改动或暂存。

**运行的命令与结果**

- `plutil -lint apps/macos/AgentDeck.xcodeproj/project.pbxproj apps/macos/AgentDeckApp/Info.plist`：两个文件都 OK。`git diff --check HEAD -- apps`：退出 0。
- 按 `t6_xctest` 的定义跑了一次隔离 XCTest：`xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck -configuration Debug -destination 'platform=macOS' -derivedDataPath <root>/DerivedData -parallel-testing-enabled NO CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= -resultBundlePath <root>/results.xcresult -only-testing:AgentDeckAppTests/AppUpdaterTests test`。`<root>` 是 `/private/tmp/agentdeck-macos-xctest.*`，`TEST_RUNNER_AGENTDECK_TEST_HOME=<root>/home`，并去掉了 `AGENTDECK_ALLOW_DEBUG_REAL_STATE`。没有改 xcodebuild 自身的 HOME。为了不联网，额外加了 `-clonedSourcePackagesDirPath <root>/SourcePackages`（从本工作树已有的 SPM 缓存复制而来）、`-disableAutomaticPackageResolution` 和 `-skipPackageUpdates`；复用了仓库本地已构建的 helper。结果：xcodebuild 退出 0，`xcresulttool get test-results tests` 显示 AppUpdaterTests 9/9 Passed，0 跳过。产物里嵌入了 `Sparkle.framework`，`otool -L` 显示 `@rpath/Sparkle.framework/Versions/B/Sparkle`（current version 2.11.0）。
- 自己做的变异，四个合在一次构建里，靠失败行号区分；还原后核对 `AppUpdater.swift` 的 SHA-1 与指纹都恢复原值。
  - M-B：把 `notifyChange` 中 `canCheckForUpdates` 与 `allowsAutomaticUpdates` 的 `withMutation` 键路径互换 → 被抓到：第 280 行两条失败（canCheckForUpdates、allowsAutomaticUpdates must notify）。
  - M-C：后台线程的 KVO 直接丢弃，不回主线程 → 被抓到：第 435 行等待超时，第 436 行失败。
  - M-D：`BuildKind.current` 的 Debug 分支映射成 `.release` → 被抓到：第 138、139 行失败。
  - M-A：令牌取消时不置位 `cancelled`，且只 invalidate 第一个观察 → 未被抓到，判为等价变异。测试走的是释放令牌的路径；令牌释放时会一并释放 observations 数组，每个 `NSKeyValueObservation` 在 deinit 里自行 invalidate，所以释放后不再投递。生产代码从不在持有令牌的同时显式调用 `cancel()`（全文只有 deinit 调用），这条路径在生产中不可达，不作为发现。
  - 合计：xcodebuild 退出 65，9 条用例中 6 条失败，全部是断言失败，没有编译错误。
- 每次运行结束后，都按精确临时根目录执行 `bash scripts/unregister-macos-bundles.sh <root>`（退出 0），然后删除该根目录。

**残余风险（不计为发现）**　真实适配器 `SparkleUpdaterController.observeChanges` 里五个键路径的对应关系是靠阅读核对的。五个 Bool 键路径类型相同，如果互相错位，编译器和现有测试都发现不了。要用测试覆盖它，就得实例化 `SPUUpdater` 并写入测试 bundle 的偏好域，这违反测试隔离规则，所以接受只做阅读核对。本轮没有启动真实控制器，也没有发出任何 Sparkle 网络请求；真实 Release 下的请求与替换由任务 5 和任务 8 负责。

**Task checkpoint**　第 1 轮三项都已关闭（F1 按主控裁定关闭，不修），本轮无新发现。完成门禁未核验。
