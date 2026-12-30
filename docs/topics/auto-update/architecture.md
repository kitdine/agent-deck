---
status: active
created: 2026-12-19
updated: 2026-12-23
---

# 自动更新 — 架构

范围与取舍见 [需求](requirements.md)。凡标注「Sparkle 标准」之处按 Sparkle 2.11.0 的文档与源码行为实现，本文不重新规定。下文的代码位置以基线 `24b081e1` 为准。

## Sparkle 集成

- **依赖。** 在 `apps/macos/AgentDeck.xcodeproj` 中以 Swift Package Manager 加入 `https://github.com/sparkle-project/Sparkle`，精确锁定 `2.11.0`（官方二进制 XCFramework，MIT），提交 `Package.resolved`。这是应用的第一个第三方包，遵守[依赖规则](../../../.agent-instructions/project-rules.md#dependencies-and-vendoring--依赖与-vendor)：单独提交，不顺带升级其他依赖。Sparkle 2.11.0 要求 macOS 12，应用现为 macOS 26，无冲突。按 MIT 许可要求，随包附带 Sparkle 的版权与许可声明（`Contents/Resources/ThirdPartyNotices.txt`）。
- **更新器的创建。** 新增 `AppUpdater`（`apps/macos/AgentDeckApp/AppUpdater.swift`）。`applicationDidFinishLaunching` 中仅当 `Bundle.main` 同时有非空的 `SUFeedURL` 与 `SUPublicEDKey` 时，才创建 `SPUStandardUpdaterController(startingUpdater: true, updaterDelegate:, userDriverDelegate:)`；否则不创建，`AppUpdater.isAvailable == false`，菜单项与设置组都不出现。AgentDeck 不再自行判断安装来源、位置或权限。
- **Info.plist 键。**

| 键 | 值 | 来源 |
| --- | --- | --- |
| `SUFeedURL` | `https://github.com/kitdine/agent-deck/releases/latest/download/appcast.xml` | 仅发布打包在签名前写入；测试模式下与测试公钥成对注入回环地址，见[打包与签名](#打包与签名) |
| `SUPublicEDKey` | 发布用 Ed25519 公钥（base64） | 仅发布打包在签名前写入：生产模式取自仓库 `packaging/sparkle/public-ed-key.txt`；测试模式下与回环 `SUFeedURL` 成对注入测试公钥 |
| `SUEnableSystemProfiling` | `NO` | 源 Info.plist 固定 |
| `SUEnableAutomaticChecks`、`SUAutomaticallyUpdate`、`SUScheduledCheckInterval`、`SUAllowsAutomaticUpdates` | 不设置 | Sparkle 标准：第二次启动询问（前提是用户此前未在设置中作答）；自动安装默认关；24 小时；允许用户选择自动安装 |
| `SUVerifyUpdateBeforeExtraction`、`SURequireSignedFeed`、文件名正规化 | 不设置 | Sparkle 默认：不启用 XML feed 签名（只签更新包 ZIP），保持普通整包双链校验与单项轮换能力；文件名正规化保持关闭，使替换后的 bundle 路径不变，见[安装回执、所有权与 Homebrew](#安装回执所有权与-homebrew) |

## 菜单入口与后台提醒

- 在 `MenuBarItemController.presentMenu()`（`MenuBarItemController.swift:819` 起）的「设置…」与「关于」之间加入更新项，仅在 `AppUpdater.isAvailable` 时出现。动作先 `NSApp.activate`，再调用 `SPUStandardUpdaterController.checkForUpdates(_:)`；在途检查期间按 `SPUUpdater.canCheckForUpdates` 禁用。
- `AppUpdater` 实现 `SPUStandardUserDriverDelegate`，采用 Sparkle 的 [gentle reminders](https://sparkle-project.org/documentation/gentle-reminders/) 接口：`supportsGentleScheduledUpdateReminders` 返回 `true`；`standardUserDriverShouldHandleShowingScheduledUpdate(_:andInImmediateFocus:)` 返回 `immediateFocus`，即只有临近启动时由 Sparkle 直接弹出；其余情况下 `standardUserDriverWillHandleShowingUpdate(_:forUpdate:state:)` 置 `hasPendingUpdate = true`。`standardUserDriverDidReceiveUserAttention(forUpdate:)` 与 `standardUserDriverWillFinishUpdateSession()` 将它复原。`hasPendingUpdate` 为真时菜单项标题改为「有可用更新…」，点击后同样走 `checkForUpdates(_:)`，由 Sparkle 把已找到的更新带到前台。这是 Rectangle 的公开做法（`AppDelegate.swift` 690–709 行）。不另加通知、Dock 图标或菜单栏角标。
- 文案进入 `Localizable.xcstrings` 与 `DesktopCopy`。Sparkle 自带窗口使用其内置的简中与英文本地化，AgentDeck 不覆写。

## 设置组

设置「通用」页（`SettingsWindowView.swift`）在菜单栏组之后增加「应用更新」组，仅在 `AppUpdater.isAvailable` 时出现。按 Sparkle 的[设置页绑定](https://sparkle-project.org/documentation/preferences-ui/)，状态直接读写 `SPUUpdater`，AgentDeck 不另存偏好：

| UX 字段 | 供给 |
| --- | --- |
| 自动检查开关 | `SPUUpdater.automaticallyChecksForUpdates`（读写，KVO） |
| 自动下载并安装开关 | `SPUUpdater.automaticallyDownloadsUpdates`（读写，KVO）；不设 `SUAllowsAutomaticUpdates` 时，关闭自动检查会使该属性有效值变为 `false` 并禁用开关，同时 Sparkle 保留存储的 `SUAutomaticallyUpdate` 偏好，重开自动检查时恢复原偏好（`SPUUpdaterSettings.m:229–248, 313–341`） |
| 检查更新按钮 | `checkForUpdates(_:)`；可用性取 `canCheckForUpdates` |
| 当前版本 | `CFBundleShortVersionString` |
| 上次检查 | `SPUUpdater.lastUpdateCheckDate`；为 `nil` 时显示「尚未检查」 |

不提供「最新版本号」「下载进度」等字段：它们只在 Sparkle 标准窗口内呈现，设置组不复制其状态。

## 打包与签名

修改 `scripts/package-macos-app.sh`：

1. **写入更新键（生产与测试两种模式）。** 在第 2 步版本核对之后、签名之前，对 `AgentDeck.app/Contents/Info.plist` 写入 `SUFeedURL` 与 `SUPublicEDKey`，签名后不再改 plist。稳定版与 RC 都写入，使 RC 安装也能收到更高构建号的正式版。
   - **生产模式（默认）：** 只写固定生产地址，以及 `packaging/sparkle/public-ed-key.txt` 中的生产公钥；公钥文件缺失或为空即失败。只要出现任一测试变量就拒绝。
   - **测试模式：** 仅在 `AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1` 时启用，必须同时提供测试公钥文件 `AGENTDECK_SPARKLE_PUBLIC_KEY_FILE` 与 `AGENTDECK_SPARKLE_FEED_URL`，缺一即拒绝。地址只接受主机为 `127.0.0.1`、`::1` 或 `localhost` 的 `http`/`https` URL；生产地址和其他非回环地址都拒绝。公钥与生产公钥相同时也拒绝。测试模式的产物写到独立目录 `dist/sparkle-test/`，不使用 `dist/` 下的发布文件名，也不上传。
   - `make install-macos-app` 与 Debug 构建不经此脚本，因此没有更新器。
2. **嵌套签名。** 第 4 步现为 helper → `Frameworks/*.framework` → Widget → App。对 `Sparkle.framework`，按 [Sparkle 的嵌套代码签名说明](https://sparkle-project.org/documentation/sandboxing/#code-signing)先逐个签框架内的 `Autoupdate`、`Updater.app` 及 `XPCServices` 下的服务（`Downloader.xpc` 保留其 entitlements），再签框架本身。全程不用 `--deep` 签名，保留现有 `--options runtime`、时间戳与最终的 `codesign --verify --deep --strict`。宿主不启用沙盒，不启用 Sparkle 的沙盒 Installer Launcher。
3. 公证、staple、DMG 与 ZIP 的顺序不变。第 6 步对 `AgentDeck.app` bundle 提交公证并 staple，第 8 步以 `ditto -c -k --keepParent` 从已 staple 的 bundle 生成最终 ZIP，它就是 appcast 引用的更新包。

**构建号由发布标签推导。** `CFBundleVersion`（即 `sparkle:version`）不再取预检的运行序号，而由新增的纯函数脚本 `scripts/macos-build-number.sh <tag>` 从标签的语义版本确定性算出：

- 正式版 `vX.Y.Z` 的构建号为 `X·1000000 + Y·10000 + Z·100 + 99`。
- RC `vX.Y.Z-rc.N` 的构建号为 `X·1000000 + Y·10000 + Z·100 + N`。
- 要求 `Y`、`Z` 不超过 99，`N` 在 1–98 之间，否则脚本失败、不创建 release。
- 例：`v0.11.0-rc.1` → `110001`，`v0.11.0` → `110099`，`v0.11.2` → `110299`，`v0.12.0-rc.1` → `120001`。

结果是单个正整数，符合 Apple 对 `CFBundleVersion`「一到三个以点分隔的整数」的要求，也满足 `package-macos-app.sh` 现有的正整数与 Widget 同号校验（110–118 行）。Sparkle 只要求构建号是机器可读、随发布递增的版本号（[发布文档 · Internal build numbers](https://sparkle-project.org/documentation/publishing/)），标准比较器按数值比较即可。这样有三个性质：同一标签永远得到同一个值；高版本必然大于低版本；RC 低于同号正式版。基线最小值 `110001` 也大于迄今所有预检运行序号（截至 2026-12-20 最大为 33）。

`CFBundleShortVersionString` 仍为标签版本，即 `sparkle:shortVersionString`。客户端保留 Sparkle 标准比较器，不引入自研版本比较。旧方案下「先发下一版本 RC、再发旧线补丁时 RC 用户会看到该补丁」的结果不再出现，因为旧线补丁的构建号低于更高版本的 RC。

仓库内依赖「构建号等于预检运行序号」的只有发布接线：`release.yml` 的 `release` 作业从预检证据清单读出 `macos_build_number`（第 45–69 行）传给 `desktop` 作业，`release-preflight.yml` 的桌面候选用 `GITHUB_RUN_NUMBER` 打包，其 `evidence` 作业也把 `GITHUB_RUN_NUMBER` 交给 `scripts/release-preflight-manifest.rb create` 记为 `macos_build_number`，`scripts/check-release-preflight-workflows.rb` 与 `scripts/test-release-preflight.sh` 钉住这几处。桌面与 Widget 代码只读取 `CFBundleVersion` 而不解释其含义（`internal/doctor/launchservices_darwin.go` 第 33–34 行），Cask 只用短版本。改动如下：

- `release` 作业改用 `macos-build-number.sh "$GITHUB_REF_NAME"` 产出 `macos_build_number`，仍要求同 SHA 预检成功，但不再从证据清单读构建号。
- 预检的桌面候选与 `evidence` 作业都改用 `macos-build-number.sh "v$app_version"`。证据清单的字段与格式不变，`macos_build_number` 记的是该次桌面候选的实际构建号；已有的旧清单保持原义（当时构建号就是运行序号）。

## 与 T4 的进程交接

以 T4 设计（`helper-resident-service`）已评审交付的版本为准：分支 `t3/helper-resident-service-design` 的提交 `eee8a334`，见其 `architecture.md`「进程交接协议」H1–H10。该版撤销了 H3、H9 与跨进程结果管道，T4 与 T6 之间不设私有交接 id 或外部管道。T6 只依赖以下条款，不新增要求：

- **H1（普通退出排空）。** Sparkle 安装代理对匹配的 `NSRunningApplication` 调用 `terminate`，即发送普通退出请求（[`InstallerProgressAppController.m` 375–384 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/InstallerProgress/InstallerProgressAppController.m#L375-L384)）。宿主由此进入 T4 统一的 `applicationShouldTerminate → .terminateLater` 排空路径，与用户普通退出一致；「退出时安装」本身就是用户的普通退出。Sparkle 安装器等宿主进程实际退出后才开始替换。实施时须实测排空完成后才退出。
- **H4（替换窗口内的 CLI）。** 沿用现行 `brew upgrade --cask` 的行为边界，不另设守卫。详见下节「替换窗口与 CLI 行为边界」。
- **H6–H8。** 子进程不继承锁与管道，收到 EOF 自停；只由 App 托管；不安装 LaunchAgent，也不留引用旧 helper 路径的外部持久项。
- **H10。** 新 App 在有效发布后请求 Widget 时间线重载；T6 的 CI 验收核对同路径注册，刷新日志只作诊断。

H2 保留给 AgentDeck 自己的安装器；Sparkle 安装器不取 `ownership.lock`，也不参与 T2 屏障，T4 修订稿对此已有明文。H5 只约束 App 与只读子进程的配对，与更新无关。替换路径进入装配候选之前，须确认上述条款与版本契约一致（tasks.md 的 GT4-contract）。

## 安装回执、所有权与 Homebrew

核对基线后，以下机制在 Sparkle 原位替换后仍然成立，无需改动：

- **回执。** `Resolver.Resolve`（`internal/installation/installation.go:60–89`）只比较回执中的物理可执行路径与当前进程的物理路径，不记录哈希或 inode。替换保持 bundle 路径，所以 `…/AgentDeck.app/Contents/Helpers/agentdeck` 不变，渠道与所有权保持。本地 App 的清理清单 `CleanupManifest`（`internal/installation/install.go:128`）也只记安装 id、渠道与路径。
- **helper 与补全链接。** Cask 的 `binary` 链接与 `make install-macos-app` 的 `BIN_LINK` 都按路径指向 bundle 内文件（`packaging/homebrew/agentdeck-app.rb.tmpl` 132–139 行，[CLI 设计第 498 行](../../specs/cli-design.md#build-identity-and-installation)），替换后指向新文件。
- **替换窗口与 CLI 行为边界。** 原子交换下目标路径连续存在。若 Sparkle 落入非原子移包分支，则存在极短的旧包已移开、新包尚未移入的路径缺失窗口：此间新启动的 CLI 无法执行。已启动、尚未选根的 CLI 进入 `Resolver.Resolve()` 时，先由 `r.self()` 解析自身可执行文件（`installation.go:48–64`）；此时路径已不存在，通常得到 `executable_unresolved`。只有移包恰好落在这一步与第 78–81 行 `os.Lstat(receipt.Executable)` 之间的极窄竞态里，才会得到 `receipt_missing`。两种原因都判为未安装，按 `state.go:32–35` 选入 `~/.agentdeck-dev`。已选定真实根的 CLI 重验时可能返回 `state_ownership_refused`，其底层原因同样是上述两者之一。该窗口与现行 `brew upgrade --cask` 先卸后装的性质相同且更短，与 T4 修订稿 H4 一致；T6 不承诺超出此事实的保证。
- **Cask 模板与两条登记路径。** 在模板中加入 `auto_updates true`，稳定版与 RC 的 Cask 共用此模板。明确区分两条路径：(1) **Sparkle 原位更新**直接替换 bundle，**不执行 `postflight`**，既有回执（含安装 ID、时间与渠道）保持不变；(2) **Homebrew 升级**仍由 Homebrew 替换并执行 `postflight` 登记（按 [CLI 设计第 633–643 行](../../specs/cli-design.md#build-identity-and-installation)，正常取排他锁成功时写入新 ID/时间，仅在 `owner_running` 且同路径同渠道时保持不变并退出 0）。Sparkle 更新之后再执行 `brew upgrade` 的结果取决于 Homebrew 对 `auto_updates true` 的处理：按 Homebrew 7.0.21 的实现，它对声明了该项的单 App Cask 比较实际 bundle 版本，可比较版本下已被 Sparkle 升到 tap 版本或更高时不会回退。这是 Homebrew 的职责，本版按范围决定不单独验收，Cask 侧只验证模板声明与现有 real-brew 回归。卸载脚本已识别 `upgrade|reinstall|install` 并保留 Widget 注册，不需改动。已知后果：`brew info` 与 Caskroom 显示的版本可能落后于实际版本。
- **RC Cask 的版本比较边界。** RC 安装经 Sparkle 升到正式版后，Homebrew token 仍为 `agentdeck-app-rc`。但按 Homebrew 7.0.21（`cask.rb:888–900, 938–999`）的 `auto_updates_bundle_outdated?` 逻辑，当实际 bundle 短版本已是三段正式版（如 `0.11.0`）而 tap 发布带 `-rc.N` 的四段补丁 RC（如 `0.11.1-rc.1`）时，段数不同且前缀比较停在非数字段，比较返回 `false`，默认 `brew upgrade` 会跳过该补丁 RC。因此仅承诺保留 `agentdeck-app-rc` token 及在 Homebrew 可比较版本范围内正常升级；跨正式版切回补丁 RC 时需显式重装；本版不为此建验收。

## Widget 与 App Group

- 换包不改变 App Group 容器。当前 `AppGroupSnapshotStore.swift:548–549` 只接受同版快照 schema；若未来某版本要提升该快照版本，须由引入变化的专题保证新扩展能读取上一版。
- 重启后，发布构建在 `applicationDidFinishLaunching`（`AgentDeckApp.swift:466–491`）中对自身路径执行 `pluginkit -a`，成功后重载全部 Widget 时间线；首次有效发布时 `WidgetSnapshotPublisher` 也会重载。同路径替换后，两处都会照常执行，无需新机制。
- 「退出时安装」不重启。安装后到用户再次打开 App 之前，可能暂时没有新版 Widget 扩展登记。这一段未验证旧组件能否照常显示。旧快照由原有自动测试验证。首次重启前查询成功但无登记可以放行，用户已于 2026-12-24 批准，发版说明须写明更新后需要打开一次 App。查询失败、原文或退出信息无法保存、无法解析查询、登记到其它路径均使场景失败。真实验收核对两种替换重启后的新版扩展、安装路径和唯一注册。更新后刷新未在自动验收中验证（[任务 8 · N2 与用户决定](tasks.md#以替代方式覆盖的验收项)）。

## 发布侧

- **appcast 位置。** 每个正式版（包括旧线补丁）的 release 都上传签名的 ZIP 和本标签的 `appcast.xml`，客户端固定读取 `releases/latest/download/appcast.xml`，所以只有 latest 那份是生效的 feed。GitHub 的 latest 为最新的非预发布版本，而 `release.yml` 把 `-rc.N` 标签发布为 prerelease（第 86–103 行），所以 RC 永远不会成为 appcast 来源。每份 appcast 只含该版本一个 `<item>`：不做增量，Sparkle 只需要最新项。
- **生成与严格校验。** 新增 `scripts/render-appcast.sh <tag> <zip> <release-notes.md> <out-dir>`，调用钉住的 Sparkle 2.11.0 发布包中的 `generate_appcast`：
  - 私钥经 `--ed-key-file -` 从 stdin 读取；
  - 传入 `--download-url-prefix`（生产默认 `https://github.com/kitdine/agent-deck/releases/download/<tag>/`，验收测试可覆盖为回环前缀）；
  - **必须显式传入 `--embed-release-notes`**，配合与 ZIP 同名的 `.md` 发布说明，将 Markdown 内嵌到 `<description sparkle:format="markdown">`，避免 `generate_appcast` 默认为 `.md` 生成 `<sparkle:releaseNotesLink>` 外链（`main.swift:111–112`、`ArchiveItem.swift:438–483`、`FeedXML.swift:525–559`）；
  - 默认不启用 `SURequireSignedFeed`，因此 `generate_appcast` 只为 ZIP 写入 `enclosure` 的 `sparkle:edSignature`，不对 appcast XML 本身签名；
  - 生成后脚本逐项核对 XML：恰好一个 `<item>`；`sparkle:version` 等于 bundle 的 `CFBundleVersion`，且等于 `macos-build-number.sh <tag>` 的结果；`sparkle:shortVersionString` 等于标签版本；`sparkle:minimumSystemVersion` 等于 bundle 的 `LSMinimumSystemVersion`；存在 `<description sparkle:format="markdown">` 且正文非空、包含输入发布说明正文；**不存在 `<sparkle:releaseNotesLink>`**；`<enclosure>` 的 `url` 精确等于 `<prefix><zip-basename>`、`length` 等于 ZIP 实际字节数，且 `sparkle:edSignature` 非空（当 ZIP 内 `SUPublicEDKey` 与私钥不匹配时 `generate_appcast` 不会写 `edSignature`，脚本据此直接失败）。
  - 工具来自固定 URL 的 `Sparkle-2.11.0.tar.xz`，下载后先校验仓库 `packaging/sparkle/sparkle-tools.sha256` 中记录的 SHA-256。
- **latest 判定。** `release` 作业在 `gh release create` 之前，用 `gh api --paginate` 分页取全仓库的全部 release（不依赖 `gh release list` 默认的 30 条），只保留已发布的正式版（排除 draft 与 prerelease），按语义版本与本次标签比较一次。只有已发布的 release 参与比较：已推送但创建失败或尚未发布的更高标签不影响本次判定。
  - 本次标签高于全部已发布正式版时，显式传 `--latest=true`；否则是旧线补丁，传 `--latest=false`。RC 仍按现行规则以 `--prerelease` 发布。
  - 判定结果作为作业输出交给后续作业，只用于记录；`desktop` 作业对所有正式版做同样的处理。
  - 旧线补丁的用户：Sparkle 读取 latest 的 feed，提供的是更高的最新正式版，而不是该旧线补丁；旧线补丁可经 DMG 或 Homebrew 手动安装。
  - 残余竞态：两个正式版的发布并行时，若各自在对方的 release 创建之前完成比较，两者都会传 `--latest=true`，后创建的成为 latest。若后创建的是较低版本，feed 就指向它：构建号低于它的用户会收到它，已发布的更高版本则不会经 Sparkle 提供给任何人。之后的旧线补丁传 `false`，不会纠正；只有之后某个高于全部已发布正式版的发布才会重新设定 latest。纠正办法是维护者核对 Releases 页的 Latest 标记，用 `gh release edit <最高正式版标签> --latest` 改回。流程不为此增加自动机制；维护者连续发布正式版时，应等前一个 `release` 作业完成再推送下一个标签。
- **CI 接入。** 在 `release.yml` 的 `desktop` 作业中，签名、公证、staple 与生成最终 ZIP 之后：
  - **生产值核对。** 先从成品 `AgentDeck.app` 和最终 ZIP 内解出的 App 读回 `SUFeedURL` 与 `SUPublicEDKey`，核对它们等于生产地址和 `packaging/sparkle/public-ed-key.txt`，并确认未启用测试模式。稳定版与 RC 都做此核对，不通过就不上传任何桌面资产。
  - **上传前清点。** 先列出该 release 已有的桌面资产：DMG、ZIP、桌面校验和，正式版另有 `appcast.xml`。上传一律不使用 `--clobber`。
  - **首次上传（一件桌面资产都没有）。** 标签匹配 `^v\d+\.\d+\.\d+$` 时，用 `scripts/release-notes-from-tag.sh` 取发布说明，运行 `render-appcast.sh`；先上传 DMG、ZIP 与桌面校验和，最后上传 `appcast.xml`，保证 appcast 出现时它引用的 ZIP 已在。
  - **同标签重跑，资产齐全。** 不重传。下载已有资产核对：ZIP 与桌面校验和相符；正式版另核对 enclosure 的 URL、长度与已有 ZIP 一致，`sparkle:version` 等于该标签推导出的构建号，并用 Sparkle 自带的 `sign_update --verify <zip> <edSignature>` 验证签名。全部一致就复用，任一不符就停止。
  - **其他任何情况（只上传了一部分，或互不相符）。** 停止，不补传、不覆盖，错误信息列出已有与缺失的资产。由维护者用 `gh release delete-asset` 删除该 release 的全部桌面资产后重跑 `desktop` 作业。这些资产此时没有生效引用：缺 appcast 时 Sparkle 引用不到它们，Cask 作业依赖 `desktop` 作业成功（`needs: [release, desktop]`），tap 也引用不到它们。恢复只重跑失败的作业，不重跑整个工作流：`release` 作业遇到已存在的 release 会失败，现状如此。
  - secret `SPARKLE_ED_PRIVATE_KEY` 只在生成与核对步骤以 `env` 注入，经 stdin 传给工具，不出现在命令行与日志中。
  - `scripts/verify-release-artifacts.sh` 仍专用于 `release` 作业的 CLI 归档预检，不混入桌面产物。桌面 appcast 校验由 `render-appcast.sh` 执行，工作流结构由 `scripts/check-release-workflow.rb` 与 `scripts/check-release-preflight-workflows.rb` 守护。
- **已知窗口。** `release` 作业先创建 release，`desktop` 作业稍后才上传 appcast。其间 latest 没有 appcast，后台检查静默失败，手动检查显示 Sparkle 错误；`desktop` 作业失败时也是如此：尚未上传任何桌面资产时重跑该作业即可恢复，已上传一部分时按上条由维护者删除后重跑。这是 release 资产托管的通行代价（调研 §7）。
- **预检。** `release-preflight.yml` 的 `desktop` 作业在打包前先在临时钥匙串用 `generate_keys` 生成一次性测试密钥对，按测试模式在签名前成对写入配套测试公钥与不可达的回环地址（如 `http://127.0.0.1:9/appcast.xml`），产物在 `dist/sparkle-test/`、不上传，再对生成的候选 ZIP 用对应测试私钥演练 `render-appcast.sh` 并通过全部字段与签名核对，不接触生产 secret。ad-hoc 预检只证明打包与 appcast 流水线可用，与真实 Developer ID 签名公证证据分开记录。
- **凭据边界。** 两类凭据分开：生产 Sparkle EdDSA 私钥（`SPARKLE_ED_PRIVATE_KEY`）只在 `release.yml` 的 `desktop` 作业中使用，预检与一切隔离验收都用运行中临时生成的测试密钥，不得接触它；公证凭据只在发布工作流中使用；Developer ID 签名身份只有两处使用：发布工作流，以及更新验收工作流（产品负责人 2026-12-23 决定）。后者只能经受保护的 environment 取得证书，见[验收证书的 environment](#验收证书的-environment)。验收候选不公证，理由见[验收候选的签名](#验收候选的签名)。预检按现状 ad-hoc 签名、不公证（`release-preflight.yml` 第 155 行）。
- **密钥保管与轮换。** 维护者在自己的 Mac 上运行一次 `generate_keys`，私钥留在其登录钥匙串，用 `generate_keys -x` 导出到离线备份，再存为 GitHub Actions secret `SPARKLE_ED_PRIVATE_KEY`。公钥写入 `packaging/sparkle/public-ed-key.txt`（须在合入可分发打包改动前就绪，不得用测试公钥占位进入分发包）。私钥不进仓库、文档、日志或 CI 产物。按所选默认校验策略（`SUUpdateValidator.m:338–374`）：若仅 EdDSA 私钥丢失但原有 Developer ID 代码签名身份仍有效，可生成新 EdDSA 密钥对，用原 Developer ID 签名发布带有新 `SUPublicEDKey` 且用新私钥签包的过渡/新版本完成轮换（无需旧私钥）；仅当 EdDSA 私钥与 Developer ID 代码签名两条信任链同时不可用时，已安装用户才必须手动重装。
- **发布说明。** 会提升核心 schema 的版本，须在发布说明中写明，并指向使用手册的升级前备份与退回步骤。这段文字内嵌在 appcast 中，直接呈现在 Sparkle 的更新窗口里。

## 测试与验收方法

- **自动化（无网络）。** XCTest 以替身 `UpdaterControlling` 与工厂协议隔离 `SPUUpdater`，覆盖：Debug、本地 Release、普通测试与缺任一键时不创建更新器、不出现菜单项与设置组；两键齐全的测试 bundle 仅经替身工厂创建；`Info.plist` 含 `SUEnableSystemProfiling = NO` 且不预设四个自动更新键；菜单项标题在 gentle reminder 各回调下的切换与 `canCheckForUpdates` 禁用态；设置开关与 Sparkle 属性的双向绑定、关闭自动检查时自动安装有效值变关且禁用、重开后恢复原偏好。脚本测试用测试密钥与合成 ZIP 覆盖 `render-appcast.sh` 的字段核对与拒绝路径（含缺少 `--embed-release-notes` 产生外链、公钥与私钥不匹配、版本/构建号/最低系统不符等），以及独立的无 Homebrew 打包测试脚本验证 `package-macos-app.sh` 的生产/测试覆盖护栏、写键与嵌套签名顺序。Cask 渲染测试断言 `auto_updates true`。
- **真实替换（只在 CI）。** 由单独的手动触发工作流在 GitHub 托管的 `macos-26` runner 上执行，维护者本机永远不执行。每个作业都是一台新的虚拟机，用完即弃（[GitHub 托管 runner](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)）。做法沿用 Sparkle 自己的 CI：它在 `macos-26` 上用 XCUITest 驱动测试应用，从本地 HTTP feed 下载、替换并重启，再读磁盘上的版本号（[`ci.yml` 57–66 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/.github/workflows/ci.yml#L57-L66)、[`SUTestApplicationTest.swift`](https://github.com/sparkle-project/Sparkle/blob/2.11.0/UITests/SUTestApplicationTest.swift)）。
- 不使用生产 Sparkle EdDSA 私钥（凭据边界见[发布侧](#发布侧)），不在本机执行改变 Homebrew 状态的命令，不接触任何用户的 `~/.agentdeck` 或 App Group。

### 验收候选的签名

两个候选 `0.11.0` 与 `0.11.2` 用现有打包脚本的测试模式产出，构建号按标签推导，签名前成对注入同一测试公钥与回环 `SUFeedURL`。签名用 Developer ID，参数与发布相同：Hardened Runtime、安全时间戳、同一套 entitlements。因此验收覆盖真实的 Team ID 匹配与框架加载，打包脚本不需要改动。

- **不公证。** 以 `AGENTDECK_SKIP_NOTARIZATION=1` 打包，验收工作流不需要公证凭据。
  - Sparkle 的安装校验只看 EdDSA 与代码签名，不看公证（[`SUUpdateValidator.m` 301–375 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUUpdateValidator.m#L301-L375)）。
  - Gatekeeper 的公证检查针对用户从外部下载后打开的软件（[Apple 平台安全](https://support.apple.com/guide/security/gatekeeper-and-runtime-protection-sec5599b66df/web)）。候选在同一台 runner 上产出，不带隔离属性；Sparkle 安装前也会解除新 bundle 的隔离属性。
  - Sparkle 会用 `gktool` 预扫描新 App，扫描失败只记日志，不中止安装（[`SUPlainInstaller.m` 48–53、93–123 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Autoupdate/SUPlainInstaller.m#L48-L123)）。
  - 首跑须确认未公证候选能正常启动。公证与 staple 由发布工作流对最终产物核对。
- **不外传。** 候选带有效签名但只指向回环 feed，不上传为 artifact，也不进入 release。

### 验收证书的 environment

证书只交给 `main` 上的工作流定义。做法取自 GitHub 官方博客：有写权限的人可以建分支、改工作流来使用 secret，对策是让 environment 只接受 `main`，并保护 `main`（[Implementing least privilege for secrets in GitHub Actions](https://github.blog/security/application-security/implementing-least-privilege-for-secrets-in-github-actions/)）。

使用证书的作业声明 `environment: update-acceptance`。GitHub 只把 environment secret 交给声明了它的作业，并且要等批准之后才给（[GitHub 文档](https://docs.github.com/en/actions/reference/workflows-and-actions/deployments-and-environments#environment-secrets)）。保护要求如下：

| 项目 | 要求 |
| --- | --- |
| 允许的引用 | 只允许 `main` 分支，不加 PR 引用。规则按 `GITHUB_REF` 匹配（[GitHub 文档](https://docs.github.com/en/actions/reference/workflows-and-actions/deployments-and-environments#deployment-branches-and-tags)），所以 PR 或其他分支上改过的工作流即使声明了这个 environment，也会被拒绝，拿不到证书 |
| 批准人 | 仓库所有者为唯一的 required reviewer，在网页上亲自批准；自动化与 agent 不调用批准接口 |
| 自己批准自己 | 允许，即不启用 Prevent self-review。仓库只有一名维护者，启用后由其触发的运行无人能批。因此批准是一次人工确认，不是第二人复核 |
| 管理员绕过 | 关闭「Allow administrators to bypass configured protection rules」，它默认开启 |
| secret | `UPDATE_ACCEPTANCE_CERTIFICATE`（`.p12` 的 base64）与 `UPDATE_ACCEPTANCE_CERTIFICATE_PASSWORD`，只存在这个 environment 中 |

`main` 现有的保护已满足前提：改动必须走 PR，管理员也受约束，禁止强推和删除（2026-12-23 只读查询）。官方做法还用 CODEOWNERS 要求他人评审工作流改动；本仓库只有一名维护者，要求他人评审会让其 PR 无法合并，因此不启用，见剩余风险。

**候选与工作流分开。** 工作流取自 `main`，候选由输入 `target_sha` 指定，两者通常不是同一个提交。候选的身份由 `main` 上的工作流核对，不交给候选里的脚本：

1. 身份作业不声明 environment，也不执行候选代码。它断言：
   - 事件为 `workflow_dispatch`，`github.ref` 为 `refs/heads/main`；
   - `github.workflow_ref` 为 `kitdine/agent-deck/.github/workflows/sparkle-update-acceptance.yml@refs/heads/main`；
   - `target_sha` 是 40 位完整提交，并且能从本仓库的某个分支到达。

   最后一条用来拒绝 fork：fork 与上游共享 Git 数据，fork 里的提交也能从上游仓库按 SHA 取到（[GitHub 文档](https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/working-with-forks/about-permissions-and-visibility-of-forks)）。
2. 身份作业把下列事实写入运行页面，然后验收作业才进入等待批准。
3. 验收作业检出 `target_sha` 后，在执行任何候选代码、读取证书之前，再断言 `git rev-parse HEAD` 等于 `target_sha`。

**批准前核对。** 运行名称写明完整的 `target_sha`。所有者在运行页面核对以下各项，任一不符或缺失就拒绝：

| 核对项 | 应为 |
| --- | --- |
| 事件类型 | `workflow_dispatch` |
| 运行引用与提交（`github.ref`、`github.sha`） | `refs/heads/main` 与当时的 `main` 提交 |
| 工作流路径与引用（`github.workflow_ref`） | 上面写定的完整值 |
| 工作流提交（`github.workflow_sha`） | 已评审并合入 `main` 的工作流版本 |
| 候选提交（`target_sha`）与所在分支 | 主控给出的待验收候选；其打包脚本、验收脚本与 helper 已通过评审 |
| 候选关联的 PR 编号 | 有则核对，没有写「无」。运行本身不由 PR 触发 |

**证书的使用与清理。**

- 导入由 `main` 上的工作流步骤完成。证书进入本次运行的临时钥匙串，口令在运行中随机生成，不传给候选脚本；导入后立即删除 `.p12`。
- 两个候选签完就删除钥匙串，再开始运行场景。作业结束时无论成败，再清理一次钥匙串与 `.p12`。
- secret 名称与发布工作流不同。同名时，environment 里缺了 secret 会悄悄改用仓库级的那一份；名称不同，缺失就直接失败。引用不存在的 environment 时，GitHub 会自动建一个没有保护规则的（[GitHub 文档](https://docs.github.com/en/actions/how-tos/deploy/configure-and-manage-deployments/manage-environments)），不同的名称也让这种情况失败。

**剩余风险。**

- **候选代码与证书同在一个作业。** 打包脚本在签名前会执行候选 helper 的 `version` 与 `completion`（`scripts/package-macos-app.sh` 第 228、249–251 行），打包与签名脚本本身也来自候选。所以批准的含义是「这份候选代码可以在持有证书的作业里运行」。签完删除钥匙串只保护后面的场景阶段，隔离不了签名阶段已执行的代码。
- **没有第二人把关。** 能把改动合入 `main` 的人可以改这份工作流，批准人也是同一名维护者。使用所有者凭据的程序在技术上也能调用批准接口或改保护规则，「不得调用」只是规则。
- **只保护这一份证书。** 发布工作流仍按现状使用仓库级 secret，本专题不改。

### 验收环境与取证

- **界面驱动。** 用 XCUITest，以 `XCUIApplication(url:)` 启动被替换的 App。它依靠 macOS 的自动化模式，不需要给任何程序授予辅助功能权限；runner 镜像已预先启用该模式（[`configure-machine.sh`](https://github.com/actions/runner-images/blob/1802dcc9b837519f9d0a5fe6a5876ed4fc41e5ad/images/macos/scripts/build/configure-machine.sh)）。不用 `osascript`、System Events 或 VoiceOver。Sparkle 的更新窗口与按钮自带标识（`SUUpdateAlert`、`SPUUserUpdateChoiceInstall|Skip|Dismiss`、`SUStatusInstallAndRelaunch`）；首次询问窗口没有，固定英文后按标题匹配。替换后重启的新进程不由 XCUITest 启动，改用进程列表与磁盘上的 `Info.plist` 核对。
- **回环 feed 用 `localhost`，不用 IP。** macOS 14 起 ATS 默认拒绝连接 IP 地址，但仍允许 `localhost` 这类非限定域名（[Apple 文档](https://developer.apple.com/documentation/bundleresources/information-property-list/nsapptransportsecurity/nsallowslocalnetworking)）。Sparkle 的测试应用也用 `http://localhost`，没有 ATS 例外（[`TestApplication-Info.plist`](https://github.com/sparkle-project/Sparkle/blob/2.11.0/TestApplication/TestApplication-Info.plist)）。因此不加 `NSAppTransportSecurity`。对非 HTTPS feed，Sparkle 只记录一条警告（[`SPUUpdater.m` 286–314 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L286-L314)）。
- **请求取证。** 回环服务记录全部 HTTP 请求，但看不到发往别处的连接。因此另用 `sudo tcpdump -i pktap,all -k NPD` 按进程记录 AgentDeck 及其子进程的出站连接，任何非回环目标都判失败；runner 提供免密 `sudo`。先做两项对照：App 对回环 feed 的请求能归到它的 PID，一个已知的非回环连接能被抓到。额度读取保持关闭，免得启动第三方客户端联网。
- **各抓包场景的系统代理。** 真实运行和演练先用前台 URLSession 助手解析一次性域名，先按域名、助手活动窗口与 DNS 目标端口选出可能出站的查询，排除明确入站的报文。须至少取得一条，且每条均能核实 mDNSResponder 的系统路径、出站方向及指向助手 PID 的 eproc。对照无法证明时，真实取证未完成，演练未通过。Sparkle 2.11.0 使用普通 URLSession，助手使用同一框架的前台临时会话以避免缓存干扰。本机总入口、候选 build 和 rehearsal 共用同一检查，扫描 App、共享代码和 Widget 源码中的后台 URLSession 构造，命中即停止。两者的归属对照均无额外静置，结束前共用约 2 秒的抓包收尾等待。对照通过后，演练单独抓包静置，看到已归类的 nsurlsessiond 出站报文即收尾，静置上限 300 秒。超时未观察到只作诊断，出现归属未决则演练失败。产物按代理进程、eproc 形态与归类结果统计条数。
- **代理归属。** App 或子进程的非回环出站仍判失败，包括 eproc 指向它们的报文。发起者字段存在但 PID 无法识别，或发送者的系统可执行路径无法核实时，判归属未决。只允许抓包名称按 15 或 16 字符截断。采样路径须匹配允许的完整可执行文件名和系统位置。归属对照成立、方向明确、路径经核实而报文没有标出发起者时，归为系统自身流量，用户已于 2026-12-24 批准。eproc 指向代理自身的报文同样没有说明替谁发送，按同样方式处理，这一条是主控裁定。目标不在 Apple 的 17.0.0.0/8 内时单列为须人工判读，不自动失败。记录逐包原始行，脱敏本机标识和疑似密钥。摘要逐组显示 PID、路径、eproc 与依据。
- **到期对照。** 零请求结论须在自动检查已到期的条件下得出：按 [Sparkle 官方测试方法](https://sparkle-project.org/documentation/#6-test-sparkle-out)删除该 bundle 的 `SULastCheckTime`（无记录即按已到期处理，见 `SPUUpdater.m` 583–584 行）。先在相同条件下开启自动检查跑一次正向对照，观察到请求；再在关闭状态下观察同样长的窗口。切换开关后重启 App，只统计重启之后新发起的请求。
- **授权后替换的两个权限。** Sparkle 替换 root 归属的 App 时要过两关，放行第一关不等于能安装：
  1. 自定义授权项 `com.kitdine.agentdeck.sparkle2-auth`，由 `AuthorizationCopyRights` 检查（[`SUInstallerLauncher.m` 237–247 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/InstallerLauncher/SUInstallerLauncher.m#L237-L247)）。
  2. 向系统域提交安装任务。`SMJobSubmit` 要求授权引用含有 [`kSMRightModifySystemDaemons`](https://developer.apple.com/documentation/servicemanagement/ksmrightmodifysystemdaemons)，即 `com.apple.ServiceManagement.daemons.modify`（macOS SDK `ServiceManagement.h` 中 `SMJobSubmit` 的说明；[`SUInstallerLauncher.m` 256–292 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/InstallerLauncher/SUInstallerLauncher.m#L256-L292)）。macOS 26 上该权限默认只给 root，或要求管理员认证且凭据不共享。
- **在 runner 上取得这两个权限。** 用免密 `sudo` 运行 `security authorizationdb write <权限名> allow`，把两项都改为放行；先保存原定义，场景结束后恢复。这只改授权策略，App 仍以普通用户运行；不得改用 root 启动 App 或手工执行安装器来代替。Sparkle 只显式申请了第一项，系统是否会按放行后的策略接受第二项，以及 macOS 26 是否允许改写这项系统权限，目前都不确定，由首跑证实。
- **授权后替换的通过判据。** 以下全部成立才算通过：系统域任务 `com.kitdine.agentdeck-sparkle-updater` 提交成功；安装器以 root 运行；旧版进程退出后，磁盘上的 App 变为 `0.11.2`，代码签名有效，归属仍为 root；新版能启动。自定义授权项检查成功不算通过。失败按所在阶段分类记录：

  | 阶段 | 现象 |
  | --- | --- |
  | 改写授权策略 | `authorizationdb write` 失败，或读回的规则不是放行 |
  | 自定义授权项 | Sparkle 记录 `Failed copying system domain rights`，或出现授权弹框 |
  | 系统域提交 | Sparkle 记录 `Submit error` |
  | 安装与替换 | 任务已提交，但版本、归属、签名或启动任一不符，或超时 |

- **首跑核对。** 以下几点没有现成先例，首次运行时先核对：XCUITest 能否右键点击 `LSUIElement` 应用的菜单栏图标；未公证候选能否正常启动；`pktap` 能否完整归因；放行两个权限后系统域安装能否完成。任一项被否定，就停止并回到设计，不自行变通。

### CI 可行性

「可行」指 Sparkle 的 CI 已有同类先例，或只涉及 CLI。「有条件」指做法有源码或文档依据，但没有先例，须在首跑中证实。「以替代方式覆盖」指 runner 上测不到，做法见 [tasks.md · 以替代方式覆盖的验收项](tasks.md#以替代方式覆盖的验收项)。各项都尚未在本仓库的 runner 上实测。

| 步骤 | 可行性 | 做法与依据 |
| --- | --- | --- |
| 首启、询问前、拒绝后、设置关闭后零请求；单次手动检查 | 有条件 | XCUITest 操作，回环日志与进程级记录双重取证 |
| 发现更新、跳过、稍后、安装并重启 | 可行 | Sparkle CI 有同类测试，跳过与稍后的按钮有标识 |
| 菜单项变为「有可用更新…」 | 有条件 | 让 feed 延迟 3 秒以上再响应，Sparkle 便不再视为临近启动（[`SPUStandardUserDriver.m` 196–198 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUStandardUserDriver.m#L196-L198)） |
| Developer ID 签名候选 | 有条件 | 导入证书的做法与 `release.yml` 的 `desktop` 作业相同，证书来自只接受 `main` 的 environment |
| EdDSA 签名无效、内部代码签名损坏时拒绝 | 有条件 | 两版签名身份相同，另造两个反例 ZIP；Sparkle 的 CI 只在单元测试中覆盖这项校验 |
| 退出时安装 | 可行 | Sparkle CI 的 `test3AutomaticUpdate` |
| 断网 | 以替代方式覆盖 | 停掉回环服务；runner 不能整机断网，否则作业失联 |
| 可控安装失败与恢复 | 有条件 | 出现「安装并重启」后给旧包加 `uchg` 标志，原子交换与移包都会失败，旧包留在原位；去掉标志后再更新 |
| 需要授权：不允许交互时不安装 | 有条件 | 把 App 归属改为 root，自动安装返回 `AuthorizeLater`（[`SUInstallerLauncher.m` 468–472 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/InstallerLauncher/SUInstallerLauncher.m#L468-L472)） |
| 需要授权：授权后替换 | 有条件 | 用 `authorizationdb` 预先放行自定义授权项与系统域权限两项，不出现弹窗；须实际完成系统域安装并替换为新版，判据见[验收环境与取证](#验收环境与取证)。Sparkle 自己的 CI 没有这样的先例 |
| 需要授权：用户取消 | 以替代方式覆盖 | 弹框由系统安全进程显示，XCUITest 不能驱动；以 Sparkle 源码为依据（[`SUInstallerLauncher.m` 237–247、301–303 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/InstallerLauncher/SUInstallerLauncher.m#L237-L303)） |
| Widget 扩展注册 | 有条件 | 现有 Cask 作业已在 runner 上核对注册（`scripts/check-macos-widget-registration.sh`） |
| Widget 读旧快照与实际显示 | 以替代方式覆盖 | 往桌面添加 Widget 没有脚本接口；读旧快照由自动测试覆盖 |
| `schema_ahead` 与备份恢复 | 可行 | 只用 CLI 与一次性状态目录 |
| A7：退出走 H1 后才替换 | 有条件 | 装配候选上比较进程退出与 bundle 更换的时刻，另核对无残留子进程 |
| A7：路径缺失窗口内的 CLI | 以替代方式覆盖 | 安装器与新 App 的 Team ID 相同时走原子交换，路径不会缺失（[`SUPlainInstaller.m` 361–365 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Autoupdate/SUPlainInstaller.m#L361-L365)）；失败退回移包时窗口也极短，不能稳定命中 |

### 运行位置

用单独的工作流 `.github/workflows/sparkle-update-acceptance.yml`，不并入发布预检。

- 发布预检将 race 拆成 6 片，最多同时跑 3 片。加上技术预检和桌面预检，最多同时运行 5 个 macOS 作业。GitHub 的 Free、Pro、Team 方案同时最多运行 5 个 macOS 作业（[限额](https://docs.github.com/en/actions/reference/limits)）。再加一个就要排队，而本仓库的 macOS 作业排队满 15 分钟曾被取消。
- 验收只需对装配候选执行一次，预检可能重跑多次。
- 只有 `workflow_dispatch` 一种触发，用输入 `mode` 区分两种运行。不设 PR 标签触发：PR 的引用拿不到证书，标签没有用处。

  | `mode` | 从哪里触发 | 候选 | 证书 |
  | --- | --- | --- | --- |
  | `rehearsal`（默认） | 任意分支 | 该分支当前提交 | 不声明 environment，不引用 secret |
  | `acceptance` | 只能是 `main` | 输入的 `target_sha` | 经 environment 批准后取得 |

- **工作流文件先合入 `main`。** `workflow_dispatch` 只在默认分支已有该文件时可用（[GitHub 文档](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#workflow_dispatch)）。因此用一个只含工作流文件的 PR 先行合入，不带产品代码。验收脚本与测试仍留在候选里，日常迭代不需要再改 `main`。
- **如何调试。** 文件合入后，从分支触发会使用该分支上的工作流版本（[GitHub 文档](https://docs.github.com/en/actions/concepts/workflows-and-actions/workflows)），所以工作流与脚本的改动都能先在分支上演练。演练用 ad-hoc 签名，检查打包、appcast 与反例生成、回环服务、`pktap` 对照、授权策略的改写与恢复，并编译 UI 测试。演练不做真实替换，诊断和既有对照分开记录，均不算验收证据。诊断证据包含步骤错误、清理结果和 Widget 原始日志。

  - **系统域提交。** 在两项规则读回放行后，用普通用户进程按 Sparkle 2.11.0 的顺序申请自定义授权，并给一次性 label 提交 `/usr/bin/id -u`。记录授权与提交结果、新出现的 SecurityAgent 和任务实际 UID。结束时移除专用任务并读回确认，再恢复授权规则。能否无交互提交是可用的诊断信号。它不覆盖 root 执行包内 `Autoupdate` 的签名、公证和隔离检查，也不覆盖 Sparkle XPC、真实替换和属主恢复。
  - **零 Widget 实例的重载日志。** 在空白 runner 上先核对既有 AgentDeck 扩展登记。本作业工作区或临时目录下的构建副本可按精确路径注销并读回确认，其他路径使探测停止并记录。ad-hoc 加 Hardened Runtime 加载不了 `Sparkle.framework`，所以把候选复制到 `/Applications` 下的独立路径，仅对复制包去掉 Hardened Runtime 并由内向外重签，保留 entitlements。登记并读回扩展后，最多等待 10 秒，核对本次登记之后 `chronod` 对同一扩展的 `Added extensions`。观察到后写入并读回新的统一日志标记，再执行现有的 `--reload-widget-timelines`。只采纳同一 `bootUUID` 且 `machTimestamp` 晚于对应标记的记录。墙钟用于检索与记录，标记的 tick 与等待耗时保存到 `evidence/log-boundaries.jsonl`。对客户端和 `chronod` 日志分类，分别保存发现与重载原始日志。该参数在常规 App 初始化之前退出。结束时先注销扩展再删除复制包。此探测不覆盖带 Team ID 的扩展登记、`chronod` 对 Developer ID 候选的接纳、App Group 访问和 Hardened Runtime 加载。

  `acceptance` 的 `flow` 也按同一范围注销构建副本。磁盘上的实际安装与其扩展登记不会被注销，旧版与新版阶段仍须分别核实登记唯一且位于安装路径。验收保留 Release App 的正常启动路径，收集该进程与 `chronod` 的原始重载日志并按下表分类。分类及采集错误均为「诊断，不参与判定」。

  **判读顺序。** 先查探测清理。若任一探测清理失败且兜底也失败，先解决清理，再申请真实运行。作业摘要显示探测结论和关键原始行。Widget 的四类观察值供诊断使用。

  | 授权观测 | 含义 |
  | --- | --- |
  | `SMJobSubmit 0`、UID 0，且未见 SecurityAgent | 系统域提交和 root 执行均已观察到。短命任务退出后可以已经不在登记中 |
  | `SMJobSubmit 0`，无 UID | 系统接受提交，尚未证实以 root 执行，结论未完成 |
  | `SMJobSubmit 0`，UID 非 0 | 系统任务未以 root 执行，结论阴性 |
  | `AuthorizationCopyRights` 非 0 | 自定义项授权未取得。常见值 `-60005` 为拒绝，`-60006` 为取消，`-60007` 为不允许交互 |
  | `SMJobSubmit` 非 0 | 系统域提交被拒绝。值 `4` 为授权失败 |
  | 出现 SecurityAgent | 仍需交互，结论阴性 |
  | 某步仅有 `begin`，无 `result` | 该调用超时，结论未完成 |
  | `SMJobRemove 6` | 未找到上一次任务，属正常。最终清理单独读回 |

  | Widget 观测 | 诊断结论 |
  | --- | --- |
  | 新进程记录 `reloadTimelines(ofKind:)`，`chronod` 非错误日志中有本扩展、本次 AgentDeck PID 的 `Reload with configuration [externalRequest(… reason: WidgetCenterServer)` | 阳性，已观察到本次请求被处理 |
  | 只有具体 kind 的 `Setting last requested reload date`（含错误形式），没有上述处理记录 | 需人工判读。请求已到达服务，尚无实例处理证据 |
  | 客户端有请求，`chronod` 只有 `Ignoring restricted or unknown extension` 或无相关记录 | 阴性，窗口内未取得处理证据。`Ignoring` 只作旁证 |
  | 客户端有请求，服务端仅有 `kind=all`、`extensionChanged` 等登记副作用 | 阴性 |
  | 未等到本次登记的 `Added extensions`，或客户端日志、命令、主查询未完成 | 未完成 |
  | 其余无法确认来源、原因或处理结果的 `chronod` 重载记录 | 需人工判读。演练的原始记录在 `widget-reload-matches.ndjson` 和 `widget-chronod-by-bundle.ndjson` |

  补充日志查询超时会单独记录，主查询已得出的结论仍有效。

  授权探测阳性时，可按其余门槛申请真实运行。阴性时先查授权途径，暂缓完整真实运行。未完成时从 `authorization-steps.txt` 查停止点，修复后重跑。

  正式签名版的样本显示，处理记录按时间线实例产生，且可与 `Ignoring` 同时出现。演练 [51570961272](https://github.com/kitdine/agent-deck/actions/runs/51570961272) 中，ad-hoc 候选在发现扩展后请求重载，仍未取得处理记录。零实例 runner 上正式签名候选的行为未知。按用户 2026-12-24 的决定，更新后小组件刷新未在自动验收中验证。v0.11.0 发版说明须写明此项。

  演练 run `51561150587` 已观察到无交互的 `SMJobSubmit 0` 和 UID 0。包内 `Autoupdate` 的签名、公证、隔离检查、Sparkle XPC、真实替换和属主恢复仍须真实验收。Release App 的重载可能早于 `chronod` 发现扩展，系统版本也可能改变未公开的日志正文。这些情况会体现在诊断记录中。

  工作流改动经 PR 合入 `main` 后才对 `acceptance` 生效。
- **与装配门禁相容。** A7 的装配候选只要已推送到本仓库分支，就能作为 `target_sha` 传入，不必先合入 `main`。
- 全部场景放在一个 macOS 作业内串行执行，只占一个 macOS 名额（身份作业用 Linux runner），也不需要用公开 artifact 传递已签名的候选。运行时避开预检。

## 依赖

- **T4。** 依赖 T4 提交 `eee8a334` 的 H1、H4、H6–H8、H10（已撤销 H3、H9）。替换路径集成与联合验收需这些条款与版本契约一致；A7 联合实测另依赖 H1 已在装配候选中实现。
- **T5。** 不修改 popover。更新入口位于菜单栏图标的右键菜单与设置窗口，与 T5 精简后只保留右下 Health 图标的底栏不冲突。
- **规则与契约。** 需求中的 C1–C7 生效前，阻断依赖它们的实施与装配。
