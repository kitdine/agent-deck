---
status: active
topic: helper-resident-service
subject: refresh-intent
---

# 任务 6 刷新意图评审

## Round 1 — 2026-12-29

### 📋 任务评审

📊 综合评分 73/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

日期取自评审报告文件修改时间（`2026-12-29`）。对象为 `t3/helper-resident-service-design` 的 HEAD `1523075f8a6a42879918cbc90a6aeef3f6409000` 加 18 个已跟踪改动和 6 个新增路径（未提交），起止全量指纹均为 `a5044feb956272cbc336feb9b4f9c7ba5b7d7bfd`（采用真实索引的临时副本加 `git add -N` 纳入未跟踪文件后的 `git diff HEAD | git hash-object --stdin`）。实现作者为Codex Plus 账号（gpt-6.2-sol，high，初轮开发）与 Claude（claude-opus-5-6，xhigh，接续开发）（经初轮开发与接续开发两阶段，接续阶段包含 13 项更正）。评审者为Codex 主账号（gpt-6.2-sol，high）的独立只读冷上下文会话。方法是逐条核对任务要求、权限表与 T7 兼容约束，在隔离临时 HOME、Go `-overlay`、SwiftPM 源码副本和有界子进程探针上执行定向验证与 6 项独立变异；未改动候选工作树，本机不运行原生 AppKit/Widget Xcode 测试。

#### 🔴 必须修复的问题

- `T4-T6-R5-F1`（P2）未获查询权限的端让真实冲突等待写锁。`internal/quota/query_admission.go:88` 的初检仅判断开关、勾选与来源范围，选中但非 official 的 Codex/Claude 仍计入 `remaining` 并访问其标记；真正的 official 与已观察路线检查延迟至写锁后的 `internal/desktop/desktop.go:389` 与 `424`。当唯一合格的 Codex 查询正阻塞、同时勾选的 Claude 未选 official 时，按钮退化为等待写锁，写锁耗尽时还会用资源忙覆盖已确认的按端结果。独立 Go overlay 复现中，另一测试进程夹住 Codex 且仅 Codex 设 official，按钮 1 秒内未返回且创建了 Claude 标记文件，释放后才返回 Codex busy 与 Claude `not_official`（两假探测计数均为 0）。修法是在试取按端标记前取得只读准入判断，区分获准查询、本地工作与门禁挡住三态并在写锁内复验。-> repaired in candidate，Round 2 确认原 Codex/Claude 场景已修，剩余 Antigravity 路径由 `T4-T6-RR1-F1` 承接。
- `T4-T6-R5-F2`（P2）helper 被强杀后，存活的外部查询失去按端标记。`internal/quota/query_admission.go:215` 设 `O_CLOEXEC`，运行中的 Antigravity 客户端由 `internal/quota/antigravity_exec.go:216` 启动到独立进程组，组清理依赖 Go helper 的取消回调或 `Wait` 后清理。helper 收到 SIGKILL 时清理路径无法执行，内核释放 flock，第二个 helper 可收回写锁并在原客户端仍运行时启动同端查询。有界 Python 进程探针（相同 `O_CLOEXEC` 与独立进程组）3 项有序观察通过：强杀模拟 helper 前共享试取检测到 flock，强杀后立即取得独占锁而受控子进程仍存活（另 3 次 Go 命令/执行器探针停在假客户端启动同步点，不计入复现，该发现由静态核对与内核机制探针支持）。修法是保留描述符隔离并为强杀/崩溃建立有界子进程生命周期保护，覆盖正常取消、强杀后仍运行、退出后可恢复三种情形。-> Round 2 判未关闭，由 `T4-T6-RR1-F2` 承接。
- `T4-T6-R5-F3`（P2）等待另一个归属查询的额度动作无法按本次截止返回。`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:599`（排队在第 604 行，到期检查在第 614 行）在 `busy` 时先进入无取消和截止处理的 continuation 队列，须等前一调用（如 `AgentDeckApp.swift:420` 共享 runner 上的最长 900 秒迁移，第 778 行）归还槽位才发现超期；取消也不能立即移除 waiter；第 665–674 行的归属锁等待仅看 5 秒 `lockWait`，剩余不足 5 秒时也会越过动作截止。独立 SwiftPM 用例（80 ms 截止）复现 250 ms 后迁移仍在而动作未返回，释放后才报 `timedOut`。修法是给排队 waiter 增加独立截止与取消（按唯一 ID 删除且只恢复一次），归属锁等待取两份截止的较早者，保留当前持有者的迁移预算。-> repaired in candidate，Round 2 确认排队与阻塞锁场景已修，剩余取锁成功分支由 `T4-T6-RR1-F3` 承接。

#### 🟡 建议改进

- `T4-T6-R5-F4`（P3）App 在途回归可以在假查询自行结束后才完成。`apps/macos/AgentDeckAppTests/ResidentRefreshActionTests.swift:49` 的假 `agy` 约 10 秒自行结束，第 242–258 行仅凭调用次数断言且 `perform` 等待预算 20 秒（第 306 行），未核对本次明确 busy/skip 及 holder 尚未完成。修法是让假客户端对自主超时报错，在短于 holder 上限的预算内核对本次 gate、holder 仍运行及两端计数，并保留不同端仍可继续的 App 回放。-> repaired in candidate，见 Round 2。
- `T4-T6-R5-F5`（P3）逐端同周期版本和 Widget 来源缺乏联验。`ResidentRefreshActionTests.swift:200` 仅比对数值与观测时间，来源只在菜单栏断言、版本只断言 revision 递增；`apps/macos/AgentDeckWidgetTests/ResidentQuotaProjectionTests.swift:27-43` 对单次人工 section 投影检查，抓不到选错 revision、沿用旧批次或同值换来源。修法是关联菜单栏逐端 delivery 与 Widget 写入回执，读取 Widget 记录时断言来源，并以至少两次可区分发布验证旧批次被替换。-> repaired in candidate，见 Round 2。
- `T4-T6-R5-F6`（P3）本地持锁用例缺 Antigravity 释放前计数及本地意图真实参数。`cmd/agentdeck/quota_resident_test.go:419` 含 Antigravity 的三个本地持锁子项在释放前仅查 Claude 计数；`apps/macos/AgentDeckTests/EmbeddedHelperRunnerTests.swift:330` 核对旧直接调用字面 flag。修法是在四种本地持锁下对各合格端断言释放前为 0、释放后为 1，并为新 intent 路径补真实本地参数断言。-> repaired in candidate，见 Round 2。

#### 🟢 优点与范围核对

- 正常路径下的按端标记顺序（非阻塞共享试取 → 根写锁 → 写锁内独占标记）、T7 任务 12 的 4 项传输与 3 项采样回归、T5 读路由不变性均成立；接续开发的 13 项更正经逐项核查（除 F1–F4 相关点外）方向正确。
- `T4-T5-R6-R1`（`apps/macos/AgentDeckShared/ResidentHelperSession.swift:1158`）：等待失败分支已在首段临界区内强杀并清 PID，备用阻塞 `waitpid` 仍在锁外，三项邻接回归通过，尚缺直接可注入的 `waitid` 失败用例。
- 两项契约裁断建议交主控：其一，`scripts/test-resident-xcode.sh` 白名单仅接任务 4/5 专用套件并明确拒绝 `RefreshIntent`，任务 6 原生验收应改走 CI `make test-macos-app`（Hosted ordinary 三 bundle）；其二，`architecture.md:50` 应明确 App 动作保留来源/身份/截止、helper 按端展开准入的两层分工。

#### 📝 验证与未验证

评分从 100 起，3 项 P2 各扣 7 分、3 项 P3 各扣 2 分。验证覆盖指纹 `a5044feb956272cbc336feb9b4f9c7ba5b7d7bfd`：
- `scripts/run-go-test.sh -p 1 -race -timeout 12m ./cmd/agentdeck ./internal/quota -run TestResidentQuota`：18（含子项 29）通过，0 失败。
- `scripts/run-go-test.sh -p 1 -timeout 15m ./internal/quota`：440（1353）通过，0 失败，3 跳过（peer 入口）。
- `scripts/run-go-test.sh -p 1 -timeout 8m ./cmd/agentdeck` 定向子集：120（263）通过，0 失败，2 跳过；T7 4 项指定传输回归：4（25）通过。
- `swift test -j 1` 定向（`ResidentRefreshIntentTests`、`DesktopRefreshCoordinatorTests`、`DesktopRefreshSchedulerTests` 及 `ResidentReadRoutingTests` 3 项）：129 通过，0 失败（初次尝试含 `EmbeddedHelperRunnerTests` 时因旧测试访问 passwd 真实根而中止并收窄选择器）。
- 静态检查（`git diff --check HEAD`、`plutil -lint`、`gofmt -l`）全部通过；6 项独立变异（G01–G03、S01–S03）均以真实断言失败击杀，无编译失败。
- 未验证：`AgentDeckAppTests/ResidentRefreshActionTests`、菜单栏原生回归、`AgentDeckWidgetTests/ResidentQuotaProjectionTests`、Xcode 三 bundle 与原生归属夹具、Hosted CI、`waitid` 失败注入、全量 Go/Swift。

## Round 2 — 2026-12-29

### 📋 任务复评

📊 综合评分 75/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

日期取自评审报告文件修改时间（`2026-12-29`）。对象为同一 HEAD `1523075f8a6a42879918cbc90a6aeef3f6409000` 加未提交修复（含 9 个新增文件及两处文档草稿与 `architecture.md:66` 进程记录补写），起止全量指纹均为 `63b9bf9ab953fdb74a5165388b721e6c55adbc8b`，起止非文档指纹均为 `0a1abe0f8435df226b4ae36d73c7294d0b00eb65`。修复作者为Claude（claude-opus-5-6，high），复评者为Codex 主账号（gpt-6.2-sol，high）的独立只读冷上下文会话。方法是增量代码核对、同候选 Go/Swift 包回归、3 项独立定向复现、2 项行为变异及 1 项调度压力测试；未改动候选工作树，未触发 CI。

#### 🔴 上轮发现状态

- `T4-T6-R5-F1`：原 Codex 在途、Claude 非 official 的快速返回已修；但到达时冻结权限仅覆盖 Codex/Claude，等待期间设置变更可让旧动作查询 Antigravity，完整按端授权待关闭 `T4-T6-RR1-F1`。
- `T4-T6-R5-F2`：未关闭。单个直接客户端已可经信号取消回收，macOS 已登记直接客户端在强杀后可识别并恢复；但可信 PATH 启动器派生的工作子进程在 SIGTERM 后仍可存活并触发并行探测，见 `T4-T6-RR1-F2`。
- `T4-T6-R5-F3`：原排队动作截止/取消（按 ID continuation）与阻塞归属锁超时已修；但成功取锁分支仍越过动作截止，见 `T4-T6-RR1-F3`。
- `T4-T6-R5-F4` closed（按源码判断关闭，原生执行留 CI）：原生用例须在 8 秒内收到真实 `--manual` busy 并确认旧查询未结束，另新增另一端可继续的 App 用例核对解锁前后计数与两次 gate。
- `T4-T6-R5-F5` closed（按源码判断关闭，原生执行留 CI）：App 逐端对照来源、时间、数值与 `core_epoch`/`revision`/`generation`/`sequence` 回执；Widget 连续两次发布覆写同值换来源与仅换 delivery 并验证删除旧草稿。
- `T4-T6-R5-F6` closed：四类写锁持有者释放前均断言三端计数为 0、释放后各为 1；Swift 经协调器与 runner 断言四类 helper 真实字面 flags。
- `T4-T5-R6-R1`：结构整理仍符合原要求，新增注入 `EINVAL` 的回归用例 `testUnusableWaitKillsAndCollectsTheChild` 覆盖同次强杀、回收与恢复等待者，SwiftPM 定向通过。

#### 🔴 必须修复的问题

- `T4-T6-RR1-F1`（P2）旧按钮在等锁期间取得 Antigravity 查询权限。`internal/desktop/desktop.go:426`、`internal/quota/query_admission.go:98,119`、`cmd/agentdeck/quota.go:714`、`internal/quota/refresh_schedule.go:113` 的预检门禁仅含 Codex、Claude，Antigravity 未选中时不入排除集，取写锁后重读设置即可开启探测并绕过到达时标记检查。独立 Go overlay 用真实 `desktop quota-settings --clients codex,antigravity` 持写锁，先到旧按钮在设置写完后对 Antigravity 发起了 `/quota` 与 `/credits` 假查询。修法是按客户端固化到达时主动权限（含 Antigravity 读取开关与勾选），持锁后复验，保留本地重验。-> repaired in candidate，见 Round 3。
- `T4-T6-RR1-F2`（P2）SIGTERM 回收了 Claude 启动器，查询子进程仍在。`cmd/agentdeck/quota.go:607` 新增信号桥接，但 `internal/quota/claude_identity.go:148` 与 `internal/quota/codex_identity.go:193` 仅杀直接进程且标记仅记直接 PID，可信 PATH shell 启动器退出不等同于工作子进程退出。独立 overlay 对 `desktop quota-refresh --manual` 发 SIGTERM 后启动器退出，下一手动刷新再次启动 Claude usage（注：该复现判据在 Round 3 经核实存在假阳性并已校准）。同项并披露两处边界：(a) 先启动子进程后写记录且忽略写失败，存在登记窗口；(b) 超 50 秒直接忽略仍在运行的遗留进程，与稳定契约 busy/无并行接管要求存在冲突需主控裁决。修法是在进程树边界做取消与回收，修正架构第 66 行表述并处置两处边界。-> Round 3 判部分修复未关闭，剩余超期接管与同动作复用由 `T4-T6-RR2-F1`、`T4-T6-RR2-F2` 承接。
- `T4-T6-RR1-F3`（P2）截止后仍可成功取得归属锁并发第二条定位请求。`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:677,702` 的截止检查仅位于 `while flock(...) != 0` 内，非阻塞 `flock` 立即成功时会跳过检查并发起第二次 `desktop state-location`。独立 SwiftPM 用例（100 ms 截止，首次定位耗时 260 ms 后返回已安装根）复现候选仍取得锁并发起两次定位。修法是在取锁前与取锁成功后均检查绝对截止，超时释放未交接 fd，保留已开始迁移的原预算。-> repaired in candidate，见 Round 3。

#### 🟡 建议改进

- `T4-T6-RR1-F4`（P3）进程登记测试依赖很短的假客户端在取样时仍存活。`internal/quota/query_process_darwin_test.go:29` 假客户端写完 PID 即退出，而 `startQueryProcess`（`query_admission.go:292`）仅登记当时仍运行的进程。独立压力覆盖在取进程身份前停顿 100 ms，`refresh` 出现零 PID 或保留上一条已退出命令 PID 而触发原断言。修法是让假客户端等待有界同步点，存活时核对登记再放行。-> repaired in candidate，见 Round 3。
- `T4-T6-RR1-F5`（P3）新的 `sign-in` 子项单独运行会在夹具准备时失败。`query_process_darwin_test.go:30,66` 让兄弟子项共用 PID 目录，`sign-in` 准备时试图删除 `refresh` 写入的文件；单独运行 `-run '^TestResidentQuotaMarkerNamesEachClientsProcess$/^sign-in$'` 在未变异候选上直接报文件不存在失败。修法是为各子项独立分配 PID 输出路径。-> repaired in candidate，见 Round 3。

#### 🟢 遗留进程判断与文档核对

- macOS `kern.proc.pid` 核对 PID、秒与微秒启动时间（独立用例证实同一秒差 1 微秒可区分）并排除僵尸；非 macOS 固定返回 false，与文档一致。
- 原生验证改走精确候选 Hosted ordinary CI 及工程登记/防过滤规则核对准确；App/helper 两层分工符合稳定契约，架构第 66 行关于信号回收与超 50 秒处理须随 F2 修复同步更新。

#### 📝 验证与未验证

评分从 100 起，3 项 P2 各扣 7 分、2 项 P3 各扣 2 分。验证覆盖全量指纹 `63b9bf9ab953fdb74a5165388b721e6c55adbc8b`（非文档 `0a1abe0f8435df226b4ae36d73c7294d0b00eb65`）：
- `./internal/quota` 整包：442（1358）通过，0 失败，3 跳过；`./internal/desktop` 整包：184（399）通过，0 失败，2 跳过；`./cmd/agentdeck` 定向子集：123（268）通过，0 失败，2 跳过；T7 4 项传输与 3 项采样均通过。
- 定向 `-race`（`./cmd/agentdeck` 与 `./internal/quota` 共 27 顶层 / 43 含子项）：全部通过，零数据竞争。
- `swift test -j 1` 定向：候选 18 项（14 意图 + 4 读路由收割）全过，独立超时复现按预期失败（2 条断言）。
- 静态检查（`plutil -lint`、`check-docs.py`、临时索引 `git diff --check HEAD`）通过；2 项独立行为变异均以 `--- FAIL` 击杀；1 项 100 ms 调度压力覆盖稳定复现 `RR1-F4`。
- 未验证：Hosted CI 与原生 AppKit/Widget/Xcode 目标、真实客户端、系统时钟变更、非 macOS 实跑、全仓全量与整包长 race。

## Round 3 — 2026-12-29

### 📋 任务复评

📊 综合评分 76/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

日期取自评审报告文件修改时间（`2026-12-29`）。对象为同一 HEAD `1523075f8a6a42879918cbc90a6aeef3f6409000` 加未提交修复，起止全量指纹均为 `1b7daf6f5350c73f31874ad40efd403b1767da1a`，起止非文档指纹均为 `3dfd10f3e768005d5713e6f5734b9ca47c63db7d`。本轮修复纳入了用户对超预算遗留进程的决定「先结束遗留进程再查」。修复作者为Claude（claude-opus-5-6，high），复评者为Codex 主账号（gpt-6.2-sol，high）的独立只读冷上下文会话。方法是增量代码核对、Go/Swift 包回归与定向 race、独立负例复现；未改动候选工作树，未触发 CI。

#### 🔴 上轮发现状态

- `T4-T6-RR1-F1` closed：到达门禁已包含 Antigravity 的开关、勾选与路线并按客户端保存主动拒绝，持锁后重验，上轮原始复现通过。
- `T4-T6-RR1-F2` 部分修复，未关闭：常规 SIGTERM 下启动器与工作进程一并回收，先登记组长身份再启动客户端封住了登记窗口；上轮 SIGTERM 复现经核实存在假阳性（把未写自然退出文件等同于仍存活），校准为在第二次启动时直接检查旧 PID 存活后通过。满预算遗留清理与同动作复用分支仍留存 `T4-T6-RR2-F1` 与 `T4-T6-RR2-F2`。
- `T4-T6-RR1-F3` closed：取归属锁前、失败轮询、成功后及移交 fd 前均检查动作截止，排队取消与迁移预算保持；上轮独立复现通过。
- `T4-T6-RR1-F4` closed：假客户端写出握手后等待独立放行，测试在进程存活时核对登记与进程组，再确认退出后清除。
- `T4-T6-RR1-F5` closed：各子项局部建立独立 PID 目录与同步信号，`sign-in` 单独运行通过（1 顶层 / 2 含子项）。

#### 🔴 必须修复的问题

- `T4-T6-RR2-F1`（P1）超期清理按已过时的进程表给裸 PID 发 SIGKILL。`internal/quota/query_process.go:139,173` 从 `kern.proc.pgrp` 取得一次进程快照并核对组长微秒启动时间后，把成员压缩成裸 PID 列表逐个发信号，未保留成员启动证据或内核绑定句柄；成员在快照后离组或退出后 PID 被复用时，信号可能打到原组之外。独立隔离复现让快照返回已验证组长与一成员、成员随后离组，信号替身捕获候选仍向旧 PID 发信号（未向系统进程发信号）。修法是仅通过发送期间身份仍有保证的机制停止查询，无法保住身份时保持 busy 且不发信号。-> repaired in candidate，见 Round 4。
- `T4-T6-RR2-F2`（P2）同次动作的下一条命令可覆盖尚未排空的活动组。`internal/quota/query_process.go:88` 的 `queryGroup.end` 轮询 500 ms 未确认组空时仍回收组长、保留记录，但不把未排空状态传回调用者；复用同一 `quotaQuery` 的下一命令（`antigravity_refresh.go:264` 的版本接用量、用量接 Credits，以及 `refresh_schedule.go:433` 的 Claude 登录接用量）直接覆盖前一组登记。独立测试以真实启动器、受控工作进程与实际标记在信号边界模拟部分收尾，复现第二条命令覆盖登记时第一组工作进程仍存活。修法是传回未排空状态并在复用标记时拒绝覆盖仍活动的前一组。-> repaired in candidate，见 Round 4。

#### 🟡 建议改进

- `T4-T6-RR2-F3`（P3）Antigravity 因遗留查询跳过后仍消耗一次周期。`internal/quota/antigravity_refresh.go:249` 与 `antigravity_schedule.go:51` 在已满 50 秒遗留通过外层检查后，先写入 `usage_attempted_at` 再尝试结束遗留；结束失败跳过却已消耗本周期，违反 `architecture.md:71`。独立复现对遗留清理返回 `EPERM`，未启动任何假客户端但数据库已写入尝试时间。修法是仅在准入并成功结束遗留后再预留尝试，且该写入仍先于新探测。-> repaired in candidate，见 Round 4。

#### 🟢 50 秒边界与文档核对

- 组长与 helper 同时消失而同组成员仍在时，下一动作不核对身份、不发信号并维持 busy 至其退出（`architecture.md:69`），属可接受的安全降级；旧成员自行离组已在第 70 行披露；非 macOS 行为与文档一致。第 66、68、71 行表述须随 `RR2-F1`–`F3` 修复对齐，稳定契约与需求无需弱化。

#### 📝 验证与未验证

评分从 100 起，1 项 P1 扣 15 分、1 项 P2 扣 7 分、1 项 P3 扣 2 分。验证覆盖全量指纹 `1b7daf6f5350c73f31874ad40efd403b1767da1a`（非文档 `3dfd10f3e768005d5713e6f5734b9ca47c63db7d`）：
- `./internal/quota` 整包：446（1381）通过，0 失败，3 跳过；`./internal/desktop` 整包：184（399）通过，0 失败，2 跳过；`./cmd/agentdeck` 定向子集：124（283）通过，0 失败，2 跳过；T7 4 项传输与 3 项采样通过。
- 定向 `-race`（4 组进程组场景，21 含子项）全部通过，零数据竞争；`sign-in` 单独子项通过；`swift test -j 1` 定向 21 项（16 意图 + 4 读路由收割 + 上轮独立截止复现）全过。
- 静态检查（`plutil -lint`、`check-docs.py`、临时索引 `git diff --check HEAD`）通过；三项新发现均有独立 overlay 复现。
- 未验证：Hosted CI 与原生 AppKit/Widget/Xcode 目标、真实客户端、非 macOS 实跑、真实 PID 复用压力、系统时钟调整、整分钟真实时钟回放（沿用作者计时记录）、全仓与整包长 race。

## Round 4 — 2026-12-30

### 📋 任务复评

📊 综合评分 96/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

日期取自评审报告文件修改时间（`2026-12-30`）。对象为同一 HEAD `1523075f8a6a42879918cbc90a6aeef3f6409000` 加未提交修复（含 10 个新文件；本轮增量涉及 13 个文件），起止指纹逐项复算一致：全量指纹 `16668d8ea4fb1f6464955b4887f5a36a883091eb`、非文档指纹 `bb5cc67ab88a44606efb68f503a6fc2cf3a906f6`、仅已跟踪文件指纹 `9541b797db3df33e20879ac1bce57ef2d7b82a36`。该被评审候选后来由主控原样提交为 `7fbaeaebe6efff7e673d11a0eec272a925eb5c68`（提交内容指纹 `16668d8ea4fb1f6464955b4887f5a36a883091eb` 与本轮评审全量指纹一致）。修复作者为Claude（claude-opus-5-6，xhigh），复评者为Antigravity（gemini-4-neon，high）的独立只读冷上下文会话。方法是逐行审读第 3 轮改动的 13 个文件及相关调用链，对照仓库权威与 Go 标准库 `os/exec` 实现，在隔离临时 HOME/TMPDIR 下串行执行整包回归、定向 `-race`、独立 `-overlay` 探针、候选与 `HEAD` 基线 10 次对比计时、7 项自选 `-overlay` 变异及双平台 `go vet`；未改动候选工作树，未触发 CI。

#### 🔴 必须修复的问题

无（P1：0，P2：0，P3：0）。

- `T4-T6-RR2-F1` closed：新 helper 不再向任何裸 PID 发信号。`queryGroupRuns`（`internal/quota/query_process.go:208-224`）仅返回 `(running, identified, err)`，不再暴露成员 PID；`endLeftover`（`query_process.go:244-269`）核实组长 PID 与微秒启动时间且超期后，仅向标记偏移 32 字节处写入 `\nend <PID> <StartedSeconds> <StartedMicros>\n` 并轮询等待组空。组长 `queryLeader`（`query_process_darwin.go:15`）先通过管道收下唯一 `request`，待原 helper 退出（stdin EOF）后仅在 `/usr/bin/pgrep -g $$` 仍见组内其他进程时每秒执行 `/usr/bin/grep -qaxF "$request" "$MARKER" && kill -9 -$$`。独立探针证实 macOS `/usr/bin/pgrep -g $$` 不匹配组长自身、工作进程自然退出后组长自退，且 `kill -9 -$$` 由活着的组长发向自身组号，已离组成员不受影响。正常取消改用 `exec.Command` 解绑 `os/exec` 内部 `Kill`，以 Darwin `kqueue EVFILT_PROC/NOTE_EXIT`（`awaitClientExit`）+ `g.mu` + `g.exited` 保证仅在客户端回收前发信号，以 `g.mu` + `g.ended` 保证仅在组长回收前发 `-leader`。变异 `M2`、`M3` 均被击杀。
- `T4-T6-RR2-F2` closed：`queryGroup.end`（`internal/quota/query_process.go:137-156`）仅在 500 ms 内确认 `!running`（`gone == true`）时调用 `g.query.clear()`，未排空时保留原组记录。`startQueryProcess`（`query_process.go:67-72`）在启动新组长前先调 `group.query.vacant()`（`query_process.go:160-172`），前一组仍有存活成员则拒绝启动、保留登记并记 `errQuotaQueryInFlight`，覆盖 Antigravity 版本接用量、用量接 Credits、Claude 登录接用量三条复用路径。`TestResidentQuotaCommandDoesNotStartBesideThePreviousOne` 及其 `-race` 通过，变异 `M4`、`M5` 均被击杀。（随 `T4-T6-RR2-F1` 与 `T4-T6-RR2-F2` 关闭，`T4-T6-RR1-F2` 与 `T4-T6-R5-F2` 的遗留承接链亦无剩余阻断项。）
- `T4-T6-RR2-F3` closed：Antigravity 周期路径（`internal/quota/antigravity_refresh.go:252-265`、`antigravity_schedule.go:53-86`）先只读调 `antigravityUsageDue(..., false)` 判到期，到期才调 `endCycleLeftover` 结束超期遗留（经 `lockQuotaQuery` 持独占标记而不增加 `Started` 计数，`query_admission.go:396-415`），成功后才 `antigravityUsageDue(..., true)` 复核并写入 `usage_attempted_at`；未到期不碰遗留，预算内未能结束则跳过且不消耗周期。`TestResidentQuotaOverdueAntigravityLeftover` 及其 `-race` 通过，变异 `M6`、`M7`、`M8` 均被击杀。

#### 🟡 建议改进

无。以下专项核查观察已核实并明确记录，均不计为缺陷：

- **组长读取结束请求时跟随被替换的符号链接（不计为缺陷）**：位于 `internal/quota/query_process_darwin.go:15`、`query_process.go:71`、`query_admission.go:351`。技术行为已独立复现成立：`openQuotaQueryMarker`（`query_admission.go:268-285`）使用 `O_NOFOLLOW` 并校验 `S_IFREG`/`0600`/`Uid == euid`/`Nlink == 1`，而 `queryLeader` 为避免继承带 `flock` 的描述符通过 `$MARKER` 路径由 `/usr/bin/grep -qaxF "$request" "$MARKER"` 重开，未设 `O_NOFOLLOW` 或校验 inode；独立探针 `TestRR3OrphanLeaderSymlinkObservation` 将原标记改名并放置指向外部伪造请求文件的符号链接后，普通 helper 拒绝该链接，而孤儿组长跟随链接读到 `$request` 并执行了 `kill -9 -$$`（实测 `worker_alive=false leader_alive=false orig_has_req=false`）。但无真实运行触发路径：`OpenRefreshCore`（`refresh_core.go:23-39`）与 `openCycleRoot`（`query_admission.go:418-430`）均先经 `platform.GuardStateRoot` 校验物理根与 `0700` 本用户目录，仓库无生产路径会替换 `quota-query-*.lock` 为符号链接；触发要求攻击者已拥有 `0700` 状态目录写权限（同 UID 或 root）或伪造目录状态，具备该权限者本即可直接写标记或发 `SIGKILL`，且即便篡改也仅对自身活着的组号发 `kill -9 -$$`，不会误伤无关进程。按评审规则明确标出但不计为缺陷。
- **`unix.Kqueue()` 分配失败边界（不计为缺陷）**：`internal/quota/query_process_darwin.go:38-41` 在 `unix.Kqueue()` 失败（如 `EMFILE`/`ENFILE`）时直接返回 `true` 置 `g.exited = true`，仅在 FD 耗尽且客户端主动离组时放弃直发客户端裸 PID 信号（仍在组内者仍由 `g.kill()` 结束）。短命 quota helper 仅占约二十余 FD 且 Go 运行时自动抬高软限，正常路径无触发条件，属有意失败关闭选择且作者已披露。
- **正常取消与超时有界性及 3 秒测试归因**：核对 Go 标准库 `os/exec/exec.go:945-1015` 确认 `exec.Command` 下 `WaitDelay`（500 ms）仍生效，逃逸后代占管最多等 500 ms 强关管道并返回 `ErrWaitDelay`；独立探针 `TestRR3NormalCancelAndTimeoutBounds` 实测 4 项全过（已离组取消 `553.57µs`、Antigravity/Codex/Claude 300 ms 超时分别 `300.58ms`/`301.37ms`/`301.70ms`）。`TestAntigravityExecutorUsesVersionedShapesAndSanitizedProcess` 相对 `HEAD` 零改动，同机串行 10 次对照中候选 10/10（中位 `0.540s` / 最大 `0.640s`）与 `HEAD` 基线 `query()` 10/10（中位 `0.570s` / 最大 `0.640s`）无延迟回归，其并行高负载下偶发超 3 秒属基线既有紧时限。

#### 📝 验证与未验证

验证覆盖全量指纹 `16668d8ea4fb1f6464955b4887f5a36a883091eb`（非文档 `bb5cc67ab88a44606efb68f503a6fc2cf3a906f6`，已跟踪 `9541b797db3df33e20879ac1bce57ef2d7b82a36`）：
- `scripts/run-go-test.sh -p 1 -timeout 14m ./internal/quota`：顶层 449 / 含子项 1394 通过，0 失败，3 跳过（既有辅助/夹具入口），耗时 8m26s。
- `scripts/run-go-test.sh -p 1 -race -timeout 7m ./internal/quota ./cmd/agentdeck -run '^TestResidentQuota'`：顶层 31 / 含子项 90 通过，0 失败，0 跳过，零数据竞争，耗时 6m49s。
- 独立探针 `^TestRR3`（符号链接观察、工作进程自然退出后组长自退、取消与超时上界 4 子项）全部通过；候选与 `HEAD` 10 次对比计时均 10/10 通过。
- `go vet -mod=vendor ./internal/quota ./cmd/agentdeck`（Darwin 与 `GOOS=linux GOARCH=amd64`）、`scripts/check-docs.py`、`plutil -lint apps/macos/AgentDeck.xcodeproj/project.pbxproj`、临时索引 `git diff --check HEAD` 全部通过；`architecture.md` 相关条目与实现一致。
- 7 项自选 `-overlay` 变异（`M2`–`M8`，覆盖 `RR2-F1`/`F2`/`F3`）均以 `--- FAIL` 击杀且无编译错误；另 `M1-F1-bypass-overdue` 初版因编译错未计入，修正版排队等槽期间主动取消。

完成门禁保持 `NOT_VERIFIED`：尚待评审后的本机 race 运行、精确提交 `7fbaeaebe6efff7e673d11a0eec272a925eb5c68` 上的托管 CI（原生 macOS App/Widget/XCTest 套件）及全量 Go 回归。此外本机未调用真实客户端、未调整系统时钟、未在非 macOS 实跑或构造真实内核 PID 复用/系统崩溃。

承接链的关闭确认（主控依据各轮记录核对）：

- `T4-T5-R6-R1` closed：Round 2 确认结构改动并有 `EINVAL` 注入回归通过。
- `T4-T6-R5-F1` closed：剩余场景由 `T4-T6-RR1-F1` 承接，后者在 Round 3 关闭。
- `T4-T6-R5-F3` closed：剩余场景由 `T4-T6-RR1-F3` 承接，后者在 Round 3 关闭。
- `T4-T6-R5-F2` closed：由 `T4-T6-RR1-F2` 承接，再由 `T4-T6-RR2-F1` 与 `T4-T6-RR2-F2` 承接，二者在本轮关闭。
- `T4-T6-RR1-F2` closed：剩余场景由 `T4-T6-RR2-F1` 与 `T4-T6-RR2-F2` 承接，二者在本轮关闭。
- 第 3 轮复评最初派给 Codex 主账号，该次运行被服务商的内容过滤中断，没有结论；本轮由 Antigravity 冷会话从头完成。

## Round 5 — 2026-12-31

### 📋 合并 main 后的适配评审

📊 综合评分 96/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

评审对象是合并提交 `11245b7cf13dff4b01096a717706ca67786c0f64`（合入 main `21fb5b33`，含刷新按钮修复）之上的未提交候选，指纹 `3ea5224646c8325e526167da93d38bab10d9b85f`。作者为 Claude，评审为 Codex 主账号的独立会话。

#### 结论

- 合并适配准确。main 用 `explicitQuota` 表示按钮授权轮，本专题把同一来源的额度任务放在请求的 `buttonQuota`，协调器改读该字段。按钮的独立派发与防重复保护都保留。
- 上一次托管运行 52940545652 中失败的四个 `ResidentRefreshActionTests` 用例都在旧的通用等待处超时。新等待以本轮数据读取和随后完成的小组件发布为依据，时限、调用次数和回执断言不变。
- `architecture.md` 关于「不跨代排队」与「按钮不折叠」的措辞与实现一致；`tasks.md` 的时钟记录与原始日志相符。

#### 🟡 建议改进

- `HRS-T6M-R1-F1`（P3）：`testRefreshButtonDispatchesAgainWhileWidgetPublicationIsPending` 能发现第二次按下被丢弃，但没有单独断言第二次 `--manual` 在首轮小组件发布放行之前发出。

#### 验证与未验证

167 项托管流程自测、152 项 CI 脚本测试和静态检查通过；两项依赖系统 `make` 的预演测试按约束排除。本机没有编译或运行 Swift。

## Round 6 — 2026-12-31

### 🔄 修复复评

📊 综合评分 99/100

✅ Verdict: PASS
Completion gate: VERIFIED

候选指纹 `16096e978dfdc986bbbd4e299308842a1550c196`，相对上一轮只在指定用例内增加六行。

- `HRS-T6M-R1-F1` closed：用例在解除首轮发布之前先等到第二条 `quota-refresh --manual`，并断言此刻恰为两条。派发若被推迟到放行之后，断言在约 5 秒后失败，用例仍会解除闸门并收尾。原有四条命令顺序、两轮数据和第二份快照的断言都保留。
- 没有新增发现。

#### 证据收口

候选原样提交为 `704dc3beb59a929bbf1cc419cdf11885f963b202`。

- 托管 CI：运行 52964248264 全部作业通过，含 `go_checks`、`verify` 和 Linux race 的 8 个分片。`desktop` 作业 164006661271 各阶段退出码都是 0；普通阶段 1094 项通过、4 项跳过，跳过数与本任务之前相同；两个重启阶段通过。上一次失败的四个用例通过。
- 本机 race：`scripts/run-go-test.sh -p 1 -race -timeout 60m ./cmd/agentdeck ./internal/quota -run '^TestResidentQuota'` 在干净的 `704dc3be` 上退出码 0，顶层 31 项、含子项 90 项通过，没有失败、跳过或数据竞争报告。

没有验证的：真实客户端探测、真实睡眠与系统时钟变化，以及装配候选上的联合验收。

证据门禁查询结果为 `VERIFIED`，评审与 L3 两项各有一条通过记录，内容状态摘要 `e8122a89d47cfc6bfa56c0552c6ef4c9468340f340d263b5eab0016b8a7928b0`。
