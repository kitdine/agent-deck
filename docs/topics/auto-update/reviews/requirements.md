---
status: active
topic: auto-update
subject: requirements.md
---

# requirements.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **AU-R1-F1**｜严重度：P1
  - **位置**：`docs/topics/auto-update/requirements.md` 第 17、72、81、167–185 行（同步涉及 `architecture.md`、`ux/desktop-update.md`、`ux/cli-update.md`、`tasks.md`）
  - **风险**：全文仍把产品范围、D1–D12 和三层规则/契约变更授权写成「待用户决定 / 拟新增 / 受阻」，而真实用户已于 2026-12-19 作出全部决定并明确授权三层范围。按 `docs/documentation-workflow.md:490-496`，需求文档存在未决边界决定将直接阻止需求评审通过；同时导致下游架构、界面与任务门禁继续保留「若采纳 D11」「若只批准第 1 层」等过时条件分支，与实际授权状态失真。
  - **依据**：Beads `ad-v0-11-0-contract-assemble` 2026-12-20 04:27 评论（记录真实用户 2026-12-19 20:28 PST 决定：批准全部三层「检查、下载、替换」、授权修改项目运行规则与 `cli-design`/`cli-manual`、新增 `direct_app` 渠道并由用户在 App 内登记、其余十项全部按推荐采纳）；`docs/documentation-workflow.md:490-496`。
  - **建议修复**：将第 17、72、81 行与「需用户决定」一节改为「已定产品决策与授权边界」，逐条写明 D1–D12 与三层范围已按 2026-12-19 真实用户决定定稿（引用 Beads `ad-v0-11-0-contract-assemble`），不再保留「拟」「推荐方案待定」措辞；同时明确区分「产品决定与修约授权已给」与「具体规则/契约新条文仍须评审通过并生效后方可实施对应代码路径」。
  - 处置：OPEN

- **AU-R1-F2**｜严重度：P1
  - **位置**：`docs/topics/auto-update/requirements.md` 第 65、71–91 行（同步涉及 `architecture.md` 第 134–141、247–256 行与 `ux/desktop-update.md` 第 51、100–113 行）
  - **风险**：非目标（第 65 行）排除了「未登记所有权的程序（开发构建、验收副本、随手复制的 App）的任何更新行为」，矩阵（第 82 行）与 `architecture.md:254` 又规定无回执或非所有者为「无更新入口、零请求」；但这与已定决策「直装 App 在 App 内登记 `direct_app`」以及 `ux/desktop-update.md:51,100-113`（在 `unavailable` 下显示更新分组并提供「设为本机安装」按钮）直接冲突。若不区分「通过官方签名与公证、尚未登记的直装 App」与「开发/临时签名/非官方副本」，要么直装用户找不到登记入口，要么开发与验收副本暴露登记入口。此外，需求与架构均未定义直装 App 首次以非所有者打开 `~/.agentdeck-dev` 后，在 App 内完成 `direct_app` 登记时当前运行实例如何切换到 `~/.agentdeck` 并建立 `ownership.lock` 会话，且 `ux/desktop-update.md:111` 禁止的「下载文件夹」未写入需求第 86–88 行与架构第 141、251 行的不可自替换/不可登记条件。
  - **依据**：`docs/topics/auto-update/requirements.md:65,81-88`；`docs/topics/auto-update/architecture.md:134-141,247-256`；`docs/topics/auto-update/ux/desktop-update.md:51,100-113`；`apps/macos/AgentDeckApp/AgentDeckApp.swift:329-480` 与 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:366-420`（未登记 App 启动时绑定 `~/.agentdeck-dev` 且不持 `ownership.lock`）。
  - **建议修复**：在「非目标」与「渠道与更新所有权矩阵」中拆出「未登记的官方直装 App」与「开发构建/非官方或被其他安装占有的副本」：前者仅在设置中提供「登记为本机安装」入口（登记前仍严格零网络请求、无更新检查入口，且位于只读卷、App Translocation、不可写目录或 `~/Downloads` 时禁止登记）；后者维持「无更新与登记入口、零请求」。同步明确登记成功后的状态目录切换契约（例如由 App 提示或自动重启，以在 `~/.agentdeck` 上重新建立 `ownership.lock` 与全量视图）。
  - 处置：OPEN

- **AU-R1-F5（引用，全文见架构评审记录）**｜严重度：P1：本文第 99–118 行的网络与隐私边界未固化 GitHub 资产跳转的具体主机名单，且未区分 AgentDeck 初始请求无查询参数与 GitHub 签名跳转 URL 自带查询参数的差异；离线公证校验是否零外联同样未在设计期定案，阻塞需求与隐私边界通过。处置：OPEN
- **AU-R1-F6（引用，全文见架构评审记录）**｜严重度：P1：本文第 121–129 行的安全校验要求仅核对清单中的 `version`，未要求从已签名 bundle 交叉验证 `core_schema`/`minimum_macos`（导致无签名清单可绕过迁移前快照），且未说明 `direct_app` 登记的官方签名锚点。处置：OPEN
- **AU-R1-F9（引用，全文见架构评审记录）**｜严重度：P1：本文第 143–149、160–162 行要求在状态格式迁移前做本机快照并演练「旧版加快照恢复」，但缺少恢复命令、本机 `credential.key` 衔接与 `sessions_schema` 变化边界的需求约束。处置：OPEN

#### 🟡 建议改进

- **AU-R1-F3**｜严重度：P2
  - **位置**：`docs/topics/auto-update/requirements.md` 第 35、37–39、77–78 行（同步涉及 `ux/desktop-update.md` 第 48、61 行与 `ux/cli-update.md` 第 32、74、113 行）
  - **风险**：(1) 现状表第 35、37 行声称 `internal/installation/install.go` 的 `Register` 已具备替换 App 的锁内发布路径、「不需要另造一套文件替换」，但现行 `Register` 在同一排他锁内写完回执后立即删除旧 bundle（`os.RemoveAll(p.source)`），不支持锁内前置快照、不支持把旧 bundle 保留到新版启动确认后再删，且绑定清理清单协议；过度乐观的现状表述会掩盖第 3 层的实际改造范围。(2) Homebrew 升级命令写法跨文档不统一：本文第 77–78 行写 `brew upgrade --cask <token>` / `brew upgrade <formula>`，`ux/cli-update.md:32` 写 `brew update && brew upgrade kitdine/tap/agentdeck`，`ux/desktop-update.md:48,61` 未给出具体命令形态。
  - **依据**：`internal/installation/install.go:292-364`（第 356 行在返回前 `os.RemoveAll(p.source)`）；`docs/specs/cli-design.md:593`；`docs/specs/cli-manual.md:1707`。
  - **建议修复**：将现状表第 35、37 行修正为「现有 `preparePublication` 与 `swapPublicationPaths` 提供了同目录原子换名原语，但自更新不能直接复用会在锁内立即删除旧副本的 `Register`，须在 `internal/installation` 抽离保留旧副本的最小锁内发布原语」；同时在需求与两份界面文档中统一 Formula/Cask（含 RC）的 `brew` 升级命令格式。
  - 处置：OPEN

#### 🟢 优点

- 现状核对扎实：第 22–34 行关于无 `URLSession`/Sparkle、唯一 Go 外联点为 `internal/usage/price_update.go`、`.github/workflows/release.yml` 产物命名与 prerelease 规则、`scripts/package-macos-app.sh` 的 Developer ID/公证/staple、宿主与 Widget 沙盒边界、现有四个回执渠道与 `schema_ahead` 行为等事实均经代码与文档逐条核实属实。
- 边界与非目标清晰：明确拒绝 CLI 自我替换、拒绝代跑 `brew`、拒绝提权/LaunchAgent/后台静默安装/差量更新/Widget 入口，且明确把「首次打开状态」定为自动回退终点，避免了「安装成功即数据可降级」的错误推断。
- 验收边界完整映射版本契约 A10 与 A7，且限定在隔离安装与隔离状态上执行，未将系统辅助功能或 Tab 键盘导航列入验收。

#### 📝 总结

- **评审者与方法**：独立冷上下文评审 Worker（Antigravity harness，模型 Gemini 4 Neon，XHigh 档位）。通过只读核对版本契约、Beads 决定记录、现行规则/规范/发布工作流/安装与桌面源码，以及结构校验脚本完成本轮评审。
- **Reviewed state**：基线提交 `24b081e1ee789595abe661b077a5c3151a28bf27`（分支 `t3/auto-update-design`），全部五个未提交文档 blob 核对一致：
  - `docs/topics/auto-update/requirements.md`：`694fbc2a3b5c089400bce2286cd6dad14ab2a74c`
  - `docs/topics/auto-update/architecture.md`：`7c01bbe34ee3500e3e1730ca6806e1bd9c0213fa`
  - `docs/topics/auto-update/ux/desktop-update.md`：`79422054f9a38d19f35e21c4cf3c66b857ed51ec`
  - `docs/topics/auto-update/ux/cli-update.md`：`84b8a650ff161e8ffbf0420e10b7cfb59681ee16`
  - `docs/topics/auto-update/tasks.md`：`fb834f0b63bf65040dac069c42036ca6b6aeda98`
- **证据命令与退出码**：
  - `git hash-object` 核对 5 个文档 blob：退出码 `0`（全部一致）
  - `python3 scripts/check-docs.py`：退出码 `0`（`Document structural checks passed; no semantic PASS or CE gate is certified.`）
  - `bash scripts/check-topic-docs.sh auto-update`：退出码 `0`
  - `agentdeck-bd show ad-auto-update` 与 `show ad-v0-11-0-contract-assemble`（只读）：退出码 `0`
- **未覆盖范围**：本轮为设计文档只读评审，未运行 Go/Xcode 测试套件，未构建或签名 App，未发起真实网络更新请求，未执行 `brew` 或真实安装/替换演练；所对照的 T4 进程交接协议仍为未过评草稿。

## Round 2 — 2026-12-19

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 严重问题

- **AU-R1-F6（引用，P1）**。`docs/topics/auto-update/requirements.md:29-35` 禁止抢占 Cask，但登记时仍可能把不可见的 Cask 安装判作直装。详见架构复评。处置：OPEN
- **AU-R1-F9（引用，P1）**。`docs/topics/auto-update/requirements.md:53-54,75` 要求旧版在保留活动状态时恢复，缺少符合所有权守卫的快照与原密钥读取路径。详见架构复评。处置：OPEN
- **AU-R2-F2（P1）**。位置：`docs/topics/auto-update/requirements.md:73-76`、`docs/topics/auto-update/tasks.md:141`、`docs/topics/auto-update/architecture.md:128,158`。
  - 场景与风险：隔离替身通过全部换包与重启检查，但没有可验证同路径 Widget 注册与时间线的签名测试环境。当前把这些检查放在 A7 段并允许单列未覆盖，单专题仍可能据此报 A10 通过。
  - 依据：已过评的 `docs/topics/helper-resident-service/architecture.md:85` H10 明定注册及时间线未证实不得判 A10 通过。`docs/topics/v0-11-0-contract/tasks.md:73,76` 分列运行交接和更新回退，二者证据不能互代。
  - 建议修复：允许单专题先交替身结果，明确同路径隔离签名候选的注册与有效发布后时间线重载证据是 A10 通过条件。缺条件时保留 A10 未验证，装配后可补证。登录项和 App Group 仍按既定范围记录。
  - 处置：OPEN

#### 建议改进

- **AU-R2-F1（P2）**。位置：`docs/topics/auto-update/requirements.md:23-33,62-65`、`docs/topics/auto-update/ux/desktop-update.md:28-34`、`docs/topics/auto-update/ux/cli-update.md:36`。
  - 场景与风险：用户通过 Homebrew 安装 RC，同号稳定版已发布，RC 包未再更新。界面显示发现稳定版，下一步却给出升级原 RC 包的命令。用户即使一直重试也无法由该命令获得所示稳定版，另有新 RC 时还可能装入另一版本。
  - 依据：`.github/workflows/release.yml:133-142,328-337` 分别选择稳定与 RC 的 Formula 和 Cask，`scripts/render-homebrew-cask.sh:18-23` 还声明两种 Cask 互斥。`prototype/src/autoUpdate.js:86-95,124-138` 把 RC 命令直接绑定到稳定版检查结果。单说 Tap 有延迟不能解释分轨发布。
  - 建议修复：保留只发现稳定版、只提示原渠道的决定。为 RC 明确提示原命令只更新 RC，稳定版信息指向发布页，文本、JSON 和桌面不把该命令承诺为获取所示稳定版的动作。覆盖同号转正式且 RC 无更新的情形。
  - 处置：OPEN

#### 优点

三层范围、登记入口、默认关闭、逐次确认和按层修约条件已经分清。网络表明确下载前重查与取消行为，状态恢复也区分了程序回退和数据回退。

#### 总结

- 评审者与方法：同一 Codex harness 的全新冷会话，GPT-6.3 Astra（xhigh），与修复者 GPT-6.2 Sol 不同模型。只读复评上轮发现与修订增量。指定工作树无 CodeGraph 索引，按契约、定向源码和标本核对。对照版本契约 T6、A7、A10 与 T4 H10，复核发布分轨和安装所有权。恢复权限及联合验收条件尚未闭合。
- Reviewed state：`t3/auto-update-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27` 加未提交的 `docs/topics/auto-update/requirements.md` blob `ad23a59f1ec5db30ea779426e688e155527ac6c8`。
- 证据命令与退出码：`git hash-object` 核对五份文档与标本清单，均匹配，退出 0。`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`make check-whitespace`、`git diff --check` 均退出 0。`node --test prototype/src/autoUpdate.test.js` 退出 0（3/3）。`node prototype/tools/auto-update-specimens.mjs --check` 退出 0（通过 Node 预加载仅把浏览器临时目录重定向到授权暂存区，使用现有离线单文件，21/21 复渲字节及清单一致）。
- 未覆盖范围：未跑 Go、Xcode、Homebrew 操作或外部下载，未访问真实安装、用户状态或 App Group。未实测签名票据、联网、替换和恢复，未执行 A7、A10 或 CEv1 门禁。

#### 上轮发现处置

- AU-R1-F1 CLOSED。`docs/topics/auto-update/requirements.md:11-13,56-71` 已记录真实用户决定，分层修约生效仍是实施前提。
- AU-R1-F2 CLOSED。`docs/topics/auto-update/requirements.md:29-35` 与 `docs/topics/auto-update/ux/desktop-update.md:58-70` 分开合格未登记和无资格副本，明确下载目录禁入、旧实例隔离及重启切根。
- AU-R1-F3 CLOSED。`docs/topics/auto-update/requirements.md:17,33` 明确旧副本清理限制并统一四种命令。`internal/installation/install.go:423-454` 与 `prototype/src/autoUpdate.js:4-9` 相符。分轨提示另见 AU-R2-F1。
- AU-R1-F5 CLOSED。`docs/topics/auto-update/requirements.md:39-47` 与 `docs/topics/auto-update/architecture.md:63-70,75-84` 固定两主机、跳数、签名查询、离线校验和元组变化拒绝。
- AU-R1-F6 OPEN。`docs/topics/auto-update/requirements.md:35,51-52` 已补官方身份和签名元数据，`docs/topics/auto-update/architecture.md:57-58` 未闭合丢失回执时的 Cask 排除。
- AU-R1-F9 OPEN。`docs/topics/auto-update/requirements.md:54` 已说明权限、双 schema 与恢复目标，但 `docs/topics/auto-update/architecture.md:152-154` 仍欠读取受保护源的授权路径。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **AU-R1-F6（P1，引用）**。`docs/topics/auto-update/requirements.md:29-35` 将官方直装签名作为必要证据。用户手工覆盖旧 Cask 目标后，签名不能证明该路径已经脱离托管。场景和修复见架构复评。处置：OPEN
- **AU-R3-F1（P1，引用）**。`docs/topics/auto-update/requirements.md:19,35,53-54,75` 未限定可替换的共享安装。另一账号可在提交前使用换入版迁移自己的数据库，回换后该账号缺少本次更新前快照。详见架构复评。处置：OPEN

#### 🟡 建议改进

将“本机登记”明确到安装账号与物理目标两层。共享位置若不能证明替换期间所有受影响账号都受保护，应在换包前停止，并保留原渠道升级指引。

#### 🟢 优点

- `docs/topics/auto-update/requirements.md:25-33,41-47` 把发现稳定版、安装轨道和出站授权分别说明，同号 RC 的行动明确。
- `docs/topics/auto-update/requirements.md:51-54,75-76` 区分换包、状态兼容与恢复，保留了签名候选的系统实证门槛。

#### 📝 总结

三层产品决定无需重议。共享目标上的换包权限和状态保护仍需补齐。`docs/topics/v0-11-0-contract/tasks.md:38,49,56-57,73,76` 要求 T6 明确所有权并与 T4 联验，未指定新增一种面向 Cask 的发布资产。

- 评审者与方法：同一 Codex harness 全新冷会话，`gpt-6.3-astra`，`xhigh`，与修复者 `gpt-6.2-sol` 不同模型。独立只读复核，对照渠道矩阵、发布产物、按账号选根的实现、版本契约与 T4 的 H10。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/auto-update/requirements.md` blob `2c4bd15ad74acaeba40efcbdd2e77cbdb36725c8`。
- 证据：`git hash-object` 核对五份文档及清单、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`git diff --check` 均退出 0。后者仅覆盖已跟踪差异。
- 未覆盖：未运行 Go、Xcode、Homebrew、发布签名或公证流程，未接触真实安装、状态或 App Group。未执行原生 A7、A10，结构检查与网页标本均不证明系统行为。

#### 上轮发现处置

- AU-R1-F6 OPEN。`docs/topics/auto-update/requirements.md:35` 与 `docs/topics/auto-update/architecture.md:58-60` 已拒绝原装托管包与无标记旧包，仍未排除已被手动覆盖的托管路径。
- AU-R1-F9 CLOSED。`docs/topics/auto-update/requirements.md:54`、`docs/topics/auto-update/architecture.md:155-157` 由现任所有者在共享会话内读取快照和原密钥，旧版仅打开独立恢复目标。
- AU-R2-F1 CLOSED。`docs/topics/auto-update/requirements.md:25-33` 将 RC 命令限于离线状态，发现稳定版只指向官方发布页。
- AU-R2-F2 CLOSED。`docs/topics/auto-update/requirements.md:75-76`、`docs/topics/auto-update/tasks.md:141` 对齐 `docs/topics/helper-resident-service/architecture.md:85`。缺少真实同路径注册或有效发布后的时间线重载，A10 保持未验证。

## Round 4 — 2026-12-20

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **AU-R4-F1（P1，新增，OPEN）**。位置为 `docs/topics/auto-update/requirements.md:35-39,79-80`。从普通官方 App 在设置中登记就会保留原 App 并新建同标识副本。私有副本升级后，用户从原 Finder 路径打开旧版，旧版仍能参与系统注册和共享快照发布。该风险覆盖正常登记。
  - `apps/macos/AgentDeckApp/AgentDeckApp.swift:382-397,466-485` 的 Release 启动使用生产快照存储并按自身路径登记 Widget。`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:3565-3600` 的成功刷新会发布。隔离数据库根不能限制这些入口。旧版可改写用户看到的快照，升级后的 Widget 可能仍对应旧构建。
  - 要求登记完成后只有一个可服务的正式宿主。明确旧路径重开、登录启动、扩展唯一归属、App Group 写入者和失败恢复，纳入 A10。手动来源可由用户明确迁移，疑似托管来源保持原样，先解决原渠道归属再激活新安装。
- **AU-R4-F2（P1，新增，OPEN）**。位置为 `docs/topics/auto-update/requirements.md:29-39,79` 和 `docs/topics/auto-update/architecture.md:48,77`。旧 Cask 前缀重新可用后，同账号在直装退出时重装仍由 tap 分发的 v0.10.0，旧 postflight 可覆盖新登记的唯一回执。新直装随后失去真实根、更新和恢复资格。
  - `internal/installation/receipt.go:37-45` 只接受四个旧值。`internal/installation/install.go:237-257,403-420` 对无效渠道读不到现任所有者，取得排他锁后可直接登记。稳定版发布和 tap 更新有时间差，见需求第 33 行。详见架构复评的版本比对。
  - 将“旧安装器不能无确认改写有效直装归属”纳入验收，定义跨版本占位和明确迁移。保留用户所选的 `direct_app` 及 App 内登记。

#### 🟡 建议改进

上述两项可共用同一组验收步骤。先从设置登记和升级，再从旧路径启动，最后验证旧渠道重装前后唯一所有者、扩展路径和快照内容。

#### 🟢 优点

- 第 11–19、41–58、60–75 行保留三层功能及 D1–D12，自动检查默认关闭，下载与替换分别确认。第 35–39 行把官方身份和目标托管分开。
- 第 79–80 行保留 T4 交接、跨账号拒绝、真实签名与 Widget 时间线条件。共用签名 App，原包产物与公证次数没有增加。

#### 📝 总结

原位误换和跨账号换包已有边界。登记会留下两个同标识宿主，旧安装器仍能改写新回执。两项都影响用户能否继续使用已登记的版本，需求暂不通过。

- 评审者与方法为 Codex 独立冷会话 `gpt-6.3-astra`，`xhigh`。只读复核本文件、相关设计及上轮发现，对照仓库现行实现和分发脚本、Homebrew 源码与 Caskroom 元数据、T4 `c55b80c3` 和版本契约 `4da08cdd`。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/auto-update/requirements.md` blob `1682109a0632401f0dcd9559ca02eceb5b09d479`，`prototype/specimens/auto-update/manifest.json` blob `8fa0cd5c2fd45967c213810a592ee30632c7add2`。
- `git hash-object` 核对六项均匹配。`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`git diff --check` 均退出 0。候选为未跟踪文件，最后一项只检查已跟踪差异。
- `node --test prototype/src/autoUpdate.test.js` 通过 7/7，`node prototype/tools/auto-update-specimens.mjs --check` 复渲 29/29 与清单和 PNG 一致，均退出 0。
- 未运行产品测试、Homebrew 操作、签名或公证，未访问真实状态、App Group 或运行中的安装。未执行原生 A7、A10。未写 Beads 或 CEv1。

#### 上轮发现处置

- AU-R1-F6 CLOSED。第 35–37、79 行按目的地保护手工覆盖的 Cask，无法追溯也不在原位换包。新副本的系统归属及旧安装器兼容性另列 AU-R4-F1、AU-R4-F2。
- AU-R3-F1 CLOSED。第 37、79 行仅允许独占私有目标，共享包禁止替换，覆盖双账号反例。
- AU-R1-F9 CLOSED。第 58 行保留现任 helper 受守卫访问和异地旧版显式恢复。
- AU-R2-F1 CLOSED。第 25–33 行维持 RC 发现稳定版仅指发布页。
- AU-R2-F2 CLOSED。第 80 行维持真机同路径 Widget 注册和时间线实际重载两项门槛。

## Round 5 — 2026-12-20

### 📋 需求复评

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **AU-R5-F1（P1，OPEN）** 公共 App 的独占写入不能阻止其他账号在确认前迁移自己的库。位置 `architecture.md:71–74,173–177`、`requirements.md:29,37,59,81`、`ux/desktop-update.md:65`、`tasks.md:119,139,149`。
  - 场景。一台 Mac 有管理员 A 和标准用户 B。A 放入的 `/Applications/AgentDeck.app` 满足文档的独占写入条件，两人先后在自己的账号登记同一路径。A 换包后、发放 `proceed` 前，B 用 Finder 以普通启动打开新版。B 的回执、锁、日志与保持记录均在 B 的账号目录，A 的排他不约束 B。若 B 的启动触发格式迁移而 A 随后换回，B 面对旧 App 和升级后的库，且没有本次更新前快照。
  - 依据。本机只读 `stat` 见 `/Applications` 为 `root:admin 0775`。写入权限与遍历、执行权限不同。现行 `internal/installation/installation.go:33–45,60–88` 按系统账号读回执。T4 `c55b80c3` 的 H2/H3 绑定账号所有权，不为另一账号提供门闩。任务 15 当前只断言“两账号共享目录拒绝”与“账号独占目标另一账号无法加入”，遗漏公共目录仅 A 可写但 B 可启动的交集。
  - 修复建议。替换准入须证明更新窗口内其他账号无法执行目标，或提供在任何账号选根、登记及启动副作用前生效的目标级交接门闩。增加一个管理员和一个标准用户都登记同路径的原生用例，在 `swap_intent` 后暂停，验证 B 不能迁移、写快照或接管；同步资格说明与拒绝状态。

- **AU-R5-F2（P1，OPEN）** 旧源码 App 安装器可在同路径改写 `local_app` 占位回执。位置 `requirements.md:39,82`、`architecture.md:73,78,86`、`tasks.md:119–123,149`。
  - 场景。用户在 `APPDIR/AgentDeck.app` 原地登记后正常退出。用户运行 v0.10.0 的源码 App 安装器，以 `FORCE=1` 确认覆盖已有文件，未设置 `TAKEOVER=1`。安装脚本接受已存在的目标并将同一路径、同一 `local_app` 渠道交给 `Register`。旧版允许这次登记、发布旧 App 并产生新安装 id，原直装记录失配。若此时已升级数据格式，旧 App 还会被旧版按现任路径放进真实根的选根流程。
  - 依据。`v0.10.0:scripts/install-local-app.sh:93–123` 分开传递文件覆盖和所有权接管。`v0.10.0:internal/installation/install.go:403–443` 对同 executable、同 channel 的请求不检查 takeover，随后发布并写新 id。`v0.10.0:internal/installation/installation.go:78–88` 按物理 helper 路径决定现任身份。
  - 修复建议。撤回旧源码安装器统一拒绝的断言。修订磁盘兼容契约并在隔离账号重放同路径、有覆盖确认但无所有权接管的真实脚本。若固定旧版无法保护该组合，先确定并记录兼容边界，明确旧程序及旧格式接管后的恢复规则。

- **AU-R5-F3（P1，OPEN）** 旧 Cask 同槽强制安装失败后，重试可取得现任回执。位置 `requirements.md:39,82`、`architecture.md:82–89,93–99`、`tasks.md:121,149`。
  - 场景。直装已登记在旧 Cask 的目标槽位。退出后发起 v0.10.0 Cask 同槽强制安装。Homebrew 先删除原 bundle，再移入旧包；首轮 postflight 看到旧回执仍指向有 helper 的槽位，因渠道不同返回 `owned_by_other`。新装回滚移除已放入的包，原直装不会凭空恢复。用户在任一正常 Cask 目标重试时，若直装回执所指的 helper 仍缺失且这次安装在不同槽位，旧版把现任视为缺失，即可在无 takeover 时写入 Cask 回执。若同槽重试，旧 helper 重新出现在原路径，按原渠道仍会拒绝。
  - 依据。本机只读 Homebrew 源码 `72d39354ba` 的 `cask/artifact/moved.rb:90–147,201–232` 和 `cask/installer.rb:362–392` 显示先覆盖、后 postflight、再反向移除。`v0.10.0:internal/installation/install.go:246–257,403–420` 对 `Lstat` 缺失返回 `receipt_missing`。`--adopt` 另有版本／构建比对，版本不同时不会进 postflight，成功采用的工件在当前回滚循环会跳过。另见 Cask 模板第 95、122–127、162–167 行，卸载脚本精确比对扩展路径，`quit` 与可选 zap 另有按标识退出及 App Group 清理作用。
  - 修复建议。分别写清普通同槽、adopt 资格、force 后回滚、原槽缺失后重试、Cask 卸载及恢复的边界。明确现任文件消失时兼容承诺的适用条件和可执行恢复路径，隔离验收两次操作、原包和两份记录变化。

- **AU-R5-F4（P1，OPEN）** 维护保持解除后，同账号常规启动可与确认子进程同时进入发布。位置 `architecture.md:176–177,190–197`、`requirements.md:19,59`、`tasks.md:137–139,149`。
  - 场景。更新器已持久写 `commit`，按协议先解锁、解除保持，再发送 `proceed`。此时确认子进程停在创建 `NSApplication` 和 delegate 之前。用户在该窗口打开原位 App，或在放行后显式再开同一路径的新实例。常规启动看到已确认版本，获共享锁且可继续。确认子进程收到 `proceed` 后也可获共享锁，两者所发快照及 PlugInKit 调用都通过当前文档的“原路径、有效回执、共享会话”判据。
  - 依据。`architecture.md:176,187,192` 没有独占的宿主租约。T4 H2 的 `LOCK_SH` 允许并发。现行 `AgentDeckApp.swift:259–272,382–397,466–485` 在正常 Release 启动时构建共享发布器并注册扩展，`EmbeddedHelperRunner.swift:3565–3600` 的代次在实例内比较。macOS `open(1)` 明确允许启动额外实例。
  - 修复建议。给桌面宿主单独的、贯穿常规启动与确认启动的互斥准入，交接成功、提交后放行丢失与回退都以单一实际发布者为判据。保留 CLI 共享所有权，定点暂停在解除保持和发放 `proceed` 之间注入第二次启动，同时核对停机与失败恢复。

- **AU-R5-F5（P1，OPEN）** 旧 helper 使用临时 `HOME` 仍会访问真实账号回执。位置 `tasks.md:79–81,121–123,149`、`requirements.md:82–84`。
  - 场景。开发者按任务 12 从 v0.10.0 归档用 `-mod=vendor` 构建正式 helper，只把 `HOME` 指向临时目录后执行 `install register` 或 `claim`。旧 helper 以当前 UID 查询系统账号目录并取得真实所有权锁。测试可读取或变更真实回执，也可能因真实机现任存在而虚假通过。
  - 依据。`v0.10.0:internal/installation/installation.go:33–45` 用 `platform.RealAccountHome`，`v0.10.0:internal/platform/state.go:72–83` 从 OS 取用户目录。`v0.10.0:cmd/agentdeck/ownership.go:26–29` 对 install 跳过普通选根。该 tag 自带 `resolver_acceptance.go:1–24` 构建隔离入口，现行 `scripts/test-install.sh:4–8,52–61` 在执行前检查标记。
  - 修复建议。写明正式旧产物只能在独立 OS 账号或 VM 运行。临时目录方案复用该 tag 的 `agentdeck_acceptance` 构建和固定账号目录，设符号与实际位置前置断言，旧 Cask 子进程传其专用环境，失败立即中止。分别记录旧业务逻辑的带隔离构建与真实正式产物证据。

#### 🟡 建议改进

- **AU-R5-F6（P2，OPEN）** `.noindex` 与事务结束后抽样无法证明系统从未发现暂存 App。位置 `architecture.md:136,173–175,190–197`、`requirements.md:59,82`、`ux/desktop-update.md:75–77`、`tasks.md:133,139,149`。
  - 场景。已验证候选可因「稍后」跨重启保留，换包后旧 App 也可因确认失败或程序中断在同级私有目录中停留。该目录以当前登录用户身份可遍历。Finder 在用户进入含该 App 的目录时可能让 Launch Services 发现应用，PlugInKit 也有独立自动发现。提交或回退清理后的路径抽样可以通过，却遗漏过渡期间的登记或错路径选择。
  - 依据。Apple 的《Launch Services Concepts》写明 Finder 导航到含 App 的文件夹会让 Launch Services 注册应用，SDK `LSInfo.h` 的 `LSRegisterURL` 也按具体 URL 注册。macOS `pluginkit(8)` 说明 `-a` 能登记自动发现不合格的精确路径，注册表另有自动发现。`.noindex` 是 Spotlight 的索引约定。基线普通 Release App 主动 `pluginkit -a`，命令本身不以目录名过滤。 [Apple Launch Services Concepts](https://developer.apple.com/library/archive/documentation/Carbon/Conceptual/LaunchServicesConcepts/LSCConcepts/LSCConcepts.html)
  - 修复建议。把“不由更新器主动启动或登记”与系统发现分开。确定防止临时包参与发布、登录和扩展接管的机制，使用隔离签名候选执行跨冷启动和目录发现的时序验证，在交换后、提交前、回退前以 `-A -D` 等路径级观察核对。证据不足时缩限保证。

- **AU-R5-F7（P2，OPEN）** 登记中断或记录丢失后，所有权与更新资格没有逐态定义。位置 `requirements.md:29–41,51,81`、`architecture.md:54,72–73,178,182–188`、`ux/desktop-update.md:61–75,79–92`、`tasks.md:119,133,143–149`。
  - 场景。首次登记已经原子写入 `direct-app.json`，回执尚未写入便中断。此时没有有效现任，文档却同时规定“零更新请求，可重新登记”和“按普通 local_app 只提示”。另一个可达状态是合法直装的配套文件因恢复旧账号文件而丢失，v1 回执仍有效。稳定运行时降级只提示没有问题，若同时存在未提交换包事务，固定助手却要求两份记录齐全，只靠优先级描述无法决定用户应怎样恢复。
  - 依据。`architecture.md:54,72–73,178,188` 分别定义零请求、两次独立提交、缺失降级与恢复拒绝。旧版 `receipt.go:56–117` 只读 `installation.json`。核对的旧卸载入口不删除 `direct-app.json`，正常老版本安装不会主动删它。旧版写新安装 id、用户恢复账号文件或第一次登记中断仍产生缺失或不匹配。
  - 修复建议。给有效同路径 `local_app`、无有效回执、其它渠道或路径、事务未确认四类分别定义本地状态、联网许可、登记重试／修复以及人工恢复。只在确有匹配有效 `local_app` 时保留其原渠道和提示权。为无回执中断、提交后记录丢失、未提交换包时记录丢失增加独立验收。

- **AU-R5-F8（P2，OPEN）** 历史 Homebrew 线索被当成当前托管，失联索引也有相互矛盾的规则。位置 `architecture.md:58–71,95–98`、`requirements.md:35–37`、`ux/desktop-update.md:63–65`、`tasks.md:73,119`。
  - 场景。用户在原槽保留或正常迁移旧 Cask，将同一签名 App 复制到自己的 `~/Applications` 并保留扩展属性。新位置没有匹配回执、当前反链或配置，却只因 `Homebrew Cask` 隔离代理被认定由 brew 托管。另一情形是旧前缀卸载或暂时未挂载，原 App 槽留有 postflight 索引，重新检测在架构第 61、96 行与任务 12 可得到相反结果。
  - 依据。Homebrew `extend/os/mac/cask/quarantine.rb:78–91` 标记的是下载来源，`cask/quarantine.rb:104–139` 传播扩展属性，没有记录目的槽。托管槽来自 `cask/artifact/moved.rb:177–180` 的反链和 `cask/installer.rb:362–370`、`cask/config.rb:218–241` 的最终配置。架构第 61 行保护陈旧线索，残余表第 96 行允许缺活跃记录时登记，任务 12 一律把索引陈旧归于无法判定。
  - 修复建议。把属性与候选前缀作为来源线索，托管结论由有效槽位关联支持。分别处理证实已卸载、前缀不可访问、未完成事务和旧标记已复制到脱离管理的位置。测试属性保留的异槽拷贝、过时记录及暂不可达前缀；对无法取证的状态沿用已定产品分支。

- **AU-R5-F9（P2，OPEN）** 写入主体枚举漏掉非本机目录用户。位置 `architecture.md:71,173–175`、`requirements.md:29,37,81`、`tasks.md:119,133,139`。
  - 场景。一台接入目录服务的 Mac 把 App 放在具有共享组写权限的同卷目录，本地安装账号和一个未出现在本机节点中的网络账号直接具有该组权限。按稿只枚举本机节点 UID ≥ 501，结果可能只计入本账号，第二个可修改目标的主体未被查询。用相同规则重核多次也不会发现该差异。
  - 依据。macOS `mbr_check_membership(3)` 验证给定用户 UUID 与组 UUID 的关系，本身不枚举主体。组信息由 `opendirectoryd` 管理。当前规则的保守拒绝只覆盖无法枚举的嵌套组，也没有规定本机 UID 小于 501 的有效账号、共享主组或目录服务查询不可知时如何处理。`fstat` 不返回完整 ACL 或主体集合。
  - 修复建议。明确由目标描述符读取 ACL 并为祖先、父目录和 bundle 树评估实际权限。凡无法证实组权限只授给允许主体均拒绝替换，纳入非本机组成员、直接 ACL、权限改变和单管理员正例。

#### 🟢 优点

第 11–37、43–53 行保留默认关闭、稳定版发现、显式下载、显式替换，同一 ZIP/DMG 与签名公证链。发布所需稳定版清单是共有的发现元数据。已登记直装有可达的三层路径，无法替换才单独给发布页。登记没有另建正式副本。

#### 📝 总结

三层范围、同一签名 App 和原地更新方向完整。设计不能证明确认前的跨账号迁移被阻止、同账号只有一个发布者，也不能承诺每一条 v0.10.0 安装路径都保留直装所有者。A10 对旧程序和系统登记的要求需采用可安全复现的验收条件。

规格范围内的两项待确认产品取舍按候选核对，未将“未登记且归属不明时隐藏”或“异卷只提示”的取舍列为问题。第 81 行的验收应为不同登记状态各给一例，以免把两条表格规则互换。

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

- AU-R4-F1 的永久并存路径已关闭。第 37、41、59 行保留原位置，登记重开同一路径。单一有效宿主及确认中的系统发现承诺仍由 AU-R5-F1、F4、F6 承接。
- AU-R4-F2 的异槽旧 Cask 忽略新渠道值路径已关闭，旧版接受 `local_app`。第 39 行的通用不接管保证仍有反例，见 AU-R5-F2、F3。
- AU-R3-F1 回退。第 37 行只限制可写入者，对其他账号可执行的情况没有边界，见 AU-R5-F1。
- AU-R1-F6 对有可读活跃 Caskroom 证据的手工覆盖仍成立。原位手动误判及陈旧索引边界需按 AU-R5-F8 收敛。AU-R1-F1、F2、F3、F5、F9 与 AU-R2-F1、F2 的已定范围、受控网络、备用恢复、RC 及真实 H10 条件保留。

## Round 6 — 2026-12-20

### 📋 自动更新需求独立评审

📊 评分 6.5/10

✅ 结论

Verdict: FAIL
Completion gate: NOT_VERIFIED

- Reviewer / Method — T3 Code · Codex · gpt-6.3-astra · high，冷上下文只读设计评审。以产品决定和调研为基线，逐项核对 Sparkle 2.11.0、版本契约 T6/A7/A10、运行规则、CLI 设计、手册与架构。
- Reviewed state — HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/auto-update/requirements.md`，Git blob `0820add945e6e952cde4d3bd8fe0975194fc0db2`。
- Evidence — `git hash-object` 与指定值一致。Python 3.14 执行 `scripts/check-docs.py` 通过，`bash scripts/check-topic-docs.sh auto-update`、`make check-whitespace` 和 `git diff --check` 未报告问题。仅评本次改写，未做真实安装、联网更新或 CEv1 验证。

#### 🔴 必须修复

**AU-R6-F1 P1 · 开放**　requirements.md:19、36、52、64、80、88 — 混淆了更新包签名、feed 签名和身份轮换。

- 新建 feed 且不设 `SURequireSignedFeed`（architecture.md:23）时，[ArchiveItem.swift:249–253](https://github.com/sparkle-project/Sparkle/blob/2.11.0/generate_appcast/ArchiveItem.swift#L249-L253) 和 [FeedXML.swift:295–315、663–666](https://github.com/sparkle-project/Sparkle/blob/2.11.0/generate_appcast/FeedXML.swift#L295-L315) 不会按第 19 行所写签署 XML。`enclosure` 的 EdDSA 签名保护 ZIP。普通整包路径允许在另一条信任链有效时轮换身份，见 [SUUpdateValidator.m:329–374](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUUpdateValidator.m#L329-L374)。不能按“与旧身份不符即拒绝”验收。
- 💡 按既定范围统一写“发布含已签名 ZIP 的 appcast”，明确 XML 签名状态。A10 用公钥不变而 ZIP 签名无效、ZIP 签名有效而内部代码签名损坏两例分别证明拒绝。有效轮换与损坏分开，不加自研校验。

**AU-R6-F2 P1 · 开放**　requirements.md:53、76、82–95 — A10 改写丢掉了原契约的请求范围、关闭行为与替换失败恢复验证。

- 版本契约 tasks.md:57、76 要求核对请求、关闭及失败后可恢复。仅看到询问窗、通过一次定时检查和一次断网测试，无法证明拒绝或关闭后没有自动请求，也证明不了安装失败后可再运行。C1 只写生产 GitHub 请求，未分清临时验收构建与无更新器的普通自动化测试。
- 💡 在 A10 恢复可观察判据。用干净偏好和隔离服务记录首启、答复前、拒绝、再次关闭后的自动请求为零，手动触发、同意后的请求类型和参数符合 C1，默认不自动取包、不附系统画像。补一次可控安装失败后旧版可用或按原渠道恢复、再次更新成功的验证。把验收专用 feed 与生产配置分开。公证与 staple 验收对象写成 ZIP 内的 App，依据为 `scripts/package-macos-app.sh` 第 6、8 步。

#### 🟡 其他待修复项

**AU-R6-F3 P2 · 开放**　requirements.md:38、47、63、67 — 有几项超出了标准行为能保证的范围。

- [SUPlainInstaller.m:235–311](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Autoupdate/SUPlainInstaller.m#L235-L311) 在原子交换失败后也进入移包分支，此时旧包仍可能需要恢复。[SUHost.m:189–198](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUHost.m#L189-L198) 看只读挂载标志，不能推为对所有 DMG 的来源判断。未找到中断下载一定留在安装缓存的保证。SUUpdateValidator.m:283–286 还明确允许最低限度的 ad-hoc 签名，不能用签名种类推导本地构建绝不可能通过。
- 💡 只承诺最终安装结果和恢复办法，写清原子交换失败可转入非原子路径，限定只读 DMG，删除缓存驻留保证。用项目分发策略解释本地构建不启动更新器。

**AU-R6-F4 P3 · 开放**　requirements.md:80–84 — C6 遗漏了现行禁止条文的标题行，C5 的所有权修订范围也应写清。

- `docs/specs/cli-manual.md:1513` 即“没有更新检查”开头，按 1514–1518 修改会留下反向声明。`docs/specs/cli-design.md:633–643` 说明 Homebrew 管理 App 替换及 postflight 锁语义。Sparkle 同路径替换不执行 postflight，C5 仅提版本滞后，容易误读为也会重登。
- 💡 C6 改为 1513–1518，保留既有第三方客户端联网说明。C5 分开说明 Homebrew 操作与应用内更新的替换、登记责任。第 84 行不要把所有必要变更概括为两处。

#### 🟢 优点

三层范围及排除项明确，未重建目录、账号数或来源资格判断。C1–C4 的现行要点与运行规则、CLI 设计第 138、3208、3245、4974 行吻合。C7 如实引用了需要取代的渠道及所有权条件。

#### 📝 总结

建议保留标准更新流程，先修订以上声明和验收判据。C1–C7 是否批准由主控与产品负责人处理。A7 保持原文可行，前提是 T4/T6 对更新退出和 CLI 可用性的表述统一。

#### 下一步指令

修复：auto-update / reviews/requirements.md / AU-R6-F1, AU-R6-F2, AU-R6-F3, AU-R6-F4

## Round 7 — 2026-12-20

## 📋 自动更新需求复评

📊 评分 7.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 🔴 必须修复

**AU-R6-F1 · P1 · OPEN** — `docs/topics/auto-update/requirements.md:36,64`

- 已区分 ZIP 的 EdDSA 签名与未签名 XML，A10 也有两个分别可观察的拒绝用例。剩余问题是第 36 行把「新公钥与签名不匹配」写成无条件拒绝。默认整包路径对归档先用已安装 App 的公钥验证。只有旧公钥验不过且新版带有公钥时，才另用新版公钥校验 ZIP。在代码签名保持有效并承担轮换信任的路径上，新公钥必须与归档签名匹配。第 64 行所列的两个 A10 拒绝场景本身成立。[Sparkle 2.11.0 — SUUpdateValidator.m](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUUpdateValidator.m#L329-L374)
- 💡 把同一 ZIP 签名针对已安装公钥的验证、代码签名身份验证和新公钥的条件性验证写清。保留已写好的两个 A10 拒绝用例，沿用 Sparkle 的判断。

**AU-R7-F1 · P1 · 新发现** — `docs/topics/auto-update/requirements.md:53,76,84–88`，入口见 `docs/topics/auto-update/ux/desktop-update.md:17,35,53`

- 本次复评的批准口径是收到 Sparkle 标准询问或设置开关的同意前零请求。C1 放行「手动检查随时可用」，原型的首次安装关闭态亦显示手动检查按钮可用。首次启动尚未展示 Sparkle 询问时点击该入口，标准 `checkForUpdates` 可以启动用户发起的请求。A10 允许手动触发，但未说明是否可以在新用户尚未授权或已经拒绝后发起。实现可符合现稿并违反已给定的授权边界。[Sparkle 2.11.0 — SPUUpdater.m](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L712-L755)
- 💡 让主控按批准口径明确手动入口的许可边界。若批准一次性手动操作本身作为明确同意，在 C1 和 A10 写清它的效力及其与持续自动检查许可的关系；若授权方式仍限定为询问或设置，在两处入口及验收中贯彻该前提。

### 🟡 其他发现

无。

### 🟢 已关闭

| Round 6 | 处置与依据 |
| --- | --- |
| AU-R6-F2 | CLOSED。第 76、88、94–97 行区分生产、隔离验收和普通测试，恢复许可与关闭期间的请求断言、默认无包下载、两个签名失败、安装失败后的恢复与再次更新、退出时安装的 Widget 检查，以及最终 ZIP 内 App 的公证与 staple、T4 退出和数据兼容。手动操作的授权解释见 AU-R7-F1，具体取证限制见任务稿。 |
| AU-R6-F3 | CLOSED。第 38、47、63、67 行将 DMG 限定为只读挂载，删除中断下载缓存保证，按项目分发配置排除本地构建，写明原子交换失败后可走非原子路径、尝试移回及原渠道恢复。[Sparkle 2.11.0 — SPUBasicUpdateDriver.m](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUBasicUpdateDriver.m#L69-L84) · [SUPlainInstaller.m](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Autoupdate/SUPlainInstaller.m#L235-L312) |
| AU-R6-F4 | CLOSED。第 80–84 行说清 Cask 与 Sparkle 的替换和登记责任，C6 纳入手册第 1513 行并保留配额探测说明，C1–C7 仍待授权和评审生效。 |

### 📝 评审摘要

- 评审者为 T3 Code / Codex / `gpt-6.2-sol` / `xhigh`。方法为独立冷上下文文档复评，对照 Round 6、现行 v0.11.0 契约、Sparkle 2.11.0 官方文档与标签源码。
- 已核对候选 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，本文 blob `9f6954fb6360a526fb423b67508107903c2fbfb7`。开关初值、第二次启动询问、24 小时默认间隔、标准窗口、系统权限及回退说明与所选框架行为一致。非原子路径缺失窗口和单一稳定 feed 的已接受 RC 结果不列为发现。[Sparkle 官方文档](https://sparkle-project.org/documentation/) · [配置参考](https://sparkle-project.org/documentation/customization/)
- `/usr/local/bin/python3.14 scripts/check-docs.py` 与 `bash scripts/check-topic-docs.sh auto-update` 通过，未报告 `missing local link`。本轮没有执行原生 Sparkle、真实换包或版本验收。

## Round 8 — 2026-12-20

## 📋 自动更新需求复评

📊 评分 8.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 🔴 必须修复

**AU-R8-F1 · P2 · 新发现 · OPEN** — `docs/topics/auto-update/requirements.md:19,52,80`，对照 `docs/topics/auto-update/architecture.md:87,95–104`、`docs/topics/auto-update/tasks.md:76–77`。

- 需求目标、第 7 项和拟生效的 C5 都要求每个正式版提供 ZIP 的 EdDSA 签名和 appcast。架构与任务新增例外，旧稳定线补丁以普通正式版发布，但跳过唯一生成该签名与 appcast 的步骤。举例，已有 v0.12.0 正式版再发 v0.11.1，任务要求不生成，按需求验收却缺资产。这和只有 v0.12.0 RC 时再发 v0.11.1 的已接受结果是两种情况。
- 💡 统一发布承诺。单一 feed 要求旧线补丁不挤掉较新正式版，`--latest=false` 已能表达这一点。可照常为旧线生成该标签的资产，仅对推进 feed 的版本检查相对上一版的构建号。若决定旧线不生成，须在目标、第 7 项和 C5 同步限定范围，并明确其 ZIP 是否需要单独签署。

### 🟡 其他发现

无。

### 🟢 已关闭

- **AU-R6-F1 · CLOSED**。第 36、64、88 行符合 [Sparkle 2.11.0 SUUpdateValidator.m:271–375](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUUpdateValidator.m#L271-L375)。先拒绝移除公钥或代码签名，再分别用已装公钥验归档、检查新版代码签名有效且身份一致。旧钥验不过且新版有钥时，新钥须验过归档。旧钥验过、代码签名身份检查未通过且新版带签名时，若签名本身无效仍拒绝。最后两条原信任链至少一条通过。A10 两个拒绝样例分别命中上述条件。
- **AU-R7-F1 · CLOSED**。第 53、76、84、88 行、桌面 UX 第 17–22、37–39 行与任务 8 第 102 行按三种同意来源收敛。标准询问和设置控制持续许可，首启尚未弹窗时或拒绝后的主动检查只许可当次，不写持续偏好，未答复者下一次启动仍询问。对照 [SPUUpdater.m:426–505](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L426-L505) 与 [手动调用分支](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L712-L766)。将第 88 行「答复前点过的，第二次启动照常询问」按首启用例执行。询问窗口已经显示时的动作说明见桌面 UX 记录 AU-R8-F2，不改变许可裁定。
- AU-R6-F2、AU-R6-F3、AU-R6-F4 沿用 Round 7 CLOSED。未回退到自研替换条件、CLI 更新命令或自动备份。保留跨 schema 后旧版拒绝、按手册恢复和安装成功不代表数据可降级。

### 📝 评审摘要

- 独立冷上下文，T3 Code / Codex / `gpt-6.3-astra` / `high`。HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/auto-update/requirements.md` blob `9475aad0dace4c9dbd64796b4adac0ae2c4b51a4`。
- 方法为逐项追踪 Round 7、跨文档对照 C1–C7、A7、A10 与现行 `docs/specs/cli-design.md:633,3208,3245,4974`，核查 [Sparkle 官方配置](https://sparkle-project.org/documentation/customization/) 与 2.11.0 标签源码。T4 修订稿的 H1、H4、H6–H8、H10 与需求第 49、90、95 行一致。未把提案视为已生效。
- Python 3.14 运行 `scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`make check-whitespace` 和 `git diff --check` 均通过，未报告 `missing local link`。未做真实换包、发布或数据降级实测。

## Round 9 — 2026-12-20

## 📋 自动更新需求复评

评分：9/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 上轮处置

- **AU-R8-F1 · CLOSED。** `docs/topics/auto-update/requirements.md:19,52,80`、`docs/topics/auto-update/architecture.md:102,110–113`、`docs/topics/auto-update/tasks.md:85–89` 统一要求所有正式版生成本标签的 ZIP 与 appcast，包括旧线补丁；正常情况下只有语义版本最高的正式版成为 latest。旧线用户读取同一 feed，符合系统版本条件且本机 build 较低时得到的是较新的正式版，而非旧线补丁；同版本 RC 可以收到正式版，高版本 RC 不会收到更低线的补丁。对照 [Sparkle 2.11.0 版本判定](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUAppcastDriver.m#L586-L613)。发布流程能否保证 latest 指向正确的已发布版本另见架构 AU-R9-F1。
- **AU-R8-F2、AU-R8-F3 · 关联项已关闭。** 第 88 行区分未显示和已显示询问窗口；第 49、90、95 行与 T4 `eee8a334` 的 H1、H4 及其他依赖相符。
- 沿用 Round 8 已关闭的 AU-R6-F1–F4、AU-R7-F1；三种同意来源、CLI 无更新命令、跨核心 schema 无自动备份的边界未回退。

### 新发现

**AU-R9-F8 · P3 · OPEN · 归属需求、架构；任务 8 需同步明确凭据范围。** `docs/topics/auto-update/requirements.md:88,94–96`；`docs/topics/auto-update/architecture.md:134–141`；对照 `docs/topics/auto-update/tasks.md:134–137`。

- 事实：需求称真实替换不使用「生产密钥」且「生产签名只在发布工作流中进行」，架构也在 Cask 模式段后笼统禁止生产密钥；任务 8 则要求非发布的手动工作流使用发布 Developer ID 签名与公证凭据。虽然这些句子可以按上下文理解成禁止生产 Sparkle EdDSA 私钥，现文没有把这层区别写在验收授权处。
- 影响：Cask A10 必须按任务 8 使用生产 Developer ID 才能公证并验证真实首次启动，但照需求字面执行又可能被判越权，或改回 ad-hoc/不公证的候选。
- 修法方向：明确生产 Sparkle EdDSA 私钥仅供发布，隔离候选始终用临时 EdDSA 密钥；单列经维护者逐次批准的 Cask 模式可以使用发布 Developer ID 与公证凭据，候选不作为制品上传。保持生产签名与测试 Sparkle 签名两条边界可分别核查。现行凭据流程见 `.github/workflows/release.yml:227–275,296–299`；〔[Apple 公证说明](https://developer.apple.com/documentation/security/notarizing_macos_software_before_distribution)〕。

### 评审摘要

- 独立冷上下文、只读设计复评；T3 Code / OpenCode / `openai/gpt-6.2-sol` / `high`。
- HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`；候选 `docs/topics/auto-update/requirements.md` blob `fcd33316a41f20d3df80cbc7aa697e1a9fef802c`。
- 按 Round 8 逐项复核 C1–C7、A7、A10、现行 CLI 设计和版本契约，逐一对照架构、UX、任务和 Sparkle 2.11.0 标签源码。C1–C7 仍属待批准提案。
- `/usr/local/bin/python3.14 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`make check-whitespace`、`git diff --check` 均退出 0，无 `missing local link`。未进行真实替换、签名、公证或发布。

## Round 10 — 2026-12-20

### 📋 自动更新需求复评

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 上轮发现处置

- **AU-R9-F8 · CLOSED。** `docs/topics/auto-update/requirements.md` 第 93、95 行已将凭据边界与验收授权写清：真实替换不使用生产 Sparkle EdDSA 私钥，改用验收专用 feed 与临时测试 EdDSA 密钥；生产 Sparkle EdDSA 私钥与公证凭据均只在发布工作流中使用；Developer ID 签名身份用于发布工作流及维护者运行的直装验收，并指向 `docs/topics/auto-update/architecture.md` 的凭据边界说明。三份文档（需求、架构、任务）口径一致，并与 `.github/workflows/release.yml` 第 227–275、296–299 行的现状相符。直装候选不公证的技术依据已对着 Sparkle 2.11.0 源码核实成立（详见架构复评）。
- **Cask 范围精简关联项（AU-R7-F4、AU-R9-F4、AU-R9-F5、AU-R9-F6、AU-R9-F7）· CLOSED（按产品负责人第 9 轮后决定）。** 依据产品负责人裁定，Cask 侧只验证模板声明 `auto_updates true` 并保留现有 real-brew 回归，不新建三版本公证验收工作流，`brew upgrade` 版本比较归属 Homebrew 职责、本版不单独验收。核对 `docs/topics/auto-update/requirements.md` 第 50、88 行：已如实记录该范围决定，A10 改写建议中仅保留「Cask 模板声明 `auto_updates true`」，无三版本用例、公证候选、Cask 联合验收或已删除脚本/工作流的残留引用。
- **既有已关闭项复核（AU-R6-F1–F4、AU-R7-F1、AU-R8-F1–F3）· 无回退。** 三种联网同意来源（二次启动标准询问、设置开关、主动点击「检查更新…」单次同意）、`SUEnableSystemProfiling = NO`、自动下载安装默认关闭、仅官方发布构建带更新器、不提供 CLI `update` 命令、跨核心 schema 升级不做自动本机备份、与 T4 提交 `eee8a334`（H1、H4、H6–H8、H10）的交接边界、所有正式版均生成本标签资产且仅最高正式版为 latest，均保持完好。

#### 新发现

无。

#### 跨文档与 UX 一致性

- `docs/topics/auto-update/ux/desktop-update.md` blob 仍为 `c21290bea9f767751777cd5058981e4455fc6fec`（与第 9 轮 PASS 状态一致）。需求中菜单栏右键入口、设置「通用」页「应用更新」组、三种联网同意来源及询问窗已显示时零新增请求语义，与 `ux/desktop-update.md`、`architecture.md`、`tasks.md` 一致，无矛盾。
- C1–C7 仍明确标为待授权与评审生效的提案，未将其视为已生效契约；A10 改写建议与 `tasks.md` 任务 8 逐项对齐。

#### 评审摘要

- **评审者与方法**：独立冷上下文、只读设计复评；T3 Code / Antigravity / Gemini 4 Neon / High。逐项追踪 Round 9 未关闭项与产品负责人范围裁定，跨文档比对需求、架构、任务、`ux/desktop-update.md` 与现行 `.github/workflows/release.yml`、`docs/specs/cli-manual.md` 第 1513–1518 行及 Sparkle 2.11.0 源码，检查范围精简后的悬空引用。
- **Reviewed state**：分支 `t3/auto-update-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`；未提交的 `docs/topics/auto-update/requirements.md` Git blob `e2e27288ac07be2403f52caadbb6dc54246aa9c8`（参照已通过的 `docs/topics/auto-update/ux/desktop-update.md` blob `c21290bea9f767751777cd5058981e4455fc6fec`）。
- **验证命令与结果**：
  - `git hash-object` 核对四份文档 blob：退出码 `0`（全部匹配）
  - `/usr/local/bin/python3.14 scripts/check-docs.py`：退出码 `0`（`Document structural checks passed; no semantic PASS or CE gate is certified.`，无 `missing local link`）
  - `bash scripts/check-topic-docs.sh auto-update`：退出码 `0`
  - `make check-whitespace` 与 `git diff --check`：退出码 `0`
  - 针对已删除范围关键词（`render-local-cask`、`sparkle-acceptance`、`--mode`、`0.11.2-rc`、`三版本`、`公证候选`、`Cask 模式`、`直装模式`、`workflow_dispatch`）的全文检索：无残留引用
- **未覆盖范围**：本轮为只读设计文档复评，未执行真实替换、签名、公证、发布或 CEv1 门禁；C1–C7 仍须在授权与评审生效后方可解除实施阻断。
