---
status: active
topic: quota-stability
subject: architecture.md
---

# architecture.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：4.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**QS-R1-F1 · P1 — 已知失效后，新 Widget 时间线仍可显示旧账号。**
- 位置：`docs/topics/quota-stability/architecture.md:68`、`docs/topics/quota-stability/ux/widget.md:26`。
- 风险：App 接受 B 账号或确认整区不可用后，写入若在提交前失败，磁盘仍保留未到期的 A；Widget 的新请求会重读该文件。十分钟有效期只能限制残留时间，不能满足“下一次时间线旧代不回流”。这与 OS 何时重绘已交付画面是两个问题。
- 依据：`apps/macos/AgentDeckShared/WidgetSnapshotPublisher.swift:121`、`apps/macos/AgentDeckWidget/WidgetTimeline.swift:114`。
- 建议修复：定义提交前重验及 Widget 可据以撤销或拒读的条件；分别验收写失败后的新 entry、既有画面及恢复发布。若撤销无法传达，明确该组合仍阻断 A8。
处置：OPEN

**QS-R1-F2 · P2 — 只刷额度没有取得桌面新投影的路径。**
- 位置：`docs/topics/quota-stability/architecture.md:63`、`docs/topics/quota-stability/tasks.md:59`。
- 风险：现行 `fetchSubscription` 直接读公开 `quota`；Claude 在该入口还叠加本地缓存，命令读取错误在 Swift 变为 `nil`。保持 CLI 输出不变时，这条路径拿不到 `presentation` 或可用于替换旧值的可信失败结果。
- 依据：`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2161`、`cmd/agentdeck/quota.go:61`。
- 建议修复：指定桌面只读投影的传输入口、Claude 本地叠加规则和错误类型，将生产者与命令边界列入任务；用传输夹具对照独立刷新、完整刷新与原 CLI。
处置：OPEN

**QS-R1-F3 · P2 — Antigravity 的现有证据位不足以兑现 D2。**
- 位置：`docs/topics/quota-stability/architecture.md:48`、`docs/topics/quota-stability/architecture.md:55`。
- 风险：官方 usage 和无邮箱 StatusLine 在身份证明过期后仍可给新窗口写入 `account_evidence=1`；依赖旧证明的历史窗口也可有同一个值。按这一个位筛选，会误撤合格新数，或者误留旧数。
- 依据：`internal/quota/antigravity_capture.go:165`、`internal/quota/antigravity_capture.go:307`、`internal/quota/antigravity_refresh.go:573`。
- 建议修复：定义每窗证据来源和期限，或给出可等价推导的条件；回放证明到期、只收到部分无邮箱新窗、后续失败和真正换号。
处置：OPEN

**QS-R1-F4 · P2 — D1/D3 的期限没有绑定到确定的读数及发布。**
- 位置：`docs/topics/quota-stability/architecture.md:54`、`docs/topics/quota-stability/architecture.md:64`。
- 风险：“新的可信额度读验证”未区分新观测、重读同一批 SQLite 行和另一客户端的新读。Claude 同一周期可先刷新同账号身份，随后额度读取失败；直接取新的 `current_until` 也可能推迟已给旧窗的硬期限。草稿还缺少重启后如何识别回拨导致的旧数复活。
- 依据：`internal/quota/refresh_schedule.go:330`、`internal/quota/refresh_schedule.go:514`、`apps/macos/AgentDeckShared/WidgetSnapshotPublisher.swift:96`。
- 建议修复：按窗和客户端规定时钟锚、续期及不可信时钟时的降级；补重复失败、另一端单独更新、重启及回拨案例。明确历史文件缺字段降级的适用范围，避免顺带改变 Codex 的旧文件读取行为。
处置：OPEN

**QS-R1-F5 · P2 — Lane B 包住了一条现行合同回归。** `docs/topics/quota-stability/architecture.md:39` 所述无键暂态须区分当前已证的密钥更换撤回；暖态拒收该撤回是现行合同问题。见[需求记录](requirements.md)。
处置：OPEN

**QS-R1-F6 · P2 — Claude 部分恢复的显示规则未定。**
- 位置：`docs/topics/quota-stability/architecture.md:20`、`docs/topics/quota-stability/architecture.md:49`。
- 风险：两条共享行只对 `/usage` 文本原子；合法本地缓存可只提供其中一条。基线只要看到任一较新的缓存或 StatusLine 窗口，就解除整卡失败判定，另一条旧共享窗可能一起显示成正常。
- 依据：`internal/quota/claude_local_commit.go:30`、`internal/quota/model.go:85`、`internal/desktop/subscription.go:307`。
- 建议修复：定义较新五小时窗与未更新周窗／模型窗各自的状态、整卡恢复条件；任务 2 分窗断言，不从失败响应补齐。
处置：OPEN

**QS-R1-F7 · P2 — “每次动作至多一次查询”写窄了现行权限。** `docs/topics/quota-stability/architecture.md:74` 需区分一次按钮授权、最多一次额度命令及条件允许的版本、Credits 查询。见[任务记录](tasks.md)。
处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

- Claude 失败写入并不删除旧窗口，较新合格观测可恢复投影；Antigravity 普通失败保留同代窗及原年龄。隔离证据支持两条不同的投影现象，草稿保留了历史根因未定位的边界。
- 已核对 Claude 的周期、代际写入防线及 Antigravity 的提交前重验。确认失效会清理旧窗口，Antigravity 也清理 Credits；已提交的非法设置可单独降级整区。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，OpenCode `openai/gpt-6.2-sol`，档位 `xhigh`（线程配置回读），请求 `v0110-t7-design-review-01`；作者为 Codex `gpt-6.2-sol`。按版本契约、两张原单、现行源码、原型和已有诊断日志做只读设计评审。
- Reviewed state：分支 `t3/quota-stability-design`；HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`；`requirements.md` `b05272e4d492c70df1e41a7e4031f158dacec515`；`architecture.md` `a90f445f4fe058642f5ab721c82df949ea487fcb`；`ux/menubar.md` `1eb67d453243d448daf4c30f9f75175f61373dbe`；`ux/widget.md` `d9a7cb03b73ed75c3c501f1f1c9df734389f10fb`；`tasks.md` `41a8093fd94ce5d54ceb49e0ba75d881a4fd59bf`。版本契约 `docs/topics/v0-11-0-contract/tasks.md` blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`。
- 证据：`git hash-object`（五个文件评审前后及版本契约）、`git status`、`git rev-parse HEAD`、`BEADS_ACTOR=opencode agentdeck-bd show`（I1、I2）、`BEADS_ACTOR=opencode agentdeck-bd comments ad-v0-11-0-contract-assemble`、`python3 scripts/check-docs.py` 及 PNG 尺寸核对均退出 `0`。其余为 `rg`、`nl`、`sed`、`cat` 的只读核对。文档检查只证明结构。已有组合时间线日志在冷态断言后报 `state_busy`，不证明完整双端链通过。
- 未覆盖：未重跑 Go／Swift／Xcode 测试，未生成原型、构建 App 或实测 WidgetKit、A8/A9；未读取真实客户端、账号、状态根或 App Group。评审未修改仓库文件，未写 Beads、CEv1 或 Git。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**QS-R2-F1 · P1 — 撤回提交与 Widget 最终交付之间仍有竞态。**
- 位置及依据：`docs/topics/quota-stability/architecture.md:84-86,90-93`、`apps/macos/AgentDeckWidget/WidgetTimeline.swift:301-316`、`apps/macos/AgentDeckShared/WidgetSnapshotPublisher.swift:121-145`。发布串行域管 App 写入，extension 独立组装并返回快照或时间线。
- 风险：扩展读允许 A、快照 A、再次读到允许 A，随后被挂起。App 成功写入拒绝并请求重载，扩展恢复后才返回携带 A 的结果。两次读取都合法，交付却在撤回之后，不属于文中「撤回提交前已交付」。这次连拒绝写失败都不需要。十分钟不能充当换号豁免。
- 建议修复：定义跨进程可证明的最终授权与交付边界，说明如何与撤回排序。分别对 snapshot 和 timeline 在最后一次读后、交付前设置暂停点并提交撤回。若只能证明授权检查的顺序，明确不能证明的交付区间并按 A8 阻断处理，不再靠追加一次读消除竞态。

处置：OPEN

**QS-R2-F2 · P1 — Claude 文件先认出 B、随后不可读时，库内 A 仍可能重新获准。**
- 位置及依据：`docs/topics/quota-stability/architecture.md:64,71-79,84-85`。现有 `internal/quota/claude_local_projection.go:24-55` 在读文件失败时返回 nil，`internal/desktop/subscription.go:261-289` 保留库内结果。推进库代的是 `internal/quota/identity_transition.go:92-123` 的写事务。
- 风险：库内 A 的身份和窗口尚有效。只读入口看到明确不同的 B，撤 A，但不能修改库。写者还未完成时文件缺失或不可读，下一次请求甚至重启后读到相同库代的 A。它有新的请求次序，重新发布也可有新的编号。收据只绑定发布编号和撤回序号，未规定如何识别已被否决的库代。另一个方向上，尚未入库的 B 窗也没有第 64 行要求的提交锚。
- 建议修复：规定已见异号后对旧库代持续拒读的条件、跨重启依据和解除条件。文件独立窗口未取得可复用的合格提交锚前，明确 Widget 的降级结果。验 A→文件 B→文件缺失→重启→写者确认 B，含完整和独立读取，保留公开 CLI 兼容。

处置：OPEN

**QS-R2-F3 · P2 — 通用继承规则会提升没有同号证据的 Claude 窗口。**
- 位置及依据：`docs/topics/quota-stability/architecture.md:48-55` 将继承适用于本窗无账号、同代身份在期的情形。`docs/specs/cli-design.md:3671-3688,3844-3855` 仅对 Antigravity 规定该继承。Claude 无法比较的捕获保留但没有同号证据，见 `internal/quota/identity_reconfirmation.go:31-35,199-211`。文本窗也明确写 0。
- 风险：A 的身份仍在期，Claude 捕获时临时读不到可比账号。若套用第 51 行，该窗口可能按 A 确认、借套餐并在失败后保留。仅凭时间落在证明期内无法补足捕获时缺少的比较。
- 建议修复：给四类证据加来源准入表，限定可继承的生产者。分别断言 Claude 无比较的 StatusLine、文本、可比文件和 AGY 无邮箱窗口，禁止无凭据的 Claude 窗提升为同号。

处置：OPEN

**QS-R2-F4 · P2 — 正常刷新也会因十分钟上限反复撤数。**
- 位置及依据：`docs/topics/quota-stability/architecture.md:61-65,100`、`docs/topics/quota-stability/requirements.md:33-35`、`docs/specs/cli-manual.md:1277-1280,1309-1311,1383-1390`。
- 风险：取允许的 30 分钟间隔，t=0 同号身份和五小时窗成功，未到重置，之后没有新帧或失败。t=10 分钟身份和读数仍合格，探测尚未到期，但按每窗写入时起算的硬限制，Widget 要撤数直至下一次新观察。15 分钟间隔也会出现空档。用户批准的是降级旧值上限，文中将它用于健康新读数，形成新的双端交替。
- 建议修复：区分正常验证持续成功和失去验证后的保留，写清健康有效性与不可续的降级上限如何衔接。不能把重读旧行当新观察，不能增加探测。验 5/15/30 分钟正常周期、失联、重复失败、另一端更新、重启和回拨。若要求健康读数也定时消失，需明确该产品取舍。

处置：OPEN

[QS-R2-F5](tasks.md) 同时涉及 `docs/topics/quota-stability/architecture.md:97-104` 的 Claude 权限对照。处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

AGY 的旧证据位、重置与分窗保留已分开。留存用失败前独立轮证明，重复失败和其他端更新不推迟截止。独立撤回收据可挡住拒绝已落盘、快照仍为 A 的常见失败。

#### 📝 总结

拒绝写失败但新快照已落盘时，旧允许编号与新快照不匹配，应拒读。两者均写失败且 A 仍可读时，十分钟只约束授权残留，不能证明账号隔离。作者明确将其列为 A8 阻断，符合上轮要求。已交付画面的实际重绘另计。新 helper 的无探测、无迁移、无状态写入是设计约束，尚无实现可验证。

评审者与方法：同一 Codex harness 全新冷会话，GPT-6.3 Astra / high，作者为另一模型 GPT-6.2 Sol。只读对照首轮记录、版本契约、现行代码和修订稿，逐项推演反例并目视核验标本。产品决定采用主控转述，未操作 Beads。

Reviewed state：分支 `t3/quota-stability-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/quota-stability/architecture.md` Git blob `879956d4e39fa8e4dea4b77c33186359d40ba886`，版本契约 `docs/topics/v0-11-0-contract/tasks.md` blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`。

证据：`git hash-object`、`git status --short -uall`、`git diff`、`git diff --check`、`python3 scripts/check-docs.py`、`node --test prototype/src/*.test.js`（322/322）、`node prototype/tools/quota-stability-specimens.mjs --check`（13/13）均退出 0。

未覆盖：未运行 Go、Swift、Xcode、App、真实账号、真实状态目录及 App Group、系统 WidgetKit 或版本装配。未写仓库或查询完成门禁。

#### 上轮发现处置

- QS-R1-F1 CLOSED。第 84–93 行补了提交前复核、拒绝优先、新快照回读后允许、双读及双写不通阻断。另见 QS-R2-F1 的末次读取后交错。
- QS-R1-F2 CLOSED。第 71–79 行和任务 12、4、5 明确专用只读端点、Claude 叠加、错误分类及公开 CLI 对照。后续跨请求撤回见 QS-R2-F2。
- QS-R1-F3 CLOSED。第 50–55 行分开 AGY 直接、继承、匿名和历史未知，继承取较早证明截止。旧位不足见 `internal/quota/antigravity_capture.go:165-170,307-316`、`internal/quota/antigravity_refresh.go:573-582`。
- QS-R1-F4 CLOSED。第 61–65 行冻结获胜读数、留存前证明、双时钟和重启边界，旧文件降级限定 T7。健康读数适用范围另见 QS-R2-F4。
- QS-R1-F5 CLOSED。第 83 行和任务 11 单列暖态失效。核对 `internal/desktop/subscription_antigravity.go:44-51`、`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:3476-3495`。
- QS-R1-F6 CLOSED。第 57 行允许单窗恢复，整卡需共享行补齐并处置模型窗，符合 `internal/quota/claude_local_commit.go:30-66` 的部分输入。
- QS-R1-F7 CLOSED。第 99–104 行分别限制 AGY 版本、额度与 Credits，符合 `docs/specs/cli-manual.md:1353-1396`。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：7.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**QS-R3-F1 · P2 — `quota-claude-veto-v1.json` 崩溃残留 `pending`、首次缺文件与 `不可判定` 的状态转移未拆清，存在旧代复活或健康额度误拒风险。**
- 位置：`docs/topics/quota-stability/architecture.md:74-76`（同步影响 `docs/topics/quota-stability/tasks.md:69`）。
- 真实触发场景：
  1. 崩溃/写否决失败后重启复活旧代：SQLite 持有 Claude 代 A，App 读取前原子写入 `pending(gen=A)`，读到文件 B 确认异号，但写 `vetoed(gen=A)` 失败或进程崩溃；随后 `.claude.json` 不可读（`不可判定`）或回到 A（`同账号`），App 重启后发起新读取。第 75 行只写「处理中崩溃留下的待完成记录……启动先拒读旧 Claude。正常完成且明确没有异号的请求可清除本轮待完成标记，不能清除已存在的否决」，未规定启动时将崩溃残留的 `pending(gen=A)` 提升为 `vetoed(gen=A)`；下一轮读取覆盖或清除 `pending` 后可能复活旧代 A，与第 76 行「重启后由启动前的待完成记录拒读」冲突。同时冷启动首读前 App 尚不知库内代次，待完成标记中「该根代」的取值也未交代。
  2. 无 `.claude.json` 可比账号的健康用户或 v0.10.0 首次升级：用户通过 `auth status` 与 `/usage` 或 StatusLine 获取有效 Claude 额度（`.claude.json` 缺失或无 `oauthAccount`，属于第 122 行明确支持的场景），升级启动时 `quota-claude-veto-v1.json` 尚不存在（第 75 行「已启用域缺记录」），后续只读请求返回 `不可判定`。第 75 行把「已启用域缺记录」与崩溃残留、损坏同等对待，且未界定 `不可判定` 是否算「明确没有异号」：若不算，该健康用户在无代际推进时会被持续拒读；若算且不先将残留 `pending` 升格为 `vetoed`，又会落入场景 1。
- 风险：在否决写失败加重启路径上可能重新展示已见异号的旧账号 A，破坏账号隔离；或把未建否决文件的升级用户及无 `.claude.json` 用户的健康 Claude 额度持续误撤。
- 依据：`docs/topics/quota-stability/architecture.md:72,74-76,122`、`internal/quota/claude_local_projection.go:22-54`、`internal/desktop/subscription.go:261-297`。
- 建议修复：在 `docs/topics/quota-stability/architecture.md:74-76` 拆清三类状态转移：(1) 启动读到崩溃残留 `pending`（含冷启未获代次时的保守记录）或损坏文件，立即升格/视同对该代（或当前库代）的持久 `vetoed`，仅严格高于该代的受保护写事务新代可解除，禁止被后续轮次覆盖清除；(2) 已启用域首次/升级缺文件时原子初始化为干净基线，不与崩溃残留或损坏混同为否决；(3) 明确仅本轮同请求在无既往否决时完成且返回 `同账号` 或 `不可判定` 才可将本轮 `pending` 置回 `settled`，而 `vetoed` 不受 `同账号` 或 `不可判定` 影响。在 `tasks.md:69` 同步补齐两类反例。
- 处置：OPEN

**QS-R3-F2 · P2 — 健康态 30 秒续证持独占锁且不发 `reloadTimelines`，与 Widget 末端零等待试取共享锁碰撞时会把健康 Widget 误撤空 3–5 分钟。**
- 位置：`docs/topics/quota-stability/architecture.md:62,97`（同步影响 `docs/topics/quota-stability/tasks.md:76,86`）。
- 真实触发场景：正常 15 或 30 分钟采集周期内，App 处于健康态，每 30 秒通过本地核验更新 `quota-visibility-v1.json` 的 `verified_at`；按第 97 行提交收据需获取 App Group 独占锁并回读确认，且按第 62 行「沿用原轮不滥发 `reloadTimelines`」。当系统唤醒、磁盘 I/O 繁忙或调度对齐时，WidgetKit 按 `WidgetTimelinePolicy`（`apps/macos/AgentDeckWidget/WidgetTimeline.swift:6-17`，3–5 分钟刷新间隔）调用 `timeline`/`snapshot`，在末端执行非阻塞「试取共享锁」撞上该独占写，按第 97 行「共享锁忙或验证失败立即生成无 T7 数据结果」直接产出无 T7 数据的 entry。由于本次是纯续证、App 不会触发 `reloadTimelines`，健康 Widget 会一直空白或显示不可用直到下一次 WidgetKit 刷新（3–5 分钟甚至更长）。
- 风险：在健康态引入新的间歇性清窗/长时间空白，违背解决间歇性异常与健康态不撤数的目标。
- 依据：`docs/topics/quota-stability/architecture.md:62,97`、`apps/macos/AgentDeckWidget/WidgetTimeline.swift:6-17`。
- 建议修复：因 App 持独占锁仅做本地单文件原子替换与回读、不等待 Widget 或调用 WidgetKit，不存在环路死锁；在 `docs/topics/quota-stability/architecture.md:97` 将 Widget 末端取共享锁改为极短有界等待/重试（超时仍失败关闭），或在锁忙时采用不致长达 3–5 分钟空白的有界恢复机制，并在 `tasks.md:76,86` 增加续证独占写与 `timeline`/`snapshot` 重叠的断言。
- 处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

- R2 的五项架构相关发现均已给出结构化回应：`inherited` 明确限定于官方 Antigravity usage 与无可比邮箱的 Antigravity StatusLine，阻断了 Claude 无比较窗口越权继承；健康态（`verified_at`）与降级态（十分钟上限）的边界划分清晰，满足 5／15／30 分钟正常周期不撤数且失联时保守锚定末次健康证明。
- Claude 调用计数表（`初始本地 reader / 使用查询后的强制重读 / auth status / /usage`）与 `internal/quota/refresh_schedule.go:330-500` 及 `internal/quota/claude_schedule.go:10-110` 的实际调度、两轮无变化倍增、2 分钟重置重试、15 分钟容差及失败后强制重读一致。
- App Group 专用锁将应用侧可控的撤回与末端授权线性化，且与 T4 探测标记、根锁分离，未引入跨系统锁环，并如实说明 WidgetKit 异步返回尾段与系统重绘的无上界事实。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，不同 harness 的冷会话（Antigravity harness，`Gemini Neon (High)`；作者为 Codex harness `gpt-6.2-sol`）。只读对照前两轮正式评审记录、v0.11.0 版本契约（T7 与 A8/A9）、已通过的 T4/T5 设计、现行 Go/Swift 源码及原型标本进行独立复评。
- Reviewed state：分支 `t3/quota-stability-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/quota-stability/architecture.md` Git blob `91c52ed2db2de610708d78da893d7d01fdcba1c3`（未改文档核验：`docs/topics/quota-stability/requirements.md` `43d9d254ed0958f0394ee9a616c33ecb148ff92a`、`docs/topics/quota-stability/ux/menubar.md` `63eb58a9ea6c0a8d9a9179a8ed7e81e79dced763`）。
- 证据命令与退出码：`git rev-parse HEAD`、`git branch --show-current`、`git hash-object`（全部目标文档与标本清单）、`git status --short -uall`、`git diff --check`（退出码 `0`）、`python3 scripts/check-docs.py`（退出码 `0`）、`node --test prototype/src/*.test.js`（322/322，退出码 `0`）、`node prototype/tools/quota-stability-specimens.mjs --check`（13/13，退出码 `0`）。
- 未覆盖范围：未执行 Go、Swift、Xcode 测试或构建；未运行真实 App、WidgetKit、真实账号、真实 `~/.agentdeck` 或真实 App Group；未修改仓库文件，未写 Beads、CEv1 或 Git。另需注意：关于 `architecture.md:99,106` 对解锁后异步返回尾段与双写失败「阻断 A8」的判据本身是否会使联合验收永久无法通过，属待用户裁定的产品验收问题，已在汇报中单列，未擅自改写判据。

#### 上轮发现处置

- `QS-R2-F1` CLOSED。`docs/topics/quota-stability/architecture.md:93-106` 已引入 App Group 专用非替换锁文件对撤回提交（独占锁加回读）与 `snapshot`/`timeline` 末端同步授权（共享锁）线性排序，不再靠追加一次读消除竞态；已定义两类暂停点（末读后锁前、解锁后返回前）并如实区分锁内可控授权与不可证的系统交付尾段。新引入的锁忙策略与健康续证重叠问题另记 `QS-R3-F2`；「阻断 A8」判据的可通过性问题单列交主控提请用户裁定。
- `QS-R2-F2` CLOSED。`docs/topics/quota-stability/architecture.md:70-77` 已规定 App 独占私有 `quota-claude-veto-v1.json` 跨请求/跨重启持久化已见异号后的旧库代否决、仅严格更高受保护写事务新代可解除，明确 B 未入库时菜单栏受限展示与 Widget 零窗降级，保持公开 CLI 兼容。新引入的 `pending` 崩溃残留、首次缺文件与 `不可判定` 状态机缺口另记 `QS-R3-F1`。
- `QS-R2-F3` CLOSED。`docs/topics/quota-stability/architecture.md:44-55` 新增来源准入表，将 `inherited` 严格限定为官方 Antigravity usage 与无可比邮箱的 Antigravity StatusLine，明确无比较值的 Claude StatusLine 与 `/usage` 文本保持 `anonymous`，不确认窗口、不借套餐、无失败宽限；核对 `internal/quota/identity_reconfirmation.go:31-35,199-212`、`internal/quota/antigravity_capture.go:289-323`、`internal/quota/antigravity_refresh.go:569-580` 一致。
- `QS-R2-F4` CLOSED。`docs/topics/quota-stability/architecture.md:62-64` 已按主控裁定将十分钟上限仅用于降级态，健康态凭 30 秒本地核验的按端 `verified_at` 沿用正常窗口与证明期限，5／15／30 分钟周期跨第十分钟不撤数；失联超 5 分钟后以末次健康证明保守锚定降级截止，且不增加外部探测、不跨端或借重发续期。
- `QS-R2-F5` CLOSED。`docs/topics/quota-stability/architecture.md:114-127` 已补齐 Claude 各入口（禁用/在途、周期新鲜/到期、文件不可用或不可比、手动/旧手动、`--local-only`/只读投影）的四列调用计数与 T4 动作 ID、按端查询标记边界，核对 `internal/quota/refresh_schedule.go:330-500` 与 `internal/quota/claude_schedule.go:10-110` 一致。

## Round 4 — 2026-12-19

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

**QS-R4-F1 · P2 — 正常退出打断一次读取，可以长期撤掉健康 Claude 账号的所有新读数**

- 位置：`docs/topics/quota-stability/architecture.md:94-99,107`，同步涉及 `docs/topics/quota-stability/tasks.md:79-81`。
- 真实触发场景：账号 A 始终未变，库代为 G，App 已落盘本轮 `pending(G)`，尚未收到完整回复时用户正常退出。退出取消当前读取。第 96 行将取消归入 `vetoed(G)`，若来不及落盘，第 97 行也把残留升格为同一否决。重启后同号 A 的身份与新窗口可以持续写入 G。没有 `.claude.json`、靠身份回退与文本获得窗口的用户同样可达。
- 风险：第 98–99 行只允许严格更高的库代解除否决。即使接下来每轮都成功且有全新观测，菜单栏和 Widget 仍会持续缺数，用户可能需要换号或注销才能恢复。第 107 行对取消和传输失败的描述也无法解除已经写下的否决。
- 依据：`apps/macos/AgentDeckApp/AgentDeckApp.swift:541-548` 与 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2981-2989,3458-3462` 表明正常退出会取消完整及独立额度任务。`internal/quota/identity_transition.go:15-38,118-136` 中同号同密钥返回空失效原因，只有原因非空才增加代次。`internal/quota/identity_reconfirmation.go:19-44,199-212` 中新文本和 StatusLine 窗口都可继续写在原代。普通成功没有隐含的升代动作。
- 建议修复：保留对不确定旧窗的拒读。能证明本轮尚未比较时可安全终止本轮待完成状态。对无法排除已比较的中断，规定由受保护写者在正常刷新中隔离旧窗并建立可恢复的新代，覆盖同账号重新确认后产生的新观测。禁止用同号重读或传输失败清除已证异号。任务 5 补正常退出、重启、同账号新窗恢复的回放，同时断言旧窗不回流。
- 处置：OPEN

**QS-R4-F2 · P2 — 待完成记录的已知库代可能落后于实际比较的库代，崩溃后放回已被否决的账号**

- 位置：`docs/topics/quota-stability/architecture.md:84,88,94-99`，同步涉及 `docs/topics/quota-stability/tasks.md:81,116-117`。
- 真实触发场景：App 按上次已知代 G 先写 `pending(G)`。在 helper 固定本轮读事务之前，独立的本地刷新已把从 A 切到 B 的基线和合格 B 窗提交到 G+1。用户又将文件账号切回 A，helper 在 G+1 上确认 B 与文件 A 不同。App 尚未成功写入新否决就崩溃。重启时文件不可读，磁盘仅有 `pending(G)`。G+1 已由受保护写者提交且隔离了 G 的旧窗，满足第 99 行对 G 的解除条件，却正是刚才应该否决的 B 所在代。
- 风险：重启后可能重新发布 B 的有效库窗。按根排队比较请求只约束 App 的观察次序，不能使另一个写者停止推进 SQLite 库代。第 95 行核对完整回复也救不回尚未更新的磁盘记录。
- 依据：`cmd/agentdeck/quota.go:479-508,568-577` 支持独立的本地刷新。`internal/quota/refresh_schedule.go:332-345,369-401`、`internal/quota/quota_delivery_guard.go:119-146` 和 `internal/quota/identity_transition.go:122-136` 允许其在保护下提交异号新代。`internal/quota/claude_local_commit.go:95-117` 可写入该代窗口。`internal/desktop/subscription.go:163-175,261-298` 在请求中另开读事务，`internal/quota/claude_local_projection.go:22-40` 的文件失读会留下库窗。设计未要求在比较文件之前证明磁盘待完成记录所指的代次与该事务完全一致。
- 建议修复：任务 12 让 helper 在固定事务中先校验预期根、epoch 与代次。若不匹配，只回报新代，禁止比较文件。任务 5 先持久更新待完成记录，再启动匹配的比较。另一可行办法是对无法证明绑定的残留统一走未绑定否决。补测 G 与 G+1 交错、异号后写失败、重启文件不可读，不得放行 G+1 的 B。
- 处置：OPEN

#### 🟡 建议改进

无其他独立项。

#### 🟢 优点

- `docs/topics/quota-stability/architecture.md:74-76,112-115,121` 将续证收敛为单写者保留授权字段的原子替换。重入后须重新确认本次核验仍有效，从末次挂起到提交不再让出执行权。拒绝、允许或快照身份变化仍取独占锁，末端在共享锁内核实当前授权、时钟与发布号并同步封装。先撤回则后续封装拒绝旧号，先封装则可能迟返，旧续证不能覆盖已提交的撤回。
- `docs/topics/quota-stability/architecture.md:123-132` 与 `docs/topics/v0-11-0-contract/tasks.md:74` 一致。可写时以确认失效到回读成功不超过十分钟验收。写失败时按最早降级截止拒绝新封装。已封装结果迟返和旧画面滞留单列，系统重绘没有十分钟保证。

#### 📝 总结

- 评审者与方法：Codex 同一 harness 全新冷会话，独立复评模型 `gpt-6.3-astra`，档位 `xhigh`，与修复者 `gpt-6.2-sol` 不同。按状态转移逐项推演，核对写事务、桌面读取、取消和 Widget 授权顺序，并用独立文件实验检查底层语义。两项新发现是设计允许的路径，未声称已在尚未实施的产品上复现。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/quota-stability/architecture.md` blob `55efda6cd6c74ad4eef7cf461586934b3c5e25c6`。
- 证据：`git hash-object`、所核源码的 `git diff --quiet HEAD -- …`、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。专题尚未跟踪，后者单独不覆盖新增文件，文档检查含未跟踪文件的空白检查。
- `python3 -` 的 Darwin 隔离实验退出 0。用私有目录描述符打开收据，读 97 字节后同目录重命名替换，旧描述符连同先读部分得到完整的 12000 字节旧内容，新描述符得到完整的 12000 字节新内容。两者 inode 不同，链接数分别为 0 和 1。独立锁文件的共享锁持有期间，另一描述符非阻塞试取独占锁失败，释放后成功。实验目录已清理。
- 未覆盖范围：未运行 Go、Xcode、真实账号、真实 App Group 或 WidgetKit 实测，未验证系统交付时长，未查询或写入完成证据。

#### 上轮发现处置

- `QS-R3-F1` CLOSED（原反例）。`docs/topics/quota-stability/architecture.md:88,92-99` 用私有目录区分从未初始化与既有记录丢失。首次或升级缺目录原子建立 `settled`，正常重启保留。无既往否决时仅本请求完整受信的同号或不可判定回复可结束本轮 `pending`，无文件的健康用户无需等新代。已初始化记录损坏或丢失、重启残留先拒读再持久否决，未知代先绑定可信下界，落盘失败继续拒读。既有否决不能被同号、不可判定或同代修订清除。原来同一 G 见异号再重启的路径已封住。新引入的取消后同号恢复、记录代次与实际比较代次错位分别见 `QS-R4-F1`、`QS-R4-F2`。
- `QS-R3-F2` CLOSED。`docs/topics/quota-stability/architecture.md:74,114-115,121` 取消纯续证的独占锁，收据在同一打开描述符上校验并读取，避开 `apps/macos/AgentDeckShared/AppGroupSnapshotBytes.swift:386-411` 的前后路径 inode 比对。上面的替换实验验证了旧描述符仍可读完。授权变化仍有锁内排序。
- `QS-R3-F3` CLOSED（接线归属）。`docs/topics/quota-stability/architecture.md:114` 指定同值与完整刷新均接入真实接口，任务处置见 `docs/topics/quota-stability/tasks.md:51,79-86`。

## Round 5 — 2026-12-19

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

**QS-R5-F1 · P2 — 退出打断比较后，只有 StatusLine 持续供数的用户没有恢复入口**

- 位置见 `docs/topics/quota-stability/architecture.md:52,60–61,94,101–108` 和 `docs/topics/quota-stability/tasks.md:65–66,82–83`。
- 真实场景。已选官方 Claude，开启读取和 StatusLine。Claude 在交互式终端可用，安装目录不在桌面 helper 的 PATH 或两个回退目录里。默认配置文件超过 8 MiB 时，本地 reader 也会拒读。用户从未切换账号，初始代 G 的捕获门禁开放。新 StatusLine 帧在最近失败之后到达，未超龄，原本按未确认显示。一次正常退出发生在比较已派发、回复尚未收到时。重启把残留转为 `vetoed(G)`。随后每次新捕获都可以成功入库，但仍属 G。桌面端既拿不到文件证明，也无法通过 `auth status` 补证。第 108 行要求有新可比证明才能同号隔离，第 105–106 行始终拒绝 G。新读数会一直消失。
- 可达依据。`docs/specs/cli-design.md:3631–3639,3671–3679` 允许文件不可用及无比较证据的捕获。`internal/quota/claude_exec.go:14–23,43–57` 限定可执行文件搜索范围，`internal/quota/claude_local_config.go:89–106,145–151` 拒读超限文件并允许返回空比较证据。`cmd/agentdeck/quota_capture.go:118–145` 的独立捕获不要求桌面端能启动 Claude。`internal/quota/identity_reconfirmation.go:180–215` 在初始开放态接受无比较值的帧，采用现有代。`internal/quota/refresh_schedule.go:330–386` 和 `internal/quota/identity_transition.go:118–136` 表明缺少可执行文件时身份证明失败，无法推进代。该场景不依赖伪造身份响应、损坏数据库或违反门禁。
- 风险。拒绝旧代符合隔离要求，但同一条规则把中断后新产生的无账号读数也永久拦住，与 `requirements.md:22–25,33–35,39` 和 `ux/menubar.md:19`、`ux/widget.md:18` 的未确认新读数规则冲突。即使后来取得可比身份，若直接沿用失效后的 `blocked`，也不能假定下一帧可自行重开门禁。`internal/quota/identity_reconfirmation.go:60–74,163–199` 要求先确认新代，关闭时在读取帧证据前已返回。
- 建议修复。给受保护写周期增加一条无需借用旧身份的恢复路径。可先限定为从未建立可比基线且捕获原本开放的情况。事务内确认根、epoch、代和原捕获资格，隔离所有旧窗并建立可验证的新边界。仅允许边界后开始、通过现有准入的新捕获按匿名显示，禁止带回登录、套餐、旧窗、宽限及旧请求。对已有可比身份的同号隔离，明确新捕获何时获准，覆盖没有可用缓存且文本持续失败的情况。不得凭文件失读、同号重读或一次取消清除已证异号。
- 处置为 OPEN。

#### 🟡 建议改进

无其他独立项。

#### 🟢 优点

- `architecture.md:84–88,100–104` 把比较授权绑定到真正使用的事务。元数据请求、元组不符和旧 helper 都拿不到比较权。旧请求返回「未比较」后不能继续比较，新请求须先持久化新绑定。实际入口 `internal/desktop/subscription.go:163–175,261–279` 与 `internal/quota/identity_snapshot.go:38–55` 支持在同一事务中读取 epoch、代、基线和窗口。
- `architecture.md:74–76,121–141` 保持纯续证、变更授权和最终封装的先后关系。与版本契约 A8 一致，可写时从确认失效至撤回回读不超过十分钟，撤回后及降级期限到点不得新封装旧值。已封装结果迟返和系统重绘延迟继续列为发布限制。

#### 📝 总结

- 评审者与方法。Codex 独立冷会话，模型 `gpt-6.3-astra`，档位 `xhigh`。按根、epoch、代、请求和可用证据逐项推演，核对退出、桌面读事务、独立写入、捕获及恢复源码。结论针对设计，未声称产品已复现。
- Reviewed state 为 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交 `docs/topics/quota-stability/architecture.md` blob `6d58786223d4b54dfe5fe94462593663cf73ad1b`。联查任务 blob `897319a4e4adefb4472511ac4901451bb7704688`，只读核对版本契约 `docs/topics/v0-11-0-contract/tasks.md:74`，blob `783fd0e48a7a84f0231b0d4aa15d1bdec1c5b305`。需求、菜单栏、Widget 三份已通过文档均与派单 blob 相符，未重评。
- 结清入口。首次或升级安装完整目录才初始化，正常重启保持已结清。没有既往否决时，仅未派发并关闭入口、收到终态「未比较」、完整可信的同号或不可判定可以结清本次待完成请求。以上都不能解除旧否决。已绑定否决只接受同根同 epoch、确证隔离的更高代并持久结清，恢复数字还须新观测。跨 epoch 重验隔离或重绑后继续拒绝。实际换根另验，不能借新根清除旧根否决。
- 拒读入口。待完成写失败不派发。明确异号、已派发取消、超时、回复丢失或不可信均否决，写失败保留待完成记录并在内存拒绝。重启残留、损坏、已初始化后缺失或无法验证先撤回，不能证明绑定时先取得可信下界。后续同号、文件失读、较新请求、同代新窗或 revision、隔离或回读不明均不能消除否决。未入库 B 只可按本轮独立文件证据在菜单栏预览，失读撤下，Widget 等提交。未找到已判异的同代重新获准路径。缺口在新匿名读数没有出路。
- 可以简化。把“比较是否完成”和“哪些观察还可展示”分开。前者仅管理有持久绑定的单次请求，后者由受保护写者维护单调的隔离边界。明确异号与不确定中断都挡住旧窗。写者按原准入区分有身份新窗与无归属新捕获，后者只凭可证明晚于边界的采集起点进入未确认态。读者统一检查边界、来源和期限，避免继续按退出、超时、重启等原因增加解禁分支。
- 证据。`git hash-object`、所核源码 `git diff --quiet HEAD -- …`、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。专题目录未跟踪，普通 diff 不覆盖其新增文件。文档结构通过不代表语义或门禁通过。
- `python3 -B -` 临时 SQLite 实验退出 0，目录已清理。两连接 WAL 下，写者在首次读前从 1 升至 2，读者看到 2。先固定 2 后写者升至 3，原事务仍读 2，下一事务读 3。借用现行表定义，初态为 `0/open_initial/-1`。用最小模型连续写三帧，进入更高代的为零。复用现行开门 SQL，隔离后 `1/blocked/-1` 更新零行，确认代置 1 的阳性对照更新一行。该实验只验证 SQLite 与门禁条件，采集及取消可达性依据上列源码。
- 未运行产品测试、真实账号、安装、App Group 或 WidgetKit 验收。未操作 Beads 或 CEv1。

#### 上轮发现处置

- `QS-R4-F1` CLOSED（原同号且可重新取得身份与读数的反例）。`AgentDeckApp.swift:541–548` 与 `EmbeddedHelperRunner.swift:2981–2989` 支持退出取消。`architecture.md:94,101–108,116` 在派发前可证未比较时结清，失联时保持拒读，再由已有守卫内的同号新证明隔离旧窗、升代和恢复新观测。守卫提交入口见 `internal/quota/quota_delivery_guard.go:119–146`。无可比证明且持续有合格捕获的不同路径见 `QS-R5-F1`。
- `QS-R4-F2` CLOSED。`architecture.md:86–88,100–105` 禁止把 G 的授权用于 G+1。重绑落盘后才比较，若否决落盘失败，重启保留实际比较代的保护。
- `QS-R3-F1` 仍 CLOSED。已证异号后同代重启、回到原号或文件失读都不结清。初次安装与已初始化记录丢失有不同处置。
- `QS-R3-F2` 仍 CLOSED。第 123–130 行纯续证原子替换、同一描述符读取和授权变更锁分工保持。
- `QS-R3-F3` 仍 CLOSED。第 123 行及任务 5、6 保留完整刷新与独立同值分支接真实发布器及失败重试的归属。

## Round 6 — 2026-12-20

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

**QS-R6-F1 · P2 — 隔离时没有 StatusLine 同意，之后再启用也无法恢复健康账号的匿名读数**

- 位置见 `docs/topics/quota-stability/architecture.md:92–98`，关联 `tasks.md:66,83,119–121`。
- 场景。官方 Claude 已选且读取已开，门禁原为 `open_initial`。用户先关闭独立的 StatusLine 接入，保留额度读取。桌面找不到可执行文件，超过 8 MiB 的配置又不能提供可比身份。一次比较派发后退出，重启后的写周期成功隔离 G。此时同意仍关闭，规则 3 不允许保留匿名资格。随后用户重新接入 StatusLine，终端持续供数，期间没有切号、注销、换密钥或关闭额度读取。
- 依据。读取准入与捕获同意可分开设置，见 `cmd/agentdeck/quota_statusline_control.go:288–323,388–432`、`internal/desktop/desktop.go:368–380`。重新接入只恢复路由和设置，`internal/quota/settings.go:176–195,212–225` 没有给 Claude 重开门。第 98 行补戳只覆盖已保留资格但尚无可用戳的代。若按照原封闭路径进入 `blocked/-1`，`internal/quota/identity_reconfirmation.go:60–74,163–202` 要求先确认本代，未确认时在消费帧证据前返回。拿不到同轮身份与成功窗口就没有出路。
- 风险。两次操作只相差启用同意的先后，一组能恢复，另一组在用户已授权且持续供数时仍会长期无窗。这与 `requirements.md:22–25,34` 及两端对未确认新窗的约定冲突。
- 建议修复。把“原来允许被动采集且没有身份阻断”与“此刻用户已同意”分开。可用仅匿名、无有效戳表达前者，未同意时禁止开门和写入。重新同意后在已有受保护周期重验根、代、开关及阻断原因，再取新戳。禁止复用撤销同意前的戳，也不能把真实切号等形成的封闭门禁一并解开。无需新增主动探测。
- 处置为 OPEN。

**QS-R6-F2 · P2 — 墙钟的小幅回拨能让隔离前的文件缓存越过新边界**

- 位置见 `docs/topics/quota-stability/architecture.md:59,71,76,95–100`，关联 `tasks.md:59,63–66,83,120–121`。
- 场景。已有未完成请求，Claude 在隔离前刚更新同号文件缓存，尚未被本地读者接收。系统墙钟向后校正 1 秒。写者在提交隔离及开门戳后、首次读文件前中断，稍后重启读取未变的文件。文件账号、缓存账号和保留的比较基线相同，缓存还在正常读龄内，后继代没有同键窗口。此时只靠文件时间回推的观察时刻会落在隔离之后。
- 可复算的同 boot 时序，单位为毫秒。缓存实际产生于单调时刻 900000、墙钟 W，随后回拨。隔离提交于 900300，开门于 900320。重读时单调钟为 930300，墙钟为 W + 29300。第 71 行得到 `930300 - 29300 = 901000`，比开门还晚 680。W 已非未来，偏移 1000 未超过第 76 行的 2000 容差。无回拨时结果为 900000，回拨 300 时恰与隔离同刻，回拨 2100 时会触发超差拒读。这个问题不影响真正于 stdin 前取到的单调采集戳。
- 依据。文件只给 `fetchedAtMs`，见 `internal/quota/claude_local_commit.go:16–45,95–117`。同一缓存可在下一轮被动重读，见 `internal/quota/refresh_schedule.go:330–345,392–405`。清窗后 `internal/quota/store.go:120–127,152–171` 不再有旧行可参与新旧比较，写入能带上新的代与轮次。只读文件叠加也能直接加入缺失的键，见 `internal/quota/claude_local_projection.go:51–57,73–93`。当前清窗与确认代码分别会删除旧行、清除失效时间，见 `internal/quota/identity_transition.go:198–216`、`identity_reconfirmation.go:98–102`。新设计要求挡住旧缓存，尚未给出在该容差内能证明严格先后的规则。
- 风险。即使请求与事务都正确绑定，旧文件窗仍可能作为后继代的直接证明重新显示或参与开门确认。这里已经证实时间判据能误判，未据此认定发生了真实跨号泄漏。
- 建议修复。把期限换算与隔离准入分开。对只有墙钟的来源，保留跨结清、重新开门及重启仍可核验的隔离下界，扣除允许的时钟不确定量后仍严格晚于边界才可认新。可复用可信时间高水位及已有字段，不能证明时等待新观测。被动写入、用量后重读、只读叠加和正常重确认共用该判定。真实 StatusLine 单调戳继续严格比较，无需增加等待。
- 处置为 OPEN。

#### 🟡 建议改进

无其他独立项。两项均可在现有比较记录之外处理，不必给每种退出原因增加持久状态。

#### 🟢 优点

- 第 86、94–95 行将请求号与实际读事务绑定，只允许安全终态直接结清。已判异和中断留下同一条不可覆盖的记录，受保护写者可以在缺少可比身份时清除旧代。
- 第 98 行的匿名门禁组合能由现行表表达。`internal/store/migrations.go:425–432` 接受 `open/-1`。`cmd/agentdeck/quota_capture.go:69–85,103–145`、`internal/quota/capture_entry.go:13–34` 和 `refresh_stamp_darwin.go:5–14` 提供先取单调时刻、后读输入的同 boot 比较条件。需要按设计扩展现有确认及开门条件，当前代码尚不会自行准入这一组合。
- 开门戳只证明本机采集顺序。载荷只解析额度窗，账号比较是可选的本地文件证据，见 `internal/quota/statusline.go:28–56,139–153`、`claude_local_config.go:139–175`。有基线且可比异号时丢弃。无比较值的新帧无法证明源账号，按 D2 只能未确认展示，不可附上原登录、套餐或宽限。未找到允许已拒绝的 G 窗靠迟到提交重新取得资格的 StatusLine 路径。

#### 📝 总结

- Reviewer / Method / Scope。Codex 独立冷会话，`gpt-6.3-astra`，`xhigh`。只读复核三条规则、六条历史反例、写者与读者交错、两端授权和任务约束。评审对象是未实施的设计。
- Reviewed state 为 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交 `docs/topics/quota-stability/architecture.md` blob `c285c0e7c0a19b86b0c179f54ce3f8ef0b6b9807`，联查任务 blob `be563bd0f7165168f2692e2a499aabb0590814d4`。通过的需求、菜单栏、Widget blob 分别为 `df4bd7aa32d124d4ebce6eaf7bcf31ea5a5216bd`、`63eb58a9ea6c0a8d9a9179a8ed7e81e79dced763`、`e64bdb773b356c5a31d090fe45e80994063b0137`，均未变，未重评。
- 崩溃和交错。提交前崩溃保留 G 与 pending，继续拒读。提交后、结清前重启，先核实同根同 epoch 的受保护后继代，不再升代。开门戳缺失时拒收，符合资格才补戳。两写者受刷新锁、守卫和事务内周期及 G 比较约束，第二个旧绑定不能重复推进。见 `cmd/agentdeck/quota.go:568–594`、`internal/quota/quota_delivery_guard.go:119–146`、`identity_write.go:75,262–279`。守卫镜像可先于提交，不能单凭镜像结清。
- 读侧落后。已固定的 WAL 读者仍可见 G，必须用 pending 和发布前重验拒绝旧结果，下一事务核验后继代。改绑写入或回读失败不能派发比较，损坏或残留继续拒读。真实单调戳同刻、不同 boot 和无戳均拒绝。文件推算时刻的例外见 QS-R6-F2。
- 契约对照。核对版本契约 `docs/topics/v0-11-0-contract/tasks.md:74,78–82` blob `783fd0e48a7a84f0231b0d4aa15d1bdec1c5b305`、T4 `c55b80c3` 的刷新权限与发布、T5 `8297de88` 的 420 pt 及按钮分流。未见差量改变动作权限、50 秒预算、锁归属或 A8 口径。目的组撤回回读后禁止新封装，故障时到点拒绝，先前封装结果的迟返与重绘按交付限制记录。
- Evidence。`git hash-object`、额度与桌面主链 `git diff --quiet HEAD -- …`、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。候选两文件未跟踪，普通 diff 不覆盖其内容。两次 `python3 -B -` 临时实验均退出 0，目录已清理。SQLite WAL 两连接固定旧读后仍见 G，提交后的新读见 G+1，同绑定条件重放更新零行。复用现行表和开门 SQL，按草案模拟隔离，持续同意分支的旧 boot、较早、同刻、较晚结果为拒、拒、拒、收。隔离时不同意、后来启用的封闭分支三次开门均更新零行，正常确认对照更新一行。另以合成文件复算 QS-R6-F2。实验只验证 SQL 条件与时间推导。未跑产品套件或原生验收，未接触真实账号、安装、App Group，未操作 Beads 或 CEv1。

#### 上轮发现处置

- QS-R5-F1 CLOSED（原持续同意场景）。`AgentDeckApp.swift:541–550` 和 `EmbeddedHelperRunner.swift:2981–2989,3439–3462` 证实写后读期间可被退出取消。`internal/quota/claude_exec.go:14–23,43–57` 与 `claude_local_config.go:89–106,145–151` 允许终端可执行、桌面不可执行且无文件比较值。新模型让已开放且持续获准的用户先隔离，再凭严格较晚的新帧恢复未确认数。重新同意的不同场景见 QS-R6-F1。
- QS-R5-F2 CLOSED（配套任务）。任务 5 检查实际请求，任务 12 指定真实解析、服务、调度、守卫和数据库回读。
- QS-R3-F1 仍 CLOSED。首次或升级初始化 settled。本轮可信不可判定可直接结清。已见异号后崩溃留下 pending，重启失读或又见 A 不会清除该代拒绝。重读旧文件的时间边界另见 QS-R6-F2。
- QS-R3-F2 仍 CLOSED。纯续证原子替换且不抢授权独占锁，打开同一描述符校验，两个 provider 均能使用仍有效的完整旧版或新版。
- QS-R3-F3 仍 CLOSED。任务 6 先交接口，5 将完整刷新和独立同值分支接入真实发布器，失序拒收与原发布失败重试分开。
- QS-R4-F1 仍 CLOSED。未派发且入口已关闭才原代结清。已派发失联先撤旧，受保护隔离不等身份成功，健康同号的独立新窗能在后继代恢复。
- QS-R4-F2 仍 CLOSED。首次 SQL 读固定版本，见 `internal/quota/identity_snapshot.go:27–55`。固定前被推进则仅返回未比较，持久改绑才准读文件。固定后推进不能改变本次比较代。改绑后判异再崩溃仍保护 G+1。

## Round 7 — 2026-12-20

### 📋 文档评审

📊 综合评分：8.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0–P2。

#### 🟡 建议改进

**QS-R7-F1 · P3：待登记基线（0）对只读读者的语义没有写明，照字面实现会让隔离前的缓存从只读路径越界**

- 位置：`docs/topics/quota-stability/architecture.md:113,115,117`。第 113 行规定隔离时同一事务把基线置 0，表示待登记，并由受保护写者第一次安全重读时只登记、不发布。第 115 行要求读者“只有观察到与固定基线不同的额度缓存标识”才准入。全文没有说明基线为 0 时只读叠加、公开 CLI 和菜单栏文件预览应当怎样处理。任务 12 规定只读 helper 不写入，所以这些读者永远不能登记基线。
- 可达序列。单位为毫秒，均在同一 boot。
  1. 旧缓存版本 V1 的 `fetchedAtMs` 是正值，在隔离前写入 `.claude.json`。文件账号、缓存账号和已提交基线都是 A。
  2. App 在受保护周期中提交隔离，库代从 G 推进到 G+1，缓存基线置 0。周期在首次重读文件前中断，例如正常退出取消了写任务。代码依据见 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2981-2989`。
  3. 重启后，30 秒额度检查先走内部只读 `desktop quota-snapshot`，下一次写周期还没有运行。也可以是用户运行公开 `agentdeck quota`。
  4. 只读读者在已固定的事务里读到 G+1、基线 0，再安全读取文件得到 V1。
- 预期结果：V1 出现在隔离之后、首次采样之前，按第 113 行“同样作为基线挡住”处理。G+1 没有文件窗，Widget 显示撤回或等待。
- 照字面实现的结果：`V1 != 0` 成立，于是 V1 被当作本代新版本，以 `direct` 窗出现在菜单栏、helper 快照和 CLI 叠加里。这就是 QS-R6-F2 要挡住的“隔离前缓存越过边界”，只是不再依赖墙钟。账号仍要三方匹配，所以没有跨号泄漏。当前读投影直接把缺失键合入文件窗，见 `internal/quota/claude_local_projection.go:51-57,73-93`。
- 建议修复：在第 113 或 115 行明确三种状态。NULL 表示该代未经历隔离，按原规则准入。0 表示待登记，任何读者都不准入文件版本，包括只读叠加、公开 CLI 和菜单栏预览，且只读路径永不登记。正值是固定基线，只有不同的观察值才准入。另外写明登记只能由持刷新锁的受保护写者完成，并在同一事务内重验当前代和“基线仍为 0”，避免覆盖已登记的值。

**非阻断说明（不编号，建议记为已知限制）**

- 版本只比较是否相等，因此一个较旧、且与基线不同的版本重新出现时会被接纳。可能的来源有两个：另一个 Claude 进程把内存里的旧配置整份写回，或者文件从备份恢复。本仓库无法证实 Claude 是否会这样写回 `cachedUsageUtilization`。即使发生，也仍须满足缓存 `accountUuid`、`oauthAccount` 与已提交基线三方一致，见 `internal/quota/claude_local_config.go:239-241`。读龄按原 `fetchedAtMs` 计算并受 D1 限制，显示的是同一账号的真实旧值，不是错号数据。这属于罕见的多条件叠加，建议列为已知限制。如果要关闭它，可以同时拒绝数值小于基线的版本。墙钟回拨只会让恢复等更久，仍是失败即关闭，但这与第 115 行“不用数值大小”的取舍相反，由作者决定。
- 第 111 行要求同意切换与清戳在同一事务提交，补戳前要重验。这依赖两条路径已经在 `quota-refresh.lock` 下串行：`cmd/agentdeck/quota_statusline_control.go:71` 与 `cmd/agentdeck/quota.go:577`。现有补戳在写事务外先取得 `refreshBootStamp()`，见 `internal/quota/refresh_schedule.go:318-327`。因为持锁，同意切换无法插到中间，所以不构成缺陷。建议在第 111 行注明依赖这把锁串行，避免以后把补戳移出锁外。

#### 🟢 优点

- QS-R6-F2 的修法把“期限计算”和“版本准入”彻底分开。第 71、83、85 行把墙钟限定在读龄、重置和节拍，第 113、115 行的准入只比较原始 `fetchedAtMs`，基线随库跨重启保留。这样回拨、前跳、重启、同值重写都不会把旧标识变成新版本。
- QS-R6-F1 的修法把“原门禁曾合法开放”（`open/-1`）和“此刻已同意”分开记录。同意切换只清戳、不写戳，补戳只能由持锁的受保护周期在重验后完成，真实 `blocked` 不受设置操作影响。现有开门写入位于身份与用量早退之前（`internal/quota/refresh_schedule.go:316-329`），只需新增 `open/-1` 分支，设计可以实施。

#### 📝 总结

- 评审方法：Claude Code harness，模型 Opus 5.5（`claude-opus-5-5`），全新冷会话，独立 Worker，未派生子代理，作者 harness 不同。只读推演两种持久状态（`settled`／`pending`）与三条规则，并对照现行 Go 源码核对门禁、同意保存、刷新锁、缓存解析和投影路径。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，分支 `t3/quota-stability-design`。未提交的 `docs/topics/quota-stability/architecture.md` blob 为 `033fbd6a93eedfcdce821eca1d4a28287e015d4b`，联查 `tasks.md` blob `420741c23626e7413010b78ca6fcacb0105f50c1`，两者都与派单一致。已通过文档与派单相符，未重评：`requirements.md` `df4bd7aa32d124d4ebce6eaf7bcf31ea5a5216bd`、`ux/menubar.md` `63eb58a9ea6c0a8d9a9179a8ed7e81e79dced763`、`ux/widget.md` `e64bdb773b356c5a31d090fe45e80994063b0137`、`ux/prototype/manifest.json` `da147b411021a9a826b28fe71d4ae9e0a0e94b84`。版本契约 `docs/topics/v0-11-0-contract/tasks.md` 的 blob 为 `783fd0e48a7a84f0231b0d4aa15d1bdec1c5b305`，与上轮相同。T4 设计停在 `c55b80c3`、T5 设计停在 `8297de88`，两个工作树都干净，与上轮一致。
- 命令与退出码：`git hash-object`（6 份文档）、`git diff --quiet HEAD -- internal/quota internal/desktop cmd/agentdeck apps/macos`、`git diff --check`、`python3 scripts/check-docs.py`，全部退出 0。专题目录未跟踪，所以普通 diff 不覆盖其新增内容。
- 未覆盖：没有运行产品测试、原生验收或临时实验，没有接触真实账号、`~/.agentdeck`、安装或 App Group，没有操作 Beads 或 CEv1。

#### 上轮发现处置

- **QS-R6-F1：CLOSED。** 第 111 行规定，隔离不因同意暂关而抹掉 `open/-1` 资格，新代起初没有开门戳；同意切换与清戳同事务提交，开或关都不写戳；只有持锁的受保护周期在同意开启后重验根、代、开关、路线和身份阻断，才写新戳；捕获写事务重验同意，只接受同 boot 且严格晚于新戳的采集。逐序推演结果如下。
  - 隔离前关闭同意、隔离后恢复：新代是 `open/-1`，没有戳。恢复同意时只清戳。下一次周期写入 S′，S′ 之后的帧可见，关闭期间的帧 mono 小于 S′，被拒绝。
  - 隔离后关闭同意：清除 S，写入被同意检查拒绝。再开启时再次清戳，下一周期写入 S″，旧戳 S 之后、关闭之前采到的帧，以及关闭期间的帧，都小于 S″。
  - 反复切换：每次切换都清戳，帧要么在写入时被同意检查拒绝，要么因为没有戳被拒绝，要么小于最新戳被拒绝。
  - 切换与隔离或补戳并发：控制入口（`quota_statusline_control.go:71`）和写周期（`quota.go:577`）共用刷新锁，SQLite 事务也串行，不存在“戳在切换前取得、切换后才提交”的交错。
  - 真实 `blocked` 不受设置操作影响。若把暂关写成 `blocked/-1`，任务 12 已要求对应断言失败。
- **QS-R6-F2：CLOSED。** 第 113、115 行使用代内缓存基线，只比较 `fetchedAtMs` 原值是否相等，不做墙钟换算，基线跨重启、结清和开门保留。逐例推演结果如下。
  - 评审时序（mono 900000、900300、900320，回拨 1 秒）：同一标识与基线相等，被拒绝，不再计算 901000。
  - 前跳：相等判断不受影响。
  - 系统重启后 mono 归零：基线在库里，不比较 mono。
  - 同值重写，例如 Claude 改写其他字段：标识相同，被拒绝。
  - 文件缺失后重建：缺失期间不算变化，重建成原版本时被拒绝，重建成真实新版本时按原规则准入。
  - 隔离后、首次登记前 Claude 产生了新版本：该版本被登记为基线并挡住，属于失败即关闭，只是推迟恢复。
  - 连续两次隔离：第二代重新登记当时的文件版本。
  - 已接收版本的重复读取沿用原观测标识与截止，不会续期。

  残余的待登记语义精度问题另记为本轮 QS-R7-F1（P3）。它不依赖墙钟，不影响 F2 判据本身是否成立。

#### 历史反例回放

- **QS-R3-F1 仍 CLOSED。** 第 107 行规定首次或升级安装原子写入 `settled`。崩溃残留、已判异或回复中断都保留同一个 `pending`，不可覆盖。完整可信的同号或不可判定回复才能结清。已初始化后记录缺失或不可信时拒读。
- **QS-R3-F2 仍 CLOSED。** 第 130–131 行：纯续证只原子替换收据，不取授权独占锁，在同一描述符上校验并读完。授权变化仍在锁内排序。
- **QS-R3-F3 仍 CLOSED。** 第 130 行把 `publishStandaloneQuota` 同值健康分支和完整刷新都接入真实续证接口，既有失败重试继续走快照发布。
- **QS-R4-F1 仍 CLOSED。** 第 107–108 行：未派发且入口已关闭时在原代结清；已派发后失联则保留 `pending`，由受保护写者隔离，不要求可比身份。同号用户在后继代凭新观察恢复。
- **QS-R4-F2 仍 CLOSED。** 第 95–97 行：`pending(G+1)` 落盘后才能在 G+1 上比较。事务元组有分歧时返回终态「未比较」，零文件读取。
- **QS-R5-F1 仍 CLOSED。** 第 111 行：StatusLine-only、无可比身份的用户隔离后得到 `open/-1`，补戳后凭严格更晚的帧以未确认状态恢复，不带旧登录、套餐或宽限。第 113 行规定基线待登记不阻止这条恢复。
- 状态机自洽性。持久状态只有 `settled` 和 `pending` 两种。规则 1 管单次请求，规则 2 管单调隔离边界，规则 3 统一检查准入。`pending` 只有三个出口：安全终态、同根同 epoch 已隔离的更高代、跨 epoch 证明或重绑。读取关闭期间 `pending` 留存不会造成可见缺陷，恢复读取后下一个写周期即可隔离，没有找到不可达或死锁状态。A8 口径与契约第 74 行一致：通道可用时十分钟内回读撤回，撤回后不新封装旧值，双写失败时到点停止。迟返与重绘记为发布限制。

## Round 8 — 2026-12-20

### 📋 文档评审

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

无。

#### 🟡 建议改进

无未关闭发现。采样写普通缓存的测试覆盖另见任务分解记录 QS-R8-F1。第 115–119 行已对所有入口规定准入条件。

#### 🟢 优点

文件版本准入、账号比对和观察期限各有独立判据。零值只表示待登记，跨重启仍然有效。读者无须升级为写者，文件缺失也不妨碍合格匿名帧恢复。

#### 📝 总结

- 评审方法采用 Codex harness，`gpt-6.3-astra`、`high`，独立冷上下文 Worker。只读对照历史记录、候选契约与本树 Go 源码，按事务与发布先后推演。该工作树无 CodeGraph 索引，采用定向源码检查。
- Reviewed state 为分支 `t3/quota-stability-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。未提交的 `architecture.md` 为 `1704819576cb0ee59aad6de570966a7e9e5b4fef`，`tasks.md` 为 `42a5939ad3ccf5dde1b8f655014d4b5d6e36cd03`。
- 已通过的 `requirements.md` 为 `df4bd7aa32d124d4ebce6eaf7bcf31ea5a5216bd`，`ux/menubar.md` 为 `63eb58a9ea6c0a8d9a9179a8ed7e81e79dced763`，`ux/widget.md` 为 `e64bdb773b356c5a31d090fe45e80994063b0137`，`ux/prototype/manifest.json` 为 `da147b411021a9a826b28fe71d4ae9e0a0e94b84`。六项 `git hash-object` 均与委派一致，四项依赖沿用原评审。
- 版本契约 `docs/topics/v0-11-0-contract/tasks.md` 为 `783fd0e48a7a84f0231b0d4aa15d1bdec1c5b305`。T4 设计在 `c55b80c3`，T5 在 `8297de88`，两处专题文档均无工作区改动。
- `git diff --quiet HEAD -- internal/quota internal/usagehook internal/store internal/desktop cmd/agentdeck apps/macos` 和 `python3 scripts/check-docs.py` 均退出 0。文档检查禁用 Python 字节码写入，专题尚未跟踪，结构检查不能证明语义或门禁。未运行产品测试、原生验收、实际客户端或采样命令，未接触真实账号、安装或 App Group，未操作 Beads 或 CEv1。

#### 上轮发现处置

- **QS-R7-F1 已关闭（CLOSED）。** `architecture.md:115–123` 规定 NULL 沿用原规则，0 拒绝所有文件窗，正值才比较。现行 `internal/quota/claude_local_commit.go:18–25` 排除非正时间，0 与合法版本不冲突。第 93、95 行的账号分类仍可用于否决旧代，不能授权待登记文件窗。
  1. 同号 V1 留在文件中，隔离提交 G+1 并置 0 后退出。重启后无论内部快照、公开 CLI 还是菜单栏预览先读，都没有 V1，且不改代或基线。持刷新锁的写者首次安全取得完整可比样本，在登记事务内重验根、epoch、G+1 和 0，只登记 V1。随后同值继续拒绝，合格异值才恢复。若首次有效样本已换成 V2，登记并挡住的是 V2。
  2. 读事务固定在登记提交前，即使读文件时已提交，仍按 0 拒绝。提交后固定的读事务按正值与实际重读版本比较。写者重验失败不得覆盖已登记值。不存在只读请求等待写者登记或在读事务中抢刷新锁的要求。
  3. 两次独立隔离先后推进到 G+1、G+2。无论前者已登记或仍为 0，后者都重新置 0。前代读结果失去绑定，旧登记请求也过不了代次重验。重放同一隔离请求只核验已隔离后继代，不重复升代。新代可以独立完成登记和补戳。
- **旧版本重现说明已落实。** 第 121 行写明备份恢复或另一进程回写的前提，后者未证实。异于固定基线的旧标识仍受三方账号证明、来源和原读龄限制。核对 `internal/quota/claude_local_config.go:239–241` 和 `identity_reconfirmation.go:78–96`，前者校验缓存与文件账号，后者校验库内订阅基线。此限制不授予跨号资格。
- **刷新锁说明已落实。** 第 113 行对应 `cmd/agentdeck/quota_statusline_control.go:57–78,388–432`、`cmd/agentdeck/quota.go:568–594` 和 `internal/store/store.go:1194–1205`。两种取锁函数指向同根同名文件，刷新路径延迟释放并将锁传入周期。现行 `internal/quota/refresh_schedule.go:315–329` 先取戳后调用提交，位置早于身份和额度早退。新增匿名补戳与同意清戳属于待实施规则，持锁覆盖重验至提交即可排除切换插入。
- 任务 2 与 12 已区分事务及调度断言。T4 任务 6 在公共规则和 T5 接口确认后保留共享写锁，再串行交给 T7 任务 12，符合已交付的按端准入分工。

#### 历史反例回放

- **QS-R3-F1、F2、F3 仍 CLOSED。** 第 95、107 行区分首次安装、可信终态与失联残留，缺记录不会重置为健康。第 136–143 行规定纯续证不取授权独占锁、同描述符读取，完整刷新和独立同值分支接真实发布器，失序不续，失败仍重试。
- **QS-R4-F1、F2 仍 CLOSED。** 可证未派发且入口已封闭时可就地结清。派发失联则保留绑定并隔离。独立写者抢先到 G+1 时，G 请求只返回「未比较」，零文件读取。持久改绑后崩溃仍挡住 G+1。读事务先固定时只比较原绑定代。
- **QS-R5-F1 仍 CLOSED。** 第 108–117 行分离隔离、补戳和文件恢复。原门禁合法、无可比身份的持续供数用户凭同 boot 严格晚于新戳的帧恢复未确认值，不继承登录、套餐或宽限。
- **QS-R6-F1、F2 仍 CLOSED。** 同意在隔离前后关闭再开均清戳，保留匿名资格，真实阻断不解除。补戳前、同刻和旧 boot 的帧都被拒绝。旧缓存 mono 900000、隔离 900300、开门 900320 时，回拨一秒反推的 901000 不参与版本比较。前跳、换 boot 和同值重写同样不能越界。
- R1、R2 已关闭的分窗证据、局部恢复、无键撤回、专用传输、健康续证及按端调用权限仍与 D1–D3、两端 UX 和 T4/T5 一致。第 143–154 行符合契约 A8，可写时确认失效后十分钟内提交并回读，之后不新封装旧值，双写失败最迟到降级截止停止授权。此前已封装结果迟返和系统重绘列发布限制。未发现本轮引入不可达恢复状态或循环等待。

## Round 9 — 2026-12-26

### 📋 任务 8 配套文档评审

📊 综合评分 8.5/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

OpenCode Sol 独立核对任务 8 的文档变更、用户决定、代码复评和共享协议。HEAD `3e00fe059458a6cf192a50010ad8df559b082a75`，文档 blob `f36f0c39ca4919cdc1d96c5a8e2d47a764a3cc76`。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

- **QS-WP-D1-F3（P3，OPEN）** 第 152 行笼统允许收据写失败后沿用。拒绝收据写失败时，已生效的待写拒绝仍应过滤该端。须与普通允许写失败分开。
- **QS-WP-D1-F5（P3，OPEN）** 首次发布说明（需求第 60 行，架构第 185 行，Widget 第 39 行）会使验收要求所有失败提示消失。首发只结束旧提示，新稿自身仍可能带有失败状态，须与无窗更新成功区分。

#### 🟢 优点

保留任务 6 的授权与撤回序号、独立故障槽。核实了争用修订绑定及当前与历史身份套餐的区别。

#### 📝 总结

文档结构、专题检查、任务 8 评审记录校验、差异和空白检查均退出 0。上述语义或记录问题须修订后复核。代码第五轮 PASS 和两处用户关闭的回拨限制保持有效。

## Round 10 — 2026-12-26

### 📋 任务 8 配套文档复评

📊 综合评分 9/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

Codex Sol max 独立只读复评。HEAD `3e00fe059458a6cf192a50010ad8df559b082a75`，文档 blob `bee3b5bdc21ef25c2c2438dd361955b24e78cec9`。核对发布失败、已拒绝端与共享收据判据。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

**QS-WP-D2A-F1（P3，OPEN）** 第 152 行把共享收据存在但不可读也列入保留健康端的条件，与后文过滤三端冲突。仅单端待写拒绝生效时可保留其他健康端，共享收据不可读须在 App 冷读和两个 Widget 入口过滤三端。

#### 🟢 优点

QS-WP-D1-F3 CLOSED。允许写失败与待写拒绝已有区分。QS-WP-D1-F5 CLOSED。新授权稿接管提示，首发本身不能证明在线更新成功。

#### 📝 总结

原反例已关闭，须修正本轮新发现。文档结构与专题检查通过。此处不判定系统交付或重绘。

## Round 11 — 2026-12-26

### 📋 任务 8 配套文档复评

📊 综合评分 10/10

✅ Verdict: PASS
Completion gate: VERIFIED

Codex Sol max 独立只读复评。HEAD `3e00fe059458a6cf192a50010ad8df559b082a75`，文档 blob `f4693317918cfdf515c897f791ee0c5fe33bc59a`。核对第 152 行。架构文件起止一致，其他评审记录同期有变化，本轮检查只绑定该架构文件。

CEv1 文档摘要 `a0593ec61dce12360bbb6bc39a1971771525077588786dc768db95ce04d35ace`，独立评审与结构检查均通过。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

QS-WP-D2A-F1 CLOSED。共享收据未损坏、只有单端待写拒绝时，App 冷读与 Widget 的 snapshot、timeline 过滤该端，保留健康端。共享收据存在但不可读时，三个入口均过滤三端。

#### 📝 总结

本次修订范围内无未决发现。文档结构与专题检查通过。此处不判定系统交付或重绘。
