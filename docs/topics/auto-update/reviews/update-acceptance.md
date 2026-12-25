---
status: active
topic: auto-update
subject: update-acceptance
---

# 任务 8 `update-acceptance` 评审

Beads `ad-auto-update-update-acceptance`。任务 8 交付只在 GitHub macOS runner 上执行的真实替换验收：工作流、验收脚本、静态检查、UI 测试目标、Widget 旧快照测试与验收记录模板。

## Round 1 — 2026-12-23

### 评审信息

- 结论：FAIL，综合评分 5.5/10。一项 P1、七项 P2、一项 P3。
- 评审者：独立冷评审，只读；Codex `gpt-6.2-sol` high。实现者为 Claude `claude-opus-5-6` high。
- 候选：`t3/auto-update-design`，HEAD `37ede1453f6828620c58cffa63b260b8877e40c9`，12 个未提交文件，+3166。指纹开始与结束均为 `ef9a825fa7d0d2d7aab3121848e92fb280f2f8a9`。
- 方法：读工作流与脚本；隔离替身复现判定路径；15 项独立工作流变异；从 `v0.10.0` 重建 Widget 旧夹具并比对。
- 未覆盖：未触发 GitHub 工作流，未核验 environment 与工作流在 main 上的线上状态，未执行签名、真实替换与 A7 联合验收。Widget 实际画面、系统授权框的输入与取消、整机断网、命中路径缺失窗口按任务既定范围不实测。

### 发现

- `AU-T8-R1-F1` · P1 · 抓包读取失败被判为零出站。`scripts/sparkle_update_acceptance.py` 的抓包读取丢弃读取命令的退出码，解码为空即返回空列表，场景收尾把它记为非回环目标 0。替身让读取命令失败后场景仍通过。单跑非 `privacy` 场景时也没有 App 进程的正向归因对照。要求：采集、读取与归因失败都阻止通过，每次独立运行取得适用的正向对照。
- `AU-T8-R1-F2` · P2 · 授权规则恢复没有中断兜底。原规则只在进程内存里，收到终止信号后直接退出，不恢复也不回读；放行失败且恢复也失败时恢复错误被压掉。取消或超时落在放行窗口内即触发。要求：为已改写的规则保留可供兜底清理读取的原定义，逐项恢复并回读，同时报告原始错误与恢复错误。
- `AU-T8-R1-F3` · P2 · `privacy` 的静默窗口与前台判据偏弱。负向窗口从发起启动前计时，被启动与界面等待侵占；两次手动检查后只确认 5 秒；询问框只检查点击后的可点击状态。要求：从已观察到的启动或操作完成点对齐窗口，覆盖手动检查后到退出前的请求，验证询问框确有前台状态变化。
- `AU-T8-R1-F4` · P2 · `flow` 可用旧注册、旧日志或缺失截图通过。注册检查只比较扩展路径，原地替换前后路径相同；刷新日志从开始安装查起，不能绑定到新版启动；截图导出的退出码被忽略。要求：核对新版扩展的注册身份，把刷新证据绑定到新版进程与启动后的时间，规定附件导出失败或缺失时判未通过。
- `AU-T8-R1-F5` · P2 · `reject` 与 `failure` 未证明预期的拒绝或失败原因。`reject` 只要求通用错误、收到下载请求与旧包未变，下载或解包失败也满足；`failure` 未记录这一轮到达实际替换并因注入而失败。要求：分别取得下载完成、对应校验阶段拒绝、受控标志阻止实际替换的证据，保留旧包签名与重试检查。
- `AU-T8-R1-F6` · P2 · `schema` 能用空状态证明数据已恢复。场景只迁移空库就备份，恢复后比较的列表始终含内建项。要求：备份前写入至少一项可恢复的合成记录并在恢复后核对，按 JSON 错误字段断言 `schema_ahead`。
- `AU-T8-R1-F7` · P2 · 装配后的 `a7` 可能在未观察到交接时报告成功。首次采样在重启调用返回之后；未观察到替换时点可被写成零秒；宿主数量与子进程样本不能证明排空或单一写入所有者。此项在联合前提成立后才触发，当前按约定记未执行。要求：先启动观测再触发重启，取得排空、退出、替换与写入所有权的可归因证据，按交接窗口判断 CLI 结果。
- `AU-T8-R1-F8` · P2 · 静态检查放过无效的关键步骤。触发器、权限与作业结构用 YAML 解析，shell 步骤却按去注释后的字符串判断。断言不可达、身份步骤提前成功退出、清理允许失败、场景无条件运行等变异通过。要求：结构化校验关键步骤的条件、失败传播、检出参数与并发组，并用替身检查关键 shell 步骤的失败路径。
- `AU-T8-R1-F9` · P3 · 身份作业的 Git 断言接受带注释标签对象。传入标签对象的完整哈希时可达性断言通过；持证作业仍会在读取证书前因检出 SHA 不等而拦下。要求：身份作业直接要求输入对象类型为 `commit`。

### 逐项结论

| 项目 | 结论 |
| --- | --- |
| 工作流安全 | 只有 `workflow_dispatch`，三个作业仅 `contents: read`；演练与身份作业不声明 environment、不引用证书；持证作业在检出与 HEAD 断言之后才首次引用证书；输入经环境变量进入 shell；`.p12` 与钥匙串有失败路径清理；上传限于证据目录。同组尚在等待的运行可能被后续派发替换，未实测 |
| 场景判定 | 七个场景均有入口；正常替换与授权成功路径判据有效；阻断项见 F1–F7 |
| 静态检查 | 见 F8。15 项独立变异中 3 项被拒绝、12 项被接受，其中 2 项为对照 |
| Widget 旧快照 | 通过。夹具可从 `v0.10.0` 源与合成输入重建，摘要一致；`WidgetTimelineTests` 35 项通过 |
| 首跑前可见缺陷 | F1、F2、F4 所述；菜单栏右键与元素查询、未公证候选启动、抓包格式与归因、刷新日志可见性、规则改写与系统域提交、证书导入签名、120 分钟时限仍需首跑确认 |
| 未接入通用 CI | 不构成缺口，任务节只要求本机静态检查与独立工作流 |

### 主控处置

九项全部修。F7 的场景当前不可执行，仍在本任务内修正脚本判据，避免联合前提成立后带着已知误判首跑。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-23

### 评审信息

- 结论：FAIL，综合评分 7.2/10。Round 1 九项中五项关闭、四项部分关闭；新增一项 P1、四项 P2。
- 评审者：独立冷复评，新会话，只读；Codex `gpt-6.3-astra` high。实现与修复者为 Claude `claude-opus-5-6` high。
- 候选：`t3/auto-update-design`，HEAD `37ede1453f6828620c58cffa63b260b8877e40c9`，14 个未提交文件，+4767。指纹开始与结束均为 `c3fbebaecc2acec1dccd7bce544b08d196e3383d`。
- 方法：核对 Round 1 九项、任务契约、常驻服务专题已评审的架构、GitHub Actions 官方文档与 Sparkle 2.11.0 源码；隔离替身、信号注入、24 项独立工作流变异与 17 项独立判据变异。
- 未覆盖：未触发 GitHub 工作流，未执行真实替换、证书导入、授权数据库变更与 A7 联合验收。Widget 旧快照部分沿用 Round 1 对未变化内容的通过结论。四处既定不实测项不变。

### Round 1 发现的关闭判断

| 发现 | 判断 | 依据 |
| --- | --- | --- |
| `AU-T8-R1-F1` | 部分关闭 | 读取失败、丢包与普通无归属 SYN 已拦截；正向对照与部分新连接归因仍可漏判，见 R2-F1、F2 |
| `AU-T8-R1-F2` | 关闭 | 原定义以受限权限落在证据目录之外；两次写之间、放行中、恢复途中收到终止信号均恢复并回读；两个作业的兜底步骤在替身子进程被强制结束后凭记录恢复；两条错误同时报告 |
| `AU-T8-R1-F3` | 关闭 | 慢启动、手动检查后的迟到请求、退出时新增请求与前台变化对照均有有效拒绝路径 |
| `AU-T8-R1-F4` | 部分关闭 | 重启后的注册身份、扩展代码摘要、刷新进程与时间、规定附件均有检查；首次重启前仍接受旧登记，见 R2-F3 |
| `AU-T8-R1-F5` | 关闭 | 下载完成、对应签名拒绝、受控替换失败与恢复均有判据；关键日志文字与 Sparkle 2.11.0 源码一致 |
| `AU-T8-R1-F6` | 关闭 | 完整合成记录参与比较；空恢复、单字段改变与错误的 JSON 错误码均被拒绝 |
| `AU-T8-R1-F7` | 部分关闭 | 先观测后触发、交接窗口外的 CLI 例外拒绝已生效；子进程身份与严格排空顺序未证实，见 R2-F4 |
| `AU-T8-R1-F8` | 部分关闭 | 步骤结构化校验与按工作流原文的替身执行已落地；变量绑定、证书引用与上传动作仍可失效而不被发现，见 R2-F5 |
| `AU-T8-R1-F9` | 关闭 | 身份作业直接要求对象类型为 `commit` |

### 新发现

- `AU-T8-R2-F1` · P1 · 新连接识别只接受精确的 `Flags [S]`。在正常 `flow` 替身中加入无归属的 `Flags [SEW]` 非回环连接，或缺失方向的 AgentDeck 非回环包，场景仍通过；端口 67、547 的豁免未核对协议。带 ECN 协商的 SYN 是真实网络行为。要求：解析 TCP 标志集合，区分入站、出站与未知方向，无法排除属于被测进程的新连接阻止通过，收窄 DHCP 豁免。
- `AU-T8-R2-F2` · P2 · 正向对照可由空请求或错误归因满足。两个对照 `curl` 的退出码未检查，回环请求为空、仅有一条外部 DNS 包时对照仍成立；回环包保留客户端端口而归给不同 PID 的同名进程时场景仍通过。要求：对照命令成功、回环请求实际完成、最终抓包中有相符记录；外部对照验证真实目标连接；归因绑定方向、端点、时间与进程身份。
- `AU-T8-R2-F3` · P2 · 退出安装后、首次重启前只要求注册存在。该时点登记旧版本而磁盘扩展与重启后登记均为新版时仍通过。
- `AU-T8-R2-F4` · P2 · A7 在未观察到「子进程已退出而旧宿主仍在」时仍记提前退出 0 秒并通过；宿主的全部后代都被当作只读服务，打开锁文件被当作持锁证据。常驻服务专题的只读子进程按需启动、按需重建。要求：先建立并识别目标服务，取得可归因的排空先后与所有权证据，未观察到时不得通过。
- `AU-T8-R2-F5` · P2 · 工作流检查器放过：上传动作换成空操作、关键步骤 ID 改坏、分支输出误接、环境变量表达式改成裸字符串、导入步骤之外以大小写变体或动态索引引用证书。要求：验证关键表达式类型、ID 与输出连接、证书引用位置、上传动作数量与参数，并增加回归变异。

### 其他核对

- GitHub 官方文档确认 `concurrency` 的 `queue: max` 合法：同组最多 100 项等待，队满时取消新增运行，不得与取消进行中运行同用。当前配置下等待批准的验收不会被同组后续派发顶掉。
- 持证作业与身份、演练作业保持分离；证书在候选检出与 HEAD 断言之后注入；上传限于证据目录，授权规则原定义在其外。兜底恢复未新增正常持证路径。评审建议把证书清理排在兜底恢复之前，缩短失败路径上的暴露时间。
- 未发现读代码即可断定在干净 runner 上必然失败的错误。抓包输出与归因、界面元素、未公证候选启动、授权规则改写与系统域提交、Widget 登记时点与刷新日志可见性、120 分钟时限仍待首跑确认。

### 验证与变异

本机静态检查通过，含 35 项判据测试、仓库内 50 项工作流变异（48 拒绝、2 对照接受）与 UI 测试编译；本机验收入口按合同以 3 退出；空白、diff、隐私与文档结构检查通过。独立工作流变异 24 项：12 拒绝、12 存活，存活中含无害改动。独立判据变异 17 项：14 被阻止、3 存活，存活的是场景级无归属连接拒绝、前置回环对照归因、扩展完整身份相等。

### 主控处置

- F1、F2、F5 全修；采纳把证书清理排在兜底恢复之前的建议；把评审证明有效的「仅代码摘要不同」探针收进仓库测试。
- F3 不改判据：任务节与 N2 要求的是该时点「扩展已注册」，没有要求登记版本已是新版；系统是否在首次启动前刷新登记要等首跑才知道，现在强制会在系统行为正常时误判失败。保留现有做法——该时点记录登记版本、核对磁盘扩展的代码摘要为新版，重启后要求登记为新版——并在验收记录模板里把该时点的登记版本列为观察值。首跑若显示系统在重启前已刷新，再收紧。
- F4 分两部分：与机制无关的部分现在修，即同一次采样里宿主与子进程同时消失视为未观察到顺序、判未通过，不得写成 0 秒；目标只读服务的识别、主动触发其启动与持锁证据依赖常驻服务专题的实际实现，留到该专题实现落地、A7 可执行时完成，载体为该专题任务的 Beads 评论。A7 在此之前保持「未执行」，不计入通过。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 3 — 2026-12-23

- Reviewer: Codex gpt-6.2-sol, high effort, fresh cold session (request `v0110-t6-task8-rereview-r3-01`). Author: Claude claude-opus-5-6.
- Candidate: HEAD `37ede1453f6828620c58cffa63b260b8877e40c9`, fingerprint `e1526f62a54f8220807b0338da87be5a1373af49` (15 files, +5387), unchanged from start to end. Reviewer mutations ran in a temporary copy.
- Score: 8.0/10.

### Round 2 findings

| Finding | Status |
| --- | --- |
| AU-T8-R2-F1 | Partly closed. SYN without ACK, unknown direction, ordinary unattributed new flows and the DHCP exemption are checked. Proxy DNS attribution remains, see R3-F1. |
| AU-T8-R2-F2 | Partly closed. Both control requests check their exit code and are matched by direction, PID and time window. Remaining gaps in R3-F3. |
| AU-T8-R2-F3 | Matches the controller disposition: the pre-relaunch registered version is an observation only. |
| AU-T8-R2-F4 | Matches the controller disposition: A7 is reported as not executed while `A7_UNFINISHED` is non-empty; selecting only A7 exits 1. |
| AU-T8-R2-F5 | Partly closed. The reported ID, output, literal, action and secret-scope mutations are rejected. Four further configuration mutations pass, see R3-F2. |

### New findings

| ID | Level | Finding |
| --- | --- | --- |
| AU-T8-R3-F1 | P1 | A packet carrying only a proxy process name (`mDNSResponder`) and no effective process is treated as attributed, so a proxied DNS query counts as zero outbound. In the `flow` scenario stand-in, the same DNS record fails with no process field, passes with only the proxy process, and fails again with the App as effective process. |
| AU-T8-R3-F2 | P2 | The workflow checker accepts a duplicated step ID, a run title that always shows the workflow commit, an artifact name containing a slash, and a misspelled scenario option. |
| AU-T8-R3-F3 | unrated | Control matching gaps: the loopback control accepts a destination that differs from the feed listener, the external control does not require a TCP SYN or the local address, the unattributed-flow merge key omits the protocol, and removing the server-port comparison is not detected by a test. |

### Verification by the reviewer

- `scripts/check-sparkle-update-acceptance.sh`: local entry refuses with exit 3, 39 criteria tests pass, UI test target compiles unsigned.
- Workflow mutations: 65 rejected, 7 controls accepted. Criteria mutations: 78 of 78 detected.
- `make check-whitespace`, `git diff --check`, `scripts/check-privacy.sh`: exit 0.
- Ten independent mutations: five workflow (four survived, see R3-F2), five criteria (one survived, see R3-F3).
- Not run: any GitHub workflow, real replacement, certificate import, the Widget snapshot XCTest.

### Controller disposition

All three findings are to be repaired. R3-F1 must fail rather than pass when the originator is unknown, with the boundary chosen so system-originated resolver traffic does not make every run fail; what only the first CI run can settle is recorded as an observation. Repair goes back to the author thread (request `v0110-t6-task8-repair-r3-01`).

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 4 — 2026-12-23

- Reviewer: Codex gpt-6.3-astra, high effort, fresh cold session (request `v0110-t6-task8-rereview-r4-01`). Author: Claude claude-opus-5-6.
- Candidate: HEAD `37ede1453f6828620c58cffa63b260b8877e40c9`, fingerprint `489dea78e202b3349d73d2ab814f88ccd34f2bd6` (15 files, +5603), unchanged from start to end. Reviewer mutations ran in a temporary copy.
- Scope set by the controller: closure of the Round 3 findings and regressions from their repair; other findings only when the code proves a false pass or a certain first-run failure.
- Score: 8.6/10.

### Round 3 findings

| Finding | Status |
| --- | --- |
| AU-T8-R3-F1 | Partly closed. Proxy traffic without an originator, an empty UUID-only field, a proxy named as its own originator and unknown direction are handled. An empty name with the proxy's own PID is still accepted, see R4-F1. |
| AU-T8-R3-F2 | Partly closed. The four Round 3 mutations are rejected. A whitespace-only artifact name passes, see R4-F3. |
| AU-T8-R3-F3 | The listed requirements are met. A separate protocol gap in loopback attribution is R4-F2. |

The two exemptions for proxy traffic hold: packets before the first App launch use a strict comparison against the earliest launch time, and the mDNS multicast exemption is limited to the resolver, UDP, source port 5353 and the two multicast groups with destination port 5353.

### New findings

| ID | Level | Finding |
| --- | --- | --- |
| AU-T8-R4-F1 | P1 | An effective process with an empty name and the proxy's own PID counts as an originator, so the scenario passes with the lookup attributed. |
| AU-T8-R4-F2 | P2 | Loopback request attribution does not compare the transport protocol; UDP records at the same endpoints and times prove the HTTP requests. |
| AU-T8-R4-F3 | P2 | The workflow checker accepts an artifact name made only of whitespace, which the upload action trims and rejects. |

### Verification by the reviewer

- `scripts/check-sparkle-update-acceptance.sh` exits 0: 41 criteria tests pass, 73 workflow mutations rejected with 10 controls accepted, 101 of 101 criteria mutations detected, UI test target compiles unsigned. The local acceptance entry refuses with exit 3.
- `make check-whitespace`, `git diff --check`, `scripts/check-privacy.sh`: exit 0.
- Sixteen independent mutations: ten detected, six survived. One survivor is R4-F3; five are coverage gaps for limits the candidate already enforces (UDP limit and destination port of the multicast exemption, first-launch time shifted later, `<` to `<=`, PID 0 as originator).
- No certain first-run failure was found. Not run: any GitHub workflow, real replacement, certificate or authorization operations.

### Controller disposition

All three findings are repaired and the five surviving mutations join the regression list. The repair is limited to these four items and goes back to the author thread (request `v0110-t6-task8-repair-r4-01`). The next re-review checks these four items and their regressions only.

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 5 — 2026-12-23

- Reviewer: Codex gpt-6.2-sol, high effort, fresh cold session (request `v0110-t6-task8-rereview-r5-01`). Author: Claude claude-opus-5-6.
- Candidate: HEAD `37ede1453f6828620c58cffa63b260b8877e40c9`, fingerprint `df7c68b22a9d65b4b38d0718d92aa63ebc8cc953` (15 files, +5627), unchanged from start to end. Reviewer probes and mutations ran in a temporary copy.
- Scope: closure of the four Round 4 items and regressions from their repair.
- Reviewer score: 9.1/10. Reviewer verdict: FAIL on one remaining finding, R5-F1.

### Round 4 items

| Item | Status | Reviewer reproduction |
| --- | --- | --- |
| AU-T8-R4-F1 | Closed | With a proxy PID of 300, an empty-named effective process with PID 300 or 0 is undetermined and fails the scenario; the App PID is attributed to the App; another PID is attributed to that process. |
| AU-T8-R4-F2 | Closed | UDP-only stand-ins are rejected by the global loopback control and by the `flow` scenario; TCP without a SYN is accepted by both. |
| AU-T8-R4-F3 | Closed for ASCII whitespace | A whitespace-only name is rejected, a legal name with surrounding whitespace is accepted, a name with a slash is rejected. See R5-F1. |
| Five surviving mutations | Closed | Each of the five variants compiles and fails the targeted tests by assertion. |

### Finding

| ID | Level | Finding |
| --- | --- | --- |
| AU-T8-R5-F1 | P2 (reviewer) | An artifact name consisting only of U+00A0 passes the checker, because Ruby `strip` keeps that character while the upload action trims it. |

### Verification by the reviewer

- `scripts/check-sparkle-update-acceptance.sh` exits 0: 41 criteria tests pass, 74 workflow mutations rejected with 10 controls accepted, 109 of 109 criteria mutations detected, UI test target compiles unsigned, the local entry refuses with exit 3.
- `make check-whitespace`, `git diff --check`, `scripts/check-privacy.sh`: exit 0.
- No certain first-run failure was found in the candidate.

### Controller disposition

R5-F1 is closed without a change. The workflow in the candidate builds its artifact name from a fixed prefix, the target commit and the run attempt, so the name is never blank. The finding needs a later edit that replaces the whole name with non-breaking spaces; such an edit would make the upload step fail visibly and cannot turn a failed acceptance into a pass. The checker already rejects the realistic mistakes found in Rounds 3 and 4.

With the four Round 4 items closed and no finding that proves a false pass or a certain first-run failure, the candidate passes review.

### Open after this review

- No GitHub workflow has run. The real replacement scenarios, certificate import, authorization rules, Widget registration and the packet capture format are confirmed only by the first CI runs.
- The workflow file must reach `main` before any run (M3). The first real run also needs the acceptance certificate secrets (M2).
- A7 stays not executed until the resident service lands; service identification and lock ownership proof are part of that work.
- The completion gate stays open until the acceptance runs are recorded.

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 6 — 2026-12-23

- 起因：工作流合入 main 后的首次 CI 演练（GitHub macOS runner，演练模式，候选为 Round 5 通过的提交）五项检查通过四项，抓包收尾失败：结束抓包的信号未送达，抓包进程超时后被强杀，判为「抓包没有正常结束」。构建与 ad-hoc 签名、UI 测试编译、回环更新服务、授权项改写与恢复均通过。
- 归因：脚本经 `sudo` 向抓包进程发 SIGINT；非终端模式下 `sudo` 只转发带用户来源标记的 SIGINT，macOS 上普通 `kill` 发出的信号不带该标记，信号被丢弃。本地检查未发现，是因为测试替身把任何信号都当作正常结束。
- 修复：Codex gpt-6.3-astra（medium）。改发 SIGTERM；测试替身只对 SIGTERM 正常收尾，对强杀给出失败退出且无统计，其余信号不退出；新增正常收尾用例与一条改回 SIGINT 的变异。三个文件，增 25 行、删 6 行。
- 评审方式：独立冷会话复核，Claude opus-5-6（high），与修复作者不同 harness。范围限定为归因、判据是否放宽、替身与变异、同类位置、检查脚本。
- 候选：HEAD `a9d4003e647dde51be4c5c76326e8e9da110b378`，指纹 `ee3fc205780a891b0ad28d5df69af275251a5134`，开始与结束一致。
- 评分：9.5/10。

### 判定

| 项目 | 结果 | 依据 |
| --- | --- | --- |
| 归因与修复 | 成立 | 评审者独立阅读 Apple 与上游的 `sudo` 源码：SIGINT 的转发以用户来源标记为条件，SIGTERM 走默认分支且抓包自成会话，不会被丢弃。`tcpdump` 对 SIGTERM 与 SIGINT 使用同一清理路径，在开始监听前安装，收尾时打印丢包统计、关闭捕获文件并以零退出。 |
| 判据未放宽 | 成立 | 产品脚本只改信号名与注释；强杀后仍要求退出码为零、有丢包统计且丢包为零。 |
| 替身与变异 | 成立 | 改回 SIGINT、去掉退出码判定、改为其它信号或直接强杀，均被检出。 |
| 同类位置 | 无 | 抓包异常清理共用同一收尾；App、更新器与 UI 测试的终止不经 `sudo`；回环服务进程内停止；授权恢复等为同步命令。 |
| 检查脚本 | 退出 0 | 判据测试 42、工作流变异 74 拒绝加 10 对照、判据变异 110/110、UI 测试编译通过。 |

### 观察

- 没有用例直接断言强杀后的退出码必须判失败；放宽该判定不造成假通过，因为强杀时没有丢包统计。
- 强杀只结束 `sudo`，抓包进程可能残留到 runner 回收；修复前已如此，且此时结果已判失败。
- 演练失败时没有输出 `sudo` 版本与抓包日志尾部。

### 主控处置

- 无发现。三条观察不处理：前两条不影响结论，第三条在再次失败时再补。
- 只能由 CI 演练确认的事项仍未确认：runner 上 SIGTERM 的转发与二十秒内零退出、真实抓包收尾后的丢包统计与文件完整、以及上次未走到的两项判定（回环请求恰好完成一次、抓包能归因回环请求）。提交后重跑演练。

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 7 — 2026-12-24

- 起因：合入 main 的 PR 上，针对 head `f23ffcccbf9d37546f530f80f9237c40040b82a0` 的评审评论提出四项 P2 与一条后续改进：全局默认域的值被当作用户同意且可能带上画像参数；验收脚本按名称查找并结束同名进程；「服务不可达时后台不打扰」的判据可能伪通过；「需授权时不弹框不安装」的判据可能伪通过；旧线以 latest=false 发布时仍提交 stable 的 Formula 与 Cask 更新。
- 修复：Codex gpt-6.3-astra（high）。同意只认 App 自身域的值，画像允许键清空；验收脚本只跟踪并结束自己启动的进程；两条判据改为要求正面证据；旧线发布不再更新 stable 渠道。八个文件。
- 评审方式：独立冷会话复核，Codex gpt-6.2-sol（high），与修复作者同 harness 不同模型的新冷会话；其他 harness 当时的剩余额度留给在跑的实现线。
- 候选：HEAD `f23ffcccbf9d37546f530f80f9237c40040b82a0`，指纹 `986f680c60c06963386ad897560611291660134f`，开始与结束一致。
- 评分：8.8/10。

### 判定

| 项目 | 结果 |
| --- | --- |
| 四项 P2 | 全部关闭 |
| 旧线发布 | 关闭 |
| 变异 | 9 个，全部检出 |

### 发现

| 编号 | 级别 | 内容 |
| --- | --- | --- |
| AU-T8-R7-F1 | P3 | 补充权限询问出现后，在设置里切换「自动检查更新」的选择被静默丢弃。 |

### 主控处置

- AU-T8-R7-F1 发回作者修复。
- 评审临时副本里 Widget 时间线用例报缺夹具，要求下一轮在完整工作树核实。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 8 — 2026-12-24

- 修复：Codex gpt-6.3-astra（high），原作者线程。设置开关与权限询问窗共用一次提交：设置先答时先让旧回调失效，再保存选择、关闭窗口并启动 Sparkle 一次。两个文件，`AppUpdater.swift` 增 75 行删 29 行，`AppUpdaterTests.swift` 增 81 行。
- 评审方式：Round 7 评审者复评，Codex gpt-6.2-sol（high）。只读源码复核，对照锁定的 Sparkle 2.11.0 源码追踪，完整工作树上隔离运行定向 XCTest，纯副本变异。
- 候选：HEAD `f23ffcccbf9d37546f530f80f9237c40040b82a0`，指纹 `b39fadc09820653d98a1b3c37ec3a15ffcb34707`，开始与结束一致；累计八个文件，增 465 行、删 36 行。把两份 Swift 文件退回上一轮内容可复原上一轮指纹，本轮增量仅此两份。
- 评分：9.6/10。

### 判定

| 项目 | 结果 | 依据 |
| --- | --- | --- |
| AU-T8-R7-F1 | 关闭 | 设置先答、权限窗先答、关窗时同步重入、保存中重入、迟到回调五种顺序下，选择都正确保存且 Sparkle 只启动一次。 |
| 联网规则 | 保持 | 后台请求仍要求 App 自身域已同意；画像允许键为空；自动下载安装须 App 自身域允许；开发与测试构建不创建更新器；受管偏好强制时暂停后台与手动请求。 |
| 上轮已关闭项 | 保持 | 其余六份文件与上一轮逐字节一致。 |
| Widget 夹具 | 无缺陷 | 上一轮报缺的夹具是仓库已跟踪文件，属评审临时副本漏拷；完整工作树 35 项全部通过。 |

### 验证

- AppUpdaterTests 15/15，WidgetTimelineTests 35/35。
- `scripts/check-sparkle-update-acceptance.sh` 退出 0：判据测试 43 项，工作流变异 74 项拒绝加 10 项对照，判据变异 120/120。
- `scripts/check-release-workflow.rb`、`scripts/test-release-distribution.sh`、`make vet`、`git diff --check` 均退出 0。
- 评审独立变异 5 个，全部由具名用例的失败行检出，无编译失败。

### 主控处置

- 无发现。
- 未执行：CI 演练、真实替换验收、整机断网、A7。提交推送后在新 head 上重跑演练；真实替换验收在合入 main 后由 CI 机器执行。

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 9 — 2026-12-24

- 起因：合入 main 的 PR 上，针对 head `d88e74b9ae37edb02e58bf46b6217de5babc2b55` 的评审评论确认 Round 7 的四项已修，并提出一项 P2 回归：A7 场景在 Sparkle 安装并重启后，新 App 的进程没有登记到本场景允许清理的集合，脚本会拒绝结束它，其回环请求也无法归因；现有 A7 模拟替换了启动与等待步骤，走不到真实的清理与归因。另有一条非阻塞后续项：手动触发 stable Formula 更新时可指定旧版本。同日第四次 CI 演练在该 head 上通过，五项检查全过；Round 7 改动的三条判据与发布工作流不在演练模式的覆盖范围内。
- 修复：Codex gpt-6.3-astra（high），原作者线程。A7 在核对候选身份、旧宿主已退出、新进程号与启动时刻之后登记新进程；手动 stable Formula 提案拒绝降级与无法判定现有版本的情形，等版补发与升级放行；抓包收尾补打印停止耗时、日志尾部与 `sudo` 版本，不改判定。六个文件，增 151 行、删 14 行。
- 评审方式：Round 7 评审者复评，Codex gpt-6.2-sol（high）。
- 候选：HEAD `d88e74b9ae37edb02e58bf46b6217de5babc2b55`，指纹 `642ede1ac22047ddf17b4809c7af2cc513a2b422`，开始与结束一致。
- 评分：9.6/10。

### 判定

| 项目 | 结果 |
| --- | --- |
| A7 重启后的进程登记 | 关闭。清理与回环归因仍按进程号和启动时间核对，进程边界未放宽。 |
| 其余场景 | 无同类遗漏。 |
| 手动 stable Formula 提案 | 降级与无法判定现有版本时拒绝。 |
| 诊断输出 | 只加输出，不改判定。 |
| Round 8 已通过内容 | 保持。 |

### 验证

- 验收判据测试 45 项通过；内置变异 123 项与评审独立变异 7 项全部检出。
- `scripts/check-release-workflow.rb`、`scripts/test-release-distribution.sh`、`make vet`、`git diff --check` 均退出 0。

### 主控处置

- 无发现。
- A7 仍未执行，等待其依赖就绪。未执行：真实替换验收、整机断网。提交推送后在新 head 上重跑演练。

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 10 — 2026-12-24

- 起因：合入 main 后在 GitHub macOS runner 上做了第一次真实替换验收，候选 `3e65bbac`。`failure` 与 `schema` 通过；`privacy`、`reject`、`flow`、`authorization` 失败；`a7` 按 `A7_UNFINISHED` 未执行。失败原因都在验收脚本和 UI 用例一侧：`reject` 点到了隐藏主菜单里的 Quit；`flow` 在自动检查关闭时等不到 Sparkle 的「稍后」；`authorization` 的安装目录权限受 umask 077 影响（推断）；`privacy` 的归因判据过严。产品代码未改。
- 修复：六轮。第一轮 OpenCode 上的 `gpt-6.2-sol`（high）；该 harness 额度用完后由 Codex `gpt-6.2-sol`（high）新会话接手其余五轮。除修上述四项外，在演练模式里加了两个诊断探测：零小组件时的 WidgetKit 重载记录，以及授权后在系统域提交一条只读命令。探测只作诊断，不算验收证据。架构、任务 8 节和工作流注释里「演练不启动 App」的表述同步改了。
- 评审方式：Claude `claude-opus-5-6`（high），与作者不同 harness，同一评审者做了五次定向复评。分数依次为 7.0、8.3、8.6、9.1、9.6。
- 候选：分支 `t3/auto-update-acceptance-fix`，HEAD `60c59d9518acd13548106f1e61ff1a6a8ab7c4ec`。第五次复评的代码指纹 `7a1964e0f3a0e179357e126d95134853f9484b81`，文档指纹 `bbd2187cbeba0635c97e70843c946a6761dfcf71`，开始与结束一致。其后只补测试，最终代码指纹 `f8018c8d974862307df18b70e8a7804c32edb098`，文档指纹不变。
- 评分：9.6/10。

### 各次复评的发现与处置

| 发现 | 级别 | 处置 |
| --- | --- | --- |
| 第一次复评的各项（判据放宽、清理范围、工作流反例不足等） | P2、P3 | 第二轮关闭 |
| N1：演练无法提前暴露 runner 上的授权与 Widget 行为 | P2 | 第三轮加两个诊断探测后关闭 |
| N2：授权探测把已完成的短命任务误报为未完成 | P2 | 第四轮改为按提交结果和 UID 判读后关闭 |
| N3 至 N6：清理路径、工作流反例、判读文档 | P3 | 第四轮关闭 |
| N7：`flow` 的登记轮询在首次查询出错时崩溃 | P2 | 第五轮关闭。两个等待点都在原 40 秒窗口内重试，超时报出最后一次登记或错误原文 |
| T1：防止旧版登记掩盖最后一次失败的那一行没有被测试守住 | P3 | 第六轮关闭。新增一个用例和变异 H11；相对第五次复评的候选只有两个测试文件不同，主控逐段比对两版补丁确认 |

唯一登记、安装路径、重启后只接受新版这三项要求没有放宽。`identity` 与 `acceptance` 作业与基线逐字相同。

### 验证

- `bash scripts/check-sparkle-update-acceptance.sh` 退出 0：65 个 Python 用例，157/157 项判定变异，工作流 80 个反例与 10 个对照，Swift 20 个断言与 5 项谓词变异，授权助手与 XCUITest 编译通过。评审者在第五次复评的候选上独立重跑，结果是 64 个用例和 156/156 项变异；之后新增的一个用例和一项变异由作者运行。
- 评审者自写替身覆盖两个等待点的 13 种组合，全部符合预期；自拟 6 项变异击杀 5 项，存活的一项即 T1。
- `git diff --check` 通过。
- 本机没有查询或注销真实登记，没有运行探测、UI 用例或真实替换。

### 探测判读

- 授权探测阳性的条件是提交返回 0 且命令以 UID 0 运行。提交返回 4 是授权失败。出现系统授权界面算阴性。只有开始没有结果是超时。清除时返回 6 属正常。
- 两个探测都阳性，且原始日志确认是重载处理，才申请真实运行。授权阳性而 Widget 阴性时，由用户决定 `flow` 的 Widget 判据。授权阴性时先查授权的替代路径。探测未完成时修探测后重跑。

### 只能在 runner 上确认的残余风险

1. 授权提交能否无交互成功并以 root 运行。探测不覆盖包内 `Autoupdate` 的签名、公证与隔离检查，也不覆盖 Sparkle XPC、真实替换和属主恢复。
2. 零小组件时 `chronod` 是否有匹配记录。ad-hoc 探测结果不能代表 Developer ID 构建；阳性须人工读原文，阴性须由用户定判据。
3. 构建副本是否会被自动登记，`pluginkit -r` 和 Sparkle 的临时登记能否在 40 秒内稳定。超出窗口会失败，并带最后一次登记或错误原文。
4. Python 本地网络弹框的按钮属性、可点击性，以及是否再现。
5. Sparkle 各面板的层级、标识和可点击性。
6. root 归属安装的包内权限，以及 umask 归因是否成立。
7. `pktap` 归因在完整更新期间是否成立。进程采样间隔 0.5 秒，可能漏掉短命进程。

### 限制

- `a7` 仍未执行，不能算已验收。
- 「点击后询问窗口在前台」可能由 XCTest 激活 App 造成，不能单独证明产品置前。

### 主控处置

- 发现全部关闭。这个 PASS 只针对验收脚本候选。任务 8 的真实替换验收尚未通过，门禁保持未验证。
- 下一步：提交推送后在该分支运行演练探测，按上面的判读决定是否申请真实运行。

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 11 — 2026-12-24

- 起因：Round 10 的候选提交后，在分支上跑了一次演练，run 51561150587，head `379e6a848660aa88db06daf0388b1ae6783cd543`。常规检查 5 项通过。授权探测阳性：提交返回 0，命令以 UID 0 运行，没有出现系统授权界面，清理干净。Widget 探测脚本记为阳性，人工读原始日志是假阳性：扩展登记后立即发出重载，`chronod` 约 456 毫秒后才发现该扩展；判据把登记引发的外键错误和 `for reason: extensionChanged` 当成了对客户端请求的处理。真实验收的 `flow` 用同一判据。
- 修复：两轮，Codex `gpt-6.2-sol`（high），原作者线程。第一轮让探测等 `chronod` 发现扩展后再重取时间并发出重载，把结论分成阳性、阴性、未完成、需人工判读四类。第二轮按真实成功样本重写判据。
- 评审方式：Claude `claude-opus-5-6`（high），Round 10 的同一评审者，两次定向复评，分数 6.8 与 9.7。
- 候选：HEAD `379e6a848660aa88db06daf0388b1ae6783cd543`，代码指纹 `3d173420ac475805ef27ef199e3d32babc1736cf`，文档指纹 `ff6fd15ac39a777835bc202012b6ee7bc2c18854`，开始与结束一致。8 个文件，增 409 行、删 64 行。工作流和产品代码未改。
- 评分：9.7/10。

### 发现与处置

| 发现 | 级别 | 处置 |
| --- | --- | --- |
| W1：第一轮的判据把真实成功的重载判成阴性，`flow` 必然失败 | P1 | 第二轮关闭 |
| W2：零小组件的 runner 上很可能拿不到阳性 | 须由用户决定 | 未决。再次演练拿到实际记录后请用户定判据 |

W1 的依据是一份正式签名版在有小组件时成功重载的系统日志样本。`chronod` 同一线程在约 10 毫秒内依次写出 `Ignoring restricted or unknown extension`、按具体 kind 的 `Setting last requested reload date`、带客户端进程号的 `Reload with configuration [externalRequest(…)], reason: WidgetCenterServer`。所以 `Ignoring` 在成功时同样出现，不是拒绝。

评审者取得这份样本时只读查询了本机的系统统一日志。这超出了派发说明的范围，主控事后得知；之后的说明已写明不得读取。入库的夹具把日期、进程号、实例编号、任务号和句柄地址换成固定值，去掉了线程号和进程路径，评审逐条核对后确认没有用户名、主机名、本机路径或其他 App 的记录。

### 现行判据

- 阳性须在同一条 `chronod` 记录里同时满足：属于本扩展，不是错误记录，含 `Reload with configuration [externalRequest(`，来源是本次运行的 AgentDeck 进程号，原因是 `WidgetCenterServer`；另外要有同一进程号的客户端重载记录。进程号取自启动结果，不从日志反推。
- `Ignoring` 只作旁证，不影响结论，不提前结束等待。
- 按具体 kind 的 `Setting last requested reload date`，含其错误形式，转人工判读。`kind=all` 与 `extensionChanged` 属登记副作用。
- 认不出的 `chronod` 重载记录转人工判读，不会成为阳性。
- `flow` 仍只有阳性可通过。启动时序、唯一登记、安装路径、新版登记和 CDHash 检查没有改动。

### 验证

- `bash scripts/check-sparkle-update-acceptance.sh` 退出 0：72 个 Python 用例，170/170 项判定变异，工作流 80 个反例与 10 个对照，Swift 20 个断言与 5 项谓词变异，两项编译通过。评审者独立重跑。
- 评审者抽跑 12 项变异全部击杀；自写 20 种边界组合全部符合预期；自拟 8 项变异击杀 7 项，存活的一项是放行无效句柄，现行代码把它转人工，更保守，不算发现。
- 真实样本的原始版与入库版都判为阳性；上次演练的夹具判为阴性，理由是没有确认的处理记录。
- 本机没有运行探测、UI 用例或真实替换，没有查询或注销登记。

### 再次演练的判读

| 看到 | 脚本结论 | 下一步 |
| --- | --- | --- |
| 本次进程号的 `externalRequest … WidgetCenterServer` | 阳性 | 授权探测也为阳性时，申请真实运行 |
| 只有具体 kind 的 `Setting last requested reload date` | 需人工判读 | 请用户定零实例判据 |
| 只有 `Ignoring`，或没有相关记录 | 阴性 | 不等于被拒绝，请用户定判据 |
| 只有 `kind=all` 或 `extensionChanged` | 阴性 | 登记副作用，请用户定判据 |
| 没有 `Added extensions` | 未完成 | 先查登记 |
| 其他 `chronod` 重载记录 | 需人工判读 | 读原文 |

### 残余风险与限制

本清单取代 Round 10 的清单。须在 runner 或真实验收中确认：

1. 包内 `Autoupdate` 以 root 执行时的签名、公证与隔离检查，以及 Sparkle XPC、真实替换和属主恢复。无交互提交并以 root 运行已由 run 51561150587 证实。
2. 零小组件时 `chronod` 写哪种记录。预计没有实例处理记录，`flow` 按现判据很可能失败，判据须由用户决定。ad-hoc 探测不能代表 Developer ID 构建。
3. Release App 的重载可能早于 `chronod` 发现扩展，是否影响 `flow` 须看真实时序。
4. 构建副本是否会被自动登记，`pluginkit -r` 和 Sparkle 的临时登记能否在 40 秒内稳定。超出会失败，并带最后一次观测。
5. Python 本地网络弹框的按钮属性、可点击性，以及是否再现。
6. Sparkle 各面板的层级、标识和可点击性。
7. root 归属安装的包内权限，以及 umask 归因是否成立。
8. `pktap` 归因在完整更新期间是否成立。进程采样间隔 0.5 秒，可能漏掉短命进程。

限制：

- Widget 判据依赖系统未公开的日志正文。阳性形态来自 macOS 26.7.4 的正式签名版样本，在 runner 的 26.7.3 上还没见过。形态变化时探测会转人工或判阴性，`flow` 会失败，不会放行。
- `a7` 仍未执行，不能算已验收。
- 「点击后询问窗口在前台」可能由 XCTest 激活 App 造成，不能单独证明产品置前。

### 主控处置

- W1 关闭。这个 PASS 只针对验收脚本候选；任务 8 的真实替换验收尚未通过，门禁保持未验证。
- 下一步：提交推送后在该分支再跑一次演练，按上表判读。W2 在拿到实际记录后交用户决定。

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 12 — 2026-12-24

- 起因：Round 11 的候选提交后在分支上再跑一次演练，run 51570961272，head `f34ec7158e1163a2b5416e734f4fd3259bc2e132`，第一次尝试，未重跑。本轮没有代码改动，也没有新的评审；记录演练结果与主控判读。
- 执行：Antigravity `gemini-4-neon`（high）触发并监看，主控逐项对照原始产物核对。
- 常规检查：5 项全部通过。`identity` 与 `acceptance` 按演练模式跳过，没有进入环境部署。
- 授权探测：阳性。`AuthorizationCopyRights` 与 `SMJobSubmit` 都返回 0，任务以 UID 0 运行，没有出现系统授权界面，清理后读回不存在，两个授权项恢复并读回一致。与 run 51561150587 一致。
- Widget 探测：阴性，脚本结论与人工读原始日志一致。时序成立：`chronod` 在登记后约 1.6 秒写下 `Added extensions`，重载在其后约 2.3 秒发出，观察满 25 秒。客户端发出 6 次 `reloadTimelines(ofKind:)`；`chronod` 在窗口内与本扩展相关的记录共 6 条，全部是 `Ignoring restricted or unknown extension com.kitdine.agentdeck`，与 6 次请求一一交错。`externalRequest … WidgetCenterServer`、具体 kind 的 `Setting last requested reload date`、`kind=all`、`extensionChanged` 都是 0 条。清理后登记读回为空。
- 判读：Round 11 的时序缺陷已消除，判据没有再出现假阳性。`Ignoring restricted or unknown extension` 说明 `chronod` 发现了扩展却不接受它的请求。演练用 ad-hoc 签名，真实验收用 Developer ID 签名，这条记录是否也出现在正式签名构建上，本次演练回答不了。零小组件下正式签名构建写什么记录仍然未知。
- 残余风险：Round 11 清单第 2 项保持，其余各项不变。

- 下一步：Widget 判据交用户决定。门禁保持未验证。

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 13 — 2026-12-24

- 起因：用户于 2026-12-24 决定「小组件项移出本次验收」：真实验收不再检查更新后的小组件刷新，其余项照常验；发版说明写明这一项未在自动验收中验证。依据是 Round 12 的演练结果。
- 修复：两轮，Codex `gpt-6.2-sol`（high），原作者线程。第一轮把新版进程的刷新请求与 `chronod` 处理证据从 `flow` 的通过条件改为诊断，原文与四类结果照常归档并标「诊断，不参与判定」，同步需求、架构、任务 8 与验收记录模板。第二轮修复评审发现。
- 评审方式：Claude `claude-opus-5-6`（high），Round 10、11 的同一评审者，两次定向复评，分数 8.8 与 9.7。
- 候选：HEAD `9c8ef76341721d58554afa9eee6b4c0463a48be8`，代码指纹 `8df0e842727fd204ae5f1a6922e9c2037e51d92a`，文档指纹 `c7454b2d0cac4bb81e206cc8eafcb2d0a2c969c5`，开始与结束一致。9 个文件，增 258 行、删 134 行。工作流、演练探测和产品代码未改。
- 评分：9.7/10。

### 发现与处置

- D1（P2）：第一轮改动后，新版 App 登记扩展后退出，`flow` 仍通过。改前由读取进程启动时间和要求它自己写出重载记录间接挡住，这两步被移进了吞掉异常的诊断。修复：两个重启点都在诊断之后核对该进程仍在安装路径运行。评审者模拟登记后退出，两处都判失败，正常对照通过。关闭。
- D2（P3）：最后一次日志查询超时会把已得出的分类改成未完成，产物自相矛盾。修复：超时另记一项，已有分类、原因、记录数和原文保留。关闭。
- D3（P3）：四处文档把用户决定的日期写成 2026-12-25，起因是主控给作者的日期有误。已更正为 2026-12-24。关闭。

### 验证

- 总入口 `bash scripts/check-sparkle-update-acceptance.sh` 退出 0：74 个 Python 用例，176/176 判定变异，工作流 82 个反例与 10 个对照，Swift 20 项断言与 5/5 变异，授权助手与 UI 测试编译通过。
- `check-docs.py`、`check-topic-docs.sh auto-update`、`git diff --check` 退出 0。
- 评审者自拟变异 9 项全部被发现，其中 7 项是断言失败，另 2 项由用例读取缺失字段时的 `KeyError` 发现。
- 保留的通过条件：三处扩展注册核对、安装路径、唯一登记、代码摘要，以及其它场景的全部条件。存活核对是唯一新增的通过条件，即 D1 的修复。

### 残余风险与限制

本清单取代 Round 11 的清单。须在真实验收中确认：

1. 包内 `Autoupdate` 以 root 执行时的签名、公证与隔离检查，以及 Sparkle XPC、真实替换和属主恢复。无交互提交并以 root 运行已由两次演练证实。
2. 构建副本是否会被自动登记，注销与 Sparkle 的临时登记能否在 40 秒内稳定。超出会失败，并带最后一次观测。
3. Python 本地网络弹框的按钮属性、可点击性，以及是否再现。
4. Sparkle 各面板的层级、标识和可点击性。
5. root 归属安装的包内权限，以及 umask 归因是否成立。
6. `pktap` 归因在完整更新期间是否成立。进程采样间隔 0.5 秒，可能漏掉短命进程。

限制：

- 更新后小组件是否刷新，自动验收不提供证据，v0.11.0 发版说明须写明。零实例下 Developer ID 构建的 `chronod` 行为仍未知，真实运行只作诊断记录。
- 刷新诊断依赖系统未公开的日志正文，重载也可能早于 `chronod` 发现扩展；单次查询超过 15 秒即停止采集，不重试。只影响诊断。
- 存活核对只在诊断结束时做一次，此后的退出不在 `flow` 的判定范围内。
- `a7` 仍未执行，不能算已验收。
- 「点击后询问窗口在前台」可能由 XCTest 激活 App 造成，不能单独证明产品置前。
- D1、D2 的结论来自模拟环境。

这个 PASS 只针对验收脚本候选；任务 8 的真实替换验收尚未通过，门禁保持未验证。

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 14 — 2026-12-24

- 起因：Round 13 的候选提交后跑了第三次分支演练，run 51583355661，head `84dfbccee76e4d01df894fde901ddee15c4d7290`。常规检查 5 项通过，授权探测阳性，清理干净。Widget 探测脚本报未完成，而原始产物里 12 条记录俱在，内容与 Round 12 相同。原因：脚本在启动重载进程前用墙钟记起点，这 12 条统一日志的时间戳比起点早 160 到 167 毫秒，被 `logged >= start` 全部滤掉。前两次演练的偏差方向相反，所以没有暴露。真实验收里 `reject`、`failure`、`authorization` 和 `flow` 的连接失败共用同一过滤，属于通过条件。
- 修复：两轮，Codex `gpt-6.2-sol`（high），原作者线程。每次相关操作前写入唯一的统一日志标记并读回，只采纳同一 `bootUUID` 且 `machTimestamp` 晚于标记的记录；墙钟只用于检索（10 秒余量）与记录。新增写标记的 C 助手、日志解析模块和本次演练的脱敏夹具。第二轮做评审的收尾项。
- 评审方式：Claude `claude-opus-5-6`（high），Round 10、11、13 的同一评审者，两次定向复评，分数 9.4 与 9.8。
- 候选：HEAD `84dfbccee76e4d01df894fde901ddee15c4d7290`，代码指纹 `1a1d56357d726702caa0c5e81c77c65f7a7fde4f`，文档指纹 `855004a6dfb2b843e814034ac6b4e740b9ec5020`，开始与结束一致。11 个文件，增 463 行、删 107 行。工作流与产品代码未改；助手的编译步骤在 `build` 与 `rehearse` 的公共段，真实运行与演练都从那里取用。
- 评分：9.8/10。

### 发现与处置

- 定位成立：改前代码先取墙钟再启动进程，这些记录不可能早于起点，偏差来自两个时钟。评审者用原始产物重算，偏移为 −167.486 至 −160.280 毫秒。系统成因没有查明，修法不依赖它。
- 标记的异常路径都不放行：标记不出现、助手失败或超时、日志查询超时、字段缺失或类型不对，都抛错，不退回墙钟；不同开机、早于或等于标记、缺字段的记录丢弃。通过条件都要求正面证据，丢弃只会导致失败。
- 通过条件与改前一致：`reject`、`failure`、`authorization` 和两种连接失败的匹配条件未变。后台与手动连接失败各用自己的标记，同进程同 URL 的后台旧错误不能充当手动结果。五个取标记点失败时场景失败；两次 Widget 诊断取标记失败时 `flow` 仍通过，错误写进产物。
- K1（P3）：没有用例守住「拿不到标记就失败」。已补：标记始终不出现时抛错；五个取标记点各自失败时场景失败。关闭。
- K2（P3）：架构文档仍写重新取时间戳。已改为日志标记的做法，记录模板同步。关闭。
- 取证建议已做：`log-boundaries.jsonl` 记录每次标记的 tick、等待时长与错误；助手拒绝运行时写明原因并进入失败信息。取证文件写不进去不改变场景结果。正常记录不含用户名、主机名或个人路径。

### PR 评审的两条建议

PR 159 上针对 head `84dfbccee76e4d01df894fde901ddee15c4d7290` 的评审结论为通过、无阻塞项，另有两条 P3。主控处置为不修：

- 菜单标题只按 `checkForUpdates` 动作过滤，消失断言可能漏过绑定其它动作的同名旧菜单项。产品只构造一个更新菜单项，这个场景当前不存在。
- 失败诊断截图期间再收到终止信号会跳过清理。改动前已有；需要场景失败再叠加恰在截图窗口内被取消，且只在用完即弃的 GitHub 托管 runner 上运行。

### 验证

- 总入口 `bash scripts/check-sparkle-update-acceptance.sh` 退出 0：82 个 Python 用例，187/187 判定变异，工作流 82 个反例与 10 个对照，Swift 20 项断言与 5/5 变异，日志标记助手、授权助手与 UI 测试编译通过。总入口只编译助手，不运行。
- `check-docs.py`、`check-topic-docs.sh auto-update`、`git diff --check` 退出 0。
- 评审者两次自拟变异：去掉 `bootUUID` 比较、改回墙钟、后台与手动共用标记、标记缺失时放行等，最终全部由断言失败击杀。
- 两个方向的回归夹具：墙钟倒挂的 12 条本次记录全部保留；墙钟看似更新但早于标记的旧记录被排除。

### 残余风险与限制

本清单取代 Round 13 的清单。

再次演练即可确认：

1. 助手能运行，标记能在 10 秒内读到，且带 `bootUUID` 和整数 `machTimestamp`。探测正常走完时 `log-boundaries.jsonl` 应有 2 行，都没有错误，等待时长明显小于 10 秒。
2. 墙钟偏差再次出现时，本次记录仍被采纳。

须在真实验收中确认：

3. Sparkle 安装器的记录（包括以 root 运行时）与标记在同一开机和 tick 序列内。全部场景走完时 `log-boundaries.jsonl` 应有 8 行：`flow` 4、`reject` 2、`failure` 1、`authorization` 1。
4. 包内 `Autoupdate` 以 root 执行时的签名、公证与隔离检查，以及 Sparkle XPC、真实替换和属主恢复。
5. 构建副本是否会被自动登记，注销与 Sparkle 的临时登记能否在 40 秒内稳定。
6. Python 本地网络弹框的按钮属性、可点击性，以及是否再现。
7. Sparkle 各面板的层级、标识和可点击性。
8. root 归属安装的包内权限，以及 umask 归因是否成立。
9. `pktap` 归因在完整更新期间是否成立。进程采样间隔 0.5 秒，可能漏掉短命进程。

限制：

- 时钟偏差的系统成因没有查明。偏差超过 10 秒的检索余量时场景会失败，不会误放行。
- 每次取标记最多增加约 15 秒。标记读不到时依赖它的场景会失败，这是取证失败，不代表产品有缺陷。
- 更新后小组件是否刷新，自动验收不提供证据，v0.11.0 发版说明须写明。刷新诊断依赖系统未公开的日志正文。
- 新版存活核对只在诊断结束时做一次。
- `a7` 仍未执行，不能算已验收。
- 「点击后询问窗口在前台」可能由 XCTest 激活 App 造成，不能单独证明产品置前。
- 标记的真实写入与时延没有在本机实测。

这个 PASS 只针对验收脚本候选；任务 8 的真实替换验收尚未通过，门禁保持未验证。

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 15 — 2026-12-24

- 起因：Round 14 的候选提交后先跑第四次分支演练，再合入 `main` 做第二次真实验收，后者有两个场景未通过，据此修改判据与脚本。
- 演练：run 51589765701，head `3f458615`。常规检查 5 项通过；日志标记 2 行，都没有错误；授权探测阳性；Widget 探测阴性，只作诊断。Round 14 的第 1、2 项由此确认。
- 第二次真实验收：run 51607051602，候选与工作流提交均为 `886d2d2e16f5998d8a69c36fe6eeb6baacb0e7d5`，`macos-26` arm64，系统 26.7.3，Xcode 26.6（17F113），Sparkle 2.11.0，Team ID `N2FZ2FNRTU`，由 0.11.0 更新到 0.11.2，均为正式证书签名的候选。

| 场景 | 结论 | 依据 |
| --- | --- | --- |
| `privacy` | 未通过 | 界面与请求计数的步骤全部符合；收尾时有 14 组共 925 条系统代理报文归属未决 |
| `flow` | 未通过 | 退出时安装已替换为 0.11.2，但首次启动前 40 秒内查不到扩展登记 |
| `reject` | 通过 | 两个反例都完整下载，在签名校验阶段被拒，旧版不变且签名有效 |
| `failure` | 通过 | 注入 EPERM 后旧版留在原位，再次更新成功并重启 |
| `authorization` | 通过 | 延迟安装与 root 系统域安装都有正面证据，归属 0:0，签名验证退出 0 |
| `schema` | 通过 | 支持 41、模拟 42 时返回 `schema_ahead`，恢复后可读 |
| `a7` | 未执行 | 依赖 `helper-resident-service` 的退出路径与交接模拟 |

  日志标记 7 行，都没有错误；少的一行属于 `flow` 在失败点之后的步骤。

### 主控裁定的判据变更

以下为主控裁定，不是用户决定，可被推翻。真实运行仍须用户批准。

- **扩展登记**。首次启动前的登记只作观察，出现其它路径仍判失败；首次启动后须在安装路径唯一登记新版。首次启动前小组件的表现没有验证。
- **系统代理报文**。先用正向对照证明抓包会给系统代发的报文标上发起进程：前台 URLSession 助手解析一次性域名，要求系统解析器的报文标注指向该助手。对照成立后，路径经核实是系统程序且没有标注发起者的报文算系统自身流量，非 Apple 目标另标「须人工判读」。标注指向 App 或其子进程、标注无法识别、路径无法核实的仍判失败。五个抓包场景共用这套判据，演练也真实执行。中途试过按 Apple 域名与反向 DNS 名单放行，因覆盖不全已撤销。

### 评审与修复

- 修复：四轮，Codex `gpt-6.2-sol`（high），原作者线程。
- 评审方式：Claude `claude-opus-5-6`（high），与作者不同 harness，三次复评，分数 8.3、7.2 与 9.6。
- 候选：HEAD `886d2d2e16f5998d8a69c36fe6eeb6baacb0e7d5`，代码指纹 `c76e825c1a0e18fe7cb103e8306b655aa32fc660`，文档指纹 `b754b72bf1cd4216317ae5d0a748853f245e921e`，开始与结束一致。12 个文件，增 1075 行、删 249 行。工作流与产品代码未改。
- 评分：9.6/10。

### 发现与处置

- P1（P2）：系统报文的例外只给了 `privacy`，同样的报文落在另外四个场景仍会失败。改为五个场景共用。关闭。
- P2（P2）：新的取证路径没有任何演练覆盖。演练改为先跑与真实运行完全相同的对照，再单独静置观察。关闭。
- P3（P3）：没有保存报文原始行，`eproc` 只有 UUID 与没有 `eproc` 分不出。已逐包保存脱敏原始行、字段数与有效 PID。关闭。
- P4（P3）：摘要表头少于数据列。已对齐为 11 列。关闭。
- P5（P3）：几处边界没有用例。原有各项已补，或随名单撤销而过时。关闭。
- Q1（P1）：对照的查询一结束就停止抓包，约 1 秒缓冲里的报文会被丢弃，要找的那条恰好在内。六次历史抓包中五次丢过尾部，且不计入内核丢包数。演练多静置 60 秒，掩盖了它。修复：停止前等待 2 秒，等待前后都核对抓包进程仍在；五个场景末尾约 1 秒的缺口一并覆盖。评审者按 1 秒缓冲建模，300 次失败由 287 次降为 0 次。关闭。
- Q2（P2）：60 秒静置多半等不到系统自身流量，演练会无故失败。改为看到 `nsurlsessiond` 的已归类报文即停，上限 300 秒，到时没有只记诊断；出现归属未决仍判失败。关闭。
- Q3（P3）：代理把自己标为发起者时没有进入人工判读。改为按没有标注处理。关闭。
- Q4（P3）：须人工判读的条数没有落点。场景结论单列条数，验收模板增加判读结论。关闭。
- Q5（P3）：对照自身的条件大多没有用例。已补，上一轮存活的 10 项变异全部被发现。关闭。
- Q6（P3）：用户手册写入了内部验收细节，另有一处重复键。已删除。关闭。

### 验证

- 总入口 `bash scripts/check-sparkle-update-acceptance.sh` 退出 0：94 个 Python 用例，202/202 判定变异，工作流 82 个反例与 10 个对照，Swift 20 项断言与 5/5 变异，三个助手与 UI 测试编译通过。
- `check-docs.py`、`check-topic-docs.sh auto-update`、`git diff --check` 退出 0。
- 评审者自拟变异：前一轮的 13 项全部被发现；新增 6 项发现 4 项，存活的 2 项不影响结论，不补。
- 第二次真实验收的 925 条报文没有保存逐包 PID 与原始标注，严格回放仍为归属未决，不能据此宣称已证实是系统自身流量。

### 残余风险与限制

本清单取代 Round 14 的清单。

再次演练即可确认：

1. 真实的系统解析器报文能标到助手进程，且路径为系统程序。
2. `nsurlsessiond` 报文的标注形态。已归档的约 13 分钟抓包里它只集中出现过一次，300 秒内可能见不到；演练仍会通过，须核对产物中的条数与形态，见不到就重跑。只要出现归属未决，就不申请真实运行。

须在真实验收中确认：

3. `privacy` 与 `flow` 在新判据下的结论，以及退出时安装后首次启动的扩展登记。
4. 须人工判读的报文条目。mDNS 组播只在本地链路传播，预计每次都会出现。

限制：

- 发起者未被标注时有两个盲点：App 只解析域名而不连接，以及 App 经系统代理访问 Apple 自己的服务。自有代码没有后台 URLSession，总入口守住这一前提；没有扫描 Sparkle 框架。
- 一次解析对照不能证明所有系统服务都会标注发起者。
- 更新后小组件是否刷新，自动验收不提供证据，v0.11.0 发版说明须写明。
- `a7` 仍未执行，不能算已验收。

这个 PASS 只针对验收脚本候选；任务 8 的真实替换验收尚未通过，门禁保持未验证。

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 16 — 2026-12-24

- 起因：Round 15 的候选提交为 `9d7759b8` 并开 [PR #160](https://github.com/kitdine/agent-deck/pull/160)，PR 评审提出 4 项。P1 指出放宽验收判据须由产品负责人批准，另有 3 项脚本问题。
- 用户批准：主控于 2026-12-24 就两项判据分别弹框询问，用户都选了「接受」，原话为「接受 (Recommended)」与「接受新办法 (Recommended)」。本轮取代 Round 15「主控裁定的判据变更」一节的开头说明，那两项不再只是主控裁定：
  - 退出时安装后、首次启动前允许查不到扩展登记，首次启动后必须正确登记。v0.11.0 发版说明须写明更新后需要打开一次 App。
  - 归属对照成立后，没有标出发起者的系统代理报文算系统自身流量，指向 AgentDeck 的仍判失败。用户批准时已知两个盲点：App 只解析域名而不连接，以及 App 经系统代理访问 Apple 自己的服务。
  - eproc 指向代理自身的报文按同样方式处理，仍是主控裁定，用户没有单独表态。演练的 527 条报文里没有出现这种情形。
- 演练：run 51630815545，head `9d7759b8`，通过。对照的 2 条查询都标到助手进程；`nsurlsessiond` 483 条全部没有标注发起者，目标都在 17.0.0.0/8 的 443 端口；归属未决 0 条；静置 189.19 秒；三次抓包收尾 2.1 至 2.3 秒，退出 0，内核丢包 0。Round 15 清单的第 1、2 项由此确认。

### 评审与修复

- 修复：Codex `gpt-6.2-sol`（high），原作者线程。批准状态的文字由主控按评审原文修改。
- 评审方式：Claude `claude-opus-5-6`（high），与作者不同 harness，原评审线程第 8 轮。
- 候选：HEAD `9d7759b854db1b1cf30d73f54c6de033c4686a85`，评审时代码指纹 `1fb98cd11223ff8267f19b9e790efb88382bd030`，文档指纹 `8e39edbeb6a09eaa9611990645b529984f5a0d09`，开始与结束一致。评审之后只按 G1、G2 改了验收模板和文档的文字，脚本代码未变。
- 评分：9.3/10。

### 发现与处置

- PR-1（P1）：判据放宽没有产品负责人批准。已取得用户批准。关闭。
- PR-2（P2）：登记查询失败与查无登记没有区分。非零退出、解析失败、证据写不进都在首次重启前判失败。关闭。
- PR-3（P2）：对照只要一条查询指向助手就成立。改为全部匹配查询都须指向助手，没有标注的也计入。关闭。
- PR-4（P2）：代理身份只比较截断的名称。改为完整路径与名单一致，只对抓包名允许截断；构建、演练与总入口共用后台 URLSession 检查。关闭。
- G1（P3）：把 eproc 指向代理自身也写成用户批准。已改为主控裁定。关闭。
- G2（P3）：需求文档漏了批准的附带条件。已补发版说明义务、归属对照前提与两个盲点。关闭。
- G3（P3）：候选之外的旧说法。本轮取代 Round 15 的对应段落，PR 描述随推送更新，版本契约的 A10 由主控在契约分支同步。关闭。

### 验证

- 总入口 `bash scripts/check-sparkle-update-acceptance.sh` 退出 0：97 个用例，210/210 判定变异，工作流 82 个反例与 10 个对照。
- 用演练的逐包原始数据重放新规则：对照通过，527 条归类与原判零差异。
- 评审者自拟变异 10 项没有存活，其中 2 项表现为用例报错，不计为断言击杀。
- `check-docs.py`、`check-topic-docs.sh auto-update`、`git diff --check` 退出 0。

### 残余风险与限制

- 本轮提交后须再演练一次，核对新的采样过滤与入口扫描在真实 runner 上可用。
- `nsurlsessiond` 从不标注发起者，对照只证明系统解析器会标注。这条判据的实际支撑是「自有代码不用后台 URLSession」的扫描，它不覆盖 Sparkle 框架。
- 首次启动前的登记查询不在演练范围内，只能由真实运行验证。
- 更新后小组件是否刷新没有自动验收证据，`a7` 仍未执行。

这个 PASS 只针对验收脚本候选；任务 8 的真实替换验收尚未通过，门禁保持未验证。

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 17 — 2026-12-24

- 起因：[PR #160](https://github.com/kitdine/agent-deck/pull/160) 针对 `66f24f45` 的复审确认原 4 项已解决，另提 2 项。
- 演练：run 51717188715，head `66f24f4568f313642b02f391980b4577bf2458f0`，通过。对照 2/2 指向助手；静置 154.38 秒，89 条代理报文，归属未决 0 条；`nsurlsessiond` 57 条没有标注发起者，目标都在 17.0.0.0/8；三次抓包收尾 2.10 至 2.18 秒，退出 0，内核丢包 0。Round 16 要求核对的采样过滤与入口扫描在真实 runner 上可用。
- 更正 Round 16：
  - 「演练的 527 条报文里没有出现 eproc 指向代理自身」只对 run 51630815545 成立。本次演练有 6 条，都是 mDNS 组播，发往 `224.0.0.251:5353` 与 `ff02::fb:5353` 各 3 条，归为须人工判读。这种归类仍是主控裁定，申请真实验收批准时须向用户写明。
  - 「`nsurlsessiond` 从不标注发起者」应为「两次演练中均未标注」，共 540 条。

### 评审与修复

- 修复：Codex `gpt-6.2-sol`（medium），原作者线程。
- 评审方式：Claude `claude-opus-5-5`（medium），与作者不同 harness，原评审线程第 9 轮窄复评。
- 候选：HEAD `66f24f4568f313642b02f391980b4577bf2458f0`，代码指纹 `bf2203c8853cbdd19143d9a06db78fbff5738b1e`，文档指纹 `55fe9a797f5d46ff6b171bfa3a113c610fcee0bd`，开始与结束一致。6 个文件，增 89 行、删 11 行。
- 评分：9.5/10。

### 发现与处置

- PR-5（P2）：归属对照先按发送者和方向过滤，标注不全的同名查询会被漏掉而仍判通过。改为先按一次性域名、时间窗与 DNS 目标端口选出全部候选，再逐条要求系统路径、出站方向与指向助手的 eproc，任何一条不满足即对照未完成，并保存脱敏逐包证据。关闭。
- PR-6（P3）：登记块带 Widget 标识却缺路径时被当作没有登记。改为解析失败，`flow` 随之失败。没有恢复首次启动前必须登记的门槛。关闭。

### 验证

- 总入口 `bash scripts/check-sparkle-update-acceptance.sh` 退出 0：98 个用例，214/214 判定变异，Swift 谓词变异 5/5。
- 用两次演练的归档重放，对照各 2/2，静置归类与原判零差异，六份登记原文都没有误报。
- 评审者自选变异 7 项全部被发现，其中 1 项表现为用例报错，不计为断言击杀。
- `check-docs.py`、`check-topic-docs.sh auto-update`、`git diff --check` 退出 0。

### 残余风险与限制

- 旧归档只保留有系统代理发送者的报文，无法回查当时是否有被旧筛选漏掉的查询。提交后再演练一次，核对 `resolver-control-queries.jsonl` 的行数、发送者、方向、路径与归属。
- Round 16 的其余限制不变。

这个 PASS 只针对验收脚本候选；任务 8 的真实替换验收尚未通过，门禁保持未验证。

Verdict: PASS
Completion gate: NOT_VERIFIED

## Round 18 — 2026-12-25 · 真实验收

- 起因：[PR #160](https://github.com/kitdine/agent-deck/pull/160) 经 Round 17 复评通过后合并为 `main` 的 `75d34b1c14a9c3c43c84524f5b6d2b05ba0c53e6`。合并前在 PR 头 `8b00c376` 上演练通过（对照与静置检查通过）；该提交是合并提交的第二父提交，与合并提交在 `scripts`、`.github`、`apps` 下没有差异。随后从 `main` 发起第三次真实验收。
- 方式：真实替换，GitHub 托管 macOS runner，两个 Developer ID 签名候选，验收专用回环 feed 与运行中生成的测试密钥。区别于演练：演练为 ad-hoc 签名、不替换。

### 运行身份

| 项目 | 值 |
| --- | --- |
| 事件类型 | `workflow_dispatch`，发起人为仓库所有者 |
| 运行编号、次数与日期 | 51730490993，第 1 次，2026-12-25（身份作业 05:16:03 UTC 开始，验收作业 05:51:59 UTC 完成） |
| 运行引用与提交 | `refs/heads/main` `75d34b1c14a9c3c43c84524f5b6d2b05ba0c53e6` |
| 工作流路径与引用 | `kitdine/agent-deck/.github/workflows/sparkle-update-acceptance.yml@refs/heads/main` |
| 工作流提交 | `75d34b1c14a9c3c43c84524f5b6d2b05ba0c53e6` |
| 场景参数 | `all` |

### 候选身份

| 项目 | 值 |
| --- | --- |
| 输入的 `target_sha` | `75d34b1c14a9c3c43c84524f5b6d2b05ba0c53e6` |
| 检出后 `git rev-parse HEAD` | `75d34b1c14a9c3c43c84524f5b6d2b05ba0c53e6` |
| 所在分支 | `main` |
| 关联的 PR | #160 |

### 批准

| 项目 | 值 |
| --- | --- |
| 批准人与批准时间 | 仓库所有者，environment `update-acceptance`，2026-12-25 05:17:59 UTC（部署状态由 waiting 转为 queued 的时刻；身份作业 05:16:14 完成，验收作业 05:23:01 开始） |
| 批准前核对的结论 | 身份作业写出的核对项与上表一致：事件为 `workflow_dispatch`，运行与工作流均为 `main` 上同一提交，候选为该提交、位于 `main`、关联 PR #160，场景 `all` |

### 环境与候选

| 项目 | 值 |
| --- | --- |
| macOS、镜像与 Xcode | 26.7.3（arm64）；macos26 20261215.0569.1；Xcode 26.6（17F113） |
| Sparkle | 2.11.0 |
| 旧版 | 0.11.0，构建号 110099，ZIP SHA-256 `98b2ad702ae5866ed4e4d3c66287ed4687f9ba6991884153f29eadce9ec9a34f`，cdhash `06a5fbb8bf87e70e303eed8b038f2ad98ee59b70` |
| 新版 | 0.11.2，构建号 110299，ZIP SHA-256 `80b23b5ac7e4c6bb5f343baa64fa164cb10069cdb922336f8bee95e0f0e50810`，cdhash `46fbe36bc023849c0849f4725f00716ffa75f9c8`，Widget 扩展 cdhash `da1f98f06974c0081a9d22ebaa5852aeb2fbf6d6` |
| 签名身份的 Team ID | `N2FZ2FNRTU` |
| 证书处理 | 构建后、场景开始前删除证书钥匙串，并断言 `.p12` 不存在；日志中的令牌与证书均被屏蔽 |

### 结果

| 场景 | 结论 | 输入与操作 | 实测值 |
| --- | --- | --- | --- |
| `privacy` | 通过 | 每次都删除 `SULastCheckTime` 使检查到期。先开启自动检查做正向对照，再依次观察：干净首启、第二次启动未作答、询问显示时点击、拒绝后、拒绝后重启、拒绝后点一次再重启、首启询问未弹出时点一次、首启点过后的第二次启动、同意后的定时检查、同意后关闭再重启 | 正向对照 45 秒内 appcast 1、ZIP 0，归到 App 进程。所有零请求窗口各 45 秒，appcast 与 ZIP 均为 0。两次手动检查各只有 1 次 appcast，ZIP 0，自动检查开关分别保持 0 与未作答。同意后定时检查 appcast 1。本场景共 4 次请求，全部是 `GET /appcast.xml`，无查询参数、无 ZIP；请求头只有 Sparkle 标准字段，`User-Agent: AgentDeck/0.11.0 Sparkle/2.11.0`。4 个回环请求全部归到 App，非回环目标 0 |
| `flow` | 通过 | 稍后、跳过、更新服务不可达、后台发现更新、正常替换与重启、开启自动下载后的退出时安装 | 稍后后再检查仍提供同一更新（appcast 1、ZIP 0）；跳过后定时检查不再提示；服务不可达时后台不打扰、手动检查显示错误、旧版不变。菜单项变为「Update Available…」，看到窗口后复原。正常替换 0.11.0 → 0.11.2，旧进程退出、新进程运行，ZIP 1，扩展登记 0.11.2、磁盘扩展为新版。退出时安装 0.11.0 → 0.11.2，不自动重启；首次启动后登记 0.11.2。7 个回环请求归到 App，非回环目标 0 |
| `reject` | 通过 | 两个反例 feed：ZIP 的 EdDSA 签名无效；ZIP 签名有效但内部代码签名损坏 | 两者都完整下载，在解包后的签名校验阶段被拒（依据分别为公钥与签名不符、代码签名损坏），版本保持 0.11.0，旧版签名未变且有效。非回环目标 0 |
| `failure` | 通过 | 以 `chflags uchg` 阻止替换，随后解除并再次更新 | 失败于「Failed to finalize installation」，EPERM，版本保持 0.11.0；再次更新成功到 0.11.2。非回环目标 0 |
| `authorization` | 通过 | 安装包改为 root 归属；先不放行授权项，再放行两个授权项 | 各阶段见下表。非回环目标 0 |
| `schema` | 通过 | 一次性状态目录中旧版建备份，模拟把核心 schema 提升到 42 | 旧版支持 41，返回 `schema_ahead`；按手册备份恢复到空目录后可读。这是模拟提升，不证明数据可降级。本场景不启动 App、不对出站作结论 |
| `a7` | 未执行 | — | GT4-impl 未成立：候选缺少 H1 统一退出路径（`applicationShouldTerminate`）与 T4 交接模拟（`scripts/test-resident.sh handoff`） |

`authorization` 各阶段：

| 阶段 | 结果 | 失败分类 |
| --- | --- | --- |
| root 归属后身份读取与独立签名验证 | 0.11.0、构建号 110099、团队 `N2FZ2FNRTU`、归属 `0:0`，签名验证退出 0；169 项均可访问 | 无 |
| 需要授权且不允许弹框 | ZIP 完整下载后停在已下载未安装；未出现系统域任务与新的 SecurityAgent；安装前观察 30 秒、退出后 20 秒，版本 0.11.0、归属 `0:0` | 按预期不安装 |
| 放行两个授权项后安装 | 系统域任务 `com.kitdine.agentdeck-sparkle-updater` 与 root 安装器为同一进程（Sparkle `Autoupdate`）；替换为 0.11.2，归属 `0:0`，签名有效 | 无 |
| 授权项恢复 | `com.kitdine.agentdeck.sparkle2-auth` 与 `com.apple.ServiceManagement.daemons.modify` 在场景内恢复；工作流兜底恢复步骤没有发现待恢复记录 | 无 |

### 取证与出站

- 归属对照：前台 URLSession 助手解析一次性域名，匹配查询 2 条，都由 `/usr/sbin/mDNSResponder` 出站且 eproc 指向助手 PID，2/2 成立。逐包记录中每行的发送者、方向、路径与归属都合格。
- 七次抓包收尾 2.09–2.14 秒，退出 0，内核丢包 0。
- 五个抓包场景中 App 及其子进程的非回环目标都是 0。代理报文的 eproc 没有指向 AgentDeck、Sparkle `Autoupdate` 或 `Updater`。
- 须人工判读：188 条（privacy 55、flow 42、reject 30、failure 31、authorization 30），按已批准的判据和人工旁证，没有发现与 App 有关的外联证据。以下归类不是对原始发起方的直接证明：

| 场景 | 类别 | 目标 | 查询名 | 条数 | 判读 |
| --- | --- | --- | --- | --- | --- |
| 全部五个 | mDNS 组播，eproc 指向 mDNSResponder 自身 | 224.0.0.251:5353、ff02::fb:5353 | `_apple-mobdev2._tcp.local.` | 168 | 设备网络配对的服务浏览，每个场景都在 `xcodebuild` 启动后、App 启动前出现，约 13 秒后重复；只在本地链路 |
| `privacy` | 同上 | 同上 | 打印机、扫描仪、AirPort、配对设备等 `_tcp.local.` 服务 | 6 | 周期性系统浏览，run 51607051602 的同一时段也出现过 |
| `privacy`、`failure` | 单播 DNS，无 eproc | 本地解析器 :53 | `lb._dns-sd._udp.0.64.168.192.in-addr.arpa.` | 2 | mDNSResponder 自己查询子网的推荐浏览域 |
| `privacy` | 单播 DNS，无 eproc | 本地解析器 :53 | `mask.apple-dns.net.` | 1 | iCloud 私密中继配置 |
| `privacy` | 单播 DNS，eproc 指向自身 | 本地解析器 :53 | `configuration.g.aaplimg.com.`、`valid.apple.com.`、`valid-apple.g.aaplimg.com.` | 5 | Apple 配置与证书吊销域名，与系统更新检查在同一秒段 |
| `flow` | 单播 DNS，eproc 指向自身 | 本地解析器 :53 | `amp-api.media.apple.com.`、`e3925.dscg.akamaiedge.net.`、`assets-mercury.mzstatic.com.`、`assets-mercury.v.aaplimg.com.` | 6 | 紧跟 amsengagementd 的 Apple Media Services 查询，约 9 分钟一次的系统任务，不随 App 每次启动出现 |

- eproc 指向代理自身的按系统流量处理并列入人工判读，用户已于 2026-12-25 UTC 接受。此前文档中写作主控裁定的措辞随 `a7` 的改动一并更新。
- privacy 05:34:09–05:35:15 有 4,055 条 `nsurlsessiond` → 17.0.0.0/8:443、无 eproc 的系统自身流量。
  - **来源：** 系统级进程占 3,860 条，与 softwareupdated、mobileassetd 的更新与资产目录查询同时；用户级进程占 195 条，与 cloudd、CloudTelemetryService、amsaccountsd 的查询重叠。
  - **与 App 的关系：** 这段时间 App 没有任何回环请求，App 源码没有 URLSession，Sparkle 使用前台会话；三次无 App 的演练静置窗口都出现同样形态。据此判断与 App 和 Sparkle 无关。
  - **性质：** 这是旁证排除，属于用户批准时已知的盲点，不是抓包直接证明。
- 统一日志取证边界都有记录。第二次 Widget 刷新诊断的末次日志查询在截止时刻超时，只写入诊断字段，不影响判定。

### 扩展登记

| 时点 | 查询退出码 | 结果 |
| --- | --- | --- |
| 退出安装替换前 | 0，stderr 为空 | 0.11.0，安装路径，1 条 |
| 退出安装后、首次启动前 | 0，stderr 为空 | 无登记。按 2026-12-24 用户批准放行；磁盘扩展为新版 |
| 退出安装后首次启动 | 0，stderr 为空 | 0.11.2，安装路径，1 条 |

### 截图核对

9 张截图逐张核对，没有外观异常：

- 首启询问：自动下载默认不勾。
- 更新窗口：发布说明内嵌，没有外链。
- 服务不可达与两类签名拒绝：均为 Sparkle 标准错误框。
- 状态栏菜单：后台发现更新时显示「Update Available…」，窗口出现后复原为「Check for Updates…」。
- 「Ready to Install」进度窗。
- 设置「General」页的「App Updates」组：两个开关、版本与上次检查时间、「Check for Updates…」按钮，样式与同页其它组一致。

### 未实测的部分

| 编号 | 未实测的部分 | 替代依据 |
| --- | --- | --- |
| N1 | 无；候选未公证，公证由发布工作流核对 | 两个候选以 Developer ID 签名并实际完成替换 |
| N2 | 更新后 Widget 刷新未在自动验收中验证。退出时安装后到再次打开 App 之前可能暂时没有新版扩展登记，未验证旧组件是否照常显示 | `AgentDeckWidgetTests/WidgetTimelineTests` 覆盖新版读取旧快照；`flow` 核对扩展登记与新版扩展。本次两次刷新诊断都是 negative：客户端 7 次重载请求，chronod 7 条均为忽略记录，正式签名构建在零实例 runner 上同样没有处理记录 |
| N3 | 系统授权弹框的显示、输入密码与点取消 | `authorization` 两条路径；取消以 Sparkle 源码为依据：返回「已取消」，不提交安装任务 |
| N4 | 整机断网 | `flow` 以回环更新服务不可达代替 |
| N5 | 真实更新中命中路径缺失窗口 | T4 交接模拟与 `a7`。**本次未执行，替代依据尚未成立** |

### 评审

- 方式：Claude `claude-opus-5-5`，独立核对。不采信运行摘要，用 artifact 原始文件、运行日志、GitHub 批准与部署记录、仓库源码逐场景核对，并逐张查看截图。
- 评分：9.4/10。扣分原因：`a7` 未执行，且 N5 的替代依据依赖它；`nsurlsessiond` 大流量只能由旁证排除。

### 残余风险与限制

- `a7` 未执行，N5 的替代依据未成立。T4 的 H1 统一退出路径与交接模拟进入装配候选后，须对该装配候选的精确提交再跑一次真实验收并补 `a7`。
- 发版说明尚须写明两项：「更新后需要打开一次 App」，以及「更新后的小组件刷新未在自动验收中验证」。
- 系统代理盲点不变：App 只解析域名而不连接、App 经系统代理访问 Apple 自身服务，抓包都无法区分；本次相关流量由旁证排除。
- 运行摘要与 artifact 只保留 30 天，本记录已写入判定所需的全部事实。

本轮确认六个执行场景通过；`a7` 未执行，装配候选尚未验收，任务 8 门禁不能关闭。

Verdict: PASS
Completion gate: NOT_VERIFIED
