---
status: active
topic: auto-update
subject: tasks.md
---

# tasks.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **AU-R1-F15**｜严重度：P1
  - **位置**：`docs/topics/auto-update/tasks.md` 第 172、188–190、213、223、244–245、261、273 行
  - **风险**：多条任务验证命令不可直接执行，或把全量套件塞进单任务验证，违背项目「开发与评审轮只跑定向检查」规则：
    1. **不可执行命令**：任务 9（第 213 行）写 `ruby scripts/check-release-workflow.rb`，但 `scripts/check-release-workflow.rb:5` 要求必传 `<workflow>` 参数，不带参数执行必败（退出码 1）；任务 7（第 189 行）与任务 14（第 273 行）引用「`prototype/README.md` 的清单校验命令」，但该 README 中并无通用的统一清单校验命令。
    2. **把全量套件列入任务验证**：任务 7（第 188 行）与任务 14（第 273 行）使用 `make test-macos-app`，核对 `scripts/test-macos-app.sh:87-121`，该目标会构建完整 App 及验收夹具并跑全量 Xcode 套件（`AgentDeckSharedTests`、`AgentDeckAppTests`、`AgentDeckWidgetTests` 加上两阶段 `SettingsRestartAcceptanceTests`）；任务 6、10、12、13 对大型包 `./cmd/agentdeck/...` 整包运行而非定向 `-run`；任务 12 使用 `make check-install`（`Makefile:144-150` 连跑 6 个脚本，包含无关的 shell completion 与 shell integration 测试）。这些都直接违背 `.agent-instructions/project-rules.md:117-120`、`AGENTS.md` 以及本文第 103 行自身规定。
    3. **验证手段与声明不匹配**：任务 3（第 144 行）与任务 6（第 173 行）用 `make check-privacy` 校验隐私，但 `scripts/check-privacy.sh` 仅用正则扫描仓库文本中的密钥字面量，不检测外联或请求体泄露；不能把密钥扫描当作网络隐私验证替代项。
  - **依据**：`scripts/check-release-workflow.rb:5`；`scripts/test-macos-app.sh:63-122`；`Makefile:67-79,144-160`；`scripts/check-privacy.sh:4-37`；`.agent-instructions/project-rules.md:117-120`。
  - **建议修复**：(1) 任务 9 修正为 `ruby scripts/check-release-workflow.rb .github/workflows/release.yml` 及定向脚本（如 `bash scripts/test-release-distribution.sh` 与新增清单脚本测试）；(2) 任务 7、14（以及任务 12 的 Swift 词表测试）改为定向 `xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck ... -only-testing:AgentDeckAppTests/<目标测试类>`（或 `AgentDeckSharedTests/DesktopWireTests`），并显式设置隔离 `TEST_RUNNER_AGENTDECK_TEST_HOME`；(3) 任务 6、10、12、13 对 `./cmd/agentdeck` 使用 `scripts/run-go-test.sh ./cmd/agentdeck -run '<定向正则>'`，仅对改到的小包（`./internal/update/...`、`./internal/installation/...`、`./internal/doctor/...`）整包运行；任务 12 用定向 `bash scripts/test-install.sh` 替代整套 `make check-install`；任务 6 明确用 `TestNetworkImportsAreLimitedToPriceUpdateAndLocalScanTransport` 与字节级环回请求测试证明网络隐私边界。
  - 处置：OPEN

- **AU-R1-F16**｜严重度：P1
  - **位置**：`docs/topics/auto-update/tasks.md` 第 136–144、164–293 行
  - **风险**：任务文件边界漏列多个会触发既有门禁失败的关键文件，任务 13 粒度超出一轮可控边界且缺少快照恢复任务，同时任务 3、15 的隔离验证宣称存在缺口：
    1. **漏列关键文件与现有门禁守卫**：
       - 任务 6 漏列 `cmd/agentdeck/release_test.go`（`auditNetworkImports` 第 271–317 行限制非测试文件导入 `net/http`，不加白名单则门禁测试必败）和 `cmd/agentdeck/testdata/phase7/gui-json-contract.json`（`cmd/agentdeck/contract_test.go:153` 强制校验全部公共叶命令）；
       - 任务 7 把 Health 视图错写成 `apps/macos/AgentDeckApp/MenuBarPanelViews.swift`（实际 `HealthDetailView` 在 `apps/macos/AgentDeckApp/MenuBarSurfaceView.swift:1112`，其视图模型在 `MenuBarViewModel.swift:343,1804`），且漏列 `apps/macos/AgentDeckApp/Localizable.xcstrings` 与 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift`；
       - 任务 9 错列 `scripts/verify-release-artifacts.sh`（该脚本运行于 `release` job，仅校验两个 CLI `.tar.gz` 与 2 行校验和文件，不涉及桌面产物），且未说明清单中的 `core_schema`/`sessions_schema`/`minimum_macos` 从何处确定性采集（现行 `agentdeck version --format json` 不输出 schema 版本）；
       - 任务 12 漏列 `internal/installation/receipt.go`（第 40 行独立校验渠道枚举，不改则 `direct_app` 回执立刻被拒）、`desktop/fixtures/v1/health-vocabulary.json`（`internal/doctor/vocabulary_test.go:169` 硬编码 `len(node.List) == 4`）与 `apps/macos/AgentDeckShared/DesktopWire.swift`（第 1819–1820 行 `validReasons` 受 `AgentDeckSharedTests` 的 `DesktopWireTests.swift:1084` 强校验）；
       - 任务 14 未具体列出受影响的 Swift 文件路径（如 `AgentDeckApp.swift`、`MenuBarSurfaceView.swift`、`Localizable.xcstrings`、`EmbeddedHelperRunner.swift`）。
    2. **任务 13 过重且缺失快照恢复任务**：任务 13 同时承载 `internal/installation` 锁内发布原语抽离、T4 进程交接集成、更新日志与重入、在线快照、确认令牌、60 秒回退、内部 apply 命令与 `--apply` 验收，一轮难以干净收口；且整个任务表缺失「更新前快照恢复命令」的开发任务，导致任务 15 无法完成 A10 快照恢复演练。
    3. **隔离边界与验收范围缺口**：(a) 任务 3 用自签名证书无法产出真实 Apple 公证 staple 票据，未在任务范围内定义可注入的测试 CA/信任锚接口以覆盖正向票据校验；(b) `requirements.md:157` 与 `architecture.md:546` 要求验收「同路径替换后 Widget 注册、登录项与 App Group 保持」，而任务 15 第 283 行禁止触碰真实安装与真实 App Group（`Makefile:169-174` 亦明确离线测试仅用 stub `pluginkit`），须明确区分隔离/替身覆盖项与需在 A10 中单独标注未覆盖/候选验证项的边界；(c) 任务 15「与 T4 共同核对 A7 的升级交接」需区分 T6 单专题分支上的 A10 验收与版本装配阶段的 A7 联合验收，避免任务 15 出现跨分支循环等待。
  - **依据**：`cmd/agentdeck/release_test.go:18,271-317`；`cmd/agentdeck/contract_test.go:63-84,153`；`apps/macos/AgentDeckApp/MenuBarSurfaceView.swift:1112`；`apps/macos/AgentDeckApp/MenuBarViewModel.swift:343,1804`；`scripts/verify-release-artifacts.sh:34-43`；`internal/installation/receipt.go:39-44`；`internal/doctor/vocabulary_test.go:168-174`；`apps/macos/AgentDeckShared/DesktopWire.swift:1814-1827`；`apps/macos/AgentDeckTests/DesktopWireTests.swift:1084`；`Makefile:169-174`。
  - **建议修复**：逐项补全并修正任务 6、7、9、12、14 的精确文件范围；将任务 13 拆为「更新前状态快照与显式恢复命令」和「更新替换、确认、回退与 T4 交接」两个独立任务；在任务 3 明确离线公证测试信任锚注入边界；在任务 15 明确隔离验证、合成替身、真实签名/App Group 未覆盖项标注以及与版本装配期 A7 联验的切分。
  - 处置：OPEN

- **AU-R1-F1（引用，全文见需求评审记录）**｜严重度：P1：本文第 23–24、28–44、71–79、154–162、166–170、193–200、225–232 行仍把已由真实用户 2026-12-19 决定并授权的 D1–D12 与三层用户授权列为未满足受阻条件（含「若采纳 D11 / 若只批准第 1 层」），须按 Beads `ad-v0-11-0-contract-assemble` 更新门禁状态，仅保留 G0（设计评审与最终 UX 评审）、G1–G3（各层契约变更任务过评并生效）及 GT4（T4 协议过评）。处置：OPEN
- **AU-R1-F4（引用，全文见架构评审记录）**｜严重度：P1：任务 5、8、11 的条文编号列表遗漏了对 C2、C4、M1 跨层清理以及 `cli-design.md` 状态根目录树与错误码表的同步更新，须与修订后的架构变更清单对齐。处置：OPEN
- **AU-R1-F5（引用，全文见架构评审记录）**｜严重度：P1：任务 3、6 依赖架构先固化 GitHub 跳转主机白名单与零外联、无 Xcode/CLT 依赖的离线公证校验方案，不能将隐私边界留到实现期再反推修约。处置：OPEN
- **AU-R1-F6（引用，全文见架构评审记录）**｜严重度：P1：任务 3、12 须纳入已签名 `Info.plist` 的 `core_schema`/`LSMinimumSystemVersion` 交叉校验、修正后的内嵌 helper 签名校验规则以及 `direct_app` 官方 Team ID 与 Cask 冲突检查。处置：OPEN
- **AU-R1-F7（引用，全文见架构评审记录）**｜严重度：P1：任务 2 依赖架构修正 `homebrew_cask` token 的离线推导方式，不能从不在 Caskroom 内的回执路径推导。处置：OPEN
- **AU-R1-F8（引用，全文见架构评审记录）**｜严重度：P1：任务 13、14 须按修订后的锁内快照无自死锁路径、真实 PID 启动原语、早于状态打开的确认检查点与完整中断恢复矩阵实施。处置：OPEN
- **AU-R1-F9（引用，全文见架构评审记录）**｜严重度：P1：任务 13、15 缺少更新前快照恢复命令的实现与 `credential.key`/WAL 恢复演练，无法覆盖 A10。处置：OPEN
- **AU-R1-F10（引用，全文见架构评审记录）**｜严重度：P1：任务 13 对 T4 交接的依赖与停机顺序须按 T4「App 托管只读常驻进程」协议修订，并同步处理 `AgentDeckApp.swift` 退出时先排空再关所有权会话的顺序。处置：OPEN
- **AU-R1-F12（引用，全文见桌面界面评审记录）**｜严重度：P1：共享原型 `prototype/` 出图与 `ux/desktop-update.md`、`ux/cli-update.md` 最终对齐必须在批准本分解前完成，不得放入实施任务 7、14。处置：OPEN

#### 🟡 建议改进

本轮无独立于上述 P1 之外的 P2/P3 建议。

#### 🟢 优点

- 分层推进纪律严格：明确区分无需修约的第 0 层与依赖契约生效的第 1–3 层，明文禁止「先做后批」，且显式规划与 T5 共享视图文件的串行写入顺序。
- 隔离安全红线清晰：任务 4 与任务 15 明确拒绝触碰真实账户主目录、真实安装、真实 `~/.agentdeck`、真实 App Group 与本机 `brew`，只终止自身记录 PID 的进程，且未把系统辅助功能或 Tab 键盘导航列入验收。
- Go 测试命令全部经 `scripts/run-go-test.sh` 执行，且通过 `python3 scripts/check-docs.py` 与 `bash scripts/check-topic-docs.sh auto-update` 结构校验。

#### 📝 总结

- **评审者与方法**：独立冷上下文评审 Worker（Antigravity harness，模型 Gemini 4 Neon，XHigh 档位）。逐项核查 15 个任务的分层门禁、依赖拓扑、文件边界、验证命令可执行性与定向性、隔离红线，并与 `Makefile`、`scripts/`、`cmd/agentdeck/`、`internal/`、`apps/macos/` 源码及文档规范交叉比对。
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
  - `agentdeck-bd show ad-auto-update` 与 `show ad-v0-11-0-contract-assemble`（只读）：退出码 `0`
- **未覆盖范围**：本轮为任务分解只读评审，未创建实施 Beads 任务，未运行 Go/Xcode 测试套件或任何 `make` 目标，未触碰真实安装或本机 `brew`。

## Round 2 — 2026-12-19

### 📋 文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 严重问题

- **AU-R1-F15（P1，复核仍未关闭）**。位置：`docs/topics/auto-update/tasks.md:59-73,89,101,121,129,133,137`。
  - 场景与风险：在干净工作树按公共 XCTest 命令跑任务 7，Xcode 的 Embed AgentDeck Helper 阶段需要固定路径的可执行输入。本候选没有该文件，直接调用在执行用例前就会失败，曾经构建的工作树还可能误用旧 helper。
  - 依据：`apps/macos/AgentDeck.xcodeproj/project.pbxproj:599-610` 要求 `apps/macos/build/agentdeck`，缺失直接退出 1。`scripts/test-macos-app.sh:71-95` 在 XCTest 前调用 Debug 构建，`scripts/build-macos-app.sh:102-117` 生成该输入。第 61、89 行提到 fixture，但并未规定在公共命令前准备当前候选的固定 helper。scheme 和两处既有测试类名有效。Go 选择器中的 ValidReceipt、SwapPublication 可按第 59 行新增，但当前不会命中 `internal/installation/receipt_test.go:14` 和 `internal/installation/install_test.go:367` 两个既有回归。
  - 建议修复：把同工作树构建锁、当前候选 Debug helper 的准备与验证写进公共命令或任务 4 的强制前置入口，继续只跑指定类。Go 选择器显式纳入 ReceiptValidation、BundleRegisterSwapAndConditionalRemoval 并逐组检查非零用例数。
  - 处置：OPEN
- **AU-R1-F16（P1，复核仍未关闭）**。位置：`docs/topics/auto-update/tasks.md:33,109,113,125`。
  - 场景与风险：任务 9 的构建工具必须导入新增的 `store.CurrentSessionsSchemaVersion`，但其精确文件范围不含定义该值的 store 包。独立交付任务 9 时符号未定义，任务 10 随之受阻。若临时在发布工具再写一份值，又破坏签名元数据和旧库探针同源的约束。
  - 依据：基线 `internal/store/store.go:36,65,131` 有核心版本和会话打开路径，仓库内无上述会话版本符号。任务 13 仅按需改动只读备份入口，未承担版本表，也不是任务 9 的前置。`docs/topics/auto-update/architecture.md:69,150,158` 要求统一来源。
  - 建议修复：在任务 9 或明确的更早任务列入 store 版本表、旧结构探针和对应测试，确定与 T2 最终 schema 对接的责任与依赖。用相同源生成、签名并验证元数据，禁止用发布脚本独立硬编码。
  - 处置：OPEN
- **AU-R2-F6（P1）**。位置：`docs/topics/auto-update/tasks.md:83-89`。
  - 场景与风险：分任务实施时，任务 3 的 L3 完成要求执行任务 4 的离线断言，任务 4 又依赖任务 1–3。按现有顺序，第一个需要真实票据正例和冷缓存禁网断言的交付单元无法取得自己的完成证据。
  - 依据：任务 3 明示依赖任务 4 的 macOS 离线断言，任务 4 才拥有 `internal/update/testdata/` 与验收脚本。其唯一命令 `--fixtures` 也未区分离线票据验真与其余夹具准备。
  - 建议修复：把票据正反例与禁网断言的最小入口、样本归属移入任务 3，任务 4 复用，或将无验证器依赖的夹具准备提前。为任务 3 给出独立可执行且会在缺少正例时明确报未验证的命令。
  - 处置：OPEN
- **AU-R1-F6、AU-R1-F8、AU-R1-F9（引用，P1）**。`docs/topics/auto-update/tasks.md:121-133,141` 需覆盖自定义前缀下 Cask 归属不明、复制半途掉电和非所有者旧 helper 获取恢复输入的边界。详见架构复评。处置：OPEN
- **AU-R2-F2（引用，P1）**。`docs/topics/auto-update/tasks.md:141` 须明确哪些真实系统证据缺失时 A10 不可通过，详见需求复评。处置：OPEN
- **AU-R2-F3（引用，P1）**。`docs/topics/auto-update/tasks.md:97,101,113` 须把首次检查结果到下载确认的绑定纳入两端实现和同版本元组变化断言，详见架构复评。处置：OPEN

#### 建议改进

- **AU-R1-F11（引用，P2）**。`docs/topics/auto-update/tasks.md:129-141` 需覆盖旧 App 退出后安装前失败的持久记录和重新打开时的准确投影，详见架构复评。处置：OPEN
- **AU-R2-F1、AU-R2-F4、AU-R2-F5（引用，P2）**。`docs/topics/auto-update/tasks.md:81,97,101,125,137` 应把 RC 命令语义、登记重启后默认关闭、TTY 与 JSON 参数错误纳入对应定向检查。详见需求及两份 UX 复评。处置：OPEN

#### 优点

17 个任务已拆开快照、发布恢复、交接和表面。任务 7 串接 T5 的 420 pt 布局，任务 13 采用 T2 稳定维护顺序，任务 15 以 GT4 约束真实交接，任务 16 依赖任务 15。发布检查命令已带 workflow 参数，网络导入审计、JSON 夹具和 Swift 词表进入文件范围。

#### 总结

- 评审者与方法：同一 Codex harness 的全新冷会话，GPT-6.3 Astra（xhigh），与修复者 GPT-6.2 Sol 不同模型。只读复评上轮发现与修订增量。指定工作树无 CodeGraph 索引，按契约、定向源码和标本核对。按任务依赖、精确文件归属、脚本参数、工程输入和测试名静态复核。T4 实际 blob 与架构锚一致。新建选择器按未来交付项看待，未以当前缺少拟新增测试作为缺陷。
- Reviewed state：`t3/auto-update-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27` 加未提交的 `docs/topics/auto-update/tasks.md` blob `e025332768cf2620bba1359fdd55304a99845c86`。
- 证据命令与退出码：`git hash-object` 核对五份文档与标本清单，均匹配，退出 0。`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`make check-whitespace`、`git diff --check` 均退出 0。`node --test prototype/src/autoUpdate.test.js` 退出 0（3/3）。`node prototype/tools/auto-update-specimens.mjs --check` 退出 0（通过 Node 预加载仅把浏览器临时目录重定向到授权暂存区，使用现有离线单文件，21/21 复渲字节及清单一致）。
- 未覆盖范围：未跑 Go、Xcode、Homebrew 操作或外部下载，未访问真实安装、用户状态或 App Group。未实测签名票据、联网、替换和恢复，未执行 A7、A10 或 CEv1 门禁。

#### 上轮发现处置

- AU-R1-F1 CLOSED。`docs/topics/auto-update/tasks.md:9,21-33` 已区分用户既定范围和 G0–G3、GT4。
- AU-R1-F4 CLOSED。`docs/topics/auto-update/tasks.md:93,105,117` 逐层列明 R1、C2/C4、M1 与状态根及错误表改动。
- AU-R1-F5 CLOSED。`docs/topics/auto-update/tasks.md:85,97,113` 已分配禁联网校验、两跳白名单和重查拒绝。执行顺序另见 AU-R2-F6。
- AU-R1-F6 OPEN。`docs/topics/auto-update/tasks.md:85,109,121` 已补官方身份、内嵌签名和签名 plist，仍欠未知前缀 Cask 归属用例。
- AU-R1-F7 CLOSED。`docs/topics/auto-update/tasks.md:81` 已纳入默认与自定义 appdir、RC、冲突及通用提示。
- AU-R1-F8 OPEN。`docs/topics/auto-update/tasks.md:125-133` 已分拆独占、交换、确认和恢复，尚欠复制未完成的故障点及 App 外可执行恢复入口。
- AU-R1-F9 OPEN。`docs/topics/auto-update/tasks.md:125,141` 已覆盖 WAL、原密钥、空目标和快照裁剪，仍须证明旧 helper 获取受保护输入符合守卫。
- AU-R1-F10 CLOSED。`docs/topics/auto-update/tasks.md:31,125,133,141` 与 `docs/topics/auto-update/architecture.md:117-128` 已按 T4 约定交接顺序与计时，A7 在装配后联跑。
- AU-R1-F12 CLOSED。`docs/topics/auto-update/tasks.md:21,27,101,137` 把标本与最终界面复核放回设计期，未把出图延期到开发。
- AU-R1-F15 OPEN。`docs/topics/auto-update/tasks.md:59-71,97,109,121` 已修正 Ruby 参数、限定命令范围及 HOME，仍欠固定 helper 前置。`scripts/check-release-workflow.rb:5`、`cmd/agentdeck/release_test.go:18`、`cmd/agentdeck/contract_test.go:153`、`internal/store/store_test.go:309,349,399` 的既有入口均可定位。
- AU-R1-F16 OPEN。`docs/topics/auto-update/tasks.md:97-141` 已补上轮大部分文件、测试锚和职责拆分，但会话版本表的归属缺口仍影响任务 9 交付。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **AU-R3-F2（P1）**。位置为 `docs/topics/auto-update/tasks.md:99-103`、`docs/topics/auto-update/architecture.md:41,58,161`。
  - 真实触发场景：任务 9 按设计将稳定版及 RC 的渲染器和模板都切到 `_cask.dmg`，随后执行仓库 macOS 分发检查、真实 Cask CI 或同 SHA 发布预检。
  - 风险：现有夹具只有通用 DMG 校验和，稳定版断言还强制查找原文件名。严格按新约束渲染时无法通过，放宽为找不到就回退通用包又会把直装包交给 Cask。旧版到新托管版的首次升级也失去有效验收。
  - 依据：`scripts/render-homebrew-cask.sh:33-50` 按精确文件名取唯一摘要。`scripts/test-macos-distribution.sh:123-140,180,525-540`、`scripts/test-cask-migration.sh:168-170,378-379`、`scripts/test-cask-real-brew-fixture.py:488-490`、`scripts/test-cask-real-brew.sh:119-129,394-425` 使用旧名，其中历史 v0.6.5 使用固定的通用 DMG 和旧模板。四者不在任务 9 边界。`Makefile:201-208`、`.github/workflows/ci.yml:265`、`.github/workflows/release-preflight.yml:53`、`.github/workflows/cask-real-brew.yml:82-90` 均有实际消费者。
  - 建议修复：任务 9 纳入上述脚本和必要的 `scripts/cask_real_brew_fixture.py:65-90` 签名前夹具准备。当前模板使用托管标记、专用资产及其独立摘要，历史样本保留旧文件名、旧模板和原校验和。分别断言新旧升级、托管标记缺失时拒绝、两轨选择、两类 App 与映像的公证装订顺序，以及直装包不进入 Cask。将离线渲染与打包检查纳入任务自身，真实安装留给既有隔离 CI。
  - 处置：OPEN
- **AU-R3-F3（P1）**。位置为 `docs/topics/auto-update/tasks.md:27-31,75-85,95-107`。
  - 真实触发场景：任务 3 的离线公证正例仍在准备，任务 5、8 已建立 G1、G2。按列明前置可以执行任务 9，此时两架构打包要求验证的原生桥尚未交付。
  - 风险：任务 9 无法独立证明最终内嵌 helper 的两片都具有原生校验能力。仅设置 cgo 或验证构建工具不能证明运行时 helper 已接入该桥。
  - 依据：第 77 行把 Darwin Security 桥分配给任务 3，第 101 行只列层级门禁，第 107 行到任务 10 才有 3 和 9 的共同依赖。`Makefile:43-46,84-92` 和 `scripts/build-macos-app.sh:85-96` 先构建两份 CLI 再合并，原生实现必须在 CLI 构建时可用且被引用。
  - 建议修复：允许先准备清单，将任务 3 的验证器及其实际 CLI 链接入口列为任务 9 完成前置，明确由哪个任务接线。按实际打包切片验证，保留无 cgo 的拒绝断言。
  - 处置：OPEN
- **AU-R3-F4（P1）**。位置为 `docs/topics/auto-update/tasks.md:119-129`、`docs/topics/auto-update/architecture.md:134,139`。
  - 真实触发场景：任务 14 单独交付后，用隔离副本模拟新 App 无法启动，从固定位置运行旧 helper 的 `--recover`。
  - 风险：任务只拥有安装和更新内部包，既有可执行文件没有该参数入口。复制成功、日志单测通过也不能让用户从终端启动恢复。
  - 依据：`cmd/agentdeck/main.go:409-426,856-873,882-913` 由根命令解析参数并进入普通预处理。第 119 行任务 13 交付的是快照命令，任务 14 没有命令接线文件，下一次明确分配命令文件在任务 15。第 123 行只验证内部包。
  - 建议修复：把最小专用入口及测试分给任务 14，或明确移到任务 15 并同步调整任务 14 的交付条件。以隔离账号从固定副本实际调用 `--recover`，验证选根之前接管、错账号和路径覆盖拒绝、重复恢复安全。
  - 处置：OPEN
- **AU-R1-F6（P1，引用）**。`docs/topics/auto-update/tasks.md:115` 的正反例没有覆盖手工覆盖后目标仍被托管的场景，详见架构复评。处置：OPEN
- **AU-R3-F1（P1，引用）**。`docs/topics/auto-update/tasks.md:115,123-141` 缺少两个账号共用同一换包目标时的准入或拒绝验证，详见架构复评。处置：OPEN

#### 🟡 建议改进

- **AU-R1-F11（P2，引用）**。`docs/topics/auto-update/tasks.md:131,135-137` 已核对旧版重开后的分类输入，仍应覆盖空间不足提示消费后可重试或清除已验证暂存的连续操作。详见架构复评。处置：OPEN

#### 🟢 优点

- 任务 1–8 的现有选择器、测试工具来源和新增选择器的交付责任可区分。`scripts/run-go-test.sh:21-47` 接受附加参数，核对 JSON 用例数应读完整日志。`cmd/agentdeck/release_test.go:18`、`cmd/agentdeck/contract_test.go:153`、`internal/store/store_test.go:309,349,399` 的既有回归可匹配。`scripts/check-release-workflow.rb:5` 需要一个工作流参数，任务 9 已给出。
- `docs/topics/auto-update/tasks.md:31-33,93,119,129-141` 把 T5 的 420 pt 布局置于桌面接入前，任务 13 采用 T2 维护顺序，任务 15、16 通过依赖链衔接 T4。`docs/topics/helper-resident-service/tasks.md:114` 与 `docs/topics/v0-11-0-contract/tasks.md:56-57,73,76` 可对照。任务 17 将单专题与装配后的实证分开。

#### 📝 总结

任务 3、4 已解环，任务 9、14 仍无法按当前边界独立验收。发布影响超出“只新增稳定清单”。`scripts/package-macos-app.sh:147-178,184-189,208-234,249` 现为同一份 App 签名、公证并装订，生成通用 DMG 与 ZIP。`.github/workflows/release.yml:289-295,323-353,409-425` 先上传桌面资产和汇总校验和，随后按轨道渲染、安装验证、卸载，最后提 Cask PR。可复用原校验和文件名和 `scripts/update-homebrew-tap-pr.sh:31-36` 的渠道选择。`.github/workflows/cask-recovery.yml:31-35,57-82` 取对应标签的模板和渲染器，历史标签无需改写。既有 Cask 走原轨升级，旧无标记直装需先手动取得具备登记能力的官方直装包。

- 评审者与方法：同一 Codex harness 全新冷会话，`gpt-6.3-astra`，`xhigh`，与修复者 `gpt-6.2-sol` 不同模型。独立只读复核，按各任务交付时的前置、允许文件、现有选择器与新增入口逐项核对，沿 CI、预检、打包、公证、Cask 安装验证和提 PR 的调用顺序检查。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/auto-update/tasks.md` blob `20ca5865947cf4b935d1f14d56ca9761c6cba90a`，`prototype/specimens/auto-update/manifest.json` blob `24256e149a0bf7858b436e559d91f215307bb85d`。
- 证据：`git hash-object` 核对五份文档及清单、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`git diff --check` 均退出 0。后者仅覆盖已跟踪差异。`node --test prototype/src/autoUpdate.test.js` 退出 0（6/6），`node prototype/tools/auto-update-specimens.mjs --check` 退出 0（28/28，临时浏览器配置重定向至评审暂存目录，截图与源码清单一致）。
- 未覆盖：未运行 Go、Xcode、Homebrew、发布签名或公证流程，未接触真实安装、状态或 App Group。未执行原生 A7、A10，结构检查与网页标本均不证明系统行为。

#### 上轮发现处置

- AU-R1-F6 OPEN。`docs/topics/auto-update/tasks.md:77,103,115` 已覆盖原包签名标记和缺回执场景，未覆盖托管目的地被换入直装包。
- AU-R1-F8 CLOSED。`docs/topics/auto-update/tasks.md:123-131,137` 已纳入半包、异物、重复恢复及外部入口场景。新入口的实现文件分配另见 AU-R3-F4。
- AU-R1-F9 CLOSED。`docs/topics/auto-update/tasks.md:103,119,141` 已纳入版本表、WAL、密钥、现任所有者与异地旧 helper 的正反例。
- AU-R1-F11 OPEN。`docs/topics/auto-update/tasks.md:131,135-137` 已有三类失败的重开投影，但空间提示后无法继续。
- AU-R1-F15 CLOSED。`docs/topics/auto-update/tasks.md:59-65,81,115,123` 补齐固定 Debug helper、双锁、隔离 HOME、非零命中要求和两个旧回归名。对照 `scripts/macos-build-lock.sh:6-19`、`scripts/build-macos-app.sh:102-117`、`scripts/test-macos-app.sh:71-95`、`apps/macos/AgentDeck.xcodeproj/project.pbxproj:592-610,701-702,721`、`internal/installation/receipt_test.go:14`、`internal/installation/install_test.go:367`。
- AU-R1-F16 CLOSED。`docs/topics/auto-update/tasks.md:101-103,119` 已将会话版本常量、旧结构探针和测试交给任务 9，任务 13 复用。新引入的分发夹具和助手接线分别见 AU-R3-F2、AU-R3-F4。
- AU-R2-F1 CLOSED。`docs/topics/auto-update/tasks.md:73,89,93` 有 RC 原轨命令与稳定版发布页分流断言。
- AU-R2-F2 CLOSED。`docs/topics/auto-update/tasks.md:141` 要求签名候选在真实系统验证注册及有效发布后的时间线重载。
- AU-R2-F3 CLOSED。`docs/topics/auto-update/tasks.md:89,93,107` 从展示代到下载重查逐步覆盖，同号变更零 ZIP。
- AU-R2-F4 CLOSED。`docs/topics/auto-update/tasks.md:135-137` 要求同一实例登记重启、关闭取消与保留暂存。
- AU-R2-F5 CLOSED。`docs/topics/auto-update/tasks.md:89,119` 包含 TTY、管道、quiet 和缺参数 JSON。
- AU-R2-F6 CLOSED。`docs/topics/auto-update/tasks.md:77,81` 的任务 3 自带离线入口，缺条件退出 3。任务 4 只依赖 1、2，另交付夹具和 XCTest 包装器。

## Round 4 — 2026-12-20

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **AU-R4-F1（P1，新增，OPEN）**。位置为 `docs/topics/auto-update/tasks.md:117,131-143`。任务 12 验私有目录、复制和回执，任务 16 验新实例重启，任务 17 仅要求同路径换包后的 Widget 注册与重载。普通登记也会在另一路径保留同标识的正式 App。私有副本升级后，退出并从原路径再次启动即可进入旧宿主的注册与共享发布代码，当前测试可以在遗漏这条路径的情况下全绿。
  - 依据见 `apps/macos/AgentDeckApp/AgentDeckApp.swift:382-397,466-485`、`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:3565-3600` 及 `scripts/check-macos-widget-registration.sh:18-36`。前两处接通生产存储与扩展注册，后者要求仅有目标扩展。共享数据库锁不能证明发布者唯一。
  - 任务 12 明确来源、目标和单一宿主移交条件，任务 15–16 分配正式启动、登录、扩展及发布守卫与失败分支。任务 17 在隔离签名候选从首次登记走到升级，再从旧入口和登录启动，验证不会由旧路径登记扩展、写入同一快照或更改登录项，最后核对唯一扩展路径和实际时间线。保留原路径冲突时的中止、恢复反例。
- **AU-R4-F2（P1，新增，OPEN）**。位置为 `docs/topics/auto-update/tasks.md:113-117,143`。现列的旧 Cask 手动覆盖只验证登记当时的目的地。缺少直装登记后旧前缀恢复、旧安装程序再写同一账号回执的反向场景。GitHub 稳定版已发布而 tap 尚未更新时，用户退出私有直装并重装原 Cask 会运行旧版 postflight。
  - `v0.10.0` 与 HEAD 的 `internal/installation/receipt.go:37-45`、`internal/installation/install.go:237-257,403-420`、`packaging/homebrew/agentdeck-app.rb.tmpl:54-74` 经 Git 对照分别相同。旧 helper 不认识 v1 新渠道，忽略该无效归属后可在排他锁内写新回执，不需要 takeover。直装随即失去真实状态及更新恢复资格。详细调用链见本轮架构复评。
  - 任务 11 记录兼容策略，任务 12 为公开 `direct_app` 保留旧读者可识别的有效占位和明确迁移路径。加入固定旧版登记器对新回执的跨版本用例，在直装退出、锁空闲时断言未经授权不能替换所有者。任务 17 补前缀恢复或 tap 滞后下的实际升级、冲突和回滚判据。

#### 🟡 建议改进

任务 12 已包含模板和两处 Cask 验收脚本。落地时将成功、索引落盘失败、同路径忙锁保持原回执、丢回执后按持久线索找到前缀分别断言。保留现有写沙盒范围和回执成功语义。

#### 🟢 优点

- 任务 9 第 101–105 行保留 `scripts/package-macos-app.sh:184-234,249` 的通用 DMG、ZIP 与两条摘要，`scripts/render-homebrew-cask.sh:33-50` 仍按原文件名取唯一摘要。`scripts/test-macos-distribution.sh:123-152,394-401,519-532` 的通用名称、两次公证提交和装订基线不需分渠道改造。稳定版新增发现清单，RC 不生成。常规构建另有通用 schema 字段和双架构原生桥。
- 任务 12 第 117 行明确修改 `packaging/homebrew/agentdeck-app.rb.tmpl` 的现有 postflight、安装侧目标发现及独立索引。`scripts/test-cask-migration.sh:487-489,537-539` 和 `scripts/test-cask-real-brew.sh:174-189` 目前精确断言目录材料只有锁与回执，均已划入。Cask 本地驱动 `scripts/cask-local-driver.rb:111-124` 只展开 appdir，占位参数可复用模板既有的前缀插值，若新增另一种占位语法须同步覆盖本地驱动。真实 brew 验收仍走既有隔离 CI。
- 第 31、131–143 行保留 T4 的串行接口、共同 t0、真实退出与排他取锁、新版独立确认和装配后的 A7。单专题替身不能代替 A10 系统证据。

#### 📝 总结

六条上轮开放项均已落实或由专用资产撤回消解。尚缺普通登记后旧宿主重开与历史安装器重新登记两条跨版本验收。两者会改变实际可用的安装，任务分解暂不通过。

- 评审者与方法为 Codex 独立冷会话 `gpt-6.3-astra`，`xhigh`。只读复核本文件、相关设计及上轮发现，对照仓库现行实现和分发脚本、Homebrew 源码与 Caskroom 元数据、T4 `c55b80c3` 和版本契约 `4da08cdd`。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/auto-update/tasks.md` blob `d703badc490869304452d9de57374779d1b1b18a`，`prototype/specimens/auto-update/manifest.json` blob `8fa0cd5c2fd45967c213810a592ee30632c7add2`。
- `git hash-object` 核对六项均匹配。`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`git diff --check` 均退出 0。候选为未跟踪文件，最后一项只检查已跟踪差异。
- `node --test prototype/src/autoUpdate.test.js` 通过 7/7，`node prototype/tools/auto-update-specimens.mjs --check` 复渲 29/29 与清单和 PNG 一致，均退出 0。
- 未运行产品测试、Homebrew 操作、签名或公证，未访问真实状态、App Group 或运行中的安装。未执行原生 A7、A10。未写 Beads 或 CEv1。

#### 上轮发现处置

- AU-R1-F6 CLOSED。第 73、117 行覆盖自定义前缀、Finder、回执丢失和手工覆盖，未知路径不原位登记。
- AU-R1-F11 CLOSED。第 133、139 行覆盖空间失败的持久结果、提示消费、删除、再确认和重新计算空间。
- AU-R3-F1 CLOSED。第 117、127、133 行覆盖公共包拒绝、账号隔离、权限漂移、换入未确认期间另一账号无法加入。
- AU-R3-F2 CLOSED。第 101、117 行撤回专用资产，原名、原摘要、签名公证链不变，postflight 涉及的材料断言已分配。
- AU-R3-F3 CLOSED。第 77、101–103 行把链接到真实校验器的入口交给任务 3，明确为任务 9 完成前置，要求对实际内嵌两片验真验拒并保留无 cgo 拒绝。
- AU-R3-F4 CLOSED。第 125–127 行把 main、固定助手的 `--recover` 分派和实际调用交给任务 14，覆盖选根前、错误账号和路径、附加参数及重复恢复。
- AU-R1-F8 CLOSED。第 125–127 行保留复制中断、异物与两种备份位置。
- AU-R1-F9 CLOSED。第 105、121 行保留锁内备份和异地恢复正反例。
- AU-R1-F15 CLOSED。第 59–65、81、117、125 行保留双锁、Debug helper、隔离 HOME 和非零测试命中。
- AU-R1-F16 CLOSED。第 101–105、121 行保留会话形状版本表及其消费者。
- AU-R2-F1 CLOSED。第 73、89、93 行保留 RC 分流。
- AU-R2-F2 CLOSED。第 143 行仍需同路径登记和实际时间线证据。
- AU-R2-F3 CLOSED。第 89、93、109 行覆盖展示代、元组变化和零 ZIP。
- AU-R2-F4 CLOSED。第 137–139 行保留同实例连续操作。
- AU-R2-F5 CLOSED。第 89、121 行保持终端输出和缺参数分支。
- AU-R2-F6 CLOSED。第 77、81 行将离线入口与隔离包装器分开，依赖无环。

## Round 5 — 2026-12-20

### 📋 任务拆分复评

📊 综合评分：5/10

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

- **AU-R5-F10（P2，OPEN）** 提交后的结果落盘失败与现有失败投影冲突。位置 `architecture.md:138,176–188`、`ux/desktop-update.md:51–59`、`tasks.md:131–145,149`。
  - 场景。原位置已原子换入新版且 `commit` 已持久，随后写 `result.json` 时磁盘耗尽或写入失败。协议第 176 行明确提交后不回换。按第 138 行统一处理，旧版却应从日志得到“中断、未换包”，而该时点磁盘上只有新版是现任，也可能已准入真实状态。
  - 依据。`architecture.md:138` 对结果写失败统一声明不换包，第 176、187 行给持久 `commit` 确认权威。版本确认和结果是不同持久对象，写入可分别失败。
  - 修复建议。把换包前、换包后未提交、提交后三类结果持久化分开。以日志和磁盘验证决定真实终态，允许重建展示结果或降级为不显示提示。加入提交后单独丢失结果和放行的故障注入，确认不回换、不显示未换包。

- **AU-R5-F11（P3，OPEN）** 登记入口对已知不可替换位置承诺了应用内更新。位置 `ux/desktop-update.md:63–71`、`prototype/src/autoUpdate.js:47–48,84`、`tasks.md:143–145`。
  - 场景。用户在多人可写的公共目录打开合格直装。登记允许继续，更新能力在当前权限下只能指发布页。四张标本的入口却无条件显示“并在应用内原地更新”，确认说明还写“否则有新版本时打开发布页”，容易被读成发现版本后自动打开，而产品只在点击后交给浏览器。
  - 依据。四张 `desktop-install-{en,zh}-{light,dark}.png` 均渲染与 §官方未登记 App 一致的入口和确认文本。第 65 行以及需求第 29、50 行明确资格独立且浏览器为用户动作。
  - 修复建议。入口只承诺登记可获得的能力，对已知只提示的位置明确“有新版本时可打开发布页”，或按能力分别给文案。更新两语明暗图和任务 16 的共享目录验收。

- **AU-R5-F12（P3，OPEN）** 任务依赖和验证分级没有覆盖安装与发布风险。位置 `tasks.md:25–33,59,87–89,99–105,115–123,147–149`。
  - 场景。G1、G2、G3 的文字任务先完成时，任务 12 的显式前置 2、3、4 已满足，但同文件 `cmd/agentdeck/update.go` 的创建者任务 6 还未交付，登记入口与公共命令可以由并行任务各自定义。按任务 12 的 L2 执行也未选出安装／竞态所需的 L3 证据，任务 9 则没有写明等级与发布聚合的承接关系。
  - 依据。任务 6 第 89 行新增入口，任务 12 第 117 行修改同文件。项目规则第 73–91 行将安装、并发和构建归入 L3，将发布产物归入 L4 并复用预发布聚合。任务 9 已有双架构和分发检查，它们可以作为定向证据。
  - 修复建议。明确任务 6 到 12 的文件交接，或把共同入口提前放在一个任务。按项目矩阵为任务 12 标 L3、为任务 9 区分定向打包检查与发布前 L4 归属，补齐真实或隔离 Cask 用例在何处运行、由谁消费其结果。

#### 🟢 优点

任务 1–11 已把三层规则授权、校验器与两架构验真前置、请求元组和定向测试串接。任务 13 保留 WAL 提交视图、固定守卫、不动活动库和隔离恢复目标。任务 14 保留中断复制、异物、两处合法旧包、固定助手和重复调用。任务 15 保留 H1–H10 的分段时限，任务 16 保留默认关闭、空间结果消费、待下载保留和显式入口，任务 17 保留真实 Widget 路径和时间线门槛。

#### 📝 总结

任务 12 已引入旧实现与真实 Cask 联验，任务 14–17 承接日志、确认、界面、A7/A10。当前旧验收缺可靠账号隔离，跨账号与启动并发的判据也漏掉可复现的窗口。真实阶段的用例和分级须在开发前落到任务。

| 任务 | 本轮可复用的覆盖 | 须补的验证 |
| --- | --- | --- |
| 12 | v1 解析、异槽、忙锁、Formula、源码卸载、记录错配、标准及自定义前缀、权限替身 | v0.10.0 账号隔离先于调用，同槽源码和 Cask 两轮重试，Cask adopt／force／卸载的正反例，退出后实际字节与 bundle 路径；隔离 CI 还需验证前缀缺失／恢复，索引与 xattr 的证据分支。 |
| 14 | 交换原语、日志、中断、回换与固定 `--recover` | 提交后结果缺失、登记记录丢失时的恢复归属、暂存还在时的系统登记观测点。 |
| 15 | T4 门禁、真实 PID、排空、确认、替身副作用记录器 | 同一路径只允许一个有效宿主；公共可读目标在换入至确认期间用另一真实账号启动；定点启动重入覆盖解锁至 proceed。 |
| 16 | 原位置登记及重新启动、关闭取消、就绪保留和空间提示 | 两语言只提示的资格文案、记录丢失或登记中断后的无请求路径、提交后结果丢失的界面分支。 |
| 17 | 真实 Widget 时间线和扩展路径、安装锁、旧版安装器、A7/A10 区分 | 登记后、交换前后未提交、回退前后、重装失败与重试期间的路径、登录和快照观测。真实 macOS 的证据使用隔离签名候选，替身仍只计模拟边界。 |

任务 5、8、11 的三层修约及 G0/G1/G2/G3 继续适用。GT4 和对 T5 布局的依赖保留。任务 12 的旧脚本、任务 17 的真机资格和旧版模板调用须能证明物理账号隔离，真实签名和真实系统注册与本机生产材料隔离。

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

- AU-R4-F1 的永久副本与旧入口已从任务 12、16 撤去，任务 17 新增系统注册、回执和组时间线。对过渡期间和跨账号的验证尚有差口，见 AU-R5-F1、F4、F6。
- AU-R4-F2 已建立兼容占位和旧程序验证载体。遗留同槽与因回滚缺位触发的接管，以及脚本隔离不成立，见 AU-R5-F2、F3、F5。
- AU-R3-F1 回退，见 AU-R5-F1。AU-R1-F6 的已知目标覆盖保留，来源与权限遗漏见 AU-R5-F8、F9。AU-R1-F15 的既有 XCTest 隔离和非空命中仍在，新增旧脚本隔离另见 AU-R5-F5。
- AU-R1-F8、F9、F11、F16，AU-R2-F1、F2、F3、F4、F5、F6，AU-R3-F2、F3、F4 的固定恢复、空间关闭、schema 版本表、CLI 终端约束、真实 H10、双架构及任务拆分依赖已逐项核对。提交后结果落盘是新增故障路径，见 AU-R5-F10。

## Round 6 — 2026-12-20

### 📋 自动更新任务分解独立评审

📊 评分 6/10

✅ 结论

Verdict: FAIL
Completion gate: NOT_VERIFIED

- Reviewer / Method — T3 Code · Codex · gpt-6.3-astra · high，冷上下文只读设计评审。逐任务检查 requirements、architecture、桌面 UX 的覆盖，静态对照 Xcode 编译目标、现有测试、打包脚本、工作流与版本契约。
- Reviewed state — HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/auto-update/tasks.md`，Git blob `3ef0cdd4d25bf73dc4da512f4afc738b35e83858`。
- Evidence — `git hash-object` 与指定值一致。Python 3.14 执行 `scripts/check-docs.py` 通过，`bash scripts/check-topic-docs.sh auto-update`、`make check-whitespace` 和 `git diff --check` 未报告问题。仅评本次改写，未做真实安装、联网更新或 CEv1 验证。

#### 🔴 必须修复

**AU-R6-F13 P1 · 开放**　tasks.md:29、47、67–71、79 — 生产公钥、预检密钥和验收输入的交接顺序不成立。

- M1 到任务 6 合入后的首次正式发布才要求生成密钥对，但任务 5 需要提交生产公钥，且 RC 同样要带该公钥。测试公钥若占位进入分发包，今后正式包可能无法验证。任务 6 预检还依赖任务 5 将配套测试公钥写入候选，见 [Appcast.swift:199–216](https://github.com/sparkle-project/Sparkle/blob/2.11.0/generate_appcast/Appcast.swift#L199-L216)。任务 8 需要测试地址与公钥，任务 5 没有提供输入。任务 5/6 互不依赖的交付说明不能保证这条路径可执行。
- 💡 分开生产公钥就绪与生产私钥 secret 可用两个节点。测试夹具可以先做，任何可分发构建含 RC 须绑定经维护者确认的生产公钥。任务 5 提供隔离输入，任务 6 的工作流接入和 8 消费它，补错配拒绝、内嵌说明和禁止测试值进入生产的断言。私钥限钥匙串、离线备份和受控 secret，继续走标准输入。

**AU-R6-F14 P1 · 开放**　tasks.md:27–30、47、79 — G1 和 GT4 不能保证实施、装配所依赖的协议已经一致。

- G1 对 C7 只说主控决定，任务 8 仍可照建议稿执行。requirements.md:72 和 architecture.md:101 要求相关变更授权、评审并生效。GT4 只检查 H1 已实现且只约束 A7，但版本契约 tasks.md:56 要求替换路径在交接协议稳定后集成。T4 仍有对 T6 的互斥、管道和选根硬要求。
- 💡 明确任务 1 可准备提案，生效须有授权。依赖 C7 的验收使用经批准生效的版本，T4/T6 交接取舍达成一致后方可集成替换路径。保留 H1 实现作为联合实测条件，区分专题独立测试与装配测试。

**AU-R6-F15 P1 · 开放**　tasks.md:55、63、71、79 — 没有把隐私与默认值落实为可判失败的测试。

- 任务 2 覆盖缺键和 Debug，任务 4 检查双向绑定，任务 8 只引用改写的 A10。这样即使首启发请求、拒绝后仍后台轮询、有额外说明请求、携带画像或默认自动取包也没有对应的失败项。写入 SUEnableSystemProfiling = NO 只证明配置。普通测试中“两键齐全创建控制器”也需区分真实启动与替身工厂。
- 💡 任务 2 用工厂替身验证两键与普通测试、本地 Release、Debug 不启动，任务 4 检查开关有效值及恢复。任务 6 检查内嵌正文和唯一包地址。任务 8 在隔离用户、干净偏好下记录许可前、拒绝、同意、关闭及手动触发的请求次数、路径、参数和默认下载行为，核对无画像、账号和用量数据。验收失败恢复及 Widget 退出安装后首次重启前后的状态。

#### 🟡 其他待修复项

**AU-R6-F16 P2 · 开放**　tasks.md:47、55、59、63、108 — 任务 3、4 的定向测试缺少 Xcode 目标接线，且共享修改没有指定交接顺序。

- project.pbxproj:46、181、392、721 以显式文件引用、分组和 Sources 收录 DesktopCopyTests.swift。工程并非自动同步目录。只在任务 2 允许改工程，3、4 各新增测试文件，按现有范围执行会出现选择器零用例。两任务同时修改 DesktopCopy、文案目录和测试，其中 DesktopCopyTests.swift:261–279 仍逐条禁止更新文案。
- 💡 让 3、4 各自加入本任务测试文件的工程接线，明确先后或统一负责共享文件。指定哪项把旧禁词测试改为仅允许获批更新字段。保留 xcresult 非零执行要求。

**AU-R6-F17 P2 · 开放**　tasks.md:47、67、71、75、79 — 部分 L3 定向命令和运行地点不够明确。

- 任务 5 所列替身断言在 `scripts/test-macos-distribution.sh` 内，该脚本第 13–20 行明确完整运行会写 Homebrew，未提供只运行签名夹具的命令。任务 7 的渲染脚本要求模板、标签、校验和文件及输出四个参数。任务 8 未定义验收脚本调用参数或如何分开 CI 的真实 brew 操作。任务 6 涵盖工具、双工作流与校验，但现有 `verify-release-artifacts.sh:34–49` 验 CLI 归档，release.yml:70–74 调用时桌面 ZIP 尚未产生。
- 💡 提供独立的无 brew 打包测试入口、两种标签的临时校验和与渲染调用、验收脚本的参数和 CI 专用步骤。将任务 6 分为本地可测的生成校验与依赖打包的工作流接入，或在同一任务内明确两个验证节点。桌面产物校验在 desktop 生成后执行，保持原 CLI 预检独立。

#### 🟢 优点

文档矩阵与不提供 CLI 界面的范围一致。按集成、菜单、设置、打包、发布、Cask、验收分工基本合理。XCTest 的隔离路径、选择器和非零用例要求有明确依据。未见真实私钥或要求写入仓库的操作。

#### 📝 总结

任务 1 的 L0、UI 的 L2、依赖和发布相关的 L3 方向合理。CI 的 test-macos-app 和 check-macos-distribution 存在。当前主要缺口是前置输入、共享工程文件及隐私证据。未运行会改变 Homebrew 的脚本，未使用真实状态、真实 App Group 或生产密钥。

#### 下一步指令

修复：auto-update / reviews/tasks.md / AU-R6-F13, AU-R6-F14, AU-R6-F15, AU-R6-F16, AU-R6-F17

## Round 7 — 2026-12-20

## 📋 自动更新任务分解复评

📊 评分 7.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 🔴 必须修复

**AU-R6-F15 · P1 · OPEN** — `docs/topics/auto-update/tasks.md:59,67,76,101–103`

- 工厂替身、plist、设置有效值、发布说明和正向请求都已获得具体断言。负向取证仍缺观察边界。第 101–102 行仅规定记录回环服务收到的 HTTP 请求；硬编码生产地址或外链请求不会出现在这个服务日志里。关闭自动检查后的零请求也未要求覆盖一个本来应检查的时点。即使开关没生效，在默认 24 小时间隔内短时间观察仍可能得到零。关闭前已发出的请求还须与关闭后新启动的请求区分。[Sparkle 官方测试方法](https://sparkle-project.org/documentation/#6-test-sparkle-out) · [Sparkle 2.11.0 — SPUUpdater.m](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L530-L547)
- 💡 明确从可观测全部更新请求目标及非回环尝试的隔离环境取证，在相同计划条件下设置正向对照，证明计时已到本来会发请求。可在隔离测试偏好中按 Sparkle 官方方法准备到期的上次检查时间。按获批规则分别核对首次启动、答复前、拒绝和再次关闭，保留默认无 ZIP 下载断言。

**AU-R6-F17 · P2 · OPEN** — `docs/topics/auto-update/tasks.md:71,75–77,81–106`

- 已补无 Brew 打包脚本、稳定与 RC 的四参数渲染命令、两个 appcast 节点、两种替换验收模式及运行地点。第 77 行的 `ruby scripts/check-release-preflight-workflows.rb` 仍执行不了检查。现有脚本第 5–7 行要求两个工作流路径。按文档原样执行退出 1，输出 `usage: check-release-preflight-workflows.rb <preflight-workflow> <release-workflow>`。
- 💡 命令传入 `.github/workflows/release-preflight.yml` 与 `.github/workflows/release.yml`，保留现有参数接口。另见 AU-R7-F4 的 Cask 验收输入。

**AU-R7-F4 · P2 · 新发现** — `docs/topics/auto-update/tasks.md:81,96,100–109`、`.github/workflows/cask-real-brew.yml:67–90`

- 直装模式明确使用任务 5、6 生成两个测试候选并指定签名身份。Cask 模式只接受工作目录，未指定初装 Cask 所引用的测试 DMG、Sparkle ZIP/feed、测试签名构建或两个 tap 状态的来源。文档推荐的现有 CI 只构建无更新器的 Debug App 给 real-brew 夹具，没有构建或接收带测试 feed 和公钥的候选。按现有接线可验 Cask 的安装行为，无法验「Cask 初装 → Sparkle 更新 → Brew 不回退」或 RC 跨轨。
- 💡 指定一个隔离 CI 入口和候选传入方式。由任务 5、6 的测试路径产出并传入初装 DMG、更新 ZIP/feed 和 Cask 版本夹具，明确测试签名输入、切换 tap 版本的步骤及最终断言。普通 PR 的 Debug real-brew 验证可继续独立运行。

### 🟡 其他发现

无。

### 🟢 已关闭

| Round 6 | 处置与依据 |
| --- | --- |
| AU-R6-F13 | CLOSED。第 29–30、49、71、75–77、101 行把包内生产公钥与首次正式发布 secret 就绪拆开。任务 5 交付签名前测试输入，任务 6 节点 B 和任务 8 消费该接口，RC 也必须等 M1a。节点 A 可先行。测试模式输入联动缺口见架构稿 AU-R7-F2。 |
| AU-R6-F14 | CLOSED。第 27–32、55、100、107 行区分提案、批准生效的 C1–C7、替换路径装配所需 GT4-contract 和 A7 实测所需 GT4-impl。任务 8 依赖任务 2–7，按批准生效的验收条文执行。交接条件与版本契约 `4da08cdd` 的 `tasks.md:56–57,73,76` 一致。 |
| AU-R6-F16 | CLOSED。第 49、59、63、67、111–138 行为三个 XCTest 文件安排各自工程接线，共享文件按 2→3→4 串行，任务 3 调整原禁词测试，任务 4 在同一白名单下扩展。定向选择器要求 xcresult 中每个指定目标都实际执行并通过。 |

### 📝 评审摘要

- 评审者为 T3 Code / Codex / `gpt-6.2-sol` / `xhigh`。方法为独立冷上下文依赖与验收审读，核对现有发布工作流、Cask 夹具 CI、Xcode 显式接线及版本契约。候选 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，本文 blob `c05d988b959b73117c638f71f8efeff414ce5771`。
- 八项责任边界仍可独立评审，签名生成与工作流接入分节点合理，短命令和入口交接文字都有具体用途。A10 替换仍是独立的隔离验收。上一稳定 appcast 基线的取值时序由架构稿 AU-R6-F10 处理。
- `/usr/local/bin/python3.14 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`git diff --check` 通过，未报告 `missing local link`。未执行候选尚未实现的任务命令、原生换包或真实 Homebrew/App Group 验收。只有无参 Ruby 校验入口按上文实际复现。

## Round 8 — 2026-12-20

## 📋 自动更新任务分解复评

📊 评分 7.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 🔴 必须修复

**AU-R7-F4 · P2 · OPEN** — `docs/topics/auto-update/tasks.md:81,96,100–111`，另见 `docs/topics/auto-update/architecture.md:115,119–120`。

- 已补手动触发的 `macos-26` 工作流、当次钥匙串、运行时生成的测试密钥、初装 DMG、更新 ZIP 和回环 feed、本地 tap、RC 分支及仅上传文字记录。按 `.github/workflows/release.yml:227–246,265–275,296–299` 临时导入 Developer ID、使用指定身份并始终清理的方式可复用，测试 EdDSA 密钥应与发布密钥分开。任务 5 负责最终 ZIP，任务 6 的 `render-appcast.sh` 消费 ZIP 并生成 feed，第 107 行应按此交接。
- 第 108 行指定的 `scripts/cask_real_brew_fixture.py:35–93` 仅提供 Debug 组件替换及 ad-hoc 重签等函数，没有隔离前缀或 tap 渲染入口。真实逻辑在 `scripts/test-cask-real-brew.sh:95–135` 的内嵌 Python，固定稳定 token。任务 7 只写同步夹具期望，任务 8 没有明确把这段逻辑提取出来或新增接收已签 DMG 的入口。照用现有准备函数会改写并重新签署候选。
- 第 107 行还明确跳过初装公证。Homebrew 7.0.21 [下载和解包](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/download.rb#L64-L80)及[隔离属性传播](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/download.rb#L114-L131)会处理本地来源，macOS [隔离实现](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/extend/os/mac/cask/quarantine.rb#L57-L101)未豁免本地 DMG。[Apple 默认启动策略](https://support.apple.com/en-us/102445)要求下载应用通过公证。Developer ID 签名本身不能证明无人值守 runner 可以首次启动该 App。现有 Debug 安装检查也没有提供这一证明。这是静态核查出的启动前提缺口，未观察到实际 CI 拒绝。
- 💡 给任务 7 或 8 明确分配接收成品 DMG、校验和及稳定或 RC token 的本地 tap 渲染入口，保留原签名。给 Cask 路径提供符合目标 runner 启动策略的候选及首次启动证据，例如在获准环境使用经公证并 staple 的隔离候选。明确隔离签名身份来源与不上传约束，普通 PR 的 Debug 夹具维持原用途。

**AU-R8-F4 · P2 · 新发现 · OPEN** — `docs/topics/auto-update/tasks.md:96,107–110`，同一用例见 `docs/topics/auto-update/architecture.md:119`。

- 第 96 行要求验证「领先 tap 不回退」。第 109 行只有安装记录 N、实际 App N+1、tap N 或 N+1。第一种在 [Homebrew 7.0.21 cask.rb:518–525](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/cask.rb#L518-L525) 因安装记录等于 tap 直接返回。第二种在 [932–959 行](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/cask.rb#L932-L959) 命中 bundle 与 tap 同版，可能刷新 Caskroom 记录。两次都不会验证实际版本高于可升级目标时是否回退。即便该比较分支回归，这组步骤也能通过。
- 💡 让安装记录、tap 和 Sparkle 升级后的短版本依次为 0.11.0、0.11.1、0.11.2。沿用两个 App 构建号 N、N+1，单独提供中间版 tap 夹具。验证升级后实际 App、helper 和回执未被降级替换。随后 tap 追平时断言不重装，允许 Homebrew 刷新自己的记录。

### 🟡 其他发现

无。

### 🟢 已关闭

- **AU-R6-F15 · CLOSED**。第 101–102 行和架构第 116–118 行要求回环服务全量请求日志、App 及子进程的出站连接记录，非回环即失败。隔离环境重启前删除 `SULastCheckTime`，开启自动检查做同条件、等时长正向对照，开关切换后重启分开统计，另验默认无 ZIP。见 [Sparkle 官方测试方法](https://sparkle-project.org/documentation/#6-test-sparkle-out)、[SPUUpdater.m:530–547](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L530-L547) 及 [583–585 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L583-L585)。进程归因不完整或 ATS、Sparkle 拒绝回环时停止并回到设计。候选工具尚未实证完整归因，本轮未认定零外联已实测通过。
- **AU-R6-F17 · CLOSED**。第 77 行逐字运行 `ruby scripts/check-release-preflight-workflows.rb .github/workflows/release-preflight.yml .github/workflows/release.yml`，退出 0。两个路径正确，只证明现有校验入口可运行。
- AU-R6-F13、AU-R6-F14、AU-R6-F16 沿用 Round 7 CLOSED。G0、G1、M1a、M1b、GT4-contract 与 GT4-impl 区分清楚。任务 2→3→4 串行承接工程和文案，6A 可先行、6B 依赖 5，8 汇合 2–7。T4 的 H1 排空、H4 窗口行为与第 31–32、112 行一致。

### 📝 评审摘要

- 独立冷上下文，T3 Code / Codex / `gpt-6.3-astra` / `high`。HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/auto-update/tasks.md` blob `f9483e0e166e2448d3b585a8a61daf87ab64a631`。
- 方法为审读四份候选、逐项追踪上一轮处置、比对发布与 Cask 现行脚本、静态走查 Homebrew 分支并运行已存在的定向入口。八项任务的责任边界仍便于分开评审，任务 6 按两节点、任务 8 按两种运行模式组织可行。基线解析与重跑阻断见架构 AU-R6-F10，修订后须同步第 76–77 行的节点与夹具。第 102 行的首次手动请求按首启询问还没弹出时执行。
- Python 3.14 运行 `scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`make check-whitespace` 和 `git diff --check` 均通过，未报告 `missing local link`。未运行尚待开发的入口、原生替换、Homebrew 或真实状态验收。未写 Beads 和 CEv1。

## Round 9 — 2026-12-20

## 📋 自动更新任务分解复评

评分：7/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 上轮处置

- **AU-R7-F4 · OPEN。** `docs/topics/auto-update/tasks.md:103–121,134–137` 已给出本地 tap 渲染器责任、只读 DMG/不重签以及 SHA、URI 和字节不变断言。候选改为 Developer ID 签名、公证、staple 的方向成立；Homebrew 7.0.21 [下载及传播隔离属性](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/download.rb#L64-L80) 不因本地来源跳过。每次经维护者授权、仅手动 `workflow_dispatch`、当次钥匙串清理、生产 Apple 签名与公证凭据、单独测试 EdDSA、仅上传文字证据，均在第 135–136 行写明，接线与 `.github/workflows/release.yml:227–275,296–299` 相符。真实 Homebrew 夹具调用兼容和签名后首次启动前提仍未落全，见 AU-R9-F4、F5；凭据术语统一见 AU-R9-F8。
- **AU-R8-F4 · CLOSED。** 三版本几何已修正：Homebrew 7.0.21 `installed=0.11.0` 与 `tap=0.11.1` 不等，单 App Cask 走自身更新判断；实际 plist 短版本 `0.11.2`、tap `0.11.1` 均为三段纯数字，`short_comparison=+1`，走领先分支且返回未过期；中间版复用初装 DMG，使错误重装真实表现为降级。追平 `0.11.2` 是另一个 `exact_versions` 路径。RC 的 `0.11.2` 对 `0.11.3-rc.1` 点分段数不等，纯数字前缀比较到 `2` 对 `3-rc` 停住，单段构建号也不能与四段 tap 比较，最终返回未过期。以上由 [cask.rb:518–525,888–999](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/cask.rb#L888-L999) 和 [upgrade.rb:41–76](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/upgrade.rb#L41-L76) 静态走查；实际验收的断言和 RC 输入另见 AU-R9-F6、F7。
- **AU-R8-F1、AU-R8-F2、AU-R8-F3 · 关联项已关闭。** 节点 B 为所有正式版生成资产；任务 8 第 130 行区分已显示询问时的零新增请求；GT4-contract 与 GT4-impl 仍区分已交付契约与装配实现。
- **AU-R6-F10 · 关联项仍 OPEN。** 任务 6 已列 release/preflight 两个工作流、两份 Ruby 检查、预检与分发测试；任务 5 已列打包脚本与正整数/同号行为所在边界，Widget、Shared framework、doctor、Cask 不需要改成会解释旧预检序号的消费者。仍须补齐 latest 异常、部分上传和 manifest writer，见同批架构草稿 AU-R9-F1–F3。
- AU-R6-F13–F17 沿用 Round 8 CLOSED。定向验证入口仍成立，测试矩阵覆盖出站对照、同意场景和隔离约束；不将尚未实现的入口视为已验证。

### 新发现

**AU-R9-F4 · P2 · OPEN · 归属任务 7。** `docs/topics/auto-update/tasks.md:103–124,148`；对照 `scripts/test-cask-real-brew.sh:119–129,394–425`。

- 事实：现有 real-brew 的 `Scenario.render` 接受自选模板。`legacy-first-upgrade` 下载并校验钉住的 v0.6.5 Cask 模板，再明确传入该参数验证旧卸载脚本。按新稿把内嵌渲染全部换成只收 `<tag> <dmg> <out-cask>`、使用现版模板的入口，会丢失这个输入。常规 Debug 夹具还传 ZIP，产品验收传 DMG；渲染器不能假设实际文件名与标签相符（中间版还必须复用另一标签的 DMG）。
- 影响：普通 PR 的真实 Homebrew 旧版首次升级回归会失去固定旧卸载行为，或因接口缺失而失败，与第 148 行维持现有夹具的承诺冲突。
- 修法方向：允许调用方选择现有模板，或只迁移通用调用、保留钉住的旧模板路径；测试覆盖稳定/RC token、异名成品和现有 ZIP/历史模板消费者。复用 `scripts/render-homebrew-cask.sh:8–33` 现有模板参数与 URL 改写，不更换签名候选。

**AU-R9-F5 · P2 · OPEN · 归属任务 8。** `docs/topics/auto-update/tasks.md:134–145`；同一前提见 `docs/topics/auto-update/architecture.md:134–139`。

- 事实：Developer ID 签名、公证及 staple 满足 Gatekeeper 信任要求，但并不预先回答正常的首次打开确认。Apple 明确把两者区分；同仓库的已签/已公证发布 Cask 验收，仍要在 `spctl` 通过后处理确认并检查 App 确实启动、Widget 已注册（`.github/workflows/release.yml:345–403`，历史 `c3fc9072`）。
- 影响：`brew install` 成功并不证明候选到达可点击 Sparkle 检查的状态；没有处理确认时，一次性 runner 可停在真实的首启窗口。
- 修法方向：在一次性 runner 的步骤明确正常确认与启动结果的判据，可复用现有已签 Cask 验收的确认边界；不剥离隔离属性、不改系统策略。〔[Apple：首次打开已下载软件](https://support.apple.com/en-us/102445)〕。

**AU-R9-F6 · P2 · OPEN · 归属任务 8。** `docs/topics/auto-update/tasks.md:142–146`；对照 `internal/installation/receipt.go:25–31`、`docs/topics/auto-update/architecture.md:88,91`。

- 事实：步骤 3 要求「回执仍是 0.11.2」，但 AgentDeck 的安装回执没有 App 版本字段；Sparkle 替换后它仍是初装回执。`brew upgrade` 不替换包时，原断言也无法区别确实比较了 `0.11.2 > 0.11.1` 和记载/解析的前提未满足而直接跳过。Homebrew 7.0.21 尝试刷新元数据，但 [refresh_self_update](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/installer.rb#L631-L649) 会在 URL 路径、原 Cask 定义等条件不满足时返回；单凭 Caskroom 未变化也不能判失败。
- 影响：任务的关键 A10 测量要么不可实现，要么会把「没进比较」当作「验证不回退」。
- 修法方向：升级前单独观测初装的 Caskroom 版本、当前加载的 tap/token 和 bundle 版本；对同一 Cask 给出可归因的比较分支证据或适当正向对照。升级后量 App、helper 为 `0.11.2`，AgentDeck 回执按字节或安装 ID、时间、路径、渠道保持不变；Caskroom 元数据独立记录。〔[Homebrew 7.0.21 比较分支](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/cask.rb#L901-L975)〕。

**AU-R9-F7 · P3 · OPEN · 归属任务 8。** `docs/topics/auto-update/tasks.md:137–147`。

- 事实：候选清单只有 0.11.0 和 0.11.2，但 RC 用例实际要初装 `0.11.2-rc.1`。不能只改 Cask 标签声称已安装 RC：如果复用 `0.11.2` 正式 DMG，Sparkle 看见同号正式版不会更新；如果复用 `0.11.0` DMG，也不再是被验的高构建号 RC。Cask 的 `agentdeck-app` 与 `agentdeck-app-rc` 还声明互斥（`packaging/homebrew/agentdeck-app.rb.tmpl:18–25`）。
- 影响：照任务列出的输入无法执行 RC→正式版。后续观察即使通过，也可能没有覆盖真正的 RC 迁移。
- 修法方向：为 `0.11.2-rc.1` 指定含同一回环测试公钥/地址、真实 RC 短版本和 `110201` 的已签/公证/staple 初装候选；明确清理稳定安装或分别在干净的一次性环境执行。核对实际 RC 初装版本、Sparkle 升正式版后的版本以及下一 RC tap 的目标。〔[Sparkle 2.11.0 只提供较新构建](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUAppcastDriver.m#L610-L613)〕。

### 评审摘要

- 独立冷上下文、只读设计复评；T3 Code / OpenCode / `openai/gpt-6.2-sol` / `high`。HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`；候选 `docs/topics/auto-update/tasks.md` blob `33fab6b58fcff4b23cf8522571aff81e7bb7dd9f`。
- 八项任务仍可分别评审：2→3→4 串行承接工程与文案；6A 可先行，6B 消费任务 5 的成品，任务 8 汇合 2–7 并按 GT4 两门禁安排联合验收。对照现行脚本、方案与源码走查；没有发现恢复旧基线解析、客户端自研资格或旧线不生成 appcast 的说法。
- 实际退出 0：`ruby scripts/check-release-workflow.rb .github/workflows/release.yml`；`ruby scripts/check-release-preflight-workflows.rb .github/workflows/release-preflight.yml .github/workflows/release.yml`；`bash scripts/test-release-preflight.sh`；`bash scripts/test-release-distribution.sh`（本地 Git 夹具）；`python3 -B scripts/test-cask-real-brew-fixture.py`（35/35）；`/usr/local/bin/python3.14 scripts/check-docs.py`；`bash scripts/check-topic-docs.sh auto-update`；`make check-whitespace`；`git diff --check`。无 `missing local link`。未执行 Homebrew、正式签名/公证、真实换包、尚未开发的入口或工作流。

## Round 10 — 2026-12-20

### 📋 自动更新任务分解复评

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 上轮发现处置

- **AU-R6-F10（关联项）· CLOSED**、**AU-R9-F1 · CLOSED**、**AU-R9-F2 · CLOSED**、**AU-R9-F3 · CLOSED。** `docs/topics/auto-update/tasks.md` 任务 6 节点 B（第 81–94 行）已完整同步架构修订：
  - `release` 作业由 `macos-build-number.sh "$GITHUB_REF_NAME"` 产出构建号并在 `gh release create` 前用 `gh api --paginate` 仅与已发布正式版比较后显式传 `--latest=true|false`；
  - `desktop` 作业按「零桌面资产首次上传（`appcast.xml` 最后上传）、资产齐全核对（含 `sign_update --verify`）后复用、其余一律停止并列出已有与缺失资产由维护者全删后重跑」执行，禁用 `--clobber`；
  - `.github/workflows/release-preflight.yml` 的 `evidence` 作业（传给 `scripts/release-preflight-manifest.rb create`）与 `desktop` 作业均改用 `macos-build-number.sh "v$app_version"`，同步列出 `scripts/check-release-workflow.rb`、`scripts/check-release-preflight-workflows.rb`（明确不再期望 `evidence` 传 `GITHUB_RUN_NUMBER` 并更新桌面 `APP_BUILD_NUMBER` 检查）、`scripts/test-release-preflight.sh` 与 `scripts/test-release-distribution.sh`，且测试覆盖更高标签无 release 仍传 `true`、旧线补丁传 `false`、资产复用与部分上传停止、预检清单构建号等于推导值。
- **AU-R9-F8 · CLOSED。** 任务 8（第 123 行）明确直装替换与隐私验收由维护者在独立测试 macOS 账号中以 `--sign-identity <dev-id>` 运行、不公证、不触碰 Homebrew，凭据引用 `docs/topics/auto-update/architecture.md` 凭据边界，与需求及架构完全一致。
- **AU-R7-F4 · CLOSED**、**AU-R9-F4 · CLOSED**、**AU-R9-F5 · CLOSED**、**AU-R9-F6 · CLOSED**、**AU-R9-F7 · CLOSED（按产品负责人第 9 轮后决定）。** 产品负责人裁定精简 Cask 联合验收：仅验证 Cask 模板声明 `auto_updates true` 并保留现有 real-brew 回归，不新建三版本公证验收工作流，不单独验收 `brew upgrade` 版本比较。核对结果：
  - 任务 7（第 97–115 行）仅负责在 `packaging/homebrew/agentdeck-app.rb.tmpl` 加入 `auto_updates true` 并同步 `scripts/test-macos-distribution.sh`、`scripts/cask_real_brew_fixture.py`、`scripts/test-cask-real-brew-fixture.py` 期望，明确 `scripts/test-cask-real-brew.sh` 内联渲染保持原样、CI `cask-real-brew.yml` 照旧，已删去 `render-local-cask.sh`；
  - 任务 8（第 121–133 行）已删除 `sparkle-acceptance.yml`、`--mode cask`、三版本几何（`0.11.1`）、RC 候选（`0.11.2-rc.1`）与公证候选流程，仅保留直装替换/隐私验收与 A7 联合验收；
  - 全文检索无已删除文件、参数、任务或用例的残留引用，与需求 A10 改写建议逐项一致。
- **既有已关闭项复核（AU-R6-F13–F17、AU-R8-F1–F4）· 无回退。** 门禁 G0/G1/M1a/M1b/GT4-contract/GT4-impl、2→3→4 串行承接共享工程与文案、6A/6B 分节点、进程级与回环双重取证及到期正向对照、`t6_xctest` 隔离命令与 xcresult 非零执行要求均保持完好。

#### 新发现

无。

#### 任务粒度、依赖与可执行性核对

- **粒度与依赖**：8 个任务各自范围紧凑、可独立评审；共享文件（`project.pbxproj`、`Localizable.xcstrings`、`DesktopCopy.swift`、`DesktopCopyTests.swift`）按 2 → 3 → 4 串行；任务 5 负责打包接口与 M1a 生产公钥；任务 6 节点 A 可并行、节点 B 依赖 5；任务 7 独立可并行；任务 8 汇合 2–7 并受 GT4-contract / GT4-impl 约束。范围精简后无悬空或失效依赖。
- **与 `ux/desktop-update.md` 一致性**：`docs/topics/auto-update/ux/desktop-update.md` blob 仍为 `c21290bea9f767751777cd5058981e4455fc6fec`，任务 3、4、8 对菜单项、设置组文案/绑定及手动检查同意语义的覆盖与其完全一致。
- **现有入口实测**：所有仓库内已存在的定向命令均原样实测通过（不触碰本机 Homebrew、真实 `~/.agentdeck` 或真实 App Group）；尚待开发的任务入口（如 `t6_xctest` 新测试类、`test-package-macos-app.sh`、`test-render-appcast.sh`、`test-sparkle-update-acceptance.sh`）按约定未运行。

#### 评审摘要

- **评审者与方法**：独立冷上下文、只读任务分解复评；T3 Code / Antigravity / Gemini 4 Neon / High。逐项核对 Round 9 十项处置、范围精简后的悬空引用、8 个任务的边界/依赖/命令可执行性，并实跑全部现有校验与夹具测试入口。
- **Reviewed state**：分支 `t3/auto-update-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`；未提交的 `docs/topics/auto-update/tasks.md` Git blob `1d33fdd4c67e1f680c79e9e96ddf7533cb37a89f`（参照 `docs/topics/auto-update/ux/desktop-update.md` blob `c21290bea9f767751777cd5058981e4455fc6fec`）。
- **验证命令与结果**：
  - `git hash-object` 核对四份文档 blob：退出码 `0`
  - `/usr/local/bin/python3.14 scripts/check-docs.py`：退出码 `0`（无 `missing local link`）
  - `bash scripts/check-topic-docs.sh auto-update`：退出码 `0`
  - `ruby scripts/check-release-workflow.rb .github/workflows/release.yml`：退出码 `0`
  - `ruby scripts/check-release-preflight-workflows.rb .github/workflows/release-preflight.yml .github/workflows/release.yml`：退出码 `0`
  - `bash scripts/test-release-preflight.sh`：退出码 `0`
  - `bash scripts/test-release-distribution.sh`：退出码 `0`
  - 任务 7 稳定与 RC 四参数 `bash scripts/render-homebrew-cask.sh` 临时目录渲染：退出码 `0`
  - `python3 -B scripts/test-cask-real-brew-fixture.py`：退出码 `0`（35/35 OK）
  - `make check-whitespace` 与 `git diff --check`：退出码 `0`
- **未覆盖范围**：本轮为只读任务分解复评，未修改任何工作树文件，未执行尚待开发的脚本与测试、未执行 Homebrew 命令、真实替换、签名/公证或 CEv1 门禁。
