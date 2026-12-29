---
status: active
created: 2026-12-19
updated: 2026-12-23
---

# 自动更新 — 需求

## 来源与范围

v0.11.0 版本契约成员 T6（Beads `ad-auto-update`），契约范围为检查、下载、校验、安装替换和失败恢复，并明确安装渠道与更新的关系；验收对应 A7（升级交接）与 A10。用户 2026-12-19 选择检查、下载、替换三层全做，该决定仍有效。2026-12-20 产品负责人否决了上一稿自创的替换资格规则（「不要自己发明好吗 业界怎么做的呢」），随后决定**引入 Sparkle**：检查、下载、校验、替换、重启与更新窗口采用 Sparkle 2 的标准行为，AgentDeck 只做发布侧与菜单栏入口。此前围绕自创规则作出的决定（`direct_app` 登记、归属不明、外接卷、原地更新条件、多账号收窄、D1–D12 中与之相关者）均被取代。2026-12-23 产品负责人决定：真实替换验收只在 GitHub 托管的 macOS runner 上执行，不在维护者本机执行；验收候选用 Developer ID 签名；runner 上测不到的部分按 [tasks.md · 以替代方式覆盖的验收项](tasks.md#以替代方式覆盖的验收项)处理。用户原话以主控在 Beads 的记录为准。

基线 `24b081e1`：桌面应用不发起任何更新请求（[Desktop Snapshot Contract](../../specs/cli-design.md#desktop-snapshot-contract)），稳定版与 RC 均发布已签名、公证并 staple 的 universal ZIP/DMG（`scripts/package-macos-app.sh`、`.github/workflows/release.yml`），Cask 由 tap 分发。

## 目标

- 官方发布的 AgentDeck.app 能发现、下载、校验并原地安装新的正式版，然后重启到新版。
- 用户在菜单栏应用里能找到更新入口与设置，后台发现的更新不会因为应用没有 Dock 图标而无处可寻。
- 发布流程为每个正式版签名更新包 ZIP，并生成和托管引用该包的 appcast；签名密钥不进仓库。
- Homebrew Cask 安装与应用内更新并存，现有安装回执、所有权与 helper 链接在原地替换后仍然成立。
- 联网、下载与替换所需的项目规则和产品契约变更先经授权与评审再生效。

## 非目标

不做增量更新、多渠道（beta 频道）、强制更新、自研回退或数据降级、App 对自身安装来源（Homebrew 或手动）的识别、CLI 自更新或 CLI 更新命令、Widget 内的更新入口、系统信息上报、常驻更新服务。独立 Formula CLI 与源码安装（`make`、`make install-macos-app`）的升级方式不变。

## 业界做法：直接采用 Sparkle 标准行为

以下各项采用 Sparkle 2.11.0 的标准行为，本专题不另定细节、不在外面再包资格判定或状态机。依据见 [Sparkle 文档](https://sparkle-project.org/documentation/) 与业界调研（主控状态目录 `v0.11.0/auto-update/industry-practice.md`，2026-12-20，§1–§5）。

| 环节 | 采用的标准行为 |
| --- | --- |
| 检查 | `SPUStandardUpdaterController` 定时与手动检查，读取 `SUFeedURL` 的 RSS appcast，按 `sparkle:version` 与当前 `CFBundleVersion`、最低系统版本筛选；默认间隔 24 小时 |
| 首次许可 | 不预设 `SUEnableAutomaticChecks`：自动检查初始关闭，第二次启动时用 Sparkle 标准窗口询问；之后在设置中可随时改 |
| 发现新版 | 标准更新窗口：发布说明、「安装更新」「跳过此版本」「稍后提醒」 |
| 下载与校验 | 下载完整 ZIP，按 Sparkle 普通整包路径的标准校验（[`SUUpdateValidator.m` 271–374 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUUpdateValidator.m#L271-L374)）。不启用 `SURequireSignedFeed`，即只签更新包 ZIP，不签 appcast XML。先拒绝移除公钥或移除代码签名的更新。然后用**已安装 App 的公钥**验证 ZIP 的 EdDSA 签名，并检查新 App 的代码签名是否有效且与已安装 App 的签名身份一致。两项至少通过一项才安装，这样任一信任链有效时都可轮换另一条。另有两条附加拒绝：旧公钥验不过、而新版自带公钥时，ZIP 必须能用新公钥验过，否则拒绝；ZIP 用旧公钥验过、但新 App 的代码签名本身已损坏时，也拒绝 |
| 自动下载安装 | 默认关闭，用户可在标准窗口或设置中开启；开启后在退出时安装 |
| 替换与权限 | 独立安装器等待应用退出后原位替换整个 `.app`（符合条件时先试原子交换，失败则退回移开旧包、移入新版的非原子分支）；当前用户写不了时走 macOS 管理员授权；只读卷（含只读发布 DMG）与 App Translocation 由 Sparkle 在检查入口拒绝并给出标准提示 |
| 重启 | 交互安装后重启新版；「退出时安装」不主动重启 |
| 失败 | 见[失败点与留下的状态](#失败点与留下的状态) |

## AgentDeck 特有的部分

只有下列各点是业界做法没有替 AgentDeck 回答的。

1. **菜单栏入口。** AgentDeck 是 `LSUIElement` 应用，标准更新窗口可能落在其他窗口后面。Sparkle 的 [gentle reminders](https://sparkle-project.org/documentation/gentle-reminders/) 要求后台应用自己提供可再找到的入口，但不规定放在哪里。按 Rectangle 的公开做法（调研 §5、§10）：在菜单栏图标的右键菜单加入「检查更新…」，后台发现更新且未在前台显示时该项改为「有可用更新…」，更新会话结束后复原。设置「通用」页增加「应用更新」组，按 Sparkle 的[设置页绑定](https://sparkle-project.org/documentation/preferences-ui/)提供两个开关和手动检查。不占用 T5 精简后的 popover 底栏。界面见 [桌面界面](ux/desktop-update.md)。
2. **只有官方发布构建带更新器。** 按项目运行规则与分发策略，仓库的 Debug、本地 Release（`make install-macos-app`）与普通自动化测试不联网、不分发，不得启动更新器（[项目运行规则](../../../.agent-instructions/project-rules.md#runtime-and-deployment-verification--运行与部署验证)）。因此 `SUFeedURL` 与 `SUPublicEDKey` 只在发布打包时写入；缺任一键时不创建更新器，菜单项与设置组都不出现。
3. **包内 helper、Widget 与 App Group。** Go helper、Widget 扩展随整包一起替换；签名须按嵌套代码由内而外完成，Sparkle 框架内的组件也要逐个签名（调研 §6）。App Group 容器不随换包变化，新 Widget 须能读取旧版发布的快照，这是现有快照协议已承担的兼容义务。新版启动后沿用现有的扩展注册与时间线重载。
4. **与 T4 常驻只读进程的交接。** Sparkle 只等待宿主进程退出，不管理宿主的子进程（调研 §6）。T4 修订稿已撤销为旧自研更新器设的 H3、H9 与跨进程结果管道，保留 H1 统一排空，并把替换窗口内的 CLI 行为（H4）定为与 `brew upgrade --cask` 相同。T6 只依赖 H1、H4、H6–H8 与 H10，不新增要求。该修订通过评审、与版本契约一致之前，不集成替换路径，细节见 [架构](architecture.md#与-t4-的进程交接)。
5. **Homebrew Cask 并存。** 按通行做法在 Cask 模板中声明 `auto_updates true`（调研 §4）。App 不识别自己由谁安装。原地替换后，回执记录的物理路径、`binary` 链接和卸载脚本都按路径指向同一 bundle，仍然成立。Sparkle 更新之后再执行 `brew upgrade` 的结果取决于 Homebrew 对 `auto_updates true` 的处理：按 Homebrew 的行为，它比较实际 bundle 版本，可比较版本下不回退（RC 分轨例外见[架构](architecture.md#安装回执所有权与-homebrew)）。这属于 Homebrew 的职责。产品负责人选定的范围是：Cask 侧只验证模板声明了 `auto_updates true`、保留现有 real-brew 回归，本版不单独验收这一组合。
6. **CLI。** CLI 不检查、不下载、不安装更新，也不新增 `update` 命令。指向 App 内 helper 的 `agentdeck` 链接随整包更新；独立 Formula 继续由 Homebrew 升级。上一稿的 `ux/cli-update.md`（含 `update status|check|snapshots|restore`）随自创方案一并撤回。
7. **发布侧。** 每个正式版在桌面产物签名、公证、staple 之后，用同版 Sparkle 工具对最终 ZIP 做 EdDSA 签名并生成一条内嵌 Markdown 发布说明的 appcast（不启用 `SURequireSignedFeed`，即不签署 XML 文件本身），作为该 release 的资产上传；客户端固定读取 `https://github.com/kitdine/agent-deck/releases/latest/download/appcast.xml`（调研 §7 的 release 资产做法）。旧线补丁同样生成本标签的资产，但发布时不设为 latest，因此生效的 feed 始终是最高正式版；旧线用户经 Sparkle 得到的是最新正式版，旧线补丁可经 DMG 或 Homebrew 手动安装。RC 不进 appcast：GitHub 的 latest 本来就不含预发布。构建号由标签的语义版本推导，RC 低于同号正式版，所以 RC 安装会收到同号或更高的正式版，而不会收到更低版本线的补丁（[架构](architecture.md#打包与签名)）。私钥只存在维护者钥匙串及其离线备份和 GitHub Actions secret 中。
8. **隐私与默认值。** 关闭系统信息上报（`SUEnableSystemProfiling` 为 `NO`）。appcast 与 ZIP 请求只含 Sparkle 的标准请求头（其中 User-Agent 含应用名与版本），不含 AgentDeck 的用量、账号或状态数据。未经用户许可不发生自动检查。
9. **数据兼容。** Sparkle 不迁移也不回退应用数据（调研 §6）。核心库 schema 继续只向前迁移；新版的迁移与旧版遇到新 schema 时的 `schema_ahead` 拒绝沿用现行契约，退回旧版沿用[使用手册的升级前备份与退回](../../specs/cli-manual.md#升级前备份与退回)。会提升核心 schema 的版本须在发布说明（appcast 内嵌）中写明，并指向该备份步骤。

## 失败点与留下的状态

均为 Sparkle 标准行为，本专题不加处理。

| 失败点 | 留下的状态 |
| --- | --- |
| 检查失败（断网、appcast 缺失或无效） | 安装不变。后台检查不打扰用户；手动检查显示 Sparkle 错误窗口；按间隔再试 |
| 下载中断或取消 | 安装不变；下载不会进入安装，下次检查可重新下载 |
| 签名校验失败 | 移除公钥或代码签名、两条信任链都不通过、旧公钥验不过且新公钥也与 ZIP 签名不符、ZIP 签名有效但新 App 代码签名损坏，这几种情况都不安装；安装不变；交互检查显示错误 |
| 需要授权而用户取消，或当前不允许交互 | 不安装；安装不变；之后再提示 |
| 应用未退出（排空中或被拒绝） | 安装器继续等待，应用退出后才替换；不强制结束进程 |
| 替换失败 | 原子交换失败后会转入非原子分支（先移开旧包再移入新版，移入失败时尝试移回旧包）。若移回也失败，旧包可能已不在原位，须按原渠道（DMG 或 `brew reinstall --cask`）重新安装；此时新版尚未运行，状态库未被迁移 |
| 新版运行后有问题 | 无自动回退。可从 GitHub Release 取旧版重新安装；旧版遇到已迁移的状态库按现行契约返回 `schema_ahead`，数据按手册的备份步骤退回 |

## 需要变更的现行规则与契约

依据契约 T6「须先明确联网检查、下载、安装替换与重启所需的项目规则和产品契约变更」一条，以下修订须经主控和产品负责人授权并通过评审后生效。**本节是建议，未生效。**生效前，依赖这些变更的实施与装配保持阻断（见 [tasks.md](tasks.md)）。

| # | 现行位置与要点 | 建议改为 | 理由 |
| --- | --- | --- | --- |
| C1 | [项目规则 Allowed connectivity](../../../.agent-instructions/project-rules.md#runtime-and-deployment-verification--运行与部署验证)：桌面应用仅可在显式启用后检查新稳定版，默认关闭，不发送本地状态，只打开官方发布页 | 官方发布构建的桌面应用可用 Sparkle 检查、下载并安装正式版。更新请求只有三种同意来源：第二次启动时的 Sparkle 标准询问、设置中的自动检查开关、用户主动点击「检查更新…」。前两种是对定时自动检查的同意。第三种只是对这一次检查的同意，只触发这一次检查（以及用户随后在标准窗口中选择安装时下载对应 ZIP），不改变自动检查开关，也不算同意后续自动检查；若用户尚未答复询问，下次启动时仍会照常询问。没有上述同意，就不发出任何更新请求。生产构建只请求本仓库 GitHub Release 上的 `appcast.xml` 与所引用的对应标签最终 ZIP（发布说明内嵌，不请求外链说明）；关闭系统信息上报，不发送 AgentDeck 状态；自动下载安装默认关闭。Debug、本地构建和普通自动化测试不含更新器；隔离验收专用构建仅允许指向验收脚本启动的本地回环 feed 与测试包 | 「只打开发布页」不能覆盖已选定的三层范围。三种同意来源都是用户的明确操作，与「默认关闭」一致；手动检查的语义取自 Sparkle：`checkForUpdates` 不写自动检查设置（[`SPUUpdater.m` 712–755 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L712-L755)），询问与否只看该设置是否已有答复（同文件 425–450 行）。同时区分生产配置与隔离验收回环构建 |
| C2 | [CLI 设计 Desktop Snapshot Contract](../../specs/cli-design.md#desktop-snapshot-contract)「There is no update discovery」：桌面应用不发任何网络请求，从不下载、安装、替换、重启或请求提权 | 改为描述 Sparkle 更新：仅限上述请求；Sparkle 安装器可替换 bundle、重启应用，并可经 macOS 管理员授权替换当前用户不可写的安装；其余桌面数据路径仍只经 CLI 读取本地状态 | 现行条文与已选范围直接冲突 |
| C3 | 同文件 Desktop Application 的 Boundary 段：the app … makes no network request | 改为除 Sparkle 更新请求外不发网络请求 | 同上 |
| C4 | 同文件 Superseded 中的 Desktop update check 条与 Standing principles 第 4974 行「Permit network access only for an explicit price update or an opt-in desktop stable-release update check … off by default」 | Superseded 条补记 2026-12-20 采用 Sparkle；原则改为价格更新与 C1 所述 Sparkle 更新 | 保持原则与行为一致 |
| C5 | 同文件 Release and Distribution：发布资产为 CLI 归档、ZIP、DMG、校验和；Cask 模板与 `postflight` 所有权说明（第 633–643 行） | 增加每个正式版的 `appcast.xml` 资产与针对最终 ZIP 的 EdDSA 签名步骤（不签 XML feed），仅最高正式版设为 latest、作为生效的 feed；`CFBundleVersion` 改由标签的语义版本推导；Cask 增加 `auto_updates true`；分开说明 Homebrew 操作（由 Homebrew 替换并执行 `postflight` 登记，按既有锁语义更新或返回 0）与应用内 Sparkle 更新（同路径替换 bundle、不执行 `postflight`，保留原回执，且 Caskroom 记录的版本可能落后于实际版本） | 发布物、替换责任与 Cask 登记语义变化 |
| C6 | [使用手册](../../specs/cli-manual.md) 第 1513–1518 行「**没有更新检查。** … 应用也从不下载、安装、替换、重启或请求提权」 | 改为说明菜单项、设置组、首次询问、自动下载安装开关、仅官方发布构建带更新器，以及 Homebrew 用户可同时使用两种升级方式；保留该段关于 Swift 不直接读凭据及配额探测启动第三方客户端联网的既有说明 | 手册须与行为一致，且不遗留反向标题或删改配额联网说明 |
| C7 | 契约 A10 原文「按 T6 批准的渠道和所有权矩阵……错误签名、未满足公证条件及非所属安装不得替换」 | 见下方 A10 改写建议 | 采用业界做法后没有「渠道和所有权矩阵」与「非所属安装」判定；2026-12-23 起另须写明真实替换只在 GitHub 托管的 macOS runner 上执行 |

**默认值与首次询问。** 与业界一致的做法是不预设自动检查：首启不自动请求，第二次启动由 Sparkle 询问一次，用户同意后才定时检查。用户任何时候主动点「检查更新…」，都只发起那一次检查。现行规则「默认关闭、须显式启用」的实质——未经用户明确操作就零请求——保持不变；其余所需变更全部列于上表 C1–C7。

**A10 改写内容。** 基础内容已进入版本契约，2026-12-23 的更新由主控同步。 「非所属安装不得替换」和「渠道和所有权矩阵」在新方案下不再成立：Sparkle 只替换正在运行的 bundle，遵守系统权限，不按安装来源区分。改写为：

> A10 更新与回退：真实替换只在 GitHub 托管的 macOS runner 上执行。用旧、新两个 Developer ID 签名候选和验收专用回环 feed 与测试密钥，在 runner 的一次性安装和干净偏好下，通过回环服务日志与进程级出站连接记录验证请求范围与关闭行为——首次启动零请求、第二次启动询问前零请求、拒绝询问后零自动请求、同意后在设置中再次关闭仍零自动请求。这些零请求须在自动检查已到期的条件下观察，并以同条件下开启自动检查的对照证明确实会发请求。首启询问尚未弹出时与拒绝后各点一次「检查更新…」，都只产生这一次 appcast 请求（未选择安装时无 ZIP 请求），不改变自动检查开关，之后仍零自动请求；首启点过的，第二次启动照常询问；询问窗口已显示时点击只把它带到前台、不发请求。手动触发与同意后的定时检查只请求验收 feed 与对应 ZIP、无外链发布说明请求、请求头与参数符合 C1（无系统画像、用量、账号或状态数据）；默认不自动下载包。验证 Sparkle 标准流程——跳过与稍后、更新服务不可达时的处理、下载、公钥不变而 ZIP 的 EdDSA 签名无效被拒绝（即使代码签名身份未变，新版自带的同一公钥也验不过，见上文附加拒绝）、ZIP 签名有效但内部代码签名损坏被拒绝、正常替换与重启、开启自动下载后的退出时安装（含首次重启前的 Widget 登记查询及重启后的新版扩展注册）、需要授权时不允许弹框就不安装、已授权后完成替换，以及一次可控安装失败后旧版仍可用或按原渠道恢复、随后再次更新成功。发布侧须证明 appcast 仅引用内含已公证并 staple 的 `AgentDeck.app` 的最终 ZIP、发布说明内嵌无外链、RC 不进 appcast。验证 AgentDeck 特有点：Debug、本地 Release 与普通自动化测试无更新器，菜单项与设置组，Cask 模板声明 `auto_updates true`，原地更新后的 Widget 注册。应用经 T4 统一退出路径退出后才替换。核心 schema 提升时旧版返回 `schema_ahead`，数据按手册备份路径恢复；不得把安装成功等同于数据可降级。更新后 Widget 刷新未在自动验收中验证。以下部分不实测，按已定的替代方式覆盖并在记录中写明：Widget 实际画面、用户在授权弹框点取消、整机断网、命中替换时的路径缺失窗口。

用户已于 2026-12-24 批准两项 A10 验收调整。其一，退出安装后、首次重启前允许查询成功而无 Widget 登记，重启后必须正确登记，v0.11.0 发版说明须写明更新后需要打开一次 App。其二，先用归属对照证明抓包能标出系统替谁发送，再把没有标出发起者的系统代理报文算作系统自身流量，指向 AgentDeck 的仍判失败；这条判据的两个盲点（App 只解析域名而不连接，以及 App 经系统代理访问 Apple 自己的服务）写进验收记录。用户已批准的更新后刷新范围调整单独适用。

A7 的「升级交接」可保持原文，T6 侧的含义是：应用经 T4 的 H1 普通退出路径排空退出后才由 Sparkle 替换，替换窗口内 CLI 行为遵循 T4 H4（与 `brew upgrade --cask` 相同），不出现两个写入所有者。

## 验收

- A10 按上方改写后的内容，或主控最终批准的版本。真实替换只在 GitHub 托管的 macOS runner 上执行，每次运行都是一台新的虚拟机；维护者本机永远不执行。验收使用专用回环 feed 和运行中临时生成的测试 EdDSA 密钥，不使用生产 Sparkle EdDSA 私钥，不接触任何用户的 `~/.agentdeck` 或 App Group。
- runner 上测不到的部分按产品负责人与主控 2026-12-23 的决定以替代方式覆盖，做法与未实测的部分列在 [tasks.md · 以替代方式覆盖的验收项](tasks.md#以替代方式覆盖的验收项)。替代检查全部通过，且记录写明未实测的部分，A10 与 A7 才可判通过。
- 按用户 2026-12-24 的决定，更新后的小组件刷新未在自动验收中验证。[演练 51570961272](https://github.com/kitdine/agent-deck/actions/runs/51570961272) 在零实例 runner 上没有取得 ad-hoc 候选的处理证据，仍未知正式签名构建在该条件下的行为。保留刷新日志供诊断、扩展注册检查以及旧快照自动测试。v0.11.0 发版说明须写明此项未验证。
- A7 在 T4/T6 装配候选上联合验证，同样只在 GitHub 托管的 macOS runner 上执行：更新触发的退出走 H1，真实替换期间反复调用的 CLI 每次结果都符合 T4 H4。
- 发布侧在预检中用一次性测试密钥演练 appcast 生成与字段核对。生产 Sparkle EdDSA 私钥只在发布工作流中使用；公证凭据只在发布工作流中使用；Developer ID 签名身份只在发布工作流和更新验收工作流中使用，后者经受保护的 GitHub environment 取得证书（[架构 · 验收证书的 environment](architecture.md#验收证书的-environment)）。
- 界面以 [桌面界面](ux/desktop-update.md) 的标本为准；Sparkle 标准窗口不另画标本，按原生实物验收。
- 系统辅助功能与 Tab 键盘导航按项目常设规则不列入验收。
