---
status: active
created: 2026-12-19
updated: 2026-12-23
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
| GT4-contract | T4 修订稿（H1 统一排空适用于 Sparkle 发起的退出，撤销 H3、H9 与结果管道，H4 采用 `brew upgrade --cask` 的窗口行为）通过评审，并与版本契约一致 | 替换路径装配集成与任务 8 联合验收（不阻塞专题内独立开发、单测与单专题在 CI 上的 Sparkle 预演） |
| GT4-impl | GT4-contract，且 T4 的 H1 统一退出路径已在装配候选中实现 | 任务 8 中的 A7 联合实测（在 CI 上执行） |
| G2 | 2026-12-23 的验收方式修订通过评审，契约 A10、A7 的对应措辞已同步 | 任务 8 开始开发 |
| M2 | 仓库所有者建好 `update-acceptance` environment，部署分支只留 `main`，设好其余保护规则并存入两个 secret（[架构 · 验收证书的 environment](architecture.md#验收证书的-environment)） | 任务 8 的首次真实运行（不阻塞开发、本机检查与演练） |
| M3 | 只含 `sparkle-update-acceptance.yml` 的 PR 通过评审并合入 `main`；合并授权与契约 `assemble` 任务中的拆分登记由主控处理 | 任务 8 的演练与首次真实运行（不阻塞开发与本机检查） |

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `rules-and-contract-change` | [x] | [x] |
| 2. `sparkle-integration` | [x] | [x] |
| 3. `update-menu-entry` | [x] | [x] |
| 4. `update-settings-group` | [x] | [x] |
| 5. `release-packaging` | [x] | [x] |
| 6. `appcast-publishing` | [x] | [x] |
| 7. `cask-auto-updates` | [x] | [x] |
| 8. `update-acceptance` | [ ] | [ ] |

## 顺序与文件交接

所有命令从仓库根目录运行。共享文件（`apps/macos/AgentDeck.xcodeproj/project.pbxproj`、`Localizable.xcstrings`、`DesktopCopy.swift`、`DesktopCopyTests.swift`）按 **2 → 3 → 4** 串行写入，避免并行冲突；任务 5 需在 M1a 就绪后提交生产公钥并交付隔离测试输入接口；任务 6 的本地工具与脚本测试（节点 A）可与任务 2–5 并行，工作流接入（节点 B）依赖任务 5；任务 7 独立可并行；任务 8 依赖 2–7，其装配集成与 A7 联合实测另受 GT4-contract / GT4-impl 约束。

修复与复评只跑本任务的定向命令。最终候选评审 PASS 后，按需手动触发 `ci.yml`（`workflow_dispatch`），取得本机无法取得的全量 macOS 检查证据（`make test-macos-app`、`make check-macos-distribution`）。已打开的 PR 若已在同一提交上运行同一套件并通过，可复用该结果。发布检查由发布预检承担。不在本机运行会改变 Homebrew 状态的命令（含 `make check-macos-distribution`、`scripts/test-macos-distribution.sh`、`scripts/test-cask-real-brew.sh`），这些只在 CI 运行。任务 8 的真实替换验收同样只在 GitHub 托管的 macOS runner 上运行。测试不读写真实 `~/.agentdeck` 或真实 App Group；只停止本任务自己启动的进程，不按名称结束进程。系统辅助功能与 Tab 导航不列入验收。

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

G1、G2，依赖 2–7。A7 场景另须满足 GT4-contract 与 GT4-impl；演练须满足 M3，首次真实运行须满足 M2 与 M3。真实替换只在 GitHub 托管的 macOS runner 上执行，维护者本机永远不执行。方法与依据见[架构 · 测试与验收方法](architecture.md#测试与验收方法)。

**范围：**

- 新增 `.github/workflows/sparkle-update-acceptance.yml`。
  - 触发：只有 `workflow_dispatch`，输入为 `mode`（`rehearsal` 默认、`acceptance`）、`target_sha`（仅 `acceptance` 必填）与可选的场景名。不设 PR 或标签触发。
  - 先行合入：该文件用单独的 PR 先合入 `main`（M3），脚本与测试留在候选里。
  - `rehearsal`：可从任意分支触发，检出该次运行的提交，用 ad-hoc 签名演练，不声明 environment，不引用任何 secret，不做真实替换。只为 Widget 诊断执行复制包的重载命令。
  - `acceptance`：只能从 `main` 触发，分两个作业。身份作业在 Linux runner 上核对运行引用、工作流引用与候选提交，拒绝不能从本仓库分支到达的提交，并把核对项写入运行页面。验收作业依赖它，用一个 `macos-26` runner，声明 `environment: update-acceptance`；检出 `target_sha` 后先断言 `git rev-parse HEAD` 与它相等，再读取证书。具体断言见[架构 · 验收证书的 environment](architecture.md#验收证书的-environment)。
  - 运行名称写明 `mode` 与完整候选提交。所有作业的权限只有 `contents: read`。
  - secret：只引用 `UPDATE_ACCEPTANCE_CERTIFICATE` 与 `UPDATE_ACCEPTANCE_CERTIFICATE_PASSWORD`，且只在验收作业导入证书的步骤以 `env` 注入；任一为空即失败。导入后立即删除 `.p12`。`build` 结束就删除证书钥匙串，再执行 `run`；结束时用 `always()` 再清理一次钥匙串与 `.p12`。
  - 超时：`timeout-minutes` 先设 120；这是没有实测依据的上限，首跑后按实测收紧。
  - 并发：同一时间只运行一次验收，不取消正在运行的那次。
- 新增 `scripts/test-sparkle-update-acceptance.sh`。验收分 `build` 与 `run` 两步，让证书在运行场景前就能删除；演练用单独的一步。
  - `build --work-dir <tmp> --sign-identity <dev-id>`：在临时钥匙串生成一次性测试密钥对，用法与预检相同；以 Developer ID 签出两个候选（不公证），再造反例 ZIP。工作流从证书钥匙串取唯一的 Developer ID Application 身份传入，不是恰好一个就失败。
  - `run --work-dir <tmp> [--scenario <name>]`：起停回环服务与进程级记录，依次运行各场景并写出结果摘要。
  - `rehearse --work-dir <tmp>`：以 ad-hoc 签名产出两个候选与反例 ZIP，检查 appcast、回环服务、`pktap` 对照和两个授权项的改写、读回与恢复，并编译 UI 测试。另独立记录普通用户发起系统域任务与零 Widget 实例的重载日志。Widget 探测须在 `chronod` 发现本次登记后才发重载请求。阳性要求本扩展和本次 AgentDeck PID 的 `externalRequest … WidgetCenterServer` 处理记录。仅有具体 kind 的请求到达记录须人工判读。仅有 `Ignoring` 或登记副作用时为阴性，缺少发现或探测步骤未完成时为未完成。详见[架构 · 判读顺序](architecture.md#运行位置)。探测均不计入验收结果。
  - `restore-rehearsal --work-dir <tmp>`：作业在中断后重试注销并移除探测复制包和系统域任务。两个授权项仍由独立的恢复步骤读回验证。只上传证据目录，保留 30 天。
  - 这些命令共用托管 runner 限制：不在 GitHub 托管 runner 上（`GITHUB_ACTIONS` 不为 `true` 或 `RUNNER_ENVIRONMENT` 不为 `github-hosted`）时，在构建、写文件或启动任何进程之前就拒绝并退出非零。没有绕过开关。
- 新增 UI 测试目标 `AgentDeckUpdateAcceptanceTests`（目录同名）与单独的 scheme，并注册到 `project.pbxproj`。它不加入 `AgentDeck` scheme，`make test-macos-app` 不会运行它。测试自身也核对上述两个环境变量（由脚本以 `TEST_RUNNER_` 前缀传入），缺失即失败。
- 新增 Widget 旧快照测试：在 `apps/macos/AgentDeckWidgetTests/WidgetTestFixtures.swift` 加入由 `v0.10.0` 的快照编码代码对合成数据产出的固定夹具，在 `WidgetTimelineTests.swift` 断言新版读取后数值与显示状态正确。`scripts/package-macos-app.sh` 不改。
- 新增 `scripts/check-sparkle-update-acceptance.sh`：只做静态与拒绝路径检查，可在本机安全运行。

**场景（按批准生效的 A10 与 A7 逐项核对）：**

候选为 `0.11.0` 与 `0.11.2`，feed 用任务 6 的 `render-appcast.sh` 生成，地址为 `http://localhost:<port>/`。反例 feed 由脚本从合格 appcast 改写签名与长度得到。每个场景从干净偏好和重新安装的旧版开始。

1. **`privacy`，隐私与默认值。** 双重取证：回环服务记录全部 HTTP 请求，进程级记录覆盖 App 及其子进程，出现任何非回环目标即失败。零请求结论均在删除 `SULastCheckTime` 的到期条件下得出，并先在相同条件下开启自动检查做正向对照、确实观察到请求。
   - 依次核对：干净偏好下首启零请求；第二次启动询问前零请求；拒绝询问后零自动请求；同意后在设置中再次关闭仍零自动请求，切换后重启、只统计重启后的新请求。
   - 首启询问尚未弹出时与拒绝后各点一次「检查更新…」，各只产生一次 appcast 请求，自动检查开关不变，之后仍零自动请求；首启点过的，第二次启动照常询问；询问窗口已显示时点击只把它带到前台、零新增请求。
   - 手动触发与同意后的定时检查只请求验收 `appcast.xml` 与对应 ZIP，无外链发布说明请求，请求头与参数不含系统画像、用量、账号或状态数据。默认发现更新后不自动下载包。
2. **`flow`，标准流程。** 跳过与稍后；更新服务不可达；正常替换与重启；开启自动下载后的退出时安装。保存替换前、替换后首次启动前与首次启动后三份登记查询原文。首次启动前查询须成功、可解析并保存退出码、原文和 stderr，发现其它路径仍判失败。查询成功且无登记时予以放行，用户已于 2026-12-24 批准，发版说明须写明更新后需要打开一次 App。正常重启及退出安装后首次启动均须核对新版扩展已在安装路径唯一注册，并核对磁盘上的新版扩展。继续收集新版进程与 `chronod` 的 Widget 刷新日志，作为「诊断，不参与判定」写入产物。后台发现更新时菜单项变为「有可用更新…」，看到更新窗口后复原。保存菜单、设置组与 Sparkle 窗口的截图，供原生外观核对。
3. **`reject`，校验拒绝。** 公钥与签名身份都不变而 ZIP 的 EdDSA 签名无效时拒绝；ZIP 签名有效但内部代码签名损坏时拒绝。两种情况下旧版的版本号与代码签名都不变。
4. **`failure`，可控安装失败与恢复。** 注入一次可控安装失败，验证旧版仍可用，随后再次更新成功。
5. **`authorization`，需要授权。** App 归属改为 root 后，依次验证两条路径：
   - 不允许弹框时不安装，旧版不变。这一步在改写授权策略之前做。
   - 预先放行 `com.kitdine.agentdeck.sparkle2-auth` 与 `com.apple.ServiceManagement.daemons.modify` 两项后完成替换。只有系统域安装实际完成并替换为 `0.11.2` 才算通过；自定义授权项检查成功不算。判据与失败分类见[架构 · 验收环境与取证](architecture.md#验收环境与取证)。场景结束后恢复两项的原定义。
6. **`schema`，数据兼容。** 在一次性状态目录中先用旧版创建备份，再把核心 schema 版本改为高于旧版支持的值，旧版返回 `schema_ahead`；按手册备份路径恢复到空目录后旧版可读。这是模拟提升，记录中须写明；不把安装成功等同于数据可降级。
7. **`a7`，联合验收（GT4-impl，装配候选）。** Sparkle 发起的退出走 H1 统一排空路径，宿主完全退出后 bundle 才更换，且无残留子进程。替换期间循环调用 CLI，每次结果都在 GT4-contract 确认的范围内，不出现两个写入所有者。先检查 GT4-impl，未成立时因缺少候选实现记为未执行。仅在联合前提成立后才检查验收脚本是否还有未完成部分。

任一「有条件」的步骤在首跑中被证明做不到，就停止该场景并记为未通过，回到设计，由主控请产品负责人决定；不自行变通、降级，也不以替身结果代替。

所有抓包场景共用归属判据。真实运行和演练先以普通前台 URLSession 验证系统 DNS 的 eproc 标注。对照须取得至少一条匹配的解析器出站查询，且所有匹配查询均指向助手 PID。候选 build 和 rehearsal 与本机总入口共用后台 URLSession 检查。系统发送路径须匹配允许的完整可执行文件名和系统位置。对路径经核实、方向明确且 eproc 缺失或指向发送者自身的报文，归为系统自身流量，非 Apple 目标须人工判读。其中没有标出发起者的按系统自身处理，由用户于 2026-12-24 批准；指向发送者自身的按同样方式处理，是主控裁定。App 或子进程的非回环出站、无法辨认的发起者或无法核实的发送路径仍判失败。两种运行的对照均不静置，结束前共用约 2 秒的抓包收尾等待。演练随后另行抓包，看到已归类的 nsurlsessiond 出站报文即收尾，静置上限 300 秒。到时未观察到只作诊断，出现归属未决则失败。演练保存路径样本、脱敏原始行，以及各代理按 eproc 形态与归类结果统计的报文数。

**证据：**

- 作业把结果摘要写入运行页面，并作为 artifact 保留 30 天，仅用于誊录。
- 正式结论写入 `reviews/update-acceptance.md`，不依赖运行页面或 artifact 也能读懂。至少写明：
  - 运行身份：事件类型；运行编号、次数与日期；运行引用与提交（`github.ref`、`github.sha`）；工作流路径与引用、工作流提交（`github.workflow_ref`、`github.workflow_sha`）；
  - 候选身份：输入的 `target_sha`；检出后 `git rev-parse HEAD` 的完整提交；所在分支；关联的 PR 编号，没有写「无」；
  - 批准：environment 批准人与批准时间，以及批准前核对的结论；
  - 环境与候选：runner 的 macOS、镜像与 Xcode 版本；Sparkle 版本；两个候选的版本、构建号、ZIP 的 SHA-256 与签名身份的 Team ID；
  - 结果：每个场景的输入、操作、实测值（请求数、观察时长、出站目标、替换前后版本、退出状态）与结论；`authorization` 场景另写各阶段结果与失败分类；四处未实测的部分及其替代依据；未执行项及原因。
- 截图只写核对结论；确有必要保留的原图按[持久引用规则](../../../.agent-instructions/evidence.md#durable-artifact-references)存入 Git。
- 作业未分到 runner 而被取消（没有执行任何步骤）记为未执行，重新触发即可，不算失败，也不算通过。

**验证：** L3。

- 本机可安全运行，不做真实替换：`t6_xctest AgentDeckWidgetTests/WidgetTimelineTests` 与 `bash scripts/check-sparkle-update-acceptance.sh`。后者断言：本机环境下验收脚本拒绝且不留文件；工作流只有 `workflow_dispatch` 触发；只有验收作业声明 `update-acceptance` environment，且限定 `mode` 为 `acceptance` 并依赖身份作业；身份作业含全部断言；只有导入证书的步骤引用那两个 secret，导入后删除 `.p12`，检出后的提交断言排在它之前；没有引用 `MACOS_*` 与 `SPARKLE_ED_PRIVATE_KEY`；没有上传 App 或 ZIP；超时符合约定；UI 测试目标不在 `AgentDeck` scheme 中，并能通过 `xcodebuild build-for-testing`（只编译，不运行）。
- 演练：M3 之后从候选所在分支以 `rehearsal` 触发，通过后再申请真实运行。
- 真实验收：从 `main` 以 `acceptance` 触发，`target_sha` 为装配候选的精确提交，经仓库所有者批准后运行。区分真实替换与替身覆盖，未执行项如实标注。

#### 以替代方式覆盖的验收项

以下做法由产品负责人于 2026-12-23 决定，N4 由主控于同日裁定。替代检查按场景执行并登记结果；「未实测」一栏须原样写入验收记录，不得写成已验证。

2026-12-24，用户决定「小组件项移出本次验收」，范围为更新后刷新。演练 [51570961272](https://github.com/kitdine/agent-deck/actions/runs/51570961272) 中，ad-hoc 副本等待扩展发现后发出了请求，未取得处理证据。零实例 runner 上正式签名构建的刷新行为仍未知。保留扩展注册检查和旧快照自动测试。v0.11.0 发版说明须写明「更新后的小组件刷新未在自动验收中验证」。

| 编号 | 原要求 | 已定做法 | 未实测的部分 |
| --- | --- | --- | --- |
| N1 | 用 Developer ID 签名的候选做真实替换 | 按原要求执行，证书经只接受 `main` 的 environment 提供 | 无；候选未公证，公证由发布工作流核对 |
| N2 | 退出安装后、首次重启前新扩展读取旧快照；重启后 Widget 显示已刷新 | 自动测试覆盖新版读取旧快照；`flow` 核对扩展注册与新版扩展，刷新日志仅作诊断 | 更新后 Widget 刷新未在自动验收中验证。退出时安装后到再次打开 App 之前可能暂时没有新版扩展登记，未验证旧组件是否照常显示 |
| N3 | 需要授权与用户取消 | `authorization` 场景核对「不允许弹框时不安装」和「已授权后能替换」，后者须实际完成系统域安装并替换为新版；用户取消以 Sparkle 源码为依据：返回「已取消」，不提交安装任务 | 系统授权弹框的显示、输入密码与点取消 |
| N4 | 断网时的更新行为 | `flow` 场景以回环更新服务不可达代替。Sparkle 2.11.0 没有针对整机断网的单独处理，两者都是请求失败，属等价替换 | 整机断网 |
| N5 | 替换瞬间路径缺失时的 CLI 行为（A7） | T4 的交接模拟（`scripts/test-resident.sh handoff`）覆盖原子交换与非原子移包；`a7` 场景在真实替换期间反复调用 CLI | 真实更新中命中路径缺失窗口 |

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
