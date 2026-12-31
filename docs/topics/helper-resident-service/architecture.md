---
status: active
created: 2026-12-19
updated: 2026-12-31
---

# 桌面运行架构提案

以 `24b081e1ee789595abe661b077a5c3151a28bf27` 为现状。以下按[已决需求 D1–D4](requirements.md)设计。

## 现状与选择

| 代码位置 | 当前约束 | 设计后果 |
| --- | --- | --- |
| apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift 的 FoundationEmbeddedHelperProcess、resolveStateRoot、readServingSnapshot、sessionScopeBatch | run/runLines 各建 Process，先查受保护根，Swift 校验信封、范围和代际 | 复用进程，不跨请求复用已批准身份、连接或数据 |
| cmd/agentdeck/desktop.go 与 internal/desktop/serving_cache.go | wire v2（desktop.go:104）调用 ReadOrBootstrapServingSnapshot。缓存行数不足和读取失败分别以 (false,false)、(true,false) 在内存构建，schema ahead 直接报错。仅 PublishServingSnapshot 传 persist=true，持 serving-snapshot.lock 写临时文件并 Renameat（serving_cache.go:169–226、311–325、577） | 把 Build、BuildToday、doctor 成本和 T2 后续引导演进隔离在有限路径 |
| internal/scanruntime/scanruntime.go 的 Serve、accept、AcquireMaintenance | Serve 在建立 Unix 端点前取 scan.lock，返回才释放。回执校验 StateID、Home、Scope、AppOwned。维护取同一锁 | 不延长 worker 生命周期，不另建扫描端点。终态早于释放，保留 Swift 有界等待 |
| internal/store/store.go、antigravity_proof.go | state.lock 与 scan.lock 分离，证明轮绑定扫描令牌，先于状态锁保留，写完关闭 | 保留原序，不能以持状态锁推断旧连接已关闭 |
| internal/scanruntime/serving.go、WidgetSnapshotPublisher.swift、AppGroupSnapshotStore.swift | 批次与最终发布分离，桌面另行投影 Widget | 进程存活、请求完成、成功发布和 Widget 可见分别计数 |

不把 Serve 变成长驻写服务。那会长期阻挡维护，重新设计 CLI 发现和接管还会增加混版风险。进程内嵌 Go 会改变崩溃隔离和打包边界。由现有 Swift 协调器管理一个可丢弃的只读 Go 子进程，继续直接调用有限 helper 执行 bootstrap、scan、额度、配置、来源修改、引导与其他未列入操作。保留 v1 与私有 v2 流、终态和真实退出一致性，不能将长连接的一帧当成扫描成功。此方案减少部分 exec，不消除 SQLite 并发或每轮归属检查。

## 私有读取通道

App actor 按需启动已配对 bundle 内 helper 的内部入口，固定可执行文件，复用既有签名、安装回执、沙箱与路径校验，禁止 PATH 搜索、脚本与额外 entitlement。用两条匿名管道，子端只继承必要描述符，Swift 父端在所有并发 spawn 路径默认关闭未列出的 FD（POSIX_SPAWN_CLOEXEC_DEFAULT），创建管道即设 FD_CLOEXEC，若不能原子设置则串行保护创建至设置及所有并发启动。只映射指定子端，spawn 后父端立即关闭子端副本，失败关闭全部。兄弟进程不得继承写端或所有权 FD。无可寻址服务或新增监听。管道只限定会话，随机数只防串线，独立调用内部入口也必须经过相同归属检查，不能借入 App 权限。

1. 首轮与每次恢复、每个请求均走现有 resolveStateRoot 和受锁配对复查。真实安装 App 维持既有共享 ownership session 到退出，隔离构建不持长期安装锁。子进程独立从受保护入口解析根，逐次核对物理根及设备、inode、Home 和安装身份。更换或拒绝即废弃会话，禁止回退真实根。只允许既有隔离测试入口注入测试根。
2. 私有 v1 使用四字节大端长度加 UTF-8 JSON。hello/ack 对齐协议、构建标识、随机 session 与根身份摘要。请求携带 session、递增 id、op、限定参数及剩余毫秒，响应原样关联并且只有一次 result/error/cancelled。请求上限 16 KiB，结果沿用各旧输出上限（serving 8 MiB），读长度后先限界再分配。控制帧 cancel(id)、stop 可在执行中读取。独立有界读写泵，stderr 限量排空，仅记录分类、时长和计数。未知字段、越界、错序、重复终态或断帧关闭会话，丢弃未完成结果。
3. 白名单为 session-scope 单次和 batch（原 scope、recentLimit、asOf 校验，整批同代）及 serving 快路径。后者复用 ReadOrBootstrapServingSnapshot 的**已验证命中分支**，抽取相同覆盖、身份、代际、价格时效和 Health 投影，禁止仅凭文件存在或直接返回 ReadServingSnapshot。保留 Checks 空数组、订阅重投影和 recentLimit 裁剪。需要内存构建（含损坏缓存原可回退分支）返回 miss，由有限命令重验一次。归属拒绝、参数错误和 schema ahead 原样失败。Swift 沿用原解码校验，无新增公共字段。
   - serving 请求接受可选 `request_id`：1–128 个可打印 ASCII 字符，不含空格。helper 原样写入本次应答的 `subscription.presentation.request_id`，不写入共享发布；省略时正常服务，该字段为 null。空串或不合规字符串返回 `invalid_argument`，会话保留；null、非字符串或出现在 session-scope 请求中按协议错误关闭会话。App 每次读取都生成新标识，应答缺失或不符时只扣下额度区，其他数据照常使用。
   - `hello.build` 不是 App 与 helper 的跨版本防线。App 发送的构建标识取自同一 helper 的 `version` 命令，helper 只核对它与自身一致，能发现的是查询版本与启动会话之间 helper 被替换。协议版本同为 1 时，新 App 与不认识 `request_id` 的旧 helper 仍可完成握手，旧 helper 收到首条 serving 帧即断开；App 回收该子进程后走有限命令，旧命令再拒绝 `--request-id` 时去掉该参数重试一次，额度区因无对应应答被扣下。
4. 同时只跑一个读请求，Swift 保留至多一个待执行同类最新视图，旧等待者明确取消，独立必答读取遇满走原有限只读路径。超时包含排队并受原调用上限约束。取消立刻隔离回调，关闭事务及句柄再确认。传输故障仅在旧只读子进程已回收且身份仍匹配时允许一次原路径重读；miss 回退已执行则不再重试，避免重复构建。版本不合拒绝复用，只有通过现有配对检查才可使用旧路径。故障后本轮熔断，下次独立合格触发才可重建。

### 每次请求的资源归还

internal/store/read_pool.go:37、121、156–168、197–221 与 serving_generation.go:163、196 表明 processReadPools 会留下空闲连接，归还引用不保证关闭 SQLite FD。常驻进程串行执行，不与其他请求共享池。正常、失败和取消均先停派生工作，等待全部查询协程退出，关闭 rows、事务、reader、Store 及状态锁，调用 store.CloseReadPools()，确认两库及 WAL/SHM 的 FD 清零后才发终态或取消确认。清理失败使会话失效，不得确认成功或继续接单。

真实安装子进程在请求间只保留共享安装归属，会话丢失、重验失败、协议错误、stop 或 EOF 时先封闭入口并取消查询，完成上述排空，再调用 platform.ReleaseStateOwnership() 并退出（internal/platform/state_ownership.go:142–144）。清理不可证时关闭通道退出，由父端等实际终止，不在仍有使用者时提前解锁。

## 调度、取消与维护

DesktopRefreshScheduler.swift 中的 DesktopSourceChangeMonitor、ClaudeQuotaFileWatcher、DesktopAutomaticUpdates、DesktopRefreshPeriodicDriver 提供事件，EmbeddedHelperRunner.swift 的 DesktopRefreshCoordinator 统一安排 App 工作。启动始终刷新；自动关闭时停监听和轮询，重新开启或唤醒在启用时校对一次。源变化、校对在运行中置一个后继位，结束仅消费一次。手动和切换仍可用。睡眠冻结新投递，唤醒重检根、配对、代次、过期请求及偏好，不补发错过的时钟或人工授权。

空闲子进程只阻塞读管道，零 Store、事务、计时探测、扫描或状态锁。扫描仍由 Client 请求有限 worker；只在既有兼容范围加入，重新连接沿用原请求身份和回执，未决先核实终态，禁止另起直写兜底。关闭 App 连接只撤该 App owner，最后一个 App 兴趣消失且无 CLI 责任才在安全检查点停，已接受 CLI 范围保留。双域终态在最终发布尝试及回执处理后送达，域完成与 App 刷新成功分别结算。进程失联靠原锁分类、回执恢复和下次重新评估，禁止按 PID、年龄或超时强删锁。

维护先独占物理根的维护意向锁，再走 WithMaintenance/AcquireMaintenance 的 scan.lock 屏障，按原操作再取短期 state.lock，逆序释放。不可持 state.lock 等扫描或管道。扫描准入与后继登记须非阻塞试取意向锁，持扫描锁时不得反向等待。发现意向则跳过空闲期，停止新接单，排空已接受 CLI 当前轮及至多一个后继。旧 worker 先退出。等待期间 App 遇维护占用合并自动后继并按现有退避让行，不自旋抢锁。零等待命令在活跃轮允许真实 state_busy，静止后重试必须成功。持续事件下由 T2 提供下述公平边界；若不能保证，阻断切换。安装独占另需 App 退出，普通维护不要求退出。额度锁与发布锁沿原路径，不能跨外部 I/O 占用 state.lock。

## 刷新权限与发布

替换 pendingQuotaPriority 的跨来源合并语义为不可变意图（周期、旧手动、按钮、本地）。App 的一个动作只保留动作 id、来源、状态身份（物理根与 core_epoch）和截止时间，不按客户端拆分，也不判定各端权限。helper 按来源逐端展开，到达时判定各端的查询权限并记下查询标记与账号代次，取得写锁后再复核。同类周期可合并，按钮不折叠、不跨代排队；完整刷新与额度分开，额度绝不启动数据扫描。不折叠只针对入口已接受的按钮动作：刷新运行中，以及一次按下被接受后、它那一轮开始之前，入口忽略再次按下，不登记动作，也不发 `--manual`。不排队约束的是额度动作：上一轮已显示结果、仍在等额度或小组件发布时，若没有尚未开始的按下，新的按下即被接受并算新一轮，它的额度请求当即以自己的 `--manual` 发往 helper，不等上一轮收尾；只有数据刷新由协调器接在上一轮之后。此时同端查询仍在途的，按下表返回 busy，不等其结束补探。每次在 App 入口登记动作，由 helper 按客户端区分实际查询与本地操作。禁止在撞上同端主动查询后等其结束再补探。沿用 50 秒总预算，本地等待也计入，跨进程只传剩余预算。不得为复用拆出第二套探测器。

| 来源 | 发往原额度入口 | Antigravity | Claude |
| --- | --- | --- | --- |
| 启动、唤醒、完整源变化、周期及 30 秒检查 | 无标志 | 禁用、未到期、在途均零。开启选中、路线与投递守卫合格、未签出、间隔已满、无更新合格窗口且不在退避时先记尝试，能力通过后一次 agy usage --json | 原计划门禁 |
| ⌘R、Provider 切换、顶栏普通 AppKit action（含键盘激活、performClick）及其他旧手动 | `--legacy-manual` | 仅本地 | 原手动门禁 |
| 指针或 VoiceOver 激活顶栏按钮 | 每动作一次 `--manual` | 原人工门禁，在途返回 busy，授权随本次消费 | 原手动门禁 |
| 本地重验 | `--local-only` | 零主动查询 | 仅本地 |

重叠时每个主动调用只能归属一个合格动作。同一周期同一客户端已获等价结果只共享获准投影，不能复制授权、追加补探或把计划调用改成人工。不同能力不互相冒充，独立新按钮仍按原门禁。

### 区分查询在途与本地持锁

AgentDeckApp.swift:603–606 的 .claude.json 变化触发 requestLocalQuotaRefresh。EmbeddedHelperRunner.swift:3397–3428 的显式请求会等待活动任务再递归，另有 precedingLocal 路径。cmd/agentdeck/quota.go:568–601 在区分 local-only 前已取 quota-refresh.lock。quota_statusline_control.go:71 的控制操作与 internal/quota/sample.go:131–181 的采样共用此锁。Antigravity 采样登记端点或取消，不执行主动查询；Codex、Claude 采样须区分重放、取消与实际 probe。持锁、活动任务和进程内 desktopManualQuotaRefreshes、quotaProbeInFlight 均不能证明某客户端正在查询。

1. App 在按钮到达时保留原动作 id、来源、状态身份和截止时间，不向本地任务转交权限，不递归重跑。立即发起一次有限 helper 准入，即使 precedingLocal 尚未结束也先检查跨进程查询状态。对本地重验仅在本次准入内等其释放写锁，不启动第二个 manual。无权限的端仍只做本地处理。
2. 新增按物理根和客户端划分的私有查询标记，使用受保护目录中的独立文件描述符与 flock（查询方独占、检查方共享），禁止跟随链接、继承、删文件解锁。同进程使用同一准入函数及互斥保护。持根锁者通过门禁后，仅在实际发起该端外部查询前取得标记，涵盖同一次查询的能力检查、主调用和获准附加调用，结束或取消并回收子进程后立即释放，不能延长至无关本地发布。桌面和采样共用该边界，本地重验、statusline 控制、未到期、采样重放与 Antigravity 采样不取标记。崩溃按内核锁释放，不能凭文件存在判忙。每条外部命令在独立进程组中运行，组长是 helper 另启的空闲进程，组内包括客户端启动器派生的工作进程。命令结束、取消或超时后都结束整组，最后才回收组长，此后不再向该组号发信号。500 毫秒内确认整组退出的，清除登记。未能确认的保留登记，该命令已取得的结果照常使用，但同一动作的下一条命令和此后的查询都先核对登记，组内仍有进程就按在途处理，不覆盖登记，也不启动客户端。helper 收到 SIGINT 或 SIGTERM（App 取消和超时即发 SIGTERM）时先照此取消并回收查询再退出；未及回收便终止时（如 SIGKILL 或崩溃），锁已释放而组内进程可能仍在运行。因此标记内容记录查询启动次数，以及正在运行的进程组组长的进程号与启动时间（精确到微秒）。启动次数用来发现等待期间已开始并结束的同端查询，进程组记录只用来识别上述遗留查询：先于客户端启动写入，写入失败即不启动客户端并按标记访问失败处理。遗留查询指记录的组内除组长外仍有进程在运行，不据此拆锁：
   - 自启动起未超过刷新总预算的算在途，判忙且不补探。
   - 超过总预算的不再使该端判忙。下一次查询在持有根锁和独占标记后、启动客户端前，先核对组长的进程号与启动时间和记录相符，再在标记中写入带有这两项的结束请求。组长在其 helper 终止后每秒查看一次标记，只响应与自己相符的请求，并从组内结束整组。发出请求的 helper 自己不发信号，列举确认组内没有其他进程后才启动自己的查询。在本次动作剩余预算内没有确认的，按在途处理（人工 busy，计划跳过），不并行启动，请求留在标记里，组长之后仍可能响应。
   - 身份不符时不发任何信号。组长进程号已属于另一进程，说明原组已全部退出，照常查询。组长已不在而组内仍有进程，则无从核对，按在途处理直至其退出。整组被结束时恰好派生的进程，以及收到信号后仍未退出的进程，也属此类。
   - 进程列表读出后即可能过时，只用于判断是否还有进程，不作为发信号的依据。信号只发给当时不可能属于其他进程的编号：组号由启动该组的 helper 在回收组长之前使用，未回收的子进程即使已退出也保留编号；客户端进程号由同一 helper 在看到客户端退出之前使用，看到退出后才回收；遗留的组由仍在运行的组长使用自己的编号。组内成员由内核在发送时确定，已离开该组的进程不受影响。helper 未及回收便终止时，没有任何一方发信号。
   - 自行脱离进程组的后代不在此边界内。非 macOS 只有取消和回收，不识别遗留查询。
3. 对每个有主动权限的端，在进入根锁等待前用独立描述符非阻塞试取该端共享锁，成功立即释放，绝不持标记等根锁。与查询启动交错时以该次试取为准，检查者之间共享相容，持有期间不执行其他 I/O 或等待其他锁。启动方已独占根锁，仅在原预算内等短暂共享检查者释放，取得独占标记后才能启动查询。只有已确认的同端在途查询才令该端计划跳过、人工 busy，固化本周期排除集合，不记尝试、不等解锁补探。周期查询先核对到期，再结束遗留，之后才记录尝试并启动查询，未到期不结束遗留。结束遗留期间持有独占标记，但不计启动次数。所有端均排除则立即结算，否则其余端独立继续，不因 Claude 在查而吞掉 Antigravity 按钮。标记访问失败按真实错误失败，不猜测查询。
4. 未排除端使用原 AcquireQuotaRefreshLockBefore 截止预算等待共享写锁，等待中定期及每次竞争失败时重查查询标记，发现主动冲突即按上条结算。获锁后重新核对设置、身份、到期、取消和同周期已完成结果，禁止重复探测。仅遇非探测持锁且仍合格时，原按钮继续一次；超时走原资源超时路径，不误报查询在途，不续期。保留写锁覆盖整个变更与发布，查询标记不替代它。旧版没有查询标记，混版不得仅凭根锁推断在途或宣称已验证去重，切换前须排空旧调用。

关闭、切号、注销或取消后拒绝旧回调。账号判定、过期与窗口保留全交 T7。

App 按会话、请求、视图及原 serving 代际/修订检查结果。进度和中间发布只在对应 App 轮内消费，轮终或 owner 离开后不接纳该轮新进度。合法部分发布可供展示，其覆盖不冒充完整历史。

[私有 v2 终态](../incremental-ingest/architecture.md#完成顺序和发布)单独报告 `final_publication`。两域完成后，只有 `succeeded` 的 `publication_id` 与当轮已核验的发布帧或当前读回且核验通过的快照一致，才确认刷新。App 与 CLI 同轮失联时，恢复可为 CLI 义务重跑，按终态 ID 核验，不能使用中断前收到的 ID。已持久终态的重放记录当时结果，仍需核对当前快照。`failed` 沿现有失败路径处理并保留最近有效数据显示。`not_attempted` 不能确认发布，沿用取消或域失败处置。

两域完成而发布字段缺省表示结果未知。已有有效数据时继续显示，既不报本轮成功也不报失败。新版同包 helper 可接入仍运行的兼容旧 worker，若同时没有可显示快照，复用现有首读失败界面及重试操作。这条路径少见但可达。未识别结果同样不能作为发布证据。

额度独立重验 T7 身份后投影。菜单栏接受、Widget 写入成功和实际显示分开追踪，同周期关联，不把 Widget 失败反写为菜单栏失败。退出先封闭发布入口并等待已进入的原子写结束。

## 进程交接协议

Sparkle 2 安装代理通过 NSRunningApplication.terminate() 请求 App 普通退出；退出时安装由用户普通退出触发。Sparkle 等宿主进程实际退出后才替换应用包，不管理其子进程。T4 与 T6 之间不设私有交接 id 或外部管道。沿用原条款编号，撤销 H3、H9。

- **H1 收敛并退出。** AgentDeckApp.swift:541–546 当前 applicationWillTerminate 先 closeOwnershipSession 再 stopAppWork 和 telemetrySettings.stop。改在 applicationShouldTerminate 返回 .terminateLater，将用户和 Sparkle 发起的普通退出和 SIGTERM（信号源转投主执行器）汇入同一幂等异步任务。进入 draining，封闭准入和发布、推进代次，停监听、定时器与接收端，处理已接收数据，撤销 App 兴趣和额度探测。发 stop、关管道，等待子进程按上节清池退出，等待有限调用、回调和已进入的原子写收尾，最后 closeOwnershipSession。主线程不阻塞，仅在排空完成后对普通退出请求回复 AppKit，SIGTERM 路径同样等排空完成才退出。applicationWillTerminate 只作幂等兜底。已接受 CLI 义务继续。
- **H2 排他判据。** 真实安装 App 和经 GuardStateRoot 的 Go 子进程分别持 ownership.lock 的 LOCK_SH 到各自退场，隔离根不占真实会话。AgentDeck 自有安装器执行安装独占操作时，须在 App 退出后取得并持续持有同一锁的 LOCK_EX（internal/platform/ownership_lock.go:44–87），进程列表或 PID 消失均不足以证明独占。涉及数据维护时再依次取得 T2 意向与扫描屏障，不能持这些锁等 App 退出。普通维护沿用上文 T2 顺序。Sparkle 安装器不取 AgentDeck 的锁，也不参与 T2 屏障。
- **H4 CLI。** 沿用现行 brew upgrade --cask 的行为边界，不增设选根前守卫。原子交换时安装路径连续。非原子移包时，旧包移开至新包移入之间存在极短的路径缺失窗口。此时从该路径新启动 CLI 无法执行。对已从旧包启动的 CLI，Resolver.Resolve() 先调用 r.self()。若原路径此时已缺失，filepath.EvalSymlinks 失败，返回 executable_unresolved；若 r.self() 已成功，随后移包使 os.Lstat(receipt.Executable) 命中缺失，则返回 receipt_missing（internal/installation/installation.go:48–81）。两种情况下均为 Installed == false。尚未按默认规则选根的 CLI 因此选入 ~/.agentdeck-dev（internal/installation/state.go:24–42）；已选真实根的 CLI 若在重验时命中上述任一情形，则返回 state_ownership_refused 并保留对应原因（internal/platform/state_ownership.go:100–137）。显式隔离且物理不别名的 CLI 仍独立运行。
- **H5 配对。** App 每次启动只读子进程时新建匿名管道并重验构建、协议、安装与根，不复用旧连接、授权或回调。
- **H6 崩溃。** 禁止继承锁和管道写端。最后一个描述符关闭时内核释放 flock，锁文件存在不代表持有，绝不删文件抢锁。旧子进程收到 EOF 自停，按上文顺序清池、释放共享归属并退出。
- **H7 托管。** 只读子进程仅由 App 托管，不提供独立服务发现，不按名称杀进程。故障后废弃旧会话，按需重建。
- **H8 持久项。** T4 不安装 LaunchAgent、服务或引用旧 helper 路径的外部持久项，卸载沿用同一停机顺序。
- **H10 Widget。** 扩展只读 App Group，不持 ownership.lock。新 App 在有效发布后请求重载。T4 不能保证系统维持同路径注册，T6 须隔离核验注册及时间线，未证实不得判 A10 通过。

### H1 排空预算

App 首次进入 draining 时以 mach_continuous_time 起算，包含睡眠，唤醒先检查截止。重复退出请求共用原任务和截止时间。

| 阶段 | 截止与理由 |
| --- | --- |
| 只读子进程 | stop 后 2 秒请求终止，5 秒仍未退仅限父端确认的本次只读子进程强制回收并 wait，计入 App 排空预算。 |
| App 排空 | 25 秒内完成，包含子进程回收、有限调用取消、已进入的原子写和回调收尾，不等完整额度预算。超时记为排空未达标，继续安全收尾，不提前解锁或回复退出，不强杀共享写者。 |

## T2 与 I3 前提和测量

以下是假设清单，待对应成员以评审过的接口和同负载证据确认。任一不成立须修订并复核消费者。

- T2-L 保留按物理根唯一扫描写者、旧版互斥和维护顺序。有限 worker 空闲有界释放，连续后继不能无限延长占锁，维护有取得机会。明确普通维护与需排空其他数据库写者的操作，后者须具备独立排空证明。
- T2-C 回执区分 App/CLI，撤销、断连、重复请求和崩溃恢复可追踪，给出最迟检查点及释放上限。未提交批次回滚，已提交批次可重放排重。以 RoundTerminal 判整轮，崩溃只恢复未完成 CLI 义务，纯 App 轮取消。
- T2-P 约定提交、覆盖、代际、部分与最终发布、失败恢复和终态顺序，按域独立提交，只消费已验证的代际组合。来源删除或移走保留已计入量，恢复排重，替代事实接管须同事务。给出新旧版本兼容矩阵及 A5 目标。
- I3 在 T2 迁移整合后提供优化提交、A6 目标、固定来源与活跃线程规模、首次和重复结算的独立预期及原始分布。比较组同机同构建参数、同 T2/I3，仅切换复用，禁止用旧调研替代。

### D4 基线与判定门

先由 load-control 接收 T2/I3 已评审候选、A5 场景与 A6 原始对照，固定机器、电源、工具链、库版本、WAL、时钟与输入摘要，每次从匹配副本恢复。冷暖分列，报告重复次数、原始分布、中位数与 p95。记录全进程树空闲 CPU、RSS、能耗、唤醒率，连续读取启动数与延迟、整轮刷新、写锁等待、取消到释放和退出耗时。主控报告基线，由用户确定各指标阈值、统计口径和允许退化范围。数值栏待基线后填入，关联用户决定与基线标识。未填可测量，不得判达标或默认切换。load-comparison 同机交错仅切换复用，基线漂移则重建并重新确认适用性。错误、双写、权限提升和无法解释的计量差异直接失败。

## 稳定契约变更提案

专题收口同步以下条文，D3 已决定，本稿不直接修改稳定文档。

- [CLI 设计](../../specs/cli-design.md) Non-Goals、Standing principles、Foreground Watch 及第 16 条无 daemon 约束保留 CLI 禁止守护化、watch 前台、无 LaunchAgent 或新增监听，仅允许 App 通过继承管道托管从属只读进程，既有接收端不扩权。
- Serving Publications and Optional Telemetry 的有限引擎限定于默认写引擎与 CLI 有限工作，读取进程存活不延长扫描锁。Desktop Application 的 Boundary 保留扫描流和终态，补充只读复用、故障重建与退出。Ownership and state path 写明双方共享归属、逐请求重验、排空顺序及H4 所列替换窗口内 CLI 的启动、重验与默认选根行为。刷新条文明确普通 action 与显式请求分流和冲突不补探。
- [手册](../../specs/cli-manual.md)「安装身份与状态目录」补充隔离根、安装独占和忙错误。「桌面应用」的边界、刷新调度与退出说明关面板、退出、崩溃、维护和按钮权限。同步额度共享周期门禁与遥测章节的有限运行边界。
