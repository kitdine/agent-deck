---
status: active
created: 2026-12-19
updated: 2026-12-20
---

# 自动更新 — 任务

Beads 专题 `ad-auto-update`，v0.11.0 成员 T6。方案为集成 Sparkle 2.11.0（产品负责人 2026-12-20 决定），范围与取舍见 [需求](requirements.md)，契约见 [架构](architecture.md)。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| architecture.md | [x] | [x] |
| ux/desktop-update.md | [x] | [x] |
| ux/cli-update.md | n/a | n/a |
| tasks.md | [x] | [x] |

CLI 不提供更新命令，也没有新的终端输出（[需求](requirements.md#agentdeck-特有的部分)第 6 条），因此不需要 CLI 界面文档。上一稿的 CLI 文档已随自创方案撤回，其评审记录保留在 `reviews/` 中作为历史。桌面 UX 的界面证据是[共享原型标本](../../../prototype/specimens/auto-update/manifest.json)，与 UX 文档一并评审。

## 门禁

| 门禁 | 成立条件 | 用于 |
| --- | --- | --- |
| G0 | 需求、架构、桌面 UX 与本分解通过评审 | 任务 1（准备提案） |
| G1 | G0，且需求 C1–C6 经主控与产品负责人授权、任务 1 通过评审并生效；C7（A10 改写）经主控与产品负责人批准并在版本契约中生效 | 任务 2–8（其中任务 8 的 A10 验收必须按批准生效的 C7 执行） |
| M1a | 维护者生成生产 EdDSA 密钥对、离线备份私钥，并确认将要写入 `packaging/sparkle/public-ed-key.txt` 的生产公钥 | 任务 5 提交生产公钥及任何可分发构建（含 RC）；不阻塞测试夹具先行开发，严禁用测试公钥占位进入分发包 |
| M1b | 维护者将与 M1a 配对的生产私钥存入 GitHub Actions secret `SPARKLE_ED_PRIVATE_KEY` | 任务 6 合入后的首次正式发布；不阻塞开发、测试与预检 |
| GT4-contract | T4 修订稿（H1 统一排空适用于 Sparkle 发起的退出，撤销 H3、H9 与结果管道，H4 采用 `brew upgrade --cask` 的窗口行为）通过评审，并与版本契约一致 | 替换路径装配集成与任务 8 联合验收（不阻塞专题内独立开发、单测与单专题 Sparkle 隔离预演） |
| GT4-impl | GT4-contract，且 T4 的 H1 统一退出路径已在装配候选中实现 | 任务 8 中的 A7 联合实测 |

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `rules-and-contract-change` | [x] | [x] |
| 2. `sparkle-integration` | [ ] | [ ] |
| 3. `update-menu-entry` | [ ] | [ ] |
| 4. `update-settings-group` | [ ] | [ ] |
| 5. `release-packaging` | [ ] | [ ] |
| 6. `appcast-publishing` | [ ] | [ ] |
| 7. `cask-auto-updates` | [x] | [x] |
| 8. `update-acceptance` | [ ] | [ ] |

## 顺序与文件交接

所有命令从仓库根目录运行。共享文件（`apps/macos/AgentDeck.xcodeproj/project.pbxproj`、`Localizable.xcstrings`、`DesktopCopy.swift`、`DesktopCopyTests.swift`）按 **2 → 3 → 4** 串行写入，避免并行冲突；任务 5 需在 M1a 就绪后提交生产公钥并交付隔离测试输入接口；任务 6 的本地工具与脚本测试（节点 A）可与任务 2–5 并行，工作流接入（节点 B）依赖任务 5；任务 7 独立可并行；任务 8 依赖 2–7，其装配集成与 A7 联合实测另受 GT4-contract / GT4-impl 约束。

修复与复评只跑本任务的定向命令；全量 macOS 与发布检查在最终候选评审 PASS 后由 PR CI（`ci.yml` 的 `make test-macos-app`、`make check-macos-distribution`）和发布预检承担。不在本机运行会改变 Homebrew 状态的命令（含 `make check-macos-distribution`、`scripts/test-macos-distribution.sh`、`scripts/test-cask-real-brew.sh`），这些只在 CI 运行。测试不读写真实 `~/.agentdeck` 或真实 App Group；只停止本任务自己启动的进程，不按名称结束进程。系统辅助功能与 Tab 导航不列入验收。

### 1. `rules-and-contract-change`

G0（可先准备提案，生效须经主控与产品负责人授权并通过评审）。按需求「需要变更的现行规则与契约」C1–C6，修改 `.agent-instructions/project-rules.md`（Allowed connectivity）、`docs/specs/cli-design.md`（Desktop Snapshot Contract、Desktop Application Boundary、Superseded 与 Standing principles、Release and Distribution、Cask 与 `postflight` 所有权说明，并在变更表追加一行）与 `docs/specs/cli-manual.md`（第 1513–1518 行及设置说明，保留第三方客户端配额联网说明）。C7 由主控按批准版本同步到版本契约，不在本任务擅改版本契约。L0：`python3 scripts/check-docs.py`（须 Python 3.10+）、`make check-whitespace`、`git diff --check`。

### 2. `sparkle-integration`

G1。范围：`apps/macos/AgentDeck.xcodeproj/project.pbxproj`、新增 `Package.resolved`（Sparkle 精确 2.11.0）、新增 `apps/macos/AgentDeckApp/AppUpdater.swift`、`AgentDeckApp.swift`（创建与持有）、`apps/macos/AgentDeckApp/Info.plist`（`SUEnableSystemProfiling = NO`，不预设四个自动更新键）、`Contents/Resources/ThirdPartyNotices.txt` 的资源接入，以及新增 `apps/macos/AgentDeckAppTests/AppUpdaterTests.swift`（并在 `project.pbxproj` 注册）。`AppUpdater` 以 `UpdaterControlling` 与工厂协议隔离 `SPUUpdater`，区分普通测试/本地构建与真实发布构建：缺 `SUFeedURL` 或 `SUPublicEDKey` 时不创建控制器。L3（新依赖、联网行为）：`t6_xctest AgentDeckAppTests/AppUpdaterTests`，断言：Debug 构建、本地 Release（无键）与普通测试环境 `isAvailable == false` 且零控制器创建；单缺任一键不创建；两键齐全的测试 bundle 仅经替身工厂创建控制器（不触发真实网络）；`Info.plist` 中 `SUEnableSystemProfiling == false` 且四个自动更新键未预设。再执行一次 `AGENTDECK_APP_CONFIGURATION=Debug bash scripts/build-macos-app.sh`，确认 `Sparkle.framework` 已嵌入。

### 3. `update-menu-entry`

G1，依赖 2（承接 `project.pbxproj` 与文案文件）。范围：`MenuBarItemController.swift`（`presentMenu`）、`AppUpdater.swift`（`SPUStandardUserDriverDelegate` 的 gentle reminder 回调与 `hasPendingUpdate`）、`Localizable.xcstrings`、`DesktopCopy.swift`、`AgentDeckAppTests/DesktopCopyTests.swift`、新增 `apps/macos/AgentDeckAppTests/UpdateMenuTests.swift`，以及 `apps/macos/AgentDeck.xcodeproj/project.pbxproj`（注册 `UpdateMenuTests.swift` 到 `PBXFileReference`、`PBXBuildFile`、测试分组与 `AgentDeckAppTests` Sources）。本任务将 `DesktopCopyTests.swift:261–279` 的 `testNoStringOffersAnUpdateCheck()` 改为仅允许获批的 T6 应用更新键包含更新词条，其余所有键仍禁止。文案与位置按[桌面界面](ux/desktop-update.md#菜单栏右键菜单)。L2：`t6_xctest AgentDeckAppTests/UpdateMenuTests AgentDeckAppTests/DesktopCopyTests`，覆盖：项的位置；不可用时不出现；`canCheckForUpdates` 为假时禁用、`available` 态下可点击；`immediateFocus` 为真、为假时的处理；看到更新与会话结束后复原；点击调用替身的 `checkForUpdates`。

### 4. `update-settings-group`

G1，依赖 3（承接 `project.pbxproj` 与文案文件）。范围：`SettingsWindowView.swift`、`Localizable.xcstrings`、`DesktopCopy.swift`、`AgentDeckAppTests/DesktopCopyTests.swift`（在任务 3 的白名单下纳入设置组键）、新增 `apps/macos/AgentDeckAppTests/UpdateSettingsTests.swift`，以及 `apps/macos/AgentDeck.xcodeproj/project.pbxproj`（注册 `UpdateSettingsTests.swift`）。按[桌面界面](ux/desktop-update.md#设置通用页应用更新)与[架构 · 设置组](architecture.md#设置组)绑定 `SPUUpdater` 属性，不新增 AgentDeck 偏好键。L2：`t6_xctest AgentDeckAppTests/UpdateSettingsTests AgentDeckAppTests/DesktopCopyTests`，覆盖：双向绑定；不写 AgentDeck 自定义偏好键；自动检查关闭时自动下载有效值显示为关且禁用、同时底层偏好保留，重新打开自动检查后自动下载恢复为开；上次检查为空或有值时的文案；`canCheckForUpdates` 为假时按钮禁用；不可用时整组不出现。

### 5. `release-packaging`

G1；合入生产公钥与可分发构建前须满足 M1a（测试脚本与隔离覆盖路径可先行开发）。范围：`scripts/package-macos-app.sh`（签名前写入 `SUFeedURL`、`SUPublicEDKey`；生产模式与测试模式按[架构 · 打包与签名](architecture.md#打包与签名)；Sparkle 嵌套代码由内而外签名）、新增 `packaging/sparkle/public-ed-key.txt`（经 M1a 确认的生产公钥）、新增无 Homebrew 依赖的独立打包测试 `scripts/test-package-macos-app.sh`，并由 `scripts/test-macos-distribution.sh` 复用其断言。L3（本机可安全运行，零 Homebrew 调用）：`bash scripts/test-package-macos-app.sh`，在临时目录用替身 codesign、替身公证工具和 ad-hoc 身份断言：生产模式写入固定生产地址与生产公钥，出现任一测试变量即拒绝；测试模式只在测试公钥与回环地址成对提供时成功，单给其一、地址为生产地址或非回环主机、测试公钥等于生产公钥都拒绝；测试模式产物只在 `dist/sparkle-test/`；签名顺序为 helper → Sparkle 内部组件 → `Sparkle.framework` → Widget → App，且无 `--deep` 签名；缺公钥或公钥为空时失败。含 Homebrew 的 `scripts/test-macos-distribution.sh` 只在 CI 运行。

### 6. `appcast-publishing`

G1；分两个验证节点：
- **节点 A（本地生成与校验，可独立于任务 5）：**
  - 新增 `scripts/macos-build-number.sh`：按[架构 · 打包与签名](architecture.md#打包与签名)从标签推导构建号，越界即失败。
  - 新增 `scripts/render-appcast.sh`：显式传 `--embed-release-notes`，私钥经 `--ed-key-file -` 读 stdin；校验单个 item、`sparkle:version` 等于推导出的构建号、`shortVersionString`、`minimumSystemVersion`、内嵌 Markdown 正文、零 `<sparkle:releaseNotesLink>`、精确的 `<enclosure url>`、`length` 等于实际字节数、`edSignature` 非空。
  - 新增 `packaging/sparkle/sparkle-tools.sha256`（Sparkle 2.11.0 发布包摘要）与 `scripts/test-render-appcast.sh`。
  - L3：`bash scripts/test-render-appcast.sh`，覆盖三组：
    - 构建号推导：`v0.11.0-rc.1`、`v0.11.0`、`v0.11.2`、`v0.12.0-rc.1` 的取值与严格递增；同一标签重复计算结果相同；`Y`、`Z` 大于 99 或 `N` 超出 1–98 时失败。
    - appcast 生成：用临时测试密钥与合成 ZIP 验证成功输出的全部字段。
    - 拒绝路径：缺少 `--embed-release-notes` 产生外链；ZIP 内公钥与私钥不匹配；版本、构建号、最低系统或字节数不符；密钥缺失。
- **节点 B（工作流接入，依赖任务 5）：**
  - 修改 `.github/workflows/release.yml` 的 `release` 作业：用 `macos-build-number.sh "$GITHUB_REF_NAME"` 产出 `macos_build_number`，仍要求同 SHA 预检成功，但不再从证据清单读构建号。`gh release create` 前用 `gh api --paginate` 取全部 release，只与已发布的正式版（排除 draft、prerelease）按语义版本比较，显式传 `--latest=true|false`（并发竞态的影响与人工纠正见[架构 · 发布侧](architecture.md#发布侧)）。
  - 修改 `release.yml` 的 `desktop` 作业：
    - 稳定版与 RC 上传前读回成品 App 与 ZIP 内 App 的 `SUFeedURL`、`SUPublicEDKey`，须等于生产值且未启用测试模式。
    - 每个正式版标签都生成 appcast；上传不用 `--clobber`。一件桌面资产都没有时首次上传，先传 DMG、ZIP 与桌面校验和，最后传 `appcast.xml`。
    - 同标签重跑按[架构 · CI 接入](architecture.md#发布侧)：资产齐全时核对（含 `sign_update --verify`）后复用，不一致即停；其余情况一律停止并列出已有与缺失的资产，由维护者删除该 release 的全部桌面资产后重跑。
    - secret 只经 stdin。
  - 修改 `.github/workflows/release-preflight.yml`：`evidence` 作业传给 `scripts/release-preflight-manifest.rb create` 的构建号由 `GITHUB_RUN_NUMBER` 改为 `macos-build-number.sh "v$app_version"`（清单字段与格式不变）；`desktop` 作业的候选构建号同样改用它。打包前在临时钥匙串生成一次性测试密钥对，按任务 5 的测试模式在签名前成对注入配套测试公钥与不可达的回环地址，产物留在 `dist/sparkle-test/`、不上传，再对候选 ZIP 演练 `render-appcast.sh` 并核对字段与签名。
  - 同步修改 `scripts/check-release-workflow.rb`、`scripts/check-release-preflight-workflows.rb`（含 `evidence` 作业参数中不再期望 `GITHUB_RUN_NUMBER`、桌面候选的 `APP_BUILD_NUMBER`）、`scripts/test-release-preflight.sh` 与 `scripts/test-release-distribution.sh`。
  - 证据清单格式与仅验 CLI 归档的 `scripts/verify-release-artifacts.sh` 不变。
  - L3：
    - `ruby scripts/check-release-workflow.rb .github/workflows/release.yml`
    - `ruby scripts/check-release-preflight-workflows.rb .github/workflows/release-preflight.yml .github/workflows/release.yml`
    - `bash scripts/test-release-preflight.sh`
    - `bash scripts/test-release-distribution.sh`，覆盖：构建号来自标签而非预检序号；latest 判定只看已发布正式版且分页取全（夹具：更高标签已推送但无 release 时本次仍传 `true`；旧线补丁传 `false`）；RC 不生成 appcast；上传前生产值核对对稳定版与 RC 都存在；上传顺序；上传不用 `--clobber`；资产齐全且相符时复用，部分上传或不相符时停止并列出资产；预检清单的 `macos_build_number` 等于推导值；secret 不出现在命令行。
  - 真实发布的 L4 属于发布预检与发布流水线。

### 7. `cask-auto-updates`

G1。范围：`packaging/homebrew/agentdeck-app.rb.tmpl` 加入 `auto_updates true`，并同步渲染与 real-brew 夹具的期望（`scripts/test-macos-distribution.sh`、`scripts/cask_real_brew_fixture.py`、`scripts/test-cask-real-brew-fixture.py`）。`scripts/test-cask-real-brew.sh` 的内联渲染保持原样。L3（本机无 Homebrew 调用）：用临时目录和四参数调用分别渲染稳定版与 RC Cask，并运行夹具单测：

```bash
t7_tmp=$(mktemp -d /private/tmp/agentdeck-t7-cask.XXXXXX)
trap 'rm -rf -- "$t7_tmp"' EXIT
sha=$(printf '%064d' 0)
printf '%s  AgentDeck_v0.11.0_universal.dmg\n' "$sha" > "$t7_tmp/stable.sha256"
printf '%s  AgentDeck_v0.11.0-rc.1_universal.dmg\n' "$sha" > "$t7_tmp/rc.sha256"
bash scripts/render-homebrew-cask.sh packaging/homebrew/agentdeck-app.rb.tmpl v0.11.0 "$t7_tmp/stable.sha256" "$t7_tmp/agentdeck-app.rb"
bash scripts/render-homebrew-cask.sh packaging/homebrew/agentdeck-app.rb.tmpl v0.11.0-rc.1 "$t7_tmp/rc.sha256" "$t7_tmp/agentdeck-app-rc.rb"
grep -Fx '  auto_updates true' "$t7_tmp/agentdeck-app.rb"
grep -Fx '  auto_updates true' "$t7_tmp/agentdeck-app-rc.rb"
python3 -B scripts/test-cask-real-brew-fixture.py
```

现有 real-brew 回归（CI 的 `cask-real-brew.yml`）照旧，用途不变，不在本机运行。按范围决定，Sparkle 更新后再执行 `brew upgrade` 的行为交由 Homebrew 对 `auto_updates true` 的处理，本版不为它建联合验收（[需求 · Homebrew Cask 并存](requirements.md#agentdeck-特有的部分)）。

### 8. `update-acceptance`

G1，依赖 2–7；替换路径装配集成与联合验收须先满足 GT4-contract，A7 联合实测须另满足 GT4-impl。范围：新增 `scripts/test-sparkle-update-acceptance.sh` 及验收记录模板。
- **直装替换与隐私验收（`bash scripts/test-sparkle-update-acceptance.sh --work-dir <tmp> --sign-identity <dev-id>`，由维护者在独立测试 macOS 账号中运行，不触碰 Homebrew）：** 调用任务 5（开启 `AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1`）产出 `0.11.0`、`0.11.2` 两个 Developer ID 签名候选（构建号按标签推导），不公证，凭据按[架构 · 凭据边界](architecture.md#发布侧)，签名前注入同一测试公钥与脚本托管的回环 `SUFeedURL`，用任务 6 的 `render-appcast.sh` 生成验收 feed（自动起停回环服务）。若 Sparkle 或 ATS（如 macOS 14+ `NSAllowsLocalNetworking`）拒绝该回环 feed，停止并回到设计，不自行变通。按经批准生效的 C7（A10）逐项核对：
  1. **隐私与默认值：** 按[架构 · 真实替换](architecture.md#测试与验收方法)双重取证：回环服务记录全部 HTTP 请求，并以进程为单位记录 App 及其子进程的出站连接，出现任何非回环目标即失败。零请求结论均在删除 `SULastCheckTime` 的到期条件下得出，并先在相同条件下开启自动检查做正向对照、确实观察到请求。依次核对：干净偏好下首启零请求；第二次启动询问前零请求；拒绝询问后零自动请求；同意后在设置中再次关闭仍零自动请求，切换后重启、只统计重启后的新请求。首启询问尚未弹出时与拒绝后各点一次「检查更新…」，各只产生一次 appcast 请求，自动检查开关不变，之后仍零自动请求；首启点过的，第二次启动照常询问；询问窗口已显示时点击只把它带到前台、零新增请求。手动触发与同意后的定时检查只请求验收 `appcast.xml` 与对应 ZIP，无外链发布说明请求，请求头与参数不含系统画像、用量、账号或状态数据。默认发现更新后不自动下载包。进程级取证若无法完整归因，停止并回到设计；
  2. **校验拒绝与标准流程：** 公钥不变而 ZIP 的 EdDSA 签名无效被拒绝、ZIP 签名有效但内部代码签名损坏被拒绝；跳过与稍后、断网、正常替换与重启、开启自动下载后的退出时安装（实测退出安装后首次重启前新扩展读旧快照与重启后时间线重载）、需要授权与用户取消；
  3. **可控安装失败与恢复：** 注入一次可控安装失败，验证旧版仍可用或按原渠道恢复，随后再次更新成功；
  4. **数据兼容：** 核心 schema 提升时旧版返回 `schema_ahead`，按手册备份路径恢复；不把安装成功等同于数据可降级。
- **A7 联合验收（GT4-impl，装配候选）：** 验证 Sparkle 发起退出走 H1 统一排空路径、宿主完全退出后才替换，以及替换窗口内 CLI 行为符合 GT4-contract 确认的边界。

L3，并按批准生效的 A10 与 A7 逐项登记结果。区分真实替换与替身覆盖，未执行项如实标注。

### 定向 XCTest

先运行一次 Debug 构建，生成复制阶段所需的仓库本地 helper；之后按各任务的选择器定向运行，派生数据与宿主根均为本轮的隔离目录。

```bash
AGENTDECK_APP_CONFIGURATION=Debug bash scripts/build-macos-app.sh

t6_xctest() (
  set -e
  t6_test_root=$(mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXX)
  trap 'rm -rf -- "$t6_test_root"' EXIT
  mkdir -m 700 "$t6_test_root/home"
  t6_selectors=()
  for t6_target in "$@"; do
    t6_selectors+=("-only-testing:$t6_target")
  done
  env -u AGENTDECK_ALLOW_DEBUG_REAL_STATE \
    TEST_RUNNER_AGENTDECK_TEST_HOME="$t6_test_root/home" \
    xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck \
      -configuration Debug -destination 'platform=macOS' \
      -derivedDataPath "$t6_test_root/DerivedData" -parallel-testing-enabled NO \
      CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= \
      -resultBundlePath "$t6_test_root/results.xcresult" "${t6_selectors[@]}" test
  xcrun xcresulttool get test-results tests --path "$t6_test_root/results.xcresult"
)
```

各选择器在 xcresult 中都须有实际执行且通过的用例；跳过或零条执行不计为证据。
