---
status: active
topic: telemetry-settlement-contention
subject: architecture.md
---

# architecture.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7.0/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- [TSC-R1-F1](requirements.md#tsc-r1-f1) 适用于 `docs/topics/telemetry-settlement-contention/architecture.md:34–39`。将交付顺序和等价索引复用写为已确定的方案。

##### TSC-R1-F2

- 严重度 P1。位置 `docs/topics/telemetry-settlement-contention/architecture.md:19–26,34–39,63–66`。
- 风险。草稿给出的唯一具体索引定义及性能证据适用于旧版全局 `session_id` 谓词。装配后的 `client` 约束及未知旧行回退改变查询形状。单列仍能按会话号定位候选，但同号的其他客户端仍要筛选，旧查询计划和收益无法判定最终索引是否足够，已有等价索引时也缺少可隔离其收益的对照。
- 依据。`internal/store/migrations.go:42` 与 `internal/store/telemetry.go:482–493` 显示旧表的无客户端 EXISTS。`docs/topics/versioned-client-adapters/architecture.md:134–138,331–349,400–402` 要求限定客户端、保留未知旧行按 Codex 证据处理，并以变更后语义作为 I3 等价基线。`docs/topics/incremental-ingest/architecture.md:65–69` 要求比较列序、谓词和排序规则。`corpus-probe.log` 只证明旧版从 `SCAN usage_source_files` 变为 `SEARCH … (session_id=?)`。
- 建议修复。把旧版探针和最终候选分开。交接时固定带客户端的最终谓词、未知旧行规则与排序规则。在同一 T1/T2 布局、同一查询和同一输入上比较现有索引、单列与适合实际谓词的索引形态，核对计划、事务和写者等待。逐行分别验证已知 Codex、同号其他客户端、未知旧行，并保留重复键、NULL、仅小写 `otel:` 证据、未完成来源的预期。等价索引存在时，定义只隔离该索引效果的可比方案及复用结论。
- 处置：OPEN

##### TSC-R1-F3

- 严重度 P1。位置 `docs/topics/telemetry-settlement-contention/architecture.md:21–30,55–59`。
- 风险。仅看 `Retracted`、归属状态和贡献标记会把没有替代事实的扣量计为接管。当前草稿识别了此反例，却只要求记录缺口。最终 A6 验收仍可能接受保留旧版扣量行为的装配候选。
- 依据。`internal/telemetry/ownership_test.go:181–190` 让已计入 OTel 的会话只出现检查点，随后预期 `jsonl_owned` 且没有计入用量。`internal/store/telemetry.go:482–498` 与 `internal/store/telemetry_ownership.go:120–133` 允许该路径删除贡献。`measurement_test.go:19–24,230–264` 的迟到 JSONL 夹具从 OTel 的 13 输入、7 输出换成 JSONL 的 2 输入、1 输出，只核对旧贡献、标记和状态；`go-frozen.log` 的首次两边均 `Retracted=2`，只有状态计数。
- 建议修复。将「已计入 OTel 后仅出现检查点或未完成来源」「同笔同值权威事实接管」「有证据的计量更正」列为独立装配判据。用相同初始账本核对逐会话、每个 Token 列和贡献键，证明前两种分别保留原量及只计一份，第三种逐项解释差额。旧版反例用于说明行为边界。替代事实由 T1/T2 的身份与发布契约负责，缺口关闭前阻断组合的 A6，I3 无须改来源账本。
- 处置：OPEN

##### TSC-R1-F4

- 严重度 P1。位置 `docs/topics/telemetry-settlement-contention/architecture.md:9–15,34–39,63–67`。
- 风险。现行扫描调用描述漏掉普通轮中的直接结算，还把独立 CLI 和接收端归到同一个扫描包装函数。按这一描述转接可能保留额外的核心写入，或漏掉独立遥测的投影重试及通知。整轮计时也可能把 T2 移除第二次调用带来的收益归给 I3。
- 依据。`internal/scanruntime/scanruntime.go:1344–1353` 在 `usage` 完成前直接调用 `Store.SettleTelemetry`。`internal/scanruntime/scanruntime.go:1414–1427` 等待 `usageDone` 后经 `internal/scanruntime/serving.go:539–546` 和 `internal/telemetry/projection.go:34–62` 再结算并投影。分批收尾走 `internal/scanruntime/serving.go:503–532`。`cmd/agentdeck/telemetry.go:464–483` 的导入和 `internal/telemetry/receiver.go:318` 的接收循环通过 `internal/telemetry/reconcile.go:194–224` 的 `Reconciler.Settle` 独立调用核心方法，并持有自己的投影重试状态。`docs/topics/incremental-ingest/architecture.md:71–77` 的候选已指定普通轮、分批轮及独立遥测的结算归属，I3 草稿尚未采用。
- 建议修复。明确现状调用次数并引用 T2 的交接点。正常普通轮由 usage 在覆盖终结、身份准备后且 `usageDone` 前唯一结算，会话只投影并分类。分批轮在两域收尾后结算一次，独立遥测保留 `Reconciler.Settle` 的准备、结算、投影重试及通知约定。沿用 T2 的失败与待定约定，明确 I3 只接共享核心事务。装配回归计数各入口的结算调用和发布次数，A6 前后保持同一 T2 拓扑，A5 分列合并调用与每次结算成本。
- 处置：OPEN

#### 🟡 建议改进

##### TSC-R1-F7

- 严重度 P2。位置 `docs/topics/telemetry-settlement-contention/architecture.md:47–57,63–66`。
- 风险。设计试跑的「第二写者等待」从单独探针开始，包含第二连接的调度和预留时间。冻结语料的第二连接只预留并释放，没有提交竞争写入。若把试跑输出直接视为正式字段，两边可能按不同的计时起点或事务结果填报。
- 依据。`measurement_test.go:80–142` 先在 probe 连接断言扩展码 5，再以 peer 获取写锁，只有合成探针续做 INSERT 和提交。`measurement_test.go:433–446` 的冻结探针只释放事务。`go-frozen.log` 的首次 `1,016.893→708.248 ms` 和重复中位 `1,204.850→254.527 ms` 是获得锁的等待样本。`docs/topics/telemetry-settlement-contention/requirements.md:20,35` 要求记录写者实际遇锁及提交结果。
- 建议修复。标注旧样本的计时包含探针及调度。正式记录固定生产式等待入口和起算点，将探针证实的 BUSY、等待连接自身的尝试结果、取得锁以及随后的提交或回滚分列。至少在用于验收的同负载竞争路径上验证事务结果。将该口径与原始列一起交 T4。
- 处置：OPEN

#### 🟢 优点

- `internal/store/telemetry.go:344–416,438–467,526–535` 核实了固定连接、无操作写先取锁、仅重试确切普通码 5、可取消、恢复 timeout 和读前预留。`internal/usage/publication_lock.go:12–78` 与 `internal/store/source_coverage.go:251–272` 核实来源发布和完整清单的同类边界。
- `corpus-probe.log` 的真实旧库查询计划、冻结副本和源内删行复现有明确适用范围。`go-measurement.log` 的 deferred 对照为 517，0.024 ms，配置 5,000 ms。文档保留了它与历史争用以及扫描整轮之间的证据界限。
- `docs/topics/telemetry-settlement-contention/architecture.md:63–67` 已列固定规模、重建快照、交替顺序、至少 11 对、最近秩 p90、取消和迁移副作用的正式测法。T4 的计时步骤覆盖入口到最终发布。交付依赖和可重放产物见 [TSC-R1-F5](tasks.md#tsc-r1-f5)。

#### 📝 总结

- 评审者与方法为独立 Codex Worker（gpt-6.2-sol，xhigh）。从指定工作树只读核对版本契约、相关专题草稿、源码及已有测量记录。
- Reviewed state 为 `t3/telemetry-settlement-contention`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。`requirements.md` 为 `6ce422bcd2d0da20e5b7f0623018f37b648d2f79`，`architecture.md` 为 `03334813f41658b610c20bb1948500b073246346`，`tasks.md` 为 `29eb03b034810b5d04b3b579a5d8160ffb1f4c98`。
- `git hash-object docs/topics/telemetry-settlement-contention/{requirements,architecture,tasks}.md` 与 `git rev-parse HEAD --abbrev-ref HEAD` 退出码均为 0。`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py` 退出码为 0，仅验证文档结构。
- 未运行 Go 或 Swift 测试，未重做测量，未访问真实 `~/.agentdeck`，未验证装配候选运行时或 CEv1。已有日志仅作设计证据。
- 只读解析 `go-measurement.log`、`go-frozen.log` 与 `go-summary.csv` 退出码为 0。剔除预热后，独立重算所得 51 组汇总均与 CSV 一致。代表、小规模、压力三档各 11 对。结算首次／写者首次／结算重复／写者重复的中位数依次为 622.009→336.246、618.841→336.406、416.332→134.188、417.905→134.593 ms，40.535→29.711、42.132→31.370、27.110→19.191、31.252→23.683 ms，以及 868.795→351.459、866.283→345.268、630.879→168.781、634.031→176.380 ms。代表档 500 行插入、改键、改游标、删除为 7.221→8.245、3.910→6.939、3.495→3.598、3.571→4.806 ms。最大增量为改键 3.029 ms，小规模插入 p90 为 6.701→20.016 ms。合成增量迁移中位／p90 为 18.408／25.839 ms。`go-follow-up.log` 中两档新增活跃页分别为 303,104、446,464 B。
- `go-frozen.log` 首次仅一对，活跃 124，结算 1,029.238→707.155 ms，等待 1,016.893→708.248 ms，均报告 2 次撤回。重复固定 122，11 对均无新增贡献。结算中位／p90 为 1,198.890→250.385／1,408.553→258.851 ms，等待为 1,204.850→254.527／1,416.281→263.992 ms。`load-before-go.log` 与 `load-after-go.log` 记录一分钟负载 19.49→31.88，冻结对应日志为 14.65→27.92。架构已说明并发干扰和样本量。
- `corpus-probe.log` 核实旧库 8,656 行、不同的非空会话键 7,244、活跃线程 124，DDL 324.998 ms 和 397,312 B，随后脚本因重复关闭连接报错。Go 最终迁移记录 12.427／358.558 ms 和 97 个 4 KiB 活跃页，另一次 `go-corpus.log` 的 10.152／472.973 ms 以超前拒绝结束。样本没有给出正式迁移中位／p90、WAL 峰值或 checkpoint 开销。`go-retention.log` 核实 Codex 删行复现 1 行／10 输入 Token→0／0，修复仍属 T2。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：8.0/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

##### TSC-R2-F1

- 严重度：P1。位置：`docs/topics/telemetry-settlement-contention/architecture.md:60-72`（连带涉及 `docs/topics/telemetry-settlement-contention/requirements.md:19`、`docs/topics/telemetry-settlement-contention/tasks.md:42,60`）。
- 风险：
  1. **与 T1 现行归属契约直接冲突**：`architecture.md:60-69`（及 `requirements.md:19`、`tasks.md:60`）仍沿用 T1 旧稿口径，把装配后来源分支写死为 `WHERE session_id COLLATE BINARY = ? AND (client COLLATE BINARY = 'codex' OR client IS NULL) AND substr(path, 1, 5) COLLATE BINARY <> 'otel:'`，并规定「未知旧行按 Codex 证据防重」「证据命中可阻止新增」。而 T1 现行草稿已明确改为「来源行需 `client='codex'` 且为 rollout」「空值不能作 Codex 证据」「未知旧行不作证据」，并改为事务内逐观测替代判据（「取消整线程撤销触发器的旧语义」「元数据不再阻止原本符合准入与等待期的 OTel 入账」）。若按 I3 当前条文实现和验收，将与 T1 任务 4 直接冲突，且可能让无法判明客户端或含冲突证据的旧行（`client IS NULL`）错误阻挡 Codex OTel 结算。
  2. **索引矩阵与 SQLite 查询计划不匹配**：即便仅按 I3 自身给出的 `OR client IS NULL` 谓词，SQLite 在非唯一复合索引 `(session_id, client)` 上生成的是 `SEARCH usage_source_files USING INDEX ... (session_id=?)`，无法把第二列 `client` 绑定为 B-tree 定位键，仍须回表过滤 `client` 与 `substr(path, 1, 5) <> 'otel:'`；仅在等值谓词 `client COLLATE BINARY = 'codex'` 下复合索引才实际按 `(session_id=? AND client=?)` 定位。此外，若 T1 逐观测替代移除了 `usage_source_files` 的会话级 `EXISTS` 证据分支，仅围绕 `(session_id)` 与 `(session_id, client)` 对比也不再覆盖装配后的真实热点查询。
- 依据：`docs/topics/telemetry-settlement-contention/architecture.md:60-72`、`docs/topics/telemetry-settlement-contention/requirements.md:19`、`docs/topics/telemetry-settlement-contention/tasks.md:42,60`；相邻 T1 草稿 `docs/topics/versioned-client-adapters/architecture.md:115-120,355-356,433-435`（明示 `来源行需 client='codex' 且为 rollout`、`元数据不再阻止原本符合准入与等待期的 OTel 入账`、`空值不能作 Codex 证据`、`I3 按遥测替代判据重做对照。未知旧行不作证据。`）；以及在内存 SQLite 中对 `usage_source_files(path TEXT PRIMARY KEY, session_id TEXT, client TEXT)` 执行 `EXPLAIN QUERY PLAN` 的对照结果（复合索引 `(session_id, client)` 在 `OR client IS NULL` 下退化为 `SEARCH ... (session_id=?)`，在 `client COLLATE BINARY = 'codex'` 下为 `SEARCH ... (session_id=? AND client=?)`）。
- 建议修复：移除 `architecture.md:60-69`、`requirements.md:19`、`tasks.md:60` 中将 `OR client IS NULL` 视作 Codex 防重证据和用来源元数据阻止新 OTel 归属的硬编码，对齐 T1 现行「未知旧行不作 Codex 证据」与逐观测替代判据；明确在交接点先冻结 T1/T2 批准后的实际结算热路径 SQL，若仍存在带 `client = 'codex'` 的来源查询分支，则基于实际等值谓词而非 `OR client IS NULL` 建立索引候选矩阵；若该分支已被逐观测替代移除或迁移，则改为针对实际热点表与谓词核定索引（无收益或无热点时不建索引、不升版本）。
- 处置：OPEN

#### 🟡 建议改进

- [TSC-R2-F3](tasks.md#tsc-r2-f3) 适用于 `docs/topics/telemetry-settlement-contention/architecture.md:105`。`tasks.md` 将 `4a`/`4b` 拆分为两个独立任务锚点后，须同步更新此处指向任务 4 的相对锚点链接。

#### 🟢 优点

- `docs/topics/telemetry-settlement-contention/architecture.md:11-20` 对照源码准确还原了现状各结算入口：`internal/scanruntime/scanruntime.go:1344-1353,1414-1427`、`internal/scanruntime/serving.go:503-532,539-546`、`internal/telemetry/projection.go:34-62`、`cmd/agentdeck/telemetry.go:464-483`、`internal/telemetry/receiver.go:317-336` 与 `internal/telemetry/reconcile.go:194-224`，并与 T2 架构草稿的单次结算交接一致。
- `docs/topics/telemetry-settlement-contention/architecture.md:36-52` 将「仅有检查点/未完成/不可读/删除/移走」「已证明同一笔的同值权威事实」「有独立证据的更正」明确为三类独立装配判据，列出 `usage_events` 全部 8 个 `_tokens` 列（与 `internal/store/migrations.go:44,120` 一致）及装配新增列、贡献键与标记，并明确缺证扣量、双计或未解释差额阻断组合 A6 与 A1。
- `docs/topics/telemetry-settlement-contention/architecture.md:88,102-103` 将旧试跑的探针含调度等待降级为历史观察，正式第二写者等待限定为驱动层在首个预留写语句前 `t0` 至成功返回瞬间 `t1` 的单调时钟差，排除探针、唤醒前调度、开连接、`PRAGMA busy_timeout` 恢复与业务写入提交，且可通过现有 `internal/store/telemetry_settle_lock_test.go:18-59` 的 `settleDriver` 无生产钩子落地。
- 源码行号引用经逐项核实均与基线一致（含 `internal/store/telemetry.go:69,305,344-416,438,482,541`、`internal/store/telemetry_ownership.go:97,120,171`、`internal/store/migrations.go:775-805,833-862`、`internal/usage/publication_lock.go:16`、`internal/usage/usage.go:1929,2729,2805`、`internal/telemetry/ownership_test.go:181`）。

#### 📝 总结

- 评审者与方法：独立 Antigravity Worker（Gemini Neon，High），冷上下文只读核对 `docs/topics/telemetry-settlement-contention/` 三份草稿、第 1 轮正式评审记录、版本契约、T1/T2/T4 相邻草稿、基线源码及既有测量说明，并以内存 SQLite 验证索引候选的 `EXPLAIN QUERY PLAN`。
- Reviewed state：分支 `t3/telemetry-settlement-contention`，基线 `HEAD` `24b081e1ee789595abe661b077a5c3151a28bf27`；`docs/topics/telemetry-settlement-contention/requirements.md` 为 `b3494d107275d6f94ac38a32c945fd9ac0348217`，`docs/topics/telemetry-settlement-contention/architecture.md` 为 `651a6c0a27fe8c5edf393c83f678ccd6d0c8c54f`，`docs/topics/telemetry-settlement-contention/tasks.md` 为 `1380ef5582ada3c86b7443cb1b7553a115bff3f7`。
- 证据命令与退出码：`git branch --show-current && git rev-parse HEAD`（退出码 0）、`git hash-object docs/topics/telemetry-settlement-contention/{requirements,architecture,tasks}.md`（退出码 0）、`python3 scripts/check-docs.py`（退出码 0）、`git diff --check`（退出码 0）、内存 SQLite `EXPLAIN QUERY PLAN` 核对（退出码 0）。
- 未覆盖范围：未执行 Go 或 Swift 测试套件，未重跑测量，未访问真实 `~/.agentdeck`，未查询或写入 Beads 与 CEv1，未验证尚未实施的装配候选。

#### 上轮发现处置

- `TSC-R1-F1`：`CLOSED`。`docs/topics/telemetry-settlement-contention/architecture.md:56` 已衔接已批准的交付目标，明确非唯一索引优先、T1 → T2 → T8 两表 → I3 串行交接与等价索引复用。
- `TSC-R1-F2`：`CLOSED`。`docs/topics/telemetry-settlement-contention/architecture.md:60-73,80-95` 已区分旧版探针与最终候选，补充同布局索引比较矩阵与等价索引隔离对照流程。（对照 T1 最新修订稿与 SQLite 计划暴露的新契约冲突与 `OR client IS NULL` 反例另记为 `TSC-R2-F1`。）
- `TSC-R1-F3`：`CLOSED`。`docs/topics/telemetry-settlement-contention/architecture.md:36-52` 已将仅检查点/缺失、同值权威事实接管、有证更正三类单列为独立装配判据，逐会话逐 Token 列与贡献键核对，缺证扣量与双计阻断组合 A6 与 A1。
- `TSC-R1-F4`：`CLOSED`。`docs/topics/telemetry-settlement-contention/architecture.md:11-20` 已补全普通轮、分批轮及独立 CLI/接收端现状调用，与 T2 单次结算交接、重试及通知契约对齐，并分离 A5 与 A6 计时归属。
- `TSC-R1-F7`：`CLOSED`。`docs/topics/telemetry-settlement-contention/architecture.md:88,102-103` 已标注旧试跑含探针及调度时间，固定驱动层 `t0` 至 `t1` 计时边界、探针/尝试扩展码/获锁/写入/提交回滚分列及常规争用提交读回验证。

## Round 3 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

##### TSC-R3-F1

- 严重度：P2。位置：`docs/topics/telemetry-settlement-contention/architecture.md:15`、`docs/topics/telemetry-settlement-contention/architecture.md:19`，连带 `docs/topics/telemetry-settlement-contention/tasks.md:100`。
- 风险：普通轮的用量提前失败说明没有明示覆盖收尾返回身份待定这一分支。现稿可以被读成此时只投影此前的结果，允许已证 OTel 更正错过本轮唯一一次结算。即便更正已提交，若会话投影与分类后没有传播同一待定错误，会话域也可能推进检查指纹或报告完成。
- 依据：基线 `internal/scanruntime/scanruntime.go:1344` 至 `internal/scanruntime/scanruntime.go:1348` 在收尾报错时提前返回，未进入用量域结算。会话后续路径及指纹更新见 `internal/scanruntime/scanruntime.go:1419` 至 `internal/scanruntime/scanruntime.go:1430`。T2 现稿 `docs/topics/incremental-ingest/architecture.md:94` 特别要求核心仍可用时，用量域仍结算一次并保存已提交变化与待定错误。会话域应复用该结果并分类可读会话，随后传播同一待定，不推进 `watch.fingerprint.session`。对应交接用例见 `docs/topics/incremental-ingest/tasks.md:135`。
- 建议修复：在普通轮调用约定中单列收尾身份待定及结算身份待定，明确一次结算、提交范围、投影与分类、双域待定、覆盖仍为 partial 及指纹不前进。任务 3 在已有兼容性夹具中断言该顺序和结果。由 T2 继续负责实际入口的实现与核验。
- 处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

- `docs/topics/telemetry-settlement-contention/architecture.md:62` 至 `docs/topics/telemetry-settlement-contention/architecture.md:71` 按最终热点的等值键、连接键及排序规则推导候选。只有实际计划显示两列都参与定位才记为双列查找。等价索引只在可安全分离的私有副本做对照。
- `docs/topics/telemetry-settlement-contention/architecture.md:87`、`docs/topics/telemetry-settlement-contention/architecture.md:99` 至 `docs/topics/telemetry-settlement-contention/architecture.md:102` 区分历史探针与正式写者计时，要求等待者实际遇锁，并分别交付核心事务对照和 T4 切换前整轮基线。

#### 📝 总结

- 评审者与方法：同一 Codex harness 的全新冷会话，GPT-6.2 Sol（high）。据主控派工，修复者使用 GPT-6.3 Astra。只读核对指定候选、前两轮正式记录、版本契约、相邻专题接口及基线源码。
- Reviewed state：分支 `t3/telemetry-settlement-contention`，基线 `24b081e1ee789595abe661b077a5c3151a28bf27`。`requirements.md` 为 `1cee7bb4d187a56b734aea0560a63b5c390d3460`，`architecture.md` 为 `4bab48dc8fd96984743595017096d91bd7b3ce63`，`tasks.md` 为 `7534f83fc20715a35b4ffc06c349039ea8c996b5`。
- 接口核对状态：T2 `architecture.md` 为 `3fff2a1a7e23efb80f1b45a256756896c57611cc`，`tasks.md` 为 `0fdc92468c8893b73ff40ea054b65ec50adcf2c3`。
- 证据命令与退出码：`git hash-object docs/topics/telemetry-settlement-contention/{requirements,architecture,tasks}.md`、`git rev-parse HEAD`、`git branch --show-current`、`python3 scripts/check-docs.py` 均为 0。结构检查仅确认文档结构。
- 未覆盖范围：Go 与 Swift 测试、实际 Xcode 启动、装配候选查询计划、测量重跑、真实 AgentDeck 状态及完成证据查询。

#### 上轮发现处置

- `TSC-R2-F1` `CLOSED`。`docs/topics/telemetry-settlement-contention/architecture.md:62` 至 `docs/topics/telemetry-settlement-contention/architecture.md:70` 去掉固定的空客户端分支及元数据拦截。仅在装配 SQL 仍有会话号和客户端等值查询时测试对应复合索引，否则按实际热点重新推导。明确验证生产绑定的计划定位键、剩余过滤及逐笔等价性。
- `TSC-R2-F3`（连带项）`CLOSED`。`docs/topics/telemetry-settlement-contention/architecture.md:102` 的两个链接对应独立 A6 和切换前冻结。先交 T2 `settlement-integration`，完成后续 A1、A5 后再冻结并交 T4 `load-control`。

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

- 收尾返回身份待定且核心库仍可用时，用量域执行唯一一次结算。即使结算成功，收尾错误也会保留。收尾成功后由结算返回身份待定时，同样保存已提交变化和待定错误，无第二次结算。`docs/topics/telemetry-settlement-contention/architecture.md:21`、`docs/topics/telemetry-settlement-contention/architecture.md:22`
- 两条路径均逐笔提交已证 OTel 接管更正、保留未证贡献。用量域保存本轮结果并以待定失败后才通过 `usageDone` 唤醒会话域。会话域投影已提交归属、分类可读会话、传播同一待定错误。两域均不报 `completed`，覆盖保持 `partial`，会话指纹不前进。`docs/topics/telemetry-settlement-contention/architecture.md:24`

#### 📝 总结

- 评审者与方法：同一 Codex harness 的全新冷会话，GPT-6.2 Sol（high）。据主控派工，修复者使用 GPT-6.3 Astra。范围限于第 3 轮后的变化，按第 3 轮记录定位普通轮调用约定中的两类待定、共享收尾及相邻硬失败条款，连带核对任务 3 新增断言。`docs/topics/telemetry-settlement-contention/reviews/architecture.md:135`、`docs/topics/telemetry-settlement-contention/architecture.md:19`、`docs/topics/telemetry-settlement-contention/architecture.md:26`、`docs/topics/telemetry-settlement-contention/tasks.md:100`
- Reviewed state：分支 `t3/telemetry-settlement-contention`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。`architecture.md` blob 为 `da858c30cb3a4ac58f424b864b5057e12b5cc76c`，关联 `tasks.md` blob 为 `1bb6932f611155c65e4999238be1fc52372a6840`，`requirements.md` blob 为 `1cee7bb4d187a56b734aea0560a63b5c390d3460`。
- 证据命令与退出码：`git hash-object docs/topics/telemetry-settlement-contention/{requirements,architecture,tasks}.md`、`git rev-parse HEAD`、`git branch --show-current`、`python3 scripts/check-docs.py`、`git diff --check` 均为 0。T2 架构和任务文档的核对 blob 分别为 `3fff2a1a7e23efb80f1b45a256756896c57611cc` 和 `0fdc92468c8893b73ff40ea054b65ec50adcf2c3`。
- 未覆盖范围：第 3 轮已通过的其他段落、需求语义复评、实际扫描入口运行、Go 与 Swift 测试、装配查询执行计划、测量、真实 AgentDeck 状态及完成证据查询。

#### 上轮发现处置

- `TSC-R3-F1` `CLOSED`。基线的收尾报错早退与会话指纹写入点可以定位。装配约定补齐这条路径的单次结算、提交范围、投影及分类、双域待定和覆盖及指纹结果，与 T2 一致。实际入口由 T2 `settlement-integration` 实现和核验。`internal/scanruntime/scanruntime.go:1344`、`internal/scanruntime/scanruntime.go:1419`、`internal/scanruntime/scanruntime.go:1430`、`docs/topics/telemetry-settlement-contention/architecture.md:21`、`docs/topics/telemetry-settlement-contention/architecture.md:24`、`docs/topics/incremental-ingest/architecture.md:94`、`docs/topics/incremental-ingest/tasks.md:135`

## Round 5 — 2026-12-24

- 范围：只同步核心库迁移排号与次序的表述，不改其它要求、依赖、验收条件或任务范围。起因是一次跨专题的只读核对，发现各专题文档在 T2 新增任务 6a 之后没有同步。
- 现行排号（主控裁定，装配时以主控核定为准）：T1 42 → T2 基础步 43 → T8 两表 44 → T2 6a 45 → I3 仅在需要新增 DDL 时取实际前驱加一，现行排 46，否则不占号 → T7 取最后一个号。T2 6b、T3、T4、T6 不占号。各分支的号是具名常量的暂号。
- 执笔：OpenCode `openai/gpt-6.2-sol`（high）。评审：Antigravity `gemini-4-neon`（high），独立冷会话，不同 harness。
- 候选：HEAD `aa835c0a941ad24b1bb121dee9e698cee7846058`，文档 blob `46b00131d434baca3f4c6e8c02a8c8fbce2bd3bb`。
- 评审结论：PASS，评分 96/100。排号与算术逐条一致，三个专题之间互不矛盾；逐个 hunk 对照改前原文，没有改变含义的句子；与各分支的 schema 常量和迁移注册相符；引用的任务锚点都存在；没有把暂号写成不可变事实，也没有让人误以为 I3 一定占号。
- 发现：本文档无。
- 检查：`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh telemetry-settlement-contention`、`git diff --check` 均退出 0。未运行产品测试，本轮只覆盖文档表述。

Verdict: PASS
Completion gate: VERIFIED
