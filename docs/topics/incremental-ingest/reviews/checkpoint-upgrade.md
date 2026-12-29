---
status: active
topic: incremental-ingest
subject: checkpoint-upgrade
---

# checkpoint-upgrade 任务评审

## Round 1 — 2026-12-23

### 评审信息

- 结论：FAIL，综合评分 5.5/10。正常迁移、历史量保留、双向续迁和 Go／Swift 版本联动均有独立证据。显式迁移的错误成功回执、拒绝恢复前改写目标、只读与无效输入入口触发升级，阻断任务交付。
- 评审者：独立冷评审，只读；Codex `gpt-6.2-sol` high。实现者为 Claude `claude-opus-5-6` high。
- 候选：`t3/incremental-ingest-design`，HEAD `30e491ae585d8fa29da10293cb39df7b057f00b9`，未提交。指纹开始与结束均为 `c60b38212613d136d79b7f780a81568197c9b7cb`。
- 方法：对照任务 2、T1 持久化契约及 CLI 既有契约；在临时副本分别运行基线和候选，独立复现 CLI 与迁移反例，执行真实规模迁移、隔离 XCTest 和行为变异。
- 未覆盖：全仓套件、真实安装、任务 11 组合头及任务 12、13 的完整验收。

### 任务合同对照

| 条文 | 判定 |
| --- | --- |
| 核心 `42→43`、两库 serving `1→2` | 正常迁移通过 |
| 可重入、双向断点、失败回滚 | 正常续迁通过；预先损坏或超前的配对见 F1 |
| bytes/logical 覆盖、旧行、键冲突与错代拒绝 | 通过 |
| 容器证明、域清单、登记版本、捕获代和零成员 | 通过 |
| 会话独立逻辑游标和会话域待办 | F5 |
| 单槽有界冷读、跨进程、受控读失败 | 普通验证通过，race 下 3 项失败 |
| 只读打开、后台读取和损坏识别 | F2、F6、F7 |
| 受保护根首次升级、旧进程存活、锁序与续迁 | Go 夹具通过；Swift 重试分支见 F8 |
| `watch` 分域 | F4 |
| 备份实际版本、半迁移、空目标、清理 | Service 层通过；真实 CLI 见 F3 |
| Go／Swift schema 联动 | 通过 |

### 发现

#### II-T2-R1-F1 · P1 · 显式迁移可在会话库超前时改写核心并报告成功

- 位置：`cmd/agentdeck/main.go` 的 `state migrate` 路径，`internal/store/store.go` 的配对迁移入口。
- 条文：任务 2 与架构要求锁内核对两库实际版本，拒绝超前或损坏状态。
- 复现：自定义根放入 `42/1/3`，执行 `state migrate` 得到退出 0 和 `migrated:true`，磁盘变成 `43/2/3`。直接调用配对迁移时，超前或缺版本行的会话库虽被拒绝，核心也已从 42 升至 43。
- 真实触发可能性：较新版会话索引与旧核心混放，或会话索引损坏后按提示恢复时。后果不可逆，旧二进制随即失去核心兼容性。
- 建议：显式命令调用同一配对维护入口，在任何 DDL 前区分缺席、可迁、当前、损坏和超前；保留已验证配对在提交后中断时的逐库续迁。

#### II-T2-R1-F2 · P2 · 全局预处理在只读和输入拒绝之前升级

- 位置：`cmd/agentdeck/ownership.go` 的共享预处理，`cmd/agentdeck/main.go` 的 `mayMigrateState`。
- 条文：任务 2 把首次迁移接到可迁移写入口；CLI 规格要求交互输入预检先于存储访问，Hook 静默且有界。
- 复现：`--version`、无参帮助、`help`、空 stdin 的 `usage hook event codex` 均把 `42/1/1` 改为 `43/2/2`。非法 JSON 的 `usage stats --interactive` 两侧都退出 2，只有候选已升级。`hook setup/remove`、`shell setup/remove`、`telemetry enable/disable` 也进入预迁。
- 真实触发可能性：正常使用。升级后第一次查版本、自动化探测或客户端送来空 Hook 即触发，可能等待数十秒迁移，或使回退版本失去兼容性。
- 建议：只在已验证输入、确定需要持久写入的入口调用迁移；为帮助、版本、非法查看和无效 Hook 加 CLI 级反例。

#### II-T2-R1-F3 · P1 · CLI 备份改写来源，拒绝恢复前改写非空目标

- 位置：`cmd/agentdeck/main.go` 的备份创建与恢复入口及全局准入。
- 条文：架构要求旧版备份读取不改库、含会话混版拒绝、恢复仅在私有暂存迁移且非空目标不变。
- 复现：候选创建归档会把旧配套源从 `42/1/1` 改到 `43/2/2`，归档只记录新代。对 `43/2/1` 请求含会话备份会先补迁后成功。向非空 `42/1/1` 执行恢复，返回 `restore_target_not_empty`，但目标已变成 `43/2/2`。
- 真实触发可能性：正常使用。升级前留档、续迁前留档和误选非空恢复目录都能触发，拒绝不会撤销已提交的升级。
- 建议：导出使用可检查的原始代；恢复先执行目标准入，归档配对验证和迁移均放在暂存内；把 Service 层保护扩展到实际 CLI。

#### II-T2-R1-F4 · P2 · 仅用量 watch 进入会话库，且残留标记延长了依赖

- 位置：`internal/store/store.go` 的配对迁移预检，`internal/store/serving_generation.go`，`scanruntime.AcquireCoreMaintenance`。
- 条文：`cli-design.md` 约定 `watch --domains usage` 不打开也不创建会话库及其边车。
- 复现：旧配套上运行该命令，基线保持 `42/1/1`，候选将会话库升级到 2。两库提交后、删标前退出会留下 `2/2` 加残标；此时若会话库已损坏，仅核心维护失败。
- 真实触发可能性：首次使用旧状态即触发。残标叠加会话损坏属两个故障叠加。
- 建议：恢复用量域的单库边界，并明确配对升级在调用 watch 前完成的方式。可选方案见「需要决定的问题」。

#### II-T2-R1-F5 · P2 · 会话域待办只有表，两个契约入口仍拒绝会话域

- 位置：`internal/store/serving_generation.go`，`internal/ingest/replay_pending.go`。
- 条文：架构「分域待办与覆盖」要求 T2 启用 `MarkReplay`、`MarkSessionReplay` 的会话域写入。
- 复现：用合法 Claude 键、会话 ID 和会话库事务调用，两个入口都返回 `replay marker domain is not supported in the core database`。
- 真实触发可能性：现在没有用户影响。后续任务接入会话重放时，合法待办无法登记。
- 建议：交付会话库的持久标记入口，并保护空集合、域隔离和代际行为。

#### II-T2-R1-F6 · P2 · 部分只读入口把损坏的 serving 结构当作可读

- 位置：`internal/store/store.go` 的只读打开，`internal/store/serving_generation.go` 的版本读取。
- 复现：删除 v1 会话库的 `serving_generation` 单例行后，`OpenSessionsReadOnly` 仍成功。移除 `43/2/2` 会话覆盖表后，`ReadServingGeneration` 仍返回 `43/2` 且无错误。
- 真实触发可能性：需要库内单行或单表被人为删除，SQLite 自身故障不会产生这种形状。

#### II-T2-R1-F7 · P2 · 版本探测和拒绝路径仍会改动 SQLite 文件状态

- 位置：`internal/store/store.go` 的版本探测与打开准备。
- 复现：把主库与有效 WAL 复制到无 SHM 的隔离根，探测创建了 `sessions.sqlite3-shm`。对权限 `0644`、serving 为 3 的会话库运行 `session list`，返回 `schema_ahead`，文件权限已改为 `0600`。
- 真实触发可能性：需要手工复制带 WAL 而无 SHM 的状态，或把超前且权限放宽的索引放入状态根。副作用是生成 SQLite 的常规边车与收紧权限，不改数据。

#### II-T2-R1-F8 · P2 · 原生共享租约内重查只对待迁分支重入

- 位置：`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift` 的锁内重查。
- 条文：架构「受保护根首次迁移准入」要求锁内重查遇待迁、根变化或忙碌时释放租约并从入口重试。
- 复现（读源码）：锁内查询返回另一个根时，释放后直接返回第二个根；抛出忙碌错误时，释放后直接抛错。
- 真实触发可能性：忙碌分支在 CLI 正在迁移而 App 同时启动时可走到，迁移在真实规模下持续数十秒；一次刷新提前失败，后续刷新恢复。根变化分支需要两次查询之间恰好切换安装归属。

#### II-T2-R1-F9 · P3 · 全局 CLI 准入改动超出明列文件范围

- 位置：`cmd/agentdeck/ownership.go`。任务 2 为该接线列出的是 `main.go` 和 `desktop_state_location.go`。
- 可见后果已由 F2 的反例覆盖。建议把迁移调用收回已批准的写入口。

### 需要决定的问题

- 仅用量 watch 遇到未升级状态时的行为：保持严格分域并要求先完成配对升级，或批准一次性的会话库访问例外，或改为会话先提交、核心版号最后推进。
- 被动写入遇待迁状态：`quota capture` 在旧核心下跳过；合法 Hook 是否同样跳过旧状态。

### 迁移矩阵与真实规模

| 场景 | 结果 |
| --- | --- |
| 旧库启动、全新建库、重复迁移 | `42/1/1 → 43/2/2`，新建与升级的表、索引、触发器布局一致，重复迁移保持已提交状态 |
| 核心先提交、会话先提交 | 两种有效半迁移均可补齐，混版 serving 读取拒绝 |
| 核心或会话事务注入失败 | 失败库的旧行和结构保留，解除故障后续迁 |
| 新旧归档 | 旧 CLI 把旧配套档恢复为 `42/1/1`，新版恢复同档为 `43/2/2`；旧版恢复新归档退出 1 并报 `schema_ahead` |
| 冻结语料副本 | 候选迁移 `42/1/1 → 43/2/2` 耗时 21.37 秒 |

真实规模迁移前后均有 201,973 条用量事件，两库各 7,343 条覆盖记录且摘要一致，八列 token 合计前后相同。

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh`，按顶层用例计数（通过／失败／跳过）。

| 命令或包 | 结果 |
| --- | --- |
| 候选任务 2 组合命令，含 store、backup 整包 | 2397／12／16 |
| 基线 sessionorigin、scanruntime、cmd/agentdeck | 851／13／6 |
| `-tags agentdeck_acceptance` 的迁移、备份和原生上限选择器 | 11／0／0 |
| `-race` 定向 platform、store、scanruntime | 8／3／0，3 项 store 用例为时限或欠证 |
| `make vet`、`git diff --check HEAD --` | 通过 |
| 桌面夹具校验与 Foundation 验证器 | 通过 |
| 隔离 `xcodebuild test` 的九个任务选择器 | 9／0／0 |

候选的 12 项普通失败与基线逐项相同，来自已并入的 T1 分支，归 T1 整包回归修复线；候选没有新增失败。带 acceptance 标签的入口清单用例在基线与候选报出同样 13 个未覆盖入口。

### 变异

17 项有效变异均出现 `--- FAIL` 且正常编译，覆盖修订推进、双向续迁、事务回滚、只读与后台升级拒绝、续迁标记、覆盖端点、混版导出、归档伪报、升级准入、容器复验和升级独占。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## 主控对 Round 1 发现的处置

按真实触发可能性筛选，2026-12-23。

| 发现 | 处置 | 理由 |
| --- | --- | --- |
| F1 | 修 | 后果不可逆，单一条件即可触发 |
| F2 | 修 | 正常使用触发 |
| F3 | 修 | 正常使用触发 |
| F4 | 修：启动时先完成配对升级，之后每轮只读写用量库 | 用户 2026-12-23 选定「先升级再开始」；`cli-design.md` 既有条文需加首次升级例外；残标叠加会话损坏属两个故障叠加，不单独处理 |
| F5 | 修，或由作者指出任务清单中明确承接的后续任务 | 架构条文明示由 T2 启用 |
| F6 | 不修，关闭 | 只在人为删行删表的数据下成立 |
| F7 | 不修，关闭 | 需手工拼出的状态，副作用不改数据 |
| F8 | 修忙碌分支的有界重入；根变化分支随同处理 | CLI 迁移期间 App 启动即可走到 |
| F9 | 随 F2 关闭 | 迁移调用收回写入口 |
| race 下 3 项 store 用例 | 作者核对 CI 是否以 race 运行它们，是则加固用例，不改产品读预算 | 本机 race 约慢两倍 |

## Round 2 — 2026-12-23

### 评审信息

- 结论：FAIL，综合评分 6.5/10。Round 1 的显式迁移、备份、会话域待办与 Swift 重入问题已有实质改善；新增一项 P1、四项 P2。
- 评审者：独立冷复评，新会话，只读；Codex `gpt-6.3-astra` high。实现与修复者为 Claude `claude-opus-5-6` high。
- 候选：`t3/incremental-ingest-design`，HEAD `30e491ae585d8fa29da10293cb39df7b057f00b9`，58 个未提交代码文件，+7310/−715。指纹开始与结束均为 `b727876e406b0dd114dd043217b3216ca1886652`。
- 依据的后续决定：产品负责人 2026-12-23 选定仅用量 watch 启动时先完成一次配对升级；同日选定会被记录的 `usage hook event` 遇旧状态先完成配对升级再写入，取代此前「静默跳过」的裁定。`quota capture` 保持静默跳过。
- 未覆盖：全仓、全量 race、全量 macOS、真实安装、真实账号、真实客户端 Hook、冻结语料。

### Round 1 发现的关闭判断

| 发现 | 判断 | 依据 |
| --- | --- | --- |
| F1 | 关闭 | 超前会话库、缺版本行、超前核心库的拒绝矩阵通过，移除最终配对检查的变异被击杀 |
| F2 | 部分关闭 | 版本、帮助、非法输入、空 Hook 等原反例通过；输入拒绝与无改动操作仍提前升级，见 `II-T2-R2-F4` |
| F3 | 关闭 | 旧配套导出、混版导出拒绝、非空恢复目标保护通过 |
| F4 | 未关闭 | 正常首次升级与后续单域隔离通过；迁移中断形成的 WAL 使启动检查漏判，见 `II-T2-R2-F1` |
| F5 | 关闭 | 会话域待办经独立事务写入会话库，域隔离、闭包与代际用例通过 |
| F6、F7 | 按裁定关闭 | 未重新提出 |
| F8 | 关闭 | 忙碌、根变化、持续忙碌、持续变化与其他错误下释放与重入符合要求 |
| F9 | 关闭 | 归属入口已无候选改动，迁移收回写入口 |

### 新发现

- `II-T2-R2-F1` · P1 · 会话库迁移被终止后，迁移自身写出的 WAL 使仅用量 watch 漏掉续迁。核心提交时记录的续迁标记是会话库主文件与 WAL 的大小和修改时间；会话事务未提交就可能写出 WAL，标记失配不能证明升级完成。用 45,000 条合成检查点、在 WAL 写出后终止 Hook 子进程即复现：核心探测报告无需升级，`watch --domains usage` 发出 `scan_completed`，磁盘仍是核心新、会话旧。小夹具不触发。真实触发只需一次中断。未见用量数字算错，但违反「配对完成后才开始」的决定。要求：有未决迁移记录时，启动准入必须确认会话库的实际提交版本；保留正常完成后每轮不碰会话库的约束；加入能产生 WAL 溢写的真实进程中断回归。
- `II-T2-R2-F2` · P2 · `SessionEnd` 的状态锁等待超过 1 秒预算。Hook 截止时间传给了共享归属、迁移独占与扫描锁，迁移内部与最终事件写入取状态锁仍用默认 5 秒。当前库持锁实测等待约 5.2 秒；旧配套在锁 1.8 秒后释放仍启动升级。有其他状态写者即触发。要求：同一绝对截止时间覆盖所有取锁路径；锁已取得后的迁移仍允许跑完。
- `II-T2-R2-F3` · P2 · Hook 忽略配对升级失败，只凭核心库已新继续写入。半迁移、会话迁移失败或扫描锁超时后仍写入事件。要求：区分无需升级、成功完成、其他写者已完成、升级失败四种结果；失败后只有重新确认配对可用才写入；核心库已提交后的真实事务失败保留可恢复断点并停止事件写入。
- `II-T2-R2-F4` · P2 · 输入拒绝与可预知的无改动操作仍触发首次升级。实测：`provider add` 空凭据、元数据冲突、完全相同的重复请求；`credential add` 指向不存在的 provider 与完全相同的重复请求；`quota sample start/finish/cancel` 未知会话；`extension release` 未接管扩展；状态栏额度开关已处于目标状态。日常使用即触发。`price update` 读到坏文件会持久化失败记录，属实际写入，不在此列。要求：把旧库上可完成的计划计算、存在性检查、无操作判定与必要的凭据读取前置，确认需要写入后才升级，写入路径再复核。
- `II-T2-R2-F5` · P2 · `shell setup` 与 `shell remove` 在旧核心库上直接增删偏好设置，版本号不变而数据库内容变化；命令树用例只比较版本号，未识别。正常使用即触发，违反架构对待迁移状态下普通持久写入口不得单库绕行的约束。

### 观察

- 当前核心库配超前会话库时仅用量 watch 只处理核心库，未见误写；该组合需混放状态。
- Swift 重入的 60 秒是重试窗口而非整个调用的硬截止。
- `quota capture` 保持跳过有实现依据：后续合格帧可以补上当前读数并结算仍有效的测量请求；退出前最后一帧、跨重启帧与已换号的读数不保证恢复原始采样时点。
- Hook 超时数字已对照两家客户端的官方文档核实：普通命令 Hook 默认 600 秒，Claude 的 `SessionEnd` 默认 1.5 秒；AgentDeck 写入的条目没有设置 `timeout`。

### 命令与结果

Go 均经 `bash scripts/run-go-test.sh`，带 `-timeout 60m -p 1`，按顶层用例计。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `internal/store` 整包 | 267 | 0 | 3 |
| `internal/backup` 整包 | 53 | 0 | 0 |
| `internal/ingest/...` | 155 | 0 | 0 |
| `internal/installation` 整包 | 24 | 0 | 1 |
| `internal/platform` 整包 | 56 | 0 | 0 |
| `cmd/agentdeck` 定向 | 76 | 1 | 0 |
| 验收标签的配对迁移 | 5 | 0 | 0 |
| store 定向 race | 4 | 0 | 0 |
| 隔离 macOS XCTest | 10 | 0 | 0 |

`cmd/agentdeck` 的 1 项失败是已知基线 `TestSessionOnlyWatchClassifiesWhileIdentityIsPending`，由已交付的另一条修复线解决，尚未并入本分支。`make vet`、`git diff --check` 通过。

### 变异

独立变异 12 项：击杀 11 项，均有 `--- FAIL` 且正常编译；存活 1 项为移除 `scan-worker` 命令层升级，运行时入口仍会准入升级，属冗余保护。

### 主控处置

五项全部修。F5 的规则定为：`shell setup` 与 `shell remove` 属于持久写入，确有偏好变更要写时先完成配对升级再写；没有变更时不升级、不写库。命令树用例改为同时比对数据库内容。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 3 — 2026-12-23

### 评审信息

- 评审者：Antigravity gemini-4-neon，high，全新冷会话，只读（请求 `v0110-t2-task2-rereview-r3-02`）。作者：Claude claude-opus-5-6。
- 同一轮先派出的 Codex 会话（请求 `v0110-t2-task2-rereview-r3-01`）在开始数分钟后被提供方的内容过滤终止，没有产出结论；它留下的一条线索（核心库缺席时启动检查是否跳过会话库版本）写入了本次说明。
- 候选：HEAD `30e491ae585d8fa29da10293cb39df7b057f00b9`，起止指纹均为 `733e1131a61a52de7f7b807d076aba0d776ed9c0`（66 个文件，+8478/−925，不含 docs）。
- 评分：8.5/10。

### 第二轮发现

| 编号 | 状态 | 依据 |
| --- | --- | --- |
| II-T2-R2-F1 | 部分关闭 | 迁移进程中途退出后的续迁已闭环：200 行与 50,000 行检查点的库在会话库迁移期间被终止（后者留下超过 4 MB 的未提交 WAL），随后两个仅用量 watch 同时续迁，均收敛到 43/2/2 且标记清空，检查点完好。标记与核心库升版在同一事务内提交，清标只在会话库提交并确认无待迁后执行，没有其它读者把标记当证明。核心库缺席的路径未通过，见 R3-F1。 |
| II-T2-R2-F2 | 关闭 | 同一个绝对期限贯通归属锁、扫描锁、迁移内状态锁与最终写入的状态锁；已取得锁后的迁移不被期限中断。 |
| II-T2-R2-F3 | 关闭 | Hook 区分无需升级、本进程完成、他方已完成与失败；失败且两库未确认可用时不写事件，核心库已提交而会话库失败时保留续迁断点。 |
| II-T2-R2-F4 | 关闭 | 预检只在待迁且核心库存在时以只读连接执行，升级后沿正常写路径再查一遍。十三个拒绝或无改动入口在 schema 41 上执行前后，两库主文件的摘要一致。预检只查询 schema 40 及以前已有的表与列，遇到缺表缺列转入正常升级路径。列为「仍先升级」的入口均确有写入。命令树豁免清单无遗漏。 |
| II-T2-R2-F5 | 关闭 | 偏好未变时不升级不写库，有变更时先成对升级再写。 |

作者自查的两处回归均已修好：当前库的 `SessionStart` 对状态锁的等待保持 5 秒且登记超前版本；程序路径更换后重装状态栏保留核心库保存与失败补偿。

### 清单外文件

`internal/provider/service.go`、`internal/quota/{sample,antigravity_sample,alerts}.go`、`internal/desktop/{desktop,quota_sample}.go`、`internal/session/session.go`、`internal/store/session_origin.go` 与 `cmd/agentdeck` 的相关入口：改动是把检查与写入拆开或新增只读函数，schema 43 下与基线等价。两处无害差异：同值的 `provider set-wrapper official` 不再重复写设置；`provider use` 在两类输入同时无效时报错先后不同。与额度专题共享的两个文件只有纯新增：`internal/quota/alerts.go` 新增 `SettledAcknowledgements`，`internal/desktop/desktop.go` 新增 `IdleQuotaRefresh`，未改既有函数体。

### 作者自述的两条限制

- 迁移开始后会话库自身的忙等仍是 5 秒：到达该处前已持有扫描锁，受保护根还持有独占归属锁，只有自定义根上恰有非扫描的会话写者才会命中；后果是保留可续迁的断点。可接受。
- `SessionEnd` 遇状态锁被占且核心库超前时不登记超前记录：无数据风险，下一次无竞争的事件会登记。可接受。

### 新发现

| 编号 | 级别 | 内容 |
| --- | --- | --- |
| II-T2-R3-F1 | P1 | 核心库文件不存在而旧会话库存在时，`CoreMigrationPending` 返回 false；仅用量 watch 新建 43/2 的核心库，不做会话配对也不写续迁标记，在 43/2/1 上报告扫描完成，之后不再补迁，而服务代读取、桌面快照与含会话的备份都把该根当作半迁移状态拒绝。这种起点由单条正常命令产生：基线二进制在空状态根上执行 `session list`、`session search`、`session exclude` 或 `session show`，都只建出 schema 1 的会话库。 |

### 验证

- 顶层用例计数（通过/失败/跳过）：`internal/platform`、`internal/installation`、`internal/store`、`internal/provider`、`internal/session` 整包合计 700/0/4；`cmd/agentdeck` 升级准入、Hook、命令树定向 52/0/0；`internal/desktop` 与 `internal/quota` 定向 119/0/0；`internal/scanruntime` 迁移定向 4/0/0；验收标签下状态迁移用例 5/0/0。`make vet` 与 `git diff --check` 通过。
- 独立变异 14 个，全部出现真实失败行。
- 未验证：全仓测试、race、`internal/backup` 整包、Swift 用例（仅阅读评审）、真实语料。

### 主控处置

R3-F1 修：核心库不存在时委托成对判断，全新空根上仅用量 watch 仍不创建会话库；一并排查其它只看核心库的写入口。修复发回作者线程（请求 `v0110-t2-task2-repair-r3-01`）。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 4 — 2026-12-23

- 评审方式：独立冷会话复评，Claude opus-5-6（high），全新冷会话，未读取作者线程。作者同为 Claude opus-5-6；同 harness 冷会话的依据：Antigravity 周额度仅剩约一成，Codex 在本候选源码上被提供方内容过滤终止过一次。范围限定为第三轮 II-T2-R3-F1、作者本轮追加的两处同类入口修复、一处既有测试放宽与回归。
- 候选：HEAD `30e491ae585d8fa29da10293cb39df7b057f00b9`，指纹 `8dd9a14eeef9ec734dba259eebe1c990baf5fdeb`，开始与结束一致。
- 评分：9.3/10。

### 判定

| 项目 | 结果 | 依据 |
| --- | --- | --- |
| II-T2-R3-F1 | 关闭 | 旧二进制的会话命令只建出旧会话库后，候选的仅用量 watch 把两库成对升到当前版并清空续迁标记；第二次运行不再改动会话库及其边车；旧会话库里的排除项保留；全新空根不建会话库；六万行检查点的会话库升级中途被强杀后，由两个 watch 续迁完成，行数完好。 |
| 新建核心库写续迁标记 | 正确 | 仅在会话库已有内容时写入；先建核心库再建会话库时标记始终为零；标记残留时只多看一次会话库版本，不会凭空建库。 |
| 查询命令与 `backup create` 成对升级 | 正确 | 无核心库加旧会话库时成对升级；两库都是当前版时主库文件内容不变；两库都不存在时与基线一样只建核心库；空口令在升级前被拒；对已有的旧配套不升级。 |
| 既有隔离用例的放宽 | 可接受 | 只放行第一个窗口的存在性检查，此时会话库文件不存在；之后任何窗口的访问、以及第一个窗口建出会话库都仍判失败。四个针对性变异全部被该用例击杀。 |
| 作者自述的两条限制 | 属实且无害 | 核心库为空文件时查询命令先建完核心库并留标记，之后的仅用量 watch 或扫描补齐会话库，其间含会话的备份被拒绝而不写出错误数据；会话库先建、核心库后建时标记多留一次。 |
| 第一至三轮已关闭项 | 无回退 | 升级准入、预检、Hook 期限、备份、超前或损坏配对、受保护根迁移的定向用例通过。 |

独立变异 11 个，全部出现失败断言且构建成功。

### 验证

- 顶层用例计数（通过/失败/跳过）：`internal/store` 整包 268/0/3；`cmd/agentdeck` 升级准入与命令树 3/0/0（另 400 个子用例通过），仅用量 watch、隔离、备份、旧状态 11/0/0，Hook、清除索引、备份 21/0/0，其余 watch、shell、覆盖 49/1/0；验收标签下状态迁移与入口清单 5/1/0。
- 遇到的六个失败在 HEAD 干净副本上同样失败，与候选无关：`TestSessionOnlyWatchClassifiesWhileIdentityIsPending`、`TestOwnershipPackageEntrypointInventory`、`TestTelemetryImportRetractionReachesTheSessionIndex`、`TestTelemetryImportReportsIncompleteSourceIdentityAndRecovers`、`TestIntegratedAcceptanceIncrementalEqualsFullRebuild`、`TestCodexSessionTreePrivacy`。
- 未验证：全仓测试、race、`internal/backup` 整包、Swift、真实语料与真实安装。

### 观察

- 升级超过锁等待上限时，同时启动的另一个 watch 报状态忙并提示重试；已有核心库的旧配套同样如此，非本轮引入。
- 续迁标记残留叠加会话库之后损坏时，仅用量 watch 拒绝启动，清除会话索引后恢复。
- 判断函数两次读取版本之间的窗口只由读代码得出，未复现。
- 空根并发首次建库时 watch 偶发报缺表，基线与候选频率相同，属既有问题。
- 稳定规格里「仅用量 watch 从不打开会话库」的措辞尚未补首次升级例外。

### 主控处置

- 无计入结论的发现。前四条观察不处理：前两条为既有行为或多重故障，第三条未复现，第四条基线相同。
- 规格措辞同步在本任务提交后随即安排，不改变候选。

### 任务节 L3 验证

评审各轮只跑定向用例。任务节点名的完整命令集在同一候选上由独立的验证 Worker（Codex gpt-6.3-astra，不修改文件）执行，开始与结束指纹均为本轮候选指纹。

- 十一个 Go 包整包（顶层用例，通过/失败/跳过）：2414/12/16。十二个失败全部在 HEAD 干净副本上同样失败或在上文已对照的名单内，无候选引入的失败。本轮新对照的七个：`TestAntigravitySettledServingSharesNativeFailures`、`TestServingSettledUpdatePlansOnceAndMatchesOrdinaryOracle`、`TestIdentityPendingStillClassifiesReadableSessions`、`TestIdentityIncompleteInventoryCannotReportCompleted`、`TestRoundsBackfillRequestFactsOnce`、`TestLateRolloutRevokesCodexMaintenance`、`TestCodexSessionTreeTelemetryOwnershipPreservesScope`。
- 任务节点名的七组选择器全部执行；其中请求事实一组有一个失败，即上述回填用例，HEAD 相同。
- Swift 夹具校验五个夹具通过，Foundation 校验器通过。
- 原生测试 9/0/0，四个具名方法在共享、App、Widget 三个目标上逐项通过。
- `make vet` 通过。
- 迁移与锁相关三个包的 race：457/7/4，未报告数据竞争。五个失败在 HEAD 上相同；另两个是本任务新增的迁移用例 `TestIncrementalIngestMigrationResumesEitherHalf` 与 `TestIncrementalIngestMigrationNeverStartsFromReadsOrBackgroundOpens`，在高负载下超出读取版本的两百毫秒期限，负载下降后以相同期限与 race 参数复跑通过。
- 未执行：全仓测试。

主控处置：两个新增用例对负载敏感的时限在本任务提交后随即加固，不改变产品语义。topic 分支 HEAD 上既有的失败用例须在专题合入前全部解决，由后续任务与专题收口承接。

Verdict: PASS
Completion gate: VERIFIED
