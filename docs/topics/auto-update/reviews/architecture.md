---
status: active
topic: auto-update
subject: architecture.md
---

# architecture.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：4/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **AU-R1-F4**｜严重度：P1
  - **位置**：`docs/topics/auto-update/architecture.md` 第 45–197 行（同步涉及 `tasks.md` 任务 5、8、11）
  - **风险**：规则与契约变更清单将被任务 5/8/11 写入现行项目规则、产品契约和使用手册，但逐条对照原文后存在四类缺陷：(1) **C4 边界放宽**：第 124–127 行把 `docs/specs/cli-design.md:4974-4976` 原有的 `stable-release` 限定删去，改写为泛化的 `for application updates`，同时缺失本仓库 GitHub Releases 目的地限定；(2) **R1 漏覆场景与文案缺失**：`ux/desktop-update.md:55` 允许自动检查关闭时手动点击「立即检查」，但现行 `.agent-instructions/project-rules.md:271-272` 仅放行 `when that check is explicitly enabled`，R1a（第 55–57 行）仅补了 CLI `agentdeck update check`（且插入位置破坏原句结构与 `it` 指代），漏掉了桌面手动立即检查；R1c（第 68–70 行）要求同步修改 `Runtime topology`（`.agent-instructions/project-rules.md:265-268`）却未给提案文案；(3) **C2、C4、M1 跨层文案自相矛盾**：C2（第 100–103 行）前称「第 2、3 层生效时不再需要修改」，后称「第 1 层暂时保留、随第 2、3 层逐步删除」；C4（第 122–127 行）在第 1 层提案里已写入第 2 层下载句；M1（第 171–177 行）在第 1 层提案里已删除「从不下载、安装、替换、重启」，却在说明中称第 2、3 层才删；且 `tasks.md` 任务 8、11 均未列出更新 C2、C4、M1；(4) **漏列受影响契约位置与现状行号误归**：漏列 `docs/specs/cli-design.md:310-314`（状态根 `backups/` 目录树新增 `pre-update/`）与 `docs/specs/cli-design.md:4420-4448`（类型化 `error.code` 表新增 `update_*` 错误码）；第 147 行将 `docs/specs/cli-design.md:526` 的 “Signed or notarized archives ... remain later release work” 误归入 `Desktop Channel`（实际位于第 530 行 `### Release and Distribution` 之前的安装小节）。
  - **依据**：`.agent-instructions/project-rules.md:265-274`；`docs/specs/cli-design.md:138-148,154-159,310-325,526,602-606,3208-3217,3244-3247,4420-4448,4974-4976`；`docs/specs/cli-manual.md:58,1513-1518,1711-1715,1805-1850`。
  - **建议修复**：(1) 在 C4 中恢复 `stable-release` 与本仓库 `GitHub Releases` 边界；(2) 重写 R1 完整替换段，同时覆盖桌面开关启用、桌面手动立即检查与 `agentdeck update check`，并给出 `Runtime topology` 精确增补文案；(3) 统一 C2、C4、M1 各层增量文案并与 `tasks.md` 任务 5、8、11 严格一一对应；(4) 补列 `cli-design.md` 状态根目录树与错误码表变更，修正第 147 行的位置归属。
  - 处置：OPEN

- **AU-R1-F5**｜严重度：P1
  - **位置**：`docs/topics/auto-update/architecture.md` 第 207–225、279–309、544–545 行（同步涉及 `requirements.md` 第 99–118 行与 `tasks.md` 任务 3、6）
  - **风险**：作者在「未解决与未验证」中把两项直接决定隐私契约与可行性的问题推迟到实现阶段，按版本契约「依赖与装配顺序」第 3 条这足以阻塞设计通过：(1) **跳转主机名单未固化且缺少跳转细节**：第 209、282、544 行仅写「GitHub 资产主机 / 主机名单」，未列出任何具体允许主机名，且未区分「AgentDeck 初始请求无查询参数」与「GitHub 释放资产 302 跳转 URL 自带签名查询参数」的规则（若一概拒绝跳转 URL 查询参数，真实下载必败），未规定跳转次数上限、跳转时剥离 Go `net/http` 自动附带的 `Referer` 头以及固定 `User-Agent` 的字面值；(2) **离线公证校验在普通用户 Mac 上未定型且存在隐蔽外联风险**：第 221–225、307–309、545 行未选定离线验证 staple 票据的接口，并称「否则须把该请求写入上表并重新取得授权」。现行打包脚本 `scripts/package-macos-app.sh:79-82,211-212` 使用的 `xcrun stapler` 依赖 Xcode/Command Line Tools，普通用户机器默认不可用（调用会失败或弹出安装 CLT 对话框）；而 `spctl --assess` 或默认 Security 评估可能经 `syspolicyd`/`trustd` 触发 CloudKit/OCSP 对外请求，直接违背已承诺的零外联边界；(3) **下载前二次取清单未同步到隐私表且缺少版本变动拒绝规则**：第 288 行下载流程先「再次取清单」，但第 211 行对照表仅写「下载 ZIP，仅一次」，且未规定二次清单版本与用户点击确认的版本不一致时必须中止并刷新界面，避免静默下载未经确认的版本（违背 R1b `for one named release`）。
  - **依据**：版本契约 `docs/topics/v0-11-0-contract/tasks.md`「依赖与装配顺序」第 3 条；`scripts/package-macos-app.sh:79-82,211-212`；`docs/topics/auto-update/architecture.md:207-225,282-309,544-545`。
  - **建议修复**：设计通过前必须：(1) 依据 GitHub 官方文档在本文中固化完整主机白名单、HTTPS 强制、最大跳转数、跳转 `Referer` 清除、初始无参 vs 跳转签名 URL 带参规则及固定 `User-Agent` 字符串；(2) 确定不依赖 Xcode/CLT、在普通 macOS 上可证明零外联的离线公证校验机制（例如离线核验签名链与 bundle 内已 staple 票据对 CDHash 的绑定，并给出可复现的零网络验证方法与测试信任锚注入方案）；(3) 在隐私对照表中如实登记下载前的二次清单检查，并规定清单版本变动时中止下载并提示用户重新确认。
  - 处置：OPEN

- **AU-R1-F6**｜严重度：P1
  - **位置**：`docs/topics/auto-update/architecture.md` 第 134–141、263–277、298–309 行（同步涉及 `requirements.md` 第 121–129 行与 `tasks.md` 任务 3、12）
  - **风险**：安全与完整性校验存在三处具体反例：(1) **内嵌 helper 校验在真实发布包上必败**：第 304 行要求「内嵌 helper 存在、为普通文件，且同样满足第 2 条」，而第 2 条（第 300–301 行）要求用当前运行 App 的指定要求评估并匹配 App 的 bundle 标识（`com.kitdine.agentdeck`）。但核对 `scripts/package-macos-app.sh:138-167`，`sign "$helper"` 签署无 `Info.plist` 的独立 Mach-O 二进制 `Contents/Helpers/agentdeck` 时未传 `-i`，其 codesign 标识为 `agentdeck`，并非 `com.kitdine.agentdeck`，拿 App 指定要求评估 helper 会 100% 误拒真实官方包；(2) **无签名清单（D8）可绕过快照与系统版本门禁、注入非法链接**：第 274–276 行断言「伪造清单最多能让下载失败或指向旧版」，反例是 `verify`（第 298–309 行）只验证了 `version`，从未从已签名 bundle 交叉验证 `core_schema`、`sessions_schema` 与 `minimum_macos`——若清单被篡改或发布工作流漏改 `core_schema`，客户端会跳过迁移提醒与更新前快照直接换入已签名新版并迁移状态库，破坏 A10；同理篡改 `minimum_macos` 可绕过系统要求；`release_page` 仅限「位于本仓库」（第 273 行）允许指向公开仓库内第三方创建的 issue/PR 评论，且未限定 `archive.name == "AgentDeck_" + tag + "_universal.zip"` 并由硬编码仓库前缀拼装下载 URL；(3) **`direct_app` 登记缺少官方签名信任锚与 Cask 冲突检查**：第 136 行要求仅官方签名与公证的 App 可登记，第 300–301 行又规定不在代码中写死 Team；但在首次登记时，与自身指定要求比对恒为真，无法阻止任意其他 Developer ID 签名包或独立命令行调用 `install register --channel direct_app` 登记，也未校验是否与现有 Homebrew Caskroom 安装重叠（如回执丢失后抢占 Cask 目录）。
  - **依据**：`scripts/package-macos-app.sh:46,138-167`（Team ID `N2FZ2FNRTU` 与 `sign "$helper"`）；`internal/installation/install.go:307-312`；`docs/topics/auto-update/architecture.md:134-141,263-277,298-309`。
  - **建议修复**：(1) 修正 `verify` 第 5 条：校验内嵌 helper 被外层 App `--deep --strict` 封闭覆盖、启用 hardened runtime、与当前 App 同 Team 且匹配 helper 预期签名标识（`agentdeck` 或运行中 helper 的指定要求），并明确 `AgentDeckWidget.appex` 同 Team 校验；(2) 将 `core_schema`/`sessions_schema`（写入已签名 `Info.plist` 键值）和 `LSMinimumSystemVersion` 纳入已签名 bundle 离线交叉核验，与清单不一致即拒绝；锁定 `release_page` 为 `https://github.com/kitdine/agent-deck/releases/tag/<tag>`，锁定 `archive.name` 与客户端硬编码下载 URL 拼装，并在 D8 诚实记录无清单签名时的冻结/隐匿更新残余风险；(3) `direct_app` 登记明确校验标准 `.app` bundle、固定官方 Team ID（生产固定、测试可注入）、`com.kitdine.agentdeck`、已公证 staple、非 `~/Downloads`/只读/Translocation/不可写，以及不与 Homebrew Caskroom 记录冲突。
  - 处置：OPEN

- **AU-R1-F7**｜严重度：P1
  - **位置**：`docs/topics/auto-update/architecture.md` 第 258–260 行（同步涉及 `ux/cli-update.md` 第 129 行与 `tasks.md` 任务 2）
  - **风险**：文档规定「`brew` 命令中的 formula 或 cask 名取自回执登记的路径所在的 Cellar 或 Caskroom 记录，稳定与 RC 分别给出各自的名字。判定不调用 `brew`」。但核对现行 Cask 模板与回执结构，Cask 把 `AgentDeck.app` 安装到 `/Applications/AgentDeck.app` 并登记 `/Applications/AgentDeck.app/Contents/Helpers/agentdeck`，回执路径根本不在 `Caskroom` 内，且 `installation.json` 不含 cask token 字段。按本设计，所有 `homebrew_cask` 安装都无法推导出 `agentdeck-app` 或 `agentdeck-app-rc`。
  - **依据**：`packaging/homebrew/agentdeck-app.rb.tmpl:47-63`；`internal/installation/receipt.go:25-31`；`internal/installation/installation.go:88-105`（仅 `homebrew_formula` 路径位于 `Cellar/<formula>/<ver>/bin/agentdeck`）。
  - **建议修复**：为 `homebrew_cask` 设计真实可行的离线 token 推导规则（例如按常见 Homebrew 前缀/`HOMEBREW_PREFIX` 检查 `Caskroom/agentdeck-app` 与 `Caskroom/agentdeck-app-rc` 记录，结合当前构建版本是否含 `-rc.` 交叉校验，并定义当非标准前缀下两者均不可确认时的安全兜底命令与提示），同步修正 `ux/cli-update.md` 数据来源说明。
  - 处置：OPEN

- **AU-R1-F8**｜严重度：P1
  - **位置**：`docs/topics/auto-update/architecture.md` 第 311–337 行（同步涉及 `tasks.md` 任务 13、14）
  - **风险**：替换、确认与中断恢复流程存在四处会触发故障或破坏恢复性的缺口：(1) **锁内快照自死锁**：更新进程在步骤 3 持排他 `ownership.lock` 后，若步骤 4 通过现有 `platform.GuardStateRoot` 打开状态库，同进程内新开 fd 请求共享 `flock` 会在 macOS 上与自身排他 `flock` 冲突并在 5 秒后报 `ownership_busy`；同时未体现 T4 协议第 4 条（数据维护须在安装独占锁之后按序取维护屏障，且 `mode=ro` 在 WAL 未合并场景下的备份约束）；(2) **步骤 4–6 故障路径与 TOCTOU 缺口**：步骤 4 失败仅写「中止」未重启已退出的旧 App；步骤 5 将 bundle 移入目标父目录（通常 `/Applications/`）后，步骤 6 仅重跑「签名校验」而非完整离线 `verify`；若步骤 5 在 `RENAME_SWAP` 与把旧 bundle 移入 `updates/` 之间崩溃，旧 bundle 滞留在目标父目录同级暂存路径，而第 332 行恢复逻辑只检查 `updates/`；(3) **新 App PID 跟踪、确认检查点与回滚重取锁未闭环**：macOS 上用 `/usr/bin/open` 拉起 `.app` 时 `open` 会立即退出，更新进程无法获得新 App 真实 PID（与第 330 行「只结束自己启动且记录了进程号的进程」冲突），且未定义确认令牌的私有传递机制；未在 `apps/macos/AgentDeckApp/AgentDeckApp.swift:415-480` 的启动链中限定确认必须严格早于 `resolveStateRoot()` 与 `refreshCoordinator.startInitialRefresh()`；步骤 8 60 秒超时后重新请求 5 秒排他锁若遇并发 CLI 占用，无重试或兜底策略；(4) **换入后中断恢复含糊**：第 332–334 行「换入之后、确认之前中断则由当时在场的 bundle 决定」未说明当目标路径已是新 App 且用户手动打开它时如何处理（运行中 App 无法自我换回，且若新 App 崩溃无法启动，用户缺少明确的 CLI/恢复指引）。
  - **依据**：`internal/platform/ownership_lock.go:42-86`；`internal/platform/state_ownership.go:98-112`；`internal/store/store.go:853-862`；`apps/macos/AgentDeckApp/AgentDeckApp.swift:415-480`；`docs/topics/auto-update/architecture.md:311-337`。
  - **建议修复**：补全状态机级协议：(1) 明确步骤 4 复用已持有的排他 `ownership.lock` 而不重入 `GuardStateRoot`，并与 T4/T2 维护屏障顺序一致；(2) 明确步骤 4/5/6 任意失败均释放锁并重启旧 App，步骤 6 执行完整离线复核，日志同时记录同级暂存路径与 `updates/` 备份路径；(3) 明确可获得新 App 真实 PID 的 macOS 启动方式、私有确认令牌传递、早于一切状态打开的精确确认检查点，以及步骤 8 回滚重取锁的有界重试与失败诊断；(4) 以「日志阶段 × 在场 bundle 版本 × 旧副本位置」给出完整无歧义的中断恢复矩阵。
  - 处置：OPEN

- **AU-R1-F9**｜严重度：P1
  - **位置**：`docs/topics/auto-update/architecture.md` 第 339–347 行（同步涉及 `requirements.md` 第 143–149、160–162 行、`ux/cli-update.md`、`tasks.md` 任务 13、15）
  - **风险**：更新前状态快照与恢复契约存在三项阻塞 A10 的缺口：(1) **恢复命令缺席且时机倒置**：第 346 行把显式恢复命令细节推到「第 3 层契约 C7c 中定稿」，既未写入 `ux/cli-update.md`，也未在 `tasks.md` 分配开发任务；现行 `backup restore`（`internal/backup/backup.go:530`）仅支持加密 `.adb` 归档，不认 `backups/pre-update/<旧版本>/agentdeck.sqlite3` 裸库，且降级恢复须由**旧版**（v0.11.0 本身）执行，不落地则 A10 无法演练「旧版加快照恢复」；(2) **恢复路径缺失密钥与副文件处理**：快照依赖同机 `credential.key` 解密库内密文，若恢复到「空目录」而不处理 `credential.key`，旧版打开将报 `credential_key_missing`；若采用「用户确认后替换」覆盖原 `~/.agentdeck/agentdeck.sqlite3`，未定义排他锁下清理 `-wal`/`-shm`、处置不兼容 `sessions.sqlite3` 与 `serving` 缓存，也未核对 `.agent-instructions/project-rules.md:315-316` 对恢复目标的约束；(3) **目录权限错误与 `sessions_schema` 遗漏**：第 340 行把 `backups/pre-update/<旧版本>/` 目录权限写成 `0600`（缺少目录执行位，违反 `docs/specs/cli-design.md:364-366` 的目录 `0700`/文件 `0600` 规则）；清单含 `sessions_schema`（第 272 行）却仅在 `core_schema` 上升时做快照，未定义 `sessions_schema` 上升时的兼容与回退策略；「保留最近一份」未写明须在新版确认成功后才裁剪旧快照及同版本重试的原子覆盖策略。
  - **依据**：版本契约 `docs/topics/v0-11-0-contract/tasks.md` A10；`internal/backup/backup.go:530-660`；`docs/specs/cli-design.md:364-366`；`.agent-instructions/project-rules.md:314-316,476-478`；`docs/topics/auto-update/architecture.md:272,339-347`。
  - **建议修复**：在本架构文档定稿更新前快照的目录 `0700`/文件 `0600` 权限、裁剪时机、`sessions_schema` 策略，以及显式恢复命令的完整契约（清晰处理 `credential.key`、WAL/SHM、会话库与 serving 缓存，并确保不把安装成功等同于数据可降级），同步补充至 `ux/cli-update.md` 与 `tasks.md`。
  - 处置：OPEN

- **AU-R1-F10**｜严重度：P1
  - **位置**：`docs/topics/auto-update/architecture.md` 第 314–323、364–384 行（同步涉及 `tasks.md` 任务 13）
  - **风险**：对照 T4 进程交接协议草稿（T4 工作区 `docs/topics/helper-resident-service/architecture.md`「进程交接协议」与用户已定方向「App 托管只读常驻进程、随 App 退出、不安装 LaunchAgent」），T6 的假设 H1–H10 与步骤 2 有多处实质出入，直接照此实现会在第 3 层集成时冲突：
    - **H1 与步骤 2（有出入且时序倒置）**：T4 常驻进程是 App 经匿名管道托管的只读子进程，不含扫描/写者、无外部退出 RPC，由 **App 自身**转 `draining`、取消在途读取/探测/App 扫描兴趣、关管道回收只读子进程（2 秒终止、5 秒强杀句柄）、停止 OTel `telemetry serve --owner app` 与有限 helper、关闭 `ownership.lock` 后退出。但 T6 第 314 行先让 App 退出、第 321 行又让外部更新进程「请求 T4 常驻进程收敛并退出」，主体与顺序均不成立；且超时不一致（T6 写 30 秒，T4 建议 60 秒）。
    - **H2（有出入）**：长期持有共享 `ownership.lock` 的是 App 而非 T4 只读子进程（空闲子进程持零锁零 Store）；T4 交接第 3、4 条明确禁止仅凭 EOF/ack/PID 消失之一认定安全，要求 T6 在 App 外核实旧 App 及其相关子进程实际退出后再取安装独占锁，且数据维护须再取维护屏障。
    - **H3（有出入）**：T4 中 CLI 不启动也不依赖常驻进程，且 T4 不提供跨进程「维护保持」来阻止并发重启；T4 第 4 条要求 T6 自行检测并发重启并返回 `blocked`。
    - **H7（已过时）**：用户已定仅 App 托管，无独立托管方。
    - **H9（T4 未覆盖）**：T4 交接未约定睡眠唤醒中途的单调时钟语义（且 macOS 上 Go 单调时钟 `CLOCK_UPTIME_RAW` 休眠期间暂停，与墙钟不同），需双方明确超时时钟口径。
    - **已满足项**：H4（受现有所有权锁与 T4 第 4 条不阻断无关 CLI 查询支持）、H5（T4 匿名管道与 `hello/ack` 构建身份握手满足）、H6（受 T4 禁止强杀卡死写者及禁止按 PID/年龄强删锁约束）、H8（无 LaunchAgent，已确认）、H10（Widget 不持所有权锁，且 `apps/macos/AgentDeckApp/AgentDeckApp.swift:419-440` 已有 Release 启动 `pluginkit -a` 与时间线重载）。另注意现行 `apps/macos/AgentDeckApp/AgentDeckApp.swift:481-485` 的 `applicationWillTerminate` 先关 `ownershipSession` 再停 `refreshCoordinator` 与 `telemetrySettings`，交接退出路径不能沿用该倒序。
  - **依据**：T4 草稿 `docs/topics/helper-resident-service/architecture.md` 第 17–32、48–56 行；`apps/macos/AgentDeckApp/AgentDeckApp.swift:419-440,481-493`。
  - **建议修复**：按 T4 交接协议重写步骤 2（由 App 先完成 `draining` 排空只读子进程、有限 helper 与 OTel listener，交接启动外部更新进程后释放 `ownership.lock` 并退出，更新进程在外部核实退出后再取独占锁），统一 60 秒交接超时与睡眠时钟口径，并逐条更新 H1–H10 状态表。
  - 处置：OPEN

- **AU-R1-F1（引用，全文见需求评审记录）**｜严重度：P1：本文第 7–11、20、29–33、55、114、151、224、344、412–540、548 行仍把 D1–D12 与三层用户授权列为未决提案（包括第 29–33、548 行仍把 R1a 作为待定解释），须按 2026-12-19 真实用户决定（Beads `ad-v0-11-0-contract-assemble`）更新为已定决策。处置：OPEN
- **AU-R1-F2（引用，全文见需求评审记录）**｜严重度：P1：本文第 134–141、247–256 行把未登记的官方直装 App 混入「无入口」的 `unavailable` 能力态，未禁止 `~/Downloads` 路径，且未定义 App 内完成 `direct_app` 登记后当前实例从 `~/.agentdeck-dev` 切换到 `~/.agentdeck` 的会话交接机制。处置：OPEN
- **AU-R1-F13（引用，全文见桌面界面评审记录）**｜严重度：P1：本文 M2（第 188 行）登记入口文案「将此 App 设为本机安装」与 `ux/desktop-update.md` 内部按钮文案不统一，需同步对齐。处置：OPEN
- **AU-R1-F14（引用，全文见命令行界面评审记录）**｜严重度：P1：本文第 350–360 行仅列出两个公共更新命令及错误码名，需同步补充更新前快照恢复命令与 CLI JSON 契约细节。处置：OPEN

#### 🟡 建议改进

- **AU-R1-F11**｜严重度：P2
  - **位置**：`docs/topics/auto-update/architecture.md` 第 286–295、345、350–362 行（同步涉及 `ux/desktop-update.md` 第 86–87、130–144 行）
  - **风险**：按 `docs/documentation-workflow.md:403,492`，架构必须对界面提出的每一项数据需求给出明确供给契约或拒绝理由。核对 `ux/desktop-update.md:130-144`：(1) 缺少内部下载子命令的流式进度 JSON/NDJSON 协议；(2) 第 354–357 行的 12 个类型化错误码缺少「空间不足」错误码及携带所需字节数的 `details` 结构（界面需要显示具体空间大小）；(3) 缺少「上次更新结果（成功、已恢复）」结果记录文件的路径、JSON 格式、权限与消费清理契约；(4) 缺少 12 个错误码到界面失败粒度的归并表；(5) 第 292 行「App 启动时发现残留，都会删除暂存内容」与 `ux/desktop-update.md:86-87`「『稍后』保留已验证的暂存，下次打开设置时仍显示待安装」在重启 App 后冲突，且未处理开关关闭时手动下载并选「稍后」的暂存清理入口。
  - **依据**：`docs/documentation-workflow.md:403,492`；`docs/topics/auto-update/ux/desktop-update.md:86-87,130-144`；`docs/topics/auto-update/architecture.md:286-295,345,350-362`。
  - **建议修复**：补齐内部子命令的 JSON/NDJSON 线协议、空间不足错误码/details、更新结果记录文件格式与错误码归并表；明确用暂存元数据区分「已通过校验的待安装暂存」与「未完成中断残留」，消除与「稍后」语义的冲突，并定义显式清除暂存机制。
  - 处置：OPEN

#### 🟢 优点

- 核心边界设计克制清晰：坚持仅由 Go helper 单一文件 `internal/update/fetch.go` 发起 HTTP 请求，维持 Swift 进程零网络边界、不引入 Sparkle 新依赖、不向桌面快照线格式塞入更新字段。
- 识别出暂存 bundle 目录名不得以 `.app` 结尾这一真实 macOS 工程坑，避免 LaunchServices/PlugInKit 把暂存副本错登为第二个 Widget 宿主。
- 按 0–3 四层解耦基础设施与需修约功能，并用显式错误码而非解析自然语言驱动桌面界面。
- 规则与契约变更清单中 R1、C1、C2、C3、C4、C5、C8、C9、M1、M2、M3 的现行原文引用均与基线文件逐字一致（除 C6 第 147 行小节归属偏差）。

#### 📝 总结

- **评审者与方法**：独立冷上下文评审 Worker（Antigravity harness，模型 Gemini 4 Neon，XHigh 档位）。逐条核对 `.agent-instructions/project-rules.md`、`docs/specs/cli-design.md`、`docs/specs/cli-manual.md`、`.github/workflows/release.yml`、`scripts/package-macos-app.sh`、`packaging/homebrew/agentdeck-app.rb.tmpl`、`internal/installation/`、`internal/platform/`、`internal/store/`、`internal/backup/`、`apps/macos/` 以及 T4 进程交接协议草稿。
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
- **未覆盖范围**：本轮为设计文档只读评审，未运行测试套件、未构建或签名 App、未实测 GitHub 跳转主机或 macOS 离线公证 API、未运行 `brew`；对照的 T4 进程交接协议仍为未过评草稿。

## Round 2 — 2026-12-19

### 📋 文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 严重问题

- **AU-R1-F6（P1，复核仍未关闭）**。位置：`docs/topics/auto-update/architecture.md:54-59,79-83`。
  - 场景与风险：Homebrew 在非默认前缀，Cask 投放到应用程序目录，账号回执丢失或另一有写权限的账号从 Finder 启动，GUI 环境没有该前缀。枚举的两处默认 Caskroom 均无命中，签名、公证和路径检查却都能通过。此时可能给 Homebrew 持有的同一路径发直装回执并自替换。
  - 依据：`packaging/homebrew/agentdeck-app.rb.tmpl:43-63` 把同一官方包放到 appdir，并在用户账号下另登记。`internal/installation/receipt.go:25-35` 的回执不含前缀。`docs/specs/cli-design.md:633-642` 明确 Homebrew 在所有权锁外换包。第 57 行的未知 token 退路仅适用于已知渠道，第 58 行未定义搜索覆盖未知时如何拒绝直装。
  - 建议修复：把已确认冲突、来源仍不确定与可登记分开，明确缺少前缀或归属证据时的安全判据。不能仅因有限目录没有匹配就转为直装。用无回执、GUI 无前缀的自定义前缀 Cask 与正常无回执官方直装作一对验收样本，保留后者的登记入口。
  - 处置：OPEN
- **AU-R1-F8（P1，复核仍未关闭）**。位置：`docs/topics/auto-update/architecture.md:132-146`、`docs/topics/auto-update/ux/desktop-update.md:54-56`。
  - 场景与风险：更新器先持久写 prepare，再向已登记的同级暂存复制新包。断电或磁盘耗尽时可能仅有半个包，原位旧包完整，根本尚未写 swap_intent。矩阵只列同级空或为新，半包无法通过新身份校验，按末行会持续阻止真实根。重放同一校验或重放旧 App 都无法改变该残留。
  - 依据：第 132 行先记日志后复制，第 134 行规定交换前必有持久意向。第 141、146 行未区分未完成的自有临时对象与交换后身份漂移。第 137 行只给出私有更新器的 `--recover` 参数，未说明 App 无法打开时如何从安装账号定位该可执行文件并处理这类残留。
  - 建议修复：在意向前单列复制未完的分支，以交接锁、事务归属、原位旧包和无交换意向为判据。可核验的临时对象隔离或清除，未知对象保留，给出安全重开旧版的条件。补可从 App 外找到的离线恢复命令和说明，注入复制中断、再次恢复与同名异物三例。
  - 处置：OPEN
- **AU-R1-F9（P1，复核仍未关闭）**。位置：`docs/topics/auto-update/architecture.md:48-50,145,150-154`、`docs/topics/auto-update/ux/cli-update.md:55-76`。
  - 场景与风险：新版已确认、已迁移，在原路径继续运行。用户按说明从另一目录的官方旧 App 调用内嵌 helper 列快照并恢复。旧 helper 不匹配回执，默认选隔离根，明确读取真实根下的快照及原密钥又会被拒。直接绕过守卫读取将破坏现有真实数据隔离。空目标不能解决源的权限问题。
  - 依据：`docs/specs/cli-design.md:318-348` 禁止非所有者读取真实根及后代。`internal/installation/installation.go:60-88` 按物理可执行路径判定，`internal/installation/state.go:24-42` 选择根，`internal/platform/state_ownership.go:75-113` 与 `internal/credentialvault/vault.go:174-180` 执行守卫。快照保留锁不授予所有权。第 153 行还允许与普通使用并行。
  - 建议修复：定稿一条不绕过守卫的可执行链。例如由持有效共享会话的现任所有者核验并提供受限的恢复输入，旧 helper 仅验证并打开隔离目标。也可明确必须先经批准恢复旧版同路径所有权，并同步修正并行承诺。列举与恢复都要指定源、授权、持锁期和拒绝码，实测已迁移新版仍在原位、旧版在别处及密钥失配。
  - 处置：OPEN
- **AU-R2-F3（P1）**。位置：`docs/topics/auto-update/architecture.md:68-71,90-96,100`、`docs/topics/auto-update/ux/cli-update.md:101-119`。
  - 场景与风险：用户检查后隔日再按下载，期间维护者在同一标签替换了 ZIP 和清单，版本号不变。检查 helper 已退出。按当前输出，App 仅得到版本、发布页、能力与下一步，无法向新 helper 证明第一次的 build、大小、摘要与系统及 schema 元组，二次检查可能把新清单与自身比较。
  - 依据：第 70 行要求对照完整原始元组，差异必须零 ZIP。第 93 行和公共成功信封没有这些字段，第 94 行只定义了下载进度及终态，第 95 行的 `ready.json` 要到下载完成才存在。未定义 App 专用检查回包或可绑定当前展示结果的本地记录引用。
  - 建议修复：补 App 专用检查结果与下载请求之间的不可混用引用或完整规范元组，绑定安装身份和当前展示代，定义重启、后到检查、缓存失效时的再确认。断言同版本变更摘要或 build、旧窗口点击均不能误发 ZIP 请求。
  - 处置：OPEN
- **AU-R2-F2（引用，P1）**。`docs/topics/auto-update/architecture.md:128,158` 须保留 T4 H10 对 A10 的签名实证门槛，详见需求复评。处置：OPEN

#### 建议改进

- **AU-R1-F11（P2，复核仍未关闭）**。位置：`docs/topics/auto-update/architecture.md:94-97,110-113,133,141`、`docs/topics/auto-update/ux/desktop-update.md:49-56`。
  - 场景与风险：旧 App 已排空退出，独占锁被占用，或锁内快照因空间不足而失败。更新器按协议重启旧 App。旧进程已无法消费失败帧，新实例无法区分使用中、备份失败、空间不足与已回换，无法准确提示重试或所需空间。
  - 依据：持久 `result.json` 仅有 installed、rolled_back、recovery_required 和版本时间等字段，没有未交换失败、原因或空间详情。NDJSON 只供下载使用，错误码表没有跨重启交付机制。
  - 建议修复：在重启前持久提交按安装和事务绑定的失败类别、版本及受限详情，明确与 ready 和恢复状态的优先级、重试与消费。覆盖旧 App 退出后独占拒绝、备份失败与空间不足三条重开路径。
  - 处置：OPEN
- **AU-R2-F1（引用，P2）**。`docs/topics/auto-update/architecture.md:56-57,92-93` 的渠道动作需区分稳定版信息与 RC 命令效果，详见需求复评。处置：OPEN

#### 优点

两跳网络边界、严格元组、生产与测试信任锚、嵌入 helper 独立标识、双架构票据及签名元数据均已有设计。独占句柄复用、同级备份、真实子 PID 和先持久确认后开放状态修正了原顺序。

#### 总结

- 评审者与方法：同一 Codex harness 的全新冷会话，GPT-6.3 Astra（xhigh），与修复者 GPT-6.2 Sol 不同模型。只读复评上轮发现与修订增量。指定工作树无 CodeGraph 索引，按契约、定向源码和标本核对。采用契约 blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534` 和 T4 blob `8915015aec072b4e519ff00934c92e0480bfc7e1`。核对打包、SDK 声明、锁、SQLite 在线备份、回执和故障时序。上述问题阻断可恢复性和确认语义。
- Reviewed state：`t3/auto-update-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27` 加未提交的 `docs/topics/auto-update/architecture.md` blob `15e493e3470a262af687fd52351ab6da23f44593`。
- 证据命令与退出码：`git hash-object` 核对五份文档与标本清单，均匹配，退出 0。`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`make check-whitespace`、`git diff --check` 均退出 0。`node --test prototype/src/autoUpdate.test.js` 退出 0（3/3）。`node prototype/tools/auto-update-specimens.mjs --check` 退出 0（通过 Node 预加载仅把浏览器临时目录重定向到授权暂存区，使用现有离线单文件，21/21 复渲字节及清单一致）。
- 未覆盖范围：未跑 Go、Xcode、Homebrew 操作或外部下载，未访问真实安装、用户状态或 App Group。未实测签名票据、联网、替换和恢复，未执行 A7、A10 或 CEv1 门禁。

#### 上轮发现处置

- AU-R1-F1 CLOSED。`docs/topics/auto-update/architecture.md:9-17,36-50` 已按全部三层定稿，保留逐层生效条件。
- AU-R1-F2 CLOSED。`docs/topics/auto-update/architecture.md:54-59` 拆出独立登记资格，限制 Downloads 等位置，并规定旧实例固定隔离根、新实例取共享锁。
- AU-R1-F4 CLOSED。`docs/topics/auto-update/architecture.md:17-50` 与 `docs/topics/auto-update/tasks.md:93,105,117` 对齐手动检查、Runtime topology、C2/C4/M1 增量、目录和错误表。
- AU-R1-F5 CLOSED。`docs/topics/auto-update/architecture.md:63-70,75-84` 明确请求、跳转、二次清单变更、禁联网的系统校验及本机票据链。macOS SDK 有禁网和严格校验标志。真实票据兼容和冷缓存零出站仍须实施期验证。
- AU-R1-F6 OPEN。`docs/topics/auto-update/architecture.md:65,75-84` 已区分官方 Team、App、helper、Widget 及签名元数据。第 57-58 行尚有 Cask 未排除场景，见上文。
- AU-R1-F7 CLOSED。`docs/topics/auto-update/architecture.md:56-57` 分离 Cellar 与 Caskroom，明确仅唯一匹配才给命令，未知时退回原渠道提示。
- AU-R1-F8 OPEN。`docs/topics/auto-update/architecture.md:132-146,151` 已修正锁重入、同级换名、启动与确认时点、重取锁时限。复制半途失败及App 无法启动时的离线入口尚未闭合。
- AU-R1-F9 OPEN。`docs/topics/auto-update/architecture.md:150-154` 已写双 schema、权限、WAL、密钥和裁剪，旧 helper 读取受保护源仍无可行授权链。
- AU-R1-F10 CLOSED。`docs/topics/auto-update/architecture.md:117-128,133-136` 对照 `docs/topics/helper-resident-service/architecture.md:72-100`，独立请求及结果管道、三类结果、缺帧失败、真实退出和独占取锁一致。连续时钟包含睡眠，子进程 2/5 秒，排空 25 秒，结果和退出 30 秒，取锁另限 5 秒且总限 35 秒，新版另计 60 秒。按 T4 第 91 行记录类别和 id。H10 验收归属另见 AU-R2-F2。
- AU-R1-F11 OPEN。`docs/topics/auto-update/architecture.md:88-113` 已补下载进度、空间字段、持久 ready、成功和回退消费及类别映射，换包前失败仍缺跨进程交付。
- AU-R1-F13 CLOSED。`docs/topics/auto-update/architecture.md:50` 与 `docs/topics/auto-update/ux/desktop-update.md:64-66` 登记文案统一。
- AU-R1-F14 CLOSED。`docs/topics/auto-update/architecture.md:100-113,153-154` 已路由公共命令和错误，`docs/topics/auto-update/ux/cli-update.md:13-20,55-137` 给出恢复参数及完整运行结果信封。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **AU-R1-F6（P1，复核仍未关闭）**。位置为 `docs/topics/auto-update/architecture.md:54-60,81-86`、`docs/topics/auto-update/requirements.md:35`。
  - 真实触发场景：用户从非默认前缀安装 Cask，账号回执丢失，Finder 启动环境没有该前缀。旧包尚无渠道标记。用户从发布页取新直装 DMG，在 Finder 选择替换同路径旧 App，未卸载 Cask。新 App 正版、可写且带直装标记，Caskroom 的安装记录仍然存在。
  - 风险：原封未动的 Cask 已能排除。手动覆盖后，当前账号可见证据与一次全新直装相同，仍能登记并自替换。后续 Homebrew 升级或卸载也会操作同一目标。
  - 依据：`packaging/homebrew/agentdeck-app.rb.tmpl:43-62,79-95` 将目标文件交给 Homebrew，回执另写。`internal/installation/installation.go:60-88` 仅按当前账号与物理路径识别，`docs/specs/cli-design.md:633-661` 明确 Homebrew 在锁外换包。第 59 行虽禁止手动覆盖迁移，但仅处理可识别的覆盖。渠道标记随新包一起到达，无法证明原目标已解除托管。
  - 建议修复：分开证明构建渠道和目的地归属。对无法排除旧托管的复用目标拒绝原位登记，给出先走原渠道卸载或改用可证明未占用的独立目标的路径。保留正常全新直装正例，并补“旧 Cask → 手工覆盖 → 仍有托管记录”拒绝例。如果只承诺识别未被替换的托管包，应由主控明确该限制。
  - 处置：OPEN
- **AU-R3-F1（P1）**。位置为 `docs/topics/auto-update/architecture.md:59-60,90,123-126,134-149,153-157`。
  - 真实触发场景：两名 macOS 用户先后在各自账号登记同一份可写的直装 App，例如共享目录中允许两者发布的安装。甲发起一次需要升库的更新。交换后、持久确认前，乙通过快速用户切换启动同一路径的新版或其内嵌 CLI。此时甲的更新器崩溃，随后按第 147 行换回旧包。
  - 风险：乙没有甲的保持记录，也不受甲的锁约束。乙可能在确认前打开并迁移真实库，却没有乙的更新前快照。甲恢复成功后，乙只能拿到无法读取自己新库的旧程序，甲的快照也不能用于乙。
  - 依据：`internal/installation/receipt.go:25-35,48-53`、`internal/platform/ownership_lock.go:29-44` 和 `internal/platform/state_ownership.go:98-124` 都以账号为边界。`docs/specs/cli-design.md:318-349` 只核对当前账号的物理路径与回执。第 90、125、139 行的事务、保持与恢复助手同样归账号，原位换包则对共享目标的所有用户可见。恢复矩阵第 147 行依赖“新版尚未打开真实状态”，该前提对乙不成立。
  - 建议修复：无提权前提下，先把自替换限于能证明由单一账号独占的物理目标。不能证明时只提示发布页。若保留共享位置自替换，须让其他账号在交换前后均能识别同一目标的未提交状态并拒绝选根。用两个隔离账号映射到同一物理包，注入交换后中断，验证乙的库不迁移且回换可读。
  - 处置：OPEN

#### 🟡 建议改进

- **AU-R1-F11（P2，复核仍未关闭）**。位置为 `docs/topics/auto-update/architecture.md:97-100,112,135`、`docs/topics/auto-update/ux/desktop-update.md:44,54,59`、`prototype/src/autoUpdate.js:80,96-111`。
  - 真实触发场景：直装用户关闭自动检查后手动下载。安装时旧 App 已退出，锁内快照发现空间不足。旧版重开，用户释放磁盘空间并再次打开设置。
  - 风险：持久失败优先于待安装，只允许关闭提示或启动新尝试来消费。空间不足行没有操作，重开仍读取同一结果，无法重新确认、删除暂存或手动重试。
  - 依据：`prototype/src/AutoUpdate.jsx:39-42` 仅按 actions 渲染。用 `node --input-type=module` 调用 `initialUpdateSettings("space")` 后依次传入关闭和开启偏好，退出 0，两次均为 `current="space"`、`actions=[]`。第 99 行没有空间变化自动复核或其他消费事件。
  - 建议修复：提供关闭失败提示并回到有效待安装或立即检查的动作，复验时重新计算可用空间。覆盖关闭自动检查、失败重开、清理磁盘、删除或重试，不得跳过安装确认。
  - 处置：OPEN

#### 🟢 优点

- `docs/topics/auto-update/architecture.md:69-73,94-99` 绑定安装、展示代和完整元组，区分进度、有效暂存和跨重启结果。
- `docs/topics/auto-update/architecture.md:123-130,137-138` 对齐 `docs/topics/helper-resident-service/architecture.md:76-100` 的 H1–H10 与 `docs/topics/helper-resident-service/tasks.md:114`。匿名管道只接受及时且匹配的 drained，拒绝、超时、无帧等均停止。子进程 2/5 秒，App 25 秒，结果和退出 30 秒，再取锁最多 5 秒、累计 35 秒，确认另计 60 秒。接管不因旧时限过期放行。
- `docs/topics/auto-update/architecture.md:141-149` 在同一账号内区分无交换意向的半包、意向后仍为旧、未确认已换入、已确认及证据冲突五类。前两类核验后可开旧版，第三类由固定助手换回，第四类只继续新版，冲突时保留文件并转人工。

#### 📝 总结

签名内的发布标记须在签名前写入。`docs/topics/auto-update/architecture.md:41,58,161` 的实际改动包括双渠道签名、公证、独立资产与校验和，末段“发布只新增稳定清单流水线”低估了范围。任务承接问题见 AU-R3-F2、AU-R3-F3。若保留直装 ZIP 和 DMG，可评估另发已签名、公证并装订票据的托管 App ZIP，减少一张磁盘映像及其单独公证。`scripts/test-cask-real-brew.sh:67-73,119-129` 已有 ZIP 夹具，但尚无该发布方案的实证。它同样需要独立的 App 标记与目的地判定。

- 评审者与方法：同一 Codex harness 全新冷会话，`gpt-6.3-astra`，`xhigh`，与修复者 `gpt-6.2-sol` 不同模型。独立只读复核，从磁盘与账号边界推演中断，交叉核对安装代码、发布链路、原型状态机和 T4 提交 `c55b80c35a34c233fedf26902746bdf52d39c9a4`。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/auto-update/architecture.md` blob `88ab7ea15c58417ba299b103bccf02422107fbae`，`prototype/specimens/auto-update/manifest.json` blob `24256e149a0bf7858b436e559d91f215307bb85d`。
- 证据：`git hash-object` 核对五份文档及清单、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`git diff --check` 均退出 0。后者仅覆盖已跟踪差异。`node --test prototype/src/autoUpdate.test.js` 退出 0（6/6），`node prototype/tools/auto-update-specimens.mjs --check` 退出 0（28/28，临时浏览器配置重定向至评审暂存目录，截图与源码清单一致）。
- 未覆盖：未运行 Go、Xcode、Homebrew、发布签名或公证流程，未接触真实安装、状态或 App Group。未执行原生 A7、A10，结构检查与网页标本均不证明系统行为。

#### 上轮发现处置

- AU-R1-F6 OPEN。`docs/topics/auto-update/architecture.md:58-60,81-85` 对原装 Cask 已有正向签名证据，手工覆盖后仍缺目标归属证据。
- AU-R1-F8 CLOSED。`docs/topics/auto-update/architecture.md:134-149`、`docs/topics/auto-update/ux/desktop-update.md:75-88` 已补复制中断、同名异物、重复恢复、原位无法启动时的固定助手和离线说明。共享账号边界另见 AU-R3-F1。
- AU-R1-F9 CLOSED。`docs/topics/auto-update/architecture.md:153-157` 由现任 helper 在共享所有权及保留锁下读源，原密钥校验失败拒绝，旧 helper 只打开隔离目标。`internal/store/store.go:851-862` 的只读在线备份可由已守卫路径调用。
- AU-R1-F11 OPEN。`docs/topics/auto-update/architecture.md:96-99` 已补未换包分类和空间详情，但第 99 行的结果消费规则在空间不足时没有可达操作。
- AU-R2-F1 CLOSED。`docs/topics/auto-update/architecture.md:57,94-95` 明确 RC 的离线命令与正式版发布页分离。
- AU-R2-F2 CLOSED。`docs/topics/auto-update/architecture.md:130,161` 规定注册与时间线实证缺一不得通过 A10。
- AU-R2-F3 CLOSED。`docs/topics/auto-update/architecture.md:71-73,95` 由私有回包跨 helper 传原始元组，重启、过期、错代和同版重发均不能凭旧确认请求 ZIP。

## Round 4 — 2026-12-20

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **AU-R4-F1（P1，新增，OPEN）**。位置为 `docs/topics/auto-update/architecture.md:68-71,77-80,150,157`、`docs/topics/auto-update/requirements.md:37-39,80`。
  - 真实场景为用户将通用正式包放到应用程序目录，在设置登记。原实例已启动过，原包永久保留。私有目标更新后用户退出新版，再从原 Finder 路径打开旧版并成功刷新。这不需要两个进程并发、异常权限、回执破坏或 Homebrew。遇到无法溯源的旧 Cask 也走同一流程。
  - `internal/installation/state.go:24-42` 和 `internal/installation/installation.go:69-88` 能把非所有者留在隔离数据库根。`apps/macos/AgentDeckApp/AgentDeckApp.swift:382-397,466-485` 的普通 Release 启动仍使用标准偏好、生产快照存储，向 PlugInKit 提交自己的扩展路径并请求重载。这段代码发生在用户从设置发起登记之前，旧路径再开仍可到达。第 157 行只约束换入子进程的确认屏障。
  - `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:3565-3600` 的成功刷新进入发布。`apps/macos/AgentDeckShared/WidgetSnapshotPublisher.swift:60-74,91-123` 在各自实例内比较代次后提交。`apps/macos/AgentDeckShared/AppGroupSnapshotStore.swift:479-487,518-529` 以组标识及固定文件名选目标。`apps/macos/Config/AgentDeck.xcconfig:3-4` 与 `apps/macos/AgentDeck.xcodeproj/project.pbxproj:1056` 对两个正式包给出相同宿主、组和扩展标识。旧副本可用隔离数据覆盖正式投影。这里没有认定两份程序能同时写真实 SQLite。
  - `apps/macos/AgentDeckApp/DesktopPreferences.swift:71-74,145-169` 通过 `SMAppService.mainApp` 操作登录项。`scripts/check-macos-widget-registration.sh:18-36` 要求登记后只有指定的扩展路径。`docs/archive/topics/codex-auto-review-pricing/architecture.md:1216-1221` 记录同标识多构建与意图元数据过期的风险。精确 URL 仅约束本次启动，不能保证以后登录和 Widget 的系统选择。未断言系统必然选错，也未将诊断警告当作故障实测。
  - 修复应把普通登记改成单一有效宿主的迁移。首次启动在申请正式组、登录项和主动注册扩展前判定安装身份。旧来源和未登记副本禁用这些副作用，旧入口只引导打开已验明的所有者。允许从用户确认的独立手动来源准备全新私有目标，切换前收敛原实例、旧登录项与扩展归属，失败可恢复。不能确认可移交的旧 Cask 保持原状，先由用户通过原渠道解除冲突再启用新宿主。不得按标识批量注销、删除或移动可能受管的包。以原路径再开、登录启动和更新后唯一扩展路径及有效时间线检验。
- **AU-R4-F2（P1，新增，OPEN）**。位置为 `docs/topics/auto-update/architecture.md:48,58-62,68-71,77`、`docs/topics/auto-update/tasks.md:113-117`。
  - 真实场景为同账号旧 Cask 处于无法发现的自定义前缀，账号回执丢失。用户手动放入支持登记的新官方 App 并登记到私有位置。新 App 已退出且无共享会话。原前缀恢复，在 GitHub 已发新版、tap 仍为 v0.10.0 的窗口，用户按原渠道重装 Cask。重装落入的旧 helper 不认识新增的 v1 渠道，无需用户授权接管就能覆盖唯一回执。
  - 需求第 33 行及 `.github/workflows/release.yml:289-295,301-311,420-425` 确认先发布资产、后另开 tap 更新 PR。`git ls-tree` 核实稳定版 `v0.10.0`（`c7a310e4`）与本轮 HEAD 的 `internal/installation/receipt.go`、`internal/installation/install.go`、`packaging/homebrew/agentdeck-app.rb.tmpl` 分别同 blob。模板第 54–74 行以安装后的 helper 执行不带 takeover 的登记。`cmd/agentdeck/ownership.go:26-29` 跳过普通选根，`cmd/agentdeck/install.go:117-131` 直接调用 Register。
  - 旧版 `receipt.go:37-45,112-116` 拒绝 `direct_app`。`install.go:237-257` 把无效回执折算为没有有效现任，故第 394–420 行取锁后跳过 `owned_by_other` 并写入 Cask 的路径和新 id。路径不同、账号相同即可触发。结果是私有 App 失去真实根、后续更新和依赖当前身份的恢复能力。若旧端已能识别现任则会拒绝异主登记，常规升级仍可能因该拒绝失败。不能把既有冲突规则当作旧版会理解新值的保证。
  - 修复应保留对外 `direct_app` 和 App 内确认，给历史读者保留能识别的所有权占位。例如让 v1 保留其能识别且绑定真实 helper 的 App 安装身份，另以安装 id、物理路径和受控登记记录共同确定直装能力，错配或中断不授予替换权。若采用该设计，明确修订磁盘映射并检查旧卸载边界。对仍存旧托管关系的安装，先走受控的单渠道迁移。用真实旧版解析和登记路径验证无 takeover 时不能抢占，不能只测新版识别新版。

#### 🟡 建议改进

将登记、换包和旧版重装分成三个独立时点核验。安装锁、App Group 发布权与操作系统注册各自给出观察结果。不要把“未写原路径”作为三者同时成立的证据。

#### 🟢 优点

- 第 54–64 行的目的地依据可实现。只读查看 Homebrew `72d39354ba` 的 `cask/artifact/moved.rb:177-180,201-232`、`cask/installer.rb:205-209,362-370`、`cask/config.rb:221,236-241` 和 `cask/tab.rb:69-75`，确认移动后建反链，工件处理完成后写 config 和安装收据。现场 `agentdeck-app-rc` 的 `0.10.0-rc.1` 样本具有指向默认目的地的反链、`source.tap=kitdine/tap`、`uninstall_artifacts` 下的 App 以及默认 appdir，版本目录内的 Casks JSON 为空对象。设计没有要求执行 Ruby 或依赖该对象一定含工件。
- 有匹配回执即排除自替换。丢回执时，标准前缀或已落盘的自定义前缀可供 Finder 无环境查找。反链和配置指向同一目标时，手工覆盖不会解除托管。缺账号所有权仍零更新请求。证据冲突或重装中不猜命令，ACL、目录或卷证据失效即停。仅剩旧索引或旧自定义前缀完全失联时无法证明原位归属，保护原路径合理。将直装误判为 Cask 会失去自更新，反向误判原位会与 brew 同改目标，当前禁止原位接管已阻断后者。
- 第 41、54、86–90、99、181 行保留通用 DMG、ZIP 和原摘要流程。构建增加通用 schema 字段与原生桥，稳定版新增清单。第 61 行的持久线索仅改变 Cask postflight 和账号目录，任务 12 承接模板与断言。
- 第 139–150、154–159 行与 T4 `c55b80c3` 的 H1–H10 一致。按同一 t0 排空，2/5 秒收子进程，25 秒报告，30 秒内同时确认结果和退出，取锁最多 5 秒且不超过 35 秒。保持覆盖独占阶段，新版另计 60 秒。H10 的同路径实证约束保留。

#### 📝 总结

上轮涉及的原位覆盖、共享换包和空间不足路径都已修正。保留可启动原件会引入第二个正式宿主，旧渠道恢复后又可能写走唯一回执。两个风险独立成立，架构暂不通过。

- 评审者与方法为 Codex 独立冷会话 `gpt-6.3-astra`，`xhigh`。只读复核本文件、相关设计及上轮发现，对照仓库现行实现和分发脚本、Homebrew 源码与 Caskroom 元数据、T4 `c55b80c3` 和版本契约 `4da08cdd`。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/auto-update/architecture.md` blob `bb868859f28b870116239aa9a78854f49ed6ad15`，`prototype/specimens/auto-update/manifest.json` blob `8fa0cd5c2fd45967c213810a592ee30632c7add2`。
- `git hash-object` 核对六项均匹配。`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`git diff --check` 均退出 0。候选为未跟踪文件，最后一项只检查已跟踪差异。
- `node --test prototype/src/autoUpdate.test.js` 通过 7/7，`node prototype/tools/auto-update-specimens.mjs --check` 复渲 29/29 与清单和 PNG 一致，均退出 0。
- 未运行产品测试、Homebrew 操作、签名或公证，未访问真实状态、App Group 或运行中的安装。未执行原生 A7、A10。未写 Beads 或 CEv1。

#### 上轮发现处置

- AU-R1-F6 CLOSED。第 58–71、77 行把目的地证据与签名分离，无论能否识别原路径，都不在原路径登记自替换。新宿主并存与回执兼容另列 AU-R4-F1、AU-R4-F2。
- AU-R3-F1 CLOSED。第 69–70、154–157 行要求账号独占新目录，换包与放行复核目录、UID、ACL、卷及回执。
- AU-R1-F11 CLOSED。第 117–119、132 行可关闭空间提示，重新验证后返回待安装或检查，保留删除与重试。
- AU-R1-F8 CLOSED。第 154–169 行保留持久意向、半包与异物分流、固定助手及重复恢复。
- AU-R1-F9 CLOSED。第 173–177 行由现任 helper 在守卫下恢复到独立空根。
- AU-R2-F1 CLOSED。第 60 行保持 RC 只指稳定版发布页。
- AU-R2-F2 CLOSED。第 150、181 行保留 H10 两项真实系统证据。
- AU-R2-F3 CLOSED。第 91–93 行保留完整元组和展示代重核，失效确认零 ZIP。

## Round 5 — 2026-12-20

### 📋 架构复评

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

#### 🟢 优点

第 47–50、101–125 行保留同一签名 App、现有两架构、两阶段网络同意、离线签名公证、严格身份与 schema。第 156–169 行分别保留 2/5 秒收子进程、25 秒报告、30 秒内两项旧侧证据和 t0+35 秒取锁上限。新 App 另计 60 秒，H10 仍需真实同位置扩展和时间线。现任 helper 受守卫恢复到隔离目标的契约保留。

#### 📝 总结

动作顺序能区分 swap 前中断、swap 后未确认回退与确认后放行，也保留共同 t0、原位连续和固定离线恢复助手。单一宿主与旧安装器兼容的承诺尚有具体反例。H1–H10 本身不必重写，待补的是 T6 的目标准入、发布互斥、识别与失败边界。

##### v0.10.0 源码与 Homebrew 处置

旧版固定提交为 `c7a310e4636169c55389940b7aa070daa67fdb96`。其 `internal/installation/{receipt,install,state,installation}.go`、`cmd/agentdeck/{install,ownership}.go` 与 `packaging/homebrew/agentdeck-app.rb.tmpl` 和候选 HEAD 逐一为同 blob。Homebrew 只读代码为 `72d39354ba`。未查看本机 AgentDeck 的 Caskroom、运行对象或安装材料。

| 旧版分支 | 逐条推演 |
| --- | --- |
| Cask 异槽，直装 helper 在位，锁空闲 | v1 的五个字段及 `local_app` 均可读，`ownerOrReason` 见现任，`Register` 拒绝不同路径和渠道。postflight 原样返回非零并包裹迁移提示，Homebrew 回滚本次工件。 |
| Cask 异槽，直装仍运行 | 请求排他失败，`alreadyRegisteredCask` 必须同路径且现任已经是 `homebrew_cask`，该例返回 `owner_running`，回执和直装记录保持。 |
| Cask 同槽 | 普通新装先拒绝已存在目标。旧 Cask 与新版直装版本不同，常见的 `--adopt` 在版本比较拒绝。若采用前提实际满足且 postflight 到达，渠道不同仍拒绝。force 会在 postflight 前删除现有包，失败回滚未必有原包可恢复。再次异槽安装时，旧直装 helper 缺失会解除旧版的现任判断。见 AU-R5-F3。 |
| Formula claim 或续期 | 合法当前 opt 的 claim 对现任异路径且无 takeover 的请求拒绝。续期只处理既有 `homebrew_formula` 回执，两条均保留在位的直装回执。 |
| 源码安装 | `manage-install.sh` 固定 `make`，与在位直装的渠道和路径不同，拒绝。源码 App 安装通常走异槽拒绝，同槽且同 `local_app` 可走新 id 的同安装重装路径。显式 takeover 的异主源码安装会改 id 并使旧登记失效。见 AU-R5-F2。 |
| 源码安装器卸载 | 没有有效清理记录时脚本直接拒绝。有效但不同 id 的记录在回执核对时返回 `skipped_superseded`，不撤当前回执或删除当前 App。 |
| Cask 卸载 | 旧模板不撤回执、不删除直装登记文件。扩展脚本按实际目标路径注销，重装／升级可跳过注销。完整卸载的 `quit` 按 bundle id，`--zap` 另有组容器范围。同槽仍受 brew 管则 App 可被移走；异槽不能仅凭脚本的精确路径保证全无 GUI 或组容器影响。 |
| 其它路径的旧 App 或 CLI | 现任 helper 在位时得到 `receipt_other_executable`，数据库选隔离根。旧 App 的系统扩展注册和组快照发布为独立路径，不能从数据库隔离推出其副作用隔离。 |

##### 归属与残余边界

1. 匹配现行 Cask 回执与可读的活动 Caskroom 槽位可以保守排除自替换。Homebrew 的配置优先级及反链结构与稿件相符。路径落在前缀内或名为 Caskroom，以及隔离属性，只能单独证明路径／来源具有 Homebrew 特征。归属明确前不得从路径或属性单独推出活跃托管。安装途中先落 Caskfile、最后落 config 和 tab，不能把缺一份最终记录一律当未安装。
2. 第 95 行的冲突或读拒绝按无法判定处理是自洽的，任务要确保覆盖 Homebrew 尚在移动工件时的中间态。第 96 行与第 61 行对陈旧索引的解释不统一，见 AU-R5-F8。
3. 第 97 行对多人可写、卷／权限漂移的保守方向正确，遗漏只可由一人写却可由多人运行的公共包及非本机组成员，见 AU-R5-F1、F9。
4. 第 98 行的隐藏旧前缀、缺回执、缺隔离属性组合确有可能。可做已知限制，需写清与路径可变、卸载及回滚交叠后的归属后果。旧 helper 缺失时“总是拒绝”和“不会写错状态数据”没有完整依据，见 AU-R5-F3。
5. 第 99 行自行保留的其他副本会走隔离数据库。正式签名的旧 App 仍可能参与系统注册和组发布。保留此残余时须表明系统和组的边界，不能用根隔离证明全机只有一个系统登记。

未把归属未知时是否给入口或同卷条件本身列为发现。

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

- AU-R4-F1 中另建永久副本已关闭；原位交换、持久 swap_intent、半包或异物、回换候选和精确原位核验均已描述。确认前后的宿主与登记证明仍由 AU-R5-F1、F4、F6 承接。
- AU-R4-F2 中旧版无法解析新渠道的机制已关闭。旧源码同槽重装、旧 Cask 首次回滚后原路径缺失两条仍覆盖原所有权风险，见 AU-R5-F2、F3。
- AU-R1-F6 的活跃 Cask 槽位手工覆盖例仍受保护，历史线索的推导见 AU-R5-F8。AU-R3-F1 回退，见 AU-R5-F1。
- AU-R1-F4、F5、F7、F8、F9、F10、F11、AU-R2-F1、F2、F3、AU-R3-F2、F3、F4 的分层规则、稳定轨、元组、切片验真、日志与固定恢复入口均有对应条文。F8 原有半包和异物处理仍在，新增提交后结果失败另见 AU-R5-F10。

## Round 6 — 2026-12-20

### 📋 自动更新架构独立评审

📊 评分 5.5/10

✅ 结论

Verdict: FAIL
Completion gate: NOT_VERIFIED

- Reviewer / Method — T3 Code · Codex · gpt-6.3-astra · high，冷上下文只读设计评审。核对菜单、设置、安装解析、Widget、T4/T5、签名与发布工作流，沿 Sparkle 2.11.0 生成器及更新器、Homebrew 7.0.21 源码逐分支检查。
- Reviewed state — HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/auto-update/architecture.md`，Git blob `6bf5756b053afbeb5e6b224dae07ef11330f05d3`。
- Evidence — `git hash-object` 与指定值一致。Python 3.14 执行 `scripts/check-docs.py` 通过，`bash scripts/check-topic-docs.sh auto-update`、`make check-whitespace` 和 `git diff --check` 未报告问题。仅评本次改写，未做真实安装、联网更新或 CEv1 验证。

#### 🔴 必须修复

**AU-R6-F5 P1 · 开放**　architecture.md:19–20、49、84–88、94 — 预检无法用一次性私钥签署按当前流程生成的候选。

- 第 49 行固定从仓库写生产公钥。预检工作流 release-preflight.yml:195–208 用同一打包脚本生成 ad-hoc 候选。第 87 行随后另生成一次性私钥。[Appcast.swift:199–216](https://github.com/sparkle-project/Sparkle/blob/2.11.0/generate_appcast/Appcast.swift#L199-L216) 仅在候选内公钥与所用私钥对应时写入 edSignature，不匹配会告警且不签，必然过不了第 84 行的字段检查。第 94 行的验收 feed 也没有签名前输入路径。
- 💡 将生产、预检和隔离验收的输入分开。预检先生成测试密钥对，打包前注入配套公钥。隔离验收两包使用同一测试公钥和回环地址。生产只接受固定地址和生产公钥。保留 ad-hoc 预检与真实公证两类证据，禁止改签后再改 plist。

**AU-R6-F6 P1 · 开放**　architecture.md:84–89 — 同名 Markdown 默认产生外链，缺少强制内嵌和结果检查。

- [main.swift:111–112](https://github.com/sparkle-project/Sparkle/blob/2.11.0/generate_appcast/main.swift#L111-L112)、[ArchiveItem.swift:438–483](https://github.com/sparkle-project/Sparkle/blob/2.11.0/generate_appcast/ArchiveItem.swift#L438-L483)、[FeedXML.swift:525–559](https://github.com/sparkle-project/Sparkle/blob/2.11.0/generate_appcast/FeedXML.swift#L525-L559) 可识别同名 .md，但默认只内嵌符合条件的 HTML 片段。标准窗口会另取 releaseNotesURL，见 [SPUUIBasedUpdateDriver.m:327–330](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUIBasedUpdateDriver.m#L327-L330)。发布清单没有该文件，可能看不到升级备份提示且多发 C1 以外的请求。
- 💡 新建单条 feed 时明确传 `--embed-release-notes`，验收 description 的 Markdown 格式与正文、无外链说明、enclosure URL 精确指向当前标签的最终 ZIP、长度等于实际字节数。补一个缺少内嵌参数就失败的测试。

**AU-R6-F7 P1 · 开放**　architecture.md:57–63、71、99 — 对 T4 的取舍尚未形成双方一致的交接条件。

- T4 `c55b80c3` 的 architecture.md:74–100 把 H2/H3/H4/H9 明确写成 T6 必须执行的动作。H4 还禁止替换时回落到开发根。当前 `internal/installation/installation.go:60–89` 把路径消失视为缺失，`state.go:24–43` 会为未安装身份选开发根。旧 helper 已执行、尚未选根时若遇到非原子移包窗口，就不只是“启动不了”或“重验拒绝”。版本契约 tasks.md:56、73 要求交接约定稳定后集成。
- 💡 将 T4/版本契约确认 H1 普通退出适用于 Sparkle、旧协议哪些条款失效及窗口内 CLI 允许结果列为联合集成前提。覆盖已启动未选根的 CLI，避免声称未验证的保证。按 [InstallerProgressAppController.m:375–384](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/InstallerProgress/InstallerProgressAppController.m#L375-L384) 写明安装代理向 NSRunningApplication 发送普通退出事件，实测 H1 排空与实际退出顺序即可。无需恢复自研更新进程。

#### 🟡 其他待修复项

**AU-R6-F8 P2 · 开放**　architecture.md:72–73 — RC token 保留不能保证下一次 RC 一定被自动升级。

- `scripts/render-homebrew-cask.sh:53` 保留 -rc.N。以旧记录 0.11.0-rc.1、实际短版本 0.11.0、整型构建号 123、tap 0.11.1-rc.1 为例。[Homebrew cask.rb:888–900、938–999](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/cask.rb#L888-L999) 对三段与四段不做直接比较，组合构建号也不匹配，前缀比较停在非数字的 1-rc，最后返回 false。该补丁 RC 会被跳过。另据 cli-design.md:633–643，postflight 正常取锁成功会重写 ID/时间，并非始终幂等。
- 💡 保留标准 `auto_updates true`，把承诺限定为 token 与可比较版本，补正式版转补丁 RC、正式版已领先 tap 的隔离用例，分清 Sparkle 不重登与 Homebrew 重登两条路径。

**AU-R6-F9 P2 · 开放**　architecture.md:23、88 — 私钥丢失后的恢复说明不符合所选配置。

- [SUUpdateValidator.m:338–374](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUUpdateValidator.m#L338-L374) 在普通整包路径允许原代码签名身份继续有效、更新带新公钥且包用新私钥正确签名的轮换。原私钥丢失不必然迫使用户重装。若两条身份同时失效，结果又不同。
- 💡 按所选默认策略写明单项轮换前提和信任链均不可用时的手动恢复，不把保留旧私钥签过渡版描述成唯一方法。

**AU-R6-F10 P2 · 开放**　architecture.md:53、83、85 — 预检编号的递增顺序被当成发布版本顺序。

- release.yml:45–69、217–226 取对应提交成功预检的运行号，package-macos-app.sh:110–118 只检查正数和 Widget 一致。先为下一版 RC 预检、后为当前稳定补丁预检时，后者编号更大。客户端仅按编号与稳定 feed 比较，RC 可能被换成更低的产品版本。反向顺序也可能让新版无法送达。
- 💡 在发布侧明确跨轨道构建号的排序约束和验证方法，或明确接受该行为并按真实例子核对。保留 Sparkle 比较器。

#### 🟢 优点

SPM 版本、部署目标、helper 与 Widget 嵌套签名方向以及现有 pluginkit 注册、时间线重载调用点成立。原位路径不变时有效回执和链接仍适用，未登记副本继续遵守隔离规则。T5 不占用该入口。

#### 📝 总结

未发现另包的更新资格判断、回退器或更新状态机。hasPendingUpdate 属于菜单展示状态。默认请求头由 SPUUpdater.m:117 和 SPUUserAgent+Private.m:22 构造，包含应用名、显示版本和 Sparkle 版本。SPUUpdater.m:285–315 对非 HTTPS 只告警，[Apple ATS 说明](https://developer.apple.com/documentation/bundleresources/information-property-list/nsapptransportsecurity/nsallowslocalnetworking) 提醒 macOS 14 起不能默认假设裸 IP 获准。允许隔离构建先实测、拒绝则回设计。AppGroupSnapshotStore.swift:548–549 当前只接受同版 schema，新扩展读旧快照与退出安装后首次重启前的 Widget 状态仍需实证。

#### 下一步指令

修复：auto-update / reviews/architecture.md / AU-R6-F5, AU-R6-F6, AU-R6-F7, AU-R6-F8, AU-R6-F9, AU-R6-F10

## Round 7 — 2026-12-20

## 📋 自动更新架构复评

📊 评分 7.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 🔴 必须修复

**AU-R6-F10 · P2 · OPEN** — `docs/topics/auto-update/architecture.md:53,83,89,91–92`、`docs/topics/auto-update/tasks.md:76–77`

- 现稿明确采用比较 `CFBundleVersion` 的标准比较器，正确记录已接受的「高版本 RC 后发旧稳定线补丁」结果。稳定版递增校验仍会失效。第 91 行将查询 `releases/latest/download/appcast.xml` 放到 `desktop`，而基线中 `release.yml:85–103,184–189` 先创建并发布当前稳定 release，`desktop` 等它成功后才运行。第 92 行也明确指出这个窗口内 latest 尚无 appcast。已有一版 Sparkle 正式版时，仍可能把新 release 暂无 appcast 的结果当成没有基线，随后发布小于或等于上一正式版的构建号。Sparkle 不会向已装较高构建号的用户提供该项。同标签已传 appcast 后重跑又可能比较到自身。[GitHub 最新 release 规则](https://docs.github.com/en/rest/releases/releases#get-the-latest-release) · [Sparkle 2.11.0 — SUAppcastDriver.m](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUAppcastDriver.m#L586-L613)
- 💡 先解析并锁定前一条已发布的稳定 appcast 基线，并用不可歧义的标签或资产标识交给桌面作业。区分第一份 appcast、上一版应该有却取不到，以及同标签重跑。用发布顺序夹具验证上一版构建号更大和相等都失败。无需更改客户端比较器。

**AU-R7-F2 · P2 · 新发现** — `docs/topics/auto-update/architecture.md:14,19–20,49,91,93,100`，相关任务见 `docs/topics/auto-update/tasks.md:71,77`

- 生产默认和 `release.yml` 的显式检查阻止已描述的测试开关进入正常正式版或 RC 发布步骤。隔离模式仍有配置缺口。预检步骤明确只传测试公钥，生产地址在缺省时仍会写入候选。由第 14 行的两键判断，该 ad-hoc 候选启动后会创建真实更新器并指向生产 feed，超出 C1 对隔离验收构建的回环边界。任务 5 对测试 feed 只要求回环地址注入成功，未要求拒绝非回环输入。现行预检只打包，本轮没有观察到它启动或联网。
- 💡 保留签名前注入的最小接口。明确测试模式必须成对提供测试公钥和回环地址，拒绝生产及其他非回环地址，且预检使用独立非分发输出。生产的稳定版和 RC 在上传前核对成品 plist 的生产公钥和生产地址。无需增加运行时安装来源判断或替换守卫。

### 🟡 其他发现

无。

### 🟢 已关闭

| Round 6 | 处置与依据 |
| --- | --- |
| AU-R6-F5 | CLOSED。第 49、89、93、100 行补上生成测试密钥对 → 签名前写配套公钥 → 用对应私钥签最终 ZIP 的链路。预检与隔离候选和生产签名分开。生成器只在包内公钥与签名工具所载公钥一致时给新项写 EdDSA 签名。隔离配置的剩余问题单列 AU-R7-F2。[Sparkle 2.11.0 — Appcast.swift](https://github.com/sparkle-project/Sparkle/blob/2.11.0/generate_appcast/Appcast.swift#L194-L216) |
| AU-R6-F6 | CLOSED。第 84–89 行使用同名 Markdown 并显式传 `--embed-release-notes`，校验新生成单项的 description 格式与正文、无外链说明、精确下载 URL 和长度。Sparkle 生成器在新建项时按该参数内嵌 Markdown；已有外链项与新建项行为不同，实施应使用干净输入目录。[Sparkle 2.11.0 — main.swift](https://github.com/sparkle-project/Sparkle/blob/2.11.0/generate_appcast/main.swift#L182-L198) · [FeedXML.swift](https://github.com/sparkle-project/Sparkle/blob/2.11.0/generate_appcast/FeedXML.swift#L525-L559) |
| AU-R6-F7 | CLOSED。第 55–73、105 行准确区分 T4 `c55b80c3` 的 H1 普通退出、H6–H8 子进程约定和 H10 重载，与需要共同处置的 H2–H5、H9 及 H1/H9 更新专用管道。Sparkle 发送普通 Apple quit；T6 在 GT4-contract 前不得集成替换路径，GT4-impl 另要求在装配候选上实测 H1。对照版本契约 `4da08cdd` 的 `tasks.md:56,73,76` 与基线 `internal/installation/installation.go:76–81`、`internal/installation/state.go:24–42`，交接窗口及已启动未选根的 CLI 都有明确载体。T4 修订本身不在此轮。[Sparkle 2.11.0 — InstallerProgressAppController.m](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/InstallerProgress/InstallerProgressAppController.m#L375-L384) |
| AU-R6-F8 | CLOSED。第 72–73 行区分 Sparkle 不重登与 Homebrew 正常持锁重登，保留 RC token，把不回退承诺限定为可比较版本。以实际短版本 `0.11.0` 对 `0.11.1-rc.1`，Homebrew 7.0.21 的段数与数值前缀分支最后返回 false，例子成立。任务 7、8 都列了隔离核对。[Homebrew 7.0.21 — cask.rb](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/cask.rb#L888-L999) |
| AU-R6-F9 | CLOSED。第 23、88、94 行把 XML feed 与包签名分开；在默认整包路径，原 Developer ID 签名身份仍有效时可发布使用新公钥且以新密钥签署的过渡版本，两条信任链均不可用才须手动重装。范围没有延伸到预解压校验或签名 feed。[Sparkle 官方签名说明](https://sparkle-project.org/documentation/#rotating-signing-keys) · [Sparkle 2.11.0 — SUUpdateValidator.m](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUUpdateValidator.m#L329-L374) |

### 📝 评审摘要

- 评审者为 T3 Code / Codex / `gpt-6.2-sol` / `xhigh`。方法为独立冷上下文设计复评，对照 Sparkle 2.11.0 源码与配置、Homebrew 7.0.21、版本契约和 T4 指定设计提交。
- 候选 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，本文 blob `b9517a228815de014b00049228d609bcdccc0a3c`。Swift Package、发布工具、菜单 gentle reminder、设置值、只读卷判定和标准安装器均使用框架既有接口。测试输入是打包时接线，`hasPendingUpdate` 只决定菜单标题。未发现重新引入客户端替换资格、安装状态机、自研回退或所有权守卫。[Sparkle 2.11.0 — Package.swift](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Package.swift) · [Gentle reminders](https://sparkle-project.org/documentation/gentle-reminders/) · [Preferences UI](https://sparkle-project.org/documentation/preferences-ui/)
- 文档及专题结构检查通过。回环 feed 与 macOS ATS 的实测、真实签名、公证与 Widget 交接仍为实施验收。已接受的两个边界行为不列发现。

## Round 8 — 2026-12-20

## 📋 自动更新架构复评

📊 评分 7.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 🔴 必须修复

**AU-R6-F10 · P2 · OPEN** — `docs/topics/auto-update/architecture.md:56,87,95–107`，相关任务为 `docs/topics/auto-update/tasks.md:76–77`。

- 排除自身、按标签下载、首发标签例外、非首发缺基线即失败、严格递增的方向成立。[Sparkle 2.11.0 SUAppcastDriver.m:586–613](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUAppcastDriver.m#L586-L613) 默认只向较低构建号提供更新。但候选把基线解析放在 `desktop`，却要求先行的 `release` 用其结果决定 `--latest=false`。`.github/workflows/release.yml:45–69,85–103,184–189,217–226` 显示，创建 release 和固定构建号都早于桌面作业。任务 6 节点 B 也只在非旧线的桌面步骤明确调用解析器。
- 可达的失败路径是上一稳定版构建号 101，另一个提交预检较早，待发较高语义版本拿到 100。按稿先发布，后因 100 ≤ 101 失败。此时 latest 可能已无 feed。重跑原预检不会改变 [GITHUB_RUN_NUMBER](https://docs.github.com/en/actions/reference/workflows-and-actions/variables)。即使新派发一次预检得到 102，单独重跑 `desktop` 仍读先前的 `needs.release.outputs.macos_build_number`。整条重跑则会在 [gh release create 的同名检查](https://github.com/cli/cli/blob/trunk/pkg/cmd/release/create/create.go#L500-L514) 遇到已发布标签。第 107 行承诺的恢复路径不成立。
- 第 96 行命令没有列全正式版。`gh release list --help` 实测默认上限 30，[CLI 查询](https://github.com/cli/cli/blob/trunk/pkg/cmd/release/list/http.go#L41-L108) 按创建时间排序。当前本地仅 15 个稳定标签，未观察到实际漏项。若高版本之后已有 30 个更晚发布的旧线补丁，它会落在结果之外。此时再发补丁就可能被误判为新主线。
- 同标签重跑只比较构建号仍不能证明资产一致。现有 `release.yml:276–295` 会以 `--clobber` 覆盖 ZIP。[上传命令](https://cli.github.com/manual/gh_release_upload) 先删后传。重新签名、打包可产生同构建号不同字节的 ZIP，若上传新 ZIP 后、替换 XML 前中断，原 XML 指向错误字节，校验失败。已有更高正式版时重跑旧标签，第 103 行还会跳过 appcast 处理。
- 💡 在创建 release 前解析完整已发布稳定列表，排除自身，按数字语义版本取最高，先核对首发、基线及预检构建号，再把决定和精确基线传给桌面作业。低构建号在发布前终止，明确需新派发预检。保证多个稳定发布不会同时依据过期基线推进 latest。同标签已有有效 appcast 时复用并核对其已签 ZIP，发现不一致即停止，避免覆盖有效配对。补齐以上顺序、分页及重跑夹具。
- 保持稳定 feed 单调和避免旧线抢占 latest 有实际必要。[GitHub CLI](https://cli.github.com/manual/gh_release_create) 支持显式 `--latest=false`。旧线是否也生成独立资产属于发布范围选择，见需求 AU-R8-F1。无需在客户端另造版本比较器或安装资格判断。

### 🟡 其他发现

**AU-R8-F3 · P3 · 新发现 · OPEN** — `docs/topics/auto-update/architecture.md:60`。

- 这里把正在评审的 T4 架构指纹写为 `558a38bb`。指定 T4 工作树 HEAD 为 `c55b80c35a34c233fedf26902746bdf52d39c9a4`，实取 `docs/topics/helper-resident-service/architecture.md` blob 为 `db1f76b624962308d8375a639934bccbe9d64704`。依此行无法确认 GT4-contract 要复核的候选。行为对照未见冲突。
- 💡 改引 T4 的条款与批准状态，在评审记录绑定当次实际 blob，或明确注记所引历史快照并同步本轮核对值。

### 🟢 已关闭

- **AU-R7-F2 · CLOSED**。第 14、19–20、49–52、102、108、115–118 行及任务 5、6 要求测试模式显式启用、测试公钥与回环地址成对提供，拒绝缺项、非回环、生产钥及生产模式混入测试变量。测试目录独立且不上传。预检使用一次性密钥，稳定版与 RC 上传前均读回成品及 ZIP 内 App 的两键，核对生产值。这里判定的是设计接线。
- AU-R6-F5、AU-R6-F6、AU-R6-F7、AU-R6-F8、AU-R6-F9 沿用 Round 7 CLOSED。对照 [生成器](https://github.com/sparkle-project/Sparkle/blob/2.11.0/generate_appcast/Appcast.swift#L199-L216)、[内嵌说明](https://github.com/sparkle-project/Sparkle/blob/2.11.0/generate_appcast/FeedXML.swift#L525-L559)、[签名文档](https://sparkle-project.org/documentation/sandboxing/#code-signing)及 [安装器](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Autoupdate/SUPlainInstaller.m#L235-L312)。ZIP 签名、未签 XML、密钥轮换及非原子移包边界均与选定配置相符。

### 📝 评审摘要

- 独立冷上下文，T3 Code / Codex / `gpt-6.3-astra` / `high`。HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/auto-update/architecture.md` blob `d58210d9d4ea3941a31d91ff3a023b54f85d96f1`。
- 方法为逐项核对 Sparkle 2.11.0 官方文档及标签源码、发布工作流和 GitHub CLI 行为，推演已有正式版、旧线、同标签重跑和上传中断。未触发发布。T4 架构第 74–83 行保留 H1、H4、H6–H8、H10，撤销 H3、H9 和结果管道，H2 不约束 Sparkle，H5 约束只读子进程配对。[安装代理](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/InstallerProgress/InstallerProgressAppController.m#L375-L384) 发普通退出请求。T6 第 62–67、75、124 行与之相符。GT4-contract 和 GT4-impl 仍须分别成立。
- 结构与空白检查均通过。真实签名、公证、回环连接取证、ATS、Cask 及 Widget 联验未执行。Cask 夹具的实施缺口归任务记录 AU-R7-F4。

## Round 9 — 2026-12-20

## 📋 自动更新架构复评

评分：7.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 上轮处置

- **AU-R6-F10 · OPEN。** 构建号方向成立：在约定的版本范围内，`N` 占最后两位，1–98 严格先于正式版的 99；相邻 patch 跨度 100，minor 跨度 10000，major 跨度 1000000。同标签结果相同。对公开 GitHub Release 的 24 份桌面 ZIP 用范围读取取得主 App `CFBundleVersion`，实值为 13–33；`110001` 高于已发布最大值 33。六位纯整数满足 [Apple 当前的 plist 格式](https://developer.apple.com/documentation/bundleresources/information-property-list/cfbundleversion)，且 [Sparkle 2.11.0 标准比较器](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUStandardVersionComparator.m#L183-L216) 对单数字段按 `longLongValue` 比较。不将旧版 `CFBundleGetVersionNumber` 的兼容转换当作通用验收：macOS 26.7.4 隔离空 bundle 中该 OS 9 风格紧凑数字接口对 `110001/110099/110299` 均返回 0，但已核查的 Sparkle、Homebrew 及仓库读者不使用该转换。真实公证、Widget 注册和重载仍须按计划验收。
- **AU-R6-F10（接线与资产）· OPEN。** `.github/workflows/release.yml:45–103,184–189,217–226` 证实 `release` 在创建 release 前决定 latest 并输出构建号、`desktop` 消费输出的时序正确。`--latest=true|false` 在 [GitHub CLI](https://cli.github.com/manual/gh_release_create) 有明确定义。旧动态构建号基线解析已移除；`--clobber` 只作为有效配对禁止覆盖的测试/约束出现。已有 XML 的重跑只读原 ZIP/XML，按 URL、长度、版本和签名核对后复用；显式带 `--ed-key-file -` 时，`sign_update --verify` 可用，裸命令会先查钥匙串，见 [2.11.0 工具源码](https://github.com/sparkle-project/Sparkle/blob/2.11.0/sign_update/main.swift#L169-L195)。三件桌面资产齐全而无 XML 时，以远端 ZIP 原字节生成 feed 可避免错配。但 latest 的失败/竞态描述、其他部分上传状态和预检证据字段仍未闭合，见 AU-R9-F1–F3。
- **AU-R8-F1 · CLOSED。** 第 102、110–113 行取消了旧线不生成 appcast 的例外。旧线提供本标签的成对资产，客户端继续走同一个 latest feed；Sparkle 不会提供构建号低于或等于本机的项。latest 实现缺口另记 AU-R9-F1。
- **AU-R8-F3 · CLOSED。** 第 75–82、145 行改引已交付的 `eee8a3343c84dd7d289779ac25ab0f16b75b3196`。提交内与 T4 当前工作树的 `docs/topics/helper-resident-service/architecture.md` 均为 `db1f76b624962308d8375a639934bccbe9d64704`。对应第 74–83 行：H1 普通退出排空，H4 原子交换/非原子窗口与 CLI 选根/重验，H6–H8 崩溃及托管边界，H10 Widget 实证；H3、H9、结果管道撤销，H2 不约束 Sparkle，H5 仅约束只读子进程配对。T4 H6 的「管道写端」指不应被子进程额外继承的端点。
- 沿用 Round 8 已关闭的 AU-R6-F5–F9、AU-R7-F2；未恢复自研替换资格、跨进程结果管道或客户端版本比较器。Cask 的关联处置见任务草稿；三版本用例的比较方向正确。

### 新发现

**AU-R9-F1 · P2 · OPEN · 归属架构，任务 6 同步。** `docs/topics/auto-update/architecture.md:110–114`；`docs/topics/auto-update/tasks.md:85,98`。

- 事实：本地 `vX.Y.Z` 标签存在不表示 GitHub Release 已发布。现行工作流在推送标签后仍有预检证据下载、CLI 验证和创建发布等可失败步骤（`.github/workflows/release.yml:45–103`）。即使没有竞态，已推 `v0.12.0` 但创建失败，随后成功发布的 `v0.11.1` 也会因为看见高标签而明确传 `--latest=false`。15 个现有正式标签均有 release；这里是候选工作流可达的失败路径。两个并行发布中，若低标签在高标签出现前算出 `true`，但低版先行作业较慢、反而最后发布，它会覆盖高版的 latest。下一次发布若仍是低线且传 `false` 不会修正；仍低于错误 latest 的客户端可能得到那个较低版，高于或等于它的客户端则得不到已经发布的最高版。
- 影响：单一 feed 可能长期停滞或在首个带更新器的正式版附近仍指向无 appcast 的旧 release。「暂时指向较低版，下一次发布即可修复」的影响和恢复条件不完整。
- 修法方向：保留标签确定构建号、创建前确定显式 latest 的方向。给高标签未发布/发布失败定义可执行判据或恢复步骤，例如只让有已发布正式 release 的更高标签影响当前资格，并明确可用 feed 的切换窗口；对获准保留的并发竞态准确写明会影响哪些用户、由何种成功发布或维护者操作恢复。用高标签存在但没有 release、低标签先取快照却最后发布两组夹具保护。不需要恢复对旧 appcast 的构建号基线解析。〔[GitHub Releases API：标签与已发布 Release、make_latest](https://docs.github.com/en/rest/releases/releases)〕。

**AU-R9-F2 · P2 · OPEN · 归属架构，任务 6 同步。** `docs/topics/auto-update/architecture.md:115–122`；`docs/topics/auto-update/tasks.md:88–98`。

- 事实：DMG、ZIP、校验和上传并非一次事务；[`gh release upload` 分别上传文件](https://github.com/cli/cli/blob/trunk/pkg/cmd/release/shared/upload.go#L111-L127)。ZIP 成功、校验和请求失败后，按第 119 行须停止且不改任何资产；下一次仅重跑 `desktop` 会再次停下。DMG 单独成功也未定义安全续跑，且整条重跑遇到 [同标签 Release 已存在](https://github.com/cli/cli/blob/trunk/pkg/cmd/release/create/create.go#L500-L514)。第 122 行的「重跑该作业即可恢复」对此不成立。现有三资产齐全分支及已有有效配对分支本身不会产生错配。
- 影响：现行作业已把 release 公开为 latest，用户持续拿不到 appcast；任务的测试只钉上传顺序和已有 appcast 不覆盖，不能识别这些断点。
- 修法方向：把无 XML 时的部分资产状态和可恢复边界写全，明确何时继续补齐可验证的资产、何时停止交维护者按同一标签修复；以实际远端 ZIP 字节生成 XML，保持已有有效成对资产不可覆盖。用各上传断点及完整配对重跑验证，更新恢复承诺。〔[GitHub release upload](https://cli.github.com/manual/gh_release_upload)〕。

**AU-R9-F3 · P3 · OPEN · 归属架构、任务。** `docs/topics/auto-update/architecture.md:67–71,123`；`docs/topics/auto-update/tasks.md:91–97`。

- 事实：接线不只 `release` 和 `desktop` 作业。`.github/workflows/release-preflight.yml:125–138` 的 `evidence` 作业仍将 `GITHUB_RUN_NUMBER` 传给 `release-preflight-manifest.rb create`，脚本将它标为 `macos_build_number`，`verify` 也以相同语义输出（`scripts/release-preflight-manifest.rb:54–67,96–98,125–128`）。`scripts/check-release-preflight-workflows.rb:126–129` 单独校验该接线。按候选只改桌面作业，新的预检报告会把运行号记为已经不等于实际 App/Widget 的构建号。当前生产格式检查无需改：打包与构建脚本只校验正整数/同号，doctor 将 build 当字符串对照，Homebrew 的普通版本比较以短版本为主，Widget 与 Shared framework 共享工程构建号。
- 影响：预检证据仍能核对 CLI SHA，但其 `macos_build_number` 会错误指认该次桌面候选；后续运维不能从证据区分实际构建与运行序号。
- 修法方向：在任务 6 显式纳入 `evidence` writer 与校验器修改；可保持 schema 并写入桌面候选实际构建号，保留旧记录的历史语义和同 SHA、归档校验。只有明确把该字段改为历史字段并调整读取口径时才可保留旧值。〔[GitHub Actions 变量说明](https://docs.github.com/en/actions/reference/workflows-and-actions/variables)〕。

**AU-R9-F8 · P3 · OPEN · 归属同批需求与架构。** `docs/topics/auto-update/architecture.md:134–141` 的「不使用生产密钥」需写明仅指生产 Sparkle EdDSA；按任务 8 单列获准的 Cask 工作流可以使用发布 Developer ID 与公证凭据。否则同一段落的禁止与使用约束互相冲突。事实和修法见同批需求草稿 AU-R9-F8。〔[Apple 公证说明](https://developer.apple.com/documentation/security/notarizing_macos_software_before_distribution)〕。

### 评审摘要

- 独立冷上下文、只读设计复评；T3 Code / OpenCode / `openai/gpt-6.2-sol` / `high`。HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`；候选 `docs/topics/auto-update/architecture.md` blob `87382117d0e8ae49bc96ba9581097b7f1777f7ee`。
- 逐项审读 Round 8；以现行 workflow `needs`、证据脚本、T4 确切提交、Sparkle 2.11.0 和 GitHub CLI 源码核验有效路径，并独立推演中断/重跑。运行两份 Ruby workflow 检查、预检与发布分发脚本测试、文档/topic/空白检查，均通过，无 `missing local link`。未触发发布、公证、原生替换或 CE 门禁。

## Round 10 — 2026-12-20

### 📋 自动更新架构复评

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 上轮发现处置

- **AU-R6-F10 · CLOSED** 与 **AU-R9-F1 · CLOSED。** `docs/topics/auto-update/architecture.md` 第 52–72、110–114 行已闭合剩余发布接线与 latest 判定问题：
  - 构建号继续由 `scripts/macos-build-number.sh <tag>` 从标签语义版本确定性推导（公式与 Sparkle 2.11.0 数值比较已在第 9 轮确认）。
  - latest 判定放在 `release` 作业执行 `gh release create` 之前，使用 `gh api --paginate` 分页取全全部 release，排除 draft 与 prerelease，仅与已发布正式版按语义版本比较；已推送但创建失败或未发布的更高标签不再影响判定；高于全部已发布正式版时显式传 `--latest=true`，旧线补丁传 `--latest=false`，RC 保持 `--prerelease`。该时点与 `.github/workflows/release.yml` 第 20–103、184–189 行的 `release → desktop` 作业顺序一致，本地 `gh release create --help` 确认支持 `--latest[=true|false]`。
  - 并发两个正式版发布的残余竞态描述属实（双方均在对方创建前完成比较并传 `--latest=true`，后创建者成为 latest；若较低版后创建，构建号低于它的用户会收到该版，已发布的更高版不会经 Sparkle 提供，后续旧线补丁传 `--latest=false` 不会纠正，需更高的新正式版或维护者执行 `gh release edit <最高正式版标签> --latest` 纠正）。本地 `gh release edit --help` 确认支持 `--latest[=true|false]`。
- **AU-R9-F2 · CLOSED。** `docs/topics/auto-update/architecture.md` 第 115–122 行将上传策略收敛为「全无则首次上传、齐全且相符则复用、其他一律停止并列出已有与缺失资产」，全程禁用 `--clobber`：
  - 首次上传（0 件桌面资产）时先传 DMG、ZIP 与桌面校验和，最后传 `appcast.xml`，保证 appcast 出现时其引用的 ZIP 已就位，不会留下指向错误字节的 appcast。
  - 资产齐全的重跑不重传，下载已有资产核对 ZIP 与桌面校验和、enclosure URL/长度、`sparkle:version` 与推导构建号一致，并以 `sign_update --verify` 验证签名（第 121 行明确 `SPARKLE_ED_PRIVATE_KEY` 在生成与核对步骤均经 stdin 传入；已核对 [Sparkle 2.11.0 `sign_update/main.swift` 第 177–234 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/sign_update/main.swift#L177-L234)，传入 `--ed-key-file -` 时先从 stdin 解析密钥再执行 `--verify`）。
  - 部分上传或任一核对不符时一律停止并列出已有与缺失资产，由维护者用 `gh release delete-asset` 删除全部桌面资产后仅重跑 `desktop` 作业（本地 `gh release delete-asset --help` 确认命令存在；`.github/workflows/release.yml` 第 306 行确认 `cask` 作业 `needs: [release, desktop]`，未完成时 tap 不会引用）。第 122 行同步修正了「已上传一部分时需先删后重跑」的恢复描述，不再与现状冲突。该设计与 `.github/workflows/release.yml` 第 276–295 行现行上传步骤的改造点完全对应。
- **AU-R9-F3 · CLOSED。** `docs/topics/auto-update/architecture.md` 第 67–72 行已明确 `.github/workflows/release-preflight.yml` 的 `desktop` 候选与 `evidence` 作业均改用 `macos-build-number.sh "v$app_version"` 产出构建号，证据清单字段与格式保持不变（按 `apps/macos/Config/AgentDeck.xcconfig` 第 9 行当前 `0.6.0` 推导为正整数 `60099`，满足 `scripts/release-preflight-manifest.rb` 第 58 行正整数校验），旧清单保持原义；`release` 作业改由标签推导构建号且仍校验同 SHA 预检成功，并明确同步更新 `scripts/check-release-preflight-workflows.rb` 与 `scripts/test-release-preflight.sh`。
- **AU-R9-F8 · CLOSED。** `docs/topics/auto-update/architecture.md` 第 124、131、136 行清晰划分两类凭据边界：生产 Sparkle EdDSA 私钥（`SPARKLE_ED_PRIVATE_KEY`）仅在 `.github/workflows/release.yml` 的 `desktop` 作业使用，预检与所有隔离验收均使用临时测试密钥；公证凭据仅在发布工作流使用；Developer ID 签名身份用于发布工作流及维护者在独立测试账号中运行的直装验收；预检维持 ad-hoc 签名、不公证（核对 `.github/workflows/release-preflight.yml` 第 155 行属实）。
  - **Sparkle 2.11.0 源码核验（直装候选不公证依据成立）**：核对 [Autoupdate/SUPlainInstaller.m 第 48–53、94–124 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Autoupdate/SUPlainInstaller.m#L48-L53)、[Sparkle/SUFileManager.m 第 120–160 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUFileManager.m#L120-L160)、[Autoupdate/SUCodeSigningVerifier.m 第 26–137 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Autoupdate/SUCodeSigningVerifier.m#L26-L137) 与 [Sparkle/SUUpdateValidator.m 第 271–375 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUUpdateValidator.m#L271-L375)：本地产出的候选不带 `com.apple.quarantine` 隔离属性；Sparkle 安装器在 `_performInitialInstallationWithFileManager` 中会调用 `releaseItemFromQuarantineAtRootURL` 递归清除新包的隔离属性，`gktool scan` 仅作为非致命预热；代码签名校验使用 `SecCodeCopyDesignatedRequirement` 与 `SecStaticCodeCheckValidityWithErrors`，不要求 Apple 公证。因此维护者测试账号中的本机 Developer ID 签名（不公证）候选可满足 Widget App Group 的 Team ID 要求，并可启动及完成 Sparkle 更新。
- **Cask 范围精简关联项（AU-R7-F4、AU-R9-F4–F7）· CLOSED（按产品负责人第 9 轮后决定）。** 第 90–91、129–136 行保留了 `auto_updates true`、两条登记路径与 Homebrew 7.0.21 边界说明，明确写明本版不新建 Cask 联合验收或 RC 跨轨验收，仅保留模板声明验证与现有 real-brew 回归；已删除的 Cask 验收模式与公证三版本流程无残留引用。
- **既有已关闭项复核（AU-R6-F5–F9、AU-R7-F2、AU-R8-F1、AU-R8-F3）· 无回退。** 生产/测试打包模式隔离、`--embed-release-notes` 严格校验、T4 提交 `eee8a334` 依赖条款、非原子移包缺失窗口边界及密钥轮换说明均保持准确。

#### 新发现

无。

#### 跨文档与代码核对

- 与 `docs/topics/auto-update/requirements.md`、`docs/topics/auto-update/tasks.md` 及未变动的 `docs/topics/auto-update/ux/desktop-update.md`（blob `c21290bea9f767751777cd5058981e4455fc6fec`）完全一致。
- 文中引用的基线位置与实现细节经源码核对均准确（包括 `scripts/package-macos-app.sh` 第 110–118 行、`.github/workflows/release.yml` 第 45–69、86–103、227–299、306 行、`.github/workflows/release-preflight.yml` 第 125–138、155、195–208 行、`scripts/release-preflight-manifest.rb`、`scripts/check-release-preflight-workflows.rb` 与 `scripts/release-notes-from-tag.sh`）。

#### 评审摘要

- **评审者与方法**：独立冷上下文、只读设计复评；T3 Code / Antigravity / Gemini 4 Neon / High。逐项追踪 Round 9 全部未关闭项与范围裁定，核对 `.github/workflows/release.yml`、`.github/workflows/release-preflight.yml`、`scripts/` 现行脚本、本地 `gh` CLI 标志定义，以及联网拉取并逐行核验 Sparkle 2.11.0 源码。
- **Reviewed state**：分支 `t3/auto-update-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`；未提交的 `docs/topics/auto-update/architecture.md` Git blob `a561b8cabc01bbce8bba90582b470b571c107e85`（参照 `docs/topics/auto-update/ux/desktop-update.md` blob `c21290bea9f767751777cd5058981e4455fc6fec`）。
- **验证命令与结果**：
  - `git hash-object` 核对四份文档 blob：退出码 `0`
  - `/usr/local/bin/python3.14 scripts/check-docs.py`：退出码 `0`（无 `missing local link`）
  - `bash scripts/check-topic-docs.sh auto-update`：退出码 `0`
  - `ruby scripts/check-release-workflow.rb .github/workflows/release.yml`：退出码 `0`
  - `ruby scripts/check-release-preflight-workflows.rb .github/workflows/release-preflight.yml .github/workflows/release.yml`：退出码 `0`
  - `bash scripts/test-release-preflight.sh` 与 `bash scripts/test-release-distribution.sh`：退出码 `0`
  - `make check-whitespace` 与 `git diff --check`：退出码 `0`
  - `gh release create --help` / `gh release edit --help` / `gh release delete-asset --help`：退出码 `0`
  - 联网核对 Sparkle 2.11.0 `SUPlainInstaller.m`、`SUFileManager.m`、`SUCodeSigningVerifier.m`、`SUUpdateValidator.m`、`sign_update/main.swift`：退出码 `0`
- **未覆盖范围**：本轮为只读架构复评，未修改任何工作树文件，未执行构建、真实签名/公证、回环 ATS 实测、原生替换、发布或 CEv1 门禁。
