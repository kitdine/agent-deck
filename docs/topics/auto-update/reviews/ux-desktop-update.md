---
status: active
topic: auto-update
subject: ux/desktop-update.md
---

# ux/desktop-update.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **AU-R1-F12**｜严重度：P1
  - **位置**：`docs/topics/auto-update/ux/desktop-update.md` 第 7–11、157–163 行（同步涉及 `ux/cli-update.md` 第 11–12、133–138 行与 `tasks.md` 第 21–25、176–190、265–274 行）
  - **风险**：桌面与 CLI 界面文档目前仅有字符示意，没有在共享原型 `prototype/` 中产出渲染标本，作者却把出图和最终对齐放进了实施任务 7 与任务 14。核对 `docs/documentation-workflow.md:235-249,397-415,485-496`：
    1. 界面文档的评审依据明确要求共享原型中的渲染标本（并绑定标本内容标识），字符示意不能代替渲染标本；
    2. 文档流转顺序明确规定「框架设计/评审（Stage 3–4）-> 架构设计/评审（Stage 5–6）-> 最终界面对齐与最终界面评审（Stage 7–7a）-> 任务分解与分解评审（Stage 8–9）-> 实施（Stage 10）」，开发前必须使用通过**最终界面评审**的文档，不能把未出图、未对齐契约的框架文档带入任务分解批准与实施阶段。设计 Worker 无法修改 `prototype/` 只能说明需由具原型写入权限的设计轮次补做，不能成为将出图下移到 Swift 实施任务的理由。
  - **依据**：`docs/documentation-workflow.md:203-204,235-249,397-415,485-496`；`prototype/README.md:1-10,76-79`；`docs/topics/auto-update/ux/desktop-update.md:7-11`；`docs/topics/auto-update/ux/cli-update.md:11-12`；`docs/topics/auto-update/tasks.md:21-25,176-190,265-274`。
  - **建议修复**：明确并执行批准分解前的必补边界：先完成 `requirements.md` 与 `architecture.md` 评审定稿；随后在设计阶段（开放 `prototype/` 写入范围）于共享原型补齐桌面设置（General 更新分组全部状态、420 pt Health 提示行、中英文浅深色）与 CLI 逐字符渲染标本，完成两份界面文档与定稿架构的最终对齐，并通过最终界面评审（记录原型源码与标本哈希）；在此之后再复核并批准 `tasks.md`，并将原型出图与 UX 最终对齐从实施任务 7、14 中移除。
  - 处置：OPEN

- **AU-R1-F13**｜严重度：P1
  - **位置**：`docs/topics/auto-update/ux/desktop-update.md` 第 24、34–126 行（同步涉及 `architecture.md` M2 第 188 行）
  - **风险**：(1) **大面积缺失已发行语言（English）文案**：`docs/documentation-workflow.md:491` 要求界面文档覆盖产品已发行的全部语言（`apps/macos/AgentDeckAppTests/DesktopCopyTests.swift` 亦对中英双语键做强校验）。本文仅在「设置分组 8 种检查状态」给了部分英文（第 46、48、50、51 行按钮操作漏英文），分组标题/开关/当前版本副标题/隐私说明/「了解详情」展开全文/Homebrew 延迟提示、**全部 11 种下载与安装状态与操作按钮**（第 69–83 行）、**登记为本机安装全部文案与确认弹窗**（第 100–113 行）以及 **Health 视图提示行**（第 117–126 行）均完全缺少英文文案；(2) **与 General 页既有开关命名撞车**：核对 `apps/macos/AgentDeckApp/SettingsWindowView.swift:183`、`DesktopCopy.swift:568` 与 `Localizable.xcstrings:4877`，General 页已存在名为「自动更新本地数据 / Automatically update local data」的开关，在同一页紧邻添加标题为「更新」、开关为「自动检查更新」的分组极易造成歧义；(3) **登记按钮文案多处不统一**：第 24 行与 `architecture.md:188` 写「将此 App 设为本机安装」，第 51 行写「设为本机安装」，第 105 行写「设为本机安装…」。
  - **依据**：`docs/documentation-workflow.md:491`；`apps/macos/AgentDeckApp/SettingsWindowView.swift:183-194`；`apps/macos/AgentDeckApp/DesktopCopy.swift:568`；`apps/macos/AgentDeckApp/Localizable.xcstrings:4866-4879`；`docs/topics/auto-update/ux/desktop-update.md:24,34-126`。
  - **建议修复**：补全全部状态、标题、按钮、确认弹窗、隐私展开说明与 Health 提示行的中英文完整对照文案；将分组与开关文案明确区分为「应用更新 / App Updates」与「自动检查应用更新 / Automatically check for app updates」；统一登记按钮的精确双语文案。
  - 处置：OPEN

- **AU-R1-F1（引用，全文见需求评审记录）**｜严重度：P1：本文第 13–15 行仍按「未获批的层不出现任何入口」写成待授权提案，须按 2026-12-19 真实用户已批准全部三层的决定更新为定稿范围（可注明按契约生效顺序分批上线）。处置：OPEN
- **AU-R1-F2（引用，全文见需求评审记录）**｜严重度：P1：本文第 51、100–113 行把「未登记的官方直装 App」与「开发/非官方副本」混在同一「不可用」状态并提供登记按钮，与需求/架构的「非所有者无入口」冲突，且第 111 行的 `~/Downloads` 禁令未在架构落盘、登记成功后运行中 App 切换状态根目录的体验缺失。处置：OPEN

#### 🟡 建议改进

- **AU-R1-F3（引用，全文见需求评审记录）**｜严重度：P2：本文第 48、61 行未给出 Homebrew Cask 升级命令的具体格式，须与 `requirements.md`、`ux/cli-update.md` 统一（含 `kitdine/tap/` 与稳定/RC 区分）。处置：OPEN
- **AU-R1-F11（引用，全文见架构评审记录）**｜严重度：P2：本文第 86–87 行「『稍后』保留已验证的暂存，下次打开设置时仍显示待安装」与 `architecture.md:292`「App 启动时发现残留会删除暂存」存在重启冲突，且未给「自动检查开关已关闭但手动下载后点『稍后』」的用户提供放弃/清除暂存的操作。处置：OPEN

#### 🟢 优点

- 视觉与打扰克制：明确不使用系统通知、弹出窗口、菜单栏角标和面板常驻条，Widget 不显示更新信息，Health 提示行按 T5 简化后的 420 pt 设计且不计入健康警告数。
- 安全交互边界得当：下载与安装严格分两次显式确认；校验失败在界面层不细分签名/公证/摘要，避免诱导用户绕过验证；所有失败文案均明确说明是否已发生更改。
- 正确遵守项目常设禁令：第 154–156 行明确写明系统辅助功能与 Tab 键盘导航不做实机验收，仅通过单元测试核对语义属性（与 `.agent-instructions/project-rules.md` 禁止事项一致）。
- 准确核对了设置窗口现有四页（`SettingsWindowView.swift:8-12`：`general`、`sessions`、`liveUsage`、`quota`），未盲目新增分页。

#### 📝 总结

- **评审者与方法**：独立冷上下文评审 Worker（Antigravity harness，模型 Gemini 4 Neon，XHigh 档位）。对照 `docs/documentation-workflow.md`、`prototype/README.md`、`.agent-instructions/project-rules.md`、`apps/macos/AgentDeckApp/SettingsWindowView.swift`、`DesktopCopy.swift`、`Localizable.xcstrings`、`MenuBarSurfaceView.swift` 及本专题其他四份文档进行只读核对。
- **Reviewed state**：基线提交 `24b081e1ee789595abe661b077a5c3151a28bf27`（分支 `t3/auto-update-design`），全部五个未提交文档 blob 核对一致：
  - `docs/topics/auto-update/requirements.md`：`694fbc2a3b5c089400bce2286cd6dad14ab2a74c`
  - `docs/topics/auto-update/architecture.md`：`7c01bbe34ee3500e3e1730ca6806e1bd9c0213fa`
  - `docs/topics/auto-update/ux/desktop-update.md`：`79422054f9a38d19f35e21c4cf3c66b857ed51ec`
  - `docs/topics/auto-update/ux/cli-update.md`：`84b8a650ff161e8ffbf0420e10b7cfb59681ee16`
  - `docs/topics/auto-update/tasks.md`：`fb834f0b63bf65040dac069c42036ca6b6aeda98`
- **证据命令与退出码**：
  - `git hash-object` 核对 5 个文档 blob：退出码 `0`
  - `python3 scripts/check-docs.py`：退出码 `0`（`Document structural checks passed; no semantic PASS or CE gate is certified.`）
  - `bash scripts/check-topic-docs.sh auto-update`：退出码 `0`
- **未覆盖范围**：本轮未产出或渲染 `prototype/` 标本，未运行 Swift/Xcode 测试，未检验中英文真实字体排布、换行截断与高度溢出。

## Round 2 — 2026-12-19

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 严重问题

- **AU-R1-F6（引用，P1）**。`docs/topics/auto-update/ux/desktop-update.md:60-67` 的登记资格须覆盖 Cask 归属无法排除时的隐藏或拒绝，详见架构复评。处置：OPEN
- **AU-R1-F8（引用，P1）**。`docs/topics/auto-update/ux/desktop-update.md:54-56`、`prototype/src/AutoUpdate.jsx:14-23`、`prototype/src/autoUpdate.js:76` 只给「查看恢复说明」按钮，没有离线说明的目标或内容。按 `docs/topics/auto-update/architecture.md:137`，原位新版无法打开时用户还须能从 App 外定位受信更新器。需明确该入口、离线说明和安全重试边界，详见架构复评。处置：OPEN
- **AU-R2-F3（引用，P1）**。`docs/topics/auto-update/ux/desktop-update.md:45,56,78` 的确认需绑定组成该次显示的完整检查结果，同版本重发也应停止下载并提示重新确认，详见架构复评。处置：OPEN

#### 建议改进

- **AU-R2-F4（P2）**。位置：`docs/topics/auto-update/ux/desktop-update.md:15,24,68-70`、`prototype/src/AutoUpdate.jsx:6-23,26-35`。
  - 场景与风险：从未登记标本依次点「登记为本机安装…」「登记并重启」「重新启动」。登记态初始的 enabled 为真，最后一步只把 current 设成 off。此时文案显示「自动检查已关闭」，开关仍开启。下载时关闭开关也会停留在原进度和取消按钮。以该交互作验收依据会给出相反的联网授权状态。
  - 依据：`docs/topics/auto-update/architecture.md:59,71` 要求新安装默认关闭且不继承偏好，关开关取消在途操作。`prototype/src/AutoUpdate.jsx:7,18,22,31` 中 enabled 和 current 分离，`prototype/src/autoUpdate.test.js:1-21` 仅覆盖静态状态与按钮。现存截图各自独立初始化，复渲通过无法证明这些转换。
  - 建议修复：登记重启重置偏好，切换时同步更新当前提示并区分在途与已验证下载。用同一组件连续操作断言新安装关闭、关开关取消及已验证暂存保留，避免误改「手动检查仍可用」。
  - 处置：OPEN
- **AU-R1-F11（引用，P2）**。`docs/topics/auto-update/ux/desktop-update.md:49-56,78` 已有使用中、备份失败和空间不足的双语画面，但旧实例退出后缺可供新实例获取的分类和容量详情，详见架构复评。处置：OPEN
- **AU-R2-F1（引用，P2）**。`docs/topics/auto-update/ux/desktop-update.md:28-34` 只有 Tap 延迟说明，须区分 RC 轨道与已发现的正式版，详见需求复评。处置：OPEN

#### 优点

两张通用设置图沿用原分组、开关和按钮。四张 Health 图均为 420 × 760，保留同窗导航与底部心电入口，未见服务商摘要。八张明暗中英图集的可见状态、动作和迁移提示无明显裁切，未显示签名摘要、路径或内部协议字段。

#### 总结

- 评审者与方法：同一 Codex harness 的全新冷会话，GPT-6.3 Astra（xhigh），与修复者 GPT-6.2 Sol 不同模型。只读复评上轮发现与修订增量。指定工作树无 CodeGraph 索引，按契约、定向源码和标本核对。逐张核对 14 张桌面图和 7 张命令行图，沿组件状态转换核查交互。视觉标本可复现，登记后开关与恢复入口仍需修正。
- Reviewed state：`t3/auto-update-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27` 加未提交的 `docs/topics/auto-update/ux/desktop-update.md` blob `2f0915c4ef4933e7704dfc33b41a6c88fcfd7e62`。标本清单 `prototype/specimens/auto-update/manifest.json` blob `28a026777fc9f0567e9d7bf6dcd0305a8fc5feef`，含 10 项源码与 21 张 PNG 的逐项 Git blob。
- 证据命令与退出码：`git hash-object` 核对五份文档与标本清单，均匹配，退出 0。`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`make check-whitespace`、`git diff --check` 均退出 0。`node --test prototype/src/autoUpdate.test.js` 退出 0（3/3）。`node prototype/tools/auto-update-specimens.mjs --check` 退出 0（通过 Node 预加载仅把浏览器临时目录重定向到授权暂存区，使用现有离线单文件，21/21 复渲字节及清单一致）。已逐张目检 21 张标本，未重新构建单文件。
- 未覆盖范围：未跑 Go、Xcode、Homebrew 操作或外部下载，未访问真实安装、用户状态或 App Group。未实测签名票据、联网、替换和恢复，未执行 A7、A10 或 CEv1 门禁。

#### 上轮发现处置

- AU-R1-F1 CLOSED。`docs/topics/auto-update/ux/desktop-update.md:9` 已按三层定稿。
- AU-R1-F2 CLOSED。`docs/topics/auto-update/ux/desktop-update.md:32,60-70` 区分资格、无入口、重启切根和保留隔离数据。
- AU-R1-F3 CLOSED。`docs/topics/auto-update/ux/desktop-update.md:34` 与 `prototype/src/autoUpdate.js:4-9` 的稳定版和 RC 命令格式统一。命令效果见 AU-R2-F1。
- AU-R1-F11 OPEN。`docs/topics/auto-update/ux/desktop-update.md:42-56` 已明确稍后、跨重启保留和删除，但依赖的重启错误投影尚未闭合。
- AU-R1-F12 CLOSED。`docs/topics/auto-update/ux/desktop-update.md:78-84` 与 `prototype/tools/auto-update-specimens.mjs:144-169` 已在共享原型提供双语明暗图集、通用页、Health 和 CLI 的设计期标本，`docs/topics/auto-update/tasks.md:21` 把最终评审置于批准分解之前。该项关闭仅指补齐标本及调整顺序。
- AU-R1-F13 CLOSED。`docs/topics/auto-update/ux/desktop-update.md:13-34,38-54,62-74` 补齐中英文，区分应用更新和本地数据，统一登记用语。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **AU-R1-F6（P1，引用）**。`docs/topics/auto-update/ux/desktop-update.md:61-73` 的登记入口取决于实际目的地归属。旧 Cask 被直装包覆盖后仍可能误展示，详见架构复评。处置：OPEN
- **AU-R3-F1（P1，引用）**。`docs/topics/auto-update/ux/desktop-update.md:28-34,44-46,63-73` 未约束多个账号可共同写入同一目标时的入口。按架构复评的处理结果，对无法安全排他的目标复用仅提示或隐藏状态。处置：OPEN

#### 🟡 建议改进

- **AU-R1-F11（P2，引用）**。`docs/topics/auto-update/ux/desktop-update.md:44,54,59` 的“空间不足”没有任何操作，与持久失败优先级组合后，用户释放空间也无法回到待安装。`prototype/src/autoUpdate.js:80,96-111` 的状态函数复现同样结果。建议允许关闭该失败提示，按有效暂存回到可重试和删除状态。详见架构复评。处置：OPEN

#### 🟢 优点

- `docs/topics/auto-update/ux/desktop-update.md:13-36,67-73` 的开关、登记、隐私展开、稳定轨命令和 RC 发布页均与标本相符。通用页沿用菜单栏组的分组、字号和开关。英文恢复命令在窄窗换行，内容完整。
- `docs/topics/auto-update/ux/desktop-update.md:92-101` 的 Health 标本均为 420 × 760，更新行与原有检查列表、底部心电入口共存，未出现服务商摘要。四种语言与主题组合均能打开通用设置。所查桌面图未见重叠、截断或内部协议字段。

#### 📝 总结

标本准确呈现了文档中的空间不足状态，也确认了该状态没有下一步操作。`node --input-type=module` 的定向状态转换检查退出 0，切换两次偏好后仍为 `space` 且动作列表为空。

- 评审者与方法：同一 Codex harness 全新冷会话，`gpt-6.3-astra`，`xhigh`，与修复者 `gpt-6.2-sol` 不同模型。独立只读复核，逐张查看全部 28 张渲染图，其中桌面 8 张状态总览、6 张通用设置、4 张 Health。对照两种语言、两种主题、同窗组件及连续操作，核对 `prototype/src/AutoUpdate.jsx:6-63`、`prototype/src/autoUpdate.js:56-112` 与渲染断言。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/auto-update/ux/desktop-update.md` blob `a5edf982982a510b4e901a75d2751b247dbe468e`，`prototype/specimens/auto-update/manifest.json` blob `24256e149a0bf7858b436e559d91f215307bb85d`。
- 证据：`git hash-object` 核对五份文档及清单、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`git diff --check` 均退出 0。后者仅覆盖已跟踪差异。`node --test prototype/src/autoUpdate.test.js` 退出 0（6/6），`node prototype/tools/auto-update-specimens.mjs --check` 退出 0（28/28，临时浏览器配置重定向至评审暂存目录，截图与源码清单一致）。
- 未覆盖：未运行 Go、Xcode、Homebrew、发布签名或公证流程，未接触真实安装、状态或 App Group。未执行原生 A7、A10，结构检查与网页标本均不证明系统行为。

#### 上轮发现处置

- AU-R1-F6 OPEN。`docs/topics/auto-update/ux/desktop-update.md:63-70` 已隐藏托管与无标记副本，仍依赖架构第 59 行未解决的覆盖识别。
- AU-R1-F8 CLOSED。`docs/topics/auto-update/ux/desktop-update.md:75-88`、`prototype/src/AutoUpdate.jsx:43-47`、`prototype/src/autoUpdate.js:90` 及中英文恢复图均可定位助手、原账号和重试边界。
- AU-R1-F11 OPEN。`docs/topics/auto-update/ux/desktop-update.md:51-59` 已区分未安装与已回换，空间不足的消费路径仍缺失。
- AU-R2-F1 CLOSED。`docs/topics/auto-update/ux/desktop-update.md:29-36`、`prototype/src/autoUpdate.js:62-64` 对同号 RC 只给稳定版发布页。
- AU-R2-F3 CLOSED。`docs/topics/auto-update/ux/desktop-update.md:47,59`、`docs/topics/auto-update/architecture.md:71-72` 将按钮绑定到当前有效检查，过期或同号重发须重新确认。
- AU-R2-F4 CLOSED。`docs/topics/auto-update/ux/desktop-update.md:73`、`prototype/src/autoUpdate.test.js:71-90`、`prototype/tools/auto-update-specimens.mjs:97-113` 均覆盖登记重启后关闭、关闭时取消未完成操作、保留已验证下载。连续点击和对应图片均通过。

## Round 4 — 2026-12-20

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **AU-R4-F1（P1，新增，OPEN，关联架构复评）**。位置为 `docs/topics/auto-update/ux/desktop-update.md:63-73`、`prototype/src/autoUpdate.js:47-50,84` 及双语安装总览。普通直装的确认框承诺创建新副本并保留原 App，重启说明只覆盖这一次打开新路径。用户下次从原位置启动时，现有设计隐藏更新组，不能把用户带回真正更新过的安装，也没有解决原宿主的登录和扩展归属。
  - `apps/macos/AgentDeckApp/AgentDeckApp.swift:382-397,466-485` 会在正式启动时选择生产快照存储并登记自己的 Widget。`apps/macos/AgentDeckApp/SettingsWindowView.swift:168-174` 和 `apps/macos/AgentDeckApp/DesktopPreferences.swift:71-74,159-169` 允许调整当前宿主的登录项。私有副本升级后用户从旧安装打开，旧构建仍可登记扩展，刷新后可改写同组投影。精确 URL 无法限定此后的启动。未认定具体系统一定启动旧路径。
  - 修改登记确认和重启后的分支。普通直装明确迁往唯一有效安装，旧入口提供打开已核验安装的操作，阻止旧副本接管登录和发布。若原渠道或扩展尚未移交，保留现场并说明如何完成迁移和重核，不能展示登记完成。为中止、复核及旧入口补双语标本。

#### 🟡 建议改进

将已经登记但从旧位置打开的用户引导，与普通无资格副本隐藏更新组的分支分开。不要用另一次复制解决路径选择。

#### 🟢 优点

- 第 15–36 行的默认关闭、手动检查、稳定版命令、RC 发布页和通用提示与中英文标本一致。确认文案没有渠道签名标记或专用下载物。
- 第 44、54、59、73 行和 `prototype/src/autoUpdate.test.js:101-114` 覆盖空间不足、关闭提示、保留可用下载、重试或删除以及失效后立即检查。关闭自动检查时可完成这些操作。
- 第 92–101 行的 420 pt Health 入口与设置分组一致。登记、空间不足、离线恢复和两种主题的按钮及说明未见截断或重叠。

#### 📝 总结

视觉和空间恢复问题已收敛。正常登记仍把两个可启动的同标识 App 并存作为完成态，无法保证以后打开和使用的是已更新安装。旧版写回执的兼容性在架构与任务的 AU-R4-F2 核对，不重复作为界面缺陷。

- 评审者与方法为 Codex 独立冷会话 `gpt-6.3-astra`，`xhigh`。只读复核本文件、相关设计及上轮发现，对照仓库现行实现和分发脚本、Homebrew 源码与 Caskroom 元数据、T4 `c55b80c3` 和版本契约 `4da08cdd`。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/auto-update/ux/desktop-update.md` blob `e28b91553bb05690dd2385ce13f2250684bdaad3`，`prototype/specimens/auto-update/manifest.json` blob `8fa0cd5c2fd45967c213810a592ee30632c7add2`。
- `git hash-object` 核对六项均匹配。`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`git diff --check` 均退出 0。候选为未跟踪文件，最后一项只检查已跟踪差异。
- `node --test prototype/src/autoUpdate.test.js` 通过 7/7，`node prototype/tools/auto-update-specimens.mjs --check` 复渲 29/29 与清单和 PNG 一致，均退出 0。使用已有单文件预览（blob `f2cdb51b6d01c9ddb3ccb7d111b3126824f3bc19`），未在仓库重建。上轮清单对象未保存在本地 Git 对象库，因此目检全部 19 张桌面图，包括 8 张双语明暗总览、7 张设置、4 张 Health。CLI 文档 blob `0d925b5400f4277d495bea55cb0735471eb30f05` 未变，10 张 CLI 图仅随清单复渲。
- 未运行产品测试、Homebrew 操作、签名或公证，未访问真实状态、App Group 或运行中的安装。未执行原生 A7、A10。未写 Beads 或 CEv1。

#### 上轮发现处置

- AU-R1-F6 CLOSED。第 63–69 行隐藏已确认托管目标的登记，不复用未知原址。新副本的后续启动另列 AU-R4-F1。
- AU-R3-F1 CLOSED。第 63–73 行仅允许账号私有目标，不能安全写入时回到发布页或拒绝。
- AU-R1-F11 CLOSED。第 54、59 行的关闭提示可达。`settings-space-dismissed.png` 显示关闭检查后仍有安装、稍后、删除三项操作，复渲还验证删除后的检查入口。
- AU-R1-F8 CLOSED。第 75–88 行及中英文恢复图保留固定助手和离线说明。
- AU-R2-F1 CLOSED。第 29–36 行区分 RC 与稳定版命令。
- AU-R2-F3 CLOSED。第 47、59 行对旧确认和发布变化要求重查。
- AU-R2-F4 CLOSED。第 73 行和登记后、保留下载两张设置图继续覆盖重启默认关闭与保留已验证暂存。

## Round 5 — 2026-12-20

### 📋 桌面界面复评

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

本文件无独立 P1 发现。

#### 🟡 建议改进

- **AU-R5-F7（P2，OPEN）** 登记中断或记录丢失后，所有权与更新资格没有逐态定义。位置 `requirements.md:29–41,51,81`、`architecture.md:54,72–73,178,182–188`、`ux/desktop-update.md:61–75,79–92`、`tasks.md:119,133,143–149`。
  - 场景。首次登记已经原子写入 `direct-app.json`，回执尚未写入便中断。此时没有有效现任，文档却同时规定“零更新请求，可重新登记”和“按普通 local_app 只提示”。另一个可达状态是合法直装的配套文件因恢复旧账号文件而丢失，v1 回执仍有效。稳定运行时降级只提示没有问题，若同时存在未提交换包事务，固定助手却要求两份记录齐全，只靠优先级描述无法决定用户应怎样恢复。
  - 依据。`architecture.md:54,72–73,178,188` 分别定义零请求、两次独立提交、缺失降级与恢复拒绝。旧版 `receipt.go:56–117` 只读 `installation.json`。核对的旧卸载入口不删除 `direct-app.json`，正常老版本安装不会主动删它。旧版写新安装 id、用户恢复账号文件或第一次登记中断仍产生缺失或不匹配。
  - 修复建议。给有效同路径 `local_app`、无有效回执、其它渠道或路径、事务未确认四类分别定义本地状态、联网许可、登记重试／修复以及人工恢复。只在确有匹配有效 `local_app` 时保留其原渠道和提示权。为无回执中断、提交后记录丢失、未提交换包时记录丢失增加独立验收。

- **AU-R5-F10（P2，OPEN）** 提交后的结果落盘失败与现有失败投影冲突。位置 `architecture.md:138,176–188`、`ux/desktop-update.md:51–59`、`tasks.md:131–145,149`。
  - 场景。原位置已原子换入新版且 `commit` 已持久，随后写 `result.json` 时磁盘耗尽或写入失败。协议第 176 行明确提交后不回换。按第 138 行统一处理，旧版却应从日志得到“中断、未换包”，而该时点磁盘上只有新版是现任，也可能已准入真实状态。
  - 依据。`architecture.md:138` 对结果写失败统一声明不换包，第 176、187 行给持久 `commit` 确认权威。版本确认和结果是不同持久对象，写入可分别失败。
  - 修复建议。把换包前、换包后未提交、提交后三类结果持久化分开。以日志和磁盘验证决定真实终态，允许重建展示结果或降级为不显示提示。加入提交后单独丢失结果和放行的故障注入，确认不回换、不显示未换包。

- **AU-R5-F11（P3，OPEN）** 登记入口对已知不可替换位置承诺了应用内更新。位置 `ux/desktop-update.md:63–71`、`prototype/src/autoUpdate.js:47–48,84`、`tasks.md:143–145`。
  - 场景。用户在多人可写的公共目录打开合格直装。登记允许继续，更新能力在当前权限下只能指发布页。四张标本的入口却无条件显示“并在应用内原地更新”，确认说明还写“否则有新版本时打开发布页”，容易被读成发现版本后自动打开，而产品只在点击后交给浏览器。
  - 依据。四张 `desktop-install-{en,zh}-{light,dark}.png` 均渲染与 §官方未登记 App 一致的入口和确认文本。第 65 行以及需求第 29、50 行明确资格独立且浏览器为用户动作。
  - 修复建议。入口只承诺登记可获得的能力，对已知只提示的位置明确“有新版本时可打开发布页”，或按能力分别给文案。更新两语明暗图和任务 16 的共享目录验收。

#### 🟢 优点

四张图均显示原位置登记、确认、资格变化与重启等待。从图中未见另建副本、旧位置入口跳转或异常截断。亮暗主题动作及文案一致，重启等待只有 Restart，登记卡无联网开关。现有空间不足、已恢复、需要恢复和待安装继续可见。固定 420 pt Health 的规则仍在。

#### 📝 总结

原地登记的原型改动已实现，布局和中英文一致。真实流程中的登记中断／记录丢失，以及提交后结果写失败没有唯一投影。已知只提示状态的入口文案仍需收敛。宿主与系统登记验证由架构发现和 A10 承接。

目检图序与 blob 如下。浅深四图的原地登记文案与第 69–73 行一致。语言区分、换行、状态和按钮都可辨认。标本证明渲染内容及层级，原生启动、权限、登录项和 Widget 时间线待隔离签名候选验收。

| 标本 | Blob |
| --- | --- |
| `desktop-install-en-light.png` | `0c201a03571611b606b70ae1c9465599eef52099` |
| `desktop-install-en-dark.png` | `41c0e5918772d49a50792b54569e3a38958cdcaa` |
| `desktop-install-zh-light.png` | `46fdaa0ab790c49657b27c51a56163e8880f31b9` |
| `desktop-install-zh-dark.png` | `92f75d5a98e667b75e13c88d6d9f3b51515fc9cb` |

已通过的 CLI 文档保持原 blob。其公开命令、未登记检查零请求、只提示能力、Homebrew RC 发布页和快照恢复接口与候选的正常路径相符。记录中断时必须坚持既有零请求契约，见 AU-R5-F7。两个等待用户明确的取舍只核对文档一致性。

- 评审者为独立冷上下文 Codex Worker，运行模型 `gpt-6.2-sol`，推理档位 `xhigh`。采用候选绑定的只读语义复评与真实源码路径推演。
- Reviewed state: `24b081e1ee789595abe661b077a5c3151a28bf27`，分支 `t3/auto-update-design`。下列六个 Git blob 由 `git hash-object` 核对，均与交接一致。
  - `docs/topics/auto-update/requirements.md` · `f0df100a7e71058c9f7b8459890d8036e91ed5b0`
  - `docs/topics/auto-update/architecture.md` · `c148141a15b2054fd5a43f2a8ed8c65a0e712033`
  - `docs/topics/auto-update/ux/desktop-update.md` · `1d43455377dea06ed07f8f91bab39768956b8512`
  - `docs/topics/auto-update/tasks.md` · `787c3533e961c9122a1fac8b594400038616ffb5`
  - `docs/topics/auto-update/ux/cli-update.md` · `0d925b5400f4277d495bea55cb0735471eb30f05`
  - `prototype/specimens/auto-update/manifest.json` · `60bd48fdeb6f62f09a9781c92c79d351e822046a`
- 版本契约为 `4da08cddba9811f8dc4496931805d2bd07c59796`。T6 对应 A7 与 A10，A9 为 T5 的菜单栏验收，T6 继承 420 pt 和既有 Health 布局。T4 `c55b80c35a34c233fedf26902746bdf52d39c9a4` 的架构与任务及本候选对 T4 路径均无差异。
- `python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`node prototype/tools/auto-update-specimens.mjs --check` 均退出 0。标本工具使用已有单文件预览，校验 29 张。已目检四张双语明暗安装总览。Round 4 清单 `8fa0cd5c2fd45967c213810a592ee30632c7add2` 不在本地 Git 对象库，四张变化的说法沿用交接范围，未逐图比对前一轮。
- 探查仅使用仓库源码、已签入版本、Homebrew 程序源码及 macOS 文档。未运行产品测试、Homebrew 状态操作或原生 A7/A10，未访问实际安装、真实状态或 App Group。未写工作树、正式评审记录、Beads 或 CEv1。

#### 上轮发现处置

- AU-R4-F1 在桌面的另建新副本和重启到新槽文案已关闭。第 63、70–77 行及四张图都写原地登记、同路径重启；架构上的宿主问题见 AU-R5-F1、F4、F6。
- AU-R1-F2、F11、F12、F13 与 AU-R2-F1、F3、F4 已复核。资格、空间提示、稳定轨、发布代重查与暂存保留均存在。AU-R1-F8 原离线说明仍在，新增记录丢失分支见 AU-R5-F7。
- AU-R1-F6 的已确认活跃 Cask 槽位继续隐藏登记。AU-R3-F1 的上游准入回退见 AU-R5-F1；桌面应按修订后的实际能力投影。

## Round 6 — 2026-12-20

### 📋 自动更新桌面 UX 终稿独立评审

📊 评分 8/10

✅ 结论

Verdict: FAIL
Completion gate: NOT_VERIFIED

- Reviewer / Method — T3 Code · Codex · gpt-6.3-astra · high，冷上下文只读设计评审。逐项对照架构字段、Sparkle 2.11.0 的偏好与通知、T5 界面边界、双语原型和九张标本。
- Reviewed state — HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/auto-update/ux/desktop-update.md`，Git blob `8bf3b2e6fbd5ef09a0d74973353419c82de65f57`。
- Evidence — `git hash-object` 与指定值一致。Python 3.14 执行 `scripts/check-docs.py` 通过，`bash scripts/check-topic-docs.sh auto-update`、`make check-whitespace` 和 `git diff --check` 未报告问题。仅评本次改写，未做真实安装、联网更新或 CEv1 验证。

#### 🔴 必须修复

无。

#### 🟡 其他待修复项

**AU-R6-F11 P2 · 开放**　ux/desktop-update.md:31、37，prototype/src/Settings.jsx:129–146 — 自动检查关闭时，原型保留的是开关显示值，Sparkle 保留的是偏好。

- 从 `appUpdate=auto` 关闭第一个开关，第二个仍显示选中且禁用。按 architecture.md:22、37–38 不设 SUAllowsAutomaticUpdates 且直接读属性，[SPUUpdaterSettings.m:229–248、313–341](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdaterSettings.m#L313-L341) 会把有效值重算为 false，保留存储的 SUAutomaticallyUpdate，恢复检查时重新生效。现有测试只遍历静态场景，未走此切换。
- 💡 明确“关闭时显示关且禁用，重开检查时恢复原偏好”，原型按有效值呈现，补开→关→开交互断言。无需另存 AgentDeck 偏好。

**AU-R6-F12 P2 · 开放**　ux/desktop-update.md:17、35、39–55，prototype/src/appUpdate.js、App.jsx、Settings.jsx — 两处手动检查入口都有在途禁用规则，原型和标本均没有这个可见状态。

- 四种场景只定义 autoCheck、autoInstall、lastChecked、pending。菜单和检查按钮都未接可用性，现有九张标本只证明自动安装开关的禁用。Sparkle 在检查中与已能唤起结果时的 canCheckForUpdates 不同，见 [SPUUpdater.m:751、922–926](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L922-L926)。
- 💡 给原型加入 canCheckForUpdates 为假的场景，补两处禁用标本与检查，保留后台结果可唤起场景。仍只画 AgentDeck 的控件。

#### 🟢 优点

原型只增加右键菜单项和通用设置组，没有仿画 Sparkle 窗口。菜单位置与 MenuBarItemController.swift:819–844 对应，不复用 T5 的 Health 底栏。现有标本双语文案、位置、明暗状态与文档相符。

#### 📝 总结

运行 `node --test prototype/src/appUpdate.test.js` 5/5 通过，`npm --prefix prototype run --offline build:single` 后 `node prototype/tools/auto-update-specimens.mjs --check` 九张逐像素相同。复核中文提醒菜单和英文双开启设置画面。manifest.json blob `57d59b92b8c4a59e07ed81f31f42550813bdd3ce`，九份 PNG 的 Git blob 与本文档第 45–53 行逐项相同。原型输入 blob 依次为 appUpdate.js `16e2a4c1b3e7676b80562d6ce4bb3e8b4182d6e9`、appUpdate.test.js `d118e08250f7669034a048c9cde35ca51cc25703`、App.jsx `838ec88293a3423630e9655c8922228eff36a2c7`、Settings.jsx `fed5fbfce175ebca03d7829b1c8f5a8dfbcd1748`、auto-update-specimens.mjs `1496a8b1babd7fe4b4e35676cfcd01acb789fee3`、README.md `561a6403abae5aca848e88f1b332c3f083c56c20`。首次询问以用户此前未在设置中作答为前提，见 SPUUpdater.m:434–445。原生窗口及回调仍待验收。

#### 下一步指令

修复：auto-update / reviews/ux-desktop-update.md / AU-R6-F11, AU-R6-F12

## Round 7 — 2026-12-20

## 📋 自动更新桌面界面复评

📊 评分 9/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 🔴 必须修复

无 P0、P1 或 P2 新发现。手动检查的许可边界由需求稿 AU-R7-F1 裁定，两个入口随批准结果对齐。

### 🟡 其他发现

**AU-R7-F3 · P3 · 新发现** — `prototype/tools/auto-update-specimens.mjs:185–192`、`docs/topics/auto-update/ux/desktop-update.md:61–65`

- 文档给出可直接运行的标本检查命令。实测 13 张截图全部达到脚本的 PNG 字节比对并输出尺寸，此后命令超过四分钟未退出。三条来自本次临时配置的 Chrome 子进程已被重新托管，向这三个已核对的进程分别发出 SIGTERM 后，脚本完成清理并以 0 退出。当前清理对 `close` 的等待没有上限。这样会让成功的截图比对仍卡住复评或 CI。
- 💡 给本脚本拥有的浏览器进程树做有界的关闭和收尾，区分渲染比对失败与驱动清理失败。继续只处理本次启动的进程。

### 🟢 已关闭

| Round 6 | 处置与依据 |
| --- | --- |
| AU-R6-F11 | CLOSED。第 31、37 行与 `prototype/src/appUpdate.js:54–75` 分开有效值与存储偏好。Sparkle 默认以自动检查值决定 `allowsAutomaticUpdates`，自动下载的有效值为该值与存储偏好的合取。关掉后有效值显示关且禁用，重开恢复。模型测试与标本脚本的实际点击断言均覆盖开→关→开。[Sparkle 2.11.0 — SPUUpdaterSettings.m](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdaterSettings.m#L313-L341) |
| AU-R6-F12 | CLOSED。第 17–18、35、49–50、56–57 行、两个控件及四张新标本覆盖检查期间禁用。后台有更新的场景仍可唤起 Sparkle 已有会话，模型与 DOM 检查都区分这两种状态。[Sparkle 2.11.0 — SPUUpdater.m 手动行为](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L712-L755) · [已可唤起结果](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L922-L926) |

### 📝 评审摘要

- 评审者为 T3 Code / Codex / `gpt-6.2-sol` / `xhigh`。方法为独立冷上下文核对产品文案、Sparkle 属性、浏览器原型和重复渲染结果。候选 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，本文 blob `e6916f9db382503d64d1083e08c6e11c9bef6174`，标本清单 blob `e03343b811a43dbc8349a2eb1f3536fd44845a6d`。
- `node --test prototype/src/appUpdate.test.js` 7/7。离线构建成功，产生 Git 忽略的 `prototype/preview.html` 和 Vite 中间目录 `prototype/dist/client/`。13 张 PNG 重渲染通过字节比对，逐项核对 UX 表、manifest 和 PNG blob，另核对 6 个原型源文件 blob。抽看中文深色菜单及两张英文设置图。标本只显示 AgentDeck 的菜单和设置，未仿画 Sparkle 窗口。检查脚本需一次限定于自有进程的清理才能退出，见 AU-R7-F3。
- 真正的 Sparkle 窗口与原生生产绑定留待隔离验收。系统辅助功能与 Tab 键盘导航不在此次验收内。

## Round 8 — 2026-12-20

## 📋 自动更新桌面界面复评

📊 评分 9/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 🔴 必须修复

无 P0–P2 发现。

### 🟡 其他发现

**AU-R8-F2 · P3 · 新发现 · OPEN** — `docs/topics/auto-update/ux/desktop-update.md:17,22,37`。

- 第 22 行把「尚未答复首次询问」下的点击都写成发起一次检查。首启还没弹窗时成立。第二次启动已显示询问、用户尚未回答时，标准驱动支持 `showUpdateInFocus`，所以 `canCheckForUpdates` 仍为真。此时从菜单再次点击，`checkForUpdates` 会前置现有询问并直接返回，新增 appcast 请求为零。若把这次点击也按一次请求判定，会误报原生行为。见 [SPUUpdater.m:463–467](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L463-L467)、[725–734](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L725-L734) 和 [SPUStandardUserDriver.m:466–475](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUStandardUserDriver.m#L466-L475)。
- 💡 将产生一次请求的场景限定为首启尚未弹出询问或已经拒绝、且没有待前置的会话。已显示询问时沿用 Sparkle 前置现有窗口的行为。无需新增许可来源、状态、标本或拦截逻辑。

### 🟢 已关闭

- **AU-R7-F3 · CLOSED**。`prototype/tools/auto-update-specimens.mjs:25–35,198–253` 用独立进程组启动 Chrome，使用本次子进程 PID 作为组号。先请求浏览器关闭，随后限时等待，必要时仅向所持进程组发 TERM、KILL。清理失败与渲染失败使用不同退出码。本轮检查在 33.56 秒后自行以 0 退出。观察到 Node PID 35686、Chrome PGID 35695，结束后按该组号及本次临时配置目录匹配均无残留进程，配置目录已移除。评审者未发出任何终止信号。
- AU-R6-F11、AU-R6-F12 沿用 Round 7 CLOSED。自动检查开→关→开时恢复自动安装偏好，进行中禁用，后台结果待展示时可点击。见 [SPUUpdaterSettings.m:313–341](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdaterSettings.m#L313-L341)、[标准提醒](https://sparkle-project.org/documentation/gentle-reminders/) 与 [设置绑定](https://sparkle-project.org/documentation/preferences-ui/)。需求 AU-R7-F1 的三种同意来源一致。

### 📝 评审摘要

- 独立冷上下文，T3 Code / Codex / `gpt-6.3-astra` / `high`。HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/auto-update/ux/desktop-update.md` blob `4aa4e8c29ad7552dc108aebe51e423fa5ef96646`，`prototype/specimens/auto-update/manifest.json` blob `66f3745df60fc3961ac2a05aa55b216d1525a0fd`，脚本 blob `7a21da9ef04877e203b8bf9ce650a8c919ae4894`。
- 方法为核对菜单与设置接线、Sparkle 2.11.0 的标准控制器与用户驱动，实跑模型测试、渲染比对和退出取证。`node --test prototype/src/appUpdate.test.js` 7/7 通过。为隔离 Vite 中间目录，在临时副本运行 `npm --prefix prototype run --offline build:single`，仅将忽略的 `prototype/preview.html` 放回原工作树。在原工作树运行 `node prototype/tools/auto-update-specimens.mjs --check`，13 张 PNG 字节、DOM 断言和清单中的 6 个源文件指纹通过，UX 表中 13 个文件名与 blob 均对应清单。
- 未实测原生窗口、真实替换或清理失败分支。系统辅助功能与 Tab 导航不在本轮范围。

## Round 9 — 2026-12-20

## 📋 自动更新桌面界面复评

评分：10/10

Verdict: PASS
Completion gate: VERIFIED

### 上轮处置

- **AU-R8-F2 · CLOSED。** `docs/topics/auto-update/ux/desktop-update.md:17–22,37–39` 将首启询问尚未弹出及已拒绝后的手动检查，与已经显示询问或更新窗口区分。标准驱动有 `showUpdateInFocus`，显示许可询问期间 `canCheckForUpdates` 仍为真。再次检查走前置并直接返回，新增请求为零；不是第四种许可来源。对照 [SPUUpdater.m:463–467](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L463-L467)、[725–734](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L725-L734) 及 [SPUStandardUserDriver.m:466–475](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUStandardUserDriver.m#L466-L475)。需求第 88 行、任务第 130 行同步采用同一观察结果。
- AU-R7-F3、AU-R6-F11、AU-R6-F12 沿用 Round 8 CLOSED。标本输入与输出未变；进行中禁用、待展示结果可点、自动检查开→关→开恢复自动下载偏好，仍沿用原界面契约。

### 新发现

无。

### 评审摘要

- 独立冷上下文、只读设计复评；T3 Code / OpenCode / `openai/gpt-6.2-sol` / `high`。
- HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`；候选 `docs/topics/auto-update/ux/desktop-update.md` blob `c21290bea9f767751777cd5058981e4455fc6fec`；`prototype/specimens/auto-update/manifest.json` blob `66f3745df60fc3961ac2a05aa55b216d1525a0fd`。
- 逐项用 `git hash-object` 对上同一清单的 6 个源文件与 13 张 PNG，UX 表中 13 个文件名及 blob 全部匹配。复用 Round 8 的 7 个模型用例、13 张标本渲染比对及 Chrome 退出证据，本轮不重新渲染或启动浏览器。
- 对照 Sparkle 2.11.0 标准用户驱动和上轮变更核对菜单、设置与原生询问交界。文档、topic 和空白检查均通过；没有把标本当作原生验收。系统辅助功能与 Tab 键盘导航不在范围。
