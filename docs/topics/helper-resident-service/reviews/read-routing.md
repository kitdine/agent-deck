---
status: active
topic: helper-resident-service
subject: read-routing
---

# 任务 5 读路由评审

## Round 1 — 2026-12-29

### 📋 任务评审

📊 综合评分 80/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

对象为 `t3/helper-resident-service-design` 的 HEAD `ec7896448ce3dee89ce9b6e2af3d477874a4ad67` 加五个路径的未提交改动：`apps/macos/AgentDeck.xcodeproj/project.pbxproj`、`AgentDeckShared/EmbeddedHelperRunner.swift`、`AgentDeckShared/ResidentHelperSession.swift`、`AgentDeckTests/EmbeddedHelperRunnerTests.swift` 与新增的 `AgentDeckTests/ResidentReadRoutingTests.swift`。这五个路径含新增文件的差异指纹为 `3c6cf7101a29fd52b6faa7ff141be4994c1f20c4`，起止一致。评审期间同一工作树里任务 3 的 Go 修复有变动，不在本次范围，也未进入验证。实现由 Codex Sol 完成。评审者为 Claude Opus 5.6 的独立冷会话，只读。方法是静态审阅路由层与会话层，运行 SwiftPM 定向测试，用真实 Go helper 做读取探针，并做七个变异。按用户要求，本机不构建、不登记 App，Xcode 下的原生执行留给 GitHub 托管 CI。

#### 🔴 必须修复的问题

- `T4-T5-R1-F1`（P2）`EmbeddedHelperRunner.swift` 的常驻路径另写了 `isolatedStateRoot`，不经 `NativeOwnershipSession.resolve` 的排队。开关打开且隔离根为旧 schema 时，启动恢复与 bootstrap 各触发一次 `state migrate`，升级预算也从 900 秒缩到读取剩余的不足 30 秒。探针实测开关打开时同时有 2 个升级，关闭时为 1 个。第二次升级报忙与超时回滚两步由源码推得，未用真实大库重放。修法是先经 `ownershipSession.resolve` 完成定位与升级，再核对隔离条件，读取截止从升级完成后起算。
- `T4-T5-R1-F2`（P2）并发读承担了别的请求的失败。排队中的读取随前一个读取一起得到 `timedOut`；旧子进程回收期间到达的读取得到 `.retiring` 并被原样抛出。两种情况都没有执行自己的有限回退，探针均已复现。修法是等回收完成后用自己的剩余预算走一次有限读取，`pairingChanged` 与 `stopped` 仍失败关闭。

#### 🟡 建议改进

- `T4-T5-R1-F3`（P3）一个读取在执行、一个 Widget 批读在排队时，用户最新视图的读取收到 `.cancelled`，控制器转为空闲，界面保留旧数据且没有失败提示。现有用例 `testFullQueueUsesFiniteOnlyForRequiredReads` 把这一行为固定成了预期。
- `T4-T5-R1-F4`（P3）三处守卫没有测试保护：HOME 必须在 `/tmp` 下、真实 stderr 的归属拒绝分类、读到数据后的路径复核。三个对应变异同时放入后 13 项专项测试仍全部通过。
- `T4-T5-R1-F5`（P3）任务节点名的独立命令被 `scripts/test-resident-xcode.sh` 的白名单拒绝。该脚本属于任务 4，本候选不改；关闭任务前要对齐白名单或任务节，并在托管结果里逐一核对专项方法全部通过。

#### 🟢 优点

- 三类读都经常驻只读子进程路由，写入、扫描与结算不经它。默认关闭时与 HEAD 等价，发行构建只设环境变量不会打开开关。
- 真实 Go helper 连续五次读取只启动一个子进程，停止后没有残留进程或描述符。
- 基线同步时 `scripts/check-release-preflight-workflows.rb` 的冲突解法保留了发布预检的既有约束和任务 4 的托管环境绑定检查，单独结论为通过。

#### 📝 总结

SwiftPM 定向 121 项通过，任务 4 的 16 项专项复跑通过，七个变异中四个被击杀。一项宿主夹具用例在本机被排除，理由成立，它在托管 CI 上仍会执行。Xcode 构建下专项测试的执行与内嵌件的原生握手尚无证据。五项发现全部进入修复。

## Round 2 — 2026-12-29

### 🔄 读路由修复复评

📊 综合评分 94/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

对象为 HEAD `ec7896448ce3dee89ce9b6e2af3d477874a4ad67` 加五个路径的未提交修复，相对 HEAD +1340/−129，范围差异指纹 `ecf9b92f9d8be6b12295d83e7e7b90e534eb4adc`，起止一致。修复由 Codex GPT-6.3 Astra high 的新冷会话完成。评审者为 Antigravity Gemini 4 Neon high 的独立冷会话，只读，在独立副本中运行。

#### 🔴 发现状态

- `T4-T5-R1-F1` closed: 升级经共享的归属解析串行执行一次，使用 900 秒预算，读取截止在升级之后起算，回退路径不再启动新迁移。
- `T4-T5-R1-F2` closed: 在途、排队与回收期间到达的读取各按自己的截止和取消状态结算。配对丢失与停止时全部失败关闭，不回退。
- `T4-T5-R1-F3` closed: 队列已满时最新视图转入一次有限读取。生产中最新视图只由单个界面任务驱动，不会形成无界并发，也不绕过代际校验。
- `T4-T5-R1-F4` closed: 临时根前缀守卫、真实 stderr 拒绝分类、数据交付前的路径复查均有行为级测试。
- `T4-T5-R1-F5` open: 独立脚本的白名单仍不接受 `ResidentReadRoutingTests`。作者清单与该类的 20 个用例一一对应。白名单属于任务 4 的脚本，交任务 4 对齐。

#### 🟡 新发现

- `T4-T5-R2-F1`（P3）回退路径禁止新迁移的守卫没有测试覆盖，去掉后既有测试全部通过。评审的独立探针证实守卫本身有效。
- `T4-T5-R2-F2`（P3）传输回收期间把失败升级为配对变更、以及覆盖在途交付的两处守卫没有测试覆盖。评审的独立探针证实守卫本身有效。

#### 🟢 点名验证

SwiftPM 定向 128 项通过，其中 `ResidentReadRoutingTests` 20 项。评审的 8 个变异中 4 个被具体断言击杀，1 个判为等价，3 个存活并记为上述两项。6 个对抗探针全部通过。

#### 📝 总结

代码修复通过复评。两项 P3 与 F5 进入修复。原生 XCTest 宿主、需要原生夹具的一项、与真实 Go helper 的联调均未在本机验证，由托管 CI 证明；关闭任务前须在托管结果中逐一核对 20 个用例。

## Round 3 — 2026-12-29

### 📋 第二轮修复增量复评

📊 综合评分 82/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

对象为五个路径的未提交改动，范围指纹 `8341243b019576fad02b3988e248199ef4698b7a`，起止一致。评审期间同一工作树的任务 3 提交使 HEAD 从 `ec7896448ce3dee89ce9b6e2af3d477874a4ad67` 变为 `a6c2a0255113fe2e75f51fc63764977dd90c9f3d`，未触及本任务路径。相对上一轮只有 `ResidentReadRoutingTests.swift` 由 20 个用例增至 32 个。评审者为 Antigravity Gemini 4 Neon，作者为 Codex Astra。方法是 SwiftPM 定向基线与 13 个变异。本机不构建 App，原生 XCTest 宿主留给托管 CI。

`T4-T5-R2-F1` 与 `T4-T5-R2-F2` 关闭：上轮三个存活变异均被具体断言击杀。SwiftPM 定向 140/140 通过，其中路由类 32。抽查作者 7 个变异全部击杀。

#### 🔴 必须修复的问题

- `T4-T5-R3-F1`（P2）`ResidentHelperSession.swift` 的 `ResidentChild.init` 没有注册 `setRegistrationHandler`，`waitForExit()` 也不主动回收。子进程在同步回收与退出事件源完成注册之间退出时，退出通知不再投递，`waitForExit()` 无限等待，会话卡在 `retiring`。本轮全类运行中现场复现：`testRealStderrRefusalClosesWithoutFiniteFallback` 启动的子进程成为僵尸，测试进程挂起 21 分 28 秒。生产中快速拒绝归属后退出的真实 Helper 走同一路径，会锁死后续读取与退出排空。

#### 🟡 建议改进

- `T4-T5-R3-F2`（P3）`EmbeddedHelperRunner.swift` 把 `deadline_exceeded` 拒绝映射为超时的分支没有测试，对应变异存活。
- `T4-T5-R3-F3`（P3）回退有限读前后的两次路径复核没有测试，两个对应变异存活。
- `T4-T5-R3-F4`（P3）`testExpiredFallbackLocationCannotReportAnEmptyRootInstead` 依赖 2 秒墙钟超时与 3 秒睡眠，高负载下可能偶发失败。

#### 未验证

原生 XCTest 宿主与托管 CI 下 32 个用例的发现与运行、`testNativeHelperAndGoReceiptDriverShareOwnershipLock`、真实内嵌 Helper、任务 4 的独立入口白名单。

## Round 4 — 2026-12-29

### 📋 第三轮修复增量复评

📊 综合评分 78/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

对象为五个路径的未提交改动，范围指纹 `151fc7b63e93ca69031c22032fddcd40b9bef5e5`，HEAD `a6c2a0255113fe2e75f51fc63764977dd90c9f3d`，起止一致。路由类由 32 个用例增至 37 个。评审者为 Antigravity Gemini 4 Neon，作者为 Codex Astra。方法是 SwiftPM 定向基线、6 个定向变异、真实快退子进程压力探针，以及在任务 4 的 `routing-run` 沙箱规则内运行 SwiftPM 产出的测试包。本机不构建 App，原生 XCTest 宿主留给托管 CI。

`T4-T5-R3-F2`、`T4-T5-R3-F3`、`T4-T5-R3-F4` 关闭：对应变异均被具体断言击杀，过期回退用例改用注入时钟，新增用例没有墙钟依赖。夹具不再使用原子写入与系统临时目录，任务 4 入口动态推导出 37 个用例。SwiftPM 定向 145/145 通过，其中路由类 37。

#### 🔴 必须修复的问题

- `T4-T5-R3-F1`（P2）仍未关闭。上轮补的 `setRegistrationHandler` 与 `waitForExit()` 内主动回收没有根治。每批 16 个并发、共 400 个立即退出的真实 `/bin/sh` 子进程经 `ResidentProcess.spawn` 与 `waitForExit()`，修复前后各有一个子进程成为僵尸且 `waitForExit()` 不返回。评审判断的原因是子进程在两次同步回收之后、进程事件源向内核登记之前退出时，登记失败且两个处理器都不触发；作者的单测把事件源挂在存活进程上，覆盖不到这个窗口。建议改为专用线程阻塞 `waitid(P_PID, …, WEXITED | WNOWAIT)`，返回后在锁内做唯一一次 `waitpid` 并在锁外恢复等待者。
- `T4-T5-R4-F1`（P2，新增）`ResidentReadRoutingTests.swift` 的 `makeFixture()` 在没有 `AGENTDECK_RESIDENT_XCTEST_ROOT` 时取 `AGENTDECK_TEST_HOME` 上级目录下的 `tmp` 并直接 `mkdtemp`，不创建缺失的 `tmp`。`scripts/test-macos-app.sh` 只创建 `$test_root/home`，并且会运行路由类，因此该入口下 37 个用例中调用夹具的 34 个都会在 `XCTUnwrap(mkdtemp(...))` 处失败。评审用相同环境变量在 SwiftPM 下复现。

#### 未验证

原生 `xcodebuild` 构建与托管 CI 下 37 个用例的发现与运行、`testNativeHelperAndGoReceiptDriverShareOwnershipLock`、真实内嵌 Helper 联调、任务 4 的 16 项会话专项。

## Round 5 — 2026-12-29

### 📋 第四轮修复增量复评

📊 综合评分 96/100

Verdict: PASS
Completion gate: NOT_VERIFIED

对象为五个路径的未提交改动，范围指纹 `872f6e89b3809099bfa886c9412305c4901581e1`，HEAD `a6c2a0255113fe2e75f51fc63764977dd90c9f3d`，起止一致。任务 4 的五个脚本指纹 `e172732fd4c5d1aae597fabe03a456bb12ae113c` 未被改动。评审者为 Antigravity Gemini 4 Neon，作者为 Codex Astra。方法是 SwiftPM 定向基线、7 个变异、两套真实快退子进程压力探针，以及在任务 4 的 `routing-run` 沙箱规则内运行 SwiftPM 产出的测试包。本机不构建 App。

`T4-T5-R3-F1` 关闭。作者实测的根因与上一轮评审的归因不同：登记与退出回调都触发时，旧实现仍依赖有限次非阻塞检查恰好落在可回收时刻。修复移除进程事件源，每个子进程一条线程阻塞等待退出且不消耗退出状态，返回后在与发信号共用的锁内做唯一一次回收并清空进程号。评审确认没有残留窗口、没有双重回收、不会向被复用的进程号发信号，线程只单向持有子进程对象。把修复换回事件源后，正式回归用例与评审的 400 子进程探针都挂起失败；修复后探针通过，正式用例在基线、只有 `home` 的本地环境、真实沙箱三种环境下各自通过，合计 5,200 个真实子进程没有挂起或僵尸。

`T4-T5-R4-F1` 关闭。夹具先确认根位于 `/private/tmp/` 下、物理路径一致且属于本用户，`tmp` 缺失时才创建并接受已存在，之后再核验它是本用户的真实目录。只有 `home`、没有 `tmp`、不设专用根的环境下 37/37 通过；任务 4 的沙箱规则下 37/37 通过。

第三轮已关闭的三项保持关闭。没有新发现。SwiftPM 定向 145/145 通过。5 个变异被具体断言击杀；去掉不消耗退出状态的标志、去掉中断重试这两个变异存活，评审判断它们保护的是黑盒单测无法注入的内核时序，不计为缺陷。

#### 未验证

原生 `xcodebuild` 构建与托管 CI、`testNativeHelperAndGoReceiptDriverShareOwnershipLock`、真实内嵌 Helper 联调、任务 4 的 16 项会话专项。关闭任务前须在托管结果中核对 37 个路由用例逐一通过。

## Round 6 — 2026-12-29

### 📋 停止态子进程死锁修复与 T7 合入增量复评

📊 综合评分 97/100

Verdict: PASS
Completion gate: VERIFIED

对象为 HEAD `2417e6661cbe4b30aebb1a3f53c9960673b7ecde` 之上五个路径的未提交改动，全量差异 SHA-256 `5d1cd5310c67a297bc0d9df2014e019bf663705007ca9c110ed6f65c15f8e485`，起止一致；其后分两次提交为 `c8c776b4`（死锁修复，作者 Codex Sol）与 `c5a43b75`（合入评审发现修复，作者 Claude Opus），两次提交相对 `2417e666` 的合并差异与评审对象的 SHA-256 相同。评审者为 Antigravity Gemini 4 Neon。方法是 Go 定向与整包、SwiftPM 定向、8 个变异、一个独立的 `waitid` 机理探针，以及三项回归用例顺序复跑 60 轮。本机不构建 App。

本轮之前，T7 分支 `562bb071` 合入本 topic（合并提交 `b7409c13`）。合并结果的独立评审给出 PASS 94 分并留下四项 P3（F1–F4）；修复这四项时作者在任务 5 的既有代码里发现 `T4-T5-R6-F1`。本轮一并复评。

`T4-T5-R6-F1` 关闭。第五轮的回收线程在持锁状态下阻塞等待，子进程被停止而非退出时，关闭流程拿不到锁，也就无法强杀它。修复改为锁外以不消耗状态的方式等待退出，锁内只做非阻塞的状态消费，并且只把正常退出、被信号终止、转储三种结果认作终态，同一把锁内清空进程号。评审用独立探针确认：挂起启动与运行中被停止两种情形下，等待调用都会因停止态返回；消费后不忙等，继续信号不误唤醒，强杀后能正常回收。停止、继续、退出交替，回收与强杀并发，进程号复用窗口与中断重试都没有发现漏洞，第五轮关闭的性质保持。撤回修复、把停止态算作终态、把强杀降级为终止信号这三个变异都在 3 秒有界断言处失败，没有挂死或残留子进程。三项回归用例 60 轮共 180 次全部通过。

合入评审的四项 P3 全部关闭。F1：架构文档补记了 `serving` 的可选 `request_id` 与 `hello.build` 的配对边界，评审逐条对照源码一致。F2：作者更正了上一轮的判断，既有用例本来就能抓住归属拒绝分支；新增用例补齐额度区与价格时效两处校验后变化的守卫，覆盖升级与撤回、常驻与有限共 8 个子用例，对应两个变异各击杀 4 个。F3：省略 `request_id` 的命中用例击杀对应变异。F4：额度应答只认自己的请求，匹配、错配、缺失三种情形都有断言，对应变异被击杀。测试辅助 `proofServingContext` 使用仓库既有的 1 分钟测试预算，评审判断它只消除高负载下的启动预算噪声，没有掩盖产品问题。

Go 侧 `internal/desktop` 整包 184 项通过，race 定向 30 项通过且无数据竞争，`cmd/agentdeck` 定向 25 项通过，4 个变异全部击杀。SwiftPM 定向 166/166 通过，4 个变异全部击杀。

#### 遗留

`T4-T5-R6-R1`（P3，结构整理，不改变行为）：等待失败这一异常分支里的强杀与清空进程号可以并入第一次加锁。随任务 6 的首步处理，由任务 6 的评审覆盖。

#### 未验证

原生 `xcodebuild` 构建与托管 CI、被 `Package.swift` 排除的 `ResidentHelperSessionTests`、`testNativeHelperAndGoReceiptDriverShareOwnershipLock`、真实内嵌 Helper 联调。

### 证据收口

「未验证」里的原生构建与托管 CI 由托管 macOS CI 给出。分支在提交 `704dc3beb59a929bbf1cc419cdf11885f963b202` 上的运行 52964248264 全部作业通过。`desktop` 作业 164006661271 的 `routing` 阶段及其解析阶段退出码为 0，`ResidentReadRoutingTests` 由该阶段逐方法核对；`resident`、`ordinary`、`restart1` 和 `restart2` 阶段同样通过。

该提交在本轮复评之后还包含任务 6 的改动和对 main 的合并，由 [refresh-intent](refresh-intent.md) 的评审覆盖。真实内嵌 Helper 在隔离流程之外的联调没有验证，留给装配候选上的联合验收。

证据门禁查询结果为 `VERIFIED`，评审与 L3 两项各有一条通过记录，内容状态摘要 `e8122a89d47cfc6bfa56c0552c6ef4c9468340f340d263b5eab0016b8a7928b0`。
