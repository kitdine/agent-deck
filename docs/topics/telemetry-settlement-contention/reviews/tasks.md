---
status: active
topic: telemetry-settlement-contention
subject: tasks.md
---

# tasks.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- [TSC-R1-F1](requirements.md#tsc-r1-f1) 适用于 `docs/topics/telemetry-settlement-contention/tasks.md:9,59`。把性能审批改为已获批准的输入。
- [TSC-R1-F2](architecture.md#tsc-r1-f2) 适用于 `docs/topics/telemetry-settlement-contention/tasks.md:38–53`。任务 2 要以最终带客户端谓词及同布局对照验收，任务 3 核对已知其他客户端和未知旧行。
- [TSC-R1-F3](architecture.md#tsc-r1-f3) 适用于 `docs/topics/telemetry-settlement-contention/tasks.md:29–35,47–62`。旧版的仅检查点反例与装配后的逐 Token 接管判据需分别进入定向入口，后者须由交接契约关闭。
- [TSC-R1-F4](architecture.md#tsc-r1-f4) 适用于 `docs/topics/telemetry-settlement-contention/tasks.md:47–59`。把普通轮、分批和独立入口的调用次数及发布次序分配给明确的组合验证。

##### TSC-R1-F5

- 严重度 P1。位置 `docs/topics/telemetry-settlement-contention/tasks.md:40–41,49–62`。
- 风险。任务 4 同时要求产出供 T2 组合验收使用的 I3 独立结果、等待 T2 的 A5 候选并冻结 T4 基线。草稿没有区分早期可独立提供的 T2 输入和 T2 完成后的正式 A5 样本，按完成后交接会形成循环。任务 4 的可执行测量入口也是可选的，现有命令只明确跑定向回归，接手者可能拿到汇总而无法重放同负载。
- 依据。`docs/topics/incremental-ingest/tasks.md:48–50` 交接的是迁移头，`docs/topics/incremental-ingest/tasks.md:102–106` 的任务 11 要复用 I3 同规模争用、空间及增删改报告，`docs/topics/incremental-ingest/tasks.md:114–118` 的任务 13 随后才出五场景 A5 实测。`docs/topics/telemetry-settlement-contention/architecture.md:63–67` 已列比较的阶段和数据，`README.md:31–53,74` 中的可执行入口和实验覆盖仍绑定旧基线，试跑副本已清理。
- 建议修复。明确单向交接。T2 先提供迁移头、已定写入口和未运行 A5 即可提供的负载、口径与候选。I3 用这些产出独立 A6 报告给 T2 任务 11。T2 任务 13 产出 A5 样本后再冻结 T4 基线。将任务 4 的这两个检查点拆开或明列前后条件。随冻结件交可执行的隔离夹具入口、参数、精确版本和输入标识、逐轮记录以及首次数和重复次数。Go 入口继续经 `scripts/run-go-test.sh`。
- 处置：OPEN

##### TSC-R1-F6

- 严重度 P1。位置 `docs/topics/telemetry-settlement-contention/tasks.md:38–45,47–53`。
- 风险。任务 2 把新 schema 的编辑及验证限定在 `internal/store`，任务 3 也未承接跨端兼容。若实际新增一个 schema 版本，Swift 仍可能拒绝新代，合法的前一版快照也会被不必要地淘汰。现有定向命令不会运行能直接识别上限漂移的 Go 契约测试。
- 依据。`apps/macos/AgentDeckShared/DesktopWire.swift:1981–2005,2066` 对原生快照解码设核心上限及逐版本兼容，`internal/desktop/serving_schema.go:19–44` 独立计算 Go 兼容，`cmd/agentdeck/serving_schema_contract_test.go:16–28` 对照 Go、Swift 与固定期望。40→41 的 `e385e969` 同步旧 schema、备份、doctor 等断言，`bff3569f` 同步 Swift、Go 兼容、跨端测试、`desktop/fixtures/v1/verify.swift:432` 和相关 JSON 金标。`docs/topics/incremental-ingest/tasks.md:48–66` 同样要求每个实际新头核对这些项。
- 建议修复。将 I3 实际占用 schema 步骤时的兼容文件及所有者写入任务，包括 `internal/desktop/serving_schema.go`、Swift 共享 decoder 和适用的原生兼容测试、`cmd/agentdeck/serving_schema_contract_test.go`、v1 夹具及受版本变更影响的 Go 旧库断言。明确是否接受紧邻的旧发布代及依据。补充 wrapper 下的跨端契约和迁移定向检查，以及适用的隔离 Swift 夹具或原生验证。若只复用等价索引且不升版本，走无迁移分支。
- 处置：OPEN

#### 🟡 建议改进

- [TSC-R1-F7](architecture.md#tsc-r1-f7) 适用于 `docs/topics/telemetry-settlement-contention/tasks.md:56–62`。把等待边界、扩展码和提交结果列入冻结报告的原始字段。

#### 🟢 优点

- 四项任务把原始归属预期、索引、写入口兼容和冻结分开。共用 `internal/store/telemetry_settle_lock_test.go` 的任务 1、3、4 已有先后依赖。已存在的定向测试名在声明的包内均可定位，新 `TestI3…` 前缀对应计划新增场景，Go 命令均经过仓库 wrapper。
- 任务 3 明确将 Codex 删行后丢量的修复留给 T2，并让 I3 消费组合验证。`go-retention.log` 的 1 行／10 输入 Token→0／0 与 `internal/usage/usage.go:1954–1957` 的重置删除和 `docs/topics/incremental-ingest/architecture.md:55–62` 的修复责任一致。

#### 📝 总结

- 评审者与方法为独立 Codex Worker（gpt-6.2-sol，xhigh）。从指定工作树只读核对版本契约、相关专题草稿、源码及已有测量记录。
- Reviewed state 为 `t3/telemetry-settlement-contention`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。`requirements.md` 为 `6ce422bcd2d0da20e5b7f0623018f37b648d2f79`，`architecture.md` 为 `03334813f41658b610c20bb1948500b073246346`，`tasks.md` 为 `29eb03b034810b5d04b3b579a5d8160ffb1f4c98`。
- `git hash-object docs/topics/telemetry-settlement-contention/{requirements,architecture,tasks}.md` 与 `git rev-parse HEAD --abbrev-ref HEAD` 退出码均为 0。`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py` 退出码为 0，仅验证文档结构。
- 未运行 Go 或 Swift 测试，未重做测量，未访问真实 `~/.agentdeck`，未验证装配候选运行时或 CEv1。已有日志仅作设计证据。
- `git show --stat --oneline e385e969 bff3569f` 退出码为 0。静态定位了当前脚本使用的既有 Go 测试及 Swift 上限、兼容表、v1 夹具的契约。计划新增测试与重跑入口尚无实现，未据回归命令推断组合候选通过。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- [TSC-R2-F1](architecture.md#tsc-r2-f1) 适用于 `docs/topics/telemetry-settlement-contention/tasks.md:42,60`。任务 2 的生产谓词与索引矩阵、任务 3 的 `TestI3AssemblyEvidence` 须同步对齐 T1 现行契约（未知旧行不作为 Codex 证据、按 T1 逐观测替代判据核定实际查询与索引），不能仍按「未知旧行命中 Codex 证据」断言。

#### 🟡 建议改进

##### TSC-R2-F2

- 严重度：P2。位置：`docs/topics/telemetry-settlement-contention/tasks.md:44-55`。
- 风险：
  1. 任务 2 在新头分支明确修改 `apps/macos/AgentDeckTests/{DesktopWireTests,DesktopRefreshCoordinatorTests,EmbeddedHelperRunnerTests}.swift`，但第 47–55 行验证命令只执行 `verify.swift` 与 `AgentDeckFoundationVerifier`，把上述三个原生测试类的运行全部延后到「评审通过后」。`AgentDeckFoundationVerifier` 与 `AgentDeckSharedTests` 为独立目标，既不编译也不执行这三份测试文件，导致任务 2 开发与评审轮次无法发现所改 Swift 测试的编译或断言错误。
  2. `tasks.md:45` 声称「Swift 在隔离账号和临时 HOME 下执行」，但第 52–54 行命令未设置临时 `HOME`、`TMPDIR`、`CLANG_MODULE_CACHE_PATH` 与 `SWIFTPM_*` 隔离变量，也未清理 `mktemp -d /private/tmp/agentdeck-i3-swift.XXXXXXXX` 目录。`AgentDeckFoundationVerifier` 内的 `realTimeoutRunner` 默认继承进程环境，且 `swift run` 未覆盖缓存路径时会触及真实 `$HOME` 下的 SwiftPM 目录。
- 依据：`docs/topics/telemetry-settlement-contention/tasks.md:44-55`；`apps/macos/Package.swift:13-27`（`AgentDeckFoundationVerifier` 与 `AgentDeckSharedTests` 分属不同 target）；`apps/macos/AgentDeck.xcodeproj/project.pbxproj:24-30,480-493`（三份测试文件均注册在 `AgentDeckSharedTests`）；`apps/macos/AgentDeckVerification/main.swift:269-277`（`realTimeoutRunner` 未传隔离 `environment`）；`scripts/test-macos-app.sh:13-95,140-154`（临时 `HOME`/`CFFIXED_USER_HOME`/`AGENTDECK_TEST_HOME`/`TEST_RUNNER_AGENTDECK_TEST_HOME`、`macos-build-lock.sh` 及 `SWIFTPM_*`/`CLANG_MODULE_CACHE_PATH` 隔离方式）。
- 建议修复：在任务 2 新头分支的验证命令中：(1) 为 `verify.swift` 与 `AgentDeckFoundationVerifier` 显式创建临时目录、注入临时 `HOME`、`TMPDIR`、`CLANG_MODULE_CACHE_PATH` 与 `SWIFTPM_*` 环境变量并在退出时清理；(2) 补充隔离 `xcodebuild` 定向命令运行 `-only-testing:AgentDeckSharedTests/DesktopWireTests`、`-only-testing:AgentDeckSharedTests/DesktopRefreshCoordinatorTests`、`-only-testing:AgentDeckSharedTests/EmbeddedHelperRunnerTests`（复用 `scripts/macos-build-lock.sh` 与临时 `HOME`/`DerivedData`，全量 `make test-macos-app` 仍留至评审通过后；无 Xcode 环境明确记录无法执行原生定向测试而非以 Foundation 替代）。
- 处置：OPEN

##### TSC-R2-F3

- 严重度：P2。位置：`docs/topics/telemetry-settlement-contention/tasks.md:20-27,67-85`（连带涉及 `docs/topics/telemetry-settlement-contention/architecture.md:105`）。
- 风险：`tasks.md:67-85` 虽然在正文将任务 4 细分为 `4a`（独立 A6 → T2 任务 11）与 `4b`（T2 任务 11→12→13 完成后冻结 T4 基线），但 `## Tasks` 矩阵仍将两者合为单一任务 `4. freeze-a6-and-t4-baseline`。因为 T2 任务 11 须消费 `4a` 产出的仓库内测量入口与独立 A6 报告，而 `4b` 须等 T2 任务 11、12、13 及评审通过后才能执行，合并为单一任务导致：(1) 任务 4 无法在一轮内完成、评审并勾选 `Dev`/`Review`，中间横跨三个外部 T2 任务；(2) 在任务锚点、`reviews/<task-anchor>.md` 与 Beads 任务粒度上仍形成 `I3-4 ↔ T2-11..13` 环依赖；(3) `4b` 缺少独立的验收命令与完成边界。
- 依据：`docs/topics/telemetry-settlement-contention/tasks.md:20-27,67-85`；`docs/topics/incremental-ingest/tasks.md:112-127`（T2 任务 11 消费 I3 A6 报告 → 任务 12 → 任务 13 产出五场景 A5）；`docs/topics/helper-resident-service/tasks.md:45`（T4 任务 1 `load-control` 消费冻结后的 T2/I3 基线）；`.agent-instructions/review-records.md:11-26,56-62`（每行任务锚点对应一份独立评审记录与 `Dev`/`Review` 门禁）。
- 建议修复：将 `## Tasks` 中的任务 4 拆为两个独立任务行与锚点（如 `4. a6-independent-acceptance` 承接现 `4a`，单轮交付仓库内测量入口与独立 A6 报告并独立评审后交 T2 任务 11；`5. freeze-t4-baseline` 承接现 `4b`，依赖任务 4 与 T2 任务 11–13 评审通过，补充组合头变动时重跑受影响对照、确认 T4 可直接消费 A6/A5 驱动及 `check-docs.py`/`git diff --check` 的定向检查），并同步更新 `architecture.md:105` 链接。
- 处置：OPEN

#### 🟢 优点

- 任务 1 至任务 4a 的文件写入范围已形成明确串行顺序（`internal/store/telemetry_settle_lock_test.go` 按 1 → 3 → 4a，`internal/usage/publication_lock_test.go` 按 3 → 4a），不会产生并发改写冲突。
- 所有 Go 定向验证命令均通过 `scripts/run-go-test.sh` 执行且只跑定向测试；静态核查确认任务 1、2、3 命令中引用的全部既有测试函数名与文件路径在基线工作树均真实存在（新前缀 `TestI3…` 对应计划新增用例）。
- 任务 2 的 schema 联动文件清单完整覆盖了 `e385e969` 与 `bff3569f` 涉及的全部 Go、Swift、契约测试与 v1 金标文件，并清晰区分了复用等价索引时的无迁移分支与新头分支。
- 任务 4a 将隔离可重跑测量入口（`TestI3Measure(Settlement|Migration|Publication)`）落为必须交付项，并要求校验清单摘要、在临时 HOME 与状态根副本中串行运行、保留完整原始列。

#### 📝 总结

- 评审者与方法：独立 Antigravity Worker（Gemini Neon，High），冷上下文只读核对 `docs/topics/telemetry-settlement-contention/tasks.md`、第 1 轮正式评审记录、版本契约、T1/T2/T4 相邻草稿、提交 `e385e969` 与 `bff3569f` 的改动清单、基线 Go/Swift 源码及 `scripts/run-go-test.sh`、`scripts/test-macos-app.sh`。
- Reviewed state：分支 `t3/telemetry-settlement-contention`，基线 `HEAD` `24b081e1ee789595abe661b077a5c3151a28bf27`；`docs/topics/telemetry-settlement-contention/requirements.md` 为 `b3494d107275d6f94ac38a32c945fd9ac0348217`，`docs/topics/telemetry-settlement-contention/architecture.md` 为 `651a6c0a27fe8c5edf393c83f678ccd6d0c8c54f`，`docs/topics/telemetry-settlement-contention/tasks.md` 为 `1380ef5582ada3c86b7443cb1b7553a115bff3f7`。
- 证据命令与退出码：`git branch --show-current && git rev-parse HEAD`（退出码 0）、`git hash-object docs/topics/telemetry-settlement-contention/{requirements,architecture,tasks}.md`（退出码 0）、`python3 scripts/check-docs.py`（退出码 0）、`git diff --check`（退出码 0）、`git show --stat --oneline e385e969 bff3569f`（退出码 0）、引用文件路径与既有 Go 测试函数名静态核查（退出码 0）。
- 未覆盖范围：未执行 Go 或 Swift 测试套件，未重跑测量，未访问真实 `~/.agentdeck`，未查询或写入 Beads 与 CEv1，计划新增 `TestI3…` 用例尚未实施。

#### 上轮发现处置

- `TSC-R1-F1`：`CLOSED`。`docs/topics/telemetry-settlement-contention/tasks.md:9` 已将 2026-12-19 用户批准门槛与非唯一索引优先作为已生效输入，移除待批前置阻断。
- `TSC-R1-F2`：`CLOSED`。`docs/topics/telemetry-settlement-contention/tasks.md:42,60` 已要求任务 2 按带客户端谓词与同布局对照验收、任务 3 逐行核对跨客户端与未知旧行。（与 T1 最新修订稿的未知旧行与逐观测替代冲突另记为 `TSC-R2-F1`。）
- `TSC-R1-F3`：`CLOSED`。`docs/topics/telemetry-settlement-contention/tasks.md:31-32,60` 已将旧版仅检查点反例（任务 1 `TestI3OwnershipCheckpointOnly`）与装配后逐 Token 列接管/更正/保留判据（任务 3 `TestI3AssemblyLedger`）分列定向入口，缺口未闭阻断组合 A6。
- `TSC-R1-F4`：`CLOSED`。`docs/topics/telemetry-settlement-contention/tasks.md:61` 已由 `TestI3Writer` 与 `TestI3Entry` 断言普通轮、分批轮、导入与接收端各入口的结算次数、发布尝试/成功与通知条件。
- `TSC-R1-F5`：`CLOSED`。`docs/topics/telemetry-settlement-contention/tasks.md:67-85` 已在正文明确 `4a`/`4b` 单向交接前后条件，并将经 `scripts/run-go-test.sh` 执行的仓库内隔离测量入口列为必交项。（保留单一 `## Tasks` 任务行造成的跨轮与任务级环依赖另记为 `TSC-R2-F3`。）
- `TSC-R1-F6`：`CLOSED`。`docs/topics/telemetry-settlement-contention/tasks.md:42-55` 已补全 `e385e969`/`bff3569f` 对应的 Go/Swift 兼容上限、契约测试、v1 夹具、受影响旧库断言与复用无迁移分支。（任务 2 命令缺少 `AgentDeckSharedTests` 定向执行及 Swift 临时 HOME/缓存隔离另记为 `TSC-R2-F2`。）
- `TSC-R1-F7`：`CLOSED`。`docs/topics/telemetry-settlement-contention/tasks.md:85` 已将探针码、等待连接各次扩展码、`t0`、`t1`、获锁、超时/取消、写入、提交/回滚、读回与清理列入冻结报告原始字段。

## Round 3 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- `TSC-R3-F1`（P2，连带项）处置：OPEN。位置为 `docs/topics/telemetry-settlement-contention/tasks.md:98` 至 `docs/topics/telemetry-settlement-contention/tasks.md:103`。现稿明确成功轮的一次结算，并只笼统列出身份待定。它允许夹具只覆盖结算返回待定，漏掉覆盖收尾待定但本轮仍须结算的场景。依据 `docs/topics/incremental-ingest/architecture.md:94`、`docs/topics/incremental-ingest/tasks.md:135` 及 `internal/scanruntime/scanruntime.go:1344`，在既定 `TestI3Entry` 夹具中分别断言收尾和结算报待定时的唯一调用、已证提交、会话分类、双域终态及指纹不前进。完整发现见架构复评。

#### 🟡 建议改进

无。

#### 🟢 优点

- `docs/topics/telemetry-settlement-contention/tasks.md:48` 至 `docs/topics/telemetry-settlement-contention/tasks.md:93` 提供临时 HOME、TMPDIR、SwiftPM 目录、DerivedData、构建锁及验收 helper 夹具。Go 测试经仓库包装器调用。三个 XCTest 过滤器均指向正确 target 和测试类。
- `docs/topics/telemetry-settlement-contention/tasks.md:106` 至 `docs/topics/telemetry-settlement-contention/tasks.md:131` 分开独立测量和组合冻结，分别定义验收输入、可重跑命令、阻断条件和交接点。

#### 📝 总结

- 评审者与方法：同一 Codex harness 的全新冷会话，GPT-6.2 Sol（high）。据主控派工，修复者使用 GPT-6.3 Astra。只读核对指定候选、前两轮正式记录、版本契约、相邻专题接口及基线源码。
- Reviewed state：分支 `t3/telemetry-settlement-contention`，基线 `24b081e1ee789595abe661b077a5c3151a28bf27`。`requirements.md` 为 `1cee7bb4d187a56b734aea0560a63b5c390d3460`，`architecture.md` 为 `4bab48dc8fd96984743595017096d91bd7b3ce63`，`tasks.md` 为 `7534f83fc20715a35b4ffc06c349039ea8c996b5`。
- 接口核对状态：T2 `tasks.md` 为 `0fdc92468c8893b73ff40ea054b65ec50adcf2c3`。
- 证据命令与退出码：`git hash-object docs/topics/telemetry-settlement-contention/{requirements,architecture,tasks}.md`、`git rev-parse HEAD`、`git branch --show-current`、`python3 scripts/check-docs.py` 均为 0。结构检查仅确认文档结构。 任务 2 Bash 命令通过 `bash -n`（退出码 0），`swift run --help` 列出所用目录参数。定向验证命令仅作静态核对。
- 未覆盖范围：Go 与 Swift 测试、实际 Xcode 启动、装配候选查询计划、测量重跑、真实 AgentDeck 状态及完成证据查询。

#### 上轮发现处置

- `TSC-R2-F1`（连带项）`CLOSED`。`docs/topics/telemetry-settlement-contention/tasks.md:43`、`docs/topics/telemetry-settlement-contention/tasks.md:99` 要求按实际 T1/T2 查询确定索引，并逐笔检查已知 Codex rollout、未知行、其他客户端和元数据缺口。
- `TSC-R2-F2` `CLOSED`。`docs/topics/telemetry-settlement-contention/tasks.md:53` 至 `docs/topics/telemetry-settlement-contention/tasks.md:93` 补齐 Swift 目录隔离、XCTest 的运行器 HOME 和 native fixture 环境，以及 native driver 构建与注册。三个测试类均由 `AgentDeckSharedTests` 编译，见 `apps/macos/AgentDeck.xcodeproj/project.pbxproj:480`、`apps/macos/AgentDeck.xcodeproj/project.pbxproj:702` 至 `apps/macos/AgentDeck.xcodeproj/project.pbxproj:708` 及 `apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:32`。另两个目标无需运行即可覆盖这三份文件。无完整 Xcode 时记录未执行，Foundation 结果不能代替。
- `TSC-R2-F3` `CLOSED`。`docs/topics/telemetry-settlement-contention/tasks.md:27`、`docs/topics/telemetry-settlement-contention/tasks.md:28` 为单独任务。任务 4 只等索引和写者兼容即可独立交付。T2 的 `checkpoint-upgrade` 先交迁移输入，`settlement-integration` 消费 A6 结果，随后 `upgrade-parity` 和 `scan-acceptance` 交回组合结果，任务 5 再交 T4 `load-control`。相邻锚点见 `docs/topics/incremental-ingest/tasks.md:48`、`docs/topics/incremental-ingest/tasks.md:133`、`docs/topics/incremental-ingest/tasks.md:139`、`docs/topics/incremental-ingest/tasks.md:145` 与 `docs/topics/helper-resident-service/tasks.md:80`。

## Round 4 — 2026-12-19

### 📋 文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 🟢 优点

- 同一 `TestI3Entry` 夹具分别注入「收尾待定、结算成功」和「收尾成功、结算待定」，可检出收尾早退跳过结算，或结算成功后丢失收尾错误。两例共同断言提交范围、用量终态和 `usageDone` 的顺序，以及后续会话投影、分类和双域结果。`docs/topics/telemetry-settlement-contention/tasks.md:100`
- 任务 3 按 T2 时序驱动隔离夹具，实际扫描入口的实施和验证由 T2 `settlement-integration` 承担。`docs/topics/telemetry-settlement-contention/tasks.md:98`、`docs/topics/telemetry-settlement-contention/tasks.md:100`、`docs/topics/incremental-ingest/tasks.md:135`

#### 📝 总结

- 评审者与方法：同一 Codex harness 的全新冷会话，GPT-6.2 Sol（high）。据主控派工，修复者使用 GPT-6.3 Astra。范围限于第 3 轮后的变化，按第 3 轮记录定位任务 3 新增的两个待定注入与断言，并核对相邻夹具及 T2 入口交接条款。`docs/topics/telemetry-settlement-contention/reviews/tasks.md:129`、`docs/topics/telemetry-settlement-contention/tasks.md:98`、`docs/topics/telemetry-settlement-contention/tasks.md:100`、`docs/topics/telemetry-settlement-contention/tasks.md:101`
- Reviewed state：分支 `t3/telemetry-settlement-contention`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。`tasks.md` blob 为 `1bb6932f611155c65e4999238be1fc52372a6840`，关联 `architecture.md` blob 为 `da858c30cb3a4ac58f424b864b5057e12b5cc76c`，`requirements.md` blob 为 `1cee7bb4d187a56b734aea0560a63b5c390d3460`。
- 证据命令与退出码：`git hash-object docs/topics/telemetry-settlement-contention/{requirements,architecture,tasks}.md`、`git rev-parse HEAD`、`git branch --show-current`、`python3 scripts/check-docs.py`、`git diff --check` 均为 0。T2 架构和任务文档的核对 blob 分别为 `3fff2a1a7e23efb80f1b45a256756896c57611cc` 和 `0fdc92468c8893b73ff40ea054b65ec50adcf2c3`。
- 未覆盖范围：第 3 轮已通过的其他段落、需求语义复评、实际扫描入口运行、Go 与 Swift 测试、装配查询执行计划、测量、真实 AgentDeck 状态及完成证据查询。

#### 上轮发现处置

- `TSC-R3-F1` `CLOSED`。两个夹具分支均明确断言用量域唯一一次结算，仅提交已证 OTel 接管并保留未证贡献，保存结果和待定错误后才通知会话域。会话域随后投影并分类，传播同一待定错误且不补结算。两域不报 `completed`，覆盖保持 `partial`，`watch.fingerprint.session` 不前进。生产入口由 T2 核验。`docs/topics/telemetry-settlement-contention/tasks.md:100`、`docs/topics/incremental-ingest/architecture.md:94`、`docs/topics/incremental-ingest/tasks.md:135`

## Round 5 — 2026-12-24

- 范围：只同步核心库迁移排号与次序的表述，不改其它要求、依赖、验收条件或任务范围。起因是一次跨专题的只读核对，发现各专题文档在 T2 新增任务 6a 之后没有同步。
- 现行排号（主控裁定，装配时以主控核定为准）：T1 42 → T2 基础步 43 → T8 两表 44 → T2 6a 45 → I3 仅在需要新增 DDL 时取实际前驱加一，现行排 46，否则不占号 → T7 取最后一个号。T2 6b、T3、T4、T6 不占号。各分支的号是具名常量的暂号。
- 执笔：OpenCode `openai/gpt-6.2-sol`（high）。评审：Antigravity `gemini-4-neon`（high），独立冷会话，不同 harness。
- 候选：HEAD `aa835c0a941ad24b1bb121dee9e698cee7846058`，文档 blob `4f8b37f08884cbb5158894bdd92a1cc90b1edf18`。
- 评审结论：PASS，评分 96/100。排号与算术逐条一致，三个专题之间互不矛盾；逐个 hunk 对照改前原文，没有改变含义的句子；与各分支的 schema 常量和迁移注册相符；引用的任务锚点都存在；没有把暂号写成不可变事实，也没有让人误以为 I3 一定占号。
- 发现：一条 P3 措辞建议，评审后由主控按建议原文改入，评审所见 blob 为 `e071d1b22c53cd2252f765221b47d79bb8a753d7`。任务 2「无需等待 T2 `settlement-integration` 或 `scan-acceptance`」恢复为修饰整项任务，与改前一致。
- 检查：`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh telemetry-settlement-contention`、`git diff --check` 均退出 0。未运行产品测试，本轮只覆盖文档表述。

Verdict: PASS
Completion gate: VERIFIED
