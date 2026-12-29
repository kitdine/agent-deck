---
status: active
topic: helper-resident-service
subject: pipe-server
---

# 任务 3 私有只读管道服务端评审

## Round 1 — 2026-12-26

### 📋 任务评审

📊 综合评分 9/10

✅ Verdict: PASS
Completion gate: VERIFIED

对象为 `t3/helper-resident-service-design` 的 HEAD `690c41f278635da3c7b4b924ed83d68fdb3997f7`，含新增文件的非文档差异指纹为 `c12b8ff8ded9a30f3f7df5be1560aa6363893fa0`。Codex Sol 实现，OpenCode 额度耗尽、Claude 停用且 Antigravity 周额度不足以完成生命周期复核，由独立冷会话 Codex Astra medium 只读核对六个 Go 文件、直接调用方、实际断言及同指纹测试记录。起止身份一致。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无开放项。

#### 🟢 优点

- `cmd/agentdeck/main.go` 只按第一个参数分流私有入口。服务端复核根、账户及安装配对，隔离路径指向临时 HOME。读取前后均核验身份。
- 私有 v1 帧使用四字节大端长度和 UTF-8 JSON。输入和握手答复上限为 16 KiB，快照结果 8 MiB，会话单读与批读 512 KiB。读取长度后先检查上限，按会话和请求号关联唯一终态。
- 三种读操作复用任务 2 的判据。只读未命中不构建内存快照。参数、库版本与归属错误不作为普通未命中。会话批次保留同代限制及部分结果。
- 查询与读写泵分开。取消、停止及 EOF 路径收束查询。请求结束时清理只读池并核查两库及 WAL、SHM 描述符，终止时清池先于释放归属锁。

#### 📝 总结

`scripts/run-go-test.sh ./cmd/agentdeck ./internal/desktop -run TestResidentPipe` 普通和定向 race 各 16 项通过。另有一个顶层子进程入口按设计跳过，由 CLI 夹具实际启动。普通模式确认已发布文件命中。早期 race 运行要求冷读命中而失败，修订后的 race 运行在约 254 ms 收到无数据的显式 miss，仅证明此分支和随后读取、清理通过，不证明内部超时根因或 race 命中。

十项变异均触发预期行为断言，两包 vet 和 CLI 构建通过。独立评审复用上述隔离证据。Swift 端配对、传输故障回退与重启、真实安装和维护联验仍由后续任务验证，常驻默认路由尚未开启。

## Round 2 — 2026-12-29

### 📋 CI 失败修复评审

📊 综合评分 78/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

Round 1 的门禁此前记为 VERIFIED，但当时的验证没有覆盖完整 CI 条件。任务 3 的提交 `937ce8fd` 首次随 PR 165 跑完整托管 CI（运行 52467763982）时，`cmd/agentdeck` 的 `TestResidentPipe*` 在 macOS `go_checks` 与 Linux race 分片 1、4、5 失败：macOS 上 `os.ReadDir("/dev/fd")` 对 Go 运行时的 kqueue 描述符取状态返回 EBADF 而中止枚举；Linux 匿名管道的链接数为 1，原入口要求 0，握手必被拒。本轮对象为 HEAD `ec7896448ce3dee89ce9b6e2af3d477874a4ad67` 加 `cmd/agentdeck` 下四个文件的未提交修复，+214/−33，范围差异指纹 `26aa1ca8872ef4a02c44b6e78b4d781b423e1002`，起止一致。修复由 Codex Astra 完成。评审者为 Antigravity Gemini Neon high 的独立冷会话，只读。

#### 🔴 必须修复的问题

- `T4-T3-R2-F1`（P2）`TestResidentPipeCLIReadsAndMiss` 每次请求后关闭读池，第 1、6 次读取都从冷读池起步并受生产的 200 ms 身份读取预算约束。race 加负载下超时被转成未命中，作者本轮的 race 日志已出现一次，单跑时第 1 次读取也达到 227 ms。该用例会在托管 Linux race 上间歇失败。问题不是本候选引入的。

#### 🟡 建议改进

- `T4-T3-R2-F2`（P3）把轮询器例外的类型判断改成恒真、保留 `FD_CLOEXEC` 判断的变异在全部 `TestResidentPipe` 用例中存活。进程启动后、准入前打开的带 `FD_CLOEXEC` 的非轮询器描述符只靠这段类型判断拦截，目前没有测试保护。

#### 🟢 优点

- 两个平台的根因均核实成立：Darwin 改用只读名字的枚举避开 kqueue 描述符，Linux 按管道文件系统与链接数 1 判定匿名管道。
- 安全意图没有放宽。大于 2 的描述符收紧为白名单，轮询器例外要求 `FD_CLOEXEC` 加类型核验。旧的拒绝用例在握手全部失败时也会通过，现在同组有正例并断言具体描述符、类型与原因。
- 为还原 macOS runner 继承描述符而加的诊断只在测试文件里输出，不含路径或敏感内容。

#### 📝 总结

`TestResidentPipe` 定向 7 项通过、1 项按设计跳过，`TestResident` 前缀全组 9 项通过。`GOOS=linux` 的构建与 vet、Darwin vet 通过。七个变异中六个被击杀。`cmd/agentdeck` 整包因执行槽位被占用超过 25 分钟未执行。Linux 的运行行为只做了静态核对，待下一次托管 CI 证明。两项发现全部进入修复。

## Round 3 — 2026-12-29

### 🔄 托管 CI 失败修复复评

📊 综合评分 80/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

对象为 HEAD `ec7896448ce3dee89ce9b6e2af3d477874a4ad67` 加 `cmd/agentdeck` 下七个文件的未提交修复，相对 HEAD +386/−89，范围差异指纹 `60f96b1a7c3b135f06b6357eaf0b564375264bc1`，起止一致。修复由 Codex GPT-6.3 Astra high 在原作者会话完成。评审者为 Claude Opus 5.6 high 的独立冷会话，只读，在独立副本中运行。

#### 🔴 发现状态

- `R2-F1` closed: 身份读取预算只有测试代码能改，生产保持 200 ms。超时按 miss 处理符合契约，已确认的 schema ahead 仍明确失败。负载 120 至 200 下 race 重跑 5 次全部通过。
- `R2-F2` closed: 描述符类型判断已有测试约束。Linux 部分为静态判断。

#### 🔴 必须修复的问题

- `T4-T3-R3-F1`（P2）Linux 上 Go 1.26 运行时启动时打开 cgroup 的 `cpu.max` 并一直持有。它是带 CLOEXEC 的普通文件，不在准入白名单内，测试启动的子进程会被 `validateResidentFD` 与 `checkDescriptors` 拒绝。评审在本机模拟同类文件，原先在 Linux 失败的四个用例与 `clean_launch` 全部失败。旧代码只是先被链接数判断挡住，所以此前没有暴露。产品只在 macOS 由 App 启动常驻入口，不受影响。建议只在测试子进程环境里设置 `GODEBUG=containermaxprocs=0`，不放宽生产判断。本项目托管 runner 上没有直接取证。

#### 🟡 建议改进

- `T4-T3-R3-F2`（P3）跳过 stderr 校验、取消重复端判断、取消读写方向判断三个变异存活。实现正确，缺测试。

#### 🟢 优点

- Darwin 上的 EBADF 已修好，不会漏掉真正继承的描述符。删除 race 专用文件没有丢保护。
- 没有发现描述符泄漏、失败关闭放宽或并发问题。

#### 📝 总结

定向普通与 race 各 9 项通过、1 项跳过，`cmd/agentdeck` 整包 680 项通过、6 项跳过。评审的七个变异中三个被击杀，三个存活计入 F2，一个在产品平台不可达而排除。Linux 只做了 vet 与交叉编译，实际运行由托管 CI 证明。两项发现进入修复。

## Round 4 — 2026-12-29

### 📋 托管 CI 修复第三轮增量复评

📊 综合评分 94/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

对象为 HEAD `ec7896448ce3dee89ce9b6e2af3d477874a4ad67` 加 `cmd/agentdeck` 下 resident 相关七个文件的未提交改动，范围指纹 `d20daa809dd65f8522871253aef9e827d4aafca4`，起止一致。评审者为 Claude Opus 5.6，与上一轮是同一评审会话，作者为 Codex Astra。方法是另取 go1.26.0 源码核对运行时行为，审阅改动，运行定向普通与 race，交叉编译 Linux 测试二进制并 vet，重跑作者 8 个变异并另加 4 个。

`T4-T3-R3-F1` 关闭，限于代码与静态层面。`containermaxprocs=0` 时 Go 运行时仍会打开 CPU 控制文件，但在 `schedinit` 内关闭，早于准入校验，准入与清理两处障碍都消除。该设置只进测试子进程环境，生产不设。Linux 实际运行仍待托管 CI。`T4-T3-R3-F2` 关闭：标准端、轮询器 CLOEXEC、归属锁三条规则各有直接断言。作者 8 个变异全部有 `--- FAIL` 行且无编译失败；评审另加的 4 个中 3 个被击杀，1 个为等价变异。无新发现。

定向普通与 race 各 13 通过、0 失败、1 跳过，跳过项按设计由子进程执行。整包采用作者同指纹日志，684 通过、6 跳过。Linux 测试二进制交叉编译与 vet 通过，未运行。

#### 📝 总结

本轮带入一处超出最小修法的产品侧收紧：`desktop-resident` 在非 Darwin 平台直接退出 1 并输出 `desktop-resident requires macOS`。平台变量未导出，全仓只有 `TestResidentPipeChild` 写它，环境变量、参数与协议字段都无法在 Linux 开启入口。Darwin 行为不变，与本专题契约和 `cli-design` 不冲突。

#### 未验证

Linux 实际运行与 Go 1.26.0 下的行为只能由托管 CI 证明。若托管结果的跳过清单里出现 `TestResidentPipeRuntimeFile/default`，则负对照未在 Linux 证实。Swift、原生 App 与安装联验未运行。
