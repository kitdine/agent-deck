---
status: active
topic: opencode-support
subject: source-snapshot
---

# source-snapshot 任务评审

## Round 1 — 2026-12-23

### 评审范围与结论

- 专题 `opencode-support`，任务 1 `source-snapshot`，第 1 轮独立冷评审。
- 评审者为 Codex，实际模型 `gpt-6.3-astra`，推理档位 `medium`。作者为 OpenCode 上的 `gpt-6.2-sol`（high）。
- 基线为 `839154fd3c2d56ae4c57ad18ac62519eb80e21ba`，分支为 `t3/opencode-usage-design`。
- 开始指纹 `e66b4ca900e407610d17af1065333a6190ef858b`，结束指纹相同（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）。
- **结论 FAIL，评分 72/100。** 两项 P1 行为缺陷、一项 P2 测试缺口。候选测试全部通过，但独立合成库复现了只读访问创建辅助文件，以及合法 checkpoint 导致有效快照被拒绝。

### 方法与执行证据

对照 `docs/topics/opencode-support/tasks.md`、`requirements.md`、`architecture.md` 及 `versioned-client-adapters` 的数据库快照与覆盖契约，检查候选实现、测试断言和公共接口。使用临时 HOME、受限 PATH、合成 SQLite 库和临时源码副本开展验证。

| 验证命令 | 执行数 | 通过数 | 跳过数 |
| --- | ---: | ---: | ---: |
| `scripts/run-go-test.sh ./internal/ingest -run '^TestOpenCodeSnapshot'` | 34 | 34 | 0 |
| `scripts/run-go-test.sh -race ./internal/ingest -run '^TestOpenCodeSnapshot'` | 34 | 34 | 0 |
| `scripts/run-go-test.sh ./internal/ingest` | 423 | 423 | 0 |
| 临时副本中评审者自写的两条复现用例 | 2 | 0 | 0 |

执行数包含顶层测试与子测试。独立复现的两个失败均为明确的行为断言失败，没有编译失败或超时。未打开真实 OpenCode 数据库、真实 AgentDeck 状态或语料库。临时副本及诊断目录已清理。

### 逐项判断

| 任务要求 | 判断 | 证据及边界 |
| --- | --- | --- |
| 标准 HOME 发现、XDG 改道隔离 | 通过 | `DiscoverOpenCode` 仅拼接传入 HOME 下的标准路径。连接 Hook 对标准库和改道库分别计数，覆盖仅改道库和两库并存。 |
| 显式格式登记与健康端隔离 | 通过 | 扩展调用方 Registry，未修改共享默认登记，覆盖重复登记及健康端发现。 |
| SQLite 单连接、单读事务、一致视图 | 部分通过 | `mode=ro`、`query_only`、单连接及事务内投影成立。辅助文件写入见 F1。 |
| 未 checkpoint 的 WAL 提交可见 | 通过 | `TestOpenCodeSnapshotPinnedWAL` 检查存在已提交 WAL 帧，并读取预期消息值。 |
| 第二连接追加、原位更新、跨表更新 | 部分通过 | 三个现有子用例均验证原读数、令牌和下次捕获。合法 checkpoint 近邻场景失败，见 F2。 |
| 取消、错误、换库、失效视图、错令牌释放 | 通过已测路径 | 拒绝路径调用 `Close`，回滚事务并关闭连接池。 |
| 缺库、未知布局、event 空表或缺表 | 通过 | 缺库单独分流，旧布局、错误列类型、主键、外键及序号唯一性异常均有拒绝用例。 |
| 首次登记与重新打开 | 通过 | 覆盖无历史、空观测、首次非空、待完成会话后续完成以及不完整或冲突登记。 |
| 同库移动、恢复、历史投影 | 通过任务 1 范围 | 同对象移动保留键，复制恢复需要唯一已接受投影及执行锚点，历史投影返回 `Historical`。实际防止旧账回滚由任务 3 消费该证明。 |
| A → 已证独立 B → A、未知替换隔离再复证 | 通过已测路径 | 验证独立建库的连续 WAL 证据、同号隔离、部分副本拒绝、原库恢复及历史键复用。 |
| 逻辑键、长度、同长度修订、缺失与零、摘要顺序 | 通过 | 非空 UTF-8、无填充 base64url、512 字节边界和非法输入有覆盖。 |
| 存活枚举与会话域 | 通过 | 用量清单按 Stored 排序，不产生缺席键。会话域返回空清单。 |
| 三种容器状态及独立证明 | 通过 | `ObservedEmpty`、`FirstAdmission`、`KnownLineage` 由 Capture 独立返回。 |
| 首次空观测及已证同库零成员 | 部分通过 | 两类空清单均检查零成员及空输入摘要。已证同库零成员缺少拒绝路径验证，见 F3。 |
| T1 公共接口适配 | 通过当前边界 | Capture、Enumerate、Read、Revalidate、RevalidateContainer 及 Close 满足当前签名。未发现任务 3 必须修改现有导出签名的确定性障碍。 |

### 发现清单

#### OC-T1-R1-F1 · P1 · 只读捕获会在用户数据库目录创建 WAL 和 SHM 文件

- 文件 `internal/ingest/opencode_snapshot.go:466-509`。
- 触发路径：OpenCode 使用 WAL 模式，随后正常退出，最后一个写连接已关闭并清理辅助文件。AgentDeck 对仍处于 WAL 模式的主库执行 Capture。
- `mode=ro` 和 `query_only` 无法保证 SQLite 不创建共享协调文件。合成库在捕获前确认 `-wal` 和 `-shm` 均不存在，Capture 成功后出现两个新文件（`-wal` 0 字节，`-shm` 32768 字节）。
- 影响：仅读取用量就修改第三方应用的数据目录。现有测试保持写连接打开，未覆盖此生命周期。
- 建议：为无辅助文件的静止 WAL 库建立能够证明无源端写入的一致读取路径；无法安全获得视图时返回来源不可用。活动 WAL 库仍须读取已提交内容，不能统一使用 `immutable=1`。增加捕获前、捕获期间及关闭后的辅助文件存在性与变化断言。

#### OC-T1-R1-F2 · P1 · 正常被动 checkpoint 使仍有效的捕获视图无法提交

- 文件 `internal/ingest/opencode_snapshot.go:565-571`、`1289-1313`。
- 触发路径：读事务固定 WAL 上界后，第二连接提交同库更新，随后由写者执行 `PRAGMA wal_checkpoint(PASSIVE)`。SQLite 将旧读者允许的前缀回写主库，原读事务仍能读取捕获时的数据。
- `pending` 将主文件 generation 的变化直接判为 `ErrSourceChanged`，没有区分合法 checkpoint 和不连续恢复。复现中 18 帧有 17 帧完成回写，原事务直接查询仍得到旧值，随后容器复验失败。相同的检查也用于成员复验。
- 影响：正常写入期间有效捕获被拒绝，持续写入和频繁 checkpoint 时可能反复重捕。
- 建议：基于原事务有效性、已打开对象和可核实的 SQLite/WAL 连续性区分合法回写与替换，保留对不连续恢复的拒绝能力。增加写者 checkpoint 后原成员、容器复验及下一轮新值可见的回归测试。

#### OC-T1-R1-F3 · P2 · 已证谱系零成员绕过容器复验的变异未被测试发现

- 文件 `internal/ingest/opencode_snapshot_test.go:708-742`、`744-829`。
- `TestOpenCodeSnapshotKnownEmptyAndNoAbsentKeys` 对已证同库删除至零成员只验证正常复验成功。拒绝矩阵均以无历史登记建立快照。
- 在 `RevalidateContainer` 入口注入「`KnownLineage` 且零成员时直接返回成功」的变异后，全部 `TestOpenCodeSnapshot` 34/34 通过。
- 建议：复用连续 WAL 删除至零成员夹具，对 `KnownLineage` 单独执行换对象、视图失效、取消、错清单、错登记版本和谱系证明冲突矩阵；确认零成员复验调用次数为零、容器复验实际执行，以及拒绝后连接释放。

### 对象证明与恢复风险判断

`internal/ingest/opencode_snapshot.go:176-190` 使用卷标识、文件对象号和 Darwin 出生时间构成对象证明，`309-377` 继续检查历史投影、执行锚点及 WAL 连续性。VACUUM 或原位迁移可能保持文件身份，但对象身份本身不足以延续已有执行谱系；换文件迁移、复制恢复和 Time Machine 恢复后证明不足时的主要风险是隔离重捕。未取得出生时间导致错误认领同库的复现，不单列发现。

### 变异验证

| 编号 | 变异 | 结果 |
| --- | --- | --- |
| M1 | 移除新增 WAL 帧的 pending 判断 | 已击杀：`--- FAIL: TestOpenCodeSnapshotPinnedWAL`（`append`、`update`、`updateBoth`） |
| M2 | 将历史恢复的 Historical 标志固定为 false | 已击杀：`--- FAIL: TestOpenCodeSnapshotLineageRestoresAndHistorical` |
| M3 | 移除容器清单相等性检查 | 已击杀：`--- FAIL: TestOpenCodeSnapshotRevalidationRejectsAndReleases/manifest` |
| M4 | 已证谱系零成员直接返回复验成功 | 存活，34/34 通过，对应 F3 |

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-23

### 评审范围与结论

- 评审者：Claude Code，独立冷会话，实际模型 `claude-opus-5-6`，派发档位 high。作者与修复者为 OpenCode 上的 `gpt-6.2-sol`。
- 基线 `839154fd3c2d56ae4c57ad18ac62519eb80e21ba`，分支 `t3/opencode-usage-design`。
- 开始指纹 `516b4accae055a4d37684df491bc369ada45875b`，结束指纹相同。候选只有两个新文件，`vendor`、`go.mod`、`go.sum` 无改动。
- **结论 FAIL，评分 76/100。** `OC-T1-R1-F1` 与 `OC-T1-R1-F3` 关闭，`OC-T1-R1-F2` 未关闭：修复依赖的页头比对与 SQLite 的 checkpoint 规则不符，合法 PASSIVE 回写仍会被拒。

### 方法与执行证据

对照任务定义、架构「按捕获上界提交」及 vendor 内的 SQLite 源码（WAL 读锁、WAL 重启、checkpoint）检查候选。独立用例放在临时源码副本，写者为单独的 Python SQLite 进程；候选自带用例只覆盖同进程写者。夹具全部是合成库。

| 验证命令 | 执行数 | 通过数 | 跳过数 |
| --- | ---: | ---: | ---: |
| `scripts/run-go-test.sh ./internal/ingest -run '^TestOpenCodeSnapshot'` | 54 | 54 | 0 |
| `scripts/run-go-test.sh -race ./internal/ingest -run '^TestOpenCodeSnapshot'` | 54 | 54 | 0 |
| `scripts/run-go-test.sh ./internal/ingest` | 443 | 443 | 0 |

跨进程压力测试由写者持续提交，同一事务更新会话行与消息行，同进程另有默认 VFS 的核心库并发写入。2 ms 间隔：捕获并复验通过 403、捕获被拒 80、复验被拒 23；50 ms 间隔：460、3、5。没有读到两行不一致的视图；加 `-race` 再跑无竞态报告。

### 旧发现处置

| 编号 | 处置 | 依据 |
| --- | --- | --- |
| `OC-T1-R1-F1` | 关闭 | 第 1 轮反例转为通过；各路径捕获前后目录的文件名、大小、修改时间均不变 |
| `OC-T1-R1-F2` | 未关闭 | 不触及 page 1 的回写已通过；page 1 在边界两侧都有版本时仍被拒，见 `OC-T1-R2-F1`、`F2`、`F3` |
| `OC-T1-R1-F3` | 关闭 | 对应变异被六个子用例全部击杀 |

零写入与读取结果：静止 WAL 库与 DELETE 模式静止库成功；活动库（部分回写、全部回写、TRUNCATE 后）成功；写者被杀后遗留 `-wal` 与 `-shm`、只有其一、热 journal 均返回来源不可用；检查与打开之间写者启动或退出时拒绝本轮；以上情形目录均无变化。`immutable` 路径没有发现读到不一致内容后仍通过复验的情况。崩溃遗留的 WAL 在没有存活连接时 SQLite 返回 `READONLY_CANTINIT`，候选转为来源不可用。

格式解析：WAL 头与帧头的大端字段、salt 偏移、SHM 双份头的校验和、原生字节序及 `nBackfill` 偏移均与 vendor 源码一致。换对象、换 WAL、截断 WAL、无回写进度的原位改写仍被拒绝。「外部程序原位改写主库页面后活动写者完成合法回写」的序列会被放行，但它要求直接覆盖正在使用的数据库文件，本身就会损坏库，不列为发现。

### 对自定义 VFS 的意见

有必要保留。它挡住两条具体路径：其一，写者在最后一次检查之后退出时，`mode=ro` 下 SQLite 仍以 `READWRITE|CREATE` 打开 WAL，不剥离这些标志源目录会出现 0 字节的 `-wal`，仅加 `readonly_shm` 同样出现；其二，读取 `nBackfill` 时借用 SQLite 已持有的 SHM 映射，另开并关闭 SHM 描述符会释放本进程的 POSIX 锁。静止库只靠 `immutable` 加前后复核即可。

内存与并发未发现错误：结构体按值复制，`FszOsFile` 只追加一个指针字；回调使用传入的 `tls`；注册由 `sync.Once` 保证一次且不设为默认 VFS，其它连接不受影响。升级脆弱性中等、可接受：`modernc.org/sqlite/lib` 是生成代码，仓库的 `internal/store` 等处已直接使用；字段改名会编译失败，回调签名变化只能靠活动库用例在运行时发现。

### 新发现

#### OC-T1-R2-F1 · P1 · 页头比对与 SQLite 回写规则不符，常见写入后的合法 checkpoint 仍被拒

- 文件：`internal/ingest/opencode_snapshot.go:739-746`、`755-797`。
- 原因：`checkpointHeader` 假定回写后主文件头等于边界内最后一个 page 1 帧。SQLite 对每页只看整个 WAL 中的最新版本；若最新版本在边界之后就跳过该页，主文件头保持不变，候选判为来源已变。
- 序列：活动 WAL 库中 page 1 在已提交前缀内有一个版本，AgentDeck 捕获；写者插入一条使库增长的消息；写者执行 `PRAGMA wal_checkpoint(PASSIVE)`；原事务仍读到捕获时的值，成员复验返回来源已变。确定性复现。
- 影响：该次捕获此后一直无法提交。写入新消息是 OpenCode 的常规行为。
- 建议：主文件头应允许等于基线页头或边界内任一 page 1 帧的页头；增加对应用例，写者用独立进程。

#### OC-T1-R2-F2 · P2 · WAL 已全部回写时捕获，下一次普通提交就使有效视图被拒

- 文件：`internal/ingest/opencode_snapshot.go:730-734`、`815-818`。
- 序列：WAL 全部回写且写者保持打开；AgentDeck 捕获，读者持有 0 号读锁；写者提交一次更新，SQLite 合法地重启 WAL 并更换 salt；原事务仍读到旧值，复验因 WAL 前缀和 salt 不符被拒。`PASSIVE` 与小阈值自动 checkpoint 两种方式均确定性复现。
- 建议：捕获时若已全部回写且主文件代际、SHM 与 WAL 对象均未变，把 WAL 重启视为后续写入，放行并报告待核。谱系连续性证明仍按重置即失效处理。

#### OC-T1-R2-F3 · P3 · checkpoint 正在进行时复验会误拒

- 文件：`internal/ingest/opencode_snapshot.go:738-741`。
- 序列：读视图固定后，写者的 checkpoint 已写入主库页面但尚未发布 `nBackfill`，此刻复验看到主文件变化而无回写进度，直接拒绝。并发触发，非确定性；压力测试的 16 次复验拒绝中有 10 次在等待 5 ms 后看到 `nBackfill` 发布。
- 建议：同时读取 `nBackfillAttempted`，它大于 `nBackfill` 时在受限时间内重试。

#### OC-T1-R2-F4 · P2 · 修复的关键保护没有测试，四项失效变异全部存活

- 文件：`internal/ingest/opencode_snapshot_test.go:855-1066`。

| 变异 | 候选用例 | 独立用例证明的后果 |
| --- | --- | --- |
| VFS 不剥离 `READWRITE\|CREATE` | 全部通过 | 写者晚退出时源目录新增 `-wal` |
| `verifyQuiet` 直接返回成功 | 全部通过 | 静止捕获后写者提交并退出，复验仍通过 |
| 去掉回写进度检查 | 全部通过 | 主库页体被原位改写仍通过 |
| 去掉页头比对 | 全部通过 | F1 的合法回写转为通过 |

- 建议：在 WAL 打开前设置注入点覆盖写者退出；补静止捕获后写者提交再复验；补写者崩溃遗留辅助文件；至少一组活动库用例使用独立写者进程。

### 变异清单

| 变异 | 结果 |
| --- | --- |
| 静止库不用 `immutable` | 击杀：`--- FAIL: TestOpenCodeSnapshotSourceFilesUntouched/quiet`、`--- FAIL: TestOpenCodeSnapshotWriterCrossesQuietOpen/writerExited=true` |
| 主文件一变就拒绝 | 击杀：`--- FAIL: TestOpenCodeSnapshotCheckpointWithPinnedReader/PASSIVE`（`RESTART`、`TRUNCATE` 同样失败） |
| 接受任何主文件变化 | 击杀：`--- FAIL: TestOpenCodeSnapshotRejectsDiscontinuousWrite/mainRewrite` |
| 已证谱系零成员直接通过 | 击杀：`--- FAIL: TestOpenCodeSnapshotKnownLineageEmptyRejection/object`（另五个子用例同样失败） |
| 改用默认 VFS | 击杀：`--- FAIL: TestOpenCodeSnapshotPinnedWAL/append` 等 11 个顶层用例；原因是自定义 checkpoint 查询不可用，不能证明零写入保护受测 |
| F4 表中四项 | 存活 |

### 其它判断

未发现第 1 轮已通过的行为或断言被削弱。边界说明，不列为发现：OpenCode 若在 AgentDeck 持有视图时退出，SQLite 不会清理 `-wal` 与 `-shm`；两者都关闭后再次捕获返回来源不可用，直到 OpenCode 下次打开该库。正常退出也可能触发，任务 3 的提示与重试需考虑。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 3 — 2026-12-23

### 评审信息

- **结论：FAIL，综合评分 8/10。** 前两轮遗留的五项发现全部关闭；新增一项 P1：macOS 上 OpenCode 正常退出后，数据库持续不可读。
- **评审者：** 独立冷复评者，新会话；Codex `gpt-6.3-astra`，推理档 `high`。原作者为 OpenCode `openai/gpt-6.2-sol`，第 2 轮修复者为 Claude `claude-opus-5-6`（high）。
- **候选：** `t3/opencode-usage-design`，HEAD `839154fd3c2d56ae4c57ad18ac62519eb80e21ba`；`internal/ingest/opencode_snapshot.go` 及同名测试。
- **开始指纹：** `b3861bfa567f373dd1cd6f407a2ca6582e2a936a`；**结束指纹：** 相同（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）。
- **方法：** 源码审查；核对 vendored SQLite 的锁与映射实现；独立 SQLite 写者进程的跨进程回放；用 Bun 创建的合成库；APFS 原子替换；八项变异。全部在临时源码副本、隔离 HOME 与合成库中执行，仓库未修改。
- **环境：** Darwin amd64、APFS、Go 1.27.5、系统 SQLite 3.51.0、Bun 1.3.14。
- **未覆盖：** 真实 OpenCode 数据库、真实安装验收、arm64 实机、全仓套件、独立的 50 ms 压力复跑。

### 前两轮发现的关闭情况

| 发现 | 判断 | 独立证据 |
| --- | --- | --- |
| `OC-T1-R1-F1` | 保持关闭 | 无辅助文件的静止库正常捕获；晚退出的写者不会让候选重新创建 WAL。移除 VFS 保护后出现零字节 WAL。 |
| `OC-T1-R1-F2` | 关闭 | 独立写者增长后 PASSIVE，38 帧中回写 14 帧，原事务仍读到 7，成员与容器复验成功，待核为真。 |
| `OC-T1-R1-F3` | 保持关闭 | 已证谱系零成员直接成功的变异触发六个拒绝子用例失败。 |
| `OC-T1-R2-F1` | 关闭 | 页头推断已移除；增长后 PASSIVE 复验通过，下一次捕获取得 8。 |
| `OC-T1-R2-F2` | 关闭 | 17/17 帧全部回写后分别做普通更新和 TRUNCATE 后更新，salt 改变，原视图保留 7，待核为真，下一次捕获取得 8。 |
| `OC-T1-R2-F3` | 关闭 | 跨进程 PASSIVE 期间暂停自建写者：主库从 4096 增至 8192 字节，复验完成后回写进度仍为 0，恢复写者后升至 19；复验通过且未误报。 |
| `OC-T1-R2-F4` | 关闭 | VFS 与静止复验的变异均被击杀；另两项回写推断已删除，新的读事务与对象身份保护均有可击杀的变异。 |

### 发现清单

#### OC-T1-R3-F1 · P1 · macOS 上正常退出的 OpenCode 数据库持续不可用

- 位置：`internal/ingest/opencode_snapshot.go:473-493,583-602,1070-1083`；`internal/ingest/opencode_snapshot_test.go:1493-1552`。
- 实现把辅助文件存在的库一律视为活动库，要求有活跃连接提供有效的 SHM 映射。Apple 的系统 SQLite 默认启用持久 WAL，最后一个写者正常关闭后 `-wal` 与 `-shm` 仍然保留；即使 WAL 已截断为零、数据全部回写主库，捕获仍返回来源不可用，直到另一个写连接重新打开该库。重新扫描无法自行恢复。
- 真实使用依据：OpenCode v2.6.3 的数据库初始化设置 WAL 模式，经 `@effect/sql-sqlite-bun` 4.1.0 由 `bun:sqlite` 建连，释放时调用 `db.close()`；同一上游提交的 CLI、core 与构建脚本里没有 `setCustomSQLite`、`SQLITE_FCNTL_PERSIST_WAL` 或 `.fileControl()` 覆盖。该提交锁定的 Bun 1.4.4 的文档说明 macOS 使用系统 SQLite，关闭后辅助文件保留。
- 复现：在隔离 HOME 中用 Bun 建立符合候选结构的合成库，执行 OpenCode 的五项 PRAGMA，写入一个项目和一个 `tokens_input=7` 的会话；分别直接 `db.close()`，以及先成功执行 `wal_checkpoint(TRUNCATE)` 再关闭；等待写者进程退出。两次都留下主库 32768 字节、SHM 32768 字节、WAL 0 字节，候选 `Capture` 两次都返回 `ErrOpenCodeUnavailable`，捕获前后文件不变。加诊断后确认 `xShmMap` 返回 `SQLITE_READONLY_CANTINIT`，索引读取随后转为 `SQLITE_IOERR`。独立 C 对照程序查询到系统 SQLite 的持久 WAL 默认值为 1；显式设为 0 后正常关闭只剩主库，候选的静止路径可以读取。评审者用例 `TestReviewBunExit/noCheckpoint`、`TestReviewBunExit/truncate` 均为行为断言失败。
- 建议：为「正常关闭且 WAL 为零、辅助文件仍在」建立可证明安全的静止读取路径。须能确认没有需要恢复或合并的 WAL 内容，读取期间仍能发现写者启动、文件替换和主库变化；保留活动 WAL 的事务路径与 VFS 零写入保证，不得把所有带辅助文件的库统一改用 `immutable=1`；无法证明安全时继续返回来源不可用，尤其是崩溃遗留的非空 WAL。补充回归：独立写者正常关闭、TRUNCATE 后关闭、持久辅助文件下写者重新启动、读取期间发生写入，以及源端零修改。

### 正确性与安全性判断

- **读视图与待核：** 固定事务前后各采一次 SHM 双份索引头；已落盘但尚未发布的帧随后发布时，即使主库与 WAL 文件不再变化，待核仍能识别。独立写者约每 2 ms 在同一事务更新会话与消息、提交 300 次并做 PASSIVE，160 次捕获与复验全部成功，136 次报告待核，未见撕裂。采样跨越发布过程可能多报，未确认存在漏报。
- **文件对象：** 主库复验检查解析路径、`os.SameFile` 以及卷号、对象号、出生时间；WAL 与 SHM 检查对象身份。原子替换主库后复验正确拒绝。并发 `lstat` 返回零链接旧对象的理论窗口未能复现，不列为缺陷。
- **VFS 与 unsafe：** 打开回调只接受主库与 WAL，剥离 `READWRITE`、`CREATE`、`DELETEONCLOSE`、`AUTOPROXY`，强制 `READONLY` 与 `NOFOLLOW`；删除回调拒绝；共享映射禁止扩展并声明只读。未发现越界、释放后使用或回调生命周期缺陷。自定义 VFS 有实际保护价值，应保留。
- **删除的旧用例：** `mainRewrite` 与 `WALReset` 对应外部程序原位改写在用文件，超出约定范围；合法 WAL 重启与整文件替换已有其它用例覆盖，未见范围内保护退化。

### 已知边界裁定

| 边界 | 裁定 |
| --- | --- |
| 写者在持有视图期间退出，辅助文件遗留 | 接受。原事务可继续复验，关闭后下一次捕获不可用；非空 WAL 无可信恢复依据时拒绝合理，提示与恢复重试归任务 3。 |
| 写者崩溃后遗留辅助文件 | 接受保守拒绝。AgentDeck 不代为恢复或写入源库。 |
| 正常退出后持久 WAL 已清空但辅助文件仍在 | 任务 1 必须解决，见 `OC-T1-R3-F1`。 |
| 视图最长持有 15 秒，期间限制 checkpoint 进度 | 接受。任务 3 须及时释放并处理超时。 |
| 待核可能保守多报 | 接受。任务 3 合并下一轮调度，避免重复记账。 |
| 打开阶段要求数据目录稳定 | 接受短暂拒绝，任务 3 负责有界重试。 |

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh` 执行。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/ingest -run '^TestOpenCodeSnapshot'` | 72 | 0 | 0 |
| 同上加 `-race` | 72 | 0 | 0 |
| `./internal/ingest` 整包 | 461 | 0 | 0 |
| 独立增长、重启、TRUNCATE、写者重叠退出、压力回放（按子场景） | 5 | 0 | 0 |
| 受控回写窗口、无辅助文件静止读取、持久辅助文件观察（按子场景） | 3 | 0 | 0 |
| 评审者用例 `TestReviewBunExit`（按子场景） | 0 | 2 | 0 |
| 评审者用例 `TestReviewAtomicReplacement` | 1 | 0 | 0 |

### 变异

八项均编译成功并触发断言失败。

| 变异 | 观察到的 FAIL 行 |
| --- | --- |
| 主库对象检查直接成功 | `--- FAIL: TestOpenCodeSnapshotRejectsDiscontinuousRestore/mainRestored` |
| 移除辅助文件对象比较 | `--- FAIL: TestOpenCodeSnapshotRevalidationRejectsAndReleases/replacedWAL`；`--- FAIL: TestOpenCodeSnapshotRejectsDiscontinuousRestore/SHMReplaced` |
| 删除事务读取有效性检查 | `--- FAIL: TestOpenCodeSnapshotRevalidationRejectsAndReleases/view` |
| 待核恒为假 | `--- FAIL: TestOpenCodeSnapshotPendingSeesUnpublishedCommit` |
| VFS 不再剥离写入和创建标志 | `--- FAIL: TestOpenCodeSnapshotWriterExitsBeforeWALOpen`；`--- FAIL: TestOpenCodeSnapshotVFSRefusesWrites` |
| 静止复验直接成功 | `--- FAIL: TestOpenCodeSnapshotQuietRejectsLaterWriter/writerExited=false`；`--- FAIL: TestOpenCodeSnapshotQuietRejectsLaterWriter/writerExited=true` |
| 删除回调返回成功 | `--- FAIL: TestOpenCodeSnapshotVFSRefusesWrites` |
| 已证谱系零成员绕过容器复验 | `--- FAIL: TestOpenCodeSnapshotKnownLineageEmptyRejection/object` 及另五个子用例 |

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 4 — 2026-12-23

### 评审信息

- **结论：PASS，综合评分 9/10。** `OC-T1-R3-F1` 关闭；前三轮各项保持关闭且无退化；未发现新的范围内缺陷。
- **评审者：** 独立冷复评者，新会话；Antigravity `gemini-4-neon`，推理档 `high`。原作者为 OpenCode `openai/gpt-6.2-sol`，第 2、3 轮修复者为 Claude `claude-opus-5-6`（high）。
- **候选：** `t3/opencode-usage-design`，HEAD `839154fd3c2d56ae4c57ad18ac62519eb80e21ba`；`internal/ingest/opencode_snapshot.go`（1735 行）与同名测试（1885 行）。
- **开始指纹：** `88dd4d130b2a2cc9fe94efaf7fcf2b5707e2edc2`；**结束指纹：** 相同（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）。
- **方法：** 源码审查；对照 vendored SQLite 核实无写者路径的锁与映射协议；对照上游 OpenCode v2.6.3 源码与本机 Bun 1.3.14 实测退出与信号行为；在隔离临时目录与临时源码副本中用真实 `bun:sqlite` 写者回放持久 WAL 生命周期、非零 WAL 探针、两档反复开关压测分类与 9 项变异；定向测试经 `scripts/run-go-test.sh` 执行。工作树未修改。
- **环境：** Darwin amd64、APFS、Go 1.27.5、系统 SQLite 3.51.0、Bun 1.3.14。
- **未覆盖：** 真实 OpenCode 数据库、真实安装与冻结语料验收、arm64 实机、全仓测试套件、任务 3 及之后的集成路径。

### 既有发现的关闭情况

| 发现 | 判断 | 独立证据 |
| --- | --- | --- |
| `OC-T1-R3-F1` | 关闭 | 用真实 `bun:sqlite` 写者回放四类场景，均通过且源端零写入。替代写者与真实写者正常关闭后都留下主库、32768 字节 `-shm` 与 0 字节 `-wal`；直接关闭与 TRUNCATE 后关闭都能捕获 `tokens_input=7`，成员与容器复验通过，不报待核，三个文件的大小、修改时间与 SHA-256 不变；写者重启并写入 8 后捕获到 8，再次退出后仍可捕获；无写者视图固定期间写者启动并写入，PASSIVE 回写 0 帧，原事务仍读 7，复验通过并报待核。 |
| `OC-T1-R1-F1` | 保持关闭 | 只读 VFS 仍剥离写入与创建标志、拒绝删除并强制只读共享映射；无写者路径未引入写入或 `immutable=1`。 |
| `OC-T1-R1-F2`、`OC-T1-R2-F1` 至 `F3` | 保持关闭 | 活动 WAL 的读事务与合法 checkpoint 路径未被削弱，相关用例全部通过；活动视图不会被误置为无写者视图。 |
| `OC-T1-R1-F3` | 保持关闭 | 已证谱系零成员的拒绝矩阵完整，对应变异被击杀。 |
| `OC-T1-R2-F4` | 保持关闭 | 既有保护均保留，新增无写者路径的五项保护各有变异击杀。 |

### 协议论证核实

对照 vendored SQLite 在 Darwin 上实际编译的源文件，修复者的三条论证成立，未发现能读到不一致视图或发生源端写入的序列。

- **有无连接的区分与不写 `-shm`：** 只读共享内存下以只读方式打开 `-shm`，对 DMS 字节查询锁状态；无其它进程持锁时直接返回 `SQLITE_READONLY_CANTINIT`，不映射、不截断、不扩展、不加写锁。措辞注记：SQLite 是从连接首次映射共享内存到关闭期间持有 DMS 共享锁，而不是打开的瞬间；不影响安全结论。
- **无写者只读路径持有 `WAL_READ_LOCK(0)`：** 在堆内存完成索引初始化后取得该读锁，并复检共享内存仍不可用且 `-wal` 不足 32 字节；该锁持续到读事务结束，连接同时在主库上持有共享锁。
- **checkpoint 须独占该锁：** 回写主库任何页之前必须独占 `WAL_READ_LOCK(0)`，受阻时回写数为 0；写者关闭时须先对主库取独占锁，受阻于我方共享锁而放弃关闭期 checkpoint 与删除。我方连接关闭时主库为只读打开且 VFS 拒绝删除，不会改写或删除辅助文件。
- **写者启动时的交互：** 新写者把 `-shm` 截断重建时，我方未映射该文件，无越界访问风险；撞上重建的微秒窗口时索引采样失败，本轮捕获被安全拒绝，可重试。写者在读取前、固定视图前、固定视图后三个时机插入的分支都落到「来源已变」「切回活动读」或「来源不可用」之一。

### 对「无写者且 WAL 非零一律不可用」的裁定

保持保守拒绝可以接受，不构成任务 1 必须解决的缺陷；由任务 3 的旧值保留与重试承接，需要时作为后续独立增强。

- **真实退出行为：** 上游 OpenCode v2.6.3 默认连接或拉起共享后台服务，在界面里按 Ctrl-C 或关闭终端窗口不会关闭该服务的数据库连接。进程收到 `SIGINT`、`SIGTERM` 以及终端下的 `SIGHUP` 时执行清理并关闭数据库，停止服务先发 `SIGTERM` 并等待后才升级为 `SIGKILL`。本机 Bun 实测：`process.exit(1)` 与未捕获异常退出后 `-wal` 均为 0；只有无信号处理器时的裸信号与 `SIGKILL` 留下非零 WAL。
- **因此落入该状态的情形：** 硬杀、内存不足被终止、断电、清理超时，以及 AgentDeck 的读视图恰好与写者的正常关闭重叠（多见于短命的独立运行）。
- **读取非零 WAL 的可行性与风险：** 探针证实 SQLite 能在堆内存重建索引并正确读出 `SIGKILL` 遗留的未回写提交，源端零写入，并发写者无法回写或覆盖。但开启该路径需要：待核判定不能再只看 WAL 大小（持久 WAL 的尾部空间会被新提交覆写而文件不增长）；文件核对要能区分「无写者时原位恢复备份」与「新写者合法追加」；大体量残留 WAL 的扫描需要体积门限，否则可能触发 15 秒视图超时。
- **轻微实现观察（非缺陷）：** 遇到无写者非零 WAL 时，会先执行一次模式版本查询（触发堆内存扫描），随后才因需要恢复而拒绝；无正确性或写入风险。

### 反复开关场景的拒绝分类

| 场景 | 通过 | 被拒 | 撕裂或回退 | 拒绝原因 |
| --- | ---: | ---: | ---: | --- |
| 高频 120 轮（持有 30 ms、空闲 30 ms，每 5 ms 捕获） | 447 | 284 | 0 | 无写者非零 WAL 246；无写者视图下主库变化 22；`-shm` 尚未恢复到正常大小 9；索引采样失败 6；打开阶段不可用 1 |
| 每秒一次共 10 轮（持有 450 ms、空闲 450 ms，每 15 ms 捕获） | 236 | 76 | 0 | 无写者非零 WAL 71（最长连续 25 次，跨整个空闲窗）；无写者视图下主库变化 4；索引采样失败 1 |

对修复者自述的纠偏：第 3 轮修复报告把拒绝笼统归为写者启停瞬间的短暂拒绝，不准确。真正由启停瞬间导致的只占约 7% 至 13%；其余都是「无写者非零 WAL」，成因是高频捕获与写者的关闭重叠，我方的共享锁让写者关闭时无法回写与截断 WAL。稳态核查：写者稳定运行时连续 20 次捕获与复验全部通过；写者在无重叠捕获的情况下退出后连续 20 次全部通过。唯一会在写者退出后持续的情形是最后一次关闭恰好与捕获重叠，属于前几轮已登记并接受的边界。

### 留给任务 3 的事项

- 读视图与写者的正常关闭重叠时，写者留下非零 WAL，之后来源不可用，直到 OpenCode 下次打开该库。任务 3 须尽量缩短持有视图的时间、保留旧值并提示、做有界重试；扫描频率越高，这种重叠越容易发生。
- 待核可能多报；打开阶段要求数据目录稳定，会短暂拒绝。

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh` 执行，计数含子测试。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/ingest -run '^TestOpenCodeSnapshot'` | 84 | 0 | 0 |
| 同上加 `-race` | 84 | 0 | 0 |
| `./internal/ingest` 整包（`-timeout 60m`） | 473 | 0 | 0 |
| 评审者探针：真实 Bun 生命周期（按子用例） | 7 | 0 | 0 |
| 评审者探针：`process.exit` 未显式关闭 | 1 | 0 | 0 |
| 评审者探针：无写者非零 WAL 的堆内存读取 | 1 | 0 | 0 |
| 评审者探针：两档反复开关的分类与稳态 | 2 | 0 | 0 |

### 变异

九项均编译通过并触发断言失败。

| 变异 | 观察到的 FAIL 行 |
| --- | --- |
| 无写者判定改为索引读取失败 | `--- FAIL: TestOpenCodeSnapshotUnattendedSidecars/closed`；`--- FAIL: TestOpenCodeSnapshotUnattendedSidecars/truncatedThenClosed` |
| 非零 WAL 不再拒绝 | `--- FAIL: TestOpenCodeSnapshotAbandonedSidecars/crash`；`--- FAIL: TestOpenCodeSnapshotWriterCrossesUnattendedOpen/crashesBeforePin` |
| 固定视图后不再复查 | `--- FAIL: TestOpenCodeSnapshotWriterCrossesUnattendedOpen/crashesBeforePin` |
| 无写者视图不核对主库变化 | `--- FAIL: TestOpenCodeSnapshotWriterCrossesUnattendedOpen/exitsBeforeRead`；`--- FAIL: TestOpenCodeSnapshotUnattendedRejectsRestore` |
| 无写者分支从不报待核 | `--- FAIL: TestOpenCodeSnapshotWriterStartsUnderUnattendedView/writerExited=false`；`--- FAIL: TestOpenCodeSnapshotWriterStartsUnderUnattendedView/writerExited=true` |
| 无写者分支不记录 WAL 大小 | `--- FAIL: TestOpenCodeSnapshotAbandonedSidecars/crash`；`--- FAIL: TestOpenCodeSnapshotWriterStartsUnderUnattendedView/writerExited=true` |
| 活动视图误置为无写者视图 | `--- FAIL: TestOpenCodeSnapshotCheckpointWithPinnedReader/PASSIVE`；`--- FAIL: TestOpenCodeSnapshotAcceptsConcurrentWriter/growthThenPassive` |
| VFS 不再剥离写入与创建标志 | `--- FAIL: TestOpenCodeSnapshotWriterExitsBeforeWALOpen`；`--- FAIL: TestOpenCodeSnapshotVFSRefusesWrites` |
| 已证谱系零成员绕过容器复验 | `--- FAIL: TestOpenCodeSnapshotKnownLineageEmptyRejection/object` 及另五个子用例 |

Verdict: PASS
Completion gate: VERIFIED
