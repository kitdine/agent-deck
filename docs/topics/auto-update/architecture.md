---
status: active
created: 2026-12-19
updated: 2026-12-20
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
- **H10。** 新 App 在有效发布后请求 Widget 时间线重载；同路径注册与时间线由 T6 隔离实测。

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
- 「退出时安装」不重启：在用户再次打开 App 之前，Widget 显示新扩展读到的最后一次发布，其新鲜度提示按现有规则。退出安装后首次重启前与重启后的 Widget 实际状态作为实施与验收必核项（若发现新扩展读取旧快照异常则回到设计）。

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
- **凭据边界。** 两类凭据分开：生产 Sparkle EdDSA 私钥（`SPARKLE_ED_PRIVATE_KEY`）只在 `release.yml` 的 `desktop` 作业中使用，预检与一切隔离验收都用运行中临时生成的测试密钥，不得接触它；公证凭据只在发布工作流中使用；Developer ID 签名身份用于发布工作流，以及维护者在独立测试账号中运行的直装验收（由维护者放入该账号的钥匙串）。直装验收用 Developer ID 签名，是因为 Widget 读共享 App Group 需要带 Team ID 的签名；它不公证，因为候选在本机产出、不带隔离属性，Sparkle 安装新版时也会解除新 bundle 的隔离属性（[`SUPlainInstaller.m` 48–53 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Autoupdate/SUPlainInstaller.m#L48-L53)）。预检按现状 ad-hoc 签名、不公证（`release-preflight.yml` 第 155 行）。
- **密钥保管与轮换。** 维护者在自己的 Mac 上运行一次 `generate_keys`，私钥留在其登录钥匙串，用 `generate_keys -x` 导出到离线备份，再存为 GitHub Actions secret `SPARKLE_ED_PRIVATE_KEY`。公钥写入 `packaging/sparkle/public-ed-key.txt`（须在合入可分发打包改动前就绪，不得用测试公钥占位进入分发包）。私钥不进仓库、文档、日志或 CI 产物。按所选默认校验策略（`SUUpdateValidator.m:338–374`）：若仅 EdDSA 私钥丢失但原有 Developer ID 代码签名身份仍有效，可生成新 EdDSA 密钥对，用原 Developer ID 签名发布带有新 `SUPublicEDKey` 且用新私钥签包的过渡/新版本完成轮换（无需旧私钥）；仅当 EdDSA 私钥与 Developer ID 代码签名两条信任链同时不可用时，已安装用户才必须手动重装。
- **发布说明。** 会提升核心 schema 的版本，须在发布说明中写明，并指向使用手册的升级前备份与退回步骤。这段文字内嵌在 appcast 中，直接呈现在 Sparkle 的更新窗口里。

## 测试与验收方法

- **自动化（无网络）。** XCTest 以替身 `UpdaterControlling` 与工厂协议隔离 `SPUUpdater`，覆盖：Debug、本地 Release、普通测试与缺任一键时不创建更新器、不出现菜单项与设置组；两键齐全的测试 bundle 仅经替身工厂创建；`Info.plist` 含 `SUEnableSystemProfiling = NO` 且不预设四个自动更新键；菜单项标题在 gentle reminder 各回调下的切换与 `canCheckForUpdates` 禁用态；设置开关与 Sparkle 属性的双向绑定、关闭自动检查时自动安装有效值变关且禁用、重开后恢复原偏好。脚本测试用测试密钥与合成 ZIP 覆盖 `render-appcast.sh` 的字段核对与拒绝路径（含缺少 `--embed-release-notes` 产生外链、公钥与私钥不匹配、版本/构建号/最低系统不符等），以及独立的无 Homebrew 打包测试脚本验证 `package-macos-app.sh` 的生产/测试覆盖护栏、写键与嵌套签名顺序。Cask 渲染测试断言 `auto_updates true`。
- **真实替换（隔离）。** 由维护者在独立测试 macOS 账号中，按测试模式产出 `0.11.0` 与 `0.11.2` 两个 Developer ID 签名候选（构建号按标签推导，不公证），签名前成对注入同一测试公钥与验收回环 `SUFeedURL`。feed 由验收脚本用 `render-appcast.sh` 生成，并在回环地址上托管（项目规则允许范围受限的回环测试服务）。
  - **请求取证。** 回环服务的日志只能看到发往它的请求。因此另以进程为单位记录 AgentDeck 进程及其子进程的全部出站连接，任何非回环目标都判失败。候选方法是 `nettop` 按 PID 记录，或 CFNetwork 统一日志按进程过滤。验收期间额度读取保持关闭，免得启动第三方客户端联网。
  - **到期对照。** 零请求结论须在自动检查已到期的条件下得出：按 [Sparkle 官方测试方法](https://sparkle-project.org/documentation/#6-test-sparkle-out)，在隔离账号中删除该 bundle 的 `SULastCheckTime`（无记录即按已到期处理，见 `SPUUpdater.m` 583–584 行）。先在相同条件下开启自动检查跑一次正向对照，观察到请求；再在关闭状态下观察同样长的窗口。切换开关后重启 App，只统计重启之后新发起的请求。
  - **待实测核对项。** 一是上述进程级取证能否完整归因 App 及其子进程的连接；二是 ATS（`NSAllowsLocalNetworking`）对回环与裸 IP 的限制，以及 Sparkle 对非 HTTPS feed 的处理。任一项被否定，就停止并回到设计，不自行变通。
- 不使用生产 Sparkle EdDSA 私钥（凭据边界见[发布侧](#发布侧)），不在本机执行改变 Homebrew 状态的命令，不读写真实 `~/.agentdeck` 或真实 App Group。

## 依赖

- **T4。** 依赖 T4 提交 `eee8a334` 的 H1、H4、H6–H8、H10（已撤销 H3、H9）。替换路径集成与联合验收需这些条款与版本契约一致；A7 联合实测另依赖 H1 已在装配候选中实现。
- **T5。** 不修改 popover。更新入口位于菜单栏图标的右键菜单与设置窗口，与 T5 精简后只保留右下 Health 图标的底栏不冲突。
- **规则与契约。** 需求中的 C1–C7 生效前，阻断依赖它们的实施与装配。
